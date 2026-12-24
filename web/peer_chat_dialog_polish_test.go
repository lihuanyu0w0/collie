package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPeerChatDialogPolishVM verifies the 1-on-1 Peer Chat Dialog redesign:
// safe Markdown rendering + XSS neutralization, graceful CSS-fade long-message
// collapse/expand, dual-tone borderless light/dark styling, de-duplicated
// avatars without self name/avatar gutter, clean permission/status header
// without message count, compact hover copy button, pill footer, and responsive
// desktop/mobile sizing across both web/ and docs/demo/.
func TestPeerChatDialogPolishVM(t *testing.T) {
	t.Parallel()

	appJS := string(AppJS())
	panelsJS := string(AppPanelsJS())
	appCSS := string(AppCSS())
	i18nBytes, err := rawFS.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	demoPanelsBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app-panels.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app-panels.js: %v", err)
	}
	demoCSSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoI18nBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "i18n.js"))
	if err != nil {
		t.Fatalf("read docs/demo/i18n.js: %v", err)
	}

	// 1. Static CSS & JS contract parity between web/ and docs/demo/
	for _, pair := range []struct {
		name string
		src  string
	}{
		{"web/app-panels.js", panelsJS},
		{"docs/demo/app-panels.js", string(demoPanelsBytes)},
	} {
		for _, needle := range []string{
			"function renderPeerChatBodyHTML(",
			"md(s, { untrustedBasic: true })",
			"function peerHistorySubtitle(",
			"pm-chat-head",
			"pm-chat-foot",
			"pm-chat-stamp",
			"pm-chat-time-sep",
			"pm-hist-search-btn",
			"pm-hist-compose-btn",
		} {
			if !strings.Contains(pair.src, needle) {
				t.Fatalf("%s missing expected peer chat dialog contract %q", pair.name, needle)
			}
		}
		for _, retired := range []string{
			"function truncatePeerChatBody(",
			`class="pm-chat-who"`,
			`class="pm-chat-name"`,
			`tx("peer.historySubCount"`,
		} {
			if strings.Contains(pair.src, retired) {
				t.Fatalf("%s must not retain retired peer chat dialog markup %q", pair.name, retired)
			}
		}
	}

	for _, pair := range []struct {
		name string
		css  string
	}{
		{"web/app.css", appCSS},
		{"docs/demo/app.css", string(demoCSSBytes)},
	} {
		for _, needle := range []string{
			"--pm-chat-out-bg: #f4f4f2;",
			"--pm-chat-out-bg: #1f1f23;",
			"background: var(--bg);",
			"border: 1px solid var(--line);",
			"box-shadow: none;",
			"background: var(--fg); color: var(--bg);",
			"width: min(700px, 92vw);",
			"height: min(82dvh, 780px);",
			"width: 96vw;",
			"height: 90dvh;",
			".pm-chat-body.is-collapsed {",
			"mask-image: linear-gradient(to bottom, #000 58%, transparent 100%);",
			"-webkit-mask-image: linear-gradient(to bottom, #000 58%, transparent 100%);",
			"text-decoration: none;",
			".btn.pm-hist-search-btn {",
			".btn.pm-hist-compose-btn {",
			".pm-hist-av img:not(.av-bitmap)",
			".pm-chat-av img:not(.av-bitmap)",
			"filter: invert(1);",
		} {
			if !strings.Contains(pair.css, needle) {
				t.Fatalf("%s missing expected peer chat dialog CSS %q", pair.name, needle)
			}
		}
		for _, forbidden := range []string{
			"#e6f1eb",
			"#192922",
			"#1f6f4a",
			"#2a7b55",
			"#1f6b47",
		} {
			if strings.Contains(pair.css, forbidden) {
				t.Fatalf("%s must remain pure achromatic Collie monochrome without green %q", pair.name, forbidden)
			}
		}
		if peerCSSBytes, err := rawFS.ReadFile("css/04-integrations-peers.css"); err == nil && strings.Contains(string(peerCSSBytes), "#7fd1a3") {
			t.Fatalf("web/css/04-integrations-peers.css must remain pure monochrome without #7fd1a3")
		}
		if strings.Contains(pair.css, ".pm-chat-expand {\n") {
			start := strings.Index(pair.css, ".pm-chat-expand {")
			end := strings.Index(pair.css[start:], "}")
			rule := pair.css[start : start+end+1]
			if strings.Contains(rule, "text-decoration: underline") {
				t.Fatalf("%s .pm-chat-expand must not use text-decoration: underline", pair.name)
			}
		}
		// Ensure dark monochrome outgoing bubble token appears in both system media query and explicit data-theme="dark".
		if strings.Count(pair.css, "--pm-chat-out-bg: #1f1f23;") != 2 {
			t.Fatalf("%s must define dark monochrome peer chat token in both @media prefers-color-scheme:dark and :root[data-theme=\"dark\"]", pair.name)
		}
	}

	// 2. Bilingual i18n parity for peer.historySubAutoSend
	for _, pair := range []struct {
		name string
		src  string
	}{
		{"web/i18n.js", string(i18nBytes)},
		{"docs/demo/i18n.js", string(demoI18nBytes)},
	} {
		if n := strings.Count(pair.src, `"peer.historySubAutoSend":`); n != 2 {
			t.Fatalf("%s must define peer.historySubAutoSend in both zh & en (got %d)", pair.name, n)
		}
	}

	// 3. Behavioral Node VM verification
	tmpDir := t.TempDir()
	i18nPath := filepath.Join(tmpDir, "i18n.js")
	appPath := filepath.Join(tmpDir, "app.js")
	panelsPath := filepath.Join(tmpDir, "app-panels.js")
	if err := os.WriteFile(i18nPath, i18nBytes, 0o600); err != nil {
		t.Fatalf("write i18n.js: %v", err)
	}
	if err := os.WriteFile(appPath, []byte(appJS), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.WriteFile(panelsPath, []byte(panelsJS), 0o600); err != nil {
		t.Fatalf("write app-panels.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
process.on("unhandledRejection", () => {});

const i18nSrc = fs.readFileSync(process.argv[1], "utf8");
const appSrc = fs.readFileSync(process.argv[2], "utf8");
const panelsSrc = fs.readFileSync(process.argv[3], "utf8");

function makeClassList() {
  const set = new Set();
  return {
    add: (...cs) => cs.forEach((c) => c && set.add(c)),
    remove: (...cs) => cs.forEach((c) => set.delete(c)),
    toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
    contains: (c) => set.has(c),
  };
}

function makeEl(id = "") {
  const listeners = new Map();
  const attrs = new Map();
  const el = {
    id, tagName: "DIV", value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, open: false, tabIndex: 0,
    className: "", title: "", dataset: {}, classList: makeClassList(),
    scrollTop: 0, scrollHeight: 0, offsetLeft: 16, offsetWidth: 64, isConnected: true,
    style: { setProperty() {}, removeProperty() {} },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener() {},
    click() {
      for (const fn of listeners.get("click") || []) fn({ target: el, currentTarget: el, preventDefault() {}, stopPropagation() {} });
    },
    getAttribute(k) { return attrs.get(k) || ""; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    toggleAttribute(k, f) { const on = f === undefined ? !attrs.has(k) : !!f; if (on) attrs.set(k, ""); else attrs.delete(k); return on; },
    _buttons: [],
    querySelector(sel) {
      if (String(sel || "").startsWith("#")) return getEl(sel);
      if (String(sel || "").startsWith("[data-pm-hist-expand=")) {
        const m = /data-pm-hist-expand="([^"]+)"/.exec(sel);
        return el._buttons.find((b) => b.dataset.pmHistExpand === m?.[1]) || null;
      }
      return makeEl(id + " " + sel);
    },
    querySelectorAll(sel) {
      if (sel === "[data-pm-hist-expand]") {
        const out = [];
        const re = /data-pm-hist-expand="([^"]+)"/g;
        let m;
        while ((m = re.exec(el.innerHTML))) {
          const btn = makeEl("expand-" + m[1]);
          btn.dataset.pmHistExpand = m[1];
          out.push(btn);
        }
        el._buttons = out;
        return out;
      }
      if (sel === "[data-pm-hist-copy]") {
        const out = [];
        const re = /data-pm-hist-copy="([^"]+)"/g;
        let m;
        while ((m = re.exec(el.innerHTML))) {
          const btn = makeEl("copy-" + m[1]);
          btn.dataset.pmHistCopy = m[1];
          out.push(btn);
        }
        return out;
      }
      return [];
    },
    closest() { return null; },
    contains() { return false; },
    append() {}, appendChild() {}, remove() {}, after() {},
    focus() {},
    getAnimations() { return []; },
    getBoundingClientRect() { return { left: 100, top: 100, width: 680, height: 680, right: 780, bottom: 780 }; },
    showModal() { el.open = true; },
    close() { el.open = false; },
    showPopover() {}, hidePopover() {},
  };
  return el;
}

const bySel = new Map();
const getEl = (s) => {
  if (!bySel.has(s)) {
    const el = makeEl(s.startsWith("#") ? s.slice(1) : s);
    el.parentElement = makeEl(s + ":parent");
    bySel.set(s, el);
  }
  return bySel.get(s);
};
getEl("#int-modal").tagName = "DIALOG";

const longMarkdownBody = [
  "已完成本轮 **构建与回归巡检**，核心检查项如下：",
  "",
  "1. 检查 \x60go test -count=1 ./...\x60 覆盖全部子包，无偶发失败；",
  "2. 核对 [发布说明](https://example.com/releases/v1.5) 与版本号一致；",
  "3. 确认静态资源首屏 Gzip 体积保持在预算内；",
  "4. 核对暗色模式下的对比度与图标反色；",
  "5. 验证移动端窄屏 \x60390px\x60 下零横向溢出；",
  "6. 检查长消息折叠渐隐与收起交互流畅；",
  "7. 核实回执时间与送达状态对齐一致；",
  "8. 确认所有外部链接均附加 \x60noopener noreferrer\x60；",
  "9. 整理完待跟进清单并同步到协作频道。",
].join("\n");

const xssBody = [
  "请核查 \x60<script>alert('xss')</script>\x60 与 <script>alert(1)</script>",
  "<img src=x onerror=alert(2)> <svg onload=alert(3)></svg>",
  "恶意链接 [点我](javascript:alert(4)) 和安全链接 [文档](https://example.org/docs)",
].join("\n");

const mockPeers = {
  hub_id: "hub_me",
  hub_name: "我的 Collie 专属名",
  enabled: true,
  default_mode: "advise",
  addrs: ["http://198.51.100.1:7788"],
  peers: [
    { id: "nova", hub_id: "hub_nova", name: "Nova 的 Collie", mode: "advise", status: "active", auto_approve_send: true },
    { id: "echo", hub_id: "hub_echo", name: "Echo 的 Collie", mode: "notify", status: "active", auto_approve_send: false },
    { id: "old", hub_id: "hub_old", name: "Old 的 Collie", mode: "advise", status: "revoked_by_peer" },
  ],
  blocklist: [],
};

let copiedPayload = "";
const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, Object, Array, Number, String, Boolean,
  setTimeout, clearTimeout, setInterval: () => 1, clearInterval() {}, queueMicrotask, URL, URLSearchParams, TextDecoder, TextEncoder, Blob, Uint8Array, AbortController, Intl,
  atob: (s) => Buffer.from(s, "base64").toString("binary"),
  btoa: (s) => Buffer.from(s, "binary").toString("base64"),
  navigator: {
    language: "zh-CN", languages: ["zh-CN"], platform: "MacIntel", userAgent: "Mozilla/5.0", maxTouchPoints: 0,
    clipboard: { writeText: async (t) => { copiedPayload = t; }, readText: async () => "" },
  },
  location: { origin: "http://127.0.0.1:7788", hostname: "127.0.0.1", protocol: "http:", pathname: "/", search: "", hash: "#/collie", href: "http://127.0.0.1:7788/#/collie" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  innerWidth: 1440, innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; },
  cancelAnimationFrame() {},
  performance: { now: () => 1000 },
  crypto: { randomUUID: () => "peer-ui-polish-uuid" },
  CSS: { escape: (s) => String(s), supports: () => false },
  HTMLDialogElement: { prototype: {} },
  HTMLElement: { prototype: {} },
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  document: {
    documentElement: { lang: "zh-CN", dataset: {}, style: { setProperty() {} }, setAttribute() {}, getAttribute: () => "" },
    body: { classList: makeClassList(), dataset: {}, appendChild() {}, append() {}, removeChild() {} },
    head: { appendChild() {}, append() {} },
    hidden: false,
    hasFocus: () => true,
    activeElement: null,
    querySelector: (s) => getEl(s),
    querySelectorAll: () => [],
    getElementById: (id) => getEl("#" + id),
    createElement: (tag) => makeEl(tag),
    addEventListener() {},
  },
  fetch: async (url) => {
    const u = String(url);
    if (u.includes("/api/super/peers/nova/messages")) {
      const payload = {
        peer: mockPeers.peers[0],
        total: 128,
        has_more: false,
        messages: [
          { msg_id: "m5", peer_id: "nova", direction: "out", kind: "reply", title: "回归清单确认", body: longMarkdownBody, status: "delivered", created_at: "2026-12-24T05:42:00Z" },
          { msg_id: "m4", peer_id: "nova", direction: "in", kind: "fyi", title: "安全过滤测试", body: xssBody, status: "received", created_at: "2026-12-24T05:35:00Z" },
          { msg_id: "m3", peer_id: "nova", direction: "in", kind: "ask", title: "连续第二条追问", body: "顺手确认一下 \x60-race\x60 是否也跑过了？", status: "received", created_at: "2026-12-24T05:12:00Z" },
          { msg_id: "m2", peer_id: "nova", direction: "in", kind: "ask", title: "首条协查消息", body: "麻烦看下 **发版脚本** 里的 \x60scripts/demo.sh\x60：\n- 确认 bundle 顺序\n- 确认无遗漏", status: "received", created_at: "2026-12-24T05:10:00Z" },
          { msg_id: "m1", peer_id: "nova", direction: "out", kind: "fyi", title: "窗口知会", body: "今晚 **23:00** 开启验证窗口，详情见 [说明](https://example.com/window)。", status: "delivered", created_at: "2026-12-24T04:40:00Z" },
        ],
      };
      return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify(payload), json: async () => payload };
    }
    if (u.includes("/api/super/peers/echo/messages")) {
      const payload = { peer: mockPeers.peers[1], total: 1, has_more: false, messages: [] };
      return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify(payload), json: async () => payload };
    }
    if (u.includes("/api/super/peers/old/messages")) {
      const payload = { peer: mockPeers.peers[2], total: 0, has_more: false, messages: [] };
      return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify(payload), json: async () => payload };
    }
    return {
      ok: true, status: 200, headers: { get: () => "" },
      text: async () => JSON.stringify(u.includes("/api/super/peers") ? mockPeers : { ok: true }),
      json: async () => (u.includes("/api/super/peers") ? mockPeers : { ok: true }),
    };
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const marker = "  boot();\n})();";
vm.runInNewContext(
  appSrc.replace(marker, "  globalThis.__test = { openPeerModal, mountAppPanelsIfRegistered };\n})();"),
  ctx,
  { filename: "web/app.js" }
);
const panelsMarker = "  return __panelsExport;\n};";
vm.runInNewContext(
  panelsSrc.replace(panelsMarker, "  Object.assign(globalThis.__test, { enterPeerHistory, exitPeerHistory, isPeerChatBodyLong, peerHistorySubtitle });\n" + panelsMarker),
  ctx,
  { filename: "web/app-panels.js" }
);
ctx.__test.mountAppPanelsIfRegistered();
const T = ctx.__test;

(async () => {
  ctx.CollieI18n.setLang("zh");
  await T.openPeerModal("friends", { refresh: true });

  // A. Enter 1-on-1 dialog for nova (active + advise + auto_approve_send=true, total=128)
  T.enterPeerHistory("nova");
  await new Promise((r) => setTimeout(r, 25));

  // A1. Header drops "共 128 条往来" engineering counter and shows clean permission/status subtitle
  const subText = getEl("#int-modal-sub").textContent;
  assert.equal(subText, "只读协查 · 自动发信", "header subtitle must show clean permission/status: got " + subText);
  assert.ok(!subText.includes("128") && !subText.includes("共"), "header must omit message count");

  // A2. Footer uses pill classes
  const footHtml = getEl("#int-modal-foot").innerHTML;
  assert.ok(footHtml.includes("pm-hist-search-btn") && footHtml.includes("pm-hist-compose-btn"), "footer renders search light pill and compose forest-green pill");

  const slot = getEl("#peer-history-slot");
  const html = slot.innerHTML;

  // B. Markdown rendering inside bubbles (bold, inline code, ul, ol, safe link)
  assert.ok(html.includes("<strong>发版脚本</strong>"), "renders **bold** inside peer bubble");
  assert.ok(html.includes("<code>scripts/demo.sh</code>"), "renders inline code inside peer bubble");
  assert.ok(html.includes("<ul><li>确认 bundle 顺序</li><li>确认无遗漏</li></ul>"), "renders unordered list inside peer bubble");
  assert.ok(html.includes("<ol><li>检查 <code>go test -count=1 ./...</code>"), "renders ordered list inside long bubble");
  assert.ok(html.includes('<a href="https://example.com/window" target="_blank" rel="noopener noreferrer">说明</a>'), "renders safe https link with noopener noreferrer");
  assert.ok(!html.includes("**发版脚本**") && !html.includes("**23:00**"), "must not leak raw ** markdown tokens");

  // C. XSS neutralization inside peer bubble (entity-escaped text, zero executable tags/event attrs/bad protocols)
  const m4RowHtml = html.split('<article class="pm-chat-row ').find((s) => s.includes('data-pm-msg-id="m4"')) || "";
  const m4BodyMatch = /<div class="pm-chat-body[^"]*">([\s\S]*?)<\/div>\s*<div class="pm-chat-foot/.exec(m4RowHtml);
  assert.ok(m4BodyMatch, "m4 must render .pm-chat-body");
  const m4BodyHtml = m4BodyMatch[1];
  assert.ok(m4BodyHtml.includes("&lt;script&gt;alert(1)&lt;/script&gt;"), "escapes raw <script> to literal text");
  assert.ok(m4BodyHtml.includes("&lt;img src=x onerror=alert(2)&gt;"), "escapes raw <img> to literal text");
  assert.ok(m4BodyHtml.includes("&lt;svg onload=alert(3)&gt;"), "escapes raw <svg> to literal text");
  assert.ok(!m4BodyHtml.includes("<script") && !m4BodyHtml.includes("<img") && !m4BodyHtml.includes("<svg"), "zero raw script/img/svg elements in rendered body");
  assert.ok(!m4BodyHtml.includes('href="javascript:'), "must block javascript: href");
  for (const m of m4BodyHtml.matchAll(/<([a-zA-Z][a-zA-Z0-9]*)\b([^>]*)>/g)) {
    assert.equal(/\bon[a-z]+\s*=/i.test(m[2] || ""), false, "zero event handler attributes in rendered peer bubble: " + m[0]);
  }
  assert.ok(m4BodyHtml.includes('<a href="https://example.org/docs" target="_blank" rel="noopener noreferrer">文档</a>'), "preserves safe link alongside neutralized XSS");

  // D. No self name / self avatar on outgoing rows; grouped peer avatar on incoming rows
  assert.ok(!html.includes("我的 Collie 专属名"), "must not repeat self Collie name in 1-on-1 view");
  assert.ok(!html.includes("pm-chat-who") && !html.includes("pm-chat-name"), "must omit legacy floating speaker header");

  const rowBlocks = html.split('<article class="pm-chat-row ').slice(1);
  assert.equal(rowBlocks.length, 5, "expected 5 message rows");
  const byId = new Map();
  for (const rb of rowBlocks) {
    const idm = /data-pm-msg-id="([^"]+)"/.exec(rb);
    assert.ok(idm, "row must carry data-pm-msg-id");
    byId.set(idm[1], rb);
  }
  // m1 & m5 are outgoing -> zero .pm-chat-av
  assert.ok(byId.get("m1").startsWith("is-out") && !byId.get("m1").includes("pm-chat-av"), "outgoing m1 must omit avatar gutter");
  assert.ok(byId.get("m5").startsWith("is-out") && !byId.get("m5").includes("pm-chat-av"), "outgoing m5 must omit avatar gutter");
  // m2 is first inbound after m1 -> renders peer avatar <img>
  assert.ok(byId.get("m2").includes("is-group-start") && byId.get("m2").includes('<div class="pm-chat-av" aria-hidden="true"><img '), "m2 (speaker switch) renders peer avatar");
  // m3 is consecutive inbound 2m later -> spacer only, no duplicate <img>
  assert.ok(byId.get("m3").includes("is-cont") && byId.get("m3").includes('pm-chat-av is-spacer') && !byId.get("m3").includes("<img "), "m3 (consecutive inbound) omits duplicate avatar img");
  // m4 is 23m after m3 -> centered time divider + new group start with peer avatar
  assert.ok(html.includes('class="pm-chat-time-sep"'), "renders centered time-group separator for >= 15m gap");
  assert.ok(byId.get("m4").includes("is-group-start") && byId.get("m4").includes('<div class="pm-chat-av" aria-hidden="true"><img '), "m4 (new time group) restores peer avatar");

  // E. Type pill inside .pm-chat-head to the left of .pm-chat-subj inside .pm-chat-bubble
  const m2Row = byId.get("m2");
  const bubbleIdx = m2Row.indexOf("pm-chat-bubble");
  const headIdx = m2Row.indexOf("pm-chat-head");
  const kindIdx = m2Row.indexOf("pm-chat-kind");
  const subjIdx = m2Row.indexOf("pm-chat-subj");
  assert.ok(bubbleIdx < headIdx && headIdx < kindIdx && kindIdx < subjIdx, "type pill must sit inside bubble header left of subject");

  // F. Outgoing bubble bottom-right delivery status + time stamp
  assert.ok(byId.get("m1").includes("pm-chat-stamp") && byId.get("m1").includes("已送达") && byId.get("m1").includes("pm-chat-dot"), "outgoing bubble renders delivery status + dot + time");

  // G. Long message collapse -> click expand -> click collapse
  assert.ok(byId.get("m5").includes('pm-chat-body is-collapsed'), "long message m5 starts collapsed with fade class");
  assert.ok(byId.get("m5").includes('aria-expanded="false"') && byId.get("m5").includes("展开全文"), "collapsed m5 renders 展开全文 button");
  assert.ok(!byId.get("m1").includes("pm-chat-expand"), "short message m1 omits expand button");
  // Click expand on m5
  const expandBtns1 = slot.querySelectorAll("[data-pm-hist-expand]");
  assert.equal(expandBtns1.length, 1);
  // Re-bind handler check: re-render through real click listener wired by renderPeerHistory?
  // Wait: querySelectorAll above creates fresh stubs, so let's verify toggle via direct DOM state by testing expand roundtrip using real element retention below!

  // H. Non-auto-send & revoked peer subtitles (ZH + EN)
  assert.equal(T.peerHistorySubtitle(mockPeers.peers[1], {}), "只留便签", "non-auto-approve peer omits 自动发信");
  assert.equal(T.peerHistorySubtitle(mockPeers.peers[2], {}), "已失效 · 需重配", "revoked peer shows revoked status");
  ctx.CollieI18n.setLang("en");
  assert.equal(T.peerHistorySubtitle(mockPeers.peers[0], {}), "Read-only · Auto-send", "EN subtitle matches permission/status");
  assert.equal(T.peerHistorySubtitle(mockPeers.peers[1], {}), "Note only", "EN non-auto subtitle");

  // I. Verify interactive expand/collapse toggling inside renderPeerHistory with persistent button stubs
  ctx.CollieI18n.setLang("zh");
  const realSlot = getEl("#peer-history-slot");
  let activeExpandBtns = [];
  const origQSA = realSlot.querySelectorAll.bind(realSlot);
  realSlot.querySelectorAll = (sel) => {
    const res = origQSA(sel);
    if (sel === "[data-pm-hist-expand]") activeExpandBtns = res;
    return res;
  };
  T.enterPeerHistory("nova");
  await new Promise((r) => setTimeout(r, 25));
  assert.equal(activeExpandBtns.length, 1, "one expand button wired for long message m5");
  assert.ok(realSlot.innerHTML.includes("pm-chat-body is-collapsed"), "m5 collapsed before click");
  activeExpandBtns[0].click();
  assert.ok(!realSlot.innerHTML.includes("pm-chat-body is-collapsed"), "m5 expanded after click");
  assert.ok(realSlot.innerHTML.includes('aria-expanded="true"') && realSlot.innerHTML.includes("收起"), "expanded m5 shows 收起 button");
  assert.equal(activeExpandBtns.length, 1, "expand button still wired while expanded");
  activeExpandBtns[0].click();
  assert.ok(realSlot.innerHTML.includes("pm-chat-body is-collapsed"), "m5 re-collapsed after second click");

  console.log("OK: all peer chat dialog polish VM tests passed");
})().catch((e) => { console.error(e); process.exit(1); });
`
	out, err := runNodeScript(t, "", script, i18nPath, appPath, panelsPath)
	if err != nil {
		t.Fatalf("peer chat dialog polish VM test failed: %v\n%s", err, string(out))
	}
}
