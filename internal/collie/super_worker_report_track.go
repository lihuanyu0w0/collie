package collie

import (
	"strings"
	"time"
)

// transcriptHasPostReportWork inspects a worker's parsed transcript messages to
// determine whether substantive work happened after the latest `collie report`
// call at reportAt. In every agent loop, a closing `collie report` is followed
// at most by optional thinking, optional plan checklist closure, and the final
// assistant reply — never by another substantive tool call, ask, or user turn.
func transcriptHasPostReportWork(msgs []*Message, reportAt, turnAt time.Time) bool {
	return transcriptHasPostReportWorkWithTurnState(msgs, reportAt, turnAt, false)
}

// hasCompletedToolBeforeReport reports whether a subsequent non-report,
// non-exempt tool between turnMsgs[idx] and the closing report already reached
// a terminal state, proving turnMsgs[idx] is a stale earlier step (e.g. an ACP
// provider omitting a tool completion update) rather than a live tool running
// concurrently with `collie report`.
func hasCompletedToolBeforeReport(turnMsgs []*Message, idx, directReportIdx int, reportMs int64) bool {
	endIdx := directReportIdx
	if endIdx < 0 {
		// Indirect report (wrapper script): stop before the command tool
		// closest to reportMs so that indirect report itself is not treated as
		// a completed tool between idx and reportMs.
		bestIdx := -1
		bestDist := int64(-1)
		for j := idx + 1; j < len(turnMsgs); j++ {
			m := turnMsgs[j]
			if m == nil || m.Kind != "tool" || m.StartedAt <= 0 || !isCommandTool(m) || isCollieReportTool(m) {
				continue
			}
			if m.StartedAt <= reportMs+postReportToolSkewMs {
				d := toolDistanceToReportMs(m, reportMs)
				if bestIdx < 0 || d <= bestDist {
					bestIdx = j
					bestDist = d
				}
			}
		}
		endIdx = bestIdx
	}
	if endIdx <= idx+1 {
		return false
	}
	for j := idx + 1; j < endIdx; j++ {
		later := turnMsgs[j]
		if later == nil || later.Kind != "tool" || isPostReportExemptTool(later) || isCollieReportTool(later) {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(later.Status))
		if st == "done" || st == "error" || st == "failed" || st == "interrupted" || st == "canceled" || st == "cancelled" || later.DurationMs > 0 {
			return true
		}
	}
	return false
}

func transcriptHasPostReportWorkWithTurnState(msgs []*Message, reportAt, turnAt time.Time, turnEnded bool) bool {
	if len(msgs) == 0 || reportAt.IsZero() {
		return false
	}
	reportMs := reportAt.UnixMilli()

	// Narrow to the active turn containing reportAt so an old `collie report`
	// from an earlier turn cannot be matched when StartedAt is absent, without
	// letting a timestamp-less post-report user turn mask earlier report entries.
	turnStart := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m != nil && m.Kind == "user" {
			if m.StartedAt > 0 && m.StartedAt <= reportMs+postReportToolSkewMs {
				turnStart = i + 1
				break
			}
			if m.StartedAt == 0 && !hasTimestampedReportAnchorBefore(msgs[:i], reportMs) {
				turnStart = i + 1
				break
			}
		}
	}
	if turnStart >= len(msgs) {
		return false
	}
	turnMsgs := msgs[turnStart:]

	// When the transcript carries timestamps (StartedAt > 0), treat the server's
	// authoritative reportMs as the single source of truth instead of scanning
	// backwards across the whole turn for `collie report` command text (which
	// can misfire on stale `--help` / truncated `--…` probes from earlier in the
	// turn when the actual closing report ran via a wrapper script or heredoc).
	hasTimestamps := false
	hasToolTimestamps := false
	for _, m := range turnMsgs {
		if m != nil && m.StartedAt > 0 {
			switch m.Kind {
			case "user", "ask":
				hasTimestamps = true
			case "tool":
				hasTimestamps = true
				hasToolTimestamps = true
			}
		}
	}

	if hasTimestamps && hasToolTimestamps {
		// Locate the latest direct `collie report` tool call near reportMs
		// (tolerating positive clock skew up to postReportToolSkewMs). If that
		// direct call finished strictly before reportMs and a later non-report
		// command tool is closer to reportMs (e.g. a rapid phase-1 direct report
		// followed by an indirect closing script at reportMs), do not anchor on
		// the earlier phase-1 call.
		directReportIdx := -1
		for i := len(turnMsgs) - 1; i >= 0; i-- {
			if isDirectReportNearMs(turnMsgs[i], reportMs) {
				directReportIdx = i
				break
			}
		}
		if directReportIdx >= 0 {
			rm := turnMsgs[directReportIdx]
			if !rm.settledAtTurnEnd && rm.DurationMs > 0 && rm.StartedAt+rm.DurationMs < reportMs {
				rDist := toolDistanceToReportMs(rm, reportMs)
				for _, later := range turnMsgs[directReportIdx+1:] {
					if later == nil || later.Kind != "tool" || later.StartedAt <= 0 || !isCommandTool(later) || isCollieReportTool(later) {
						continue
					}
					if later.StartedAt <= reportMs+postReportToolSkewMs && toolDistanceToReportMs(later, reportMs) < rDist {
						directReportIdx = -1
						break
					}
				}
			}
		}

		passedReport := false
		for i, m := range turnMsgs {
			if m == nil {
				continue
			}
			if directReportIdx >= 0 && i == directReportIdx {
				passedReport = true
				if !m.settledAtTurnEnd && m.DurationMs > 0 && m.StartedAt+m.DurationMs > reportMs+postReportLongToolMs {
					return true
				}
				continue
			}
			if m.StartedAt <= 0 {
				if !passedReport {
					continue
				}
				switch m.Kind {
				case "user", "ask":
					return true
				case "tool":
					if !isPostReportExemptTool(m) && !isCollieReportTool(m) {
						return true
					}
				}
				continue
			}
			if m.StartedAt >= reportMs || (!m.settledAtTurnEnd && m.DurationMs > 0 && m.StartedAt+m.DurationMs >= reportMs) {
				passedReport = true
			}
			afterDirectReport := directReportIdx >= 0 && i > directReportIdx && m.StartedAt >= turnMsgs[directReportIdx].StartedAt
			switch m.Kind {
			case "user", "ask":
				if m.StartedAt > reportMs+postReportToolSkewMs || afterDirectReport {
					return true
				}
			case "tool":
				if isPostReportExemptTool(m) {
					continue
				}
				// Any non-plan tool strictly started after reportAt + skew.
				if m.StartedAt > reportMs+postReportToolSkewMs {
					return true
				}
				// Any non-plan tool started at/before reportAt (+ skew) that kept
				// running past reportAt + postReportLongToolMs (e.g. a compound
				// `collie report "phase 1" && ./build.sh` or sibling parallel tool),
				// excluding synthetic DurationMs backfilled at ACP turn_end.
				if !m.settledAtTurnEnd && m.DurationMs > 0 && m.StartedAt+m.DurationMs > reportMs+postReportLongToolMs {
					return true
				}
				// A still-running (DurationMs==0) tool only counts as post-report
				// work while the turn has not cleanly ended AND the tool is at/after
				// reportMs, after directReportIdx, or within the concurrent report
				// window without an intervening completed step (preventing stale
				// pre-report ACP tool shadows from false-triggering).
				if !turnEnded && m.Status == "running" && m.DurationMs == 0 && !isCollieReportTool(m) {
					if passedReport || (directReportIdx >= 0 && i > directReportIdx) ||
						(m.StartedAt >= reportMs-postReportLongToolMs && !hasCompletedToolBeforeReport(turnMsgs, i, directReportIdx, reportMs)) {
						return true
					}
				}
				// After a confirmed direct `collie report` near reportMs, only a tool
				// strictly started after reportTool (+ parallel batch skew, and after
				// reportTool finished when duration is known) counts as post-report
				// work; same-batch parallel cleanup/status calls do not kill oneshot.
				if directReportIdx >= 0 && i > directReportIdx && !isCollieReportTool(m) && isToolStrictlyAfterDirectReport(m, turnMsgs[directReportIdx]) {
					return true
				}
			}
		}
		return false
	}

	if hasTimestamps {
		for _, m := range turnMsgs {
			if m == nil || m.StartedAt <= 0 {
				continue
			}
			if (m.Kind == "user" || m.Kind == "ask") && m.StartedAt > reportMs+postReportToolSkewMs {
				return true
			}
		}
	}

	// Degraded fallback when tools lack timestamps (StartedAt == 0):
	// locate the latest non-help, non-truncated `collie report` tool call in
	// this turn and check if substantive work follows it.
	reportIdx := -1
	for i := len(turnMsgs) - 1; i >= 0; i-- {
		if isCollieReportTool(turnMsgs[i]) {
			reportIdx = i
			break
		}
	}
	if reportIdx < 0 {
		return false
	}
	for _, m := range turnMsgs[reportIdx+1:] {
		if m == nil {
			continue
		}
		switch m.Kind {
		case "user", "ask":
			return true
		case "tool":
			if !isPostReportExemptTool(m) && !isCollieReportTool(m) {
				return true
			}
		}
	}
	return false
}

func screenLineIsPlanTool(line string) bool {
	return screenPlanToolRe.MatchString(strings.TrimSpace(line))
}

func screenLineIsCollieReport(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	if matchesCollieReportInvocation(t) {
		return true
	}
	if !isToolCallHeaderLine(t) {
		return false
	}
	// Strip TUI tool-header wrapper (e.g. "⏺ Bash(collie report ...)",
	// "• Ran collie report ...", "✓ Command: collie report ...").
	body := ""
	if idx := strings.IndexByte(t, '('); idx >= 0 {
		body = strings.TrimSuffix(strings.TrimSpace(t[idx+1:]), ")")
	} else if idx := strings.IndexByte(t, ':'); idx >= 0 {
		body = strings.TrimSpace(t[idx+1:])
	} else if strings.HasPrefix(t, "•") {
		rest := strings.TrimSpace(strings.TrimPrefix(t, "•"))
		if sp := strings.IndexAny(rest, " \t"); sp >= 0 {
			body = strings.TrimSpace(rest[sp+1:])
		}
	}
	return body != "" && matchesCollieReportInvocation(body)
}

func normalizeScreenToolHeader(line string) string {
	return strings.TrimSpace(screenToolDigitsRe.ReplaceAllString(strings.TrimSpace(line), ""))
}

// inspectScreenPostReportTools scans a terminal screen snapshot for `collie
// report` invocations and substantive non-plan tool headers. It returns:
//   - sawReport: whether a `collie report` command line is visible on screen
//   - hasToolAfter: whether any non-plan, non-report tool header appears below
//     the latest visible `collie report` line
//   - lastNonReportTool: normalized bottom-most non-plan, non-report tool header
func inspectScreenPostReportTools(screen string) (sawReport, hasToolAfter bool, lastNonReportTool string) {
	if strings.TrimSpace(screen) == "" {
		return false, false, ""
	}
	lines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	lastReportIdx := -1
	for i, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if screenLineIsCollieReport(t) {
			lastReportIdx = i
			sawReport = true
			continue
		}
		if isToolCallHeaderLine(t) && !screenLineIsPlanTool(t) {
			lastNonReportTool = normalizeScreenToolHeader(t)
		}
	}
	if lastReportIdx >= 0 {
		for _, raw := range lines[lastReportIdx+1:] {
			t := strings.TrimSpace(raw)
			if t == "" {
				continue
			}
			if isToolCallHeaderLine(t) && !screenLineIsCollieReport(t) && !screenLineIsPlanTool(t) {
				hasToolAfter = true
				break
			}
		}
	}
	return sawReport, hasToolAfter, lastNonReportTool
}

// markWorkerPostReportWorkLocked marks an active post-report tracker (or
// persisted ReportAt) as having confirmed irreversible post-report work
// (such as hitting a blocked dialog, receiving a follow-up prompt, retry, or
// verified tool/reply activity), clearing closing-report dedup suppression for
// the remainder of the turn.
func (sp *Super) markWorkerPostReportWorkLocked(name string) {
	if sp == nil || name == "" {
		return
	}
	if rt, ok := sp.workerReportState[name]; ok {
		rt.lifecycleWorked = true
		rt.lifecycleFromWorkingOnly = false
		sp.workerReportState[name] = rt
		return
	}
	if sp.st != nil {
		if w := sp.st.Workers[name]; w != nil && !w.ReportAt.IsZero() {
			if sp.workerReportState == nil {
				sp.workerReportState = map[string]workerReportTrack{}
			}
			sp.workerReportState[name] = workerReportTrack{
				reportAt:        w.ReportAt,
				turnAt:          sp.workerTurnAt[name],
				paneID:          w.PaneID,
				lifecycleWorked: true,
			}
		}
	}
}

// markWorkerEnteredWorkingPostReportLocked tentatively marks a post-report
// worker as lifecycleWorked when herdr observes `working` (so active turns are
// never treated as idle/retirable mid-flight), recording lifecycleFromWorkingOnly
// only if no prior hard post-report work was already recorded. If the turn
// subsequently settles as a verified zero-tool post-done `<task-notification>`,
// that tentative working-entry mark can be unwound without ever erasing an
// earlier blocked dialog, prompt, or real tool/reply.
func (sp *Super) markWorkerEnteredWorkingPostReportLocked(name string) {
	if sp == nil || name == "" {
		return
	}
	if rt, ok := sp.workerReportState[name]; ok {
		if !rt.lifecycleWorked {
			rt.lifecycleWorked = true
			rt.lifecycleFromWorkingOnly = true
			sp.workerReportState[name] = rt
		}
		return
	}
	if sp.st != nil {
		if w := sp.st.Workers[name]; w != nil && !w.ReportAt.IsZero() {
			if sp.workerReportState == nil {
				sp.workerReportState = map[string]workerReportTrack{}
			}
			sp.workerReportState[name] = workerReportTrack{
				reportAt:                 w.ReportAt,
				turnAt:                   sp.workerTurnAt[name],
				paneID:                   w.PaneID,
				oneShotDone:              sp.workerReportDoneExplicitLocked(w),
				lifecycleWorked:          true,
				lifecycleFromWorkingOnly: true,
			}
		}
	}
}

// markWorkerWaitingBgLocked records that a worker transiently settled into
// `waiting` because background work was detected. Unlike lifecycleWorked, this
// clears dedup for non-done reports or genuine post-background work/output
// without permanently vetoing oneshot auto-retirement once background clears.
func (sp *Super) markWorkerWaitingBgLocked(name string) {
	if sp == nil || name == "" {
		return
	}
	if rt, ok := sp.workerReportState[name]; ok {
		rt.waitingBg = true
		sp.workerReportState[name] = rt
		return
	}
	if sp.st != nil {
		if w := sp.st.Workers[name]; w != nil && !w.ReportAt.IsZero() {
			if sp.workerReportState == nil {
				sp.workerReportState = map[string]workerReportTrack{}
			}
			sp.workerReportState[name] = workerReportTrack{
				reportAt:  w.ReportAt,
				turnAt:    sp.workerTurnAt[name],
				paneID:    w.PaneID,
				waitingBg: true,
			}
		}
	}
}

// observeWorkerPostReportScreenLocked observes a still-working worker's live
// terminal screen after `collie report`. Used as the automatic fallback when
// no local transcript is available (remote workers, custom CLIs, mocks):
// new tool headers after `collie report` or sustained screen progression clear
// closing-report dedup suppression while ignoring brief single-shot closing
// reply output.
func (sp *Super) observeWorkerPostReportScreenLocked(name, paneID string, res ReadResult, now time.Time) {
	if sp == nil || name == "" {
		return
	}
	rt, ok := sp.workerReportState[name]
	if !ok || rt.screenWorked {
		return
	}
	h := progressHash(res.Text)
	sawReport, hasToolAfter, lastTool := inspectScreenPostReportTools(res.Text)
	if sawReport {
		rt.sawReportOnScreen = true
	}
	if hasToolAfter {
		rt.screenWorked = true
		rt.lastHash = h
		rt.lastRev = res.Revision
		rt.lastTool = lastTool
		sp.workerReportState[name] = rt
		return
	}
	if !rt.screenInitialized {
		rt.screenInitialized = true
		rt.paneID = paneID
		rt.lastHash = h
		rt.lastRev = res.Revision
		rt.lastTool = lastTool
		sp.workerReportState[name] = rt
		return
	}
	if (lastTool != "" && lastTool != rt.lastTool) || (rt.sawReportOnScreen && !sawReport && lastTool != "") {
		rt.screenWorked = true
		rt.lastHash = h
		rt.lastRev = res.Revision
		rt.lastTool = lastTool
		sp.workerReportState[name] = rt
		return
	}
	if h != rt.lastHash {
		rt.lastHash = h
		rt.lastRev = res.Revision
		if lastTool != "" {
			rt.lastTool = lastTool
		}
		rt.screenChanges++
		if rt.screenChanges >= 2 || (!rt.reportAt.IsZero() && now.Sub(rt.reportAt) >= sp.postReportCloseGrace()) {
			rt.screenWorked = true
		}
	}
	sp.workerReportState[name] = rt
}

// workerReportDoneExplicitLocked reports whether w's latest non-BLOCKED report
// carried an explicit `--done` signal (ignoring whether a subsequent turn
// bumped workerTurnAt).
func (sp *Super) workerReportDoneExplicitLocked(w *Worker) bool {
	if sp == nil || w == nil || w.ReportAt.IsZero() || isBlockedWorkerReport(w.LastReport) {
		return false
	}
	if rt, ok := sp.workerReportState[w.Name]; ok && rt.reportAt.Equal(w.ReportAt) && rt.oneShotDone {
		return true
	}
	if !w.ReportDoneAt.IsZero() && w.ReportDoneAt.Equal(w.ReportAt) {
		return true
	}
	if sp.st != nil {
		for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
			tr := sp.st.Triggers[i]
			if tr == nil || tr.Source != "worker" || tr.From != w.Name {
				continue
			}
			if tr.Meta[triggerMetaKind] != workerTriggerReport {
				continue
			}
			if wid := strings.TrimSpace(tr.Meta[triggerMetaWorkerID]); wid != "" && w.ID != "" && wid != w.ID {
				continue
			}
			if strings.TrimSpace(tr.Meta[triggerMetaReportDone]) == "1" && !isBlockedWorkerReportTrigger(tr) {
				if tr.At.IsZero() || w.ReportAt.Sub(tr.At).Abs() <= 5*time.Second {
					return true
				}
			}
			break
		}
	}
	return false
}

// workerReportDoneActiveLocked reports whether w's latest report carried an
// explicit `--done` completion signal that has not been invalidated by a newer
// turn or a newer non-done report. Works across Hub restarts even when the
// in-memory workerReportState tracker is empty.
func (sp *Super) workerReportDoneActiveLocked(w *Worker) bool {
	if sp == nil || w == nil || w.ReportAt.IsZero() || isBlockedWorkerReport(w.LastReport) {
		return false
	}
	if turnAt := sp.workerTurnAt[w.Name]; !turnAt.IsZero() && w.ReportAt.Before(turnAt) {
		return false
	}
	return sp.workerReportDoneExplicitLocked(w)
}

// workerDoneWithoutPostReportSendLocked reports whether w already completed
// with an explicit non-BLOCKED `report --done` and received no newer external
// send, prompt, or direct terminal activity after w.ReportAt.
func (sp *Super) workerDoneWithoutPostReportSendLocked(w *Worker) bool {
	if !sp.workerReportDoneExplicitLocked(w) {
		return false
	}
	if sp.workerPromptAt[w.Name].After(w.ReportAt) || sp.gc.activity[w.Name].After(w.ReportAt) {
		return false
	}
	if sp.st != nil && hasTriggerForWorkerAfterLocked(sp.st.Triggers, w.Name, w.ReportAt) {
		return false
	}
	return true
}

// shouldSuppressPostDoneBgNotificationLocked reports whether a settled turn on
// a Hub-local worker that already completed with an explicit non-BLOCKED
// `report --done` (with no newer external send after ReportAt) was triggered
// solely by a `background=true` `<task-notification>` / `<monitor-event>` turn
// executing 0 non-exempt tools. Substantive tools, non-done workers, new
// external sends, and fresh reports still wake the router normally.
func (sp *Super) shouldSuppressPostDoneBgNotificationLocked(
	w *Worker,
	checkedReportAt time.Time,
	hasTranscript, txPostReportWorked, foundNew bool,
	turnAct workerTurnActivity,
) bool {
	if sp == nil || w == nil || !isHubLocalPane(w.PaneID) || !hasTranscript {
		return false
	}
	if txPostReportWorked {
		return false
	}
	if !checkedReportAt.IsZero() && w.ReportAt.After(checkedReportAt) {
		return false
	}
	if !sp.workerDoneWithoutPostReportSendLocked(w) {
		return false
	}
	if rt, ok := sp.workerReportState[w.Name]; ok && rt.reportAt.Equal(w.ReportAt) && rt.lifecycleWorked && !rt.lifecycleFromWorkingOnly {
		return false
	}
	if !turnAct.hasBackground && !turnAct.bgReplyOnly {
		return false
	}
	if turnAct.hasUserTurn || turnAct.hasActivity || turnAct.rawAssistant ||
		turnAct.hasForegroundAssistant || turnAct.tools > 0 || turnAct.asks > 0 ||
		turnAct.bgNonExemptTools > 0 {
		return false
	}
	if foundNew && !turnAct.bgReplyOnly {
		return false
	}
	return true
}

// shouldSuppressSettledByReportLocked reports whether the worker's latest
// `collie report` genuinely closed this turn (suppressing duplicate
// "finished a turn" notifications). When a local transcript is available,
// transcript tool-call analysis is authoritative (so slow closing replies
// never false-trigger); otherwise screen-level activity observed during
// polling and settlement is consulted.
func (sp *Super) shouldSuppressSettledByReportLocked(
	w *Worker,
	turnAt, checkedReportAt, now time.Time,
	hasTranscript, txPostReportWorked, screenToolAfter, foundNew bool,
	turnAct workerTurnActivity,
) bool {
	if w == nil {
		return false
	}
	if sp.shouldSuppressPostDoneBgNotificationLocked(w, checkedReportAt, hasTranscript, txPostReportWorked, foundNew, turnAct) {
		return true
	}
	localCleanDone := func(reportRefreshed bool) bool {
		if !isHubLocalPane(w.PaneID) || !sp.workerReportDoneActiveLocked(w) {
			return false
		}
		if !turnAt.IsZero() && w.ReportAt.Before(turnAt) {
			return false
		}
		if !hasTranscript || txPostReportWorked || foundNew {
			return false
		}
		if !reportRefreshed && (turnAct.hasActivity || turnAct.tools > 0) {
			return false
		}
		return true
	}
	rt, hasTrack := sp.workerReportState[w.Name]
	if hasTrack {
		if !turnAt.IsZero() && rt.reportAt.Before(turnAt) {
			return false
		}
		// If a fresh `collie report` arrived while workerSettled was inspecting
		// the transcript/screen outside sp.mu, those earlier checks belong to
		// the previous report and do not invalidate the brand-new closing report.
		reportRefreshed := !checkedReportAt.IsZero() && rt.reportAt.After(checkedReportAt)
		if reportRefreshed {
			txPostReportWorked = false
			screenToolAfter = false
			foundNew = false
		}
		if rt.lifecycleWorked {
			return false
		}
		// Narrow waitingBg veto: an explicit `--done` report on a Hub-local
		// pane whose structured transcript proves zero post-report tool calls,
		// zero post-baseline activity, and zero new assistant text after
		// background work clears settles quietly to `done` for normal warm
		// grace retirement instead of emitting a hollow wake. Remote panes
		// (whose `/last` endpoint does not compute txPostReportWorked),
		// progress reports, BLOCKED reports, missing transcripts, and genuine
		// new work/output still wake the router.
		if rt.waitingBg && !localCleanDone(reportRefreshed) {
			return false
		}
		if hasTranscript {
			return !txPostReportWorked
		}
		return !rt.screenWorked && !screenToolAfter
	}
	// Fallback when no in-memory tracker exists (e.g. across Hub restart or
	// tests stamping w.ReportAt directly).
	if !turnAt.IsZero() && w.ReportAt.Before(turnAt) {
		return false
	}
	if !sp.workerReportedSinceLocked(w, turnAt, now) {
		if !sp.workerPersistedDoneCrossRestartLocked(w, turnAt, hasTranscript, txPostReportWorked, foundNew, turnAct) {
			return false
		}
	}
	if hasTranscript {
		return !txPostReportWorked
	}
	return !screenToolAfter
}

func (sp *Super) clearWorkerBlockedLocked(name string) {
	delete(sp.workerBlockedAt, name)
	delete(sp.workerBlockedSurfaced, name)
	delete(sp.workerBlockedActivity, name)
}

// workerBlockedSinceLocked returns the timestamp from which a blocked worker's
// bypass grace window is measured: the latest observed terminal activity time
// when a screen baseline exists, falling back fail-open to first-seen blocked
// time when pane.read has not succeeded.
func (sp *Super) workerBlockedSinceLocked(name string) time.Time {
	if act, ok := sp.workerBlockedActivity[name]; ok && !act.lastActiveAt.IsZero() {
		return act.lastActiveAt
	}
	return sp.workerBlockedAt[name]
}

// observeWorkerBlockedScreenLocked records the terminal revision & progress
// hash while a worker reports "blocked". Whenever the revision advances or the
// non-numeric screen progress hash changes, lastActiveAt refreshes to now so an
// async question widget rendered alongside active tool execution does not
// falsely escalate to a human confirmation card.
func (sp *Super) observeWorkerBlockedScreenLocked(name, paneID string, res ReadResult, now time.Time) {
	if sp == nil || name == "" {
		return
	}
	if sp.workerBlockedAt == nil {
		sp.workerBlockedAt = map[string]time.Time{}
	}
	if sp.workerBlockedAt[name].IsZero() {
		sp.workerBlockedAt[name] = now
	}
	if sp.workerBlockedActivity == nil {
		sp.workerBlockedActivity = map[string]workerBlockedActivity{}
	}
	h := progressHash(res.Text)
	prev, ok := sp.workerBlockedActivity[name]
	if !ok || prev.paneID != paneID {
		initAt := sp.workerBlockedAt[name]
		if initAt.IsZero() {
			initAt = now
		}
		sp.workerBlockedActivity[name] = workerBlockedActivity{
			paneID:       paneID,
			revision:     res.Revision,
			hash:         h,
			lastActiveAt: initAt,
		}
		return
	}
	if (res.Revision > 0 && res.Revision > prev.revision) || h != prev.hash {
		prev.revision = res.Revision
		prev.hash = h
		prev.lastActiveAt = now
		sp.workerBlockedActivity[name] = prev
		return
	}
	if res.Revision > 0 && res.Revision < prev.revision {
		prev.revision = res.Revision
		sp.workerBlockedActivity[name] = prev
	}
}

// markWorkerBlockedLocked records a worker's active blocked dialog timestamp
// and returns true once when it should surface to the human (immediately when
// AskPermissions is enabled, or after bypassBlockedGrace of screen stillness in
// bypass mode).
func (sp *Super) markWorkerBlockedLocked(name string, now time.Time, askPermissions bool) bool {
	if sp.workerBlockedAt == nil {
		sp.workerBlockedAt = map[string]time.Time{}
	}
	if sp.workerBlockedSurfaced == nil {
		sp.workerBlockedSurfaced = map[string]bool{}
	}
	if sp.workerBlockedAt[name].IsZero() {
		sp.workerBlockedAt[name] = now
	}
	if sp.workerBlockedSurfaced[name] {
		return false
	}
	ref := sp.workerBlockedSinceLocked(name)
	if ref.IsZero() {
		ref = now
	}
	if askPermissions || now.Sub(ref) >= sp.bypassBlockedGrace() {
		sp.workerBlockedSurfaced[name] = true
		return true
	}
	return false
}

func (sp *Super) ackDelay() time.Duration {
	if sp != nil && sp.workerAckDelay > 0 {
		return sp.workerAckDelay
	}
	return defaultWorkerAckDelay
}

func (sp *Super) ackEmptyGrace() time.Duration {
	if sp != nil && sp.workerAckEmptyGrace > 0 {
		return sp.workerAckEmptyGrace
	}
	if sp != nil && sp.workerAckEmptyGrace < 0 {
		return 0
	}
	return defaultWorkerAckEmptyGrace
}

func (sp *Super) flushGrace() time.Duration {
	if sp != nil && sp.workerFlushGrace > 0 {
		return sp.workerFlushGrace
	}
	if sp != nil && sp.workerFlushGrace < 0 {
		return 0
	}
	return defaultWorkerFlushGrace
}
