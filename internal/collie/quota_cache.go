package collie

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// subscribe returns a channel notified whenever the cached quota snapshot changes.
func (qm *quotaManager) subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	qm.mu.Lock()
	if qm.subs == nil {
		qm.subs = map[chan struct{}]struct{}{}
	}
	qm.subs[ch] = struct{}{}
	qm.mu.Unlock()
	return ch, func() {
		qm.mu.Lock()
		delete(qm.subs, ch)
		qm.mu.Unlock()
	}
}

func (qm *quotaManager) notifyLocked() {
	for ch := range qm.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// CachedSnapshot returns the currently cached snapshot without triggering any
// refresh or subprocesses (used by SSE streamState so idle connections never poll).
func (qm *quotaManager) CachedSnapshot() (QuotaSnapshot, bool) {
	qm.mu.Lock()
	qm.ensureLoadedLocked()
	now := qm.now()
	hasBase := qm.snapshot.UpdatedAt != "" || len(qm.snapshot.Agents) > 0
	var snap QuotaSnapshot
	if hasBase {
		snap = qm.viewLocked(now)
	}
	qm.mu.Unlock()

	qm.attachUsage(&snap, now, false)
	if !hasBase && snap.TokenUsage == nil && snap.UsageLink == nil {
		return QuotaSnapshot{}, false
	}
	if snap.Agents == nil {
		snap.Agents = []AgentQuota{}
	}
	return snap, true
}

func resolveQuotaKindFromAgents(agents []AgentQuota, agentKind string) string {
	target := normalizeQuotaKind(agentKind)
	if target == "" || len(agents) == 0 {
		return ""
	}
	fallbackAssoc := ""
	for _, ag := range agents {
		if len(ag.AgentKinds) == 0 {
			continue
		}
		for _, ak := range ag.AgentKinds {
			if normalizeQuotaKind(ak) == target {
				qk := normalizeQuotaKind(ag.Kind)
				if qk == "" {
					continue
				}
				if ag.Status == "ok" && len(ag.Pools) > 0 {
					return qk
				}
				if fallbackAssoc == "" {
					fallbackAssoc = qk
				}
			}
		}
	}
	if fallbackAssoc != "" {
		return fallbackAssoc
	}
	for _, ag := range agents {
		if normalizeQuotaKind(ag.Kind) == target {
			return target
		}
	}
	return ""
}

func cachedQuotaKindFromFile(path, agentKind string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var snap QuotaSnapshot
	if json.Unmarshal(b, &snap) != nil {
		return ""
	}
	return resolveQuotaKindFromAgents(snap.Agents, agentKind)
}

// CachedQuotaKindForAgent resolves the cached /api/quota agent kind backing
// agentKind from memory or the persisted quota cache without spawning probes.
func (qm *quotaManager) CachedQuotaKindForAgent(agentKind string) string {
	if qm == nil {
		return ""
	}
	qm.mu.Lock()
	defer qm.mu.Unlock()
	qm.ensureLoadedLocked()
	return resolveQuotaKindFromAgents(qm.snapshot.Agents, agentKind)
}

const maxQuotaAgentKinds = 16

// mergeQuotaAgentKinds normalizes, deduplicates, sorts, and caps associated
// agent kinds for a quota entry while excluding quotaKind itself.
func mergeQuotaAgentKinds(quotaKind string, lists ...[]string) []string {
	self := normalizeQuotaKind(quotaKind)
	seen := map[string]bool{}
	var out []string
	for _, list := range lists {
		for _, raw := range list {
			k := normalizeQuotaKind(raw)
			if k == "" || k == self || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	if len(out) > maxQuotaAgentKinds {
		out = out[:maxQuotaAgentKinds]
	}
	return out
}

// declaredAgentKindsByQuotaKind maps explicit plugin-declared quota_kind values
// to the standalone/override agent kinds that rely on them, so shared gateway
// plugins surface agent_kinds even when the bridge plugin has no status_cmd.
func (qm *quotaManager) declaredAgentKindsByQuotaKind() map[string][]string {
	if qm == nil || strings.TrimSpace(qm.collieDir) == "" {
		return nil
	}
	cat := DiscoverAgentPlugins(qm.collieDir)
	if len(cat.Plugins) == 0 {
		return nil
	}
	out := map[string][]string{}
	for _, spec := range cat.Plugins {
		if spec == nil || spec.QuotaKind == "" {
			continue
		}
		qk := normalizeQuotaKind(spec.QuotaKind)
		ak := normalizeQuotaKind(spec.ID)
		if qk == "" || ak == "" || qk == ak {
			continue
		}
		out[qk] = append(out[qk], ak)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (qm *quotaManager) isStaleLocked(now time.Time) bool {
	if qm.fetchedAt.IsZero() {
		return true
	}
	if now.Sub(qm.fetchedAt) >= qm.ttl {
		return true
	}
	// If any window's reset timestamp has passed since we last fetched, treat as stale.
	for _, a := range qm.snapshot.Agents {
		for _, p := range a.Pools {
			for _, w := range p.Windows {
				if w.ResetsAt == nil || *w.ResetsAt == "" {
					continue
				}
				if rt, err := time.Parse(time.RFC3339, *w.ResetsAt); err == nil {
					if !rt.After(now) && rt.After(qm.fetchedAt) {
						return true
					}
				}
			}
		}
	}
	return false
}

func (qm *quotaManager) cooldownRemainingLocked(now time.Time) int {
	if qm.lastManualAt.IsZero() || qm.cooldown <= 0 {
		return 0
	}
	elapsed := now.Sub(qm.lastManualAt)
	if elapsed >= qm.cooldown {
		return 0
	}
	rem := int(math.Ceil((qm.cooldown - elapsed).Seconds()))
	if rem < 0 {
		return 0
	}
	return rem
}

func (qm *quotaManager) viewLocked(now time.Time) QuotaSnapshot {
	agents := make([]AgentQuota, len(qm.snapshot.Agents))
	for i, a := range qm.snapshot.Agents {
		agents[i] = cloneAgentQuota(a)
	}
	return QuotaSnapshot{
		UpdatedAt:          qm.snapshot.UpdatedAt,
		Stale:              qm.isStaleLocked(now),
		Refreshing:         qm.inFlight != nil,
		RefreshCooldownSec: qm.cooldownRemainingLocked(now),
		Agents:             agents,
	}
}

func cloneAgentQuota(a AgentQuota) AgentQuota {
	out := a
	if len(a.AgentKinds) > 0 {
		out.AgentKinds = slices.Clone(a.AgentKinds)
	}
	if len(a.Pools) > 0 {
		out.Pools = make([]QuotaPool, len(a.Pools))
		for i, p := range a.Pools {
			cp := p
			if len(p.Models) > 0 {
				cp.Models = slices.Clone(p.Models)
			}
			if len(p.Windows) > 0 {
				cp.Windows = make([]QuotaWindow, len(p.Windows))
				for j, w := range p.Windows {
					cw := w
					if len(w.Models) > 0 {
						cw.Models = slices.Clone(w.Models)
					}
					if w.ResetsAt != nil {
						s := *w.ResetsAt
						cw.ResetsAt = &s
					}
					cp.Windows[j] = cw
				}
			}
			out.Pools[i] = cp
		}
	}
	return out
}

// ---------------------------------------------------------------- disk cache

func (qm *quotaManager) cacheFile() string {
	if qm.cacheDir == "" {
		return ""
	}
	return filepath.Join(qm.cacheDir, "quota.json")
}

func (qm *quotaManager) ensureLoadedLocked() {
	if qm.loaded {
		return
	}
	qm.loaded = true
	fp := qm.cacheFile()
	if fp == "" {
		return
	}
	b, err := os.ReadFile(fp)
	if err != nil {
		return
	}
	var snap QuotaSnapshot
	if json.Unmarshal(b, &snap) != nil {
		return
	}
	if snap.Agents == nil {
		snap.Agents = []AgentQuota{}
	}
	qm.snapshot = snap
	if snap.UpdatedAt != "" {
		if t, err := time.Parse(time.RFC3339, snap.UpdatedAt); err == nil {
			qm.fetchedAt = t
		}
	}
}

func (qm *quotaManager) saveDiskLocked() {
	fp := qm.cacheFile()
	if fp == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(fp), 0o700); err != nil {
		return
	}
	disk := QuotaSnapshot{
		UpdatedAt: qm.snapshot.UpdatedAt,
		Agents:    qm.snapshot.Agents,
	}
	if disk.Agents == nil {
		disk.Agents = []AgentQuota{}
	}
	b, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(fp), ".quota-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, fp); err != nil {
		os.Remove(tmpName)
	}
}
