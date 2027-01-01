package collie

import (
	"context"
	"log"
	"regexp"
	"strings"
	"time"
)

var (
	activeInterruptRe    = regexp.MustCompile(`(?i)\b(esc|ctrl\+c)\s+to\s+(interrupt|cancel)\b`)
	brailleSpinnerRe     = regexp.MustCompile(`^[\x{2801}-\x{28ff}]`)
	activeGlyphSpinnerRe = regexp.MustCompile(`^[✻✽✢✶✳✺✹✸✷◐◓◑◒◔◕]`)
	completedSummaryRe   = regexp.MustCompile(`(?i)\bfor\s+\d+\s*[hms]\b`)
	activeWorkingVerbRe  = regexp.MustCompile(`(?i)\b(working|thinking|pondering|running|interrupting|connecting|loading|compacting|searching|reading|writing|editing|executing|fetching)\b`)
	agyQueuedFooterRe    = regexp.MustCompile(`(?i)^press up to edit queued messages(?:\s|$)`)
	agyQueuedFollowUpRe  = regexp.MustCompile(`(?i)^▸\s+\S.*\(alt\+m to send immediately\)\s*$`)
	idlePromptLineRe     = regexp.MustCompile(`(?i)^\s*[❯›>](?:\s*$|\s+(?:try\s+|ask\s+|type\s+|message\s+|what\s+|describe\s+|enter\s+|resend\s+|auto mode:))`)
	idleFooterLineRe     = regexp.MustCompile(`(?i)\?\s*for shortcuts\b|\bshift\+tab to cycle\b|⏎\s*send\b|\bbypass permissions on\b|\baccept edits on\b|\bplan mode on\b|\bauto mode on\b|\b\d{1,3}%\s+context\s+left\b|[·•|]\s*\d{1,3}%\s+left\b`)
	codexPromptLineRe    = regexp.MustCompile(`^\s*›(?:\s*$|\s+\S)`)
	codexNumberedItemRe  = regexp.MustCompile(`^\s*›\s*\d+[.)]\s`)
	codexBootOnlyLineRe  = regexp.MustCompile(`(?i)^(?:booting|starting|loading|initializing|connecting|launching)\b`)
	unsentPasteLinesRe   = regexp.MustCompile(`(?i)(?:^|[\s….,(])\+\s*[1-9]\d*\s+more\s+lines?\b`)
	agyBannerLineRe      = regexp.MustCompile(`(?i)\bantigravity\s+cli\b`)
	tuiStartupFooterRe   = regexp.MustCompile(`(?i)^(?:[\x{2801}-\x{28ff}✻✽✢✶✳✺✹✸✷◐◓◑◒◔◕•·*]\s+)?waiting\s+for\s+startup(?:\s*(?:\.{1,3}|…)|\s+[·•|—-]\s*(?:esc|ctrl\+c)\s+(?:to\s+)?cancel\b|\s*$)`)
	composerFooterLineRe = regexp.MustCompile(`(?i)^\s*(?:\?\s*for shortcuts\b|esc\s+to\s+(?:cancel|interrupt)\b|shift\+tab\s+to\s+cycle\b|⏎\s*send\b|auto\s*[·•|]|bypass\s+permissions\s+on\b|accept\s+edits\s+on\b|plan\s+mode\s+on\b|auto\s+mode\s+on\b|\d{1,3}%\s+context\s+left\b|●\s*(?:Agent|Swarm)\()`)
)

func bottomNonEmptyLines(screen string, n int) []string {
	raw := strings.Split(screen, "\n")
	out := make([]string, 0, n)
	for i := len(raw) - 1; i >= 0 && len(out) < n; i-- {
		line := strings.ReplaceAll(raw[i], "\u00a0", " ")
		l := strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "│┃|"))
		if l == "" || strings.Trim(l, "─━═╭╮╰╯┌┐└┘╌┄┈ ") == "" {
			continue
		}
		out = append(out, l)
	}
	return out
}

// hasWorkingSpinnerTitle reports whether a terminal title starts with an
// animated working spinner (e.g. Braille frames left behind in OSC title).
// Static idle glyphs such as Claude's "✳" are intentionally excluded.
func hasWorkingSpinnerTitle(title string) bool {
	for _, r := range strings.TrimSpace(title) {
		if (r >= 0x2801 && r <= 0x28ff) || (r >= 0x25d0 && r <= 0x25d5) {
			return true
		}
		return false
	}
	return false
}

// screenHasQueuedFollowUpWorking reports whether bottom-up lines (from
// bottomNonEmptyLines) show an active queued message cue strictly anchored
// to a real interactive prompt: either "Press up to edit queued messages" in
// the footer below the prompt, or a contiguous "▸ ... (alt+m to send
// immediately)" row directly above the prompt (when no explicit idle footer is
// shown below it). This catches Antigravity's queued-message layout even when
// a long step list pushes the braille spinner out of the bottom scan window.
func screenHasQueuedFollowUpWorking(lines []string) bool {
	promptIdx := -1
	limit := len(lines)
	if limit > 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		if idlePromptLineRe.MatchString(lines[i]) {
			promptIdx = i
			break
		}
	}
	if promptIdx < 0 {
		return false
	}
	hasIdleFooter := false
	for i := 0; i < promptIdx; i++ {
		if agyQueuedFooterRe.MatchString(lines[i]) {
			return true
		}
		if idleFooterLineRe.MatchString(lines[i]) {
			hasIdleFooter = true
		}
	}
	if hasIdleFooter {
		return false
	}
	for i := promptIdx + 1; i < len(lines); i++ {
		if agyQueuedFollowUpRe.MatchString(lines[i]) {
			return true
		}
		if !strings.HasPrefix(lines[i], "▸") {
			break
		}
	}
	return false
}

// screenHasQueuedFollowUp reports whether screen displays an active queued
// message cue strictly anchored to a real interactive prompt (and no
// interactive approval/question dialog). Unlike the broader
// screenLooksActivelyWorking, it never matches finished prose above an idle
// prompt + shortcut footer, making it safe for done/idle veto paths.
func screenHasQueuedFollowUp(screen string) bool {
	lines := bottomNonEmptyLines(screen, 12)
	if len(lines) == 0 || !screenHasQueuedFollowUpWorking(lines) {
		return false
	}
	return !screenAsks(screen)
}

// screenLooksActivelyWorking reports whether the bottom area of a detection
// screen displays a live working/interrupt cue (as opposed to finished output,
// a static completed-turn summary such as "✻ Worked for 12s", or an active
// interactive approval/question dialog whose footer says "Esc to cancel").
func screenLooksActivelyWorking(screen string) bool {
	lines := bottomNonEmptyLines(screen, 12)
	if len(lines) == 0 {
		return false
	}
	// Footerless bridges (ACP / Pi RPC) print assistant Markdown directly above
	// a bare prompt ("❯"). When the bottom non-empty line is already a bare
	// prompt, still honor unmistakable interrupt/spinner lines above it, but do
	// not mistake ordinary Markdown bullets ("*", "•", "·") with "(12s)" or
	// "running..." for live TUI working banners.
	barePromptBottom := lines[0] == "❯" || lines[0] == "›" || lines[0] == ">"
	matched := false
	for i, l := range lines {
		if activeInterruptRe.MatchString(l) || brailleSpinnerRe.MatchString(l) {
			matched = true
			break
		}
		if activeGlyphSpinnerRe.MatchString(l) {
			if completedSummaryRe.MatchString(l) &&
				!strings.Contains(l, "…") &&
				!strings.Contains(l, "...") &&
				!strings.Contains(l, "↓") {
				continue
			}
			matched = true
			break
		}
		if barePromptBottom && i > 0 {
			continue
		}
		if strings.HasPrefix(l, "•") || strings.HasPrefix(l, "·") || strings.HasPrefix(l, "*") {
			if _, meta := splitCounters(l); meta != "" {
				matched = true
				break
			}
			if activeWorkingVerbRe.MatchString(l) && (strings.Contains(l, "…") || strings.Contains(l, "...")) {
				matched = true
				break
			}
		}
	}
	if !matched {
		matched = screenHasQueuedFollowUpWorking(lines)
	}
	if !matched {
		return false
	}
	return !screenAsks(screen)
}

// screenHasStartupFooter reports whether the pane's bottom status bar
// displays a cold-start waiting hint (e.g. "Waiting for startup  · esc cancel").
// Scanning stops at the first composer prompt line so conversation prose or
// quoted examples above an active prompt are never mistaken for a booting bar.
func screenHasStartupFooter(screen string) bool {
	if strings.TrimSpace(screen) == "" {
		return false
	}
	for _, l := range bottomNonEmptyLines(screen, 4) {
		if idlePromptLineRe.MatchString(l) || (codexPromptLineRe.MatchString(l) && !codexNumberedItemRe.MatchString(l)) {
			break
		}
		if tuiStartupFooterRe.MatchString(l) {
			return true
		}
	}
	return false
}

// screenHasIdlePromptIgnoringBg reports whether a pane's screen positively
// displays an idle prompt or shortcut footer with no dialog, no active working
// cue, and no bare shell prompt, intentionally ignoring background-task footers
// (e.g. "1 shell" / "1 monitor") so non-destructive diagnostics can still detect
// an idle prompt while background tasks stay alive.
func screenHasIdlePromptIgnoringBg(screen string) bool {
	if strings.TrimSpace(screen) == "" {
		return false
	}
	if screenAsks(screen) || screenLooksActivelyWorking(screen) || screenLooksLikeBareShell(screen) || screenHasStartupFooter(screen) {
		return false
	}
	for _, l := range bottomNonEmptyLines(screen, 8) {
		if idlePromptLineRe.MatchString(l) || idleFooterLineRe.MatchString(l) {
			return true
		}
	}
	return false
}

// screenLooksIdle reports whether a pane's screen positively shows an idle
// prompt or shortcut footer with no dialog, no active working cue, no
// background-task footer, and no bare shell prompt.
func screenLooksIdle(screen string) bool {
	if hasBackground(screen) {
		return false
	}
	return screenHasIdlePromptIgnoringBg(screen)
}

// screenLooksCodexReady reports whether a detection screen positively displays
// a live, idle Codex interactive composer/footer (no dialog, no auth wall, no
// active working spinner, no bare shell prompt).
func screenLooksCodexReady(screen string) bool {
	if strings.TrimSpace(screen) == "" {
		return false
	}
	if screenAsks(screen) || screenLooksActivelyWorking(screen) || hasBackground(screen) || screenLooksLikeBareShell(screen) || screenHasStartupFooter(screen) {
		return false
	}
	if _, authWall := detectCLIAuthWall(screen); authWall {
		return false
	}
	for _, l := range bottomNonEmptyLines(screen, 8) {
		if idleFooterLineRe.MatchString(l) || idlePromptLineRe.MatchString(l) {
			return true
		}
		if codexPromptLineRe.MatchString(l) && !codexNumberedItemRe.MatchString(l) {
			return true
		}
	}
	return false
}

// screenLooksCodexBooting reports whether a Codex detection screen still shows
// startup/booting output (or a bare shell) without any interactive TUI composer.
func screenLooksCodexBooting(screen string) bool {
	if strings.TrimSpace(screen) == "" || screenLooksCodexReady(screen) {
		return false
	}
	if screenLooksLikeBareShell(screen) {
		return true
	}
	lines := bottomNonEmptyLines(screen, 6)
	if len(lines) == 0 {
		return false
	}
	for _, l := range lines {
		if codexBootOnlyLineRe.MatchString(l) {
			return true
		}
	}
	return false
}

// activeComposerLines extracts the bottom active input box (from the bottom-most
// prompt line downward) so scrollback above an empty composer is never confused
// with an unsent draft or stuck paste.
func activeComposerLines(screen string) ([]string, bool) {
	tailLinesList := bottomNonEmptyLines(screen, 10)
	if len(tailLinesList) == 0 {
		return nil, false
	}
	for i, l := range tailLinesList {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "›") || strings.HasPrefix(t, "❯") || strings.HasPrefix(t, ">") {
			return tailLinesList[:i+1], true
		}
	}
	return tailLinesList, false
}

func isComposerFooterLine(line string) bool {
	return composerFooterLineRe.MatchString(line) ||
		idleFooterLineRe.MatchString(line) ||
		claudeBgShellFooterRe.MatchString(line) ||
		agyBgSubagentPromptlessRe.MatchString(line) ||
		agyActiveAgentTrayRe.MatchString(line)
}

func isPasteContinuationLine(line string) bool {
	low := strings.ToLower(strings.TrimSpace(line))
	return strings.Contains(low, "[pasted content") ||
		strings.Contains(low, "[pasted text") ||
		unsentPasteLinesRe.MatchString(line)
}

// activeComposerBoxLines extracts ONLY the active bottom input box lines
// (prompt line plus wrapped input lines directly above optional footer/tray
// lines). It returns ok=false when no real composer prompt is present or when
// a ">" line is merely a Markdown blockquote sitting above non-footer prose or
// tool/diff output.
func activeComposerBoxLines(screen string) ([]string, bool) {
	tail := bottomNonEmptyLines(screen, 10)
	if len(tail) == 0 {
		return nil, false
	}
	footerEnd := 0
	for footerEnd < len(tail) && isComposerFooterLine(tail[footerEnd]) {
		footerEnd++
	}
	for i := footerEnd; i < len(tail); i++ {
		t := strings.TrimSpace(tail[i])
		isUnambiguous := strings.HasPrefix(t, "›") || strings.HasPrefix(t, "❯")
		isAngle := strings.HasPrefix(t, ">")
		if !isUnambiguous && !isAngle {
			continue
		}
		if isUnambiguous {
			// Cap wrapped composer height above the footer to avoid sweeping in
			// old scrollback prompts when a tool output block follows below.
			if i-footerEnd > 3 {
				return nil, false
			}
			return tail[footerEnd : i+1], true
		}
		// ">" is also used by Markdown blockquotes and diffs. Accept it as a
		// composer prompt only when it sits directly above the footer/bottom
		// (i == footerEnd) or when a real TUI footer is present below it and
		// every intervening line (<= 2) is an explicit paste continuation.
		if i == footerEnd {
			return tail[footerEnd : i+1], true
		}
		if footerEnd == 0 || i-footerEnd > 2 {
			return nil, false
		}
		allPaste := true
		for j := footerEnd; j < i; j++ {
			if !isPasteContinuationLine(tail[j]) {
				allPaste = false
				break
			}
		}
		if allPaste {
			return tail[footerEnd : i+1], true
		}
		return nil, false
	}
	return nil, false
}

// screenHasUnsentPasteBanner reports whether the active composer input box
// holds an unsubmitted multi-line paste banner (such as "[pasted content ...]"
// or Antigravity CLI's "> + 283 more lines ... + 71 more lines"). It never
// matches raw tool output, diffs, or Markdown blockquotes outside the composer.
func screenHasUnsentPasteBanner(screen string) bool {
	composerLines, ok := activeComposerBoxLines(screen)
	if !ok || len(composerLines) == 0 {
		return false
	}
	for _, l := range composerLines {
		if isPasteContinuationLine(l) {
			return true
		}
	}
	return false
}

// screenLooksAgyReady reports whether a detection screen positively displays a
// live, idle Antigravity CLI interactive composer/footer (no dialog, no auth
// wall, no active working spinner, no bare shell prompt, no unsent stuck paste).
func screenLooksAgyReady(screen string) bool {
	if strings.TrimSpace(screen) == "" {
		return false
	}
	if screenAsks(screen) || screenLooksActivelyWorking(screen) || hasBackground(screen) ||
		screenLooksLikeBareShell(screen) || screenHasUnsentPasteBanner(screen) || screenHasStartupFooter(screen) {
		return false
	}
	if _, authWall := detectCLIAuthWall(screen); authWall {
		return false
	}
	for _, l := range bottomNonEmptyLines(screen, 8) {
		if idlePromptLineRe.MatchString(l) {
			return true
		}
		if idleFooterLineRe.MatchString(l) && !codexBootOnlyLineRe.MatchString(l) {
			return true
		}
	}
	return false
}

// screenLooksTUIBooting reports whether a detection screen displays startup or
// splash/loading lines (e.g. "Loading...", "Initializing...", or an Antigravity
// CLI banner without a live composer/footer) before the TUI is ready for input.
func screenLooksTUIBooting(screen string) bool {
	if strings.TrimSpace(screen) == "" {
		return false
	}
	if screenAsks(screen) {
		return false
	}
	if _, authWall := detectCLIAuthWall(screen); authWall {
		return false
	}
	if screenHasStartupFooter(screen) {
		return true
	}
	if screenHasIdlePromptIgnoringBg(screen) || screenLooksCodexReady(screen) || screenLooksAgyReady(screen) {
		return false
	}
	if ok, _ := screenHasAgentUI(screen); ok {
		return false
	}
	if screenHasStrictBareShellPrompt(screen) {
		return true
	}
	for _, l := range bottomNonEmptyLines(screen, 8) {
		if codexBootOnlyLineRe.MatchString(l) || agyBannerLineRe.MatchString(l) {
			return true
		}
	}
	return false
}

func (sp *Super) lastCollieReplyAtLocked() time.Time {
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i].Role == "collie" {
			return sp.st.Entries[i].At
		}
	}
	return time.Time{}
}

func (sp *Super) routerStalePane() (string, bool) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.routerWorkingPane, sp.routerStaleWorking
}

// detectRouterStaleWorking distinguishes a genuinely busy router turn from a
// false "working" status (e.g. a leftover spinner glyph in the terminal title
// after an earlier session switch or finished turn).
func (sp *Super) detectRouterStaleWorking(ctx context.Context, live map[string]liveAgent, now time.Time) bool {
	a, alive := live[routerName]
	if !alive || a.Status != "working" || a.Pane == "" {
		sp.mu.Lock()
		sp.routerWorkingSince = time.Time{}
		sp.routerWorkingPane = ""
		sp.routerIdleScreen = screenMark{}
		sp.routerIdleCheckedAt = time.Time{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	sp.mu.Lock()
	if sp.handoverBusyLocked() || sp.dream != nil {
		sp.routerIdleScreen = screenMark{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	if sp.routerWorkingSince.IsZero() || sp.routerWorkingPane != a.Pane {
		sp.routerWorkingSince = now
		sp.routerWorkingPane = a.Pane
		sp.routerIdleScreen = screenMark{}
		sp.routerIdleCheckedAt = time.Time{}
		sp.routerStaleWorking = false
	}
	if !sp.routerLaunchAt.IsZero() && now.Sub(sp.routerLaunchAt) < routerStaleLaunchGrace {
		sp.routerIdleScreen = screenMark{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	lastReplyAt := sp.lastCollieReplyAtLocked()
	recentTurn := !sp.routerAskedAt.IsZero() && now.Sub(sp.routerAskedAt) < routerStaleQuietAfter
	recentReply := !lastReplyAt.IsZero() && now.Sub(lastReplyAt) < routerStaleQuietAfter
	if recentTurn || recentReply || now.Sub(sp.routerWorkingSince) < routerStaleObserveWindow {
		sp.routerIdleScreen = screenMark{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	if !sp.routerIdleCheckedAt.IsZero() && now.Sub(sp.routerIdleCheckedAt) < routerStaleReadInterval {
		stale := sp.routerStaleWorking
		sp.mu.Unlock()
		return stale
	}
	sp.routerIdleCheckedAt = now
	longQuiet := (sp.routerAskedAt.IsZero() || now.Sub(sp.routerAskedAt) >= routerStaleLongQuiet) &&
		(lastReplyAt.IsZero() || now.Sub(lastReplyAt) >= routerStaleLongQuiet) &&
		(sp.routerLaunchAt.IsZero() || now.Sub(sp.routerLaunchAt) >= routerStaleLongQuiet)
	workingSince := sp.routerWorkingSince
	sp.mu.Unlock()

	if sp.s == nil || sp.s.herdr == nil {
		return false
	}
	res, err := sp.s.herdr.Read(ctx, a.Pane, "detection", "text", 0)
	if err != nil {
		sp.mu.Lock()
		stale := sp.routerStaleWorking
		sp.mu.Unlock()
		return stale
	}
	if screenAsks(res.Text) || screenLooksActivelyWorking(res.Text) || hasBackground(res.Text) {
		sp.mu.Lock()
		sp.routerIdleScreen = screenMark{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	idlePrompt := screenLooksIdle(res.Text)
	spinnerTitleFallback := !idlePrompt && longQuiet && hasWorkingSpinnerTitle(a.TerminalTitle)
	if !idlePrompt && !spinnerTitleFallback {
		sp.mu.Lock()
		sp.routerIdleScreen = screenMark{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	h := progressHash(res.Text)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.routerWorkingPane != a.Pane {
		return false
	}
	if sp.routerIdleScreen.hash != h {
		sp.routerIdleScreen = screenMark{hash: h, since: now}
		sp.routerStaleWorking = false
		return false
	}
	needSettle := routerStaleScreenSettle
	if !idlePrompt {
		needSettle = routerStaleLongSettle
	}
	if now.Sub(sp.routerIdleScreen.since) >= needSettle {
		if !sp.routerStaleWorking {
			log.Printf("router: stale working detected on %s (title=%q, idle_prompt=%v, static=%s, working_since=%s)",
				a.Pane, a.TerminalTitle, idlePrompt, now.Sub(sp.routerIdleScreen.since).Round(time.Second), now.Sub(workingSince).Round(time.Second))
		}
		sp.routerStaleWorking = true
	}
	return sp.routerStaleWorking
}
