package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNotebookTodosSectionContractsAndRuntime verifies the minimalist notebook
// "To do" section (#np-sec-todos) across both web/ and docs/demo/:
//   - Placed inside #np-ref after #np-sec-other-topics and before #np-sec-plans
//   - Starts hidden with 0 items (no title, no empty-state copy, no fold toggle)
//   - 5 items -> renders 3 li.np-todo + "#np-todos-more" showing "+2"; clicking
//     expands to 5 items; global expand shows all 5 and hides pill
//   - Clicking .np-todo-ck calls /api/super/dismiss and optimistically removes row
//   - Clicking .np-plan-row jumps to original entry (and closes mobile sheet)
//   - Topic mode filters strictly to matching topic and keeps #np-ref visible
//   - Monochrome SVG hollow ring (no emoji, no box-shadow, no :has(), token-only colors)
func TestNotebookTodosSectionContractsAndRuntime(t *testing.T) {
	t.Parallel()

	appJS := string(AppJS())
	appCSS := string(AppCSS())
	htmlBytes, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	htmlSrc := string(htmlBytes)

	demoDir := filepath.Join("..", "docs", "demo")
	demoHTMLBytes, err := os.ReadFile(filepath.Join(demoDir, "index.html"))
	if err != nil {
		t.Fatalf("read docs/demo/index.html: %v", err)
	}
	demoCSSBytes, err := os.ReadFile(filepath.Join(demoDir, "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoJSBytes, err := os.ReadFile(filepath.Join(demoDir, "app.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app.js: %v", err)
	}

	// 1. Static HTML contracts across web/index.html and docs/demo/index.html.
	for _, pair := range [][2]string{{"web/index.html", htmlSrc}, {"docs/demo/index.html", string(demoHTMLBytes)}} {
		label, src := pair[0], pair[1]
		refIdx := strings.Index(src, `id="np-ref"`)
		otIdx := strings.Index(src, `id="np-sec-other-topics"`)
		todoIdx := strings.Index(src, `id="np-sec-todos"`)
		planIdx := strings.Index(src, `id="np-sec-plans"`)
		if refIdx < 0 || otIdx <= refIdx || todoIdx <= otIdx || planIdx <= todoIdx {
			t.Fatalf("%s must place #np-sec-todos inside #np-ref after #np-sec-other-topics and before #np-sec-plans", label)
		}
		secSlice := src[todoIdx:planIdx]
		for _, want := range []string{
			`data-np-ref="todos"`,
			`id="np-h-todos"`,
			`data-i18n="collie.todoCue"`,
			`id="np-todos-more"`,
			`data-np-ref-more="todos"`,
			`id="np-todos-list"`,
			`hidden`,
		} {
			if !strings.Contains(secSlice, want) {
				t.Fatalf("%s #np-sec-todos missing %q:\n%s", label, want, secSlice)
			}
		}
		if strings.Contains(secSlice, `data-np-fold="todos"`) {
			t.Fatalf("%s #np-sec-todos must not expose a collapse toggle", label)
		}
	}

	// 2. Static CSS contracts across web/app.css and docs/demo/app.css.
	for _, pair := range [][2]string{{"web/app.css", appCSS}, {"docs/demo/app.css", string(demoCSSBytes)}} {
		label, src := pair[0], pair[1]
		idx := strings.Index(src, ".np-todo {")
		if idx < 0 {
			t.Fatalf("%s missing .np-todo CSS rules", label)
		}
		endIdx := strings.Index(src[idx:], ".np-plan-tree {")
		if endIdx < 0 {
			t.Fatalf("%s missing .np-plan-tree anchor after .np-todo rules", label)
		}
		block := src[idx : idx+endIdx]
		for _, want := range []string{
			".np-todo-ck",
			".np-todo-tick",
			"var(--fg-3)",
			"var(--fg)",
			".np-plan-cue.is-at",
			"var(--fg-2)",
			"@media (hover: none), (pointer: coarse)",
		} {
			if !strings.Contains(block, want) {
				t.Fatalf("%s .np-todo CSS block missing %q:\n%s", label, want, block)
			}
		}
		for _, bad := range []string{"box-shadow", ":has("} {
			if strings.Contains(block, bad) {
				t.Fatalf("%s .np-todo CSS block must not use %q:\n%s", label, bad, block)
			}
		}
	}

	// 3. Runtime JS contracts across BOTH web/app.js and docs/demo/app.js.
	tmpDir := t.TempDir()
	webJSPath := filepath.Join(tmpDir, "web-app.js")
	demoJSPath := filepath.Join(tmpDir, "demo-app.js")
	if err := os.WriteFile(webJSPath, []byte(appJS), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(demoJSPath, demoJSBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

function makeClassList(el) {
  const set = new Set();
  return {
    add(...cs) { cs.forEach((c) => c && set.add(c)); el.className = [...set].join(" "); },
    remove(...cs) { cs.forEach((c) => set.delete(c)); el.className = [...set].join(" "); },
    toggle(c, f) { const on = f === undefined ? !set.has(c) : !!f; on ? set.add(c) : set.delete(c); el.className = [...set].join(" "); return on; },
    contains(c) { return set.has(c); },
  };
}

function makeEl(id, tag = "DIV") {
  const listeners = new Map();
  const attrs = {};
  const el = {
    id, tagName: tag, className: "", hidden: false, disabled: false, tabIndex: 0,
    style: { setProperty() {}, removeProperty() {}, getPropertyValue() { return ""; } },
    dataset: {}, children: [], parentNode: null,
    _html: "", _text: "",
    get innerHTML() { return this._html; },
    set innerHTML(v) { this._html = String(v); },
    get textContent() { return this._text; },
    set textContent(v) { this._text = String(v); },
    setAttribute(k, v) { attrs[k] = String(v); if (k.startsWith("data-")) { const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase()); this.dataset[dk] = String(v); } },
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k) ? attrs[k] : null; },
    removeAttribute(k) { delete attrs[k]; },
    addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener(t, fn) { const l = listeners.get(t); if (l) { const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); } },
    dispatchEvent(ev) {
      const e = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, target: this, currentTarget: this, ...ev };
      for (const fn of [...(listeners.get(e.type) || [])]) fn(e);
      return e;
    },
    _subs: new Map(),
    querySelector(sel) {
      if (!this._subs.has(sel)) this._subs.set(sel, makeEl("", "DIV"));
      return this._subs.get(sel);
    },
    querySelectorAll() { return []; },
    closest(sel) { return sel === "#" + this.id ? this : null; },
    contains(n) { return n === this; },
    append(...cs) { for (const c of cs) this.appendChild(c); },
    appendChild(c) { if (c && typeof c === "object") { c.parentNode = this; this.children.push(c); } return c; },
    removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) this.children.splice(i, 1); return c; },
    insertBefore(c) { return this.appendChild(c); },
    remove() { if (this.parentNode) this.parentNode.removeChild(this); },
    matches() { return false; },
    focus() {}, blur() {},
    getBoundingClientRect() { return { top: 0, left: 0, width: 280, height: 120, bottom: 120, right: 280 }; },
  };
  el.classList = makeClassList(el);
  return el;
}

async function runBundle(label, jsPath) {
  const raw = fs.readFileSync(jsPath, "utf8");
  const marker = "\n})();";
  const cut = raw.lastIndexOf(marker);
  assert.ok(cut > 0, label + ": expected IIFE ending");
  const hook = "\n  globalThis.__todoTest = {\n" +
    "    setSup: (s) => { sup = normSup(s); },\n" +
    "    setView: (v) => { view = v; },\n" +
    "    setTopic: (root, topic) => { activeThreadRoot = root || null; _topicFilterFallbackTopic = topic || ''; },\n" +
    "    setNotesOpen: (v) => { notesOpen = !!v; },\n" +
    "    setExpanded: (v) => { setNotesExpanded(!!v); },\n" +
    "    toggleTodosMore: () => { toggleNotebookRefExpand('todos'); },\n" +
    "    renderPendingBar: () => renderPendingBar({ skipJump: true }),\n" +
    "    renderNbTodos: () => renderNbTodos(),\n" +
    "    getState: () => ({ sup, notesExpanded, activeThreadRoot, dismissedLocal: [...dismissedLocal] }),\n" +
    "    setJumpSpy: (fn) => { jumpToEntry = fn; },\n" +
    "    setRenderSuperSpy: (fn) => { renderSuper = fn; },\n" +
    "    setRenderSideSpy: (fn) => { renderSide = fn; },\n" +
    "    setOverlaySpy: (fn) => { DrawerShell.clearNotesOverlay = fn; },\n" +
    "  };\n";
  const instrumented = raw.slice(0, cut) + hook + raw.slice(cut);

  const byId = new Map();
  const getEl = (id, tag = "DIV") => {
    if (!byId.has(id)) byId.set(id, makeEl(id, tag));
    return byId.get(id);
  };
  const todosSec = getEl("np-sec-todos", "SECTION");
  todosSec.hidden = true;
  const todosList = getEl("np-todos-list", "UL");
  const todosMore = getEl("np-todos-more", "BUTTON");
  todosMore.hidden = true;
  const npRef = getEl("np-ref", "DIV");
  const npPlansSec = getEl("np-sec-plans", "SECTION");
  npPlansSec.hidden = true;
  const notesPane = getEl("notes-pane", "ASIDE");
  const pendWrap = getEl("pending-wrap", "DIV");
  const pendBar = getEl("pending-bar", "DIV");
  const pendList = getEl("pending-list", "DIV");

  const apiCalls = [];
  const jumped = [];
  let overlayCleared = 0;
  let mockWide = true;

  const ls = new Map();
  const ctx = {
    console, setTimeout, clearTimeout, setInterval: () => 0, clearInterval() {},
    Promise, Map, Set, URL, URLSearchParams, Date, Math, JSON, RegExp, Object, Array, Number, String, Boolean, Error,
    performance: { now: () => 1000 },
    innerWidth: 1440, innerHeight: 900,
    get devicePixelRatio() { return 1; },
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
    history: { replaceState() {}, pushState() {} },
    navigator: { userAgent: "Mozilla/5.0", clipboard: { writeText: async () => {} } },
    localStorage: {
      getItem: (k) => (ls.has(k) ? ls.get(k) : null),
      setItem: (k, v) => ls.set(k, String(v)),
      removeItem: (k) => ls.delete(k),
    },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: (q) => ({
      matches: q.includes("min-width: 1180") ? mockWide : false,
      addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } }, addListener() {}, removeListener() {},
    }),
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    requestAnimationFrame: (fn) => { fn(16); return 1; },
    cancelAnimationFrame() {},
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
    HTMLElement: function HTMLElement() {},
    Document: function Document() {},
    fetch: async (url, init = {}) => {
      const u = String(url);
      const body = init.body ? JSON.parse(init.body) : null;
      apiCalls.push({ url: u, method: init.method || "GET", body });
      if (u !== "/api/super/dismiss") return new Promise(() => {});
      return { ok: true, status: 200, headers: { get: () => "" }, json: async () => ({ ok: true }), text: async () => "{\"ok\":true}" };
    },
    document: {
      hidden: false,
      visibilityState: "visible",
      documentElement: makeEl("html", "HTML"),
      body: makeEl("body", "BODY"),
      querySelector(sel) {
        if (sel.startsWith("#")) return getEl(sel.slice(1));
        return null;
      },
      querySelectorAll() { return []; },
      getElementById(id) { return getEl(id); },
      createElement: (tag) => makeEl("", tag.toUpperCase()),
      createTextNode: (t) => ({ nodeType: 3, textContent: String(t) }),
      createDocumentFragment: () => makeEl("", "FRAGMENT"),
      addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
      head: makeEl("head", "HEAD"),
    },
    CollieI18n: {
      getLang: () => "zh",
      locale: () => "zh-CN",
      t: (k, fb, vars) => {
        let s = { "collie.todoCue": "待处理", "collie.markHandled": "标为已处理", "notes.shrink": "收起", "common.tomorrowShort": "明天 {hm}", "collie.needsDecision": "待拍板" }[k] || fb || k;
        if (vars && typeof vars === "object") {
          for (const [vk, vv] of Object.entries(vars)) s = s.replaceAll("{" + vk + "}", String(vv));
        }
        return s;
      },
      apply() {},
      onChange() {},
    },
    Intl,
  };
  ctx.window = ctx;
  ctx.self = ctx;
  ctx.globalThis = ctx;

  vm.runInNewContext(instrumented, ctx, { filename: label });
  const T = ctx.__todoTest;
  assert.ok(T, label + ": __todoTest hook missing");
  T.setView("collie");
  T.setNotesOpen(true);
  T.setJumpSpy((id) => jumped.push(id));
  T.setRenderSideSpy(() => {});
  T.setRenderSuperSpy(() => T.renderPendingBar());
  T.setOverlaySpy(() => { overlayCleared++; });

  // A) 0 todos -> section stays hidden, list empty, pill hidden.
  T.setSup({ router: { status: "idle" }, entries: [], workers: [], pending: [], todos: [], pinned: [] });
  T.renderPendingBar();
  assert.equal(todosSec.hidden, true, label + ": 0 todos must keep #np-sec-todos hidden");
  assert.equal(todosList.innerHTML, "", label + ": 0 todos must render empty list");
  assert.equal(todosMore.hidden, true, label + ": 0 todos must hide +N pill");

  // B) 5 todos + 1 --opt in pending -> mutual exclusion; compact renders 3 li.np-todo & "+2" pill.
  const futureIso = new Date(Date.now() + 3 * 86400e3).toISOString();
  const pastIso = new Date(Date.now() - 3 * 86400e3).toISOString();
  const fiveTodos = [
    { id: "e101", at: pastIso, summary: "Wire rent to landlord", kind: "check", check: true, topic: "Home" },
    { id: "e102", at: pastIso, summary: "Renew passport", kind: "check", check: true, topic: "Travel" },
    { id: "e103", at: pastIso, summary: "Submit expense report", kind: "check", check: true, topic: "Finance", remind_at: futureIso },
    { id: "e104", at: pastIso, summary: "Wait on Alice contract", kind: "check", check: true, topic: "Vendor", remind_at: futureIso },
    { id: "e105", at: pastIso, summary: "Check backup status", kind: "check", check: true, topic: "Ops" },
  ];
  T.setSup({
    router: { status: "idle" },
    entries: [],
    workers: [],
    pending: [{ id: "e200", at: new Date().toISOString(), summary: "Ship release now?", kind: "opt", options: ["Ship", "Hold"] }],
    todos: fiveTodos,
    pinned: [],
  });
  T.renderPendingBar();

  assert.equal(todosSec.hidden, false, label + ": 5 todos must unhide #np-sec-todos");
  const countRows = (html) => (html.match(/<li class="np-todo">/g) || []).length;
  assert.equal(countRows(todosList.innerHTML), 3, label + ": compact mode must render exactly 3 li.np-todo");
  assert.equal(todosMore.hidden, false, label + ": 5 todos must show +2 pill");
  assert.equal(todosMore.textContent, "+2", label + ": pill text must be +2");
  assert.ok(todosList.innerHTML.includes('class="np-ring"') && todosList.innerHTML.includes('class="np-todo-tick"'), label + ": must use monochrome SVG hollow ring");
  assert.ok(todosList.innerHTML.includes('np-plan-cue is-at'), label + ": scheduled todo must style remind time with is-at");
  assert.ok(!todosList.innerHTML.includes("e200"), label + ": --opt card must never appear in #np-todos-list");
  assert.ok(!pendBar.innerHTML.includes("e101") && !pendBar.innerHTML.includes("e103"), label + ": todos must never leak into #pending-bar");

  // C) Click +2 pill -> expands in-place to all 5 items.
  T.toggleTodosMore();
  assert.equal(countRows(todosList.innerHTML), 5, label + ": clicking +2 must render all 5 li.np-todo");
  assert.equal(todosMore.textContent, "收起", label + ": expanded pill must switch to shrink label");

  // Collapse back, then global expand -> renders all 5 and hides pill.
  T.toggleTodosMore();
  assert.equal(countRows(todosList.innerHTML), 3, label + ": collapsing pill returns to 3 rows");
  T.setExpanded(true);
  assert.equal(countRows(todosList.innerHTML), 5, label + ": global expand must show all 5 li.np-todo");
  assert.equal(todosMore.hidden, true, label + ": global expand must hide +N pill");
  T.setExpanded(false);

  // D) Clicking .np-plan-row jumps to original message.
  const fakeRowBtn = { dataset: { gotoPending: "e103" }, closest(sel) { return sel === "[data-goto-pending]" ? this : null; } };
  todosList.dispatchEvent({ type: "click", target: fakeRowBtn });
  assert.deepEqual(jumped, ["e103"], label + ": clicking todo row must call jumpToEntry(e103)");

  // E) Mobile drawer tap on row closes overlay before jumping.
  mockWide = false;
  ctx.innerWidth = 390;
  ctx.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} });
  todosList.dispatchEvent({ type: "click", target: fakeRowBtn });
  assert.equal(overlayCleared, 1, label + ": mobile tap on todo row must close notes drawer overlay");
  mockWide = true;
  ctx.innerWidth = 1440;

  // F) Clicking .np-todo-ck calls /api/super/dismiss and optimistically removes row.
  const fakeCkBtn = { dataset: { dismiss: "e101" }, closest(sel) { return sel === "[data-dismiss]" ? this : null; } };
  todosList.dispatchEvent({ type: "click", target: fakeCkBtn });
  await new Promise((r) => setImmediate(r));
  assert.ok(apiCalls.some((c) => c.url === "/api/super/dismiss" && c.body?.id === "e101"), label + ": clicking ring must POST /api/super/dismiss");
  assert.ok(!todosList.innerHTML.includes("e101"), label + ": dismissed todo must vanish optimistically");
  assert.equal(todosMore.textContent, "+1", label + ": 4 remaining todos must update pill to +1");

  // G) Topic mode filters strictly to current topic and keeps #np-ref visible.
  T.setTopic("e103", "Finance");
  T.renderPendingBar();
  assert.equal(todosSec.hidden, false, label + ": matching topic must keep #np-sec-todos visible");
  assert.equal(npRef.hidden, false, label + ": matching todo in topic mode must keep #np-ref visible");
  assert.equal(countRows(todosList.innerHTML), 1, label + ": topic mode must show only Finance todo");
  assert.ok(todosList.innerHTML.includes("e103"), label + ": Finance todo e103 must be shown");

  // Topic with 0 matching todos hides #np-sec-todos.
  T.setTopic("e999", "Unrelated Topic");
  T.renderPendingBar();
  assert.equal(todosSec.hidden, true, label + ": non-matching topic must hide #np-sec-todos");

  // Dismissing remaining item hides section when back in main view.
  T.setTopic("", "");
  T.setSup({ router: { status: "idle" }, entries: [], workers: [], pending: [], todos: [fiveTodos[1]], pinned: [] });
  T.renderPendingBar();
  assert.equal(todosSec.hidden, false);
  const ckLast = { dataset: { dismiss: "e102" }, closest(sel) { return sel === "[data-dismiss]" ? this : null; } };
  todosList.dispatchEvent({ type: "click", target: ckLast });
  await new Promise((r) => setImmediate(r));
  assert.equal(todosSec.hidden, true, label + ": dismissing last todo must hide #np-sec-todos");
}

(async () => {
  await runBundle("web/app.js", process.argv[1]);
  await runBundle("docs/demo/app.js", process.argv[2]);
  console.log("OK: web + docs/demo notebook todos tests passed");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, ".", script, webJSPath, demoJSPath)
	if err != nil {
		t.Fatalf("notebook todos runtime test failed: %v\n%s", err, string(out))
	}
}
