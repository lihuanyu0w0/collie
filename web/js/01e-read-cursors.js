  const AT_BOTTOM_PX = 36;
  const UNREAD_BOTTOM_VIS_PAD = 8;
  const UNREAD_SCROLL_BOTTOM_PAD = 2;
  const CHAT_READ_KEY = "chatReadEntryId";
  const UNREAD_TOP_PAD = 14;
  function collieUnreadTopPad(sc) {
    if (!sc || typeof getComputedStyle !== "function") return UNREAD_TOP_PAD;
    const sp = parseFloat(getComputedStyle(sc)?.scrollPaddingTop || "");
    return Number.isFinite(sp) && sp > UNREAD_TOP_PAD ? Math.round(sp) : UNREAD_TOP_PAD;
  }
  const UNREAD_DOCK_MIN = 2;
  const CHAT_READ_DEBOUNCE_MS = 450;
  const USER_ACTIVE_WINDOW_MS = 45000;
  let readCursorId = "";
  let serverReadCursorId = "";
  let sessionUnreadMarkerId = "";
  let skippedUnreadReturn = null; // { anchorId, anchorOffset, unreadFirstId, fromAnchorWin, returning: false }
  let jumpReturnOrigin = null; // { entryId, scrollTop, fromBottom, fromAnchorWin, dir: "down"|"up", returning: false }
  let unreadAnchorApplied = false;
  let pendingUnreadAnchorOnVisible = false;
  let readSyncTimer = 0;
  let pendingReadSyncId = "";
  let pendingReadDeferCursor = false;
  let pendingReadAllowVisibleTail = false;
  let pendingReadTL = false;
  let scrollReadTimer = 0;
  let lastUserActiveAt = 0;
  function isWindowUnfocused() {
    return typeof document.hasFocus === "function" && !document.hasFocus();
  }
  function noteUserActive(now = Date.now()) {
    if (document.hidden || isWindowUnfocused()) return;
    lastUserActiveAt = now;
  }
  function clearUserActive() {
    lastUserActiveAt = 0;
  }
  function isUserRecentlyActive(now = Date.now()) {
    if (document.hidden || isWindowUnfocused()) return false;
    return lastUserActiveAt > 0 && (now - lastUserActiveAt) <= USER_ACTIVE_WINDOW_MS;
  }
  function clearUpdateReloadPassiveReadPause() {
    updateReloadPassiveReadPaused = false;
    if (typeof _unbindUpdateReloadInteract === "function") {
      const fn = _unbindUpdateReloadInteract;
      _unbindUpdateReloadInteract = null;
      fn();
    }
  }
  function consumeUpdateReloadState() {
    let reloaded = false;
    let savedMarker = "";
    try {
      if (typeof sessionStorage !== "undefined") {
        reloaded = sessionStorage.getItem(RELOADED_FOR_UPDATE_KEY) === "1";
        savedMarker = String(sessionStorage.getItem(RELOADED_UNREAD_MARKER_KEY) || "").trim();
        if (reloaded || savedMarker) {
          sessionStorage.removeItem(RELOADED_FOR_UPDATE_KEY);
          sessionStorage.removeItem(RELOADED_UNREAD_MARKER_KEY);
        }
      }
    } catch {}
    if (reloaded) {
      updateReloadPassiveReadPaused = true;
      if (savedMarker) {
        preservedUpdateUnreadMarkerId = savedMarker;
        sessionUnreadMarkerId = savedMarker;
      }
    }
  }
  function prepareReloadForUpdate() {
    clearAllTopicDwellTimers();
    if (pendingReadDeferCursor) cancelPendingChatRead();
    try {
      if (typeof sessionStorage !== "undefined") {
        sessionStorage.setItem(RELOADED_FOR_UPDATE_KEY, "1");
        const marker = String(sessionUnreadMarkerId || "").trim();
        if (marker) sessionStorage.setItem(RELOADED_UNREAD_MARKER_KEY, marker);
        else sessionStorage.removeItem(RELOADED_UNREAD_MARKER_KEY);
      }
    } catch {}
  }
  function reloadForUpdate() {
    prepareReloadForUpdate();
    location.reload();
  }
  function resolveInitialUnreadMarker(firstUnreadId, entries = liveChatEntries()) {
    const preserved = preservedUpdateUnreadMarkerId;
    if (!preserved) return firstUnreadId || "";
    const hasPreserved = Array.isArray(entries) && entries.some((e) => e?.id === preserved);
    if (!hasPreserved) return firstUnreadId || "";
    if (!firstUnreadId) return preserved;
    const pN = entryIdNum(preserved), fN = entryIdNum(firstUnreadId);
    if (pN > 0 && fN > 0 && fN < pN) return firstUnreadId;
    return preserved;
  }
  consumeUpdateReloadState();
  if (!document.hidden && !isWindowUnfocused() && !updateReloadPassiveReadPaused) {
    lastUserActiveAt = Date.now();
  }
  const latestEntryNum = (list) => {
    let max = 0;
    for (const e of list || []) {
      const n = entryIdNum(e?.id);
      if (n > max) max = n;
    }
    return max;
  };
  const latestPersistedEntryId = (list = liveChatEntries()) => {
    let bestId = "", bestN = 0;
    for (const e of list || []) {
      const n = entryIdNum(e?.id);
      if (n > bestN) { bestN = n; bestId = e.id; }
    }
    return bestId;
  };
  function syncReadCursorFromServer(rawId, entries = sup.entries, rawCur, rawFl) {
    const srvId = typeof rawId === "string" ? rawId.trim() : "", srvN = entryIdNum(srvId), maxN = latestEntryNum(entries);
    if (srvN > entryIdNum(serverReadCursorId)) serverReadCursorId = srvId;
    let locId = store.get(CHAT_READ_KEY, ""), locN = entryIdNum(locId);
    if (locN > 0 && maxN > 0 && locN > maxN) { locId = ""; locN = 0; store.set(CHAT_READ_KEY, ""); }
    const prevReadN = entryIdNum(readCursorId);
    if (prevReadN > 0 && maxN > 0 && prevReadN > maxN && srvN < prevReadN) readCursorId = "";
    const bestN = Math.max(entryIdNum(readCursorId), entryIdNum(serverReadCursorId), locN);
    if (bestN > 0) {
      const bestId = bestN === entryIdNum(serverReadCursorId) ? serverReadCursorId : bestN === entryIdNum(readCursorId) ? readCursorId : locId;
      if (bestId !== readCursorId) readCursorId = bestId;
      if (entryIdNum(bestId) > locN) store.set(CHAT_READ_KEY, bestId);
    }
    const keepPreservedMarker = !!preservedUpdateUnreadMarkerId && sessionUnreadMarkerId === preservedUpdateUnreadMarkerId
      && (updateReloadPassiveReadPaused || prevReadN === 0 || !liveSuperSynced);
    if (srvN > prevReadN && computeUnreadInfo(entries, readCursorId).count === 0) {
      if (sessionUnreadMarkerId && !keepPreservedMarker && entryIdNum(sessionUnreadMarkerId) <= entryIdNum(readCursorId)) clearUnreadMarker();
      else if (skippedUnreadReturn) skippedUnreadReturn = null;
    }
    if (rawCur !== undefined || rawFl !== undefined) syncTopicReadFromServer(rawCur, rawFl, entries);
  }
  function sendChatReadNow(entryId, keepalive = false, opts = {}) {
    const id = String(entryId || "").trim(), n = entryIdNum(id);
    if (n <= 0) return;
    const ks = Array.isArray(opts.topicKeys) ? opts.topicKeys.filter(Boolean) : [], tl = !!opts.timelineOnly, ag = !!opts.advanceGlobal;
    const needG = (!ks.length || ag || tl) && n > entryIdNum(serverReadCursorId);
    if (!needG && !ks.some((k) => n > entryIdNum(trSrv[k])) && !(!ks.length && !tl && n > entryIdNum(trSrvFl))) return;
    const body = { entry_id: id, ...(ks.length ? { topic_keys: ks } : {}), ...(tl ? { timeline_only: true } : {}), ...(ag ? { advance_global: true } : {}) };
    if (keepalive && typeof fetch === "function") {
      try { fetch("/api/chat/read", { method: "POST", headers: { "Content-Type": "application/json" }, credentials: "same-origin", body: JSON.stringify(body), keepalive: true }).catch(() => {}); } catch {}
      return;
    }
    api("/api/chat/read", { body }).then((r) => {
      const ack = r?.last_read_entry_id || (needG ? id : "");
      if (entryIdNum(ack) > entryIdNum(serverReadCursorId)) serverReadCursorId = ack;
      if (r?.topic_read_floor || r?.topic_read_cursors) syncTopicReadFromServer(r.topic_read_cursors || trSrv, r.topic_read_floor || trSrvFl, sup.entries);
      else if (ks.length) { for (const k of ks) if (n > entryIdNum(trSrv[k])) trSrv[k] = id; }
      else if (!tl && n > entryIdNum(trSrvFl)) trSrvFl = id;
    }).catch(() => {});
  }
  function applyPendingReadCursor(entryId, skipThreadsRender = false, tl = false) {
    const id = String(entryId || "").trim(), n = entryIdNum(id);
    let changed = false;
    if (tl) {
      if (!trFl && !trSrvFl) {
        const b = entryIdNum(serverReadCursorId) >= entryIdNum(readCursorId) ? serverReadCursorId : readCursorId;
        if (entryIdNum(b) > 0) trFl = b;
      }
    } else if (n > entryIdNum(trFl)) {
      trFl = id;
      pruneTopicRead(n);
      _topicReadGen++;
      changed = true;
    }
    if (n > entryIdNum(readCursorId)) { readCursorId = id; store.set(CHAT_READ_KEY, id); changed = true; }
    if (changed) {
      if (typeof syncUnreadSepReadState === "function") syncUnreadSepReadState();
      if (!skipThreadsRender && thPopList) renderCollieThreadsMenu();
    }
  }
  function cancelPendingChatRead() {
    if (readSyncTimer) { clearTimeout(readSyncTimer); readSyncTimer = 0; }
    pendingReadSyncId = "";
    pendingReadDeferCursor = pendingReadAllowVisibleTail = pendingReadTL = false;
  }
  function clearScrollReadTimer() {
    if (scrollReadTimer) { clearTimeout(scrollReadTimer); scrollReadTimer = 0; }
  }
  function flushPendingChatRead(keepalive = false) {
    if (!pendingReadSyncId) return;
    clearTimeout(readSyncTimer); readSyncTimer = 0;
    const id = pendingReadSyncId, def = pendingReadDeferCursor, tl = pendingReadTL;
    pendingReadSyncId = ""; pendingReadDeferCursor = pendingReadAllowVisibleTail = pendingReadTL = false;
    if (def) applyPendingReadCursor(id, false, tl);
    sendChatReadNow(id, keepalive, { timelineOnly: tl });
  }
  function commitChatRead(entryId, opts = {}) {
    if (hydratedFromCache && !liveSuperSynced) return;
    const id = String(entryId || "").trim(), n = entryIdNum(id);
    if (n <= 0) return;
    const def = !!opts.deferCursor && !opts.immediate, tail = !!opts.allowVisibleTail, tl = !!opts.timelineOnly;
    if (!def) applyPendingReadCursor(id, !!opts.skipThreadsRender, tl);
    const tid = def ? (n > entryIdNum(readCursorId) ? id : readCursorId) : readCursorId;
    if (!tid) return;
    const tn = entryIdNum(tid), need = tn > entryIdNum(serverReadCursorId) || (!tl && tn > entryIdNum(trSrvFl));
    if ((!def && !need) || (def && tn <= entryIdNum(readCursorId) && !need)) return;
    if (tn > entryIdNum(pendingReadSyncId)) {
      pendingReadSyncId = tid; pendingReadDeferCursor = def; pendingReadAllowVisibleTail = def && tail; pendingReadTL = tl;
    } else {
      if (!def) pendingReadDeferCursor = pendingReadAllowVisibleTail = false;
      else if (tail) pendingReadAllowVisibleTail = true;
      if (!tl) pendingReadTL = false;
    }
    if (opts.immediate) { flushPendingChatRead(!!opts.keepalive); return; }
    clearTimeout(readSyncTimer);
    readSyncTimer = setTimeout(() => {
      readSyncTimer = 0;
      const sid = pendingReadSyncId, ap = pendingReadDeferCursor, at = pendingReadAllowVisibleTail, stl = pendingReadTL;
      pendingReadSyncId = ""; pendingReadDeferCursor = pendingReadAllowVisibleTail = pendingReadTL = false;
      if (!sid) return;
      if (ap) {
        const sc = $("#super-thread")?.parentElement;
        const ok = !!sc && sc.clientHeight > 0 && ((sc.scrollHeight - sc.scrollTop - sc.clientHeight) <= AT_BOTTOM_PX || (at && isCollieInVisibleTailReadZone(sc)));
        if (isMainChatObscuredForRead(true) || updateReloadPassiveReadPaused || !isUserRecentlyActive() || skippedUnreadReturn || !ok) return;
        applyPendingReadCursor(sid, true, stl);
        updateSuperJump(); renderSide();
        if (thPopList) renderCollieThreadsMenu();
      }
      sendChatReadNow(sid, false, { timelineOnly: stl });
    }, opts.delay ?? CHAT_READ_DEBOUNCE_MS);
  }

  function topicLatestUnreadCandidate(th) {
    const list = th?.list;
    if (Array.isArray(list) && list.length) {
      for (let i = list.length - 1; i >= 0; i--) {
        const m = list[i];
        if (!m) continue;
        if (m.role === "user") return null;
        if (m.role === "collie" && m.id && !isHiddenSuperEntry(m)) return m;
      }
      return null;
    }
    const latest = th?.latest;
    return (latest && latest.role === "collie" && latest.id && !isHiddenSuperEntry(latest)) ? latest : null;
  }
  const TOPIC_READ_DWELL_MS = 1400;
  let trCur = Object.create(null), trSrv = Object.create(null), trFl = "", trSrvFl = "", _topicReadGen = 0, _hasAnyTopicUnread = false, _lastTopicScanKey = "";
  const _topicDwellTimers = new Map();

  const cleanTopicReadKey = (raw) => normalizeTopicKey(stripPinnedTopicDisplayString(String(raw || "")));
  const topicReadKeysFor = (th, topic = null) => {
    const out = [], a = cleanTopicReadKey(topic?.topic || th?.topic), b = cleanTopicReadKey(topic?.root_id || th?.rootId);
    if (a) out.push(a);
    if (b && b !== a) out.push(b);
    return out;
  };
  const topicReadSig = (m = trCur, fl = trFl) => {
    const ks = m && typeof m === "object" ? Object.keys(m).sort() : [];
    return (!fl && !ks.length) ? "" : `${fl || ""}|${ks.map((k) => `${k}=${m[k]}`).join("|")}`;
  };
  const topicFlNum = () => Math.max(entryIdNum(trFl), entryIdNum(trSrvFl));
  function pruneTopicRead(fl = topicFlNum()) {
    if (fl <= 0) return false;
    for (const id of [..._topicDwellTimers.keys()]) if (entryIdNum(id) <= fl) clearTopicDwellTimer(id);
    let ch = false;
    for (const k of Object.keys(trCur)) if (entryIdNum(trCur[k]) <= fl) { delete trCur[k]; ch = true; }
    return ch;
  }
  function syncTopicReadFromServer(rawCur, rawFl, entries = sup.entries) {
    const maxN = latestEntryNum(entries), sf = typeof rawFl === "string" ? rawFl.trim() : "", sfN = entryIdNum(sf);
    let ch = false;
    if (sfN > entryIdNum(trSrvFl)) trSrvFl = sf;
    if (entryIdNum(trFl) > 0 && maxN > 0 && entryIdNum(trFl) > maxN && sfN < entryIdNum(trFl)) { trFl = sf; ch = true; }
    if (entryIdNum(trSrvFl) > entryIdNum(trFl)) { trFl = trSrvFl; ch = true; }
    const ns = Object.create(null);
    if (rawCur && typeof rawCur === "object" && !Array.isArray(rawCur)) {
      for (const [rk, rv] of Object.entries(rawCur)) {
        const k = cleanTopicReadKey(rk), v = typeof rv === "string" ? rv.trim() : "";
        if (k && entryIdNum(v) > entryIdNum(ns[k])) ns[k] = v;
      }
    }
    trSrv = ns;
    if (maxN > 0 && Object.keys(trCur).some((k) => String(trCur[k]).startsWith("e") && entryIdNum(trCur[k]) > maxN && entryIdNum(ns[k]) < entryIdNum(trCur[k]))) {
      trCur = Object.create(null); ch = true;
    }
    const fl = topicFlNum();
    for (const [k, v] of Object.entries(ns)) if (entryIdNum(v) > entryIdNum(trCur[k]) && (fl <= 0 || entryIdNum(v) > fl)) { trCur[k] = v; ch = true; }
    if (pruneTopicRead(fl)) ch = true;
    if (ch) _topicReadGen++;
  }
  function clearTopicDwellTimer(id) {
    const t = id && _topicDwellTimers.get(id);
    if (t) { clearTimeout(t); _topicDwellTimers.delete(id); }
  }
  function clearAllTopicDwellTimers() {
    _lastTopicViewportKey = "";
    if (!_topicDwellTimers.size) return false;
    for (const t of _topicDwellTimers.values()) clearTimeout(t);
    _topicDwellTimers.clear();
    return true;
  }
  const effectiveReadCursorNum = () => Math.max(entryIdNum(readCursorId), entryIdNum(serverReadCursorId));
  const topicCurNum = (th, topic = null) => topicReadKeysFor(th, topic).reduce((b, k) => Math.max(b, entryIdNum(trCur[k])), 0);
  function isTopicUnread(th, topic = null) {
    const cand = topicLatestUnreadCandidate(th), cn = entryIdNum(cand?.id);
    if (cn <= 0) return false;
    const lc = topicCurNum(th, topic), fl = topicFlNum();
    if ((lc > 0 && cn <= lc) || (fl > 0 && cn <= fl)) return false;
    if (topic) return !!topic.unread;
    const hm = Object.keys(trCur).length > 0 || Object.keys(trSrv).length > 0;
    const ef = fl > 0 ? fl : (hm ? 0 : effectiveReadCursorNum());
    return (ef > 0 || effectiveReadCursorNum() > 0) && cn > Math.max(lc, ef);
  }
  function isTopicVisuallyUnread(th, topic = null) {
    if (!isTopicUnread(th, topic)) return false;
    const activeSynTk = (typeof activeThreadRoot === "string" && /^topic:/i.test(activeThreadRoot)) ? normalizeTopicKey(activeThreadRoot.slice(6)) : "";
    const sameActive = !!(activeThreadRoot && (th?.rootId === activeThreadRoot || (activeSynTk && normalizeTopicKey(topic?.topic || th?.topic || "") === activeSynTk)));
    return !(sameActive && view === "collie" && !document.hidden && !isWindowUnfocused() && !updateReloadPassiveReadPaused && isUserRecentlyActive());
  }
  function markTopicRead(th, entry = null, opts = {}) {
    if (!th) return false;
    let tid = entry?.id || "", tn = entryIdNum(tid);
    const list = Array.isArray(th.list) ? th.list : [];
    if (tn <= 0) {
      for (let i = list.length - 1; i >= 0; i--) { const n = entryIdNum(list[i]?.id); if (n > tn) { tn = n; tid = list[i].id; } }
      if (tn <= 0 && th.latest?.id) { tid = th.latest.id; tn = entryIdNum(tid); }
    }
    const ks = topicReadKeysFor(th, opts.topic || null);
    if (!ks.length && tid) { const fk = cleanTopicReadKey(tid); if (fk) ks.push(fk); }
    if (tn <= 0 || !ks.length) return false;
    if (!trFl && !trSrvFl) {
      const b = entryIdNum(serverReadCursorId) >= entryIdNum(readCursorId) ? serverReadCursorId : readCursorId;
      if (entryIdNum(b) > 0) trFl = b;
    }
    const fl = topicFlNum();
    let added = false;
    for (let i = 0; i < list.length; i++) clearTopicDwellTimer(list[i]?.id);
    clearTopicDwellTimer(tid);
    if (tn > fl) for (const k of ks) if (tn > entryIdNum(trCur[k])) { trCur[k] = tid; added = true; }
    const allEntries = opts.entries || allKnownEntries(), info = opts.threadInfo || computeReplyThreads(allEntries), prevN = effectiveReadCursorNum();
    let advId = "";
    if (!opts.skipWatermarkAdvance && !(typeof skippedUnreadReturn !== "undefined" && skippedUnreadReturn) && ((th.totalCount || 0) >= 2 || !!th.topic)) {
      if (prevN > 0 && allEntries.length) {
        let blocked = false;
        for (let i = 0; i < allEntries.length; i++) {
          const e = allEntries[i], en = entryIdNum(e?.id);
          if (en <= prevN || !isSubstantiveUnread(e)) continue;
          const rId = info?.allMsgToRoot?.get(e.id) || "", eTh = rId ? info.allThreads?.get(rId) : null;
          if (Math.max(eTh ? topicCurNum(eTh) : entryIdNum(trCur[cleanTopicReadKey(e.id)]), fl) < en) { blocked = true; break; }
          advId = e.id;
        }
        if (!blocked && !advId && entryIdNum(allEntries[0]?.id) > tn) advId = tid;
      } else if (prevN === 0) advId = tid;
    }
    if (added) {
      _topicReadGen++;
      if (opts.skipNetwork) { for (const k of ks) if (tn > entryIdNum(trSrv[k])) trSrv[k] = tid; }
      else sendChatReadNow(tid, false, { topicKeys: ks, advanceGlobal: advId === tid });
    }
    if (advId) {
      if (advId === tid && added) applyPendingReadCursor(advId, true, true);
      else commitChatRead(advId, { immediate: true, timelineOnly: true, skipThreadsRender: true });
      if (computeUnreadInfo(allEntries, readCursorId).count === 0 && sessionUnreadMarkerId && entryIdNum(readCursorId) >= entryIdNum(sessionUnreadMarkerId)) clearUnreadMarker();
      updateSuperJump(); renderSide();
    } else if (!added) return false;
    if (!opts.skipRender) {
      if (thPopList) renderCollieThreadsMenu(info, allEntries);
      if (!opts.skipSuperRender && view === "collie" && $("#super-thread")?.querySelector?.(".mine-reply-jump.is-unread")) renderSuper();
    }
    return true;
  }
  function markTopicReadByEntryId(entryId, allEntries = allKnownEntries(), opts = {}) {
    if (!entryId) return false;
    clearTopicDwellTimer(entryId);
    const info = opts.threadInfo || computeReplyThreads(allEntries), rId = info?.allMsgToRoot?.get(entryId) || "";
    const th = (rId && info.allThreads?.get(rId)) || { rootId: entryId, topic: opts.topic || "", totalCount: opts.topic ? 2 : 1, latest: { id: opts.readEntryId || entryId } };
    return markTopicRead(th, opts.readEntryId ? { id: opts.readEntryId } : (opts.wholeTopic ? null : (info.byId?.get(entryId) || { id: entryId })), { ...opts, entries: allEntries, threadInfo: info });
  }
  function markAllTopicsRead(allEntries = allKnownEntries(), opts = {}) {
    const entries = Array.isArray(allEntries) ? allEntries : [], latestId = latestPersistedEntryId(entries), ln = entryIdNum(latestId);
    if (ln <= 0 || (ln <= effectiveReadCursorNum() && ln <= topicFlNum() && !Object.keys(trCur).length)) return false;
    clearAllTopicDwellTimers();
    _hasAnyTopicUnread = false;
    commitChatRead(latestId, { immediate: true, skipThreadsRender: true });
    if (computeUnreadInfo(entries, readCursorId).count === 0 && sessionUnreadMarkerId && entryIdNum(readCursorId) >= entryIdNum(sessionUnreadMarkerId)) clearUnreadMarker();
    updateSuperJump(); renderSide();
    if (!opts.skipRender) {
      if (thPopList) renderCollieThreadsMenu(opts.threadInfo || null, entries);
      if (view === "collie" && $("#super-thread")?.querySelector?.(".mine-reply-jump.is-unread")) renderSuper();
    }
    return true;
  }
  function commitConfirmedTopicRead(entryId, topicKeys, resp = null, entryIds = []) {
    const tid = String(entryId || "").trim(), tn = entryIdNum(tid);
    const ks = Array.isArray(topicKeys) ? topicKeys.map(cleanTopicReadKey).filter(Boolean) : [];
    if (tn <= 0 || !ks.length) return false;
    if (resp && (resp.topic_read_cursors || resp.topic_read_floor)) {
      syncTopicReadFromServer(resp.topic_read_cursors || trSrv, resp.topic_read_floor || trSrvFl, sup.entries);
    }
    if (!trFl && !trSrvFl) {
      const b = entryIdNum(serverReadCursorId) >= entryIdNum(readCursorId) ? serverReadCursorId : readCursorId;
      if (entryIdNum(b) > 0) trFl = b;
    }
    const fl = topicFlNum();
    let changed = false;
    for (let i = 0; i < entryIds.length; i++) clearTopicDwellTimer(entryIds[i]);
    if (tn > fl) {
      for (let i = 0; i < ks.length; i++) {
        const k = ks[i];
        if (tn > entryIdNum(trSrv[k])) trSrv[k] = tid;
        if (tn > entryIdNum(trCur[k])) { trCur[k] = tid; changed = true; }
      }
    }
    if (changed) _topicReadGen++;
    renderSide();
    if (thPopList) renderCollieThreadsMenu();
    return true;
  }
  function isMainOverlayBlocked() {
    return drawerShell().isMainOverlayBlocked();
  }
  function isMainChatObscuredForRead(allowSide = false) {
    return drawerShell().isMainObscuredForRead(allowSide);
  }
  function flushPendingUnreadAnchor() {
    if (!pendingUnreadAnchorOnVisible || view !== "collie" || isMainOverlayBlocked()) return false;
    if (_collieLayoutRAF && _collieLayoutPending?.unreadAnchor?.seq === collieScroll().progSeq) return true;
    reanchorCollieUnread(false, false);
    return true;
  }
  function resolveSuperEntryNode(box, entryId) {
    if (!box || !entryId) return null;
    const row = box._collieNodes?.get?.(entryId);
    if (row && row.parentNode === box) {
      if (row.dataset?.id === entryId) return row;
      const ch = row.children;
      if (ch) {
        for (let i = 0; i < ch.length; i++) {
          if (ch[i]?.dataset?.id === entryId) return ch[i];
        }
      }
      const inner = row.querySelector?.(".msg[data-id], .event[data-id]");
      if (inner && inner.dataset?.id === entryId) return inner;
    }
    const eid = CSS.escape(entryId);
    return box.querySelector(`.msg[data-id="${eid}"], .event[data-id="${eid}"]`);
  }
  function rectVisibleInViewport(mr, sr) {
    if (!mr || !sr) return false;
    const sh = typeof sr.height === "number" ? sr.height : (sr.bottom - sr.top);
    if (sh <= 0) return false;
    const mh = typeof mr.height === "number" ? mr.height : (mr.bottom - mr.top);
    if (mh <= 0) return false;
    const visTop = Math.max(mr.top, sr.top);
    const visBot = Math.min(mr.bottom, sr.bottom);
    const visH = visBot - visTop;
    const minVis = Math.max(8, Math.min(mh * 0.55, sh * 0.45));
    return visH >= minVis;
  }
  function isEntryVisibleInMainViewport(entryId, box, sr) {
    if (!entryId || !box || !sr) return false;
    const sh = typeof sr.height === "number" ? sr.height : (sr.bottom - sr.top);
    if (sh <= 0) return false;
    const el = resolveSuperEntryNode(box, entryId);
    if (!el || typeof el.getBoundingClientRect !== "function") return false;
    return rectVisibleInViewport(el.getBoundingClientRect(), sr);
  }
  const TOPIC_READ_SYNC_THROTTLE_MS = 160;
  let _topicReadSyncLastAt = 0;
  let _topicReadSyncTimer = 0;
  let _topicReadSyncRAF = 0;
  let _topicReadSyncPending = null;
  let _lastTopicViewportKey = "";

  function cancelTopicReadSync() {
    if (_topicReadSyncTimer) { clearTimeout(_topicReadSyncTimer); _topicReadSyncTimer = 0; }
    if (_topicReadSyncRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(_topicReadSyncRAF);
    }
    _topicReadSyncRAF = 0;
    _topicReadSyncPending = null;
  }
  function isCollieScrollBusyForTopicRead() {
    return !!(collieScrolling || collieTouchActive || (typeof collieScroll === "function" && collieScroll().smoothScrolling));
  }
  function runPendingTopicReadSync() {
    const req = _topicReadSyncPending;
    _topicReadSyncPending = null;
    if (!req) return;
    if (!req.settle && isCollieScrollBusyForTopicRead()) {
      _topicReadSyncPending = req;
      return;
    }
    syncTopicReadFromMainViewport(req);
  }
  function scheduleTopicReadSync(opts = {}) {
    if (!_hasAnyTopicUnread && !_topicDwellTimers.size && !opts.force) return false;
    const prev = _topicReadSyncPending;
    _topicReadSyncPending = {
      fromUserScroll: !!(prev?.fromUserScroll || opts.fromUserScroll),
      allowDwellArm: !!(prev?.allowDwellArm || opts.allowDwellArm),
      skipRender: prev ? (prev.skipRender && !!opts.skipRender) : !!opts.skipRender,
      settle: !!(prev?.settle || opts.settle),
    };
    // Defer layout-measuring viewport scan while actively scrolling; settle on scroll stop.
    if (!opts.settle && isCollieScrollBusyForTopicRead()) {
      if (_topicReadSyncTimer) { clearTimeout(_topicReadSyncTimer); _topicReadSyncTimer = 0; }
      return false;
    }
    const queueRAF = () => {
      if (typeof requestAnimationFrame !== "function") { runPendingTopicReadSync(); return true; }
      if (_topicReadSyncRAF) return false;
      let ranSync = false;
      const id = requestAnimationFrame(() => { ranSync = true; _topicReadSyncRAF = 0; runPendingTopicReadSync(); });
      if (!ranSync) _topicReadSyncRAF = id;
      return false;
    };
    const waitMs = opts.settle ? 0 : Math.max(0, TOPIC_READ_SYNC_THROTTLE_MS - (performance.now() - _topicReadSyncLastAt));
    if (waitMs > 0) {
      if (!_topicReadSyncTimer) {
        _topicReadSyncTimer = setTimeout(() => {
          _topicReadSyncTimer = 0;
          if (_topicReadSyncPending && (_topicReadSyncPending.settle || !isCollieScrollBusyForTopicRead())) queueRAF();
        }, waitMs);
      }
      return false;
    }
    if (_topicReadSyncTimer) { clearTimeout(_topicReadSyncTimer); _topicReadSyncTimer = 0; }
    return queueRAF();
  }
  function flushDeferredTopicReadSync() {
    if (!_topicReadSyncPending) return false;
    if (isCollieScrollBusyForTopicRead()) return false;
    _topicReadSyncPending.settle = true;
    return scheduleTopicReadSync({ settle: true });
  }
  function syncTopicReadFromMainViewport(opts = {}) {
    _topicReadSyncLastAt = performance.now();
    const entries = opts.entries || allKnownEntries();
    const scanKey = `${entriesFingerprint(entries)}|${_topicReadGen}|rc:${readCursorId || ""}|sr:${serverReadCursorId || ""}|tf:${trFl || ""}`;
    if (!_hasAnyTopicUnread && !_topicDwellTimers.size && scanKey === _lastTopicScanKey) {
      return false;
    }
    const fromUserScroll = !!opts.fromUserScroll;
    const allowPassiveArm = (!!opts.allowDwellArm || fromUserScroll) && !updateReloadPassiveReadPaused && !isMainChatObscuredForRead(false) && isUserRecentlyActive();
    const boxPre = $("#super-thread");
    const scPre = boxPre?.parentElement;
    const vpKey = `${scanKey}|st:${Math.round(scPre?.scrollTop || 0)}|ch:${scPre?.clientHeight || 0}|pa:${allowPassiveArm ? 1 : 0}|ar:${activeThreadRoot || ""}|v:${view === "collie" ? 1 : 0}`;
    if (!fromUserScroll && !opts.settle && _hasAnyTopicUnread && vpKey === _lastTopicViewportKey) {
      return false;
    }
    const info = opts.threadInfo || computeReplyThreads(entries);
    const topicByRoot = new Map();
    for (const t of sup.topics || []) {
      if (t?.root_id) topicByRoot.set(t.root_id, t);
    }
    const unreadItems = [];
    const unreadEntryIds = new Set();
    for (const th of (info?.allThreads || info?.threads)?.values() || []) {
      const topic = topicByRoot.get(th.rootId) || null;
      if (!isTopicUnread(th, topic)) continue;
      const cand = topicLatestUnreadCandidate(th);
      if (!cand?.id) continue;
      unreadItems.push({ th, cand });
      unreadEntryIds.add(cand.id);
    }
    _hasAnyTopicUnread = unreadItems.length > 0;
    for (const id of [..._topicDwellTimers.keys()]) {
      if (!unreadEntryIds.has(id)) clearTopicDwellTimer(id);
    }
    if (!unreadItems.length) {
      _lastTopicScanKey = scanKey;
      _lastTopicViewportKey = "";
      return false;
    }
    if (isMainChatObscuredForRead(true)) {
      clearAllTopicDwellTimers();
      _lastTopicViewportKey = "";
      return false;
    }
    const box = boxPre;
    const sc = scPre;
    if (!box || !sc || sc.clientHeight <= 0 || typeof sc.getBoundingClientRect !== "function") {
      return false;
    }
    const sr = sc.getBoundingClientRect();
    const sh = typeof sr.height === "number" ? sr.height : (sr.bottom - sr.top);
    const entryPos = new Map();
    for (let i = 0; i < entries.length; i++) {
      const id = entries[i]?.id;
      if (id) entryPos.set(id, i);
    }
    let changed = false;
    const checkItems = [];
    for (let i = 0; i < unreadItems.length; i++) {
      const item = unreadItems[i];
      const activeSynTk = (typeof activeThreadRoot === "string" && /^topic:/i.test(activeThreadRoot)) ? normalizeTopicKey(activeThreadRoot.slice(6)) : "";
      const sameActive = !!(activeThreadRoot && (item.th.rootId === activeThreadRoot || (activeSynTk && normalizeTopicKey(item.th.topic || "") === activeSynTk)));
      if (sameActive && view === "collie" && !document.hidden && !isWindowUnfocused() && !updateReloadPassiveReadPaused && isUserRecentlyActive()) {
        if (markTopicRead(item.th, item.cand, { entries, threadInfo: info, skipRender: true })) changed = true;
        continue;
      }
      checkItems.push({ ...item, pos: entryPos.has(item.cand.id) ? entryPos.get(item.cand.id) : -1 });
    }
    const visibleIds = new Set();
    if (sh > 0 && checkItems.length) {
      const ordered = [];
      const unordered = [];
      for (let i = 0; i < checkItems.length; i++) {
        const it = checkItems[i];
        const el = resolveSuperEntryNode(box, it.cand.id);
        if (!el || typeof el.getBoundingClientRect !== "function") continue;
        if (it.pos >= 0) ordered.push({ id: it.cand.id, pos: it.pos, el });
        else unordered.push({ id: it.cand.id, el });
      }
      if (ordered.length > 1) ordered.sort((a, b) => a.pos - b.pos);
      if (ordered.length) {
        // Binary-search viewport window to avoid off-screen layout reads.
        const rects = new Array(ordered.length);
        const rectAt = (idx) => rects[idx] || (rects[idx] = ordered[idx].el.getBoundingClientRect());
        let lo = 0, hi = ordered.length - 1, firstIdx = ordered.length;
        while (lo <= hi) {
          const mid = (lo + hi) >> 1;
          const mr = rectAt(mid);
          if (mr && mr.bottom > sr.top) {
            firstIdx = mid;
            hi = mid - 1;
          } else {
            lo = mid + 1;
          }
        }
        for (let i = firstIdx; i < ordered.length; i++) {
          const mr = rectAt(i);
          if (!mr) continue;
          if (mr.top >= sr.bottom) break;
          if (rectVisibleInViewport(mr, sr)) visibleIds.add(ordered[i].id);
        }
      }
      for (let i = 0; i < unordered.length; i++) {
        if (rectVisibleInViewport(unordered[i].el.getBoundingClientRect(), sr)) {
          visibleIds.add(unordered[i].id);
        }
      }
    }
    let remainingUnread = 0;
    for (let i = 0; i < checkItems.length; i++) {
      const { cand } = checkItems[i];
      const vis = visibleIds.has(cand.id);
      if (vis) {
        remainingUnread++;
        if (allowPassiveArm && !_topicDwellTimers.has(cand.id)) {
          const targetId = cand.id;
          const tid = setTimeout(() => {
            _topicDwellTimers.delete(targetId);
            const curEntries = allKnownEntries();
            const curInfo = computeReplyThreads(curEntries);
            const curBox = $("#super-thread");
            const curSc = curBox?.parentElement;
            const stillVis = !updateReloadPassiveReadPaused && !isMainChatObscuredForRead(false) && isUserRecentlyActive()
              && !!curBox && !!curSc && curSc.clientHeight > 0
              && typeof curSc.getBoundingClientRect === "function"
              && isEntryVisibleInMainViewport(targetId, curBox, curSc.getBoundingClientRect());
            if (stillVis) {
              markTopicReadByEntryId(targetId, curEntries, { threadInfo: curInfo, skipWatermarkAdvance: true });
            }
          }, TOPIC_READ_DWELL_MS);
          _topicDwellTimers.set(targetId, tid);
        }
      } else {
        remainingUnread++;
        clearTopicDwellTimer(cand.id);
      }
    }
    _hasAnyTopicUnread = remainingUnread > 0;
    if (changed && !opts.skipRender && thPopList) {
      renderCollieThreadsMenu(info, entries);
    }
    _lastTopicScanKey = `${entriesFingerprint(entries)}|${_topicReadGen}|rc:${readCursorId || ""}|sr:${serverReadCursorId || ""}|tf:${trFl || ""}`;
    _lastTopicViewportKey = (!changed && _hasAnyTopicUnread)
      ? `${_lastTopicScanKey}|st:${Math.round(sc?.scrollTop || 0)}|ch:${sc?.clientHeight || 0}|pa:${allowPassiveArm ? 1 : 0}|ar:${activeThreadRoot || ""}|v:${view === "collie" ? 1 : 0}`
      : "";
    return changed;
  }
