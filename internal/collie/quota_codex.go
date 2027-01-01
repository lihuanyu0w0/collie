package collie

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------- Codex collector

type codexRateWindowRaw struct {
	UsedPercent        *float64 `json:"usedPercent"`
	UsedPercentSnake   *float64 `json:"used_percent"`
	WindowDurationMins int      `json:"windowDurationMins"`
	WindowDurationSnk  int      `json:"window_duration_mins"`
	ResetsAt           int64    `json:"resetsAt"`
	ResetsAtSnake      int64    `json:"resets_at"`
}

func (w *codexRateWindowRaw) usedPct() (float64, bool) {
	if w == nil {
		return 0, false
	}
	if w.UsedPercent != nil {
		return *w.UsedPercent, true
	}
	if w.UsedPercentSnake != nil {
		return *w.UsedPercentSnake, true
	}
	return 0, false
}

func (w *codexRateWindowRaw) durationMins() int {
	if w == nil {
		return 0
	}
	if w.WindowDurationMins > 0 {
		return w.WindowDurationMins
	}
	return w.WindowDurationSnk
}

func (w *codexRateWindowRaw) resetsUnix() int64 {
	if w == nil {
		return 0
	}
	if w.ResetsAt > 0 {
		return w.ResetsAt
	}
	return w.ResetsAtSnake
}

type codexRateLimitsRaw struct {
	LimitID              string              `json:"limitId"`
	LimitIDSnake         string              `json:"limit_id"`
	LimitName            string              `json:"limitName"`
	LimitNameSnake       string              `json:"limit_name"`
	NormalModelSlug      string              `json:"normalModelSlug"`
	NormalModelSlugSnake string              `json:"normal_model_slug"`
	Primary              *codexRateWindowRaw `json:"primary"`
	Secondary            *codexRateWindowRaw `json:"secondary"`
	Credits              *struct {
		HasCredits bool `json:"hasCredits"`
		Unlimited  bool `json:"unlimited"`
	} `json:"credits"`
	PlanType      string `json:"planType"`
	PlanTypeSnake string `json:"plan_type"`
}

func (r *codexRateLimitsRaw) plan() string {
	if r == nil {
		return ""
	}
	return formatPlanName(orStr(r.PlanType, r.PlanTypeSnake))
}

func (r *codexRateLimitsRaw) limitID() string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(orStr(r.LimitID, r.LimitIDSnake))
}

func (r *codexRateLimitsRaw) limitName() string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(orStr(r.LimitName, r.LimitNameSnake))
}

func (r *codexRateLimitsRaw) modelSlug() string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(orStr(r.NormalModelSlug, r.NormalModelSlugSnake))
}

func (qm *quotaManager) collectCodex(ctx context.Context) AgentQuota {
	nowStr := qm.now().UTC().Format(time.RFC3339)
	spec := qm.resolveQuotaCommand("codex")
	if spec.bin == "" {
		if spec.overridden {
			return AgentQuota{
				Kind: "codex", Name: "Codex", Status: "error", Source: "cli",
				UpdatedAt: nowStr, Note: fmt.Sprintf("找不到 Codex 覆盖命令（%s）", spec.rawCommand),
			}
		}
		return AgentQuota{}
	}
	codexHome := qm.effectiveCodexHome(spec)
	if codexUsesCustomProviderSettings(codexHome) {
		return AgentQuota{
			Kind: "codex", Name: "Codex", Plan: "API / 网关模式", Status: "degraded",
			Source: "config", UpdatedAt: nowStr, Note: "当前走 API 通道，无订阅周期窗口",
		}
	}
	cctx, cancel := context.WithTimeout(ctx, qm.getCodexTimeout())
	defer cancel()

	raw, err := fetchCodexAppServerRateLimitsWithSpec(cctx, spec.bin, spec.args, spec.env)
	timedOut := errors.Is(cctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded)
	if err == nil && len(raw) > 0 {
		ag := parseCodexAppServerRateLimits(raw, nowStr)
		if ag.Status == "ok" {
			return ag
		}
		// If app-server returned null windows, try 0ms rollout JSONL fallback before degrading.
		if local, ok := qm.collectCodexRolloutOnlyForHome(codexHome); ok {
			return local
		}
		return ag
	}
	// app-server failed or timed out: try 0ms local rollout JSONL fallback.
	if local, ok := qm.collectCodexRolloutOnlyForHome(codexHome); ok {
		return local
	}
	note := "读取 Codex 额度超时或服务不可用"
	if timedOut {
		note = "读取 Codex 额度超时"
	}
	return AgentQuota{
		Kind: "codex", Name: "Codex", Status: "error", Source: "app-server",
		UpdatedAt: nowStr, Note: note, timedOut: timedOut,
	}
}

func (qm *quotaManager) effectiveCodexHome(spec quotaCommandSpec) string {
	if spec.overridden && len(spec.env) > 0 {
		if v := strings.TrimSpace(spec.env["CODEX_HOME"]); v != "" {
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
			return filepath.Join(h, ".codex")
		}
	}
	return qm.codexHome
}

func (qm *quotaManager) collectCodexRolloutOnly() (AgentQuota, bool) {
	return qm.collectCodexRolloutOnlyForHome(qm.effectiveCodexHome(qm.resolveQuotaCommand("codex")))
}

func (qm *quotaManager) collectCodexRolloutOnlyForHome(codexHome string) (AgentQuota, bool) {
	if codexUsesCustomProviderSettings(codexHome) {
		return AgentQuota{}, false
	}
	rl, modTime, ok := readCodexRolloutRateLimits(codexHome)
	if !ok || rl == nil {
		return AgentQuota{}, false
	}
	updatedAt := qm.now().UTC().Format(time.RFC3339)
	if !modTime.IsZero() {
		updatedAt = modTime.UTC().Format(time.RFC3339)
	}
	ag := buildCodexAgentQuota(rl, "session", updatedAt)
	if ag.Status != "ok" {
		return AgentQuota{}, false
	}
	return ag, true
}

// codexUsesCustomProviderSettings inspects OPENAI_BASE_URL, CODEX_HOME/config.toml,
// and CODEX_HOME/auth.json read-only to check whether Codex CLI is routed to a
// custom provider / API gateway rather than OpenAI's ChatGPT subscription backend
// (never mutates user config or exposes secrets).
func codexUsesCustomProviderSettings(codexHome string) bool {
	if base := strings.TrimSpace(os.Getenv("OPENAI_BASE_URL")); base != "" && !isOfficialCodexChatGPTBaseURL(base) {
		return true
	}
	if codexHome == "" {
		return false
	}
	if b, err := os.ReadFile(filepath.Join(codexHome, "config.toml")); err == nil {
		if codexConfigUsesCustomProvider(string(b)) {
			return true
		}
	}
	return codexAuthModeIsAPIKey(codexHome)
}

func isOfficialCodexChatGPTBaseURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "chatgpt.com" || host == "www.chatgpt.com" || host == "chat.openai.com"
}

func codexAuthModeIsAPIKey(codexHome string) bool {
	b, err := os.ReadFile(filepath.Join(codexHome, "auth.json"))
	if err != nil {
		return false
	}
	var auth struct {
		AuthMode string `json:"auth_mode"`
	}
	if json.Unmarshal(b, &auth) != nil {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(auth.AuthMode))
	return mode == "apikey" || mode == "api_key"
}

func codexConfigUsesCustomProvider(raw string) bool {
	type profileCfg struct{ provider, baseURL, authMethod string }
	var (
		activeProfile string
		top           profileCfg
		profiles      = map[string]*profileCfg{}
		openaiBaseURL string
		openaiNoAuth  bool
		openaiToken   bool
		section       []string
		inArrayTable  bool
	)
	applyProfile := func(p *profileCfg, key, val string) {
		switch key {
		case "model_provider":
			p.provider = unquoteTOMLValue(val)
		case "openai_base_url":
			p.baseURL = unquoteTOMLValue(val)
		case "preferred_auth_method":
			p.authMethod = unquoteTOMLValue(val)
		}
	}

	for _, rawLine := range strings.Split(raw, "\n") {
		line := strings.TrimSpace(stripTOMLComment(rawLine))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]]") {
			section, inArrayTable = nil, true
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section, inArrayTable = parseTOMLTablePath(line[1:len(line)-1]), false
			continue
		}
		if inArrayTable {
			continue
		}
		kRaw, vRaw, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		kParts := parseTOMLTablePath(kRaw)
		if len(kParts) == 0 {
			continue
		}
		full := append(slices.Clone(section), kParts...)
		switch {
		case len(full) == 1 && full[0] == "profile":
			activeProfile = unquoteTOMLValue(vRaw)
		case len(full) == 1:
			applyProfile(&top, full[0], vRaw)
		case len(full) == 3 && full[0] == "profiles":
			p := profiles[full[1]]
			if p == nil {
				p = &profileCfg{}
				profiles[full[1]] = p
			}
			applyProfile(p, full[2], vRaw)
		case len(full) == 3 && full[0] == "model_providers" && strings.EqualFold(full[1], "openai"):
			switch full[2] {
			case "base_url":
				openaiBaseURL = unquoteTOMLValue(vRaw)
			case "requires_openai_auth":
				openaiNoAuth = strings.EqualFold(strings.TrimSpace(vRaw), "false")
			case "experimental_bearer_token":
				openaiToken = unquoteTOMLValue(vRaw) != ""
			}
		}
	}

	eff := top
	if p := profiles[activeProfile]; activeProfile != "" && p != nil {
		eff.provider = orStr(p.provider, eff.provider)
		eff.baseURL = orStr(p.baseURL, eff.baseURL)
		eff.authMethod = orStr(p.authMethod, eff.authMethod)
	}
	if m := strings.ToLower(strings.TrimSpace(eff.authMethod)); m == "apikey" || m == "api_key" {
		return true
	}
	if strings.TrimSpace(eff.baseURL) != "" && !isOfficialCodexChatGPTBaseURL(eff.baseURL) {
		return true
	}
	if p := strings.ToLower(strings.TrimSpace(eff.provider)); p != "" && p != "openai" {
		return true
	}
	return openaiNoAuth || openaiToken || (strings.TrimSpace(openaiBaseURL) != "" && !isOfficialCodexChatGPTBaseURL(openaiBaseURL))
}

func stripTOMLComment(line string) string {
	var inSingle, inDouble, escaped bool
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case inDouble:
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inDouble = false
			}
		case inSingle:
			if c == '\'' {
				inSingle = false
			}
		default:
			if c == '"' {
				inDouble = true
			} else if c == '\'' {
				inSingle = true
			} else if c == '#' {
				return line[:i]
			}
		}
	}
	return line
}

func parseTOMLTablePath(raw string) []string {
	var parts []string
	var cur strings.Builder
	var inSingle, inDouble, escaped bool
	flush := func() {
		if s := unquoteTOMLValue(cur.String()); s != "" {
			parts = append(parts, s)
		}
		cur.Reset()
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case inDouble:
			cur.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inDouble = false
			}
		case inSingle:
			cur.WriteByte(c)
			if c == '\'' {
				inSingle = false
			}
		default:
			if c == '.' {
				flush()
				continue
			}
			if c == '"' {
				inDouble = true
			} else if c == '\'' {
				inSingle = true
			}
			cur.WriteByte(c)
		}
	}
	flush()
	return parts
}

func unquoteTOMLValue(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return strings.TrimSpace(u)
		}
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

// fetchCodexAppServerRateLimits queries a short-lived `codex app-server --listen stdio://`
// for `account/rateLimits/read` (with excludeResetCreditDetails: true).
func fetchCodexAppServerRateLimits(ctx context.Context, bin string) (json.RawMessage, error) {
	return fetchCodexAppServerRateLimitsWithSpec(ctx, bin, nil, nil)
}

func fetchCodexAppServerRateLimitsWithSpec(ctx context.Context, bin string, prefixArgs []string, env map[string]string) (json.RawMessage, error) {
	cmdArgs := make([]string, 0, len(prefixArgs)+3)
	cmdArgs = append(cmdArgs, prefixArgs...)
	cmdArgs = append(cmdArgs, "app-server", "--listen", "stdio://")
	cmd := exec.CommandContext(ctx, bin, cmdArgs...)
	if d := darwinSafeSubprocessDir(""); d != "" {
		cmd.Dir = d
	}
	baseEnv := sanitizePluginBaseEnv(os.Environ())
	if len(env) > 0 {
		cmd.Env = mergePluginEnv(baseEnv, env)
	} else {
		cmd.Env = baseEnv
	}
	cmd.WaitDelay = 500 * time.Millisecond
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		in.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	send := func(v any) error {
		_, e := in.Write(append(jsonNoEscape(v), '\n'))
		return e
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 256<<10), 4<<20)
	wait := func(id int) (json.RawMessage, error) {
		for sc.Scan() {
			var m struct {
				ID     *int            `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(sc.Bytes(), &m) != nil || m.ID == nil || *m.ID != id || m.Method != "" {
				continue
			}
			if m.Error != nil {
				return nil, errors.New(m.Error.Message)
			}
			return m.Result, nil
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
		return nil, io.EOF
	}

	if err := send(map[string]any{
		"id":     1,
		"method": "initialize",
		"params": map[string]any{"clientInfo": map[string]any{"name": "collie", "version": "1"}},
	}); err != nil {
		return nil, err
	}
	if _, err := wait(1); err != nil {
		return nil, err
	}
	if err := send(map[string]any{"method": "initialized", "params": map[string]any{}}); err != nil {
		return nil, err
	}
	if err := send(map[string]any{
		"id":     2,
		"method": "account/rateLimits/read",
		"params": map[string]any{"excludeResetCreditDetails": true},
	}); err != nil {
		return nil, err
	}
	return wait(2)
}

func parseCodexAppServerRateLimits(resultRaw []byte, updatedAt string) AgentQuota {
	var env struct {
		RateLimits          *codexRateLimitsRaw            `json:"rateLimits"`
		RateLimitsByLimitID map[string]*codexRateLimitsRaw `json:"rateLimitsByLimitId"`
	}
	if json.Unmarshal(resultRaw, &env) != nil {
		return AgentQuota{
			Kind: "codex", Name: "Codex", Status: "error", Source: "app-server",
			UpdatedAt: updatedAt, Note: "解析 Codex 额度响应失败",
		}
	}
	rl := env.RateLimits
	primaryKey := ""
	if rl != nil {
		primaryKey = rl.limitID()
	}
	if rl == nil || (rl.Primary == nil && rl.Secondary == nil) {
		for _, k := range sortedMapKeys(env.RateLimitsByLimitID) {
			cand := env.RateLimitsByLimitID[k]
			if cand != nil && (cand.Primary != nil || cand.Secondary != nil) {
				rl = cand
				primaryKey = orStr(cand.limitID(), k)
				break
			}
		}
	}
	ag := buildCodexAgentQuota(rl, "app-server", updatedAt)
	if ag.Status != "ok" || len(env.RateLimitsByLimitID) == 0 {
		return ag
	}
	seenKeys := map[string]bool{}
	if primaryKey != "" {
		seenKeys[strings.ToLower(primaryKey)] = true
	} else {
		seenKeys["codex"] = true
	}
	for _, k := range sortedMapKeys(env.RateLimitsByLimitID) {
		cand := env.RateLimitsByLimitID[k]
		if cand == nil {
			continue
		}
		cid := orStr(cand.limitID(), k)
		if seenKeys[strings.ToLower(cid)] || seenKeys[strings.ToLower(k)] {
			continue
		}
		wins := codexWindowsFromRaw(cand)
		if len(wins) == 0 {
			continue
		}
		seenKeys[strings.ToLower(cid)] = true
		seenKeys[strings.ToLower(k)] = true
		group := orStr(cand.limitName(), orStr(cand.modelSlug(), cid))
		if strings.EqualFold(group, "codex") && len(ag.Pools) > 0 && ag.Pools[0].Group == "" {
			continue
		}
		ag.Pools = append(ag.Pools, QuotaPool{
			Group:   group,
			Models:  cleanQuotaModels([]string{cand.modelSlug()}),
			Windows: wins,
		})
	}
	return ag
}

func codexWindowsFromRaw(rl *codexRateLimitsRaw) []QuotaWindow {
	if rl == nil {
		return nil
	}
	var wins []QuotaWindow
	addWin := func(rw *codexRateWindowRaw, fallbackID, fallbackLabel string) {
		used, ok := rw.usedPct()
		if !ok {
			return
		}
		mins := max(0, rw.durationMins())
		id, label := codexWindowLabel(mins, fallbackID, fallbackLabel)
		var resets *string
		if ts := rw.resetsUnix(); ts > 0 {
			s := time.Unix(ts, 0).UTC().Format(time.RFC3339)
			resets = &s
		}
		wins = append(wins, QuotaWindow{
			ID:           id,
			Label:        label,
			RemainingPct: clampPct(100 - int(math.Round(used))),
			ResetsAt:     resets,
			DurationMins: mins,
		})
	}
	addWin(rl.Primary, "primary", "主窗口")
	addWin(rl.Secondary, "secondary", "周额度")
	sortQuotaWindows(wins)
	return wins
}

func buildCodexAgentQuota(rl *codexRateLimitsRaw, source, updatedAt string) AgentQuota {
	base := AgentQuota{
		Kind:      "codex",
		Name:      "Codex",
		Source:    source,
		UpdatedAt: updatedAt,
	}
	if rl == nil {
		base.Status = "degraded"
		base.Plan = "API 模式"
		base.Note = "当前走 API 计费，无订阅周期窗口"
		return base
	}
	base.Plan = rl.plan()
	wins := codexWindowsFromRaw(rl)

	if len(wins) == 0 {
		base.Status = "degraded"
		if rl.Credits != nil && rl.Credits.Unlimited {
			base.Plan = orStr(base.Plan, "无限额度")
			base.Note = "当前套餐无周期窗口限制"
		} else {
			base.Plan = orStr(base.Plan, "API 模式")
			base.Note = "当前走 API 计费，无订阅周期窗口"
		}
		return base
	}

	base.Status = "ok"
	base.Pools = []QuotaPool{{
		Group:   "",
		Models:  cleanQuotaModels([]string{rl.modelSlug()}),
		Windows: wins,
	}}
	return base
}

func codexWindowLabel(mins int, fallbackID, fallbackLabel string) (string, string) {
	switch {
	case mins <= 0:
		return fallbackID, fallbackLabel
	case mins >= 240 && mins <= 360:
		return "5h", "5 小时窗口"
	case mins >= 9000 && mins <= 11520:
		return "weekly", "周额度"
	case mins >= 40000 && mins <= 46080:
		return "30d", "30 天窗口"
	case mins < 60:
		return fmt.Sprintf("%dm", mins), fmt.Sprintf("%d 分钟窗口", mins)
	case mins < 1440:
		h := int(math.Round(float64(mins) / 60))
		return fmt.Sprintf("%dh", h), fmt.Sprintf("%d 小时窗口", h)
	default:
		d := int(math.Round(float64(mins) / 1440))
		return fmt.Sprintf("%dd", d), fmt.Sprintf("%d 天窗口", d)
	}
}

// readCodexRolloutRateLimits performs a 0ms local read of the newest
// ~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl files looking for
// token_count.rate_limits, traversing dates newest-first and stopping as soon
// as the newest 5 non-empty rollout files have been collected.
func readCodexRolloutRateLimits(codexHome string) (*codexRateLimitsRaw, time.Time, bool) {
	if codexHome == "" {
		return nil, time.Time{}, false
	}
	type cand struct {
		path string
		mod  time.Time
		size int64
	}
	const maxCandidates = 5
	var files []cand
	walkCodexRolloutsRecent(codexHome, time.Time{}, func(p string, d os.DirEntry) bool {
		if fi, err := d.Info(); err == nil && fi.Size() > 0 {
			files = append(files, cand{path: p, mod: fi.ModTime(), size: fi.Size()})
			if len(files) >= maxCandidates {
				return false
			}
		}
		return true
	})
	if len(files) == 0 {
		return nil, time.Time{}, false
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for _, f := range files {
		if rl, ts, ok := parseCodexRolloutFileRateLimits(f.path, f.size, f.mod); ok {
			return rl, ts, true
		}
	}
	return nil, time.Time{}, false
}

func parseCodexRolloutFileRateLimits(path string, size int64, mod time.Time) (*codexRateLimitsRaw, time.Time, bool) {
	f, err := tccPermGuard.open(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	defer f.Close()
	const tail = 512 << 10
	if size > tail {
		_, _ = f.Seek(size-tail, io.SeekStart)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, time.Time{}, false
	}
	lines := bytes.Split(data, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 || !bytes.Contains(line, []byte(`"token_count"`)) || !bytes.Contains(line, []byte(`"rate_limits"`)) {
			continue
		}
		var ev struct {
			Timestamp string `json:"timestamp"`
			Payload   struct {
				Type       string              `json:"type"`
				RateLimits *codexRateLimitsRaw `json:"rate_limits"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.Payload.Type != "token_count" || ev.Payload.RateLimits == nil {
			continue
		}
		rl := ev.Payload.RateLimits
		if rl.Primary == nil && rl.Secondary == nil {
			continue
		}
		ts := mod
		if ev.Timestamp != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, ev.Timestamp); err == nil {
				ts = parsed
			}
		}
		return rl, ts, true
	}
	return nil, time.Time{}, false
}
