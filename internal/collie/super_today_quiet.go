package collie

import (
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	todayCLIAuthNoticeBinRe = regexp.MustCompile(`(?i)CLI[（(]([^）)\s]+)[）)]`)
	todayRouterWakeKindRe   = regexp.MustCompile(`^Collie\s+已唤醒[（(]([^）)\s]+)[）)]`)
)

func parseCLIAuthNoticeBin(text string) string {
	m := todayCLIAuthNoticeBinRe.FindStringSubmatch(strings.TrimSpace(text))
	if len(m) < 2 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(m[1]))
}

func parseRouterWakeKind(text string) string {
	m := todayRouterWakeKindRe.FindStringSubmatch(strings.TrimSpace(text))
	if len(m) < 2 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(m[1]))
}

func canonicalRouterAuthEngine(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if c, ok := kinds[s]; ok && c != "" {
		s = c
	}
	if specBin := strings.ToLower(strings.TrimSpace(cliAuthSpecFor(s).Bin)); specBin != "" {
		if c, ok := kinds[specBin]; ok && c != "" {
			return c
		}
		return specBin
	}
	return s
}

func isSameRouterAuthEngine(errText, wakeKind string) bool {
	errBin := parseCLIAuthNoticeBin(errText)
	wk := strings.ToLower(strings.TrimSpace(wakeKind))
	if errBin == "" || wk == "" {
		return false
	}
	if errBin == wk {
		return true
	}
	return canonicalRouterAuthEngine(errBin) == canonicalRouterAuthEngine(wk)
}

func isNormalCollieRecoveryReply(e *Entry) bool {
	if e == nil || e.Role != "collie" {
		return false
	}
	if e.Tone == "error" || e.Tone == "quota-switch" || e.Tone == "peer-note" || len(e.SwitchOptions) > 0 {
		return false
	}
	if ek, _ := todayFriendlyErrorStrict(e.Text); ek != "" {
		return false
	}
	return true
}

func todayEntryAfter(later, earlier *Entry) bool {
	if later == nil || earlier == nil || later.ID == earlier.ID {
		return false
	}
	if !later.At.Equal(earlier.At) {
		return later.At.After(earlier.At)
	}
	return idNum(later.ID) > idNum(earlier.ID)
}

// isStandaloneRouterErrorRecovered reports whether a standalone router CLI auth
// error event has been superseded by a later recovery signal on the same day in
// chat:main:
//   - a normal non-error Collie reply;
//   - a completed session handoff event (`ref == "h:..."`);
//   - a router wake-up (`Collie 已唤醒（<kind>）`) on a different engine.
//
// When viewing today and a live auth routerErr is still active for the same
// engine (including a deduped repeat error after an earlier normal reply), the
// notice stays in Needs Attention rather than being archived as recovered.
func isStandaloneRouterErrorRecovered(errEntry *Entry, dayEntries []*Entry, isToday bool, activeRouterErr *RouterErrorView) bool {
	if errEntry == nil {
		return false
	}
	errBin := parseCLIAuthNoticeBin(errEntry.Text)
	if errBin == "" {
		return false
	}
	if isToday && activeRouterErr != nil && activeRouterErr.Code == "auth" {
		if strings.TrimSpace(activeRouterErr.Kind) == "" || isSameRouterAuthEngine(errEntry.Text, activeRouterErr.Kind) {
			return false
		}
	}
	for _, later := range dayEntries {
		if !todayEntryAfter(later, errEntry) {
			continue
		}
		if isNormalCollieRecoveryReply(later) {
			return true
		}
		if later.Role == "event" && later.Tone == "info" {
			if strings.HasPrefix(later.Ref, "h:") {
				return true
			}
			if later.Ref == routerName {
				if wakeKind := parseRouterWakeKind(later.Text); wakeKind != "" {
					if !isSameRouterAuthEngine(errEntry.Text, wakeKind) {
						return true
					}
				}
			}
		}
	}
	return false
}

func resolveTodayEntryRoot(e *Entry, lookup func(string) *Entry) string {
	if e == nil {
		return ""
	}
	cur := e
	seen := map[string]bool{cur.ID: true}
	for steps := 0; steps < 64 && cur.Re != nil && cur.Re.Entry != ""; steps++ {
		pid := strings.TrimSpace(cur.Re.Entry)
		if pid == "" || seen[pid] {
			break
		}
		seen[pid] = true
		parent := lookup(pid)
		if parent == nil {
			// Align with buildTopicGroups.parentOf: do not treat an off-window
			// worker-event quote as a chat root.
			if (cur.Role == "user" || cur.Role == "collie") && cur.Re.Worker != "" {
				who := strings.TrimSpace(cur.Re.Who)
				if who != "你" && who != "你选择了" && who != "You" && who != "You picked" {
					break
				}
			}
			return pid
		}
		// Align with buildTopicGroups.parentOf: chat entries never walk into
		// non-chat event entries (e.g. peer notices or worker events).
		if (cur.Role == "user" || cur.Role == "collie") && parent.Role != "user" && parent.Role != "collie" {
			break
		}
		cur = parent
	}
	return cur.ID
}

// collectTodayQuietRuns aggregates genuine zero-output scheduled patrols from
// custom timers (silent check_cmd / zero-reply runs) and official built-in
// timers (silent / skipped routine & dream evaluations) within [dayStart, dayEnd).
func collectTodayQuietRuns(customTimers []*Timer, builtinTimers map[string]*Timer, dayStart, dayEnd time.Time, dateStr string, loc *time.Location) []todayQuietItem {
	out := make([]todayQuietItem, 0, 8)
	runAt := func(r TimerRun) time.Time {
		if !r.FiredAt.IsZero() {
			return r.FiredAt
		}
		if r.EndedAt != nil && !r.EndedAt.IsZero() {
			return *r.EndedAt
		}
		return time.Time{}
	}

	for _, tm := range customTimers {
		if tm == nil || len(tm.Runs) == 0 || strings.TrimSpace(tm.For) != "" {
			continue
		}
		tmTopic := cleanTopic(tm.Topic)
		title := todayGist(tm.Text, 64)
		if title == "" {
			title = tmTopic
		}
		if title == "" {
			title = tm.ID
		}
		for _, r := range tm.Runs {
			// Custom timer "skipped" only occurs when a target worker was stopped/canceled;
			// only "silent" represents a quiet patrol with nothing to report.
			if r.Status != timerRunStatusSilent || strings.TrimSpace(r.EntryID) != "" {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(r.Summary), "linked card closed") {
				continue
			}
			at := runAt(r)
			if at.IsZero() {
				continue
			}
			atLocal := at.In(loc)
			if atLocal.Before(dayStart) || !atLocal.Before(dayEnd) {
				continue
			}
			reasonKind, reason := classifyTodayQuietReason("custom", r.Status, r.Summary)
			out = append(out, todayQuietItem{
				ID:         tm.ID,
				Kind:       "custom",
				Title:      title,
				Time:       atLocal.Format("15:04"),
				FiredAt:    at,
				Status:     r.Status,
				ReasonKind: reasonKind,
				Reason:     reason,
				Topic:      tmTopic,
			})
		}
	}

	for i := range builtinTimerRegistry {
		def := &builtinTimerRegistry[i]
		tm := builtinTimers[def.Kind]
		if tm == nil {
			continue
		}
		matchedRuns := 0
		for _, r := range tm.Runs {
			if (r.Status != timerRunStatusSilent && r.Status != timerRunStatusSkipped) || strings.TrimSpace(r.EntryID) != "" {
				continue
			}
			at := runAt(r)
			if at.IsZero() {
				continue
			}
			atLocal := at.In(loc)
			if atLocal.Before(dayStart) || !atLocal.Before(dayEnd) {
				continue
			}
			matchedRuns++
			reasonKind, reason := classifyTodayQuietReason(def.Kind, r.Status, r.Summary)
			out = append(out, todayQuietItem{
				ID:         builtinTimerID(def.Kind),
				Kind:       def.Kind,
				Title:      def.Label,
				Time:       atLocal.Format("15:04"),
				FiredAt:    at,
				Status:     r.Status,
				ReasonKind: reasonKind,
				Reason:     reason,
			})
		}
		// Legacy migrated builtin row with LastOutcome=="skipped" and no Runs slice.
		if len(tm.Runs) == 0 && matchedRuns == 0 && tm.LastDate == dateStr && tm.LastOutcome == "skipped" && tm.LastRun != nil && !tm.LastRun.IsZero() {
			atLocal := tm.LastRun.In(loc)
			if !atLocal.Before(dayStart) && atLocal.Before(dayEnd) {
				reasonKind, reason := classifyTodayQuietReason(def.Kind, timerRunStatusSkipped, "")
				out = append(out, todayQuietItem{
					ID:         builtinTimerID(def.Kind),
					Kind:       def.Kind,
					Title:      def.Label,
					Time:       atLocal.Format("15:04"),
					FiredAt:    *tm.LastRun,
					Status:     timerRunStatusSkipped,
					ReasonKind: reasonKind,
					Reason:     reason,
				})
			}
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].FiredAt.Equal(out[j].FiredAt) {
			return out[i].FiredAt.After(out[j].FiredAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func classifyTodayQuietReason(kind, status, rawSummary string) (reasonKind, reason string) {
	sum := strings.TrimSpace(rawSummary)
	low := strings.ToLower(sum)
	if strings.Contains(low, "check_cmd") {
		return "check_cmd", "检查脚本无新增输出"
	}
	if status == timerRunStatusSkipped {
		if kind == routineDream {
			return "dream_skipped", "无需整理"
		}
		return "no_signals", "未检测到需汇报事项"
	}
	if sum != "" {
		if clean := todayGist(sum, 60); clean != "" {
			return "", clean
		}
	}
	return "silent_run", "巡检无异常"
}

func deriveTodayUntitledTopicTitle(entries []*Entry, lookup func(string) *Entry, rootID string) string {
	if rootID != "" {
		if root := lookup(rootID); root != nil {
			// If an untagged Collie reply opens on a non-worker event (e.g. peer notice),
			// keep the triggering event's gist as title so title and summary stay distinct.
			if root.Role == "collie" && root.Re != nil && root.Re.Entry != "" {
				if ev := lookup(strings.TrimSpace(root.Re.Entry)); ev != nil && ev.Role == "event" && !isWorkerEntryRef(ev.Ref) {
					if t := todayGist(ev.Text, 36); t != "" {
						return t
					}
				}
			}
			if t := todayGist(root.Text, 36); t != "" {
				return t
			}
		}
	}
	for _, e := range entries {
		if e != nil && e.Role == "user" {
			if t := todayGist(e.Text, 36); t != "" {
				return t
			}
		}
	}
	for _, e := range entries {
		if e != nil {
			if t := todayGist(e.Text, 36); t != "" {
				return t
			}
		}
	}
	return ""
}

// extractTodayFallbackSummary selects the latest non-short-receipt Collie reply
// from entries and extracts its purified first sentence without Markdown noise.
func extractTodayFallbackSummary(entries []*Entry) string {
	_, summary := extractTodayFallbackSummaryWithError(entries)
	return summary
}

// extractTodayFallbackSummaryWithError selects the latest substantive outcome
// from entries, applying todayFriendlyError to error/blocked/raw-error entries
// and todayGist to normal prose while skipping pure short receipts.
func extractTodayFallbackSummaryWithError(entries []*Entry) (errorKind string, summary string) {
	// If the newest substantive entry is an error/quota-switch event (with no
	// newer normal Collie reply after it), surface a human-friendly error.
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e == nil {
			continue
		}
		if e.Role == "collie" {
			if e.Tone == "quota-switch" || e.Tone == "error" {
				if ek, friendly := todayFriendlyError(e.Text); ek != "" {
					return ek, friendly
				}
				return "", todayGist(e.Text, todayFallbackMaxRunes)
			}
			if ek, friendly := todayFriendlyErrorStrict(e.Text); ek != "" {
				return ek, friendly
			}
			// A normal non-receipt Collie reply supersedes any older error event.
			rawFirst := extractFirstSentenceSummary(e.Text, todayFallbackMaxRunes)
			if rawFirst != "" && !isTodayShortReceipt(rawFirst) {
				break
			}
		} else if e.Role == "event" && e.Tone == "error" {
			if ek, friendly := todayFriendlyError(e.Text); ek != "" {
				return ek, friendly
			}
			if g := todayGist(e.Text, todayFallbackMaxRunes); g != "" {
				return "", g
			}
		} else if e.Role == "event" && e.Tone == "blocked" {
			// Only map blocked events that carry an actual underlying error;
			// leave normal waiting-for-approval pings ("wk 等你确认") to Collie's reply.
			if ek, friendly := todayFriendlyErrorStrict(e.Text); ek != "" {
				return ek, friendly
			}
		}
	}

	var shortFallback string
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e == nil || e.Role != "collie" {
			continue
		}
		if e.Tone == "quota-switch" || e.Tone == "error" {
			if ek, friendly := todayFriendlyError(e.Text); ek != "" {
				return ek, friendly
			}
		}
		if ek, friendly := todayFriendlyErrorStrict(e.Text); ek != "" {
			return ek, friendly
		}
		rawFirst := extractFirstSentenceSummary(e.Text, todayFallbackMaxRunes)
		if rawFirst == "" {
			continue
		}
		if !isTodayShortReceipt(rawFirst) {
			if g := todayGist(e.Text, todayFallbackMaxRunes); g != "" {
				return "", g
			}
			return "", rawFirst
		}
		if shortFallback == "" {
			shortFallback = rawFirst
		}
	}
	if shortFallback != "" {
		return "", shortFallback
	}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e == nil || (e.Role != "user" && e.Role != "event") {
			continue
		}
		if e.Role == "event" && e.Tone == "error" {
			if ek, friendly := todayFriendlyError(e.Text); ek != "" {
				return ek, friendly
			}
		} else if ek, friendly := todayFriendlyErrorStrict(e.Text); ek != "" {
			return ek, friendly
		}
		if cand := todayGist(e.Text, todayFallbackMaxRunes); cand != "" {
			return "", cand
		}
	}
	return "", ""
}

// isTodayShortReceipt reports whether cleaned text is a brief acknowledgment
// or dispatch receipt (e.g., "收到", "好的，马上看", "Got it") that should yield
// to an earlier substantive progress reply from the same day.
func isTodayShortReceipt(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return true
	}
	s = strings.TrimRight(s, "。！!.,，、；;~～…· ")
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	n := utf8.RuneCountInString(s)
	if n > 18 {
		return false
	}
	low := strings.ToLower(s)
	exact := map[string]bool{
		"收到": true, "好的": true, "好嘞": true, "好哒": true, "明白": true, "知道了": true,
		"了解": true, "已收到": true, "没问题": true, "可以": true, "行": true, "嗯": true,
		"嗯嗯": true, "马上看": true, "我来看看": true, "正在看": true, "处理中": true, "稍等": true,
		"稍后回复": true, "已开始": true, "已派发": true, "已启动": true, "已安排": true, "在做了": true,
		"正在处理": true, "收到，马上看": true, "收到，我来看看": true, "好的，马上看": true, "好的，我来处理": true,
		"ok": true, "okay": true, "got it": true, "roger": true, "noted": true, "sure": true,
		"will do": true, "on it": true, "working on it": true, "checking": true,
		"looking into it": true, "acknowledged": true, "understood": true,
		"sounds good": true, "copy that": true, "yes": true, "yep": true, "ack": true,
	}
	if exact[low] {
		return true
	}
	receiptTails := map[string]bool{
		"马上看": true, "马上看下": true, "看下": true, "我来看看": true, "来看看": true,
		"正在看": true, "马上处理": true, "我来处理": true, "处理中": true, "正在处理": true,
		"我去查": true, "我去查一下": true, "我查一下": true, "查一下": true, "已开始": true,
		"已派发": true, "已启动": true, "已安排": true, "在做了": true, "稍等": true,
		"稍后回复": true, "马上去看": true, "我去看下": true,
		"on it": true, "checking": true, "checking now": true, "looking into it": true,
		"working on it": true, "will do": true, "will check": true, "started": true,
		"dispatched": true, "in progress": true, "one sec": true, "one moment": true,
	}
	for _, pref := range []string{"收到，", "收到,", "好的，", "好的,", "明白，", "明白,", "了解，", "了解,", "got it,", "ok,", "okay,"} {
		if strings.HasPrefix(low, pref) {
			tail := strings.TrimSpace(strings.TrimPrefix(low, pref))
			if receiptTails[tail] {
				return true
			}
		}
	}
	return false
}
