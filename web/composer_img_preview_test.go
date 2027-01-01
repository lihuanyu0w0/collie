package web

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestComposerPendingImagePreview(t *testing.T) {
	t.Parallel()

	// 1. Static CSS & lightbox guard checks.
	css01c2, err := rawFS.ReadFile("css/01c2-composer-pending-cite.css")
	if err != nil {
		t.Fatalf("read css/01c2-composer-pending-cite.css: %v", err)
	}
	for _, want := range []string{
		".file[data-fi-preview] { cursor: zoom-in;",
		".file[data-fi-preview]:not(.err):hover {",
		".file[data-fi-preview] > img.fi-thumb { cursor: zoom-in;",
		".file[data-fi-preview]:hover > img.fi-thumb { transform: scale(1.04); }",
		".file[data-fi-preview]:hover > img.fi-thumb { transform: none; }",
	} {
		if !strings.Contains(string(css01c2), want) {
			t.Errorf("css/01c2-composer-pending-cite.css missing %q", want)
		}
	}

	css06, err := rawFS.ReadFile("css/06a-decision-inplace-comments.css")
	if err != nil {
		t.Fatalf("read css/06a-decision-inplace-comments.css: %v", err)
	}
	for _, want := range []string{
		".ri-file-chip img[data-inline-file-preview] { cursor: zoom-in;",
		".ri-file-chip img[data-inline-file-preview]:hover { filter: brightness(.95); }",
		".ri-file-chip img[data-inline-file-preview] { transition: none; }",
	} {
		if !strings.Contains(string(css06), want) {
			t.Errorf("css/06a-decision-inplace-comments.css missing %q", want)
		}
	}

	js14, err := rawFS.ReadFile("js/14e-lightbox-stub.js")
	if err != nil {
		t.Fatalf("read js/14e-lightbox-stub.js: %v", err)
	}
	if !strings.Contains(string(js14), `!rawImg.closest(".thumb, .md-img-btn, .avatar, a[href], .ri-file-chip")`) {
		t.Errorf("js/14e-lightbox-stub.js must exclude .ri-file-chip from .msg img fallback")
	}

	js14p, err := rawFS.ReadFile("js/14p-file-lightbox.js")
	if err != nil {
		t.Fatalf("read js/14p-file-lightbox.js: %v", err)
	}
	if !strings.Contains(string(js14p), `!el.closest?.(".thumb, .md-img-btn, .avatar, .hello, a[href], .ri-file-chip")`) {
		t.Errorf("js/14p-file-lightbox.js must exclude .ri-file-chip from extractGalleryMediaEl")
	}
	if !strings.Contains(string(js14p), `|| /\.svg(?:$|[?#])/i.test(item.title || "")`) {
		t.Errorf("js/14p-file-lightbox.js should detect .svg via item.title for blob URLs")
	}

	// 2. Behavioral verification of openPendingImagePreview, bindFiles, and inline reply chips.
	root := filepath.Join("..")
	script := `
const vm = require("vm");
const assert = require("node:assert/strict");
const path = require("path");
const { readWebAppJS } = require(path.resolve("scripts/web-bundle.cjs"));
const appSrc = readWebAppJS(process.cwd());

function extractBetween(src, startMarker, endMarker) {
  const start = src.indexOf(startMarker);
  assert.ok(start >= 0, "missing start marker: " + startMarker);
  const end = src.indexOf(endMarker, start + startMarker.length);
  assert.ok(end > start, "missing end marker: " + endMarker);
  return src.slice(start, end);
}

const openPendingSrc = extractBetween(appSrc, "function openPendingImagePreview(", "async function uploadAttachmentEntry(");
const bindFilesSrc = extractBetween(appSrc, "function bindFiles(", "function formatWithFiles(");
const renderInlineFilesSrc = extractBetween(appSrc, "function renderInlineFilesHtml(", "function patchInlineFileProgressDom(");

const lightboxCalls = [];
const revokedUrls = [];
const inlineFilesMap = new Map();

function makeEl(tag = "DIV") {
  const listeners = new Map();
  return {
    tagName: tag,
    hidden: false,
    innerHTML: "",
    dataset: {},
    classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatch(type, ev) {
      for (const fn of (listeners.get(type) || [])) fn(ev);
    },
    querySelector: () => null,
    querySelectorAll: () => [],
  };
}

const box = makeEl("DIV");
const picker = makeEl("INPUT");
const ta = makeEl("TEXTAREA");
const form = makeEl("FORM");

const ctx = {
  URL: {
    revokeObjectURL(u) { revokedUrls.push(u); },
  },
  openLightbox(items, idx) {
    lightboxCalls.push({ items, idx });
  },
  $: (sel, rootEl) => {
    if (rootEl === form && sel === ".files") return box;
    if (rootEl === form && sel === 'input[type="file"]') return picker;
    if (rootEl === form && sel === "textarea") return ta;
    return null;
  },
  esc: (s) => String(s ?? "").replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;"),
  tx: (_k, fb) => fb,
  fmtSize: (n) => n + " B",
  shortFileName: (s) => s,
  IMG_SVG: "<svg class=\"fi-ico\"></svg>",
  VIDEO_SVG: "<svg class=\"fi-ico\"></svg>",
  FILE_SVG: "<svg class=\"fi-ico\"></svg>",
  VIDEO_EXT: /\.mp4$/i,
  inlineUploadTipOf: () => "",
  inlineUploadPctLabel: () => "",
  getInlineFiles: (id) => inlineFilesMap.get(id) || [],
  uploadAttachmentEntry: () => Promise.resolve(),
  retryAttachmentEntry: () => Promise.resolve(),
  enqueueAttachmentEntries: () => {},
  reconcileMobileViewportAfterReturn: () => {},
  toast: () => {},
  machineOfflineLabel: (m) => m,
  collectTransferFiles: () => [],
  extractHtmlDataImages: () => [],
  buildTransferEntries: () => [],
  readClipboardBitmapFallback: () => Promise.resolve(null),
  extractPastedRichLinks: () => null,
  insertPastedText: () => false,
  hasDragFiles: () => false,
  document: { activeElement: null, createElement: () => ({ innerHTML: "", firstElementChild: null }) },
};

vm.runInNewContext(
  openPendingSrc + "\n" + bindFilesSrc + "\n" + renderInlineFilesSrc + "\n" +
  "globalThis._test = { openPendingImagePreview, bindFiles, renderInlineFilesHtml };",
  ctx
);

const { openPendingImagePreview, bindFiles, renderInlineFilesHtml } = ctx._test;

// A. openPendingImagePreview filters non-images/failed/removed and maps index accurately.
const mixed = [
  { id: "1", name: "a.png", isImage: true, thumb: "blob:a", size: 100, path: "/tmp/a.png" },
  { id: "2", name: "doc.pdf", isImage: false, thumb: "", size: 200, path: "/tmp/doc.pdf" },
  { id: "3", name: "b.png", isImage: true, thumb: "blob:b", size: 300, uploading: true },
  { id: "4", name: "bad.heic", isImage: true, thumb: "blob:bad", thumbFailed: true },
  { id: "5", name: "gone.png", isImage: true, thumb: "blob:gone", removed: true },
];
assert.equal(openPendingImagePreview(mixed, 0), true);
assert.equal(lightboxCalls.length, 1);
assert.deepEqual(JSON.parse(JSON.stringify(lightboxCalls[0])), {
  items: [
    { url: "blob:a", title: "a.png", alt: "a.png" },
    { url: "blob:b", title: "b.png", alt: "b.png" },
  ],
  idx: 0,
});
assert.equal(openPendingImagePreview(mixed, 2), true);
assert.equal(lightboxCalls[1].idx, 1);
assert.equal(openPendingImagePreview(mixed, 1), false, "non-image must not open lightbox");
assert.equal(openPendingImagePreview(mixed, 3), false, "thumbFailed must not open lightbox");
assert.equal(openPendingImagePreview(mixed, 4), false, "removed must not open lightbox");
assert.equal(lightboxCalls.length, 2);

// B. bindFiles renders data-fi-preview only on previewable images, and rm does not trigger preview.
bindFiles(form, () => "", {});
form._restoreFiles([
  { id: "f1", name: "shot.png", isImage: true, thumb: "blob:shot", size: 512, path: "/tmp/shot.png" },
  { id: "f2", name: "notes.txt", isImage: false, thumb: "", size: 64, path: "/tmp/notes.txt" },
]);
assert.ok(box.innerHTML.includes('data-fi-preview="0"'), "image chip renders data-fi-preview");
assert.ok(!box.innerHTML.includes('data-fi-preview="1"'), "non-image chip omits data-fi-preview");

// Click preview on image chip -> opens lightbox.
lightboxCalls.length = 0;
let prevDefaulted = false;
box.dispatch("click", {
  preventDefault() { prevDefaulted = true; },
  target: {
    closest(sel) {
      if (sel === "[data-fi-preview]") return { dataset: { fiPreview: "0" } };
      return null;
    },
  },
});
assert.equal(prevDefaulted, true);
assert.equal(lightboxCalls.length, 1);
assert.deepEqual(JSON.parse(JSON.stringify(lightboxCalls[0])), {
  items: [{ url: "blob:shot", title: "shot.png", alt: "shot.png" }],
  idx: 0,
});

// Click remove button (inside image chip) -> removes & revokes blob, does NOT open lightbox.
lightboxCalls.length = 0;
revokedUrls.length = 0;
box.dispatch("click", {
  preventDefault() {},
  target: {
    closest(sel) {
      if (sel === "[data-rm]") return { dataset: { rm: "0" } };
      if (sel === "[data-fi-preview]") return { dataset: { fiPreview: "0" } };
      return null;
    },
  },
});
assert.equal(lightboxCalls.length, 0, "clicking delete × must not trigger preview");
assert.deepEqual(revokedUrls, ["blob:shot"], "deleting attachment revokes its blob URL");
assert.equal(form._files.length, 1);
assert.equal(form._files[0].id, "f2");

// C. Inline reply chips render data-inline-file-preview only for previewable images.
inlineFilesMap.set("e42", [
  { id: "i1", name: "inline.png", isImage: true, thumb: "blob:inline" },
  { id: "i2", name: "spec.pdf", isImage: false, thumb: "" },
  { id: "i3", name: "broken.png", isImage: true, thumb: "blob:broken", thumbFailed: true },
]);
const inlineHtml = renderInlineFilesHtml("e42");
assert.ok(inlineHtml.includes('data-inline-file-preview="0" data-inline-file-entry="e42"'), "inline image chip has preview attrs");
assert.ok(!inlineHtml.includes('data-inline-file-preview="1"'), "inline non-image omits preview attrs");
assert.ok(!inlineHtml.includes('data-inline-file-preview="2"'), "inline thumbFailed omits preview attrs");

// Verify click handler order in 06-collie-asks-compose.js: rmFileBtn before previewFileEl, and mousedown guard includes [data-inline-file-preview].
const rmIdx = appSrc.indexOf('const rmFileBtn = ev.target.closest("[data-inline-file-rm]");');
const pvIdx = appSrc.indexOf('const previewFileEl = ev.target.closest("[data-inline-file-preview]");');
assert.ok(rmIdx > 0 && pvIdx > rmIdx, "inline click handler must check rmFileBtn before previewFileEl");
assert.ok(
  appSrc.includes('button[data-inline-file-rm], button[data-inline-file-retry], [data-inline-file-preview]'),
  "inline mousedown focus guard must include [data-inline-file-preview]"
);
`
	if out, err := runNodeScript(t, root, script); err != nil {
		t.Fatalf("node behavioral test failed: %v\n%s", err, string(out))
	}
}
