  var sseStreamOffline = false;
  function setSseStreamOffline(offline) {
    const next = !!offline;
    if (sseStreamOffline === next) return;
    sseStreamOffline = next;
    if (!next) {
      dismissHubOfflineToast();
      if (typeof retryBrokenThumbs === "function") retryBrokenThumbs("sse-online");
    }
    if (booted && !cachePreAuth) {
      try {
        if (view === "collie") renderSuper({ busyTimer: true });
        else if (typeof syncTopicStageUI === "function") syncTopicStageUI();
      } catch {}
      try { renderCollieThreadsMenu?.(); } catch {}
    }
  }
  function setConnDotState(online) {
    const isOn = !!online;
    if (isOn) dismissHubOfflineToast();
    for (const el of [$("#conn"), $("#rail-conn")]) {
      if (!el?.classList) continue;
      if (el.classList.contains("on") !== isOn) el.classList.toggle("on", isOn);
      if (el.classList.contains("off") !== !isOn) el.classList.toggle("off", !isOn);
    }
  }
  const RELOADED_FOR_UPDATE_KEY = "collie.reloadedForUpdate";
  const RELOADED_UNREAD_MARKER_KEY = "collie.reloadedUnreadMarker";
  let updateReloadPassiveReadPaused = false;
  let preservedUpdateUnreadMarkerId = "";
  let _unbindUpdateReloadInteract = null;
  let pendingResumeAnchor = false, unreadSepDirty = false;
  function armResumeAnchor() {
    if (view !== "collie" || !booted || cachePreAuth || isLoginVisible()) return;
    const sc = viewScroller("collie");
    if (!sc || isCollieNearBottom(sc)) pendingResumeAnchor = true;
  }
  function clearUnreadMarker() {
    if (sessionUnreadMarkerId) unreadSepDirty = true;
    sessionUnreadMarkerId = "";
    if (!updateReloadPassiveReadPaused && liveSuperSynced) preservedUpdateUnreadMarkerId = "";
    skippedUnreadReturn = null;
    collieScroll().cancelUnreadAnchor();
  }
  function reanchorCollieUnread(noAnim, clearMarker) {
    collieScroll().cancelUnreadAnchor({ clearAllRestore: true });
    unreadAnchorApplied = false;
    skippedUnreadReturn = null;
    if (clearMarker) sessionUnreadMarkerId = "";
    renderSuper(noAnim ? { unreadAnchor: true, noEnterAnim: true } : { unreadAnchor: true });
  }
  function isMainSSEHealthy(now = Date.now()) {
    if (!liveEv || liveEv.readyState !== esOpenState()) return false;
    const act = Math.max(lastSSEActivityAt, liveEv._isShared ? (liveEv.lastActivityAt || 0) : 0);
    if (act > 0 && (now - act) > SSE_ZOMBIE_MS) return false;
    return true;
  }
  function resumeStream(reason, opts = {}) {
    const resumedMain = resumeBgSharedStreams();
    const force = !!opts?.force || reason === "watchdog" || reason === "pageshow" || reason === "online";
    if (!resumedMain && !force && isMainSSEHealthy()) {
      reconnectActiveAuxStreams(false);
      return;
    }
    armResumeAnchor();
    if (!resumedMain) connect({ force });
    else ensureSSEWatchdog();
    reconnectActiveAuxStreams(true);
    if (reason === "online" && typeof retryBrokenThumbs === "function") retryBrokenThumbs("online");
    if (reason === "pageshow") loadHubs();
    silentRevalidateOnResume(reason);
  }
  function receiveSuperSnapshot(rawSup, opts = {}) {
    if (!rawSup || typeof rawSup !== "object" || rawSup._notModified) return false;
    const isSSE = opts.source === "sse";
    const ticket = !isSSE ? (opts.ticket || getSnapshotRestTicket("super", rawSup)) : null;
    if (isSSE) {
      if (opts.sseConnId && opts.sseConnId !== snapshotActiveSseConnId) return false;
      if (typeof opts.loginSeq === "number" && opts.loginSeq !== loginSeq) return false;
    } else if (ticket) {
      if (!isSnapshotRestTicketFresh("super", ticket)) return false;
    }
    if (liveSuperSynced && (rawSup.chat_revision || 0) < (sup.chat_revision || 0)) {
      return false;
    }
    const fromCacheReconcile = !!opts.fromCacheReconcile;
    const fromResume = pendingResumeAnchor && !fromCacheReconcile;
    if (pendingResumeAnchor) pendingResumeAnchor = false;
    const prevHydrated = hydratedFromCache && !liveSuperSynced;
    const hadSyncedBefore = liveSuperSynced;
    const prevNotifyConn = hasAnyNotifyChannelConnected();
    const pinnedUnchanged = !Array.isArray(rawSup?.pinned) && !!rawSup?.pinned_unchanged && Array.isArray(sup?.pinned);
    const workersUnchanged = !Array.isArray(rawSup?.workers) && !!rawSup?.workers_unchanged && !Array.isArray(rawSup?.workers_patch) && Array.isArray(sup?.workers);
    const entriesUnchanged = !Array.isArray(rawSup?.entries) && !!rawSup?.entries_unchanged && Array.isArray(sup?.entries);
    const topicsUnchanged = !Array.isArray(rawSup?.topics) && !!rawSup?.topics_unchanged && !Array.isArray(rawSup?.topics_patch) && Array.isArray(sup?.topics);
    const threadsUnchanged = !Array.isArray(rawSup?.threads) && !!rawSup?.threads_unchanged && Array.isArray(sup?.threads);
    const endedIdxUnchanged = !Array.isArray(rawSup?.ended_worker_index) && !!rawSup?.ended_worker_index_unchanged && Array.isArray(sup?.ended_worker_index);
    const sideMetaSnap = () => [
      sup.router?.status || "", sup.router?.turn_kind || "", sup.queued || 0, sup.timers_count ?? "", sup.follow?.next || "",
      sup.last_read_entry_id || "", topicReadSig(sup.topic_read_cursors, sup.topic_read_floor),
      (sup.pending || []).length, sup.pending?.[0]?.id || "", sup.pending?.[sup.pending.length - 1]?.id || "",
      (sup.todos || []).length, sup.todos?.[0]?.id || "", sup.todos?.[sup.todos.length - 1]?.id || "",
      sup.integrations_summary?.error || 0, sup.plugins_summary?.error || 0, sup.peers_summary?.pending_incoming || 0, sup.peers_summary?.active || 0,
    ].join("|");
    const pendBarMetaSnap = () => [
      sup.paused ? 1 : 0, sup.router?.alive ? 1 : 0, sup.router?.status || "", sup.router?.fallback_active ? 1 : 0,
      sup.router?.pending_switch?.kind || "", sup.router?.pending_switch?.model || "", sup.router?.error?.code || "", sup.peers_summary?.pending_incoming || 0,
    ].join("|");
    const prevSideMeta = hadSyncedBefore ? sideMetaSnap() : "";
    const prevPendBarMeta = hadSyncedBefore ? pendBarMetaSnap() : "";
    const prevPeerSum = (hadSyncedBefore || prevHydrated) ? JSON.stringify(sup.peers_summary || null) : null;
    const rawEntries = Array.isArray(rawSup?.entries) ? rawSup.entries : (entriesUnchanged ? sup.entries : []);
    if (!entriesUnchanged) ingestEntryFileMeta(rawEntries);
    const firstPrevId = sup.entries?.[0]?.id || "";
    let effectiveSup = rawSup;
    let nextRawEntries = rawEntries;
    const isRealDom = typeof Document === "function" && document instanceof Document;
    if (entriesUnchanged) {
      if (cacheTailFloorId && (anchorWin || older.length)) clearCacheTailDefer();
      else if (cacheDeferredOlder.length) effectiveSup = { ...rawSup, earlier: true };
    } else if (isRealDom && !anchorWin && !older.length && rawEntries.length) {
      const floorTarget = (prevHydrated && fromCacheReconcile) ? firstPrevId : cacheTailFloorId;
      if (floorTarget) {
        let cut = -1;
        for (let i = 0; i < rawEntries.length; i++) {
          if (rawEntries[i]?.id === floorTarget) { cut = i; break; }
        }
        if (cut > 0) {
          const effReadN = Math.max(entryIdNum(rawSup.last_read_entry_id), entryIdNum(readCursorId));
          if (effReadN > 0) {
            for (let i = 0; i < cut; i++) {
              const ent = rawEntries[i];
              if (ent && isSubstantiveUnread(ent) && entryIdNum(ent.id) > effReadN) {
                cut = 0;
                break;
              }
            }
          }
          if (cut > 0) {
            cacheTailFloorId = rawEntries[cut].id;
            cacheDeferredOlder = rawEntries.slice(0, cut);
            cacheDeferredHasMore = !!rawSup.earlier;
            nextRawEntries = rawEntries.slice(cut);
            effectiveSup = { ...rawSup, entries: nextRawEntries, earlier: true };
          } else {
            clearCacheTailDefer();
          }
        } else if (!prevHydrated) {
          clearCacheTailDefer();
        }
      }
    } else if (cacheTailFloorId && (anchorWin || older.length)) {
      clearCacheTailDefer();
    }
    const maybeSpilled = !anchorWin && !!sup.entries?.length && (!firstPrevId || nextRawEntries[0]?.id !== firstPrevId);
    const needScrollProbe = view === "collie" && (fromCacheReconcile || fromResume || maybeSpilled);
    const layoutFrozen = vvTransitioning || isKbFlipActive() || drawerShell().isGliding();
    const jumpAwayFromBottom = !!(collieScroll().smoothScrolling || collieScroll().activeJump
      || skippedUnreadReturn?.returning || jumpReturnOrigin?.returning);
    const beforeScroll = needScrollProbe ? viewScroller("collie") : null;
    const wasAtBottom = beforeScroll
      ? ((layoutFrozen || jumpAwayFromBottom) ? collieScroll().stickBottom : (beforeScroll.clientHeight > 0 ? isCollieNearBottom(beforeScroll) : true))
      : true;
    const prevCached = fromCacheReconcile ? chatEntries() : null;
    const prevBlockedWorkers = new Set();
    if (!workersUnchanged) {
      for (const pw of sup.workers || []) {
        if (pw && !pw.ended && pw.status === "blocked" && !pw.ask_silenced) {
          if (pw.name) prevBlockedWorkers.add("n:" + pw.name);
          if (pw.pane_id) prevBlockedWorkers.add("p:" + pw.pane_id);
        }
      }
    }
    const prevHadOlder = !anchorWin ? canLoadOlder() : false;
    let beforeAnchor = null;
    if (!anchorWin && !wasAtBottom && beforeScroll) {
      if (layoutFrozen) {
        const saved = scrollByRoute.get("collie");
        if (saved && !saved.atBottom && saved.anchorId) beforeAnchor = saved;
      } else if (beforeScroll.clientHeight > 0) {
        beforeAnchor = captureCollieAnchor(beforeScroll);
      }
    }
    let skipSpill = prevHydrated;
    if (prevHydrated && !anchorWin && beforeAnchor) {
      const keepIds = collectAnchorKeepIds(beforeAnchor);
      const anchorMissingInNext = keepIds.length > 0 && !nextRawEntries.some((e) => e?.id === keepIds[0]);
      if (anchorMissingInNext) {
        const srvReadN = entryIdNum(rawSup?.last_read_entry_id);
        const maxNextN = latestEntryNum(nextRawEntries);
        const willAutoJumpBottom = fromCacheReconcile && !userScrolledSinceCacheHydrate && !!cachedUnreadFirstId
          && maxNextN > 0 && srvReadN >= maxNextN;
        if (!willAutoJumpBottom) skipSpill = false;
      }
    }
    sup = normSup(effectiveSup, { skipSpill, preserveAnchor: beforeAnchor, prevHadOlder, _fromSnapshotReceiver: true });
    commitSnapshotChannel("super", {
      source: isSSE ? "sse" : (ticket ? "rest" : "direct"),
      ticket,
      etag: isSSE ? opts.etag : (ticket ? ticket.etag : opts.etag),
    });
    syncMsgStateTracking(sup, hadSyncedBefore);
    if (typeof reconcileSuperLocalSend === "function") reconcileSuperLocalSend(sup);
    if (prevBlockedWorkers.size) {
      for (const nw of sup.workers || []) {
        if (!nw) continue;
        const wasBlocked = (nw.name && prevBlockedWorkers.has("n:" + nw.name)) || (nw.pane_id && prevBlockedWorkers.has("p:" + nw.pane_id));
        if (wasBlocked && (nw.ended || nw.status !== "blocked" || nw.ask_silenced)) {
          dismissBlockedToast(nw.pane_id, nw.name);
        }
      }
    }
    chpHandleLiveRouter(sup.router);
    if (typeof syncPendingUpdateFromServer === "function") {
      syncPendingUpdateFromServer(rawSup?.pending_update || null, rawSup?.update_error || null, { fromSSE: true });
    }
    liveSuperGen++;
    liveSuperSynced = true;
    clearGatewayAuthReloadCooldown();
    pendingSseResync = false;
    hydratedFromCache = false;
    const nextNotifyConn = hasAnyNotifyChannelConnected();
    if (hadSyncedBefore && !prevNotifyConn && nextNotifyConn) {
      maybePromptMorningBriefAfterNotify();
    }
    syncCollieNotifyWatermark(sup.entries, !!opts.allowNotify);
    const appliedLiveState = opts.liveState ? receiveStateSnapshot(opts.liveState) : false;
    syncQuotaContext();
    const nextPeerSum = JSON.stringify(sup.peers_summary || null);
    if (prevPeerSum !== null && nextPeerSum !== prevPeerSum) {
      if (typeof clearSuperPeersCaches === "function") clearSuperPeersCaches();
      if (typeof syncComposerRefButtons === "function") syncComposerRefButtons();
      if (typeof fetchSuperPeers === "function") fetchSuperPeers({ force: true }).catch(() => {});
    } else if (typeof syncComposerRefButtons === "function") {
      syncComposerRefButtons();
    }
    scheduleSnapCacheWrite();
    if (opts.skipRender) return true;
    if (fromCacheReconcile) {
      renderSide();
      renderRouterPendingBars();
      if (view === "collie") {
        if (anchorWin) {
          const unreadNow = computeUnreadInfo(liveChatEntries(), readCursorId);
          if (unreadNow.count === 0 && sessionUnreadMarkerId && sessionUnreadMarkerId !== preservedUpdateUnreadMarkerId && entryIdNum(readCursorId) >= entryIdNum(sessionUnreadMarkerId)) clearUnreadMarker();
          renderSuper({ noEnterAnim: true });
        } else {
          const unreadNow = computeUnreadInfo(chatEntries(), readCursorId);
          const uncachedFirst = unreadNow.count > 0 && !!unreadNow.firstUnreadId
            && !prevCached?.some((e) => e?.id === unreadNow.firstUnreadId);
          const shouldReanchorUnread = (!userScrolledSinceCacheHydrate && (
            (unreadNow.count > 0 && (wasAtBottom || unreadNow.firstUnreadId !== cachedUnreadFirstId))
            || (unreadNow.count === 0 && !!cachedUnreadFirstId && !wasAtBottom)
          )) || (wasAtBottom && uncachedFirst);
          if (shouldReanchorUnread) {
            reanchorCollieUnread(true, true);
          } else {
            if (unreadNow.count === 0 && sessionUnreadMarkerId && sessionUnreadMarkerId !== preservedUpdateUnreadMarkerId && entryIdNum(readCursorId) >= entryIdNum(sessionUnreadMarkerId)) clearUnreadMarker();
            renderSuper({ noEnterAnim: true });
          }
          const sc = viewScroller("collie");
          if (!shouldReanchorUnread && !uncachedFirst && sc && isCollieNearBottom(sc)) maybeScheduleReadAtBottom();
        }
      }
      cachedUnreadFirstId = "";
      userScrolledSinceCacheHydrate = false;
      collieUserGestureSinceHydrate = false;
    } else if (fromResume && view === "collie") {
      const unreadNow = computeUnreadInfo(chatEntries(), readCursorId);
      if (shouldDockUnread(unreadNow) && wasAtBottom) {
        renderSide();
        renderRouterPendingBars();
        reanchorCollieUnread(false, true);
      } else {
        if (unreadNow.count === 0 && sessionUnreadMarkerId && sessionUnreadMarkerId !== preservedUpdateUnreadMarkerId && entryIdNum(readCursorId) >= entryIdNum(sessionUnreadMarkerId)) clearUnreadMarker();
        scheduleLiveUpdates(LIVE_SIDE | LIVE_PENDING_BARS | LIVE_SUPER | (appliedLiveState ? LIVE_UPDATE_ENTRY : 0));
      }
    } else {
      const nextSideMeta = hadSyncedBefore ? sideMetaSnap() : "";
      const nextPendBarMeta = hadSyncedBefore ? pendBarMetaSnap() : "";
      const sideUnchanged = hadSyncedBefore && !appliedLiveState && workersUnchanged && endedIdxUnchanged
        && topicsUnchanged && threadsUnchanged && entriesUnchanged && nextSideMeta === prevSideMeta;
      const pendBarUnchanged = hadSyncedBefore && !appliedLiveState && nextPendBarMeta === prevPendBarMeta;
      const mask = (sideUnchanged ? 0 : LIVE_SIDE)
        | (pendBarUnchanged ? 0 : LIVE_PENDING_BARS)
        | (appliedLiveState ? LIVE_UPDATE_ENTRY : 0)
        | (view === "collie" ? LIVE_SUPER : 0)
        | (view === "pane" ? LIVE_HEAD : 0);
      if (mask) scheduleLiveUpdates(mask);
    }
    return true;
  }
  function applyLiveSuper(rawSup, opts = {}) {
    return receiveSuperSnapshot(rawSup, opts);
  }
  async function silentRevalidateOnResume(reason = "visible") {
    if (document.hidden || isLoginVisible()) return;
    pendingSseResync = false;
    if (offlineBootPending) {
      offlineBootPending = false;
      boot();
      return;
    }
    if (!booted || cachePreAuth) return;
    const now = Date.now();
    if (resumeRevalidateInFlight) return resumeRevalidateInFlight;
    if (reason === "visible" && now - lastResumeRevalidateAt < 1000) return;
    lastResumeRevalidateAt = now;
    resumeRevalidateInFlight = (async () => {
      try {
        if (hydratedFromCache && !liveSuperSynced) {
          apiEtags.delete("super");
          apiEtags.delete("state");
        }
        const [supRes, stRes] = await Promise.allSettled([
          api("/api/super", { etagKey: "super", timeout: 12000 }),
          api("/api/state", { etagKey: "state", timeout: 12000 }),
        ]);
        if (isLoginVisible()) return;
        const gwErr = (supRes.status === "rejected" && supRes.reason?.gatewayAuth === true)
          ? supRes.reason
          : ((stRes.status === "rejected" && stRes.reason?.gatewayAuth === true) ? stRes.reason : null);
        if (gwErr) {
          if (tryAutoReloadOnGatewayAuth(gwErr)) return;
          if (hydratedFromCache && !liveSuperSynced) showGatewayAuthToast(gwErr);
        }
        const rawState = stRes.status === "fulfilled" ? stRes.value : null;
        const nextState = rawState && !rawState._notModified ? rawState : null;
        const rawSup = supRes.status === "fulfilled" ? supRes.value : null;
        let supUpToDate = !!(rawSup && rawSup._notModified);
        if (rawSup && !rawSup._notModified) {
          const wasCached = hydratedFromCache && !liveSuperSynced;
          if (receiveSuperSnapshot(rawSup, { fromCacheReconcile: wasCached, allowNotify: false, liveState: nextState })) {
            return;
          }
          supUpToDate = true;
        }
        if (supUpToDate && pendingResumeAnchor) {
          pendingResumeAnchor = false;
          if (view === "collie" && !document.hidden && !isMainChatObscuredForRead(true) && isUserRecentlyActive()) {
            maybeScheduleReadAtBottom({ deferCursor: true, allowVisibleTail: true });
          }
        }
        if (nextState) {
          receiveStateSnapshot(nextState, { render: true, cacheWrite: true });
        }
      } catch {
        // Keep existing DOM visible on catch-up error.
      } finally {
        resumeRevalidateInFlight = null;
      }
    })();
    return resumeRevalidateInFlight;
  }
  var lastSSEActivityAt = 0, lastFocusProbeAt = 0, sseWatchdogTimer = 0, sseEverOpened = false;
  const SSE_ZOMBIE_MS = 35000;
  const SSE_FOCUS_THROTTLE_MS = 3000;
  function ensureSSEWatchdog() {
    if (sseWatchdogTimer) return;
    sseWatchdogTimer = setInterval(() => {
      if (document.hidden || !booted || cachePreAuth || isLoginVisible()) return;
      if (!liveEv || liveEv.readyState === esClosedState() || (lastSSEActivityAt > 0 && Date.now() - lastSSEActivityAt > SSE_ZOMBIE_MS)) {
        resumeStream("watchdog");
      }
    }, 15000);
  }
  function buildMainEventsUrl() {
    const sseParams = new URLSearchParams();
    if (liveSuperSynced) {
      const supEtag = apiEtags.get("super");
      if (supEtag) sseParams.set("super_etag", supEtag);
    }
    const stEtag = apiEtags.get("state");
    if (stEtag && localState?.ok) sseParams.set("state_etag", stEtag);
    const sseQS = sseParams.toString();
    return sseQS ? `/api/events?${sseQS}` : "/api/events";
  }
  function expandMainSSESnapshot(evType, raw, lid) {
    if (evType !== "super" || typeof raw !== "string") return raw;
    try {
      const obj = JSON.parse(raw);
      if (!obj || typeof obj !== "object") return "";
      if ((obj.chat_revision || 0) !== (sup.chat_revision || 0)) return "";
      if (lid && apiEtags.get("super") && apiEtags.get("super") !== lid) return "";
      if (obj.pinned_unchanged) {
        if (!Array.isArray(sup.pinned)) return "";
        obj.pinned = sup.pinned;
      }
      if (obj.workers_unchanged || obj.workers_patch) {
        if (!Array.isArray(sup.workers)) return "";
        obj.workers = sup.workers;
      }
      if (obj.entries_unchanged) {
        if (!Array.isArray(sup.entries)) return "";
        if (cacheDeferredOlder.length) {
          obj.entries = [...cacheDeferredOlder, ...sup.entries];
          obj.earlier = !!cacheDeferredHasMore;
        } else {
          obj.entries = sup.entries;
        }
      }
      if (obj.topics_unchanged || obj.topics_patch) {
        if (!Array.isArray(sup.topics)) return "";
        obj.topics = sup.topics;
      }
      if (obj.threads_unchanged) {
        if (!Array.isArray(sup.threads)) return "";
        obj.threads = sup.threads;
      }
      if (obj.ended_worker_index_unchanged) {
        if (!Array.isArray(sup.ended_worker_index)) return "";
        obj.ended_worker_index = sup.ended_worker_index;
      }
      if (obj.topic_read_cursors_unchanged) {
        if (!sup?.topic_read_cursors || typeof sup.topic_read_cursors !== "object" || Array.isArray(sup.topic_read_cursors)) return "";
        obj.topic_read_cursors = sup.topic_read_cursors;
      }
      if (obj.ui_prefs_unchanged) {
        if (!sup?.ui_prefs || typeof sup.ui_prefs !== "object" || Array.isArray(sup.ui_prefs)) return "";
        obj.ui_prefs = sup.ui_prefs;
      }
      delete obj.pinned_unchanged;
      delete obj.workers_unchanged;
      delete obj.workers_patch;
      delete obj.entries_unchanged;
      delete obj.topics_unchanged;
      delete obj.topics_patch;
      delete obj.threads_unchanged;
      delete obj.ended_worker_index_unchanged;
      delete obj.topic_read_cursors_unchanged;
      delete obj.ui_prefs_unchanged;
      return JSON.stringify(obj);
    } catch {
      return "";
    }
  }
  function connect(opts = null) {
    if (liveEvRetryTimer) { clearTimeout(liveEvRetryTimer); liveEvRetryTimer = 0; }
    // When already attached to a live shared channel, avoid tearing down the
    // channel or bouncing Web Locks leadership on routine resume/reconnect.
    if (liveEv && liveEv._isShared && !liveEv.isClosed && !opts?.recreate) {
      if (liveEv.isSuspended) { lastSSEActivityAt = Date.now(); liveEv.resume(); }
      else if (opts?.force || liveEv.isLeader) liveEv.forceReconnect(true);
      else liveEv.probeLeader();
      ensureSSEWatchdog();
      return;
    }
    if (liveEv) {
      try { liveEv.close(); } catch {}
      liveEv = null;
    }
    const sseConnId = openSnapshotSseConnection();
    const ev = createSharedEventSource({
      channelKey: "main",
      eventTypes: ["ping", "super", "state", "quota", "resync"],
      buildUrl: buildMainEventsUrl,
      getEtags: () => ({
        super: liveSuperSynced ? (apiEtags.get("super") || "") : "",
        state: localState?.ok ? (apiEtags.get("state") || "") : "",
        quota: lastQuotaEtag,
      }),
      expandSnapshot: expandMainSSESnapshot,
      onNeedResync: (reason) => {
        if (isLoginVisible() || !booted || cachePreAuth) return;
        if (document.hidden) {
          pendingSseResync = true;
          return;
        }
        silentRevalidateOnResume(reason || "sse-sync");
      },
    });
    let lastSuperRaw = "", lastStateRaw = "", evHadError = false;
    let resyncInFlight = false, resyncTimer = 0, resyncLastAt = 0, resyncFailStreak = 0;
    let resyncLastAppliedKey = "", resyncPending = null;
    const clearResyncTimer = () => {
      if (resyncTimer) { clearTimeout(resyncTimer); resyncTimer = 0; }
    };
    const isResyncAlreadySynced = (target, etag) => {
      if (!etag) return false;
      if (target === "super") return liveSuperSynced && apiEtags.get("super") === etag;
      if (target === "state") return !!localState?.ok && apiEtags.get("state") === etag;
      return false;
    };
    const runSnapshotResync = async (target, etag) => {
      if (liveEv !== ev || sseConnId !== snapshotActiveSseConnId) return;
      if (isLoginVisible() || !booted || cachePreAuth) return;
      if (document.hidden) { pendingSseResync = true; return; }
      if (isResyncAlreadySynced(target, etag)) return;
      if (resyncInFlight) {
        resyncPending = { target, etag };
        return;
      }
      resyncInFlight = true;
      resyncLastAt = Date.now();
      const key = `${target}:${etag}`;
      let ok = false;
      try {
        if (target === "super") {
          const rawSup = await api("/api/super", { etagKey: "super", timeout: 12000 });
          if (liveEv !== ev || isLoginVisible()) return;
          if (rawSup && !rawSup._notModified) {
            const wasCached = hydratedFromCache && !liveSuperSynced;
            receiveSuperSnapshot(rawSup, { fromCacheReconcile: wasCached, allowNotify: false });
          }
          ok = true;
        } else if (target === "state") {
          const rawState = await api("/api/state", { etagKey: "state", timeout: 12000 });
          if (liveEv !== ev || isLoginVisible()) return;
          if (rawState && !rawState._notModified) {
            receiveStateSnapshot(rawState, { render: true, cacheWrite: true });
          }
          ok = true;
        } else if (target === "quota") {
          const rawQuota = await api("/api/quota", { timeout: 12000 });
          if (liveEv !== ev || isLoginVisible()) return;
          if (rawQuota) {
            lastQuotaEtag = sseDataTag(JSON.stringify(rawQuota));
            try {
              if (typeof handleQuotaSSEEvent === "function") handleQuotaSSEEvent(rawQuota);
              else window.__collieQuota?.onEvent?.(rawQuota);
            } catch {}
          }
          ok = true;
        } else {
          await silentRevalidateOnResume("sse-resync");
          ok = true;
        }
      } catch (err) {
        if (err?.gatewayAuth === true && tryAutoReloadOnGatewayAuth(err)) return;
        resyncFailStreak = Math.min(resyncFailStreak + 1, 4);
      } finally {
        resyncInFlight = false;
        if (ok) {
          resyncFailStreak = 0;
          if (etag) resyncLastAppliedKey = key;
        }
        if (resyncPending && liveEv === ev && !isLoginVisible() && !document.hidden) {
          const next = resyncPending;
          resyncPending = null;
          if (!isResyncAlreadySynced(next.target, next.etag)) {
            scheduleSnapshotResync(next.target, next.etag);
          }
        }
      }
    };
    const scheduleSnapshotResync = (target, etag) => {
      if (liveEv !== ev || sseConnId !== snapshotActiveSseConnId) return;
      if (isLoginVisible() || !booted || cachePreAuth) return;
      if (document.hidden) { pendingSseResync = true; return; }
      if (isResyncAlreadySynced(target, etag)) return;
      const key = `${target}:${etag}`;
      const minGap = resyncFailStreak > 0 ? Math.min(15000, 1500 * Math.pow(2, resyncFailStreak - 1)) : 1000;
      const elapsed = Date.now() - resyncLastAt;
      if (etag && key === resyncLastAppliedKey && elapsed < 5000) return;
      if (resyncInFlight) {
        resyncPending = { target, etag };
        return;
      }
      if (elapsed < minGap) {
        resyncPending = { target, etag };
        if (!resyncTimer) {
          resyncTimer = setTimeout(() => {
            resyncTimer = 0;
            const next = resyncPending;
            resyncPending = null;
            if (next) void runSnapshotResync(next.target, next.etag);
          }, minGap - elapsed);
        }
        return;
      }
      clearResyncTimer();
      void runSnapshotResync(target, etag);
    };
    const touchSSE = () => {
      if (liveEv === ev) {
        lastSSEActivityAt = Date.now();
        setSseStreamOffline(false);
      }
    };
    ev.addEventListener("ping", touchSSE);
    ev.addEventListener("resync", (e) => {
      if (liveEv !== ev || sseConnId !== snapshotActiveSseConnId) return;
      touchSSE();
      let info = null;
      try { info = JSON.parse(e.data || "{}"); } catch {}
      const target = typeof info?.event === "string" ? info.event : "";
      const etag = String(info?.etag || e.lastEventId || "");
      scheduleSnapshotResync(target, etag);
    });
    ev.addEventListener("super", (e) => {
      if (liveEv !== ev || sseConnId !== snapshotActiveSseConnId) return;
      touchSSE();
      const etag = e.lastEventId ? String(e.lastEventId) : "";
      if (e.data === lastSuperRaw && snapshotChannels.super.lastAppliedSource === "sse") {
        acknowledgeSameSseSnapshot("super", { sseConnId, etag });
        if (pendingResumeAnchor) pendingResumeAnchor = false;
        return;
      }
      let parsed;
      try { parsed = JSON.parse(e.data); } catch { return; }
      const prevSum = JSON.stringify(sup.integrations_summary || null);
      const prevPeerSum = JSON.stringify(sup.peers_summary || null);
      const prevPlugSum = JSON.stringify(sup.plugins_summary || null);
      const prevInboxKey = `${sup.queued}:${(sup.entries || []).length}:${sup.entries?.[sup.entries.length - 1]?.id || ""}`;
      const prevTimersKey = `${sup.timers_count ?? ""}:${sup.follow?.next || ""}`;
      const wasCached = hydratedFromCache && !liveSuperSynced;
      if (!receiveSuperSnapshot(parsed, { source: "sse", sseConnId, etag, fromCacheReconcile: wasCached, allowNotify: !wasCached })) {
        return;
      }
      lastSuperRaw = e.data;
      const nextPeerSum = JSON.stringify(sup.peers_summary || null);
      const nextPlugSum = JSON.stringify(sup.plugins_summary || null);
      if (intModal?.open && intModalKind === "peers" && intModalDraft && nextPeerSum !== prevPeerSum) {
        refreshPeerModalData();
      }
      if (view === "auto" && autoTab === "integrations") {
        const nextSum = JSON.stringify(sup.integrations_summary || null);
        if (nextSum !== prevSum || nextPeerSum !== prevPeerSum) {
          if (!$("#int-modal")?.open) loadAuto();
          else if (intModalKind === "feishu" && intModalDraft && nextSum !== prevSum) refreshFeishuModalHealth();
        } else if (nextPlugSum !== prevPlugSum && !$("#int-modal")?.open) {
          if (intPayload) fetchAutoPlugins();
          else loadAuto();
        }
      } else if (nextPlugSum !== prevPlugSum) {
        syncPluginsOnSummaryChange();
      }
      if (view === "auto" && autoTab === "inbox") {
        const nextInboxKey = `${sup.queued}:${(sup.entries || []).length}:${sup.entries?.[sup.entries.length - 1]?.id || ""}`;
        if (nextInboxKey !== prevInboxKey) loadAuto();
      }
      if (view === "auto" && autoTab === "timers") {
        const nextTimersKey = `${sup.timers_count ?? ""}:${sup.follow?.next || ""}`;
        const autoBody = $("#auto-body");
        if (nextTimersKey !== prevTimersKey && !$("#timer-modal")?.open && !(pickOpen && autoBody?.contains?.(pickOpen))) {
          loadAuto();
        }
      }
    });
    ev.addEventListener("state", (e) => {
      if (liveEv !== ev || sseConnId !== snapshotActiveSseConnId) return;
      touchSSE();
      const etag = e.lastEventId ? String(e.lastEventId) : "";
      if (e.data === lastStateRaw && snapshotChannels.state.lastAppliedSource === "sse") {
        acknowledgeSameSseSnapshot("state", { sseConnId, etag });
        return;
      }
      let parsed;
      try { parsed = JSON.parse(e.data); } catch { return; }
      if (!receiveStateSnapshot(parsed, { source: "sse", sseConnId, etag, notify: true, render: true, cacheWrite: true })) {
        return;
      }
      lastStateRaw = e.data;
    });
    ev.addEventListener("quota", (e) => {
      if (liveEv !== ev || sseConnId !== snapshotActiveSseConnId) return;
      touchSSE();
      let parsed;
      try { parsed = JSON.parse(e.data); } catch { return; }
      lastQuotaEtag = sseDataTag(e.data);
      try {
        if (typeof handleQuotaSSEEvent === "function") handleQuotaSSEEvent(parsed);
        else window.__collieQuota?.onEvent?.(parsed);
      } catch {}
    });
    ev.onopen = () => {
      if (liveEv !== ev) return;
      const wasReconnect = evHadError || sseEverOpened;
      evHadError = false;
      sseEverOpened = true;
      liveEvRetryAttempt = 0;
      lastSSEActivityAt = Date.now();
      clearTimeout(liveEvOfflineTimer);
      liveEvOfflineTimer = 0;
      setConnDotState(true);
      setSseStreamOffline(false);
      if (typeof retryBrokenThumbs === "function") retryBrokenThumbs("sse-open");
      if (!window.__collieDemo) {
        const activeUpd = typeof hubUpdatePhase === "function" && (hubUpdatePhase() === "queued" || hubUpdatePhase() === "restarting");
        void checkUpdates(wasReconnect || activeUpd ? undefined : { minAgeMs: 5000 });
      }
    };
    ev.onerror = async () => {
      if (liveEv !== ev) return;
      evHadError = true;
      if (!liveEvOfflineTimer) {
        liveEvOfflineTimer = setTimeout(() => {
          liveEvOfflineTimer = 0;
          if (!isLoginVisible() && liveEv?.readyState !== esOpenState()) {
            setConnDotState(false);
            setSseStreamOffline(true);
          }
        }, 2000);
      }
      // Arm resume anchor even during CONNECTING auto-reconnect so unread arriving
      // across a brief hub restart/hot-swap re-anchors instead of sticking to bottom.
      if (!document.hidden) armResumeAnchor();
      // Only Leader (or direct mode) probes /api/session on transient CONNECTING blips;
      // Followers still check session if the stream transitions permanently to CLOSED.
      if (!ev.isSharedFollower || ev.readyState === esClosedState()) {
        try {
          await api("/api/session", { timeout: 1500 });
        } catch (err) {
          if (err?.gatewayAuth === true && tryAutoReloadOnGatewayAuth(err)) return;
        }
      }
      if (isLoginVisible() || liveEv !== ev) return;
      // Reconnect permanently closed EventSource with backoff. Visible Followers
      // schedule a slightly staggered non-force nudge so a hidden Leader recovers
      // cleanly without bypassing backoff or causing a reconnect storm.
      if (ev.readyState === esClosedState() && liveEv === ev && !liveEvRetryTimer) {
        const phase = hubUpdatePhase();
        const base = phase === "restarting" || phase === "queued" ? 500 : 2000;
        const delay = Math.min(15000, base * Math.pow(2, Math.min(liveEvRetryAttempt, 3))) + (ev.isSharedFollower ? 300 : 0);
        liveEvRetryAttempt++;
        liveEvRetryTimer = setTimeout(() => {
          liveEvRetryTimer = 0;
          if (liveEv === ev && !isLoginVisible() && !document.hidden) {
            armResumeAnchor();
            if (ev._isShared) ev.forceReconnect(ev.isLeader);
            else connect();
          }
        }, delay);
      }
    };
    liveEv = ev;
    lastSSEActivityAt = Date.now();
    ensureSSEWatchdog();
    if (document.hidden) scheduleBgAuxStreamRelease();
  }
  addEventListener("pagehide", teardownLiveStreams);
  document.addEventListener("visibilitychange", () => {
    syncAnimPowerState();
    const wdTh = $("#wd-thread");
    const mainTh = $("#thread");
    if (document.hidden) {
      cancelLoginSelfHeal();
      stopTlLiveTicker(wdTh);
      stopTlLiveTicker(mainTh);
      stopSuperWorkingRotate();
      stopRouterHealthTick();
      stopPhrasePreview();
      lastHiddenAt = Date.now();
      scheduleBgAuxStreamRelease();
      flushSnapCacheWrite();
      return;
    }
    cancelBgAuxStreamRelease();
    if (wdTh?._hasRunningStep && !$("#worker-drawer")?.hidden) syncTlLiveTicker(wdTh);
    if (mainTh?._hasRunningStep && view === "pane") syncTlLiveTicker(mainTh);
    if (superWorkingTurnActive && view === "collie") scheduleSuperWorkingRotate();
    resumeRouterHealthTickIfActive();
    syncPhrasePreviewForVisibility();
    if (isLoginVisible()) {
      trySelfHealFromLogin();
      return;
    }
    if (!$("#login")?.hidden) return;
    const hiddenMs = lastHiddenAt ? (Date.now() - lastHiddenAt) : 0;
    lastHiddenAt = 0;
    if (offlineBootPending || (!booted && !cachePreAuth && !bootInFlight && $("#app")?.hidden)) {
      cancelBootRetry();
      boot();
      return;
    }
    if (!booted || cachePreAuth) return;
    if (sessionRecoverTimer) {
      cancelSessionAutoRecover();
      scheduleSessionAutoRecover();
    }
    const resumedMain = resumeBgSharedStreams();
    const now = Date.now();
    const evHealthy = isMainSSEHealthy(now);
    const sharedFollowerHealthy = !!(liveEv?.isSharedFollower && evHealthy);
    const needReconnect = resumedMain || !evHealthy || (hiddenMs >= RESUME_SSE_RECYCLE_MS && !sharedFollowerHealthy);
    const needRevalidate = needReconnect || pendingSseResync || (hydratedFromCache && !liveSuperSynced);
    if (needRevalidate) armResumeAnchor();
    if (needReconnect) {
      if (!resumedMain) connect();
      else ensureSSEWatchdog();
    } else if (sharedFollowerHealthy && hiddenMs >= 3000) {
      liveEv.probeLeader();
    }
    reconnectActiveAuxStreams(needReconnect);
    if (needRevalidate) {
      silentRevalidateOnResume("visible");
    }
    if (!isHubDisconnected() && typeof retryBrokenThumbs === "function") {
      retryBrokenThumbs("visible");
    }
    if (hiddenMs >= 12000) {
      loadExternal({ minIntervalMs: 12000 });
      loadHistory({ minIntervalMs: 12000 });
    }
  });
  const bindResumeEv = (name, guard) => addEventListener(name, (ev) => {
    if (guard && !guard(ev)) return;
    if (isLoginVisible()) { trySelfHealFromLogin(); return; }
    if (!$("#login")?.hidden) return;
    if (offlineBootPending || (!booted && !cachePreAuth && !bootInFlight && $("#app")?.hidden)) { cancelBootRetry(); boot(); return; }
    if (booted && !cachePreAuth) resumeStream(name, { force: true });
  });
  bindResumeEv("pageshow", (ev) => !!ev?.persisted);
  bindResumeEv("online", () => !document.hidden);
  addEventListener("focus", () => {
    if (document.hidden) return;
    const now = Date.now();
    if (isLoginVisible()) {
      if (now - lastLoginFocusHealAt < SSE_FOCUS_THROTTLE_MS) return;
      lastLoginFocusHealAt = now;
      trySelfHealFromLogin();
      return;
    }
    if (!$("#login")?.hidden) return;
    if (offlineBootPending || (!booted && !cachePreAuth && !bootInFlight && $("#app")?.hidden)) {
      if (now - lastFocusProbeAt < SSE_FOCUS_THROTTLE_MS) return;
      lastFocusProbeAt = now;
      cancelBootRetry();
      boot();
      return;
    }
    if (!booted || cachePreAuth) return;
    if (now - lastFocusProbeAt < SSE_FOCUS_THROTTLE_MS) return;
    lastFocusProbeAt = now;
    if (!isMainSSEHealthy(now)) resumeStream("focus");
  });
  const inPlaceAnimSeen = new Set();
  const justSentInPlace = new Set();
  const justSentInPlaceTimers = new Map();
  const justSentInPlaceAliases = new Map();
  const pendingSayTimers = new Map();
  function clearPendingSayTimer(localId) {
    if (!localId) return;
    const tid = pendingSayTimers.get(localId);
    if (tid) {
      clearTimeout(tid);
      pendingSayTimers.delete(localId);
    }
  }
  syncAnimPowerState();

  // Mark finished or errored pane seen across devices via server /api/seen.
  const seenAt = new Map();
  function markPaneSeen(paneId) {
    if (!paneId || document.hidden) return;
    const av = (state.agents || []).find((a) => a.pane_id === paneId);
    if (!av) return;
    const st = effectiveAgentStatus(av);
    if (st !== "done" && st !== "error") return;
    if (st === "error" && av.seen) return;
    if (st === "done") {
      if (av.status === "done") av.status = "idle";
      const supW = findWorkerForAgent(av);
      if (supW && supW.status === "done") supW.status = "idle";
    } else if (st === "error") {
      av.seen = true;
    }
    const now = Date.now();
    if (now - (seenAt.get(paneId) || 0) < 3000) return;
    seenAt.set(paneId, now);
    api("/api/seen", { body: { pane: paneId } }).catch(() => {});
  }
  function markSeen(v) {
    if (!v || !v.pane_id) return;
    markPaneSeen(v.pane_id);
  }
  document.addEventListener("visibilitychange", () => { if (view === "pane" && current) markPaneSeen(current); });

