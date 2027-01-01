  function openWorkerDrawer(opts = {}) {
    if (!wdDrawer) return;
    clearWdScrollRestore();
    const worker = String(opts.worker || "").trim();
    const paneHint = String(opts.paneId || "").trim();
    const histHint = String(opts.histId || "").trim();
    const archiveOnly = !!opts.archiveOnly;
    if (!worker && !paneHint && !histHint) return;
    const appEl = $("#app");
    const hadWorker = !!appEl.classList.contains("has-worker");
    const nextKey = archiveOnly && histHint ? ("h:" + histHint) : (worker || paneHint || (histHint ? "h:" + histHint : ""));
    const switchedTarget = __S.activeWorkerKey !== nextKey;
    const wantMode = opts.mode && ["chat", "screen", "log"].includes(opts.mode) ? opts.mode : "";
    const modeChanged = !!(wantMode && wantMode !== __S.wdMode);
    if (hadWorker && !switchedTarget && !wdDrawer.hidden && !modeChanged) {
      applyDrawerReturnOnOpen(opts);
      if (opts.fromThreadRoot !== undefined) __S.wdFromThread = opts.fromThreadRoot || "";
      if (opts.title !== undefined) __S.wdTaskTitle = opts.title || "";
      if (opts.note !== undefined) __S.wdTaskNote = opts.note || "";
      syncWorkerDrawerMeta();
      syncWorkerSendBtn();
      syncDrawerBackButtons();
      syncSideActive({ skipBadge: true });
      if (typeof opts.restoreScrollTop === "number") {
        scheduleWdScrollRestore(opts.restoreScrollTop);
      } else if (curWdMode() === "chat" && wdThreadEl && wdThreadEl._trackedAtBottom !== false) {
        armThreadBottomPin(wdThreadEl);
      }
      if (curWdMode() === "chat" && !__S.wdPaneId && wdThreadEl && !wdThreadEl._msgs && !wdThreadEl._awaitingLoad) {
        const curCtx = resolveWorkerContext();
        const tKey = wdTranscriptCacheKey(curCtx.transcriptTarget);
        if (curCtx.transcriptTarget?.session && tKey && wdThreadEl._failedTranscriptKey !== tKey) {
          openWorkerDrawerStream({ preserve: true });
        }
      }
      return;
    }
    const wasAnyDrawer = isAnyRightDrawerOpen();
    const closingNotesOverlay = !isWideNotesViewport() && __S.notesOpen;
    const prevOpenW = wasAnyDrawer ? (__S._drawerGlideState ? __S._drawerGlideState.targetW : __S._lastDrawerW) : 0;
    const desktopMode = isDesktopDrawerViewport();
    const sc = desktopMode && __S.view === "collie" ? viewScroller("collie") : null;
    const preM = desktopMode ? captureDesktopDrawerMetrics(sc, { skipLockSnap: hadWorker, anchorEntryId: opts.anchorEntryId || "" }) : null;
    const preSideW = preM ? preM.sideW : -1;
    const preGutter = preM ? preM.gutter : -1;
    const lockSnap = preM ? preM.lockSnap : null;
    const prevVisualShift = desktopMode ? captureCollieVisualShift(wasAnyDrawer, prevOpenW, preSideW, preGutter) : 0;
    const targetNextW = desktopMode ? unifiedDrawerW(preSideW) : (__S._lastWorkerW || __S._lastDrawerW || 480);
    if (desktopMode && !hadWorker && !wasAnyDrawer && !opts.immediate && sc && mainColWidthChangesForDrawer(targetNextW, preSideW, preGutter)) {
      parkOffscreenSuperRows(sc);
    }
    applyDrawerReturnOnOpen(opts);
    closePick();
    closeDirPick(false);
    if (__S.collieMenuOpen) closeCollieMenus();
    if (__S.pendingOpen) { __S.pendingOpen = false; renderPendingBar(); }
    if (__S.superSearchOpen) __S.closeSuperSearchFn?.(false);
    if (appEl.classList.contains("has-file") || ($("#file-view") && !$("#file-view").hidden)) closeFilePane({ immediate: true, switching: true });
    if (!desktopMode) {
      const ae = document.activeElement;
      if (ae && (!wdDrawer.contains?.(ae) || (switchedTarget && __S.wdComposerOpen && ae === wdInputEl)) && typeof ae.blur === "function") {
        ae.blur();
      }
    }
    const closingSideOverlay = !desktopMode && __S.sideOverlayOpen && isOverlaySidebarViewport();
    if (closingSideOverlay) setSideOverlayOpen(false);
    clearTimeout(wdHideTimer);
    wdHideTimer = 0;
    if (wdDrawer) wdDrawer._sdHideTimer = 0;
    const wasClosingOverlay = !desktopMode && !hadWorker && !!wdDrawer && !wdDrawer.hidden;
    if (!hadWorker) resetDrawerMotion(wdDrawer, { keepWillChange: wasClosingOverlay });
    if (switchedTarget) {
      clearTimeout(wdDrawer._deferredDrawTimer);
      wdDrawer._deferredDrawTimer = 0;
      cancelWdOpenMount();
      cancelWdTurnUnpark({ restore: true });
      if (wdThreadEl) {
        if (wdThreadEl._chunkIdleId && typeof cancelIdleCallback === "function") {
          try { cancelIdleCallback(wdThreadEl._chunkIdleId); } catch {}
          wdThreadEl._chunkIdleId = 0;
        }
        if (wdThreadEl._tailHydrateRAF && typeof cancelAnimationFrame === "function") {
          cancelAnimationFrame(wdThreadEl._tailHydrateRAF);
          wdThreadEl._tailHydrateRAF = 0;
        }
        if (wdThreadEl._tailHydrateTimer) {
          clearTimeout(wdThreadEl._tailHydrateTimer);
          wdThreadEl._tailHydrateTimer = 0;
        }
      }
      wdDrawer._onSlideSettled = null;
      wdDrawer._onPrepFrame = null;
      clearWdSwitchFade(wdThreadEl);
      stopWdStatusTimeTick();
      disarmInterrupt("worker");
      disarmInterrupt("worker-more");
      closeWdMoreMenu();
      closeWdTopicMenu();
      closeMobileWorkerSwitcher?.({ immediate: true });
      __S.wdPeekMode = "";
      resetWdModel();
    }
    const initSupW = !archiveOnly && worker ? getWorkerLookup().byName.get(worker) : null;
    const initPaneObj = !archiveOnly && paneHint ? find(paneHint) : null;
    const initPaneId = archiveOnly
      ? ""
      : initSupW?.ended
        ? (paneHint && initPaneObj && !initPaneObj.is_agent ? paneHint : "")
        : (paneHint || (worker ? paneOf(worker) || "" : ""));
    DrawerShell.setWorkerTarget({
      key: nextKey,
      worker,
      paneId: initPaneId,
      histId: histHint,
      archiveOnly,
      fromThread: opts.fromThreadRoot || "",
      title: opts.title || "",
      note: opts.note || "",
      mode: wantMode || "",
    });
    const initCtx = resolveWorkerContext();
    const nextTargetCacheKey = initCtx.livePaneId ? ("p:" + initCtx.livePaneId) : wdTranscriptCacheKey(initCtx.transcriptTarget);
    const willReuseRendered = !!(wdThreadEl && nextTargetCacheKey && wdThreadEl._renderedCacheKey === nextTargetCacheKey && wdThreadEl._sig);
    if (wdThreadEl && !willReuseRendered) {
      wdThreadEl._hasTaskBriefFold = false;
      wdThreadEl._taskBriefPreview = "";
    }
    __S.wdWasLive = !!(initCtx.liveAgent || (!initCtx.past ? initCtx.livePane : null));
    __S.wdLastLivePaneId = initCtx.livePaneId || __S.wdPaneId || "";
    if (__S.wdLastLivePaneId) markPaneSeen(__S.wdLastLivePaneId);
    __S.wdLastLiveTitle = "";
    if (wdGoneEl && !wdGoneEl.hidden) wdGoneEl.hidden = true;
    syncWorkerTodoUI(extractAgentStateTodo(initCtx.liveAgent || initCtx.livePane));
    wdComposerEl?._clearFiles?.();
    if (wdInputEl) wdInputEl.value = "";
    wdSummaryEl?.classList?.remove("is-expanded");

    if (closingNotesOverlay) {
      DrawerShell.clearNotesOverlay({ force: true, sync: true, immediate: true });
    }
    applyWorkerWidth(preSideW >= 0 ? preSideW : undefined);
    const nextW = __S._lastWorkerW || __S._lastDrawerW || 480;
    const mobileSwap = !desktopMode && ((!!opts.returnTo && opts.returnTo.kind !== "mob-drawer") || !!opts.restoring || closingNotesOverlay || wasAnyDrawer);
    const handoffScrim = (wasAnyDrawer || closingNotesOverlay) && !desktopMode;
    if (wdScrim && !handoffScrim) {
      clearMobileSheetOpen(wdScrim);
      wdScrim.classList.remove("is-dragging", "is-scrim-closing", "is-drag-dismissing");
      clearSheetDismissMotion(wdScrim);
      wdScrim.style.opacity = "";
      if (desktopMode) {
        wdScrim.hidden = true;
      } else {
        if (mobileSwap || closingSideOverlay) holdScrimImmediate(wdScrim);
        wdScrim.hidden = false;
      }
    }
    if (!desktopMode && __S.rootVHSyncTimer) syncRootVHNow();
    else if (!desktopMode && __S.rootVHSyncPending) syncRootVHNow(true);
    applyWdModeUI();
    if (curWdMode() === "chat") resetWdScreen();
    const wasHidden = !!wdDrawer.hidden;
    const parkedReopenTurns = (wasHidden && !hadWorker && !opts.immediate && desktopMode && typeof opts.restoreScrollTop !== "number")
      ? parkOffscreenWdTurnsForReopen()
      : (cancelWdTurnUnpark({ restore: true }), false);
    if (wasHidden) wdDrawer.hidden = false;
    if ("inert" in wdDrawer) wdDrawer.inert = false;
    if (!desktopMode && !hadWorker && !opts.immediate) {
      const openScrim = (handoffScrim || closingSideOverlay) ? null : wdScrim;
      if (wasHidden && !mobileSwap) {
        playMobileSheetOpen(wdDrawer, openScrim);
      } else if (!wasHidden && !mobileSwap) {
        playMobileSheetOpen(wdDrawer, openScrim, { resume: true });
      } else {
        promoteSheetWillChange(wdDrawer, "transform", 340);
        if (wdScrim) promoteSheetWillChange(wdScrim, "opacity", 340);
      }
    }
    let preStaged = "";
    const workerStageKind = (!hadWorker && !opts.immediate && desktopMode)
      ? (!wasAnyDrawer ? "open" : (nextW > prevOpenW + 1 ? "widen" : (nextW < prevOpenW - 1 ? "narrow" : "")))
      : "";
    if (workerStageKind) {
      preStaged = preStageDesktopDrawer(appEl, workerStageKind, wasAnyDrawer ? prevOpenW : 0, nextW);
    }
    wdDrawer.setAttribute("aria-hidden", "false");
    appEl.classList.add("has-worker");
    if (wdScrim && handoffScrim) {
      clearMobileSheetOpen(wdScrim);
      wdScrim.classList.remove("is-dragging");
      wdScrim.style.opacity = "";
      if (mobileSwap) holdScrimImmediate(wdScrim);
      wdScrim.hidden = false;
    }
    syncWorkerWidenUI();
    syncDrawerBackButtons();
    if (!closingNotesOverlay) {
      syncNotebookVisibility({ immediate: wasAnyDrawer || !!opts.immediate, deferShift: !hadWorker && !opts.immediate && desktopMode, sideW: preSideW, fromDrawer: true });
    }
    wdDrawer._onDesktopGlideSettled = null;
    const onWdOpenPostGlide = () => {
      const cb = wdDrawer._onDesktopGlideSettled;
      wdDrawer._onDesktopGlideSettled = null;
      if (cb) cb();
      if (_wdParkedTurns.length) scheduleUnparkWdTurns();
    };
    let glided = false;
    if (mobileSwap && !hadWorker && !opts.immediate) {
      playMobileSheetSwap(wdDrawer, opts.restoring ? "return" : "drill");
    } else if (!hadWorker && !opts.immediate && desktopMode) {
      if (!wasAnyDrawer) {
        glided = runDesktopDrawerGlide({
          kind: "open", drawerEl: wdDrawer, fromW: 0, toW: nextW, startOffset: prevVisualShift, lockSnap,
          sideW: preSideW, gutter: preGutter, onPostGlide: onWdOpenPostGlide,
        });
        if (!glided) playDrawerTransition(wdDrawer, false);
      } else {
        if (nextW > prevOpenW + 1) glided = runDesktopDrawerGlide({ kind: "widen", drawerEl: wdDrawer, fromW: prevOpenW, toW: nextW, lockSnap, sideW: preSideW, gutter: preGutter, onPostGlide: onWdOpenPostGlide });
        else if (nextW < prevOpenW - 1) glided = runDesktopDrawerGlide({ kind: "narrow", drawerEl: wdDrawer, fromW: prevOpenW, toW: nextW, lockSnap, sideW: preSideW, gutter: preGutter, onPostGlide: onWdOpenPostGlide });
        playDrawerTransition(wdDrawer, true);
      }
    }
    if (!glided && preStaged) clearPreStagedDesktopDrawer(appEl, preStaged);
    if (!glided && !hadWorker && __S._parkedSuperRows.length) scheduleUnparkSuperRows(sc);
    if (!glided && parkedReopenTurns && _wdParkedTurns.length) scheduleUnparkWdTurns();
    if (!hadWorker && desktopMode && lockSnap && __S.view === "collie") {
      beginCollieLayoutLock(lockSnap, { trackTransition: false, duration: 240, skipInitialApply: glided });
    }
    syncWorkerDrawerMeta({ skipThreadRedraw: true });
    syncWorkerSendBtn();
    if (innerWidth > 760) syncSideActive({ skipBadge: true });
    if (typeof opts.restoreScrollTop !== "number" && wdThreadEl) {
      wdThreadEl._trackedAtBottom = true;
    }
    const deferFrame0Mount = !hadWorker && !opts.immediate && desktopMode && glided;
    if (deferFrame0Mount) wdDrawer._openingFrame0 = true;
    try {
      openWorkerDrawerStream({ preserve: hadWorker && switchedTarget });
    } finally {
      if (deferFrame0Mount) wdDrawer._openingFrame0 = false;
    }
    if (typeof opts.restoreScrollTop === "number") {
      scheduleWdScrollRestore(opts.restoreScrollTop);
    }
  }
  function closeWorkerDrawer(opts = {}) {
    if (!wdDrawer) return;
    const appEl = $("#app");
    const hadWorker = appEl.classList.contains("has-worker");
    const wasOpen = !!__S.activeWorkerKey || !wdDrawer.hidden;
    const switching = !!opts.switching;
    const desktopMode = isDesktopDrawerViewport();
    const dismissAll = !!opts.dismissAll;
    if (!opts.immediate && !switching && !__S.activeWorkerKey && !hadWorker && !wdDrawer.hidden && (wdDrawer.classList?.contains("is-closing") || wdDrawer.classList?.contains("is-sheet-closing"))) {
      return;
    }
    if (!switching && !opts.immediate && !dismissAll && !opts.skipReturnPop && __S.activeWorkerKey && __S.drawerReturnStack.length > 0) {
      if (popDrawerReturnStack()) return;
    }
    if (!switching && (dismissAll || opts.immediate)) {
      if (dismissAll) DrawerShell.clearNotesOverlay();
      clearDrawerReturnStack({ syncHistory: dismissAll });
    }
    const sc = desktopMode && wasOpen && !switching && __S.view === "collie" ? viewScroller("collie") : null;
    const closingW = __S._lastWorkerW || __S._lastDrawerW || 480;
    const preM = desktopMode && !switching && hadWorker ? captureDesktopDrawerMetrics(sc, { captureMine: true }) : null;
    const preSideW = preM ? preM.sideW : -1;
    const preGutter = preM ? preM.gutter : -1;
    const lockSnap = preM ? preM.lockSnap : (sc ? (__S.collieLayoutLock?.snap || captureColliePos(sc)) : null);
    const startOffset = desktopMode && !switching && hadWorker ? captureCollieVisualShift(true, closingW, preSideW, preGutter) : 0;
    if (switching || opts.immediate) finishDrawerGlide(true);
    const dragMotion = wdDrawer._pendingDismissMotion || null;
    wdDrawer._pendingDismissMotion = null;
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const wasPreppingOffscreen = !desktopMode && !!wdDrawer.classList?.contains("is-sheet-prep");
    const desktopCloseAnim = !opts.immediate && !switching && !reduced && hadWorker && desktopMode && !wdDrawer.hidden;
    const overlayCloseAnim = !opts.immediate && !switching && !reduced && !desktopMode && wasOpen && !wdDrawer.hidden && !wasPreppingOffscreen;
    if (desktopCloseAnim && sc && mainColWidthChangesForDrawer(closingW, preSideW, preGutter)) {
      parkOffscreenSuperRows(sc);
    }
    wdDrawer._onDesktopGlideSettled = null;

    stopWdStatusTimeTick();
    disarmInterrupt("worker");
    disarmInterrupt("worker-more");
    __S.closeTermLinkMenu?.();
    closeWdMoreMenu({ immediate: true });
    closeWdTopicMenu({ immediate: true });
    closeMobileWorkerSwitcher?.({ immediate: true });
    if (wdModelEl) wdModelEl._key = "";
    __S.wdPeekMode = "";
    const ae = document.activeElement;
    if (ae && wdDrawer.contains?.(ae) && typeof ae.blur === "function") ae.blur();
    clearTimeout(wdDrawer._deferredDrawTimer);
    wdDrawer._deferredDrawTimer = 0;
    cancelWdOpenMount();
    cancelWdTurnUnpark({ restore: true });
    wdDrawer._onSlideSettled = null;
    wdDrawer._onPrepFrame = null;
    wdDrawer._slideSettleAt = 0;
    cancelWdPrewarm();
    clearTimeout(wdThreadEl?._chunkTimer);
    if (wdThreadEl) {
      if (wdThreadEl._chunkIdleId && typeof cancelIdleCallback === "function") {
        try { cancelIdleCallback(wdThreadEl._chunkIdleId); } catch {}
        wdThreadEl._chunkIdleId = 0;
      }
      if (wdThreadEl._tailHydrateRAF && typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(wdThreadEl._tailHydrateRAF);
        wdThreadEl._tailHydrateRAF = 0;
      }
      if (wdThreadEl._tailHydrateTimer) {
        clearTimeout(wdThreadEl._tailHydrateTimer);
        wdThreadEl._tailHydrateTimer = 0;
      }
      stopTlLiveTicker(wdThreadEl);
      cancelThreadStreamPacer(wdThreadEl, { keepMeta: true });
      stopStreamBottomFollow(wdThreadEl);
      cancelThreadScrollPin(wdThreadEl);
      clearEarlierLoadTimers(wdThreadEl);
      wdThreadEl._pendingReconnectAnchor = null;
      wdThreadEl._chunkTimer = 0;
      wdThreadEl._chunking = false;
      wdThreadEl._backfilling = false;
      wdThreadEl._startBackfill = null;
      wdThreadEl._fillViewportTail = null;
      wdThreadEl._chunkState = null;
    wdThreadEl._needsPostPrepHydrate = false;
      wdThreadEl._tailCacheKey = "";
      wdThreadEl._tailRawSig = "";
      clearWdContentReveal(wdThreadEl);
      clearWdSkelVeil(wdThreadEl);
      clearWdSwitchFade(wdThreadEl);
      wdThreadEl._wdTouchActive = false;
      clearTimeout(wdThreadEl._wdTouchTimer);
      wdThreadEl._wdTouchTimer = 0;
      wdThreadEl._awaitingLoad = false;
      wdThreadEl.classList?.remove("is-content-reveal", "is-switching-load", "is-worker-swap");
    }
    if (wdLogEl) wdLogEl._lastText = "";
    wdSeq++;
    const prevWdPane = __S.wdPaneId || __S.wdLastLivePaneId;
    const prevStillLive = !!(prevWdPane && find(prevWdPane));
    __S.wdWasLive = false;
    __S.wdLastLiveTitle = "";
    __S.wdLastLivePaneId = "";
    if (!desktopCloseAnim && !overlayCloseAnim) {
      clearWdLive(prevWdPane, { keepCache: prevStillLive });
    } else if (!prevStillLive) {
      clearWdLive(prevWdPane, { keepPeekNote: true });
    } else {
      __S.wdLastLive = null;
      wdPendingLive = null;
    }
    if (!desktopCloseAnim && !overlayCloseAnim && wdGoneEl) wdGoneEl.hidden = true;
    closeWorkerDrawerStream();
    clearWdScrollRestore();
    const closingPaneId = __S.wdPaneId || __S.wdLastLivePaneId;
    if (closingPaneId) markPaneSeen(closingPaneId);
    DrawerShell.clearWorkerTarget();
    if (!desktopCloseAnim && !overlayCloseAnim) {
      syncWorkerTodoUI(null);
    } else {
      setWdTodoOpen(false);
    }
    if (desktopCloseAnim) {
      resetDrawerMotion(wdDrawer);
      wdDrawer.style.setProperty("--drawer-close-w", closingW + "px");
      wdDrawer.classList.add("is-closing");
      if (appEl.classList.contains("drawer-wide")) wdDrawer.classList.add("is-closing-wide");
    } else if (overlayCloseAnim) {
      resetDrawerMotion(wdDrawer, { keepWillChange: true });
      wdDrawer.classList.add("is-sheet-closing");
      promoteSheetWillChange(wdDrawer, "transform", 0);
    } else {
      resetDrawerMotion(wdDrawer);
    }
    if (wdScrim) {
      clearMobileSheetOpen(wdScrim);
      wdScrim.classList.remove("is-dragging", "is-scrim-closing", "is-drag-dismissing");
      clearSheetDismissMotion(wdScrim);
      wdScrim.style.opacity = "";
      if (overlayCloseAnim) {
        wdScrim.classList.add("is-scrim-closing");
        promoteSheetWillChange(wdScrim, "opacity", 0);
      } else clearSheetWillChange(wdScrim);
      if (desktopMode) wdScrim.hidden = true;
    }
    appEl.classList.remove("has-worker");
    if (!switching) syncAppDrawerClasses();
    syncWorkerWidenUI();
    if (!switching) syncDrawerBackButtons();
    if (!switching) ensureDockedSidebarInteractive();
    if (!switching && __S.sideRenderedOnce) renderSide();
    else syncSideActive({ skipBadge: true });
    if (!switching) syncNotebookVisibility({ immediate: !!opts.immediate, deferShift: desktopCloseAnim, fromDrawerClose: desktopCloseAnim, fromDrawer: true, sideW: preSideW });
    wdDrawer.setAttribute("aria-hidden", "true");
    syncQuotaContext();
    clearTimeout(wdHideTimer);
    wdHideTimer = 0;
    if (wdDrawer) wdDrawer._sdHideTimer = 0;
    const hideNow = () => {
      wdHideTimer = 0;
      if (wdDrawer) wdDrawer._sdHideTimer = 0;
      if (__S.activeWorkerKey || appEl.classList.contains("has-worker")) return;
      resetDrawerMotion(wdDrawer);
      if (!__S.activeWorkerKey) {
        clearWdLive("", { keepCache: true });
        syncWorkerTodoUI(null);
        resetWdModel(true);
        if (wdViewerEl) wdViewerEl.dataset.mode = "chat";
        resetWdScreen();
      }
      if (wdGoneEl) wdGoneEl.hidden = true;
      if (wdErrBanner) wdErrBanner.hidden = true;
      wdDrawer.hidden = true;
      if ("inert" in wdDrawer) wdDrawer.inert = true;
      if (wdScrim) {
        wdScrim.classList.remove("is-dragging", "is-scrim-prep", "is-scrim-opening", "is-scrim-closing", "is-scrim-hold", "is-drag-dismissing");
        clearSheetDismissMotion(wdScrim);
        clearSheetWillChange(wdScrim);
        wdScrim.style.opacity = "";
        wdScrim.hidden = true;
      }
      if (!desktopMode && !switching) {
        reconcileMobileViewportAfterReturn();
        flushPendingUnreadAnchor();
      }
    };
    let glided = false;
    if (opts.immediate || switching || reduced) {
      hideNow();
    } else if (desktopCloseAnim) {
      const targetShift = __S.view === "collie" && $("#v-collie")?.classList?.contains("has-notes") && isWideNotesViewport()
        ? computeCollieShiftPx(280, resolvedPostSideW(preSideW)) : 0;
      glided = runDesktopDrawerGlide({
        kind: "close", drawerEl: wdDrawer, fromW: closingW, toW: 0, startOffset, targetShift, lockSnap,
        sideW: preSideW, gutter: preGutter, mineEls: preM?.mineEls || [],
        onDone: hideNow,
      });
      if (!glided) wdHideTimer = playDesktopDrawerClose(wdDrawer, hideNow);
    } else if (overlayCloseAnim) {
      wdHideTimer = playOverlaySheetClose(wdDrawer, wdScrim, hideNow, dragMotion);
    } else {
      hideNow();
    }
    if (!desktopMode && !switching) {
      if (isKbFlipActive()) clearKbFlip({ flushVH: true });
      reconcileMobileViewportAfterReturn();
    }
    if (desktopMode && lockSnap && __S.view === "collie") {
      beginCollieLayoutLock(lockSnap, { trackTransition: false, duration: 240, skipInitialApply: glided });
    }
  }

  if (wdDrawer) {
    if (wdThreadEl && typeof wdThreadEl.addEventListener === "function") {
      const clearWdTouch = () => {
        clearTimeout(wdThreadEl._wdTouchTimer);
        wdThreadEl._wdTouchTimer = 0;
        wdThreadEl._wdTouchActive = false;
      };
      wdThreadEl.addEventListener("touchstart", () => {
        wdThreadEl._wdTouchActive = true;
        clearTimeout(wdThreadEl._wdTouchTimer);
        wdThreadEl._wdTouchTimer = setTimeout(clearWdTouch, 4000);
      }, { passive: true });
      wdThreadEl.addEventListener("touchend", clearWdTouch, { passive: true });
      wdThreadEl.addEventListener("touchcancel", clearWdTouch, { passive: true });
    }
    wdCloseBtn?.addEventListener("click", () => closeWorkerDrawer({ dismissAll: true }));
    wdScrim?.addEventListener("click", () => closeWorkerDrawer({ dismissAll: true }));
    wdTitleWrapEl?.addEventListener("click", (e) => {
      if (!wdTitleWrapEl.classList?.contains?.("is-switchable")) return;
      if (e.target?.closest?.("a")) return;
      e.preventDefault();
      e.stopPropagation();
      toggleMobileWorkerSwitcher?.({
        mode: "drawer",
        triggerEl: wdSwitchPillEl || wdTitleWrapEl,
        focusFirst: e.detail === 0,
      });
    });
    wdSwitchPillEl?.addEventListener("keydown", (e) => {
      if (e.key !== "ArrowDown") return;
      if (!wdTitleWrapEl?.classList?.contains?.("is-switchable")) return;
      e.preventDefault();
      toggleMobileWorkerSwitcher?.({ mode: "drawer", triggerEl: wdSwitchPillEl, focusFirst: true });
    });
    bindDrawerSheetDrag(
      wdDrawer,
      wdScrim,
      [$("#wd-handle"), wdDrawer.querySelector(".wd-head")],
      () => !!__S.activeWorkerKey,
      () => {
        DrawerShell.clearNotesOverlay();
        closeWorkerDrawer({ dismissAll: true });
      },
      {
        scrollAreas: [wdThreadEl, wdLogEl],
        canPullContent: () => {
          const domMode = wdViewerEl?.dataset?.mode || "";
          const mode = domMode || curWdMode();
          if (mode === "screen" || curWdMode() === "screen") return false;
          if (mode === "log") return true;
          if (mode !== "chat" || !wdThreadEl) return false;
          // In chat mode, never steal scroll-to-top from earlier-history loading (only pull-dismiss once all earlier history is loaded).
          return !wdThreadEl._awaitingLoad && !wdThreadEl._loadingEarlier && earlierCursor(wdThreadEl) <= 0;
        },
      },
    );
    if (wdTodoSheetEl) {
      bindDrawerSheetDrag(
        wdTodoSheetEl,
        null,
        [],
        () => !!wdDockWrapEl?.classList?.contains?.("is-todo-open"),
        () => setWdTodoOpen(false),
        {
          scrollAreas: [$("#wd-todo-list")],
          isSheetMode: () => true,
          handleClickCloses: false,
          slideOutOnDismiss: true,
          stopTouchPropagation: true,
          thresholdRatio: 0.24,
          thresholdMin: 56,
          thresholdMax: 84,
        },
      );
    }
    const toggleWorkerDrawerWiden = (triggerEl, ev) => {
      if (!isDesktopDrawerViewport() || !__S.activeWorkerKey) return;
      if (ev?.detail > 0 && typeof triggerEl?.blur === "function") triggerEl.blur();
      const midW = (__S._drawerGlideState?.drawerEl === wdDrawer && __S._drawerGlideState?.curW > 0) ? __S._drawerGlideState.curW : 0;
      finishDrawerGlide(true);
      const prevW = midW || __S._lastWorkerW || __S._lastDrawerW || drawerDefaultW();
      const resizeSnap = captureDrawerResizeSnapshot(wdDrawer);
      const lockSnap = resizeSnap.lockSnap;
      const appEl = $("#app");
      setUnifiedDrawerWide(!__S.drawerWide, { fromToggle: true });
      const targetW = unifiedDrawerW(resizeSnap.sideW);
      const stageKind = targetW > prevW + 1 ? "widen" : (targetW < prevW - 1 ? "narrow" : "");
      const preStaged = stageKind ? preStageDesktopDrawer(appEl, stageKind, prevW, targetW) : "";
      applyWorkerWidth(resizeSnap.sideW);
      const nextW = __S._lastWorkerW || __S._lastDrawerW || drawerDefaultW(resizeSnap.sideW);
      let glided = false;
      if (nextW > prevW + 1) glided = runDesktopDrawerGlide({ kind: "widen", drawerEl: wdDrawer, fromW: prevW, toW: nextW, lockSnap, resizeSnap });
      else if (nextW < prevW - 1) glided = runDesktopDrawerGlide({ kind: "narrow", drawerEl: wdDrawer, fromW: prevW, toW: nextW, lockSnap, resizeSnap });
      if (!glided && preStaged) clearPreStagedDesktopDrawer(appEl, preStaged);
      if (!glided && __S._parkedSuperRows.length) scheduleUnparkSuperRows(viewScroller("collie"));
      if (curWdMode() === "screen" && !isLayoutGliding()) requestAnimationFrame(() => fitWdTerm());
      if (lockSnap && __S.view === "collie") beginCollieLayoutLock(lockSnap, { trackTransition: false, duration: 300, skipInitialApply: glided });
    };
    const openLinkedWorkerThread = (rootId) => {
      if (!rootId) return;
      if (__S.view === "collie") {
        const info = computeReplyThreads(allKnownEntries());
        const linkedTh = resolveThread(info, rootId, rootId);
        const latestAnchor = linkedTh?.latest?.id || "";
        if (!isDesktopDrawerViewport()) {
          trimDrawerReturnToKind("notes");
          closeWorkerDrawer({ immediate: true });
        }
        openThreadDrawer(rootId, "", latestAnchor, { defaultBottom: true });
        return;
      }
      openThreadFromAnywhere(rootId, "");
    };
    wdWidenBtn?.addEventListener("click", (e) => toggleWorkerDrawerWiden(wdWidenBtn, e));
    wdPopoutBtn?.addEventListener("click", (e) => {
      if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
      closeWorkerDrawer({ immediate: true });
    });
    const toggleWdSummary = () => {
      const exp = wdSummaryEl?.classList?.toggle("is-expanded");
      wdSummaryTextEl?.setAttribute("aria-expanded", exp ? "true" : "false");
    };
    wdSummaryTextEl?.addEventListener("click", toggleWdSummary);
    wdSummaryTextEl?.addEventListener("keydown", (e) => {
      if (e.key === "Enter" || e.key === " ") { e.preventDefault(); toggleWdSummary(); }
    });
    wdModeSegEl?.addEventListener("click", (e) => {
      const b = e.target.closest("button[data-wd-mode]");
      if (!b || !__S.activeWorkerKey) return;
      const nextM = b.dataset.wdMode;
      if (!nextM || nextM === curWdMode()) return;
      DrawerShell.switchWorkerMode(nextM);
    });
    wdThreadBtn?.addEventListener("click", () => openLinkedWorkerThread(wdThreadBtn.dataset.wdThread || ""));
    if (wdTopicBtn && wdTopicMenu) {
      wdTopicBtn.addEventListener("click", () => {
        if (wdTopicMode === "direct" && wdTopicDirectRoot) {
          openLinkedWorkerThread(wdTopicDirectRoot);
          return;
        }
        if (wdTopicMode !== "menu") return;
        pinPopoverForClose(wdTopicMenu);
        if (typeof wdTopicMenu.showPopover === "function") return;
        const willOpen = !wdTopicMenu.classList.contains("is-open");
        wdTopicMenu.classList.toggle("is-open", willOpen);
        wdTopicBtn.setAttribute("aria-expanded", willOpen ? "true" : "false");
        if (willOpen) { releasePopoverClosePin(wdTopicMenu); positionWdTopicMenuFallback(); }
        else { pinPopoverForClose(wdTopicMenu); clearWdTopicInlinePos(); }
      });
      wdTopicBtn.addEventListener("keydown", (e) => {
        if (e.key !== "ArrowDown" || wdTopicMode !== "menu") return;
        e.preventDefault();
        if (!isWdTopicMenuOpen()) {
          if (typeof wdTopicMenu.showPopover === "function") {
            try { wdTopicMenu.showPopover(); } catch {}
          } else {
            wdTopicMenu.classList.add("is-open");
            wdTopicBtn.setAttribute("aria-expanded", "true");
            releasePopoverClosePin(wdTopicMenu);
            positionWdTopicMenuFallback();
          }
        }
        wdTopicList?.querySelector?.(".wd-topic-item[data-wd-thread-root]")?.focus?.({ preventScroll: true });
      });
      wdTopicMenu.addEventListener("toggle", (ev) => {
        const isOpen = ev.newState === "open";
        if (wdTopicMode === "menu") wdTopicBtn.setAttribute("aria-expanded", isOpen ? "true" : "false");
        if (isOpen) {
          releasePopoverClosePin(wdTopicMenu);
          positionWdTopicMenuFallback();
        } else {
          if (wdDrawer.hidden || !__S.activeWorkerKey) releasePopoverClosePin(wdTopicMenu);
          else pinPopoverForClose(wdTopicMenu);
          wdTopicClosedAt = performance.now();
          clearWdTopicInlinePos();
        }
      });
      wdTopicMenu.addEventListener("keydown", (e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          closeWdTopicMenu();
          wdTopicBtn?.focus?.({ preventScroll: true });
          return;
        }
        if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) return;
        const items = [...(wdTopicList?.querySelectorAll?.(".wd-topic-item[data-wd-thread-root]") || [])].filter((el) => !el.disabled);
        if (!items.length) return;
        const cur = items.indexOf(document.activeElement);
        const next = e.key === "Home" ? 0
          : e.key === "End" ? items.length - 1
          : cur < 0 ? (e.key === "ArrowUp" ? items.length - 1 : 0)
          : (cur + (e.key === "ArrowUp" ? -1 : 1) + items.length) % items.length;
        e.preventDefault();
        items[next]?.focus?.({ preventScroll: true });
      });
      wdTopicList?.addEventListener("click", (e) => {
        const btn = e.target?.closest?.(".wd-topic-item[data-wd-thread-root]");
        if (!btn) return;
        const rootId = btn.dataset.wdThreadRoot || "";
        closeWdTopicMenu();
        openLinkedWorkerThread(rootId);
      });
      document.addEventListener("pointerdown", (e) => {
        if (typeof wdTopicMenu.showPopover === "function" || !isWdTopicMenuOpen()) return;
        const t = e.target;
        if (t && (wdTopicMenu.contains?.(t) || wdTopicBtn.contains?.(t))) return;
        closeWdTopicMenu();
      }, true);
    }
    wdInterruptBtn?.addEventListener("click", () => {
      if (!__S.wdPaneId) return;
      triggerArmedInterrupt("worker", wdInterruptBtn, __S.wdPaneId, () => {
        sendToTargetPane(__S.wdPaneId, "keys", { keys: ["ctrl+c"] });
      });
    });
    wdStopBtn?.addEventListener("click", () => {
      const tgt = wdCloseTarget();
      if (tgt) void closeLiveSession(tgt);
    });
    if (wdMoreBtn && wdMoreMenu) {
      wdMoreBtn.addEventListener("click", () => {
        pinPopoverForClose(wdMoreMenu);
        if (typeof wdMoreMenu.showPopover === "function") return;
        const willOpen = !wdMoreMenu.classList.contains("is-open");
        wdMoreMenu.classList.toggle("is-open", willOpen);
        wdMoreBtn.setAttribute("aria-expanded", willOpen ? "true" : "false");
        if (willOpen) { releasePopoverClosePin(wdMoreMenu); positionWdMoreMenuFallback(); }
        else { pinPopoverForClose(wdMoreMenu); clearWdMoreInlinePos(); disarmInterrupt("worker-more"); }
      });
      wdMoreMenu.addEventListener("toggle", (ev) => {
        const isOpen = ev.newState === "open";
        wdMoreBtn.setAttribute("aria-expanded", isOpen ? "true" : "false");
        if (isOpen) {
          releasePopoverClosePin(wdMoreMenu);
          positionWdMoreMenuFallback();
        } else {
          if (wdDrawer.hidden || !__S.activeWorkerKey) releasePopoverClosePin(wdMoreMenu);
          else pinPopoverForClose(wdMoreMenu);
          wdMoreClosedAt = performance.now();
          clearWdMoreInlinePos();
          disarmInterrupt("worker-more");
        }
      });
      wdMpCwd?.addEventListener("click", async () => {
        const cwd = wdMpCwd.dataset.cwd || wdMoreState.rawCwd || "";
        closeWdMoreMenu();
        if (!cwd) return;
        try {
          await copyText(cwd);
          toast(tx("worker.moreCwdCopied", "已复制工作目录"));
        } catch {
          toast(tx("worker.moreCwdCopyFail", "复制工作目录失败"), "attn");
        }
      });
      wdMpScreen?.addEventListener("click", () => {
        closeWdMoreMenu();
        if (!__S.activeWorkerKey || !__S.wdPaneId || isWdShell()) return;
        DrawerShell.switchWorkerMode(curWdMode() === "screen" ? "chat" : "screen");
      });
      wdMpLog?.addEventListener("click", () => {
        closeWdMoreMenu();
        if (!__S.activeWorkerKey || !__S.wdPaneId || !prefs.devMode()) return;
        DrawerShell.switchWorkerMode(curWdMode() === "log" ? "chat" : "log");
      });
      wdMpWiden?.addEventListener("click", (e) => {
        closeWdMoreMenu();
        toggleWorkerDrawerWiden(wdMpWiden, e);
      });
      wdMpPopout?.addEventListener("click", (e) => {
        closeWdMoreMenu({ immediate: true });
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
        closeWorkerDrawer({ immediate: true });
      });
      wdMpInterrupt?.addEventListener("click", () => {
        if (!__S.wdPaneId) return;
        triggerArmedInterrupt("worker-more", wdMpInterrupt, __S.wdPaneId, () => {
          sendToTargetPane(__S.wdPaneId, "keys", { keys: ["ctrl+c"] });
          closeWdMoreMenu();
        }, { replaceText: true, labelEl: wdMpInterruptLabel });
      });
      wdMpStop?.addEventListener("click", () => {
        const tgt = wdCloseTarget();
        closeWdMoreMenu();
        if (tgt) void closeLiveSession(tgt);
      });
    }
    wdTodoTriggerEl?.addEventListener("click", (e) => {
      e.stopPropagation();
      const isOpen = !!wdDockWrapEl?.classList?.contains?.("is-todo-open");
      setWdTodoOpen(!isOpen);
    });
    document.addEventListener("pointerdown", (e) => {
      if (!wdDockWrapEl?.classList?.contains?.("is-todo-open")) return;
      const tgt = e.target?.nodeType === 1 ? e.target : e.target?.parentElement;
      if (tgt?.closest?.("#wd-todo-sheet, #wd-todo-trigger")) return;
      setWdTodoOpen(false);
    }, true);
    wdDrawer?.addEventListener("paste", (e) => {
      if (!__S.activeWorkerKey || !__S.wdPaneId || wdDrawer.hidden || __S.wdComposerOpen) return;
      const ae = document.activeElement;
      if (ae && (ae.tagName === "INPUT" || ae.tagName === "TEXTAREA" || ae.isContentEditable)) return;
      const dt = e.clipboardData;
      const rawFiles = collectTransferFiles(dt);
      const html = dt?.getData?.("text/html") || "";
      const plain = dt?.getData?.("text/plain") || "";
      const htmlImgs = extractHtmlDataImages(html);
      const hasImgPaste = rawFiles.length > 0 || (!plain.trim() && (htmlImgs.length > 0 || /<img\b[^>]*\bsrc\s*=/i.test(html)));
      if (!hasImgPaste) return;
      __S.wdComposerOpen = true;
      syncWorkerComposerUI();
      syncWorkerSendBtn();
      wdInputEl?.focus?.({ preventScroll: true });
      wdComposerEl?._handlePaste?.(e);
    });
    wdInterjectBtn?.addEventListener("click", () => {
      if (!__S.wdPaneId) return;
      setWdTodoOpen(false);
      const wasAtBottom = wdThreadEl && nearBottom(wdThreadEl);
      __S.wdComposerOpen = true;
      syncWorkerComposerUI();
      syncWorkerSendBtn();
      if (wasAtBottom && wdThreadEl && typeof requestAnimationFrame === "function") {
        requestAnimationFrame(() => { if (wdThreadEl) wdThreadEl.scrollTop = wdThreadEl.scrollHeight; });
      }
      wdInputEl?.focus({ preventScroll: true });
    });
    wdCollapseBtn?.addEventListener("click", () => {
      __S.wdComposerOpen = false;
      syncWorkerComposerUI();
    });
    wdKbdToggleBtn?.addEventListener("click", () => {
      const on = wdKeysEl?.classList.toggle("open");
      wdKbdToggleBtn.classList.toggle("on", !!on);
      wdKbdToggleBtn.setAttribute("aria-pressed", on ? "true" : "false");
    });
    wdKeysEl?.addEventListener("mousedown", (e) => e.preventDefault());
    wdKeysEl?.addEventListener("click", (e) => {
      const b = e.target.closest("button");
      if (!b || !__S.wdPaneId) return;
      if (b.dataset.k) sendToTargetPane(__S.wdPaneId, "keys", { keys: [b.dataset.k] });
      else if (b.dataset.t) sendToTargetPane(__S.wdPaneId, "text", { text: b.dataset.t });
    });
    wdLiveEl?.addEventListener("mousedown", (e) => { if (e.target.closest(".ask button")) e.preventDefault(); });
    wdLiveEl?.addEventListener("keydown", (e) => {
      if (e.key === "Enter" && (e.isComposing || e.keyCode === 229) && e.target?.closest?.(".ask-freeform-input")) {
        e.preventDefault();
      }
    });
    wdLiveEl?.addEventListener("submit", (e) => {
      const form = e.target?.closest?.(".ask-freeform");
      if (!form || !__S.wdPaneId) return;
      e.preventDefault();
      submitAskFreeform(form, __S.wdPaneId, wdLiveEl);
    });
    wdLiveEl?.addEventListener("click", (e) => {
      const b = e.target.closest("button");
      if (!b || !__S.wdPaneId) return;
      if (b.hasAttribute("data-raw")) { wdShowRaw = !wdShowRaw; if (__S.wdLastLive) drawWdLive(__S.wdLastLive); return; }
      const ask = b.closest(".ask");
      if (ask?.dataset.busy) return;
      let p;
      if (b.dataset.choice != null) {
        const c = __S.wdLastLive?.approval?.choices?.[+b.dataset.choice];
        if (!c) return;
        if (c.keys?.length) p = sendToTargetPane(__S.wdPaneId, "keys", { keys: c.keys });
        else if (c.text) p = sendToTargetPane(__S.wdPaneId, "text", { text: c.text });
        else p = sendToTargetPane(__S.wdPaneId, "keys", { keys: ["enter"] });
      } else if (b.dataset.k) {
        p = sendToTargetPane(__S.wdPaneId, "keys", { keys: [b.dataset.k] });
      } else return;
      if (ask) {
        ask.dataset.busy = "1";
        ask.style.opacity = ".5";
        Promise.resolve(p).finally(() => setTimeout(() => { if (wdLiveEl) wdLiveEl._html = ""; }, 600));
      }
    });
    wdLogEl?.addEventListener("scroll", () => {
      if (curWdMode() !== "log" || !wdJumpBtn) return;
      wdJumpBtn.hidden = wdLogEl.scrollHeight - wdLogEl.scrollTop - wdLogEl.clientHeight < 40;
    }, { passive: true });
    wdThreadEl?.addEventListener("scroll", () => {
      if (!wdThreadEl || wdDrawer.hidden || isWdSheetPrepping()) return;
      wdThreadEl._trackedAtBottom = (wdThreadEl.scrollHeight - wdThreadEl.scrollTop - wdThreadEl.clientHeight) < 80;
    }, { passive: true });
    let wdHoverPrefetchTimer = 0;
    let wdHoverPrefetchEl = null;
    document.addEventListener("pointerdown", (e) => {
      if ((__S.view !== "collie" && !e.target?.closest?.(".side")) || (e.pointerType !== "touch" && e.button !== 0)) return;
      if (wdHoverPrefetchTimer) { clearTimeout(wdHoverPrefetchTimer); wdHoverPrefetchTimer = 0; wdHoverPrefetchEl = null; }
      prefetchWdFromTarget(e.target);
    }, { passive: true });
    document.addEventListener("pointerover", (e) => {
      if (e.pointerType !== "mouse") return;
      if (__S.view !== "collie" && !e.target?.closest?.(".side")) return;
      const link = e.target?.closest?.(WD_PREFETCH_SEL);
      if (!link || link === wdHoverPrefetchEl) return;
      if (wdHoverPrefetchTimer) clearTimeout(wdHoverPrefetchTimer);
      wdHoverPrefetchEl = link;
      wdHoverPrefetchTimer = setTimeout(() => {
        wdHoverPrefetchTimer = 0;
        const el = wdHoverPrefetchEl;
        wdHoverPrefetchEl = null;
        if (el && el.isConnected !== false) prefetchWdFromTarget(el);
      }, 70);
    }, { passive: true });
    document.addEventListener("pointerout", (e) => {
      if (!wdHoverPrefetchEl) return;
      if (e.target?.closest?.(WD_PREFETCH_SEL) === wdHoverPrefetchEl && !wdHoverPrefetchEl.contains?.(e.relatedTarget)) {
        clearTimeout(wdHoverPrefetchTimer);
        wdHoverPrefetchTimer = 0;
        wdHoverPrefetchEl = null;
      }
    }, { passive: true });
    wdJumpBtn?.addEventListener("click", () => {
      if (curWdMode() === "screen") {
        if (__S.wdTerm?.scrollToBottom) __S.wdTerm.scrollToBottom();
        else if (wdScreenEl) wdScreenEl.scrollTop = wdScreenEl.scrollHeight;
        wdJumpBtn.hidden = true;
        if (wdPendingScreen) { const p = wdPendingScreen; wdPendingScreen = null; drawWdScreen(p); }
      } else if (wdLogEl) {
        wdLogEl.scrollTop = wdLogEl.scrollHeight;
        wdJumpBtn.hidden = true;
      }
    });
    if (wdComposerEl && wdInputEl) {
      wdComposerCtrl = bindComposer(wdComposerEl, wdInputEl, async (text) => {
        if (!__S.wdPaneId) return;
        await sendMessageToPane(__S.wdPaneId, text);
      }, () => (__S.wdPaneId || "").includes("@") ? __S.wdPaneId.slice(__S.wdPaneId.lastIndexOf("@") + 1) : "", {
        sendBtn: wdSendBtn,
        syncSendBtn: syncWorkerSendBtn,
        trim: true,
      });
    }
    wdGripEl?.addEventListener("pointerdown", (e) => {
      if (!isDesktopDrawerViewport()) return;
      e.preventDefault();
      finishDrawerGlide(true);
      const grip = e.currentTarget;
      grip.setPointerCapture(e.pointerId);
      document.body.classList.add("dragging");
      const sc = __S.view === "collie" ? viewScroller("collie") : null;
      const dragSnap = sc ? captureColliePos(sc) : null;
      const max = workerMax();
      const startX = e.clientX;
      let moved = false;
      const move = (ev) => {
        if (!moved && Math.abs(ev.clientX - startX) < 2) return;
        moved = true;
        const nextW = Math.max(360, Math.min(Math.round(innerWidth - ev.clientX), max));
        if (nextW === __S._lastWorkerW) return;
        setWorkerW(nextW);
        if (dragSnap && sc && __S.view === "collie") applyColliePos(sc, dragSnap);
      };
      let ended = false;
      const up = () => {
        if (ended) return;
        ended = true;
        grip.removeEventListener("pointermove", move);
        grip.removeEventListener("pointerup", up);
        grip.removeEventListener("pointercancel", up);
        grip.removeEventListener("lostpointercapture", up);
        document.body.classList.remove("dragging");
        if (moved) {
          const finalW = __S._lastWorkerW || drawerDefaultW();
          if (finalW >= drawerGripWideCut()) {
            setUnifiedDrawerWide(true);
          } else {
            setUnifiedDrawerWide(false);
            store.set("drawerW", finalW);
          }
          syncWorkerWidenUI();
        }
        if (curWdMode() === "screen") requestAnimationFrame(() => fitWdTerm());
        if (dragSnap && sc && __S.view === "collie") applyColliePos(sc, dragSnap);
      };
      grip.addEventListener("pointermove", move);
      grip.addEventListener("pointerup", up, { once: true });
      grip.addEventListener("pointercancel", up, { once: true });
      grip.addEventListener("lostpointercapture", up, { once: true });
    });
    document.addEventListener("keydown", (e) => {
      if (e.key !== "Escape" || e.defaultPrevented || !__S.activeWorkerKey || wdDrawer.hidden) return;
      if (e.isComposing || e.keyCode === 229) return;
      if (__S.superSearchOpen || document.querySelector("dialog[open]") || __S.pickOpen || __S.dirCtx) return;
      if (isMobileWorkerSwitcherOpen?.()) {
        e.preventDefault();
        closeMobileWorkerSwitcher?.({ restoreFocus: true });
        return;
      }
      if (isWdTopicMenuOpen()) {
        e.preventDefault();
        closeWdTopicMenu();
        wdTopicBtn?.focus?.({ preventScroll: true });
        return;
      }
      if (isWdMoreOpen()) {
        e.preventDefault();
        closeWdMoreMenu();
        return;
      }
      if (performance.now() - wdMoreClosedAt < 80 || performance.now() - wdTopicClosedAt < 80 || performance.now() - (mobWkPopClosedAt?.() || 0) < 80) return;
      e.preventDefault();
      if (wdDockWrapEl?.classList?.contains?.("is-todo-open")) {
        const returnFocus = wdTodoSheetEl?.contains?.(document.activeElement);
        setWdTodoOpen(false);
        if (returnFocus) wdTodoTriggerEl?.focus?.({ preventScroll: true });
        return;
      }
      if (__S.wdComposerOpen && document.activeElement === wdInputEl && !String(wdInputEl?.value || "").trim()) {
        __S.wdComposerOpen = false;
        syncWorkerComposerUI();
        return;
      }
      closeWorkerDrawer({ dismissAll: true });
    });
  }

