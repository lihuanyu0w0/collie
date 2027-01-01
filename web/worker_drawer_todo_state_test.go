package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerDrawerReusesAgentStateTodo(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	workerJSPath := filepath.Join(tmpDir, "app-worker.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.WriteFile(workerJSPath, AppWorkerJS(), 0o600); err != nil {
		t.Fatalf("write app-worker.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const drawerSrc = fs.readFileSync(path.join(process.cwd(), "js", "18-worker-drawer.js"), "utf8");
const lifeSrc = fs.readFileSync(path.join(process.cwd(), "js", "18e-worker-drawer-lifecycle.js"), "utf8");

assert.ok(drawerSrc.includes("function extractAgentStateTodo("), "missing extractAgentStateTodo helper");
assert.ok(drawerSrc.includes("extractAgentStateTodo(resolveWorkerContext?.()?.liveAgent || null)"), "extractWorkerTodos must fall back to liveAgent.todo");
assert.ok(drawerSrc.includes("wdTodosState?.items?.length || wdTodosState?.total > 0"), "renderWdPeekNote must keep ring visible for summary-only todo");
assert.ok(lifeSrc.includes("syncWorkerTodoUI(extractAgentStateTodo(initCtx.liveAgent || initCtx.livePane))"), "openWorkerDrawer cold open must seed AgentView.todo");

const i18n = { tx: (_k, fb, vars) => String(fb || "").replace(/\{(\w+)\}/g, (_, k) => vars?.[k] ?? "") };
const fn = new Function("tx", "resolveWorkerContext", "parseWorkerTodoMsg",
  drawerSrc.slice(drawerSrc.indexOf("function extractAgentStateTodo("), drawerSrc.indexOf("function wdDrawerMachineLabel(")) +
  "\nreturn { extractAgentStateTodo, extractWorkerTodos };"
);

let mockCtx = { liveAgent: { todo: { done: 1, total: 4, step: 2, current: "Run checks" } } };
const api = fn(i18n.tx, () => mockCtx, () => null);
const got = api.extractWorkerTodos([], null);
assert.deepEqual(got, { items: [], done: 1, total: 4, displayStep: 2, activeTitle: "Run checks" });

mockCtx = { liveAgent: { todo: { done: 3, total: 3 } } };
assert.deepEqual(api.extractAgentStateTodo(mockCtx.liveAgent), {
  items: [], done: 3, total: 3, displayStep: 3, activeTitle: "全部步骤已完成",
});

assert.equal(api.extractAgentStateTodo({ todo: { done: 0, total: 0 } }), null);
assert.equal(api.extractAgentStateTodo(null), null);
console.log("ok");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join(".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node assertion failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "ok") {
		t.Fatalf("unexpected node output: %s", out)
	}
}
