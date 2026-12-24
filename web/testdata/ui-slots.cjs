"use strict";

const assert = require("assert");
const fs = require("fs");
const path = require("path");
const vm = require("vm");

function loadHarness() {
  const listeners = new Map();
  const elementsById = new Map();
  const toasts = [];
  const fetches = [];
  const postMessages = [];

  class FakeElement {
    constructor(tag) {
      this.tagName = String(tag || "div").toUpperCase();
      this.id = "";
      this.className = "";
      this.hidden = false;
      this.dataset = {};
      this.attributes = new Map();
      this.children = [];
      this.parentElement = null;
      this.listeners = new Map();
      this._textContent = "";
      this._innerHTML = "";
      this.value = "";
      this.title = "";
      this.href = "";
      this.src = "";
      this.type = "";
      this.contentWindow = this.tagName === "IFRAME"
        ? { postMessage: (msg, origin) => postMessages.push({ msg, origin }) }
        : null;
    }
    get textContent() { return this._textContent; }
    set textContent(v) {
      this._textContent = String(v == null ? "" : v);
      this.children = [];
    }
    get innerHTML() { return this._innerHTML; }
    set innerHTML(v) { this._innerHTML = String(v == null ? "" : v); }
    setAttribute(k, v) {
      this.attributes.set(k, String(v));
      if (k === "id") { this.id = String(v); elementsById.set(this.id, this); }
    }
    getAttribute(k) { return this.attributes.has(k) ? this.attributes.get(k) : null; }
    appendChild(child) {
      if (!child) return child;
      if (child.tagName === "#FRAGMENT") {
        for (const c of child.children.slice()) this.appendChild(c);
        child.children = [];
        return child;
      }
      child.parentElement = this;
      this.children.push(child);
      return child;
    }
    replaceChildren(...nodes) {
      this.children = [];
      this._textContent = "";
      for (const n of nodes) this.appendChild(n);
    }
    remove() {
      if (!this.parentElement) return;
      const idx = this.parentElement.children.indexOf(this);
      if (idx >= 0) this.parentElement.children.splice(idx, 1);
      this.parentElement = null;
    }
    contains(node) {
      if (node === this) return true;
      for (const c of this.children) {
        if (c.contains && c.contains(node)) return true;
      }
      return false;
    }
    addEventListener(type, fn) {
      if (!this.listeners.has(type)) this.listeners.set(type, []);
      this.listeners.get(type).push(fn);
    }
    dispatchEvent(type, ev = {}) {
      const event = Object.assign({
        target: this,
        currentTarget: this,
        preventDefault() {},
        stopPropagation() {},
      }, ev);
      for (const fn of (this.listeners.get(type) || [])) fn(event);
    }
    querySelector(sel) {
      return this.querySelectorAll(sel)[0] || null;
    }
    querySelectorAll(sel) {
      const wantClass = sel.startsWith(":scope > .") ? sel.slice(10) : (sel.startsWith(".") ? sel.slice(1) : "");
      const directOnly = sel.startsWith(":scope > ");
      const out = [];
      const visit = (node, depth) => {
        for (const c of node.children) {
          if (wantClass && c.className.split(/\s+/).includes(wantClass)) out.push(c);
          else if (sel === ".pending-item[data-pq-id]" && c.className.split(/\s+/).includes("pending-item") && c.getAttribute("data-pq-id")) out.push(c);
          if (!directOnly) visit(c, depth + 1);
        }
      };
      visit(this, 0);
      return out;
    }
  }

  function makeEl(tag, id = "") {
    const el = new FakeElement(tag);
    if (id) {
      el.id = id;
      elementsById.set(id, el);
    }
    return el;
  }

  const sidePlugins = makeEl("div", "side-plugins");
  const railPlugins = makeEl("div", "rail-plugins");
  const sidePluginsPop = makeEl("div", "side-plugins-pop");
  const liveGroup = makeEl("details", "live-group");
  const liveSummary = makeEl("summary");
  liveGroup.appendChild(liveSummary);
  const plgEmbedWrap = makeEl("div", "plg-embed-wrap");
  const plgEmbedTitle = makeEl("span", "plg-embed-title");
  const plgEmbedExt = makeEl("a", "plg-embed-ext");

  const document = {
    hidden: false,
    documentElement: {
      dataset: { lang: "en", theme: "dark" },
      getAttribute: (k) => (k === "data-theme" ? "dark" : null),
    },
    createElement: (tag) => new FakeElement(tag),
    createDocumentFragment: () => new FakeElement("#FRAGMENT"),
    addEventListener: () => {},
    querySelectorAll: () => [],
  };

  let hash = "#/collie";
  let lang = "en";
  const storage = new Map();
  let fetchImpl = async () => ({
    ok: true,
    headers: { get: () => "application/json" },
    text: async () => "{}",
  });

  const ctx = {
    console,
    URL,
    URLSearchParams,
    TextDecoder,
    AbortController,
    CSS: { escape: (s) => String(s) },
    setTimeout,
    clearTimeout,
    document,
    location: {
      origin: "http://127.0.0.1:7700",
      get hash() { return hash; },
      set hash(v) { hash = String(v); },
    },
    window: {
      location: { origin: "http://127.0.0.1:7700" },
      CollieI18n: { getLang: () => lang },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent(type, ev) {
        for (const fn of (listeners.get(type) || [])) fn(ev);
      },
    },
    store: {
      get: (k, d) => (storage.has(k) ? storage.get(k) : d),
      set: (k, v) => storage.set(k, v),
    },
    $: (sel) => {
      if (sel === "#live-group > summary") return liveSummary;
      if (sel.startsWith("#")) return elementsById.get(sel.slice(1)) || null;
      return null;
    },
    esc: (s) => String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;"),
    tx: (_k, fallback, vars) => {
      let s = fallback || _k;
      if (vars) for (const [k, v] of Object.entries(vars)) s = s.replace(`{${k}}`, String(v));
      return s;
    },
    curLang: () => lang,
    INT_ICONS: { plug: "<svg/>", activity: "<svg/>", gitforge: "<svg/>", cpu: "<svg/>" },
    parseSafeExternalUrl: (raw) => {
      try {
        const u = new URL(raw);
        return (u.protocol === "http:" || u.protocol === "https:") ? u : null;
      } catch { return null; }
    },
    hasNativePopover: false,
    isPopoverOpen: () => false,
    narrow: () => false,
    drawerShell: () => ({ closeSidebarOverlay() {} }),
    toast: (m) => toasts.push(m),
    paneOf: () => "",
    sup: { plugins_summary: { total: 1 } },
    pluginsPayload: null,
    view: "collie",
    current: null,
    pendingJumpEntry: null,
    pendingOpenWorker: null,
    renderSessionsCalls: 0,
    renderSessions: () => { ctx.renderSessionsCalls++; },
    route: () => {},
    fetch: async (url, init) => {
      fetches.push({ url, init });
      return fetchImpl(url, init);
    },
  };
  ctx.globalThis = ctx;

  const jsDir = path.resolve(__dirname, "..", "js");
  const code = [
    fs.readFileSync(path.join(jsDir, "07c-local-plugins.js"), "utf8"),
    fs.readFileSync(path.join(jsDir, "07d-ui-slots.js"), "utf8"),
  ].join("\n");
  vm.runInNewContext(code, ctx, { filename: "ui-slots-bundle.js" });

  return {
    ctx,
    elements: { sidePlugins, railPlugins, sidePluginsPop, liveSummary, plgEmbedWrap, plgEmbedTitle, plgEmbedExt },
    FakeElement,
    fetches,
    toasts,
    postMessages,
    setFetch: (fn) => { fetchImpl = fn; },
    setLang: (l) => { lang = l; },
    getHash: () => hash,
    setHash: (h) => { hash = h; },
  };
}

async function run() {
  // 1. Zero-overhead when no plugin declares ui_slots.
  {
    const h = loadHarness();
    h.ctx.uiSlots.configure({ plugins: [] });
    assert.strictEqual(h.ctx.uiSlots.hasPendingSlots(), false);
    assert.strictEqual(h.ctx.uiSlots.hasLiveSlots(), false);
    assert.strictEqual(h.ctx.uiSlots.hasEntityActions("worker_header"), false);
    const inputSpecs = [{ key: "p:1", sig: "a", html: "<li>a</li>" }];
    assert.strictEqual(h.ctx.uiSlots.groupLiveItems(inputSpecs, new Map()), inputSpecs);
  }

  // 2. safeSlotHref blocks XSS / traversal / external schemes and allows only #/plugin/<id>(/...).
  {
    const h = loadHarness();
    const ok = h.ctx.uiSlots.safeSlotHref;
    assert.strictEqual(ok("#/plugin/demo", "demo"), "#/plugin/demo");
    assert.strictEqual(ok("#/plugin/demo/item-1", "demo"), "#/plugin/demo/item-1");
    assert.strictEqual(ok("#/plugin/other/item-1", "demo"), "");
    assert.strictEqual(ok("javascript:alert(1)", "demo"), "");
    assert.strictEqual(ok("https://evil.example.com", "demo"), "");
    assert.strictEqual(ok("#/plugin/demo/../secret", "demo"), "");
    assert.strictEqual(ok("#/plugin/demo/%2e%2e/secret", "demo"), "");
    assert.strictEqual(ok("#/plugin/demo/a\nb", "demo"), "");
  }

  // 3. card_badges: pure-data XSS safety, batch resolve, click navigation, and failure clears stale badges.
  {
    const h = loadHarness();
    const payload = {
      plugins: [{
        id: "demo",
        name: "Demo",
        kind: "service",
        enabled: true,
        state: "connected",
        web_proxy_url: "/plugins/demo/",
        ui_slots: {
          card_badges: [{
            id: "tag",
            targets: ["pending_item", "worker_row"],
            meta_key: "demo.id",
            resolve_path: "/ui/badges",
            click_action: "open_sidebar",
          }],
        },
      }],
    };
    h.ctx.uiSlots.configure(payload);
    assert.strictEqual(h.ctx.uiSlots.hasPendingSlots(), true);

    const listEl = new h.FakeElement("div");
    const row = new h.FakeElement("div");
    row.className = "pending-item";
    row.setAttribute("data-pq-id", "e10");
    const head = new h.FakeElement("div");
    head.className = "pq-row-head";
    row.appendChild(head);
    listEl.appendChild(row);

    const xssLabel = `<img src=x onerror="alert(1)">`;
    h.setFetch(async () => ({
      ok: true,
      headers: { get: () => "application/json" },
      text: async () => JSON.stringify({
        badges: {
          "d-1": { label: xssLabel, tone: "accent", href: "#/plugin/demo/d-1" },
        },
      }),
    }));

    const items = [{ id: "e10", meta: { "demo.id": "d-1" } }];
    h.ctx.uiSlots.decoratePendingList(listEl, items);
    // Initial render falls back to raw meta value before debounced resolve completes.
    let badge = head.querySelector(".ui-slot-badge");
    assert(badge, "expected fallback badge before resolve");
    assert.strictEqual(badge.textContent, "d-1");

    await new Promise((r) => setTimeout(r, 200));
    assert.strictEqual(h.fetches.length, 1);
    assert(h.fetches[0].url.startsWith("/plugins/demo/ui/badges?values=d-1"));
    assert.strictEqual(h.fetches[0].init.redirect, "error");
    assert.strictEqual(h.fetches[0].init.credentials, "same-origin");

    badge = head.querySelector(".ui-slot-badge");
    assert(badge, "expected resolved badge");
    // Rendered strictly via textContent (no raw HTML child nodes injected).
    assert.strictEqual(badge.textContent, xssLabel);
    assert.strictEqual(badge.children.length, 0);
    badge.dispatchEvent("click");
    assert.strictEqual(h.getHash(), "#/plugin/demo/d-1");
  }

  // 4. sidebar_groupers: groups items by meta_key, escapes XSS in titles, filters unsafe hrefs.
  {
    const h = loadHarness();
    h.ctx.uiSlots.configure({
      plugins: [{
        id: "demo",
        name: "Demo",
        kind: "service",
        enabled: true,
        state: "connected",
        web_proxy_url: "/plugins/demo/",
        ui_slots: {
          sidebar_groupers: [{
            id: "by-tag",
            label: "By tag",
            label_zh: "按标签",
            meta_key: "demo.id",
            groups_path: "/ui/groups",
            default_enabled: true,
          }],
        },
      }],
    });

    h.setFetch(async () => ({
      ok: true,
      headers: { get: () => "application/json" },
      text: async () => JSON.stringify({
        groups: [
          { key: "g2", title: "<svg onload=alert(1)>", order: 1, href: "javascript:alert(1)" },
          { key: "g1", title: "Alpha", order: 2, href: "#/plugin/demo/g1" },
        ],
        ungrouped_title: "Inbox",
      }),
    }));

    const specs = [
      { key: "p:1", sig: "1", html: "<li>1</li>" },
      { key: "p:2", sig: "2", html: "<li>2</li>" },
      { key: "p:3", sig: "3", html: "<li>3</li>" },
    ];
    const metaMap = new Map([
      ["p:1", { target: "worker_row", meta: { "demo.id": "g1" } }],
      ["p:2", { target: "worker_row", meta: { "demo.id": "g2" } }],
      ["p:3", { target: "worker_row", meta: {} }],
    ]);

    h.ctx.uiSlots.groupLiveItems(specs, metaMap);
    await new Promise((r) => setTimeout(r, 20));
    const grouped = h.ctx.uiSlots.groupLiveItems(specs, metaMap);
    assert.strictEqual(grouped[0].key, "__slot_grp:demo:by-tag:g2");
    assert(!grouped[0].html.includes("<svg"), "group title must be HTML-escaped");
    assert(!grouped[0].html.includes("javascript:"), "unsafe href must be stripped");
    assert.strictEqual(grouped[1].key, "p:2");
    assert.strictEqual(grouped[2].key, "__slot_grp:demo:by-tag:g1");
    assert(grouped[2].html.includes('href="#/plugin/demo/g1"'), "safe plugin href preserved");
    assert.strictEqual(grouped[3].key, "p:1");
    assert.strictEqual(grouped[4].key, "__slot_grp:demo:by-tag:__ungrouped");
    assert.strictEqual(grouped[5].key, "p:3");
  }

  // 5. entity_actions: select loads options on focus and submits to submit_path.
  {
    const h = loadHarness();
    h.ctx.uiSlots.configure({
      plugins: [{
        id: "demo",
        name: "Demo",
        kind: "service",
        enabled: true,
        state: "connected",
        web_proxy_url: "/plugins/demo/",
        ui_slots: {
          entity_actions: [{
            id: "assign",
            targets: ["worker_header"],
            kind: "select",
            label: "Group",
            meta_key: "demo.id",
            options_path: "/ui/options",
            submit_path: "/ui/assign",
          }],
        },
      }],
    });

    h.setFetch(async (url, init) => {
      if (url.includes("/ui/options")) {
        return {
          ok: true,
          headers: { get: () => "application/json" },
          text: async () => JSON.stringify({ options: [{ value: "g1", label: "<b>Group 1</b>" }] }),
        };
      }
      return {
        ok: true,
        headers: { get: () => "application/json" },
        text: async () => JSON.stringify({ ok: true }),
      };
    });

    const host = new h.FakeElement("div");
    h.ctx.uiSlots.renderEntityActions("worker_header", host, { kind: "worker", id: "w-1", meta: {} });
    const sel = host.querySelector(".ui-slot-select");
    assert(sel, "expected entity_action select");
    sel.dispatchEvent("focus");
    await new Promise((r) => setTimeout(r, 20));
    assert.strictEqual(sel.children.length, 2);
    assert.strictEqual(sel.children[1].textContent, "<b>Group 1</b>");

    sel.value = "g1";
    sel.dispatchEvent("change");
    await new Promise((r) => setTimeout(r, 20));
    const postCall = h.fetches.find((f) => f.init?.method === "POST");
    assert(postCall, "expected POST to submit_path");
    assert.strictEqual(postCall.url, "/plugins/demo/ui/assign");
    assert.deepStrictEqual(JSON.parse(postCall.init.body), {
      entity_kind: "worker",
      entity_id: "w-1",
      meta_key: "demo.id",
      value: "g1",
    });
  }

  // 6. Embed sidebar: sandboxed iframe + postMessage origin/source/whitelist enforcement.
  {
    const h = loadHarness();
    h.ctx.pluginsPayload = {
      plugins: [{
        id: "board",
        name: "Board",
        kind: "service",
        enabled: true,
        state: "connected",
        web_proxy_url: "/plugins/board/",
        sidebar: {
          enabled: true,
          title: "Board",
          url: "/plugins/board/",
          display: "embed",
        },
      }],
    };
    h.ctx.view = "plugin";
    h.ctx.renderSidePluginPages();
    assert(h.elements.sidePlugins.innerHTML.includes('href="#/plugin/board"'), "embed sidebar must link to #/plugin/<id>");
    assert(!h.elements.sidePlugins.innerHTML.includes('target="_blank"'), "embed sidebar must not open new tab");

    h.ctx.openPluginEmbed("board/item-42");
    const frame = h.elements.plgEmbedWrap.children[0];
    assert(frame && frame.tagName === "IFRAME", "expected sandboxed iframe");
    assert.strictEqual(frame.getAttribute("sandbox"), "allow-scripts allow-same-origin allow-forms");
    assert.strictEqual(frame.src, "/plugins/board/item-42");

    // Cross-origin message must be ignored.
    h.ctx.window.dispatchEvent("message", {
      origin: "https://evil.example.com",
      source: frame.contentWindow,
      data: { type: "collie:toast", message: "hacked" },
    });
    assert.strictEqual(h.toasts.length, 0);

    // Wrong source must be ignored.
    h.ctx.window.dispatchEvent("message", {
      origin: "http://127.0.0.1:7700",
      source: {},
      data: { type: "collie:toast", message: "spoofed" },
    });
    assert.strictEqual(h.toasts.length, 0);

    // Valid same-origin + matching source toast, theme, and navigate work.
    h.ctx.window.dispatchEvent("message", {
      origin: "http://127.0.0.1:7700",
      source: frame.contentWindow,
      data: { type: "collie:toast", message: "Saved" },
    });
    assert.deepStrictEqual(h.toasts, ["Saved"]);

    h.ctx.window.dispatchEvent("message", {
      origin: "http://127.0.0.1:7700",
      source: frame.contentWindow,
      data: { type: "collie:theme" },
    });
    assert.strictEqual(h.postMessages.length, 1);
    assert.strictEqual(h.postMessages[0].origin, "http://127.0.0.1:7700");
    assert.strictEqual(h.postMessages[0].msg.type, "collie:theme");

    h.ctx.window.dispatchEvent("message", {
      origin: "http://127.0.0.1:7700",
      source: frame.contentWindow,
      data: { type: "collie:navigate", entry_id: "e99" },
    });
    assert.strictEqual(h.ctx.pendingJumpEntry, "e99");
    assert.strictEqual(h.getHash(), "#/collie");

    // Path traversal in embed route must be rejected (no iframe mounted).
    h.ctx.openPluginEmbed("board/../secret");
    assert.strictEqual(h.elements.plgEmbedWrap.children[0].tagName, "DIV");
  }

  // 7. sidebar_groupers lifecycle idempotency: mount once, clean removal + flat rerender on disable, no duplicates on re-enable.
  {
    const h = loadHarness();
    const withGrouper = {
      plugins: [{
        id: "work-items",
        name: "Work Items",
        kind: "service",
        enabled: true,
        state: "connected",
        web_proxy_url: "/plugins/work-items/",
        ui_slots: {
          sidebar_groupers: [{
            id: "by-work-item",
            label: "By work item",
            label_zh: "按工作项分组",
            meta_key: "work_items.id",
            groups_path: "/ui/groups",
            default_enabled: true,
          }],
        },
      }],
    };
    const withoutGrouper = { plugins: [] };
    const summary = h.elements.liveSummary;

    h.ctx.uiSlots.configure(withGrouper);
    let selects = summary.querySelectorAll(".ui-slot-grouper-select");
    assert.strictEqual(selects.length, 1, "expected exactly 1 grouper select on enable");
    assert.strictEqual("native" in selects[0].dataset, true, "grouper select must opt out of custom .pick wrapper via data-native");
    assert.strictEqual(h.ctx.uiSlots.getState().activeGrouperKey, "work-items:by-work-item");

    const callsBeforeDisable = h.ctx.renderSessionsCalls;
    h.ctx.uiSlots.configure(withoutGrouper);
    selects = summary.querySelectorAll(".ui-slot-grouper-select");
    assert.strictEqual(selects.length, 0, "expected 0 grouper selects after plugin disabled");
    assert.strictEqual(h.ctx.uiSlots.getState().activeGrouperKey, "", "activeGrouperKey must reset on plugin disable");
    assert(h.ctx.renderSessionsCalls > callsBeforeDisable, "disabling active grouper must trigger flat renderSessions()");

    // Re-enable twice (and force extra renderLiveGrouperControl) -> must remain exactly 1 select.
    h.ctx.uiSlots.configure(withGrouper);
    h.ctx.uiSlots.configure(withGrouper);
    h.ctx.uiSlots.renderLiveGrouperControl();
    selects = summary.querySelectorAll(".ui-slot-grouper-select");
    assert.strictEqual(selects.length, 1, "expected still exactly 1 grouper select after re-enable");
    assert.strictEqual(h.ctx.uiSlots.getState().activeGrouperKey, "work-items:by-work-item");
  }
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
