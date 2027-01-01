  // ───────────────────────────── boot
  function stripLarkJumpParams() {
    if (!location.search) return;
    const q = new URLSearchParams(location.search);
    let dirty = false;
    for (const k of ["lk_mobile_jump_to_browser", "lk_jump_to_browser"]) {
      if (q.has(k)) { q.delete(k); dirty = true; }
    }
    if (!dirty) return;
    const rest = q.toString();
    history.replaceState(history.state, "", location.pathname + (rest ? "?" + rest : "") + location.hash);
  }
  function capturePeerInviteFromURL() {
    let found = "";
    let nextSearch = location.search;
    let nextHash = location.hash;
    let dirty = false;
    if (location.search) {
      const q = new URLSearchParams(location.search);
      if (q.has("peer_invite")) {
        found = String(q.get("peer_invite") || "").trim();
        q.delete("peer_invite");
        const rest = q.toString();
        nextSearch = rest ? "?" + rest : "";
        dirty = true;
      }
    }
    if (!found && location.hash) {
      const m = /^#(?:\/)?peer_invite=(.+)$/i.exec(location.hash);
      if (m) {
        try { found = decodeURIComponent(m[1]).trim(); } catch { found = m[1].trim(); }
        nextHash = "";
        dirty = true;
      }
    }
    if (dirty) {
      history.replaceState(history.state, "", location.pathname + nextSearch + nextHash);
    }
    if (found) {
      const norm = extractPeerInviteCode(found);
      found = isCanonicalPeerInvite(norm) ? norm : found;
      pendingPeerInvite = found;
    }
    return found;
  }
  addEventListener("hashchange", () => {
    const inv = capturePeerInviteFromURL();
    if (inv && booted && !isLoginVisible()) {
      pendingPeerInvite = "";
      openPeerModal("add", { sub: "scan", inviteRaw: inv, refresh: true });
    }
  });
  var _sideHydrateRevealTimer = 0;
  function clearSideHydrating() {
    if (_sideHydrateRevealTimer) { clearTimeout(_sideHydrateRevealTimer); _sideHydrateRevealTimer = 0; }
    const sc = $(".side-scroll");
    if (sc?.classList) sc.classList.remove("is-side-hydrating", "is-side-reveal");
  }
  async function boot() {
    if (bootInFlight) return bootInFlight;
    const run = _runBoot().finally(() => {
      if (bootInFlight === run) bootInFlight = null;
    });
    bootInFlight = run;
    return run;
  }
  async function _runBoot() {
    let paintedFromCache = false;
    let swrDeferredMobColdLanding = false;
    try {
    clearSideHydrating();
    if (typeof canTransitionDisplay === "function") canTransitionDisplay();
    if (typeof clearNotebookColdHydrating === "function") clearNotebookColdHydrating(false);
    restoreGatewayAuthHashFromSession();
    stripLarkJumpParams();
    capturePeerInviteFromURL();
    captureReturnHubFromURL();
    const q = new URLSearchParams(location.search);
    const t = q.get("t"), code = q.get("pair");
    const hasAuthParam = !!(t || code);

    // SWR instant paint from cached local snapshot.
    if (!hasAuthParam && !liveSuperSynced && !sup.entries.length) {
      const snap = readSnapCache();
      if (snap?.sup) {
        cachePreAuth = true;
        hydratedFromCache = true;
        userScrolledSinceCacheHydrate = false;
        collieUserGestureSinceHydrate = false;
        sup = normSup(snap.sup, { skipSpill: true, hydrating: true });
        if (snap.state) setLocalState(snap.state);
        cachedUnreadFirstId = computeUnreadInfo(sup.entries, readCursorId).firstUnreadId || "";
        syncCollieNotifyWatermark(sup.entries, false);
        $("#login").hidden = true;
        $("#app").hidden = false;
        const recentEl = $("#recent-list");
        const savedRecentH = Number(store.get("recentListH", 0)) || 0;
        if (recentEl?.style && savedRecentH > 0 && savedRecentH <= 600) {
          recentEl.style.minHeight = `${Math.round(savedRecentH)}px`;
        }
        setMode(mode);
        const swrHadEmptyHash = narrow() && (!location.hash || location.hash === "#/");
        const swrHadMobLast = !!String(store.get("mobLast", "") || "").trim();
        booted = false;
        view = undefined;
        route();
        booted = true;
        if (swrHadEmptyHash && !swrHadMobLast && !view) swrDeferredMobColdLanding = true;
        paintedFromCache = true;
        cancelBootWatchdog();
      }
    }

    if (hasAuthParam) {
      q.delete("t"); q.delete("pair"); q.delete("from_hub"); q.delete("from_name");
      const rest = q.toString();
      history.replaceState(history.state, "", location.pathname + (rest ? "?" + rest : "") + location.hash);
      const isAccountSwitch = !!(code || (t && t.trim() !== authBackup.get()));
      if (isAccountSwitch) clearSnapCache();
      let authRedirect = "";
      try { authRedirect = (code ? await pair(code) : await login(t)) || ""; }
      catch (err) {
        if (code) {
          loginPairFailed = true;
          $("#login-error").textContent = err.message;
        }
      }
      if (maybeRedirectToDefaultPlugin(authRedirect)) return;
    }

    await api("/api/session", { timeout: 8000 });
    cancelBootRetry();
    cancelSessionAutoRecover();
    cancelLoginSelfHeal();
    hideBootOfflineOverlay();
    cachePreAuth = false;
    if (paintedFromCache) {
      try { if (typeof observeThumbs === "function") observeThumbs($("#super-thread")); } catch {}
      try { if (typeof observeVideos === "function") observeVideos($("#super-thread")); } catch {}
      if (view === "collie") {
        try { if (typeof syncTopicStageUI === "function") syncTopicStageUI(); } catch {}
      }
    }
    offlineBootPending = false;
    loginPairFailed = false;
    $("#login-error").textContent = "";
    syncLoginTip();

    const seqBeforeFetch = loginSeq;
    let stateSettled = false;
    let liveSt = null;
    const bootAutoTab = parseAutoHashTab(location.hash);
    if (bootAutoTab) { autoTab = bootAutoTab; store.set("autoTab", autoTab); }
    if (location.hash === "#/auto" || location.hash.startsWith("#/auto?") || (!location.hash && !narrow() && store.get("last", "#/collie") === "#/auto")) {
      if (autoTab === "integrations") warmAutoIntegrations();
      else if (autoTab === "settings") fetchSettingsCached().catch(() => null);
    } else if (location.hash === "#/prefs" || location.hash.startsWith("#/prefs?") || (!location.hash && !narrow() && store.get("last", "#/collie") === "#/prefs")) {
      fetchSettingsCached().catch(() => null);
    }
    apiEtags.delete("super");
    apiEtags.delete("state");
    const initialMobLast = String(store.get("mobLast", "") || "").trim();
    const needEarlyMobRelayProbe = narrow() && (!location.hash || location.hash === "#/") && !initialMobLast && (!paintedFromCache || swrDeferredMobColdLanding);
    const earlyExtBootP = needEarlyMobRelayProbe ? loadExternal() : null;
    const superP = api("/api/super", { etagKey: "super", timeout: 12000 }).then((r) => (r && !r._notModified ? r : null));
    loadAgentPlugins("").then((rec) => {
      if ((rec?.plugins || []).length) {
        renderSide();
        renderTarget();
        renderCollieHead();
      }
    }).catch(() => {});
    const stateP = api("/api/state", { etagKey: "state", timeout: 12000 }).then((v) => {
      stateSettled = true;
      liveSt = (v && !v._notModified) ? v : null;
      return liveSt;
    }).catch(() => {
      stateSettled = true;
      return null;
    });
    const liveSup = await superP;
    if (loginSeq !== seqBeforeFetch) return;
    if (liveSup?.plugins_summary) {
      if ((liveSup.plugins_summary.total || 0) > 0 && !pluginsPayload) {
        fetchAutoPlugins();
      } else if (!liveSup.plugins_summary.total && typeof clearSidePluginsCache === "function") {
        clearSidePluginsCache();
      }
    }
    if (!stateSettled) {
      await Promise.race([stateP, new Promise((r) => setTimeout(r, 40))]);
      if (loginSeq !== seqBeforeFetch) return;
    }

    if (paintedFromCache) {
      clearSideHydrating();
      if (typeof clearNotebookColdHydrating === "function") clearNotebookColdHydrating(false);
      if (liveSup) {
        applyLiveSuper(liveSup, { fromCacheReconcile: true, allowNotify: false, liveState: liveSt });
      } else if (liveSt) {
        setLocalState(liveSt);
        renderSide();
        if (view === "collie") renderSuper({ noEnterAnim: true });
        scheduleSnapCacheWrite();
      }
      if (!stateSettled) {
        stateP.then((lateSt) => {
          if (!lateSt || loginSeq !== seqBeforeFetch) return;
          setLocalState(lateSt);
          scheduleLiveUpdates(LIVE_SIDE | LIVE_UPDATE_ENTRY | (view === "pane" ? LIVE_HEAD : 0) | (view === "collie" ? LIVE_SUPER : 0));
          scheduleSnapCacheWrite();
        });
      }
      connect();
      initQuotaIfLoaded();
      loadHubs();
      checkUpdates();
      if (view === "collie") {
        collieBgHydrated = true;
        renderTarget(true);
        if (typeof pendingOpenToday !== "undefined" && pendingOpenToday && typeof enterTodayView === "function") {
          const wantToday = pendingOpenToday;
          pendingOpenToday = null;
          enterTodayView(wantToday.date || "", { skipHash: true, immediate: true });
        } else {
          loadNotebook(false);
          if (typeof syncTopicStageUI === "function") syncTopicStageUI();
        }
      } else if (view) {
        view = undefined;
        route();
      } else if (swrDeferredMobColdLanding && narrow() && (!location.hash || location.hash === "#/")) {
        if (typeof hasMobileTodayContent === "function" && !hasMobileTodayContent()
          && typeof hasMobileRelaySessions === "function" && !hasMobileRelaySessions()) {
          const waits = [earlyExtBootP].filter(Boolean);
          if (!stateSettled) waits.push(stateP);
          if (waits.length) {
            await Promise.race([Promise.allSettled(waits), new Promise((r) => setTimeout(r, 150))]);
            if (loginSeq !== seqBeforeFetch) return;
            if (liveSt && !state.ok) setLocalState(liveSt);
          }
        }
        const liveDest = typeof resolveMobileColdLandingHash === "function" ? resolveMobileColdLandingHash() : "";
        if (liveDest) {
          booted = false;
          view = undefined;
          route();
          booted = true;
        } else if (typeof hasMobileRelaySessions === "function" && hasMobileRelaySessions() && typeof expandMobileEngineeringGroups === "function") {
          expandMobileEngineeringGroups();
          renderSide();
        }
      }
    } else {
      if (liveSup) {
        applyLiveSuper(liveSup, { skipRender: true, allowNotify: false, liveState: liveSt });
      } else if (liveSt) {
        setLocalState(liveSt);
        scheduleSnapCacheWrite();
      }
      if (!stateSettled && narrow() && (!location.hash || location.hash === "#/") && initialMobLast.startsWith("#/p/")) {
        await Promise.race([stateP, new Promise((r) => setTimeout(r, 150))]);
        if (loginSeq !== seqBeforeFetch) return;
        if (liveSt && !state.ok) setLocalState(liveSt);
      }
      if (needEarlyMobRelayProbe && typeof hasMobileTodayContent === "function" && !hasMobileTodayContent()
        && typeof hasMobileRelaySessions === "function" && !hasMobileRelaySessions()) {
        const waits = [earlyExtBootP].filter(Boolean);
        if (!stateSettled) waits.push(stateP);
        if (waits.length) {
          await Promise.race([Promise.allSettled(waits), new Promise((r) => setTimeout(r, 150))]);
          if (loginSeq !== seqBeforeFetch) return;
          if (liveSt && !state.ok) setLocalState(liveSt);
        }
      }
      if (!stateSettled) {
        stateP.then((lateSt) => {
          if (!lateSt || loginSeq !== seqBeforeFetch) return;
          setLocalState(lateSt);
          scheduleLiveUpdates(LIVE_SIDE | LIVE_UPDATE_ENTRY | (view === "pane" ? LIVE_HEAD : 0) | (view === "collie" ? LIVE_SUPER : 0));
          scheduleSnapCacheWrite();
        });
      }
      loadHubs();
      checkUpdates();
      const sideScrollEl = $(".side-scroll");
      if (sideScrollEl && (!stateSettled || (!ext.length && !hist.length))) {
        sideScrollEl.classList.add("is-side-hydrating");
      } else {
        clearSideHydrating();
      }
      $("#login").hidden = true;
      $("#app").hidden = false;
      setMode(mode);
      connect();
      initQuotaIfLoaded();
      booted = false;
      view = undefined;
      route();
      booted = true;
      cancelBootWatchdog();
    }
    scheduleAutoWarmup();
    const extBootP = earlyExtBootP || loadExternal();
    clearInterval(extTimer);
    const histBootP = loadHistory();
    if (typeof flushDeferredTodayWarmAfterBoot === "function") {
      const todayWaiters = [extBootP, histBootP, typeof settingsWarmPromise !== "undefined" ? settingsWarmPromise : null].filter(Boolean);
      Promise.race([
        todayWaiters.length ? Promise.allSettled(todayWaiters) : Promise.resolve(),
        new Promise((r) => setTimeout(r, 1200)),
      ]).then(() => {
        if (loginSeq !== seqBeforeFetch) return;
        flushDeferredTodayWarmAfterBoot();
      });
    }
    Promise.allSettled([extBootP, histBootP]).then(() => {
      if (loginSeq !== seqBeforeFetch) return;
      const settleRecentH = () => {
        if (loginSeq !== seqBeforeFetch) return;
        const rl = $("#recent-list");
        if (!rl) return;
        if (rl.style?.minHeight) rl.style.minHeight = "";
        if (!narrow() && rl.offsetHeight > 0 && rl.offsetHeight <= 600) {
          store.set("recentListH", Math.round(rl.offsetHeight));
        }
      };
      if (typeof requestAnimationFrame === "function") requestAnimationFrame(settleRecentH);
      else settleRecentH();
    });
    if ($(".side-scroll")?.classList?.contains("is-side-hydrating")) {
      if (_sideHydrateRevealTimer) { clearTimeout(_sideHydrateRevealTimer); _sideHydrateRevealTimer = 0; }
      const finishSideHydration = () => {
        if (_sideHydrateRevealTimer) { clearTimeout(_sideHydrateRevealTimer); _sideHydrateRevealTimer = 0; }
        if (loginSeq !== seqBeforeFetch) return;
        const sc = $(".side-scroll");
        if (!sc || !sc.classList?.contains("is-side-hydrating")) return;
        try { renderSide(); } catch {}
        sc.classList.remove("is-side-hydrating");
        if (gmLive()) {
          sc.classList.add("is-side-reveal");
          setTimeout(() => { sc.classList?.remove("is-side-reveal"); }, 220);
        }
      };
      _sideHydrateRevealTimer = setTimeout(finishSideHydration, 450);
      Promise.allSettled([stateP, extBootP, histBootP]).then(() => {
        if (loginSeq !== seqBeforeFetch) return;
        if (typeof requestAnimationFrame === "function") requestAnimationFrame(finishSideHydration);
        else finishSideHydration();
      });
    }
    // Load custom identity, UI preferences (if not already delivered via /api/super), & peer avatars asynchronously.
    loadIdentity();
    if (typeof loadUIPrefs === "function" && !uiPrefsSynced) loadUIPrefs();
    loadPeerAvatarMap();
    // Poll external sessions / history only while visible and the sidebar (or ext view) is actually open.
    const isExtPollVisible = () => {
      if (view === "ext") return true;
      const w = vpWidth();
      if (w <= 760) return !document.body?.classList?.contains("show-main") || (typeof mobDrawerOpen !== "undefined" && !!mobDrawerOpen);
      if (isOverlaySidebarViewport()) return !!sideOverlayOpen;
      return !sideCollapsed && !$("#app")?.classList?.contains("side-collapsed");
    };
    let tick = 0;
    extTimer = setInterval(() => {
      if (isLoginVisible() || document.hidden || !isExtPollVisible()) return;
      loadExternal();
      if (++tick % 3 === 0) loadHistory();
    }, 12000);
    offerLocalApp();
    if (pendingPeerInvite) {
      const rawInv = pendingPeerInvite;
      pendingPeerInvite = "";
      openPeerModal("add", { sub: "scan", inviteRaw: rawInv, refresh: true });
    }
    } catch (err) {
      cachePreAuth = false;
      if (isLoginVisible()) return;
      const isNetOrHttp = Boolean(err?.transient || typeof err?.status === "number");
      if (!paintedFromCache && hydratedFromCache && !liveSuperSynced && !isNetOrHttp) {
        try { clearSnapCache(); resetCachedHydration(); } catch {}
      }
      offlineBootPending = true;
      setConnDotState(false);
      if (!$("#app")?.hidden && (paintedFromCache || booted)) {
        if (err?.gatewayAuth === true) showGatewayAuthToast(err);
        else if (view === "collie" && err?.status !== 401 && err?.status !== 403) {
          try { if (typeof syncTopicStageUI === "function") syncTopicStageUI(); } catch {}
        }
      } else {
        if (!booted && $("#app")) $("#app").hidden = true;
        showBootOfflineOverlay(err?.message, { gatewayAuth: err?.gatewayAuth === true, reload: err?.gatewayAuth === true || !isNetOrHttp });
        if (isBootRootsHidden() && !(document.getElementById?.("boot-offline") && !document.getElementById("boot-offline").hidden)) {
          try { window.__collieBootWatchdog?.fire?.(); } catch {}
        }
      }
      if (isNetOrHttp) scheduleBootRetry();
    }
  }

