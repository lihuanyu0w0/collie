package collie

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"
)

func (sp *Super) topicTaskProgress(ctx context.Context, tasks []topicTaskRef, groups []SuperTopicView, h historySnapshot) map[string]*topicProgress {
	progress, _ := sp.topicTaskMatches(ctx, tasks, groups, h)
	return progress
}

func (sp *Super) topicTaskMatches(ctx context.Context, tasks []topicTaskRef, groups []SuperTopicView, h historySnapshot) (map[string]*topicProgress, map[string][]topicTaskRef) {
	if len(tasks) == 0 {
		return nil, nil
	}
	byTopic, byTitle, byEntry, byWorker := map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}
	index := func(m map[string]string, key, root string) {
		if key == "" {
			return
		}
		if old, found := m[key]; !found {
			m[key] = root
		} else if old != root {
			m[key] = ""
		}
	}
	for _, g := range groups {
		if g.Topic == "" && g.TotalCount < 2 {
			continue
		}
		index(byTopic, normalizeTopicKey(g.Topic), g.RootID)
		index(byTitle, normalizeTopicKey(g.Title), g.RootID)
		for _, id := range g.EntryIDs {
			index(byEntry, id, g.RootID)
		}
		index(byEntry, g.RootID, g.RootID)
		for name, link := range g.WorkerLinks {
			if link.Owns {
				index(byWorker, name, g.RootID)
			}
		}
	}
	var triggerIDs []string
	for _, task := range tasks {
		triggerIDs = append(triggerIDs, task.triggers...)
	}
	_ = h.loadTriggers(ctx, sp.readDB(), triggerIDs)
	progress := map[string]*topicProgress{}
	matched := map[string][]topicTaskRef{}
	mergedPhases := map[string][]notebookTaskPhase{}
	for _, task := range tasks {
		root := byTopic[task.topic]
		if root == "" {
			link := func(matches map[string]string, keys []string) string {
				var linked string
				for _, key := range keys {
					if target := matches[key]; target != "" {
						if linked != "" && linked != target {
							return ""
						}
						linked = target
					}
				}
				return linked
			}
			entries := slices.Clone(task.entries)
			for _, tid := range task.triggers {
				if tr := h.triggers[tid]; tr != nil && normalizeThreadID(tr.Thread) == mainThread {
					entries = append(entries, firstNonEmpty(tr.Entry, chatTriggerEntryID(tr)))
				}
			}
			if task.topic == "" {
				root = firstNonEmpty(link(byEntry, entries), link(byWorker, task.workers), byTopic[task.title], byTitle[task.title])
			} else {
				root = firstNonEmpty(link(byEntry, entries), link(byWorker, task.workers))
			}
		}
		if root == "" {
			continue
		}
		matched[root] = append(matched[root], task)
		if len(task.allPhases) > 0 {
			mergedPhases[root] = append(mergedPhases[root], task.allPhases...)
		} else if len(task.progress.Phases) > 0 {
			mergedPhases[root] = append(mergedPhases[root], task.progress.Phases...)
		}
		if p := progress[root]; p != nil {
			p.Done += task.progress.Done
			p.Doing += task.progress.Doing
			p.Total += task.progress.Total
			if p.FilePath == "" && task.progress.FilePath != "" {
				p.FilePath = task.progress.FilePath
			}
			if p.Current == "" && task.progress.Current != "" {
				p.Current = task.progress.Current
			}
			if allPh := mergedPhases[root]; len(allPh) > 0 {
				p.Phases = selectTopicProgressPhases(allPh, maxTopicProgressPhases)
				if cur := topicProgressCurrent(allPh, p.Done, p.Total, ""); cur != "" {
					p.Current = cur
				}
			}
		} else {
			p := task.progress
			if len(p.Phases) > 0 {
				p.Phases = slices.Clone(p.Phases)
			}
			progress[root] = &p
		}
	}
	return progress, matched
}

const (
	superTopicsMinTail            = 200
	superTopicsWindow             = 24 * time.Hour
	superTopicEndedWorkerLinksCap = 6
)

// trimTopicWorkerLinks caps historical ended worker_links and workers in
// /api/super snapshots to the most recent `limit` ended links (always keeping
// ActiveWorkers and live unended workers in `activity` intact so transient
// working<->idle flickers never churn topics) without mutating cached maps.
// Complete worker_links/workers remain available via /api/super/topics/view.
func trimTopicWorkerLinks(g SuperTopicView, limit int, activity map[string]string) SuperTopicView {
	if limit <= 0 || len(g.WorkerLinks) == 0 {
		return g
	}
	keepSet := make(map[string]struct{}, len(g.ActiveWorkers)+4)
	for _, name := range g.ActiveWorkers {
		keepSet[name] = struct{}{}
	}
	for name := range g.WorkerLinks {
		if _, isLive := activity[name]; isLive {
			keepSet[name] = struct{}{}
		}
	}
	if len(g.WorkerLinks) <= len(keepSet)+limit {
		return g
	}
	type cand struct {
		name string
		link topicWorkerLink
	}
	ended := make([]cand, 0, len(g.WorkerLinks)-len(keepSet))
	for name, link := range g.WorkerLinks {
		if _, ok := keepSet[name]; ok {
			continue
		}
		ended = append(ended, cand{name: name, link: link})
	}
	if len(ended) <= limit {
		return g
	}
	sort.Slice(ended, func(i, j int) bool {
		a, b := ended[i], ended[j]
		if !a.link.MentionAt.Equal(b.link.MentionAt) {
			return a.link.MentionAt.After(b.link.MentionAt)
		}
		if ia, ib := idNum(a.link.EntryID), idNum(b.link.EntryID); ia != ib {
			return ia > ib
		}
		if a.link.Owns != b.link.Owns {
			return a.link.Owns
		}
		return a.name < b.name
	})
	trimmed := make(map[string]topicWorkerLink, len(keepSet)+limit)
	for name := range keepSet {
		if link, ok := g.WorkerLinks[name]; ok {
			trimmed[name] = link
		}
	}
	for _, c := range ended[:limit] {
		trimmed[c.name] = c.link
	}
	if len(g.Workers) > 0 {
		keptWorkers := make([]string, 0, len(trimmed))
		for _, name := range g.Workers {
			if _, ok := trimmed[name]; ok {
				keptWorkers = append(keptWorkers, name)
			}
		}
		g.Workers = keptWorkers
	}
	g.WorkerLinks = trimmed
	g.WorkerLinksTrimmed = true
	return g
}

func projectTopics(groups []SuperTopicView, now time.Time, st *State, pending []PendingItem, processing map[string]bool, activity map[string]string, progress map[string]*topicProgress) (topics, threads []SuperTopicView) {
	return projectTopicsWithBusy(groups, now, st, pending, topicBusyFromProcessing(processing), activity, progress)
}

func projectTopicsWithBusy(groups []SuperTopicView, now time.Time, st *State, pending []PendingItem, busy topicBusyMap, activity map[string]string, progress map[string]*topicProgress) (topics, threads []SuperTopicView) {
	pendingByID := make(map[string]PendingItem, len(pending))
	for _, p := range pending {
		pendingByID[p.ID] = p
	}
	timerByTopic := activeWaitingTimersByTopic(st)
	pins := normalizePinnedTopics(st.PinnedTopics)
	closedTopics := normalizeClosedTopics(st.ClosedTopics)
	topicReadFloor := effectiveTopicReadFloor(st)
	hasReadState := topicReadFloor > 0 || idNum(st.LastReadEntryID) > 0
	for _, g := range groups {
		tk := normalizeTopicKey(g.Topic)
		g.Progress = progress[g.RootID]
		g.Pinned = slices.ContainsFunc(pins, func(pin string) bool {
			return strings.EqualFold(pin, g.RootID) || strings.EqualFold(pin, firstNonEmpty(g.Topic, g.Title))
		})
		if timer, ok := timerByTopic[tk]; ok {
			g.HasWaitingTimer = true
			g.WaitingTimerNextRun = &timer.NextRun
		}
		var busySince time.Time
		noteBusy := func(at time.Time) {
			g.RouterBusy = true
			if !at.IsZero() && (busySince.IsZero() || at.Before(busySince)) {
				busySince = at
			}
		}
		if at, ok := busy.byEntry[g.RootID]; ok {
			noteBusy(at)
		}
		g.FocusID = g.LatestID
		for _, id := range g.EntryIDs {
			if at, ok := busy.byEntry[id]; ok {
				noteBusy(at)
			}
			if p, ok := pendingByID[id]; ok {
				g.PendingIDs = append(g.PendingIDs, id)
				kind := "check"
				if p.Kind == "opt" || len(p.Options) > 0 {
					kind = "opt"
				}
				if kind == "opt" || g.PendingKind != "opt" {
					g.PendingKind, g.FocusID = kind, id
				}
			}
		}
		if tk != "" {
			if at, ok := busy.byTopic[tk]; ok {
				noteBusy(at)
			}
		}
		origPreview, origPreviewRole := g.Preview, g.PreviewRole
		if g.PendingKind != "" && g.FocusID != g.LatestID {
			g.Preview, g.PreviewRole = clip(pendingByID[g.FocusID].Summary, 100), "collie"
		}
		for _, name := range g.Workers {
			link := g.WorkerLinks[name]
			if !link.Owns {
				continue
			}
			if at, ok := busy.byWorker[name]; ok {
				noteBusy(at)
			}
			switch activity[name] {
			case workerStatusBlocked, workerStatusError:
				if !g.Stuck {
					g.Stuck, g.FocusID = true, link.EntryID
				}
				g.ActiveWorkers = append(g.ActiveWorkers, name)
			case workerStatusWorking, workerStatusStarting, workerStatusWaiting, workerStatusRetrying:
				g.ActiveWorkers = append(g.ActiveWorkers, name)
			}
		}
		if g.RouterBusy && !busySince.IsZero() {
			sinceCopy := busySince
			g.RouterBusySince = &sinceCopy
		}
		topicReadCur := lookupTopicReadCursorNum(st.TopicReadCursors, g.Topic, g.RootID)
		if lk := cleanTopicReadKey(g.LatestID); lk != "" {
			topicReadCur = max(topicReadCur, idNum(st.TopicReadCursors[lk]))
		}
		effRead := max(topicReadCur, topicReadFloor)
		inReadAge := g.LatestAt.IsZero() || now.IsZero() || now.Sub(g.LatestAt) <= topicReadCursorMaxAge
		g.Unread = g.LatestRole == "collie" && hasReadState && inReadAge && idNum(g.LatestID) > effRead
		g.Closed = isTopicClosed(g, closedTopics)
		if g.Closed {
			g.PendingIDs = nil
			g.PendingKind = ""
			g.Unread = false
			g.FocusID = g.LatestID
			g.Preview, g.PreviewRole = origPreview, origPreviewRole
		}
		if g.Topic == "" && g.TotalCount <= 1 && g.PendingKind == "check" && !g.Pinned && len(g.Workers) == 0 && len(g.ActiveWorkers) == 0 && !g.HasWaitingTimer && g.Progress == nil && !g.Stuck && !g.RouterBusy {
			continue
		}
		conversation := g.TotalCount > 1 || g.Topic != ""
		active := !g.Closed && (g.Pinned || (g.RouterBusy && conversation) || g.HasWaitingTimer || len(g.ActiveWorkers) > 0 || g.PendingKind != "" || g.Progress != nil)
		g = trimTopicWorkerLinks(g, superTopicEndedWorkerLinksCap, activity)
		// Keep the historical 24h / recent 200 bounds for quiet notebook rows.
		// Settled unnamed 1-2 message exchanges (no explicit topic, no active
		// work/pending/timer/pin/progress/busy router) stay out of Topics so
		// one-off Q&A never clutters the notebook while remaining intact in
		// Threads, main-chat timeline, drawer, and full-text search.
		inWindow := g.fromTail <= superTopicsMinTail || (!g.LatestAt.IsZero() && now.Sub(g.LatestAt) <= superTopicsWindow)
		visible := active || (g.Closed && g.Pinned) || (inWindow && (g.TotalCount >= 3 || g.Topic != ""))
		if !visible {
			if conversation || len(g.Workers) > 0 {
				threads = append(threads, g)
			}
			continue
		}
		topics = append(topics, g)
	}
	sort.SliceStable(topics, func(i, j int) bool {
		a, b := topics[i], topics[j]
		aPin, bPin := a.Pinned && !a.Closed, b.Pinned && !b.Closed
		if aPin != bPin {
			return aPin
		}
		if a.Closed != b.Closed {
			return !a.Closed
		}
		if !a.LatestAt.Equal(b.LatestAt) {
			return a.LatestAt.After(b.LatestAt)
		}
		return idNum(a.LatestID) > idNum(b.LatestID)
	})
	return topics, threads
}

func lookupClosedTopicEntryID(closedTopics map[string]string, topic, rootID string) (string, bool) {
	if len(closedTopics) == 0 {
		return "", false
	}
	if tk := cleanClosedTopicKey(topic); tk != "" {
		if eid, ok := closedTopics[tk]; ok {
			return eid, true
		}
	}
	if rk := cleanClosedTopicKey(rootID); rk != "" {
		if eid, ok := closedTopics[rk]; ok {
			return eid, true
		}
	}
	return "", false
}

// isTopicClosed reports whether g is currently archived in closedTopics without
// having auto-revived via an active worker, waiting timer, or newer message.
func isTopicClosed(g SuperTopicView, closedTopics map[string]string) bool {
	if len(closedTopics) == 0 || len(g.ActiveWorkers) > 0 || g.HasWaitingTimer {
		return false
	}
	archivedID, ok := lookupClosedTopicEntryID(closedTopics, g.Topic, g.RootID)
	if !ok {
		return false
	}
	if archivedID != "" && idNum(g.LatestID) > idNum(archivedID) {
		return false
	}
	return true
}

// reviveClosedTopicLocked removes a closed topic from sp.st.ClosedTopics when
// new activity arrives (force=true for an active worker or waiting timer, or a
// newer main-thread entry with idNum(entryID) > idNum(archivedID)).
// Caller holds sp.mu.
func (sp *Super) reviveClosedTopicLocked(topic, rootID, entryID string, force bool) bool {
	if sp == nil || sp.st == nil || len(sp.st.ClosedTopics) == 0 {
		return false
	}
	changed := false
	tryKey := func(raw string) {
		k := cleanClosedTopicKey(raw)
		if k == "" {
			return
		}
		archivedID, ok := sp.st.ClosedTopics[k]
		if !ok {
			return
		}
		if force || archivedID == "" || (entryID != "" && idNum(entryID) > idNum(archivedID)) {
			delete(sp.st.ClosedTopics, k)
			changed = true
		}
	}
	tryKey(topic)
	tryKey(rootID)
	return changed
}

// reviveClosedTopicForEntryLocked auto-revives any closed topic matched by e's
// effective topic or reply-chain root when idNum(e.ID) > archived entry_id.
// Caller holds sp.mu.
func (sp *Super) reviveClosedTopicForEntryLocked(e *Entry) bool {
	if sp == nil || sp.st == nil || len(sp.st.ClosedTopics) == 0 || e == nil || e.ID == "" {
		return false
	}
	tp := sp.effectiveEntryTopicDisplayLocked(e)
	rootID := e.ID
	seen := map[string]bool{e.ID: true}
	cur := e
	for step := 0; step < 64 && cur != nil && cur.Re != nil && cur.Re.Entry != ""; step++ {
		pid := cur.Re.Entry
		if seen[pid] {
			break
		}
		seen[pid] = true
		next := sp.findEntryLocked(pid)
		if tp != "" && next != nil && topicsConflict(sp.effectiveEntryTopicDisplayLocked(next), tp) {
			break
		}
		rootID = pid
		cur = next
	}
	return sp.reviveClosedTopicLocked(tp, rootID, e.ID, false)
}
