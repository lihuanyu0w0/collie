package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// defaultLocalUI is where a node serves the hub's web UI on its own computer.
const defaultLocalUI = "127.0.0.1:17788"

// nodeUI is this node's local UI address, told to the hub when connecting.
var nodeUI string

// activeLocalUI exposes the running node's localUIProxy so runNode can switch
// targets atomically on HA failover while keeping startLocalUI's signature intact.
var activeLocalUI atomic.Pointer[localUIProxy]

func currentLocalUIProxy() *localUIProxy {
	return activeLocalUI.Load()
}

// localUICookieMaxAge mirrors the hub's paired-browser cookie lifetime.
const localUICookieMaxAge = 365 * 24 * time.Hour

type localUITarget struct {
	hub        string
	machineTok string
	uiToken    string
	cookieName string
	targetURL  *url.URL
	switching  bool
}

type localUIHubCreds struct {
	uiToken    string
	cookieName string
}

// localUIProxy forwards the hub's web UI to the node's loopback browser and
// completes a passwordless session exchange. The node already authenticates to
// the hub with its machine token (node.json); on the first HTML navigation
// from a loopback browser it exchanges that identity for a browser session
// token and plants it as an HttpOnly cookie on the response. The browser the
// installer auto-opens at 127.0.0.1:17788 therefore boots straight into the
// main UI with no second pairing code. The session secret never enters the URL,
// browser history or process arguments.
type localUIProxy struct {
	hub        string
	machineTok string
	client     *http.Client
	proxy      *httputil.ReverseProxy

	target     atomic.Pointer[localUITarget]
	exchangeMu sync.Mutex // serializes token exchange (single-flight)
	mu         sync.Mutex
	uiToken    string                      // cached browser session token, persisted in node.json
	cookieName string                      // hub-scoped cookie name reported by /api/node/local-session
	perHub     map[string]*localUIHubCreds // isolated ui_token and cookie_name per candidate hub URL
}

var errLocalUINodeUnauthorized = errors.New("node identity rejected by hub")

// localUIRetryDelays absorbs the brief (~0.5–2s) connection-refused window
// during a seamless Hub restart without hanging when the Hub is genuinely down.
var localUIRetryDelays = []time.Duration{
	100 * time.Millisecond,
	200 * time.Millisecond,
	400 * time.Millisecond,
	600 * time.Millisecond,
	900 * time.Millisecond,
}

func isLocalUIConnRefused(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "connection refused")
}

func isLocalUITransientDrop(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE)
}

func localUISleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func localUIRetryBudget(delays []time.Duration) time.Duration {
	var total time.Duration
	for _, d := range delays {
		if d > 0 {
			total += d
		}
	}
	return total
}

func localUIHubErrorMessage(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "连接 Hub 超时，正在等待恢复…"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "连接 Hub 超时，正在等待恢复…"
	}
	return "暂时连不上 Hub，正在等待恢复…"
}

type localUIRetryTransport struct {
	base   http.RoundTripper
	delays []time.Duration
	sleep  func(context.Context, time.Duration) error
}

func newLocalUIRetryTransport(delays []time.Duration) *localUIRetryTransport {
	if len(delays) == 0 {
		delays = localUIRetryDelays
	}
	rt := &localUIRetryTransport{
		delays: append([]time.Duration(nil), delays...),
		sleep:  localUISleepContext,
	}
	tr := getHubDirectTransport().Clone()
	tr.Proxy = nil
	baseDial := tr.DialContext
	if baseDial == nil {
		baseDial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		start := time.Now()
		budget := localUIRetryBudget(rt.delays)
		for i := 0; ; i++ {
			conn, err := baseDial(ctx, network, addr)
			if err == nil || !isLocalUIConnRefused(err) || ctx.Err() != nil || i >= len(rt.delays) {
				return conn, err
			}
			wait := rt.delays[i]
			if rem := budget - time.Since(start); rem <= 0 {
				return nil, err
			} else if wait > rem {
				wait = rem
			}
			sleepFn := rt.sleep
			if sleepFn == nil {
				sleepFn = localUISleepContext
			}
			if sErr := sleepFn(ctx, wait); sErr != nil {
				return nil, sErr
			}
		}
	}
	rt.base = tr
	return rt
}

func isLocalUIRetryableRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return false
	}
	return req.Body == nil || req.Body == http.NoBody || req.ContentLength == 0 || req.GetBody != nil
}

func (rt *localUIRetryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := rt.base
	if base == nil {
		base = getHubDirectTransport()
	}
	if !isLocalUIRetryableRequest(req) || len(rt.delays) == 0 {
		return base.RoundTrip(req)
	}
	start := time.Now()
	budget := localUIRetryBudget(rt.delays)
	sleepFn := rt.sleep
	if sleepFn == nil {
		sleepFn = localUISleepContext
	}
	cur := req
	for i := 0; ; i++ {
		resp, err := base.RoundTrip(cur)
		if err == nil || req.Context().Err() != nil {
			return resp, err
		}
		retryDrop := isLocalUITransientDrop(err)
		retryRefused := isLocalUIConnRefused(err) && time.Since(start) < budget
		if (!retryDrop && !retryRefused) || i >= len(rt.delays) {
			return nil, err
		}
		wait := rt.delays[i]
		if retryDrop && i == 0 {
			// A stale keep-alive socket drops immediately when the old Hub exits;
			// redial promptly so DialContext can absorb the restart window.
			wait = min(wait, 50*time.Millisecond)
		}
		if rem := budget - time.Since(start); rem <= 0 {
			return nil, err
		} else if wait > rem {
			wait = rem
		}
		if sErr := sleepFn(req.Context(), wait); sErr != nil {
			return nil, sErr
		}
		next := req.Clone(req.Context())
		if req.GetBody != nil {
			body, bErr := req.GetBody()
			if bErr != nil {
				return nil, err
			}
			next.Body = body
		} else {
			next.Body = nil
		}
		cur = next
	}
}

func isLocalUIWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func (p *localUIProxy) loadTarget() *localUITarget {
	if p == nil {
		return nil
	}
	if cur := p.target.Load(); cur != nil {
		return cur
	}
	return &localUITarget{hub: p.hub, machineTok: p.machineTok}
}

// SetSwitching toggles the failover write-rejection gate on the local UI proxy.
func (p *localUIProxy) SetSwitching(switching bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	cur := p.loadTarget()
	next := *cur
	next.switching = switching
	p.target.Store(&next)
	p.mu.Unlock()
}

// SetTarget atomically switches the proxy upstream to a new active Hub,
// preserving per-hub isolated ui_token and cookie_name state.
func (p *localUIProxy) SetTarget(hub, machineTok, uiToken string) error {
	if p == nil {
		return nil
	}
	trimmedHub := normalizeBaseURL(hub)
	u, err := url.Parse(trimmedHub)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid local UI hub URL %q", hub)
	}
	p.mu.Lock()
	if p.perHub == nil {
		p.perHub = map[string]*localUIHubCreds{}
	}
	creds := p.perHub[trimmedHub]
	if creds == nil {
		creds = &localUIHubCreds{}
		p.perHub[trimmedHub] = creds
	}
	if t := strings.TrimSpace(uiToken); t != "" {
		creds.uiToken = t
	}
	next := &localUITarget{
		hub:        trimmedHub,
		machineTok: machineTok,
		uiToken:    creds.uiToken,
		cookieName: creds.cookieName,
		targetURL:  u,
		switching:  false,
	}
	p.uiToken = creds.uiToken
	p.cookieName = creds.cookieName
	p.target.Store(next)
	p.mu.Unlock()
	return nil
}

func newLocalUIProxy(hub, machineTok, uiToken string, target *url.URL) *localUIProxy {
	transport := newLocalUIRetryTransport(localUIRetryDelays)
	trimmedHub := strings.TrimRight(hub, "/")
	p := &localUIProxy{
		hub:        trimmedHub,
		machineTok: machineTok,
		uiToken:    uiToken,
		perHub: map[string]*localUIHubCreds{
			trimmedHub: {uiToken: uiToken},
		},
		// Dial the hub directly, like pairNode: a sandbox http_proxy usually
		// cannot reach a private-network hub and answers 502.
		client: &http.Client{
			Timeout:   15 * time.Second,
			Transport: transport,
		},
	}
	p.target.Store(&localUITarget{
		hub:        trimmedHub,
		machineTok: machineTok,
		uiToken:    uiToken,
		targetURL:  target,
	})
	p.proxy = &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			dst := target
			if cur := p.loadTarget(); cur != nil && cur.targetURL != nil {
				dst = cur.targetURL
			}
			r.SetURL(dst)
			r.Out.Header.Del("X-Forwarded-For")
		},
		FlushInterval: -1, // event streams (SSE) pass through as they come
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			curHub := trimmedHub
			if cur := p.loadTarget(); cur != nil && cur.hub != "" {
				curHub = cur.hub
			}
			log.Printf("本机界面：连不上 hub（%s）：%v", curHub, err)
			msg := localUIHubErrorMessage(err)
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, http.StatusBadGateway, map[string]any{
					"error": msg,
					"code":  "hub_unreachable",
				})
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte(msg + "\n"))
		},
	}
	return p
}

func (p *localUIProxy) targetCookieName() string {
	if cur := p.loadTarget(); cur != nil && cur.cookieName != "" {
		return cur.cookieName
	}
	p.mu.Lock()
	cn := p.cookieName
	p.mu.Unlock()
	if cn != "" {
		return cn
	}
	return cookieName
}

func (p *localUIProxy) setSessionCookie(w http.ResponseWriter, tok string) {
	http.SetCookie(w, &http.Cookie{
		Name:     p.targetCookieName(),
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(localUICookieMaxAge / time.Second),
		Expires:  time.Now().Add(localUICookieMaxAge),
	})
}

// ServeHTTP bootstraps a loopback browser session for a fresh HTML navigation
// that carries no matching hub cookie, handles loopback silent restore, then
// forwards all other requests to the hub.
func (p *localUIProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if cur := p.loadTarget(); cur != nil && cur.switching && isLocalUIWriteMethod(r.Method) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Retry-After", "2")
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"code":  "hub_switching",
			"error": "正在切换主 Hub，请稍后重试",
		})
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/local-ui/restore" {
		p.handleLocalRestore(w, r)
		return
	}
	if p.shouldBootstrap(r) {
		if tok, err := p.exchangeUIToken(r.Context()); err != nil {
			// Degrade to the ordinary login/pair gate rather than failing the page.
			log.Printf("本机界面：免配对会话换取失败，回退到配对/登录页：%v", err)
		} else if tok != "" {
			p.setSessionCookie(w, tok)
			log.Printf("本机界面：已为 %s 完成免配对会话", r.RemoteAddr)
		}
	}
	p.proxy.ServeHTTP(w, r)
}

// handleLocalRestore lets the SPA silently recover its HttpOnly session cookie
// on loopback local_ui without ever exposing the token to JavaScript.
func (p *localUIProxy) handleLocalRestore(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !isLoopbackHost(r.Host) {
		w.Header().Set("X-Collie-Auth", "forbidden")
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "loopback required"})
		return
	}
	if orig := strings.TrimSpace(r.Header.Get("Origin")); orig != "" {
		u, err := url.Parse(orig)
		if err != nil || !isLoopbackHost(u.Host) {
			w.Header().Set("X-Collie-Auth", "forbidden")
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "loopback origin required"})
			return
		}
	}
	tok, err := p.exchangeUIToken(r.Context())
	if err != nil {
		if errors.Is(err, errLocalUINodeUnauthorized) {
			w.Header().Set("X-Collie-Auth", "revoked")
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error()})
			return
		}
		curHub := ""
		if cur := p.loadTarget(); cur != nil {
			curHub = cur.hub
		}
		log.Printf("本机界面：恢复会话失败（%s）：%v", curHub, err)
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": localUIHubErrorMessage(err),
			"code":  "hub_unreachable",
		})
		return
	}
	if tok == "" {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "empty ui session token"})
		return
	}
	p.setSessionCookie(w, tok)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// shouldBootstrap limits the passwordless exchange to top-level HTML
// navigations arriving over loopback Hosts. A LAN-exposed UI (--ui 0.0.0.0)
// or a DNS-rebinding request carrying a foreign Host keeps the ordinary
// unauthenticated proxy plus the explicit ?pair= flow.
func (p *localUIProxy) shouldBootstrap(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		return false
	}
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return false
	}
	if !isLoopbackHost(r.Host) {
		return false
	}
	cn := ""
	if cur := p.loadTarget(); cur != nil {
		cn = cur.cookieName
	}
	if cn == "" {
		p.mu.Lock()
		cn = p.cookieName
		p.mu.Unlock()
	}
	if cn == "" {
		// Haven't learned this hub's instance-scoped cookie name yet; run the
		// reuse-friendly exchange so a foreign hub's cookie cannot block SSO.
		return true
	}
	if c, err := r.Cookie(cn); err == nil && c.Value != "" {
		return false // browser already holds a session cookie for this hub
	}
	return true
}

// exchangeUIToken calls the hub's node-local-session endpoint with the node's
// machine token. The persisted ui_token is offered for reuse so the hub keeps
// one browser device per node install; a newly minted token is persisted back
// to node.json (0600). Concurrent callers are serialized and share the result.
func (p *localUIProxy) exchangeUIToken(ctx context.Context) (string, error) {
	p.exchangeMu.Lock()
	defer p.exchangeMu.Unlock()
	cur := p.loadTarget()
	p.hub = cur.hub
	p.machineTok = cur.machineTok
	p.mu.Lock()
	existing := cur.uiToken
	if existing == "" && p.perHub != nil {
		if creds := p.perHub[p.hub]; creds != nil {
			existing = creds.uiToken
		}
	}
	p.mu.Unlock()

	body, _ := json.Marshal(map[string]string{"ui_token": existing})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.hub+"/api/node/local-session", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.machineTok)
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	var out struct {
		Token      string `json:"token"`
		CookieName string `json:"cookie_name"`
		Error      string `json:"error"`
	}
	if json.Unmarshal(raw, &out) != nil {
		if resp.StatusCode == http.StatusUnauthorized && strings.TrimSpace(resp.Header.Get("X-Collie-Auth")) != "" {
			return "", fmt.Errorf("%w: hub returned 401", errLocalUINodeUnauthorized)
		}
		return "", fmt.Errorf("hub returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if resp.StatusCode == http.StatusUnauthorized {
		hdr := strings.TrimSpace(resp.Header.Get("X-Collie-Auth"))
		errLow := strings.ToLower(strings.TrimSpace(out.Error))
		if hdr != "" || errLow == "node identity required" || errLow == "unauthorized" {
			if out.Error != "" {
				return "", fmt.Errorf("%w: %s", errLocalUINodeUnauthorized, out.Error)
			}
			return "", errLocalUINodeUnauthorized
		}
		return "", fmt.Errorf("hub gateway returned 401: %s", strings.TrimSpace(out.Error))
	}
	if resp.StatusCode != http.StatusOK || out.Token == "" {
		if out.Error != "" {
			return "", errors.New(out.Error)
		}
		return "", fmt.Errorf("hub returned status %d", resp.StatusCode)
	}
	cn := strings.TrimSpace(out.CookieName)
	if cn == "" {
		cn = cookieName
	}
	p.mu.Lock()
	if p.perHub == nil {
		p.perHub = map[string]*localUIHubCreds{}
	}
	p.perHub[p.hub] = &localUIHubCreds{uiToken: out.Token, cookieName: cn}
	if latest := p.loadTarget(); latest != nil && latest.hub == p.hub {
		updated := *latest
		updated.uiToken = out.Token
		updated.cookieName = cn
		p.target.Store(&updated)
		p.uiToken = out.Token
		p.cookieName = cn
	}
	p.mu.Unlock()
	if existing != out.Token {
		persistNodeUITokenForHub(p.hub, out.Token)
	}
	return out.Token, nil
}

// persistNodeUIToken stores the browser session token next to the machine
// token in node.json, under the same 0600 trust boundary.
func persistNodeUIToken(tok string) {
	cfg, ok := loadNodeConfig()
	if !ok {
		return
	}
	cfg.UIToken = tok
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return
	}
	if err := os.WriteFile(nodeConfigPath(), b, 0o600); err != nil {
		log.Printf("本机界面：保存会话 token 失败：%v", err)
	}
}

// persistNodeUITokenForHub persists a Hub-scoped local UI token into the
// matching candidate entry in node.json (and top-level ui_token when hubURL
// matches the primary Hub), preserving isolation across failover Hubs.
func persistNodeUITokenForHub(hubURL, tok string) {
	hubURL = normalizeBaseURL(hubURL)
	if hubURL == "" {
		persistNodeUIToken(tok)
		return
	}
	cfg, ok := loadNodeConfig()
	if !ok {
		return
	}
	if len(cfg.Candidates) == 0 {
		if normalizeBaseURL(cfg.Hub) == hubURL {
			persistNodeUIToken(tok)
		}
		return
	}
	changed := false
	if normalizeBaseURL(cfg.Hub) == hubURL {
		cfg.UIToken = tok
		changed = true
	}
	for i := range cfg.Candidates {
		if normalizeBaseURL(cfg.Candidates[i].URL) == hubURL {
			cfg.Candidates[i].UIToken = tok
			changed = true
		}
	}
	if !changed {
		return
	}
	if err := saveNodeConfig(cfg); err != nil {
		log.Printf("本机界面：保存会话 token 失败：%v", err)
	}
}

// startLocalUI makes the hub's web UI available at http://127.0.0.1:<port> on
// this computer, and returns that address ("" if it isn't serving). Browsers
// treat 127.0.0.1 as a secure origin, so Chrome offers "Install Collie" (a
// Dock app) and notifications work, which they don't on the hub's plain-HTTP
// LAN address. The proxy also performs the loopback passwordless session
// exchange (see localUIProxy), so the page the installer opens needs no
// second pairing code.
func startLocalUI(ctx context.Context, addr string, cfg nodeConfig) string {
	if addr == "" || addr == "off" {
		return ""
	}
	target, err := url.Parse(cfg.Hub)
	if err != nil || target.Host == "" {
		log.Printf("本机界面：hub 地址不对（%q）", cfg.Hub)
		return ""
	}
	proxy := newLocalUIProxy(cfg.Hub, cfg.Token, cfg.UIToken, target)
	handler := http.Handler(proxy)
	ln, err := net.Listen("tcp", addr)
	if err != nil && addr == defaultLocalUI && (errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EAFNOSUPPORT) || !hasIPv4Loopback()) {
		if ln6, err6 := net.Listen("tcp", "[::1]:17788"); err6 == nil {
			ln, err = ln6, nil
		}
	}
	if err != nil {
		log.Printf("本机界面没有启动（%s）：%v", addr, err)
		return ""
	}
	activeLocalUI.Store(proxy)
	tcp := ln.Addr().(*net.TCPAddr)
	local := "http://" + localDialAddr(tcp, hasIPv4Loopback)
	log.Printf("本机界面：%s （转发到 %s；在 Chrome 里可以安装成 app）", local, cfg.Hub)
	hs := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		activeLocalUI.CompareAndSwap(proxy, nil)
		sc, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		hs.Shutdown(sc)
	}()
	go func() {
		if err := hs.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("本机界面停止：%v", err)
		}
	}()
	return local
}

// localApp: if the browser asking runs on a computer with a local UI (a node
// that connects from the same address, or the hub's own machine), where it is.
// A page on the LAN address can't look at 127.0.0.1 itself.
func (s *Server) localApp(w http.ResponseWriter, r *http.Request) {
	ip := canonicalIP(splitHost(r.RemoteAddr))
	if ip == "" || isLoopbackHost(ip) {
		writeJSON(w, 200, map[string]any{})
		return
	}
	ms := s.herdr.Machines()
	for _, m := range ms {
		if !m.Local && m.Online && m.ui != "" && canonicalIP(m.ip) == ip {
			writeJSON(w, 200, map[string]any{"url": m.ui, "machine": m.Name})
			return
		}
	}
	if len(ms) > 0 {
		if localURL := s.localLoopbackURL(); localURL != "" {
			if addrs, err := net.InterfaceAddrs(); err == nil {
				for _, a := range addrs {
					var ifIP net.IP
					switch v := a.(type) {
					case *net.IPNet:
						ifIP = v.IP
					case *net.IPAddr:
						ifIP = v.IP
					}
					if ifIP != nil && canonicalIP(ifIP.String()) == ip {
						writeJSON(w, 200, map[string]any{"url": localURL, "machine": ms[0].Name})
						return
					}
				}
			}
		}
	}
	writeJSON(w, 200, map[string]any{})
}

func (s *Server) localLoopbackURL() string {
	if s.localAddr != "" {
		if !isLoopbackHost(s.localAddr) {
			return ""
		}
		return "http://" + s.localAddr
	}
	if s.port == 0 {
		return ""
	}
	host := "127.0.0.1"
	if !hasIPv4Loopback() {
		host = "::1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(s.port))
}
