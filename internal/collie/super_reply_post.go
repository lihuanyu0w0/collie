package collie

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"
)

const maxReplyReportWorkers = 8

// normalizeEntryReportWorkers folds legacy Re.Worker provenance into canonical
// ReportWorkers on read/clone so frontend consumers rely on ReportWorkers alone
// with zero DB migration.
func normalizeEntryReportWorkers(e *Entry) {
	if e == nil || e.Role != "collie" || len(e.ReportWorkers) > 0 || e.Re == nil {
		return
	}
	name := strings.TrimSpace(e.Re.Worker)
	if name == "" || name == routerName {
		return
	}
	e.ReportWorkers = []WorkerRef{{
		Name:     name,
		WorkerID: strings.TrimSpace(e.Re.WorkerID),
	}}
}

func cleanWorkerNameList(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			name := strings.TrimSpace(part)
			if name == "" || name == routerName || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeWorkerNameInputs(single string, many []string) []string {
	if strings.TrimSpace(single) == "" && len(many) == 0 {
		return nil
	}
	combined := make([]string, 0, 1+len(many))
	if s := strings.TrimSpace(single); s != "" {
		combined = append(combined, s)
	}
	combined = append(combined, many...)
	return cleanWorkerNameList(combined)
}

func (sp *Super) resolveReplyReportWorkersLocked(re *Quote, reTrig *Trigger, explicitWorkers []string, resolvedWorker string) ([]WorkerRef, []string) {
	if sp == nil || sp.st == nil {
		return nil, nil
	}
	var out []WorkerRef
	var unknown []string
	seen := map[string]bool{}
	addWorker := func(w *Worker, fallbackName, fallbackID string) {
		if len(out) >= maxReplyReportWorkers {
			return
		}
		name := ""
		wid := strings.TrimSpace(fallbackID)
		label := ""
		if w != nil {
			name = strings.TrimSpace(w.Name)
			if w.ID != "" {
				wid = w.ID
			}
			label = cleanWorkerLabel(w.Label)
		} else {
			name = strings.TrimSpace(fallbackName)
		}
		if name == "" || name == routerName || seen[name] {
			return
		}
		seen[name] = true
		if label == name {
			label = ""
		}
		out = append(out, WorkerRef{
			Name:     name,
			WorkerID: wid,
			Label:    label,
		})
	}
	if re != nil && strings.TrimSpace(re.Worker) != "" {
		wName := strings.TrimSpace(re.Worker)
		w := sp.workerForIdentityLocked(wName, re.WorkerID, time.Time{})
		if w == nil && re.WorkerID == "" {
			w = sp.st.Workers[wName]
		}
		if w != nil {
			addWorker(w, wName, re.WorkerID)
		} else if re.WorkerID == "" {
			addWorker(nil, wName, "")
		}
	}
	if reTrig != nil && reTrig.Source == "worker" {
		if w := sp.workerForTriggerLocked(reTrig); w != nil {
			addWorker(w, w.Name, w.ID)
		}
	}
	if resolvedWorker != "" {
		if w := sp.st.Workers[resolvedWorker]; w != nil {
			addWorker(w, w.Name, w.ID)
		}
	}
	for _, wn := range explicitWorkers {
		if w := sp.st.Workers[wn]; w != nil {
			addWorker(w, w.Name, w.ID)
		} else {
			unknown = append(unknown, wn)
		}
	}
	if len(out) == 0 {
		return nil, unknown
	}
	return out, unknown
}

func (sp *Super) postReplyWithRemindAndSummary(thread, text, reID, worker string, opts []string, check bool, files []string, src SourceMeta, copyOpen, noCopyOpen bool, topic string, summary string, supersedes []string, remindSpec string, suggest string, scan *routerReplyGrounding, scope approvalScope) (*Entry, []string, string, string, error) {
	return sp.postReplyWithRemindSummaryAndWorkers(thread, text, reID, mergeWorkerNameInputs(worker, nil), opts, check, files, src, copyOpen, noCopyOpen, topic, summary, supersedes, remindSpec, suggest, scan, scope)
}

func (sp *Super) postReplyWithRemindSummaryAndWorkers(thread, text, reID string, explicitWorkers []string, opts []string, check bool, files []string, src SourceMeta, copyOpen, noCopyOpen bool, topic string, summary string, supersedes []string, remindSpec string, suggest string, scan *routerReplyGrounding, scope approvalScope) (*Entry, []string, string, string, error) {
	explicitWorkers = cleanWorkerNameList(explicitWorkers)
	worker := ""
	if len(explicitWorkers) == 1 {
		worker = explicitWorkers[0]
	}
	text = strings.TrimSpace(text)
	rawThread := strings.TrimSpace(thread)
	peerThreadFallback := strings.HasPrefix(rawThread, "peer:")
	if rawThread == "" || peerThreadFallback {
		thread = mainThread
	} else {
		thread = rawThread
	}
	if check && len(opts) > 0 {
		check = false
	}
	var suggestWarn string
	sg := cleanSuggest(suggest)
	if sg != "" && (len(opts) > 0 || check) {
		sg = ""
		suggestWarn = "--suggest ignored when --opt or --check is set"
	}
	remindSpec = strings.TrimSpace(remindSpec)
	fs := sp.persistReplyImageFiles(cleanFiles(files))
	sm := cleanSourceMeta(src)
	tp := cleanTopic(topic)
	sp.mu.Lock()
	now := sp.now()
	var remindNext time.Time
	if remindSpec != "" {
		var err error
		remindNext, err = parseSpec(remindSpec, now)
		if err != nil {
			sp.mu.Unlock()
			return nil, nil, "", "", err
		}
	}
	re, effReID, reWarn := sp.resolveReplyQuoteLocked(reID, tp)
	var workerWarn, resolvedWorker string
	if re == nil && strings.TrimSpace(reID) == "" {
		if len(explicitWorkers) == 1 {
			wn := explicitWorkers[0]
			re, workerWarn = sp.workerProvenanceQuoteLocked(wn, tp, true)
			if re != nil {
				resolvedWorker = wn
			}
		} else if len(explicitWorkers) == 0 && !peerThreadFallback {
			if sm.URL == "" && normalizeThreadID(thread) == mainThread {
				re = sp.autoExternalSourceQuoteLocked(now, tp)
			}
			if re == nil {
				if wn := sp.singleTurnWorkerLocked(thread, tp); wn != "" {
					re, _ = sp.workerProvenanceQuoteLocked(wn, tp, false)
					if re != nil {
						resolvedWorker = wn
					}
				}
			}
		}
	}
	var preExplicitReTrig *Trigger
	if reTrigID := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); reTrigID != "" {
		preExplicitReTrig = sp.findTriggerLocked(reTrigID)
	}
	reportWorkers, unknownWorkers := sp.resolveReplyReportWorkersLocked(re, preExplicitReTrig, explicitWorkers, resolvedWorker)
	if workerWarn == "" && len(unknownWorkers) > 0 {
		workerWarn = "--worker " + strings.Join(unknownWorkers, ", ") + " is not a worker I know; the reply went out without it"
	}
	primaryWorker := firstNonEmpty(worker, resolvedWorker)
	if primaryWorker == "" && len(reportWorkers) == 1 {
		primaryWorker = reportWorkers[0].Name
	}
	originChain := sp.replyOriginChainLocked(re, effReID, now)
	if strings.TrimSpace(reID) != "" && effReID != "" && tp != "" {
		if targetTopic := sp.explicitReplyTargetTopicLocked(re, effReID, originChain, now); targetTopic != "" && !topicsConflict(targetTopic, tp) {
			tp = targetTopic
		}
	}
	reFromFeishu := false
	for _, oid := range originChain {
		if ref := sp.findEntryLocked(oid); ref != nil && ref.Channel == feishuKind {
			reFromFeishu = true
			break
		}
	}
	if !reFromFeishu {
		if tid := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); tid != "" {
			if trig := sp.findTriggerLocked(tid); trig != nil && (trig.Source == "webhook:"+feishuKind || (trig.Source == "chat" && trig.From == feishuKind)) {
				reFromFeishu = true
			}
		}
	}
	var turnOrigin string
	if re == nil && strings.TrimSpace(reID) == "" && !peerThreadFallback {
		turnOrigin = sp.replyTurnOriginLocked(thread, tp)
	}
	peerRef, suppressMention := sp.peerReplyMetaLocked(effReID, re)
	if peerRef == "" && peerThreadFallback {
		peerRef = rawThread
	}
	var replyChannel string
	if !peerThreadFallback && peerRef == "" {
		replyChannel = sp.resolveReplyIMChannelLocked(thread, reID, effReID, primaryWorker, turnOrigin, re, now)
	}
	if replyChannel != "" && replyChannel != feishuKind {
		reFromFeishu = false
	} else if replyChannel == "" && reFromFeishu {
		replyChannel = feishuKind
	}
	externalOrigin := sp.isExternalReplyOriginLocked(thread, turnOrigin, re, effReID, originChain, sm, reFromFeishu || replyChannel != "", now)
	if sm.Label == "" {
		if circleLabel := sp.peerBroadcastSourceLabelLocked(effReID, re); circleLabel != "" {
			sm.Label = circleLabel
		}
	}
	e := &Entry{
		ID: sp.st.nextID("e"), Role: "collie", Thread: thread, Topic: tp, Text: text, At: now,
		Ref: peerRef, Re: re, ReportWorkers: reportWorkers, Options: opts, Files: fs, Check: check, Suggest: sg, ApprovalAction: scope.label,
		feishuOriginChain: originChain,
		replyChannel:      replyChannel,
	}
	if len(opts) > 0 && scope.action != "" {
		rec := sp.buildPendingApprovalTokenLocked(e, scope, now)
		db := sp.db
		writeFn := sp.approvalWriteFn
		if db != nil || writeFn != nil {
			// Persist the pending approval token outside sp.mu so slow disk fsync
			// never blocks hub readers/writers, while still failing closed before
			// publishing the approval card.
			sp.mu.Unlock()
			var err error
			if writeFn != nil {
				err = writeFn(db, rec)
			} else {
				err = writeApprovalToken(db, rec)
			}
			if err != nil {
				return nil, nil, "", "", fmt.Errorf("persist pending approval: %w", err)
			}
			sp.mu.Lock()
		}
		sp.recordIssuedApprovalTokenLocked(rec, now)
	}
	sp.publishEntryLocked(e, externalOrigin)
	if re == nil && reID == "" && thread == mainThread {
		e.TurnOrigin = turnOrigin
	}
	sp.routerErr = nil
	sp.routerRetries = 0
	sp.routerSilentAck = nil
	if re != nil && strings.TrimSpace(re.Entry) != "" {
		reIDClean := strings.TrimSpace(re.Entry)
		sp.clearSilentAckLocked(sp.findEntryLocked(reIDClean))
		sp.clearMissedEntryLocked(reIDClean)
	}
	var explicitReTrig *Trigger
	if reTrigID := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); reTrigID != "" {
		explicitReTrig = sp.findTriggerLocked(reTrigID)
		if explicitReTrig != nil {
			sp.markRouterTriggersHandledLocked([]string{explicitReTrig.ID}, now)
		}
	}
	if len(sp.routerTurnTriggers) > 0 {
		answeredNow, _ := sp.classifyChatTriggersLocked(sp.routerTurnTriggers, sp.routerAskedAt, sp.routerTurnDeliverAfter)
		if len(answeredNow) > 0 {
			answeredIDs := make([]string, 0, len(answeredNow))
			for _, t := range answeredNow {
				if t != nil && t.ID != "" && !sp.isTriggerPendingRouterAckLocked(t.ID) {
					answeredIDs = append(answeredIDs, t.ID)
				}
			}
			if len(answeredIDs) > 0 {
				sp.clearMissedForTriggersLocked(answeredIDs)
				if explicitReTrig == nil || explicitReTrig.Source == "chat" {
					sp.markRouterTriggersHandledLocked(answeredIDs, now)
				}
			}
		}
	}
	sp.cancelRouterRetryLocked()
	sp.clearBlockedTriggersLocked()
	sp.attributeTimerReplyLocked(reID, effReID, e.ID, text, sp.now())
	sp.attributeDreamSkillsReplyLocked(reID, effReID, e, sp.now())
	e.SourceLabel = sm.Label
	e.SourceURL = sm.URL
	e.SourceHandoff = sm.Handoff
	if copyOpen && !noCopyOpen {
		e.CopyOpen = true
	}
	if noCopyOpen {
		e.NoCopyOpen = true
	}
	if peerRef == "" {
		e.Grounding = sp.resolveReplyGroundingLocked(e, thread, effReID, worker, resolvedWorker, tp, scan)
	}
	var backbindID string
	if re != nil && re.Entry != "" {
		if ref := sp.findEntryLocked(re.Entry); ref != nil && (ref.Role == "user" || ref.Role == "collie") {
			backbindID = ref.ID
		}
	}
	if backbindID == "" {
		for _, oid := range originChain {
			if ref := sp.findEntryLocked(oid); ref != nil && (ref.Role == "user" || ref.Role == "collie") {
				backbindID = ref.ID
				break
			}
		}
	}
	if backbindID == "" && strings.TrimSpace(reID) == "" {
		switch {
		case re == nil:
			backbindID = turnOrigin
		default:
			backbindID = sp.replyTurnOriginLocked(thread, tp)
		}
	}
	if tp != "" && backbindID != "" {
		sp.bindEntryTopicLocked(backbindID, tp)
	}
	effectiveTopic := tp
	if effectiveTopic == "" {
		effectiveTopic = sp.effectiveEntryTopicDisplayLocked(e)
	}
	if effectiveTopic == "" {
		if tid := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); tid != "" {
			if trig := sp.findTriggerLocked(tid); trig != nil {
				if ttp := cleanTopic(trig.Topic); ttp != "" {
					effectiveTopic = ttp
					if trig.Source == "timer" && cleanTopic(e.Topic) == "" {
						e.Topic = ttp
					}
				}
			}
		}
	}
	if effectiveTopic == "" && strings.TrimSpace(reID) == "" && strings.TrimSpace(effReID) == "" {
		if trig := sp.uniquePureTimerTurnTriggerLocked(); trig != nil && trig.Source == "timer" {
			if ttp := cleanTopic(trig.Topic); ttp != "" {
				effectiveTopic = ttp
				if cleanTopic(e.Topic) == "" {
					e.Topic = ttp
				}
			}
		}
	}
	if backbindID == "" && strings.TrimSpace(reID) == "" && effectiveTopic != "" && re != nil {
		backbindID = sp.replyTurnOriginLocked(thread, effectiveTopic)
	}
	if sumClean := cleanTopicSummary(summary); sumClean != "" {
		metaKey := cleanTopicMetaKey(effectiveTopic)
		if metaKey == "" && normalizeThreadID(thread) == mainThread {
			startID := backbindID
			if startID == "" {
				startID = e.ID
			}
			var rootID string
			if startID != "" {
				if startEntry := sp.findEntryLocked(startID); startEntry != nil {
					rootID = resolveTodayEntryRoot(startEntry, sp.findEntryLocked)
				}
				if rootID == "" {
					rootID = startID
				}
			}
			metaKey = cleanTopicMetaKey(rootID)
		}
		if metaKey != "" {
			if sp.st.TopicMeta == nil {
				sp.st.TopicMeta = map[string]TopicMeta{}
			}
			cur := sp.st.TopicMeta[metaKey]
			cur.Summary = sumClean
			cur.UpdatedAt = now.UTC()
			sp.st.TopicMeta[metaKey] = cur
			sp.st.TopicMeta = normalizeTopicMeta(sp.st.TopicMeta)
			sp.changedLocked()
		}
	}
	backfilledWorkerTopic := false
	if peerRef == "" && normalizeThreadID(thread) == mainThread && (effectiveTopic != "" || backbindID != "") {
		reWorker := ""
		if re != nil && strings.TrimSpace(re.Worker) != "" {
			reWorker = strings.TrimSpace(re.Worker)
		} else if explicitReTrig != nil && explicitReTrig.Source == "worker" {
			if w := sp.workerForTriggerLocked(explicitReTrig); w != nil {
				reWorker = w.Name
			}
		} else if resolvedWorker != "" {
			reWorker = resolvedWorker
		}
		backfilledWorkerTopic = sp.backfillMentionedBareWorkersLocked(thread, text, effectiveTopic, backbindID, reWorker, sp.now())
	}
	effectiveWorkerLabel := sp.effectiveEntryWorkerLabelLocked(e)
	if effectiveWorkerLabel == "" && resolvedWorker != "" {
		effectiveWorkerLabel = sp.readableWorkerLabelLocked(resolvedWorker)
	}
	if effectiveWorkerLabel == "" {
		if tid := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); tid != "" {
			if trig := sp.findTriggerLocked(tid); trig != nil && trig.Source == "worker" {
				if w := sp.workerForTriggerLocked(trig); w != nil {
					effectiveWorkerLabel = sp.readableWorkerLabelLocked(w.Name)
				}
			}
		}
	}
	if len(sp.notifyBuf) > 0 && sp.notifyBuf[len(sp.notifyBuf)-1].entryID == e.ID {
		if effectiveTopic != "" {
			sp.notifyBuf[len(sp.notifyBuf)-1].topic = effectiveTopic
		}
		if effectiveWorkerLabel != "" {
			sp.notifyBuf[len(sp.notifyBuf)-1].workerLabel = effectiveWorkerLabel
		}
	}
	if suppressMention {
		e.suppressFeishuMention = true
		if len(sp.notifyBuf) > 0 && sp.notifyBuf[len(sp.notifyBuf)-1].entryID == e.ID {
			sp.notifyBuf[len(sp.notifyBuf)-1].suppressMention = true
		}
	}
	instantFeishu := (e.replyChannel == "" || e.replyChannel == feishuKind) && sp.feishu != nil && sp.feishu.ShouldInstantSync(e, reFromFeishu)
	instantOther := sp.integrations != nil && sp.integrations.ShouldInstantSyncEntry(e)
	instant := sp.integrations != nil && (instantFeishu || instantOther)
	queuedInstant := instant && sp.reserveInstantNoticeLocked(e.ID)
	// Explicit supersession declared via `collie reply --supersedes` runs first
	// so automatic hooks do not double-process or double-sync the same cards.
	explicitSupersededIDs := sp.supersedeExplicitOnWriteLocked(e, supersedes, now)
	// #t17087: a new option card that duplicates an open card in the same
	// thread auto-supersedes the older one(s) before the snapshot is served.
	supersededIDs := sp.supersedeDuplicatesOnWriteLocked(e)
	var topicSupersededIDs []string
	if len(opts) > 0 {
		// Same-topic option iteration: when Collie posts a newer --opt card in
		// a named topic after human progression (regular follow-up or a <=5m
		// burst-inverted user turn), upgrade older open/receded --opt cards in
		// that same topic to "superseded" pointing to this new card.
		topicSupersededIDs = sp.supersedeTopicProgressedOptionsLocked(e, now)
	}
	var timerID string
	if remindSpec != "" {
		tm := &Timer{
			ID:      sp.st.nextID("m"),
			Spec:    remindSpec,
			Thread:  thread,
			Topic:   effectiveTopic,
			Text:    pendingEntrySummary(e, opts),
			For:     e.ID,
			NextRun: remindNext,
			Enabled: true,
			Owner:   "collie",
		}
		sp.st.Timers = append(sp.st.Timers, tm)
		timerID = tm.ID
		sp.changedLocked()
	}
	seenURL := sp.seenURL
	eCopy := *e
	eCopy.Suggest = ""
	if cleanTopic(eCopy.Topic) == "" && effectiveTopic != "" {
		eCopy.Topic = effectiveTopic
	}
	if strings.TrimSpace(eCopy.feishuWorkerLabel) == "" && effectiveWorkerLabel != "" {
		eCopy.feishuWorkerLabel = effectiveWorkerLabel
	}
	wroteMessages := tp != "" || cleanTopic(e.Topic) != "" || backfilledWorkerTopic || e.Check || timerID != "" || len(explicitSupersededIDs) > 0
	hasOffWindow := len(sp.st.offWindowEntries) > 0
	dir := sp.dir
	sp.mu.Unlock()
	if wroteMessages && dir != "" {
		sp.writeMessages()
	}
	if instant {
		link := sp.resolveJumpLink(seenURL, "")
		go sp.sendInstantReply(&eCopy, link, queuedInstant)
	}
	if (scope.label != "" || timerID != "" || len(explicitSupersededIDs) > 0 || len(supersededIDs) > 0 || len(topicSupersededIDs) > 0 || hasOffWindow) && sp.db != nil {
		// Save scoped cards, linked reminders, off-window entry mutations, and supersession receipts promptly.
		sp.flush()
	}
	if sp.integrations != nil {
		if len(explicitSupersededIDs) > 0 {
			summary := "已被新的回复顶替"
			for _, id := range explicitSupersededIDs {
				id := id
				go sp.integrations.SyncResolved(context.Background(), id, summary, "")
			}
		}
		if len(supersededIDs) > 0 {
			summary := "相同选项组已被更新的重复提问自动顶替"
			for _, id := range supersededIDs {
				id := id
				go sp.integrations.SyncResolved(context.Background(), id, summary, "")
			}
		}
		if len(topicSupersededIDs) > 0 {
			summary := "已被同话题更新的选项提问自动顶替"
			for _, id := range topicSupersededIDs {
				id := id
				go sp.integrations.SyncResolved(context.Background(), id, summary, "")
			}
		}
	}
	var warnParts []string
	if reWarn != "" {
		warnParts = append(warnParts, reWarn)
	} else if strings.TrimSpace(reID) != "" && re == nil && effReID == "" {
		warnParts = append(warnParts, "--re "+reID+" is not an event or message I know; the reply went out without it")
	}
	if workerWarn != "" {
		warnParts = append(warnParts, workerWarn)
	}
	if suggestWarn != "" {
		warnParts = append(warnParts, suggestWarn)
	}
	warn := strings.Join(warnParts, "; ")
	return e, explicitSupersededIDs, timerID, warn, nil
}

// notifyEventImmediate records an actionable system event on thread and,
// whenever Feishu WS fallback delivery is configured, mirrors it immediately
// via OutboundIntegration (bypassing the 20s batch delay and 75s browser-seen
// silence so high-priority events like incoming pal requests still trigger a
// mobile push with <at>). The notice stays in notifyBuf so batch delivery can
// handle the remaining channels and send to Feishu if mirroring fails.
func (sp *Super) notifyEventImmediate(thread, text, ref, tone, fallbackBaseURL string) *Entry {
	if sp == nil {
		return nil
	}
	if thread == "" {
		thread = mainThread
	}
	sp.mu.Lock()
	e := sp.addEntryLocked("event", thread, text, ref, tone)
	instantFeishu := sp.feishu != nil && sp.feishu.CanSendFallback()
	instantOther := sp.integrations != nil && sp.integrations.ShouldInstantEvent("")
	instant := sp.integrations != nil && (instantFeishu || instantOther)
	queuedInstant := instant && sp.reserveInstantNoticeLocked(e.ID)
	seenURL := sp.seenURL
	eCopy := *e
	eCopy.instantBroadcast = instantOther
	if cleanTopic(eCopy.Topic) == "" {
		eCopy.Topic = sp.effectiveEntryTopicDisplayLocked(e)
	}
	if strings.TrimSpace(eCopy.feishuWorkerLabel) == "" {
		eCopy.feishuWorkerLabel = sp.effectiveEntryWorkerLabelLocked(e)
	}
	sp.mu.Unlock()
	if instant {
		link := sp.resolveJumpLink(seenURL, fallbackBaseURL)
		go sp.sendInstantReply(&eCopy, link, queuedInstant)
	}
	return e
}

func (sp *Super) latestEntryIDByRefLocked(ref string) string {
	if ref == "" {
		return ""
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i].Ref == ref {
			return sp.st.Entries[i].ID
		}
	}
	return ""
}

func (sp *Super) threadLocked(id string) *Thread {
	th := sp.st.Threads[id]
	if th == nil {
		th = &Thread{ID: id, Subscribers: []string{}, Triggers: []string{}}
		sp.st.Threads[id] = th
	}
	return th
}

// Ingest puts one trigger in the inbox after the fast-path policy check.
// It returns the trigger (nil when it was a duplicate).
func (sp *Super) Ingest(source, thread, from, text, key, target, ref string, meta ...map[string]string) *Trigger {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.ingestLocked(source, thread, from, text, key, target, ref, meta...)
}

// IngestIntegration puts an active-integration trigger in the inbox with an
// explicit action override (e.g. "respond") so user-enabled integrations are
// not downgraded by default webhook policies.
func (sp *Super) IngestIntegration(source, thread, from, text, key, target, ref, action string, meta ...map[string]string) *Trigger {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	t := sp.ingestLocked(source, thread, from, text, key, target, ref, meta...)
	if t == nil {
		return nil
	}
	if action != "" {
		t.Action = action
		if action == "ignore" {
			t.Status = "ignored"
		} else {
			t.Status = "queued"
		}
		sp.changedLocked()
	}
	return t
}

// IngestNotify records a notify-only integration event in the inbox without
// waking Router (status="done") and posts a concise summary to the user stream
// and configured notification channels.
func (sp *Super) IngestNotify(source, thread, from, text, key, ref, summary, tone string, meta ...map[string]string) *Trigger {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.ingestNotifyLocked(source, thread, from, text, key, ref, summary, tone, meta...)
}

func (sp *Super) ingestNotifyLocked(source, thread, from, text, key, ref, summary, tone string, meta ...map[string]string) *Trigger {
	if key != "" {
		for i := len(sp.st.Triggers) - 1; i >= 0 && i > len(sp.st.Triggers)-400; i-- {
			if sp.st.Triggers[i].Key == key {
				return nil
			}
		}
	}
	if thread == "" {
		thread = mainThread
	}
	t := &Trigger{
		ID: sp.st.nextID("t"), Source: source, Thread: thread, From: from, Text: text,
		At: time.Now(), Action: "notify", Status: "done", Key: key, Ref: ref,
	}
	if len(meta) > 0 {
		t.Meta = maps.Clone(meta[0])
	}
	sp.st.Triggers = append(sp.st.Triggers, t)
	th := sp.threadLocked(thread)
	th.LastAt = t.At
	th.Triggers = append(th.Triggers, t.ID)

	sum := strings.TrimSpace(summary)
	if sum == "" {
		sum = clip(oneLine(text), 220)
	}
	if tone == "" {
		tone = "info"
	}
	e := sp.addEntryLocked("event", mainThread, sum, ref, tone)
	t.Entry = e.ID
	if tone == "info" {
		// addEntryLocked only auto-queues error/blocked events; notify-only
		// summaries should still reach Feishu/webhook outbox when away.
		sp.queueNotifyLocked("event", sum, tone, nil, false)
		if n := len(sp.notifyBuf); n > 0 {
			sp.notifyBuf[n-1].entryID = e.ID
			sp.notifyBuf[n-1].topic = sp.effectiveEntryTopicDisplayLocked(e)
			sp.notifyBuf[n-1].workerLabel = sp.effectiveEntryWorkerLabelLocked(e)
		}
	}
	sp.changedLocked()
	return t
}

func (sp *Super) peerReplyMetaLocked(reID string, re *Quote) (peerRef string, suppressMention bool) {
	if tid := strings.TrimPrefix(strings.TrimSpace(reID), "#"); tid != "" {
		if trig := sp.findTriggerLocked(tid); trig != nil && strings.HasPrefix(trig.Source, "peer:") {
			if strings.HasPrefix(trig.Thread, "peer:") {
				peerRef = trig.Thread
			}
			if peerTriggerKind(trig) == "fyi" {
				suppressMention = true
			}
			return peerRef, suppressMention
		}
	}
	if re != nil && re.Entry != "" {
		if refEntry := sp.findEntryLocked(re.Entry); refEntry != nil && strings.HasPrefix(refEntry.Ref, "peer:") {
			peerRef = refEntry.Ref
			for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
				trig := sp.st.Triggers[i]
				if trig.Entry == refEntry.ID && strings.HasPrefix(trig.Source, "peer:") {
					if peerTriggerKind(trig) == "fyi" {
						suppressMention = true
					}
					return peerRef, suppressMention
				}
			}
			if rdb := sp.readDB(); rdb != nil {
				peerID, _, _ := strings.Cut(strings.TrimPrefix(peerRef, "peer:"), ":")
				var kind string
				if rdb.QueryRow("SELECT kind FROM peer_messages WHERE peer_id=? AND entry_id=? AND direction='in'", peerID, refEntry.ID).Scan(&kind) == nil {
					return peerRef, kind == "fyi"
				}
			}
			if refEntry.Role == "event" {
				header, _, _ := strings.Cut(refEntry.Text, "：")
				if strings.HasSuffix(header, "发来知会") || strings.Contains(header, "发来知会（#") {
					suppressMention = true
				}
			}
		}
	}
	return peerRef, suppressMention
}

func (sp *Super) peerBroadcastSourceLabelLocked(reID string, re *Quote) string {
	formatLabel := func(name string) string {
		name = strings.TrimSpace(name)
		if name == "" {
			return ""
		}
		return cleanSourceLabel("狗友圈 · " + name)
	}
	if tid := strings.TrimPrefix(strings.TrimSpace(reID), "#"); tid != "" {
		if trig := sp.findTriggerLocked(tid); trig != nil && strings.HasPrefix(trig.Source, "peer:") {
			if lbl := formatLabel(trig.Meta[triggerMetaCircleName]); lbl != "" {
				return lbl
			}
		}
	}
	if re != nil && re.Entry != "" {
		for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
			trig := sp.st.Triggers[i]
			if trig != nil && trig.Entry == re.Entry && strings.HasPrefix(trig.Source, "peer:") {
				if lbl := formatLabel(trig.Meta[triggerMetaCircleName]); lbl != "" {
					return lbl
				}
			}
		}
	}
	return ""
}
