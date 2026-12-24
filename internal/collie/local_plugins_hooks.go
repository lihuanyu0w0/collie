package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	hookNameRouterContext  = "router_context"
	hookNameRoutineSignals = "routine_signals"
	hookNameDreamPre       = "dream_pre"
	hookNameDreamPost      = "dream_post"

	localPluginHookMaxResponseBytes = 64 * 1024
	localPluginHookMaxFilePathLen   = 256
	localPluginHookTruncateSuffix   = "... [truncated]"

	// Per-plugin and global byte budgets (RFC PR 3).
	hookRouterContextPerPluginMax = 2 * 1024
	hookRouterContextGlobalMax    = 6 * 1024
	hookRouterContextTimeoutMS    = 1000

	hookRoutineSignalsPerPluginMax   = 1 * 1024
	hookRoutineSignalsGlobalMax      = 4 * 1024
	hookRoutineSignalsMaxPerPlugin   = 8
	hookRoutineSignalsTimeoutMS      = 3000

	hookDreamPreInputPerPluginMax    = 8 * 1024
	hookDreamPreInputGlobalMax       = 16 * 1024
	hookDreamPreAppendixPerPluginMax = 2 * 1024
	hookDreamPreAppendixGlobalMax    = 4 * 1024
	hookDreamPreExtDirMaxBytes       = 256 * 1024
	hookDreamPreTimeoutMS            = 5000

	hookDreamPostPerPluginMax          = 4 * 1024
	hookDreamPostGlobalMax             = 8 * 1024
	hookDreamPostMaxProposalsPerPlugin = 3
	hookDreamPostMaxProposalsGlobal    = 5
	hookDreamPostTimeoutMS             = 10000

	// Circuit breaker: 3 consecutive failures -> 15 minute cooldown.
	localPluginHookBreakerThreshold = 3
	localPluginHookBreakerCooldown  = 15 * time.Minute
)

var (
	localPluginHookNames = []string{
		hookNameRouterContext,
		hookNameRoutineSignals,
		hookNameDreamPre,
		hookNameDreamPost,
	}
)

func normalizeHookRoutineEvent(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case routineMorningBrief:
		return routineMorningBrief, true
	case routineWeeklyReview:
		return routineWeeklyReview, true
	case routineStaleFollow, "stale_followup":
		return "stale_followup", true
	case routineProactiveCheckin:
		return routineProactiveCheckin, true
	default:
		return "", false
	}
}

type pluginHookBreaker struct {
	consecutiveFailures int
	openUntil           time.Time
	lastError           string
	lastFailureAt       time.Time
}

type hookManifestEntry struct {
	name string
	spec *LocalPluginHookSpec
}

func hookManifestEntries(hooks *LocalPluginHooks) []hookManifestEntry {
	if hooks == nil {
		return nil
	}
	return []hookManifestEntry{
		{name: hookNameRouterContext, spec: hooks.RouterContext},
		{name: hookNameRoutineSignals, spec: hooks.RoutineSignals},
		{name: hookNameDreamPre, spec: hooks.DreamPre},
		{name: hookNameDreamPost, spec: hooks.DreamPost},
	}
}

func hookSpecByName(hooks *LocalPluginHooks, name string) *LocalPluginHookSpec {
	if hooks == nil {
		return nil
	}
	switch name {
	case hookNameRouterContext:
		return hooks.RouterContext
	case hookNameRoutineSignals:
		return hooks.RoutineSignals
	case hookNameDreamPre:
		return hooks.DreamPre
	case hookNameDreamPost:
		return hooks.DreamPost
	default:
		return nil
	}
}

func hookMaxTimeoutMS(name string) int {
	switch name {
	case hookNameRouterContext:
		return hookRouterContextTimeoutMS
	case hookNameRoutineSignals:
		return hookRoutineSignalsTimeoutMS
	case hookNameDreamPre:
		return hookDreamPreTimeoutMS
	case hookNameDreamPost:
		return hookDreamPostTimeoutMS
	default:
		return hookRouterContextTimeoutMS
	}
}

func validatePluginHookFilePath(field, raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if len(p) > localPluginHookMaxFilePathLen {
		return "", fmt.Errorf("%s is too long (max %d bytes)", field, localPluginHookMaxFilePathLen)
	}
	if strings.ContainsAny(p, "\x00\r\n") {
		return "", fmt.Errorf("%s contains forbidden control character", field)
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") || strings.HasPrefix(p, "~") {
		return "", fmt.Errorf("%s must be a relative path inside the plugin directory", field)
	}
	if hasPathTraversalSegment(p) {
		return "", fmt.Errorf("%s must not contain path traversal", field)
	}
	return filepath.ToSlash(filepath.Clean(p)), nil
}

func validatePluginHookSpec(name string, spec *LocalPluginHookSpec) error {
	if spec == nil {
		return nil
	}
	field := "hooks." + name
	spec.File = strings.TrimSpace(spec.File)
	spec.Path = strings.TrimSpace(spec.Path)

	transports := 0
	if spec.File != "" {
		transports++
	}
	if spec.Path != "" {
		transports++
	}
	if len(spec.Cmd) > 0 {
		transports++
	}
	if transports == 0 {
		return fmt.Errorf("%s must declare one of file, path, or cmd", field)
	}
	if transports > 1 {
		return fmt.Errorf("%s must declare only one of file, path, or cmd (mutually exclusive)", field)
	}

	if spec.File != "" {
		if name != hookNameRouterContext && name != hookNameDreamPre {
			return fmt.Errorf("%s.file is only supported for router_context and dream_pre", field)
		}
		cleanFile, err := validatePluginHookFilePath(field+".file", spec.File)
		if err != nil {
			return err
		}
		spec.File = cleanFile
	}
	if spec.Path != "" {
		if len(spec.Path) > localPluginMaxWebURLLen || !localPluginActionPathRe.MatchString(spec.Path) {
			return fmt.Errorf("invalid %s.path (must contain safe absolute path segments)", field)
		}
	}
	if len(spec.Cmd) > 0 {
		if err := validateCmdArgv(field+".cmd", spec.Cmd); err != nil {
			return err
		}
	}

	maxTimeout := hookMaxTimeoutMS(name)
	if spec.TimeoutMS < 0 || spec.TimeoutMS > maxTimeout {
		return fmt.Errorf("%s.timeout_ms must be between 0 and %d", field, maxTimeout)
	}

	if name == hookNameRouterContext {
		if spec.MaxBytes < 0 || spec.MaxBytes > hookRouterContextPerPluginMax {
			return fmt.Errorf("%s.max_bytes must be between 0 and %d", field, hookRouterContextPerPluginMax)
		}
	} else if spec.MaxBytes != 0 {
		return fmt.Errorf("%s.max_bytes is only supported for router_context", field)
	}

	if name == hookNameRoutineSignals {
		if len(spec.Events) == 0 {
			return fmt.Errorf("%s.events must list at least one routine event", field)
		}
		cleanEvents := make([]string, 0, len(spec.Events))
		for _, rawEv := range spec.Events {
			ev, ok := normalizeHookRoutineEvent(rawEv)
			if !ok {
				return fmt.Errorf("%s.events contains unsupported routine %q", field, rawEv)
			}
			if !slices.Contains(cleanEvents, ev) {
				cleanEvents = append(cleanEvents, ev)
			}
		}
		spec.Events = cleanEvents
	} else if len(spec.Events) > 0 {
		return fmt.Errorf("%s.events is only supported for routine_signals", field)
	}
	return nil
}

func validatePluginHooks(hooks *LocalPluginHooks) error {
	if hooks == nil {
		return nil
	}
	for _, entry := range hookManifestEntries(hooks) {
		if err := validatePluginHookSpec(entry.name, entry.spec); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- Sanitization & UTF-8 byte budget

// truncateHookUTF8Bytes trims s on a valid UTF-8 rune boundary so the returned
// string never exceeds maxBytes bytes, appending "... [truncated]" when trimmed.
func truncateHookUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	suffix := localPluginHookTruncateSuffix
	if maxBytes <= len(suffix) {
		// Budget too tiny for the full suffix; fit whole runes within maxBytes.
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return s[:cut]
	}
	limit := maxBytes - len(suffix)
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], " \t\n") + suffix
}

// sanitizeHookText validates UTF-8, redacts secrets, strips NULs, normalizes
// line endings, trims surrounding whitespace, and enforces a strict byte cap.
func sanitizeHookText(secrets *SecretStore, raw string, maxBytes int) string {
	if maxBytes <= 0 || raw == "" {
		return ""
	}
	s := strings.ToValidUTF8(raw, "")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = redactPluginText(secrets, s)
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return truncateHookUTF8Bytes(s, maxBytes)
}

func sanitizeHookLine(secrets *SecretStore, raw string, maxBytes int) string {
	if maxBytes <= 0 || raw == "" {
		return ""
	}
	s := strings.ToValidUTF8(raw, "")
	s = strings.ReplaceAll(s, "\x00", "")
	s = redactPluginText(secrets, s)
	s = oneLine(s)
	if s == "" {
		return ""
	}
	return truncateHookUTF8Bytes(s, maxBytes)
}

// ---------------------------------------------------------------- Circuit breaker

func hookBreakerKey(pluginID, hookName string) string {
	return pluginID + ":" + hookName
}

func (m *LocalPluginManager) hookNow() time.Time {
	if m != nil && m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m *LocalPluginManager) hookBreakerAllow(pluginID, hookName string, now time.Time) bool {
	if m == nil {
		return false
	}
	key := hookBreakerKey(pluginID, hookName)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hookBreakers == nil {
		return true
	}
	b := m.hookBreakers[key]
	if b == nil {
		return true
	}
	if !b.openUntil.IsZero() && now.Before(b.openUntil) {
		return false
	}
	return true
}

func (m *LocalPluginManager) hookBreakerRecordSuccess(pluginID, hookName string) {
	if m == nil {
		return
	}
	key := hookBreakerKey(pluginID, hookName)
	m.mu.Lock()
	if m.hookBreakers != nil {
		delete(m.hookBreakers, key)
	}
	m.mu.Unlock()
}

func (m *LocalPluginManager) hookBreakerRecordFailure(pluginID, hookName string, now time.Time, err error) {
	if m == nil {
		return
	}
	key := hookBreakerKey(pluginID, hookName)
	errMsg := ""
	if err != nil {
		errMsg = sanitizeHookLine(m.secrets, err.Error(), 180)
	}
	m.mu.Lock()
	if m.hookBreakers == nil {
		m.hookBreakers = map[string]*pluginHookBreaker{}
	}
	b := m.hookBreakers[key]
	if b == nil {
		b = &pluginHookBreaker{}
		m.hookBreakers[key] = b
	}
	b.consecutiveFailures++
	b.lastFailureAt = now
	b.lastError = errMsg
	tripped := false
	if b.consecutiveFailures >= localPluginHookBreakerThreshold {
		b.openUntil = now.Add(localPluginHookBreakerCooldown)
		tripped = true
	}
	failures := b.consecutiveFailures
	openUntil := b.openUntil
	m.mu.Unlock()

	if tripped {
		log.Printf("plugin hook %s.%s: failed (%s); circuit open for %s until %s (%d consecutive failures)",
			pluginID, hookName, errMsg, localPluginHookBreakerCooldown, openUntil.Format(time.RFC3339), failures)
	} else {
		log.Printf("plugin hook %s.%s: failed (%d/%d): %s",
			pluginID, hookName, failures, localPluginHookBreakerThreshold, errMsg)
	}
}

func (m *LocalPluginManager) hookStatusesForPlugin(pluginID string, hooks *LocalPluginHooks) []LocalPluginHookStatus {
	if hooks == nil {
		return nil
	}
	now := m.hookNow()
	var out []LocalPluginHookStatus
	m.mu.Lock()
	for _, entry := range hookManifestEntries(hooks) {
		if entry.spec == nil {
			continue
		}
		st := LocalPluginHookStatus{
			Hook:  entry.name,
			State: "ok",
		}
		if b := m.hookBreakers[hookBreakerKey(pluginID, entry.name)]; b != nil {
			st.ConsecutiveFailures = b.consecutiveFailures
			st.LastError = b.lastError
			if !b.openUntil.IsZero() && now.Before(b.openUntil) {
				st.State = "open"
				st.OpenUntil = b.openUntil.UTC().Format(time.RFC3339)
			} else if b.consecutiveFailures > 0 {
				st.State = "degraded"
			}
		}
		out = append(out, st)
	}
	m.mu.Unlock()
	return out
}

// ---------------------------------------------------------------- Transport execution

func hookEffectiveTimeout(name string, spec *LocalPluginHookSpec) time.Duration {
	ms := hookMaxTimeoutMS(name)
	if spec != nil && spec.TimeoutMS > 0 && spec.TimeoutMS < ms {
		ms = spec.TimeoutMS
	}
	return time.Duration(ms) * time.Millisecond
}

func (m *LocalPluginManager) readHookFile(it *discoveredLocalPlugin, relPath string) ([]byte, error) {
	if it == nil || it.resolvedDir == "" {
		return nil, errors.New("missing plugin directory")
	}
	cleanRel, err := validatePluginHookFilePath("hook.file", relPath)
	if err != nil {
		return nil, err
	}
	joined := filepath.Clean(filepath.Join(it.resolvedDir, filepath.FromSlash(cleanRel)))
	if !isWithinDir(joined, it.resolvedDir) {
		return nil, fmt.Errorf("hook file %q escapes plugin directory", relPath)
	}
	resolved, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return nil, err
	}
	baseDir := it.resolvedDir
	if evalBase, err := filepath.EvalSymlinks(baseDir); err == nil {
		baseDir = evalBase
	}
	if !isWithinDir(resolved, baseDir) {
		return nil, fmt.Errorf("hook file %q symlink escapes plugin directory", relPath)
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("hook file %q is not a regular file", relPath)
	}
	f, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, localPluginHookMaxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > localPluginHookMaxResponseBytes {
		return nil, fmt.Errorf("hook file exceeds %d byte limit", localPluginHookMaxResponseBytes)
	}
	return data, nil
}

func (m *LocalPluginManager) resolveHookBaseURL(it *discoveredLocalPlugin) (*url.URL, error) {
	var probe cachedPluginProbe
	m.mu.Lock()
	if m.probeCache != nil {
		probe = m.probeCache[it.id]
	}
	m.mu.Unlock()
	raw := m.effectiveWebURL(it, probe)
	if raw == "" {
		return nil, errors.New("plugin has no web_url for HTTP hook")
	}
	u, ok := parseLoopbackPluginWebURL(raw)
	if !ok {
		return nil, errors.New("plugin web_url must be a loopback address")
	}
	return u, nil
}

func (m *LocalPluginManager) callHookHTTP(ctx context.Context, it *discoveredLocalPlugin, method, hookPath string, query url.Values, body []byte) ([]byte, error) {
	base, err := m.resolveHookBaseURL(it)
	if err != nil {
		return nil, err
	}
	target := *base
	basePath := strings.TrimRight(base.Path, "/")
	target.Path = basePath + hookPath
	target.RawPath = ""
	if len(query) > 0 {
		target.RawQuery = query.Encode()
	} else {
		target.RawQuery = ""
	}
	target.Fragment = ""

	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/markdown, text/plain")

	client := &http.Client{
		Transport: getPluginProxyTransport(),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, localPluginHookMaxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > localPluginHookMaxResponseBytes {
		return nil, fmt.Errorf("response body exceeds %d byte limit", localPluginHookMaxResponseBytes)
	}
	return data, nil
}

func (m *LocalPluginManager) runHookCmd(ctx context.Context, it *discoveredLocalPlugin, hookName string, rawArgv []string, stdinData []byte, extraEnv map[string]string) ([]byte, error) {
	if it.permError != "" {
		return nil, errors.New(it.permError)
	}
	cfgPath, err := m.resolveConfigPath(it)
	if err != nil {
		return nil, err
	}
	argv, err := m.expandArgv(rawArgv, it.resolvedDir, cfgPath, nil)
	if err != nil {
		return nil, err
	}
	exe := argv[0]
	if !strings.Contains(exe, string(os.PathSeparator)) {
		if found := findBin(exe, m.home); found != "" {
			exe = found
		}
	}
	cmd := exec.CommandContext(ctx, exe, argv[1:]...)
	cmd.Dir = it.resolvedDir
	configureCLIProcGroup(cmd)
	cmd.WaitDelay = 500 * time.Millisecond

	baseEnv := sanitizePluginBaseEnv(os.Environ())
	metaEnv := map[string]string{
		"COLLIE_PLUGIN_ID":   it.id,
		"COLLIE_PLUGIN_DIR":  it.resolvedDir,
		"COLLIE_CONFIG_FILE": cfgPath,
		"COLLIE_DIR":         m.collieDir,
		"COLLIE_HOOK_NAME":   hookName,
	}
	for k, v := range extraEnv {
		metaEnv[k] = v
	}
	secEnv := m.secretEnvForPlugin(it.id, it.manifest.ConfigSchema)
	cmd.Env = mergePluginEnv(baseEnv, secEnv, metaEnv)

	if len(stdinData) > 0 {
		cmd.Stdin = bytes.NewReader(stdinData)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &outBuf, max: localPluginHookMaxResponseBytes + 1}
	cmd.Stderr = &limitedWriter{w: &errBuf, max: 8 * 1024}

	runErr := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("hook command timed out")
	}
	if runErr != nil {
		if msg := firstRedactedLine(m.secrets, errBuf.Bytes(), 160); msg != "" {
			return nil, fmt.Errorf("%w: %s", runErr, msg)
		}
		return nil, runErr
	}
	if outBuf.Len() > localPluginHookMaxResponseBytes {
		return nil, fmt.Errorf("hook command output exceeds %d byte limit", localPluginHookMaxResponseBytes)
	}
	return outBuf.Bytes(), nil
}

// discoverHookPlugins returns enabled, writable, permission-safe plugins that
// declare the requested hook, sorted deterministically by plugin ID.
func (m *LocalPluginManager) discoverHookPlugins(hookName string) []*discoveredLocalPlugin {
	if m == nil {
		return nil
	}
	items, _ := m.discover()
	var out []*discoveredLocalPlugin
	for _, it := range items {
		if it == nil || it.readOnly || it.permError != "" || it.meta.Disabled || it.manifest.Hooks == nil {
			continue
		}
		if hookSpecByName(it.manifest.Hooks, hookName) == nil {
			continue
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// ---------------------------------------------------------------- 1. router_context

// CollectRouterContext invokes all enabled plugins declaring hooks.router_context
// concurrently and returns bounded, redacted Markdown for ROUTER.md's ## Extensions
// section (per-plugin <= 2 KiB, global <= 6 KiB).
func (m *LocalPluginManager) CollectRouterContext(ctx context.Context, lang string) string {
	if m == nil {
		return ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	plugins := m.discoverHookPlugins(hookNameRouterContext)
	if len(plugins) == 0 {
		return ""
	}
	now := m.hookNow()
	type itemRes struct {
		id   string
		text string
	}
	results := make([]itemRes, len(plugins))
	var wg sync.WaitGroup
	for i, it := range plugins {
		if !m.hookBreakerAllow(it.id, hookNameRouterContext, now) {
			continue
		}
		spec := it.manifest.Hooks.RouterContext
		wg.Add(1)
		go func(idx int, p *discoveredLocalPlugin, hs *LocalPluginHookSpec) {
			defer wg.Done()
			hctx, cancel := context.WithTimeout(ctx, hookEffectiveTimeout(hookNameRouterContext, hs))
			defer cancel()

			var (
				raw []byte
				err error
			)
			switch {
			case hs.File != "":
				raw, err = m.readHookFile(p, hs.File)
			case hs.Path != "":
				var q url.Values
				if strings.TrimSpace(lang) != "" {
					q = url.Values{"lang": {strings.TrimSpace(lang)}}
				}
				raw, err = m.callHookHTTP(hctx, p, http.MethodGet, hs.Path, q, nil)
			case len(hs.Cmd) > 0:
				extra := map[string]string{}
				if strings.TrimSpace(lang) != "" {
					extra["COLLIE_LANG"] = strings.TrimSpace(lang)
				}
				raw, err = m.runHookCmd(hctx, p, hookNameRouterContext, hs.Cmd, nil, extra)
			}
			if err != nil {
				m.hookBreakerRecordFailure(p.id, hookNameRouterContext, m.hookNow(), err)
				return
			}
			m.hookBreakerRecordSuccess(p.id, hookNameRouterContext)
			perCap := hookRouterContextPerPluginMax
			if hs.MaxBytes > 0 && hs.MaxBytes < perCap {
				perCap = hs.MaxBytes
			}
			clean := sanitizeHookText(m.secrets, string(raw), perCap)
			if clean != "" {
				results[idx] = itemRes{id: p.id, text: clean}
			}
		}(i, it, spec)
	}
	wg.Wait()

	var blocks []string
	used := 0
	for _, r := range results {
		if r.text == "" {
			continue
		}
		block := fmt.Sprintf("### %s\n%s", r.id, r.text)
		sepLen := 0
		if len(blocks) > 0 {
			sepLen = 2 // "\n\n"
		}
		rem := hookRouterContextGlobalMax - used - sepLen
		if rem <= 0 {
			break
		}
		if len(block) > rem {
			block = truncateHookUTF8Bytes(block, rem)
		}
		if strings.TrimSpace(block) == "" {
			continue
		}
		blocks = append(blocks, block)
		used += sepLen + len(block)
	}
	return strings.Join(blocks, "\n\n")
}

// ---------------------------------------------------------------- 2. routine_signals

type RoutineSignalsHookRequest struct {
	Routine string `json:"routine"`
	Now     string `json:"now"`
	Since   string `json:"since"`
}

type routineSignalsHookResponse struct {
	Fired   bool     `json:"fired"`
	Signals []string `json:"signals"`
}

type RoutineSignalsHookResult struct {
	Fired   bool
	Signals []string
}

// CollectRoutineSignals invokes all enabled plugins subscribing to routine via
// hooks.routine_signals concurrently and merges their bounded signals
// (<= 8 lines / 1 KiB per plugin, <= 4 KiB globally).
func (m *LocalPluginManager) CollectRoutineSignals(ctx context.Context, routine string, now, since time.Time) RoutineSignalsHookResult {
	if m == nil {
		return RoutineSignalsHookResult{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var ok bool
	routine, ok = normalizeHookRoutineEvent(routine)
	if !ok {
		return RoutineSignalsHookResult{}
	}
	plugins := m.discoverHookPlugins(hookNameRoutineSignals)
	if len(plugins) == 0 {
		return RoutineSignalsHookResult{}
	}
	reqBytes, _ := json.Marshal(RoutineSignalsHookRequest{
		Routine: routine,
		Now:     now.UTC().Format(time.RFC3339),
		Since:   since.UTC().Format(time.RFC3339),
	})

	hookNow := m.hookNow()
	type itemRes struct {
		fired   bool
		signals []string
	}
	results := make([]itemRes, len(plugins))
	var wg sync.WaitGroup
	for i, it := range plugins {
		spec := it.manifest.Hooks.RoutineSignals
		if !slices.Contains(spec.Events, routine) {
			continue
		}
		if !m.hookBreakerAllow(it.id, hookNameRoutineSignals, hookNow) {
			continue
		}
		wg.Add(1)
		go func(idx int, p *discoveredLocalPlugin, hs *LocalPluginHookSpec) {
			defer wg.Done()
			hctx, cancel := context.WithTimeout(ctx, hookEffectiveTimeout(hookNameRoutineSignals, hs))
			defer cancel()

			var (
				raw []byte
				err error
			)
			switch {
			case hs.Path != "":
				raw, err = m.callHookHTTP(hctx, p, http.MethodPost, hs.Path, nil, reqBytes)
			case len(hs.Cmd) > 0:
				raw, err = m.runHookCmd(hctx, p, hookNameRoutineSignals, hs.Cmd, reqBytes, nil)
			default:
				return
			}
			if err != nil {
				m.hookBreakerRecordFailure(p.id, hookNameRoutineSignals, m.hookNow(), err)
				return
			}
			var parsed routineSignalsHookResponse
			if err := json.Unmarshal(raw, &parsed); err != nil {
				m.hookBreakerRecordFailure(p.id, hookNameRoutineSignals, m.hookNow(), fmt.Errorf("invalid JSON: %w", err))
				return
			}
			m.hookBreakerRecordSuccess(p.id, hookNameRoutineSignals)

			var clean []string
			perUsed := 0
			for _, rawLine := range parsed.Signals {
				if len(clean) >= hookRoutineSignalsMaxPerPlugin {
					break
				}
				rem := hookRoutineSignalsPerPluginMax - perUsed
				if rem <= 0 {
					break
				}
				line := sanitizeHookLine(m.secrets, rawLine, rem)
				if line == "" {
					continue
				}
				clean = append(clean, line)
				perUsed += len(line)
			}
			results[idx] = itemRes{fired: parsed.Fired, signals: clean}
		}(i, it, spec)
	}
	wg.Wait()

	var merged RoutineSignalsHookResult
	globalUsed := 0
	for _, r := range results {
		if r.fired && len(r.signals) > 0 {
			merged.Fired = true
		}
		for _, line := range r.signals {
			rem := hookRoutineSignalsGlobalMax - globalUsed
			if rem <= 0 {
				break
			}
			if len(line) > rem {
				line = truncateHookUTF8Bytes(line, rem)
			}
			if line == "" {
				continue
			}
			merged.Signals = append(merged.Signals, line)
			globalUsed += len(line)
		}
	}
	return merged
}

// ---------------------------------------------------------------- 3. dream_pre

type DreamPreHookRequest struct {
	Date        string `json:"date"`
	Since       string `json:"since"`
	DreamExtDir string `json:"dream_ext_dir"`
}

type dreamPreHookResponse struct {
	InputMarkdown  string `json:"input_markdown"`
	PromptAppendix string `json:"prompt_appendix"`
}

type DreamPreHookResult struct {
	InputMarkdown  string
	PromptAppendix string
}

// enforceDreamExtDirQuota ensures a plugin's dream/ext/<id> directory does not
// exceed hookDreamPreExtDirMaxBytes (256 KiB). Oversized files are pruned with
// a warning log so dream disk usage stays bounded.
func enforceDreamExtDirQuota(pluginID, dir string) {
	if dir == "" {
		return
	}
	type fileRec struct {
		path string
		size int64
	}
	var files []fileRec
	var total int64
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, serr := d.Info(); serr == nil && fi.Mode().IsRegular() {
			files = append(files, fileRec{path: path, size: fi.Size()})
			total += fi.Size()
		}
		return nil
	})
	if total <= hookDreamPreExtDirMaxBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path > files[j].path })
	for _, f := range files {
		if total <= hookDreamPreExtDirMaxBytes {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
	log.Printf("plugin hook %s.%s: pruned dream_ext_dir %s to stay within %d byte quota",
		pluginID, hookNameDreamPre, dir, hookDreamPreExtDirMaxBytes)
}

// CollectDreamPre invokes all enabled plugins declaring hooks.dream_pre
// concurrently and aggregates bounded input_markdown (8 KiB / 16 KiB) and
// prompt_appendix (2 KiB / 4 KiB).
func (m *LocalPluginManager) CollectDreamPre(ctx context.Context, date string, since time.Time, extRootDir string) DreamPreHookResult {
	if m == nil {
		return DreamPreHookResult{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	plugins := m.discoverHookPlugins(hookNameDreamPre)
	if len(plugins) == 0 {
		return DreamPreHookResult{}
	}
	sinceStr := ""
	if !since.IsZero() {
		sinceStr = since.UTC().Format(time.RFC3339)
	}
	now := m.hookNow()
	type itemRes struct {
		id       string
		inputMD  string
		appendix string
	}
	results := make([]itemRes, len(plugins))
	var wg sync.WaitGroup
	for i, it := range plugins {
		if !m.hookBreakerAllow(it.id, hookNameDreamPre, now) {
			continue
		}
		spec := it.manifest.Hooks.DreamPre
		wg.Add(1)
		go func(idx int, p *discoveredLocalPlugin, hs *LocalPluginHookSpec) {
			defer wg.Done()
			hctx, cancel := context.WithTimeout(ctx, hookEffectiveTimeout(hookNameDreamPre, hs))
			defer cancel()

			extDir := ""
			if extRootDir != "" {
				extDir = filepath.Join(extRootDir, p.id)
				_ = os.MkdirAll(extDir, 0o700)
			}
			reqBytes, _ := json.Marshal(DreamPreHookRequest{
				Date:        date,
				Since:       sinceStr,
				DreamExtDir: extDir,
			})

			var (
				raw    []byte
				err    error
				isFile bool
			)
			switch {
			case hs.File != "":
				isFile = true
				raw, err = m.readHookFile(p, hs.File)
			case hs.Path != "":
				raw, err = m.callHookHTTP(hctx, p, http.MethodPost, hs.Path, nil, reqBytes)
			case len(hs.Cmd) > 0:
				raw, err = m.runHookCmd(hctx, p, hookNameDreamPre, hs.Cmd, reqBytes, nil)
			default:
				return
			}
			if extDir != "" {
				enforceDreamExtDirQuota(p.id, extDir)
			}
			if err != nil {
				m.hookBreakerRecordFailure(p.id, hookNameDreamPre, m.hookNow(), err)
				return
			}

			var parsed dreamPreHookResponse
			if isFile {
				// Static file mode defaults to Markdown prompt_appendix (e.g.
				// lightweight prompt extensions), while still accepting JSON if
				// a static file explicitly provides structured fields.
				trimmed := bytes.TrimSpace(raw)
				if len(trimmed) > 0 && trimmed[0] == '{' && json.Unmarshal(trimmed, &parsed) == nil &&
					(strings.TrimSpace(parsed.InputMarkdown) != "" || strings.TrimSpace(parsed.PromptAppendix) != "") {
					// structured JSON file
				} else {
					parsed.PromptAppendix = string(raw)
				}
			} else {
				if err := json.Unmarshal(raw, &parsed); err != nil {
					m.hookBreakerRecordFailure(p.id, hookNameDreamPre, m.hookNow(), fmt.Errorf("invalid JSON: %w", err))
					return
				}
			}
			m.hookBreakerRecordSuccess(p.id, hookNameDreamPre)

			results[idx] = itemRes{
				id:       p.id,
				inputMD:  sanitizeHookText(m.secrets, parsed.InputMarkdown, hookDreamPreInputPerPluginMax),
				appendix: sanitizeHookText(m.secrets, parsed.PromptAppendix, hookDreamPreAppendixPerPluginMax),
			}
		}(i, it, spec)
	}
	wg.Wait()

	var inputBlocks, appendixBlocks []string
	inputUsed, appendixUsed := 0, 0
	for _, r := range results {
		if r.inputMD != "" {
			block := fmt.Sprintf("### %s\n%s", r.id, r.inputMD)
			sepLen := 0
			if len(inputBlocks) > 0 {
				sepLen = 2
			}
			if rem := hookDreamPreInputGlobalMax - inputUsed - sepLen; rem > 0 {
				if len(block) > rem {
					block = truncateHookUTF8Bytes(block, rem)
				}
				if strings.TrimSpace(block) != "" {
					inputBlocks = append(inputBlocks, block)
					inputUsed += sepLen + len(block)
				}
			}
		}
		if r.appendix != "" {
			block := fmt.Sprintf("### %s\n%s", r.id, r.appendix)
			sepLen := 0
			if len(appendixBlocks) > 0 {
				sepLen = 2
			}
			if rem := hookDreamPreAppendixGlobalMax - appendixUsed - sepLen; rem > 0 {
				if len(block) > rem {
					block = truncateHookUTF8Bytes(block, rem)
				}
				if strings.TrimSpace(block) != "" {
					appendixBlocks = append(appendixBlocks, block)
					appendixUsed += sepLen + len(block)
				}
			}
		}
	}
	return DreamPreHookResult{
		InputMarkdown:  strings.Join(inputBlocks, "\n\n"),
		PromptAppendix: strings.Join(appendixBlocks, "\n\n"),
	}
}

// ---------------------------------------------------------------- 4. dream_post

type DreamPostHookRequest struct {
	Date        string `json:"date"`
	OK          bool   `json:"ok"`
	JournalPath string `json:"journal_path"`
	JournalText string `json:"journal_text"`
}

type DreamPostProposal struct {
	PluginID string   `json:"plugin_id,omitempty"`
	Text     string   `json:"text"`
	Options  []string `json:"options,omitempty"`
}

type dreamPostHookResponse struct {
	Proposals []DreamPostProposal `json:"proposals"`
}

type DreamPostHookResult struct {
	Proposals []DreamPostProposal
}

func proposalByteSize(p DreamPostProposal) int {
	n := len(p.Text)
	for _, o := range p.Options {
		n += len(o)
	}
	return n
}

// CollectDreamPost invokes all enabled plugins declaring hooks.dream_post
// concurrently after a successful dream and returns bounded confirmation
// proposals (<= 3 proposals / 4 KiB per plugin, <= 5 proposals / 8 KiB globally).
func (m *LocalPluginManager) CollectDreamPost(ctx context.Context, date string, ok bool, journalPath, journalText string) DreamPostHookResult {
	if m == nil {
		return DreamPostHookResult{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	plugins := m.discoverHookPlugins(hookNameDreamPost)
	if len(plugins) == 0 {
		return DreamPostHookResult{}
	}
	reqBytes, _ := json.Marshal(DreamPostHookRequest{
		Date:        date,
		OK:          ok,
		JournalPath: journalPath,
		JournalText: sanitizeHookText(m.secrets, journalText, 16*1024),
	})

	now := m.hookNow()
	results := make([][]DreamPostProposal, len(plugins))
	var wg sync.WaitGroup
	for i, it := range plugins {
		if !m.hookBreakerAllow(it.id, hookNameDreamPost, now) {
			continue
		}
		spec := it.manifest.Hooks.DreamPost
		wg.Add(1)
		go func(idx int, p *discoveredLocalPlugin, hs *LocalPluginHookSpec) {
			defer wg.Done()
			hctx, cancel := context.WithTimeout(ctx, hookEffectiveTimeout(hookNameDreamPost, hs))
			defer cancel()

			var (
				raw []byte
				err error
			)
			switch {
			case hs.Path != "":
				raw, err = m.callHookHTTP(hctx, p, http.MethodPost, hs.Path, nil, reqBytes)
			case len(hs.Cmd) > 0:
				raw, err = m.runHookCmd(hctx, p, hookNameDreamPost, hs.Cmd, reqBytes, nil)
			default:
				return
			}
			if err != nil {
				m.hookBreakerRecordFailure(p.id, hookNameDreamPost, m.hookNow(), err)
				return
			}
			var parsed dreamPostHookResponse
			if err := json.Unmarshal(raw, &parsed); err != nil {
				m.hookBreakerRecordFailure(p.id, hookNameDreamPost, m.hookNow(), fmt.Errorf("invalid JSON: %w", err))
				return
			}
			m.hookBreakerRecordSuccess(p.id, hookNameDreamPost)

			var clean []DreamPostProposal
			perUsed := 0
			for _, rawProp := range parsed.Proposals {
				if len(clean) >= hookDreamPostMaxProposalsPerPlugin {
					break
				}
				rem := hookDreamPostPerPluginMax - perUsed
				if rem <= 0 {
					break
				}
				text := sanitizeHookText(m.secrets, rawProp.Text, rem)
				if text == "" {
					continue
				}
				remAfterText := rem - len(text)
				var opts []string
				for _, rawOpt := range rawProp.Options {
					if len(opts) >= maxReplyOptions || remAfterText <= 0 {
						break
					}
					opt := sanitizeHookLine(m.secrets, rawOpt, min(remAfterText, maxReplyOptionRunes))
					if opt == "" {
						continue
					}
					opts = append(opts, opt)
					remAfterText -= len(opt)
				}
				prop := DreamPostProposal{
					PluginID: p.id,
					Text:     text,
					Options:  opts,
				}
				clean = append(clean, prop)
				perUsed += proposalByteSize(prop)
			}
			results[idx] = clean
		}(i, it, spec)
	}
	wg.Wait()

	var out DreamPostHookResult
	globalUsed := 0
	for _, list := range results {
		for _, prop := range list {
			if len(out.Proposals) >= hookDreamPostMaxProposalsGlobal {
				return out
			}
			rem := hookDreamPostGlobalMax - globalUsed
			if rem <= 0 {
				return out
			}
			sz := proposalByteSize(prop)
			if sz > rem {
				// Trim text to fit remaining global budget if options already fit,
				// otherwise drop trailing options and truncate text.
				prop.Options = nil
				prop.Text = truncateHookUTF8Bytes(prop.Text, rem)
				if strings.TrimSpace(prop.Text) == "" {
					continue
				}
				sz = len(prop.Text)
			}
			out.Proposals = append(out.Proposals, prop)
			globalUsed += sz
		}
	}
	return out
}
