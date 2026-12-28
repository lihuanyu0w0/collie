package collie

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCoreStateMapping(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"idle", "idle"},
		{"working", "working"},
		{"done", "done"},
		{"blocked", "blocked"},
		{"error", "blocked"},
		{"", ""},
		{"weird", "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got := coreAgentState(coreTerminal{Status: &coreStatus{State: tc.in}})
			if got != tc.want {
				t.Fatalf("state %q = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestCoreSessionIDParsing(t *testing.T) {
	tm := coreTerminal{Foreground: &coreForeground{Argv: []string{
		"claude", "--session-id", "f05a9bc2-b4e2-44e0-bb88-38fa859319f4",
	}}}
	kind, id := coreSessionID(tm)
	if kind != "id" || id != "f05a9bc2-b4e2-44e0-bb88-38fa859319f4" {
		t.Fatalf("session = %q/%q", kind, id)
	}

	tm2 := coreTerminal{Foreground: &coreForeground{Argv: []string{"claude", "--session-id=abcdef01-2345-6789-abcd-ef0123456789"}}}
	if _, id := coreSessionID(tm2); id != "abcdef01-2345-6789-abcd-ef0123456789" {
		t.Fatalf("equals form not parsed: %q", id)
	}
}

func TestCorePaneAgentShape(t *testing.T) {
	tm := coreTerminal{
		Address: "t7",
		Title:   "worker",
		Cwd:     "/tmp",
		Cols:    100,
		Rows:    30,
		Labels: map[string]string{
			coreLabelSpace: "sp1", coreLabelTab: "tb1",
			coreLabelName: "my-agent",
		},
		Status:     &coreStatus{State: "working", App: "claude-code"},
		StatusMS:   123,
		Foreground: &coreForeground{PID: 9, Cwd: "/tmp", Argv: []string{"claude"}},
	}
	p := corePane(tm)
	if p.ID != "t7" || p.WorkspaceID != "sp1" || p.TabID != "tb1" {
		t.Fatalf("pane ids wrong: %+v", p)
	}
	if p.Agent == nil || *p.Agent != "claude" {
		t.Fatalf("agent kind = %v", p.Agent)
	}
	if p.AgentStatus != "working" || p.Revision != 123 {
		t.Fatalf("status/revision wrong: %+v", p)
	}
	if p.Title == nil || *p.Title != "worker" {
		t.Fatalf("title = %v", p.Title)
	}

	a := coreAgent(tm)
	if a.PaneID != "t7" || a.Name == nil || *a.Name != "my-agent" {
		t.Fatalf("agent name shape wrong: %+v", a)
	}
	if !coreIsAgent(tm) {
		t.Fatal("claude terminal must be an agent")
	}
}

func TestDefaultSocketPreference(t *testing.T) {
	home := t.TempDir()
	core := filepath.Join(home, coreSocketRelDir, coreSocketFile)
	if err := os.MkdirAll(filepath.Dir(core), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := defaultHerdrSocketPath(home); got != filepath.Join(home, ".config", "herdr", "herdr.sock") {
		t.Fatalf("without core socket should fall back to legacy path, got %s", got)
	}
	if err := os.WriteFile(core, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := defaultHerdrSocketPath(home); got != core {
		t.Fatalf("core socket should win, got %s want %s", got, core)
	}
}

// fakeCoreServer speaks just enough JSON-RPC for the adapter: hello probe and
// terminal.list, plus records the methods it receives.
func fakeCoreServer(t *testing.T, socket string) (methods *[]string, done chan struct{}) {
	t.Helper()
	_ = os.Remove(socket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	done = make(chan struct{})
	seen := &[]string{}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				close(done)
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewScanner(c)
				r.Buffer(make([]byte, 1<<20), 1<<20)
				for r.Scan() {
					var req map[string]any
					if err := json.Unmarshal(r.Bytes(), &req); err != nil {
						continue
					}
					m, _ := req["method"].(string)
					id, _ := req["id"].(string)
					*seen = append(*seen, m)
					var result any
					switch m {
					case "hello":
						result = map[string]any{"generation": 1, "version": "0.1.23"}
					case "terminal.list":
						result = map[string]any{"terminals": []map[string]any{{
							"address": "t9", "state": "live", "title": "x", "cwd": "/tmp",
							"labels":     map[string]string{coreLabelSpace: "spx", coreLabelTab: "tbx"},
							"status":     map[string]any{"state": "idle", "app": "claude-code"},
							"foreground": map[string]any{"pid": 1, "argv": []string{"claude"}},
							"cols":       80, "rows": 24,
						}}}
					case "terminal.send":
						result = map[string]any{"turn": 1, "status": "idle"}
					case "terminal.keys":
						result = map[string]any{"turn": 1, "status": "idle"}
					default:
						result = map[string]any{}
					}
					out := map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
					b, _ := json.Marshal(out)
					_, _ = c.Write(append(b, '\n'))
				}
			}(conn)
		}
	}()
	return seen, done
}

func TestCoreAdapterWorkspaceListAndDedupeEnter(t *testing.T) {
	socket := "/tmp/collie-core-adapter-test.sock"
	seen, _ := fakeCoreServer(t, socket)
	h := newUnixHerdrConn(herdrDialConfig{Socket: socket})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	raw, err := h.callOnce(ctx, "workspace.list", nil)
	if err != nil {
		t.Fatalf("workspace.list: %v", err)
	}
	var ws struct {
		Workspaces []Workspace `json:"workspaces"`
	}
	if err := json.Unmarshal(raw, &ws); err != nil {
		t.Fatal(err)
	}
	if len(ws.Workspaces) != 1 || ws.Workspaces[0].ID != "spx" {
		t.Fatalf("unexpected workspaces: %+v", ws.Workspaces)
	}

	// send_text submits via terminal.send; the legacy extra enter must be
	// coalesced and must not produce a terminal.keys call.
	if _, err := h.callOnce(ctx, "pane.send_text", map[string]any{
		"pane_id": "t9", "text": "hello",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.callOnce(ctx, "pane.send_keys", map[string]any{
		"pane_id": "t9", "keys": []string{"enter"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, m := range *seen {
		if m == "terminal.keys" {
			t.Fatalf("extra enter should be deduped, server saw keys: %v", *seen)
		}
	}

	// One-shot: a second independent Enter must be delivered.
	if _, err := h.callOnce(ctx, "pane.send_keys", map[string]any{
		"pane_id": "t9", "keys": []string{"enter"},
	}); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, m := range *seen {
		if m == "terminal.keys" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("second enter should pass once, got terminal.keys count=%d", count)
	}
}
