package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSvgResponsiveLightboxAndCopyContracts(t *testing.T) {
	t.Parallel()

	css06Bytes, err := rawFS.ReadFile("css/06d-gfm-tables-callouts-visuals.css")
	if err != nil {
		t.Fatalf("read css/06d-gfm-tables-callouts-visuals.css: %v", err)
	}
	css06 := string(css06Bytes)
	for _, want := range []string{
		".rv-svg .rv-svg-stage { overflow-x: hidden; }",
		".rv-svg-stage svg {\n  display: block;\n  width: min(100%, var(--rv-max-w, 100%));\n  max-width: 100%;\n  height: auto;\n  max-height: min(68dvh, 560px);",
		".rv-ico[data-copied] .ic-copy { display: none; }",
		".rv-ico[data-copied] .ic-ok { display: block; }",
	} {
		if !strings.Contains(css06, want) {
			t.Errorf("css/06d-gfm-tables-callouts-visuals.css missing %q", want)
		}
	}

	css02Bytes, err := rawFS.ReadFile("css/02c-lightbox-compare-bars.css")
	if err != nil {
		t.Fatalf("read css/02c-lightbox-compare-bars.css: %v", err)
	}
	css02 := string(css02Bytes)
	for _, want := range []string{
		"--lb-svg-pad-x: 24px;",
		"--lb-svg-pad-y: 20px;",
		"--lb-svg-inner-w: calc(var(--lb-svg-max-w) - var(--lb-svg-pad-x) * 2 - 2px);",
		"--lb-svg-inner-h: calc(var(--lb-svg-max-h) - var(--lb-svg-pad-y) * 2 - 2px);",
		"overflow: hidden;",
		".lb-svg.has-ar svg {\n  width: min(var(--lb-svg-inner-w), calc(var(--lb-svg-inner-h) * var(--lb-svg-ar)));\n  height: auto;\n  aspect-ratio: var(--lb-svg-ar);",
		".lb-btn[data-copied] .ic-copy { display: none; }",
		".lb-btn[data-copied] .ic-ok { display: block; }",
	} {
		if !strings.Contains(css02, want) {
			t.Errorf("css/02c-lightbox-compare-bars.css missing %q", want)
		}
	}

	indexBytes, err := rawFS.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	indexHTML := string(indexBytes)
	for _, want := range []string{
		`id="lb-copy"`,
		`data-i18n-aria="lb.copyImageAria"`,
		`data-i18n-title="lb.copyImage"`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("web/index.html missing %q", want)
		}
	}

	i18nBytes, err := rawFS.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read i18n.js: %v", err)
	}
	i18n := string(i18nBytes)
	for _, key := range []string{
		`"lb.copyImage"`,
		`"lb.copyImageAria"`,
		`"rv.copyImage"`,
		`"rv.copyImageAria"`,
		`"rv.imgCopied"`,
		`"rv.imgDownloaded"`,
		`"rv.imgCopyFailed"`,
	} {
		if strings.Count(i18n, key) < 2 {
			t.Errorf("web/i18n.js must define %s in both zh and en locales", key)
		}
	}

	demoCSS, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	if !strings.Contains(string(demoCSS), ".lb-svg.has-ar svg") || !strings.Contains(string(demoCSS), "width: min(100%, var(--rv-max-w, 100%));") {
		t.Errorf("docs/demo/app.css is out of sync (run `sh scripts/demo.sh`)")
	}
}

func TestSvgResponsiveSizingAndCopyImageBehavior(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}

	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	jsTest := `
const assert = require("node:assert/strict");
const path = require("node:path");
const vm = require("node:vm");

const root = process.argv[1];
const bundle = require(path.resolve(root, "scripts/web-bundle.cjs"));
const appSrc = bundle.readWebAppJS(root);
const viewerSrc = bundle.readWebAppViewerJS(root);

let bootFinished = false;
function makeEl(tag = "div") {
  const attrs = new Map();
  const listeners = new Map();
  const classSet = new Set();
  const el = {
    tagName: String(tag).toUpperCase(),
    localName: String(tag).toLowerCase(),
    nodeType: 1,
    hidden: false,
    disabled: false,
    _html: "",
    _text: "",
    children: [],
    parentNode: null,
    parentElement: null,
    dataset: {},
    style: {
      _props: new Map(),
      setProperty(k, v) { this._props.set(k, String(v)); },
      getPropertyValue(k) { return this._props.get(k) || ""; },
      removeProperty(k) { this._props.delete(k); },
      width: "", maxWidth: "", height: "", maxHeight: "",
      margin: "", transform: "", display: "", minHeight: "",
      colorScheme: "", cssText: "",
    },
    get className() { return [...classSet].join(" "); },
    set className(v) {
      classSet.clear();
      for (const c of String(v || "").trim().split(/\s+/).filter(Boolean)) classSet.add(c);
    },
    classList: {
      add(...cs) { for (const c of cs) if (c) classSet.add(c); },
      remove(...cs) { for (const c of cs) classSet.delete(c); },
      toggle(c, force) {
        if (force === undefined) { if (classSet.has(c)) { classSet.delete(c); return false; } classSet.add(c); return true; }
        if (force) { classSet.add(c); return true; }
        classSet.delete(c); return false;
      },
      contains(c) { return classSet.has(c); },
    },
    get isConnected() { return true; },
    get childNodes() { return this.children; },
    get childElementCount() { return this.children.length; },
    get attributes() { return [...attrs.entries()].map(([name, value]) => ({ name, value })); },
    setAttribute(k, v) {
      const val = String(v);
      attrs.set(k, val);
      if (k.startsWith("data-")) {
        const dk = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        this.dataset[dk] = val;
      }
      if (k === "class") this.className = val;
      if (k === "id") this.id = val;
    },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) {
      attrs.delete(k);
      if (k.startsWith("data-")) {
        const dk = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        delete this.dataset[dk];
      }
    },
    hasAttribute(k) { return attrs.has(k); },
    addEventListener(ev, fn) {
      if (!listeners.has(ev)) listeners.set(ev, []);
      listeners.get(ev).push(fn);
    },
    removeEventListener() {},
    dispatch(ev, payload) {
      for (const fn of listeners.get(ev) || []) fn(payload);
    },
    appendChild(child) {
      child.parentNode = this;
      child.parentElement = this;
      this.children.push(child);
      return child;
    },
    append(...ns) { for (const n of ns) if (n && typeof n === "object") this.appendChild(n); },
    replaceChildren(...nodes) {
      this.children = [];
      for (const n of nodes) if (n && typeof n === "object") this.appendChild(n);
    },
    remove() {
      if (this.parentNode) {
        const idx = this.parentNode.children.indexOf(this);
        if (idx >= 0) this.parentNode.children.splice(idx, 1);
        this.parentNode = null;
        this.parentElement = null;
      }
    },
    click() { this._clicked = true; },
    focus() {},
    cloneNode(deep = false) {
      const cp = makeEl(this.localName || this.tagName);
      cp.namespaceURI = this.namespaceURI;
      for (const [k, v] of attrs.entries()) cp.setAttribute(k, v);
      cp.style.width = this.style.width;
      cp.style.maxWidth = this.style.maxWidth;
      cp.style.height = this.style.height;
      cp.style.display = this.style.display;
      for (const [k, v] of this.style._props.entries()) cp.style.setProperty(k, v);
      cp._text = this._text;
      cp._html = this._html;
      if (deep) for (const c of this.children) cp.appendChild(c.cloneNode(true));
      return cp;
    },
    get outerHTML() {
      const tag = this.localName || this.tagName.toLowerCase();
      const entries = new Map(attrs);
      const styleBits = [];
      if (this.style.width) styleBits.push("width:" + this.style.width);
      if (this.style.maxWidth) styleBits.push("max-width:" + this.style.maxWidth);
      if (this.style.height) styleBits.push("height:" + this.style.height);
      if (styleBits.length && !entries.has("style")) entries.set("style", styleBits.join(";"));
      const attrStr = [...entries.entries()].map(([k, v]) => " " + k + '="' + String(v).replace(/"/g, "&quot;") + '"').join("");
      const inner = this.children.length ? this.children.map((c) => c.outerHTML).join("") : (this._html || this._text);
      return "<" + tag + attrStr + ">" + inner + "</" + tag + ">";
    },
    querySelector(sel) { return this.querySelectorAll(sel)[0] || (!bootFinished ? makeEl("div") : null); },
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => {
        for (const c of n.children || []) {
          if (sel === "svg" && c.localName === "svg") out.push(c);
          else if (sel.startsWith(".") && c.classList.contains(sel.slice(1))) out.push(c);
          else if (sel.includes(".rv-svg-stage") && c.classList.contains("rv-svg-stage")) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    },
    getBoundingClientRect: () => ({ top: 0, bottom: 100, left: 0, right: 600, width: 600, height: 100 }),
    get innerHTML() { return this._html; },
    set innerHTML(v) { this._html = String(v || ""); this.children = []; },
    get textContent() { return this._text; },
    set textContent(v) { this._text = String(v || ""); },
  };
  return el;
}

const byId = new Map();
const getById = (id) => {
  if (!byId.has(id)) {
    const el = makeEl(id === "lightbox" ? "dialog" : "div");
    el.id = id;
    if (id === "lightbox") {
      el.open = false;
      el.showModal = () => { el.open = true; };
      el.close = () => { el.open = false; el.dispatch("close"); };
    }
    byId.set(id, el);
  }
  return byId.get(id);
};

const downloads = [];
const canvasDraws = [];
const toasts = [];
let clipWrites = [];
let clipMode = "ok"; // "ok" | "reject" | "unavailable"
let isSecure = true;

class FakeImage {
  set src(v) {
    this._src = v;
    queueMicrotask(() => this.onload && this.onload());
  }
  get src() { return this._src; }
}

class FakeClipboardItem {
  constructor(map) { this.map = map; }
}

const docEl = makeEl("html");
const headEl = makeEl("head");
const bodyEl = makeEl("body");
const doc = {
  documentElement: docEl,
  head: headEl,
  body: bodyEl,
  hidden: false,
  createElement(tag) {
    const low = String(tag).toLowerCase();
    if (low === "canvas") {
      const rec = { width: 0, height: 0, fillStyle: "", fills: [], draws: [] };
      const c = {
        get width() { return rec.width; },
        set width(v) { rec.width = v; },
        get height() { return rec.height; },
        set height(v) { rec.height = v; },
        getContext() {
          return {
            set fillStyle(v) { rec.fillStyle = v; },
            get fillStyle() { return rec.fillStyle; },
            fillRect(x, y, w, h) { rec.fills.push({ x, y, w, h, color: rec.fillStyle }); },
            drawImage(img, x, y, w, h) { rec.draws.push({ src: img._src, x, y, w, h }); },
          };
        },
        toBlob(cb, mime) {
          canvasDraws.push(rec);
          cb(new Blob(["PNG:" + rec.width + "x" + rec.height], { type: mime || "image/png" }));
        },
      };
      return c;
    }
    const el = makeEl(low);
    if (low === "a") {
      el.click = () => { downloads.push({ href: el.href, download: el.download }); };
    }
    return el;
  },
  importNode: (node, deep) => node.cloneNode(!!deep),
  createDocumentFragment: () => makeEl("#FRAGMENT"),
  getElementById: (id) => getById(id),
  querySelector: (sel) => (sel.startsWith("#") ? getById(sel.slice(1)) : makeEl("div")),
  querySelectorAll: () => [],
  addEventListener() {},
  hasFocus: () => true,
};

const ctx = {
  console,
  document: doc,
  window: null,
  location: { protocol: "https:", hostname: "collie.example", hash: "", search: "", pathname: "/", origin: "https://collie.example", href: "https://collie.example/" },
  history: { state: {}, replaceState() {}, back() {} },
  navigator: {
    userAgent: "NodeTest",
    get clipboard() {
      if (clipMode === "unavailable") return undefined;
      return {
        write(items) {
          clipWrites.push(items);
          if (clipMode === "reject") return Promise.reject(new Error("NotAllowedError"));
          return Promise.resolve();
        },
      };
    },
  },
  get isSecureContext() { return isSecure; },
  get ClipboardItem() { return clipMode === "unavailable" ? undefined : FakeClipboardItem; },
  Image: FakeImage,
  XMLSerializer: class { serializeToString(n) { return n.outerHTML; } },
  localStorage: { getItem: () => null, setItem() {} },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  MutationObserver: class { observe() {} },
  EventSource: class { addEventListener() {} close() {} },
  CSS: { escape: (s) => String(s) },
  URL: {
    createObjectURL: (b) => "blob:mock/" + (b?.size || 0),
    revokeObjectURL() {},
  },
  URLSearchParams,
  Blob,
  performance: { now: () => 0 },
  requestAnimationFrame: (fn) => { fn(); return 0; },
  cancelAnimationFrame() {},
  setTimeout: () => 1,
  clearTimeout() {},
  setInterval: () => 1,
  clearInterval() {},
  addEventListener() {},
  removeEventListener() {},
  dispatchEvent() {},
  Event,
  HTMLDialogElement: { prototype: {} },
  getComputedStyle: () => ({ getPropertyValue: (k) => (k === "--bg" ? (docEl.dataset.theme === "dark" ? "#111113" : "#ffffff") : "") }),
  fetch: () => Promise.reject(new Error("no network")),
  innerWidth: 1440,
  innerHeight: 900,
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
assert.ok(appSrc.includes(marker));
const instrumented = appSrc.replace(
  marker,
  "  toast = (m, t) => toasts.push({ m, t });\n" +
  "  globalThis.__test = { mdRender, computeResponsiveSvgMetrics, applyResponsiveSvgSizing, syncRichStageScroll, resolveSvgExportSize, buildRasterizableSvgXml, rasterizeSvgToPngBlob, copySvgElementAsPng, buildAppViewerHost };\n})();"
);
ctx.toasts = toasts;
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
vm.runInNewContext(viewerSrc, ctx, { filename: "web/app-viewer.js" });
bootFinished = true;

const T = ctx.__test;

async function main() {
  // 1. Inline SVG toolbar includes copy-image button alongside source toggle and fullscreen expand
  const bt3 = "\x60\x60\x60";
  const mdHtml = T.mdRender(bt3 + 'svg\n<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 980 606"><rect width="980" height="606"/></svg>\n' + bt3);
  assert.ok(mdHtml.includes('data-rv-copy-img="svg"'), "SVG card toolbar includes copy-image button");
  assert.ok(mdHtml.includes('data-rv-toggle="source"') && mdHtml.includes('data-rv-expand="svg"'), "preserves source toggle and fullscreen expand");

  // 2. Responsive sizing for 980x606 SVG (with or without explicit width/height attributes, with small 11px text)
  const svg980 = makeEl("svg");
  svg980.setAttribute("xmlns", "http://www.w3.org/2000/svg");
  svg980.setAttribute("viewBox", "0 0 980 606");
  svg980.setAttribute("width", "980");
  svg980.setAttribute("height", "606");
  const txt = makeEl("text");
  txt.setAttribute("font-size", "11");
  txt.textContent = "Small label";
  svg980.appendChild(txt);

  const metrics = T.computeResponsiveSvgMetrics(svg980, "svg");
  assert.equal(metrics.natW, 980);
  assert.equal(metrics.vbH, 606);
  assert.equal(metrics.minW, 0, "inline SVG must NOT enforce minW horizontal overflow floor");

  T.applyResponsiveSvgSizing(svg980, "svg");
  assert.equal(svg980.getAttribute("width"), null, "removes fixed width attribute");
  assert.equal(svg980.getAttribute("height"), null, "removes fixed height attribute");
  assert.equal(svg980.style.display, "block");
  assert.equal(svg980.style.maxWidth, "100%");
  assert.equal(svg980.style.height, "auto");
  assert.equal(svg980.style.width, "min(100%, 906px)");
  assert.equal(svg980.dataset.rvNatW, "980");
  assert.equal(svg980.dataset.rvVbH, "606");

  // 3. No false scroll cue when SVG fits cleanly inside stage
  const card = makeEl("div");
  card.className = "rv-card rv-svg is-ready";
  const stage = makeEl("div");
  stage.className = "rv-stage rv-svg-stage";
  stage.clientWidth = 680;
  stage.scrollWidth = 680;
  stage.scrollLeft = 0;
  stage.appendChild(svg980);
  card.appendChild(stage);
  T.syncRichStageScroll(card);
  assert.equal(card.classList.contains("is-scrollable"), false);
  assert.equal(card.classList.contains("can-scroll-r"), false);
  assert.equal(card.classList.contains("can-scroll-l"), false);

  // 4. 2x DPR rasterization preserves exact viewBox aspect ratio (980x606 -> 1960x1212) and opaque backdrop
  const expSize = T.resolveSvgExportSize(svg980);
  assert.equal(expSize.width, 980);
  assert.equal(expSize.height, 606);
  assert.equal(expSize.viewBox, "0 0 980 606");

  const xml = T.buildRasterizableSvgXml(svg980, { width: 1960, height: 1212, viewBox: expSize.viewBox, lightCanvas: true });
  assert.ok(xml.includes('width="1960"') && xml.includes('height="1212"'), "raster XML uses 2x pixel size: " + xml);
  assert.ok(xml.includes('viewBox="0 0 980 606"'), "raster XML preserves full viewBox");
  assert.ok(!xml.includes("max-width:100%"), "raster XML strips runtime layout inline styles");
  assert.equal(svg980.style.maxWidth, "100%", "rasterizing must NOT mutate live DOM SVG");

  // 5a. Secure context clipboard write (synchronous ClipboardItem with Promise<Blob>)
  const copyBtn = makeEl("button");
  isSecure = true;
  clipMode = "ok";
  clipWrites = [];
  downloads.length = 0;
  toasts.length = 0;
  canvasDraws.length = 0;

  const resClip = await T.copySvgElementAsPng(svg980, { button: copyBtn, lightCanvas: true, filename: "diagram.svg" });
  assert.equal(resClip.ok, true);
  assert.equal(resClip.mode, "clipboard");
  assert.equal(resClip.width, 1960);
  assert.equal(resClip.height, 1212);
  assert.equal(clipWrites.length, 1, "writes PNG ClipboardItem to navigator.clipboard");
  assert.ok(clipWrites[0][0] instanceof FakeClipboardItem);
  const resolvedBlob = await clipWrites[0][0].map["image/png"];
  assert.equal(resolvedBlob.type, "image/png");
  assert.equal(canvasDraws[0].width, 1960);
  assert.equal(canvasDraws[0].height, 1212);
  assert.equal(canvasDraws[0].fills[0].color, "#ffffff", "lightCanvas backs PNG with crisp #ffffff");
  assert.equal(copyBtn.hasAttribute("data-copied"), true, "flashes copied checkmark state");
  assert.equal(downloads.length, 0, "does not download when clipboard succeeds");
  assert.ok(toasts[toasts.length - 1].m.includes("已复制"), "toasts clipboard copy feedback");

  // 5b. Non-secure HTTP context automatically degrades to .png download with clear feedback
  isSecure = false;
  clipWrites = [];
  downloads.length = 0;
  toasts.length = 0;
  copyBtn.removeAttribute("data-copied");
  const resHttp = await T.copySvgElementAsPng(svg980, { button: copyBtn, lightCanvas: true, filename: "diagram.svg" });
  assert.equal(resHttp.ok, true);
  assert.equal(resHttp.mode, "download");
  assert.equal(clipWrites.length, 0, "skips clipboard write on non-secure HTTP");
  assert.equal(downloads.length, 1, "auto-downloads PNG on non-secure HTTP");
  assert.equal(downloads[0].download, "diagram.png");
  assert.equal(copyBtn.hasAttribute("data-copied"), true);
  assert.ok(toasts[toasts.length - 1].m.includes("PNG"), "toasts PNG download feedback");

  // 5c. Permission denied on clipboard.write gracefully degrades to .png download
  isSecure = true;
  clipMode = "reject";
  clipWrites = [];
  downloads.length = 0;
  toasts.length = 0;
  copyBtn.removeAttribute("data-copied");
  const resDenied = await T.copySvgElementAsPng(svg980, { button: copyBtn, lightCanvas: false, filename: "mermaid-diagram.svg" });
  assert.equal(resDenied.ok, true);
  assert.equal(resDenied.mode, "download");
  assert.equal(clipWrites.length, 1, "attempts clipboard first");
  assert.equal(downloads.length, 1, "falls back to PNG download on clipboard rejection");
  assert.equal(downloads[0].download, "mermaid-diagram.png");

  // 6. Lightbox SVG mount sets aspect ratio (--lb-svg-ar + .has-ar), strips bubble styles, enables #lb-copy
  const viewerApi = ctx.__collieRegisterViewer(T.buildAppViewerHost());
  const lbSvg = getById("lb-svg");
  const lbCopy = getById("lb-copy");
  viewerApi.openLightbox([{ svgNode: svg980.cloneNode(true), svgHtml: svg980.outerHTML, lightCanvas: true, title: "SVG 图表", dlName: "diagram.svg" }], 0);
  assert.equal(lbSvg.hidden, false);
  assert.equal(lbSvg.classList.contains("has-ar"), true, "lightbox sets .has-ar for symmetric proportional fit");
  assert.equal(lbSvg.classList.contains("is-scrollable"), false, "lightbox never enables clipped horizontal overflow mode");
  const arVal = parseFloat(lbSvg.style.getPropertyValue("--lb-svg-ar"));
  assert.ok(Math.abs(arVal - (980 / 606)) < 0.0001, "sets exact --lb-svg-ar: " + arVal);
  const mounted = lbSvg.querySelector("svg");
  assert.equal(mounted.style.width, "", "clears inline bubble width style in lightbox");
  assert.equal(mounted.style.maxWidth, "", "clears inline bubble maxWidth style in lightbox");
  assert.equal(lbCopy.disabled, false, "enables #lb-copy in lightbox toolbar");

  console.log("SVG_RESPONSIVE_COPY_TESTS_PASSED");
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	cmd := exec.Command(nodeBin, "-e", jsTest, root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("svg responsive copy JS test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "SVG_RESPONSIVE_COPY_TESTS_PASSED") {
		t.Fatalf("unexpected test output:\n%s", string(out))
	}
}
