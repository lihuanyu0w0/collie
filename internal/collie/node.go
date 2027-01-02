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
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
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
type nodeConfig struct {
	Hub     string   `json:"hub"`
	HubURLs []string `json:"hub_urls,omitempty"`
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Token   string   `json:"token"`
	UIToken string   `json:"ui_token,omitempty"` // browser session token for the loopback local UI SSO
}

func nodeConfigPath() string    { return filepath.Join(collieDir(), "node.json") }
func nodeActiveHubPath() string { return filepath.Join(collieDir(), "node-hub") }

// normalizeHubURLs splits comma-separated entries, normalizes each URL, and
// deduplicates while preserving first-seen order.
func normalizeHubURLs(raw ...string) []string {
	var out []string
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			if u := normalizeBaseURL(part); u != "" && !seen[u] {
				seen[u] = true
				out = append(out, u)
			}
		}
	}
	return out
}

func validateHubURLs(urls []string) error {
	for _, u := range urls {
		if _, _, err := hubDialAddr(u); err != nil {
			return err
		}
	}
	return nil
}

func (c nodeConfig) candidateHubURLs(extra ...string) []string {
	return normalizeHubURLs(append(append([]string{c.Hub}, c.HubURLs...), extra...)...)
}

func saveNodeConfig(cfg nodeConfig) error {
	if urls := cfg.candidateHubURLs(); len(urls) > 0 {
		cfg.Hub = urls[0]
		if len(urls) > 1 {
			cfg.HubURLs = urls
		} else {
			cfg.HubURLs = nil
		}
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(nodeConfigPath(), b, 0o600)
}

func writeActiveNodeHub(path, hubURL string) {
	if u := normalizeBaseURL(hubURL); path != "" && u != "" {
		_ = writeFileAtomic(path, []byte(u+"\n"), 0o600)
	}
}

func activeNodeHubURL(cfg nodeConfig) string {
	urls := cfg.candidateHubURLs()
	if b, err := os.ReadFile(nodeActiveHubPath()); err == nil {
		if active := normalizeBaseURL(string(b)); active != "" && slices.Contains(urls, active) {
			return active
		}
	}
	if len(urls) > 0 {
		return urls[0]
	}
	return normalizeBaseURL(cfg.Hub)
}

func applyNodeHubOverride(cfg nodeConfig, cliHubs, cliExtras []string) nodeConfig {
	urls := normalizeHubURLs(append(append([]string(nil), cliHubs...), cliExtras...)...)
	if len(urls) == 0 {
		return cfg
	}
	cfg.Hub = urls[0]
	if len(urls) > 1 {
		cfg.HubURLs = urls
	} else {
		cfg.HubURLs = nil
	}
	return cfg
}

func nodeLoopConfigReloader(base nodeConfig, cliHubs, cliExtras []string, load func() (nodeConfig, bool)) func() (nodeConfig, bool) {
	if len(cliHubs) == 0 {
		return load
	}
	return func() (nodeConfig, bool) {
		fresh := base
		if load != nil {
			if reloaded, ok := load(); ok {
				fresh = reloaded
			}
		}
		return applyNodeHubOverride(fresh, cliHubs, cliExtras), true
	}
}

func addNodeHubURLs(raw ...string) (nodeConfig, error) {
	cfg, ok := loadNodeConfig()
	if !ok {
		return nodeConfig{}, errors.New("node is not paired yet; run `collie node --hub <addr> --code <code>` first")
	}
	added := normalizeHubURLs(raw...)
	if len(added) == 0 {
		return nodeConfig{}, errors.New("at least one hub URL is required")
	}
	if err := validateHubURLs(added); err != nil {
		return nodeConfig{}, err
	}
	cfg.HubURLs = cfg.candidateHubURLs(added...)
	cfg.Hub = cfg.HubURLs[0]
	return cfg, saveNodeConfig(cfg)
}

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
	if err != nil || json.Unmarshal(b, &c) != nil || c.Token == "" {
		return c, false
	}
	urls := c.candidateHubURLs()
	if len(urls) == 0 {
		return c, false
	}
	c.Hub = urls[0]
	if len(c.HubURLs) > 0 {
		c.HubURLs = urls
	}
	return c, true
}

func runNode(args []string) {
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	host = strings.TrimSuffix(host, ".local")
	fs := flag.NewFlagSet("node", flag.ExitOnError)
	hub := fs.String("hub", "", "hub address, e.g. http://10.0.0.5:7788 (comma-separated for fallback URLs)")
	var addHubs flagList
	fs.Var(&addHubs, "add-hub", "append backup hub URL(s) to node.json (standalone or with --code)")
	code := fs.String("code", "", "pairing code shown by the hub (first time only)")
	name := fs.String("name", host, "how this computer is shown on the hub")
	pairOnly := fs.Bool("pair-only", false, "join the hub and exit (a service runs `collie node` afterwards)")
	ui := fs.String("ui", envOr("COLLIE_UI", defaultLocalUI), "serve the hub's web UI on this computer at this address (off: don't)")
	sock := fs.String("socket", envOr("HERDR_SOCKET_PATH", filepath.Join(home, ".config/herdr/herdr.sock")), "herdr API socket")
	isolated := fs.Bool("isolated", envTruthy(os.Getenv(collieIsolatedEnv)), "run in isolated/ephemeral mode (bind auto-started herdr lifecycle to this node and default socket inside COLLIE_HOME)")
	exitWithParent := fs.Bool("exit-with-parent", envTruthy(os.Getenv(collieExitWithParentEnv)), "shut down automatically when the parent process exits")
	parentPID := fs.Int("parent-pid", envInt(collieParentPIDEnv, 0), "shut down automatically when this parent PID exits")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: collie node --hub <address> [--add-hub <backup>] --code <pairing code>   (first time)\n       collie node --add-hub <address>                                         (append hub_urls)\n       collie node                                                             (afterwards)\n\n")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	dir := collieDir()
	sockFlagExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "socket" {
			sockFlagExplicit = true
		}
	})
	*sock = resolveIsolatedSocket(dir, *isolated, sockFlagExplicit, *sock)
	if *isolated {
		_ = os.Setenv("HERDR_SOCKET_PATH", *sock)
		applyIsolatedTmuxEnv(dir)
	}
	os.MkdirAll(dir, 0o700)
	ensureDarwinDaemonWorkdir(home, dir, "com.collie.node", *isolated)

	if len(addHubs) > 0 && *code == "" && strings.TrimSpace(*hub) == "" {
		updated, err := addNodeHubURLs(addHubs...)
		if err != nil {
			fmt.Fprintln(os.Stderr, "collie node:", err)
			os.Exit(1)
		}
		fmt.Printf("updated hub_urls: %s\n", strings.Join(updated.candidateHubURLs(), ", "))
		return
	}

	cfg, ok := loadNodeConfig()
	cliHubs := normalizeHubURLs(*hub)
	cliExtras := normalizeHubURLs(addHubs...)
	if err := validateHubURLs(append(append([]string(nil), cliHubs...), cliExtras...)); err != nil {
		fmt.Fprintln(os.Stderr, "collie node:", err)
		os.Exit(2)
	}
	if *code != "" {
		primary := cfg.Hub
		if len(cliHubs) > 0 {
			primary = cliHubs[0]
			cliExtras = append(cliHubs[1:], cliExtras...)
		}
		if primary == "" {
			fs.Usage()
			os.Exit(2)
		}
		var err error
		if cfg, err = pairNode(primary, *code, *name, cliExtras...); err != nil {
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
	} else if len(cliHubs) > 0 {
		cfg = applyNodeHubOverride(cfg, cliHubs, cliExtras)
	}

	// Without --name, keep the name chosen when this computer joined.
	named := false
	fs.Visit(func(f *flag.Flag) { named = named || f.Name == "name" })
	if !named && cfg.Name != "" {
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
	activeHubPath := nodeActiveHubPath()
	var runtimeHubs, runtimeExtras []string
	if *code == "" && len(cliHubs) > 0 {
		runtimeHubs, runtimeExtras = cliHubs, cliExtras
	}
	err = runNodeLoop(ctx, nodeLoopOptions{
		cfg:          cfg,
		reloadConfig: nodeLoopConfigReloader(cfg, runtimeHubs, runtimeExtras, loadNodeConfig),
		onConnected: func(activeHub string) {
			writeActiveNodeHub(activeHubPath, activeHub)
			setNodeLocalUIHub(activeHub)
		},
		dialSession: func(ctx context.Context, hubURL string, c nodeConfig, onConnected func(string)) error {
			c.Hub = hubURL
			return nodeSession(ctx, c, *name, home, bin, srv.herdr, api, onConnected)
		},
	})
	if errors.Is(err, errRevoked) {
		_ = nodeLock.Close()
		fmt.Fprintln(os.Stderr, "hub rejected this node token (device may have been removed). Re-pair with: collie node --hub", cfg.Hub, "--code <new-code>")
		os.Exit(1)
	}
}

type nodeLoopOptions struct {
	cfg            nodeConfig
	reloadConfig   func() (nodeConfig, bool)
	dialSession    func(ctx context.Context, hubURL string, cfg nodeConfig, onConnected func(string)) error
	onConnected    func(hubURL string)
	initialBackoff time.Duration
	maxBackoff     time.Duration
	resetAfter     time.Duration
}

func runNodeLoop(ctx context.Context, opts nodeLoopOptions) error {
	initBO := opts.initialBackoff
	if initBO <= 0 {
		initBO = time.Second
	}
	maxBO := opts.maxBackoff
	if maxBO <= 0 {
		maxBO = 30 * time.Second
	}
	resetAfter := opts.resetAfter
	if resetAfter <= 0 {
		resetAfter = time.Minute
	}
	backoff, lastHub, advanceNext := initBO, "", false
	for ctx.Err() == nil {
		cfg := opts.cfg
		if opts.reloadConfig != nil {
			if fresh, ok := opts.reloadConfig(); ok {
				cfg = fresh
			}
		}
		urls := cfg.candidateHubURLs()
		if len(urls) == 0 {
			return errors.New("no hub URLs configured")
		}
		startIdx := 0
		if advanceNext && lastHub != "" {
			if i := slices.Index(urls, lastHub); i >= 0 {
				startIdx = (i + 1) % len(urls)
			}
		}
		connected, revokedCount := false, 0
		var connectedAt time.Time
		var lastErr error
		for step := 0; step < len(urls) && ctx.Err() == nil; step++ {
			target := urls[(startIdx+step)%len(urls)]
			attemptOK := false
			err := opts.dialSession(ctx, target, cfg, func(active string) {
				attemptOK, connectedAt, lastHub = true, time.Now(), active
				if opts.onConnected != nil {
					opts.onConnected(active)
				}
			})
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = err
			if attemptOK {
				connected, advanceNext = true, true
				break
			}
			if errors.Is(err, errRevoked) {
				revokedCount++
			}
			if len(urls) > 1 {
				log.Printf("hub candidate %s unavailable: %v", target, err)
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !connected && revokedCount == len(urls) {
			return errRevoked
		}
		if connected && !connectedAt.IsZero() && time.Since(connectedAt) > resetAfter {
			backoff = initBO
		} else if !connected {
			advanceNext = false
		}
		log.Printf("hub disconnected: %v; retrying in %s", lastErr, backoff)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBO)
	}
	return ctx.Err()
}

func pairNode(hub, code, name string, extraHubURLs ...string) (nodeConfig, error) {
	hub = normalizeBaseURL(hub)
	body, _ := json.Marshal(map[string]string{"code": code, "kind": "machine", "name": name, "os": runtime.GOOS + "/" + runtime.GOARCH})
	// Dial the hub directly, as nodeSession does: a sandbox's http_proxy
	// usually can't reach a hub on the private network and answers 502.
	direct := newHubHTTPClient(30 * time.Second)
	resp, err := direct.Post(hub+"/api/pair", "application/json", bytes.NewReader(body))
	if err != nil {
		return nodeConfig{}, fmt.Errorf("连不上 hub %s：%v", hub, err)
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
		return nodeConfig{}, errors.New(out.Error)
	}
	urls := normalizeHubURLs(append([]string{hub}, extraHubURLs...)...)
	cfg := nodeConfig{Hub: hub, ID: out.ID, Name: name, Token: out.Token}
	if len(urls) > 1 {
		cfg.HubURLs = urls
	}
	if err := saveNodeConfig(cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

var (
	errRevoked           = errors.New("revoked")
	nodeDialTimeout      = 10 * time.Second
	nodeHandshakeTimeout = 15 * time.Second
)

func hubDialAddr(rawHub string) (*url.URL, string, error) {
	norm := normalizeBaseURL(rawHub)
	u, err := url.Parse(norm)
	if err != nil {
		return nil, "", err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, "", fmt.Errorf("invalid hub address %q: scheme must be http or https", rawHub)
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, "", fmt.Errorf("invalid hub address: %q", rawHub)
	}
	if u.User != nil {
		return nil, "", fmt.Errorf("invalid hub address %q: userinfo is not allowed", rawHub)
	}
	if u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.Contains(norm, "#") {
		return nil, "", fmt.Errorf("invalid hub address %q: query and fragment are not allowed", rawHub)
	}
	u.Scheme = scheme
	addr := u.Host
	if u.Port() == "" {
		port := "80"
		if scheme == "https" {
			port = "443"
		}
		addr = net.JoinHostPort(u.Hostname(), port)
	}
	return u, addr, nil
}

func nodeSession(ctx context.Context, cfg nodeConfig, name, home, bin string, herdr *Herdr, api http.Handler, onConnected func(string)) error {
	hubBase := normalizeBaseURL(cfg.Hub)
	u, addr, err := hubDialAddr(hubBase)
	if err != nil {
		return err
	}
	d := net.Dialer{Timeout: nodeDialTimeout, KeepAlive: 30 * time.Second}
	var conn net.Conn
	if u.Scheme == "https" {
		td := tls.Dialer{NetDialer: &d, Config: &tls.Config{ServerName: u.Hostname()}}
		conn, err = td.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	req, err := http.NewRequest("GET", hubBase+"/api/node/connect", nil)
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
	if nodeUI != "" {
		req.Header.Set("X-Collie-UI", nodeUI)
	}
	conn.SetDeadline(time.Now().Add(nodeHandshakeTimeout))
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
	if resp.StatusCode == 401 {
		conn.Close()
		return errRevoked
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		conn.Close()
		return fmt.Errorf("hub answered %s", resp.Status)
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
	if onConnected != nil {
		onConnected(hubBase)
	}
	log.Printf("connected to hub %s (node: %s)", hubBase, name)

	ln := &chanListener{ch: make(chan net.Conn), done: make(chan struct{}), addr: conn.LocalAddr()}
	hs := &http.Server{Handler: api, ReadHeaderTimeout: 10 * time.Second}
	go hs.Serve(ln)
	defer hs.Close()
	go func() { <-ctx.Done(); sess.Close() }()

	for {
		st, err := sess.Accept()
		if err != nil {
			ln.Close()
			return err
		}
		go func(st net.Conn) {
			kind, err := readLine(st)
			if err != nil {
				st.Close()
				return
			}
			switch kind {
			case "herdr":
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
