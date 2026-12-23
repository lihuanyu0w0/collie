package web

import (
	"strings"
	"testing"
)

func TestMP4PreviewStageAndMediaStop(t *testing.T) {
	t.Parallel()

	script := `
const fs = require("fs");
const path = require("path");
const vm = require("vm");
const assert = require("assert/strict");

const rootDir = process.argv[1];
const webBundle = require(path.resolve(rootDir, "scripts/web-bundle.cjs"));
const webCSS = webBundle.readWebAppCSS(rootDir);
const demoCSS = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.css"), "utf8");
const webAppJS = webBundle.readWebAppJS(rootDir);
const webViewerJS = webBundle.readWebAppViewerJS(rootDir);
const demoAppJS = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.js"), "utf8");
const demoViewerJS = fs.readFileSync(path.join(rootDir, "docs", "demo", "app-viewer.js"), "utf8");

function extractBlock(css, marker) {
  const idx = css.indexOf(marker);
  assert.ok(idx >= 0, "missing CSS marker: " + marker);
  const end = css.indexOf("}", idx);
  assert.ok(end > idx, "unterminated CSS block for: " + marker);
  return css.slice(idx, end + 1);
}

// ─── 1. Static CSS & DOM viewing-stage contracts (web + docs/demo synced) ───
for (const [label, css] of [["web/app.css", webCSS], ["docs/demo/app.css", demoCSS]]) {
  const fvBodyVideo = extractBlock(css, ".fv-body.is-video, .fv-body.is-audio {");
  assert.ok(fvBodyVideo.includes("display: flex;") && fvBodyVideo.includes("align-items: center;"),
    label + ": .fv-body.is-video must center cinema stage");

  const stageRule = extractBlock(css, ".fv-video, .rv-video {");
  assert.ok(stageRule.includes("background: #151518;") && stageRule.includes("border-radius: 14px;") && stageRule.includes("color-scheme: dark;"),
    label + ": .fv-video/.rv-video must render dark-neutral rounded cinema stage");
  assert.ok(stageRule.includes("border: 1px solid") && stageRule.includes("box-shadow:"),
    label + ": .fv-video/.rv-video must include 1px framing hairline and subtle shadow");

  assert.ok(css.includes(':root[data-theme="dark"] :is(.fv-video, .rv-video) { border-color: rgba(255, 255, 255, .09); background: #0a0a0c; }'),
    label + ": explicit dark theme must deepen cinema stage surface");
  assert.ok(css.includes(':root:not([data-theme="light"]) :is(.fv-video, .rv-video) { border-color: rgba(255, 255, 255, .09); background: #0a0a0c; }'),
    label + ": prefers-color-scheme dark must deepen cinema stage surface");

  const videoElRule = extractBlock(css, ":is(.fv-video, .rv-video) .att-video-el {");
  assert.ok(videoElRule.includes("max-inline-size: 100%;") && videoElRule.includes("max-block-size: var(--vid-max-h);") && videoElRule.includes("--vid-fit-h: calc(100dvh - 180px);") && videoElRule.includes("aspect-ratio: var(--vid-ar-ratio, 16 / 9);"),
    label + ": preview video must fit drawer aspect ratio without cropping or 300px cold-parse fallback");
  assert.ok(videoElRule.includes("box-shadow: 0 0 0 1px rgba(255, 255, 255, .09);"),
    label + ": preview video must preserve 1px hairline inside dark stage");

  assert.ok(css.includes(".app.has-file.drawer-wide .fv-video,") && css.includes(".app.has-file.drawer-wide .fv-body.is-video,"),
    label + ": wide drawer mode must expand video stage rhythm");
  assert.ok(css.includes(".fv-audio, .rv-audio {") && css.includes(".fv-audio audio, .rv-audio audio { width: 100%; display: block; }"),
    label + ": audio preview container must be styled cleanly");
  assert.ok(css.includes("@media (forced-colors: active) {\n  .fv-video, .rv-video { border: 1px solid CanvasText; }"),
    label + ": forced-colors high-contrast border must be preserved");
}

// ─── 2. Static JS wiring contracts (web + docs/demo synced) ───
for (const [label, src] of [["web/app.js", webAppJS], ["docs/demo/app.js", demoAppJS]]) {
  assert.ok(src.includes("function stopPreviewMedia(container, clearBody = false)"),
    label + ": must define unified stopPreviewMedia helper");
  assert.ok(src.includes('stopPreviewMedia(pane);') && src.includes('stopPreviewMedia($("#fv-body"), true);'),
    label + ": closeFilePane must immediately stop preview media and clear media body on hide");
  assert.ok(src.includes("function closeWideFileView()") && src.includes('stopPreviewMedia($("#rv-body"), true);') && src.includes('if (prevView === "file" && next !== "file") closeWideFileView();'),
    label + ": leaving #/file route must call closeWideFileView to stop and clear wide preview media");
}
for (const [label, src] of [["web/app-viewer.js", webViewerJS], ["docs/demo/app-viewer.js", demoViewerJS]]) {
  assert.ok(src.includes("stopPreviewMedia(body);"),
    label + ": viewer openFile/openWideFile/openSandboxedHtmlRemote must stop previous preview media before swapping DOM");
  assert.ok(src.includes('body.classList.add("is-video");'),
    label + ": video preview must toggle .is-video stage class on preview body");
}

// ─── 3. Behavioral Node VM verification across all 5 exit/switch paths ───
function createClassList(el) {
  const set = new Set();
  return {
    add(...cls) { for (const c of cls) if (c) set.add(c); },
    remove(...cls) { for (const c of cls) set.delete(c); },
    toggle(c, force) {
      if (force === undefined) { if (set.has(c)) { set.delete(c); return false; } set.add(c); return true; }
      if (force) set.add(c); else set.delete(c);
      return !!force;
    },
    contains(c) { return set.has(c); },
    toArray() { return [...set]; },
  };
}

function makeEl(tag, id = "") {
  const attrs = new Map();
  const listeners = new Map();
  const styles = new Map();
  const el = {
    nodeType: 1,
    tagName: String(tag || "DIV").toUpperCase(),
    id,
    hidden: false,
    inert: false,
    disabled: false,
    textContent: "",
    title: "",
    href: "",
    scrollTop: 0,
    scrollLeft: 0,
    clientHeight: 700,
    scrollHeight: 700,
    parentElement: null,
    parentNode: null,
    children: [],
    dataset: {},
    classList: null,
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    setAttribute(k, v) {
      const s = String(v);
      attrs.set(k, s);
      if (k === "id") el.id = s;
      if (k === "class") {
        for (const c of s.split(/\s+/).filter(Boolean)) el.classList.add(c);
      }
      if (k === "src") el._src = s;
    },
    removeAttribute(k) {
      attrs.delete(k);
      if (k === "src") el._src = "";
    },
    addEventListener(type, fn, opts) {
      if (!listeners.has(type)) listeners.set(type, []);
      const entry = { fn, once: !!(opts && opts.once) };
      listeners.get(type).push(entry);
      if (opts && opts.signal) {
        if (opts.signal.aborted) { el.removeEventListener(type, fn); return; }
        opts.signal.addEventListener("abort", () => el.removeEventListener(type, fn), { once: true });
      }
    },
    removeEventListener(type, fn) {
      const arr = listeners.get(type);
      if (!arr) return;
      const idx = arr.findIndex((x) => x.fn === fn);
      if (idx >= 0) arr.splice(idx, 1);
    },
    dispatchEvent(ev) {
      const e = Object.assign({ target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } }, ev);
      const arr = [...(listeners.get(e.type) || [])];
      for (const item of arr) {
        if (item.once) el.removeEventListener(e.type, item.fn);
        item.fn(e);
      }
      return !e.defaultPrevented;
    },
    appendChild(child) {
      if (!child) return child;
      child.parentElement = el;
      child.parentNode = el;
      el.children.push(child);
      return child;
    },
    append(...nodes) { for (const n of nodes) el.appendChild(n); },
    remove() {
      const p = el.parentElement;
      if (!p) return;
      const i = p.children.indexOf(el);
      if (i >= 0) p.children.splice(i, 1);
      el.parentElement = null;
      el.parentNode = null;
    },
    contains(node) {
      if (node === el) return true;
      for (const c of el.children) if (c.contains?.(node)) return true;
      return false;
    },
    matches(sel) {
      return sel.split(",").map((s) => s.trim()).some((part) => {
        if (!part) return false;
        if (part.startsWith("#")) return el.id === part.slice(1);
        if (part.startsWith(".")) return el.classList.contains(part.slice(1));
        if (part.startsWith("[") && part.endsWith("]")) {
          const attr = part.slice(1, -1).split("=")[0];
          return el.hasAttribute(attr);
        }
        return el.tagName.toLowerCase() === part.toLowerCase();
      });
    },
    closest(sel) {
      let cur = el;
      while (cur) {
        if (cur.matches?.(sel)) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => {
        for (const c of n.children || []) {
          if (c.matches?.(sel)) out.push(c);
          walk(c);
        }
      };
      walk(el);
      return out;
    },
    querySelector(sel) { return el.querySelectorAll(sel)[0] || null; },
    getBoundingClientRect() { return { left: 0, top: 0, width: 480, height: 700, right: 480, bottom: 700 }; },
  };
  el.classList = createClassList(el);

  if (el.tagName === "VIDEO" || el.tagName === "AUDIO") {
    el._src = "";
    el.paused = true;
    el.muted = false;
    el.srcObject = null;
    el.pauseCalls = 0;
    el.loadCalls = 0;
    el.videoWidth = 0;
    el.videoHeight = 0;
    Object.defineProperty(el, "src", {
      get() { return el._src; },
      set(v) {
        el._src = String(v || "");
        attrs.set("src", el._src);
      },
      enumerable: true,
      configurable: true,
    });
    el.play = () => { el.paused = false; return Promise.resolve(); };
    el.pause = () => { el.pauseCalls++; el.paused = true; };
    el.load = () => { el.loadCalls++; };
  }

  let rawHtml = "";
  Object.defineProperty(el, "innerHTML", {
    get() { return rawHtml; },
    set(val) {
      rawHtml = String(val || "");
      for (const c of [...el.children]) c.remove();
      parseSimpleMarkupInto(el, rawHtml);
    },
    enumerable: true,
    configurable: true,
  });

  return el;
}

function parseSimpleMarkupInto(parent, html) {
  const tokenRe = /<(\/?)([a-zA-Z0-9-]+)([^>]*)>/g;
  const stack = [parent];
  let m;
  while ((m = tokenRe.exec(html)) !== null) {
    const [, closing, tag, attrStr] = m;
    const low = tag.toLowerCase();
    if (closing) {
      if (stack.length > 1) stack.pop();
      continue;
    }
    const node = makeEl(low);
    const attrRe = /([a-zA-Z0-9_-]+)(?:="([^"]*)")?/g;
    let am;
    while ((am = attrRe.exec(attrStr)) !== null) {
      node.setAttribute(am[1], am[2] !== undefined ? am[2] : "");
    }
    stack[stack.length - 1].appendChild(node);
    const selfClosing = /\/\s*$/.test(attrStr) || low === "img" || low === "source" || low === "input" || low === "br";
    if (!selfClosing) stack.push(node);
  }
}

const byId = new Map();
const reg = (tag, id, cls = []) => {
  const el = makeEl(tag, id);
  for (const c of cls) el.classList.add(c);
  if (id) byId.set(id, el);
  return el;
};

const appEl = reg("div", "app", ["app"]);
const fileScrim = reg("div", "file-scrim", ["file-scrim"]);
const filePane = reg("aside", "file-view", ["filepane", "side-drawer"]);
filePane.hidden = true;
const fvName = reg("h2", "fv-name");
const fvPath = reg("span", "fv-path");
const fvLang = reg("span", "fv-lang");
const fvDl = reg("button", "fv-dl");
const fvWide = reg("a", "fv-wide");
const fvCopyWrap = reg("span", "fv-copy-wrap");
const fvCopy = reg("button", "fv-copy");
const fvWiden = reg("button", "fv-widen");
const fvCloseBtn = makeEl("button");
fvCloseBtn.setAttribute("data-fv-close", "");
const fvBody = reg("div", "fv-body", ["fv-body"]);
filePane.append(fvName, fvPath, fvLang, fvDl, fvWide, fvCopyWrap, fvCopy, fvWiden, fvCloseBtn, fvBody);

const vFile = reg("section", "v-file");
vFile.hidden = true;
const rvName = reg("h2", "rv-name");
const rvPath = reg("span", "rv-path");
const rvLang = reg("span", "rv-lang");
const rvDl = reg("button", "rv-dl");
const rvCopyWrap = reg("span", "rv-copy-wrap");
const rvCopy = reg("button", "rv-copy");
const rvScroller = reg("div", "rv-scroller");
const rvBody = reg("div", "rv-body");
rvScroller.appendChild(rvBody);
vFile.append(rvName, rvPath, rvLang, rvDl, rvCopyWrap, rvCopy, rvScroller);

const vCollie = reg("section", "v-collie");
const superThread = reg("div", "super-thread");
vCollie.appendChild(superThread);
const workerDrawer = reg("aside", "worker-drawer");
workerDrawer.hidden = true;
for (const id of ["v-auto", "v-devices", "v-prefs", "v-ext", "detail", "gone", "notes-pane", "notes-scrim", "worker-scrim", "side-scrim", "toast", "lightbox", "lb-stage", "lb-img", "lb-svg", "lb-name", "lb-count", "lb-meta", "lb-status", "lb-zoom", "lb-zoom-pct", "lb-open", "lb-dl", "lb-prev", "lb-next", "lb-close"]) {
  reg("div", id);
}
appEl.append(vCollie, vFile, fileScrim, filePane, workerDrawer);

const getOrMakeById = (id) => {
  if (!byId.has(id)) byId.set(id, makeEl("div", id));
  return byId.get(id);
};
const bySel = new Map();
const docListeners = new Map();
const doc = {
  hidden: false,
  title: "",
  activeElement: null,
  documentElement: makeEl("html"),
  body: makeEl("body"),
  querySelector(sel) {
    if (sel === "dialog[open]" || sel.includes(":popover-open")) return null;
    if (/^#[a-zA-Z0-9_-]+$/.test(sel)) return getOrMakeById(sel.slice(1));
    if (sel === ".rv-video .att-video-el") return rvBody.querySelector("video");
    const hit = appEl.querySelector(sel);
    if (hit) return hit;
    if (!bySel.has(sel)) bySel.set(sel, makeEl("div"));
    return bySel.get(sel);
  },
  querySelectorAll(sel) { return appEl.querySelectorAll(sel); },
  getElementById(id) { return getOrMakeById(id); },
  createElement(tag) { return makeEl(tag); },
  addEventListener(type, fn) {
    if (!docListeners.has(type)) docListeners.set(type, []);
    docListeners.get(type).push(fn);
  },
  removeEventListener(type, fn) {
    const arr = docListeners.get(type);
    if (!arr) return;
    const i = arr.indexOf(fn);
    if (i >= 0) arr.splice(i, 1);
  },
  dispatchEvent(ev) {
    const e = Object.assign({ defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } }, ev);
    for (const fn of [...(docListeners.get(e.type) || [])]) fn(e);
    return !e.defaultPrevented;
  },
  hasFocus() { return true; },
};

const revokedUrls = [];
let blobSeq = 1;
const FakeURL = {
  createObjectURL() { return "blob:test-media-" + (blobSeq++); },
  revokeObjectURL(u) { revokedUrls.push(u); },
};

let fetchImpl = async () => new Response("", { status: 404 });
const noopObs = class { observe() {} unobserve() {} disconnect() {} };
const ctx = {
  console, setTimeout, clearTimeout, setInterval: () => 0, clearInterval() {}, Promise, Map, Set, WeakMap, WeakSet,
  URL: FakeURL, URLSearchParams, Headers, Response, Blob, AbortController, TextEncoder, TextDecoder,
  MutationObserver: noopObs, ResizeObserver: noopObs, IntersectionObserver: noopObs,
  HTMLElement: { prototype: {} }, Element: { prototype: {} }, Node: { ELEMENT_NODE: 1 },
  Event: class { constructor(t) { this.type = t; } }, CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
  EventSource: class { close() {} addEventListener() {} },
  performance: { now: () => Date.now() },
  document: doc,
  navigator: { language: "zh-CN", languages: ["zh-CN"], userAgent: "Mozilla/5.0" },
  location: { hash: "#/collie", href: "http://127.0.0.1:7788/#/collie", origin: "http://127.0.0.1:7788", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {}, go() {} },
  localStorage: { _m: new Map(), getItem(k) { return this._m.has(k) ? this._m.get(k) : null; }, setItem(k, v) { this._m.set(k, String(v)); }, removeItem(k) { this._m.delete(k); } },
  sessionStorage: { _m: new Map(), getItem(k) { return this._m.has(k) ? this._m.get(k) : null; }, setItem(k, v) { this._m.set(k, String(v)); }, removeItem(k) { this._m.delete(k); } },
  innerWidth: 1440,
  innerHeight: 900,
  matchMedia: (q) => ({ matches: q.includes("min-width: 1281px") || q.includes("hover: hover") || q.includes("pointer: fine") || q.includes("prefers-reduced-motion: reduce"), addEventListener() {}, removeEventListener() {} }),
  requestAnimationFrame: (fn) => { fn(performance.now()); return 1; },
  cancelAnimationFrame() {},
  addEventListener() {},
  removeEventListener() {},
  dispatchEvent() {},
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  fetch: (...args) => fetchImpl(...args),
  CSS: { escape: (s) => String(s), supports: () => false },
  HTMLDialogElement: { prototype: {} },
};
ctx.window = ctx;
ctx.globalThis = ctx;
ctx.self = ctx;

const hookMarker = "  boot();";
const hookIdx = webAppJS.lastIndexOf(hookMarker);
assert.ok(hookIdx > 0, "expected boot() hook in webAppJS");
const instrumentedApp = webAppJS.slice(0, hookIdx) +
  "\n  globalThis.__mp4Test = { openFile, openWideFile, closeFilePane, showFilePane, stopPreviewMedia, bindVideoSource, DrawerShell, route, setView: (v) => { view = v; }, setBooted: (b) => { booted = !!b; }, setCachePreAuth: (v) => { cachePreAuth = !!v; }, setHubs: (h) => { hubs = h; }, mountAppViewerIfRegistered, videoDims };\n" +
  webAppJS.slice(hookIdx + hookMarker.length);

vm.runInNewContext(instrumentedApp, ctx, { filename: "app.js" });
vm.runInNewContext(webViewerJS, ctx, { filename: "app-viewer.js" });
const T = ctx.__mp4Test;
T.setBooted(true);
T.setCachePreAuth(false);
T.setView("collie");
T.mountAppViewerIfRegistered();

fetchImpl = async (url, init) => {
  const u = String(url);
  if (u.includes("as=video")) {
    const p = new URLSearchParams(u.split("?")[1] || "").get("path") || "~/demo.mp4";
    return new Response(null, {
      status: 200,
      headers: { "X-File-Kind": "video", "X-File-Size": "524288", "X-File-Path": p },
    });
  }
  if (u.includes("notes.md")) {
    return new Response("# Release Notes\n\nAll green.\n", {
      status: 200,
      headers: { "X-File-Kind": "text", "X-File-Size": "28", "X-File-Path": "~/notes.md" },
    });
  }
  return new Response("", { status: 404 });
};

(async () => {
  // Scenario A: Open MP4 -> play -> loadedmetadata -> click close button (×) -> immediate pause + src release + DOM cleanup
  await T.openFile("~/clips/explainer.mp4");
  assert.equal(fvBody.classList.contains("is-video"), true, "openFile MP4 adds .is-video on #fv-body");
  assert.equal(appEl.classList.contains("has-file"), true, "openFile shows #file-view");
  const vidA = fvBody.querySelector("video");
  assert.ok(vidA, "MP4 mounts <video> element");
  assert.equal(vidA.getAttribute("preload"), "metadata", "MP4 sets preload=metadata");
  assert.equal(vidA.hasAttribute("playsinline"), true, "MP4 sets playsinline");
  assert.equal(vidA.hasAttribute("controls"), true, "MP4 sets controls");
  assert.ok(vidA.src.includes("as=video#t=0.001"), "MP4 binds video stream with #t=0.001 first-frame hint");

  vidA.videoWidth = 1280;
  vidA.videoHeight = 720;
  doc.dispatchEvent({ type: "loadedmetadata", target: vidA });
  assert.equal(vidA.style.getPropertyValue("--vid-ar-ratio"), "1280 / 720", "loadedmetadata locks intrinsic aspect ratio");
  assert.equal(fvBody.querySelector(".fv-video").classList.contains("is-ready"), true, "loadedmetadata marks .fv-video.is-ready");

  await vidA.play();
  assert.equal(vidA.paused, false, "video is actively playing before close");
  filePane.dispatchEvent({ type: "click", target: fvCloseBtn });
  assert.equal(vidA.paused, true, "clicking × immediately pauses playing <video>");
  assert.equal(vidA.muted, true, "clicking × mutes <video> defensively");
  assert.equal(vidA.getAttribute("src"), null, "clicking × removes src attribute");
  assert.equal(vidA.src, "", "clicking × clears src property");
  assert.ok(vidA.loadCalls >= 1, "clicking × invokes load() to release stream/decoder");
  assert.equal(filePane.hidden, true, "reduced-motion close hides #file-view");
  assert.equal(fvBody.classList.contains("is-video"), false, "close clears .is-video class");
  assert.equal(fvBody.querySelectorAll("video").length, 0, "close leaves zero lingering <video> nodes");

  // Scenario B: Esc key & scrim click immediately stop playback
  await T.openFile("~/clips/explainer.mp4");
  const vidEsc = fvBody.querySelector("video");
  assert.equal(vidEsc.getAttribute("width"), "1280", "reopening cached MP4 reuses intrinsic width for 0-CLS");
  assert.equal(vidEsc.getAttribute("height"), "720", "reopening cached MP4 reuses intrinsic height for 0-CLS");
  assert.equal(vidEsc.style.getPropertyValue("--vid-ar-ratio"), "1280 / 720", "reopening cached MP4 pre-seeds --vid-ar-ratio");
  await vidEsc.play();
  doc.dispatchEvent({ type: "keydown", key: "Escape", keyCode: 27, isComposing: false });
  assert.equal(vidEsc.paused, true, "Escape key immediately pauses playing <video>");
  assert.equal(vidEsc.src, "", "Escape key releases <video> src");
  assert.ok(vidEsc.loadCalls >= 1, "Escape key calls load()");

  await T.openFile("~/clips/explainer.mp4");
  const vidScrim = fvBody.querySelector("video");
  await vidScrim.play();
  fileScrim.dispatchEvent({ type: "click", target: fileScrim });
  assert.equal(vidScrim.paused, true, "scrim click immediately pauses playing <video>");
  assert.equal(vidScrim.src, "", "scrim click releases <video> src");

  // Scenario C: Switch to another file (MP4 -> Markdown, then MP4 -> another MP4)
  await T.openFile("~/clips/explainer.mp4");
  const vidSwitchMd = fvBody.querySelector("video");
  await vidSwitchMd.play();
  await T.openFile("~/notes.md");
  assert.equal(vidSwitchMd.paused, true, "switching MP4 -> Markdown pauses old <video>");
  assert.equal(vidSwitchMd.getAttribute("src"), null, "switching MP4 -> Markdown removes old src");
  assert.ok(vidSwitchMd.loadCalls >= 1, "switching MP4 -> Markdown calls old load()");
  assert.equal(fvBody.classList.contains("is-video"), false, "Markdown preview removes .is-video");

  await T.openFile("~/clips/explainer.mp4");
  const vid1 = fvBody.querySelector("video");
  await vid1.play();
  await T.openFile("~/clips/second.mp4");
  const vid2 = fvBody.querySelector("video");
  assert.notEqual(vid2, vid1, "switching MP4 -> MP4 mounts fresh <video>");
  assert.equal(vid1.paused, true, "old MP4 is paused on switch");
  assert.equal(vid1.src, "", "old MP4 src is released on switch");
  assert.ok(vid2.src.includes("second.mp4"), "new MP4 binds new src");

  // Scenario D: Switching to Worker drawer via DrawerShell.closeRightDrawersForSwitch()
  await vid2.play();
  T.DrawerShell.closeRightDrawersForSwitch();
  assert.equal(vid2.paused, true, "switching to another right drawer pauses <video>");
  assert.equal(vid2.src, "", "switching to another right drawer releases src");
  assert.equal(filePane.hidden, true, "file drawer hidden after right-drawer switch");

  // Scenario E: Wide reader (#/file) route leave + <audio> with <source> + previewBlobUrl
  T.setView("file");
  ctx.location.hash = "#/file?path=~%2Fclips%2Fwide.mp4";
  await T.openWideFile("path=~%2Fclips%2Fwide.mp4");
  const rvVid = rvBody.querySelector("video");
  assert.ok(rvVid, "openWideFile mounts video inside #rv-body");
  assert.equal(rvBody.classList.contains("is-video"), true, "openWideFile adds .is-video on #rv-body");
  await rvVid.play();
  ctx.location.hash = "#/collie";
  T.route();
  assert.equal(rvVid.paused, true, "leaving #/file route pauses wide <video>");
  assert.equal(rvVid.src, "", "leaving #/file route releases wide <video> src");
  assert.ok(rvVid.loadCalls >= 1, "leaving #/file route calls load()");
  assert.equal(rvBody.querySelectorAll("video").length, 0, "leaving #/file clears wide video DOM");

  // Audio + <source> + previewBlobUrl cleanup
  T.showFilePane({ immediate: true });
  fvBody.classList.add("is-audio");
  fvBody.innerHTML = '<div class="fv-audio"><audio controls preload="metadata"><source src="/api/file?path=voice.mp3" type="audio/mpeg"></audio></div>';
  const aud = fvBody.querySelector("audio");
  aud.dataset.previewBlobUrl = "blob:audio-preview-99";
  aud.src = "blob:audio-preview-99";
  await aud.play();
  T.closeFilePane({ immediate: true });
  assert.equal(aud.paused, true, "closeFilePane pauses <audio>");
  assert.equal(aud.getAttribute("src"), null, "closeFilePane removes <audio> src");
  assert.equal(aud.querySelectorAll("source").length, 0, "closeFilePane removes child <source> nodes");
  assert.equal(revokedUrls.includes("blob:audio-preview-99"), true, "closeFilePane revokes previewBlobUrl");
  assert.ok(aud.loadCalls >= 1, "closeFilePane invokes audio.load()");

  // Scenario F: In-flight remote hub bindVideoSource is aborted on stopPreviewMedia (no post-close resurrection)
  T.setHubs([{ key: "remote", url: "https://remote.example", token: "tok" }]);
  let capturedSignal = null;
  let resolveFetch = null;
  fetchImpl = (url, init) => {
    capturedSignal = init?.signal || null;
    return new Promise((resolve) => { resolveFetch = resolve; });
  };
  const pendingVid = makeEl("video");
  const ac = new AbortController();
  pendingVid._mediaAbort = ac;
  let failCalls = 0;
  const bindPromise = T.bindVideoSource(pendingVid, "~/clips/remote.mp4", "!remote", () => { failCalls++; });
  T.stopPreviewMedia(pendingVid);
  assert.equal(ac.signal.aborted, true, "stopPreviewMedia aborts in-flight AbortController");
  assert.equal(capturedSignal, ac.signal, "bindVideoSource forwards media AbortSignal to fetch");
  resolveFetch(new Response("fake-video-bytes", { status: 200 }));
  await bindPromise;
  assert.equal(pendingVid.src, "", "aborted bindVideoSource never writes src after close");
  assert.equal(failCalls, 0, "aborted bindVideoSource does not trigger error banner");

  console.log("ALL_MP4_PREVIEW_AND_AUDIO_STOP_TESTS_PASSED");
  process.exit(0);
})().catch((err) => { console.error(err); process.exit(1); });
`

	out, err := runNodeScript(t, "..", script, ".")
	if err != nil {
		t.Fatalf("MP4 preview stage & media stop test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL_MP4_PREVIEW_AND_AUDIO_STOP_TESTS_PASSED") {
		t.Fatalf("missing completion marker:\n%s", string(out))
	}
}
