  // ───────────────────────────── Unified Right Drawer Shell (File / Dispatched Worker)
  const pane = $("#file-view");
  const fileScrim = $("#file-scrim");
  const fvWidenBtn = $("#fv-widen");
  let drawerWide = !!store.get("drawerWide", store.get("threadWide", false));
  let fileWide = drawerWide;
  let sidePaneOverlay = "";
  let notesOpen = false;
  const normalizeDrawerLeftSlot = (v) => (v === "sidebar" ? "sidebar" : "notes");
  let drawerLeftSlot = normalizeDrawerLeftSlot(store.get("drawerLeftSlot", "notes"));
  let sidebarAutoCollapsedByNotes = false;
  var _onSideExpandCloseNotebook = null;
  var _onSideCollapseRecallNotebook = null;
  var _canRecallLeftNotes = null;
  function setDrawerLeftSlot(next) {
    drawerLeftSlot = normalizeDrawerLeftSlot(next);
    store.set("drawerLeftSlot", drawerLeftSlot);
  }
  let _lastFileW = 0;
  let activeWorkerKey = null; // "" | workerName | paneId when #worker-drawer is open
  let wdPaneId = "";
  let wdWorkerName = "";
  let wdHistId = "";
  let wdArchiveOnly = false;
  function activeArchiveHistId() { return wdArchiveOnly ? wdHistId : ""; }
  let wdFromThread = "";
  let wdTaskTitle = "";
  let wdTaskNote = "";
  let wdScrollRestoreGen = 0;
  let wdScrollRestoreActive = false;
  let wdMode = "chat";
  let wdPeekMode = "";
  let wdComposerOpen = false;
  let wdWasLive = false;
  let wdLastLiveTitle = "";
  let wdLastLivePaneId = "";
  let workerWide = drawerWide;
  let _lastWorkerW = 0;
  let _lastDrawerW = 460;

  const SIDE_RAIL_W = 54;
  const NOTES_WIDE_MIN = 1280;
  const NOTES_WIDE_MQ = "(min-width: 1280px) and (hover: hover) and (pointer: fine)";
  const NOTES_CARD_W = 256;
  const NOTES_GUTTER_MIN = 56 / 3;
  const NOTES_GUTTER_MAX = 64;
  function computeLeftNotesGutter(stageW, colW = currentColW()) {
    return Math.max(NOTES_GUTTER_MIN, Math.min(NOTES_GUTTER_MAX, (stageW - NOTES_CARD_W - colW) / 3));
  }
  function leftNotesDockFootprint(stageW, colW = currentColW()) {
    return NOTES_CARD_W + computeLeftNotesGutter(stageW, colW);
  }
  const expandedSideW = () => Math.max(268, Math.min(300, 108 + vpWidth() * 0.16));
  const isOverlaySidebarViewport = () => getViewportSnap().overlaySide;
  const isDesktopDrawerViewport = () => getViewportSnap().desktopDrawer;
  const currentSideW = () => {
    const w = vpWidth();
    if (w <= 760) return 0;
    if (isOverlaySidebarViewport()) return SIDE_RAIL_W;
    if (w > 1000 && $("#app")?.classList?.contains("side-collapsed")) return SIDE_RAIL_W;
    return expandedSideW();
  };
  const resolvedPostSideW = (preSideW = -1) => {
    const w = vpWidth();
    if (w <= 760) return 0;
    if (isOverlaySidebarViewport()) return SIDE_RAIL_W;
    if (w > 1000 && $("#app")?.classList?.contains("side-collapsed")) return SIDE_RAIL_W;
    if (typeof preSideW === "number" && preSideW > SIDE_RAIL_W + 1) return preSideW;
    return expandedSideW();
  };
  const isLeftDockedNotesOpen = (colEl = $("#v-collie")) => !!(
    view === "collie" &&
    colEl?.classList?.contains("has-notes") &&
    colEl?.classList?.contains("notes-left") &&
    isWideNotesViewport()
  );
  const isAnyRightDrawerOpen = () => {
    const appEl = $("#app");
    return !!(
      activeWorkerKey ||
      appEl?.classList?.contains("has-drawer") ||
      appEl?.classList?.contains("has-file") ||
      appEl?.classList?.contains("has-worker")
    );
  };
  const drawerAvail = (overrideSideW) => {
    const sideW = (typeof overrideSideW === "number" && overrideSideW >= 0) ? overrideSideW : currentSideW();
    return Math.max(480, vpWidth() - sideW);
  };
  const drawerDefaultW = (overrideSideW) => {
    const avail = drawerAvail(overrideSideW);
    const std = Math.round(Math.min(540, Math.max(440, vpWidth() * 0.34)));
    return Math.max(360, Math.min(std, avail - 340));
  };
  const drawerWideW = (overrideSideW) => {
    const avail = drawerAvail(overrideSideW);
    const minMain = vpWidth() >= 1400 ? 340 : 320;
    const target = Math.round(avail * 0.50);
    const maxSafe = Math.max(480, avail - minMain);
    return Math.min(Math.max(540, target), maxSafe);
  };
  const drawerMaxW = (overrideSideW) => Math.max(420, drawerAvail(overrideSideW) - 340);
  const drawerNormalMaxW = (overrideSideW) => Math.max(
    drawerDefaultW(overrideSideW),
    Math.min(drawerMaxW(overrideSideW), drawerWideW(overrideSideW) - 160),
  );
  const drawerDragMaxW = () => {
    const avail = drawerAvail();
    return Math.max(drawerMaxW(), drawerWideW(), Math.min(Math.round(avail * 0.78), avail - 200));
  };
  const drawerGripWideCut = () => Math.max(drawerDefaultW() + 60, drawerWideW() - 48);
  const unifiedDrawerW = (overrideSideW) => (
    drawerWide
      ? drawerWideW(overrideSideW)
      : Math.max(360, Math.min(store.get("drawerW", 0) || drawerDefaultW(overrideSideW), drawerNormalMaxW(overrideSideW)))
  );
  const setUnifiedDrawerWide = (next, opts = null) => {
    drawerWide = !!next;
    fileWide = drawerWide;
    workerWide = drawerWide;
    if (!drawerWide && opts?.fromToggle) {
      const saved = Number(store.get("drawerW", 0)) || 0;
      if (saved > drawerDefaultW() + 60) store.del("drawerW");
    }
    store.set("drawerWide", drawerWide);
  };
  const setAppDrawerW = (px) => {
    const w = Math.round(px);
    _lastDrawerW = w;
    const appEl = $("#app");
    if (appEl?.style) appEl.style.setProperty("--drawer-w", w + "px");
  };
  const syncAppDrawerClasses = () => {
    const appEl = $("#app");
    if (!appEl) return;
    const hasF = appEl.classList.contains("has-file");
    const hasW = appEl.classList.contains("has-worker");
    appEl.classList.toggle("has-drawer", hasF || hasW);
    const wide = isDesktopDrawerViewport() && ((hasF && fileWide) || (hasW && workerWide));
    appEl.classList.toggle("drawer-wide", wide);
  };
  let _drawerGlideRAF = 0;
  let _drawerGlideFallbackTimer = 0;
  let _drawerGlideCleanup = null;
  let _drawerGlideState = null;
  let _drawerGlideGen = 0;
  const isLayoutGliding = () => !!(_drawerGlideState || _sideGlideCleanup);
  _isGlideActive = isLayoutGliding;
  const scrollerGutterW = (sc) => (sc ? Math.max(0, (sc.offsetWidth || 0) - (sc.clientWidth || 0)) : 0);

  let _parkedSuperRows = [];
  let _parkedSuperTimer = 0;
  let _parkedSuperGen = 0;
  let _parkedSuperScroller = null;
  let _parkedSuperOnScroll = null;
  var _parkedAtScrollTop = -1;
  var _unparkTightBufOnce = false;
  var _parkedHydrateFn = null;
  function supportsCvHiddenParking() {
    return !isIOSWebKit()
      && typeof CSS !== "undefined" && typeof CSS.supports === "function"
      && CSS.supports("content-visibility", "hidden")
      && CSS.supports("contain-intrinsic-block-size", "1px");
  }
  function cancelParkedSuperTimer() {
    if (_parkedSuperTimer) {
      if (typeof cancelIdleCallback === "function" && _parkedSuperTimer._isIdle) {
        cancelIdleCallback(_parkedSuperTimer.id);
      } else {
        clearTimeout(_parkedSuperTimer.id ?? _parkedSuperTimer);
      }
      _parkedSuperTimer = 0;
    }
  }
  function unbindParkedSuperScroll() {
    if (_parkedSuperScroller && _parkedSuperOnScroll) {
      _parkedSuperScroller.removeEventListener?.("scroll", _parkedSuperOnScroll);
      _parkedSuperScroller.removeEventListener?.("wheel", _parkedSuperOnScroll);
    }
    _parkedSuperScroller = null;
    _parkedSuperOnScroll = null;
  }
  let _inUnparkSuperRows = false;
  let _themeSettleEls = [];
  let _themeSettleRAF = 0;
  function queueThemeSettleClear(els) {
    for (let i = 0; i < els.length; i++) _themeSettleEls.push(els[i]);
    if (_themeSettleRAF) return;
    const clearSettle = () => {
      _themeSettleRAF = 0;
      const batch = _themeSettleEls;
      _themeSettleEls = [];
      for (let i = 0; i < batch.length; i++) batch[i]?.classList?.remove?.("is-theme-settle");
    };
    if (typeof requestAnimationFrame === "function") _themeSettleRAF = requestAnimationFrame(clearSettle);
    else clearSettle();
  }
  function isUnparkingSuperRows() { return _inUnparkSuperRows; }
  function unparkSuperRowBatch(sc, rows, skipScrollAdjust) {
    if (!rows || !rows.length) return;
    const discardDeferred = !!(skipScrollAdjust && typeof skipScrollAdjust === "object" && skipScrollAdjust.discardDeferred);
    skipScrollAdjust = !!(skipScrollAdjust === true || skipScrollAdjust?.skipScrollAdjust);
    let valid = rows.filter((el) => el && el.isConnected !== false && el.classList?.contains?.("is-layout-parked"));
    if (!valid.length) return;
    const adjustScroll = !skipScrollAdjust && sc && sc.clientHeight > 0 && view === "collie"
      && !ScrollController.smoothScrolling;
    const scWPre = adjustScroll ? Math.round(sc.clientWidth || 0) : 0;
    _inUnparkSuperRows = true;
    try {
      const superThread = $("#super-thread");
      const wasAtBottom = adjustScroll && !anchorWin && ScrollController.isStickyBottom() && (
        ScrollController.readingPosition?.atBottom
        || (!ScrollController.readingPosition && isCollieNearBottom(sc))
      );
      let shBefore = 0;
      let stBefore = 0;
      let anchorEl = null;
      let anchorTopBefore = 0;
      if (adjustScroll && !wasAtBottom) {
        shBefore = sc.scrollHeight;
        stBefore = sc.scrollTop;
        const sr = sc.getBoundingClientRect?.();
        const readingPos = ScrollController.readingPosition;
        const readingId = readingPos?.anchorId || "";
        if (readingId && superThread && sr) {
          const cand = superThread.querySelector?.(`.msg[data-id="${CSS.escape(readingId)}"], .event[data-id="${CSS.escape(readingId)}"]`);
          const row = cand?.closest?.(".say, .mine") || cand;
          if (cand && (!row || !row.classList?.contains?.("is-layout-parked")) && typeof cand.getBoundingClientRect === "function") {
            const blk = typeof resolveCollieAnchorBlock === "function" ? resolveCollieAnchorBlock(cand, readingPos) : null;
            const probe = (blk && typeof blk.getBoundingClientRect === "function") ? blk : cand;
            const pr = probe.getBoundingClientRect();
            if (pr && pr.height > 0 && pr.bottom > sr.top && pr.top < sr.bottom) {
              anchorEl = probe;
              anchorTopBefore = pr.top;
            }
          }
        }
        const kids = !anchorEl ? superThread?.children : null;
        if (kids && kids.length && sr) {
          let lo = 0, hi = kids.length - 1;
          while (lo < hi) {
            const mid = (lo + hi) >> 1;
            const r = kids[mid]?.getBoundingClientRect?.();
            if (r && r.bottom < sr.top) lo = mid + 1;
            else hi = mid;
          }
          for (let i = lo; i < Math.min(kids.length, lo + 12); i++) {
            const c = kids[i];
            if (c && !c.classList?.contains?.("is-layout-parked") && typeof c.getBoundingClientRect === "function") {
              const r = c.getBoundingClientRect();
              if (r.height > 0 && r.bottom > sr.top && r.top < sr.bottom) {
                anchorEl = c;
                anchorTopBefore = r.top;
                break;
              }
            }
          }
        }
      }
      if (adjustScroll) markProgrammaticScroll(120);
      const settleTheme = _parkedThemeDirty && !skipScrollAdjust;
      const needHydrate = [];
      const unparked = [];
      for (let i = 0; i < valid.length; i++) {
        let el = valid[i];
        if (el._collieDeferredItem) {
          if (discardDeferred) {
            if (el._collieKey && superThread?._collieNodes instanceof Map && superThread._collieNodes.get(el._collieKey) === el) {
              superThread._collieNodes.delete(el._collieKey);
            }
            el._collieDeferredItem = null;
            el.remove?.();
            continue;
          }
          if (skipScrollAdjust) {
            // Never clear _collieDeferredItem or remove is-layout-parked without materializing.
            continue;
          }
          if (typeof materializeDeferredSuperRow === "function") {
            const realEl = materializeDeferredSuperRow(superThread, el);
            if (realEl && realEl !== el) {
              el = realEl;
              valid[i] = realEl;
            }
          }
        }
        if (settleTheme) el.classList.add("is-theme-settle");
        el.classList.remove("is-layout-parked");
        if (el.style) el.style.containIntrinsicBlockSize = "";
        unparked.push(el);
        if (!skipScrollAdjust && !el._collieRichHydrated) {
          el._collieRichHydrated = true;
          el._collieRichHydratedSig = el._collieSig;
          el._collieRichSyncW = 0;
          needHydrate.push(el);
        }
      }
      valid = unparked;
      const hFn = _parkedHydrateFn || _defaultSuperRowHydrateFn;
      if (needHydrate.length && hFn) hFn(needHydrate);
      if (adjustScroll && valid.length && superThread && typeof syncVisibleRichLayoutInSuperThread === "function") {
        sc._colliePreW = scWPre;
        syncVisibleRichLayoutInSuperThread(superThread, sc, false, valid);
        sc._colliePreW = 0;
      }
      if (settleTheme && valid.length) {
        void valid[0].offsetHeight;
        queueThemeSettleClear(valid);
      }
      if (adjustScroll) {
        let scrollChanged = false;
        if (wasAtBottom) {
          const shAfter = sc.scrollHeight;
          const chAfter = sc.clientHeight;
          const maxTop = Math.max(0, shAfter - chAfter);
          if (Math.abs(sc.scrollTop - maxTop) > 0.05) {
            ScrollController.snapToBottom(sc, 120, shAfter, chAfter);
            scrollChanged = true;
          }
          if (ScrollController.readingPosition || scrollChanged) {
            ScrollController.readingPosition = { atBottom: true, scrollTop: sc.scrollTop };
          }
        } else {
          if (anchorEl && anchorEl.isConnected !== false) {
            const delta = anchorEl.getBoundingClientRect().top - anchorTopBefore;
            if (Math.abs(delta) > 0.05) {
              const want = Math.max(0, sc.scrollTop + delta);
              ScrollController.writeTop(sc, want, { markMs: 120 });
              const residual = anchorEl.getBoundingClientRect().top - anchorTopBefore;
              if (Math.abs(residual) > 0.5) {
                const adj = Math.max(0, Math.round(sc.scrollTop + residual));
                if (adj !== sc.scrollTop) ScrollController.writeTop(sc, adj, { markMs: 120 });
              }
              scrollChanged = true;
            }
          } else {
            const delta = sc.scrollHeight - shBefore;
            if (Math.abs(delta) > 0.05) {
              const target = Math.max(0, stBefore + delta);
              if (Math.abs(sc.scrollTop - target) > 0.05) {
                ScrollController.writeTop(sc, target, { markMs: 120 });
                scrollChanged = true;
              }
            }
          }
          if (scrollChanged && ScrollController.readingPosition) {
            if (ScrollController.readingPosition.anchorId) ScrollController.readingPosition = { ...ScrollController.readingPosition, scrollTop: sc.scrollTop };
            else ScrollController.rememberReadingPosition(sc);
          }
        }
        if (scWPre > 0) {
          if (!(sc._collieRowHCache instanceof Map) || sc._collieRowHCacheW !== scWPre) {
            sc._collieRowHCache = new Map();
            sc._collieRowHCacheW = scWPre;
          }
          const realDom = typeof Document === "function" && document instanceof Document;
          for (let i = 0; i < valid.length; i++) {
            const el = valid[i];
            if (!el?._collieSig) continue;
            const padY = el.classList?.contains?.("event")
              ? (el.classList.contains("error") ? 18 : 8)
              : (realDom
                ? (el.classList?.contains?.("say") && el.classList.contains("cont") ? 23 : 0)
                : (el.classList?.contains?.("mine") && !el.classList.contains("is-media-only") ? 20 : 0));
            const rawH = (typeof el.getBoundingClientRect === "function" ? el.getBoundingClientRect().height : 0) || el.offsetHeight || 0;
            const h = rawH > 0 ? Math.max(1, Math.round((rawH - padY) * 100) / 100) : 0;
            if (h > 0) {
              if (sc._collieRowHCache.size >= 300) sc._collieRowHCache.delete(sc._collieRowHCache.keys().next().value);
              sc._collieRowHCache.set(el._collieSig, h);
            }
          }
        }
      }
    } finally {
      if (sc) sc._colliePreW = 0;
      _inUnparkSuperRows = false;
    }
  }
  let _parkedScrollKeep = false;
  let _parkedThemeDirty = false;
  let _parkedAboveSettled = false;
  var _defaultSuperRowHydrateFn = null;
  function unparkNearViewportRows(sc) {
    const tight = _unparkTightBufOnce || !!sc?._colliePreParkPending || !!collieSmoothScroll;
    _unparkTightBufOnce = false;
    if (!_parkedSuperRows.length || _inUnparkSuperRows || view !== "collie" || (typeof todayViewActive !== "undefined" && todayViewActive) || isLayoutGliding() || !sc?.getBoundingClientRect) return;
    const sr = sc.getBoundingClientRect();
    if (!sr || sr.height <= 0) return;
    const buf = tight ? 120 : Math.max(600, Math.round(sr.height * 1.35));
    const topLim = sr.top - buf, botLim = sr.bottom + buf;
    const near = [], rest = [];
    for (let i = 0; i < _parkedSuperRows.length; i++) {
      const el = _parkedSuperRows[i];
      if (!el?.isConnected || !el.classList?.contains("is-layout-parked")) continue;
      const r = el.getBoundingClientRect?.();
      if (!r || (r.bottom >= topLim && r.top <= botLim)) near.push(el);
      else rest.push(el);
    }
    _parkedSuperRows = rest;
    if (near.length) unparkSuperRowBatch(sc, near);
    if (!_parkedSuperRows.length) {
      _parkedScrollKeep = false; _parkedThemeDirty = false; _parkedAboveSettled = false; _parkedHydrateFn = null; unbindParkedSuperScroll();
      if (typeof flushSuperJumpAfterThemeOrUnpark === "function") flushSuperJumpAfterThemeOrUnpark();
    } else {
      if (_parkedSuperScroller !== sc) bindParkedSuperScroll(sc);
      if (!_parkedSuperTimer && !intModal?.open && !collieScrolling && !collieTouchActive && !ScrollController.smoothScrolling) {
        scheduleUnparkSuperRows(sc);
      }
    }
  }
  function scheduleScrollParkedUnpark(sc) {
    if (_parkedScrollKeep && _parkedSuperRows.length && !_parkedSuperTimer) {
      scheduleUnparkSuperRows(sc || _parkedSuperScroller || viewScroller("collie"));
    }
  }
  function flushParkedSuperRows(skipScrollAdjust) {
    const skipScroll = !!(skipScrollAdjust === true || skipScrollAdjust?.skipScrollAdjust);
    const discardDeferred = !!(skipScrollAdjust && typeof skipScrollAdjust === "object" && skipScrollAdjust.discardDeferred);
    _parkedSuperGen++;
    _parkedAboveSettled = false;
    cancelParkedSuperTimer();
    const sc = _parkedSuperScroller || (view === "collie" ? viewScroller("collie") : null);
    if (sc) sc._colliePreParkPending = false;
    unbindParkedSuperScroll();
    const rows = _parkedSuperRows;
    _parkedSuperRows = [];
    for (const ch of $("#super-thread")?.children || []) {
      if (ch?.classList?.contains?.("is-layout-parked") && !rows.includes(ch)) rows.push(ch);
    }
    if (skipScroll && !discardDeferred) {
      const deferredKeep = [];
      const normalRows = [];
      for (let i = 0; i < rows.length; i++) {
        const el = rows[i];
        if (!el || el.isConnected === false || !el.classList?.contains?.("is-layout-parked")) continue;
        if (el._collieDeferredItem) deferredKeep.push(el);
        else normalRows.push(el);
      }
      if (normalRows.length) unparkSuperRowBatch(sc, normalRows, true);
      _parkedSuperRows = deferredKeep;
      _parkedScrollKeep = deferredKeep.length > 0;
      if (!deferredKeep.length) _parkedHydrateFn = null;
    } else {
      _parkedScrollKeep = false;
      if (rows.length) unparkSuperRowBatch(sc, rows, discardDeferred ? { skipScrollAdjust: true, discardDeferred: true } : skipScroll);
      _parkedHydrateFn = null;
    }
    _parkedThemeDirty = false;
    _parkedAtScrollTop = -1;
    _unparkTightBufOnce = false;
    if (!_parkedSuperRows.length && typeof flushSuperJumpAfterThemeOrUnpark === "function") flushSuperJumpAfterThemeOrUnpark();
  }
  function bindParkedSuperScroll(sc) {
    if (_parkedSuperScroller === sc) return;
    unbindParkedSuperScroll();
    _parkedSuperScroller = sc;
    _parkedSuperOnScroll = (ev) => {
      if (ev?.type !== "wheel" && (isLayoutGliding() || performance.now() < programmaticScrollUntil)) return;
      if (!_parkedSuperRows.length || _inUnparkSuperRows) return;
      if (sc) sc._colliePreParkPending = false;
      if (_parkedScrollKeep) {
        unparkNearViewportRows(sc);
        return;
      }
      flushParkedSuperRows();
    };
    sc.addEventListener?.("scroll", _parkedSuperOnScroll, { passive: true });
    sc.addEventListener?.("wheel", _parkedSuperOnScroll, { passive: true });
  }
  function commitParkedList(sc, kids, midIdx, keepScroll, skipAtomicAbove) {
    const list = [];
    for (let i = 0; i < kids.length; i++) {
      const el = kids[i];
      if (el?.classList?.contains?.("is-layout-parked")) list.push({ el, d: Math.abs(i - midIdx) });
    }
    list.sort((a, b) => a.d - b.d);
    _parkedSuperRows = list.map((x) => x.el);
    _parkedAboveSettled = !!skipAtomicAbove;
    if (_parkedSuperRows.length) {
      if (keepScroll) _parkedScrollKeep = true;
      bindParkedSuperScroll(sc);
    }
    return _parkedSuperRows.length > 0;
  }
  function computeSuperSwitchVisibleWindow(items, sc, ctx) {
    if (!Array.isArray(items) || items.length <= 10 || !sc || !supportsCvHiddenParking()) return null;
    if (ctx?.shouldApplyUnreadAnchor) return null;
    const hCache = sc._collieRowHCache instanceof Map ? sc._collieRowHCache : null;
    const estH = (it) => {
      const cached = hCache && it?.sig ? hCache.get(it.sig) : 0;
      if (cached > 0) return cached;
      if (it?.role === "collie") {
        const len = typeof it.entry?.text === "string" ? it.entry.text.length : 0;
        return len > 320 ? Math.min(720, 240 + Math.round(len / 4)) : 240;
      }
      return it?.role === "user" ? 88 : 40;
    };
    const scan = (s, step, minN, maxN, b) => {
      let sum = 0, n = 0, idx = s;
      for (let i = s; i >= 0 && i < items.length; i += step) {
        idx = i; n++; sum += estH(items[i]);
        if (n >= minN && (sum >= b || n >= maxN)) break;
      }
      return idx;
    };
    let k0 = 0, k1 = items.length - 1;
    const vh = Number(sc.clientHeight) || (typeof innerHeight === "number" ? innerHeight : 800);
    const focusTargetId = String(ctx?.opts?.focusTargetId || "").trim();
    if (focusTargetId) {
      let ai = -1;
      for (let i = 0; i < items.length; i++) if (items[i]?.entryId === focusTargetId || items[i]?.key === focusTargetId) { ai = i; break; }
      if (ai < 0) return null;
      k0 = ai > 0 ? scan(ai - 1, -1, 2, 5, 700) : 0;
      k1 = scan(ai, 1, 3, 7, 1100);
    } else if (ctx?.forceBottom || ctx?.atBottom) {
      k0 = scan(k1, -1, 4, 14, Math.max(760, Math.min(1150, Math.round(vh * 1.15))));
    } else if (ctx?.holdRestore && !ctx.holdRestore.atBottom && ctx.holdRestore.anchorId) {
      const aid = ctx.holdRestore.anchorId;
      let ai = -1;
      for (let i = 0; i < items.length; i++) if (items[i]?.entryId === aid || items[i]?.key === aid) { ai = i; break; }
      if (ai < 0) return null;
      k0 = ai > 0 ? scan(ai - 1, -1, 1, 3, 600) : 0;
      k1 = scan(ai, 1, 3, 6, 1200);
    } else return null;
    if (k0 <= 0 && k1 >= items.length - 1) return null;
    return { k0, k1, estH };
  }
  function preParkSuperRowsForSwitch(box, sc, ctx, hydrateFn) {
    const kids = box?.children;
    if (!kids || kids.length <= 10 || !sc || !supportsCvHiddenParking()) return false;
    const hCache = sc._collieRowHCache instanceof Map ? sc._collieRowHCache : null;
    const estH = (el) => {
      const cached = hCache && el?._collieSig ? hCache.get(el._collieSig) : 0;
      if (cached > 0) return cached;
      return el?.classList?.contains?.("say") ? 280 : el?.classList?.contains?.("mine") ? 96 : 40;
    };
    const scan = (s, step, minN, maxN, b) => {
      let sum = 0, n = 0, idx = s;
      for (let i = s; i >= 0 && i < kids.length; i += step) {
        idx = i; n++; sum += estH(kids[i]);
        if (n >= minN && (sum >= b || n >= maxN)) break;
      }
      return idx;
    };
    let k0 = 0, k1 = kids.length - 1;
    const focusTargetId = String(ctx?.opts?.focusTargetId || "").trim();
    if (focusTargetId) {
      let ai = -1;
      for (let i = 0; i < kids.length; i++) if (kids[i]?._collieEntryId === focusTargetId || kids[i]?._collieKey === focusTargetId) { ai = i; break; }
      if (ai < 0) return false;
      k0 = ai > 0 ? scan(ai - 1, -1, 2, 5, 700) : 0;
      k1 = scan(ai, 1, 3, 7, 1100);
    } else if (ctx?.forceBottom || ctx?.atBottom) {
      k0 = scan(k1, -1, 4, 14, 1400);
    } else if (ctx?.holdRestore && !ctx.holdRestore.atBottom && ctx.holdRestore.anchorId) {
      const aid = ctx.holdRestore.anchorId;
      let ai = -1;
      for (let i = 0; i < kids.length; i++) if (kids[i]?._collieEntryId === aid || kids[i]?._collieKey === aid) { ai = i; break; }
      if (ai < 0) return false;
      k0 = ai > 0 ? scan(ai - 1, -1, 1, 3, 600) : 0;
      k1 = scan(ai, 1, 3, 6, 1200);
    } else return false;
    let cnt = 0;
    for (let i = 0; i < kids.length; i++) {
      const el = kids[i], cl = el?.classList;
      if (i >= k0 && i <= k1) {
        if (el?._collieDeferredItem) {
          el._collieRichHydrated = false;
          cnt++;
        }
        continue;
      }
      if (cl?.contains?.("is-layout-parked")) {
        el._collieRichHydrated = false;
        cnt++;
        continue;
      }
      if (!el?.style || !(cl?.contains("say") || cl?.contains("mine") || cl?.contains("event")) || cl.contains("flash") || el._collieHasSuggest || hasMountedHtmlCardIn(el)) continue;
      el.style.containIntrinsicBlockSize = estH(el) + "px";
      cl.add("is-layout-parked");
      el._collieRichHydrated = false;
      cnt++;
    }
    if (!cnt) return false;
    _parkedSuperGen++; cancelParkedSuperTimer();
    _parkedThemeDirty = false; _parkedAtScrollTop = -1; _unparkTightBufOnce = true; _parkedHydrateFn = hydrateFn || null;
    sc._colliePreParkPending = true;
    commitParkedList(sc, kids, (k0 + k1) >> 1, true, true);
    scheduleUnparkSuperRows(sc, { delayMs: 450 });
    return true;
  }
  function parkOffscreenSuperRows(sc, opts = null) {
    const colEl = $("#v-collie");
    if (!sc || view !== "collie" || (typeof todayViewActive !== "undefined" && todayViewActive) || superSearchOpen || colEl?.hidden || colEl?.classList?.contains?.("is-parked") || !supportsCvHiddenParking()) return false;
    if (opts?.reuseIfParked && _parkedSuperRows.length && _parkedSuperScroller === sc && _parkedScrollKeep && !_parkedThemeDirty && _parkedAtScrollTop >= 0 && Math.abs((Number(sc.scrollTop) || 0) - _parkedAtScrollTop) <= 1) {
      const alive = _parkedSuperRows.filter((el) => el?.isConnected && el.classList?.contains?.("is-layout-parked"));
      if (alive.length) { _parkedSuperRows = alive; _parkedSuperGen++; cancelParkedSuperTimer(); return true; }
      _parkedSuperRows = [];
    }
    const superThread = $("#super-thread");
    const kids = superThread?.children;
    const minRows = Math.max(4, Number(opts?.minRows) || 24);
    if (!kids || kids.length <= minRows || typeof sc.getBoundingClientRect !== "function") return false;
    const sr = sc.getBoundingClientRect();
    if (!sr || sr.height <= 0) return false;
    _parkedSuperGen++;
    cancelParkedSuperTimer();
    const belowOnly = !!opts?.belowOnly;
    const keepDuringScroll = !!opts?.keepDuringScroll;
    if (!keepDuringScroll) _parkedScrollKeep = false;
    const tightBuf = !!opts?.tightBuf;
    const buf = tightBuf ? Math.max(160, Math.round(sr.height * 0.35)) : Math.max(600, Math.round(sr.height * 1.35));
    const topLim = sr.top - buf;
    const botLim = sr.bottom + buf;
    // Binary-search first child intersecting [topLim, botLim] (clean read before any DOM writes).
    let lo = 0, hi = kids.length - 1;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      const r = kids[mid]?.getBoundingClientRect?.();
      if (r && r.bottom < topLim) lo = mid + 1;
      else hi = mid;
    }
    let visStart = lo;
    let visEnd = lo;
    for (let i = lo; i < kids.length; i++) {
      const r = kids[i]?.getBoundingClientRect?.();
      visEnd = i;
      if (r && r.top > botLim) break;
    }
    const padRows = tightBuf ? 1 : 4;
    visStart = belowOnly ? 0 : Math.max(0, visStart - padRows);
    visEnd = Math.min(kids.length - 1, visEnd + padRows);
    if (visStart === 0 && visEnd >= kids.length - 1) return false;

    const realDom = typeof Document === "function" && document instanceof Document;
    const toPark = [];
    const toUnpark = [];
    for (let i = 0; i < kids.length; i++) {
      const el = kids[i];
      if (!el?.classList || !el.style) continue;
      const isRow = el.classList.contains("say") || el.classList.contains("mine") || el.classList.contains("event");
      if (!isRow) continue;
      const inVis = i >= visStart && i <= visEnd;
      const already = el.classList.contains("is-layout-parked");
      if (inVis) {
        if (already) toUnpark.push(el);
      } else if (!already) {
        if (el.classList.contains("flash") || el._collieHasSuggest || hasMountedHtmlCardIn(el)) continue;
        const padY = el.classList.contains("event")
          ? (el.classList.contains("error") ? 18 : 8)
          : (realDom
            ? (el.classList.contains("say") && el.classList.contains("cont") ? 23 : 0)
            : (el.classList.contains("mine") && !el.classList.contains("is-media-only") ? 20 : 0));
        const rawH = (typeof el.getBoundingClientRect === "function" ? el.getBoundingClientRect().height : 0) || el.offsetHeight || 0;
        const h = rawH > 0 ? Math.max(1, Math.round((rawH - padY) * 100) / 100) : 0;
        if (h > 0) toPark.push({ el, h, idx: i });
      }
    }
    if (!toPark.length && !toUnpark.length && !_parkedSuperRows.length) return false;
    const scW = Math.round(sc.clientWidth || 0);
    const curSt = Number(sc.scrollTop) || 0;
    // Pure write pass for newly parked rows (0 interleaved layout reads).
    if (scW > 0 && toPark.length) {
      if (!(sc._collieRowHCache instanceof Map) || sc._collieRowHCacheW !== scW) {
        sc._collieRowHCache = new Map();
        sc._collieRowHCacheW = scW;
      }
    }
    for (let i = 0; i < toPark.length; i++) {
      const { el, h } = toPark[i];
      el.style.containIntrinsicBlockSize = h + "px";
      el.classList.add("is-layout-parked");
      if (scW > 0 && el._collieRichHydrated) el._collieRichSyncW = scW;
      if (scW > 0 && h > 0 && el._collieSig) {
        if (sc._collieRowHCache.size >= 300) sc._collieRowHCache.delete(sc._collieRowHCache.keys().next().value);
        sc._collieRowHCache.set(el._collieSig, h);
      }
    }
    if (toUnpark.length) {
      const needsMaterializeOrHydrate = toUnpark.some((el) => el._collieDeferredItem || el._collieRichHydrated === false);
      if (needsMaterializeOrHydrate) {
        unparkSuperRowBatch(sc, toUnpark);
      } else {
        for (let i = 0; i < toUnpark.length; i++) {
          const el = toUnpark[i];
          el.classList.remove("is-layout-parked");
          el.style.containIntrinsicBlockSize = "";
        }
      }
    }
    _parkedAtScrollTop = Number(sc.scrollTop) || curSt;
    return commitParkedList(sc, superThread.children, (visStart + visEnd) >> 1, keepDuringScroll, keepDuringScroll);
  }
  function scheduleUnparkSuperRows(sc, opts = null) {
    if (!_parkedSuperRows.length) {
      unbindParkedSuperScroll();
      return;
    }
    cancelParkedSuperTimer();
    const gen = ++_parkedSuperGen;
    const stepUnpark = (deadline) => {
      _parkedSuperTimer = 0;
      if (_parkedSuperGen !== gen || !_parkedSuperRows.length) {
        if (!_parkedSuperRows.length) unbindParkedSuperScroll();
        return;
      }
      if (isLayoutGliding() || ScrollController.smoothScrolling || collieScrolling || collieTouchActive) {
        _parkedSuperTimer = { id: setTimeout(() => { _parkedSuperTimer = 0; if (_parkedSuperGen === gen && _parkedSuperRows.length) queueNext(); }, 120), _isIdle: false };
        return;
      }
      if (typeof todayViewActive !== "undefined" && todayViewActive) return;
      if (intModal?.open) return;
      if (deadline && !deadline.didTimeout && typeof deadline.timeRemaining === "function" && deadline.timeRemaining() < 8) {
        queueNext();
        return;
      }
      if (sc) sc._colliePreParkPending = false;
      // Avoid merging unhydrated/switch/atBottom rows into one giant synchronous batch:
      // drain 1-3 rows/idle closest-to-viewport first while unparkSuperRowBatch keeps
      // snapToBottom/anchor pixel-locked. Only mid-thread width-changing glides settle
      // already-hydrated above-viewport rows atomically in one pass.
      if (!_parkedAboveSettled && !_parkedThemeDirty) {
        const hasUnhydrated = _parkedSuperRows.some((el) => el && el.isConnected !== false && el.classList?.contains?.("is-layout-parked") && el._collieRichHydrated === false);
        const atBottom = !!sc && !anchorWin && ScrollController.isStickyBottom() && (
          ScrollController.readingPosition?.atBottom
          || (!ScrollController.readingPosition && isCollieNearBottom(sc))
        );
        if (_parkedScrollKeep || hasUnhydrated || atBottom) _parkedAboveSettled = true;
      }
      let chunk = null;
      if (!_parkedAboveSettled && !_parkedThemeDirty && sc && typeof sc.getBoundingClientRect === "function") {
        const sr = sc.getBoundingClientRect();
        if (sr && sr.height > 0) {
          const above = [];
          const below = [];
          for (let i = 0; i < _parkedSuperRows.length; i++) {
            const el = _parkedSuperRows[i];
            if (!el || el.isConnected === false || !el.classList?.contains?.("is-layout-parked")) continue;
            const r = el.getBoundingClientRect?.();
            if (r && r.top < sr.bottom) above.push(el);
            else below.push(el);
          }
          _parkedAboveSettled = true;
          if (above.length) {
            _parkedSuperRows = below;
            chunk = above;
          }
        }
      }
      if (!chunk && _parkedSuperRows[0]?._collieDeferredItem) chunk = _parkedSuperRows.splice(0, 1);
      if (!chunk && _parkedSuperRows[0] && _parkedSuperRows[0]._collieRichHydrated === false) chunk = _parkedSuperRows.splice(0, 2);
      if (!chunk) chunk = _parkedThemeDirty ? _parkedSuperRows.splice(0, 1) : _parkedSuperRows.splice(0, 3);
      if (chunk.length) unparkSuperRowBatch(sc, chunk);
      if (_parkedSuperRows.length) {
        queueNext();
      } else {
        _parkedScrollKeep = false;
        _parkedThemeDirty = false;
        _parkedAboveSettled = false;
        _parkedHydrateFn = null;
        unbindParkedSuperScroll();
        if (typeof flushSuperJumpAfterThemeOrUnpark === "function") flushSuperJumpAfterThemeOrUnpark();
      }
    };
    const queueNext = () => {
      if (typeof requestIdleCallback === "function") {
        _parkedSuperTimer = { id: requestIdleCallback(stepUnpark, { timeout: 450 }), _isIdle: true };
      } else {
        _parkedSuperTimer = { id: setTimeout(() => stepUnpark(null), 16), _isIdle: false };
      }
    };
    const delayMs = Math.max(0, Number(opts?.delayMs) || 0);
    if (delayMs > 0) {
      _parkedSuperTimer = {
        id: setTimeout(() => {
          _parkedSuperTimer = 0;
          if (_parkedSuperGen !== gen || !_parkedSuperRows.length) return;
          queueNext();
        }, delayMs),
        _isIdle: false,
      };
    } else {
      queueNext();
    }
  }
  _themeSwitchParkFn = () => {
    if (view !== "collie") return null;
    const sc = viewScroller("collie");
    if (!sc) return null;
    // Keep offscreen rows parked across rapid theme-switch bursts without re-measuring layout.
    if (_parkedSuperRows.length > 0 && _parkedThemeDirty && _parkedSuperScroller === sc) {
      const alive = _parkedSuperRows.filter((el) => el?.isConnected && el.classList?.contains?.("is-layout-parked"));
      if (alive.length) {
        _parkedSuperRows = alive;
        cancelParkedSuperTimer();
        _parkedSuperGen++;
        return sc;
      }
      _parkedSuperRows = [];
      _parkedThemeDirty = false;
      unbindParkedSuperScroll();
    }
    if (!parkOffscreenSuperRows(sc, { minRows: 12, tightBuf: true })) return null;
    _parkedThemeDirty = true;
    return sc;
  };
  _themeSwitchUnparkFn = (sc) => { scheduleUnparkSuperRows(sc, { delayMs: 400 }); };
  function captureVisibleSuperMineEls(sc) {
    const mineEls = [];
    const superThread = sc ? $("#super-thread") : null;
    const kids = superThread?.children;
    if (!kids || !kids.length || typeof superThread.getBoundingClientRect !== "function") return mineEls;
    const scRect = sc.getBoundingClientRect?.();
    const topLim = scRect ? scRect.top - 80 : -80;
    const botLim = scRect ? scRect.bottom + 80 : innerHeight + 80;
    const maxScan = Math.min(kids.length, 60);
    for (let i = kids.length - 1; i >= kids.length - maxScan; i--) {
      const ch = kids[i];
      if (!ch?.classList?.contains?.("mine") || !ch.style) continue;
      const r = ch.getBoundingClientRect?.();
      if (!r || r.height <= 0) continue;
      if (r.bottom >= topLim && r.top <= botLim) mineEls.push(ch);
    }
    if (!mineEls.length && kids.length > maxScan) {
      let lo = 0, hi = kids.length - maxScan - 1;
      while (lo < hi) {
        const mid = (lo + hi) >> 1;
        const r = kids[mid]?.getBoundingClientRect?.();
        if (r && r.bottom < topLim) lo = mid + 1;
        else hi = mid;
      }
      for (let i = Math.max(0, lo - 4); i < Math.min(kids.length - maxScan, lo + 40); i++) {
        const ch = kids[i];
        if (!ch?.classList?.contains?.("mine") || !ch.style) continue;
        const r = ch.getBoundingClientRect?.();
        if (!r || r.height <= 0) continue;
        if (r.bottom >= topLim && r.top <= botLim) mineEls.push(ch);
        else if (r.top > botLim) break;
      }
    }
    return mineEls;
  }
  // Pre-mutation read snapshot for desktop drawer open/close: gathers sideW, gutter, scroll
  // anchor, and visible right-aligned .mine bubbles BEFORE any DOM write (0 forced reflows).
  function captureDesktopDrawerMetrics(sc = null, opts = null) {
    const sideW = currentSideW();
    const gutter = sc ? scrollerGutterW(sc) : 0;
    let lockSnap = null;
    if (sc && !opts?.skipLockSnap) {
      if (opts?.anchorEntryId && (anchorWin || !isCollieNearBottom(sc))) {
        const entrySnap = captureEntryAnchor(sc, opts.anchorEntryId, { pinScreen: true });
        if (entrySnap && entrySnap.anchorOffset >= -8) lockSnap = entrySnap;
      }
      if (!lockSnap) lockSnap = captureColliePos(sc, { pinScreen: true });
    }
    const mineEls = (sc && opts?.captureMine) ? captureVisibleSuperMineEls(sc) : [];
    return { sideW, gutter, lockSnap, mineEls };
  }
  function mainColWidthChangesForDrawer(drawerW, sideW, gutter = 0) {
    if (drawerW <= 0) return false;
    const wideNotesOpen = view === "collie" && $("#v-collie")?.classList?.contains("has-notes") && isWideNotesViewport() && (sideCollapsed || drawerLeftSlot !== "sidebar");
    const openSideW = wideNotesOpen ? SIDE_RAIL_W : sideW;
    const fullSideW = (wideNotesOpen && sidebarAutoCollapsedByNotes) ? expandedSideW() : sideW;
    const fullCanvas = Math.max(480, innerWidth - fullSideW);
    const openCanvas = Math.max(480, innerWidth - openSideW);
    const colW = currentColW();
    const openMainW = Math.max(320, openCanvas - drawerW);
    const dock = wideNotesOpen ? leftNotesDockFootprint(openMainW, colW) : 0;
    const fullT = threadMetrics(fullCanvas, colW, gutter);
    const openT = threadMetrics(Math.max(240, openMainW - dock), colW, gutter, wideNotesOpen ? NOTES_GUTTER_MIN : 20);
    return openT.effColW < fullT.effColW - 0.5;
  }
  function threadMetrics(mainW, colW, gutter = 0, minPad = 20) {
    const innerW = Math.max(240, mainW - gutter);
    const effColW = Math.min(colW, Math.max(240, innerW - minPad * 2));
    return { innerW, effColW, padLeft: (mainW - effColW) / 2 };
  }
  function composerMetrics(mainW, colW, minPad = 12) {
    const effCompW = Math.min(colW + 24, Math.max(240, mainW - minPad * 2));
    return { effCompW, padLeft: (mainW - effCompW) / 2 };
  }

