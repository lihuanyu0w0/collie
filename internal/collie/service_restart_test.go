package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func saveServiceRestartSeams(t *testing.T) {
	t.Helper()
	oldGOOS := serviceGOOS
	oldHome := serviceHomeDir
	oldEnv := serviceEnviron
	oldUID := serviceUID
	oldPIDAlive := servicePIDAlive
	oldRun := serviceRunCmd
	oldPoll := launchdBootoutPoll
	oldMaxTries := launchdBootoutMaxTries
	oldRetries := launchdBootstrapRetries
	oldDelay := launchdBootstrapDelay
	t.Cleanup(func() {
		serviceGOOS = oldGOOS
		serviceHomeDir = oldHome
		serviceEnviron = oldEnv
		serviceUID = oldUID
		servicePIDAlive = oldPIDAlive
		serviceRunCmd = oldRun
		launchdBootoutPoll = oldPoll
		launchdBootoutMaxTries = oldMaxTries
		launchdBootstrapRetries = oldRetries
		launchdBootstrapDelay = oldDelay
	})
}

func TestCLIServiceRestartRegistrationHelpAndAliasConsistency(t *testing.T) {
	saveServiceRestartSeams(t)

	if cliCommands["service"] == nil {
		t.Fatal("cliCommands must register \"service\"")
	}
	if cliCommands["restart"] == nil {
		t.Fatal("cliCommands must register top-level alias \"restart\"")
	}
	if got := classifyMainArg("restart"); got != mainActionCLI {
		t.Fatalf("classifyMainArg(\"restart\") = %v, want mainActionCLI", got)
	}

	for _, want := range []string{
		"collie service restart [--service auto|hub|node|all] [--dry-run] [--json]",
		"alias: collie restart",
		"collie service sync-env [--service auto|hub|node|all] [--dry-run] [--no-restart]",
	} {
		if !strings.Contains(serveUsageHeader, want) {
			t.Fatalf("serveUsageHeader missing %q:\n%s", want, serveUsageHeader)
		}
	}

	var svcHelp bytes.Buffer
	printServiceUsage(&svcHelp)
	for _, want := range []string{
		"collie service restart [--service auto|hub|node|all] [--dry-run] [--json]",
		"collie service sync-env",
		"collie restart",
		"herdr",
	} {
		if !strings.Contains(svcHelp.String(), want) {
			t.Fatalf("printServiceUsage missing %q:\n%s", want, svcHelp.String())
		}
	}

	// Help works even inside a guarded pane without invoking any service command.
	called := false
	serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		called = true
		return nil, errors.New("unexpected command call")
	}
	for _, tc := range []struct {
		cmdName string
		args    []string
		wantSub string
	}{
		{"service restart", []string{"--help"}, "usage: collie service restart [--service auto|hub|node|all] [--dry-run] [--json]   (alias: collie restart)"},
		{"restart", []string{"--help"}, "usage: collie restart [--service auto|hub|node|all] [--dry-run] [--json]   (alias for collie service restart)"},
		{"restart", []string{"help"}, "usage: collie restart [--service auto|hub|node|all] [--dry-run] [--json]"},
	} {
		var out bytes.Buffer
		if err := runServiceRestartCLI(tc.cmdName, tc.args, []string{"HERDR_PANE_ID=w1:p1"}, &out); err != nil {
			t.Fatalf("%s %v returned error: %v", tc.cmdName, tc.args, err)
		}
		if !strings.Contains(out.String(), tc.wantSub) {
			t.Fatalf("%s %v output missing %q:\n%s", tc.cmdName, tc.args, tc.wantSub, out.String())
		}
	}
	if called {
		t.Fatal("--help must never invoke external commands")
	}

	// Invalid flags, positional args, and invalid --service fail cleanly without calling service commands.
	for _, badArgs := range [][]string{
		{"--unknown-flag"},
		{"extra-arg"},
		{"--service", "herdr"},
		{"--service", "worker"},
	} {
		if err := runServiceRestartCLI("restart", badArgs, nil, &bytes.Buffer{}); err == nil {
			t.Fatalf("expected error for args %v", badArgs)
		}
	}
	if called {
		t.Fatal("invalid args must never invoke external commands")
	}

	// Top-level alias `restart` and `service restart` produce identical dry-run/JSON output.
	serviceGOOS = "linux"
	home := t.TempDir()
	serviceHomeDir = func() (string, error) { return home, nil }
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unitDir, "collie-hub.service"), []byte("[Service]\nExecStart=collie serve\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return []byte("not-found\n"), nil
	}

	for _, args := range [][]string{
		{"--dry-run"},
		{"--dry-run", "--json"},
		{"--service", "hub", "--json"},
	} {
		var outSvc, outAlias bytes.Buffer
		if err := runServiceRestartCLI("service restart", args, nil, &outSvc); err != nil {
			t.Fatalf("service restart %v: %v", args, err)
		}
		if err := runServiceRestartCLI("restart", args, nil, &outAlias); err != nil {
			t.Fatalf("restart %v: %v", args, err)
		}
		if outSvc.String() != outAlias.String() {
			t.Fatalf("alias output mismatch for %v:\nservice restart:\n%s\nrestart:\n%s", args, outSvc.String(), outAlias.String())
		}
	}

	// Verify CLI docs advertise both `collie service restart` and `collie restart`.
	for _, rel := range []string{"README.md", "README.zh-CN.md", "docs/llms.txt"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		doc := string(raw)
		if !strings.Contains(doc, "collie service restart") || !strings.Contains(doc, "collie restart") {
			t.Fatalf("%s missing collie service restart / collie restart reference", rel)
		}
	}
}

func TestServiceRestartLinuxOrphanedDropinIsUnmanaged(t *testing.T) {
	saveServiceRestartSeams(t)

	serviceGOOS = "linux"
	home := t.TempDir()
	serviceHomeDir = func() (string, error) { return home, nil }
	// Create ONLY an orphaned sync-env drop-in (no main .service file) and
	// return not-found from systemctl show: restart must treat it as unmanaged.
	dropinDir := filepath.Join(home, ".config", "systemd", "user", "collie-hub.service.d")
	if err := os.MkdirAll(dropinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dropinDir, proxyDropinName), []byte("[Service]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		cmd := name + " " + strings.Join(args, " ")
		if strings.Contains(cmd, "show -p LoadState") {
			return []byte("not-found\n"), nil
		}
		t.Fatalf("orphaned drop-in must not trigger restart command: %s", cmd)
		return nil, nil
	}

	var out bytes.Buffer
	if err := runServiceRestart(serviceRestartOptions{Target: "auto", JSON: true}, nil, &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var rep serviceRestartReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if !rep.OK || rep.Managed || len(rep.Services) != 0 {
		t.Fatalf("expected unmanaged report for orphaned drop-in, got %+v", rep)
	}
}

func TestServiceRestartPartialFailureAllTargets(t *testing.T) {
	saveServiceRestartSeams(t)

	serviceGOOS = "darwin"
	serviceUID = func() string { return "501" }
	home := t.TempDir()
	serviceHomeDir = func() (string, error) { return home, nil }
	agentDir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"com.collie.hub", "com.collie.node"} {
		if err := os.WriteFile(filepath.Join(agentDir, label+".plist"), []byte("<plist><dict/></plist>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	launchdBootoutPoll = time.Millisecond
	launchdBootoutMaxTries = 1
	launchdBootstrapRetries = 1
	launchdBootstrapDelay = time.Millisecond

	serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		cmd := name + " " + strings.Join(args, " ")
		switch {
		case cmd == "launchctl kickstart -k gui/501/com.collie.hub":
			return nil, nil
		case strings.Contains(cmd, "com.collie.node"):
			return []byte("node failed"), errors.New("exit status 1")
		default:
			return nil, errors.New("unexpected cmd: " + cmd)
		}
	}

	var out bytes.Buffer
	err := runServiceRestart(serviceRestartOptions{Target: "all", JSON: true}, nil, &out)
	if err == nil || !strings.Contains(err.Error(), "node failed") {
		t.Fatalf("expected node failure error, got: %v", err)
	}
	var rep serviceRestartReport
	if jerr := json.Unmarshal(out.Bytes(), &rep); jerr != nil {
		t.Fatalf("invalid json: %v\n%s", jerr, out.String())
	}
	if rep.OK || len(rep.Services) != 2 {
		t.Fatalf("expected ok=false with 2 services, got %+v", rep)
	}
	if rep.Services[0].Status != "restarted" || rep.Services[1].Status != "failed" {
		t.Fatalf("expected hub restarted and node failed, got %+v", rep.Services)
	}
}

func TestServiceRestartLinuxTargetsDryRunJSONAndError(t *testing.T) {
	saveServiceRestartSeams(t)

	serviceGOOS = "linux"
	home := t.TempDir()
	xdg := filepath.Join(home, "xdg-cfg")
	serviceHomeDir = func() (string, error) { return home, nil }
	unitDir := filepath.Join(xdg, "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hubUnitFile := filepath.Join(unitDir, "collie-hub.service")
	if err := os.WriteFile(hubUnitFile, []byte("[Unit]\nDescription=Collie hub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"XDG_CONFIG_HOME=" + xdg}

	t.Run("auto detects unit file and dry-run never executes restart", func(t *testing.T) {
		var calls []string
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			calls = append(calls, cmd)
			if cmd == "systemctl --user show -p LoadState --value collie-node" {
				return []byte("not-found\n"), nil
			}
			return nil, errors.New("unexpected command: " + cmd)
		}

		var out bytes.Buffer
		if err := runServiceRestart(serviceRestartOptions{Target: "auto", DryRun: true, JSON: true}, env, &out); err != nil {
			t.Fatalf("dry-run json failed: %v", err)
		}
		var rep serviceRestartReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out.String())
		}
		if !rep.OK || !rep.DryRun || !rep.Managed || rep.Platform != "linux" || rep.Manager != "systemd" || rep.Requested != "auto" {
			t.Fatalf("unexpected report metadata: %+v", rep)
		}
		if len(rep.Services) != 1 {
			t.Fatalf("expected 1 service, got %+v", rep.Services)
		}
		svc := rep.Services[0]
		wantCmd := []string{"systemctl", "--user", "restart", "collie-hub"}
		if svc.Kind != "hub" || svc.Name != "collie-hub" || svc.Status != "dry_run" || svc.Path != hubUnitFile || !reflect.DeepEqual(svc.Command, wantCmd) {
			t.Fatalf("unexpected service action: %+v", svc)
		}
		for _, c := range calls {
			if strings.Contains(c, "restart") || strings.Contains(c, "herdr") {
				t.Fatalf("dry-run executed forbidden command: %s", c)
			}
		}
	})

	t.Run("auto detects transient node unit alongside hub unit file and restarts both", func(t *testing.T) {
		var restarted []string
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			switch cmd {
			case "systemctl --user show -p LoadState --value collie-node":
				return []byte("loaded\n"), nil
			case "systemctl --user restart collie-hub", "systemctl --user restart collie-node":
				restarted = append(restarted, cmd)
				return nil, nil
			default:
				return nil, errors.New("unexpected cmd: " + cmd)
			}
		}

		var out bytes.Buffer
		if err := runServiceRestart(serviceRestartOptions{Target: "auto"}, env, &out); err != nil {
			t.Fatalf("auto restart failed: %v\n%s", err, out.String())
		}
		want := []string{"systemctl --user restart collie-hub", "systemctl --user restart collie-node"}
		if !reflect.DeepEqual(restarted, want) {
			t.Fatalf("restarted = %v, want %v", restarted, want)
		}
		if !strings.Contains(out.String(), "collie-hub") || !strings.Contains(out.String(), "collie-node") || !strings.Contains(out.String(), "herdr") {
			t.Fatalf("unexpected human output:\n%s", out.String())
		}
	})

	t.Run("service hub and service node select individual targets", func(t *testing.T) {
		var calls []string
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			calls = append(calls, cmd)
			if cmd == "systemctl --user show -p LoadState --value collie-node" {
				return []byte("loaded\n"), nil
			}
			return nil, nil
		}

		if err := runServiceRestart(serviceRestartOptions{Target: "hub"}, env, &bytes.Buffer{}); err != nil {
			t.Fatalf("hub restart failed: %v", err)
		}
		if !reflect.DeepEqual(calls, []string{"systemctl --user restart collie-hub"}) {
			t.Fatalf("hub calls = %v", calls)
		}

		calls = nil
		if err := runServiceRestart(serviceRestartOptions{Target: "node"}, env, &bytes.Buffer{}); err != nil {
			t.Fatalf("node restart failed: %v", err)
		}
		wantNode := []string{
			"systemctl --user show -p LoadState --value collie-node",
			"systemctl --user restart collie-node",
		}
		if !reflect.DeepEqual(calls, wantNode) {
			t.Fatalf("node calls = %v, want %v", calls, wantNode)
		}
	})

	t.Run("service all restarts installed hub and skips missing node", func(t *testing.T) {
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			switch cmd {
			case "systemctl --user show -p LoadState --value collie-node":
				return []byte("not-found\n"), nil
			case "systemctl --user restart collie-hub":
				return nil, nil
			default:
				return nil, errors.New("unexpected cmd: " + cmd)
			}
		}

		var out bytes.Buffer
		if err := runServiceRestart(serviceRestartOptions{Target: "all", JSON: true}, env, &out); err != nil {
			t.Fatalf("all restart failed: %v", err)
		}
		var rep serviceRestartReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out.String())
		}
		if !rep.OK || len(rep.Services) != 2 {
			t.Fatalf("unexpected report: %+v", rep)
		}
		if rep.Services[0].Kind != "hub" || rep.Services[0].Status != "restarted" {
			t.Fatalf("expected hub restarted, got %+v", rep.Services[0])
		}
		if rep.Services[1].Kind != "node" || rep.Services[1].Status != "skipped" {
			t.Fatalf("expected node skipped, got %+v", rep.Services[1])
		}
	})

	t.Run("systemctl restart error is propagated cleanly", func(t *testing.T) {
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("Job for collie-hub.service failed because the control process exited with error code."), errors.New("exit status 1")
		}

		var out bytes.Buffer
		err := runServiceRestart(serviceRestartOptions{Target: "hub", JSON: true}, env, &out)
		if err == nil {
			t.Fatal("expected error when systemctl restart fails")
		}
		if !strings.Contains(err.Error(), "systemctl --user restart collie-hub failed") ||
			!strings.Contains(err.Error(), "control process exited with error code") {
			t.Fatalf("error missing systemctl detail: %v", err)
		}
		var rep serviceRestartReport
		if jerr := json.Unmarshal(out.Bytes(), &rep); jerr != nil {
			t.Fatalf("invalid error json: %v\n%s", jerr, out.String())
		}
		if rep.OK || len(rep.Services) != 1 || rep.Services[0].Status != "failed" || rep.Services[0].Error == "" {
			t.Fatalf("unexpected failed report: %+v", rep)
		}
	})
}

func TestServiceRestartDarwinLaunchdCommandsFallbackAndError(t *testing.T) {
	saveServiceRestartSeams(t)

	serviceGOOS = "darwin"
	serviceUID = func() string { return "501" }
	launchdBootoutPoll = time.Millisecond
	launchdBootoutMaxTries = 3
	launchdBootstrapRetries = 2
	launchdBootstrapDelay = time.Millisecond

	home := t.TempDir()
	serviceHomeDir = func() (string, error) { return home, nil }
	agentDir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hubPlist := filepath.Join(agentDir, "com.collie.hub.plist")
	if err := os.WriteFile(hubPlist, []byte("<plist><dict><key>Label</key><string>com.collie.hub</string></dict></plist>"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("kickstart fast path and dry-run", func(t *testing.T) {
		var calls []string
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			calls = append(calls, cmd)
			if cmd == "launchctl print gui/501/com.collie.node" {
				return []byte("Could not find service"), errors.New("exit status 113")
			}
			if cmd == "launchctl kickstart -k gui/501/com.collie.hub" {
				return nil, nil
			}
			return nil, errors.New("unexpected cmd: " + cmd)
		}

		// Dry-run checks command construction without executing kickstart.
		var dry bytes.Buffer
		if err := runServiceRestart(serviceRestartOptions{Target: "auto", DryRun: true, JSON: true}, nil, &dry); err != nil {
			t.Fatalf("darwin dry-run failed: %v", err)
		}
		var dryRep serviceRestartReport
		if err := json.Unmarshal(dry.Bytes(), &dryRep); err != nil {
			t.Fatalf("invalid dry json: %v\n%s", err, dry.String())
		}
		wantCmd := []string{"launchctl", "kickstart", "-k", "gui/501/com.collie.hub"}
		if len(dryRep.Services) != 1 || dryRep.Manager != "launchd" || dryRep.Services[0].Name != "com.collie.hub" || !reflect.DeepEqual(dryRep.Services[0].Command, wantCmd) {
			t.Fatalf("unexpected darwin dry-run report: %+v", dryRep)
		}
		for _, c := range calls {
			if strings.Contains(c, "kickstart") || strings.Contains(c, "bootout") || strings.Contains(c, "bootstrap") {
				t.Fatalf("dry-run invoked mutating launchctl command: %s", c)
			}
		}

		// Live restart runs kickstart -k directly.
		calls = nil
		var live bytes.Buffer
		if err := runServiceRestart(serviceRestartOptions{Target: "hub", JSON: true}, nil, &live); err != nil {
			t.Fatalf("darwin kickstart failed: %v", err)
		}
		if !reflect.DeepEqual(calls, []string{"launchctl kickstart -k gui/501/com.collie.hub"}) {
			t.Fatalf("calls = %v", calls)
		}
		var liveRep serviceRestartReport
		if err := json.Unmarshal(live.Bytes(), &liveRep); err != nil {
			t.Fatal(err)
		}
		if !liveRep.OK || len(liveRep.Services) != 1 || liveRep.Services[0].Method != "kickstart" || liveRep.Services[0].Status != "restarted" {
			t.Fatalf("unexpected live report: %+v", liveRep)
		}
	})

	t.Run("kickstart failure falls back to bootout + bootstrap when plist exists", func(t *testing.T) {
		bootedOut := false
		var calls []string
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			calls = append(calls, cmd)
			switch cmd {
			case "launchctl kickstart -k gui/501/com.collie.hub":
				return []byte("EX_CONFIG 78"), errors.New("exit status 78")
			case "launchctl bootout gui/501/com.collie.hub":
				bootedOut = true
				return nil, nil
			case "launchctl print gui/501/com.collie.hub":
				if bootedOut {
					return []byte("Could not find service"), errors.New("exit status 113")
				}
				return []byte("state = running"), nil
			case "launchctl bootstrap gui/501 " + hubPlist:
				return nil, nil
			default:
				return nil, errors.New("unexpected cmd: " + cmd)
			}
		}

		var out bytes.Buffer
		if err := runServiceRestart(serviceRestartOptions{Target: "hub", JSON: true}, nil, &out); err != nil {
			t.Fatalf("fallback restart failed: %v", err)
		}
		var rep serviceRestartReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatal(err)
		}
		if !rep.OK || len(rep.Services) != 1 || rep.Services[0].Method != "bootout+bootstrap" || rep.Services[0].Status != "restarted" {
			t.Fatalf("unexpected fallback report: %+v", rep)
		}
		joined := strings.Join(calls, "\n")
		for _, want := range []string{
			"launchctl kickstart -k gui/501/com.collie.hub",
			"launchctl bootout gui/501/com.collie.hub",
			"launchctl bootstrap gui/501 " + hubPlist,
		} {
			if !strings.Contains(joined, want) {
				t.Fatalf("missing call %q in:\n%s", want, joined)
			}
		}
	})

	t.Run("bootstrap failure propagates stderr error", func(t *testing.T) {
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			switch cmd {
			case "launchctl kickstart -k gui/501/com.collie.hub":
				return []byte("Could not find service"), errors.New("exit status 113")
			case "launchctl bootout gui/501/com.collie.hub":
				return nil, nil
			case "launchctl print gui/501/com.collie.hub":
				return []byte("Could not find service"), errors.New("exit status 113")
			case "launchctl bootstrap gui/501 " + hubPlist:
				return []byte("Bootstrap failed: 5: Input/output error"), errors.New("exit status 5")
			default:
				return nil, errors.New("unexpected cmd: " + cmd)
			}
		}

		err := runServiceRestart(serviceRestartOptions{Target: "hub"}, nil, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected bootstrap failure error")
		}
		if !strings.Contains(err.Error(), "launchctl bootstrap") || !strings.Contains(err.Error(), "Input/output error") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("loaded node without plist propagates kickstart error when kickstart fails", func(t *testing.T) {
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			switch cmd {
			case "launchctl print gui/501/com.collie.node":
				return []byte("state = running"), nil
			case "launchctl kickstart -k gui/501/com.collie.node":
				return []byte("permission denied"), errors.New("exit status 1")
			default:
				return nil, errors.New("unexpected cmd: " + cmd)
			}
		}

		err := runServiceRestart(serviceRestartOptions{Target: "node"}, nil, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected kickstart error")
		}
		if !strings.Contains(err.Error(), "launchctl kickstart -k gui/501/com.collie.node failed") || !strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestServiceRestartUnmanagedFallback(t *testing.T) {
	saveServiceRestartSeams(t)

	t.Run("linux without systemd inspects hub.pid and addr without killing anything", func(t *testing.T) {
		serviceGOOS = "linux"
		home := t.TempDir()
		serviceHomeDir = func() (string, error) { return home, nil }
		collieHome := filepath.Join(home, ".collie")
		if err := os.MkdirAll(collieHome, 0o700); err != nil {
			t.Fatal(err)
		}
		hubPIDPath := filepath.Join(collieHome, "hub.pid")
		if err := os.WriteFile(hubPIDPath, []byte("4242\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(collieHome, "addr"), []byte("127.0.0.1:7788\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		servicePIDAlive = func(pid int) bool { return pid == 4242 }
		var restartCalled bool
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if len(args) > 1 && args[1] == "restart" {
				restartCalled = true
			}
			return []byte("Failed to connect to bus: No such file or directory"), errors.New("exit status 1")
		}

		var textOut bytes.Buffer
		if err := runServiceRestart(serviceRestartOptions{Target: "auto"}, nil, &textOut); err != nil {
			t.Fatalf("unmanaged fallback should not fail: %v", err)
		}
		if restartCalled {
			t.Fatal("unmanaged fallback must never invoke systemctl restart")
		}
		for _, want := range []string{"No managed systemd --user", "will not kill unmanaged processes", hubPIDPath, "pid 4242", "running", "127.0.0.1:7788"} {
			if !strings.Contains(textOut.String(), want) {
				t.Fatalf("unmanaged output missing %q:\n%s", want, textOut.String())
			}
		}

		var jsonOut bytes.Buffer
		if err := runServiceRestart(serviceRestartOptions{Target: "auto", JSON: true}, nil, &jsonOut); err != nil {
			t.Fatalf("unmanaged json failed: %v", err)
		}
		var rep serviceRestartReport
		if err := json.Unmarshal(jsonOut.Bytes(), &rep); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, jsonOut.String())
		}
		if !rep.OK || rep.Managed || rep.Manager != "none" || len(rep.Services) != 0 || len(rep.Unmanaged) != 1 {
			t.Fatalf("unexpected unmanaged report: %+v", rep)
		}
		u := rep.Unmanaged[0]
		if u.Kind != "hub" || u.Source != "pidfile" || u.PID != 4242 || !u.Alive || u.Addr != "127.0.0.1:7788" || u.Path != hubPIDPath {
			t.Fatalf("unexpected unmanaged entry: %+v", u)
		}
	})

	t.Run("unmanaged hub.lock fallback when hub.pid is absent and stale pid detected", func(t *testing.T) {
		serviceGOOS = "linux"
		home := t.TempDir()
		serviceHomeDir = func() (string, error) { return home, nil }
		collieHome := filepath.Join(home, ".collie")
		if err := os.MkdirAll(collieHome, 0o700); err != nil {
			t.Fatal(err)
		}
		lockPath := filepath.Join(collieHome, hubLockFilename)
		if err := os.WriteFile(lockPath, []byte("pid=5150 addr=127.0.0.1:7799 started=2026-12-29T00:00:00Z\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Invalid node.pid must be ignored gracefully without panicking.
		if err := os.WriteFile(filepath.Join(collieHome, "node.pid"), []byte("not-a-pid\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		servicePIDAlive = func(pid int) bool { return false }
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("not-found\n"), nil
		}

		var out bytes.Buffer
		if err := runServiceRestart(serviceRestartOptions{Target: "auto"}, nil, &out); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, want := range []string{"hub.lock", "pid 5150", "not running / stale", "127.0.0.1:7799"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("output missing %q:\n%s", want, out.String())
			}
		}
	})

	t.Run("no managed service and no pidfile gives clean actionable hint", func(t *testing.T) {
		serviceGOOS = "darwin"
		home := t.TempDir()
		serviceHomeDir = func() (string, error) { return home, nil }
		serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("Could not find service"), errors.New("exit status 113")
		}

		var out bytes.Buffer
		if err := runServiceRestart(serviceRestartOptions{Target: "auto"}, nil, &out); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, want := range []string{"No managed launchd", "No pidfile found", "install it as a managed background service"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("output missing %q:\n%s", want, out.String())
			}
		}
	})
}

func TestServiceRestartManagedSessionGuardrail(t *testing.T) {
	saveServiceRestartSeams(t)

	serviceGOOS = "linux"
	home := t.TempDir()
	serviceHomeDir = func() (string, error) { return home, nil }
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unitDir, "collie-hub.service"), []byte("[Service]\nExecStart=collie serve\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var calls []string
	serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		cmd := name + " " + strings.Join(args, " ")
		calls = append(calls, cmd)
		if strings.Contains(cmd, "show -p LoadState") {
			return []byte("not-found\n"), nil
		}
		return nil, nil
	}

	// All managed session markers must block live restarts before touching systemctl/launchctl.
	for _, tc := range []struct {
		name    string
		env     []string
		wantKey string
	}{
		{"HERDR_PANE_ID", []string{"HERDR_PANE_ID=w1:p3"}, "HERDR_PANE_ID"},
		{"COLLIE_ROUTER=1", []string{"COLLIE_ROUTER=1"}, "COLLIE_ROUTER"},
		{"COLLIE_ROUTER=true", []string{"COLLIE_ROUTER=true"}, "COLLIE_ROUTER"},
		{"COLLIE_WORKER", []string{"COLLIE_WORKER=feat-worker"}, "COLLIE_WORKER"},
		{"HERDR_AGENT", []string{"HERDR_AGENT=codex"}, "HERDR_AGENT"},
	} {
		t.Run("blocks live restart when "+tc.name+" is set", func(t *testing.T) {
			calls = nil
			err := runServiceRestart(serviceRestartOptions{Target: "hub"}, tc.env, &bytes.Buffer{})
			if err == nil {
				t.Fatalf("expected guardrail error for %s", tc.name)
			}
			for _, want := range []string{"refusing to restart", tc.wantKey, "host terminal", "--dry-run"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("guardrail error missing %q: %v", want, err)
				}
			}
			if len(calls) != 0 {
				t.Fatalf("blocked live restart must not invoke any service command, got %v", calls)
			}
		})
	}

	// Dry-run IS allowed inside a guarded pane as a read-only preview.
	t.Run("allows dry-run preview inside HERDR_PANE_ID pane", func(t *testing.T) {
		calls = nil
		var out bytes.Buffer
		env := []string{"HERDR_PANE_ID=w2:p9"}
		if err := runServiceRestart(serviceRestartOptions{Target: "auto", DryRun: true, JSON: true}, env, &out); err != nil {
			t.Fatalf("dry-run inside guarded pane should succeed: %v", err)
		}
		var rep serviceRestartReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out.String())
		}
		if !rep.OK || !rep.DryRun || !rep.GuardActive || rep.GuardEnv != "HERDR_PANE_ID" {
			t.Fatalf("expected guard metadata in dry-run report: %+v", rep)
		}
		if !strings.Contains(rep.Hint, "HERDR_PANE_ID") || !strings.Contains(rep.Hint, "host terminal") {
			t.Fatalf("expected host-terminal note in dry-run hint: %q", rep.Hint)
		}
		for _, c := range calls {
			if strings.Contains(c, "restart") {
				t.Fatalf("dry-run must not call restart, got %v", calls)
			}
		}
	})

	// Falsy / benign env vars must NOT trigger the guardrail.
	t.Run("benign and falsy markers allow live restart", func(t *testing.T) {
		calls = nil
		benignEnv := []string{
			"HERDR_PANE_ID=   ",
			"COLLIE_ROUTER=0",
			"COLLIE_WORKER=false",
			"HERDR_AGENT=none",
			"COLLIE_HOME=" + filepath.Join(home, ".collie"),
		}
		if err := runServiceRestart(serviceRestartOptions{Target: "hub"}, benignEnv, &bytes.Buffer{}); err != nil {
			t.Fatalf("benign env should allow live restart: %v", err)
		}
		if !reflect.DeepEqual(calls, []string{"systemctl --user restart collie-hub"}) {
			t.Fatalf("calls = %v", calls)
		}
	})
}

func TestCLIRestartAndServiceRestartWrapperEntrypoints(t *testing.T) {
	saveServiceRestartSeams(t)

	serviceGOOS = "linux"
	home := t.TempDir()
	serviceHomeDir = func() (string, error) { return home, nil }
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unitDir, "collie-hub.service"), []byte("[Service]\nExecStart=collie serve\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Guardrail enforced through top-level cliRestart and cliService("restart").
	serviceEnviron = func() []string { return []string{"HERDR_PANE_ID=p42"} }
	serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		t.Fatalf("unexpected service command while blocked: %s %v", name, args)
		return nil, nil
	}
	if err := cliRestart([]string{"--service", "hub"}); err == nil || !strings.Contains(err.Error(), "HERDR_PANE_ID") {
		t.Fatalf("cliRestart inside pane should error with HERDR_PANE_ID, got: %v", err)
	}
	if err := cliService([]string{"restart", "--service", "hub"}); err == nil || !strings.Contains(err.Error(), "HERDR_PANE_ID") {
		t.Fatalf("cliService restart inside pane should error with HERDR_PANE_ID, got: %v", err)
	}

	// Outside pane, both entrypoints execute the same systemctl restart path.
	serviceEnviron = func() []string { return []string{"PATH=/usr/bin:/bin"} }
	var calls []string
	serviceRunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil, nil
	}
	if err := cliRestart([]string{"--service", "hub"}); err != nil {
		t.Fatalf("cliRestart failed: %v", err)
	}
	if err := cliService([]string{"restart", "--service", "hub"}); err != nil {
		t.Fatalf("cliService restart failed: %v", err)
	}
	want := []string{
		"systemctl --user restart collie-hub",
		"systemctl --user restart collie-hub",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}
