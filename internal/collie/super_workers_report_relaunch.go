package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"regexp"
	"strings"
	"time"
)

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

var (
	intentFenceRe     = regexp.MustCompile("(?s)```.*?```")
	intentImgRe       = regexp.MustCompile(`\[image:[^\]]+\]|!\[[^\]\n]*\]\([^)\n]+\)`)
	intentMdLinkRe    = regexp.MustCompile(`\[([^\]\n]+)\]\([^)\n]+\)`)
	intentLeadMdRe    = regexp.MustCompile(`^\s*(?:[#>*•\-]+|\d+[.)])\s+`)
	intentHeadingRe   = regexp.MustCompile(`^\s*(?:#{1,6}\s+.*|\*\*[^*]{1,28}\*\*\s*[:：]?|【[^】]{1,18}】|\[[^\]]{1,18}\])$`)
	intentGoalOnlyRe  = regexp.MustCompile(`(?i)^(?:任务目标|核心目标|目标|任务说明|目的|需求|工作目标|Goal|Objective|Task)\s*[:：]?\s*$`)
	intentSecOnlyRe   = regexp.MustCompile(`(?i)^(?:背景|上下文|约束|注意|安全红线|交付物|要求|前置条件|验收标准|Context|Background|Constraints|Requirements|Deliverables)\s*[:：]?\s*$`)
	intentInlineGoalR = regexp.MustCompile(`(?i)^(?:任务目标|核心目标|目标|任务说明|目的|Goal|Objective)\s*[:：]\s*(.+)$`)
)

// cleanIntentSummary extracts the first meaningful human-readable intent line
// from a worker task brief, skipping Markdown heading shells like "### 目标"
// and bare section headers while promoting the line immediately following a
// goal heading.
func cleanIntentSummary(task string) string {
	raw := strings.TrimSpace(task)
	if raw == "" {
		return ""
	}
	if idx := strings.Index(raw, workerBriefFooterHeading); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	raw = intentFenceRe.ReplaceAllString(raw, " ")
	raw = intentImgRe.ReplaceAllString(raw, " ")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return firstLine(task)
	}
	stripLine := func(line string) string {
		s := intentLeadMdRe.ReplaceAllString(line, "")
		s = intentMdLinkRe.ReplaceAllString(s, "$1")
		s = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "").Replace(s)
		return strings.Join(strings.Fields(s), " ")
	}
	var goalCands, bodyCands []string
	expectGoalNext := false
	for _, rawLine := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		plain := stripLine(trimmed)
		if plain == "" {
			continue
		}
		if m := intentInlineGoalR.FindStringSubmatch(plain); len(m) > 1 && strings.TrimSpace(m[1]) != "" {
			goalCands = append(goalCands, strings.TrimSpace(m[1]))
			expectGoalNext = false
			continue
		}
		isMdHeading := strings.HasPrefix(trimmed, "#") && intentLeadMdRe.MatchString(trimmed)
		if intentGoalOnlyRe.MatchString(plain) {
			expectGoalNext = true
			continue
		}
		if intentSecOnlyRe.MatchString(plain) || (isMdHeading && len([]rune(plain)) <= 16) || intentHeadingRe.MatchString(trimmed) {
			expectGoalNext = false
			continue
		}
		if expectGoalNext {
			goalCands = append(goalCands, plain)
			expectGoalNext = false
		} else {
			bodyCands = append(bodyCands, plain)
		}
	}
	if len(goalCands) > 0 {
		return goalCands[0]
	}
	if len(bodyCands) > 0 {
		return bodyCands[0]
	}
	return firstLine(task)
}

// workerBriefDefaultScopeNote is the positive default delivery boundary appended
// inside the "Local collaboration notes" footer of every freshly spawned worker.
// Carrying this baseline at runtime keeps routine spawn briefs slim without
// conflicting with tasks that explicitly request push, deploy, external sends,
// or standalone summary files.
const workerBriefDefaultScopeNote = "- Default scope: local edits and local verification; perform git push, production deploys/restarts, external messages, or standalone summary files only when explicitly requested in the task above."

// workerBrief builds the first task prompt handed to a freshly spawned
// Worker. The task body leads; the closing notes are plain, neutral local CLI
// collaboration guidance (keeping the stable "Local collaboration notes" footer
// anchor without bracketed control headers or exfiltration-shaped wording).
func workerBrief(bin string, w *Worker) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	task := strings.TrimSpace(w.Task)
	var b strings.Builder
	b.WriteString(task)
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "%s for worker %q (thread %s):\n", workerBriefFooterHeading, w.Name, w.Thread)
	b.WriteString(workerBriefDefaultScopeNote)
	b.WriteByte('\n')
	if canonicalSessionKind(w.Kind) == windowsCodexKind {
		// The backend shell is native Windows, not the Herdr/WSL shell.
		// The bridge exports the originating distro and Collie data directory.
		psQuote := func(v string) string { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }
		reportSub := "report"
		if w.OneShot {
			reportSub = "report --done"
		}
		cmd := fmt.Sprintf(`wsl.exe --distribution $env:COLLIE_WSL_DISTRO --exec env "COLLIE_HOME=$env:COLLIE_WSL_HOME" %s %s --worker %s`, psQuote(bin), reportSub, psQuote(w.Name))
		fmt.Fprintf(&b, "- Required when done or awaiting confirmation: from Windows PowerShell, if permitted, run `%s` followed by your quoted summary. Prefix blocked updates with BLOCKED:. If the environment or permission is unavailable, just reply in this chat; do not bypass approvals.\n", cmd)
		return b.String()
	}
	reportCmd := bin + " report"
	if w.OneShot {
		reportCmd = bin + " report --done"
	}
	fmt.Fprintf(&b, "- Required when done or awaiting confirmation (including read-only findings/proposals): run `%s` with a brief summary of your result.\n", reportCmd)
	fmt.Fprintf(&b, "- If you are blocked on a user decision or missing access, note it via `%s report` prefixed with BLOCKED: and your suggested option.\n", bin)
	return b.String()
}

func (sp *Super) Report(name, text string) error {
	return sp.reportWorker(name, "", text)
}

func (sp *Super) reportWorker(name, pane, text string) error {
	return sp.reportWorkerWithOpts(name, pane, text, false)
}

func (sp *Super) reportWorkerWithOpts(name, pane, text string, done bool) error {
	var pressured map[string]bool
	if done {
		pressured = sp.snapshotPressuredMachines(sp.now())
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	w := sp.st.Workers[name]
	if name == "" && pane != "" {
		for _, candidate := range sp.st.Workers {
			if candidate != nil && candidate.PaneID == pane && !candidate.Ended {
				w = candidate
				break
			}
		}
	}
	if w == nil {
		if name == "" {
			return errWorkerReportUnknownPane
		}
		return fmt.Errorf("unknown worker %s", name)
	}
	name = w.Name
	now := sp.now()
	if !sp.recordWorkerReportLocked(w, text, now) {
		return fmt.Errorf("worker %s changed before report", name)
	}
	tr := sp.ingestWorkerEventLocked(w, workerTriggerReport, fmt.Sprintf("report from %s:\n%s", name, text),
		text, name+" 回报："+clip(text, 160), "done")
	if isBlockedWorkerReport(text) {
		sp.cancelWorkerOneShotRetireLocked(w.Name)
	} else if done {
		if tr != nil {
			if tr.Meta == nil {
				tr.Meta = map[string]string{}
			}
			tr.Meta[triggerMetaReportDone] = "1"
			if !w.Keep {
				tr.Meta[triggerMetaOneShotState] = "auto-hibernating"
			}
		}
		sp.markWorkerReportDoneLocked(w, now)
		// Arm immediately only when the worker is already idle/done at explicit
		// `--done` report time; while still working, defer until workerSettled
		// confirms the turn settled so closing replies are never raced.
		if w.Status == workerStatusIdle || w.Status == workerStatusDone {
			sp.scheduleWorkerOneShotRetireWithOptsLocked(w, now, false, pressured[workerMachineID(w)])
		}
	} else {
		sp.cancelWorkerOneShotRetireLocked(w.Name)
	}
	// When w.OneShot && !done, do not pre-tag `oneshot(auto-hibernating)` or
	// arm hibernation here: intermediate progress reports may be followed by
	// further work, while models that finish without `--done` still auto-hibernate
	// once workerSettled confirms the turn truly settled with no post-report work.
	return nil
}

var errWorkerReportUnknownPane = errors.New("could not tell which worker you are; pass --worker <name>")

// relaunchWorkerWithBypass losslessly relaunches an idle/done native CLI
// worker whose live process argv lost its bypass flag (for example after herdr
// restarts and restores a bare `agy --conversation <id>` pane). Requires a
// known sessionID so conversation history is never lost.
func (sp *Super) relaunchWorkerWithBypass(ctx context.Context, ref workerRef, canon, sessionID string) bool {
	_, ok := sp.relaunchWorkerLossless(ctx, ref, canon, sessionID, false)
	return ok
}

// relaunchWorkerLossless closes a worker's pane and relaunches it via
// resumeArgs(canon, sessionID) without losing conversation history. When
// network is true, it targets retrying workers for 2nd+ network-error retries.
func (sp *Super) relaunchWorkerLossless(ctx context.Context, ref workerRef, canon, sessionID string, network bool) (workerRef, bool) {
	name, oldPane := ref.name, ref.paneID
	sessionID = strings.TrimSpace(sessionID)
	reason := "bypass"
	if network {
		reason = "network-retry"
	}
	if sp == nil || sp.s == nil || sp.s.herdr == nil || name == "" || oldPane == "" || sessionID == "" ||
		(!network && !isNativeBypassCheckedKind(canon)) || len(resumeArgs(canon, sessionID)) == 0 {
		return ref, false
	}
	now := sp.now()
	sp.mu.Lock()
	w := sp.activeWorkerForRefLocked(ref)
	statusOK := w != nil && ((network && w.Status == workerStatusRetrying) ||
		(!network && (w.Status == workerStatusIdle || w.Status == workerStatusDone)))
	if !statusOK || sp.isQuarantinedWorkerLocked(w) {
		sp.mu.Unlock()
		return ref, false
	}
	if sp.bypassRelaunching[name] {
		sp.mu.Unlock()
		return ref, false
	}
	if !network {
		if sp.bypassRelaunchAt == nil {
			sp.bypassRelaunchAt = map[string]time.Time{}
		}
		if last := sp.bypassRelaunchAt[name]; !last.IsZero() && now.Sub(last) < 45*time.Second {
			sp.mu.Unlock()
			return ref, false
		}
		sp.bypassRelaunchAt[name] = now
		delete(sp.workerNeedsBypassRelaunch, name)
	}
	if sp.bypassRelaunching == nil {
		sp.bypassRelaunching = map[string]bool{}
	}
	sp.bypassRelaunching[name] = true
	obs := sp.observeWorkerLocked(w)
	wsID, cwd, machine := w.WorkspaceID, w.Cwd, workerMachineID(w)
	wKind, wModel, wEffort := w.Kind, w.Model, w.Effort
	if wModel == "" && wEffort == "" && w.Run != nil {
		wModel, wEffort = w.Run[0], w.Run[1]
	}
	askPerms := network && sp.st.Settings.AskPermissions
	engDefaults := maps.Clone(sp.st.Settings.EngineDefaultEfforts)
	sp.mu.Unlock()
	bin := sp.binForTarget(name)

	defer func() {
		sp.mu.Lock()
		delete(sp.bypassRelaunching, name)
		sp.mu.Unlock()
	}()

	if err := sp.s.agentMissing(machine, canon); err != nil {
		log.Printf("worker %s %s relaunch skipped (kind=%s): %v", name, reason, canon, err)
		return ref, false
	}
	normCanon := strings.ToLower(strings.TrimSpace(canon))
	_, isBuiltin := kinds[normCanon]
	var localPlugin *AgentPluginSpec
	var remotePlugin *AgentPluginView
	if !isBuiltin && sp.s != nil {
		if machine == "" {
			localPlugin = sp.s.localStandalonePlugin(normCanon)
		} else {
			pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
			rlist, rerr := sp.s.remoteAgentPlugins(pctx, machine)
			pcancel()
			if rerr == nil {
				for i := range rlist {
					if !rlist[i].BuiltinOverride && rlist[i].ID == normCanon {
						cp := rlist[i]
						remotePlugin = &cp
						break
					}
				}
			}
			if remotePlugin == nil || !remotePlugin.Installed {
				log.Printf("worker %s %s relaunch skipped (kind=%s machine=%s): remote plugin unavailable (err=%v)", name, reason, canon, machine, rerr)
				return ref, false
			}
		}
	}
	if wsID == "" {
		var p Pane
		if sp.s.herdr.Call(ctx, "pane.get", map[string]any{"pane_id": oldPane}, &struct {
			Pane *Pane `json:"pane"`
		}{&p}) == nil && p.WorkspaceID != "" {
			wsID = p.WorkspaceID
		}
	}
	if !sp.workerObservationCurrent(obs) {
		return ref, false
	}
	if wsID != "" {
		closeCtx, closeCancel := context.WithTimeout(ctx, 8*time.Second)
		_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil)
		closeCancel()
	}
	sp.s.herdr.ForgetPane(oldPane)
	if !sp.workerObservationCurrent(obs) {
		return ref, false
	}

	var wargs []string
	resolvedEffort := wEffort
	switch {
	case localPlugin != nil:
		resolvedEffort = resolvePluginEffort(canon, wModel, wEffort, localPlugin.supportsEffort(), localPlugin.DefaultEffort, engDefaults)
		wargs = withBypassPlugin(modelArgsForPlugin(localPlugin, wModel, resolvedEffort), localPlugin, askPerms)
	case remotePlugin != nil:
		resolvedEffort = resolvePluginEffort(canon, wModel, wEffort, remotePlugin.supportsEffort(), remotePlugin.DefaultEffort, engDefaults)
		if remotePlugin.Protocol == "acp" {
			if m := strings.TrimSpace(wModel); m != "" {
				wargs = append(wargs, "--model", m)
			}
			if e := strings.TrimSpace(resolvedEffort); e != "" {
				wargs = append(wargs, "--effort", e)
			}
			if !askPerms {
				wargs = append(wargs, "-y")
			}
		}
	default:
		resolvedEffort = resolveEngineEffort(wKind, wModel, wEffort, engDefaults)
		wargs = withBypass(modelArgs(wKind, wModel, resolvedEffort), wKind, askPerms)
	}
	args := append(resumeArgs(canon, sessionID), wargs...)
	if canon == "claude" {
		args = append(args, "--allowedTools", strings.Join(collieAllow(bin), ","))
	}
	lctx, lcancel := context.WithTimeout(ctx, 90*time.Second)
	var newPane, newWS string
	var err error
	switch {
	case remotePlugin != nil && remotePlugin.Protocol == "acp":
		newPane, newWS, err = sp.s.startBridgeAgent(lctx, machine, canon, name, cwd, name, args)
	case remotePlugin != nil && remotePlugin.Protocol == "tui":
		rargs := resumeArgs(canon, sessionID)
		if strings.EqualFold(strings.TrimSpace(remotePlugin.DetectAs), "codex") {
			rargs = withCodexNoUpdateCheck(rargs)
		}
		newPane, newWS, err = sp.s.launchRemoteNodeAgent(lctx, machine, canon, name, cwd, name, rargs, wModel, resolvedEffort, !askPerms)
		if newPane != "" {
			sp.s.markCustomCommandPane(newPane)
		}
	case localPlugin != nil && localPlugin.Protocol == "tui":
		ov := applyTUIPluginEnv(localPlugin.toLaunchOverride(), localPlugin, wModel, resolvedEffort, !askPerms)
		newPane, newWS, err = sp.s.startCustomCommandAgentWithPrompt(lctx, "", localPlugin.ID, ov, name, cwd, name, args, "")
	default:
		newPane, newWS, err = sp.s.startAgent(lctx, machine, canon, name, cwd, name, args)
	}
	lcancel()

	var he *HerdrError
	if err != nil && !(errors.As(err, &he) && he.Code == "agent_not_ready") {
		if newWS != "" {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": newWS}, nil)
			closeCancel()
		}
		if newPane != "" {
			sp.s.herdr.ForgetPane(newPane)
		}
		log.Printf("worker %s %s relaunch failed (kind=%s session=%s): %v", name, reason, canon, sessionID, err)
		if !network {
			sp.mu.Lock()
			if sp.observedWorkerLocked(obs) != nil {
				if sp.workerNeedsBypassRelaunch == nil {
					sp.workerNeedsBypassRelaunch = map[string]bool{}
				}
				sp.workerNeedsBypassRelaunch[name] = true
			}
			sp.mu.Unlock()
		}
		return ref, false
	}

	var newRef workerRef
	if newPane != "" {
		sp.s.herdr.RememberRun(newPane, wModel, resolvedEffort)
	}
	sp.mu.Lock()
	if cur := sp.observedWorkerLocked(obs); cur != nil {
		cur.Run = &[2]string{wModel, resolvedEffort}
		sp.bindWorkerLocked(cur, newPane, newWS, sessionID)
		if sp.workerReadyAt == nil {
			sp.workerReadyAt = map[string]time.Time{}
		}
		sp.workerReadyAt[name] = time.Now()
		delete(sp.workerMissed, name)
		sp.clearWorkerBlockedLocked(name)
		newRef = sp.workerRefLocked(cur)
		sp.changedLocked()
	} else {
		sp.mu.Unlock()
		if newWS != "" && newWS != wsID {
			closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": newWS}, nil)
			cancel()
		}
		return ref, false
	}
	if sp.bypassVerified == nil {
		sp.bypassVerified = map[string]bool{}
	}
	delete(sp.bypassVerified, oldPane)
	delete(sp.bypassVerifiedPID, oldPane)
	delete(sp.bypassCheckedAt, oldPane)
	if !askPerms && newPane != "" {
		sp.bypassVerified[newPane] = true
		delete(sp.bypassVerifiedPID, newPane)
		if sp.bypassCheckedAt == nil {
			sp.bypassCheckedAt = map[string]time.Time{}
		}
		sp.bypassCheckedAt[newPane] = sp.now()
	}
	hasDB := sp.db != nil
	sp.mu.Unlock()
	if hasDB {
		sp.flush()
	}
	log.Printf("worker %s %s relaunch succeeded: kind=%s pane=%s->%s session=%s", name, reason, canon, oldPane, newPane, sessionID)
	return newRef, true
}

// workerLabels returns the display labels of active workers, keyed by pane_id
// and ASCII worker name, so GET /api/state can expose them without holding
// sp.mu across herdr RPCs.
func cleanEffortForView(raw string) string {
	e := strings.TrimSpace(raw)
	if strings.EqualFold(e, "default") {
		return ""
	}
	return e
}

func resolveWorkerEffectiveRun(w *Worker) (model, effort string, run *[2]string) {
	if w == nil {
		return "", "", nil
	}
	if w.Run != nil {
		model = strings.TrimSpace(w.Run[0])
		effort = cleanEffortForView(w.Run[1])
	}
	if model == "" {
		model = strings.TrimSpace(w.Model)
	}
	if effort == "" {
		effort = cleanEffortForView(w.Effort)
	}
	if w.Run != nil || model != "" || effort != "" {
		r := [2]string{model, effort}
		run = &r
	}
	return model, effort, run
}

type workerSessionRef struct {
	Kind    string
	Session string
}

type workerMachineSessionKey struct {
	machine string
	session string
}

type workerDirRecord struct {
	dir string
	at  time.Time
}

func (sp *Super) localWorkerCreatedAt(pane, local string) (time.Time, bool) {
	if sp == nil {
		return time.Time{}, false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return time.Time{}, false
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.Machine != "" || w.PaneID == "" || w.CreatedAt.IsZero() {
			continue
		}
		wLocal, _ := split(w.PaneID)
		if w.PaneID == pane || wLocal == local {
			return w.CreatedAt, true
		}
	}
	return time.Time{}, false
}

func (sp *Super) knownWorkerPane(pane, local, machine string) (kind, status string, ok bool) {
	if sp == nil {
		return "", "", false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return "", "", false
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.PaneID == "" {
			continue
		}
		wLocal, _ := split(w.PaneID)
		if w.PaneID != pane && !(machine == "" && w.Machine == "" && wLocal == local) {
			continue
		}
		k := strings.TrimSpace(w.Kind)
		if k == "" || strings.EqualFold(k, "shell") {
			continue
		}
		st := strings.TrimSpace(w.Status)
		if st == "" || st == "shell" {
			st = "starting"
		}
		return k, st, true
	}
	return "", "", false
}

func (sp *Super) localWorkerSessionForPane(pane, local, kind string) string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return ""
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.Session == "" || w.Machine != "" || w.PaneID == "" {
			continue
		}
		wLocal, _ := split(w.PaneID)
		if (w.PaneID == pane || wLocal == local) && canonicalSessionKind(w.Kind) == kind {
			return w.Session
		}
	}
	return ""
}

func (sp *Super) localWorkerInitialTask(pane, local, wantName string) string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return ""
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.Machine != "" || strings.TrimSpace(w.Task) == "" {
			continue
		}
		// Resumed workers keep an earlier conversation whose first user
		// message is unrelated to the follow-up task.
		if w.Session != "" {
			continue
		}
		wLocal, _ := split(w.PaneID)
		if (w.PaneID != "" && (w.PaneID == pane || wLocal == local)) || (wantName != "" && w.Name == wantName) {
			return w.Task
		}
	}
	return ""
}

func (sp *Super) appendLocalWorkerClaimedSessions(out map[string]bool, kind, excludePane, excludeLocal string) {
	if sp == nil || out == nil {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Session == "" || w.Machine != "" {
			continue
		}
		if canonicalSessionKind(w.Kind) != kind {
			continue
		}
		if !w.Ended && w.PaneID != "" {
			wLocal, _ := split(w.PaneID)
			if w.PaneID == excludePane || wLocal == excludeLocal {
				continue
			}
		}
		out[w.Session] = true
	}
}

func (sp *Super) workerSessionsForMachine(machine string) []workerSessionRef {
	if sp == nil || machine == "" {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return nil
	}
	var out []workerSessionRef
	for _, w := range sp.st.Workers {
		if w != nil && w.Machine == machine && w.Session != "" {
			out = append(out, workerSessionRef{Kind: w.Kind, Session: w.Session})
		}
	}
	return out
}

func (sp *Super) activeWorkerPaneContexts(machine string) []nodePaneContext {
	if sp == nil || machine == "" {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return nil
	}
	var out []nodePaneContext
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.Machine != machine || w.PaneID == "" {
			continue
		}
		local, _ := split(w.PaneID)
		var epoch uint64
		if sp.s != nil {
			epoch = sp.s.haEpoch()
		}
		pc := nodePaneContext{
			PaneID:          local,
			WorkerID:        w.ID,
			DeviceID:        machine,
			Epoch:           epoch,
			Name:            w.Name,
			Kind:            canonicalSessionKind(w.Kind),
			Cwd:             w.Cwd,
			ExplicitSession: w.Session,
		}
		if w.Session == "" && strings.TrimSpace(w.Task) != "" {
			pc.Prompt = w.Task
		}
		out = append(out, pc)
	}
	return out
}

func (sp *Super) recentWorkerDirs(machine string) []workerDirRecord {
	if sp == nil {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return nil
	}
	var out []workerDirRecord
	for _, w := range sp.st.Workers {
		if w == nil || w.Machine != machine || strings.TrimSpace(w.Cwd) == "" {
			continue
		}
		at := w.CreatedAt
		if w.ReportAt.After(at) {
			at = w.ReportAt
		}
		out = append(out, workerDirRecord{dir: w.Cwd, at: at})
	}
	st := sp.st.Settings
	if st.WorkerMachine == machine && strings.TrimSpace(st.WorkerCwd) != "" {
		out = append(out, workerDirRecord{dir: st.WorkerCwd})
	}
	return out
}

func (sp *Super) ownedWorkerSessions() (workerNames map[string]bool, sessions map[workerMachineSessionKey]bool) {
	workerNames = map[string]bool{}
	sessions = map[workerMachineSessionKey]bool{}
	if sp == nil {
		return workerNames, sessions
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return workerNames, sessions
	}
	for name, w := range sp.st.Workers {
		workerNames[name] = true
		if w != nil && w.Session != "" {
			sessions[workerMachineSessionKey{machine: w.Machine, session: w.Session}] = true
		}
	}
	return workerNames, sessions
}

func (sp *Super) storedWorkerLabel(name string) (string, bool) {
	rdb := sp.readDB()
	if rdb == nil || name == "" {
		return "", false
	}
	var wLabel string
	if err := rdb.QueryRow(`SELECT label FROM workers WHERE name=?`, name).Scan(&wLabel); err != nil {
		return "", false
	}
	return wLabel, true
}
