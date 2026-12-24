package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	mainSpecialCLICommands = map[string]bool{
		"serve":        true,
		"node":         true,
		"version":      true,
		"_bridge":      true,
		"_herdr-guard": true,
		"help":         true,
	}
	reservedCLISubcommands = map[string]bool{}
)

func init() {
	for k := range cliCommands {
		reservedCLISubcommands[k] = true
	}
	for k := range mainSpecialCLICommands {
		reservedCLISubcommands[k] = true
	}
	for k := range localPluginReserved {
		reservedCLISubcommands[k] = true
	}
}

// isReservedCLISubcommand reports whether name is reserved by a built-in
// Collie command, a special top-level entrypoint, or localPluginReserved.
func isReservedCLISubcommand(name string) bool {
	if name == "" {
		return true
	}
	return reservedCLISubcommands[name]
}

func validatePluginCLICommandSummary(field, summary string, required bool) error {
	if required && summary == "" {
		return fmt.Errorf("%s is required", field)
	}
	if !utf8.ValidString(summary) || utf8.RuneCountInString(summary) > localPluginMaxCLISummaryRunes {
		return fmt.Errorf("invalid %s (max %d characters)", field, localPluginMaxCLISummaryRunes)
	}
	for _, r := range summary {
		if unicode.IsControl(r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return fmt.Errorf("invalid %s (must be single-line without control characters)", field)
		}
	}
	if summary != "" && strings.TrimSpace(summary) == "" {
		return fmt.Errorf("invalid %s (must not be blank)", field)
	}
	return nil
}

func validatePluginCLICommands(cmds []LocalPluginCLICommand) error {
	if len(cmds) > localPluginMaxCLICommands {
		return fmt.Errorf("cli_commands has too many entries (max %d)", localPluginMaxCLICommands)
	}
	seen := make(map[string]bool, len(cmds))
	for i := range cmds {
		c := &cmds[i]
		field := fmt.Sprintf("cli_commands[%d]", i)
		if !localPluginCLICommandNameRe.MatchString(c.Name) {
			return fmt.Errorf("invalid %s.name %q (must match ^[a-z][a-z0-9-]{1,23}$)", field, c.Name)
		}
		if seen[c.Name] {
			return fmt.Errorf("duplicate %s.name %q", field, c.Name)
		}
		seen[c.Name] = true
		if isReservedCLISubcommand(c.Name) {
			return fmt.Errorf("%s.name %q is reserved by a built-in command", field, c.Name)
		}
		if err := validatePluginCLICommandSummary(field+".summary", c.Summary, true); err != nil {
			return err
		}
		if err := validatePluginCLICommandSummary(field+".summary_zh", c.SummaryZH, false); err != nil {
			return err
		}
		if len(c.Cmd) == 0 {
			return fmt.Errorf("%s.cmd is required", field)
		}
		if err := validateCmdArgv(field+".cmd", c.Cmd); err != nil {
			return err
		}
		if c.TimeoutSec != 0 && (c.TimeoutSec < localPluginMinCLITimeoutSec || c.TimeoutSec > localPluginMaxCLITimeoutSec) {
			return fmt.Errorf("invalid %s.timeout_sec %d (must be between %d and %d)", field, c.TimeoutSec, localPluginMinCLITimeoutSec, localPluginMaxCLITimeoutSec)
		}
	}
	return nil
}

type discoveredPluginCLICommand struct {
	pluginID    string
	dir         string
	resolvedDir string
	manifest    LocalPluginManifest
	spec        LocalPluginCLICommand
}

type pluginCLICommandConflict struct {
	Name             string
	WinnerPluginID   string
	ShadowedPluginID string
}

// discoverPluginCLICommands scans <collieDir>/plugins/*/plugin.json locally
// without contacting the Hub. Disabled plugins and manifests with permission
// or validation errors are skipped. When multiple enabled plugins declare the
// same command name, the lexicographically smaller plugin ID wins and a
// conflict entry is returned.
func discoverPluginCLICommands(collieDir, home string) ([]discoveredPluginCLICommand, []pluginCLICommandConflict) {
	if strings.TrimSpace(collieDir) == "" {
		return nil, nil
	}
	root := filepath.Join(collieDir, "plugins")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	byName := map[string]discoveredPluginCLICommand{}
	var conflicts []pluginCLICommandConflict

	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		entryPath := filepath.Join(root, name)
		lfi, err := os.Lstat(entryPath)
		if err != nil {
			continue
		}
		resolved := entryPath
		if lfi.Mode()&os.ModeSymlink != 0 {
			r, err := filepath.EvalSymlinks(entryPath)
			if err != nil {
				continue
			}
			resolved = r
		}
		fi, err := os.Stat(resolved)
		if err != nil || !fi.IsDir() {
			continue
		}
		if err := validateLocalPluginID(name); err != nil {
			continue
		}
		mfPath := filepath.Join(resolved, "plugin.json")
		mf, permErr, err := loadLocalPluginManifestFile(mfPath, name)
		if err != nil || permErr != "" {
			continue
		}
		if readLocalPluginMeta(resolved).Disabled {
			continue
		}
		for _, spec := range mf.CLICommands {
			if isReservedCLISubcommand(spec.Name) {
				continue
			}
			if prev, exists := byName[spec.Name]; exists {
				conflicts = append(conflicts, pluginCLICommandConflict{
					Name:             spec.Name,
					WinnerPluginID:   prev.pluginID,
					ShadowedPluginID: mf.ID,
				})
				continue
			}
			byName[spec.Name] = discoveredPluginCLICommand{
				pluginID:    mf.ID,
				dir:         entryPath,
				resolvedDir: resolved,
				manifest:    mf,
				spec:        spec,
			}
		}
	}

	cmds := make([]discoveredPluginCLICommand, 0, len(byName))
	for _, c := range byName {
		cmds = append(cmds, c)
	}
	sort.Slice(cmds, func(i, j int) bool { return cmds[i].spec.Name < cmds[j].spec.Name })
	sort.Slice(conflicts, func(i, j int) bool {
		if conflicts[i].Name != conflicts[j].Name {
			return conflicts[i].Name < conflicts[j].Name
		}
		return conflicts[i].ShadowedPluginID < conflicts[j].ShadowedPluginID
	})
	return cmds, conflicts
}

func detectCLILang() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			if strings.HasPrefix(strings.ToLower(v), "zh") {
				return "zh"
			}
			return "en"
		}
	}
	return "en"
}

func pluginCLICommandSummary(spec LocalPluginCLICommand, lang string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") && strings.TrimSpace(spec.SummaryZH) != "" {
		return strings.TrimSpace(spec.SummaryZH)
	}
	return strings.TrimSpace(spec.Summary)
}

func formatUsageWithPluginCommands(baseHeader, collieDir, home, lang string, warnOut io.Writer) string {
	cmds, conflicts := discoverPluginCLICommands(collieDir, home)
	if warnOut != nil {
		for _, cf := range conflicts {
			fmt.Fprintf(warnOut, "collie: warning: plugin CLI subcommand %q from %q conflicts with %q (using %q)\n",
				cf.Name, cf.ShadowedPluginID, cf.WinnerPluginID, cf.WinnerPluginID)
		}
	}
	if len(cmds) == 0 {
		return baseHeader
	}
	var b strings.Builder
	trimmed := strings.TrimRight(baseHeader, "\n")
	b.WriteString(trimmed)
	b.WriteString("\n\nPlugin commands:\n")
	maxName := 0
	for _, c := range cmds {
		if len(c.spec.Name) > maxName {
			maxName = len(c.spec.Name)
		}
	}
	for _, c := range cmds {
		summary := pluginCLICommandSummary(c.spec, lang)
		pad := strings.Repeat(" ", maxName-len(c.spec.Name)+2)
		fmt.Fprintf(&b, "  collie %s%s%s\n", c.spec.Name, pad, summary)
	}
	b.WriteString("\n")
	return b.String()
}

// resolveOfflineHubURL best-effort resolves the Hub URL from local state
// without requiring Hub to be online or authenticating.
func resolveOfflineHubURL(collieDir string) string {
	if strings.TrimSpace(collieDir) == "" {
		return ""
	}
	if raw, err := os.ReadFile(filepath.Join(collieDir, "node.json")); err == nil {
		var nc struct {
			Hub string `json:"hub"`
		}
		if json.Unmarshal(raw, &nc) == nil && strings.TrimSpace(nc.Hub) != "" {
			return normalizeBaseURL(nc.Hub)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(collieDir, "addr")); err == nil {
		if addr := strings.TrimSpace(string(raw)); addr != "" {
			return normalizeBaseURL(addr)
		}
	}
	return ""
}

type pluginCLIDispatchOptions struct {
	CollieDir       string
	Home            string
	BaseEnv         []string
	Stdin           io.Reader
	Stdout          io.Writer
	Stderr          io.Writer
	TimeoutOverride time.Duration
}

func envLookup(env []string, key string) string {
	prefix := key + "="
	val := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			val = kv[len(prefix):]
		}
	}
	return val
}

func buildPluginCLIEnv(baseEnv []string, pluginID, pluginDir, cfgPath, collieDir, hubURL string) []string {
	cleanBase := sanitizePluginBaseEnv(baseEnv)
	meta := map[string]string{
		"COLLIE_PLUGIN_ID":   pluginID,
		"COLLIE_PLUGIN_DIR":  pluginDir,
		"COLLIE_CONFIG_FILE": cfgPath,
		"COLLIE_DIR":         collieDir,
	}
	if hubURL != "" {
		meta["COLLIE_HUB_URL"] = hubURL
	}
	if paneID := strings.TrimSpace(envLookup(baseEnv, "HERDR_PANE_ID")); paneID != "" {
		meta["HERDR_PANE_ID"] = paneID
	}
	return mergePluginEnv(cleanBase, meta)
}

func executePluginCLICommand(ctx context.Context, entry discoveredPluginCLICommand, args []string, opts pluginCLIDispatchOptions) int {
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	baseEnv := opts.BaseEnv
	if baseEnv == nil {
		baseEnv = os.Environ()
	}

	home := opts.Home
	if home == "" {
		home = inferHomeForCollieDir(opts.CollieDir)
	}
	mgr := newLocalPluginManager(opts.CollieDir, home, nil, nil, nil)
	it := &discoveredLocalPlugin{
		id:          entry.pluginID,
		dir:         entry.dir,
		resolvedDir: entry.resolvedDir,
		manifest:    entry.manifest,
	}
	cfgPath, err := mgr.resolveConfigPath(it)
	if err != nil {
		fmt.Fprintf(stderr, "collie %s: %v\n", entry.spec.Name, err)
		return 1
	}
	argv, err := mgr.expandArgv(entry.spec.Cmd, entry.resolvedDir, cfgPath, nil)
	if err != nil {
		fmt.Fprintf(stderr, "collie %s: %v\n", entry.spec.Name, err)
		return 1
	}
	exe := argv[0]
	if !strings.Contains(exe, string(os.PathSeparator)) {
		if found := findBin(exe, home); found != "" {
			exe = found
		}
	}

	fullArgs := make([]string, 0, len(argv)-1+len(args))
	fullArgs = append(fullArgs, argv[1:]...)
	fullArgs = append(fullArgs, args...)

	timeout := entry.spec.effectiveTimeout()
	if opts.TimeoutOverride > 0 {
		timeout = opts.TimeoutOverride
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(tctx, exe, fullArgs...)
	configureCLIProcGroup(cmd)
	cmd.WaitDelay = 500 * time.Millisecond
	cmd.Env = buildPluginCLIEnv(baseEnv, entry.pluginID, entry.resolvedDir, cfgPath, opts.CollieDir, resolveOfflineHubURL(opts.CollieDir))
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if entry.spec.allowsStdin() {
		if opts.Stdin != nil {
			cmd.Stdin = opts.Stdin
		} else {
			cmd.Stdin = os.Stdin
		}
	}

	runErr := cmd.Run()
	if runErr == nil {
		return 0
	}
	if errors.Is(tctx.Err(), context.DeadlineExceeded) {
		fmt.Fprintf(stderr, "collie %s: command timed out after %s\n", entry.spec.Name, timeout)
		return localPluginCLITimeoutExitCode
	}
	var ee *exec.ExitError
	if errors.As(runErr, &ee) {
		code := ee.ExitCode()
		if code < 0 {
			return 1
		}
		return code
	}
	fmt.Fprintf(stderr, "collie %s: %v\n", entry.spec.Name, runErr)
	return 1
}

// dispatchPluginCLICommand looks up name among enabled local plugins'
// cli_commands and executes it if found. Built-in and reserved command names
// are never dispatched to plugins.
func dispatchPluginCLICommand(ctx context.Context, name string, args []string, opts pluginCLIDispatchOptions) (bool, int) {
	if name == "" || strings.HasPrefix(name, "-") || isReservedCLISubcommand(name) {
		return false, 0
	}
	dir := opts.CollieDir
	if dir == "" {
		dir = collieDir()
		opts.CollieDir = dir
	}
	home := opts.Home
	if home == "" {
		home = inferHomeForCollieDir(dir)
		opts.Home = home
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	cmds, conflicts := discoverPluginCLICommands(dir, home)
	for _, cf := range conflicts {
		if cf.Name == name {
			fmt.Fprintf(stderr, "collie: warning: plugin CLI subcommand %q from %q conflicts with %q (using %q)\n",
				cf.Name, cf.ShadowedPluginID, cf.WinnerPluginID, cf.WinnerPluginID)
		}
	}
	for _, entry := range cmds {
		if entry.spec.Name == name {
			return true, executePluginCLICommand(ctx, entry, args, opts)
		}
	}
	return false, 0
}
