package collie

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type haRole string

const (
	haRoleOff      haRole = "off"      // default standalone hub
	haRoleActive   haRole = "active"   // writable active hub
	haRoleStandby  haRole = "standby"  // read-only / fenced standby
	haRoleDraining haRole = "draining" // planned switchover drain
)

var (
	errHANotActive = errors.New("hub is not in active writable HA state")
	errHALeaseLost = errors.New("hub lost HA lease")
)

type nodeReadyResponse struct {
	OK             bool   `json:"ok"`
	Ready          bool   `json:"ready"`           // true iff accepts node tunnel
	Writable       bool   `json:"writable"`        // true iff DB/channels writable
	Role           string `json:"role"`            // "standalone" | "active" | "standby" | "draining"
	HAMode         string `json:"ha_mode"`         // "off" | "witness" | "pragmatic"
	HAGroup        string `json:"ha_group,omitempty"`
	HubID          string `json:"hub_id,omitempty"`
	HubName        string `json:"hub_name,omitempty"`
	DeviceID       string `json:"device_id,omitempty"`
	Epoch          uint64 `json:"epoch"`
	LeaseUntil     string `json:"lease_until,omitempty"` // RFC3339
	LastFlushAt    string `json:"last_flush_at,omitempty"`
	EntrySeq       int64  `json:"entry_seq"`
	SuperLoopAlive bool   `json:"super_loop_alive"`
	Version        string `json:"version"`
}

type haStatusResponse struct {
	nodeReadyResponse
	InstanceID     string   `json:"instance_id,omitempty"`
	LeaseHolder    string   `json:"lease_holder,omitempty"`
	LeaseHolderURL string   `json:"lease_holder_url,omitempty"`
	ConnectedNodes []string `json:"connected_nodes,omitempty"`
	ActiveWorkers  int      `json:"active_workers"`
	DrainReason    string   `json:"drain_reason,omitempty"`
	FencedReason   string   `json:"fenced_reason,omitempty"`
}

type haDrainRequest struct {
	Reason          string `json:"reason"`
	DisconnectNodes bool   `json:"disconnect_nodes"`
	ReleaseLease    bool   `json:"release_lease"`
}

func haRoleToAPIString(r haRole) string {
	switch r {
	case haRoleActive:
		return "active"
	case haRoleStandby:
		return "standby"
	case haRoleDraining:
		return "draining"
	default:
		return "standalone"
	}
}

// haController tracks a Hub's HA readiness, writability, drain state, and
// (when lease fencing is enabled) lease epoch and fencing state.
// A nil *haController represents the default standalone Hub with zero overhead.
type haController struct {
	ready    atomic.Bool
	writable atomic.Bool
	fenced   atomic.Bool
	epoch    atomic.Uint64

	mu              sync.RWMutex
	role            haRole
	preDrainRole    haRole
	mode            string // "off" | "witness" | "pragmatic"
	group           string
	instanceID      string
	leaseUntil      time.Time
	leaseHolder     string
	leaseHolderURL  string
	drainReason     string
	fencedReason    string
	standbyHubID    string
	standbyHubName  string
	standbyEntrySeq int64

	// Optional hooks supplied by the lease fencing controller to verify live
	// lease validity during drain/resume and voluntarily release the lease.
	leaseValidFn   func() bool
	releaseLeaseFn func(context.Context) error
}

func (c *haController) setStandbySnapshot(snap standbyDBSnapshot) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.standbyHubID = snap.HubID
	c.standbyHubName = snap.HubName
	c.standbyEntrySeq = snap.EntrySeq
	c.mu.Unlock()
}

func newStandaloneHAController() *haController {
	c := &haController{
		role:         haRoleOff,
		preDrainRole: haRoleOff,
		mode:         "off",
	}
	c.ready.Store(true)
	c.writable.Store(true)
	return c
}

func (c *haController) Ready() bool {
	if c == nil {
		return true
	}
	return c.ready.Load()
}

func (c *haController) Writable() bool {
	if c == nil {
		return true
	}
	return c.writable.Load()
}

func (c *haController) AssertWritable() error {
	if c == nil {
		return nil
	}
	if c.fenced.Load() {
		return errHALeaseLost
	}
	if !c.writable.Load() {
		return errHANotActive
	}
	return nil
}

// AssertFlushWritable allows either normal active writes or the single final
// state flush executed inside POST /api/ha/drain while the lease is still valid.
func (c *haController) AssertFlushWritable(forDrain bool) error {
	if c == nil {
		return nil
	}
	if c.fenced.Load() {
		return errHALeaseLost
	}
	if c.writable.Load() {
		return nil
	}
	if forDrain {
		c.mu.RLock()
		isDraining := c.role == haRoleDraining
		fn := c.leaseValidFn
		c.mu.RUnlock()
		if isDraining && (fn == nil || fn()) {
			return nil
		}
	}
	return errHANotActive
}

func (c *haController) Role() haRole {
	if c == nil {
		return haRoleOff
	}
	c.mu.RLock()
	r := c.role
	c.mu.RUnlock()
	if r == "" {
		return haRoleOff
	}
	return r
}

func (c *haController) RoleString() string {
	return haRoleToAPIString(c.Role())
}

func (c *haController) Mode() string {
	if c == nil {
		return "off"
	}
	c.mu.RLock()
	m := c.mode
	c.mu.RUnlock()
	if m == "" {
		return "off"
	}
	return m
}

func (c *haController) Group() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	g := c.group
	c.mu.RUnlock()
	return g
}

func (c *haController) Epoch() uint64 {
	if c == nil {
		return 0
	}
	return c.epoch.Load()
}

func (c *haController) Drain(reason string) (uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fenced.Load() || c.role == haRoleStandby {
		return c.epoch.Load(), errHANotActive
	}
	if c.leaseValidFn != nil && !c.leaseValidFn() {
		return c.epoch.Load(), errHALeaseLost
	}
	if c.role != haRoleDraining {
		c.preDrainRole = c.role
		c.role = haRoleDraining
	}
	if strings.TrimSpace(reason) != "" {
		c.drainReason = strings.TrimSpace(reason)
	}
	c.ready.Store(false)
	c.writable.Store(false)
	return c.epoch.Load(), nil
}

func (c *haController) Resume() (string, uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fenced.Load() || c.role == haRoleStandby {
		return haRoleToAPIString(c.role), c.epoch.Load(), errHALeaseLost
	}
	if c.leaseValidFn != nil && !c.leaseValidFn() {
		return haRoleToAPIString(c.role), c.epoch.Load(), errHALeaseLost
	}
	if c.role == haRoleDraining {
		restore := c.preDrainRole
		if restore == "" {
			restore = haRoleOff
		}
		c.role = restore
		c.drainReason = ""
		c.ready.Store(true)
		c.writable.Store(true)
	}
	return haRoleToAPIString(c.role), c.epoch.Load(), nil
}

func (c *haController) snapshotMeta() (role haRole, mode, group, instanceID, leaseUntil, holder, holderURL, drainReason, fencedReason string, epoch uint64, ready, writable bool) {
	if c == nil {
		return haRoleOff, "off", "", "", "", "", "", "", "", 0, true, true
	}
	c.mu.RLock()
	role = c.role
	if role == "" {
		role = haRoleOff
	}
	mode = c.mode
	if mode == "" {
		mode = "off"
	}
	group = c.group
	instanceID = c.instanceID
	if !c.leaseUntil.IsZero() {
		leaseUntil = c.leaseUntil.UTC().Format(time.RFC3339)
	}
	holder = c.leaseHolder
	holderURL = c.leaseHolderURL
	drainReason = c.drainReason
	fencedReason = c.fencedReason
	c.mu.RUnlock()
	epoch = c.epoch.Load()
	ready = c.ready.Load()
	writable = c.writable.Load()
	if role != haRoleOff && role != haRoleActive {
		ready = false
		writable = false
	}
	return
}

// ---------------------------------------------------------------- Server HA helpers & handlers

func (s *Server) getHAController() *haController {
	if s == nil {
		return nil
	}
	s.haMu.RLock()
	c := s.ha
	s.haMu.RUnlock()
	return c
}

func (s *Server) ensureHAController() *haController {
	if s == nil {
		return nil
	}
	s.haMu.Lock()
	defer s.haMu.Unlock()
	if s.ha == nil {
		s.ha = newStandaloneHAController()
	}
	return s.ha
}

func (s *Server) setHAController(c *haController) {
	if s == nil {
		return
	}
	s.haMu.Lock()
	s.ha = c
	s.haMu.Unlock()
}

func (s *Server) haReady() bool {
	return s.getHAController().Ready()
}

func (s *Server) haWritable() bool {
	return s.getHAController().Writable()
}

func (s *Server) haRoleString() string {
	return s.getHAController().RoleString()
}

func (s *Server) haEpoch() uint64 {
	return s.getHAController().Epoch()
}

func (s *Server) haGroup() string {
	return s.getHAController().Group()
}

func (s *Server) hubIdentitySummary() (hubID, hubName string) {
	if s == nil {
		return "", ""
	}
	if s.sup != nil {
		if pm := s.sup.peerManager(); pm != nil {
			hubID, hubName, _ = pm.Identity()
		}
	}
	if c := s.getHAController(); c != nil {
		c.mu.RLock()
		if hubID == "" {
			hubID = c.standbyHubID
		}
		if hubName == "" {
			hubName = c.standbyHubName
		}
		c.mu.RUnlock()
	}
	if hubName == "" && s.herdr != nil {
		if ms := s.herdr.Machines(); len(ms) > 0 {
			hubName = ms[0].Name
		}
	}
	return hubID, hubName
}

func (s *Server) buildNodeReadyResponse(deviceID string) nodeReadyResponse {
	c := s.getHAController()
	role, mode, group, _, leaseUntil, _, _, _, _, epoch, ready, writable := c.snapshotMeta()
	hubID, hubName := s.hubIdentitySummary()
	var (
		lastFlushAt    string
		entrySeq       int64
		superLoopAlive bool
	)
	if s.sup != nil {
		if t := s.sup.lastFlushTime(); !t.IsZero() {
			lastFlushAt = t.UTC().Format(time.RFC3339)
		}
		entrySeq = s.sup.entrySeq()
		superLoopAlive = s.sup.liveLoopRunning.Load()
	} else if c != nil {
		c.mu.RLock()
		entrySeq = c.standbyEntrySeq
		c.mu.RUnlock()
	}
	return nodeReadyResponse{
		OK:             true,
		Ready:          ready,
		Writable:       writable,
		Role:           haRoleToAPIString(role),
		HAMode:         mode,
		HAGroup:        group,
		HubID:          hubID,
		HubName:        hubName,
		DeviceID:       deviceID,
		Epoch:          epoch,
		LeaseUntil:     leaseUntil,
		LastFlushAt:    lastFlushAt,
		EntrySeq:       entrySeq,
		SuperLoopAlive: superLoopAlive,
		Version:        version,
	}
}

func (s *Server) buildHAStatusResponse() haStatusResponse {
	c := s.getHAController()
	_, _, _, instanceID, _, holder, holderURL, drainReason, fencedReason, _, _, _ := c.snapshotMeta()
	resp := haStatusResponse{
		nodeReadyResponse: s.buildNodeReadyResponse(""),
		InstanceID:        instanceID,
		LeaseHolder:       holder,
		LeaseHolderURL:    holderURL,
		DrainReason:       drainReason,
		FencedReason:      fencedReason,
	}
	if s.herdr != nil {
		nodes := s.herdr.ConnectedRemoteIDs()
		sort.Strings(nodes)
		resp.ConnectedNodes = nodes
	}
	if s.sup != nil {
		for _, cnt := range s.sup.snapshotActiveWorkersByMachine() {
			resp.ActiveWorkers += cnt
		}
	}
	return resp
}

// haWriteGate rejects mutating HTTP methods while the Hub is not writable
// (standby, fenced, or draining), except for /api/ha/* management endpoints.
func (s *Server) haWriteGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.haWritable() {
			next.ServeHTTP(w, r)
			return
		}
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if !strings.HasPrefix(r.URL.Path, "/api/ha/") {
				w.Header().Set("Cache-Control", "no-store")
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{
					"code":  "ha_not_active",
					"error": "hub is not active",
					"role":  s.haRoleString(),
					"epoch": s.haEpoch(),
				})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireHAOwner(w http.ResponseWriter, r *http.Request) bool {
	master, d := s.identity(r)
	if !master && d == nil {
		w.Header().Set("X-Collie-Auth", "required")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return false
	}
	if !isOwnerIdentity(master, d) {
		writeOwnerInteractionRequired(w)
		return false
	}
	return true
}

// GET /api/node/ready — Contract A (self-authenticating for Owner, Browser, or Machine).
func (s *Server) nodeReady(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	master, d := s.identity(r)
	if !master && d == nil {
		w.Header().Set("X-Collie-Auth", "required")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	devID := ""
	if d != nil {
		devID = d.ID
	}
	writeJSON(w, http.StatusOK, s.buildNodeReadyResponse(devID))
}

// GET /api/ha/status — Contract B (Owner only).
func (s *Server) haStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireHAOwner(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, s.buildHAStatusResponse())
}

// POST /api/ha/drain — Contract B (Owner only).
func (s *Server) haDrain(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireHAOwner(w, r) {
		return
	}
	var body haDrainRequest
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	}
	c := s.ensureHAController()
	epoch, err := c.Drain(body.Reason)
	if err != nil {
		code := http.StatusConflict
		errKey := "hub_not_active"
		if errors.Is(err, errHALeaseLost) {
			errKey = "lease_lost"
		}
		writeJSON(w, code, map[string]any{
			"ok":    false,
			"error": errKey,
			"role":  c.RoleString(),
			"epoch": epoch,
		})
		return
	}
	if s.sup != nil {
		if s.sup.integrations != nil {
			s.sup.integrations.PauseAdapters(3 * time.Second)
		}
		if err := s.sup.flushForDrainErr(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":    false,
				"error": err.Error(),
				"role":  c.RoleString(),
				"epoch": epoch,
			})
			return
		}
	}
	if body.DisconnectNodes && s.herdr != nil {
		s.herdr.DetachAllRemote()
	}
	leaseReleased := false
	if body.ReleaseLease {
		c.mu.RLock()
		relFn := c.releaseLeaseFn
		c.mu.RUnlock()
		if relFn != nil {
			if err := relFn(r.Context()); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{
					"ok":    false,
					"error": "release_lease_failed: " + err.Error(),
					"role":  c.RoleString(),
					"epoch": epoch,
				})
				return
			}
			leaseReleased = true
		}
	}
	var (
		entrySeq    int64
		lastFlushAt string
	)
	if s.sup != nil {
		entrySeq = s.sup.entrySeq()
		if t := s.sup.lastFlushTime(); !t.IsZero() {
			lastFlushAt = t.UTC().Format(time.RFC3339)
		}
	}
	resp := map[string]any{
		"ok":            true,
		"role":          c.RoleString(),
		"epoch":         epoch,
		"entry_seq":     entrySeq,
		"last_flush_at": lastFlushAt,
	}
	if leaseReleased {
		resp["lease_released"] = true
	}
	writeJSON(w, http.StatusOK, resp)
}

// POST /api/ha/resume — Contract B (Owner only).
func (s *Server) haResume(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireHAOwner(w, r) {
		return
	}
	c := s.ensureHAController()
	role, epoch, err := c.Resume()
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{
			"ok":    false,
			"error": "lease_lost",
			"role":  role,
			"epoch": epoch,
		})
		return
	}
	if s.sup != nil && s.sup.integrations != nil {
		s.sup.integrations.ResumeAdapters()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"role":  role,
		"epoch": epoch,
	})
}
