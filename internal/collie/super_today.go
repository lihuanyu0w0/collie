package collie

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Read-only Today view aggregation (`GET /api/super/today?date=YYYY-MM-DD`).
// Zero LLM calls, zero schema migrations: merges the target local day's
// entries (RAM + read-only SQLite WAL pool), explicit TopicMeta summaries,
// high-SNR fallback extraction, deliverable artifacts, and remaining timers.

type todayArtifactItem struct {
	Kind    string    `json:"kind,omitempty"`
	Path    string    `json:"path,omitempty"`
	URL     string    `json:"url,omitempty"`
	Name    string    `json:"name"`
	Title   string    `json:"title"`
	Ext     string    `json:"ext,omitempty"`
	EntryID string    `json:"entry_id,omitempty"`
	At      time.Time `json:"at,omitempty"`
}

type todayTopicItem struct {
	Topic         string              `json:"topic,omitempty"`
	Title         string              `json:"title"`
	RootID        string              `json:"root_id"`
	LatestID      string              `json:"latest_id"`
	LatestAt      time.Time           `json:"latest_at"`
	Time          string              `json:"time"`
	Summary       string              `json:"summary"`
	SummarySource string              `json:"summary_source,omitempty"` // "explicit" | "fallback" | "error"
	ErrorKind     string              `json:"error_kind,omitempty"`     // structured error kind localized by web UI
	Status        string              `json:"status,omitempty"`         // "attn" | "running" | "unread" | "active" | "done"
	Unread        bool                `json:"unread,omitempty"`
	Closed        bool                `json:"closed,omitempty"`
	DoneReason    string              `json:"done_reason,omitempty"` // "closed" | "artifact"
	Artifacts     []todayArtifactItem `json:"artifacts,omitempty"`
}

type todayTimerItem struct {
	ID      string    `json:"id"`
	Time    string    `json:"time"`
	NextRun time.Time `json:"next_run"`
	Title   string    `json:"title"`
	Spec    string    `json:"spec,omitempty"`
	Topic   string    `json:"topic,omitempty"`
	RootID  string    `json:"root_id,omitempty"`
}

type todayQuietItem struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind,omitempty"` // "custom" | builtin routine kind
	Title      string    `json:"title"`
	Time       string    `json:"time"`
	FiredAt    time.Time `json:"fired_at"`
	Status     string    `json:"status"`                // "silent" | "skipped"
	ReasonKind string    `json:"reason_kind,omitempty"` // "check_cmd" | "no_signals" | "silent_run" | "dream_skipped" | "recovered"
	Reason     string    `json:"reason,omitempty"`
	Topic      string    `json:"topic,omitempty"`
}

type todayStats struct {
	RecentCount         int  `json:"recent_count"`
	DoneCount           int  `json:"done_count"`
	ArtifactCount       int  `json:"artifact_count"`
	RemainingTimerCount int  `json:"remaining_timer_count"`
	QuietCount          int  `json:"quiet_count"`
	OpenPendingCount    int  `json:"open_pending_count"`
	ActiveWorkerCount   int  `json:"active_worker_count"`
	WrappedUp           bool `json:"wrapped_up"`
}

type todayView struct {
	Date            string           `json:"date"`
	IsToday         bool             `json:"is_today"`
	PrevDate        string           `json:"prev_date"`
	NextDate        string           `json:"next_date,omitempty"`
	Recent          []todayTopicItem `json:"recent"`
	Done            []todayTopicItem `json:"done"`
	RemainingTimers []todayTimerItem `json:"remaining_timers"`
	Quiet           []todayQuietItem `json:"quiet"`
	Stats           todayStats       `json:"stats"`
}

const (
	maxTodayArtifactsPerTopic = 6
	todayFallbackMaxRunes     = 110
)

var (
	todayDetailsBlockRe   = regexp.MustCompile(`(?is)<details\b[^>]*>.*?</details>`)
	todaySVGBlockRe       = regexp.MustCompile(`(?is)<svg\b[^>]*>.*?</svg>`)
	todayHTMLBreakRe      = regexp.MustCompile(`(?i)</?(?:br|p|div|li|tr|td|th|h[1-6])(?:\s[^<>]*)?/?>`)
	todayHTMLTagRe        = regexp.MustCompile(`</?[a-zA-Z][a-zA-Z0-9-]*(?:\s[^<>]*)?/?>`)
	todayAutoLinkRe       = regexp.MustCompile(`<(https?://[^\s<>]+)>`)
	todayRefLinkRe        = regexp.MustCompile(`!?\[([^\[\]\n]+)\]\[[^\[\]\n]*\]`)
	todayRichBadgeRe      = regexp.MustCompile(`\[!(?:ok|warn|danger|info):([^\]]+)\]`)
	todayHighlightRe      = regexp.MustCompile(`==([^=\n]+)==`)
	todayHeadingRe        = regexp.MustCompile(`^\s*#{1,6}\s+`)
	todayQuoteRe          = regexp.MustCompile(`^\s*>\s*`)
	todayListPrefixRe     = regexp.MustCompile(`^\s*(?:[-*+•]\s*(?:\[[ xX~/!]\]\s*)?|\d+[.)]\s+)`)
	todayCalloutRe        = regexp.MustCompile(`(?i)^\[!(?:NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*$`)
	todayHRuleRe          = regexp.MustCompile(`^\s*(?:[-*_]\s*){3,}$`)
	todayTableSepRe       = regexp.MustCompile(`^\s*\|?(?:\s*:?-{2,}:?\s*\|)+\s*:?-{2,}:?\s*\|?\s*$`)
	todayEmphStripper     = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "")
	todayMarkdownEscapeRe = regexp.MustCompile(`\\([\\*_~\[\]()#>+\-!])`)
	todayStrayFenceRe     = regexp.MustCompile("(?m)^\\s*(?:`{3,}|~{3,})[^\\n]*$")
	todayLeadZhDelimRe    = regexp.MustCompile(`^(?:好[的嘞哒啊呀]|已?收到|明白[了]?|知道[了]?|了解[了]?|没问题|可以[的]?|行[的]?|嗯+|哈哈+|哈喽|你好|您好|嗨|早安|早上好|下午好|晚上好|辛苦了|抱歉|不好意思|太好了|感谢|谢谢|有[一]?条新的|有个新消息|有条新消息|有[个条]?新进展|有[个条]?更新|最新进展|进展汇报|简报如下|汇报一下|同步一下|跟进一下|更新一下|提醒一下|通知一下|说明一下|补充一下|顺便[说提]一下|小提醒|温馨提示|注意一下|先说结论|先同步一下|刚[刚]?[查看核对确认排查检查整理]了一下|刚[刚]?[查核]过|查了一下|看了一下|排查了一下|核对了一下|确认了一下|检查了一下|帮你[查看确认排查检查整理]了一下|我刚[刚]?[查看核对确认排查检查]了一下|我[查看排查核对确认]了一下|我来帮你[查看确认排查检查]一下|让我[查看]一下)(?:\s*[，,：、!！。；;~～—–]+\s*|\s*[:.]+\s+|\s+[-]+\s+)`)
	todayLeadZhActionRe   = regexp.MustCompile(`^(?:我来帮你|我来给你|我这就帮你|我这就来帮你|我这就|我马上帮你|我马上|让我来帮你|让我帮你|已经帮你|已帮你|这边已经帮你|这边帮你|这边刚|我刚刚|我刚)\s*`)
	todayLeadZhPureRe     = regexp.MustCompile(`^(?:好[的嘞哒啊呀]|已?收到|明白[了]?|知道[了]?|了解[了]?|没问题|你好|您好|嗨|早安|早上好|下午好|晚上好|辛苦了|太好了|有[一]?条新的|有个新消息|有条新消息|有[个条]?新进展|有[个条]?更新|最新进展|进展汇报|简报如下|汇报一下|同步一下|跟进一下|更新一下|提醒一下|通知一下|说明一下|补充一下|小提醒|温馨提示|先说结论|先同步一下|刚[刚]?[查看核对确认排查检查整理]了一下|查了一下|看了一下|排查了一下|核对了一下|确认了一下|检查了一下|帮你[查看确认排查检查整理]了一下|我刚[刚]?[查看核对确认排查检查]了一下|我[查看排查核对确认]了一下|我来帮你[查看确认排查检查]一下)\s*[，,：:、!！。\.；;~～—–\-]*$`)
	todayLeadEnDelimRe    = regexp.MustCompile(`(?i)^(?:sure(?: thing)?|got it|ok(?:ay)?|roger|noted|understood|sounds good|of course|certainly|absolutely|alright|all right|right|great|awesome|nice|thanks|thank you|sorry|apologies|hi(?: there)?|hello(?: there)?|hey(?: there)?|good (?:morning|afternoon|evening)|no problem|happy to help|glad to help|heads[\s-]*up|quick heads[\s-]*up|fyi|for your information|quick update|status update|update|quick note|note|just a heads[\s-]*up|just a quick update|just an update|just a note|just wanted to let you know|just letting you know|(?:i )?just checked|i checked|checked on this|here(?:'s| is) (?:a quick |the )?update|here(?:'s| is) what i found|good news|bad news|new (?:item|message|update))(?:\s*[，：！；～—–]+\s*|\s*[,:!;]+\s+|\s*\.+\s+|\s+[-]+\s+)`)
	todayLeadEnClauseRe   = regexp.MustCompile(`(?i)^(?:just wanted to let you know(?: that)?|just letting you know(?: that)?|i(?:'ve| have)? gone ahead and|i went ahead and|let me help you|i(?:'ll| will| can) help you)\s+`)
	todayLeadEnPureRe     = regexp.MustCompile(`(?i)^(?:sure(?: thing)?|got it|ok(?:ay)?|roger|noted|understood|sounds good|hi(?: there)?|hello(?: there)?|hey(?: there)?|good (?:morning|afternoon|evening)|heads[\s-]*up|quick heads[\s-]*up|fyi|quick update|status update|quick note|just a heads[\s-]*up|just a quick update|just checked|i just checked|here(?:'s| is) (?:a quick |the )?update|here(?:'s| is) what i found|good news|new (?:item|message|update))\s*[:,!.;—–\-]*$`)

	todayErrRawJSONRe     = regexp.MustCompile(`(?is)(?:"error"\s*:\s*[\{"\[]|\{\s*"(?:error|code|status|message|type)"\s*:|"type"\s*:\s*"[a-z_]*error")`)
	todayErrStackRe       = regexp.MustCompile(`(?m)(?:^panic:\s+|goroutine\s+\d+\s+\[|Traceback \(most recent call last\):|^\s*at\s+[A-Za-z0-9_$.<>]+\s+\([^)]+:\d+:\d+\)|^\s*File "[^"]+", line \d+)`)
	todayErrStructLeadRe  = regexp.MustCompile(`(?i)^\s*(?:[⚠■✖✗]\s*)?(?:api\s+error\b|error(?:\s+from\b|\s*[:：])|fatal\s*[:：]|rpc\s+error\b|grpc\s+error\b|request\s+failed\b|api\s+request\s+failed\b|stream\s+error\b|upstream\s+stream\s+error\b|unexpected\s+status\s+\d{3}\b|http(?:\s+error)?\s+(?:401|403|408|429|500|502|503|504|529)\b|status(?:\s+code)?[\s:=]+(?:401|403|408|429|500|502|503|504|529)\b|(?:401|403|408|429|500|502|503|504|529)\s+(?:unauthorized|forbidden|request\s+timeout|too\s+many|internal\s+server|bad\s+gateway|service\s+unavailable|gateway\s+timeout|overloaded)\b|post\s+"https?://|get\s+"https?://|exceeded\s+retry\s+limit\b|请求失败|调用失败|执行失败|触发限流|额度已?(?:用完|耗尽)|配额(?:不足|已?用完|已?耗尽)|登录已?(?:过期|失效)|认证失败|鉴权失败|连接超时|连接被拒绝|网络(?:异常|不可用))`)
	todayErrBareLeadRe    = regexp.MustCompile(`(?i)^\s*(?:[⚠■✖✗]\s*|\[error\]\s*)?(?:context\s+deadline\s+exceeded|deadline[_\s]+exceeded|connection\s+refused|econnrefused|econnreset|etimedout|enotfound|overloaded_error|rate_limit_error|insufficient[_\s-]+quota|quota[_\s-]+(?:exceeded|exhausted|reached)|resource_exhausted|context[_\s-]+(?:length|window)[_\s-]+exceeded|maximum\s+context\s+length|exceeds?\s+(?:the\s+)?context\s+window|(?:input|prompt)\s+is\s+too\s+long|budget[_\s-]+(?:exhausted|exceeded|reached)|上下文(?:长度)?(?:超限|超出|过长)|(?:额度|配额|预算)(?:已?用完|已?用尽|已?耗尽|不足|超限))`)
	todayErrProseEnRe     = regexp.MustCompile(`(?i)^(?:fixed|resolved|reproduced|investigated|diagnosed|handled|mitigated|added|updated|patched|tested|verified|checked|implemented|prevented|avoided|document(?:ed)?|explained|discussed|supported|supports|supporting|enabled|configured|reviewed|summarized|analyzed|audited|rebuilt|recovered|switched|routed|caught|guarded)\b`)
	todayErrProseZhRe     = regexp.MustCompile(`^(?:已?修复|修复了|已?解决|解决了|已?复现|复现了|已?排查|排查了|已?定位|定位到|已?处理|处理了|已?新增|新增了|已?补充|补充了|已?支持|支持了?|已?实现|实现了|已?完善|完善了|已?优化|优化了|已?验证|验证了|已?测试|测试了|已?总结|总结了|已?复盘|复盘了|已?记录|记录了|已?分析|分析了|已?规避|规避了|已?拦截|拦截了|已?恢复|恢复了|已?完成|完成了|关于|针对)`)
	todayErrBudgetRe      = regexp.MustCompile(`(?i)(?:\bbudget[_\s-]+(?:exhausted|exceeded|reached|limit)\b|\bquota[_\s-]+(?:exceeded|exhausted|reached|limit)\b|\binsufficient[_\s-]+quota\b|\bresource_exhausted\b|预算(?:已?用尽|已?耗尽|不足|超限)|配额(?:已?用尽|已?耗尽|不足)|额度(?:已?用完|已?用尽|已?耗尽|不足))`)
	todayErrContextLenRe  = regexp.MustCompile(`(?i)(?:context[_\s-]+(?:length|window)[_\s-]+exceeded|maximum\s+context\s+length|exceeds?\s+(?:the\s+)?context\s+window|(?:input|prompt)\s+is\s+too\s+long|too\s+many\s+tokens|token\s+limit\s+exceeded|上下文(?:长度)?(?:超限|超出|过长))`)
	todayErrOverloadedRe  = regexp.MustCompile(`(?i)(?:\boverloaded(?:_error)?\b|\b529\b|at\s+capacity|server\s+is\s+busy|too\s+busy|(?:模型|服务)(?:暂时)?(?:过载|繁忙))`)
	todayErrRateLimitRe   = regexp.MustCompile(`(?i)(?:\b429\b|rate[_\s-]*limit(?:ed|_error|exceeded|\s+exceeded|\s+reached)?\b|\b(?:rpm|tpm)[_\s-]*exceeded\b|too\s+many\s+(?:active\s+)?requests|retry[- ]after|throttl(?:ed|ing)|请求(?:过于频繁|频率过高)|触发限流|限流)`)
	todayErrAuthRe        = regexp.MustCompile(`(?i)(?:\b401\b|\b403\b|\bunauthori[sz]ed\b|\bunauthenticated\b|\bforbidden\b|\bpermission[_\s-]+denied\b|invalid[_\s-]+api[_\s-]*key|missing[_\s-]+api[_\s-]*key|no\s+api\s+key|authentication\s+(?:failed|required|error|timed?\s*out)|auth[_\s-]+unavailable|token\s+(?:has\s+)?expired|credentials?\s+(?:have\s+|has\s+)?expired|not\s+(?:logged|signed)\s+in|please\s+(?:sign|log)\s+in|login\s+(?:expired|failed|required|timed?\s*out)|未登录|登录(?:已?过期|已?失效|超时)|请重新登录|认证失败|鉴权失败|权限不足|无权限|凭据(?:失效|过期)|api\s*key\s*(?:无效|失效|错误))`)
	todayErrTimeoutRe     = regexp.MustCompile(`(?i)(?:context\s+deadline\s+exceeded|\bdeadline[_\s]+exceeded\b|i/o\s+timeout|tls\s+handshake\s+timeout|gateway[_\s-]+timeout|\b504\b|\b408\b|\betimedout\b|(?:request|connect(?:ion)?|upstream|read|write|command|rpc)\s+timed?\s*out|\brequest\s+timeout\b|\btimed?\s*out\b|(?:请求|响应|连接|执行|等待)超时)`)
	todayErrServerRe      = regexp.MustCompile(`(?i)(?:\b(?:500|502|503)\b|internal\s+server\s+error|bad\s+gateway|service[_\s-]+unavailable|upstream\s+stream\s+error|server[_\s-]+error|temporarily\s+unavailable|服务不可用|网关错误|上游服务异常)`)
	todayErrModelRe       = regexp.MustCompile(`(?i)(?:invalid\s+model|unsupported\s+model|unknown\s+model|model\s+not\s+found|no\s+models?\s+(?:available|configured)|no\s+provider\s+is\s+configured|has\s+no\s+llm\s+config|模型不可用|不支持该模型)`)
	todayErrGenericTechRe = regexp.MustCompile(`(?i)(?:exit\s+status\s+\d+|\berrno\b|\bexception\b|\btraceback\b|\bpanic:|\bgoroutine\b|\brpc\s+error\b|\bapi\s+error\b|\bfatal\s*:|\berror\s*:\s|\bhttp\s+\d{3}\b|status(?:\s+code)?[\s:=]+\d{3})`)
)

func (s *Server) superToday(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.sup == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "super unavailable"})
		return
	}
	now := s.sup.now()
	loc := now.Location()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	todayStr := todayStart.Format("2006-01-02")

	rawDate := strings.TrimSpace(r.URL.Query().Get("date"))
	targetStart := todayStart
	targetStr := todayStr
	if rawDate != "" {
		parsed, err := time.ParseInLocation("2006-01-02", rawDate, loc)
		if err != nil || parsed.Format("2006-01-02") != rawDate {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "date must be YYYY-MM-DD"})
			return
		}
		targetStart = time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, loc)
		targetStr = rawDate
	}

	revBefore := s.computeTodayStateRev(now, todayStart, targetStart, targetStr)
	if body, etag, ok := s.lookupTodayCache(targetStr, revBefore, now); ok {
		writePrecheckedJSONETag(w, r, body, etag)
		return
	}

	view, validUntil, readErr := s.buildTodayViewWithExpiry(r.Context(), now, todayStart, targetStart, targetStr)
	b, err := json.Marshal(view)
	if err != nil {
		writeJSON(w, http.StatusOK, view)
		return
	}
	etag := jsonContentETag(b)
	if readErr == nil && r.Context().Err() == nil {
		revAfter := s.computeTodayStateRev(now, todayStart, targetStart, targetStr)
		if revAfter == revBefore {
			s.storeTodayCache(targetStr, revAfter, b, etag, now, validUntil)
		}
	}
	writePrecheckedJSONETag(w, r, b, etag)
}

func (s *Server) buildTodayView(ctx context.Context, now, todayStart, dayStart time.Time, dateStr string) todayView {
	view, _, _ := s.buildTodayViewWithExpiry(ctx, now, todayStart, dayStart, dateStr)
	return view
}

func (s *Server) buildTodayViewWithExpiry(ctx context.Context, now, todayStart, dayStart time.Time, dateStr string) (todayView, time.Time, error) {
	sp := s.sup
	loc := dayStart.Location()
	dayEnd := dayStart.AddDate(0, 0, 1)
	isToday := dayStart.Equal(todayStart)
	prevDate := dayStart.AddDate(0, 0, -1).Format("2006-01-02")
	nextDate := ""
	if dayStart.Before(todayStart) {
		nextDate = dayEnd.Format("2006-01-02")
	}
	validUntil := todayStart.AddDate(0, 0, 1)

	sp.mu.Lock()
	if sp.st == nil {
		sp.mu.Unlock()
		return todayView{
			Date:            dateStr,
			IsToday:         isToday,
			PrevDate:        prevDate,
			NextDate:        nextDate,
			Recent:          []todayTopicItem{},
			Done:            []todayTopicItem{},
			RemainingTimers: []todayTimerItem{},
			Quiet:           []todayQuietItem{},
		}, validUntil, nil
	}
	st, cached := sp.snapshotMessagesLocked()
	closedTopics := normalizeClosedTopics(sp.st.ClosedTopics)
	topicMeta := normalizeTopicMeta(sp.st.TopicMeta)
	readFloor := effectiveTopicReadFloor(sp.st)
	hasReadState := readFloor > 0 || idNum(sp.st.LastReadEntryID) > 0
	readCursors := cloneStringMap(sp.st.TopicReadCursors)
	workers := make([]*Worker, 0, len(sp.st.Workers))
	for _, wk := range sp.st.Workers {
		if wk != nil {
			workers = append(workers, cloneWorker(wk))
		}
	}
	timers := make([]*Timer, 0, len(sp.st.Timers))
	allTimers := make([]*Timer, 0, len(sp.st.Timers))
	for _, tm := range sp.st.Timers {
		if tm == nil || strings.TrimSpace(tm.For) != "" {
			continue
		}
		if tmThread := strings.TrimSpace(tm.Thread); tmThread != "" && normalizeThreadID(tmThread) != mainThread {
			continue
		}
		cp := &Timer{
			ID:      tm.ID,
			Spec:    tm.Spec,
			Text:    tm.Text,
			For:     tm.For,
			Thread:  tm.Thread,
			NextRun: tm.NextRun,
			Target:  tm.Target,
			Topic:   tm.Topic,
			Owner:   tm.Owner,
			Enabled: tm.Enabled,
			Runs:    cloneTimerRuns(tm.Runs),
		}
		allTimers = append(allTimers, cp)
		if tm.Enabled && !tm.NextRun.IsZero() {
			timers = append(timers, cp)
		}
	}
	builtinTimers := make(map[string]*Timer, len(sp.st.BuiltinTimers))
	for kind, tm := range sp.st.BuiltinTimers {
		if tm == nil {
			continue
		}
		cp := &Timer{
			ID:          tm.ID,
			Builtin:     true,
			Kind:        firstNonEmpty(tm.Kind, kind),
			Text:        tm.Text,
			Spec:        tm.Spec,
			Enabled:     tm.Enabled,
			LastDate:    tm.LastDate,
			LastOutcome: tm.LastOutcome,
			Runs:        cloneTimerRuns(tm.Runs),
		}
		if tm.LastRun != nil {
			lr := *tm.LastRun
			cp.LastRun = &lr
		}
		builtinTimers[kind] = cp
	}
	var activeRouterErr *RouterErrorView
	if sp.routerErr != nil {
		cp := *sp.routerErr
		activeRouterErr = &cp
	}
	rdb := sp.readDB()
	sp.mu.Unlock()

	bs, readErr := collectTodayBuckets(ctx, now, dayStart, dayEnd, loc, isToday, st, cached, rdb, closedTopics, topicMeta, workers)
	recent, done, quietFromEvents, totalArtifacts := buildTodayTopicSections(s, bs, now, dayStart, dayEnd, loc, isToday, closedTopics, topicMeta, readFloor, hasReadState, readCursors, activeRouterErr)
	remainingTimers, quiet, stats := buildTodayScheduleAndQuiet(now, dayStart, dayEnd, dateStr, loc, isToday, timers, allTimers, builtinTimers, bs.knownRootByTopic, quietFromEvents, recent, done, totalArtifacts, len(bs.pendingItems), bs.activeWorkerCount)

	if isToday {
		validUntil = minExpiryTime(validUntil, dayEnd, now)
		for _, tm := range remainingTimers {
			validUntil = minExpiryTime(validUntil, tm.NextRun, now)
		}
		for _, p := range bs.pendingItems {
			if !p.At.IsZero() {
				validUntil = minExpiryTime(validUntil, p.At.Add(pendingMaxAge), now)
			}
		}
		for _, it := range recent {
			if it.Unread && !it.LatestAt.IsZero() {
				validUntil = minExpiryTime(validUntil, it.LatestAt.Add(topicReadCursorMaxAge), now)
			}
		}
	}

	return todayView{
		Date:            dateStr,
		IsToday:         isToday,
		PrevDate:        prevDate,
		NextDate:        nextDate,
		Recent:          recent,
		Done:            done,
		RemainingTimers: remainingTimers,
		Quiet:           quiet,
		Stats:           stats,
	}, validUntil, readErr
}
