package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var (
	hubDirectTransportOnce sync.Once
	hubDirectTransport     *http.Transport
)

func getHubDirectTransport() *http.Transport {
	hubDirectTransportOnce.Do(func() {
		if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
			tr := base.Clone()
			tr.Proxy = nil
			hubDirectTransport = tr
			return
		}
		hubDirectTransport = &http.Transport{Proxy: nil}
	})
	return hubDirectTransport
}

// newHubHTTPClient returns an HTTP client for direct Collie Hub requests on
// loopback or private networks, bypassing HTTP_PROXY/HTTPS_PROXY so container
// or sandbox egress proxies cannot intercept Hub API calls.
func newHubHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: getHubDirectTransport(),
	}
}

func isHTMLResponse(resp *http.Response, body []byte) bool {
	if resp != nil {
		ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
		if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml") {
			return true
		}
	}
	trimmed := strings.ToLower(strings.TrimSpace(string(body)))
	return strings.HasPrefix(trimmed, "<!doctype html") ||
		strings.HasPrefix(trimmed, "<html") ||
		strings.HasPrefix(trimmed, "<head") ||
		strings.HasPrefix(trimmed, "<body") ||
		strings.HasPrefix(trimmed, "<title")
}

func formatHubHTTPStatus(resp *http.Response) string {
	if resp == nil {
		return "unknown status"
	}
	if s := strings.TrimSpace(resp.Status); s != "" {
		return s
	}
	if text := http.StatusText(resp.StatusCode); text != "" {
		return fmt.Sprintf("%d %s", resp.StatusCode, text)
	}
	return strconv.Itoa(resp.StatusCode)
}

func sanitizeHeaderHint(v string) string {
	v = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(v, "\r", " "), "\n", " "))
	if len(v) > 64 {
		v = v[:64] + "..."
	}
	return v
}

func formatHTMLHubError(resp *http.Response, prefix string) string {
	detail := "received HTML error page instead of Hub API response"
	if resp != nil {
		if sv := sanitizeHeaderHint(resp.Header.Get("Server")); sv != "" {
			return fmt.Sprintf("%s (%s; Server: %s; check Hub address or reverse proxy)", prefix, detail, sv)
		}
	}
	return fmt.Sprintf("%s (%s; check Hub address or reverse proxy)", prefix, detail)
}

func cliHubResponseError(resp *http.Response, body []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && strings.TrimSpace(e.Error) != "" {
		return errors.New(strings.TrimSpace(e.Error))
	}
	status := formatHubHTTPStatus(resp)
	if isHTMLResponse(resp, body) {
		return errors.New(formatHTMLHubError(resp, "HTTP "+status))
	}
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		return fmt.Errorf("HTTP %s", status)
	}
	return errors.New(msg)
}

func cliCall(method, path string, body any) ([]byte, error) {
	return cliCallWithTimeout(method, path, body, 30*time.Second)
}

func cliCallWithTimeout(method, path string, body any, timeout time.Duration) ([]byte, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	resp, err := cliRequest(newHubHTTPClient(timeout), method, path, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read Hub response: %w", err)
	}
	if resp.StatusCode >= 300 {
		return nil, cliHubResponseError(resp, out)
	}
	return out, nil
}

const cliReconnectWindow = 3500 * time.Millisecond

var errCLIAddrMissing = errors.New("collie server addr missing")

type cliAddrMissingError struct {
	dir string
}

func (e cliAddrMissingError) Error() string {
	return fmt.Sprintf("collie server is not running (no %s/addr)", e.dir)
}

func (e cliAddrMissingError) Is(target error) bool {
	return target == errCLIAddrMissing
}

func cliRequest(client *http.Client, method, path string, body any) (*http.Response, error) {
	var bodyBytes []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		bodyBytes = b
	}
	buildReq := func(base, tok string) (*http.Request, error) {
		var rd io.Reader
		if bodyBytes != nil {
			rd = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequest(method, base+path, rd)
		if err != nil {
			return nil, fmt.Errorf("invalid collie server address %q: %w", base, err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		if pane := strings.TrimSpace(os.Getenv("HERDR_PANE_ID")); pane != "" {
			req.Header.Set(headerColliePaneID, pane)
		}
		if sess := strings.TrimSpace(os.Getenv("COLLIE_SESSION_ID")); sess != "" {
			req.Header.Set(headerCollieSessionID, sess)
		}
		return req, nil
	}
	resp, targetErr, reqErr := doCLIRequestWithTarget(client, context.Background(), method, newCLITargetResolver(), buildReq)
	if targetErr != nil {
		return nil, targetErr
	}
	if reqErr != nil {
		return nil, fmt.Errorf("collie server unreachable: %w", reqErr)
	}
	return resp, nil
}

func doCLIAttempt(client *http.Client, ctx context.Context, req *http.Request) (resp *http.Response, gotConn, gotResponse bool, err error) {
	var conn, respByte atomic.Bool
	trace := &httptrace.ClientTrace{
		GotConn:              func(httptrace.GotConnInfo) { conn.Store(true) },
		GotFirstResponseByte: func() { respByte.Store(true) },
	}
	resp, err = client.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	return resp, conn.Load(), respByte.Load(), err
}

func sleepCLIReconnect(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	select {
	case <-ctx.Done():
		timer.Stop()
		return false
	case <-timer.C:
		return true
	}
}

// A connection failure before the transport acquires a connection is safe
// for writes. Once it has a connection, even an EOF before response headers
// can mean the handler already committed the mutation.
func doCLIRequest(client *http.Client, req *http.Request) (*http.Response, error) {
	deadline := time.Now().Add(cliReconnectWindow)
	ctx := req.Context()
	readOnly := req.Method == http.MethodGet || req.Method == http.MethodHead
	for delay := 100 * time.Millisecond; ; delay = min(2*delay, 800*time.Millisecond) {
		resp, gotConn, gotResponse, err := doCLIAttempt(client, ctx, req)
		if err == nil || resp != nil || gotResponse || (gotConn && !readOnly) ||
			!cliReconnectError(err) || delay >= time.Until(deadline) {
			return resp, err
		}
		if !sleepCLIReconnect(ctx, delay) {
			return nil, ctx.Err()
		}
		if req.Body != nil {
			if req.GetBody == nil {
				return nil, err
			}
			req = req.Clone(ctx)
			req.Body, err = req.GetBody()
			if err != nil {
				return nil, err
			}
		}
	}
}

// doCLIRequestWithTarget shares the 3.5s hot-restart reconnect window across
// transient missing/rewritten addr files (when token exists) and pre-connect
// dial errors against a stale port, re-reading the target address on each
// backoff step while preserving the strict no-replay guard for non-idempotent
// writes once a connection has been acquired.
func doCLIRequestWithTarget(
	client *http.Client,
	ctx context.Context,
	method string,
	resolveTarget func() (base, token string, err error),
	buildReq func(base, token string) (*http.Request, error),
) (resp *http.Response, targetErr error, reqErr error) {
	deadline := time.Now().Add(cliReconnectWindow)
	readOnly := method == http.MethodGet || method == http.MethodHead
	for delay := 100 * time.Millisecond; ; delay = min(2*delay, 800*time.Millisecond) {
		base, tok, err := resolveTarget()
		if err != nil {
			if !errors.Is(err, errCLIAddrMissing) || delay >= time.Until(deadline) {
				return nil, err, nil
			}
			if !sleepCLIReconnect(ctx, delay) {
				return nil, nil, ctx.Err()
			}
			continue
		}
		req, err := buildReq(base, tok)
		if err != nil {
			return nil, err, nil
		}
		resp, gotConn, gotResponse, err := doCLIAttempt(client, ctx, req)
		if err == nil || resp != nil || gotResponse || (gotConn && !readOnly) ||
			!cliReconnectError(err) || delay >= time.Until(deadline) {
			return resp, nil, err
		}
		if !sleepCLIReconnect(ctx, delay) {
			return nil, nil, ctx.Err()
		}
	}
}

func cliReconnectError(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial" && op.Net == "unix" && errors.Is(err, syscall.ENOENT)
}

func cliCallWithErrorCode(method, path string, body any) ([]byte, error) {
	client := newHubHTTPClient(30 * time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := cliRequest(client, method, path, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read Hub response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		fallback := fmt.Sprintf("unexpected HTTP status %d from Hub", resp.StatusCode)
		if isHTMLResponse(resp, out) {
			fallback = formatHTMLHubError(resp, fallback)
		}
		return nil, approvalConsumeResponseError(out, fallback)
	}
	return out, nil
}

func approvalConsumeResponseError(body []byte, fallback string) error {
	var response struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &response) == nil {
		if response.Code != "" && response.Error != "" {
			return fmt.Errorf("%s: %s", response.Code, response.Error)
		}
		if message := orStr(response.Code, response.Error); message != "" {
			return errors.New(message)
		}
	}
	return errors.New(fallback)
}

func newCLITargetResolver() func() (base, token string, err error) {
	attempt, lastActive := 0, ""
	return func() (string, string, error) {
		c, ok := loadNodeConfig()
		if !ok {
			return cliTarget()
		}
		urls, active := c.candidateHubURLs(), activeNodeHubURL(c)
		if len(urls) <= 1 {
			return active, c.Token, nil
		}
		if active != lastActive {
			lastActive, attempt = active, 0
		}
		start := max(0, slices.Index(urls, active))
		idx := (start + attempt) % len(urls)
		attempt++
		return urls[idx], c.Token, nil
	}
}

// cliTarget finds the hub: on a computer joined with `collie node`, its active
// hub (with this computer's token); otherwise the hub running on this machine.
func cliTarget() (base, token string, err error) {
	if c, ok := loadNodeConfig(); ok {
		return activeNodeHubURL(c), c.Token, nil
	}
	dir := collieDir()
	tok, err := os.ReadFile(filepath.Join(dir, "token"))
	if err != nil {
		return "", "", fmt.Errorf("no token in %s (is the collie server set up?)", dir)
	}
	addr, err := os.ReadFile(filepath.Join(dir, "addr"))
	if err != nil {
		return "", "", cliAddrMissingError{dir: dir}
	}
	base = normalizeBaseURL(string(addr))
	if base == "" {
		return "", "", cliAddrMissingError{dir: dir}
	}
	return base, strings.TrimSpace(string(tok)), nil
}

// cliPair prints a one-time code: a QR code for a phone, or the command that
// joins another computer.
func cliPair(args []string) error {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	computer := fs.Bool("computer", false, "pair another computer instead of a phone")
	fs.Parse(args)
	kind := "browser"
	if *computer {
		kind = "machine"
	}
	b, err := cliCall("POST", "/api/pair/new", map[string]any{"kind": kind})
	if err != nil {
		return err
	}
	var r struct {
		Code      string   `json:"code"`
		Addresses []string `json:"addresses"`
	}
	json.Unmarshal(b, &r)
	if len(r.Addresses) == 0 {
		return fmt.Errorf("hub has no address")
	}
	if *computer {
		hubArg := r.Addresses[0]
		if strings.ContainsAny(hubArg, "[]") {
			hubArg = "'" + hubArg + "'"
		}
		fmt.Printf("\n  在要加入的电脑上运行（10 分钟内有效，只能用一次）：\n\n    collie node --hub %s --code %s\n\n", hubArg, r.Code)
		if len(r.Addresses) > 1 {
			fmt.Printf("  连不上的话换一个地址：%s\n\n", strings.Join(r.Addresses[1:], "  "))
		}
		return nil
	}
	u := pairURL(r.Addresses[0], r.Code)
	fmt.Printf("\n  用手机扫码（10 分钟内有效，只能用一次）：\n\n")
	printQR(os.Stdout, u)
	fmt.Printf("\n  %s\n\n", u)
	return nil
}
