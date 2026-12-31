package collie

import (
	"context"
	"strings"
	"time"
)

// ---------------------------------------------------------------- outbox

func (sp *Super) queueNotifyLocked(role, text, tone string, re *Quote, check bool, opts ...string) {
	sp.queueNotifyWithOriginLocked(role, text, tone, re, check, isExternalQuote(re), opts...)
}

func (sp *Super) queueNotifyWithOriginLocked(role, text, tone string, re *Quote, check, externalOrigin bool, opts ...string) bool {
	if sp.integrations != nil && sp.integrations.IsLocalOnly() {
		return false
	}
	hasFeishuWS := sp.feishu != nil && sp.feishu.CanSendFallback()
	hasNoticeInt := sp.integrations != nil && sp.integrations.HasNoticeChannel()
	if sp.st.Settings.NotifyWebhook == "" && !sp.st.Settings.NotifyLark && !hasFeishuWS && !hasNoticeInt {
		return false
	}
	if sp.st.Settings.NotifyLevel == "quiet" && role == "collie" && len(opts) == 0 && !check && !externalOrigin {
		return false
	}
	sp.notifyBuf = append(sp.notifyBuf, notice{
		tone:           tone,
		text:           text,
		re:             re,
		options:        opts,
		check:          check,
		externalOrigin: externalOrigin,
	})
	return true
}

// A notice is one thing to tell you: what Collie said (and what about), or
// what needs you.
type notice struct {
	tone, text  string
	topic       string
	workerLabel string
	re          *Quote
	options     []string
	check       bool
	entryID     string
	instant     instantNoticeState
	// instantSentKinds records which integration channel kinds already delivered
	// this notice via sendInstantReply so batched SendNotices skips them without
	// suppressing other channels on an unpinned broadcast.
	instantSentKinds map[string]bool
	suppressMention  bool
	externalOrigin   bool
	// targetChannel restricts batched notice delivery strictly to one integration
	// channel when non-empty; empty fans out to all enabled channels.
	targetChannel string
}

func (n notice) wasSentInstantlyTo(kind string) bool {
	if n.instantSentKinds != nil {
		return n.instantSentKinds[kind]
	}
	return n.instant == instantNoticeSent && (n.targetChannel == kind || (n.targetChannel == "" && kind == feishuKind))
}

type instantNoticeState uint8

const (
	instantNoticeSending instantNoticeState = iota + 1
	instantNoticeSent
	instantNoticeFailed
)

func (sp *Super) reserveInstantNoticeLocked(entryID string) bool {
	if entryID == "" {
		return false
	}
	for i := len(sp.notifyBuf) - 1; i >= 0; i-- {
		if sp.notifyBuf[i].entryID == entryID {
			sp.notifyBuf[i].instant = instantNoticeSending
			return true
		}
	}
	return false
}

func (sp *Super) hasQueuedNoticeLocked(entryID string) bool {
	if entryID == "" {
		return false
	}
	for i := len(sp.notifyBuf) - 1; i >= 0; i-- {
		if sp.notifyBuf[i].entryID == entryID {
			return true
		}
	}
	return false
}

func (sp *Super) startInstantReply(e *Entry, link string, queued bool) {
	if sp == nil || e == nil || sp.integrations == nil {
		return
	}
	release := sp.integrations.beginReplyDeliveries(e)
	go func() {
		defer release()
		sp.sendInstantReply(e, link, queued)
	}()
}

func (sp *Super) sendInstantReply(e *Entry, link string, queued bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	receipts, blockedByDLP := sp.integrations.sendReplyDetailed(ctx, e, link)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if blockedByDLP {
		// Terminal security block: remove from notifyBuf so the batched outbox
		// never retries or emits duplicate DLP audit logs.
		sp.dropNotifyBufLocked(map[string]bool{e.ID: true})
		return
	}
	var sentKinds map[string]bool
	for _, receipt := range receipts {
		if receipt.skippedResolved {
			// Also suppress the generic webhook and batched notices for a decision already made.
			if receipt.Kind == feishuKind || (e.replyChannel != "" && receipt.Kind == e.replyChannel) {
				sp.dropNotifyBufLocked(map[string]bool{e.ID: true})
				return
			}
			if receipt.Kind != "" {
				if sentKinds == nil {
					sentKinds = make(map[string]bool)
				}
				sentKinds[receipt.Kind] = true
			}
			continue
		}
		if receipt.ExternalID != "" && receipt.Kind != "" {
			if sentKinds == nil {
				sentKinds = make(map[string]bool)
			}
			sentKinds[receipt.Kind] = true
		}
	}
	result := instantNoticeFailed
	if e.replyChannel != "" {
		if sentKinds[e.replyChannel] {
			result = instantNoticeSent
		}
	} else if len(sentKinds) > 0 {
		if sentKinds[feishuKind] || sp.feishu == nil || !sp.feishu.CanSendFallback() {
			result = instantNoticeSent
		}
	}
	if queued {
		for i := len(sp.notifyBuf) - 1; i >= 0; i-- {
			n := &sp.notifyBuf[i]
			if n.entryID == e.ID && n.instant == instantNoticeSending {
				n.instant = result
				n.instantSentKinds = sentKinds
				break
			}
		}
		return
	}
	// Quiet mode can skip the original queue entry for a plain reply that
	// still qualified for direct chat sync. Queue it once if that send failed.
	if result != instantNoticeSent && !sp.hasQueuedNoticeLocked(e.ID) && sp.queueNotifyWithOriginLocked(e.Role, e.Text, e.Tone, e.Re, e.Check, true, e.Options...) {
		n := &sp.notifyBuf[len(sp.notifyBuf)-1]
		n.entryID = e.ID
		n.instant = result
		n.instantSentKinds = sentKinds
		n.topic = e.Topic
		n.workerLabel = e.feishuWorkerLabel
		n.suppressMention = e.suppressFeishuMention
		n.targetChannel = e.replyChannel
	}
}

const channelAffinityInstantWindow = 15 * time.Minute

func (sp *Super) normalizeAffinityChannelLocked(ch string) string {
	k := strings.ToLower(strings.TrimSpace(ch))
	if k == "" || sp == nil || sp.integrations == nil {
		return ""
	}
	if sp.integrations.IsAffinityChannel(k) {
		return k
	}
	return ""
}

// filterNoticesForChannel enforces strict source-channel affinity and
// per-channel Hub-message sync on batched notifications:
//   - a notice pinned to a specific integration channel is delivered ONLY to
//     that channel (regardless of syncHub);
//   - an unpinned notice (Web UI, timer, proactive Hub alert) is delivered to
//     kind only when syncHub is true.
func filterNoticesForChannel(ns []notice, kind string, syncHub bool) []notice {
	if len(ns) == 0 {
		return nil
	}
	out := make([]notice, 0, len(ns))
	for _, n := range ns {
		if n.wasSentInstantlyTo(kind) {
			continue
		}
		if n.targetChannel != "" {
			if n.targetChannel != kind {
				continue
			}
		} else if !syncHub {
			continue
		}
		out = append(out, n)
	}
	return out
}

func (sp *Super) pinEntryChannelLocked(e *Entry, ch string) {
	ch = sp.normalizeAffinityChannelLocked(ch)
	if sp == nil || e == nil || ch == "" {
		return
	}
	e.replyChannel = ch
	for i := len(sp.notifyBuf) - 1; i >= 0; i-- {
		if sp.notifyBuf[i].entryID == e.ID {
			sp.notifyBuf[i].targetChannel = ch
			sp.notifyBuf[i].externalOrigin = true
			break
		}
	}
}

func (sp *Super) resolveEntryIMChannelLocked(id string, depth int) string {
	id = strings.TrimSpace(id)
	if sp == nil || sp.st == nil || id == "" || depth > 6 {
		return ""
	}
	e := sp.findEntryLocked(id)
	if e == nil {
		return ""
	}
	switch e.Role {
	case "user":
		// Stop at the direct human bubble: a Web UI message quoting an older IM
		// message is still a Web UI turn, not an IM-exclusive turn.
		return sp.normalizeAffinityChannelLocked(e.Channel)
	case "event":
		if isWorkerEntryRef(e.Ref) {
			return sp.resolveWorkerIMChannelLocked(sp.workerForIdentityLocked(e.Ref, e.WorkerID, e.At), depth+1)
		}
		return sp.normalizeAffinityChannelLocked(e.replyChannel)
	case "collie":
		if ch := sp.normalizeAffinityChannelLocked(e.replyChannel); ch != "" {
			return ch
		}
		if e.Pick != nil && e.Pick.State == "picked" {
			for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
				t := sp.st.Triggers[i]
				if t != nil && t.Source == "chat" && (strings.TrimSpace(t.Ref) == e.ID || strings.TrimSpace(t.Entry) == e.ID) {
					if ch := sp.normalizeAffinityChannelLocked(firstNonEmpty(t.Channel, t.From)); ch != "" {
						return ch
					}
					return ""
				}
			}
		}
		if e.Re != nil {
			if ch := sp.resolveQuoteIMChannelLocked(e.Re, e.At, depth+1); ch != "" {
				return ch
			}
		}
		if orig := strings.TrimSpace(e.TurnOrigin); orig != "" {
			return sp.resolveEntryIMChannelLocked(orig, depth+1)
		}
		return ""
	default:
		return ""
	}
}

func (sp *Super) resolveWorkerIMChannelLocked(w *Worker, depth int) string {
	if sp == nil || w == nil || depth > 6 {
		return ""
	}
	if orig := strings.TrimSpace(w.OriginEntry); orig != "" {
		return sp.resolveEntryIMChannelLocked(orig, depth+1)
	}
	return ""
}

func (sp *Super) resolveQuoteIMChannelLocked(q *Quote, at time.Time, depth int) string {
	if sp == nil || q == nil || depth > 6 {
		return ""
	}
	if eid := strings.TrimSpace(q.Entry); eid != "" {
		if e := sp.findEntryLocked(eid); e != nil && e.Role == "user" {
			return sp.normalizeAffinityChannelLocked(e.Channel)
		}
		if ch := sp.resolveEntryIMChannelLocked(eid, depth+1); ch != "" {
			return ch
		}
	}
	if strings.TrimSpace(q.Worker) != "" {
		return sp.resolveWorkerIMChannelLocked(sp.workerForQuoteLocked(q, at), depth+1)
	}
	return ""
}

func (sp *Super) resolveTriggerIMChannelLocked(t *Trigger, depth int) (channel string, knownNonIM bool) {
	if sp == nil || t == nil || depth > 6 {
		return "", false
	}
	switch {
	case strings.HasPrefix(t.Source, "webhook:"):
		if ch := sp.normalizeAffinityChannelLocked(strings.TrimPrefix(t.Source, "webhook:")); ch != "" {
			return ch, false
		}
		return "", true
	case t.Source == "chat":
		if ch := sp.normalizeAffinityChannelLocked(firstNonEmpty(t.Channel, t.From)); ch != "" {
			return ch, false
		}
		if eid := firstNonEmpty(strings.TrimSpace(t.Ref), strings.TrimSpace(t.Entry)); eid != "" {
			if e := sp.findEntryLocked(eid); e != nil {
				if e.Role == "user" {
					if ch := sp.normalizeAffinityChannelLocked(e.Channel); ch != "" {
						return ch, false
					}
					return "", true
				}
				if e.Role == "collie" {
					// Silent option pick with non-IM trigger channel/from -> Web UI or other channel.
					return "", true
				}
			}
		}
		return "", true
	case t.Source == "worker" || (t.Source == "system" && t.From == "watchdog"):
		if w := sp.workerForTriggerLocked(t); w != nil {
			if ch := sp.resolveWorkerIMChannelLocked(w, depth+1); ch != "" {
				return ch, false
			}
		}
		return "", true
	case t.Source == "timer" || (t.Source == "system" && strings.HasPrefix(t.From, "routine:")):
		return "", true
	default:
		return "", true
	}
}

// resolveTriggersIMChannelLocked returns a single integration channel only when
// every relevant trigger in ids maps exclusively to that channel. Web UI,
// timer, routine, or mixed-channel batches return "".
func (sp *Super) resolveTriggersIMChannelLocked(ids ...[]string) string {
	if sp == nil || sp.st == nil {
		return ""
	}
	var seen int
	var imChannel string
	seenIDs := map[string]bool{}
	for _, group := range ids {
		for _, tid := range group {
			tid = strings.TrimSpace(tid)
			if tid == "" || seenIDs[tid] {
				continue
			}
			seenIDs[tid] = true
			t := sp.findTriggerLocked(tid)
			if t == nil || t.Status == "ignored" || t.Source == "router" {
				continue
			}
			if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
				continue
			}
			if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
				continue
			}
			ch, nonIM := sp.resolveTriggerIMChannelLocked(t, 0)
			seen++
			if nonIM || ch == "" {
				return ""
			}
			if imChannel == "" {
				imChannel = ch
			} else if imChannel != ch {
				return ""
			}
		}
	}
	if seen == 0 {
		return ""
	}
	return imChannel
}

func (sp *Super) recentInboundIMChannelLocked(thread string, now time.Time) string {
	if sp == nil || sp.st == nil {
		return ""
	}
	wantThread := normalizeThreadID(thread)
	if now.IsZero() {
		now = time.Now()
	}

	var latestUser *Entry
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || e.Role != "user" || normalizeThreadID(e.Thread) != wantThread {
			continue
		}
		latestUser = e
		break
	}

	var latestTrig *Trigger
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if t == nil || t.Status == "ignored" || t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			continue
		}
		if normalizeThreadID(t.Thread) != wantThread {
			continue
		}
		latestTrig = t
		break
	}

	var latestAt time.Time
	var latestChan string
	var hasLatest bool

	if latestUser != nil {
		latestAt = latestUser.At
		latestChan = sp.normalizeAffinityChannelLocked(latestUser.Channel)
		hasLatest = true
	}
	if latestTrig != nil {
		tChan, _ := sp.resolveTriggerIMChannelLocked(latestTrig, 0)
		switch {
		case !hasLatest:
			latestAt = latestTrig.At
			latestChan = tChan
			hasLatest = true
		case latestTrig.Source == "chat" && chatTriggerEntryID(latestTrig) == latestUser.ID:
			if tChan != "" {
				latestChan = tChan
			}
		case latestTrig.Source == "chat" && isValidEntryID(chatTriggerEntryID(latestTrig)) && idNum(chatTriggerEntryID(latestTrig)) < idNum(latestUser.ID):
			// Keep newer user entry over an earlier chat trigger even under equal timestamps.
		case !latestTrig.At.Before(latestUser.At):
			latestAt = latestTrig.At
			latestChan = tChan
		}
	}

	if !hasLatest || latestChan == "" {
		return ""
	}
	if !latestAt.IsZero() && now.Sub(latestAt) > channelAffinityInstantWindow {
		return ""
	}
	return latestChan
}

// resolveReplyIMChannelLocked determines the strict source-channel affinity
// for an outbound Collie reply in priority order:
//  1. Explicit --re trigger/entry/quote (including worker OriginEntry chains)
//  2. Resolved provenance quote (explicit --worker or single-turn worker)
//  3. Active delivered Router turn triggers (only when unambiguous & single-channel)
//  4. Unquoted turn origin entry
//  5. Recent inbound human/worker trigger on the thread (within 15m, stopping at
//     any newer Web UI message or timer/routine trigger)
func (sp *Super) resolveReplyIMChannelLocked(thread, reID, effReID, worker, turnOrigin string, re *Quote, now time.Time) string {
	if sp == nil || sp.st == nil {
		return ""
	}
	explicitID := strings.TrimPrefix(strings.TrimSpace(firstNonEmpty(effReID, reID)), "#")
	if explicitID != "" {
		if trig := sp.findTriggerLocked(explicitID); trig != nil {
			ch, _ := sp.resolveTriggerIMChannelLocked(trig, 0)
			return ch
		}
		if sp.findEntryLocked(explicitID) != nil {
			return sp.resolveEntryIMChannelLocked(explicitID, 0)
		}
		if re != nil {
			return sp.resolveQuoteIMChannelLocked(re, now, 0)
		}
		return ""
	}
	if re != nil {
		return sp.resolveQuoteIMChannelLocked(re, now, 0)
	}
	if wn := strings.TrimSpace(worker); wn != "" {
		if w := sp.st.Workers[wn]; w != nil {
			return sp.resolveWorkerIMChannelLocked(w, 0)
		}
	}
	if len(sp.routerTurnTriggers) > 0 {
		wantThread := normalizeThreadID(thread)
		var threadIDs []string
		for _, tid := range sp.routerTurnTriggers {
			t := sp.findTriggerLocked(tid)
			if t == nil || t.Status == "ignored" || t.Source == "router" {
				continue
			}
			if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
				continue
			}
			if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
				continue
			}
			if normalizeThreadID(t.Thread) != wantThread {
				return ""
			}
			threadIDs = append(threadIDs, tid)
		}
		if len(threadIDs) > 0 {
			return sp.resolveTriggersIMChannelLocked(threadIDs)
		}
	}
	if strings.TrimSpace(turnOrigin) != "" {
		return sp.resolveEntryIMChannelLocked(turnOrigin, 0)
	}
	return sp.recentInboundIMChannelLocked(thread, now)
}

func isExternalQuote(q *Quote) bool {
	if q == nil {
		return false
	}
	return cleanSourceURL(q.SourceURL) != "" || cleanSourceLabel(q.SourceLabel) != ""
}

func isExternalChatTrigger(t *Trigger) bool {
	if t == nil {
		return false
	}
	if t.Source == "webhook:"+feishuKind {
		return true
	}
	if t.Source != "chat" {
		return false
	}
	if cleanSourceLabel(t.SourceLabel) != "" {
		return true
	}
	from := strings.TrimSpace(t.From)
	return from != "" && !strings.EqualFold(from, "you")
}

func (sp *Super) hasExternalOriginChainLocked(chain []string) bool {
	if sp == nil || sp.st == nil || len(chain) == 0 {
		return false
	}
	for _, oid := range chain {
		if ref := sp.findEntryLocked(oid); ref != nil && isExternalEntry(ref) {
			return true
		}
	}
	if sp.feishu != nil {
		if _, ok := sp.feishu.lookupFirstOrigin(chain, ""); ok {
			return true
		}
	}
	return false
}

// isExternalReplyOriginLocked reports whether a Collie reply originates from an
// external chat channel (e.g. Feishu WS, Feishu /c or /collie sidecar/bridge
// messages carrying external source metadata/anchors, or workers spawned from
// them). Ordinary Web UI replies—including Web messages that quote an earlier
// external message—return false so Web-active silence stays strict.
func (sp *Super) isExternalReplyOriginLocked(thread, originID string, re *Quote, reID string, originChain []string, sm SourceMeta, reFromFeishu bool, now time.Time) bool {
	if reFromFeishu {
		return true
	}
	if sm.URL != "" || sm.Label != "" {
		return true
	}
	if isExternalQuote(re) {
		return true
	}
	if sp.hasExternalOriginChainLocked(originChain) {
		return true
	}
	if tid := strings.TrimPrefix(strings.TrimSpace(reID), "#"); tid != "" {
		if trig := sp.findTriggerLocked(tid); trig != nil && isExternalChatTrigger(trig) {
			return true
		}
		return false
	}
	// Unquoted reply (reID == "" and re == nil): fall back conservatively to the
	// unambiguous active delivered Router turn on this thread (refusing queued
	// triggers, mixed batches, stale turns, non-chat turns, and cross-topic replies).
	if re == nil && originID != "" {
		wantThread := normalizeThreadID(thread)
		fresh := false
		hasExternalTurnTrigger := false
		for _, tid := range sp.routerTurnTriggers {
			trig := sp.findTriggerLocked(tid)
			if trig == nil || trig.Status == "ignored" || trig.Source == "router" {
				continue
			}
			if len(trig.Targets) > 0 && !contains(trig.Targets, routerName) {
				continue
			}
			if trig.Source == "system" && !strings.HasPrefix(trig.From, "routine:") && trig.From != "watchdog" {
				continue
			}
			if normalizeThreadID(trig.Thread) != wantThread {
				continue
			}
			if now.IsZero() || trig.At.IsZero() || now.Sub(trig.At) <= autoSourceReMaxAge {
				fresh = true
			}
			if isExternalChatTrigger(trig) {
				hasExternalTurnTrigger = true
			}
		}
		if !fresh {
			return false
		}
		if hasExternalTurnTrigger {
			return true
		}
		turnChain := append([]string{originID}, sp.replyOriginChainLocked(&Quote{Entry: originID}, "", time.Time{})...)
		return sp.hasExternalOriginChainLocked(turnChain)
	}
	return false
}

func (sp *Super) noticeHasExternalOriginLocked(n notice) bool {
	if n.externalOrigin || n.targetChannel != "" || isExternalQuote(n.re) {
		return true
	}
	if sp == nil || sp.st == nil {
		return false
	}
	if n.entryID != "" {
		if e := sp.findEntryLocked(n.entryID); e != nil {
			if isExternalEntry(e) || isExternalQuote(e.Re) {
				return true
			}
			if sp.hasExternalOriginChainLocked(e.feishuOriginChain) {
				return true
			}
			if e.Re != nil && sp.hasExternalOriginChainLocked(sp.replyOriginChainLocked(e.Re, "", e.At)) {
				return true
			}
		}
	}
	if n.re != nil && sp.hasExternalOriginChainLocked(sp.replyOriginChainLocked(n.re, "", time.Time{})) {
		return true
	}
	return false
}

func (n notice) needsYou() bool {
	return n.tone == "blocked" || len(n.options) > 0 || n.check
}

func (n notice) label() string {
	switch {
	case n.needsYou():
		return "Collie · 需要你"
	case n.tone == "error":
		return "Collie · 出错了"
	}
	return "Collie"
}

// noticesText is the plain form (webhooks, and the card's fallback).
func noticesText(ns []notice) string {
	var parts []string
	for _, n := range ns {
		p := n.label() + "：" + clip(n.text, 400)
		if n.re != nil {
			p = "↩ " + n.re.line() + "\n" + p
		}
		if len(n.options) > 0 {
			p += "\n可选：" + strings.Join(n.options, " / ")
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "\n\n")
}

// Seen notes that a page of Collie is open in front of you (the page says so
// every 30 seconds while it is visible). Loopback or unspecified origins (such
// as a local PWA at http://127.0.0.1:17788) still refresh seenAt for active
// notification suppression, but never overwrite seenURL used for cross-device
// links.
func (sp *Super) Seen(url string) {
	sp.mu.Lock()
	sp.seenAt = time.Now()
	if norm, ok := externalWebBaseURL(url, false); ok {
		sp.seenURL = norm
	}
	sp.mu.Unlock()
}

func (sp *Super) resolveJumpLink(seenURL, fallbackBaseURL string) string {
	var base string
	if sp != nil && sp.s != nil {
		base = sp.s.externalWebBaseURL(seenURL, fallbackBaseURL)
	} else {
		base = resolveExternalWebBaseURL(nil, seenURL, fallbackBaseURL, nil, 0, nil)
	}
	if base == "" && (sp == nil || sp.s == nil || sp.s.port <= 0) {
		if u, ok := parseHTTPBaseURL(fallbackBaseURL, false); ok {
			base = normalizeParsedBaseURL(u)
		}
	}
	if base == "" {
		return ""
	}
	return buildCollieJumpURL(base)
}

func (sp *Super) jumpLinkLocked() string {
	if sp == nil {
		return ""
	}
	return sp.resolveJumpLink(sp.seenURL, "")
}

func (sp *Super) jumpLink() string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	seenURL := sp.seenURL
	sp.mu.Unlock()
	return sp.resolveJumpLink(seenURL, "")
}
