  var flushSuperJumpAfterThemeOrUnpark = null;
  $("#super-thread")._loadMore = () => canLoadOlder() && loadOlder();
  {
    const box = $("#super-thread");
    const sc = box?.parentElement;
    let collieResizeW = sc?.clientWidth || 0;
    let collieResizeH = sc?.clientHeight || 0;
    let collieResizeTop = typeof sc?.getBoundingClientRect === "function" ? sc.getBoundingClientRect().top : 0;
    let collieResizeGraceUntil = 0;
    let collieResizeAnchorTimer = 0;
    let collieResizeRestoreRAF = 0;

    const rememberUserPosition = () => {
      collieResizeAnchorTimer = 0;
      if (view !== "collie" || !sc || sc.clientHeight <= 0 || sc.scrollTop < 0 || (typeof todayViewActive !== "undefined" && todayViewActive)) return;
      if (ScrollController.readingPosition && !collieScrolling) return;
      ScrollController.rememberReadingPosition(sc);
    };
    onCollieUserScrollSettled = () => {
      const now = performance.now();
      if (typeof scheduleScrollParkedUnpark === "function") scheduleScrollParkedUnpark(sc);
      if (now < ScrollController.progUntil || now < collieResizeGraceUntil) return;
      if (collieResizeAnchorTimer) clearTimeout(collieResizeAnchorTimer);
      rememberUserPosition();
    };

    const isTopicStageAnimating = (el) => !!(el?.classList && (
      el.classList.contains("is-tf-prep") || el.classList.contains("is-tf-enter") || el.classList.contains("is-tf-exit") || el.classList.contains("is-tf-swap") || el.classList.contains("is-tf-pending")
      || (typeof isMobNavAnimating === "function" && isMobNavAnimating(el))
    ));
    const restoreObservedGeometry = (viewportChanged, pinScreen = false) => {
      if (view !== "collie" || !sc || sc.clientHeight <= 0 || sc.scrollTop < 0 || (typeof todayViewActive !== "undefined" && todayViewActive)) return false;
      if (isLayoutGliding() || isKbFlipActive() || _inRenderSuper || _collieStreamAnchorDepth > 0) return false;
      if (collieInitialAnchor || activeJump || collieLayoutLock || ScrollController.smoothScrolling || sc._foldRevealDriving) return false;
      if (!viewportChanged && isTopicStageAnimating(box)) return false;
      if (collieScrolling || collieTouchActive || (!viewportChanged && (vvTransitioning || olderBusy || newerBusy || isSuperRowFlipActive()))) return false;

      const restore = ScrollController.activeRestore();
      const focus = viewportChanged && !restore && getActiveInlineFocus();
      if (focus && focus.scroller === sc) {
        ensureInlineCardVisible(sc, focus.entryId, { instant: true });
        ScrollController.rememberReadingPosition(sc);
        updateSuperJump();
        return true;
      }

      const atBottom = viewportChanged
        ? !anchorWin && ScrollController.isStickyBottom() && !isCollieAutoScrollLocked(box)
        : ScrollController.canFollowContentBottom();
      const reading = ScrollController.readingPosition;
      const snap = restore || (atBottom ? { atBottom: true } : reading?.anchorId ? reading : null);
      const prevTop = sc.scrollTop;
      if (snap) {
        if (!viewportChanged && !restore && snap.atBottom) {
          const overflow = findOverflowProtectedScrollTop(sc, box, null, null, { checkLastCollie: true });
          if (overflow) {
            ScrollController.releaseBottomStick({ cancelRAF: true });
            if (!overflow.stayPut) ScrollController.writeTop(sc, overflow.wantTop, { markMs: 120 });
            ScrollController.rememberReadingPosition(sc);
            updateSuperJump();
            return Math.abs(sc.scrollTop - prevTop) > 0.5;
          }
        }
        ScrollController.restoreGeometry(sc, pinScreen && !restore && !snap.atBottom ? { ...snap, pinScreen: true } : snap);
      } else if (viewportChanged || (!collieResizeAnchorTimer && !collieScrolling && !collieTouchActive && !ScrollController.readingPosition)) {
        ScrollController.rememberReadingPosition(sc);
      }
      const moved = Math.abs(sc.scrollTop - prevTop) > 0.5;
      if (viewportChanged || moved) updateSuperJump();
      if (!viewportChanged && moved && snap?.atBottom) {
        captureViewScroll("collie", null, navCur);
        maybeScheduleReadAtBottom();
      }
      return moved;
    };

    const reconcileCollieGeometry = (forceWidth = false) => {
      if (!sc || view !== "collie" || (typeof todayViewActive !== "undefined" && todayViewActive) || isLayoutGliding() || isKbFlipActive()) return false;
      const w = sc.clientWidth, h = sc.clientHeight;
      if (w <= 0 || h <= 0) return false;
      const initializing = !collieResizeW && !collieResizeH;
      const widthChanged = w !== collieResizeW;
      const heightChanged = h !== collieResizeH;
      if (!forceWidth && !initializing && !widthChanged && !heightChanged
        && (_inRenderSuper || _collieStreamAnchorDepth > 0 || collieScrolling || collieTouchActive || ScrollController.smoothScrolling || isTopicStageAnimating(box))) {
        return false;
      }
      const top = sc.getBoundingClientRect?.().top ?? collieResizeTop;
      const topShifted = Math.abs(top - collieResizeTop) > 0.5;
      const viewportChanged = forceWidth || widthChanged || heightChanged || topShifted;
      collieResizeW = w;
      collieResizeH = h;
      collieResizeTop = top;
      if (widthChanged && sc._collieRowHCache instanceof Map) sc._collieRowHCache.clear();

      if ((initializing || (pendingUnreadAnchorOnVisible && !isMainOverlayBlocked()))
        && !unreadAnchorApplied && chatEntries().length && !activeThreadRoot && !activeJump) {
        renderSuper({ unreadAnchor: true });
        return true;
      }
      if (viewportChanged) collieResizeGraceUntil = performance.now() + 120;
      const restored = restoreObservedGeometry(viewportChanged, topShifted);
      if (!initializing && (forceWidth || widthChanged) && typeof requestAnimationFrame === "function") {
        if (collieResizeRestoreRAF) cancelAnimationFrame(collieResizeRestoreRAF);
        collieResizeRestoreRAF = ScrollController.scheduleFrame(() => {
          collieResizeRestoreRAF = 0;
          // Use the latest anchor if a render or another observer ran in the meantime.
          restoreObservedGeometry(true);
        });
      }
      return restored;
    };
    reanchorCollieOnViewportChange = reconcileCollieGeometry;
    syncCollieResizeBaseline = () => {
      if (!sc || sc.clientHeight <= 0 || view !== "collie" || (typeof todayViewActive !== "undefined" && todayViewActive)) return;
      if (collieResizeRestoreRAF) {
        cancelAnimationFrame(collieResizeRestoreRAF);
        collieResizeRestoreRAF = 0;
      }
      collieResizeW = sc.clientWidth;
      collieResizeH = sc.clientHeight;
      collieResizeTop = sc.getBoundingClientRect?.().top ?? collieResizeTop;
      ScrollController.rememberReadingPosition(sc);
    };
    compensateCollieAsyncAnchor = (targetEl = null) => {
      if (targetEl && targetEl !== box && targetEl !== sc && !box?.contains?.(targetEl) && !targetEl.closest?.("#super-thread")) return false;
      return reconcileCollieGeometry();
    };

    box?.addEventListener("load", (e) => {
      if (e.target?.tagName !== "IMG") return;
      const p = e.target.parentElement?.dataset?.img;
      const inMultiGal = !!e.target.closest?.(".file-gallery:not(.is-1), .md-gallery:not(.is-1), .mine-media:not(.is-single)");
      const wasPendingAr = !!e.target.parentElement?.hasAttribute?.("data-ar-pending");
      const inFixedGrid = inMultiGal && !wasPendingAr;
      if (p && e.target.naturalWidth > 0 && e.target.naturalHeight > 0) {
        const w = e.target.naturalWidth, h = e.target.naturalHeight;
        const isNew = !thumbDims.has(p);
        if (isNew) {
          thumbDims.set(p, { w, h });
          invalidateMdCacheForImage(p);
        }
        const stampDims = () => {
          for (const el of document.querySelectorAll(".thumb[data-img] img")) {
            if (el.parentElement?.dataset?.img === p
              && !el.closest?.(".file-gallery:not(.is-1), .md-gallery:not(.is-1)")) {
              syncThumbAspect(el, w, h);
            }
          }
          if (isNew || wasPendingAr) relayoutJustifiedGalleriesForImage(p, e.target);
        };
        if (isNew || wasPendingAr || !e.target.getAttribute?.("width")) {
          if (inFixedGrid || collieInitialAnchor || activeJump) stampDims();
          else withCollieStreamScrollAnchor(box, stampDims);
        }
      }
      if (collieInitialAnchor) applyInitialAnchor();
      else if (!inFixedGrid) reconcileCollieGeometry();
    }, true);
    box?.addEventListener("error", (e) => {
      if (e.target?.tagName !== "IMG") return;
      if (collieInitialAnchor) applyInitialAnchor();
      else reconcileCollieGeometry();
    }, true);

    if (sc && typeof ResizeObserver === "function") {
      const scheduleReconcileCollie = rafThrottle(() => {
        if (view === "collie" && !isLayoutGliding() && !isKbFlipActive()) reconcileCollieGeometry();
      });
      const observer = new ResizeObserver((entries) => {
        if (view !== "collie" || isLayoutGliding() || isKbFlipActive()) return;
        const scResized = !Array.isArray(entries) || entries.some((e) => e?.target === sc);
        if (!scResized && (_inRenderSuper || _collieStreamAnchorDepth > 0 || collieScrolling || collieTouchActive
          || ScrollController.smoothScrolling || sc._foldRevealDriving || isSuperRowFlipActive() || isTopicStageAnimating(box)
          || olderBusy || newerBusy || vvTransitioning)) {
          return;
        }
        if (vvTransitioning) { scheduleReconcileCollie(); return; }
        reconcileCollieGeometry();
      });
      observer.observe(sc);
      observer.observe(box);
      const working = $("#super-working");
      if (working) observer.observe(working);
    } else {
      addEventListener("resize", () => reconcileCollieGeometry(), { passive: true });
    }
    const clearCollieAuto = (markHydrate, clearKb) => {
      if (view !== "collie") return;
      cancelOlderTrimTimer();
      olderCommitChainLatch = false;
      if (markHydrate && hydratedFromCache && !liveSuperSynced) collieUserGestureSinceHydrate = true;
      abortJumpOnUserScroll();
      collieResizeGraceUntil = 0;
      if (collieResizeRestoreRAF) { cancelAnimationFrame(collieResizeRestoreRAF); collieResizeRestoreRAF = 0; }
      if (clearKb && isKbFlipActive()) clearKbFlip({ flushVH: true });
    };
    sc?.addEventListener("wheel", (e) => {
      if (view !== "collie") return;
      collieTouchMomentum = false;
      if (e.deltaY < 0) ScrollController.releaseBottomStick();
      clearCollieAuto(true, true);
    }, { passive: true });
    let touchStartY = 0;
    let kbDismissTouch = null;
    sc?.addEventListener("touchstart", (e) => {
      collieTouchActive = true;
      collieTouchMomentum = true;
      const t0 = e.touches?.[0];
      touchStartY = t0?.clientY || 0;
      const superInp = $("#super-input");
      kbDismissTouch = (narrow() && e.touches?.length === 1 && superInp && document.activeElement === superInp)
        ? { x: t0?.clientX || 0, y: t0?.clientY || 0, moved: false }
        : null;
      clearCollieAuto(false, true);
    }, { passive: true });
    sc?.addEventListener("touchmove", (e) => {
      const t0 = e.touches?.[0];
      const y = t0?.clientY || 0;
      if (touchStartY && y > touchStartY + 6) ScrollController.releaseBottomStick();
      if (kbDismissTouch && !kbDismissTouch.moved && t0) {
        const dy = Math.abs(y - kbDismissTouch.y);
        const dx = Math.abs((t0.clientX || 0) - kbDismissTouch.x);
        if (dy >= 14 && dy > dx) {
          kbDismissTouch.moved = true;
          const superInp = $("#super-input");
          const sel = window.getSelection?.();
          if (narrow() && superInp && document.activeElement === superInp && (!sel || sel.isCollapsed)) {
            superInp.blur?.();
          }
        }
      }
      clearCollieAuto(true, false);
    }, { passive: true });
    const hasActiveAutoScroll = () => !!(
      activeJump || ScrollController.smoothScrolling || ScrollController.revealActive
      || skippedUnreadReturn?.returning || jumpReturnOrigin?.returning
    );
    sc?.addEventListener("pointerdown", () => {
      if (hasActiveAutoScroll()) clearCollieAuto(false, false);
    }, { passive: true });
    sc?.addEventListener("touchend", () => {
      kbDismissTouch = null;
      collieTouchActive = false;
      if (!collieScrolling && (!sc || sc.scrollTop >= 0)) collieTouchMomentum = false;
      onCollieUserScrollSettled();
      if (pendingOlderCommit && !collieScrolling) {
        flushPendingOlderBatch();
      }
      if (!collieScrolling && deferredScrollMask && view === "collie") {
        const pending = deferredScrollMask;
        deferredScrollMask = 0;
        scheduleLiveUpdates(pending);
      }
    }, { passive: true });
    sc?.addEventListener("touchcancel", () => {
      kbDismissTouch = null;
      collieTouchActive = false;
      if (!sc || sc.scrollTop >= 0) collieTouchMomentum = false;
      if (pendingOlderCommit && !collieScrolling) flushPendingOlderBatch();
      if (!collieScrolling && deferredScrollMask && view === "collie") {
        const pending = deferredScrollMask;
        deferredScrollMask = 0;
        scheduleLiveUpdates(pending);
      }
    }, { passive: true });
    sc?.addEventListener("click", (ev) => {
      if (!narrow() || view !== "collie" || ev.defaultPrevented) return;
      const superInp = $("#super-input");
      if (!superInp || document.activeElement !== superInp) return;
      const sel = window.getSelection?.();
      if (sel && !sel.isCollapsed) return;
      if (ev.target?.closest?.('a, button, input, textarea, select, label, summary, details, [role="button"], [contenteditable], [data-re], [data-toggle-inline], [data-open-file], [data-open-thread], [data-goto], .thumb, .att-video-card, video, audio')) return;
      superInp.blur?.();
    });
    let superJumpScrollRAF = 0;
    let superJumpScrollSawUser = false;
    let superJumpDeferredSettle = false;
    const isThemeOrUnparkBusy = () => !!(
      document.documentElement?.classList?.contains?.("is-theme-switching")
      || (typeof isUnparkingSuperRows === "function" && isUnparkingSuperRows())
    );
    const scheduleSuperJumpSettle = () => {
      if (!superJumpDeferredSettle || view !== "collie" || !sc || isThemeOrUnparkBusy()) return;
      if (superJumpScrollRAF) return;
      const settle = () => {
        superJumpScrollRAF = 0;
        if (view !== "collie" || !sc) { superJumpDeferredSettle = false; return; }
        if (isThemeOrUnparkBusy()) return;
        superJumpDeferredSettle = false;
        const st = sc.scrollTop;
        const ch = sc.clientHeight;
        const sh = sc.scrollHeight;
        updateSuperJump({ dist: sh - st - ch });
      };
      if (typeof requestAnimationFrame === "function") {
        let ranSync = false;
        const id = requestAnimationFrame(() => { ranSync = true; settle(); });
        if (!ranSync) superJumpScrollRAF = id;
      } else settle();
    };
    flushSuperJumpAfterThemeOrUnpark = scheduleSuperJumpSettle;
    const prefetchEdgePx = (maxRange) => Math.min(
      Math.max(480, Math.round(sc.clientHeight * 1.1)),
      Math.max(40, Math.floor(maxRange * 0.45)),
    );
    const maybePrefetchOlder = (opts = null) => {
      if (view !== "collie" || activeJump || !sc || performance.now() < programmaticScrollUntil) return;
      const st = typeof opts?.st === "number" ? opts.st : sc.scrollTop;
      if (st < 0) return;
      if (activeThreadRoot) {
        if (typeof maybeAutoLoadTopicPage === "function") {
          maybeAutoLoadTopicPage({ direction: "before", st, sh: opts?.sh, ch: opts?.ch });
        }
        return;
      }
      if (pendingOlderCommit) return;
      if (olderBusy) {
        if (!olderShowRow && !olderBgFetch && !collieTouchActive && !(collieTouchMomentum && collieScrolling) && st <= 60) {
          showOlderRowIfAtTop(true);
        }
        return;
      }
      if (!canLoadOlder()) return;
      const sh = typeof opts?.sh === "number" ? opts.sh : sc.scrollHeight;
      const ch = typeof opts?.ch === "number" ? opts.ch : sc.clientHeight;
      const maxRange = sh - ch;
      const edgePx = prefetchEdgePx(maxRange);
      if (olderCommitChainLatch) {
        if (opts?.fromUserScroll && maxRange > 100 && st >= edgePx && Math.abs(st - olderCommitTop) > 16) {
          olderCommitChainLatch = false;
        }
        return;
      }
      if (maxRange > 100 && st < edgePx) loadOlder();
    };
    const maybePrefetchNewer = (opts = null) => {
      if (view !== "collie" || activeJump || !sc || performance.now() < programmaticScrollUntil) return;
      if (activeThreadRoot) {
        if (typeof maybeAutoLoadTopicPage === "function") {
          maybeAutoLoadTopicPage({ direction: "after", st: opts?.st, sh: opts?.sh, ch: opts?.ch });
        }
        return;
      }
      if (!anchorWin) return;
      const sh = typeof opts?.sh === "number" ? opts.sh : sc.scrollHeight;
      const ch = typeof opts?.ch === "number" ? opts.ch : sc.clientHeight;
      const st = typeof opts?.st === "number" ? opts.st : sc.scrollTop;
      const maxRange = sh - ch;
      const dist = Math.max(0, maxRange - st);
      if (newerBusy) {
        if (!newerShowRow && dist <= 60) showNewerRowIfAtBottom(true);
        return;
      }
      if (!canLoadNewer()) return;
      if (maxRange > 100 && dist < prefetchEdgePx(maxRange)) loadNewer();
    };
    sc?.addEventListener("scroll", () => {
      if (view !== "collie" || (typeof todayViewActive !== "undefined" && todayViewActive)) return;
      if (isThemeOrUnparkBusy()) {
        superJumpDeferredSettle = true;
        return;
      }
      const isProg = ScrollController.consumeProgrammatic(sc);
      const lockActive = isCollieAutoScrollLocked(box);
      const curST = sc.scrollTop;
      const curCW = sc.clientWidth;
      const curCH = sc.clientHeight;
      const curSH = sc.scrollHeight;
      const distNow = curSH - curST - curCH;
      const nearBottom = !isProg && !anchorWin && (curCH <= 0 || distNow <= AT_BOTTOM_PX);
      if (!isProg) {
        collieResizeGraceUntil = 0;
        ScrollController.readingPosition = null;
        abortJumpOnUserScroll();
        if (nearBottom && !lockActive) ScrollController.setBottomStick(true);
        else ScrollController.releaseBottomStick();
        if (collieDeferredNewCount > 0 && !anchorWin) {
          if (distNow <= 4 || (nearBottom && !lockActive)) clearCollieDeferredNew();
        }
        if (noteCollieUserScroll(sc, { checkedProg: true })) superJumpScrollSawUser = true;
      }
      const now = performance.now();
      if (isProg || now < programmaticScrollUntil) {
        collieLastST = curST;
      } else {
        if (curST < collieLastST - 2) collieScrollDir = -1;
        else if (curST > collieLastST + 2) collieScrollDir = 1;
        collieLastST = curST;
      }
      if (!isProg && curCW === collieResizeW && curCH === collieResizeH) {
        if (collieResizeAnchorTimer) clearTimeout(collieResizeAnchorTimer);
        if (nearBottom) rememberUserPosition();
        else collieResizeAnchorTimer = setTimeout(rememberUserPosition, 60);
      }
      if (superJumpScrollRAF) return;
      if ((isProg || now < collieResizeGraceUntil) && collieStickBottom && $("#super-jump")?.hidden && !superJumpScrollSawUser) return;
      if ((isProg || now < programmaticScrollUntil) && !superJumpScrollSawUser) {
        updateSuperJump({ dist: distNow });
        return;
      }
      const run = () => {
        const sawUser = superJumpScrollSawUser;
        superJumpScrollSawUser = false;
        superJumpScrollRAF = 0;
        if (isThemeOrUnparkBusy()) {
          if (sawUser) superJumpScrollSawUser = true;
          superJumpDeferredSettle = true;
          return;
        }
        superJumpDeferredSettle = false;
        // Single read phase for this rAF frame before any DOM writes (updateSuperJump etc.).
        const st = sc.scrollTop;
        const ch = sc.clientHeight;
        const sh = sc.scrollHeight;
        const distNow = sh - st - ch;
        const nowRun = performance.now();
        if (sawUser && skippedUnreadReturn && !skippedUnreadReturn.returning && !anchorWin
          && nowRun >= programmaticScrollUntil
          && hasReachedSkippedUnreadAnchor(sc, $("#super-thread"))) {
          skippedUnreadReturn = null;
        }
        if (sawUser && jumpReturnOrigin && !jumpReturnOrigin.returning
          && nowRun >= programmaticScrollUntil) {
          const sameWin = !anchorWin === !jumpReturnOrigin.fromAnchorWin;
          if ((!anchorWin && distNow <= 42) || (sameWin && Math.abs(st - jumpReturnOrigin.scrollTop) <= 84)) {
            jumpReturnOrigin = null;
          }
        }
        if (sawUser && nowRun >= programmaticScrollUntil) {
          noteUserActive();
          if (_hasAnyTopicUnread) scheduleTopicReadSync({ fromUserScroll: true });
          maybeScheduleReadAtBottom({ fromUserAction: true, allowVisibleTail: collieScrollDir >= 0, dist: distNow, skipJump: true });
          scheduleScrollReadCheck(260);
          maybePrefetchOlder({ fromUserScroll: true, st, ch, sh });
          maybePrefetchNewer({ st, ch, sh });
          if (!anchorWin && older.length) {
            if (ch > 0 && distNow > AT_BOTTOM_PX) cancelOlderTrimTimer();
            else if ("onscrollend" in window) cancelOlderTrimTimer();
            else scheduleOlderTrimAtBottom(sc, 450);
          }
        }
        // Write phase: update floating jump button using pre-read dist (zero post-write layout reads).
        updateSuperJump({ dist: distNow });
      };
      if (typeof requestAnimationFrame === "function") {
        let ranSync = false;
        const id = requestAnimationFrame(() => { ranSync = true; run(); });
        if (!ranSync) superJumpScrollRAF = id;
      } else run();
    }, { passive: true });
    if ("onscrollend" in window) {
      sc?.addEventListener("scrollend", () => {
        if (view !== "collie" || (typeof todayViewActive !== "undefined" && todayViewActive)) return;
        if (collieScrolling) {
          if (collieScrollEndTimer) clearTimeout(collieScrollEndTimer);
          collieScrollEndTimer = setTimeout(() => {
            collieScrollEndTimer = 0;
            endCollieUserScroll(false);
          }, 80);
        }
        if (performance.now() >= programmaticScrollUntil && performance.now() >= collieResizeGraceUntil) {
          scheduleScrollReadCheck(120);
          if (!collieScrolling) {
            onCollieUserScrollSettled();
            flushDeferredTopicReadSync();
          }
        }
        if (!anchorWin && older.length && !activeJump && !collieLayoutLock && isCollieNearBottom(sc)) {
          scheduleOlderTrimAtBottom(sc, 320);
        }
        maybePrefetchOlder();
        maybePrefetchNewer();
      }, { passive: true });
    }
    const onScrollKey = (e) => {
      if (view !== "collie" || (typeof todayViewActive !== "undefined" && todayViewActive) || e.defaultPrevented) return;
      if (!["ArrowUp", "ArrowDown", "PageUp", "PageDown", "Home", "End", " "].includes(e.key)) return;
      const tag = e.target?.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || e.target?.isContentEditable || isMainOverlayBlocked()) return;
      if (e.key === "ArrowUp" || e.key === "PageUp" || e.key === "Home") ScrollController.releaseBottomStick();
      clearCollieAuto(true, false);
    };
    document.addEventListener("keydown", onScrollKey);
    if (typeof ResizeObserver !== "function") {
      addEventListener("resize", () => updateSuperJump(), { passive: true });
    }
    const resumePassiveReadOnUserInteract = () => {
      if (document.hidden || cachePreAuth || isLoginVisible() || isMainChatObscuredForRead(true)) return;
      if (flushPendingUnreadAnchor()) return;
      if (!pendingResumeAnchor) maybeScheduleReadAtBottom({ deferCursor: true, allowVisibleTail: true });
      if (view === "collie" && _hasAnyTopicUnread) {
        syncTopicReadFromMainViewport({ allowDwellArm: true });
      }
    };
    const USER_ACTIVE_INTERACT_EVENTS = ["pointerdown", "keydown", "wheel", "touchstart"];
    const onUserActivity = (e) => {
      const wasActive = isUserRecentlyActive();
      const wasPaused = updateReloadPassiveReadPaused;
      noteUserActive();
      if (wasPaused) clearUpdateReloadPassiveReadPause();
      if (wasPaused || !wasActive) {
        // Let the scroller handle cancellation before resuming passive read work.
        if (e?.type !== "keydown" && e?.target && (e.target === sc || sc?.contains?.(e.target))) {
          if (e.type !== "pointerdown" || hasActiveAutoScroll()) return;
        }
        if (e?.type === "wheel" && Number(e.deltaY) < 0) return;
        resumePassiveReadOnUserInteract();
      }
    };
    for (const evName of USER_ACTIVE_INTERACT_EVENTS) {
      document.addEventListener?.(evName, onUserActivity, { capture: true, passive: true });
    }
    document.addEventListener("visibilitychange", () => {
      if (document.hidden) {
        clearUserActive();
        clearAllTopicDwellTimers();
        if (pendingReadDeferCursor) cancelPendingChatRead();
        else flushPendingChatRead(true);
        flushAllPendingClaps(true);
        flushAllPendingDownvotes(true);
      } else {
        flushPendingUnreadAnchor();
      }
    });
    addEventListener("focus", () => {
      if (document.hidden || cachePreAuth || isLoginVisible() || isMainChatObscuredForRead(true)) return;
      flushPendingUnreadAnchor();
    });
    addEventListener("blur", () => {
      clearUserActive();
      clearAllTopicDwellTimers();
      if (pendingReadDeferCursor) cancelPendingChatRead();
    });
    addEventListener("pagehide", () => {
      clearUserActive();
      flushSnapCacheWrite();
      clearAllTopicDwellTimers();
      if (pendingReadDeferCursor) cancelPendingChatRead();
      else flushPendingChatRead(true);
      flushAllPendingClaps(true);
      flushAllPendingDownvotes(true);
    });
    const pulseUnreadLanded = (landed) => {
      if (!landed?.classList) return;
      const isSep = landed.id === "unread-sep";
      const pulseEl = isSep ? landed : (landed.matches?.(".say, .mine") ? (landed.querySelector?.(":scope > .msg") || landed) : landed);
      const el = !isSep && pulseEl === landed && landed.matches?.(".mine") ? (landed.querySelector?.(".msg") || pulseEl) : pulseEl;
      const cls = isSep ? "is-pulse" : "flash";
      if (!el?.classList) return;
      el.classList.remove(cls);
      void el.offsetWidth;
      el.classList.add(cls);
      setTimeout(() => { el.classList?.remove(cls); }, 1250);
    };
    const finishBottomJump = () => {
      clearCollieDeferredNew();
      ScrollController.snapToBottom(sc);
      captureViewScroll("collie", null, navCur);
      syncCollieResizeBaseline();
      const afterId = latestPersistedEntryId();
      if (afterId) commitChatRead(afterId, { immediate: true, timelineOnly: true });
    };
    $("#super-jump")?.addEventListener("mousedown", (ev) => {
      if (isMainInlineFocused()) ev.preventDefault();
    });
    $("#super-jump")?.addEventListener("click", async () => {
      if (!sc) return;
      const wasLatestDeferred = !anchorWin && collieDeferredNewCount > 0 && $("#super-jump")?.dataset?.stage === "latest";
      clearCollieDeferredNew();
      clearCollieInlineFocusHold();
      if (isMainInlineFocused()) {
        try { document.activeElement?.blur?.(); } catch {}
        syncCollieInlineFocus({ forceClear: true });
      }
      const seq = ScrollController.prepareForJump();
      const isCanceled = () => seq !== ScrollController.progSeq || view !== "collie";
      clearScrollReadTimer();
      pendingUnreadAnchorOnVisible = false;

      const isUnreadReturnNow = !anchorWin && !!skippedUnreadReturn && !skippedUnreadReturn.returning && computeUnreadInfo().count > 0;
      if (!isUnreadReturnNow && jumpReturnOrigin && !jumpReturnOrigin.returning) {
        const origin = jumpReturnOrigin;
        origin.returning = true;
        superJumpHiding = true;
        updateSuperJump();
        try {
          let switchedWin = false;
          if (anchorWin && !origin.fromAnchorWin) {
            exitAnchorWindowToTail();
            renderSuper({ noEnterAnim: true });
            switchedWin = true;
            if (isCanceled()) return;
          }
          const originEl = origin.entryId ? document.querySelector(entrySelector(origin.entryId)) : null;
          if (origin.fromBottom && !origin.fromAnchorWin) {
            ScrollController.armBottomStick();
            if (switchedWin) {
              finishBottomJump();
            } else {
              const bottomTarget = Math.max(0, sc.scrollHeight - sc.clientHeight);
              await smartScrollCollie(sc, bottomTarget, {
                seq,
                isCanceled: () => jumpReturnOrigin !== origin,
                remeasureTarget: () => Math.max(0, sc.scrollHeight - sc.clientHeight),
              });
              if (isCanceled()) return;
              finishBottomJump();
            }
            maybeTrimOlderAtBottom(sc);
          } else if (originEl) {
            ScrollController.releaseBottomStick();
            const wantTop = measureJumpTargetTop(sc, originEl, "", origin.entryId);
            if (switchedWin) {
              ScrollController.writeTop(sc, wantTop, { seq, markMs: 240, behavior: "auto" });
            } else {
              await smartScrollCollie(sc, wantTop, {
                seq,
                isCanceled: () => jumpReturnOrigin !== origin,
                remeasureTarget: () => {
                  const cur = origin.entryId ? document.querySelector(entrySelector(origin.entryId)) : null;
                  return cur ? measureJumpTargetTop(sc, cur, "", origin.entryId) : origin.scrollTop;
                },
              });
              if (isCanceled()) return;
            }
            captureViewScroll("collie", null, navCur);
            syncCollieResizeBaseline();
          } else if (origin.entryId && (origin.fromAnchorWin || origin.fromTopicWindow)) {
            if (jumpReturnOrigin === origin) jumpReturnOrigin = null;
            superJumpHiding = false;
            await jumpToEntry(origin.entryId, { soft: true });
            return;
          } else {
            ScrollController.releaseBottomStick();
            await smartScrollCollie(sc, origin.scrollTop, {
              seq,
              isCanceled: () => jumpReturnOrigin !== origin,
            });
            if (isCanceled()) return;
            captureViewScroll("collie", null, navCur);
            syncCollieResizeBaseline();
          }
          if (jumpReturnOrigin === origin) jumpReturnOrigin = null;
          superJumpHiding = false;
          updateSuperJump(origin.fromBottom && !origin.fromAnchorWin ? { dist: 0 } : undefined);
          if (origin.entryId) triggerJumpFlash(origin.entryId, "", { soft: true, focus: false });
          flushDeferredSmoothScrollUpdates();
        } finally {
          if (jumpReturnOrigin === origin && !isCanceled()) {
            jumpReturnOrigin = null;
            superJumpHiding = false;
            updateSuperJump();
            flushDeferredSmoothScrollUpdates();
          }
        }
        return;
      }

      if (anchorWin) {
        ScrollController.armBottomStick();
        superJumpHiding = true;
        updateSuperJump();
        try {
          exitAnchorWindowToTail();
          renderSuper({ noEnterAnim: true, scrollBottom: true, scrollSeq: seq });
          if (isCanceled()) return;
          finishBottomJump();
        } finally {
          if (!isCanceled()) {
            superJumpHiding = false;
            updateSuperJump({ dist: 0 });
            flushDeferredSmoothScrollUpdates();
          }
        }
        return;
      }

      if (skippedUnreadReturn && !anchorWin) {
        const ret = skippedUnreadReturn;
        const unreadNow = computeUnreadInfo();
        if (unreadNow.count <= 0) {
          skippedUnreadReturn = null;
          updateSuperJump();
          return;
        }
        const box = $("#super-thread");
        const resolveReturnTarget = () => {
          const r = resolveSkippedUnreadTarget(sc, ret, computeUnreadInfo());
          return r?.el ? r : null;
        };
        const initTarget = resolveSkippedUnreadTarget(sc, ret, unreadNow);
        const targetId = initTarget?.targetId || ret.anchorId || unreadNow.firstUnreadId;
        const resolved = initTarget?.el ? initTarget : null;
        if (!resolved) {
          skippedUnreadReturn = null;
          updateSuperJump();
          if (targetId) await jumpToEntry(targetId);
          return;
        }
        ret.returning = true;
        ScrollController.releaseBottomStick();
        superJumpHiding = true;
        updateSuperJump();
        let res = "canceled";
        try {
          res = await smartScrollCollie(sc, resolved.wantTop, {
            seq,
            isCanceled: () => skippedUnreadReturn !== ret,
            markMs: 420,
            remeasureTarget: () => resolveReturnTarget()?.wantTop,
          });
        } catch {
          res = "canceled";
        }
        const interrupted = res === "canceled" || isCanceled();
        if (interrupted) {
          if (!isCanceled()) {
            superJumpHiding = false;
            if (skippedUnreadReturn === ret) {
              if (!anchorWin && hasReachedSkippedUnreadAnchor(sc, box)) {
                skippedUnreadReturn = null;
              } else {
                ret.returning = false;
              }
            }
            updateSuperJump();
            flushDeferredSmoothScrollUpdates();
          }
          return;
        }
        const finalTarget = resolveReturnTarget();
        if (finalTarget && typeof finalTarget.wantTop === "number" && Math.abs(finalTarget.wantTop - sc.scrollTop) > 2) {
          ScrollController.writeTop(sc, finalTarget.wantTop, { seq, markMs: 180, behavior: "auto" });
        }
        if (skippedUnreadReturn === ret) skippedUnreadReturn = null;
        superJumpHiding = false;
        captureViewScroll("collie", null, navCur);
        syncCollieResizeBaseline();
        updateSuperJump();
        pulseUnreadLanded(finalTarget?.el || resolved.el);
        flushDeferredSmoothScrollUpdates();
        return;
      }

      const box = $("#super-thread");
      const target = computeUnreadJumpTarget(sc, box);
      if (!wasLatestDeferred && target?.isStage1) {
        ScrollController.releaseBottomStick();
        superJumpHiding = true;
        updateSuperJump();
        try {
          await smartScrollCollie(sc, target.wantTop, {
            seq,
            markMs: 420,
            remeasureTarget: () => computeUnreadJumpTarget(sc, box)?.wantTop,
          });
          if (isCanceled()) return;
          const finalTarget = computeUnreadJumpTarget(sc, box);
          if (finalTarget?.anchorEl && Math.abs(finalTarget.wantTop - sc.scrollTop) > 2) {
            ScrollController.writeTop(sc, finalTarget.wantTop, { seq, markMs: 180, behavior: "auto" });
          }
          superJumpHiding = false;
          captureViewScroll("collie", null, navCur);
          syncCollieResizeBaseline();
          updateSuperJump();
          pulseUnreadLanded(finalTarget?.anchorEl || target.anchorEl);
        } finally {
          if (!isCanceled()) {
            superJumpHiding = false;
            updateSuperJump();
            flushDeferredSmoothScrollUpdates();
          }
        }
        return;
      }

      cancelOlderRecheckRAF();
      olderCommitChainLatch = false;
      ScrollController.armBottomStick();
      superJumpHiding = true;
      updateSuperJump();
      try {
        const bottomTarget = Math.max(0, sc.scrollHeight - sc.clientHeight);
        await smartScrollCollie(sc, bottomTarget, {
          seq,
          remeasureTarget: () => Math.max(0, sc.scrollHeight - sc.clientHeight),
        });
        if (isCanceled()) return;
        finishBottomJump();
        superJumpHiding = false;
        maybeTrimOlderAtBottom(sc);
      } finally {
        if (!isCanceled()) {
          superJumpHiding = false;
          updateSuperJump();
          flushDeferredSmoothScrollUpdates();
        }
      }
    });
  }

