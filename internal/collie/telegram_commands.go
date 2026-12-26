package collie

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	telegramSetupAPITimeout       = 15 * time.Second
	telegramCommandActionTimeout  = 15 * time.Second
	telegramQuotaColdWaitTimeout  = 4 * time.Second
	telegramRouterErrCooldown     = 30 * time.Second
	telegramStatusWorkerPreview   = 8
	telegramTopicsDefaultLimit    = 10
	telegramPairAddressPreviewMax = 3
)

type telegramBotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

func telegramMenuCommands() []telegramBotCommand {
	return []telegramBotCommand{
		{Command: "status", Description: "查看节点、任务与待处理状态"},
		{Command: "pending", Description: "查看待拍板选项与确认项"},
		{Command: "topics", Description: "查看最近活跃话题"},
		{Command: "quota", Description: "查看当前模型与引擎额度"},
		{Command: "pair", Description: "生成 10 分钟设备配对码与链接"},
		{Command: "restart", Description: "安全重启卡死的 Collie 会话"},
		{Command: "stop", Description: "停止运行中的任务（/stop <名>）"},
		{Command: "help", Description: "查看快捷指令说明"},
	}
}

func (t *TelegramAdapter) deleteWebhook(ctx context.Context, client *http.Client, token string, dropPending bool) error {
	cctx, cancel := context.WithTimeout(ctx, telegramSetupAPITimeout)
	defer cancel()
	_, err := t.callAPI(cctx, client, token, "deleteWebhook", map[string]any{
		"drop_pending_updates": dropPending,
	})
	return err
}

func (t *TelegramAdapter) setMyCommands(ctx context.Context, client *http.Client, token string, cmds []telegramBotCommand) error {
	cctx, cancel := context.WithTimeout(ctx, telegramSetupAPITimeout)
	defer cancel()
	_, err := t.callAPI(cctx, client, token, "setMyCommands", map[string]any{
		"commands": cmds,
	})
	return err
}

// prepareBidirectionalPolling runs before the getUpdates long-polling loop:
// 1) deleteWebhook(drop_pending_updates=false) to clear any stale webhook that
//    would otherwise cause 409 Conflict during polling;
// 2) setMyCommands to register Collie's 8 built-in Chinese menu commands.
// Auth failures (401) abort immediately; other transient/API errors are logged
// with secrets scrubbed so polling can still start.
func (t *TelegramAdapter) prepareBidirectionalPolling(ctx context.Context, client *http.Client, token string) error {
	if err := t.deleteWebhook(ctx, client, token, false); err != nil {
		var tgErr *telegramHTTPError
		if errors.As(err, &tgErr) && tgErr.isAuthError() {
			return fmt.Errorf("%w: Bot Token 无效或已被吊销", ErrAuthFailed)
		}
		log.Printf("telegram deleteWebhook: %s", scrubTelegramSecrets(err.Error(), token))
	}
	if err := t.setMyCommands(ctx, client, token, telegramMenuCommands()); err != nil {
		var tgErr *telegramHTTPError
		if errors.As(err, &tgErr) && tgErr.isAuthError() {
			return fmt.Errorf("%w: Bot Token 无效或已被吊销", ErrAuthFailed)
		}
		log.Printf("telegram setMyCommands: %s", scrubTelegramSecrets(err.Error(), token))
	}
	return nil
}

// parseTelegramCommand parses a Telegram slash command (including
// "/cmd@BotUsername" and optional arguments). If the command explicitly targets
// another bot username (when selfBotUsername is known), it returns ok=false.
func parseTelegramCommand(text, selfBotUsername string) (cmd, args string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	head := trimmed
	if idx := strings.IndexAny(trimmed, " \t\r\n"); idx >= 0 {
		head = trimmed[:idx]
		args = strings.TrimSpace(trimmed[idx+1:])
	}
	head = strings.TrimPrefix(head, "/")
	if head == "" {
		return "", "", false
	}
	name, mention, hasMention := strings.Cut(head, "@")
	if name == "" {
		return "", "", false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return "", "", false
		}
	}
	if hasMention {
		mention = strings.TrimSpace(mention)
		self := strings.TrimPrefix(strings.TrimSpace(selfBotUsername), "@")
		if mention != "" && self != "" && !strings.EqualFold(mention, self) {
			return "", "", false
		}
	}
	return strings.ToLower(name), args, true
}

func (t *TelegramAdapter) selfBotUsername(tc TelegramConfig) string {
	t.mu.RLock()
	user := t.botUsername
	t.mu.RUnlock()
	if user == "" {
		user = tc.BotUsername
	}
	return strings.TrimPrefix(strings.TrimSpace(user), "@")
}

// tryHandleCommand intercepts Collie's built-in Telegram commands locally
// (zero LLM token cost, usable even when quota is exhausted or Router is stuck).
// Unknown slash commands return false and continue through the normal chat flow.
func (t *TelegramAdapter) tryHandleCommand(ctx context.Context, client *http.Client, token string, tc TelegramConfig, text string) bool {
	cmd, args, ok := parseTelegramCommand(text, t.selfBotUsername(tc))
	if !ok {
		return false
	}
	var htmlText, plainText string
	now := t.now()
	switch cmd {
	case "start":
		htmlText, plainText = t.handleStartCommand()
	case "help":
		htmlText, plainText = t.handleHelpCommand()
	case "status":
		htmlText, plainText = t.handleStatusCommand(now)
	case "pending":
		htmlText, plainText = t.handlePendingCommand(now)
	case "topics":
		htmlText, plainText = t.handleTopicsCommand(ctx, now)
	case "quota":
		htmlText, plainText = t.handleQuotaCommand(ctx, now)
	case "pair":
		htmlText, plainText = t.handlePairCommand(now)
	case "restart":
		htmlText, plainText = t.handleRestartCommand(ctx)
	case "stop":
		htmlText, plainText = t.handleStopCommand(ctx, args)
	default:
		return false
	}
	if strings.TrimSpace(plainText) == "" {
		return true
	}
	t.sendCommandReply(ctx, client, token, tc, htmlText, plainText)
	if t.mgr != nil {
		t.mgr.recordActivity(telegramKind)
	}
	return true
}

func (t *TelegramAdapter) sendCommandReply(ctx context.Context, client *http.Client, token string, tc TelegramConfig, htmlText, plainText string) {
	parts := splitTextByRunes(plainText, telegramMaxMessageRunes)
	if len(parts) == 0 {
		return
	}
	if len(parts) == 1 && strings.TrimSpace(htmlText) != "" {
		if _, err := t.sendMessageWithRetry(ctx, client, token, tc, htmlText, parts[0]); err != nil {
			log.Printf("telegram command reply: %s", scrubTelegramSecrets(err.Error(), token))
		}
		return
	}
	total := len(parts)
	for i, part := range parts {
		if i > 0 && t.chunkSpacing > 0 {
			if err := t.sleep(ctx, t.chunkSpacing); err != nil {
				return
			}
		}
		p := part
		h := html.EscapeString(part)
		if total > 1 {
			prefix := fmt.Sprintf("(%d/%d)\n", i+1, total)
			p = prefix + part
			h = "<i>" + html.EscapeString(fmt.Sprintf("(%d/%d)", i+1, total)) + "</i>\n" + h
		}
		if _, err := t.sendMessageWithRetry(ctx, client, token, tc, h, p); err != nil {
			log.Printf("telegram command reply: %s", scrubTelegramSecrets(err.Error(), token))
			return
		}
	}
}

func (t *TelegramAdapter) handleStartCommand() (string, string) {
	plain := strings.Join([]string{
		"你好，我是 Collie。",
		"直接发消息即可沟通或派活；遇到选项直接回复序号（如 1 / 2）即可拍板。",
		"",
		"快捷指令（秒回、不消耗模型额度）：",
		"/status  查看在线节点、任务与待处理",
		"/pending 查看待拍板选项与确认项",
		"/topics  查看最近活跃话题",
		"/quota   查看当前模型与引擎额度",
		"/pair    生成 10 分钟设备配对码与链接",
		"/restart 安全重启卡死的 Collie 会话",
		"/stop    停止运行中任务（/stop <任务名>）",
		"/help    查看完整指令说明",
	}, "\n")
	return html.EscapeString(plain), plain
}

func (t *TelegramAdapter) handleHelpCommand() (string, string) {
	lines := []string{
		"Collie 快捷指令：",
		"/status  — 在线节点、运行中任务、定时任务与待处理数",
		"/pending — 查看未处理的选项/确认卡片（可直接回 1/2 拍板）",
		"/topics  — 查看最近活跃话题与更新时间",
		"/quota   — 当前 Router 模型与已安装引擎订阅额度",
		"/pair    — 生成 10 分钟单次配对码与配对链接",
		"/restart — 安全关闭并重启当前卡死的 Collie 会话",
		"/stop    — 查看运行中任务，或 /stop <任务名> 精确停止",
		"/help    — 显示本帮助信息",
		"",
		"日常使用：直接发文字即可与 Collie 对话，遇到选项卡片回序号即可。",
	}
	plain := strings.Join(lines, "\n")
	return html.EscapeString(plain), plain
}

func isTelegramRunningWorker(w *Worker) bool {
	if w == nil || w.Ended || w.Stopped || w.Hibernating {
		return false
	}
	switch w.Status {
	case workerStatusGone, workerStatusFailed, "stopped":
		return false
	default:
		return true
	}
}

func workerStatusLabelZh(status string) string {
	switch status {
	case workerStatusStarting:
		return "启动中"
	case workerStatusWorking:
		return "运行中"
	case workerStatusBlocked:
		return "等你确认"
	case workerStatusWaiting:
		return "等待中"
	case workerStatusRetrying:
		return "重试中"
	case workerStatusIdle:
		return "空闲"
	case workerStatusDone:
		return "待命"
	case workerStatusError:
		return "异常"
	default:
		if status == "" {
			return "运行中"
		}
		return status
	}
}

func (t *TelegramAdapter) handleStatusCommand(now time.Time) (string, string) {
	if t.sp == nil {
		msg := "当前未连接到 Collie 运行态。"
		return html.EscapeString(msg), msg
	}
	sp := t.sp

	// Read nodes from herdr (fast in-memory snapshot).
	var onlineNodes []string
	totalNodes := 0
	if sp.s != nil && sp.s.herdr != nil {
		machines := sp.s.herdr.Machines()
		totalNodes = len(machines)
		for _, m := range machines {
			if m.Local || m.Online {
				name := quotaMachineDisplayName(m)
				if m.Local {
					name += "（本机）"
				}
				onlineNodes = append(onlineNodes, name)
			}
		}
	}

	sp.mu.Lock()
	var (
		routerLabel string
		routerState string
		activeWks   []*Worker
		activeTimer int
		nextTimer   *Timer
		pendingCnt  int
		queuedCnt   int
	)
	if sp.st != nil {
		eff := sp.effectiveRouterSettingsLocked()
		routerLabel = sp.formatRouterTargetLabel(eff.RouterKind, eff.RouterModel)
		switch {
		case sp.st.Settings.Paused:
			routerState = "已暂停"
		case sp.routerErr != nil:
			routerState = "异常（可 /restart 自救）"
		case sp.routerRetrying:
			routerState = "重试中"
		case sp.routerLaunching:
			routerState = "启动中"
		case !sp.routerAskedAt.IsZero():
			routerState = "处理中"
		default:
			routerState = "正常"
		}
		for _, w := range sp.st.Workers {
			if isTelegramRunningWorker(w) {
				activeWks = append(activeWks, cloneWorker(w))
			}
		}
		for _, tm := range sp.st.Timers {
			if tm != nil && tm.Enabled {
				activeTimer++
				if !tm.NextRun.IsZero() && tm.NextRun.After(now) {
					if nextTimer == nil || tm.NextRun.Before(nextTimer.NextRun) {
						cp := *tm
						nextTimer = &cp
					}
				}
			}
		}
		pendingCnt = len(sp.pendingLocked(now))
		for _, tr := range sp.st.Triggers {
			if tr != nil && tr.Status == "queued" {
				queuedCnt++
			}
		}
	}
	sp.mu.Unlock()

	sort.Slice(activeWks, func(i, j int) bool {
		if !activeWks[i].CreatedAt.Equal(activeWks[j].CreatedAt) {
			return activeWks[i].CreatedAt.After(activeWks[j].CreatedAt)
		}
		return activeWks[i].Name < activeWks[j].Name
	})

	var lines []string
	lines = append(lines, "Collie 状态概览")
	if routerLabel != "" {
		rLine := fmt.Sprintf("Router：%s（%s）", routerLabel, routerState)
		if queuedCnt > 0 {
			rLine += fmt.Sprintf(" · 排队 %d", queuedCnt)
		}
		lines = append(lines, rLine)
	}
	if totalNodes > 0 {
		lines = append(lines, fmt.Sprintf("在线节点：%d/%d（%s）", len(onlineNodes), totalNodes, strings.Join(onlineNodes, "、")))
	} else {
		lines = append(lines, "在线节点：1（本机）")
	}

	if len(activeWks) == 0 {
		lines = append(lines, "运行中任务：0")
	} else {
		lines = append(lines, fmt.Sprintf("运行中任务：%d", len(activeWks)))
		limit := min(len(activeWks), telegramStatusWorkerPreview)
		for i := 0; i < limit; i++ {
			w := activeWks[i]
			detail := workerStatusLabelZh(w.Status)
			if lbl := cleanWorkerLabel(w.Label); isReadableWorkerLabel(lbl, w.Name) {
				detail += " · " + clip(lbl, 36)
			}
			if strings.TrimSpace(w.Machine) != "" {
				detail += " @" + w.Machine
			}
			lines = append(lines, fmt.Sprintf("  - %s（%s）", w.Name, detail))
		}
		if len(activeWks) > limit {
			lines = append(lines, fmt.Sprintf("  …其余 %d 个未展开", len(activeWks)-limit))
		}
	}

	timerLine := fmt.Sprintf("活跃定时任务：%d", activeTimer)
	if nextTimer != nil {
		timerLine += fmt.Sprintf("（下次 %s · %s）", formatTelegramShortTime(nextTimer.NextRun, now), clip(firstLine(nextTimer.Text), 28))
	}
	lines = append(lines, timerLine)

	pendingLine := fmt.Sprintf("待处理项：%d", pendingCnt)
	if pendingCnt > 0 {
		pendingLine += "（发 /pending 查看并回序号拍板）"
	}
	lines = append(lines, pendingLine)

	plain := strings.Join(lines, "\n")
	return html.EscapeString(plain), plain
}

func (t *TelegramAdapter) handlePendingCommand(now time.Time) (string, string) {
	if t.sp == nil {
		msg := "当前未连接到 Collie 运行态。"
		return html.EscapeString(msg), msg
	}
	t.sp.mu.Lock()
	var pending []PendingItem
	if t.sp.st != nil {
		pending = t.sp.pendingLocked(now)
	}
	t.sp.mu.Unlock()

	if len(pending) == 0 {
		msg := "当前没有待处理的选项或确认项。"
		return html.EscapeString(msg), msg
	}

	// Identify the exact latest --opt card that numeric replies (1/2/...) pick.
	var latestOptID string
	var latestOptAt time.Time
	for _, p := range pending {
		if len(cleanOptions(p.Options)) == 0 {
			continue
		}
		if latestOptID == "" || !p.At.Before(latestOptAt) {
			latestOptID = p.ID
			latestOptAt = p.At
		}
	}

	// Show newest first so the active quick-pick item is at the top.
	ordered := slices.Clone(pending)
	sort.Slice(ordered, func(i, j int) bool {
		if !ordered[i].At.Equal(ordered[j].At) {
			return ordered[i].At.After(ordered[j].At)
		}
		return ordered[i].ID > ordered[j].ID
	})

	var lines []string
	lines = append(lines, fmt.Sprintf("待处理项（%d）：", len(ordered)))
	for idx, p := range ordered {
		opts := cleanOptions(p.Options)
		tag := "[待确认]"
		if len(opts) > 0 {
			if p.ID == latestOptID {
				tag = "[选项 · 可直接回序号]"
			} else {
				tag = "[选项]"
			}
		}
		header := fmt.Sprintf("\n#%d %s", idx+1, tag)
		if tp := cleanTopic(p.Topic); tp != "" {
			header += " " + tp
		}
		if !p.At.IsZero() {
			header += " · " + formatTelegramShortTime(p.At, now)
		}
		lines = append(lines, header)
		if summary := strings.TrimSpace(p.Summary); summary != "" {
			lines = append(lines, clip(summary, 180))
		}
		if len(opts) > 0 {
			for oi, opt := range opts {
				lines = append(lines, fmt.Sprintf("  %d. %s", oi+1, opt))
			}
		}
	}
	if latestOptID != "" {
		lines = append(lines, "\n直接回复序号（如 1 / 2）即可拍板最新选项卡片。")
	} else {
		lines = append(lines, "\n直接回复消息即可处理上述确认项。")
	}

	plain := strings.Join(lines, "\n")
	return html.EscapeString(plain), plain
}

func (t *TelegramAdapter) handleTopicsCommand(ctx context.Context, now time.Time) (string, string) {
	if t.sp == nil {
		msg := "当前未连接到 Collie 运行态。"
		return html.EscapeString(msg), msg
	}
	var topics []topicSummary
	if t.sp.db != nil {
		var err error
		topics, err = t.sp.listTopics(ctx, telegramTopicsDefaultLimit)
		if err != nil {
			msg := "读取话题列表失败：" + oneLine(err.Error())
			return html.EscapeString(msg), msg
		}
	} else {
		topics = listTopicsInMemory(t.sp, telegramTopicsDefaultLimit)
	}

	if len(topics) == 0 {
		msg := "暂无活跃话题。"
		return html.EscapeString(msg), msg
	}

	var lines []string
	lines = append(lines, fmt.Sprintf("最近活跃话题（%d）：", len(topics)))
	for i, tp := range topics {
		prefix := fmt.Sprintf("%d. ", i+1)
		if tp.Pinned {
			prefix += "[置顶] "
		}
		timeStr := "未知时间"
		if tp.LastAt != nil && !tp.LastAt.IsZero() {
			timeStr = formatTelegramShortTime(*tp.LastAt, now)
		}
		meta := []string{timeStr}
		if tp.Entries > 0 {
			meta = append(meta, fmt.Sprintf("%d 条", tp.Entries))
		}
		if tp.Workers > 0 {
			meta = append(meta, fmt.Sprintf("%d 任务", tp.Workers))
		}
		lines = append(lines, fmt.Sprintf("%s%s（%s）", prefix, tp.Topic, strings.Join(meta, " · ")))
	}
	plain := strings.Join(lines, "\n")
	return html.EscapeString(plain), plain
}

func listTopicsInMemory(sp *Super, limit int) []topicSummary {
	if sp == nil {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return nil
	}
	inv := sp.topicInventoryLocked(false)
	byTopic := map[string]*topicSummary{}
	get := func(tp string, at time.Time) *topicSummary {
		tp = cleanTopic(tp)
		if tp == "" {
			return nil
		}
		row := byTopic[tp]
		if row == nil {
			row = &topicSummary{Topic: tp}
			byTopic[tp] = row
		}
		if !at.IsZero() && (row.LastAt == nil || at.After(*row.LastAt)) {
			ts := at.UTC()
			row.LastAt = &ts
		}
		return row
	}
	for _, it := range inv.entries {
		if row := get(it.topic, it.at); row != nil {
			row.Entries++
		}
	}
	for _, it := range inv.workers {
		if row := get(it.topic, it.at); row != nil {
			row.Workers++
		}
	}
	for _, it := range inv.timers {
		if row := get(it.topic, it.at); row != nil {
			row.Timers++
		}
	}
	pins := normalizePinnedTopics(inv.pins)
	for _, pin := range pins {
		if row := get(pin, time.Time{}); row != nil {
			row.Pinned = true
		}
	}
	out := make([]topicSummary, 0, len(byTopic))
	for _, row := range byTopic {
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.LastAt != nil && b.LastAt != nil && !a.LastAt.Equal(*b.LastAt) {
			return a.LastAt.After(*b.LastAt)
		}
		if (a.LastAt == nil) != (b.LastAt == nil) {
			return a.LastAt != nil
		}
		return a.Topic < b.Topic
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (t *TelegramAdapter) fetchQuotaSnapshot(ctx context.Context) (QuotaSnapshot, bool) {
	if t.quotaFn != nil {
		return t.quotaFn(ctx), true
	}
	if t.sp == nil || t.sp.s == nil {
		return QuotaSnapshot{}, false
	}
	qm := t.sp.s.quotaMgr()
	if qm == nil {
		return QuotaSnapshot{}, false
	}
	snap := qm.Get(ctx, false)
	if len(snap.Agents) == 0 && snap.Refreshing {
		qctx, cancel := context.WithTimeout(ctx, telegramQuotaColdWaitTimeout)
		defer cancel()
		snap = qm.Get(qctx, true)
	}
	return snap, true
}

func (t *TelegramAdapter) handleQuotaCommand(ctx context.Context, now time.Time) (string, string) {
	if t.sp == nil {
		msg := "当前未连接到 Collie 运行态。"
		return html.EscapeString(msg), msg
	}
	sp := t.sp

	sp.mu.Lock()
	var (
		curLabel     string
		primaryLabel string
		fallbackOn   bool
		routerErrMsg string
	)
	if sp.st != nil {
		eff := sp.effectiveRouterSettingsLocked()
		curLabel = sp.formatRouterTargetLabel(eff.RouterKind, eff.RouterModel)
		if eff.RouterEffort != "" {
			curLabel += " (" + eff.RouterEffort + ")"
		}
		if fb := sp.routerFallbackLocked(); fb != nil && fb.Active {
			fallbackOn = true
			primaryLabel = sp.formatRouterTargetLabel(sp.st.Settings.RouterKind, sp.st.Settings.RouterModel)
		}
		if sp.routerErr != nil {
			routerErrMsg = firstNonEmpty(sp.routerErr.Reason, sp.routerErr.Detail, sp.routerErr.Code)
		}
	}
	sp.mu.Unlock()

	var lines []string
	lines = append(lines, "模型与订阅额度")
	if curLabel != "" {
		rLine := "当前 Router：" + curLabel
		if fallbackOn && primaryLabel != "" {
			rLine += fmt.Sprintf("（备用中，主模型：%s）", primaryLabel)
		}
		lines = append(lines, rLine)
	}
	if routerErrMsg != "" {
		lines = append(lines, "Router 状态："+clip(oneLine(routerErrMsg), 100))
	}

	snap, ok := t.fetchQuotaSnapshot(ctx)
	if !ok {
		lines = append(lines, "\n未获取到本机引擎额度管理器。")
		plain := strings.Join(lines, "\n")
		return html.EscapeString(plain), plain
	}
	if len(snap.Agents) == 0 {
		if snap.Refreshing {
			lines = append(lines, "\n引擎额度正在后台刷新，请几秒后再发 /quota。")
		} else {
			lines = append(lines, "\n暂未检测到可查询订阅额度的本地引擎。")
		}
		plain := strings.Join(lines, "\n")
		return html.EscapeString(plain), plain
	}

	lines = append(lines, "")
	for _, ag := range snap.Agents {
		title := orStr(strings.TrimSpace(ag.Name), strings.TrimSpace(ag.Kind))
		var meta []string
		if ag.Plan != "" {
			meta = append(meta, ag.Plan)
		}
		switch ag.Status {
		case "error":
			meta = append(meta, "异常")
		case "degraded":
			meta = append(meta, "降级")
		case "optin":
			meta = append(meta, "需授权")
		case "external":
			meta = append(meta, "外部查看")
		}
		if ag.Stale {
			meta = append(meta, "缓存")
		}
		hdr := "• " + title
		if len(meta) > 0 {
			hdr += " [" + strings.Join(meta, " · ") + "]"
		}
		lines = append(lines, hdr)

		winCount := 0
		for _, pool := range ag.Pools {
			groupPrefix := ""
			if strings.TrimSpace(pool.Group) != "" {
				groupPrefix = strings.TrimSpace(pool.Group) + " · "
			}
			for _, w := range pool.Windows {
				winCount++
				wLabel := orStr(strings.TrimSpace(w.Label), strings.TrimSpace(w.ID))
				line := fmt.Sprintf("  - %s%s：剩余 %d%%", groupPrefix, wLabel, w.RemainingPct)
				if w.Over || w.RemainingPct <= 0 {
					line += " [已用尽]"
				}
				if w.ResetsAt != nil && strings.TrimSpace(*w.ResetsAt) != "" {
					line += "（重置 " + formatTelegramResetTime(*w.ResetsAt, now) + "）"
				}
				lines = append(lines, line)
			}
		}
		if winCount == 0 {
			if note := oneLine(ag.Note); note != "" {
				lines = append(lines, "  - "+clip(note, 100))
			} else if ag.LinkURL != "" {
				lines = append(lines, "  - 请在控制台查看订阅用量")
			}
		}
	}
	if snap.TokenUsage != nil && (snap.TokenUsage.TodayTokens > 0 || snap.TokenUsage.WeekTokens > 0) {
		lines = append(lines, fmt.Sprintf("\n本地 Token 统计：今日 %s · 本周 %s",
			formatCompactTokenCount(snap.TokenUsage.TodayTokens),
			formatCompactTokenCount(snap.TokenUsage.WeekTokens),
		))
	}
	if snap.Refreshing {
		lines = append(lines, "（正在后台刷新最新额度）")
	}

	plain := strings.Join(lines, "\n")
	return html.EscapeString(plain), plain
}

func (t *TelegramAdapter) handlePairCommand(now time.Time) (string, string) {
	if t.sp == nil || t.sp.s == nil || t.sp.s.auths == nil {
		msg := "当前 Hub 未启用设备配对服务。"
		return html.EscapeString(msg), msg
	}
	s := t.sp.s
	code, exp := s.auths.newCode("browser")

	addrs := s.addresses(nil)
	t.sp.mu.Lock()
	seenURL := t.sp.seenURL
	t.sp.mu.Unlock()
	if norm, ok := externalWebBaseURL(seenURL, false); ok && !slices.Contains(addrs, norm) {
		addrs = append([]string{norm}, addrs...)
	}

	var plainLines, htmlLines []string
	expStr := exp.In(now.Location()).Format("15:04")
	plainLines = append(plainLines,
		"设备配对码（10 分钟内有效，单次使用，截至 "+expStr+"）",
		"配对码："+code,
	)
	htmlLines = append(htmlLines,
		html.EscapeString("设备配对码（10 分钟内有效，单次使用，截至 "+expStr+"）"),
		"配对码：<code>"+html.EscapeString(code)+"</code>",
	)

	if len(addrs) > 0 {
		limit := min(len(addrs), telegramPairAddressPreviewMax)
		for i := 0; i < limit; i++ {
			u := pairURL(addrs[i], code)
			label := "配对链接："
			if i > 0 {
				label = "备用链接："
			}
			plainLines = append(plainLines, label+u)
			htmlLines = append(htmlLines, html.EscapeString(label)+html.EscapeString(u))
		}
	} else {
		plainLines = append(plainLines, "（未检测到外部访问地址，请在浏览器配对页手动输入配对码）")
		htmlLines = append(htmlLines, html.EscapeString("（未检测到外部访问地址，请在浏览器配对页手动输入配对码）"))
	}
	plainLines = append(plainLines, "提示：打开链接即可完成配对，不会暴露永久令牌。")
	htmlLines = append(htmlLines, html.EscapeString("提示：打开链接即可完成配对，不会暴露永久令牌。"))
	return strings.Join(htmlLines, "\n"), strings.Join(plainLines, "\n")
}

func (t *TelegramAdapter) handleRestartCommand(ctx context.Context) (string, string) {
	if t.sp == nil {
		msg := "当前未连接到 Collie 运行态。"
		return html.EscapeString(msg), msg
	}
	t.sp.mu.Lock()
	updating := t.sp.hubUpdating
	var routerLabel string
	if t.sp.st != nil {
		eff := t.sp.effectiveRouterSettingsLocked()
		routerLabel = t.sp.formatRouterTargetLabel(eff.RouterKind, eff.RouterModel)
	}
	t.sp.mu.Unlock()
	if updating {
		msg := "Hub 正在更新切换中，请稍后再试 /restart。"
		return html.EscapeString(msg), msg
	}

	rctx, cancel := context.WithTimeout(ctx, telegramCommandActionTimeout)
	defer cancel()
	var err error
	if t.restartRouterFn != nil {
		err = t.restartRouterFn(rctx)
	} else {
		err = t.sp.RestartRouter(rctx)
	}
	t.resetRouterFailureThrottle()
	if err != nil {
		msg := "重启 Collie 会话失败：" + oneLine(err.Error())
		return html.EscapeString(msg), msg
	}
	msg := "已安全关闭旧的 Collie 会话并正在拉起新会话，请稍候几秒后继续发消息。"
	if routerLabel != "" {
		msg = fmt.Sprintf("已安全关闭旧的 Collie 会话并正在拉起新会话（%s），请稍候几秒后继续发消息。", routerLabel)
	}
	return html.EscapeString(msg), msg
}

func (t *TelegramAdapter) handleStopCommand(ctx context.Context, args string) (string, string) {
	if t.sp == nil {
		msg := "当前未连接到 Collie 运行态。"
		return html.EscapeString(msg), msg
	}
	target := strings.TrimSpace(args)

	t.sp.mu.Lock()
	var (
		running []*Worker
		matched *Worker
	)
	if t.sp.st != nil {
		for _, w := range t.sp.st.Workers {
			if w == nil {
				continue
			}
			if isTelegramRunningWorker(w) {
				running = append(running, cloneWorker(w))
			}
			if target != "" {
				if w.Name == target {
					matched = cloneWorker(w)
				} else if matched == nil && strings.EqualFold(w.Name, target) {
					matched = cloneWorker(w)
				}
			}
		}
	}
	t.sp.mu.Unlock()

	sort.Slice(running, func(i, j int) bool {
		if !running[i].CreatedAt.Equal(running[j].CreatedAt) {
			return running[i].CreatedAt.After(running[j].CreatedAt)
		}
		return running[i].Name < running[j].Name
	})

	if target == "" {
		if len(running) == 0 {
			msg := "当前没有运行中的任务。"
			return html.EscapeString(msg), msg
		}
		var lines []string
		lines = append(lines, fmt.Sprintf("当前运行中的任务（%d）：", len(running)))
		for _, w := range running {
			detail := workerStatusLabelZh(w.Status)
			if lbl := cleanWorkerLabel(w.Label); isReadableWorkerLabel(lbl, w.Name) {
				detail += " · " + clip(lbl, 36)
			}
			lines = append(lines, fmt.Sprintf("- %s（%s）", w.Name, detail))
		}
		lines = append(lines, "\n请发送 /stop <任务名> 精确停止指定任务。")
		plain := strings.Join(lines, "\n")
		return html.EscapeString(plain), plain
	}

	if matched == nil {
		var lines []string
		lines = append(lines, fmt.Sprintf("未找到名为「%s」的任务。", target))
		if len(running) > 0 {
			names := make([]string, 0, len(running))
			for _, w := range running {
				names = append(names, w.Name)
			}
			lines = append(lines, "当前运行中任务："+strings.Join(names, "、"))
			lines = append(lines, "请使用 /stop <任务名> 精确停止。")
		} else {
			lines = append(lines, "当前没有运行中的任务。")
		}
		plain := strings.Join(lines, "\n")
		return html.EscapeString(plain), plain
	}

	if !isTelegramRunningWorker(matched) {
		msg := fmt.Sprintf("任务 %s 已结束或已停止。", matched.Name)
		return html.EscapeString(msg), msg
	}

	sctx, cancel := context.WithTimeout(ctx, telegramCommandActionTimeout)
	defer cancel()
	var (
		code int
		res  map[string]any
	)
	if t.stopWorkerFn != nil {
		code, res = t.stopWorkerFn(sctx, matched.Name)
	} else if t.sp.s != nil {
		code, res = t.sp.s.stopWorker(sctx, matched.Name, false)
	} else {
		msg := "当前 Hub 运行态未就绪，无法停止任务。"
		return html.EscapeString(msg), msg
	}
	if code >= 200 && code < 300 {
		msg := fmt.Sprintf("已停止任务：%s", matched.Name)
		return html.EscapeString(msg), msg
	}
	errStr, _ := res["error"].(string)
	if errStr == "" {
		errStr = fmt.Sprintf("HTTP %d", code)
	}
	msg := fmt.Sprintf("停止任务 %s 失败：%s", matched.Name, oneLine(errStr))
	return html.EscapeString(msg), msg
}

func (t *TelegramAdapter) resetRouterFailureThrottle() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.lastRouterErrAt = time.Time{}
	t.lastRouterErrText = ""
	t.mu.Unlock()
}

// NotifyRouterFailure sends a concise fallback alert back to Telegram when a
// Router turn triggered by a Telegram message crashes or exhausts retries,
// guiding the user to self-rescue with /restart instead of leaving silence.
func (t *TelegramAdapter) NotifyRouterFailure(ctx context.Context, entryID, summary string) error {
	if t == nil || t.mgr == nil {
		return nil
	}
	defer t.StopTyping()
	if !t.CanInstantSend() {
		return nil
	}
	now := t.now()
	if entryID != "" && len(t.dedup.filter([]notice{{entryID: entryID}}, now)) == 0 {
		return nil
	}
	cleanSummary := clip(oneLine(summary), 220)
	var plain string
	if cleanSummary != "" {
		plain = fmt.Sprintf("Collie 异常，暂时无法回复：%s\n可发送 /restart 重启 Collie 会话自救，或发送 /quota 查看额度。", cleanSummary)
	} else {
		plain = "Collie 会话异常中断，未能回复刚才的消息。\n可发送 /restart 重启 Collie 会话自救。"
	}

	t.mu.Lock()
	if !t.lastRouterErrAt.IsZero() && now.Sub(t.lastRouterErrAt) < telegramRouterErrCooldown && t.lastRouterErrText == plain {
		t.mu.Unlock()
		return nil
	}
	t.lastRouterErrAt = now
	t.lastRouterErrText = plain
	t.mu.Unlock()

	snap := t.mgr.ConfigSnapshot(telegramKind)
	tc := parseTelegramConfig(snap.Config)
	token := strings.TrimSpace(snap.Secrets["bot_token"])
	proxyURL, err := t.effectiveProxyURL(tc, snap.Secrets)
	if err != nil {
		return err
	}
	client, err := t.buildHTTPClient(proxyURL, false)
	if err != nil {
		return err
	}
	if _, err := t.sendMessageWithRetry(ctx, client, token, tc, html.EscapeString(plain), plain); err != nil {
		if errors.Is(err, ErrAuthFailed) {
			t.mgr.reportHealthError(telegramKind, cleanAuthError(err))
		}
		return err
	}
	if entryID != "" {
		t.dedup.markSent([]notice{{entryID: entryID}}, now)
	}
	return nil
}

func (sp *Super) isTelegramChatTriggerLocked(t *Trigger) bool {
	if sp == nil || t == nil || t.Source != "chat" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(t.Channel), telegramKind) ||
		strings.EqualFold(strings.TrimSpace(t.From), telegramKind) {
		return true
	}
	if eid := chatTriggerEntryID(t); eid != "" {
		if e := sp.findEntryLocked(eid); e != nil && strings.EqualFold(strings.TrimSpace(e.Channel), telegramKind) {
			return true
		}
	}
	return false
}

func (sp *Super) triggersIncludeTelegramLocked(ids []string) bool {
	if sp == nil || sp.st == nil || len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if sp.isTelegramChatTriggerLocked(sp.findTriggerLocked(id)) {
			return true
		}
	}
	return false
}

func (sp *Super) hasQueuedTelegramChatTriggerLocked() bool {
	if sp == nil || sp.st == nil {
		return false
	}
	for _, t := range sp.st.Triggers {
		if t == nil || t.Status != "queued" || t.Source != "chat" {
			continue
		}
		if len(t.Targets) > 0 && !slices.Contains(t.Targets, routerName) {
			continue
		}
		if sp.isTelegramChatTriggerLocked(t) {
			return true
		}
	}
	return false
}

// notifyTelegramRouterFailureLocked schedules a non-blocking Telegram fallback
// alert without acquiring any external locks while sp.mu is held.
func (sp *Super) notifyTelegramRouterFailureLocked(entryID, summary string) {
	if sp == nil || sp.telegram == nil {
		return
	}
	tg := sp.telegram
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), telegramSetupAPITimeout)
		defer cancel()
		if err := tg.NotifyRouterFailure(ctx, entryID, summary); err != nil {
			log.Printf("telegram router failure notice: %v", err)
		}
	}()
}

func formatTelegramShortTime(ts, now time.Time) string {
	if ts.IsZero() {
		return ""
	}
	local := ts.In(now.Location())
	nowLocal := now.In(now.Location())
	if local.Year() == nowLocal.Year() && local.YearDay() == nowLocal.YearDay() {
		return local.Format("15:04")
	}
	if local.Year() == nowLocal.Year() {
		return local.Format("01-02 15:04")
	}
	return local.Format("2006-01-02 15:04")
}

func formatTelegramResetTime(raw string, now time.Time) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if parsed, err := time.Parse(time.RFC3339, s); err == nil {
		return formatTelegramShortTime(parsed, now)
	}
	return s
}
