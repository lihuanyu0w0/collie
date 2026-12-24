  // ───────────────────────────── local plugins: cards, sidebar pages & modals
  function pluginKindLabel(k) { return tx("plg.kind." + (k === "provider" || k === "bridge" ? k : "service")); }
  function pluginStateLabel(p) {
    const k = p?.kind === "provider" || p?.kind === "bridge" ? p.kind : "service", st = p?.state || "unconfigured";
    return st === "connected" ? tx(`plg.st.${k}.ok`) : (st === "connecting" || st === "error" || st === "unconfigured" ? tx("plg.st." + st) : tx(`plg.st.${k}.stop`));
  }
  function pluginCleanSummary(label, rawSummary) {
    let s = String(rawSummary || "").trim();
    const lbl = String(label || "").trim();
    if (!s || !lbl) return s;
    const lowS = s.toLowerCase(), lowL = lbl.toLowerCase();
    if (lowS === lowL) return "";
    if (lowS.startsWith(lowL)) {
      const rest = s.slice(lbl.length);
      if (/^\s*(?:[·•:：\-–—|,/]|\s)/.test(rest)) {
        s = rest.replace(/^\s*(?:[·•:：\-–—|,/]\s*)+/, "").trim();
      }
    }
    return s;
  }
  function pluginIconSVG(p, iconOverride = "") {
    const raw = String(iconOverride || p?.icon || "").trim().toLowerCase();
    const key = raw === "git" ? "gitforge" : raw;
    return (key && INT_ICONS[key]) || (p?.kind === "provider" ? INT_ICONS.gitforge : p?.kind === "bridge" ? INT_ICONS.cpu : INT_ICONS.plug);
  }
  function pluginIsEnabledForPage(p) {
    if (!p) return false;
    if (p.kind === "service" || p.capabilities?.start) return p.state === "connected";
    if (!p.readonly && p.capabilities?.toggle) return p.enabled === true && p.state !== "disabled" && p.state !== "error";
    return p.state !== "disabled" && p.state !== "error";
  }
  function pluginCanOpenWeb(p) {
    if (!p || !pluginOpenWebHref(p)) return false;
    return pluginIsEnabledForPage(p);
  }
  function pluginSourceTypeLabel(t) { return tx("plg.srcType." + (t === "git_https" || t === "git_ssh" ? t : "local")); }
  function parseSafePluginProxyUrl(rawUrl) {
    const raw = String(rawUrl || "").trim();
    if (!/^\/plugins\/[a-z0-9][a-z0-9_-]{0,31}\/$/.test(raw)) return "";
    return raw;
  }
  function parseSafePluginPageUrl(rawUrl) {
    const raw = String(rawUrl || "").trim();
    if (!raw || raw.length > 2048) return "";
    if (/[\u0000-\u0020\u007f\\]/.test(raw)) return "";
    if (raw.startsWith("/")) {
      if (raw.startsWith("//")) return "";
      const pathPart = raw.split(/[?#]/, 1)[0];
      if (/%5c/i.test(pathPart)) return "";
      if (pathPart.split("/").includes("..")) return "";
      let decoded = pathPart;
      try { decoded = decodeURIComponent(pathPart); } catch { return ""; }
      if (/[\u0000-\u0020\u007f\\]/.test(decoded) || decoded.startsWith("//") || decoded.split("/").includes("..")) return "";
      return raw;
    }
    const parsed = parseSafeExternalUrl(raw);
    if (!parsed || parsed.username || parsed.password) return "";
    return parsed.href;
  }
  function pluginOpenWebHref(p) {
    if (!p) return "";
    const direct = parseSafePluginProxyUrl(p.web_proxy_url) || parseSafeExternalUrl(p.web_url)?.href || "";
    if (direct) return direct;
    if (p.sidebar && typeof p.sidebar === "object" && p.sidebar.enabled !== false) {
      return parseSafePluginPageUrl(p.sidebar.url || p.sidebar.path);
    }
    return "";
  }
  function pluginSidebarEntry(p) {
    if (!p || !pluginIsEnabledForPage(p)) return null;
    const sb = p.sidebar && typeof p.sidebar === "object" ? p.sidebar : null;
    if (sb && sb.enabled === false) return null;
    let href = "";
    if (sb && typeof sb.url === "string" && sb.url.trim()) {
      href = parseSafePluginPageUrl(sb.url);
      if (!href) return null;
    } else if (sb && typeof sb.path === "string" && sb.path.trim()) {
      href = parseSafePluginPageUrl(sb.path);
      if (!href) return null;
    } else {
      href = pluginOpenWebHref(p);
    }
    if (!href) return null;
    const lang = window.CollieI18n?.getLang?.() || document.documentElement?.dataset?.lang || "";
    const rawTitle = (lang === "zh" && typeof sb?.title_zh === "string" && sb.title_zh.trim())
      ? sb.title_zh
      : (sb?.title || p.name || p.id || "");
    const name = String(rawTitle).trim();
    if (!name) return null;
    const icon = String(sb?.icon || p.icon || "").trim();
    const proxyBase = parseSafePluginProxyUrl(p.web_proxy_url);
    const canEmbed = !!(sb && sb.display === "embed" && proxyBase && proxyBase === "/plugins/" + p.id + "/" && href.startsWith(proxyBase));
    const display = canEmbed ? "embed" : "tab";
    const rawBadgePath = typeof sb?.badge_path === "string" ? sb.badge_path.trim() : "";
    const badgePath = (proxyBase && proxyBase === "/plugins/" + p.id + "/" && /^(\/[A-Za-z0-9_-]+)+$/.test(rawBadgePath))
      ? rawBadgePath
      : "";
    const badgeCount = (typeof sb?.badge_count === "number" && Number.isFinite(sb.badge_count) && sb.badge_count >= 0)
      ? Math.floor(sb.badge_count)
      : null;
    const badgeSubtitle = typeof sb?.badge_subtitle === "string" ? sb.badge_subtitle.replace(/[\u0000-\u001f\u007f]/g, "").trim().slice(0, 48) : "";
    return {
      id: String(p.id || name),
      name,
      href,
      icon,
      kind: p.kind || "service",
      display,
      proxyBase,
      badgePath,
      badgeCount,
      badgeSubtitle,
      p,
    };
  }
  function sidePluginsGlyphSVG() {
    return `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3.5" y="4.5" width="7.5" height="6.5" rx="1.5"/><rect x="13" y="4.5" width="7.5" height="6.5" rx="1.5"/><rect x="3.5" y="13" width="7.5" height="6.5" rx="1.5"/><rect x="13" y="13" width="7.5" height="6.5" rx="1.5"/></svg>`;
  }
  function sidePluginExtSVG() {
    return `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M5.25 10.75L10.75 5.25M6.25 5.25h4.5v4.5"/></svg>`;
  }
  function sidePluginChevSVG() {
    return `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M6.25 3.75L10.5 8l-4.25 4.25"/></svg>`;
  }
  var _sidePluginsSig = "";
  var _sidePluginsPopTrigger = null;
  var _sidePluginsPendingClose = null;
  var _sidePluginsWired = false;
  var _sidePluginsPopWired = false;
  var _sidePluginsCache = null;
  var _sidePluginsCacheLoaded = false;
  function readSidePluginsCache() {
    if (!_sidePluginsCacheLoaded) {
      _sidePluginsCacheLoaded = true;
      try {
        const raw = store.get("sidePlugins", null);
        _sidePluginsCache = Array.isArray(raw) ? raw : null;
      } catch {
        _sidePluginsCache = null;
      }
    }
    return _sidePluginsCache;
  }
  function writeSidePluginsCache(plg) {
    const items = sidebarWebPlugins(plg).map((it) => {
      const p = it.p || {};
      const out = {
        id: it.id,
        name: p.name || it.name,
        kind: it.kind || "service",
        icon: it.icon || "",
        state: p.state || "connected",
        enabled: p.enabled !== false,
        sidebar: {
          enabled: true,
          title: p.sidebar?.title || it.name,
          title_zh: p.sidebar?.title_zh || "",
          url: it.href,
          icon: it.icon || "",
          display: it.display === "embed" ? "embed" : "",
          badge_path: it.badgePath || "",
          badge_count: it.badgeCount,
          badge_subtitle: it.badgeSubtitle || "",
        },
      };
      if (p.readonly) out.readonly = true;
      if (p.capabilities && typeof p.capabilities === "object") {
        const caps = {};
        if (p.capabilities.start) caps.start = true;
        if (p.capabilities.toggle) caps.toggle = true;
        if (Object.keys(caps).length) out.capabilities = caps;
      }
      if (p.web_proxy_url) out.web_proxy_url = p.web_proxy_url;
      else if (p.web_url) out.web_url = p.web_url;
      return out;
    });
    _sidePluginsCache = items;
    _sidePluginsCacheLoaded = true;
    try {
      if (items.length) store.set("sidePlugins", items);
      else store.set("sidePlugins", null);
    } catch {}
  }
  function clearSidePluginsCache() {
    _sidePluginsCache = null;
    _sidePluginsCacheLoaded = true;
    try { store.set("sidePlugins", null); } catch {}
  }
  function hasCachedSidePlugins() {
    if ((sup?.plugins_summary?.total || 0) <= 0) return false;
    const cached = readSidePluginsCache();
    return Array.isArray(cached) && cached.length > 0;
  }
  function sidebarWebPlugins(plg = pluginsPayload) {
    let list = Array.isArray(plg?.plugins) ? plg.plugins : null;
    if (!list && plg == null && (sup?.plugins_summary?.total || 0) > 0) {
      const cached = readSidePluginsCache();
      if (Array.isArray(cached) && cached.length) list = cached;
    }
    if (!list) return [];
    const out = [];
    for (const p of list) {
      const entry = pluginSidebarEntry(p);
      if (entry) out.push(entry);
    }
    return out;
  }
  function isSidePluginsPopOpen(pop = $("#side-plugins-pop")) {
    return isPopoverOpen(pop);
  }
  function syncSidePluginsTriggerAria(open) {
    for (const btn of [$("#nav-plugins-btn"), $("#rail-plugins-btn")]) {
      if (!btn) continue;
      btn.setAttribute("aria-expanded", open && btn === _sidePluginsPopTrigger ? "true" : "false");
    }
  }
  function closeSidePluginsPop({ restoreFocus = false } = {}) {
    const pop = $("#side-plugins-pop");
    const prevTrigger = _sidePluginsPopTrigger;
    _sidePluginsPendingClose = null;
    if (pop && isSidePluginsPopOpen(pop)) {
      if (hasNativePopover && typeof pop.hidePopover === "function") {
        try { pop.hidePopover(); } catch { pop.classList?.remove(":popover-open"); }
      } else {
        pop.classList?.remove(":popover-open");
      }
    }
    _sidePluginsPopTrigger = null;
    syncSidePluginsTriggerAria(false);
    if (restoreFocus && prevTrigger && prevTrigger.isConnected) {
      try { prevTrigger.focus({ preventScroll: true }); } catch { try { prevTrigger.focus(); } catch {} }
    }
  }
  function renderSidePluginsPopBody(items = sidebarWebPlugins()) {
    const pop = $("#side-plugins-pop");
    if (!pop) return;
    const extSvg = sidePluginExtSVG();
    const rows = items.map((it) => {
      const isEmbed = it.display === "embed";
      const linkHref = isEmbed ? `#/plugin/${encodeURIComponent(it.id)}` : it.href;
      const tip = isEmbed ? it.name : tx("side.pluginOpenTip", "新标签打开 {name}", { name: it.name });
      const targetAttr = isEmbed ? "" : ` target="_blank" rel="noopener noreferrer"`;
      const badge = sidePluginBadgeState(it);
      const badgeHtml = badge.count > 0 ? `<span class="count-pill attn nav-plugin-badge" data-plugin-badge="${esc(it.id)}">${esc(badge.count > 99 ? "99+" : String(badge.count))}</span>` : "";
      const extHtml = isEmbed ? "" : `<span class="spp-ext" aria-hidden="true">${extSvg}</span>`;
      return `<li><a class="spp-item${isEmbed ? " is-embed" : ""}" href="${esc(linkHref)}"${targetAttr} data-side-plugin-id="${esc(it.id)}" data-side-plugin-display="${esc(it.display)}" title="${esc(tip)}" aria-label="${esc(tip)}"><span class="spp-ico" aria-hidden="true">${pluginIconSVG(it.p, it.icon)}</span><span class="spp-name">${esc(it.name)}</span>${badgeHtml}${extHtml}</a></li>`;
    }).join("");
    pop.innerHTML = `<ul class="spp-list" role="list">${rows}</ul><div class="spp-foot"><a class="spp-manage" id="spp-manage-link" href="#/auto?tab=integrations"><span>${esc(tx("common.manage", "管理 ›"))}</span></a></div>`;
  }
  function positionSidePluginsPop(pop, triggerEl) {
    if (!pop?.style) return;
    pop.style.top = "";
    pop.style.bottom = "";
    pop.style.left = "";
    pop.style.right = "";
    pop.style.width = "";
    pop.style.maxHeight = "";
    const vv = window.visualViewport;
    const vw = vv?.width > 0 ? vv.width : (typeof innerWidth === "number" && innerWidth > 0 ? innerWidth : 1280);
    const vh = vv?.height > 0 ? vv.height : (typeof innerHeight === "number" && innerHeight > 0 ? innerHeight : 800);
    const vtop = vv?.offsetTop > 0 ? vv.offsetTop : 0;
    const vbot = vtop + vh;
    const layH = typeof innerHeight === "number" && innerHeight > 0 ? innerHeight : vbot;
    const r = triggerEl?.getBoundingClientRect?.();
    const hasRect = !!(r && (r.width > 0 || r.height > 0));
    if (narrow()) {
      const w = Math.max(200, vw - 24);
      pop.style.left = "12px";
      pop.style.width = `${Math.round(w)}px`;
      if (hasRect) {
        const spaceBelow = vbot - r.bottom - 14;
        const spaceAbove = r.top - vtop;
        if (spaceBelow >= 156 || spaceAbove < vh * 0.55) {
          const top = Math.max(Math.round(vtop + 10), Math.round(r.bottom + 6));
          pop.style.top = `${top}px`;
          pop.style.maxHeight = `${Math.max(120, Math.min(360, Math.round(vbot - top - 12)))}px`;
        } else {
          const bottom = Math.max(12, Math.round(layH - r.top + 6));
          pop.style.bottom = `${bottom}px`;
          pop.style.maxHeight = `${Math.max(120, Math.min(360, Math.round(spaceAbove - 16)))}px`;
        }
      } else {
        pop.style.top = `${Math.round(vtop + 96)}px`;
        pop.style.maxHeight = `${Math.max(120, Math.min(360, Math.round(vh - 112)))}px`;
      }
      return;
    }
    const popW = Math.min(244, vw - 24);
    pop.style.width = `${Math.round(popW)}px`;
    if (hasRect) {
      const sideRect = triggerEl?.closest?.(".side-full")?.getBoundingClientRect?.() || triggerEl?.closest?.(".side")?.getBoundingClientRect?.();
      const anchorRight = sideRect && sideRect.width > 0 && sideRect.right >= r.right ? sideRect.right : r.right;
      const spaceAboveBottom = r.bottom - vtop;
      const spaceAboveTop = r.top - vtop;
      if (anchorRight + 8 + popW <= vw - 12) {
        pop.style.left = `${Math.round(anchorRight + 8)}px`;
        if (spaceAboveBottom > vh * 0.5) {
          const bottom = Math.max(12, Math.round(layH - r.bottom));
          pop.style.bottom = `${bottom}px`;
          pop.style.maxHeight = `${Math.max(120, Math.min(360, Math.round(spaceAboveBottom - 12)))}px`;
        } else {
          const top = Math.max(Math.round(vtop + 10), Math.min(Math.round(vbot - 128), Math.round(r.top - 4)));
          pop.style.top = `${top}px`;
          pop.style.maxHeight = `${Math.max(120, Math.min(360, Math.round(vbot - top - 12)))}px`;
        }
      } else {
        const left = Math.max(10, Math.min(vw - popW - 10, Math.round(r.left)));
        pop.style.left = `${left}px`;
        if (spaceAboveBottom > vh * 0.5) {
          const bottom = Math.max(12, Math.round(layH - r.top + 6));
          pop.style.bottom = `${bottom}px`;
          pop.style.maxHeight = `${Math.max(120, Math.min(360, Math.round(spaceAboveTop - 16)))}px`;
        } else {
          const top = Math.max(Math.round(vtop + 10), Math.min(Math.round(vbot - 128), Math.round(r.bottom + 6)));
          pop.style.top = `${top}px`;
          pop.style.maxHeight = `${Math.max(120, Math.min(360, Math.round(vbot - top - 12)))}px`;
        }
      }
    } else {
      pop.style.left = "12px";
      pop.style.top = `${Math.round(vtop + 96)}px`;
      pop.style.maxHeight = `${Math.max(120, Math.min(360, Math.round(vh - 112)))}px`;
    }
  }
  function navigateToPluginIntegrations(e) {
    closeSidePluginsPop();
    try { drawerShell().closeSidebarOverlay(); } catch {}
    autoTab = "integrations";
    store.set("autoTab", autoTab);
    scrollByRoute.delete("auto:integrations");
    if (location.hash === "#/auto?tab=integrations") {
      e?.preventDefault?.();
      if (view === "auto") {
        markProgrammaticScroll();
        const body = $("#auto-body");
        if (body) body.scrollTop = 0;
        openAuto();
      } else {
        route();
      }
      if (narrow()) document.body?.classList?.add("show-main");
    }
  }
  function wireSidePluginsPop() {
    if (_sidePluginsPopWired) return;
    const pop = $("#side-plugins-pop");
    if (!pop) return;
    _sidePluginsPopWired = true;
    pop.addEventListener("toggle", (ev) => {
      const open = ev.newState === "open";
      syncSidePluginsTriggerAria(open);
      if (!open) _sidePluginsPopTrigger = null;
    });
    pop.addEventListener("click", (ev) => {
      const manage = ev.target?.closest?.("#spp-manage-link");
      if (manage) {
        navigateToPluginIntegrations(ev);
        return;
      }
      const link = ev.target?.closest?.("a.spp-item");
      if (link) {
        closeSidePluginsPop();
        try { drawerShell().closeSidebarOverlay(); } catch {}
      }
    });
    pop.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        ev.stopPropagation();
        closeSidePluginsPop({ restoreFocus: true });
        return;
      }
      if (ev.key === "Tab") {
        closeSidePluginsPop();
        return;
      }
      if (ev.key === "ArrowDown" || ev.key === "ArrowUp" || ev.key === "Home" || ev.key === "End") {
        const links = [...(pop.querySelectorAll?.("a.spp-item, a.spp-manage") || [])];
        if (!links.length) return;
        const cur = links.indexOf(document.activeElement);
        const next = ev.key === "Home" ? 0
          : ev.key === "End" ? links.length - 1
          : cur < 0 ? 0
          : (cur + (ev.key === "ArrowUp" ? -1 : 1) + links.length) % links.length;
        ev.preventDefault();
        ev.stopPropagation();
        links[next]?.focus?.({ preventScroll: true });
      }
    });
    document.addEventListener("pointerup", (ev) => {
      if (_sidePluginsPendingClose && ev.target !== _sidePluginsPendingClose && !_sidePluginsPendingClose.contains?.(ev.target)) {
        _sidePluginsPendingClose = null;
      }
    });
    document.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape" && !hasNativePopover && isSidePluginsPopOpen(pop)) {
        closeSidePluginsPop({ restoreFocus: true });
      }
    });
    document.addEventListener("click", (ev) => {
      if (!hasNativePopover && isSidePluginsPopOpen(pop)) {
        if (pop.contains?.(ev.target)) return;
        if (_sidePluginsPopTrigger && (ev.target === _sidePluginsPopTrigger || _sidePluginsPopTrigger.contains?.(ev.target))) return;
        closeSidePluginsPop();
      }
    });
    const repositionSidePlugins = () => {
      if (!isSidePluginsPopOpen(pop)) return;
      const trig = _sidePluginsPopTrigger;
      const r = trig?.getBoundingClientRect?.();
      if (!trig || !trig.isConnected || !r || !(r.width > 0 || r.height > 0)) {
        closeSidePluginsPop();
        return;
      }
      positionSidePluginsPop(pop, trig);
    };
    window.addEventListener("resize", repositionSidePlugins);
    window.visualViewport?.addEventListener("resize", repositionSidePlugins);
    window.visualViewport?.addEventListener("scroll", repositionSidePlugins);
  }
  function openSidePluginsPop(triggerEl, { fromPointer = false } = {}) {
    const items = sidebarWebPlugins();
    if (items.length < 3) {
      closeSidePluginsPop();
      return;
    }
    const pop = $("#side-plugins-pop");
    if (!pop || !triggerEl) return;
    wireSidePluginsPop();
    renderSidePluginsPopBody(items);
    _sidePluginsPopTrigger = triggerEl;
    positionSidePluginsPop(pop, triggerEl);
    if (hasNativePopover && typeof pop.showPopover === "function") {
      try {
        if (!isSidePluginsPopOpen(pop)) pop.showPopover();
      } catch {
        pop.classList?.add(":popover-open");
      }
    } else {
      pop.classList?.add(":popover-open");
    }
    syncSidePluginsTriggerAria(true);
    if (!fromPointer) {
      pop.querySelector?.("a.spp-item")?.focus?.({ preventScroll: true });
    }
  }
  function wireSidePluginsContainers() {
    if (_sidePluginsWired) return;
    const boxes = [$("#side-plugins"), $("#rail-plugins")].filter(Boolean);
    if (!boxes.length) return;
    _sidePluginsWired = true;
    window.addEventListener("collie:lang", () => { renderSidePluginPages(); });
    for (const box of boxes) {
      box.addEventListener("pointerdown", (ev) => {
        if (ev.isPrimary === false) return;
        if (ev.pointerType === "mouse" && ev.button !== 0) return;
        const btn = ev.target?.closest?.(".nav-plugin-trigger, .sr-plugin-trigger");
        if (!btn) return;
        const pop = $("#side-plugins-pop");
        _sidePluginsPendingClose = isSidePluginsPopOpen(pop) && _sidePluginsPopTrigger === btn ? btn : null;
      });
      box.addEventListener("keydown", (ev) => {
        if (ev.key === "Enter" || ev.key === " ") _sidePluginsPendingClose = null;
      });
      box.addEventListener("click", (ev) => {
        const btn = ev.target?.closest?.(".nav-plugin-trigger, .sr-plugin-trigger");
        if (btn) {
          ev.stopPropagation();
          if (_sidePluginsPendingClose === btn) {
            _sidePluginsPendingClose = null;
            closeSidePluginsPop();
            return;
          }
          _sidePluginsPendingClose = null;
          if (isSidePluginsPopOpen() && _sidePluginsPopTrigger === btn) {
            closeSidePluginsPop();
            return;
          }
          openSidePluginsPop(btn, { fromPointer: ev.detail > 0 });
          return;
        }
        const extLink = ev.target?.closest?.(".nav-plugin-link, .sr-plugin-link");
        if (extLink) {
          try { drawerShell().closeSidebarOverlay(); } catch {}
        }
      });
    }
  }
  var _sidePluginBadges = new Map(); // pluginId -> { count, subtitle, unchanged, failed }
  var _sidePluginBadgeTimer = 0;
  var _activeEmbedFrame = null;
  var _activeEmbedPluginId = "";
  var _activeEmbedSrc = "";
  var _pluginEmbedBridgeWired = false;

  function sidePluginBadgeState(it) {
    const polled = _sidePluginBadges.get(it.id);
    if (polled) return { count: polled.count || 0, subtitle: polled.subtitle || "" };
    return { count: it.badgeCount || 0, subtitle: it.badgeSubtitle || "" };
  }

  function applySidePluginBadgeDOM(pluginId, count, subtitle) {
    const badgeText = count > 0 ? (count > 99 ? "99+" : String(count)) : "";
    for (const el of (document.querySelectorAll?.(`[data-plugin-badge="${CSS.escape(pluginId)}"]`) || [])) {
      el.textContent = badgeText;
      el.hidden = !badgeText;
    }
    for (const el of (document.querySelectorAll?.(`[data-plugin-sub="${CSS.escape(pluginId)}"]`) || [])) {
      el.textContent = subtitle || "";
      el.hidden = !subtitle;
    }
  }

  function scheduleSidePluginBadgePoll(items) {
    if (_sidePluginBadgeTimer) {
      clearTimeout(_sidePluginBadgeTimer);
      _sidePluginBadgeTimer = 0;
    }
    const pollable = (items || []).filter((it) => it && it.badgePath && it.proxyBase);
    if (!pollable.length) return;
    let slow = true;
    for (const it of pollable) {
      const st = _sidePluginBadges.get(it.id);
      if (!st || (!st.unchanged && !st.failed)) { slow = false; break; }
    }
    const delay = slow ? 45000 : 15000;
    _sidePluginBadgeTimer = setTimeout(() => {
      _sidePluginBadgeTimer = 0;
      if (document.hidden) {
        scheduleSidePluginBadgePoll(sidebarWebPlugins());
        return;
      }
      pollSidePluginBadges(sidebarWebPlugins());
    }, delay);
  }

  async function pollSidePluginBadges(items) {
    const pollable = (items || []).filter((it) => it && it.badgePath && it.proxyBase);
    if (!pollable.length) return;
    const lang = typeof curLang === "function" ? curLang() : "en";
    const fetcher = typeof uiSlots !== "undefined" ? uiSlots.fetchPluginJSON : null;
    if (!fetcher) return;
    await Promise.all(pollable.map(async (it) => {
      const url = it.proxyBase + it.badgePath.slice(1) + "?lang=" + encodeURIComponent(lang);
      const data = await fetcher(url, { headers: { "X-Collie-UI-Slot": "sidebar-badge" } });
      const prev = _sidePluginBadges.get(it.id);
      if (!data || typeof data !== "object") {
        // Clear stale badge on failure.
        _sidePluginBadges.set(it.id, { count: 0, subtitle: "", unchanged: false, failed: true });
        applySidePluginBadgeDOM(it.id, 0, "");
        return;
      }
      const rawCnt = typeof data.count === "number" ? data.count : (typeof data.badge_count === "number" ? data.badge_count : 0);
      const count = Number.isFinite(rawCnt) && rawCnt > 0 ? Math.floor(rawCnt) : 0;
      const rawSub = typeof data.subtitle === "string" ? data.subtitle : (typeof data.badge_subtitle === "string" ? data.badge_subtitle : "");
      const subtitle = rawSub.replace(/[\u0000-\u001f\u007f]/g, "").trim().slice(0, 48);
      const unchanged = !!(prev && !prev.failed && prev.count === count && prev.subtitle === subtitle);
      _sidePluginBadges.set(it.id, { count, subtitle, unchanged, failed: false });
      applySidePluginBadgeDOM(it.id, count, subtitle);
    }));
    scheduleSidePluginBadgePoll(sidebarWebPlugins());
  }

  function parsePluginEmbedRoute(rawId) {
    const raw = String(rawId || "").trim();
    if (!raw) return null;
    const slash = raw.indexOf("/");
    const id = (slash >= 0 ? raw.slice(0, slash) : raw).toLowerCase();
    if (!/^[a-z0-9][a-z0-9_-]{0,31}$/.test(id)) return null;
    let subpath = slash >= 0 ? raw.slice(slash + 1) : "";
    if (subpath) {
      if (subpath.length > 1024 || /[\u0000-\u0020\u007f\\]/.test(subpath)) return null;
      const pathPart = subpath.split(/[?#]/, 1)[0];
      if (/%5c/i.test(pathPart) || pathPart.split("/").includes("..")) return null;
      let decoded = pathPart;
      try { decoded = decodeURIComponent(pathPart); } catch { return null; }
      if (/[\u0000-\u0020\u007f\\]/.test(decoded) || decoded.split("/").includes("..")) return null;
    }
    return { id, subpath };
  }

  function currentThemeName() {
    return document.documentElement?.getAttribute?.("data-theme") || document.documentElement?.dataset?.theme || "light";
  }

  function postThemeToEmbedFrame() {
    if (!_activeEmbedFrame || !_activeEmbedFrame.contentWindow) return;
    try {
      _activeEmbedFrame.contentWindow.postMessage({
        type: "collie:theme",
        theme: currentThemeName(),
        lang: typeof curLang === "function" ? curLang() : "en",
      }, window.location.origin);
    } catch {}
  }

  function handlePluginEmbedMessage(ev) {
    if (!ev || ev.origin !== window.location.origin) return;
    if (!_activeEmbedFrame || !ev.source || ev.source !== _activeEmbedFrame.contentWindow) return;
    if (view !== "plugin") return;
    const msg = ev.data;
    if (!msg || typeof msg !== "object" || typeof msg.type !== "string") return;
    if (msg.type === "collie:theme") {
      postThemeToEmbedFrame();
      return;
    }
    if (msg.type === "collie:toast") {
      const text = typeof msg.message === "string" ? msg.message.replace(/[\u0000-\u001f\u007f]/g, "").trim().slice(0, 160) : "";
      if (text && typeof toast === "function") toast(text);
      return;
    }
    if (msg.type === "collie:navigate") {
      if (typeof msg.entry_id === "string" && /^e[0-9]{1,20}$/.test(msg.entry_id)) {
        pendingJumpEntry = msg.entry_id;
        location.hash = "#/collie";
        return;
      }
      if (typeof msg.pane_id === "string" && msg.pane_id.trim() && msg.pane_id.length <= 128 && !/[\u0000-\u0020\u007f/\\]/.test(msg.pane_id)) {
        location.hash = "#/p/" + encodeURIComponent(msg.pane_id.trim());
        return;
      }
      if (typeof msg.worker === "string" && msg.worker.trim() && msg.worker.length <= 128 && !/[\u0000-\u0020\u007f]/.test(msg.worker)) {
        pendingOpenWorker = { worker: msg.worker.trim(), paneId: typeof paneOf === "function" ? (paneOf(msg.worker.trim()) || "") : "" };
        location.hash = "#/collie";
      }
    }
  }

  function wirePluginEmbedBridge() {
    if (_pluginEmbedBridgeWired) return;
    _pluginEmbedBridgeWired = true;
    window.addEventListener("message", handlePluginEmbedMessage);
    window.addEventListener("collie:lang", postThemeToEmbedFrame);
    window.addEventListener("collie:theme", postThemeToEmbedFrame);
  }

  function openPluginEmbed(routeId) {
    wirePluginEmbedBridge();
    const wrap = $("#plg-embed-wrap");
    const titleEl = $("#plg-embed-title");
    const extEl = $("#plg-embed-ext");
    if (!wrap) return;
    const parsed = parsePluginEmbedRoute(routeId);
    const items = sidebarWebPlugins();
    const entry = parsed ? items.find((it) => it.id === parsed.id && it.display === "embed" && it.proxyBase) : null;
    if (!entry) {
      closePluginEmbed();
      if (titleEl) titleEl.textContent = parsed?.id || tx("side.pluginPages", "插件页面");
      if (extEl) extEl.hidden = true;
      const msg = document.createElement("div");
      msg.className = "plugin-embed-empty";
      msg.textContent = tx("plg.embedUnavailable", "插件页面不可用或未启用内嵌模式。");
      wrap.replaceChildren(msg);
      return;
    }
    const targetSrc = parsed.subpath ? (entry.proxyBase + parsed.subpath) : entry.href;
    if (titleEl) titleEl.textContent = entry.name;
    if (extEl) {
      extEl.href = targetSrc;
      extEl.hidden = false;
    }
    if (_activeEmbedFrame && _activeEmbedPluginId === entry.id && _activeEmbedSrc === targetSrc && wrap.contains(_activeEmbedFrame)) {
      postThemeToEmbedFrame();
      return;
    }
    const iframe = document.createElement("iframe");
    iframe.className = "plugin-embed-frame";
    iframe.setAttribute("sandbox", "allow-scripts allow-same-origin allow-forms");
    iframe.setAttribute("referrerpolicy", "same-origin");
    iframe.title = entry.name;
    iframe.src = targetSrc;
    iframe.addEventListener("load", postThemeToEmbedFrame);
    _activeEmbedFrame = iframe;
    _activeEmbedPluginId = entry.id;
    _activeEmbedSrc = targetSrc;
    wrap.replaceChildren(iframe);
  }

  function closePluginEmbed() {
    const wrap = $("#plg-embed-wrap");
    if (_activeEmbedFrame) {
      _activeEmbedFrame.remove?.();
      _activeEmbedFrame = null;
    }
    _activeEmbedPluginId = "";
    _activeEmbedSrc = "";
    if (wrap && typeof wrap.replaceChildren === "function") wrap.replaceChildren();
  }

  function renderSidePluginPages() {
    if (typeof messageActions !== "undefined") messageActions.configure(pluginsPayload);
    if (typeof uiSlots !== "undefined") uiSlots.configure(pluginsPayload);
    const sideBox = $("#side-plugins");
    const railBox = $("#rail-plugins");
    if (!sideBox && !railBox) return;
    wireSidePluginsContainers();
    const items = sidebarWebPlugins();
    const lang = window.CollieI18n?.getLang?.() || document.documentElement?.dataset?.lang || "";
    const mode = items.length === 0 ? "empty" : items.length <= 2 ? "inline" : "popover";
    const sig = `${lang}|${mode}|${items.map((x) => `${x.id}\0${x.name}\0${x.href}\0${x.icon}\0${x.kind}\0${x.display}\0${x.badgePath}\0${x.badgeCount ?? ""}\0${x.badgeSubtitle}`).join("\x1f")}`;
    if (sig === _sidePluginsSig) return;
    _sidePluginsSig = sig;
    if (mode === "empty") {
      if (_sidePluginBadgeTimer) { clearTimeout(_sidePluginBadgeTimer); _sidePluginBadgeTimer = 0; }
      if (sideBox) {
        if (!sideBox.hidden) sideBox.hidden = true;
        if (sideBox.innerHTML) sideBox.innerHTML = "";
        if (sideBox.dataset?.mode) delete sideBox.dataset.mode;
      }
      if (railBox) {
        if (!railBox.hidden) railBox.hidden = true;
        if (railBox.innerHTML) railBox.innerHTML = "";
        if (railBox.dataset?.mode) delete railBox.dataset.mode;
      }
      closeSidePluginsPop();
      return;
    }
    if (mode === "inline") {
      closeSidePluginsPop();
      const extSvg = sidePluginExtSVG();
      if (sideBox) {
        sideBox.hidden = false;
        if (sideBox.dataset) sideBox.dataset.mode = "inline";
        sideBox.innerHTML = items.map((it) => {
          const isEmbed = it.display === "embed";
          const linkHref = isEmbed ? `#/plugin/${encodeURIComponent(it.id)}` : it.href;
          const tip = isEmbed ? it.name : tx("side.pluginOpenTip", "新标签打开 {name}", { name: it.name });
          const targetAttr = isEmbed ? "" : ` target="_blank" rel="noopener noreferrer"`;
          const badge = sidePluginBadgeState(it);
          const badgeText = badge.count > 0 ? (badge.count > 99 ? "99+" : String(badge.count)) : "";
          const badgeHtml = `<span class="count-pill attn nav-plugin-badge" data-plugin-badge="${esc(it.id)}"${badgeText ? "" : " hidden"}>${esc(badgeText)}</span>`;
          const subHtml = `<span class="sub nav-plugin-sub" data-plugin-sub="${esc(it.id)}"${badge.subtitle ? "" : " hidden"}>${esc(badge.subtitle)}</span>`;
          const extHtml = isEmbed ? "" : `<span class="nav-plugin-ext" aria-hidden="true">${extSvg}</span>`;
          return `<a class="nav-item nav-plugin-link${isEmbed ? " is-embed" : ""}" href="${esc(linkHref)}"${targetAttr} data-side-plugin-id="${esc(it.id)}" data-side-plugin-display="${esc(it.display)}" title="${esc(tip)}" aria-label="${esc(tip)}"><span class="nav-ico-lite" aria-hidden="true">${pluginIconSVG(it.p, it.icon)}</span><span class="body"><span class="name">${esc(it.name)}</span>${subHtml}</span>${badgeHtml}${extHtml}</a>`;
        }).join("");
      }
      if (railBox) {
        railBox.hidden = false;
        if (railBox.dataset) railBox.dataset.mode = "inline";
        railBox.innerHTML = items.map((it) => {
          const isEmbed = it.display === "embed";
          const linkHref = isEmbed ? `#/plugin/${encodeURIComponent(it.id)}` : it.href;
          const tip = isEmbed ? it.name : tx("side.pluginOpenTip", "新标签打开 {name}", { name: it.name });
          const targetAttr = isEmbed ? "" : ` target="_blank" rel="noopener noreferrer"`;
          return `<a class="sr-btn sr-plugin-link${isEmbed ? " is-embed" : ""}" href="${esc(linkHref)}"${targetAttr} data-side-plugin-id="${esc(it.id)}" data-side-plugin-display="${esc(it.display)}" title="${esc(tip)}" aria-label="${esc(tip)}">${pluginIconSVG(it.p, it.icon)}</a>`;
        }).join("");
      }
      if (items.some((it) => it.badgePath)) pollSidePluginBadges(items);
      return;
    }
    const wasPopOpen = isSidePluginsPopOpen();
    const prevTriggerId = _sidePluginsPopTrigger?.id || "";
    const pagesLabel = tx("side.pluginPages", "插件页面");
    const pagesTitle = tx("side.pluginPagesTitle", "已启用的插件页面");
    const glyphSvg = sidePluginsGlyphSVG();
    const chevSvg = sidePluginChevSVG();
    if (sideBox) {
      sideBox.hidden = false;
      if (sideBox.dataset) sideBox.dataset.mode = "popover";
      sideBox.innerHTML = `<button type="button" class="nav-item nav-plugin-trigger" id="nav-plugins-btn" aria-haspopup="dialog" aria-controls="side-plugins-pop" aria-expanded="${wasPopOpen && prevTriggerId === "nav-plugins-btn" ? "true" : "false"}" title="${esc(pagesTitle)}"><span class="nav-ico-lite" aria-hidden="true">${glyphSvg}</span><span class="body"><span class="name">${esc(pagesLabel)}</span></span><span class="nav-plugin-chev" aria-hidden="true">${chevSvg}</span></button>`;
    }
    if (railBox) {
      railBox.hidden = false;
      if (railBox.dataset) railBox.dataset.mode = "popover";
      railBox.innerHTML = `<button type="button" class="sr-btn sr-plugin-trigger" id="rail-plugins-btn" aria-haspopup="dialog" aria-controls="side-plugins-pop" aria-expanded="${wasPopOpen && prevTriggerId === "rail-plugins-btn" ? "true" : "false"}" title="${esc(pagesLabel)}" aria-label="${esc(pagesLabel)}">${glyphSvg}</button>`;
    }
    if (wasPopOpen) {
      _sidePluginsPopTrigger = prevTriggerId ? $("#" + prevTriggerId) : null;
      renderSidePluginsPopBody(items);
      syncSidePluginsTriggerAria(true);
    }
  }
