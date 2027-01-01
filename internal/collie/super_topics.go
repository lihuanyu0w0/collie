package collie

import (
	"regexp"
	"strings"
	"time"
)

func (sp *Super) entryOriginFromTriggerLocked(t *Trigger, depth int) string {
	if t == nil || depth > 4 {
		return ""
	}
	switch t.Source {
	case "chat":
		if eid := strings.TrimSpace(t.Ref); eid != "" {
			return eid
		}
		if eid := strings.TrimSpace(t.Entry); eid != "" {
			return eid
		}
		return ""
	case "worker":
		name := strings.TrimSpace(t.Ref)
		if name == "" {
			name = strings.TrimSpace(t.From)
		}
		if w := sp.workerForEventLocked(name, t.At); w != nil {
			return strings.TrimSpace(w.OriginEntry)
		}
		return ""
	default:
		return ""
	}
}

func (sp *Super) resolveSpawnOriginLocked(thread, name, by, resume, explicitOrigin string) string {
	explicitOrigin = strings.TrimSpace(explicitOrigin)
	var prevOrigin string
	if resume != "" {
		if old := sp.st.Workers[name]; old != nil && strings.TrimSpace(old.OriginEntry) != "" {
			prevOrigin = strings.TrimSpace(old.OriginEntry)
		} else {
			var best *Worker
			for _, cand := range sp.st.Workers {
				if cand == nil || cand.Session != resume || strings.TrimSpace(cand.OriginEntry) == "" {
					continue
				}
				if best == nil || cand.CreatedAt.After(best.CreatedAt) || (cand.CreatedAt.Equal(best.CreatedAt) && cand.Name < best.Name) {
					best = cand
				}
			}
			if best != nil {
				prevOrigin = strings.TrimSpace(best.OriginEntry)
			}
		}
	}
	switch {
	case explicitOrigin != "":
		return sp.resolveExplicitOriginLocked(explicitOrigin)
	case by == "" || isRouterCreatedBy(by):
		if captured, _ := sp.captureActiveOriginLocked(thread); captured != "" {
			return captured
		}
		// On resume without an explicit --origin, keep the worker's prior
		// origin whenever auto-capture returns empty (e.g. a multi-topic
		// router batch hitting the ambiguity guard or a non-chat turn) so
		// existing topic ownership is never silently wiped out.
		return prevOrigin
	default:
		return prevOrigin
	}
}

func (sp *Super) workerTopicLocked(name string) string {
	if sp == nil || sp.st == nil || name == "" {
		return ""
	}
	w := sp.st.Workers[name]
	if w == nil {
		return ""
	}
	if tp := cleanTopic(w.Topic); tp != "" {
		return tp
	}
	if orig := sp.findEntryLocked(w.OriginEntry); orig != nil {
		return cleanTopic(orig.Topic)
	}
	return ""
}

// effectiveEntryTopicDisplayLocked resolves e's display topic title (preserving
// original casing after cleanTopic) by checking e.Topic first, then its quoted
// or referenced worker's topic (and OriginEntry), then walking its Re.Entry and
// pre-resolved origin chain (cycle-safe, bounded depth). Returns "" when untagged.
func (sp *Super) effectiveEntryTopicDisplayLocked(e *Entry) string {
	if sp == nil || sp.st == nil {
		if e != nil {
			return cleanTopic(e.Topic)
		}
		return ""
	}
	return effectiveEntryTopicDisplay(e, sp.st.Workers, sp.findEntryLocked)
}

func effectiveEntryTopicDisplay(e *Entry, workers map[string]*Worker, entry func(string) *Entry) string {
	if e == nil {
		return ""
	}
	if tp := cleanTopic(e.Topic); tp != "" {
		return tp
	}
	seenEntries := map[string]bool{}
	if e.ID != "" {
		seenEntries[e.ID] = true
	}
	seenWorkers := map[string]bool{}

	var walkEntry func(cur *Entry, depth int) string
	walkWorker := func(name string, at time.Time, depth int) string {
		name = strings.TrimSpace(name)
		if name == "" || depth > 64 || seenWorkers[name] {
			return ""
		}
		w := workers[name]
		if w == nil || workerStartedAfterEvent(w, at, entry) {
			return ""
		}
		seenWorkers[name] = true
		if tp := cleanTopic(w.Topic); tp != "" {
			return tp
		}
		if origID := strings.TrimSpace(w.OriginEntry); origID != "" && !seenEntries[origID] {
			seenEntries[origID] = true
			if orig := entry(origID); orig != nil {
				return walkEntry(orig, depth+1)
			}
		}
		return ""
	}
	walkEntry = func(cur *Entry, depth int) string {
		if cur == nil || depth > 64 {
			return ""
		}
		if tp := cleanTopic(cur.Topic); tp != "" {
			return tp
		}
		if cur.Re != nil && cur.Re.Worker != "" {
			if tp := walkWorker(cur.Re.Worker, quotedWorkerEventAt(cur.Re, cur.At, entry), depth+1); tp != "" {
				return tp
			}
		}
		if cur.Role == "event" && isWorkerEntryRef(cur.Ref) {
			if tp := walkWorker(cur.Ref, cur.At, depth+1); tp != "" {
				return tp
			}
		}
		if cur.Re != nil && cur.Re.Entry != "" && !seenEntries[cur.Re.Entry] {
			seenEntries[cur.Re.Entry] = true
			if parent := entry(cur.Re.Entry); parent != nil {
				if tp := walkEntry(parent, depth+1); tp != "" {
					return tp
				}
			}
		}
		for _, oid := range cur.feishuOriginChain {
			oid = strings.TrimSpace(oid)
			if oid == "" || seenEntries[oid] {
				continue
			}
			seenEntries[oid] = true
			if orig := entry(oid); orig != nil {
				if tp := walkEntry(orig, depth+1); tp != "" {
					return tp
				}
			}
		}
		return ""
	}
	return walkEntry(e, 0)
}

func (sp *Super) effectiveEntryTopicDisplay(e *Entry) string {
	if e == nil {
		return ""
	}
	if tp := cleanTopic(e.Topic); tp != "" {
		return tp
	}
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.effectiveEntryTopicDisplayLocked(e)
}

var workerEventRefRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func isWorkerEntryRef(ref string) bool {
	r := strings.TrimSpace(ref)
	if r == "" || r == routerName || r == memGuardRef || isHubSystemName(r) {
		return false
	}
	if strings.ContainsAny(r, ":/") || isPeerEventRef(r) {
		return false
	}
	if isIgnoredThreadWorkerName(r) {
		return false
	}
	return workerEventRefRe.MatchString(r)
}

func (sp *Super) readableWorkerLabelLocked(name string) string {
	if sp == nil || sp.st == nil {
		return ""
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	w := sp.st.Workers[name]
	if w == nil {
		return ""
	}
	lbl := cleanWorkerLabel(w.Label)
	if !isReadableWorkerLabel(lbl, w.Name) {
		return ""
	}
	return lbl
}

// effectiveEntryWorkerLabelLocked resolves a human-readable Worker.Label
// associated with e (without altering topic aggregation or persisted fields).
func (sp *Super) effectiveEntryWorkerLabelLocked(e *Entry) string {
	if e == nil {
		return ""
	}
	if lbl := cleanWorkerLabel(e.feishuWorkerLabel); isReadableWorkerLabel(lbl, "") {
		return lbl
	}
	if sp == nil || sp.st == nil {
		return ""
	}
	if e.Re != nil && sp.workerForEventLocked(e.Re.Worker, quotedWorkerEventAt(e.Re, e.At, sp.findEntryLocked)) != nil {
		if lbl := sp.readableWorkerLabelLocked(e.Re.Worker); lbl != "" {
			return lbl
		}
	}
	if e.Role == "event" && isWorkerEntryRef(e.Ref) && sp.workerForEventLocked(e.Ref, e.At) != nil {
		if lbl := sp.readableWorkerLabelLocked(e.Ref); lbl != "" {
			return lbl
		}
	}
	if e.Re != nil && e.Re.Entry != "" {
		if ref := sp.findEntryLocked(e.Re.Entry); ref != nil && ref.Role == "event" && isWorkerEntryRef(ref.Ref) &&
			sp.workerForEventLocked(ref.Ref, ref.At) != nil {
			if lbl := sp.readableWorkerLabelLocked(ref.Ref); lbl != "" {
				return lbl
			}
		}
	}
	return ""
}

func (sp *Super) effectiveEntryWorkerLabel(e *Entry) string {
	if e == nil {
		return ""
	}
	if lbl := cleanWorkerLabel(e.feishuWorkerLabel); isReadableWorkerLabel(lbl, "") {
		return lbl
	}
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.effectiveEntryWorkerLabelLocked(e)
}

func (sp *Super) workerEventTopicLocked(source, from, ref string) string {
	switch {
	case source == "worker":
		name := strings.TrimSpace(ref)
		if name == "" {
			name = strings.TrimSpace(from)
		}
		return sp.workerTopicLocked(name)
	case source == "system" && from == "watchdog":
		return sp.workerTopicLocked(strings.TrimSpace(ref))
	default:
		return ""
	}
}

func (sp *Super) entryExplicitTopicLocked(e *Entry) string {
	if e == nil {
		return ""
	}
	if e.Role == "event" && isWorkerEntryRef(e.Ref) {
		if tp := cleanTopic(e.Topic); tp != "" {
			return tp
		}
		if w := sp.workerForIdentityLocked(e.Ref, e.WorkerID, e.At); w != nil {
			if tp := sp.workerTopicLocked(w.Name); tp != "" {
				return tp
			}
			if orig := sp.findEntryLocked(w.OriginEntry); orig != nil {
				return sp.effectiveEntryTopicDisplayLocked(orig)
			}
		}
		return ""
	}
	return sp.effectiveEntryTopicDisplayLocked(e)
}

func (sp *Super) triggerExplicitTopicLocked(t *Trigger) string {
	if t == nil || sp == nil || sp.st == nil {
		return ""
	}
	if tp := cleanTopic(t.Topic); tp != "" {
		return tp
	}
	if tp := sp.workerTopicForTriggerLocked(t); tp != "" {
		return tp
	}
	if t.Source == "worker" || (t.Source == "system" && t.From == "watchdog") {
		if w := sp.workerForTriggerLocked(t); w != nil && strings.TrimSpace(w.OriginEntry) != "" {
			if orig := sp.findEntryLocked(w.OriginEntry); orig != nil {
				if tp := sp.entryExplicitTopicLocked(orig); tp != "" {
					return tp
				}
			}
		}
	}
	if t.Source == "chat" {
		if eid := strings.TrimSpace(t.Ref); eid != "" {
			if ref := sp.findEntryLocked(eid); ref != nil {
				if tp := sp.entryExplicitTopicLocked(ref); tp != "" {
					return tp
				}
			}
		}
	}
	if eid := strings.TrimSpace(t.Entry); eid != "" {
		if ref := sp.findEntryLocked(eid); ref != nil {
			if tp := sp.entryExplicitTopicLocked(ref); tp != "" {
				return tp
			}
		}
	}
	return ""
}

func (sp *Super) explicitRefTopicLocked(rawID string) string {
	id := strings.TrimPrefix(strings.TrimSpace(rawID), "#")
	if id == "" || sp == nil || sp.st == nil {
		return ""
	}
	if e := sp.findEntryLocked(id); e != nil {
		return sp.entryExplicitTopicLocked(e)
	}
	if t := sp.findTriggerLocked(id); t != nil {
		return sp.triggerExplicitTopicLocked(t)
	}
	return ""
}

// explicitReplyTargetTopicLocked resolves the existing explicit topic that an
// accepted --re reference already belongs to (preferring a referenced worker's
// own topic over its shared OriginEntry). Returns "" when untagged.
func (sp *Super) explicitReplyTargetTopicLocked(re *Quote, effReID string, originChain []string, now time.Time) string {
	if sp == nil || sp.st == nil {
		return ""
	}
	if re != nil {
		if wn := strings.TrimSpace(re.Worker); wn != "" {
			if w := sp.workerForQuoteLocked(re, now); w != nil {
				if tp := sp.workerTopicLocked(w.Name); tp != "" {
					return tp
				}
				if orig := sp.findEntryLocked(w.OriginEntry); orig != nil {
					if tp := sp.entryExplicitTopicLocked(orig); tp != "" {
						return tp
					}
				}
			}
		}
		if eid := strings.TrimSpace(re.Entry); eid != "" {
			if ref := sp.findEntryLocked(eid); ref != nil {
				if tp := sp.entryExplicitTopicLocked(ref); tp != "" {
					return tp
				}
			}
		}
	}
	for _, oid := range originChain {
		if ref := sp.findEntryLocked(oid); ref != nil {
			if tp := sp.entryExplicitTopicLocked(ref); tp != "" {
				return tp
			}
		}
	}
	return sp.explicitRefTopicLocked(effReID)
}

func (sp *Super) explicitSpawnOriginTopicLocked(explicitOrigin, originEntry string) string {
	if sp == nil || sp.st == nil {
		return ""
	}
	if tp := sp.explicitRefTopicLocked(explicitOrigin); tp != "" {
		return tp
	}
	if originEntry = strings.TrimSpace(originEntry); originEntry != "" {
		if orig := sp.findEntryLocked(originEntry); orig != nil {
			if tp := sp.entryExplicitTopicLocked(orig); tp != "" {
				return tp
			}
		}
	}
	return ""
}

// resolveSpawnTopicLocked resolves a spawned worker's topic:
//   - An explicit --topic is always respected (canonicalizing case-only matches
//     with an explicit --origin's existing topic), so parallel spawns sharing
//     one --origin can fan out into distinct topics without losing origin_entry.
//   - When --topic is omitted, inherit from an explicit --origin (entry, child,
//     chat/worker/timer trigger), then --resume prior worker topic, then the
//     unambiguous active turn topic (so follow-up spawns in a single-worker turn
//     inherit that worker's topic rather than a shared origin_entry's first topic),
//     then any auto-captured originEntry's topic.
func (sp *Super) resolveSpawnTopicLocked(thread, name, by, resume, explicitOrigin, originEntry, explicitTopic string) string {
	reqTP := cleanTopic(explicitTopic)
	var explicitOriginTopic string
	if strings.TrimSpace(explicitOrigin) != "" {
		explicitOriginTopic = sp.explicitSpawnOriginTopicLocked(explicitOrigin, originEntry)
	}
	if reqTP != "" {
		if explicitOriginTopic != "" && !topicsConflict(explicitOriginTopic, reqTP) {
			return explicitOriginTopic
		}
		return reqTP
	}
	if explicitOriginTopic != "" {
		return explicitOriginTopic
	}
	if resume != "" {
		if old := sp.st.Workers[name]; old != nil {
			if tp := cleanTopic(old.Topic); tp != "" {
				return tp
			}
		}
		var best *Worker
		for _, cand := range sp.st.Workers {
			if cand == nil || cand.Session != resume || cleanTopic(cand.Topic) == "" {
				continue
			}
			if best == nil || cand.CreatedAt.After(best.CreatedAt) || (cand.CreatedAt.Equal(best.CreatedAt) && cand.Name < best.Name) {
				best = cand
			}
		}
		if best != nil {
			return cleanTopic(best.Topic)
		}
	}
	turnAmbiguous := false
	if strings.TrimSpace(explicitOrigin) == "" && (by == "" || isRouterCreatedBy(by)) {
		if turnTopic, amb := sp.captureActiveSpawnTopicLocked(thread); turnTopic != "" {
			return turnTopic
		} else if amb {
			turnAmbiguous = true
		}
	}
	if !turnAmbiguous && originEntry != "" {
		if orig := sp.findEntryLocked(originEntry); orig != nil {
			if tp := sp.entryExplicitTopicLocked(orig); tp != "" {
				return tp
			}
		}
	}
	return ""
}

// captureActiveSpawnTopicLocked resolves the unambiguous topic of the Router's
// active/latest delivered turn on thread for omitted-topic spawns, preferring
// each trigger's worker/timer topic over any shared OriginEntry. Returns
// ("", true) when the active batch on thread spans conflicting topics or
// untagged triggers so resolveSpawnTopicLocked does not guess from originEntry.
func (sp *Super) captureActiveSpawnTopicLocked(thread string) (string, bool) {
	if sp == nil || sp.st == nil {
		return "", false
	}
	wantThread := normalizeThreadID(thread)
	isActionableOnThread := func(t *Trigger) bool {
		if t == nil || t.Status == "ignored" || t.Source == "router" {
			return false
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			return false
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			return false
		}
		return normalizeThreadID(t.Thread) == wantThread
	}
	if len(sp.routerTurnTriggers) > 0 {
		if tp := sp.captureActiveTurnTopicLocked(thread); tp != "" {
			return tp, false
		}
		for _, tid := range sp.routerTurnTriggers {
			if isActionableOnThread(sp.findTriggerLocked(tid)) {
				return "", true
			}
		}
	}
	var latestDelivered *Trigger
	var uniqueQueued string
	queuedAmbiguous := false
	queuedHasUntagged := false
	hasQueued := false
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if !isActionableOnThread(t) {
			continue
		}
		if t.Status == "delivered" {
			latestDelivered = t
			break
		}
		if t.Status == "queued" {
			hasQueued = true
			if tp := sp.triggerExplicitTopicLocked(t); tp != "" {
				if uniqueQueued == "" {
					uniqueQueued = tp
				} else if topicsConflict(uniqueQueued, tp) {
					queuedAmbiguous = true
				}
			} else {
				queuedHasUntagged = true
			}
		}
	}
	if latestDelivered != nil {
		if tp := sp.triggerExplicitTopicLocked(latestDelivered); tp != "" {
			return tp, false
		}
		return "", true
	}
	if hasQueued {
		if !queuedAmbiguous && !queuedHasUntagged && uniqueQueued != "" {
			return uniqueQueued, false
		}
		return "", true
	}
	return "", false
}

// bindEntryTopicLocked attaches topic to an existing user/collie entry only
// when it has no explicit topic yet and does not already inherit a conflicting
// topic from an ancestor. Uses copy-on-write on sp.st.Entries so concurrent
// JSON marshaling of a previous superView stays race-free.
func (sp *Super) bindEntryTopicLocked(eid, topic string) bool {
	eid = strings.TrimSpace(eid)
	topic = cleanTopic(topic)
	if eid == "" || topic == "" {
		return false
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || e.ID != eid {
			continue
		}
		if (e.Role != "user" && e.Role != "collie") || cleanTopic(e.Topic) != "" {
			return false
		}
		if inherited := sp.entryExplicitTopicLocked(e); inherited != "" && topicsConflict(inherited, topic) {
			return false
		}
		cp := *e
		cp.Topic = topic
		sp.st.Entries[i] = &cp
		if sp.entryCache != nil {
			if _, ok := sp.entryCache[eid]; ok {
				sp.entryCache[eid] = &cp
			}
		}
		sp.markDirtyLocked()
		sp.reviveClosedTopicLocked(topic, "", cp.ID, false)
		return true
	}
	var off *Entry
	if sp.st.offWindowEntries != nil {
		if pending := sp.st.offWindowEntries[eid]; pending != nil {
			off = cloneEntry(pending)
		}
	}
	if off == nil {
		if rdb := sp.readDB(); rdb != nil {
			off = loadEntryByID(rdb, eid)
		}
	}
	if off != nil {
		if (off.Role != "user" && off.Role != "collie") || cleanTopic(off.Topic) != "" {
			return false
		}
		if inherited := sp.entryExplicitTopicLocked(off); inherited != "" && topicsConflict(inherited, topic) {
			return false
		}
		off.Topic = topic
		if sp.st.offWindowEntries == nil {
			sp.st.offWindowEntries = make(map[string]*Entry)
		}
		sp.st.offWindowEntries[off.ID] = off
		sp.reviveClosedTopicLocked(topic, "", off.ID, false)
		sp.markDirtyLocked()
		if sp.entryCache != nil {
			if _, ok := sp.entryCache[eid]; ok {
				cp := *off
				sp.entryCache[eid] = &cp
			}
		}
		return true
	}
	return false
}

func (sp *Super) hasPendingOffWindowEntries() bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	n := 0
	if sp.st != nil {
		n = len(sp.st.offWindowEntries)
	}
	sp.mu.Unlock()
	return n > 0
}

func (sp *Super) resolveExplicitOriginLocked(raw string) string {
	id := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if id == "" {
		return ""
	}
	if e := sp.findEntryLocked(id); e != nil {
		switch e.Role {
		case "user", "collie":
			return e.ID
		case "event":
			if isWorkerEntryRef(e.Ref) {
				if w := sp.workerForEventLocked(e.Ref, e.At); w != nil {
					return strings.TrimSpace(w.OriginEntry)
				}
			}
			return ""
		}
	}
	if t := sp.findTriggerLocked(id); t != nil {
		return sp.entryOriginFromTriggerLocked(t, 0)
	}
	if isValidEntryID(id) {
		return id
	}
	return ""
}

func (sp *Super) captureActiveOriginLocked(thread string) (string, bool) {
	wantThread := normalizeThreadID(thread)
	sameThread := func(t *Trigger) bool {
		return t != nil && normalizeThreadID(t.Thread) == wantThread
	}
	// 1. Deterministic pass-through from the Router's active/latest delivered turn:
	//    capture automatically ONLY when the turn's triggers on this thread map to
	//    a single unambiguous origin entry. If multiple distinct origins share the
	//    same turn batch, refuse to guess — leave topic ownership to explicit
	//    --origin / --re from the Router model (falling back safely to main chat).
	if len(sp.routerTurnTriggers) > 0 {
		foundOnThread := false
		var uniqueOrigin string
		ambiguous := false
		hasUnattributed := false
		for _, tid := range sp.routerTurnTriggers {
			t := sp.findTriggerLocked(tid)
			if !sameThread(t) {
				continue
			}
			foundOnThread = true
			eid := sp.entryOriginFromTriggerLocked(t, 0)
			if eid == "" {
				// A timer/system/unattributed trigger shares this Router batch
				// with human messages: never guess that replies/spawns belong
				// solely to the human message's origin.
				hasUnattributed = true
				continue
			}
			if uniqueOrigin == "" {
				uniqueOrigin = eid
			} else if uniqueOrigin != eid {
				ambiguous = true
				break
			}
		}
		if foundOnThread {
			if !ambiguous && !hasUnattributed && uniqueOrigin != "" {
				return uniqueOrigin, false
			}
			return "", true
		}
	}
	// 2. Cold fallback right after a Hub restart (before the next deliver call)
	//    or direct Spawn without a live Router loop: check the latest delivered
	//    trigger on this thread, or if none has been delivered yet, pass through
	//    ONLY when queued triggers on this thread point to one unambiguous origin.
	var latestDelivered *Trigger
	var uniqueQueued string
	queuedAmbiguous := false
	queuedHasUnattributed := false
	hasQueued := false
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if !sameThread(t) || t.Status == "ignored" {
			continue
		}
		if t.Status == "delivered" {
			latestDelivered = t
			break
		}
		if t.Status == "queued" {
			hasQueued = true
			if eid := sp.entryOriginFromTriggerLocked(t, 0); eid != "" {
				if uniqueQueued == "" {
					uniqueQueued = eid
				} else if uniqueQueued != eid {
					queuedAmbiguous = true
				}
			} else {
				queuedHasUnattributed = true
			}
		}
	}
	if latestDelivered != nil {
		if eid := sp.entryOriginFromTriggerLocked(latestDelivered, 0); eid != "" {
			return eid, false
		}
		return "", true
	}
	if hasQueued {
		if !queuedAmbiguous && !queuedHasUnattributed && uniqueQueued != "" {
			return uniqueQueued, false
		}
		return "", true
	}
	return "", false
}
