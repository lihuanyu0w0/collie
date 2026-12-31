  // ───────────────────────────── Desktop & iPad landscape docked sidebar + tablet portrait (761-1000px) GPU overlay
  let sideCollapsed = !!store.get("sideCollapsed", false);
  let sideOverlayOpen = false, lastSideOverlayMode = null, _sideGlideRAF = 0, _sideGlideFallbackTimer = 0, _sideGlideCleanup = null, _sideGlideGen = 0;
  function syncSideToggleAria(collapsed) {
    for (const tb of [$("#side-toggle-btn"), $("#side-collapse-btn"), $("#side-expand-btn")]) {
      if (!tb) continue;
      tb.setAttribute("aria-pressed", collapsed ? "true" : "false");
      tb.setAttribute("aria-expanded", collapsed ? "false" : "true");
    }
    if (typeof syncCollieHeadTasksTrigger === "function") syncCollieHeadTasksTrigger();
  }
  function isTopbarSidebarCollapsed() {
    if (narrow()) return false;
    if (isOverlaySidebarViewport()) return !sideOverlayOpen;
    return !!sideCollapsed;
  }
  function expandSidebarToWorkers(opts = {}) {
    const lg = $("#live-group");
    if (lg && !lg.open) {
      lg.open = true;
      store.set("liveGroupOpen", true);
    }
    setSideCollapsed(false);
    const sideScrollEl = $(".side-scroll");
    if (sideScrollEl) sideScrollEl.scrollTop = 0;
    else lg?.scrollIntoView?.({ block: "nearest" });
    const liveListEl = $("#live-list");
    const focusTarget = opts.fromKeyboard
      ? (liveListEl?.querySelector?.("a.item, button") || lg?.querySelector?.("summary") || liveListEl)
      : (liveListEl || lg);
    focusTarget?.focus?.({ preventScroll: true });
  }
  function setSideOverlayOpen(next, opts = {}) {
    const appEl = $("#app"), sf = $("#side-full") || $(".side .side-full");
    const ov = isOverlaySidebarViewport(), want = ov && !!next;
    if (!appEl) return;
    sideOverlayOpen = want;
    if (sf) {
      if (ov && !want && opts.restoreFocus && sf.contains?.(document.activeElement)) $("#side-expand-btn")?.focus?.({ preventScroll: true });
      const shouldInert = ov && !want;
      sf.inert = shouldInert;
      if (!shouldInert) sf.removeAttribute?.("inert");
      const setA = (k, v) => (v == null ? sf.removeAttribute?.(k) : sf.setAttribute?.(k, v));
      setA("aria-hidden", shouldInert ? "true" : null);
      setA("role", ov && want ? "dialog" : null);
      setA("aria-modal", ov && want ? "true" : null);
      setA("aria-label", ov && want ? tx("side.primaryNav", "主导航") : null);
    }
    appEl.classList.toggle("side-overlay-open", want);
    if (want && view === "collie" && (notesOpen || sidePaneOverlay) && !opts.fromNotebook && typeof _onSideOverlayOpenCloseNotebook === "function") {
      _onSideOverlayOpenCloseNotebook({ immediate: !!opts.immediate });
    }
    if (want && booted && !document.hidden) setTimeout(() => { if (booted && !document.hidden && sideOverlayOpen) loadExternal({ minIntervalMs: 12000 }); }, 0);
    if (!want && typeof closeSidePluginsPop === "function") closeSidePluginsPop();
    if (!want && typeof closeHubSwitchPop === "function") closeHubSwitchPop();
    if (ov) syncSideToggleAria(!want);
  }
  function isDockedSidebarStaleLocked(appEl) {
    if (!appEl || isOverlaySidebarViewport()) return false;
    const sf = $("#side-full") || $(".side .side-full");
    const sideEl = $(".side");
    return !!(
      sideOverlayOpen
      || appEl.classList.contains("side-overlay-open")
      || sf?.inert
      || sf?.hasAttribute?.("inert")
      || sf?.getAttribute?.("aria-hidden") === "true"
      || sf?.getAttribute?.("role") === "dialog"
      || (!_sideGlideCleanup && !_drawerGlideState && (sideEl?.classList?.contains("is-side-closing") || appEl.classList.contains("is-side-closing") || appEl.classList.contains("is-side-opening")))
    );
  }
  let _lastScrimNarrow = null;
  function syncDrawerScrimsForViewport(opts = {}) {
    const appEl = $("#app");
    if (!appEl) return;
    const isNowNarrow = narrow();
    const crossed760 = _lastScrimNarrow !== null && _lastScrimNarrow !== isNowNarrow;
    _lastScrimNarrow = isNowNarrow;
    if (crossed760) {
      for (const el of [pane, $("#worker-drawer"), $("#notes-pane")]) {
        if (el && typeof el._cancelSheetDrag === "function") el._cancelSheetDrag();
      }
    }
    const desktopMode = isDesktopDrawerViewport();
    const forceHeal = !!opts.force;
    const pairs = [
      [fileScrim, pane, "has-file", false],
      [$("#worker-scrim"), $("#worker-drawer"), "has-worker", !!activeWorkerKey],
    ];
    for (const [sc, dr, cls, isActive] of pairs) {
      const open = appEl.classList.contains(cls);
      const isClosing = !!(
        dr && (
          dr._sdHideTimer
          || dr.classList?.contains("is-closing")
          || dr.classList?.contains("is-sheet-closing")
          || (_drawerGlideState?.kind === "close" && _drawerGlideState?.drawerEl === dr)
        )
      );
      if (!open && !isActive && dr && (forceHeal || !isClosing)) {
        if (dr._sdHideTimer) {
          clearTimeout(dr._sdHideTimer);
          dr._sdHideTimer = 0;
        }
        if (!dr.hidden || dr.classList?.contains("is-dragging") || dr.classList?.contains("is-sheet-opening") || dr.classList?.contains("is-sheet-prep") || dr.classList?.contains("is-sheet-closing") || dr.style?.transform) {
          resetDrawerMotion(dr);
          dr.hidden = true;
          if ("inert" in dr) dr.inert = true;
          dr.setAttribute?.("aria-hidden", "true");
        }
      }
      if (!sc) continue;
      if (desktopMode) {
        if (!sc.hidden) sc.hidden = true;
        sc.classList?.remove("is-dragging", "is-scrim-prep", "is-scrim-opening", "is-scrim-closing", "is-scrim-hold", "is-drag-dismissing");
        clearSheetDismissMotion(sc);
        if (sc.style?.opacity) sc.style.opacity = "";
      } else if (open) {
        if (sc.hidden) sc.hidden = false;
      } else if (!dr || dr.hidden || forceHeal) {
        clearMobileSheetOpen(sc);
        clearSheetWillChange(sc);
        sc.classList?.remove("is-dragging", "is-scrim-closing", "is-scrim-hold", "is-drag-dismissing");
        clearSheetDismissMotion(sc);
        if (sc.style?.opacity) sc.style.opacity = "";
        if (!sc.hidden) sc.hidden = true;
      }
    }
    const colEl = $("#v-collie");
    const npEl = $("#notes-pane");
    const nsEl = $("#notes-scrim");
    if (npEl && !colEl?.classList?.contains("has-notes") && npEl.classList?.contains("is-hidden")) {
      if (npEl.classList?.contains("is-dragging") || npEl.classList?.contains("is-drag-dismissing") || npEl.style?.transform) {
        npEl._cancelSheetDrag?.();
        npEl.classList.remove("is-dragging", "is-drag-dismissing");
        clearSheetDismissMotion(npEl);
        npEl.style.transform = "";
      }
      if (nsEl && (nsEl.classList?.contains("is-dragging") || nsEl.classList?.contains("is-drag-dismissing") || nsEl.style?.opacity)) {
        nsEl.classList.remove("is-dragging", "is-drag-dismissing");
        clearSheetDismissMotion(nsEl);
        nsEl.style.opacity = "";
      }
    }
    const wdDr = $("#worker-drawer");
    const stalePops = wdDr?.hidden ? [$("#wd-more-menu"), $("#wd-topic-menu"), $("#mob-wk-switch-pop")] : [];
    for (const wdPop of stalePops) {
      if (wdPop && (wdPop.matches?.(":popover-open") || wdPop.classList?.contains("is-open"))) {
        try {
          releasePopoverClosePin(wdPop);
          wdPop._skipClosePin = true;
          wdPop.hidePopover?.();
        } catch {}
        finally {
          wdPop._skipClosePin = false;
          wdPop.classList?.remove("is-open");
        }
      }
    }
    if (view === "collie" && colEl && !document.hidden) {
      if ("inert" in colEl && colEl.inert) colEl.inert = false;
      if (colEl.hidden || colEl.classList?.contains("is-parked")) setCollieParked(false);
    }
  }
  function ensureDockedSidebarInteractive() {
    const appEl = $("#app");
    if (!appEl || !isDockedSidebarStaleLocked(appEl)) return;
    syncSideOverlayMode();
  }
  function syncSideOverlayMode() {
    const appEl = $("#app");
    if (!appEl) return;
    const nextOv = isOverlaySidebarViewport();
    const modeChanged = lastSideOverlayMode !== null && lastSideOverlayMode !== nextOv;
    lastSideOverlayMode = nextOv;
    if (nextOv) {
      finishSideGlide(true);
      setSideOverlayOpen(sideOverlayOpen, { immediate: true });
    } else {
      if (isDockedSidebarStaleLocked(appEl)) {
        setSideOverlayOpen(false, { immediate: true });
        if (!_sideGlideCleanup) {
          $(".side")?.classList?.remove("is-side-closing");
          appEl.classList.remove("is-side-closing", "is-side-opening");
          appEl.style?.removeProperty?.("--side-anim-w");
        }
      }
      syncSideToggleAria(sideCollapsed);
    }
    if (!narrow() && ((typeof mobDrawerOpen !== "undefined" && mobDrawerOpen) || appEl.classList.contains("mob-drawer-closing")) && typeof setMobileDrawerOpen === "function") {
      setMobileDrawerOpen(false, { immediate: true });
    }
    syncDrawerScrimsForViewport();
    if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar();
    if (view === "collie") syncNotebookVisibility({ immediate: true });
    if (modeChanged && view === "collie") {
      syncCollieTopHeight();
      if (typeof scheduleSuperCompHeightSync === "function") scheduleSuperCompHeightSync();
      reanchorCollieOnViewportChange(true);
    }
  }
  function finishSideGlide(snap = true) {
    if (_sideGlideRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(_sideGlideRAF);
      _sideGlideRAF = 0;
    }
    if (_sideGlideFallbackTimer) {
      clearTimeout(_sideGlideFallbackTimer);
      _sideGlideFallbackTimer = 0;
    }
    const fn = _sideGlideCleanup;
    _sideGlideCleanup = null;
    if (fn) fn(snap);
  }
  function setSideCollapsed(next, opts = {}) {
    const want = !!next;
    const appEl = $("#app");
    const sideEl = $(".side");
    const col = $("#v-collie");
    if (!appEl) return;
    if (isOverlaySidebarViewport() && !opts.skipPersist) {
      setSideOverlayOpen(!want, opts);
      return;
    }
    const isManualDesktopSideToggle = !opts.fromNotebook && !opts.skipPersist && !isOverlaySidebarViewport();
    const wideDrawerActive = view === "collie" && isAnyRightDrawerOpen() && isWideNotesViewport();
    const hadLeftDockedNotes = isLeftDockedNotesOpen(col) || !!(col?.classList?.contains("notes-left") && isWideNotesViewport());
    if (!opts.fromNotebook && (!want || !opts.skipPersist)) {
      sidebarAutoCollapsedByNotes = false;
    }
    const mustCloseLeftNotes = wideDrawerActive && !want && (hadLeftDockedNotes || (isManualDesktopSideToggle && notesOpen));
    if (mustCloseLeftNotes || (isManualDesktopSideToggle && wideDrawerActive && !want)) {
      setDrawerLeftSlot("sidebar");
    }
    const prevCollapsed = appEl.classList.contains("side-collapsed");
    sideCollapsed = want;
    if (!opts.skipPersist) store.set("sideCollapsed", want);
    if (!isOverlaySidebarViewport()) {
      syncSideToggleAria(want);
    }
    if (prevCollapsed === want && !opts.force) {
      if (mustCloseLeftNotes && typeof _onSideExpandCloseNotebook === "function") {
        _onSideExpandCloseNotebook({ immediate: true, skipScrollAnchor: true });
      }
      return;
    }
    if (!want && !opts.skipPersist && booted && !document.hidden) setTimeout(() => { if (booted && !document.hidden && !sideCollapsed) loadExternal({ minIntervalMs: 12000 }); }, 0);
    if (typeof closeSidePluginsPop === "function") closeSidePluginsPop();
    if (typeof closeHubSwitchPop === "function") closeHubSwitchPop();

    finishSideGlide(true);
    finishDrawerGlide(true);
    const glideGen = ++_sideGlideGen;
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const canGlide = !opts.immediate && !reduced && innerWidth > 1000 && !isOverlaySidebarViewport() && typeof requestAnimationFrame === "function" && !!sideEl;
    const measuredSideW = (canGlide && want) ? sideEl?.getBoundingClientRect?.().width : 0;
    const sideW = (typeof measuredSideW === "number" && measuredSideW > SIDE_RAIL_W + 40 && measuredSideW <= 340)
      ? measuredSideW
      : expandedSideW();
    const sc = view === "collie" ? viewScroller("collie") : null;
    const skipDrawerImmediateMeasure = !canGlide && !!opts.fromNotebook && !!opts.fromDrawer && !!opts.deferShift;
    if (isManualDesktopSideToggle && collieLayoutLock) cancelCollieLayoutLock();
    const lockSnap = !skipDrawerImmediateMeasure && sc && sc.clientHeight > 0 && !collieInitialAnchor && !activeJump
      ? ((!isManualDesktopSideToggle && collieLayoutLock?.snap) || captureColliePos(sc, { pinScreen: true, exactBottom: true }))
      : null;
    if (lockSnap && !lockSnap.atBottom) ScrollController.releaseBottomStick();
    const willHideLeftNotes = mustCloseLeftNotes && typeof _onSideExpandCloseNotebook === "function";
    const willRecallLeftNotes = isManualDesktopSideToggle && wideDrawerActive && want && typeof _canRecallLeftNotes === "function" && _canRecallLeftNotes() && typeof _onSideCollapseRecallNotebook === "function";
    const nextLeftNotesDocked = !!(want && (willRecallLeftNotes || opts.leftNotesDock));
    const rightDrawerOpen = isAnyRightDrawerOpen() && isDesktopDrawerViewport();
    const fromDrawerW = rightDrawerOpen ? (_lastDrawerW || drawerDefaultW(want ? sideW : SIDE_RAIL_W)) : 0;
    const toDrawerW = rightDrawerOpen ? (want ? fromDrawerW : unifiedDrawerW(sideW)) : 0;
    const drawerW = fromDrawerW;
    const hasNotes = view === "collie" && !drawerW && isWideNotesViewport() && !!col?.classList?.contains("has-notes");
    // Compute pre/post notes shift mathematically from known sideW / SIDE_RAIL_W (zero offsetWidth reflow).
    const prevNotesShift = hasNotes ? computeCollieShiftPx(280, want ? sideW : SIDE_RAIL_W) : 0;
    const nextNotesShift = hasNotes ? computeCollieShiftPx(280, want ? SIDE_RAIL_W : sideW) : 0;

    if (!canGlide) {
      appEl.classList.toggle("side-collapsed", want);
      document.body?.classList?.toggle("side-collapsed", want);
      if (willHideLeftNotes) {
        _onSideExpandCloseNotebook({ immediate: true, exitDx: SIDE_RAIL_W - sideW, skipScrollAnchor: true });
      } else if (willRecallLeftNotes) {
        _onSideCollapseRecallNotebook({ immediate: true, skipScrollAnchor: true });
      }
      if (pane && !pane.hidden && isDesktopDrawerViewport()) { setFileW(unifiedDrawerW()); syncFileWidenUI(); }
      if (activeWorkerKey) applyWorkerWidth();
      if (view === "collie") {
        if (skipDrawerImmediateMeasure) {
          if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
        } else {
          syncCollieTopHeight();
          if (typeof scheduleSuperCompHeightSync === "function") scheduleSuperCompHeightSync();
          if (lockSnap) {
            applyColliePos(sc, lockSnap);
            syncCollieResizeBaseline();
          }
        }
      }
      if (hasNotes) _collieShiftCur = nextNotesShift;
      if (_parkedSuperRows.length && !opts.fromNotebook) flushParkedSuperRows();
      return;
    }

    const measuredAppW = appEl?.getBoundingClientRect?.().width;
    const layoutW = (typeof measuredAppW === "number" && measuredAppW >= 320 && Math.abs(measuredAppW - innerWidth) <= 64)
      ? measuredAppW
      : innerWidth;
    const gutter = scrollerGutterW(sc);
    const colW = currentColW();
    const sideFromMainW = Math.max(320, layoutW - (want ? sideW : SIDE_RAIL_W) - fromDrawerW);
    const sideToMainW = Math.max(320, layoutW - (want ? SIDE_RAIL_W : sideW) - toDrawerW);
    const prevDock = hadLeftDockedNotes ? leftNotesDockFootprint(sideFromMainW, colW) : 0;
    const nextDock = nextLeftNotesDocked ? leftNotesDockFootprint(sideToMainW, colW) : 0;
    const sideFromAvailW = Math.max(240, sideFromMainW - prevDock);
    const sideToAvailW = Math.max(240, sideToMainW - nextDock);
    const fromTPadMin = hadLeftDockedNotes ? NOTES_GUTTER_MIN : 20;
    const toTPadMin = nextLeftNotesDocked ? NOTES_GUTTER_MIN : 20;
    const fromCPadMin = hadLeftDockedNotes ? 16 : 12;
    const toCPadMin = nextLeftNotesDocked ? 16 : 12;
    const sideColChanges = view === "collie" && !!sc && (
      Math.abs(
        threadMetrics(sideFromAvailW, colW, gutter, fromTPadMin).effColW -
        threadMetrics(sideToAvailW, colW, gutter, toTPadMin).effColW
      ) >= 0.5
    );
    if (sideColChanges) parkOffscreenSuperRows(sc);
    const stageCollieClose = want && view === "collie" && !!sc?.style && !nextLeftNotesDocked;
    const planAExpand = !want && view === "collie" && !!sc?.style;
    const todayActiveSide = typeof todayViewActive !== "undefined" && !!todayViewActive;
    const todayPaneSideEl = (view === "collie" && todayActiveSide) ? $("#today-pane") : null;
    const todaySideEls = todayPaneSideEl
      ? ((stageCollieClose || planAExpand)
        ? [todayPaneSideEl]
        : [todayPaneSideEl.querySelector?.(".td-head"), $("#td-body")])
      : [];
    const threadEls = view === "collie"
      ? [...((stageCollieClose || planAExpand) ? [sc] : [$("#super-thread"), $("#super-working")]), ...todaySideEls].filter((e) => e?.style)
      : [];
    const compEl = view === "collie" && $("#super-composer")?.style ? $("#super-composer") : null;
    const activeViewEl = $(".view:not([hidden]):not(.is-parked)") || col;
    const headPushEls = [
      activeViewEl?.querySelector?.(".d-head .d-title"),
    ].filter((e) => e?.style);
    const sideFullEl = sideEl.querySelector?.(".side-full");
    const sideRailEl = sideEl.querySelector?.(".side-rail");
    const deltaW = Math.max(0, sideW - SIDE_RAIL_W);
    const collieTopEl = stageCollieClose ? $("#v-collie > .collie-top") : null;
    const headStaged = !!(stageCollieClose && collieTopEl?.style);
    const tcEl = view === "collie" ? $("#topic-crumb") : null;
    const tcBefore = (tcEl && !tcEl.hidden && tcEl.style && typeof tcEl.getBoundingClientRect === "function") ? tcEl.getBoundingClientRect() : null;
    clearCollieShiftInline();

    let isOpening = false;
    sideEl.style.setProperty("--side-anim-w", sideW + "px");
    if (want) {
      sideEl.classList.add("is-side-closing");
      if (stageCollieClose) {
        appEl.style.setProperty("--side-anim-w", sideW + "px");
        appEl.classList.add("is-side-closing");
        if (headStaged) collieTopEl.style.marginLeft = (-deltaW) + "px";
      }
    } else {
      isOpening = true;
      appEl.classList.add("is-side-opening");
    }
    appEl.classList.toggle("side-collapsed", want);
    document.body?.classList?.toggle("side-collapsed", want);
    if (willHideLeftNotes) {
      _onSideExpandCloseNotebook({ immediate: false, exitDx: SIDE_RAIL_W - sideW, skipScrollAnchor: true });
    } else if (willRecallLeftNotes) {
      _onSideCollapseRecallNotebook({ immediate: false, skipScrollAnchor: true });
    }
    if (!want && rightDrawerOpen && Math.abs(toDrawerW - fromDrawerW) >= 1) {
      if (pane && !pane.hidden) setFileW(toDrawerW);
      if (activeWorkerKey) setWorkerW(toDrawerW);
    }

    const tcAfter = tcBefore?.width > 0 ? tcEl.getBoundingClientRect() : null;
    const tcUseCenter = !!(tcAfter?.width > 0 && hasNotes);
    const tcFrom = tcAfter?.width > 0
      ? (tcUseCenter
        ? (tcBefore.left + tcBefore.width / 2) - (tcAfter.left + tcAfter.width / 2)
        : tcBefore.left - tcAfter.left)
      : 0;
    const tcGlide = Math.abs(tcFrom) >= 0.5;
    const actsL = tcGlide ? $("#v-collie .d-head-acts")?.getBoundingClientRect?.()?.left : 0;
    const tcClipMax = tcGlide ? Math.min(actsL > 0 ? actsL - 12 : Infinity, Math.max(tcBefore.right, tcAfter.right)) : 0;
    let sideFrom = 0, sideTo = 0, chatFrom = 0, chatTo = 0, compFrom = 0, compTo = 0;
    if (want) {
      sideFrom = 0;
      sideTo = -deltaW;
      const fromM = threadMetrics(sideFromAvailW, colW, gutter, fromTPadMin);
      const toM = threadMetrics(sideToAvailW, colW, gutter, toTPadMin);
      const fromC = composerMetrics(sideFromAvailW, colW, fromCPadMin);
      const toC = composerMetrics(sideToAvailW, colW, toCPadMin);
      if (stageCollieClose) {
        chatFrom = 0;
        chatTo = (SIDE_RAIL_W + toM.padLeft + nextNotesShift) - (sideW + fromM.padLeft + prevNotesShift);
        compFrom = prevNotesShift;
        compTo = (SIDE_RAIL_W + toC.padLeft + nextNotesShift) - (sideW + fromC.padLeft);
      } else {
        chatFrom = (sideW + prevDock + fromM.padLeft + prevNotesShift) - (SIDE_RAIL_W + nextDock + toM.padLeft);
        chatTo = nextNotesShift;
        compFrom = (sideW + prevDock + fromC.padLeft + prevNotesShift) - (SIDE_RAIL_W + nextDock + toC.padLeft);
        compTo = nextNotesShift;
      }
    } else {
      sideFrom = -deltaW;
      sideTo = 0;
      const fromCenter = SIDE_RAIL_W + prevDock + sideFromAvailW / 2 + prevNotesShift;
      const toCenter = sideW + sideToAvailW / 2 + nextNotesShift;
      const expandDelta = fromCenter - toCenter;
      chatFrom = planAExpand ? expandDelta : (nextNotesShift + expandDelta);
      chatTo = planAExpand ? 0 : nextNotesShift;
      compFrom = planAExpand ? expandDelta : (nextNotesShift + expandDelta);
      compTo = planAExpand ? 0 : nextNotesShift;
    }

    const dur = 240;
    let t0 = 0;
    const formatVarTr = (v, dx) => {
      if (Math.abs(dx) < 0.005) return `translate3d(${v}, 0, 0)`;
      const sign = dx >= 0 ? "+" : "-";
      return `translate3d(calc(${v} ${sign} ${Math.abs(dx).toFixed(2)}px), 0, 0)`;
    };
    const applyFrame = (sx, cx, cpx, prog) => {
      const counterX = (-sx).toFixed(2);
      sideEl.style.transform = `translate3d(${sx.toFixed(2)}px, 0, 0)`;
      if (sideFullEl?.style) {
        sideFullEl.style.transform = `translate3d(${counterX}px, 0, 0)`;
        const fullOp = want ? Math.max(0, 1 - prog * 2.15) : Math.min(1, 0.2 + prog * 1.55);
        sideFullEl.style.opacity = fullOp.toFixed(3);
      }
      if (sideRailEl?.style) {
        sideRailEl.style.transform = `translate3d(${counterX}px, 0, 0)`;
        const railOp = want ? Math.min(1, 0.38 + prog * 1.35) : Math.max(0, 1 - prog * 2.2);
        sideRailEl.style.opacity = railOp.toFixed(3);
      }
      const headOffset = (!want || (stageCollieClose && !headStaged)) ? sx : Math.max(0, deltaW + sx);
      if (headPushEls.length) {
        const htr = `translate3d(${headOffset.toFixed(2)}px, 0, 0)`;
        for (const el of headPushEls) el.style.transform = htr;
      }
      if (tcGlide) {
        const tx = tcFrom * (1 - prog);
        tcEl.style.setProperty("--tc-glide-x", `${tx.toFixed(2)}px`);
        if (!tcUseCenter) {
          const cr = tcAfter.right + tx - tcClipMax;
          tcEl.style.clipPath = cr > 0.5 ? `inset(0 ${cr.toFixed(2)}px 0 0)` : "";
        }
      }
      if (threadEls.length) {
        const ctr = `translate3d(${cx.toFixed(2)}px, 0, 0)`;
        for (const el of threadEls) el.style.transform = ctr;
      }
      if (compEl) {
        compEl.style.transform = (planAExpand && hasNotes)
          ? formatVarTr("var(--notes-shift, 0px)", cpx)
          : `translate3d(${cpx.toFixed(2)}px, 0, 0)`;
      }
    };
    _sideGlideCleanup = () => {
      // P0-B Stage 1 (sync in final rAF): geometry handoff ONLY — zero extra layout reads or rich DOM flushes.
      sideEl.classList.remove("is-side-closing");
      sideEl.style.transform = "";
      sideEl.style.removeProperty("--side-anim-w");
      if (stageCollieClose) {
        appEl.classList.remove("is-side-closing");
        appEl.style.removeProperty("--side-anim-w");
        if (headStaged) collieTopEl.style.marginLeft = "";
      }
      if (sideFullEl?.style) { sideFullEl.style.transform = ""; sideFullEl.style.opacity = ""; }
      if (sideRailEl?.style) { sideRailEl.style.transform = ""; sideRailEl.style.opacity = ""; }
      for (const el of headPushEls) el.style.transform = "";
      if (tcGlide) { tcEl.style.removeProperty("--tc-glide-x"); tcEl.style.transform = ""; tcEl.style.clipPath = ""; }
      if (isOpening) appEl.classList.remove("is-side-opening");
      for (const el of threadEls) el.style.transform = "";
      if (compEl) compEl.style.transform = "";
      _collieShiftCur = hasNotes ? nextNotesShift : 0;
      if ((!planAExpand || sideColChanges) && view === "collie" && sc && lockSnap) {
        markProgrammaticScroll(120);
        applyColliePos(sc, lockSnap);
        syncCollieResizeBaseline();
      }
      // P0-B Stage 2 (deferred post-frame + idle, guarded by _sideGlideGen against rapid re-toggles).
      const runDeferredTail = () => {
        if (_sideGlideGen !== glideGen || _sideGlideCleanup) return;
        if (view === "collie") {
          syncCollieTopHeight();
          if (typeof syncSuperCompHeight === "function") syncSuperCompHeight();
          flushPostGlideRichSync();
          if (sc) {
            scheduleUnparkSuperRows(sc);
            updateSuperJump();
          }
          syncCollieResizeBaseline();
        } else {
          flushPostGlideRichSync();
        }
        if (pane && !pane.hidden && isDesktopDrawerViewport()) { setFileW(unifiedDrawerW()); syncFileWidenUI(); }
        if (activeWorkerKey) { applyWorkerWidth(); if (curWdMode() === "screen") fitWdTerm(); }
      };
      if (typeof requestAnimationFrame === "function") {
        requestAnimationFrame(() => {
          if (_sideGlideGen !== glideGen || _sideGlideCleanup) return;
          requestAnimationFrame(() => {
            if (_sideGlideGen !== glideGen || _sideGlideCleanup) return;
            deferIdle(runDeferredTail);
          });
        });
      } else {
        deferIdle(runDeferredTail);
      }
    };
    applyFrame(sideFrom, chatFrom, compFrom, 0);
    if ((planAExpand || stageCollieClose || nextLeftNotesDocked || sideColChanges) && sc && lockSnap) {
      markProgrammaticScroll(120);
      applyColliePos(sc, lockSnap);
    }
    let sync = true;
    const step = (now) => {
      if (sync) { finishSideGlide(true); return; }
      if (!t0) t0 = now - 16.67;
      const p = Math.min(1, Math.max(0, (now - t0) / dur));
      if (p >= 1) { finishSideGlide(true); return; }
      const e = easeOutSilk(p);
      applyFrame(
        sideFrom + (sideTo - sideFrom) * e,
        chatFrom + (chatTo - chatFrom) * e,
        compFrom + (compTo - compFrom) * e,
        e,
      );
      _sideGlideRAF = requestAnimationFrame(step);
    };
    _sideGlideRAF = requestAnimationFrame(step);
    sync = false;
    if (_sideGlideCleanup) {
      _sideGlideFallbackTimer = setTimeout(() => finishSideGlide(true), dur + 90);
    }
  }
  // Lightweight state-machine facade for right drawers (file/thread/worker),
  // notes side-card overlay, and desktop/iPad sidebar overlay/collapse transitions.
  // Backing lexical bindings stay live-synced for diagnostics and contract tests.
  function drawerShell() { return DrawerShell; }
  const DrawerShell = {
    isOverlaySidebar() { return isOverlaySidebarViewport(); },
    isDesktopViewport() { return isDesktopDrawerViewport(); },
    isGliding() { return isLayoutGliding(); },
    isAnyRightOpen() { return isAnyRightDrawerOpen(); },
    activeRightKind() {
      return activeWorkerKey ? "worker"
        : ($("#app")?.classList?.contains("has-file") ? "file" : "");
    },
    get sidebarOverlayOpen() { return sideOverlayOpen; },
    get sidebarCollapsed() { return sideCollapsed; },
    setSidebarOverlay(open, opts = {}) { setSideOverlayOpen(open, opts); },
    closeSidebarOverlay(opts = {}) { if (sideOverlayOpen) setSideOverlayOpen(false, opts); },
    setSidebarCollapsed(collapsed, opts = {}) { setSideCollapsed(collapsed, opts); },
    toggleSidebar() {
      if (isOverlaySidebarViewport()) setSideOverlayOpen(!sideOverlayOpen);
      else setSideCollapsed(!sideCollapsed);
    },
    syncSidebarMode() { syncSideOverlayMode(); },
    get notesOpen() { return notesOpen; },
    set notesOpen(v) { notesOpen = !!v; },
    get notesOverlay() { return sidePaneOverlay; },
    set notesOverlay(v) { sidePaneOverlay = v || ""; },
    isNotesOpen() { return notesOpen; },
    clearNotesOverlay({ sync = false, immediate = false, force = false } = {}) {
      if (!force && typeof isWideNotesViewport === "function" && isWideNotesViewport()) return false;
      sidePaneOverlay = "";
      if (sync && typeof syncNotebookVisibility === "function") {
        syncNotebookVisibility(immediate ? { immediate: true } : undefined);
      }
      return true;
    },
    setNotesOverlay(tab, { sync = false, immediate = false } = {}) {
      sidePaneOverlay = tab || "";
      if (sync && typeof syncNotebookVisibility === "function") {
        syncNotebookVisibility(immediate ? { immediate: true } : undefined);
      }
    },
    get workerKey() { return activeWorkerKey; },
    get workerPaneId() { return wdPaneId; },
    get workerName() { return wdWorkerName; },
    get workerMode() { return wdMode; },
    isWorkerOpen() { return !!activeWorkerKey; },
    hasLiveWorkerPane() { return !!(activeWorkerKey && wdPaneId); },
    matchesWorker({ worker = "", paneId = "", wsId = "" } = {}) {
      if (!activeWorkerKey || wdArchiveOnly) return false;
      if (worker && (activeWorkerKey === worker || wdWorkerName === worker)) return true;
      if (paneId && (activeWorkerKey === paneId || wdPaneId === paneId)) return true;
      if (wsId && wdPaneId && typeof find === "function" && !find(wdPaneId)) return true;
      return false;
    },
    setWorkerTarget({ key, worker = "", paneId = "", histId = "", archiveOnly = false, fromThread = "", title = "", note = "", mode = "" } = {}) {
      activeWorkerKey = key ?? null;
      wdWorkerName = worker;
      wdArchiveOnly = !!archiveOnly;
      wdPaneId = paneId;
      wdHistId = histId;
      wdFromThread = fromThread;
      wdTaskTitle = title;
      wdTaskNote = note;
      wdMode = mode || "chat";
      wdPeekMode = "";
      wdComposerOpen = false;
    },
    setWorkerPaneId(paneId) { wdPaneId = paneId || ""; },
    clearWorkerTarget() {
      activeWorkerKey = null;
      wdPaneId = "";
      wdWorkerName = "";
      wdHistId = "";
      wdArchiveOnly = false;
      wdFromThread = "";
      wdTaskTitle = "";
      wdTaskNote = "";
      wdMode = "chat";
      wdPeekMode = "";
      wdComposerOpen = false;
    },
    switchWorkerMode(nextM, { apply = true } = {}) {
      if (!nextM) return;
      if (prefs.devMode()) {
        wdPeekMode = "";
        wdMode = nextM;
      } else {
        wdPeekMode = nextM === "screen" ? "screen" : "";
      }
      if (apply) {
        applyWdModeUI();
        openWorkerDrawerStream();
      }
    },
    setWide(next, opts = null) { setUnifiedDrawerWide(next, opts); },
    isMainOverlayBlocked() {
      if (document.hidden) return true;
      if (view !== "collie") return false;
      const desk = isDesktopDrawerViewport();
      const dockedNotes = typeof isDockedNotesViewport === "function"
        ? isDockedNotesViewport()
        : (typeof isWideNotesViewport === "function" ? isWideNotesViewport() : true);
      return (!dockedNotes && notesOpen) || (!desk && !!(activeWorkerKey || !$("#file-view")?.hidden))
        || (typeof mobDrawerOpen !== "undefined" && !!mobDrawerOpen);
    },
    isMainObscuredForRead(allowSide = false) {
      return view !== "collie" || !!collieLayoutLock || this.isMainOverlayBlocked()
        || (typeof todayViewActive !== "undefined" && !!todayViewActive)
        || (typeof document.hasFocus === "function" && !document.hasFocus())
        || (!allowSide && !!(activeWorkerKey || !$("#file-view")?.hidden));
    },
    dismissOverlaysForJump() {
      if (!isDesktopDrawerViewport()) {
        if (activeWorkerKey && typeof closeWorkerDrawer === "function") closeWorkerDrawer({ immediate: true });
        if (($("#app")?.classList?.contains("has-file") || (!!$("#file-view") && !$("#file-view").hidden)) && typeof closeFilePane === "function") closeFilePane({ immediate: true });
      }
      const dockedNotes = typeof isDockedNotesViewport === "function" && isDockedNotesViewport();
      if (notesOpen && !dockedNotes) this.clearNotesOverlay({ sync: true });
    },
    closeRightDrawersForSwitch() {
      const appEl = $("#app");
      if (appEl?.classList?.contains("has-file") || (pane && !pane.hidden)) closeFilePane({ immediate: true, switching: true });
      if (activeWorkerKey) closeWorkerDrawer({ immediate: true, switching: true });
    },
    closeAllForRouteLeave() {
      clearDrawerReturnStack({ syncHistory: false });
      if (typeof todayViewActive !== "undefined" && todayViewActive && typeof exitTodayView === "function") {
        exitTodayView({ rerender: false, skipHash: true, immediate: true });
      }
      if (activeThreadRoot) closeThreadDrawer({ rerender: false, skipHash: true });
      if (activeWorkerKey) closeWorkerDrawer({ immediate: true });
    },
    syncBackButtons() { syncDrawerBackButtons(); },
  };
  $("#side-scrim")?.addEventListener("click", () => {
    if (typeof mobDrawerOpen !== "undefined" && mobDrawerOpen && typeof setMobileDrawerOpen === "function") {
      setMobileDrawerOpen(false, { restoreFocus: true });
    }
    DrawerShell.closeSidebarOverlay();
  });
  ($("#side-full") || $(".side .side-full"))?.addEventListener("click", (e) => {
    const link = e.target?.closest?.("a[href]");
    if (link) {
      if (sideOverlayOpen && isOverlaySidebarViewport()) DrawerShell.setSidebarOverlay(false);
      if (typeof mobDrawerOpen !== "undefined" && mobDrawerOpen) {
        const rawHref = String(link.getAttribute?.("href") || "").trim();
        const isHashRoute = rawHref.startsWith("#/")
          && !link.matches?.("a.item[data-side-worker], a.item[data-archive-only]");
        if (isHashRoute && typeof navigateFromMobileDrawer === "function") {
          e.preventDefault();
          navigateFromMobileDrawer(rawHref);
        } else if (!link.matches?.("a.item[data-side-worker], a.item[data-archive-only]") && typeof setMobileDrawerOpen === "function") {
          setMobileDrawerOpen(false, { immediate: true });
        }
      }
      return;
    }
    if (e.target?.closest?.("#nav-peers, #nav-quota")) {
      if (sideOverlayOpen && isOverlaySidebarViewport()) DrawerShell.setSidebarOverlay(false);
      // Keep mobile Dog Page mounted underneath Peers / Quota overlays (6-B).
    }
  });
  document.addEventListener("click", (e) => {
    if (!e.target?.closest?.("[data-toggle-side]")) return;
    e.preventDefault();
    if (innerWidth <= 760) {
      if (typeof mobDrawerOpen !== "undefined" && mobDrawerOpen) {
        if (location.hash !== "#/collie" && typeof navigateFromMobileDrawer === "function") {
          navigateFromMobileDrawer("#/collie");
          return;
        }
        if (typeof popTopMobileOverlay === "function") popTopMobileOverlay({ restoreFocus: true });
        else if (typeof setMobileDrawerOpen === "function") setMobileDrawerOpen(false, { restoreFocus: true });
        return;
      }
      if (location.hash !== "#/collie") location.hash = "#/collie";
      else if (view !== "collie") route();
    } else DrawerShell.toggleSidebar();
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && (sideOverlayOpen || (typeof mobDrawerOpen !== "undefined" && mobDrawerOpen)) && !e.isComposing && e.keyCode !== 229) {
      const pop = [$("#collie-head-pop"), $("#hub-switch-pop"), $("#side-plugins-pop"), $("#quota-popover"), $("#wd-more-menu"), $("#wd-topic-menu"), $("#mob-wk-switch-pop"), $("#tsb-more-menu"), $("#tc-ctx-menu"), $("#msg-more-menu")].some((el) => { try { return el?.matches?.(":popover-open") || el?.classList?.contains?.("is-open") || el?.classList?.contains?.("chp-fallback-open"); } catch { return false; } });
      if (superSearchOpen || document.querySelector("dialog[open]") || pickOpen || dirCtx || (typeof chpOpen !== "undefined" && chpOpen) || pop) return;
      e.preventDefault(); e.stopImmediatePropagation?.();
      if (typeof mobDrawerOpen !== "undefined" && mobDrawerOpen && typeof popTopMobileOverlay === "function") {
        popTopMobileOverlay({ restoreFocus: true });
        return;
      }
      if (sideOverlayOpen) DrawerShell.setSidebarOverlay(false, { restoreFocus: true });
      return;
    }
    if (e.key !== "\\" || !(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey || innerWidth <= 760 || document.querySelector("dialog[open]")) return;
    e.preventDefault();
    DrawerShell.toggleSidebar();
  }, true);
  const sideOverlayMQLs = [];
  if (typeof matchMedia === "function") {
    for (const q of ["(max-width: 1000px)", "(max-width: 760px)", DESKTOP_DRAWER_MQ, NOTES_WIDE_MQ]) {
      try {
        const mql = matchMedia(q);
        if (!mql) continue;
        sideOverlayMQLs.push(mql);
        if (typeof mql.addEventListener === "function") mql.addEventListener("change", syncSideOverlayMode);
        else if (typeof mql.addListener === "function") mql.addListener(syncSideOverlayMode);
      } catch {}
    }
  }
  let lastSideOverlayResizeW = innerWidth;
  addEventListener("resize", () => {
    if (innerWidth === lastSideOverlayResizeW) return;
    lastSideOverlayResizeW = innerWidth;
    syncSideOverlayMode();
  }, { passive: true });
  if (sideCollapsed) setSideCollapsed(true, { immediate: true, force: true, skipPersist: true });
  syncSideOverlayMode();

