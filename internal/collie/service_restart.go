package collie

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// serviceRestartOptions are the flags for `collie service restart` and its
// top-level thin alias `collie restart`.
type serviceRestartOptions struct {
	Target string // auto | hub | node | all
	DryRun bool
	JSON   bool
}

type serviceRestartAction struct {
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	Manager string   `json:"manager"`
	Status  string   `json:"status"` // restarted | dry_run | skipped | failed
	Method  string   `json:"method,omitempty"`
	Command []string `json:"command,omitempty"`
	Path    string   `json:"path,omitempty"`
	Error   string   `json:"error,omitempty"`
}

type serviceUnmanagedInfo struct {
	Kind   string `json:"kind"`
	Source string `json:"source"` // pidfile | hub.lock
	Path   string `json:"path"`
	PID    int    `json:"pid"`
	Alive  bool   `json:"alive"`
	Addr   string `json:"addr,omitempty"`
}

type serviceRestartReport struct {
	OK          bool                   `json:"ok"`
	DryRun      bool                   `json:"dry_run"`
	Platform    string                 `json:"platform"`
	Manager     string                 `json:"manager"`
	Requested   string                 `json:"requested"`
	Managed     bool                   `json:"managed"`
	GuardActive bool                   `json:"guard_active,omitempty"`
	GuardEnv    string                 `json:"guard_env,omitempty"`
	Services    []serviceRestartAction `json:"services"`
	Unmanaged   []serviceUnmanagedInfo `json:"unmanaged,omitempty"`
	Hint        string                 `json:"hint,omitempty"`
}

// cliRestart is the top-level thin alias `collie restart` that delegates
// directly to `collie service restart`.
func cliRestart(args []string) error {
	return runServiceRestartCLI("restart", args, serviceEnviron(), os.Stdout)
}

func printServiceRestartUsage(cmdName string, out io.Writer) {
	if cmdName == "" {
		cmdName = "service restart"
	}
	aliasNote := "(alias: collie restart)"
	if cmdName == "restart" {
		aliasNote = "(alias for collie service restart)"
	}
	fmt.Fprintf(out, "usage: collie %s [--service auto|hub|node|all] [--dry-run] [--json]   %s\n\n", cmdName, aliasNote)
	fmt.Fprintln(out, "Safely restart managed background collie hub/node services (macOS launchd or")
	fmt.Fprintln(out, "Linux systemd --user) without stopping herdr or running worker sessions.")
	fmt.Fprintln(out, "Refuses live restarts inside a Collie-managed router/worker pane (pass --dry-run to preview).")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Flags:")
	fmt.Fprintln(out, "  --service auto|hub|node|all   target service(s) to restart (default: auto)")
	fmt.Fprintln(out, "  --dry-run                     preview detected services and restart commands without restarting")
	fmt.Fprintln(out, "  --json                        output machine-readable JSON")
}

// detectManagedSessionGuard reports whether env indicates invocation inside a
// Collie-managed router or worker session where restarting background services
// could interrupt the active session or host.
func detectManagedSessionGuard(env []string) (envKey, envVal string, blocked bool) {
	m := envMap(env)
	if v := strings.TrimSpace(m["HERDR_PANE_ID"]); v != "" {
		return "HERDR_PANE_ID", v, true
	}
	for _, k := range []string{"COLLIE_ROUTER", "COLLIE_WORKER"} {
		if v := strings.TrimSpace(m[k]); isTruthyContextMarker(v) {
			return k, v, true
		}
	}
	if v := strings.TrimSpace(m["HERDR_AGENT"]); v != "" && !strings.EqualFold(v, "none") && isTruthyContextMarker(v) {
		return "HERDR_AGENT", v, true
	}
	return "", "", false
}

func isTruthyContextMarker(v string) bool {
	if v == "" {
		return false
	}
	switch strings.ToLower(v) {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

func runServiceRestartCLI(cmdName string, args []string, env []string, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	if len(args) == 1 && isCLIHelpToken(args[0]) {
		printServiceRestartUsage(cmdName, out)
		return nil
	}
	fs := flag.NewFlagSet(cmdName, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	target := fs.String("service", "auto", "target service: auto|hub|node|all")
	dryRun := fs.Bool("dry-run", false, "preview detected services and restart commands without restarting")
	asJSON := fs.Bool("json", false, "output machine-readable JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printServiceRestartUsage(cmdName, out)
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return runServiceRestart(serviceRestartOptions{
		Target: *target,
		DryRun: *dryRun,
		JSON:   *asJSON,
	}, env, out)
}

func serviceDataDirFromEnv(home string, env []string) string {
	m := envMap(env)
	if d := strings.TrimSpace(m["COLLIE_HOME"]); d != "" {
		if abs, err := filepath.Abs(d); err == nil {
			return abs
		}
		return filepath.Clean(d)
	}
	return filepath.Join(home, ".collie")
}

func serviceTargetDisplayName(t serviceTarget, goos string) string {
	if goos == "darwin" {
		return t.Label
	}
	return t.Unit
}

func serviceRestartPrimaryCommand(t serviceTarget, goos string) (method string, cmd []string) {
	if goos == "darwin" {
		return "kickstart", []string{"launchctl", "kickstart", "-k", fmt.Sprintf("gui/%s/%s", serviceUID(), t.Label)}
	}
	return "systemctl", []string{"systemctl", "--user", "restart", t.Unit}
}

func runServiceRestart(opts serviceRestartOptions, env []string, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	sel, err := normalizeServiceSelector(opts.Target)
	if err != nil {
		return err
	}

	guardKey, _, guardBlocked := detectManagedSessionGuard(env)
	if guardBlocked && !opts.DryRun {
		return fmt.Errorf("refusing to restart background collie service from inside a Collie-managed session (%s is set); run `collie restart` directly in a host terminal outside the agent pane, or pass `--dry-run` to preview", guardKey)
	}

	home, err := serviceHomeDir()
	if err != nil {
		return err
	}
	xdgConfig := strings.TrimSpace(envMap(env)["XDG_CONFIG_HOME"])
	candidates, err := buildServiceTargets(sel, home, xdgConfig)
	if err != nil {
		return err
	}

	goos := serviceGOOS
	manager := "none"
	switch goos {
	case "darwin":
		manager = "launchd"
	case "linux":
		manager = "systemd"
	}

	type probedTarget struct {
		target     serviceTarget
		present    bool
		fileExists bool
	}

	probed := make([]probedTarget, 0, len(candidates))
	presentCount := 0
	managerDownCount := 0
	for _, t := range candidates {
		switch goos {
		case "darwin":
			present, fileExists, _, down := probeDarwinLaunchd(t)
			probed = append(probed, probedTarget{target: t, present: present, fileExists: fileExists})
			if present {
				presentCount++
			}
			if down {
				managerDownCount++
			}
		case "linux":
			present, fileExists, _, down := probeLinuxUnit(t)
			probed = append(probed, probedTarget{target: t, present: present, fileExists: fileExists})
			if present {
				presentCount++
			}
			if down {
				managerDownCount++
			}
		default:
			probed = append(probed, probedTarget{target: t, present: false})
			managerDownCount++
		}
	}
	if presentCount == 0 && managerDownCount == len(candidates) {
		manager = "none"
	}

	report := serviceRestartReport{
		OK:          true,
		DryRun:      opts.DryRun,
		Platform:    goos,
		Manager:     manager,
		Requested:   sel,
		Managed:     presentCount > 0,
		GuardActive: guardBlocked,
		GuardEnv:    guardKey,
		Services:    []serviceRestartAction{},
	}

	if presentCount == 0 {
		kinds := make([]string, 0, len(candidates))
		for _, t := range candidates {
			kinds = append(kinds, t.Kind)
		}
		dataDir := serviceDataDirFromEnv(home, env)
		report.Unmanaged = inspectUnmanagedServices(dataDir, kinds)
		report.Hint = buildUnmanagedRestartHint(goos, manager, sel, dataDir, report.Unmanaged, guardKey)
		return emitServiceRestartReport(report, opts.JSON, out)
	}

	var errs []string
	for _, pt := range probed {
		t := pt.target
		name := serviceTargetDisplayName(t, goos)
		if !pt.present {
			if sel == "all" {
				report.Services = append(report.Services, serviceRestartAction{
					Kind:    t.Kind,
					Name:    name,
					Manager: manager,
					Status:  "skipped",
				})
			}
			continue
		}

		method, cmd := serviceRestartPrimaryCommand(t, goos)
		action := serviceRestartAction{
			Kind:    t.Kind,
			Name:    name,
			Manager: manager,
			Method:  method,
			Command: cmd,
		}
		if pt.fileExists {
			if goos == "darwin" {
				action.Path = t.PlistFile
			} else {
				action.Path = t.UnitFile
			}
		}

		if opts.DryRun {
			action.Status = "dry_run"
			report.Services = append(report.Services, action)
			continue
		}

		var rerr error
		if goos == "darwin" {
			var usedMethod string
			usedMethod, rerr = restartDarwinLaunchd(t)
			if usedMethod != "" {
				action.Method = usedMethod
				if usedMethod == "bootout+bootstrap" {
					action.Command = []string{"launchctl", "bootstrap", "gui/" + serviceUID(), t.PlistFile}
				}
			}
		} else {
			rerr = restartLinuxSystemd(t)
		}
		if rerr != nil {
			action.Status = "failed"
			action.Error = rerr.Error()
			report.OK = false
			errs = append(errs, rerr.Error())
		} else {
			action.Status = "restarted"
		}
		report.Services = append(report.Services, action)
	}

	if guardBlocked && opts.DryRun {
		report.Hint = fmt.Sprintf("Live restart is blocked inside a Collie-managed session (%s is set); run `collie restart` from a host terminal outside the pane to apply.", guardKey)
	}

	if writeErr := emitServiceRestartReport(report, opts.JSON, out); writeErr != nil {
		return writeErr
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// inspectUnmanagedServices performs strictly read-only inspection of pidfiles
// (hub.pid / node.pid) and hub.lock inside dataDir. It never signals or kills
// any process.
func inspectUnmanagedServices(dataDir string, kinds []string) []serviceUnmanagedInfo {
	addr := readTrimmedSingleLine(filepath.Join(dataDir, "addr"))
	var out []serviceUnmanagedInfo
	for _, kind := range kinds {
		pidPath := filepath.Join(dataDir, kind+".pid")
		if pid, ok := readPositivePIDFile(pidPath); ok {
			info := serviceUnmanagedInfo{
				Kind:   kind,
				Source: "pidfile",
				Path:   pidPath,
				PID:    pid,
				Alive:  servicePIDAlive(pid),
			}
			if kind == "hub" && addr != "" {
				info.Addr = addr
			}
			out = append(out, info)
			continue
		}
		if kind == "hub" {
			lockPath := filepath.Join(dataDir, hubLockFilename)
			if pid, lockAddr, ok := parseHubLockInfo(readHubLockHolder(lockPath)); ok {
				if lockAddr == "" {
					lockAddr = addr
				}
				out = append(out, serviceUnmanagedInfo{
					Kind:   "hub",
					Source: "hub.lock",
					Path:   lockPath,
					PID:    pid,
					Alive:  servicePIDAlive(pid),
					Addr:   lockAddr,
				})
			}
		}
	}
	return out
}

func readPositivePIDFile(path string) (int, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0, false
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func parseHubLockInfo(meta string) (pid int, addr string, ok bool) {
	for _, tok := range strings.Fields(meta) {
		k, v, hasEq := strings.Cut(tok, "=")
		if !hasEq {
			continue
		}
		switch k {
		case "pid":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				pid = n
			}
		case "addr":
			addr = strings.TrimSpace(v)
		}
	}
	return pid, addr, pid > 0
}

func readTrimmedSingleLine(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
	return strings.TrimSpace(line)
}

func buildUnmanagedRestartHint(goos, manager, sel, dataDir string, unmanaged []serviceUnmanagedInfo, guardKey string) string {
	var parts []string
	scope := "collie background service"
	if sel == "hub" || sel == "node" {
		scope = fmt.Sprintf("collie %s service", sel)
	}
	switch {
	case manager == "launchd":
		parts = append(parts, fmt.Sprintf("No managed launchd %s found.", scope))
	case manager == "systemd":
		parts = append(parts, fmt.Sprintf("No managed systemd --user %s found.", scope))
	case goos == "darwin":
		parts = append(parts, fmt.Sprintf("No managed launchd %s detected (launchctl unavailable or not installed).", scope))
	case goos == "linux":
		parts = append(parts, fmt.Sprintf("No managed systemd --user %s detected (systemd user bus unavailable or unit not installed).", scope))
	default:
		parts = append(parts, fmt.Sprintf("No managed %s detected on %s.", scope, goos))
	}
	if len(unmanaged) > 0 {
		parts = append(parts, "collie restart will not kill unmanaged processes automatically; restart your manual/nohup collie process directly, or install it as a managed background service (herdr and active worker sessions stay untouched).")
	} else {
		parts = append(parts, fmt.Sprintf("No pidfile found under %s either. If collie is running manually in a terminal, restart it there; otherwise install it as a managed background service (launchd / systemd --user).", dataDir))
	}
	if guardKey != "" {
		parts = append(parts, fmt.Sprintf("Note: live restart is also blocked inside this Collie-managed session (%s is set).", guardKey))
	}
	return strings.Join(parts, " ")
}

func emitServiceRestartReport(report serviceRestartReport, asJSON bool, out io.Writer) error {
	if asJSON {
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		return writeCLIJSONLine(out, raw)
	}

	if !report.Managed {
		prefix := ""
		if report.DryRun {
			prefix = "[dry-run] "
		}
		fmt.Fprintf(out, "%s• %s\n", prefix, report.Hint)
		for _, u := range report.Unmanaged {
			state := "not running / stale"
			if u.Alive {
				state = "running"
			}
			addrPart := ""
			if u.Addr != "" {
				addrPart = ", addr " + u.Addr
			}
			fmt.Fprintf(out, "  - %s (%s): %s (pid %d, %s%s)\n", u.Kind, u.Source, u.Path, u.PID, state, addrPart)
		}
		return nil
	}

	for _, svc := range report.Services {
		switch svc.Status {
		case "dry_run":
			fmt.Fprintf(out, "[dry-run] would restart %s (%s): %s\n", svc.Name, svc.Manager, strings.Join(svc.Command, " "))
		case "restarted":
			methodNote := svc.Manager
			if svc.Method == "bootout+bootstrap" {
				methodNote = svc.Manager + " bootout+bootstrap"
			}
			fmt.Fprintf(out, "✓ Restarted %s (%s); herdr and running worker sessions were left untouched.\n", svc.Name, methodNote)
		case "skipped":
			fmt.Fprintf(out, "• Skipped %s (%s): not installed\n", svc.Name, svc.Manager)
		case "failed":
			fmt.Fprintf(out, "✗ Failed to restart %s (%s): %s\n", svc.Name, svc.Manager, svc.Error)
		}
	}
	if report.Hint != "" {
		fmt.Fprintf(out, "• %s\n", report.Hint)
	}
	return nil
}
