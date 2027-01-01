  // ───────────────────────────── Today View (#today-pane · KISS 3-section daily paper)
  var todayViewActive = false;
  var todayViewDate = "";
  var pendingOpenToday = null;
  var TODAY_LIVE_KEY = "__today__";
  var _todayServerTodayYMD = "";
  var _todayData = null;
  var _todayCache = new Map();
  var _todayReqSeq = 0;
  var _todayFgPending = 0;
  var _todaySilentSeq = 0;
  var _todaySavedMainPos = null;
  var _todaySavedScrollPos = null;
  var _todayPendingRestoreTop = null;
  var _todayNeedScrollTop = false;
  var _todayRefreshTimer = 0;
  var _todayBoundaryTimer = 0;
  var _todayIdleWarmTimer = 0;
  var _todayIdleWarmIdle = 0;
  var _todayIdleWarmRAF = 0;
  var _todayBootWarmDeferred = false;
  var _todayTransTimer = 0;
  var _todayLastSig = "";
  var _todayRenderedSig = "";
  var _todayMobFetchedAt = 0;
  var _todayRecentAttnOnly = false;
  var _todayUnreadOnly = false;
  var _todayMarkAllBusy = false;
  var TODAY_SECTION_CAP = { recent: 3, done: 2, timers: 4 };
  var TODAY_STEP_SIZE = 10;
  var TD_EXPAND_MS = 220;
  var TD_COLLAPSE_MS = 200;
  var TD_ANIM_EASE = "cubic-bezier(0.22, 1, 0.36, 1)";
  var _todayExpanded = { recent: false, done: false, timers: false, quiet: false };
  var _todayExtraShown = { recent: 0, done: 0, timers: 0 };
  var _todayQuietShown = 0;
  var _todayManualLock = { recent: false, done: false, timers: false };
  var _todayManualCap = { recent: 0, done: 0, timers: 0 };
  var _todayExpandedDate = "";
  var _todayResizeTimer = 0;
  var _todayAnimState = { recent: null, done: null, timers: null, quiet: null };
  var _todayScrollAnim = null;
  var _todayNeedsBatchDepth = 0;
  var _todayNeedsBatchVal = null;
  var _todayCapsBatch = null;
  var _todayPayloadJsonCache = typeof WeakMap === "function" ? new WeakMap() : null;

  function withTodayNeedsBatch(fn) {
    _todayNeedsBatchDepth++;
    try {
      return fn();
    } finally {
      _todayNeedsBatchDepth--;
      if (_todayNeedsBatchDepth <= 0) {
        _todayNeedsBatchDepth = 0;
        _todayNeedsBatchVal = null;
        _todayCapsBatch = null;
      }
    }
  }
  function setTodayScrollTopIfNeeded(sc, targetTop, knownCurTop = -1) {
    if (!sc) return;
    const top = Math.max(0, Number(targetTop) || 0);
    if (knownCurTop >= 0 && knownCurTop === top) return;
    if (knownCurTop < 0 && (Number(sc.scrollTop) || 0) === top) return;
    sc.scrollTop = top;
  }

  function todayScroller() {
    return todayPaneEl || $("#today-pane") || null;
  }

  function getTodayCached(dateStr = "") {
    const clean = String(dateStr || "").trim();
    const reqDate = isServerTodayYMD(clean) ? "" : clean;
    const cacheKey = reqDate || TODAY_LIVE_KEY;
    return _todayCache.get(cacheKey) || (reqDate ? null : (_todayServerTodayYMD ? _todayCache.get(_todayServerTodayYMD) : null));
  }

  function getTodaySectionCaps() {
    const w = typeof window !== "undefined" ? (Number(window.innerWidth) || 0) : 0;
    const h = typeof window !== "undefined" ? (Number(window.innerHeight) || 0) : 0;
    if (w < 768) return { recent: 3, done: 2, timers: 4 };
    if (h >= 1300) return { recent: 8, done: 6, timers: 6 };
    if (h >= 900) return { recent: 5, done: 4, timers: 4 };
    return { recent: 3, done: 2, timers: 4 };
  }
  function syncTodaySectionCaps() {
    if (_todayNeedsBatchDepth > 0 && _todayCapsBatch) {
      TODAY_SECTION_CAP = _todayCapsBatch;
      return TODAY_SECTION_CAP;
    }
    TODAY_SECTION_CAP = getTodaySectionCaps();
    if (_todayNeedsBatchDepth > 0) _todayCapsBatch = TODAY_SECTION_CAP;
    return TODAY_SECTION_CAP;
  }

  var todayPaneEl = $("#today-pane");
  var todayBodyEl = $("#td-body");
  var todaySkelEl = null;
  var todayEyebrowEl = $("#td-eyebrow");
  var todayDateTitleEl = $("#td-date-title");
  var todayDateSubEl = $("#td-date-sub");
  var todayUnreadBarEl = $("#td-unread-bar");
  var todayUnreadFilterBtn = $("#td-unread-filter");
  var todayMarkAllReadBtn = $("#td-mark-all-read");
  var todayTodayBtn = $("#td-today-btn");
  var todayPrevBtn = $("#td-prev-btn");
  var todayNextBtn = $("#td-next-btn");
  var todaySecNeeds = $("#td-sec-needs");
  var todayCntNeeds = $("#td-cnt-needs");
  var todayListNeeds = $("#td-list-needs");
  var _todayNeedsSig = "";
  var _todayLastNeedsCount = -1;
  var todaySecRecent = $("#td-sec-recent");
  var todayCntRecent = $("#td-cnt-recent");
  var todayRecentAttnFilterBtn = $("#td-recent-attn-filter");
  var todayListRecent = $("#td-list-recent");
  var todayMoreRecent = $("#td-more-recent");
  var todayCollapseRecent = $("#td-collapse-recent");
  var todaySecDone = $("#td-sec-done");
  var todayCntDone = $("#td-cnt-done");
  var todayListDone = $("#td-list-done");
  var todayMoreDone = $("#td-more-done");
  var todayCollapseDone = $("#td-collapse-done");
  var todaySecTimers = $("#td-sec-timers");
  var todayCntTimers = $("#td-cnt-timers");
  var todayListTimers = $("#td-list-timers");
  var todayMoreTimers = $("#td-more-timers");
  var todayCollapseTimers = $("#td-collapse-timers");
  var todayEmptyEl = $("#td-empty");
  var todayQuietEl = $("#td-quiet");
  var todayQuietBtn = $("#td-quiet-btn");
  var todayQuietList = $("#td-quiet-list");
  var todayQuietMoreRow = $("#td-quiet-more-row");
  var todayQuietMoreBtn = $("#td-quiet-more");
  var todayQuietCollapseBtn = $("#td-quiet-collapse");
  var todayPawFootEl = $("#td-paw-foot");
  var todayAskSummaryBtn = $("#td-ask-summary-btn");
  var todayAskSummaryLbl = $("#td-ask-summary-lbl");
  var todayHeadBtnEl = $("#open-today-btn");
  var todayHeadDotEl = $("#open-today-dot");

  var ICON_TD_CHECK = `<svg class="td-ico-done" viewBox="0 0 16 16" aria-hidden="true"><path d="M3.2 8.4l3.1 3.1 6.5-6.8"/></svg>`;
  var ICON_TD_FILTER_CHECK = `<svg class="td-filter-check" viewBox="0 0 16 16" aria-hidden="true"><path d="M3.2 8.4l3.1 3.1 6.5-6.8"/></svg>`;
  var ICON_TD_LINK = `<svg class="td-art-ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M6.8 9.2l2.4-2.4M5.4 6.4L4 7.8a2.3 2.3 0 0 0 3.2 3.2l1.4-1.4M10.6 9.6L12 8.2A2.3 2.3 0 0 0 8.8 5L7.4 6.4"/></svg>`;
  var ICON_TD_QUOTE = `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 3.5v4.8A2.2 2.2 0 0 0 5.7 10.5h6.8"/><path d="M9.6 7.8L12.5 10.5 9.6 13.2"/></svg>`;
  var ICON_TD_CHEV = `<svg class="td-more-chev" viewBox="0 0 16 16" aria-hidden="true"><path d="M4.2 6.2L8 10l3.8-3.8"/></svg>`;
  var ICON_TD_PAW = `<svg class="td-paw-ico" viewBox="0 0 24 24" aria-hidden="true"><circle cx="7.4" cy="9.2" r="2.1"/><circle cx="12" cy="7.2" r="2.1"/><circle cx="16.6" cy="9.2" r="2.1"/><circle cx="19.1" cy="13.2" r="1.9"/><path d="M12 11.4c-3.1 0-5.7 2.4-5.7 5.2 0 1.8 1.3 2.9 3 2.9 1.1 0 1.8-.4 2.7-.4s1.6.4 2.7.4c1.7 0 3-1.1 3-2.9 0-2.8-2.6-5.2-5.7-5.2z"/></svg>`;

  function effectiveTodayCap(secKey) {
    const curCap = TODAY_SECTION_CAP[secKey] || 4;
    if (_todayManualLock[secKey] && !_todayExpanded[secKey] && _todayManualCap[secKey] > 0) {
      return Math.min(_todayManualCap[secKey], curCap);
    }
    return curCap;
  }
  function todayVisibleCount(secKey, total) {
    if (_todayExpanded[secKey]) return total;
    const baseCap = effectiveTodayCap(secKey);
    const extra = Math.max(0, Number(_todayExtraShown[secKey]) || 0);
    return Math.min(total, baseCap + extra);
  }
  function resetTodayExpanded(dateKey = "") {
    _todayExpanded = { recent: false, done: false, timers: false, quiet: false };
    _todayExtraShown = { recent: 0, done: 0, timers: 0 };
    _todayQuietShown = 0;
    _todayManualLock = { recent: false, done: false, timers: false };
    _todayManualCap = { recent: 0, done: 0, timers: 0 };
    _todayRecentAttnOnly = false;
    _todayUnreadOnly = false;
    _todayExpandedDate = String(dateKey || "");
  }

  function isTodayItemCoveredByReadCursor(item) {
    if (!item || typeof item !== "object" || typeof entryIdNum !== "function") return false;
    const ln = entryIdNum(item.latest_id || item.root_id);
    if (ln <= 0) return false;
    const fl = typeof topicFlNum === "function" ? topicFlNum() : 0;
    if (fl > 0 && ln <= fl) return true;
    if (typeof trCur !== "undefined" && trCur) {
      const ks = todayItemReadKeys(item);
      for (let i = 0; i < ks.length; i++) {
        if (entryIdNum(trCur[ks[i]]) >= ln) return true;
      }
      const lk = typeof cleanTopicReadKey === "function" ? cleanTopicReadKey(item.latest_id) : "";
      if (lk && entryIdNum(trCur[lk]) >= ln) return true;
    }
    return false;
  }

  function isTodayItemUnread(item) {
    if (!item || typeof item !== "object") return false;
    const raw = typeof item.unread === "boolean" ? item.unread : String(item.status || "") === "unread";
    if (!raw) return false;
    return !isTodayItemCoveredByReadCursor(item);
  }

  function countTodayUnread(data) {
    if (!data || typeof data !== "object") return 0;
    let n = 0;
    const recent = Array.isArray(data.recent) ? data.recent : [];
    const done = Array.isArray(data.done) ? data.done : [];
    for (let i = 0; i < recent.length; i++) if (isTodayItemUnread(recent[i])) n++;
    for (let i = 0; i < done.length; i++) if (isTodayItemUnread(done[i])) n++;
    return n;
  }

  function normalizeTodayUnreadFilter(data) {
    if (_todayUnreadOnly && countTodayUnread(data) <= 0) {
      _todayUnreadOnly = false;
    }
    return _todayUnreadOnly;
  }

  function orderTodayItemsForFold(items, secKey) {
    const all = Array.isArray(items) ? items : [];
    if (all.length <= effectiveTodayCap(secKey)) return all;
    let hasUnread = false;
    for (let i = 0; i < all.length; i++) {
      if (isTodayItemUnread(all[i])) { hasUnread = true; break; }
    }
    if (!hasUnread) return all;
    const unreadItems = [];
    const readItems = [];
    for (let i = 0; i < all.length; i++) {
      if (isTodayItemUnread(all[i])) unreadItems.push(all[i]);
      else readItems.push(all[i]);
    }
    return readItems.length ? unreadItems.concat(readItems) : all;
  }

  function isTodayRecentNeedsYou(item) {
    return String(item?.status || "") === "attn";
  }

  function normalizeTodayRecentAttnFilter(recent) {
    if (_todayRecentAttnOnly && !(Array.isArray(recent) && recent.some(isTodayRecentNeedsYou))) {
      _todayRecentAttnOnly = false;
    }
    return _todayRecentAttnOnly;
  }

  function resolveTodayRecentView(recent) {
    const all = Array.isArray(recent) ? recent : [];
    const attn = all.filter(isTodayRecentNeedsYou);
    const unread = all.filter(isTodayItemUnread);
    normalizeTodayRecentAttnFilter(all);
    const unreadFiltered = _todayUnreadOnly;
    const attnFiltered = !unreadFiltered && _todayRecentAttnOnly && attn.length > 0;
    const filtered = unreadFiltered || attnFiltered;
    const ordered = filtered ? (unreadFiltered ? unread : attn) : orderTodayItemsForFold(all, "recent");
    const visCount = filtered ? ordered.length : todayVisibleCount("recent", ordered.length);
    const vis = ordered.slice(0, visCount);
    let hiddenUnread = 0;
    if (!filtered && visCount < ordered.length) {
      for (let i = visCount; i < ordered.length; i++) {
        if (isTodayItemUnread(ordered[i])) hiddenUnread++;
      }
    }
    return { all, attn, unread, ordered, filtered, unreadFiltered, attnFiltered, vis, hiddenUnread };
  }

  function resolveTodayDoneView(done) {
    const all = Array.isArray(done) ? done : [];
    const unread = all.filter(isTodayItemUnread);
    const filtered = _todayUnreadOnly;
    const ordered = filtered ? unread : orderTodayItemsForFold(all, "done");
    const visCount = filtered ? ordered.length : todayVisibleCount("done", ordered.length);
    const vis = ordered.slice(0, visCount);
    let hiddenUnread = 0;
    if (!filtered && visCount < ordered.length) {
      for (let i = visCount; i < ordered.length; i++) {
        if (isTodayItemUnread(ordered[i])) hiddenUnread++;
      }
    }
    return { all, unread, ordered, filtered, vis, hiddenUnread };
  }

  function syncTodayUnreadBar(unreadCount, filtered) {
    const show = unreadCount > 0;
    if (todayUnreadBarEl) {
      todayUnreadBarEl.hidden = !show;
      todayUnreadBarEl.parentElement?.classList?.toggle?.("is-unread-hidden", !show);
    }
    if (todayUnreadFilterBtn) {
      todayUnreadFilterBtn.hidden = !show;
      todayUnreadFilterBtn.setAttribute("aria-pressed", show && filtered ? "true" : "false");
      if (!show) {
        if (todayUnreadFilterBtn.innerHTML !== "") todayUnreadFilterBtn.innerHTML = "";
      } else {
        const nextHtml = `<span class="td-filter-dot is-unread" aria-hidden="true"></span>${ICON_TD_FILTER_CHECK}<span class="td-filter-lbl">${esc(tx("today.filterUnread", "", { n: unreadCount }))}</span>`;
        if (todayUnreadFilterBtn.innerHTML !== nextHtml) todayUnreadFilterBtn.innerHTML = nextHtml;
      }
    }
    if (todayMarkAllReadBtn) {
      todayMarkAllReadBtn.hidden = !show;
      todayMarkAllReadBtn.disabled = !show || _todayMarkAllBusy;
      if (_todayMarkAllBusy && show) todayMarkAllReadBtn.setAttribute("aria-busy", "true");
      else todayMarkAllReadBtn.removeAttribute?.("aria-busy");
      const lbl = show ? tx("today.markAllRead") : "";
      if (todayMarkAllReadBtn.textContent !== lbl) todayMarkAllReadBtn.textContent = lbl;
    }
  }

  function todayItemReadKeys(item) {
    const out = [];
    const add = (raw) => {
      const k = typeof cleanTopicReadKey === "function"
        ? cleanTopicReadKey(raw)
        : String(raw || "").trim().toLowerCase();
      if (k && !out.includes(k)) out.push(k);
    };
    if (!item || typeof item !== "object") return out;
    add(item.topic);
    add(item.root_id);
    if (!out.length) add(item.latest_id);
    return out;
  }

  function collectTodayUnreadReadScope(payload) {
    const keys = [];
    const keySet = new Set();
    const entryIds = [];
    const seenEntries = new Set();
    let maxId = "";
    let maxN = 0;
    for (const list of [payload?.recent, payload?.done]) {
      if (!Array.isArray(list)) continue;
      for (let i = 0; i < list.length; i++) {
        const it = list[i];
        if (!isTodayItemUnread(it)) continue;
        const ks = todayItemReadKeys(it);
        for (let j = 0; j < ks.length; j++) {
          if (!keySet.has(ks[j])) { keySet.add(ks[j]); keys.push(ks[j]); }
        }
        for (const cand of [it.latest_id, it.root_id]) {
          const id = String(cand || "").trim();
          const n = typeof entryIdNum === "function" ? entryIdNum(id) : 0;
          if (n > 0 && !seenEntries.has(id)) { seenEntries.add(id); entryIds.push(id); }
          if (n > maxN) { maxN = n; maxId = id; }
        }
      }
    }
    return { keys, keySet, entryIds, maxId, maxN };
  }

  function clearTodayPayloadUnread(payload, scope = null) {
    if (!payload || typeof payload !== "object") return payload;
    const keySet = scope?.keySet || null;
    const maxN = Number(scope?.maxN) || 0;
    const clearList = (list) => (Array.isArray(list) ? list.map((it) => {
      if (!it || typeof it !== "object") return it;
      const wasUnread = isTodayItemUnread(it);
      if (!wasUnread && it.unread === false && String(it.status || "") !== "unread") return it;
      if (keySet) {
        const ks = todayItemReadKeys(it);
        if (!ks.some((k) => keySet.has(k))) return it;
        const itemId = String(it.latest_id || it.root_id || "").trim();
        const itemN = typeof entryIdNum === "function" ? entryIdNum(itemId) : 0;
        if (maxN > 0 && itemN > maxN) return it;
      }
      const nextStatus = String(it.status || "") === "unread" ? "active" : it.status;
      return { ...it, unread: false, status: nextStatus };
    }) : []);
    return { ...payload, recent: clearList(payload.recent), done: clearList(payload.done) };
  }

  async function markTodayAllRead() {
    if (!_todayData || _todayMarkAllBusy) return false;
    const snap = _todayData;
    const scope = collectTodayUnreadReadScope(snap);
    if (!scope.keys.length || scope.maxN <= 0) return false;
    const reqDateKey = String(snap.date || "").trim();
    _todayMarkAllBusy = true;
    if (todayMarkAllReadBtn) {
      todayMarkAllReadBtn.disabled = true;
      todayMarkAllReadBtn.setAttribute("aria-busy", "true");
    }
    try {
      const res = await api("/api/chat/read", {
        body: {
          entry_id: scope.maxId,
          topic_keys: scope.keys,
        },
      });
      if (!res || res.ok === false) {
        throw new Error(String(res?.error || tx("today.markAllReadFailed", "标记已读失败，请重试")));
      }
      if (typeof commitConfirmedTopicRead === "function") {
        commitConfirmedTopicRead(scope.maxId, scope.keys, res, scope.entryIds);
      }
      const targetPayload = (_todayData && String(_todayData.date || "").trim() === reqDateKey)
        ? _todayData
        : snap;
      const cleaned = clearTodayPayloadUnread(targetPayload, scope);
      if (reqDateKey && _todayCache.has(reqDateKey)) {
        _todayCache.set(reqDateKey, clearTodayPayloadUnread(_todayCache.get(reqDateKey), scope));
      }
      if (cleaned?.is_today && _todayCache.has(TODAY_LIVE_KEY)) {
        _todayCache.set(TODAY_LIVE_KEY, clearTodayPayloadUnread(_todayCache.get(TODAY_LIVE_KEY), scope));
      }
      if (typeof apiEtags !== "undefined") {
        apiEtags.delete("today:" + TODAY_LIVE_KEY);
        if (reqDateKey) apiEtags.delete("today:" + reqDateKey);
      }
      if (_todayData && String(_todayData.date || "").trim() === reqDateKey) {
        if (countTodayUnread(cleaned) <= 0) _todayUnreadOnly = false;
        _todayMarkAllBusy = false;
        cancelAllTodayListAnims(false);
        renderTodayView(cleaned);
      } else {
        if (cleaned?.is_today) syncTodayMobBar(cleaned);
        if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar();
      }
      return true;
    } catch (err) {
      if (typeof toast === "function") {
        toast(err?.message || tx("today.markAllReadFailed", "标记已读失败，请重试"), "attn", err?.toastOpts || null);
      }
      return false;
    } finally {
      _todayMarkAllBusy = false;
      if (todayMarkAllReadBtn) {
        todayMarkAllReadBtn.disabled = !!todayMarkAllReadBtn.hidden;
        todayMarkAllReadBtn.removeAttribute?.("aria-busy");
      }
    }
  }

  function syncTodayRecentAttnFilter(attnCount, filtered) {
    if (!todayRecentAttnFilterBtn) return;
    const show = attnCount > 0;
    todayRecentAttnFilterBtn.hidden = !show;
    todayRecentAttnFilterBtn.setAttribute("aria-pressed", show && filtered ? "true" : "false");
    if (!show) {
      if (todayRecentAttnFilterBtn.innerHTML !== "") todayRecentAttnFilterBtn.innerHTML = "";
      return;
    }
    const nextHtml = `<span class="td-filter-dot" aria-hidden="true"></span>${ICON_TD_FILTER_CHECK}<span class="td-filter-lbl">${esc(tx("today.filterNeedsYou", "", { n: attnCount }))}</span>`;
    if (todayRecentAttnFilterBtn.innerHTML !== nextHtml) todayRecentAttnFilterBtn.innerHTML = nextHtml;
  }

  var TODAY_BUILTIN_TITLE_KEYS = {
    morning_brief: "set.morningTitle",
    weekly_review: "set.weeklyTitle",
    stale_follow: "set.staleTitle",
    proactive_checkin: "set.proactiveTitle",
    dream: "set.dreamLabel",
  };

  function resolveTodaySummary(item) {
    const errKind = String(item?.error_kind || "").trim();
    if (errKind) {
      const key = `today.err.${errKind}`;
      const loc = tx(key, "");
      if (loc && loc !== key) return loc;
    }
    return String(item?.summary || "").trim();
  }

  function resolveTodayQuietTitle(item) {
    const kind = String(item?.kind || "").trim();
    const key = TODAY_BUILTIN_TITLE_KEYS[kind];
    if (key) {
      const loc = tx(key, "");
      if (loc && loc !== key) return loc;
    }
    return String(item?.title || item?.topic || item?.id || "").trim();
  }

  function resolveTodayQuietReason(item) {
    const rk = String(item?.reason_kind || "").trim();
    if (rk) {
      const key = `today.quietReason.${rk}`;
      const loc = tx(key, "");
      if (loc && loc !== key) return loc;
    }
    return String(item?.reason || "").trim();
  }

  function renderTodayQuietRow(item) {
    const timeStr = String(item?.time || "").trim();
    const name = resolveTodayQuietTitle(item);
    const reason = resolveTodayQuietReason(item);
    const key = typeof todayItemKey === "function" ? todayItemKey("quiet", item) : String(item?.id || "").trim();
    return `<li class="td-quiet-item" data-td-key="${esc(key)}">` +
      (timeStr ? `<time class="td-quiet-time">${esc(timeStr)}</time>` : "") +
      `<span class="td-quiet-name">${esc(name)}</span>` +
      (reason ? `<span class="td-quiet-reason">${esc(reason)}</span>` : "") +
    `</li>`;
  }

  function setTodayChevBtn(btn, lbl) {
    if (!btn) return;
    const text = String(lbl || "");
    const span = btn.firstElementChild;
    const chev = btn.lastElementChild;
    if (span && span.tagName === "SPAN" && chev && String(chev.tagName || "").toLowerCase() === "svg" && chev.classList?.contains("td-more-chev")) {
      if (span.textContent !== text) span.textContent = text;
      return;
    }
    btn.innerHTML = `<span>${esc(text)}</span>${ICON_TD_CHEV}`;
  }

  function clearTodayAnimStyles(el) {
    if (!el) return;
    el.classList?.remove?.("td-anim-host", "td-anim-zero", "td-anim-row-close");
    if (el.style) {
      el.style.removeProperty?.("height");
      el.style.removeProperty?.("transition");
      el.style.removeProperty?.("overflow");
      el.style.removeProperty?.("overflow-x");
      el.style.removeProperty?.("overflow-y");
      el.style.removeProperty?.("box-sizing");
      el.style.removeProperty?.("will-change");
    }
  }

  function clearTodayChildAnimClasses(listEl) {
    if (!listEl?.children) return;
    for (let i = 0; i < listEl.children.length; i++) {
      listEl.children[i]?.classList?.remove?.("td-anim-in", "td-anim-in-start", "td-anim-out", "td-anim-measure-hide");
    }
  }

  function cancelTodayScrollAnim() {
    const sa = _todayScrollAnim;
    if (!sa) return;
    _todayScrollAnim = null;
    if (sa.raf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(sa.raf);
    if (sa.sc && sa.abort && typeof sa.sc.removeEventListener === "function") {
      sa.sc.removeEventListener("wheel", sa.abort);
      sa.sc.removeEventListener("touchstart", sa.abort);
      sa.sc.removeEventListener("pointerdown", sa.abort);
    }
  }

  function detachTodayListAnim(sec, runCleanup) {
    const st = _todayAnimState[sec];
    if (!st) return;
    _todayAnimState[sec] = null;
    st.done = true;
    if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
    if (st.el && st.onEnd && typeof st.el.removeEventListener === "function") {
      st.el.removeEventListener("transitionend", st.onEnd);
      st.onEnd = null;
    }
    if (runCleanup && typeof st.finalize === "function") st.finalize();
  }

  function cancelAllTodayListAnims(runCleanup = false) {
    cancelTodayScrollAnim();
    if (typeof cancelAllTodayLiveAnims === "function") cancelAllTodayLiveAnims();
    for (const sec of ["recent", "done", "timers", "quiet"]) {
      const st = _todayAnimState[sec];
      if (!st) continue;
      const el = st.el;
      const extraEl = st.extraEl;
      detachTodayListAnim(sec, runCleanup);
      if (!runCleanup) {
        clearTodayAnimStyles(el);
        clearTodayChildAnimClasses(el);
        if (extraEl) clearTodayAnimStyles(extraEl);
      }
    }
  }

  function canAnimateTodayList(el) {
    if (!el || !el.style || !el.classList) return false;
    if (typeof document === "undefined" || document.hidden) return false;
    if (typeof prefersReducedMotion === "function" && prefersReducedMotion()) return false;
    if (typeof getComputedStyle !== "function") return false;
    if (typeof el.getBoundingClientRect !== "function") return false;
    if (typeof el.insertBefore !== "function") return false;
    const tpl = document.createElement("template");
    return !!(tpl && tpl.content);
  }

  function parseTodayHtmlNodes(html) {
    const tpl = document.createElement("template");
    tpl.innerHTML = String(html || "");
    return Array.from(tpl.content.children || []);
  }

  function todayAnimNowMs() {
    return typeof performance !== "undefined" && typeof performance.now === "function"
      ? performance.now()
      : Date.now();
  }

  function captureTodayScrollAnchor(anchorEl) {
    if (!anchorEl || typeof anchorEl.getBoundingClientRect !== "function") return null;
    const sc = todayScroller();
    if (!sc || typeof sc.getBoundingClientRect !== "function") return null;
    const scRect = sc.getBoundingClientRect();
    const anchorRect = anchorEl.getBoundingClientRect();
    const relTop = anchorRect.top - scRect.top;
    if (relTop >= 16) return null;
    const startScroll = Number(sc.scrollTop) || 0;
    return { sc, startScroll, desiredTop: Math.max(0, Math.round(startScroll + relTop - 16)) };
  }

  function stabilizeTodayCollapseScroll(anchorEl, deltaH, durMs, immediate, preAnchor = null) {
    cancelTodayScrollAnim();
    const snap = preAnchor || captureTodayScrollAnchor(anchorEl);
    if (!snap) return;
    const { sc, startScroll, desiredTop } = snap;
    const maxAfter = immediate
      ? Math.max(0, (Number(sc.scrollHeight) || 0) - (Number(sc.clientHeight) || 0))
      : Math.max(0, (Number(sc.scrollHeight) || 0) - Math.max(0, deltaH) - (Number(sc.clientHeight) || 0));
    const targetScroll = Math.max(0, Math.min(desiredTop, maxAfter));
    if (Math.abs(targetScroll - startScroll) < 2) return;
    if (immediate || typeof requestAnimationFrame !== "function" || !(durMs > 0)) {
      sc.scrollTop = targetScroll;
      return;
    }
    const startAt = todayAnimNowMs();
    const sa = { raf: 0, sc, abort: null };
    sa.abort = () => { if (_todayScrollAnim === sa) cancelTodayScrollAnim(); };
    if (typeof sc.addEventListener === "function") {
      sc.addEventListener("wheel", sa.abort, { passive: true, once: true });
      sc.addEventListener("touchstart", sa.abort, { passive: true, once: true });
      sc.addEventListener("pointerdown", sa.abort, { passive: true, once: true });
    }
    _todayScrollAnim = sa;
    const step = () => {
      if (_todayScrollAnim !== sa) return;
      const p = Math.max(0, Math.min(1, (todayAnimNowMs() - startAt) / durMs));
      const ease = 1 - Math.pow(1 - p, 4);
      sc.scrollTop = startScroll + (targetScroll - startScroll) * ease;
      if (p < 1) {
        sa.raf = requestAnimationFrame(step);
      } else {
        sc.scrollTop = targetScroll;
        cancelTodayScrollAnim();
      }
    };
    sa.raf = requestAnimationFrame(step);
  }

  function getTodaySectionCfg(sec) {
    if (!_todayData) return null;
    if (sec === "recent") {
      return {
        secEl: todaySecRecent,
        listEl: todayListRecent,
        moreBtn: todayMoreRecent,
        collapseBtn: todayCollapseRecent,
        renderRow: renderTodayRecentRow,
        items: orderTodayItemsForFold(_todayData.recent, "recent"),
      };
    }
    if (sec === "done") {
      return {
        secEl: todaySecDone,
        listEl: todayListDone,
        moreBtn: todayMoreDone,
        collapseBtn: todayCollapseDone,
        renderRow: renderTodayDoneCard,
        items: orderTodayItemsForFold(_todayData.done, "done"),
      };
    }
    if (sec === "timers") {
      return {
        secEl: todaySecTimers,
        listEl: todayListTimers,
        moreBtn: todayMoreTimers,
        collapseBtn: todayCollapseTimers,
        renderRow: renderTodayTimerRow,
        items: Array.isArray(_todayData.remaining_timers) ? _todayData.remaining_timers : [],
      };
    }
    if (sec === "quiet") {
      return {
        secEl: todayQuietEl,
        listEl: todayQuietList,
        moreRow: todayQuietMoreRow,
        moreBtn: todayQuietMoreBtn,
        collapseBtn: todayQuietCollapseBtn,
        renderRow: renderTodayQuietRow,
        items: Array.isArray(_todayData.quiet) ? _todayData.quiet : [],
      };
    }
    return null;
  }

  function animateTodayListExpand(sec, cfg, targetCount) {
    cancelTodayScrollAnim();
    const listEl = cfg.listEl;
    const items = cfg.items;
    const isQuiet = sec === "quiet";
    const wasQuietHidden = isQuiet && listEl.hidden;
    const fromH = wasQuietHidden ? 0 : listEl.getBoundingClientRect().height;
    const prevAnim = _todayAnimState[sec];
    if (prevAnim) {
      detachTodayListAnim(sec, false);
      if (prevAnim.extraEl) clearTodayAnimStyles(prevAnim.extraEl);
    }
    while (listEl.children.length > targetCount) {
      listEl.lastElementChild?.remove?.();
    }
    const revived = [];
    for (let i = 0; i < listEl.children.length; i++) {
      const ch = listEl.children[i];
      ch.classList.remove("td-anim-measure-hide", "td-anim-in-start");
      if (ch.classList.contains("td-anim-out")) revived.push(ch);
    }
    const startIdx = listEl.children.length;
    const newNodes = startIdx < targetCount
      ? parseTodayHtmlNodes(items.slice(startIdx, targetCount).map(cfg.renderRow).join(""))
      : [];
    if (newNodes.length) {
      const frag = document.createDocumentFragment();
      for (let i = 0; i < newNodes.length; i++) {
        newNodes[i].classList.add("td-anim-in-start");
        frag.appendChild(newNodes[i]);
      }
      listEl.appendChild(frag);
    }
    if (typeof stampTodayListFps === "function") stampTodayListFps(sec, listEl, items.slice(0, targetCount));
    if (wasQuietHidden) listEl.hidden = false;

    listEl.classList.remove("td-anim-zero");
    listEl.style.transition = "none";
    listEl.style.removeProperty("height");
    const toH = listEl.getBoundingClientRect().height;

    listEl.classList.add("td-anim-host");
    if (wasQuietHidden) listEl.classList.add("td-anim-zero");
    listEl.style.height = fromH.toFixed(2) + "px";
    void listEl.offsetHeight;

    const finalize = () => {
      clearTodayAnimStyles(listEl);
      clearTodayChildAnimClasses(listEl);
    };

    const heightDelta = Math.abs(toH - fromH);
    if (heightDelta < 1 && !wasQuietHidden && newNodes.length === 0 && revived.length === 0) {
      finalize();
      return;
    }

    if (isQuiet && wasQuietHidden) {
      listEl.style.transition = `height ${TD_EXPAND_MS}ms ${TD_ANIM_EASE}, margin-top ${TD_EXPAND_MS}ms ${TD_ANIM_EASE}, padding-top ${TD_EXPAND_MS}ms ${TD_ANIM_EASE}, padding-bottom ${TD_EXPAND_MS}ms ${TD_ANIM_EASE}`;
      listEl.classList.remove("td-anim-zero");
    } else {
      listEl.style.transition = `height ${TD_EXPAND_MS}ms ${TD_ANIM_EASE}`;
    }
    listEl.style.height = toH.toFixed(2) + "px";
    for (let i = 0; i < revived.length; i++) {
      revived[i].classList.remove("td-anim-out");
      revived[i].classList.add("td-anim-in");
    }
    for (let i = 0; i < newNodes.length; i++) {
      newNodes[i].classList.remove("td-anim-in-start");
      newNodes[i].classList.add("td-anim-in");
    }

    const st = { el: listEl, extraEl: null, done: false, timer: 0, onEnd: null, finalize };
    _todayAnimState[sec] = st;
    const onEnd = (ev) => {
      if (_todayAnimState[sec] !== st) return;
      if (ev && (ev.target !== listEl || ev.propertyName !== "height")) return;
      detachTodayListAnim(sec, true);
    };
    st.onEnd = onEnd;
    if (heightDelta >= 1) listEl.addEventListener("transitionend", onEnd);
    st.timer = setTimeout(() => {
      if (_todayAnimState[sec] === st) detachTodayListAnim(sec, true);
    }, TD_EXPAND_MS + 80);
  }

  function animateTodayListCollapse(sec, cfg, targetCount) {
    const listEl = cfg.listEl;
    const isQuiet = sec === "quiet";
    const moreRow = isQuiet ? cfg.moreRow : null;
    const fromH = listEl.getBoundingClientRect().height;
    const prevAnim = _todayAnimState[sec];
    if (prevAnim) {
      detachTodayListAnim(sec, false);
      if (prevAnim.extraEl && prevAnim.extraEl !== moreRow) clearTodayAnimStyles(prevAnim.extraEl);
    }
    const children = Array.from(listEl.children || []);
    const leaving = children.slice(targetCount);
    if (!isQuiet && leaving.length === 0) {
      clearTodayAnimStyles(listEl);
      clearTodayChildAnimClasses(listEl);
      return;
    }

    const preAnchor = captureTodayScrollAnchor(cfg.secEl || listEl);
    const sc = todayScroller();
    const savedScrollTop = sc ? sc.scrollTop : null;

    let toH = 0;
    if (!isQuiet) {
      listEl.style.transition = "none";
      listEl.style.removeProperty("height");
      for (let i = 0; i < leaving.length; i++) leaving[i].classList.add("td-anim-measure-hide");
      toH = listEl.getBoundingClientRect().height;
      for (let i = 0; i < leaving.length; i++) leaving[i].classList.remove("td-anim-measure-hide");
    }

    const animateMoreRow = !!(isQuiet && moreRow && !moreRow.hidden);
    const moreRowH = animateMoreRow ? moreRow.getBoundingClientRect().height : 0;

    const finalize = () => {
      if (isQuiet) {
        clearTodayAnimStyles(listEl);
        listEl.hidden = true;
        listEl.innerHTML = "";
        if (moreRow) {
          clearTodayAnimStyles(moreRow);
          moreRow.hidden = true;
        }
        if (todayQuietMoreBtn) { todayQuietMoreBtn.hidden = true; todayQuietMoreBtn.innerHTML = ""; }
        if (todayQuietCollapseBtn) { todayQuietCollapseBtn.hidden = true; todayQuietCollapseBtn.textContent = ""; }
      } else {
        while (listEl.children.length > targetCount) {
          listEl.lastElementChild?.remove?.();
        }
        clearTodayAnimStyles(listEl);
        clearTodayChildAnimClasses(listEl);
      }
    };

    const deltaH = Math.max(0, fromH - toH) + moreRowH;
    if (deltaH < 1) {
      finalize();
      return;
    }

    listEl.classList.add("td-anim-host");
    listEl.style.transition = "none";
    listEl.style.height = fromH.toFixed(2) + "px";
    if (animateMoreRow) {
      moreRow.classList.add("td-anim-host");
      moreRow.style.transition = "none";
      moreRow.style.height = moreRowH.toFixed(2) + "px";
    }
    void listEl.offsetHeight;
    if (sc && savedScrollTop !== null && sc.scrollTop !== savedScrollTop) {
      sc.scrollTop = savedScrollTop;
    }
    stabilizeTodayCollapseScroll(cfg.secEl || listEl, deltaH, TD_COLLAPSE_MS, false, preAnchor);

    for (let i = 0; i < leaving.length; i++) {
      leaving[i].classList.remove("td-anim-in", "td-anim-in-start");
      leaving[i].classList.add("td-anim-out");
    }
    if (isQuiet) {
      listEl.style.transition = `height ${TD_COLLAPSE_MS}ms ${TD_ANIM_EASE}, margin-top ${TD_COLLAPSE_MS}ms ${TD_ANIM_EASE}, padding-top ${TD_COLLAPSE_MS}ms ${TD_ANIM_EASE}, padding-bottom ${TD_COLLAPSE_MS}ms ${TD_ANIM_EASE}`;
      listEl.classList.add("td-anim-zero");
      listEl.style.height = "0px";
      if (animateMoreRow) {
        moreRow.style.transition = `height 180ms ${TD_ANIM_EASE}, opacity 140ms ease-out`;
        moreRow.classList.add("td-anim-row-close");
        moreRow.style.height = "0px";
      }
    } else {
      listEl.style.transition = `height ${TD_COLLAPSE_MS}ms ${TD_ANIM_EASE}`;
      listEl.style.height = toH.toFixed(2) + "px";
    }

    const st = { el: listEl, extraEl: animateMoreRow ? moreRow : null, done: false, timer: 0, onEnd: null, finalize };
    _todayAnimState[sec] = st;
    const onEnd = (ev) => {
      if (_todayAnimState[sec] !== st) return;
      if (ev && (ev.target !== listEl || ev.propertyName !== "height")) return;
      detachTodayListAnim(sec, true);
    };
    st.onEnd = onEnd;
    if (Math.abs(fromH - toH) >= 1) listEl.addEventListener("transitionend", onEnd);
    st.timer = setTimeout(() => {
      if (_todayAnimState[sec] === st) detachTodayListAnim(sec, true);
    }, TD_COLLAPSE_MS + 80);
  }

  function syncTodayQuietMoreControls(items, shown) {
    const needMoreRow = items.length > TODAY_STEP_SIZE;
    if (todayQuietMoreRow) {
      clearTodayAnimStyles(todayQuietMoreRow);
      todayQuietMoreRow.hidden = !needMoreRow;
    }
    if (!needMoreRow) {
      if (todayQuietMoreBtn) { todayQuietMoreBtn.hidden = true; todayQuietMoreBtn.innerHTML = ""; }
      if (todayQuietCollapseBtn) { todayQuietCollapseBtn.hidden = true; todayQuietCollapseBtn.textContent = ""; }
      return;
    }
    const remaining = Math.max(0, items.length - shown);
    if (todayQuietMoreBtn) {
      if (remaining > 0) {
        todayQuietMoreBtn.hidden = false;
        const mLbl = remaining <= TODAY_STEP_SIZE
          ? tx("today.showMore", "", { n: remaining })
          : tx("today.showMoreStep", "", { n: remaining });
        setTodayChevBtn(todayQuietMoreBtn, mLbl);
      } else {
        todayQuietMoreBtn.hidden = true;
        todayQuietMoreBtn.innerHTML = "";
      }
    }
    if (todayQuietCollapseBtn) {
      todayQuietCollapseBtn.hidden = false;
      todayQuietCollapseBtn.textContent = tx("today.showLess");
    }
  }

  function stepTodaySection(sec, dir) {
    if (!_todayData) return;
    if (typeof cancelAllTodayLiveAnims === "function") cancelAllTodayLiveAnims();
    const cfg = getTodaySectionCfg(sec);
    if (!cfg || !cfg.listEl) {
      renderTodayView(_todayData);
      return;
    }
    const items = cfg.items;
    const targetCount = todayVisibleCount(sec, items.length);
    let hiddenUnread = 0;
    if (sec === "recent" || sec === "done") {
      for (let i = targetCount; i < items.length; i++) {
        if (isTodayItemUnread(items[i])) hiddenUnread++;
      }
    }
    syncTodayMoreBtn(cfg.moreBtn, sec, items.length, cfg.collapseBtn, hiddenUnread);
    _todayRenderedSig = todayRenderSig(_todayData);
    const listEl = cfg.listEl;
    if (!canAnimateTodayList(listEl) || listEl.children.length === 0) {
      detachTodayListAnim(sec, false);
      clearTodayAnimStyles(listEl);
      const preAnchor = dir === "collapse" ? captureTodayScrollAnchor(cfg.secEl || listEl) : null;
      const vis = items.slice(0, targetCount);
      listEl.innerHTML = vis.length ? vis.map(cfg.renderRow).join("") : "";
      if (typeof stampTodayListFps === "function") stampTodayListFps(sec, listEl, vis);
      if (preAnchor) stabilizeTodayCollapseScroll(cfg.secEl || listEl, 0, 0, true, preAnchor);
      return;
    }
    if (dir === "collapse") {
      animateTodayListCollapse(sec, cfg, targetCount);
    } else {
      animateTodayListExpand(sec, cfg, targetCount);
    }
  }

  function stepTodayQuiet(quiet, dir, targetCount) {
    if (!todayQuietEl || !todayQuietBtn || !todayQuietList) return;
    if (typeof cancelAllTodayLiveAnims === "function") cancelAllTodayLiveAnims();
    const items = Array.isArray(quiet) ? quiet : [];
    if (items.length === 0) {
      syncTodayQuiet([]);
      _todayRenderedSig = todayRenderSig(_todayData);
      return;
    }
    const expanded = !!_todayExpanded.quiet;
    todayQuietEl.hidden = false;
    todayQuietBtn.setAttribute("aria-expanded", expanded ? "true" : "false");
    setTodayChevBtn(todayQuietBtn, tx("today.quietToggle", "", { n: items.length }));
    _todayRenderedSig = todayRenderSig(_todayData);
    const cfg = getTodaySectionCfg("quiet");
    if (!cfg || !canAnimateTodayList(todayQuietList) || (dir === "collapse" && todayQuietList.hidden)) {
      const preAnchor = dir === "collapse" ? captureTodayScrollAnchor(todayQuietEl) : null;
      syncTodayQuiet(items);
      if (preAnchor) stabilizeTodayCollapseScroll(todayQuietEl, 0, 0, true, preAnchor);
      return;
    }
    if (dir === "collapse") {
      animateTodayListCollapse("quiet", cfg, 0);
    } else {
      syncTodayQuietMoreControls(items, targetCount);
      animateTodayListExpand("quiet", cfg, targetCount);
    }
  }

  function syncTodayQuiet(quiet) {
    if (!todayQuietEl || !todayQuietBtn || !todayQuietList) return;
    detachTodayListAnim("quiet", false);
    clearTodayAnimStyles(todayQuietList);
    clearTodayChildAnimClasses(todayQuietList);
    if (todayQuietMoreRow) clearTodayAnimStyles(todayQuietMoreRow);
    const items = Array.isArray(quiet) ? quiet : [];
    if (items.length === 0) {
      todayQuietEl.hidden = true;
      todayQuietBtn.setAttribute("aria-expanded", "false");
      todayQuietBtn.innerHTML = "";
      todayQuietList.hidden = true;
      todayQuietList.innerHTML = "";
      if (todayQuietMoreRow) todayQuietMoreRow.hidden = true;
      if (todayQuietMoreBtn) { todayQuietMoreBtn.hidden = true; todayQuietMoreBtn.innerHTML = ""; }
      if (todayQuietCollapseBtn) { todayQuietCollapseBtn.hidden = true; todayQuietCollapseBtn.textContent = ""; }
      return;
    }
    const expanded = !!_todayExpanded.quiet;
    todayQuietEl.hidden = false;
    todayQuietBtn.setAttribute("aria-expanded", expanded ? "true" : "false");
    const lbl = tx("today.quietToggle", "", { n: items.length });
    setTodayChevBtn(todayQuietBtn, lbl);
    todayQuietList.hidden = !expanded;
    if (!expanded) {
      todayQuietList.innerHTML = "";
      if (todayQuietMoreRow) todayQuietMoreRow.hidden = true;
      if (todayQuietMoreBtn) { todayQuietMoreBtn.hidden = true; todayQuietMoreBtn.innerHTML = ""; }
      if (todayQuietCollapseBtn) { todayQuietCollapseBtn.hidden = true; todayQuietCollapseBtn.textContent = ""; }
      return;
    }
    const shown = _todayQuietShown > 0
      ? Math.min(items.length, _todayQuietShown)
      : Math.min(items.length, TODAY_STEP_SIZE);
    const visItems = items.slice(0, shown);
    todayQuietList.innerHTML = visItems.map(renderTodayQuietRow).join("");
    if (typeof stampTodayListFps === "function") stampTodayListFps("quiet", todayQuietList, visItems);
    syncTodayQuietMoreControls(items, shown);
  }

  function formatTodayCount2(n) {
    return n > 0 ? String(n).padStart(2, "0") : "";
  }

  function todayLocalYMD(d = new Date()) {
    const y = d.getFullYear();
    const m = String(d.getMonth() + 1).padStart(2, "0");
    const day = String(d.getDate()).padStart(2, "0");
    return `${y}-${m}-${day}`;
  }

  function isServerTodayYMD(d) {
    const s = String(d || "").trim();
    return !s || s === TODAY_LIVE_KEY || (!!_todayServerTodayYMD && s === _todayServerTodayYMD);
  }

  function todayDisplayAnchorYMD() {
    return _todayServerTodayYMD || todayLocalYMD();
  }

  function parseYMDLocal(ymd) {
    const m = String(ymd || "").match(/^(\d{4})-(\d{2})-(\d{2})$/);
    if (!m) return null;
    return new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
  }

  function shiftYMDLocal(ymd, deltaDays) {
    const dt = parseYMDLocal(ymd);
    if (!dt) return "";
    dt.setDate(dt.getDate() + deltaDays);
    return todayLocalYMD(dt);
  }

  function splitTodayDateParts(ymd) {
    const dt = parseYMDLocal(ymd);
    if (!dt) return { eyebrow: "", main: String(ymd || "") };
    if (curLang() === "zh") {
      const wd = ["日", "一", "二", "三", "四", "五", "六"][dt.getDay()];
      return {
        eyebrow: `${dt.getFullYear()}年${dt.getMonth() + 1}月 · 周${wd}`,
        main: `${String(dt.getMonth() + 1).padStart(2, "0")}月${String(dt.getDate()).padStart(2, "0")}日`,
      };
    }
    try {
      const mo = new Intl.DateTimeFormat("en-US", { month: "short" }).format(dt);
      const wd = new Intl.DateTimeFormat("en-US", { weekday: "short" }).format(dt);
      return {
        eyebrow: `${mo} ${dt.getFullYear()} · ${wd}`,
        main: new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric" }).format(dt),
      };
    } catch {
      return { eyebrow: "", main: String(ymd || "") };
    }
  }

  function stripTodayRichSyntax(raw) {
    return String(raw || "")
      .replace(/\[!(?:ok|info|warn|danger):([^\]]+)\]/g, "$1")
      .replace(/\*\*([^*\n]+)\*\*/g, "$1")
      .replace(/`([^`\n]+)`/g, "$1")
      .trim();
  }

  function renderTodayRichInline(raw) {
    const src = String(raw || "").trim();
    if (!src) return "";
    // Escape first (100% XSS-safe), then upgrade inline code, bold, Collie [!tone:label]
    // badges, and restrained tabular-nums metric/version tokens.
    const slots = [];
    const stash = (html) => {
      const idx = slots.length;
      slots.push(html);
      return `\x00${idx}\x00`;
    };
    let s = esc(src);
    s = s.replace(/`([^`\n]{1,60})`/g, (_, code) => stash(`<code class="td-inl-code">${code}</code>`));
    s = s.replace(/\[!(ok|info|warn|danger):([^\]\n]{1,32})\]/g, (_, tone, label) => stash(`<span class="td-inl-badge is-${tone}">${label}</span>`));
    s = s.replace(/\*\*([^*\n]{1,80})\*\*/g, (_, b) => stash(`<strong class="td-inl-strong">${b}</strong>`));
    // Subtle ink-weight emphasis on version tags (v0.5.1) and clear numeric metrics (24ms, 960 KiB, 99.9%).
    s = s.replace(/\b(v\d+\.\d+(?:\.\d+)?|\d+(?:\.\d+)?(?:\s?(?:ms|KiB|MiB|GiB|KB|MB|QPS|RPS)|%))\b/g, (m) => `<span class="td-inl-num">${m}</span>`);
    return s.replace(/\x00(\d+)\x00/g, (_, idx) => slots[Number(idx)] || "");
  }

  function formatTodayShortDate(ymd) {
    const dt = parseYMDLocal(ymd);
    if (!dt) return String(ymd || "");
    if (curLang() === "zh") {
      return `${dt.getMonth() + 1}月${dt.getDate()}日`;
    }
    try {
      return new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric" }).format(dt);
    } catch {
      return ymd;
    }
  }

  function splitFilenameParts(name) {
    const raw = String(name || "").trim();
    const dot = raw.lastIndexOf(".");
    if (dot > 0 && dot < raw.length - 1 && raw.length - dot <= 8) {
      return { stem: raw.slice(0, dot), ext: raw.slice(dot) };
    }
    return { stem: raw, ext: "" };
  }

  function artifactExtDotClass(ext) {
    const e = String(ext || "").replace(/^\./, "").toLowerCase();
    if (/^(?:md|markdown|txt|pdf|doc|docx|rtf)$/.test(e)) return "is-ok";
    if (/^(?:json|jsonl|yaml|yml|toml|csv|tsv|sql|xml)$/.test(e)) return "is-warn";
    if (/^(?:go|js|mjs|ts|tsx|py|rs|sh|css|html|vue|jsx)$/.test(e)) return "is-info";
    return "";
  }

  function renderArtifactCapsule(art) {
    const label = String(art?.name || art?.title || "").trim();
    if (!label) return "";
    const isLink = art?.kind === "link" && /^https?:\/\//i.test(String(art?.url || ""));
    if (isLink) {
      const disp = String(art.title || art.name || "").trim();
      return `<a class="td-art-chip is-link" href="${esc(art.url)}" target="_blank" rel="noopener noreferrer" data-td-url="1" title="${esc(art.url)}">${ICON_TD_LINK}<span class="td-art-name"><span>${esc(disp)}</span></span><span class="td-art-ext" aria-hidden="true">↗</span></a>`;
    }
    const fp = String(art?.path || "").trim();
    if (!fp) return "";
    const { stem, ext } = splitFilenameParts(label);
    const dotCls = artifactExtDotClass(art?.ext || ext);
    const nameHtml = ext ? `<span>${esc(stem)}</span>${esc(ext)}` : `<span>${esc(stem)}</span>`;
    return `<button type="button" class="td-art-chip is-file" data-td-file="${esc(fp)}" data-td-file-name="${esc(label)}" title="${esc(fp)}"><span class="td-art-dot${dotCls ? " " + dotCls : ""}" aria-hidden="true"></span><span class="td-art-name">${nameHtml}</span></button>`;
  }

  function renderTodayRecentRow(item) {
    const title = String(item?.title || item?.topic || item?.root_id || "").trim();
    const rawSummary = resolveTodaySummary(item);
    const plainSummary = stripTodayRichSyntax(rawSummary);
    const isErr = !!String(item?.error_kind || "").trim();
    const timeStr = String(item?.time || "").trim();
    const rootId = String(item?.root_id || "").trim();
    const latestId = String(item?.latest_id || rootId).trim();
    const topic = String(item?.topic || "").trim();
    const status = String(item?.status || "active");
    const unread = isTodayItemUnread(item);
    const quoteAria = tx("today.quoteRowAria");
    const key = typeof todayItemKey === "function" ? todayItemKey("recent", item) : (rootId || topic || latestId || title);
    let stTagHtml = "";
    if (unread && status === "unread") stTagHtml = `<span class="td-st-tag is-unread">${esc(tx("today.stUnread"))}</span>`;
    else if (status === "attn") stTagHtml = `<span class="td-st-tag is-attn">${esc(tx("today.stAttn"))}</span>`;
    else if (status === "running") stTagHtml = `<span class="td-st-tag is-running">${esc(tx("today.stRunning"))}</span>`;
    const statusCls = status === "unread" ? "" : ` is-${esc(status)}`;
    const unreadSrHtml = unread && status !== "unread" ? `<span class="visually-hidden">${esc(tx("today.stUnread"))}</span>` : "";
    return `<li class="td-stream-item${statusCls}${unread ? " is-unread" : " is-read"}" data-td-key="${esc(key)}">` +
      `<span class="td-stream-node" aria-hidden="true"></span>` +
      `<div class="td-row is-recent" role="button" tabindex="0" data-td-open="1" data-td-root="${esc(rootId)}" data-td-latest="${esc(latestId)}" data-td-topic="${esc(topic)}" data-td-title="${esc(title)}" data-td-summary="${esc(plainSummary)}">` +
        `<div class="td-row-top">` +
          `<span class="td-title-wrap">${unread ? `<span class="td-unread-dot" aria-hidden="true"></span>` : ""}<span class="td-title">${esc(title)}</span>${unreadSrHtml}${stTagHtml}</span>` +
          `<span class="td-row-meta">` +
            `<button type="button" class="td-quote-btn" data-td-quote="1" title="${esc(quoteAria)}" aria-label="${esc(quoteAria)}">${ICON_TD_QUOTE}</button>` +
            (timeStr ? `<time class="td-time">${esc(timeStr)}</time>` : "") +
          `</span>` +
        `</div>` +
        (rawSummary ? `<p class="td-summary${isErr ? " is-err" : ""}">${renderTodayRichInline(rawSummary)}</p>` : "") +
      `</div>` +
    `</li>`;
  }

  function renderTodayDoneCard(item) {
    const title = String(item?.title || item?.topic || item?.root_id || "").trim();
    const rawSummary = resolveTodaySummary(item);
    const plainSummary = stripTodayRichSyntax(rawSummary);
    const timeStr = String(item?.time || "").trim();
    const rootId = String(item?.root_id || "").trim();
    const latestId = String(item?.latest_id || rootId).trim();
    const topic = String(item?.topic || "").trim();
    const unread = isTodayItemUnread(item);
    const key = typeof todayItemKey === "function" ? todayItemKey("done", item) : (rootId || topic || latestId || title);
    const artHtml = Array.isArray(item?.artifacts) && item.artifacts.length
      ? item.artifacts.map(renderArtifactCapsule).filter(Boolean).join("")
      : "";
    return `<article class="td-done-card td-row is-done${unread ? " is-unread" : " is-read"}" data-td-key="${esc(key)}" role="button" tabindex="0" data-td-open="1" data-td-root="${esc(rootId)}" data-td-latest="${esc(latestId)}" data-td-topic="${esc(topic)}" data-td-title="${esc(title)}" data-td-summary="${esc(plainSummary)}">` +
      `<header class="td-card-head">` +
        `<span class="td-card-title-wrap">${unread ? `<span class="td-unread-dot" aria-hidden="true"></span>` : ""}<h4 class="td-card-title">${esc(title)}</h4>${unread ? `<span class="visually-hidden">${esc(tx("today.stUnread"))}</span>` : ""}</span>` +
        `<span class="td-card-meta">` +
          (timeStr ? `<time class="td-time">${esc(timeStr)}</time>` : "") +
          `<span class="td-card-check" aria-hidden="true">${ICON_TD_CHECK}</span>` +
        `</span>` +
      `</header>` +
      `<p class="td-summary td-card-summary">${rawSummary ? renderTodayRichInline(rawSummary) : ""}</p>` +
      (artHtml ? `<footer class="td-card-foot td-artifacts">${artHtml}</footer>` : "") +
    `</article>`;
  }

  function formatTimerCadence(spec) {
    const s = String(spec || "").trim();
    if (!s) return "";
    if (/^(?:at|in)\b/i.test(s) || /^\d{4}-\d{2}-\d{2}/.test(s)) return tx("today.cadenceOnce");
    return tx("today.cadenceRepeat");
  }

  function renderTodayTimerRow(tm) {
    const id = String(tm?.id || "").trim();
    const timeStr = String(tm?.time || "").trim();
    const title = String(tm?.title || tm?.topic || "").trim();
    const topic = String(tm?.topic || "").trim();
    const rootId = String(tm?.root_id || "").trim();
    const cadence = formatTimerCadence(tm?.spec);
    const key = typeof todayItemKey === "function" ? todayItemKey("timers", tm) : id;
    return `<li class="td-sched-item" data-td-key="${esc(key)}">` +
      `<button type="button" class="td-timer-row" data-td-timer="${esc(id)}" data-td-root="${esc(rootId)}" data-td-topic="${esc(topic)}">` +
        `<span class="td-sched-bar" aria-hidden="true"></span>` +
        `<time class="td-sched-time">${esc(timeStr)}</time>` +
        `<span class="td-timer-title">${esc(title)}</span>` +
        (cadence ? `<span class="td-sched-cadence">${esc(cadence)}</span>` : "") +
      `</button>` +
    `</li>`;
  }

  function formatTodayStatusSubHtml(data, recent, done, timers, needsCount = 0) {
    if (!data) return "";
    const zh = curLang() === "zh";
    const strongNum = (key, n) => esc(tx(key, "", { n })).replace(String(n), `<strong>${n}</strong>`);
    const parts = [];
    if (needsCount > 0) parts.push(strongNum("today.subNeeds", needsCount));
    if (done.length) parts.push(strongNum("today.subDone", done.length));
    if (recent.length) parts.push(strongNum("today.subRecent", recent.length));
    if (timers.length) parts.push(strongNum("today.subTimers", timers.length));
    if (parts.length) return parts.join(zh ? "，" : " · ") + (zh ? "。" : ".");
    return esc(tx(data.is_today ? "today.subQuietToday" : "today.subQuietPast"));
  }

  function normalizeTodayNeedOptions(e, p) {
    const raw = e && typeof entryConfirmOptions === "function"
      ? entryConfirmOptions(e)
      : (Array.isArray(p?.options) ? p.options : []);
    const out = [];
    for (let i = 0; i < raw.length; i++) {
      const o = raw[i];
      if (typeof o === "string") {
        const s = o.trim();
        if (s) out.push({ label: s, text: s });
      } else if (o && typeof o === "object") {
        const label = String(o.label || o.text || o.value || "").trim();
        const text = String(o.text || o.value || o.label || "").trim();
        if (label && text) out.push({ label, text });
      }
    }
    return out;
  }

  function canInlineTodayNeedOptions(e, opts) {
    if (!e) return false;
    if (!Array.isArray(opts) || opts.length < 1 || opts.length > 2) return false;
    if ((Array.isArray(e.switch_options) && e.switch_options.length > 0) || e.tone === "quota-switch") return false;
    for (let i = 0; i < opts.length; i++) {
      if (Array.from(String(opts[i].label || "")).length > 14) return false;
    }
    const rawText = String(e?.text || "").trim();
    if (rawText) {
      if (/```/.test(rawText) || /\n\s*\|.+\|/.test(rawText)) return false;
      const nonEmptyLines = rawText.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
      if (nonEmptyLines.length > 3) return false;
      const clean = typeof mobHomeCleanSnippet === "function"
        ? mobHomeCleanSnippet(rawText)
        : rawText.replace(/\s+/g, " ").trim();
      if (Array.from(rawText.replace(/```[\s\S]*?```/g, "").replace(/\s+/g, " ").trim()).length > 180) return false;
      if (!clean) return false;
    }
    return true;
  }

  function isTodayNeedEntryUnread(entryId, topic, byId) {
    const n = typeof entryIdNum === "function" ? entryIdNum(entryId) : 0;
    if (n <= 0) return false;
    const fl = typeof topicFlNum === "function" ? topicFlNum() : 0;
    const effRead = typeof effectiveReadCursorNum === "function" ? effectiveReadCursorNum() : 0;
    if (fl > 0 && n <= fl) return false;
    if (typeof trCur !== "undefined" && trCur && typeof cleanTopicReadKey === "function") {
      const tk = cleanTopicReadKey(topic);
      if (tk && entryIdNum(trCur[tk]) >= n) return false;
      const ek = cleanTopicReadKey(entryId);
      if (ek && entryIdNum(trCur[ek]) >= n) return false;
      let cur = byId?.get(entryId);
      for (let hop = 0; hop < 32 && cur?.re?.entry; hop++) {
        const pid = String(cur.re.entry).trim();
        const pk = cleanTopicReadKey(pid);
        if (pk && entryIdNum(trCur[pk]) >= n) return false;
        const parent = byId?.get(pid);
        if (!parent || (parent.role !== "user" && parent.role !== "collie")) break;
        const ptk = cleanTopicReadKey(parent.topic);
        if (ptk && entryIdNum(trCur[ptk]) >= n) return false;
        cur = parent;
      }
    }
    if (Array.isArray(sup?.topics)) {
      const tk = typeof normalizeTopicKey === "function" ? normalizeTopicKey(topic) : String(topic || "").toLowerCase();
      for (let i = 0; i < sup.topics.length; i++) {
        const tp = sup.topics[i];
        if (!tp) continue;
        const tpKey = typeof normalizeTopicKey === "function" ? normalizeTopicKey(tp.topic) : String(tp.topic || "").toLowerCase();
        if ((tk && tpKey === tk) || (tp.latest_id && tp.latest_id === entryId)) {
          if (typeof tp.unread === "boolean") return tp.unread;
        }
      }
    }
    if (Array.isArray(_todayData?.recent)) {
      for (let i = 0; i < _todayData.recent.length; i++) {
        const it = _todayData.recent[i];
        if (it && (it.latest_id === entryId || it.root_id === entryId || (topic && it.topic === topic))) {
          return isTodayItemUnread(it);
        }
      }
    }
    return effRead > 0 && n > effRead;
  }

  function collectTodayNeedsItems(now = Date.now()) {
    const useBatch = _todayNeedsBatchDepth > 0 && arguments.length === 0;
    if (useBatch && _todayNeedsBatchVal !== null) return _todayNeedsBatchVal;
    const out = [];
    const seenPane = new Set();
    const seenId = new Set();

    // 1) BLOCKED standalone stray agents in state.agents (non-Collie).
    const agents = Array.isArray(state?.agents) ? state.agents : [];
    for (let i = 0; i < agents.length; i++) {
      const a = agents[i];
      if (!a || a.ended) continue;
      if (typeof isCollieOwned === "function" ? isCollieOwned(a) : (a.name === ROUTER || (typeof isWorker === "function" && isWorker(a.name)))) continue;
      const st = typeof effectiveAgentStatus === "function" ? effectiveAgentStatus(a) : String(a.status || "");
      if (st !== "blocked") continue;
      if (typeof isAgentPendingAskVisible === "function" && !isAgentPendingAskVisible(a)) continue;
      const paneId = String(a.pane_id || a.id || "").trim();
      if (!paneId || seenPane.has(paneId)) continue;
      seenPane.add(paneId);
      const askObj = typeof pqAsksMap === "function" ? pqAsksMap().get(paneId)?.a : null;
      const dlg = askObj && typeof readDialog === "function" ? readDialog(askObj.question) : null;
      const loc = a.cwd && typeof tilde === "function" ? tilde(a.cwd) : String(a.cwd || "");
      const sum = String(dlg?.q || "").replace(/\s+/g, " ").trim() || loc;
      const atMs = typeof toValidTs === "function" ? toValidTs(a.updated || a.created_at) : (+new Date(a.updated || a.created_at || 0) || 0);
      out.push({
        id: "stray-p:" + paneId,
        kind: "stray-pane",
        paneId,
        title: typeof title === "function" ? title(a) : String(a.name || paneId),
        tag: tx("today.strayBlockedTag", "散养 · 等你确认"),
        summary: sum,
        cue: atMs && typeof formatCompactElapsed === "function" ? formatCompactElapsed(atMs, now) : "",
      });
    }

    // 2) BLOCKED live external stray sessions in ext (outside herdr).
    let filter = null;
    const extList = Array.isArray(ext) ? ext : [];
    for (let i = 0; i < extList.length; i++) {
      const e = extList[i];
      if (!e || !e.live || e.status !== "blocked") continue;
      if (!filter && typeof buildCollieSessionFilter === "function") filter = buildCollieSessionFilter();
      if (filter && filter.isCollieExternal(e)) continue;
      const extId = String(e.id || "").trim();
      if (!extId || seenId.has("x:" + extId)) continue;
      seenId.add("x:" + extId);
      const name = typeof extName === "function" ? extName(e) : String(e.label || e.title || extId);
      const where = [e.app || (typeof engineDisplayName === "function" ? engineDisplayName(e.kind) : e.kind), e.cwd && typeof tilde === "function" ? tilde(e.cwd) : ""].filter(Boolean).join(" · ");
      const atMs = typeof toValidTs === "function" ? toValidTs(e.updated || e.started) : (+new Date(e.updated || e.started || 0) || 0);
      out.push({
        id: "stray-x:" + extId,
        kind: "stray-ext",
        extId,
        title: name,
        tag: tx("today.strayBlockedTag", "散养 · 等你确认"),
        summary: where,
        cue: atMs && typeof formatCompactElapsed === "function" ? formatCompactElapsed(atMs, now) : "",
      });
    }

    // 3) Blocked Collie worker / router asks needing human action (exclude router-handled bypass).
    const asks = typeof blockedAskPendingItems === "function" ? blockedAskPendingItems() : [];
    for (let i = 0; i < asks.length; i++) {
      const p = asks[i];
      if (!p || !p.paneId || seenPane.has(p.paneId)) continue;
      if (p.blockedKind === "router") continue;
      seenPane.add(p.paneId);
      const atMs = typeof toValidTs === "function" ? toValidTs(p.at) : (+new Date(p.at || 0) || 0);
      out.push({
        id: p.id || ("ask:" + p.paneId),
        kind: "ask",
        paneId: p.paneId,
        title: String(p.topic || p.who || "").trim() || p.paneId,
        tag: p.blockedKind === "quota"
          ? tx("collie.pendingQuotaTag", "配额受限")
          : tx("collie.pendingAskTag", "终端审批"),
        summary: String(p.summary || "").trim(),
        cue: atMs && typeof formatCompactElapsed === "function" ? formatCompactElapsed(atMs, now) : "",
      });
    }

    // 4) Collie pending decisions & checks.
    const pend = typeof activePending === "function" ? activePending() : [];
    if (pend.length) {
      const entries = typeof chatEntries === "function" ? chatEntries() : [];
      const byId = new Map(entries.filter((x) => x?.id).map((x) => [x.id, x]));
      for (let i = 0; i < pend.length; i++) {
        const p = pend[i];
        if (!p?.id || seenId.has(p.id)) continue;
        seenId.add(p.id);
        const e = byId.get(p.id) || (typeof findChatEntryById === "function" ? findChatEntryById(p.id) : null);
        const meta = typeof pendingItemMeta === "function" ? pendingItemMeta(p, entries, null, byId) : { topic: p.topic || "", kind: "check", actionLabel: "" };
        const opts = normalizeTodayNeedOptions(e, p);
        const inline = canInlineTodayNeedOptions(e, opts);
        const topic = String(meta.topic || p.topic || "").trim();
        const rawSum = String(p.summary || "").trim() || (e?.text && typeof mobHomeCleanSnippet === "function" ? mobHomeCleanSnippet(e.text) : "");
        const cardTitle = topic || rawSum || meta.actionLabel || tx("collie.needsDecision", "待拍板");
        const cardSub = (topic && rawSum && rawSum.toLowerCase() !== topic.toLowerCase()) ? rawSum : "";
        const atMs = typeof toValidTs === "function" ? toValidTs(p.at || e?.at) : (+new Date(p.at || e?.at || 0) || 0);
        out.push({
          id: p.id,
          kind: inline ? "pending-inline" : "pending-jump",
          entryId: p.id,
          title: cardTitle,
          tag: meta.actionLabel || tx("collie.needsDecision", "待拍板"),
          summary: cardSub,
          options: inline ? opts : [],
          busy: typeof busyReplyOpts !== "undefined" && busyReplyOpts.has(p.id),
          unread: isTodayNeedEntryUnread(p.id, topic, byId),
          cue: atMs && typeof formatCompactElapsed === "function" ? formatCompactElapsed(atMs, now) : "",
        });
      }
    }
    if (useBatch) _todayNeedsBatchVal = out;
    return out;
  }

  function renderTodayNeedCard(item) {
    const hasUnreadState = typeof item?.unread === "boolean";
    const unread = hasUnreadState && item.unread;
    const unreadCls = hasUnreadState ? (unread ? " is-unread" : " is-read") : "";
    const unreadDotHtml = unread ? `<span class="td-unread-dot" aria-hidden="true"></span>` : "";
    const unreadSrHtml = unread ? `<span class="visually-hidden">${esc(tx("today.stUnread"))}</span>` : "";
    if (item.kind === "stray-pane" || item.kind === "stray-ext") {
      const navAttr = item.kind === "stray-pane"
        ? `data-td-need-stray-pane="${esc(item.paneId)}"`
        : `data-td-need-stray-ext="${esc(item.extId)}"`;
      return `<div class="td-need-card is-stray${unreadCls}" data-td-need-id="${esc(item.id)}">` +
        `<button type="button" class="td-need-stray-btn" ${navAttr}>` +
          `<div class="td-need-top">` +
            `<span class="td-need-title-wrap">${unreadDotHtml}<span class="td-need-title">${esc(item.title)}</span>${unreadSrHtml}<span class="td-need-tag">${esc(item.tag)}</span></span>` +
            `<span class="td-need-go-pill">${esc(tx("today.goSession", "直进会话"))} ›</span>` +
          `</div>` +
          (item.summary ? `<p class="td-need-sub">${esc(item.summary)}</p>` : "") +
        `</button>` +
      `</div>`;
    }
    if (item.kind === "ask") {
      return `<div class="td-need-card is-jump${unreadCls}" data-td-need-id="${esc(item.id)}">` +
        `<div class="td-need-top">` +
          `<span class="td-need-title-wrap">${unreadDotHtml}<span class="td-need-title">${esc(item.title)}</span>${unreadSrHtml}<span class="td-need-tag">${esc(item.tag)}</span></span>` +
          (item.cue ? `<span class="td-need-time">${esc(item.cue)}</span>` : "") +
        `</div>` +
        (item.summary ? `<p class="td-need-sub">${esc(item.summary)}</p>` : "") +
        `<div class="td-need-acts">` +
          `<button type="button" class="td-need-go" data-td-need-ask="${esc(item.paneId)}">${esc(tx("today.goDecide", "去拍板"))} ›</button>` +
        `</div>` +
      `</div>`;
    }
    if (item.kind === "pending-inline") {
      const dis = item.busy ? " disabled" : "";
      const btns = item.options.map((opt, idx) =>
        `<button type="button" class="td-need-opt${idx === 0 ? " is-primary" : ""}" data-td-need-pick-id="${esc(item.entryId)}" data-td-need-pick-text="${esc(opt.text)}"${dis}>${esc(opt.label)}</button>`
      ).join("");
      return `<div class="td-need-card is-inline${unreadCls}" data-td-need-id="${esc(item.id)}">` +
        `<div class="td-need-top">` +
          `<span class="td-need-title-wrap">${unreadDotHtml}<span class="td-need-title">${esc(item.title)}</span>${unreadSrHtml}</span>` +
          `<button type="button" class="td-need-orig" data-td-need-jump="${esc(item.entryId)}">${esc(tx("today.goOriginal", "原卡"))} ›</button>` +
        `</div>` +
        (item.summary ? `<p class="td-need-sub">${esc(item.summary)}</p>` : "") +
        `<div class="td-need-acts">${btns}</div>` +
      `</div>`;
    }
    return `<div class="td-need-card is-jump${unreadCls}" data-td-need-id="${esc(item.id)}">` +
      `<div class="td-need-top">` +
        `<span class="td-need-title-wrap">${unreadDotHtml}<span class="td-need-title">${esc(item.title)}</span>${unreadSrHtml}</span>` +
        (item.cue ? `<span class="td-need-time">${esc(item.cue)}</span>` : "") +
      `</div>` +
      (item.summary ? `<p class="td-need-sub">${esc(item.summary)}</p>` : "") +
      `<div class="td-need-acts">` +
        `<button type="button" class="td-need-go" data-td-need-jump="${esc(item.entryId)}">${esc(tx("today.goDecide", "去拍板"))} ›</button>` +
      `</div>` +
    `</div>`;
  }

  function computeTodayNeedsState() {
    if (!todaySecNeeds || !todayListNeeds) return { showZone: false, items: [], count: 0, sig: "", changed: false };
    const isNarrow = typeof narrow === "function" ? narrow() : (typeof window !== "undefined" && window.innerWidth <= 760);
    const showZone = isNarrow && todayViewActive && isServerTodayYMD(todayViewDate) && !_todayUnreadOnly;
    if (!showZone) return { showZone: false, items: [], count: 0, sig: "", changed: !todaySecNeeds.hidden || _todayNeedsSig !== "" };
    const items = collectTodayNeedsItems();
    const count = items.length;
    const sig = count === 0
      ? "0"
      : JSON.stringify([curLang(), items.map((x) => [x.id, x.kind, x.title, x.tag, x.summary, x.cue, x.busy ? 1 : 0, typeof x.unread === "boolean" ? (x.unread ? 1 : 0) : -1, (x.options || []).map((o) => [o.label, o.text])])]);
    const changed = count === 0 ? (!todaySecNeeds.hidden || _todayNeedsSig !== "0") : (sig !== _todayNeedsSig || todaySecNeeds.hidden);
    return { showZone: true, items, count, sig, changed };
  }

  function renderTodayNeeds(opts = null) {
    if (!todaySecNeeds || !todayListNeeds) return 0;
    const st = computeTodayNeedsState();
    if (!st.showZone) {
      if (!todayViewActive && typeof _topicFilterOrigin !== "undefined" && _topicFilterOrigin === "today"
        && typeof activeThreadRoot !== "undefined" && activeThreadRoot && narrow()) {
        _todayNeedsLiveArmed = false;
        return 0;
      }
      if (!todaySecNeeds.hidden) todaySecNeeds.hidden = true;
      if (_todayNeedsSig !== "") {
        _todayNeedsSig = "";
        todayListNeeds.innerHTML = "";
        if (todayCntNeeds) todayCntNeeds.textContent = "";
      }
      _todayLastNeedsCount = 0;
      _todayNeedsLiveArmed = false;
      return 0;
    }
    const prevCount = _todayLastNeedsCount;
    _todayLastNeedsCount = st.count;
    const allowLive = !!_todayNeedsLiveArmed && !opts?.noLiveAnim && (!opts?.fromRenderToday || !!opts?.live);
    let didLiveAnim = false;
    if (st.changed) {
      _todayNeedsSig = st.sig;
      if (allowLive && typeof applyTodayLiveNeedsUpdate === "function" && applyTodayLiveNeedsUpdate(st.items)) {
        didLiveAnim = true;
      } else if (st.count === 0) {
        if (!todaySecNeeds.hidden) todaySecNeeds.hidden = true;
        todayListNeeds.innerHTML = "";
        if (todayCntNeeds) todayCntNeeds.textContent = "";
      } else {
        todaySecNeeds.hidden = false;
        if (todayCntNeeds) todayCntNeeds.textContent = formatTodayCount2(st.count);
        todayListNeeds.innerHTML = st.items.map(renderTodayNeedCard).join("");
        if (typeof stampTodayListFps === "function") stampTodayListFps("needs", todayListNeeds, st.items);
      }
    }
    _todayNeedsLiveArmed = true;
    if (!opts?.fromRenderToday && prevCount !== st.count && _todayData && todayViewActive) {
      if (didLiveAnim) {
        syncTodaySummaryChrome(_todayData, st.count);
        _todayRenderedSig = todayRenderSig(_todayData, st.count);
      } else {
        _todayRenderedSig = "";
        renderTodayView(_todayData);
      }
    }
    return st.count;
  }

  function syncTodaySummaryChrome(data, needsCount) {
    if (!data) return;
    const isToday = !!data.is_today;
    const recent = Array.isArray(data.recent) ? data.recent : [];
    const done = Array.isArray(data.done) ? data.done : [];
    const timers = Array.isArray(data.remaining_timers) ? data.remaining_timers : [];

    if (todayDateSubEl) {
      const nextSub = formatTodayStatusSubHtml(data, recent, done, timers, needsCount);
      if (todayDateSubEl.innerHTML !== nextSub) todayDateSubEl.innerHTML = nextSub;
    }

    const allEmpty = needsCount === 0 && recent.length === 0 && done.length === 0 && timers.length === 0;
    const hasDayActivity = recent.length > 0 || done.length > 0 || timers.length > 0;
    if (todayEmptyEl) {
      todayEmptyEl.hidden = !allEmpty;
      if (allEmpty) {
        const subLine = `<p class="td-empty-sub">${esc(tx(isToday ? "today.emptySubToday" : "today.emptySubPast"))}</p>`;
        const actBtn = isToday && data.prev_date
          ? `<button type="button" class="td-empty-act" data-td-go-date="${esc(data.prev_date)}">${esc(tx("today.viewYesterday"))} ›</button>`
          : (!isToday
            ? `<button type="button" class="td-empty-act" data-td-go-date="${esc(_todayServerTodayYMD || TODAY_LIVE_KEY)}">${esc(tx("today.backToday"))} ›</button>`
            : "");
        const nextEmptyHtml = `<span class="td-empty-paw" aria-hidden="true">${ICON_TD_PAW}</span><p class="td-empty-txt">${esc(tx(isToday ? "today.emptyToday" : "today.emptyPast"))}</p>${subLine}${actBtn}`;
        if (todayEmptyEl.innerHTML !== nextEmptyHtml) todayEmptyEl.innerHTML = nextEmptyHtml;
      } else if (todayEmptyEl.innerHTML !== "") {
        todayEmptyEl.innerHTML = "";
      }
    }

    const showPaw = !_todayUnreadOnly && needsCount === 0 && !!data.stats?.wrapped_up && done.length > 0;
    if (todayPawFootEl) {
      todayPawFootEl.hidden = !showPaw;
      if (showPaw) {
        const msg = esc(tx(isToday ? "today.pawWrapped" : "today.pawWrappedPast", "", { n: done.length }))
          .replace(String(done.length), `<strong>${done.length}</strong>`);
        const nextPawHtml = `${ICON_TD_PAW}<span>${msg}</span>`;
        if (todayPawFootEl.innerHTML !== nextPawHtml) todayPawFootEl.innerHTML = nextPawHtml;
      } else if (todayPawFootEl.innerHTML !== "") {
        todayPawFootEl.innerHTML = "";
      }
    }
    if (todayAskSummaryBtn) todayAskSummaryBtn.hidden = !hasDayActivity;
    if (todayAskSummaryLbl && hasDayActivity) {
      const askLbl = tx("today.askSummary");
      if (todayAskSummaryLbl.textContent !== askLbl) todayAskSummaryLbl.textContent = askLbl;
    }
  }

  async function handleTodayNeedInlinePick(btn) {
    const id = String(btn?.dataset?.tdNeedPickId || "").trim();
    const text = String(btn?.dataset?.tdNeedPickText || "").trim();
    if (!id || !text) return;
    if (typeof busyReplyOpts !== "undefined" && busyReplyOpts.has(id)) return;
    if (typeof busyReplyOpts !== "undefined") busyReplyOpts.add(id);
    const e = typeof findChatEntryById === "function" ? findChatEntryById(id) : null;
    if (typeof pickedReplyOpts !== "undefined") {
      pickedReplyOpts.set(id, { state: "picked", text, at: new Date().toISOString(), sending: true });
    }
    if (typeof markDecisionJustSettled === "function") markDecisionJustSettled(id);
    if (typeof markTopicReadByEntryId === "function") {
      markTopicReadByEntryId(id, allKnownEntries(), { skipRender: true, skipWatermarkAdvance: true });
    }
    renderTodayNeeds();
    if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar();
    if (typeof syncNavPendingBadge === "function") syncNavPendingBadge();
    try {
      await sendSuper(
        text,
        e ? { entry: e.id, who: identityDisplayName(), text: e.text } : { entry: id, who: identityDisplayName(), text: "" },
        false,
        undefined,
        {
          pick: true,
          scrollBottom: false,
          commitRead: false,
          onRollback: () => {
            if (typeof pickedReplyOpts !== "undefined") pickedReplyOpts.delete(id);
            if (typeof justSettledDecisions !== "undefined") justSettledDecisions.delete(id);
            if (typeof receiptAnimSeen !== "undefined") receiptAnimSeen.delete(id);
          },
        },
      );
      if (typeof busyReplyOpts !== "undefined") busyReplyOpts.delete(id);
      const picked = typeof pickedReplyOpts !== "undefined" ? pickedReplyOpts.get(id) : null;
      if (picked) picked.sending = false;
      renderTodayNeeds();
      if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar();
      scheduleTodayRefresh();
    } catch (err) {
      if (typeof busyReplyOpts !== "undefined") busyReplyOpts.delete(id);
      if (typeof pickedReplyOpts !== "undefined") pickedReplyOpts.delete(id);
      if (typeof justSettledDecisions !== "undefined") justSettledDecisions.delete(id);
      if (typeof receiptAnimSeen !== "undefined") receiptAnimSeen.delete(id);
      renderTodayNeeds();
      if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar();
      if (typeof toast === "function") toast(err?.message || String(err), "attn", err?.toastOpts || null);
    } finally {
      if (typeof busyReplyOpts !== "undefined") busyReplyOpts.delete(id);
    }
  }

  function syncTodayMoreBtn(btn, secKey, total, collapseBtn = null, hiddenUnread = 0) {
    if (!btn) return;
    const baseCap = effectiveTodayCap(secKey);
    if (total <= baseCap) {
      btn.hidden = true;
      btn.setAttribute("aria-expanded", "false");
      btn.classList?.remove?.("has-unread");
      btn.innerHTML = "";
      if (collapseBtn) {
        collapseBtn.hidden = true;
        collapseBtn.textContent = "";
      }
      return;
    }
    const visCount = todayVisibleCount(secKey, total);
    const remaining = Math.max(0, total - visCount);
    const allShown = remaining === 0;
    const unreadInFold = !allShown && hiddenUnread > 0 ? hiddenUnread : 0;
    btn.hidden = false;
    btn.setAttribute("aria-expanded", allShown ? "true" : "false");
    btn.classList?.toggle?.("has-unread", unreadInFold > 0);
    let lbl;
    if (allShown) {
      lbl = tx("today.showLess");
    } else if (remaining <= TODAY_STEP_SIZE) {
      lbl = unreadInFold > 0
        ? tx("today.showMoreUnread", "", { n: remaining, u: unreadInFold })
        : tx("today.showMore", "", { n: remaining });
    } else {
      lbl = unreadInFold > 0
        ? tx("today.showMoreStepUnread", "", { n: remaining, u: unreadInFold })
        : tx("today.showMoreStep", "", { n: remaining });
    }
    setTodayChevBtn(btn, lbl);
    if (collapseBtn) {
      const showSideCollapse = !allShown && visCount > baseCap;
      collapseBtn.hidden = !showSideCollapse;
      collapseBtn.textContent = showSideCollapse ? tx("today.showLess") : "";
    }
  }

  function prefillTodaySummaryToMain() {
    const inp = $("#super-input");
    if (cachePreAuth || inp?.disabled || inp?.dataset?.onbGated === "1") return false;
    const data = _todayData;
    const dateYMD = String(data?.date || todayViewDate || todayDisplayAnchorYMD()).trim();
    if (!dateYMD) return false;
    const isToday = data ? !!data.is_today : isServerTodayYMD(dateYMD);
    const prompt = tx(isToday ? "today.askSummaryPromptToday" : "today.askSummaryPromptDay", "", { date: dateYMD });
    if (!prompt) return false;
    if (typeof replyTo !== "undefined" && replyTo) {
      if (replyTo.mode === "supplement") {
        if (inp && replyTo.entry && typeof setInlineDraft === "function") {
          setInlineDraft(replyTo.entry, inp.value);
        }
        if (inp) inp.value = "";
      }
      if (typeof setReply === "function") setReply(null);
    }
    exitTodayView();
    if (!inp) return true;
    const cur = String(inp.value || "");
    if (!cur.trim()) {
      inp.value = prompt;
    } else if (!cur.includes(prompt)) {
      inp.value = `${prompt}\n${cur}`;
    }
    const form = $("#super-composer");
    if (typeof form?._syncComposerUI === "function") {
      try { form._syncComposerUI(); } catch {}
    } else if (typeof grow === "function") {
      try { grow(inp); } catch {}
    }
    try {
      if (typeof focusNS === "function") focusNS(inp);
      else inp.focus?.({ preventScroll: true });
      const end = inp.value.length;
      if (typeof inp.setSelectionRange === "function") inp.setSelectionRange(end, end);
    } catch {}
    return true;
  }

  function syncTodayMobBar(todayPayload = null) {
    if (!todayHeadBtnEl) return;
    const hide = !!cachePreAuth || $("#super-input")?.dataset?.onbGated === "1" || todayViewActive || !!activeThreadRoot;
    todayHeadBtnEl.hidden = hide;
    if (hide) return;
    const d = todayPayload || getTodayCached() || (_todayData?.is_today ? _todayData : null);
    let doneN = d?.stats?.done_count || 0, activeN = d?.stats?.recent_count || 0, timerN = d?.stats?.remaining_timer_count || 0;
    if (!d && Array.isArray(sup?.topics)) {
      const tk = todayDisplayAnchorYMD();
      for (const tp of sup.topics) {
        if (!tp?.latest_at) continue;
        const dt = new Date(tp.latest_at);
        if (isNaN(dt.getTime()) || todayLocalYMD(dt) !== tk) continue;
        if (tp.closed) doneN++; else activeN++;
      }
    }
    const label = doneN > 0 ? tx("today.mobEntryDone", "", { n: doneN }) : (activeN + timerN) > 0 ? tx("today.mobEntryActive", "", { n: activeN + timerN }) : tx("today.mobEntryEmpty");
    todayHeadBtnEl.setAttribute("aria-label", label);
    todayHeadBtnEl.setAttribute("title", label);
    if (todayHeadDotEl) {
      const warn = (typeof collectTodayNeedsItems === "function" ? collectTodayNeedsItems().length : (typeof unifiedPendingCount === "function" ? unifiedPendingCount() : 0)) > 0;
      todayHeadDotEl.hidden = !warn;
      todayHeadDotEl.className = "th-head-dot today-head-dot" + (warn ? " is-warn" : "");
    }
  }

  function syncTodayHeaderNav(dateStr, isToday, prevDate, nextDate) {
    const todayYMD = todayDisplayAnchorYMD();
    const { eyebrow, main } = splitTodayDateParts(dateStr);
    if (todayEyebrowEl) todayEyebrowEl.textContent = eyebrow;
    if (todayDateTitleEl) todayDateTitleEl.textContent = main;
    const prev = String(prevDate || "");
    const next = isToday ? "" : String(nextDate || "");
    if (todayTodayBtn) {
      const showToday = !isToday;
      todayTodayBtn.hidden = !showToday;
      todayTodayBtn.dataset.tdDate = showToday ? (_todayServerTodayYMD || TODAY_LIVE_KEY) : "";
      todayTodayBtn.textContent = tx("today.today");
      const backLabel = showToday ? tx("today.backToday") : "";
      if (backLabel) {
        todayTodayBtn.setAttribute("aria-label", backLabel);
        todayTodayBtn.title = backLabel;
      } else {
        todayTodayBtn.removeAttribute?.("aria-label");
        todayTodayBtn.title = "";
      }
    }
    if (todayPrevBtn) {
      todayPrevBtn.hidden = false;
      todayPrevBtn.dataset.tdDate = prev;
      if (!prev) {
        todayPrevBtn.setAttribute("aria-disabled", "true");
        todayPrevBtn.setAttribute("aria-label", tx("today.prevDayFallbackAria"));
        todayPrevBtn.title = "";
      } else {
        todayPrevBtn.removeAttribute?.("aria-disabled");
        const prevLabel = tx("today.prevDayAria", "", { date: isToday ? tx("today.yesterday") : formatTodayShortDate(prev) });
        todayPrevBtn.setAttribute("aria-label", prevLabel);
        todayPrevBtn.title = prevLabel;
      }
    }
    if (todayNextBtn) {
      todayNextBtn.hidden = false;
      todayNextBtn.dataset.tdDate = next;
      if (!next) {
        todayNextBtn.setAttribute("aria-disabled", "true");
        todayNextBtn.setAttribute("aria-label", tx("today.nextDayFallbackAria"));
        todayNextBtn.title = "";
      } else {
        todayNextBtn.removeAttribute?.("aria-disabled");
        const nextLabel = tx("today.nextDayAria", "", { date: next === todayYMD ? tx("today.today") : formatTodayShortDate(next) });
        todayNextBtn.setAttribute("aria-label", nextLabel);
        todayNextBtn.title = nextLabel;
      }
    }
  }

  function clearTodayBoundaryTimer() {
    if (_todayBoundaryTimer) {
      clearTimeout(_todayBoundaryTimer);
      _todayBoundaryTimer = 0;
    }
  }

  function scheduleTodayBoundaryRefresh(data = null) {
    clearTodayBoundaryTimer();
    if (!todayViewActive || view !== "collie" || cachePreAuth) return;
    const isLiveToday = isServerTodayYMD(todayViewDate) || !!data?.is_today;
    if (!isLiveToday) return;
    const now = new Date();
    const nextMidnight = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, 0, 0, 2, 0);
    let waitMs = nextMidnight.getTime() - now.getTime();
    const timers = Array.isArray(data?.remaining_timers) ? data.remaining_timers : [];
    for (const tm of timers) {
      if (!tm?.next_run) continue;
      const fireMs = new Date(tm.next_run).getTime() + 1500 - now.getTime();
      if (Number.isFinite(fireMs) && fireMs > 0 && fireMs < waitMs) waitMs = fireMs;
    }
    if (!Number.isFinite(waitMs) || waitMs <= 0) waitMs = 1500;
    waitMs = Math.max(1000, Math.min(waitMs, 24 * 60 * 60 * 1000 + 5000));
    _todayBoundaryTimer = setTimeout(() => {
      _todayBoundaryTimer = 0;
      if (!todayViewActive || view !== "collie" || cachePreAuth || document.hidden) return;
      if (isServerTodayYMD(todayViewDate)) todayViewDate = "";
      loadTodayView(todayViewDate, { silent: true });
    }, waitMs);
  }

  function clearTodayIdleWarm() {
    _todayBootWarmDeferred = false;
    if (_todayIdleWarmRAF && typeof cancelAnimationFrame === "function") {
      try { cancelAnimationFrame(_todayIdleWarmRAF); } catch {}
      _todayIdleWarmRAF = 0;
    }
    if (_todayIdleWarmTimer) { clearTimeout(_todayIdleWarmTimer); _todayIdleWarmTimer = 0; }
    if (_todayIdleWarmIdle && typeof cancelIdleCallback === "function") {
      try { cancelIdleCallback(_todayIdleWarmIdle); } catch {}
      _todayIdleWarmIdle = 0;
    }
  }

  function armTodayNotesTrans(colEl, immediate) {
    if (_todayTransTimer) { clearTimeout(_todayTransTimer); _todayTransTimer = 0; }
    if (!colEl?.classList) return;
    if (immediate) {
      colEl.classList.remove("is-today-trans");
      return;
    }
    colEl.classList.add("is-today-trans");
    _todayTransTimer = setTimeout(() => {
      _todayTransTimer = 0;
      colEl.classList?.remove?.("is-today-trans");
    }, 220);
  }

  function setTodayLoadingSkeleton(show) {
    if (!todayPaneEl) return;
    if (!show) {
      if (todaySkelEl) todaySkelEl.hidden = true;
      todayPaneEl.removeAttribute?.("aria-busy");
      return;
    }
    if (!todaySkelEl) {
      todaySkelEl = document.createElement("div");
      todaySkelEl.className = "td-skel";
      todaySkelEl.id = "td-skel";
      todaySkelEl.setAttribute("role", "status");
      todaySkelEl.innerHTML =
        `<div class="td-skel-row"><span class="td-skel-dot"></span><span class="td-skel-bar" style="--td-sk-w:36%"></span><span class="td-skel-bar is-sub" style="--td-sk-w:78%"></span></div>` +
        `<div class="td-skel-row"><span class="td-skel-dot"></span><span class="td-skel-bar" style="--td-sk-w:44%"></span><span class="td-skel-bar is-sub" style="--td-sk-w:66%"></span></div>` +
        `<div class="td-skel-row"><span class="td-skel-dot"></span><span class="td-skel-bar" style="--td-sk-w:30%"></span><span class="td-skel-bar is-sub" style="--td-sk-w:54%"></span></div>`;
      const host = todayBodyEl || todayPaneEl;
      if (host.firstChild && typeof host.insertBefore === "function") host.insertBefore(todaySkelEl, host.firstChild);
      else host.appendChild?.(todaySkelEl);
    }
    todaySkelEl.setAttribute("aria-label", tx("today.loading"));
    todaySkelEl.hidden = false;
    todayPaneEl.setAttribute?.("aria-busy", "true");
  }

  function currentTodayNeedsCountForData(data) {
    if (!data || !data.is_today) return 0;
    const isNarrow = typeof narrow === "function" ? narrow() : (typeof window !== "undefined" && window.innerWidth <= 760);
    if (!isNarrow || !todayViewActive || !isServerTodayYMD(todayViewDate)) return 0;
    return collectTodayNeedsItems().length;
  }

  function todayRenderSig(data, needsCountOverride = null) {
    if (!data) return "";
    const caps = syncTodaySectionCaps();
    const needsN = typeof needsCountOverride === "number" ? needsCountOverride : currentTodayNeedsCountForData(data);
    const eff = `${effectiveTodayCap("recent")}:${effectiveTodayCap("done")}:${effectiveTodayCap("timers")}`;
    const exp = `${_todayExpanded.recent ? 1 : 0}${_todayExpanded.done ? 1 : 0}${_todayExpanded.timers ? 1 : 0}${_todayExpanded.quiet ? 1 : 0}`;
    const extra = `${_todayExtraShown.recent}:${_todayExtraShown.done}:${_todayExtraShown.timers}:${_todayQuietShown}`;
    const lock = `${_todayManualLock.recent ? 1 : 0}${_todayManualLock.done ? 1 : 0}${_todayManualLock.timers ? 1 : 0}`;
    let payloadKey = "";
    if (_todayPayloadJsonCache && typeof data === "object" && _todayPayloadJsonCache.has(data)) {
      payloadKey = _todayPayloadJsonCache.get(data);
    } else {
      try { payloadKey = JSON.stringify(data); } catch { payloadKey = String(data.date || ""); }
      if (_todayPayloadJsonCache && typeof data === "object") _todayPayloadJsonCache.set(data, payloadKey);
    }
    const effUnread = _todayUnreadOnly && countTodayUnread(data) > 0 ? 1 : 0;
    const effFilter = !effUnread && _todayRecentAttnOnly && Array.isArray(data.recent) && data.recent.some(isTodayRecentNeedsYou) ? 1 : 0;
    const trGen = typeof _topicReadGen === "number" ? _topicReadGen : 0;
    return `${curLang()}|${_todayServerTodayYMD}|n:${needsN}|u:${effUnread}|f:${effFilter}|tr:${trGen}|${caps.recent}:${caps.done}:${caps.timers}|${eff}|${exp}|${extra}|${lock}|${payloadKey}`;
  }

  function renderTodayView(data, errText = "", opts = null) {
    return withTodayNeedsBatch(() => _renderTodayViewBody(data, errText, opts));
  }

  function _renderTodayViewBody(data, errText = "", opts = null) {
    if (!todayPaneEl) return false;
    if (errText && !data) {
      cancelAllTodayListAnims(false);
      if (typeof disarmTodayLive === "function") disarmTodayLive();
      clearTodayBoundaryTimer();
      _todayPendingRestoreTop = null;
      setTodayLoadingSkeleton(false);
      _todayData = null;
      _todayRenderedSig = "";
      _todayRecentAttnOnly = false;
      _todayUnreadOnly = false;
      if (todayDateSubEl) todayDateSubEl.innerHTML = "";
      syncTodayUnreadBar(0, false);
      syncTodayRecentAttnFilter(0, false);
      if (todaySecNeeds) todaySecNeeds.hidden = true;
      if (todaySecRecent) todaySecRecent.hidden = true;
      if (todayMoreRecent) todayMoreRecent.hidden = true;
      if (todayCollapseRecent) todayCollapseRecent.hidden = true;
      if (todaySecDone) todaySecDone.hidden = true;
      if (todayMoreDone) todayMoreDone.hidden = true;
      if (todayCollapseDone) todayCollapseDone.hidden = true;
      if (todaySecTimers) todaySecTimers.hidden = true;
      if (todayMoreTimers) todayMoreTimers.hidden = true;
      if (todayCollapseTimers) todayCollapseTimers.hidden = true;
      syncTodayQuiet([]);
      if (todayPawFootEl) todayPawFootEl.hidden = true;
      if (todayAskSummaryBtn) todayAskSummaryBtn.hidden = true;
      if (todayEmptyEl) {
        todayEmptyEl.hidden = false;
        todayEmptyEl.innerHTML = `<p class="td-empty-txt">${esc(errText)}</p><button type="button" class="td-empty-act" data-td-retry="1">${esc(tx("today.retry"))}</button>`;
      }
      return true;
    }
    if (!data) return false;
    const dateKey = String(data.date || "");
    if (dateKey && dateKey !== _todayExpandedDate) resetTodayExpanded(dateKey);
    normalizeTodayUnreadFilter(data);
    normalizeTodayRecentAttnFilter(data.recent);
    const isToday = !!data.is_today;
    if (isToday && dateKey) _todayServerTodayYMD = dateKey;
    const liveNeedsCount = currentTodayNeedsCountForData(data);
    const nextSig = todayRenderSig(data, liveNeedsCount);
    setTodayLoadingSkeleton(false);
    if (_todayRenderedSig && nextSig === _todayRenderedSig && _todayData) {
      _todayData = data;
      renderTodayNeeds({ fromRenderToday: true, live: !!opts?.live });
      if (todayViewActive && dateKey) _todayLiveArmedDate = dateKey;
      if (isToday) syncTodayMobBar(data);
      if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar();
      if (todayViewActive) {
        const knownTop = typeof opts?.knownScrollTop === "number" ? opts.knownScrollTop : -1;
        if (_todayPendingRestoreTop !== null) {
          const targetTop = _todayPendingRestoreTop;
          _todayPendingRestoreTop = null;
          setTodayScrollTopIfNeeded(todayScroller(), targetTop, knownTop);
        } else if (_todayNeedScrollTop) {
          _todayNeedScrollTop = false;
          setTodayScrollTopIfNeeded(todayScroller(), 0, knownTop);
        }
        scheduleTodayBoundaryRefresh(data);
      }
      return false;
    }
    const wantLive = !!opts?.live
      && todayViewActive
      && !!dateKey
      && _todayLiveArmedDate === dateKey
      && canAnimateTodayList(todayPaneEl);
    _todayRenderedSig = nextSig;
    _todayData = data;

    // Merge needs + sections into ONE single live pipeline pass (zero double reflow).
    let didLive = false;
    let needsCount = 0;
    if (wantLive && typeof applyTodayLiveSectionsUpdate === "function") {
      const nst = computeTodayNeedsState();
      if (nst.showZone) {
        _todayLastNeedsCount = nst.count;
        needsCount = nst.count;
        didLive = applyTodayLiveSectionsUpdate(data, nst);
      } else {
        needsCount = renderTodayNeeds({ fromRenderToday: true, noLiveAnim: true });
        didLive = applyTodayLiveSectionsUpdate(data, null);
      }
    }

    if (!didLive) {
      cancelAllTodayListAnims(false);
      syncTodayHeaderNav(data.date, isToday, data.prev_date, data.next_date);
      needsCount = renderTodayNeeds({ fromRenderToday: true, noLiveAnim: true });

      const recent = Array.isArray(data.recent) ? data.recent : [];
      const done = Array.isArray(data.done) ? data.done : [];
      const timers = Array.isArray(data.remaining_timers) ? data.remaining_timers : [];
      const quiet = Array.isArray(data.quiet) ? data.quiet : [];
      const unreadCount = countTodayUnread(data);
      const unreadFiltered = _todayUnreadOnly && unreadCount > 0;
      syncTodayUnreadBar(unreadCount, unreadFiltered);

      if (todaySecRecent && todayListRecent) {
        const rv = resolveTodayRecentView(recent);
        const recentEmpty = rv.unreadFiltered ? rv.vis.length === 0 : rv.all.length === 0;
        todaySecRecent.hidden = recentEmpty;
        if (todayCntRecent) todayCntRecent.textContent = formatTodayCount2(rv.unreadFiltered ? rv.vis.length : rv.all.length);
        syncTodayRecentAttnFilter(rv.unreadFiltered ? 0 : rv.attn.length, rv.attnFiltered);
        todayListRecent.innerHTML = rv.vis.length ? rv.vis.map(renderTodayRecentRow).join("") : "";
        if (typeof stampTodayListFps === "function") stampTodayListFps("recent", todayListRecent, rv.vis);
        if (rv.filtered) {
          if (todayMoreRecent) {
            todayMoreRecent.hidden = true;
            todayMoreRecent.setAttribute("aria-expanded", "false");
            todayMoreRecent.classList?.remove?.("has-unread");
            todayMoreRecent.innerHTML = "";
          }
          if (todayCollapseRecent) {
            todayCollapseRecent.hidden = true;
            todayCollapseRecent.textContent = "";
          }
        } else {
          syncTodayMoreBtn(todayMoreRecent, "recent", rv.ordered.length, todayCollapseRecent, rv.hiddenUnread);
        }
      }
      if (todaySecDone && todayListDone) {
        const dv = resolveTodayDoneView(done);
        const doneEmpty = dv.filtered ? dv.vis.length === 0 : dv.all.length === 0;
        todaySecDone.hidden = doneEmpty;
        if (todayCntDone) todayCntDone.textContent = formatTodayCount2(dv.filtered ? dv.vis.length : dv.all.length);
        todayListDone.innerHTML = dv.vis.length ? dv.vis.map(renderTodayDoneCard).join("") : "";
        if (typeof stampTodayListFps === "function") stampTodayListFps("done", todayListDone, dv.vis);
        if (dv.filtered) {
          if (todayMoreDone) {
            todayMoreDone.hidden = true;
            todayMoreDone.setAttribute("aria-expanded", "false");
            todayMoreDone.classList?.remove?.("has-unread");
            todayMoreDone.innerHTML = "";
          }
          if (todayCollapseDone) {
            todayCollapseDone.hidden = true;
            todayCollapseDone.textContent = "";
          }
        } else {
          syncTodayMoreBtn(todayMoreDone, "done", dv.ordered.length, todayCollapseDone, dv.hiddenUnread);
        }
      }
      if (todaySecTimers && todayListTimers) {
        const visTimers = unreadFiltered ? [] : timers.slice(0, todayVisibleCount("timers", timers.length));
        todaySecTimers.hidden = unreadFiltered || timers.length === 0;
        if (todayCntTimers) todayCntTimers.textContent = formatTodayCount2(unreadFiltered ? 0 : timers.length);
        todayListTimers.innerHTML = visTimers.length ? visTimers.map(renderTodayTimerRow).join("") : "";
        if (typeof stampTodayListFps === "function") stampTodayListFps("timers", todayListTimers, visTimers);
        syncTodayMoreBtn(todayMoreTimers, "timers", unreadFiltered ? 0 : timers.length, todayCollapseTimers);
      }

      syncTodaySummaryChrome(data, needsCount);
      syncTodayQuiet(unreadFiltered ? [] : quiet);
    }

    if (todayViewActive && dateKey) _todayLiveArmedDate = dateKey;

    if (isToday) syncTodayMobBar(data);
    if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar();
    if (todayViewActive) {
      const knownTop = typeof opts?.knownScrollTop === "number" ? opts.knownScrollTop : -1;
      if (_todayPendingRestoreTop !== null) {
        const targetTop = _todayPendingRestoreTop;
        _todayPendingRestoreTop = null;
        // Full DOM rebuild may have expanded scrollHeight from a previously clamped state;
        // always write targetTop directly without trusting any pre-rebuild scrollTop hint.
        const sc = todayScroller();
        if (sc) sc.scrollTop = Math.max(0, Number(targetTop) || 0);
      } else if (_todayNeedScrollTop) {
        _todayNeedScrollTop = false;
        setTodayScrollTopIfNeeded(todayScroller(), 0, knownTop);
      }
      scheduleTodayBoundaryRefresh(data);
    }
    return true;
  }

  function syncTodayHash(dateStr = "") {
    if (view !== "collie" || typeof replaceHash !== "function") return;
    const d = String(dateStr || "").trim();
    const target = todayViewActive
      ? (d && !isServerTodayYMD(d) ? `#/collie?view=today&date=${encodeURIComponent(d)}` : "#/collie?view=today")
      : "#/collie";
    if (location.hash !== target) replaceHash(target);
    if (typeof narrow === "function" && narrow() && booted && typeof saveMobileLastRoute === "function") {
      saveMobileLastRoute(target);
    }
  }

  async function loadTodayView(dateStr = "", opts = {}) {
    const cleanDate = String(dateStr || "").trim();
    const reqLiveToday = isServerTodayYMD(cleanDate);
    const reqDate = reqLiveToday ? "" : cleanDate;
    const cacheKey = reqDate || TODAY_LIVE_KEY;
    const etagKey = "today:" + cacheKey;
    const isSilent = !!opts.silent;
    const seq = isSilent ? _todayReqSeq : ++_todayReqSeq;
    const silentSeq = isSilent ? ++_todaySilentSeq : 0;
    if (!isSilent) {
      _todayFgPending = seq;
      if (!reqLiveToday) clearTodayBoundaryTimer();
    }
    const cached = getTodayCached(reqDate);
    if (!cached && typeof apiEtags !== "undefined") apiEtags.delete(etagKey);
    if (todayViewActive && !isSilent) {
      if (typeof disarmTodayLive === "function") disarmTodayLive();
      if (cached) {
        if (!opts.skipCachedRender) renderTodayView(cached);
      } else {
        cancelAllTodayListAnims(false);
        _todayData = null;
        _todayRenderedSig = "";
        _todayRecentAttnOnly = false;
        _todayUnreadOnly = false;
        const anchorYMD = todayDisplayAnchorYMD();
        const dispDate = reqDate || anchorYMD;
        const prevFallback = shiftYMDLocal(dispDate, -1);
        const nextFallback = !reqLiveToday && dispDate < anchorYMD ? shiftYMDLocal(dispDate, 1) : "";
        syncTodayHeaderNav(dispDate, reqLiveToday, prevFallback, nextFallback);
        if (todayDateSubEl) todayDateSubEl.innerHTML = "";
        syncTodayUnreadBar(0, false);
        syncTodayRecentAttnFilter(0, false);
        if (todaySecNeeds && !reqLiveToday) todaySecNeeds.hidden = true;
        if (todaySecRecent) todaySecRecent.hidden = true;
        if (todayMoreRecent) todayMoreRecent.hidden = true;
        if (todayCollapseRecent) todayCollapseRecent.hidden = true;
        if (todaySecDone) todaySecDone.hidden = true;
        if (todayMoreDone) todayMoreDone.hidden = true;
        if (todayCollapseDone) todayCollapseDone.hidden = true;
        if (todaySecTimers) todaySecTimers.hidden = true;
        if (todayMoreTimers) todayMoreTimers.hidden = true;
        if (todayCollapseTimers) todayCollapseTimers.hidden = true;
        syncTodayQuiet([]);
        if (todayPawFootEl) todayPawFootEl.hidden = true;
        if (todayAskSummaryBtn) todayAskSummaryBtn.hidden = true;
        if (todayEmptyEl) todayEmptyEl.hidden = true;
        setTodayLoadingSkeleton(true);
      }
    }
    const canRenderToPane = () => {
      if (!todayViewActive) return false;
      if (!isSilent) return seq === _todayReqSeq;
      if (_todayFgPending) return false;
      if (seq !== _todayReqSeq || silentSeq !== _todaySilentSeq) return false;
      const activeKey = isServerTodayYMD(todayViewDate) ? TODAY_LIVE_KEY : String(todayViewDate || "").trim();
      return cacheKey === activeKey;
    };
    const url = reqDate ? `/api/super/today?date=${encodeURIComponent(reqDate)}` : "/api/super/today";
    try {
      const data = await api(url, { etagKey });
      if (!data || typeof data !== "object") {
        if (!isSilent && canRenderToPane()) {
          if (!cached) renderTodayView(null, tx("today.loadFailed"));
          else setTodayLoadingSkeleton(false);
        }
        return null;
      }
      if (data._notModified) {
        const latestCached = getTodayCached(reqDate);
        if (reqLiveToday && latestCached?.is_today) {
          _todayMobFetchedAt = Date.now();
          syncTodayMobBar(latestCached);
        }
        if (canRenderToPane()) {
          if (latestCached) renderTodayView(latestCached);
          else if (!isSilent) setTodayLoadingSkeleton(false);
        }
        return latestCached || null;
      }
      const respDate = String(data.date || "").trim();
      if (respDate) _todayCache.set(respDate, data);
      if (data.is_today) {
        if (respDate) _todayServerTodayYMD = respDate;
        _todayCache.set(TODAY_LIVE_KEY, data);
        _todayMobFetchedAt = Date.now();
        syncTodayMobBar(data);
      } else if (respDate && _todayServerTodayYMD === respDate) {
        _todayServerTodayYMD = "";
        _todayCache.delete(TODAY_LIVE_KEY);
      }
      if (canRenderToPane()) {
        if (data.is_today && respDate && todayViewDate === respDate) {
          todayViewDate = "";
          syncTodayHash("");
        }
        renderTodayView(data, "", { live: isSilent && !opts.noLiveAnim });
      }
      return data;
    } catch {
      if (!isSilent && canRenderToPane()) {
        if (!cached) renderTodayView(null, tx("today.loadFailed"));
        else setTodayLoadingSkeleton(false);
      }
      return null;
    } finally {
      if (!isSilent && _todayFgPending === seq) {
        _todayFgPending = 0;
        if (todayViewActive && seq === _todayReqSeq && todaySkelEl && !todaySkelEl.hidden) {
          setTodayLoadingSkeleton(false);
        }
      }
    }
  }

  let _todayMainCleanSig = "";
  let _todayMainEnterH = 0;
  function hasPendingLiveSuperUpdate() {
    if (typeof LIVE_SUPER === "undefined") return false;
    const mask = (typeof liveUpdateMask === "number" ? liveUpdateMask : 0)
      | (typeof deferredScrollMask === "number" ? deferredScrollMask : 0)
      | (typeof deferredViewportMask === "number" ? deferredViewportMask : 0)
      | (typeof deferredSheetMask === "number" ? deferredSheetMask : 0);
    return (mask & LIVE_SUPER) !== 0;
  }
  function computeTodayMainRestoreSig(scWidth = -1, scHeight = -1) {
    if (typeof superBodyKey !== "string" || !superBodyKey) return "";
    if (typeof activeThreadRoot !== "undefined" && activeThreadRoot) return "";
    if (typeof anchorWin !== "undefined" && anchorWin) return "";
    if (typeof pendingTopicSwitch !== "undefined" && pendingTopicSwitch?.skelEl) return "";
    if (typeof unreadAnchorApplied !== "undefined" && !unreadAnchorApplied) return "";
    if (typeof unreadSepDirty !== "undefined" && unreadSepDirty) return "";
    if (hasPendingLiveSuperUpdate()) return "";
    const box = $("#super-thread");
    if (!box || !box.firstElementChild) return "";
    const sc = (scWidth < 0 || scHeight < 0) ? viewScroller("collie") : null;
    const cw = Math.round(scWidth >= 0 ? scWidth : (sc?.clientWidth || 0));
    const ch = Math.round(scHeight >= 0 ? scHeight : (sc?.clientHeight || 0));
    if (cw <= 0 || ch <= 0) return "";
    const entries = Array.isArray(sup?.entries) ? sup.entries : [];
    const lastE = entries.length ? entries[entries.length - 1] : null;
    const r = sup?.router || {};
    const pendN = typeof activePending === "function" ? activePending().length : (Array.isArray(sup?.pending) ? sup.pending.length : 0);
    const pinN = typeof activePinned === "function" ? activePinned().length : (Array.isArray(sup?.pinned) ? sup.pinned.length : 0);
    const openFile = !$("#file-view")?.hidden ? (typeof fvCur !== "undefined" ? (fvCur?.reqPath || "") : "") : "";
    const theme = document.documentElement?.dataset?.theme || "";
    const fastSig = typeof lastSuperFastSig === "string" ? lastSuperFastSig : "";
    const dayStamp = typeof dayBounds === "function" ? dayBounds() : "";
    const liveGen = typeof liveSuperGen === "number" ? liveSuperGen : 0;
    const repSig = (typeof replyTo !== "undefined" && replyTo) ? `${replyTo.entry || ""}:${replyTo.mode || ""}` : "";
    return [
      superBodyKey,
      fastSig,
      liveGen,
      dayStamp,
      cw,
      ch,
      entries.length,
      lastE?.id || "",
      lastE?.at || "",
      String(lastE?.text || "").length,
      Array.isArray(older) ? older.length : 0,
      Array.isArray(pendingSays) ? pendingSays.length : 0,
      typeof pendingChatDeletes !== "undefined" && pendingChatDeletes ? pendingChatDeletes.size : 0,
      r.status || "",
      r.turn_kind || "",
      r.alive ? 1 : 0,
      r.handover ? 1 : 0,
      sup?.paused ? 1 : 0,
      Number(sup?.queued) || 0,
      pendN,
      pinN,
      typeof readCursorId !== "undefined" ? (readCursorId || "") : "",
      typeof sessionUnreadMarkerId !== "undefined" ? (sessionUnreadMarkerId || "") : "",
      typeof openInlineDecisionId !== "undefined" ? (openInlineDecisionId || "") : "",
      repSig,
      typeof flashEntry !== "undefined" && flashEntry?.until > Date.now() ? (flashEntry.id || "") : "",
      openFile,
      curLang(),
      theme,
    ].join("|");
  }

  function setTodayMainHidden(hidden) {
    if (hidden && typeof clearFeedSelectionCache === "function") clearFeedSelectionCache();
    for (const el of [$("#super-thread"), $("#super-working")]) {
      if (!el) continue;
      if (hidden) {
        el.setAttribute?.("aria-hidden", "true");
        if ("inert" in el) el.inert = true;
      } else {
        el.removeAttribute?.("aria-hidden");
        if ("inert" in el) el.inert = false;
      }
    }
  }

  function setTodayPaneA11yHidden(hidden) {
    if (!todayPaneEl) return;
    if (hidden) {
      todayPaneEl.setAttribute?.("aria-hidden", "true");
      if ("inert" in todayPaneEl) todayPaneEl.inert = true;
    } else {
      todayPaneEl.removeAttribute?.("aria-hidden");
      if ("inert" in todayPaneEl) todayPaneEl.inert = false;
    }
  }

  function cancelTodaySwitchAnim(opts = null) {
    $("#v-collie")?.classList?.remove?.("is-today-switching");
    todayPaneEl?.classList?.remove?.("is-today-exiting");
    if (!opts?.skipFinalizeHidden && todayPaneEl && !todayPaneEl.classList?.contains?.("is-mn-out") && !todayPaneEl.classList?.contains?.("is-edge-dragging")) {
      const wantHidden = !todayViewActive;
      todayPaneEl.hidden = wantHidden;
      setTodayPaneA11yHidden(wantHidden);
    }
  }

  function enterTodayView(dateStr = "", opts = {}) {
    if (!todayPaneEl) return;
    _todayNeedsBatchDepth++;
    try {
      if (typeof cancelMobileDrawerFocusRestore === "function") cancelMobileDrawerFocusRestore();
      if (typeof closeInlineRefSuggest === "function") closeInlineRefSuggest();
      if (typeof captureMobSegGeomForNextSync === "function") captureMobSegGeomForNextSync();
      syncTodaySectionCaps();
      const preTdSc = todayScroller();
      const prevTdScrollTop = preTdSc ? (Number(preTdSc.scrollTop) || 0) : 0;
    clearTodayIdleWarm();
    if (_todayRefreshTimer) { clearTimeout(_todayRefreshTimer); _todayRefreshTimer = 0; }
    const cleanDate = String(dateStr || "").trim();
    const wasActive = todayViewActive;
    if (!wasActive && typeof disarmTodayLive === "function") disarmTodayLive();
    const fromTopic = !!(opts.fromTopicReturn || activeThreadRoot);
    const fromTarget = fromTopic
      ? { type: "topic", rootId: activeThreadRoot || "", topic: typeof _topicFilterFallbackTopic !== "undefined" ? _topicFilterFallbackTopic : "" }
      : { type: "main" };
    const slideDir = (!wasActive && !opts.immediate && !opts.skipSlideAnim && typeof _tfResolveDir === "function")
      ? _tfResolveDir(fromTarget, { type: "today" })
      : "";
    const effDate = (!cleanDate && opts.fromTopicReturn && _todaySavedScrollPos?.date) ? _todaySavedScrollPos.date : cleanDate;
    const nextTodayDate = isServerTodayYMD(effDate) ? "" : effDate;
    const restoreTodayTop = (fromTopic && _todaySavedScrollPos && _todaySavedScrollPos.date === nextTodayDate)
      ? _todaySavedScrollPos.scrollTop
      : null;
    _todaySavedScrollPos = null;
    const mainSc = view === "collie" ? viewScroller("collie") : null;
    const oldTopicTop = fromTopic && mainSc ? Math.max(0, mainSc.scrollTop || 0) : 0;
    const oldScH = mainSc ? mainSc.clientHeight : 0;
    if (activeThreadRoot) {
      _todayMainCleanSig = "";
      _todayMainEnterH = 0;
      if (typeof _topicFilterSavedMainPos !== "undefined" && _topicFilterSavedMainPos) {
        _todaySavedMainPos = _topicFilterSavedMainPos;
      }
      exitTopicFilter({ rerender: false, skipHash: true, immediate: true, keepSubOrigin: true, forToday: true });
    } else if (!wasActive && view === "collie") {
      const scW = mainSc ? mainSc.clientWidth : 0;
      const scH = oldScH;
      if (mainSc && scH > 0 && typeof captureColliePos === "function") {
        _todaySavedMainPos = captureColliePos(mainSc);
      }
      if (mainSc && !fromTopic && scH > 0 && typeof parkOffscreenSuperRows === "function") {
        parkOffscreenSuperRows(mainSc, { minRows: 12, tightBuf: true, keepDuringScroll: true, reuseIfParked: true });
      }
      _todayMainEnterH = scH > 0 ? scH : 0;
      _todayMainCleanSig = fromTopic ? "" : computeTodayMainRestoreSig(scW, scH);
    } else if (!wasActive) {
      _todayMainCleanSig = "";
      _todayMainEnterH = 0;
    }
    if (!wasActive || nextTodayDate !== todayViewDate) {
      _todayRecentAttnOnly = false;
      _todayUnreadOnly = false;
    }
    todayViewActive = true;
    todayViewDate = nextTodayDate;
    if (!opts.skipHash) syncTodayHash(todayViewDate);
    // Call syncMobileHomeTopbar BEFORE mutating .is-today-view so thumb pre-reads stay reflow-free.
    const topbarOpts = opts.immediate ? { immediate: true } : null;
    if (typeof syncTopicStageUI === "function") {
      _tsbUiSig = "";
      syncTopicStageUI(null, null, topbarOpts);
    } else if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar(topbarOpts);
    syncTodayMobBar();
    renderTodayNeeds({ fromRenderToday: true });
    if (typeof pendingOpen !== "undefined" && pendingOpen) {
      pendingOpen = false;
      const pw = $("#pending-wrap");
      pw?.classList?.remove?.("open");
      const pl = $("#pending-list");
      if (pl) pl.hidden = true;
      if (typeof closePendingMoreMenu === "function") closePendingMoreMenu();
    }
    const vCollieEl = $("#v-collie");
    if (!wasActive) armTodayNotesTrans(vCollieEl, !!opts.immediate);
    if (typeof syncNotebookVisibility === "function") syncNotebookVisibility({ immediate: !!opts.immediate });
    if (typeof syncNotebookRefSections === "function") syncNotebookRefSections();
    const box = $("#super-thread");
    const wantPairedPop = !wasActive && !opts.immediate && fromTopic && !!opts.swipeFrom && narrow()
      && (opts.navKind == null || opts.navKind === "pop")
      && !!box && typeof playMobNavPairAnim === "function"
      && (typeof gmLive !== "function" || gmLive());
    cancelTodaySwitchAnim({ skipFinalizeHidden: true });
    if (wantPairedPop && typeof cancelAllMobNavAnims === "function") cancelAllMobNavAnims();
    if (wantPairedPop && box) {
      vCollieEl?.classList?.add?.("is-today-switching");
      box.classList?.add?.("is-mn-out");
      if (box.style && oldScH > 0) box.style.setProperty?.("--mn-h", `${Math.round(oldScH)}px`);
    }
    setTodayMainHidden(true);
    vCollieEl?.classList?.add?.("is-today-view");
    if (typeof syncComposerSuggest === "function") syncComposerSuggest({ clear: true });
    todayPaneEl.hidden = false;
    setTodayPaneA11yHidden(false);
    todayPaneEl.classList?.remove?.("is-today-in");
    const jumpBtn = $("#super-jump");
    if (jumpBtn) jumpBtn.hidden = true;
    if (typeof ScrollController !== "undefined") {
      ScrollController.cancelAnchors?.();
      ScrollController.releaseBottomStick?.({ clearRestore: true, cancelRAF: true });
    }
    const tdSc = preTdSc || todayScroller();
    let preRenderedCached = false;
    if (!wasActive) {
      const preCached = getTodayCached(todayViewDate);
      if (restoreTodayTop !== null) {
        _todayNeedScrollTop = false;
        _todayPendingRestoreTop = restoreTodayTop;
        if (tdSc) tdSc.scrollTop = restoreTodayTop;
      } else {
        _todayPendingRestoreTop = null;
        _todayNeedScrollTop = true;
        if (!preCached) setTodayScrollTopIfNeeded(tdSc, 0, prevTdScrollTop);
      }
      if (preCached) {
        preRenderedCached = true;
        // On topic return (restoreTodayTop !== null), never pass restoreTodayTop as knownScrollTop
        // because pre-render tdSc.scrollTop may have been clamped by a shorter previous DOM.
        renderTodayView(preCached, "", { knownScrollTop: restoreTodayTop !== null ? -1 : prevTdScrollTop });
      }
    }
    let pairedPopStarted = false;
    if (!wasActive && !opts.immediate && narrow() && wantPairedPop && box) {
      pairedPopStarted = playMobNavPairAnim({
        inEl: todayPaneEl,
        inKind: "pop",
        outEl: box,
        outKind: "pop-out",
        sc: mainSc,
        outScrollTop: oldTopicTop,
        scH: oldScH,
        skipTodaySwitch: true,
        swipeFrom: opts.swipeFrom || null,
        onOutCleanup: (el) => {
          vCollieEl?.classList?.remove?.("is-today-switching");
          try { el.scrollTop = 0; } catch {}
        },
      });
    } else if (typeof cancelMobNavAnim === "function") {
      cancelMobNavAnim(todayPaneEl);
      if (box) cancelMobNavAnim(box);
    }
    if (wantPairedPop && !pairedPopStarted && box) {
      vCollieEl?.classList?.remove?.("is-today-switching");
      box.classList?.remove?.("is-mn-out", "is-mn-pop-out");
      if (box.style) { box.style.removeProperty?.("--mn-top"); box.style.removeProperty?.("--mn-h"); }
      try { box.scrollTop = 0; } catch {}
    }
    if (slideDir && !pairedPopStarted && view === "collie" && typeof playTfAnim === "function") {
      playTfAnim(todayPaneEl, slideDir, { immediate: !!opts.immediate });
    }
    loadTodayView(todayViewDate, preRenderedCached ? { skipCachedRender: true } : {});
    } finally {
      _todayNeedsBatchDepth--;
      if (_todayNeedsBatchDepth <= 0) {
        _todayNeedsBatchDepth = 0;
        _todayNeedsBatchVal = null;
        _todayCapsBatch = null;
      }
    }
  }

  let _todaySentHintTimer = 0;
  let _todaySentHintEl = null;
  function dismissTodaySentHint() {
    if (_todaySentHintTimer) { clearTimeout(_todaySentHintTimer); _todaySentHintTimer = 0; }
    if (_todaySentHintEl) {
      _todaySentHintEl.remove();
      _todaySentHintEl = null;
    }
  }
  function showTodaySentHint(sentId = "") {
    if (!todayViewActive || view !== "collie" || (typeof activeThreadRoot !== "undefined" && activeThreadRoot)) return null;
    const composer = $("#super-composer");
    if (!composer || typeof document.createElement !== "function") return null;
    dismissTodaySentHint();
    const hint = document.createElement("div");
    hint.id = "today-sent-hint";
    hint.className = "today-sent-hint";
    hint.setAttribute("role", "status");
    hint.setAttribute("aria-live", "polite");
    if (sentId) hint.dataset.entryId = String(sentId);
    const msg = document.createElement("span");
    msg.className = "tsh-msg";
    msg.textContent = tx("today.sentStay", "已发送");
    const sep = document.createElement("span");
    sep.className = "tsh-sep";
    sep.setAttribute("aria-hidden", "true");
    sep.textContent = "·";
    const act = document.createElement("button");
    act.type = "button";
    act.className = "tsh-act";
    act.textContent = tx("today.sentView", "查看");
    let hovered = false, focused = false;
    const arm = (ms = 4200) => {
      if (_todaySentHintEl !== hint) return;
      if (_todaySentHintTimer) { clearTimeout(_todaySentHintTimer); _todaySentHintTimer = 0; }
      if (hovered || focused) return;
      _todaySentHintTimer = setTimeout(() => {
        if (_todaySentHintEl !== hint) return;
        _todaySentHintTimer = 0;
        dismissTodaySentHint();
      }, ms);
    };
    act.addEventListener("click", () => {
      const targetId = String(sentId || hint.dataset.entryId || "").trim();
      dismissTodaySentHint();
      if (todayViewActive) {
        exitTodayView({ skipRestoreMain: true, rerender: false });
        if (typeof clearCollieDeferredNew === "function") clearCollieDeferredNew();
        if (typeof anchorWin !== "undefined" && anchorWin && typeof exitAnchorWindowToTail === "function") {
          exitAnchorWindowToTail();
        }
        if (typeof isKbFlipActive === "function" && isKbFlipActive() && typeof clearKbFlip === "function") {
          clearKbFlip({ flushVH: true });
        }
        pendingUnreadAnchorOnVisible = false;
        pendingResumeAnchor = false;
        if (typeof clearScrollReadTimer === "function") clearScrollReadTimer();
        ScrollController.cancelUnreadAnchor?.({ clearAllRestore: true });
        ScrollController.setBottomStick?.(true);
        unreadAnchorApplied = true;
        if (typeof clearUpdateReloadPassiveReadPause === "function") clearUpdateReloadPassiveReadPause();
        sessionUnreadMarkerId = "";
        preservedUpdateUnreadMarkerId = "";
        skippedUnreadReturn = null;
        if (typeof commitChatRead === "function") {
          const latestId = typeof latestPersistedEntryId === "function" ? latestPersistedEntryId() : "";
          const readTarget = (typeof entryIdNum === "function" && entryIdNum(latestId) > entryIdNum(targetId))
            ? latestId
            : (targetId || latestId);
          if (readTarget) commitChatRead(readTarget, { immediate: true, timelineOnly: true });
        }
        if (typeof renderSuper === "function") renderSuper({ scrollBottom: true, noEnterAnim: true, deferMenu: true });
        const sc = view === "collie" && typeof viewScroller === "function" ? viewScroller("collie") : null;
        if (sc && typeof scheduleUnparkSuperRows === "function") scheduleUnparkSuperRows(sc, { delayMs: 260 });
      } else if (view === "collie" && typeof renderSuper === "function") {
        renderSuper({ scrollBottom: true });
      }
    });
    hint.addEventListener("mouseenter", () => {
      if (_todaySentHintEl !== hint) return;
      hovered = true;
      if (_todaySentHintTimer) { clearTimeout(_todaySentHintTimer); _todaySentHintTimer = 0; }
    });
    hint.addEventListener("mouseleave", () => {
      if (_todaySentHintEl !== hint) return;
      hovered = false;
      arm(1600);
    });
    hint.addEventListener("focusin", () => {
      if (_todaySentHintEl !== hint) return;
      focused = true;
      if (_todaySentHintTimer) { clearTimeout(_todaySentHintTimer); _todaySentHintTimer = 0; }
    });
    hint.addEventListener("focusout", (e) => {
      if (_todaySentHintEl !== hint) return;
      if (e?.relatedTarget && hint.contains?.(e.relatedTarget)) return;
      focused = false;
      arm(1600);
    });
    hint.append(msg, sep, act);
    composer.append(hint);
    _todaySentHintEl = hint;
    arm();
    return hint;
  }

  function exitTodayView(opts = {}) {
    if (!todayViewActive) return;
    return withTodayNeedsBatch(() => {
      if (typeof captureMobSegGeomForNextSync === "function") captureMobSegGeomForNextSync();
      dismissTodaySentHint();
      if (typeof cancelMobileDrawerFocusRestore === "function") cancelMobileDrawerFocusRestore();
      cancelAllTodayListAnims(true);
      if (typeof disarmTodayLive === "function") disarmTodayLive();
      const tdSc = todayScroller();
      if (opts.enteringTopic && view === "collie") {
        _todaySavedScrollPos = { date: todayViewDate || "", scrollTop: Math.max(0, Number(tdSc?.scrollTop) || 0) };
      } else {
        _todaySavedScrollPos = null;
      }
      // Read main chat viewport geometry BEFORE any DOM mutations to avoid click-frame forced reflow.
      const preSc = view === "collie" ? viewScroller("collie") : null;
      const preScW = preSc ? preSc.clientWidth : 0;
      const preScH = preSc ? preSc.clientHeight : 0;
      const preScTop = preSc ? (Number(preSc.scrollTop) || 0) : 0;
      const preScDist = (preSc && preScH > 0) ? Math.max(0, (Number(preSc.scrollHeight) || 0) - preScTop - preScH) : 0;
      const cleanMainSig = _todayMainCleanSig;
      _todayMainCleanSig = "";
      _todayMainEnterH = 0;
      const canFastRestore = !opts.enteringTopic && opts.rerender !== false && view === "collie"
        && !opts.skipRestoreMain
        && !!cleanMainSig && cleanMainSig === computeTodayMainRestoreSig(preScW, preScH);

      todayViewActive = false;
      todayViewDate = "";
      _todayRecentAttnOnly = false;
      _todayUnreadOnly = false;
      _todayNeedScrollTop = false;
      _todayPendingRestoreTop = null;
      _todayFgPending = 0;
      clearTodayBoundaryTimer();
      if (_todayResizeTimer) { clearTimeout(_todayResizeTimer); _todayResizeTimer = 0; }
      if (!opts.enteringTopic && !opts.skipHash) syncTodayHash("");
      if (!opts.enteringTopic && typeof _collieSubEntryOrigin !== "undefined") _collieSubEntryOrigin = "";
      // Call syncMobileHomeTopbar BEFORE any DOM mutations (including cancelTodaySwitchAnim / skeleton / .is-today-view)
      // so rapid-tap thumb offset reads stay 100% forced-reflow free.
      const topbarOpts = opts.immediate ? { immediate: true } : null;
      if (!opts.enteringTopic && typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar(topbarOpts);
      setTodayLoadingSkeleton(false);
      cancelTodaySwitchAnim({ skipFinalizeHidden: true });
      if (typeof cancelMobNavAnim === "function") {
        cancelMobNavAnim(todayPaneEl);
        cancelMobNavAnim(todayBodyEl);
        cancelMobNavAnim($("#super-thread"));
      }
      if (!opts.enteringTopic && typeof syncTopicStageUI === "function") {
        _tsbUiSig = "";
        syncTopicStageUI(null, null, topbarOpts);
      }
      if (!opts.enteringTopic) syncTodayMobBar();
      if (opts.enteringTopic) _todayNeedsLiveArmed = false;
      else renderTodayNeeds({ fromRenderToday: true });
      const vCollieEl = $("#v-collie");
      armTodayNotesTrans(vCollieEl, !!opts.immediate);
      if (typeof syncNotebookVisibility === "function") syncNotebookVisibility({ immediate: !!opts.immediate });
      if (typeof syncNotebookRefSections === "function") syncNotebookRefSections();
      setTodayMainHidden(false);
    vCollieEl?.classList?.remove?.("is-today-view");
    if (todayPaneEl) {
      todayPaneEl.hidden = true;
      setTodayPaneA11yHidden(true);
      todayPaneEl.classList?.remove?.("is-today-in", "is-today-exiting");
    }
    if (!cachePreAuth && view === "collie" && typeof loadNotebook === "function"
      && typeof notesOpen !== "undefined" && notesOpen
      && (typeof notebookData === "undefined" || !notebookData)) {
      loadNotebook(false);
    }
    if (!opts.enteringTopic && opts.rerender !== false && view === "collie") {
      const saved = _todaySavedMainPos;
      _todaySavedMainPos = null;
      const deferMenu = !opts.immediate;
      const box = $("#super-thread");
      if (!opts.immediate && !opts.skipSlideAnim && typeof playTfAnim === "function") playTfAnim(box, "prev", { immediate: !!opts.immediate });
      else if (typeof cancelTfAnim === "function") cancelTfAnim(box);
      if (typeof cancelMobNavAnim === "function") cancelMobNavAnim(box);
      if (canFastRestore) {
        // Main chat DOM and scrollTop were never disturbed — only reconcile ScrollController state & badges.
        const sc = preSc || viewScroller("collie");
        if (sc && typeof ScrollController !== "undefined") {
          const curTop = preSc ? preScTop : (Number(sc.scrollTop) || 0);
          if (saved && !saved.atBottom) {
            ScrollController.clearRestore?.();
            ScrollController.readingPosition = { ...saved, atBottom: false, pinScreen: false, useFromBottom: false, scrollTop: curTop };
            if (typeof updateSuperJump === "function") updateSuperJump({ dist: preScDist });
          } else {
            ScrollController.cancelRevealScroll?.();
            ScrollController.setBottomStick?.(true);
            ScrollController.clearRestore?.();
            ScrollController.readingPosition = { atBottom: true, scrollTop: curTop };
            if (typeof updateSuperJump === "function") updateSuperJump({ dist: 0 });
            if (typeof captureViewScroll === "function") captureViewScroll("collie", null, navCur, { atBottom: true, scrollTop: curTop });
            if (typeof maybeScheduleReadAtBottom === "function") maybeScheduleReadAtBottom({ dist: preScDist });
          }
          if (typeof scheduleUnparkSuperRows === "function") scheduleUnparkSuperRows(sc, { delayMs: 320 });
        }
        if (typeof syncCollieInlineFocus === "function") syncCollieInlineFocus();
        if (typeof scheduleTopicReadSync === "function" && typeof _hasAnyTopicUnread !== "undefined" && _hasAnyTopicUnread) {
          scheduleTopicReadSync({ allowDwellArm: true });
        }
        if (typeof reconcileFloatingRefSuggest === "function") reconcileFloatingRefSuggest();
        if (typeof syncComposerSuggest === "function") syncComposerSuggest();
      } else {
        if (opts.skipRestoreMain) {
          renderSuper({ noEnterAnim: true, deferMenu });
        } else {
          renderSuper({
            noEnterAnim: true,
            deferMenu,
            ...(saved && !saved.atBottom ? { restore: saved } : { scrollBottom: true }),
          });
        }
      }
    } else {
      _todaySavedMainPos = null;
    }
    });
  }

  function scheduleTodayIdleWarm() {
    if (!todayPaneEl || _todayIdleWarmIdle || _todayIdleWarmTimer || _todayIdleWarmRAF) return;
    if (todayViewActive || view !== "collie" || cachePreAuth || document.hidden) return;
    const run = () => {
      clearTodayIdleWarm();
      if (todayViewActive || view !== "collie" || cachePreAuth || document.hidden) return;
      _todayMobFetchedAt = Date.now();
      loadTodayView("", { silent: true });
    };
    const armIdle = () => {
      if (todayViewActive || view !== "collie" || cachePreAuth || document.hidden) return;
      if (_todayIdleWarmIdle || _todayIdleWarmTimer) return;
      if (typeof requestIdleCallback === "function") {
        _todayIdleWarmIdle = requestIdleCallback(run, { timeout: 2500 });
      } else {
        _todayIdleWarmTimer = setTimeout(run, 400);
      }
    };
    if (typeof requestAnimationFrame === "function") {
      let ran1 = false;
      const id1 = requestAnimationFrame(() => {
        ran1 = true;
        _todayIdleWarmRAF = 0;
        if (todayViewActive || view !== "collie" || cachePreAuth || document.hidden) return;
        let ran2 = false;
        const id2 = requestAnimationFrame(() => {
          ran2 = true;
          _todayIdleWarmRAF = 0;
          armIdle();
        });
        if (!ran2) _todayIdleWarmRAF = id2;
      });
      if (!ran1) _todayIdleWarmRAF = id1;
    } else {
      armIdle();
    }
  }

  function flushDeferredTodayWarmAfterBoot() {
    if (!_todayBootWarmDeferred) return;
    _todayBootWarmDeferred = false;
    if (todayViewActive || view !== "collie" || cachePreAuth || document.hidden || _todayMobFetchedAt) return;
    scheduleTodayIdleWarm();
  }

  function scheduleTodayRefresh(sig = "") {
    syncTodayMobBar();
    const sigChanged = !!sig && sig !== _todayLastSig;
    if (sig) _todayLastSig = sig;
    const wantLiveToday = todayViewActive && isServerTodayYMD(todayViewDate);
    const staleWarm = !_todayMobFetchedAt || (Date.now() - _todayMobFetchedAt > 30000);
    const wantWarm = !todayViewActive && (sigChanged || staleWarm);
    if (!wantLiveToday && !wantWarm) return;
    if (wantWarm && !_todayMobFetchedAt) {
      if (typeof bootInFlight !== "undefined" && bootInFlight) {
        _todayBootWarmDeferred = true;
      } else {
        scheduleTodayIdleWarm();
      }
      return;
    }
    if (_todayRefreshTimer) return;
    _todayRefreshTimer = setTimeout(() => {
      _todayRefreshTimer = 0;
      if (view !== "collie" || cachePreAuth || document.hidden) return;
      if (todayViewActive && isServerTodayYMD(todayViewDate)) {
        loadTodayView("", { silent: true });
      } else if (!todayViewActive) {
        scheduleTodayIdleWarm();
      }
    }, 900);
  }

  function activateTodayRow(row) {
    if (!row) return;
    const rootId = String(row.dataset?.tdRoot || "").trim();
    const latestId = String(row.dataset?.tdLatest || rootId).trim();
    const topic = String(row.dataset?.tdTopic || "").trim();
    if (rootId) {
      enterTopicFilter(rootId, latestId, latestId, { fallbackTopic: topic });
    } else if (topic) {
      openTopicByTitle(topic, { fromSearch: false });
    } else if (latestId && typeof jumpToEntry === "function") {
      exitTodayView({ skipRestoreMain: true, immediate: true });
      jumpToEntry(latestId);
    }
  }

  todayHeadBtnEl?.addEventListener("click", (e) => {
    stopEv(e);
    enterTodayView();
  });
  function navigateTodayToDate(rawDate, animDir) {
    const d = String(rawDate || "").trim();
    if (!d) return;
    _todayRecentAttnOnly = false;
    _todayUnreadOnly = false;
    todayViewDate = isServerTodayYMD(d) ? "" : d;
    if (todayViewDate) clearTodayBoundaryTimer();
    _todayPendingRestoreTop = null;
    _todayNeedScrollTop = true;
    const sc = todayScroller();
    if (sc) sc.scrollTop = 0;
    syncTodayHash(todayViewDate);
    if (animDir && typeof playMobNavAnim === "function") playMobNavAnim(todayBodyEl, animDir);
    loadTodayView(todayViewDate);
  }
  todayTodayBtn?.addEventListener("click", (e) => {
    stopEv(e);
    if (todayTodayBtn.hidden) return;
    navigateTodayToDate(todayTodayBtn.dataset?.tdDate, "day-next");
  });
  todayPrevBtn?.addEventListener("click", (e) => {
    stopEv(e);
    if (todayPrevBtn.getAttribute("aria-disabled") === "true") return;
    navigateTodayToDate(todayPrevBtn.dataset?.tdDate, "day-prev");
  });
  todayNextBtn?.addEventListener("click", (e) => {
    stopEv(e);
    if (todayNextBtn.getAttribute("aria-disabled") === "true") return;
    navigateTodayToDate(todayNextBtn.dataset?.tdDate, "day-next");
  });
  todayPaneEl?.addEventListener("click", (e) => {
    const filterUnreadBtn = e.target?.closest?.("[data-td-filter-unread]");
    if (filterUnreadBtn) {
      stopEv(e);
      if (_todayData) {
        const unreadCount = countTodayUnread(_todayData);
        _todayUnreadOnly = unreadCount > 0 ? !_todayUnreadOnly : false;
        if (_todayUnreadOnly) _todayRecentAttnOnly = false;
        cancelAllTodayListAnims(false);
        renderTodayView(_todayData);
      }
      return;
    }
    const markAllReadBtn = e.target?.closest?.("[data-td-mark-all-read]");
    if (markAllReadBtn) {
      stopEv(e);
      markTodayAllRead();
      return;
    }
    const filterAttnBtn = e.target?.closest?.("[data-td-filter-attn]");
    if (filterAttnBtn) {
      stopEv(e);
      if (_todayData) {
        const attnCount = (Array.isArray(_todayData.recent) ? _todayData.recent : []).filter(isTodayRecentNeedsYou).length;
        _todayRecentAttnOnly = attnCount > 0 ? !_todayRecentAttnOnly : false;
        if (_todayRecentAttnOnly) _todayUnreadOnly = false;
        cancelAllTodayListAnims(false);
        renderTodayView(_todayData);
      }
      return;
    }
    const askSumBtn = e.target?.closest?.("[data-td-ask-summary]");
    if (askSumBtn) {
      stopEv(e);
      prefillTodaySummaryToMain();
      return;
    }
    const strayPaneBtn = e.target?.closest?.("[data-td-need-stray-pane]");
    if (strayPaneBtn) {
      stopEv(e);
      const pid = String(strayPaneBtn.dataset?.tdNeedStrayPane || "").trim();
      if (!pid) return;
      if (typeof openDetailChat === "function") openDetailChat(pid);
      else location.hash = "#/p/" + encodeURIComponent(pid);
      return;
    }
    const strayExtBtn = e.target?.closest?.("[data-td-need-stray-ext]");
    if (strayExtBtn) {
      stopEv(e);
      const xid = String(strayExtBtn.dataset?.tdNeedStrayExt || "").trim();
      if (!xid) return;
      location.hash = "#/x/" + encodeURIComponent(xid);
      return;
    }
    const needAskBtn = e.target?.closest?.("[data-td-need-ask]");
    if (needAskBtn) {
      stopEv(e);
      const pid = String(needAskBtn.dataset?.tdNeedAsk || "").trim();
      if (pid && typeof openPendingAskContext === "function") openPendingAskContext(pid);
      return;
    }
    const needJumpBtn = e.target?.closest?.("[data-td-need-jump]");
    if (needJumpBtn) {
      stopEv(e);
      const eid = String(needJumpBtn.dataset?.tdNeedJump || "").trim();
      if (eid && typeof jumpToEntry === "function") jumpToEntry(eid);
      return;
    }
    const needPickBtn = e.target?.closest?.("[data-td-need-pick-id]");
    if (needPickBtn) {
      stopEv(e);
      handleTodayNeedInlinePick(needPickBtn);
      return;
    }
    const toggleQuietBtn = e.target?.closest?.("[data-td-toggle-quiet]");
    if (toggleQuietBtn) {
      stopEv(e);
      if (_todayData) {
        const quietArr = Array.isArray(_todayData.quiet) ? _todayData.quiet : [];
        if (_todayExpanded.quiet) {
          _todayExpanded.quiet = false;
          _todayQuietShown = 0;
          stepTodayQuiet(quietArr, "collapse", 0);
        } else {
          _todayExpanded.quiet = true;
          _todayQuietShown = Math.min(quietArr.length, TODAY_STEP_SIZE);
          stepTodayQuiet(quietArr, "expand", _todayQuietShown);
        }
      }
      return;
    }
    const quietMoreBtn = e.target?.closest?.("[data-td-quiet-more]");
    if (quietMoreBtn) {
      stopEv(e);
      if (_todayData) {
        const quietArr = Array.isArray(_todayData.quiet) ? _todayData.quiet : [];
        const curShown = _todayQuietShown > 0
          ? Math.min(quietArr.length, _todayQuietShown)
          : Math.min(quietArr.length, TODAY_STEP_SIZE);
        const remaining = Math.max(0, quietArr.length - curShown);
        _todayExpanded.quiet = true;
        _todayQuietShown = remaining <= TODAY_STEP_SIZE ? quietArr.length : curShown + TODAY_STEP_SIZE;
        stepTodayQuiet(quietArr, "expand", _todayQuietShown);
      }
      return;
    }
    const quietCollapseBtn = e.target?.closest?.("[data-td-quiet-collapse]");
    if (quietCollapseBtn) {
      stopEv(e);
      if (_todayData) {
        const quietArr = Array.isArray(_todayData.quiet) ? _todayData.quiet : [];
        _todayExpanded.quiet = false;
        _todayQuietShown = 0;
        stepTodayQuiet(quietArr, "collapse", 0);
      }
      return;
    }
    const collapseBtn = e.target?.closest?.("[data-td-collapse-sec]");
    if (collapseBtn) {
      stopEv(e);
      const sec = String(collapseBtn.dataset?.tdCollapseSec || "").trim();
      if (sec && Object.prototype.hasOwnProperty.call(_todayExpanded, sec) && _todayData) {
        _todayExpanded[sec] = false;
        if (Object.prototype.hasOwnProperty.call(_todayExtraShown, sec)) _todayExtraShown[sec] = 0;
        if (Object.prototype.hasOwnProperty.call(_todayManualLock, sec)) {
          syncTodaySectionCaps();
          _todayManualLock[sec] = true;
          _todayManualCap[sec] = TODAY_SECTION_CAP[sec] || 4;
        }
        stepTodaySection(sec, "collapse");
      }
      return;
    }
    const toggleBtn = e.target?.closest?.("[data-td-toggle-sec]");
    if (toggleBtn) {
      stopEv(e);
      const sec = String(toggleBtn.dataset?.tdToggleSec || "").trim();
      if (sec && Object.prototype.hasOwnProperty.call(_todayExpanded, sec) && _todayData) {
        const list = sec === "recent"
          ? (Array.isArray(_todayData.recent) ? _todayData.recent : [])
          : (sec === "done"
            ? (Array.isArray(_todayData.done) ? _todayData.done : [])
            : (Array.isArray(_todayData.remaining_timers) ? _todayData.remaining_timers : []));
        const total = list.length;
        const baseCap = effectiveTodayCap(sec);
        const visCount = todayVisibleCount(sec, total);
        const remaining = Math.max(0, total - visCount);
        let dir = "expand";
        if (remaining <= 0) {
          dir = "collapse";
          _todayExpanded[sec] = false;
          if (Object.prototype.hasOwnProperty.call(_todayExtraShown, sec)) _todayExtraShown[sec] = 0;
          if (Object.prototype.hasOwnProperty.call(_todayManualLock, sec)) {
            syncTodaySectionCaps();
            _todayManualLock[sec] = true;
            _todayManualCap[sec] = TODAY_SECTION_CAP[sec] || 4;
          }
        } else if (remaining <= TODAY_STEP_SIZE) {
          _todayExpanded[sec] = true;
          if (Object.prototype.hasOwnProperty.call(_todayExtraShown, sec)) _todayExtraShown[sec] = 0;
          if (Object.prototype.hasOwnProperty.call(_todayManualLock, sec)) {
            _todayManualLock[sec] = true;
            _todayManualCap[sec] = 0;
          }
        } else {
          _todayExpanded[sec] = false;
          const nextExtra = Math.max(0, visCount - baseCap) + TODAY_STEP_SIZE;
          if (baseCap + nextExtra >= total) {
            _todayExpanded[sec] = true;
            if (Object.prototype.hasOwnProperty.call(_todayExtraShown, sec)) _todayExtraShown[sec] = 0;
          } else if (Object.prototype.hasOwnProperty.call(_todayExtraShown, sec)) {
            _todayExtraShown[sec] = nextExtra;
          }
          if (Object.prototype.hasOwnProperty.call(_todayManualLock, sec)) {
            _todayManualLock[sec] = true;
            _todayManualCap[sec] = 0;
          }
        }
        stepTodaySection(sec, dir);
      }
      return;
    }
    const retryBtn = e.target?.closest?.("[data-td-retry]");
    if (retryBtn) {
      stopEv(e);
      loadTodayView(todayViewDate);
      return;
    }
    const goDateBtn = e.target?.closest?.("[data-td-go-date]");
    if (goDateBtn) {
      stopEv(e);
      const d = String(goDateBtn.dataset?.tdGoDate || "").trim();
      if (d) {
        _todayRecentAttnOnly = false;
        _todayUnreadOnly = false;
        const curYMD = todayViewDate || todayDisplayAnchorYMD();
        const isNext = isServerTodayYMD(d) || (!!curYMD && d > curYMD);
        todayViewDate = isServerTodayYMD(d) ? "" : d;
        if (todayViewDate) clearTodayBoundaryTimer();
        _todayPendingRestoreTop = null;
        _todayNeedScrollTop = true;
        const sc = todayScroller();
        if (sc) sc.scrollTop = 0;
        syncTodayHash(todayViewDate);
        if (typeof playMobNavAnim === "function") playMobNavAnim(todayBodyEl, isNext ? "day-next" : "day-prev");
        loadTodayView(todayViewDate);
      }
      return;
    }
    const urlEl = e.target?.closest?.("[data-td-url]");
    if (urlEl) {
      e.stopPropagation();
      return;
    }
    const fileBtn = e.target?.closest?.("[data-td-file]");
    if (fileBtn) {
      stopEv(e);
      const fp = String(fileBtn.dataset?.tdFile || "").trim();
      const fn = String(fileBtn.dataset?.tdFileName || "").trim();
      if (fp) {
        if (typeof IMG_EXT !== "undefined" && IMG_EXT.test(fp) && typeof openLightbox === "function") {
          openLightbox([{ path: fp, alt: fn || fp }], 0);
        } else if (typeof openFile === "function") {
          openFile(fp);
        }
      }
      return;
    }
    const quoteBtn = e.target?.closest?.("[data-td-quote]");
    if (quoteBtn) {
      stopEv(e);
      const row = quoteBtn.closest?.(".td-row");
      if (!row) return;
      const latestId = String(row.dataset?.tdLatest || row.dataset?.tdRoot || "").trim();
      const title = String(row.dataset?.tdTitle || "").trim();
      const topic = String(row.dataset?.tdTopic || "").trim();
      const summary = String(row.dataset?.tdSummary || title).trim();
      if (typeof setReply === "function" && latestId) {
        const entryObj = (typeof findChatEntryById === "function" && findChatEntryById(latestId))
          || { id: latestId, role: "collie", text: summary, ...(topic ? { topic } : {}) };
        setReply(entryObj, { mode: "quote", ...(topic ? { topic } : {}), ...(summary ? { excerptText: summary } : {}) });
        focusNS($("#super-input"));
      }
      return;
    }
    const timerBtn = e.target?.closest?.("[data-td-timer]");
    if (timerBtn) {
      stopEv(e);
      const tmId = String(timerBtn.dataset?.tdTimer || "").trim();
      const rootId = String(timerBtn.dataset?.tdRoot || "").trim();
      const topic = String(timerBtn.dataset?.tdTopic || "").trim();
      if (rootId) {
        enterTopicFilter(rootId, "", rootId, { defaultBottom: true, fallbackTopic: topic });
        return;
      }
      if (topic) {
        openTopicByTitle(topic, { fromSearch: false });
        return;
      }
      pendingFocusTimerId = tmId;
      autoTab = "timers";
      store.set("autoTab", autoTab);
      if (location.hash === "#/auto") openAuto();
      else {
        location.hash = "#/auto";
        if (view !== "auto") route();
      }
      return;
    }
    const row = e.target?.closest?.(".td-row[data-td-open]");
    if (row) {
      const sel = typeof window !== "undefined" ? window.getSelection?.() : null;
      if (sel && !sel.isCollapsed && row.contains?.(sel.anchorNode)) return;
      stopEv(e);
      activateTodayRow(row);
    }
  });
  todayPaneEl?.addEventListener("keydown", (e) => {
    if (e.key !== "Enter" && e.key !== " ") return;
    const row = e.target?.closest?.(".td-row[data-td-open]");
    if (!row || e.target !== row) return;
    stopEv(e);
    activateTodayRow(row);
  });
  window.addEventListener?.("collie:lang", () => {
    if (todayViewActive && _todayData) renderTodayView(_todayData);
    syncTodayMobBar();
  });
  window.addEventListener?.("resize", () => {
    if (_todayResizeTimer) clearTimeout(_todayResizeTimer);
    _todayResizeTimer = setTimeout(() => {
      _todayResizeTimer = 0;
      const prev = TODAY_SECTION_CAP;
      const next = getTodaySectionCaps();
      if (prev.recent === next.recent && prev.done === next.done && prev.timers === next.timers) return;
      TODAY_SECTION_CAP = next;
      if (todayViewActive && _todayData) renderTodayView(_todayData);
    }, 120);
  });
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) {
      cancelAllTodayListAnims(true);
      return;
    }
    if (view !== "collie" || cachePreAuth || !todayViewActive) return;
    if (isServerTodayYMD(todayViewDate)) {
      loadTodayView("", { silent: true, noLiveAnim: true });
    } else {
      scheduleTodayBoundaryRefresh(_todayData);
    }
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.isComposing || ev.keyCode === 229 || ev.key !== "Escape" || ev.defaultPrevented) return;
    if (view !== "collie" || !todayViewActive) return;
    const ae = document.activeElement;
    if (ae && (ae.tagName === "INPUT" || ae.tagName === "TEXTAREA" || ae.tagName === "SELECT" || ae.isContentEditable)) return;
    if (document.querySelector?.("dialog[open]") || superSearchOpen || pickOpen || dirCtx || chpOpen || sideOverlayOpen
      || (typeof mobDrawerOpen !== "undefined" && mobDrawerOpen)
      || activeWorkerKey || $("#app")?.classList?.contains("has-worker") || $("#app")?.classList?.contains("has-file")
      || ($("#file-view") && !$("#file-view").hidden)) return;
    ev.preventDefault();
    exitTodayView();
  });
