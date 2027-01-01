package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLightboxDualDiffCompare(t *testing.T) {
	t.Parallel()

	// 1. Static HTML, CSS, i18n, and docs/demo sync contracts.
	htmlBytes, err := rawFS.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(htmlBytes)
	for _, want := range []string{
		`id="lb-mode-seg"`,
		`data-lb-mode="single"`,
		`data-lb-mode="slider"`,
		`data-lb-mode="side"`,
		`id="lb-diff-pick"`,
		`id="lb-pick-left"`,
		`data-native`,
		`id="lb-pick-right"`,
		`id="lb-diff-swap"`,
		`id="lb-diff-slider"`,
		`id="lb-diff-handle"`,
		`role="slider"`,
		`aria-valuemin="0"`,
		`aria-valuemax="100"`,
		`id="lb-diff-side"`,
		`id="lb-live"`,
		`aria-live="polite"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("web/index.html missing %q", want)
		}
	}
	for _, unwanted := range []string{"diff-presets", "diff-preset-btn", "diff-foot-hint"} {
		if strings.Contains(html, unwanted) {
			t.Errorf("web/index.html must omit prototype shell bloat %q", unwanted)
		}
	}

	cssStr := string(AppCSS())
	demoCSS, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	for _, pair := range []struct {
		label string
		src   string
	}{
		{"web/app.css", cssStr},
		{"docs/demo/app.css", string(demoCSS)},
	} {
		for _, want := range []string{
			".gal-compare-btn {",
			".lb-diff-slider {",
			"clip-path: inset(0 calc(100% - var(--pos)) 0 0);",
			"-webkit-user-select: none;",
			"max-width: calc(50% - 14px);",
			".lb-diff-side {",
			"--lb-backdrop: rgba(12, 12, 16, .93);",
			"backdrop-filter: blur(8px);",
			"--diff-max-h: min(84vh, calc(100vh - 86px - env(safe-area-inset-top) - env(safe-area-inset-bottom)));",
			"--diff-max-h: min(84dvh, calc(100dvh - 86px - env(safe-area-inset-top) - env(safe-area-inset-bottom)));",
			"--diff-side-h: min(82vh, calc(100vh - 86px - env(safe-area-inset-top) - env(safe-area-inset-bottom)));",
			"--diff-side-h: min(82dvh, calc(100dvh - 86px - env(safe-area-inset-top) - env(safe-area-inset-bottom)));",
			"--diff-side-h: min(80dvh, calc(100dvh - 122px - env(safe-area-inset-top) - env(safe-area-inset-bottom)));",
		} {
			if !strings.Contains(pair.src, want) {
				t.Errorf("%s missing %q", pair.label, want)
			}
		}
		for _, forbidden := range []string{
			"--diff-max-h: min(84dvh, calc(var(--vh)",
			"--diff-side-h: min(82dvh, calc(var(--vh)",
			"--diff-max-h: min(76dvh, calc(var(--vh)",
			"--diff-side-h: min(76dvh, calc(var(--vh)",
		} {
			if strings.Contains(pair.src, forbidden) {
				t.Errorf("%s must not use non-inheriting var(--vh) in dual-diff sizing (%q)", pair.label, forbidden)
			}
		}
	}

	i18nBytes, err := rawFS.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	i18nStr := string(i18nBytes)
	for _, want := range []string{
		`"lb.compare": "对比"`,
		`"lb.compare": "Compare"`,
		`"lb.modeSingle": "单图"`,
		`"lb.modeSingle": "Single"`,
		`"lb.modeSlider": "滑块"`,
		`"lb.modeSlider": "Slider"`,
		`"lb.modeSide": "并排"`,
		`"lb.modeSide": "Side"`,
		`"lb.handleAria":`,
		`"lb.posText":`,
		`"lb.diffTitle":`,
	} {
		if !strings.Contains(i18nStr, want) {
			t.Errorf("web/i18n.js missing %q", want)
		}
	}

	// 2. Runtime behavior across real app.js + app-viewer.js (both web and docs/demo).
	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	viewerJSPath := filepath.Join(tmpDir, "app-viewer.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.WriteFile(viewerJSPath, AppViewerJS(), 0o600); err != nil {
		t.Fatalf("write app-viewer.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const viewerSrc = fs.readFileSync(process.argv[2], "utf8");
const demoViewerSrc = fs.readFileSync(path.join(process.cwd(), "docs", "demo", "app-viewer.js"), "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "web", "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "web", "cache.js"), "utf8");

assert.ok(demoViewerSrc.includes("openLightboxCompare") && demoViewerSrc.includes("setLbDiffPos"), "docs/demo/app-viewer.js must include dual-diff viewer");

let bootDone = false;
const byId = new Map();
const docCapListeners = new Map();
const docBubListeners = new Map();
const winListeners = new Map();

function attrToDatasetKey(name) {
  return name.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
}
function datasetKeyToAttr(key) {
  return "data-" + String(key).replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
}
function addL(map, type, fn) {
  if (!map.has(type)) map.set(type, []);
  map.get(type).push(fn);
}
function matchesSimple(el, sel) {
  let s = sel.trim();
  if (!s) return false;
  const tagM = s.match(/^[a-zA-Z0-9_-]+/);
  if (tagM) {
    if (el.localName !== tagM[0].toLowerCase()) return false;
    s = s.slice(tagM[0].length);
  }
  while (s.length) {
    if (s[0] === ".") {
      const m = s.match(/^\.([A-Za-z0-9_-]+)/);
      if (!m || !el.classList.contains(m[1])) return false;
      s = s.slice(m[0].length);
    } else if (s[0] === "#") {
      const m = s.match(/^#([A-Za-z0-9_-]+)/);
      if (!m || el.getAttribute("id") !== m[1]) return false;
      s = s.slice(m[0].length);
    } else if (s[0] === "[") {
      const m = s.match(/^\[([A-Za-z0-9_-]+)(?:="([^"]*)")?\]/);
      if (!m) return false;
      const k = m[1].toLowerCase();
      if (m[2] !== undefined) {
        if (el.getAttribute(k) !== m[2]) return false;
      } else if (!el.hasAttribute(k)) {
        return false;
      }
      s = s.slice(m[0].length);
    } else {
      return false;
    }
  }
  return true;
}
function makeEl(tag = "div", id = "") {
  const attrs = new Map();
  const classes = new Set();
  const styleMap = new Map();
  const listeners = new Map();
  const rawDataset = {};
  const capturedPtrs = new Set();
  const dataset = new Proxy(rawDataset, {
    get: (t, k) => t[k],
    set: (t, k, v) => { t[k] = String(v); attrs.set(datasetKeyToAttr(k), String(v)); return true; },
    deleteProperty: (t, k) => { delete t[k]; attrs.delete(datasetKeyToAttr(k)); return true; },
  });
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    localName: tag.toLowerCase(),
    children: [],
    parentElement: null,
    parentNode: null,
    isConnected: true,
    hidden: false,
    disabled: false,
    open: false,
    returnValue: "",
    value: "",
    textContent: "",
    title: "",
    alt: "",
    href: "",
    tabIndex: 0,
    clientWidth: 736,
    offsetWidth: 640,
    offsetHeight: 400,
    naturalWidth: 0,
    naturalHeight: 0,
    complete: false,
    _src: "",
    _innerHTML: "",
    _rect: { left: 100, top: 60, width: 400, height: 250, right: 500, bottom: 310 },
    dataset,
    classList: {
      add: (...cs) => cs.forEach((c) => c && classes.add(c)),
      remove: (...cs) => cs.forEach((c) => classes.delete(c)),
      toggle: (c, f) => { const on = f === undefined ? !classes.has(c) : !!f; if (on) classes.add(c); else classes.delete(c); return on; },
      contains: (c) => classes.has(c),
    },
    get className() { return [...classes].join(" "); },
    set className(v) { classes.clear(); String(v || "").split(/\s+/).filter(Boolean).forEach((c) => classes.add(c)); },
    get id() { return attrs.get("id") || ""; },
    set id(v) { attrs.set("id", String(v)); byId.set(String(v), el); },
    get src() { return el._src; },
    set src(v) { el._src = String(v || ""); attrs.set("src", el._src); },
    get innerHTML() { return el._innerHTML; },
    set innerHTML(v) { el._innerHTML = String(v || ""); if (v === "") el.children = []; },
    style: {
      transform: "",
      gridTemplateColumns: "",
      setProperty(k, v) { styleMap.set(k, String(v)); },
      getPropertyValue(k) { return styleMap.get(k) || ""; },
      removeProperty(k) { styleMap.delete(k); },
    },
    setAttribute(k, v) {
      const lk = String(k).toLowerCase();
      attrs.set(lk, String(v));
      if (lk === "id") byId.set(String(v), el);
      else if (lk === "class") el.className = String(v);
      else if (lk === "src") el._src = String(v);
      else if (lk === "hidden") el.hidden = true;
      else if (lk.startsWith("data-")) rawDataset[attrToDatasetKey(lk)] = String(v);
    },
    getAttribute(k) {
      const lk = String(k).toLowerCase();
      if (lk === "src") return el._src || null;
      return attrs.has(lk) ? attrs.get(lk) : null;
    },
    hasAttribute(k) { return attrs.has(String(k).toLowerCase()); },
    removeAttribute(k) {
      const lk = String(k).toLowerCase();
      attrs.delete(lk);
      if (lk === "src") el._src = "";
      else if (lk === "hidden") el.hidden = false;
      else if (lk.startsWith("data-")) delete rawDataset[attrToDatasetKey(lk)];
    },
    appendChild(ch) {
      if (!ch) return ch;
      if (ch.parentElement) ch.remove();
      ch.parentElement = el; ch.parentNode = el;
      el.children.push(ch);
      return ch;
    },
    append(...ns) { for (const n of ns) if (n && typeof n === "object") el.appendChild(n); },
    insertBefore(ch, ref) {
      if (!ch) return ch;
      if (ch.parentElement) ch.remove();
      ch.parentElement = el; ch.parentNode = el;
      const i = ref ? el.children.indexOf(ref) : -1;
      if (i >= 0) el.children.splice(i, 0, ch); else el.children.push(ch);
      return ch;
    },
    remove() {
      if (el.parentElement) {
        const i = el.parentElement.children.indexOf(el);
        if (i >= 0) el.parentElement.children.splice(i, 1);
      }
      el.parentElement = null; el.parentNode = null;
    },
    matches(sel) {
      return String(sel).split(",").map((p) => p.trim()).filter(Boolean).some((p) => matchesSimple(el, p));
    },
    closest(sel) {
      for (let cur = el; cur; cur = cur.parentElement) if (cur.matches(sel)) return cur;
      return null;
    },
    querySelectorAll(sel) {
      const out = [];
      const parts = String(sel).split(",").map((p) => p.trim()).filter(Boolean);
      const walk = (n) => {
        for (const ch of n.children) {
          if (parts.some((p) => matchesSimple(ch, p))) out.push(ch);
          walk(ch);
        }
      };
      walk(el);
      return out;
    },
    querySelector(sel) { return el.querySelectorAll(sel)[0] || (!bootDone ? makeEl("div") : null); },
    contains(t) { for (let cur = t; cur; cur = cur.parentElement) if (cur === el) return true; return false; },
    addEventListener(t, fn) { addL(listeners, t, fn); },
    removeEventListener() {},
    dispatchEvent(ev) {
      const e = {
        bubbles: true, cancelable: true, defaultPrevented: false, _stopped: false,
        target: el, currentTarget: el, button: 0, pointerType: "mouse", pointerId: 1,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this._stopped = true; },
        ...ev,
      };
      const chain = [];
      for (let cur = el; cur; cur = cur.parentElement) chain.push(cur);
      for (const fn of (docCapListeners.get(e.type) || [])) {
        if (e._stopped) break;
        fn(e);
      }
      for (const node of chain) {
        if (e._stopped) break;
        e.currentTarget = node;
        for (const fn of (node._listeners.get(e.type) || [])) {
          fn(e);
        }
        if (!e.bubbles) break;
      }
      if (e.bubbles && !e._stopped) {
        for (const fn of (docBubListeners.get(e.type) || [])) {
          if (e._stopped) break;
          fn(e);
        }
        for (const fn of (winListeners.get(e.type) || [])) {
          if (e._stopped) break;
          fn(e);
        }
      }
      return !e.defaultPrevented;
    },
    _listeners: listeners,
    setPointerCapture(pid) { capturedPtrs.add(pid); },
    hasPointerCapture(pid) { return capturedPtrs.has(pid); },
    releasePointerCapture(pid) { capturedPtrs.delete(pid); },
    getBoundingClientRect() { return el._rect; },
    getAnimations: () => [],
    showModal() { el.open = true; },
    close() {
      if (!el.open) return;
      el.open = false;
      el.dispatchEvent({ type: "close", bubbles: false });
    },
    focus() { doc.activeElement = el; },
    blur() {},
  };
  if (id) el.id = id;
  return el;
}

const body = makeEl("body");
const doc = {
  hidden: false, visibilityState: "visible", activeElement: null,
  documentElement: makeEl("html"), body, head: makeEl("head"),
  createElement: (tag) => makeEl(tag),
  querySelector(sel) {
    if (sel.startsWith("#")) return byId.get(sel.slice(1)) || (!bootDone ? makeEl("div") : null);
    return body.querySelector(sel);
  },
  querySelectorAll(sel) { return body.querySelectorAll(sel); },
  addEventListener(t, fn, opts) {
    const cap = typeof opts === "boolean" ? opts : !!opts?.capture;
    addL(cap ? docCapListeners : docBubListeners, t, fn);
  },
  removeEventListener() {},
};

// Build Lightbox DOM mirroring web/index.html.
const lb = makeEl("dialog", "lightbox"); lb.className = "lightbox";
const lbBar = makeEl("header"); lbBar.className = "lb-bar";
const lbName = makeEl("h2", "lb-name");
const lbCount = makeEl("span", "lb-count"); lbCount.hidden = true;
const lbMeta = makeEl("div", "lb-meta");
const lbModeSeg = makeEl("div", "lb-mode-seg"); lbModeSeg.hidden = true;
const btnSingle = makeEl("button"); btnSingle.className = "lb-mode-btn is-on"; btnSingle.dataset.lbMode = "single";
const btnSlider = makeEl("button"); btnSlider.className = "lb-mode-btn"; btnSlider.dataset.lbMode = "slider";
const btnSide = makeEl("button"); btnSide.className = "lb-mode-btn"; btnSide.dataset.lbMode = "side";
lbModeSeg.append(btnSingle, btnSlider, btnSide);
const lbDiffPick = makeEl("div", "lb-diff-pick"); lbDiffPick.hidden = true;
const lbPickLeft = makeEl("select", "lb-pick-left"); lbPickLeft.setAttribute("data-native", "");
const lbPickRight = makeEl("select", "lb-pick-right"); lbPickRight.setAttribute("data-native", "");
lbDiffPick.append(lbPickLeft, lbPickRight);
const lbDiffSwap = makeEl("button", "lb-diff-swap"); lbDiffSwap.hidden = true;
const lbZoom = makeEl("button", "lb-zoom");
const lbZoomPct = makeEl("span", "lb-zoom-pct");
const lbCopy = makeEl("button", "lb-copy");
const lbOpen = makeEl("a", "lb-open");
const lbDl = makeEl("a", "lb-dl");
const lbClose = makeEl("button", "lb-close");
lbBar.append(lbName, lbCount, lbMeta, lbModeSeg, lbDiffPick, lbDiffSwap, lbZoom, lbZoomPct, lbCopy, lbOpen, lbDl, lbClose);

const lbStage = makeEl("div", "lb-stage");
const lbStatus = makeEl("div", "lb-status"); lbStatus.hidden = true;
const lbImg = makeEl("img", "lb-img"); lbImg.hidden = true;
const lbSvg = makeEl("div", "lb-svg"); lbSvg.hidden = true;
const lbDiffSlider = makeEl("div", "lb-diff-slider"); lbDiffSlider.hidden = true;
const lbDiffRightImg = makeEl("img", "lb-diff-right-img");
const lbDiffLeftImg = makeEl("img", "lb-diff-left-img");
const lbDiffLabelLeft = makeEl("span", "lb-diff-label-left");
const lbDiffLabelRight = makeEl("span", "lb-diff-label-right");
const lbDiffHandle = makeEl("button", "lb-diff-handle");
lbDiffSlider.append(lbDiffRightImg, lbDiffLeftImg, lbDiffLabelLeft, lbDiffLabelRight, lbDiffHandle);
const lbDiffSide = makeEl("div", "lb-diff-side"); lbDiffSide.hidden = true;
const lbSideLeftImg = makeEl("img", "lb-side-left-img");
const lbSideRightImg = makeEl("img", "lb-side-right-img");
const lbSideLabelLeft = makeEl("span", "lb-side-label-left");
const lbSideLabelRight = makeEl("span", "lb-side-label-right");
lbDiffSide.append(lbSideLeftImg, lbSideRightImg, lbSideLabelLeft, lbSideLabelRight);
const lbLive = makeEl("div", "lb-live");
lbStage.append(lbStatus, lbImg, lbSvg, lbDiffSlider, lbDiffSide, lbLive);
const lbPrev = makeEl("button", "lb-prev"); lbPrev.hidden = true;
const lbNext = makeEl("button", "lb-next"); lbNext.hidden = true;
lb.append(lbBar, lbStage, lbPrev, lbNext);
body.appendChild(lb);

let blobSeq = 0;
const createdUrls = [];
const revokedUrls = [];
class FakeURL extends URL {
  static createObjectURL() { const u = "blob:test/" + (++blobSeq); createdUrls.push(u); return u; }
  static revokeObjectURL(u) { revokedUrls.push(u); }
}

const fetchedPaths = [];
const ctx = {
  Date, Math, JSON, Number, String, Boolean, Array, Object, Map, Set, WeakSet, RegExp, Error, TypeError, Promise,
  Blob: globalThis.Blob,
  URL: FakeURL, URLSearchParams, encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite,
  console, document: doc,
  innerWidth: 1440, innerHeight: 900, scrollY: 0, scrollTo() {},
  performance: { now: () => 1000 },
  navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", maxTouchPoints: 0 },
  location: { hash: "#/collie", origin: "http://127.0.0.1:18788", href: "http://127.0.0.1:18788/#/collie", pathname: "/", search: "" },
  history: { replaceState() {}, pushState() {} },
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  getComputedStyle: () => ({ getPropertyValue: () => "", lineHeight: "21px" }),
  EventSource: class { close() {} addEventListener() {} },
  ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
  AbortController: globalThis.AbortController,
  Event: globalThis.Event || class Event { constructor(t) { this.type = t; } },
  CustomEvent: globalThis.CustomEvent || class CustomEvent { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
  HTMLElement: class {}, HTMLDialogElement: function HTMLDialogElement() {}, Element: class {},
  Notification: class { static permission = "default"; },
  CSS: { escape: (s) => String(s), supports: () => true },
  requestAnimationFrame: (fn) => { fn(); return 1; },
  cancelAnimationFrame() {},
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {},
  addEventListener(t, fn) { addL(winListeners, t, fn); },
  removeEventListener() {}, dispatchEvent() {},
  fetch: async (url) => {
    const u = String(url);
    fetchedPaths.push(u);
    return {
      ok: true, status: 200,
      headers: {
        get: (k) => {
          const lk = String(k).toLowerCase();
          if (lk === "content-type") return "image/png";
          if (lk === "x-file-kind") return "image";
          if (lk === "x-file-size") return "1024";
          return null;
        },
      },
      blob: async () => new Blob([new Uint8Array([137, 80, 78, 71])], { type: "image/png" }),
      json: async () => ({}),
      text: async () => "{}",
    };
  },
};
ctx.HTMLDialogElement.prototype.closedBy = "any";
ctx.window = ctx; ctx.self = ctx; ctx.globalThis = ctx;
vm.createContext(ctx);
vm.runInContext(i18nSrc, ctx, { filename: "web/i18n.js" });
vm.runInContext(cacheSrc, ctx, { filename: "web/cache.js" });

const marker = "  boot();\n})();";
assert.ok(appSrc.includes(marker));
vm.runInContext(appSrc.replace(marker, [
  "  globalThis.__APP = {",
  "    renderEntryArtifacts, renderMdGallery, renderUserMedia, relayoutJustifiedGallery,",
  "    degradeFileGalleryTile, mountAppViewerIfRegistered, thumbs, thumbMeta, thumbDims,",
  "  };",
  "})();",
].join("\n")), ctx, { filename: "web/app.js" });
vm.runInContext(viewerSrc.replace("  return __viewerExport;\n};", [
  "  globalThis.__LB = {",
  "    state: () => ({ open: lightbox.open, mode: lbMode, idx: lbIdx, left: lbDiffLeft, right: lbDiffRight, pos: lbDiffPos, count: lbItems.length, tempUrls: lbDiffTempUrls.size }),",
  "  };",
  "  return __viewerExport;\n};",
].join("\n")), ctx, { filename: "web/app-viewer.js" });
bootDone = true;

const A = ctx.__APP;
const viewerApi = A.mountAppViewerIfRegistered();
assert.ok(viewerApi && typeof viewerApi.openLightboxCompare === "function", "viewer exports openLightboxCompare");
const LB = ctx.__LB;

// ── Test A: Gallery entry trigger counts (1 vs 2 vs 3+) & degrade 2 -> 1 ──
const fg1 = A.renderEntryArtifacts({ id: "e1", role: "collie", text: "1图", files: ["~/shots/only.png"] }, "");
assert.equal(fg1.includes("data-gal-compare"), false, "1-image file-gallery must NOT render compare button");
const fg2 = A.renderEntryArtifacts({ id: "e2", role: "collie", text: "2图", files: ["~/shots/before.png", "~/shots/after.png"] }, "");
assert.equal((fg2.match(/data-gal-compare="1"/g) || []).length, 1, "2-image file-gallery renders exactly 1 compare button");
const fg3 = A.renderEntryArtifacts({ id: "e3", role: "collie", text: "3图", files: ["~/shots/a.png", "~/shots/b.png", "~/shots/c.png"] }, "");
assert.equal((fg3.match(/data-gal-compare="1"/g) || []).length, 1, "3-image file-gallery renders exactly 1 compare button");

const md1 = A.renderMdGallery([{ url: "https://example.com/1.png", alt: "1" }]);
assert.equal(md1.includes("data-gal-compare"), false, "1-image md-gallery omits compare button");
const md2 = A.renderMdGallery([{ url: "https://example.com/1.png", alt: "1" }, { url: "https://example.com/2.png", alt: "2" }]);
assert.equal((md2.match(/data-gal-compare="1"/g) || []).length, 1, "2-image md-gallery renders compare button");

const u1 = A.renderUserMedia(["~/shots/u1.png"]);
assert.equal(u1.includes("data-gal-compare"), false, "1-image mine-media omits compare button");
const u2 = A.renderUserMedia(["~/shots/u1.png", "~/shots/u2.png"]);
assert.equal((u2.match(/data-gal-compare="1"/g) || []).length, 1, "2-image mine-media renders compare button");

// Relayout preserves compare button in row 0; degrading 2 -> 1 removes compare button.
const wrapEl = makeEl("div"); wrapEl.dataset.fileGalleryWrap = "1";
const gal2 = makeEl("div"); gal2.className = "file-gallery is-2"; gal2.dataset.justified = "1"; gal2.dataset.galKind = "file";
const r0 = makeEl("div"); r0.className = "gal-row";
const t0 = makeEl("button"); t0.className = "gal-tile thumb file-gal-tile"; t0.dataset.img = "~/shots/38d3c1-before.png"; t0.dataset.fileName = "before.png"; t0.appendChild(makeEl("img"));
const t1 = makeEl("button"); t1.className = "gal-tile thumb file-gal-tile"; t1.dataset.img = "~/shots/e6bafb-after.png"; t1.dataset.fileName = "after.png"; t1.appendChild(makeEl("img"));
const cmpBtn = makeEl("button"); cmpBtn.className = "gal-compare-btn"; cmpBtn.dataset.galCompare = "1";
r0.append(t0, t1, cmpBtn);
gal2.appendChild(r0);
wrapEl.appendChild(gal2);
body.appendChild(wrapEl);

A.relayoutJustifiedGallery(gal2, 358);
assert.equal(gal2.querySelectorAll(".gal-compare-btn").length, 1, "relayout preserves compare button");

// Clicking Entry 1 opens compare directly scoped to this gallery (ignoring unrelated earlier stream images).
const stream = makeEl("div", "super-thread");
const olderMsg = makeEl("div");
const oldTile = makeEl("button"); oldTile.className = "thumb"; oldTile.dataset.img = "~/shots/old-unrelated.png";
olderMsg.appendChild(oldTile);
stream.append(olderMsg, wrapEl);
body.appendChild(stream);

// Seed cached full-res thumbnails for before/after so compare renders synchronously in VM.
A.thumbs.set("~/shots/38d3c1-before.png", "blob:cached/before");
A.thumbMeta.set("~/shots/38d3c1-before.png", { isThumb: false, size: 1200 });
A.thumbs.set("~/shots/e6bafb-after.png", "blob:cached/after");
A.thumbMeta.set("~/shots/e6bafb-after.png", { isThumb: false, size: 1300 });

(async () => {
  // Click Entry 1 compare button -> enters slider mode directly with ONLY the 2 gallery images.
  cmpBtn.dispatchEvent({ type: "click" });
  await Promise.resolve();
  let st = LB.state();
  assert.equal(st.open, true, "Entry 1 opens lightbox");
  assert.equal(st.mode, "slider", "Entry 1 enters slider compare mode directly");
  assert.equal(st.count, 2, "Entry 1 scopes compare gallery to the message gallery (2 items, excludes unrelated old image)");
  assert.equal(st.left, 0);
  assert.equal(st.right, 1);
  assert.equal(st.pos, 50);
  assert.equal(lbModeSeg.hidden, false, "mode toggle visible for 2 images");
  assert.equal(lbDiffPick.hidden, true, "pair pickers stay hidden for exact 2 images");
  assert.equal(lbDiffSwap.hidden, false, "swap button visible in compare mode");
  assert.equal(lbDiffSlider.hidden, false, "slider stage visible");
  assert.equal(lbDiffSide.hidden, true, "side stage hidden while in slider mode");
  assert.equal(lbZoom.hidden, true, "single-mode zoom hidden in compare mode");
  assert.equal(lbDiffLeftImg.src, "blob:cached/before");
  assert.equal(lbDiffRightImg.src, "blob:cached/after");
  assert.equal(lbDiffLabelLeft.textContent, "before.png");
  assert.equal(lbDiffLabelRight.textContent, "after.png");

  // Pointer drag on handle + canvas click + edge dimming + clamping.
  lbDiffHandle.dispatchEvent({ type: "pointerdown", clientX: 200, pointerId: 7 });
  assert.equal(LB.state().pos, 25, "pointerdown at x=200 on [100..500] sets 25%");
  assert.equal(lbDiffHandle.classList.contains("is-dragging"), true);
  lbDiffHandle.dispatchEvent({ type: "pointermove", clientX: 120, pointerId: 7 });
  assert.equal(LB.state().pos, 5, "pointermove to x=120 sets 5%");
  assert.equal(lbDiffSlider.getAttribute("data-edge"), "left", "pos < 16 sets data-edge=left");
  lbDiffHandle.dispatchEvent({ type: "pointermove", clientX: 999, pointerId: 7 });
  assert.equal(LB.state().pos, 100, "clamps max at 100%");
  assert.equal(lbDiffSlider.getAttribute("data-edge"), "right", "pos > 84 sets data-edge=right");
  lbDiffHandle.dispatchEvent({ type: "lostpointercapture", pointerId: 7 });
  assert.equal(lbDiffHandle.classList.contains("is-dragging"), false, "lostpointercapture clears dragging state");
  assert.ok(lbLive.textContent.includes("100%"), "announces position in polite live region");

  // Single-pointer click on canvas (without dragging handle).
  lbDiffSlider.dispatchEvent({ type: "pointerdown", clientX: 300, pointerId: 8 });
  assert.equal(LB.state().pos, 50, "clicking canvas jumps slider to 50%");
  lbDiffSlider.dispatchEvent({ type: "pointerup", clientX: 300, pointerId: 8 });

  // Keyboard nudging on handle: ArrowRight (+2), Shift+ArrowRight (+10), ArrowLeft (-2), Home (0), End (100).
  lbDiffHandle.dispatchEvent({ type: "keydown", key: "ArrowRight" });
  assert.equal(LB.state().pos, 52, "ArrowRight nudges +2%");
  assert.equal(lbDiffHandle.getAttribute("aria-valuenow"), "52");
  lbDiffHandle.dispatchEvent({ type: "keydown", key: "ArrowRight", shiftKey: true });
  assert.equal(LB.state().pos, 62, "Shift+ArrowRight nudges +10%");
  lbDiffHandle.dispatchEvent({ type: "keydown", key: "ArrowLeft" });
  assert.equal(LB.state().pos, 60, "ArrowLeft nudges -2%");
  lbDiffHandle.dispatchEvent({ type: "keydown", key: "Home" });
  assert.equal(LB.state().pos, 0, "Home jumps to 0%");
  lbDiffHandle.dispatchEvent({ type: "keydown", key: "End" });
  assert.equal(LB.state().pos, 100, "End jumps to 100%");

  // Switch slider -> side-by-side (zero refetch!) and swap left/right.
  const fetchesBeforeSwitch = fetchedPaths.length;
  btnSide.dispatchEvent({ type: "click" });
  assert.equal(LB.state().mode, "side", "switched to side-by-side mode");
  assert.equal(lbDiffSlider.hidden, true);
  assert.equal(lbDiffSide.hidden, false);
  assert.equal(lbSideLeftImg.src, "blob:cached/before");
  assert.equal(lbSideRightImg.src, "blob:cached/after");
  assert.equal(fetchedPaths.length, fetchesBeforeSwitch, "slider -> side toggles instantaneously with zero refetch");

  lbDiffSwap.dispatchEvent({ type: "click" });
  assert.equal(LB.state().left, 1, "swap exchanges left index");
  assert.equal(LB.state().right, 0, "swap exchanges right index");
  assert.equal(lbSideLabelLeft.textContent, "after.png");
  assert.equal(lbSideLabelRight.textContent, "before.png");

  // Switch back to single mode -> restores single controls, displays current left slide,
  // and strips internal 6-hex upload prefix consistently with compare mode.
  btnSingle.dispatchEvent({ type: "click" });
  assert.equal(LB.state().mode, "single");
  assert.equal(lbDiffSlider.hidden, true);
  assert.equal(lbDiffSide.hidden, true);
  assert.equal(lbZoom.hidden, false, "single-mode zoom button restored");
  assert.equal(lbName.textContent, "after.png", "single-mode #lb-name strips 6-hex random prefix just like compare mode");

  // Single-mode openLightbox directly on hex-prefixed upload path strips prefix too.
  lb.close();
  A.thumbs.set("~/uploads/fad4ba-hero-light.png", "blob:cached/hero-light");
  A.thumbMeta.set("~/uploads/fad4ba-hero-light.png", { isThumb: false, size: 2048 });
  viewerApi.openLightbox([{ path: "~/uploads/fad4ba-hero-light.png", alt: "" }], 0);
  assert.equal(lbName.textContent, "hero-light.png", "openLightbox strips 6-hex prefix in #lb-name");

  // Boundary: 1 image disables compare completely.
  lb.close();
  viewerApi.openLightboxCompare([{ url: "https://example.com/solo.png", alt: "solo" }], 0, 1, "slider");
  assert.equal(LB.state().mode, "single", "1-image openLightboxCompare falls back to single mode");
  assert.equal(lbModeSeg.hidden, true, "mode toggle hidden for 1 image");
  assert.equal(lb.classList.contains("has-compare"), false);

  // Boundary: 3+ images -> opening on last slide pairs (1, 2), shows pickers, auto-swaps on collision,
  // and revokes temp diff ObjectURLs cleanly on close.
  lb.close();
  const revBefore = revokedUrls.length;
  const items3 = [
    { path: "~/shots/uncached-1.png", alt: "one" },
    { path: "~/shots/uncached-2.png", alt: "two" },
    { path: "~/shots/uncached-3.png", alt: "three" },
  ];
  viewerApi.openLightbox(items3, 2);
  assert.equal(LB.state().mode, "single");
  assert.equal(lbModeSeg.hidden, false, "mode toggle visible for 3 images");
  btnSlider.dispatchEvent({ type: "click" });
  await new Promise((r) => setTimeout(r, 0));
  await Promise.resolve();
  st = LB.state();
  assert.equal(st.mode, "slider");
  assert.equal(st.left, 1, "starting on last slide (2) pairs chronologically (1, 2)");
  assert.equal(st.right, 2);
  assert.equal(lbDiffPick.hidden, false, "pair pickers visible for 3+ images");
  assert.equal(lbPickLeft.children.length, 3);
  assert.equal(lbPickRight.children.length, 3);

  // Selecting left = 2 (same as right) auto-swaps right to 1 so left !== right.
  lbPickLeft.value = "2";
  lbPickLeft.dispatchEvent({ type: "change" });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(LB.state().left, 2);
  assert.equal(LB.state().right, 1, "selecting same index auto-swaps the opposite side");

  // Keyboard arrow inside <select> must NOT hijack slider pos.
  const posBeforeSelectKey = LB.state().pos;
  lbPickLeft.dispatchEvent({ type: "keydown", key: "ArrowLeft" });
  assert.equal(LB.state().pos, posBeforeSelectKey, "ArrowLeft on <select> must not move slider");

  // Exit cleanup on close: revokes temp diff ObjectURLs, clears srcs, resets mode/pos/classes.
  lb.close();
  st = LB.state();
  assert.equal(st.open, false);
  assert.equal(st.mode, "single");
  assert.equal(st.pos, 50);
  assert.equal(st.tempUrls, 0, "close releases all temp diff URLs");
  assert.ok(revokedUrls.length > revBefore, "temp diff ObjectURLs revoked on close");
  assert.equal(revokedUrls.includes("blob:cached/before"), false, "cached thumb URLs must never be revoked");
  assert.equal(lbDiffLeftImg.getAttribute("src"), null, "diff left img src cleared on close");
  assert.equal(lbDiffRightImg.getAttribute("src"), null, "diff right img src cleared on close");
  assert.equal(lb.classList.contains("is-compare"), false);
  assert.equal(lb.classList.contains("has-compare"), false);
  assert.equal(lbModeSeg.hidden, true);
  assert.equal(lbZoom.hidden, false);

  // Degrading 2-image gallery down to 1 surviving tile removes compare button.
  A.degradeFileGalleryTile(t1);
  assert.equal(gal2.querySelectorAll(".gal-compare-btn").length, 0, "degrading 2 -> 1 tile removes compare button");

  console.log("ALL_LIGHTBOX_DUAL_DIFF_TESTS_OK");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	if out, err := runNodeScript(t, filepath.Join(".."), script, appJSPath, viewerJSPath); err != nil {
		t.Fatalf("lightbox dual-diff runtime test failed: %v\n%s", err, string(out))
	}
}
