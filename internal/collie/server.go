package collie

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Server struct {
	seen     seenPanes // panes you have opened here since they finished
	herdr    *Herdr
	token    string
	home     string
	web      fs.FS
	sup      *Super
	auths    *Auth // hub only: paired devices and computers
	node     bool  // serving the node API inside a tunnel (no auth, no super)
	isolated bool  // isolated/ephemeral mode (--isolated / COLLIE_ISOLATED)
	adoptDB  bool  // adopt herd.db from a different COLLIE_HOME or HERDR_SOCKET_PATH (--adopt / COLLIE_ADOPT_DB)

	port       int               // hub only: listening port, for addresses
	listenIP   net.IP            // hub only: bound socket IP (nil or :: = dual-stack wildcard; 0.0.0.0 = IPv4-only wildcard; specific IP = bound-only)
	localAddr  string            // hub only: local host:port for CLI and loopback links
	publicURLs []string          // hub only: addresses given with -url, shown first
	lanIfaces  func() []lanIface // optional override for tests; nil uses systemLanIfaces

	startMu            sync.Mutex
	started            map[string]time.Time        // pane → when Collie started an agent there (recorded before launch)
	firstSeen          map[string]time.Time        // pane → first observation time for non-Collie panes
	observedNames      map[string]string           // pane → latest agent name observed from herdr
	paneKinds          map[string]string           // pane → known launched agent kind (before herdr detection)
	panePrompts        map[string]string           // pane → expected initial prompt/task for concurrent disambiguation
	paneSessions       map[string]paneBoundSession // pane → explicit session binding (--resume/--conversation/--session-id)
	excludedSessions   map[string]bool             // "kind:session_id" retired or synced exclusions
	liveHerdrSess      map[string]livePaneSession  // local pane → explicit herdr agent_session snapshot
	customCommandPanes map[string]bool             // pane → started via shell custom command / TUI plugin override

	agyResuming    sync.Map // CLI history IDs currently starting in herdr
	cursorResuming sync.Map // Cursor CLI history IDs currently starting in herdr
	imgDims        imageDimCache

	quotaOnce sync.Once
	quota     *quotaManager
	quotaDir  string // optional override for tests; defaults to sup.dir
	dataDir   string // optional override for tests; defaults to sup.dir / collieDir()
	// engineLookup overrides binary resolution for the header engine switcher
	// (tests inject a deterministic map); nil uses findBin against Server.home.
	engineLookup func(binName string) string
	// onbVersionProbe overrides the best-effort `<bin> --version` probe used by
	// POST /api/super/onboarding/detect (tests inject a deterministic value).
	// Signature is (binName, resolvedPath) -> clipped version line.
	onbVersionProbe func(bin, path string) string
	// onbDesktopProbe overrides the read-only macOS desktop-app bundle probe
	// used by the onboarding checklist (tests inject a deterministic result).
	// Signature is (catalogID, serverHome) -> matching desktop bundle present.
	onbDesktopProbe func(id, home string) bool

	startRetryInterval        time.Duration // optional test override (default 600ms)
	nameTakenDelay            time.Duration // optional test override (default 150ms)
	authWatchInitialDelay     time.Duration // optional test override (default 2.5s)
	authWatchPollInterval     time.Duration // optional test override (default 1.5s)
	customCommandReadyTimeout time.Duration // optional test override (default 60s)
	customCommandPollInterval time.Duration // optional test override (default 250ms)
	remoteTitleWait           time.Duration // optional test override (default 400ms)

	bcastMu  sync.Mutex
	bcast    *stateBroadcaster
	stateRev atomic.Uint64

	superCacheMu sync.Mutex
	superCache   [2]superHTTPCacheSlot

	todayCacheMu  sync.Mutex
	todayCache    map[string]todayHTTPCacheEntry
	todayCacheSeq uint64

	topicsCacheMu  sync.Mutex
	topicsCache    map[topicsHTTPCacheSlot]topicsHTTPCacheEntry
	topicsCacheSeq uint64

	draining        atomic.Bool
	drainMu         sync.Mutex
	drained         bool
	shutdownDone    bool
	lastDrainResult hubDrainResult
	stopRunLoop     func(context.Context) bool
	triggerExit     func()
}

func (s *Server) broadcasterRunning() bool {
	if s == nil {
		return false
	}
	s.bcastMu.Lock()
	bc := s.bcast
	s.bcastMu.Unlock()
	if bc == nil {
		return false
	}
	bc.mu.Lock()
	running := bc.running
	bc.mu.Unlock()
	return running
}

func (s *Server) markStarted(pane string) {
	local, _ := split(pane)
	now := time.Now()
	s.startMu.Lock()
	if s.started == nil {
		s.started = map[string]time.Time{}
	}
	s.started[local] = now
	if pane != local {
		s.started[pane] = now
	}
	delete(s.firstSeen, local)
	if pane != local {
		delete(s.firstSeen, pane)
	}
	if s.panePrompts != nil {
		delete(s.panePrompts, local)
		delete(s.panePrompts, pane)
	}
	if s.paneSessions != nil {
		delete(s.paneSessions, local)
		delete(s.paneSessions, pane)
	}
	if s.observedNames != nil {
		delete(s.observedNames, local)
		delete(s.observedNames, pane)
	}
	if s.customCommandPanes != nil {
		delete(s.customCommandPanes, local)
		delete(s.customCommandPanes, pane)
	}
	if s.paneKinds != nil {
		delete(s.paneKinds, local)
		delete(s.paneKinds, pane)
	}
	s.startMu.Unlock()
	s.stateRev.Add(1)

	// Retire any transcript previously claimed by this pane id (herdr reuses
	// pane ids) while keeping it marked taken so a fast restart won't steal it.
	var retired [][2]string
	claimed.Lock()
	for p, owner := range claimed.m {
		if owner != "" && (owner == pane || owner == local) {
			claimed.m[p] = ""
			if k, sid := pathSessionIDForClaim(p); k != "" && sid != "" {
				retired = append(retired, [2]string{k, sid})
			}
		}
	}
	claimed.Unlock()
	for _, r := range retired {
		s.excludeSession(r[0], r[1])
	}
	forgetAgySession(pane)
	forgetTitlePane(pane)
}

func (s *Server) startedAt(pane string) (time.Time, bool) {
	local, machine := split(pane)
	s.startMu.Lock()
	if t, ok := s.started[pane]; ok {
		s.startMu.Unlock()
		return t, true
	}
	if t, ok := s.started[local]; ok {
		s.startMu.Unlock()
		return t, true
	}
	s.startMu.Unlock()
	// Survive hub restarts: fall back to the durable worker CreatedAt recorded
	// in Super when the in-memory started map was cleared.
	if machine == "" {
		if t, ok := s.sup.localWorkerCreatedAt(pane, local); ok {
			return t, true
		}
	}
	return time.Time{}, false
}

// agentCreatedAt returns a stable creation timestamp for an agent pane: the
// exact time Collie started it when known, the durable active worker creation
// time for local panes when in-memory state was cleared (e.g. hub restart),
// otherwise its first-observed time.
func (s *Server) agentCreatedAt(pane string, fallback time.Time) time.Time {
	local, machine := split(pane)
	s.startMu.Lock()
	if t, ok := s.started[pane]; ok && !t.IsZero() {
		s.startMu.Unlock()
		return t
	}
	if t, ok := s.started[local]; ok && !t.IsZero() {
		s.startMu.Unlock()
		return t
	}
	s.startMu.Unlock()
	if machine == "" {
		if t, ok := s.sup.localWorkerCreatedAt(pane, local); ok {
			return t
		}
	}
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.firstSeen == nil {
		s.firstSeen = map[string]time.Time{}
	}
	if t, ok := s.firstSeen[pane]; ok && !t.IsZero() {
		return t
	}
	s.firstSeen[pane] = fallback
	return fallback
}

func (s *Server) markCustomCommandPane(pane string) {
	if s == nil || pane == "" {
		return
	}
	local, _ := split(pane)
	s.startMu.Lock()
	if s.customCommandPanes == nil {
		s.customCommandPanes = map[string]bool{}
	}
	s.customCommandPanes[pane] = true
	if local != "" && local != pane {
		s.customCommandPanes[local] = true
	}
	s.startMu.Unlock()
	if s.herdr != nil {
		s.herdr.MarkCustomCommand(pane)
	}
}

func (s *Server) isCustomCommandPane(pane string) bool {
	if s == nil || pane == "" {
		return false
	}
	local, _ := split(pane)
	s.startMu.Lock()
	ok := s.customCommandPanes[pane] || (local != "" && s.customCommandPanes[local])
	s.startMu.Unlock()
	return ok
}

func (s *Server) pruneFirstSeen(alive map[string]bool, listed func(machine string) bool) {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	for p := range s.firstSeen {
		if _, m := split(p); !alive[p] && listed(m) {
			delete(s.firstSeen, p)
		}
	}
	for p := range s.customCommandPanes {
		if _, m := split(p); !alive[p] && listed(m) {
			delete(s.customCommandPanes, p)
		}
	}
	for p := range s.paneKinds {
		if _, m := split(p); !alive[p] && listed(m) {
			delete(s.paneKinds, p)
		}
	}
}

func (s *Server) rememberPaneKind(pane, kind string) {
	kind = strings.TrimSpace(kind)
	if pane == "" || kind == "" || strings.EqualFold(kind, "shell") {
		return
	}
	local, _ := split(pane)
	s.startMu.Lock()
	if s.paneKinds == nil {
		s.paneKinds = map[string]string{}
	}
	s.paneKinds[local] = kind
	if pane != local {
		s.paneKinds[pane] = kind
	}
	s.startMu.Unlock()
}

const launchedAgentBootGrace = 2 * time.Minute

func (s *Server) knownLaunchedPane(pane string, now time.Time) (string, string, bool) {
	if s == nil || pane == "" {
		return "", "", false
	}
	local, _ := split(pane)
	s.startMu.Lock()
	kind := s.paneKinds[pane]
	if kind == "" {
		kind = s.paneKinds[local]
	}
	if kind == "" && s.paneSessions != nil {
		if b, ok := s.paneSessions[pane]; ok {
			kind = b.Kind
		} else if b, ok := s.paneSessions[local]; ok {
			kind = b.Kind
		}
	}
	started := s.started[pane]
	if started.IsZero() {
		started = s.started[local]
	}
	s.startMu.Unlock()
	kind = strings.TrimSpace(kind)
	if kind == "" || strings.EqualFold(kind, "shell") {
		return "", "", false
	}
	if s.node || (!started.IsZero() && now.Sub(started) < launchedAgentBootGrace) {
		return kind, "starting", true
	}
	return "", "", false
}

// knownAgentPane reports whether pane belongs to an active managed worker or a
// freshly launched agent pane (even before herdr detects the CLI process).
func (s *Server) knownAgentPane(pane string) (kind, status string, known bool) {
	if s == nil || pane == "" {
		return "", "", false
	}
	local, machine := split(pane)
	if k, st, ok := s.sup.knownWorkerPane(pane, local, machine); ok {
		return k, st, true
	}
	return s.knownLaunchedPane(pane, time.Now())
}

// Agent kinds Collie offers in its launcher, mapped to herdr's --kind values.
// resumeArgs open an agent on an earlier conversation of its own.
func resumeArgs(agent, session string) []string {
	if session == "" {
		return nil
	}
	switch agent {
	case "claude":
		return []string{"--resume", session}
	case "codex":
		return []string{"resume", session}
	case "agy":
		return []string{"--conversation", session}
	case "doubao", "cursor", "pi", "omp", windowsCodexKind:
		return []string{"--resume", session}
	default:
		if pluginIDRe.MatchString(agent) && !pluginReservedID[agent] {
			return []string{"--resume", session}
		}
	}
	return nil
}

var kinds = map[string]string{
	"claude":         "claude",
	"codex":          "codex",
	"antigravity":    "agy",
	"agy":            "agy",
	"doubao":         "doubao",
	"cursor":         "cursor",
	"cursor-agent":   "cursor",
	"pi":             "pi",
	"omp":            "omp",
	"oh-my-pi":       "omp",
	windowsCodexKind: windowsCodexKind,
}

// resolveTranscriptKind maps an engine/worker kind to the canonical transcript
// parser kind ("claude", "codex", "agy", windowsCodexKind, or a bridge/ACP
// kind). Built-in aliases normalize directly; standalone TUI plugins declaring
// a native detect_as ("claude", "codex", "agy") resolve to that native
// transcript parser so findTranscript, collie show, liveness checks, and
// history views share one source of truth without acquiring Super.mu.
func (s *Server) resolveTranscriptKind(kind string) string {
	kind = canonicalSessionKind(normalizeRouterLiveKind(kind))
	if kind == "" {
		return ""
	}
	if kind == "claude" || kind == "codex" || kind == "agy" || kind == windowsCodexKind {
		return kind
	}
	if s != nil {
		if p := s.localStandalonePlugin(kind); p != nil && p.Protocol == "tui" {
			if detectAs := canonicalSessionKind(p.DetectAs); detectAs == "claude" || detectAs == "codex" || detectAs == "agy" {
				return detectAs
			}
		}
	}
	return kind
}

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", s.rootHandler(s.static()))
	mux.HandleFunc("GET /custom.css", s.customCSS)
	for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		mux.Handle(m+" /api/", s.auth(http.NotFoundHandler()))
	}
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)

	api := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.auth(h)) }
	api("GET /api/session", func(w http.ResponseWriter, r *http.Request) {
		if _, _, tok, fromCookie := s.identityWithToken(r); fromCookie && tok != "" {
			s.setTokenCookie(w, r, tok)
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	// Custom assistant nickname + avatar (#t17083, restrained edition).
	api("GET /api/identity", s.getIdentity)
	api("POST /api/identity", s.saveIdentity)
	// Whitelisted cross-device UI appearance & copy preferences.
	api("GET /api/ui-prefs", s.getUIPrefs)
	api("PATCH /api/ui-prefs", s.patchUIPrefs)
	api("GET /api/events", s.streamState)
	s.machineRoutes(mux, func(h http.HandlerFunc) http.Handler { return s.auth(s.routed(h)) })
	s.superRoutes(mux)
	s.peerRoutes(mux)
	s.hubRoutes(mux)
	return securityHeaders(cors(apiGzip(mux)))
}

// machineRoutes are the endpoints about one machine's panes. The hub serves
// them for its own machine and forwards the rest to the right node; a node
// serves them for itself inside the tunnel.
func (s *Server) machineRoutes(mux *http.ServeMux, wrap func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/state", wrap(s.getState))
	mux.Handle("GET /api/dirs", wrap(s.listDirs))
	mux.Handle("GET /api/file", wrap(s.readFile))
	mux.Handle("POST /api/agents", wrap(s.launchAgent))
	mux.Handle("POST /api/agents/{target}/prompt", wrap(s.promptAgent))
	mux.Handle("GET /api/panes/{id}/stream", wrap(s.streamPane))
	mux.Handle("GET /api/panes/{id}/chat", wrap(s.streamChat))
	mux.Handle("GET /api/panes/{id}/earlier", wrap(s.paneEarlier))
	mux.Handle("GET /api/panes/{id}/last", wrap(s.lastMessage))
	mux.Handle("GET /api/panes/{id}/ask", wrap(s.paneAsk))
	mux.Handle("POST /api/panes/{id}/text", wrap(s.sendText))
	mux.Handle("POST /api/panes/{id}/keys", wrap(s.sendKeys))
	mux.Handle("POST /api/workspaces/{id}/close", wrap(s.closeWorkspace))
	mux.Handle("POST /api/uploads", wrap(s.upload))
	mux.Handle("GET /api/titles", wrap(s.getTitles))
	mux.Handle("GET /api/models", wrap(s.listModels))
	mux.Handle("GET /api/agent-plugins", wrap(s.listAgentPlugins))
	mux.Handle("GET /api/quota", wrap(s.getQuota))
	mux.Handle("POST /api/quota/refresh", wrap(s.refreshQuota))
	mux.Handle("POST /api/trust", wrap(s.trustFolder))
	mux.Handle("POST /api/update", wrap(s.selfUpdate))
	mux.Handle("GET /api/transcript", wrap(s.getTranscript))
	mux.Handle("POST /api/seen", wrap(s.seenPane))
	mux.Handle("GET /api/external", wrap(s.listExternal))
	mux.Handle("GET /api/external/{id}/chat", wrap(s.streamExternal))
	mux.Handle("GET /api/external/{id}/snapshot", wrap(s.externalSnapshot))
	mux.Handle("GET /api/external/{id}/earlier", wrap(s.externalEarlier))
	mux.Handle("POST /api/external/{id}/takeover", wrap(s.takeOverExternal))
	mux.Handle("POST /api/external/{id}/send", wrap(s.sendExternal))
	mux.Handle("POST /api/codex/interrupt", wrap(s.interruptCodex))
	mux.Handle("POST /api/external/{id}/reveal", wrap(s.revealExternal))
}

// NodeRoutes is what a node serves to its hub through the tunnel.
func (s *Server) NodeRoutes() http.Handler {
	mux := http.NewServeMux()
	s.machineRoutes(mux, func(h http.HandlerFunc) http.Handler { return h })
	mux.HandleFunc("POST /api/update/relay", s.relayUpdate)
	mux.HandleFunc("POST /api/node/pane-context", s.handleNodePaneContext)
	mux.HandleFunc("POST /api/node/ensure-dir", s.handleNodeEnsureDir)
	mux.HandleFunc("GET /api/node/memory", s.handleNodeMemory)
	return mux
}

// ---------------------------------------------------------------- auth

const cookieName = "collie_token"

// cookieNameForToken derives a hub-instance-scoped cookie name so multiple
// Collie hubs on different ports of the same host never overwrite each other's
// RFC 6265 host-scoped cookie.
func cookieNameForToken(master string) string {
	master = strings.TrimSpace(master)
	if master == "" {
		return cookieName
	}
	sum := sha256.Sum256([]byte("collie-cookie:" + master))
	return cookieName + "_" + hex.EncodeToString(sum[:4])
}

func (s *Server) cookieName() string {
	if s == nil {
		return cookieName
	}
	master := s.token
	if master == "" && s.auths != nil {
		master = s.auths.master
	}
	return cookieNameForToken(master)
}

// pairedDeviceAllowed lists the worker, CLI, and sync APIs available to bare
// machine credentials. Owner controls such as pairing, Hub configuration,
// plugin installation, and live terminals require the Hub owner token or a
// browser session.
func pairedDeviceAllowed(r *http.Request, d *Device) bool {
	if d == nil || d.Kind != "machine" {
		return false
	}
	switch r.Pattern {
	case "GET /api/version", "GET /api/agent-plugins", "POST /api/update",
		"GET /api/quota", "GET /api/models", "GET /api/identity",
		"GET /api/stats/human-inputs",
		"GET /api/ui-prefs", "PATCH /api/ui-prefs",
		"GET /api/memory/export", "POST /api/memory/import",
		"POST /api/super/report", "POST /api/super/reply", "POST /api/super/react",
		"POST /api/super/subscribe", "POST /api/super/stop", "POST /api/super/answer",
		"POST /api/super/spawn", "POST /api/super/send", "POST /api/super/say",
		"GET /api/super/show/{id}", "GET /api/super/list", "GET /api/super/worker/{name}",
		"GET /api/super/pins", "GET " + topicListPath, "GET /api/super/engines",
		"GET /api/super/triggers", "GET /api/super/events", "GET /api/super/search",
		"GET /api/super/earlier", "GET /api/super/notebook",
		"GET /api/super/memory", "GET /api/super/memory/file", "GET /api/super/memory/done", "GET /api/super/memory/search",
		"POST /api/super/memory", "POST /api/super/memory/task-state",
		"GET /api/super/timers", "POST /api/super/timers", "PATCH /api/super/timers/{id}", "POST /api/super/timers/{id}/delete", "POST /api/super/timers/{id}/run",
		"GET /api/super/peers", "POST /api/super/peers/{id}/ping", "POST /api/super/peers/{id}/send",
		"GET /api/super/peers/circles", "POST /api/super/peers/circles/{id}/send",
		"GET /api/super/peer-broadcasts/{broadcast_id}", "POST /api/super/peer-broadcasts/{broadcast_id}/retry",
		"POST /api/super/integrations/feishu/reply", "POST /api/super/integrations/{kind}/comment",
		"POST /api/super/approvals/consume":
		return true
	default:
		return false
	}
}

func (s *Server) isOwnerInteraction(r *http.Request) bool {
	return isOwnerIdentity(s.identity(r))
}

func writeOwnerInteractionRequired(w http.ResponseWriter) {
	w.Header().Set("X-Collie-Auth", "owner_required")
	writeJSON(w, http.StatusForbidden, map[string]any{
		"code": "owner_required", "error": "sign in with the Hub owner token or a paired browser",
	})
}

func (s *Server) auth(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		master, d := s.identity(r)
		if !isOwnerIdentity(master, d) && !pairedDeviceAllowed(r, d) {
			w.Header().Set("X-Collie-Auth", "required")
			writeJSON(w, 401, map[string]any{"error": "unauthorized"})
			return
		}
		if !s.node {
			// Which web app the hub serves: an open page that sees it change offers to reload.
			w.Header().Set("X-Collie-Web", s.webBuild())
		}
		if s.isDraining() && isDrainBlockedRequest(r.Method, r.URL.Path) {
			s.writeDraining(w)
			return
		}
		h.ServeHTTP(w, r)
	})
}

var webBuildOnce struct {
	sync.Once
	v string
}

// webBuild fingerprints the web app's files.
func (s *Server) webBuild() string {
	if s.web == nil {
		return ""
	}
	webBuildOnce.Do(func() {
		h := sha256.New()
		for _, p := range []string{"index.html", "i18n.js", "cache.js", "app.js", "app-panels.js", "app-worker.js", "app-viewer.js", "app.css", "quota.js", "quota.css", "share-card.js", "share-card.css"} {
			b, _ := fs.ReadFile(s.web, p)
			h.Write(b)
		}
		webBuildOnce.v = hex.EncodeToString(h.Sum(nil)[:6])
	})
	return webBuildOnce.v
}

var authFailDelay = 400 * time.Millisecond

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body struct{ Token string }
	json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	tok := strings.TrimSpace(body.Token)
	ok := false
	if tok != "" {
		if s.auths != nil {
			master, d := s.auths.who(tok)
			if master {
				ok = true
			} else if d != nil && d.Kind == "browser" {
				ok = true
				go func() { _ = s.auths.save() }()
			}
		} else {
			a, b := sha256.Sum256([]byte(tok)), sha256.Sum256([]byte(s.token))
			ok = subtle.ConstantTimeCompare(a[:], b[:]) == 1
		}
	}
	if !ok {
		if authFailDelay > 0 {
			time.Sleep(authFailDelay)
		}
		w.Header().Set("X-Collie-Auth", "revoked")
		writeJSON(w, 401, map[string]any{"error": "invalid token"})
		return
	}
	s.setTokenCookie(w, r, tok)
	resp := map[string]any{"ok": true}
	if redir := s.resolveDefaultWebPluginRedirect(r.Context()); redir != "" {
		resp["redirect"] = redir
	}
	writeJSON(w, 200, resp)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	cn := s.cookieName()
	secure := s.requestIsHTTPS(r)
	clearCookie := func(name string) {
		http.SetCookie(w, &http.Cookie{
			Name: name, Value: "", Path: "/", HttpOnly: true,
			SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(0, 0), Secure: secure,
		})
	}
	clearCookie(cn)
	// Clear the legacy unscoped cookie only when it belongs to this hub, so
	// signing out never disturbs an older hub running on another port.
	if cn != cookieName {
		for _, c := range r.Cookies() {
			if c.Name == cookieName && c.Value != "" {
				if m, d := s.whoToken(c.Value); m || d != nil {
					clearCookie(cookieName)
					break
				}
			}
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
