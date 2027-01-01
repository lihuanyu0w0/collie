  // ───────────────────────────── Collie (super-agent) view
  let superSig = "";
  let chpOptimisticHandover = false, chpOptimisticTimer = 0;
  let chpPendingModelName = "";
  function chpStartOptimisticHandover() {
    chpOptimisticHandover = true;
    if (chpOptimisticTimer) clearTimeout(chpOptimisticTimer);
    chpOptimisticTimer = setTimeout(() => {
      chpOptimisticHandover = false;
      chpOptimisticTimer = 0;
      chpSig = "";
      chpPopSig = "";
      renderCollieHead();
      renderRouterPendingBars();
    }, 15000);
  }
  function chpClearOptimisticHandover() {
    if (chpOptimisticTimer) { clearTimeout(chpOptimisticTimer); chpOptimisticTimer = 0; }
    chpOptimisticHandover = false;
  }
  function renderRouterPendingBars(onBeforeCollieMutate) {
    const r = sup.router || {};
    if (!(r.alive && r.pending)) chpPendingModelName = "";
    // Model/settings switches now hand over seamlessly in the background without an amber top banner.
    const colBar = $("#collie-pending-bar");
    const setBar = $("#settings-pending-bar");
    const peerReqBar = $("#peer-req-bar");
    const pin = Number(sup.peers_summary?.pending_incoming) || 0;
    const peerText = pin > 0 ? tx("collie.peerReqBar", "收到 {n} 条狗友申请，通过后即可双向协作", { n: pin }) : "";
    const pHtml = pin > 0
      ? `<span class="dot blocked" aria-hidden="true"></span><span class="rp-text" title="${esc(peerText)}">${esc(peerText)}</span><button type="button" class="rp-btn" data-peer-open="list">${esc(tx("common.review", "去审批"))}</button>`
      : "";
    const colBarChanged = !!(colBar && (!colBar.hidden || colBar._html));
    const peerBarChanged = !!(peerReqBar && (peerReqBar.hidden !== (pin <= 0) || peerReqBar._html !== pHtml));
    const collieChromeChanged = colBarChanged || peerBarChanged;
    const applyCollieBars = () => {
      if (colBar) {
        colBar.hidden = true;
        colBar.classList?.remove("is-handover");
        if (colBar._html) { colBar._html = ""; colBar.innerHTML = ""; }
      }
      if (peerReqBar) {
        peerReqBar.hidden = pin <= 0;
        if (peerReqBar._html !== pHtml) { peerReqBar._html = pHtml; peerReqBar.innerHTML = pHtml; }
      }
    };
    if (collieChromeChanged) {
      if (typeof onBeforeCollieMutate === "function") {
        onBeforeCollieMutate();
        applyCollieBars();
      } else {
        preserveCollieChromeAnchor(applyCollieBars);
        syncCollieTopHeight();
      }
    }
    if (setBar) {
      setBar.hidden = true;
      setBar.classList?.remove("is-handover");
      if (setBar._html) { setBar._html = ""; setBar.innerHTML = ""; }
    }
    if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
    return collieChromeChanged;
  }
  $("#peer-req-bar")?.addEventListener("click", (e) => {
    const btn = e.target.closest("[data-peer-open]");
    if (btn) openPeerModal(btn.dataset.peerOpen || "list");
  });
  async function renderRouterModel(r) {
    const el = $("#router-model");
    if (!el) return;
    const key = [r.kind, r.model, r.effort].join("|");
    if (el._key === key) return;
    el._key = key;
    let model = r.model;
    if (!model && r.kind) {
      if (cachePreAuth) { el._key = ""; return; }
      const kind = normModelKind(r.kind);
      const cached = modelInfoResolved[kind + "@"];
      if (cached) {
        model = cached.default || "";
      } else {
        el.innerHTML = "";
        el.title = "";
        model = (await modelsFor(kind, "", { passive: true })).default || "";
      }
    }
    if (el._key !== key) return;
    const parts = [];
    if (model) {
      const fm = friendlyModelDisplay(model, { info: r.kind ? modelInfoResolved[normModelKind(r.kind) + "@"] : null, kind: r.kind, effort: r.effort, keepEffortInName: !r.effort });
      parts.push(esc(fm.name || model.split("/").pop()) + (r.model ? "" : esc(tx("common.defaultParen", "（默认）"))));
    }
    if (r.effort) parts.push(esc(tx("effort.prefix", "思考 {v}", { v: EFFORT_LABEL[r.effort] || r.effort })));
    el.innerHTML = parts.join(" · ");
    el.title = tx("collie.modelTitle", "Collie 自己用的模型{model}{effort}（设置 → Collie 与派活）", { model: model ? tx("collie.modelColon", "：{model}", { model }) : "", effort: r.effort ? tx("collie.effortComma", "，思考强度 {effort}", { effort: r.effort }) : "" });
    syncQuotaContext();
    renderCollieHead();
  }

  const CHP_NUDGE_PCT = 75;
  const CHP_RING_C = 2 * Math.PI * 6;
  const CHP_DONE_WINDOW_MS = 90000;
  let chpSig = "", chpPopSig = "", chpPopStructSig = "", chpOpen = false, chpInitBound = false, chpMaintOpen = false, chpMaintT = 0;
  let chpCloseCleanupTimer = 0, chpCloseCleanupHandler = null;
  let chpModelsInfo = null, chpModelsKind = "", chpModelsFromCache = false;
  let chpModelsLoading = false, chpModelsErr = false, chpModelsSeq = 0;
  let chpSettingsBase = null, chpSettingsLoaded = false, chpSettingsLoading = false;
  let chpSettingsStale = false, chpSettingsDirty = false, chpSettingsSeq = 0, chpSettingsInflight = null;
  let chpSettingsRouterModel = null, chpSettingsRouterKind = null, chpSettingsRouterPending = null;
  let chpSettingsHandledKey = "";
  let chpBusy = false, chpModelSaving = null, chpEffortSaving = null;
  let chpHandoverDoneAt = 0, chpPrevHandover = false;
  let chpBlockedTermPaneId = "";
  function syncCollieHeadTasksTrigger() {
    const hit = $("#collie-head-state-hit");
    if (!hit) return;
    const canOpenTerm = !!chpBlockedTermPaneId;
    hit.classList?.toggle?.("is-term-trig", canOpenTerm);
    hit.classList?.remove?.("is-side-trig");
    if (canOpenTerm) {
      const hint = tx("collie.head.blockedTermHint", "{text} · 点击查看终端", { text: collieStatus("blocked") });
      if (hit.getAttribute?.("role") !== "button") hit.setAttribute?.("role", "button");
      if (hit.getAttribute?.("tabindex") !== "0") hit.setAttribute?.("tabindex", "0");
      for (const attr of ["aria-controls", "aria-expanded"]) {
        if (hit.hasAttribute?.(attr)) hit.removeAttribute?.(attr);
      }
      if (hit.title !== hint) hit.setAttribute?.("title", hint);
      if (hit.getAttribute?.("aria-label") !== hint) hit.setAttribute?.("aria-label", hint);
    } else {
      for (const attr of ["role", "tabindex", "aria-controls", "aria-expanded", "title", "aria-label"]) {
        if (hit.hasAttribute?.(attr)) hit.removeAttribute?.(attr);
      }
      if (hit.title) hit.title = "";
    }
  }
  let chpReposRaf = 0;
  let chpEngines = null, chpEnginesLoaded = false;
  let chpEnginePreview = "", chpPreviewInfo = null, chpPreviewKind = "", chpPreviewModel = "";
  let chpPreviewEffort = "", chpPreviewEffortTouched = false;
  let chpPreviewLoading = false, chpPreviewErr = false, chpPreviewSeq = 0;
  let chpEngineSaving = false, chpEngineCanceling = false, chpRestoringPrimary = false, chpEngineErr = "", chpEngineBusyForce = false, chpEngineMenuOpen = false;
  function chpFocusEl(el) {
    if (el && typeof el.focus === "function" && !el.disabled) {
      try { el.focus({ preventScroll: true }); } catch { try { el.focus(); } catch {} }
    }
  }

  const CHP_ENGINE_SHORT = { claude: "Claude", codex: "Codex", antigravity: "Antigravity", cursor: "Cursor", pi: "Pi", omp: "Oh My Pi" };

  const chpPopEl = () => $("#collie-head-pop");
  const chpBtnEl = () => $("#collie-head-btn");
  const chpSheetBtnEl = () => $("#mob-sheet-head-btn");
  const chpCtrlEl = () => $("#mob-sheet-ctrl");
  const chpCtrlInnerEl = () => $("#mob-sheet-ctrl-inner");
  const MOB_DOG_CTX_WARN_PCT = 70;
  const MOB_DOG_RING_C = 2 * Math.PI * 19;
  let chpInlineOpen = false;
  function chpNudgePct() { return CHP_NUDGE_PCT; }
  function mobDogCtxWarnPct() { return MOB_DOG_CTX_WARN_PCT; }
  function isCollieHeadPopOpen() { return !!chpOpen; }
  function isMobSheetCtrlOpen() { return !!chpInlineOpen; }
  function chpAnyOpen() { return !!(chpOpen || chpInlineOpen); }
  function chpHostEl() { return chpInlineOpen ? chpCtrlInnerEl() : chpPopEl(); }
  function chpInHost(el) {
    if (!el) return false;
    const host = chpHostEl();
    if (host && host.contains && host.contains(el)) return true;
    if (chpInlineOpen) {
      const sub2 = $("#mob-sheet-sub2");
      if (sub2 && sub2.contains && sub2.contains(el)) return true;
    }
    return false;
  }
  function chpAnchorBtnEl() { return chpBtnEl(); }
  function syncChpExpanded(open) {
    chpBtnEl()?.setAttribute?.("aria-expanded", open ? "true" : "false");
  }
  function syncSheetCtrlExpanded(open) {
    chpSheetBtnEl()?.setAttribute?.("aria-expanded", open ? "true" : "false");
  }
  function chpResetEnginePreviewState() {
    if (chpEngineSaving || !chpEnginePreview) return;
    chpPreviewSeq++;
    chpEnginePreview = "";
    chpPreviewInfo = null;
    chpPreviewKind = "";
    chpPreviewModel = "";
    chpPreviewEffort = "";
    chpPreviewEffortTouched = false;
    chpPreviewLoading = false;
    chpPreviewErr = false;
    chpEngineErr = "";
    chpEngineBusyForce = false;
    chpPopSig = "";
  }
  function clearMobSheetCollieState() {
    chpInlineOpen = false;
    chpEngineMenuOpen = false;
    chpResetEnginePreviewState();
    const inner = chpCtrlInnerEl();
    syncChpMaint(inner, false);
    syncSheetCtrlExpanded(false);
  }
  function prepareMobSheetColliePage(opts = {}) {
    const inner = chpCtrlInnerEl();
    if (!inner) return;
    if (chpOpen) closeCollieHeadPop();
    const desktopPop = chpPopEl();
    if (desktopPop && !chpOpen && desktopPop.innerHTML) {
      desktopPop.innerHTML = "";
      chpPopSig = "";
      chpPopStructSig = "";
    }
    chpInlineOpen = true;
    chpEngineMenuOpen = false;
    chpMaintOpen = false;
    chpPopSig = "";
    chpPopStructSig = "";
    syncSheetCtrlExpanded(true);
    chpHydrateFromCache(chpCurrentKind());
    const popDataTask = ensureChpPopData(chpCurrentKind(), { deferRender: true });
    renderCollieHead();
    renderCollieHeadPop();
    const clip = $("#mob-sheet-ctrl-clip");
    if (clip) clip.scrollTop = 0;
    const openedChecked = chpResolvedCheckedModel(sup.router);
    if (opts.focusInside) {
      if (typeof scheduleMobSheetFocus === "function") {
        scheduleMobSheetFocus("collie", () => {
          const innerEl = chpCtrlInnerEl();
          return innerEl?.querySelector?.('[role="radio"][aria-checked="true"], [data-sheet-push="engine"], button:not(:disabled)') || $("#mob-sheet-back");
        });
      } else {
        requestAnimationFrame(() => { if (chpInlineOpen) chpFocusInsidePop(true); });
      }
    }
    popDataTask.then(() => {
      if (!chpInlineOpen) return;
      const settledChecked = chpResolvedCheckedModel(sup.router);
      renderCollieHeadPop();
      if (opts.focusInside && (typeof mobSheetTopPage !== "function" || mobSheetTopPage() === "collie")) {
        chpFocusInsidePop(openedChecked !== settledChecked);
      }
    }).catch(() => {});
    ensureChpEngines().then(() => {
      if (chpInlineOpen) renderCollieHeadPop();
    }).catch(() => {});
    if (typeof ensureQuotaLoaded === "function") {
      ensureQuotaLoaded({ silent: true }).catch(() => {});
    }
  }
  function closeMobSheetCtrl(opts = {}) {
    const wasOpen = chpInlineOpen;
    if (typeof popMobSheetToRoot === "function" && typeof mobSheetDepth === "function" && mobSheetDepth() > 0) {
      popMobSheetToRoot(opts);
    } else if (typeof resetMobSheetStack === "function" && typeof mobSheetDepth === "function" && mobSheetDepth() > 0) {
      if (opts.immediate) {
        resetMobSheetStack({ immediate: true });
      } else {
        _mobSheetStack = ["root"];
        clearMobSheetCollieState();
        if (typeof syncMobSheetStackDOM === "function") syncMobSheetStackDOM(opts);
      }
    } else {
      clearMobSheetCollieState();
      const ctrl = chpCtrlEl();
      $(".side")?.classList?.remove?.("is-ctrl-open");
      if (ctrl) {
        ctrl.classList?.remove?.("is-open", "is-active", "is-under", "is-off-right");
        ctrl.setAttribute?.("aria-hidden", "true");
        ctrl.hidden = true;
      }
    }
    if (wasOpen && opts.restoreFocus) chpFocusEl(chpSheetBtnEl());
  }
  function setMobSheetCtrlOpen(next, opts = {}) {
    const ctrl = chpCtrlEl();
    const inner = chpCtrlInnerEl();
    if (!ctrl || !inner) return;
    if (!next) {
      closeMobSheetCtrl(opts);
      return;
    }
    if (typeof pushMobSheetPage === "function" && typeof isMobileBottomSheetActive === "function" && isMobileBottomSheetActive()) {
      pushMobSheetPage("collie", opts);
      return;
    }
    prepareMobSheetColliePage(opts);
    $(".side")?.classList?.add?.("is-ctrl-open");
    ctrl.hidden = false;
    ctrl.setAttribute?.("aria-hidden", "false");
    ctrl.classList?.add?.("is-open", "is-active");
  }
  const chpClampPct = (v) => { const n = Number(v) || 0; return Math.max(0, Math.min(100, Math.round(n))); };
  function chpCompactTokens(n) {
    n = Number(n) || 0;
    if (n >= 1_000_000) { const v = n / 1_000_000; return (v >= 10 ? Math.round(v) : Math.round(v * 10) / 10) + "M"; }
    if (n >= 1000) return Math.round(n / 1000) + "k";
    return String(n);
  }
  function chpCssEsc(v) {
    try { if (typeof CSS !== "undefined" && typeof CSS.escape === "function") return CSS.escape(String(v)); } catch {}
    return String(v).replace(/["\\]/g, "\\$&");
  }
  function chpPopShown(pop) {
    if (!pop) return false;
    if (pop.classList && pop.classList.contains("chp-fallback-open")) return true;
    return isPopoverShown(pop);
  }
  function supportsChpNativeAnchor() {
    return supportsNativeAnchorPositioning();
  }
  const chpKindKey = (k) => (k === "antigravity" ? "agy" : k === "cursor-agent" ? "cursor" : k === "oh-my-pi" ? "omp" : (k || "claude"));
  const chpRouterKindKey = (k) => (k ? chpKindKey(k) : "");
  const chpHasRouterSnap = (r) => !!(r && (r.kind || r.model || r.status || r.alive || r.pending));
  const chpRouterSyncKey = (r) => {
    r = r || {};
    return [chpRouterKindKey(r.kind || ""), typeof r.model === "string" ? r.model : "", r.pending ? 1 : 0].join("|");
  };
  function chpCancelSettingsRefresh() {
    chpSettingsSeq++;
    chpSettingsLoading = false;
    chpSettingsInflight = null;
  }
  function chpSyncSettingsBase(settings, router = sup.router) {
    if (!settings || typeof settings !== "object") return;
    chpSettingsBase = { ...settings };
    chpSettingsLoaded = true;
    chpSettingsLoading = false;
    chpSettingsInflight = null;
    chpSettingsStale = false;
    chpSettingsDirty = false;
    chpSettingsHandledKey = "";
    const r = router || {};
    if (chpHasRouterSnap(r)) {
      chpSettingsRouterModel = typeof r.model === "string" ? r.model : "";
      chpSettingsRouterKind = chpRouterKindKey(r.kind || "");
      chpSettingsRouterPending = !!r.pending;
      chpSaveSettingsCache(settings, r);
    } else {
      chpSettingsRouterModel = null;
      chpSettingsRouterKind = null;
      chpSettingsRouterPending = null;
    }
  }
  function chpInvalidateSettingsCache(opts = {}) {
    chpCancelSettingsRefresh();
    chpSettingsDirty = true;
    if (opts.stale) chpSettingsStale = true;
    if (opts.engines) chpEnginesLoaded = false;
  }
  function chpSettingsDrifted(r = sup.router) {
    if (!chpSettingsLoaded || !chpSettingsBase) return false;
    if (chpSettingsStale) return true;
    r = r || {};
    const settingsModel = typeof chpSettingsBase.router_model === "string" ? chpSettingsBase.router_model : "";
    const settingsKind = chpRouterKindKey(chpSettingsBase.router_kind || "");
    const runningModel = typeof r.model === "string" ? r.model : "";
    const runningKind = chpRouterKindKey(r.kind || "");
    const pending = !!r.pending;
    if (chpSettingsRouterModel !== null && runningModel !== chpSettingsRouterModel && runningModel !== settingsModel) {
      return true;
    }
    if (chpSettingsRouterKind && runningKind && runningKind !== chpSettingsRouterKind && runningKind !== settingsKind) {
      return true;
    }
    if (chpSettingsRouterPending === true && !pending && runningModel !== settingsModel) {
      return true;
    }
    return false;
  }
  function chpUseSettingsBase(r = sup.router) {
    if (r && r.fallback_active) return false;
    return chpSettingsLoaded && !!chpSettingsBase && !chpSettingsDrifted(r);
  }
  function chpResolvedCheckedModel(r = sup.router) {
    r = r || {};
    if (chpUseSettingsBase(r)) {
      return typeof chpSettingsBase.router_model === "string" ? chpSettingsBase.router_model : "";
    }
    return typeof r.model === "string" ? r.model : "";
  }
  const CHP_EFFORT_DOWNGRADE = {
    ultra: ["max", "xhigh", "high", "medium", "low"],
    max: ["xhigh", "high", "medium", "low"],
    xhigh: ["high", "medium", "low"],
    high: ["medium", "low"],
    medium: ["low"],
  };
  function chpAlignEffort(rawEffort, choices) {
    if (!Array.isArray(choices) || choices.length === 0) return "";
    const norm = normalizeEffortValue(rawEffort);
    if (!norm) return "";
    const exact = choices.find((c) => normalizeEffortValue(c) === norm);
    if (exact) return exact;
    const chain = CHP_EFFORT_DOWNGRADE[norm];
    if (chain) {
      for (const cand of chain) {
        const hit = choices.find((c) => normalizeEffortValue(c) === cand);
        if (hit) return hit;
      }
    }
    return "";
  }
  // Thinking effort picked in the header popover: saved settings win (an empty
  // string or omitted omitempty field means 默认), the live router value is only
  // the fallback before the first /api/super/settings refresh or when the
  // settings snapshot drifted.
  function chpResolvedEffort(r = sup.router) {
    r = r || {};
    if (chpUseSettingsBase(r)) {
      return normalizeEffortValue(typeof chpSettingsBase.router_effort === "string" ? chpSettingsBase.router_effort : "");
    }
    const raw = ((chpSettingsBase && chpSettingsBase.router_effort) || r.effort || "");
    return normalizeEffortValue(raw);
  }
  function chpCurrentKind() {
    const r = sup.router || {};
    const raw = (chpUseSettingsBase(r) && chpSettingsBase.router_kind) || r.kind || (chpSettingsBase && chpSettingsBase.router_kind) || "claude";
    return chpKindKey(raw);
  }
  const chpWebKindOf = (k) => (k === "agy" ? "antigravity" : k === "cursor-agent" ? "cursor" : k === "oh-my-pi" ? "omp" : (k || "claude"));
  function chpCurrentWebKind() {
    const r = sup.router || {};
    const fromSettings = chpUseSettingsBase(r) && chpSettingsBase.router_kind;
    if (fromSettings) return chpWebKindOf(fromSettings);
    return chpWebKindOf(r.kind || (chpSettingsBase && chpSettingsBase.router_kind) || "claude");
  }
  function chpEngineLabel(webKind) {
    const wk = webKind ? chpWebKindOf(webKind) : "";
    const e = (chpEngines || []).find((x) => x && x.kind === wk);
    return (e && e.label) || CHP_ENGINE_SHORT[wk] || webKind;
  }

  function chpSaveModelsCache(kind, info) {
    if (!kind || !hasModelCatalog(info) || typeof store === "undefined") return;
    const key = chpKindKey(kind);
    const models = info.models.slice(0, 64).filter((m) => m && m.id).map((m) => {
      const o = { id: String(m.id) };
      if (m.label) o.label = String(m.label);
      if (m.note) o.note = String(m.note);
      if (Array.isArray(m.efforts)) o.efforts = m.efforts.slice(0, 12);
      return o;
    });
    if (!models.length) return;
    store.set("chp.models." + key, {
      default: typeof info.default === "string" ? info.default : "",
      efforts: Array.isArray(info.efforts) ? info.efforts.slice(0, 12) : [],
      models,
    });
  }
  function chpLoadModelsCache(kind) {
    if (!kind || typeof store === "undefined") return null;
    const raw = store.get("chp.models." + chpKindKey(kind), null);
    return hasModelCatalog(raw) ? raw : null;
  }
  function chpSaveEnginesCache(list) {
    if (!Array.isArray(list) || !list.length || typeof store === "undefined") return;
    const slim = list.slice(0, 32).filter((e) => e && e.kind).map((e) => ({
      kind: String(e.kind),
      label: e.label ? String(e.label) : "",
      installed: e.installed !== false,
      ...(e.plugin ? { plugin: true } : {}),
    }));
    if (slim.length) store.set("chp.engines", slim);
  }
  function chpLoadEnginesCache() {
    if (typeof store === "undefined") return null;
    const raw = store.get("chp.engines", null);
    return Array.isArray(raw) && raw.length ? raw : null;
  }
  function chpSaveSettingsCache(settings, router) {
    if (!settings || typeof settings !== "object" || typeof store === "undefined") return;
    const r = router || {};
    if (r.fallback_active || r.pending) return;
    store.set("chp.settings", {
      router_kind: typeof settings.router_kind === "string" ? settings.router_kind : "",
      router_model: typeof settings.router_model === "string" ? settings.router_model : "",
      router_effort: typeof settings.router_effort === "string" ? settings.router_effort : "",
      live_kind: chpRouterKindKey(r.kind || ""),
      live_model: typeof r.model === "string" ? r.model : "",
    });
  }
  function chpHydrateFromCache(kind) {
    const r = sup.router || {};
    if (!chpSettingsLoaded && !chpSettingsBase && chpHasRouterSnap(r) && !r.fallback_active && !r.pending) {
      const autoSet = autoCache?.settings?.data?.settings;
      const saved = autoSet && typeof autoSet === "object"
        ? { router_kind: autoSet.router_kind || "", router_model: autoSet.router_model || "", router_effort: autoSet.router_effort || "", live_kind: chpRouterKindKey(r.kind || ""), live_model: typeof r.model === "string" ? r.model : "" }
        : (typeof store !== "undefined" ? store.get("chp.settings", null) : null);
      if (saved && typeof saved === "object"
        && saved.live_kind === chpRouterKindKey(r.kind || "")
        && saved.live_model === (typeof r.model === "string" ? r.model : "")) {
        chpSettingsBase = {
          ...(autoSet && typeof autoSet === "object" ? autoSet : {}),
          router_kind: saved.router_kind,
          router_model: saved.router_model,
          router_effort: saved.router_effort,
        };
        chpSettingsLoaded = true;
        chpSettingsDirty = true;
        chpSettingsStale = false;
        chpSettingsRouterModel = saved.live_model;
        chpSettingsRouterKind = saved.live_kind;
        chpSettingsRouterPending = false;
      }
    }
    const key = chpKindKey(kind || chpCurrentKind());
    if (chpModelsKind !== key || !hasModelCatalog(chpModelsInfo)) {
      const mem = chpCatalogForKind(key);
      if (hasModelCatalog(mem)) {
        chpModelsKind = key;
        chpModelsInfo = mem;
        chpModelsFromCache = false;
        chpModelsErr = false;
      } else {
        const persisted = chpLoadModelsCache(key);
        if (hasModelCatalog(persisted)) {
          chpModelsKind = key;
          chpModelsInfo = persisted;
          chpModelsFromCache = true;
          chpModelsErr = false;
        }
      }
    }
    if (!chpEnginesLoaded && (!Array.isArray(chpEngines) || !chpEngines.length)) {
      const memEng = Array.isArray(onb?.data?.engines) && onb.data.engines.length ? onb.data.engines : null;
      const cachedEng = memEng || chpLoadEnginesCache();
      if (cachedEng) chpEngines = cachedEng;
    }
  }

  async function ensureChpEngines(force) {
    if (chpEnginesLoaded && !force) return chpEngines;
    try {
      const data = await api("/api/super/engines");
      chpEngines = Array.isArray(data && data.engines) ? data.engines : [];
      chpEnginesLoaded = true;
      chpSaveEnginesCache(chpEngines);
    } catch {
      if (!Array.isArray(chpEngines)) chpEngines = [];
    }
    if (chpAnyOpen()) renderCollieHeadPop();
    return chpEngines;
  }

  // Single source of truth for the trigger's dot + human-readable status.
  function chpHeadState(r) {
    const pct = chpClampPct(r && r.context);
    const handover = !!(r && r.handover) || chpOptimisticHandover;
    if (handover) {
      return { dot: "working", human: tx("collie.head.handoverBusy", "正在整理记忆…"), active: true, warn: false, pct, handover: true };
    }
    const st = (r && r.status) || "idle";
    if (st === "working" || st === "waiting") {
      if (r && r.health === "stuck") {
        return { dot: "error", human: tx("collie.head.stuck", "疑似卡住"), active: true, warn: false, health: "stuck", pct, handover: false };
      }
      if (r && r.health === "slow") {
        return { dot: "warn", human: tx("collie.head.slow", "处理较久"), active: true, warn: false, health: "slow", pct, handover: false };
      }
      if (r && r.turn_kind === "background") {
        return { dot: "working", human: tx("collie.head.background", "后台处理中"), active: false, warn: false, pct, handover: false };
      }
      return { dot: "working", human: tx("collie.head.thinking", "在想…"), active: true, warn: false, pct, handover: false };
    }
    if (st === "starting" || st === "dreaming") {
      if (st === "starting" && r && r.turn_kind === "background") {
        return { dot: collieDot(st), human: tx("collie.head.background", "后台处理中"), active: false, warn: false, pct, handover: false };
      }
      return { dot: collieDot(st), human: collieStatus(st), active: true, warn: false, pct, handover: false };
    }
    if (st === "blocked") {
      return { dot: "blocked", human: collieStatus("blocked"), active: false, warn: false, pct, handover: false };
    }
    if (st === "failed") {
      return { dot: "failed", human: collieStatus("failed"), active: false, warn: false, pct, handover: false };
    }
    const n = (sup.workers || []).filter((w) => workerBusy(w)).length;
    const alive = !!(r && r.alive);
    const warn = alive && pct >= CHP_NUDGE_PCT;
    if (n > 0) {
      return { dot: "running", human: tx("collie.head.tasksRunning", "{n} 个任务在跑", { n }), active: true, warn, pct, handover: false };
    }
    if (sup.paused) {
      return { dot: "idle", human: tx("collie.head.paused", "已暂停"), active: false, warn, pct, handover: false };
    }
    const errSt = routerErrorHeadState(r);
    if (errSt) {
      return { ...errSt, active: false, warn: false, pct, handover: false };
    }
    if (!alive) {
      return { dot: "asleep", human: tx("collie.head.asleep", "休眠中"), active: false, warn: false, pct, handover: false };
    }
    return { dot: "online", human: tx("collie.head.online", "在线"), idle: true, active: false, warn, pct, handover: false };
  }

  const chpWarmCatalogKeys = new Set();
  function chpCandidateKinds(r, primaryKind = "") {
    const setObj = (chpSettingsLoaded && chpSettingsBase) || autoCache?.settings?.data?.settings || null;
    const preferSet = !!(setObj?.router_kind) && !r?.fallback_active && (!chpSettingsLoaded || !chpSettingsDrifted(r));
    const raw = preferSet
      ? [primaryKind, setObj.router_kind, r?.kind || "", onb.data?.current || ""]
      : [primaryKind, r?.kind || "", setObj?.router_kind || "", onb.data?.current || ""];
    const out = [];
    for (const k of raw) {
      const nk = chpRouterKindKey(k);
      if (nk && !out.includes(nk)) out.push(nk);
    }
    return out;
  }
  function chpCatalogForKind(k) {
    if (!k) return null;
    const nk = typeof normModelKind === "function" ? normModelKind(k) : k;
    for (const info of [
      chpModelsKind === k ? chpModelsInfo : null,
      chpModelsKind === nk ? chpModelsInfo : null,
      modelInfoResolved[k + "@"],
      modelInfoResolved[nk + "@"],
      onbModelInfo(chpWebKindOf(k)),
    ]) {
      if (info && Array.isArray(info.models) && info.models.length) return info;
    }
    return null;
  }
  function chpResolveModelLabel(rawId, r, opts = {}) {
    const id = String(rawId || "").trim();
    if (!id) return "";
    const kinds = chpCandidateKinds(r, opts.primaryKind || "");
    const sepEffort = normalizeEffortValue(opts.effort);
    const keepEff = !sepEffort;
    for (const k of kinds) {
      const info = chpCatalogForKind(k);
      const hit = info?.models?.find((m) => m && m.id === id && (m.label || m.displayName || m.display_name));
      if (hit) return friendlyModelDisplay(id, { info, kind: k, effort: sepEffort, keepEffortInName: keepEff }).name;
    }
    for (const info of Object.values(modelInfoResolved)) {
      const hit = info?.models?.find((m) => m && m.id === id && (m.label || m.displayName || m.display_name));
      if (hit) return friendlyModelDisplay(id, { info, effort: sepEffort, keepEffortInName: keepEff }).name;
    }
    if (!cachePreAuth && typeof modelsFor === "function") {
      for (const k of kinds) {
        const nk = typeof normModelKind === "function" ? normModelKind(k) : k;
        if (hasModelCatalog(modelInfoResolved[nk + "@"])) continue;
        const warmKey = `${nk}|${id}`;
        if (chpWarmCatalogKeys.has(warmKey)) continue;
        chpWarmCatalogKeys.add(warmKey);
        modelsFor(nk, "", { passive: true }).then((info) => {
          if (hasModelCatalog(info)) renderCollieHead();
        }).catch(() => {});
      }
    }
    return friendlyModelDisplay(id, { effort: sepEffort, keepEffortInName: keepEff }).name;
  }
  function chpQueuedSwitch(r = sup.router) {
    const ps = r && r.pending_switch;
    return ps && typeof ps === "object" && typeof ps.kind === "string" && ps.kind ? ps : null;
  }
  function chpQueuedSwitchSig(ps) {
    if (!ps) return "";
    return [ps.kind || "", ps.label || "", ps.model || "", ps.effort || "", ps.effort_explicit ? 1 : 0, ps.queued_at || ""].join("~");
  }
  function chpQueuedSwitchTarget(ps, r = sup.router) {
    if (!ps || !ps.kind) return "";
    const parts = [];
    const engName = (ps.label && String(ps.label).trim()) || chpEngineLabel(ps.kind);
    if (engName) parts.push(engName);
    const eff = normalizeEffortValue(ps.effort || "");
    const modelLbl = ps.model ? chpResolveModelLabel(ps.model, r, { primaryKind: ps.kind, effort: eff }) : "";
    if (modelLbl) parts.push(modelLbl);
    const effLbl = eff ? chpHeadEffortLabel(eff) : "";
    if (effLbl) {
      const escRe = (s) => new RegExp("\\(" + s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "\\)\\s*$", "i");
      const inModel = modelLbl && (escRe(eff).test(modelLbl) || (effLbl !== eff && escRe(effLbl).test(modelLbl)));
      if (!inModel) parts.push(effLbl);
    }
    return parts.join(" · ");
  }
  function chpHeadEngineKind(r) {
    const ps = !(r && (r.handover || chpOptimisticHandover)) ? chpQueuedSwitch(r) : null;
    const kinds = chpCandidateKinds(r, ps ? ps.kind : "");
    if (!kinds.length) return "";
    for (const k of kinds) {
      const raw = String(k || "").trim().toLowerCase();
      const alias = KIND_GLYPH_ALIAS[raw] || raw;
      if ((alias && GLYPHS[alias]) || (raw && pluginById.has(raw)) || inferBrandGlyphKey(raw)) return k;
    }
    return kinds[0];
  }
  function chpHeadEffort(r) {
    r = r || {};
    if (r.alive && r.pending) return "";
    if (!(r.handover || chpOptimisticHandover) && chpQueuedSwitch(r)) return "";
    const raw = r.alive
      ? (typeof r.effort === "string" ? r.effort : (chpUseSettingsBase(r) ? chpSettingsBase.router_effort : ""))
      : ((chpUseSettingsBase(r) && typeof chpSettingsBase.router_effort === "string" ? chpSettingsBase.router_effort : "") || r.effort || "");
    const eff = String(raw || "").trim().toLowerCase();
    if (!eff || eff === "default") return "";
    return eff;
  }
  function chpHeadEffortLabel(rawEffort) {
    const eff = String(rawEffort || "").trim().toLowerCase();
    if (!eff || eff === "default") return "";
    return EFFORT_LABEL[eff] || eff;
  }
  function chpPendingTargetName(r) {
    if (chpPendingModelName) return chpPendingModelName;
    const setObj = (chpSettingsLoaded && chpSettingsBase) || autoCache?.settings?.data?.settings;
    const targetModel = setObj && typeof setObj.router_model === "string" ? setObj.router_model : null;
    if (targetModel === null || targetModel === (r?.model || "")) return "";
    if (targetModel === "") return tx("collie.head.modelDefault", "默认模型");
    return chpResolveModelLabel(targetModel, r, { primaryKind: setObj.router_kind || r?.kind || "claude" });
  }
  function chpHeadModelText(r) {
    r = r || {};
    const ps = !(r.handover || chpOptimisticHandover) ? chpQueuedSwitch(r) : null;
    if (ps) {
      const target = chpQueuedSwitchTarget(ps, r);
      if (target) return tx("collie.head.engineQueuedSub", "本轮后切至 {target}", { target });
    }
    if (r.alive && r.pending) {
      const pendingName = chpPendingTargetName(r);
      if (pendingName) {
        return (r.handover || chpOptimisticHandover)
          ? tx("collie.head.modelSwitchingSub", "正在切换至 {name}…", { name: pendingName })
          : tx("collie.head.modelPendingSub", "已选 {name} · 空闲后生效", { name: pendingName });
      }
    }
    const kinds = chpCandidateKinds(r);
    const primaryKind = kinds[0] || "";
    let defId = "";
    for (const k of kinds) {
      const info = chpCatalogForKind(k);
      if (info?.default) { defId = info.default; break; }
    }
    const rawId = (r.alive ? r.model : (chpResolvedCheckedModel(r) || r.model)) || r.model || chpResolvedCheckedModel(r) || onb.data?.model || defId || "";
    if (!rawId) return primaryKind ? tx("collie.head.modelDefault", "默认模型") : "";
    return chpResolveModelLabel(rawId, r, { primaryKind, effort: chpHeadEffort(r) });
  }
  function chpHeadRawModelId(r) {
    r = r || {};
    const kinds = chpCandidateKinds(r);
    let defId = "";
    for (const k of kinds) {
      const info = chpCatalogForKind(k);
      if (info?.default) { defId = info.default; break; }
    }
    return (r.alive ? r.model : (chpResolvedCheckedModel(r) || r.model)) || r.model || chpResolvedCheckedModel(r) || onb.data?.model || defId || "";
  }

  function renderCollieHead(r) {
    const btn = chpBtnEl(), dot = $("#collie-head-dot"), human = $("#collie-head-human");
    const engEl = $("#collie-head-eng"), modelEl = $("#collie-head-model"), effortEl = $("#collie-head-effort");
    const nudge = $("#collie-head-nudge"), nudgePct = $("#collie-head-nudge-pct");
    const ringFill = $("#collie-head-ring-fill"), ringSvg = $("#collie-head-ring");
    if (!btn || !dot || !human) return;
    r = r || (sup.router || {});
    chpHandleLiveRouter(r);
    if (r.handover) {
      chpClearOptimisticHandover();
      chpPrevHandover = true;
    } else if (chpPrevHandover) {
      chpPrevHandover = false;
      chpHandoverDoneAt = Date.now();
    }
    const st = chpHeadState(r);
    const barText = st.idle ? "" : st.human;
    chpBlockedTermPaneId = isRouterBlockedNoAskCard(r) ? resolveRouterPaneId(r) : "";
    const modelText = chpHeadModelText(r);
    const engKind = modelText ? chpHeadEngineKind(r) : "";
    const engHtml = engKind ? engineGlyph(engKind) : "";
    const engName = engKind ? engineDisplayName(engKind) : "";
    const rawModelId = modelText ? chpHeadRawModelId(r) : "";
    const rawEffort = modelText ? chpHeadEffort(r) : "";
    const effortLabel = rawEffort ? chpHeadEffortLabel(rawEffort) : "";
    const effortEscRe = (s) => new RegExp("\\(" + s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "\\)\\s*$", "i");
    const effortInLabel = rawEffort && (
      effortEscRe(rawEffort).test(modelText)
      || (effortLabel && effortLabel !== rawEffort && effortEscRe(effortLabel).test(modelText))
    );
    const effortText = effortLabel && !effortInLabel ? `· ${effortLabel}` : "";
    const dotCls = st.warn ? "warn" : st.dot;
    const mobCtxWarn = !!(r.alive && !r.handover && !chpOptimisticHandover && st.pct >= MOB_DOG_CTX_WARN_PCT);
    const liveBusy = typeof countLiveBusyTasks === "function" ? countLiveBusyTasks() : 0;
    const mobSheetBusyOverride = liveBusy > 0 && (st.dot === "online" || st.dot === "running" || st.dot === "asleep");
    const sheetDotCls = mobCtxWarn ? "warn" : (mobSheetBusyOverride ? "running" : dotCls);
    const sheetStateText = mobSheetBusyOverride
      ? tx("collie.head.tasksRunning", "{n} 个任务在跑", { n: liveBusy })
      : (st.human || "");
    const queuedSw = !(r.handover || chpOptimisticHandover) ? chpQueuedSwitch(r) : null;
    const idName = identityDisplayName();
    const sig = [curLang(), idName, dotCls, barText, sheetDotCls, sheetStateText, liveBusy, mobCtxWarn ? 1 : 0, engHtml, engName, modelText, rawModelId, effortText, chpQueuedSwitchSig(queuedSw), st.active ? 1 : 0, st.warn ? 1 : 0, st.pct, chpOpen ? 1 : 0, chpInlineOpen ? 1 : 0].join("|");
    if (sig !== chpSig) {
      chpSig = sig;
      dot.className = "dot sm " + dotCls;
      const dotSlot = dot.parentElement?.classList?.contains?.("chp-dot-slot") ? dot.parentElement : null;
      if (dotSlot) dotSlot.hidden = dotCls === "online" || dotCls === "running";
      human.textContent = barText;
      human.classList.toggle("is-active", !!st.active);
      if (engEl) {
        if (engHtml) {
          if (engEl.innerHTML !== engHtml) engEl.innerHTML = engHtml;
          if (engEl.title !== engName) engEl.title = engName;
          engEl.hidden = false;
        } else {
          engEl.title = "";
          engEl.hidden = true;
        }
      }
      if (modelEl) {
        modelEl.textContent = modelText;
        modelEl.title = queuedSw ? modelText : (rawModelId && rawModelId !== modelText ? rawModelId : "");
        modelEl.hidden = !modelText;
      }
      if (effortEl) {
        effortEl.textContent = effortText;
        effortEl.hidden = !effortText;
      }
      if (nudge) nudge.hidden = !st.warn;
      if (nudgePct) nudgePct.textContent = st.pct + "%";
      if (ringFill?.style?.setProperty) {
        ringFill.style.setProperty("stroke-dasharray", CHP_RING_C.toFixed(2));
        ringFill.style.setProperty("stroke-dashoffset", (CHP_RING_C * (1 - st.pct / 100)).toFixed(2));
      }
      if (ringSvg) ringSvg.classList.toggle("is-warn", !!st.warn);
      const mobDrawerBtn = $("#mob-drawer-btn");
      const mobRingFill = $("#mob-dog-ring-fill");
      const hasSheetCtx = !!(r.alive && st.pct > 0);
      if (mobDrawerBtn) {
        mobDrawerBtn.classList.toggle("is-ctx-warn", mobCtxWarn);
      }
      if (mobRingFill?.style?.setProperty) {
        mobRingFill.style.setProperty("stroke-dasharray", MOB_DOG_RING_C.toFixed(2));
        mobRingFill.style.setProperty("stroke-dashoffset", (MOB_DOG_RING_C * (1 - (mobCtxWarn ? st.pct : 0) / 100)).toFixed(2));
      }
      const sheetBtn = chpSheetBtnEl();
      const sheetName = $("#mob-sheet-name");
      const sheetDot = $("#mob-sheet-dot");
      const sheetState = $("#mob-sheet-state");
      const sheetEng = $("#mob-sheet-eng");
      const sheetModel = $("#mob-sheet-model");
      const sheetCtx = $("#mob-sheet-ctx");
      if (sheetName && sheetName.textContent !== idName) sheetName.textContent = idName;
      if (sheetDot) sheetDot.className = "dot sm msm-dot " + sheetDotCls;
      if (sheetState) sheetState.textContent = sheetStateText;
      if (sheetEng) {
        if (engHtml) {
          if (sheetEng.innerHTML !== engHtml) sheetEng.innerHTML = engHtml;
          sheetEng.hidden = false;
        } else {
          sheetEng.hidden = true;
        }
      }
      const subModel = modelText ? (effortText ? `${modelText} ${effortText}` : modelText) : tx("collie.head.popTitle", "切换模型、引擎与查看上下文");
      if (sheetModel) sheetModel.textContent = subModel;
      if (sheetCtx) {
        sheetCtx.hidden = !hasSheetCtx;
        sheetCtx.textContent = hasSheetCtx ? `· ${st.pct}%` : "";
        sheetCtx.classList.toggle("is-warn", !!(mobCtxWarn || st.warn));
      }
      if (sheetBtn) {
        const parts = [idName];
        if (sheetStateText) parts.push(sheetStateText);
        if (modelText) parts.push(modelText);
        if (hasSheetCtx) parts.push(`${st.pct}%`);
        const tip = parts.join(" · ");
        if (tip) {
          sheetBtn.title = tip;
          sheetBtn.setAttribute("aria-label", `${tip} · ${tx("collie.head.popTitle", "切换模型、引擎与查看上下文")}`);
        }
      }
      if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar(r);
    }
    syncCollieHeadTasksTrigger();
    syncChpExpanded(chpOpen);
    syncSheetCtrlExpanded(chpInlineOpen);
    if (chpAnyOpen()) renderCollieHeadPop();
  }

  function refreshChpSettings(opts = {}) {
    const force = !!opts?.force;
    if (chpSettingsLoading && chpSettingsInflight && !force) return chpSettingsInflight;
    const seq = ++chpSettingsSeq;
    const routerSnap = sup.router ? { ...sup.router } : {};
    chpSettingsLoading = true;
    const task = (async () => {
      try {
        const data = await api("/api/super/settings");
        if (seq !== chpSettingsSeq) return chpSettingsBase;
        if (data && data.settings && typeof data.settings === "object") {
          cacheSettingsData(data);
          chpSyncSettingsBase(data.settings, routerSnap);
        }
      } catch {} finally {
        if (seq === chpSettingsSeq) {
          chpSettingsLoading = false;
          chpSettingsInflight = null;
        }
      }
      return chpSettingsBase;
    })();
    chpSettingsInflight = task;
    return task;
  }

  function chpHandleLiveRouter(r = sup.router) {
    if (!chpSettingsLoaded || !chpSettingsBase) return;
    r = r || {};
    if (!chpHasRouterSnap(r)) return;
    const settingsModel = typeof chpSettingsBase.router_model === "string" ? chpSettingsBase.router_model : "";
    const settingsKind = chpRouterKindKey(chpSettingsBase.router_kind || "");
    const runningModel = typeof r.model === "string" ? r.model : "";
    const runningKind = chpRouterKindKey(r.kind || "");
    const pending = !!r.pending;

    // Seed baseline if settings were loaded before the first live router snapshot.
    if (chpSettingsRouterModel === null) {
      chpSettingsRouterModel = runningModel;
      chpSettingsRouterKind = runningKind;
      chpSettingsRouterPending = pending;
      return;
    }

    const modelChanged = runningModel !== chpSettingsRouterModel;
    const kindChanged = !!chpSettingsRouterKind && !!runningKind && runningKind !== chpSettingsRouterKind;
    const pendingChanged = chpSettingsRouterPending !== null && pending !== chpSettingsRouterPending;
    if (!modelChanged && !kindChanged && !pendingChanged) return;

    const modelMatches = runningModel === settingsModel;
    const kindMatches = !runningKind || !settingsKind || runningKind === settingsKind;

    if (modelMatches && kindMatches && !pending) {
      chpSettingsRouterModel = runningModel;
      if (runningKind) chpSettingsRouterKind = runningKind;
      chpSettingsRouterPending = false;
      chpSettingsStale = false;
      chpSettingsHandledKey = "";
      return;
    }

    const liveKey = chpRouterSyncKey(r);
    if (chpSettingsHandledKey === liveKey) return;

    const drifted = (modelChanged && !modelMatches)
      || (kindChanged && !kindMatches)
      || (chpSettingsRouterPending === true && !pending && !modelMatches);
    const pendingFlippedOn = chpSettingsRouterPending === false && pending;

    if (!drifted && !pendingFlippedOn) {
      chpSettingsRouterModel = runningModel;
      if (runningKind) chpSettingsRouterKind = runningKind;
      chpSettingsRouterPending = pending;
      return;
    }

    chpSettingsHandledKey = liveKey;
    if (!drifted && pendingFlippedOn) {
      chpSettingsRouterPending = true;
    }

    const wasStale = chpSettingsStale;
    chpInvalidateSettingsCache({ stale: drifted, engines: kindChanged && !kindMatches });
    if (drifted && !wasStale) chpPopSig = "";

    if (chpAnyOpen() && chpModelSaving === null && !chpEngineSaving) {
      if (kindChanged && !kindMatches) {
        ensureChpPopData(runningKind, { refreshSettings: true }).then(() => {
          if (chpAnyOpen()) { chpPopSig = ""; renderCollieHeadPop(); }
        }).catch(() => {});
        ensureChpEngines(true).catch(() => {});
      } else {
        refreshChpSettings({ force: true }).then(() => {
          if (chpAnyOpen()) { chpPopSig = ""; renderCollieHeadPop(); }
        }).catch(() => {});
      }
    }
  }

  async function ensureChpPopData(kind, opts = {}) {
    const force = !!opts?.refresh;
    const refreshSettings = opts?.refreshSettings !== false;
    const deferRender = !!opts?.deferRender;
    const key = chpKindKey(kind);
    if (chpModelsKind !== key) {
      chpModelsKind = key;
      const mem = chpCatalogForKind(key);
      const cached = hasModelCatalog(mem) ? mem : chpLoadModelsCache(key);
      chpModelsInfo = hasModelCatalog(cached) ? cached : null;
      chpModelsFromCache = !hasModelCatalog(mem) && hasModelCatalog(cached);
      chpModelsErr = false;
      chpPopSig = "";
    } else if (!hasModelCatalog(chpModelsInfo)) {
      const mem = chpCatalogForKind(key);
      const cached = hasModelCatalog(mem) ? mem : chpLoadModelsCache(key);
      if (hasModelCatalog(cached)) {
        chpModelsInfo = cached;
        chpModelsFromCache = !hasModelCatalog(mem);
        chpModelsErr = false;
      }
    }
    const needSettings = refreshSettings || !chpSettingsLoaded || chpSettingsDirty || chpSettingsDrifted();
    const settingsTask = needSettings ? refreshChpSettings({ force }) : Promise.resolve();

    const hadCatalog = hasModelCatalog(chpModelsInfo);
    const needModels = force || !hadCatalog || chpModelsFromCache;
    const modelsTask = needModels ? (async () => {
      const seq = ++chpModelsSeq;
      const silent = hadCatalog && !force;
      if (!silent) {
        chpModelsLoading = true;
        chpModelsErr = false;
        if (chpAnyOpen() && !deferRender) renderCollieHeadPop();
      }
      try {
        const info = await modelsFor(key, "", { refresh: force });
        if (seq !== chpModelsSeq || chpModelsKind !== key) return;
        if (hasModelCatalog(info)) {
          chpModelsInfo = info;
          chpModelsFromCache = false;
          chpModelsErr = false;
          chpSaveModelsCache(key, info);
        } else if (!silent) {
          chpModelsInfo = info || { models: [], efforts: [] };
          chpModelsFromCache = false;
          chpModelsErr = true;
        }
      } catch {
        if (seq !== chpModelsSeq || chpModelsKind !== key) return;
        if (!silent) {
          chpModelsInfo = { models: [], efforts: [] };
          chpModelsFromCache = false;
          chpModelsErr = true;
        }
      } finally {
        if (seq === chpModelsSeq) chpModelsLoading = false;
      }
    })() : Promise.resolve();

    await Promise.all([settingsTask, modelsTask]);

    const resolvedKey = chpCurrentKind();
    if (resolvedKey && resolvedKey !== chpModelsKind) {
      await ensureChpPopData(resolvedKey, { refresh: force, refreshSettings: false });
    }
  }

  // @@ENGINE_DROPDOWN_START@@
  function chpEngineDropdownHtml(st) {
    const engines = Array.isArray(st.engines) ? st.engines : [];
    const cur = st.cur || "";
    const preview = st.preview || "";
    const open = !!st.open;
    const ariaLabel = st.ariaLabel || "Switch Collie engine";
    const iconOf = typeof st.iconOf === "function" ? st.iconOf : null;
    const ico = (k) => (iconOf ? `<span class="chp-eng-ico" aria-hidden="true">${iconOf(k)}</span>` : "");
    if (engines.length <= 1) {
      return `<div class="pop-id-engine chp-engine-static">${ico(cur)}${esc(st.staticText || "")}</div>`;
    }
    const curEng = engines.find((e) => e && e.kind === cur);
    const triggerName = (st.triggerName)
      || (curEng && (curEng.label || curEng.kind))
      || cur;
    const caretSvg = `<svg class="chp-eng-caret" viewBox="0 0 12 12" width="10" height="10" aria-hidden="true" focusable="false"><path d="M2.6 4.6 6 8l3.4-3.4" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
    const checkSvg = `<svg class="chp-eng-check" viewBox="0 0 16 16" width="14" height="14" aria-hidden="true" focusable="false"><path d="M3.2 8.4l3.1 3.1 6.5-6.8" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
    const optsHtml = engines.map((e) => {
      if (!e || !e.kind) return "";
      const k = e.kind;
      const isCur = k === cur;
      const isPrev = k === preview;
      const name = e.label || k;
      const cls = ["chp-eng-opt"];
      if (isCur) cls.push("is-current");
      if (isPrev) cls.push("is-preview");
      return `<button type="button" class="${cls.join(" ")}" role="option" aria-selected="${isCur ? "true" : "false"}" tabindex="${isCur ? "0" : "-1"}" data-engine-opt="${esc(k)}">${ico(k)}<span class="chp-eng-opt-name">${esc(name)}</span>${checkSvg}</button>`;
    }).join("");
    const menuHtml = open
      ? `<div class="chp-eng-menu" id="chp-engine-menu" role="listbox" aria-label="${esc(ariaLabel)}">${optsHtml}</div>`
      : "";
    return `<div class="pop-id-engine chp-engine-dd" data-engine-dd><button type="button" class="chp-eng-trigger" data-engine-menu-toggle aria-haspopup="listbox" aria-expanded="${open ? "true" : "false"}" aria-controls="chp-engine-menu" aria-label="${esc(st.triggerAria || triggerName)}">${ico(cur)}<span class="chp-eng-trigger-name">${esc(triggerName)}</span>${caretSvg}</button>${menuHtml}</div>`;
  }
  // @@ENGINE_DROPDOWN_END@@

  function chpBadgeEstW(s) {
    let w = 0;
    for (const ch of String(s)) {
      const c = ch.codePointAt(0);
      if (ch === "…" || ch === "·") w += 11.5;
      else if ((c >= 0x2e80 && c <= 0x9fff) || (c >= 0x3000 && c <= 0x303f) || (c >= 0xff00 && c <= 0xffef)) w += 11.5;
      else if (ch === " ") w += 3.4;
      else w += 6.1;
    }
    return w;
  }
  function chpPopLiveState(r, { pct, warn, doneNow }) {
    const handoverActive = !!(r.handover || chpBusy || chpOptimisticHandover);
    const headSt = chpHeadState(r);
    const badgeDot = handoverActive ? "working" : warn ? "warn" : headSt.dot;
    const badgeText = handoverActive
      ? tx("collie.head.handoverBusy", "正在整理记忆…")
      : doneNow
        ? tx("collie.head.handoverDone", "已交接 · 新会话已开启")
        : warn
          ? tx("collie.head.nudge", "临近交接")
          : headSt.human;
    const longBadge = (14 + 6 + 5 + chpBadgeEstW(badgeText)) > 90;
    const rotate = Number(r.rotate_at) || 0;
    let desc;
    if (doneNow) {
      desc = tx("collie.head.ctxDescDone", "记忆已整理写入笔记并开启新会话，当前上下文非常充裕。");
    } else if (warn) {
      desc = tx("collie.head.ctxDescWarn", "接近 {pct}% 自动交接阈值，可现在整理记忆并开启新会话。", { pct: rotate > 0 ? rotate : CHP_NUDGE_PCT });
    } else if (rotate > 0) {
      desc = tx("collie.head.ctxDescNormal", "用到 {pct}% 时自动整理记忆并开新会话，平时无需关注。", { pct: rotate });
    } else {
      desc = tx("collie.head.ctxDescOff", "自动交接已关闭；需要时可点下方按钮，立即整理记忆并开启新会话。");
    }
    const hasTokens = r.context_used > 0 && r.context_window > 0;
    const tokensText = hasTokens
      ? tx("collie.head.tokens", "{used} / {window} tokens", { used: chpCompactTokens(r.context_used), window: chpCompactTokens(r.context_window) })
      : "";
    const handoverLabel = handoverActive
      ? tx("collie.head.handoverBusy", "正在整理记忆…")
      : doneNow
        ? tx("collie.head.handoverDone", "已交接 · 新会话已开启")
        : tx("collie.head.handoverBtn", "立即手动交接记忆");
    return { handoverActive, badgeDot, badgeText, longBadge, rotate, desc, hasTokens, tokensText, handoverLabel };
  }
  function chpPatchPopLive(pop, live, { pct, warn, inline }) {
    const pctEl = pop.querySelector?.(".ctx-pct-big");
    const fillEl = pop.querySelector?.(".ctx-bar-fill");
    const descEl = pop.querySelector?.(".ctx-desc");
    const hoBtn = pop.querySelector?.("[data-handover-btn]");
    // Guard against stub DOM objects in string-only VM tests (real nodes have parentNode).
    if (!pctEl?.parentNode || !fillEl?.parentNode || !descEl?.parentNode || !hoBtn?.parentNode) {
      return false;
    }
    if (!inline) {
      const head = pop.querySelector?.(".pop-head");
      const badge = pop.querySelector?.(".pop-state-badge");
      const badgeDotEl = badge?.querySelector?.(".dot.sm");
      const badgeTxtEl = badge?.querySelector?.(".pop-state-badge-txt");
      if (!head?.parentNode || !badge?.parentNode || !badgeDotEl?.parentNode || !badgeTxtEl?.parentNode) {
        return false;
      }
      head.classList.toggle("is-long-badge", !!live.longBadge);
      badge.classList.toggle("is-warn", !!warn);
      const nextDotCls = "dot sm " + live.badgeDot;
      if (badgeDotEl.className !== nextDotCls) badgeDotEl.className = nextDotCls;
      if (badgeTxtEl.textContent !== live.badgeText) badgeTxtEl.textContent = live.badgeText;
    }
    const tokEl = pop.querySelector?.(".ctx-tokens");
    if (live.hasTokens && !tokEl?.parentNode) return false;
    if (!live.hasTokens && tokEl?.parentNode) return false;
    pctEl.classList.toggle("is-warn", !!warn);
    const pctStr = pct + "%";
    if (pctEl.textContent !== pctStr) pctEl.textContent = pctStr;
    if (tokEl && tokEl.textContent !== live.tokensText) tokEl.textContent = live.tokensText;
    fillEl.classList.toggle("is-warn", !!warn);
    if (fillEl.style.width !== pctStr) fillEl.style.width = pctStr;
    if (descEl.textContent !== live.desc) descEl.textContent = live.desc;
    hoBtn.classList.toggle("is-warn-cta", !!(warn && !live.handoverActive));
    hoBtn.disabled = !!live.handoverActive;
    if (hoBtn.textContent !== live.handoverLabel) hoBtn.textContent = live.handoverLabel;
    return true;
  }

  function chpPopHtml(r, ctx) {
    const { pct, warn, doneNow, kindKey } = ctx;
    const inline = !!ctx.inline;
    const live = ctx.live || chpPopLiveState(r, { pct, warn, doneNow });
    const { handoverActive, badgeDot, badgeText, longBadge, rotate, desc, hasTokens, tokensText, handoverLabel } = live;
    const engine = AGENT_LABEL[kindKey] || AGENT_LABEL[r.kind] || pluginById.get(r.kind)?.label || KIND_LABEL[r.kind] || r.kind || "claude";

    const preview = !!chpEnginePreview;
    const curWeb = chpCurrentWebKind();
    const coldEffortSeed = !preview && !chpModelsInfo && chpModelsLoading
      ? ((kindKey === "claude" || kindKey === "codex" || kindKey === "pi" || kindKey === "omp")
        ? (typeof emptyModelInfo === "function" ? emptyModelInfo(kindKey) : null)
        : (chpResolvedEffort(r) ? { models: [], default: "", efforts: ["low", "medium", "high", "xhigh"] } : null))
      : null;
    const info = preview ? (chpPreviewInfo || { models: [], default: "" }) : (chpModelsInfo || coldEffortSeed || { models: [], default: "" });
    const catalog = Array.isArray(info.models) ? info.models : [];
    const useSettings = chpUseSettingsBase(r);
    const settingsModel = useSettings && typeof chpSettingsBase.router_model === "string" ? chpSettingsBase.router_model : "";
    const runningModel = r.model || "";
    const checkedId = useSettings ? settingsModel : runningModel;
    const defaultChecked = useSettings ? !settingsModel : !runningModel;
    const catalogIds = new Set(catalog.map((m) => m && m.id).filter(Boolean));
    const rows = [{
      id: "",
      name: tx("collie.head.modelDefault", "默认模型"),
      sub: defaultModelName(info)
        ? tx("collie.nowModelDefault", "现在是 {name} · 默认", { name: defaultModelName(info) })
        : tx("collie.agentOwnSettingDot", "agent 自己的设置 · 默认"),
      checked: preview ? chpPreviewModel === "" : defaultChecked,
    }];
    for (const m of catalog) {
      if (!m || !m.id) continue;
      const name = friendlyCatalogModelName(m) || m.id;
      const cleanSubId = cleanModelOptionSubId(m.id);
      const subParts = [];
      if (m.note) subParts.push(m.note);
      if (name && cleanSubId && cleanSubId.toLowerCase() !== name.toLowerCase()) subParts.push(cleanSubId);
      if (m.id === info.default) subParts.push(tx("common.default", "默认"));
      rows.push({
        id: m.id, name, sub: subParts.join(" · "),
        checked: preview ? m.id === chpPreviewModel : m.id === checkedId,
      });
    }
    if (!preview) {
      const extraId = checkedId || runningModel;
      if (extraId && !catalogIds.has(extraId)) {
        const extraName = friendlyCatalogModelName(extraId);
        const extraSub = cleanModelOptionSubId(extraId);
        rows.push({ id: extraId, name: extraName, sub: extraSub && extraSub.toLowerCase() !== extraName.toLowerCase() ? extraSub : "", checked: extraId === checkedId });
      }
    } else if (chpPreviewModel && !catalogIds.has(chpPreviewModel)) {
      const prevName = friendlyCatalogModelName(chpPreviewModel);
      const prevSub = cleanModelOptionSubId(chpPreviewModel);
      rows.push({ id: chpPreviewModel, name: prevName, sub: prevSub && prevSub.toLowerCase() !== prevName.toLowerCase() ? prevSub : "", checked: true });
    }
    const modelRowsHtml = rows.map((row) => {
      const checked = !!row.checked;
      const saving = !preview && chpModelSaving === row.id;
      const attr = preview ? "data-preview-model" : "data-pick-model";
      return `<button type="button" class="model-opt${saving ? " is-saving" : ""}" role="radio" aria-checked="${checked}" tabindex="${checked ? "0" : "-1"}" ${attr}="${esc(row.id)}"><span class="model-opt-txt"><span class="model-opt-name">${esc(row.name)}</span>${row.sub ? `<span class="model-opt-sub">${esc(row.sub)}</span>` : ""}</span><svg class="model-check" viewBox="0 0 16 16" width="15" height="15" aria-hidden="true"><path d="M3.2 8.4l3.1 3.1 6.5-6.8" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg></button>`;
    }).join("");

    // Thinking effort: a compact segmented control under the model list. Shown
    // in both live and cross-engine preview states, and skipped entirely when
    // the selected engine/model exposes no effort levels (cursor,
    // effort-suffixed agy/pi models, or a catalog without efforts).
    const previewKindKey = chpPreviewKind || (preview ? chpKindKey(chpEnginePreview) : "");
    const effortChoices = typeof effortsFor === "function"
      ? (preview
        ? (chpPreviewInfo ? effortsFor(chpPreviewInfo, previewKindKey, chpPreviewModel) : [])
        : effortsFor(info, kindKey, checkedId))
      : [];
    const curEffort = preview ? chpAlignEffort(chpPreviewEffort, effortChoices) : chpResolvedEffort(r);
    const pickedEffort = effortChoices.includes(curEffort) ? curEffort : "";
    const effortHtml = effortChoices.length === 0 ? "" : (() => {
      const opts = [["", tx("common.default", "默认")], ...effortChoices.map((e) => [e, EFFORT_LABEL[e] || e])];
      const effAttr = preview ? "data-preview-effort" : "data-pick-effort";
      const btns = opts.map(([val, label]) => {
        const checked = val === pickedEffort;
        const saving = !preview && chpEffortSaving === val;
        return `<button type="button" class="eff-opt${saving ? " is-saving" : ""}" aria-pressed="${checked}" ${effAttr}="${esc(val)}"${preview && chpEngineSaving ? " disabled" : ""}>${esc(label)}</button>`;
      }).join("");
      return `<div class="pop-sec pop-sec-effort"><div class="pop-sec-label"><span>${esc(tx("effort.title", "思考强度"))}</span></div><div class="eff-seg" role="group" aria-label="${esc(tx("effort.title", "思考强度"))}">${btns}</div></div>`;
    })();

    const queuedSwitch = !preview && !handoverActive ? chpQueuedSwitch(r) : null;
    const engineList = Array.isArray(chpEngines) ? chpEngines : [];
    const sheetRowChevSvg = `<svg class="chp-row-chev" viewBox="0 0 16 16" aria-hidden="true"><path d="M6.25 3.75L10.5 8l-4.25 4.25"/></svg>`;
    const engineSlotHtml = inline ? "" : chpEngineDropdownHtml({
      engines: engineList,
      cur: curWeb,
      preview: chpEnginePreview || (queuedSwitch ? queuedSwitch.kind : ""),
      open: chpEngineMenuOpen,
      ariaLabel: tx("collie.head.engineSwitchAria", "切换 Collie 引擎"),
      triggerName: chpEngineLabel(curWeb),
      triggerAria: tx("collie.head.engineTriggerAria", "切换引擎（当前：{engine}）", { engine: chpEngineLabel(curWeb) }),
      staticText: tx("collie.head.engine", "引擎 · {engine}", { engine }),
      iconOf: engineGlyph,
    });
    const inlineEngineHtml = (() => {
      if (!inline) return "";
      const shownKind = chpEnginePreview || curWeb;
      const shownName = chpEngineLabel(shownKind);
      const icoHtml = `<span class="chp-eng-ico" aria-hidden="true">${engineGlyph(shownKind)}</span>`;
      if (engineList.length <= 1) {
        return `<div class="pop-sec pop-sec-engine"><span class="pop-sec-engine-lbl">${esc(tx("collie.head.engineLabel", "引擎"))}</span><span class="chp-eng-sheet-val">${icoHtml}<span class="chp-eng-trigger-name">${esc(engine)}</span></span></div>`;
      }
      return `<button type="button" class="pop-sec pop-sec-engine chp-eng-sheet-row" data-sheet-push="engine" aria-label="${esc(tx("collie.head.engineTriggerAria", "切换引擎（当前：{engine}）", { engine: shownName }))}"><span class="pop-sec-engine-lbl">${esc(tx("collie.head.engineLabel", "引擎"))}</span><span class="chp-eng-sheet-val${chpEnginePreview ? " is-preview" : ""}">${icoHtml}<span class="chp-eng-trigger-name">${esc(shownName)}</span>${sheetRowChevSvg}</span></button>`;
    })();

    const queuedSwitchBarHtml = queuedSwitch ? `<div class="chp-eng-queued" role="status" aria-live="polite"><div class="chp-eng-queued-head"><span class="dot sm working" aria-hidden="true"></span><span class="chp-eng-queued-title">${esc(tx("collie.head.engineQueuedTitle", "已排队 · 本轮结束后自动切换"))}</span></div><div class="chp-eng-queued-target">${esc(tx("collie.head.engineQueuedTarget", "目标：{target}", { target: chpQueuedSwitchTarget(queuedSwitch, r) }))}</div>${chpEngineErr ? `<div class="chp-eng-confirm-err" role="alert">${esc(chpEngineErr)}</div>` : ""}<div class="chp-eng-confirm-acts"><button type="button" class="pop-btn chp-eng-confirm-cancel" data-engine-queue-cancel${chpEngineSaving || chpEngineCanceling ? " disabled" : ""}>${esc(chpEngineCanceling ? tx("collie.head.engineQueueCanceling", "取消中…") : tx("collie.head.engineQueueCancel", "取消排队"))}</button><button type="button" class="pop-btn chp-eng-confirm-primary" data-engine-queue-force${chpEngineSaving || chpEngineCanceling ? " disabled" : ""}>${esc(chpEngineSaving ? tx("collie.head.engineSwitching", "正在切换…") : tx("collie.head.engineForceConfirm", "不等了，强制切换"))}</button></div></div>` : "";

    const confirmBarHtml = preview ? `<div class="chp-eng-confirm" role="alertdialog" aria-labelledby="chp-eng-confirm-title"><div class="chp-eng-confirm-title" id="chp-eng-confirm-title">${esc(tx("collie.head.enginePreviewTitle", "切换到 {engine}", { engine: chpEngineLabel(chpEnginePreview) }))}</div>${chpEngineBusyForce ? `${chpEngineErr ? `<div class="chp-eng-confirm-err" role="alert">${esc(chpEngineErr)}</div>` : ""}<div class="chp-eng-confirm-warn" id="chp-eng-force-hint">${esc(tx("collie.head.engineForceHint", "跳过当前轮交接，直接重启并切换"))}</div>` : `<div class="chp-eng-confirm-warn">${esc(tx("collie.head.engineSwitchConfirm", "切换引擎将交接并重启新会话（记忆自动保留）"))}</div>${chpEngineErr ? `<div class="chp-eng-confirm-err" role="alert">${esc(chpEngineErr)}</div>` : ""}`}<div class="chp-eng-confirm-acts"><button type="button" class="pop-btn chp-eng-confirm-cancel" data-engine-cancel${chpEngineSaving ? " disabled" : ""}>${esc(tx("collie.head.engineCancel", "取消"))}</button><button type="button" class="pop-btn chp-eng-confirm-primary" data-engine-confirm${chpEngineBusyForce ? ' data-engine-force="1" aria-describedby="chp-eng-force-hint"' : ""}${chpEngineSaving ? " disabled" : ""}>${esc(chpEngineSaving ? tx("collie.head.engineSwitching", "正在切换…") : (chpEngineBusyForce ? tx("collie.head.engineForceConfirm", "不等了，强制切换") : tx("collie.head.engineConfirm", "确认切换")))}</button></div></div>` : "";

    const modelHint = (r.pending || r.alive)
      ? tx("collie.head.modelAuto", "空闲后自动生效")
      : tx("collie.head.modelInstant", "即时生效");
    const rotateHint = rotate > 0
      ? tx("collie.head.autoRotate", "自动交接 {pct}%", { pct: rotate })
      : tx("collie.head.autoRotateOff", "自动交接已关");
    const tokensHtml = hasTokens ? `<span class="ctx-tokens">${esc(tokensText)}</span>` : "";
    const chpAvatarSrc = collieAvatarSrc();
    const chpAvatarCls = `chp-logo${avatarIsRasterSrc(chpAvatarSrc) ? " av-bitmap" : ""}`;

    const modelsLoadingNow = preview ? chpPreviewLoading : chpModelsLoading;
    const modelsEmptyAfterLoad = !modelsLoadingNow && catalog.length === 0 && (preview ? chpPreviewErr : chpModelsErr);
    const modelStateHtml = modelsLoadingNow
      ? `<div class="model-list-state" aria-busy="true">${esc(tx("collie.head.modelsLoading", "正在读取可选模型…"))}</div>`
      : modelsEmptyAfterLoad
        ? `<div class="model-list-state is-empty" role="status"><span>${esc(tx("collie.head.modelsEmpty", "未读到更多模型"))}</span><button type="button" class="model-retry-btn" data-models-retry>${esc(tx("common.retry", "重试"))}</button></div>`
        : "";

    const fallbackBarHtml = (!preview && r.fallback_active) ? (() => {
      const pKind = chpWebKindOf(r.primary_kind || (chpSettingsBase && chpSettingsBase.router_kind) || "claude");
      const pModel = (typeof r.primary_model === "string" ? r.primary_model : "") || "";
      const primaryName = pModel ? `${chpEngineLabel(pKind)} · ${pModel}` : chpEngineLabel(pKind);
      return `<div class="chp-fallback-bar" role="status"><span class="chp-fallback-txt">${esc(tx("collie.head.fallbackActive", "当前运行于备用模型（主模型：{primary}）", { primary: primaryName }))}</span><button type="button" class="chp-restore-btn" data-restore-primary${chpRestoringPrimary ? " disabled" : ""}>${esc(chpRestoringPrimary ? tx("collie.head.fallbackRestoring", "切回中…") : tx("collie.head.fallbackRestore", "切回主模型"))}</button></div>`;
    })() : "";

    const pausedNow = !!sup.paused;
    const outdatedList = typeof outdatedOnlineMachines === "function" ? outdatedOnlineMachines() : [];
    const updQueued = typeof updateFlow !== "undefined" && updateFlow.phase === "queued";
    const updPending = updQueued ? (updateFlow.pending || null) : null;
    const queuedBannerHtml = updQueued ? (() => {
      const qLabel = updateQueuedLabel();
      const qSub = typeof updateQueuedSubLabel === "function" ? updateQueuedSubLabel(updPending) : "";
      const qVer = (updPending && updPending.version) || updateFlow.targetVersion || (typeof versionInfo !== "undefined" && versionInfo.latest) || "";
      const qMeta = [qVer, qSub].filter(Boolean).join(" · ");
      const canceling = !!updateFlow.canceling;
      return `<div class="pop-sec chp-update-queued-sec" role="status"><div class="chp-maint-update-queued"><div class="chp-maint-update-txt"><span class="chp-maint-update-lbl">${esc(qLabel)}</span>${qMeta ? `<span class="chp-maint-sub">${esc(qMeta)}</span>` : ""}</div><button type="button" class="chp-maint-cancel" data-chp-maint="update-cancel"${canceling ? " disabled" : ""}>${esc(canceling ? tx("upd.canceling", "取消中…") : tx("common.cancel", "取消"))}</button></div></div>`;
    })() : "";
    const applyAutoUpdate = updQueued && canApplyQueuedAutoUpdate();
    const showMaintUpdate = applyAutoUpdate || (!updQueued && !!(typeof updateFlow !== "undefined" && (updateFlow.busy || updateFlow.phase === "failed" || outdatedList.length > 0)));
    const maintUpdateLabel = applyAutoUpdate ? tx("upd.applyNow", "立即更新")
      : typeof updateFlow !== "undefined" && updateFlow.phase === "updating"
      ? tx("upd.updatingStep", "更新中{step}…", { step: updateFlow.total > 1 ? ` ${updateFlow.index}/${updateFlow.total}` : "" })
      : typeof updateFlow !== "undefined" && updateFlow.phase === "restarting"
        ? tx("upd.restarting", "重启中…")
        : typeof updateFlow !== "undefined" && updateFlow.phase === "reconnecting"
          ? tx("upd.reconnecting", "重连中…")
          : typeof updateFlow !== "undefined" && updateFlow.phase === "failed"
            ? tx("upd.retry", "重试更新")
            : tx("upd.toVer", "更新到 {ver}", { ver: (typeof updateFlow !== "undefined" && updateFlow.targetVersion) || (typeof versionInfo !== "undefined" && versionInfo.latest) || "" });
    const maintUpdateBtnHtml = showMaintUpdate
      ? `<button type="button" class="chp-maint-btn is-update" data-chp-maint="update"${!applyAutoUpdate && updateFlow.busy ? " disabled" : ""}><span>${esc(maintUpdateLabel)}</span></button>`
      : "";
    const maintFoldHtml = inline
      ? `<button type="button" class="pop-sec chp-maint-sheet-row" data-sheet-push="maint"><span class="chp-maint-lbl">${esc(tx("collie.head.maintFold", "排障与维护"))}</span>${sheetRowChevSvg}</button>`
      : `<details class="pop-sec chp-maint-fold"${chpMaintOpen ? " open" : ""}><summary class="chp-maint-sum"><span class="chp-maint-lbl">${esc(tx("collie.head.maintFold", "排障与维护"))}</span><span class="chp-maint-back" aria-hidden="true">${esc(tx("common.back", "返回"))}</span></summary><div class="chp-maint-list">${maintUpdateBtnHtml}${maintUpdateBtnHtml ? '<hr class="chp-maint-div" aria-hidden="true">' : ""}<button type="button" class="chp-maint-btn" data-chp-maint="quota"><span>${esc(tx("collie.menuQuota", "订阅额度"))}</span><span class="chp-maint-sub" id="chp-quota-sub">${esc(tx("common.view", "查看"))}</span></button><button type="button" class="chp-maint-btn is-nav" data-chp-maint="router-open"><span>${esc(tx("collie.menuRouterTerm", "查看 Collie 的终端"))}</span></button><hr class="chp-maint-div" aria-hidden="true"><button type="button" class="chp-maint-btn" data-chp-maint="pause"><span>${esc(pausedNow ? tx("collie.menuResume", "恢复投递") : tx("collie.menuPause", "暂停投递"))}</span>${pausedNow ? `<span class="chp-maint-sub is-low">${esc(tx("collie.head.paused", "已暂停"))}</span>` : ""}</button><button type="button" class="chp-maint-btn" data-chp-maint="router-restart"><span>${esc(tx("collie.menuRestart", "重启 Collie"))}</span></button><hr class="chp-maint-div" aria-hidden="true"><button type="button" class="chp-maint-btn is-nav is-prefs" data-chp-maint="open-prefs"><span>${esc(tx("collie.head.openSettings", "打开全部设置"))}</span></button></div></details>`;

    const topHtml = inline
      ? inlineEngineHtml
      : `<div class="pop-head${longBadge ? " is-long-badge" : ""}"><div class="pop-id"><img src="${esc(chpAvatarSrc)}" class="${chpAvatarCls}" alt=""><div class="pop-id-text"><div class="pop-id-name">${esc(identityDisplayName())}</div>${engineSlotHtml}</div></div><span class="pop-state-badge${warn ? " is-warn" : ""}"><span class="dot sm ${esc(badgeDot)}" aria-hidden="true"></span><span class="pop-state-badge-txt">${esc(badgeText)}</span></span></div>`;

    return `${topHtml}<div class="pop-sec pop-sec-models"><div class="pop-sec-label"><span>${preview ? esc(tx("collie.head.enginePreviewSection", "预览 {engine} 的模型", { engine: chpEngineLabel(chpEnginePreview) })) : esc(tx("collie.head.modelSection", "切换模型"))}</span><span class="pop-sec-hint">${preview ? "" : esc(modelHint)}</span></div>${fallbackBarHtml}${queuedSwitchBarHtml}${confirmBarHtml}<div class="model-list" role="radiogroup" aria-label="${esc(preview ? tx("collie.head.enginePreviewAria", "预览目标引擎的模型") : tx("collie.head.modelAria", "选择 Collie 模型"))}">${modelRowsHtml}</div>${modelStateHtml}</div>${effortHtml}<div class="pop-sec pop-sec-ctx"><div class="pop-sec-label"><span>${esc(tx("collie.head.ctxSection", "当前会话上下文"))}</span><span class="pop-sec-hint">${esc(rotateHint)}</span></div><div class="ctx-box"><div class="ctx-row"><span class="ctx-pct-big${warn ? " is-warn" : ""}">${pct}%</span>${tokensHtml}</div><div class="ctx-bar" aria-hidden="true"><div class="ctx-bar-fill${warn ? " is-warn" : ""}" style="width:${pct}%"></div></div><p class="ctx-desc">${esc(desc)}</p><div class="pop-actions"><button type="button" class="pop-btn${warn && !handoverActive ? " is-warn-cta" : ""}" data-handover-btn${handoverActive ? " disabled" : ""}>${esc(handoverLabel)}</button></div></div></div>${queuedBannerHtml}${maintFoldHtml}`;
  }

  function renderMobSheetEngineSubpage(container) {
    if (!container) return;
    const engines = Array.isArray(chpEngines) ? chpEngines : [];
    const cur = chpCurrentWebKind();
    const queued = !chpEnginePreview ? chpQueuedSwitch(sup.router) : null;
    const preview = chpEnginePreview || (queued ? queued.kind : "");
    const checkSvg = `<svg class="chp-eng-check" viewBox="0 0 16 16" width="15" height="15" aria-hidden="true" focusable="false"><path d="M3.2 8.4l3.1 3.1 6.5-6.8" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
    const rows = engines.map((e) => {
      if (!e || !e.kind) return "";
      const k = e.kind;
      const isCur = k === cur;
      const isPrev = k === preview;
      const name = e.label || k;
      const cls = ["chp-eng-opt", "mob-sub-eng-opt"];
      if (isCur) cls.push("is-current");
      if (isPrev) cls.push("is-preview");
      return `<button type="button" class="${cls.join(" ")}" role="option" aria-selected="${isCur ? "true" : "false"}" data-sheet-engine-opt="${esc(k)}"><span class="chp-eng-ico" aria-hidden="true">${engineGlyph(k)}</span><span class="chp-eng-opt-name">${esc(name)}</span>${checkSvg}</button>`;
    }).join("");
    container.innerHTML = `<div class="mob-sub-list mob-sub-engines" role="listbox" aria-label="${esc(tx("collie.head.engineSwitchAria", "切换 Collie 引擎"))}">${rows}</div>`;
    if (!chpEnginesLoaded && typeof ensureChpEngines === "function") {
      ensureChpEngines().then(() => {
        if (typeof mobSheetTopPage === "function" && mobSheetTopPage() === "engine") {
          renderMobSheetEngineSubpage($("#mob-sheet-sub2-scroll"));
        }
      }).catch(() => {});
    }
  }

  function renderMobSheetMaintSubpage(container) {
    if (!container) return;
    const pausedNow = !!sup.paused;
    const outdatedList = typeof outdatedOnlineMachines === "function" ? outdatedOnlineMachines() : [];
    const updQueued = typeof updateFlow !== "undefined" && updateFlow.phase === "queued";
    const updPending = updQueued ? (updateFlow.pending || null) : null;
    const queuedBannerHtml = updQueued ? (() => {
      const qLabel = updateQueuedLabel();
      const qSub = typeof updateQueuedSubLabel === "function" ? updateQueuedSubLabel(updPending) : "";
      const qVer = (updPending && updPending.version) || updateFlow.targetVersion || (typeof versionInfo !== "undefined" && versionInfo.latest) || "";
      const qMeta = [qVer, qSub].filter(Boolean).join(" · ");
      const canceling = !!updateFlow.canceling;
      return `<div class="chp-update-queued-sec" role="status"><div class="chp-maint-update-queued"><div class="chp-maint-update-txt"><span class="chp-maint-update-lbl">${esc(qLabel)}</span>${qMeta ? `<span class="chp-maint-sub">${esc(qMeta)}</span>` : ""}</div><button type="button" class="chp-maint-cancel" data-chp-maint="update-cancel"${canceling ? " disabled" : ""}>${esc(canceling ? tx("upd.canceling", "取消中…") : tx("common.cancel", "取消"))}</button></div></div>`;
    })() : "";
    const applyAutoUpdate = updQueued && canApplyQueuedAutoUpdate();
    const showMaintUpdate = applyAutoUpdate || (!updQueued && !!(typeof updateFlow !== "undefined" && (updateFlow.busy || updateFlow.phase === "failed" || outdatedList.length > 0)));
    const maintUpdateLabel = applyAutoUpdate ? tx("upd.applyNow", "立即更新")
      : typeof updateFlow !== "undefined" && updateFlow.phase === "updating"
      ? tx("upd.updatingStep", "更新中{step}…", { step: updateFlow.total > 1 ? ` ${updateFlow.index}/${updateFlow.total}` : "" })
      : typeof updateFlow !== "undefined" && updateFlow.phase === "restarting"
        ? tx("upd.restarting", "重启中…")
        : typeof updateFlow !== "undefined" && updateFlow.phase === "reconnecting"
          ? tx("upd.reconnecting", "重连中…")
          : typeof updateFlow !== "undefined" && updateFlow.phase === "failed"
            ? tx("upd.retry", "重试更新")
            : tx("upd.toVer", "更新到 {ver}", { ver: (typeof updateFlow !== "undefined" && updateFlow.targetVersion) || (typeof versionInfo !== "undefined" && versionInfo.latest) || "" });
    const maintUpdateBtnHtml = showMaintUpdate
      ? `<button type="button" class="chp-maint-btn is-update" data-chp-maint="update"${!applyAutoUpdate && updateFlow.busy ? " disabled" : ""}><span>${esc(maintUpdateLabel)}</span></button>`
      : "";
    container.innerHTML = `<div class="mob-sub-list mob-sub-maint">${queuedBannerHtml}${maintUpdateBtnHtml}${maintUpdateBtnHtml ? '<hr class="chp-maint-div" aria-hidden="true">' : ""}<button type="button" class="chp-maint-btn" data-chp-maint="quota"><span>${esc(tx("collie.menuQuota", "订阅额度"))}</span><span class="chp-maint-sub" id="chp-quota-sub">${esc(tx("common.view", "查看"))}</span></button><button type="button" class="chp-maint-btn is-nav" data-chp-maint="router-open"><span>${esc(tx("collie.menuRouterTerm", "查看 Collie 的终端"))}</span></button><hr class="chp-maint-div" aria-hidden="true"><button type="button" class="chp-maint-btn" data-chp-maint="pause"><span>${esc(pausedNow ? tx("collie.menuResume", "恢复投递") : tx("collie.menuPause", "暂停投递"))}</span>${pausedNow ? `<span class="chp-maint-sub is-low">${esc(tx("collie.head.paused", "已暂停"))}</span>` : ""}</button><button type="button" class="chp-maint-btn" data-chp-maint="router-restart"><span>${esc(tx("collie.menuRestart", "重启 Collie"))}</span></button><hr class="chp-maint-div" aria-hidden="true"><button type="button" class="chp-maint-btn is-nav is-prefs" data-chp-maint="open-prefs"><span>${esc(tx("collie.head.openSettings", "打开全部设置"))}</span></button></div>`;
    try { window.__collieQuota?.syncTriggers ? window.__collieQuota.syncTriggers() : renderQuotaTriggersLite(); } catch {}
  }

  function cleanModelOptionSubId(rawId) {
    let s = String(rawId || "").trim();
    if (!s) return "";
    if (/(?:^|\S)\/\S/.test(s)) s = s.split("/").pop().trim();
    const segs = s.includes(":") ? s.split(":").map((x) => x.trim()).filter(Boolean) : null;
    if (segs && segs.length >= 2) {
      const last = segs[segs.length - 1];
      const isEff = /^(?:off|none|minimal|low|medium|high|xhigh|max|ultra|auto)$/i.test(last);
      s = isEff ? (segs.length >= 3 ? `${segs[segs.length - 2]}:${last}` : s) : last;
    }
    return s;
  }

  function renderCollieHeadPop() {
    const inline = !!chpInlineOpen;
    const pop = inline ? chpCtrlInnerEl() : chpPopEl();
    if (!pop) return;
    const r = sup.router || {};
    const pct = chpClampPct(r.context);
    const warn = !!r.alive && !r.handover && !chpOptimisticHandover && pct >= CHP_NUDGE_PCT;
    const doneNow = !!(chpHandoverDoneAt && Date.now() - chpHandoverDoneAt < CHP_DONE_WINDOW_MS);
    const kindKey = chpCurrentKind();
    const live = chpPopLiveState(r, { pct, warn, doneNow });
    const structSig = [
      inline ? 1 : 0, curLang(), kindKey,
      r.model || "", r.pending ? 1 : 0, live.hasTokens ? 1 : 0,
      r.rotate_at || 0, r.alive ? 1 : 0,
      r.fallback_active ? 1 : 0, r.primary_kind || "", r.primary_model || "", chpRestoringPrimary ? 1 : 0,
      chpModelSaving === null ? "" : chpModelSaving,
      chpEffortSaving === null ? "" : chpEffortSaving,
      chpUseSettingsBase(r) ? 1 : 0, chpResolvedCheckedModel(r), chpResolvedEffort(r),
      chpModelsLoading ? 1 : 0, chpModelsErr ? 1 : 0,
      (chpModelsInfo && chpModelsInfo.default) || "",
      ((chpModelsInfo && chpModelsInfo.efforts) || []).join(","),
      ((chpModelsInfo && chpModelsInfo.models) || []).map((m) => m.id + ":" + (m.label || "") + ":" + ((m.efforts || []).join("/"))).join(","),
      (chpEngines || []).map((e) => e.kind + ":" + (e.label || "") + ":" + (e.installed ? "1" : "0")).join(","),
      chpEngineMenuOpen ? 1 : 0,
      chpEnginePreview, chpPreviewKind, chpPreviewModel, chpPreviewEffort,
      chpPreviewLoading ? 1 : 0, chpPreviewErr ? 1 : 0,
      (chpPreviewInfo && chpPreviewInfo.default) || "",
      ((chpPreviewInfo && chpPreviewInfo.efforts) || []).join(","),
      ((chpPreviewInfo && chpPreviewInfo.models) || []).map((m) => m.id + ":" + (m.label || "") + ":" + ((m.efforts || []).join("/"))).join(","),
      chpEngineSaving ? 1 : 0, chpEngineCanceling ? 1 : 0, chpEngineErr, chpEngineBusyForce ? 1 : 0,
      (!chpEnginePreview && !live.handoverActive ? chpQueuedSwitchSig(chpQueuedSwitch(r)) : ""),
      sup.paused ? 1 : 0, chpMaintOpen ? 1 : 0,
      typeof updateFlow !== "undefined" ? `${updateFlow.phase}:${updateFlow.index}/${updateFlow.total}:${updateFlow.canceling ? 1 : 0}:${updateFlow.pending?.version || ""}:${updateFlow.pending?.reason || ""}:${updateFlow.pending?.download_state || ""}:${updateFlow.pending?.source || ""}` : "",
      typeof outdatedOnlineMachines === "function" ? outdatedOnlineMachines().length : 0,
    ].join("|");
    const liveSig = [
      pct, live.tokensText, live.badgeDot, live.badgeText, live.longBadge ? 1 : 0,
      warn ? 1 : 0, live.handoverActive ? 1 : 0, doneNow ? 1 : 0,
    ].join("|");
    const sig = structSig + "||" + liveSig;
    if (sig === chpPopSig && pop.innerHTML) return;
    if (chpPopSig && structSig === chpPopStructSig && pop.innerHTML) {
      if (chpPatchPopLive(pop, live, { pct, warn, inline })) {
        chpPopSig = sig;
        return;
      }
    }
    chpPopStructSig = structSig;
    chpPopSig = sig;

    // Preserve keyboard focus and scroll position across signature-driven re-renders.
    const activeEl = document.activeElement;
    let activeSel = null;
    if (activeEl?.closest && pop.contains?.(activeEl)) {
      const ds = activeEl.dataset;
      for (const [k, a] of [["pickModel", "pick-model"], ["pickEffort", "pick-effort"], ["previewEffort", "preview-effort"], ["previewModel", "preview-model"], ["engineOpt", "engine-opt"], ["chpMaint", "chp-maint"]]) {
        if (ds?.[k] !== undefined) { activeSel = `[data-${a}="${chpCssEsc(ds[k])}"]`; break; }
      }
      if (!activeSel && ds?.engineMenuToggle !== undefined) activeSel = "[data-engine-menu-toggle]";
      if (!activeSel && activeEl.hasAttribute) {
        for (const a of ["engine-confirm", "engine-cancel", "engine-queue-cancel", "engine-queue-force", "models-retry", "handover-btn"]) {
          if (activeEl.hasAttribute("data-" + a)) { activeSel = `[data-${a}]`; break; }
        }
      }
      if (!activeSel && activeEl.classList?.contains("chp-maint-sum")) activeSel = ".chp-maint-sum";
    }
    const scrollBox = inline ? $("#mob-sheet-ctrl-clip") : pop;
    const scrollTop = scrollBox?.scrollTop || 0;
    const modelListScrollTop = pop.querySelector?.(".model-list")?.scrollTop || 0;
    pop.classList?.toggle?.("is-maint-open", !!chpMaintOpen);
    pop.innerHTML = chpPopHtml(r, { pct, warn, doneNow, kindKey, live, inline });
    if (scrollBox) scrollBox.scrollTop = scrollTop;
    if (modelListScrollTop) {
      const nextModelList = pop.querySelector?.(".model-list");
      if (nextModelList) nextModelList.scrollTop = modelListScrollTop;
    }
    try { window.__collieQuota?.syncTriggers ? window.__collieQuota.syncTriggers() : renderQuotaTriggersLite(); } catch {}
    if (inline && typeof mobSheetTopPage === "function") {
      const top = mobSheetTopPage();
      if (top === "engine") renderMobSheetEngineSubpage($("#mob-sheet-sub2-scroll"));
      else if (top === "maint") renderMobSheetMaintSubpage($("#mob-sheet-sub2-scroll"));
    }
    if (activeSel) chpFocusEl(pop.querySelector(activeSel));
  }

  function syncChpMaint(pop, open, anim) {
    if (!open && chpMaintOpen) { chpMaintOpen = false; chpPopSig = ""; }
    if (!pop) return;
    const cl = pop.classList;
    cl?.toggle?.("is-maint-open", !!open);
    if (chpMaintT) { clearTimeout(chpMaintT); chpMaintT = 0; }
    cl?.remove?.("is-maint-anim");
    if (!anim) return;
    const scrollBox = pop === chpCtrlInnerEl() ? $("#mob-sheet-ctrl-clip") : pop;
    if (scrollBox) scrollBox.scrollTop = 0;
    if (open) {
      cl?.add?.("is-maint-anim");
      chpMaintT = setTimeout(() => { chpMaintT = 0; cl?.remove?.("is-maint-anim"); }, 180);
    }
    if (chpOpen) requestAnimationFrame(clipClampIfNeeded);
  }

  let chpLastReposW = 0;
  function resetChpPopPos(pop) {
    if (!pop) return;
    pop.classList?.remove?.("is-js-pos");
    const st = pop.style;
    if (!st) return;
    for (const p of ["position", "top", "left", "right", "bottom", "width", "min-width", "max-width", "height", "max-height", "transform-origin"]) {
      st.removeProperty?.(p);
      st[p.replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = "";
    }
  }
  function clampChpPopBottom(pop) {
    if (!pop || typeof pop.getBoundingClientRect !== "function") return;
    const vh = window.innerHeight || document.documentElement?.clientHeight || 0;
    if (vh <= 0) return;
    const rc = pop.getBoundingClientRect();
    if (!rc || (!rc.width && !rc.height)) return;
    const avail = Math.max(120, Math.floor(vh - Math.max(8, rc.top) - 12));
    if (rc.bottom > vh - 8 || rc.height > avail) {
      if (pop.style?.setProperty) pop.style.setProperty("max-height", `${avail}px`);
      else if (pop.style) pop.style.maxHeight = `${avail}px`;
    }
  }
  function positionChpPopJS() {
    const pop = chpPopEl(), btn = chpBtnEl();
    if (!pop || !btn || !btn.getBoundingClientRect) return;
    const vw = window.innerWidth || document.documentElement?.clientWidth || 1024;
    const btnRect = btn.getBoundingClientRect();
    const anchorRect = (btnRect && (btnRect.width || btnRect.height))
      ? btnRect
      : { left: 12, right: 12, top: 56, bottom: 56, width: 0, height: 0 };
    pop.classList.add("is-js-pos");
    const estW = vw <= 430 ? Math.max(0, vw - 24) : Math.min(336, Math.max(0, vw - 24));
    const estH = vw <= 430 ? 520 : 540;
    anchorPopover(pop, btn, {
      anchorRect,
      fixed: true,
      align: "start",
      gap: 8,
      margin: 12,
      fallbackVW: 1024,
      fallbackVH: 768,
      estWidth: estW,
      estHeight: estH,
      capWidthMargin: 24,
      capHeightMargin: 32,
      clampTop: false,
      transformOrigin: true,
    });
    clampChpPopBottom(pop);
  }
  function clipClampIfNeeded() {
    const pop = chpPopEl();
    if (!chpOpen || !pop) return;
    const vw = window.innerWidth || 0;
    const vh = window.innerHeight || 0;
    const btn = chpBtnEl();
    const btnRect = btn && typeof btn.getBoundingClientRect === "function" ? btn.getBoundingClientRect() : null;
    const btnHidden = !!(btnRect && !btnRect.width && !btnRect.height);
    if (pop.classList.contains("chp-fallback-open") || !supportsChpNativeAnchor() || (vw > 0 && vw <= 760) || btnHidden) {
      positionChpPopJS();
      return;
    }
    if (!pop.getBoundingClientRect) return;
    const rc = pop.getBoundingClientRect();
    if (!rc || (!rc.width && !rc.height)) return;
    const minLeft = (vw > 760 && vw <= 1000) ? 58 : 8;
    if (rc.left < minLeft || (vw > 0 && rc.right > vw - 8) || rc.top < 8) {
      positionChpPopJS();
      return;
    }
    if (vh > 0 && rc.bottom > vh - 8) {
      clampChpPopBottom(pop);
      const rc2 = pop.getBoundingClientRect();
      if (rc2 && (rc2.bottom > vh - 8 || rc2.top < 8)) {
        positionChpPopJS();
      }
    }
  }
  function queueChpReposition() {
    if (!chpOpen || chpReposRaf) return;
    chpReposRaf = requestAnimationFrame(() => {
      chpReposRaf = 0;
      const pop = chpPopEl();
      if (!chpOpen || !pop) return;
      const w = window.innerWidth || 0;
      const prevW = chpLastReposW || w;
      chpLastReposW = w;
      const crossedBreakpoint = (prevW <= 430) !== (w <= 430) || (prevW <= 760) !== (w <= 760) || (prevW <= 1000) !== (w <= 1000);
      if (crossedBreakpoint || (pop.classList.contains("is-js-pos") && w > 760)) {
        resetChpPopPos(pop);
      }
      clipClampIfNeeded();
    });
  }

  function clearChpCloseCleanup(pop) {
    if (chpCloseCleanupTimer) { clearTimeout(chpCloseCleanupTimer); chpCloseCleanupTimer = 0; }
    if (chpCloseCleanupHandler && pop?.removeEventListener) {
      pop.removeEventListener("transitionend", chpCloseCleanupHandler);
    }
    chpCloseCleanupHandler = null;
  }
  function chpExitTransitionMs(pop) {
    if (!pop || !hasNativePopover) return 0;
    try {
      if (typeof CSS === "undefined" || typeof CSS.supports !== "function" || !CSS.supports("overlay", "auto")) return 0;
      const raw = typeof getComputedStyle === "function" ? (getComputedStyle(pop)?.transitionDuration || "") : "";
      let maxMs = 0;
      for (const part of String(raw).split(",")) {
        const t = part.trim();
        if (!t) continue;
        const v = parseFloat(t);
        if (!Number.isFinite(v) || v <= 0) continue;
        maxMs = Math.max(maxMs, t.endsWith("ms") ? v : v * 1000);
      }
      return maxMs;
    } catch { return 0; }
  }
  function finishChpCloseVisuals(pop) {
    clearChpCloseCleanup(pop);
    if (!pop || chpOpen) return;
    syncChpMaint(pop, false);
    resetChpPopPos(pop);
  }
  function deferOrFinishChpCloseVisuals(pop, hadVisibleTransition) {
    clearChpCloseCleanup(pop);
    if (!pop) return;
    if (chpMaintOpen) { chpMaintOpen = false; chpPopSig = ""; }
    const durMs = hadVisibleTransition ? chpExitTransitionMs(pop) : 0;
    if (durMs <= 0) {
      syncChpMaint(pop, false);
      resetChpPopPos(pop);
      return;
    }
    const done = () => finishChpCloseVisuals(pop);
    chpCloseCleanupHandler = (ev) => {
      if (ev?.target !== pop) return;
      if (ev.propertyName === "display" || ev.propertyName === "overlay") {
        done();
      } else if (ev.propertyName === "opacity") {
        const curHandler = chpCloseCleanupHandler;
        const finishLater = () => {
          if (chpCloseCleanupHandler === curHandler && !chpOpen && !isPopoverShown(pop)) done();
        };
        if (typeof requestAnimationFrame === "function") requestAnimationFrame(finishLater);
        else finishLater();
      }
    };
    pop.addEventListener?.("transitionend", chpCloseCleanupHandler);
    chpCloseCleanupTimer = setTimeout(done, Math.min(2600, Math.ceil(durMs) + 80));
  }

  function closeCollieHeadPop() {
    chpOpen = false;
    chpEngineMenuOpen = false;
    const pop = chpPopEl();
    syncChpExpanded(false);
    if (pop) {
      const canNative = hasNativePopover && typeof pop.hidePopover === "function";
      const wasShown = canNative && isPopoverShown(pop);
      pop.classList.remove("chp-fallback-open");
      if (canNative) {
        try { if (wasShown) pop.hidePopover(); } catch {}
        deferOrFinishChpCloseVisuals(pop, wasShown);
      } else {
        clearChpCloseCleanup(pop);
        syncChpMaint(pop, false);
        resetChpPopPos(pop);
        pop.hidden = true;
      }
    } else {
      syncChpMaint(pop, false);
    }
  }

  function chpFocusInsidePop(force) {
    const pop = chpHostEl();
    if (!chpAnyOpen() || !pop || !pop.querySelector) return;
    if (!force && document.activeElement && pop.contains && pop.contains(document.activeElement)) return;
    if (chpMaintOpen) { chpFocusEl(pop.querySelector(".chp-maint-sum")); return; }
    chpFocusEl(pop.querySelector('.model-opt[aria-checked="true"]') || pop.querySelector("[data-handover-btn]:not([disabled])"));
  }

  async function chpPickModel(id) {
    if (chpModelSaving !== null) return;
    const currentChecked = chpResolvedCheckedModel(sup.router);
    if (id === currentChecked) return;
    chpModelSaving = id;
    chpPopSig = "";
    renderCollieHeadPop();
    try {
      if (!chpSettingsBase || chpSettingsDirty || chpSettingsDrifted(sup.router)) {
        chpCancelSettingsRefresh();
        const data = await api("/api/super/settings");
        if (data && data.settings && typeof data.settings === "object") {
          chpSyncSettingsBase(data.settings, sup.router);
        }
      }
      chpCancelSettingsRefresh();
      const wasFallback = !!(sup.router && sup.router.fallback_active);
      let res;
      const payload = { ...(chpSettingsBase || {}), router_model: id };
      if (wasFallback) {
        res = await api("/api/super/router/engine", {
          method: "POST",
          body: { kind: chpCurrentWebKind(), model: id, effort: "", confirm: true },
        });
      } else {
        res = await api("/api/super/settings", { body: { settings: payload } });
      }
      if (res?.settings) cacheSettingsData(res, true);
      chpCancelSettingsRefresh();
      chpModelSaving = null;
      const curKind = chpCurrentKind();
      const catModels = (chpModelsInfo && chpModelsInfo.models)
        || (modelInfoResolved[curKind + "@"] && modelInfoResolved[curKind + "@"].models)
        || (onbModelInfo(chpCurrentWebKind()).models)
        || [];
      const opt = catModels.find((m) => m && m.id === id);
      const name = id === "" ? tx("collie.head.modelDefault", "默认模型")
        : friendlyCatalogModelName(opt || id);
      const prevRunningModel = (sup.router && typeof sup.router.model === "string") ? sup.router.model : "";
      if (sup.router) {
        if (wasFallback) {
          sup.router.fallback_active = false;
          if (res && res.mode === "handover") chpStartOptimisticHandover();
          else { sup.router.model = id; sup.router.pending = false; }
        } else if (sup.router.alive) {
          if (id !== prevRunningModel) {
            sup.router.pending = true;
            chpPendingModelName = name;
          } else {
            chpPendingModelName = "";
          }
        } else {
          sup.router.model = id;
          sup.router.pending = false;
          chpPendingModelName = "";
        }
      }
      if (res && res.settings && typeof res.settings === "object") {
        chpSyncSettingsBase(res.settings, sup.router);
      } else {
        chpSyncSettingsBase(payload, sup.router);
      }
      if (onb.data && onbWebKind(onb.data.current) === chpCurrentWebKind()) onb.data.model = id;
      chpPopSig = "";
      renderCollieHead();
      renderCollieHeadPop();
      renderRouterPendingBars();
      syncQuotaContext();
      if (view === "collie" && onb.loadState === "ok" && onbPhase() === "ready") {
        try { renderSuper({ force: true }); } catch {}
      }
      const switchedMsg = (sup.router && sup.router.alive && !wasFallback && id !== prevRunningModel)
        ? tx("collie.head.modelSwitchedAuto", "已切至 {name}，本轮空闲后自动无感生效", { name })
        : tx("collie.head.modelSwitched", "已切换模型为 {name}", { name });
      toast(switchedMsg);
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } catch (err) {
      chpModelSaving = null;
      chpPopSig = "";
      renderCollieHeadPop();
      toast(tx("collie.head.modelSwitchFailed", "模型切换失败，请稍后重试") + "：" + ((err && err.message) || ""), "attn");
    }
  }

  async function chpPickEffort(effort) {
    if (chpEffortSaving !== null) return;
    const next = String(effort || "").trim().toLowerCase();
    if (next === chpResolvedEffort(sup.router)) return;
    chpEffortSaving = next;
    chpPopSig = "";
    renderCollieHeadPop();
    try {
      if (!chpSettingsBase || chpSettingsDirty || chpSettingsDrifted(sup.router)) {
        chpCancelSettingsRefresh();
        const data = await api("/api/super/settings");
        if (data && data.settings && typeof data.settings === "object") {
          chpSyncSettingsBase(data.settings, sup.router);
        }
      }
      chpCancelSettingsRefresh();
      const payload = { ...(chpSettingsBase || {}), router_effort: next };
      const res = await api("/api/super/settings", { body: { settings: payload } });
      if (res?.settings) cacheSettingsData(res, true);
      chpCancelSettingsRefresh();
      chpEffortSaving = null;
      if (res && res.settings && typeof res.settings === "object") {
        chpSyncSettingsBase(res.settings, sup.router);
      } else {
        chpSyncSettingsBase(payload, sup.router);
      }
      const runningEffort = String((sup.router && typeof sup.router.effort === "string" && sup.router.effort) || "").trim().toLowerCase();
      if (sup.router) {
        if (sup.router.alive && next !== runningEffort) {
          // A live router keeps its launch args until the next idle handover.
          sup.router.pending = true;
          chpPendingModelName = "";
        } else if (!sup.router.alive) {
          sup.router.effort = next;
          sup.router.pending = false;
        }
      }
      chpPopSig = "";
      renderCollieHead();
      renderCollieHeadPop();
      renderRouterPendingBars();
      syncQuotaContext();
      const label = next ? (EFFORT_LABEL[next] || next) : tx("common.default", "默认");
      toast((sup.router && sup.router.alive)
        ? tx("collie.head.effortSwitchedAuto", "思考强度已设为 {name}，本轮空闲后自动生效", { name: label })
        : tx("collie.head.effortSwitched", "思考强度已设为 {name}", { name: label }));
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } catch (err) {
      chpEffortSaving = null;
      chpPopSig = "";
      renderCollieHeadPop();
      toast(tx("collie.head.effortSwitchFailed", "思考强度切换失败，请稍后重试") + "：" + ((err && err.message) || ""), "attn");
    }
  }

  function chpHandoverErrText(code, err) {
    switch (code) {
      case "handover_in_progress": return tx("collie.head.handoverErrInProgress", "已经在交接中了");
      case "router_busy": return tx("collie.head.handoverErrBusy", "Collie 还在回复，等这一轮结束再交接");
      case "router_down": return tx("collie.head.handoverErrDown", "Collie 终端还没运行，发一条消息唤醒它");
      case "hub_updating": return tx("collie.head.handoverErrUpdating", "Hub 正在更新，稍后再试");
      default: return tx("collie.head.handoverErrFailed", "交接失败，请稍后重试") + ((err && err.message) ? "：" + err.message : "");
    }
  }

  function pendingApplyHandoverErrText(code, err) {
    switch (code) {
      case "router_busy": return tx("collie.pendingApplyErrBusy", "Collie 正在回复这一轮，等回答结束再点即可交接重启");
      case "handover_in_progress": return tx("collie.pendingApplyErrInProgress", "已经在交接记忆中，完成后会自动用新设置开启新会话");
      case "hub_updating": return tx("collie.head.handoverErrUpdating", "Hub 正在更新，稍后再试");
      default: return tx("collie.pendingApplyErrFailed", "交接重启失败，请稍后重试") + ((err && err.message) ? "：" + err.message : "");
    }
  }

  async function chpManualHandover() {
    if (chpBusy || chpOptimisticHandover) return;
    chpBusy = true;
    chpStartOptimisticHandover();
    chpPopSig = "";
    renderCollieHead();
    renderCollieHeadPop();
    renderRouterPendingBars();
    try {
      const res = await api("/api/super/handover", { method: "POST", body: {} });
      if (res && typeof res.pct === "number" && sup.router) sup.router.context = res.pct;
      toast(tx("collie.head.handoverOk", "已开始交接：Collie 正在整理记忆，完成后自动开启新会话"));
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } catch (err) {
      chpClearOptimisticHandover();
      chpPopSig = "";
      renderCollieHead();
      renderCollieHeadPop();
      renderRouterPendingBars();
      syncQuotaContext();
      toast(chpHandoverErrText(err && err.code, err), "attn");
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } finally {
      chpBusy = false;
      chpPopSig = "";
      renderCollieHeadPop();
    }
  }

  function chpEngineErrText(code, err) {
    switch (code) {
      case "invalid_engine": return tx("collie.head.engineErrInvalid", "不支持的引擎");
      case "engine_not_installed": return tx("collie.head.engineErrNotInstalled", "这台机器上没有安装该引擎");
      case "confirm_required": return tx("collie.head.engineErrConfirm", "请先确认切换");
      case "handover_in_progress": return tx("collie.head.handoverErrInProgress", "已经在交接中了");
      case "router_busy": return tx("collie.head.handoverErrBusy", "Collie 还在回复，等这一轮结束再切换");
      case "router_down": return tx("collie.head.handoverErrDown", "Collie 终端还没运行，切换后会直接开启新会话");
      case "hub_updating": return tx("collie.head.handoverErrUpdating", "Hub 正在更新，稍后再试");
      default: return tx("collie.head.engineSwitchFailed", "引擎切换失败，请稍后重试") + ((err && err.message) ? "：" + err.message : "");
    }
  }

  function chpSetEngineMenuOpen(open) {
    const next = !!open;
    if (chpEngineMenuOpen === next) return;
    chpEngineMenuOpen = next;
    chpPopSig = "";
    if (chpAnyOpen()) renderCollieHeadPop();
  }
  function chpToggleEngineMenu() { chpSetEngineMenuOpen(!chpEngineMenuOpen); }

  function chpEngineMenuKey(e) {
    const pop = chpHostEl();
    const dd = e.target && e.target.closest ? e.target.closest("[data-engine-dd]") : null;
    if (!dd || !pop || !pop.contains(dd)) return false;
    const trigger = dd.querySelector("[data-engine-menu-toggle]");
    const opts = Array.from(dd.querySelectorAll("[data-engine-opt]"));
    const onTrigger = !!(e.target.closest && e.target.closest("[data-engine-menu-toggle]"));
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      chpSetEngineMenuOpen(false);
      chpFocusEl(trigger);
      return true;
    }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (!chpEngineMenuOpen) {
        chpSetEngineMenuOpen(true);
        requestAnimationFrame(() => {
          const host = chpHostEl();
          const menu = host && host.querySelector("[data-engine-dd]");
          const rows = menu ? Array.from(menu.querySelectorAll("[data-engine-opt]")) : [];
          chpFocusEl(rows.find((r) => r.getAttribute("aria-selected") === "true") || rows[0]);
        });
        return true;
      }
      const idx = opts.indexOf(document.activeElement);
      const next = idx < 0
        ? (e.key === "ArrowDown" ? 0 : opts.length - 1)
        : (idx + (e.key === "ArrowDown" ? 1 : opts.length - 1)) % opts.length;
      chpFocusEl(opts[next]);
      return true;
    }
    if ((e.key === "Enter" || e.key === " ") && onTrigger) {
      if (e.key === " ") e.preventDefault();
      return false;
    }
    if (e.key === "Home" || e.key === "End") {
      e.preventDefault();
      chpFocusEl(e.key === "Home" ? opts[0] : opts[opts.length - 1]);
      return true;
    }
    return false;
  }

  async function chpChooseEngine(kind, opts = {}) {
    if (chpEngineSaving || chpEngineCanceling || !kind) return;
    const force = !!opts?.refresh;
    const cur = chpCurrentWebKind();
    if (chpMaintOpen) {
      chpMaintOpen = false;
      chpPopSig = "";
      syncChpMaint(chpHostEl(), false, true);
      if (kind === cur && !chpEnginePreview && !chpQueuedSwitch(sup.router)) { renderCollieHeadPop(); return; }
    }
    if (kind === cur) {
      if (chpEnginePreview) chpCancelEnginePreview();
      if (chpQueuedSwitch(sup.router)) chpCancelQueuedEngineSwitch();
      return;
    }
    if (chpEnginePreview === kind && !force) return;
    const seq = ++chpPreviewSeq;
    const prevTouched = force && chpPreviewEffortTouched;
    const prevEffort = force ? chpPreviewEffort : "";
    chpEnginePreview = kind;
    chpPreviewInfo = null;
    chpPreviewKind = "";
    chpPreviewModel = "";
    chpPreviewEffort = "";
    chpPreviewEffortTouched = false;
    chpPreviewLoading = true;
    chpPreviewErr = false;
    chpEngineErr = "";
    chpEngineBusyForce = false;
    chpPopSig = "";
    renderCollieHeadPop();
    const key = chpKindKey(kind);
    try {
      const info = await modelsFor(key, "", { refresh: force });
      // A newer option/cancel action may have superseded this catalog load.
      if (chpEnginePreview !== kind) return;
      if (seq !== chpPreviewSeq) return;
      chpPreviewInfo = info || { models: [], default: "" };
      chpPreviewKind = key;
      chpPreviewModel = (info && info.default) || "";
      const previewEfforts = typeof effortsFor === "function"
        ? effortsFor(chpPreviewInfo, key, chpPreviewModel)
        : [];
      const seedEffort = prevTouched ? prevEffort : chpResolvedEffort(sup.router);
      chpPreviewEffort = chpAlignEffort(seedEffort, previewEfforts);
      chpPreviewEffortTouched = prevTouched;
      chpPreviewErr = !hasModelCatalog(chpPreviewInfo);
    } catch {
      if (chpEnginePreview !== kind) return;
      if (seq !== chpPreviewSeq) return;
      chpPreviewInfo = { models: [], efforts: [] };
      chpPreviewKind = key;
      chpPreviewModel = "";
      chpPreviewEffort = "";
      chpPreviewEffortTouched = false;
      chpPreviewErr = true;
    } finally {
      if (seq === chpPreviewSeq) chpPreviewLoading = false;
    }
    chpPopSig = "";
    renderCollieHeadPop();
  }

  function chpPickPreviewModel(id) {
    if (chpEngineSaving || !chpEnginePreview) return;
    chpPreviewModel = id || "";
    const previewKey = chpPreviewKind || chpKindKey(chpEnginePreview);
    const previewEfforts = chpPreviewInfo && typeof effortsFor === "function"
      ? effortsFor(chpPreviewInfo, previewKey, chpPreviewModel)
      : [];
    if (previewEfforts.length > 0) {
      const baseEffort = chpPreviewEffortTouched ? chpPreviewEffort : (chpPreviewEffort || chpResolvedEffort(sup.router));
      chpPreviewEffort = chpAlignEffort(baseEffort, previewEfforts);
    }
    chpEngineErr = "";
    chpEngineBusyForce = false;
    chpPopSig = "";
    renderCollieHeadPop();
  }

  function chpPickPreviewEffort(effort) {
    if (chpEngineSaving || !chpEnginePreview) return;
    const norm = normalizeEffortValue(effort);
    const previewKey = chpPreviewKind || chpKindKey(chpEnginePreview);
    const previewEfforts = chpPreviewInfo && typeof effortsFor === "function"
      ? effortsFor(chpPreviewInfo, previewKey, chpPreviewModel)
      : [];
    if (norm) {
      const hit = previewEfforts.find((c) => normalizeEffortValue(c) === norm);
      if (!hit) return;
      chpPreviewEffort = hit;
    } else {
      chpPreviewEffort = "";
    }
    chpPreviewEffortTouched = true;
    chpEngineErr = "";
    chpEngineBusyForce = false;
    chpPopSig = "";
    renderCollieHeadPop();
  }

  function chpCancelEnginePreview() {
    if (chpEngineSaving) return;
    chpPreviewSeq++;
    chpEnginePreview = "";
    chpPreviewInfo = null;
    chpPreviewKind = "";
    chpPreviewModel = "";
    chpPreviewEffort = "";
    chpPreviewEffortTouched = false;
    chpPreviewLoading = false;
    chpPreviewErr = false;
    chpEngineErr = "";
    chpEngineBusyForce = false;
    chpPopSig = "";
    renderCollieHeadPop();
    const pop = chpHostEl();
    chpFocusEl(pop?.querySelector?.("[data-engine-menu-toggle]"));
  }

  function chpApplyEngineSwitchSuccess(res, kind, model, effort, force) {
    const switchedKind = (res && res.kind) || kind;
    // Leave preview mode and drop the old catalog cache; the pop re-renders
    // with the new engine's live model list.
    chpPreviewSeq++;
    chpEnginePreview = "";
    chpPreviewInfo = null;
    chpPreviewKind = "";
    chpPreviewModel = "";
    chpPreviewEffort = "";
    chpPreviewEffortTouched = false;
    chpPreviewLoading = false;
    chpPreviewErr = false;
    chpEngineErr = "";
    chpEngineBusyForce = false;
    chpEngineSaving = false;
    chpEngineCanceling = false;
    chpEngineMenuOpen = false;
    chpModelsInfo = null;
    chpModelsKind = "";
    chpModelsLoading = false;
    chpModelsErr = false;
    chpPopSig = "";
    ensureChpEngines(true);
    const nextEffort = (res && res.settings && typeof res.settings === "object")
      ? normalizeEffortValue(res.settings.router_effort || "")
      : effort;
    if (sup.router) sup.router.pending_switch = null;
    if (res && res.mode === "handover") {
      chpStartOptimisticHandover();
      if (typeof res.pct === "number" && sup.router) sup.router.context = res.pct;
    } else if (sup.router) {
      sup.router.kind = chpKindKey(switchedKind);
      sup.router.quota_kind = "";
      sup.router.model = model;
      sup.router.effort = nextEffort;
      sup.router.pending = res && res.mode === "restart" ? false : !!sup.router.alive;
    }
    if (res && res.settings && typeof res.settings === "object") {
      cacheSettingsData(res, true);
      chpSyncSettingsBase(res.settings, sup.router);
    }
    renderCollieHead();
    renderCollieHeadPop();
    renderRouterPendingBars();
    syncQuotaContext();
    ensureChpPopData(chpKindKey(switchedKind), { refreshSettings: false }).then(() => {
      if (chpAnyOpen()) { chpPopSig = ""; renderCollieHeadPop(); }
    }).catch(() => {});
    toast(force && res && res.mode === "restart"
      ? tx("collie.head.engineForceSwitched", "已强制切换到 {engine}，正在直接重启新会话", { engine: chpEngineLabel(switchedKind) })
      : tx("collie.head.engineSwitched", "已切换到 {engine}，记忆自动保留，正在开启新会话", { engine: chpEngineLabel(switchedKind) }));
    api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
  }

  async function chpConfirmEngineSwitch(opts = {}) {
    if (chpEngineSaving || chpEngineCanceling || !chpEnginePreview) return;
    const kind = chpEnginePreview;
    const model = chpPreviewModel || "";
    const previewKey = chpPreviewKind || chpKindKey(kind);
    const previewEfforts = chpPreviewInfo && typeof effortsFor === "function"
      ? effortsFor(chpPreviewInfo, previewKey, model)
      : [];
    const effort = chpAlignEffort(chpPreviewEffort, previewEfforts);
    const explicitDefault = chpPreviewEffortTouched && previewEfforts.length > 0 && effort === "";
    const force = !!(opts && opts.force);
    chpEngineSaving = true;
    chpEngineErr = "";
    chpPopSig = "";
    renderCollieHeadPop();
    try {
      chpCancelSettingsRefresh();
      const body = { kind, model, effort, confirm: true };
      if (explicitDefault) body.effort_explicit = true;
      if (force) body.force = true;
      const res = await api("/api/super/router/engine", {
        method: "POST",
        body,
      });
      chpCancelSettingsRefresh();
      if (res && (res.queued || res.mode === "queued")) {
        const ps = (res.pending_switch && typeof res.pending_switch === "object")
          ? res.pending_switch
          : { kind, label: chpEngineLabel(kind), model, effort, effort_explicit: explicitDefault };
        chpPreviewSeq++;
        chpEnginePreview = "";
        chpPreviewInfo = null;
        chpPreviewKind = "";
        chpPreviewModel = "";
        chpPreviewEffort = "";
        chpPreviewEffortTouched = false;
        chpPreviewLoading = false;
        chpPreviewErr = false;
        chpEngineErr = "";
        chpEngineBusyForce = false;
        chpEngineSaving = false;
        chpEngineMenuOpen = false;
        if (sup.router) sup.router.pending_switch = ps;
        if (res.settings && typeof res.settings === "object") {
          cacheSettingsData(res, true);
          chpSyncSettingsBase(res.settings, sup.router);
        }
        chpPopSig = "";
        renderCollieHead();
        renderCollieHeadPop();
        renderRouterPendingBars();
        toast(tx("collie.head.engineQueuedToast", "已排队，本轮结束后自动切换到 {target}", { target: chpQueuedSwitchTarget(ps, sup.router) }));
        api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
        return;
      }
      if (res && res.mode === "canceled") {
        chpPreviewSeq++;
        chpEnginePreview = "";
        chpPreviewInfo = null;
        chpPreviewKind = "";
        chpPreviewModel = "";
        chpPreviewEffort = "";
        chpPreviewEffortTouched = false;
        chpPreviewLoading = false;
        chpPreviewErr = false;
        chpEngineErr = "";
        chpEngineBusyForce = false;
        chpEngineSaving = false;
        chpEngineMenuOpen = false;
        if (sup.router) sup.router.pending_switch = null;
        chpPopSig = "";
        renderCollieHead();
        renderCollieHeadPop();
        renderRouterPendingBars();
        toast(tx("collie.head.engineQueueCanceled", "已取消排队的引擎切换"));
        api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
        return;
      }
      chpApplyEngineSwitchSuccess(res, kind, model, effort, force);
    } catch (err) {
      chpEngineSaving = false;
      chpEngineBusyForce = !!(err && err.code === "router_busy");
      chpEngineErr = chpEngineErrText(err && err.code, err);
      chpPopSig = "";
      renderCollieHeadPop();
      if (chpEngineBusyForce && chpAnyOpen()) {
        chpFocusEl(chpHostEl()?.querySelector?.("[data-engine-confirm]"));
      }
      toast(chpEngineErr, "attn");
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    }
  }

  async function chpCancelQueuedEngineSwitch() {
    if (chpEngineCanceling || chpEngineSaving) return;
    chpEngineCanceling = true;
    chpEngineErr = "";
    chpPopSig = "";
    renderCollieHeadPop();
    try {
      const res = await api("/api/super/router/engine/cancel", {
        method: "POST",
        body: {},
      });
      chpEngineCanceling = false;
      chpEngineErr = "";
      if (sup.router) sup.router.pending_switch = null;
      if (res && res.settings && typeof res.settings === "object") {
        cacheSettingsData(res, true);
        chpSyncSettingsBase(res.settings, sup.router);
      }
      chpPopSig = "";
      renderCollieHead();
      renderCollieHeadPop();
      renderRouterPendingBars();
      toast(tx("collie.head.engineQueueCanceled", "已取消排队的引擎切换"));
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } catch (err) {
      chpEngineCanceling = false;
      chpEngineErr = tx("collie.head.engineQueueCancelFailed", "取消排队失败，请稍后重试") + ((err && err.message) ? "：" + err.message : "");
      chpPopSig = "";
      renderCollieHeadPop();
      toast(chpEngineErr, "attn");
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    }
  }

  async function chpForceQueuedEngineSwitch() {
    if (chpEngineSaving || chpEngineCanceling) return;
    const ps = chpQueuedSwitch(sup.router);
    if (!ps) return;
    const kind = ps.kind;
    const model = ps.model || "";
    const effort = normalizeEffortValue(ps.effort || "");
    const explicitDefault = !!ps.effort_explicit && effort === "";
    chpEngineSaving = true;
    chpEngineErr = "";
    chpPopSig = "";
    renderCollieHeadPop();
    try {
      chpCancelSettingsRefresh();
      const body = { kind, model, effort, confirm: true, force: true };
      if (explicitDefault) body.effort_explicit = true;
      const res = await api("/api/super/router/engine", {
        method: "POST",
        body,
      });
      chpCancelSettingsRefresh();
      chpApplyEngineSwitchSuccess(res, kind, model, effort, true);
    } catch (err) {
      chpEngineSaving = false;
      chpEngineErr = chpEngineErrText(err && err.code, err);
      chpPopSig = "";
      renderCollieHeadPop();
      toast(chpEngineErr, "attn");
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    }
  }

  async function chpRestorePrimary() {
    if (chpRestoringPrimary) return;
    chpRestoringPrimary = true;
    chpPopSig = "";
    renderCollieHeadPop();
    try {
      const res = await api("/api/super/router/recover", {
        method: "POST",
        body: { restore_primary: true },
      });
      chpRestoringPrimary = false;
      chpModelsInfo = null;
      chpModelsKind = "";
      chpModelsLoading = false;
      chpModelsErr = false;
      chpEnginesLoaded = false;
      chpPopSig = "";
      if (sup.router) {
        sup.router.fallback_active = false;
        if (res && res.kind) {
          sup.router.kind = chpKindKey(res.kind);
          sup.router.quota_kind = "";
        }
        if (res && typeof res.model === "string") sup.router.model = res.model;
        if (res && res.mode === "handover") chpStartOptimisticHandover();
      }
      if (res && res.settings && typeof res.settings === "object") {
        chpSyncSettingsBase(res.settings, sup.router);
      }
      renderCollieHead();
      renderCollieHeadPop();
      renderRouterPendingBars();
      syncQuotaContext();
      const lbl = (res && res.label) || chpEngineLabel((res && res.kind) || chpCurrentWebKind());
      toast(tx("collie.head.fallbackRestored", "已切回主模型 {name}，正在开启新会话", { name: lbl }));
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } catch (err) {
      chpRestoringPrimary = false;
      chpPopSig = "";
      renderCollieHeadPop();
      toast(err?.message || tx("collie.quotaSwitchFailed", "切换失败，请稍后重试"), "attn");
    }
  }

  function initCollieHeadPop() {
    if (chpInitBound) return;
    const btn = chpBtnEl(), pop = chpPopEl();
    if (!btn || !pop) return;
    chpInitBound = true;

    const isStateHitTrig = (target) => {
      if (!target) return null;
      const hit = $("#collie-head-state-hit");
      const kind = hit?.classList?.contains?.("is-term-trig") ? "term" : "";
      if (!hit || !kind) return null;
      if (
        target === hit
        || target === $("#collie-head-human")
        || target === $("#collie-head-dot")
        || hit.contains?.(target)
        || target.closest?.("#collie-head-state-hit") === hit
      ) return { hit, kind };
      return null;
    };
    const activateStateHitTrig = (trig, e, fromKeyboard) => {
      e.preventDefault();
      e.stopPropagation();
      e.stopImmediatePropagation?.();
      if (chpOpen || chpPopShown(pop)) closeCollieHeadPop();
      if (trig.kind === "term") {
        openRouterTerminal(chpBlockedTermPaneId);
      }
    };
    const onTasksTrigClick = (e) => {
      if (e.button && e.button !== 0) return;
      const trig = isStateHitTrig(e.target);
      if (!trig) return;
      activateStateHitTrig(trig, e, e.detail === 0);
    };
    const onTasksTrigKeydown = (e) => {
      const trig = isStateHitTrig(e.target);
      if (!trig) return;
      if (e.key === "Enter") {
        activateStateHitTrig(trig, e, true);
      } else if (e.key === " ") {
        e.preventDefault();
        e.stopPropagation();
        e.stopImmediatePropagation?.();
      }
    };
    const onTasksTrigKeyup = (e) => {
      const trig = isStateHitTrig(e.target);
      if (!trig) return;
      if (e.key === " ") {
        activateStateHitTrig(trig, e, true);
      }
    };
    btn.addEventListener("click", onTasksTrigClick, true);
    btn.addEventListener("keydown", onTasksTrigKeydown, true);
    btn.addEventListener("keyup", onTasksTrigKeyup, true);
    const stateHitEl = $("#collie-head-state-hit");
    if (stateHitEl) {
      stateHitEl.addEventListener("click", onTasksTrigClick);
      stateHitEl.addEventListener("keydown", onTasksTrigKeydown);
      stateHitEl.addEventListener("keyup", onTasksTrigKeyup);
    }

    const openPop = () => {
      if (chpInlineOpen) closeMobSheetCtrl({ immediate: true });
      const inlineInner = chpCtrlInnerEl();
      if (inlineInner && inlineInner.innerHTML) {
        inlineInner.innerHTML = "";
        chpPopSig = "";
        chpPopStructSig = "";
      }
      chpOpen = true;
      chpLastReposW = window.innerWidth || 0;
      clearChpCloseCleanup(pop);
      syncChpMaint(pop, false);
      resetChpPopPos(pop);
      syncChpExpanded(true);
      try { closeCollieMenus(); } catch {}
      try { if (superSearchOpen && typeof closeSuperSearchFn === "function") closeSuperSearchFn(false); } catch {}
      try { if (typeof closeNotesDropdownIfOpen === "function") closeNotesDropdownIfOpen(); } catch {}
      chpHydrateFromCache(chpCurrentKind());
      const popDataTask = ensureChpPopData(chpCurrentKind(), { deferRender: true });
      renderCollieHead();
      renderCollieHeadPop();
      const vw = window.innerWidth || 0;
      const btnRect = btn && typeof btn.getBoundingClientRect === "function" ? btn.getBoundingClientRect() : null;
      const btnHidden = !!(btnRect && !btnRect.width && !btnRect.height);
      if (pop.classList.contains("chp-fallback-open") || !supportsChpNativeAnchor() || (vw > 0 && vw <= 760) || btnHidden) {
        positionChpPopJS();
      }
      const openedChecked = chpResolvedCheckedModel(sup.router);
      requestAnimationFrame(chpFocusInsidePop);
      popDataTask.then(() => {
        if (!chpOpen) return;
        const settledChecked = chpResolvedCheckedModel(sup.router);
        renderCollieHeadPop();
        chpFocusInsidePop(openedChecked !== settledChecked);
      }).catch(() => {});
      ensureChpEngines().then(() => {
        if (chpOpen) renderCollieHeadPop();
      }).catch(() => {});
      if (typeof ensureQuotaLoaded === "function") {
        ensureQuotaLoaded({ silent: true }).catch(() => {});
      }
      requestAnimationFrame(clipClampIfNeeded);
      setTimeout(clipClampIfNeeded, 260);
    };

    pop.addEventListener("beforetoggle", (e) => {
      const opening = e && e.newState === "open";
      if (opening) openPop();
      else { chpOpen = false; syncChpExpanded(false); }
    });
    pop.addEventListener("toggle", (e) => {
      if (e?.target && e.target !== pop) return;
      const open = !!(e && e.newState === "open");
      chpOpen = open;
      syncChpExpanded(open);
      if (!open) {
        pop.classList.remove("chp-fallback-open");
        chpEngineMenuOpen = false;
        if (!chpCloseCleanupTimer) deferOrFinishChpCloseVisuals(pop, true);
      }
    });
    pop.addEventListener("keydown", (e) => {
      if (chpEngineMenuKey(e)) return;
      if (e.key === "Escape") {
        e.stopPropagation();
        closeCollieHeadPop();
        chpFocusEl(chpBtnEl());
        return;
      }
      if (chpMaintOpen || (e.key !== "ArrowDown" && e.key !== "ArrowUp")) return;
      const rows = $$('[role="radio"]', pop);
      if (!rows.length) return;
      const idx = rows.indexOf(document.activeElement);
      const next = idx < 0 ? 0 : (idx + (e.key === "ArrowDown" ? 1 : rows.length - 1)) % rows.length;
      e.preventDefault();
      chpFocusEl(rows[next]);
      rows[next].click();
    });

    const sheetHeadBtn = chpSheetBtnEl();
    const sheetCtrl = chpCtrlEl();
    sheetHeadBtn?.addEventListener("click", (e) => {
      e.preventDefault();
      e.stopPropagation();
      if (typeof pushMobSheetPage === "function" && typeof isMobileBottomSheetActive === "function" && isMobileBottomSheetActive()) {
        pushMobSheetPage("collie", { focusInside: e.detail === 0 });
      } else {
        setMobSheetCtrlOpen(!chpInlineOpen, { focusInside: e.detail === 0 });
      }
    });
    sheetCtrl?.addEventListener("keydown", (e) => {
      if (!chpInlineOpen) return;
      if (chpEngineMenuKey(e)) return;
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        if (typeof popMobSheetPage === "function" && typeof mobSheetDepth === "function" && mobSheetDepth() > 0) {
          popMobSheetPage({ restoreFocus: true });
        } else {
          closeMobSheetCtrl({ restoreFocus: true });
        }
        return;
      }
      if (chpMaintOpen || (e.key !== "ArrowDown" && e.key !== "ArrowUp")) return;
      const inner = chpCtrlInnerEl();
      const rows = inner ? $$('[role="radio"]', inner) : [];
      if (!rows.length) return;
      const idx = rows.indexOf(document.activeElement);
      const next = idx < 0 ? 0 : (idx + (e.key === "ArrowDown" ? 1 : rows.length - 1)) % rows.length;
      e.preventDefault();
      chpFocusEl(rows[next]);
      rows[next].click();
    });
    sheetCtrl?.addEventListener("toggle", (e) => {
      if (e.target && e.target.classList?.contains?.("chp-maint-fold")) {
        chpMaintOpen = !!e.target.open;
        syncChpMaint(chpCtrlInnerEl(), chpMaintOpen, true);
      }
    }, true);

    window.addEventListener("resize", queueChpReposition, { passive: true });
    window.addEventListener("scroll", (e) => {
      if (!chpOpen) return;
      const t = e.target;
      const anchor = chpBtnEl();
      if (t && pop.contains && pop.contains(t)) return;
      if (t && t !== document && t !== window && t !== document.documentElement && (!t.contains || !anchor || !t.contains(anchor))) return;
      queueChpReposition();
    }, { passive: true, capture: true });
    window.addEventListener("collie:lang", () => {
      chpSig = "";
      chpPopSig = "";
      renderCollieHead();
      if (chpAnyOpen()) renderCollieHeadPop();
    });

    if (!hasNativePopover) {
      // Progressive-enhancement path for engines without the Popover API.
      btn.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        if (chpPopShown(pop)) { closeCollieHeadPop(); return; }
        pop.hidden = false;
        pop.classList.add("chp-fallback-open");
        openPop();
      });
      document.addEventListener("click", (e) => {
        if (!chpOpen || !e.target || !e.target.closest) return;
        if (e.target.closest("#collie-head-pop") || e.target.closest("#collie-head-btn")) return;
        closeCollieHeadPop();
      });
      document.addEventListener("keydown", (e) => {
        if (e.key === "Escape" && chpOpen) {
          closeCollieHeadPop();
          try { chpBtnEl()?.focus(); } catch {}
        }
      });
    }

    document.addEventListener("click", (e) => {
      if (!e.target || !e.target.closest) return;
      if (chpEngineMenuOpen && !e.target.closest("[data-engine-dd]")) {
        chpEngineMenuOpen = false;
        chpPopSig = "";
        if (chpInHost(e.target)) {
          e.preventDefault();
          e.stopPropagation();
        }
        if (chpAnyOpen()) renderCollieHeadPop();
        return;
      }
      const sheetPush = e.target.closest("[data-sheet-push]");
      if (sheetPush && chpInHost(sheetPush)) {
        const targetPage = sheetPush.dataset.sheetPush || "";
        if (typeof pushMobSheetPage === "function" && targetPage) {
          e.preventDefault();
          pushMobSheetPage(targetPage, { focusInside: e.detail === 0 });
        }
        return;
      }
      const sheetEngOpt = e.target.closest("[data-sheet-engine-opt]");
      if (sheetEngOpt && chpInHost(sheetEngOpt)) {
        const nextKind = sheetEngOpt.dataset.sheetEngineOpt || "";
        const fromKeyboard = e.detail === 0;
        e.preventDefault();
        if (typeof popMobSheetPage === "function") popMobSheetPage({ restoreFocus: fromKeyboard });
        const clip = $("#mob-sheet-ctrl-clip");
        if (clip) clip.scrollTop = 0;
        chpChooseEngine(nextKind);
        if (fromKeyboard && chpInlineOpen && (typeof mobSheetTopPage !== "function" || mobSheetTopPage() === "collie")) {
          const host = chpCtrlInnerEl();
          const target = host?.querySelector?.('[data-engine-confirm], [data-sheet-push="engine"]') || $("#mob-sheet-back");
          chpFocusEl(target);
        }
        return;
      }
      const engToggle = e.target.closest("[data-engine-menu-toggle]");
      if (engToggle && chpInHost(engToggle)) { chpToggleEngineMenu(); return; }
      const engOpt = e.target.closest("[data-engine-opt]");
      if (engOpt && chpInHost(engOpt)) {
        chpSetEngineMenuOpen(false);
        chpChooseEngine(engOpt.dataset.engineOpt || "");
        return;
      }
      const previewModel = e.target.closest("[data-preview-model]");
      if (previewModel && chpInHost(previewModel)) { chpPickPreviewModel(previewModel.dataset.previewModel || ""); return; }
      const previewEff = e.target.closest("[data-preview-effort]");
      if (previewEff && chpInHost(previewEff) && !previewEff.disabled) { chpPickPreviewEffort(previewEff.dataset.previewEffort || ""); return; }
      const engCancel = e.target.closest("[data-engine-cancel]");
      if (engCancel && chpInHost(engCancel) && !engCancel.disabled) { chpCancelEnginePreview(); return; }
      const engConfirm = e.target.closest("[data-engine-confirm]");
      if (engConfirm && chpInHost(engConfirm) && !engConfirm.disabled) {
        chpConfirmEngineSwitch({ force: engConfirm.dataset?.engineForce === "1" || chpEngineBusyForce });
        return;
      }
      const engQueueCancel = e.target.closest("[data-engine-queue-cancel]");
      if (engQueueCancel && chpInHost(engQueueCancel) && !engQueueCancel.disabled) {
        chpCancelQueuedEngineSwitch();
        return;
      }
      const engQueueForce = e.target.closest("[data-engine-queue-force]");
      if (engQueueForce && chpInHost(engQueueForce) && !engQueueForce.disabled) {
        chpForceQueuedEngineSwitch();
        return;
      }
      const retryModels = e.target.closest("[data-models-retry]");
      if (retryModels && chpInHost(retryModels)) {
        if (chpEnginePreview) {
          chpChooseEngine(chpEnginePreview, { refresh: true });
        } else {
          ensureChpPopData(chpCurrentKind(), { refresh: true }).then(() => {
            if (chpAnyOpen()) { chpPopSig = ""; renderCollieHeadPop(); chpFocusInsidePop(true); }
          }).catch(() => {});
        }
        return;
      }
      const restoreBtn = e.target.closest("[data-restore-primary]");
      if (restoreBtn && chpInHost(restoreBtn) && !restoreBtn.disabled) { chpRestorePrimary(); return; }
      const pickEff = e.target.closest("[data-pick-effort]");
      if (pickEff && chpInHost(pickEff)) { chpPickEffort(pickEff.dataset.pickEffort || ""); return; }
      const pick = e.target.closest("[data-pick-model]");
      if (pick && chpInHost(pick)) { chpPickModel(pick.dataset.pickModel || ""); return; }
      const ho = e.target.closest("[data-handover-btn]");
      if (ho && chpInHost(ho) && !ho.disabled) { chpManualHandover(); return; }
      const maintBtn = e.target.closest("[data-chp-maint]");
      if (maintBtn && chpInHost(maintBtn) && !maintBtn.disabled) {
        const mAct = maintBtn.dataset.chpMaint;
        if (mAct === "update-cancel") {
          if (typeof cancelQueuedUpdate === "function") cancelQueuedUpdate();
          return;
        }
        const fromInline = chpInlineOpen;
        if (mAct === "quota") {
          if (!fromInline) closeCollieHeadPop();
          if (typeof openQuotaPopover === "function") openQuotaPopover();
          else window.__collieQuota?.open?.();
          return;
        }
        if (mAct === "router-open") {
          if (fromInline && typeof navigateFromMobileDrawer === "function") {
            const pid = typeof resolveRouterPaneId === "function" ? resolveRouterPaneId(sup?.router) : "";
            if (pid) { navigateFromMobileDrawer("#/p/" + encodeURIComponent(pid)); return; }
          }
          if (fromInline) closeMobSheetCtrl({ immediate: true, skipHistory: true });
          else closeCollieHeadPop();
          if (fromInline && typeof setMobileDrawerOpen === "function") setMobileDrawerOpen(false, { immediate: true });
          openRouterSession();
          return;
        }
        if (mAct === "open-prefs") {
          if (fromInline && typeof navigateFromMobileDrawer === "function") {
            navigateFromMobileDrawer("#/prefs");
            return;
          }
          if (fromInline) closeMobSheetCtrl({ immediate: true, skipHistory: true });
          else closeCollieHeadPop();
          location.hash = "#/prefs";
          return;
        }
        if (fromInline) closeMobSheetCtrl({ immediate: true });
        else closeCollieHeadPop();
        if (mAct === "update") {
          if (typeof runUpdateAll === "function") runUpdateAll();
          return;
        }
        if (mAct === "router-restart") {
          if (!confirm(tx("collie.restartConfirm", "重启 Collie？它会读自己的记忆恢复上下文，排队的消息不会丢。"))) return;
          api("/api/super/router/restart", { method: "POST", body: {} })
            .then(() => toast(tx("collie.restarting", "Collie 正在重启")))
            .catch((err) => toast(err.message, "attn"));
          return;
        }
        if (mAct === "pause") {
          fetchSettingsCached().then((data) => {
            const cur = (data || {}).settings || {};
            return api("/api/super/settings", { body: { settings: { ...cur, paused: !cur.paused } } }).then((res) => {
              cacheSettingsData(res, true);
              toast(cur.paused ? tx("collie.resumedToast", "已恢复投递") : tx("collie.pausedToast", "已暂停投递"));
            });
          }).catch((err) => toast(err.message, "attn"));
          return;
        }
      }
    });
    pop.addEventListener("toggle", (e) => {
      if (e.target && e.target.classList?.contains?.("chp-maint-fold")) {
        chpMaintOpen = !!e.target.open;
        syncChpMaint(pop, chpMaintOpen, true);
      }
    }, true);
    // Opening the other top-right surfaces must dismiss the head pop first.
    document.addEventListener("click", (e) => {
      if (e.target && e.target.closest && e.target.closest("#super-search-btn, #side-search-btn, #rail-search-btn")) {
        closeCollieHeadPop();
      }
    }, true);
  }
  initCollieHeadPop();

