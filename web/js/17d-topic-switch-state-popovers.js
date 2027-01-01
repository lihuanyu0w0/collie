  // ───────────────────────────── In-place Topic Filter (.topic-crumb soft-pill switcher)
  const [tsbEl, tcTrackRawEl, tcThumbEl, tcMainBtn, tcMainSep, tcHeadActsEl, tsbMobBackBtn, tsbTitleBtn, tsbRenameForm, tsbTitleInput, tsbRenameErrEl, tsbMoreBtn, tsbMoreMenu, tsbMoreList, tsbActPinBtn, tsbActRenameBtn, tsbActSep, tsbActCloseBtn] = [
    "topic-crumb", "tc-track", "tc-thumb", "tc-main-btn", "tc-main-sep", "tc-head-acts", "tsb-mob-back", "tsb-title", "tsb-rename-form", "tsb-title-input", "tsb-rename-err", "tsb-more-btn", "tsb-more-menu", "tsb-more-list", "tsb-act-pin", "tsb-act-rename", "tsb-act-sep", "tsb-act-close",
  ].map((id) => $("#" + id));
  var tcTodayBtn = $("#tc-today-btn");
  var tcAnchorsEl = $("#tc-anchors");
  var tcRecentSep = $("#tc-recent-sep");
  const tcTrackEl = tcTrackRawEl || tsbEl;
  var tcCtxMenu = $("#tc-ctx-menu"), tcCtxList = $("#tc-ctx-list"), tcCtxPinBtn = $("#tc-ctx-pin"), tcCtxRenameBtn = $("#tc-ctx-rename"), tcCtxSep = $("#tc-ctx-sep"), tcCtxCloseBtn = $("#tc-ctx-close");
  var TOPBAR_MAX_PINS = 4, _tcCtxTarget = null, _tcDrag = null, _tcNoClick = 0, _tcThumbAnim = null;
  const LAST_UNPINNED_TOPIC_KEY = "collie.lastUnpinnedTopicRoot";
  const LAST_UNPINNED_TOPIC_META_KEY = "collie.lastUnpinnedTopicMeta";
  const ICON_TC_RECENT = '<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="5.5"/><path d="M8 4.8v3.3l2.1 1.3"/></svg>';
  var lastUnpinnedTopicRoot = (() => {
    try { return String((typeof localStorage !== "undefined" ? localStorage.getItem(LAST_UNPINNED_TOPIC_KEY) : "") || "").trim(); }
    catch { return ""; }
  })();
  function _normLastUnpinnedTopicMeta(raw, fallbackRoot = "") {
    if (!raw || typeof raw !== "object") return null;
    const topic = cleanTopicText(raw.topic || "");
    if (!topic) return null;
    const rootId = String(raw.rootId || fallbackRoot || "").trim();
    const title = cleanNotebookTitle(raw.title || "") || cleanTopicText(raw.title || "") || topic;
    const latestId = String(raw.latestId || rootId || "").trim();
    return { rootId, topic, title, latestId, offWindow: !!raw.offWindow };
  }
  var lastUnpinnedTopicMeta = (() => {
    if (!lastUnpinnedTopicRoot) return null;
    try {
      const raw = typeof localStorage !== "undefined" ? localStorage.getItem(LAST_UNPINNED_TOPIC_META_KEY) : "";
      if (!raw) return null;
      const parsed = _normLastUnpinnedTopicMeta(JSON.parse(raw), lastUnpinnedTopicRoot);
      return parsed && (!parsed.rootId || parsed.rootId === lastUnpinnedTopicRoot) ? parsed : null;
    } catch { return null; }
  })();
  function getLastUnpinnedTopicRoot() { return lastUnpinnedTopicRoot; }
  function getLastUnpinnedTopicMeta() { return lastUnpinnedTopicMeta ? { ...lastUnpinnedTopicMeta } : null; }
  function _sameRecentMeta(a, b) {
    if (!a && !b) return true;
    if (!a || !b) return false;
    return a.rootId === b.rootId && a.topic === b.topic && a.title === b.title && a.latestId === b.latestId && !!a.offWindow === !!b.offWindow;
  }
  function _saveLastUnpinnedTopicRoot(rootId, meta = undefined) {
    const next = String(rootId || "").trim();
    const nextMeta = next
      ? (meta === undefined
        ? (lastUnpinnedTopicMeta && lastUnpinnedTopicMeta.rootId === next ? lastUnpinnedTopicMeta : null)
        : _normLastUnpinnedTopicMeta(meta, next))
      : null;
    if (next === lastUnpinnedTopicRoot && _sameRecentMeta(nextMeta, lastUnpinnedTopicMeta)) return false;
    lastUnpinnedTopicRoot = next;
    lastUnpinnedTopicMeta = nextMeta;
    try {
      if (typeof localStorage !== "undefined") {
        if (next) {
          localStorage.setItem(LAST_UNPINNED_TOPIC_KEY, next);
          if (nextMeta) localStorage.setItem(LAST_UNPINNED_TOPIC_META_KEY, JSON.stringify(nextMeta));
          else localStorage.removeItem(LAST_UNPINNED_TOPIC_META_KEY);
        } else {
          localStorage.removeItem(LAST_UNPINNED_TOPIC_KEY);
          localStorage.removeItem(LAST_UNPINNED_TOPIC_META_KEY);
        }
      }
    } catch {}
    if (typeof scheduleSnapCacheWrite === "function") scheduleSnapCacheWrite();
    return true;
  }
  function restoreLastUnpinnedTopicRoot(rootId, meta = undefined) { return _saveLastUnpinnedTopicRoot(rootId, meta); }
  const _recentGroups = () => {
    const out = [...(sup?.topics || []), ...(sup?.threads || [])];
    const at = typeof activeThreadTopic === "function" ? activeThreadTopic() : null;
    if (at?.root_id) out.push(at);
    return out;
  };
  function _isInShownTopPins(rootId, topicKey, topPins = null) {
    const pins = Array.isArray(topPins)
      ? topPins
      : (typeof collectTopbarPinnedTopics === "function" && typeof collectNotebookTopicRows === "function"
        ? collectTopbarPinnedTopics(collectNotebookTopicRows())
        : []);
    return pins.some((p) => (rootId && p.rootId === rootId) || (topicKey && p.topicKey === topicKey));
  }
  function rememberRecentUnpinnedTopic(ctx = {}) {
    const rid = String(ctx.rootId || "").trim(), reId = String(ctx.reEntry || "").trim();
    const rawTopic = cleanTopicText(ctx.topic || (/^topic:/i.test(rid) ? rid.slice(6) : "")), tk = normalizeTopicKey(rawTopic);
    const supTopics = Array.isArray(sup?.topics) ? sup.topics : [];
    const supThreads = Array.isArray(sup?.threads) ? sup.threads : [];
    const at = typeof activeThreadTopic === "function" ? activeThreadTopic() : null;
    const findIn = (arr) => (rid && arr.find((g) => g && (g.root_id === rid || g.entry_ids?.includes?.(rid))))
      || (tk && arr.find((g) => g && normalizeTopicKey(g.topic || "") === tk))
      || (reId && arr.find((g) => g && (g.root_id === reId || g.latest_id === reId || g.entry_ids?.includes?.(reId))))
      || null;
    // Prefer sup.topics over activeThreadTopic() so a cross-window historical root_id aligns with the live sup.topics row.
    let supHit = findIn(supTopics);
    let hit = supHit || findIn(supThreads) || (at?.root_id ? findIn([at]) : null);
    if (!hit && reId) {
      const thInfo = ctx.info || (typeof computeReplyThreads === "function" ? computeReplyThreads(allKnownEntries()) : null);
      const mr = thInfo?.allMsgToRoot?.get?.(reId) || "";
      if (mr) {
        supHit = supTopics.find((g) => g && g.root_id === mr) || null;
        hit = supHit || supThreads.find((g) => g && g.root_id === mr) || thInfo?.allThreads?.get?.(mr) || null;
      }
    }
    const effRoot = String(supHit?.root_id || hit?.root_id || hit?.rootId || rid || "").trim();
    const effTopic = cleanTopicText(supHit?.topic || hit?.topic || rawTopic || ""), effTk = normalizeTopicKey(effTopic);
    if (!effRoot || !effTopic || supHit?.closed || hit?.closed || _isTopicClosedByKey(effTk) || _isInShownTopPins(effRoot, effTk)) return false;
    const effTitle = cleanNotebookTitle(supHit?.title || hit?.title || "") || cleanTopicText(supHit?.title || hit?.title || "") || effTopic;
    const effLatest = String(supHit?.latest_id || hit?.latest_id || hit?.latest?.id || effRoot).trim();
    return _saveLastUnpinnedTopicRoot(effRoot, {
      rootId: effRoot,
      topic: effTopic,
      title: effTitle,
      latestId: effLatest,
      offWindow: !supHit,
    });
  }
  function _recentMatches(ctx = {}) {
    if (!lastUnpinnedTopicRoot) return false;
    const rid = String(ctx.rootId || "").trim(), tk = normalizeTopicKey(ctx.topic || "");
    if (rid && rid === lastUnpinnedTopicRoot) return true;
    if (!tk) return false;
    if (/^topic:/i.test(lastUnpinnedTopicRoot) && normalizeTopicKey(lastUnpinnedTopicRoot.slice(6)) === tk) return true;
    if (lastUnpinnedTopicMeta?.topic && normalizeTopicKey(lastUnpinnedTopicMeta.topic) === tk) return true;
    const hit = _recentGroups().find((g) => g && g.root_id === lastUnpinnedTopicRoot);
    return !!(hit && normalizeTopicKey(hit.topic || "") === tk);
  }
  function clearLastUnpinnedTopicIfMatch(ctx = {}) { return _recentMatches(ctx) ? _saveLastUnpinnedTopicRoot("") : false; }
  function migrateLastUnpinnedTopicRoot(fromRoot, toRoot, nextTopic = "") {
    const from = String(fromRoot || "").trim(), to = String(toRoot || "").trim();
    if (!lastUnpinnedTopicRoot || !from) return false;
    const cleanNext = cleanTopicText(nextTopic || ""), tk = normalizeTopicKey(cleanNext);
    const matched = lastUnpinnedTopicRoot === from || (!!tk && _recentMatches({ rootId: from, topic: cleanNext }));
    if (!matched) return false;
    if (cleanNext && (_isInShownTopPins(to || from, tk) || _isTopicClosedByKey(tk))) return _saveLastUnpinnedTopicRoot("");
    if (!to) return false;
    const supTopics = Array.isArray(sup?.topics) ? sup.topics : [];
    const supHit = supTopics.find((g) => g && (g.root_id === to || (tk && normalizeTopicKey(g.topic || "") === tk))) || null;
    const effRoot = String(supHit?.root_id || to).trim();
    const effTopic = cleanTopicText(supHit?.topic || cleanNext || lastUnpinnedTopicMeta?.topic || "");
    const effTitle = cleanNotebookTitle(supHit?.title || "") || cleanTopicText(supHit?.title || "") || (cleanNext || lastUnpinnedTopicMeta?.title || effTopic);
    const effLatest = String(supHit?.latest_id || lastUnpinnedTopicMeta?.latestId || effRoot).trim();
    return _saveLastUnpinnedTopicRoot(effRoot, effTopic ? {
      rootId: effRoot,
      topic: effTopic,
      title: effTitle || effTopic,
      latestId: effLatest,
      offWindow: !supHit && !!lastUnpinnedTopicMeta?.offWindow,
    } : null);
  }
  var _tcItemAnims = new Map(), _tcFlipToken = 0, _tcHideGen = 0, _tcHideTimer = 0, _justExitedStageRename = false, _stageRenameGen = 0, _notesRenameGen = 0;
  const TOPIC_RENAME_MAX_RUNES = 40, TD_AUTO_PAGE_COOLDOWN_MS = 350, TOPIC_SLICE_LRU_MAX = 8, TOPIC_PENDING_SOFT_MS = 150, TOPIC_INIT_TAIL = 20, TOPIC_TAIL_STEP = 20;
  var _threadTopicDetail = null, _topicFilterSavedMainPos = null, _topicFilterFallbackTopic = "", tdOpenSeq = 0, tdLoadingRoot = false, tdPageBusy = "", tdPageError = "", tdPageNoProgress = "", tdPageLastTriggerAt = 0, _tdLoadLock = { rootSeq: 0, rootTriedKey: "", pageSeq: 0 }, tdTopicRevisionReload = null, tdTopicRevisionReloadGen = 0, tsbRenameState = null, topicMergePending = null, topicMergeHintEl = null, topicRenameBusy = false, topicCloseBusy = false;
  var pendingTopicSwitch = null, _topicHiddenHead = 0, _tsbUiSig = "", _deferredMenuTimer = 0;
  var _topicSliceLRU = new Map(), _topicScrollPos = new Map();
  const focusNS = (el) => el?.focus?.({ preventScroll: true });
  const stopEv = (e) => { e.preventDefault(); e.stopPropagation(); };

  const _tsbHasNativeFocusGroup = typeof HTMLElement !== "undefined" && "focusGroup" in HTMLElement.prototype;
  const _tsbSupportsAnchorCSS = () => typeof CSS !== "undefined" && typeof CSS.supports === "function" && CSS.supports("position-area", "block-end");

  const topicDisp = (v) => cleanTopicText(typeof extractPinnedTopicDisplay === "function" ? extractPinnedTopicDisplay(v) : v);
  function clearTopicSliceLRU() { _topicSliceLRU.clear(); }
  function tsLRUDel(rootId = "", topicKey = "") {
    const tk = normalizeTopicKey(topicKey);
    if (!rootId && !tk) { _topicSliceLRU.clear(); return; }
    for (const [k, r] of [..._topicSliceLRU]) if ((rootId && k === rootId) || (tk && r.topicKey === tk)) _topicSliceLRU.delete(k);
  }
  function patchTopicSliceLRUEntry(id, patch) {
    if (!id || !_topicSliceLRU.size) return;
    for (const r of _topicSliceLRU.values()) {
      const i = r.entries.findIndex((e) => e?.id === id);
      if (i >= 0) { r.entries = r.entries.slice(); r.entries[i] = { ...r.entries[i], ...patch }; }
    }
  }
  function tsLRUSave(detail, entries) {
    const t = detail?.topic;
    if (!t?.root_id || !entries?.length) return;
    _topicSliceLRU.delete(t.root_id);
    _topicSliceLRU.set(t.root_id, { rootId: t.root_id, topicKey: normalizeTopicKey(t.topic || ""), revision: detail.revision ?? (sup?.chat_revision || 0), topic: { ...t }, entries: entries.slice() });
    while (_topicSliceLRU.size > TOPIC_SLICE_LRU_MAX) _topicSliceLRU.delete(_topicSliceLRU.keys().next().value);
  }
  function tsLRUSaveActive() {
    const t = activeThreadTopic();
    if (!t?.root_id) return;
    const ids = new Set(t.entry_ids || []), m = new Map();
    for (const e of [...tdEntries, ...(sup?.entries || [])]) if (e?.id && (!ids.size || ids.has(e.id)) && !m.has(e.id)) m.set(e.id, e);
    if (m.size) tsLRUSave(_threadTopicDetail, [...m.values()]);
  }
  function tsLRUGet(rootId, fallbackTopic = "", focusMsgId = "") {
    if (!_topicSliceLRU.size) return null;
    const rev = sup?.chat_revision || 0, tk = normalizeTopicKey(fallbackTopic);
    let key = rootId && _topicSliceLRU.has(rootId) ? rootId : "";
    if (!key && tk) for (const [k, r] of _topicSliceLRU) if (r.topicKey === tk) { key = k; break; }
    const rec = key ? _topicSliceLRU.get(key) : null;
    if (!rec || rec.revision !== rev) { if (key) _topicSliceLRU.delete(key); return null; }
    const supById = new Map((sup?.entries || []).map((e) => [e?.id, e]));
    if (focusMsgId && /^e\d+$/.test(focusMsgId) && !supById.has(focusMsgId) && !rec.entries.some((e) => e?.id === focusMsgId)) return null;
    const live = (sup?.topics || []).find((t) => t && (t.root_id === rec.rootId || (rec.topicKey && normalizeTopicKey(t.topic) === rec.topicKey)))
      || (sup?.threads || []).find((t) => t?.root_id === rec.rootId);
    if (live?.latest_id && entryIdNum(live.latest_id) > entryIdNum(rec.topic.latest_id)) {
      const ok = !!(live.entry_ids?.includes(rec.topic.latest_id) && live.entry_ids.includes(live.latest_id) && (!sup.earlier || supById.has(rec.topic.latest_id))
        && live.entry_ids.every((id) => entryIdNum(id) <= entryIdNum(rec.topic.latest_id) || supById.has(id)));
      if (!ok) return null;
    }
    _topicSliceLRU.delete(key); _topicSliceLRU.set(key, rec);
    return rec;
  }
  const _nbTopicHosts = () => [thPopList].filter(Boolean);
  var _nbLoadingActive = false;
  function setNbLoading(rootId = "", fallbackTopic = "") {
    if (!rootId && !fallbackTopic && !_nbLoadingActive) return;
    const hosts = _nbTopicHosts();
    if (!hosts.length) { _nbLoadingActive = false; return; }
    if (_nbLoadingActive) {
      for (const h of hosts) for (const el of h.querySelectorAll?.(".th-pop-item.is-loading") || []) el.classList.remove("is-loading");
      _nbLoadingActive = false;
    }
    if (!rootId && !fallbackTopic) return;
    const tk = normalizeTopicKey(fallbackTopic);
    for (const h of hosts) for (const el of h.querySelectorAll?.(".th-pop-item[data-th-pick]") || []) {
      if ((rootId && el.dataset?.thPick === rootId) || (tk && normalizeTopicKey(el.dataset?.thTopic || "") === tk)) {
        el.classList.add("is-loading");
        _nbLoadingActive = true;
        return;
      }
    }
  }
  function syncNbActiveCls(rootId = "") {
    for (const h of _nbTopicHosts()) for (const el of h.querySelectorAll?.(".th-pop-item[data-th-pick]") || []) {
      const on = !!rootId && el.dataset?.thPick === rootId;
      el.classList.toggle("active", on); el.setAttribute?.("aria-pressed", on ? "true" : "false");
      el.closest?.(".th-row-wrap")?.classList?.toggle("is-active", on);
    }
  }
  function scheduleDeferredThreadsMenuRender() {
    if (!_deferredMenuTimer) _deferredMenuTimer = setTimeout(() => { _deferredMenuTimer = 0; renderCollieThreadsMenu(); }, 0);
  }
  var _tfAnims = new Map();
  var _tfAltSeq = 0;
  function _tfResolveSlotIndex(target) {
    if (!target || target.type === "main") return 0;
    if (target.type === "today") return 1;
    const rootId = String(target.rootId || "").trim();
    const tk = typeof normalizeTopicKey === "function" ? normalizeTopicKey(target.topic || "") : String(target.topic || "").trim().toLowerCase();
    // 1. Prefer live #tc-track pill order when available (exact left-to-right visual order).
    const track = typeof tcTrackEl !== "undefined" ? tcTrackEl : null;
    if (track?.children?.length) {
      let idx = 0;
      let maxIdx = 1;
      for (const ch of track.children) {
        if (!ch || ch.hidden || !ch.classList?.contains?.("tc-seg-item")) continue;
        if (ch.classList.contains("tc-pin-item")) {
          const curIdx = Math.max(idx, 2);
          if (curIdx > maxIdx) maxIdx = curIdx;
          const chRoot = String(ch.dataset?.tcRoot || "").trim();
          const chTk = typeof normalizeTopicKey === "function" ? normalizeTopicKey(ch.dataset?.tcTopic || "") : String(ch.dataset?.tcTopic || "").trim().toLowerCase();
          if ((rootId && chRoot === rootId) || (tk && chTk && chTk === tk)) return curIdx;
          idx = curIdx + 1;
        } else if (ch === (typeof tcMainBtn !== "undefined" ? tcMainBtn : null)) {
          idx = Math.max(idx, 1);
        } else if (ch === (typeof tcTodayBtn !== "undefined" ? tcTodayBtn : null)) {
          idx = Math.max(idx, 2);
        } else {
          idx++;
        }
      }
      // Target not yet mounted in #tc-track (new/unpinned temp topic): always enters from the right.
      return Math.max(maxIdx + 1, idx, 2);
    }
    // 2. Fallback logical order: main (0) -> today (1) -> pinned (2..N) -> unpinned/new (100).
    if (typeof topbarPinnedItems === "function") {
      try {
        const pins = topbarPinnedItems();
        if (Array.isArray(pins)) {
          const pIdx = pins.findIndex((p) => (rootId && p?.rootId === rootId) || (tk && p?.topicKey === tk));
          if (pIdx >= 0) return 2 + pIdx;
        }
      } catch {}
    }
    return 100;
  }
  function _tfResolveDir(from, to) {
    if (!from || !to) return "";
    if (from.type === to.type) {
      if (from.type !== "topic") return "";
      const fr = String(from.rootId || "").trim(), tr = String(to.rootId || "").trim();
      if (fr && tr && fr === tr) return "";
    }
    const fromIdx = _tfResolveSlotIndex(from);
    const toIdx = _tfResolveSlotIndex(to);
    if (toIdx > fromIdx) return "next";
    if (toIdx < fromIdx) return "prev";
    if (from.type === "topic" && to.type === "topic") return "next";
    return "";
  }
  function cancelTfAnim(box = $("#super-thread")) {
    if (!box) return;
    const st = _tfAnims.get(box);
    if (st) {
      _tfAnims.delete(box);
      if (st.t) clearTimeout(st.t);
      if (st.onEnd) {
        box.removeEventListener?.("animationend", st.onEnd);
        box.removeEventListener?.("animationcancel", st.onEnd);
      }
    }
    box.classList?.remove?.("is-tf-prep", "is-tf-enter", "is-tf-next", "is-tf-prev", "is-tf-swap", "is-tf-exit");
    if (box.dataset) { delete box.dataset.tf; delete box.dataset.tfAlt; }
  }
  function playTfAnim(box, dir = "next", opts = null) {
    if (!box || (dir !== "next" && dir !== "prev")) return false;
    cancelTfAnim(box);
    if (opts?.immediate) return false;
    if (typeof gmLive === "function" && !gmLive()) return false;
    if (typeof isMobNavAnimating === "function" && isMobNavAnimating(box)) return false;
    const isMob = typeof narrow === "function" && narrow();
    const dur = isMob ? 190 : 200;
    const alt = (_tfAltSeq++ & 1) ? "1" : "0";
    if (box.dataset) {
      box.dataset.tf = dir;
      if (alt === "1") box.dataset.tfAlt = "1";
      else delete box.dataset.tfAlt;
    }
    box.classList?.add?.("is-tf-enter", dir === "prev" ? "is-tf-prev" : "is-tf-next");
    const animName = dir === "prev"
      ? (alt === "1" ? "tf-slide-prev-b" : "tf-slide-prev")
      : (alt === "1" ? "tf-slide-next-b" : "tf-slide-next");
    const st = { t: 0, onEnd: null, dir };
    st.onEnd = (ev) => {
      if (_tfAnims.get(box) !== st) return;
      if (ev && ev.target && ev.target !== box) return;
      if (ev?.animationName && ev.animationName !== animName) return;
      cancelTfAnim(box);
    };
    box.addEventListener?.("animationend", st.onEnd);
    box.addEventListener?.("animationcancel", st.onEnd);
    st.t = setTimeout(() => { if (_tfAnims.get(box) === st) cancelTfAnim(box); }, dur + 80);
    _tfAnims.set(box, st);
    return true;
  }
  function clearPendingTopicSwitch(opts) {
    const sw = pendingTopicSwitch;
    if (!sw) return null;
    if (sw.softTimer) clearTimeout(sw.softTimer);
    pendingTopicSwitch = null;
    if (sw.triedKey) tdRootFetchTried.delete(sw.triedKey);
    let lockChanged = false;
    if (opts?.cancel) {
      tdOpenSeq++;
      if (typeof releaseStaleTopicLoadLocks === "function") lockChanged = releaseStaleTopicLoadLocks({ restoreError: true });
    }
    const hadSkel = !!sw.skelEl;
    if (hadSkel) sw.skelEl.remove?.();
    const restoreScroll = !opts?.skipScrollRestore && sw.st >= 0;
    if (hadSkel || restoreScroll) {
      const box = $("#super-thread");
      if (hadSkel) box?.classList?.remove?.("is-tf-pending");
      if (restoreScroll && box?.parentElement && box.parentElement.scrollTop !== sw.st) box.parentElement.scrollTop = sw.st;
    }
    setNbLoading();
    if ((lockChanged || ((opts?.resync || opts?.cancel) && sw.dirty)) && view === "collie") renderSuper({ noEnterAnim: true });
    const snap = sw.snap || (sw.st >= 0 ? { atBottom: false, scrollTop: sw.st } : null);
    if (snap && hadSkel) snap._hadSkel = true;
    return snap;
  }
  function armPendingTopicSwitch(seq, rootId, fallbackTopic, prev, meta = null) {
    const sw = {
      seq, rootId, fallbackTopic, prevRoot: prev, softTimer: 0, st: -1, snap: null,
      rawRootId: meta?.rawRootId || rootId,
      focusMsgId: meta?.focusMsgId || "",
      triedKey: meta?.triedKey || "",
      skipHash: !!meta?.skipHash,
    };
    pendingTopicSwitch = sw;
    setNbLoading(rootId, fallbackTopic);
    sw.softTimer = setTimeout(() => {
      if (pendingTopicSwitch !== sw || seq !== tdOpenSeq) return;
      sw.softTimer = 0;
      const box = view === "collie" && !$("#v-collie")?.classList?.contains?.("is-parked") ? $("#super-thread") : null;
      if (!box) return;
      if (box.parentElement?.clientHeight > 0) {
        sw.st = box.parentElement.scrollTop;
        sw.snap = typeof captureColliePos === "function" ? captureColliePos(box.parentElement) : null;
      }
      const sk = mkTopicEl("div", "thread-skel tf-skel", "", { role: "status", "aria-busy": "true", "aria-label": tx("topic.loadingSlice") });
      for (const g of [[28, 86, 72, 54], [38, 80, 48], [22, 68, 36]]) {
        const row = mkTopicEl("div", "tf-skel-g");
        g.forEach((w, i) => {
          const b = mkTopicEl("div", i ? "sk a" : "sk user");
          b.style?.setProperty?.("width", w + "%");
          row.appendChild(b);
        });
        sk.appendChild(row);
      }
      box.appendChild(sw.skelEl = sk);
      box.classList?.add?.("is-tf-pending");
    }, TOPIC_PENDING_SOFT_MS);
    return () => seq === tdOpenSeq && pendingTopicSwitch === sw;
  }
  function clearStageTransient() {
    closeTsbMoreMenu();
    closeTcCtxMenu();
    closeMsgMoreMenu();
    if (tsbRenameState) cancelStageTitleRename({ skipSync: true });
    if (topicMergePending?.surface === "stage") hideTopicMergeBar("stage");
    tdTopicRevisionReload = null;
    if (typeof pendingTopicRenameAnchor !== "undefined") pendingTopicRenameAnchor = null;
  }
  function activeThreadTopic() {
    return _threadTopicDetail?.revision === (sup?.chat_revision || 0) ? _threadTopicDetail.topic : null;
  }
  function resetTopicPaging() {
    _threadTopicDetail = null;
    tdLoadingRoot = false;
    tdPageBusy = tdPageError = tdPageNoProgress = "";
    if (typeof _tdLoadLock !== "undefined") { _tdLoadLock.rootSeq = 0; _tdLoadLock.rootTriedKey = ""; _tdLoadLock.pageSeq = 0; }
    tdPageLastTriggerAt = 0;
    _topicHiddenHead = 0;
  }
  function releaseStaleTopicLoadLocks(opts = null) {
    let changed = false;
    const lk = typeof _tdLoadLock !== "undefined" ? _tdLoadLock : null;
    if (tdLoadingRoot && (!lk || lk.rootSeq !== tdOpenSeq)) {
      tdLoadingRoot = false;
      if (lk) {
        lk.rootSeq = 0;
        if (lk.rootTriedKey) { tdRootFetchTried.delete(lk.rootTriedKey); lk.rootTriedKey = ""; }
      }
      changed = true;
      if (opts?.restoreError && activeThreadRoot && !activeThreadTopic()) {
        const th = typeof resolveActiveTopicThread === "function" ? resolveActiveTopicThread() : null;
        if (th && hasTopicSliceMissing(th) && !tdPageError) tdPageError = "before";
      }
    }
    if (tdPageBusy && (!lk || lk.pageSeq !== tdOpenSeq)) {
      tdPageBusy = "";
      if (lk) lk.pageSeq = 0;
      changed = true;
    }
    return changed;
  }
  function resolveActiveTopicThread(knownInfo = null) {
    return activeThreadRoot ? (resolveThread(knownInfo || computeReplyThreads(allKnownEntries()), activeThreadRoot, activeThreadAnchor || activeThreadRoot) || null) : null;
  }
  var _topicFilterHashSynced = false;
  function syncTopicFilterHash(rootId) {
    if (view !== "collie" || typeof replaceHash !== "function") { _topicFilterHashSynced = false; return; }
    const isSyn = typeof rootId === "string" && /^topic:/i.test(rootId);
    const hashVal = isSyn
      ? (cleanTopicText((typeof activeThreadTopic === "function" ? activeThreadTopic()?.topic : "") || (typeof _topicFilterFallbackTopic === "string" ? _topicFilterFallbackTopic : "") || rootId.slice(6)) || rootId)
      : rootId;
    const target = hashVal ? `#/collie?topic=${encodeURIComponent(hashVal)}` : "#/collie";
    if (location.hash !== target) replaceHash(target);
    _topicFilterHashSynced = !!hashVal && location.hash === target;
    if (typeof narrow === "function" && narrow() && typeof booted !== "undefined" && booted && typeof saveMobileLastRoute === "function") saveMobileLastRoute(target);
  }
  const _isPopOpen = (el) => { if (!el) return false; try { if (el.matches?.(":popover-open")) return true; } catch {} return !!el.classList?.contains?.("is-open"); };
  const _hidePop = (el) => { if (!el) return; try { if (el.matches?.(":popover-open")) el.hidePopover?.(); } catch {} el.classList?.remove?.("is-open"); };
  const _showPop = (el, src) => { try { el.showPopover?.(src ? { source: src } : undefined); } catch { try { el.showPopover?.(); } catch {} } if (!el.matches?.(":popover-open")) el.classList?.add?.("is-open"); };
  function isTsbMoreOpen() { return _isPopOpen(tsbMoreMenu); }
  function closeTsbMoreMenu(opts = {}) {
    if (!tsbMoreMenu) return;
    const wasOpen = isTsbMoreOpen();
    _hidePop(tsbMoreMenu);
    clearPopoverAnchorStyles?.(tsbMoreMenu);
    tsbMoreBtn?.setAttribute?.("aria-expanded", "false");
    if (wasOpen && opts.restoreFocus) focusNS(tsbMoreBtn);
  }
  function openTsbMoreMenu(opts = {}) {
    if (!tsbMoreMenu || !tsbMoreBtn) return;
    syncTopicStageUI();
    _showPop(tsbMoreMenu, tsbMoreBtn);
    if (!tsbMoreMenu.matches?.(":popover-open")) tsbMoreBtn.setAttribute("aria-expanded", "true");
    if (!_tsbSupportsAnchorCSS()) anchorPopover?.(tsbMoreMenu, tsbMoreBtn, { align: "right", gap: 6 });
    if (opts.focusFirst) focusNS(tsbMoreList?.querySelector?.(".tsb-more-item:not([hidden]):not(:disabled)"));
  }
  function isTcCtxOpen() { return _isPopOpen(tcCtxMenu); }
  const _tcResetCtx = () => {
    _tcCtxTarget = null;
    tcCtxMenu?.classList?.remove?.("is-open");
    if (!tcCtxMenu?._closePin) {
      tcCtxMenu?.style?.removeProperty?.("left");
      tcCtxMenu?.style?.removeProperty?.("top");
    }
  };
  function closeTcCtxMenu(opts = {}) {
    if (!tcCtxMenu) return;
    const wasOpen = isTcCtxOpen(), ret = opts.restoreFocus ? _tcCtxTarget?.opener : null;
    _hidePop(tcCtxMenu);
    releasePopoverClosePin?.(tcCtxMenu);
    _tcResetCtx();
    if (wasOpen && ret) focusNS(ret);
  }
  function _isTopicClosedByKey(tk) {
    if (!tk) return false;
    for (const arr of [sup?.topics, sup?.threads]) if (Array.isArray(arr)) for (const x of arr) if (x && normalizeTopicKey(x.topic) === tk) return !!x.closed;
    const at = typeof activeThreadTopic === "function" ? activeThreadTopic() : null;
    return !!(at && normalizeTopicKey(at.topic) === tk && at.closed);
  }
  function _syncTcCtxBusy() {
    if (isTcCtxOpen()) {
      if (tcCtxCloseBtn && !tcCtxCloseBtn.hidden) tcCtxCloseBtn.disabled = topicCloseBusy;
      if (tcCtxRenameBtn && !tcCtxRenameBtn.hidden) tcCtxRenameBtn.disabled = topicRenameBusy;
    }
    if (tsbActRenameBtn && !tsbActRenameBtn.hidden) tsbActRenameBtn.disabled = topicRenameBusy;
  }
  function _buildTcCtxTarget(pinBtn) {
    if (!pinBtn) return null;
    const topic = topicDisp(pinBtn.dataset?.tcTopic || ""), rootId = String(pinBtn.dataset?.tcRoot || "").trim();
    if (!topic && !(rootId && !globalThis.__collieDemo)) return null;
    const topicKey = normalizeTopicKey(topic);
    return { rootId, latestId: String(pinBtn.dataset?.tcLatest || "").trim(), topic, title: pinBtn.dataset?.tcTitle || pinBtn.title || topic, pinned: topic ? isTopicRowPinned({ rootId, topic, topicKey }) : false, closed: topic ? _isTopicClosedByKey(topicKey) : false, canRename: !!(rootId || topic), opener: pinBtn };
  }
  function openTcCtxMenu(ev, target) {
    const hasTopic = !!target?.topic, allowUntitled = !hasTopic && !!target?.rootId && !globalThis.__collieDemo;
    if (!tcCtxMenu || (!hasTopic && !allowUntitled)) return;
    closeTsbMoreMenu();
    releasePopoverClosePin?.(tcCtxMenu);
    _tcCtxTarget = target;
    if (tcCtxPinBtn) {
      tcCtxPinBtn.hidden = !hasTopic;
      if (hasTopic) tcCtxPinBtn.textContent = tx(target.pinned ? "notes.unpinTopic" : "notes.pinTopic");
    }
    if (tcCtxRenameBtn) {
      const canRen = !!target.canRename && !globalThis.__collieDemo;
      tcCtxRenameBtn.hidden = !canRen;
      if (canRen) {
        tcCtxRenameBtn.textContent = tx(hasTopic ? "topic.renameTitle" : "topic.nameTitle");
        tcCtxRenameBtn.disabled = topicRenameBusy;
      }
    }
    const canClose = hasTopic && !globalThis.__collieDemo;
    if (tcCtxSep) tcCtxSep.hidden = !canClose;
    if (tcCtxCloseBtn) {
      tcCtxCloseBtn.hidden = !canClose;
      if (canClose) {
        tcCtxCloseBtn.textContent = tx(target.closed ? "topic.reopenAction" : "topic.closeAction");
        tcCtxCloseBtn.disabled = topicCloseBusy;
        tcCtxCloseBtn.classList?.toggle?.("is-close", !target.closed);
      }
    }
    _showPop(tcCtxMenu);
    const vw = typeof innerWidth === "number" && innerWidth > 0 ? innerWidth : 1280, vh = typeof innerHeight === "number" && innerHeight > 0 ? innerHeight : 800;
    const rawX = Number(ev?.clientX) || 0, rawY = Number(ev?.clientY) || 0;
    let anchorX = rawX || 16, anchorY = rawY || 56;
    if (!rawX && !rawY && typeof target.opener?.getBoundingClientRect === "function") {
      const rect = target.opener.getBoundingClientRect();
      if (rect && (rect.width > 0 || rect.height > 0 || rect.left > 0 || rect.top > 0)) {
        anchorX = rect.left;
        anchorY = rect.bottom + 6;
      }
    }
    tcCtxMenu.style?.setProperty?.("left", `${Math.round(Math.max(8, Math.min(anchorX, vw - (tcCtxMenu.offsetWidth || 140) - 8)))}px`);
    tcCtxMenu.style?.setProperty?.("top", `${Math.round(Math.max(8, Math.min(anchorY, vh - (tcCtxMenu.offsetHeight || 112) - 8)))}px`);
    const firstItem = tcCtxList?.querySelector?.(".tsb-more-item:not([hidden]):not(:disabled)") || (hasTopic ? tcCtxPinBtn : tcCtxRenameBtn);
    if (firstItem) focusNS(firstItem);
  }
  var msgMoreMenu = $("#msg-more-menu"), _msgMoreSt = null, _msgMoreSkip = null;
  function isMsgMoreOpen() { return _isPopOpen(msgMoreMenu); }
  function _fillMsgMore(id, isMine) {
    const canDel = canDeleteChatEntry(findChatEntryById(id) || { id, role: isMine ? "user" : "collie" });
    if (!msgMoreMenu || (isMine && !canDel)) return false;
    const it = (a, ico, t, c = "") => `<button type="button" class="tsb-more-item msg-more-item${c}" role="menuitem" data-msg-more-act="${a}"${a === "delete" ? ' aria-haspopup="dialog"' : ""}>${ico}<span>${esc(t)}</span></button>`;
    msgMoreMenu.innerHTML = `<div class="tsb-more-list">${isMine ? "" : it("share", ICON_SHARE, tx("share.btnTitle"))}${!isMine && canDel ? '<hr class="tsb-more-sep">' : ""}${canDel ? it("delete", ICON_TRASH, tx("collie.deleteMessage"), " is-danger") : ""}</div>`;
    return true;
  }
  function positionMsgMoreMenu() {
    const s = _msgMoreSt;
    if (!msgMoreMenu || !s || !isMsgMoreOpen()) return;
    if (s.btn?.isConnected === false) return closeMsgMoreMenu();
    anchorPopover?.(msgMoreMenu, s.btn, { align: s.isMine ? "end" : "start", measureRect: true, useVisualViewport: true, estWidth: 156, estHeight: s.isMine ? 44 : 84 });
  }
  function closeMsgMoreMenu(opts = {}) {
    const was = isMsgMoreOpen(), s = _msgMoreSt;
    _msgMoreSt = null;
    s?.btn?.setAttribute?.("aria-expanded", "false");
    s?.acts?.classList?.remove?.("is-menu-open");
    _hidePop(msgMoreMenu); clearPopoverAnchorStyles?.(msgMoreMenu);
    if (was && opts.restoreFocus && s?.btn?.isConnected !== false) focusNS(s.btn);
  }
  function openMsgMoreMenu(btn, opts = {}) {
    const id = btn?.dataset?.msgMore || "", isMine = btn?.dataset?.msgRole === "user";
    if (!msgMoreMenu || !id || !_fillMsgMore(id, isMine)) return false;
    closeTsbMoreMenu(); closeTcCtxMenu(); closeMsgMoreMenu(); releasePopoverClosePin?.(msgMoreMenu);
    const acts = btn.closest?.(".msg-acts") || null;
    _msgMoreSt = { id, isMine, btn, acts };
    btn.setAttribute?.("aria-expanded", "true");
    acts?.classList?.add?.("is-menu-open");
    _showPop(msgMoreMenu, btn);
    positionMsgMoreMenu();
    if (opts.focusFirst) focusNS(msgMoreMenu.querySelector?.(".tsb-more-item"));
    return true;
  }
  function toggleMsgMoreMenu(btn, focusFirst = false) {
    if (_msgMoreSkip && _msgMoreSkip[0] === btn && Date.now() < _msgMoreSkip[1]) { _msgMoreSkip = null; return; }
    if (isMsgMoreOpen() && _msgMoreSt?.btn === btn) closeMsgMoreMenu();
    else openMsgMoreMenu(btn, { focusFirst });
  }
