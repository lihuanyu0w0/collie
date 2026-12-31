package collie

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Canonical structured engine failure classes shared across Worker status,
// Worker->Router trigger metadata, RouterErrorView, Today summaries, and
// auditable fallback cold-switching.
const (
	engineFailRateLimit  = "rate_limit" // HTTP 429 / RPM / rate limit
	engineFailOverloaded = "overloaded" // HTTP 529 / upstream overloaded
	engineFailQuota      = "quota"      // HTTP 402 / hard budget / quota exhausted
	engineFailRefusal    = "refusal"    // model safety / content-filter refusal
	engineFailStreamCut  = "stream_cut" // EOF / streamCut / mid-response stream interruption

	engineBoundaryBuiltin = "builtin" // built-in open-source CLI engine (no custom override)
	engineBoundaryCustom  = "custom"  // custom command override or standalone local plugin

	routerFailureFallbackCooldown = 2 * time.Minute
)

// workerOverloadedPattern matches explicit HTTP 529 / upstream overload errors
// while avoiding accidental matches on plain numeric prose.
const workerOverloadedPattern = `(?:` +
	`(?:api\s*error:\s*|unexpected\s+status\s*|http(?:\s+error)?\s+|(?:last\s+)?status(?:[_\s]+code)?[\s:=]+|code[\s:=]+)529\b` +
	`|\(\s*529\s*\)` +
	`|\b529\s+overloaded\b` +
	`|\boverloaded(?:_error)?\b` +
	`|(?:service|model|server|upstream)\s+(?:is\s+)?overloaded\b` +
	`|服务过载|模型过载|上游过载|系统过载` +
	`)`

// workerStreamCutPattern matches streaming interruptions, premature EOFs, and
// mid-response stream cuts across CLI and API providers.
const workerStreamCutPattern = `(?:` +
	`server\s+error\s+mid-response` +
	`|the\s+response\s+above\s+may\s+be\s+incomplete` +
	`|api\s+error:\s*server\s+error\b` +
	`|upstream\s+stream\s+error` +
	`|\bstream\s+error\b` +
	`|\bstream[_\s-]*cut(?:[_\s-]*(?:error|cause))?\b` +
	`|\b(?:stream|sse|response)\s+(?:ended|closed|terminated|interrupted|aborted|dropped)\s+(?:unexpectedly|prematurely|mid-response)\b` +
	`|\bincomplete\s+(?:response\s+)?stream\b` +
	`|\bunexpected\s+eof\b` +
	`|(?:stream|sse|response|upstream|api\s+error|read(?:ing)?\s+(?:body|stream|response))[^\n]{0,40}\beof\b` +
	`|\beof\b[^\n]{0,30}(?:while\s+reading|during\s+stream|mid-response|in\s+stream)` +
	`|流式?(?:响应)?(?:意外)?中断|流断流` +
	`)`

var (
	workerOverloadedRe = regexp.MustCompile(`(?i)` + workerOverloadedPattern)
	workerStreamCutRe  = regexp.MustCompile(`(?i)` + workerStreamCutPattern)
)

func isWorkerOverloadedError(msg string) bool {
	return workerOverloadedRe.MatchString(strings.TrimSpace(msg))
}

func isWorkerStreamCutError(msg string) bool {
	s := strings.TrimSpace(msg)
	if s == "" {
		return false
	}
	return isGenericStreamCutError(s) || workerStreamCutRe.MatchString(s)
}

// classifyEngineFailureKind maps a provider/CLI error message to one of the
// five canonical structured failure classes (quota, refusal, overloaded,
// rate_limit, stream_cut) or "" for unrelated errors.
func classifyEngineFailureKind(msg string) string {
	s := strings.TrimSpace(msg)
	if s == "" {
		return ""
	}
	switch {
	case isHardBudgetOr402Error(s) || isQuotaExhaustedError(s):
		return engineFailQuota
	case isWorkerContentBlockedError(s):
		return engineFailRefusal
	case isWorkerOverloadedError(s):
		return engineFailOverloaded
	case isWorkerRateLimitError(s):
		return engineFailRateLimit
	case isWorkerStreamCutError(s):
		return engineFailStreamCut
	default:
		return ""
	}
}

func normalizeEngineFailureClass(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "quota", "402", "budget", "quota_exhausted":
		return engineFailQuota, true
	case "refusal", "content_block", "content_blocked":
		return engineFailRefusal, true
	case "rate_limit", "rate-limit", "rate", "429":
		return engineFailRateLimit, true
	case "overloaded", "overload", "529":
		return engineFailOverloaded, true
	case "stream_cut", "stream-cut", "streamcut", "eof":
		return engineFailStreamCut, true
	default:
		return "", false
	}
}

// normalizeRouterFallbackOn canonicalizes and deduplicates Settings.RouterFallbackOn.
func normalizeRouterFallbackOn(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if norm, ok := normalizeEngineFailureClass(item); ok && !slices.Contains(out, norm) {
			out = append(out, norm)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// routerFallbackAllowsClass reports whether Settings permits automatic
// cold-switch fallback for the given canonical failure class. When
// RouterFallbackOn is unset, only deterministic quota and refusal errors
// auto-fallback (preserving existing defaults); rate_limit (429), overloaded
// (529), and stream_cut (EOF/streamCut) auto-fallback only when explicitly
// opted in via RouterFallbackOn after bounded retries are exhausted.
func routerFallbackAllowsClass(st Settings, class string) bool {
	norm, ok := normalizeEngineFailureClass(class)
	if !ok {
		return false
	}
	if len(st.RouterFallbackOn) == 0 {
		return norm == engineFailQuota || norm == engineFailRefusal
	}
	for _, allowed := range st.RouterFallbackOn {
		if c, ok := normalizeEngineFailureClass(allowed); ok && c == norm {
			return true
		}
	}
	return false
}

// engineTrustBoundary classifies a router engine kind into its trust/origin
// boundary so automatic cold-switch never silently crosses between built-in
// open-source CLIs and custom overrides or local standalone plugins.
func (s *Server) engineTrustBoundary(webKind string, overrides map[string]EngineLaunchOverride) string {
	wk := normalizeRouterWebKind(webKind)
	if wk == "" {
		return ""
	}
	if !slices.Contains(routerEngineWebKinds, wk) {
		return engineBoundaryCustom
	}
	canon := kinds[wk]
	if canon == "" {
		return engineBoundaryCustom
	}
	if !isBridgeKind(canon) {
		if ov, ok := overrides[canon]; ok && strings.TrimSpace(ov.Command) != "" {
			return engineBoundaryCustom
		}
		if s != nil {
			if ov, _, ok := s.effectiveEngineOverride(canon); ok && strings.TrimSpace(ov.Command) != "" {
				return engineBoundaryCustom
			}
		}
	}
	return engineBoundaryBuiltin
}

// canAutoColdSwitchBoundary enforces that silent/automatic cold-switch stays
// strictly inside the same trust boundary (builtin->builtin or custom->custom).
// Explicit manual switches by the human remain unrestricted.
func (s *Server) canAutoColdSwitchBoundary(fromKind, toKind string, overrides map[string]EngineLaunchOverride) (bool, string, string) {
	fromB := s.engineTrustBoundary(fromKind, overrides)
	toB := s.engineTrustBoundary(toKind, overrides)
	if fromB == "" || toB == "" {
		return false, fromB, toB
	}
	return fromB == toB, fromB, toB
}

func workerFailureTriggerMeta(w *Worker, kind, failClass, summary string, retryable bool, retriesAttempted int) map[string]string {
	meta := workerTriggerMeta(w, workerTriggerError, summary)
	if failClass != "" {
		meta["failure_class"] = failClass
		meta["error_kind"] = failClass
	}
	if canon := canonicalEngineKind(kind); canon != "" {
		meta["engine"] = canon
	}
	if !retryable {
		meta["non_retryable"] = "true"
	}
	if retriesAttempted > 0 {
		meta["retries_attempted"] = strconv.Itoa(retriesAttempted)
	}
	return meta
}

func routerFailureClassLabelZh(class string) string {
	switch class {
	case engineFailRateLimit:
		return "请求限流（429）"
	case engineFailOverloaded:
		return "上游服务过载（529）"
	case engineFailQuota:
		return "额度耗尽（402/quota）"
	case engineFailRefusal:
		return "模型安全拒答（refusal）"
	case engineFailStreamCut:
		return "流式响应中断（EOF/streamCut）"
	default:
		return "引擎故障"
	}
}

// tryAutoFailureFallback performs a bounded, auditable cold-switch to the
// configured RouterFallbackKind/RouterFallbackModel after transient retries
// for rate_limit (429), overloaded (529), or stream_cut (EOF/streamCut) are
// exhausted. Returns true only when an automatic cold-switch actually ran.
func (sp *Super) tryAutoFailureFallback(
	ctx context.Context,
	pane, failClass, rawErr string,
	turnTriggers []string,
	retriesAttempted int,
) bool {
	if sp == nil || sp.st == nil {
		return false
	}
	failClass, ok := normalizeEngineFailureClass(failClass)
	if !ok || failClass == engineFailQuota || failClass == engineFailRefusal {
		return false
	}
	now := sp.now()
	if now.IsZero() {
		now = time.Now()
	}

	sp.mu.Lock()
	st := sp.st.Settings
	if !routerFallbackAllowsClass(st, failClass) {
		sp.mu.Unlock()
		return false
	}
	fbKind := normalizeRouterWebKind(st.RouterFallbackKind)
	fbModel := strings.TrimSpace(st.RouterFallbackModel)
	if fbKind == "" {
		sp.mu.Unlock()
		return false
	}
	if st.Paused || sp.isHubUpdatingLocked() || sp.handoverBusyLocked() || sp.dream != nil || sp.routerLaunching {
		sp.mu.Unlock()
		return false
	}
	curKind, curModel := sp.activeRouterTargetLocked()
	curKey := routerTargetKey(curKind, curModel)
	prevFB := sp.routerFallbackLocked().clone()
	wasFallbackActive := prevFB != nil && prevFB.Active
	autoAlreadyUsed := prevFB != nil && prevFB.AutoSwitchUsed
	inCooldown := !sp.routerLastFailureSwitchAt.IsZero() && now.Sub(sp.routerLastFailureSwitchAt) < routerFailureFallbackCooldown
	overrides := cloneEngineOverrides(st.EngineOverrides)

	blocked := slices.Clone(sp.routerBlockedTriggersLocked())
	for _, id := range append(slices.Clone(turnTriggers), sp.routerTurnTriggers...) {
		if id != "" && !slices.Contains(blocked, id) {
			blocked = append(blocked, id)
		}
	}
	sp.mu.Unlock()

	if wasFallbackActive || autoAlreadyUsed || inCooldown {
		log.Printf("router failure fallback skipped (class=%s, active=%v, used=%v, cooldown=%v)", failClass, wasFallbackActive, autoAlreadyUsed, inCooldown)
		return false
	}
	exhaustedSet := map[string]bool{curKey: true}
	if prevFB != nil {
		for _, k := range prevFB.ExhaustedKeys {
			exhaustedSet[k] = true
		}
	}
	fbKey := routerTargetKey(fbKind, fbModel)
	if sameRouterTarget(curKind, curModel, fbKind, fbModel) || exhaustedSet[fbKey] {
		return false
	}
	if boundaryOK, fromB, toB := sp.s.canAutoColdSwitchBoundary(curKind, fbKind, overrides); !boundaryOK {
		log.Printf("router failure fallback blocked by trust boundary (class=%s, %s[%s] -> %s[%s]); keeping explicit manual control",
			failClass, curKind, fromB, fbKind, toB)
		return false
	}
	resolvedFBKind := fbKind
	if sp.s != nil {
		_, rwk, installed := sp.s.isRouterEngineInstalled(fbKind)
		if !installed {
			return false
		}
		resolvedFBKind = rwk
	}
	if sp.s != nil && sp.s.quota != nil {
		if qSnap, hasQuota := sp.s.quota.CachedSnapshot(); hasQuota {
			fbCanon := canonicalQuotaPoolKind(resolvedFBKind)
			fbEffModel := fbModel
			fbEffLabel := ""
			if fbEffModel == "" {
				fbEffModel, fbEffLabel = sp.cachedDefaultModelForKind(ctx, resolvedFBKind)
				if fbEffModel == "" && fbCanon == "agy" {
					fbEffModel = defaultAgyRouterModel
				}
			}
			_, fbPct, _ := resolveModelQuotaPool(qSnap, hasQuota, fbCanon, fbEffModel, fbEffLabel, now)
			if fbPct == 0 {
				return false
			}
		}
	}

	sp.executeAutoFailureFallback(ctx, pane, failClass, rawErr, retriesAttempted, curKind, curModel, curKey, resolvedFBKind, fbModel, overrides, prevFB, blocked, now)
	return true
}

func (sp *Super) executeAutoFailureFallback(
	ctx context.Context,
	pane, failClass, rawErr string,
	retriesAttempted int,
	fromKind, fromModel, fromKey, toKind, toModel string,
	overrides map[string]EngineLaunchOverride,
	prevFB *routerFallbackState,
	blocked []string,
	now time.Time,
) {
	_, fromB, toB := sp.s.canAutoColdSwitchBoundary(fromKind, toKind, overrides)
	sp.mu.Lock()
	primaryEffort := sp.st.Settings.RouterEffort
	sp.routerLastFailureSwitchAt = now
	guard := sp.takeInstructionsGuardLocked()
	sp.mu.Unlock()
	sp.enforceInstructionsGuard(guard)

	toEffort, toEffortUnsupported := sp.resolveFallbackTargetEffort(ctx, toKind, toModel, primaryEffort)

	histRef := sp.archiveRouterSessionBeforeSwitchWithReason(
		ctx,
		routerUnflushedReasonFailureSwitch,
		"Collie · "+routerFailureClassLabelZh(failClass)+"冷切前的会话（"+now.Format("01-02 15:04")+"）",
	)

	nextFB := prevFB.clone()
	if nextFB == nil {
		nextFB = &routerFallbackState{}
	}
	nextFB.Active = true
	nextFB.FromKind = fromKind
	nextFB.FromModel = fromModel
	nextFB.ToKind = toKind
	nextFB.ToModel = toModel
	nextFB.ToEffort = toEffort
	nextFB.ToEffortSet = true
	nextFB.ToEffortUnsupported = toEffortUnsupported
	nextFB.ActivatedAt = now
	nextFB.AutoSwitchUsed = true
	nextFB.TriggerClass = failClass
	nextFB.TriggerDetail = clip(oneLine(strings.TrimSpace(rawErr)), 200)
	nextFB.FromBoundary = fromB
	nextFB.ToBoundary = toB
	nextFB.markExhausted(fromKey)

	fromLabel := sp.formatRouterTargetLabel(fromKind, fromModel)
	toLabel := sp.formatRouterTargetLabel(toKind, toModel)
	retryPart := ""
	if retriesAttempted > 0 {
		retryPart = fmt.Sprintf("（自动重试 %d 次后未恢复）", retriesAttempted)
	}
	noticeText := fmt.Sprintf(
		"当前模型（%s）发生%s%s，已按 fallback 策略审计冷切至备用 %s 并重投刚才的消息（原主模型偏好未改，随时可在顶栏切回）",
		fromLabel, routerFailureClassLabelZh(failClass), retryPart, toLabel,
	)

	sp.mu.Lock()
	sp.routerErr = nil
	sp.routerNeedsNetRebuild = false
	sp.routerRetries = 0
	sp.cancelRouterRetryLocked()
	requeued := sp.requeueTriggersForRouterLocked(blocked)
	sp.clearBlockedTriggersLocked()
	sp.clearActiveTurnCheckpointLocked()
	sp.routerTurnTriggers = nil
	sp.routerTurnDeliverAfter = nil
	sp.routerTurnPane = ""
	sp.routerTurnSession = ""
	sp.routerTurnPreUserCnt = 0
	superseded := sp.resolveOpenSwitchCardsLocked("已自动切至备用 "+toLabel, now)

	targetChan := sp.resolveTriggersIMChannelLocked(blocked)
	e := sp.addEntryLocked("event", mainThread, noticeText, histRef, "info")
	nextFB.AuditEventID = e.ID
	sp.setRouterFallbackLocked(nextFB)

	if sp.queueNotifyWithOriginLocked("event", noticeText, "info", nil, false, targetChan != "") {
		n := &sp.notifyBuf[len(sp.notifyBuf)-1]
		n.entryID = e.ID
		n.suppressMention = true
		n.targetChannel = targetChan
	}
	if targetChan != "" {
		sp.pinEntryChannelLocked(e, targetChan)
	}
	instantFeishu := (targetChan == "" || targetChan == feishuKind) && sp.feishu != nil && sp.feishu.CanSendFallback()
	instantOther := sp.integrations != nil && sp.integrations.ShouldInstantEvent(targetChan)
	instant := sp.integrations != nil && (instantFeishu || instantOther)
	queuedInstant := instant && sp.reserveInstantNoticeLocked(e.ID)
	seenURL := sp.seenURL
	eCopy := *e
	eCopy.suppressFeishuMention = true
	eCopy.replyChannel = targetChan
	eCopy.instantBroadcast = targetChan == "" && instantOther
	mgr := sp.integrations
	sp.notifyPendingUpdateWakeLocked()
	sp.mu.Unlock()
	sp.flush()

	log.Printf("router auditable cold-switch: class=%s from=%s/%s[%s] to=%s/%s[%s] requeued=%d event=%s hist=%s",
		failClass, fromKind, fromModel, fromB, toKind, toModel, toB, requeued, e.ID, histRef)

	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router failure fallback writeRouterFiles: %v", err)
	}
	if err := sp.restartRouterOverlapped(ctx, pane, true); err != nil {
		log.Printf("router failure fallback restart: %v", err)
	}
	if instant {
		link := sp.resolveJumpLink(seenURL, "")
		go sp.sendInstantReply(&eCopy, link, queuedInstant)
	}
	if mgr != nil && len(superseded) > 0 {
		for _, sid := range superseded {
			sid := sid
			go mgr.SyncResolved(context.Background(), sid, "已自动切至备用 "+toLabel, "")
		}
	}
}
