  function computeResponsiveSvgMetrics(svgEl, kind) {
    let vbW = 0, vbH = 0;
    const vb = (svgEl?.getAttribute?.("viewBox") || "").trim().split(/[\s,]+/).map(Number);
    if (vb.length === 4 && Number.isFinite(vb[2]) && vb[2] > 0) {
      vbW = vb[2];
      if (Number.isFinite(vb[3]) && vb[3] > 0) vbH = vb[3];
    }
    if (!vbW) {
      const aw = parseFloat(svgEl?.getAttribute?.("width") || "");
      if (Number.isFinite(aw) && aw > 0) vbW = aw;
    }
    if (!vbH) {
      const ah = parseFloat(svgEl?.getAttribute?.("height") || "");
      if (Number.isFinite(ah) && ah > 0) vbH = ah;
    }
    if (!vbW) return { natW: 0, minW: 0, vbH: Math.ceil(vbH) };
    const natW = Math.ceil(vbW);
    const minScale = kind === "mermaid" ? 0.93 : 0;
    const minW = minScale > 0 ? Math.min(natW, Math.ceil(vbW * minScale)) : 0;
    return { natW, minW, vbH: Math.ceil(vbH) };
  }
  function applyResponsiveSvgSizing(svgEl, kind = "svg") {
    if (!svgEl) return;
    const { natW, minW, vbH } = computeResponsiveSvgMetrics(svgEl, kind);
    svgEl.removeAttribute?.("height");
    svgEl.removeAttribute?.("width");
    const maxW = (kind === "svg" && natW > 0 && vbH > 0)
      ? Math.ceil((560 * natW) / vbH)
      : 0;
    if (svgEl.dataset) {
      if (natW > 0) svgEl.dataset.rvNatW = String(natW);
      else delete svgEl.dataset.rvNatW;
      if (vbH > 0) svgEl.dataset.rvVbH = String(vbH);
      else delete svgEl.dataset.rvVbH;
      if (minW > 0) svgEl.dataset.rvMinW = String(minW);
      else delete svgEl.dataset.rvMinW;
      if (maxW > 0) svgEl.dataset.rvMaxW = String(maxW);
      else delete svgEl.dataset.rvMaxW;
    }
    if (svgEl.style) {
      if (kind === "svg") {
        svgEl.style.removeProperty?.("--rv-min-w");
        if (natW > 0) svgEl.style.setProperty?.("--rv-vb-w", natW + "px");
        else svgEl.style.removeProperty?.("--rv-vb-w");
        if (maxW > 0) {
          svgEl.style.setProperty?.("--rv-max-w", maxW + "px");
          svgEl.style.width = `min(100%, ${maxW}px)`;
        } else {
          svgEl.style.removeProperty?.("--rv-max-w");
          svgEl.style.width = "100%";
        }
        svgEl.style.maxWidth = "100%";
        svgEl.style.display = "block";
      } else if (natW > 0) {
        svgEl.style.setProperty?.("--rv-vb-w", natW + "px");
        svgEl.style.setProperty?.("--rv-min-w", minW + "px");
        svgEl.style.removeProperty?.("--rv-max-w");
        svgEl.style.width = minW > 0 ? `clamp(${minW}px, 100%, ${natW}px)` : `min(100%, ${natW}px)`;
        svgEl.style.maxWidth = "none";
      } else {
        svgEl.style.removeProperty?.("--rv-max-w");
        svgEl.style.width = "100%";
        svgEl.style.maxWidth = "100%";
      }
      svgEl.style.height = "auto";
    }
  }
  function syncRichStageScroll(card) {
    if (!card) return;
    const stage = card.querySelector?.(".rv-mermaid-stage, .rv-svg-stage");
    if (!stage) return;
    const clientW = stage.clientWidth || 0;
    const scrollW = stage.scrollWidth || 0;
    const scrollL = stage.scrollLeft || 0;
    const maxScroll = scrollW - clientW;
    const scrollable = maxScroll > 2;
    let effectiveRight = scrollW;
    if (scrollable && clientW > 0) {
      const svg = stage.querySelector?.("svg");
      if (svg && typeof svg.getBBox === "function") {
        try {
          const vb = (svg.getAttribute?.("viewBox") || "").trim().split(/[\s,]+/).map(Number);
          const sr = svg.getBoundingClientRect?.();
          if (vb.length === 4 && vb[2] > 0 && sr && sr.width > 0) {
            const bb = svg.getBBox();
            if (bb && bb.width > 0) {
              const scale = sr.width / vb[2];
              const paintedRight = Math.ceil((bb.x + bb.width - vb[0]) * scale);
              if (paintedRight > 0 && paintedRight < effectiveRight) effectiveRight = paintedRight;
            }
          }
        } catch {}
      }
    }
    const paintedFits = scrollable && scrollL === 0 && clientW > 0 && effectiveRight <= clientW + 2;
    const effectiveScrollable = scrollable && !paintedFits;
    const canScrollR = effectiveScrollable && scrollL < maxScroll - 4 && (scrollL + clientW) < effectiveRight - 4;
    card.classList?.toggle("is-painted-fit", paintedFits);
    card.classList?.toggle("is-scrollable", effectiveScrollable);
    card.classList?.toggle("can-scroll-l", effectiveScrollable && scrollL > 4);
    card.classList?.toggle("can-scroll-r", canScrollR);
    if (effectiveScrollable) {
      stage.setAttribute?.("tabindex", "0");
    } else {
      stage.removeAttribute?.("tabindex");
    }
  }
  const boundRvStageScrolls = new WeakSet();
  let rvStageRO = null;
  let _rvStagePending = new Set();
  let _rvStageRAF = 0;
  function scheduleRichStageSync(card) {
    if (!card) return;
    _rvStagePending.add(card);
    if (isLayoutGliding() || isAnyMobileSheetAnimating()) return;
    if (_rvStageRAF) return;
    const flush = () => {
      _rvStageRAF = 0;
      if (isLayoutGliding() || isAnyMobileSheetAnimating()) return;
      const batch = [..._rvStagePending];
      _rvStagePending.clear();
      for (const c of batch) if (c.isConnected) syncRichStageScroll(c);
    };
    if (typeof requestAnimationFrame === "function") _rvStageRAF = requestAnimationFrame(flush);
    else flush();
  }
  function bindRichStageScroll(card, stage) {
    if (!card || !stage) return;
    if (!boundRvStageScrolls.has(stage)) {
      boundRvStageScrolls.add(stage);
      stage.addEventListener?.("scroll", () => syncRichStageScroll(card), { passive: true });
      if (typeof ResizeObserver === "function") {
        if (!rvStageRO) {
          rvStageRO = new ResizeObserver((entries) => {
            for (const entry of entries) {
              const el = entry.target;
              const w = Math.round(entry.contentRect?.width ?? el?.clientWidth ?? 0);
              if (w <= 0) continue;
              if (el._roLastW === w) continue;
              el._roLastW = w;
              const c = el.closest?.(".rv-card");
              if (c) scheduleRichStageSync(c);
            }
          });
        }
        try { rvStageRO.observe(stage); } catch {}
      }
    }
    scheduleRichStageSync(card);
  }
  const rvMotionObservers = typeof WeakMap === "function" ? new WeakMap() : null;
  let rvDefaultMotionObserver = null;
  let rvReducedMotionMQ = null;
  try {
    rvReducedMotionMQ = typeof matchMedia === "function" ? matchMedia("(prefers-reduced-motion: reduce)") : null;
  } catch {}
  function syncSvgAnimState(card) {
    if (!card || card.dataset?.rvAnimated !== "1") return;
    const userPaused = !!card.classList?.contains("is-anim-paused");
    const offscreen = !!card.classList?.contains("is-offscreen");
    const reduced = prefersReducedMotion();
    const btn = card.querySelector?.("[data-rv-anim-toggle]");
    if (btn) {
      const icoPause = btn.querySelector?.(".ico-pause");
      const icoPlay = btn.querySelector?.(".ico-play");
      if (icoPause) icoPause.hidden = userPaused;
      if (icoPlay) icoPlay.hidden = !userPaused;
      const lbl = userPaused ? tx("rv.playMotion", "播放动效") : tx("rv.pauseMotion", "暂停动效");
      btn.title = lbl;
      btn.setAttribute("aria-label", lbl);
    }
    const svg = card.querySelector?.(".rv-svg-stage svg");
    if (svg) {
      try {
        if (userPaused || offscreen || reduced) svg.pauseAnimations?.();
        else svg.unpauseAnimations?.();
      } catch {}
    }
  }
  function getSvgMotionObserver(card) {
    if (typeof IntersectionObserver !== "function") return null;
    const scroller = card?.closest?.(".viewer, #fv-body, #rv-scroller, .mem-scroll, #v-memory") || null;
    const onEntries = (entries, io) => {
      for (const entry of entries) {
        const el = entry.target;
        if (el.isConnected === false) { io.unobserve(el); continue; }
        el.classList?.toggle("is-offscreen", !entry.isIntersecting);
        syncSvgAnimState(el);
      }
    };
    if (scroller && rvMotionObservers) {
      let obs = rvMotionObservers.get(scroller);
      if (!obs) {
        obs = new IntersectionObserver(onEntries, { root: scroller, rootMargin: "360px 0px" });
        rvMotionObservers.set(scroller, obs);
      }
      return obs;
    }
    if (!rvDefaultMotionObserver) {
      rvDefaultMotionObserver = new IntersectionObserver(onEntries, { rootMargin: "360px 0px" });
    }
    return rvDefaultMotionObserver;
  }
  function observeAnimatedSvg(card) {
    if (!card || card.dataset?.rvAnimated !== "1" || card.dataset.rvMotionWatched === "1") return;
    card.dataset.rvMotionWatched = "1";
    const obs = getSvgMotionObserver(card);
    if (obs) {
      try { obs.observe(card); } catch {}
    }
  }
  let rvIOSeen = false;
  const rvRevealObservers = typeof WeakMap === "function" ? new WeakMap() : null;
  let rvDefaultRevealObserver = null;
  const rvRevealCallbacks = typeof WeakMap === "function" ? new WeakMap() : null;
  function getRichRevealObserver(card) {
    if (typeof IntersectionObserver !== "function" || !rvRevealCallbacks) return null;
    const scroller = card?.closest?.(".viewer, #fv-body, #rv-scroller, .mem-scroll, #v-memory") || null;
    const onEntries = (entries, io) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue;
        io.unobserve(entry.target);
        const fn = rvRevealCallbacks.get(entry.target);
        if (fn) {
          rvRevealCallbacks.delete(entry.target);
          fn();
        }
      }
    };
    if (scroller && rvRevealObservers) {
      let obs = rvRevealObservers.get(scroller);
      if (!obs) {
        obs = new IntersectionObserver(onEntries, { root: scroller, rootMargin: "0px", threshold: 0 });
        rvRevealObservers.set(scroller, obs);
      }
      return obs;
    }
    if (!rvDefaultRevealObserver) {
      rvDefaultRevealObserver = new IntersectionObserver(onEntries, { rootMargin: "0px", threshold: 0 });
    }
    return rvDefaultRevealObserver;
  }
  function scheduleRichReveal(card, onReveal) {
    if (!card || !card.isConnected || typeof onReveal !== "function") return;
    if (card.dataset?.rvRevealed === "1" || prefersReducedMotion() || !rvIOSeen || !rvRevealCallbacks || typeof IntersectionObserver !== "function") {
      onReveal();
      return;
    }
    rvRevealCallbacks.set(card, onReveal);
    const obs = getRichRevealObserver(card);
    if (obs) {
      try { obs.observe(card); return; } catch {}
    }
    rvRevealCallbacks.delete(card);
    onReveal();
  }
  function fadeOutAndRemoveEl(el, fallbackMs = 240) {
    if (!el || !el.isConnected) return;
    if (el.dataset?.rvFading === "1") return;
    if (el.dataset) el.dataset.rvFading = "1";
    if (prefersReducedMotion()) {
      el.remove?.();
      return;
    }
    el.classList?.add?.("is-fading");
    let removed = false;
    let onEnd = null;
    const finish = () => {
      if (removed) return;
      removed = true;
      clearTimeout(el._fadeTimer);
      el._fadeTimer = 0;
      if (onEnd) {
        el.removeEventListener?.("transitionend", onEnd);
        onEnd = null;
      }
      el.remove?.();
    };
    if (typeof el.addEventListener === "function") {
      onEnd = (ev) => {
        if (ev && ev.target !== el) return;
        finish();
      };
      el.addEventListener("transitionend", onEnd);
    }
    el._fadeTimer = setTimeout(finish, fallbackMs);
    if (typeof requestAnimationFrame === "function" && typeof el.getAnimations === "function") {
      requestAnimationFrame(() => {
        if (removed || !el.isConnected) return;
        try {
          const anims = el.getAnimations();
          if (!anims || anims.length === 0) finish();
        } catch {}
      });
    }
  }
  function armRichDiagramReveal(card, stage, opts = {}) {
    if (!card || !stage) return;
    const skip = !!(opts.noReveal || card.dataset?.rvRevealed === "1" || prefersReducedMotion());
    if (skip) {
      card.dataset.rvRevealed = "1";
      card.classList.remove("is-rv-pre-reveal", "is-rv-revealing");
      return;
    }
    const runReveal = () => {
      if (!card.isConnected) return;
      card.dataset.rvRevealed = "1";
      card.classList.remove("is-rv-pre-reveal");
      if (prefersReducedMotion()) return;
      card.classList.add("is-rv-revealing");
      const svgEl = stage.querySelector?.("svg");
      let done = false;
      const clean = (ev) => {
        if (ev && svgEl && ev.target !== svgEl) return;
        if (done) return;
        done = true;
        clearTimeout(card._rvRevealTimer);
        card._rvRevealTimer = 0;
        if (svgEl && card._rvRevealOnEnd) {
          svgEl.removeEventListener?.("animationend", card._rvRevealOnEnd);
          card._rvRevealOnEnd = null;
        }
        card.classList.remove("is-rv-revealing");
      };
      if (svgEl && card._rvRevealOnEnd) {
        svgEl.removeEventListener?.("animationend", card._rvRevealOnEnd);
      }
      card._rvRevealOnEnd = clean;
      svgEl?.addEventListener?.("animationend", clean);
      clearTimeout(card._rvRevealTimer);
      card._rvRevealTimer = setTimeout(clean, 280);
    };
    if (rvIOSeen && rvRevealCallbacks && typeof IntersectionObserver === "function") {
      card.classList.add("is-rv-pre-reveal");
      scheduleRichReveal(card, runReveal);
    } else {
      runReveal();
    }
  }
  function applySanitizedSvg(card, entry, hash, opts = {}) {
    const stage = card.querySelector?.(".rv-svg-stage");
    if (!stage || !entry?.node) return;
    withCollieStreamScrollAnchor(card, () => {
      const imported = typeof document?.importNode === "function"
        ? document.importNode(entry.node, true)
        : entry.node.cloneNode(true);
      applyResponsiveSvgSizing(imported, "svg");
      if (typeof stage.replaceChildren === "function") stage.replaceChildren(imported);
      else { stage.innerHTML = ""; stage.appendChild(imported); }
      stage.classList.toggle("is-light-canvas", !!entry.lightCanvas);
      card.dataset.rvRendered = `svg:${hash}`;
      card.dataset.rvLightCanvas = entry.lightCanvas ? "1" : "0";
      const animated = !!entry.animated;
      if (animated) card.dataset.rvAnimated = "1";
      else delete card.dataset.rvAnimated;
      card.classList.remove("is-pending", "is-fallback");
      card.classList.add("is-ready");
      armRichDiagramReveal(card, stage, opts);
      const animBtn = card.querySelector?.("[data-rv-anim-toggle]");
      if (animBtn) animBtn.hidden = !animated;
      const copyBtn = card.querySelector?.('[data-rv-copy-img="svg"]');
      if (copyBtn) copyBtn.hidden = card.dataset.rvMode === "source";
      const expandBtn = card.querySelector?.('[data-rv-expand="svg"]');
      if (expandBtn) expandBtn.hidden = false;
      const acts = card.querySelector?.(".rv-float-acts, .rv-bar");
      if (acts) acts.hidden = false;
      const showSource = card.dataset.rvMode === "source";
      stage.hidden = showSource;
      const srcEl = card.querySelector?.(".rv-source");
      if (srcEl) srcEl.hidden = !showSource;
      if (animated) {
        syncSvgAnimState(card);
        observeAnimatedSvg(card);
      }
      bindRichStageScroll(card, stage);
    });
  }
  function fallbackSvgCard(card) {
    withCollieStreamScrollAnchor(card, () => {
      card.classList.remove("is-pending", "is-ready", "is-acts-open");
      card.classList.add("is-fallback");
      card.dataset.rvRendered = "fallback";
      const acts = card.querySelector?.(".rv-float-acts, .rv-bar");
      if (acts) acts.hidden = true;
      const stage = card.querySelector?.(".rv-svg-stage");
      if (stage) stage.hidden = true;
      const srcEl = card.querySelector?.(".rv-source");
      if (srcEl) srcEl.hidden = false;
    });
  }
  function renderSvgCard(card) {
    if (!card || card.dataset?.rvKind !== "svg") return;
    const hash = card.dataset.rvHash || "";
    const sig = `svg:${hash}`;
    if (card.dataset.rvRendered === sig || card.dataset.rvRendered === "fallback") return;
    let entry = svgSanitizedCache.get(hash);
    if (entry === undefined) {
      const code = (card.querySelector?.(".rv-source code")?.textContent || "").trim();
      entry = sanitizeSvgElement(code) || null;
      if (svgSanitizedCache.size >= SVG_CACHE_MAX) {
        const oldest = svgSanitizedCache.keys().next().value;
        if (oldest !== undefined) svgSanitizedCache.delete(oldest);
      }
      svgSanitizedCache.set(hash, entry);
    }
    if (!entry) { fallbackSvgCard(card); return; }
    applySanitizedSvg(card, entry, hash);
  }
  const htmlFileCache = new Map();
  const htmlFileInflight = new Map();
  const htmlFileDeferredSizes = new Map();
  const HTML_FILE_CACHE_MAX = 40;
  const HTML_FILE_CACHE_TTL_MS = 60000;
  const HTML_LARGE_INLINE_BYTES = 512 * 1024;
  const HTML_FILE_DWELL_MS = 140;
  const HTML_FILE_SCROLL_IDLE_MS = 200;
  const rvHeightCache = new Map();
  const RV_HEIGHT_CACHE_MAX = 200;
  const htmlCardFrames = new Map();
  const htmlCardByEl = typeof WeakMap === "function" ? new WeakMap() : null;
  let mermaidLoadPromise = null;
  let mermaidQueue = Promise.resolve();
  let mermaidRenderSeq = 0;
  let mermaidInitTheme = "";
  let rvFrameSeq = 0;
  let rvLastTheme = "";

  function currentVisualTheme() {
    const t = document?.documentElement?.dataset?.theme;
    if (t === "dark") return "dark";
    if (t === "light") return "light";
    return darkMQ?.matches ? "dark" : "light";
  }
  function isCompactHtmlCard(card) {
    if (typeof innerWidth === "number" && innerWidth <= 760) return true;
    return !!card?.closest?.("#file-view");
  }
  function rvHeightMax(card) {
    return isCompactHtmlCard(card) ? 380 : 460;
  }
  function rvHeightKey(card) {
    const h = card?.dataset?.rvHash || "";
    if (!h) return "";
    return `${isCompactHtmlCard(card) ? "c" : "w"}:${h}`;
  }
  function rvRandToken() {
    if (typeof crypto !== "undefined" && typeof crypto.getRandomValues === "function") {
      const a = new Uint32Array(2);
      crypto.getRandomValues(a);
      return a[0].toString(36) + a[1].toString(36);
    }
    return Math.random().toString(36).slice(2) + Date.now().toString(36);
  }
  function mermaidConfig(isDark) {
    const sans = '-apple-system, BlinkMacSystemFont, "Inter", "PingFang SC", "Hiragino Sans GB", "Segoe UI", sans-serif';
    const bgCol = isDark ? "#111113" : "#ffffff";
    const inkCol = isDark ? "#ededeb" : "#111111";
    const edgeInk = isDark ? "#9e9e98" : "#63635d";
    const nodeStroke = isDark ? "#363640" : "#cecec8";
    const clusterStroke = isDark ? "#2c2c34" : "#dcdcd8";
    const linkCol = isDark ? "#747480" : "#787872";
    const arrowCol = isDark ? "#9c9ca8" : "#3f3f3a";
    const actorLineCol = isDark ? "#2c2c34" : "#dcdcd6";
    return {
      startOnLoad: false,
      securityLevel: "strict",
      suppressErrorRendering: true,
      logLevel: 5,
      fontFamily: sans,
      htmlLabels: false,
      theme: "base",
      themeVariables: isDark ? {
        darkMode: true,
        background: "#111113",
        fontFamily: sans,
        fontSize: "14px",
        primaryColor: "#1c1c21",
        primaryTextColor: "#ededeb",
        primaryBorderColor: "#363640",
        secondaryColor: "#222228",
        secondaryTextColor: "#ededeb",
        secondaryBorderColor: "#40404c",
        tertiaryColor: "#151518",
        tertiaryTextColor: "#ededeb",
        tertiaryBorderColor: "#2c2c34",
        lineColor: "#747480",
        textColor: "#ededeb",
        mainBkg: "#1c1c21",
        nodeBorder: "#363640",
        clusterBkg: "#151518",
        clusterBorder: "#2c2c34",
        defaultLinkColor: "#747480",
        titleColor: "#ededeb",
        edgeLabelBackground: "#111113",
        actorBkg: "#202026",
        actorBorder: "#40404c",
        actorTextColor: "#ededeb",
        actorLineColor: "#2c2c34",
        signalColor: "#9c9ca8",
        signalTextColor: "#ededeb",
        labelBoxBkgColor: "#151518",
        labelBoxBorderColor: "#2c2c34",
        labelTextColor: "#ededeb",
        loopTextColor: "#9e9e98",
        noteBkgColor: "#18181d",
        noteBorderColor: "#32323b",
        noteTextColor: "#ededeb",
        activationBkgColor: "#26262f",
        activationBorderColor: "#555562",
        sequenceNumberColor: "#111113",
        pie1: "#dcdcd9", pie2: "#a8a8a3", pie3: "#76767a", pie4: "#4d4d55", pie5: "#34343b", pie6: "#232329",
        pieStrokeColor: "#111113", pieStrokeWidth: "1px", pieOpacity: "0.95",
        pieSectionTextColor: "#111113", pieTitleTextColor: "#ededeb", pieLegendTextColor: "#c8c8c3",
        cScale0: "#1c1c21", cScale1: "#222228", cScale2: "#292932", cScale3: "#34343f",
        cScaleLabel0: "#ededeb", cScaleLabel1: "#ededeb", cScaleLabel2: "#ededeb", cScaleLabel3: "#ededeb",
      } : {
        darkMode: false,
        background: "#ffffff",
        fontFamily: sans,
        fontSize: "14px",
        primaryColor: "#ffffff",
        primaryTextColor: "#111111",
        primaryBorderColor: "#cecec8",
        secondaryColor: "#f5f5f3",
        secondaryTextColor: "#111111",
        secondaryBorderColor: "#b8b8b0",
        tertiaryColor: "#f7f7f6",
        tertiaryTextColor: "#111111",
        tertiaryBorderColor: "#dcdcd8",
        lineColor: "#787872",
        textColor: "#111111",
        mainBkg: "#ffffff",
        nodeBorder: "#cecec8",
        clusterBkg: "#f7f7f6",
        clusterBorder: "#dcdcd8",
        defaultLinkColor: "#787872",
        titleColor: "#111111",
        edgeLabelBackground: "#ffffff",
        actorBkg: "#f4f4f2",
        actorBorder: "#b8b8b0",
        actorTextColor: "#111111",
        actorLineColor: "#dcdcd6",
        signalColor: "#3f3f3a",
        signalTextColor: "#111111",
        labelBoxBkgColor: "#ffffff",
        labelBoxBorderColor: "#dcdcd8",
        labelTextColor: "#111111",
        loopTextColor: "#63635d",
        noteBkgColor: "#f7f7f5",
        noteBorderColor: "#dcdcd6",
        noteTextColor: "#111111",
        activationBkgColor: "#efefec",
        activationBorderColor: "#a8a8a0",
        sequenceNumberColor: "#ffffff",
        pie1: "#27272a", pie2: "#52525b", pie3: "#8e8e88", pie4: "#bdbdb7", pie5: "#dcdcd8", pie6: "#efefed",
        pieStrokeColor: "#ffffff", pieStrokeWidth: "1px", pieOpacity: "0.95",
        pieSectionTextColor: "#ffffff", pieTitleTextColor: "#111111", pieLegendTextColor: "#3f3f46",
        cScale0: "#ffffff", cScale1: "#f5f5f3", cScale2: "#ecece8", cScale3: "#dcdcd8",
        cScaleLabel0: "#111111", cScaleLabel1: "#111111", cScaleLabel2: "#111111", cScaleLabel3: "#111111",
      },
      themeCSS: [
        `:where(svg) { background: transparent; }`,
        `:where(.node rect, .node circle, .node ellipse, .node polygon, .node path, rect.actor, .note) { stroke: ${nodeStroke}; stroke-width: 1px; }`,
        `:where(.node rect, rect.actor, .note) { rx: 8px; ry: 8px; }`,
        `:where(.cluster rect) { stroke: ${clusterStroke}; stroke-width: 1px; stroke-dasharray: 4 3; rx: 10px; ry: 10px; }`,
        `:where(.flowchart-link, .edgePath path, .messageLine0, .messageLine1) { stroke: ${linkCol}; stroke-width: 1.25px; }`,
        `:where(.arrowheadPath, .marker) { fill: ${arrowCol}; stroke: ${arrowCol}; }`,
        `:where(.actor-line) { stroke: ${actorLineCol}; stroke-width: 1px; stroke-dasharray: 3 3; }`,
        `:where(.nodeLabel, .label, .node text, .node tspan, text.actor > tspan) { font-weight: 500; font-size: 14px; fill: ${inkCol}; }`,
        `:where(.edgeLabel, .edgeLabel p, .edgeLabel text, .edgeLabel tspan, .messageText) { font-weight: 400; font-size: 12.5px; color: ${edgeInk}; fill: ${edgeInk}; }`,
        `:where(.edgeLabel rect, .labelBkg) { fill: ${bgCol}; opacity: 1; rx: 4px; ry: 4px; }`,
        `:where(.cluster-label .nodeLabel, .cluster-label text, .cluster-label tspan) { font-weight: 500; font-size: 12px; color: ${edgeInk}; fill: ${edgeInk}; }`,
      ].join("\n"),
      flowchart: { htmlLabels: false, curve: "basis", padding: 12, nodeSpacing: 24, rankSpacing: 36, useMaxWidth: false },
      sequence: { useMaxWidth: false, diagramMarginX: 12, diagramMarginY: 10, boxMargin: 10, actorMargin: 40, messageMargin: 32, mirrorActors: false },
      gantt: { useMaxWidth: false },
      er: { useMaxWidth: false },
      state: { useMaxWidth: false },
      class: { useMaxWidth: false },
    };
  }
  function loadMermaid() {
    const existing = typeof mermaid !== "undefined" ? mermaid : globalThis.mermaid;
    if (existing && typeof existing.render === "function") return Promise.resolve(existing);
    if (mermaidLoadPromise) return mermaidLoadPromise;
    if (typeof document === "undefined" || !document.head) return Promise.reject(new Error("mermaid DOM unavailable"));
    mermaidLoadPromise = new Promise((resolve, reject) => {
      const s = document.createElement("script");
      s.src = RV_MERMAID_SCRIPT;
      s.async = true;
      s.onload = () => {
        const m = typeof mermaid !== "undefined" ? mermaid : globalThis.mermaid;
        if (m && typeof m.render === "function") resolve(m);
        else { mermaidLoadPromise = null; reject(new Error("mermaid unavailable")); }
      };
      s.onerror = () => {
        mermaidLoadPromise = null;
        reject(new Error("mermaid script load failed"));
      };
      document.head.appendChild(s);
    });
    return mermaidLoadPromise;
  }
  function isMobileMermaidViewport() {
    return typeof innerWidth === "number" && innerWidth <= 760;
  }
  function mermaidLayoutKey() {
    return isMobileMermaidViewport() ? "m" : "d";
  }
  function rewriteMermaidLrToTd(code) {
    const lines = String(code || "").split("\n");
    let inFrontmatter = false;
    for (let i = 0; i < lines.length; i++) {
      const trimmed = lines[i].trim();
      if (i === 0 && trimmed === "---") { inFrontmatter = true; continue; }
      if (inFrontmatter) { if (trimmed === "---") inFrontmatter = false; continue; }
      if (!trimmed || trimmed.startsWith("%%")) continue;
      const m = lines[i].match(/^(\s*(?:flowchart|graph)\s+)LR(\b.*)$/i);
      if (!m) return null;
      lines[i] = m[1] + "TD" + m[2];
      return lines.join("\n");
    }
    return null;
  }
  function extractSvgViewBoxWidth(svgHtml) {
    const s = String(svgHtml || "");
    const m = s.match(/\bviewBox\s*=\s*["']\s*[-+0-9.eE]+[\s,]+[-+0-9.eE]+[\s,]+([-+0-9.eE]+)[\s,]+[-+0-9.eE]+\s*["']/i);
    if (m) {
      const w = parseFloat(m[1]);
      if (Number.isFinite(w) && w > 0) return w;
    }
    const wm = s.match(/<svg\b[^>]*\bwidth\s*=\s*["']\s*([0-9.]+)(?:px)?\s*["']/i);
    if (wm) {
      const w = parseFloat(wm[1]);
      if (Number.isFinite(w) && w > 0) return w;
    }
    return 0;
  }
  function applyMermaidSvg(card, svg, themeKey, hash, layoutKey = mermaidLayoutKey(), opts = {}) {
    const stage = card.querySelector?.(".rv-mermaid-stage");
    if (!stage) return;
    withCollieStreamScrollAnchor(card, () => {
      stage.innerHTML = svg;
      const svgEl = stage.querySelector?.("svg");
      if (svgEl) {
        applyResponsiveSvgSizing(svgEl, "mermaid");
        for (const rect of svgEl.querySelectorAll?.(".node rect, rect.actor, .cluster rect") || []) {
          const w = parseFloat(rect.getAttribute?.("width") || "0");
          const h = parseFloat(rect.getAttribute?.("height") || "0");
          if ((!w || w >= 18) && (!h || h >= 18)) {
            const r = rect.closest?.(".cluster") ? "10" : "8";
            rect.setAttribute?.("rx", r);
            rect.setAttribute?.("ry", r);
          }
        }
      }
      stage.style.minHeight = "";
      card.dataset.rvRendered = `${themeKey}:${layoutKey}:${hash}`;
      card.dataset.rvTheme = themeKey;
      card.dataset.rvLayout = layoutKey;
      card.classList.remove("is-pending", "is-fallback");
      card.classList.add("is-ready");
      armRichDiagramReveal(card, stage, opts);
      const copyBtn = card.querySelector?.('[data-rv-copy-img="mermaid"]');
      if (copyBtn) copyBtn.hidden = card.dataset.rvMode === "source";
      const expandBtn = card.querySelector?.('[data-rv-expand="mermaid"]');
      if (expandBtn) expandBtn.hidden = false;
      const acts = card.querySelector?.(".rv-float-acts, .rv-bar");
      if (acts) acts.hidden = false;
      const showSource = card.dataset.rvMode === "source";
      stage.hidden = showSource;
      const srcEl = card.querySelector?.(".rv-source");
      if (srcEl) srcEl.hidden = !showSource;
      if (!showSource) {
        const hk = rvHeightKey(card);
        const mh = Math.round(stage.offsetHeight || 0);
        if (hk && mh > 40) {
          if (rvHeightCache.size >= RV_HEIGHT_CACHE_MAX) {
            const oldest = rvHeightCache.keys().next().value;
            if (oldest !== undefined) rvHeightCache.delete(oldest);
          }
          rvHeightCache.set(hk, mh);
        }
      }
      bindRichStageScroll(card, stage);
    });
  }
  function fallbackMermaidCard(card) {
    withCollieStreamScrollAnchor(card, () => {
      card.classList.remove("is-pending", "is-ready", "is-acts-open");
      card.classList.add("is-fallback");
      card.dataset.rvRendered = "fallback";
      const acts = card.querySelector?.(".rv-float-acts, .rv-bar");
      if (acts) acts.hidden = true;
      const stage = card.querySelector?.(".rv-mermaid-stage");
      if (stage) { stage.hidden = true; stage.style.minHeight = ""; }
      const srcEl = card.querySelector?.(".rv-source");
      if (srcEl) srcEl.hidden = false;
    });
  }
  function renderMermaidCard(card, opts = {}) {
    if (!card || card.dataset?.rvKind !== "mermaid") return;
    const hash = card.dataset.rvHash || "";
    const themeKey = currentVisualTheme();
    const layoutKey = mermaidLayoutKey();
    const cacheKey = `${themeKey}:${layoutKey}:${hash}`;
    if (!opts.force && card.dataset.rvRendered === cacheKey) return;
    if (!opts.force && card.dataset.rvRendered === "fallback") return;
    const cachedSvg = mermaidSvgCache.get(cacheKey);
    if (cachedSvg) {
      applyMermaidSvg(card, cachedSvg, themeKey, hash, layoutKey, opts);
      return;
    }
    if (card.dataset.rvRendering === cacheKey) return;
    const code = (card.querySelector?.(".rv-source code")?.textContent || "").trim();
    if (!code) { fallbackMermaidCard(card); return; }
    card.dataset.rvRendering = cacheKey;
    const stage = card.querySelector?.(".rv-mermaid-stage");
    if (stage && card.classList.contains("is-ready")) {
      const h = stage.offsetHeight || 0;
      if (h > 40) stage.style.minHeight = h + "px";
    }
    mermaidQueue = mermaidQueue.then(async () => {
      if (!card.isConnected) return;
      const curTheme = currentVisualTheme();
      const curLayout = mermaidLayoutKey();
      const curKey = `${curTheme}:${curLayout}:${hash}`;
      const hitNow = mermaidSvgCache.get(curKey);
      if (hitNow) {
        applyMermaidSvg(card, hitNow, curTheme, hash, curLayout, opts);
        return;
      }
      let m;
      try {
        m = await loadMermaid();
      } catch {
        if (card.isConnected) fallbackMermaidCard(card);
        return;
      }
      if (!card.isConnected) return;
      if (mermaidInitTheme !== curTheme) {
        m.initialize(mermaidConfig(curTheme === "dark"));
        mermaidInitTheme = curTheme;
      }
      const rid = `collie-mmd-${++mermaidRenderSeq}`;
      let ridTd = "";
      let tempHost = null;
      const cleanMermaidId = (id) => {
        if (!id) return;
        document.getElementById?.("d" + id)?.remove?.();
        const sEl = document.getElementById?.(id);
        if (sEl && !sEl.closest?.(".rv-mermaid-stage")) sEl.remove?.();
      };
      try {
        if (typeof m.parse === "function") {
          const valid = await m.parse(code, { suppressErrors: true });
          if (valid === false) {
            if (card.isConnected) fallbackMermaidCard(card);
            return;
          }
        }
        if (typeof document?.createElement === "function" && document.body) {
          tempHost = document.createElement("div");
          tempHost.style.cssText = "position:fixed;left:-99999px;top:0;width:820px;visibility:hidden;pointer-events:none;";
          document.body.appendChild(tempHost);
        }
        const res = await m.render(rid, code, tempHost || undefined);
        let svg = typeof res === "string" ? res : (res?.svg || "");
        cleanMermaidId(rid);
        if (!svg || !svg.includes("<svg")) {
          if (card.isConnected) fallbackMermaidCard(card);
          return;
        }
        if (curLayout === "m") {
          const tdCode = rewriteMermaidLrToTd(code);
          if (tdCode) {
            const lrW = extractSvgViewBoxWidth(svg);
            const containerW = (stage?.clientWidth > 0 ? stage.clientWidth : 0) || Math.max(280, (typeof innerWidth === "number" ? innerWidth : 390) - 34);
            if (lrW > containerW * 1.25) {
              try {
                ridTd = `collie-mmd-${++mermaidRenderSeq}`;
                const tdRes = await m.render(ridTd, tdCode, tempHost || undefined);
                const tdSvg = typeof tdRes === "string" ? tdRes : (tdRes?.svg || "");
                cleanMermaidId(ridTd);
                if (tdSvg && tdSvg.includes("<svg")) {
                  const tdW = extractSvgViewBoxWidth(tdSvg);
                  if (tdW > 0 && tdW < lrW * 0.9) svg = tdSvg;
                }
              } catch {}
            }
          }
        }
        if (tempHost) { tempHost.remove(); tempHost = null; }
        if (mermaidSvgCache.size >= MERMAID_CACHE_MAX) {
          const oldest = mermaidSvgCache.keys().next().value;
          if (oldest !== undefined) mermaidSvgCache.delete(oldest);
        }
        mermaidSvgCache.set(curKey, svg);
        if (card.isConnected) applyMermaidSvg(card, svg, curTheme, hash, curLayout, opts);
      } catch {
        if (card.isConnected) fallbackMermaidCard(card);
      } finally {
        if (card.dataset.rvRendering === cacheKey) delete card.dataset.rvRendering;
        if (tempHost) tempHost.remove();
        cleanMermaidId(rid);
        cleanMermaidId(ridTd);
        if (typeof requestAnimationFrame === "function") {
          await new Promise((r) => requestAnimationFrame(r));
        }
      }
    });
  }
