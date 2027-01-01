  // Inline image token thumbnails -> lightbox.
  const IMG_TOKEN = /\[image:(~\/\.collie\/images\/[0-9a-f]+\.(?:png|jpe?g|gif|webp|svg))\]\n?/gi;
  const thumbs = new Map();    // path -> object URL, kept so redraws don't refetch
  const thumbMeta = new Map(); // path -> { size, machine, path }
  const thumbDims = new Map(); // path -> { w, h } natural dimensions to keep 0px layout stability on redraws
  const decodedThumbs = new Set(); // path or URL already decoded -> zero fade delay on redraws
  const observedGalleries = new WeakSet();
  const pendingGalleryRelayout = new Set();
  let galleryRO = null, galleryRelayoutRAF = 0, cachedCollieGalleryW = 0, cachedCollieGalleryVW = 0;

  function galleryItemAspect(key, fw = 0, fh = 0) {
    const d = key ? thumbDims.get(key) : null;
    const w = d?.w > 0 ? d.w : fw, h = d?.h > 0 ? d.h : fh, raw = w > 0 && h > 0 ? w / h : 0;
    if (!(raw > 0) || !Number.isFinite(raw)) return { ar: 4 / 3, raw: 4 / 3, clamped: false, known: false };
    // >= 1/2.25 keeps 390x844 (0.462), 9:19.5 (0.461), 9:20 (0.450) 100% uncropped.
    const ar = Math.max(0.445, Math.min(3.2, raw));
    return { ar, raw, clamped: ar !== raw, known: true };
  }
  function estimateGalleryWidth(kind = "file") {
    const rawW = typeof vpWidth === "function" ? vpWidth() : (typeof window !== "undefined" ? (window.innerWidth || 0) : 0);
    const vw = rawW > 0 ? rawW : 1440;
    if (kind === "mine") return vw <= 760 ? Math.max(220, Math.min(340, Math.round(vw * 0.86))) : Math.min(560, Math.max(360, Math.round(vw * 0.42)));
    if (cachedCollieGalleryW >= 200 && cachedCollieGalleryW <= 740 && cachedCollieGalleryVW === vw) return cachedCollieGalleryW;
    if (vw <= 760) return Math.max(240, vw - 32);
    if (cachedCollieGalleryW >= 320 && cachedCollieGalleryW <= 740) return cachedCollieGalleryW;
    return Math.min(740, Math.max(480, Math.round(Math.min(880, Math.max(780, 480 + vw * 0.208333)) - 44)));
  }
  function layoutJustifiedRows(aspectItems, containerW) {
    const n = Array.isArray(aspectItems) ? aspectItems.length : 0;
    if (!n) return [];
    const gap = 6, cl = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
    const W = Math.max(180, Number(containerW) || 720);
    const ars = aspectItems.map((it) => {
      const r = typeof it === "number" ? it : (it?.ar > 0 ? it.ar : 4 / 3);
      return r > 0 && Number.isFinite(r) ? cl(r, 0.445, 3.2) : 4 / 3;
    });
    const tH = Math.round(cl(W * 0.295, 136, 216)), minH = Math.round(cl(W * 0.20, 96, 140));
    const maxFH = Math.round(cl(W * 0.65, 250, 340)), maxLH = Math.round(cl(W * 0.46, 228, 286));
    const minTW = Math.round(cl(W * 0.095, 58, 70)), maxK = W < 460 ? 3 : 4;
    const pref = [0], dp = new Array(n + 1).fill(Infinity), nxt = new Array(n).fill(n);
    for (let i = 0; i < n; i++) pref.push(pref[i] + ars[i]);
    dp[n] = 0;
    for (let i = n - 1; i >= 0; i--) {
      for (let j = i + 1, mj = Math.min(n, i + maxK); j <= mj; j++) {
        const k = j - i, last = j === n, sR = pref[j] - pref[i], gS = (k - 1) * gap;
        const hF = Math.max(1, W - gS) / sR;
        let mR = Infinity;
        for (let m = i; m < j; m++) if (ars[m] < mR) mR = ars[m];
        let c = 0;
        if (last && hF > maxLH) {
          const fill = Math.min(1, (maxLH * sR + gS) / W), wM = maxLH * mR;
          c = (1 - fill) ** 2 * (i ? 3.2 : 1.2) + (k === 1 && i ? 0.45 : 0);
          if (wM < minTW) c += 24 * ((minTW - wM) / minTW) ** 2 + 5;
        } else {
          const wM = hF * mR;
          c = Math.log(hF / tH) ** 2;
          if (hF < minH) c += 16 * Math.log(minH / hF) ** 2 + 2.5;
          else if (hF > maxFH) c += 16 * Math.log(hF / maxFH) ** 2 + 2.5;
          if (wM < minTW) c += 26 * ((minTW - wM) / minTW) ** 2 + 5.5;
        }
        if (k === 1 && n > 1 && ars[i] < 2.2 && W >= 480) c += 0.35;
        if (c + dp[j] < dp[i]) { dp[i] = c + dp[j]; nxt[i] = j; }
      }
    }
    const rows = [];
    for (let idx = 0, pS = 0, pC = 0; idx < n; ) {
      const j = nxt[idx], indices = [], cols = [];
      let sumR = 0;
      for (let m = idx; m < j; m++) { indices.push(m); sumR += ars[m]; cols.push(`${+(ars[m] * 10).toFixed(3)}fr`); }
      const gapSum = (indices.length - 1) * gap, hF = Math.max(1, W - gapSum) / sumR, last = j === n;
      let capH = last ? maxLH : maxFH;
      if (last && pC && hF > maxLH) capH = Math.min(maxLH, Math.max(tH, Math.round(pS / pC * 1.15)));
      if (!last) { pS += Math.min(capH, hF); pC++; }
      rows.push({ indices, sumR, gapSum, capH, gridCols: cols.join(" "), arStr: String(Number(sumR.toFixed(6))) });
      idx = j;
    }
    return rows;
  }
  function galRowStyleText(r) { return `grid-template-columns:${r.gridCols};--row-ar:${r.arStr};--row-gap:${r.gapSum}px;--row-max-h:${r.capH}px`; }
  function galLayoutSig(rows, aspects) {
    return rows.map((r) => `${r.indices.map((i) => `${i}:${Number(aspects[i].ar.toFixed(3))}${aspects[i].clamped ? "c" : ""}${aspects[i].known ? "" : "p"}`).join(",")}@${r.capH}`).join("|");
  }
  const ICON_COMPARE = `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="5" width="18" height="14" rx="2"/><path d="M12 3v18"/></svg>`;
  function galleryCompareBtnHtml() {
    const lbl = esc(tx("lb.compare", "对比"));
    const aria = esc(tx("lb.compareAria", "对比这组图片"));
    return `<button type="button" class="gal-compare-btn" data-gal-compare="1" title="${aria}" aria-label="${aria}">${ICON_COMPARE}<span>${lbl}</span></button>`;
  }
  function buildJustifiedRowsHtml(items, renderTileFn, kind = "file", rowTag = "div") {
    const aspects = items.map((it) => galleryItemAspect(it?.path || it?.url || ""));
    const W = estimateGalleryWidth(kind), rows = layoutJustifiedRows(aspects, W);
    const cmpBtn = items.length >= 2 ? galleryCompareBtnHtml() : "";
    const html = rows.map((r, ri) => `<${rowTag} class="gal-row" style="${galRowStyleText(r)}">${r.indices.map((i) => renderTileFn(items[i], i, aspects[i])).join("")}${ri === 0 ? cmpBtn : ""}</${rowTag}>`).join("");
    return { html, layoutSig: galLayoutSig(rows, aspects), width: Math.round(W) };
  }
  function galleryHostAndTiles(gal) {
    const isMine = !!gal?.classList?.contains?.("mine-media");
    const host = isMine ? (gal.querySelector?.(".thumbs") || null) : gal;
    const tileSel = isMine ? ".thumb" : ".gal-tile";
    const tiles = host?.querySelectorAll ? [...host.querySelectorAll(tileSel)] : [];
    return { isMine, host, tileSel, tiles };
  }
  function applyJustifiedRowsToDom(gal, info, aspects, rows, sig, W) {
    const { isMine, host, tileSel, tiles } = info;
    if (!host || tiles.length < 2) return false;
    const setRow = (el, r) => {
      el.setAttribute?.("style", galRowStyleText(r));
      if (!el.style) return;
      el.style.gridTemplateColumns = r.gridCols;
      el.style.setProperty?.("--row-ar", r.arStr);
      el.style.setProperty?.("--row-gap", `${r.gapSum}px`);
      el.style.setProperty?.("--row-max-h", `${r.capH}px`);
    };
    for (let i = 0; i < tiles.length; i++) {
      const btn = tiles[i], a = aspects[i];
      btn.style?.setProperty?.("--tile-ar", String(Number(a.ar.toFixed(6))));
      btn.classList?.toggle?.("is-clamped", !!a.clamped);
      if (a.known) btn.removeAttribute?.("data-ar-pending");
      else btn.setAttribute?.("data-ar-pending", "1");
    }
    const oldRows = [...(host.children || [])].filter((ch) => ch?.classList?.contains?.("gal-row"));
    const same = oldRows.length === rows.length && rows.every((r, idx) => {
      const cur = [...(oldRows[idx].querySelectorAll?.(tileSel) || [])];
      return cur.length === r.indices.length && cur.every((el, k) => el === tiles[r.indices[k]]);
    });
    if (same) {
      rows.forEach((r, idx) => setRow(oldRows[idx], r));
    } else if (typeof document !== "undefined" && typeof document.createElement === "function") {
      const firstHidden = !isMine ? (host.querySelector?.(".gal-hidden-item") || null) : null;
      const cmpBtn = host.querySelector?.(".gal-compare-btn") || null;
      const nextRows = rows.map((r) => {
        const el = document.createElement(isMine ? "span" : "div");
        el.className = "gal-row";
        setRow(el, r);
        for (const i of r.indices) el.appendChild(tiles[i]);
        return el;
      });
      if (cmpBtn && nextRows[0]) nextRows[0].appendChild(cmpBtn);
      for (const old of oldRows) old.remove?.();
      for (const el of nextRows) {
        if (firstHidden && firstHidden.parentElement === host) host.insertBefore(el, firstHidden);
        else host.appendChild(el);
      }
    }
    if (gal.dataset) { gal.dataset.galLayout = sig; if (W > 0) gal.dataset.galW = String(Math.round(W)); }
    return true;
  }
  function relayoutJustifiedGallery(gal, measuredW = 0) {
    if (!gal || gal.dataset?.justified !== "1") return false;
    const info = galleryHostAndTiles(gal);
    if (!info.host || info.tiles.length < 2) return false;
    const kind = gal.dataset?.galKind || (info.isMine ? "mine" : "file");
    const W = measuredW > 120 ? measuredW : ((info.host.clientWidth || 0) > 120 ? info.host.clientWidth : estimateGalleryWidth(kind));
    const aspects = info.tiles.map((b) => { const im = b.querySelector?.("img"); return galleryItemAspect(b.dataset?.img || b.dataset?.imgUrl || "", im?.naturalWidth || 0, im?.naturalHeight || 0); });
    const rows = layoutJustifiedRows(aspects, W), sig = galLayoutSig(rows, aspects);
    if (gal.dataset?.galLayout === sig) { if (gal.dataset && measuredW > 120) gal.dataset.galW = String(Math.round(W)); return false; }
    return applyJustifiedRowsToDom(gal, info, aspects, rows, sig, W);
  }
  function relayoutJustifiedGalleriesForImage(key, sourceImg = null) {
    if (!key) return;
    const gans = new Set();
    const srcGal = sourceImg?.closest?.('[data-justified="1"]');
    if (srcGal) gans.add(srcGal);
    if (typeof document !== "undefined" && typeof document.querySelectorAll === "function") {
      for (const gal of document.querySelectorAll('[data-justified="1"]')) {
        if (galleryHostAndTiles(gal).tiles.some((t) => (t.dataset?.img || t.dataset?.imgUrl || "") === key)) gans.add(gal);
      }
    }
    for (const gal of gans) withCollieStreamScrollAnchor(gal, () => relayoutJustifiedGallery(gal));
  }
  function flushGalleryRelayout() {
    galleryRelayoutRAF = 0;
    if (!pendingGalleryRelayout.size) return;
    const batch = [...pendingGalleryRelayout], updates = [];
    pendingGalleryRelayout.clear();
    for (const gal of batch) {
      if (!gal?.isConnected || gal.hidden || gal.dataset?.justified !== "1" || gal.closest?.(".is-layout-parked")) continue;
      const info = galleryHostAndTiles(gal), w = info.host?.clientWidth || 0;
      if (!(w > 120) || info.tiles.length < 2) continue;
      if (!info.isMine && gal.closest?.("#super-thread") && w >= 200 && w <= 740) {
        cachedCollieGalleryW = Math.round(w);
        const vw = typeof vpWidth === "function" ? vpWidth() : (typeof window !== "undefined" ? (window.innerWidth || 0) : 0);
        cachedCollieGalleryVW = vw > 0 ? vw : 0;
      }
      const prevW = Number(gal.dataset?.galW || 0);
      if (prevW > 0 && Math.abs(w - prevW) < 12 && !info.tiles.some((t) => t.hasAttribute?.("data-ar-pending"))) continue;
      const aspects = info.tiles.map((b) => { const im = b.querySelector?.("img"); return galleryItemAspect(b.dataset?.img || b.dataset?.imgUrl || "", im?.naturalWidth || 0, im?.naturalHeight || 0); });
      const rows = layoutJustifiedRows(aspects, w), sig = galLayoutSig(rows, aspects);
      if (sig === gal.dataset?.galLayout) { if (gal.dataset) gal.dataset.galW = String(Math.round(w)); continue; }
      updates.push({ gal, info, aspects, rows, sig, w });
    }
    if (!updates.length) return;
    const applyAll = () => {
      for (const u of updates) applyJustifiedRowsToDom(u.gal, u.info, u.aspects, u.rows, u.sig, u.w);
    };
    const superThread = $("#super-thread");
    if (superThread && updates.some((u) => u.gal.closest?.("#super-thread"))) {
      withCollieStreamScrollAnchor(superThread, applyAll);
    } else {
      applyAll();
    }
  }
  function observeJustifiedGallery(gal) {
    if (!gal || gal.dataset?.justified !== "1") return;
    const host = galleryHostAndTiles(gal).host;
    if (!host) return;
    if (!observedGalleries.has(host)) {
      observedGalleries.add(host);
      if (!galleryRO && typeof ResizeObserver === "function") {
        galleryRO = new ResizeObserver((entries) => {
          for (const e of entries) {
            const g = e.target?.dataset?.justified === "1" ? e.target : e.target?.closest?.('[data-justified="1"]');
            if (g) { pendingGalleryRelayout.add(g); if (!galleryRelayoutRAF && typeof requestAnimationFrame === "function") galleryRelayoutRAF = requestAnimationFrame(flushGalleryRelayout); }
          }
        });
      }
      galleryRO?.observe(host);
    }
    pendingGalleryRelayout.add(gal);
    if (!galleryRelayoutRAF && typeof requestAnimationFrame === "function") galleryRelayoutRAF = requestAnimationFrame(flushGalleryRelayout);
  }
  function ingestEntryFileMeta(entries) {
    if (!Array.isArray(entries)) return;
    for (const e of entries) {
      const list = e?.file_meta;
      if (!Array.isArray(list)) continue;
      for (const m of list) {
        const w = Number(m?.w), h = Number(m?.h);
        if (!m?.path || !(w > 0) || !(h > 0)) continue;
        const dim = { w, h };
        if (!thumbDims.has(m.path)) {
          thumbDims.set(m.path, dim);
          invalidateMdCacheForImage(m.path);
        }
        const norm = typeof normalizeLocalPath === "function" ? normalizeLocalPath(m.path, "") : "";
        if (norm && norm !== m.path && !thumbDims.has(norm)) {
          thumbDims.set(norm, dim);
          invalidateMdCacheForImage(norm);
        }
      }
    }
  }
  function syncThumbAspect(img, w, h) {
    if (!img || !(w > 0) || !(h > 0)) return;
    const btn = img.parentElement;
    if (!btn?.classList?.contains?.("thumb") && !btn?.classList?.contains?.("md-img-btn")) return;
    if (img.closest?.(".mine-media.is-grid-2, .mine-media.is-grid-3, .file-gallery:not(.is-1), .md-gallery:not(.is-1)")) return;
    if (!img.getAttribute?.("width")) {
      img.width = w;
      img.height = h;
      img.setAttribute?.("width", String(w));
      img.setAttribute?.("height", String(h));
    }
    if (btn.style && typeof btn.style.setProperty === "function") {
      btn.style.setProperty("--thumb-ar", String(Number((w / h).toFixed(6))));
      btn.style.setProperty("--thumb-nat-w", `${w}px`);
    }
  }
  function revealDecodedImg(img, key = "") {
    if (!img) return;
    const p = img.parentElement?.dataset?.img || img.parentElement?.dataset?.imgUrl || "";
    const nw = img.naturalWidth || 0, nh = img.naturalHeight || 0;
    const knownDim = p ? thumbDims.get(p) : null;
    const wasPending = !!img.parentElement?.hasAttribute?.("data-ar-pending");
    let gotNewDim = false;
    if (knownDim && knownDim.w > 0 && knownDim.h > 0) {
      syncThumbAspect(img, knownDim.w, knownDim.h);
    } else if (nw > 0 && nh > 0) {
      if (p) {
        thumbDims.set(p, { w: nw, h: nh });
        invalidateMdCacheForImage(p);
        gotNewDim = true;
      }
      syncThumbAspect(img, nw, nh);
    }
    if (p && (gotNewDim || wasPending)) relayoutJustifiedGalleriesForImage(p, img);
    if (key) decodedThumbs.add(key);
    img.classList?.remove("is-img-loading");
    if (img.closest?.("#super-thread")) compensateCollieAsyncAnchor(img);
  }
  function watchImgDecode(img, key = "") {
    if (!img) return;
    const done = () => revealDecodedImg(img, key);
    if (img.complete && img.naturalWidth > 0) { done(); return; }
    img.addEventListener?.("load", done, { once: true });
    img.addEventListener?.("error", done, { once: true });
    if (typeof img.decode === "function") {
      img.decode().then(done, done);
    }
  }
  function applyThumbSrc(img, src, key = "") {
    if (!img || !src) return;
    const k = key || src;
    const cached = decodedThumbs.has(k);
    if (!cached) img.classList?.add("is-img-loading");
    else img.classList?.remove("is-img-loading");
    img.src = src;
    if (!cached) watchImgDecode(img, k);
  }
  const thumbLRULimit = () => getViewportSnap().narrow ? 60 : 120;
  function touchThumbLRU(p) {
    if (!p || !thumbs.has(p)) return;
    const v = thumbs.get(p);
    thumbs.delete(p);
    thumbs.set(p, v);
  }
  function evictThumbsLRU() {
    const max = thumbLRULimit();
    let loadedCount = 0;
    for (const v of thumbs.values()) if (v) loadedCount++;
    if (loadedCount <= max) return;
    const lbOpenSrcs = new Set();
    if (lightbox?.open) {
      for (const id of ["#lb-img", "#lb-diff-left-img", "#lb-diff-right-img"]) {
        const s = $(id)?.getAttribute?.("src");
        if (s) lbOpenSrcs.add(s);
      }
    }
    const candidates = [];
    const candidatePaths = new Set();
    for (const [p, url] of thumbs.entries()) {
      if (!url) continue;
      if (lbOpenSrcs.has(url)) continue;
      if (lbTabProtected.has(url)) continue;
      candidates.push([p, url]);
      candidatePaths.add(p);
    }
    if (!candidates.length) return;

    // Single DOM collection pass for all eviction candidates.
    const btnsByPath = new Map();
    if (typeof document !== "undefined" && typeof document.querySelectorAll === "function") {
      for (const btn of document.querySelectorAll(".thumb[data-img]")) {
        const p = btn.dataset?.img;
        if (!p || !candidatePaths.has(p)) continue;
        let list = btnsByPath.get(p);
        if (!list) { list = []; btnsByPath.set(p, list); }
        list.push(btn);
      }
    }

    // Read phase: measure viewport visibility/positions before mutating any node.
    const vh = (typeof window !== "undefined" && window.innerHeight) || 900;
    const margin = 800;
    const toEvict = [];
    for (const [p, url] of candidates) {
      if (loadedCount - toEvict.length <= max) break;
      const btns = btnsByPath.get(p);
      let near = false;
      if (btns) {
        for (const btn of btns) {
          if (!btn.isConnected) continue;
          if (typeof btn.getBoundingClientRect !== "function") { near = true; break; }
          const r = btn.getBoundingClientRect();
          if ((r.width > 0 || r.height > 0) && r.bottom >= -margin && r.top <= vh + margin) {
            near = true;
            break;
          }
        }
      }
      if (!near) toEvict.push([p, url, btns]);
    }
    if (!toEvict.length) return;

    // Write phase: batch-clear src/attributes, re-observe, and revoke object URLs.
    for (const [p, url, btns] of toEvict) {
      thumbs.delete(p);
      decodedThumbs.delete(p);
      if (btns) {
        for (const btn of btns) {
          const el = btn.querySelector?.("img") || (btn.children ? [...btn.children].find((c) => c?.tagName === "IMG") : null);
          if (el && el.tagName === "IMG" && (el.parentElement == null || el.parentElement.dataset?.img === p)) {
            el.removeAttribute("src");
            if (el.dataset) delete el.dataset.asked;
            el.classList?.remove("is-img-loading");
            observeThumbImg(el);
          }
        }
      }
      invalidateMdCacheForImage(p);
      try { URL.revokeObjectURL(url); } catch {}
    }
  }
  const thumbImgAttrs = (p, extraCls = "") => {
    const src = thumbs.get(p);
    const dim = thumbDims.get(p);
    const clsParts = [];
    if (extraCls) clsParts.push(extraCls);
    if (src && !decodedThumbs.has(p)) clsParts.push("is-img-loading");
    const cls = clsParts.length ? ` class="${clsParts.join(" ")}"` : "";
    return cls + (src ? ` src="${src}"` : "") + (dim ? ` width="${dim.w}" height="${dim.h}"` : "");
  };
  function thumbSingleArAttr(p) {
    const dim = thumbDims.get(p);
    if (!dim || !(dim.w > 0) || !(dim.h > 0)) return "";
    return ` style="--thumb-ar:${Number((dim.w / dim.h).toFixed(6))};--thumb-nat-w:${dim.w}px"`;
  }
  function thumbBtn(p, opts) {
    return `<button type="button" class="thumb" data-img="${esc(p)}" aria-label="${esc(tx("file.viewImgTip", "", { name: p.split("/").pop() || tx("lb.image") }))}"${opts?.single === false ? "" : thumbSingleArAttr(p)}><img alt="" decoding="async" draggable="false"${thumbImgAttrs(p)}></button>`;
  }
  // Compact thumbnails / file chips for a 1px in-place comment threadlet.
  function renderInPlaceCommentMediaHtml(r) {
    if (!r?.text || typeof parseUserParts !== "function") return "";
    const parts = parseUserParts(r.text);
    if (!parts.hasAttachments) return "";
    const imgs = parts.imgs.slice(0, 6).map((p) => thumbBtn(p, { single: false })).join("");
    const others = [...parts.videos, ...parts.files].slice(0, 4).map((p) => {
      const name = String(p).split("/").pop() || String(p);
      return `<span class="ip-file" title="${esc(name)}"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg><span class="ip-file-nm">${esc(name)}</span></span>`;
    }).join("");
    if (!imgs && !others) return "";
    return `<div class="ip-media">${imgs ? `<span class="thumbs">${imgs}</span>` : ""}${others}</div>`;
  }
  var THUMB_RETRY_DELAYS = [500, 1200, 2500];
  var thumbRetryState = null;
  function clearThumbRetry(p) {
    if (!p || !thumbRetryState) return;
    const st = thumbRetryState.get(p);
    if (!st) return;
    if (st.timer) clearTimeout(st.timer);
    thumbRetryState.delete(p);
  }
  function isTransientThumbError(err) {
    if (!err || typeof err !== "object") return false;
    if (err.gatewayAuth || err.authRevoked) return false;
    if (err.hubUnreachable || err.transient) return true;
    const st = Number(err.status) || 0;
    if (st === 502 || st === 503 || st === 504 || st === 408 || st === 429) return true;
    if (!st && (err.name === "TypeError" || err instanceof TypeError)) return true;
    if (isRawHubUnreachableMessage(err.message)) return true;
    return false;
  }
  function findThumbImgsByPath(p) {
    if (!p || typeof document === "undefined" || typeof document.querySelectorAll !== "function") return [];
    const out = [];
    for (const btn of document.querySelectorAll(".thumb[data-img]")) {
      if (btn.dataset?.img !== p) continue;
      const el = btn.querySelector?.("img") || (btn.children ? [...btn.children].find((c) => c?.tagName === "IMG") : null);
      if (el) out.push(el);
    }
    return out;
  }
  function scheduleThumbRetry(p, fallbackImg = null) {
    if (!p) return false;
    if (!thumbRetryState) thumbRetryState = new Map();
    let st = thumbRetryState.get(p);
    if (!st) {
      st = { attempts: 0, timer: 0, waitingOnline: false };
      thumbRetryState.set(p, st);
    }
    if (st.timer) return true;
    if (st.attempts >= THUMB_RETRY_DELAYS.length) {
      st.waitingOnline = true;
      return false;
    }
    const delay = THUMB_RETRY_DELAYS[st.attempts++];
    st.waitingOnline = false;
    st.timer = setTimeout(() => {
      st.timer = 0;
      if (cachePreAuth || (typeof isLoginVisible === "function" && isLoginVisible())) {
        st.waitingOnline = true;
        return;
      }
      if (typeof document !== "undefined" && document.hidden) {
        st.waitingOnline = true;
        return;
      }
      if (thumbs.get(p)) {
        clearThumbRetry(p);
        return;
      }
      const imgs = findThumbImgsByPath(p);
      const target = imgs[0] || (fallbackImg && fallbackImg.isConnected !== false ? fallbackImg : null);
      if (!target) {
        clearThumbRetry(p);
        return;
      }
      for (const el of imgs) {
        el.parentElement?.classList?.remove("broken");
        if (el.dataset) el.dataset.asked = "1";
      }
      loadThumb(target);
    }, delay);
    return true;
  }
  function retryBrokenThumbs(reason = "") {
    void reason;
    if (cachePreAuth || (typeof isLoginVisible === "function" && isLoginVisible())) return 0;
    if (typeof document !== "undefined" && document.hidden) return 0;
    if (!thumbRetryState || !thumbRetryState.size) return 0;
    let retried = 0;
    for (const [p, st] of [...thumbRetryState.entries()]) {
      if (thumbs.get(p)) {
        clearThumbRetry(p);
        continue;
      }
      if (thumbs.has(p)) continue;
      if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
      st.attempts = 0;
      st.waitingOnline = false;
      const imgs = findThumbImgsByPath(p);
      if (!imgs.length) {
        thumbRetryState.delete(p);
        continue;
      }
      retried++;
      for (const el of imgs) {
        const btn = el.parentElement;
        btn?.classList?.remove("broken");
        if (el.dataset) delete el.dataset.asked;
        const target = btn?.classList?.contains("thumb") ? btn : el;
        observedThumbImgs.delete(target);
        observeThumbImg(el);
      }
    }
    return retried;
  }
  async function loadThumb(img) {
    if (cachePreAuth) return;
    const p = img?.parentElement?.dataset?.img;
    if (!p) return;
    if (thumbs.get(p)) {
      clearThumbRetry(p);
      touchThumbLRU(p);
      withCollieStreamScrollAnchor(img, () => {
        applyThumbSrc(img, thumbs.get(p), p);
        const dim = thumbDims.get(p);
        if (dim) syncThumbAspect(img, dim.w, dim.h);
      });
      return;
    }
    if (thumbs.has(p)) return; // on its way; it fills every copy when it lands
    thumbs.set(p, "");
    try {
      const f = await findFile(p, fileTries(null, p), "", { thumbW: thumbRequestWidth() });
      if (!f || f.kind !== "image") throw 0;
      const mime = (f.isThumb && f.thumbMime) ? f.thumbMime : imgMime(p);
      const u = URL.createObjectURL(new Blob([f.blob], { type: mime }));
      if (f.origW > 0 && f.origH > 0 && !thumbDims.has(p)) {
        thumbDims.set(p, { w: f.origW, h: f.origH });
      }
      thumbs.delete(p);
      thumbs.set(p, u);
      clearThumbRetry(p);
      clearFileGalleryImgFailed(p);
      thumbMeta.set(p, { size: f.size, machine: f.machine, path: f.path, isThumb: !!f.isThumb, origW: f.origW || 0, origH: f.origH || 0 });
      invalidateMdCacheForImage(p);
      withCollieStreamScrollAnchor($("#super-thread"), () => {
        let needsGalRelayout = false;
        for (const el of document.querySelectorAll(".thumb[data-img] img")) {
          if (el.parentElement.dataset.img === p) {
            applyThumbSrc(el, u, p);
            el.parentElement.classList.remove("broken");
            if (el.parentElement.hasAttribute?.("data-ar-pending") && thumbDims.has(p)) needsGalRelayout = true;
          }
        }
        if (needsGalRelayout) relayoutJustifiedGalleriesForImage(p);
      });
      evictThumbsLRU();
    } catch (err) {
      thumbs.delete(p);
      const transient = isTransientThumbError(err);
      if (transient && scheduleThumbRetry(p, img)) {
        return;
      }
      if (!transient) clearThumbRetry(p);
      const affected = new Set();
      if (img.parentElement) affected.add(img.parentElement);
      if (typeof document !== "undefined" && typeof document.querySelectorAll === "function") {
        for (const el of document.querySelectorAll(".thumb[data-img]")) {
          if (el.dataset?.img === p) affected.add(el);
        }
      }
      withCollieStreamScrollAnchor($("#super-thread"), () => {
        for (const btn of affected) {
          const innerImg = btn.querySelector?.("img");
          innerImg?.classList?.remove("is-img-loading");
          if (!transient && btn.classList?.contains("file-gal-tile")) degradeFileGalleryTile(btn);
          else btn.classList?.add("broken");
        }
      });
      if (collieInitialAnchor) applyInitialAnchor();
    }
  }
  // Under each Collie message, on hover (and persistently when clapped): clap (monochrome fine-line thumbs-up SVG, zero emoji), copy, quote, focus-thread (when no inline capsule), pin, and when it was said.
  const ICON_CLAP = `<svg class="clap-ico" viewBox="0 0 24 24" aria-hidden="true"><path class="clap-body" d="M15 5.88 14 10h5.83a2 2 0 0 1 1.92 2.56l-2.33 8A2 2 0 0 1 17.5 22H4a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2h2.76a2 2 0 0 0 1.79-1.11L12 2a3.13 3.13 0 0 1 3 3.88Z"/><path class="clap-seam" d="M7 10v12"/></svg>`;
  const ICON_COPY = `<svg class="ic-copy" viewBox="0 0 24 24" aria-hidden="true"><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/></svg>`;
  const ICON_COPY_OK = `<svg class="ic-ok" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 6 9 17l-5-5"/></svg>`;
  const ICON_DOWNVOTE = `<svg class="dv-ico" viewBox="0 0 24 24" aria-hidden="true"><path class="dv-body" d="M15 18.12 14 14h5.83a2 2 0 0 0 1.92-2.56l-2.33-8A2 2 0 0 0 17.5 2H4a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2.76a2 2 0 0 1 1.79 1.11L12 22a3.13 3.13 0 0 0 3-3.88Z"/><path class="dv-seam" d="M7 14V2"/></svg>`;
  const clapActBtn = (id, claps = 0, extraCls = "") => {
    const n = clampClaps(claps);
    const cls = `${extraCls ? extraCls + " " : ""}clap-btn${n > 0 ? " on" : ""}`;
    return `<button type="button" class="${cls}" data-clap="${esc(id)}" data-claps="${n}" title="${esc(clapTitle(n))}" aria-label="${esc(clapAriaLabel(n))}"><span class="clap-ico-wrap" aria-hidden="true">${ICON_CLAP}</span><span class="clap-n">${n > 0 ? n : ""}</span></button>`;
  };
  function downvoteActBtn(id, downvoted = false) {
    const on = !!downvoted;
    return `<button type="button" class="downvote-btn${on ? " on" : ""}" data-downvote="${esc(id)}" data-downvoted="${on ? "1" : "0"}" aria-pressed="${on}" title="${esc(downvoteTitle(on))}" aria-label="${esc(downvoteAriaLabel())}">${ICON_DOWNVOTE}</button>`;
  }
  function downvoteNoteBtn(id, show = false) {
    return `<button type="button" class="dv-note-btn" data-dv-note="${esc(id)}" title="${esc(tx("downvote.addNoteTitle"))}"${show ? "" : " hidden"}>${esc(tx("downvote.addNote"))}</button>`;
  }
  const pinActBtn = (id, on) => `<button type="button" class="pin-btn${on ? " on" : ""}" data-pin="${esc(id)}" aria-pressed="${!!on}" title="${esc(on ? tx("collie.unpin") : tx("collie.pin"))}" aria-label="${esc(tx("collie.pin"))}">${ICON_PIN}</button>`;
  // A deleted message may still be in an earlier page, a quoted reply or a
  // pending touch-scroll batch. Never spill it back into the new live window.
  // Non-deletion chat_revision bumps (e.g. topic rename / merge) keep the open
  // thread drawer alive and re-anchor to the surviving root_id when merged.
  var pendingTopicRenameAnchor = null;
  function reconcileChatDeletion(s) {
    pendingOlderCommit = null;
    stickyRenderedQuotes.clear();
    _lastRenderedSuperEntries = null;
    if (typeof clearTopicSliceLRU === "function") clearTopicSliceLRU();
    if (typeof tdRootFetchTried !== "undefined" && tdRootFetchTried?.clear) tdRootFetchTried.clear();
    const hasDeletes = Array.isArray(s.deleted_entries) && s.deleted_entries.length > 0;
    const contiguous = (sup.chat_revision || 0) + 1 === s.chat_revision && hasDeletes;
    const gone = new Set(s.deleted_entries || []);
    if (typeof committingChatDeleteIds !== "undefined" && committingChatDeleteIds?.size) {
      if (contiguous) {
        for (const id of gone) committingChatDeleteIds.delete(id);
      } else {
        committingChatDeleteIds.clear();
      }
    }
    if (!contiguous) {
      tdEntries = [];
      exitAnchorWindowToTail();
      olderMore = null;
    } else {
      const clean = entries => (entries || []).filter(e => !gone.has(e.id)).map(e =>
        gone.has(e.re?.entry) ? { ...e, re: null, in_place: false } : e);
      older = clean(older);
      tdEntries = clean(tdEntries);
      if (anchorWin) {
        anchorWin.entries = clean(anchorWin.entries);
        anchorWin.inPlaceEntries = clean(anchorWin.inPlaceEntries);
        if (!anchorWin.entries.length) exitAnchorWindowToTail();
      }
      invalidateEntryCaches();
    }
    const replySurvived = !!(replyTo && !gone.has(replyTo.entry) && Array.isArray(s.entries) && s.entries.some((e) => e && e.id === replyTo.entry));
    if (replyTo && (gone.has(replyTo.entry) || (!contiguous && !replySurvived))) {
      setReply(null);
    } else if (replyTo && !hasDeletes && typeof syncReplyDraftTopic === "function") {
      syncReplyDraftTopic(s);
    }
    const rawHint = typeof pendingTopicRenameAnchor !== "undefined" ? pendingTopicRenameAnchor : null;
    const renameHint = rawHint && (Date.now() - (rawHint.at || 0) < 15000) ? rawHint : null;
    if (rawHint && !renameHint && typeof pendingTopicRenameAnchor !== "undefined") {
      pendingTopicRenameAnchor = null;
    }
    if (typeof tsbRenameState !== "undefined" && tsbRenameState && typeof cancelStageTitleRename === "function") {
      const ren = tsbRenameState;
      const normKey = (v) => (typeof normalizeTopicKey === "function" ? normalizeTopicKey(v) : String(v || "").trim().toLowerCase());
      const renRoot = String(ren.rootId || "").trim();
      const renTk = normKey(ren.fromTopic || ren.topicKey || "");
      const groups = [...(Array.isArray(s.topics) ? s.topics : []), ...(Array.isArray(s.threads) ? s.threads : [])];
      const entries = Array.isArray(s.entries) ? s.entries : [];
      const pins = Array.isArray(s.pinned_topics) ? s.pinned_topics : [];
      const pinDisp = (p) => (typeof extractPinnedTopicDisplay === "function" ? extractPinnedTopicDisplay(p) : p);
      const rootGone = !!(hasDeletes && renRoot && gone.has(renRoot));
      const rootSurvived = !!(renRoot && !rootGone && (
        groups.some((g) => g && (!g.closed || ren.isActiveTarget) && (g.root_id === renRoot || (Array.isArray(g.entry_ids) && g.entry_ids.includes(renRoot))))
        || entries.some((e) => e && e.id === renRoot && !gone.has(e.id))
      ));
      const workers = [...(Array.isArray(s.workers) ? s.workers : []), ...(Array.isArray(s.ended_worker_index) ? s.ended_worker_index : [])];
      const topicSurvived = !!(renTk && (
        groups.some((g) => g && (!g.closed || ren.isActiveTarget) && normKey(g.topic || "") === renTk)
        || entries.some((e) => e && !gone.has(e.id) && normKey(e.topic || "") === renTk)
        || pins.some((p) => normKey(pinDisp(p) || "") === renTk)
        || workers.some((w) => w && (!w.thread || w.thread === "chat:main") && normKey(w.topic || "") === renTk)
      ));
      const survived = renTk ? (topicSurvived && !rootGone) : rootSurvived;
      if (rootGone || (hasDeletes && (!contiguous || !survived)) || (!hasDeletes && !survived)) {
        cancelStageTitleRename();
      }
    }
    if (hasDeletes && typeof getLastUnpinnedTopicRoot === "function") {
      const recentRoot = getLastUnpinnedTopicRoot();
      if (recentRoot && (!contiguous || gone.has(recentRoot)) && typeof clearLastUnpinnedTopicIfMatch === "function") {
        clearLastUnpinnedTopicIfMatch({ rootId: recentRoot });
      }
    }
    if (activeThreadRoot) {
      if (hasDeletes) {
        if (!contiguous || gone.has(activeThreadRoot)) {
          closeThreadDrawer({ dismissAll: true });
        } else if (typeof _threadTopicDetail !== "undefined" && _threadTopicDetail?.topic && _threadTopicDetail.revision === (sup.chat_revision || 0)) {
          const prevT = _threadTopicDetail.topic;
          const prevIds = Array.isArray(prevT.entry_ids) ? prevT.entry_ids : [];
          const nextIds = prevIds.filter((id) => !gone.has(id));
          if (prevIds.length && !nextIds.length) {
            closeThreadDrawer({ dismissAll: true });
          } else {
            const removed = prevIds.length - nextIds.length;
            let nextTopic = prevT;
            if (removed > 0 || gone.has(prevT.latest_id)) {
              const cleanObj = (o) => {
                if (!o || typeof o !== "object") return o;
                const out = {};
                for (const [k, v] of Object.entries(o)) if (!gone.has(k) && !gone.has(v)) out[k] = v;
                return out;
              };
              const sGroups = [...(Array.isArray(s.topics) ? s.topics : []), ...(Array.isArray(s.threads) ? s.threads : [])];
              const liveMatch = sGroups.find((g) => g && (g.root_id === prevT.root_id || (prevT.topic && g.topic && g.topic.toLowerCase() === prevT.topic.toLowerCase())));
              const nextLatest = !gone.has(prevT.latest_id) ? prevT.latest_id : (liveMatch?.latest_id || nextIds.at(-1) || prevT.root_id);
              const nextTotal = typeof prevT.total_count === "number" ? Math.max(nextIds.length, prevT.total_count - removed) : prevT.total_count;
              nextTopic = {
                ...prevT,
                entry_ids: nextIds,
                latest_id: nextLatest,
                parent_ids: cleanObj(prevT.parent_ids),
                worker_reports: cleanObj(prevT.worker_reports),
                ...(typeof nextTotal === "number" ? { total_count: nextTotal, reply_count: Math.max(0, nextTotal - 1) } : {}),
              };
              if (typeof activeThreadAnchor !== "undefined" && gone.has(activeThreadAnchor)) activeThreadAnchor = nextLatest || activeThreadRoot;
            }
            _threadTopicDetail = { ..._threadTopicDetail, revision: s.chat_revision || 0, topic: nextTopic };
            if (typeof _topicInfoCache !== "undefined") _topicInfoCache = null;
          }
        }
      } else {
        const groups = [...(Array.isArray(s.topics) ? s.topics : []), ...(Array.isArray(s.threads) ? s.threads : [])];
        const normKey = (v) => (typeof normalizeTopicKey === "function" ? normalizeTopicKey(v) : String(v || "").trim().toLowerCase());
        const curAnchor = typeof activeThreadAnchor !== "undefined" ? activeThreadAnchor : "";
        const hintMatchesActive = !!(renameHint && (
          !renameHint.oldRootId ||
          renameHint.oldRootId === activeThreadRoot ||
          renameHint.oldRootId === curAnchor ||
          (renameHint.newRootId && renameHint.newRootId === activeThreadRoot)
        ));
        const activeRenameHint = hintMatchesActive ? renameHint : null;
        const hintRoot = activeRenameHint?.newRootId || "";
        const hintTopicKey = activeRenameHint?.to ? normKey(activeRenameHint.to) : "";
        let nextRoot = "";
        if (hintRoot) {
          const hit = groups.find((g) => g && g.root_id === hintRoot);
          if (hit?.root_id) nextRoot = hit.root_id;
        }
        if (!nextRoot && hintTopicKey) {
          const hit = groups.find((g) => g && normKey(g.topic || "") === hintTopicKey);
          if (hit?.root_id) nextRoot = hit.root_id;
        }
        if (!nextRoot && activeThreadRoot) {
          const hit = groups.find((g) => g && (g.root_id === activeThreadRoot || (Array.isArray(g.entry_ids) && g.entry_ids.includes(activeThreadRoot))));
          if (hit?.root_id) nextRoot = hit.root_id;
        }
        if (!nextRoot && curAnchor) {
          const hit = groups.find((g) => g && (g.root_id === curAnchor || (Array.isArray(g.entry_ids) && g.entry_ids.includes(curAnchor))));
          if (hit?.root_id) nextRoot = hit.root_id;
        }
        const isSyntheticWorkerTopic = /^topic:/i.test(activeThreadRoot || "");
        const curTopicName = (typeof _topicFilterFallbackTopic === "string" && _topicFilterFallbackTopic)
          || (typeof _threadTopicDetail !== "undefined" && _threadTopicDetail?.topic?.topic)
          || (isSyntheticWorkerTopic ? activeThreadRoot.slice(6) : "");
        const curTopicKey = normKey(curTopicName);
        if (!nextRoot && curTopicKey) {
          const hit = groups.find((g) => g && normKey(g.topic || "") === curTopicKey);
          if (hit?.root_id) nextRoot = hit.root_id;
        }
        if (!nextRoot && Array.isArray(s.entries) && s.entries.some((e) => e && e.id === activeThreadRoot)) {
          nextRoot = activeThreadRoot;
        }
        if (nextRoot) {
          if (activeRenameHint && typeof pendingTopicRenameAnchor !== "undefined") pendingTopicRenameAnchor = null;
          if (typeof reconcileThreadDrawerAfterTopicRevision === "function") {
            reconcileThreadDrawerAfterTopicRevision(nextRoot, "", s.chat_revision || 0);
          } else {
            activeThreadRoot = nextRoot;
          }
        } else if (activeRenameHint && (activeRenameHint.newRootId || activeRenameHint.to)) {
          const reloadTopic = activeRenameHint.to || "";
          const reloadRoot = activeRenameHint.newRootId || activeThreadRoot;
          if (typeof pendingTopicRenameAnchor !== "undefined") pendingTopicRenameAnchor = null;
          if (typeof reconcileThreadDrawerAfterTopicRevision === "function") {
            reconcileThreadDrawerAfterTopicRevision(reloadRoot, reloadTopic, s.chat_revision || 0);
          } else {
            activeThreadRoot = reloadRoot;
          }
        } else if (isSyntheticWorkerTopic && curTopicName) {
          if (typeof reconcileThreadDrawerAfterTopicRevision === "function") {
            reconcileThreadDrawerAfterTopicRevision(activeThreadRoot, curTopicName, s.chat_revision || 0);
          }
        } else {
          closeThreadDrawer({ dismissAll: true });
        }
      }
    } else if (rawHint && typeof pendingTopicRenameAnchor !== "undefined") {
      pendingTopicRenameAnchor = null;
    }
    if (typeof closeMsgMoreMenu === "function") closeMsgMoreMenu();
    closeSuperSearchFn?.(false);
    hideSearchPanel();
    searchQuery = "";
    searchHits = [];
    searchFlat = [];
    $("#super-search-list")?.replaceChildren();
  }
  function canDeleteChatEntry(e) {
    return !!(e && !globalThis.__collieDemo && /^e\d+$/.test(e.id || "") && (!e.thread || e.thread === "chat:main"));
  }
  const ICON_TRASH = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 10v7m4-7v7"/></svg>`;
  const ICON_MORE_DOTS = `<svg class="ic-more" viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1.6"/><circle cx="12" cy="12" r="1.6"/><circle cx="19" cy="12" r="1.6"/></svg>`;
  function msgMoreActBtn(e, isMine = false) {
    if (!e?.id || (isMine && !canDeleteChatEntry(e))) return "";
    const l = esc(tx("common.more"));
    return `<button type="button" class="msg-more-btn" data-msg-more="${esc(e.id)}" data-msg-role="${isMine ? "user" : "collie"}" aria-haspopup="menu" aria-expanded="false" aria-controls="msg-more-menu" title="${l}" aria-label="${l}">${ICON_MORE_DOTS}</button>`;
  }
  function chatDeleteError(err) {
    switch (err.status) {
      case 404: return tx("collie.deleteMissing", "消息不存在或不属于主对话");
      case 409: return tx("collie.deleteChanged", "本轮消息已变化，请重新确认");
      case 500: return tx("collie.deleteFailed", "删除失败，请重试");
      default: return err.message;
    }
  }
  async function confirmChatDelete(id) {
    if (document.querySelector(".chat-delete")) return;
    const dialog = document.createElement("dialog");
    dialog.className = "chat-delete";
    dialog.setAttribute("aria-labelledby", "chat-delete-title");
    dialog.innerHTML = `<h2 id="chat-delete-title">${esc(tx("collie.deleteTitle"))}</h2>
      <label><input type="radio" name="scope" value="message" checked> ${esc(tx("collie.deleteMessage"))}</label>
      <label hidden><input type="radio" name="scope" value="turn"> <span></span></label>
      <ul></ul><p>${esc(tx("collie.deleteNote"))}</p>
      <footer><button type="button" autofocus>${esc(tx("common.cancel"))}</button>
      <button type="button" class="confirm" disabled>${esc(tx("collie.deleteConfirm"))}</button></footer>`;
    dialog.addEventListener("close", () => dialog.remove(), { once: true });
    dialog.querySelector("footer button").onclick = () => dialog.close();
    document.body.append(dialog);
    dialog.showModal();
    const confirm = dialog.querySelector(".confirm");
    const turn = dialog.querySelector('[value="turn"]');
    const list = dialog.querySelector("ul");
    const remove = body => api("/api/chat/delete", { body });
    try {
      const { ids, items, queued_ids } = await remove({ id, scope: "preview" });
      if (!dialog.open) return;
      const queuedSet = new Set(Array.isArray(queued_ids) ? queued_ids : []);
      if (ids.length > 1) {
        turn.parentElement.hidden = false;
        turn.nextElementSibling.textContent = tx("collie.deleteTurn", "", { n: ids.length });
      }
      const preview = () => {
        list.replaceChildren();
        for (const item of items) {
          if (!turn.checked && item.id !== id) continue;
          const li = document.createElement("li");
          const who = item.role === "user" ? tx("common.you", "你") : item.role === "event" ? tx("collie.taskCard", "任务动态") : identityDisplayName();
          li.textContent = who + " · " + (item.text || item.id);
          list.append(li);
        }
      };
      dialog.onchange = preview;
      preview();
      confirm.disabled = false;
      confirm.onclick = async () => {
        const scope = turn.checked ? "turn" : "message";
        const targetIds = turn.checked ? ids.slice() : [id];
        const hasQueued = targetIds.some((eid) => queuedSet.has(eid) || sup.msg_states?.[eid]?.state === "queued");
        if (hasQueued) {
          for (const control of dialog.querySelectorAll("button, input")) control.disabled = true;
          dialog.oncancel = ev => ev.preventDefault();
          try {
            await remove({ id, scope: "hold", ids: targetIds });
          } catch (err) {
            dialog.close();
            toast(chatDeleteError(err), "attn");
            return;
          }
        }
        dialog.close();
        schedulePendingChatDelete({ id, scope, ids: targetIds, held: hasQueued });
      };
    } catch (err) {
      if (dialog.open) { dialog.close(); toast(chatDeleteError(err), "attn"); }
    }
  }
  const CHAT_DELETE_UNDO_MS = 5000;
  let chatDeleteUndoToken = 0;
  function findChatEntryRowEl(id) {
    const box = $("#super-thread");
    if (!box || !id || typeof box.querySelector !== "function") return null;
    const eid = typeof CSS !== "undefined" && typeof CSS.escape === "function" ? CSS.escape(id) : String(id).replace(/"/g, '\\"');
    const el = box.querySelector(`.msg[data-id="${eid}"], .event[data-id="${eid}"]`);
    if (!el) return null;
    return el.closest?.(".say, .mine") || el;
  }
  function captureChatDeleteFoldStates(ids) {
    const snap = new Map();
    if (!Array.isArray(ids) || !ids.length) return snap;
    for (const id of ids) {
      const row = findChatEntryRowEl(id);
      if (!row || typeof row.querySelectorAll !== "function") continue;
      const detailsOpen = [...row.querySelectorAll("details")].map((d) => !!d.open);
      const codeCollapsed = [...row.querySelectorAll(".md-code[data-foldable]")].map((b) => !!b.classList?.contains("is-collapsed"));
      if (detailsOpen.length || codeCollapsed.length) {
        snap.set(id, { detailsOpen, codeCollapsed });
      }
    }
    return snap;
  }
  function restoreChatDeleteFoldStates(snap) {
    if (!snap || !snap.size) return;
    for (const [id, st] of snap.entries()) {
      const row = findChatEntryRowEl(id);
      if (!row || typeof row.querySelectorAll !== "function") continue;
      if (st.detailsOpen?.length) {
        const details = [...row.querySelectorAll("details")];
        for (let i = 0; i < details.length && i < st.detailsOpen.length; i++) {
          details[i].open = !!st.detailsOpen[i];
          if (st.detailsOpen[i]) details[i].setAttribute?.("open", "");
          else details[i].removeAttribute?.("open");
        }
      }
      if (st.codeCollapsed?.length) {
        const blocks = [...row.querySelectorAll(".md-code[data-foldable]")];
        for (let i = 0; i < blocks.length && i < st.codeCollapsed.length; i++) {
          const wantExpanded = !st.codeCollapsed[i];
          if (typeof setCodeBlockExpanded === "function") setCodeBlockExpanded(blocks[i], wantExpanded, false);
          else blocks[i].classList?.toggle("is-collapsed", !wantExpanded);
        }
      }
    }
  }
  function renderChatUndoBar() {
    const bar = $("#chat-undo-bar");
    const msg = $("#chat-undo-msg");
    const btn = $("#chat-undo-btn");
    if (!bar) return;
    const item = pendingChatDelete;
    if (!item) {
      bar.classList?.remove("is-open");
      bar.setAttribute?.("aria-hidden", "true");
      if (btn) btn.tabIndex = -1;
      return;
    }
    const secs = Math.max(1, Math.ceil((item.deadline - Date.now()) / 1000));
    const n = item.ids.length;
    if (msg) {
      msg.textContent = n > 1
        ? tx("collie.deleteUndoCount", "", { n, s: secs })
        : tx("collie.deleteUndoSingle", "", { s: secs });
    }
    if (btn) {
      btn.textContent = tx("collie.deleteUndo");
      btn.tabIndex = 0;
    }
    bar.setAttribute?.("aria-hidden", "false");
    bar.classList?.add("is-open");
  }
  function hideChatUndoBar() {
    const bar = $("#chat-undo-bar");
    const btn = $("#chat-undo-btn");
    if (!bar) return;
    bar.classList?.remove("is-open");
    bar.setAttribute?.("aria-hidden", "true");
    if (btn) btn.tabIndex = -1;
  }
  function rerenderAfterPendingChatDelete(foldSnap = null) {
    invalidateEntryCaches();
    _lastRenderedSuperEntries = null;
    renderSuper({ force: true, noEnterAnim: true });
    renderPendingBar();
    if (typeof renderPinsUI === "function") renderPinsUI();
    if (foldSnap) restoreChatDeleteFoldStates(foldSnap);
  }
  function chatDeletePayload(item) {
    return item.scope === "turn"
      ? { id: item.id, scope: "turn", ids: item.ids }
      : { id: item.id, scope: "message" };
  }
  function schedulePendingChatDelete({ id, scope, ids, held = false }) {
    if (pendingChatDelete) {
      void flushPendingChatDelete({ immediate: true });
    }
    const cleanIds = Array.isArray(ids) && ids.length ? ids.slice() : [id];
    const idSet = new Set(cleanIds);
    const foldSnap = captureChatDeleteFoldStates(cleanIds);
    for (const eid of cleanIds) markSuperAnimatedKey(eid);
    let prevReplyTo = null;
    if (replyTo && idSet.has(replyTo.entry)) {
      prevReplyTo = { ...replyTo };
      setReply(null);
    }
    const token = ++chatDeleteUndoToken;
    const item = {
      token,
      id,
      scope: scope === "turn" ? "turn" : "message",
      ids: cleanIds,
      idSet,
      held: !!held,
      prevReplyTo,
      foldSnap,
      deadline: Date.now() + CHAT_DELETE_UNDO_MS,
      timer: 0,
      tickTimer: 0,
      committed: false,
    };
    pendingChatDelete = item;
    item.timer = setTimeout(() => {
      void flushPendingChatDelete({ token });
    }, CHAT_DELETE_UNDO_MS);
    item.tickTimer = setInterval(() => {
      if (pendingChatDelete !== item) {
        clearInterval(item.tickTimer);
        return;
      }
      renderChatUndoBar();
    }, 500);
    rerenderAfterPendingChatDelete();
    renderChatUndoBar();
    return item;
  }
  function restoreReplySnapshot(prev) {
    if (!prev?.entry || replyTo) return;
    const hit = findChatEntryById(prev.entry) || {
      id: prev.entry,
      role: prev.who === tx("common.you", "你") ? "user" : "collie",
      text: prev.text || "",
    };
    setReply(hit, {
      focus: false,
      mode: prev.mode,
      ...(prev.excerpt ? { excerptText: prev.text } : {}),
      ...(prev.topic ? { topic: prev.topic } : {}),
    });
  }
  function undoPendingChatDelete() {
    const item = pendingChatDelete;
    if (!item || item.committed) return false;
    clearTimeout(item.timer);
    clearInterval(item.tickTimer);
    pendingChatDelete = null;
    hideChatUndoBar();
    if (item.held) {
      api("/api/chat/delete", { body: { id: item.id, scope: "release", ids: item.ids } }).catch(() => {});
    }
    restoreReplySnapshot(item.prevReplyTo);
    rerenderAfterPendingChatDelete(item.foldSnap);
    return true;
  }
  async function commitChatDeleteItem(item, { keepalive = false } = {}) {
    if (!item || item.committed) return;
    item.committed = true;
    const payload = chatDeletePayload(item);
    if (keepalive) {
      if (typeof fetch === "function") {
        try {
          const r = routeReq("/api/chat/delete", payload);
          const headers = { "Content-Type": "application/json" };
          if (r.hub) headers.Authorization = "Bearer " + r.hub.token;
          fetch(r.url, {
            method: "POST",
            headers,
            body: r.body,
            credentials: r.hub ? "omit" : "same-origin",
            keepalive: true,
          }).catch(() => {});
        } catch {}
      }
      return;
    }
    for (const eid of item.ids) committingChatDeleteIds.add(eid);
    try {
      await api("/api/chat/delete", { body: payload });
      let refreshed = false;
      try {
        applyLiveSuper(await api("/api/super"));
        refreshed = true;
      } catch {}
      if (refreshed) {
        for (const eid of item.ids) committingChatDeleteIds.delete(eid);
      } else {
        setTimeout(() => {
          let changed = false;
          for (const eid of item.ids) {
            if (committingChatDeleteIds.delete(eid)) changed = true;
          }
          if (changed) rerenderAfterPendingChatDelete();
        }, 4000);
      }
    } catch (err) {
      for (const eid of item.ids) committingChatDeleteIds.delete(eid);
      if (err?.status === 404) {
        try { applyLiveSuper(await api("/api/super")); } catch {}
        return;
      }
      if (item.held) {
        api("/api/chat/delete", { body: { id: item.id, scope: "release", ids: item.ids } }).catch(() => {});
      }
      restoreReplySnapshot(item.prevReplyTo);
      rerenderAfterPendingChatDelete(item.foldSnap);
      toast(chatDeleteError(err), "attn");
    }
  }
  function flushPendingChatDelete(opts = {}) {
    const item = pendingChatDelete;
    if (!item) return null;
    if (opts.token && item.token !== opts.token) return null;
    clearTimeout(item.timer);
    clearInterval(item.tickTimer);
    pendingChatDelete = null;
    hideChatUndoBar();
    return commitChatDeleteItem(item, { keepalive: !!opts.keepalive });
  }
  // Clean integer-grid hollow rounded speech-bubble line icon (same 24 viewBox / stroke as sibling icons).
  const ICON_COMMENT = `<svg class="ic-comment" viewBox="0 0 24 24" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/></svg>`;
  // Clean integer-grid bent reply arrow line icon for self-message quote-reply actions (↩ style).
  const ICON_REPLY = `<svg class="ic-reply" viewBox="0 0 24 24" aria-hidden="true"><polyline points="9 14 4 9 9 4"/><path d="M20 20v-7a4 4 0 0 0-4-4H4"/></svg>`;
  const canUseInlineComment = (_id, cmt, isMine = false) => {
    if (isMine || !cmt) return false;
    if (typeof narrow === "function" && narrow()) return false;
    return true;
  };
  // Unify every Collie card across desktop and mobile (historical, bottom-most,
  // topic view, and pending/settled --opt cards) on the hollow comment bubble;
  // inline-box state (aria-expanded, active/draft styling, "评论" vs "回复")
  // still reflects whether clicking expands an inline input or quotes in the composer.
  const commentActBtn = (id, cmt = null, isMine = false) => {
    const canInline = canUseInlineComment(id, cmt, isMine);
    const useCommentIcon = !isMine;
    const open = canInline && !!cmt.open;
    const draft = canInline && !open && !!cmt.hasDraft;
    const lbl = esc(canInline ? tx("collie.comment") : tx("collie.reply", "回复"));
    const expAttr = canInline ? ` aria-expanded="${open ? "true" : "false"}"` : "";
    const icon = useCommentIcon ? ICON_COMMENT : ICON_REPLY;
    return `<button type="button" class="re-btn${open ? " is-active" : ""}${draft ? " has-draft" : ""}" data-re="${esc(id)}"${expAttr} title="${lbl}" aria-label="${lbl}">${icon}</button>`;
  };
  function applyCommentBtnState(btn, cmt = null, isMine = false) {
    if (!btn) return;
    const id = btn.dataset?.re || btn.getAttribute?.("data-re") || "";
    const canInline = canUseInlineComment(id, cmt, isMine);
    const useCommentIcon = !isMine;
    const open = canInline && !!cmt.open;
    const draft = canInline && !open && !!cmt.hasDraft;
    btn.classList?.toggle?.("is-active", open);
    btn.classList?.toggle?.("has-draft", draft);
    if (canInline) {
      const exp = open ? "true" : "false";
      if (btn.getAttribute?.("aria-expanded") !== exp) btn.setAttribute?.("aria-expanded", exp);
    } else if (btn.hasAttribute?.("aria-expanded")) {
      btn.removeAttribute?.("aria-expanded");
    }
    const wantCls = useCommentIcon ? "ic-comment" : "ic-reply";
    const curSvg = btn.querySelector?.("svg");
    if (!curSvg || !curSvg.classList?.contains?.(wantCls)) {
      btn.innerHTML = useCommentIcon ? ICON_COMMENT : ICON_REPLY;
    }
    const lbl = canInline ? tx("collie.comment") : tx("collie.reply", "回复");
    if (btn.getAttribute?.("title") !== lbl) {
      btn.setAttribute?.("title", lbl);
      btn.setAttribute?.("aria-label", lbl);
    }
  }
  const msgActs = (e, at, pinned = false, _focusRoot = "", claps = 0, copyOpenTarget = null, downvoted = false, dvNote = false, includeGrounding = false, cmt = null) => e.id ? `<div class="msg-acts">
      ${includeGrounding && typeof renderGroundingHintBtnHtml === "function" ? renderGroundingHintBtnHtml(e, "main") : ""}
      ${copyOpenTarget ? renderCopyOpenBtnHtml(e.id, copyOpenTarget, "main") : ""}
      ${clapActBtn(e.id, claps)}
      ${downvoteActBtn(e.id, downvoted)}
      ${downvoteNoteBtn(e.id, downvoted && dvNote)}
      <span class="act-sep" aria-hidden="true"></span>
      <button type="button" class="copy-btn" data-copy="${esc(e.id)}" title="${esc(tx("common.copy"))}" aria-label="${esc(tx("common.copy"))}">${ICON_COPY}${ICON_COPY_OK}</button>
      ${pinActBtn(e.id, pinned)}
      ${commentActBtn(e.id, cmt)}
      ${msgMoreActBtn(e, false)}
      ${at ? `<span class="t">${esc(sepTime(at))}</span>` : ""}</div>` : "";
  // Under your own message, at its right edge: timestamp, copy, favorite, reply, and overflow (delete).
  const mineActs = (e, at, pinned = false) => e.id ? `<div class="msg-acts">${at ? `<span class="t">${esc(sepTime(at))}</span>` : ""}
      <button type="button" class="copy-btn" data-copy="${esc(e.id)}" title="${esc(tx("common.copy"))}" aria-label="${esc(tx("common.copy"))}">${ICON_COPY}${ICON_COPY_OK}</button>
      ${pinActBtn(e.id, pinned)}
      ${commentActBtn(e.id, null, true)}
      ${msgMoreActBtn(e, true)}</div>` : "";
  if (typeof $ === "function") {
    $("#chat-undo-btn")?.addEventListener?.("click", (ev) => {
      ev.preventDefault();
      undoPendingChatDelete();
    });
  }
  if (typeof window !== "undefined" && typeof window.addEventListener === "function") {
    window.addEventListener("pagehide", () => {
      flushPendingChatDelete({ keepalive: true });
    });
    window.addEventListener("collie:lang", () => {
      if (pendingChatDelete) renderChatUndoBar();
    });
  }
  function copyTextSync(t) {
    // Sync textarea fallback (works on HTTP LAN & inside showModal dialogs).
    const ta = Object.assign(document.createElement("textarea"), { value: t });
    ta.setAttribute("readonly", "");
    ta.style.cssText = "position:fixed;inset-block-start:0;inset-inline-start:0;width:1px;height:1px;padding:0;border:0;opacity:0;pointer-events:none";
    const prevFocus = document.activeElement;
    const host = document.querySelector("dialog[open]") || document.body;
    host.append(ta);
    try {
      ta.focus?.({ preventScroll: true });
      ta.select?.();
      ta.setSelectionRange?.(0, String(t).length);
      return document.execCommand("copy");
    } catch {
      return false;
    } finally {
      ta.remove();
      if (prevFocus && prevFocus !== ta && typeof prevFocus.focus === "function") {
        try { prevFocus.focus({ preventScroll: true }); } catch {}
      }
    }
  }
  function copyTextForGesture(t) {
    const text = String(t ?? ""), syncOk = copyTextSync(text);
    if (navigator.clipboard?.writeText && window.isSecureContext) {
      let p;
      try { p = Promise.resolve(navigator.clipboard.writeText(text)).then(() => true, () => false); } catch { p = Promise.resolve(false); }
      return { syncOk, promise: p.then((ok) => ok || syncOk) };
    }
    return { syncOk, promise: Promise.resolve(syncOk) };
  }
  async function copyText(t) {
    if (navigator.clipboard?.writeText && window.isSecureContext) {
      if (document.activeElement?.tagName === "IFRAME" && copyTextSync(t)) return true;
      try {
        window.focus?.();
        await navigator.clipboard.writeText(t);
        return true;
      } catch {}
    }
    return copyTextSync(t);
  }
  const copyTimers = new WeakMap();
  let lastCopyMsg = "";
  function flashCopyButtonOk(button, ms = 1500) {
    if (!button || typeof button.setAttribute !== "function") return;
    clearTimeout(button._copyOkTimer);
    button.setAttribute("data-copied", "");
    button._copyOkTimer = setTimeout(() => {
      button.removeAttribute("data-copied");
    }, ms);
  }
  function reportCopy(button, ok) {
    const tip = button.nextElementSibling;
    clearTimeout(copyTimers.get(button));
    button.removeAttribute("data-copied");
    button.removeAttribute("data-failed");
    let msg = ok ? tx("common.copied") : tx("common.copyFailed");
    if (msg === lastCopyMsg) msg += "\u00A0";
    lastCopyMsg = msg;
    if (tip) tip.textContent = "";
    void button.offsetWidth;
    button.setAttribute(ok ? "data-copied" : "data-failed", "");
    if (tip) requestAnimationFrame(() => { tip.textContent = msg; });
    copyTimers.set(button, setTimeout(() => {
      button.removeAttribute("data-copied");
      button.removeAttribute("data-failed");
      if (tip) tip.textContent = "";
    }, 1500));
  }
  async function invokeCopy(button, target) {
    const isFv = button?.id === "fv-copy" || target?.id === "fv-code-src" || target?.id === "fv-body";
    const isRv = button?.id === "rv-copy" || target?.id === "rv-code-src" || target?.id === "rv-body";
    const cur = isFv ? fvCur : isRv ? rvCur : null;
    if (cur) {
      if (cur.truncated) {
        if (cur.size > FILE_COPY_MAX) {
          reportCopy(button, false);
          toast(tx("file.copyTooLarge"), "attn");
          return;
        }
        try {
          const viewerApi = mountAppViewerIfRegistered() || await ensureAppViewerLoaded();
          const full = await viewerApi.fetchFullTextForCopy(cur);
          const ok = await copyText(full);
          reportCopy(button, ok);
          if (ok) toast(cur.kind === "html" ? tx("file.copiedHtml") : tx("file.copiedAll"));
        else toast(tx("file.loadedClickAgain"));
        } catch (err) {
          reportCopy(button, false);
          toast(err.message || tx("common.copyFailed"), "attn");
        }
        return;
      }
      if (typeof cur.rawText !== "string" || !cur.rawText.length) {
        reportCopy(button, false);
        toast(tx("file.emptyContent"));
        return;
      }
      const ok = await copyText(cur.rawText);
      reportCopy(button, ok);
      if (ok) toast(cur.kind === "html" ? tx("file.copiedHtml") : tx("file.copiedAll"));
      else toast(tx("file.copyManualFallback"), "attn");
      return;
    }
    const text = target?.textContent || "";
    if (!text) return;
    reportCopy(button, await copyText(text));
  }
  if ("CommandEvent" in window) {
    document.addEventListener("command", (ev) => {
      if (ev.command === "--copy") invokeCopy(ev.source, ev.target);
    }, true);
    // Safety net: if a dynamic commandfor target isn't in DOM, Chromium skips the command event silently.
    document.addEventListener("click", (ev) => {
      const btn = ev.target?.closest?.('button[command="--copy"]');
      if (!btn) return;
      const forId = btn.getAttribute("commandfor");
      if (forId && document.getElementById(forId)) return;
      invokeCopy(btn, null);
    });
  } else {
    document.addEventListener("click", (ev) => {
      const btn = ev.target?.closest?.('button[command="--copy"]');
      if (!btn) return;
      const forId = btn.getAttribute("commandfor");
      const target = forId ? document.getElementById(forId) : null;
      invokeCopy(btn, target);
    });
  }
  let clapLongPress = null;
  let suppressClapClickId = "";
  let suppressClapClickUntil = 0;
  function cancelClapLongPress(fromUp = false) {
    if (!clapLongPress) return;
    clearTimeout(clapLongPress.timer);
    if (fromUp && clapLongPress.fired) {
      suppressClapClickId = clapLongPress.id;
      suppressClapClickUntil = Date.now() + 120;
    }
    clapLongPress = null;
  }
  document.addEventListener("pointerdown", (ev) => {
    cancelClapLongPress(false);
    suppressClapClickId = "";
    suppressClapClickUntil = 0;
    if (ev.button && ev.button !== 0) return;
    const cb = ev.target?.closest?.(".clap-btn[data-clap]");
    if (!cb) return;
    const id = cb.dataset.clap || "";
    if (!id || effectiveClaps(id) <= 0) return;
    const lp = {
      id,
      fired: false,
      x: ev.clientX || 0,
      y: ev.clientY || 0,
      timer: setTimeout(() => {
        if (clapLongPress !== lp) return;
        lp.fired = true;
        suppressClapClickId = id;
        suppressClapClickUntil = Date.now() + 650;
        try { navigator.vibrate?.(12); } catch {}
        handleClapReset(id);
      }, CLAP_LONG_PRESS_MS),
    };
    clapLongPress = lp;
  });
  document.addEventListener("pointermove", (ev) => {
    if (!clapLongPress || clapLongPress.fired) return;
    const dx = (ev.clientX || 0) - clapLongPress.x;
    const dy = (ev.clientY || 0) - clapLongPress.y;
    if (dx * dx + dy * dy > 100) cancelClapLongPress(false);
  });
  document.addEventListener("pointerup", () => cancelClapLongPress(true));
  document.addEventListener("pointercancel", () => cancelClapLongPress(false));
  document.addEventListener("contextmenu", (ev) => {
    const cb = ev.target?.closest?.(".clap-btn[data-clap]");
    if (!cb) return;
    const id = cb.dataset.clap || "";
    if (!id || effectiveClaps(id) <= 0) return;
    ev.preventDefault();
    cancelClapLongPress();
    handleClapReset(id);
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key !== "Backspace" && ev.key !== "Delete") return;
    const cb = ev.target?.closest?.(".clap-btn[data-clap]");
    if (!cb) return;
    const id = cb.dataset.clap || "";
    if (!id || effectiveClaps(id) <= 0) return;
    ev.preventDefault();
    handleClapReset(id);
  });
  document.addEventListener("pointerover", (ev) => {
    const nb = ev.target?.closest?.(".dv-note-btn[data-dv-note]");
    if (!nb || nb.hidden) return;
    if (ev.relatedTarget && nb.contains?.(ev.relatedTarget)) return;
    setDownvoteNoteHold(nb.dataset?.dvNote || "", "hover", true);
  });
  document.addEventListener("pointerout", (ev) => {
    const nb = ev.target?.closest?.(".dv-note-btn[data-dv-note]");
    if (!nb) return;
    if (ev.relatedTarget && nb.contains?.(ev.relatedTarget)) return;
    setDownvoteNoteHold(nb.dataset?.dvNote || "", "hover", false);
  });
  document.addEventListener("focusin", (ev) => {
    const nb = ev.target?.closest?.(".dv-note-btn[data-dv-note]");
    if (!nb || nb.hidden) return;
    setDownvoteNoteHold(nb.dataset?.dvNote || "", "focus", true);
  });
  document.addEventListener("focusout", (ev) => {
    const nb = ev.target?.closest?.(".dv-note-btn[data-dv-note]");
    if (!nb) return;
    setDownvoteNoteHold(nb.dataset?.dvNote || "", "focus", false);
  });
  document.addEventListener("click", async (ev) => {
    const cb = ev.target.closest(".clap-btn[data-clap]");
    if (cb) {
      ev.preventDefault();
      const id = cb.dataset.clap || "";
      if (id && suppressClapClickId === id && Date.now() < suppressClapClickUntil) {
        suppressClapClickId = "";
        suppressClapClickUntil = 0;
        return;
      }
      handleClapClick(id, cb);
      return;
    }
    const dvb = ev.target.closest(".downvote-btn[data-downvote]");
    if (dvb) {
      ev.preventDefault();
      handleDownvoteClick(dvb.dataset.downvote || "", dvb);
      return;
    }
    const dvn = ev.target.closest(".dv-note-btn[data-dv-note]");
    if (dvn) {
      ev.preventDefault();
      ev.stopPropagation();
      handleDownvoteNoteClick(dvn.dataset.dvNote || "");
      return;
    }
    const mmb = ev.target.closest(".msg-more-btn[data-msg-more]");
    if (mmb) { ev.preventDefault(); ev.stopPropagation(); toggleMsgMoreMenu?.(mmb, ev.detail === 0); return; }
    const pb = ev.target.closest(".pin-btn[data-pin]");
    if (pb) {
      ev.preventDefault();
      const willOn = !pb.classList.contains("on");
      togglePin(pb.dataset.pin);
      if (!prefersReducedMotion()) {
        pb.classList.remove("pin-pop", "pin-unpop");
        clearTimeout(pb._pinPopT);
        const popCls = willOn ? "pin-pop" : "pin-unpop";
        pb.classList.add(popCls);
        pb._pinPopT = setTimeout(() => pb.classList.remove(popCls), 250);
      }
      return;
    }
    const coBtn = ev.target.closest("[data-copy-open]");
    if (coBtn) {
      ev.preventDefault();
      const entryId = coBtn.dataset.copyOpen || "";
      const all = chatEntries(), entry = all.find((x) => x?.id === entryId) || findChatEntryById(entryId);
      const byId = new Map();
      for (const x of all) if (x?.id) byId.set(x.id, x);
      const resolved = entry ? resolveEntrySourceTarget(entry, byId) : null;
      const safeHref = resolved?.url || parseSafeSourceUrl(coBtn.dataset.sourceUrl);
      if (!safeHref) return;
      const plain = entry ? formatCopyOpenPlainText(entry.text) : "";
      const copyRes = plain ? copyTextForGesture(plain) : { syncOk: false, promise: Promise.resolve(false) };
      const openOpts = { handoff: resolved ? !!resolved.handoff : coBtn.dataset.sourceHandoff === "1", preferPopup: !isStandaloneMode(), preserveClipboard: true, fromButton: true };
      openSafeExternalUrl(safeHref, openOpts);
      const shouldAutoCheck = isPendingCheckOnlyEntry(entry, all);
      const onCopyOpenDone = (ok) => {
        if (!ok || !entryId) return;
        markCopyOpenUsed(entryId);
        syncCopyOpenButtons(entryId, resolved || { url: safeHref, label: coBtn.dataset.sourceLabel || "", handoff: openOpts.handoff }, true);
        if (shouldAutoCheck && isPendingCheckOnlyEntry(findChatEntryById(entryId) || entry)) {
          void dismissPending(entryId, { silent: true, keepalive: true });
        }
      };
      if (openOpts.blocked) {
        copyRes.promise.then((ok) => toast(ok ? tx("collie.copiedPopupBlocked") : tx("common.extLinkBlocked"), "attn"));
      } else if (copyRes.syncOk) {
        onCopyOpenDone(true);
        toast(tx("collie.copiedAndOpened"), "");
      } else {
        copyRes.promise.then((ok) => {
          onCopyOpenDone(ok);
          toast(ok ? tx("collie.copiedAndOpened") : tx("collie.openedCopyFailed"), ok ? "" : "attn");
        });
      }
      return;
    }
    const grb = ev.target.closest("[data-grounding-verify]");
    if (grb) {
      ev.preventDefault();
      if (typeof requestGroundingVerify === "function") requestGroundingVerify(grb);
      return;
    }
    const b = ev.target.closest("[data-copy]");
    if (!b) return;
    const e = findChatEntryById(b.dataset.copy);
    if (e) {
      if (!String(e.text || "").trim() && isStructuredExternalQuote(e.re)) {
        const ok = await copyText(e.re.text);
        if (ok) flashCopyButtonOk(b, 1500);
        toast(ok ? tx("common.copied") : tx("common.copyFailed"), ok ? "" : "attn");
        return;
      }
      const ok = await copyText(e.text);
      if (ok) flashCopyButtonOk(b, 1500);
      toast(ok ? tx("common.copied") : tx("common.copyFailed"), ok ? "" : "attn");
    }
  });
  function findEntryForGrounding(entryId) {
    if (!entryId) return null;
    if (typeof findChatEntryById === "function") {
      const hit = findChatEntryById(entryId);
      if (hit) return hit;
    }
    if (typeof allKnownEntries === "function") {
      const all = allKnownEntries();
      for (let i = all.length - 1; i >= 0; i--) {
        if (all[i]?.id === entryId) return all[i];
      }
    }
    return null;
  }
  function resolveEntryTopicForVerify(entry) {
    if (!entry) return "";
    const direct = typeof cleanTopicText === "function" ? cleanTopicText(entry.topic) : String(entry.topic || "").trim();
    if (direct) return direct;
    if (entry.id && typeof computeReplyThreads === "function" && typeof allKnownEntries === "function") {
      const info = computeReplyThreads(allKnownEntries());
      const rootId = info?.allMsgToRoot?.get(entry.id) || "";
      const th = rootId ? info.allThreads?.get(rootId) : null;
      const thTopic = typeof cleanTopicText === "function" ? cleanTopicText(th?.topic) : String(th?.topic || "").trim();
      if (thTopic) return thTopic;
    }
    return "";
  }
  function refreshGroundingVerifyUi() {
    if (typeof renderSuper === "function") renderSuper();
  }
  function clearGroundingVerifyConfirm(onlyEntryId = "") {
    const prevId = groundingVerifyConfirmId;
    if (!prevId) return false;
    if (onlyEntryId && prevId !== onlyEntryId) return false;
    if (groundingVerifyConfirmTimer) {
      clearTimeout(groundingVerifyConfirmTimer);
      groundingVerifyConfirmTimer = null;
    }
    const prevFallbackEl = groundingVerifyConfirmFallbackEl;
    groundingVerifyConfirmFallbackEl = null;
    groundingVerifyConfirmId = "";
    const wasConfirming = groundingVerifyState.get(prevId) === "confirming";
    if (wasConfirming) groundingVerifyState.delete(prevId);
    if (wasConfirming && typeof syncGroundingVerifyButtons === "function") {
      syncGroundingVerifyButtons(prevId, null, prevFallbackEl);
    }
    return wasConfirming;
  }
  function armGroundingVerifyConfirm(entryId, entry, triggerEl) {
    if (!entryId || !entry) return;
    if (groundingVerifyConfirmId && groundingVerifyConfirmId !== entryId) {
      clearGroundingVerifyConfirm();
    } else if (groundingVerifyConfirmTimer) {
      clearTimeout(groundingVerifyConfirmTimer);
      groundingVerifyConfirmTimer = null;
    }
    groundingVerifyState.set(entryId, "confirming");
    groundingVerifyConfirmId = entryId;
    groundingVerifyConfirmFallbackEl = triggerEl || null;
    groundingVerifyConfirmTimer = setTimeout(() => {
      clearGroundingVerifyConfirm(entryId);
    }, GROUNDING_VERIFY_CONFIRM_MS);
    if (typeof syncGroundingVerifyButtons === "function") {
      syncGroundingVerifyButtons(entryId, entry, triggerEl);
    }
  }
  document.addEventListener("keydown", (ev) => {
    if (ev.key !== "Escape" || !groundingVerifyConfirmId) return;
    const grb = ev.target?.closest?.("[data-grounding-verify]");
    if (grb && String(grb.dataset?.groundingVerify || "").trim() === groundingVerifyConfirmId) {
      ev.preventDefault();
      ev.stopPropagation();
      clearGroundingVerifyConfirm(groundingVerifyConfirmId);
    }
  });
  async function requestGroundingVerify(triggerEl) {
    if (!triggerEl || triggerEl.disabled || triggerEl.getAttribute?.("aria-disabled") === "true") return;
    const entryId = String(triggerEl.dataset?.groundingVerify || "").trim();
    if (!entryId) return;
    const curState = groundingVerifyState.get(entryId);
    if (curState === "sending" || curState === "sent") return;
    const entry = findEntryForGrounding(entryId);
    if (!entry || !resolveEntryGrounding(entry)) return;
    if (curState !== "confirming") {
      armGroundingVerifyConfirm(entryId, entry, triggerEl);
      return;
    }
    if (groundingVerifyConfirmId === entryId) {
      if (groundingVerifyConfirmTimer) {
        clearTimeout(groundingVerifyConfirmTimer);
        groundingVerifyConfirmTimer = null;
      }
      groundingVerifyConfirmFallbackEl = null;
      groundingVerifyConfirmId = "";
    }
    const promptText = tx("grounding.verifyPrompt");
    const entryTopic = resolveEntryTopicForVerify(entry);
    const reObj = { entry: entry.id, who: identityDisplayName(), text: entry.text || "" };
    const mainSc = view === "collie" ? viewScroller("collie") : null;
    const commitRead = (!anchorWin && isCollieNearBottom(mainSc)) || computeUnreadInfo().count === 0;
    groundingVerifyState.set(entryId, "sending");
    if (typeof syncGroundingVerifyButtons === "function") syncGroundingVerifyButtons(entryId, entry, triggerEl);
    try {
      await sendSuper(promptText, reObj, false, undefined, {
        replyTo: entry.id,
        topic: entryTopic,
        scrollBottom: true,
        commitRead,
      });
      groundingVerifyState.set(entryId, "sent");
      if (typeof syncGroundingVerifyButtons === "function") syncGroundingVerifyButtons(entryId, entry, triggerEl);
      refreshGroundingVerifyUi();
    } catch (err) {
      groundingVerifyState.delete(entryId);
      if (typeof syncGroundingVerifyButtons === "function") syncGroundingVerifyButtons(entryId, entry, triggerEl);
      refreshGroundingVerifyUi();
      toast(err?.message || tx("grounding.verifyFailed"), "attn");
    }
  }
  // A reply's quote: open the reply-thread drawer when part of a chain (or locate in main chat when already open / standalone).
  document.addEventListener("click", (e) => {
    const agentTh = e.target.closest(".item-th-btn[data-agent-thread]");
    if (agentTh) {
      e.preventDefault();
      openThreadFromAnywhere(agentTh.dataset.agentThread, agentTh.dataset.agentFocus || "");
      return;
    }
    const openTh = e.target.closest("[data-open-thread]");
    if (openTh) {
      e.preventDefault();
      const rowMsgId = openTh.closest?.("#super-thread .say, #super-thread .mine")?.querySelector?.(".msg[data-id]")?.dataset?.id || openTh.dataset.focusMsg || "";
      if (activeThreadRoot && openTh.classList?.contains?.("re") && openTh.closest?.("#super-thread")) {
        const gotoId = String(openTh.dataset?.goto || "").trim();
        if (gotoId) {
          jumpToEntry(gotoId, { recordReturn: rowMsgId || true, fromTopicQuote: true, ...(e.detail === 0 && openTh.matches?.(":focus-visible") ? { focus: true } : {}) });
          return;
        }
        if (isSameActiveTopicTarget(openTh.dataset.openThread)) return;
      }
      openThreadDrawer(openTh.dataset.openThread, openTh.dataset.focusMsg || "", openTh.dataset.focusMsg || "", rowMsgId ? { mainAnchorId: rowMsgId } : undefined);
      return;
    }
    const a = e.target.closest("a.cite-pill[data-goto], a.re[data-goto], a.re[data-goto-worker], a.mine-reply-jump[data-goto], a.inplace-reply[data-goto]");
    if (!a) return;
    e.preventDefault();
    const focus = e.detail === 0 && a.matches(":focus-visible");
    if (a.dataset.goto) {
      const originMsg = a.closest?.("#v-collie .msg[data-id]")
        || a.closest?.("#v-collie .mine")?.querySelector?.(".msg[data-id]")
        || a.closest?.("#v-collie .say")?.querySelector?.(".msg[data-id]");
      const originId = originMsg?.dataset?.id || "";
      const isCite = !!a.classList?.contains("cite-pill");
      const isInPlaceReply = !!a.classList?.contains("inplace-reply");
      const opts = {};
      if (focus) opts.focus = true;
      if (isCite || isInPlaceReply || originId) opts.recordReturn = originId || true;
      if (activeThreadRoot && a.classList?.contains?.("re")) opts.fromTopicQuote = true;
      jumpToEntry(a.dataset.goto, Object.keys(opts).length ? opts : undefined);
    } else if (a.dataset.gotoWorker) {
      jumpToWorkerEvent(a.dataset.gotoWorker, a.dataset.before || "", focus ? { focus: true } : undefined);
    }
  });
  // Guard against Blink Selection.toString() forcing synchronous full-doc layout on empty/collapsed clicks.
  function hasNonEmptySelection() {
    const sel = typeof window !== "undefined" && typeof window.getSelection === "function" ? window.getSelection() : null;
    return !!(sel && !sel.isCollapsed && sel.rangeCount > 0 && String(sel.toString?.() || "").trim());
  }
  var _msgShowTimeOpen = false;
  // No hover on a phone: tap a Collie chat message to see when it was said.
  document.addEventListener("click", (e) => {
    if (!matchMedia("(hover: none)").matches) return;
    if (e.target.closest("#v-collie .msg-acts button")) return;
    if (e.target.closest("#msg-more-menu")) return;
    const m = e.target.closest("#v-collie .msg[data-time], #v-collie .say .msg, #v-collie .mine .msg");
    if (m && e.target.closest("a, button, summary, details, input, textarea, label, video, .att-video-card, .reply-inline, .thumb, img, .rv-card, .md-table-card, .md-code, .msg-workers, .decision-wrap, .inplace-receipts, .re, .msg-report-workers, .md-compare")) return;
    if (!m && !_msgShowTimeOpen) return;
    const openMsgs = _msgShowTimeOpen ? [...document.querySelectorAll("#v-collie .msg.show-time")] : [];
    if (!m && !openMsgs.length) { _msgShowTimeOpen = false; return; }
    if (hasNonEmptySelection()) return;
    withCollieStreamScrollAnchor($("#super-thread"), () => {
      for (const x of openMsgs) if (x !== m) x.classList.remove("show-time");
      _msgShowTimeOpen = !!(m && m.classList.toggle("show-time"));
    });
  });
  // Viewport-aware thumbnail lazy loading via IntersectionObserver (replaces global MutationObserver).
  // Observe the visible .thumb button (not the inner <img>, which is display:none before src is set).
  const observedThumbImgs = new WeakSet();
  const thumbIOByRoot = new WeakMap();
  let thumbViewportIO = null;
  function getThumbObserver(scrollRoot) {
    if (typeof IntersectionObserver !== "function") return null;
    const onEntries = (entries, io) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue;
        if (cachePreAuth) continue;
        const target = entry.target;
        io.unobserve(target);
        observedThumbImgs.delete(target);
        const img = target.tagName === "IMG" ? target : target.querySelector?.("img");
        if (!img) continue;
        const p = img.parentElement?.dataset?.img || target.dataset?.img || "";
        if (!img.getAttribute("src") && !img.dataset?.asked) {
          if (img.dataset) img.dataset.asked = "1";
          loadThumb(img);
        } else if (p) {
          touchThumbLRU(p);
        }
      }
    };
    if (!scrollRoot) {
      if (!thumbViewportIO) thumbViewportIO = new IntersectionObserver(onEntries, { root: null, rootMargin: "400px 0px" });
      return thumbViewportIO;
    }
    let io = thumbIOByRoot.get(scrollRoot);
    if (!io) {
      try {
        io = new IntersectionObserver(onEntries, { root: scrollRoot, rootMargin: "400px 0px" });
      } catch {
        return getThumbObserver(null);
      }
      thumbIOByRoot.set(scrollRoot, io);
    }
    return io;
  }
  function observeThumbImg(img) {
    if (!img || img.tagName !== "IMG") return;
    if (cachePreAuth) return;
    const btn = img.parentElement;
    const p = btn?.dataset?.img || "";
    if (!p) return;
    if (img.getAttribute("src")) {
      touchThumbLRU(p);
      const dim = thumbDims.get(p);
      if (dim) syncThumbAspect(img, dim.w, dim.h);
      if (img.classList?.contains("is-img-loading")) watchImgDecode(img, p);
      return;
    }
    if (thumbs.get(p)) {
      touchThumbLRU(p);
      withCollieStreamScrollAnchor(img, () => {
        applyThumbSrc(img, thumbs.get(p), p);
        const dim = thumbDims.get(p);
        if (dim) syncThumbAspect(img, dim.w, dim.h);
      });
      return;
    }
    if (img.dataset?.asked) return;
    if (typeof IntersectionObserver === "function") {
      const target = btn?.classList?.contains("thumb") ? btn : img;
      if (observedThumbImgs.has(target)) return;
      const scrollRoot = target.closest?.(".viewer, .scroller, #fv-body, #rv-scroller, .wd-body") || null;
      const io = getThumbObserver(scrollRoot);
      if (io) {
        observedThumbImgs.add(target);
        io.observe(target);
        return;
      }
    }
    if (img.dataset) img.dataset.asked = "1";
    loadThumb(img);
  }
  function observeThumbs(root) {
    if (!root || root.nodeType !== 1) return;
    if (root.tagName === "IMG") {
      if (root.classList?.contains("is-img-loading")) {
        watchImgDecode(root, root.parentElement?.dataset?.img || root.getAttribute("src") || "");
      }
      if (root.parentElement?.classList?.contains("thumb")) observeThumbImg(root);
      return;
    }
    if (root.childElementCount === 0) return;
    if (root.classList?.contains?.("thumb")) {
      for (const img of root.querySelectorAll?.("img") || []) observeThumbImg(img);
    }
    for (const img of root.querySelectorAll?.(".thumb img") || []) {
      observeThumbImg(img);
    }
    for (const img of root.querySelectorAll?.(".md-img-btn img[src]") || []) {
      const u = img.parentElement?.dataset?.imgUrl || "";
      if (img.complete && img.naturalWidth > 0 && img.naturalHeight > 0) {
        if (u && !thumbDims.has(u)) {
          thumbDims.set(u, { w: img.naturalWidth, h: img.naturalHeight });
          invalidateMdCacheForImage(u);
        }
        syncThumbAspect(img, img.naturalWidth, img.naturalHeight);
      } else if (u) {
        const dim = thumbDims.get(u);
        if (dim) syncThumbAspect(img, dim.w, dim.h);
      }
    }
    for (const img of root.querySelectorAll?.("img.is-img-loading[src]") || []) {
      watchImgDecode(img, img.parentElement?.dataset?.img || img.parentElement?.dataset?.imgUrl || img.getAttribute("src") || "");
    }
    if (root.dataset?.justified === "1") observeJustifiedGallery(root);
    for (const gal of root.querySelectorAll?.('[data-justified="1"]') || []) {
      observeJustifiedGallery(gal);
    }
  }
  document.addEventListener("load", (e) => {
    const img = e.target;
    if (img?.tagName !== "IMG") return;
    const p = img.parentElement?.dataset?.img || img.parentElement?.dataset?.imgUrl || "";
    const nw = img.naturalWidth || 0, nh = img.naturalHeight || 0;
    if (nw > 0 && nh > 0) {
      const isNew = !!(p && !thumbDims.has(p));
      const wasPending = !!img.parentElement?.hasAttribute?.("data-ar-pending");
      if (isNew) {
        thumbDims.set(p, { w: nw, h: nh });
        invalidateMdCacheForImage(p);
      }
      syncThumbAspect(img, nw, nh);
      if (isNew && typeof document.querySelectorAll === "function") {
        for (const el of document.querySelectorAll(".thumb[data-img] img, .md-img-btn[data-img-url] img")) {
          const ep = el.parentElement?.dataset?.img || el.parentElement?.dataset?.imgUrl || "";
          if (el !== img && ep === p) {
            syncThumbAspect(el, nw, nh);
          }
        }
      }
      if (p && (isNew || wasPending)) relayoutJustifiedGalleriesForImage(p, img);
    }
    if (img.classList?.contains("is-img-loading")) {
      revealDecodedImg(img, p || img.getAttribute("src") || "");
    }
  }, true);
  document.addEventListener("error", (e) => {
    const img = e.target;
    if (img?.tagName !== "IMG") return;
    if (img.classList?.contains("is-img-loading")) img.classList.remove("is-img-loading");
    const btn = img.parentElement;
    if (btn?.classList?.contains("file-gal-tile")) {
      const p = btn.dataset?.img || "";
      const badSrc = img.getAttribute?.("src") || "";
      if (p && badSrc && thumbs.get(p) === badSrc) {
        thumbs.delete(p);
        decodedThumbs.delete(p);
        try { URL.revokeObjectURL(badSrc); } catch {}
      }
      const affected = new Set([btn]);
      if (p && typeof document !== "undefined" && typeof document.querySelectorAll === "function") {
        for (const el of document.querySelectorAll(".file-gal-tile[data-img]")) {
          if (el.dataset?.img === p) affected.add(el);
        }
      }
      withCollieStreamScrollAnchor($("#super-thread"), () => {
        for (const tile of affected) degradeFileGalleryTile(tile);
      });
      if (collieInitialAnchor) applyInitialAnchor();
    }
  }, true);
  // Viewport-aware lazy video hydration (Safari / Firefox fallback for native loading="lazy")
  // + zero-CLS intrinsic dimension caching + graceful error degradation to unified file cards.
  const observedVideos = new WeakSet();
  const videoIOByRoot = new WeakMap();
  let videoViewportIO = null;
  function hydrateVideoEl(video) {
    if (!video || video.tagName !== "VIDEO") return;
    const p = video.dataset?.videoPath || "";
    if (!p || video.dataset?.videoBound === "1") return;
    const card = video.closest?.(".att-video-card") || null;
    if (failedMediaVideos.has(p)) {
      if (card) degradeVideoCard(card);
      return;
    }
    if (video.dataset) video.dataset.videoBound = "1";
    const ctxMachine = fileContextMachine() || "";
    bindVideoSource(video, p, ctxMachine, () => {
      if (card) degradeVideoCard(card);
    });
  }
  function getVideoObserver(scrollRoot) {
    if (typeof IntersectionObserver !== "function") return null;
    const onEntries = (entries, io) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue;
        if (cachePreAuth) continue;
        const target = entry.target;
        io.unobserve(target);
        observedVideos.delete(target);
        const vid = target.tagName === "VIDEO" ? target : target.querySelector?.("video.att-video-el");
        if (vid) hydrateVideoEl(vid);
      }
    };
    if (!scrollRoot) {
      if (!videoViewportIO) videoViewportIO = new IntersectionObserver(onEntries, { root: null, rootMargin: "400px 0px" });
      return videoViewportIO;
    }
    let io = videoIOByRoot.get(scrollRoot);
    if (!io) {
      try {
        io = new IntersectionObserver(onEntries, { root: scrollRoot, rootMargin: "400px 0px" });
      } catch {
        return getVideoObserver(null);
      }
      videoIOByRoot.set(scrollRoot, io);
    }
    return io;
  }
  function observeVideos(root) {
    if (!root || root.nodeType !== 1 || cachePreAuth) return;
    const vids = root.tagName === "VIDEO" && root.classList?.contains("att-video-el")
      ? [root]
      : [...(root.querySelectorAll?.("video.att-video-el[data-video-path]") || [])];
    for (const vid of vids) {
      if (vid.dataset?.videoBound === "1" || vid.getAttribute?.("src")) continue;
      const card = vid.closest?.(".att-video-card") || vid;
      if (typeof IntersectionObserver === "function") {
        if (observedVideos.has(card)) continue;
        const scrollRoot = card.closest?.(".scroller, #fv-body, #rv-scroller, .wd-body") || null;
        const io = getVideoObserver(scrollRoot);
        if (io) {
          observedVideos.add(card);
          io.observe(card);
          continue;
        }
      }
      hydrateVideoEl(vid);
    }
  }
  document.addEventListener("loadedmetadata", (e) => {
    const vid = e.target;
    if (vid?.tagName !== "VIDEO" || !vid.classList?.contains("att-video-el")) return;
    const p = vid.dataset?.videoPath || vid.dataset?.previewVideoPath || "";
    const vw = vid.videoWidth || 0;
    const vh = vid.videoHeight || 0;
    if (vw > 0 && vh > 0 && p) {
      if (videoDims.size >= 200) {
        const oldest = videoDims.keys().next().value;
        if (oldest !== undefined) videoDims.delete(oldest);
      }
      videoDims.set(p, { w: vw, h: vh });
    }
    withCollieStreamScrollAnchor(vid, () => {
      if (vw > 0 && vh > 0) {
        vid.width = vw;
        vid.height = vh;
        vid.style?.setProperty?.("--vid-ar", (vw / vh).toFixed(6));
        vid.style?.setProperty?.("--vid-ar-ratio", `${vw} / ${vh}`);
      }
      vid.closest?.(".att-video-card, .fv-video, .rv-video")?.classList?.add("is-ready");
    });
  }, true);
  document.addEventListener("error", (e) => {
    const vid = e.target;
    if (vid?.tagName !== "VIDEO" || !vid.classList?.contains("att-video-el")) return;
    const card = vid.closest?.(".att-video-card");
    if (!card) return;
    const p = vid.dataset?.videoPath || card.dataset?.videoCard || "";
    if (p && vid.dataset?.videoMachine && vid.dataset?.videoRetried !== "1") {
      vid.dataset.videoRetried = "1";
      vid.dataset.videoMachine = "";
      vid.src = videoFileURL(p, "") + "#t=0.001";
      return;
    }
    const affected = new Set([card]);
    if (p && typeof document !== "undefined" && typeof document.querySelectorAll === "function") {
      for (const el of document.querySelectorAll(".att-video-card[data-video-card]")) {
        if (el.dataset?.videoCard === p) affected.add(el);
      }
    }
    withCollieStreamScrollAnchor($("#super-thread"), () => {
      for (const c of affected) degradeVideoCard(c);
    });
    if (collieInitialAnchor) applyInitialAnchor();
  }, true);

