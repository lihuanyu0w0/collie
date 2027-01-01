  function scheduleAfterWdSlide(fn) {
    clearTimeout(wdDrawer?._deferredDrawTimer);
    if (wdDrawer) {
      wdDrawer._deferredDrawTimer = 0;
      wdDrawer._onSlideSettled = null;
    }
    const remain = !isDesktopDrawerViewport() && wdDrawer?._slideSettleAt
      ? (wdDrawer._slideSettleAt - performance.now())
      : 0;
    if (remain > 16) {
      let ran = false;
      const runOnce = () => {
        if (ran) return;
        ran = true;
        clearTimeout(wdDrawer._deferredDrawTimer);
        wdDrawer._deferredDrawTimer = 0;
        wdDrawer._onSlideSettled = null;
        wdDrawer._slideSettleAt = 0;
        cancelWdPrewarm();
        fn();
        flushWdPendingLive();
      };
      wdDrawer._onSlideSettled = runOnce;
      wdDrawer._deferredDrawTimer = setTimeout(runOnce, Math.min(480, Math.ceil(remain) + 25));
      return true;
    }
    if (wdDrawer) wdDrawer._slideSettleAt = 0;
    cancelWdPrewarm();
    fn();
    flushWdPendingLive();
    return false;
  }
  function clearWdScrollRestore() {
    __S.wdScrollRestoreGen++;
    __S.wdScrollRestoreActive = false;
    if (wdThreadEl) wdThreadEl._restore = null;
  }
  function scheduleWdScrollRestore(top) {
    if (!wdThreadEl) return;
    cancelThreadScrollPin(wdThreadEl);
    bindThreadScrollPinAbort(wdThreadEl);
    wdThreadEl._onUserScrollAbort = () => {
      if (__S.wdScrollRestoreActive) clearWdScrollRestore();
    };
    const target = Math.max(0, Math.round(Number(top) || 0));
    const gen = ++__S.wdScrollRestoreGen;
    __S.wdScrollRestoreActive = true;
    const apply = () => {
      if (gen !== __S.wdScrollRestoreGen || !__S.activeWorkerKey) return;
      markProgrammaticScroll(160);
      wdThreadEl.scrollTop = target;
    };
    wdThreadEl._restore = { scrollTop: target, atBottom: false };
    apply();
    if (typeof requestAnimationFrame === "function") {
      requestAnimationFrame(apply);
      requestAnimationFrame(() => requestAnimationFrame(apply));
    }
    for (const delay of [60, 220, 520]) {
      setTimeout(() => {
        if (gen !== __S.wdScrollRestoreGen || !__S.activeWorkerKey) return;
        apply();
        if (delay === 520 && gen === __S.wdScrollRestoreGen) __S.wdScrollRestoreActive = false;
      }, delay);
    }
  }
  function pinWdThreadBottomOnce(el) {
    if (!el || el._trackedAtBottom === false || el._restore) return;
    const sc = scroller(el);
    if (!sc) return;
    const sh = sc.scrollHeight;
    const ch = sc.clientHeight;
    if (ch > 0 && sh > ch && (sh - sc.scrollTop - ch) > 1) {
      markProgrammaticScroll(120);
      sc.scrollTop = sh;
    }
    el._trackedAtBottom = true;
  }
  function armWdBottomPinWhenReady(alive) {
    if (!wdThreadEl || wdThreadEl._trackedAtBottom === false || wdThreadEl._restore) return;
    if ((isWdSheetPrepping() || (!isDesktopDrawerViewport() && isWdSlidePending())) && wdDrawer) {
      wdDrawer._onPrepFrame = () => {
        if (!alive() || !wdThreadEl || wdThreadEl._trackedAtBottom === false || wdThreadEl._restore) return;
        pinWdThreadBottomOnce(wdThreadEl);
      };
      scheduleAfterWdSlide(() => {
        if (!alive() || !wdThreadEl || wdThreadEl._trackedAtBottom === false || wdThreadEl._restore) return;
        armThreadBottomPin(wdThreadEl);
      });
    } else {
      armThreadBottomPin(wdThreadEl);
    }
  }
  let _wdParkedTurns = [];
  let _wdUnparkTimer = 0;
  let _wdUnparkIdleId = 0;
  let _wdUnparkGen = 0;
  let _wdUnparkScrollBound = null;
  function cancelWdTurnUnpark(opts = null) {
    _wdUnparkGen++;
    if (_wdUnparkTimer) { clearTimeout(_wdUnparkTimer); _wdUnparkTimer = 0; }
    if (_wdUnparkIdleId && typeof cancelIdleCallback === "function") {
      try { cancelIdleCallback(_wdUnparkIdleId); } catch {}
      _wdUnparkIdleId = 0;
    }
    if (_wdUnparkScrollBound) {
      _wdUnparkScrollBound.removeEventListener?.("scroll", _onWdParkedScroll);
      _wdUnparkScrollBound = null;
    }
    const prev = _wdParkedTurns;
    _wdParkedTurns = [];
    if (opts?.restore) {
      for (let i = 0; i < prev.length; i++) {
        const el = prev[i];
        if (!el?.classList) continue;
        el.classList.remove("is-layout-parked");
        if (el.style) el.style.containIntrinsicBlockSize = "";
      }
      if (wdThreadEl?.children) {
        for (let i = 0; i < wdThreadEl.children.length; i++) {
          const ch = wdThreadEl.children[i];
          if (!ch?.classList?.contains?.("is-layout-parked")) continue;
          ch.classList.remove("is-layout-parked");
          if (ch.style) ch.style.containIntrinsicBlockSize = "";
        }
      }
    }
  }
  function unparkWdTurnBatch(batch) {
    if (!batch?.length || !wdThreadEl) return;
    const sc = scroller(wdThreadEl);
    const atBot = !sc || wdThreadEl._trackedAtBottom !== false || nearBottom(wdThreadEl);
    const prevSH = sc ? sc.scrollHeight : 0;
    const prevST = sc ? sc.scrollTop : 0;
    let changed = false;
    for (let i = 0; i < batch.length; i++) {
      const el = batch[i];
      if (!el?.isConnected || !el.classList?.contains?.("is-layout-parked")) continue;
      el.classList.remove("is-layout-parked");
      if (el.style) el.style.containIntrinsicBlockSize = "";
      changed = true;
    }
    if (changed && sc) {
      markProgrammaticScroll(80);
      if (atBot) sc.scrollTop = sc.scrollHeight;
      else {
        const dh = sc.scrollHeight - prevSH;
        if (Math.abs(dh) > 0.5) sc.scrollTop = Math.max(0, prevST + dh);
      }
    }
  }
  function _onWdParkedScroll() {
    if (!_wdParkedTurns.length) return;
    const batch = _wdParkedTurns.splice(0, 4);
    unparkWdTurnBatch(batch);
    if (!_wdParkedTurns.length) cancelWdTurnUnpark();
  }
  function parkOffscreenWdTurnsForReopen() {
    cancelWdTurnUnpark();
    if (!wdThreadEl || typeof supportsCvHiddenParking !== "function" || !supportsCvHiddenParking()) return false;
    const kids = wdThreadEl.children;
    if (!kids || kids.length <= 4) return false;
    const turns = [];
    for (let i = 0; i < kids.length; i++) {
      const ch = kids[i];
      if (ch?.classList?.contains?.("turn")) turns.push(ch);
    }
    if (turns.length <= 4) return false;
    const keepTail = 3;
    const parked = [];
    for (let i = turns.length - keepTail - 1; i >= 0; i--) {
      const el = turns[i];
      if (el.style) el.style.containIntrinsicBlockSize = "280px";
      el.classList.add("is-layout-parked");
      parked.push(el);
    }
    if (!parked.length) return false;
    _wdParkedTurns = parked;
    const sc = scroller(wdThreadEl);
    if (sc && typeof sc.addEventListener === "function") {
      _wdUnparkScrollBound = sc;
      sc.addEventListener("scroll", _onWdParkedScroll, { passive: true });
    }
    return true;
  }
  function scheduleUnparkWdTurns() {
    if (!_wdParkedTurns.length) return;
    const gen = ++_wdUnparkGen;
    const step = (deadline) => {
      _wdUnparkTimer = 0;
      _wdUnparkIdleId = 0;
      if (_wdUnparkGen !== gen || !_wdParkedTurns.length) {
        if (!_wdParkedTurns.length) cancelWdTurnUnpark();
        return;
      }
      if (deadline && !deadline.didTimeout && typeof deadline.timeRemaining === "function" && deadline.timeRemaining() < 6) {
        queue();
        return;
      }
      const batch = _wdParkedTurns.splice(0, 2);
      unparkWdTurnBatch(batch);
      if (_wdParkedTurns.length) queue();
      else cancelWdTurnUnpark();
    };
    const queue = () => {
      if (typeof requestIdleCallback === "function") {
        _wdUnparkIdleId = requestIdleCallback(step, { timeout: 300 });
      } else {
        _wdUnparkTimer = setTimeout(() => step(null), 16);
      }
    };
    queue();
  }
  function cancelWdOpenMount() {
    if (!wdDrawer) return;
    if (wdDrawer._openMountRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(wdDrawer._openMountRAF);
      wdDrawer._openMountRAF = 0;
    }
    if (wdDrawer._openMountTimer) {
      clearTimeout(wdDrawer._openMountTimer);
      wdDrawer._openMountTimer = 0;
    }
  }
  function mountWdThread(msgs, emptyMsg, opts = {}) {
    if (!wdThreadEl) return;
    cancelWdOpenMount();
    const { cacheKey = "", rawSig = "", isAlive = null, allowReveal = false, switchFade = false, noBirthPace = false } = opts;
    const mobile = !isDesktopDrawerViewport();
    const alive = () => !isAlive || isAlive();
    const isDesktopGlideOpenNow = () => !mobile && __S._drawerGlideState?.drawerEl === wdDrawer && __S._drawerGlideState?.kind === "open";
    const desktopColdSlice = !mobile && !wdThreadEl._sig && Array.isArray(msgs) && msgs.length > 4;
    const paintNow = (tailOnlyPrepping) => {
      if (!alive()) return;
      const desktopGlideOpenNow = isDesktopGlideOpenNow();
      const useDesktopTailNow = desktopGlideOpenNow ? (Array.isArray(msgs) && msgs.length > 4) : desktopColdSlice;
      const sliceDesktop = !tailOnlyPrepping && useDesktopTailNow;
      const deferDesktopBackfill = sliceDesktop && desktopGlideOpenNow;
      const deferRichHydrate = !mobile && !tailOnlyPrepping && (desktopGlideOpenNow || sliceDesktop) && typeof requestAnimationFrame === "function";
      drawThread(msgs, wdThreadEl, emptyMsg, {
        tailGroups: tailOnlyPrepping ? wdMobileTailGroups() : ((mobile || sliceDesktop) ? wdDesktopTailGroups() : 0),
        deferBackfill: tailOnlyPrepping || deferDesktopBackfill,
        deferRichHydrate,
        skipSyncScroll: tailOnlyPrepping,
        revealFromSkel: !tailOnlyPrepping && allowReveal,
        noBirthPace: !!noBirthPace,
        cacheKey,
        rawSig,
        isAlive: alive,
      });
      if (tailOnlyPrepping) wdThreadEl._needsPostPrepHydrate = true;
      else if (wdThreadEl._needsPostPrepHydrate) {
        wdThreadEl._needsPostPrepHydrate = false;
        syncExpandedPrompts(wdThreadEl);
        hydrateRichContent(wdThreadEl);
      }
      if (!wdThreadEl._chunking) {
        wdThreadEl._renderedCacheKey = cacheKey;
        wdThreadEl._rawMsgsSig = rawSig;
      }
      if (wdLastStatusCtx) syncWdStatusLine(wdLastStatusCtx);
      if (deferDesktopBackfill && wdThreadEl._chunking && wdDrawer) {
        wdDrawer._onDesktopGlideSettled = () => {
          if (!alive()) return;
          if (!wdThreadEl._tailRichHydrated) hydrateRichContent(wdThreadEl);
          wdThreadEl._startBackfill?.();
        };
      }
      if (!tailOnlyPrepping && switchFade && !allowReveal && !wdThreadEl.classList?.contains?.("is-content-reveal")) {
        triggerWdSwitchFade(wdThreadEl);
      }
      if (tailOnlyPrepping && wdDrawer) {
        wdDrawer._onPrepFrame = () => {
          if (!alive()) return;
          wdThreadEl._fillViewportTail?.();
          syncExpandedPrompts(wdThreadEl);
          if (wdThreadEl._trackedAtBottom !== false && !wdThreadEl._restore) {
            pinWdThreadBottomOnce(wdThreadEl);
          }
        };
        scheduleAfterWdSlide(() => {
          if (!alive()) return;
          wdThreadEl._needsPostPrepHydrate = false;
          hydrateRichContent(wdThreadEl);
          wdThreadEl._startBackfill?.();
          if (wdThreadEl._trackedAtBottom !== false && !wdThreadEl._restore) {
            armThreadBottomPin(wdThreadEl);
          }
        });
      }
    };
    if (mobile && isWdSheetPrepping()) {
      if ((!msgs || !msgs.length) && wdThreadEl.querySelector?.(".thread-skel")) {
        scheduleAfterWdSlide(() => paintNow(false));
        return;
      }
      paintNow(true);
      return;
    }
    if (mobile && isWdSlidePending()) {
      prewarmWdThreadMd(msgs, alive);
      scheduleAfterWdSlide(() => paintNow(false));
      return;
    }
    if (!mobile && wdDrawer?._openingFrame0 && typeof requestAnimationFrame === "function") {
      if (!wdThreadEl._sig && !wdThreadEl.querySelector?.(".turn") && !wdThreadEl.querySelector?.(".thread-skel")) {
        wdThreadEl.innerHTML = SKELETON;
      }
      let ranSync = false;
      const rafId = requestAnimationFrame(() => {
        ranSync = true;
        if (wdDrawer) wdDrawer._openMountRAF = 0;
        if (!alive()) return;
        if (typeof setTimeout === "function") {
          const tid = setTimeout(() => {
            if (wdDrawer) wdDrawer._openMountTimer = 0;
            paintNow(false);
          }, 0);
          if (wdDrawer) wdDrawer._openMountTimer = tid;
        } else {
          paintNow(false);
        }
      });
      if (!ranSync && wdDrawer) wdDrawer._openMountRAF = rafId;
      return;
    }
    paintNow(false);
  }
  function prepareWdColdLoad(preserve, alive, opts = null) {
    if (!wdThreadEl) return;
    clearWdSkelVeil(wdThreadEl);
    if (opts?.quietUpgrade) {
      wdThreadEl._awaitingLoad = true;
      return;
    }
    if (preserve && wdThreadEl.childElementCount > 0) {
      wdThreadEl._awaitingLoad = true;
      wdThreadEl.classList?.add?.("is-switching-load");
      wdSkelTimer = setTimeout(() => {
        wdSkelTimer = 0;
        if (alive() && !wdThreadEl._msgs) {
          wdThreadEl.classList?.remove?.("is-switching-load");
          wdThreadEl.innerHTML = SKELETON;
        }
      }, WD_SWITCH_SKEL_DELAY_MS);
      return;
    }
    wdThreadEl._awaitingLoad = true;
    wdThreadEl.classList?.remove?.("is-switching-load");
    if (isDesktopDrawerViewport()) {
      if (wdThreadEl.innerHTML) wdThreadEl.innerHTML = "";
      wdSkelTimer = setTimeout(() => {
        wdSkelTimer = 0;
        if (alive() && !wdThreadEl._msgs) {
          wdThreadEl.innerHTML = SKELETON;
        }
      }, 90);
    } else {
      if (!wdThreadEl.querySelector?.(".thread-skel")) {
        wdThreadEl.innerHTML = SKELETON;
      }
    }
  }
  async function loadWdHistory(past, supW, opts = {}) {
    if (!wdThreadEl) return;
    const seq = ++wdSeq;
    const preserve = !!opts.preserve;
    const alive = () => seq === wdSeq && !!__S.activeWorkerKey;
    clearTimeout(wdSkelTimer);
    wdSkelTimer = 0;
    clearTimeout(wdDrawer?._deferredDrawTimer);
    if (wdDrawer) {
      wdDrawer._deferredDrawTimer = 0;
      wdDrawer._onSlideSettled = null;
    }
    const target = past?.session ? past : (makeWorkerTranscriptTarget(supW, __S.wdWorkerName || supW?.name || "") || null);
    if (!target) {
      resetWdChatStateOnly();
      clearWdLive(__S.wdPaneId);
      if (isBootingAgentWorker({ supW })) {
        renderStartupPlaceholder(wdThreadEl, supW?.task || "");
        return;
      }
      if (__S.wdArchiveOnly && !opts._afterHistRefresh && __S.wdHistId && typeof loadHistory === "function") {
        prepareWdColdLoad(preserve, alive);
        loadHistory().then(() => {
          if (!alive()) return;
          const nextCtx = resolveWorkerContext();
          loadWdHistory(nextCtx.transcriptTarget || nextCtx.past, nextCtx.supW, {
            preserve: false,
            _afterHistRefresh: true,
            _afterDetailRefresh: true,
          });
        }).catch(() => {
          if (!alive()) return;
          loadWdHistory(null, null, { preserve: false, _afterHistRefresh: true, _afterDetailRefresh: true });
        });
        return;
      }
      const cachedDetail = !__S.wdArchiveOnly && __S.wdWorkerName ? wdWorkerDetailCache.get(wdDetailCacheKey(__S.wdWorkerName, supW)) : null;
      const effW = mergeWorkerDetail(supW, cachedDetail);
      const cachedTarget = detailToTranscriptTarget(cachedDetail, effW, __S.wdWorkerName || effW?.name || "");
      if (cachedTarget && wdThreadEl._failedTranscriptKey !== wdTranscriptCacheKey(cachedTarget)) {
        loadWdHistory(cachedTarget, effW, { preserve, _afterHistRefresh: !!opts._afterHistRefresh, _afterDetailRefresh: true });
        return;
      }
      const rep = String(effW?.last_report || "").trim();
      const errTxt = String(effW?.last_error || "").trim();
      const clipped = isClippedWorkerSummary(effW);
      if (!__S.wdArchiveOnly && ((!rep && !errTxt) || clipped) && !opts._afterDetailRefresh && __S.wdWorkerName) {
        prepareWdColdLoad(preserve, alive);
        const needHist = !opts._afterHistRefresh && typeof loadHistory === "function";
        const histP = needHist ? loadHistory().catch(() => {}) : Promise.resolve();
        fetchWdWorkerDetail(__S.wdWorkerName, effW).then((detail) => {
          if (!alive()) return;
          const curCtx = resolveWorkerContext();
          const mergedW = mergeWorkerDetail(curCtx.supW || effW, detail);
          if (detail?.worker && !effW) syncWorkerDrawerMeta({ skipThreadRedraw: true });
          const fastTarget = curCtx.transcriptTarget || detailToTranscriptTarget(detail, mergedW, __S.wdWorkerName || mergedW?.name || "");
          if (fastTarget) {
            if (curCtx.past?.id) __S.wdHistId = curCtx.past.id;
            loadWdHistory(fastTarget, mergedW, { preserve: false, _afterHistRefresh: !needHist, _afterDetailRefresh: true });
            return;
          }
          if (detail?.worker && wdLastStatusCtx && (wdLastStatusCtx.status === "error" || wdLastStatusCtx.status === "retrying")) {
            const fullErr = String(mergedW?.last_error || "").trim();
            const fullRetries = effectiveAgentRetryCount(null, mergedW);
            if ((fullErr && fullErr !== wdLastStatusCtx.lastErr) || fullRetries !== wdLastStatusCtx.retryCount) {
              wdLastStatusCtx = { ...wdLastStatusCtx, lastErr: fullErr || wdLastStatusCtx.lastErr, retryCount: fullRetries || wdLastStatusCtx.retryCount };
              syncWdStatusLine(wdLastStatusCtx);
            }
          }
          if (detail?.worker && (String(mergedW?.last_report || "").trim() || String(mergedW?.last_error || "").trim())) {
            loadWdHistory(null, mergedW, { preserve: false, _afterHistRefresh: true, _afterDetailRefresh: true });
            const nextSeq = wdSeq;
            if (needHist) {
              histP.then(() => {
                if (wdSeq !== nextSeq || !__S.activeWorkerKey || wdThreadEl._msgs) return;
                const nextCtx = resolveWorkerContext();
                if (nextCtx.transcriptTarget) {
                  if (nextCtx.past?.id) __S.wdHistId = nextCtx.past.id;
                  loadWdHistory(nextCtx.transcriptTarget, nextCtx.supW || mergedW, {
                    preserve: !isWdSheetPrepping(),
                    _afterHistRefresh: true,
                    _afterDetailRefresh: true,
                    _quietUpgrade: !isWdSheetPrepping(),
                  });
                }
              });
            }
            return;
          }
          histP.then(() => {
            if (!alive()) return;
            const nextCtx = resolveWorkerContext();
            const finalW = mergeWorkerDetail(nextCtx.supW || effW, detail);
            // A worker outside the SSE snapshot may have an older namesake
            // in history. Prefer the requested worker's own detail first.
            const fallback = !finalW ? workerHist(__S.wdWorkerName, 0) : null;
            const nextTarget = nextCtx.transcriptTarget || detailToTranscriptTarget(detail, finalW, __S.wdWorkerName || finalW?.name || "") || fallback;
            if (nextTarget) {
              if (nextCtx.past?.id || fallback?.id) __S.wdHistId = nextCtx.past?.id || fallback.id;
              loadWdHistory(nextTarget, finalW, { preserve: false, _afterHistRefresh: true, _afterDetailRefresh: true });
            } else {
              loadWdHistory(null, finalW, { preserve: false, _afterHistRefresh: true, _afterDetailRefresh: true });
            }
          });
        }).catch(() => {
          if (!alive()) return;
          loadWdHistory(null, effW, { preserve: false, _afterHistRefresh: true, _afterDetailRefresh: true });
        });
        return;
      }
      const hadSkel = !!wdThreadEl.querySelector?.(".thread-skel");
      const skelOpacity = hadSkel ? captureWdSkelOpacity(wdThreadEl) : "";
      const hadCold = hadSkel || !!wdThreadEl._awaitingLoad || !!wdThreadEl.classList?.contains?.("is-switching-load");
      wdThreadEl._awaitingLoad = false;
      wdThreadEl.classList?.remove?.("is-switching-load");
      renderWdEndedFallback(effW);
      if (__S.activeWorkerKey) syncWdSummaryBar();
      if (hadCold && !isWdSheetPrepping() && !isWdSlidePending()) triggerWdContentReveal(wdThreadEl, { fromSkel: hadSkel, skelOpacity });
      else if (preserve && !isWdSheetPrepping() && !isWdSlidePending()) triggerWdSwitchFade(wdThreadEl);
      if (!opts._afterHistRefresh && (__S.wdWorkerName || __S.wdHistId) && typeof loadHistory === "function") {
        loadHistory().then(() => {
          if (!alive()) return;
          const nextCtx = resolveWorkerContext();
          const nextTarget = nextCtx.transcriptTarget || nextCtx.past;
          if (nextTarget) {
            if (nextCtx.past?.id) __S.wdHistId = nextCtx.past.id;
            const prepNow = isWdSheetPrepping();
            loadWdHistory(nextTarget, nextCtx.supW || effW, {
              preserve: !prepNow,
              _afterHistRefresh: true,
              _afterDetailRefresh: !!opts._afterDetailRefresh,
              _quietUpgrade: !prepNow && (!!rep || !!errTxt || !!effW?.task || isWdSlidePending()),
            });
          } else if (!opts._afterDetailRefresh && effW?.ended && !effW?.session) {
            fetchWdWorkerDetail(__S.wdWorkerName, effW).then((detail) => {
              if (!alive() || !detail) return;
              const mergedW = mergeWorkerDetail(resolveWorkerContext().supW || effW, detail);
              const detailTarget = detailToTranscriptTarget(detail, mergedW, __S.wdWorkerName || mergedW?.name || "");
              if (detailTarget) {
                const prepNow = isWdSheetPrepping();
                loadWdHistory(detailTarget, mergedW, {
                  preserve: !prepNow,
                  _afterHistRefresh: true,
                  _afterDetailRefresh: true,
                  _quietUpgrade: !prepNow && (!!rep || !!errTxt || !!mergedW?.task || isWdSlidePending()),
                });
              } else if (String(mergedW?.last_report || "").trim() !== rep || String(mergedW?.last_error || "").trim() !== errTxt) {
                renderWdEndedFallback(mergedW);
              }
            }).catch(() => {});
          }
        }).catch(() => {});
      }
      return;
    }
    const cacheKey = wdTranscriptCacheKey(target);
    const earlierCached = getThreadEarlierCache(cacheKey);
    const cached = (earlierCached?.msgs?.length ? earlierCached.msgs : null) || threadCache.get(cacheKey);
    const sameRendered = wdThreadEl._renderedCacheKey === cacheKey && !!wdThreadEl._sig;
    const q = new URLSearchParams({ kind: target.kind, session: target.session, cwd: target.cwd || "" });
    if (target.machine) q.set("machine", target.machine);
    const bindHistoryMeta = (msgs, earlier, plan = null) => {
      resetEarlier(wdThreadEl, (c) => `/api/transcript?${q}&before=${c}`, cacheKey);
      wdThreadEl._msgs = msgs;
      wdThreadEl._liveEarlier = earlier || 0;
      wdThreadEl._serverPlan = plan || null;
      wdThreadEl._redraw = () => {
        if (alive()) {
          const allMsgs = threadMsgs(wdThreadEl);
          const curRawSig = workerMsgsRawSig(allMsgs, earlierCursor(wdThreadEl), wdThreadEl._serverPlan || null);
          drawThread(allMsgs, wdThreadEl, tx("worker.noMsgs", "这个任务会话没有消息记录。"), { rawSig: curRawSig });
          wdThreadEl._renderedCacheKey = cacheKey;
          wdThreadEl._rawMsgsSig = curRawSig;
        }
      };
    };
    const emptyMsg = tx("worker.noMsgs", "这个任务会话没有消息记录。");
    if (!sameRendered) {
      const sameWorkerContentMounted = !!(
        __S.activeWorkerKey &&
        wdThreadEl._renderedWorkerKey === __S.activeWorkerKey &&
        (wdThreadEl.querySelector?.('.msg.user.is-task-fold[data-initial-task="1"]') ||
          wdThreadEl.querySelector?.(".wd-startup-note") ||
          wdThreadEl.querySelector?.(".msg.assistant"))
      );
      resetWdChatStateOnly(sameWorkerContentMounted ? { preserveBriefPref: true, keepRenderedWorkerKey: true } : null);
      clearWdLive(__S.wdPaneId);
      if (cached) {
        const cachedEarlier = earlierCached ? earlierCached.earlier : (wdHistoryEarlier.get(cacheKey) || 0);
        const cachedPlan = threadPlanCache.get(cacheKey) || null;
        const cachedRawSig = workerMsgsRawSig(cached, cachedEarlier, cachedPlan);
        bindHistoryMeta(cached, cachedEarlier, cachedPlan);
        if (isWdSheetPrepping() || !isWdSlidePending()) {
          mountWdThread(cached, emptyMsg, { cacheKey, rawSig: cachedRawSig, isAlive: alive, allowReveal: false, switchFade: preserve && !isWdSheetPrepping() });
          wdThreadEl._fresh = true;
          const fetchedAt = wdHistoryFetchedAt.get(cacheKey) || 0;
          if (fetchedAt && (performance.now() - fetchedAt) < 3000) return;
        } else if (preserve && wdThreadEl.childElementCount > 0) {
          wdThreadEl.classList?.add?.("is-switching-load");
          mountWdThread(cached, emptyMsg, { cacheKey, rawSig: cachedRawSig, isAlive: alive, allowReveal: false, switchFade: true });
          wdThreadEl._fresh = true;
        } else {
          if (!wdThreadEl.querySelector?.(".thread-skel")) wdThreadEl.innerHTML = SKELETON;
          mountWdThread(cached, emptyMsg, { cacheKey, rawSig: cachedRawSig, isAlive: alive, allowReveal: true });
          wdThreadEl._fresh = true;
        }
      } else {
        prepareWdColdLoad(preserve, alive, (opts._quietUpgrade || sameWorkerContentMounted) ? { quietUpgrade: true } : null);
      }
    } else {
      clearWdSkelVeil(wdThreadEl);
      wdThreadEl._awaitingLoad = false;
      wdThreadEl.classList?.remove?.("is-switching-load");
      wdThreadEl._serverPlan = wdThreadEl._serverPlan || threadPlanCache.get(cacheKey) || null;
      syncWorkerTodoUI(extractWorkerTodos(threadMsgs(wdThreadEl), wdThreadEl._serverPlan || null));
      clearWdLive(__S.wdPaneId);
      if (wdThreadEl._trackedAtBottom !== false && !wdThreadEl._restore) wdThreadEl._fresh = true;
      armWdBottomPinWhenReady(alive);
    }
    wdThreadEl._loadingTranscriptSession = target.session || "";
    if (target._fromWorker && !opts._afterHistRefresh && __S.wdWorkerName && typeof loadHistory === "function") {
      loadHistory().catch(() => {});
    }
    try {
      const r = await fetchWdTranscript(target);
      if (!alive() || !r) return;
      wdThreadEl._loadingTranscriptSession = "";
      wdThreadEl._failedTranscriptKey = "";
      clearTimeout(wdSkelTimer);
      wdSkelTimer = 0;
      const nextMsgs = r.messages || [];
      const nextEarlier = r.earlier || 0;
      const nextPlan = r.plan || null;
      if (!nextMsgs.length && !nextEarlier && (supW?.last_report || supW?.last_error || isClippedWorkerSummary(supW) || (!supW && (__S.wdWorkerName || target?.name)) || (__S.wdArchiveOnly && (__S.wdWorkerName || target?.name)))) {
        let effW = supW;
        const detailName = __S.wdWorkerName || supW?.name || target?.name || "";
        if (detailName && !opts._afterDetailRefresh && (isClippedWorkerSummary(effW) || !effW || effW?.ended || (__S.wdArchiveOnly && !effW))) {
          const detail = await fetchWdWorkerDetail(detailName, effW);
          if (!alive()) return;
          if (detailMatchesTarget(detail, target, __S.wdArchiveOnly)) {
            effW = mergeWorkerDetail(effW, detail);
            if (!supW && detail?.worker && !__S.wdArchiveOnly) syncWorkerDrawerMeta({ skipThreadRedraw: true });
          }
        }
        if (effW?.last_report || effW?.last_error || effW?.task) {
          const hadSkel = !!wdThreadEl.querySelector?.(".thread-skel");
          const skelOpacity = hadSkel ? captureWdSkelOpacity(wdThreadEl) : "";
          const hadCold = hadSkel || !!wdThreadEl._awaitingLoad || !!wdThreadEl.classList?.contains?.("is-switching-load");
          wdThreadEl._awaitingLoad = false;
          wdThreadEl.classList?.remove?.("is-switching-load");
          renderWdEndedFallback(effW);
          if (__S.activeWorkerKey) syncWdSummaryBar();
          if (hadCold) triggerWdContentReveal(wdThreadEl, { fromSkel: hadSkel, skelOpacity });
          return;
        }
      }
      bindHistoryMeta(nextMsgs, nextEarlier, nextPlan);
      const liveEarlierCached = getThreadEarlierCache(cacheKey);
      if (liveEarlierCached?.msgs?.length) {
        const overlapIdx = findCachedPrefixOverlap(liveEarlierCached.msgs, nextMsgs);
        if (overlapIdx > 0) {
          wdThreadEl._older = liveEarlierCached.msgs.slice(0, overlapIdx);
          wdThreadEl._olderEarlier = liveEarlierCached.earlier;
          keepThreadEarlier(cacheKey, threadMsgs(wdThreadEl), earlierCursor(wdThreadEl));
        } else if (overlapIdx < 0) {
          clearThreadEarlierCache(cacheKey);
        }
      }
      const allMsgs = threadMsgs(wdThreadEl);
      const nextRawSig = workerMsgsRawSig(allMsgs, earlierCursor(wdThreadEl), nextPlan);
      if (wdThreadEl._renderedCacheKey === cacheKey && wdThreadEl._rawMsgsSig && wdThreadEl._rawMsgsSig === nextRawSig && wdThreadEl._sig) {
        wdThreadEl._pendingReconnectAnchor = null;
        syncWorkerTodoUI(extractWorkerTodos(allMsgs, wdThreadEl._serverPlan || null));
        if (!wdThreadEl._scrollPin && wdThreadEl._trackedAtBottom !== false && !wdThreadEl._restore && !isWdSlidePending()) {
          armThreadBottomPin(wdThreadEl);
        }
        return;
      }
      if (wdThreadEl._tailCacheKey === cacheKey && wdThreadEl._tailRawSig && wdThreadEl._tailRawSig === nextRawSig && wdThreadEl._startBackfill) {
        syncWorkerTodoUI(extractWorkerTodos(allMsgs, wdThreadEl._serverPlan || null));
        scheduleAfterWdSlide(() => {
          if (!alive()) return;
          hydrateRichContent(wdThreadEl);
          wdThreadEl._startBackfill?.();
          if (wdThreadEl._trackedAtBottom !== false && !wdThreadEl._restore) armThreadBottomPin(wdThreadEl);
        });
        return;
      }
      mountWdThread(allMsgs, emptyMsg, { cacheKey, rawSig: nextRawSig, isAlive: alive, allowReveal: true });
    } catch (err) {
      if (!alive()) return;
      wdThreadEl._loadingTranscriptSession = "";
      wdThreadEl._failedTranscriptKey = cacheKey;
      clearTimeout(wdSkelTimer);
      wdSkelTimer = 0;
      if (sameRendered) return;
      let effW = supW;
      const detailName = __S.wdWorkerName || supW?.name || target?.name || "";
      if (detailName && !opts._afterDetailRefresh && (isClippedWorkerSummary(effW) || !effW || effW.ended || !effW.last_report)) {
        const detail = await fetchWdWorkerDetail(detailName, effW);
        if (!alive()) return;
        if (detail && detailMatchesTarget(detail, target, __S.wdArchiveOnly)) {
          effW = mergeWorkerDetail(effW, detail);
          if (!supW && detail?.worker && !__S.wdArchiveOnly) syncWorkerDrawerMeta({ skipThreadRedraw: true });
          const altTarget = !__S.wdArchiveOnly ? detailToTranscriptTarget(detail, effW, detailName) : null;
          const altKey = wdTranscriptCacheKey(altTarget);
          if (altTarget && altKey && altKey !== cacheKey && altTarget.session !== target.session && !opts._retriedDetailSession) {
            loadWdHistory(altTarget, effW, {
              preserve: false,
              _afterHistRefresh: true,
              _afterDetailRefresh: true,
              _retriedDetailSession: true,
            });
            return;
          }
        }
      }
      const hadSkel = !!wdThreadEl.querySelector?.(".thread-skel");
      const skelOpacity = hadSkel ? captureWdSkelOpacity(wdThreadEl) : "";
      const hadCold = hadSkel || !!wdThreadEl._awaitingLoad || !!wdThreadEl.classList?.contains?.("is-switching-load");
      wdThreadEl._awaitingLoad = false;
      wdThreadEl.classList?.remove?.("is-switching-load");
      renderWdEndedFallback(effW, err.message || tx("worker.histUnavailable", "暂时读不到历史记录"));
      if (__S.activeWorkerKey) syncWdSummaryBar();
      if (hadCold) triggerWdContentReveal(wdThreadEl, { fromSkel: hadSkel, skelOpacity });
    }
  }
  function openWorkerDrawerStream(opts = {}) {
    closeWorkerDrawerStream({ keepRetryAttempt: !!opts._isRetry });
    const preserve = !!opts.preserve;
    const { supW, livePaneId, livePane, liveAgent, past, transcriptTarget } = resolveWorkerContext();
    const activePane = liveAgent || (!past ? livePane : null);
    DrawerShell.setWorkerPaneId(livePaneId);
    applyWdModeUI();
    if (!activePane || !livePaneId) {
      loadWdHistory(transcriptTarget, supW, { preserve });
      return;
    }
    const id = livePaneId;
    const m = curWdMode();
    if (wdGoneEl && !wdGoneEl.hidden) wdGoneEl.hidden = true;
    if (m === "chat") {
      const seq = ++wdSeq;
      const cacheKey = "p:" + id;
      const earlierCached = getThreadEarlierCache(cacheKey);
      const cached = (earlierCached?.msgs?.length ? earlierCached.msgs : null) || threadCache.get(cacheKey);
      const sameRendered = wdThreadEl._renderedCacheKey === cacheKey && !!wdThreadEl._sig;
      const isBgReconnect = !!(opts._isRetry || opts._isReconnect);
      const alive = () => seq === wdSeq && !!__S.activeWorkerKey && __S.wdPaneId === id && curWdMode() === "chat";
      const emptyMsg = tx("worker.waitingOutput", "等待任务输出…");
      const sameWorkerBriefMounted = !!(
        !sameRendered &&
        __S.activeWorkerKey &&
        wdThreadEl._renderedWorkerKey === __S.activeWorkerKey &&
        (wdThreadEl.querySelector?.('.msg.user.is-task-fold[data-initial-task="1"]') ||
          wdThreadEl.querySelector?.(".wd-startup-note") ||
          wdThreadEl.querySelector?.(".msg.assistant"))
      );
      if (!sameRendered) {
        resetWdChatStateOnly(
          (opts._isRetry || sameWorkerBriefMounted)
            ? { preserveBriefPref: true, preserveTlState: !!opts._isRetry, keepRenderedWorkerKey: sameWorkerBriefMounted }
            : null
        );
      } else {
        clearWdSkelVeil(wdThreadEl);
        wdThreadEl._awaitingLoad = false;
        wdThreadEl.classList?.remove?.("is-switching-load");
        wdThreadEl._serverPlan = wdThreadEl._serverPlan || threadPlanCache.get(cacheKey) || null;
        syncWorkerTodoUI(extractWorkerTodos(threadMsgs(wdThreadEl), wdThreadEl._serverPlan || null));
      }
      resetEarlier(wdThreadEl, (c) => paneURL(id, "earlier") + "?before=" + c, cacheKey);
      wdThreadEl.classList.remove("asking");
      const wasLiveHidden = !!wdLiveEl?.hidden;
      primeWdLiveForOpen(id, activePane, supW);
      if (!sameRendered) {
        if (cached) {
          if (Array.isArray(cached) && (cached.length > 1 || (cached.length === 1 && cached[0]?.kind !== "user"))) {
            wdThreadEl._hadRealProgress = true;
          }
          const cachedEarlier = earlierCached ? earlierCached.earlier : (wdHistoryEarlier.get(cacheKey) || 0);
          wdThreadEl._liveEarlier = cachedEarlier;
          const cachedPlan = threadPlanCache.get(cacheKey) || null;
          wdThreadEl._serverPlan = cachedPlan;
          const cachedRawSig = workerMsgsRawSig(cached, cachedEarlier, cachedPlan);
          if (isWdSheetPrepping() || !isWdSlidePending()) {
            mountWdThread(cached, emptyMsg, { cacheKey, rawSig: cachedRawSig, isAlive: alive, allowReveal: false, switchFade: preserve && !isWdSheetPrepping(), noBirthPace: true });
            wdThreadEl._fresh = true;
          } else if (preserve && wdThreadEl.childElementCount > 0) {
            wdThreadEl.classList?.add?.("is-switching-load");
            mountWdThread(cached, emptyMsg, { cacheKey, rawSig: cachedRawSig, isAlive: alive, allowReveal: false, switchFade: true, noBirthPace: true });
            wdThreadEl._fresh = true;
          } else {
            if (!wdThreadEl.querySelector?.(".thread-skel")) wdThreadEl.innerHTML = SKELETON;
            mountWdThread(cached, emptyMsg, { cacheKey, rawSig: cachedRawSig, isAlive: alive, allowReveal: true, noBirthPace: true });
            wdThreadEl._fresh = true;
          }
        } else {
          prepareWdColdLoad(preserve, alive, sameWorkerBriefMounted ? { quietUpgrade: true } : null);
        }
      } else if (!isBgReconnect) {
        if (wdThreadEl._trackedAtBottom !== false && !wdThreadEl._restore) wdThreadEl._fresh = true;
        armWdBottomPinWhenReady(alive);
      } else if (!isWdSlidePending() && wasLiveHidden && wdLiveEl && !wdLiveEl.hidden && wdThreadEl._trackedAtBottom !== false) {
        stick(wdThreadEl, true);
      }
      wdThreadEl._redraw = () => {
        if (!alive()) return;
        if (wdPatchDrawPending) {
          flushWdPatchDraw();
          return;
        }
        const allMsgs = threadMsgs(wdThreadEl);
        const curRawSig = workerMsgsRawSig(allMsgs, earlierCursor(wdThreadEl), wdThreadEl._serverPlan || null);
        const glidingOpen = isDesktopDrawerViewport() && __S._drawerGlideState?.drawerEl === wdDrawer && __S._drawerGlideState?.kind === "open";
        drawThread(allMsgs, wdThreadEl, emptyMsg, { cacheKey, rawSig: curRawSig, deferBackfill: glidingOpen });
        if (!wdThreadEl._chunking) {
          wdThreadEl._renderedCacheKey = cacheKey;
          wdThreadEl._rawMsgsSig = curRawSig;
        }
      };
      __S.wdStream = openES(paneURL(id, "chat"));
      attachWdStreamRecovery(__S.wdStream, id, "chat");
      const clearSkel = () => { if (wdSkelTimer) { clearTimeout(wdSkelTimer); wdSkelTimer = 0; } };
      const showPane = (msgs) => {
        if (!msgs || !msgs.length) {
          const ctx = resolveWorkerContext();
          if (isMatureLiveWorker(ctx) && !wdThreadEl._msgs?.length && (wdThreadEl._awaitingLoad || wdThreadEl._hadRealProgress || wdThreadEl.querySelector?.(".thread-skel"))) {
            showStartup();
            return;
          }
        }
        clearSkel();
        if (wdThreadEl._matureStartupGraceTimer) {
          clearTimeout(wdThreadEl._matureStartupGraceTimer);
          wdThreadEl._matureStartupGraceTimer = 0;
        }
        keepThread(cacheKey, msgs);
        keepThreadPlan(cacheKey, wdThreadEl._serverPlan || null);
        const curEarlier = earlierCursor(wdThreadEl);
        if (wdThreadEl._older && wdThreadEl._older.length) {
          keepThreadEarlier(cacheKey, msgs, curEarlier);
        }
        keepWdEarlier(cacheKey, (Array.isArray(msgs) && msgs.length <= 240) ? curEarlier : 0);
        const curRawSig = workerMsgsRawSig(msgs, curEarlier, wdThreadEl._serverPlan || null);
        if (wdThreadEl._renderedCacheKey === cacheKey && wdThreadEl._rawMsgsSig && wdThreadEl._rawMsgsSig === curRawSig && wdThreadEl._sig) {
          wdThreadEl._pendingReconnectAnchor = null;
          syncWorkerTodoUI(extractWorkerTodos(msgs, wdThreadEl._serverPlan || null));
          if (!isBgReconnect && !wdThreadEl._scrollPin && wdThreadEl._trackedAtBottom !== false && !wdThreadEl._restore && !isWdSlidePending()) {
            armThreadBottomPin(wdThreadEl);
          }
          return;
        }
        if (wdThreadEl._tailCacheKey === cacheKey && wdThreadEl._tailRawSig && wdThreadEl._tailRawSig === curRawSig && wdThreadEl._startBackfill) {
          syncWorkerTodoUI(extractWorkerTodos(msgs, wdThreadEl._serverPlan || null));
          if (isDesktopDrawerViewport() && __S._drawerGlideState?.drawerEl === wdDrawer && __S._drawerGlideState?.kind === "open") {
            return;
          }
          scheduleAfterWdSlide(() => {
            if (!alive()) return;
            hydrateRichContent(wdThreadEl);
            wdThreadEl._startBackfill?.();
            if (!isBgReconnect && wdThreadEl._trackedAtBottom !== false && !wdThreadEl._restore) {
              armThreadBottomPin(wdThreadEl);
            }
          });
          return;
        }
        mountWdThread(msgs, emptyMsg, { cacheKey, rawSig: curRawSig, isAlive: alive, allowReveal: true });
      };
      wdPatchDrawFlush = (explicitMsgs) => {
        if (!alive()) return;
        showPane(explicitMsgs !== null ? explicitMsgs : threadMsgs(wdThreadEl));
      };
      const scheduleShowPane = (explicitMsgs = null) => {
        wdPatchDrawPending = true;
        wdPatchDrawMsgs = explicitMsgs;
        if (typeof requestAnimationFrame !== "function" || (typeof document !== "undefined" && document.hidden) || isWdSheetPrepping()) {
          flushWdPatchDraw();
          return;
        }
        if (wdPatchDrawRAF) return;
        let ranSync = false;
        const rafId = requestAnimationFrame(() => {
          ranSync = true;
          wdPatchDrawRAF = 0;
          flushWdPatchDraw();
        });
        if (ranSync) return;
        if (!rafId) {
          flushWdPatchDraw();
          return;
        }
        wdPatchDrawRAF = rafId;
      };
      let wdMetaAgent = false;
      let wdMetaStatus = "";
      let receivedPatch = false;
      const showStartup = (logText = null, logMeta = null) => {
        if (!alive() || wdThreadEl._msgs?.length) return;
        const ctx = resolveWorkerContext();
        const isStillAgent = isKnownAgentWorker(ctx) || wdMetaAgent;
        if (!isStillAgent) {
          clearSkel();
          if (logText !== null) {
            renderPlainShellFallback(wdThreadEl, logText);
          } else {
            clearStartupFallback(wdThreadEl);
          }
          return;
        }
        const task = ctx.supW?.task || "";
        const detName = __S.wdWorkerName || ctx.supW?.name || "";
        if (detName && ctx.supW?.task_clipped) {
          const detKey = wdDetailCacheKey(detName, ctx.supW);
          if (!wdWorkerDetailCache.has(detKey) && !wdWorkerDetailInflight.has(detKey)) {
            fetchWdWorkerDetail(detName, ctx.supW).then((detail) => {
              if (!alive() || !detail?.worker?.task || wdThreadEl._msgs?.length) return;
              syncStartupTask(wdThreadEl, detail.worker.task);
            }).catch(() => {});
          }
        }
        const stOpts = {
          task,
          paneId: id,
          scope: "wd",
          isAlive: alive,
          liveAgent: ctx.liveAgent || { status: ctx.supW?.status || "starting", created_at: ctx.supW?.created_at },
          supW: ctx.supW,
          status: wdMetaStatus,
          alert: logMeta?.alert,
          bootOnly: logMeta?.boot_only,
          ready: logMeta?.ready,
          detail: logMeta?.detail,
        };
        const paint = () => {
          if (!alive() || wdThreadEl._msgs?.length) return;
          clearSkel();
          if (logText !== null) {
            recordStartupLog(wdThreadEl, logText, stOpts);
          } else {
            scheduleStartupFallback(wdThreadEl, stOpts);
            renderStartupPlaceholder(wdThreadEl, task);
          }
        };
        const hasCachedFrame = !!(wdThreadEl._renderedCacheKey === cacheKey && wdThreadEl._sig);
        if (isMatureLiveWorker(ctx) || hasCachedFrame) {
          const alertHit = logText !== null ? resolveStartupLogAlert(cleanLog(logText), stOpts) : "";
          const readyHit = !!logMeta?.ready;
          if (wdThreadEl._matureStartupGraceTimer && !alertHit && !readyHit) return;
          if (!alertHit && !readyHit && !wdThreadEl._startup && (hasCachedFrame || wdThreadEl._awaitingLoad || wdThreadEl._hadRealProgress || wdThreadEl.querySelector?.(".thread-skel"))) {
            scheduleStartupFallback(wdThreadEl, stOpts);
            wdThreadEl._matureStartupGraceTimer = setTimeout(() => {
              wdThreadEl._matureStartupGraceTimer = 0;
              if (!alive() || wdThreadEl._msgs?.length) return;
              const paintGrace = () => {
                if (!alive() || wdThreadEl._msgs?.length) return;
                clearSkel();
                renderStartupPlaceholder(wdThreadEl, task);
              };
              if (!isDesktopDrawerViewport() && isWdSlidePending()) {
                scheduleAfterWdSlide(paintGrace);
              } else {
                paintGrace();
              }
            }, 950);
            return;
          }
          if ((alertHit || readyHit) && wdThreadEl._matureStartupGraceTimer) {
            clearTimeout(wdThreadEl._matureStartupGraceTimer);
            wdThreadEl._matureStartupGraceTimer = 0;
          }
        }
        clearSkel();
        if (!isDesktopDrawerViewport() && isWdSlidePending()) {
          scheduleAfterWdSlide(paint);
        } else {
          paint();
        }
      };
      __S.wdStream.addEventListener("reset", () => {
        if (!alive()) return;
        cancelWdPatchDraw();
        const hasMountedSame = !receivedPatch && (
          (wdThreadEl._renderedCacheKey === cacheKey && !!(wdThreadEl._blocks || wdThreadEl._sig)) ||
          (wdThreadEl._tailCacheKey === cacheKey && !!wdThreadEl._chunking)
        );
        if (hasMountedSame) {
          wdThreadEl._msgs = null;
          wdThreadEl._base = undefined;
          wdThreadEl._older = null;
          wdThreadEl._olderEarlier = 0;
          return;
        }
        if (receivedPatch) clearThreadEarlierCache(cacheKey);
        resetWdChatStateOnly({ preserveBriefPref: true, preserveTlState: true });
      });
      __S.wdStream.addEventListener("meta", (e) => {
        if (!alive()) return;
        const meta = JSON.parse(e.data);
        wdMetaAgent = !!(meta && meta.kind && meta.status !== "shell");
        wdMetaStatus = meta?.status || "";
        if (meta && meta.structured === true) {
          syncStartupStatus(wdThreadEl, meta.status || "", { structured: true });
          return;
        }
        if (meta && meta.status && !wdThreadEl._msgs?.length) {
          syncStartupStatus(wdThreadEl, meta.status);
        }
        if (meta && meta.structured === false) showStartup();
      });
      __S.wdStream.addEventListener("patch", (e) => {
        if (!alive()) return;
        receivedPatch = true;
        applyPatch(wdThreadEl, JSON.parse(e.data));
        if (wdThreadEl._msgs?.length) clearStartupFallback(wdThreadEl);
        scheduleShowPane(null);
      });
      __S.wdStream.addEventListener("messages", (e) => {
        if (!alive()) return;
        receivedPatch = true;
        const incoming = JSON.parse(e.data);
        if (Array.isArray(incoming) && incoming.length) {
          wdThreadEl._msgs = incoming;
          clearStartupFallback(wdThreadEl);
        }
        scheduleShowPane(incoming);
      });
      __S.wdStream.addEventListener("log", (e) => {
        if (!alive()) return;
        const d = JSON.parse(e.data);
        showStartup(d.text || "", d);
      });
      __S.wdStream.addEventListener("live", (e) => {
        if (!alive()) return;
        const lv = JSON.parse(e.data);
        if (lv && lv.status !== "working" && wdPatchDrawPending) flushWdPatchDraw();
        if (lv && lv.status) {
          wdMetaStatus = lv.status;
          if (!wdThreadEl._msgs?.length) syncStartupStatus(wdThreadEl, lv.status, lv);
        }
        drawWdLive(lv);
        if (lv && lv.status && lv.status !== "shell" && /\b(starting|shell)\b/.test(wdStatusEl?.className || "")) {
          syncWorkerDrawerMeta();
        }
      });
      __S.wdStream.addEventListener("gone", () => {
        clearSkel();
        flushWdPatchDraw();
        flushThreadStreamPacer(wdThreadEl);
        closeWorkerDrawerStream();
        if (!handleWdLiveEnded(wdTitleEl?.textContent || __S.wdWorkerName)) {
          clearWdLive(id);
          syncWorkerDrawerMeta();
        }
      });
      return;
    }
    if (m === "screen") {
      resetWdScreen();
      if (!__S.wdTerm) {
        const initWdScreen = () => {
          if (!__S.activeWorkerKey || __S.wdPaneId !== id || curWdMode() !== "screen") return;
          const pf = wdPendingScreen;
          wdPendingScreen = null;
          if (window.Terminal) {
            ensureWdTerm(pf?.cols || 120, pf?.rows || 32);
            if (__S.wdTerm && pf) drawWdScreen(pf);
          } else {
            if (pf) __S.preXtermWdFrame = pf;
            ensureXterm().then(() => {
              if (__S.activeWorkerKey && __S.wdPaneId === id && curWdMode() === "screen") {
                const nextF = __S.preXtermWdFrame;
                __S.preXtermWdFrame = null;
                ensureWdTerm(nextF?.cols || 120, nextF?.rows || 32);
                if (__S.wdTerm && nextF) drawWdScreen(nextF);
              }
            }).catch(() => {});
          }
        };
        if (isWdSlidePending()) scheduleAfterWdSlide(initWdScreen);
        else initWdScreen();
      }
    } else if (wdLogEl && !preserve) {
      wdLogEl.textContent = "";
      wdLogEl._lastText = "";
    }
    __S.wdStream = openES(paneURL(id, "stream") + "?mode=" + m);
    attachWdStreamRecovery(__S.wdStream, id, m);
    __S.wdStream.addEventListener("frame", (e) => {
      if (!__S.activeWorkerKey || __S.wdPaneId !== id) return;
      const f = JSON.parse(e.data);
      if (m === "screen") drawWdScreen(f);
      else if (wdLogEl) {
        const cleaned = cleanLog(f.text || "");
        if (cleaned === wdLogEl._lastText) return;
        const atBottom = wdLogEl.scrollHeight - wdLogEl.scrollTop - wdLogEl.clientHeight < 40;
        wdLogEl._lastText = cleaned;
        wdLogEl.textContent = cleaned;
        if (atBottom) { wdLogEl.scrollTop = wdLogEl.scrollHeight; if (wdJumpBtn) wdJumpBtn.hidden = true; }
        else if (wdJumpBtn) wdJumpBtn.hidden = false;
      }
    });
    __S.wdStream.addEventListener("gone", () => {
      closeWorkerDrawerStream();
      if (!handleWdLiveEnded(wdTitleEl?.textContent || __S.wdWorkerName)) {
        clearWdLive(id);
        syncWorkerDrawerMeta();
      }
    });
  }

