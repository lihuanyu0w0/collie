package collie

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- Antigravity collector

type agyCredState struct {
	hasCreds      bool
	hasOAuthToken bool
	hasAPIKeyEnv  bool
	fingerprint   string
}

func fileHasNonSpaceContent(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	return len(bytes.TrimSpace(buf[:n])) > 0
}

// agyCredentialState performs a read-only check of local Antigravity CLI
// credential files and API key/ADC env vars without logging or retaining any
// secret contents. The returned fingerprint tracks file mtime/size and env
// presence so failure backoff invalidates immediately when credentials change.
func agyCredentialState(home string) agyCredState {
	var st agyCredState
	var fp strings.Builder
	if strings.TrimSpace(home) != "" {
		paths := []string{
			filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"),
			filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token-unified"),
			filepath.Join(home, ".gemini", "antigravity", "antigravity-oauth-token"),
			filepath.Join(home, ".gemini", "antigravity", "antigravity-oauth-token-unified"),
		}
		for i, p := range paths {
			fi, err := os.Stat(p)
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			fp.WriteString(strconv.Itoa(i))
			fp.WriteByte(':')
			fp.WriteString(strconv.FormatInt(fi.ModTime().UnixNano(), 10))
			fp.WriteByte(':')
			fp.WriteString(strconv.FormatInt(fi.Size(), 10))
			fp.WriteByte(';')
			if fi.Size() > 0 && fileHasNonSpaceContent(p) {
				st.hasOAuthToken = true
			}
		}
	}
	hasGeminiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")) != ""
	hasGoogleKey := strings.TrimSpace(os.Getenv("GOOGLE_API_KEY")) != ""
	hasADC := strings.TrimSpace(os.Getenv("AGY_ADC_AUTH")) != ""
	st.hasAPIKeyEnv = hasGeminiKey || hasGoogleKey
	st.hasCreds = st.hasOAuthToken || st.hasAPIKeyEnv || hasADC
	fp.WriteString("env:")
	if hasGeminiKey {
		fp.WriteByte('1')
	} else {
		fp.WriteByte('0')
	}
	if hasGoogleKey {
		fp.WriteByte('1')
	} else {
		fp.WriteByte('0')
	}
	if hasADC {
		fp.WriteByte('1')
	} else {
		fp.WriteByte('0')
	}
	st.fingerprint = fp.String()
	return st
}

// agyHeadlessEnv returns a subprocess environment that prevents agy probes
// from opening a desktop browser (/usr/bin/open on macOS or xdg-open on Linux)
// when OAuth credentials are missing, expired, or rejected upstream.
func agyHeadlessEnv(base []string) []string {
	out := make([]string, 0, len(base)+6)
	hasSSHConn := false
	hasSSHClient := false
	hasSSHTTY := false
	for _, kv := range base {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "NO_OPEN_BROWSER", "NO_BROWSER", "BROWSER", "DISPLAY", "WAYLAND_DISPLAY":
			continue
		case "SSH_CONNECTION":
			if strings.TrimSpace(v) != "" {
				hasSSHConn = true
			} else {
				continue
			}
		case "SSH_CLIENT":
			if strings.TrimSpace(v) != "" {
				hasSSHClient = true
			} else {
				continue
			}
		case "SSH_TTY":
			if strings.TrimSpace(v) != "" {
				hasSSHTTY = true
			} else {
				continue
			}
		}
		out = append(out, kv)
	}
	out = append(out,
		"NO_OPEN_BROWSER=1",
		"NO_BROWSER=1",
		"BROWSER=false",
	)
	if !hasSSHConn {
		out = append(out, "SSH_CONNECTION=127.0.0.1 1 127.0.0.1 22")
	}
	if !hasSSHClient {
		out = append(out, "SSH_CLIENT=127.0.0.1 1 22")
	}
	if !hasSSHTTY {
		out = append(out, "SSH_TTY=/dev/null")
	}
	return out
}

type agyAuthPromptWatcher struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	cancel    context.CancelFunc
	triggered bool
}

func newAgyAuthPromptWatcher(cancel context.CancelFunc) *agyAuthPromptWatcher {
	return &agyAuthPromptWatcher{cancel: cancel}
}

func (w *agyAuthPromptWatcher) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	already := w.triggered
	var low string
	if !already {
		low = strings.ToLower(w.buf.String())
	}
	if !already && isAgyAuthPromptText(low) {
		w.triggered = true
		cancel := w.cancel
		w.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return n, err
	}
	w.mu.Unlock()
	return n, err
}

func (w *agyAuthPromptWatcher) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func (w *agyAuthPromptWatcher) Triggered() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.triggered
}

func isAgyAuthPromptText(low string) bool {
	return strings.Contains(low, "authentication required") ||
		strings.Contains(low, "visit the url to log in") ||
		strings.Contains(low, "opening your browser to sign in") ||
		strings.Contains(low, "please sign in to view available models")
}

func agyUnauthenticatedQuota(updatedAt string) AgentQuota {
	return AgentQuota{
		Kind:      "agy",
		Name:      "Antigravity",
		Status:    "degraded",
		Source:    "cli",
		Plan:      "未登录",
		UpdatedAt: updatedAt,
		Note:      "本机 Antigravity 尚未登录（请在终端运行 agy）",
	}
}

func isAgyUnauthenticatedQuota(ag AgentQuota) bool {
	return ag.Status == "degraded" && (ag.Plan == "未登录" || strings.Contains(ag.Note, "尚未登录"))
}

func (qm *quotaManager) checkAgyBackoff(credSig string, now time.Time) (AgentQuota, bool) {
	qm.mu.Lock()
	defer qm.mu.Unlock()
	if qm.agyBackoffUntil.IsZero() {
		return AgentQuota{}, false
	}
	if credSig != qm.agyBackoffCredSig {
		qm.agyBackoffUntil = time.Time{}
		qm.agyBackoffCredSig = ""
		qm.agyBackoffResult = AgentQuota{}
		return AgentQuota{}, false
	}
	if !now.Before(qm.agyBackoffUntil) {
		return AgentQuota{}, false
	}
	cached := cloneAgentQuota(qm.agyBackoffResult)
	cached.UpdatedAt = now.UTC().Format(time.RFC3339)
	cached.fromBackoff = true
	cached.timedOut = false
	return cached, true
}

func (qm *quotaManager) recordAgyBackoff(credSig string, res AgentQuota, now time.Time) {
	qm.mu.Lock()
	defer qm.mu.Unlock()
	qm.agyBackoffUntil = now.Add(qm.getAgyFailureBackoff())
	qm.agyBackoffCredSig = credSig
	qm.agyBackoffResult = cloneAgentQuota(res)
}

func (qm *quotaManager) clearAgyBackoff() {
	qm.mu.Lock()
	defer qm.mu.Unlock()
	qm.agyBackoffUntil = time.Time{}
	qm.agyBackoffCredSig = ""
	qm.agyBackoffResult = AgentQuota{}
}

func (qm *quotaManager) collectAgy(ctx context.Context) AgentQuota {
	now := qm.now()
	nowStr := now.UTC().Format(time.RFC3339)
	spec := qm.resolveQuotaCommand("agy")
	if spec.bin == "" {
		if spec.overridden {
			return AgentQuota{
				Kind: "agy", Name: "Antigravity", Status: "error", Source: "cli",
				UpdatedAt: nowStr, Note: fmt.Sprintf("找不到 Antigravity 覆盖命令（%s）", spec.rawCommand),
			}
		}
		return AgentQuota{}
	}
	credHome := qm.home
	if spec.overridden {
		if h := strings.TrimSpace(spec.env["HOME"]); h != "" {
			credHome = h
		}
	}
	cred := agyCredentialState(credHome)
	backoffSig := cred.fingerprint
	if spec.overridden {
		backoffSig = spec.sig + "|" + cred.fingerprint
	} else if !cred.hasCreds {
		res := agyUnauthenticatedQuota(nowStr)
		qm.recordAgyBackoff(backoffSig, res, now)
		return res
	}
	if cached, ok := qm.checkAgyBackoff(backoffSig, now); ok {
		return cached
	}

	cctx, cancel := context.WithTimeout(ctx, qm.getAgyTimeout())
	defer cancel()
	cmdArgs := make([]string, 0, len(spec.args)+4)
	cmdArgs = append(cmdArgs, spec.args...)
	cmdArgs = append(cmdArgs, "-p", "/usage", "--output-format", "json")
	cmd := exec.CommandContext(cctx, spec.bin, cmdArgs...)
	if d := darwinSafeSubprocessDir(qm.home); d != "" {
		cmd.Dir = d
	}
	baseEnv := sanitizePluginBaseEnv(os.Environ())
	if len(spec.env) > 0 {
		baseEnv = mergePluginEnv(baseEnv, spec.env)
	}
	cmd.Env = agyHeadlessEnv(baseEnv)
	cmd.WaitDelay = 500 * time.Millisecond
	var stdout bytes.Buffer
	stderrWatcher := newAgyAuthPromptWatcher(cancel)
	cmd.Stdout = &stdout
	cmd.Stderr = stderrWatcher
	err := cmd.Run()
	stderrStr := stderrWatcher.String()
	if stderrWatcher.Triggered() {
		res := agyUnauthenticatedQuota(nowStr)
		qm.recordAgyBackoff(backoffSig, res, qm.now())
		return res
	}
	if errors.Is(cctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		lowErr := strings.ToLower(stderrStr + "\n" + stdout.String())
		if strings.Contains(lowErr, "authentication required") || strings.Contains(lowErr, "not signed in") ||
			strings.Contains(lowErr, "not logged in") || strings.Contains(lowErr, "please sign in") ||
			strings.Contains(lowErr, "visit the url to log in") {
			res := agyUnauthenticatedQuota(nowStr)
			qm.recordAgyBackoff(backoffSig, res, qm.now())
			return res
		}
		res := AgentQuota{
			Kind: "agy", Name: "Antigravity", Status: "error", Source: "cli",
			UpdatedAt: nowStr, Note: "读取额度超时", timedOut: true,
		}
		qm.recordAgyBackoff(backoffSig, res, qm.now())
		return res
	}
	exitCode := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else {
			return AgentQuota{
				Kind: "agy", Name: "Antigravity", Status: "error", Source: "cli",
				UpdatedAt: nowStr, Note: "读取额度超时或命令不可用",
			}
		}
	}
	res := parseAgyUsageOutput(stdout.Bytes(), stderrStr, exitCode, nowStr)
	if isAgyUnauthenticatedQuota(res) || res.timedOut {
		qm.recordAgyBackoff(backoffSig, res, qm.now())
	} else if res.Status == "ok" || (res.Status == "degraded" && res.Plan == "API Key 模式") {
		qm.clearAgyBackoff()
	}
	return res
}

func parseAgyUsageOutput(stdout []byte, stderr string, exitCode int, updatedAt string) AgentQuota {
	base := AgentQuota{
		Kind:      "agy",
		Name:      "Antigravity",
		Source:    "cli",
		UpdatedAt: updatedAt,
	}
	combinedLow := strings.ToLower(stderr + "\n" + string(stdout))
	if exitCode == 2 || strings.Contains(combinedLow, "api key") || strings.Contains(combinedLow, "api_key") {
		base.Status = "degraded"
		base.Plan = "API Key 模式"
		base.Note = "当前走 API Key 计费，无订阅周期窗口"
		return base
	}
	if strings.Contains(combinedLow, "not logged in") || strings.Contains(combinedLow, "not signed in") ||
		strings.Contains(combinedLow, "please sign in") || strings.Contains(combinedLow, "authentication required") ||
		strings.Contains(combinedLow, "unauthenticated") {
		base.Status = "degraded"
		base.Plan = "未登录"
		base.Note = "本机 Antigravity 尚未登录（请在终端运行 agy）"
		return base
	}
	if exitCode != 0 && len(bytes.TrimSpace(stdout)) == 0 {
		base.Status = "error"
		base.Note = "无法读取本机 Antigravity 额度状态"
		return base
	}

	var env struct {
		Status   string `json:"status"`
		Response string `json:"response"`
		Command  *struct {
			Name string `json:"name"`
			Data *struct {
				Groups []struct {
					Name    string   `json:"name"`
					Models  []string `json:"models"`
					Buckets []struct {
						ID                string   `json:"id"`
						Name              string   `json:"name"`
						Window            string   `json:"window"`
						RemainingFraction *float64 `json:"remaining_fraction"`
						ResetTime         string   `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if !decodeJSONFlexible(stdout, &env) {
		if strings.Contains(combinedLow, "not logged in") || strings.Contains(combinedLow, "unauthenticated") {
			base.Status = "degraded"
			base.Plan = "未登录"
			base.Note = "本机 Antigravity 尚未登录"
			return base
		}
		base.Status = "error"
		base.Note = "解析 Antigravity 额度输出失败"
		return base
	}

	var pools []QuotaPool
	if env.Command != nil && env.Command.Data != nil && len(env.Command.Data.Groups) > 0 {
		for _, g := range env.Command.Data.Groups {
			var wins []QuotaWindow
			for _, b := range g.Buckets {
				if b.RemainingFraction == nil {
					continue
				}
				id, lbl := normalizeAgyWindow(b.Window, b.ID, b.Name)
				pct := clampPct(int(math.Round(*b.RemainingFraction * 100)))
				wins = append(wins, QuotaWindow{
					ID:           id,
					Label:        lbl,
					RemainingPct: pct,
					ResetsAt:     normalizeResetISO(b.ResetTime),
					DurationMins: fixedQuotaWindowMinutes(id),
				})
			}
			if len(wins) == 0 {
				continue
			}
			sortQuotaWindows(wins)
			pools = append(pools, QuotaPool{
				Group:   shortenAgyGroup(g.Name),
				Models:  cleanQuotaModels(g.Models),
				Windows: wins,
			})
		}
	} else if strings.TrimSpace(env.Response) != "" {
		pools = parseAgyUsageTSV(env.Response)
	}

	if len(pools) == 0 {
		if strings.EqualFold(env.Status, "ERROR") || exitCode != 0 {
			base.Status = "error"
			base.Note = "上游额度接口返回异常"
			return base
		}
		base.Status = "degraded"
		base.Note = "暂无可用订阅窗口数据"
		return base
	}

	markCompactFullPools(pools)
	base.Status = "ok"
	base.Pools = pools
	return base
}

func parseAgyUsageTSV(resp string) []QuotaPool {
	order := []string{}
	byGroup := map[string][]QuotaWindow{}
	for _, raw := range strings.Split(resp, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		group := shortenAgyGroup(parts[0])
		id, lbl := normalizeAgyWindow("", "", parts[1])
		pctStr := strings.TrimSuffix(strings.TrimSpace(parts[2]), "%")
		pctFloat, err := strconv.ParseFloat(pctStr, 64)
		if err != nil {
			continue
		}
		var reset *string
		if len(parts) >= 4 {
			reset = normalizeResetISO(parts[3])
		}
		if _, exists := byGroup[group]; !exists {
			order = append(order, group)
		}
		byGroup[group] = append(byGroup[group], QuotaWindow{
			ID:           id,
			Label:        lbl,
			RemainingPct: clampPct(int(math.Round(pctFloat))),
			ResetsAt:     reset,
			DurationMins: fixedQuotaWindowMinutes(id),
		})
	}
	pools := make([]QuotaPool, 0, len(order))
	for _, g := range order {
		wins := byGroup[g]
		sortQuotaWindows(wins)
		pools = append(pools, QuotaPool{Group: g, Windows: wins})
	}
	return pools
}

func shortenAgyGroup(name string) string {
	t := strings.TrimSpace(name)
	low := strings.ToLower(t)
	switch {
	case low == "gemini models" || low == "gemini":
		return "Gemini"
	case strings.Contains(low, "claude") && strings.Contains(low, "gpt"):
		return "Claude / GPT"
	default:
		return t
	}
}

func normalizeAgyWindow(win, id, name string) (string, string) {
	w := strings.ToLower(strings.TrimSpace(win))
	lowID := strings.ToLower(strings.TrimSpace(id))
	lowName := strings.ToLower(strings.TrimSpace(name))
	switch {
	case w == "5h" || strings.Contains(lowID, "5h") || strings.Contains(lowName, "five hour") || strings.Contains(lowName, "5-hour"):
		return "5h", "5 小时"
	case w == "weekly" || strings.Contains(lowID, "weekly") || strings.Contains(lowName, "weekly"):
		return "weekly", "周额度"
	case w != "":
		return w, w
	case id != "":
		return id, orStr(strings.TrimSpace(name), id)
	default:
		return "window", orStr(strings.TrimSpace(name), "周期额度")
	}
}

func markCompactFullPools(pools []QuotaPool) {
	if len(pools) <= 1 {
		return
	}
	for i := 1; i < len(pools); i++ {
		allFullUnused := len(pools[i].Windows) > 0
		for _, w := range pools[i].Windows {
			if w.RemainingPct < 100 || w.ResetsAt != nil {
				allFullUnused = false
				break
			}
		}
		if allFullUnused {
			pools[i].CompactFull = true
		}
	}
}
