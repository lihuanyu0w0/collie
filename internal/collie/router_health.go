package collie

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	routerHealthActive = "active"
	routerHealthSlow   = "slow"
	routerHealthStuck  = "stuck"

	routerSlowSilencePct  = 30
	routerStuckSilencePct = 60
	// When no local child process is active, cap slow/stuck thresholds so
	// upstream silence surfaces at <=2m / <=5m without changing the conservative
	// automatic Esc interrupt threshold (StallMinutes).
	routerUpstreamSlowCap  = 2 * time.Minute
	routerUpstreamStuckCap = 5 * time.Minute
	// routerMinScreenSamples requires at least two progress samples before
	// escalating silence to slow/stuck, preventing false positives right
	// after a Hub restart or fresh turn start.
	routerMinScreenSamples = 2
)

var (
	errRouterNotLive      = errors.New("router is not currently running")
	errRouterNotWorking   = errors.New("router is not currently busy")
	errRouterNudgeBusy    = errors.New("router interrupt is already in progress")
	errRouterNudgeBlocked = errors.New("router cannot be interrupted during handover, dream, or update")
)

type routerHealthSnap struct {
	TurnStartedAt  *time.Time
	LastProgressAt *time.Time
	StallMinutes   int
	Health         string
	Nudged         bool
}

func maxTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	if b.IsZero() || !b.After(a) {
		return a
	}
	return b
}

func routerSilenceThresholds(stallMinutes int, localWork bool) (slowSilent, stuckSilent time.Duration) {
	if stallMinutes <= 0 {
		return 0, 0
	}
	stall := time.Duration(stallMinutes) * time.Minute
	slowSilent = stall * routerSlowSilencePct / 100
	stuckSilent = stall * routerStuckSilencePct / 100
	if !localWork {
		if slowSilent > routerUpstreamSlowCap {
			slowSilent = routerUpstreamSlowCap
		}
		if stuckSilent > routerUpstreamStuckCap {
			stuckSilent = routerUpstreamStuckCap
		}
	}
	return slowSilent, stuckSilent
}

// computeRouterHealth derives the discrete 3-tier health state ("active" | "slow" | "stuck")
// from the router's turn start time and watchRouter's progress heartbeat,
// assuming no local child process is active.
func computeRouterHealth(
	status string,
	alive, dreaming, handover, retrying, staleWorking, nudged, stallFlag bool,
	askedAt, workingSince, lastScreenAt, hubStartAt time.Time,
	screenSamples, stallMinutes int,
	now time.Time,
) routerHealthSnap {
	return computeRouterHealthWithLocalWork(
		status,
		alive, dreaming, handover, retrying, staleWorking, nudged, stallFlag,
		false,
		askedAt, workingSince, lastScreenAt, hubStartAt,
		screenSamples, stallMinutes,
		now,
	)
}

// computeRouterHealthWithLocalWork derives the discrete 3-tier health state
// ("active" | "slow" | "stuck"). When localWork is false and StallMinutes > 0,
// slow/stuck silence thresholds are capped at min(30% stall, 2m) and
// min(60% stall, 5m); when localWork is true, full 30%/60% thresholds apply.
func computeRouterHealthWithLocalWork(
	status string,
	alive, dreaming, handover, retrying, staleWorking, nudged, stallFlag, localWork bool,
	askedAt, workingSince, lastScreenAt, hubStartAt time.Time,
	screenSamples, stallMinutes int,
	now time.Time,
) routerHealthSnap {
	if stallMinutes < 0 {
		stallMinutes = 0
	}
	out := routerHealthSnap{StallMinutes: stallMinutes}
	if !alive || dreaming || handover || staleWorking {
		return out
	}
	if status != "working" && !retrying {
		return out
	}

	turnStart := askedAt
	if turnStart.IsZero() {
		turnStart = workingSince
	}
	if !turnStart.IsZero() {
		ts := turnStart
		out.TurnStartedAt = &ts
	}

	sampled := !lastScreenAt.IsZero() && screenSamples >= routerMinScreenSamples
	progressAt := lastScreenAt
	if progressAt.IsZero() {
		progressAt = maxTime(turnStart, hubStartAt)
	}
	if !progressAt.IsZero() {
		pa := progressAt
		out.LastProgressAt = &pa
	}

	silentBase := progressAt
	if !hubStartAt.IsZero() && (silentBase.IsZero() || silentBase.Before(hubStartAt)) {
		silentBase = hubStartAt
	}
	var silent time.Duration
	if !silentBase.IsZero() && now.After(silentBase) {
		silent = now.Sub(silentBase)
	}

	slowSilent, stuckSilent := routerSilenceThresholds(stallMinutes, localWork)

	out.Nudged = nudged
	switch {
	case stallFlag || (sampled && stuckSilent > 0 && silent >= stuckSilent) || (nudged && sampled && slowSilent > 0 && silent >= slowSilent):
		out.Health = routerHealthStuck
	case retrying || (sampled && slowSilent > 0 && silent >= slowSilent):
		out.Health = routerHealthSlow
	default:
		out.Health = routerHealthActive
	}
	return out
}

func (sp *Super) routerHealthLocked(routerAlive bool, routerStatus string, retrying bool, now time.Time) routerHealthSnap {
	if sp == nil || sp.st == nil {
		return routerHealthSnap{}
	}
	var m screenMark
	if sp.lastScreen != nil {
		m = sp.lastScreen[routerName]
	}
	hubStart := sp.hubStartAt
	if hubStart.IsZero() {
		hubStart = sp.gc.startedAt
	}
	return computeRouterHealthWithLocalWork(
		routerStatus,
		routerAlive,
		sp.dream != nil,
		sp.handover != nil,
		retrying,
		sp.routerStaleWorking,
		sp.routerNudged,
		m.flag,
		sp.routerLocalWork,
		sp.routerAskedAt,
		sp.routerWorkingSince,
		m.since,
		hubStart,
		sp.routerScreenSamples,
		sp.st.Settings.StallMinutes,
		now,
	)
}

// routerHealthDigest returns only the discrete router health enum ("", "active",
// "slow", "stuck") for stateBroadcaster's superLiveDigest so SSE pushes
// immediately on tier transitions with zero per-second churn.
func (sp *Super) routerHealthDigest(live map[string]liveAgent, now time.Time) string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return ""
	}
	lr, alive := live[routerName]
	status := "asleep"
	if alive {
		status = lr.Status
	} else if sp.routerLaunching {
		status = "starting"
	}
	if sp.dream != nil {
		status = "dreaming"
	}
	retrying := sp.routerRetrying && alive && sp.dream == nil && sp.handover == nil && (status == "idle" || status == "done")
	if retrying {
		status = "working"
	}
	return sp.routerHealthLocked(alive, status, retrying, now).Health
}

// NudgeRouter manually interrupts a live working router pane (or resumes a
// retrying turn after cancelling its backoff timer) and synchronously surfaces
// any herdr send/prompt error to the HTTP caller.
func (sp *Super) NudgeRouter(ctx context.Context) error {
	if sp == nil || sp.s == nil || sp.s.herdr == nil {
		return errRouterNotLive
	}
	live, _, ok := sp.routerTickSnapshot(ctx)
	if !ok {
		return errRouterNotLive
	}
	a, alive := live[routerName]
	if !alive || a.Pane == "" {
		return errRouterNotLive
	}

	sp.mu.Lock()
	if sp.hubUpdating || sp.handoverBusyLocked() || sp.dream != nil {
		sp.mu.Unlock()
		return errRouterNudgeBlocked
	}
	if sp.routerNudgeInFlight != nil {
		sp.mu.Unlock()
		return errRouterNudgeBusy
	}
	if sp.routerStaleWorking {
		sp.mu.Unlock()
		return errRouterNotWorking
	}
	if a.Status != "working" && !sp.routerRetrying {
		sp.mu.Unlock()
		return errRouterNotWorking
	}
	if sp.routerRetrying {
		// Cancel any pending silent-retry timer so manual resume never double-prompts.
		sp.cancelRouterRetryLocked()
	}
	now := sp.now()
	mins := 0
	if m, has := sp.lastScreen[routerName]; has && !m.since.IsZero() && now.After(m.since) {
		mins = int(now.Sub(m.since).Minutes())
	} else if !sp.routerAskedAt.IsZero() && now.After(sp.routerAskedAt) {
		mins = int(now.Sub(sp.routerAskedAt).Minutes())
	}
	if mins < 1 {
		mins = 1
	}
	sendEsc := a.Status == "working"
	attempt := a
	sp.routerNudgeInFlight = &attempt
	sp.hubDeliveries++
	sp.changedLocked()
	sp.mu.Unlock()

	return sp.runRouterNudge(ctx, &attempt, mins, true, sendEsc)
}

// ---------------------------------------------------------------- lightweight per-topic busy timing

type topicBusyMap struct {
	byEntry  map[string]time.Time
	byTopic  map[string]time.Time
	byWorker map[string]time.Time
}

func putEarlierTime(m *map[string]time.Time, key string, at time.Time) {
	if key == "" {
		return
	}
	if *m == nil {
		*m = map[string]time.Time{}
	}
	if prev, ok := (*m)[key]; !ok || (!at.IsZero() && (prev.IsZero() || at.Before(prev))) {
		(*m)[key] = at
	}
}

func topicBusyFromProcessing(processing map[string]bool) topicBusyMap {
	if len(processing) == 0 {
		return topicBusyMap{}
	}
	out := topicBusyMap{byEntry: make(map[string]time.Time, len(processing))}
	for id, ok := range processing {
		if ok && id != "" {
			out.byEntry[id] = time.Time{}
		}
	}
	return out
}

// topicRouterBusy collects busy timestamps for active human chat entries plus
// explicitly-attributed worker/topic-timer triggers in the active turn, without
// leaking global unattributed triggers across topics.
func (m routerMessageView) topicRouterBusy(
	st *State,
	history messageHistory,
	router routerView,
	msgStates map[string]MsgStateView,
	retrying bool,
) topicBusyMap {
	var out topicBusyMap
	for eid, ms := range msgStates {
		if ms.State == "processing" && eid != "" {
			putEarlierTime(&out.byEntry, eid, ms.Since)
		}
	}

	routerActiveTurn := retrying || len(m.pendingAckIDs) > 0 || len(m.delivering) > 0 ||
		(!m.askedAt.IsZero() && router.Alive && !router.Dreaming && !router.Handover &&
			(router.Status == "working" || router.Status == "starting"))
	if !routerActiveTurn || st == nil {
		return out
	}

	seen := map[string]bool{}
	var activeIDs []string
	addID := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			activeIDs = append(activeIDs, id)
		}
	}
	for id := range m.delivering {
		addID(id)
	}
	for _, id := range m.pendingAckIDs {
		addID(id)
	}
	for _, id := range m.turnTriggers {
		addID(id)
	}

	hasTurnReplyFor := func(afterNum int64, tk, origID, wName string) bool {
		for i := len(st.Entries) - 1; i >= 0; i-- {
			e := st.Entries[i]
			if e == nil {
				continue
			}
			// Prefer the monotonic delivery watermark when available so a
			// mid-turn nudge refreshing m.askedAt never hides an earlier reply.
			if afterNum > 0 {
				if en := idNum(e.ID); en > 0 && en <= afterNum {
					break
				}
			} else if !m.askedAt.IsZero() && !e.At.IsZero() && e.At.Before(m.askedAt) {
				break
			}
			if !isCollieChatReplyEntry(e) || normalizeThreadID(e.Thread) != mainThread {
				continue
			}
			if wName != "" && e.Re != nil && strings.TrimSpace(e.Re.Worker) == wName {
				return true
			}
			if origID != "" && e.Re != nil && strings.TrimSpace(e.Re.Entry) == origID {
				return true
			}
			if tk != "" && normalizeTopicKey(history.topic(e)) == tk {
				return true
			}
		}
		return false
	}

	for _, tid := range activeIDs {
		t := history.trigger(tid)
		if t == nil || t.Status == "ignored" || t.Source == "chat" || normalizeThreadID(t.Thread) != mainThread {
			continue
		}
		if !m.delivering[t.ID] && !deliveredToRouter(t) {
			continue
		}
		since := m.askedAt
		if since.IsZero() {
			since = t.At
		}
		var afterNum int64
		if m.deliverAfter != nil {
			afterNum = m.deliverAfter[t.ID]
		}

		switch {
		case t.Source == "worker" || (t.Source == "system" && t.From == "watchdog"):
			wName := firstNonEmpty(strings.TrimSpace(t.Ref), strings.TrimSpace(t.From))
			tp := cleanTopic(t.Topic)
			origID := ""
			if wName != "" && st.Workers != nil {
				if w := st.Workers[wName]; w != nil {
					origID = strings.TrimSpace(w.OriginEntry)
					if tp == "" {
						tp = cleanTopic(w.Topic)
					}
					if tp == "" && origID != "" {
						if orig := history.entry(origID); orig != nil {
							tp = cleanTopic(history.topic(orig))
						}
					}
				}
			}
			tk := normalizeTopicKey(tp)
			if (tk == "" && origID == "" && wName == "") || hasTurnReplyFor(afterNum, tk, origID, wName) {
				continue
			}
			if tk != "" {
				putEarlierTime(&out.byTopic, tk, since)
			} else if origID != "" {
				putEarlierTime(&out.byEntry, origID, since)
			} else if wName != "" {
				putEarlierTime(&out.byWorker, wName, since)
			}
		case t.Source == "timer":
			tk := normalizeTopicKey(cleanTopic(t.Topic))
			if tk == "" || hasTurnReplyFor(afterNum, tk, "", "") {
				continue
			}
			putEarlierTime(&out.byTopic, tk, since)
		}
	}
	return out
}

// routerThinkingTopics collects deduplicated sorted normalized topic keys and
// root entry IDs for active chat-turn processing or queued human chat.
// Returns nil when neither a chat turn nor queued human chat is active (so
// idle snapshots omit thinking_topics). Returns a non-nil pointer (possibly
// pointing to []) while chat thinking or queued chat is active, letting
// topic-filtered views suppress #super-working for unrelated topics or untagged
// general messages while keeping backward compatibility with older hubs.
func routerThinkingTopics(
	st *State,
	history messageHistory,
	router routerView,
	msgStates map[string]MsgStateView,
	topicBusy topicBusyMap,
	groups []SuperTopicView,
) *[]string {
	chatWorking := !router.Replied && !router.Dreaming && !router.Handover &&
		router.TurnKind == "chat" && (router.Status == "working" || router.Status == "starting")
	queuedChat := router.QueuedChat && !router.Dreaming && !router.Handover
	if !chatWorking && !queuedChat {
		return nil
	}

	groupByEntry := make(map[string]*SuperTopicView, len(groups)*2)
	groupByTopic := make(map[string]*SuperTopicView, len(groups))
	groupByWorker := make(map[string][]*SuperTopicView)
	for i := range groups {
		g := &groups[i]
		if g.RootID != "" {
			groupByEntry[g.RootID] = g
		}
		for _, id := range g.EntryIDs {
			if id != "" {
				groupByEntry[id] = g
			}
		}
		if tk := normalizeTopicKey(g.Topic); tk != "" {
			groupByTopic[tk] = g
		}
		for name, link := range g.WorkerLinks {
			if link.Owns && name != "" {
				groupByWorker[name] = append(groupByWorker[name], g)
			}
		}
	}

	seen := map[string]bool{}
	out := []string{}
	add := func(raw string) {
		k := normalizeTopicKey(raw)
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	addGroup := func(g *SuperTopicView) {
		if g == nil {
			return
		}
		if tk := normalizeTopicKey(g.Topic); tk != "" {
			add(tk)
		}
		if rid := strings.TrimSpace(g.RootID); rid != "" {
			add(rid)
		}
	}
	addEntry := func(eid string) {
		eid = strings.TrimSpace(eid)
		if eid == "" {
			return
		}
		if g := groupByEntry[eid]; g != nil {
			addGroup(g)
			return
		}
		add(eid)
		if history.entry != nil {
			if u := history.entry(eid); u != nil {
				if history.topic != nil {
					if tp := cleanTopic(history.topic(u)); tp != "" {
						add(tp)
						if g := groupByTopic[normalizeTopicKey(tp)]; g != nil {
							addGroup(g)
						}
					}
				}
				if u.Re != nil {
					if pe := strings.TrimSpace(u.Re.Entry); pe != "" {
						if pg := groupByEntry[pe]; pg != nil {
							addGroup(pg)
						}
					}
				}
			}
		}
	}

	for eid, ms := range msgStates {
		if eid == "" || ms.State == "missed" || ms.Reason == "auth" {
			continue
		}
		if ms.State == "processing" || (queuedChat && ms.State == "queued") {
			addEntry(eid)
		}
	}
	if queuedChat && st != nil {
		for _, t := range st.Triggers {
			if t == nil || t.Status != "queued" || t.Source != "chat" || normalizeThreadID(t.Thread) != mainThread {
				continue
			}
			if len(t.Targets) > 0 && !slices.Contains(t.Targets, routerName) {
				continue
			}
			if eid := chatTriggerEntryID(t); eid != "" {
				addEntry(eid)
			} else if tp := cleanTopic(t.Topic); tp != "" {
				add(tp)
				if g := groupByTopic[normalizeTopicKey(tp)]; g != nil {
					addGroup(g)
				}
			}
		}
	}
	if chatWorking {
		for eid := range topicBusy.byEntry {
			addEntry(eid)
		}
		for tk := range topicBusy.byTopic {
			add(tk)
			if g := groupByTopic[tk]; g != nil {
				addGroup(g)
			}
		}
		for wName := range topicBusy.byWorker {
			for _, g := range groupByWorker[wName] {
				addGroup(g)
			}
		}
	}

	sort.Strings(out)
	return &out
}
