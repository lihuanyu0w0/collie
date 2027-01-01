package collie

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Account-level subscription quota collection & caching.
//
// Design guardrails:
//   - Zero model token consumption: never invokes inference endpoints or creates
//     agent conversations.
//   - Zero mutation of user agent configs (~/.claude/settings.json, ~/.codex/config.toml).
//   - Zero scraping of private OAuth APIs or credential/PII leakage (emails,
//     account IDs, org IDs, tokens, and local paths are never persisted or emitted).
//   - Zero idle polling: refreshes only on demand (GET /api/quota when stale > 3m),
//     explicit manual refresh (POST /api/quota/refresh with 30s cooldown), or
//     debounced workerSettled events.

const (
	quotaCacheTTL             = 3 * time.Minute
	quotaRefreshCooldown      = 30 * time.Second
	quotaWorkerDebounce       = 5 * time.Minute
	quotaAgyFailureBackoff    = 30 * time.Minute
	quotaCLITimeout           = 40 * time.Second // legacy alias; agy/codex use graded timeouts below
	quotaAgyTimeout           = 40 * time.Second
	quotaCodexTimeout         = 35 * time.Second
	quotaStatusTimeout        = 8 * time.Second
	quotaCursorTimeout        = 5 * time.Second
	quotaAllRefreshTimeout    = 75 * time.Second
	quotaWorkerRefreshTimeout = 65 * time.Second
	quotaRetryTimeout         = 20 * time.Second
	quotaRetryBackoff         = 500 * time.Millisecond
	quotaRemoteFetchTimeout   = 8 * time.Second
	quotaRemoteRefreshTimeout = 60 * time.Second
	quotaCursorConsoleURL     = "https://cursor.com/settings"
	quotaRecentWorkerWindow   = 7 * 24 * time.Hour
	quotaRecentWorkerMaxItems = 64
)

var quotaAgentOrder = []string{"agy", "codex", "claude", "cursor"}

// QuotaSnapshot is the normalized, PII-free response returned by GET /api/quota,
// POST /api/quota/refresh, and pushed over /api/events ("event: quota").
// When queried with ?machine=all on a hub, Machines contains one grouped entry
// per online machine (local hub first, followed by connected remote nodes).
type QuotaSnapshot struct {
	UpdatedAt          string               `json:"updated_at,omitempty"`
	Stale              bool                 `json:"stale,omitempty"`
	Refreshing         bool                 `json:"refreshing,omitempty"`
	RefreshCooldownSec int                  `json:"refresh_cooldown_sec,omitempty"`
	Agents             []AgentQuota         `json:"agents"`
	Machines           []MachineQuota       `json:"machines,omitempty"`
	TokenUsage         *QuotaTokenUsage     `json:"token_usage,omitempty"`
	UsageLink          *QuotaUsageLink      `json:"usage_link,omitempty"`
	RecentWorkerUsage  []QuotaWorkerUsage   `json:"recent_worker_usage,omitempty"`
	Trigger            *QuotaTriggerSummary `json:"trigger,omitempty"`
	DispatchTrigger    *QuotaTriggerSummary `json:"dispatch_trigger,omitempty"`
}

// QuotaTriggerSummary is a compact server-projected summary for cold-boot
// quota ring & low/exhausted composer alert rendering before /quota.js loads.
type QuotaTriggerSummary struct {
	Min      int    `json:"min"`
	Over     bool   `json:"over,omitempty"`
	Level    string `json:"level"`
	Kind     string `json:"kind,omitempty"`
	Scope    string `json:"scope,omitempty"`
	Fallback bool   `json:"fallback,omitempty"`
}

// QuotaWorkerUsage summarizes recent worker dispatch frequency for a single
// (machine, kind, quota_kind, model) tuple within the trailing 7-day window.
// Display points to the resolved window used to prioritize frequently used
// pools when the active router engine exposes no rolling quota of its own.
type QuotaWorkerUsage struct {
	Kind       string              `json:"kind"`
	QuotaKind  string              `json:"quota_kind,omitempty"`
	Model      string              `json:"model,omitempty"`
	Machine    string              `json:"machine,omitempty"`
	Count      int                 `json:"count"`
	LastUsedAt string              `json:"last_used_at,omitempty"`
	Display    *quotaWorkerDisplay `json:"display,omitempty"`
}

// MachineQuota groups one machine's subscription quota snapshot so multi-machine
// views never overwrite agents across hosts.
type MachineQuota struct {
	Machine            string           `json:"machine"`
	Name               string           `json:"name"`
	Local              bool             `json:"local,omitempty"`
	Online             bool             `json:"online"`
	UpdatedAt          string           `json:"updated_at,omitempty"`
	Stale              bool             `json:"stale,omitempty"`
	Refreshing         bool             `json:"refreshing,omitempty"`
	RefreshCooldownSec int              `json:"refresh_cooldown_sec,omitempty"`
	Error              string           `json:"error,omitempty"`
	Agents             []AgentQuota     `json:"agents"`
	TokenUsage         *QuotaTokenUsage `json:"token_usage,omitempty"`
}

// AgentQuota describes one installed agent's normalized subscription quota state.
type AgentQuota struct {
	Kind       string             `json:"kind"`
	Name       string             `json:"name"`
	Plan       string             `json:"plan,omitempty"`
	Status     string             `json:"status"` // "ok" | "degraded" | "optin" | "external" | "error"
	Source     string             `json:"source,omitempty"`
	UpdatedAt  string             `json:"updated_at,omitempty"`
	Stale      bool               `json:"stale,omitempty"`
	Note       string             `json:"note,omitempty"`
	LinkText   string             `json:"link_text,omitempty"`
	LinkURL    string             `json:"link_url,omitempty"`
	AgentKinds []string           `json:"agent_kinds,omitempty"`
	Pools      []QuotaPool        `json:"pools,omitempty"`
	Display    *quotaAgentDisplay `json:"display,omitempty"`

	timedOut    bool // internal marker: collection hit timeout (drives 1x retry & stale cache note)
	fromBackoff bool // internal marker: served from failure backoff cooldown without spawning a probe
}

// QuotaPool groups related rolling windows (e.g. Antigravity Gemini vs Claude/GPT).
type QuotaPool struct {
	Group       string        `json:"group,omitempty"`
	Models      []string      `json:"models,omitempty"`
	CompactFull bool          `json:"compact_full,omitempty"`
	Windows     []QuotaWindow `json:"windows"`
}

// QuotaWindow is one rolling quota window normalized to remaining percentage (0..100).
type QuotaWindow struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Model        string   `json:"model,omitempty"`
	Models       []string `json:"models,omitempty"`
	RemainingPct int      `json:"remaining_pct"`
	ResetsAt     *string  `json:"resets_at,omitempty"`
	DurationMins int      `json:"duration_mins,omitempty"`
	Enforcing    bool     `json:"enforcing,omitempty"`
	Over         bool     `json:"over,omitempty"`
}

type quotaCollectorFunc func(ctx context.Context) AgentQuota

type quotaFlight struct {
	done chan struct{}
}

type quotaManager struct {
	mu                   sync.Mutex
	home                 string
	collieDir            string
	cacheDir             string
	codexHome            string
	claudeConfigDir      string
	pluginMgr            *LocalPluginManager
	lazyPluginMu         sync.Mutex
	lazyPluginDir        string
	lazyPluginMgr        *LocalPluginManager
	tokenUsage           *tokenUsageCollector
	now                  func() time.Time
	detect               func() []string
	engineOverride       func(canonKind string) (EngineLaunchOverride, bool)
	collectors           map[string]quotaCollectorFunc
	pluginCollect        func(ctx context.Context, forceRefresh bool) []pluginQuotaProbeResult
	pluginCollectOne     func(ctx context.Context, kind string, forceRefresh bool) (pluginQuotaProbeResult, bool)
	ttl                  time.Duration
	cooldown             time.Duration
	workerDebounce       time.Duration
	agyFailureBackoff    time.Duration
	agyTimeout           time.Duration
	codexTimeout         time.Duration
	allRefreshTimeout    time.Duration
	workerRefreshTimeout time.Duration
	retryTimeout         time.Duration
	retryBackoff         time.Duration

	loaded            bool
	snapshot          QuotaSnapshot
	fetchedAt         time.Time
	lastManualAt      time.Time
	lastWorkerRefresh map[string]time.Time
	agyBackoffUntil   time.Time
	agyBackoffCredSig string
	agyBackoffResult  AgentQuota
	inFlight          *quotaFlight
	agentFlights      map[string]*quotaFlight
	subs              map[chan struct{}]struct{}
}

func newQuotaManager(home, dataDir string) *quotaManager {
	cacheDir := ""
	if dataDir != "" {
		cacheDir = filepath.Join(dataDir, "cache")
	}
	qm := &quotaManager{
		home:                 home,
		collieDir:            dataDir,
		cacheDir:             cacheDir,
		codexHome:            envOr("CODEX_HOME", filepath.Join(home, ".codex")),
		claudeConfigDir:      envOr("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude")),
		now:                  time.Now,
		ttl:                  quotaCacheTTL,
		cooldown:             quotaRefreshCooldown,
		workerDebounce:       quotaWorkerDebounce,
		agyFailureBackoff:    quotaAgyFailureBackoff,
		agyTimeout:           quotaAgyTimeout,
		codexTimeout:         quotaCodexTimeout,
		allRefreshTimeout:    quotaAllRefreshTimeout,
		workerRefreshTimeout: quotaWorkerRefreshTimeout,
		retryTimeout:         quotaRetryTimeout,
		retryBackoff:         quotaRetryBackoff,
		snapshot:             QuotaSnapshot{Agents: []AgentQuota{}},
		lastWorkerRefresh:    map[string]time.Time{},
		agentFlights:         map[string]*quotaFlight{},
		subs:                 map[chan struct{}]struct{}{},
	}
	qm.detect = func() []string {
		return qm.detectAgents()
	}
	qm.collectors = map[string]quotaCollectorFunc{
		"agy":    qm.collectAgy,
		"codex":  qm.collectCodex,
		"claude": qm.collectClaude,
		"cursor": qm.collectCursor,
	}
	qm.tokenUsage = newTokenUsageCollector(qm.tokenUsageRoots, qm.nowTime)
	return qm
}

func (qm *quotaManager) nowTime() time.Time {
	qm.mu.Lock()
	fn := qm.now
	qm.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

func (qm *quotaManager) tokenUsageRoots() tokenUsageRoots {
	qm.mu.Lock()
	r := tokenUsageRoots{
		home:            qm.home,
		collieDir:       qm.collieDir,
		cacheDir:        qm.cacheDir,
		codexHome:       qm.codexHome,
		claudeConfigDir: qm.claudeConfigDir,
	}
	qm.mu.Unlock()
	return r
}

func (qm *quotaManager) notifyAsync() {
	if qm == nil {
		return
	}
	qm.mu.Lock()
	qm.notifyLocked()
	qm.mu.Unlock()
}

func (qm *quotaManager) discoverUsageLink(triggerProbe bool) *QuotaUsageLink {
	mgr := qm.effectivePluginManager()
	if mgr == nil {
		return nil
	}
	return mgr.DiscoverUsageLink(triggerProbe, qm.notifyAsync)
}

func (qm *quotaManager) attachUsage(snap *QuotaSnapshot, now time.Time, triggerAsync bool) {
	if qm == nil || snap == nil {
		return
	}
	if triggerAsync {
		snap.TokenUsage = qm.tokenUsage.GetNonBlocking(now, qm.notifyAsync)
	} else {
		snap.TokenUsage = qm.tokenUsage.Cached(now)
	}
	snap.UsageLink = qm.discoverUsageLink(triggerAsync)
}

func (qm *quotaManager) getAgyTimeout() time.Duration {
	if qm != nil && qm.agyTimeout > 0 {
		return qm.agyTimeout
	}
	return quotaAgyTimeout
}

func (qm *quotaManager) getAgyFailureBackoff() time.Duration {
	if qm != nil && qm.agyFailureBackoff > 0 {
		return qm.agyFailureBackoff
	}
	return quotaAgyFailureBackoff
}

func (qm *quotaManager) getCodexTimeout() time.Duration {
	if qm != nil && qm.codexTimeout > 0 {
		return qm.codexTimeout
	}
	return quotaCodexTimeout
}

func (qm *quotaManager) getAllRefreshTimeout() time.Duration {
	if qm != nil && qm.allRefreshTimeout > 0 {
		return qm.allRefreshTimeout
	}
	return quotaAllRefreshTimeout
}

func (qm *quotaManager) getWorkerRefreshTimeout() time.Duration {
	if qm != nil && qm.workerRefreshTimeout > 0 {
		return qm.workerRefreshTimeout
	}
	return quotaWorkerRefreshTimeout
}

func (qm *quotaManager) getRetryTimeout() time.Duration {
	if qm != nil && qm.retryTimeout > 0 {
		return qm.retryTimeout
	}
	return quotaRetryTimeout
}

func (qm *quotaManager) getRetryBackoff() time.Duration {
	if qm != nil && qm.retryBackoff >= 0 {
		return qm.retryBackoff
	}
	return quotaRetryBackoff
}

func (qm *quotaManager) effectivePluginManager() *LocalPluginManager {
	if qm == nil {
		return nil
	}
	if qm.pluginMgr != nil {
		return qm.pluginMgr
	}
	if strings.TrimSpace(qm.collieDir) == "" {
		return nil
	}
	if !isDir(filepath.Join(qm.collieDir, "plugins")) {
		return nil
	}
	qm.lazyPluginMu.Lock()
	defer qm.lazyPluginMu.Unlock()
	if qm.lazyPluginMgr != nil && qm.lazyPluginDir == qm.collieDir {
		return qm.lazyPluginMgr
	}
	ss, _ := openSecretStore(qm.collieDir)
	qm.lazyPluginDir = qm.collieDir
	qm.lazyPluginMgr = newLocalPluginManager(qm.collieDir, qm.home, ss, nil, nil)
	return qm.lazyPluginMgr
}

func (qm *quotaManager) collectPlugins(ctx context.Context, forceRefresh bool) []pluginQuotaProbeResult {
	if qm == nil {
		return nil
	}
	if qm.pluginCollect != nil {
		return qm.pluginCollect(ctx, forceRefresh)
	}
	mgr := qm.effectivePluginManager()
	if mgr == nil {
		return nil
	}
	return mgr.CollectPluginQuotas(ctx, forceRefresh, qm.now())
}

func (qm *quotaManager) collectPluginOne(ctx context.Context, kind string, forceRefresh bool) (pluginQuotaProbeResult, bool) {
	if qm == nil {
		return pluginQuotaProbeResult{}, false
	}
	if qm.pluginCollectOne != nil {
		return qm.pluginCollectOne(ctx, kind, forceRefresh)
	}
	mgr := qm.effectivePluginManager()
	if mgr == nil {
		return pluginQuotaProbeResult{}, false
	}
	return mgr.CollectPluginQuotaByKind(ctx, kind, forceRefresh, qm.now())
}

func detectQuotaAgents(home string) []string {
	var out []string
	for _, k := range quotaAgentOrder {
		if findBin(binForKind(k), home) != "" {
			out = append(out, k)
		}
	}
	return out
}

func (qm *quotaManager) effectiveEngineOverride(canonKind string) (EngineLaunchOverride, bool) {
	if qm == nil {
		return EngineLaunchOverride{}, false
	}
	norm := strings.ToLower(strings.TrimSpace(canonKind))
	if c, ok := kinds[norm]; ok {
		norm = c
	}
	if qm.engineOverride != nil {
		ov, ok := qm.engineOverride(norm)
		if ok && strings.TrimSpace(ov.Command) != "" {
			return ov, true
		}
		return EngineLaunchOverride{}, false
	}
	if strings.TrimSpace(qm.collieDir) != "" {
		for _, p := range discoverAgentPluginsCached(qm.collieDir).Plugins {
			if p.BuiltinOverride && p.ID == norm && p.Protocol == "tui" && strings.TrimSpace(p.Command) != "" {
				return p.toLaunchOverride(), true
			}
		}
	}
	return EngineLaunchOverride{}, false
}

type quotaCommandSpec struct {
	bin        string
	args       []string
	env        map[string]string
	overridden bool
	rawCommand string
	sig        string
}

func (qm *quotaManager) resolveQuotaCommand(canonKind string) quotaCommandSpec {
	norm := strings.ToLower(strings.TrimSpace(canonKind))
	if c, ok := kinds[norm]; ok {
		norm = c
	}
	if ov, ok := qm.effectiveEngineOverride(norm); ok && strings.TrimSpace(ov.Command) != "" {
		rawCmd := strings.TrimSpace(ov.Command)
		bin := resolvePluginCommand(rawCmd, qm.home)
		var args []string
		for _, a := range ov.Args {
			if t := strings.TrimSpace(a); t != "" {
				args = append(args, t)
			}
		}
		env := cloneStringMap(ov.Env)
		var sig strings.Builder
		sig.WriteString("ov:")
		sig.WriteString(rawCmd)
		sig.WriteByte('|')
		sig.WriteString(bin)
		if len(args) > 0 {
			sig.WriteByte('|')
			sig.WriteString(strings.Join(args, "\x00"))
		}
		if len(env) > 0 {
			keys := make([]string, 0, len(env))
			for k := range env {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			h := sha256.New()
			for _, k := range keys {
				_, _ = h.Write([]byte(k))
				_, _ = h.Write([]byte{'='})
				_, _ = h.Write([]byte(env[k]))
				_, _ = h.Write([]byte{0})
			}
			sig.WriteByte('|')
			sig.WriteString("env:")
			sig.WriteString(hex.EncodeToString(h.Sum(nil)))
		}
		return quotaCommandSpec{
			bin:        bin,
			args:       args,
			env:        env,
			overridden: true,
			rawCommand: rawCmd,
			sig:        sig.String(),
		}
	}
	bin := findBin(binForKind(norm), qm.home)
	return quotaCommandSpec{
		bin: bin,
		sig: "default:" + bin,
	}
}

func (qm *quotaManager) detectAgents() []string {
	var out []string
	for _, k := range quotaAgentOrder {
		spec := qm.resolveQuotaCommand(k)
		if spec.bin != "" || spec.overridden {
			out = append(out, k)
		}
	}
	return out
}

// ---------------------------------------------------------------- shared helpers

func clampPct(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func normalizeResetISO(raw string) *string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil
		}
	}
	if t.Unix() <= 0 {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

func sortQuotaWindows(wins []QuotaWindow) {
	rank := func(id string) int {
		switch id {
		case "5h", "primary":
			return 0
		case "weekly", "7d", "secondary":
			return 1
		case "30d", "monthly":
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(wins, func(i, j int) bool {
		return rank(wins[i].ID) < rank(wins[j].ID)
	})
}

func formatPlanName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "free":
		return "Free"
	case "plus":
		return "Plus"
	case "pro":
		return "Pro"
	case "max":
		return "Max"
	case "ultra":
		return "Ultra"
	case "team":
		return "Team"
	case "enterprise":
		return "Enterprise"
	case "edu":
		return "Edu"
	default:
		if len(s) > 24 {
			s = s[:24]
		}
		return s
	}
}

func decodeJSONFlexible(raw []byte, dst any) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false
	}
	if json.Unmarshal(trimmed, dst) == nil {
		return true
	}
	if idx := bytes.IndexByte(trimmed, '{'); idx > 0 {
		if json.Unmarshal(trimmed[idx:], dst) == nil {
			return true
		}
	}
	lines := bytes.Split(trimmed, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		l := bytes.TrimSpace(lines[i])
		if bytes.HasPrefix(l, []byte{'{'}) && json.Unmarshal(l, dst) == nil {
			return true
		}
	}
	return false
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func cleanQuotaModels(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, m := range raw {
		t := strings.TrimSpace(m)
		if t == "" {
			continue
		}
		low := strings.ToLower(t)
		if seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func fixedQuotaWindowMinutes(window string) int {
	switch window {
	case "5h":
		return 5 * 60
	case "weekly":
		return 7 * 24 * 60
	default:
		return 0
	}
}
