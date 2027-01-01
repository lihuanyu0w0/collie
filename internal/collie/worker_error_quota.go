package collie

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
)

// quotaExhaustedDialog represents a live interactive CLI menu presented after
// hitting a deterministic quota, usage-window, or AI-credits limit (such as
// Antigravity's "Quota limit reached" -> Add AI credits / Switch model / Not
// now / Wait until quota resets ..., or equivalent Claude/Codex/Gemini quota
// limit popups).
type quotaExhaustedDialog struct {
	Reason        string
	Context       string
	ResetHint     quotaResetHint
	DismissChoice *Choice
}

var (
	// quotaDialogMetaProseRe rejects human design/task/test prompts that merely
	// discuss quota dialogs (e.g. "Design choice for Quota limit reached menu").
	quotaDialogMetaProseRe = regexp.MustCompile(`(?i)(?:^\s*(?:how\s+should|what\s+should|which\s+|should\s+we|do\s+you\s+want|would\s+you\s+like\s+to\s+(?:implement|design|fix|test|handle))\b|\b(?:design\s+choice|implement|refactor|unit\s+test|regression|bug\s+fix|pull\s+request|issue\s+#)\b|(?:如何处理|怎么处理|方案选择|实现思路|测试用例))`)
	// quotaDialogPermVetoRe strictly excludes tool-permission, folder-trust, and
	// hooks-review confirmations so ask-before-tool dialogs are never touched.
	quotaDialogPermVetoRe = regexp.MustCompile(`(?i)(?:\brun\s+this\s+command\b|\brequesting\s+permission\s+for\b|\bdo\s+you\s+want\s+to\s+(?:proceed|run)\b|\ballow\s+(?:this\s+command|access\s+to|calling\s+this\s+tool)\b|\bpermission\s+to\s+(?:run|read|write|edit)\b|\btrust\s+(?:this\s+folder|the\s+contents|hooks)\b|\bhooks\s+need\s+review\b|\bcontinue\s+without\s+trusting\b|\breview\s+hooks\b)`)
	// quotaDialogPermChoiceRe vetoes menus whose choices are tool/trust approvals.
	quotaDialogPermChoiceRe = regexp.MustCompile(`(?i)(?:^yes,\s*(?:run|allow|proceed|trust|and\s+always\s+allow|and\s+don't\s+ask)|\balways\s+allow\b|\ballow\s+once\b|\btrust\s+and\s+continue\b|\bcontinue\s+without\s+trusting\b|\breview\s+hooks\b)`)
	// quotaDialogStrongChoiceRe matches unmistakable quota-recovery actions:
	// buying credits / upgrading plan, switching or falling back to another
	// model/tier, or waiting for quota reset. Generic "Switch to <env>" or
	// "Fall back to <cache>" choices are intentionally excluded.
	quotaDialogStrongChoiceRe = regexp.MustCompile(`(?i)(?:\badd\s+(?:ai\s+)?credits?\b|\b(?:buy|purchase)\s+(?:ai\s+)?credits?\b|\b(?:add\s+)?extra\s+usage\b|\bupgrade\s+(?:(?:your\s+)?(?:plan|account|subscription|tier)|to\s+(?:pro|max|ultra|plus|team|enterprise|paid|a\s+paid|higher)\b)|\bmanage\s+billing\b|\badd\s+billing\b|\bswitch\s+models?\b|\bchange\s+models?\b|\b(?:try|use|select|choose)\s+another\s+model\b|\b(?:switch|fall\s*back)\s+to\s+(?:another\s+model|a\s+(?:different|smaller|lighter|cheaper|faster|fallback)\s+model|(?:the\s+)?fallback\s+model|model\b|(?:claude|gemini|gpt|chatgpt|o[134]|sonnet|opus|haiku|flash|pro|mini|nano|codex|deepseek|qwen|kimi|glm|minimax|doubao|composer|free\s+tier|lower\s+tier)\b)|\bwait\s+until\s+(?:quota|limit|usage)\s+resets?\b|\bwait\s+for\s+(?:quota|limit|usage)(?:\s+to\s+reset)?\b|\bstop\s+and\s+wait\s+for\s+(?:limit|quota)\b|\bwait\s+until\b[^\n]{0,32}\bresets?\b|购买额度|充值额度|添加额度|升级套餐|切换模型|换个?模型|等待(?:额度|配额|用量)?重置)`)
	// quotaDialogDismissChoiceRe matches safe non-destructive menu dismissal options.
	quotaDialogDismissChoiceRe = regexp.MustCompile(`(?i)^(?:\s*)(?:not\s+now|dismiss|cancel|close|skip|stop|try\s+again\s+later|maybe\s+later|no\s+thanks|exit|暂不(?:处理|切换)?|稍后(?:再说|重试)?|取消|关闭|忽略)(?:\b|$|[\s(（·—\-])`)
	// quotaDialogPreferDismissRe prefers explicit "Not now"/"Dismiss"/"Cancel"
	// over generic "Stop"/"Skip" when selecting a dismiss choice.
	quotaDialogPreferDismissRe = regexp.MustCompile(`(?i)^(?:\s*)(?:not\s+now|dismiss|cancel|close|maybe\s+later|no\s+thanks|暂不(?:处理|切换)?|稍后(?:再说|重试)?|取消|关闭)(?:\b|$|[\s(（·—\-])`)
)

// quotaDialogQuestionVetoed performs a whole-question veto before line-by-line
// quota header matching. Any interrogative line, meta/design prose, or
// multi-select tab chrome (☐/☒) anywhere in the prompt rejects the entire
// dialog so multi-line business questions mentioning "daily limit" are never
// misclassified as CLI quota popups.
func quotaDialogQuestionVetoed(lines []string) bool {
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if approvalTabLineRe.MatchString(t) || strings.ContainsAny(t, "☐☒") {
			return true
		}
		clean := trimWorkerErrorLine(t)
		if clean == "" {
			continue
		}
		if strings.HasSuffix(clean, "?") || strings.HasSuffix(clean, "？") {
			return true
		}
		if quotaDialogMetaProseRe.MatchString(clean) {
			return true
		}
	}
	return false
}

func quotaDialogContextSnippet(lines []string, ignoreSpans []string) string {
	var parts []string
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" || isToolOutputLine(t) || looksLikeToolJSONLine(t) ||
			isCodeOrDiffLine(t) || isDetectorSourceOrGrepLine(t) ||
			lineEchoesIgnoreSpan(t, ignoreSpans) {
			continue
		}
		if clean := trimWorkerErrorLine(t); clean != "" {
			parts = append(parts, clean)
		}
	}
	return clip(strings.Join(parts, "\n"), 500)
}

func quotaDialogHeaderLine(lines []string, ignoreSpans []string) string {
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
		if strings.HasSuffix(clean, "?") || strings.HasSuffix(clean, "？") {
			continue
		}
		if quotaDialogMetaProseRe.MatchString(clean) || transientRateBurstRe.MatchString(clean) {
			continue
		}
		if isQuotaExhaustedError(clean) {
			return clip(clean, 200)
		}
	}
	return ""
}

// detectQuotaExhaustedDialog identifies a live interactive quota/credits limit
// popup (such as Antigravity's "Quota limit reached" -> Add AI credits / Switch
// model / Not now / Wait until quota resets ...). It requires BOTH a declarative
// quota-exhausted dialog header AND quota-recovery menu choices, while strictly
// rejecting tool/command permission prompts, folder-trust/hooks dialogs, and
// interrogative human questions.
func detectQuotaExhaustedDialog(screen string, opts cliAuthDetectOptions) (quotaExhaustedDialog, bool) {
	if strings.TrimSpace(screen) == "" {
		return quotaExhaustedDialog{}, false
	}
	if _, isBypassPerm := isBypassCommandApprovalDialog(screen); isBypassPerm {
		return quotaExhaustedDialog{}, false
	}
	a := parseApproval(screen)
	if a.idleBelow || a.after > maxBelowMenu || len(a.Choices) < 2 {
		return quotaExhaustedDialog{}, false
	}
	if !screenAsks(screen) && a.cursors != 1 {
		return quotaExhaustedDialog{}, false
	}
	if quotaDialogPermVetoRe.MatchString(a.Question) {
		return quotaExhaustedDialog{}, false
	}

	var strongCount, dismissCount int
	var preferDismiss, fallbackDismiss *Choice
	choiceTexts := make([]string, 0, len(a.Choices)*2)
	for i := range a.Choices {
		c := a.Choices[i]
		lbl := strings.TrimSpace(c.Label)
		desc := strings.TrimSpace(c.Desc)
		full := strings.TrimSpace(lbl + " " + desc)
		if lbl != "" {
			choiceTexts = append(choiceTexts, lbl)
		}
		if desc != "" {
			choiceTexts = append(choiceTexts, desc)
		}
		if quotaDialogPermChoiceRe.MatchString(lbl) {
			return quotaExhaustedDialog{}, false
		}
		if quotaDialogStrongChoiceRe.MatchString(full) {
			strongCount++
			continue
		}
		if quotaDialogDismissChoiceRe.MatchString(lbl) {
			dismissCount++
			cp := c
			if quotaDialogPreferDismissRe.MatchString(lbl) {
				if preferDismiss == nil {
					preferDismiss = &cp
				}
			} else if fallbackDismiss == nil {
				fallbackDismiss = &cp
			}
		}
	}
	if strongCount < 1 || (strongCount < 2 && dismissCount < 1) {
		return quotaExhaustedDialog{}, false
	}

	sLines := strings.Split(strings.ReplaceAll(a.Screen, "\r\n", "\n"), "\n")
	var screenHeader []string
	for _, l := range sLines {
		if numberedRe.MatchString(l) || cursorRe.MatchString(l) {
			break
		}
		if approvalTabLineRe.MatchString(strings.TrimSpace(l)) || strings.ContainsAny(l, "☐☒") {
			return quotaExhaustedDialog{}, false
		}
		screenHeader = append(screenHeader, l)
	}

	var headerLines []string
	if strings.TrimSpace(a.Question) != "" {
		headerLines = strings.Split(strings.ReplaceAll(a.Question, "\r\n", "\n"), "\n")
	} else {
		// Fallback when a titled frame wasn't extracted into a.Question: inspect
		// non-choice lines in a.Screen above the options.
		headerLines = screenHeader
	}
	if quotaDialogQuestionVetoed(headerLines) {
		return quotaExhaustedDialog{}, false
	}
	reason := quotaDialogHeaderLine(headerLines, opts.IgnoreSpans)
	if reason == "" {
		return quotaExhaustedDialog{}, false
	}
	if transientRateBurstRe.MatchString(a.Question) {
		return quotaExhaustedDialog{}, false
	}

	ctxSnippet := quotaDialogContextSnippet(headerLines, opts.IgnoreSpans)
	resetSource := firstNonEmpty(ctxSnippet, a.Question, reason) + "\n" + strings.Join(choiceTexts, "\n")
	reset := extractQuotaResetHint(resetSource)
	dismiss := preferDismiss
	if dismiss == nil {
		dismiss = fallbackDismiss
	}
	return quotaExhaustedDialog{
		Reason:        reason,
		Context:       firstNonEmpty(ctxSnippet, reason),
		ResetHint:     reset,
		DismissChoice: dismiss,
	}, true
}

func formatQuotaDialogLastError(dlg quotaExhaustedDialog) string {
	msg := strings.TrimSpace(dlg.Reason)
	if msg == "" {
		msg = "Quota limit reached"
	}
	if dlg.ResetHint.Text != "" && !strings.Contains(strings.ToLower(msg), strings.ToLower(dlg.ResetHint.Text)) {
		if dlg.ResetHint.IsClock {
			msg = fmt.Sprintf("%s (resets %s)", msg, dlg.ResetHint.Text)
		} else {
			msg = fmt.Sprintf("%s (resets in %s)", msg, dlg.ResetHint.Text)
		}
	}
	return clip(msg, 200)
}

func formatWorkerQuotaDialogTrigger(workerName, kind string, dlg quotaExhaustedDialog) string {
	spec := cliAuthSpecFor(kind)
	resetNote := ""
	if dlg.ResetHint.Text != "" {
		if dlg.ResetHint.IsClock {
			resetNote = " (resets " + dlg.ResetHint.Text + ")"
		} else {
			resetNote = " (resets in " + dlg.ResetHint.Text + ")"
		}
	}
	return fmt.Sprintf(
		"worker %s stopped on an error: quota limit reached (kind=%s, %s%s; non-retryable; quota dialog dismissed):\n%s\nSwitch model/engine or inform human.",
		workerName, spec.WebKind, spec.DisplayName, resetNote, clip(dlg.Reason, 400),
	)
}

// dismissQuotaExhaustedDialog exits a live CLI quota-limit popup via its
// "Not now" / "Dismiss" choice (falling back to Esc) and invalidates herdr's
// 3s screen-status cache so the pane stops reporting "blocked" immediately.
func (sp *Super) dismissQuotaExhaustedDialog(ctx context.Context, paneID string, dlg quotaExhaustedDialog) bool {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || strings.TrimSpace(paneID) == "" {
		return false
	}
	now := sp.now()
	sp.mu.Lock()
	if sp.lastAnswer == nil {
		sp.lastAnswer = map[string]time.Time{}
	}
	if prev := sp.lastAnswer[paneID]; !prev.IsZero() && now.Sub(prev) < 3*time.Second {
		sp.mu.Unlock()
		return false
	}
	sp.lastAnswer[paneID] = now
	sp.mu.Unlock()

	var err error
	if dlg.DismissChoice != nil {
		err = sp.choose(ctx, paneID, *dlg.DismissChoice)
	} else {
		err = sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": paneID, "keys": []string{"esc"}}, nil)
	}
	if err != nil {
		log.Printf("quota dialog dismiss failed on %s: %v", paneID, err)
		return false
	}
	sp.s.herdr.invalidateScreenProbe(paneID)
	return true
}

// handleWorkerQuotaDialog fast-classifies a live quota-exhausted interactive
// menu on a worker pane: it immediately dismisses the popup, marks the worker
// as quota-exhausted error (skipping the 28s bypass dialog grace and avoiding
// false orange approval prompts), and immediately notifies the Router to switch
// model/engine. Returns true when screen matched a quota-exhausted popup.
func (sp *Super) handleWorkerQuotaDialog(ctx context.Context, obs workerObservation, paneID, screen, phase string) bool {
	if sp == nil || obs.name == "" || strings.TrimSpace(screen) == "" {
		return false
	}
	sp.mu.Lock()
	w := sp.observedWorkerLocked(obs)
	if w == nil {
		sp.mu.Unlock()
		return false
	}
	snapshot := Worker{Name: w.Name, Task: w.Task, Kind: w.Kind, PaneID: w.PaneID}
	sp.mu.Unlock()

	dlg, ok := detectQuotaExhaustedDialog(screen, sp.workerAuthDetectOptions(&snapshot))
	if !ok {
		return false
	}
	targetPane := firstNonEmpty(paneID, snapshot.PaneID, obs.paneID)
	sp.dismissQuotaExhaustedDialog(ctx, targetPane, dlg)

	errMsg := formatQuotaDialogLastError(dlg)
	sp.mu.Lock()
	w = sp.observedWorkerLocked(obs)
	if w == nil {
		sp.mu.Unlock()
		return true
	}
	kind := w.Kind
	alreadyQuotaErr := w.Status == workerStatusError && isQuotaExhaustedError(w.LastError)
	if !alreadyQuotaErr {
		if !sp.transitionWorkerAPIErrorLocked(w, errMsg, false, 0) {
			sp.mu.Unlock()
			return true
		}
		sp.ingestLocked("worker", w.Thread, w.Name, formatWorkerQuotaDialogTrigger(w.Name, kind, dlg), "", "", w.Name,
			workerQuotaTriggerMeta(w, kind, errMsg, dlg.ResetHint, orStr(phase, "turn")))
		sp.changedLocked()
	}
	sp.mu.Unlock()

	if !alreadyQuotaErr {
		if sp.s != nil {
			sp.s.onWorkerSettledQuota(kind)
		}
		log.Printf("worker %s: fast-classified quota-exhausted dialog (kind=%s, phase=%s, reset=%q): %s",
			obs.name, kind, orStr(phase, "turn"), dlg.ResetHint.Text, dlg.Reason)
	}
	return true
}

// detectWorkerStartupQuotaScreen scans a worker startup/init screen snapshot
// for deterministic (non-retryable) quota exhaustion — an interactive quota
// limit popup, an explicit CLI retry loop (workerHardQuotaLine), or a fatal
// init-time quota error line before any assistant reply exists — while ignoring
// task echoes, tool output, code, diffs, and transient per-minute rate bursts.
func detectWorkerStartupQuotaScreen(screen string, opts cliAuthDetectOptions) (string, quotaResetHint, bool) {
	if dlg, ok := detectQuotaExhaustedDialog(screen, opts); ok {
		return dlg.Reason, dlg.ResetHint, true
	}
	tail := workerActiveScreenLines(screen, opts)
	if msg, ok := workerHardQuotaLine(tail); ok && !lineEchoesIgnoreSpan(msg, opts.IgnoreSpans) {
		return msg, extractQuotaResetHint(msg), true
	}
	filtered := make([]screenLineInfo, 0, len(tail))
	for _, info := range tail {
		t := info.trimmed
		if info.isTool || isToolOutputLine(t) || looksLikeToolJSONLine(t) ||
			isCodeOrDiffLine(t) || isDetectorSourceOrGrepLine(t) ||
			lineEchoesIgnoreSpan(t, opts.IgnoreSpans) {
			continue
		}
		filtered = append(filtered, info)
	}
	for i, info := range filtered {
		line := trimWorkerErrorLine(info.trimmed)
		if line == "" || !hardQuotaLineMatches(line) {
			continue
		}
		lo, hi := max(0, i-2), min(len(filtered)-1, i+2)
		parts := make([]string, 0, hi-lo+1)
		for _, w := range filtered[lo : hi+1] {
			parts = append(parts, w.trimmed)
		}
		window := strings.Join(parts, "\n")
		if transientRateBurstRe.MatchString(window) || !workerStartupQuotaContextRe.MatchString(stripTimeBudgetPhrases(window)) {
			continue
		}
		clipped := clip(line, 200)
		return clipped, extractQuotaResetHint(window), true
	}
	return "", quotaResetHint{}, false
}

// workerTaskEchoLine reports whether a screen line is just the worker's own task
// brief echoed back by the CLI (for example a prompt that literally mentions
// "usage limit" or "retry"), so a brief about quota detection never aborts its
// own worker.
// detectWorkerHardQuotaScreen scans the bottom active tail of a terminal screen
// snapshot for a deterministic hard-quota exhaustion error (e.g. HTTP 429 plus
// "已达到 模型套餐 用量上限", "insufficient_quota", or "Individual quota
// reached") while the CLI is stuck in its own retry loop, which can never
// succeed. It returns the matched error line; transient per-minute RPM bursts
// are left to the normal backoff path.
//
// To avoid killing a live worker whose screen merely contains code, diffs,
// detector source, test logs, or the worker's own brief, it:
//   - only inspects the tail after the last normal assistant reply (a past
//     turn's quota banner never leaks into a recovered turn);
//   - uses the shared screen boundary to drop tool output and task echoes,
//     and ignores code, diffs, and detector source;
//   - requires an explicit CLI retry banner in the same bottom window as the
//     hard-quota line.
func detectWorkerHardQuotaScreen(screen, task string) (string, bool) {
	return workerHardQuotaLine(workerActiveScreenLines(screen, cliAuthDetectOptions{IgnoreSpans: []string{task}}))
}

func workerHardQuotaLine(tail []screenLineInfo) (string, bool) {
	filtered := make([]screenLineInfo, 0, len(tail))
	for _, info := range tail {
		t := info.trimmed
		if info.isTool || isToolOutputLine(t) || looksLikeToolJSONLine(t) ||
			isCodeOrDiffLine(t) || isDetectorSourceOrGrepLine(t) {
			continue
		}
		filtered = append(filtered, info)
	}
	if len(filtered) == 0 {
		return "", false
	}

	for i, info := range filtered {
		line := trimWorkerErrorLine(info.trimmed)
		if line == "" || !hardQuotaLineMatches(line) {
			continue
		}
		lo, hi := i-2, i+2
		if lo < 0 {
			lo = 0
		}
		if hi >= len(filtered) {
			hi = len(filtered) - 1
		}
		parts := make([]string, 0, hi-lo+1)
		for _, w := range filtered[lo : hi+1] {
			parts = append(parts, w.trimmed)
		}
		window := strings.Join(parts, "\n")
		// The CLI retry banner must sit in the same bottom window as the quota
		// line: a retry banner elsewhere on screen does not prove this quota
		// failure is what the CLI keeps retrying.
		if !workerCLIRetryLoopRe.MatchString(window) {
			continue
		}
		if transientRateBurstRe.MatchString(window) || !workerHardQuotaContextRe.MatchString(stripTimeBudgetPhrases(window)) {
			continue
		}
		return clip(line, 200), true
	}
	return "", false
}

// formatWorkerHardQuotaTrigger builds the router-facing terminal error for a
// worker aborted on hard quota exhaustion. It carries the provider's own error
// line (with any reset hint) and tells the router to move the job to another
// engine instead of retrying this one.
func formatWorkerHardQuotaTrigger(workerName, kind, msg string) string {
	spec := cliAuthSpecFor(kind)
	resetNote := ""
	if reset := extractQuotaResetHint(msg); reset.Text != "" {
		resetNote = " (resets " + reset.Text + ")"
	}
	return fmt.Sprintf(
		"worker %s stopped on an error: hard quota-exhausted 429 (kind=%s, %s%s; non-retryable):\n%s\nSwitch engine or inform human.",
		workerName, spec.WebKind, spec.DisplayName, resetNote, clip(msg, 400),
	)
}

// failWorkerHardQuota cleanly terminates a worker pane stuck retrying a hard
// quota-exhausted 429, so Collie never spends minutes in a futile CLI retry
// loop that keeps the worker looking "working". It marks the worker as a
// terminal, non-retryable error, interrupts and closes the pane, and hands the
// Router a plain-language trigger to switch engines immediately.
func (sp *Super) failWorkerHardQuota(obs workerObservation, msg string) {
	sp.failWorkerHardQuotaWithPhase(obs, msg, "working")
}

// handleWorkerScreenStartupQuota checks a starting worker's screen for
// deterministic quota exhaustion and terminates it once confirmed persistent.
func (sp *Super) handleWorkerScreenStartupQuota(obs workerObservation, paneID, screen string, now time.Time) (matched, confirmed bool) {
	if sp == nil || obs.name == "" {
		return false, false
	}
	sp.mu.Lock()
	w := sp.observedWorkerLocked(obs)
	if w == nil {
		sp.mu.Unlock()
		return false, false
	}
	snapshot := Worker{Name: w.Name, Task: w.Task}
	sp.mu.Unlock()
	msg, _, ok := detectWorkerStartupQuotaScreen(screen, sp.workerAuthDetectOptions(&snapshot))
	if !ok {
		sp.mu.Lock()
		if sp.observedWorkerLocked(obs) != nil {
			if prev, exists := sp.authWallPending[obs.name]; exists && prev.rule == workerHardQuotaRule {
				delete(sp.authWallPending, obs.name)
			}
		}
		sp.mu.Unlock()
		return false, false
	}
	if sp.confirmWorkerAuthWall(obs, firstNonEmpty(paneID, obs.paneID), cliAuthWall{Rule: workerHardQuotaRule, Reason: msg}, now) {
		sp.failWorkerHardQuotaWithPhase(obs, msg, "init")
		return true, true
	}
	return true, false
}

func (sp *Super) failWorkerHardQuotaWithPhase(obs workerObservation, msg, phase string) {
	sp.mu.Lock()
	w := sp.observedWorkerLocked(obs)
	if w == nil {
		sp.mu.Unlock()
		return
	}
	wsID, paneID, kind, name := w.WorkspaceID, w.PaneID, w.Kind, w.Name
	errMsg := fmt.Sprintf("额度已耗尽：%s", clip(msg, 200))
	if phase == "init" {
		errMsg = fmt.Sprintf("额度已耗尽（初始化期）：%s", clip(msg, 200))
	}
	now := sp.now()
	if !sp.endWorkerLocked(w, workerTransitionHardQuota, paneID, wsID, w.WorkspaceHistory, errMsg, now) {
		sp.mu.Unlock()
		return
	}
	delete(sp.workerLastPrompts, name)
	reset := extractQuotaResetHint(msg)
	sp.ingestLocked("worker", w.Thread, name, formatWorkerHardQuotaTrigger(name, kind, msg), "", "", name,
		workerQuotaTriggerMeta(w, kind, errMsg, reset, phase))
	sp.changedLocked()
	sp.mu.Unlock()

	if sp.s != nil {
		sp.s.onWorkerSettledQuota(kind)
	}
	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !sp.workerRefCurrent(obs.workerRef) {
		return
	}
	if paneID != "" {
		// Interrupt the CLI's own retry loop before tearing the pane down.
		_ = sp.s.herdr.Call(closeCtx, "pane.send_keys", map[string]any{"pane_id": paneID, "keys": []string{"esc"}}, nil)
	}
	if !sp.workerRefCurrent(obs.workerRef) {
		return
	}
	if wsID == "" && paneID != "" {
		var p Pane
		if err := sp.s.herdr.Call(closeCtx, "pane.get", map[string]any{"pane_id": paneID}, &struct {
			Pane *Pane `json:"pane"`
		}{&p}); err == nil {
			wsID = p.WorkspaceID
		}
	}
	if !sp.workerRefCurrent(obs.workerRef) {
		return
	}
	if wsID != "" {
		_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil)
	}
	sp.forgetWorkerPaneName(obs.workerRef)
	log.Printf("worker %s: stopped on hard quota-exhausted 429 (kind=%s)", name, kind)
}
