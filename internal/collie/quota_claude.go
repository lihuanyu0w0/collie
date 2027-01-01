package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------- Claude Code collector

func (qm *quotaManager) effectiveClaudeConfigDir(spec quotaCommandSpec) string {
	if spec.overridden && len(spec.env) > 0 {
		if v := strings.TrimSpace(spec.env["CLAUDE_CONFIG_DIR"]); v != "" {
			if strings.HasPrefix(v, "~/") {
				base := strings.TrimSpace(spec.env["HOME"])
				if base == "" {
					base = qm.home
				}
				if base != "" {
					return filepath.Join(base, v[2:])
				}
			}
			return v
		}
		if h := strings.TrimSpace(spec.env["HOME"]); h != "" {
			return filepath.Join(h, ".claude")
		}
	}
	return qm.claudeConfigDir
}

func (qm *quotaManager) collectClaude(ctx context.Context) AgentQuota {
	now := qm.now().UTC()
	nowStr := now.Format(time.RFC3339)
	spec := qm.resolveQuotaCommand("claude")
	if spec.bin == "" {
		if spec.overridden {
			return AgentQuota{
				Kind: "claude", Name: "Claude Code", Status: "error", Source: "cli",
				UpdatedAt: nowStr, Note: fmt.Sprintf("找不到 Claude Code 覆盖命令（%s）", spec.rawCommand),
			}
		}
		return AgentQuota{}
	}

	claudeDir := qm.effectiveClaudeConfigDir(spec)

	// 1. Check optional read-only statusLine cache file (written if the user opted in).
	// Skip the Hub-default cache when an engine override points to a different Claude config dir.
	if claudeDir == qm.claudeConfigDir {
		if ag, ok := qm.readClaudeStatuslineCache(now); ok {
			return ag
		}
	}

	// 2. Non-invasive read-only auth check (`claude auth status`, discarding all PII).
	cctx, cancel := context.WithTimeout(ctx, quotaStatusTimeout)
	defer cancel()
	cmdArgs := make([]string, 0, len(spec.args)+2)
	cmdArgs = append(cmdArgs, spec.args...)
	cmdArgs = append(cmdArgs, "auth", "status")
	cmd := exec.CommandContext(cctx, spec.bin, cmdArgs...)
	if d := darwinSafeSubprocessDir(qm.home); d != "" {
		cmd.Dir = d
	}
	baseEnv := sanitizePluginBaseEnv(os.Environ())
	if len(spec.env) > 0 {
		cmd.Env = mergePluginEnv(baseEnv, spec.env)
	} else {
		cmd.Env = baseEnv
	}
	cmd.WaitDelay = 500 * time.Millisecond
	out, err := cmd.Output()
	hasCustomAPI := claudeUsesCustomAPISettings(claudeDir)
	limitNote := scanClaudeRecentRateLimitNote(claudeDir, now)

	if err != nil && len(bytes.TrimSpace(out)) == 0 {
		if limitNote != "" {
			return AgentQuota{
				Kind: "claude", Name: "Claude Code", Plan: "订阅态", Status: "degraded",
				Source: "session", UpdatedAt: nowStr, Note: limitNote,
			}
		}
		if hasCustomAPI {
			return AgentQuota{
				Kind: "claude", Name: "Claude Code", Plan: "API / 网关模式", Status: "degraded",
				Source: "auth-status", UpdatedAt: nowStr, Note: "当前走 API 通道，无订阅周期窗口",
			}
		}
		return AgentQuota{
			Kind: "claude", Name: "Claude Code", Status: "optin", Source: "auth-status",
			UpdatedAt: nowStr, Note: "按对话被动同步 · 未开启状态行采集",
		}
	}
	return parseClaudeAuthStatus(out, hasCustomAPI, limitNote, nowStr)
}

func (qm *quotaManager) collectClaudeLocalOnly() (AgentQuota, bool) {
	now := qm.now().UTC()
	claudeDir := qm.effectiveClaudeConfigDir(qm.resolveQuotaCommand("claude"))
	if claudeDir == qm.claudeConfigDir {
		if ag, ok := qm.readClaudeStatuslineCache(now); ok {
			return ag, true
		}
	}
	if note := scanClaudeRecentRateLimitNote(claudeDir, now); note != "" {
		return AgentQuota{
			Kind: "claude", Name: "Claude Code", Plan: "订阅态", Status: "degraded",
			Source: "session", UpdatedAt: now.Format(time.RFC3339), Note: note,
		}, true
	}
	return AgentQuota{}, false
}

// readClaudeStatuslineCache reads an optional local JSON cache written by a
// user-enabled Claude Code statusLine hook without modifying ~/.claude/settings.json.
func (qm *quotaManager) readClaudeStatuslineCache(now time.Time) (AgentQuota, bool) {
	if qm.cacheDir == "" {
		return AgentQuota{}, false
	}
	fp := filepath.Join(qm.cacheDir, "claude-statusline.json")
	b, err := os.ReadFile(fp)
	if err != nil {
		return AgentQuota{}, false
	}
	return parseClaudeStatuslineJSON(b, now)
}

func parseClaudeStatuslineJSON(raw []byte, now time.Time) (AgentQuota, bool) {
	var st struct {
		Plan       string `json:"plan"`
		UpdatedAt  string `json:"updated_at"`
		RateLimits *struct {
			FiveHour *struct {
				UsedPercentage *float64 `json:"used_percentage"`
				ResetsAt       int64    `json:"resets_at"`
			} `json:"five_hour"`
			SevenDay *struct {
				UsedPercentage *float64 `json:"used_percentage"`
				ResetsAt       int64    `json:"resets_at"`
			} `json:"seven_day"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(raw, &st) != nil || st.RateLimits == nil {
		return AgentQuota{}, false
	}
	var wins []QuotaWindow
	if fh := st.RateLimits.FiveHour; fh != nil && fh.UsedPercentage != nil {
		var resets *string
		if fh.ResetsAt > 0 {
			s := time.Unix(fh.ResetsAt, 0).UTC().Format(time.RFC3339)
			resets = &s
		}
		wins = append(wins, QuotaWindow{
			ID:           "5h",
			Label:        "5 小时窗口",
			RemainingPct: clampPct(100 - int(math.Round(*fh.UsedPercentage))),
			ResetsAt:     resets,
			DurationMins: fixedQuotaWindowMinutes("5h"),
		})
	}
	if sd := st.RateLimits.SevenDay; sd != nil && sd.UsedPercentage != nil {
		var resets *string
		if sd.ResetsAt > 0 {
			s := time.Unix(sd.ResetsAt, 0).UTC().Format(time.RFC3339)
			resets = &s
		}
		wins = append(wins, QuotaWindow{
			ID:           "weekly",
			Label:        "7 天窗口",
			RemainingPct: clampPct(100 - int(math.Round(*sd.UsedPercentage))),
			ResetsAt:     resets,
			DurationMins: fixedQuotaWindowMinutes("weekly"),
		})
	}
	if len(wins) == 0 {
		return AgentQuota{}, false
	}
	updatedAt := st.UpdatedAt
	if updatedAt == "" {
		updatedAt = now.UTC().Format(time.RFC3339)
	}
	plan := formatPlanName(st.Plan)
	if plan != "" {
		plan += " · 状态行同步"
	} else {
		plan = "状态行同步"
	}
	return AgentQuota{
		Kind:      "claude",
		Name:      "Claude Code",
		Plan:      plan,
		Status:    "ok",
		Source:    "statusline",
		UpdatedAt: updatedAt,
		Pools:     []QuotaPool{{Group: "", Windows: wins}},
	}, true
}

func parseClaudeAuthStatus(raw []byte, hasCustomAPI bool, limitNote, updatedAt string) AgentQuota {
	base := AgentQuota{
		Kind:      "claude",
		Name:      "Claude Code",
		Source:    "auth-status",
		UpdatedAt: updatedAt,
	}
	var st struct {
		LoggedIn         bool   `json:"loggedIn"`
		AuthMethod       string `json:"authMethod"`
		APIProvider      string `json:"apiProvider"`
		SubscriptionType string `json:"subscriptionType"`
	}
	if !decodeJSONFlexible(raw, &st) {
		low := strings.ToLower(string(raw))
		if strings.Contains(low, "not logged in") || strings.Contains(low, "logged out") {
			base.Status = "degraded"
			base.Plan = "未登录"
			base.Note = "本机 Claude Code 尚未登录"
			return base
		}
		if hasCustomAPI {
			base.Status = "degraded"
			base.Plan = "API / 网关模式"
			base.Note = "当前走 API 通道，无订阅周期窗口"
			return base
		}
		base.Status = "optin"
		base.Plan = "订阅态"
		base.Note = orStr(limitNote, "按对话被动同步 · 未开启状态行采集")
		return base
	}

	if hasCustomAPI || (st.APIProvider != "" && !strings.EqualFold(st.APIProvider, "firstParty")) ||
		strings.Contains(strings.ToLower(st.AuthMethod), "api_key") {
		base.Status = "degraded"
		base.Plan = "API / 网关模式"
		base.Note = "当前走 API 通道，无订阅周期窗口"
		return base
	}
	if !st.LoggedIn {
		base.Status = "degraded"
		base.Plan = "未登录"
		base.Note = "本机 Claude Code 尚未登录"
		return base
	}

	plan := formatPlanName(st.SubscriptionType)
	if plan == "" {
		plan = "订阅态"
	}
	base.Plan = plan
	if limitNote != "" {
		base.Status = "degraded"
		base.Source = "session"
		base.Note = limitNote
		return base
	}
	base.Status = "optin"
	base.Note = "按对话被动同步 · 未开启状态行采集"
	return base
}

// claudeUsesCustomAPISettings inspects ~/.claude/settings.json read-only to check
// whether a custom gateway or API key env override is configured (never exposes values).
func claudeUsesCustomAPISettings(configDir string) bool {
	if os.Getenv("ANTHROPIC_BASE_URL") != "" || os.Getenv("ANTHROPIC_API_KEY") != "" {
		return true
	}
	if configDir == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(configDir, "settings.json"))
	if err != nil {
		return false
	}
	var cfg struct {
		Env map[string]string `json:"env"`
	}
	if json.Unmarshal(b, &cfg) != nil {
		return false
	}
	return strings.TrimSpace(cfg.Env["ANTHROPIC_BASE_URL"]) != "" ||
		strings.TrimSpace(cfg.Env["ANTHROPIC_API_KEY"]) != ""
}

var claudeLimitHitRe = regexp.MustCompile(`(?i)(you'?ve hit your (?:usage |session |weekly )?limit[^"\n]{0,60}|usage limit reached[^"\n]{0,60}|rate limit[^"\n]{0,40}resets [^"\n]{0,32})`)

// scanClaudeRecentRateLimitNote scans the tails of the most recent local Claude
// session transcripts (within 5h) to detect an explicit rate-limit hit without
// modifying any files or hitting network endpoints. Project directories are
// ordered by mtime descending with early stopping so large historical archives
// never trigger a full directory tree walk.
func scanClaudeRecentRateLimitNote(configDir string, now time.Time) string {
	if configDir == "" {
		return ""
	}
	projectsDir := filepath.Join(configDir, "projects")
	if tccPermGuard.isDenied(projectsDir) {
		return ""
	}
	cutoff := now.Add(-5 * time.Hour)
	staleCutoff := now.Add(-48 * time.Hour)
	deadline := time.Now().Add(claudeFallbackScanBudget)
	type cand struct {
		path string
		mod  time.Time
		size int64
	}
	const (
		maxRecentFiles = 3
		maxStaleDirs   = 16
	)
	var files []cand
	staleChecked := 0
	for _, dir := range claudeProjectSubdirsSorted(projectsDir, time.Time{}) {
		if time.Now().After(deadline) {
			break
		}
		if !dir.mod.IsZero() && dir.mod.Before(cutoff) {
			if len(files) >= maxRecentFiles {
				break
			}
			if dir.mod.Before(staleCutoff) {
				staleChecked++
				if staleChecked > maxStaleDirs {
					break
				}
			}
		}
		entries, err := tccPermGuard.readDir(dir.path)
		if err != nil {
			continue
		}
		for i, d := range entries {
			if i&31 == 31 && time.Now().After(deadline) {
				break
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
				continue
			}
			if fi, e := d.Info(); e == nil && fi.Size() > 0 && fi.ModTime().After(cutoff) {
				files = append(files, cand{path: filepath.Join(dir.path, d.Name()), mod: fi.ModTime(), size: fi.Size()})
			}
		}
	}
	if len(files) == 0 {
		return ""
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	limit := min(len(files), maxRecentFiles)
	for _, f := range files[:limit] {
		if note := extractClaudeLimitFromTranscript(f.path, f.size); note != "" {
			return note
		}
	}
	return ""
}

func extractClaudeLimitFromTranscript(path string, size int64) string {
	f, err := tccPermGuard.open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const tail = 64 << 10
	if size > tail {
		_, _ = f.Seek(size-tail, io.SeekStart)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return ""
	}
	lines := bytes.Split(data, []byte{'\n'})
	// Only check the last few events; if the user already resumed successfully after a limit hit, ignore stale hits.
	checked := 0
	for i := len(lines) - 1; i >= 0 && checked < 10; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		checked++
		var ev struct {
			Type      string `json:"type"`
			IsAPIWait bool   `json:"isApiErrorMessage"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		// A normal non-error assistant message after the hit means quota recovered.
		if ev.Type == "assistant" && !ev.IsAPIWait && !bytes.Contains(bytes.ToLower(ev.Message.Content), []byte("limit")) {
			return ""
		}
		if m := claudeLimitHitRe.FindString(string(ev.Message.Content)); m != "" {
			clean := strings.TrimSpace(strings.ReplaceAll(m, `\n`, " "))
			if len([]rune(clean)) > 80 {
				clean = string([]rune(clean)[:80]) + "…"
			}
			return "近期会话触及限额：" + clean
		}
	}
	return ""
}
