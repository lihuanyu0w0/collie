package web

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestFeishuSidebarAppLink(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}

	appJS := string(AppJS())
	panelsJS := string(AppPanelsJS())
	i18nBytes, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read i18n.js: %v", err)
	}
	i18nJS := string(i18nBytes)

	script := `
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");

const raw = fs.readFileSync(0, "utf8");
const sep1 = "\n/*__PANELS_SPLIT__*/\n";
const sep2 = "\n/*__I18N_SPLIT__*/\n";
const idx1 = raw.indexOf(sep1);
const idx2 = raw.indexOf(sep2);
assert.ok(idx1 > 0 && idx2 > idx1, "expected bundle split markers");
const mainSrc = raw.slice(0, idx1);
const panelsSrc = raw.slice(idx1 + sep1.length, idx2);
const i18nSrc = raw.slice(idx2 + sep2.length);

const noop = () => {};
const listeners = new Map();
function makeEl(id = "") {
  const el = {
    id,
    style: { setProperty: noop, removeProperty: noop, getPropertyValue: () => "" },
    classList: { add: noop, remove: noop, toggle: noop, contains: () => false },
    dataset: {},
    hidden: false,
    disabled: false,
    children: [],
    value: "",
    textContent: "",
    innerHTML: "",
    setAttribute: noop,
    getAttribute: () => null,
    hasAttribute: () => false,
    removeAttribute: noop,
    appendChild: noop,
    removeChild: noop,
    append: noop,
    prepend: noop,
    remove: noop,
    replaceWith: noop,
    insertAdjacentHTML: noop,
    contains: () => false,
    focus: noop,
    blur: noop,
    click: noop,
    addEventListener: (ev, fn) => {
      if (!listeners.has(el)) listeners.set(el, new Map());
      const m = listeners.get(el);
      if (!m.has(ev)) m.set(ev, []);
      m.get(ev).push(fn);
    },
    removeEventListener: noop,
    dispatchEvent: noop,
    querySelector: () => makeEl(),
    querySelectorAll: () => [],
    closest: () => null,
    getBoundingClientRect: () => ({ top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 }),
  };
  return el;
}

const prefsBody = makeEl("prefs-body");
const copied = [];
const toasts = [];

const ctx = {
  console, setTimeout: () => 1, clearTimeout: noop, setInterval: () => 0, clearInterval: noop,
  requestAnimationFrame: () => 0,
  cancelAnimationFrame: noop,
  queueMicrotask,
  URL, URLSearchParams, TextEncoder, TextDecoder, Intl, Event,
  HTMLDialogElement: { prototype: {} },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  addEventListener: noop,
  removeEventListener: noop,
  dispatchEvent: noop,
  innerWidth: 1440,
  innerHeight: 900,
  performance: { now: () => 0 },
  isSecureContext: true,
  document: {
    hidden: false,
    visibilityState: "visible",
    body: makeEl("body"),
    documentElement: makeEl("html"),
    head: makeEl("head"),
    activeElement: makeEl("active"),
    getElementById: (id) => id === "prefs-body" ? prefsBody : makeEl(id),
    querySelector: (sel) => sel === "#prefs-body" ? prefsBody : makeEl(),
    querySelectorAll: () => [],
    createElement: () => makeEl(),
    createDocumentFragment: () => makeEl(),
    createTextNode: (t) => ({ nodeType: 3, textContent: t, nodeValue: String(t || "") }),
    addEventListener: noop,
    removeEventListener: noop,
    hasFocus: () => true,
  },
  location: {
    href: "https://collie.example.com/?t=super-secret-token&foo=bar#/prefs?tab=notify",
    origin: "https://collie.example.com",
    pathname: "/",
    search: "?t=super-secret-token&foo=bar",
    hash: "#/prefs?tab=notify",
  },
  navigator: {
    userAgent: "node-test",
    platform: "MacIntel",
    clipboard: { writeText: async (text) => { copied.push(String(text)); } },
  },
  history: { pushState: noop, replaceState: noop },
  localStorage: { getItem: () => null, setItem: noop, removeItem: noop },
  sessionStorage: { getItem: () => null, setItem: noop, removeItem: noop },
  matchMedia: () => ({ matches: false, addEventListener: noop, removeEventListener: noop, addListener: noop, removeListener: noop }),
  ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
  IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  CSS: { escape: (s) => String(s) },
  customElements: { define: noop, get: () => undefined },
  fetch: async () => ({ ok: true, status: 200, json: async () => ({}), text: async () => "" }),
};
ctx.window = ctx;
ctx.globalThis = ctx;

vm.createContext(ctx);
vm.runInContext(i18nSrc, ctx, { filename: "i18n.js" });

const marker = "  boot();\n})();";
assert.ok(mainSrc.includes(marker), "expected boot() tail in web/app.js");
const instrumentedMain = mainSrc.replace(
  marker,
  "  globalThis.__t = { panelsHostFn: () => buildAppPanelsHost().fn, state: { ok: true, machines: [] } };\n})();"
);
vm.runInContext(instrumentedMain, ctx, { filename: "app.js" });

const panelsMarker = "  return __panelsExport;\n};";
assert.ok(panelsSrc.includes(panelsMarker), "expected __panelsExport tail in web/app-panels.js");
const instrumentedPanels = panelsSrc.replace(
  panelsMarker,
  "  __panelsExport.__testFeishu = { isLoopbackHost, buildCleanPageRootUrl, buildFeishuSidebarAppLink };\n  return __panelsExport;\n};"
);
vm.runInContext(instrumentedPanels, ctx, { filename: "app-panels.js" });

const hostFn = ctx.__t.panelsHostFn();
hostFn.toast = (msg, kind) => { toasts.push({ msg, kind: kind || "" }); };
// Clear any listener attached during initial i18n/main bootstrap before mounting one clean test instance.
if (listeners.has(prefsBody)) listeners.get(prefsBody).delete("click");
const panels = ctx.__collieRegisterPanels({
  s: { view: "prefs", prefsTab: "notify", state: { ok: true, machines: [] }, mode: "chat" },
  fn: hostFn,
});
const { isLoopbackHost, buildCleanPageRootUrl, buildFeishuSidebarAppLink } = panels.__testFeishu;

// 1. Standard HTTPS URL strips ?t=, other query params, and #hash.
const r1 = buildFeishuSidebarAppLink("https://collie.example.com/?t=secret-123&a=1#/prefs?tab=notify");
assert.equal(r1.cleanUrl, "https://collie.example.com/");
assert.equal(r1.isLoopback, false);
assert.equal(
  r1.appLink,
  "https://applink.feishu.cn/client/web_url/open?mode=appCenter&reload=false&url=" +
    encodeURIComponent("https://collie.example.com/")
);
assert.ok(!r1.appLink.includes("secret-123"), "token must never leak into AppLink");
assert.ok(!r1.appLink.includes("tab=notify"), "hash must never leak into AppLink");

// 2. Subpath & /index.html normalization + credential stripping.
const r2 = buildFeishuSidebarAppLink("https://user:pass@collie.example.com/app/index.html?t=tok#sec");
assert.equal(r2.cleanUrl, "https://collie.example.com/app");
assert.equal(r2.isLoopback, false);
assert.ok(!r2.appLink.includes("user:pass") && !r2.appLink.includes("tok") && !r2.appLink.includes("sec"));
assert.equal(
  r2.appLink,
  "https://applink.feishu.cn/client/web_url/open?mode=appCenter&reload=false&url=" +
    encodeURIComponent("https://collie.example.com/app")
);

// 3. Loopback host detection.
assert.equal(isLoopbackHost("localhost"), true);
assert.equal(isLoopbackHost("sub.localhost"), true);
assert.equal(isLoopbackHost("127.0.0.1"), true);
assert.equal(isLoopbackHost("::1"), true);
assert.equal(isLoopbackHost("[::1]"), true);
assert.equal(isLoopbackHost("LOCALHOST"), true);
assert.equal(isLoopbackHost("192.168.1.20"), false);
assert.equal(isLoopbackHost("collie.example.com"), false);
assert.equal(isLoopbackHost(""), false);

for (const u of [
  "http://localhost:7788/?t=abc#x",
  "http://127.0.0.1:7788/?token=xyz#/chat",
  "http://[::1]:7788/?t=999#hash",
]) {
  const res = buildFeishuSidebarAppLink(u);
  assert.equal(res.isLoopback, true, "expected loopback for " + u);
  assert.ok(!res.appLink.includes("abc") && !res.appLink.includes("xyz") && !res.appLink.includes("999"));
}

// 4. Rejects non-http(s) and invalid inputs.
assert.equal(buildCleanPageRootUrl(""), "");
assert.equal(buildCleanPageRootUrl("javascript:alert(1)"), "");
assert.equal(buildCleanPageRootUrl("file:///tmp/index.html"), "");
assert.equal(buildCleanPageRootUrl("data:text/html,hi"), "");
assert.equal(buildCleanPageRootUrl("not-a-url"), "");
assert.equal(buildFeishuSidebarAppLink("javascript:alert(1)").appLink, "");

// 5. Uses current location.href by default and strips ?t= from it.
const rDefault = buildFeishuSidebarAppLink();
assert.equal(rDefault.cleanUrl, "https://collie.example.com/");
assert.equal(rDefault.isLoopback, false);
assert.ok(!rDefault.appLink.includes("super-secret-token"));

// 6. Bilingual i18n keys present.
const keys = [
  "prefs.feishuSidebarLabel",
  "prefs.feishuSidebarSub",
  "prefs.feishuSidebarSubLoopback",
  "prefs.feishuSidebarCopy",
  "prefs.feishuSidebarCopied",
  "prefs.feishuSidebarCopiedLoopback",
];
for (const k of keys) {
  ctx.CollieI18n.setLang("zh");
  const zh = ctx.CollieI18n.t(k);
  assert.ok(zh && zh !== k, "missing zh i18n key: " + k);
  if (k !== "prefs.feishuSidebarCopy") assert.ok(zh.includes("飞书"), "zh copy should say 飞书: " + k);
  ctx.CollieI18n.setLang("en");
  const en = ctx.CollieI18n.t(k);
  assert.ok(en && en !== k, "missing en i18n key: " + k);
  if (k !== "prefs.feishuSidebarCopy") assert.ok(en.includes("Feishu"), "en copy should say Feishu: " + k);
}

// 7. Render & click copies clean AppLink via copyText without token.
ctx.CollieI18n.setLang("zh");
panels.renderPrefs();
assert.ok(prefsBody.innerHTML.includes('data-act="copy-feishu-sidebar"'), "expected copy button in notify panel");
assert.ok(prefsBody.innerHTML.includes("飞书侧边栏入口"), "expected zh label");

const fakeBtn = makeEl();
const clickHandlers = (listeners.get(prefsBody)?.get("click") || []).slice(0, 3);
assert.ok(clickHandlers.length > 0, "expected click listener on #prefs-body");
Promise.resolve().then(async () => {
  for (const fn of clickHandlers) {
    await fn({ target: { closest: (sel) => sel === 'button[data-act="copy-feishu-sidebar"]' ? fakeBtn : null } });
  }
  assert.equal(copied.length, 1, "expected 1 clipboard write");
  assert.equal(copied[0], rDefault.appLink);
  assert.ok(!copied[0].includes("super-secret-token"), "copied link must not include ?t=");
  assert.ok(toasts.some((x) => x.msg.includes("已复制") && x.msg.includes("侧边栏")), "expected copy toast");
  console.log("OK");
}).catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(appJS + "\n/*__PANELS_SPLIT__*/\n" + panelsJS + "\n/*__I18N_SPLIT__*/\n" + i18nJS)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "OK") {
		t.Fatalf("unexpected output: %s", string(out))
	}
}
