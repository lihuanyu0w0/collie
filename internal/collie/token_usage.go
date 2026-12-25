package collie

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Local token usage aggregation & generic usage-plugin discovery for the
// subscription quota panel footer.
//
// Design guardrails:
//   - Zero external plugin dependency: aggregates today & 7-day token totals
//     directly from local agent session transcripts (Claude Code, Codex,
//     Antigravity, and Collie bridge transcripts).
//   - Zero blocking on panel open: serves cached totals immediately from memory
//     or disk cache and refreshes changed files asynchronously via singleflight.
//   - Zero PII or path leakage: persisted file cache keys are truncated SHA-256
//     hashes of file paths; only numeric per-day totals are stored or emitted.
//   - Pure generic plugin discovery: discovers installed usage/analytics web
//     pages from standard plugin manifest metadata and capabilities without
//     hardcoding any specific plugin name, ID, or URL.

const (
	tokenUsageCacheTTL       = 2 * time.Minute
	tokenUsageScanTimeout    = 12 * time.Second
	tokenUsageWorkerDebounce = 30 * time.Second
	tokenUsageWindowDays     = 7
	tokenUsageMaxFilesPerSrc = 2000
	tokenUsageMaxLineBytes   = 4 << 20
	tokenUsageDiskVersion    = 1
	tokenUsageMaxModels      = 64
	tokenUsageDefaultTopN    = 5
	tokenModelUnknown        = "unknown"
)

// QuotaModelTokenUsage holds normalized per-model today and 7-day token totals.
type QuotaModelTokenUsage struct {
	Model       string `json:"model"`
	TodayTokens int64  `json:"today_tokens,omitempty"`
	WeekTokens  int64  `json:"week_tokens,omitempty"`
}

// QuotaModelTokenBucket represents one display row after Top-N + other folding
// for a single period ("today" or "week").
type QuotaModelTokenBucket struct {
	Model     string
	Tokens    int64
	IsUnknown bool
	IsOther   bool
}

// QuotaTokenUsage holds a restrained local token usage overview for the
// subscription quota panel footer (omitted when zero / unavailable).
type QuotaTokenUsage struct {
	TodayTokens int64                  `json:"today_tokens,omitempty"`
	WeekTokens  int64                  `json:"week_tokens,omitempty"`
	Models      []QuotaModelTokenUsage `json:"models,omitempty"`
}

// QuotaUsageLink describes a dynamically discovered local plugin web entry that
// provides detailed usage, analytics, or leaderboard views.
type QuotaUsageLink struct {
	PluginID string `json:"plugin_id,omitempty"`
	Name     string `json:"name"`
	URL      string `json:"url"`
}

var (
	tokenModelBracketRe     = regexp.MustCompile(`\[[^\]]*\]`)
	tokenModelParenEffortRe = regexp.MustCompile(`(?i)\s*\(\s*(?:xhigh|high|medium|low|minimal|max|auto|thinking)\s*\)\s*$`)
	tokenModelColonEffortRe = regexp.MustCompile(`(?i):(?:xhigh|high|medium|low|minimal|max|auto|thinking)\s*$`)
	tokenModelDateDashRe    = regexp.MustCompile(`-(20\d{2})-(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01])$`)
	tokenModelDateCompactRe = regexp.MustCompile(`-(20\d{2})(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])$`)
	tokenModelClaude4DotRe  = regexp.MustCompile(`^(claude-(?:opus|sonnet|haiku)-)(\d+)\.(\d+)(.*)$`)
	tokenModelClaude3DotRe  = regexp.MustCompile(`^(claude-)(\d+)\.(\d+)(-(?:opus|sonnet|haiku).*)$`)
	tokenModelMultiDashRe   = regexp.MustCompile(`-+`)
)

// normalizeTokenModelName canonicalizes model identifiers across Claude Code,
// Codex, Antigravity, and ACP/bridge transcripts so provider prefixes, bracket
// modifiers, effort suffixes, and snapshot dates do not create duplicate keys.
// Missing or unrecognized model names map to tokenModelUnknown ("unknown").
func normalizeTokenModelName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return tokenModelUnknown
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" {
		return tokenModelUnknown
	}

	// Unwrap JSON string-array model selectors (e.g. ["vendor","model-pro"]).
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		var arr []string
		if json.Unmarshal([]byte(s), &arr) == nil && len(arr) > 0 {
			for i := len(arr) - 1; i >= 0; i-- {
				if v := strings.TrimSpace(arr[i]); v != "" {
					s = v
					break
				}
			}
		}
	}

	// Reject synthetic / sentinel tokens such as "<synthetic>" and "n/a"
	// before stripping "/" provider prefixes (otherwise "n/a" becomes "a").
	if (strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">")) || strings.EqualFold(s, "n/a") {
		return tokenModelUnknown
	}

	// Strip provider prefixes (e.g. "anthropic/", "openrouter/openai/").
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		if tail := strings.TrimSpace(s[idx+1:]); tail != "" {
			s = tail
		}
	}

	// Strip bracket tags such as "[1m]" or "[context=1m,effort=high]".
	if stripped := strings.TrimSpace(tokenModelBracketRe.ReplaceAllString(s, "")); stripped != "" {
		s = stripped
	}

	// Strip trailing effort/thinking qualifiers in parentheses or after ":".
	for i := 0; i < 4; i++ {
		next := strings.TrimSpace(tokenModelParenEffortRe.ReplaceAllString(s, ""))
		next = strings.TrimSpace(tokenModelColonEffortRe.ReplaceAllString(next, ""))
		if next == s {
			break
		}
		s = next
	}

	upper := strings.ToUpper(s)
	if strings.HasPrefix(upper, "MODEL_PLACEHOLDER_") || upper == "MODEL_PLACEHOLDER" {
		return tokenModelUnknown
	}
	if strings.HasPrefix(upper, "MODEL_") {
		s = s[len("MODEL_"):]
	}

	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '_' {
			return '-'
		}
		return r
	}, s)
	s = tokenModelMultiDashRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	if s == "" {
		return tokenModelUnknown
	}

	// Collapse dotted Claude version spellings (e.g. "claude-sonnet-4.5") to
	// match canonical hyphenated IDs ("claude-sonnet-4-5").
	if m := tokenModelClaude4DotRe.FindStringSubmatch(s); len(m) == 5 {
		s = m[1] + m[2] + "-" + m[3] + m[4]
	} else if m := tokenModelClaude3DotRe.FindStringSubmatch(s); len(m) == 5 {
		s = m[1] + m[2] + "-" + m[3] + m[4]
	}

	// Strip trailing dated snapshots ("-20250929", "-2024-08-06") and "-latest".
	if loc := tokenModelDateDashRe.FindStringIndex(s); loc != nil && loc[0] > 0 {
		s = strings.TrimRight(s[:loc[0]], "-.")
	} else if loc := tokenModelDateCompactRe.FindStringIndex(s); loc != nil && loc[0] > 0 {
		s = strings.TrimRight(s[:loc[0]], "-.")
	}
	if strings.HasSuffix(s, "-latest") && len(s) > len("-latest") {
		s = strings.TrimRight(strings.TrimSuffix(s, "-latest"), "-.")
	}

	switch s {
	case "", "unknown", "other", "others", "none", "null", "n/a", "na", "default", "auto":
		return tokenModelUnknown
	}

	if runes := []rune(s); len(runes) > 80 {
		s = strings.TrimRight(string(runes[:80]), "-.")
		if s == "" {
			return tokenModelUnknown
		}
	}
	return s
}

func sortQuotaModelTokenUsage(models []QuotaModelTokenUsage) {
	sort.Slice(models, func(i, j int) bool {
		if models[i].WeekTokens != models[j].WeekTokens {
			return models[i].WeekTokens > models[j].WeekTokens
		}
		if models[i].TodayTokens != models[j].TodayTokens {
			return models[i].TodayTokens > models[j].TodayTokens
		}
		iUnk := models[i].Model == tokenModelUnknown
		jUnk := models[j].Model == tokenModelUnknown
		if iUnk != jUnk {
			return !iUnk
		}
		return models[i].Model < models[j].Model
	})
}

func buildNormalizedModelList(raw map[string][2]int64, todayTotal, weekTotal int64) (int64, int64, []QuotaModelTokenUsage) {
	todayTotal = maxInt64(0, todayTotal)
	weekTotal = maxInt64(0, weekTotal)
	if len(raw) == 0 {
		return todayTotal, weekTotal, nil
	}
	merged := make(map[string][2]int64, len(raw))
	var sumToday, sumWeek int64
	for name, pair := range raw {
		t := maxInt64(0, pair[0])
		w := maxInt64(0, pair[1])
		if t <= 0 && w <= 0 {
			continue
		}
		key := normalizeTokenModelName(name)
		cur := merged[key]
		cur[0] += t
		cur[1] += w
		merged[key] = cur
		sumToday += t
		sumWeek += w
	}
	if len(merged) == 0 {
		return todayTotal, weekTotal, nil
	}

	// Ensure exact conservation between per-model totals and overall totals.
	if todayTotal > sumToday {
		cur := merged[tokenModelUnknown]
		cur[0] += todayTotal - sumToday
		merged[tokenModelUnknown] = cur
		sumToday = todayTotal
	} else if sumToday > todayTotal {
		todayTotal = sumToday
	}
	if weekTotal > sumWeek {
		cur := merged[tokenModelUnknown]
		cur[1] += weekTotal - sumWeek
		merged[tokenModelUnknown] = cur
		sumWeek = weekTotal
	} else if sumWeek > weekTotal {
		weekTotal = sumWeek
	}

	out := make([]QuotaModelTokenUsage, 0, len(merged))
	for name, pair := range merged {
		if pair[0] <= 0 && pair[1] <= 0 {
			continue
		}
		out = append(out, QuotaModelTokenUsage{
			Model:       name,
			TodayTokens: pair[0],
			WeekTokens:  pair[1],
		})
	}
	sortQuotaModelTokenUsage(out)

	// Defensively cap distinct model rows while conserving totals.
	if len(out) > tokenUsageMaxModels {
		var overflowToday, overflowWeek int64
		for _, m := range out[tokenUsageMaxModels:] {
			overflowToday += m.TodayTokens
			overflowWeek += m.WeekTokens
		}
		out = out[:tokenUsageMaxModels]
		mergedIdx := -1
		for i := range out {
			if out[i].Model == tokenModelUnknown {
				mergedIdx = i
				break
			}
		}
		if mergedIdx >= 0 {
			out[mergedIdx].TodayTokens += overflowToday
			out[mergedIdx].WeekTokens += overflowWeek
		} else {
			out[len(out)-1].TodayTokens += overflowToday
			out[len(out)-1].WeekTokens += overflowWeek
			// If the evicted last slot wasn't unknown, fold it cleanly into unknown.
			if out[len(out)-1].Model != tokenModelUnknown {
				out[len(out)-1].Model = tokenModelUnknown
			}
		}
		sortQuotaModelTokenUsage(out)
	}
	return todayTotal, weekTotal, out
}

// aggregateTopTokenModels folds per-model token usage for one period ("today"
// or "week") into descending Top-N rows plus a single trailing "other" bucket
// when more than topN models have usage, conserving the total exactly.
func aggregateTopTokenModels(models []QuotaModelTokenUsage, total int64, period string, topN int) []QuotaModelTokenBucket {
	if len(models) == 0 {
		return nil
	}
	if topN <= 0 {
		topN = tokenUsageDefaultTopN
	}
	isToday := strings.EqualFold(strings.TrimSpace(period), "today")
	byModel := make(map[string]int64, len(models))
	var sum int64
	for _, m := range models {
		tok := m.WeekTokens
		if isToday {
			tok = m.TodayTokens
		}
		if tok <= 0 {
			continue
		}
		key := normalizeTokenModelName(m.Model)
		byModel[key] += tok
		sum += tok
	}
	if len(byModel) == 0 {
		return nil
	}
	if total > sum {
		byModel[tokenModelUnknown] += total - sum
	}

	rows := make([]QuotaModelTokenBucket, 0, len(byModel))
	for name, tok := range byModel {
		if tok <= 0 {
			continue
		}
		rows = append(rows, QuotaModelTokenBucket{
			Model:     name,
			Tokens:    tok,
			IsUnknown: name == tokenModelUnknown,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Tokens != rows[j].Tokens {
			return rows[i].Tokens > rows[j].Tokens
		}
		if rows[i].IsUnknown != rows[j].IsUnknown {
			return !rows[i].IsUnknown
		}
		return rows[i].Model < rows[j].Model
	})
	if len(rows) <= topN {
		return rows
	}

	var otherSum int64
	for _, r := range rows[topN:] {
		otherSum += r.Tokens
	}
	out := make([]QuotaModelTokenBucket, 0, topN+1)
	out = append(out, rows[:topN]...)
	if otherSum > 0 {
		out = append(out, QuotaModelTokenBucket{
			Model:   "other",
			Tokens:  otherSum,
			IsOther: true,
		})
	}
	return out
}

func cloneQuotaTokenUsage(u *QuotaTokenUsage) *QuotaTokenUsage {
	if u == nil {
		return nil
	}
	today := maxInt64(0, u.TodayTokens)
	week := maxInt64(0, u.WeekTokens)
	var rawModels map[string][2]int64
	for _, m := range u.Models {
		mt := maxInt64(0, m.TodayTokens)
		mw := maxInt64(0, m.WeekTokens)
		if mt <= 0 && mw <= 0 {
			continue
		}
		if rawModels == nil {
			rawModels = make(map[string][2]int64, len(u.Models))
		}
		key := normalizeTokenModelName(m.Model)
		cur := rawModels[key]
		cur[0] += mt
		cur[1] += mw
		rawModels[key] = cur
	}
	var models []QuotaModelTokenUsage
	if len(rawModels) > 0 {
		today, week, models = buildNormalizedModelList(rawModels, today, week)
	}
	if today <= 0 && week <= 0 {
		return nil
	}
	return &QuotaTokenUsage{
		TodayTokens: today,
		WeekTokens:  week,
		Models:      models,
	}
}

func mergeQuotaTokenUsage(list ...*QuotaTokenUsage) *QuotaTokenUsage {
	var today, week int64
	var rawModels map[string][2]int64
	var unmodeledToday, unmodeledWeek int64

	for _, u := range list {
		if u == nil {
			continue
		}
		ut := maxInt64(0, u.TodayTokens)
		uw := maxInt64(0, u.WeekTokens)

		var uModelToday, uModelWeek int64
		hasLocalModels := false
		for _, m := range u.Models {
			mt := maxInt64(0, m.TodayTokens)
			mw := maxInt64(0, m.WeekTokens)
			if mt <= 0 && mw <= 0 {
				continue
			}
			hasLocalModels = true
			if rawModels == nil {
				rawModels = make(map[string][2]int64, len(u.Models))
			}
			key := normalizeTokenModelName(m.Model)
			cur := rawModels[key]
			cur[0] += mt
			cur[1] += mw
			rawModels[key] = cur
			uModelToday += mt
			uModelWeek += mw
		}

		effToday := maxInt64(ut, uModelToday)
		effWeek := maxInt64(uw, uModelWeek)
		if effToday <= 0 && effWeek <= 0 {
			continue
		}
		today += effToday
		week += effWeek
		if hasLocalModels {
			if effToday > uModelToday {
				unmodeledToday += effToday - uModelToday
			}
			if effWeek > uModelWeek {
				unmodeledWeek += effWeek - uModelWeek
			}
		} else {
			unmodeledToday += effToday
			unmodeledWeek += effWeek
		}
	}
	if today <= 0 && week <= 0 {
		return nil
	}
	var models []QuotaModelTokenUsage
	if len(rawModels) > 0 {
		if unmodeledToday > 0 || unmodeledWeek > 0 {
			cur := rawModels[tokenModelUnknown]
			cur[0] += unmodeledToday
			cur[1] += unmodeledWeek
			rawModels[tokenModelUnknown] = cur
		}
		today, week, models = buildNormalizedModelList(rawModels, today, week)
	}
	return &QuotaTokenUsage{
		TodayTokens: today,
		WeekTokens:  week,
		Models:      models,
	}
}

func cloneQuotaUsageLink(l *QuotaUsageLink) *QuotaUsageLink {
	if l == nil || strings.TrimSpace(l.Name) == "" || strings.TrimSpace(l.URL) == "" {
		return nil
	}
	cp := *l
	return &cp
}

// ---------------------------------------------------------------- local token usage collector

type tokenFileCacheEntry struct {
	Size        int64                       `json:"size"`
	ModUnixNano int64                       `json:"mod"`
	Days        map[string]int64            `json:"days,omitempty"`
	Models      map[string]map[string]int64 `json:"models,omitempty"` // day -> normalized model -> tokens
}

type tokenUsageDiskCache struct {
	Version   int                            `json:"version"`
	UpdatedAt string                         `json:"updated_at,omitempty"`
	Files     map[string]tokenFileCacheEntry `json:"files,omitempty"`
}

type tokenScanFlight struct {
	done chan struct{}
}

type tokenUsageRoots struct {
	home            string
	collieDir       string
	cacheDir        string
	codexHome       string
	claudeConfigDir string
}

type tokenUsageCollector struct {
	mu             sync.Mutex
	rootsFn        func() tokenUsageRoots
	nowFn          func() time.Time
	ttl            time.Duration
	scanTimeout    time.Duration
	workerDebounce time.Duration

	loaded           bool
	files            map[string]tokenFileCacheEntry
	computedAt       time.Time
	inFlight         *tokenScanFlight
	lastWorkerAt     time.Time
	legacyBackfillAt time.Time
}

func newTokenUsageCollector(rootsFn func() tokenUsageRoots, nowFn func() time.Time) *tokenUsageCollector {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &tokenUsageCollector{
		rootsFn:        rootsFn,
		nowFn:          nowFn,
		ttl:            tokenUsageCacheTTL,
		scanTimeout:    tokenUsageScanTimeout,
		workerDebounce: tokenUsageWorkerDebounce,
		files:          map[string]tokenFileCacheEntry{},
	}
}

func (c *tokenUsageCollector) effectiveTTL() time.Duration {
	if c != nil && c.ttl > 0 {
		return c.ttl
	}
	return tokenUsageCacheTTL
}

func (c *tokenUsageCollector) effectiveScanTimeout() time.Duration {
	if c != nil && c.scanTimeout > 0 {
		return c.scanTimeout
	}
	return tokenUsageScanTimeout
}

func (c *tokenUsageCollector) effectiveWorkerDebounce() time.Duration {
	if c != nil && c.workerDebounce > 0 {
		return c.workerDebounce
	}
	return tokenUsageWorkerDebounce
}

func (c *tokenUsageCollector) now() time.Time {
	if c != nil && c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func (c *tokenUsageCollector) roots() tokenUsageRoots {
	if c != nil && c.rootsFn != nil {
		return c.rootsFn()
	}
	return tokenUsageRoots{}
}

func (c *tokenUsageCollector) cachePath(roots tokenUsageRoots) string {
	if strings.TrimSpace(roots.cacheDir) == "" {
		return ""
	}
	return filepath.Join(roots.cacheDir, "token-usage.json")
}

func (c *tokenUsageCollector) ensureLoadedLocked(roots tokenUsageRoots) {
	if c.loaded {
		return
	}
	c.loaded = true
	if c.files == nil {
		c.files = map[string]tokenFileCacheEntry{}
	}
	fp := c.cachePath(roots)
	if fp == "" {
		return
	}
	b, err := os.ReadFile(fp)
	if err != nil {
		return
	}
	var disk tokenUsageDiskCache
	if json.Unmarshal(b, &disk) != nil || disk.Version != tokenUsageDiskVersion {
		return
	}
	if len(disk.Files) > 0 {
		c.files = disk.Files
	}
	if disk.UpdatedAt != "" {
		if t, err := time.Parse(time.RFC3339, disk.UpdatedAt); err == nil {
			c.computedAt = t
		}
	}
}

func (c *tokenUsageCollector) saveDiskLocked(roots tokenUsageRoots, now time.Time) {
	fp := c.cachePath(roots)
	if fp == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(fp), 0o700); err != nil {
		return
	}
	payload := tokenUsageDiskCache{
		Version:   tokenUsageDiskVersion,
		UpdatedAt: now.UTC().Format(time.RFC3339),
		Files:     c.files,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(fp), ".token-usage-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, fp); err != nil {
		_ = os.Remove(tmpName)
	}
}

func tokenUsageDayBounds(now time.Time) (loc *time.Location, todayStart time.Time, weekStart time.Time, todayKey string, weekStartKey string) {
	loc = now.Location()
	if loc == nil {
		loc = time.Local
	}
	localNow := now.In(loc)
	y, m, d := localNow.Date()
	todayStart = time.Date(y, m, d, 0, 0, 0, 0, loc)
	weekStart = todayStart.AddDate(0, 0, -(tokenUsageWindowDays - 1))
	todayKey = todayStart.Format("2006-01-02")
	weekStartKey = weekStart.Format("2006-01-02")
	return
}

func (c *tokenUsageCollector) hasLegacyUnmodeledEntriesLocked(now time.Time) bool {
	if len(c.files) == 0 {
		return false
	}
	_, _, _, todayKey, weekStartKey := tokenUsageDayBounds(now)
	for _, ent := range c.files {
		if len(ent.Models) > 0 || len(ent.Days) == 0 {
			continue
		}
		for day, tok := range ent.Days {
			if tok > 0 && day >= weekStartKey && day <= todayKey {
				return true
			}
		}
	}
	return false
}

func (c *tokenUsageCollector) summarizeLocked(now time.Time) *QuotaTokenUsage {
	if len(c.files) == 0 {
		return nil
	}
	_, _, _, todayKey, weekStartKey := tokenUsageDayBounds(now)
	var today, week int64
	var unmodeledToday, unmodeledWeek int64
	var byModel map[string][2]int64

	for _, ent := range c.files {
		// Collect union of in-window days from Days and Models so both legacy
		// Days-only caches and Models-populated caches aggregate cleanly.
		var daySet map[string]struct{}
		for day, tok := range ent.Days {
			if tok <= 0 || day < weekStartKey || day > todayKey {
				continue
			}
			if daySet == nil {
				daySet = make(map[string]struct{}, len(ent.Days)+len(ent.Models))
			}
			daySet[day] = struct{}{}
		}
		for day, mmap := range ent.Models {
			if len(mmap) == 0 || day < weekStartKey || day > todayKey {
				continue
			}
			if daySet == nil {
				daySet = make(map[string]struct{}, len(ent.Days)+len(ent.Models))
			}
			daySet[day] = struct{}{}
		}
		for day := range daySet {
			isToday := day == todayKey
			var modelDaySum int64
			if mmap := ent.Models[day]; len(mmap) > 0 {
				for model, tok := range mmap {
					if tok <= 0 {
						continue
					}
					if byModel == nil {
						byModel = make(map[string][2]int64)
					}
					key := normalizeTokenModelName(model)
					cur := byModel[key]
					cur[1] += tok
					if isToday {
						cur[0] += tok
					}
					byModel[key] = cur
					modelDaySum += tok
				}
			}
			dayRaw := maxInt64(0, ent.Days[day])
			dayTotal := maxInt64(dayRaw, modelDaySum)
			if dayTotal <= 0 {
				continue
			}
			week += dayTotal
			if isToday {
				today += dayTotal
			}
			if residual := dayTotal - modelDaySum; residual > 0 {
				unmodeledWeek += residual
				if isToday {
					unmodeledToday += residual
				}
			}
		}
	}
	if today <= 0 && week <= 0 {
		return nil
	}
	var models []QuotaModelTokenUsage
	if len(byModel) > 0 {
		if unmodeledToday > 0 || unmodeledWeek > 0 {
			cur := byModel[tokenModelUnknown]
			cur[0] += unmodeledToday
			cur[1] += unmodeledWeek
			byModel[tokenModelUnknown] = cur
		}
		today, week, models = buildNormalizedModelList(byModel, today, week)
	}
	return &QuotaTokenUsage{
		TodayTokens: today,
		WeekTokens:  week,
		Models:      models,
	}
}

// Cached returns the currently cached token summary without spawning any scan.
func (c *tokenUsageCollector) Cached(now time.Time) *QuotaTokenUsage {
	if c == nil {
		return nil
	}
	roots := c.roots()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureLoadedLocked(roots)
	return c.summarizeLocked(now)
}

// GetNonBlocking returns the cached summary immediately (0ms) and schedules a
// deduplicated background scan if the cache is missing or past TTL.
func (c *tokenUsageCollector) GetNonBlocking(now time.Time, onUpdated func()) *QuotaTokenUsage {
	if c == nil {
		return nil
	}
	roots := c.roots()
	c.mu.Lock()
	c.ensureLoadedLocked(roots)
	cur := c.summarizeLocked(now)
	legacyStale := c.hasLegacyUnmodeledEntriesLocked(now) &&
		(c.legacyBackfillAt.IsZero() || now.Sub(c.legacyBackfillAt) >= c.effectiveWorkerDebounce())
	stale := c.computedAt.IsZero() || now.Sub(c.computedAt) >= c.effectiveTTL() || legacyStale
	if stale && c.inFlight == nil {
		if legacyStale {
			c.legacyBackfillAt = now
		}
		fl := &tokenScanFlight{done: make(chan struct{})}
		c.inFlight = fl
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), c.effectiveScanTimeout())
			defer cancel()
			changed := c.executeScan(bgCtx, fl)
			if changed && onUpdated != nil {
				onUpdated()
			}
		}()
	}
	c.mu.Unlock()
	return cur
}

// TriggerAsync schedules a debounced background scan (used on worker settle).
func (c *tokenUsageCollector) TriggerAsync(now time.Time, onUpdated func()) {
	if c == nil {
		return
	}
	roots := c.roots()
	c.mu.Lock()
	c.ensureLoadedLocked(roots)
	if c.inFlight != nil || (!c.lastWorkerAt.IsZero() && now.Sub(c.lastWorkerAt) < c.effectiveWorkerDebounce()) {
		c.mu.Unlock()
		return
	}
	c.lastWorkerAt = now
	fl := &tokenScanFlight{done: make(chan struct{})}
	c.inFlight = fl
	c.mu.Unlock()

	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), c.effectiveScanTimeout())
		defer cancel()
		changed := c.executeScan(bgCtx, fl)
		if changed && onUpdated != nil {
			onUpdated()
		}
	}()
}

// Refresh executes (or joins) a singleflight scan bounded by ctx and scanTimeout.
func (c *tokenUsageCollector) Refresh(ctx context.Context) *QuotaTokenUsage {
	if c == nil {
		return nil
	}
	roots := c.roots()
	c.mu.Lock()
	c.ensureLoadedLocked(roots)
	if fl := c.inFlight; fl != nil {
		c.mu.Unlock()
		select {
		case <-fl.done:
		case <-ctx.Done():
		}
		return c.Cached(c.now())
	}
	fl := &tokenScanFlight{done: make(chan struct{})}
	c.inFlight = fl
	c.mu.Unlock()

	runCtx, cancel := context.WithTimeout(context.Background(), c.effectiveScanTimeout())
	done := make(chan struct{})
	go func() {
		defer cancel()
		defer close(done)
		c.executeScan(runCtx, fl)
	}()

	select {
	case <-done:
	case <-ctx.Done():
	}
	return c.Cached(c.now())
}

func tokenFileCacheKey(source, path string) string {
	sum := sha256.Sum256([]byte(source + "\x00" + filepath.Clean(path)))
	return source + ":" + hex.EncodeToString(sum[:8])
}

func sameTokenUsage(a, b *QuotaTokenUsage) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.TodayTokens != b.TodayTokens || a.WeekTokens != b.WeekTokens || len(a.Models) != len(b.Models) {
		return false
	}
	for i := range a.Models {
		if a.Models[i] != b.Models[i] {
			return false
		}
	}
	return true
}

func needsModelRescan(ent tokenFileCacheEntry) bool {
	return len(ent.Days) > 0 && len(ent.Models) == 0
}

func sumDaysFromModels(models map[string]map[string]int64) map[string]int64 {
	if len(models) == 0 {
		return nil
	}
	var days map[string]int64
	for day, mmap := range models {
		var sum int64
		for _, tok := range mmap {
			if tok > 0 {
				sum += tok
			}
		}
		if sum > 0 {
			if days == nil {
				days = make(map[string]int64, len(models))
			}
			days[day] = sum
		}
	}
	return days
}

func addDayModelTokens(dst map[string]map[string]int64, day, rawModel string, tok int64) {
	if tok <= 0 || day == "" {
		return
	}
	model := normalizeTokenModelName(rawModel)
	mmap := dst[day]
	if mmap == nil {
		mmap = map[string]int64{}
		dst[day] = mmap
	}
	mmap[model] += tok
}

type tokenCandidateFile struct {
	source string
	path   string
	size   int64
	mod    time.Time
}

func (c *tokenUsageCollector) executeScan(ctx context.Context, fl *tokenScanFlight) bool {
	defer func() {
		c.mu.Lock()
		if c.inFlight == fl {
			c.inFlight = nil
		}
		close(fl.done)
		c.mu.Unlock()
	}()

	roots := c.roots()
	now := c.now()
	loc, _, weekStart, todayKey, weekStartKey := tokenUsageDayBounds(now)

	c.mu.Lock()
	c.ensureLoadedLocked(roots)
	prevSummary := c.summarizeLocked(now)
	prevFiles := make(map[string]tokenFileCacheEntry, len(c.files))
	for k, v := range c.files {
		prevFiles[k] = v
	}
	c.mu.Unlock()

	candidates := collectRecentTokenFiles(ctx, roots, weekStart)
	nextFiles := make(map[string]tokenFileCacheEntry, len(candidates))

	for _, cand := range candidates {
		if ctx.Err() != nil {
			break
		}
		key := tokenFileCacheKey(cand.source, cand.path)
		modNano := cand.mod.UnixNano()
		if cached, ok := prevFiles[key]; ok && cached.Size == cand.size && cached.ModUnixNano == modNano && !needsModelRescan(cached) {
			nextFiles[key] = pruneDaysEntry(cached, weekStartKey, todayKey)
			continue
		}
		models := scanTokenCandidate(ctx, cand, loc, weekStartKey, todayKey)
		if ctx.Err() != nil {
			break
		}
		nextFiles[key] = tokenFileCacheEntry{
			Size:        cand.size,
			ModUnixNano: modNano,
			Days:        sumDaysFromModels(models),
			Models:      models,
		}
	}

	// If scan stopped early due to timeout/cancellation, retain prior entries for
	// files we didn't reach so partial scans never wipe already-known totals.
	if ctx.Err() != nil {
		for k, v := range prevFiles {
			if _, ok := nextFiles[k]; !ok {
				pruned := pruneDaysEntry(v, weekStartKey, todayKey)
				if len(pruned.Days) > 0 || len(pruned.Models) > 0 {
					nextFiles[k] = pruned
				}
			}
		}
	}

	c.mu.Lock()
	c.files = nextFiles
	c.computedAt = c.now()
	nextSummary := c.summarizeLocked(c.computedAt)
	c.saveDiskLocked(roots, c.computedAt)
	c.mu.Unlock()

	return !sameTokenUsage(prevSummary, nextSummary)
}

func pruneDaysEntry(ent tokenFileCacheEntry, minDay, maxDay string) tokenFileCacheEntry {
	var keptDays map[string]int64
	for day, tok := range ent.Days {
		if tok <= 0 || day < minDay || day > maxDay {
			continue
		}
		if keptDays == nil {
			keptDays = make(map[string]int64, len(ent.Days))
		}
		keptDays[day] = tok
	}
	var keptModels map[string]map[string]int64
	for day, mmap := range ent.Models {
		if len(mmap) == 0 || day < minDay || day > maxDay {
			continue
		}
		var daySum int64
		var clean map[string]int64
		for model, tok := range mmap {
			if tok <= 0 {
				continue
			}
			if clean == nil {
				clean = make(map[string]int64, len(mmap))
			}
			clean[normalizeTokenModelName(model)] += tok
			daySum += tok
		}
		if len(clean) == 0 {
			continue
		}
		if keptModels == nil {
			keptModels = make(map[string]map[string]int64, len(ent.Models))
		}
		keptModels[day] = clean
		if keptDays == nil {
			keptDays = make(map[string]int64, len(ent.Models))
		}
		if daySum > keptDays[day] {
			keptDays[day] = daySum
		}
	}
	return tokenFileCacheEntry{
		Size:        ent.Size,
		ModUnixNano: ent.ModUnixNano,
		Days:        keptDays,
		Models:      keptModels,
	}
}

func collectRecentTokenFiles(ctx context.Context, roots tokenUsageRoots, cutoff time.Time) []tokenCandidateFile {
	var all []tokenCandidateFile
	addDir := func(source, dir string, match func(rel string, name string) bool) {
		if ctx.Err() != nil || strings.TrimSpace(dir) == "" || tccPermGuard.isDenied(dir) {
			return
		}
		var list []tokenCandidateFile
		_ = tccPermGuard.walkDir(dir, func(p string, d os.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if p != dir && strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(dir, p)
			if !match(rel, name) {
				return nil
			}
			fi, e := d.Info()
			if e != nil || fi.Size() <= 0 || fi.ModTime().Before(cutoff) {
				return nil
			}
			list = append(list, tokenCandidateFile{
				source: source,
				path:   p,
				size:   fi.Size(),
				mod:    fi.ModTime(),
			})
			return nil
		})
		if len(list) > tokenUsageMaxFilesPerSrc {
			sort.Slice(list, func(i, j int) bool { return list[i].mod.After(list[j].mod) })
			list = list[:tokenUsageMaxFilesPerSrc]
		}
		all = append(all, list...)
	}

	// 1. Claude Code session transcripts (~/.claude/projects/**/*.jsonl)
	if roots.claudeConfigDir != "" {
		addDir("claude", filepath.Join(roots.claudeConfigDir, "projects"), func(_, name string) bool {
			return strings.HasSuffix(name, ".jsonl")
		})
	}

	// 2. Codex session rollouts (~/.codex/sessions/**/rollout-*.jsonl)
	if roots.codexHome != "" {
		addDir("codex", filepath.Join(roots.codexHome, "sessions"), func(_, name string) bool {
			return strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl")
		})
	}

	// 3. Antigravity CLI & Desktop conversation DBs
	if roots.home != "" {
		addFlatDBs := func(source, dir string) {
			if ctx.Err() != nil || tccPermGuard.isDenied(dir) {
				return
			}
			entries, err := tccPermGuard.readDir(dir)
			if err != nil {
				return
			}
			var list []tokenCandidateFile
			for _, d := range entries {
				if ctx.Err() != nil {
					break
				}
				if d.IsDir() || !strings.HasSuffix(d.Name(), ".db") {
					continue
				}
				fi, e := d.Info()
				if e != nil || fi.Size() <= 0 || fi.ModTime().Before(cutoff) {
					continue
				}
				list = append(list, tokenCandidateFile{
					source: source,
					path:   filepath.Join(dir, d.Name()),
					size:   fi.Size(),
					mod:    fi.ModTime(),
				})
			}
			if len(list) > tokenUsageMaxFilesPerSrc {
				sort.Slice(list, func(i, j int) bool { return list[i].mod.After(list[j].mod) })
				list = list[:tokenUsageMaxFilesPerSrc]
			}
			all = append(all, list...)
		}
		addFlatDBs("agy", filepath.Join(roots.home, ".gemini", "antigravity-cli", "conversations"))
		addFlatDBs("agy", filepath.Join(roots.home, ".gemini", "antigravity", "conversations"))
	}

	// 4. Collie ACP/bridge session transcripts (~/.collie/transcripts/<kind>/*.jsonl)
	if roots.collieDir != "" {
		addDir("bridge", filepath.Join(roots.collieDir, "transcripts"), func(rel, name string) bool {
			return strings.HasSuffix(name, ".jsonl") && !strings.HasPrefix(rel, ".")
		})
	}

	return all
}

func scanTokenCandidate(ctx context.Context, cand tokenCandidateFile, loc *time.Location, minDay, maxDay string) map[string]map[string]int64 {
	switch cand.source {
	case "claude":
		return scanClaudeTokenFile(ctx, cand.path, cand.mod, loc, minDay, maxDay)
	case "codex":
		return scanCodexTokenFile(ctx, cand.path, cand.mod, loc, minDay, maxDay)
	case "agy":
		return scanAgyTokenDB(ctx, cand.path, cand.mod, loc, minDay, maxDay)
	case "bridge":
		return scanBridgeTokenFile(ctx, cand.path, cand.mod, loc, minDay, maxDay)
	default:
		return nil
	}
}

// forEachBoundedJSONLLine streams a JSONL file line-by-line with a bounded
// memory cap per line. Lines exceeding tokenUsageMaxLineBytes (e.g. embedded
// base64 screenshots) are safely drained and skipped without aborting the file.
func forEachBoundedJSONLLine(ctx context.Context, f io.Reader, fn func(line []byte)) {
	br := bufio.NewReaderSize(f, 64<<10)
	var buf []byte
	for {
		if ctx.Err() != nil {
			return
		}
		frag, err := br.ReadSlice('\n')
		if err == nil {
			if len(buf) == 0 {
				fn(frag)
			} else {
				if len(buf)+len(frag) <= tokenUsageMaxLineBytes {
					buf = append(buf, frag...)
					fn(buf)
				}
				buf = buf[:0]
			}
			continue
		}
		if err == bufio.ErrBufferFull {
			if len(buf)+len(frag) <= tokenUsageMaxLineBytes {
				buf = append(buf, frag...)
			} else {
				// Oversized line: drain until '\n' without retaining bytes.
				buf = buf[:0]
				for {
					_, derr := br.ReadSlice('\n')
					if derr != bufio.ErrBufferFull {
						if derr == io.EOF {
							return
						}
						break
					}
				}
			}
			continue
		}
		if len(frag) > 0 {
			if len(buf) == 0 {
				fn(frag)
			} else if len(buf)+len(frag) <= tokenUsageMaxLineBytes {
				buf = append(buf, frag...)
				fn(buf)
			}
		}
		return
	}
}

func parseTokenDay(rawTS string, fallback time.Time, loc *time.Location) string {
	s := strings.TrimSpace(rawTS)
	if s != "" {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.In(loc).Format("2006-01-02")
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.In(loc).Format("2006-01-02")
		}
	}
	return fallback.In(loc).Format("2006-01-02")
}

func scanClaudeTokenFile(ctx context.Context, path string, mod time.Time, loc *time.Location, minDay, maxDay string) map[string]map[string]int64 {
	f, err := tccPermGuard.open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	type dedupUsage struct {
		day   string
		model string
		total int64
	}
	deduped := map[string]dedupUsage{}
	byDay := map[string]map[string]int64{}

	forEachBoundedJSONLLine(ctx, f, func(line []byte) {
		if !bytes.Contains(line, []byte(`"usage"`)) {
			return
		}
		var ev struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			RequestID string `json:"requestId"`
			Model     string `json:"model"`
			Message   struct {
				ID    string `json:"id"`
				Model string `json:"model"`
				Usage *struct {
					In          int64 `json:"input_tokens"`
					CacheCreate int64 `json:"cache_creation_input_tokens"`
					CacheRead   int64 `json:"cache_read_input_tokens"`
					Out         int64 `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.Type != "assistant" || ev.Message.Usage == nil {
			return
		}
		u := ev.Message.Usage
		total := maxInt64(0, u.In) + maxInt64(0, u.CacheCreate) + maxInt64(0, u.CacheRead) + maxInt64(0, u.Out)
		if total <= 0 {
			return
		}
		day := parseTokenDay(ev.Timestamp, mod, loc)
		model := normalizeTokenModelName(firstNonEmpty(ev.Message.Model, ev.Model))
		key := ""
		if ev.Message.ID != "" || ev.RequestID != "" {
			key = ev.Message.ID + "\x00" + ev.RequestID
		}
		if key != "" {
			prev, exists := deduped[key]
			if !exists || total >= prev.total {
				if model == tokenModelUnknown && exists && prev.model != "" {
					model = prev.model
				}
				deduped[key] = dedupUsage{day: day, model: model, total: total}
			} else if prev.model == tokenModelUnknown && model != tokenModelUnknown {
				prev.model = model
				deduped[key] = prev
			}
			return
		}
		if day >= minDay && day <= maxDay {
			addDayModelTokens(byDay, day, model, total)
		}
	})

	for _, du := range deduped {
		if du.total > 0 && du.day >= minDay && du.day <= maxDay {
			addDayModelTokens(byDay, du.day, du.model, du.total)
		}
	}
	if len(byDay) == 0 {
		return nil
	}
	return byDay
}

func scanCodexTokenFile(ctx context.Context, path string, mod time.Time, loc *time.Location, minDay, maxDay string) map[string]map[string]int64 {
	f, err := tccPermGuard.open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	byDay := map[string]map[string]int64{}
	var hasPrev bool
	var prevTotal int64
	var currentModel string

	forEachBoundedJSONLLine(ctx, f, func(line []byte) {
		hasTokenCount := bytes.Contains(line, []byte(`"token_count"`))
		hasModelHint := bytes.Contains(line, []byte(`"turn_context"`)) ||
			bytes.Contains(line, []byte(`"session_meta"`)) ||
			bytes.Contains(line, []byte(`"token_usage_record"`))
		if !hasTokenCount && !hasModelHint {
			return
		}
		var ev struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			Model     string `json:"model"`
			Payload   struct {
				Type  string `json:"type"`
				Model string `json:"model"`
				Info  *struct {
					Model string `json:"model"`
					Total *struct {
						TotalTokens int64 `json:"total_tokens"`
						Input       int64 `json:"input_tokens"`
						Output      int64 `json:"output_tokens"`
					} `json:"total_token_usage"`
					Last *struct {
						TotalTokens int64 `json:"total_tokens"`
						Input       int64 `json:"input_tokens"`
						Output      int64 `json:"output_tokens"`
					} `json:"last_token_usage"`
				} `json:"info"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		if ev.Type == "turn_context" || ev.Type == "session_meta" || ev.Type == "token_usage_record" {
			if m := firstNonEmpty(ev.Payload.Model, ev.Model); m != "" {
				currentModel = normalizeTokenModelName(m)
			}
			if !hasTokenCount {
				return
			}
		}
		if ev.Payload.Type != "token_count" || ev.Payload.Info == nil {
			return
		}
		info := ev.Payload.Info
		var curTotal, lastTok int64
		if info.Total != nil {
			curTotal = info.Total.TotalTokens
			if curTotal <= 0 {
				curTotal = maxInt64(0, info.Total.Input) + maxInt64(0, info.Total.Output)
			}
		}
		if info.Last != nil {
			lastTok = info.Last.TotalTokens
			if lastTok <= 0 {
				lastTok = maxInt64(0, info.Last.Input) + maxInt64(0, info.Last.Output)
			}
		}

		var delta int64
		if curTotal > 0 {
			if !hasPrev {
				delta = curTotal
			} else if curTotal > prevTotal {
				delta = curTotal - prevTotal
			} else if curTotal < prevTotal {
				// Counter reset within the same rollout file: count the turn's delta.
				delta = lastTok
			}
			prevTotal = curTotal
			hasPrev = true
		} else if lastTok > 0 {
			delta = lastTok
		}
		if delta <= 0 {
			return
		}
		day := parseTokenDay(ev.Timestamp, mod, loc)
		if day >= minDay && day <= maxDay {
			model := firstNonEmpty(ev.Payload.Model, info.Model, ev.Model, currentModel)
			addDayModelTokens(byDay, day, model, delta)
		}
	})

	if len(byDay) == 0 {
		return nil
	}
	return byDay
}

func parseFlexibleModelField(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return strings.TrimSpace(s)
		}
		return ""
	}
	if trimmed[0] == '{' {
		var obj struct {
			ID    string `json:"id"`
			Model string `json:"model"`
			Name  string `json:"name"`
		}
		if json.Unmarshal(trimmed, &obj) == nil {
			return firstNonEmpty(strings.TrimSpace(obj.ID), strings.TrimSpace(obj.Model), strings.TrimSpace(obj.Name))
		}
	}
	return ""
}

func scanBridgeTokenFile(ctx context.Context, path string, mod time.Time, loc *time.Location, minDay, maxDay string) map[string]map[string]int64 {
	f, err := tccPermGuard.open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	byDay := map[string]map[string]int64{}
	var currentModel string
	forEachBoundedJSONLLine(ctx, f, func(line []byte) {
		hasUsage := bytes.Contains(line, []byte(`"usage"`)) || bytes.Contains(line, []byte(`"usage_update"`))
		hasModel := bytes.Contains(line, []byte(`"model"`))
		if !hasUsage && !hasModel {
			return
		}
		var head struct {
			Type      string          `json:"type"`
			TS        json.RawMessage `json:"ts"`
			Timestamp string          `json:"timestamp"`
			Model     json.RawMessage `json:"model"`
			Usage     *struct {
				Model json.RawMessage `json:"model"`
			} `json:"usage"`
			Message *struct {
				Model json.RawMessage `json:"model"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &head) != nil {
			return
		}
		lineModel := parseFlexibleModelField(head.Model)
		if lineModel == "" && head.Usage != nil {
			lineModel = parseFlexibleModelField(head.Usage.Model)
		}
		if lineModel == "" && head.Message != nil {
			lineModel = parseFlexibleModelField(head.Message.Model)
		}
		if lineModel != "" {
			if norm := normalizeTokenModelName(lineModel); norm != tokenModelUnknown {
				currentModel = norm
			}
		}
		if head.Type != "usage" && head.Type != "usage_update" {
			return
		}
		used, _, inTok, outTok := parseACPUsagePayload(line)
		total := int64(used)
		if total <= 0 {
			total = int64(inTok) + int64(outTok)
		}
		if total <= 0 {
			return
		}
		day := parseBridgeDay(head.TS, head.Timestamp, mod, loc)
		if day >= minDay && day <= maxDay {
			addDayModelTokens(byDay, day, firstNonEmpty(lineModel, currentModel), total)
		}
	})

	if len(byDay) == 0 {
		return nil
	}
	return byDay
}

func parseBridgeDay(rawTS json.RawMessage, isoTS string, fallback time.Time, loc *time.Location) string {
	if isoTS != "" {
		return parseTokenDay(isoTS, fallback, loc)
	}
	trimmed := bytes.TrimSpace(rawTS)
	if len(trimmed) > 0 {
		if trimmed[0] == '"' {
			var s string
			if json.Unmarshal(trimmed, &s) == nil && s != "" {
				return parseTokenDay(s, fallback, loc)
			}
		} else {
			var num int64
			if json.Unmarshal(trimmed, &num) == nil && num > 0 {
				if num > 1_000_000_000_000 {
					return time.UnixMilli(num).In(loc).Format("2006-01-02")
				}
				return time.Unix(num, 0).In(loc).Format("2006-01-02")
			}
		}
	}
	return fallback.In(loc).Format("2006-01-02")
}

// scanAgyTokenDB reads read-only per-generation token usage from an Antigravity
// conversation SQLite DB (gen_metadata protobuf field 1.4: 2=input, 3=output,
// 5=cached_input; model slug/display at field 1.19 / 1.21 / 1.20). For
// single-day conversations it only touches the first and last step metadata
// rows to confirm the calendar day.
func scanAgyTokenDB(ctx context.Context, path string, mod time.Time, loc *time.Location, minDay, maxDay string) map[string]map[string]int64 {
	if ctx.Err() != nil {
		return nil
	}
	conn, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(500)")
	if err != nil {
		return nil
	}
	defer conn.Close()

	fallbackDay := mod.In(loc).Format("2006-01-02")
	firstDay := agyBoundaryStepDay(ctx, conn, "ASC", loc)
	lastDay := agyBoundaryStepDay(ctx, conn, "DESC", loc)

	singleDay := ""
	var stepDays []agyStepDayEntry
	switch {
	case firstDay != "" && lastDay != "" && firstDay == lastDay:
		singleDay = firstDay
	case firstDay == "" && lastDay == "":
		singleDay = fallbackDay
	case firstDay != "" && lastDay == "":
		singleDay = firstDay
	case firstDay == "" && lastDay != "":
		singleDay = lastDay
	default:
		// Multi-day conversation: map step indices to calendar days.
		stepDays = loadAgyStepDays(ctx, conn, loc)
	}

	if singleDay != "" && (singleDay < minDay || singleDay > maxDay) {
		return nil
	}

	rows, err := conn.QueryContext(ctx, `SELECT data FROM gen_metadata`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	byDay := map[string]map[string]int64{}
	seenReq := map[string]bool{}
	for rows.Next() {
		if ctx.Err() != nil {
			break
		}
		var blob []byte
		if rows.Scan(&blob) != nil || len(blob) == 0 {
			continue
		}
		tok, reqID, stepIdx, model := parseAgyGenMetadataTokens(blob)
		if tok <= 0 {
			continue
		}
		if reqID != "" {
			if seenReq[reqID] {
				continue
			}
			seenReq[reqID] = true
		}
		day := singleDay
		if day == "" {
			day = resolveAgyStepDay(stepDays, stepIdx, fallbackDay)
		}
		if day >= minDay && day <= maxDay {
			addDayModelTokens(byDay, day, model, tok)
		}
	}
	if len(byDay) == 0 {
		return nil
	}
	return byDay
}

type agyStepDayEntry struct {
	idx int
	day string
}

func agyBoundaryStepDay(ctx context.Context, conn *sql.DB, order string, loc *time.Location) string {
	q := `SELECT metadata FROM steps WHERE metadata IS NOT NULL ORDER BY idx ` + order + ` LIMIT 1`
	var blob []byte
	if err := conn.QueryRowContext(ctx, q).Scan(&blob); err != nil || len(blob) == 0 {
		return ""
	}
	if ts := parseAgyStepTimestamp(blob); ts > 0 {
		return time.Unix(ts, 0).In(loc).Format("2006-01-02")
	}
	return ""
}

func loadAgyStepDays(ctx context.Context, conn *sql.DB, loc *time.Location) []agyStepDayEntry {
	rows, err := conn.QueryContext(ctx, `SELECT idx, metadata FROM steps WHERE metadata IS NOT NULL ORDER BY idx ASC`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []agyStepDayEntry
	for rows.Next() {
		if ctx.Err() != nil {
			break
		}
		var idx int
		var blob []byte
		if rows.Scan(&idx, &blob) != nil || len(blob) == 0 {
			continue
		}
		if ts := parseAgyStepTimestamp(blob); ts > 0 {
			out = append(out, agyStepDayEntry{
				idx: idx,
				day: time.Unix(ts, 0).In(loc).Format("2006-01-02"),
			})
		}
	}
	return out
}

func resolveAgyStepDay(steps []agyStepDayEntry, stepIdx int, fallback string) string {
	if len(steps) == 0 {
		return fallback
	}
	if stepIdx < 0 {
		return steps[len(steps)-1].day
	}
	i := sort.Search(len(steps), func(k int) bool { return steps[k].idx > stepIdx })
	if i > 0 {
		return steps[i-1].day
	}
	return steps[0].day
}

// parseAgyStepTimestamp extracts the protobuf google.protobuf.Timestamp at
// field 1 (seconds at 1.1) from a steps.metadata blob.
func parseAgyStepTimestamp(b []byte) int64 {
	for _, f1 := range pbBytes(b, 1) {
		var sec int64
		pbFields(f1, func(n, w int, v uint64, _ []byte) {
			if n == 1 && w == 0 && v >= 1_500_000_000 && v <= 4_000_000_000 {
				sec = int64(v)
			}
		})
		if sec > 0 {
			return sec
		}
	}
	return 0
}

// parseAgyGenMetadataTokens extracts total tokens (input + output + cached),
// deduplication ID, last_step_index, and normalized model name from a
// gen_metadata protobuf blob.
func parseAgyGenMetadataTokens(b []byte) (tokens int64, reqID string, stepIdx int, model string) {
	stepIdx = -1
	for _, f1 := range pbBytes(b, 1) {
		var modelSlug, modelDisplay, kvModel, kvModelEnum string
		pbFields(f1, func(n, w int, _ uint64, sub []byte) {
			if w != 2 || len(sub) == 0 || len(sub) > 160 || !utf8.Valid(sub) {
				return
			}
			switch n {
			case 19:
				if modelSlug == "" {
					modelSlug = strings.TrimSpace(string(sub))
				}
			case 21:
				if modelDisplay == "" {
					modelDisplay = strings.TrimSpace(string(sub))
				}
			}
		})
		for _, f4 := range pbBytes(f1, 4) {
			const maxSaneFieldTokens = uint64(math.MaxInt64 / 4)
			var inTok, outTok, cachedTok int64
			pbFields(f4, func(n, w int, v uint64, sub []byte) {
				switch {
				case n == 2 && w == 0 && v <= maxSaneFieldTokens:
					inTok = int64(v)
				case n == 3 && w == 0 && v <= maxSaneFieldTokens:
					outTok = int64(v)
				case n == 5 && w == 0 && v <= maxSaneFieldTokens:
					cachedTok = int64(v)
				case n == 7 && w == 2 && reqID == "" && len(sub) > 0 && len(sub) <= 128 && utf8.Valid(sub):
					reqID = string(sub)
				}
			})
			if sum := maxInt64(0, inTok) + maxInt64(0, outTok) + maxInt64(0, cachedTok); sum > 0 {
				tokens = sum
			}
		}
		for _, kv := range pbBytes(f1, 20) {
			var k, v string
			pbFields(kv, func(n, w int, _ uint64, sub []byte) {
				if w != 2 {
					return
				}
				if n == 1 {
					k = string(sub)
				} else if n == 2 {
					v = string(sub)
				}
			})
			switch k {
			case "last_step_index":
				if idx, err := strconv.Atoi(v); err == nil && idx >= 0 {
					stepIdx = idx
				}
			case "request_id":
				if reqID == "" && v != "" && len(v) <= 128 {
					reqID = v
				}
			case "model", "model_id", "model_name":
				if kvModel == "" && utf8.ValidString(v) && strings.TrimSpace(v) != "" {
					kvModel = strings.TrimSpace(v)
				}
			case "model_enum":
				if kvModelEnum == "" && utf8.ValidString(v) && strings.TrimSpace(v) != "" {
					kvModelEnum = strings.TrimSpace(v)
				}
			}
		}
		for _, cand := range []string{modelSlug, modelDisplay, kvModel, kvModelEnum} {
			if norm := normalizeTokenModelName(cand); norm != tokenModelUnknown {
				model = norm
				break
			}
		}
		if tokens > 0 {
			break
		}
	}
	if model == "" {
		model = tokenModelUnknown
	}
	return tokens, reqID, stepIdx, model
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// ---------------------------------------------------------------- generic usage-plugin discovery

// The quota footer uses the manifest's quota-footer tag or the existing
// token-usage tag.
func declaresQuotaFooter(mf LocalPluginManifest) bool {
	for _, keyword := range mf.Keywords {
		switch strings.ToLower(strings.TrimSpace(keyword)) {
		case "quota-footer", "quota_footer", "token-usage", "token_usage":
			return true
		}
	}
	return false
}

// quotaUsageLinkHref returns a safe, browser-navigable href for a plugin web
// page: Hub's authenticated loopback proxy route (/plugins/<id>/) when webURL
// is loopback, or a validated https:// URL for remote pages.
func quotaUsageLinkHref(id, webURL string) string {
	if proxy := pluginWebProxyURL(id, webURL); proxy != "" {
		return proxy
	}
	clean, err := validatePluginWebURL(webURL)
	if err != nil || clean == "" {
		return ""
	}
	u, err := url.Parse(clean)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return clean
}

// DiscoverUsageLink inspects installed local plugins non-blockingly and returns
// a ready web page link from a plugin that opted in to the quota footer.
func (m *LocalPluginManager) DiscoverUsageLink(triggerProbe bool, onReady func()) *QuotaUsageLink {
	if m == nil || strings.TrimSpace(m.collieDir) == "" {
		return nil
	}
	items, _ := m.discover()
	if len(items) == 0 {
		return nil
	}

	var best *QuotaUsageLink
	var bestService bool
	var pendingProbes []*discoveredLocalPlugin

	for _, it := range items {
		if it == nil || it.meta.Disabled || it.permError != "" || !declaresQuotaFooter(it.manifest) {
			continue
		}
		statusCmd, startCmd, _, _, _ := m.effectiveCommands(&it.manifest)
		m.mu.Lock()
		probe, hasProbe := m.probeCache[it.id]
		m.mu.Unlock()

		webURL := m.effectiveWebURL(it, probe)
		href := quotaUsageLinkHref(it.id, webURL)
		needsServiceConn := it.manifest.Kind == "service" || len(startCmd) > 0

		if hasProbe {
			if needsServiceConn && probe.state != "connected" {
				continue
			}
			if !needsServiceConn && probe.state == "disabled" {
				continue
			}
		} else if needsServiceConn || len(statusCmd) > 0 {
			if triggerProbe && len(statusCmd) > 0 {
				pendingProbes = append(pendingProbes, it)
			}
			continue
		}
		if href == "" {
			continue
		}
		name := cleanUsageLinkName(it.manifest.Name, it.id)
		if name == "" {
			continue
		}
		service := it.manifest.Kind == "service"
		if best == nil || (service && !bestService) || (service == bestService && it.id < best.PluginID) {
			best = &QuotaUsageLink{PluginID: it.id, Name: name, URL: href}
			bestService = service
		}
	}

	if triggerProbe && len(pendingProbes) > 0 {
		m.mu.Lock()
		bgCtx := m.backgroundCtxLocked()
		bgErr := bgCtx.Err()
		m.mu.Unlock()
		if bgErr == nil {
			for _, it := range pendingProbes {
				item := it
				go func() {
					pctx, cancel := context.WithTimeout(bgCtx, effectiveStatusTimeout(&item.manifest)+2*time.Second)
					defer cancel()
					pr := m.probeOne(pctx, item, false)
					if pr.state == "connected" && onReady != nil {
						onReady()
					}
				}()
			}
		}
	}

	return best
}

func cleanUsageLinkName(rawName, fallbackID string) string {
	s := strings.TrimSpace(rawName)
	if s == "" {
		s = strings.TrimSpace(fallbackID)
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}
