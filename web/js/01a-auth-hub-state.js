  // ───────────────────────────── auth
  let liveEv = null;
  let liveEvRetryTimer = 0;
  let liveEvRetryAttempt = 0;
  let liveEvOfflineTimer = 0;
  let sessionRecoverTimer = 0;
  let sessionRecoverAttempt = 0;
  let bootRetryTimer = 0;
  let bootRetryAttempt = 0;
  let bootOfflineEl = null;
  let bootOfflineReloadMode = false;
  let streamRetryTimer = 0;
  let streamRetryAttempt = 0;
  let wdStreamRetryTimer = 0;
  let wdStreamRetryAttempt = 0;
  let bgAuxReleaseTimer = 0;
  let pendingSseResync = false;
  let lastQuotaEtag = "";
  function sseDataTag(raw) {
    if (typeof raw !== "string" || !raw) return "";
    let h = 0x811c9dc5;
    for (let i = 0; i < raw.length; i++) h = Math.imul(h ^ raw.charCodeAt(i), 0x01000193) >>> 0;
    return "h:" + h.toString(36) + ":" + raw.length.toString(36);
  }
  const AUX_STREAM_BG_RELEASE_MS = 5000;
  let loginPairFailed = false;
  const esClosedState = () => (typeof EventSource !== "undefined" && typeof EventSource.CLOSED === "number" ? EventSource.CLOSED : 2);
  const esOpenState = () => (typeof EventSource !== "undefined" && typeof EventSource.OPEN === "number" ? EventSource.OPEN : 1);
  // Mounted login screen only (#login visible & #app hidden).
  function isLoginVisible() {
    return Boolean($("#login") && !$("#login").hidden && (!$("#app") || $("#app").hidden));
  }
  function cancelSessionAutoRecover() {
    if (sessionRecoverTimer) { clearTimeout(sessionRecoverTimer); sessionRecoverTimer = 0; }
    sessionRecoverAttempt = 0;
  }
  function scheduleSessionAutoRecover() {
    if (window.__collieDemo || isLoginVisible() || sessionRecoverTimer) return;
    const delay = Math.min(15000, 2000 * Math.pow(2, Math.min(sessionRecoverAttempt, 3)));
    sessionRecoverAttempt++;
    sessionRecoverTimer = setTimeout(async () => {
      sessionRecoverTimer = 0;
      if (isLoginVisible()) { sessionRecoverAttempt = 0; return; }
      if (document.hidden) return; // visibilitychange will retry immediately on return
      const st = await restoreSessionState();
      if (isLoginVisible()) return;
      if (st === "ok") {
        cancelSessionAutoRecover();
        setConnDotState(true);
        if (offlineBootPending) {
          offlineBootPending = false;
          boot();
          return;
        }
        if (booted && !cachePreAuth) {
          connect();
          silentRevalidateOnResume("auth-recover");
          reconnectActiveAuxStreams(true);
        }
      } else if (st === "revoked") {
        cancelSessionAutoRecover();
        clearSnapCache();
        showLogin();
      } else {
        scheduleSessionAutoRecover();
      }
    }, delay);
  }
  function cancelBootRetry() {
    if (bootRetryTimer) { clearTimeout(bootRetryTimer); bootRetryTimer = 0; }
    bootRetryAttempt = 0;
  }
  function hideBootOfflineOverlay() {
    bootOfflineReloadMode = false;
    if (bootOfflineEl) {
      bootOfflineEl.hidden = true;
      try { bootOfflineEl.remove?.(); } catch {}
      bootOfflineEl = null;
    }
  }
  function showBootOfflineOverlay(detail = "", opts = null) {
    if (window.__collieDemo || isLoginVisible() || !$("#app")?.hidden) return;
    if (typeof document.createElement !== "function" || !document.body) return;
    const useReload = !!(opts?.gatewayAuth || opts?.reload);
    bootOfflineReloadMode = useReload;
    let box = bootOfflineEl || document.getElementById?.("boot-offline");
    if (!box) {
      box = document.createElement("section");
      box.id = "boot-offline";
      box.className = "boot-offline";
      box.setAttribute("role", "status");
      box.setAttribute("aria-live", "polite");
      box.innerHTML =
        `<div class="boot-offline-card">`
        + `<div class="boot-offline-mark" aria-hidden="true"><span class="tl-spin"></span></div>`
        + `<h1 id="boot-offline-title"></h1>`
        + `<p id="boot-offline-desc"></p>`
        + `<div class="boot-offline-acts">`
        + `<button type="button" class="btn primary" id="boot-offline-retry"></button>`
        + `<button type="button" class="btn ghost" id="boot-offline-login"></button>`
        + `</div></div>`;
      if (typeof document.body.append === "function") document.body.append(box);
      else if (typeof document.body.appendChild === "function") document.body.appendChild(box);
      const retryBtn = box.querySelector?.("#boot-offline-retry");
      retryBtn?.addEventListener?.("click", () => {
        cancelBootRetry();
        if (bootOfflineReloadMode) {
          reloadForGatewayAuth(true);
          return;
        }
        boot();
      });
      const loginBtn = box.querySelector?.("#boot-offline-login");
      loginBtn?.addEventListener?.("click", () => {
        cancelBootRetry();
        hideBootOfflineOverlay();
        showLogin();
      });
      bootOfflineEl = box;
    }
    const titleEl = box.querySelector?.("#boot-offline-title");
    const descEl = box.querySelector?.("#boot-offline-desc");
    const retryBtn = box.querySelector?.("#boot-offline-retry");
    const loginBtn = box.querySelector?.("#boot-offline-login");
    if (titleEl) titleEl.textContent = tx("boot.offlineTitle");
    if (descEl) descEl.textContent = detail || tx("boot.offlineDesc");
    if (retryBtn) retryBtn.textContent = useReload ? tx("common.reloadNow", "立即刷新") : tx("boot.retryNow");
    if (loginBtn) loginBtn.textContent = tx("boot.toLogin");
    box.hidden = false;
    cancelBootWatchdog();
  }
  function scheduleBootRetry() {
    if (window.__collieDemo || isLoginVisible() || bootRetryTimer) return;
    const delay = Math.min(15000, 2000 * Math.pow(2, Math.min(bootRetryAttempt, 3)));
    bootRetryAttempt++;
    bootRetryTimer = setTimeout(() => {
      bootRetryTimer = 0;
      if (isLoginVisible() || !offlineBootPending) return;
      if (document.hidden) return;
      boot();
    }, delay);
  }
  function isIOSSuspendEligible() {
    return typeof isIOSWebKit === "function" && isIOSWebKit() && isStandaloneMode();
  }
  function suspendBgSharedStreams() {
    if (sseWatchdogTimer) { clearInterval(sseWatchdogTimer); sseWatchdogTimer = 0; }
    if (liveEvRetryTimer) { clearTimeout(liveEvRetryTimer); liveEvRetryTimer = 0; }
    if (liveEvOfflineTimer) { clearTimeout(liveEvOfflineTimer); liveEvOfflineTimer = 0; }
    try { liveEv?.suspend?.(); } catch {}
    for (const [, r] of remote) {
      if (r.goneTimer) { clearTimeout(r.goneTimer); r.goneTimer = 0; }
      if (r.retryTimer) { clearTimeout(r.retryTimer); r.retryTimer = 0; }
      try { r.es?.suspend?.(); } catch {}
    }
  }
  function resumeBgSharedStreams() {
    if (document.hidden) return false;
    let resumedMain = false;
    if (liveEv?.isSuspended) {
      resumedMain = true;
      lastSSEActivityAt = Date.now();
      try { liveEv.resume(); } catch {}
    }
    for (const [, r] of remote) {
      if (r.es?.isSuspended) {
        try { r.es.resume(); } catch {}
      }
    }
    return resumedMain;
  }
  function cancelBgAuxStreamRelease() {
    if (bgAuxReleaseTimer) { clearTimeout(bgAuxReleaseTimer); bgAuxReleaseTimer = 0; }
  }
  function scheduleBgAuxStreamRelease() {
    cancelBgAuxStreamRelease();
    if (isLoginVisible() || cachePreAuth) return;
    bgAuxReleaseTimer = setTimeout(() => {
      bgAuxReleaseTimer = 0;
      if (!document.hidden || isLoginVisible() || !booted || cachePreAuth) return;
      // Release view-scoped aux SSE streams in long-hidden tabs so multiple
      // background tabs never hold extra HTTP/1.1 connections. Their rendered
      // DOM stays intact and reconnectActiveAuxStreams() restores them on return.
      try { closeStream(); } catch {}
      try { closeWorkerDrawerStream(); } catch {}
      try { if (typeof closeExt === "function") closeExt(); } catch {}
      if (isIOSSuspendEligible()) suspendBgSharedStreams();
    }, AUX_STREAM_BG_RELEASE_MS);
  }
  function teardownLiveStreams() {
    cancelBgAuxStreamRelease();
    pendingSseResync = false;
    if (sseWatchdogTimer) { clearInterval(sseWatchdogTimer); sseWatchdogTimer = 0; }
    if (liveEvRetryTimer) { clearTimeout(liveEvRetryTimer); liveEvRetryTimer = 0; }
    if (liveEvOfflineTimer) { clearTimeout(liveEvOfflineTimer); liveEvOfflineTimer = 0; }
    liveEvRetryAttempt = 0;
    if (liveEv) { try { liveEv.close(); } catch {} liveEv = null; }
    try { closeAllRemoteHubs(); } catch {}
    try { closeStream(); } catch {}
    try { closeWorkerDrawerStream(); } catch {}
    try { if (typeof closeExt === "function") closeExt(); } catch {}
  }
  function reconnectActiveAuxStreams(forceRecycle = false) {
    if (isLoginVisible() || !booted || cachePreAuth) return;
    try {
      if (view === "pane" && current && $("#gone")?.hidden) {
        const sClosed = !stream || stream.readyState === esClosedState();
        if (sClosed || forceRecycle) {
          closeStream();
          openStream();
        }
      }
    } catch {}
    try {
      if (drawerShell().hasLiveWorkerPane() && !$("#worker-drawer")?.hidden) {
        const wClosed = !wdStream || wdStream.readyState === esClosedState();
        if (wClosed || forceRecycle) {
          openWorkerDrawerStream({ preserve: true, _isReconnect: true });
        }
      }
    } catch {}
    try {
      if (typeof reconnectExtStream === "function") reconnectExtStream(forceRecycle);
    } catch {}
  }
  const LOGIN_SELF_HEAL_DELAYS = [800, 1600, 3200];
  let loginSelfHealTimer = 0;
  let loginSelfHealAttempt = 0;
  let loginSelfHealInFlight = false;
  let loginSelfHealGen = 0;
  let lastLoginFocusHealAt = 0;
  const canSelfHealFromLogin = () => !window.__collieDemo && isLoginVisible() && !document.hidden && !$("#login-token")?.value && !$("#login-form button[type='submit']")?.disabled;
  function cancelLoginSelfHeal() {
    loginSelfHealGen++;
    if (loginSelfHealTimer) { clearTimeout(loginSelfHealTimer); loginSelfHealTimer = 0; }
    loginSelfHealAttempt = 0;
    loginSelfHealInFlight = false;
  }
  async function probeLoginSessionState() {
    const t = timeoutSignal(5000);
    try {
      const res = await fetch("/api/session", { credentials: "same-origin", cache: "no-store", redirect: "manual", signal: t.signal });
      const body = await readJSONResp(res);
      if (res.ok) {
        if (body.ok && body.data?.ok === true) {
          clearGatewayAuthReloadCooldown();
          return "ok";
        }
        return "transient";
      }
      if (isLocalAuth401(res)) {
        if (authBackup.get() || isPageLoopback()) return await restoreSessionState();
        return "revoked";
      }
      if (isLocalAuth403(res)) return "revoked";
      return "transient";
    } catch {
      return "transient";
    } finally {
      t.clear();
    }
  }
  async function trySelfHealFromLogin(_fromRetry = false) {
    if (!canSelfHealFromLogin() || loginSelfHealInFlight) return;
    if (!_fromRetry) {
      if (loginSelfHealTimer) return;
      loginSelfHealAttempt = 0;
    }
    const gen = ++loginSelfHealGen;
    loginSelfHealInFlight = true;
    let st = "revoked";
    try {
      st = await probeLoginSessionState();
    } finally {
      if (gen === loginSelfHealGen) loginSelfHealInFlight = false;
    }
    if (gen !== loginSelfHealGen || !canSelfHealFromLogin()) return;
    if (st === "ok") {
      cancelLoginSelfHeal();
      boot();
      return;
    }
    if (st === "transient" && loginSelfHealAttempt < LOGIN_SELF_HEAL_DELAYS.length) {
      const delay = LOGIN_SELF_HEAL_DELAYS[loginSelfHealAttempt++];
      loginSelfHealTimer = setTimeout(() => {
        loginSelfHealTimer = 0;
        if (gen !== loginSelfHealGen || !canSelfHealFromLogin()) return;
        trySelfHealFromLogin(true);
      }, delay);
    }
  }
  function isStandaloneMode() {
    try {
      if (window.navigator.standalone === true) return true;
      if (typeof matchMedia !== "function") return false;
      return !!(
        matchMedia("(display-mode: standalone)")?.matches ||
        matchMedia("(display-mode: window-controls-overlay)")?.matches ||
        matchMedia("(display-mode: minimal-ui)")?.matches
      );
    } catch { return false; }
  }
  function syncLoginTip() {
    const tip = $("#login-tip");
    if (tip) tip.hidden = !(isStandaloneMode() || loginPairFailed);
  }
  function showLogin(opts = {}) {
    if (opts.pairFailed) loginPairFailed = true;
    loginSeq++;
    bootInFlight = null;
    offlineBootPending = false;
    cancelSessionAutoRecover();
    cancelBootRetry();
    cancelLoginSelfHeal();
    hideBootOfflineOverlay();
    clearSnapCache();
    resetCachedHydration();
    resetSnapshotReceiver();
    lastQuotaEtag = "";
    quotaPendingEvent = null;
    if (!quotaInited) renderQuotaTriggersLite();
    allWk = { ok: false, p: null, list: null, err: false };
    _allKnownWorkersCache = null;
    if (typeof clearSuperPeersCaches === "function") clearSuperPeersCaches();
    else {
      superPeersCache = null;
      superPeersFetchedAt = 0;
      apiEtags.delete("peers");
    }
    if (typeof syncComposerRefButtons === "function") syncComposerRefButtons();
    if (typeof resetUIPrefsSyncState === "function") resetUIPrefsSyncState();
    if (typeof clearSideHydrating === "function") clearSideHydrating();
    if (typeof clearNotebookColdHydrating === "function") clearNotebookColdHydrating(false);
    if (typeof resetNotebookCacheState === "function") resetNotebookCacheState();
    else apiEtags.delete("notebook");
    liveSuperSynced = false;
    if (msgStateRevealTimer) { clearTimeout(msgStateRevealTimer); msgStateRevealTimer = 0; }
    msgStateFirstQueued.clear();
    msgActionInFlight.clear();
    msgResumeInFlight = false;
    teardownLiveStreams();
    try { clearInterval(extTimer); extTimer = 0; } catch {}
    try { clearInterval(devTimer); devTimer = 0; } catch {}
    try { clearInterval(autoTimer); autoTimer = 0; } catch {}
    $("#app").hidden = true;
    $("#login").hidden = false;
    cancelBootWatchdog();
    syncLoginTip();
    setTimeout(() => $("#login-token")?.focus(), 50);
  }
  function isNativeEscapeRequested() {
    const q = new URLSearchParams(location.search || "");
    if (!q.has("native")) return false;
    const v = String(q.get("native") || "").trim().toLowerCase();
    return v !== "0" && v !== "false" && v !== "no";
  }
  let pendingPeerInvite = "";
  function maybeRedirectToDefaultPlugin(redirectPath) {
    if (location.pathname !== "/" || isNativeEscapeRequested() || pendingPeerInvite) return false;
    const safe = parseSafePluginProxyUrl(redirectPath);
    if (!safe) return false;
    location.replace(safe + (location.search || "") + (location.hash || ""));
    return true;
  }
  async function postAuthJSON(url, payload) {
    const t = timeoutSignal(10000);
    let res;
    try {
      res = await fetch(url, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        credentials: "same-origin",
        redirect: "manual",
        body: JSON.stringify(payload),
        signal: t.signal,
      });
    } catch (err) {
      const e = new Error(err?.name === "TimeoutError" || err?.name === "AbortError"
        ? tx("login.networkTimeout")
        : tx("login.networkError"), { cause: err });
      e.transient = true;
      throw e;
    } finally {
      t.clear();
    }
    const body = await readJSONResp(res);
    return { res, body };
  }
  async function login(token) {
    const tok = String(token || "").trim();
    const prevTok = authBackup.get();
    const { res, body } = await postAuthJSON("/api/login", { token: tok });
    if (res.ok && body.ok) {
      if (prevTok !== tok) clearSnapCache();
      authBackup.set(tok);
      resetSessionRestoreInFlight();
      cancelSessionAutoRecover();
      cancelBootRetry();
      cancelLoginSelfHeal();
      return body.data?.redirect || "";
    }
    if (isCollieLoginRevoked401(res)) {
      const e = new Error(tx("login.badToken", "令牌不对"));
      e.authRevoked = true;
      throw e;
    }
    const e = new Error(tx("login.networkError"));
    e.transient = true;
    throw e;
  }
  // A name the hub shows in its device list, e.g. "iPhone · Safari".
  function deviceName() {
    const ua = navigator.userAgent;
    const dev = /iPhone/.test(ua) ? "iPhone" : /iPad/.test(ua) ? "iPad" : /Android/.test(ua) ? "Android"
      : /Macintosh/.test(ua) ? "Mac" : /Windows/.test(ua) ? "Windows" : /Linux/.test(ua) ? "Linux" : tx("common.device", "设备");
    const br = /EdgA?\//.test(ua) ? "Edge" : /Chrome\//.test(ua) ? "Chrome" : /Firefox\//.test(ua) ? "Firefox" : /Safari\//.test(ua) ? "Safari" : tx("common.browser", "浏览器");
    return `${dev} · ${br}`;
  }
  async function pair(code) {
    const prevTok = authBackup.get();
    const { res, body } = await postAuthJSON("/api/pair", { code, kind: "browser", name: deviceName() });
    const data = body.data;
    if (!res.ok || !body.ok) {
      if (isCollieLoginRevoked401(res)) throw new Error(data.error || tx("login.pairFailed", "配对失败"));
      const e = new Error(tx("login.networkError"));
      e.transient = true;
      throw e;
    }
    if (data.token) {
      if (prevTok !== String(data.token).trim()) clearSnapCache();
      authBackup.set(data.token);
      resetSessionRestoreInFlight();
      cancelSessionAutoRecover();
      cancelBootRetry();
      cancelLoginSelfHeal();
      store.set("nudge.phonePaired", true);
    }
    return data?.redirect || "";
  }
  $("#login-token")?.addEventListener("input", () => {
    cancelLoginSelfHeal();
    $("#login-token").removeAttribute("aria-invalid");
    if ($("#login-error").textContent) $("#login-error").textContent = "";
  });
  $("#login-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    cancelLoginSelfHeal();
    const input = $("#login-token");
    const btn = $("#login-form button[type='submit']");
    $("#login-error").textContent = "";
    input.removeAttribute("aria-invalid");
    const v = input.value.trim();
    const isPair = /^[A-Z2-7]{8}$/i.test(v);
    if (btn) btn.disabled = true;
    try {
      const redir = isPair ? await pair(v) : await login(v);
      loginPairFailed = false;
      input.value = "";
      if (maybeRedirectToDefaultPlugin(redir)) return;
      await boot();
    } catch (err) {
      if (isPair && !err?.transient) {
        loginPairFailed = true;
        syncLoginTip();
      }
      input.setAttribute("aria-invalid", "true");
      $("#login-error").textContent = err?.transient
        ? err.message
        : (isPair ? err.message : tx("login.badToken", "令牌不对"));
      input.focus();
    } finally {
      if (btn) btn.disabled = false;
    }
  });
  async function doLogout() {
    if (!confirm(tx("login.logoutConfirm"))) return;
    clearSnapCache();
    authBackup.clear();
    resetSessionRestoreInFlight();
    try { await fetch("/api/logout", { method: "POST", credentials: "same-origin" }); } catch {}
    location.reload();
  }

  // ───────────────────────────── live state
  let state = { ok: false, agents: [], shells: [] };
  let localState = state;     // this hub's own; state adds the other hubs'
  function tagState(s, h, online) {
    const k = h.key;
    const fix = (a) => ({ ...a, hub: k, pane_id: tagged(a.pane_id, k), machine: tagged(a.machine, k),
      workspace_id: a.workspace_id ? tagged(a.workspace_id, k) : a.workspace_id,
      // Each hub has its own Collie; only this hub's is "Collie" here.
      ...(a.name === ROUTER ? { name: "Collie · " + h.name, topic: "Collie · " + h.name } : {}) });
    const ms = s.machines && s.machines.length ? s.machines : [{ id: "", name: h.name, local: true, online: s.ok !== false }];
    // Prefer custom machine alias over raw hostname.
    const dispOf = (m) => String(m?.alias || "").trim() || m?.name || "";
    return {
      agents: (s.agents || []).map(fix), shells: (s.shells || []).map(fix),
      machines: ms.map((m) => ({ ...m, hub: k, id: tagged(m.id, k), local: false,
        name: m.local ? h.name : h.name + " · " + dispOf(m),
        online: online && (m.local ? s.ok !== false : m.online) })),
    };
  }
  function mergedState() {
    const parts = [...remote.values()].map((r) => r.state).filter(Boolean);
    if (!parts.length) return localState;
    return { ...localState,
      agents: [...(localState.agents || []), ...parts.flatMap((p) => p.agents)],
      shells: [...(localState.shells || []), ...parts.flatMap((p) => p.shells)],
      machines: [...(localState.machines && localState.machines.length ? localState.machines : [{ id: "", name: tx("common.localMachine", "本机"), local: true, online: localState.ok }]),
        ...parts.flatMap((p) => p.machines)] };
  }
  function receiveStateSnapshot(rawState, opts = {}) {
    if (!rawState || typeof rawState !== "object" || rawState._notModified) return false;
    const isSSE = opts.source === "sse";
    const ticket = !isSSE ? (opts.ticket || getSnapshotRestTicket("state", rawState)) : null;
    if (isSSE) {
      if (opts.sseConnId && opts.sseConnId !== snapshotActiveSseConnId) return false;
      if (typeof opts.loginSeq === "number" && opts.loginSeq !== loginSeq) return false;
    } else if (ticket) {
      if (!isSnapshotRestTicketFresh("state", ticket)) return false;
    }
    const hydrating = !!opts.hydrating || (!isSSE && !ticket && hydratedFromCache && !liveSuperSynced);
    localState = rawState;
    syncReadCursorFromServer(localState?.last_read_entry_id, sup.entries);
    const next = mergedState();
    state = next;
    commitSnapshotChannel("state", {
      source: isSSE ? "sse" : (ticket ? "rest" : "direct"),
      ticket,
      etag: isSSE ? opts.etag : (ticket ? ticket.etag : opts.etag),
      hydrating,
    });
    if (opts.notify) notifyTransitions(next);
    if (opts.cacheWrite) scheduleSnapCacheWrite();
    if (opts.render) {
      scheduleLiveUpdates(LIVE_SIDE | LIVE_UPDATE_ENTRY | (view === "pane" ? LIVE_HEAD : 0) | (view === "collie" ? LIVE_SUPER : 0));
    }
    return true;
  }
  function setLocalState(next, opts = {}) {
    return receiveStateSnapshot(next, opts);
  }
  function remoteChanged() {
    const m = mergedState();
    notifyTransitions(m);
    state = m;
    renderSide();
    if (view === "pane") renderHead();
    if (drawerShell().isWorkerOpen()) syncWorkerDrawerMeta();
  }
  function closeRemoteHub(r) {
    if (!r) return;
    if (r.goneTimer) { clearTimeout(r.goneTimer); r.goneTimer = 0; }
    if (r.retryTimer) { clearTimeout(r.retryTimer); r.retryTimer = 0; }
    if (r.resyncTimer) { clearTimeout(r.resyncTimer); r.resyncTimer = 0; }
    r.resyncInFlight = false;
    if (r.es) { try { r.es.close(); } catch {} r.es = null; }
  }
  function closeAllRemoteHubs() {
    for (const [, r] of remote) closeRemoteHub(r);
  }
  function connectHub(h) {
    let r = remote.get(h.key);
    if (!r) { r = { state: tagState({}, h, false), etag: "" }; remote.set(h.key, r); }
    else if (r.url && r.url !== h.url) { r.online = false; r.etag = ""; r.raw = null; }
    closeRemoteHub(r);
    if (location?.protocol === "https:" && /^http:\/\//i.test(String(h?.url || "").trim())) { r.online = false; r.etag = ""; return; }
    const es = r.es = createSharedEventSource({
      channelKey: "remote:" + h.key,
      eventTypes: ["ping", "state", "resync"],
      buildUrl: () => esURL("/api/events", h),
      getEtags: () => ({ state: r.online ? (r.etag || "") : "" }),
    });
    es.addEventListener("state", (e) => {
      if (r.es !== es) return;
      if (r.goneTimer) { clearTimeout(r.goneTimer); r.goneTimer = 0; }
      let parsed;
      try { parsed = JSON.parse(e.data); } catch { return; }
      r.raw = parsed;
      r.online = true;
      r.etag = e.lastEventId ? String(e.lastEventId) : sseDataTag(e.data);
      r.state = tagState(r.raw, h, true);
      remoteChanged();
    });
    es.addEventListener("resync", (e) => {
      if (r.es !== es) return;
      if (r.goneTimer) { clearTimeout(r.goneTimer); r.goneTimer = 0; }
      let info = null;
      try { info = JSON.parse(e.data || "{}"); } catch {}
      if (info?.event && info.event !== "state") return;
      const wantEtag = String(info?.etag || e.lastEventId || "");
      if (r.online && wantEtag && r.etag === wantEtag) return;
      if (document.hidden || isLoginVisible()) return;
      const runRemoteResync = async () => {
        if (r.es !== es || r.resyncInFlight || isLoginVisible() || document.hidden) return;
        r.resyncInFlight = true;
        r.resyncLastAt = Date.now();
        try {
          const next = await api("/api/state", { hub: h, timeout: 12000 });
          if (r.es !== es || !next || next._notModified) return;
          r.raw = next;
          r.online = true;
          if (wantEtag) r.etag = wantEtag;
          r.state = tagState(r.raw, h, true);
          remoteChanged();
        } catch {
          // Keep SSE connection alive; do not trigger reconnect storm.
        } finally {
          r.resyncInFlight = false;
        }
      };
      const wait = Math.max(0, 1000 - (Date.now() - (r.resyncLastAt || 0)));
      if (wait > 0) {
        if (!r.resyncTimer) {
          r.resyncTimer = setTimeout(() => { r.resyncTimer = 0; void runRemoteResync(); }, wait);
        }
        return;
      }
      void runRemoteResync();
    });
    es.onerror = () => {
      if (r.es !== es) return;
      // A blip reconnects by itself; only a hub that stays away goes grey.
      if (r.goneTimer) clearTimeout(r.goneTimer);
      r.goneTimer = setTimeout(() => {
        r.goneTimer = 0;
        if (r.es !== es) return;
        r.online = false;
        r.etag = "";
        r.state = tagState({ ...(r.raw || {}), agents: [], shells: [] }, h, false);
        remoteChanged();
      }, 8000);
      if (es.readyState === esClosedState() && r.es === es && !r.retryTimer) {
        r.retryTimer = setTimeout(() => {
          r.retryTimer = 0;
          if (r.es !== es || isLoginVisible() || document.hidden) return;
          if (es._isShared) es.forceReconnect(es.isLeader);
          else connectHub(h);
        }, es.isSharedFollower ? 5300 : 5000);
      }
    };
    if (document.hidden && isIOSSuspendEligible()) {
      if (liveEv?.isSuspended) es.suspend();
      else if (!bgAuxReleaseTimer) scheduleBgAuxStreamRelease();
    }
  }
  async function loadHubs() {
    try { hubs = (await api("/api/hubs")).hubs || []; } catch { return; }
    if (isLoginVisible()) return;
    for (const [k, r] of remote) if (!hubs.some((h) => h.key === k)) { closeRemoteHub(r); remote.delete(k); }
    for (const h of hubs) if (!remote.get(h.key)?.es || remote.get(h.key).url !== h.url) { connectHub(h); remote.get(h.key).url = h.url; }
    state = mergedState();
    renderSide();
  }
  let sup = { router: { status: "asleep" }, entries: [], workers: [], queued: 0, msg_states: {} };
  const MSG_QUEUED_REVEAL_MS = 2000;
  const msgStateFirstQueued = new Map();
  const msgActionInFlight = new Set();
  let msgStateRevealTimer = 0;
  let msgResumeInFlight = false;
  let lastMsgNearBottom = true;
  function msgStatesFingerprint(ms = sup.msg_states) {
    if (!ms || typeof ms !== "object") return "0";
    const keys = Object.keys(ms);
    if (!keys.length) return "0";
    keys.sort();
    const parts = [];
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      const v = ms[k];
      if (!v) continue;
      parts.push(`${k}:${v.state || ""}:${v.reason || ""}:${v.since || ""}`);
    }
    return parts.join(",");
  }
  function hasAnyProcessingMsgState() {
    const ms = sup.msg_states;
    if (!ms || typeof ms !== "object") return false;
    for (const st of Object.values(ms)) {
      if (st && st.state === "processing") return true;
    }
    return false;
  }
  function queuedEntryElapsedMs(entryId, rawState, now = Date.now()) {
    const tracked = msgStateFirstQueued.get(entryId);
    if (typeof tracked === "number") return Math.max(0, now - tracked);
    if (rawState?.since) {
      const parsed = Date.parse(rawState.since);
      if (Number.isFinite(parsed) && parsed > 0) return Math.max(0, now - parsed);
    }
    return 0;
  }
  function syncMsgStateTracking(nextSup, hadSyncedBefore = false) {
    if (msgStateRevealTimer) { clearTimeout(msgStateRevealTimer); msgStateRevealTimer = 0; }
    const ms = nextSup?.msg_states && typeof nextSup.msg_states === "object" ? nextSup.msg_states : {};
    const now = Date.now();
    const activeQueued = new Set();
    let soonestDelay = Infinity;
    for (const [id, st] of Object.entries(ms)) {
      if (!id || !st || st.state !== "queued") continue;
      activeQueued.add(id);
      if (!msgStateFirstQueued.has(id)) {
        let firstAt = now;
        if (!hadSyncedBefore && st.since) {
          const parsed = Date.parse(st.since);
          if (Number.isFinite(parsed) && parsed > 0 && (now - parsed) >= MSG_QUEUED_REVEAL_MS) {
            firstAt = parsed;
          }
        }
        msgStateFirstQueued.set(id, firstAt);
      }
      if (!st.reason) {
        const elapsed = now - msgStateFirstQueued.get(id);
        if (elapsed < MSG_QUEUED_REVEAL_MS) {
          const rem = Math.max(40, MSG_QUEUED_REVEAL_MS - elapsed + 20);
          if (rem < soonestDelay) soonestDelay = rem;
        }
      }
    }
    for (const id of [...msgStateFirstQueued.keys()]) {
      if (!activeQueued.has(id)) msgStateFirstQueued.delete(id);
    }
    if (soonestDelay < Infinity) {
      msgStateRevealTimer = setTimeout(() => {
        msgStateRevealTimer = 0;
        syncMsgStateTracking(sup, true);
        if (view === "collie") renderSuper({ busyTimer: true });
        else if (typeof syncTopicStageUI === "function") syncTopicStageUI();
      }, soonestDelay);
    }
  }
  let prevStatus = new Map();
  let prevAskVisible = new Map();
  let prevNotifyKind = new Map();
  let prevWorkerPanes = new Set();
  function isAgentAskVisible(a) {
    return !!(a && a.status === "blocked" && !a.ask_silenced);
  }
  let view = null;     // "collie" | "auto" | "pane" | null
  let current = null;  // pane id when view === "pane"

  let superComposing = false;
  let collieScrolling = false;
  let collieTouchActive = false;
  let collieTouchMomentum = false;
  let pendingOlderCommit = null;
  let pendingOlderRetryTimer = 0;
  let olderCommitChainLatch = false;
  let olderCommitTop = 0;
  let olderRecheckRAF = 0;
  let onCollieUserScrollSettled = () => {};
  let collieScrollEndTimer = 0;
  let collieScrollCapTimer = 0;
  let deferredScrollMask = 0;
  let vvTransitioning = false;
  let deferredViewportMask = 0;
  let kbFlipRAF = 0, kbFlipTimer = 0, kbFlipEls = [], kbFlipPrimary = null, kbFlipOnEnd = null;
  let kbFlipDir = 0, kbFlipFocusedEl = null;
  let kbFlipScroller = null, kbFlipScrollerStartY = 0, kbFlipScrollerTargetY = 0, kbFlipScrollerCurY = 0, kbFlipScrollerPinTop = -1, kbFlipScrollerMargin = false;
  let kbFlipBars = [], kbFlipBarStartY = 0, kbFlipBarCurY = 0;
  let rootVHSyncPending = false;
  function isKbFlipActive() {
    return !!(kbFlipEls.length || kbFlipScroller);
  }
  let deferredSheetMask = 0;
  let sheetAnimCapTimer = 0;
  let liveUpdateMask = 0;
  let liveUpdateRAF = 0;
  const LIVE_COMPOSE_FALLBACK_MS = 1200;
  let liveComposeTimer = 0;
  const LIVE_SIDE = 1, LIVE_PENDING_BARS = 2, LIVE_SUPER = 4, LIVE_UPDATE_ENTRY = 8, LIVE_HEAD = 16;
  function isAnyMobileSheetAnimating() {
    for (const id of ["#worker-drawer", "#file-view"]) {
      const el = $(id);
      if (el && (el.classList?.contains("is-sheet-opening") || el.classList?.contains("is-sheet-prep") || el.classList?.contains("is-sheet-closing") || el.classList?.contains("is-drag-dismissing") || (el._slideSettleAt && el._slideSettleAt > performance.now() + 16))) {
        return true;
      }
    }
    return false;
  }
  function flushDeferredSheetUpdates() {
    if (sheetAnimCapTimer) { clearTimeout(sheetAnimCapTimer); sheetAnimCapTimer = 0; }
    if (deferredSheetMask) {
      const pending = deferredSheetMask;
      deferredSheetMask = 0;
      scheduleLiveUpdates(pending);
    }
  }
  let _lastAnimBg = null, _lastAnimIdle = null, _lastComposerFocus = null;
  var sideDirtyWhileClosed = false;
  function isMobileDrawerClosed() {
    if (!narrow() || !document.body?.classList?.contains?.("show-main")) return false;
    if (typeof mobDrawerOpen !== "undefined" && mobDrawerOpen) return false;
    const appEl = $("#app");
    return !(appEl?.classList?.contains?.("mob-drawer-open") || appEl?.classList?.contains?.("mob-drawer-closing"));
  }
  function isSidePanelHidden() {
    if (isMobileDrawerClosed()) return true;
    const appEl = $(".app");
    return !!appEl?.classList?.contains?.("side-collapsed")
      && !appEl?.classList?.contains?.("side-open")
      && !appEl?.classList?.contains?.("side-overlay-open");
  }
  function syncComposerFocusClass(focused) {
    const root = document.documentElement;
    if (!root?.classList) return;
    const vc = $("#v-collie");
    const next = !!focused && view === "collie" && !document.hidden && !vc?.hidden && !vc?.classList?.contains?.("is-parked");
    if (next === _lastComposerFocus) return;
    _lastComposerFocus = next;
    root.classList.toggle("is-composer-focus", next);
  }
  function hasActiveWork() {
    const rs = sup.router?.status;
    if (rs === "working" || rs === "starting" || rs === "waiting" || rs === "dreaming") return true;
    if (sup.router?.queued_chat && !sup.paused) return true;
    if (hasAnyProcessingMsgState()) return true;
    if ((pendingSays?.length || 0) > 0 || (typeof hasLocalPendingSend === "function" && hasLocalPendingSend())) return true;
    for (const w of sup.workers || []) {
      if (w && !w.ended && workerBusy(w)) return true;
    }
    for (const a of state.agents || []) {
      const st = effectiveAgentStatus(a);
      if (st === "working" || st === "starting" || st === "waiting") return true;
    }
    return false;
  }
  function syncAnimPowerState() {
    const root = document.documentElement;
    if (!root?.classList) return;
    const bg = !!document.hidden;
    const idle = !hasActiveWork();
    if (bg !== _lastAnimBg) {
      _lastAnimBg = bg;
      root.classList.toggle("is-bg", bg);
    }
    if (idle !== _lastAnimIdle) {
      _lastAnimIdle = idle;
      root.classList.toggle("is-idle", idle);
    }
    syncComposerFocusClass(!bg && document.activeElement === $("#super-input"));
  }
  function clearPendingOlderRetry() {
    if (pendingOlderRetryTimer) { clearTimeout(pendingOlderRetryTimer); pendingOlderRetryTimer = 0; }
  }
  function cancelOlderRecheckRAF() {
    if (olderRecheckRAF && typeof cancelAnimationFrame === "function") cancelAnimationFrame(olderRecheckRAF);
    olderRecheckRAF = 0;
  }
  function schedulePendingOlderRetry(delayMs = 80) {
    clearPendingOlderRetry();
    pendingOlderRetryTimer = setTimeout(() => {
      pendingOlderRetryTimer = 0;
      if (view !== "collie" || !pendingOlderCommit) return;
      if (collieTouchActive || collieScrolling) return;
      const sc = typeof viewScroller === "function" ? viewScroller("collie") : ($("#super-thread")?.parentElement || null);
      if (sc && sc.scrollTop < 0) {
        schedulePendingOlderRetry(80);
        return;
      }
      if (typeof flushPendingOlderBatch === "function") flushPendingOlderBatch();
    }, delayMs);
  }
  function endCollieUserScroll(dropDeferred = false) {
    if (collieScrollEndTimer) { clearTimeout(collieScrollEndTimer); collieScrollEndTimer = 0; }
    if (collieScrollCapTimer) { clearTimeout(collieScrollCapTimer); collieScrollCapTimer = 0; }
    collieScrolling = false;
    const sc = typeof viewScroller === "function" ? viewScroller("collie") : ($("#super-thread")?.parentElement || null);
    if (dropDeferred) {
      collieTouchMomentum = false;
      clearPendingOlderRetry();
      cancelOlderRecheckRAF();
      cancelTopicReadSync();
      deferredScrollMask = 0;
      pendingOlderCommit = null;
      olderCommitChainLatch = false;
      return;
    }
    if (!sc || sc.scrollTop >= 0) collieTouchMomentum = false;
    if (sc && view === "collie") {
      const curNear = isCollieNearBottom(sc);
      if (curNear !== lastMsgNearBottom) {
        lastMsgNearBottom = curNear;
        if (hasAnyProcessingMsgState()) deferredScrollMask |= LIVE_SUPER;
      }
    }
    if (typeof onCollieUserScrollSettled === "function") onCollieUserScrollSettled();
    flushDeferredTopicReadSync();
    if (!collieTouchActive && pendingOlderCommit && typeof flushPendingOlderBatch === "function") {
      if (sc && sc.scrollTop < 0) {
        schedulePendingOlderRetry(80);
      } else {
        flushPendingOlderBatch();
      }
    }
    if (deferredScrollMask) {
      const pending = deferredScrollMask;
      deferredScrollMask = 0;
      scheduleLiveUpdates(pending);
    }
  }
  function noteCollieUserScroll(sc, opts = null) {
    if (view !== "collie" || !sc) return false;
    if (!opts?.checkedProg && collieScroll().consumeProgrammatic(sc)) return false;
    const nearB = isCollieNearBottom(sc);
    if (hydratedFromCache && !liveSuperSynced) {
      if (!nearB || collieUserGestureSinceHydrate) {
        userScrolledSinceCacheHydrate = true;
      } else {
        return false;
      }
    }
    collieScroll().clearRestore();
    cancelInitialAnchor();
    if (nearB) {
      olderCommitChainLatch = false;
      if (!lastMsgNearBottom) {
        lastMsgNearBottom = true;
        if (hasAnyProcessingMsgState()) scheduleLiveUpdates(LIVE_SUPER);
      }
      if (collieScrolling) endCollieUserScroll(false);
      return true;
    }
    if (lastMsgNearBottom) {
      lastMsgNearBottom = false;
      if (hasAnyProcessingMsgState()) deferredScrollMask |= LIVE_SUPER;
    }
    collieScrolling = true;
    if (collieScrollEndTimer) clearTimeout(collieScrollEndTimer);
    collieScrollEndTimer = setTimeout(() => {
      collieScrollEndTimer = 0;
      endCollieUserScroll(false);
    }, 150);
    return true;
  }
  function flushLiveUpdates() {
    liveUpdateRAF = 0;
    if (liveComposeTimer) { clearTimeout(liveComposeTimer); liveComposeTimer = 0; }
    const mask = liveUpdateMask;
    liveUpdateMask = 0;
    if (!mask) return;
    // Read-heavy Collie timeline update runs before sidebar DOM writes so
    // renderSuper() measures a clean layout tree instead of triggering a forced
    // full-document style recalc after renderSide().
    if ((mask & LIVE_SUPER) && view === "collie") renderSuper();
    if (mask & LIVE_SIDE) {
      if (isMobileDrawerClosed()) {
        sideDirtyWhileClosed = true;
        if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar();
      } else {
        renderSide();
      }
    }
    if (mask & LIVE_PENDING_BARS) renderRouterPendingBars();
    if (mask & LIVE_UPDATE_ENTRY) renderUpdateEntry();
    if ((mask & LIVE_HEAD) && view === "pane") renderHead();
    if ((mask & LIVE_HEAD || mask & LIVE_SIDE || mask & LIVE_SUPER) && drawerShell().isWorkerOpen()) syncWorkerDrawerMeta();
  }
  function flushDeferredSmoothScrollUpdates() {
    if (collieScrolling || collieTouchActive || view !== "collie") return;
    if (typeof collieScroll === "function" && collieScroll().smoothScrolling) return;
    if (typeof scheduleScrollParkedUnpark === "function") scheduleScrollParkedUnpark();
    if (!deferredScrollMask) return;
    if (collieScrollCapTimer) { clearTimeout(collieScrollCapTimer); collieScrollCapTimer = 0; }
    const pending = deferredScrollMask;
    deferredScrollMask = 0;
    scheduleLiveUpdates(pending);
  }
  function scheduleLiveUpdates(mask) {
    if (!mask && liveUpdateMask) {
      mask = liveUpdateMask;
      liveUpdateMask = 0;
    }
    const deferSmooth = typeof collieScroll === "function" && collieScroll().smoothScrolling;
    if ((collieScrolling || deferSmooth) && view === "collie" && !superComposing && !document.hidden && typeof requestAnimationFrame === "function") {
      const deferBits = LIVE_SUPER | (narrow() ? LIVE_SIDE : 0);
      const toDefer = mask & deferBits;
      if (toDefer) {
        deferredScrollMask |= toDefer;
        mask &= ~deferBits;
        if (!collieScrollCapTimer) {
          collieScrollCapTimer = setTimeout(() => {
            collieScrollCapTimer = 0;
            if (!deferredScrollMask || view !== "collie") return;
            if (collieTouchActive) {
              // Never force-flush LIVE_SUPER mid-finger-drag; touchend/endCollieUserScroll flushes cleanly.
              const nonSuper = deferredScrollMask & ~LIVE_SUPER;
              if (nonSuper) {
                deferredScrollMask &= LIVE_SUPER;
                const wasScrolling = collieScrolling;
                collieScrolling = false;
                scheduleLiveUpdates(nonSuper);
                collieScrolling = wasScrolling;
              }
              return;
            }
            const pending = deferredScrollMask;
            deferredScrollMask = 0;
            const wasScrolling = collieScrolling;
            collieScrolling = false;
            liveUpdateMask |= pending;
            flushLiveUpdates();
            collieScrolling = wasScrolling;
          }, 600);
        }
      }
      if (!mask) return;
    }
    if ((vvTransitioning || isKbFlipActive()) && view === "collie" && !superComposing && !document.hidden && typeof requestAnimationFrame === "function") {
      const deferBits = LIVE_SUPER | (narrow() ? LIVE_SIDE : 0);
      const toDefer = mask & deferBits;
      if (toDefer) {
        deferredViewportMask |= toDefer;
        mask &= ~deferBits;
      }
      if (!mask) return;
    }
    if (!superComposing && !document.hidden && typeof requestAnimationFrame === "function" && isAnyMobileSheetAnimating()) {
      const deferBits = LIVE_SUPER | LIVE_SIDE | LIVE_PENDING_BARS | LIVE_HEAD;
      const toDefer = mask & deferBits;
      if (toDefer) {
        deferredSheetMask |= toDefer;
        mask &= ~deferBits;
        if (!sheetAnimCapTimer) {
          sheetAnimCapTimer = setTimeout(() => {
            sheetAnimCapTimer = 0;
            if (!isAnyMobileSheetAnimating()) flushDeferredSheetUpdates();
            else if (deferredSheetMask) {
              const pending = deferredSheetMask;
              deferredSheetMask = 0;
              liveUpdateMask |= pending;
              flushLiveUpdates();
            }
          }, 380);
        }
      }
      if (!mask) return;
    }
    liveUpdateMask |= mask;
    if (superComposing) {
      if (!liveComposeTimer) {
        liveComposeTimer = setTimeout(() => {
          liveComposeTimer = 0;
          if (liveUpdateMask) flushLiveUpdates();
        }, LIVE_COMPOSE_FALLBACK_MS);
      }
      return;
    }
    if (document.hidden || typeof requestAnimationFrame !== "function") {
      flushLiveUpdates();
      return;
    }
    if (!liveUpdateRAF) {
      let ranSync = false;
      const id = requestAnimationFrame(() => {
        ranSync = true;
        flushLiveUpdates();
      });
      if (!ranSync) liveUpdateRAF = id;
    }
  }
  function bindCompositionGuard(el) {
    if (!el || el._compGuardBound) return;
    el._compGuardBound = true;
    const onStart = () => { superComposing = true; };
    const onUpdate = () => {
      if (!superComposing || !liveComposeTimer) return;
      clearTimeout(liveComposeTimer);
      liveComposeTimer = setTimeout(() => {
        liveComposeTimer = 0;
        if (liveUpdateMask) flushLiveUpdates();
      }, LIVE_COMPOSE_FALLBACK_MS);
    };
    const onEnd = () => {
      if (!superComposing) return;
      superComposing = false;
      if (liveComposeTimer) { clearTimeout(liveComposeTimer); liveComposeTimer = 0; }
      if (liveUpdateMask) scheduleLiveUpdates(0);
    };
    el.addEventListener("compositionstart", onStart);
    el.addEventListener("compositionupdate", onUpdate);
    el.addEventListener("compositionend", onEnd);
    el.addEventListener("blur", onEnd);
  }
  function bindComposerFocusGuard(el) {
    if (!el || el._composerFocusBound) return;
    el._composerFocusBound = true;
    el.addEventListener("focus", () => syncComposerFocusClass(true));
    el.addEventListener("blur", () => syncComposerFocusClass(false));
    if (document.activeElement === el) syncComposerFocusClass(true);
  }
  function resetCompositionGuard() {
    if (!superComposing) return;
    superComposing = false;
    if (liveComposeTimer) { clearTimeout(liveComposeTimer); liveComposeTimer = 0; }
    if (liveUpdateMask) scheduleLiveUpdates(0);
  }
  bindCompositionGuard($("#super-input"));
  bindComposerFocusGuard($("#super-input"));

