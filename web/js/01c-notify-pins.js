  // ───────────────────────────── browser notifications (Collie replies + agents)
  const entryIdNum = (id) => {
    if (!id) return 0;
    const s = String(id);
    if (s.charCodeAt(0) === 101 && s.length > 1) { // fast path for "e1234"
      const n = Number(s.slice(1));
      if (Number.isInteger(n) && n > 0) return n;
    }
    return parseInt(s.replace(/^[a-z]+/i, ""), 10) || 0;
  };
  function notifyEnvState() {
    if (window.isSecureContext === false) {
      return {
        supported: false, insecure: true, permission: "unsupported", active: false, warn: true,
        text: tx("notify.insecure", "当前为非 HTTPS 内网地址，浏览器禁止桌面通知；通过本机 127.0.0.1 或 HTTPS 打开即可生效"),
      };
    }
    if (!("Notification" in window)) {
      return {
        supported: false, insecure: false, permission: "unsupported", active: false, warn: true,
        text: tx("notify.unsupported"),
      };
    }
    const perm = Notification.permission || "default";
    if (perm === "denied") {
      return {
        supported: true, insecure: false, permission: "denied", active: false, warn: true,
        text: tx("notify.denied", "已被浏览器拦截，请在地址栏左侧站点设置中重新开启"),
      };
    }
    if (perm === "granted") {
      const active = !!prefs.notify();
      return {
        supported: true, insecure: false, permission: "granted", active, warn: false,
        text: active
          ? tx("notify.enabled")
          : tx("notify.disabled"),
      };
    }
    return {
      supported: true, insecure: false, permission: "default", active: false, warn: false,
      text: tx("notify.default"),
    };
  }
  const canBrowserNotify = () => notifyEnvState().active;
  const pageInBackground = () => !!document.hidden || (typeof document.hasFocus === "function" && !document.hasFocus());
  function collieNotifySummary(text) {
    const cleaned = stripFencedBlocks(String(text || ""), " ")
      .replace(/\[image:[^\]]+\]/g, " ")
      .replace(/\[([^\]\n]+)\]\([^)\n]+\)/g, "$1");
    for (const raw of cleaned.split("\n")) {
      const line = stripInlineStatusBadges(raw).replace(/^\s*(?:[#>*•\-]+|\d+[.)])\s+/, "").replace(/\*\*|__|`/g, "").replace(/\s+/g, " ").trim();
      if (line) return line.length > 120 ? line.slice(0, 120) + "…" : line;
    }
    const fallback = plainLine(text);
    return fallback ? (fallback.length > 120 ? fallback.slice(0, 120) + "…" : fallback) : tx("notify.newReply", "Collie 有新回复");
  }
  const collieEntryNotifyTracker = createEntryNotifyTracker();
  function syncCollieNotifyWatermark(entries, allowNotify) {
    const canDeliver = pageInBackground() && canBrowserNotify();
    const hit = collieEntryNotifyTracker.collect(entries, {
      allowNotify: !!allowNotify,
      isHidden: isHiddenSuperEntry,
      idNum: entryIdNum,
      canDeliver,
    });
    if (!hit) return;
    const rawBody = hit.entry.role === "event" ? locEv(hit.entry.text) : hit.entry.text;
    try {
      const n = new Notification("Collie", {
        body: collieNotifySummary(rawBody),
        icon: COLLIE_ICON_SRC,
        tag: hit.meta.tag,
      });
      n.onclick = () => { try { focus(); } catch {} location.hash = "#/collie"; };
    } catch {}
  }
  function sendTestNotification() {
    const env = notifyEnvState();
    if (!env.active) {
      toast(env.text, "attn");
      return false;
    }
    try {
      const n = new Notification("Collie", {
        body: tx("notify.testBody"),
        icon: COLLIE_ICON_SRC,
        tag: "collie-test",
      });
      n.onclick = () => { try { focus(); } catch {} location.hash = "#/collie"; };
      toast(tx("notify.testSent"));
      return true;
    } catch (err) {
      toast(tx("notify.testFail", "", { msg: err?.message || tx("notify.testRejected") }), "attn");
      return false;
    }
  }

  function notifyTransitions(next) {
    const wl = getWorkerLookup();
    const isManagedWorker = (a) => {
      if (!a) return false;
      if (a.name === ROUTER || isWorker(a.name)) return true;
      if (a.pane_id && (prevWorkerPanes.has(a.pane_id) || wl.byPane.has(a.pane_id))) return true;
      const byN = a.name ? wl.byName.get(a.name) : null;
      return !!(byN && (!byN.ended || !byN.pane_id || byN.pane_id === a.pane_id));
    };
    const nextWorkerPanes = new Set();
    const nextNotifyKind = new Map();
    const visibleAskPanes = new Set();
    const agents = Array.isArray(next?.agents) ? next.agents : [];
    for (const a of agents) {
      const managed = isManagedWorker(a);
      if (managed && a.pane_id) nextWorkerPanes.add(a.pane_id);
      const askVisible = isAgentAskVisible(a);
      if (askVisible && a.pane_id) {
        visibleAskPanes.add(a.pane_id);
      } else {
        dismissBlockedToast(a?.pane_id, a?.name);
        if (a?.pane_id && typeof clearSuperAskForPane === "function") clearSuperAskForPane(a.pane_id);
      }
      const res = classifyAgentTransition(a, {
        status: prevStatus.get(a.pane_id),
        askVisible: !!prevAskVisible.get(a.pane_id),
        notifiedKind: prevNotifyKind.get(a.pane_id) || "",
      }, { managed, isAskVisible: isAgentAskVisible });
      if (res.nextNotifiedKind) nextNotifyKind.set(a.pane_id, res.nextNotifiedKind);
      if (res.toastKind === "blocked") {
        const bKind = typeof resolveBlockedDialogKind === "function" ? resolveBlockedDialogKind(a) : "human";
        const toastOpts = {
          key: "blocked:" + (a.pane_id || a.name || ""),
          tag: "blocked",
          paneId: a.pane_id || "",
          worker: a.name || "",
        };
        if (bKind === "quota") {
          ping(tx("notify.agentQuota", "{name} 额度已满", { name: title(a) }), a, "danger", res.browserNotify, toastOpts);
        } else if (bKind === "router") {
          ping(tx("notify.agentRouterHandling", "{name} 待主路由处理", { name: title(a) }), a, "info", null, toastOpts);
        } else {
          ping(tx("notify.agentBlocked", "{name} 需要你确认", { name: title(a) }), a, res.toastSeverity, res.browserNotify, toastOpts);
        }
      } else if (res.toastKind === "error") {
        const errMsg = (typeof isQuotaWorkerState === "function" && isQuotaWorkerState(a))
          ? tx("notify.agentQuota", "{name} 额度已满", { name: title(a) })
          : tx("notify.agentError", "{name} 出错了", { name: title(a) });
        ping(errMsg, a, res.toastSeverity, res.browserNotify);
      } else if (res.toastKind === "done") {
        ping(tx("notify.agentDone", "{name} 完成了", { name: title(a) }), a, res.toastSeverity, res.browserNotify);
      }
    }
    dismissToastsWhere((el) => el.dataset?.toastTag === "blocked" && !!el.dataset?.paneId && !visibleAskPanes.has(el.dataset.paneId));
    if (typeof pruneSuperAsks === "function") pruneSuperAsks(visibleAskPanes);
    prevStatus = new Map(agents.map((a) => [a.pane_id, a.status]));
    prevAskVisible = new Map(agents.map((a) => [a.pane_id, isAgentAskVisible(a)]));
    prevNotifyKind = nextNotifyKind;
    prevWorkerPanes = nextWorkerPanes;
  }

  function ping(msg, a, kind, browserNotify = null, toastOpts = null) {
    if (a.pane_id !== current || document.hidden) {
      toast(msg, kind, toastOpts);
      if (browserNotify && pageInBackground() && canBrowserNotify()) {
        try {
          const n = new Notification("Collie", { body: msg, icon: COLLIE_ICON_SRC, tag: browserNotify.tag || a.pane_id });
          n.onclick = () => {
            try { focus(); } catch {}
            location.hash = (isCollieOwned(a) && a.name !== ROUTER)
              ? "#/w/" + encodeURIComponent(a.name)
              : "#/p/" + encodeURIComponent(a.pane_id);
          };
        } catch {}
      }
    }
  }

  // Tell the hub a page of Collie is in front of you: it holds back
  // notifications while you can see them here. Throttled across rapid focus/
  // visibilitychange bursts (server holds seenAt for 75s; 30s interval still refreshes).
  const SEEN_THROTTLE_MS = 20000;
  let lastSeenSentAt = 0;
  const seen = () => {
    if (document.hidden || !document.hasFocus() || isLoginVisible() || !booted || cachePreAuth) return;
    const now = Date.now();
    if (lastSeenSentAt > 0 && (now - lastSeenSentAt) < SEEN_THROTTLE_MS) return;
    lastSeenSentAt = now;
    api("/api/super/seen", { body: { url: location.origin } }).catch(() => {});
  };
  setInterval(seen, 30e3);
  document.addEventListener("visibilitychange", seen);
  addEventListener("focus", seen);

  // Optimistic pin toggles before the hub's next stream frame lands: id -> { pinned, item }.
  const pinnedLocal = new Map();
  // Optimistic topic pin toggles + localStorage fallback for transition before/after server pinned_topics support.
  const PINNED_TOPICS_MIGRATED_KEY = "collie_pinned_topics_migrated_v1";
  const pinnedTopicsLocal = new Map(); // canonicalKey -> { canonKey, pinned, seq, inflight, keys, rootId, topic }
  const _topicPinSettledSeq = new Map(); // canonicalKey -> last settled opSeq
  var _topicPinSeq = 0;
  var _topicPinAppliedSeq = 0;
  var _pinnedTopicsMigrating = false;
  var _pinnedTopicsMigrationPromise = null;
  var serverHasPinnedTopics = false;
  var _pinnedTopicsFallback = null;
  var _pinnedTopicsCommittedFallback = null;
  function hasExplicitPinnedTopics(raw) {
    return !!(raw && typeof raw === "object" && Object.prototype.hasOwnProperty.call(raw, "pinned_topics") && Array.isArray(raw.pinned_topics));
  }
  function isPinnedTopicsMigrated() {
    try { return localStorage.getItem(PINNED_TOPICS_MIGRATED_KEY) === "1"; } catch { return false; }
  }
  function markPinnedTopicsMigrated() {
    try { localStorage.setItem(PINNED_TOPICS_MIGRATED_KEY, "1"); } catch {}
  }
  function normalizePinnedTopicKey(raw) {
    if (typeof raw !== "string") return "";
    return raw.trim().toLowerCase();
  }
  function normalizePinnedTopicToken(raw) {
    if (typeof raw !== "string") return "";
    return raw.replace(/[\r\n\t]+/g, " ").replace(/[\u0000-\u001F\u007F-\u009F]/g, "").replace(/\s+/g, " ").trim().toLowerCase();
  }
  function stripPinnedTopicDisplayString(raw) {
    let s = typeof raw === "string" ? raw.trim() : "";
    while (s) {
      const low = s.toLowerCase();
      if (low.startsWith("topic:")) { s = s.slice(6).trim(); continue; }
      if (low.startsWith("t:")) { s = s.slice(2).trim(); continue; }
      if (low.startsWith("r:") || low.startsWith("root:") || low.startsWith("task:") || low.startsWith("worker:")) return "";
      return s;
    }
    return "";
  }
  function extractPinnedTopicDisplay(entry) {
    if (typeof entry === "string") return stripPinnedTopicDisplayString(entry);
    if (entry && typeof entry === "object") {
      const t = stripPinnedTopicDisplayString(String(entry.topic || ""));
      if (t) return t;
      const k = String(entry.key || entry.id || "").trim();
      const rid = String(entry.root_id || entry.rootId || "").trim();
      if (k) {
        const disp = stripPinnedTopicDisplayString(k);
        if (disp && (!rid || disp.toLowerCase() !== rid.toLowerCase())) return disp;
      }
    }
    return "";
  }
  function extractPinnedTopicKeys(entry) {
    const keys = [];
    const pushKey = (k) => { if (k && !keys.includes(k)) keys.push(k); };
    const add = (val) => {
      if (typeof val !== "string") return;
      const s = val.trim();
      if (!s) return;
      const low = s.toLowerCase();
      if (low.startsWith("topic:") || low.startsWith("t:")) {
        const sub = stripPinnedTopicDisplayString(s);
        if (!sub) return;
        pushKey(sub.toLowerCase());
        pushKey(normalizePinnedTopicToken(sub));
        pushKey(low);
        pushKey(normalizePinnedTopicToken(s));
        return;
      }
      if (low.startsWith("root:") || low.startsWith("r:")) {
        const sub = (low.startsWith("root:") ? low.slice(5) : low.slice(2)).trim();
        if (!sub) return;
        pushKey(low);
        pushKey(sub);
        return;
      }
      pushKey(low);
      pushKey(normalizePinnedTopicToken(s));
    };
    if (typeof entry === "string") {
      add(entry);
    } else if (entry && typeof entry === "object") {
      for (const f of [entry.topic, entry.topic_key, entry.topicKey, entry.key, entry.id, entry.root_id, entry.rootId]) add(f);
    }
    return keys;
  }
  function normalizePinnedFallbackRecord(item) {
    const ks = extractPinnedTopicKeys(item);
    if (!ks.length) return null;
    const dispTopic = extractPinnedTopicDisplay(item);
    const primary = normalizePinnedTopicKey(dispTopic) || ks[0];
    const rootId = (item && typeof item === "object") ? String(item.root_id || item.rootId || "").trim() : "";
    return { key: primary, root_id: rootId, topic: dispTopic };
  }
  function dedupPinnedFallbackList(rawList) {
    const out = [];
    const seen = new Set();
    if (!Array.isArray(rawList)) return out;
    for (const item of rawList) {
      const rec = normalizePinnedFallbackRecord(item);
      if (!rec) continue;
      const ks = extractPinnedTopicKeys(rec);
      if (!ks.length || ks.some((k) => seen.has(k))) continue;
      for (const k of ks) seen.add(k);
      out.push(rec);
    }
    return out;
  }
  function loadPinnedTopicsFallback() {
    if (_pinnedTopicsFallback) return _pinnedTopicsFallback;
    const out = dedupPinnedFallbackList(store.get("pinnedTopics", []));
    _pinnedTopicsFallback = out;
    if (!_pinnedTopicsCommittedFallback) _pinnedTopicsCommittedFallback = out.map((x) => ({ ...x }));
    return out;
  }
  function loadCommittedPinnedTopicsFallback() {
    if (!_pinnedTopicsCommittedFallback) loadPinnedTopicsFallback();
    return _pinnedTopicsCommittedFallback || [];
  }
  function savePinnedTopicsFallback(list) {
    _pinnedTopicsFallback = dedupPinnedFallbackList(list).slice(0, 120);
    store.set("pinnedTopics", _pinnedTopicsFallback);
  }
  function computeEffectivePinnedTopicsRecords(serverListOverride = undefined) {
    const srvList = serverListOverride !== undefined ? serverListOverride : sup?.pinned_topics;
    const base = (serverHasPinnedTopics && Array.isArray(srvList))
      ? dedupPinnedFallbackList(srvList)
      : loadCommittedPinnedTopicsFallback().map((x) => ({ ...x }));
    const filtered = base.filter((item) => {
      const ks = extractPinnedTopicKeys(item);
      for (const loc of pinnedTopicsLocal.values()) {
        if (ks.some((k) => loc.keys.includes(k))) return false;
      }
      return true;
    });
    const pendingPins = [...pinnedTopicsLocal.values()]
      .filter((loc) => loc && loc.pinned)
      .sort((a, b) => (a.seq || 0) - (b.seq || 0));
    const out = [];
    const seen = new Set();
    for (const item of filtered) {
      const ks = extractPinnedTopicKeys(item);
      if (!ks.length || ks.some((k) => seen.has(k))) continue;
      for (const k of ks) seen.add(k);
      out.push(item);
    }
    for (const loc of pendingPins) {
      const rec = { key: loc.canonKey || loc.keys?.[0] || "", root_id: loc.rootId || "", topic: loc.topic || "" };
      const ks = extractPinnedTopicKeys(rec);
      if (!ks.length || ks.some((k) => seen.has(k))) continue;
      for (const k of ks) seen.add(k);
      out.push(rec);
    }
    return out;
  }
  function syncPinnedTopicsFallbackFromState(serverListOverride = undefined) {
    savePinnedTopicsFallback(computeEffectivePinnedTopicsRecords(serverListOverride));
  }
  function applySingleTopicPinToServerList(cands, displayTopic, pinned) {
    const cur = Array.isArray(sup.pinned_topics) ? sup.pinned_topics : [];
    const candSet = new Set(cands);
    const next = [];
    const seen = new Set();
    for (const item of cur) {
      const ks = extractPinnedTopicKeys(item);
      if (ks.some((k) => candSet.has(k))) continue;
      if (!ks.length || ks.some((k) => seen.has(k))) continue;
      for (const k of ks) seen.add(k);
      next.push(item);
    }
    if (pinned && displayTopic) next.push(displayTopic);
    sup.pinned_topics = next;
  }
  function applySingleTopicPinToCommittedFallback(cands, rec, pinned) {
    const cur = loadCommittedPinnedTopicsFallback();
    const candSet = new Set(cands);
    const next = cur.filter((item) => !extractPinnedTopicKeys(item).some((k) => candSet.has(k)));
    if (pinned && rec) next.push(rec);
    _pinnedTopicsCommittedFallback = dedupPinnedFallbackList(next).slice(0, 120);
  }
  function applyPinnedTopicsOrderLocal(orderedTopics) {
    const desired = Array.isArray(orderedTopics) ? orderedTopics.map(cleanTopicText).filter(Boolean) : [];
    if (desired.length < 2) return null;
    const reorder = (cur) => {
      if (!Array.isArray(cur) || cur.length < 2) return Array.isArray(cur) ? cur.slice() : [];
      const used = new Set(), next = [];
      for (const dk of desired.map(normalizePinnedTopicKey).filter(Boolean)) {
        const i = cur.findIndex((it, idx) => !used.has(idx) && extractPinnedTopicKeys(it).includes(dk));
        if (i >= 0) { used.add(i); next.push(cur[i]); }
      }
      return next.concat(cur.filter((_, i) => !used.has(i)));
    };
    const list = (serverHasPinnedTopics && Array.isArray(sup?.pinned_topics))
      ? (sup.pinned_topics = reorder(sup.pinned_topics))
      : (_pinnedTopicsCommittedFallback = dedupPinnedFallbackList(reorder(loadCommittedPinnedTopicsFallback())).slice(0, 120));
    syncPinnedTopicsFallbackFromState();
    return list.map((x) => cleanTopicText(extractPinnedTopicDisplay(x))).filter(Boolean);
  }
  function resolveLegacyMigratableTopics(legacyList, supPayload = null) {
    const out = [];
    const seen = new Set();
    const topicByRoot = new Map();
    if (supPayload && typeof supPayload === "object") {
      for (const st of Array.isArray(supPayload.topics) ? supPayload.topics : []) {
        const rid = String(st?.root_id || "").trim().toLowerCase();
        const tp = cleanTopicText(st?.topic);
        if (rid && tp && !topicByRoot.has(rid)) topicByRoot.set(rid, tp);
      }
      for (const e of Array.isArray(supPayload.entries) ? supPayload.entries : []) {
        const eid = String(e?.id || "").trim().toLowerCase();
        const tp = cleanTopicText(e?.topic);
        if (eid && tp && !topicByRoot.has(eid)) topicByRoot.set(eid, tp);
      }
    }
    for (const item of Array.isArray(legacyList) ? legacyList : []) {
      let tp = cleanTopicText(extractPinnedTopicDisplay(item));
      const rid = (item && typeof item === "object") ? String(item.root_id || item.rootId || "").trim() : "";
      if (!tp && rid) tp = topicByRoot.get(rid.toLowerCase()) || "";
      if (!tp && item && typeof item === "object" && item.key) tp = topicByRoot.get(String(item.key).trim().toLowerCase()) || "";
      if (!tp) continue;
      const norm = normalizePinnedTopicKey(tp);
      if (!norm || seen.has(norm)) continue;
      seen.add(norm);
      out.push({ key: norm, root_id: rid, topic: tp });
    }
    return out;
  }
  function migrateLegacyPinnedTopics(items) {
    if (_pinnedTopicsMigrating || !Array.isArray(items) || !items.length) return _pinnedTopicsMigrationPromise;
    _pinnedTopicsMigrating = true;
    const seqAtStart = _topicPinSeq;
    const p = (async () => {
      let anySucceeded = false;
      let anyUnsupported = false;
      let latestServerList = null;
      try {
        for (const item of items) {
          const tp = cleanTopicText(item?.topic);
          if (!tp) continue;
          const canonKey = normalizePinnedTopicKey(tp);
          try {
            const res = await api("/api/super/topics/pin", {
              body: { key: canonKey, root_id: item.root_id || "", topic: tp, pinned: true },
            });
            anySucceeded = true;
            if (res && Array.isArray(res.pinned_topics)) {
              latestServerList = res.pinned_topics.slice();
            }
          } catch (err) {
            if (err && (err.status === 404 || err.status === 405 || err.status === 501)) {
              anyUnsupported = true;
              break;
            }
          }
        }
        if (!anyUnsupported && anySucceeded) {
          serverHasPinnedTopics = true;
          markPinnedTopicsMigrated();
          if (latestServerList && _topicPinSeq === seqAtStart) {
            sup.pinned_topics = latestServerList;
          } else if (latestServerList) {
            const merged = Array.isArray(sup.pinned_topics) ? sup.pinned_topics.slice() : [];
            const seen = serverPinnedTopicKeySet(merged);
            for (const entry of latestServerList) {
              const ks = extractPinnedTopicKeys(entry);
              if (!ks.length || ks.some((k) => seen.has(k))) continue;
              if (ks.some((k) => _topicPinSettledSeq.has(k) || pinnedTopicsLocal.has(k))) continue;
              for (const k of ks) seen.add(k);
              merged.push(entry);
            }
            sup.pinned_topics = merged;
          } else {
            for (const item of items) {
              const tp = cleanTopicText(item?.topic);
              if (!tp) continue;
              const canonKey = normalizePinnedTopicKey(tp);
              if (_topicPinSettledSeq.has(canonKey) || pinnedTopicsLocal.has(canonKey)) continue;
              applySingleTopicPinToServerList(extractPinnedTopicKeys(item), tp, true);
            }
          }
          syncPinnedTopicsFallbackFromState();
          if (typeof invalidateCollieThreadsMenu === "function") invalidateCollieThreadsMenu();
          if (typeof renderCollieThreadsMenu === "function") renderCollieThreadsMenu();
          if (typeof syncTopicStageUI === "function") syncTopicStageUI();
        }
      } finally {
        _pinnedTopicsMigrating = false;
        _pinnedTopicsMigrationPromise = null;
      }
    })();
    _pinnedTopicsMigrationPromise = p;
    return p;
  }
  function reconcileNotebookPinnedTopics(rawList, opts = {}) {
    if (!Array.isArray(rawList) || _pinnedTopicsMigrating) return false;
    const prevFp = pinnedTopicsFingerprint();
    const finishReconcile = () => {
      const changed = pinnedTopicsFingerprint() !== prevFp;
      if (!changed) return false;
      if (typeof invalidateCollieThreadsMenu === "function") invalidateCollieThreadsMenu({ keepDomSig: true });
      if (!opts.skipRender && typeof renderCollieThreadsMenu === "function") renderCollieThreadsMenu();
      if (!opts.skipRender && typeof syncTopicStageUI === "function") syncTopicStageUI();
      return true;
    };
    if (rawList.length > 0) {
      serverHasPinnedTopics = true;
      markPinnedTopicsMigrated();
      sup.pinned_topics = rawList.slice();
      syncPinnedTopicsFallbackFromState();
      return finishReconcile();
    }
    if (isPinnedTopicsMigrated()) {
      serverHasPinnedTopics = true;
      sup.pinned_topics = [];
      syncPinnedTopicsFallbackFromState();
      return finishReconcile();
    }
    const legacy = loadCommittedPinnedTopicsFallback();
    const toMigrate = resolveLegacyMigratableTopics(legacy, sup);
    if (toMigrate.length > 0) {
      migrateLegacyPinnedTopics(toMigrate);
      return true;
    }
    serverHasPinnedTopics = true;
    markPinnedTopicsMigrated();
    sup.pinned_topics = [];
    syncPinnedTopicsFallbackFromState();
    return finishReconcile();
  }
  function topicCandidatePinKeys(th) {
    const keys = [];
    const push = (v) => {
      if (typeof v !== "string") return;
      const low = v.trim().toLowerCase();
      if (low && !keys.includes(low)) keys.push(low);
    };
    const rawTopic = typeof th?.topic === "string" ? th.topic : "";
    const lowTopic = normalizePinnedTopicKey(rawTopic);
    const tokTopic = th?.topicKey || normalizePinnedTopicToken(rawTopic);
    if (lowTopic) { push(lowTopic); push("topic:" + lowTopic); push("t:" + lowTopic); }
    if (tokTopic) { push(tokTopic); push("topic:" + tokTopic); push("t:" + tokTopic); }
    const rid = typeof th?.rootId === "string" ? th.rootId.trim() : "";
    if (rid) { push(rid); push("root:" + rid); push("r:" + rid); }
    const pk = typeof th?._pinKey === "string" ? th._pinKey.trim() : "";
    if (pk) push(pk);
    return keys;
  }
  function serverPinnedTopicKeySet(list = sup?.pinned_topics) {
    const set = new Set();
    if (!Array.isArray(list)) return set;
    for (let i = 0; i < list.length; i++) {
      for (const k of extractPinnedTopicKeys(list[i])) set.add(k);
    }
    return set;
  }
  function isTopicRowPinned(th, srvTopic = null, srvPinSet = null) {
    const cands = topicCandidatePinKeys(th);
    if (!cands.length) return false;
    for (const loc of pinnedTopicsLocal.values()) {
      if (cands.some((k) => loc.keys.includes(k))) return !!loc.pinned;
    }
    if (serverHasPinnedTopics) {
      const set = srvPinSet || serverPinnedTopicKeySet();
      return cands.some((k) => set.has(k));
    }
    if (srvTopic && srvTopic.pinned === true) return true;
    const fb = loadPinnedTopicsFallback();
    for (let i = 0; i < fb.length; i++) {
      const ks = extractPinnedTopicKeys(fb[i]);
      if (cands.some((k) => ks.includes(k))) return true;
    }
    return false;
  }
  function pinnedTopicsFingerprint() {
    const srv = serverHasPinnedTopics && Array.isArray(sup?.pinned_topics)
      ? sup.pinned_topics.map((x) => extractPinnedTopicKeys(x).join(",")).join("|")
      : "";
    const loc = pinnedTopicsLocal.size
      ? [...pinnedTopicsLocal.entries()].map(([k, v]) => `${k}:${v.pinned ? 1 : 0}`).sort().join("|")
      : "";
    const fb = !serverHasPinnedTopics
      ? loadPinnedTopicsFallback().map((x) => extractPinnedTopicKeys(x).join(",")).join("|")
      : "";
    return `${serverHasPinnedTopics ? 1 : 0};${srv};${loc};${fb}`;
  }
