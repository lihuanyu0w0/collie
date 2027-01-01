package web

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestStructuredWorkerErrorBoundaryFourCategories(t *testing.T) {
	t.Parallel()

	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("filepath.Abs(..): %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const root = process.argv[1];
const bundle = require(path.join(root, "scripts", "web-bundle.cjs"));
const webAppSrc = bundle.readWebAppJS(root);
const demoAppSrc = fs.readFileSync(path.join(root, "docs", "demo", "app.js"), "utf8");

for (const [label, src] of [["web/app.js", webAppSrc], ["docs/demo/app.js", demoAppSrc]]) {
  assert.equal(src.includes("WORKER_ERR_CHATTER"), false, label + " must not retain WORKER_ERR_CHATTER string blacklist");
  const m = src.match(/const CHATTER =[\s\S]*?const isSubstantiveUnread = \(e\) => \{[\s\S]*?\n  \};/);
  assert.ok(m, label + " must contain structured event filter block");

  const api = vm.runInNewContext(
    "(function(){\nconst ROUTER = 'collie';\n" + m[0] +
    "\nreturn { isPeerEventRef, isWorkerEventRef, isWorkerErrorEvent, workerChatter, isHiddenSuperEntry, isSubstantiveUnread };\n})()"
  );

  // Category 1: Router / Hub / System errors -> MUST stay visible and substantive unread.
  const routerSystemErrs = [
    { id: "r1", role: "event", ref: "collie", tone: "error", text: "Collie 终端连续投递超时（可能已卡死）" },
    { id: "r2", role: "event", ref: "collie", tone: "error", text: "Collie 出错了：API Error: 401 Unauthorized" },
    { id: "r3", role: "event", ref: "collie-next-1735700000", tone: "error", text: "Handover router failed" },
    { id: "r4", role: "event", ref: "collie-dream", tone: "error", text: "Dream job error" },
    { id: "r5", role: "event", ref: "", tone: "error", text: "这次整理记忆没有完成，Collie 先醒过来了" },
    { id: "r6", role: "event", ref: "mem-guard", tone: "error", text: "主机内存告急：可用内存低于阈值" },
    { id: "r7", role: "event", ref: "h:hist_42", tone: "error", text: "History error notice" },
    { id: "r8", role: "event", ref: "system", tone: "error", text: "System-wide alert" },
    { id: "r9", role: "event", ref: "hub", tone: "error", text: "Hub runtime error" },
  ];
  for (const ev of routerSystemErrs) {
    assert.equal(api.isWorkerErrorEvent(ev), false, label + " router/system must not match worker error: " + ev.id);
    assert.equal(api.isHiddenSuperEntry(ev), false, label + " router/system must stay visible: " + ev.id);
    assert.equal(api.isSubstantiveUnread(ev), true, label + " router/system remains substantive unread: " + ev.id);
  }

  // Category 2: External CI / Forge notifications (gitforge.go:1132 Ref=it.URL) -> MUST stay visible.
  const forgeErrs = [
    { id: "f1", role: "event", ref: "https://github.com/org/repo/actions/runs/123456", tone: "error", text: "[GitHub · CI] org/repo: test failed https://github.com/org/repo/actions/runs/123456" },
    { id: "f2", role: "event", ref: "https://gitlab.example.com/group/proj/-/pipelines/99", tone: "error", text: "[GitLab · CI] group/proj: pipeline failed" },
    { id: "f3", role: "event", ref: "http://ci.local/builds/7", tone: "error", text: "[CI] build #7 failed" },
    { id: "f4", role: "event", ref: "github:org/repo#42", tone: "error", text: "[GitHub · CI] org/repo#42 failed" },
    { id: "f5", role: "event", ref: "org/repo#42", tone: "error", text: "[Forge · CI] org/repo#42 failed" },
    { id: "f6", role: "event", ref: "github", tone: "error", text: "[GitHub · CI] workflow failed" },
    { id: "f7", role: "event", ref: "gitlab", tone: "error", text: "[GitLab · CI] pipeline failed" },
  ];
  for (const ev of forgeErrs) {
    assert.equal(api.isWorkerErrorEvent(ev), false, label + " forge CI must not match worker error: " + ev.id);
    assert.equal(api.isHiddenSuperEntry(ev), false, label + " forge CI must stay visible: " + ev.id);
    assert.equal(api.isSubstantiveUnread(ev), true, label + " forge CI remains substantive unread: " + ev.id);
  }

  // Category 3: Peer alerts -> MUST stay visible.
  const peerErrs = [
    { id: "p1", role: "event", ref: "peer:p_alice", tone: "error", text: "Alice 连接鉴权失败" },
    { id: "p2", role: "event", ref: "peer:p_alice:t_1", tone: "error", text: "Alice 协查投递失败" },
    { id: "p3", role: "event", ref: "peer-req:req_1", tone: "error", text: "好狗友申请异常" },
    { id: "p4", role: "event", ref: "peer-bc:bc_1", tone: "error", text: "狗友圈广播失败" },
    { id: "p5", role: "event", ref: "peers:migrate", tone: "error", text: "换址同步部分失败" },
  ];
  for (const ev of peerErrs) {
    assert.equal(api.isWorkerErrorEvent(ev), false, label + " peer alert must not match worker error: " + ev.id);
    assert.equal(api.isHiddenSuperEntry(ev), false, label + " peer alert must stay visible: " + ev.id);
    assert.equal(api.isSubstantiveUnread(ev), true, label + " peer alert remains substantive unread: " + ev.id);
  }

  // Category 4: Single Worker tone="error" events -> MUST be muted structurally (0 regex dependence).
  const workerErrs = [
    { id: "w1", role: "event", ref: "wk-stuck", worker_id: "w_42", tone: "error", text: "Worker wk-stuck 终端连续投递超时（可能已卡死）" },
    { id: "w2", role: "event", ref: "wk-stuck", tone: "error", text: "Worker wk-stuck 终端连续投递超时（可能已卡死）" },
    { id: "w3", role: "event", ref: "wk-1", tone: "error", text: "wk-1 出错了：API Error: 502 Bad Gateway" },
    { id: "w4", role: "event", ref: "wk-1", tone: "error", text: "wk-1 的 codex 没有跑起来（或已退出），任务没发出去" },
    { id: "w5", role: "event", ref: "build_fix_2", tone: "error", text: "Novel English worker failure never seen before" },
    { id: "w6", role: "event", ref: "", worker_id: "w_99", tone: "error", text: "Worker failure identified solely by worker_id" },
  ];
  for (const ev of workerErrs) {
    assert.equal(api.isWorkerErrorEvent(ev), true, label + " worker error must be muted: " + ev.id);
    assert.equal(api.isHiddenSuperEntry(ev), true, label + " worker error must be hidden: " + ev.id);
    assert.equal(api.isSubstantiveUnread(ev), false, label + " worker error must not bump unread: " + ev.id);
  }

  // Non-error worker events (spawn dispatch bar & non-chatter blocked) stay visible.
  assert.equal(api.isHiddenSuperEntry({ id: "w_sp", role: "event", ref: "wk-1", worker_id: "w_1", tone: "spawn", text: "派出 wk-1（codex）：跑测试" }), false, label + " spawn stays visible");
  assert.equal(api.isHiddenSuperEntry({ id: "w_blk", role: "event", ref: "wk-1", worker_id: "w_1", tone: "blocked", text: "wk-1 卡在权限确认" }), false, label + " non-chatter blocked stays visible");

  // Worker drawer & status resolution preserve circuit-break error status and last_error
  // even while the underlying live pane reports idle/done.
  const fnMatch = src.match(/const isErrorLikeStatus[\s\S]*?function effectiveAgentLastError\(v, supW = null\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(fnMatch, label + " worker status/lastError helpers present");
  const wApi = vm.runInNewContext(
    "(function(){\nconst ROUTER = 'collie';\nconst findWorkerForAgent = () => null;\n" +
    fnMatch[0] +
    "\nreturn { resolveEffectiveWorkerStatus, effectiveAgentLastError };\n})()"
  );
  const circuitW = { name: "wk-stuck", status: "error", ended: false, last_error: "终端连续投递超时，已暂停投递：i/o timeout" };
  assert.equal(wApi.resolveEffectiveWorkerStatus(circuitW, { status: "idle" }), "error", label + " live circuit-broken worker stays in error status");
  assert.equal(wApi.effectiveAgentLastError({ status: "idle" }, circuitW), circuitW.last_error, label + " worker drawer reads last_error");
}
console.log("ok");
`
	out, err := runNodeScript(t, ".", script, repoRoot)
	if err != nil {
		t.Fatalf("structured worker error boundary check failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ok") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
}
