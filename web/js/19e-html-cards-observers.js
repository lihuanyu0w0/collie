  function collieThemeVarsCss() {
    return `<style id="collie-theme-vars">:root,:root[data-theme="light"]{color-scheme:light;--collie-bg:#ffffff;--collie-surface:#f7f7f6;--collie-surface-2:#efefed;--collie-ink:#111111;--collie-fg:#111111;--collie-fg-2:#55554f;--collie-muted:#8e8e88;--collie-line:#e9e9e6;--collie-line-2:#dcdcd8;--collie-accent:#111111;--collie-ok:#15803d;--collie-attn:#9e4908;--collie-danger:#b42318;--collie-font:${COLLIE_FONT_SANS};--collie-mono:${COLLIE_FONT_MONO}}:root[data-theme="dark"]{color-scheme:dark;--collie-bg:#111113;--collie-surface:#151518;--collie-surface-2:#1b1b1f;--collie-ink:#ededeb;--collie-fg:#ededeb;--collie-fg-2:#a8a8a3;--collie-muted:#858580;--collie-line:#26262b;--collie-line-2:#34343b;--collie-accent:#dcdcd9;--collie-ok:#58c285;--collie-attn:#e0a258;--collie-danger:#e38c85;--collie-font:${COLLIE_FONT_SANS};--collie-mono:${COLLIE_FONT_MONO}}:where(html){background:transparent}:where(body){background:transparent;color:var(--collie-ink);font-family:var(--collie-font);margin:0}</style>`;
  }
  function buildSandboxedCardSrcdoc(rawHtml, { frameId, token, isFragment, isDark, measure = true }) {
    const src = String(rawHtml || "");
    const theme = isDark ? "dark" : "light";
    const safeId = JSON.stringify(frameId || "");
    const safeTok = JSON.stringify(token || "");
    const safeTheme = JSON.stringify(theme);
    const varsStyle = collieThemeVarsCss();
    const bridge = measure
      ? `<script>(function(){try{var ID=${safeId},TOK=${safeTok},last=0,raf=0;function applyTheme(t){if(t!=="light"&&t!=="dark")return;var r=document.documentElement;r.dataset.theme=t;r.dataset.collieTheme=t;r.style.colorScheme=t;var m=document.querySelector('meta[name="color-scheme"]');if(m)m.content=t;}applyTheme(${safeTheme});function measure(){raf=0;try{var b=document.body;if(!b||!window.innerWidth||!window.innerHeight||document.visibilityState==="hidden")return;var h=0;var kids=b.children;if(kids&&kids.length){var maxB=0;for(var i=0;i<kids.length;i++){var tag=(kids[i].tagName||"").toUpperCase();if(tag==="SCRIPT"||tag==="STYLE")continue;var r=kids[i].getBoundingClientRect();if(r.bottom>maxB)maxB=r.bottom;}var cs=getComputedStyle(b);var pb=parseFloat(cs.paddingBottom)||0;if(maxB>0)h=Math.ceil(maxB+pb);}var overflowH=b.scrollHeight>window.innerHeight?b.scrollHeight:0;h=Math.ceil(Math.max(h,overflowH));if(h>0&&Math.abs(h-last)>=4){last=h;parent.postMessage({type:"collie:card-height",id:ID,token:TOK,height:h},"*");}}catch(e){}}function sched(){if(!raf)raf=requestAnimationFrame(measure);}window.addEventListener("message",function(ev){try{var d=ev&&ev.data;if(d&&(d.type==="collie-theme"||d.type==="collie:theme")&&(d.theme==="light"||d.theme==="dark")){applyTheme(d.theme);try{window.dispatchEvent(new CustomEvent("collie-theme",{detail:{theme:d.theme}}));}catch(e){}sched();}}catch(e){}});document.addEventListener("click",function(ev){try{if(ev.target&&ev.target.closest&&ev.target.closest("a,button,input,select,textarea,summary,label,[role=button]"))return;parent.postMessage({type:"collie:card-tap",id:ID,token:TOK},"*");}catch(e){}});if(document.readyState==="loading")document.addEventListener("DOMContentLoaded",sched,{once:true});else sched();window.addEventListener("load",sched,{once:true});if(typeof ResizeObserver==="function"&&document.body){new ResizeObserver(sched).observe(document.body);}setTimeout(sched,180);}catch(e){}})();<` + `/script>`
      : `<script>(function(){try{function applyTheme(t){if(t!=="light"&&t!=="dark")return;var r=document.documentElement;r.dataset.theme=t;r.dataset.collieTheme=t;r.style.colorScheme=t;var m=document.querySelector('meta[name="color-scheme"]');if(m)m.content=t;}applyTheme(${safeTheme});window.addEventListener("message",function(ev){try{var d=ev&&ev.data;if(d&&(d.type==="collie-theme"||d.type==="collie:theme")&&(d.theme==="light"||d.theme==="dark")){applyTheme(d.theme);try{window.dispatchEvent(new CustomEvent("collie-theme",{detail:{theme:d.theme}}));}catch(e){}}}catch(e){}});}catch(e){}})();<` + `/script>`;
    const hasDoc = /<!doctype\s+html|<html[\s>]/i.test(src);
    if (!hasDoc && isFragment) {
      return `<!doctype html><html lang="zh-CN" data-theme="${theme}" data-collie-theme="${theme}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="${theme}">${varsStyle}<style>:where(*){box-sizing:border-box}:where(html,body){margin:0;padding:0;background:transparent;color:var(--collie-ink);font-family:var(--collie-font);font-size:13.5px;line-height:1.55;overflow-x:hidden}</style></head><body>${src}${bridge}</body></html>`;
    }
    let out = src;
    if (/<html\b[^>]*>/i.test(out)) {
      out = out.replace(/<html\b([^>]*)>/i, (m, attrs) => {
        let nextAttrs = attrs;
        if (/\bdata-theme\s*=/i.test(nextAttrs)) {
          nextAttrs = nextAttrs.replace(/\bdata-theme\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/i, `data-theme="${theme}"`);
        } else {
          nextAttrs = `${nextAttrs} data-theme="${theme}"`;
        }
        return `<html${nextAttrs}>`;
      });
    }
    const metaCS = /<meta\b[^>]*name\s*=\s*["']color-scheme["']/i.test(out) ? "" : `<meta name="color-scheme" content="${theme}">`;
    const headInject = metaCS + varsStyle;
    if (/<head\b[^>]*>/i.test(out)) {
      out = out.replace(/<head\b[^>]*>/i, (m) => m + headInject);
    } else if (/<html\b[^>]*>/i.test(out)) {
      out = out.replace(/<html\b[^>]*>/i, (m) => m + `<head>${headInject}</head>`);
    } else {
      out = headInject + out;
    }
    if (/<\/body>/i.test(out)) return out.replace(/<\/body>/i, bridge + "</body>");
    if (/<\/html>/i.test(out)) return out.replace(/<\/html>/i, bridge + "</html>");
    return out + bridge;
  }
  function fmtHtmlCardSize(bytes) {
    const n = Number(bytes) || 0;
    if (n >= 1048576) return (n / 1048576).toFixed(1) + " MB";
    if (n >= 1024) return Math.round(n / 1024) + " KB";
    return n > 0 ? n + " B" : "";
  }
  function rememberDeferredHtmlSize(path, size) {
    if (!path || !(size > 0)) return;
    if (htmlFileDeferredSizes.size >= 64 && !htmlFileDeferredSizes.has(path)) {
      const oldest = htmlFileDeferredSizes.keys().next().value;
      if (oldest !== undefined) htmlFileDeferredSizes.delete(oldest);
    }
    htmlFileDeferredSizes.set(path, size);
  }
  function deferLargeHtmlCard(card, stage, title, size) {
    if (!card || !stage) return;
    const hash = card.dataset?.rvHash || "";
    const szText = fmtHtmlCardSize(size);
    const actLabel = tx("rv.htmlTapPreview", "点击加载预览");
    card.classList.remove("is-pending", "is-error", "is-ready");
    card.classList.add("is-deferred");
    card.dataset.rvDeferredHash = hash;
    if (size > 0) card.dataset.rvDeferredSize = String(size);
    delete card.dataset.rvMounting;
    if (stage.style) stage.style.height = "";
    const infoHtml = `<span class="rv-html-defer-ico" aria-hidden="true">${ICON_RV_VISUAL}</span>`
      + `<span class="rv-html-defer-name">${esc(title)}</span>`
      + (szText ? `<span class="rv-html-defer-sep" aria-hidden="true">·</span><span class="rv-html-defer-size">${esc(szText)}</span>` : "");
    stage.innerHTML = `<button type="button" class="rv-html-defer" data-rv-load-html aria-label="${esc(tx("rv.htmlTapPreviewAria", "加载 {name} 的内联预览", { name: title }))}"><span class="rv-html-defer-meta">${infoHtml}</span><span class="rv-html-defer-act">${esc(actLabel)}</span></button>`;
  }
  async function getCachedHtmlFile(path, opts = null) {
    const maxAutoBytes = opts && opts.maxAutoBytes > 0 ? opts.maxAutoBytes : 0;
    const now = Date.now();
    const hit = htmlFileCache.get(path);
    if (hit && now - hit.at < HTML_FILE_CACHE_TTL_MS) return hit.data;
    const inflightKey = (maxAutoBytes > 0 ? "auto:" : "full:") + path;
    let p = htmlFileInflight.get(inflightKey);
    if (!p) {
      p = fetchHtmlFile(path, fileTries(null, path), "", maxAutoBytes > 0 ? { maxAutoBytes } : null).then((data) => {
        htmlFileInflight.delete(inflightKey);
        if (data?.deferred) {
          rememberDeferredHtmlSize(path, data.size);
          return data;
        }
        if (data && typeof data.htmlText === "string") {
          if (htmlFileCache.size >= HTML_FILE_CACHE_MAX) {
            const oldest = htmlFileCache.keys().next().value;
            if (oldest !== undefined) htmlFileCache.delete(oldest);
          }
          htmlFileCache.set(path, { data, at: Date.now() });
        }
        return data;
      }).catch((err) => {
        htmlFileInflight.delete(inflightKey);
        throw err;
      });
      htmlFileInflight.set(inflightKey, p);
    }
    return p;
  }
  function disposeHtmlCardRec(rec) {
    if (!rec) return;
    clearTimeout(rec.revealFallbackTimer);
    clearTimeout(rec.heightRevealTimer);
    clearTimeout(rec.settleTimer);
    if (rec.raf1 && typeof cancelAnimationFrame === "function") cancelAnimationFrame(rec.raf1);
    if (rec.raf2 && typeof cancelAnimationFrame === "function") cancelAnimationFrame(rec.raf2);
    rec.revealFallbackTimer = rec.heightRevealTimer = rec.settleTimer = rec.raf1 = rec.raf2 = 0;
    if (rec.frameId) htmlCardFrames.delete(rec.frameId);
    _pendingHtmlCardHeights.delete(rec);
    if (rec.card && htmlCardByEl?.get(rec.card) === rec) htmlCardByEl.delete(rec.card);
  }
  function disposeHtmlCard(card) {
    if (!card) return;
    cancelHtmlDwellTimer(card);
    card._rvMountSeq = (card._rvMountSeq || 0) + 1;
    if (card.dataset) delete card.dataset.rvMounting;
    rvRevealCallbacks?.delete(card);
    const rec = htmlCardByEl?.get(card);
    if (rec) {
      disposeHtmlCardRec(rec);
      return;
    }
    for (const [, r] of htmlCardFrames) {
      if (r?.card === card) disposeHtmlCardRec(r);
    }
  }
  function hasMountedHtmlCardIn(root) {
    if (!root || !htmlCardFrames.size) return false;
    for (const rec of htmlCardFrames.values()) {
      const c = rec?.card;
      if (c && c.isConnected !== false && (root === c || root.contains?.(c))) return true;
    }
    return false;
  }
  function disposeHtmlCardsIn(root) {
    if (!root || root.nodeType !== 1) return;
    if (root.classList?.contains("rv-html-card")) disposeHtmlCard(root);
    if (root.childElementCount > 0 && typeof root.querySelectorAll === "function") {
      for (const c of root.querySelectorAll(".rv-html-card")) disposeHtmlCard(c);
    }
  }
  function pruneDisconnectedHtmlFrames() {
    for (const [id, rec] of [...htmlCardFrames.entries()]) {
      if (!rec?.iframe?.isConnected) {
        htmlCardFrames.delete(id);
        disposeHtmlCardRec(rec);
      }
    }
  }
  async function mountHtmlCard(card, opts = null) {
    if (!card) return;
    const kind = card.dataset?.rvKind;
    if (kind !== "html-file" && kind !== "html-code") return;
    const force = !!(opts && opts.force);
    const hash = card.dataset.rvHash || "";
    const stage = card.querySelector?.("[data-rv-stage]");
    if (!stage) return;
    const existingFrame = stage.querySelector?.("iframe") || null;
    if (card.dataset.rvMountedHash === hash && existingFrame) {
      const keepSk = !card.classList?.contains("is-ready");
      let keptSk = false;
      for (const ch of [...(stage.children || [])]) {
        if (ch === existingFrame) continue;
        if (keepSk && !keptSk && ch.classList?.contains("rv-html-skeleton")) { keptSk = true; continue; }
        ch.remove?.();
      }
      return;
    }
    if (!force && card.dataset.rvDeferredHash === hash && card.classList?.contains("is-deferred")) return;
    if (card.dataset.rvMounting === hash) return;
    const hKey = rvHeightKey(card);
    const prevH = hKey ? rvHeightCache.get(hKey) : 0;
    if (prevH && !stage.style.height) stage.style.height = prevH + "px";

    disposeHtmlCard(card);
    if (force && card.classList?.contains("is-deferred")) {
      card.classList.remove("is-deferred");
      card.classList.add("is-pending");
      delete card.dataset.rvDeferredHash;
      delete card.dataset.rvDeferredSize;
      stage.innerHTML = `<div class="rv-html-skeleton" aria-hidden="true"><span>${esc(kind === "html-file" ? tx("file.snapLoading", "加载预览中…") : tx("rv.htmlLoading", "渲染卡片中…"))}</span></div>`;
    }
    const mountSeq = (card._rvMountSeq = (card._rvMountSeq || 0) + 1);
    card.dataset.rvMounting = hash;
    const allowDefer = !force && card.dataset.rvRevealed !== "1";
    let rawHtml = "";
    let title = card.dataset.rvTitle || tx("file.htmlPreviewTitle", "HTML 预览");
    if (kind === "html-file") {
      const path = card.dataset.rvPath || "";
      title = baseFileName(path);
      if (allowDefer) {
        const knownDef = htmlFileDeferredSizes.get(path);
        if (knownDef > HTML_LARGE_INLINE_BYTES) {
          deferLargeHtmlCard(card, stage, title, knownDef);
          return;
        }
        const hit = htmlFileCache.get(path);
        const hitSize = hit && Date.now() - hit.at < HTML_FILE_CACHE_TTL_MS
          ? Math.max(hit.data?.size || 0, hit.data?.htmlText?.length || 0)
          : 0;
        if (hitSize > HTML_LARGE_INLINE_BYTES) {
          rememberDeferredHtmlSize(path, hitSize);
          deferLargeHtmlCard(card, stage, title, hitSize);
          return;
        }
      }
      try {
        const hf = await getCachedHtmlFile(path, allowDefer ? { maxAutoBytes: HTML_LARGE_INLINE_BYTES } : null);
        if (!card.isConnected || card._rvMountSeq !== mountSeq) {
          if (card.dataset.rvMounting === hash) delete card.dataset.rvMounting;
          return;
        }
        if (hf?.deferred) {
          deferLargeHtmlCard(card, stage, title, hf.size);
          return;
        }
        if (!hf || typeof hf.htmlText !== "string") {
          withCollieStreamScrollAnchor(card, () => {
            card.classList.remove("is-pending");
            card.classList.add("is-error");
            stage.innerHTML = `<div class="rv-html-err">${esc(tx("rv.htmlNotFound", "未找到这个 HTML 文件，可点下方「在抽屉打开」重试。"))}</div>`;
            stage.style.height = "auto";
          });
          delete card.dataset.rvMounting;
          return;
        }
        const fileSize = Math.max(hf.size || 0, hf.htmlText.length);
        if (allowDefer && fileSize > HTML_LARGE_INLINE_BYTES) {
          rememberDeferredHtmlSize(path, fileSize);
          deferLargeHtmlCard(card, stage, title, fileSize);
          return;
        }
        rawHtml = hf.htmlText;
      } catch (err) {
        if (!card.isConnected || card._rvMountSeq !== mountSeq) {
          if (card.dataset.rvMounting === hash) delete card.dataset.rvMounting;
          return;
        }
        withCollieStreamScrollAnchor(card, () => {
          card.classList.remove("is-pending");
          card.classList.add("is-error");
          stage.innerHTML = `<div class="rv-html-err">${esc(err?.message || tx("rv.htmlLoadErr", "加载 HTML 预览失败"))}</div>`;
          stage.style.height = "auto";
        });
        delete card.dataset.rvMounting;
        return;
      }
    } else {
      rawHtml = card.querySelector?.(".rv-source code")?.textContent || "";
      if (allowDefer && rawHtml.length > HTML_LARGE_INLINE_BYTES) {
        deferLargeHtmlCard(card, stage, title, rawHtml.length);
        return;
      }
    }
    if (!card.isConnected || card._rvMountSeq !== mountSeq) {
      if (card.dataset.rvMounting === hash) delete card.dataset.rvMounting;
      return;
    }
    pruneDisconnectedHtmlFrames();
    const frameId = `rvf-${++rvFrameSeq}`;
    const token = rvRandToken();
    const curTheme = currentVisualTheme();
    const instantReveal = card.dataset.rvRevealed === "1" || prefersReducedMotion();
    const iframe = document.createElement("iframe");
    iframe.className = instantReveal ? "rv-html-frame is-loading is-settled" : "rv-html-frame is-loading";
    iframe.setAttribute("sandbox", HTML_SANDBOX_ATTR);
    iframe.setAttribute("referrerpolicy", "no-referrer");
    iframe.setAttribute("allow", "focus-without-user-activation 'none'");
    iframe.setAttribute("title", title);
    if (iframe.style) iframe.style.colorScheme = curTheme;
    const pinnedOrigin = typeof Origin === "function" ? new Origin() : null;
    let keptSk = false;
    for (const ch of [...(stage.children || [])]) {
      if (!instantReveal && !keptSk && ch.classList?.contains("rv-html-skeleton")) { keptSk = true; continue; }
      ch.remove?.();
    }
    stage.appendChild(iframe);

    let frameArmed = instantReveal || typeof requestAnimationFrame !== "function";
    let pendingReveal = false;
    let revealScheduled = false;
    let revealed = false;

    const removeAllSkels = () => {
      for (const ch of [...(stage.children || [])]) {
        if (ch !== iframe && ch.classList?.contains("rv-html-skeleton")) ch.remove?.();
      }
    };
    const settleFrame = () => {
      clearTimeout(rec.settleTimer);
      rec.settleTimer = 0;
      if (card._rvMountSeq !== mountSeq || !iframe.isConnected) return;
      iframe.classList.add("is-settled");
      removeAllSkels();
    };
    const finishReveal = () => {
      if (revealed || card._rvMountSeq !== mountSeq) return;
      if (!card.isConnected || !iframe.isConnected) return;
      revealed = true;
      clearTimeout(rec.revealFallbackTimer);
      rec.revealFallbackTimer = 0;
      clearTimeout(rec.heightRevealTimer);
      rec.heightRevealTimer = 0;
      rec.revealed = true;
      card.dataset.rvRevealed = "1";
      card.classList.remove("is-pending", "is-error");
      card.classList.add("is-ready");
      iframe.classList.remove("is-loading");
      iframe.classList.add("is-loaded");
      if (instantReveal) {
        settleFrame();
        return;
      }
      const sk = stage.querySelector?.(".rv-html-skeleton");
      if (sk) fadeOutAndRemoveEl(sk, 220);
      if (typeof iframe.addEventListener === "function") {
        const onEnd = (ev) => {
          if (ev && ev.target !== iframe) return;
          iframe.removeEventListener?.("transitionend", onEnd);
          settleFrame();
        };
        iframe.addEventListener("transitionend", onEnd);
      }
      rec.settleTimer = setTimeout(settleFrame, 260);
    };
    const triggerReveal = () => {
      if (revealed || revealScheduled || card._rvMountSeq !== mountSeq) return;
      revealScheduled = true;
      clearTimeout(rec.revealFallbackTimer);
      rec.revealFallbackTimer = 0;
      clearTimeout(rec.heightRevealTimer);
      rec.heightRevealTimer = 0;
      if (!frameArmed) {
        pendingReveal = true;
        return;
      }
      scheduleRichReveal(card, finishReveal);
    };
    const rec = {
      frameId, iframe, card, stage, hash, token,
      pinnedOrigin, originPinned: false,
      updates: 0, lastH: prevH || 0,
      revealed: false,
      triggerReveal,
      heightRevealTimer: 0,
      revealFallbackTimer: 0,
      settleTimer: 0,
      raf1: 0,
      raf2: 0,
    };
    htmlCardFrames.set(frameId, rec);
    htmlCardByEl?.set(card, rec);
    if (!frameArmed) {
      rec.raf1 = requestAnimationFrame(() => {
        rec.raf1 = 0;
        if (card._rvMountSeq !== mountSeq) return;
        frameArmed = true;
        if (pendingReveal && !revealed && card.isConnected) {
          pendingReveal = false;
          rec.raf2 = requestAnimationFrame(() => {
            rec.raf2 = 0;
            if (!revealed && card._rvMountSeq === mountSeq && card.isConnected) scheduleRichReveal(card, finishReveal);
          });
        }
      });
    }
    iframe.addEventListener?.("load", () => {
      if (card._rvMountSeq !== mountSeq || !iframe.isConnected) return;
      const liveTheme = currentVisualTheme();
      if (iframe.style) iframe.style.colorScheme = liveTheme;
      try { iframe.contentWindow?.postMessage({ type: "collie-theme", theme: liveTheme }, "*"); } catch {}
      triggerReveal();
    });
    rec.revealFallbackTimer = setTimeout(() => {
      rec.revealFallbackTimer = 0;
      triggerReveal();
    }, 2400);
    iframe.srcdoc = buildSandboxedCardSrcdoc(rawHtml, {
      frameId, token,
      isFragment: kind === "html-code",
      isDark: curTheme === "dark",
    });
    card.dataset.rvMountedHash = hash;
    delete card.dataset.rvMounting;
  }
  function isCoarseRvPointer() {
    try {
      if (typeof matchMedia === "function" && matchMedia("(pointer: coarse)").matches) return true;
    } catch {}
    return typeof innerWidth === "number" && innerWidth <= 760;
  }
  function closeOtherRvFloatActs(exceptCard) {
    for (const open of document.querySelectorAll?.(".rv-card.is-acts-open") || []) {
      if (open !== exceptCard) open.classList.remove("is-acts-open");
    }
  }
  const _pendingHtmlCardHeights = new Map();
  function applyHtmlCardHeight(rec, clamped, opts = {}) {
    if (!rec?.iframe?.isConnected || !rec.stage) return;
    withCollieStreamScrollAnchor(rec.card, () => {
      rec.lastH = clamped;
      rec.stage.style.height = clamped + "px";
      const hk = rvHeightKey(rec.card);
      if (hk) {
        if (rvHeightCache.size >= RV_HEIGHT_CACHE_MAX) {
          const oldest = rvHeightCache.keys().next().value;
          if (oldest !== undefined) rvHeightCache.delete(oldest);
        }
        rvHeightCache.set(hk, clamped);
      }
    }, { skipStick: !!opts.skipStick });
  }
  function handleRichCardMessage(ev) {
    const data = ev?.data;
    if (!data || typeof data !== "object") return;
    const isBridge = data.type === "collie:card-height";
    const isCardTap = data.type === "collie:card-tap";
    const isUserResize = data.type === "collie:resize";
    if (!isBridge && !isCardTap && !isUserResize) return;
    let rec = null;
    if ((isBridge || isCardTap) && typeof data.id === "string") {
      rec = htmlCardFrames.get(data.id) || null;
      if (!rec || data.token !== rec.token) return;
    } else if (isUserResize) {
      for (const r of htmlCardFrames.values()) {
        if (r?.iframe?.contentWindow && ev.source === r.iframe.contentWindow) { rec = r; break; }
      }
    }
    if (!rec || !rec.iframe?.isConnected || !rec.iframe.contentWindow || ev.source !== rec.iframe.contentWindow) return;
    if (typeof Origin === "function" && typeof Origin.from === "function") {
      try {
        const senderOrigin = Origin.from(ev);
        if (!rec.originPinned) {
          rec.pinnedOrigin = senderOrigin;
          rec.originPinned = true;
        } else if (!senderOrigin.isSameOrigin(rec.pinnedOrigin)) {
          return;
        }
      } catch {
      }
    }
    if (isCardTap) {
      if (isCoarseRvPointer() && rec.card) {
        const next = !rec.card.classList.contains("is-acts-open");
        closeOtherRvFloatActs(next ? rec.card : null);
        rec.card.classList.toggle("is-acts-open", next);
      }
      return;
    }
    const rawH = Number(data.height);
    if (!Number.isFinite(rawH) || rawH <= 0) return;
    if (rec.stage?.hidden || rec.card?.dataset?.rvMode === "source" || rec.card?.closest?.(".is-parked, .is-layout-parked")) return;
    if (!rec.revealed && !rec.heightRevealTimer && typeof rec.triggerReveal === "function") {
      rec.heightRevealTimer = setTimeout(() => {
        rec.heightRevealTimer = 0;
        rec.triggerReveal();
      }, 220);
    }
    if (rec.updates >= 24) return;
    const maxH = rvHeightMax(rec.card);
    const clamped = Math.round(Math.max(64, Math.min(maxH, rawH + 2)));
    if (Math.abs(clamped - (rec.lastH || 0)) < 4) return;
    rec.updates++;
    if (isLayoutGliding()) {
      _pendingHtmlCardHeights.set(rec, clamped);
      return;
    }
    applyHtmlCardHeight(rec, clamped);
  }
  if (typeof addEventListener === "function") {
    addEventListener("message", handleRichCardMessage);
  }
  function carryRichVisualState(oldEl, newEl) {
    if (!oldEl || !newEl) return;
    const oldCards = oldEl.querySelectorAll?.(".rv-card[data-rv-hash]");
    const newCards = newEl.querySelectorAll?.(".rv-card[data-rv-hash]");
    if (!oldCards?.length || !newCards?.length) return;
    const buckets = new Map();
    for (const oc of oldCards) {
      const k = `${oc.dataset?.rvKind || ""}:${oc.dataset?.rvHash || ""}`;
      if (!buckets.has(k)) buckets.set(k, []);
      buckets.get(k).push(oc);
    }
    const curTheme = currentVisualTheme();
    const curLayout = mermaidLayoutKey();
    for (const nc of newCards) {
      const kind = nc.dataset?.rvKind || "";
      const hash = nc.dataset?.rvHash || "";
      const q = buckets.get(`${kind}:${hash}`);
      const oc = q?.shift();
      if (!oc) continue;
      if (oc.dataset?.rvMode === "source") {
        setRichCardMode(nc, "source");
      }
      if (oc.dataset?.rvRevealed === "1") {
        nc.dataset.rvRevealed = "1";
      }
      if (kind === "mermaid") {
        const svg = mermaidSvgCache.get(`${curTheme}:${curLayout}:${hash}`);
        if (svg) applyMermaidSvg(nc, svg, curTheme, hash, curLayout, { noReveal: true });
      } else if (kind === "svg") {
        const entry = svgSanitizedCache.get(hash);
        if (entry) {
          if (oc.classList?.contains("is-anim-paused")) nc.classList.add("is-anim-paused");
          applySanitizedSvg(nc, entry, hash, { noReveal: true });
        }
      } else if (kind === "html-file" || kind === "html-code") {
        const oh = oc.querySelector?.("[data-rv-stage]")?.style?.height;
        const ns = nc.querySelector?.("[data-rv-stage]");
        if (oh && ns) ns.style.height = oh;
        if (oc.dataset?.rvDeferredHash === hash && oc.classList?.contains("is-deferred") && ns) {
          const defTitle = kind === "html-file" ? baseFileName(nc.dataset?.rvPath || "") : (nc.dataset?.rvTitle || tx("file.htmlPreviewTitle", "HTML 预览"));
          deferLargeHtmlCard(nc, ns, defTitle, +oc.dataset.rvDeferredSize || 0);
        }
      }
    }
  }
  function setRichCardMode(card, mode) {
    if (!card) return;
    withCollieStreamScrollAnchor(card, () => {
      const kind = card.dataset?.rvKind || "";
      const isDiagram = kind === "mermaid" || kind === "svg";
      const showSource = mode === "source";
      card.dataset.rvMode = showSource ? "source" : (isDiagram ? "diagram" : "preview");
      const stage = card.querySelector?.(".rv-mermaid-stage, .rv-svg-stage, .rv-html-stage");
      const srcEl = card.querySelector?.(".rv-source");
      if (stage) stage.hidden = showSource;
      if (srcEl) srcEl.hidden = !showSource;
      const copyImgBtn = card.querySelector?.("[data-rv-copy-img]");
      if (copyImgBtn && card.classList?.contains("is-ready")) copyImgBtn.hidden = showSource;
      if (!showSource && isDiagram) syncRichStageScroll(card);
      if (!showSource && (kind === "html-file" || kind === "html-code")) {
        const f = stage?.querySelector?.("iframe");
        if (f?.contentWindow) {
          try { f.contentWindow.postMessage({ type: "collie-theme", theme: currentVisualTheme() }, "*"); } catch {}
        }
      }
      const btn = card.querySelector?.('[data-rv-toggle="source"]');
      if (btn) {
        btn.setAttribute("aria-pressed", showSource ? "true" : "false");
        btn.classList.toggle("on", showSource);
        if (btn.classList?.contains("rv-ico")) {
          btn.innerHTML = showSource ? ICON_RV_VISUAL : ICON_RV_CODE;
        } else {
          btn.textContent = showSource ? (isDiagram ? tx("rv.btnDiagram", "图表") : tx("rv.btnPreview", "预览")) : tx("rv.btnSource", "源码");
        }
        const lbl = showSource ? (isDiagram ? tx("rv.backDiagram", "切回图表") : tx("rv.backPreview", "切回预览")) : tx("rv.viewSource", "查看源码");
        btn.title = lbl;
        btn.setAttribute("aria-label", lbl);
      }
    });
  }
  function activateRichCard(card) {
    if (!card || !card.isConnected) return;
    const kind = card.dataset?.rvKind;
    if (kind === "mermaid") renderMermaidCard(card);
    else if (kind === "svg") renderSvgCard(card);
    else if (kind === "html-file" || kind === "html-code") mountHtmlCard(card);
  }
  const rvRootObservers = typeof WeakMap === "function" ? new WeakMap() : null;
  let rvDefaultObserver = null;
  const rvHtmlFileObservers = typeof WeakMap === "function" ? new WeakMap() : null;
  let rvDefaultHtmlFileObserver = null;
  const rvHtmlScrollStates = typeof WeakMap === "function" ? new WeakMap() : null;
  const rvDefaultHtmlScrollState = { lastScrollAt: 0, flushTimer: 0, visible: new Set(), obs: null, bound: false };
  const rvHtmlDwellTimers = typeof WeakMap === "function" ? new WeakMap() : null;

  function cancelHtmlDwellTimer(card) {
    if (!card || !rvHtmlDwellTimers) return;
    const tid = rvHtmlDwellTimers.get(card);
    if (tid) {
      clearTimeout(tid);
      rvHtmlDwellTimers.delete(card);
    }
  }
  function isHtmlScrollerActive(scroller, st) {
    if (scroller?.classList?.contains?.("is-scrolling")) return true;
    if (st && st.lastScrollAt > 0) {
      const now = typeof performance !== "undefined" ? performance.now() : Date.now();
      if (now - st.lastScrollAt < HTML_FILE_SCROLL_IDLE_MS) return true;
    }
    return false;
  }
  function flushVisibleHtmlFileCards(scroller, st) {
    if (!st || !st.visible.size) return;
    if (isHtmlScrollerActive(scroller, st)) {
      if (!st.flushTimer) {
        st.flushTimer = setTimeout(() => {
          st.flushTimer = 0;
          flushVisibleHtmlFileCards(scroller, st);
        }, 80);
      }
      return;
    }
    for (const card of [...st.visible]) {
      if (!card || card.isConnected === false) {
        st.visible.delete(card);
        cancelHtmlDwellTimer(card);
        continue;
      }
      scheduleHtmlFileCardMount(card, scroller, st, true);
    }
  }
  function bindHtmlScrollTarget(target, scroller, st) {
    if (!target || typeof target.addEventListener !== "function") return;
    target.addEventListener("scroll", () => {
      st.lastScrollAt = typeof performance !== "undefined" ? performance.now() : Date.now();
      for (const c of st.visible) cancelHtmlDwellTimer(c);
      clearTimeout(st.flushTimer);
      st.flushTimer = setTimeout(() => { st.flushTimer = 0; flushVisibleHtmlFileCards(scroller, st); }, HTML_FILE_SCROLL_IDLE_MS);
    }, { passive: true });
    target.addEventListener("scrollend", () => {
      st.lastScrollAt = 0;
      clearTimeout(st.flushTimer);
      st.flushTimer = 0;
      flushVisibleHtmlFileCards(scroller, st);
    }, { passive: true });
  }
  function getHtmlScrollState(scroller) {
    if (!scroller || !rvHtmlScrollStates) {
      if (!rvDefaultHtmlScrollState.bound) {
        rvDefaultHtmlScrollState.bound = true;
        bindHtmlScrollTarget(typeof window !== "undefined" ? window : null, null, rvDefaultHtmlScrollState);
      }
      return rvDefaultHtmlScrollState;
    }
    let st = rvHtmlScrollStates.get(scroller);
    if (!st) {
      st = { lastScrollAt: 0, flushTimer: 0, visible: new Set(), obs: null };
      rvHtmlScrollStates.set(scroller, st);
      bindHtmlScrollTarget(scroller, scroller, st);
    }
    return st;
  }
  function armHtmlScrollFlush(scroller, st, ms) {
    if (!st || st.flushTimer) return;
    st.flushTimer = setTimeout(() => { st.flushTimer = 0; flushVisibleHtmlFileCards(scroller, st); }, ms);
  }
  function scheduleHtmlFileCardMount(card, scroller, st, settled = false) {
    if (!card || card.isConnected === false) return;
    const hash = card.dataset?.rvHash || "";
    const stage = card.querySelector?.("[data-rv-stage]");
    if (
      (card.dataset.rvMountedHash === hash && stage?.querySelector?.("iframe")) ||
      card.dataset.rvMounting === hash ||
      (card.dataset.rvDeferredHash === hash && card.classList?.contains("is-deferred"))
    ) {
      st?.visible?.delete(card);
      cancelHtmlDwellTimer(card);
      st?.obs?.unobserve?.(card);
      return;
    }
    if (isHtmlScrollerActive(scroller, st)) {
      cancelHtmlDwellTimer(card);
      armHtmlScrollFlush(scroller, st, HTML_FILE_SCROLL_IDLE_MS);
      return;
    }
    if (settled) {
      cancelHtmlDwellTimer(card);
      st?.visible?.delete(card);
      st?.obs?.unobserve?.(card);
      mountHtmlCard(card);
      return;
    }
    if (rvHtmlDwellTimers?.has(card)) return;
    const tid = setTimeout(() => {
      rvHtmlDwellTimers?.delete(card);
      if (!card.isConnected || !st?.visible?.has(card)) return;
      if (isHtmlScrollerActive(scroller, st)) { armHtmlScrollFlush(scroller, st, HTML_FILE_SCROLL_IDLE_MS); return; }
      st.visible.delete(card);
      st.obs?.unobserve?.(card);
      mountHtmlCard(card);
    }, HTML_FILE_DWELL_MS);
    rvHtmlDwellTimers?.set(card, tid);
  }
  function getHtmlFileObserver(card) {
    if (typeof IntersectionObserver !== "function") return null;
    const scroller = card?.closest?.(".viewer, #fv-body, #rv-scroller, .mem-scroll, #v-memory") || null;
    const st = getHtmlScrollState(scroller);
    const onEntries = (entries, io) => {
      rvIOSeen = true;
      for (const entry of entries) {
        const el = entry.target;
        if (el.isConnected === false) {
          st.visible.delete(el);
          cancelHtmlDwellTimer(el);
          io.unobserve(el);
          continue;
        }
        if (entry.isIntersecting) {
          st.visible.add(el);
          scheduleHtmlFileCardMount(el, scroller, st, false);
        } else {
          st.visible.delete(el);
          cancelHtmlDwellTimer(el);
        }
      }
    };
    if (scroller && rvHtmlFileObservers) {
      let obs = rvHtmlFileObservers.get(scroller);
      if (!obs) {
        obs = new IntersectionObserver(onEntries, { root: scroller, rootMargin: "80px 0px" });
        rvHtmlFileObservers.set(scroller, obs);
      }
      st.obs = obs;
      return obs;
    }
    if (!rvDefaultHtmlFileObserver) {
      rvDefaultHtmlFileObserver = new IntersectionObserver(onEntries, { rootMargin: "80px 0px" });
    }
    st.obs = rvDefaultHtmlFileObserver;
    return rvDefaultHtmlFileObserver;
  }
  function getRichVisualObserver(card) {
    if (typeof IntersectionObserver !== "function") return null;
    const scroller = card?.closest?.(".viewer, #fv-body, #rv-scroller, .mem-scroll, #v-memory") || null;
    if (scroller && rvRootObservers) {
      let obs = rvRootObservers.get(scroller);
      if (!obs) {
        obs = new IntersectionObserver((entries, io) => {
          rvIOSeen = true;
          for (const entry of entries) {
            if (!entry.isIntersecting) continue;
            io.unobserve(entry.target);
            activateRichCard(entry.target);
          }
        }, { root: scroller, rootMargin: "360px 0px" });
        rvRootObservers.set(scroller, obs);
      }
      return obs;
    }
    if (!rvDefaultObserver) {
      rvDefaultObserver = new IntersectionObserver((entries, io) => {
        rvIOSeen = true;
        for (const entry of entries) {
          if (!entry.isIntersecting) continue;
          io.unobserve(entry.target);
          activateRichCard(entry.target);
        }
      }, { rootMargin: "360px 0px" });
    }
    return rvDefaultObserver;
  }
  function observeRichVisuals(root) {
    if (!root || root.nodeType !== 1) return;
    const cards = [];
    if (root.classList?.contains("rv-card") && root.dataset?.rvKind) cards.push(root);
    if (root.childElementCount > 0) {
      for (const c of root.querySelectorAll?.(".rv-card[data-rv-kind]") || []) cards.push(c);
    }
    if (!cards.length) return;
    const curTheme = currentVisualTheme();
    const curLayout = mermaidLayoutKey();
    for (const card of cards) {
      const kind = card.dataset.rvKind;
      const hash = card.dataset.rvHash || "";
      if (kind === "mermaid") {
        const cachedSvg = mermaidSvgCache.get(`${curTheme}:${curLayout}:${hash}`);
        if (cachedSvg && card.dataset.rvRendered !== `${curTheme}:${curLayout}:${hash}`) {
          applyMermaidSvg(card, cachedSvg, curTheme, hash, curLayout);
          card.dataset.rvWatched = "1";
          continue;
        }
        const hk = rvHeightKey(card);
        const prevH = hk ? rvHeightCache.get(hk) : 0;
        const st = card.querySelector?.(".rv-mermaid-stage");
        if (prevH && st && !st.style.minHeight) st.style.minHeight = prevH + "px";
      } else if (kind === "svg") {
        const cachedEntry = svgSanitizedCache.get(hash);
        if (cachedEntry && card.dataset.rvRendered !== `svg:${hash}`) {
          applySanitizedSvg(card, cachedEntry, hash);
          card.dataset.rvWatched = "1";
          continue;
        }
      } else if (kind === "html-file" || kind === "html-code") {
        const st = card.querySelector?.("[data-rv-stage]");
        if (card.dataset.rvMountedHash === hash && st?.querySelector?.("iframe")) {
          card.dataset.rvWatched = "1";
          continue;
        }
        if (card.dataset.rvDeferredHash === hash && card.classList?.contains("is-deferred")) {
          card.dataset.rvWatched = "1";
          continue;
        }
        const hk = rvHeightKey(card);
        const prevH = hk ? rvHeightCache.get(hk) : 0;
        if (prevH && st && !st.style.height) st.style.height = prevH + "px";
      }
      if (card.dataset.rvWatched === "1") continue;
      card.dataset.rvWatched = "1";
      const obs = kind === "html-file" ? getHtmlFileObserver(card) : getRichVisualObserver(card);
      if (obs) obs.observe(card);
      else activateRichCard(card);
    }
  }
  let rvThemeMermaidRAF = 0;
  function isRichCardHiddenOrParked(card) {
    if (!card) return true;
    return !!card.closest?.(".is-parked, .is-layout-parked, [hidden]");
  }
  function flushVisibleMermaidTheme() {
    rvThemeMermaidRAF = 0;
    const liveTheme = currentVisualTheme();
    for (const card of document.querySelectorAll?.(".rv-mermaid.is-ready") || []) {
      if (card.dataset?.rvTheme !== liveTheme && !isRichCardHiddenOrParked(card)) {
        renderMermaidCard(card, { force: true, noReveal: true });
      }
    }
  }
  function onRichVisualThemeChange() {
    const nextTheme = currentVisualTheme();
    if (nextTheme === rvLastTheme) return;
    rvLastTheme = nextTheme;
    if (typeof requestAnimationFrame === "function") {
      if (rvThemeMermaidRAF) cancelAnimationFrame(rvThemeMermaidRAF);
      rvThemeMermaidRAF = requestAnimationFrame(flushVisibleMermaidTheme);
    } else {
      flushVisibleMermaidTheme();
    }
    pruneDisconnectedHtmlFrames();
    for (const rec of htmlCardFrames.values()) {
      if (isRichCardHiddenOrParked(rec.card)) continue;
      if (rec.iframe?.style) rec.iframe.style.colorScheme = nextTheme;
      try {
        rec.iframe?.contentWindow?.postMessage({ type: "collie-theme", theme: nextTheme }, "*");
      } catch {}
    }
    for (const frame of document.querySelectorAll?.("iframe.fv-html-sandbox") || []) {
      if (isRichCardHiddenOrParked(frame)) continue;
      if (frame?.style) frame.style.colorScheme = nextTheme;
      try {
        frame.contentWindow?.postMessage({ type: "collie-theme", theme: nextTheme }, "*");
      } catch {}
    }
  }
  function syncHtmlCardsOnShow(root) {
    pruneDisconnectedHtmlFrames();
    const liveTheme = currentVisualTheme();
    const scope = root && typeof root.querySelectorAll === "function" ? root : document;
    for (const card of scope.querySelectorAll?.(".rv-mermaid.is-ready") || []) {
      if (card.dataset?.rvTheme !== liveTheme && !isRichCardHiddenOrParked(card)) {
        renderMermaidCard(card, { force: true, noReveal: true });
      }
    }
    for (const rec of htmlCardFrames.values()) {
      if (root && rec.card && typeof root.contains === "function" && !root.contains(rec.card)) continue;
      if (rec.iframe?.style) rec.iframe.style.colorScheme = liveTheme;
      if (rec.revealed && rec.stage) {
        for (const ch of [...(rec.stage.children || [])]) {
          if (ch !== rec.iframe && ch.classList?.contains("rv-html-skeleton")) ch.remove?.();
        }
        rec.iframe?.classList?.add("is-settled");
      }
      if (!rec.stage?.hidden && rec.card?.dataset?.rvMode !== "source") {
        try { rec.iframe?.contentWindow?.postMessage({ type: "collie-theme", theme: liveTheme }, "*"); } catch {}
      }
    }
  }
  function onRichVisualViewportChange() {
    const nextLayout = mermaidLayoutKey();
    for (const card of document.querySelectorAll?.(".rv-mermaid.is-ready") || []) {
      if (card.dataset?.rvLayout !== nextLayout) renderMermaidCard(card, { force: true, noReveal: true });
    }
    pruneDisconnectedHtmlFrames();
    for (const rec of htmlCardFrames.values()) {
      const maxH = rvHeightMax(rec.card);
      if (rec.lastH > maxH) applyHtmlCardHeight(rec, maxH, { skipStick: true });
    }
  }
  if (typeof addEventListener === "function") {
    rvLastTheme = currentVisualTheme();
    addEventListener("collie:theme", onRichVisualThemeChange);
  }
  darkMQ?.addEventListener?.("change", onRichVisualThemeChange);
  rvReducedMotionMQ?.addEventListener?.("change", () => {
    for (const card of document.querySelectorAll?.('.rv-svg[data-rv-animated="1"]') || []) {
      syncSvgAnimState(card);
    }
  });
  try {
    const rvMobileMQ = typeof matchMedia === "function" ? matchMedia("(max-width: 760px)") : null;
    rvMobileMQ?.addEventListener?.("change", onRichVisualViewportChange);
  } catch {}
  document.addEventListener?.("click", (ev) => {
    const animBtn = ev.target?.closest?.("[data-rv-anim-toggle]");
    if (animBtn) {
      const card = animBtn.closest(".rv-svg");
      if (card) {
        ev.preventDefault();
        card.classList.toggle("is-anim-paused");
        syncSvgAnimState(card);
      }
      return;
    }
    const toggleBtn = ev.target?.closest?.('[data-rv-toggle="source"]');
    if (toggleBtn) {
      const card = toggleBtn.closest(".rv-card");
      if (card) {
        ev.preventDefault();
        const nextMode = card.dataset.rvMode === "source" ? "visual" : "source";
        setRichCardMode(card, nextMode);
        if (nextMode !== "source") activateRichCard(card);
      }
      return;
    }
    const copyImgBtn = ev.target?.closest?.('[data-rv-copy-img="svg"], [data-rv-copy-img="mermaid"]');
    if (copyImgBtn) {
      const card = copyImgBtn.closest(".rv-svg, .rv-mermaid");
      const isSvgCard = card?.dataset?.rvKind === "svg";
      const svgEl = card?.querySelector?.(isSvgCard ? ".rv-svg-stage svg" : ".rv-mermaid-stage svg");
      if (svgEl) {
        ev.preventDefault();
        copySvgElementAsPng(svgEl, {
          button: copyImgBtn,
          lightCanvas: isSvgCard && card.dataset.rvLightCanvas === "1",
          filename: isSvgCard ? "diagram.png" : "mermaid-diagram.png",
        });
      }
      return;
    }
    const expandBtn = ev.target?.closest?.('[data-rv-expand="mermaid"], [data-rv-expand="svg"]');
    const stageClick = !expandBtn ? ev.target?.closest?.(".rv-mermaid.is-ready .rv-mermaid-stage, .rv-svg.is-ready .rv-svg-stage") : null;
    if (expandBtn || stageClick) {
      const card = (expandBtn || stageClick).closest(".rv-mermaid, .rv-svg");
      const isSvgCard = card?.dataset?.rvKind === "svg";
      const svgEl = card?.querySelector?.(isSvgCard ? ".rv-svg-stage svg" : ".rv-mermaid-stage svg");
      if (svgEl) {
        ev.preventDefault();
        closeOtherRvFloatActs(null);
        openLightbox([{
          svgNode: svgEl.cloneNode(true),
          svgHtml: svgEl.outerHTML,
          lightCanvas: isSvgCard && card.dataset.rvLightCanvas === "1",
          title: isSvgCard ? tx("rv.svgChart", "SVG 图表") : tx("rv.mermaidChart", "Mermaid 图表"),
          alt: isSvgCard ? tx("rv.svgChart", "SVG 图表") : tx("rv.mermaidChart", "Mermaid 图表"),
          dlName: isSvgCard ? "diagram.svg" : "mermaid-diagram.svg",
        }], 0);
      }
      return;
    }
    if (!ev.target?.closest?.(".rv-card")) {
      closeOtherRvFloatActs(null);
    }
    const loadHtmlBtn = ev.target?.closest?.("[data-rv-load-html]");
    if (loadHtmlBtn) {
      const card = loadHtmlBtn.closest(".rv-html-card");
      if (card) {
        ev.preventDefault();
        mountHtmlCard(card, { force: true });
      }
      return;
    }
    const openWinBtn = ev.target?.closest?.("[data-rv-open-win]");
    if (openWinBtn) {
      ev.preventDefault();
      const path = openWinBtn.dataset.rvOpenWin || "";
      if (!path) return;
      const cached = htmlFileCache.get(path)?.data;
      const curMachine = cached?.machine || fileContextMachine() || "";
      const isRemoteHub = !!hubOf(curMachine);
      const isDemoNoStatic = !!(window.__collieDemo && !window.__collieDemoHtmlUrl?.(path));
      if ((isStandaloneMode() || isRemoteHub || isDemoNoStatic) && typeof cached?.htmlText === "string") {
        const themedHtml = buildSandboxedCardSrcdoc(cached.htmlText, { frameId: "win", token: "", isFragment: false, isDark: currentVisualTheme() === "dark", measure: false });
        if (!openSandboxedHtmlWindow(baseFileName(cached.path || path), themedHtml)) {
          toast(tx("common.popupBlocked", "浏览器拦截了新标签页，请允许弹出窗口"), "attn");
        }
        return;
      }
      if (isRemoteHub) {
        const win = window.open("", "_blank");
        if (win) { try { win.opener = null; } catch {} }
        openSandboxedHtmlRemote(path, win);
        return;
      }
      const win = window.open(htmlFileURL(path, curMachine), "_blank");
      if (win) { try { win.opener = null; } catch {} return; }
      toast(tx("common.popupBlocked", "浏览器拦截了新标签页，请允许弹出窗口"), "attn");
      return;
    }
    const openCodeWinBtn = ev.target?.closest?.("[data-rv-open-code-win]");
    if (openCodeWinBtn) {
      ev.preventDefault();
      const card = openCodeWinBtn.closest(".rv-html-card");
      const rawHtml = card?.querySelector?.(".rv-source code")?.textContent || "";
      if (!rawHtml.trim()) return;
      const title = card?.dataset?.rvTitle || tx("rv.htmlCard", "HTML 卡片");
      const docHtml = buildSandboxedCardSrcdoc(rawHtml, {
        frameId: "win", token: "", isFragment: true, isDark: currentVisualTheme() === "dark",
      });
      if (!openSandboxedHtmlWindow(title, docHtml)) {
        toast(tx("common.popupBlocked", "浏览器拦截了新标签页，请允许弹出窗口"), "attn");
      }
    }
  });

