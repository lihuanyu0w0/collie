package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"sort"
	"sync"
	"time"
)

// AppJSHeader and AppJSFooter wrap the modular web/js/*.js files inside the
// single strict-mode IIFE closure so all hoisted functions and shared lexical
// state keep their exact evaluation order without global pollution or TDZ bugs.
const (
	AppJSHeader       = "/* Collie — web console + super-agent for herdr. No build step, no framework. */\n(() => {\n  \"use strict\";\n"
	AppJSFooter       = "})();\n"
	AppPanelsJSHeader = "/* Collie — lazy automation/peers/memory/settings panels. No build step, no framework. */\nwindow.__collieRegisterPanels = function(__H) {\n  \"use strict\";\n"
	AppPanelsJSFooter = "  return __panelsExport;\n};\n"
	AppWorkerJSHeader = "/* Collie — lazy worker live task drawer. No build step, no framework. */\nwindow.__collieRegisterWorker = function(__H) {\n  \"use strict\";\n"
	AppWorkerJSFooter = "  return __workerExport;\n};\n"
	AppViewerJSHeader = "/* Collie — lazy file viewer & image lightbox. No build step, no framework. */\nwindow.__collieRegisterViewer = function(__H) {\n  \"use strict\";\n"
	AppViewerJSFooter = "  return __viewerExport;\n};\n"
)

// AppJSFiles is the deterministic load order for the modular browser runtime
// assembled into /app.js. Every file is standalone-valid JS (passes `node --check`).
var AppJSFiles = []string{
	"js/00-core-api-pickers.js",
	"js/00b-shared-sse.js",
	"js/01a-auth-hub-state.js",
	"js/01-auth-state-notify.js",
	"js/01c-notify-pins.js",
	"js/01d-reactions-motion.js",
	"js/01e-read-cursors.js",
	"js/01f-sup-norm-worker-state.js",
	"js/01b-notify-triage.js",
	"js/02-sidebar-routing.js",
	"js/02b-mobile-home.js",
	"js/02c-mobile-topbar-anim.js",
	"js/02d-mobile-nav-router.js",
	"js/02e-mobile-edge-swipe.js",
	"js/03-collie-header.js",
	"js/04-collie-chat.js",
	"js/04b-collie-chat-receipts.js",
	"js/04c-collie-chat-threads.js",
	"js/04d-collie-chat-paging.js",
	"js/05a-collie-search.js",
	"js/05b-collie-chat-render.js",
	"js/05c-collie-chat-motion.js",
	"js/05d-message-actions.js",
	"js/06-collie-onboarding.js",
	"js/06-super-render.js",
	"js/06-super-scroll.js",
	"js/06-collie-asks-compose.js",
	"js/06a-pending-queue.js",
	"js/07a-automation.js",
	"js/07c-local-plugins.js",
	"js/11a-ext-history.js",
	"js/11b-prefs-ui.js",
	"js/11c-devices-updates.js",
	"js/12-agent-view.js",
	"js/12b-agent-chat-stream.js",
	"js/12c-agent-thread-render.js",
	"js/12a-stream-pacer.js",
	"js/13-worker-timeline.js",
	"js/13b-worker-time.js",
	"js/14a-syntax-highlight.js",
	"js/14b-file-fetch-state.js",
	"js/14c-thumbs-gallery-acts.js",
	"js/14d-rich-ui-state.js",
	"js/14e-lightbox-stub.js",
	"js/15a-drawer-layout-metrics.js",
	"js/15b-drawer-desktop-glide.js",
	"js/15c-drawer-return-motion.js",
	"js/15d-file-pane-drag.js",
	"js/15e-sidebar-dock-shell.js",
	"js/16-notebook.js",
	"js/16a-notebook-pins.js",
	"js/17a-notebook-threads.js",
	"js/17d-topic-switch-state-popovers.js",
	"js/17e-topbar-pinned-stage-ui.js",
	"js/17f-topic-paging-navigation.js",
	"js/17g-topic-pin-rename-wiring.js",
	"js/17b-today-view.js",
	"js/17c-today-live-anim.js",
	"js/18a-worker-drawer-stub.js",
	"js/18b-mobile-worker-switcher.js",
	"js/19-markdown-visuals.js",
	"js/19c-svg-sanitize-export.js",
	"js/19d-svg-mermaid-stage.js",
	"js/19e-html-cards-observers.js",
	"js/19f-markdown-render.js",
	"js/19a-markdown-stream.js",
	"js/19b-compare-primitive.js",
	"js/20a-input-upload.js",
	"js/20b-paste-upload-bind.js",
	"js/20c-user-render-composer.js",
	"js/20d-menus-launcher.js",
	"js/20e-viewport-kb-flip.js",
	"js/20-input-menus-boot.js",
	"js/20f-lazy-hosts-quota-share.js",
	"js/20g-selection-quote.js",
	"js/20h-cite-rank.js",
	"js/20i-cite-popover-entry.js",
}

// AppPanelsJSFiles is the deterministic load order for the on-demand lazy
// panels bundle assembled into /app-panels.js (automation tabs, peers modal,
// memory editor, integrations & settings). Excluded from first-screen /app.js.
var AppPanelsJSFiles = []string{
	"js/07p-panels-bridge.js",
	"js/05a-collie-search-timeline.js",
	"js/07b-integrations.js",
	"js/07d-local-plugins-panel.js",
	"js/08a-peers-invite-compose.js",
	"js/08b-peers-chat-scan.js",
	"js/08-peers.js",
	"js/08c-peers-edit-modal.js",
	"js/08d-peers-events.js",
	"js/09-memory.js",
	"js/10-inbox-timers-settings.js",
	"js/11p-prefs-panel.js",
	"js/11p-devices-panel.js",
	"js/10p-panels-export.js",
}

// AppWorkerJSFiles is the deterministic load order for the on-demand lazy
// worker-drawer bundle assembled into /app-worker.js. Excluded from /app.js.
var AppWorkerJSFiles = []string{
	"js/18p-worker-bridge.js",
	"js/18-worker-drawer.js",
	"js/18c-worker-drawer-screen-meta.js",
	"js/18d-worker-drawer-history-stream.js",
	"js/18e-worker-drawer-lifecycle.js",
	"js/18p-worker-export.js",
}

// AppViewerJSFiles is the deterministic load order for the on-demand lazy
// file-viewer and fullscreen image lightbox bundle assembled into /app-viewer.js.
// Excluded from first-screen /app.js.
var AppViewerJSFiles = []string{
	"js/14p-viewer-bridge.js",
	"js/14p-file-lightbox.js",
	"js/14p-viewer-export.js",
}

// AppCSSFiles is the deterministic cascade order for the modular stylesheets
// assembled into /app.css.
var AppCSSFiles = []string{
	"css/00-tokens-layout.css",
	"css/01-conversation-composer.css",
	"css/01a-msg-actions-reactions.css",
	"css/01b-selection-bubbles-sys.css",
	"css/01c-approval-keybar.css",
	"css/01c2-composer-pending-cite.css",
	"css/01c3-undo-grounding-plugins.css",
	"css/01g-topic-switcher.css",
	"css/01h-today-view.css",
	"css/01d-mobile-nav.css",
	"css/01e-mobile-drawer.css",
	"css/01f-mobile-worker-switch.css",
	"css/02-drawers-files-lightbox.css",
	"css/02a-worker-drawer-responsive.css",
	"css/02b-mobile-sheet-file-links.css",
	"css/02c-lightbox-compare-bars.css",
	"css/03-responsive-views-pickers.css",
	"css/03a-prefs-pickers-settings.css",
	"css/03b-routines-timers-working.css",
	"css/03c-sidebar-cards-threads-pop.css",
	"css/04-integrations-peers.css",
	"css/04a-plugins-peer-shell.css",
	"css/04b-peers-friends-chat.css",
	"css/04c-peers-squads-notes.css",
	"css/05-notebook-sidecard.css",
	"css/06a-decision-inplace-comments.css",
	"css/06-rich-rendering-motion.css",
	"css/06c-media-csv-code-gallery.css",
	"css/06d-gfm-tables-callouts-visuals.css",
	"css/06e-rich-blocks-chat-motion.css",
	"css/06b-compare-primitive.css",
	"css/07-header-onboarding-sidebar.css",
	"css/08-worker-timeline-cot.css",
	"css/08b-worker-time.css",
	"css/09-liquid-glass.css",
}

// AssembleAppJS concatenates AppJSFiles from fsys inside AppJSHeader/AppJSFooter
// verbatim, preserving comments and markers for source-level checks and demo builds.
func AssembleAppJS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(AppJSHeader)
	for _, name := range AppJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(part)
	}
	buf.WriteString(AppJSFooter)
	return buf.Bytes(), nil
}

// AssembleServedAppJS concatenates AppJSFiles from fsys inside AppJSHeader/AppJSFooter
// while safely stripping comments, blank lines, leading/trailing indentation,
// unambiguous separator whitespace outside strings, regex literals, and template
// bodies, and redundant tx("key", "exact_zh") fallback literals already present
// in the synchronously preloaded i18n.js dictionary to cut HTTP transfer and JS
// parse cost.
func AssembleServedAppJS(fsys fs.FS) ([]byte, error) {
	var zhMap map[string]string
	if i18nRaw, err := fs.ReadFile(fsys, "i18n.js"); err == nil {
		zhMap = parseI18nDuplicateZhMap(i18nRaw)
	}
	var buf bytes.Buffer
	buf.Write(stripJSCommentLines([]byte(AppJSHeader)))
	for _, name := range AppJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		stripped := stripJSCommentLines(part)
		if len(zhMap) > 0 {
			stripped = stripServedI18nFallbacks(stripped, zhMap)
		}
		buf.Write(stripped)
	}
	buf.WriteString(AppJSFooter)
	return buf.Bytes(), nil
}

// AssembleAppPanelsJS concatenates AppPanelsJSFiles from fsys verbatim inside
// AppPanelsJSHeader/AppPanelsJSFooter for source checks, tests, and demo builds.
func AssembleAppPanelsJS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(AppPanelsJSHeader)
	for _, name := range AppPanelsJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(part)
	}
	buf.WriteString(AppPanelsJSFooter)
	return buf.Bytes(), nil
}

// AssembleServedAppPanelsJS concatenates AppPanelsJSFiles while stripping
// comments and redundant whitespace for HTTP serving at /app-panels.js.
func AssembleServedAppPanelsJS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write(stripJSCommentLines([]byte(AppPanelsJSHeader)))
	for _, name := range AppPanelsJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(stripJSCommentLines(part))
	}
	buf.WriteString(AppPanelsJSFooter)
	return buf.Bytes(), nil
}

// AssembleAppWorkerJS concatenates AppWorkerJSFiles from fsys verbatim inside
// AppWorkerJSHeader/AppWorkerJSFooter for source checks, tests, and demo builds.
func AssembleAppWorkerJS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(AppWorkerJSHeader)
	for _, name := range AppWorkerJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(part)
	}
	buf.WriteString(AppWorkerJSFooter)
	return buf.Bytes(), nil
}

// AssembleServedAppWorkerJS concatenates AppWorkerJSFiles while stripping
// comments and redundant whitespace for HTTP serving at /app-worker.js.
func AssembleServedAppWorkerJS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write(stripJSCommentLines([]byte(AppWorkerJSHeader)))
	for _, name := range AppWorkerJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(stripJSCommentLines(part))
	}
	buf.WriteString(AppWorkerJSFooter)
	return buf.Bytes(), nil
}

// AssembleAppViewerJS concatenates AppViewerJSFiles from fsys verbatim inside
// AppViewerJSHeader/AppViewerJSFooter for source checks, tests, and demo builds.
func AssembleAppViewerJS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(AppViewerJSHeader)
	for _, name := range AppViewerJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(part)
	}
	buf.WriteString(AppViewerJSFooter)
	return buf.Bytes(), nil
}

// AssembleServedAppViewerJS concatenates AppViewerJSFiles while stripping
// comments and redundant whitespace for HTTP serving at /app-viewer.js.
func AssembleServedAppViewerJS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write(stripJSCommentLines([]byte(AppViewerJSHeader)))
	for _, name := range AppViewerJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(stripJSCommentLines(part))
	}
	buf.WriteString(AppViewerJSFooter)
	return buf.Bytes(), nil
}

// ShareCardJSHeader and ShareCardJSFooter wrap the modular web/share-card/*.js
// files inside the standalone share-card studio IIFE closure.
const (
	ShareCardJSHeader = "/* Collie — Chat Message Share Card Studio (Standalone zero-dependency module)\n" +
		"   Pure frontend Canvas 2D v3 Thick-Bezel Liquid Glass HD renderer with true pixel redaction,\n" +
		"   harmonious 6-coat × light/dark optical palettes (13px dark / 9px melted-seam light bezel),\n" +
		"   760px/920px dual width, syntax highlighting, per-export light/dark toggle, de-shelled footer\n" +
		"   with 40px notched Collie emblem + glass-bezel ISO 18004 QR, and Safari-safe ClipboardItem.\n" +
		"   Bridged with app.js via window.__collieShareCard. */\n" +
		"(() => {\n" +
		"  \"use strict\";\n"
	ShareCardJSFooter = "})();\n"
)

// ShareCardJSFiles is the deterministic load order for the modular share-card
// studio assembled into /share-card.js. Every file passes `node --check`.
var ShareCardJSFiles = []string{
	"share-card/00-i18n-qr.js",
	"share-card/01-palettes-glass-theme.js",
	"share-card/02-inline-syntax-hl.js",
	"share-card/03-svg-sanitizer.js",
	"share-card/04-blocks-selection.js",
	"share-card/05-context-dom-preview.js",
	"share-card/06-canvas-primitives-glass.js",
	"share-card/07-canvas-text-metrics.js",
	"share-card/08-canvas-inline-layout.js",
	"share-card/09-canvas-render.js",
	"share-card/10-modal-export-api.js",
}

// AssembleShareCardJS concatenates ShareCardJSFiles from fsys verbatim inside
// ShareCardJSHeader/ShareCardJSFooter for source checks, tests, and demo builds.
func AssembleShareCardJS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(ShareCardJSHeader)
	for _, name := range ShareCardJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(part)
	}
	buf.WriteString(ShareCardJSFooter)
	return buf.Bytes(), nil
}

// AssembleServedShareCardJS concatenates ShareCardJSFiles while stripping
// comments and redundant whitespace for HTTP serving at /share-card.js.
func AssembleServedShareCardJS(fsys fs.FS) ([]byte, error) {
	raw, err := AssembleShareCardJS(fsys)
	if err != nil {
		return nil, err
	}
	return stripJSCommentLines(raw), nil
}

// AssembleAppCSS concatenates AppCSSFiles from fsys in cascade order verbatim,
// preserving comments and formatting for source-level checks and demo builds.
func AssembleAppCSS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	for _, name := range AppCSSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(part)
	}
	return buf.Bytes(), nil
}

// AssembleServedAppCSS concatenates AppCSSFiles from fsys in cascade order
// while safely stripping CSS block comments and redundant whitespace for HTTP
// serving without altering strings, unquoted url(...) values, descendant
// combinators, media query operators, or calc(...) operator spacing.
func AssembleServedAppCSS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	for _, name := range AppCSSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		stripped := stripServedCSS(part)
		if len(stripped) == 0 {
			continue
		}
		if buf.Len() > 0 && isCSSWordByte(buf.Bytes()[buf.Len()-1]) && isCSSWordByte(stripped[0]) {
			buf.WriteByte(' ')
		}
		buf.Write(stripped)
	}
	return buf.Bytes(), nil
}

// AppJS returns the assembled embedded /app.js bytes.
func AppJS() []byte {
	b, err := AssembleAppJS(rawFS)
	if err != nil {
		panic("web: assemble embedded app.js: " + err.Error())
	}
	return b
}

// AppPanelsJS returns the assembled embedded /app-panels.js bytes.
func AppPanelsJS() []byte {
	b, err := AssembleAppPanelsJS(rawFS)
	if err != nil {
		panic("web: assemble embedded app-panels.js: " + err.Error())
	}
	return b
}

// AppWorkerJS returns the assembled embedded /app-worker.js bytes.
func AppWorkerJS() []byte {
	b, err := AssembleAppWorkerJS(rawFS)
	if err != nil {
		panic("web: assemble embedded app-worker.js: " + err.Error())
	}
	return b
}

// AppViewerJS returns the assembled embedded /app-viewer.js bytes.
func AppViewerJS() []byte {
	b, err := AssembleAppViewerJS(rawFS)
	if err != nil {
		panic("web: assemble embedded app-viewer.js: " + err.Error())
	}
	return b
}

// ShareCardJS returns the assembled embedded /share-card.js bytes.
func ShareCardJS() []byte {
	b, err := AssembleShareCardJS(rawFS)
	if err != nil {
		panic("web: assemble embedded share-card.js: " + err.Error())
	}
	return b
}

// AppCSS returns the assembled embedded /app.css bytes.
func AppCSS() []byte {
	b, err := AssembleAppCSS(rawFS)
	if err != nil {
		panic("web: assemble embedded app.css: " + err.Error())
	}
	return b
}

// versionedIndexAssets lists root-relative static assets referenced from
// index.html that receive content-hash ?v=<hash> query tags in the embedded
// BundleFS so browsers can cache them with Cache-Control: immutable across
// revisits while picking up upgrades instantaneously via index.html.
var versionedIndexAssets = []string{
	"icon.svg",
	"manifest.webmanifest",
	"app.css",
	"quota.css",
	"share-card.css",
	"i18n.js",
	"cache.js",
	"quota.js",
	"share-card.js",
	"app-panels.js",
	"app-worker.js",
	"app-viewer.js",
	"app.js",
}

// AssetContentHash returns the deterministic 16-hex SHA-256 prefix matching
// Server.static()'s ETag token.
func AssetContentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// AssetBuildHash returns a compact 8-hex build fingerprint derived from the
// versioned first-screen assets in fsys so index.html can append one shared
// ?v=<hash> token across static assets with minimal gzip overhead.
func AssetBuildHash(fsys fs.FS) string {
	h := sha256.New()
	anyAsset := false
	for _, asset := range versionedIndexAssets {
		data, err := fs.ReadFile(fsys, asset)
		if err != nil {
			continue
		}
		anyAsset = true
		h.Write([]byte(asset))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	if !anyAsset {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil)[:4])
}

// BundleFS wraps an embedded web filesystem and exposes virtual app.js,
// app.css, stripped static assets (i18n.js, quota.js, cache.js, quota.css),
// and content-hashed index.html files assembled lazily in memory.
type strippedAsset struct {
	once  sync.Once
	bytes []byte
	err   error
}

type BundleFS struct {
	raw embed.FS

	jsOnce  sync.Once
	jsBytes []byte
	jsErr   error

	panelsOnce  sync.Once
	panelsBytes []byte
	panelsErr   error

	workerOnce  sync.Once
	workerBytes []byte
	workerErr   error

	viewerOnce  sync.Once
	viewerBytes []byte
	viewerErr   error

	cssOnce  sync.Once
	cssBytes []byte
	cssErr   error

	htmlOnce  sync.Once
	htmlBytes []byte
	htmlErr   error

	i18nJS       strippedAsset
	quotaJS      strippedAsset
	cacheJS      strippedAsset
	quotaCSS     strippedAsset
	shareCardJS  strippedAsset
	shareCardCSS strippedAsset
}

var (
	_ fs.FS         = (*BundleFS)(nil)
	_ fs.ReadFileFS = (*BundleFS)(nil)
	_ fs.StatFS     = (*BundleFS)(nil)
	_ fs.ReadDirFS  = (*BundleFS)(nil)
)

func newBundleFS(raw embed.FS) *BundleFS {
	return &BundleFS{raw: raw}
}

func (b *BundleFS) buildVersionedIndexHTML() ([]byte, error) {
	raw, err := b.raw.ReadFile("index.html")
	if err != nil {
		return nil, err
	}
	out := stripServedHTML(raw)
	if i18nRaw, err := b.raw.ReadFile("i18n.js"); err == nil {
		if zhMap := parseI18nDuplicateZhMap(i18nRaw); len(zhMap) > 0 {
			out = stripServedHTMLI18nAttrs(out, zhMap)
		}
	}
	h := AssetBuildHash(b)
	if h == "" {
		return out, nil
	}
	for _, asset := range versionedIndexAssets {
		for _, attr := range []string{`href="/`, `src="/`} {
			oldTok := []byte(attr + asset + `"`)
			newTok := []byte(attr + asset + "?v=" + h + `"`)
			out = bytes.ReplaceAll(out, oldTok, newTok)
		}
	}
	return out, nil
}

func (b *BundleFS) loadStrippedAsset(slot *strippedAsset, name string, strip func([]byte) []byte) ([]byte, bool, error) {
	slot.once.Do(func() {
		raw, err := b.raw.ReadFile(name)
		if err != nil {
			slot.err = err
			return
		}
		slot.bytes = strip(raw)
	})
	return slot.bytes, true, slot.err
}

func (b *BundleFS) loadVirtual(name string) ([]byte, bool, error) {
	switch name {
	case "app.js":
		b.jsOnce.Do(func() {
			b.jsBytes, b.jsErr = AssembleServedAppJS(b.raw)
		})
		return b.jsBytes, true, b.jsErr
	case "app-panels.js":
		b.panelsOnce.Do(func() {
			b.panelsBytes, b.panelsErr = AssembleServedAppPanelsJS(b.raw)
		})
		return b.panelsBytes, true, b.panelsErr
	case "app-worker.js":
		b.workerOnce.Do(func() {
			b.workerBytes, b.workerErr = AssembleServedAppWorkerJS(b.raw)
		})
		return b.workerBytes, true, b.workerErr
	case "app-viewer.js":
		b.viewerOnce.Do(func() {
			b.viewerBytes, b.viewerErr = AssembleServedAppViewerJS(b.raw)
		})
		return b.viewerBytes, true, b.viewerErr
	case "app.css":
		b.cssOnce.Do(func() {
			b.cssBytes, b.cssErr = AssembleServedAppCSS(b.raw)
		})
		return b.cssBytes, true, b.cssErr
	case "index.html":
		b.htmlOnce.Do(func() {
			b.htmlBytes, b.htmlErr = b.buildVersionedIndexHTML()
		})
		return b.htmlBytes, true, b.htmlErr
	case "i18n.js":
		return b.loadStrippedAsset(&b.i18nJS, name, stripJSCommentLines)
	case "quota.js":
		return b.loadStrippedAsset(&b.quotaJS, name, stripJSCommentLines)
	case "cache.js":
		return b.loadStrippedAsset(&b.cacheJS, name, stripJSCommentLines)
	case "quota.css":
		return b.loadStrippedAsset(&b.quotaCSS, name, stripServedCSS)
	case "share-card.js":
		b.shareCardJS.once.Do(func() {
			b.shareCardJS.bytes, b.shareCardJS.err = AssembleServedShareCardJS(b.raw)
		})
		return b.shareCardJS.bytes, true, b.shareCardJS.err
	case "share-card.css":
		return b.loadStrippedAsset(&b.shareCardCSS, name, stripServedCSS)
	default:
		return nil, false, nil
	}
}

func (b *BundleFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if name == "." {
		entries, err := b.ReadDir(".")
		if err != nil {
			return nil, err
		}
		info, err := fs.Stat(b.raw, ".")
		if err != nil {
			return nil, err
		}
		return &bundleRootDir{info: info, entries: entries}, nil
	}
	if data, ok, err := b.loadVirtual(name); ok {
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return &bundleFile{
			Reader: bytes.NewReader(data),
			info:   bundleFileInfo{name: name, size: int64(len(data))},
		}, nil
	}
	return b.raw.Open(name)
}

func (b *BundleFS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok, err := b.loadVirtual(name); ok {
		if err != nil {
			return nil, &fs.PathError{Op: "read", Path: name, Err: err}
		}
		// Return a copy so callers cannot mutate the cached bundle slice.
		out := make([]byte, len(data))
		copy(out, data)
		return out, nil
	}
	return b.raw.ReadFile(name)
}

func (b *BundleFS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok, err := b.loadVirtual(name); ok {
		if err != nil {
			return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
		}
		return bundleFileInfo{name: name, size: int64(len(data))}, nil
	}
	return fs.Stat(b.raw, name)
}

func (b *BundleFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	entries, err := b.raw.ReadDir(name)
	if err != nil {
		return nil, err
	}
	if name != "." {
		return entries, nil
	}
	merged := make([]fs.DirEntry, 0, len(entries)+2)
	has := map[string]bool{}
	for _, e := range entries {
		if data, ok, err := b.loadVirtual(e.Name()); ok {
			if err != nil {
				return nil, err
			}
			merged = append(merged, bundleFileInfo{name: e.Name(), size: int64(len(data))})
			has[e.Name()] = true
			continue
		}
		merged = append(merged, e)
		has[e.Name()] = true
	}
	for _, virt := range []string{"app.css", "app.js", "app-panels.js", "app-worker.js", "app-viewer.js", "share-card.js"} {
		if has[virt] {
			continue
		}
		data, _, err := b.loadVirtual(virt)
		if err != nil {
			return nil, err
		}
		merged = append(merged, bundleFileInfo{name: virt, size: int64(len(data))})
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Name() < merged[j].Name() })
	return merged, nil
}

// bundleFile satisfies fs.File, io.ReadSeeker, and io.ReaderAt so
// http.FileServerFS supports Range requests (206 Partial Content) natively.
type bundleFile struct {
	*bytes.Reader
	info bundleFileInfo
}

var (
	_ fs.File       = (*bundleFile)(nil)
	_ io.ReadSeeker = (*bundleFile)(nil)
	_ io.ReaderAt   = (*bundleFile)(nil)
)

func (f *bundleFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *bundleFile) Close() error               { return nil }

type bundleFileInfo struct {
	name string
	size int64
}

func (fi bundleFileInfo) Name() string               { return fi.name }
func (fi bundleFileInfo) Size() int64                { return fi.size }
func (fi bundleFileInfo) Mode() fs.FileMode          { return 0444 }
func (fi bundleFileInfo) ModTime() time.Time         { return time.Time{} }
func (fi bundleFileInfo) IsDir() bool                { return false }
func (fi bundleFileInfo) Sys() any                   { return nil }
func (fi bundleFileInfo) Type() fs.FileMode          { return 0 }
func (fi bundleFileInfo) Info() (fs.FileInfo, error) { return fi, nil }

type bundleRootDir struct {
	info    fs.FileInfo
	entries []fs.DirEntry
	offset  int
}

var _ fs.ReadDirFile = (*bundleRootDir)(nil)

func (d *bundleRootDir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *bundleRootDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: ".", Err: errors.New("is a directory")}
}
func (d *bundleRootDir) Close() error { return nil }
func (d *bundleRootDir) ReadDir(n int) ([]fs.DirEntry, error) {
	rem := len(d.entries) - d.offset
	if n <= 0 {
		out := make([]fs.DirEntry, rem)
		copy(out, d.entries[d.offset:])
		d.offset = len(d.entries)
		return out, nil
	}
	if rem == 0 {
		return nil, io.EOF
	}
	if n > rem {
		n = rem
	}
	out := make([]fs.DirEntry, n)
	copy(out, d.entries[d.offset:d.offset+n])
	d.offset += n
	return out, nil
}
