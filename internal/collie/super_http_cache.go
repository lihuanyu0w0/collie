package collie

import (
	"crypto/sha256"
	"encoding/binary"
	"sort"
	"time"
)

const (
	maxTodayHTTPCacheEntries  = 16
	maxTopicsHTTPCacheEntries = 16
)

// todayStateRev is an O(1)-for-large-collections revision key for GET /api/super/today.
// Workers and timers are tracked via monotonic generations + lengths rather than
// scanning thousands of entries, while small topic metadata maps are hashed directly
// so even direct in-memory updates invalidate immediately.
type todayStateRev struct {
	dateStr         string
	todayStr        string
	dayStartUnix    int64
	dayEndUnix      int64
	todayStartUnix  int64
	hasState        bool
	hasDB           bool
	dirtyGen        uint64
	sseGen          uint64
	flushGen        uint64
	chatRev         int
	seq             int
	workerGen       uint64
	timerGen        uint64
	topicGen        uint64
	entriesLen      int
	firstEntryID    string
	lastEntryID     string
	workersLen      int
	timersLen       int
	builtinLen      int
	lastReadEntryID string
	topicReadFloor  string
	readCursorsSig  string
	closedSig       string
	topicMetaHash   [16]byte
	dismissedLen    int
	pendingIDsLen   int
	routerErrPtr    *RouterErrorView
	hasRouterErr    bool
	routerErrCode   string
	routerErrKind   string
}

type todayHTTPCacheEntry struct {
	rev        todayStateRev
	body       []byte
	etag       string
	builtAt    time.Time
	validUntil time.Time
	seq        uint64
}

type topicsHTTPCacheSlot struct {
	live  bool
	limit int
}

type topicsListRev struct {
	live            bool
	limit           int
	hasState        bool
	hasDB           bool
	dirtyGen        uint64
	sseGen          uint64
	flushGen        uint64
	chatRev         int
	seq             int
	workerGen       uint64
	timerGen        uint64
	topicGen        uint64
	entriesLen      int
	firstEntryID    string
	lastEntryID     string
	workersLen      int
	timersLen       int
	pinsSig         string
	closedSig       string
	topicMetaHash   [16]byte
	tasksSig        string
	lastReadEntryID string
	topicReadFloor  string
	readCursorsSig  string
	dismissedLen    int
	pendingIDsLen   int
}

type topicsHTTPCacheEntry struct {
	rev        topicsListRev
	body       []byte
	etag       string
	builtAt    time.Time
	validUntil time.Time
	seq        uint64
}

func hashTopicMeta(meta map[string]TopicMeta) [16]byte {
	var out [16]byte
	if len(meta) == 0 {
		return out
	}
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	var buf [8]byte
	for _, k := range keys {
		m := meta[k]
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(m.Summary))
		h.Write([]byte{0})
		binary.LittleEndian.PutUint64(buf[:], uint64(m.UpdatedAt.UTC().UnixNano()))
		h.Write(buf[:])
		binary.LittleEndian.PutUint64(buf[:], uint64(m.ClosedAt.UTC().UnixNano()))
		h.Write(buf[:])
	}
	copy(out[:], h.Sum(nil)[:16])
	return out
}

func (s *Server) computeTodayStateRev(now, todayStart, dayStart time.Time, dateStr string) todayStateRev {
	dayEnd := dayStart.AddDate(0, 0, 1)
	rev := todayStateRev{
		dateStr:        dateStr,
		todayStr:       todayStart.Format("2006-01-02"),
		dayStartUnix:   dayStart.Unix(),
		dayEndUnix:     dayEnd.Unix(),
		todayStartUnix: todayStart.Unix(),
	}
	if s == nil || s.sup == nil {
		return rev
	}
	sp := s.sup
	sp.mu.Lock()
	rev.hasDB = sp.readDB() != nil
	rev.dirtyGen = sp.dirtyGen
	rev.sseGen = sp.sseGeneration()
	rev.flushGen = sp.flushGen
	rev.workerGen = sp.workerGeneration
	rev.timerGen = sp.timerGen
	rev.topicGen = sp.topicGen
	rev.routerErrPtr = sp.routerErr
	if sp.routerErr != nil {
		rev.hasRouterErr = true
		rev.routerErrCode = sp.routerErr.Code
		rev.routerErrKind = sp.routerErr.Kind
	}
	if sp.st != nil {
		rev.hasState = true
		rev.chatRev = sp.st.ChatRevision
		rev.seq = sp.st.Seq
		rev.entriesLen = len(sp.st.Entries)
		if rev.entriesLen > 0 {
			if e := sp.st.Entries[0]; e != nil {
				rev.firstEntryID = e.ID
			}
			if e := sp.st.Entries[rev.entriesLen-1]; e != nil {
				rev.lastEntryID = e.ID
			}
		}
		rev.workersLen = len(sp.st.Workers)
		rev.timersLen = len(sp.st.Timers)
		rev.builtinLen = len(sp.st.BuiltinTimers)
		rev.lastReadEntryID = sp.st.LastReadEntryID
		rev.topicReadFloor = sp.st.TopicReadFloor
		rev.readCursorsSig = topicClosedSignature(sp.st.TopicReadCursors)
		rev.closedSig = topicClosedSignature(sp.st.ClosedTopics)
		rev.topicMetaHash = hashTopicMeta(sp.st.TopicMeta)
		rev.dismissedLen = len(sp.st.Dismissed)
		rev.pendingIDsLen = len(sp.st.PendingIDs)
	}
	sp.mu.Unlock()
	_ = now
	return rev
}

func (s *Server) lookupTodayCache(dateStr string, rev todayStateRev, now time.Time) ([]byte, string, bool) {
	if s == nil {
		return nil, "", false
	}
	s.todayCacheMu.Lock()
	entry, ok := s.todayCache[dateStr]
	s.todayCacheMu.Unlock()
	if !ok || entry.etag == "" || entry.rev != rev {
		return nil, "", false
	}
	if now.Before(entry.builtAt) {
		return nil, "", false
	}
	if !entry.validUntil.IsZero() && !now.Before(entry.validUntil) {
		return nil, "", false
	}
	return entry.body, entry.etag, true
}

func (s *Server) storeTodayCache(dateStr string, rev todayStateRev, body []byte, etag string, builtAt, validUntil time.Time) {
	if s == nil || etag == "" {
		return
	}
	s.todayCacheMu.Lock()
	defer s.todayCacheMu.Unlock()
	if s.todayCache == nil {
		s.todayCache = make(map[string]todayHTTPCacheEntry, 4)
	}
	if _, exists := s.todayCache[dateStr]; !exists && len(s.todayCache) >= maxTodayHTTPCacheEntries {
		var oldestKey string
		var oldestSeq uint64
		for k, v := range s.todayCache {
			if oldestKey == "" || v.seq < oldestSeq {
				oldestKey = k
				oldestSeq = v.seq
			}
		}
		if oldestKey != "" {
			delete(s.todayCache, oldestKey)
		}
	}
	s.todayCacheSeq++
	s.todayCache[dateStr] = todayHTTPCacheEntry{
		rev:        rev,
		body:       body,
		etag:       etag,
		builtAt:    builtAt,
		validUntil: validUntil,
		seq:        s.todayCacheSeq,
	}
}

func minExpiryTime(cur, cand, now time.Time) time.Time {
	if cand.IsZero() {
		return cur
	}
	if !cand.After(now) {
		if cand.Equal(now) {
			cand = now.Add(time.Nanosecond)
		} else {
			return cur
		}
	}
	if cur.IsZero() || cand.Before(cur) {
		return cand
	}
	return cur
}

func (s *Server) computeTopicsListRev(live bool, limit int, tasksSig string) topicsListRev {
	rev := topicsListRev{
		live:  live,
		limit: limit,
	}
	if live {
		rev.tasksSig = tasksSig
	}
	if s == nil || s.sup == nil {
		return rev
	}
	sp := s.sup
	sp.mu.Lock()
	rev.hasDB = sp.readDB() != nil
	rev.dirtyGen = sp.dirtyGen
	rev.sseGen = sp.sseGeneration()
	rev.flushGen = sp.flushGen
	rev.workerGen = sp.workerGeneration
	rev.timerGen = sp.timerGen
	rev.topicGen = sp.topicGen
	if sp.st != nil {
		rev.hasState = true
		rev.chatRev = sp.st.ChatRevision
		rev.seq = sp.st.Seq
		rev.entriesLen = len(sp.st.Entries)
		if rev.entriesLen > 0 {
			if e := sp.st.Entries[0]; e != nil {
				rev.firstEntryID = e.ID
			}
			if e := sp.st.Entries[rev.entriesLen-1]; e != nil {
				rev.lastEntryID = e.ID
			}
		}
		rev.workersLen = len(sp.st.Workers)
		rev.timersLen = len(sp.st.Timers)
		rev.pinsSig = topicPinsSignature(sp.st.PinnedTopics)
		rev.closedSig = topicClosedSignature(sp.st.ClosedTopics)
		rev.topicMetaHash = hashTopicMeta(sp.st.TopicMeta)
		if live {
			rev.lastReadEntryID = sp.st.LastReadEntryID
			rev.topicReadFloor = sp.st.TopicReadFloor
			rev.readCursorsSig = topicClosedSignature(sp.st.TopicReadCursors)
			rev.dismissedLen = len(sp.st.Dismissed)
			rev.pendingIDsLen = len(sp.st.PendingIDs)
		}
	}
	sp.mu.Unlock()
	return rev
}

func (s *Server) lookupTopicsCache(slot topicsHTTPCacheSlot, rev topicsListRev, now time.Time) ([]byte, string, bool) {
	if s == nil {
		return nil, "", false
	}
	s.topicsCacheMu.Lock()
	entry, ok := s.topicsCache[slot]
	s.topicsCacheMu.Unlock()
	if !ok || entry.etag == "" || entry.rev != rev {
		return nil, "", false
	}
	if slot.live {
		if now.Before(entry.builtAt) {
			return nil, "", false
		}
		if !entry.validUntil.IsZero() && !now.Before(entry.validUntil) {
			return nil, "", false
		}
	}
	return entry.body, entry.etag, true
}

func (s *Server) storeTopicsCache(slot topicsHTTPCacheSlot, rev topicsListRev, body []byte, etag string, builtAt, validUntil time.Time) {
	if s == nil || etag == "" {
		return
	}
	s.topicsCacheMu.Lock()
	defer s.topicsCacheMu.Unlock()
	if s.topicsCache == nil {
		s.topicsCache = make(map[topicsHTTPCacheSlot]topicsHTTPCacheEntry, 4)
	}
	if _, exists := s.topicsCache[slot]; !exists && len(s.topicsCache) >= maxTopicsHTTPCacheEntries {
		var oldestKey topicsHTTPCacheSlot
		var oldestSeq uint64
		first := true
		for k, v := range s.topicsCache {
			if first || v.seq < oldestSeq {
				oldestKey = k
				oldestSeq = v.seq
				first = false
			}
		}
		if !first {
			delete(s.topicsCache, oldestKey)
		}
	}
	s.topicsCacheSeq++
	s.topicsCache[slot] = topicsHTTPCacheEntry{
		rev:        rev,
		body:       body,
		etag:       etag,
		builtAt:    builtAt,
		validUntil: validUntil,
		seq:        s.topicsCacheSeq,
	}
}
