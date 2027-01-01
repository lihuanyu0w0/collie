package collie

import (
	"regexp"
	"strings"
	"time"
)

// quoteLine is a Quote as one line: "你：首页加一个暗色模式…".
func (q *Quote) line() string {
	t := strings.Join(strings.Fields(q.Text), " ")
	if t == "" {
		return q.Who
	}
	if q.Who == "" {
		return clip(t, 60)
	}
	return q.Who + "：" + clip(t, 60)
}

// workerChatterRe and workerSleepChatterRe mirror web/js/04-collie-chat.js
// CHATTER / WORKER_SLEEP_CHATTER so quotes never target an event row that the
// main chat timeline intentionally hides.
var workerChatterRe = regexp.MustCompile(`\s(完成了一轮|等你确认|已停止|已退出|回来了（herdr 恢复了它的窗格）)$`)

var workerSleepChatterRe = regexp.MustCompile(`^已自动休眠\s+\S+`)

// isWorkerErrorEvent reports whether e is a timeline error event owned by a
// single background worker (as opposed to Router/Hub/system, external Forge/CI,
// or Peer alerts). Mirrors web/js/04-collie-chat.js isWorkerErrorEvent.
func isWorkerErrorEvent(e *Entry) bool {
	if e == nil || e.Role != "event" || e.Tone != "error" {
		return false
	}
	ref := strings.TrimSpace(e.Ref)
	if ref == routerName || isPeerEventRef(ref) || strings.HasPrefix(ref, "peer-bc:") || strings.HasPrefix(ref, "peers:") {
		return false
	}
	if strings.TrimSpace(e.WorkerID) != "" {
		return true
	}
	return isWorkerEntryRef(ref)
}

func isVisibleTimelineEvent(e *Entry) bool {
	if e == nil || e.ID == "" || e.Role != "event" {
		return false
	}
	if e.Ref == routerName && e.Tone == "info" {
		return false
	}
	if e.Ref != "" && e.Ref != routerName && (e.Tone == "done" || e.Tone == "info" || e.Tone == "blocked") && workerChatterRe.MatchString(e.Text) {
		return false
	}
	if e.Ref != "" && e.Ref != routerName && e.Tone == "info" && workerSleepChatterRe.MatchString(e.Text) {
		return false
	}
	if isWorkerErrorEvent(e) {
		return false
	}
	if e.Ref != "" && e.Ref != routerName && !isPeerEventRef(e.Ref) &&
		e.Tone != "spawn" && e.Tone != "error" && e.Tone != "blocked" &&
		searchWorkerReportRe.MatchString(e.Text) {
		return false
	}
	return true
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// workerTriggerEntryLocked prefers the explicitly linked timeline row. For
// hidden events it can use a visible anchor from the same worker incarnation.
func (sp *Super) workerTriggerEntryLocked(t *Trigger, name string) (string, *Entry) {
	id := t.Meta[triggerMetaWorkerID]
	var linked *Entry
	if t.Entry != "" {
		linked = sp.findEntryLocked(t.Entry)
		if linked != nil && id != "" && linked.WorkerID != id {
			linked = nil
		}
		if isVisibleTimelineEvent(linked) {
			return linked.ID, linked
		}
	}
	if len(t.Meta) > 0 && t.Meta[triggerMetaKind] == workerTriggerReport {
		return "", linked
	}
	if name == "" || (sp.st.Workers[name] != nil && sp.workerForIdentityLocked(name, id, t.At) == nil) {
		return "", linked
	}

	if len(t.Meta) == 0 {
		kind, _ := legacyWorkerTriggerDetails(t, name)
		if kind == workerTriggerReport {
			return "", linked
		}
		if kind == workerTriggerStartFailure {
			if e := sp.legacyWorkerTimelineEntryLocked(t, name, kind); e != nil {
				return e.ID, e
			}
		}
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if !isVisibleTimelineEvent(e) || e.Ref != name || e.WorkerID != id || !workerEventOnThread(t, e) {
			continue
		}
		if id == "" && !t.At.IsZero() && e.At.After(t.At.Add(2*time.Second)) {
			continue
		}
		if linked == nil {
			linked = e
		}
		return e.ID, linked
	}
	return "", linked
}

func workerEventOnThread(t *Trigger, e *Entry) bool {
	return t.Thread == "" || e.Thread == "" || t.Thread == e.Thread
}

// Older reports and start failures could be written without an entry link.
func (sp *Super) legacyWorkerTimelineEntryLocked(t *Trigger, name, kind string) *Entry {
	var best *Entry
	bestDiff := 10 * time.Second
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if !isVisibleTimelineEvent(e) || e.Ref != name || e.WorkerID != "" || !workerEventOnThread(t, e) {
			continue
		}
		if kind == workerTriggerReport && (e.Tone != "done" || !strings.HasPrefix(e.Text, name+" 回报：")) {
			continue
		}
		if kind == workerTriggerStartFailure && e.Tone != "error" {
			continue
		}
		if t.At.IsZero() || e.At.IsZero() {
			return e
		}
		if diff := e.At.Sub(t.At).Abs(); diff <= bestDiff {
			best, bestDiff = e, diff
		}
	}
	return best
}

func cleanWorkerEventText(text, name string) string {
	s := strings.TrimSpace(text)
	if name == "" {
		return s
	}
	for _, p := range []string{name + " 回报：", name + " 的 ", name + " "} {
		if strings.HasPrefix(s, p) {
			return strings.TrimSpace(strings.TrimPrefix(s, p))
		}
	}
	return s
}

func workerQuoteText(t *Trigger, linked *Entry, w *Worker, name string) string {
	if len(t.Meta) > 0 {
		return t.Meta[triggerMetaSummary]
	}
	if _, summary := legacyWorkerTriggerDetails(t, name); summary != "" {
		return clip(summary, 600)
	}
	if text := strings.TrimSpace(t.Text); text != "" {
		if isWorkerInitialBrief(t) && w != nil && strings.TrimSpace(w.Task) != "" {
			return clip(w.Task, 600)
		}
		return clip(text, 600)
	}
	if linked != nil && linked.Tone != "spawn" && strings.TrimSpace(linked.Text) != "" {
		return clip(cleanWorkerEventText(linked.Text, name), 600)
	}
	if w != nil {
		return clip(w.Task, 600)
	}
	return ""
}

func workerScreenQuote(label, body string) string {
	body = strings.TrimSpace(body)
	if body == "" || body == "(no output captured)" {
		return label
	}
	return label + "：" + body
}

// legacyWorkerTriggerDetails is only for rows stored before trigger metadata.
func legacyWorkerTriggerDetails(t *Trigger, name string) (kind, summary string) {
	raw := strings.TrimSpace(t.Text)
	if body, ok := cutPrefixFold(raw, "report from "+name+":"); ok {
		return workerTriggerReport, strings.TrimSpace(body)
	}
	if t.Source == "system" && t.From == "watchdog" {
		if body, ok := strings.CutPrefix(raw, "watchdog:"); ok {
			body, _, _ = strings.Cut(body, " Inspect with")
			body, _, _ = strings.Cut(body, " Check `")
			return workerTriggerWatchdog, strings.TrimSpace(body)
		}
	}
	body, ok := cutPrefixFold(raw, "worker "+name+" ")
	if !ok {
		return "", ""
	}
	switch {
	case strings.HasPrefix(body, "finished a turn."):
		_, last, _ := strings.Cut(body, "Last message:")
		if last = strings.TrimSpace(last); last != "" && last != "(no output captured)" {
			return workerTriggerTurn, last
		}
		return workerTriggerTurn, "完成了一轮"
	case strings.HasPrefix(body, "is BLOCKED on a dialog"):
		_, screen, _ := strings.Cut(body, "Screen:\n")
		screen, _, _ = strings.Cut(screen, "\nIf the answer follows")
		return workerTriggerBlocked, workerScreenQuote("等你确认", screen)
	case strings.HasPrefix(body, "failed to start"):
		_, detail, _ := strings.Cut(body, ":")
		return workerTriggerStartFailure, workerScreenQuote("启动失败", detail)
	case strings.HasPrefix(body, "stopped on an error"):
		_, detail, ok := strings.Cut(body, ":")
		if !ok {
			return workerTriggerError, raw
		}
		detail, _, _ = strings.Cut(detail, "\nLast message before it:")
		detail, _, _ = strings.Cut(detail, "\nLast:\n")
		return workerTriggerError, workerScreenQuote("出错了", detail)
	case strings.HasPrefix(body, "failed:"):
		body, _, _ = strings.Cut(body, "\nFix the cause")
		return workerTriggerError, body
	case strings.HasPrefix(body, "stopped on "), strings.HasPrefix(body, "did not "), strings.HasPrefix(body, "settled with "):
		return workerTriggerError, raw
	case strings.HasPrefix(body, "exited"):
		return workerTriggerExited, "已退出"
	case strings.HasPrefix(body, "is back"):
		return workerTriggerRestored, "回来了（herdr 恢复了它的窗格）"
	}
	return "", ""
}

// routerHasDeliveryHistoryLocked reports whether this Super has actually run
// a live router session or delivered a turn via deliverWithLive (distinguishing
// production/integration turns from direct unit tests that ingest a trigger and
// call Reply immediately without ever running the router loop).
func (sp *Super) routerHasDeliveryHistoryLocked() bool {
	if sp == nil || sp.st == nil {
		return false
	}
	return sp.routerWasAlive || !sp.routerAskedAt.IsZero()
}

func peerRefPrefix(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "peer:") {
		return ""
	}
	peerID, _, _ := strings.Cut(strings.TrimPrefix(s, "peer:"), ":")
	peerID = strings.TrimSpace(peerID)
	if peerID == "" {
		return ""
	}
	return "peer:" + peerID + ":"
}

// isPureCurrentTurnPeerTriggerLocked reports whether t belongs to the Router's
// current active turn (routerTurnTriggers / in-flight routerDelivering) and
// every actionable trigger in that turn comes from the same peer (peerPrefix).
// Mixed turns (human chat, worker events, timers, or a different peer) return
// false so explicit --re binding cannot cross-wire unrelated triggers onto an
// existing non-peer topic.
func (sp *Super) isPureCurrentTurnPeerTriggerLocked(t *Trigger, peerPrefix string) bool {
	if sp == nil || sp.st == nil || t == nil || t.ID == "" || peerPrefix == "" {
		return false
	}
	if len(sp.routerTurnTriggers) == 0 && len(sp.routerDelivering) == 0 {
		return false
	}
	foundTarget := false
	checkTrigger := func(tid string) bool {
		tr := sp.findTriggerLocked(tid)
		if tr == nil {
			return false
		}
		if tr.Status == "ignored" || tr.Source == "router" {
			return true
		}
		if len(tr.Targets) > 0 && !contains(tr.Targets, routerName) {
			return true
		}
		if tr.Source == "system" && tr.From == "collie" {
			return true
		}
		if !strings.HasPrefix(tr.Source, "peer:") {
			return false
		}
		trPrefix := peerRefPrefix(tr.Thread)
		if trPrefix == "" {
			trPrefix = peerRefPrefix(tr.Source)
		}
		if trPrefix != peerPrefix {
			return false
		}
		if tr.ID == t.ID {
			foundTarget = true
		}
		return true
	}
	for _, tid := range sp.routerTurnTriggers {
		if !checkTrigger(tid) {
			return false
		}
	}
	for tid, delivering := range sp.routerDelivering {
		if !delivering || contains(sp.routerTurnTriggers, tid) {
			continue
		}
		if !checkTrigger(tid) {
			return false
		}
	}
	return foundTarget
}

// peerTriggerConflictsWithTopicLocked reports whether a peer:* trigger is being
// attached to an explicit --topic that already exists in chat:main for
// unrelated non-peer (or different-peer) entries. Brand-new topic titles,
// topics already linked to the same peer (<peer_id>, across topic_id sessions),
// and existing non-peer topics bound during an active pure same-peer turn
// (when no different peer owns the topic) are allowed.
func (sp *Super) peerTriggerConflictsWithTopicLocked(t *Trigger, tp string) bool {
	if sp == nil || sp.st == nil || t == nil || !strings.HasPrefix(t.Source, "peer:") {
		return false
	}
	tpKey := normalizeTopicKey(tp)
	if tpKey == "" {
		return false
	}
	if tKey := normalizeTopicKey(t.Topic); tKey != "" {
		return tKey != tpKey
	}
	peerThread := strings.TrimSpace(t.Thread)
	peerPrefix := peerRefPrefix(peerThread)
	if peerPrefix == "" {
		peerPrefix = peerRefPrefix(t.Source)
	}
	peerEntryID := strings.TrimSpace(t.Entry)
	matchesPeer := func(ref string) bool {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return false
		}
		if peerThread != "" && ref == peerThread {
			return true
		}
		return peerPrefix != "" && strings.HasPrefix(ref, peerPrefix)
	}
	hasExisting := false
	hasMatch := false
	hasOtherPeer := false
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || normalizeThreadID(e.Thread) != mainThread {
			continue
		}
		if normalizeTopicKey(e.Topic) != tpKey {
			continue
		}
		hasExisting = true
		if (peerEntryID != "" && (e.ID == peerEntryID || (e.Re != nil && e.Re.Entry == peerEntryID))) ||
			matchesPeer(e.Ref) {
			hasMatch = true
			continue
		}
		if otherPrefix := peerRefPrefix(e.Ref); otherPrefix != "" && otherPrefix != peerPrefix {
			hasOtherPeer = true
		} else if e.Re != nil && e.Re.Entry != "" {
			if refE := sp.findEntryLocked(e.Re.Entry); refE != nil {
				if otherPrefix := peerRefPrefix(refE.Ref); otherPrefix != "" && otherPrefix != peerPrefix {
					hasOtherPeer = true
				}
			}
		}
	}
	for _, w := range sp.st.Workers {
		if w == nil || normalizeTopicKey(w.Topic) != tpKey {
			continue
		}
		hasExisting = true
		if matchesPeer(w.Thread) {
			hasMatch = true
			continue
		}
		if otherPrefix := peerRefPrefix(w.Thread); otherPrefix != "" && otherPrefix != peerPrefix {
			hasOtherPeer = true
		}
	}
	if !hasExisting || hasMatch {
		return false
	}
	if hasOtherPeer {
		return true
	}
	return !sp.isPureCurrentTurnPeerTriggerLocked(t, peerPrefix)
}

// resolveReplyQuoteLocked validates and resolves --re for ReplyWithTopic.
// Guards against guessed/hallucinated trigger IDs (undelivered queued triggers
// sitting in the inbox, ignored triggers, or peer:* triggers conflicting with
// an unrelated existing --topic) so neither e.Re nor downstream metadata (Ref,
// origin chain, topic, Feishu routing) is polluted.
func (sp *Super) resolveReplyQuoteLocked(reID, tp string) (*Quote, string, string) {
	raw := strings.TrimSpace(reID)
	id := strings.TrimPrefix(raw, "#")
	if id == "" {
		return nil, "", ""
	}
	if sp.findEntryLocked(id) != nil {
		q, warn := sp.derefReplyQuoteLocked(id, raw)
		return q, raw, warn
	}
	t := sp.findTriggerLocked(id)
	if t == nil {
		return nil, "", "--re " + raw + " is not an event or message I know; the reply went out without it"
	}
	if t.Status == "ignored" {
		return nil, "", "--re " + raw + " was ignored and never delivered; the reply went out without it"
	}
	if t.Status == "queued" && !sp.routerDelivering[t.ID] && sp.routerHasDeliveryHistoryLocked() {
		return nil, "", "--re " + raw + " is still queued and has not been delivered yet; the reply went out without it"
	}
	if strings.HasPrefix(t.Source, "peer:") && sp.peerTriggerConflictsWithTopicLocked(t, tp) {
		return nil, "", "--re " + raw + " belongs to peer thread " + t.Thread + " which conflicts with existing --topic " + strconvQuote(tp) + "; the reply went out without it"
	}
	q, warn := sp.derefReplyQuoteLocked(id, raw)
	if q == nil && warn == "" {
		// Known internal system triggers (with no human origin and no worker) still
		// settle on the control plane without emitting a display quote or a bogus warning.
		if t.Source == "system" {
			return nil, raw, ""
		}
		return nil, "", "--re " + raw + " is not an event or message I know; the reply went out without it"
	}
	return q, raw, warn
}

func workerTriggerSemanticallyHidden(t *Trigger, name string) bool {
	if t == nil || t.Source != "worker" || name == "" {
		return false
	}
	kind := t.Meta[triggerMetaKind]
	if len(t.Meta) == 0 {
		kind, _ = legacyWorkerTriggerDetails(t, name)
	}
	switch kind {
	case workerTriggerReport, workerTriggerTurn, workerTriggerBlocked, workerTriggerError, workerTriggerExited, workerTriggerRestored, workerTriggerHibernated:
		return true
	}
	return false
}

// hiddenWorkerEventNameLocked identifies worker chatter behind either an
// entry ID or a trigger ID. New triggers carry their own event kind.
func (sp *Super) hiddenWorkerEventNameLocked(id string) string {
	id = strings.TrimPrefix(strings.TrimSpace(id), "#")
	if id == "" {
		return ""
	}
	hiddenEventName := func(e *Entry) string {
		if e == nil || e.Role != "event" || isVisibleTimelineEvent(e) {
			return ""
		}
		ref := strings.TrimSpace(e.Ref)
		if !isWorkerEntryRef(ref) {
			return ""
		}
		return ref
	}
	if e := sp.findEntryLocked(id); e != nil {
		return hiddenEventName(e)
	}
	t := sp.findTriggerLocked(id)
	if t == nil || t.Source != "worker" {
		return ""
	}
	name := workerTriggerName(t)
	if name == "" {
		return ""
	}
	if len(t.Meta) > 0 {
		if workerTriggerSemanticallyHidden(t, name) {
			return name
		}
		return ""
	}
	if t.Entry != "" {
		if hiddenEventName(sp.findEntryLocked(t.Entry)) != "" {
			return name
		}
		return ""
	}
	// Pure chatter/error/exit triggers are identified by their semantics. Do not
	// rely on workerTriggerEntryLocked here: when the worker also has a visible
	// spawn row, it returns that row and would hide the fact that this trigger
	// actually stands for an invisible timeline event.
	if workerTriggerSemanticallyHidden(t, name) {
		return name
	}
	// Other legacy triggers carry no entry link: treat them as hidden only when
	// no visible timeline row anchors them AND the worker does have an invisible
	// event row to dereference from. A bare trigger with no event rows at all
	// (e.g. a synthetic unit-test report) keeps its own worker quote.
	if eid, _ := sp.workerTriggerEntryLocked(t, name); eid == "" {
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			e := sp.st.Entries[i]
			if e == nil || e.Role != "event" || e.Ref != name || isVisibleTimelineEvent(e) {
				continue
			}
			if t.Thread == "" || e.Thread == "" || e.Thread == t.Thread {
				return name
			}
		}
	}
	return ""
}

// A reference with an ID must match exactly. Rows predating IDs still use
// their names, with the creation and origin timestamps as a best-effort guard.
func workerMatchesEvent(w *Worker, id string, at time.Time, entry func(string) *Entry) bool {
	return workerIDMatches(w, id) && (id != "" || !workerStartedAfterEvent(w, at, entry))
}

func workerIDMatches(w *Worker, id string) bool {
	return w != nil && (id == "" || w.ID == id)
}

func workerStartedAfterEvent(w *Worker, eventAt time.Time, entry func(string) *Entry) bool {
	if eventAt.IsZero() {
		return false
	}
	if !w.CreatedAt.IsZero() && eventAt.Before(w.CreatedAt) {
		return true
	}
	if entry != nil && w.OriginEntry != "" {
		if origin := entry(w.OriginEntry); origin != nil && eventAt.Before(origin.At) {
			return true
		}
	}
	return false
}

func (sp *Super) workerForEventLocked(name string, at time.Time) *Worker {
	return sp.workerForIdentityLocked(name, "", at)
}

func (sp *Super) workerForIdentityLocked(name, id string, at time.Time) *Worker {
	if sp == nil || sp.st == nil {
		return nil
	}
	w := sp.st.Workers[strings.TrimSpace(name)]
	if workerMatchesEvent(w, id, at, sp.findEntryLocked) {
		return w
	}
	return nil
}

func workerTriggerName(t *Trigger) string {
	if t.Source == "worker" {
		return orStr(strings.TrimSpace(t.Ref), strings.TrimSpace(t.From))
	}
	return strings.TrimSpace(t.Ref)
}

func (sp *Super) workerForTriggerLocked(t *Trigger) *Worker {
	return sp.workerForIdentityLocked(workerTriggerName(t), t.Meta[triggerMetaWorkerID], t.At)
}

func (sp *Super) workerTopicForTriggerLocked(t *Trigger) string {
	if t.Source == "worker" || (t.Source == "system" && t.From == "watchdog") {
		if w := sp.workerForTriggerLocked(t); w != nil {
			return sp.workerTopicLocked(w.Name)
		}
	}
	return ""
}

func (sp *Super) workerForQuoteLocked(q *Quote, replyAt time.Time) *Worker {
	return sp.workerForIdentityLocked(q.Worker, q.WorkerID, quotedWorkerEventAt(q, replyAt, sp.findEntryLocked))
}

// A linked worker event supplies its own timestamp. Older worker-only quotes
// can only use the containing reply's time as an upper bound.
func quotedWorkerEventAt(q *Quote, replyAt time.Time, entry func(string) *Entry) time.Time {
	if q.WorkerID == "" && q.Entry != "" && entry != nil {
		if e := entry(q.Entry); e != nil && e.Role == "event" && e.Ref == q.Worker {
			return e.At
		}
	}
	return replyAt
}

// humanOriginQuoteForWorkerLocked also reports whether the origin chain
// could be attributed to the recorded workers.
func (sp *Super) humanOriginQuoteForWorkerLocked(w *Worker) (*Quote, bool) {
	if w == nil {
		return nil, false
	}
	seen := map[string]bool{}
	id := strings.TrimSpace(w.OriginEntry)
	for depth := 0; id != "" && depth < 6 && !seen[id]; depth++ {
		seen[id] = true
		e := sp.findEntryLocked(id)
		if e == nil {
			break
		}
		switch e.Role {
		case "user":
			return sp.quoteLocked(e.ID), true
		case "collie":
			if e.Pick != nil && (e.Pick.State == "picked" || e.Pick.State == "custom") && e.Pick.Text != "" {
				return &Quote{Entry: e.ID, Who: "你选择了", Text: "「" + e.Pick.Text + "」"}, true
			}
			if e.Re != nil {
				id = strings.TrimSpace(e.Re.Entry)
				continue
			}
		case "event":
			if isWorkerEntryRef(e.Ref) {
				parent := sp.workerForIdentityLocked(e.Ref, e.WorkerID, e.At)
				if parent == nil {
					return nil, false
				}
				id = strings.TrimSpace(parent.OriginEntry)
				continue
			}
		}
		break
	}
	return nil, true
}

// replyTurnOriginLocked keeps stale worker events out of implicit reply
// origin selection, including mixed turns that would bind a reply to them.
func (sp *Super) replyTurnOriginLocked(thread, topic string) string {
	for _, id := range sp.routerTurnTriggers {
		t := sp.findTriggerLocked(id)
		if t == nil || t.Status == "ignored" || normalizeThreadID(t.Thread) != normalizeThreadID(thread) {
			continue
		}
		if t.Source == "worker" && t.Meta[triggerMetaWorkerID] != "" &&
			(len(t.Targets) == 0 || contains(t.Targets, routerName)) && sp.workerForTriggerLocked(t) == nil {
			return ""
		}
	}
	return sp.captureDeliveredReplyOriginLocked(thread, topic)
}

// replyOriginChainLocked is used by outbound routing and topic backbinding.
// Resolve worker links against their recorded identity before following an origin.
func (sp *Super) replyOriginChainLocked(q *Quote, reID string, at time.Time) []string {
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	var walkEntry func(string, int)
	var walkQuote func(*Quote, time.Time, int)
	walkWorker := func(w *Worker, depth int) {
		if w != nil {
			add(strings.TrimSpace(w.OriginEntry))
			walkEntry(w.OriginEntry, depth)
		}
	}
	walkEntry = func(id string, depth int) {
		id = strings.TrimSpace(id)
		if id == "" || depth > 6 {
			return
		}
		e := sp.findEntryLocked(id)
		if e == nil {
			return
		}
		switch e.Role {
		case "event":
			if isWorkerEntryRef(e.Ref) {
				walkWorker(sp.workerForIdentityLocked(e.Ref, e.WorkerID, e.At), depth+1)
			}
		case "collie":
			walkQuote(e.Re, e.At, depth+1)
		}
	}
	walkQuote = func(q *Quote, at time.Time, depth int) {
		if q == nil || depth > 6 {
			return
		}
		add(strings.TrimSpace(q.Entry))
		if q.Worker != "" {
			walkWorker(sp.workerForQuoteLocked(q, at), depth+1)
		}
		walkEntry(q.Entry, depth+1)
	}
	walkQuote(q, at, 0)
	if id := strings.TrimPrefix(strings.TrimSpace(reID), "#"); id != "" {
		if t := sp.findTriggerLocked(id); t != nil {
			switch t.Source {
			case "chat":
				add(strings.TrimSpace(t.Ref))
				walkEntry(t.Ref, 1)
			case "worker":
				walkWorker(sp.workerForTriggerLocked(t), 1)
			}
		}
	}
	return ids
}
