package collie

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/hashicorp/yamux"
)

// A node joins this computer to a Collie hub. It dials out to the hub (so
// laptops behind NAT work, and no port is opened here), keeps one multiplexed
// connection, and serves two kinds of streams the hub opens on it:
//
//	"herdr" — piped straight to this computer's herdr socket
//	"http"  — this computer's own pane API: chat transcripts, screens,
//	          directories, launching agents

// nodeHubCandidate represents one ordered Hub endpoint a node may connect to.
type nodeHubCandidate struct {
	URL      string `json:"url"`
	ID       string `json:"id,omitempty"`       // device ID on this hub; empty inherits nodeConfig.ID
	Token    string `json:"token,omitempty"`    // machine token; empty inherits nodeConfig.Token (same-group DB restore)
	UIToken  string `json:"ui_token,omitempty"` // per-hub isolated local UI browser token
	HAGroup  string `json:"ha_group,omitempty"` // logical HA group identifier
	Priority int    `json:"priority,omitempty"` // lower = preferred on failback (0 = primary)
	AddedAt  string `json:"added_at,omitempty"` // RFC3339
}

type nodeConfig struct {
	Hub            string             `json:"hub"`
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	Token          string             `json:"token"`
	UIToken        string             `json:"ui_token,omitempty"` // browser session token for the loopback local UI SSO
	HAGroup        string             `json:"ha_group,omitempty"`
	Candidates     []nodeHubCandidate `json:"candidates,omitempty"`
	ActiveHub      string             `json:"active_hub,omitempty"`
	LastKnownEpoch uint64             `json:"last_known_epoch,omitempty"`
	FailoverPolicy string             `json:"failover_policy,omitempty"` // "" | "auto" | "manual"
}

// nodeActiveState is atomically written to ${COLLIE_DIR}/node-active.json (mode 0600)
// whenever collie node connects to or switches active Hub, so `cliTarget()` (including
// in-flight worker `collie report --done`) routes to the active Hub immediately.
type nodeActiveState struct {
	Hub       string `json:"hub"`
	ID        string `json:"id"`
	Token     string `json:"token"`
	HubID     string `json:"hub_id,omitempty"`
	HAGroup   string `json:"ha_group,omitempty"`
	Epoch     uint64 `json:"epoch,omitempty"`
	Switching bool   `json:"switching,omitempty"`
	UpdatedAt string `json:"updated_at"` // RFC3339Nano
}

func nodeConfigPath() string      { return filepath.Join(collieDir(), "node.json") }
func nodeActiveStatePath() string { return filepath.Join(collieDir(), "node-active.json") }

const nodeLockFilename = "node.lock"

var errNodeDirLocked = errors.New("node directory locked")

// nodeDirLock holds an exclusive non-blocking process lock on <dataDir>/node.lock
// so two `collie node` processes never share the same data directory and fight
// over the same hub connection. Reuses hub_lock_*.go platform primitives
// (FD_CLOEXEC on Unix, offset lock on Windows, never unlinked on Close).
type nodeDirLock struct {
	mu      sync.Mutex
	path    string
	file    *os.File
	started time.Time
}

func acquireNodeDirLock(dir, name string) (*nodeDirLock, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("node data directory is empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create node dir %s: %w", dir, err)
	}
	lockPath := filepath.Join(dir, nodeLockFilename)
	// Never pass O_TRUNC here: a contending process must not truncate the active
	// holder's PID metadata before acquiring the lock.
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open node lock %s: %w", lockPath, err)
	}
	acquired, err := tryLockHubFile(f)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock node dir %s: %w", dir, err)
	}
	if !acquired {
		_ = f.Close()
		if holder := readHubLockHolder(lockPath); holder != "" {
			return nil, fmt.Errorf("%w: another collie node is already running for %s (%s)", errNodeDirLocked, dir, holder)
		}
		return nil, fmt.Errorf("%w: another collie node is already running for %s (lock file %s)", errNodeDirLocked, dir, lockPath)
	}
	l := &nodeDirLock{
		path:    lockPath,
		file:    f,
		started: time.Now().UTC(),
	}
	l.writeMetaLocked(name)
	return l, nil
}

func (l *nodeDirLock) writeMetaLocked(name string) {
	if l.file == nil {
		return
	}
	meta := formatNodeLockMeta(os.Getpid(), name, l.started)
	_, _ = l.file.Seek(0, io.SeekStart)
	_, _ = l.file.WriteString(meta)
	_ = l.file.Truncate(int64(len(meta)))
	_ = l.file.Sync()
}

// Close releases the process lock and closes the descriptor without deleting
// node.lock so concurrent contenders never lock different inodes.
func (l *nodeDirLock) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	_ = unlockHubFile(f)
	return f.Close()
}

func formatNodeLockMeta(pid int, name string, started time.Time) string {
	ts := started.UTC().Format(time.RFC3339)
	if name = strings.TrimSpace(name); name != "" {
		return fmt.Sprintf("pid=%d name=%s started=%s\n", pid, name, ts)
	}
	return fmt.Sprintf("pid=%d started=%s\n", pid, ts)
}

func loadNodeConfig() (nodeConfig, bool) {
	var c nodeConfig
	b, err := os.ReadFile(nodeConfigPath())
	if err != nil || json.Unmarshal(b, &c) != nil || c.Hub == "" || c.Token == "" {
		return c, false
	}
	return c, true
}

func saveNodeConfig(cfg nodeConfig) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(nodeConfigPath(), b, 0o600)
}

func loadNodeActiveState() (nodeActiveState, bool) {
	var st nodeActiveState
	b, err := os.ReadFile(nodeActiveStatePath())
	if err != nil || json.Unmarshal(b, &st) != nil || strings.TrimSpace(st.Hub) == "" {
		return st, false
	}
	return st, true
}

func saveNodeActiveState(st nodeActiveState) error {
	st.Hub = normalizeBaseURL(st.Hub)
	if st.UpdatedAt == "" {
		st.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(nodeActiveStatePath(), b, 0o600)
}

// effectiveCandidates returns the ordered Hub candidate list for cfg.
// Single-hub configs without explicit Candidates synthesize a single-element
// list so standalone behavior is 100% unchanged.
func effectiveCandidates(cfg nodeConfig) []nodeHubCandidate {
	if len(cfg.Candidates) == 0 {
		hub := normalizeBaseURL(cfg.Hub)
		if hub == "" {
			return nil
		}
		return []nodeHubCandidate{{
			URL:      hub,
			ID:       cfg.ID,
			Token:    cfg.Token,
			UIToken:  cfg.UIToken,
			HAGroup:  cfg.HAGroup,
			Priority: 0,
		}}
	}
	out := make([]nodeHubCandidate, 0, len(cfg.Candidates))
	seen := make(map[string]bool, len(cfg.Candidates))
	for _, c := range cfg.Candidates {
		u := normalizeBaseURL(c.URL)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		c.URL = u
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Priority < out[j].Priority
	})
	return out
}

func resolveCandidateCreds(cfg nodeConfig, c nodeHubCandidate) (hubURL, devID, tok, uiTok, haGroup string) {
	hubURL = normalizeBaseURL(c.URL)
	devID = orStr(strings.TrimSpace(c.ID), cfg.ID)
	tok = orStr(strings.TrimSpace(c.Token), cfg.Token)
	uiTok = strings.TrimSpace(c.UIToken)
	if uiTok == "" && hubURL == normalizeBaseURL(cfg.Hub) {
		uiTok = strings.TrimSpace(cfg.UIToken)
	}
	haGroup = orStr(strings.TrimSpace(c.HAGroup), cfg.HAGroup)
	return
}

func isConfiguredNodeHub(cfg nodeConfig, rawURL string) bool {
	target := normalizeBaseURL(rawURL)
	if target == "" {
		return false
	}
	if normalizeBaseURL(cfg.Hub) == target {
		return true
	}
	for _, c := range cfg.Candidates {
		if normalizeBaseURL(c.URL) == target {
			return true
		}
	}
	return false
}

func nodeAutoFailoverEnabled(cfg nodeConfig) bool {
	cands := effectiveCandidates(cfg)
	if len(cands) < 2 {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(cfg.FailoverPolicy), "manual")
}

// ---------------------------------------------------------------- CLI Hub candidate management

type nodeAddHubOptions struct {
	URL         string
	Code        string
	SameGroup   bool
	HAGroup     string
	Priority    int
	HasPriority bool
	Name        string
	Client      *http.Client
}

func nodeAddHub(opts nodeAddHubOptions) (nodeConfig, string, error) {
	cfg, ok := loadNodeConfig()
	if !ok {
		return nodeConfig{}, "", errors.New("this computer has not joined a primary hub yet (run `collie node --hub <url> --code <c>` first)")
	}
	hubURL := normalizeBaseURL(opts.URL)
	if _, _, err := hubDialAddr(hubURL); err != nil {
		return nodeConfig{}, "", err
	}
	if strings.TrimSpace(opts.Code) == "" && !opts.SameGroup {
		return nodeConfig{}, "", errors.New("pass either --code <pairing code> or --same-group with --add-hub")
	}
	if len(cfg.Candidates) == 0 {
		cfg.Candidates = []nodeHubCandidate{{
			URL:      normalizeBaseURL(cfg.Hub),
			ID:       cfg.ID,
			Token:    cfg.Token,
			UIToken:  cfg.UIToken,
			HAGroup:  cfg.HAGroup,
			Priority: 0,
			AddedAt:  time.Now().UTC().Format(time.RFC3339),
		}}
	}
	priority := len(cfg.Candidates)
	if opts.HasPriority {
		priority = opts.Priority
	}
	cand := nodeHubCandidate{
		URL:      hubURL,
		HAGroup:  strings.TrimSpace(opts.HAGroup),
		Priority: priority,
		AddedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	var notice string
	if strings.TrimSpace(opts.Code) != "" {
		name := strings.TrimSpace(opts.Name)
		if name == "" {
			name = cfg.Name
		}
		id, tok, err := pairHubEndpoint(hubURL, strings.TrimSpace(opts.Code), name, opts.Client)
		if err != nil {
			return nodeConfig{}, "", err
		}
		cand.ID = id
		cand.Token = tok
	} else {
		// --same-group: leave ID/Token empty to inherit primary cfg.ID/cfg.Token
		// because standby Hub inherits kv["devices"] via backup/restore.
		client := opts.Client
		if client == nil {
			client = newHubHTTPClient(3 * time.Second)
		}
		pctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		pr := probeCandidateReady(pctx, client, cfg, cand)
		cancel()
		if pr.Err == nil && pr.StatusCode == http.StatusOK && pr.Ready.OK {
			wantGroup := orStr(cand.HAGroup, cfg.HAGroup)
			if wantGroup != "" && pr.Ready.HAGroup != "" && pr.Ready.HAGroup != wantGroup {
				return nodeConfig{}, "", fmt.Errorf("ha_group mismatch: hub %s reported %q, expected %q", hubURL, pr.Ready.HAGroup, wantGroup)
			}
			if pr.Ready.HAGroup != "" {
				if cand.HAGroup == "" {
					cand.HAGroup = pr.Ready.HAGroup
				}
				if cfg.HAGroup == "" {
					cfg.HAGroup = pr.Ready.HAGroup
				}
			}
		} else {
			notice = fmt.Sprintf("note: %s is currently unreachable or standby; saved as same-group candidate (will inherit primary credentials after restore)", hubURL)
		}
	}
	if cand.HAGroup != "" && cfg.HAGroup == "" {
		cfg.HAGroup = cand.HAGroup
	}
	replaced := false
	for i := range cfg.Candidates {
		if normalizeBaseURL(cfg.Candidates[i].URL) == hubURL {
			if !opts.HasPriority {
				cand.Priority = cfg.Candidates[i].Priority
			}
			if cand.UIToken == "" {
				cand.UIToken = cfg.Candidates[i].UIToken
			}
			cfg.Candidates[i] = cand
			replaced = true
			break
		}
	}
	if !replaced {
		cfg.Candidates = append(cfg.Candidates, cand)
	}
	if err := saveNodeConfig(cfg); err != nil {
		return nodeConfig{}, "", err
	}
	return cfg, notice, nil
}

func nodeRemoveHub(rawURL string) (nodeConfig, error) {
	cfg, ok := loadNodeConfig()
	if !ok {
		return nodeConfig{}, errors.New("this computer has not joined a hub yet")
	}
	target := normalizeBaseURL(rawURL)
	if target == "" {
		return nodeConfig{}, errors.New("hub URL is required")
	}
	cands := effectiveCandidates(cfg)
	if len(cands) <= 1 {
		return nodeConfig{}, errors.New("cannot remove the last remaining hub candidate")
	}
	kept := make([]nodeHubCandidate, 0, len(cands))
	removed := false
	for _, c := range cands {
		if normalizeBaseURL(c.URL) == target {
			removed = true
			continue
		}
		kept = append(kept, c)
	}
	if !removed {
		return nodeConfig{}, fmt.Errorf("hub %s not found in candidates", target)
	}
	if len(kept) == 0 {
		return nodeConfig{}, errors.New("cannot remove the last remaining hub candidate")
	}
	cfg.Candidates = kept
	if normalizeBaseURL(cfg.Hub) == target {
		first := kept[0]
		cfg.Hub = normalizeBaseURL(first.URL)
		if first.ID != "" {
			cfg.ID = first.ID
		}
		if first.Token != "" {
			cfg.Token = first.Token
		}
		if first.UIToken != "" {
			cfg.UIToken = first.UIToken
		}
	}
	if normalizeBaseURL(cfg.ActiveHub) == target {
		cfg.ActiveHub = ""
	}
	if err := saveNodeConfig(cfg); err != nil {
		return nodeConfig{}, err
	}
	return cfg, nil
}

type nodeHubListEntry struct {
	URL            string `json:"url"`
	Priority       int    `json:"priority"`
	HAGroup        string `json:"ha_group,omitempty"`
	Active         bool   `json:"active"`
	InheritedToken bool   `json:"inherited_token,omitempty"`
	Reachable      bool   `json:"reachable"`
	Ready          bool   `json:"ready"`
	Writable       bool   `json:"writable"`
	Role           string `json:"role,omitempty"`
	Epoch          uint64 `json:"epoch,omitempty"`
	Error          string `json:"error,omitempty"`
}

type nodeHubListView struct {
	ActiveHub      string             `json:"active_hub,omitempty"`
	HAGroup        string             `json:"ha_group,omitempty"`
	LastKnownEpoch uint64             `json:"last_known_epoch"`
	FailoverPolicy string             `json:"failover_policy"`
	Candidates     []nodeHubListEntry `json:"candidates"`
}

func nodeListHubs(ctx context.Context, client *http.Client, probe bool) (nodeHubListView, error) {
	cfg, ok := loadNodeConfig()
	if !ok {
		return nodeHubListView{}, errors.New("this computer has not joined a hub yet")
	}
	cands := effectiveCandidates(cfg)
	activeURL := normalizeBaseURL(cfg.ActiveHub)
	if st, stOK := loadNodeActiveState(); stOK && st.Hub != "" {
		activeURL = normalizeBaseURL(st.Hub)
	}
	if activeURL == "" {
		activeURL = normalizeBaseURL(cfg.Hub)
	}
	policy := strings.TrimSpace(cfg.FailoverPolicy)
	if policy == "" {
		if len(cands) >= 2 {
			policy = "auto"
		} else {
			policy = "single"
		}
	}
	var probes []candidateProbeResult
	if probe {
		if client == nil {
			client = newHubHTTPClient(2 * time.Second)
		}
		pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		probes = probeAllCandidates(pctx, client, cfg)
		cancel()
	}
	entries := make([]nodeHubListEntry, 0, len(cands))
	for i, c := range cands {
		e := nodeHubListEntry{
			URL:            c.URL,
			Priority:       c.Priority,
			HAGroup:        orStr(c.HAGroup, cfg.HAGroup),
			Active:         normalizeBaseURL(c.URL) == activeURL,
			InheritedToken: strings.TrimSpace(c.Token) == "" && len(cfg.Candidates) > 0,
		}
		if i < len(probes) {
			pr := probes[i]
			if pr.Err != nil {
				e.Error = pr.Err.Error()
			} else if pr.StatusCode == http.StatusOK && pr.Ready.OK {
				e.Reachable = true
				e.Ready = pr.Ready.Ready
				e.Writable = pr.Ready.Writable
				e.Role = pr.Ready.Role
				e.Epoch = pr.Ready.Epoch
				if pr.Ready.HAGroup != "" {
					e.HAGroup = pr.Ready.HAGroup
				}
			} else {
				e.Error = fmt.Sprintf("HTTP %d", pr.StatusCode)
			}
		}
		entries = append(entries, e)
	}
	return nodeHubListView{
		ActiveHub:      activeURL,
		HAGroup:        cfg.HAGroup,
		LastKnownEpoch: cfg.LastKnownEpoch,
		FailoverPolicy: policy,
		Candidates:     entries,
	}, nil
}

func nodeSetFailoverPolicy(policy string) (nodeConfig, error) {
	p := strings.ToLower(strings.TrimSpace(policy))
	if p != "auto" && p != "manual" {
		return nodeConfig{}, fmt.Errorf("invalid --failover-policy %q (want auto or manual)", policy)
	}
	cfg, ok := loadNodeConfig()
	if !ok {
		return nodeConfig{}, errors.New("this computer has not joined a hub yet")
	}
	cfg.FailoverPolicy = p
	if err := saveNodeConfig(cfg); err != nil {
		return nodeConfig{}, err
	}
	return cfg, nil
}

// ---------------------------------------------------------------- Probe & Split-Brain Guard

type candidateProbeResult struct {
	Candidate          nodeHubCandidate
	EffectiveToken     string
	EffectiveID        string
	EffectiveUIToken   string
	UsedInheritedToken bool
	StatusCode         int
	Ready              nodeReadyResponse
	Err                error
}

type candidateSelection struct {
	Selected        *candidateProbeResult
	AllRevoked      bool
	SplitBrain      bool
	StaleEpoch      bool
	Reason          string
	ConflictingURLs []string
}

func fetchNodeReady(ctx context.Context, client *http.Client, hubURL, token string) (int, nodeReadyResponse, error) {
	if client == nil {
		client = newHubHTTPClient(3 * time.Second)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, normalizeBaseURL(hubURL)+"/api/node/ready", nil)
	if err != nil {
		return 0, nodeReadyResponse{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return 0, nodeReadyResponse{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return resp.StatusCode, nodeReadyResponse{}, err
	}
	var out nodeReadyResponse
	if resp.StatusCode == http.StatusOK {
		if jerr := json.Unmarshal(raw, &out); jerr != nil {
			return resp.StatusCode, nodeReadyResponse{}, fmt.Errorf("decode /api/node/ready: %w", jerr)
		}
	}
	return resp.StatusCode, out, nil
}

func probeCandidateReady(ctx context.Context, client *http.Client, cfg nodeConfig, cand nodeHubCandidate) candidateProbeResult {
	hubURL, effID, effTok, effUITok, wantGroup := resolveCandidateCreds(cfg, cand)
	res := candidateProbeResult{
		Candidate:        cand,
		EffectiveToken:   effTok,
		EffectiveID:      effID,
		EffectiveUIToken: effUITok,
	}
	res.Candidate.URL = hubURL
	status, ready, err := fetchNodeReady(ctx, client, hubURL, effTok)
	// Same-group 401 inheritance fallback: if a candidate had an independent token
	// that was overwritten when standby restored the primary's kv["devices"], retry
	// once with the primary nodeConfig.Token.
	if err == nil && status == http.StatusUnauthorized && strings.TrimSpace(cand.Token) != "" && cfg.Token != "" && cand.Token != cfg.Token {
		rStatus, rReady, rErr := fetchNodeReady(ctx, client, hubURL, cfg.Token)
		if rErr == nil && rStatus == http.StatusOK && rReady.OK &&
			(wantGroup == "" || rReady.HAGroup == "" || rReady.HAGroup == wantGroup) {
			res.EffectiveToken = cfg.Token
			if rReady.DeviceID != "" {
				res.EffectiveID = rReady.DeviceID
			} else {
				res.EffectiveID = cfg.ID
			}
			res.UsedInheritedToken = true
			res.StatusCode = rStatus
			res.Ready = rReady
			res.Err = nil
			return res
		}
	}
	res.StatusCode = status
	res.Ready = ready
	res.Err = err
	if err == nil && status == http.StatusOK && ready.DeviceID != "" {
		res.EffectiveID = ready.DeviceID
	}
	return res
}

func probeAllCandidates(ctx context.Context, client *http.Client, cfg nodeConfig) []candidateProbeResult {
	cands := effectiveCandidates(cfg)
	results := make([]candidateProbeResult, len(cands))
	var wg sync.WaitGroup
	for i, c := range cands {
		wg.Add(1)
		go func(idx int, cand nodeHubCandidate) {
			defer wg.Done()
			results[idx] = probeCandidateReady(ctx, client, cfg, cand)
		}(i, c)
	}
	wg.Wait()
	return results
}

func selectReadyCandidate(cfg nodeConfig, probes []candidateProbeResult) candidateSelection {
	if len(probes) == 0 {
		return candidateSelection{Reason: "no_candidates"}
	}
	all401 := true
	actives := make([]candidateProbeResult, 0, len(probes))
	for _, p := range probes {
		if p.Err != nil || p.StatusCode != http.StatusUnauthorized {
			all401 = false
		}
		if p.Err != nil || p.StatusCode != http.StatusOK || !p.Ready.OK || !p.Ready.Ready || !p.Ready.Writable {
			continue
		}
		wantGroup := orStr(strings.TrimSpace(p.Candidate.HAGroup), strings.TrimSpace(cfg.HAGroup))
		if wantGroup != "" && p.Ready.HAGroup != "" && p.Ready.HAGroup != wantGroup {
			continue
		}
		actives = append(actives, p)
	}
	if all401 {
		return candidateSelection{AllRevoked: true, Reason: "all_revoked"}
	}
	if len(actives) == 0 {
		return candidateSelection{Reason: "no_ready_hub"}
	}
	if len(actives) >= 2 {
		sort.SliceStable(actives, func(i, j int) bool {
			if actives[i].Ready.Epoch != actives[j].Ready.Epoch {
				return actives[i].Ready.Epoch > actives[j].Ready.Epoch
			}
			return actives[i].Candidate.Priority < actives[j].Candidate.Priority
		})
		if actives[0].Ready.Epoch == actives[1].Ready.Epoch {
			urls := []string{actives[0].Candidate.URL, actives[1].Candidate.URL}
			log.Printf("ERROR: SPLIT_BRAIN_DETECTED: dual active hubs detected at epoch=%d (%s, %s); refusing to connect",
				actives[0].Ready.Epoch, urls[0], urls[1])
			return candidateSelection{
				SplitBrain:      true,
				Reason:          "split_brain",
				ConflictingURLs: urls,
			}
		}
		if cfg.LastKnownEpoch > 0 && actives[0].Ready.Epoch < cfg.LastKnownEpoch {
			return candidateSelection{StaleEpoch: true, Reason: "stale_epoch"}
		}
		chosen := actives[0]
		return candidateSelection{Selected: &chosen, Reason: "highest_epoch"}
	}
	chosen := actives[0]
	if cfg.LastKnownEpoch > 0 && chosen.Ready.Epoch > 0 && chosen.Ready.Epoch < cfg.LastKnownEpoch {
		return candidateSelection{StaleEpoch: true, Reason: "stale_epoch"}
	}
	return candidateSelection{Selected: &chosen, Reason: "single_active"}
}

// ---------------------------------------------------------------- Main `collie node` command

func runNode(args []string) {
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	host = strings.TrimSuffix(host, ".local")
	fs := flag.NewFlagSet("node", flag.ExitOnError)
	hub := fs.String("hub", "", "hub address, e.g. http://10.0.0.5:7788")
	code := fs.String("code", "", "pairing code shown by the hub (first time only)")
	name := fs.String("name", host, "how this computer is shown on the hub")
	pairOnly := fs.Bool("pair-only", false, "join the hub and exit (a service runs `collie node` afterwards)")
	addHub := fs.String("add-hub", "", "add a failover hub candidate URL to node.json (use with --code or --same-group)")
	removeHub := fs.String("remove-hub", "", "remove a hub candidate URL from node.json")
	listHubs := fs.Bool("list-hubs", false, "list configured hub candidates and probe status")
	sameGroup := fs.Bool("same-group", false, "with --add-hub: add a standby hub in the same HA group without a pairing code")
	haGroup := fs.String("ha-group", "", "with --add-hub: logical HA group identifier")
	priority := fs.Int("priority", 0, "with --add-hub: candidate preference order (lower = preferred)")
	failoverPolicy := fs.String("failover-policy", "", "multi-hub failover policy: auto | manual")
	jsonOut := fs.Bool("json", false, "with --list-hubs: print JSON output")
	ui := fs.String("ui", envOr("COLLIE_UI", defaultLocalUI), "serve the hub's web UI on this computer at this address (off: don't)")
	sock := fs.String("socket", envOr("HERDR_SOCKET_PATH", filepath.Join(home, ".config/herdr/herdr.sock")), "herdr API socket")
	isolated := fs.Bool("isolated", envTruthy(os.Getenv(collieIsolatedEnv)), "run in isolated/ephemeral mode (bind auto-started herdr lifecycle to this node and default socket inside COLLIE_HOME)")
	exitWithParent := fs.Bool("exit-with-parent", envTruthy(os.Getenv(collieExitWithParentEnv)), "shut down automatically when the parent process exits")
	parentPID := fs.Int("parent-pid", envInt(collieParentPIDEnv, 0), "shut down automatically when this parent PID exits")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: collie node --hub <address> --code <pairing code>   (first time)\n"+
			"       collie node                                          (afterwards)\n"+
			"       collie node --add-hub <url> (--code <c> | --same-group) [--ha-group <g>] [--priority N]\n"+
			"       collie node --remove-hub <url>\n"+
			"       collie node --list-hubs [--json]\n"+
			"       collie node --failover-policy auto|manual\n\n")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		explicit[f.Name] = true
	})

	// One-shot HA candidate management sub-actions.
	if *addHub != "" {
		updated, notice, err := nodeAddHub(nodeAddHubOptions{
			URL:         *addHub,
			Code:        *code,
			SameGroup:   *sameGroup,
			HAGroup:     *haGroup,
			Priority:    *priority,
			HasPriority: explicit["priority"],
			Name:        *name,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "collie node --add-hub:", err)
			os.Exit(1)
		}
		fmt.Printf("  已添加候选 hub %s（当前共 %d 个候选）\n", normalizeBaseURL(*addHub), len(updated.Candidates))
		if notice != "" {
			fmt.Println(" ", notice)
		}
		return
	}
	if *removeHub != "" {
		updated, err := nodeRemoveHub(*removeHub)
		if err != nil {
			fmt.Fprintln(os.Stderr, "collie node --remove-hub:", err)
			os.Exit(1)
		}
		fmt.Printf("  已移除候选 hub %s（剩余 %d 个候选）\n", normalizeBaseURL(*removeHub), len(updated.Candidates))
		return
	}
	if *listHubs {
		view, err := nodeListHubs(context.Background(), nil, true)
		if err != nil {
			fmt.Fprintln(os.Stderr, "collie node --list-hubs:", err)
			os.Exit(1)
		}
		if *jsonOut {
			b, _ := json.MarshalIndent(view, "", "  ")
			fmt.Println(string(b))
			return
		}
		fmt.Printf("HA group: %s  policy: %s  last_known_epoch: %d\n", orStr(view.HAGroup, "-"), view.FailoverPolicy, view.LastKnownEpoch)
		for _, c := range view.Candidates {
			mark := " "
			if c.Active {
				mark = "*"
			}
			status := "unreachable"
			if c.Reachable {
				status = fmt.Sprintf("role=%s ready=%v writable=%v epoch=%d", c.Role, c.Ready, c.Writable, c.Epoch)
			} else if c.Error != "" {
				status = c.Error
			}
			fmt.Printf(" %s [p=%d] %s  (%s)\n", mark, c.Priority, c.URL, status)
		}
		return
	}
	if explicit["failover-policy"] {
		updated, err := nodeSetFailoverPolicy(*failoverPolicy)
		if err != nil {
			fmt.Fprintln(os.Stderr, "collie node --failover-policy:", err)
			os.Exit(1)
		}
		onlyPolicy := true
		for k := range explicit {
			if k != "failover-policy" {
				onlyPolicy = false
				break
			}
		}
		if onlyPolicy {
			fmt.Printf("  已更新 failover_policy = %s\n", updated.FailoverPolicy)
			return
		}
	}

	dir := collieDir()
	*sock = resolveIsolatedSocket(dir, *isolated, explicit["socket"], *sock)
	if *isolated {
		_ = os.Setenv("HERDR_SOCKET_PATH", *sock)
		applyIsolatedTmuxEnv(dir)
	}
	os.MkdirAll(dir, 0o700)
	ensureDarwinDaemonWorkdir(home, dir, "com.collie.node", *isolated)

	cfg, ok := loadNodeConfig()
	if *code != "" {
		if *hub == "" {
			*hub = cfg.Hub
		}
		if *hub == "" {
			fs.Usage()
			os.Exit(2)
		}
		var err error
		if cfg, err = pairNode(*hub, *code, *name); err != nil {
			fmt.Fprintln(os.Stderr, "配对失败：", err)
			os.Exit(1)
		}
		fmt.Printf("  已加入 %s，这台电脑在 hub 上叫「%s」(%s)\n", cfg.Hub, cfg.Name, cfg.ID)
		if *pairOnly {
			return
		}
	} else if !ok {
		fmt.Fprintln(os.Stderr, "这台电脑还没加入 hub。先在 hub 的「设备 → 连接电脑」里拿到命令，形如：\n  collie node --hub http://<hub 地址>:7788 --code <配对码>")
		os.Exit(2)
	} else if *hub != "" {
		cfg.Hub = normalizeBaseURL(*hub)
	}

	// Without --name, keep the name chosen when this computer joined.
	if !explicit["name"] && cfg.Name != "" {
		*name = cfg.Name
	}

	nodeLock, err := acquireNodeDirLock(dir, *name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer nodeLock.Close()

	bin, _ := os.Executable()
	if r, err := filepath.EvalSymlinks(bin); err == nil {
		bin = r
	}
	bin = stableBin(bin, dir)
	herdr := newHerdrWithOptions(*sock, host, home, herdrOptions{CollieHome: dir, Isolated: *isolated})
	defer herdr.Close()
	srv := &Server{herdr: herdr, home: home, node: true, isolated: *isolated}
	api := srv.NodeRoutes()

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()
	watchPID := *parentPID
	if watchPID <= 0 && *exitWithParent {
		if ppid := os.Getppid(); ppid > 1 {
			watchPID = ppid
		}
	}
	if watchPID > 1 {
		go watchParentPID(ctx, watchPID, cancel)
	}
	nodeUI = startLocalUI(ctx, *ui, cfg)
	uiProxy := currentLocalUIProxy()

	runner := newNodeFailoverRunner(cfg, *name, home, bin, srv, api, uiProxy)
	if err := runner.Run(ctx); errors.Is(err, errRevoked) {
		_ = nodeLock.Close()
		fmt.Fprintln(os.Stderr, "hub 拒绝了这台电脑（可能已在设备列表里移除）。重新配对：collie node --hub", cfg.Hub, "--code <新配对码>")
		os.Exit(1)
	}
}

func pairHubEndpoint(hub, code, name string, client *http.Client) (string, string, error) {
	hub = normalizeBaseURL(hub)
	body, _ := json.Marshal(map[string]string{"code": code, "kind": "machine", "name": name, "os": runtime.GOOS + "/" + runtime.GOARCH})
	if client == nil {
		// Dial the hub directly, as nodeSession does: a sandbox's http_proxy
		// usually can't reach a hub on the private network and answers 502.
		client = newHubHTTPClient(30 * time.Second)
	}
	resp, err := client.Post(hub+"/api/pair", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("连不上 hub %s：%v", hub, err)
	}
	defer resp.Body.Close()
	var out struct {
		ID    string `json:"id"`
		Token string `json:"token"`
		Error string `json:"error"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != 200 || out.Token == "" {
		if out.Error == "" {
			// The hub always explains itself in JSON; a bare status came from
			// something in between (a sandbox egress gateway, a proxy).
			out.Error = resp.Status + "：这不是 hub 的回复，是中间的网关或代理回的"
			if sv := resp.Header.Get("Server"); sv != "" {
				out.Error += "（Server: " + sv + "）"
			}
			out.Error += "。这台机器可能连不到 " + hub + "，试试 curl --noproxy '*' " + hub + "（能打开 hub 页面才对）"
		}
		return "", "", errors.New(out.Error)
	}
	return out.ID, out.Token, nil
}

func pairNode(hub, code, name string) (nodeConfig, error) {
	hub = normalizeBaseURL(hub)
	id, token, err := pairHubEndpoint(hub, code, name, nil)
	if err != nil {
		return nodeConfig{}, err
	}
	cfg := nodeConfig{Hub: hub, ID: id, Name: name, Token: token}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(nodeConfigPath(), b, 0o600); err != nil {
		return cfg, err
	}
	return cfg, nil
}

var (
	errRevoked           = errors.New("revoked")
	errHubNotActive      = errors.New("hub not active")
	errStaleEpoch        = errors.New("stale hub epoch")
	errPreferredFailback = errors.New("preferred hub failback")
)

const (
	nodeDefaultDrainTimeout      = 5 * time.Second
	nodeFailoverStrikeThreshold  = 3
	nodePreferredFailbackWindow  = 60 * time.Second
	nodePreferredProbeInterval   = 10 * time.Second
	nodeReadyProbeTimeout        = 3 * time.Second
)

func hubDialAddr(rawHub string) (*url.URL, string, error) {
	u, err := url.Parse(normalizeBaseURL(rawHub))
	if err != nil {
		return nil, "", err
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, "", fmt.Errorf("invalid hub address: %q", rawHub)
	}
	addr := u.Host
	if u.Port() == "" {
		port := "80"
		if u.Scheme == "https" {
			port = "443"
		}
		addr = net.JoinHostPort(u.Hostname(), port)
	}
	return u, addr, nil
}

type nodeConnectedMeta struct {
	Hub     string
	ID      string
	Token   string
	UIToken string
	HubID   string
	HAGroup string
	Epoch   uint64
}

type nodeSessionOpts struct {
	srv          *Server
	uiProxy      *localUIProxy
	drainTimeout time.Duration
	inFlightHTTP *atomic.Int64
	onConnected  func(nodeConnectedMeta)
	// activeUI is the local UI URL announced in X-Collie-UI; empty falls back to package nodeUI.
	activeUI string
}

func nodeSession(ctx context.Context, cfg nodeConfig, name, home, bin string, herdr *Herdr, api http.Handler) error {
	return nodeSessionWithOpts(ctx, cfg, name, home, bin, herdr, api, nodeSessionOpts{})
}

func nodeSessionWithOpts(ctx context.Context, cfg nodeConfig, name, home, bin string, herdr *Herdr, api http.Handler, opts nodeSessionOpts) error {
	u, addr, err := hubDialAddr(cfg.Hub)
	if err != nil {
		return err
	}
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	var conn net.Conn
	if u.Scheme == "https" {
		conn, err = tls.DialWithDialer(&d, "tcp", addr, &tls.Config{ServerName: u.Hostname()})
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	req, err := http.NewRequest("GET", normalizeBaseURL(cfg.Hub)+"/api/node/connect", nil)
	if err != nil {
		conn.Close()
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "collie-node")
	req.Header.Set("X-Collie-Name", name)
	req.Header.Set("X-Collie-Home", home)
	req.Header.Set("X-Collie-OS", runtime.GOOS+"/"+runtime.GOARCH)
	req.Header.Set("X-Collie-Bin", bin)
	req.Header.Set("X-Collie-Version", version)
	if hv := localHerdrVersion(home); hv != "" {
		req.Header.Set("X-Collie-Herdr-Version", hv)
	}
	req.Header.Set("X-Collie-Relay-Update", "1")
	req.Header.Set("X-Collie-Agents", agentsHeader(localAgents(home, true)))
	req.Header.Set("X-Collie-Agent-Plugins", pluginAgentsHeader(DiscoverAgentPlugins(collieDir()).Plugins, home))
	uiAddr := opts.activeUI
	if uiAddr == "" {
		uiAddr = nodeUI
	}
	if uiAddr != "" {
		req.Header.Set("X-Collie-UI", uiAddr)
	}
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := req.Write(conn); err != nil {
		conn.Close()
		return err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		conn.Close()
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		conn.Close()
		return errRevoked
	}
	if resp.StatusCode == http.StatusServiceUnavailable {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		conn.Close()
		var body struct {
			Code  string `json:"code"`
			Role  string `json:"role"`
			Epoch uint64 `json:"epoch"`
		}
		_ = json.Unmarshal(raw, &body)
		if body.Code == "hub_not_active" || body.Code == "ha_not_active" || body.Code == "" {
			return fmt.Errorf("%w: %s (role=%s epoch=%d)", errHubNotActive, resp.Status, body.Role, body.Epoch)
		}
		return fmt.Errorf("hub answered %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		resp.Body.Close()
		conn.Close()
		return fmt.Errorf("hub answered %s", resp.Status)
	}
	hubID := strings.TrimSpace(resp.Header.Get("X-Collie-Hub-ID"))
	haGroup := strings.TrimSpace(resp.Header.Get("X-Collie-HA-Group"))
	var epoch uint64
	if rawEp := strings.TrimSpace(resp.Header.Get("X-Collie-HA-Epoch")); rawEp != "" {
		epoch, _ = strconv.ParseUint(rawEp, 10, 64)
	}
	if cfg.LastKnownEpoch > 0 && epoch > 0 && epoch < cfg.LastKnownEpoch {
		conn.Close()
		return fmt.Errorf("%w: hub %s epoch %d < last_known_epoch %d", errStaleEpoch, cfg.Hub, epoch, cfg.LastKnownEpoch)
	}
	conn.SetDeadline(time.Time{})

	ycfg := yamux.DefaultConfig()
	ycfg.LogOutput = io.Discard
	ycfg.KeepAliveInterval = 15 * time.Second
	sess, err := yamux.Server(&bufConn{Conn: conn, r: br}, ycfg)
	if err != nil {
		conn.Close()
		return err
	}
	defer sess.Close()
	log.Printf("已连接 hub %s（本机：%s, epoch=%d）", cfg.Hub, name, epoch)

	if opts.srv != nil {
		opts.srv.setNodeSessionIdentity(cfg.ID, epoch)
	}
	if opts.onConnected != nil {
		opts.onConnected(nodeConnectedMeta{
			Hub:     normalizeBaseURL(cfg.Hub),
			ID:      cfg.ID,
			Token:   cfg.Token,
			UIToken: cfg.UIToken,
			HubID:   hubID,
			HAGroup: orStr(haGroup, cfg.HAGroup),
			Epoch:   epoch,
		})
	}

	inFlightHTTP := opts.inFlightHTTP
	if inFlightHTTP == nil {
		inFlightHTTP = &atomic.Int64{}
	}
	trackedAPI := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inFlightHTTP.Add(1)
		defer inFlightHTTP.Add(-1)
		api.ServeHTTP(w, r)
	})

	ln := &chanListener{ch: make(chan net.Conn), done: make(chan struct{}), addr: conn.LocalAddr()}
	hs := &http.Server{Handler: trackedAPI, ReadHeaderTimeout: 10 * time.Second}
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		_ = hs.Serve(ln)
	}()

	drainTimeout := opts.drainTimeout
	if drainTimeout <= 0 {
		drainTimeout = nodeDefaultDrainTimeout
	}
	var draining atomic.Bool
	var herdrWG sync.WaitGroup
	sessionDone := make(chan struct{})
	defer close(sessionDone)

	go func() {
		select {
		case <-ctx.Done():
			// Graceful drain on switch/shutdown: stop accepting new HTTP streams,
			// let in-flight HTTP dispatches (e.g. /api/agents/*/prompt) finish up
			// to drainTimeout, then close yamux.Session. Never closes herdr!
			draining.Store(true)
			ln.Close()
			dctx, dcancel := context.WithTimeout(context.Background(), drainTimeout)
			_ = hs.Shutdown(dctx)
			dcancel()
			sess.Close()
		case <-sessionDone:
		}
	}()

	var acceptErr error
	for {
		st, err := sess.Accept()
		if err != nil {
			acceptErr = err
			break
		}
		go func(st net.Conn) {
			kind, err := readLine(st)
			if err != nil {
				st.Close()
				return
			}
			switch kind {
			case "herdr":
				if draining.Load() {
					st.Close()
					return
				}
				herdrWG.Add(1)
				defer herdrWG.Done()
				dctx, dcancel := context.WithTimeout(ctx, 12*time.Second)
				h, err := herdr.DialLocal(dctx)
				dcancel()
				if err != nil {
					log.Printf("herdr: %v", err)
					st.Close()
					return
				}
				go func() {
					_, _ = io.Copy(h, st)
					if uc, ok := h.(*net.UnixConn); ok {
						_ = uc.CloseWrite()
					}
				}()
				_, _ = io.Copy(st, h)
				h.Close()
				st.Close()
			case "http":
				if draining.Load() {
					st.Close()
					return
				}
				select {
				case ln.ch <- st:
				case <-ln.done:
					st.Close()
				}
			default:
				st.Close()
			}
		}(st)
	}
	ln.Close()
	_ = hs.Close()
	<-serveDone
	// Give short-lived herdr RPC streams a brief chance to exit after sess.Close.
	waitDone := make(chan struct{})
	go func() {
		herdrWG.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(min(drainTimeout, 500*time.Millisecond)):
	}
	return acceptErr
}

// ---------------------------------------------------------------- Multi-Hub Failover Runner

type nodeFailoverRunner struct {
	mu      sync.Mutex
	cfg     nodeConfig
	name    string
	home    string
	bin     string
	srv     *Server
	api     http.Handler
	uiProxy *localUIProxy

	// Injectable hooks & tunables for deterministic unit tests.
	probeClient             *http.Client
	dialSession             func(ctx context.Context, target nodeConfig, opts nodeSessionOpts) error
	probeAll                func(ctx context.Context, cfg nodeConfig) []candidateProbeResult
	sleep                   func(ctx context.Context, d time.Duration) bool
	now                     func() time.Time
	persistConfig           func(nodeConfig) error
	persistActive           func(nodeActiveState) error
	strikeThreshold         int
	failbackWindow          time.Duration
	preferredProbeInterval  time.Duration
	drainTimeout            time.Duration
	jitterDisabled          bool
	initialRetryBackoff     time.Duration
	probeBackoffSteps       []time.Duration
}

func newNodeFailoverRunner(cfg nodeConfig, name, home, bin string, srv *Server, api http.Handler, uiProxy *localUIProxy) *nodeFailoverRunner {
	r := &nodeFailoverRunner{
		cfg:                    cfg,
		name:                   name,
		home:                   home,
		bin:                    bin,
		srv:                    srv,
		api:                    api,
		uiProxy:                uiProxy,
		probeClient:            newHubHTTPClient(nodeReadyProbeTimeout),
		now:                    time.Now,
		persistConfig:          saveNodeConfig,
		persistActive:          saveNodeActiveState,
		strikeThreshold:        nodeFailoverStrikeThreshold,
		failbackWindow:         nodePreferredFailbackWindow,
		preferredProbeInterval: nodePreferredProbeInterval,
		drainTimeout:           nodeDefaultDrainTimeout,
		initialRetryBackoff:    time.Second,
		probeBackoffSteps:      []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second},
	}
	r.sleep = func(ctx context.Context, d time.Duration) bool {
		if d <= 0 {
			return ctx.Err() == nil
		}
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}
	r.dialSession = func(ctx context.Context, target nodeConfig, opts nodeSessionOpts) error {
		var herdr *Herdr
		if r.srv != nil {
			herdr = r.srv.herdr
		}
		return nodeSessionWithOpts(ctx, target, r.name, r.home, r.bin, herdr, r.api, opts)
	}
	r.probeAll = func(ctx context.Context, c nodeConfig) []candidateProbeResult {
		pctx, cancel := context.WithTimeout(ctx, nodeReadyProbeTimeout)
		defer cancel()
		return probeAllCandidates(pctx, r.probeClient, c)
	}
	return r
}

func (r *nodeFailoverRunner) jitter(d time.Duration) time.Duration {
	if r.jitterDisabled || d <= 0 {
		return d
	}
	// ±20% jitter
	factor := 0.8 + rand.Float64()*0.4
	return time.Duration(float64(d) * factor)
}

func (r *nodeFailoverRunner) initialTarget(cfg nodeConfig) (nodeHubCandidate, nodeConfig) {
	cands := effectiveCandidates(cfg)
	if len(cands) == 0 {
		return nodeHubCandidate{URL: normalizeBaseURL(cfg.Hub), ID: cfg.ID, Token: cfg.Token, UIToken: cfg.UIToken}, cfg
	}
	chosen := cands[0]
	if active := normalizeBaseURL(cfg.ActiveHub); active != "" {
		for _, c := range cands {
			if c.URL == active {
				chosen = c
				break
			}
		}
	}
	return chosen, r.sessionConfigForCandidate(cfg, chosen, "", "", "")
}

func (r *nodeFailoverRunner) sessionConfigForCandidate(cfg nodeConfig, cand nodeHubCandidate, overrideID, overrideTok, overrideUITok string) nodeConfig {
	u, id, tok, uiTok, group := resolveCandidateCreds(cfg, cand)
	if overrideID != "" {
		id = overrideID
	}
	if overrideTok != "" {
		tok = overrideTok
	}
	if overrideUITok != "" {
		uiTok = overrideUITok
	}
	return nodeConfig{
		Hub:            u,
		ID:             id,
		Name:           cfg.Name,
		Token:          tok,
		UIToken:        uiTok,
		HAGroup:        group,
		LastKnownEpoch: cfg.LastKnownEpoch,
	}
}

func (r *nodeFailoverRunner) markSwitching(cur nodeConfig, switching bool) {
	if r.uiProxy != nil {
		r.uiProxy.SetSwitching(switching)
	}
	if r.persistActive != nil && cur.Hub != "" {
		_ = r.persistActive(nodeActiveState{
			Hub:       cur.Hub,
			ID:        cur.ID,
			Token:     cur.Token,
			HAGroup:   cur.HAGroup,
			Epoch:     cur.LastKnownEpoch,
			Switching: switching,
			UpdatedAt: r.now().UTC().Format(time.RFC3339Nano),
		})
	}
}

func (r *nodeFailoverRunner) applyConnectedMeta(meta nodeConnectedMeta) {
	r.mu.Lock()
	cfgChanged := false
	if meta.Hub != "" && normalizeBaseURL(r.cfg.ActiveHub) != normalizeBaseURL(meta.Hub) {
		r.cfg.ActiveHub = normalizeBaseURL(meta.Hub)
		cfgChanged = true
	}
	if meta.Epoch > r.cfg.LastKnownEpoch {
		r.cfg.LastKnownEpoch = meta.Epoch
		cfgChanged = true
	}
	if meta.HAGroup != "" && r.cfg.HAGroup == "" {
		r.cfg.HAGroup = meta.HAGroup
		cfgChanged = true
	}
	snapCfg := r.cfg
	r.mu.Unlock()

	if cfgChanged && len(snapCfg.Candidates) > 0 && r.persistConfig != nil {
		_ = r.persistConfig(snapCfg)
	}
	if r.persistActive != nil {
		_ = r.persistActive(nodeActiveState{
			Hub:       meta.Hub,
			ID:        meta.ID,
			Token:     meta.Token,
			HubID:     meta.HubID,
			HAGroup:   meta.HAGroup,
			Epoch:     meta.Epoch,
			Switching: false,
			UpdatedAt: r.now().UTC().Format(time.RFC3339Nano),
		})
	}
	if r.uiProxy != nil {
		_ = r.uiProxy.SetTarget(meta.Hub, meta.Token, meta.UIToken)
	}
}

func (r *nodeFailoverRunner) applySelection(sel *candidateProbeResult) (nodeHubCandidate, nodeConfig) {
	r.mu.Lock()
	cfgChanged := false
	if sel.Ready.Epoch > r.cfg.LastKnownEpoch {
		r.cfg.LastKnownEpoch = sel.Ready.Epoch
		cfgChanged = true
	}
	if sel.Ready.HAGroup != "" && r.cfg.HAGroup == "" {
		r.cfg.HAGroup = sel.Ready.HAGroup
		cfgChanged = true
	}
	if normalizeBaseURL(r.cfg.ActiveHub) != normalizeBaseURL(sel.Candidate.URL) {
		r.cfg.ActiveHub = normalizeBaseURL(sel.Candidate.URL)
		cfgChanged = true
	}
	if sel.UsedInheritedToken {
		for i := range r.cfg.Candidates {
			if normalizeBaseURL(r.cfg.Candidates[i].URL) == normalizeBaseURL(sel.Candidate.URL) {
				r.cfg.Candidates[i].Token = ""
				if sel.EffectiveID != "" && sel.EffectiveID == r.cfg.ID {
					r.cfg.Candidates[i].ID = ""
				}
				cfgChanged = true
				break
			}
		}
	}
	snapCfg := r.cfg
	r.mu.Unlock()
	if cfgChanged && r.persistConfig != nil {
		_ = r.persistConfig(snapCfg)
	}
	return sel.Candidate, r.sessionConfigForCandidate(snapCfg, sel.Candidate, sel.EffectiveID, sel.EffectiveToken, sel.EffectiveUIToken)
}

func (r *nodeFailoverRunner) runPreferredFailbackMonitor(
	sessionCtx context.Context,
	sessionCancel context.CancelFunc,
	currentCand nodeHubCandidate,
	currentEpoch *atomic.Uint64,
	inFlightHTTP *atomic.Int64,
	failbackTarget *atomic.Pointer[candidateProbeResult],
) {
	r.mu.Lock()
	cfg := r.cfg
	r.mu.Unlock()
	cands := effectiveCandidates(cfg)
	if len(cands) < 2 {
		return
	}
	minPrio := cands[0].Priority
	if currentCand.Priority <= minPrio {
		return
	}
	interval := r.preferredProbeInterval
	if interval <= 0 {
		interval = nodePreferredProbeInterval
	}
	window := r.failbackWindow
	if window <= 0 {
		window = nodePreferredFailbackWindow
	}
	var readySince time.Time
	for {
		if !r.sleep(sessionCtx, interval) {
			return
		}
		r.mu.Lock()
		snapCfg := r.cfg
		r.mu.Unlock()
		probes := r.probeAll(sessionCtx, snapCfg)
		if sessionCtx.Err() != nil {
			return
		}
		var bestPref *candidateProbeResult
		curEp := currentEpoch.Load()
		for i := range probes {
			p := &probes[i]
			if p.Candidate.Priority != minPrio {
				continue
			}
			if p.Err == nil && p.StatusCode == http.StatusOK && p.Ready.OK && p.Ready.Ready && p.Ready.Writable && p.Ready.Epoch >= curEp {
				wantGroup := orStr(strings.TrimSpace(p.Candidate.HAGroup), strings.TrimSpace(snapCfg.HAGroup))
				if wantGroup != "" && p.Ready.HAGroup != "" && p.Ready.HAGroup != wantGroup {
					continue
				}
				bestPref = p
				break
			}
		}
		if bestPref == nil {
			readySince = time.Time{}
			continue
		}
		now := r.now()
		if readySince.IsZero() {
			readySince = now
			continue
		}
		if now.Sub(readySince) >= window && inFlightHTTP.Load() == 0 {
			cp := *bestPref
			failbackTarget.Store(&cp)
			sessionCancel()
			return
		}
	}
}

func (r *nodeFailoverRunner) Run(ctx context.Context) error {
	r.mu.Lock()
	cfg := r.cfg
	r.mu.Unlock()

	if !nodeAutoFailoverEnabled(cfg) {
		// Single-hub or manual policy: preserve exact standalone reconnect loop
		// with zero extra goroutines.
		backoff := r.initialRetryBackoff
		if backoff <= 0 {
			backoff = time.Second
		}
		_, curTarget := r.initialTarget(cfg)
		for ctx.Err() == nil {
			start := r.now()
			err := r.dialSession(ctx, curTarget, nodeSessionOpts{
				srv:          r.srv,
				uiProxy:      r.uiProxy,
				drainTimeout: r.drainTimeout,
				onConnected:  r.applyConnectedMeta,
			})
			if errors.Is(err, errRevoked) {
				return errRevoked
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if r.now().Sub(start) > time.Minute {
				backoff = r.initialRetryBackoff
				if backoff <= 0 {
					backoff = time.Second
				}
			}
			log.Printf("hub 连接断开：%v；%s 后重连", err, backoff)
			if !r.sleep(ctx, backoff) {
				return ctx.Err()
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
		}
		return ctx.Err()
	}

	// Multi-hub auto-failover loop (single-tunnel invariant).
	curCand, curTarget := r.initialTarget(cfg)
	failStreak := 0
	strikeThreshold := r.strikeThreshold
	if strikeThreshold <= 0 {
		strikeThreshold = nodeFailoverStrikeThreshold
	}
	baseRetry := r.initialRetryBackoff
	if baseRetry <= 0 {
		baseRetry = time.Second
	}

	for ctx.Err() == nil {
		sessionCtx, sessionCancel := context.WithCancel(ctx)
		var connected atomic.Bool
		var currentEpoch atomic.Uint64
		var inFlightHTTP atomic.Int64
		var failbackTarget atomic.Pointer[candidateProbeResult]
		var monitorWG sync.WaitGroup

		err := r.dialSession(sessionCtx, curTarget, nodeSessionOpts{
			srv:          r.srv,
			uiProxy:      r.uiProxy,
			drainTimeout: r.drainTimeout,
			inFlightHTTP: &inFlightHTTP,
			onConnected: func(meta nodeConnectedMeta) {
				connected.Store(true)
				currentEpoch.Store(meta.Epoch)
				r.applyConnectedMeta(meta)
				// Only start idle preferred-failback monitor when connected to a
				// non-primary priority candidate.
				r.mu.Lock()
				cands := effectiveCandidates(r.cfg)
				r.mu.Unlock()
				if len(cands) >= 2 && curCand.Priority > cands[0].Priority {
					monitorWG.Add(1)
					go func() {
						defer monitorWG.Done()
						r.runPreferredFailbackMonitor(sessionCtx, sessionCancel, curCand, &currentEpoch, &inFlightHTTP, &failbackTarget)
					}()
				}
			},
		})
		sessionCancel()
		monitorWG.Wait()

		if ctx.Err() != nil {
			return ctx.Err()
		}

		// Planned idle failback to preferred hub: switch immediately.
		if fb := failbackTarget.Load(); fb != nil {
			r.markSwitching(curTarget, true)
			curCand, curTarget = r.applySelection(fb)
			failStreak = 0
			log.Printf("优先主 hub %s 持续健康，平稳回切（epoch=%d）", curTarget.Hub, fb.Ready.Epoch)
			continue
		}

		// Immediate failover trigger on 503 hub_not_active, 401 on one hub, or stale epoch.
		needProbe := errors.Is(err, errHubNotActive) || errors.Is(err, errRevoked) || errors.Is(err, errStaleEpoch)
		if !needProbe {
			if connected.Load() {
				failStreak = 1
			} else {
				failStreak++
			}
			if failStreak >= strikeThreshold {
				needProbe = true
			} else {
				wait := baseRetry << (failStreak - 1)
				if wait > 4*time.Second {
					wait = 4 * time.Second
				}
				wait = r.jitter(wait)
				log.Printf("hub %s 连接断开（%d/%d）：%v；%s 后重试", curTarget.Hub, failStreak, strikeThreshold, err, wait.Round(time.Millisecond))
				if !r.sleep(ctx, wait) {
					return ctx.Err()
				}
				continue
			}
		}

		// Enter candidate failover probe loop until a valid single active Hub is found.
		r.markSwitching(curTarget, true)
		probeAttempt := 0
		for ctx.Err() == nil {
			r.mu.Lock()
			snapCfg := r.cfg
			r.mu.Unlock()
			probes := r.probeAll(ctx, snapCfg)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			sel := selectReadyCandidate(snapCfg, probes)
			if sel.AllRevoked {
				return errRevoked
			}
			if sel.Selected != nil {
				prevHub := curTarget.Hub
				curCand, curTarget = r.applySelection(sel.Selected)
				failStreak = 0
				if prevHub != curTarget.Hub {
					log.Printf("自动切换主 hub：%s -> %s（epoch=%d）", prevHub, curTarget.Hub, sel.Selected.Ready.Epoch)
				}
				break
			}
			steps := r.probeBackoffSteps
			if len(steps) == 0 {
				steps = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}
			}
			idx := probeAttempt
			if idx >= len(steps) {
				idx = len(steps) - 1
			}
			probeAttempt++
			wait := r.jitter(steps[idx])
			log.Printf("候选 hub 探测未就绪（reason=%s）；%s 后重试", sel.Reason, wait.Round(time.Millisecond))
			if !r.sleep(ctx, wait) {
				return ctx.Err()
			}
		}
	}
	return ctx.Err()
}

// readLine reads one "\n"-terminated header without buffering past it.
func readLine(c net.Conn) (string, error) {
	var b []byte
	one := make([]byte, 1)
	for len(b) < 32 {
		if _, err := c.Read(one); err != nil {
			return "", err
		}
		if one[0] == '\n' {
			return string(b), nil
		}
		b = append(b, one[0])
	}
	return "", errors.New("header too long")
}

// chanListener hands tunnel streams to an http.Server.
type chanListener struct {
	ch   chan net.Conn
	done chan struct{}
	addr net.Addr
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *chanListener) Close() error {
	select {
	case <-l.done:
	default:
		close(l.done)
	}
	return nil
}

func (l *chanListener) Addr() net.Addr { return l.addr }
