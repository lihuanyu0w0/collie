package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
)

// sendNotifications paces outgoing notifications: messages are coalesced and
// sent at most every 20 seconds, and normally held back while you are looking
// at Collie (within 75 seconds of Seen) unless AlwaysNotify is on. Replies
// originating from an external chat channel (e.g. Feishu /c, /collie, or a
// tracked external origin) and failed immediate sends are exempt from the
// 75-second Web-active silence so they still reach the fallback channel.
func (sp *Super) sendNotifications() {
	sp.mu.Lock()
	if len(sp.notifyBuf) == 0 || time.Since(sp.notifyAt) < 20*time.Second {
		sp.mu.Unlock()
		return
	}
	// Leave in-flight notices queued until the direct send reports its result.
	// The rest of the batch can proceed without waiting for Feishu.
	var notices []notice
	deferred := sp.notifyBuf[:0]
	for _, n := range sp.notifyBuf {
		if n.instant == instantNoticeSending {
			deferred = append(deferred, n)
			continue
		}
		if n.entryID != "" {
			if e := sp.findEntryLocked(n.entryID); e != nil {
				if cleanTopic(n.topic) == "" {
					n.topic = sp.effectiveEntryTopicDisplayLocked(e)
				}
				if strings.TrimSpace(n.workerLabel) == "" {
					n.workerLabel = sp.effectiveEntryWorkerLabelLocked(e)
				}
				if n.targetChannel == "" && e.replyChannel != "" {
					n.targetChannel = e.replyChannel
				}
			}
		}
		if !n.externalOrigin {
			n.externalOrigin = sp.noticeHasExternalOriginLocked(n)
		}
		notices = append(notices, n)
	}
	clear(sp.notifyBuf[len(deferred):])
	sp.notifyBuf = deferred
	if len(notices) == 0 {
		sp.mu.Unlock()
		return
	}
	url, toLark := sp.st.Settings.NotifyWebhook, sp.st.Settings.NotifyLark
	alwaysNotify := sp.st.Settings.AlwaysNotify
	looking := time.Since(sp.seenAt) < 75*time.Second
	seenURL := sp.seenURL
	feishuWS := sp.feishu
	useFeishuWS := feishuWS != nil && feishuWS.CanSendFallback()
	sp.notifyAt = time.Now()
	sp.mu.Unlock()
	if looking && !alwaysNotify {
		var exempt []notice
		for _, n := range notices {
			if n.externalOrigin || n.instant == instantNoticeFailed {
				exempt = append(exempt, n)
			}
		}
		if len(exempt) == 0 {
			return
		}
		notices = exempt
	}
	link := sp.resolveJumpLink(seenURL, "")
	localOnly := sp.integrations != nil && sp.integrations.IsLocalOnly()
	feishuDisabled := sp.integrations != nil && sp.integrations.IsKindDisabled(feishuKind)
	larkDisabled := feishuDisabled || (sp.integrations != nil && sp.integrations.IsKindDisabled("lark"))
	webhookDisabled := localOnly || (sp.integrations != nil && sp.integrations.IsKindDisabled("webhook"))
	if !localOnly && useFeishuWS && !feishuDisabled {
		var pending []notice
		for _, n := range notices {
			if !n.wasSentInstantlyTo(feishuKind) && (n.targetChannel == "" || n.targetChannel == feishuKind) {
				pending = append(pending, n)
			}
		}
		if len(pending) > 0 {
			if err := feishuWS.SendNotices(context.Background(), pending, link); err != nil {
				log.Printf("notify feishu ws: %v", err)
			}
		}
	} else if !localOnly && toLark && !larkDisabled {
		var larkPending []notice
		for _, n := range notices {
			if n.targetChannel == "" || n.targetChannel == feishuKind {
				larkPending = append(larkPending, n)
			}
		}
		if len(larkPending) > 0 {
			if err := larkSendWithSecrets(larkPending, link, sp.secrets, sp.masterToken()); err != nil {
				log.Printf("notify lark: %v", err)
			}
		}
	}
	if !localOnly && sp.integrations != nil && sp.integrations.HasNoticeChannel() {
		sp.integrations.SendNotices(context.Background(), notices, link)
	}
	if webhookDisabled || url == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sendWebhookNotices(ctx, http.DefaultClient, url, notices, sp.secrets, sp.masterToken()); err != nil {
		log.Printf("notify: %v", err)
	}
}

func sendWebhookNotices(ctx context.Context, client *http.Client, webhookURL string, notices []notice, secrets *SecretStore, masterToken string) error {
	webhookURL = strings.TrimSpace(webhookURL)
	if webhookURL == "" || len(notices) == 0 {
		return nil
	}
	filtered := filterNoticesForChannel(notices, "webhook", true)
	if len(filtered) == 0 {
		return nil
	}
	safe, _, _ := filterSafeOutboundNotices("webhook", filtered, secrets, masterToken)
	if len(safe) == 0 {
		return nil
	}
	text := noticesText(safe)
	body, _ := json.Marshal(map[string]any{
		"msg_type": "text", "content": map[string]string{"text": text}, // Feishu/Lark bot
		"text": text, // Slack-style
	})
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// pendingMaxAge bounds unanswered quick-option prompts (--opt) and the hot
// composer-bar window for unscheduled --check cards to 24 hours. Open --check
// cards never expire: once past 24h (or immediately when a future reminder
// timer is linked), they move to the notebook's todos list until explicitly
// closed. Topic views and stale_follow keep --opt cards visible for
// topicPendingMaxAge (7 days).
const (
	pendingMaxAge      = 24 * time.Hour
	topicPendingMaxAge = 7 * 24 * time.Hour
)

// PendingItem is one active Collie message in chat:main (--opt or --check)
// awaiting the human's answer or acknowledgement.
type PendingItem struct {
	ID       string     `json:"id"`
	At       time.Time  `json:"at"`
	Summary  string     `json:"summary"`
	Topic    string     `json:"topic,omitempty"`
	Options  []string   `json:"options,omitempty"`
	Check    bool       `json:"check,omitempty"`
	Kind     string     `json:"kind,omitempty"` // "opt" | "check"
	RemindAt *time.Time `json:"remind_at,omitempty"`
}

// PinnedItem is one message in chat:main manually pinned by the human for
// reference/archiving. Unlike PendingItem, pins never expire on a 24h timer,
// do not mix into the pending bar/badge, and stay until explicitly unpinned.
type PinnedItem struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Summary string    `json:"summary"`
	Role    string    `json:"role"`
	Topic   string    `json:"topic,omitempty"`
}

func pinnableEntry(e *Entry) bool {
	return e != nil && e.ID != "" && (e.Thread == "" || e.Thread == mainThread) && (e.Role == "collie" || e.Role == "user")
}

func (sp *Super) entryByIDCachedLocked(id string) *Entry {
	if id == "" {
		return nil
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if e := sp.st.Entries[i]; e != nil && e.ID == id {
			return e
		}
	}
	if sp.st.offWindowEntries != nil {
		if e, ok := sp.st.offWindowEntries[id]; ok && e != nil {
			return e
		}
	}
	if e, ok := sp.entryCache[id]; ok {
		return e
	}
	if rdb := sp.readDB(); rdb != nil {
		if e := loadEntryByID(rdb, id); e != nil {
			sp.applyPendingSilentAckLocked(e)
			if sp.entryCache == nil {
				sp.entryCache = map[string]*Entry{}
			}
			sp.entryCache[id] = e
			return e
		}
	}
	return nil
}

func (sp *Super) pruneEntryCacheIfUnusedLocked(id string) {
	if sp.entryCache == nil || id == "" {
		return
	}
	if slices.Contains(sp.st.Pinned, id) || slices.Contains(sp.st.PendingIDs, id) {
		return
	}
	delete(sp.entryCache, id)
}

func (sp *Super) persistEntryMutationLocked(e *Entry) {
	if sp == nil || e == nil || e.ID == "" {
		return
	}
	cp := *cloneEntry(e)
	if sp.entryCache != nil {
		if _, ok := sp.entryCache[e.ID]; ok {
			sp.entryCache[e.ID] = &cp
		}
	}
	if sp.humanWrite != nil {
		sp.humanWrite.entries[e.ID] = &cp
		return
	}
	inMem := false
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i] != nil && sp.st.Entries[i].ID == e.ID {
			inMem = true
			break
		}
	}
	if !inMem && sp.db != nil {
		if sp.st.offWindowEntries == nil {
			sp.st.offWindowEntries = make(map[string]*Entry)
		}
		sp.st.offWindowEntries[e.ID] = &cp
		sp.markDirtyLocked()
	}
}

func (sp *Super) trackPendingLocked(id string) {
	if sp == nil || sp.st == nil || id == "" {
		return
	}
	if slices.Contains(sp.st.PendingIDs, id) {
		return
	}
	sp.st.PendingIDs = append(sp.st.PendingIDs, id)
	if n := len(sp.st.PendingIDs); n > maxTrackedPending {
		dropped := append([]string(nil), sp.st.PendingIDs[:n-maxTrackedPending]...)
		sp.st.PendingIDs = append([]string(nil), sp.st.PendingIDs[n-maxTrackedPending:]...)
		log.Printf("pending_ids reached cap (%d); dropping %d oldest: %v", maxTrackedPending, len(dropped), dropped)
		for _, drop := range dropped {
			sp.pruneEntryCacheIfUnusedLocked(drop)
		}
	}
}

func (sp *Super) untrackPendingLocked(id string) bool {
	if sp == nil || sp.st == nil || id == "" {
		return false
	}
	idx := slices.Index(sp.st.PendingIDs, id)
	if idx < 0 {
		return false
	}
	sp.st.PendingIDs = slices.Delete(sp.st.PendingIDs, idx, idx+1)
	sp.pruneEntryCacheIfUnusedLocked(id)
	return true
}

// Pin idempotently pins or unpins one chat:main message and persists it.
func (sp *Super) Pin(id string, pinned bool) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("id is required")
	}
	sp.mu.Lock()
	idx := slices.Index(sp.st.Pinned, id)
	changed := false
	refreshIDs := []string{id}
	if pinned {
		if idx < 0 {
			e := sp.entryByIDCachedLocked(id)
			if !pinnableEntry(e) {
				sp.mu.Unlock()
				return errors.New("找不到这条可钉住的消息")
			}
			sp.st.Pinned = append(sp.st.Pinned, id)
			if n := len(sp.st.Pinned); n > maxPinned {
				dropped := append([]string(nil), sp.st.Pinned[:n-maxPinned]...)
				sp.st.Pinned = append([]string(nil), sp.st.Pinned[n-maxPinned:]...)
				for _, drop := range dropped {
					sp.pruneEntryCacheIfUnusedLocked(drop)
					// The lost +0.35 boost must leave the index too.
					refreshIDs = append(refreshIDs, drop)
				}
			}
			changed = true
		}
	} else if idx >= 0 {
		sp.st.Pinned = slices.Delete(sp.st.Pinned, idx, idx+1)
		sp.pruneEntryCacheIfUnusedLocked(id)
		changed = true
	}
	if changed {
		sp.changedLocked()
	}
	hasDB := sp.db != nil
	sp.mu.Unlock()
	if changed && hasDB {
		sp.flush()
		// flush skips unchanged entry rows, so pin changes never reach the index
		// without this explicit refresh.
		for _, rid := range refreshIDs {
			sp.refreshEntrySearchDoc(rid)
		}
	}
	return nil
}

var errTopicRequired = errors.New("topic is required")

// PinTopic sets or toggles a pinned topic in state, persists it to SQLite, and
// triggers an SSE broadcast when the pinned list changes. Passing nil for
// pinned toggles the topic's current pinned state. Matching is case-insensitive
// over trimmed topic names; on persistence error the in-memory state is kept
// unchanged and no SSE broadcast is emitted.
func (sp *Super) PinTopic(topic string, pinned *bool) (bool, []string, error) {
	topic = cleanPinnedTopicName(topic)
	if topic == "" {
		return false, nil, errTopicRequired
	}
	if sp == nil {
		return false, nil, errors.New("super unavailable")
	}

	sp.flushMu.Lock()
	defer sp.flushMu.Unlock()

	sp.mu.Lock()
	if sp.st == nil {
		sp.mu.Unlock()
		return false, nil, errors.New("state unavailable")
	}
	cur := normalizePinnedTopics(sp.st.PinnedTopics)
	exists := slices.ContainsFunc(cur, func(existing string) bool {
		return pinnedTopicEqual(existing, topic)
	})
	want := !exists
	if pinned != nil {
		want = *pinned
	}
	changed := false
	next := cur
	if want {
		if !exists {
			next = append(slices.Clone(cur), topic)
			if n := len(next); n > maxPinnedTopics {
				next = append([]string(nil), next[n-maxPinnedTopics:]...)
			}
			changed = true
		}
	} else if exists {
		next = slices.DeleteFunc(slices.Clone(cur), func(existing string) bool {
			return pinnedTopicEqual(existing, topic)
		})
		changed = true
	}
	if !changed {
		out := slices.Clone(cur)
		if out == nil {
			out = []string{}
		}
		sp.mu.Unlock()
		return want, out, nil
	}
	if sp.db == nil {
		sp.st.PinnedTopics = next
		out := sp.pinnedTopicsLocked()
		sp.topicGen++
		sp.changedLocked()
		sp.mu.Unlock()
		return want, out, nil
	}
	sp.mu.Unlock()

	var out []string
	err := sp.flushLocked(true, func(snap *State) {
		snap.PinnedTopics = slices.Clone(next)
	}, func() {
		sp.st.PinnedTopics = slices.Clone(next)
		out = sp.pinnedTopicsLocked()
		sp.topicGen++
		sp.broadcastSSELocked()
	})
	if err != nil {
		return false, nil, err
	}
	return want, out, nil
}

// ReorderPinnedTopics updates the persisted display order of already-pinned
// topics in kv['pinned_topics']. Unknown topics in order are ignored, and any
// pinned topics omitted from order remain at the end in their previous order.
func (sp *Super) ReorderPinnedTopics(order []string) ([]string, error) {
	if sp == nil {
		return nil, errors.New("super unavailable")
	}

	sp.flushMu.Lock()
	defer sp.flushMu.Unlock()

	sp.mu.Lock()
	if sp.st == nil {
		sp.mu.Unlock()
		return nil, errors.New("state unavailable")
	}
	cur := normalizePinnedTopics(sp.st.PinnedTopics)
	if len(cur) < 2 {
		out := slices.Clone(cur)
		if out == nil {
			out = []string{}
		}
		sp.mu.Unlock()
		return out, nil
	}
	next := make([]string, 0, len(cur))
	used := make([]bool, len(cur))
	for _, raw := range order {
		cand := cleanPinnedTopicName(raw)
		if cand == "" {
			continue
		}
		for i, existing := range cur {
			if !used[i] && pinnedTopicEqual(existing, cand) {
				used[i] = true
				next = append(next, existing)
				break
			}
		}
	}
	for i, existing := range cur {
		if !used[i] {
			next = append(next, existing)
		}
	}
	if slices.Equal(cur, next) {
		out := slices.Clone(cur)
		sp.mu.Unlock()
		return out, nil
	}
	if sp.db == nil {
		sp.st.PinnedTopics = next
		out := sp.pinnedTopicsLocked()
		sp.topicGen++
		sp.changedLocked()
		sp.mu.Unlock()
		return out, nil
	}
	sp.mu.Unlock()

	var out []string
	err := sp.flushLocked(true, func(snap *State) {
		snap.PinnedTopics = slices.Clone(next)
	}, func() {
		sp.st.PinnedTopics = slices.Clone(next)
		out = sp.pinnedTopicsLocked()
		sp.topicGen++
		sp.broadcastSSELocked()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (sp *Super) pinnedTopicsLocked() []string {
	if sp == nil || sp.st == nil || len(sp.st.PinnedTopics) == 0 {
		return []string{}
	}
	return normalizePinnedTopics(sp.st.PinnedTopics)
}

func (sp *Super) pinnedLocked() []PinnedItem {
	return sp.pinnedWithIndexLocked(nil)
}

func (sp *Super) pinnedWithIndexLocked(byID map[string]*Entry) []PinnedItem {
	return pinnedForState(sp.st, byID, sp.entryByIDCachedLocked)
}

func pinnedForState(st *State, byID map[string]*Entry, entry func(string) *Entry) []PinnedItem {
	if len(st.Pinned) == 0 {
		return []PinnedItem{}
	}
	if byID == nil {
		byID = make(map[string]*Entry, len(st.Entries))
		for _, x := range st.Entries {
			if x != nil && x.ID != "" {
				byID[x.ID] = x
			}
		}
	}
	out := make([]PinnedItem, 0, len(st.Pinned))
	for i := len(st.Pinned) - 1; i >= 0; i-- {
		id := st.Pinned[i]
		e := byID[id]
		if e == nil {
			e = entry(id)
		}
		if !pinnableEntry(e) {
			continue
		}
		sum := pendingEntrySummary(e, e.Options)
		if e.Role == "user" {
			sum = pendingSummary(humanText(e.Text), nil)
			if sum == "" && len(e.Files) > 0 {
				sum = path.Base(strings.ReplaceAll(e.Files[0], "\\", "/"))
			}
		}
		out = append(out, PinnedItem{
			ID:      e.ID,
			At:      e.At,
			Summary: sum,
			Role:    e.Role,
			Topic:   entryTopicWithHistory(e, byID, st.Workers, entry),
		})
	}
	return out
}

// isValidEntryID reports whether id has the canonical entry form "e<positive-int>".
func isValidEntryID(id string) bool {
	if len(id) < 2 || len(id) > 32 || id[0] != 'e' {
		return false
	}
	for i := 1; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return idNum(id) > 0
}

// isValidTriggerID reports whether id has the canonical trigger form "t<positive-int>".
func isValidTriggerID(id string) bool {
	if len(id) < 2 || len(id) > 32 || id[0] != 't' {
		return false
	}
	for i := 1; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return idNum(id) > 0
}

// isSQLiteTriggerLookupID reports whether id should fall back to the SQLite
// triggers table after in-memory Workers/Threads/Triggers misses. It matches
// canonical "t<positive-int>" trigger IDs plus legacy underscore-prefixed
// "t_<suffix>" trigger rows without ever probing triggers for worker slugs.
func isSQLiteTriggerLookupID(id string) bool {
	return isValidTriggerID(id) || (len(id) > 2 && len(id) <= 64 && strings.HasPrefix(id, "t_"))
}

// LastReadEntryID returns the persisted chat:main read cursor, or "" if unset.
func (sp *Super) LastReadEntryID() string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.st.LastReadEntryID
}

// MarkChatReadOpts configures a POST /api/chat/read request. When TopicKeys is
// empty and TimelineOnly is false, it preserves legacy global mark-all-read
// semantics (advancing both LastReadEntryID and TopicReadFloor). When TopicKeys
// is non-empty, only those topic cursors advance; LastReadEntryID also advances
// only if AdvanceGlobal or TimelineOnly is true, without moving TopicReadFloor.
type MarkChatReadOpts struct {
	EntryID       string
	TopicKeys     []string
	TimelineOnly  bool
	AdvanceGlobal bool
}

// MarkChatReadResult reports the resulting read cursors after MarkChatReadWithOptions.
type MarkChatReadResult struct {
	LastReadEntryID  string
	TopicReadFloor   string
	TopicReadCursors map[string]string
	Changed          bool
}

// minRecentEntryNum7d returns the earliest entry number within the 7-day
// retention window via the read-only WAL pool (or 0 when unavailable).
func (sp *Super) minRecentEntryNum7d() int64 {
	if sp == nil {
		return 0
	}
	rdb := sp.readDB()
	if rdb == nil {
		return 0
	}
	var minN int64
	cutoff := sp.now().Add(-topicReadCursorMaxAge).Unix()
	_ = rdb.QueryRow(`SELECT COALESCE(MIN(n), 0) FROM entries WHERE at >= ?`, cutoff).Scan(&minN)
	return minN
}

// minRecentEntryNum7dLocked returns the earliest entry number within the 7-day
// retention window when backed by SQLite (or 0 when unavailable).
func (sp *Super) minRecentEntryNum7dLocked() int64 {
	return sp.minRecentEntryNum7d()
}

// topicReadKeysForEntryLocked resolves the canonical topic_read_cursors keys
// (normalized topic title and/or reply-chain root ID) for entry e.
func (sp *Super) topicReadKeysForEntryLocked(e *Entry) []string {
	if sp == nil || e == nil || e.ID == "" {
		return nil
	}
	var keys []string
	add := func(raw string) {
		k := cleanTopicReadKey(raw)
		if k != "" && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	add(sp.effectiveEntryTopicDisplayLocked(e))
	rootID := e.ID
	seen := map[string]bool{e.ID: true}
	cur := e
	for step := 0; step < 64 && cur != nil && cur.Re != nil && cur.Re.Entry != ""; step++ {
		pid := cur.Re.Entry
		if seen[pid] {
			break
		}
		seen[pid] = true
		rootID = pid
		cur = sp.findEntryLocked(pid)
	}
	add(rootID)
	return keys
}

// advanceTopicReadForEntryLocked advances only the topic read cursor(s) for e
// (and optionally LastReadEntryID for the main timeline divider) while freezing
// TopicReadFloor so other concurrent topics never lose their unread state.
func (sp *Super) advanceTopicReadForEntryLocked(e *Entry, readID string, advanceGlobal bool) bool {
	if sp == nil || sp.st == nil {
		return false
	}
	id := normalizeEntryIDToken(readID)
	if !isValidEntryID(id) {
		return false
	}
	keys := sp.topicReadKeysForEntryLocked(e)
	if len(keys) == 0 && e != nil && e.ID != "" {
		if ck := cleanTopicReadKey(e.ID); ck != "" {
			keys = []string{ck}
		}
	}
	changed := false
	if sp.st.TopicReadFloor == "" && sp.st.LastReadEntryID != "" {
		sp.st.TopicReadFloor = sp.st.LastReadEntryID
	}
	floorN := idNum(sp.st.TopicReadFloor)
	if len(keys) > 0 && idNum(id) > floorN {
		if sp.st.TopicReadCursors == nil {
			sp.st.TopicReadCursors = make(map[string]string, len(keys))
		}
		for _, k := range keys {
			if idNum(id) > idNum(sp.st.TopicReadCursors[k]) {
				sp.st.TopicReadCursors[k] = id
				changed = true
			}
		}
		if changed {
			sp.st.TopicReadCursors = pruneTopicReadCursorsMap(sp.st.TopicReadCursors, sp.st.ClosedTopics, sp.st.TopicReadFloor, 0)
		}
	}
	if advanceGlobal && idNum(id) > idNum(sp.st.LastReadEntryID) {
		sp.st.LastReadEntryID = id
		changed = true
	}
	return changed
}

// MarkChatRead monotonically advances the persisted global chat:main read
// cursor and topic read floor (backward-compatible global mark-all behavior).
func (sp *Super) MarkChatRead(entryID string) (string, bool, error) {
	res, err := sp.MarkChatReadWithOptions(MarkChatReadOpts{EntryID: entryID})
	return res.LastReadEntryID, res.Changed, err
}

// MarkTopicReadForEntry advances the per-topic read cursor for the topic owning
// entryID (and optionally the global timeline divider) without swallowing
// unread state on other concurrent topics.
func (sp *Super) MarkTopicReadForEntry(entryID string, advanceGlobal bool) (MarkChatReadResult, error) {
	id := normalizeEntryIDToken(entryID)
	if !isValidEntryID(id) {
		return MarkChatReadResult{}, errors.New("invalid entry_id")
	}
	sp.mu.Lock()
	var keys []string
	if e := sp.findEntryLocked(id); e != nil {
		keys = sp.topicReadKeysForEntryLocked(e)
	}
	sp.mu.Unlock()
	if len(keys) == 0 {
		if ck := cleanTopicReadKey(id); ck != "" {
			keys = []string{ck}
		}
	}
	return sp.MarkChatReadWithOptions(MarkChatReadOpts{
		EntryID:       id,
		TopicKeys:     keys,
		AdvanceGlobal: advanceGlobal,
	})
}
