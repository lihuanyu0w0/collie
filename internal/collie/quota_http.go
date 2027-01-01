package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

func (s *Server) quotaMgr() *quotaManager {
	if s == nil {
		return nil
	}
	s.quotaOnce.Do(func() {
		if s.quota == nil {
			dir := s.quotaDir
			if dir == "" {
				dir = s.collieDataDir()
			}
			s.quota = newQuotaManager(s.home, dir)
			s.quota.engineOverride = func(canonKind string) (EngineLaunchOverride, bool) {
				ov, _, ok := s.effectiveEngineOverride(canonKind)
				return ov, ok
			}
			if pm := s.sup.localPlugins(); pm != nil {
				s.quota.pluginMgr = pm
			}
		}
	})
	return s.quota
}

// ---------------------------------------------------------------- HTTP & SSE hooks

// The sidebar and dispatch picker can each request one model on a quota read.
func quotaDisplayModels(r *http.Request) []string {
	requested := r.URL.Query()["model"]
	var models []string
	for _, raw := range requested[:min(len(requested), 2)] {
		model := strings.TrimSpace(raw)
		if model != "" && !slices.Contains(models, model) {
			models = append(models, model)
		}
	}
	return models
}

func (s *Server) getQuota(w http.ResponseWriter, r *http.Request) {
	qm := s.quotaMgr()
	if qm == nil {
		writeJSON(w, 200, QuotaSnapshot{Agents: []AgentQuota{}})
		return
	}
	syncMode := r.URL.Query().Get("sync") == "1"
	models := quotaDisplayModels(r)
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("machine")), "all") {
		snap := s.collectAllMachinesQuota(r.Context(), false, syncMode, models)
		writeJSON(w, 200, snap)
		return
	}
	snap := qm.Get(r.Context(), syncMode)
	s.attachRecentWorkerUsage(&snap, qm.nowTime(), models...)
	writeJSON(w, 200, snap)
}

func (s *Server) refreshQuota(w http.ResponseWriter, r *http.Request) {
	qm := s.quotaMgr()
	if qm == nil {
		writeJSON(w, 200, QuotaSnapshot{Agents: []AgentQuota{}})
		return
	}
	models := quotaDisplayModels(r)
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("machine")), "all") {
		snap := s.collectAllMachinesQuota(r.Context(), true, true, models)
		writeJSON(w, 200, snap)
		return
	}
	snap := qm.Refresh(r.Context())
	s.attachRecentWorkerUsage(&snap, qm.nowTime(), models...)
	writeJSON(w, 200, snap)
}

func quotaMachineDisplayName(m Machine) string {
	if a := strings.TrimSpace(m.Alias); a != "" {
		return a
	}
	if n := strings.TrimSpace(m.Name); n != "" {
		return n
	}
	if strings.TrimSpace(m.ID) != "" {
		return strings.TrimSpace(m.ID)
	}
	return "local"
}

func nonNilAgentQuotas(in []AgentQuota) []AgentQuota {
	if in == nil {
		return []AgentQuota{}
	}
	return in
}

func (s *Server) collectAllMachinesQuota(ctx context.Context, refresh, syncMode bool, models []string) QuotaSnapshot {
	qm := s.quotaMgr()
	var localMachine Machine
	var remotes []Machine
	if s.herdr != nil {
		for _, m := range s.herdr.Machines() {
			if m.Local {
				localMachine = m
			} else if m.Online {
				remotes = append(remotes, m)
			}
		}
	}
	if localMachine.Name == "" && !localMachine.Local {
		localMachine = Machine{ID: "", Name: "local", Local: true, Online: true}
	}

	outMachines := make([]MachineQuota, 1+len(remotes))
	var localSnap QuotaSnapshot
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		if refresh {
			localSnap = qm.Refresh(ctx)
		} else {
			localSnap = qm.Get(ctx, syncMode)
		}
		outMachines[0] = MachineQuota{
			Machine:            "",
			Name:               quotaMachineDisplayName(localMachine),
			Local:              true,
			Online:             true,
			UpdatedAt:          localSnap.UpdatedAt,
			Stale:              localSnap.Stale,
			Refreshing:         localSnap.Refreshing,
			RefreshCooldownSec: localSnap.RefreshCooldownSec,
			Agents:             nonNilAgentQuotas(localSnap.Agents),
			TokenUsage:         cloneQuotaTokenUsage(localSnap.TokenUsage),
		}
	}()

	for i, rm := range remotes {
		wg.Add(1)
		go func(idx int, m Machine) {
			defer wg.Done()
			outMachines[idx] = s.fetchRemoteMachineQuota(ctx, m, refresh, syncMode)
		}(i+1, rm)
	}
	wg.Wait()

	mergedUpdated := localSnap.UpdatedAt
	anyStale := localSnap.Stale
	anyRefreshing := localSnap.Refreshing
	tokenUsageParts := make([]*QuotaTokenUsage, 0, len(outMachines))
	tokenUsageParts = append(tokenUsageParts, outMachines[0].TokenUsage)
	for _, mq := range outMachines[1:] {
		if mq.Stale {
			anyStale = true
		}
		if mq.Refreshing {
			anyRefreshing = true
		}
		if mergedUpdated == "" && mq.UpdatedAt != "" {
			mergedUpdated = mq.UpdatedAt
		}
		if mq.Online && mq.TokenUsage != nil {
			tokenUsageParts = append(tokenUsageParts, mq.TokenUsage)
		}
	}

	snap := QuotaSnapshot{
		UpdatedAt:          mergedUpdated,
		Stale:              anyStale,
		Refreshing:         anyRefreshing,
		RefreshCooldownSec: localSnap.RefreshCooldownSec,
		Agents:             nonNilAgentQuotas(localSnap.Agents),
		Machines:           outMachines,
		TokenUsage:         mergeQuotaTokenUsage(tokenUsageParts...),
		UsageLink:          cloneQuotaUsageLink(localSnap.UsageLink),
	}
	s.attachRecentWorkerUsage(&snap, qm.nowTime(), models...)
	return snap
}

func (s *Server) fetchRemoteMachineQuota(ctx context.Context, m Machine, refresh, syncMode bool) MachineQuota {
	base := MachineQuota{
		Machine: m.ID,
		Name:    quotaMachineDisplayName(m),
		Local:   false,
		Online:  m.Online,
		Agents:  []AgentQuota{},
	}
	if s.herdr == nil {
		base.Error = "远端节点连接不可用"
		return base
	}
	client, err := s.herdr.Client(m.ID)
	if err != nil {
		base.Online = false
		base.Error = "节点离线"
		return base
	}

	timeout := quotaRemoteFetchTimeout
	method := http.MethodGet
	endpoint := "http://node/api/quota"
	if refresh {
		timeout = quotaRemoteRefreshTimeout
		method = http.MethodPost
		endpoint = "http://node/api/quota/refresh"
	} else if syncMode {
		timeout = quotaRemoteRefreshTimeout
		endpoint = "http://node/api/quota?sync=1"
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(rctx, method, endpoint, nil)
	if err != nil {
		base.Error = "构建节点请求失败"
		return base
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		dur := time.Since(start).Round(time.Millisecond)
		timedOut := errors.Is(rctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded)
		log.Printf("quota remote machine=%s refresh=%v dur=%s timed_out=%v err=%v", m.ID, refresh, dur, timedOut, err)
		if timedOut {
			base.Error = "节点额度查询超时"
		} else {
			base.Error = "节点额度查询失败"
		}
		return base
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		base.Error = fmt.Sprintf("节点返回 HTTP %d", resp.StatusCode)
		return base
	}
	var snap QuotaSnapshot
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&snap); err != nil {
		base.Error = "解析节点额度响应失败"
		return base
	}
	base.UpdatedAt = snap.UpdatedAt
	base.Stale = snap.Stale
	base.Refreshing = snap.Refreshing
	base.RefreshCooldownSec = snap.RefreshCooldownSec
	base.Agents = nonNilAgentQuotas(snap.Agents)
	base.TokenUsage = cloneQuotaTokenUsage(snap.TokenUsage)
	return base
}

func (s *Server) onWorkerSettledQuota(kind string) {
	if s == nil || s.quota == nil {
		return
	}
	s.quota.OnWorkerSettled(kind)
}

func (s *Server) notifyQuotaWorkerUsage() {
	if s == nil || s.quota == nil {
		return
	}
	s.quota.notifyAsync()
}

func workerRecentUsageTime(w *Worker) time.Time {
	if w == nil {
		return time.Time{}
	}
	last := w.CreatedAt
	if w.ReportAt.After(last) {
		last = w.ReportAt
	}
	if w.EndedAt.After(last) {
		last = w.EndedAt
	}
	if w.IdleSince != nil && w.IdleSince.After(last) {
		last = *w.IdleSince
	}
	return last
}

// collectRecentWorkerUsage aggregates persisted workers active within the
// trailing 7-day window by (machine, kind, quota_kind, model) for fallback
// quota ring prioritization.
func (s *Server) collectRecentWorkerUsage(now time.Time) []QuotaWorkerUsage {
	if s == nil || s.sup == nil {
		return nil
	}
	sp := s.sup
	type rawSample struct {
		rawKind string
		model   string
		machine string
		lastAt  time.Time
	}

	sp.mu.Lock()
	if sp.st == nil || len(sp.st.Workers) == 0 {
		sp.mu.Unlock()
		return nil
	}
	if now.IsZero() {
		now = sp.now()
	}
	cutoff := now.Add(-quotaRecentWorkerWindow)
	overrides := cloneEngineOverrides(sp.st.Settings.EngineOverrides)
	samples := make([]rawSample, 0, len(sp.st.Workers))
	for _, w := range sp.st.Workers {
		if w == nil || w.StartupFailed {
			continue
		}
		rawKind := strings.TrimSpace(w.Kind)
		if rawKind == "" || strings.EqualFold(rawKind, "shell") {
			continue
		}
		lastAt := workerRecentUsageTime(w)
		if lastAt.IsZero() || lastAt.Before(cutoff) {
			continue
		}
		model, _, _ := resolveWorkerEffectiveRun(w)
		samples = append(samples, rawSample{
			rawKind: rawKind,
			model:   strings.TrimSpace(model),
			machine: strings.TrimSpace(w.Machine),
			lastAt:  lastAt,
		})
	}
	sp.mu.Unlock()

	if len(samples) == 0 {
		return nil
	}

	type aggKey struct {
		machine   string
		kind      string
		quotaKind string
		modelLow  string
	}
	type aggVal struct {
		kind      string
		quotaKind string
		model     string
		machine   string
		count     int
		lastAt    time.Time
	}

	qkCache := map[string]string{}
	resolveLocalQuotaKind := func(rawKind string) string {
		key := strings.ToLower(strings.TrimSpace(rawKind))
		if qk, ok := qkCache[key]; ok {
			return qk
		}
		qk := s.resolveRouterQuotaKind(rawKind, overrides)
		qkCache[key] = qk
		return qk
	}

	byKey := make(map[aggKey]*aggVal, len(samples))
	for _, sm := range samples {
		kind := normalizeQuotaKind(sm.rawKind)
		if kind == "" {
			continue
		}
		quotaKind := ""
		if sm.machine == "" {
			if qk := resolveLocalQuotaKind(sm.rawKind); qk != "" && qk != kind {
				quotaKind = qk
			}
		}
		k := aggKey{
			machine:   sm.machine,
			kind:      kind,
			quotaKind: quotaKind,
			modelLow:  strings.ToLower(sm.model),
		}
		cur := byKey[k]
		if cur == nil {
			byKey[k] = &aggVal{
				kind:      kind,
				quotaKind: quotaKind,
				model:     sm.model,
				machine:   sm.machine,
				count:     1,
				lastAt:    sm.lastAt,
			}
			continue
		}
		cur.count++
		if sm.lastAt.After(cur.lastAt) {
			cur.lastAt = sm.lastAt
			if sm.model != "" {
				cur.model = sm.model
			}
		}
	}

	if len(byKey) == 0 {
		return nil
	}
	vals := make([]*aggVal, 0, len(byKey))
	for _, v := range byKey {
		vals = append(vals, v)
	}
	sort.Slice(vals, func(i, j int) bool {
		a, b := vals[i], vals[j]
		if a.count != b.count {
			return a.count > b.count
		}
		if !a.lastAt.Equal(b.lastAt) {
			return a.lastAt.After(b.lastAt)
		}
		aLocal, bLocal := a.machine == "", b.machine == ""
		if aLocal != bLocal {
			return aLocal
		}
		if a.machine != b.machine {
			return a.machine < b.machine
		}
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		if a.quotaKind != b.quotaKind {
			return a.quotaKind < b.quotaKind
		}
		return a.model < b.model
	})
	if len(vals) > quotaRecentWorkerMaxItems {
		vals = vals[:quotaRecentWorkerMaxItems]
	}
	out := make([]QuotaWorkerUsage, len(vals))
	for i, v := range vals {
		out[i] = QuotaWorkerUsage{
			Kind:       v.kind,
			QuotaKind:  v.quotaKind,
			Model:      v.model,
			Machine:    v.machine,
			Count:      v.count,
			LastUsedAt: v.lastAt.UTC().Format(time.RFC3339),
		}
	}
	return out
}

type quotaBroadcastContext struct {
	activeKind      string
	activeModel     string
	dispatchEnabled bool
	workerKind      string
	workerModel     string
	models          []string
	key             string
}

func (s *Server) quotaBroadcastCtx() quotaBroadcastContext {
	var out quotaBroadcastContext
	if s == nil || s.sup == nil {
		return out
	}
	sp := s.sup
	sp.mu.Lock()
	eff := sp.effectiveRouterSettingsLocked()
	effOverrides := cloneEngineOverrides(eff.EngineOverrides)
	liveKind := normalizeQuotaKind(eff.RouterKind)
	routerModel := strings.TrimSpace(eff.RouterModel)
	if run := sp.routerRunLocked(); run != nil {
		if m := strings.TrimSpace(run[0]); m != "" {
			routerModel = m
		}
	} else if launch := sp.routerLaunchLocked(); launch != nil {
		if m := strings.TrimSpace(launch.Model); m != "" {
			routerModel = m
		}
	}
	out.activeKind = liveKind
	out.activeModel = routerModel
	out.dispatchEnabled = sp.st.Settings.ComposerDispatchBarEnabled
	if out.dispatchEnabled {
		out.workerKind = normalizeQuotaKind(sp.st.Settings.WorkerKind)
		if out.workerKind == "" {
			out.workerKind = "claude"
		}
		out.workerModel = strings.TrimSpace(sp.st.Settings.WorkerModel)
	}
	sp.mu.Unlock()
	if qk := s.resolveRouterQuotaKind(out.activeKind, effOverrides); qk != "" {
		out.activeKind = normalizeQuotaKind(qk)
	}
	add := func(m string) {
		m = strings.TrimSpace(m)
		if m == "" || slices.Contains(out.models, m) {
			return
		}
		out.models = append(out.models, m)
	}
	add(out.activeModel)
	add(out.workerModel)
	out.key = fmt.Sprintf("%s|%s|%v|%s|%s", out.activeKind, out.activeModel, out.dispatchEnabled, out.workerKind, out.workerModel)
	return out
}

func (s *Server) attachQuotaBroadcastMeta(snap *QuotaSnapshot, now time.Time, qctx quotaBroadcastContext) {
	if s == nil || snap == nil {
		return
	}
	s.attachRecentWorkerUsage(snap, now, qctx.models...)
	snap.Trigger = projectQuotaTrigger(snap, now, qctx.activeKind, qctx.activeModel, false)
	if qctx.dispatchEnabled && qctx.workerKind != "" {
		snap.DispatchTrigger = projectQuotaTrigger(snap, now, qctx.workerKind, qctx.workerModel, true)
	} else {
		snap.DispatchTrigger = nil
	}
}

func (s *Server) attachRecentWorkerUsage(snap *QuotaSnapshot, now time.Time, models ...string) {
	if s == nil || snap == nil {
		return
	}
	snap.RecentWorkerUsage = s.collectRecentWorkerUsage(now)
	projectQuotaDisplay(snap, now, models)
}
