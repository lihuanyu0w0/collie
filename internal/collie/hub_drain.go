package collie

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const (
	defaultHubDrainTimeout = 10 * time.Second
	minHubDrainTimeout     = 100 * time.Millisecond
	maxHubDrainTimeout     = 5 * time.Minute
)

type hubDrainResult struct {
	OK                bool   `json:"ok"`
	Drained           bool   `json:"drained"`
	TimedOut          bool   `json:"timed_out,omitempty"`
	InFlight          int    `json:"in_flight,omitempty"`
	WALCheckpointed   bool   `json:"wal_checkpointed"`
	WALBusy           int    `json:"wal_busy,omitempty"`
	WALFrames         int    `json:"wal_checkpointed_frames,omitempty"`
	DisconnectedNodes int    `json:"disconnected_nodes"`
	Error             string `json:"error,omitempty"`
	DurationMS        int64  `json:"duration_ms"`
}

func (s *Server) isDraining() bool { return s != nil && s.draining.Load() }

func (sp *Super) isDraining() bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.draining
}

func (s *Server) setDraining(v bool) {
	if s == nil {
		return
	}
	s.draining.Store(v)
	if s.herdr != nil {
		s.herdr.SetDraining(v)
	}
	if s.sup != nil {
		s.sup.mu.Lock()
		s.sup.draining = v
		s.sup.mu.Unlock()
	}
}

func (sp *Super) drainInFlight() int {
	if sp == nil {
		return 0
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.hubDeliveries + len(sp.routerDelivering) + len(sp.timerCheckInFlight) + boolToInt(!sp.routerAskedAt.IsZero())
}

func (sp *Super) waitDrainIdle(ctx context.Context) (int, bool) {
	if n := sp.drainInFlight(); n == 0 || ctx.Err() != nil {
		return n, n > 0
	}
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return sp.drainInFlight(), true
		case <-tick.C:
			if sp.drainInFlight() == 0 {
				return 0, false
			}
		}
	}
}

func isDrainBlockedRequest(method, path string) bool {
	if method != http.MethodPost {
		return false
	}
	switch path {
	case "/api/super/say", "/api/super/resend", "/api/super/ask-reply",
		"/api/super/spawn", "/api/super/send", "/api/super/dream", "/api/super/handover":
		return true
	}
	return strings.HasPrefix(path, "/api/super/timers/") && strings.HasSuffix(path, "/run")
}

func (s *Server) writeDraining(w http.ResponseWriter) {
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub is draining", "code": "hub_draining"})
}

func (s *Server) flushCheckpointAndDetach(ctx context.Context, closeDB bool) (walRes walCheckpointResult, walOK bool, detached int, errMsg string) {
	recordErr := func(err error) {
		if err != nil && errMsg == "" {
			errMsg = err.Error()
		}
	}
	// Disconnect remote tunnels first (keeping remote herdr/workers alive) so
	// no new node-originated state changes occur after flush and WAL truncate.
	if s.herdr != nil {
		detached = s.herdr.DisconnectRemoteNodes()
	}
	if s.auths != nil {
		recordErr(s.auths.save())
	}
	if s.sup != nil {
		recordErr(s.sup.flushErr())
		recordErr(s.seen.flush())
		snapCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		s.sup.waitMemorySnapshots(snapCtx)
		cancel()
		s.sup.waitDBMaintenance()
		if closeDB {
			s.sup.closeReadDB()
		} else if s.sup.roDB != nil {
			// Recycle idle read-only pool connections so stale handles release WAL
			// read marks without breaking active HTTP reads during exit:false drains.
			s.sup.roDB.SetMaxIdleConns(0)
			s.sup.roDB.SetMaxIdleConns(sqliteReadPoolMaxIdle)
		}
		if s.sup.db != nil {
			cpBase := ctx
			if cpBase == nil || errors.Is(cpBase.Err(), context.DeadlineExceeded) {
				cpBase = context.Background()
			}
			cpCtx, cpCancel := context.WithTimeout(cpBase, max(walCheckpointMaxWait*4, 2*time.Second))
			defer cpCancel()
			if r, err := walCheckpointBounded(cpCtx, s.sup.db, "TRUNCATE", walCheckpointMaxWait); err != nil {
				recordErr(err)
			} else {
				walRes, walOK = r, r.Busy == 0
			}
			if closeDB {
				_ = s.sup.db.Close()
			}
		}
	}
	return
}

// Drain stops accepting new turns and timer fires, waits bounded by ctx for
// in-flight work, stops background loops, disconnects remote node tunnels
// (keeping remote herdr/workers alive), flushes state, and truncates the WAL.
func (s *Server) Drain(ctx context.Context) hubDrainResult {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	if s.drained {
		return s.lastDrainResult
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), defaultHubDrainTimeout)
		defer cancel()
	}
	start := time.Now()
	s.setDraining(true)
	inFlight, timedOut := s.sup.waitDrainIdle(ctx)
	if s.stopRunLoop != nil {
		stopBase := ctx
		if errors.Is(stopBase.Err(), context.DeadlineExceeded) {
			stopBase = context.Background()
		}
		stopCtx, stopCancel := context.WithTimeout(stopBase, 5*time.Second)
		_ = s.stopRunLoop(stopCtx)
		stopCancel()
	}
	walRes, walOK, detached, errMsg := s.flushCheckpointAndDetach(ctx, false)
	s.lastDrainResult = hubDrainResult{
		OK: errMsg == "", Drained: true, TimedOut: timedOut, InFlight: inFlight,
		WALCheckpointed: walOK, WALBusy: walRes.Busy, WALFrames: walRes.Checkpointed,
		DisconnectedNodes: detached, Error: errMsg, DurationMS: time.Since(start).Milliseconds(),
	}
	s.drained = true
	log.Printf("hub drained: ok=%v timed_out=%v in_flight=%d wal=%v nodes=%d dur=%dms",
		s.lastDrainResult.OK, timedOut, inFlight, walOK, detached, s.lastDrainResult.DurationMS)
	return s.lastDrainResult
}

func (s *Server) finalizeShutdown() {
	if s == nil {
		return
	}
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	if s.shutdownDone {
		return
	}
	s.shutdownDone = true
	s.setDraining(true)
	_, _, _, _ = s.flushCheckpointAndDetach(context.Background(), true)
}

func (s *Server) nodeReady(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if master, d := s.identity(r); !master && d == nil {
		w.Header().Set("X-Collie-Auth", "required")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	if s.isDraining() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "ready": false, "draining": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ready": true, "draining": false})
}

func (s *Server) handleHubDrain(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.isOwnerInteraction(r) {
		writeOwnerInteractionRequired(w)
		return
	}
	var body struct {
		TimeoutMS int64 `json:"timeout_ms"`
		Exit      *bool `json:"exit"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid drain payload"})
			return
		}
	}
	timeout := defaultHubDrainTimeout
	if body.TimeoutMS > 0 {
		timeout = max(minHubDrainTimeout, min(time.Duration(body.TimeoutMS)*time.Millisecond, maxHubDrainTimeout))
	}
	drainCtx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	writeJSON(w, http.StatusOK, s.Drain(drainCtx))
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	if (body.Exit == nil || *body.Exit) && s.triggerExit != nil {
		go s.triggerExit()
	}
}
