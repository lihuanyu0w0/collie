package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------- state

type AgentView struct {
	PaneID         string        `json:"pane_id"`
	WorkspaceID    string        `json:"workspace_id"`
	WorkspaceLabel string        `json:"workspace_label"`
	Name           string        `json:"name"`
	Label          string        `json:"label,omitempty"`
	Kind           string        `json:"kind"`
	Status         string        `json:"status"`
	Seen           bool          `json:"seen,omitempty"`
	LastError      string        `json:"last_error,omitempty"`
	RetryCount     int           `json:"retry_count,omitempty"`
	Cwd            string        `json:"cwd"`
	Title          string        `json:"title"`
	Topic          string        `json:"topic,omitempty"`   // the session's own title
	Session        string        `json:"session,omitempty"` // id to resume it by
	IsAgent        bool          `json:"is_agent"`
	AskSilenced    bool          `json:"ask_silenced,omitempty"`
	BlockedKind    string        `json:"blocked_kind,omitempty"` // "" (human) | "router" | "quota"
	ErrorKind      string        `json:"error_kind,omitempty"`   // "" | "quota" | "rate_limit" | "overloaded" | "refusal" | "stream_cut"
	Machine        string        `json:"machine"`
	CreatedAt      *time.Time    `json:"created_at,omitempty"`
	Model          string        `json:"model,omitempty"`  // launch model ("" = agent default)
	Effort         string        `json:"effort,omitempty"` // launch thinking effort ("" = none/default)
	Run            *[2]string    `json:"run,omitempty"`    // model, effort Collie started it with
	Todo           *TodoProgress `json:"todo,omitempty"`   // latest structured todo progress while working
}

type PaneState struct {
	OK              bool        `json:"ok"`
	Error           string      `json:"error,omitempty"`
	Agents          []AgentView `json:"agents"`
	Shells          []AgentView `json:"shells"`
	Machines        []Machine   `json:"machines"`
	LastReadEntryID string      `json:"last_read_entry_id,omitempty"`
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Server) state(ctx context.Context) PaneState {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.stateFromSnapshot(ctx, s.fetchHerdrSnapshot(ctx))
}

func (s *Server) stateFromSnapshot(ctx context.Context, snap herdrSnapshot) PaneState {
	return s.stateFromSnapshotWithPrune(ctx, snap, true)
}

func (s *Server) stateFromSnapshotWithPrune(ctx context.Context, snap herdrSnapshot, prune bool) PaneState {
	now := time.Now()
	if s.sup != nil {
		now = s.sup.now()
	}
	return s.stateFromSnapshotWithWorkers(ctx, snap, prune, s.workerStateSnapshot(snap.workerLiveSnapshot(), now), now)
}

func (s *Server) stateFromSnapshotWithWorkers(ctx context.Context, snap herdrSnapshot, prune bool, workers workerStateSnap, pollNow time.Time) PaneState {
	machines := s.herdr.Machines()
	if snap.wsErr != nil {
		return PaneState{Error: snap.wsErr.Error(), Agents: []AgentView{}, Shells: []AgentView{}, Machines: machines, LastReadEntryID: workers.lastReadEntryID}
	}
	if snap.panesErr != nil {
		return PaneState{Error: snap.panesErr.Error(), Agents: []AgentView{}, Shells: []AgentView{}, Machines: machines, LastReadEntryID: workers.lastReadEntryID}
	}
	ws, panes, agents := snap.ws, snap.panes, snap.agents

	labels := map[string]string{}
	order := map[string]int{}
	for _, w := range ws {
		labels[w.ID] = w.Label
		order[w.ID] = w.Number
	}
	names := map[string]string{}
	for _, a := range agents {
		names[a.PaneID] = deref(a.Name)
	}

	st := PaneState{OK: true, Agents: []AgentView{}, Shells: []AgentView{}, Machines: machines, LastReadEntryID: workers.lastReadEntryID}
	paneMachines := map[string]bool{}
	for _, p := range panes {
		if _, mid := split(p.ID); mid != "" {
			paneMachines[mid] = true
		}
	}
	topics := map[string]map[string]paneSession{"": s.titlesFor("", ctx)}
	for _, m := range machines {
		if !m.Local && m.Online && paneMachines[m.ID] {
			topics[m.ID] = s.titlesFor(m.ID, ctx)
		}
	}
	seenDirty := false
	for _, p := range panes {
		cwd := deref(p.ForegroundCwd)
		if cwd == "" {
			cwd = deref(p.Cwd)
		}
		v := AgentView{
			PaneID: p.ID, WorkspaceID: p.WorkspaceID, WorkspaceLabel: labels[p.WorkspaceID],
			Kind: deref(p.Agent), Status: p.AgentStatus, Cwd: cwd, Title: deref(p.Title),
			Name: names[p.ID], IsAgent: p.Agent != nil,
		}
		wk, managed := workers.byPane[p.ID]
		if managed && wk.name == routerName {
			managed = false
		}
		if !v.IsAgent {
			if managed && wk.active && isWorkerAgentKind(wk.kind) {
				v.IsAgent, v.Kind = true, wk.kind
			} else if pk, pst, ok := s.knownLaunchedPane(p.ID, pollNow); ok {
				v.IsAgent = true
				v.Kind = pk
				v.Status = pst
			}
		}
		var local string
		local, v.Machine = split(p.ID)
		if v.IsAgent {
			ps := topics[v.Machine][local]
			v.Topic, v.Session = ps.Title, ps.Session
			if managed && wk.session != "" {
				v.Session = wk.session
			}
			if r, ok := s.herdr.Run(p.ID); ok && r != nil {
				cp := *r
				v.Run = &cp // started from here
			} else if ps.Run != nil {
				cp := *ps.Run
				v.Run = &cp // started by that machine's own node
			}
		}
		if managed {
			v.Name = wk.name
		}
		if v.Name == "" {
			v.Name = v.WorkspaceLabel
		}
		if v.IsAgent && managed && wk.hasRun {
			if v.Run == nil {
				run := wk.run
				v.Run = &run
			} else {
				v.Run[0] = firstNonEmpty(strings.TrimSpace(v.Run[0]), wk.run[0])
				v.Run[1] = firstNonEmpty(cleanEffortForView(v.Run[1]), wk.run[1])
			}
		}
		if v.Run != nil {
			v.Model = strings.TrimSpace(v.Run[0])
			v.Effort = cleanEffortForView(v.Run[1])
			v.Run[0], v.Run[1] = v.Model, v.Effort
		}
		if v.IsAgent && v.Name != routerName {
			if managed {
				v.Label = wk.label
			}
			created := wk.createdAt
			if !managed || created.IsZero() {
				created = s.agentCreatedAt(p.ID, pollNow)
			}
			if !created.IsZero() {
				t := created
				v.CreatedAt = &t
			}
		}
		if v.IsAgent {
			if managed {
				v.Status, v.AskSilenced = wk.status, wk.askSilenced
				v.BlockedKind, v.ErrorKind = wk.blockedKind, wk.errorKind
				v.LastError, v.RetryCount = wk.lastError, wk.retryCount
			} else {
				var dirty bool
				v.Status, dirty = s.seen.statusInMem(p.ID, v.Status)
				if dirty {
					seenDirty = true
				}
				if s.waiting(p.ID, v.Status) {
					v.Status = workerStatusWaiting
				}
			}
			var errCreated time.Time
			if v.CreatedAt != nil {
				errCreated = *v.CreatedAt
			}
			var errDirty bool
			v.Seen, errDirty = s.seen.observeErrorInMem(p.ID, v.Status, errCreated)
			if errDirty {
				seenDirty = true
			}
		}
		if v.IsAgent && v.Name != routerName && v.Status == "working" {
			v.Todo = topics[v.Machine][local].Todo
		}
		if v.IsAgent {
			st.Agents = append(st.Agents, v)
		} else {
			v.Status = "shell"
			st.Shells = append(st.Shells, v)
		}
	}
	if seenDirty {
		s.seen.schedulePersist()
	}
	less := func(list []AgentView) func(i, j int) bool {
		return func(i, j int) bool {
			if list[i].Machine != list[j].Machine {
				return list[i].Machine < list[j].Machine
			}
			if order[list[i].WorkspaceID] != order[list[j].WorkspaceID] {
				return order[list[i].WorkspaceID] < order[list[j].WorkspaceID]
			}
			return list[i].PaneID < list[j].PaneID
		}
	}
	if prune {
		alive := map[string]bool{}
		for _, p := range panes { // shells too: an agent may not show as one yet
			alive[p.ID] = true
		}
		online := map[string]bool{"": s.herdr.MachineHerdrOK("")}
		for _, m := range machines {
			if m.Local {
				online[m.ID] = s.herdr.MachineHerdrOK("")
			} else {
				online[m.ID] = m.Online && s.herdr.MachineHerdrOK(m.ID)
			}
		}
		listed := func(m string) bool { return online[m] }
		s.herdr.pruneRuns(alive, listed)
		s.pruneFirstSeen(alive, listed)
	}
	agentLess := less(st.Agents)
	sort.SliceStable(st.Agents, func(i, j int) bool {
		ti, tj := st.Agents[i].CreatedAt, st.Agents[j].CreatedAt
		switch {
		case ti != nil && tj != nil && !ti.Equal(*tj):
			return ti.After(*tj)
		case (ti != nil) != (tj != nil):
			return ti != nil
		}
		return agentLess(i, j)
	})
	sort.SliceStable(st.Shells, less(st.Shells))
	return st
}

func (s *Server) getState(w http.ResponseWriter, r *http.Request) {
	if snap, ok := s.freshBroadcasterState(); ok {
		writePrecheckedJSONETag(w, r, snap.stateJSON, snap.stateETag)
		return
	}
	writeJSONETag(w, r, s.state(r.Context()))
}

// streamState pushes the herdr session state and the super-agent view over one
// SSE connection using a shared snapshot broadcaster so N open tabs share a
// single periodic fan-out and JSON marshal cycle.
func (s *Server) streamState(w http.ResponseWriter, r *http.Request) {
	sse, ok := newSSE(w)
	if !ok {
		return
	}
	// Reconnect quickly across Hub self-exec, including once the listener
	// has reopened after a refused connection.
	if _, err := fmt.Fprint(sse.w, "retry: 500\n\n"); err != nil {
		return
	}
	sse.f.Flush()
	bc := s.broadcaster()
	ch, unsub := bc.subscribe(s)
	defer unsub()

	skipSuperETag := strings.TrimSpace(r.URL.Query().Get("super_etag"))
	skipStateETag := strings.TrimSpace(r.URL.Query().Get("state_etag"))
	var lastSuperETag, lastStateETag, lastQuota string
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
						// Reset delta baseline so a subsequent smaller update cannot
						// emit an unbased *_unchanged delta before the client fetches
						// the full REST snapshot.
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
			if snap.hasQuota && string(snap.quotaJSON) != lastQuota {
				lastQuota = string(snap.quotaJSON)
				evName, evData, downgraded := selectSSEFrameOrResync("quota", "", snap.quotaJSON, bc.effectiveMaxFrameBytes())
				if downgraded {
					bc.sseResyncs.Add(1)
				}
				if sse.send(evName, evData) != nil {
					return
				}
			}
			if snap.hasState && snap.stateETag != lastStateETag {
				if skipStateETag != "" && matchesIfNoneMatch(skipStateETag, snap.stateETag) {
					lastStateETag = snap.stateETag
					skipStateETag = ""
				} else {
					skipStateETag = ""
					lastStateETag = snap.stateETag
					evName, evData, downgraded := selectSSEFrameOrResync("state", snap.stateETag, snap.stateJSON, bc.effectiveMaxFrameBytes())
					if downgraded {
						bc.sseResyncs.Add(1)
					}
					if sse.sendWithID(snap.stateETag, evName, evData) != nil {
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

// streamPane mirrors one pane over SSE.
//
//	mode=screen: recent output with ANSI styling, for a scrollable terminal render.
//	mode=log:    recent output with soft wraps joined, for reading on narrow screens.
const screenLines = 500

func (s *Server) streamPane(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	mode := r.URL.Query().Get("mode")
	sse, ok := newSSE(w)
	if !ok {
		return
	}
	interval := 200 * time.Millisecond
	if mode == "log" {
		interval = 700 * time.Millisecond
	}
	var lastText string
	var lastWraps []int
	var lastRev uint64
	var wrapsKnown bool
	var lastSize Rect
	var sentSize Rect
	var sizeAt time.Time
	beat := time.Now()
	for {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		var (
			res   ReadResult
			wraps []int
			err   error
		)
		nextWrapsKnown := wrapsKnown
		if mode == "log" {
			res, err = s.herdr.Read(ctx, id, "recent_unwrapped", "text", 600)
		} else {
			if time.Since(sizeAt) > 2*time.Second {
				if sz, e := s.herdr.PaneSize(ctx, id); e == nil {
					lastSize = sz
				}
				sizeAt = time.Now()
			}
			res, err = s.herdr.Read(ctx, id, "recent", "ansi", screenLines)
			if err == nil {
				res.Text = trimScreenBlankTail(res.Text)
				textChanged := res.Text != lastText
				revChanged := lastText != "" && res.Revision != lastRev
				sizeChanged := lastText != "" && lastSize != sentSize
				if textChanged {
					wraps = nil
					nextWrapsKnown = false
				} else {
					wraps = lastWraps
				}
				if res.Text == "" || !strings.Contains(res.Text, "\n") {
					wraps = nil
					nextWrapsKnown = true
				} else if textChanged || revChanged || sizeChanged || !wrapsKnown {
					logical, e := s.herdr.Read(ctx, id, "recent_unwrapped", "ansi", screenLines)
					if e == nil && logical.Revision == res.Revision {
						wraps = screenSoftWraps(res.Text, trimScreenBlankTail(logical.Text))
						nextWrapsKnown = true
					} else {
						nextWrapsKnown = false
					}
				}
			}
		}
		cancel()
		if err != nil {
			var he *HerdrError
			if errors.As(err, &he) && strings.Contains(he.Code, "not_found") {
				b, _ := json.Marshal(map[string]any{"error": he.Message})
				sse.send("gone", b)
				return
			}
		} else {
			if mode != "log" {
				wrapsKnown = nextWrapsKnown
				if wrapsKnown {
					lastRev = res.Revision
				}
			}
			if res.Text != lastText || !slices.Equal(wraps, lastWraps) || (lastText != "" && lastSize != sentSize) {
				lastText, lastWraps, sentSize = res.Text, wraps, lastSize
				if mode != "log" {
					lastRev = res.Revision
				}
				frame := map[string]any{
					"text": res.Text, "revision": res.Revision, "truncated": res.Truncated,
					"cols": lastSize.Width, "rows": lastSize.Height,
				}
				if len(wraps) > 0 {
					frame["soft_wraps"] = wraps
				}
				b, _ := json.Marshal(frame)
				if sse.send("frame", b) != nil {
					return
				}
				beat = time.Now()
			}
		}
		if time.Since(beat) > 15*time.Second {
			sse.comment()
			beat = time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(interval):
		}
	}
}

// screenSoftWraps returns the zero-based rows that continue a logical line.
// Compare visible characters from the bottom up because Herdr can emit
// different SGR runs around a wrap and truncated >screenLines snapshots can
// drop leading logical lines or the start of row 0. Keep the physical frame
// for rendering; if snapshots cannot be aligned, keep their row breaks intact.
func screenSoftWraps(physical, logical string) []int {
	physical = strings.ReplaceAll(stripANSI(physical), "\r\n", "\n")
	logical = strings.ReplaceAll(stripANSI(logical), "\r\n", "\n")
	if physical == logical {
		return nil
	}
	rows := strings.Split(physical, "\n")
	lines := strings.Split(logical, "\n")
	j := len(lines) - 1
	rem := lines[j]
	inWrap := false
	var wraps []int
	for i := len(rows) - 1; i >= 0; i-- {
		if j < 0 {
			return nil
		}
		row := rows[i]
		if row == "" {
			if inWrap || rem != "" {
				return nil
			}
			j--
			if j >= 0 {
				rem = lines[j]
			}
			continue
		}
		var ok bool
		rem, ok = strings.CutSuffix(rem, row)
		if !ok {
			return nil
		}
		if rem != "" {
			if i > 0 {
				wraps = append(wraps, i)
				inWrap = true
			}
		} else {
			inWrap = false
			j--
			if j >= 0 {
				rem = lines[j]
			}
		}
	}
	slices.Reverse(wraps)
	return wraps
}

// trimScreenBlankTail drops unpainted blank rows at the bottom of an ANSI
// snapshot while keeping internal blank rows and background-styled bars.
func trimScreenBlankTail(s string) string {
	for len(s) > 0 {
		i := strings.LastIndexByte(s, '\n')
		line := s[i+1:]
		if !isUnpaintedBlankRow(line) {
			break
		}
		if i < 0 {
			return ""
		}
		if i > 0 && s[i-1] == '\r' {
			i--
		}
		s = s[:i]
	}
	return s
}

func isUnpaintedBlankRow(line string) bool {
	rest := strings.ReplaceAll(line, "\x1b[0m", "")
	rest = strings.ReplaceAll(rest, "\x1b[m", "")
	for i := 0; i < len(rest); i++ {
		if rest[i] != ' ' && rest[i] != '\r' {
			return false
		}
	}
	return true
}
