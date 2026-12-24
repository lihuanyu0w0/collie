  // ───────────────────────────── declarative UI slots (zero plugin JS)
  // Plugins supply JSON data over their validated loopback proxy only.
  // Collie owns every DOM node, style, event listener, and security boundary.
  var uiSlots = (() => {
    const MAX_BYTES = 256 * 1024;
    const FETCH_TIMEOUT_MS = 10000;
    const RESOLVE_DEBOUNCE_MS = 150;
    const CACHE_TTL_MS = 10000;
    const MAX_BATCH_VALUES = 64;

    const ID_RE = /^[a-z][a-z0-9_-]{0,31}$/;
    const PATH_RE = /^(\/[A-Za-z0-9_-]+)+$/;
    const META_KEY_RE = /^[a-z0-9][a-z0-9_.-]{0,63}$/;
    const ENTRY_ID_RE = /^e[0-9]{1,20}$/;
    const BADGE_TARGETS = new Set(["pending_item", "worker_row", "session_row"]);
    const BADGE_CLICKS = new Set(["", "none", "open_sidebar", "goto_entry"]);
    const BADGE_TONES = new Set(["accent", "warn", "muted"]);
    const ACTION_TARGETS = new Set(["worker_header", "session_header", "pending_item"]);
    const BUTTON_ACTIONS = new Set(["", "submit", "goto_entry", "open_sidebar"]);

    let cardBadges = [];
    let sidebarGroupers = [];
    let entityActions = [];
    let configSig = "";
    let activeGrouperKey = "";
    let grouperPrefLoaded = false;

    const badgeCache = new Map(); // slotKey -> { at, map: Map<val, badge> }
    const badgePending = new Map(); // slotKey -> { slot, values: Set, timer, callbacks: Set }
    const groupCache = new Map(); // grouperKey -> { at, data, inflight }

    function cleanText(raw, max = 160) {
      if (typeof raw !== "string") return "";
      return raw.replace(/[\u0000-\u001f\u007f]/g, "").trim().slice(0, max);
    }

    function langCode() {
      return typeof curLang === "function" ? curLang() : (window.CollieI18n?.getLang?.() || "en");
    }

    function localized(en, zh, max = 48) {
      if (langCode() === "zh") {
        const z = cleanText(zh, max);
        if (z) return z;
      }
      return cleanText(en, max);
    }

    function safeSlotHref(raw, pluginId) {
      const s = typeof raw === "string" ? raw.trim() : "";
      if (!s || s.length > 2048) return "";
      if (/[\u0000-\u0020\u007f\\]/.test(s)) return "";
      const prefix = "#/plugin/" + pluginId;
      if (s === prefix) return s;
      if (!s.startsWith(prefix + "/")) return "";
      const rest = s.slice(prefix.length + 1);
      if (!rest || rest.startsWith("/")) return "";
      const pathPart = rest.split(/[?#]/, 1)[0];
      if (/%5c/i.test(pathPart) || pathPart.split("/").includes("..")) return "";
      let decoded = pathPart;
      try { decoded = decodeURIComponent(pathPart); } catch { return ""; }
      if (/[\u0000-\u0020\u007f\\]/.test(decoded) || decoded.split("/").includes("..")) return "";
      return s;
    }

    async function fetchPluginJSON(url, opts = {}) {
      if (typeof url !== "string" || !url.startsWith("/plugins/")) return null;
      const controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), opts.timeoutMs || FETCH_TIMEOUT_MS);
      const signal = controller.signal;
      const method = opts.method === "POST" ? "POST" : "GET";
      const headers = Object.assign({}, opts.headers || {});
      let body;
      if (method === "POST") {
        headers["Content-Type"] = "application/json";
        body = JSON.stringify(opts.body || {});
      }
      try {
        const resp = await fetch(url, {
          method,
          headers,
          body,
          credentials: "same-origin",
          mode: "same-origin",
          redirect: "error",
          referrerPolicy: "origin",
          cache: "no-store",
          signal,
        });
        if (!resp.ok || !/^application\/json\s*(;|$)/i.test(resp.headers.get("Content-Type") || "")) {
          controller.abort();
          return null;
        }
        if (resp.body && typeof resp.body.getReader === "function") {
          const reader = resp.body.getReader();
          const decoder = new TextDecoder();
          let raw = "";
          let size = 0;
          for (;;) {
            const { value, done } = await reader.read();
            if (done) break;
            size += value.length;
            if (size > MAX_BYTES) {
              controller.abort();
              return null;
            }
            raw += decoder.decode(value, { stream: true });
          }
          return JSON.parse(raw + decoder.decode());
        }
        const txt = await resp.text();
        if (txt.length > MAX_BYTES) return null;
        return JSON.parse(txt);
      } catch {
        return null;
      } finally {
        clearTimeout(timer);
      }
    }

    function configure(payload) {
      const nextBadges = [];
      const nextGroupers = [];
      const nextActions = [];
      for (const p of (payload?.plugins || [])) {
        if (!p || !p.enabled || p.state !== "connected" || !p.ui_slots || typeof p.ui_slots !== "object") continue;
        const base = typeof parseSafePluginProxyUrl === "function" ? parseSafePluginProxyUrl(p.web_proxy_url) : "";
        if (!base || base !== "/plugins/" + p.id + "/") continue;
        const slots = p.ui_slots;

        if (Array.isArray(slots.card_badges)) {
          for (const b of slots.card_badges.slice(0, 4)) {
            if (!b || !ID_RE.test(String(b.id || "")) || !META_KEY_RE.test(String(b.meta_key || ""))) continue;
            const targets = Array.isArray(b.targets) ? b.targets.filter((t) => BADGE_TARGETS.has(t)) : [];
            if (!targets.length) continue;
            const resolvePath = typeof b.resolve_path === "string" && PATH_RE.test(b.resolve_path) ? b.resolve_path : "";
            if (b.resolve_path && !resolvePath) continue;
            const clickAction = BADGE_CLICKS.has(String(b.click_action || "")) ? String(b.click_action || "") : "";
            nextBadges.push({
              key: `${p.id}:${b.id}`,
              pluginId: p.id,
              id: b.id,
              targets,
              metaKey: b.meta_key,
              resolveUrl: resolvePath ? base + resolvePath.slice(1) : "",
              clickAction,
            });
          }
        }

        if (Array.isArray(slots.sidebar_groupers)) {
          for (const g of slots.sidebar_groupers.slice(0, 2)) {
            if (!g || !ID_RE.test(String(g.id || "")) || !META_KEY_RE.test(String(g.meta_key || ""))) continue;
            if (!cleanText(g.label, 48)) continue;
            if (typeof g.groups_path !== "string" || !PATH_RE.test(g.groups_path)) continue;
            nextGroupers.push({
              key: `${p.id}:${g.id}`,
              pluginId: p.id,
              id: g.id,
              label: cleanText(g.label, 48),
              labelZH: cleanText(g.label_zh, 48),
              metaKey: g.meta_key,
              groupsUrl: base + g.groups_path.slice(1),
              defaultEnabled: g.default_enabled === true,
            });
          }
        }

        if (Array.isArray(slots.entity_actions)) {
          for (const a of slots.entity_actions.slice(0, 4)) {
            if (!a || !ID_RE.test(String(a.id || ""))) continue;
            const targets = Array.isArray(a.targets) ? a.targets.filter((t) => ACTION_TARGETS.has(t)) : [];
            if (!targets.length) continue;
            const kind = a.kind === "select" ? "select" : a.kind === "button" ? "button" : "";
            if (!kind || !cleanText(a.label, 48)) continue;
            const metaKey = a.meta_key ? (META_KEY_RE.test(String(a.meta_key)) ? String(a.meta_key) : "") : "";
            if (a.meta_key && !metaKey) continue;
            const optionsPath = a.options_path && PATH_RE.test(String(a.options_path)) ? String(a.options_path) : "";
            const submitPath = a.submit_path && PATH_RE.test(String(a.submit_path)) ? String(a.submit_path) : "";
            const action = BUTTON_ACTIONS.has(String(a.action || "")) ? String(a.action || "") : "";
            if (kind === "select" && (!optionsPath || (!submitPath && !metaKey))) continue;
            if (kind === "button" && (action === "" || action === "submit") && !submitPath) continue;
            nextActions.push({
              key: `${p.id}:${a.id}`,
              pluginId: p.id,
              id: a.id,
              targets,
              kind,
              label: cleanText(a.label, 48),
              labelZH: cleanText(a.label_zh, 48),
              metaKey,
              optionsUrl: optionsPath ? base + optionsPath.slice(1) : "",
              submitUrl: submitPath ? base + submitPath.slice(1) : "",
              action,
            });
          }
        }
      }

      const prevActiveGrouper = activeGrouperKey;
      const nextSig = JSON.stringify({ b: nextBadges, g: nextGroupers, a: nextActions });
      if (nextSig === configSig) return;
      configSig = nextSig;
      cardBadges = nextBadges;
      sidebarGroupers = nextGroupers;
      entityActions = nextActions;

      // Drop stale caches for removed slots.
      const validBadges = new Set(cardBadges.map((s) => s.key));
      for (const k of badgeCache.keys()) {
        if (!validBadges.has(k)) badgeCache.delete(k);
      }
      const validGroupers = new Set(sidebarGroupers.map((g) => g.key));
      for (const k of groupCache.keys()) {
        if (!validGroupers.has(k)) groupCache.delete(k);
      }
      const validActions = new Set(entityActions.map((a) => a.key));
      if (!grouperPrefLoaded) {
        grouperPrefLoaded = true;
        try {
          const saved = typeof store !== "undefined" ? store.get("sideGrouper", "") : "";
          if (typeof saved === "string") activeGrouperKey = saved;
        } catch {}
      }
      if (activeGrouperKey && !validGroupers.has(activeGrouperKey)) {
        activeGrouperKey = "";
      }
      if (!activeGrouperKey) {
        const def = sidebarGroupers.find((g) => g.defaultEnabled);
        if (def) activeGrouperKey = def.key;
      }
      pruneStaleSlotNodes(validBadges, validActions);
      renderLiveGrouperControl();
      if (activeGrouperKey !== prevActiveGrouper && typeof renderSessions === "function") {
        renderSessions();
      }
    }

    function pruneStaleSlotNodes(validBadges, validActions) {
      if (typeof document === "undefined" || typeof document.querySelectorAll !== "function") return;
      for (const el of document.querySelectorAll(".ui-slot-badge")) {
        const key = `${el.dataset?.slotPlugin || ""}:${el.dataset?.slotId || ""}`;
        if (!validBadges.has(key)) {
          const parent = el.parentElement;
          el.remove?.();
          if (parent && parent.className?.split?.(/\s+/).includes("ui-slot-badges") && !parent.children?.length) {
            parent.remove?.();
          }
        }
      }
      for (const el of document.querySelectorAll(".ui-slot-select, .ui-slot-btn")) {
        const key = `${el.dataset?.slotPlugin || ""}:${el.dataset?.slotId || ""}`;
        if (!validActions.has(key)) {
          const parent = el.parentElement;
          el._pick?.remove?.();
          el.remove?.();
          if (parent && parent.className?.split?.(/\s+/).includes("ui-slot-actions") && !parent.children?.length) {
            parent.remove?.();
          }
        }
      }
    }

    function hasPendingSlots() {
      return cardBadges.some((b) => b.targets.includes("pending_item"))
        || entityActions.some((a) => a.targets.includes("pending_item"));
    }

    function hasLiveSlots() {
      return sidebarGroupers.length > 0
        || cardBadges.some((b) => b.targets.includes("worker_row") || b.targets.includes("session_row"));
    }

    function hasEntityActions(target) {
      return entityActions.some((a) => a.targets.includes(target));
    }

    function navigateSlotTarget(href, entryId) {
      if (href && href.startsWith("#/plugin/")) {
        if (location.hash !== href) location.hash = href;
        else if (typeof route === "function") route();
        return;
      }
      if (entryId && ENTRY_ID_RE.test(entryId)) {
        if (typeof pendingJumpEntry !== "undefined") pendingJumpEntry = entryId;
        if (location.hash !== "#/collie") {
          location.hash = "#/collie";
        } else if (typeof jumpToEntry === "function") {
          jumpToEntry(entryId);
        }
      }
    }

    function queueBadgeResolve(slot, values, onResolved) {
      if (!slot.resolveUrl || !values.length) return;
      let entry = badgePending.get(slot.key);
      if (!entry) {
        entry = { slot, values: new Set(), timer: 0, callbacks: new Set() };
        badgePending.set(slot.key, entry);
      }
      for (const v of values) {
        if (entry.values.size < MAX_BATCH_VALUES) entry.values.add(v);
      }
      if (typeof onResolved === "function") entry.callbacks.add(onResolved);
      if (entry.timer) clearTimeout(entry.timer);
      entry.timer = setTimeout(async () => {
        badgePending.delete(slot.key);
        const batch = [...entry.values].slice(0, MAX_BATCH_VALUES);
        if (!batch.length) return;
        const params = new URLSearchParams({ values: batch.join(","), lang: langCode() });
        const data = await fetchPluginJSON(slot.resolveUrl + "?" + params.toString(), {
          headers: { "X-Collie-UI-Slot": slot.id },
        });
        if (!data || typeof data !== "object" || !data.badges || typeof data.badges !== "object") {
          // Clear stale resolved badges on failure.
          badgeCache.delete(slot.key);
          for (const cb of entry.callbacks) { try { cb(); } catch {} }
          return;
        }
        let cached = badgeCache.get(slot.key);
        if (!cached) {
          cached = { at: Date.now(), map: new Map() };
          badgeCache.set(slot.key, cached);
        }
        cached.at = Date.now();
        for (const val of batch) {
          const item = data.badges[val];
          if (item && typeof item === "object" && cleanText(item.label, 64)) {
            cached.map.set(val, {
              label: cleanText(item.label, 64),
              tone: BADGE_TONES.has(item.tone) ? item.tone : "muted",
              href: safeSlotHref(item.href, slot.pluginId),
              entryId: ENTRY_ID_RE.test(String(item.entry_id || "")) ? String(item.entry_id) : "",
            });
          } else {
            cached.map.delete(val);
          }
        }
        for (const cb of entry.callbacks) { try { cb(); } catch {} }
      }, RESOLVE_DEBOUNCE_MS);
    }

    function buildBadgeNode(slot, rawVal, resolved, fallbackEntryId) {
      const label = resolved ? resolved.label : cleanText(rawVal, 48);
      if (!label) return null;
      const tone = resolved ? resolved.tone : "muted";
      const href = resolved?.href || (slot.clickAction === "open_sidebar" ? "#/plugin/" + slot.pluginId : "");
      const entryId = resolved?.entryId || (slot.clickAction === "goto_entry" && ENTRY_ID_RE.test(String(fallbackEntryId || "")) ? String(fallbackEntryId) : "");
      const clickable = (slot.clickAction === "open_sidebar" && !!href)
        || (slot.clickAction === "goto_entry" && !!entryId);

      const el = document.createElement(clickable ? "button" : "span");
      if (clickable) el.type = "button";
      el.className = `ui-slot-badge is-${tone}`;
      el.dataset.slotPlugin = slot.pluginId;
      el.dataset.slotId = slot.id;
      el.textContent = label;
      el.title = label;
      if (clickable) {
        el.addEventListener("click", (ev) => {
          ev.preventDefault();
          ev.stopPropagation();
          navigateSlotTarget(slot.clickAction === "open_sidebar" ? href : "", slot.clickAction === "goto_entry" ? entryId : "");
        });
      }
      return el;
    }

    function renderBadgesIntoHost(hostEl, target, meta, entryId, rerenderCb) {
      if (!hostEl) return;
      const matching = cardBadges.filter((b) => b.targets.includes(target));
      let tray = hostEl.querySelector?.(":scope > .ui-slot-badges") || null;
      if (!matching.length || !meta || typeof meta !== "object") {
        tray?.remove?.();
        return;
      }
      const frag = document.createDocumentFragment();
      let count = 0;
      const now = Date.now();
      for (const slot of matching) {
        const rawVal = typeof meta[slot.metaKey] === "string" ? meta[slot.metaKey].trim() : "";
        if (!rawVal) continue;
        let resolved = null;
        if (slot.resolveUrl) {
          const cached = badgeCache.get(slot.key);
          if (cached && now - cached.at < CACHE_TTL_MS && cached.map.has(rawVal)) {
            resolved = cached.map.get(rawVal);
          } else {
            queueBadgeResolve(slot, [rawVal], rerenderCb);
            if (cached && cached.map.has(rawVal)) resolved = cached.map.get(rawVal);
          }
        }
        const node = buildBadgeNode(slot, rawVal, resolved, entryId);
        if (node) {
          frag.appendChild(node);
          count++;
        }
      }
      if (!count) {
        tray?.remove?.();
        return;
      }
      if (!tray) {
        tray = document.createElement("span");
        tray.className = "ui-slot-badges";
        hostEl.appendChild(tray);
      }
      tray.replaceChildren(frag);
    }

    function decoratePendingList(listEl, items) {
      if (!listEl || !Array.isArray(items) || !items.length) return;
      if (!hasPendingSlots()) return;
      const byId = new Map();
      for (const item of items) {
        if (item && item.id) byId.set(String(item.id), item);
      }
      const rows = listEl.querySelectorAll?.(".pending-item[data-pq-id]") || [];
      const rerender = () => decoratePendingList(listEl, items);
      for (const row of rows) {
        const id = row.getAttribute?.("data-pq-id") || row.dataset?.pqId || "";
        const item = byId.get(id);
        if (!item) continue;
        const head = row.querySelector?.(".pq-row-head") || row;
        renderBadgesIntoHost(head, "pending_item", item.meta, item.id, rerender);
        if (hasEntityActions("pending_item")) {
          renderEntityActions("pending_item", head, {
            kind: "entry",
            id: item.id,
            meta: item.meta || {},
            entryId: item.id,
          });
        }
      }
    }

    function decorateSidebarRows(listEl, rowsByKey) {
      if (!listEl || typeof rowsByKey?.get !== "function" || !rowsByKey.size) return;
      const hasRowBadges = cardBadges.some((b) => b.targets.includes("worker_row") || b.targets.includes("session_row"));
      if (!hasRowBadges) return;
      const rerender = () => decorateSidebarRows(listEl, rowsByKey);
      const children = listEl.children || [];
      for (const li of children) {
        const key = li._kKey || li.dataset?.slotKey || "";
        const info = rowsByKey.get(key);
        if (!info) continue;
        const host = li.querySelector?.(".body .sub") || li.querySelector?.(".body") || li;
        renderBadgesIntoHost(host, info.target, info.meta, info.entryId || "", rerender);
      }
    }

    function activeGrouper() {
      if (!activeGrouperKey) return null;
      return sidebarGroupers.find((g) => g.key === activeGrouperKey) || null;
    }

    function ensureGrouperData(grouper) {
      if (!grouper) return null;
      const now = Date.now();
      const cached = groupCache.get(grouper.key);
      if (cached && cached.data && now - cached.at < CACHE_TTL_MS) {
        return cached.data;
      }
      if (!cached || !cached.inflight) {
        const entry = { at: cached?.at || 0, data: cached?.data || null, inflight: true };
        groupCache.set(grouper.key, entry);
        const params = new URLSearchParams({ lang: langCode() });
        fetchPluginJSON(grouper.groupsUrl + "?" + params.toString(), {
          headers: { "X-Collie-UI-Slot": grouper.id },
        }).then((data) => {
          entry.inflight = false;
          if (data && typeof data === "object" && Array.isArray(data.groups)) {
            entry.at = Date.now();
            entry.data = {
              groups: data.groups.slice(0, 64).map((g) => ({
                key: cleanText(g?.key, 128),
                title: cleanText(g?.title, 64),
                order: typeof g?.order === "number" && Number.isFinite(g.order) ? g.order : 0,
                href: safeSlotHref(g?.href, grouper.pluginId),
              })).filter((g) => g.key && g.title),
              ungroupedTitle: cleanText(data.ungrouped_title, 48),
            };
          } else {
            entry.data = null;
          }
          if (typeof renderSessions === "function") renderSessions();
        });
      }
      return cached?.data || null;
    }

    function renderLiveGrouperControl() {
      const summary = $("#live-group > summary");
      if (!summary) return;
      const existing = [...(summary.querySelectorAll?.(".ui-slot-grouper-select") || [])];
      if (!sidebarGroupers.length) {
        for (const el of existing) {
          el._pick?.remove?.();
          el.remove?.();
        }
        return;
      }
      let sel = existing[0] || null;
      for (let i = 1; i < existing.length; i++) {
        existing[i]._pick?.remove?.();
        existing[i].remove?.();
      }
      if (!sel) {
        sel = document.createElement("select");
        sel.className = "ui-slot-grouper-select";
        sel.dataset.native = "";
        sel.setAttribute("aria-label", langCode() === "zh" ? "侧边栏分组方式" : "Sidebar grouping");
        sel.addEventListener("click", (ev) => ev.stopPropagation());
        sel.addEventListener("change", (ev) => {
          ev.stopPropagation();
          activeGrouperKey = sel.value || "";
          sel.dataset.active = activeGrouperKey ? "1" : "";
          try { if (typeof store !== "undefined") store.set("sideGrouper", activeGrouperKey); } catch {}
          const g = activeGrouper();
          if (g) ensureGrouperData(g);
          if (typeof renderSessions === "function") renderSessions();
        });
        summary.appendChild(sel);
      } else {
        sel.dataset.native = "";
        sel._pick?.remove?.();
        sel.classList?.remove?.("picked");
      }
      const frag = document.createDocumentFragment();
      const flatOpt = document.createElement("option");
      flatOpt.value = "";
      flatOpt.textContent = langCode() === "zh" ? "默认平铺" : "Flat";
      frag.appendChild(flatOpt);
      for (const g of sidebarGroupers) {
        const opt = document.createElement("option");
        opt.value = g.key;
        opt.textContent = localized(g.label, g.labelZH, 48);
        frag.appendChild(opt);
      }
      sel.replaceChildren(frag);
      sel.value = activeGrouperKey;
      sel.dataset.active = activeGrouperKey ? "1" : "";
    }

    function groupLiveItems(specs, rowsByKey) {
      const grouper = activeGrouper();
      if (!grouper || !Array.isArray(specs) || !specs.length) return specs;
      const data = ensureGrouperData(grouper);
      const groupDefs = data?.groups || [];
      const groupByKey = new Map();
      for (const gd of groupDefs) groupByKey.set(gd.key, gd);

      const buckets = new Map();
      const ungrouped = [];
      const trailing = [];

      for (const sp of specs) {
        if (!sp || sp.key === "__live_more__" || sp.key === "__live_empty__") {
          trailing.push(sp);
          continue;
        }
        const info = typeof rowsByKey?.get === "function" ? rowsByKey.get(sp.key) : null;
        const val = typeof info?.meta?.[grouper.metaKey] === "string" ? info.meta[grouper.metaKey].trim() : "";
        if (!val) {
          ungrouped.push(sp);
          continue;
        }
        if (!buckets.has(val)) buckets.set(val, []);
        buckets.get(val).push(sp);
      }

      if (!buckets.size) return specs;

      const orderedKeys = [...buckets.keys()].sort((a, b) => {
        const ga = groupByKey.get(a);
        const gb = groupByKey.get(b);
        const oa = ga ? ga.order : 999999;
        const ob = gb ? gb.order : 999999;
        if (oa !== ob) return oa - ob;
        const ta = ga ? ga.title : a;
        const tb = gb ? gb.title : b;
        return ta.localeCompare(tb);
      });

      const out = [];
      for (const key of orderedKeys) {
        const gd = groupByKey.get(key);
        const title = gd ? gd.title : cleanText(key, 48);
        const safeHref = gd?.href || "";
        const labelHtml = safeHref
          ? `<a class="side-slot-group-link" href="${esc(safeHref)}">${esc(title)}</a>`
          : `<span>${esc(title)}</span>`;
        const headHtml = `<li class="side-day-head side-slot-group-head" role="presentation" data-slot-group="${esc(key)}">${labelHtml}</li>`;
        out.push({ key: `__slot_grp:${grouper.key}:${key}`, sig: headHtml, html: headHtml });
        out.push(...buckets.get(key));
      }
      if (ungrouped.length) {
        const ugTitle = data?.ungroupedTitle || (langCode() === "zh" ? "未分组" : "Ungrouped");
        const ugHtml = `<li class="side-day-head side-slot-group-head is-ungrouped" role="presentation"><span>${esc(ugTitle)}</span></li>`;
        out.push({ key: `__slot_grp:${grouper.key}:__ungrouped`, sig: ugHtml, html: ugHtml });
        out.push(...ungrouped);
      }
      out.push(...trailing);
      return out;
    }

    async function submitEntityAction(slot, entity, value) {
      if (slot.submitUrl) {
        const res = await fetchPluginJSON(slot.submitUrl, {
          method: "POST",
          headers: { "X-Collie-UI-Slot": slot.id },
          body: {
            entity_kind: entity.kind || "",
            entity_id: entity.id || "",
            meta_key: slot.metaKey || "",
            value: value ?? "",
          },
        });
        if (!res && typeof toast === "function") {
          toast(langCode() === "zh" ? "操作失败" : "Action failed");
        }
        return !!res;
      }
      if (slot.metaKey && entity.kind && entity.id) {
        try {
          const payload = value
            ? { set: { [slot.metaKey]: String(value) } }
            : { unset: [slot.metaKey] };
          const resp = await fetch(`/api/super/entities/${encodeURIComponent(entity.kind)}/${encodeURIComponent(entity.id)}/meta`, {
            method: "PATCH",
            headers: { "Content-Type": "application/json" },
            credentials: "same-origin",
            mode: "same-origin",
            body: JSON.stringify(payload),
          });
          return resp.ok;
        } catch {
          return false;
        }
      }
      return false;
    }

    function renderEntityActions(target, hostEl, entity) {
      if (!hostEl) return;
      const matching = entityActions.filter((a) => a.targets.includes(target));
      let box = hostEl.querySelector?.(":scope > .ui-slot-actions") || null;
      if (!matching.length || !entity || !entity.id) {
        box?.remove?.();
        return;
      }
      const frag = document.createDocumentFragment();
      for (const slot of matching) {
        const lbl = localized(slot.label, slot.labelZH, 48);
        if (slot.kind === "select") {
          const sel = document.createElement("select");
          sel.className = "ui-slot-select";
          sel.dataset.native = "";
          sel.dataset.slotPlugin = slot.pluginId;
          sel.dataset.slotId = slot.id;
          sel.setAttribute("aria-label", lbl);
          sel.title = lbl;

          const curVal = slot.metaKey && typeof entity.meta?.[slot.metaKey] === "string"
            ? entity.meta[slot.metaKey].trim()
            : "";
          const placeholder = document.createElement("option");
          placeholder.value = "";
          placeholder.textContent = lbl;
          sel.appendChild(placeholder);
          if (curVal) {
            const curOpt = document.createElement("option");
            curOpt.value = curVal;
            curOpt.textContent = curVal;
            sel.appendChild(curOpt);
            sel.value = curVal;
          }

          let loaded = false;
          const loadOptions = async () => {
            if (loaded) return;
            loaded = true;
            const params = new URLSearchParams({
              entity_kind: entity.kind || "",
              entity_id: entity.id || "",
              lang: langCode(),
            });
            const data = await fetchPluginJSON(slot.optionsUrl + "?" + params.toString(), {
              headers: { "X-Collie-UI-Slot": slot.id },
            });
            if (!data || !Array.isArray(data.options)) {
              loaded = false;
              return;
            }
            const nextFrag = document.createDocumentFragment();
            const ph = document.createElement("option");
            ph.value = "";
            ph.textContent = lbl;
            nextFrag.appendChild(ph);
            for (const o of data.options.slice(0, 64)) {
              const v = cleanText(o?.value, 128);
              const t = cleanText(o?.label, 64) || v;
              if (!v) continue;
              const opt = document.createElement("option");
              opt.value = v;
              opt.textContent = t;
              nextFrag.appendChild(opt);
            }
            sel.replaceChildren(nextFrag);
            if (curVal) sel.value = curVal;
          };
          sel.addEventListener("pointerdown", loadOptions);
          sel.addEventListener("focus", loadOptions);
          sel.addEventListener("change", () => {
            submitEntityAction(slot, entity, sel.value);
          });
          frag.appendChild(sel);
        } else {
          const btn = document.createElement("button");
          btn.type = "button";
          btn.className = "btn ghost small ui-slot-btn";
          btn.dataset.slotPlugin = slot.pluginId;
          btn.dataset.slotId = slot.id;
          btn.textContent = lbl;
          btn.addEventListener("click", (ev) => {
            ev.preventDefault();
            ev.stopPropagation();
            if (slot.action === "open_sidebar") {
              navigateSlotTarget("#/plugin/" + slot.pluginId, "");
            } else if (slot.action === "goto_entry") {
              navigateSlotTarget("", entity.entryId || "");
            } else {
              submitEntityAction(slot, entity, "");
            }
          });
          frag.appendChild(btn);
        }
      }
      if (!box) {
        box = document.createElement("div");
        box.className = "ui-slot-actions";
        hostEl.appendChild(box);
      }
      box.replaceChildren(frag);
    }

    function reset() {
      cardBadges = [];
      sidebarGroupers = [];
      entityActions = [];
      configSig = "";
      activeGrouperKey = "";
      badgeCache.clear();
      groupCache.clear();
      for (const entry of badgePending.values()) {
        if (entry.timer) clearTimeout(entry.timer);
      }
      badgePending.clear();
      pruneStaleSlotNodes(new Set(), new Set());
      renderLiveGrouperControl();
    }

    return {
      configure,
      hasPendingSlots,
      hasLiveSlots,
      hasEntityActions,
      decoratePendingList,
      decorateSidebarRows,
      renderLiveGrouperControl,
      groupLiveItems,
      renderEntityActions,
      safeSlotHref,
      fetchPluginJSON,
      setActiveGrouper(key) { activeGrouperKey = String(key || ""); },
      getState() {
        return {
          cardBadges: cardBadges.slice(),
          sidebarGroupers: sidebarGroupers.slice(),
          entityActions: entityActions.slice(),
          activeGrouperKey,
        };
      },
      reset,
    };
  })();
