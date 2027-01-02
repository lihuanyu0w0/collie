package collie

import (
	"context"
	"crypto/sha1"
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	routerLocalWorkRecheckPeriod = 30 * time.Second
)

type routerTranscriptStamp struct {
	path    string
	primary fileStamp
	full    fileStamp
	db      fileStamp
	wal     fileStamp
}

func (a routerTranscriptStamp) valid() bool {
	return a.primary.exists() || a.full.exists() || a.db.exists() || a.wal.exists()
}

func (a routerTranscriptStamp) equal(b routerTranscriptStamp) bool {
	return a.path == b.path &&
		a.primary.equal(b.primary) &&
		a.full.equal(b.full) &&
		a.db.equal(b.db) &&
		a.wal.equal(b.wal)
}

func (sp *Super) resetRouterWatchdogLocked() {
	delete(sp.lastScreen, routerName)
	sp.routerScreenSamples = 0
	sp.routerTxStamp = routerTranscriptStamp{}
	sp.routerTxBound = false
	sp.routerLocalWork = false
	sp.routerLocalWorkAt = time.Time{}
}

// routerBoundTranscriptStamp inspects the local router's explicitly bound
// transcript source (by session ID, pane claim, or ACP pane metadata — never
// guessing an unrelated session). For agy it also tracks conversations/<id>.db
// and .db-wal so WAL commits advance the progress clock cleanly.
func (sp *Super) routerBoundTranscriptStamp(a liveAgent, turnSession string) (routerTranscriptStamp, bool) {
	if sp == nil || sp.s == nil || a.Pane == "" || !isHubLocalPane(a.Pane) {
		return routerTranscriptStamp{}, false
	}
	localPane, _ := split(a.Pane)
	kind := normalizeRouterLiveKind(a.Kind)
	canon := sp.s.resolveTranscriptKind(kind)
	sess := firstNonEmpty(strings.TrimSpace(a.Session), strings.TrimSpace(turnSession))
	var path string
	if sess != "" {
		path, _ = sp.s.findTranscriptByExplicitID(canon, sess)
		if path == "" && canon != "" && canon != "claude" && canon != "codex" && canon != "agy" {
			path, _ = sp.s.findTranscript(canon, "id", sess, localPane, sp.routerDir())
		}
	}
	if path == "" && localPane != "" {
		path = claimedTranscriptForPane(localPane)
		if path == "" && canon != "" && canon != "claude" && canon != "codex" && canon != "agy" {
			path, _ = sp.s.findTranscript(canon, "id", "", localPane, sp.routerDir())
		}
	}
	if path != "" {
		st := routerTranscriptStamp{
			path:    path,
			primary: statFileStamp(path),
			full:    fileStamp{size: -1},
			db:      fileStamp{size: -1},
			wal:     fileStamp{size: -1},
		}
		switch {
		case strings.HasSuffix(path, "transcript.jsonl"):
			st.full = statFileStamp(strings.TrimSuffix(path, "transcript.jsonl") + "transcript_full.jsonl")
		case strings.HasSuffix(path, "transcript_full.jsonl"):
			st.full = statFileStamp(strings.TrimSuffix(path, "transcript_full.jsonl") + "transcript.jsonl")
		}
		if canon == "agy" {
			if db := agyConversationDBPath(path); db != "" {
				st.db = statFileStamp(db)
				st.wal = statFileStamp(db + "-wal")
			}
		}
		return st, st.valid()
	}
	if canon == "agy" && sess != "" && !strings.ContainsAny(sess, "/*?[") {
		db := filepath.Join(sp.s.agyCLIHome(), "conversations", sess+".db")
		st := routerTranscriptStamp{
			path:    db,
			primary: fileStamp{size: -1},
			full:    fileStamp{size: -1},
			db:      statFileStamp(db),
			wal:     statFileStamp(db + "-wal"),
		}
		if st.valid() {
			return st, true
		}
	}
	return routerTranscriptStamp{}, false
}

// watchRouter catches Collie itself hanging mid-turn (a stream that never
// ends, a tool that never returns). When a bound transcript source exists,
// real disk writes to that transcript (incl. agy .db/.db-wal) advance the
// progress clock so terminal reconnect logs, spinners, or follow-up echoes
// cannot whitewash silence; without a bound transcript it falls back to screen
// hash. Once silent >= 2m it lazily probes paneHasLocalWork to distinguish
// local child commands from upstream silence.
func (sp *Super) watchRouter(ctx context.Context, live map[string]liveAgent, stall time.Duration, routerStale bool, now time.Time) {
	a, ok := live[routerName]
	sp.mu.Lock()
	if attempt := sp.routerNudgeInFlight; attempt != nil {
		if ok && a.Pane == attempt.Pane && (a.Session == "" || attempt.Session == "" || a.Session == attempt.Session) {
			// Escape can briefly report the pane as idle before the resume prompt.
			sp.mu.Unlock()
			return
		}
		sp.routerNudgeInFlight = nil
		sp.resetRouterWatchdogLocked()
	}
	if !ok || a.Pane == "" || a.Status != "working" || routerStale {
		sp.resetRouterWatchdogLocked()
		if !ok || (a.Status != "working" && a.Status != "blocked") {
			delete(sp.authWallPending, routerName)
		}
		if ok && (routerStale || ((a.Status == "done" || a.Status == "idle") && sp.routerAskedAt.IsZero())) {
			sp.routerNudged = false
		}
		sp.mu.Unlock()
		return
	}
	turnSession := sp.routerTurnSession
	if turnSession == "" && sp.routerCanonical != nil && sp.routerCanonical.PaneID == a.Pane {
		turnSession = sp.routerCanonical.Session
	}
	sp.mu.Unlock()
	res, err := sp.s.herdr.Read(ctx, a.Pane, "detection", "text", 0)
	if err != nil {
		return
	}
	// Catch an OAuth browser-wait screen ("Signing in... Your browser should
	// open automatically") without stalling for StallMinutes or pressing Esc
	// into an infinite Select-login-method loop, after a short re-scan confirms
	// the sign-in screen is persistent rather than transient command output.
	opts := sp.routerScreenOptions(ctx, a.Pane, res.Text)
	if wall, ok := detectCLIAuthWallEx(res.Text, opts); ok {
		if sp.confirmAuthWall(routerName, a.Pane, wall, now) {
			sp.handleRouterAuthWall(ctx, a.Pane, a.Kind, wall)
		}
		return
	}
	if handled, _ := sp.handleRouterRefusalFallbackDialog(ctx, a.Pane, res.Text, opts, now); handled {
		sp.clearAuthWallPending(routerName)
		return
	}
	if !screenLooksActivelyWorking(res.Text) && !screenAsks(res.Text) && !sp.handingOver() && !sp.dreaming() {
		if _, hasWall, qmsg := inspectRouterScreenWithOptions(res.Text, opts); !hasWall && qmsg != "" {
			if exhausted, reset := classifyRouterQuotaError(qmsg); exhausted {
				sp.mu.Lock()
				curKind, curModel := sp.activeRouterTargetLocked()
				alreadyQuotaIdle := sp.routerErr != nil && sp.routerErr.Code == "quota" && sp.routerAskedAt.IsZero()
				sp.mu.Unlock()
				if alreadyQuotaIdle {
					return
				}
				if sp.confirmRouterQuotaErrorMatchesActivePool(curKind, curModel, qmsg) {
					if sp.confirmAuthWall(routerName, a.Pane, cliAuthWall{Rule: workerHardQuotaRule, Reason: qmsg}, now) {
						sp.verifyInstructionsGuard(true)
						sp.handleRouterQuotaExhausted(ctx, a.Pane, qmsg, reset)
					}
					return
				}
			}
		}
	}
	sp.clearAuthWallPending(routerName)
	h := progressHash(res.Text)
	txStamp, hasTx := sp.routerBoundTranscriptStamp(a, turnSession)
	sp.mu.Lock()
	if sp.lastScreen == nil {
		sp.lastScreen = map[string]screenMark{}
	}
	m := sp.lastScreen[routerName]
	sp.routerScreenSamples++
	if m.since.IsZero() {
		sp.lastScreen[routerName] = screenMark{hash: h, since: now}
		sp.routerTxBound = hasTx
		sp.routerTxStamp = txStamp
		sp.routerLocalWork = false
		sp.routerLocalWorkAt = time.Time{}
		sp.mu.Unlock()
		return
	}
	progressed := false
	if hasTx {
		if !sp.routerTxBound || !txStamp.equal(sp.routerTxStamp) {
			progressed = true
		}
		sp.routerTxBound = true
		sp.routerTxStamp = txStamp
	} else {
		if sp.routerTxBound {
			sp.routerTxBound = false
			sp.routerTxStamp = routerTranscriptStamp{}
		}
		if m.hash != h {
			progressed = true
		}
	}
	if progressed {
		sp.lastScreen[routerName] = screenMark{hash: h, since: now}
		sp.routerLocalWork = false
		sp.routerLocalWorkAt = time.Time{}
		sp.mu.Unlock()
		return
	}
	if hasTx && m.hash != h {
		m.hash = h
		sp.lastScreen[routerName] = m
	}
	if stall > 0 && now.Sub(m.since) >= routerUpstreamSlowCap &&
		(sp.routerLocalWorkAt.IsZero() || (sp.routerLocalWork && now.Sub(sp.routerLocalWorkAt) >= routerLocalWorkRecheckPeriod)) {
		probeSince := m.since
		sp.mu.Unlock()
		hasLocal := sp.workerHasLocalProcessWork(ctx, a.Pane, a.Kind)
		sp.mu.Lock()
		cur, exists := sp.lastScreen[routerName]
		if !exists || !cur.since.Equal(probeSince) {
			sp.mu.Unlock()
			return
		}
		sp.routerLocalWork = hasLocal
		sp.routerLocalWorkAt = now
		m = cur
	}
	if stall <= 0 || m.flag || sp.routerNudgeInFlight != nil || sp.isHubUpdatingLocked() || now.Sub(m.since) < stall {
		sp.mu.Unlock()
		return
	}
	m.flag = true
	sp.lastScreen[routerName] = m
	mins := int(now.Sub(m.since).Minutes())
	if sp.routerNudged {
		e := sp.addEntryLocked("event", mainThread, fmt.Sprintf("Collie 又卡住了（%d 分钟没有动静，自动打断过一次没好）；可以在终端里看看它，或在 自动化 → 设置 里给 Collie 换一个 agent", mins), routerName, "error")
		sp.pinEntryChannelLocked(e, sp.resolveTriggersIMChannelLocked(sp.routerTurnTriggers))
		sp.mu.Unlock()
		return
	}
	sp.routerNudgeInFlight = &a
	sp.hubDeliveries++
	sp.mu.Unlock()
	go sp.nudgeStalledRouter(&a, mins)
}

func (sp *Super) nudgeStalledRouter(attempt *liveAgent, mins int) {
	_ = sp.runRouterNudge(context.Background(), attempt, mins, false, true)
}

func (sp *Super) runRouterNudge(parent context.Context, attempt *liveAgent, mins int, manual, sendEsc bool) error {
	defer sp.finishHubDelivery()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	nudgePrompt := ""
	var err error
	if sendEsc {
		err = sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": attempt.Pane, "keys": []string{"esc"}}, nil)
		if err == nil {
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				err = ctx.Err()
			}
		}
	}
	if err == nil {
		sp.mu.Lock()
		current := sp.routerNudgeInFlight == attempt
		sp.mu.Unlock()
		if !current {
			return nil
		}
		if manual {
			nudgePrompt = fmt.Sprintf("%s: interrupted by human after %dm without progress. Resume your pending events.", routerRetryMark, mins)
		} else {
			nudgePrompt = fmt.Sprintf("%s: screen unchanged for %dm; interrupted. Resume your pending events.", routerRetryMark, mins)
		}
		err = sp.s.herdr.Prompt(ctx, attempt.Pane, nudgePrompt)
		if err != nil && isAgentBlockedWorkingErr(err) {
			if rr, rerr := sp.s.herdr.Read(ctx, attempt.Pane, "detection", "text", 0); rerr == nil && screenLooksIdle(rr.Text) {
				log.Printf("router nudge: herdr reported working on idle screen %s; falling back to direct dispatch", attempt.Pane)
				err = sp.s.herdr.PromptPaneDirect(ctx, attempt.Pane, nudgePrompt)
			}
		}
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.routerNudgeInFlight != attempt {
		return err
	}
	sp.routerNudgeInFlight = nil
	if err != nil {
		log.Printf("router nudge: %v", err)
		if !manual {
			e := sp.addEntryLocked("event", mainThread, fmt.Sprintf("Collie 卡住了 %d 分钟没有动静，自动续跑未成功；可以在终端里看看它，或在 自动化 → 设置 里给 Collie 换一个 agent", mins), routerName, "error")
			sp.pinEntryChannelLocked(e, sp.resolveTriggersIMChannelLocked(sp.routerTurnTriggers))
		}
		sp.changedLocked()
		return err
	}
	sp.recordRouterPromptLocked(nudgePrompt)
	now := sp.now()
	sp.routerNudged = true
	if sp.lastScreen == nil {
		sp.lastScreen = map[string]screenMark{}
	}
	m := sp.lastScreen[routerName]
	m.flag = false
	m.since = now
	sp.lastScreen[routerName] = m
	sp.routerScreenSamples = 1
	sp.routerLocalWork = false
	sp.routerLocalWorkAt = time.Time{}
	// Refresh routerAskedAt to grant a 4s settle grace window while herdr
	// transitions from the brief post-Escape idle back to working.
	sp.routerAskedAt = now
	if len(sp.routerTurnTriggers) > 0 {
		sp.saveActiveTurnCheckpointLocked()
	}
	if manual {
		sp.addSilentEntryLocked("event", mainThread, "已按你的要求打断并让它继续处理待办事件", "", "info")
	} else {
		sp.addSilentEntryLocked("event", mainThread, fmt.Sprintf("Collie 卡住了 %d 分钟没有动静，已自动打断让它继续", mins), "", "info")
	}
	sp.changedLocked()
	return nil
}

// routerNudgeGraceActiveLocked reports whether the router just received a
// watchdog resume prompt and is still inside the 4s settle grace window before
// herdr flips from idle back to working. Caller holds sp.mu.
func (sp *Super) routerNudgeGraceActiveLocked() bool {
	return sp.routerNudged && !sp.routerAskedAt.IsZero() && time.Since(sp.routerAskedAt) < 4*time.Second
}

// progressHash fingerprints a pane's screen for the watchdog, leaving out what
// moves on its own while an agent waits: the spinner line ("✻ Thinking… (3m
// 21s · esc to interrupt)", "Working (12s • esc to interrupt)") and numbers.
func progressHash(screen string) string {
	h, _ := progressHashWithHint(screen)
	return h
}

func progressHashWithHint(screen string) (string, bool) {
	var b strings.Builder
	hasInterruptHint := false
	for _, l := range strings.Split(screen, "\n") {
		low := strings.ToLower(l)
		if strings.Contains(low, "esc to interrupt") || strings.Contains(low, "esc to cancel") {
			hasInterruptHint = true
			continue
		}
		b.WriteString(strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) {
				return -1
			}
			return r
		}, l))
		b.WriteByte('\n')
	}
	return fmt.Sprintf("%x", sha1.Sum([]byte(b.String()))), hasInterruptHint
}

// ---------------------------------------------------------------- refusal fallback dialog

type refusalFallbackDialog struct {
	Reason        string
	SwitchChoice  *Choice
	DismissChoice *Choice
}

var (
	// refusalFallbackHeaderRe matches Claude Code 2.1.x's interactive
	// refusal_fallback_prompt banner shown when upstream safeguards flag a
	// message and offer switching to a fallback model.
	refusalFallbackHeaderRe = regexp.MustCompile(`(?i)(?:this\s+model['’]s\s+safeguards\s+flagged\s+this\s+(?:message|request|response)|safeguards\s+flagged\s+this\s+(?:message|request|response))`)

	// refusalFallbackSwitchChoiceRe matches a menu option that retries/switches
	// to an alternative or fallback model.
	refusalFallbackSwitchChoiceRe = regexp.MustCompile(`(?i)(?:\b(?:switch|fall\s*back)\s+to\b|\bretry\s+(?:with|using|on)\b|\bcontinue\s+with\b|\buse\s+(?:claude|sonnet|haiku|opus|fallback|another|a\s+different)\b|^yes\b[^\n]{0,40}\b(?:switch|retry|fallback|sonnet|haiku|opus|model)\b|切换(?:到|至)?.*模型|使用备用模型|换.*模型重试)`)

	// refusalFallbackNoSwitchRe vetoes negative/cancel choices from ever being
	// picked as SwitchChoice.
	refusalFallbackNoSwitchRe = regexp.MustCompile(`(?i)(?:^no\b|\bcancel\b|\bdismiss\b|\bkeep\s+current\b|\bstay\s+on\b|\bdon['’]t\s+switch\b|\bnot\s+now\b|\bpersist\b|\bsettings\.json\b|取消|保持当前|暂不)`)

	// refusalFallbackDismissChoiceRe matches safe dismissal options on a
	// refusal fallback popup.
	refusalFallbackDismissChoiceRe = regexp.MustCompile(`(?i)^(?:\s*)(?:no\b|cancel|dismiss|keep\s+current|stay\s+on|don['’]t\s+switch|not\s+now|close|stop|取消|关闭|保持当前|暂不)`)
)

func refusalFallbackHeaderLines(a Approval) []string {
	if strings.TrimSpace(a.Question) != "" {
		return strings.Split(strings.ReplaceAll(a.Question, "\r\n", "\n"), "\n")
	}
	sLines := strings.Split(strings.ReplaceAll(a.Screen, "\r\n", "\n"), "\n")
	var out []string
	for _, l := range sLines {
		if numberedRe.MatchString(l) || cursorRe.MatchString(l) {
			break
		}
		out = append(out, l)
	}
	return out
}

func matchRefusalFallbackHeader(lines []string, ignoreSpans []string) string {
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" || isToolOutputLine(t) || looksLikeToolJSONLine(t) ||
			isCodeOrDiffLine(t) || isDetectorSourceOrGrepLine(t) ||
			lineEchoesIgnoreSpan(t, ignoreSpans) {
			continue
		}
		clean := trimWorkerErrorLine(t)
		if clean == "" {
			continue
		}
		if quotaDialogMetaProseRe.MatchString(clean) {
			continue
		}
		if refusalFallbackHeaderRe.MatchString(clean) {
			return clip(clean, 200)
		}
	}
	return ""
}

// isRefusalFallbackApproval reports whether a parsed approval menu is Claude
// Code's refusal_fallback_prompt so screenAsks() also recognizes cursor-only
// layouts without a key-hint footer.
func isRefusalFallbackApproval(a Approval) bool {
	if a.idleBelow || a.after > maxBelowMenu || len(a.Choices) < 2 {
		return false
	}
	if quotaDialogPermVetoRe.MatchString(a.Question) {
		return false
	}
	return matchRefusalFallbackHeader(refusalFallbackHeaderLines(a), nil) != ""
}

// detectRefusalFallbackDialog detects Claude Code 2.1.x's interactive
// refusal_fallback_prompt ("This model's safeguards flagged this message.")
// while strictly rejecting tool-permission/trust dialogs and meta/design prose.
func detectRefusalFallbackDialog(screen string, opts cliAuthDetectOptions) (refusalFallbackDialog, bool) {
	if strings.TrimSpace(screen) == "" {
		return refusalFallbackDialog{}, false
	}
	if _, isBypassPerm := isBypassCommandApprovalDialog(screen); isBypassPerm {
		return refusalFallbackDialog{}, false
	}
	a := parseApproval(screen)
	if a.idleBelow || a.after > maxBelowMenu || len(a.Choices) < 1 {
		return refusalFallbackDialog{}, false
	}
	if !screenAsks(screen) && a.cursors != 1 {
		return refusalFallbackDialog{}, false
	}
	if quotaDialogPermVetoRe.MatchString(a.Question) {
		return refusalFallbackDialog{}, false
	}

	headerLines := refusalFallbackHeaderLines(a)
	for _, raw := range headerLines {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if approvalTabLineRe.MatchString(t) || strings.ContainsAny(t, "☐☒") {
			return refusalFallbackDialog{}, false
		}
		if quotaDialogMetaProseRe.MatchString(trimWorkerErrorLine(t)) {
			return refusalFallbackDialog{}, false
		}
	}
	reason := matchRefusalFallbackHeader(headerLines, opts.IgnoreSpans)
	if reason == "" {
		return refusalFallbackDialog{}, false
	}

	var sw, dismiss *Choice
	for i := range a.Choices {
		c := a.Choices[i]
		lbl := strings.TrimSpace(c.Label)
		full := strings.TrimSpace(lbl + " " + strings.TrimSpace(c.Desc))
		if quotaDialogPermChoiceRe.MatchString(lbl) {
			return refusalFallbackDialog{}, false
		}
		if sw == nil && !refusalFallbackNoSwitchRe.MatchString(lbl) && refusalFallbackSwitchChoiceRe.MatchString(full) {
			cp := c
			sw = &cp
			continue
		}
		if dismiss == nil && (refusalFallbackDismissChoiceRe.MatchString(lbl) || quotaDialogDismissChoiceRe.MatchString(lbl)) {
			cp := c
			dismiss = &cp
		}
	}
	return refusalFallbackDialog{
		Reason:        reason,
		SwitchChoice:  sw,
		DismissChoice: dismiss,
	}, true
}

const routerRefusalDialogLoopWindow = 2 * time.Minute

// handleRouterRefusalFallbackDialog detects and handles Claude Code 2.1.x's
// refusal_fallback_prompt on the live router pane so the router never hangs
// indefinitely waiting on the interactive prompt:
//   - In bypass mode (AskPermissions == false): auto-selects the safe fallback
//     model switch choice once; if no switch choice exists or the popup recurs
//     within routerRefusalDialogLoopWindow, dismisses it and escalates to
//     handleRouterRefusalFromDialog (clean cold-switch or recovery card).
//   - In ask-before-tool mode (AskPermissions == true): leaves keys untouched
//     and surfaces a deduplicated actionable prompt/switch card in chat:main.
func (sp *Super) handleRouterRefusalFallbackDialog(ctx context.Context, pane, screen string, opts cliAuthDetectOptions, now time.Time) (handled bool, escalated bool) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || strings.TrimSpace(pane) == "" {
		return false, false
	}
	dlg, ok := detectRefusalFallbackDialog(screen, opts)
	if !ok {
		return false, false
	}
	if now.IsZero() {
		now = sp.now()
		if now.IsZero() {
			now = time.Now()
		}
	}

	sp.mu.Lock()
	ask := sp.st != nil && sp.st.Settings.AskPermissions
	if ask {
		alreadyNotified := sp.routerRefusalNotifiedPane == pane
		if !alreadyNotified {
			sp.routerRefusalNotifiedPane = pane
		}
		curKind, curModel := sp.activeRouterTargetLocked()
		curKey := routerTargetKey(curKind, curModel)
		prevFB := sp.routerFallbackLocked().clone()
		blocked := slices.Clone(sp.routerBlockedTriggersLocked())
		for _, id := range sp.routerTurnTriggers {
			if id != "" && !slices.Contains(blocked, id) {
				blocked = append(blocked, id)
			}
		}
		asked := sp.routerAskedAt
		deliverAfter := cloneDeliverAfter(sp.routerTurnDeliverAfter)
		sp.mu.Unlock()
		if !alreadyNotified {
			exhaustedSet := map[string]bool{curKey: true}
			if prevFB != nil {
				for _, k := range prevFB.ExhaustedKeys {
					exhaustedSet[k] = true
				}
			}
			sp.postRefusalRecoveryCard(ctx, pane, curKind, curModel, curKey, prevFB != nil && prevFB.Active, false, dlg.Reason, prevFB, exhaustedSet, blocked, asked, deliverAfter, false, now)
		}
		return true, false
	}

	if sp.lastAnswer == nil {
		sp.lastAnswer = map[string]time.Time{}
	}
	if prev := sp.lastAnswer[pane]; !prev.IsZero() && now.Sub(prev) < 3*time.Second {
		sp.mu.Unlock()
		return true, false
	}
	sp.lastAnswer[pane] = now
	repeated := sp.routerRefusalDialogPane == pane &&
		!sp.routerRefusalDialogAt.IsZero() &&
		now.Sub(sp.routerRefusalDialogAt) < routerRefusalDialogLoopWindow &&
		sp.routerRefusalDialogCount >= 1
	sp.mu.Unlock()

	if dlg.SwitchChoice != nil && !repeated {
		if err := sp.choose(ctx, pane, *dlg.SwitchChoice); err != nil {
			log.Printf("router refusal_fallback_prompt choose failed on %s: %v", pane, err)
			return true, false
		}
		sp.s.herdr.invalidateScreenProbe(pane)
		sp.mu.Lock()
		sp.routerRefusalDialogPane = pane
		sp.routerRefusalDialogAt = now
		sp.routerRefusalDialogCount++
		if sp.lastScreen == nil {
			sp.lastScreen = map[string]screenMark{}
		}
		m := sp.lastScreen[routerName]
		m.since = now
		m.flag = false
		sp.lastScreen[routerName] = m
		sp.mu.Unlock()
		log.Printf("router: auto-answered refusal_fallback_prompt on %s (%s)", pane, clip(dlg.SwitchChoice.Label, 80))
		return true, false
	}

	// No safe switch option or repeated safeguard prompt on the same pane:
	// dismiss the popup and escalate to clean cold-switch / recovery card.
	var dismissErr error
	if dlg.DismissChoice != nil {
		dismissErr = sp.choose(ctx, pane, *dlg.DismissChoice)
	} else {
		dismissErr = sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": pane, "keys": []string{"esc"}}, nil)
	}
	if dismissErr != nil {
		log.Printf("router refusal_fallback_prompt dismiss failed on %s: %v", pane, dismissErr)
	}
	sp.s.herdr.invalidateScreenProbe(pane)
	sp.handleRouterRefusalFromDialog(ctx, pane, dlg.Reason)
	return true, true
}
