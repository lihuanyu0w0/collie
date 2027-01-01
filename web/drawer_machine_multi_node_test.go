package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDrawerMachineMultiNode(t *testing.T) {
	t.Parallel()

	workerBaseBytes, err := os.ReadFile(filepath.Join("js", "18-worker-drawer.js"))
	if err != nil {
		t.Fatalf("read 18-worker-drawer.js: %v", err)
	}
	workerMetaBytes, err := os.ReadFile(filepath.Join("js", "18c-worker-drawer-screen-meta.js"))
	if err != nil {
		t.Fatalf("read 18c-worker-drawer-screen-meta.js: %v", err)
	}
	workerJSBytes := append(append([]byte(nil), workerBaseBytes...), workerMetaBytes...)
	workerJS := string(workerJSBytes)
	if !strings.Contains(workerJS, "wdLastStatusCtx = { status, isLive, activePane, supW, lastErr, retryCount, kind, archived: !!(__S.wdArchiveOnly && !supW), aborted, machineLabel };") {
		t.Fatalf("syncWorkerDrawerMeta must pass machineLabel and supW in wdLastStatusCtx")
	}

	tmpDir := t.TempDir()
	workerJSPath := filepath.Join(tmpDir, "18-worker-drawer.js")
	if err := os.WriteFile(workerJSPath, workerJSBytes, 0o600); err != nil {
		t.Fatalf("write temp 18-worker-drawer.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const src = fs.readFileSync(process.argv[1], "utf8");

function extractFn(name) {
  const marker = "function " + name + "(";
  const start = src.indexOf(marker);
  assert.ok(start >= 0, "missing function " + name);
  let i = src.indexOf("{", start);
  assert.ok(i >= 0, "missing body for " + name);
  let depth = 0;
  for (; i < src.length; i++) {
    if (src[i] === "{") depth++;
    else if (src[i] === "}") {
      depth--;
      if (depth === 0) return src.slice(start, i + 1);
    }
  }
  throw new Error("unterminated function " + name);
}

const esc = (s) => String(s ?? "")
  .replace(/&/g, "&amp;")
  .replace(/</g, "&lt;")
  .replace(/>/g, "&gt;")
  .replace(/"/g, "&quot;");

const wdStatusEl = { className: "", title: "", _html: "" };
const __S = { state: { machines: [] } };
const machineDisplay = (m) => (String(m?.alias || "").trim()) || (m?.name || "") || "";
const machineName = (id) => {
  const m = (__S.state.machines || []).find((x) => x.id === (id || ""));
  if (!m) return id || "本机";
  return m.hub ? (m.name || id) : (machineDisplay(m) || m.name || id);
};

const ctx = {
  __S,
  wdStatusEl,
  wdLastStatusCtx: null,
  wdHeaderRawModel: "gemini-neon",
  wdHeaderModel: "Gemini Neon",
  wdHeaderEffort: "high",
  wdHeaderModelInfo: null,
  esc,
  machineName,
  blockedWorkerLabel: () => "待确认",
  formatWorkerRetryStatusLabel: (s) => s === "working" ? "工作中" : (s === "done" ? "已完成" : s),
  wdShortErrText: (e) => String(e || ""),
  renderEngineModelBadge: ({ model, effort }) => {
    const label = [model, effort].filter(Boolean).join(" · ");
    return {
      html: '<span class="eng-meta">' + esc(label) + '</span>',
      tip: label,
    };
  },
  setHTML: (el, html) => { el._html = html; },
  syncWdErrBanner: () => {},
};
vm.createContext(ctx);
vm.runInContext(
  extractFn("wdDrawerMachineLabel") + "\n" + extractFn("syncWdStatusLine"),
  ctx
);

const renderFor = (workerMach, status = "working") => {
  const label = ctx.wdDrawerMachineLabel(workerMach, __S.state.machines);
  ctx.wdLastStatusCtx = { status, isLive: true, lastErr: "", retryCount: 0, kind: "agy", archived: false, aborted: false, machineLabel: label };
  ctx.syncWdStatusLine(ctx.wdLastStatusCtx);
  return { label, html: wdStatusEl._html, title: wdStatusEl.title };
};

// 1. Single-node (0 or 1 machines): hidden, no extra separator dot.
__S.state.machines = [];
let r = renderFor("");
assert.equal(r.label, "");
assert.ok(!r.html.includes("wd-status-machine"), "0 machines must hide machine name");
assert.ok(!r.html.endsWith("·</span></span>"), "no trailing dot");

__S.state.machines = [{ id: "", name: "hub", local: true, online: true }];
r = renderFor("");
assert.equal(r.label, "");
assert.ok(!r.html.includes("wd-status-machine"), "single machine must hide machine name");
assert.equal((r.html.match(/wd-status-sep/g) || []).length, 1, "only status·model separator on single machine");
assert.ok(!r.title.includes("hub"), "title must not include machine name on single machine");

// 2. Multi-node: local hub (empty/omitted), remote node, alias priority, federated hub.
__S.state.machines = [
  { id: "", name: "hub", local: true, online: true },
  { id: "ws-1", name: "workstation", alias: "ws", online: true },
  { id: "hub2@mac", name: "hub2 · mac", hub: true, online: true },
];

r = renderFor("");
assert.equal(r.label, "hub");
assert.ok(r.html.includes('<span class="wd-status-sep" aria-hidden="true">·</span><span class="wd-status-machine">hub</span>'));
assert.ok(r.title.endsWith(" · hub"));

// Switch to remote worker with alias.
r = renderFor("ws-1");
assert.equal(r.label, "ws");
assert.ok(r.html.includes('<span class="wd-status-machine">ws</span>'));
assert.ok(!r.html.includes('>hub<'), "switching worker must immediately replace machine name");

// Switch to federated hub worker.
r = renderFor("hub2@mac");
assert.equal(r.label, "hub2 · mac");
assert.ok(r.html.includes('<span class="wd-status-machine">hub2 · mac</span>'));

// Switch back to omitted/undefined machine on hub-present fleet -> resolves to hub.
r = renderFor(undefined, "done");
assert.equal(r.label, "hub");
assert.ok(r.html.includes('<span class="wd-status-machine">hub</span>'));

// 3. Missing machine field when no local empty-id entry exists -> empty, zero orphan dot.
__S.state.machines = [
  { id: "node-a", name: "hub", online: true },
  { id: "node-b", name: "workstation", online: true },
];
r = renderFor(undefined);
assert.equal(r.label, "");
assert.ok(!r.html.includes("wd-status-machine"), "missing machine with no matching entry must stay hidden");
assert.equal((r.html.match(/wd-status-sep/g) || []).length, 1, "no dangling separator dot when machine is missing");

r = renderFor("");
assert.equal(r.label, "");
assert.ok(!r.html.includes("wd-status-machine"), "empty machine with no empty-id entry must stay hidden");
assert.equal((r.html.match(/wd-status-sep/g) || []).length, 1, "no dangling separator dot for empty machine");

// Empty name on matching entry -> no dangling dot.
__S.state.machines = [
  { id: "", name: "", alias: "", local: true, online: true },
  { id: "node-b", name: "workstation", online: true },
];
r = renderFor("");
assert.equal(r.label, "");
assert.equal((r.html.match(/wd-status-sep/g) || []).length, 1, "no dangling separator dot when matched machine name is empty");
`
	if out, err := runNodeScript(t, ".", script, workerJSPath); err != nil {
		t.Fatalf("node drawer machine test failed: %v\n%s", err, out)
	}

	// Verify CSS truncation rule exists in both source CSS and demo bundle.
	cssWant := ".wd-head .wd-meta .wd-status-machine { flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }"
	if !strings.Contains(string(AppCSS()), cssWant) {
		t.Errorf("AppCSS missing shrinkable .wd-status-machine rule")
	}
	demoCSS, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	if !strings.Contains(string(demoCSS), cssWant) {
		t.Errorf("docs/demo/app.css missing shrinkable .wd-status-machine rule")
	}
}
