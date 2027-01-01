package collie

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func isAgentBlockedWorkingErr(err error) bool {
	var he *HerdrError
	if !errors.As(err, &he) || he.Code != "agent_blocked" {
		return false
	}
	return strings.Contains(strings.ToLower(he.Message), "working")
}

func isDreamRetryableStartErr(err error) bool {
	if err == nil {
		return false
	}
	if isHerdrUnavailableErr(err) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var he *HerdrError
	if errors.As(err, &he) {
		switch he.Code {
		case "agent_not_ready", "agent_not_found":
			return true
		case "agent_blocked":
			return isAgentBlockedWorkingErr(he)
		}
	}
	return false
}

func friendlyDreamStartError(err error) string {
	if err == nil {
		return "整理记忆暂时没能开始，Collie 已先恢复日常对话，稍后可手动再试"
	}
	var he *HerdrError
	if errors.As(err, &he) {
		low := strings.ToLower(he.Message)
		switch he.Code {
		case "agent_blocked":
			if strings.Contains(low, "working") {
				return "整理记忆暂时没能开始：会话状态一直显示忙碌，多次等待并重建会话后仍未恢复空闲，Collie 已先恢复日常对话，稍后可手动再试"
			}
			return "整理记忆暂时没能开始：整理会话停在了一个需要确认的界面，无法自动继续，Collie 已先恢复日常对话"
		case "agent_not_ready", "agent_not_found":
			return "整理记忆暂时没能开始：整理会话启动超时，重试后仍未就绪，Collie 已先恢复日常对话，稍后可手动再试"
		case "machine_offline":
			return "整理记忆暂时没能开始：运行环境暂时离线，Collie 已先恢复日常对话"
		}
	}
	if isHerdrUnavailableErr(err) {
		return "整理记忆暂时没能开始：本地终端服务暂时不可用，Collie 已先恢复日常对话，稍后可手动再试"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "整理记忆暂时没能开始：等待整理会话就绪超时，Collie 已先恢复日常对话，稍后可手动再试"
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return "整理记忆暂时没能开始，Collie 已先恢复日常对话，稍后可手动再试"
	}
	return "整理记忆暂时没能开始：" + msg
}

// StartDream puts Collie to sleep and starts the dream session.
func (sp *Super) StartDream(ctx context.Context, reason string) error {
	sp.mu.Lock()
	if sp.isHubUpdatingLocked() {
		sp.mu.Unlock()
		return errors.New("Hub 正在更新重启，请稍后再整理记忆")
	}
	if sp.dream != nil || sp.handoverBusyLocked() {
		sp.mu.Unlock()
		return errors.New("Collie 正在整理记忆")
	}
	at := sp.now()
	d := &dreamRun{at: at, reason: reason}
	sp.dream = d
	kind := sp.st.Settings.RouterKind
	args := sp.dreamArgsLocked()
	var entry *Entry
	if reason != "nightly" {
		entry = sp.addSilentEntryLocked("event", mainThread, "Collie 睡一会儿，回顾最近的对话、整理记忆（做梦）", "", "info")
	}
	sp.mu.Unlock()
	sp.setActiveDream(at, reason)

	go func() {
		bg, cancel := context.WithTimeout(context.Background(), dreamLaunchTimeout)
		defer cancel()
		var preDreamRef string
		fail := func(err error) {
			log.Printf("dream (%s): %v", reason, err)
			sp.closeDreamWorkspaces(context.Background())
			sp.clearActiveDream()
			nowFail := sp.now()
			retryScheduled := false
			sp.mu.Lock()
			if sp.dream == d {
				sp.dream = nil
			}
			sp.routerLaunchAt = time.Time{}
			sp.resetRouterTurnStateLocked()
			sp.resetRouterBaselineLocked(true)
			skipEnsureRouter := sp.isHubUpdatingLocked() || sp.hasReadyPendingUpdateLocked()
			if reason == "nightly" && isDreamRetryableStartErr(err) {
				if okRetry, attempt, max, wait := sp.scheduleNightlyDreamRetryLocked(nowFail); okRetry {
					retryScheduled = true
					log.Printf("dream: nightly start deferred (%d/%d), retrying in %s", attempt, max, wait)
				}
			}
			if !retryScheduled {
				if reason == "nightly" {
					sp.resetNightlyDreamRetryLocked()
				}
				sp.addSilentEntryLocked("event", mainThread, friendlyDreamStartError(err), "", "error")
			}
			sp.mu.Unlock()
			if !retryScheduled {
				if reason == "nightly" {
					// Always advance nightly watermark on final failure to avoid a retry spin.
					sp.setLastDream(nowFail)
				}
				sp.setLastDreamOutcome("failed")
				sp.recordDreamRun(nowFail, "failed", friendlyDreamStartError(err))
			}
			if !skipEnsureRouter {
				sp.ensureRouter(context.Background())
			}
			sp.notifyPendingUpdateWake()
		}
		// Collie's current session ends here; its log is part of what gets reviewed.
		var routerPane string
		if live, ok := sp.liveAgents(bg); ok {
			if a, ok := live[routerName]; ok {
				routerPane = a.Pane
				if a.Session != "" {
					k := normalizeRouterLiveKind(a.Kind)
					endedAt := sp.now()
					e := &Ended{Kind: k, Cwd: sp.routerDir(), Name: routerName, Session: a.Session, Ended: endedAt,
						Title: "Collie · 做梦前的会话（" + endedAt.Format("01-02 15:04") + "）"}
					sp.s.remember(e)
					preDreamRef = "h:" + e.ID
					if entry != nil {
						sp.mu.Lock()
						entry.Ref = preDreamRef
						sp.changedLocked()
						sp.mu.Unlock()
					}
				}
			}
		}
		sp.closeRouterWorkspaces(bg, routerPane)
		sp.closeDreamWorkspaces(bg)
		sp.mu.Lock()
		// Capture any pending pure-external guard BEFORE resetRouterTurnStateLocked()
		// clears it, and enforce with ignoreDreaming=true because sp.dream is already set.
		preDreamGuard := sp.takeInstructionsGuardLocked()
		sp.resetRouterTurnStateLocked()
		sp.resetRouterBaselineLocked(true)
		sp.mu.Unlock()
		if err := sp.writeRouterFiles(); err != nil {
			log.Printf("router files: %v", err)
		}
		sp.enforceInstructionsGuardWithOptions(preDreamGuard, true)
		sp.snapshotMemoryHistory(bg, "dream: pre")
		if err := sp.writeDreamInput(); err != nil {
			fail(err)
			return
		}
		os.MkdirAll(filepath.Join(sp.routerDir(), "dreams"), 0o700)
		baseline := sp.snapshotDreamJournals()
		sp.mu.Lock()
		if sp.dream == d {
			d.baseline = baseline
		}
		sp.mu.Unlock()
		dreamKind := kinds[kind]
		if dreamKind == "" {
			dreamKind = kind
		}
		migrate := ""
		if sp.legacyMemory() {
			migrate = "\nFirst: " + migrateNote + "\n"
		}
		sp.mu.Lock()
		askPerms := sp.st.Settings.AskPermissions
		sp.mu.Unlock()
		prompt := sp.buildDreamPrompt(journalName(at), sp.cliBin(), upFrontBudget>>10, migrate, askPerms)
		paneID, err := sp.launchAndPromptDream(bg, dreamKind, args, prompt)
		if err != nil {
			fail(err)
			return
		}
		sp.mu.Lock()
		if sp.dream == d {
			d.started = true
			if paneID != "" {
				d.pane = paneID
			}
		}
		if reason == "nightly" {
			// Clear the backoff gate once the run starts, but preserve today's retry
			// counter until finishDream confirms actual journal completion.
			sp.dreamRetryAfter = time.Time{}
			if entry == nil {
				sp.addSilentEntryLocked("event", mainThread, "Collie 睡一会儿，回顾最近的对话、整理记忆（做梦）", preDreamRef, "info")
			}
		}
		sp.mu.Unlock()
	}()
	return nil
}

func (sp *Super) launchAndPromptDream(ctx context.Context, dreamKind string, args []string, prompt string) (string, error) {
	if sp.s == nil || sp.s.herdr == nil {
		return "", errors.New("herdr unavailable")
	}
	attempts := dreamMaxLaunchAttempts
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			if lastErr != nil {
				return "", lastErr
			}
			return "", ctx.Err()
		}
		if attempt > 0 {
			log.Printf("dream: relaunching clean dream session (attempt %d/%d, prev=%v)", attempt+1, attempts, lastErr)
		}
		sp.closeDreamWorkspaces(ctx)
		paneID, _, err := sp.s.startAgent(ctx, "", dreamKind, dreamName, sp.routerDir(), dreamLabel, args)
		if err != nil {
			var he *HerdrError
			if !(errors.As(err, &he) && he.Code == "agent_not_ready") {
				lastErr = err
				if isDreamRetryableStartErr(err) && attempt+1 < attempts {
					continue
				}
				return "", err
			}
		}
		timeout := dreamPromptTimeout
		if attempt+1 < attempts && dreamPromptFirstTimeout > 0 && dreamPromptFirstTimeout < timeout {
			timeout = dreamPromptFirstTimeout
		}
		err, relaunch := sp.promptDreamSession(ctx, paneID, prompt, timeout, attempt+1 < attempts)
		if err == nil {
			if paneID == "" {
				paneID = sp.s.herdr.paneOfName(ctx, dreamName)
			}
			return paneID, nil
		}
		lastErr = err
		if !relaunch || attempt+1 >= attempts {
			return "", err
		}
	}
	return "", lastErr
}

func (sp *Super) promptDreamSession(ctx context.Context, paneID, prompt string, timeout time.Duration, canRelaunch bool) (error, bool) {
	deadline := time.Now().Add(timeout)
	poll := dreamPromptPoll
	if poll <= 0 {
		poll = 2 * time.Second
	}
	var (
		workingSince time.Time
		lastHash     string
		hashSince    time.Time
		lastErr      error
	)
	for {
		err := sp.s.herdr.Prompt(ctx, dreamName, prompt)
		if err == nil {
			return nil, false
		}
		lastErr = err
		var he *HerdrError
		if !errors.As(err, &he) {
			return err, isHerdrUnavailableErr(err) && canRelaunch
		}
		now := time.Now()
		pane := paneID
		if pane == "" {
			pane = sp.s.herdr.paneOfName(ctx, dreamName)
		}
		switch he.Code {
		case "agent_not_ready", "agent_not_found":
			workingSince = time.Time{}
			lastHash = ""
			hashSince = time.Time{}
			if pane != "" {
				sp.trustOwnDir(ctx, pane)
			}
		case "agent_blocked":
			if isAgentBlockedWorkingErr(he) {
				if workingSince.IsZero() {
					workingSince = now
				}
				if pane != "" {
					if rr, rerr := sp.s.herdr.Read(ctx, pane, "detection", "text", 0); rerr == nil {
						h := progressHash(rr.Text)
						if h != lastHash {
							lastHash = h
							hashSince = now
						}
						if screenLooksIdle(rr.Text) && now.Sub(hashSince) >= dreamStaleWorkingSettle {
							if derr := sp.s.herdr.PromptPaneDirect(ctx, pane, prompt); derr == nil {
								log.Printf("dream: recovered from stale working status on %s via direct dispatch", pane)
								return nil, false
							} else {
								lastErr = derr
							}
						}
						if canRelaunch && now.Sub(workingSince) >= dreamRelaunchAfterWorking && now.Sub(hashSince) >= dreamRelaunchStaticMin {
							return lastErr, true
						}
					} else if canRelaunch && now.Sub(workingSince) >= dreamRelaunchAfterWorking {
						return lastErr, true
					}
				} else if canRelaunch && now.Sub(workingSince) >= dreamRelaunchAfterWorking {
					return lastErr, true
				}
			} else {
				workingSince = time.Time{}
				lastHash = ""
				hashSince = time.Time{}
				if pane != "" && sp.answerTrust(ctx, pane, sp.routerDir()) {
					log.Printf("dream: trusted router directory %s on %s", sp.routerDir(), pane)
				}
			}
		default:
			return err, false
		}
		if now.After(deadline) || ctx.Err() != nil {
			return lastErr, canRelaunch && isDreamRetryableStartErr(lastErr)
		}
		select {
		case <-ctx.Done():
			return lastErr, false
		case <-time.After(poll):
		}
	}
}

func (sp *Super) driveDream(ctx context.Context, d *dreamRun, live map[string]liveAgent) {
	now := sp.now()
	sp.mu.Lock()
	started := d.started
	sp.mu.Unlock()
	if !started {
		if now.Sub(d.at) > 5*time.Minute { // the launcher goroutine is stuck
			sp.finishDream(ctx, d, false)
		}
		return
	}
	a, alive := live[dreamName]
	if alive && a.Status == "blocked" {
		if a.Pane != "" && sp.s != nil && sp.s.herdr != nil {
			sp.trustOwnDir(ctx, a.Pane)
		}
		sp.mu.Lock()
		if d.blockedAt.IsZero() {
			d.blockedAt = now
		} else if !d.told && now.Sub(d.blockedAt) > time.Minute {
			d.told = true
			sp.addSilentEntryLocked("event", mainThread, "Collie 整理记忆时停在一个确认上，点这里看看", dreamName, "blocked")
		}
		sp.mu.Unlock()
	} else {
		sp.mu.Lock()
		d.blockedAt = time.Time{}
		sp.mu.Unlock()
	}
	sp.mu.Lock()
	if alive {
		if a.Pane != "" {
			d.pane = a.Pane
		}
		d.missingAt = time.Time{}
	} else if !d.worked && d.missingAt.IsZero() {
		d.missingAt = now
	}
	switch {
	case alive && a.Status == "working":
		d.worked, d.idleAt = true, time.Time{}
	case alive && (a.Status == "idle" || a.Status == "done") && d.idleAt.IsZero():
		d.idleAt = now
	}
	worked, idleAt, missingAt := d.worked, d.idleAt, d.missingAt
	sp.mu.Unlock()
	wait := now.Sub(d.at)
	switch {
	case worked && !idleAt.IsZero() && now.Sub(idleAt) > 6*time.Second:
		sp.finishDream(ctx, d, true)
	case !alive && worked,
		!alive && !worked && !missingAt.IsZero() && now.Sub(missingAt) > 15*time.Second,
		wait > 25*time.Minute,
		!worked && !idleAt.IsZero() && now.Sub(idleAt) > 2*time.Minute:
		sp.finishDream(ctx, d, worked)
	}
}

func appendDreamVolumeStats(journalPath, statsLine string) {
	if journalPath == "" || strings.TrimSpace(statsLine) == "" {
		return
	}
	b, err := os.ReadFile(journalPath)
	if err != nil {
		return
	}
	content := string(b)
	for _, raw := range strings.Split(content, "\n") {
		l := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), ">-*• "))
		if isDreamStatsLine(l) {
			return
		}
	}
	if len(content) > 0 && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += statsLine + "\n"
	_ = os.WriteFile(journalPath, []byte(content), 0o600)
}

func (sp *Super) finishDream(ctx context.Context, d *dreamRun, ok bool) {
	var (
		reason   string
		at       time.Time
		pane     string
		baseline map[string]dreamFileStamp
	)
	if d != nil {
		reason = d.reason
		at = d.at
		sp.mu.Lock()
		pane = d.pane
		baseline = d.baseline
		sp.mu.Unlock()
	}

	var (
		journalPath string
		hasJournal  bool
	)
	if ok {
		journalPath, hasJournal = sp.findDreamJournal(at, baseline)
	}

	var (
		paneErrMsg   string
		paneAuthWall bool
		failReason   string
	)
	if !ok || !hasJournal {
		if pane == "" && sp.s != nil && sp.s.herdr != nil {
			pane = sp.s.herdr.paneOfName(ctx, dreamName)
		}
		paneErrMsg, paneAuthWall = sp.inspectDreamPaneError(ctx, pane)
		if ok && !hasJournal {
			ok = false
			if paneErrMsg != "" {
				failReason = paneErrMsg + " (no dream journal produced)"
			} else {
				failReason = "no dream journal produced"
			}
		} else if paneErrMsg != "" {
			failReason = paneErrMsg
		} else {
			failReason = "dream session ended without completing"
		}
	}

	sp.closeDreamWorkspaces(ctx)
	sp.clearActiveDream()
	sp.refreshTasksIndex()
	snapLabel := "dream: post"
	if !ok {
		snapLabel = "dream: post (failed)"
	}
	sp.snapshotMemoryHistory(ctx, snapLabel)
	audit := sp.auditMemoryBudget()
	statsLine := audit.dreamStatsLine()
	log.Printf("dream memory audit (ok=%v): %s", ok, statsLine)

	doneAt := sp.now()
	summary := ""
	retryScheduled := false
	var (
		retryAttempt int
		retryMax     int
		retryWait    time.Duration
	)
	if ok {
		sp.setLastDream(doneAt)
		sp.clearDreamRecoveryRetries()
		sp.setLastDreamOutcome("ok")
		summary = dreamSummary(journalPath)
		expectedRun := ""
		if !at.IsZero() {
			expectedRun = journalName(at)
		}
		actualRun := strings.TrimSuffix(filepath.Base(journalPath), ".md")
		if expectedRun != "" {
			if err := sp.ingestDreamSkillUpdates(expectedRun); err != nil {
				log.Printf("dream skill updates: %v", err)
			}
		}
		if actualRun != "" && actualRun != expectedRun {
			if err := sp.ingestDreamSkillUpdates(actualRun); err != nil {
				log.Printf("dream skill updates: %v", err)
			}
		}
		appendDreamVolumeStats(journalPath, statsLine)
		sp.recordDreamRun(doneAt, "ok", summary)
	}

	retryableFail := !ok && !isDreamNonRetryableError(paneErrMsg, paneAuthWall)

	sp.mu.Lock()
	sp.dream = nil
	sp.routerLaunchAt = time.Time{}
	if ok {
		sp.resetNightlyDreamRetryLocked()
		sp.routerPrevUnflushed = nil
		sp.setLastHandoverSessionLocked("")
	} else if reason == "nightly" {
		if retryableFail {
			retryScheduled, retryAttempt, retryMax, retryWait = sp.scheduleNightlyDreamRetryLocked(doneAt)
		}
		if !retryScheduled {
			sp.resetNightlyDreamRetryLocked()
		}
	}
	sp.resetRouterTurnStateLocked()
	sp.resetRouterBaselineLocked(true)
	skipEnsureRouter := sp.isHubUpdatingLocked() || sp.hasReadyPendingUpdateLocked()
	// Dreaming is strictly silent: never emit proactive "collie" messages or
	// push Feishu/Lark/webhook notifications that could wake the human. Any
	// proposals and anomalies stay in the dream's files for daytime routines.
	switch {
	case !ok && retryScheduled:
		sp.addSilentEntryLocked("event", mainThread,
			fmt.Sprintf("这次整理记忆未完成，Collie 先醒过来了，约 %s 后自动补跑（%d/%d）", formatDreamRetryWait(retryWait), retryAttempt, retryMax),
			"", "info")
	case !ok:
		sp.addSilentEntryLocked("event", mainThread, "这次整理记忆没有完成，Collie 先醒过来了", "", "error")
	case summary != "":
		sp.addSilentEntryLocked("event", mainThread, "Collie 醒了。整理记忆："+summary, "", "info")
	default:
		sp.addSilentEntryLocked("event", mainThread, "Collie 醒了，记忆整理好了", "", "info")
	}
	sp.mu.Unlock()

	if !ok {
		if retryScheduled {
			log.Printf("dream (%s): incomplete (%s); deferred retry %d/%d in %s", reason, failReason, retryAttempt, retryMax, retryWait)
		} else {
			if reason == "nightly" {
				// Advance nightly watermark on final failure so the 3-hour window does not spin.
				sp.setLastDream(doneAt)
			}
			sp.setLastDreamOutcome("failed")
			sp.recordDreamRun(doneAt, "failed", failReason)
			log.Printf("dream (%s): failed (%s); no further automatic retries today (retryable=%v)", reason, failReason, retryableFail)
		}
	}
	if reason == "nightly" && !retryScheduled {
		sp.maybeRunNightlyDBMaintenance(sp.now())
	}
	if !skipEnsureRouter {
		sp.ensureRouter(ctx)
	}
	sp.notifyPendingUpdateWake()
}

// journalName names one dream's journal: one file per run, so the hub reads
// this run's summary, never an earlier one's from the same day.
func journalName(at time.Time) string { return at.Format("2006-01-02-1504") }

// dreamArgsLocked: dreaming runs as Collie's agent but on the model its
// workers use. Collie itself is tuned for quick routing; tidying memory is
// judgement work that runs once a day with nobody waiting.
func (sp *Super) dreamArgsLocked() []string {
	st := sp.st.Settings
	var args []string
	if st.WorkerModel == "" || kinds[st.RouterKind] == "" || kinds[st.WorkerKind] != kinds[st.RouterKind] {
		args = sp.routerArgsLocked()
	} else {
		extra, _ := sanitizeClaudeFallbackModelArgs(st.RouterArgs, kinds[st.RouterKind] == "claude", st.WorkerModel)
		args = append(extra, modelArgs(st.RouterKind, st.WorkerModel, st.WorkerEffort)...)
		args = withBypass(args, st.RouterKind, st.AskPermissions)
	}
	if kinds[st.RouterKind] == "claude" && sp.dir != "" {
		args = append(args, "--allowedTools", strings.Join(collieAllow(sp.bin, memoryRules(sp.routerDir())...), ","))
	}
	return args
}

func trimDreamPrefix(line, prefix string) (string, bool) {
	if s, ok := strings.CutPrefix(line, prefix); ok {
		return strings.TrimRight(strings.TrimSpace(s), "。."), true
	}
	if len(line) >= len(prefix) && strings.EqualFold(line[:len(prefix)], prefix) {
		return strings.TrimRight(strings.TrimSpace(line[len(prefix):]), "。."), true
	}
	return "", false
}

// Legacy skill lines are ignored when displaying a journal or finding alerts.
func legacyDreamSkillLine(line string) (string, bool) {
	i := strings.IndexAny(line, ":：")
	if i < 0 {
		return "", false
	}
	label := strings.ToLower(strings.TrimSpace(strings.Trim(line[:i], "*")))
	switch label {
	case "可做成 skill", "可改进 skill", "已落地 skill", "skill candidates", "skills to fix", "skills resolved", "resolved skills":
		return strings.TrimSpace(strings.TrimLeft(line[i:], ":：*")), true
	}
	return "", false
}

// dreamSummary is the journal's first line of prose.
func dreamSummary(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "#") {
			continue
		}
		l = strings.TrimSpace(strings.TrimLeft(l, ">-* "))
		if _, legacySkill := legacyDreamSkillLine(l); l == "" || legacySkill || isDreamStatsLine(l) {
			continue
		}
		if r := []rune(l); len(r) > 160 {
			l = string(r[:160]) + "…"
		}
		return l
	}
	return ""
}

func (sp *Super) ingestDreamSkillUpdates(run string) error {
	const maxBytes = 64 << 10
	path := filepath.Join(sp.routerDir(), "dreams", run+".skills.json")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return errors.New("expected a regular skill updates file of at most 64 KiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxBytes {
		return errors.New("skill updates exceed 64 KiB")
	}
	return sp.applyDreamSkillUpdates(raw, "dreams/"+run+".md", sp.now())
}

func (sp *Super) closeDreamWorkspaces(ctx context.Context) {
	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	sp.closeWorkspaces(ctx, dreamLabel)
	sp.s.herdr.ForgetName(dreamName)
}

func (sp *Super) closeWorkspaces(ctx context.Context, label string) {
	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	wss, err := sp.s.herdr.workspacesOnMachine(ctx, "")
	if err != nil {
		return
	}
	for _, ws := range wss {
		if _, m := split(ws.ID); ws.Label == label && m == "" {
			sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": ws.ID}, nil)
		}
	}
}

func renderDreamPrompt(date, bin string, budgetKB int, migrate string, askPermissions bool) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	hygienePerms := "Permissions: bypass. Perform non-interactive safe cleanup and inventory anything needing confirmation."
	if askPermissions {
		hygienePerms = "Permissions: ask-before-tool (unattended). Use read-only inventory for environment hygiene."
	}
	return strings.NewReplacer(
		"{{DATE}}", date,
		"{{BIN}}", bin,
		"{{BUDGET}}", fmt.Sprint(budgetKB),
		"{{MIGRATE}}", migrate,
		"{{HYGIENE_PERMS}}", hygienePerms,
	).Replace(dreamPrompt)
}

const dreamPrompt = `Scheduled offline memory-maintenance session. Stay strictly silent and work within this session. Write findings to disk. Use ROUTER.md for memory layout and deduping instructions.md.

Read ` + "`dream/input.md`" + ` (chat, feedback, note metadata, skill queue, and session index), ` + "`memory/`" + `, recent ` + "`dreams/`" + `, and ` + "`{{BIN}} list`" + ` for live agents and timers. Read ` + "`dream/sessions/`" + ` on demand via the index, prioritizing ` + "`unflushed`" + ` sessions.
{{MIGRATE}}
## Tidy memory
Write self-contained skills, notes, tasks, and rules for fresh sessions. Keep up-front memory below ~{{BUDGET}} KB. Leave ` + "`tasks/index.md`" + ` and ` + "`messages.md`" + ` to the Hub.
1. Move tasks to ` + "`tasks/done/`" + ` with a closing line on clear closure evidence. Keep open tasks with running or hibernated workers awaiting sign-off, read-only triage or proposals, unresolved pending cards, or enabled timers. When in doubt, keep open and suggest closure in the journal. Slim open tasks over 4 KB to at most 3 KB of key state and pointers. Use ` + "`notes/archive/<topic>-history.md`" + ` for logs and ` + "`notes/<topic>.md`" + ` or ` + "`okr.md`" + ` for plans.
2. Keep one short rule per bullet in ` + "`instructions.md`" + `. Preserve explicit rules. Deduplicate against active timers with notes, current skills, and ROUTER.md. Retire stale inferred rules and move detail to notes.
3. Use repeated human preferences and [claps:N]/[downvoted] feedback for short "(inferred)" rules in instructions or notes. Record recurring mechanical errors in the journal under ` + "`## Code Guardrail TODOs`" + ` with the pattern and a code or CLI guardrail.
4. Put reusable facts in topic notes and agent quirks in ` + "`notes/agents.md`" + `. Keep only top-level active notes in ` + "`notes/index.md`" + `. Use note paths, sizes, and modification times as clues. Check their index links and recent context to identify cold notes for ` + "`notes/archive/`" + `. Keep uncertain, new, and active notes, including ` + "`agents.md`" + ` and ` + "`skills.md`" + `. Split notes over 16 KB to at most 12 KB with an end link to archive history. Preserve unique history verbatim and prune orphan archives when permitted.
5. In ` + "`okr.md`" + `, move completed goals after 3 days to ` + "`okr-done.md`" + `. Preserve unconfirmed objectives as written. Log stalled goals after 7 days.
6. Check ` + "`notes/skills.md`" + ` if present and inspect installed skills. Replace covered notes with pointers. Propose reusable skills for repeated how-tos or workarounds and precise fixes for installed skills. Write ` + "`dreams/{{DATE}}.skills.json`" + ` as a JSON object up to 64 KiB, e.g. {"create:release-check":"Check artifacts before publishing","fix:calendar-sync":null}. Use a short string for a proposal and null for an exact queue key verified landed. Reuse the key for the same proposal. Give distinct fixes distinct keys and name the skill in the proposal. Use {} when there are no updates. Keep proposals in JSON for the daytime decision card.

Use ` + "`{{BIN}} topic`" + ` to preview and tidy. Keep one readable topic per task, merge synonyms, and split catch-alls by independent task.

## Environment & resource hygiene
{{HYGIENE_PERMS}}
- Safe silent cleanup requires clear evidence and zero data-loss risk. Verify inactivity with ` + "`{{BIN}} list`" + `. Remove clean temporary worktrees merged into the default branch with all commits pushed. Check ` + "`git status --porcelain`" + ` and keep primary checkouts. Run ` + "`git worktree prune`" + `. Remove scratch ` + "`/tmp/collie-*`" + ` paths older than 7 days after checking active cwd and process references. Remove orphan sockets after checking live holders.
- Inventory dirty/unmerged worktrees, high disk use, files over 1 GB, orphan processes, idle compute, and uncertain cases. Preserve user source code, databases, configs, credentials, and active worker workspaces.
- Record hygiene in ` + "`dreams/{{DATE}}.md`" + `. Start a line with ` + "`Attention:`" + ` only for anomalies needing human decision; daytime checks surface only marked lines.

## Write ` + "`dreams/{{DATE}}.md`" + ` and stop
Start with a short sentence in the human's language. Keep the journal under 30 lines with changes, archived notes, patterns, hygiene, and any Code Guardrail TODOs.`
