package collie

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (s *Server) superStateFromLive(ctx context.Context, live map[string]liveAgent, workerLive workerLiveSnapshot, opts superStateOpts, state *workerStateSnap) superView {
	sp := s.sup
	ext := opts.ext
	if !opts.hasExt {
		ext = s.collectSuperExternalSummaries()
	}
	sp.mu.Lock()
	st := sp.st.Settings
	eff := sp.effectiveRouterSettingsLocked()
	v := superView{Router: routerView{Kind: eff.RouterKind, Status: "asleep"}, Paused: st.Paused}
	liveRouter, routerAlive := live[routerName]
	if routerAlive {
		v.Router = routerView{Alive: true, Status: liveRouter.Status, PaneID: liveRouter.Pane, Kind: liveRouter.Kind}
	} else if sp.routerLaunching {
		v.Router.Status = "starting"
	}
	activeRouterKind := sp.routerActiveAgentKindLocked(v.Router.Alive, v.Router.Kind, eff)
	effEngineOverrides := cloneEngineOverrides(eff.EngineOverrides)
	effAskPermissions := eff.AskPermissions
	v.Router.Context, v.Router.RotateAt, v.Router.Handover = sp.routerUsage.Pct(), sp.rotateAtLocked(), sp.handover != nil
	v.Router.ContextUsed, v.Router.ContextWindow = sp.routerUsage.Used, sp.routerUsage.Window
	if v.Router.ContextWindow <= 0 && routerAlive {
		if obs := sp.routerObservedWindowLocked(liveRouter.Pane, liveRouter.Session).effectiveWindow(); obs > 0 {
			v.Router.ContextWindow = obs
		}
	}
	v.Router.Dreaming = sp.dream != nil
	routerEff := sp.resolveRouterEffortLocked(eff)
	v.Router.Model, v.Router.Effort = eff.RouterModel, routerEff
	v.Router.Error = sp.routerErr
	if fb := sp.routerFallbackLocked(); fb != nil && fb.Active {
		v.Router.FallbackActive = true
		v.Router.FallbackReason = fb.TriggerClass
		v.Router.PrimaryKind = normalizeRouterWebKind(sp.st.Settings.RouterKind)
		v.Router.PrimaryModel = sp.st.Settings.RouterModel
	}
	if ps := sp.pendingEngineSwitch; ps != nil {
		v.Router.PendingSwitch = ps.view()
	}
	if v.Router.Alive {
		if run := sp.routerRunLocked(); run != nil {
			v.Router.Model, v.Router.Effort = run[0], run[1]
		} else if launch := sp.routerLaunchLocked(); launch != nil {
			v.Router.Model, v.Router.Effort = launch.Model, launch.Effort
		}
		v.Router.Pending = sp.routerPendingLocked(v.Router.Kind, eff)
	}
	if sp.dream != nil {
		v.Router.Status = "dreaming"
	}
	const (
		superDefaultEntries      = 60
		superUnreadMaxEntries    = 180
		superUnreadContextBefore = 10
	)
	now := opts.now
	if now.IsZero() {
		now = sp.now()
	}
	messageState, cachedEntries := sp.snapshotMessagesLocked()
	topicsRevision := sp.topicRevisionLocked()
	routerMessages := sp.routerMessageViewLocked()
	retrying := sp.routerRetrying && v.Router.Alive && !v.Router.Dreaming && !v.Router.Handover && (v.Router.Status == "idle" || v.Router.Status == "done")
	effectiveRouterStatus := v.Router.Status
	if retrying {
		effectiveRouterStatus = "working"
	}
	routerHealth := sp.routerHealthLocked(v.Router.Alive, effectiveRouterStatus, retrying, now)
	v.PinnedTopics = sp.pinnedTopicsLocked()
	v.LastReadEntryID = sp.st.LastReadEntryID
	v.TopicReadFloor = sp.st.TopicReadFloor
	if len(sp.st.TopicReadCursors) > 0 {
		v.TopicReadCursors = cloneStringMap(sp.st.TopicReadCursors)
	}
	v.ChatRevision = sp.st.ChatRevision
	if now.Before(sp.lastChatDeleteUntil) {
		v.DeletedEntries = slices.Clone(sp.lastChatDelete)
	} else {
		sp.lastChatDelete = nil
	}
	if state != nil {
		*state = workerStateSnap{lastReadEntryID: sp.st.LastReadEntryID, generation: sp.sseGeneration()}
	}
	activity := make(map[string]string, len(sp.st.Workers))
	activeWorkers := make([]*Worker, 0, len(sp.st.Workers))
	endedWorkers := make([]*Worker, 0, len(sp.st.Workers))
	hasOlderEnded := false
	seenDirty := false
	for _, w := range sp.st.Workers {
		if w == nil {
			continue
		}
		display, pane, dirty := s.workerDisplayLocked(w, workerLive, now)
		if dirty {
			seenDirty = true
		}
		if !w.Ended && !w.Stopped && !w.Hibernating {
			activity[w.Name] = display.status
		}
		if state != nil && pane != "" {
			state.add(w, display, pane)
		}
		last := w.EndedAt
		if last.IsZero() {
			last = w.CreatedAt // legacy worker without an end timestamp
		}
		if !opts.allWorkers && w.Ended && now.Sub(last) >= 12*time.Hour {
			hasOlderEnded = true
			continue
		}
		cp := cloneWorkerForDisplay(w, display)
		if isEndedWorkerView(cp) {
			slimEndedWorkerView(cp, now)
			endedWorkers = append(endedWorkers, cp)
		} else {
			cp.LastActiveAt = sp.workerLastActiveLocked(w)
			if !opts.allWorkers {
				slimActiveWorkerView(cp)
			}
			activeWorkers = append(activeWorkers, cp)
		}
	}
	v.EndedWorkersTotal = len(endedWorkers)
	if !opts.allWorkers && len(endedWorkers) > superDefaultEndedWorkersCap {
		sort.Slice(endedWorkers, func(i, j int) bool {
			ri, rj := endedWorkerRefTime(endedWorkers[i]), endedWorkerRefTime(endedWorkers[j])
			if !ri.Equal(rj) {
				return ri.After(rj)
			}
			if !endedWorkers[i].CreatedAt.Equal(endedWorkers[j].CreatedAt) {
				return endedWorkers[i].CreatedAt.After(endedWorkers[j].CreatedAt)
			}
			if endedWorkers[i].Name != endedWorkers[j].Name {
				return endedWorkers[i].Name < endedWorkers[j].Name
			}
			return endedWorkers[i].PaneID < endedWorkers[j].PaneID
		})
		v.EndedWorkersOmitted = len(endedWorkers) - superDefaultEndedWorkersCap
		omitted := endedWorkers[superDefaultEndedWorkersCap:]
		if len(omitted) > superDefaultEndedWorkerIndexCap {
			omitted = omitted[:superDefaultEndedWorkerIndexCap]
		}
		v.EndedWorkerIndex = make([]EndedWorkerIndexEntry, 0, len(omitted))
		for _, ow := range omitted {
			v.EndedWorkerIndex = append(v.EndedWorkerIndex, endedWorkerIndexEntry(ow))
		}
		endedWorkers = endedWorkers[:superDefaultEndedWorkersCap]
	}
	if !opts.allWorkers && (hasOlderEnded || v.EndedWorkersOmitted > len(v.EndedWorkerIndex)) {
		v.EndedWorkersTruncated = true
	}
	v.Workers = make([]*Worker, 0, len(activeWorkers)+len(endedWorkers))
	v.Workers = append(v.Workers, activeWorkers...)
	v.Workers = append(v.Workers, endedWorkers...)
	sort.Slice(v.Workers, func(i, j int) bool {
		if !v.Workers[i].CreatedAt.Equal(v.Workers[j].CreatedAt) {
			return v.Workers[i].CreatedAt.After(v.Workers[j].CreatedAt)
		}
		if v.Workers[i].Name != v.Workers[j].Name {
			return v.Workers[i].Name < v.Workers[j].Name
		}
		return v.Workers[i].PaneID < v.Workers[j].PaneID
	})
	v.Follow = sp.followLocked()
	v.WaitingTimers = sp.activeWaitingTimersViewLocked()
	for _, t := range sp.st.Timers {
		if t.Enabled {
			v.TimersCount++
		}
	}
	if ext.hasIntegrations {
		sum := ext.integrations
		v.IntegrationsSummary = &sum
	}
	if ext.hasPeers {
		psum := ext.peers
		v.PeersSummary = &psum
	}
	if ext.hasPlugins {
		ps := ext.plugins
		v.PluginsSummary = &ps
	}
	localOnly := sp.integrations != nil && sp.integrations.IsLocalOnly()
	if sp.effectiveLegacyNotifyConfiguredLocked() || (!localOnly && sp.integrations != nil && sp.integrations.HasNoticeChannel()) {
		v.NotifyConfigured = true
	}
	v.PairedBrowsers = ext.pairedBrowsers
	var silentAck *routerSilentAckState
	if sp.routerSilentAck != nil {
		cp := *sp.routerSilentAck
		cp.Entries = slices.Clone(cp.Entries)
		silentAck = &cp
	}
	v.PendingUpdate = sp.pendingUpdateViewLocked()
	v.UpdateError = sp.lastUpdateErrorViewLocked(now)
	v.DelegateDecision = &DelegateDecisionPrefView{
		Enabled: sp.st.Settings.delegateDecisionEnabled(),
		Label:   sp.st.Settings.delegateDecisionLabel(),
	}
	uiPrefs := sp.st.Settings.uiPrefsView()
	v.UIPrefs = &uiPrefs
	if opts.outStateRev != nil {
		*opts.outStateRev = s.computeSuperStateRevLocked(ext, opts.allWorkers, opts.tasksSig, opts.liveDigest, routerAlive, liveRouter.Status, now)
	}
	if opts.outBcastRev != nil {
		*opts.outBcastRev = s.computeSuperBroadcasterRevLocked(ext, opts.tasksSig, routerAlive, liveRouter.Status, now)
	}
	sp.mu.Unlock()
	if seenDirty {
		s.seen.schedulePersist()
	}

	es := messageState.Entries
	start := 0
	if len(es) > superDefaultEntries {
		start = len(es) - superDefaultEntries
		if curN := idNum(v.LastReadEntryID); curN > 0 && idNum(es[start].ID) > curN {
			minStart := max(0, len(es)-superUnreadMaxEntries)
			target := start
			for i := start - 1; i >= minStart; i-- {
				target = i
				if idNum(es[i].ID) <= curN {
					break
				}
			}
			start = max(minStart, target-superUnreadContextBefore)
		}
		if start > 0 {
			v.Earlier = true
		}
	}
	v.Entries = make([]*Entry, 0, len(es)-start)
	for _, e := range es[start:] {
		if e != nil {
			v.Entries = append(v.Entries, e)
		}
	}
	s.attachEntriesFileMeta(v.Entries)

	h := indexHistory(messageState, cachedEntries)
	// History only enriches this view. A read failure leaves the captured
	// working set available and the next refresh can fill in the missing rows.
	_ = routerMessages.loadHistory(ctx, sp.readDB(), messageState, h)
	history := h.reader(messageState.Workers)
	var entryIdx superEntryIndex
	v.Pending, v.Todos, entryIdx = pendingAndTodosForThread(messageState, mainThread, now, pendingMaxAge, history.entry)
	if v.Pending == nil {
		v.Pending = []PendingItem{}
	}
	v.Pinned = pinnedForState(messageState, entryIdx.byID, history.entry)
	hasQueuedChat := false
	queuedChatEntries := map[string]bool{}
	for _, t := range messageState.Triggers {
		if t != nil && t.Status == "queued" {
			v.Queued++
			if len(t.Targets) == 0 || slices.Contains(t.Targets, routerName) {
				v.QueuedRouter++
				if t.Source == "chat" {
					hasQueuedChat = true
					if eid := chatTriggerEntryID(t); eid != "" {
						queuedChatEntries[eid] = true
					}
				}
			}
		}
	}
	if retrying {
		v.Router.Status = "working"
	}
	v.Router.TurnStartedAt = routerHealth.TurnStartedAt
	v.Router.LastProgressAt = routerHealth.LastProgressAt
	v.Router.StallMinutes = routerHealth.StallMinutes
	v.Router.Health = routerHealth.Health
	v.Router.Nudged = routerHealth.Nudged
	replied, turnKind, pendingAckChat := routerMessages.turnState(messageState, history, v.Router.Status, retrying, hasQueuedChat, queuedChatEntries)
	v.Router.Replied = replied
	v.Router.TurnKind = turnKind
	v.Router.QueuedChat = hasQueuedChat || pendingAckChat
	if retrying && v.Router.TurnKind == "chat" && !v.Router.Replied && !v.Router.Dreaming && !v.Router.Handover {
		v.Router.Activity = routerActivityRetrying
	}
	if silentAck != nil && now.Sub(silentAck.At) <= routerSilentAckTTL && !v.Router.QueuedChat && v.Router.TurnKind != "chat" && !v.Router.Dreaming && !v.Router.Handover {
		v.Router.SilentAck = silentAck
	}
	v.MsgStates, _ = routerMessages.msgStates(messageState, history, v.Router, retrying, now)
	topicBusy := routerMessages.topicRouterBusy(messageState, history, v.Router, v.MsgStates, retrying)
	if opts.hasTasksSig {
		v.TasksSig = opts.tasksSig
	} else {
		v.TasksSig = memoryTasksDirSig(sp.memDir())
	}
	taskRefs := sp.topicTaskRefs(v.TasksSig)
	groups, pending7d := sp.topicGroupsAndPending7d(ctx, messageState, topicsRevision, h, now, taskRefs, v.TasksSig)
	if len(pending7d) > 0 && len(messageState.Dismissed) > 0 {
		pending7d = slices.DeleteFunc(slices.Clone(pending7d), func(p PendingItem) bool {
			return messageState.Dismissed[p.ID]
		})
	}
	progress := sp.topicTaskProgress(ctx, taskRefs, groups, h)
	topicPending := mergeTopicPending(v.Pending, pending7d, now)
	v.Router.ThinkingTopics = routerThinkingTopics(messageState, history, v.Router, v.MsgStates, topicBusy, groups)
	v.Topics, v.Threads = projectTopicsWithBusy(groups, now, messageState, topicPending, topicBusy, activity, progress)
	v.Topics = compactSuperTopics(v.Topics, v.Workers, v.EndedWorkerIndex)
	v.Threads = compactColdSuperThreads(v.Threads, v.Entries, v.Workers, v.EndedWorkerIndex)
	v.Router.QuotaKind = s.resolveRouterQuotaKind(activeRouterKind, effEngineOverrides)
	if v.Router.ContextWindow <= 0 {
		if cfgWin := s.resolveConfiguredRouterWindow(activeRouterKind, v.Router.Model, effEngineOverrides, effAskPermissions).effectiveWindow(); cfgWin > 0 {
			v.Router.ContextWindow = cfgWin
		}
	}
	return v
}

const (
	superETagCacheMaxAge = 30 * time.Second
	superLiveFastMaxAge  = 3 * time.Second
)

type superStateRev struct {
	allWorkers           bool
	sseGen               uint64
	dirtyGen             uint64
	chatRev              int
	seq                  int
	topicsRev            topicRevision
	workerGen            uint64
	lastReadEntryID      string
	entriesLen           int
	firstEntryID         string
	lastEntryID          string
	triggersLen          int
	workersLen           int
	timersLen            int
	timersHash           [16]byte
	pinnedLen            int
	pinnedTopicsLen      int
	closedTopicsLen      int
	topicReadFloor       string
	topicReadSig         string
	dismissedLen         int
	pendingIDsLen        int
	paused               bool
	notifyConfigured     bool
	handover             bool
	dream                bool
	routerLaunching      bool
	routerRetrying       bool
	routerHealth         string
	routerNudged         bool
	routerStaleWorking   bool
	routerAskedAt        time.Time
	routerWorkingSince   time.Time
	routerScreenSince    time.Time
	routerScreenFlag     bool
	routerScreenSampled  bool
	stallMinutes         int
	routerUsage          ctxUsage
	routerErrPtr         *RouterErrorView
	silentAckSeq         uint64
	pendingSwitchSeq     uint64
	pendingUpdateState   string
	pendingUpdateDLState string
	pendingUpdateVersion string
	hasUpdateErr         bool
	hasDeleteHold        bool
	integrations         IntegrationsSummary
	hasIntegrations      bool
	peers                PeersSummary
	hasPeers             bool
	plugins              LocalPluginsSummary
	hasPlugins           bool
	pairedBrowsers       int
	tasksSig             string
	liveDigest           [16]byte
}

type superHTTPCacheSlot struct {
	valid    bool
	rev      superStateRev
	etag     string
	cachedAt time.Time
	hasTTL   bool
}

func superCacheIndex(allWorkers bool) int {
	if allWorkers {
		return 1
	}
	return 0
}

func superViewHasVolatileTTL(v *superView) bool {
	return superViewHasEphemeralTTL(v) || (v != nil && len(v.DeletedEntries) > 0)
}

func (s *Server) computeSuperStateRev(allWorkers bool, tasksSig string, liveDigest [16]byte, routerAlive bool, routerStatus string, now time.Time) superStateRev {
	if s == nil || s.sup == nil {
		return superStateRev{
			allWorkers: allWorkers,
			tasksSig:   tasksSig,
			liveDigest: liveDigest,
		}
	}
	ext := s.collectSuperExternalSummaries()
	s.sup.mu.Lock()
	rev := s.computeSuperStateRevLocked(ext, allWorkers, tasksSig, liveDigest, routerAlive, routerStatus, now)
	s.sup.mu.Unlock()
	return rev
}

func (s *Server) computeSuperStateRevLocked(ext superExternalSummaries, allWorkers bool, tasksSig string, liveDigest [16]byte, routerAlive bool, routerStatus string, now time.Time) superStateRev {
	rev := superStateRev{
		allWorkers:      allWorkers,
		tasksSig:        tasksSig,
		liveDigest:      liveDigest,
		integrations:    ext.integrations,
		hasIntegrations: ext.hasIntegrations,
		peers:           ext.peers,
		hasPeers:        ext.hasPeers,
		plugins:         ext.plugins,
		hasPlugins:      ext.hasPlugins,
		pairedBrowsers:  ext.pairedBrowsers,
	}
	sp := s.sup
	if sp == nil {
		return rev
	}
	rev.sseGen = sp.sseGeneration()
	rev.dirtyGen = sp.dirtyGen
	rev.workerGen = sp.workerGeneration
	rev.handover = sp.handover != nil
	rev.dream = sp.dream != nil
	rev.routerLaunching = sp.routerLaunching
	rev.routerRetrying = sp.routerRetrying
	rev.routerNudged = sp.routerNudged
	rev.routerStaleWorking = sp.routerStaleWorking
	rev.routerAskedAt = sp.routerAskedAt
	rev.routerWorkingSince = sp.routerWorkingSince
	rev.routerScreenSampled = sp.routerScreenSamples >= routerMinScreenSamples
	if sp.lastScreen != nil {
		if m, ok := sp.lastScreen[routerName]; ok {
			rev.routerScreenSince = m.since
			rev.routerScreenFlag = m.flag
		}
	}
	effStatus := "asleep"
	if routerAlive {
		effStatus = routerStatus
	} else if sp.routerLaunching {
		effStatus = "starting"
	}
	if sp.dream != nil {
		effStatus = "dreaming"
	}
	retrying := sp.routerRetrying && routerAlive && sp.dream == nil && sp.handover == nil && (effStatus == "idle" || effStatus == "done")
	if retrying {
		effStatus = "working"
	}
	rev.routerHealth = sp.routerHealthLocked(routerAlive, effStatus, retrying, now).Health
	rev.routerUsage = sp.routerUsage
	rev.routerErrPtr = sp.routerErr
	rev.silentAckSeq = sp.routerSilentAckSeq
	rev.pendingSwitchSeq = sp.pendingEngineSwitchSeq
	if sp.pendingUpdate != nil {
		rev.pendingUpdateState = sp.pendingUpdate.state
		rev.pendingUpdateDLState = sp.pendingUpdate.dlState
		rev.pendingUpdateVersion = sp.pendingUpdate.version
	}
	rev.hasUpdateErr = sp.lastUpdateErrorViewLocked(now) != nil
	rev.hasDeleteHold = now.Before(sp.lastChatDeleteUntil)
	if sp.st != nil {
		rev.chatRev = sp.st.ChatRevision
		rev.seq = sp.st.Seq
		rev.topicsRev = sp.topicRevisionLocked()
		rev.lastReadEntryID = sp.st.LastReadEntryID
		rev.entriesLen = len(sp.st.Entries)
		if rev.entriesLen > 0 {
			if e := sp.st.Entries[0]; e != nil {
				rev.firstEntryID = e.ID
			}
			if e := sp.st.Entries[rev.entriesLen-1]; e != nil {
				rev.lastEntryID = e.ID
			}
		}
		rev.triggersLen = len(sp.st.Triggers)
		rev.workersLen = len(sp.st.Workers)
		rev.timersLen = len(sp.st.Timers)
		rev.timersHash = computeEnabledTimersHash(sp.st.Timers, sp.st.BuiltinTimers)
		rev.pinnedLen = len(sp.st.Pinned)
		rev.pinnedTopicsLen = len(sp.st.PinnedTopics)
		rev.closedTopicsLen = len(sp.st.ClosedTopics)
		rev.topicReadFloor = sp.st.TopicReadFloor
		rev.topicReadSig = topicClosedSignature(sp.st.TopicReadCursors)
		rev.dismissedLen = len(sp.st.Dismissed)
		rev.pendingIDsLen = len(sp.st.PendingIDs)
		rev.paused = sp.st.Settings.Paused
		rev.stallMinutes = sp.st.Settings.StallMinutes
		rev.notifyConfigured = sp.effectiveLegacyNotifyConfiguredLocked()
	}
	return rev
}

// effectiveLegacyNotifyConfiguredLocked reports whether legacy webhook or
// lark-cli fallback notifications remain active after applying deployment
// policy (COLLIE_LOCAL_ONLY / COLLIE_DISABLED_INTEGRATIONS).
func (sp *Super) effectiveLegacyNotifyConfiguredLocked() bool {
	if sp == nil || sp.st == nil {
		return false
	}
	if sp.integrations != nil && sp.integrations.IsLocalOnly() {
		return false
	}
	st := sp.st.Settings
	webhookDisabled := sp.integrations != nil && sp.integrations.IsKindDisabled("webhook")
	if !webhookDisabled && strings.TrimSpace(st.NotifyWebhook) != "" {
		return true
	}
	larkDisabled := sp.integrations != nil && (sp.integrations.IsKindDisabled(feishuKind) || sp.integrations.IsKindDisabled("lark"))
	if !larkDisabled && st.NotifyLark {
		return true
	}
	return false
}

func (s *Server) matchSuperETagCache(allWorkers bool, rev superStateRev, inm string, now time.Time) (string, bool) {
	if s == nil || inm == "" {
		return "", false
	}
	idx := superCacheIndex(allWorkers)
	s.superCacheMu.Lock()
	slot := s.superCache[idx]
	s.superCacheMu.Unlock()
	if !slot.valid || slot.hasTTL || slot.etag == "" {
		return "", false
	}
	if now.Sub(slot.cachedAt) >= superETagCacheMaxAge || now.Before(slot.cachedAt) {
		return "", false
	}
	if slot.rev != rev {
		return "", false
	}
	if !matchesIfNoneMatch(inm, slot.etag) {
		return "", false
	}
	return slot.etag, true
}

func (s *Server) storeSuperETagCache(allWorkers bool, rev superStateRev, etag string, hasTTL bool, now time.Time) {
	if s == nil || etag == "" {
		return
	}
	idx := superCacheIndex(allWorkers)
	s.superCacheMu.Lock()
	if hasTTL {
		s.superCache[idx] = superHTTPCacheSlot{}
	} else {
		s.superCache[idx] = superHTTPCacheSlot{
			valid:    true,
			rev:      rev,
			etag:     etag,
			cachedAt: now,
			hasTTL:   false,
		}
	}
	s.superCacheMu.Unlock()
}

func writePrecheckedJSONETag(w http.ResponseWriter, r *http.Request, b []byte, etag string) {
	writePrecheckedJSONETagGzip(w, r, b, etag, nil)
}

func writePrecheckedJSONETagGzip(w http.ResponseWriter, r *http.Request, b []byte, etag string, gzFn func(string, []byte) []byte) {
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if etagMatches(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if gzFn != nil &&
		r.Method != http.MethodHead &&
		r.Header.Get("Range") == "" &&
		r.Header.Get("If-Range") == "" &&
		len(b) >= apiMinGzipBytes &&
		acceptsGzip(r) {
		if gz := gzFn(etag, b); len(gz) > 0 {
			weakenStrongETag(w.Header())
			ensureVaryAcceptEncoding(w.Header())
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(len(gz)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(gz)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(b)
	w.Write([]byte{'\n'})
}

func (s *Server) superSnapshot(w http.ResponseWriter, r *http.Request) {
	allWorkers := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("workers")), "all")
	sp := s.sup
	now := sp.now()
	tasksSig := memoryTasksDirSig(sp.memDir())
	inm := strings.TrimSpace(r.Header.Get("If-None-Match"))

	// Fast broadcaster snapshot path: when the shared SSE broadcaster holds a
	// fresh (<=2s) non-TTL super snapshot whose urgent/structural/router revision
	// matches, serve 200 (pre-compressed) directly without another cross-machine
	// herdr RPC or ~270 KiB JSON rebuild. For conditional 304 matches, also
	// verify stateCacheKey has no pending coalesced update before short-circuiting.
	if !allWorkers {
		if snap, ok := s.freshBroadcasterSuper(tasksSig, now); ok {
			if inm == "" || !matchesIfNoneMatch(inm, snap.superETag) || snap.superKey == s.stateCacheKey() {
				writePrecheckedJSONETagGzip(w, r, snap.superJSON, snap.superETag, s.broadcaster().cachedSuperGzip)
				return
			}
		}
	}

	// Fast ETag pre-check: when If-None-Match matches the cached content ETag
	// and our lightweight in-memory state revision + live agent digest are
	// unchanged, return 304 immediately without building superView or marshaling
	// ~260 KiB of JSON.
	if inm != "" {
		var (
			liveDigest   [16]byte
			routerAlive  bool
			routerStatus string
			liveFresh    bool
		)
		if s.herdr == nil {
			liveFresh = true
		} else if sp.liveLoopRunning.Load() || s.broadcasterRunning() {
			liveDigest, routerAlive, routerStatus, liveFresh = sp.freshLiveDigestWithRouter(now, superLiveFastMaxAge)
		}
		if liveFresh {
			rev := s.computeSuperStateRev(allWorkers, tasksSig, liveDigest, routerAlive, routerStatus, now)
			if etag, ok := s.matchSuperETagCache(allWorkers, rev, inm, now); ok {
				w.Header().Set("ETag", etag)
				w.Header().Set("Cache-Control", "no-cache")
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}

	ctx := r.Context()
	live, byPane, _, _ := sp.liveSnapshot(ctx)
	liveDigest := computeAllLiveDigest(live, byPane)
	lr, routerAlive := live[routerName]
	extBefore := s.collectSuperExternalSummaries()
	var revBefore superStateRev
	if inm != "" {
		sp.mu.Lock()
		revBefore = s.computeSuperStateRevLocked(extBefore, allWorkers, tasksSig, liveDigest, routerAlive, lr.Status, now)
		sp.mu.Unlock()
		if etag, ok := s.matchSuperETagCache(allWorkers, revBefore, inm, now); ok {
			w.Header().Set("ETag", etag)
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	sv := s.superStateFromLive(ctx, live, workerLiveSnapshot{at: now, byPane: byPane}, superStateOpts{
		allWorkers:  allWorkers,
		hasTasksSig: true,
		tasksSig:    tasksSig,
		hasExt:      true,
		ext:         extBefore,
		now:         now,
		liveDigest:  liveDigest,
		outStateRev: &revBefore,
	}, nil)
	b, err := json.Marshal(sv)
	if err != nil {
		writeJSON(w, http.StatusOK, sv)
		return
	}
	etag := jsonContentETag(b)
	revAfter := s.computeSuperStateRev(allWorkers, tasksSig, liveDigest, routerAlive, lr.Status, now)
	if revAfter == revBefore {
		s.storeSuperETagCache(allWorkers, revAfter, etag, superViewHasVolatileTTL(&sv), now)
	}
	writePrecheckedJSONETag(w, r, b, etag)
}

func (s *Server) superEvents(w http.ResponseWriter, r *http.Request) {
	sse, ok := newSSE(w)
	if !ok {
		return
	}
	bc := s.broadcaster()
	ch, unsub := bc.subscribeMode(s, false)
	defer unsub()

	skipSuperETag := strings.TrimSpace(r.URL.Query().Get("super_etag"))
	var lastSuperETag string
	var lastHashes superSectionHashes
	var lastTopics []superTopicKey
	var lastWorkers []superWorkerKey
	var hasSentSuper bool
	var lastSeq uint64
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()
	for {
		snap := bc.snapshot()
		if snap.seq > 0 && snap.seq != lastSeq {
			lastSeq = snap.seq
			if snap.hasSuper && snap.superETag != lastSuperETag {
				if skipSuperETag != "" && matchesIfNoneMatch(skipSuperETag, snap.superETag) {
					lastSuperETag = snap.superETag
					lastHashes = snap.superHashes
					lastTopics = snapshotTopicKeys(snap.superTopicEntries)
					lastWorkers = snapshotWorkerKeys(snap.superWorkerEntries)
					hasSentSuper = true
					skipSuperETag = ""
				} else {
					skipSuperETag = ""
					payload := selectSSESuperPayload(snap, hasSentSuper, lastHashes, lastTopics, lastWorkers)
					evName, evData, downgraded := selectSSEFrameOrResync("super", snap.superETag, payload, bc.effectiveMaxFrameBytes())
					lastSuperETag = snap.superETag
					if downgraded {
						bc.sseResyncs.Add(1)
						hasSentSuper = false
						lastHashes = superSectionHashes{}
						lastTopics = nil
						lastWorkers = nil
					} else {
						lastHashes = snap.superHashes
						lastTopics = snapshotTopicKeys(snap.superTopicEntries)
						lastWorkers = snapshotWorkerKeys(snap.superWorkerEntries)
						hasSentSuper = true
					}
					if sse.sendWithID(snap.superETag, evName, evData) != nil {
						return
					}
				}
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			sse.comment()
		case <-ch:
		}
	}
}
