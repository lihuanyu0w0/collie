  var quotaLoadPromise = null, quotaScriptPromise = null, quotaOpenSeq = 0, quotaInited = false, quotaPendingEvent = null;
  function qLitePick(snap, ctx, reqKind) {
    if (reqKind && !ctx?.kind) return null;
    if (snap.trigger && (!ctx?.source || ctx.source === "router")) return snap.trigger;
    const as = snap.agents || [], ag = (ctx?.kind && as.find((a) => a?.status === "ok" && a.kind === ctx.kind)) || as.find((a) => a?.status === "ok");
    let min = 101;
    for (const p of ag?.pools || []) for (const w of p.windows || []) min = Math.min(min, w.over ? 0 : Math.max(0, Math.round(w.remaining_pct ?? 101)));
    return min > 100 ? null : { min, level: !min ? "exhausted" : min < 20 ? "low" : "normal", kind: ag.kind || "", fallback: !!(ctx?.kind && ag.kind !== ctx.kind) };
  }
  function renderQuotaTriggersLite() {
    if (quotaInited && window.__collieQuota?.syncTriggers) return;
    const snap = quotaPendingEvent, rt = sup?.router;
    const sum = snap ? qLitePick(snap, resolveActiveQuotaContext())
      : (rt?.error?.code === "quota" ? { min: 0, level: "exhausted", kind: rt.quota_kind || rt.kind || "" } : null);
    const dSum = snap && composerDispatchBarEnabled() ? (snap.dispatch_trigger || qLitePick(snap, resolveDispatchQuotaContext(), 1)) : null;
    const show = !!sum, lv = sum?.level || "", fb = !!sum?.fallback, pct = show ? `${sum.min}%` : "";
    const tip = `${tx("quota.title", "")}${show ? ` · ${sum.kind ? sum.kind + " " : ""}${pct}` : ""}`;
    const setLv = (el, on, l) => { el.classList.toggle("is-low", on && l === "low"); el.classList.toggle("is-exhausted", on && l === "exhausted"); };
    const set = (el, on, l, txt, t) => { if (!el) return; el.hidden = !on; setLv(el, on, l); if (txt !== null) el.textContent = on ? txt : ""; el.title = on ? t : ""; };
    for (const id of ["#nav-quota", "#rail-quota"]) {
      const btn = $(id), ring = $(id + "-ring");
      if (!btn) continue;
      btn.hidden = !show; btn.title = tip; btn.setAttribute("aria-label", tip); btn.classList.toggle("is-quota-fallback", fb);
      if (ring) {
        const v = show ? String(sum.min) : "0";
        ring.classList.toggle("is-unknown", !show); ring.classList.toggle("is-fallback", show && fb); setLv(ring, show && !fb, lv);
        ring.setAttribute("value", v); ring.style.setProperty("--q-val", v);
      }
    }
    const dVis = !!(dSum && !dSum.fallback && dSum.scope !== "fallback"), dp = dVis ? `${dSum.min}%` : "", aVis = !dVis && show && !fb && sum.scope !== "all" && (lv === "low" || lv === "exhausted");
    set($("#t-quota"), dVis, dSum?.level, dp, dp);
    set($("#super-quota-alert"), aVis, lv, null, tip);
    const cTxt = $("#super-quota-alert-text");
    if (cTxt) cTxt.textContent = aVis ? tx(lv === "exhausted" ? "quota.composerExhausted" : "quota.composerLow", "", { pct }) : "";
    const chp = $("#chp-quota-sub");
    if (chp) { chp.textContent = show ? pct : tx("common.view", ""); setLv(chp, !fb, lv); chp.classList.toggle("is-fallback", fb); }
  }
  function initQuotaIfLoaded() {
    if (!window.__collieQuota?.init) return false;
    window.__collieQuota?.init?.({
      api,
      toast,
      getContext: resolveActiveQuotaContext,
      getDispatchContext: resolveDispatchQuotaContext,
      onOpenChange: () => { if (typeof syncMobileNavHistoryDepth === "function") syncMobileNavHistoryDepth(); },
      deferRender: !!quotaPendingEvent,
    });
    quotaInited = true;
    if (quotaPendingEvent) { const ev = quotaPendingEvent; quotaPendingEvent = null; try { window.__collieQuota?.onEvent?.(ev); } catch {} }
    return true;
  }
  function handleQuotaSSEEvent(parsed) {
    const q = window.__collieQuota;
    if (quotaInited && q?.onEvent) { q.onEvent(parsed); return; }
    quotaPendingEvent = parsed;
    if (q?.onEvent && isQuotaStyleReady()) { initQuotaIfLoaded(); return; }
    renderQuotaTriggersLite();
  }
  function findQuotaLink() {
    return document.querySelector?.('link[rel="stylesheet"][data-quota-css], link[rel="stylesheet"][href*="quota.css"]');
  }
  function isQuotaStyleReady() {
    const el = findQuotaLink();
    return !!(el && (el.dataset?.loaded === "1" || el.sheet));
  }
  function loadQuotaStyle(url) {
    const existing = findQuotaLink();
    if (existing && (existing.dataset?.loaded === "1" || existing.sheet)) return Promise.resolve();
    return new Promise((resolve, reject) => {
      const link = existing || document.createElement("link");
      if (!existing) { link.rel = "stylesheet"; link.href = url; if (link.dataset) link.dataset.quotaCss = "1"; }
      link.addEventListener("load", () => { if (link.dataset) link.dataset.loaded = "1"; resolve(); }, { once: true });
      link.addEventListener("error", () => { try { link.remove?.(); } catch {} reject(0); }, { once: true });
      if (!existing) {
        const customLink = document.querySelector?.('link[rel="stylesheet"][href*="custom.css"]');
        if (customLink?.parentNode) customLink.parentNode.insertBefore(link, customLink);
        else (document.head || document.documentElement).appendChild(link);
      }
    });
  }
  function loadQuotaScript(url) {
    if (window.__collieQuota?.open) return Promise.resolve(window.__collieQuota);
    if (quotaScriptPromise) return quotaScriptPromise;
    const sp = new Promise((resolve, reject) => {
      const s = document.createElement("script");
      s.src = url; s.async = true;
      const fail = () => { try { s.remove?.(); } catch {} reject(0); };
      s.addEventListener("load", () => (window.__collieQuota?.open ? resolve(window.__collieQuota) : fail()), { once: true });
      s.addEventListener("error", fail, { once: true });
      (document.head || document.body || document.documentElement).appendChild(s);
    }).finally(() => { if (quotaScriptPromise === sp) quotaScriptPromise = null; });
    return (quotaScriptPromise = sp);
  }
  function ensureQuotaLoaded() {
    if (window.__collieQuota?.open && isQuotaStyleReady()) { if (!quotaInited) initQuotaIfLoaded(); return Promise.resolve(window.__collieQuota); }
    if (quotaLoadPromise) return quotaLoadPromise;
    const p = Promise.all([loadQuotaStyle(versionedLazyAssetUrl("quota.css", "css")), loadQuotaScript(versionedLazyAssetUrl("quota.js", "js"))])
      .then(([, apiObj]) => {
        const q = apiObj || window.__collieQuota;
        if (!q?.open || !isQuotaStyleReady()) throw 0;
        if (!quotaInited) initQuotaIfLoaded();
        return q;
      }).finally(() => { if (quotaLoadPromise === p) quotaLoadPromise = null; });
    return (quotaLoadPromise = p);
  }
  function openQuotaPopover(triggerEl) {
    if (window.__collieQuota?.open && isQuotaStyleReady()) { if (!quotaInited) initQuotaIfLoaded(); window.__collieQuota.open(triggerEl); return Promise.resolve(true); }
    const seq = ++quotaOpenSeq;
    return ensureQuotaLoaded().then(() => (seq === quotaOpenSeq ? (window.__collieQuota?.open?.(triggerEl), true) : false))
      .catch(() => { if (seq === quotaOpenSeq) toast(tx("common.quotaLoadFailed", ""), "attn"); return false; });
  }
  for (const qSel of ["#nav-quota", "#rail-quota", "#t-quota", "#super-quota-alert"]) {
    $(qSel)?.addEventListener("click", (e) => {
      if (quotaInited && window.__collieQuota?.open && isQuotaStyleReady()) return;
      e.preventDefault();
      openQuotaPopover(e.currentTarget);
    });
  }

  var shareCardLoadPromise = null;
  var shareCardScriptPromise = null;
  var shareCardOpenSeq = 0;
  function shareCardAssetUrl(fileName, refSel, refFile) {
    return lazyAssetUrl(fileName, refSel, refFile);
  }
  function isShareCardStyleReady() {
    const existing = document.querySelector?.('link[rel="stylesheet"][data-share-card-css], link[rel="stylesheet"][href*="share-card.css"]');
    return !!(existing && (existing.dataset?.loaded === "1" || existing.sheet));
  }
  function loadShareCardStyle(url) {
    const existing = document.querySelector?.('link[rel="stylesheet"][data-share-card-css], link[rel="stylesheet"][href*="share-card.css"]');
    if (existing) {
      if (existing.dataset?.loaded === "1" || existing.sheet) return Promise.resolve();
      return new Promise((resolve, reject) => {
        existing.addEventListener("load", () => { if (existing.dataset) existing.dataset.loaded = "1"; resolve(); }, { once: true });
        existing.addEventListener("error", () => {
          try { existing.remove?.(); } catch {}
          reject(new Error("share-card.css failed"));
        }, { once: true });
      });
    }
    return new Promise((resolve, reject) => {
      const link = document.createElement("link");
      link.rel = "stylesheet";
      link.href = url;
      if (link.dataset) link.dataset.shareCardCss = "1";
      link.addEventListener("load", () => { if (link.dataset) link.dataset.loaded = "1"; resolve(); }, { once: true });
      link.addEventListener("error", () => {
        try { link.remove?.(); } catch {}
        reject(new Error("share-card.css failed"));
      }, { once: true });
      const customLink = document.querySelector?.('link[rel="stylesheet"][href*="custom.css"]');
      if (customLink?.parentNode) customLink.parentNode.insertBefore(link, customLink);
      else (document.head || document.documentElement).appendChild(link);
    });
  }
  function loadShareCardScript(url) {
    if (window.__collieShareCard?.open) return Promise.resolve(window.__collieShareCard);
    if (shareCardScriptPromise) return shareCardScriptPromise;
    const sp = new Promise((resolve, reject) => {
      const script = document.createElement("script");
      script.src = url;
      script.async = true;
      script.addEventListener("load", () => {
        if (window.__collieShareCard?.open) resolve(window.__collieShareCard);
        else {
          try { script.remove?.(); } catch {}
          reject(new Error("share-card.js unavailable"));
        }
      }, { once: true });
      script.addEventListener("error", () => {
        try { script.remove?.(); } catch {}
        reject(new Error("share-card.js failed"));
      }, { once: true });
      (document.head || document.body || document.documentElement).appendChild(script);
    }).finally(() => {
      if (shareCardScriptPromise === sp) shareCardScriptPromise = null;
    });
    shareCardScriptPromise = sp;
    return sp;
  }
  function ensureShareCardLoaded() {
    if (window.__collieShareCard?.open && isShareCardStyleReady()) {
      window.__collieShareCard?.init?.({ getContext: resolveShareCardContext, toast });
      return Promise.resolve(window.__collieShareCard);
    }
    if (shareCardLoadPromise) return shareCardLoadPromise;
    const cssUrl = shareCardAssetUrl("share-card.css", 'link[rel="stylesheet"][href*="app.css"]', "app.css");
    const jsUrl = shareCardAssetUrl("share-card.js", 'script[src*="app.js"]', "app.js");
    const p = Promise.all([loadShareCardStyle(cssUrl), loadShareCardScript(jsUrl)])
      .then(([, apiObj]) => {
        const sc = apiObj || window.__collieShareCard;
        if (!sc?.open) throw new Error("share-card unavailable");
        if (!isShareCardStyleReady()) throw new Error("share-card.css failed");
        sc.init?.({ getContext: resolveShareCardContext, toast });
        return sc;
      })
      .finally(() => {
        if (shareCardLoadPromise === p) shareCardLoadPromise = null;
      });
    shareCardLoadPromise = p;
    return p;
  }
  function openShareCardForEntry(entryId) {
    const id = String(entryId || "");
    const opts = arguments[1] && typeof arguments[1] === "object" ? arguments[1] : null;
    if (window.__collieShareCard?.open && isShareCardStyleReady()) {
      window.__collieShareCard?.init?.({ getContext: resolveShareCardContext, toast });
      window.__collieShareCard?.open?.(id, opts);
      return Promise.resolve(true);
    }
    const seq = ++shareCardOpenSeq;
    return ensureShareCardLoaded().then(() => {
      if (seq !== shareCardOpenSeq) return false;
      window.__collieShareCard?.open?.(id, opts);
      return true;
    }).catch(() => {
      if (seq === shareCardOpenSeq) {
        toast(tx("share.loadFailed", "分享卡组件加载失败，请重试"), "attn");
      }
      return false;
    });
  }

  var _panelsApi = null;
  var _panelsLoadPromise = null;
  var _panelsActionSeq = 0;
  function buildAppPanelsHost() {
    return {
      fn: {
        $, $$, AGENT_LABEL, agyRejectsEffort, ago, allKnownWorkers, anchorPopover, api,
        applyAutoBodyMode, applyComposerDispatchBarPref, applyDelegateDecisionPref, applyLook, archiveForWorker, AT_BOTTOM_PX,
        authFetch, autoCache, base, bindDrawerSheetDrag, builtinFileOverrideFor, cacheSettingsData,
        canApplyQueuedAutoUpdate, cancelQueuedUpdate, canTransitionDisplay, checkUpdates,
        chpCancelSettingsRefresh, chpHandleLiveRouter, chpSyncSettingsBase, cleanUpdateError,
        clearPopoverAnchorStyles, closeDirPick, closePick, COAT_GROUPS, COATS, collieAvatarImgHTML,
        composerDispatchBarEnabled, computeInboxSig, computeSettingsPlgSig, computeSettingsSig, computeTimersSig, copy, copyText,
        curLang, currentHubBaseUrl, currentHubDisplayName, daySepLabel, defaultModelName, DELEGATE_DECISION_MAX_RUNES,
        delegateDecisionCustomLabel, delegateDecisionDefaultLabel, delegateDecisionEnabled,
        delegateDecisionPrefSig, devRename, drawNextShuffledIdx, EFFORT_LABEL, effectiveAgentLastError,
        effortsFor, ENGINE_OVERRIDE_ROWS, enhanceDirInput, esc, extractPeerInviteCode,
        extractPeerNameFromEventText, fetchAutoPlugins, fetchSettingsCached, fetchSuperPeers,
        filteredInboxTriggers, flashCopyButtonOk, flushPhraseCustomHubSync, FONTS, friendlyCatalogModelName,
        friendlyModelDisplay, fullTime, getAgentByName, gmIn, gmKeyed, gmLive, gmSw, grow,
        guardPopoverClosePin, handleHubSwitchClick, hasDistinctThinkingPhrases, hhmm, hubSwitchExtSVG,
        hydrateRichContent, identityDisplayName, identityPreviewImgHTML, identityProfile,
        INBOX_PAGE_SIZE, inboxExpanded, inspectCustomThinkingPhrases, INT_ICONS, intModal, isCanonicalPeerInvite,
        isIMEComposing, isLoginVisible, isOld, isPeerThreadId, isPopoverOpen, isPostCompositionSafariEnter,
        isWorkerAborted, jumpToEntry, kb, KIND_LABEL, loadAgentPlugins, loadAuto, loadExternal, loadHistory,
        loadHubs, loadLarkStatus, loadNotebook, loadRecommendedRoutines, loadUIPrefs, localDayKey, locInt,
        machineDisplay, markProgrammaticScroll, md, memDoneState, memFileCache, memImportFile,
        modelInfoResolved, modelsFor, narrow, navigateFromMobileDrawer, newCode, normalizeAutoTab, normalizePeerInviteFrag,
        normalizePrefsTab, normalizeProactiveIntervalJS, normalizeThinkingPhrasePack,
        normalizeThinkingPhraseRaw, normModelKind, normSup, notifyEnvState, openAuto, openFile,
        openWorkerFromAnywhere, openWorkerFromLink, pad2, pairing, paneOf, parkOffscreenSuperRows,
        parsePeerThreadId, parseSafeHubUrl, parseSafePluginProxyUrl, patchHubSettings, patchPeerCardAvatar,
        patchSettingsPluginsInPlace, PEER_INVITE_V1_PREFIX, PEER_INVITE_V2_PREFIX, peerAvatarImgHTML,
        PI_THINKING_SUFFIX_RE, ping, pinPopoverForClose, plgSig, pluginCanOpenWeb,
        pluginCatalogByMachine, pluginCleanSummary, pluginGlyphKey, pluginIconSVG,
        inferBrandGlyphKey, resolvePluginGlyphKey,
        pluginLabelOf, pluginOpenWebHref, pluginStateLabel,
        prefersReducedMotion, prefs, processAvatarFile, RECOMMENDED_ROUTINE_DEFAULTS, RECOMMENDED_ROUTINE_TOTAL,
        recommendedBaseSnapshot, recommendedRoutinesFrom, releasePopoverClosePin, remote,
        renderCollieHead, renderRouterPendingBars, renderSide, renderSidePluginPages, renderSuper, renderTarget,
        renderUpdateEntry, repaintPeerAvatarSurfaces, replaceHash, requestHubUpdate, resetSuperWorkingPhraseDeck,
        resetUpdateFlow, resolveThinkingPhrasePool, restoreSimpleScroll, route, ROUTER, runeCount,
        saveIdentityPatch, schedulePhraseCustomHubSync, scheduleUnparkSuperRows, seedPeerAvatarData,
        selectCoatPref, setLocalState, setMobileDrawerOpen, setMode, setText, shouldShowPeerSubject, showLogin,
        SOURCE_LABEL, SOURCE_ZH, standalonePluginsFor, STATUS_LABEL, store, stripInlineStatusBadges, stripThreadMarkdownLine,
        superWorkingPoolSig, supportsNativeAnchorPositioning, supportsTopLayerExit, syncCoatPickerUI,
        syncDevModeUI, syncDispatchBarSwitchUI, syncMobileNavHistoryDepth, syncPendingUpdateFromServer, syncPick, syncPrefsTabsUI,
        syncUIPrefsPatch, THINKING_PHRASE_MAX_LINES, THINKING_PHRASE_MAX_RUNES,
        THINKING_PHRASE_PACKS, tilde, tildeForMachine, timeoutSignal, timerForm, timerModal, timerRunsOpen,
        title, toast, trackIME, triggerBlobDownload, tx, UPDATE_REQ_OPTS, updateFlow,
        updateQueuedLabel, updateQueuedNoteText, validateDelegateDecisionLabel, viewScroller,
        waitForNodesReconnect, when, workerDisplayName, workerLabelOf, workerStatus,
        allKnownEntries, cleanNotebookTitle, cleanSourceBadgeLabel, cleanTopicText, entryIdNum,
        resolveEntrySourceBadge,
        formatCalendarTimeCompact, formatCompactElapsed, formatHHMM24, formatSubtleDayLabel,
        highlightTermsHTML, inPlaceReplySummaryText, isPendingChatDelete, localCalendarDayKey,
        normalizeTopicKey, parseTaskStatusPrefix, resolveVisibleEntryId, sepTime,
        splitUserAttachmentBlock, toValidTs, ICON_TOPIC_PIN_FILLED,
      },
      s: {
        get view() { return view; }, set view(v) { view = v; },
        get booted() { return booted; },
        get state() { return state; }, set state(v) { state = v; },
        get sup() { return sup; }, set sup(v) { sup = v; },
        get hubs() { return hubs; }, set hubs(v) { hubs = v; },
        get autoTab() { return autoTab; }, set autoTab(v) { autoTab = v; },
        get prefsTab() { return prefsTab; }, set prefsTab(v) { prefsTab = v; },
        get devTimer() { return devTimer; }, set devTimer(v) { devTimer = v; },
        get devAddr() { return devAddr; }, set devAddr(v) { devAddr = v; },
        get devPayload() { return devPayload; }, set devPayload(v) { devPayload = v; },
        get devHubAddOpen() { return devHubAddOpen; }, set devHubAddOpen(v) { devHubAddOpen = v; },
        get devAutoUpdate() { return devAutoUpdate; }, set devAutoUpdate(v) { devAutoUpdate = v; },
        get versionInfo() { return versionInfo; }, set versionInfo(v) { versionInfo = v; },
        get versionRetries() { return versionRetries; }, set versionRetries(v) { versionRetries = v; },
        get lastVersionCheckAt() { return lastVersionCheckAt; }, set lastVersionCheckAt(v) { lastVersionCheckAt = v; },
        get hubRestartWaitInFlight() { return hubRestartWaitInFlight; },
        get mode() { return mode; }, set mode(v) { mode = v; },
        get superWorkingTurnActive() { return superWorkingTurnActive; }, set superWorkingTurnActive(v) { superWorkingTurnActive = v; },
        get uiPrefsSynced() { return uiPrefsSynced; }, set uiPrefsSynced(v) { uiPrefsSynced = v; },
        get phraseCustomSyncTimer() { return phraseCustomSyncTimer; }, set phraseCustomSyncTimer(v) { phraseCustomSyncTimer = v; },
        get phraseCustomPendingVal() { return phraseCustomPendingVal; }, set phraseCustomPendingVal(v) { phraseCustomPendingVal = v; },
        get intPayload() { return intPayload; }, set intPayload(v) { intPayload = v; },
        get peersPayload() { return peersPayload; }, set peersPayload(v) { peersPayload = v; },
        get pluginsPayload() { return pluginsPayload; }, set pluginsPayload(v) { pluginsPayload = v; },
        get pluginsFetchGen() { return pluginsFetchGen; }, set pluginsFetchGen(v) { pluginsFetchGen = v; },
        get pluginsFetchPromise() { return pluginsFetchPromise; }, set pluginsFetchPromise(v) { pluginsFetchPromise = v; },
        get intModalKind() { return intModalKind; }, set intModalKind(v) { intModalKind = v; },
        get intModalDraft() { return intModalDraft; }, set intModalDraft(v) { intModalDraft = v; },
        get inboxThread() { return inboxThread; }, set inboxThread(v) { inboxThread = v; },
        get inboxLoadSeq() { return inboxLoadSeq; }, set inboxLoadSeq(v) { inboxLoadSeq = v; },
        get inboxRoutesOpen() { return inboxRoutesOpen; }, set inboxRoutesOpen(v) { inboxRoutesOpen = v; },
        get inboxPeerNames() { return inboxPeerNames; }, set inboxPeerNames(v) { inboxPeerNames = v; },
        get inboxRenderLimit() { return inboxRenderLimit; }, set inboxRenderLimit(v) { inboxRenderLimit = v; },
        get memEditing() { return memEditing; }, set memEditing(v) { memEditing = v; },
        get memData() { return memData; }, set memData(v) { memData = v; },
        get memQuery() { return memQuery; }, set memQuery(v) { memQuery = v; },
        get memPreSearchOpen() { return memPreSearchOpen; }, set memPreSearchOpen(v) { memPreSearchOpen = v; },
        get memSearchRemote() { return memSearchRemote; }, set memSearchRemote(v) { memSearchRemote = v; },
        get pickOpen() { return pickOpen; },
        get dirCtx() { return dirCtx; },
        get superPeersCache() { return superPeersCache; }, set superPeersCache(v) { superPeersCache = v; },
        get pendingJumpEntry() { return pendingJumpEntry; }, set pendingJumpEntry(v) { pendingJumpEntry = v; },
        get chpEngines() { return chpEngines; }, set chpEngines(v) { chpEngines = v; },
        get chpEnginesLoaded() { return chpEnginesLoaded; }, set chpEnginesLoaded(v) { chpEnginesLoaded = v; },
        get chpPendingModelName() { return chpPendingModelName; }, set chpPendingModelName(v) { chpPendingModelName = v; },
        get chpPopSig() { return chpPopSig; }, set chpPopSig(v) { chpPopSig = v; },
        get recommendedBase() { return recommendedBase; }, set recommendedBase(v) { recommendedBase = v; },
        get recommendedFoldOpen() { return recommendedFoldOpen; }, set recommendedFoldOpen(v) { recommendedFoldOpen = v; },
        get latestSettingsBase() { return latestSettingsBase; }, set latestSettingsBase(v) { latestSettingsBase = v; },
        get openSuperSearchWithQueryFn() { return openSuperSearchWithQueryFn; },
        get mobDrawerOpen() { return typeof mobDrawerOpen !== "undefined" && mobDrawerOpen; },
      },
    };
  }
  function mountAppPanelsIfRegistered() {
    if (_panelsApi) return _panelsApi;
    if (typeof window.__collieRegisterPanels === "function") {
      _panelsApi = window.__collieRegisterPanels(buildAppPanelsHost());
    }
    return _panelsApi;
  }
  function isAppPanelsLoaded() {
    return !!mountAppPanelsIfRegistered();
  }
  function loadLazyScriptBundle(fileName, mountFn) {
    const jsUrl = lazyAssetUrl(fileName, 'script[src*="app.js"]', "app.js");
    return new Promise((resolve, reject) => {
      const script = document.createElement("script");
      script.src = jsUrl;
      script.async = true;
      script.addEventListener("load", () => {
        let apiObj = null;
        try {
          apiObj = mountFn();
        } catch (err) {
          try { script.remove?.(); } catch {}
          reject(err);
          return;
        }
        if (apiObj) resolve(apiObj);
        else {
          try { script.remove?.(); } catch {}
          reject(new Error(`${fileName} unavailable`));
        }
      }, { once: true });
      script.addEventListener("error", () => {
        try { script.remove?.(); } catch {}
        reject(new Error(`${fileName} failed`));
      }, { once: true });
      (document.head || document.body || document.documentElement).appendChild(script);
    });
  }
  function ensureAppPanelsLoaded() {
    if (mountAppPanelsIfRegistered()) return Promise.resolve(_panelsApi);
    if (_panelsLoadPromise) return _panelsLoadPromise;
    const p = loadLazyScriptBundle("app-panels.js", mountAppPanelsIfRegistered).finally(() => {
      if (_panelsLoadPromise === p) _panelsLoadPromise = null;
    });
    _panelsLoadPromise = p;
    return p;
  }
  function yieldLazyOpenFrame() {
    if (typeof document === "undefined" || document.hidden) return Promise.resolve();
    if (typeof Document !== "function" || !(document instanceof Document)) return Promise.resolve();
    if (typeof requestAnimationFrame === "function") {
      return new Promise((resolve) => requestAnimationFrame(() => resolve()));
    }
    if (typeof scheduler !== "undefined" && typeof scheduler.yield === "function") {
      return scheduler.yield();
    }
    return new Promise((resolve) => setTimeout(resolve, 0));
  }
  function runLazyPanelAction(methodName, args, opts = {}) {
    if (typeof cancelParkedSuperTimer === "function") cancelParkedSuperTimer();
    const apiObj = mountAppPanelsIfRegistered();
    if (apiObj && typeof apiObj[methodName] === "function") {
      return apiObj[methodName](...args);
    }
    const seq = ++_panelsActionSeq;
    return ensureAppPanelsLoaded().then((loaded) => yieldLazyOpenFrame().then(() => {
      if (opts.guarded && seq !== _panelsActionSeq) return false;
      return loaded?.[methodName]?.(...args);
    })).catch(() => {
      if (!opts.silent && (!opts.guarded || seq === _panelsActionSeq)) {
        toast(tx("common.panelLoadFailed", "面板组件加载失败，请重试"), "attn");
      }
      return false;
    });
  }

  var _workerApi = null;
  var _workerLoadPromise = null;
  var _workerActionSeq = 0;
  function cancelPendingLazyWorkerOpen() {
    _workerActionSeq++;
  }
  function buildAppWorkerHost() {
    return {
      fn: {
        $, DrawerShell, SKELETON, TERM_MAX_ROWS, TERM_MIN_ROWS, TERM_SCROLLBACK, agentLabelOf,
        allKnownEntries, anchorPopover, api, applyColliePos, applyDrawerReturnOnOpen, applyPatch,
        archiveForWorker, armThreadBottomPin, askHTML, beginCollieLayoutLock, bindComposer,
        bindDrawerSheetDrag, bindTermScrollUX, bindTermUX, bindThreadScrollPinAbort,
        blockedWorkerLabel, cancelBriefAutoCollapse,
        cancelThreadScrollPin, cancelThreadStreamPacer, captureColliePos, captureCollieVisualShift,
        captureDesktopDrawerMetrics, captureDrawerResizeSnapshot, captureWdSkelOpacity, cleanLabel,
        cleanLog, cleanTopicText, clearDrawerReturnStack, clearEarlierLoadTimers, clearKbFlip,
        clearMobileSheetOpen, clearPopoverAnchorStyles, clearPreStagedDesktopDrawer,
        clearSheetDismissMotion, clearSheetWillChange, clearStartupFallback,
        clearThreadEarlierCache, clearWdContentReveal, clearWdSkelVeil, clearWdSwitchFade,
        closeCollieMenus, closeDirPick, closeFilePane, closeLiveSession, closeMobileWorkerSwitcher, closePick,
        collectTransferFiles, computeCollieShiftPx, computeReplyThreads,
        computeScreenDelta, computeWorkerThreadMap, copyText, curLang, curWdMode, darkMQ,
        disarmInterrupt, drawThread, drawerDefaultW, drawerDragMaxW, drawerGripWideCut,
        earlierCursor, effectiveAgentLastError, effectiveAgentRetryCount,
        ensureDockedSidebarInteractive, ensureXterm, entryKey, esClosedState, esc,
        extractCleanIntent, extractHtmlDataImages, extractWorkerTargetFromEl, find,
        findCachedPrefixOverlap, findWorkerForPane, finishDrawerGlide, firstCleanThreadLine,
        flushPendingUnreadAnchor, flushThreadStreamPacer, formatRunModelDisplay,
        formatWorkerRetryStatusLabel, formatWorkerStatusTime, getHistIndex, getThreadEarlierCache, getWorkerLookup,
        hasModelCatalog, histName, holdScrimImmediate, hubOf, hydrateRichContent, isActiveWorker,
        isAgentPendingAskVisible, isAnyRightDrawerOpen, isApiErrorAssistantMsg,
        isDesktopDrawerViewport, isDirtyHistTitle, isKbFlipActive, isLayoutGliding, isLoginVisible,
        isMatureLiveWorker, isMobileWorkerSwitcherOpen, isOverlaySidebarViewport, isQuotaWorkerState, isWideNotesViewport, isWorker,
        isWorkerAborted, keepThread, keepThreadEarlier, keepThreadPlan, loadHistory, machineName,
        mainColWidthChangesForDrawer, markPaneSeen, markProgrammaticScroll, md, mdCache, mobWkPopClosedAt,
        modelInfoResolved, modelsFor, mountOrPatchAskBox, nearBottom, normModelKind,
        normTranscriptKind, normalizeAskSilencedStatus, normalizeEffortValue, openES,
        openSafeExternalUrl, openThreadDrawer, openThreadFromAnywhere, paneOf, paneURL,
        parkOffscreenSuperRows, parseCreatedMs, parseSafeExternalUrl, peekDrawerReturn,
        pinPopoverForClose, playDesktopDrawerClose, playDrawerTransition, playMobileSheetOpen,
        playMobileSheetSwap, playOverlaySheetClose, pluginLabelOf, popDrawerReturnStack,
        preStageDesktopDrawer, prefs, promoteSheetWillChange, reconcileMobileViewportAfterReturn,
        recordStartupLog, releasePopoverClosePin, renderEngineModelBadge, renderPendingBar,
        renderPlainShellFallback, renderSide, renderStartupPlaceholder, renderWorkerTaskBriefHtml,
        resetDrawerMotion, resetEarlier, resolveBlockedDialogKind, resolveEffectiveWorkerStatus,
        resolveStartupLogAlert, resolveThread, resolveThreadLiveContext, resolveWorkerRunTuple,
        resolvedPostSideW, route, runDesktopDrawerGlide, scheduleStartupFallback,
        scheduleUnparkSuperRows, scroller, seen, sendMessageToPane, sendToTargetPane,
        setAppDrawerW, setHTML, setSideOverlayOpen, setText, setUnifiedDrawerWide,
        splitLiveTailMeta, stick, stopStreamBottomFollow, stopTlLiveTicker, store,
        submitAskFreeform, syncAppDrawerClasses, syncDrawerBackButtons, syncExpandedPrompts,
        syncNotebookVisibility, syncQuotaContext, syncRootVHNow, syncScreenOverflowX,
        syncSideActive, syncStartupStatus, syncStartupTask, syncSuperAskFromLive,
        syncTlLiveWhisper, syncWorkerDrawerSwitcher, termCursorBlink, termFrameWraps, termTheme, threadCache, threadMsgs,
        threadPlanCache, tilde, title, toast, toggleMobileWorkerSwitcher, transcriptKey, triggerArmedInterrupt,
        triggerWdContentReveal, triggerWdSwitchFade, trimDrawerReturnToKind, tx,
        typeIntoSpecificPane, unifiedDrawerW, updateTermFrameWraps, viewScroller, wdDrawer,
        wdModelEl, wdMoreState, wdThreadEl, when, workerHist, workerLabelOf, workerMsgsRawSig,
      },
      s: {
        get _drawerGlideState() { return _drawerGlideState; },
        get _lastDrawerW() { return _lastDrawerW; },
        get _lastWorkerW() { return _lastWorkerW; }, set _lastWorkerW(v) { _lastWorkerW = v; },
        get _parkedSuperRows() { return _parkedSuperRows; },
        get activeThreadRoot() { return activeThreadRoot; },
        get activeWorkerKey() { return activeWorkerKey; },
        get closeSuperSearchFn() { return closeSuperSearchFn; },
        get closeTermLinkMenu() { return closeTermLinkMenu; },
        get collieLayoutLock() { return collieLayoutLock; },
        get collieMenuOpen() { return collieMenuOpen; },
        get dirCtx() { return dirCtx; },
        get drawerReturnStack() { return drawerReturnStack; },
        get drawerWide() { return drawerWide; },
        get hist() { return hist; },
        get hubs() { return hubs; },
        get notesOpen() { return notesOpen; },
        get pendingOpen() { return pendingOpen; }, set pendingOpen(v) { pendingOpen = v; },
        get pendingOpenWorker() { return pendingOpenWorker; }, set pendingOpenWorker(v) { pendingOpenWorker = v; },
        get pickOpen() { return pickOpen; },
        get preXtermWdFrame() { return preXtermWdFrame; }, set preXtermWdFrame(v) { preXtermWdFrame = v; },
        get rootVHSyncPending() { return rootVHSyncPending; },
        get rootVHSyncTimer() { return rootVHSyncTimer; },
        get showRaw() { return showRaw; }, set showRaw(v) { showRaw = v; },
        get sideOverlayOpen() { return sideOverlayOpen; },
        get sideRenderedOnce() { return sideRenderedOnce; },
        get state() { return state; },
        get sup() { return sup; },
        get superSearchOpen() { return superSearchOpen; },
        get view() { return view; },
        get wdArchiveOnly() { return wdArchiveOnly; },
        get wdComposerOpen() { return wdComposerOpen; }, set wdComposerOpen(v) { wdComposerOpen = v; },
        get wdFromThread() { return wdFromThread; }, set wdFromThread(v) { wdFromThread = v; },
        get wdHistId() { return wdHistId; }, set wdHistId(v) { wdHistId = v; },
        get wdLastLive() { return wdLastLive; }, set wdLastLive(v) { wdLastLive = v; },
        get wdLastLivePaneId() { return wdLastLivePaneId; }, set wdLastLivePaneId(v) { wdLastLivePaneId = v; },
        get wdLastLiveTitle() { return wdLastLiveTitle; }, set wdLastLiveTitle(v) { wdLastLiveTitle = v; },
        get wdMode() { return wdMode; },
        get wdPaneId() { return wdPaneId; },
        get wdPeekMode() { return wdPeekMode; }, set wdPeekMode(v) { wdPeekMode = v; },
        get wdScrollRestoreActive() { return wdScrollRestoreActive; }, set wdScrollRestoreActive(v) { wdScrollRestoreActive = v; },
        get wdScrollRestoreGen() { return wdScrollRestoreGen; }, set wdScrollRestoreGen(v) { wdScrollRestoreGen = v; },
        get wdStream() { return wdStream; }, set wdStream(v) { wdStream = v; },
        get wdStreamRetryAttempt() { return wdStreamRetryAttempt; }, set wdStreamRetryAttempt(v) { wdStreamRetryAttempt = v; },
        get wdStreamRetryTimer() { return wdStreamRetryTimer; }, set wdStreamRetryTimer(v) { wdStreamRetryTimer = v; },
        get wdTaskNote() { return wdTaskNote; }, set wdTaskNote(v) { wdTaskNote = v; },
        get wdTaskTitle() { return wdTaskTitle; }, set wdTaskTitle(v) { wdTaskTitle = v; },
        get wdTerm() { return wdTerm; }, set wdTerm(v) { wdTerm = v; },
        get wdWasLive() { return wdWasLive; }, set wdWasLive(v) { wdWasLive = v; },
        get wdWorkerName() { return wdWorkerName; },
      },
    };
  }
  function mountAppWorkerIfRegistered() {
    if (_workerApi) return _workerApi;
    if (typeof window.__collieRegisterWorker === "function") {
      _workerApi = window.__collieRegisterWorker(buildAppWorkerHost());
    }
    return _workerApi;
  }
  function ensureAppWorkerLoaded() {
    if (mountAppWorkerIfRegistered()) return Promise.resolve(_workerApi);
    if (_workerLoadPromise) return _workerLoadPromise;
    const p = loadLazyScriptBundle("app-worker.js", mountAppWorkerIfRegistered).finally(() => {
      if (_workerLoadPromise === p) _workerLoadPromise = null;
    });
    _workerLoadPromise = p;
    return p;
  }
  function runLazyWorkerAction(methodName, args, opts = {}) {
    if (typeof cancelParkedSuperTimer === "function") cancelParkedSuperTimer();
    const apiObj = mountAppWorkerIfRegistered();
    if (apiObj && typeof apiObj[methodName] === "function") {
      return apiObj[methodName](...args);
    }
    const seq = ++_workerActionSeq;
    return ensureAppWorkerLoaded().then((loaded) => yieldLazyOpenFrame().then(() => {
      if (opts.guarded && seq !== _workerActionSeq) return false;
      return loaded?.[methodName]?.(...args);
    })).catch(() => {
      if (!opts.silent && (!opts.guarded || seq === _workerActionSeq)) {
        toast(tx("common.workerLoadFailed", "任务抽屉加载失败，请重试"), "attn");
      }
      return false;
    });
  }

  var _viewerApi = null;
  var _viewerLoadPromise = null;
  var _viewerFileActionSeq = 0;
  var _viewerLightboxActionSeq = 0;
  function cancelPendingLazyFileOpen() {
    _viewerFileActionSeq++;
  }
  function stopLoadedFileRefresh() {
    _viewerApi?.stopFileRefresh?.();
  }
  function cancelPendingLazyLightboxOpen() {
    _viewerLightboxActionSeq++;
  }
  function buildAppViewerHost() {
    return {
      fn: {
        $, CSV_MAX_PARSE_ROWS, CSV_PAGE_SIZE, FILE_COPY_MAX, FILE_DL_MAX, FileDrawerTabs, HL_MAX_BYTES, HL_MAX_LINES,
        HTML_EXT, HTML_SANDBOX_ATTR, IMG_EXT, MD_EXT, VIDEO_EXT, applyThumbSrc,
        authFetch, baseFileName, bindVideoSource, buildFileOpenCandidates,
        buildSandboxedCardSrcdoc, cleanAttachName, clearFileGalleryImgFailed, clearThumbRetry,
        closeFilePane, collectNotebookImageGallery, copyImageElementAsPng, copySvgElementAsPng, currentDrawerHistoryDepth, currentVisualTheme,
        detectCodeLang, esc, evictThumbsLRU, fetchFile, fetchHtmlFile, fileContextMachine,
        fileTries, findFile,
        fmtSize, goBack, highlightCode, htmlFileURL, hubOf, hydrateRichContent, imgMime,
        isDrawerHistorySyncEnabled, isLoginVisible, isStandaloneMode, lbTabProtected, lightbox, machineName,
        markProgrammaticScroll, md, narrow, openSandboxedHtmlWindow, parseDelimitedTable,
        probeVideoFile, pushDrawerHistoryDepth, resolveSvgExportSize, restoreSimpleScroll, routeReq, scroller,
        seen, serializeSvgForExport, showFilePane, showLogin, stopPreviewMedia, supportsTopLayerExit,
        syncActiveFileMarks, syncElVH, thumbDims, thumbMeta, thumbs, toast, totalDrawerReturnDepth,
        triggerBlobDownload, tx, videoDims, viewScroller, wideFileHash,
      },
      s: {
        get drawerHistoryGen() { return drawerHistoryGen; }, set drawerHistoryGen(v) { drawerHistoryGen = v; },
        get drawerReturnStack() { return drawerReturnStack; },
        get fileNavStack() { return fileNavStack; }, set fileNavStack(v) { fileNavStack = v; },
        get fileSeq() { return fileSeq; }, set fileSeq(v) { fileSeq = v; },
        get fileUrl() { return fileUrl; }, set fileUrl(v) { fileUrl = v; },
        get fvCur() { return fvCur; }, set fvCur(v) { fvCur = v; },
        get fvLastMachine() { return fvLastMachine; }, set fvLastMachine(v) { fvLastMachine = v; },
        get fvLastReqPath() { return fvLastReqPath; }, set fvLastReqPath(v) { fvLastReqPath = v; },
        get lbTempUrl() { return lbTempUrl; }, set lbTempUrl(v) { lbTempUrl = v; },
        get navCur() { return navCur; },
        get rvCur() { return rvCur; }, set rvCur(v) { rvCur = v; },
        get state() { return state; },
        get view() { return view; },
        get wideFileUrl() { return wideFileUrl; }, set wideFileUrl(v) { wideFileUrl = v; },
        get wideSeq() { return wideSeq; }, set wideSeq(v) { wideSeq = v; },
      },
    };
  }
  function mountAppViewerIfRegistered() {
    if (_viewerApi) return _viewerApi;
    if (typeof window.__collieRegisterViewer === "function") {
      _viewerApi = window.__collieRegisterViewer(buildAppViewerHost());
    }
    return _viewerApi;
  }
  function ensureAppViewerLoaded() {
    if (mountAppViewerIfRegistered()) return Promise.resolve(_viewerApi);
    if (_viewerLoadPromise) return _viewerLoadPromise;
    const p = loadLazyScriptBundle("app-viewer.js", mountAppViewerIfRegistered).finally(() => {
      if (_viewerLoadPromise === p) _viewerLoadPromise = null;
    });
    _viewerLoadPromise = p;
    return p;
  }
  function runLazyViewerAction(methodName, args, opts = {}) {
    if (typeof cancelParkedSuperTimer === "function") cancelParkedSuperTimer();
    const apiObj = mountAppViewerIfRegistered();
    if (apiObj && typeof apiObj[methodName] === "function") {
      return apiObj[methodName](...args);
    }
    const isLb = opts.channel === "lightbox";
    const seq = isLb ? ++_viewerLightboxActionSeq : ++_viewerFileActionSeq;
    const isCurrent = () => (isLb ? seq === _viewerLightboxActionSeq : seq === _viewerFileActionSeq);
    return ensureAppViewerLoaded().then((loaded) => yieldLazyOpenFrame().then(() => {
      if (opts.guarded && !isCurrent()) return false;
      return loaded?.[methodName]?.(...args);
    })).catch(() => {
      if (!opts.silent && (!opts.guarded || isCurrent())) {
        toast(tx("common.viewerLoadFailed", "预览组件加载失败，请重试"), "attn");
      }
      return false;
    });
  }

  function resolveShareCardContext(entryId) {
    const id = String(entryId || "").trim();
    if (!id) return null;
    const all = allKnownEntries();
    const target = all.find((x) => x?.id === id) || findChatEntryById(id);
    if (!target) return null;
    const visible = all.filter((e) => e && (e.role === "user" || e.role === "collie") && !isHiddenSuperEntry(e));
    const thInfo = computeReplyThreads(all);
    const rootId = thInfo?.allMsgToRoot?.get(entryKey(target)) || "";
    const thread = rootId ? (thInfo.allThreads.get(rootId) || null) : null;
    const topic = String(thread?.title || target.topic || "").trim()
      || (target.text ? threadTitleFromText(threadEntryPlainText(target), "") : "");
    return {
      target,
      entries: visible,
      thread,
      topic,
      assistantName: identityDisplayName(),
      userLabel: tx("share.userSelf", "我"),
    };
  }

  async function offerLocalApp() {
    const local = ["127.0.0.1", "localhost", "[::1]"].includes(location.hostname);
    if (local || !matchMedia("(pointer: fine)").matches || store.get("local-app-off", false)) return;
    let r;
    try { r = await api("/api/local-app"); } catch { return; }
    if (!r.url) return;
    $("#local-app").hidden = false;
    $("#local-app-open").title = r.url;
    $("#local-app-open").onclick = async (e) => {
      e.preventDefault();
      try {
        // A one-time code signs the new address in, like scanning a QR code.
        const p = await api("/api/pair/new", { body: { kind: "browser" } });
        location.href = `${r.url}/?pair=${encodeURIComponent(p.code)}${location.hash}`;
      } catch (err) { toast(err.message, "attn"); }
    };
    $("#local-app-x").onclick = () => { store.set("local-app-off", true); $("#local-app").hidden = true; };
  }
  function refreshAllForLang() {
    rebuildTimeFormatters();
    // Invalidate cached DOM signatures for immediate repaint.
    superBodyKey = "";
    pendingBarSig = "";
    pendingListSig = "";
    _lastJumpUiKey = "";
    _thPopInputSig = "";
    _lastNotebookRenderKey = "";
    const clearCache = (sel) => {
      const el = $(sel);
      if (!el) return;
      el._html = "";
      el._sig = "";
      el._dataSigAll = "";
      el._turnDataSigs = null;
      el._prefsSig = "";
      el._memSig = "";
      el._timersSig = "";
      el._inboxSig = "";
      el._intSig = "";
      el._pluginsSig = "";
      el._settingsSig = "";
      el._settingsPlgSig = "";
      el._devSig = "";
    };
    for (const sel of ["#super-thread", "#crew", "#live-list", "#recent-list", "#shells", "#pending-bar", "#pending-list", "#collie-pending-bar", "#peer-req-bar", "#router-status", "#router-model", "#prefs-body", "#auto-body", "#devices-body", "#thread", "#wd-thread", "#x-thread", "#np-tasks-list", "#np-files-list", "#np-timers-list", "#np-plans-list", "#np-plans-groups", "#np-pins-list", "#collie-threads-list"]) {
      clearCache(sel);
    }
    $$("select").forEach((s) => { s._html = ""; });
    try { renderSide(); } catch {}
    try { renderUpdateEntry(); } catch {}
    try { renderRouterPendingBars(); } catch {}
    try { renderSuper({ force: true }); } catch {}
    try { renderTarget(true); } catch {}
    try { renderExt(); } catch {}
    try { renderNotebook(); } catch {}
    try { syncDrawerBackButtons(); } catch {}
    try { FileDrawerTabs.render?.(); } catch {}
    if (activeWorkerKey) try { syncWorkerDrawerMeta({ skipThreadRedraw: true }); } catch {}
    try {
      if (window.__collieQuota?.onLangChange) window.__collieQuota.onLangChange();
      else renderQuotaTriggersLite();
    } catch {}
    try { window.__collieShareCard?.onLangChange?.(); } catch {}
    try { $$("select").forEach((s) => syncPick(s)); } catch {}
    if (view === "prefs") {
      try { renderPrefs(); } catch {}
    } else if (view === "auto") {
      try {
        const body = $("#auto-body");
        if (body) body._tabRendered = false;
        if (!renderAutoTabFromCache(body, autoTab)) loadAuto();
      } catch {}
    } else if (view === "devices") {
      try { loadDevices(); } catch {}
    } else if (view === "pane" && current) {
      try { $("#d-model")._key = ""; renderHead(); $("#thread")?._redraw?.(); } catch {}
    } else if (view === "ext" && extCur) {
      try { renderExtHead(false); } catch {}
    }
    if (intModal?.open && intModalKind) {
      try {
        if (intModalKind === "peers") renderPeerModal();
        else if (intModalKind === "plugin") renderPluginModal();
        else if (intModalKind === "plugin-install") renderPluginInstallModal();
        else if (intModalDraft) {
          const item = (intPayload?.integrations || []).find((x) => x.kind === intModalKind) || { kind: intModalKind };
          renderIntModal(item);
        }
      } catch {}
    }
    if (activeThreadRoot) {
      try { syncTopicStageUI(); } catch {}
    }
    if (activeWorkerKey) {
      try {
        if (wdModelEl) wdModelEl._key = "";
        syncWorkerDrawerMeta({ skipThreadRedraw: true });
        if (wdThreadEl?._redraw) wdThreadEl._redraw();
      } catch {}
    }
    if (sheet?.open) {
      try { suggestName(); } catch {}
    }
    if (timerModal?.open) {
      try { const tf = timerForm || $("#timer-form"); if (tf) syncTimerForm(tf); } catch {}
    }
    try { window.__collieRefreshSearchLang?.(); } catch {}
    try { syncSuperCiteSuggestLang(); } catch {}
  }
  if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
    const _scrollRevealTimers = new WeakMap();
    const _scrollArmRAF = new WeakMap();
    let _userScrollIntentAt = 0;
    let _scrollPointerDown = false;
    const _markScrollIntent = () => {
      _userScrollIntentAt = typeof performance !== "undefined" ? performance.now() : Date.now();
    };
    const _armScrolling = (el) => {
      if (!el || el.nodeType !== 1 || !el.classList) return;
      const pendRaf = _scrollArmRAF.get(el);
      if (pendRaf) {
        if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(pendRaf);
        _scrollArmRAF.delete(el);
      }
      if (el.scrollHeight <= el.clientHeight + 1 && el.scrollWidth <= el.clientWidth + 1) return;
      if (!el.classList.contains("is-scrolling")) el.classList.add("is-scrolling");
      const prev = _scrollRevealTimers.get(el);
      if (prev) clearTimeout(prev);
      _scrollRevealTimers.set(el, setTimeout(() => {
        _scrollRevealTimers.delete(el);
        el.classList.remove("is-scrolling");
      }, 240));
    };
    const _resolveCollieViewer = (target) => {
      const node = target && target.nodeType === 1 ? target : target?.parentElement;
      if (!node) return null;
      const matched = typeof node.closest === "function" ? node.closest("#v-collie .viewer.chatbg") : null;
      if (matched) return matched;
      for (let cur = node, depth = 0; cur && depth < 16; cur = cur.parentElement, depth++) {
        if (cur.classList?.contains("viewer") && cur.classList?.contains("chatbg")) {
          const parent = cur.parentElement;
          if (!parent || !parent.id || parent.id === "v-collie") return cur;
          return null;
        }
      }
      return null;
    };
    const _scrollKeys = new Set(["PageUp", "PageDown", "Home", "End", "ArrowUp", "ArrowDown", " "]);
    document.addEventListener("wheel", (ev) => {
      _markScrollIntent();
      const collieViewer = _resolveCollieViewer(ev && ev.target);
      if (collieViewer) _armScrolling(collieViewer);
    }, { capture: true, passive: true });
    document.addEventListener("touchstart", _markScrollIntent, { capture: true, passive: true });
    document.addEventListener("touchmove", _markScrollIntent, { capture: true, passive: true });
    document.addEventListener("pointerdown", () => { _scrollPointerDown = true; _markScrollIntent(); }, { capture: true, passive: true });
    document.addEventListener("pointerup", () => { _scrollPointerDown = false; }, { capture: true, passive: true });
    document.addEventListener("pointercancel", () => { _scrollPointerDown = false; }, { capture: true, passive: true });
    document.addEventListener("keydown", (ev) => {
      if (!ev || !_scrollKeys.has(ev.key)) return;
      const t = ev.target;
      const tag = String(t?.tagName || "").toUpperCase();
      if (tag === "INPUT" || tag === "TEXTAREA" || t?.isContentEditable) return;
      _markScrollIntent();
    }, { capture: true, passive: true });
    document.addEventListener("scroll", (ev) => {
      const now = typeof performance !== "undefined" ? performance.now() : Date.now();
      if (typeof isLayoutGliding === "function" && isLayoutGliding()) return;
      const el = ev && ev.target;
      if (!el || el.nodeType !== 1 || !el.classList) return;
      const isProg = now < programmaticScrollUntil;
      if (isProg) return;
      const active = el.classList.contains("is-scrolling");
      if (!active && !_scrollPointerDown && (now - _userScrollIntentAt) > 1400) return;
      if (el.scrollHeight <= el.clientHeight + 1 && el.scrollWidth <= el.clientWidth + 1) return;
      if (!active && _resolveCollieViewer(el) === el && typeof requestAnimationFrame === "function") {
        if (!_scrollArmRAF.has(el)) {
          _scrollArmRAF.set(el, requestAnimationFrame(() => {
            _scrollArmRAF.delete(el);
            if (typeof isLayoutGliding === "function" && isLayoutGliding()) return;
            const tNow = typeof performance !== "undefined" ? performance.now() : Date.now();
            if (tNow < programmaticScrollUntil) return;
            _armScrolling(el);
          }));
        }
        return;
      }
      _armScrolling(el);
    }, { capture: true, passive: true });
  }
