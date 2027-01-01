  // ───────────────────────────── fullscreen image lightbox
  const lightbox = $("#lightbox");
  let lbTempUrl = "";
  const lbTabProtected = new Set();
  const supportsTopLayerExit = () => !!(window.CSS?.supports?.("overlay", "auto") && canTransitionDisplay());
  function collectNotebookImageGallery(clickedPath, listEl = $("#np-files-list")) {
    const targetPath = String(clickedPath || "").trim();
    const seen = new Set();
    const items = [];
    const addPath = (rawPath, alt = "") => {
      const p = String(rawPath || "").trim();
      if (!p || !IMG_EXT.test(p) || seen.has(p)) return;
      seen.add(p);
      items.push(alt ? { path: p, alt } : { path: p });
    };
    const domBtns = listEl?.querySelectorAll?.("[data-np-file]") || [];
    if (domBtns.length) {
      for (const btn of domBtns) {
        const p = btn.dataset?.npFile || btn.getAttribute?.("data-np-file") || "";
        const titleText = btn.querySelector?.(".np-file-title")?.textContent?.trim() || "";
        addPath(p, titleText);
      }
    } else if (Array.isArray(notebookData?.artifacts)) {
      for (const f of notebookData.artifacts) {
        if (!f?.path) continue;
        addPath(f.path, f.title || f.name || "");
      }
    }
    let index = targetPath ? items.findIndex((it) => it.path === targetPath) : -1;
    if (index < 0 && targetPath && IMG_EXT.test(targetPath)) {
      items.push({ path: targetPath });
      index = items.length - 1;
    }
    return { items, index: Math.max(0, index) };
  }
  function openLightbox(items, index = 0) { return runLazyViewerAction("openLightbox", [items, index], { guarded: true, channel: "lightbox" }); }
  function openLightboxFromTrigger(triggerEl, fallbackItem) { return runLazyViewerAction("openLightboxFromTrigger", [triggerEl, fallbackItem], { guarded: true, channel: "lightbox" }); }
  function openLightboxCompare(items, leftIdx = 0, rightIdx = 1, mode = "slider") { return runLazyViewerAction("openLightboxCompare", [items, leftIdx, rightIdx, mode], { guarded: true, channel: "lightbox" }); }
  function openLightboxCompareFromTrigger(triggerEl) { return runLazyViewerAction("openLightboxCompareFromTrigger", [triggerEl], { guarded: true, channel: "lightbox" }); }
  function closeLightbox() {
    cancelPendingLazyLightboxOpen();
    const apiObj = mountAppViewerIfRegistered();
    if (apiObj) return apiObj.closeLightbox();
  }
  function resolveClickedFileTarget(el, rawPath, rawRelAttr = "") {
    const inFv = !!el?.closest?.("#file-view");
    const inRv = view === "file" && !!el?.closest?.("#v-file");
    const basePath = inFv ? (fvCur?.path || fvCur?.reqPath || fvLastReqPath || "") : (inRv ? (rvCur?.path || rvCur?.reqPath || "") : "");
    const baseMachine = inFv ? (fvCur?.machine ?? fvLastMachine ?? "") : (inRv ? (rvCur?.machine || "") : undefined);
    const cwd = fileContextCwd(el), raw = String(rawPath || "").trim(), rawRel = String(rawRelAttr || "").trim();
    const out = (path, invalid = false, rel = rawRel) => ({ path, rawRelPath: rel, basePath, cwd, machine: baseMachine, inFv, inRv, invalid });
    const parsed = parseLocalLinkTarget(raw, { allowRelative: true, allowSpaces: true });
    if (!parsed) return out(raw, true);
    if (parsed.isAbs) {
      const norm = normalizeLocalPath(parsed.path, "");
      return norm ? out(norm) : out(raw, true);
    }
    const norm = basePath
      ? normalizeLocalPath(parsed.path, basePath)
      : (cwd && (cwd.startsWith("/") || cwd.startsWith("~/")) ? normalizeLocalPath(parsed.path, cwd + "/_") : null);
    if (!norm) return out(parsed.path, !!(basePath || parsed.path.split("/").includes("..")), rawRel || parsed.path);
    return out(norm, false, rawRel || parsed.path);
  }
  function buildFileOpenOrigin(el, resolved) {
    const extra = {};
    if (resolved.rawRelPath) extra.rawRelPath = resolved.rawRelPath;
    if (resolved.basePath) extra.basePath = resolved.basePath;
    if (resolved.cwd) extra.cwd = resolved.cwd;
    if (resolved.machine !== undefined) extra.machine = resolved.machine;
    if (resolved.invalid) extra.invalid = true;
    if (resolved.inFv) {
      return { ...extra, fromFileNav: true, preserveReturnStack: true };
    }
    if (el.closest?.("#notes-pane") && drawerShell().isNotesOpen()) {
      const ret = captureNotesReturnTo();
      drawerShell().clearNotesOverlay();
      return ret ? { ...extra, returnTo: ret } : (Object.keys(extra).length ? extra : undefined);
    }
    if (el.closest?.("#worker-drawer")) {
      const ret = captureWorkerReturnTo();
      return ret ? { ...extra, returnTo: ret } : { ...extra, preserveReturnStack: true };
    }
    return Object.keys(extra).length ? extra : undefined;
  }
  // Open Lightbox on the capture phase for inline thumbnail buttons so third-party
  // browser extensions calling stopPropagation()/preventDefault() on child <img>
  // nodes or ancestors during bubbling cannot swallow thumbnail clicks.
  document.addEventListener("click", (e) => {
    if (typeof e.button === "number" && e.button !== 0) return;
    const cmp = e.target?.closest?.(".gal-compare-btn[data-gal-compare]");
    if (cmp) {
      e.preventDefault();
      e.stopPropagation();
      openLightboxCompareFromTrigger(cmp);
      return;
    }
    const t = e.target?.closest?.(".thumb[data-img]");
    if (t) {
      e.preventDefault();
      openLightboxFromTrigger(t, { path: t.dataset.img, alt: t.dataset.imgAlt || "" });
      return;
    }
    const mb = e.target?.closest?.(".md-img-btn[data-img-url]");
    if (mb) {
      e.preventDefault();
      openLightboxFromTrigger(mb, { url: mb.dataset.imgUrl, alt: mb.dataset.imgAlt || "" });
      return;
    }
  }, true);
  document.addEventListener("click", (e) => {
    if (e.target?.closest?.(".thumb[data-img], .md-img-btn[data-img-url]")) return;
    const openResolvedFile = (el, resolved) => {
      if (view === "file") {
        if (resolved.invalid) toast(tx("file.invalidPath", "无效或越界的文件路径，无法打开。"), "attn");
        else location.hash = wideFileHash(resolved.path, rvCur?.machine || "");
      } else {
        openFile(resolved.path, buildFileOpenOrigin(el, resolved));
      }
    };
    const openBtn = !e.defaultPrevented ? e.target.closest("[data-open-file]") : null;
    if (openBtn) {
      e.preventDefault();
      const fp = openBtn.dataset.openFile || "";
      if (fp) openResolvedFile(openBtn, resolveClickedFileTarget(openBtn, fp, openBtn.dataset.rawPath || ""));
      return;
    }
    const a = e.target.closest("a.fpath");
    if (a) {
      const resolved = resolveClickedFileTarget(a, a.dataset.path || "", a.dataset.rawPath || "");
      const path = resolved.path;
      const modClick = e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0;
      if (!resolved.invalid && HTML_EXT.test(path)) {
        const ctxMachine = (view === "file" ? rvCur?.machine : (resolved.machine ?? fileContextMachine())) || "";
        const hub = hubOf(ctxMachine);
        if (modClick) {
          if (!hub && (!window.__collieDemo || window.__collieDemoHtmlUrl?.(path))) {
            a.href = htmlFileURL(path, ctxMachine);
            a.target = "_blank";
            a.rel = "noopener";
            return;
          }
          e.preventDefault();
          const win = window.open("", "_blank");
          if (win) { try { win.opener = null; } catch {} }
          openSandboxedHtmlRemote(path, win);
          return;
        }
        e.preventDefault();
        openResolvedFile(a, resolved);
        return;
      }
      e.preventDefault();
      if (!resolved.invalid && IMG_EXT.test(path)) {
        openLightboxFromTrigger(a, { path });
        return;
      }
      if (!resolved.invalid && modClick) {
        const ctxMachine = (view === "file" ? rvCur?.machine : (resolved.machine ?? fileContextMachine())) || "";
        const win = window.open(wideFileHash(path, ctxMachine), "_blank");
        if (win) { try { win.opener = null; } catch {} return; }
      }
      openResolvedFile(a, resolved);
      return;
    }
    const wideImg = e.target.closest(".rv-img img[data-wide-img]");
    if (wideImg) {
      e.preventDefault();
      openLightbox([{ path: wideImg.dataset.wideImg, alt: wideImg.getAttribute("alt") || "" }], 0);
      return;
    }
    const rawImg = e.target.closest(".msg img, .mem-body img, .fv-md img, .rv-md img");
    if (rawImg && !rawImg.closest(".thumb, .md-img-btn, .avatar, a[href], .ri-file-chip")) {
      const u = rawImg.currentSrc || rawImg.getAttribute("src") || "";
      if (u) {
        e.preventDefault();
        openLightboxFromTrigger(rawImg, { url: u, alt: rawImg.getAttribute("alt") || "" });
      }
    }
  });
  function parseSafeExternalUrl(rawUrl) {
    const raw = String(rawUrl || "").trim();
    if (!/^https?:\/\//i.test(raw)) return null;
    let parsed;
    try { parsed = new URL(raw, location.href); } catch { return null; }
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
    if (!parsed.hostname) return null;
    return parsed;
  }
  function isIOSWebKit() {
    try {
      const ua = navigator.userAgent || "";
      return /iPad|iPhone|iPod/.test(ua) || ((/Macintosh|MacIntel/i.test(ua) || navigator.platform === "MacIntel") && (navigator.maxTouchPoints || 0) > 1);
    } catch { return false; }
  }
  function isIOSCriOS() {
    try {
      return /CriOS\//i.test(typeof navigator !== "undefined" ? String(navigator.userAgent || "") : "");
    } catch { return false; }
  }
  function isIOSSafari() {
    try {
      const ua = typeof navigator !== "undefined" ? String(navigator.userAgent || "") : "";
      return isIOSWebKit() && !/CriOS\/|FxiOS\/|EdgiOS\//i.test(ua);
    } catch { return isIOSWebKit(); }
  }
  function openViaGestureAnchor(href, opts = null) {
    const host = document.body || document.documentElement;
    if (!host) return false;
    const sameWindow = !!opts?.sameWindow;
    const a = Object.assign(
      document.createElement("a"),
      sameWindow
        ? { href, target: "_self", rel: "noreferrer" }
        : { href, target: "_blank", rel: "noopener noreferrer" },
    );
    a.style.display = "none";
    host.appendChild(a);
    try { a.click(); return true; } catch { return false; } finally { a.remove(); }
  }
  var _pendingHandoff = null;
  function closePendingHandoff(opts = {}) {
    const cur = _pendingHandoff;
    if (!cur) return;
    _pendingHandoff = null;
    clearTimeout(cur.t1);
    clearTimeout(cur.t2);
    try { window.removeEventListener("focus", cur.onRet); } catch {}
    try { document.removeEventListener("visibilitychange", cur.onVis); } catch {}
    try { window.removeEventListener("pagehide", cur.onEnd); } catch {}
    if (cur.win) {
      try { if (!cur.win.closed) { if (opts.close !== false) cur.win.close(); else cur.win.opener = null; } } catch {}
    }
  }
  function trackHandoffWindow(win, opts = {}) {
    if (!win) return;
    closePendingHandoff({ close: true });
    const t0 = Date.now();
    const minMs = typeof opts.returnMinMs === "number" && Number.isFinite(opts.returnMinMs) ? Math.max(0, opts.returnMinMs) : 350;
    const bgMs = typeof opts.bgReclaimMs === "number" && Number.isFinite(opts.bgReclaimMs) ? Math.max(400, opts.bgReclaimMs) : 4000;
    const maxMs = typeof opts.maxLifeMs === "number" && Number.isFinite(opts.maxLifeMs) ? Math.max(bgMs + 1000, opts.maxLifeMs) : 60000;
    const rec = {
      win,
      onRet() { if (_pendingHandoff === rec && Date.now() - t0 >= minMs && document.visibilityState !== "hidden") closePendingHandoff({ close: true }); },
      onVis() { if (_pendingHandoff === rec && document.visibilityState === "visible" && Date.now() - t0 >= minMs) closePendingHandoff({ close: true }); },
      onEnd() { closePendingHandoff({ close: true }); },
      t1: setTimeout(() => {
        if (_pendingHandoff !== rec) return;
        try { if (win.closed) { closePendingHandoff({ close: false }); return; } } catch {}
        if (document.hidden || !(typeof document.hasFocus === "function" && document.hasFocus())) closePendingHandoff({ close: true });
      }, bgMs),
      t2: setTimeout(() => { if (_pendingHandoff === rec) closePendingHandoff({ close: false }); }, maxMs),
    };
    _pendingHandoff = rec;
    try { window.addEventListener("focus", rec.onRet); } catch {}
    try { document.addEventListener("visibilitychange", rec.onVis); } catch {}
    try { window.addEventListener("pagehide", rec.onEnd); } catch {}
  }
  function notifyExtLinkBlocked(href, opts) {
    if (opts) opts.blocked = true;
    if (!opts?.preserveClipboard) {
      Promise.resolve(copyText(href)).then((ok) => toast(ok ? tx("common.extLinkBlockedCopied") : tx("common.extLinkBlocked"), "attn"));
    }
    return true;
  }
  function openNativeAppUrl(rawUrl) {
    const safeHref = parseSafeSourceUrl(rawUrl);
    if (!safeHref || /^https?:\/\//i.test(safeHref)) return false;
    if (openViaGestureAnchor(safeHref, { sameWindow: true })) return true;
    try { window.location.href = safeHref; return true; } catch { return false; }
  }
  function openHandoffExternalUrl(rawUrl, opts = null) {
    if (isNativeAppSourceUrl(rawUrl)) return openNativeAppUrl(rawUrl);
    const parsed = parseSafeExternalUrl(rawUrl);
    if (!parsed) return false;
    const safariHandoff = typeof isIOSSafari === "function"
      ? isIOSSafari()
      : (isIOSWebKit() && !(typeof navigator !== "undefined" && /CriOS\/|FxiOS\/|EdgiOS\//i.test(String(navigator.userAgent || ""))));
    if (safariHandoff) return openViaGestureAnchor(parsed.href, { sameWindow: true });
    closePendingHandoff({ close: true });
    let win = null;
    const preferPopup = typeof opts?.preferPopup === "boolean" ? opts.preferPopup : !isStandaloneMode();
    if (preferPopup) try { win = window.open(parsed.href, "_blank", "popup,width=460,height=320"); } catch {}
    if (!win) try { win = window.open(parsed.href, "_blank"); } catch {}
    if (!win) return notifyExtLinkBlocked(parsed.href, opts);
    try { win.focus?.(); } catch {}
    trackHandoffWindow(win, opts || {});
    return true;
  }
  function openSafeExternalUrl(rawUrl, opts = null) {
    if (isNativeAppSourceUrl(rawUrl)) return openNativeAppUrl(rawUrl);
    const parsed = parseSafeExternalUrl(rawUrl);
    if (!parsed) return false;
    if (opts?.handoff) return openHandoffExternalUrl(parsed.href, opts);
    const standalone = isStandaloneMode();
    if (standalone && isIOSWebKit() && opts?.fromButton) return openViaGestureAnchor(parsed.href);
    let win = null;
    try { win = standalone ? window.open(parsed.href, "_blank") : window.open(parsed.href, "_blank", "noopener,noreferrer"); } catch {}
    if (win) {
      try { win.opener = null; } catch {}
      try { win.focus?.(); } catch {}
      return true;
    }
    return standalone ? notifyExtLinkBlocked(parsed.href, opts) : true;
  }
  function openExternalLinkInStandalone(a, ev) {
    if (!a || !ev || ev.defaultPrevented) return false;
    if (ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return false;
    if (!isStandaloneMode()) return false;
    if (a.hasAttribute?.("download") || a.getAttribute?.("aria-disabled") === "true") return false;
    if (a.id === "fv-wide" || a.id === "lb-open" || a.id === "lb-dl") return false;
    const rawHref = (a.getAttribute?.("href") || "").trim();
    const parsed = parseSafeExternalUrl(rawHref);
    if (!parsed) return false;
    if (parsed.origin === location.origin && a.getAttribute?.("target") !== "_blank") return false;
    if (hasNonEmptySelection()) return false;
    ev.preventDefault();
    return openSafeExternalUrl(parsed.href);
  }
  document.addEventListener("click", (e) => {
    const a = e.target?.closest?.("a[href]");
    if (!a) return;
    const rawHref = (a.getAttribute?.("href") || "").trim();
    if (a.dataset?.sourceNative === "1" || (a.classList?.contains?.("src-badge") && isNativeAppSourceUrl(rawHref))) {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      if (hasNonEmptySelection()) return;
      const safeNative = parseSafeSourceUrl(rawHref);
      if (!safeNative || /^https?:\/\//i.test(safeNative)) {
        e.preventDefault();
        return;
      }
      if (a.getAttribute?.("target") !== "_self") a.setAttribute?.("target", "_self");
      return;
    }
    if (a.dataset?.sourceHandoff === "1") {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      if (hasNonEmptySelection()) return;
      const parsed = parseSafeExternalUrl(rawHref);
      if (!parsed) return;
      if (isIOSSafari()) {
        if (a.getAttribute?.("target") === "_blank") a.removeAttribute?.("target");
        return;
      }
      e.preventDefault();
      openHandoffExternalUrl(parsed.href, { preferPopup: !isStandaloneMode() });
      return;
    }
    openExternalLinkInStandalone(a, e);
  });
