package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeTestCLIPlugin(t *testing.T, pluginsRoot, id string, mf LocalPluginManifest, scripts map[string]string, disabled bool) string {
	t.Helper()
	dir := filepath.Join(pluginsRoot, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir plugin %s: %v", id, err)
	}
	if mf.SchemaVersion == 0 {
		mf.SchemaVersion = 2
	}
	if mf.ID == "" {
		mf.ID = id
	}
	if mf.Name == "" {
		mf.Name = id
	}
	if mf.Description == "" {
		mf.Description = "Test plugin " + id
	}
	if mf.Kind == "" {
		mf.Kind = "service"
	}
	if mf.Version == "" {
		mf.Version = "1.0.0"
	}
	raw, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest %s: %v", id, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), raw, 0o600); err != nil {
		t.Fatalf("write plugin.json %s: %v", id, err)
	}
	for rel, content := range scripts {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir script %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte(content), 0o700); err != nil {
			t.Fatalf("write script %s: %v", p, err)
		}
	}
	if disabled {
		if err := writeLocalPluginMeta(dir, LocalPluginMeta{Disabled: true}); err != nil {
			t.Fatalf("write .meta.json %s: %v", id, err)
		}
	}
	return dir
}

func TestValidatePluginCLICommands(t *testing.T) {
	t.Parallel()

	baseManifest := func(cmds []LocalPluginCLICommand) LocalPluginManifest {
		return LocalPluginManifest{
			SchemaVersion: 2,
			ID:            "demo-tool",
			Name:          "Demo Tool",
			Description:   "Provides demo CLI commands",
			Kind:          "service",
			Version:       "1.0.0",
			CLICommands:   cmds,
		}
	}

	t.Run("valid manifest with up to 4 commands", func(t *testing.T) {
		mf := baseManifest([]LocalPluginCLICommand{
			{Name: "alpha", Summary: "Run alpha", SummaryZH: "运行 alpha", Cmd: []string{"${PLUGIN_DIR}/bin/alpha"}, TimeoutSec: 10, Stdin: boolPtr(true)},
			{Name: "beta-2", Summary: "Run beta", Cmd: []string{"${PLUGIN_DIR}/bin/beta"}, TimeoutSec: 60, Stdin: boolPtr(false)},
			{Name: "gamma", Summary: "Run gamma", Cmd: []string{"${PLUGIN_DIR}/bin/gamma"}},
			{Name: "delta-cli", Summary: "Run delta", Cmd: []string{"${PLUGIN_DIR}/bin/delta"}, TimeoutSec: 1},
		})
		if err := validateLocalPluginManifest(&mf, "demo-tool"); err != nil {
			t.Fatalf("expected valid manifest, got: %v", err)
		}
	})

	t.Run("backward compatible without cli_commands", func(t *testing.T) {
		mf := baseManifest(nil)
		if err := validateLocalPluginManifest(&mf, "demo-tool"); err != nil {
			t.Fatalf("expected valid manifest without cli_commands, got: %v", err)
		}
	})

	badCases := []struct {
		name string
		cmds []LocalPluginCLICommand
		want string
	}{
		{
			name: "too many entries",
			cmds: []LocalPluginCLICommand{
				{Name: "c1", Summary: "s", Cmd: []string{"echo"}},
				{Name: "c2", Summary: "s", Cmd: []string{"echo"}},
				{Name: "c3", Summary: "s", Cmd: []string{"echo"}},
				{Name: "c4", Summary: "s", Cmd: []string{"echo"}},
				{Name: "c5", Summary: "s", Cmd: []string{"echo"}},
			},
			want: "too many entries",
		},
		{
			name: "invalid single-char name",
			cmds: []LocalPluginCLICommand{{Name: "a", Summary: "s", Cmd: []string{"echo"}}},
			want: "invalid cli_commands[0].name",
		},
		{
			name: "invalid uppercase name",
			cmds: []LocalPluginCLICommand{{Name: "MyCmd", Summary: "s", Cmd: []string{"echo"}}},
			want: "invalid cli_commands[0].name",
		},
		{
			name: "invalid underscore name",
			cmds: []LocalPluginCLICommand{{Name: "my_cmd", Summary: "s", Cmd: []string{"echo"}}},
			want: "invalid cli_commands[0].name",
		},
		{
			name: "name too long",
			cmds: []LocalPluginCLICommand{{Name: "abcdefghijklmnopqrstuvwxyz", Summary: "s", Cmd: []string{"echo"}}},
			want: "invalid cli_commands[0].name",
		},
		{
			name: "duplicate name in same plugin",
			cmds: []LocalPluginCLICommand{
				{Name: "dup-cmd", Summary: "s1", Cmd: []string{"echo"}},
				{Name: "dup-cmd", Summary: "s2", Cmd: []string{"echo"}},
			},
			want: "duplicate cli_commands[1].name",
		},
		{
			name: "missing summary",
			cmds: []LocalPluginCLICommand{{Name: "mytool", Summary: "", Cmd: []string{"echo"}}},
			want: "summary is required",
		},
		{
			name: "multiline summary",
			cmds: []LocalPluginCLICommand{{Name: "mytool", Summary: "line1\nline2", Cmd: []string{"echo"}}},
			want: "must be single-line",
		},
		{
			name: "summary exceeds 80 runes",
			cmds: []LocalPluginCLICommand{{Name: "mytool", Summary: strings.Repeat("x", 81), Cmd: []string{"echo"}}},
			want: "max 80 characters",
		},
		{
			name: "summary_zh control char",
			cmds: []LocalPluginCLICommand{{Name: "mytool", Summary: "ok", SummaryZH: "bad\tzh", Cmd: []string{"echo"}}},
			want: "summary_zh",
		},
		{
			name: "empty cmd",
			cmds: []LocalPluginCLICommand{{Name: "mytool", Summary: "ok", Cmd: nil}},
			want: "cmd is required",
		},
		{
			name: "shell metacharacter in cmd[0]",
			cmds: []LocalPluginCLICommand{{Name: "mytool", Summary: "ok", Cmd: []string{"sh -c echo"}}},
			want: "forbidden shell characters",
		},
		{
			name: "negative timeout_sec",
			cmds: []LocalPluginCLICommand{{Name: "mytool", Summary: "ok", Cmd: []string{"echo"}, TimeoutSec: -1}},
			want: "timeout_sec",
		},
		{
			name: "timeout_sec exceeds 60",
			cmds: []LocalPluginCLICommand{{Name: "mytool", Summary: "ok", Cmd: []string{"echo"}, TimeoutSec: 61}},
			want: "timeout_sec",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			mf := baseManifest(tc.cmds)
			err := validateLocalPluginManifest(&mf, "demo-tool")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got: %v", tc.want, err)
			}
		})
	}
}

func TestValidatePluginCLICommandsReservedInterception(t *testing.T) {
	t.Parallel()

	reservedSamples := []string{
		"reply", "spawn", "send", "plugin", "timer", "search", "pin", "approval",
		"serve", "node", "version", "_bridge", "_herdr-guard", "help",
		"peers", "config", "dream", "collie", "install", "update",
	}
	for _, name := range reservedSamples {
		if !isReservedCLISubcommand(name) {
			t.Fatalf("expected %q to be reserved", name)
		}
		if localPluginCLICommandNameRe.MatchString(name) {
			mf := LocalPluginManifest{
				SchemaVersion: 2,
				ID:            "demo-tool",
				Name:          "Demo Tool",
				Description:   "desc",
				Kind:          "service",
				Version:       "1.0.0",
				CLICommands: []LocalPluginCLICommand{
					{Name: name, Summary: "try hijack", Cmd: []string{"echo"}},
				},
			}
			err := validateLocalPluginManifest(&mf, "demo-tool")
			if err == nil || !strings.Contains(err.Error(), "reserved") {
				t.Fatalf("expected reserved error for %q, got: %v", name, err)
			}
		}
	}

	// Dispatch must also refuse reserved command names even if somehow present.
	matched, _ := dispatchPluginCLICommand(context.Background(), "reply", nil, pluginCLIDispatchOptions{
		CollieDir: t.TempDir(),
	})
	if matched {
		t.Fatalf("reserved builtin command 'reply' must never dispatch to plugins")
	}
}

func TestValidatePluginDirUnknownCLICommandField(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	plugDir := filepath.Join(dir, "demo-tool")
	if err := os.MkdirAll(plugDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestJSON := `{
  "schema_version": 2,
  "id": "demo-tool",
  "name": "Demo Tool",
  "description": "Demo CLI plugin",
  "kind": "service",
  "version": "1.0.0",
  "permissions": {"access": "read_only"},
  "cli_commands": [
    {
      "name": "demo-cmd",
      "summary": "Run demo",
      "cmd": ["echo"],
      "unknown_extra": true
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(plugDir, "plugin.json"), []byte(manifestJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	resNonStrict, err := ValidatePluginDir(plugDir, dir, dir, false)
	if err != nil {
		t.Fatalf("ValidatePluginDir non-strict: %v", err)
	}
	if !resNonStrict[0].Valid {
		t.Fatalf("expected non-strict valid, got checks: %+v", resNonStrict[0].Checks)
	}
	resStrict, err := ValidatePluginDir(plugDir, dir, dir, true)
	if err != nil {
		t.Fatalf("ValidatePluginDir strict: %v", err)
	}
	if resStrict[0].Valid {
		t.Fatalf("expected strict invalid for unknown cli_commands field")
	}
}

func TestPluginCLIConflictPrecedenceDoctorAndInstallPreview(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell script test requires unix")
	}

	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	pluginsRoot := filepath.Join(collieDir, "plugins")

	writeTestCLIPlugin(t, pluginsRoot, "alpha-plug", LocalPluginManifest{
		CLICommands: []LocalPluginCLICommand{
			{Name: "shared-cmd", Summary: "From alpha", Cmd: []string{"${PLUGIN_DIR}/bin/run.sh"}},
		},
	}, map[string]string{
		"bin/run.sh": "#!/bin/sh\necho alpha-winner\n",
	}, false)

	writeTestCLIPlugin(t, pluginsRoot, "beta-plug", LocalPluginManifest{
		CLICommands: []LocalPluginCLICommand{
			{Name: "shared-cmd", Summary: "From beta", Cmd: []string{"${PLUGIN_DIR}/bin/run.sh"}},
		},
	}, map[string]string{
		"bin/run.sh": "#!/bin/sh\necho beta-shadowed\n",
	}, false)

	// Disabled plugin declaring another command must be ignored.
	writeTestCLIPlugin(t, pluginsRoot, "gamma-disabled", LocalPluginManifest{
		CLICommands: []LocalPluginCLICommand{
			{Name: "hidden-cmd", Summary: "Should not appear", Cmd: []string{"${PLUGIN_DIR}/bin/run.sh"}},
		},
	}, map[string]string{
		"bin/run.sh": "#!/bin/sh\necho disabled\n",
	}, true)

	// 1. Offline dispatch picks alphabetical winner (alpha-plug) and warns on stderr.
	var stdout, stderr bytes.Buffer
	matched, code := dispatchPluginCLICommand(context.Background(), "shared-cmd", nil, pluginCLIDispatchOptions{
		CollieDir: collieDir,
		Home:      home,
		Stdout:    &stdout,
		Stderr:    &stderr,
	})
	if !matched || code != 0 {
		t.Fatalf("expected matched=true code=0, got matched=%v code=%d stderr=%q", matched, code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "alpha-winner" {
		t.Fatalf("expected alpha-winner, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "conflicts with") || !strings.Contains(stderr.String(), "alpha-plug") {
		t.Fatalf("expected conflict warning on stderr, got %q", stderr.String())
	}

	// Disabled plugin command does not match.
	matchedDisabled, _ := dispatchPluginCLICommand(context.Background(), "hidden-cmd", nil, pluginCLIDispatchOptions{
		CollieDir: collieDir,
		Home:      home,
		Stdout:    &stdout,
		Stderr:    &stderr,
	})
	if matchedDisabled {
		t.Fatalf("disabled plugin command must not dispatch")
	}

	// 2. Doctor reports conflict warning on both plugins (all-plugins & single-target).
	mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
	docResp, err := mgr.Doctor(context.Background(), "")
	if err != nil {
		t.Fatalf("Doctor: %v", err)
	}
	foundShadowWarn := false
	foundWinnerWarn := false
	for _, rep := range docResp.Reports {
		if rep.ID == "beta-plug" {
			for _, c := range rep.Checks {
				if c.Name == "cli_command:shared-cmd" && c.Status == "warn" && strings.Contains(c.Message, "shadowed by plugin \"alpha-plug\"") {
					foundShadowWarn = true
				}
			}
		}
		if rep.ID == "alpha-plug" {
			for _, c := range rep.Checks {
				if c.Name == "cli_command:shared-cmd" && c.Status == "warn" && strings.Contains(c.Message, "also declared by plugin \"beta-plug\"") {
					foundWinnerWarn = true
				}
			}
		}
	}
	if !foundShadowWarn || !foundWinnerWarn {
		t.Fatalf("expected doctor warn checks for both winner and shadowed plugins, got shadow=%v winner=%v reports=%+v", foundShadowWarn, foundWinnerWarn, docResp.Reports)
	}
	singleDoc, err := mgr.Doctor(context.Background(), "beta-plug")
	if err != nil {
		t.Fatalf("Doctor(beta-plug): %v", err)
	}
	foundSingleShadow := false
	for _, rep := range singleDoc.Reports {
		for _, c := range rep.Checks {
			if c.Name == "cli_command:shared-cmd" && c.Status == "warn" && strings.Contains(c.Message, "shadowed by plugin \"alpha-plug\"") {
				foundSingleShadow = true
			}
		}
	}
	if !foundSingleShadow {
		t.Fatalf("expected single-target Doctor(beta-plug) to flag shadowed cli_command, got %+v", singleDoc.Reports)
	}

	// 3. Install preview rejects a new plugin colliding with an installed plugin's cli_command.
	srcConflict := t.TempDir()
	writeTestCLIPlugin(t, srcConflict, "delta-plug", LocalPluginManifest{
		CLICommands: []LocalPluginCLICommand{
			{Name: "shared-cmd", Summary: "Colliding", Cmd: []string{"${PLUGIN_DIR}/bin/run.sh"}},
		},
	}, map[string]string{
		"bin/run.sh": "#!/bin/sh\necho delta\n",
	}, false)

	_, err = mgr.PreviewInstall(context.Background(), filepath.Join(srcConflict, "delta-plug"), "")
	var conflictErr *localPluginConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("expected localPluginConflictError on PreviewInstall collision, got: %v", err)
	}

	// 4. Upgrading the same plugin ID (alpha-plug) is allowed by PreviewInstall.
	srcUpgrade := t.TempDir()
	writeTestCLIPlugin(t, srcUpgrade, "alpha-plug", LocalPluginManifest{
		Version: "1.1.0",
		CLICommands: []LocalPluginCLICommand{
			{Name: "shared-cmd", Summary: "Upgraded alpha", Cmd: []string{"${PLUGIN_DIR}/bin/run.sh"}},
		},
	}, map[string]string{
		"bin/run.sh": "#!/bin/sh\necho alpha-v2\n",
	}, false)
	pvResp, err := mgr.PreviewInstall(context.Background(), filepath.Join(srcUpgrade, "alpha-plug"), "")
	if err != nil {
		t.Fatalf("expected PreviewInstall upgrade of same plugin ID to succeed, got: %v", err)
	}
	if len(pvResp.Plugins) != 1 || len(pvResp.Plugins[0].CLICommands) != 1 {
		t.Fatalf("expected CLICommands in preview manifest, got: %+v", pvResp.Plugins)
	}
}

func TestFormatUsageWithPluginCommands(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	pluginsRoot := filepath.Join(collieDir, "plugins")

	// Empty plugins dir leaves usage header untouched.
	var warnBuf bytes.Buffer
	gotEmpty := formatUsageWithPluginCommands(serveUsageHeader, collieDir, home, "en", &warnBuf)
	if gotEmpty != serveUsageHeader {
		t.Fatalf("expected unchanged header when no plugin commands exist")
	}

	writeTestCLIPlugin(t, pluginsRoot, "plug-z", LocalPluginManifest{
		CLICommands: []LocalPluginCLICommand{
			{Name: "zebra", Summary: "Manage zebras", SummaryZH: "管理斑马", Cmd: []string{"echo"}},
		},
	}, nil, false)
	writeTestCLIPlugin(t, pluginsRoot, "plug-a", LocalPluginManifest{
		CLICommands: []LocalPluginCLICommand{
			{Name: "acorn", Summary: "Manage acorns", Cmd: []string{"echo"}},
		},
	}, nil, false)
	writeTestCLIPlugin(t, pluginsRoot, "plug-off", LocalPluginManifest{
		CLICommands: []LocalPluginCLICommand{
			{Name: "offline", Summary: "Disabled", Cmd: []string{"echo"}},
		},
	}, nil, true)

	gotEN := formatUsageWithPluginCommands(serveUsageHeader, collieDir, home, "en", &warnBuf)
	if !strings.Contains(gotEN, "Plugin commands:\n") {
		t.Fatalf("missing Plugin commands section:\n%s", gotEN)
	}
	idxAcorn := strings.Index(gotEN, "collie acorn")
	idxZebra := strings.Index(gotEN, "collie zebra")
	if idxAcorn < 0 || idxZebra < 0 || idxAcorn > idxZebra {
		t.Fatalf("expected acorn before zebra in help output:\n%s", gotEN)
	}
	if !strings.Contains(gotEN, "Manage zebras") || strings.Contains(gotEN, "offline") {
		t.Fatalf("unexpected EN help output:\n%s", gotEN)
	}

	gotZH := formatUsageWithPluginCommands(serveUsageHeader, collieDir, home, "zh", &warnBuf)
	if !strings.Contains(gotZH, "管理斑马") || !strings.Contains(gotZH, "Manage acorns") {
		t.Fatalf("expected zh summary with en fallback:\n%s", gotZH)
	}
}

func TestPluginCLIExecutionPassthroughEnvExitCodeAndTimeoutCleanup(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell and process group test requires unix")
	}

	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	pluginsRoot := filepath.Join(collieDir, "plugins")

	// Write a local addr file (offline Hub URL discovery) and verify no HTTP call is needed.
	if err := os.MkdirAll(collieDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(collieDir, "addr"), []byte("127.0.0.1:7788\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	writeTestCLIPlugin(t, pluginsRoot, "runner", LocalPluginManifest{
		CLICommands: []LocalPluginCLICommand{
			{
				Name:    "echo-io",
				Summary: "Echo args, stdin, env, and exit code",
				Cmd:     []string{"${PLUGIN_DIR}/bin/echo-io.sh", "--preset"},
			},
			{
				Name:    "no-stdin",
				Summary: "Disable stdin passthrough",
				Cmd:     []string{"${PLUGIN_DIR}/bin/read-stdin.sh"},
				Stdin:   boolPtr(false),
			},
			{
				Name:       "hang-pgid",
				Summary:    "Spawn child and hang until timeout",
				Cmd:        []string{"${PLUGIN_DIR}/bin/hang.sh"},
				TimeoutSec: 1,
			},
		},
	}, map[string]string{
		"bin/echo-io.sh": `#!/bin/sh
echo "ARGS:$*"
echo "PLUGIN_ID=$COLLIE_PLUGIN_ID"
echo "PLUGIN_DIR=$COLLIE_PLUGIN_DIR"
echo "HUB_URL=$COLLIE_HUB_URL"
echo "CONFIG_FILE=$COLLIE_CONFIG_FILE"
echo "PANE=$HERDR_PANE_ID"
echo "TOKEN=$COLLIE_TOKEN"
echo "ERR_LINE" >&2
cat
exit 7
`,
		"bin/read-stdin.sh": `#!/bin/sh
data=$(cat)
echo "STDIN_LEN=${#data}"
`,
		"bin/hang.sh": `#!/bin/sh
pidfile="$1"
sleep 30 &
echo $! > "$pidfile"
wait
`,
	}, false)

	t.Run("args stdin stdout stderr env and exit code passthrough", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		baseEnv := append(os.Environ(),
			"COLLIE_TOKEN=super-secret-token",
			"COLLIE_ADDR=127.0.0.1:9999",
			"HERDR_PANE_ID=pane-router-1",
		)
		matched, code := dispatchPluginCLICommand(context.Background(), "echo-io", []string{"--flag", "hello world"}, pluginCLIDispatchOptions{
			CollieDir: collieDir,
			Home:      home,
			BaseEnv:   baseEnv,
			Stdin:     strings.NewReader("piped-body\n"),
			Stdout:    &stdout,
			Stderr:    &stderr,
		})
		if !matched {
			t.Fatalf("expected command to match")
		}
		if code != 7 {
			t.Fatalf("expected exit code 7, got %d (stderr=%q)", code, stderr.String())
		}
		out := stdout.String()
		for _, want := range []string{
			"ARGS:--preset --flag hello world",
			"PLUGIN_ID=runner",
			"PLUGIN_DIR=" + filepath.Join(pluginsRoot, "runner"),
			"HUB_URL=http://127.0.0.1:7788",
			"CONFIG_FILE=" + filepath.Join(pluginsRoot, "runner", "config.json"),
			"PANE=pane-router-1",
			"TOKEN=\n",
			"piped-body",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("stdout missing %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, "super-secret-token") {
			t.Fatalf("COLLIE_TOKEN leaked into plugin subprocess:\n%s", out)
		}
		if !strings.Contains(stderr.String(), "ERR_LINE") {
			t.Fatalf("stderr missing ERR_LINE: %q", stderr.String())
		}
	})

	t.Run("stdin disabled does not forward caller stdin", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		matched, code := dispatchPluginCLICommand(context.Background(), "no-stdin", nil, pluginCLIDispatchOptions{
			CollieDir: collieDir,
			Home:      home,
			Stdin:     strings.NewReader("should-not-arrive"),
			Stdout:    &stdout,
			Stderr:    &stderr,
		})
		if !matched || code != 0 {
			t.Fatalf("expected matched=true code=0, got matched=%v code=%d stderr=%q", matched, code, stderr.String())
		}
		if strings.TrimSpace(stdout.String()) != "STDIN_LEN=0" {
			t.Fatalf("expected STDIN_LEN=0, got %q", stdout.String())
		}
	})

	t.Run("timeout returns 124 and kills process group children", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "child.pid")
		var stdout, stderr bytes.Buffer
		matched, code := dispatchPluginCLICommand(context.Background(), "hang-pgid", []string{pidFile}, pluginCLIDispatchOptions{
			CollieDir:       collieDir,
			Home:            home,
			Stdout:          &stdout,
			Stderr:          &stderr,
			TimeoutOverride: 300 * time.Millisecond,
		})
		if !matched {
			t.Fatalf("expected hang-pgid to match")
		}
		if code != localPluginCLITimeoutExitCode {
			t.Fatalf("expected timeout exit code %d, got %d (stderr=%q)", localPluginCLITimeoutExitCode, code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "timed out") {
			t.Fatalf("expected timeout message on stderr, got %q", stderr.String())
		}
		rawPID, err := os.ReadFile(pidFile)
		if err != nil {
			t.Fatalf("read child pidfile: %v", err)
		}
		childPID, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
		if err != nil || childPID <= 0 {
			t.Fatalf("invalid child pid %q: %v", string(rawPID), err)
		}
		// Give the OS a brief moment to reap the SIGKILLed child process.
		deadline := time.Now().Add(2 * time.Second)
		for {
			err := syscall.Kill(childPID, 0)
			if errors.Is(err, syscall.ESRCH) {
				break
			}
			if time.Now().After(deadline) {
				_ = syscall.Kill(childPID, syscall.SIGKILL)
				t.Fatalf("orphan child process %d still alive after timeout kill", childPID)
			}
			time.Sleep(25 * time.Millisecond)
		}
	})
}

func TestPluginManifestDiffCLICommandsRequireConfirmation(t *testing.T) {
	t.Parallel()
	mgr := newLocalPluginManager(t.TempDir(), t.TempDir(), nil, nil, nil)

	oldMF := &LocalPluginManifest{
		SchemaVersion: 2,
		ID:            "demo",
		Name:          "Demo",
		Description:   "Demo",
		Kind:          "service",
		Version:       "1.0.0",
	}
	addedMF := &LocalPluginManifest{
		SchemaVersion: 2,
		ID:            "demo",
		Name:          "Demo",
		Description:   "Demo",
		Kind:          "service",
		Version:       "1.1.0",
		CLICommands: []LocalPluginCLICommand{
			{Name: "demo-cli", Summary: "Run demo", Cmd: []string{"${PLUGIN_DIR}/bin/demo"}},
		},
	}

	diffAdd := mgr.computePluginManifestDiff(oldMF, addedMF)
	if !diffAdd.HasChanges || !diffAdd.RequiresConfirmation {
		t.Fatalf("adding cli_commands must require confirmation: %+v", diffAdd)
	}
	if len(diffAdd.Changes) != 1 || diffAdd.Changes[0].Category != "command_added" || diffAdd.Changes[0].Field != "cli_commands.demo-cli" {
		t.Fatalf("unexpected diff on add: %+v", diffAdd.Changes)
	}

	changedMF := &LocalPluginManifest{
		SchemaVersion: 2,
		ID:            "demo",
		Name:          "Demo",
		Description:   "Demo",
		Kind:          "service",
		Version:       "1.2.0",
		CLICommands: []LocalPluginCLICommand{
			{Name: "demo-cli", Summary: "Run demo", Cmd: []string{"${PLUGIN_DIR}/bin/demo-v2"}},
		},
	}
	diffChg := mgr.computePluginManifestDiff(addedMF, changedMF)
	if !diffChg.HasChanges || !diffChg.RequiresConfirmation {
		t.Fatalf("changing cli_commands.cmd must require confirmation: %+v", diffChg)
	}
	if len(diffChg.Changes) != 1 || diffChg.Changes[0].Category != "command_changed" {
		t.Fatalf("unexpected diff on change: %+v", diffChg.Changes)
	}

	diffRem := mgr.computePluginManifestDiff(changedMF, oldMF)
	if !diffRem.HasChanges || diffRem.RequiresConfirmation {
		t.Fatalf("removing cli_commands should record change without blocking confirmation: %+v", diffRem)
	}
}

func TestPluginCLICollisionWithDisabledInstallAndEnable(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell script test requires unix")
	}

	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	pluginsRoot := filepath.Join(collieDir, "plugins")

	// alpha-off is installed and currently disabled, declaring "clash-cmd".
	alphaDir := writeTestCLIPlugin(t, pluginsRoot, "alpha-off", LocalPluginManifest{
		Kind: "provider",
		CLICommands: []LocalPluginCLICommand{
			{Name: "clash-cmd", Summary: "From alpha", Cmd: []string{"${PLUGIN_DIR}/bin/run.sh"}},
		},
	}, map[string]string{
		"bin/run.sh": "#!/bin/sh\necho alpha\n",
	}, true)

	mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)

	// 1. Install-while-conflicting-disabled: PreviewInstall must reject a new
	//    plugin declaring a CLI command already owned by a disabled plugin.
	srcNew := t.TempDir()
	writeTestCLIPlugin(t, srcNew, "beta-new", LocalPluginManifest{
		Kind: "provider",
		CLICommands: []LocalPluginCLICommand{
			{Name: "clash-cmd", Summary: "From beta", Cmd: []string{"${PLUGIN_DIR}/bin/run.sh"}},
		},
	}, map[string]string{
		"bin/run.sh": "#!/bin/sh\necho beta\n",
	}, false)

	_, err := mgr.PreviewInstall(context.Background(), filepath.Join(srcNew, "beta-new"), "")
	var conflictErr *localPluginConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("expected localPluginConflictError installing plugin colliding with disabled plugin, got: %v", err)
	}
	if !strings.Contains(err.Error(), "clash-cmd") || !strings.Contains(err.Error(), "alpha-off") {
		t.Fatalf("expected error to name command and conflicting disabled plugin, got: %v", err)
	}

	// 2. Enable-blocked-by-collision: if beta-on is also present on disk and enabled,
	//    re-enabling alpha-off must fail with a conflict error and keep alpha-off disabled.
	writeTestCLIPlugin(t, pluginsRoot, "beta-on", LocalPluginManifest{
		Kind: "provider",
		CLICommands: []LocalPluginCLICommand{
			{Name: "clash-cmd", Summary: "From beta-on", Cmd: []string{"${PLUGIN_DIR}/bin/run.sh"}},
		},
	}, map[string]string{
		"bin/run.sh": "#!/bin/sh\necho beta-on\n",
	}, false)

	_, _, err = mgr.Action(context.Background(), "alpha-off", "enable")
	if !errors.As(err, &conflictErr) {
		t.Fatalf("expected localPluginConflictError when enabling alpha-off with active collision, got: %v", err)
	}
	if !strings.Contains(err.Error(), "clash-cmd") || !strings.Contains(err.Error(), "beta-on") {
		t.Fatalf("expected enable error to name command and conflicting enabled plugin, got: %v", err)
	}
	if !readLocalPluginMeta(alphaDir).Disabled {
		t.Fatalf("expected alpha-off to remain disabled after failed enable")
	}

	// Once beta-on is disabled, enabling alpha-off succeeds.
	if _, _, err := mgr.Action(context.Background(), "beta-on", "disable"); err != nil {
		t.Fatalf("disable beta-on: %v", err)
	}
	if _, _, err := mgr.Action(context.Background(), "alpha-off", "enable"); err != nil {
		t.Fatalf("expected enabling alpha-off to succeed after beta-on is disabled, got: %v", err)
	}
	if readLocalPluginMeta(alphaDir).Disabled {
		t.Fatalf("expected alpha-off to be enabled")
	}
}

func TestValidatePluginCLICommandsAdditiveSchemaVersions(t *testing.T) {
	t.Parallel()
	for _, sv := range []int{0, 1, 2} {
		mf := &LocalPluginManifest{
			SchemaVersion: sv,
			ID:            "compat-plug",
			Name:          "Compat Plug",
			Description:   "Additive cli_commands compatibility",
			Kind:          "service",
			Version:       "1.0.0",
			CLICommands: []LocalPluginCLICommand{
				{Name: "compat-cmd", Summary: "Run compat", Cmd: []string{"echo", "ok"}},
			},
		}
		if err := validateLocalPluginManifest(mf, "compat-plug"); err != nil {
			t.Fatalf("expected cli_commands to be accepted on schema_version=%d, got: %v", sv, err)
		}
	}
}

func TestCollieHelpAlignsWithDashDashHelpAndForwardsSubcommands(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell script test requires unix")
	}

	collieHome := t.TempDir()
	pluginsRoot := filepath.Join(collieHome, "plugins")
	writeTestCLIPlugin(t, pluginsRoot, "helper-plug", LocalPluginManifest{
		CLICommands: []LocalPluginCLICommand{
			{Name: "demo-help", Summary: "Demo plugin help", Cmd: []string{"${PLUGIN_DIR}/bin/demo.sh"}},
		},
	}, map[string]string{
		"bin/demo.sh": "#!/bin/sh\necho \"DEMO_HELP_ARGS:$*\"\n",
	}, false)

	// 1. `collie help` matches `collie --help` (stderr, server flags, plugin commands, exit 0).
	dashOut, dashErr, dashCode := runMainSubprocess(t, collieHome, "--help")
	helpOut, helpErr, helpCode := runMainSubprocess(t, collieHome, "help")
	if dashCode != 0 || helpCode != 0 {
		t.Fatalf("exit codes: --help=%d help=%d (dashErr=%q helpErr=%q)", dashCode, helpCode, dashErr, helpErr)
	}
	if helpOut != "" || dashOut != "" {
		t.Fatalf("expected empty stdout for top-level help, got --help=%q help=%q", dashOut, helpOut)
	}
	if helpErr != dashErr {
		t.Fatalf("`collie help` stderr differs from `collie --help`:\n--- help ---\n%s\n--- --help ---\n%s", helpErr, dashErr)
	}
	for _, want := range []string{"usage: collie [serve] [flags]", "Plugin commands:", "collie demo-help", "-addr"} {
		if !strings.Contains(helpErr, want) {
			t.Fatalf("collie help missing %q:\n%s", want, helpErr)
		}
	}

	// 2. `collie help <builtin>` forwards to `<builtin> --help`.
	spawnOut, spawnErr, spawnCode := runMainSubprocess(t, collieHome, "help", "spawn")
	if spawnCode != 0 {
		t.Fatalf("collie help spawn exit code = %d, want 0 (stdout=%q stderr=%q)", spawnCode, spawnOut, spawnErr)
	}
	spawnCombined := spawnOut + spawnErr
	if strings.Contains(spawnCombined, "usage: collie [serve] [flags]") || !strings.Contains(spawnCombined, "spawn") {
		t.Fatalf("collie help spawn did not forward to spawn help: stdout=%q stderr=%q", spawnOut, spawnErr)
	}

	plugOut, plugErr, plugCode := runMainSubprocess(t, collieHome, "help", "plugin")
	if plugCode != 0 || !strings.Contains(plugOut+plugErr, "collie plugin") {
		t.Fatalf("collie help plugin = (code=%d stdout=%q stderr=%q), want plugin usage", plugCode, plugOut, plugErr)
	}

	// 3. `collie help <plugin-cmd>` forwards `--help` to the plugin executable.
	pOut, pErr, pCode := runMainSubprocess(t, collieHome, "help", "demo-help")
	if pCode != 0 || strings.TrimSpace(pOut) != "DEMO_HELP_ARGS:--help" {
		t.Fatalf("collie help demo-help = (code=%d stdout=%q stderr=%q), want DEMO_HELP_ARGS:--help", pCode, pOut, pErr)
	}

	// 4. `collie help <unknown>` exits 1 with a clear diagnostic.
	_, unkErr, unkCode := runMainSubprocess(t, collieHome, "help", "no-such-cmd")
	if unkCode != 1 || !strings.Contains(unkErr, "unknown help topic") {
		t.Fatalf("collie help no-such-cmd = (code=%d stderr=%q), want exit 1 with unknown help topic", unkCode, unkErr)
	}
}
