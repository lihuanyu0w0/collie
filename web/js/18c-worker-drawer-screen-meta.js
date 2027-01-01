  function cancelWdPatchDraw() {
    if (wdPatchDrawRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(wdPatchDrawRAF);
    }
    wdPatchDrawRAF = 0;
    wdPatchDrawPending = false;
    wdPatchDrawMsgs = null;
  }
  function flushWdPatchDraw() {
    const had = wdPatchDrawPending;
    const msgs = wdPatchDrawMsgs;
    const fn = wdPatchDrawFlush;
    cancelWdPatchDraw();
    if (!had || typeof fn !== "function") return;
    fn(msgs);
  }
  function closeWorkerDrawerStream(opts = {}) {
    cancelWdPatchDraw();
    wdPatchDrawFlush = null;
    clearStartupFallback(wdThreadEl);
    clearTimeout(wdSkelTimer);
    wdSkelTimer = 0;
    if (__S.wdStreamRetryTimer) { clearTimeout(__S.wdStreamRetryTimer); __S.wdStreamRetryTimer = 0; }
    if (!opts.keepRetryAttempt) __S.wdStreamRetryAttempt = 0;
    wdScreenSeq++;
    wdScreenWriting = false;
    wdScreenQueuedFrame = null;
    if (wdScreenScrollRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(wdScreenScrollRAF);
      wdScreenScrollRAF = 0;
    }
    __S.wdStream?.close();
    __S.wdStream = null;
    __S.wdTerm?.blur?.();
  }
  function attachWdStreamRecovery(es, id, modeName) {
    es.onopen = () => {
      if (__S.wdStream === es) __S.wdStreamRetryAttempt = 0;
    };
    es.onerror = async () => {
      if (__S.wdStream !== es || es.readyState !== esClosedState()) return;
      try { await api("/api/session"); } catch {}
      if (__S.wdStream !== es || isLoginVisible() || !__S.activeWorkerKey || __S.wdPaneId !== id || curWdMode() !== modeName) return;
      if (__S.wdStreamRetryTimer) return;
      const delay = Math.min(15000, 1500 * Math.pow(2, Math.min(__S.wdStreamRetryAttempt, 3)));
      __S.wdStreamRetryAttempt++;
      __S.wdStreamRetryTimer = setTimeout(() => {
        __S.wdStreamRetryTimer = 0;
        if (__S.wdStream === es && !isLoginVisible() && !document.hidden && __S.activeWorkerKey && __S.wdPaneId === id && curWdMode() === modeName) {
          openWorkerDrawerStream({ preserve: true, _isRetry: true });
        }
      }, delay);
    };
  }
  function cancelWdPrewarm() {
    if (wdPrewarmTimer) { clearTimeout(wdPrewarmTimer); wdPrewarmTimer = 0; }
  }
  function prewarmWdThreadMd(msgs, isAlive) {
    cancelWdPrewarm();
    if (!msgs || !msgs.length || !isWdSlidePending()) return;
    const todo = [];
    for (let i = msgs.length - 1; i >= 0; i--) {
      const m = msgs[i];
      if (m && m.kind !== "user" && m.kind !== "tool" && m.kind !== "thought" && m.kind !== "ask" && m.kind !== "compaction" && m.kind !== "retry" && !isApiErrorAssistantMsg(m) && m.text) {
        const rawKey = String(m.text);
        if (!mdCache.has(rawKey)) todo.push(rawKey);
      }
    }
    if (!todo.length) return;
    let idx = 0;
    const step = () => {
      wdPrewarmTimer = 0;
      if ((isAlive && !isAlive()) || !isWdSlidePending()) return;
      const t0 = performance.now();
      if (wdDrawer?._slideSettleAt && t0 >= wdDrawer._slideSettleAt - 28) return;
      while (idx < todo.length) {
        md(todo[idx++]);
        if (performance.now() - t0 >= 4) break;
      }
      if (idx < todo.length && isWdSlidePending()) {
        wdPrewarmTimer = setTimeout(step, 8);
      }
    };
    wdPrewarmTimer = setTimeout(step, 24);
  }
  function resetWdChatStateOnly(opts = null) {
    if (!wdThreadEl) return;
    clearStartupFallback(wdThreadEl);
    cancelWdOpenMount();
    cancelWdPrewarm();
    if (!opts?.preserveBriefPref) {
      cancelBriefAutoCollapse(wdThreadEl);
      wdThreadEl._taskBriefManualState = null;
      wdThreadEl._startupBriefAutoExpanded = false;
      wdThreadEl._hadRealProgress = false;
    } else if (wdThreadEl._hadRealProgress) {
      cancelBriefAutoCollapse(wdThreadEl);
      wdThreadEl._startupBriefAutoExpanded = false;
    }
    clearTimeout(wdThreadEl._chunkTimer);
    wdThreadEl._chunkTimer = 0;
    wdThreadEl._chunking = false;
    wdThreadEl._backfilling = false;
    wdThreadEl._startBackfill = null;
    wdThreadEl._fillViewportTail = null;
    wdThreadEl._chunkState = null;
    wdThreadEl._needsPostPrepHydrate = false;
    clearWdContentReveal(wdThreadEl);
    clearWdSkelVeil(wdThreadEl);
    clearWdSwitchFade(wdThreadEl);
    wdThreadEl._awaitingLoad = false;
    wdThreadEl.classList?.remove("is-content-reveal", "is-switching-load", "is-worker-swap");
    stopTlLiveTicker(wdThreadEl);
    clearEarlierLoadTimers(wdThreadEl);
    wdThreadEl._hasInitialTaskAtTop = false;
    cancelWdPatchDraw();
    cancelThreadStreamPacer(wdThreadEl);
    wdThreadEl._streamSeenSegs = null;
    stopStreamBottomFollow(wdThreadEl);
    cancelThreadScrollPin(wdThreadEl);
    wdThreadEl._earlierIdentity = "";
    wdThreadEl._pendingReconnectAnchor = null;
    wdThreadEl._loadingEarlier = false;
    wdThreadEl._earlierLeaving = false;
    wdThreadEl._keepEmptyEarlierSlot = false;
    wdThreadEl._animateEarlierPrepend = false;
    wdThreadEl._deferEarlierRowSync = false;
    const keepTl = opts?.preserveTlState ? wdThreadEl._tlState : null;
    wdThreadEl._sig = ""; wdThreadEl._dataSigAll = ""; wdThreadEl._rawMsgsSig = ""; wdThreadEl._tailRawSig = ""; wdThreadEl._tailCacheKey = ""; wdThreadEl._msgs = null; wdThreadEl._serverPlan = null; wdThreadEl._blocks = null; wdThreadEl._turnIds = null; wdThreadEl._turnDataSigs = null; wdThreadEl._turnContentKeys = null; wdThreadEl._tlState = keepTl; wdThreadEl._hasRunningStep = false; wdThreadEl._isEnded = false; wdThreadEl._lastLiveWorking = undefined; wdThreadEl._lastLiveWaiting = undefined; wdThreadEl._hasTaskBriefFold = false; wdThreadEl._taskBriefPreview = ""; wdThreadEl._lazyRuns = null; wdThreadEl._older = null; wdThreadEl._restore = null; wdThreadEl._expandedPromptKeys = null; wdThreadEl._openCompactKeys = null;
    wdThreadEl._renderedCacheKey = "";
    wdThreadEl._loadingTranscriptSession = "";
    if (!opts?.keepRenderedWorkerKey) {
      wdThreadEl._renderedWorkerKey = "";
      wdThreadEl._failedTranscriptKey = "";
    }
    wdThreadEl._fresh = true;
    wdThreadEl._trackedAtBottom = true;
    __S.wdLastLive = null; wdShowRaw = false;
  }
  function resetWdScreen() {
    __S.closeTermLinkMenu?.();
    wdScreenSeq++;
    wdScreenWriting = false;
    wdScreenQueuedFrame = null;
    __S.preXtermWdFrame = null;
    if (wdScreenScrollRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(wdScreenScrollRAF);
      wdScreenScrollRAF = 0;
    }
    wdPrevScreenLines = null;
    wdPendingScreen = null;
    wdScreenFresh = true;
    wdScreenBufLines = 0;
    wdScreenSelecting = false;
    wdScreenCursorOffBottom = false;
    wdSize = { cols: 0, rows: 0 };
    if (wdJumpBtn) wdJumpBtn.hidden = true;
    if (__S.wdTerm) {
      termFrameWraps.delete(__S.wdTerm);
      __S.wdTerm.reset();
      if (wdScreenEl) { wdScreenEl.scrollTop = 0; wdScreenEl.scrollLeft = 0; }
    }
  }
  const isWdSheetPrepping = () => !isDesktopDrawerViewport() && !!wdDrawer?.classList?.contains("is-sheet-prep");
  const isWdSlidePending = () => !isDesktopDrawerViewport() && !!wdDrawer?._slideSettleAt && wdDrawer._slideSettleAt > performance.now() + 16;
  const isWdSheetAnimating = () => !isDesktopDrawerViewport() && (!!wdDrawer?.classList?.contains("is-sheet-opening") || isWdSlidePending());
  const wdScreenNearBottom = () => {
    const buf = __S.wdTerm?.buffer?.active;
    if (buf) return (buf.baseY - buf.viewportY) <= 2;
    return !wdScreenEl || (wdScreenEl.scrollHeight - wdScreenEl.scrollTop - wdScreenEl.clientHeight < 40);
  };
  function computeWdTermFontSize(cols) {
    if (!wdScreenEl || !wdScreenEl.clientWidth || !cols) return 12;
    const cs = typeof getComputedStyle === "function" ? getComputedStyle(wdScreenEl) : null;
    const pad = cs ? ((parseFloat(cs.paddingLeft) || 0) + (parseFloat(cs.paddingRight) || 0) || 28) : 28;
    const fitW = Math.floor(((wdScreenEl.clientWidth - pad) / cols / 0.602) * 2) / 2;
    return Math.max(7.5, Math.min(13, fitW));
  }
  function desiredWdTermRows(el, paneRows, skipCachedCellH = false, fontSizeHint = 0) {
    const fallback = Math.max(TERM_MIN_ROWS, Math.min(TERM_MAX_ROWS, paneRows || wdSize.rows || 32));
    if (!el || !el.clientHeight) return fallback;
    const cs = typeof getComputedStyle === "function" ? getComputedStyle(el) : null;
    const padY = cs ? ((parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0)) : 0;
    const avail = el.clientHeight - padY;
    if (avail <= 0) return fallback;
    const cellH = skipCachedCellH ? 0 : (__S.wdTerm?._core?._renderService?.dimensions?.css?.cell?.height || 0);
    const fs = fontSizeHint || __S.wdTerm?.options?.fontSize || 12;
    const estH = cellH > 4 ? cellH : Math.max(10, Math.ceil(fs * (__S.wdTerm?.options?.lineHeight || 1.15) * 1.18));
    return Math.max(TERM_MIN_ROWS, Math.min(TERM_MAX_ROWS, Math.floor(avail / estH)));
  }
  function applyWdTermFontSize(fs) {
    if (!__S.wdTerm || __S.wdTerm.options.fontSize === fs) return { fsChanged: false, cellStale: false };
    const prevCellH = __S.wdTerm._core?._renderService?.dimensions?.css?.cell?.height || 0;
    __S.wdTerm.options.fontSize = fs;
    try { __S.wdTerm._core?._charSizeService?.measure?.(); } catch {}
    const nextCellH = __S.wdTerm._core?._renderService?.dimensions?.css?.cell?.height || 0;
    const cellStale = !(nextCellH > 4 && nextCellH !== prevCellH);
    return { fsChanged: true, cellStale };
  }
  function fitWdTerm() {
    if (!__S.wdTerm || !wdSize.cols || !wdScreenEl || !wdScreenEl.clientWidth) return;
    if (isWdSheetAnimating()) return;
    const was = wdScreenNearBottom();
    const fs = computeWdTermFontSize(wdSize.cols);
    const { fsChanged, cellStale } = applyWdTermFontSize(fs);
    const wantRows = desiredWdTermRows(wdScreenEl, wdSize.rows, cellStale, fs);
    if (__S.wdTerm.rows !== wantRows && !wdScreenWriting && !wdScreenSelecting && !__S.wdTerm.hasSelection?.() && wdPrevScreenLines) {
      const replay = { text: wdPrevScreenLines.join("\n"), cols: wdSize.cols, rows: wdSize.rows, soft_wraps: termFrameWraps.get(__S.wdTerm)?.rows };
      wdPrevScreenLines = null;
      drawWdScreen(replay, was ? { atBottom: true } : { atBottom: false, termLine: __S.wdTerm.buffer?.active?.viewportY || 0 });
    } else if (fsChanged && was) {
      const buf = __S.wdTerm.buffer?.active;
      if (!buf || buf.viewportY !== buf.baseY) __S.wdTerm.scrollToBottom?.();
      if (wdJumpBtn) wdJumpBtn.hidden = true;
    }
    syncScreenOverflowX(wdScreenEl);
  }
  function ensureWdTerm(initCols = 0, initPaneRows = 0) {
    if (__S.wdTerm || !window.Terminal || !wdScreenEl) return;
    const css = getComputedStyle(document.documentElement);
    const cols = initCols || wdSize.cols || 120;
    const paneRows = initPaneRows || wdSize.rows || 32;
    const initFs = computeWdTermFontSize(cols);
    const initRows = desiredWdTermRows(wdScreenEl, paneRows, true, initFs);
    __S.wdTerm = new Terminal({
      cols, rows: initRows,
      fontFamily: css.getPropertyValue("--mono"), fontSize: initFs, lineHeight: 1.15,
      cursorBlink: termCursorBlink(), scrollback: TERM_SCROLLBACK, allowTransparency: false, minimumContrastRatio: 4.5, theme: termTheme(),
      linkHandler: {
        activate(ev, url) {
          if (ev && typeof ev.button === "number" && ev.button !== 0) return;
          if (__S.wdTerm?.hasSelection?.()) return;
          if (parseSafeExternalUrl(url)) openSafeExternalUrl(url);
        },
      },
    });
    bindTermScrollUX(__S.wdTerm, wdScreenEl);
    wdScreenEl.addEventListener("scroll", () => {
      syncScreenOverflowX(wdScreenEl);
    }, { passive: true });
    __S.wdTerm.open(wdScreenEl);
    // Measure real cell height right after open so initial row count matches the first frame cleanly.
    try { __S.wdTerm._core?._charSizeService?.measure?.(); } catch {}
    const exactRows = desiredWdTermRows(wdScreenEl, paneRows, false, initFs);
    if (exactRows !== __S.wdTerm.rows) {
      try { __S.wdTerm.resize(cols, exactRows); } catch {}
    }
    __S.wdTerm.onData((data) => { if (__S.wdPaneId) typeIntoSpecificPane(__S.wdPaneId, data); });
    __S.wdTerm.onScroll(() => {
      if (curWdMode() !== "screen") return;
      if (wdScreenNearBottom()) {
        if (wdJumpBtn) wdJumpBtn.hidden = true;
        if (wdPendingScreen) { const p = wdPendingScreen; wdPendingScreen = null; drawWdScreen(p); }
      } else if (wdJumpBtn) wdJumpBtn.hidden = false;
    });
    bindTermUX(__S.wdTerm, wdScreenEl, {
      setSelecting: (v) => { wdScreenSelecting = v; },
      isSelecting: () => wdScreenSelecting,
      onClearSelection: () => {
        if (wdPendingScreen && __S.activeWorkerKey && curWdMode() === "screen") {
          const p = wdPendingScreen;
          wdPendingScreen = null;
          drawWdScreen(p);
        }
      },
    });
    wdScreenEl.addEventListener("click", () => { if (!__S.wdTerm.hasSelection()) __S.wdTerm.focus(); });
    darkMQ?.addEventListener?.("change", () => { if (__S.wdTerm) __S.wdTerm.options.theme = termTheme(); });
    addEventListener("collie:theme", () => { if (__S.wdTerm) __S.wdTerm.options.theme = termTheme(); });
    if (typeof ResizeObserver === "function") {
      let fitRAF = 0, lastW = 0, lastH = 0;
      const ro = new ResizeObserver((entries) => {
        if (isLayoutGliding() || isWdSheetAnimating() || !__S.activeWorkerKey || curWdMode() !== "screen" || !wdSize.cols) return;
        const rect = entries?.[0]?.contentRect;
        const w = Math.round(rect?.width ?? wdScreenEl.clientWidth ?? 0);
        const h = Math.round(rect?.height ?? wdScreenEl.clientHeight ?? 0);
        if (w <= 0 || h <= 0) { lastW = 0; lastH = 0; return; }
        if (Math.abs(w - lastW) < 2 && Math.abs(h - lastH) < 2) return;
        lastW = w;
        lastH = h;
        if (fitRAF) return;
        fitRAF = requestAnimationFrame(() => {
          fitRAF = 0;
          if (!isLayoutGliding() && !isWdSheetAnimating() && __S.activeWorkerKey && curWdMode() === "screen") fitWdTerm();
        });
      });
      try { ro.observe(wdScreenEl); } catch {}
    }
  }
  function drawWdScreen(f, restore = null) {
    if (isWdSlidePending()) {
      wdPendingScreen = f;
      scheduleAfterWdSlide(() => {
        if (__S.activeWorkerKey && curWdMode() === "screen" && wdPendingScreen) {
          const pf = wdPendingScreen;
          wdPendingScreen = null;
          drawWdScreen(pf);
        }
      });
      return;
    }
    if (!__S.wdTerm) {
      if (typeof window !== "undefined" && window.Terminal) {
        ensureWdTerm(f.cols || 120, f.rows || 32);
      } else if (typeof window !== "undefined" && !window.Terminal) {
        __S.preXtermWdFrame = f;
        ensureXterm().then(() => {
          if (__S.activeWorkerKey && curWdMode() === "screen") {
            const pf = __S.preXtermWdFrame;
            __S.preXtermWdFrame = null;
            ensureWdTerm(pf?.cols || 120, pf?.rows || 32);
            if (__S.wdTerm && pf) drawWdScreen(pf);
          }
        }).catch(() => {});
      }
      if (!__S.wdTerm) return;
    }
    if (!wdScreenFresh && (wdScreenSelecting || __S.wdTerm.hasSelection?.())) { wdPendingScreen = f; return; }
    if (wdScreenWriting && !restore) { wdScreenQueuedFrame = f; return; }
    const stick = restore ? !!restore.atBottom : (wdScreenFresh || wdScreenNearBottom());
    const raw = (f.text || "").replace(/\r\n/g, "\n").replace(/\r/g, "");
    const lines = raw ? raw.split("\n") : [""];
    if (!stick && wdPrevScreenLines) {
      const check = Math.min(6, wdPrevScreenLines.length);
      const sameHead = lines.length >= wdPrevScreenLines.length &&
        wdPrevScreenLines.slice(0, check).every((l, i) => lines[i] === l);
      if (!sameHead) {
        wdPendingScreen = f;
        if (wdJumpBtn) wdJumpBtn.hidden = false;
        return;
      }
    }
    wdPendingScreen = null;
    const savedLine = restore && !restore.atBottom && typeof restore.termLine === "number"
      ? restore.termLine
      : (__S.wdTerm.buffer?.active?.viewportY ?? 0);
    const cols = f.cols || wdSize.cols || 120;
    const paneRows = f.rows || wdSize.rows || 32;
    const dimChanged = cols !== wdSize.cols || paneRows !== wdSize.rows;
    if (dimChanged) wdSize = { cols, rows: paneRows };
    let cellStale = false;
    if (dimChanged && wdScreenEl?.clientWidth) {
      const fs = computeWdTermFontSize(cols);
      cellStale = applyWdTermFontSize(fs).cellStale;
    }
    const visRows = desiredWdTermRows(wdScreenEl, paneRows, cellStale);
    const needResize = cols !== __S.wdTerm.cols || visRows !== __S.wdTerm.rows;
    const delta = (!wdPrevScreenLines || needResize)
      ? computeScreenDelta(null, lines, visRows, cols, f.cursor, false, wdScreenBufLines)
      : computeScreenDelta(wdPrevScreenLines, lines, visRows, cols, f.cursor, wdScreenCursorOffBottom, wdScreenBufLines);
    if (delta.kind === "full") {
      if (wdPrevScreenLines || needResize) __S.wdTerm.reset();
      if (needResize) __S.wdTerm.resize(cols, visRows);
    }
    wdPrevScreenLines = lines;
    wdScreenFresh = false;
    wdScreenBufLines = delta.bufLines;
    wdScreenCursorOffBottom = !!delta.cursorOffBottom;
    const applyScroll = () => {
      updateTermFrameWraps(__S.wdTerm, f.soft_wraps, delta.bufLines - lines.length);
      const buf = __S.wdTerm?.buffer?.active;
      if (stick) {
        if (!buf || buf.viewportY !== buf.baseY) __S.wdTerm.scrollToBottom?.();
        if (wdJumpBtn) wdJumpBtn.hidden = true;
      } else {
        if (buf && buf.viewportY !== savedLine) __S.wdTerm.scrollToLine?.(savedLine);
        if (wdJumpBtn) wdJumpBtn.hidden = wdScreenNearBottom();
      }
    };
    if (delta.kind === "noop" || !delta.out) { applyScroll(); return; }
    const seq = wdScreenSeq;
    wdScreenWriting = true;
    termFrameWraps.delete(__S.wdTerm);
    __S.wdTerm.write(delta.out, () => {
      if (seq !== wdScreenSeq) return;
      wdScreenWriting = false;
      applyScroll();
      syncScreenOverflowX(wdScreenEl);
      if (wdScreenQueuedFrame) {
        const nextF = wdScreenQueuedFrame;
        wdScreenQueuedFrame = null;
        wdScreenScrollRAF = requestAnimationFrame(() => {
          wdScreenScrollRAF = 0;
          if (seq === wdScreenSeq && curWdMode() === "screen") drawWdScreen(nextF);
        });
      }
    });
  }
  function clearWdLive(paneId = __S.wdPaneId, opts = {}) {
    __S.wdLastLive = null;
    wdPendingLive = null;
    if (!opts.keepCache) {
      if (paneId) wdLiveCache.delete(paneId);
      if (__S.wdLastLivePaneId) wdLiveCache.delete(__S.wdLastLivePaneId);
    }
    if (wdLiveEl) {
      wdLiveEl.hidden = true;
      wdLiveEl.classList?.remove("is-working");
      wdLiveEl.innerHTML = "";
      wdLiveEl._html = "";
      wdLiveEl._lastTail = "";
      wdLiveEl._paneId = "";
      wdLiveEl._prevLiveStatus = "";
    }
    wdWorkingNoteActive = false;
    wdWorkingNoteTail = "";
    if (!opts.keepPeekNote) renderWdPeekNote();
    wdThreadEl?.classList?.remove("asking");
  }
  function mountWdWorkingBar(tail = "", meta = "") {
    if (!wdLiveEl) return;
    const norm = splitLiveTailMeta(tail, meta);
    if (norm.tail) wdLiveEl._lastTail = norm.tail;
    const shownTail = norm.tail || wdLiveEl._lastTail || tx("st.working", "工作中…");
    const metaStr = norm.meta;
    wdWorkingNoteActive = true;
    wdWorkingNoteTail = metaStr ? `${shownTail} · ${metaStr}` : shownTail;
    if (!wdLiveEl.hidden || wdLiveEl.classList?.contains?.("is-working")) {
      wdLiveEl.classList?.remove("is-working");
      wdLiveEl.hidden = true;
      if (wdLiveEl._html) {
        wdLiveEl._html = "";
        wdLiveEl.innerHTML = "";
      }
    }
    renderWdPeekNote();
    syncWdStatusLine();
  }
  function primeWdLiveForOpen(id, liveAgent, supW) {
    if (!wdLiveEl) return;
    wdPendingLive = null;
    const cachedLive = id ? wdLiveCache.get(id) : null;
    const liveStatus = resolveEffectiveWorkerStatus(supW, liveAgent);
    if (liveStatus === "working") {
      const cachedWorking = cachedLive && cachedLive.status === "working" ? cachedLive : null;
      wdLiveEl._prevLiveStatus = "working";
      wdThreadEl?.classList?.remove("asking");
      if (wdLiveEl._paneId !== id) {
        wdLiveEl._lastTail = "";
        wdLiveEl._paneId = id;
      }
      mountWdWorkingBar(cachedWorking?.tail || "", cachedWorking?.meta || "");
      return;
    }
    if (liveStatus === "blocked" && cachedLive && cachedLive.status === "blocked" && !cachedLive.ask_silenced && cachedLive.asking !== false && cachedLive.approval) {
      wdLiveEl._prevLiveStatus = "blocked";
      if (isWdSheetPrepping()) {
        wdThreadEl?.classList?.add("asking");
        wdLiveEl.classList?.remove("is-working");
        wdLiveEl._lastTail = "";
        wdLiveEl._paneId = id;
        wdWorkingNoteActive = false;
        wdWorkingNoteTail = "";
        const savedRaw = __S.showRaw;
        __S.showRaw = wdShowRaw;
        const bKind = cachedLive.blocked_kind || resolveBlockedDialogKind(liveAgent, supW, cachedLive.approval);
        const html = askHTML(cachedLive.approval, liveAgent ? title(liveAgent) : (__S.wdWorkerName || "agent"), { blockedKind: bKind });
        __S.showRaw = savedRaw;
        mountOrPatchAskBox(wdLiveEl, html);
        wdLiveEl.hidden = !html;
        renderWdPeekNote();
      } else {
        drawWdLive(cachedLive);
      }
      return;
    }
    // Idle / waiting / done / unknown: clear any stale cached working bar so non-working workers leave zero void.
    if (cachedLive && cachedLive.status !== liveStatus) wdLiveCache.delete(id);
    wdLiveEl._prevLiveStatus = liveStatus || "";
    wdThreadEl?.classList?.remove("asking");
    wdLiveEl.hidden = true;
    wdLiveEl.classList?.remove("is-working");
    wdLiveEl.innerHTML = "";
    wdLiveEl._html = "";
    wdLiveEl._lastTail = "";
    wdLiveEl._paneId = "";
    wdWorkingNoteActive = false;
    wdWorkingNoteTail = "";
    renderWdPeekNote();
    syncWdStatusLine();
  }
  function flushWdPendingLive() {
    if (!wdPendingLive) return;
    const next = wdPendingLive;
    wdPendingLive = null;
    if (__S.activeWorkerKey && __S.wdPaneId && curWdMode() === "chat") drawWdLive(next);
  }
  function handleWdLiveEnded(fallbackTitle = "", endedStatus = "", aborted = false) {
    if (!__S.activeWorkerKey) return false;
    const endedPane = __S.wdPaneId || __S.wdLastLivePaneId;
    if (!__S.wdWasLive) {
      clearWdLive(endedPane);
      if (wdGoneEl) wdGoneEl.hidden = true;
      return false;
    }
    const doneTitle = String(fallbackTitle || __S.wdLastLiveTitle || wdTitleEl?.textContent || __S.wdWorkerName || tx("worker.taskFallback", "任务")).trim();
    __S.wdWasLive = false;
    __S.wdLastLiveTitle = "";
    __S.wdLastLivePaneId = "";
    clearWdLive(endedPane, { keepPeekNote: true });
    if (wdGoneEl) wdGoneEl.hidden = true;
    closeWorkerDrawer({ dismissAll: true });
    if (endedStatus === "error" || endedStatus === "failed") {
      toast(tx("worker.errorToast", "{title} 已出错", { title: doneTitle }));
    } else if (aborted) {
      toast(tx("worker.abortedToast", "{title} 已中止", { title: doneTitle }));
    } else {
      toast(tx("worker.doneToast", "{title} 已完成", { title: doneTitle }));
    }
    return true;
  }
  function drawWdLive(l) {
    const paneMatch = __S.wdPaneId ? find(__S.wdPaneId) : null;
    if (!__S.activeWorkerKey || !__S.wdPaneId || !paneMatch) {
      clearWdLive(__S.wdPaneId);
      return;
    }
    const { supW, liveAgent } = resolveWorkerContext();
    const effSt = resolveEffectiveWorkerStatus(supW, paneMatch);
    if (supW?.ended || effSt === "gone" || effSt === "stopped" || effSt === "failed" || (!liveAgent && effSt === "shell")) {
      clearWdLive(__S.wdPaneId);
      return;
    }
    __S.wdLastLive = l;
    const isBlockedAsk = !!(l && l.status === "blocked" && !l.ask_silenced && l.asking !== false && l.approval);
    if (__S.wdPaneId) {
      if (l && (l.status === "working" || isBlockedAsk)) {
        wdLiveCache.set(__S.wdPaneId, l);
        while (wdLiveCache.size > 24) wdLiveCache.delete(wdLiveCache.keys().next().value);
      } else {
        wdLiveCache.delete(__S.wdPaneId);
      }
    }
    if (!wdLiveEl || !wdThreadEl) return;
    if (isWdSlidePending()) {
      wdPendingLive = l;
      return;
    }
    wdPendingLive = null;
    const wasHidden = !!wdLiveEl.hidden;
    const wasWorking = !!wdLiveEl.classList?.contains("is-working");
    const prevLiveWorking = wdLiveEl._prevLiveStatus === "working";
    const prevLiveWaiting = wdLiveEl._prevLiveStatus === "waiting";
    const nextLiveWorking = l.status === "working";
    const nextLiveWaiting = l.status === "waiting";
    wdLiveEl._prevLiveStatus = l.status || "";
    if (__S.wdPaneId && l && l.status && typeof syncSuperAskFromLive === "function") {
      syncSuperAskFromLive(__S.wdPaneId, __S.wdWorkerName || "", l);
    }
    wdThreadEl.classList.toggle("asking", isBlockedAsk);

    if (nextLiveWorking) {
      if (wdLiveEl._paneId !== __S.wdPaneId) {
        wdLiveEl._lastTail = "";
        wdLiveEl._paneId = __S.wdPaneId;
      }
      mountWdWorkingBar(l.tail, l.meta);
      syncTlLiveWhisper(wdThreadEl, l.tail);
      const needWorkingRedraw = wdThreadEl._lastLiveWorking === undefined
        ? (!prevLiveWorking || prevLiveWaiting)
        : (!wdThreadEl._lastLiveWorking || !!wdThreadEl._lastLiveWaiting);
      if (needWorkingRedraw && wdThreadEl._msgs?.length && typeof wdThreadEl._redraw === "function") {
        queueMicrotask(() => { if (__S.activeWorkerKey && __S.wdPaneId && !isWdSlidePending()) wdThreadEl._redraw?.(); });
      }
      return;
    }

    const was = nearBottom(wdThreadEl);
    flushThreadStreamPacer(wdThreadEl);
    wdLiveEl.classList?.remove("is-working");
    wdLiveEl._lastTail = "";
    wdWorkingNoteActive = false;
    wdWorkingNoteTail = "";
    let html = "";
    if (isBlockedAsk) {
      const v = __S.wdPaneId ? find(__S.wdPaneId) : null;
      const savedRaw = __S.showRaw;
      __S.showRaw = wdShowRaw;
      const bKind = l.blocked_kind || resolveBlockedDialogKind(v, supW, l.approval);
      html = askHTML(l.approval, v ? title(v) : (__S.wdWorkerName || "agent"), { blockedKind: bKind });
      __S.showRaw = savedRaw;
    }
    mountOrPatchAskBox(wdLiveEl, html);
    const nextHidden = !html;
    wdLiveEl.hidden = nextHidden;
    renderWdPeekNote();
    if (wasHidden !== nextHidden || wasWorking) stick(wdThreadEl, was);
    const needIdleRedraw = wdThreadEl._lastLiveWorking === undefined
      ? (prevLiveWorking || prevLiveWaiting !== nextLiveWaiting)
      : (!!wdThreadEl._lastLiveWorking || !!wdThreadEl._lastLiveWaiting !== nextLiveWaiting);
    if (needIdleRedraw && wdThreadEl._msgs?.length && typeof wdThreadEl._redraw === "function") {
      queueMicrotask(() => { if (__S.activeWorkerKey && __S.wdPaneId && !isWdSlidePending()) wdThreadEl._redraw?.(); });
    }
  }
  function clearWdModelDisplay(syncMenu = false) {
    if (wdModelEl) {
      wdModelEl._html = "";
      wdModelEl._modelText = "";
      wdModelEl.hidden = true;
      wdModelEl.textContent = "";
      wdModelEl.title = "";
    }
    wdHeaderModel = "";
    wdHeaderRawModel = "";
    wdHeaderEffort = "";
    wdHeaderModelInfo = null;
    if (syncMenu) syncWdMoreMenuInfo();
    syncWdStatusLine();
  }
  function resetWdModel(syncMenu = false) {
    wdModelKey = "";
    if (wdModelEl) wdModelEl._key = "";
    clearWdModelDisplay(syncMenu);
  }
  function applyWdModelDisplay(disp, info = null) {
    if (wdModelEl) {
      if (disp.modelEffort) {
        setHTML(wdModelEl, `<span class="wd-model-name">${esc(disp.modelMain)}</span><span class="wd-model-effort"> · ${esc(disp.modelEffort)}</span>`);
      } else {
        setText(wdModelEl, disp.modelMain);
      }
      wdModelEl._modelText = disp.modelStr;
      wdModelEl.title = disp.modelTitle || disp.modelStr;
      wdModelEl.hidden = false;
    }
    wdHeaderModel = disp.model ? String(disp.modelName || disp.modelMain || "").trim() : "";
    wdHeaderRawModel = disp.rawModel || disp.model || "";
    wdHeaderEffort = normalizeEffortValue(disp.effort);
    wdHeaderModelInfo = info || null;
    syncWdStatusLine();
  }
  function pickWdRun(v, supW, past) {
    return resolveWorkerRunTuple(v, supW, past);
  }
  async function renderWdModel(v, supW, past = null) {
    const run = pickWdRun(v, supW, past);
    // Same rule as the header label: a matched Collie worker's kind is the
    // engine it was launched with. Its model catalog (and cache key) must use
    // that plugin kind, not the underlying CLI kind reported on the pane.
    const kind = normModelKind(supW?.kind || v?.kind || past?.kind);
    const machine = v?.machine ?? supW?.machine ?? past?.machine ?? "";
    const key = run ? [v?.pane_id || supW?.name || past?.id || "", kind, machine, ...run].join("|") : "";
    if (wdModelKey === key) return;
    wdModelKey = key;
    if (wdModelEl) wdModelEl._key = key;
    if (!key) {
      clearWdModelDisplay(true);
      return;
    }
    // A plugin catalog that does not list this kind's models gets no model
    // segment at all (rather than borrowing another engine's default).
    const catalogMissing = (info) => !run[0] && !run[1] && !info?.default && !hasModelCatalog(info);
    const isPeer = !!(v?.pane_id && hubOf(v.pane_id));
    const cachedInfo = isPeer ? {} : modelInfoResolved[kind + "@" + (machine || "")];
    if (cachedInfo) {
      if (catalogMissing(cachedInfo)) clearWdModelDisplay(true);
      else applyWdModelDisplay(formatRunModelDisplay(run, kind, cachedInfo), cachedInfo);
      syncQuotaContext();
      return;
    }
    if (run[0] || run[1]) {
      applyWdModelDisplay(formatRunModelDisplay(run, kind, {}), {});
    } else {
      clearWdModelDisplay(true);
    }
    const info = await modelsFor(kind, machine || "", { passive: true }).catch(() => ({}));
    if (!__S.activeWorkerKey || wdModelKey !== key) return;
    if (catalogMissing(info)) {
      clearWdModelDisplay(true);
    } else {
      applyWdModelDisplay(formatRunModelDisplay(run, kind, info), info);
    }
    syncQuotaContext();
  }
  function syncWdSummaryBar() {
    // Task summary is tucked inside the "More" details popover so the drawer opens straight to progress.
    if (wdSummaryEl && !wdSummaryEl.hidden) wdSummaryEl.hidden = true;
    wdDrawer?.querySelector?.(".wd-top")?.classList?.remove("has-summary");
  }
  function syncWdErrBanner(ctx = wdLastStatusCtx) {
    if (!wdErrBanner) return;
    if (!ctx) {
      if (!wdErrBanner.hidden) wdErrBanner.hidden = true;
      return;
    }
    const { status, lastErr, retryCount } = ctx;
    const isErrOrRetry = status === "retrying" || status === "error" || (status === "failed" && isQuotaWorkerState(ctx.activePane, ctx.supW, null, lastErr));
    const errText = String(lastErr || "").trim();
    const n = Number(retryCount) || 0;
    if (!isErrOrRetry || (!errText && n <= 0)) {
      if (!wdErrBanner.hidden) wdErrBanner.hidden = true;
      return;
    }
    const isRetrying = status === "retrying";
    const isQuotaErr = !isRetrying && isQuotaWorkerState(ctx.activePane, ctx.supW, null, lastErr);
    const wantCls = `wd-err-banner ${isRetrying ? "is-retrying" : "is-error"}`;
    if (wdErrBanner.className !== wantCls) wdErrBanner.className = wantCls;
    const headTitle = isRetrying
      ? (n > 0
        ? tx("worker.errBannerRetryingCount", "自动重试中 · 第 {n} 次尝试", { n })
        : tx("worker.errBannerRetrying", "自动重试中"))
      : isQuotaErr
        ? tx("worker.errBannerQuota", "额度已满")
        : (n > 0
          ? (n === 1
            ? tx("worker.errBannerExhaustedOne", "自动重试已耗尽 · 共重试 1 次")
            : tx("worker.errBannerExhaustedMany", "自动重试已耗尽 · 共重试 {n} 次", { n }))
          : tx("worker.errBannerError", "执行出错"));
    const hintHtml = isRetrying
      ? `<span class="wd-err-hint">${esc(tx("worker.errBannerRetryingHint", "系统自动兜底，无需介入"))}</span>`
      : isQuotaErr
        ? `<span class="wd-err-hint">${esc(tx("worker.errBannerQuotaHint", "配额受限 · 可切换模型或等待重置"))}</span>`
        : "";
    const detailHtml = errText
      ? `<div class="wd-err-detail mono">${esc(errText)}</div>`
      : "";
    setHTML(
      wdErrBanner,
      `<div class="wd-err-head"><span class="dot ${esc(status)}" aria-hidden="true"></span><span class="wd-err-title">${esc(headTitle)}</span>${hintHtml}</div>${detailHtml}`
    );
    if (wdErrBanner.hidden) wdErrBanner.hidden = false;
  }
  // Header second line: `状态 · [引擎图标] 模型 · 思考强度`. Live run state / token
  // summary belongs to the drawer footer bar, so it is never repeated here.
  function syncWdStatusLine(ctx = wdLastStatusCtx) {
    if (!wdStatusEl || !ctx) return;
    const { status, isLive, lastErr, retryCount, kind, supW } = ctx;
    const bKind = (isLive && status === "blocked")
      ? (__S.wdLastLive?.blocked_kind || resolveBlockedDialogKind(ctx.activePane, supW, __S.wdLastLive?.approval))
      : "";
    const isQuotaErr = (status === "error" || status === "failed") && isQuotaWorkerState(ctx.activePane, ctx.supW, null, lastErr);
    const modCls = bKind === "router" ? " is-router-handled" : bKind === "quota" ? " is-quota-limit" : "";
    const wantCls = "status " + status + modCls;
    if (wdStatusEl.className !== wantCls) wdStatusEl.className = wantCls;
    const stLabel = isLive && status === "blocked" ? blockedWorkerLabel(ctx.activePane, undefined, supW, __S.wdLastLive?.approval)
      : isQuotaErr ? tx("worker.quotaLimit", "额度已满")
      : formatWorkerRetryStatusLabel(status, retryCount, isLive, !!ctx.archived, !!ctx.aborted);
    const dotCls = `dot ${status}${modCls}`;
    const showErr = !(isLive && status === "working") && !!lastErr;
    const badge = renderEngineModelBadge({
      kind,
      model: wdHeaderRawModel || wdHeaderModel,
      effort: wdHeaderEffort,
      info: wdHeaderModelInfo || undefined,
      allowCatalogDefault: false,
    });
    const parts = [`<span class="wd-status-state">${esc(stLabel)}</span>`];
    if (showErr) {
      parts.push(`<span class="wd-status-sep" aria-hidden="true">·</span><span class="wd-status-err">${esc(wdShortErrText(lastErr))}</span>`);
    }
    if (badge.html) {
      parts.push(`<span class="wd-status-sep" aria-hidden="true">·</span>${badge.html}`);
    }
    const machLabel = String(ctx.machineLabel || "").trim();
    if (machLabel) {
      parts.push(`<span class="wd-status-sep" aria-hidden="true">·</span><span class="wd-status-machine">${esc(machLabel)}</span>`);
    }
    const timeInfo = typeof formatWorkerStatusTime === "function"
      ? formatWorkerStatusTime({ ...ctx, lastLive: __S.wdLastLive }, { msgs: wdThreadEl?._msgs || null })
      : null;
    if (timeInfo?.html) {
      parts.push(`<span class="wd-status-sep" aria-hidden="true">·</span>${timeInfo.html}`);
    }
    if (typeof syncWdStatusTimeTick === "function") syncWdStatusTimeTick(!!timeInfo?.isRunning);
    const tip = [stLabel, showErr ? String(lastErr).replace(/\s+/g, " ").trim() : "", badge.tip, machLabel, timeInfo?.tip || ""].filter(Boolean).join(" · ");
    if (wdStatusEl.title !== tip) wdStatusEl.title = tip;
    setHTML(wdStatusEl, `<span class="${esc(dotCls)}" aria-hidden="true"></span><span class="wd-status-txt">${parts.join("")}</span>`);
    syncWdErrBanner(ctx);
  }
  function syncWorkerDrawerMeta(opts = null) {
    if (!__S.activeWorkerKey || !wdDrawer) return;
    const { supW, livePaneId, livePane, liveAgent, name, past, transcriptTarget } = resolveWorkerContext();
    if (livePaneId && livePaneId !== __S.wdPaneId) DrawerShell.setWorkerPaneId(livePaneId);
    if (past?.id) __S.wdHistId = past.id;
    const activePane = liveAgent || (!past ? livePane : null);
    // A matched Collie worker keeps the engine it was launched with; compatible
    // CLI plugin workers (minimax-claude/deepseek-claude) surface the underlying
    // CLI kind (claude) on the pane, which must not relabel the engine.
    const kind = supW?.kind || activePane?.kind || past?.kind || "";
    let status = resolveEffectiveWorkerStatus(supW, activePane) || "gone";
    if (!liveAgent && (status === "shell" || status === "starting") && __S.wdLastLive?.status && __S.wdLastLive.status !== "shell") {
      status = normalizeAskSilencedStatus(__S.wdLastLive.status, __S.wdLastLive.ask_silenced, supW?.status === "starting" ? "starting" : "working");
    }
    const lastErr = (status === "error" || status === "retrying" || status === "failed") ? effectiveAgentLastError(activePane, supW) : "";
    const retryCount = (status === "error" || status === "retrying") ? effectiveAgentRetryCount(activePane, supW) : 0;
    const workerEnded = !!(supW?.ended || status === "gone" || status === "stopped" || status === "failed");
    const aborted = workerEnded && status !== "failed" && status !== "error" && isWorkerAborted(supW, past);
    const isLive = !!activePane;
    if (workerEnded) {
      clearWdLive(__S.wdPaneId || __S.wdLastLivePaneId);
    } else if (isLive && wdWorkingNoteActive && status !== "working" && status !== "starting" && __S.wdLastLive?.status !== "working") {
      wdWorkingNoteActive = false;
      wdWorkingNoteTail = "";
    }
    const pastLbl = workerLabelOf(past) || (past?.title && !isDirtyHistTitle(past.title) ? cleanLabel(past.title) : "");
    const workerLbl = (activePane ? agentLabelOf(activePane) : "") || workerLabelOf(supW) || pastLbl;
    const dispTitle = workerLbl || name || (past ? histName(past) : "") || __S.wdTaskTitle || (activePane ? title(activePane) : tx("worker.defaultTitle", "进行中任务"));
    if (isLive) {
      const becameLive = !__S.wdWasLive;
      __S.wdWasLive = true;
      __S.wdLastLiveTitle = dispTitle;
      __S.wdLastLivePaneId = activePane.pane_id || __S.wdPaneId || "";
      if (!liveAgent && isWdShell() && wdViewerEl?.dataset?.mode === "chat" && !wdThreadEl?._msgs?.length) {
        applyWdModeUI();
        openWorkerDrawerStream();
      } else if (liveAgent && wdViewerEl?.dataset?.mode === "screen" && curWdMode() === "chat") {
        applyWdModeUI();
        resetWdScreen();
        openWorkerDrawerStream();
      } else if (becameLive && !__S.wdStream && livePaneId) {
        applyWdModeUI();
        openWorkerDrawerStream({ preserve: true });
      }
      if (curWdMode() === "chat") syncStartupTask(wdThreadEl, supW?.task);
      const detName = name || supW?.name || "";
      if (detName && supW && (supW.last_error_clipped || (supW.task_clipped && !wdThreadEl?._msgs?.length))) {
        const key = wdDetailCacheKey(detName, supW);
        if (!wdWorkerDetailCache.has(key) && !wdWorkerDetailInflight.has(key)) {
          const openKey = __S.activeWorkerKey;
          fetchWdWorkerDetail(detName, supW).then((detail) => {
            if (!detail?.worker || __S.activeWorkerKey !== openKey) return;
            const merged = mergeWorkerDetail(resolveWorkerContext().supW || supW, detail);
            if (curWdMode() === "chat" && !wdThreadEl?._msgs?.length && merged?.task) {
              syncStartupTask(wdThreadEl, merged.task);
            }
            if (supW.last_error_clipped) syncWorkerDrawerMeta({ skipThreadRedraw: true });
          }).catch(() => {});
        }
      }
    } else {
      if (__S.wdWasLive) {
        handleWdLiveEnded(dispTitle, status, aborted);
        return;
      }
      clearWdLive(__S.wdPaneId || __S.wdLastLivePaneId);
      if (wdGoneEl) wdGoneEl.hidden = true;
      if (!opts?.skipThreadRedraw && wdThreadEl && !wdThreadEl._msgs && !wdThreadEl._awaitingLoad && curWdMode() === "chat" && transcriptTarget?.session) {
        const tKey = wdTranscriptCacheKey(transcriptTarget);
        if (tKey && wdThreadEl._failedTranscriptKey !== tKey) {
          loadWdHistory(transcriptTarget, supW, { preserve: true, _quietUpgrade: true });
        }
      }
    }
    if (wdTitleEl) {
      const fullTip = workerLbl && name && workerLbl !== name ? `${workerLbl} (${name})` : dispTitle;
      setText(wdTitleEl, dispTitle);
      if (wdTitleEl.title !== fullTip) wdTitleEl.title = fullTip;
    }
    const kl = kind ? (pluginLabelOf(kind) || kind) : "";
    if (wdKindEl) {
      setText(wdKindEl, kl);
      if (wdKindEl.hidden !== !kl) wdKindEl.hidden = !kl;
    }
    if (wdMetaKindEl) {
      setText(wdMetaKindEl, kl);
      if (wdMetaKindEl.hidden !== !kl) wdMetaKindEl.hidden = !kl;
    }
    const showRole = !!(isWorker(name) || supW || past?.created_by || __S.wdArchiveOnly);
    if (wdRoleEl) {
      if (wdRoleEl.hidden !== !showRole) wdRoleEl.hidden = !showRole;
    }
    const mach = activePane?.machine ?? supW?.machine ?? past?.machine ?? "";
    const ms = __S.state.machines || [];
    const machineLabel = wdDrawerMachineLabel(mach, ms);
    wdLastStatusCtx = { status, isLive, activePane, supW, lastErr, retryCount, kind, archived: !!(__S.wdArchiveOnly && !supW), aborted, machineLabel };
    wdLastStatusCtx.past = past;
    syncWdStatusLine(wdLastStatusCtx);
    renderWdPeekNote();
    const rawCwd = activePane?.cwd || supW?.cwd || past?.cwd || "";
    const home = ms.find((m) => m.id === mach)?.home;
    const shortCwd = rawCwd ? (home && rawCwd.startsWith(home) ? "~" + rawCwd.slice(home.length) : tilde(rawCwd)) : "";
    const cwdTxt = (ms.length > 1 && mach ? machineName(mach) + (shortCwd ? " · " : "") : "") + shortCwd;
    const cwdDisp = wdCompactCwdLabel(rawCwd, shortCwd, mach, ms);
    if (wdCwdEl) {
      setText(wdCwdEl, cwdDisp.label);
      if (wdCwdEl.title !== cwdDisp.fullTitle) wdCwdEl.title = cwdDisp.fullTitle;
      if (wdCwdEl.hidden !== !cwdDisp.label) wdCwdEl.hidden = !cwdDisp.label;
    }
    renderWdModel(liveAgent, supW, past);
    const popHref = isLive
      ? `#/p/${encodeURIComponent(activePane.pane_id)}`
      : (!__S.wdArchiveOnly && past) ? `#/h/${encodeURIComponent(past.id)}` : "";
    const popLabel = isLive ? tx("worker.popoutLive", "独立全屏打开会话") : tx("worker.popoutHist", "独立全屏查看记录");
    if (wdPopoutBtn) {
      if (wdPopoutBtn.hidden !== !popHref) wdPopoutBtn.hidden = !popHref;
      if (popHref) {
        if (wdPopoutBtn.getAttribute?.("href") !== popHref) wdPopoutBtn.href = popHref;
        if (wdPopoutBtn.title !== popLabel) wdPopoutBtn.title = popLabel;
      }
    }
    if (wdMpPopout) {
      if (wdMpPopout.hidden !== !popHref) wdMpPopout.hidden = !popHref;
      if (popHref && wdMpPopout.getAttribute?.("href") !== popHref) wdMpPopout.href = popHref;
      if (wdMpPopoutLabel) setText(wdMpPopoutLabel, popLabel);
    }
    const wtMap = computeWorkerThreadMap();
    const mapped = (!__S.wdArchiveOnly || supW) && name ? wtMap.get(name) : null;
    const linkedThreads = Array.isArray(mapped?.threads) ? [...mapped.threads] : (mapped?.rootId ? [mapped] : []);
    const topReturn = peekDrawerReturn();
    const needThreadInfo = !!(__S.wdFromThread || (topReturn?.kind === "thread" && topReturn.entryId));
    const entries = needThreadInfo ? allKnownEntries() : null;
    const tInfo = entries?.length ? computeReplyThreads(entries) : null;
    const source = activeWorkerSourceThread(tInfo);
    const ensureThreadInLinked = (rawId, titleHint = "") => {
      if (!rawId) return;
      const resolved = tInfo ? resolveThread(tInfo, rawId, rawId) : null;
      const rootId = resolved?.rootId || rawId;
      if (linkedThreads.some((t) => t.rootId === rootId)) return;
      const srvHit = Array.isArray(__S.sup?.topics) ? __S.sup.topics.find((x) => x && (x.root_id === rootId || x.latest_id === rootId)) : null;
      const title = cleanTopicText(titleHint) || resolved?.title || cleanTopicText(resolved?.topic) || cleanTopicText(srvHit?.topic) || cleanTopicText(srvHit?.title) || tx("worker.linkedThread", "关联话题");
      const latestAt = (+new Date(resolved?.latest?.at || srvHit?.latest_at || 0)) || 0;
      linkedThreads.unshift({
        rootId,
        focusId: entryKey(resolved?.latest) || srvHit?.latest_id || rootId,
        title,
        topic: resolved?.topic || cleanTopicText(srvHit?.topic) || "",
        list: resolved?.list || [],
        lastMentionAt: latestAt,
        structured: true,
        topicMatch: false,
        totalCount: resolved?.totalCount || Number(srvHit?.total_count) || 1,
        latestAt,
      });
    };
    if (__S.wdFromThread) ensureThreadInLinked(__S.wdFromThread, source.rootId ? source.title : "");
    if (source.rootId) ensureThreadInLinked(source.rootId, source.title);
    const primaryRoot = linkedThreads[0]?.rootId || "";
    if (wdThreadBtn) {
      const showLegacyThreadBtn = !!primaryRoot && (!source.rootId || linkedThreads.some((t) => t.rootId !== source.rootId));
      if (wdThreadBtn.hidden !== !showLegacyThreadBtn) wdThreadBtn.hidden = !showLegacyThreadBtn;
      if (wdThreadBtn.dataset.wdThread !== primaryRoot) wdThreadBtn.dataset.wdThread = primaryRoot;
    }
    syncWdLinkedTopics(linkedThreads, source.rootId ? { sourceRoot: source.rootId, sourceTitle: source.title } : {});
    wdMoreState.cwdText = cwdTxt;
    wdMoreState.rawCwd = rawCwd;
    syncWdSummaryBar();
    syncWdMoreMenuInfo();
    syncWorkerDrawerSwitcher?.();
    if (wdGoneEl && !wdGoneEl.hidden) wdGoneEl.hidden = true;
    applyWdModeUI();
    syncWorkerComposerUI();
    syncQuotaContext();
    if (!opts?.skipThreadRedraw && wdThreadEl && wdThreadEl._msgs?.length && typeof wdThreadEl._redraw === "function" && !isWdSlidePending()) {
      const nextLiveCtx = resolveThreadLiveContext(wdThreadEl);
      const nextLiveWorking = !!nextLiveCtx.isLiveWorking;
      const nextLiveWaiting = !!nextLiveCtx.isWaiting;
      const nextLiveRetrying = !!nextLiveCtx.isRetrying;
      const nextEnded = !!nextLiveCtx.isEnded;
      const workingChanged = wdThreadEl._lastLiveWorking !== undefined && wdThreadEl._lastLiveWorking !== nextLiveWorking;
      const waitingChanged = wdThreadEl._lastLiveWaiting !== undefined && wdThreadEl._lastLiveWaiting !== nextLiveWaiting;
      const retryingChanged = wdThreadEl._lastLiveRetrying !== undefined && wdThreadEl._lastLiveRetrying !== nextLiveRetrying;
      const endedChanged = wdThreadEl._isEnded !== undefined && wdThreadEl._isEnded !== nextEnded;
      if (workingChanged || waitingChanged || retryingChanged || endedChanged) {
        const seq = wdSeq;
        const sched = typeof queueMicrotask === "function" ? queueMicrotask : (fn) => Promise.resolve().then(fn);
        sched(() => { if (__S.activeWorkerKey && wdSeq === seq && !isWdSlidePending()) wdThreadEl._redraw?.(); });
      }
    }
  }
