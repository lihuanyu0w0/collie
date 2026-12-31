package collie

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	wechatOnboardDefaultTTL     = 5 * time.Minute
	wechatOnboardPollInterval   = 2 * time.Second
	wechatOnboardReqTimeout     = 15 * time.Second
	wechatOnboardQRSize         = 320
	wechatOnboardMaxBodyBytes   = 1 << 20
	wechatOnboardStateIdle      = "idle"
	wechatOnboardStateWaiting   = "waiting"
	wechatOnboardStateScanned   = "scanned"
	wechatOnboardStateCompleted = "completed"
	wechatOnboardStateExpired   = "expired"
	wechatOnboardStateError     = "error"
)

// WeChatOnboardStartRequest is the optional JSON body for
// POST /api/super/integrations/wechat/onboard.
type WeChatOnboardStartRequest struct {
	BaseURL string `json:"base_url,omitempty"`
}

// WeChatOnboardView is the sanitized QR-login status returned by
// POST/GET /api/super/integrations/wechat/onboard. It never contains bot_token
// or raw qrcode tickets.
type WeChatOnboardView struct {
	SessionID    string     `json:"session_id,omitempty"`
	State        string     `json:"state"`
	QRDataURL    string     `json:"qr_data_url,omitempty"`
	ExpireIn     int        `json:"expire_in,omitempty"`
	RemainingSec int        `json:"remaining_sec,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	BotIDMasked  string     `json:"bot_id_masked,omitempty"`
	UserIDMasked string     `json:"user_id_masked,omitempty"`
	Error        string     `json:"error,omitempty"`
}

type ilinkGetQRCodeResp struct {
	QRCode           string `json:"qrcode"`
	QRCodeImgContent string `json:"qrcode_img_content"`
	Ret              int    `json:"ret"`
	ErrCode          int    `json:"errcode"`
	ErrMsg           string `json:"errmsg"`
}

type ilinkQRCodeStatusResp struct {
	Status      string `json:"status"` // "wait" | "scaned" | "scanned" | "confirmed" | "expired"
	BotToken    string `json:"bot_token"`
	ILinkBotID  string `json:"ilink_bot_id"`
	ILinkUserID string `json:"ilink_user_id"`
	BaseURL     string `json:"baseurl"`
	Ret         int    `json:"ret"`
	ErrCode     int    `json:"errcode"`
	ErrMsg      string `json:"errmsg"`
}

type wechatOnboardSession struct {
	id           string
	state        string
	baseURL      string
	qrTicket     string
	qrDataURL    string
	expireIn     int
	expiresAt    time.Time
	botIDMasked  string
	userIDMasked string
	errMsg       string
	cancel       context.CancelFunc
}

func (s *wechatOnboardSession) view(now time.Time) WeChatOnboardView {
	if s == nil {
		return WeChatOnboardView{State: wechatOnboardStateIdle}
	}
	v := WeChatOnboardView{
		SessionID:    s.id,
		State:        s.state,
		BotIDMasked:  s.botIDMasked,
		UserIDMasked: s.userIDMasked,
		Error:        s.errMsg,
	}
	if s.state == wechatOnboardStateWaiting || s.state == wechatOnboardStateScanned {
		v.QRDataURL = s.qrDataURL
		v.ExpireIn = s.expireIn
		if !s.expiresAt.IsZero() {
			exp := s.expiresAt
			v.ExpiresAt = &exp
			rem := int(s.expiresAt.Sub(now).Seconds())
			if rem < 0 {
				rem = 0
			}
			v.RemainingSec = rem
		}
	}
	return v
}

type wechatOnboardBadRequestError struct {
	msg string
}

func (e *wechatOnboardBadRequestError) Error() string { return e.msg }

// wechatOnboarder orchestrates the personal WeChat ClawBot (iLink) QR login
// flow and atomically persists bot_token into SecretStore (0600) upon confirmation.
type wechatOnboarder struct {
	sp  *Super
	mgr *IntegrationManager

	mu         sync.Mutex
	closed     bool
	rootCtx    context.Context
	rootCancel context.CancelFunc
	session    *wechatOnboardSession
	wg         sync.WaitGroup

	defaultClient *http.Client

	// Test seams.
	baseURLOverride string
	httpClient      *http.Client
	pollInterval    time.Duration
	ttl             time.Duration
	nowFn           func() time.Time
}

func newWeChatOnboarder(sp *Super, mgr *IntegrationManager) *wechatOnboarder {
	rootCtx, rootCancel := context.WithCancel(context.Background())
	return &wechatOnboarder{
		sp:            sp,
		mgr:           mgr,
		rootCtx:       rootCtx,
		rootCancel:    rootCancel,
		defaultClient: newWeChatHTTPClient(wechatOnboardReqTimeout),
		pollInterval:  wechatOnboardPollInterval,
		ttl:           wechatOnboardDefaultTTL,
		nowFn:         time.Now,
	}
}

func (o *wechatOnboarder) ensureRootCtxLocked() context.Context {
	if o.rootCtx == nil {
		o.rootCtx, o.rootCancel = context.WithCancel(context.Background())
	}
	return o.rootCtx
}

func (o *wechatOnboarder) now() time.Time {
	if o.nowFn != nil {
		return o.nowFn()
	}
	return time.Now()
}

func (o *wechatOnboarder) client() *http.Client {
	if o.httpClient != nil {
		return o.httpClient
	}
	if o.defaultClient != nil {
		return o.defaultClient
	}
	return newWeChatHTTPClient(wechatOnboardReqTimeout)
}

func (o *wechatOnboarder) Status() WeChatOnboardView {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.session != nil && (o.session.state == wechatOnboardStateWaiting || o.session.state == wechatOnboardStateScanned) {
		if !o.session.expiresAt.IsZero() && !o.now().Before(o.session.expiresAt) {
			if o.session.cancel != nil {
				o.session.cancel()
				o.session.cancel = nil
			}
			o.session.state = wechatOnboardStateExpired
			o.session.errMsg = "绑定二维码已过期，请重新生成。"
		}
	}
	return o.session.view(o.now())
}

func (o *wechatOnboarder) Cancel() {
	if o == nil {
		return
	}
	o.mu.Lock()
	var cancel context.CancelFunc
	if o.session != nil {
		cancel = o.session.cancel
		o.session.cancel = nil
		o.session = nil
	}
	o.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Close cancels any active QR onboarding session, aborts any in-flight QR
// fetches or polls via rootCancel, prevents new sessions from starting, and
// waits synchronously for background polling goroutines to exit.
func (o *wechatOnboarder) Close() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.closed = true
	var sessCancel context.CancelFunc
	if o.session != nil {
		sessCancel = o.session.cancel
		o.session.cancel = nil
		o.session = nil
	}
	rootCancel := o.rootCancel
	o.mu.Unlock()
	if sessCancel != nil {
		sessCancel()
	}
	if rootCancel != nil {
		rootCancel()
	}
	o.wg.Wait()
}

func (o *wechatOnboarder) Start(ctx context.Context, req WeChatOnboardStartRequest) (WeChatOnboardView, error) {
	if o == nil || o.mgr == nil {
		return WeChatOnboardView{}, errors.New("wechat onboard manager not ready")
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return WeChatOnboardView{}, errors.New("wechat onboard manager closed")
	}
	root := o.ensureRootCtxLocked()
	var oldCancel context.CancelFunc
	if o.session != nil {
		oldCancel = o.session.cancel
		o.session.cancel = nil
		o.session = nil
	}
	o.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}

	allowLoopback := strings.TrimSpace(o.baseURLOverride) != ""
	baseURL := wechatDefaultBaseURL
	if strings.TrimSpace(req.BaseURL) != "" {
		clean, err := validateWeChatBaseURL(req.BaseURL, false)
		if err != nil {
			return WeChatOnboardView{}, &wechatOnboardBadRequestError{msg: err.Error()}
		}
		baseURL = clean
	} else if allowLoopback {
		clean, err := validateWeChatBaseURL(o.baseURLOverride, true)
		if err != nil {
			return WeChatOnboardView{}, &wechatOnboardBadRequestError{msg: err.Error()}
		}
		baseURL = clean
	} else {
		snap := o.mgr.ConfigSnapshot(wechatKind)
		wc := parseWeChatConfig(snap.Config)
		if wc.BaseURL != "" {
			clean, err := validateWeChatBaseURL(wc.BaseURL, false)
			if err != nil {
				return WeChatOnboardView{}, &wechatOnboardBadRequestError{msg: err.Error()}
			}
			baseURL = clean
		}
	}

	fetchCtx, fetchCancel := context.WithCancel(root)
	stopCallerLink := func() bool { return false }
	if ctx != nil {
		stopCallerLink = context.AfterFunc(ctx, fetchCancel)
	}
	qrResp, err := o.fetchBotQRCode(fetchCtx, baseURL)
	stopCallerLink()
	fetchCancel()
	if err != nil {
		return WeChatOnboardView{}, err
	}
	qrDataURL, err := encodeWeChatQRDataURL(qrResp.QRCodeImgContent)
	if err != nil {
		return WeChatOnboardView{}, fmt.Errorf("生成绑定二维码失败：%w", err)
	}

	ttl := o.ttl
	if ttl <= 0 {
		ttl = wechatOnboardDefaultTTL
	}
	now := o.now()
	var idBytes [8]byte
	_, _ = rand.Read(idBytes[:])

	o.mu.Lock()
	if o.closed || root.Err() != nil {
		o.mu.Unlock()
		return WeChatOnboardView{}, errors.New("wechat onboard manager closed")
	}
	var displacedCancel context.CancelFunc
	if o.session != nil {
		displacedCancel = o.session.cancel
		o.session.cancel = nil
	}
	pollCtx, cancel := context.WithCancel(root)
	sess := &wechatOnboardSession{
		id:        hex.EncodeToString(idBytes[:]),
		state:     wechatOnboardStateWaiting,
		baseURL:   baseURL,
		qrTicket:  qrResp.QRCode,
		qrDataURL: qrDataURL,
		expireIn:  int(ttl.Seconds()),
		expiresAt: now.Add(ttl),
		cancel:    cancel,
	}
	o.session = sess
	view := sess.view(now)
	o.wg.Add(1)
	o.mu.Unlock()

	if displacedCancel != nil {
		displacedCancel()
	}

	go func() {
		defer o.wg.Done()
		o.pollLoop(pollCtx, sess)
	}()
	return view, nil
}

func (o *wechatOnboarder) fetchBotQRCode(ctx context.Context, baseURL string) (ilinkGetQRCodeResp, error) {
	cleanBase, err := validateWeChatBaseURL(baseURL, strings.TrimSpace(o.baseURLOverride) != "")
	if err != nil {
		return ilinkGetQRCodeResp{}, &wechatOnboardBadRequestError{msg: err.Error()}
	}
	endpoint := cleanBase + "/ilink/bot/get_bot_qrcode?bot_type=" + wechatBotTypePersonal
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ilinkGetQRCodeResp{}, err
	}
	req.Header.Set("iLink-App-ClientVersion", wechatClientVersionHeader)
	resp, err := o.client().Do(req)
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return ilinkGetQRCodeResp{}, fmt.Errorf("请求微信 ClawBot 二维码失败：%w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, wechatOnboardMaxBodyBytes))
	if err != nil {
		return ilinkGetQRCodeResp{}, fmt.Errorf("读取微信二维码响应失败：%w", err)
	}
	if resp.StatusCode >= 300 {
		return ilinkGetQRCodeResp{}, fmt.Errorf("获取微信二维码失败（HTTP %d）", resp.StatusCode)
	}
	var out ilinkGetQRCodeResp
	if err := json.Unmarshal(raw, &out); err != nil {
		return ilinkGetQRCodeResp{}, fmt.Errorf("解析微信二维码响应失败：%w", err)
	}
	if code := ilinkResultCode(out.Ret, out.ErrCode); code != 0 {
		return ilinkGetQRCodeResp{}, fmt.Errorf("微信返回错误码 %d：%s", code, strings.TrimSpace(out.ErrMsg))
	}
	out.QRCode = strings.TrimSpace(out.QRCode)
	out.QRCodeImgContent = strings.TrimSpace(out.QRCodeImgContent)
	if out.QRCode == "" || out.QRCodeImgContent == "" {
		return ilinkGetQRCodeResp{}, errors.New("微信未返回有效的二维码内容，请稍后重试")
	}
	return out, nil
}

func encodeWeChatQRDataURL(content string) (string, error) {
	c := strings.TrimSpace(content)
	if c == "" {
		return "", errors.New("empty qrcode content")
	}
	if strings.HasPrefix(strings.ToLower(c), "data:image/png;base64,") {
		return c, nil
	}
	png, err := qrcode.Encode(c, qrcode.Medium, wechatOnboardQRSize)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}

func (o *wechatOnboarder) pollQRCodeStatus(ctx context.Context, baseURL, qrTicket string) (ilinkQRCodeStatusResp, error) {
	cleanBase, err := validateWeChatBaseURL(baseURL, strings.TrimSpace(o.baseURLOverride) != "")
	if err != nil {
		return ilinkQRCodeStatusResp{}, err
	}
	endpoint := cleanBase + "/ilink/bot/get_qrcode_status?qrcode=" + url.QueryEscape(qrTicket)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ilinkQRCodeStatusResp{}, err
	}
	req.Header.Set("iLink-App-ClientVersion", wechatClientVersionHeader)
	resp, err := o.client().Do(req)
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return ilinkQRCodeStatusResp{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, wechatOnboardMaxBodyBytes))
	if err != nil {
		return ilinkQRCodeStatusResp{}, err
	}
	if resp.StatusCode >= 300 {
		return ilinkQRCodeStatusResp{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out ilinkQRCodeStatusResp
	if err := json.Unmarshal(raw, &out); err != nil {
		return ilinkQRCodeStatusResp{}, err
	}
	return out, nil
}

func (o *wechatOnboarder) pollLoop(ctx context.Context, sess *wechatOnboardSession) {
	interval := o.pollInterval
	if interval <= 0 {
		interval = wechatOnboardPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !o.now().Before(sess.expiresAt) {
			o.finishSession(sess, wechatOnboardStateExpired, "绑定二维码已过期，请重新生成。", "", "")
			return
		}
		pctx, cancel := context.WithTimeout(ctx, wechatOnboardReqTimeout)
		st, err := o.pollQRCodeStatus(pctx, sess.baseURL, sess.qrTicket)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(st.Status)) {
		case "", "wait":
			continue
		case "scaned", "scanned":
			o.mu.Lock()
			if o.session == sess && sess.state == wechatOnboardStateWaiting {
				sess.state = wechatOnboardStateScanned
			}
			o.mu.Unlock()
		case "expired":
			o.finishSession(sess, wechatOnboardStateExpired, "绑定二维码已过期，请重新生成。", "", "")
			return
		case "confirmed":
			if err := o.completeBinding(sess, st); err != nil {
				o.finishSession(sess, wechatOnboardStateError, err.Error(), "", "")
				return
			}
			o.finishSession(sess, wechatOnboardStateCompleted, "", maskIdentifier(st.ILinkBotID), maskIdentifier(st.ILinkUserID))
			return
		}
	}
}

func (o *wechatOnboarder) completeBinding(sess *wechatOnboardSession, st ilinkQRCodeStatusResp) error {
	botToken := strings.TrimSpace(st.BotToken)
	botID := strings.TrimSpace(st.ILinkBotID)
	userID := strings.TrimSpace(st.ILinkUserID)
	if botToken == "" || userID == "" {
		return errors.New("微信未返回完整的登录凭据（bot_token / ilink_user_id），请重试")
	}

	allowLoopback := strings.TrimSpace(o.baseURLOverride) != ""
	snap := o.mgr.ConfigSnapshot(wechatKind)
	wc := parseWeChatConfig(snap.Config)
	wc.ILinkBotID = botID
	wc.ILinkUserID = userID
	if rawBase := strings.TrimSpace(st.BaseURL); rawBase != "" {
		cleanBase, err := validateWeChatBaseURL(rawBase, allowLoopback)
		if err != nil {
			return fmt.Errorf("微信返回了不受信任的 baseurl，已拒绝绑定：%w", err)
		}
		wc.BaseURL = cleanBase
	} else if sess.baseURL != "" {
		cleanBase, err := validateWeChatBaseURL(sess.baseURL, allowLoopback)
		if err != nil {
			return err
		}
		wc.BaseURL = cleanBase
	}

	cfgBytes, err := json.Marshal(wc)
	if err != nil {
		return err
	}
	if o.mgr.secrets != nil {
		_ = o.mgr.secrets.DeleteKeys(wechatKind, "context_token")
	}
	if o.sp != nil && o.sp.wechat != nil {
		o.sp.wechat.resetConsecutiveConflicts()
	}
	enabled := true
	_, err = o.mgr.Save(wechatKind, SaveRequest{
		Enabled:     &enabled,
		Config:      cfgBytes,
		Secrets:     map[string]string{"bot_token": botToken},
		ResetCursor: true,
	})
	if err != nil {
		return errors.New(scrubWeChatSecrets(err.Error(), botToken))
	}
	return nil
}

func (o *wechatOnboarder) finishSession(sess *wechatOnboardSession, state, errMsg, botIDMasked, userIDMasked string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.session != sess {
		return
	}
	if sess.cancel != nil {
		sess.cancel()
		sess.cancel = nil
	}
	sess.state = state
	sess.errMsg = errMsg
	if botIDMasked != "" {
		sess.botIDMasked = botIDMasked
	}
	if userIDMasked != "" {
		sess.userIDMasked = userIDMasked
	}
}
