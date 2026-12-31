package collie

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
)

// The model and effort the router was launched with, kept across hub restarts.
func (sp *Super) setRouterRun(run [2]string) {
	sp.routerRun = &run
	if sp.db != nil {
		b, _ := json.Marshal(run)
		sp.setRouterKVLocked("router_run", string(b))
	}
}

func (sp *Super) routerRunLocked() *[2]string {
	if sp.routerRun == nil && sp.st != nil {
		var run [2]string
		if json.Unmarshal([]byte(sp.st.routerKV["router_run"]), &run) == nil {
			sp.routerRun = &run
		}
	}
	return sp.routerRun
}

// routerLaunchConfig captures every setting that requires a fresh Collie router
// session to take effect.
type routerLaunchConfig struct {
	Kind           string   `json:"kind"`
	Model          string   `json:"model,omitempty"`
	Effort         string   `json:"effort,omitempty"`
	Args           []string `json:"args,omitempty"`
	AskPermissions bool     `json:"ask_permissions,omitempty"`
	OverrideCmd    string   `json:"override_cmd,omitempty"`
}

func routerLaunchOf(st Settings) routerLaunchConfig {
	k := kinds[st.RouterKind]
	if k == "" {
		k = st.RouterKind
	}
	args := make([]string, 0, len(st.RouterArgs))
	for _, a := range st.RouterArgs {
		if t := strings.TrimSpace(a); t != "" {
			args = append(args, t)
		}
	}
	ovCmd := ""
	if !isBridgeKind(k) {
		if ov, ok := st.EngineOverrides[k]; ok {
			ovCmd = strings.TrimSpace(ov.Command)
		}
	}
	return routerLaunchConfig{
		Kind:           k,
		Model:          strings.TrimSpace(st.RouterModel),
		Effort:         resolveEngineEffort(st.RouterKind, st.RouterModel, st.RouterEffort, st.EngineDefaultEfforts),
		Args:           args,
		AskPermissions: st.AskPermissions,
		OverrideCmd:    ovCmd,
	}
}

func (sp *Super) routerLaunchConfigFor(st Settings) routerLaunchConfig {
	cfg := routerLaunchOf(st)
	if sp != nil {
		cfg.Effort = sp.resolveRouterEffortLocked(st)
	}
	return cfg
}

func routerLaunchEqual(a, b routerLaunchConfig) bool {
	if a.Kind != b.Kind || a.Model != b.Model || a.Effort != b.Effort || a.AskPermissions != b.AskPermissions || a.OverrideCmd != b.OverrideCmd {
		return false
	}
	return slices.Equal(a.Args, b.Args)
}

func (sp *Super) setRouterLaunch(cfg routerLaunchConfig) {
	cp := cfg
	sp.routerLaunch = &cp
	if sp.db != nil {
		b, _ := json.Marshal(cp)
		sp.setRouterKVLocked("router_launch", string(b))
	}
}

func (sp *Super) routerLaunchLocked() *routerLaunchConfig {
	if sp.routerLaunch == nil && sp.st != nil {
		var cfg routerLaunchConfig
		if json.Unmarshal([]byte(sp.st.routerKV["router_launch"]), &cfg) == nil && cfg.Kind != "" {
			sp.routerLaunch = &cfg
		}
	}
	return sp.routerLaunch
}

func normalizeKindToken(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	if canon, ok := kinds[k]; ok {
		return canon
	}
	return k
}

// routerExpectedLiveKindLocked resolves the canonical Herdr agent kind expected
// on the live router pane for wantKind. Standalone TUI plugins reuse their
// launch detection rule (detect_as, falling back to the plugin ID) so a pane
// reported as the underlying native engine matches when config is in sync while
// mismatched pane types still report pending=true.
func (sp *Super) routerExpectedLiveKindLocked(wantKind string, st Settings) string {
	wantNorm := normalizeKindToken(wantKind)
	if wantNorm == "" {
		return ""
	}
	if _, isBuiltin := kinds[wantNorm]; isBuiltin {
		if ov, ok := st.EngineOverrides[wantNorm]; ok && strings.TrimSpace(ov.Command) != "" {
			if det := customCommandDetectKind(ov, wantNorm); det != "" && !strings.EqualFold(det, "none") {
				return normalizeKindToken(det)
			}
		} else if sp != nil && sp.s != nil && (sp.s.dataDir != "" || sp.dir != "" || sp.s.home != "") {
			if p := sp.s.localBuiltinOverridePlugin(wantNorm); p != nil {
				if det := customCommandDetectKind(p.toLaunchOverride(), wantNorm); det != "" && !strings.EqualFold(det, "none") {
					return normalizeKindToken(det)
				}
			}
		}
		return wantNorm
	}
	var spec *AgentPluginSpec
	if sp != nil {
		if sp.s != nil {
			spec = sp.s.localStandalonePlugin(wantNorm)
		} else if sp.dir != "" {
			for _, p := range DiscoverAgentPlugins(sp.dir).Plugins {
				if !p.BuiltinOverride && p.ID == wantNorm {
					spec = p
					break
				}
			}
		}
	}
	if spec != nil && spec.Protocol == "tui" {
		if det := customCommandDetectKind(spec.toLaunchOverride(), spec.ID); det != "" && !strings.EqualFold(det, "none") {
			return normalizeKindToken(det)
		}
	}
	return wantNorm
}

func (sp *Super) routerPendingLocked(liveKind string, st Settings) bool {
	want := sp.routerLaunchConfigFor(st)
	if launch := sp.routerLaunchLocked(); launch != nil {
		if !routerLaunchEqual(*launch, want) {
			return true
		}
	} else if run := sp.routerRunLocked(); run != nil {
		if *run != [2]string{want.Model, want.Effort} {
			return true
		}
	}
	liveNorm := normalizeKindToken(liveKind)
	wantNorm := normalizeKindToken(want.Kind)
	if liveNorm == "" || wantNorm == "" || liveNorm == wantNorm {
		return false
	}
	expected := sp.routerExpectedLiveKindLocked(wantNorm, st)
	return expected != "" && liveNorm != expected
}

// routerActiveAgentKindLocked resolves the logical router agent kind currently
// running (or configured to launch when asleep). For live panes launched from a
// standalone TUI plugin declaring detect_as, this recovers the launched plugin
// ID while preserving Herdr's detected kind on routerView.Kind.
func (sp *Super) routerActiveAgentKindLocked(alive bool, liveKind string, eff Settings) string {
	effNorm := normalizeKindToken(eff.RouterKind)
	if !alive {
		return effNorm
	}
	liveNorm := normalizeKindToken(liveKind)
	if launch := sp.routerLaunchLocked(); launch != nil && strings.TrimSpace(launch.Kind) != "" {
		launchNorm := normalizeKindToken(launch.Kind)
		if liveNorm == "" || liveNorm == launchNorm {
			return launchNorm
		}
		if expected := sp.routerExpectedLiveKindLocked(launchNorm, eff); expected != "" && liveNorm == expected {
			return launchNorm
		}
	} else if effNorm != "" {
		if liveNorm == "" || liveNorm == effNorm {
			return effNorm
		}
		if expected := sp.routerExpectedLiveKindLocked(effNorm, eff); expected != "" && liveNorm == expected {
			return effNorm
		}
	}
	return firstNonEmpty(liveNorm, effNorm)
}

// resolveRouterQuotaKind resolves the /api/quota agent kind backing agentKind.
// Precedence:
//  1. Explicit quota_kind on EngineLaunchOverride or matching plugin manifest/agent spec.
//  2. Observed quota.kind from an enabled plugin's in-memory probe cache.
//  3. Cached quota snapshot mapping (including persisted cache/quota.json agent_kinds).
//  4. Normalized agentKind itself (preserving honest unknown degradation when untracked).
func (s *Server) resolveRouterQuotaKind(agentKind string, overrides map[string]EngineLaunchOverride) string {
	norm := normalizeKindToken(agentKind)
	if norm == "" {
		return ""
	}
	hasLocalDir := s != nil && (s.dataDir != "" || s.home != "" || (s.sup != nil && s.sup.dir != ""))
	if _, isBuiltin := kinds[norm]; isBuiltin {
		if ov, ok := overrides[norm]; ok && strings.TrimSpace(ov.Command) != "" {
			if qk := normalizeQuotaKind(ov.QuotaKind); qk != "" {
				return qk
			}
		}
		if hasLocalDir {
			if p := s.localBuiltinOverridePlugin(norm); p != nil {
				if qk := normalizeQuotaKind(p.QuotaKind); qk != "" {
					return qk
				}
			}
		}
	} else if hasLocalDir {
		if p := s.localStandalonePlugin(norm); p != nil {
			if qk := normalizeQuotaKind(p.QuotaKind); qk != "" {
				return qk
			}
		}
	}

	if s != nil {
		var supPlugins *LocalPluginManager
		if s.sup != nil {
			supPlugins = s.sup.plugins
		}
		if supPlugins != nil {
			if qk := supPlugins.CachedQuotaKindForAgent(norm); qk != "" {
				return qk
			}
		}
		if s.quota != nil && s.quota.pluginMgr != nil && s.quota.pluginMgr != supPlugins {
			if qk := s.quota.pluginMgr.CachedQuotaKindForAgent(norm); qk != "" {
				return qk
			}
		}
		if s.quota != nil {
			if qk := s.quota.CachedQuotaKindForAgent(norm); qk != "" {
				return qk
			}
		} else if cacheRoot := firstNonEmpty(s.quotaDir, s.dataDir, func() string {
			if s.sup != nil {
				return s.sup.dir
			}
			return ""
		}()); cacheRoot != "" {
			if qk := cachedQuotaKindFromFile(filepath.Join(cacheRoot, "cache", "quota.json"), norm); qk != "" {
				return qk
			}
		}
	}
	return normalizeQuotaKind(norm)
}
