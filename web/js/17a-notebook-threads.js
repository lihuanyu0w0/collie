  // ───────────────────────────── natural reply-chain thread drawer
  var thPopSig = "";
  var _lastThPopLayoutSig = "";
  let inactiveThreadsOpen = store.get("notesInactiveThreadsOpen", false) === true;
  function invalidateCollieThreadsMenu(opts) {
    if (!opts?.keepDomSig) thPopSig = "";
    _thPopInputSig = "";
  }
  function openThreadFromAnywhere(rootId, focusId = "") {
    if (!rootId) return;
    if (view === "collie") {
      openThreadDrawer(rootId, focusId, focusId);
      return;
    }
    pendingOpenThread = { rootId, focusId };
    if (location.hash === "#/collie") {
      route();
    } else {
      location.hash = "#/collie";
      if (view !== "collie") route();
    }
  }

  let _lastMarkedGen = -1, _lastMarkedRoot = null, _lastSideMarkedKey = "";
  function syncActiveThreadMarks(threadInfo, opts = {}) {
    const curRoot = activeThreadRoot || "", box = $("#super-thread");
    const syncAct = (host, oldSel, attr, val, makeSel) => {
      if (oldSel) for (const b of host.querySelectorAll(oldSel)) if (!val || b.dataset[attr] !== val) { b.classList.remove("active"); b.setAttribute("aria-expanded", "false"); }
      if (val) for (const b of host.querySelectorAll(makeSel(CSS.escape(val)))) { b.classList.add("active"); b.setAttribute("aria-expanded", "true"); }
    };
    if (box && (_lastMarkedGen !== superDomGen || _lastMarkedRoot !== curRoot)) {
      const had = !!_lastMarkedRoot; _lastMarkedGen = superDomGen; _lastMarkedRoot = curRoot;
      syncAct(box, had ? ".re[data-open-thread].active" : "", "openThread", curRoot, (e) => `.re[data-open-thread="${e}"]`);
    }
    const sideKey = view === "collie" ? curRoot : "";
    if (_lastSideMarkedKey !== sideKey) {
      _lastSideMarkedKey = sideKey;
      syncAct(document, ".item-th-btn.active", "agentThread", sideKey, (e) => `.item-th-btn[data-agent-thread="${e}"]`);
    }
    if (thPopList && !opts.skipMenu) {
      const entries = allKnownEntries();
      renderCollieThreadsMenu(threadInfo || computeReplyThreads(entries), entries);
    }
    if (typeof syncNotebookActiveArtifactMarks === "function") syncNotebookActiveArtifactMarks();
  }
  var _thPopInputSig = "";
  let _nextTopicRecentExpireAt = 0;
  function validWaitingTimerTime(raw) {
    if (typeof raw !== "string") return "";
    const s = raw.trim();
    if (!s) return "";
    const ms = Date.parse(s);
    return Number.isFinite(ms) && ms > 0 ? s : "";
  }
  var _nbTopicStuckRows = 0, _nbTopicPendingRows = 0, _nbTopicUnreadRows = 0, nbRenameState = null, _nbWkExpRoot = "";
  const wkCreatedMs = (w, a) => (a && typeof liveCreatedMs === "function" ? liveCreatedMs(a) : 0) || toValidTs(w?.created_at);
  function notebookWorkerMetaText(wk, now = Date.now()) {
    if (!wk) return { text: "", isStuck: false, isDone: false };
    if (wk.isRecentDone) {
      const el = wk.doneAt ? formatCompactElapsed(wk.doneAt, now) : "";
      return { text: el ? tx("notes.workerDoneAt", "", { t: el }) : tx("notes.workerDoneCue"), isStuck: false, isDone: true };
    }
    const st = String(wk.status || ""), el = wk.createdAt ? formatCompactElapsed(wk.createdAt, now) : "";
    if (isWorkerStuckStatus(wk)) return { text: STATUS_LABEL[st === "blocked" ? "blocked" : "error"] || tx("notes.stuckCue"), isStuck: true, isDone: false };
    const td = wk.todo;
    if (td?.total > 0) {
      const r = `${td.step > 0 ? Math.min(td.total, td.step) : Math.min(td.total, td.done)}/${td.total}`;
      return { text: el ? `${r} · ${el}` : r, isStuck: false, isDone: false };
    }
    if (st === "retrying") { const rl = STATUS_LABEL.retrying || tx("st.retrying"); return { text: el ? `${rl} · ${el}` : rl, isStuck: false, isDone: false }; }
    return { text: el, isStuck: false, isDone: false };
  }
  function syncNotebookPendingIndicators(unifiedTotalOverride = null, blockedCountOverride = null) {
    const total = unifiedTotalOverride === null ? unifiedPendingCount() : Math.max(0, Number(unifiedTotalOverride) || 0);
    const stuckAgents = blockedCountOverride === null
      ? (state.agents || []).filter((a) => isAgentPendingAskVisible(a) || (!a.ended && a.status === "error")).length
      : Math.max(0, Number(blockedCountOverride) || 0);
    const action = blockedCountOverride === null
      ? unifiedActionPendingCount()
      : Math.max(0, Number(blockedCountOverride) || 0) + activePending().length;
    const stuckCount = Math.max(_nbTopicStuckRows, stuckAgents), hasStuck = stuckCount > 0, hasPending = _nbTopicPendingRows > 0 || action > 0;
    const hasAttention = hasStuck || hasPending || _nbTopicUnreadRows > 0, unreadOnly = !hasStuck && !hasPending && _nbTopicUnreadRows > 0;
    for (const dot of [$("#collie-threads-dot"), $("#open-notes-dot")]) {
      if (!dot) continue;
      if (dot.hidden !== !hasAttention) dot.hidden = !hasAttention;
      dot.classList?.toggle("is-stuck", hasStuck);
      dot.classList?.toggle("is-unread-only", unreadOnly);
    }
    const nbBtn = $("#open-notes-btn");
    if (nbBtn) {
      nbBtn.classList.toggle("has-stuck", hasStuck);
      nbBtn.classList.toggle("has-pending", hasPending || hasStuck);
      nbBtn.classList.toggle("has-unread", _nbTopicUnreadRows > 0);
      if (total > 0) { const s = String(total); if (nbBtn.dataset.pendingCount !== s) nbBtn.dataset.pendingCount = s; }
      else delete nbBtn.dataset.pendingCount;
      const label = tx("collie.notes");
      const nextAria = hasStuck ? tx("notes.btnStuckCountAria", "", { label, n: stuckCount })
        : hasPending ? tx("notes.btnPendingCountAria", "", { label, n: Math.max(total, _nbTopicPendingRows) })
          : _nbTopicUnreadRows > 0 ? tx("notes.btnUnreadAria", "", { label }) : label;
      if (nbBtn.getAttribute("aria-label") !== nextAria) nbBtn.setAttribute("aria-label", nextAria);
    }
  }
  function collectNotebookTopicRows(now = Date.now(), pre = null) {
    const recentMs = 30 * 60 * 1000, rawTopics = pre?.topics || sup.topics || [];
    const curRoot = activeThreadRoot || "", curKey = curRoot ? normalizeTopicKey(typeof _topicFilterFallbackTopic === "string" ? _topicFilterFallbackTopic : "") : "";
    const curMatch = curRoot ? (rawTopics.find((t) => t?.root_id === curRoot) || (curKey ? rawTopics.find((t) => normalizeTopicKey(t?.topic || "") === curKey) : null)) : null;
    const det = curRoot && !curMatch && typeof activeThreadTopic === "function" ? activeThreadTopic() : null;
    const topics = det?.root_id === curRoot ? [...rawTopics, det] : rawTopics;
    const workerByName = pre?.workerByName || getWorkerLookup().byName, agentByName = pre?.agentByName || getAgentByName();
    const resolveTopicActiveWorkers = (names) => (names || []).map((raw) => String(raw || "").trim()).filter(Boolean).map((name) => {
      const w = workerByName.get(name), a = agentByName.get(name);
      return { name, label: w?.label || a?.label || "", status: a ? effectiveAgentStatus(a) : (w ? workerStatus(w) : "working"), ended: false, createdAt: wkCreatedMs(w, a), todo: a?.todo?.total > 0 ? a.todo : null, note: w?.note || "" };
    });
    const pendingById = pre?.pendingById || new Map(activePending().map((p) => [p.id, pendingKindOf(p)]));
    const supPendingIds = new Set((sup.pending || []).map((p) => p?.id).filter(Boolean));
    const entriesForPending = pendingSays.length ? chatEntries() : sup.entries;
    const todoIds = pre?.todoIds || activeTodoIdSet(entriesForPending);
    const isTopicPendingIdOpen = (id) => !!id && !isPendingChatDelete(id) && (supPendingIds.has(id) ? pendingById.has(id) : !optimisticallyResolved(id, entriesForPending));
    const routerHealthKey = pre?.routerHealthKey ?? (isHubDisconnected() ? "offline" : String(sup.router?.health || ""));
    const allRows = [], pinSet = serverPinnedTopicKeySet(), empty = new Map();
    let nextExpireAt = 0;
    for (const topic of topics) {
      if (!topic?.root_id || isPendingChatDelete(topic.latest_id || topic.root_id)) continue;
      const th = topicThread(topic, empty), isClosed = !!topic.closed, unread = !isClosed && isTopicVisuallyUnread(th, topic);
      let pendingKind = "", pendingTargetId = "", hadTodoPending = false;
      if (!isClosed) {
        const rawPendIds = Array.isArray(topic.pending_ids) ? topic.pending_ids : [];
        if (rawPendIds.length) {
          for (const id of rawPendIds) {
            if (!isTopicPendingIdOpen(id)) continue;
            if (todoIds.has(id)) { hadTodoPending = true; continue; }
            const kind = pendingById.get(id) || topic.pending_kind || "check";
            if (pendingKind === "opt" && kind !== "opt") continue;
            pendingKind = kind; pendingTargetId = id;
          }
        } else if (topic.pending_kind) {
          const fid = topic.focus_id || "";
          if (fid && todoIds.has(fid)) {
            hadTodoPending = true;
          } else if (!topic.stuck && fid && isTopicPendingIdOpen(fid)) {
            pendingKind = topic.pending_kind;
            pendingTargetId = fid;
          }
        }
      }
      const pending = !!pendingKind, isPinned = isTopicRowPinned(th, topic, pinSet), hasBlockedWorker = !!topic.stuck;
      const activeWorkers = resolveTopicActiveWorkers(topic.active_workers), hasActiveWorker = activeWorkers.length > 0;
      const hasCollieBusy = !!topic.router_busy, waitingTimerNextRun = validWaitingTimerTime(topic.waiting_timer_next_run);
      const hasWaitingTimer = !!topic.has_waiting_timer && !!waitingTimerNextRun;
      const inProgress = hasActiveWorker || pending || (hasCollieBusy && (th.totalCount >= 2 || !!th.topic)) || hasWaitingTimer;
      const progress = topic.progress, isStub = th.totalCount < 3 && !inProgress && !progress;
      const isCur = !!curRoot && (topic.root_id === curRoot || (curKey && th.topicKey === curKey));
      const hasTodoRef = hadTodoPending || todoIds.has(topic.root_id) || todoIds.has(topic.latest_id);
      const hasTopicContext = !!th.topic || isPinned || hasActiveWorker || hasBlockedWorker || hasWaitingTimer || !!progress || isCur;
      if (!hasTopicContext && th.totalCount < 3 && (pendingKind === "check" || hasTodoRef)) continue;
      if (!isClosed && !isPinned && !hasActiveWorker && !hasBlockedWorker && !hasWaitingTimer && !progress && !hasCollieBusy && !pending && !isCur && th.totalCount <= 1 && hasTodoRef) continue;
      let recentDoneWorkers = null;
      if (isCur) {
        const activeSet = new Set(activeWorkers.map((w) => w.name)), seen = new Set(), done = [];
        const addDone = (name) => {
          const wn = String(name || "").trim();
          if (!wn || activeSet.has(wn) || seen.has(wn) || topic.worker_links?.[wn]?.owns === false) return;
          seen.add(wn);
          const w = workerByName.get(wn), wTk = normalizeTopicKey(w?.topic || ""), st = String(w?.status || "").toLowerCase();
          if (!w || (th.topicKey && wTk && wTk !== th.topicKey) || !(w.ended || w.stopped || ["done", "idle", "gone", "failed"].includes(st))) return;
          const doneAt = toValidTs(w.report_at) || toValidTs(w.ended_at) || toValidTs(w.created_at);
          if (doneAt && now - doneAt <= 864e5) done.push({ name: wn, label: w.label || "", status: st || "done", ended: true, isRecentDone: true, createdAt: wkCreatedMs(w, null), doneAt, note: w.note || w.last_report || "" });
        };
        for (const n of topic.workers || []) addDone(n);
        if (th.topicKey) for (const w of sup.workers || []) if (w?.name && normalizeTopicKey(w.topic || "") === th.topicKey) addDone(w.name);
        if (done.length) recentDoneWorkers = done.sort((a, b) => (b.doneAt || 0) - (a.doneAt || 0) || a.name.localeCompare(b.name)).slice(0, 3);
      }
      if (isStub && !unread && !th.topic && !isPinned && !isCur) continue;
      const latestAt = toValidTs(th.latest?.at), recent = !isClosed && !isStub && latestAt > 0 && now - latestAt <= recentMs;
      if (recent) nextExpireAt = Math.min(nextExpireAt || (latestAt + recentMs), latestAt + recentMs);
      const unreadReady = unread && !hasActiveWorker && !hasCollieBusy;
      const tier = hasBlockedWorker ? 0 : pending ? 1
        : unreadReady && !isStub ? 2 : unreadReady ? 2.5
          : hasActiveWorker || hasCollieBusy ? 3
            : hasWaitingTimer ? 4
              : progress && progress.done < progress.total ? 5 : recent ? 5.5 : progress ? 6 : isStub ? 8 : 7;
      allRows.push({ th, tier, isClosed, isPinned, isStub, pending, pendingKind, unread, hasCollieBusy,
        hasBlockedWorker, hasActiveWorker, activeWorkers, recentDoneWorkers, hasWaitingTimer, waitingTimerNextRun, latestAt,
        isRecentlyActive: recent, inProgress, progress,
        urgentTargetId: (hasBlockedWorker ? topic.focus_id : pendingTargetId) || th.latest.id || th.rootId,
      });
    }
    const coveredPins = new Set(allRows.flatMap((r) => topicCandidatePinKeys(r.th)));
    for (const pin of computeEffectivePinnedTopicsRecords()) {
      const keys = extractPinnedTopicKeys(pin), title = keys.some((k) => coveredPins.has(k)) ? "" : cleanTopicText(extractPinnedTopicDisplay(pin));
      if (!title) continue;
      allRows.push({ th: { rootId: pin.root_id || "", topic: title, topicKey: normalizeTopicKey(title), title, fullTitle: title, latest: { id: pin.root_id || "" }, _pinKey: keys[0] }, tier: 7, isPinned: true, pinnedFallback: true });
    }
    allRows.sort((a, b) => (b.isPinned && !b.isClosed) - (a.isPinned && !a.isClosed) || a.isClosed - b.isClosed
      || a.tier - b.tier || (b.latestAt || 0) - (a.latestAt || 0) || entryIdNum(b.th.latest?.id) - entryIdNum(a.th.latest?.id));
    const isActive = (r) => r.isPinned || r.inProgress || r.progress || r.unread || r.isRecentlyActive;
    const isActiveOpen = (r) => !r.isClosed && isActive(r);
    const activeRows = allRows.filter(isActiveOpen), inactiveRows = allRows.filter((r) => !isActiveOpen(r));
    let shownActive = [...activeRows.filter((r) => r.isPinned), ...activeRows.filter((r) => !r.isPinned).slice(0, 20)];
    let shownInactive = inactiveRows.slice(0, Math.max(0, 30 - Math.min(20, shownActive.length)));
    const focusedRow = curRoot ? (allRows.find((r) => r.th.rootId === curRoot) || (curKey ? allRows.find((r) => r.th.topicKey === curKey) : null)) : null;
    if (focusedRow) {
      shownActive = [focusedRow, ...shownActive.filter((r) => r !== focusedRow)];
      shownInactive = shownInactive.filter((r) => r !== focusedRow);
    }
    return { allRows, activeRows, inactiveRows, shownActive, shownInactive, focusedRow, routerHealthKey, nextExpireAt };
  }
  function notebookTopicRowVisual(r, routerHealthKey = "") {
    const th = r?.th || {}, stuck = !!r?.hasBlockedWorker, pending = !!r?.pending, unread = !!r?.unread;
    const hasCollieBusy = !!r?.hasCollieBusy, hasActiveWorker = !!r?.hasActiveWorker, hasWaitingTimer = !!r?.hasWaitingTimer;
    const collieBusyTone = hasCollieBusy ? (routerHealthKey === "stuck" ? "stuck" : routerHealthKey === "slow" ? "slow" : "busy") : "";
    const dotCls = r?.isClosed ? "is-idle" : stuck ? "is-stuck" : pending ? "is-attn"
      : hasCollieBusy ? (collieBusyTone === "stuck" ? "is-collie-stuck" : collieBusyTone === "slow" ? "is-collie-slow" : "is-collie-busy")
      : hasActiveWorker ? "is-worker" : unread ? "is-unread" : hasWaitingTimer ? "is-waiting" : r?.inProgress ? "" : "is-idle";
    const urgentCue = notebookUrgentCue(stuck, r?.pendingKind);
    const unreadCueActive = !!(unread && !r?.inProgress && !pending && !stuck && !hasCollieBusy);
    const waitingCueActive = !!(hasWaitingTimer && !stuck && !pending && !hasCollieBusy && !hasActiveWorker);
    const cue = urgentCue || (hasCollieBusy && (collieBusyTone === "stuck" || collieBusyTone === "slow") ? { kind: `collie-${collieBusyTone}`, label: tx(collieBusyTone === "stuck" ? "notes.collieStuckCue" : "notes.collieSlowCue") } : null) || (unreadCueActive ? { kind: "unread", label: tx("notes.unreadCue") } : null);
    const cleanRowTopic = cleanNotebookTitle(th.topic || (th._pinKey ? th.title : "")), dispTitle = cleanNotebookTitle(th.title) || cleanTopicText(th.title) || tx("drawer.threadTitle");
    return { dotCls, collieBusyTone, urgentCue, unreadCueActive, waitingCueActive, cue, cleanRowTopic, dispTitle };
  }
  const _nbFadeAnims = new Map();
  const _nbCancel = (a) => { try { a?.cancel?.(); } catch {} };
  const _nbPlay = (el, kf, opt) => { try { return el.animate(kf, opt) || null; } catch { return null; } };
  const _nbRectTop = (el) => { const r = el?.getBoundingClientRect?.(); return r && r.height > 0 ? r.top : null; };
  const _nbAnimDone = (a) => (a?.finished && typeof a.finished.then === "function") ? a.finished
    : new Promise((res) => { if (!a) { res(); return; } const pf = a.onfinish, pc = a.oncancel; a.onfinish = () => { pf?.(); res(); }; a.oncancel = () => { pc?.(); res(); }; });
  function stopNotebookListAnims(opts) {
    const prev = thPopList?._nbAnims;
    if (thPopList) thPopList._nbAnims = null;
    if (prev?.length) for (const a of prev) _nbCancel(a);
    if (!opts?.keepFade && _nbFadeAnims.size) { for (const a of _nbFadeAnims.values()) _nbCancel(a); _nbFadeAnims.clear(); }
  }
  function _nbSyncAttrs(el, next) {
    if (!el?.attributes || !next?.attributes) return;
    for (let i = el.attributes.length - 1; i >= 0; i--) { const n = el.attributes[i].name; if (!next.hasAttribute(n)) el.removeAttribute(n); }
    for (let i = 0; i < next.attributes.length; i++) { const a = next.attributes[i]; if (el.getAttribute(a.name) !== a.value) el.setAttribute(a.name, a.value); }
    if ("inert" in el) { const want = next.hasAttribute("inert"); if (el.inert !== want) el.inert = want; }
  }
  function _nbPlace(parent, node, ref) {
    if (node === ref) return;
    if (node.isConnected && parent.isConnected && typeof parent.moveBefore === "function" && !node.matches?.(":hover")) { try { parent.moveBefore(node, ref); return; } catch {} }
    parent.insertBefore(node, ref);
  }
  const _nbIsSvg = (el) => el?.namespaceURI === "http://www.w3.org/2000/svg" || el?.tagName?.toUpperCase?.() === "SVG";
  function _nbKey(el) {
    const cl = el?.classList;
    if (!cl) return "";
    if (cl.contains("th-card")) {
      const b = el.querySelector?.("[data-th-pick]"), r = b?.getAttribute?.("data-th-pick"), t = b?.getAttribute?.("data-th-topic");
      return r ? "r:" + r : t ? "t:" + normalizeTopicKey(t) : "";
    }
    if (cl.contains("th-pop-dot")) return "dot";
    if (cl.contains("th-wk-dot")) return "wk-dot";
    if (cl.contains("th-wk-sub")) return "wk:" + (el.getAttribute?.("data-th-worker") || "");
    if (cl.contains("np-th-calm-sep")) return "sep:" + (el.getAttribute?.("data-sep") || "");
    if (cl.contains("np-fold-more")) return cl.contains("np-th-inactive-fold") ? "fold-inact" : el.querySelector?.(".np-th-search-more.is-solo") ? "fold-search" : "fold-more";
    if (el.tagName === "LI") { const wk = el.querySelector?.("[data-th-worker]")?.getAttribute?.("data-th-worker"); return wk ? "wk:" + wk : el.querySelector?.("[data-th-wk-more]") ? "wk-more" : ""; }
    if (el.id) return "#" + el.id;
    for (const c of ["th-pop-main", "th-title-box", "th-end", "th-pop-item", "th-rename-btn", "th-pin-btn", "th-wk-list", "np-fold", "np-empty", "np-skel-row"]) if (cl.contains(c)) return c;
    return "";
  }
  const _nbSlotKey = (el, counts) => { const b = _nbKey(el) || ("@" + el.tagName), n = counts.get(b) || 0; counts.set(b, n + 1); return n ? `${b}#${n}` : b; };
  function _nbAdoptPooled(root, ctx) {
    for (const stub of [...(root.querySelectorAll?.(".th-card") || [])]) {
      const k = _nbKey(stub), pooled = k ? ctx.cardPool.get(k) : null;
      if (pooled && !ctx.claimed.has(pooled)) {
        ctx.claimed.add(pooled);
        _nbMorphEl(pooled, stub, ctx);
        const p = stub.parentNode;
        if (p) { _nbPlace(p, pooled, stub); p.removeChild(stub); }
      } else ctx.entered?.push(stub);
    }
  }
  function _nbMorphEl(oldEl, nextEl, ctx) {
    if (oldEl.isEqualNode?.(nextEl) && (!("inert" in oldEl) || oldEl.inert === nextEl.hasAttribute("inert"))) return;
    _nbSyncAttrs(oldEl, nextEl);
    if (!nextEl.children.length) { if (oldEl.children.length || oldEl.textContent !== nextEl.textContent) oldEl.textContent = nextEl.textContent; return; }
    if (!oldEl.children.length) oldEl.textContent = "";
    _nbMorphChildren(oldEl, nextEl, ctx);
  }
  function _nbMorphChildren(oldParent, newParent, ctx) {
    const oldKids = [...oldParent.children], newKids = [...newParent.children];
    const oldMap = new Map(), oldCnt = new Map(), newCnt = new Map();
    for (const el of oldKids) oldMap.set(_nbSlotKey(el, oldCnt), el);
    for (let i = 0; i < newKids.length; i++) {
      const nextEl = newKids[i], sk = _nbSlotKey(nextEl, newCnt);
      let match = oldMap.get(sk);
      if ((!match || ctx.claimed.has(match)) && nextEl.classList?.contains("th-card")) { const ck = _nbKey(nextEl); match = ck ? ctx.cardPool.get(ck) : null; }
      if (match && !ctx.claimed.has(match) && match.tagName === nextEl.tagName && (!_nbIsSvg(match) || match.isEqualNode?.(nextEl))) {
        ctx.claimed.add(match);
        if (!_nbIsSvg(match)) _nbMorphEl(match, nextEl, ctx);
        _nbPlace(oldParent, match, oldParent.children[i] || null);
      } else {
        _nbPlace(oldParent, nextEl, oldParent.children[i] || null);
        if (nextEl.classList?.contains("th-card") || nextEl.tagName === "LI" || nextEl.classList?.contains("th-wk-sub") || nextEl.classList?.contains("th-wk-list")) ctx.entered?.push(nextEl);
        else _nbAdoptPooled(nextEl, ctx);
      }
    }
    for (const old of oldKids) if (!ctx.claimed.has(old) && old.parentNode === oldParent) oldParent.removeChild(old);
  }
  function _nbIsVisible(el) {
    if (!el?.isConnected) return false;
    const exp = typeof isNotebookExpanded === "function" ? isNotebookExpanded() : !!notesPane?.classList?.contains?.("is-expanded");
    if (!exp && el.closest?.(".np-fold")) return false;
    const inactBody = el.closest?.(".np-th-inactive-body");
    return !(inactBody && !inactBody.closest?.(".np-th-sec-inactive.is-open"));
  }
  function _nbPrepDom(target, html) {
    if (!target || typeof document === "undefined" || typeof document.createElement !== "function" || typeof target.insertBefore !== "function" || typeof target.removeChild !== "function" || typeof target.querySelectorAll !== "function") return null;
    const tmp = document.createElement("div");
    if (typeof tmp.isEqualNode !== "function" || typeof tmp.hasAttribute !== "function") return null;
    tmp.innerHTML = html;
    return (!tmp.children || (html.trim() && !tmp.children.length)) ? null : tmp;
  }
  function _nbCardPool(root) {
    const pool = new Map();
    for (const c of root.querySelectorAll(".th-card")) { const k = _nbKey(c); if (k && !pool.has(k)) pool.set(k, c); }
    return pool;
  }
  function _nbAnimateListUpdate(html, opts) {
    const tmp = _nbPrepDom(thPopList, html);
    const canAnim = !!opts?.canAnim && !!tmp && typeof thPopList.animate === "function";
    if (!canAnim && !opts?.keepAnims) stopNotebookListAnims();
    if (!tmp) { thPopList.innerHTML = html; return; }
    const wide = typeof isWideNotesViewport === "function" && isWideNotesViewport(), beforeTop = new Map();
    let beforeRefTop = null, beforePaneH = 0;
    // Phase 1 (reads): capture live positions before cancelling previous FLIPs.
    if (canAnim) {
      for (const el of thPopList.querySelectorAll(".th-card, .np-th-calm-sep, .np-th-sec-inactive, .th-wk-list > li")) {
        if (!_nbIsVisible(el)) continue;
        const y = _nbRectTop(el);
        if (y !== null) beforeTop.set(el, y);
      }
      if (npRefEl && !npRefEl.hidden) beforeRefTop = _nbRectTop(npRefEl);
      if (wide && notesPane && !_npTrans) beforePaneH = notesPane.getBoundingClientRect?.()?.height || 0;
      stopNotebookListAnims({ keepFade: true });
    }
    // Phase 2 (writes): recursive keyed morph with cross-container .th-card pool reuse.
    const entered = [];
    _nbMorphChildren(thPopList, tmp, { cardPool: _nbCardPool(thPopList), claimed: new Set(), entered: canAnim ? entered : null });
    for (const [el, a] of _nbFadeAnims) if (!el?.isConnected) { _nbCancel(a); _nbFadeAnims.delete(el); }
    if (!canAnim) return;
    for (const c of thPopList.querySelectorAll(".th-card")) if (_nbIsVisible(c) && !beforeTop.has(c) && !entered.includes(c)) entered.push(c);
    // Phase 3 (reads): measure post-morph resting rects with zero interleaved writes.
    const afterTop = new Map();
    for (const el of beforeTop.keys()) { if (!_nbIsVisible(el)) continue; const y = _nbRectTop(el); if (y !== null) afterTop.set(el, y); }
    const afterRefTop = beforeRefTop !== null && npRefEl?.isConnected && !npRefEl.hidden ? _nbRectTop(npRefEl) : null;
    const afterPaneH = wide && beforePaneH > 0 && notesPane && !_npTrans ? (notesPane.getBoundingClientRect?.()?.height || 0) : 0;
    const visEntered = entered.filter(_nbIsVisible);
    // Phase 4 (writes): compute ancestor-deduplicated FLIPs and start compositor animations.
    const plan = [], totalDy = new Map();
    const resolveDy = (el) => {
      if (totalDy.has(el)) return totalDy.get(el);
      let p = el.parentElement, anc = 0;
      while (p && p !== thPopList) { if (afterTop.has(p)) { anc = resolveDy(p); break; } p = p.parentElement; }
      const dy = Math.max(-220, Math.min(220, (beforeTop.get(el) - afterTop.get(el)) - anc)), eff = Math.abs(dy) >= 1 ? dy : 0;
      totalDy.set(el, anc + eff);
      if (eff) plan.push([el, eff]);
      return anc + eff;
    };
    for (const el of afterTop.keys()) resolveDy(el);
    if (afterRefTop !== null) { const refDy = Math.max(-220, Math.min(220, beforeRefTop - afterRefTop)); if (Math.abs(refDy) >= 1) plan.push([npRefEl, refDy]); }
    const dur = 240, easing = "cubic-bezier(0.22, 1, 0.36, 1)", flipAnims = [];
    for (const [el, dy] of plan) { const a = _nbPlay(el, [{ transform: `translate3d(0, ${dy.toFixed(1)}px, 0)` }, { transform: "translate3d(0, 0, 0)" }], { duration: dur, easing }); if (a) flipAnims.push(a); }
    for (const el of visEntered) {
      const isSub = el.classList?.contains("th-wk-sub") || el.classList?.contains("th-wk-list") || el.tagName === "LI", eOpt = { duration: isSub ? 175 : 195, delay: 45, easing, fill: "backwards" };
      if (_nbFadeAnims.has(el)) { _nbCancel(_nbFadeAnims.get(el)); _nbFadeAnims.delete(el); }
      const fade = _nbPlay(el, [{ opacity: 0 }, { opacity: 1 }], eOpt);
      if (fade) { const drop = () => { if (_nbFadeAnims.get(el) === fade) _nbFadeAnims.delete(el); }; _nbFadeAnims.set(el, fade); _nbAnimDone(fade).then(drop, drop); }
      const slide = _nbPlay(el, [{ transform: `translate3d(0, ${isSub ? -3 : -5}px, 0)` }, { transform: "translate3d(0, 0, 0)" }], eOpt);
      if (slide) flipAnims.push(slide);
    }
    if (wide && beforePaneH > 0 && afterPaneH > 0 && Math.abs(afterPaneH - beforePaneH) >= 1) {
      const cardAnim = _nbPlay(notesPane, [{ height: beforePaneH.toFixed(1) + "px" }, { height: afterPaneH.toFixed(1) + "px" }], { duration: dur, easing, fill: "none" });
      if (cardAnim) flipAnims.push(cardAnim);
    }
    if (flipAnims.length) {
      thPopList._nbAnims = flipAnims;
      Promise.allSettled(flipAnims.map(_nbAnimDone)).then(() => {
        if (thPopList._nbAnims === flipAnims) { thPopList._nbAnims = null; if (typeof scheduleNotebookScrollEdge === "function") scheduleNotebookScrollEdge(); }
      });
    }
  }

  function _nbMorphContainer(target, html) {
    if (!target) return;
    const tmp = _nbPrepDom(target, html);
    if (!tmp) { target.innerHTML = html; return; }
    _nbMorphChildren(target, tmp, { cardPool: _nbCardPool(target), claimed: new Set(), entered: null });
  }

  function renderCollieThreadsMenu(threadInfo, allEntries) {
    if (!thPopList) return;
    const now = Date.now(), curRoot = activeThreadRoot || "";
    if (_nbWkExpRoot && _nbWkExpRoot !== curRoot) _nbWkExpRoot = "";
    const wkExp = !!(curRoot && _nbWkExpRoot === curRoot);
    const expNow = typeof isNotebookExpanded === "function" ? isNotebookExpanded() : !!notesPane?.classList?.contains?.("is-expanded");
    const topicModeNow = typeof isNotebookTopicMode === "function" ? isNotebookTopicMode() : false;
    const topics = sup.topics || [], { byName: workerByName } = getWorkerLookup(), agentByName = getAgentByName();
    const pendingById = new Map(activePending().map((p) => [p.id, pendingKindOf(p)]));
    const todoIds = activeTodoIdSet();
    const routerHealthKey = isHubDisconnected() ? "offline" : String(sup.router?.health || "");
    if (_nextTopicRecentExpireAt && now > _nextTopicRecentExpireAt) invalidateCollieThreadsMenu({ keepDomSig: true });
    const cold = isNotebookColdLoading();
    const endedWkSig = curRoot
      ? (sup.workers || []).filter((w) => w && (w.ended || w.stopped || w.status === "done" || w.status === "idle")).map((w) => `${w.name}:${w.status || ""}:${w.topic || ""}:${w.report_at || w.ended_at || ""}`).join(",")
      : "";
    const input = [
      topicRenderKey(),
      [...pendingById].map(([id, k]) => id + ":" + k).join(",") + "|" + [...todoIds].join(",") + "|" + [[...dismissedLocal].join(","), [...pickedReplyOpts.keys()].join(","), pendingSays.length ? String(pendingSays.at(-1)?._localId || pendingSays.length) : ""].join(";"),
      topics.map((t) => (t?.active_workers || []).map((n) => {
        const w = workerByName.get(n), a = agentByName.get(n), td = a?.todo;
        return `${n}:${w?.label || a?.label || ""}:${a ? effectiveAgentStatus(a) : (w ? workerStatus(w) : "")}:${td ? `${td.step || 0}/${td.done || 0}/${td.total || 0}` : ""}:${wkCreatedMs(w, a)}`;
      }).join(",")).join(";"),
      endedWkSig,
      pendingChatDeleteSig(), pinnedTopicsFingerprint(), readCursorId, serverReadCursorId, trFl, _topicReadGen, curRoot, topicModeNow ? 1 : 0, topicModeNow && expNow ? 1 : 0, topicModeNow && typeof _npOt !== "undefined" && _npOt.hist ? 1 : 0, wkExp ? 1 : 0, curRoot ? Math.floor(now / 60000) : 0, curLang(), identityProfile.rev, routerHealthKey, dayBounds(), cold, sup.earlier ? 1 : 0,
    ].join("|");
    if (input === _thPopInputSig) return;
    _thPopInputSig = input;

    const nbData = collectNotebookTopicRows(now, { topics, workerByName, agentByName, pendingById, todoIds, routerHealthKey });
    const { allRows, activeRows, inactiveRows, shownActive, shownInactive, focusedRow, nextExpireAt } = nbData;
    _nextTopicRecentExpireAt = nextExpireAt;
    const hasFocused = !!focusedRow;
    const splitTopicZones = !!(hasFocused && topicModeNow && typeof npOtherTopicsListEl !== "undefined" && npOtherTopicsListEl);
    const cntEl = $("#np-threads-cnt"), cntTxt = activeRows.length ? String(activeRows.length) : "";
    _nbTopicStuckRows = activeRows.filter((r) => r.hasBlockedWorker).length;
    _nbTopicPendingRows = activeRows.filter((r) => r.pending).length;
    _nbTopicUnreadRows = activeRows.filter((r) => r.unread).length;
    _hasAnyTopicUnread = _nbTopicUnreadRows > 0;
    const focusedWksSorted = hasFocused
      ? [
          ...(focusedRow.activeWorkers || []).slice().sort((a, b) => (isWorkerStuckStatus(b) ? 1 : 0) - (isWorkerStuckStatus(a) ? 1 : 0)),
          ...(focusedRow.recentDoneWorkers || []),
        ]
      : null;
    const focusedMeta = focusedWksSorted?.map((wk) => `${wk.name}:${wk.isRecentDone ? "D" : "A"}:${notebookWorkerMetaText(wk, now).text}`).join(",") || "";
    const rowSig = ({ th, ...row }) => [th.rootId, th.title, th.fullTitle, th.topic, th.preview, th.latest, row];
    const sig = JSON.stringify([curLang(), identityProfile.rev, routerHealthKey, dayBounds(), curRoot, splitTopicZones ? 1 : 0, splitTopicZones && expNow ? 1 : 0, splitTopicZones && typeof _npOt !== "undefined" && _npOt.hist ? 1 : 0, wkExp ? 1 : 0, focusedMeta,
      allRows.length, activeRows.length, cold ? 1 : 0, sup.earlier ? 1 : 0, shownActive.map(rowSig), shownInactive.map(rowSig)]);
    const syncMeta = (exp) => { if (cntEl && cntEl.textContent !== cntTxt) cntEl.textContent = cntTxt; syncNotebookPendingIndicators(); if (typeof syncTopicStageUI === "function") syncTopicStageUI(null, nbData); if (exp) syncNotebookExpanded(); };
    if (sig === thPopSig) { syncMeta(true); return; }
    if (nbRenameState) {
      if (nbRenameState.input && nbRenameState.input.isConnected === false) nbRenameState = null;
      else { syncMeta(true); return; }
    }
    const cStart = hasFocused ? 1 : 0, ci = shownActive.findIndex((r, i) => i >= cStart && !r.isPinned && r.tier >= 5), calmSplitIdx = ci > cStart ? ci : -1;
    const exp = expNow;
    const rowLayoutKey = (r) => `${r.th?.rootId || r.th?.topicKey || ""}:${((r.hasBlockedWorker || r.pending) && r.th?.preview) || (!r.isClosed && r.progress?.current) ? 1 : 0}:${r.activeWorkers?.length ? 1 : 0}`;
    const focusedWkSig = !hasFocused ? "-1" : !focusedWksSorted?.length ? "0"
      : `${(focusedWksSorted.length > 6 && !wkExp ? focusedWksSorted.slice(0, 5) : focusedWksSorted).map((w) => w.name).join(",")}${focusedWksSorted.length > 6 ? "+" : ""}`;
    const hadPrevSig = !!thPopSig;
    const layoutSig = splitTopicZones
      ? `T|${focusedRow.th?.rootId || ""}|${focusedWkSig}|${wkExp ? 1 : 0}|${rowLayoutKey(focusedRow)}`
      : `${allRows.length > 0 ? 1 : 0}|${cold ? 1 : 0}|${sup.earlier ? 1 : 0}|${calmSplitIdx}|${focusedWkSig}|${wkExp ? 1 : 0}|${shownActive.length}|${shownInactive.length}|${shownActive.map(rowLayoutKey).join(",")}|${exp && inactiveThreadsOpen ? shownInactive.map(rowLayoutKey).join(",") : ""}`;
    const layoutChanged = hadPrevSig && layoutSig !== _lastThPopLayoutSig;
    const paneVisible = sidePaneActiveMode === "threads" && notesOpen && !notesPane?.classList?.contains?.("is-hidden");
    const inOuterTrans = !!(_inNotebookTransition || _npTrans || _inNotebookColdReveal || _inNotebookSilentUpdate);
    const canListAnim = layoutChanged && paneVisible && !inOuterTrans
      && !$("#v-collie")?.classList?.contains?.("no-notes-anim")
      && (!notesPane?._slideSettleAt || notesPane._slideSettleAt <= performance.now() + 16)
      && typeof gmLive === "function" && gmLive();
    const keepAnims = !layoutChanged && paneVisible && !inOuterTrans;
    _lastThPopLayoutSig = layoutSig;
    syncMeta(false);
    thPopSig = sig;
    thPopList.classList?.toggle?.("is-topic-focused", hasFocused);
    const searchIconSvg = '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="6.5"/><path d="M16 16l4.2 4.2"/></svg>';
    const soloSearchHtml = sup.earlier ? `<div class="np-fold np-fold-more" style="--stagger: 50ms"><div class="np-fold-inner"><button type="button" class="np-th-search-more is-solo" data-th-search>${searchIconSvg}<span>${esc(tx("notes.searchHistoryTopicsEllipsis"))}</span></button></div></div>` : "";
    const resetOtherTopicsState = () => {
      if (typeof _npOt !== "undefined") Object.assign(_npOt, { has: false, ex: 0, tot: 0, act: 0, hEx: 0 });
      if (npOtherTopicsListEl?.innerHTML) npOtherTopicsListEl.innerHTML = "";
    };
    if (!allRows.length) {
      _npHasExtraThreads = false;
      resetOtherTopicsState();
      _nbAnimateListUpdate((cold ? '<div class="np-skel-row" aria-hidden="true"><span class="np-skel-bar" style="--skel-w:74%"></span></div>' : `<div class="np-empty" role="status">${esc(tx("notes.emptyThreads"))}</div>`) + (cold ? "" : soloSearchHtml), { canAnim: false, keepAnims: false });
      _npDomGen++;
      syncNotebookExpanded();
      return;
    }
    const renderRow = (r, foldPreview) => {
      const { th, isClosed, isPinned, isStub, pending, pendingKind, urgentTargetId, unread,
        hasActiveWorker, activeWorkers, hasBlockedWorker, hasCollieBusy, hasWaitingTimer, waitingTimerNextRun,
        inProgress, pinnedFallback, progress } = r;
      const isFocused = hasFocused && r === focusedRow;
      const isAct = isFocused || (!!th.rootId && curRoot === th.rootId), stuck = !!hasBlockedWorker;
      const waitingNextText = hasWaitingTimer && waitingTimerNextRun ? when(waitingTimerNextRun) : "";
      const { dotCls, collieBusyTone, urgentCue, unreadCueActive, waitingCueActive, cleanRowTopic, dispTitle, cue: baseCue } = notebookTopicRowVisual(r, routerHealthKey);
      const cue = baseCue || (waitingCueActive ? { kind: "waiting", label: waitingNextText ? tx("notes.waitingAtCue", "", { time: waitingNextText }) : tx("notes.waitingCue") } : null);
      const srPrefix = urgentCue ? urgentCue.prefix
        : hasCollieBusy ? tx(collieBusyTone === "stuck" ? "notes.collieStuckPrefix" : collieBusyTone === "slow" ? "notes.collieSlowPrefix" : "notes.collieBusyPrefix", "", { name: identityDisplayName() })
          : unreadCueActive ? tx("notes.unreadPrefix")
            : waitingCueActive ? (waitingNextText ? tx("notes.waitingAtPrefix", "", { time: waitingNextText }) : tx("notes.waitingPrefix")) : "";
      const hasProgress = !!(progress && progress.total > 0);
      const showProgressRing = !!(hasProgress && !isClosed && !stuck && !pending && !unreadCueActive && collieBusyTone !== "stuck");
      const leadHtml = `<span class="th-pop-dot${showProgressRing ? " np-task-compact-dot" : ""}${dotCls ? " " + dotCls : ""}" aria-hidden="true"></span>${showProgressRing ? taskRingSVG(progress.done || 0, progress.doing || 0, progress.total, (hasActiveWorker || hasCollieBusy || (progress?.doing || 0) > 0) ? "active" : "idle", hasActiveWorker) : ""}${srPrefix ? `<span class="visually-hidden">${esc(srPrefix)}</span>` : ""}`;
      const dispFullTitle = cleanNotebookTitle(th.fullTitle) || dispTitle, stepStatText = hasProgress ? `${progress.done}/${progress.total}` : "";
      const rowAt = toValidTs(r.latestAt) || toValidTs(th.latest?.at), crossDayDate = formatSubtleDayLabel(rowAt, { hideToday: true }), fullDateTip = rowAt ? fullTime(rowAt) : "";
      const tail = [
        cue ? `<span class="th-pop-cue is-${cue.kind}" aria-hidden="true">${esc(cue.label)}</span>` : "",
        stepStatText ? `<span class="th-pop-cue is-stat" aria-hidden="true">${esc(stepStatText)}</span>` : (crossDayDate ? `<time class="th-pop-date" datetime="${esc(new Date(rowAt).toISOString())}" title="${esc(fullDateTip)}">${esc(crossDayDate)}</time>` : ""),
      ].filter(Boolean);
      const cueHtml = tail.length > 1 ? `<span class="th-tail">${tail.join("")}</span>` : (tail[0] || "");
      let workerSubHtml = "";
      const wkInfo = (wk) => {
        const lbl = cleanNotebookTitle(wk.label), disp = lbl || stripNotebookInternalPrefix(wk.name) || wk.name;
        return { disp, head: lbl && lbl !== wk.name ? `${lbl} (${wk.name})` : disp };
      };
      if (isFocused && focusedWksSorted?.length) {
        const wks = focusedWksSorted;
        const over = wks.length > 6, vis = over && !wkExp ? wks.slice(0, 5) : wks;
        const items = vis.map((wk) => {
          const st = !wk.isRecentDone && isWorkerStuckStatus(wk), isDone = !!wk.isRecentDone;
          const { disp, head } = wkInfo(wk), meta = notebookWorkerMetaText(wk, now);
          const tip = [head, wk.todo?.current || wk.note, meta.text, tx("notes.workerRunDetailsTitle")].filter(Boolean).join(" · ");
          return `<li><button type="button" class="th-wk-sub is-exp${st ? " is-stuck" : ""}${isDone ? " is-done" : ""}${meta.text ? " has-hint" : ""}" data-th-worker="${esc(wk.name)}" data-np-title="${esc(dispTitle)}"${isDone ? ' data-th-worker-done="1"' : ""} title="${esc(tip)}"><span class="th-wk-dot${st ? " is-stuck" : ""}${isDone ? " is-done" : ""}" aria-hidden="true"></span><span class="th-wk-sub-txt">${esc(disp)}</span>${meta.text ? `<span class="th-wk-hint${meta.isStuck ? " is-stuck" : ""}">${esc(meta.text)}</span>` : ""}</button></li>`;
        }).join("");
        const more = over ? `<li><button type="button" class="th-wk-toggle" data-th-wk-more="${esc(curRoot || th.rootId)}" aria-expanded="${wkExp ? "true" : "false"}">${esc(wkExp ? tx("notes.collapseMoreWorkers") : tx("notes.expandMoreWorkers", "", { n: wks.length - 5 }))}</button></li>` : "";
        workerSubHtml = `<ul class="th-wk-list" role="list">${items}${more}</ul>`;
      } else if (!hasFocused) {
        const pw = activeWorkers?.length ? (activeWorkers.find(isWorkerStuckStatus) || activeWorkers[0]) : null;
        if (pw?.name) {
          const extra = Math.max(0, activeWorkers.length - 1), { disp, head } = wkInfo(pw);
          workerSubHtml = `<button type="button" class="th-wk-sub" data-th-worker="${esc(pw.name)}" data-np-title="${esc(dispTitle)}" title="${esc(`${head}${extra ? ` (+${extra})` : ""} · ${tx("notes.workerRunDetailsTitle")}`)}"><span class="th-pop-dot is-worker${isWorkerStuckStatus(pw) ? " is-stuck" : ""}" aria-hidden="true"></span><span class="th-wk-sub-txt">${esc(disp)}</span>${extra ? `<span class="th-wk-sub-more" aria-hidden="true">+${extra}</span>` : ""}</button>`;
        }
      }
      const allowPreview = !hasFocused || isFocused;
      const showPreview = allowPreview && (stuck || pending) && !!th.preview, progCurrent = (allowPreview && !showPreview && !isClosed && progress?.current) ? String(progress.current).trim() : "";
      const previewInner = showPreview ? `<div class="th-pop-preview" title="${esc(th.preview)}">${esc(th.preview)}</div>`
        : progCurrent ? `<div class="th-pop-preview is-progress" title="${esc(progCurrent)}">${esc(progCurrent)}</div>` : "";
      const previewHtml = previewInner ? (foldPreview && !isFocused ? `<div class="np-fold" style="--stagger: 35ms"><div class="np-fold-inner">${previewInner}</div></div>` : previewInner) : "";
      const canPin = !!cleanRowTopic, canRename = !globalThis.__collieDemo && (canPin || /^e\d+$/.test(th.rootId || ""));
      const pinBtnHtml = canPin
        ? `<button type="button" class="th-pin-btn${isPinned ? " is-pinned" : ""}" data-th-pin="${esc(normalizePinnedTopicKey(cleanRowTopic))}" data-th-pin-root="${esc(th.rootId || "")}" data-th-pin-topic="${esc(cleanRowTopic)}" data-th-pin-title="${esc(dispTitle)}" aria-pressed="${isPinned ? "true" : "false"}" title="${esc(tx(isPinned ? "notes.unpinTopicTitle" : "notes.pinTopicTitle"))}" aria-label="${esc(tx(isPinned ? "notes.unpinTopic" : "notes.pinTopic"))}">${isPinned ? ICON_TOPIC_PIN_FILLED : ICON_TOPIC_PIN}</button>`
        : "";
      const renameLbl = canRename ? tx(cleanRowTopic ? "topic.renameTitle" : "topic.nameTitle") : "";
      const renameBtnHtml = canRename
        ? `<button type="button" class="th-rename-btn" data-th-rename="1" data-th-rename-root="${esc(th.rootId || "")}" data-th-rename-topic="${esc(cleanRowTopic)}" data-th-rename-title="${esc(dispTitle)}" title="${esc(renameLbl)}" aria-label="${esc(renameLbl)}">${ICON_EDIT_MINI}</button>`
        : "";
      const endHtml = (cueHtml || renameBtnHtml) ? `<span class="th-end">${cueHtml}${renameBtnHtml}</span>` : "";
      const rowActiveTone = !isClosed && (isPinned || inProgress || progress || unread);
      const cls = `th-pop-item${isAct ? " active" : ""}${stuck ? " is-stuck" : ""}${pending ? ` is-pending is-pending-${pendingKind}` : ""}${hasCollieBusy && !pending && !stuck ? " is-collie-busy" : ""}${unread && !pending && !stuck ? " is-unread" : ""}${waitingCueActive && !unread ? " is-waiting" : ""}${rowActiveTone ? " is-active" : " is-inactive"}${progress ? " has-task" : ""}`;
      const mainCls = `th-pop-main${endHtml ? " has-cue" : ""}${pending ? ` is-pending-${pendingKind}` : ""}${rowActiveTone ? "" : " is-inactive"}`;
      const baseTip = (pinnedFallback && !th.rootId) ? tx("notes.pinnedFallbackTip", "", { title: dispTitle }) : dispFullTitle;
      const tip = crossDayDate && fullDateTip ? `${baseTip} · ${fullDateTip}` : baseTip;
      return `<div class="th-card${isFocused ? " is-topic-focused" : ""}${progress ? " has-task" : ""}${isPinned ? " is-pinned" : ""}${workerSubHtml ? " has-worker-sub" : ""}" role="listitem"><div class="th-row-wrap${isAct ? " is-active" : ""}${isPinned ? " is-pinned" : ""}${!canPin ? " no-pin" : ""}${canRename ? " has-rename" : ""}${rowActiveTone ? "" : " is-inactive"}"><div class="${mainCls}">${leadHtml}<div class="th-title-box"><button type="button" class="${cls}" data-th-pick="${esc(th.rootId)}"${progress?.task_id ? ` data-np-task="${esc(progress.task_id)}"` : ""}${th.rootId ? ` data-th-latest="${esc(entryKey(th.latest))}" data-th-focus="${esc(urgentTargetId || entryKey(th.latest))}"` : ""}${stuck ? ' data-th-stuck="1"' : ""}${pending ? ` data-th-pending="1" data-th-pending-kind="${pendingKind}"` : ""}${hasCollieBusy ? ' data-th-collie-busy="1"' : ""}${hasWaitingTimer ? ' data-th-waiting="1"' : ""}${waitingTimerNextRun ? ` data-th-waiting-next="${esc(waitingTimerNextRun)}"` : ""}${unread ? ' data-th-unread="1"' : ""}${inProgress ? ' data-th-active="1"' : ""}${isStub ? ' data-th-stub="1"' : ""}${isClosed ? ' data-th-closed="1"' : ""}${isPinned ? ' data-th-pinned="1"' : ""}${pinnedFallback ? ' data-th-pinned-fallback="1"' : ""}${cleanRowTopic ? ` data-th-topic="${esc(cleanRowTopic)}"` : ""} aria-pressed="${isAct ? "true" : "false"}" title="${esc(tip)}"><span class="th-pop-title">${esc(dispTitle)}</span></button>${pinBtnHtml}</div>${endHtml}</div>${previewHtml}</div>${workerSubHtml}</div>`;
    };
    const searchHistLabel = tx("notes.searchHistoryTopics");
    const nbFold = (h, ms, cls = "") => `<div class="np-fold np-fold-more${cls}" style="--stagger: ${ms}ms"><div class="np-fold-inner">${h}</div></div>`;
    const renderActiveFold = (rows, limit, sepIdx, foldPreview, focusSep = false) => {
      const renderSlice = (slice, off) => slice.map((r, i) => {
        const idx = off + i, sep = focusSep && hasFocused && idx === 1 ? "focus" : (sepIdx > 0 && idx === sepIdx) ? "calm" : "";
        return (sep ? `<div class="np-th-calm-sep" data-sep="${sep}" role="separator" aria-hidden="true"></div>` : "") + renderRow(r, foldPreview);
      }).join("");
      const extra = rows.slice(limit);
      return { extra, html: rows.length ? renderSlice(rows.slice(0, limit), 0) + (extra.length ? nbFold(`<div class="np-th-sublist">${renderSlice(extra, limit)}</div>`, 40) : "") : "" };
    };
    const buildInactiveInner = (isSolo, forceOpen = false, listRows = shownInactive, totalCount = inactiveRows.length) => {
      const inactOpen = !!(forceOpen || inactiveThreadsOpen);
      const moreHistHtml = (listRows.length < totalCount || sup.earlier)
        ? `<button type="button" class="np-th-search-more" data-th-search>${searchIconSvg}<span>${esc(tx("notes.searchMoreHistory"))}</span></button>` : "";
      return `<div class="np-th-sec-inactive${isSolo ? " is-solo" : ""}${inactOpen ? " is-open" : ""}"><div class="np-th-subhead"><button type="button" class="np-th-inactive-toggle" data-th-inactive-toggle aria-expanded="${inactOpen ? "true" : "false"}" aria-controls="np-th-inactive-list"><span class="np-th-inactive-label"><svg class="np-th-chev" viewBox="0 0 12 12" aria-hidden="true"><path d="M4.5 2.5L8 6l-3.5 3.5"/></svg><span class="np-sec-title" id="np-h-th-inactive">${esc(tx("notes.historyThreads", "历史话题"))}</span></span><span class="np-sub">${totalCount}</span></button><button type="button" class="np-th-search-btn" data-th-search title="${esc(searchHistLabel)}" aria-label="${esc(searchHistLabel)}">${searchIconSvg}</button></div><div class="np-th-inactive-body" id="np-th-inactive-list"${inactOpen ? "" : ' aria-hidden="true" inert'}><div class="np-th-inactive-body-inner"><div class="np-th-sublist">${listRows.map((r) => renderRow(r, false)).join("")}</div>${moreHistHtml}</div></div></div>`;
    };

    if (splitTopicZones) {
      _npHasExtraThreads = false;
      const otherActive = shownActive.filter((r) => r !== focusedRow), otherInactiveAll = inactiveRows.filter((r) => r !== focusedRow), otherShownInactive = shownInactive.filter((r) => r !== focusedRow);
      const otherCalmCi = otherActive.findIndex((r) => !r.isPinned && r.tier >= 5), { extra: extraOther, html: otherActiveHtml } = renderActiveFold(otherActive, exp ? 3 : 2, otherCalmCi > 0 ? otherCalmCi : -1, false);
      const otherInactiveHtml = otherShownInactive.length
        ? (otherActive.length > 0 ? nbFold(buildInactiveInner(false, !!_npOt.hist, otherShownInactive, otherInactiveAll.length), 50, " np-th-inactive-fold") : buildInactiveInner(true, !!_npOt.hist, otherShownInactive, otherInactiveAll.length))
        : (otherActive.length > 0 ? soloSearchHtml : (sup.earlier ? `<button type="button" class="np-th-search-more is-solo" data-th-search>${searchIconSvg}<span>${esc(tx("notes.searchHistoryTopicsEllipsis"))}</span></button>` : ""));
      const hEx = otherActive.length > 0 ? otherShownInactive.length : 0, tot = otherActive.length + otherInactiveAll.length;
      Object.assign(_npOt, { has: otherActive.length > 0 || otherShownInactive.length > 0 || !!sup.earlier, tot, act: extraOther.length, hEx, ex: extraOther.length + hEx });
      if (_npO?.[2]) _npO[2].textContent = tot > 0 ? String(tot) : "";
      _nbAnimateListUpdate(renderRow(focusedRow, true), { canAnim: canListAnim, keepAnims });
      _nbMorphContainer(npOtherTopicsListEl, otherActiveHtml + otherInactiveHtml);
      _npDomGen++;
      syncNotebookExpanded();
      return;
    }

    resetOtherTopicsState();
    const { extra: extraActive, html: activeHtml } = renderActiveFold(shownActive, THREADS_COMPACT_ACTIVE, calmSplitIdx, true, true);
    _npHasExtraThreads = extraActive.length + shownInactive.length > 0;
    if (npThreadsMoreEl && _npHasExtraThreads) {
      npThreadsMoreEl.textContent = extraActive.length ? `+${extraActive.length}` : tx("notes.moreHistory", "+{n} 历史", { n: shownInactive.length });
      npThreadsMoreEl.title = extraActive.length
        ? (inactiveRows.length ? tx("notes.moreThreadsActiveWithHistTitle", "", { active: activeRows.length, hist: inactiveRows.length }) : tx("notes.moreThreadsActiveTitle", "", { n: activeRows.length }))
        : tx("notes.moreThreadsAllTitle", "", { all: allRows.length, hist: inactiveRows.length });
    }
    const activeRowsHtml = activeHtml || `<div class="np-empty" role="status">${esc(tx("notes.emptyActiveThreads", "暂无活跃话题"))}</div>`;
    const inactiveSecHtml = shownInactive.length ? nbFold(buildInactiveInner(shownActive.length === 0), 50, " np-th-inactive-fold") : soloSearchHtml;
    _nbAnimateListUpdate(activeRowsHtml + inactiveSecHtml, { canAnim: canListAnim, keepAnims });
    _npDomGen++;
    syncNotebookExpanded();
  }
  function handleNotebookThreadListClick(e) {
    if (e.target.closest(".th-inline-form")) return;
    const hit = (s) => e.target.closest(s);
    if (hit("[data-th-search]")) { stopEv(e); if (typeof openSuperSearchForTopics === "function") openSuperSearchForTopics(); return; }
    const renameBtn = hit("[data-th-rename]");
    if (renameBtn) { stopEv(e); startNotesTopicRename(renameBtn); return; }
    const pinBtn = hit("[data-th-pin]");
    if (pinBtn) { stopEv(e); toggleTopicPin(pinBtn.dataset.thPin, pinBtn.dataset.thPinRoot || "", pinBtn.dataset.thPinTopic || "", pinBtn.dataset.thPinTitle || ""); return; }
    const toggleBtn = e.target.closest("[data-th-inactive-toggle]");
    if (toggleBtn) {
      e.preventDefault();
      e.stopPropagation();
      const sec = toggleBtn.closest?.(".np-th-sec-inactive");
      const inOther = !!(typeof npOtherTopicsListEl !== "undefined" && npOtherTopicsListEl && sec && npOtherTopicsListEl.contains?.(sec));
      const willOpen = !((inOther && typeof _npOt !== "undefined" && _npOt.hist) || inactiveThreadsOpen);
      const mutate = () => {
        if (inOther && typeof _npOt !== "undefined" && _npOt.hist && !willOpen) _npOt.hist = false;
        inactiveThreadsOpen = willOpen;
        store.set("notesInactiveThreadsOpen", inactiveThreadsOpen);
        sec?.classList?.toggle("is-open", willOpen);
        toggleBtn.setAttribute?.("aria-expanded", willOpen ? "true" : "false");
        const body = sec?.querySelector?.(".np-th-inactive-body");
        if (body) { if ("inert" in body) body.inert = !willOpen; body.setAttribute?.("aria-hidden", willOpen ? "false" : "true"); }
      };
      if (typeof runNotebookTransition === "function") runNotebookTransition(mutate, { isCollapse: !willOpen, revealEl: willOpen ? (sec?.querySelector?.(".np-th-inactive-body-inner") || null) : null, revealCls: "is-np-reveal" });
      else { mutate(); if (typeof scheduleNotebookScrollEdge === "function") scheduleNotebookScrollEdge(); }
      return;
    }
    const wkSubBtn = e.target.closest("[data-th-worker]");
    if (wkSubBtn) {
      stopEv(e);
      const worker = wkSubBtn.dataset.thWorker || "";
      if (worker) openFromNotebook((ret) => openWorkerDrawer({ worker, title: wkSubBtn.dataset.npTitle || "", ...(ret ? { returnTo: ret } : {}) }));
      return;
    }
    const wkMoreBtn = hit("[data-th-wk-more]");
    if (wkMoreBtn) {
      stopEv(e);
      const root = wkMoreBtn.dataset.thWkMore || "", open = _nbWkExpRoot !== root;
      const run = () => { _nbWkExpRoot = open ? root : ""; invalidateCollieThreadsMenu(); renderCollieThreadsMenu(); };
      typeof runNotebookTransition === "function" ? runNotebookTransition(run, { isCollapse: !open }) : run();
      return;
    }
    const item = hit("[data-th-pick]");
    if (!item) return;
    e.stopPropagation();
    if (e.detail > 0) item.blur?.();
    const rootId = item.dataset.thPick, rowTopic = topicDisp(item.dataset.thTopic || "");
    if (activeThreadRoot && ((rootId && rootId === activeThreadRoot) || (rowTopic && normalizeTopicKey(getActiveTopicStageMeta()?.rawTopic) === normalizeTopicKey(rowTopic)))) { exitTopicFilter(); return; }
    if (!rootId) { openTopicByTitle(rowTopic, { fromSearch: false }); return; }
    const latestId = item.dataset.thLatest || "", coexist = isWideNotesViewport();
    if (!coexist) DrawerShell.clearNotesOverlay({ sync: true });
    enterTopicFilter(rootId, "", latestId, { defaultBottom: true, ...(rowTopic ? { fallbackTopic: rowTopic } : {}), ...(coexist ? { focusInput: false } : {}) });
  }
  thPopList?.addEventListener("click", handleNotebookThreadListClick);
  if (typeof npOtherTopicsListEl !== "undefined") npOtherTopicsListEl?.addEventListener("click", handleNotebookThreadListClick);


  function escRegex(s) {
    return String(s).replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  }
  var _workerThreadMapCache;
  function computeWorkerThreadMap() {
    const key = topicRenderKey();
    if (_workerThreadMapCache?.key === key) return _workerThreadMapCache.map;
    const out = new Map();
    for (const t of [...(sup.topics || []), ...(sup.threads || [])]) {
      const latestAt = toValidTs(t.latest_at);
      for (const name of t.workers || []) {
        const link = t.worker_links?.[name];
        (out.get(name) || out.set(name, []).get(name)).push({
          rootId: t.root_id, focusId: link?.entry_id || t.latest_id || t.root_id, title: t.title || t.topic, topic: t.topic || "", list: [],
          topicMatch: !!link?.topic_match, totalCount: t.total_count, latestAt, lastMentionAt: toValidTs(link?.mention_at) || latestAt, structured: link ? !!link.structured : true,
        });
      }
    }
    for (const [name, threads] of out) {
      threads.sort((a, b) => (b.topicMatch - a.topicMatch) || (b.lastMentionAt - a.lastMentionAt) || (b.structured - a.structured)
        || ((b.totalCount >= 3) - (a.totalCount >= 3)) || (b.latestAt - a.latestAt) || a.rootId.localeCompare(b.rootId));
      out.set(name, { ...threads[0], threads });
    }
    return (_workerThreadMapCache = { key, map: out }).map;
  }

  // ───────────────────────────── In-place Topic Filter (.topic-crumb soft-pill switcher)
  const [tsbEl, tcTrackRawEl, tcThumbEl, tcMainBtn, tcMainSep, tcHeadActsEl, tsbMobBackBtn, tsbTitleBtn, tsbRenameForm, tsbTitleInput, tsbRenameErrEl, tsbMoreBtn, tsbMoreMenu, tsbMoreList, tsbActPinBtn, tsbActRenameBtn, tsbActSep, tsbActCloseBtn] = [
    "topic-crumb", "tc-track", "tc-thumb", "tc-main-btn", "tc-main-sep", "tc-head-acts", "tsb-mob-back", "tsb-title", "tsb-rename-form", "tsb-title-input", "tsb-rename-err", "tsb-more-btn", "tsb-more-menu", "tsb-more-list", "tsb-act-pin", "tsb-act-rename", "tsb-act-sep", "tsb-act-close",
  ].map((id) => $("#" + id));
  const tcTrackEl = tcTrackRawEl || tsbEl;
  var tcCtxMenu = $("#tc-ctx-menu"), tcCtxList = $("#tc-ctx-list"), tcCtxPinBtn = $("#tc-ctx-pin"), tcCtxRenameBtn = $("#tc-ctx-rename");
  var TOPBAR_MAX_PINS = 4, _tcCtxTarget = null, _tcDrag = null, _tcNoClick = 0, _tcThumbAnim = null;
  var _tcItemAnims = new Map(), _tcFlipToken = 0, _tcHideGen = 0, _tcHideTimer = 0;
  const TOPIC_RENAME_MAX_RUNES = 40, TD_AUTO_PAGE_COOLDOWN_MS = 350, TOPIC_SLICE_LRU_MAX = 8, TOPIC_PENDING_SOFT_MS = 150, TOPIC_INIT_TAIL = 20, TOPIC_TAIL_STEP = 20;
  var _threadTopicDetail = null, _topicFilterSavedMainPos = null, _topicFilterFallbackTopic = "", tdOpenSeq = 0, tdLoadingRoot = false, tdPageBusy = "", tdPageError = "", tdPageNoProgress = "", tdPageLastTriggerAt = 0, tdTopicRevisionReload = null, tdTopicRevisionReloadGen = 0, tsbRenameState = null, topicMergePending = null, topicMergeHintEl = null, topicRenameBusy = false, topicCloseBusy = false;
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
  const _nbTopicHosts = () => [thPopList, npOtherTopicsListEl].filter(Boolean);
  function setNbLoading(rootId = "", fallbackTopic = "") {
    const hosts = _nbTopicHosts();
    if (!hosts.length) return;
    for (const h of hosts) for (const el of h.querySelectorAll?.(".th-pop-item.is-loading") || []) el.classList.remove("is-loading");
    if (!rootId && !fallbackTopic) return;
    const tk = normalizeTopicKey(fallbackTopic);
    for (const h of hosts) for (const el of h.querySelectorAll?.(".th-pop-item[data-th-pick]") || []) {
      if ((rootId && el.dataset?.thPick === rootId) || (tk && normalizeTopicKey(el.dataset?.thTopic || "") === tk)) { el.classList.add("is-loading"); return; }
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
  var _tfA = 0;
  function cancelTfAnim(box = $("#super-thread")) {
    if (_tfA) { if (_tfA.r) cancelAnimationFrame?.(_tfA.r); clearTimeout(_tfA.t); _tfA = 0; }
    box?.classList?.remove?.("is-tf-prep", "is-tf-enter", "is-tf-swap", "is-tf-exit");
    if (box?.dataset) delete box.dataset.tf;
  }
  function playTfAnim(box, cls, dur) {
    const hadSame = !!(cls && box?.classList && (box.classList.contains(cls) || _tfA?.c === cls));
    cancelTfAnim(box);
    if (!box?.classList || !cls || !gmLive()) return;
    const st = _tfA = { c: cls, r: 0, t: 0 };
    const go = () => {
      if (_tfA !== st) return;
      st.r = 0;
      box.classList.remove("is-tf-prep");
      if (box.dataset) delete box.dataset.tf;
      if (box.isConnected === false || !gmLive()) { cancelTfAnim(box); return; }
      box.classList.add(cls);
      st.t = setTimeout(() => { if (_tfA === st) cancelTfAnim(box); }, dur + 40);
    };
    if (hadSame && typeof requestAnimationFrame === "function") {
      if (box.dataset) box.dataset.tf = cls;
      box.classList.add("is-tf-prep");
      let r1 = 0;
      const id1 = requestAnimationFrame(() => {
        r1 = 1;
        if (_tfA !== st) return;
        st.r = 0;
        if (box.isConnected === false || !gmLive()) { cancelTfAnim(box); return; }
        let r2 = 0;
        const id2 = requestAnimationFrame(() => { r2 = 1; go(); });
        if (!r2 && _tfA === st) st.r = id2;
      });
      if (!r1 && _tfA === st) st.r = id1;
    } else go();
  }
  function clearPendingTopicSwitch(opts) {
    const sw = pendingTopicSwitch, box = $("#super-thread");
    if (sw?.softTimer) clearTimeout(sw.softTimer);
    pendingTopicSwitch = null;
    if (opts?.cancel && sw) tdOpenSeq++;
    sw?.skelEl?.remove?.();
    box?.classList?.remove?.("is-tf-pending");
    if (sw?.st >= 0 && box?.parentElement) box.parentElement.scrollTop = sw.st;
    setNbLoading();
    if (opts?.resync && sw?.dirty && view === "collie") renderSuper({ noEnterAnim: true });
  }
  function armPendingTopicSwitch(seq, rootId, fallbackTopic, prev) {
    const sw = { seq, rootId, fallbackTopic, prevRoot: prev, softTimer: 0, st: -1 };
    pendingTopicSwitch = sw;
    setNbLoading(rootId, fallbackTopic);
    sw.softTimer = setTimeout(() => {
      if (pendingTopicSwitch !== sw || seq !== tdOpenSeq) return;
      sw.softTimer = 0;
      const box = view === "collie" && !$("#v-collie")?.classList?.contains?.("is-parked") ? $("#super-thread") : null;
      if (!box) return;
      if (box.parentElement?.clientHeight > 0) sw.st = box.parentElement.scrollTop;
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
    tdPageLastTriggerAt = 0;
    _topicHiddenHead = 0;
  }
  function resolveActiveTopicThread(knownInfo = null) {
    return activeThreadRoot ? (resolveThread(knownInfo || computeReplyThreads(allKnownEntries()), activeThreadRoot, activeThreadAnchor || activeThreadRoot) || null) : null;
  }
  var _topicFilterHashSynced = false;
  function syncTopicFilterHash(rootId) {
    if (view !== "collie" || typeof replaceHash !== "function") { _topicFilterHashSynced = false; return; }
    const target = rootId ? `#/collie?topic=${encodeURIComponent(rootId)}` : "#/collie";
    if (location.hash !== target) replaceHash(target);
    _topicFilterHashSynced = !!rootId && location.hash === target;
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
  function openTcCtxMenu(ev, target) {
    if (!tcCtxMenu || !tcCtxPinBtn || !target?.topic) return;
    closeTsbMoreMenu();
    releasePopoverClosePin?.(tcCtxMenu);
    _tcCtxTarget = target;
    tcCtxPinBtn.textContent = tx(target.pinned ? "notes.unpinTopic" : "notes.pinTopic");
    if (tcCtxRenameBtn) {
      const canRen = !!target.canRename && !globalThis.__collieDemo;
      tcCtxRenameBtn.hidden = !canRen;
      if (canRen) tcCtxRenameBtn.textContent = tx("topic.renameTitle");
    }
    _showPop(tcCtxMenu);
    const vw = typeof innerWidth === "number" && innerWidth > 0 ? innerWidth : 1280, vh = typeof innerHeight === "number" && innerHeight > 0 ? innerHeight : 800;
    tcCtxMenu.style?.setProperty?.("left", `${Math.round(Math.max(8, Math.min(Number(ev?.clientX) || 16, vw - (tcCtxMenu.offsetWidth || 140) - 8)))}px`);
    tcCtxMenu.style?.setProperty?.("top", `${Math.round(Math.max(8, Math.min(Number(ev?.clientY) || 56, vh - (tcCtxMenu.offsetHeight || 76) - 8)))}px`);
    focusNS(tcCtxPinBtn);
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
  const topbarTopicStatus = (r) => (!r || r.isClosed) ? "idle" : (r.hasBlockedWorker || r.pending) ? "attn" : (r.hasActiveWorker || r.hasCollieBusy) ? "running" : r.unread ? "attn" : "idle";
  function collectTopbarPinnedTopics(nbData) {
    const pinnedRows = (nbData?.allRows || []).filter((r) => r && r.isPinned && !r.isClosed);
    if (!pinnedRows.length) return [];
    const orderByKey = new Map();
    for (const list of [computeEffectivePinnedTopicsRecords(), !serverHasPinnedTopics ? sup?.pinned_topics : null]) {
      for (const it of Array.isArray(list) ? list : []) for (const k of extractPinnedTopicKeys(it)) if (!orderByKey.has(k)) orderByKey.set(k, orderByKey.size);
    }
    const rankOf = (r, i) => {
      let best = Infinity;
      for (const k of topicCandidatePinKeys(r.th)) { const idx = orderByKey.get(k); if (idx !== undefined && idx < best) best = idx; }
      return best === Infinity ? 10000 + i : best;
    };
    const out = [], seen = new Set();
    for (const { r } of pinnedRows.map((r, i) => ({ r, rank: rankOf(r, i), i })).sort((a, b) => a.rank - b.rank || a.i - b.i)) {
      const th = r.th || {}, topic = cleanTopicText(th.topic || (th._pinKey ? th.title : "")), topicKey = normalizeTopicKey(topic), rootId = String(th.rootId || "").trim();
      const dedupKey = topicKey || rootId;
      if (!dedupKey || seen.has(dedupKey)) continue;
      seen.add(dedupKey);
      out.push({ key: rootId ? `r:${rootId}` : `t:${topicKey}`, rootId, latestId: String(th.latest?.id || rootId || "").trim(), topic, topicKey, title: cleanNotebookTitle(th.title) || cleanTopicText(th.title) || topic || tx("drawer.threadTitle"), status: topbarTopicStatus(r) });
      if (out.length >= TOPBAR_MAX_PINS) break;
    }
    return out;
  }
  const _tcSupportsScrollFade = () => typeof CSS !== "undefined" && typeof CSS.supports === "function" && CSS.supports("animation-timeline", "scroll(self inline)") && CSS.supports("mask-composite", "subtract") && CSS.supports("mask-clip", "no-clip");
  function _syncTcTrackFade() {
    if (!tcTrackEl || _tcSupportsScrollFade()) return;
    const sw = tcTrackEl.scrollWidth || 0, cw = tcTrackEl.clientWidth || 0, sl = tcTrackEl.scrollLeft || 0;
    const over = sw > cw + 1;
    nbSetCls(tcTrackEl, "is-overflow", over);
    nbSetCls(tcTrackEl, "more-start", over && sl > 2);
    nbSetCls(tcTrackEl, "more-end", over && sl + cw < sw - 2);
  }
  function _stopTcItemAnims() {
    _tcFlipToken++;
    if (_tcItemAnims.size) {
      for (const a of _tcItemAnims.values()) { try { a.cancel?.(); } catch {} }
      _tcItemAnims.clear();
    }
    tcTrackEl?.classList?.remove?.("is-flipping");
  }
  function _stopTcThumbGlide() {
    if (_tcThumbAnim) { try { _tcThumbAnim.cancel?.(); } catch {} _tcThumbAnim = null; }
    tcTrackEl?.classList?.remove?.("is-gliding");
    if (tcThumbEl) tcThumbEl.hidden = true;
  }
  function _tcGlideThumb(prevEl, prevLeft, prevWidth, nextEl) {
    _stopTcThumbGlide();
    if (!prevEl || !nextEl || prevEl === nextEl || !(prevWidth > 0) || !tcThumbEl || !tcTrackEl) return;
    const nextWidth = nextEl.offsetWidth || 0, nextLeft = nextEl.offsetLeft || 0;
    if (!(nextWidth > 0) || (Math.abs(nextLeft - prevLeft) < 1 && Math.abs(nextWidth - prevWidth) < 1)) return;
    if (typeof tcThumbEl.animate !== "function" || (typeof gmLive === "function" && !gmLive())) return;
    const dx = prevLeft - nextLeft, sx = prevWidth / nextWidth;
    tcThumbEl.hidden = false;
    tcThumbEl.style.left = `${nextLeft}px`;
    tcThumbEl.style.width = `${nextWidth}px`;
    tcThumbEl.style.transformOrigin = "left center";
    tcTrackEl.classList.add("is-gliding");
    try {
      const anim = tcThumbEl.animate([
        { transform: `translate3d(${dx.toFixed(1)}px, 0, 0) scaleX(${sx.toFixed(4)})` },
        { transform: "translate3d(0, 0, 0) scaleX(1)" },
      ], { duration: 190, easing: "cubic-bezier(0.22, 1, 0.36, 1)" });
      _tcThumbAnim = anim;
      const done = () => {
        if (_tcThumbAnim !== anim) return;
        _tcThumbAnim = null;
        tcTrackEl?.classList?.remove?.("is-gliding");
        if (tcThumbEl) tcThumbEl.hidden = true;
      };
      anim.onfinish = done;
      anim.oncancel = done;
    } catch {
      _stopTcThumbGlide();
    }
  }
  function _setTcLabel(btn, text) {
    let lbl = btn?.querySelector?.(".tc-pin-lbl") || null;
    let txt = lbl?.querySelector?.(".tc-pin-txt") || null;
    if (!lbl && typeof document?.createElement === "function") {
      lbl = mkTopicEl("span", "tc-pin-lbl");
      txt = mkTopicEl("span", "tc-pin-txt");
      lbl.appendChild(txt);
      btn.appendChild(lbl);
    }
    if (lbl) nbSetAttr(lbl, "data-lbl", text);
    if (txt) nbSetProp(txt, "textContent", text);
    else if (lbl) nbSetProp(lbl, "textContent", text);
  }
  function syncTopbarPinnedDom(items, mainSelected, opts = null) {
    if (!tcTrackEl || typeof document?.createElement !== "function" || typeof tcTrackEl.insertBefore !== "function") return;
    const trackVisible = !!(tsbEl && !tsbEl.hidden && !tcTrackEl.hidden);
    const canFlip = trackVisible && opts?.wasVisible !== false && !_tcDrag?.started && typeof tcTrackEl.getBoundingClientRect === "function" && (typeof gmLive !== "function" || gmLive());
    const overBefore = canFlip && (tcTrackEl.scrollWidth || 0) > (tcTrackEl.clientWidth || 0) + 1;
    const beforeLeft = canFlip ? new Map() : null;
    if (beforeLeft) {
      for (const ch of (tcTrackEl.children || [])) {
        if (!ch || ch.hidden || (!ch.classList?.contains?.("tc-seg-item") && ch !== tcMainSep)) continue;
        const r = ch.getBoundingClientRect?.();
        if (r && r.width > 0) beforeLeft.set(ch, r.left);
      }
    }
    const prevSel = trackVisible ? [...(tcTrackEl.children || [])].find((c) => c?.classList?.contains?.("tc-seg-item") && c.classList.contains("is-selected")) : null;
    const prevLeft = prevSel ? (prevSel.offsetLeft || 0) : 0;
    const prevWidth = prevSel ? (prevSel.offsetWidth || 0) : 0;
    if (tcMainBtn) {
      const mainLbl = tx("topic.mainAnchor");
      nbSetCls(tcMainBtn, "is-selected", mainSelected);
      nbSetAttr(tcMainBtn, "aria-pressed", mainSelected ? "true" : "false");
      nbSetProp(tcMainBtn, "title", mainSelected ? mainLbl : tx("topic.exitFilterAria"));
      _setTcLabel(tcMainBtn, mainLbl);
    }
    const prevSepHidden = tcMainSep ? !!tcMainSep.hidden : false;
    if (tcMainSep) tcMainSep.hidden = items.length === 0;
    const sepChanged = tcMainSep ? (!!tcMainSep.hidden !== prevSepHidden) : false;
    const existing = new Map();
    for (const ch of [...(tcTrackEl.children || [])]) {
      if (ch?.classList?.contains?.("tc-pin-item")) {
        const k = ch.dataset?.tcKey || "";
        if (k && !existing.has(k)) existing.set(k, ch);
        else ch.remove?.();
      }
    }
    const used = new Set(), entered = [];
    let nextSel = mainSelected ? tcMainBtn : null;
    const makeBtn = (item) => {
      let btn = existing.get(item.key);
      if (!btn) {
        btn = mkTopicEl("button", "tc-seg-item tc-pin-item", "", { type: "button" });
        const lbl = mkTopicEl("span", "tc-pin-lbl");
        lbl.appendChild(mkTopicEl("span", "tc-pin-txt"));
        btn.appendChild(lbl);
        entered.push(btn);
      }
      used.add(btn);
      const st = item.status || "idle", hasDot = st === "running" || st === "attn";
      nbSetProp(btn, "className", `tc-seg-item tc-pin-item${item.isSelected ? " is-selected" : ""}${item.isTemp ? " is-temp" : ""}`);
      Object.assign(btn.dataset, { tcKey: item.key, tcRoot: item.rootId || "", tcTopic: item.topic || "", tcLatest: item.latestId || "", tcStatus: st });
      nbSetAttr(btn, "aria-pressed", item.isSelected ? "true" : "false");
      nbSetProp(btn, "title", item.title);
      const curDot = btn.children?.[0]?.classList?.contains?.("tc-pin-dot") ? btn.children[0] : null;
      if (hasDot) {
        if (curDot) nbSetProp(curDot, "className", `tc-pin-dot is-${st}`);
        else btn.insertBefore(mkTopicEl("span", `tc-pin-dot is-${st}`, "", { "aria-hidden": "true" }), btn.children?.[0] || null);
      } else if (curDot) {
        curDot.remove?.();
      }
      _setTcLabel(btn, item.title);
      if (item.isSelected) nextSel = btn;
      return btn;
    };
    const nodes = items.map(makeBtn);
    let domMutated = false;
    for (const ch of [...(tcTrackEl.children || [])]) {
      if (ch?.classList?.contains?.("tc-pin-item") && !used.has(ch)) { ch.remove?.(); domMutated = true; }
    }
    const curPins = [...(tcTrackEl.children || [])].filter((c) => c?.classList?.contains?.("tc-pin-item"));
    if (curPins.length !== nodes.length || curPins.some((c, i) => c !== nodes[i])) {
      domMutated = true;
      let baseIdx = 0;
      const kids = [...(tcTrackEl.children || [])];
      for (let i = 0; i < kids.length; i++) if (!kids[i]?.classList?.contains?.("tc-pin-item")) baseIdx = i + 1;
      for (let i = 0; i < nodes.length; i++) {
        const node = nodes[i], ref = (tcTrackEl.children || [])[baseIdx + i] || null;
        if (ref === node) continue;
        if (node.parentNode === tcTrackEl && !(typeof Node !== "undefined" && node instanceof Node)) node.remove?.();
        _nbPlace(tcTrackEl, node, ref && ref.parentNode === tcTrackEl ? ref : null);
      }
    }
    if (nextSel && tcTrackEl.scrollWidth > tcTrackEl.clientWidth + 1 && typeof nextSel.scrollIntoView === "function") {
      try { nextSel.scrollIntoView({ block: "nearest", inline: "nearest", container: "nearest" }); }
      catch { try { nextSel.scrollIntoView({ block: "nearest", inline: "nearest" }); } catch {} }
    }
    if (canFlip && (domMutated || sepChanged)) {
      _stopTcThumbGlide();
      _stopTcItemAnims();
      const overAfter = (tcTrackEl.scrollWidth || 0) > (tcTrackEl.clientWidth || 0) + 1;
      const moves = [];
      for (const [el, bLeft] of beforeLeft) {
        if (!el?.isConnected || el.hidden) continue;
        const r = el.getBoundingClientRect?.();
        if (!r || !(r.width > 0)) continue;
        const dx = bLeft - r.left;
        if (Math.abs(dx) >= 1 && Math.abs(dx) <= 600) moves.push([el, dx]);
      }
      const newPins = entered.filter((el) => el?.isConnected !== false);
      if (moves.length || newPins.length) {
        if (!overBefore && !overAfter) tcTrackEl.classList?.add?.("is-flipping");
        const tok = ++_tcFlipToken, started = [], easing = "cubic-bezier(0.22, 1, 0.36, 1)";
        for (const [el, dx] of moves) {
          if (typeof el.animate !== "function") continue;
          try {
            const a = el.animate([{ transform: `translate3d(${dx.toFixed(1)}px, 0, 0)` }, { transform: "translate3d(0, 0, 0)" }], { duration: 190, easing });
            if (a) { _tcItemAnims.set(el, a); started.push(a); }
          } catch {}
        }
        for (const el of newPins) {
          if (typeof el.animate !== "function") continue;
          try {
            const a = el.animate([{ opacity: 0, transform: "scale(0.96)" }, { opacity: 1, transform: "scale(1)" }], { duration: 170, easing });
            if (a) { _tcItemAnims.set(el, a); started.push(a); }
          } catch {}
        }
        if (started.length) {
          Promise.allSettled(started.map(_nbAnimDone)).then(() => {
            if (_tcFlipToken !== tok) return;
            for (const [el, a] of [..._tcItemAnims]) if (started.includes(a)) _tcItemAnims.delete(el);
            tcTrackEl?.classList?.remove?.("is-flipping");
            _syncTcTrackFade();
          });
        } else {
          tcTrackEl.classList?.remove?.("is-flipping");
        }
      }
    } else if (trackVisible && !domMutated && prevSel && nextSel && prevSel !== nextSel && prevSel.isConnected !== false) {
      if (_tcItemAnims.size) _stopTcItemAnims();
      _tcGlideThumb(prevSel, prevLeft, prevWidth, nextSel);
    } else if (!trackVisible) {
      _stopTcThumbGlide();
      _stopTcItemAnims();
    }
    _syncTcTrackFade();
  }
  function getActiveTopicStageMeta(knownInfo = null) {
    if (!activeThreadRoot) return null;
    const th = resolveActiveTopicThread(knownInfo);
    const rawTopic = cleanTopicText(th?.topic || _topicFilterFallbackTopic || ""), tk = normalizeTopicKey(rawTopic);
    const title = cleanNotebookTitle(th?.title) || cleanTopicText(th?.title || "") || rawTopic || tx("drawer.threadTitle");
    const tone = typeof topicDotTone === "function" ? topicDotTone(rawTopic || title) : "0";
    const isNamed = !!rawTopic;
    const isPinned = !!(isNamed && isTopicRowPinned(th || { rootId: activeThreadRoot, topic: rawTopic, topicKey: tk }));
    const supMatch = (sup?.topics || []).find((t) => t && ((tk && normalizeTopicKey(t.topic) === tk) || t.root_id === activeThreadRoot));
    return { th, rawTopic, title, tone, isNamed, isPinned, isClosed: !!(th?.closed || supMatch?.closed || activeThreadTopic()?.closed) };
  }
  function syncTopicStageUI(knownInfo = null, nbData = null) {
    const active = !!activeThreadRoot, superInp = $("#super-input"), onbGated = superInp?.dataset?.onbGated || "", lang = curLang();
    const setItem = (el, hide, txt) => { if (!el) return; if (el.hidden !== hide) el.hidden = hide; if (txt != null && el.textContent !== txt) el.textContent = txt; };
    const meta = active ? getActiveTopicStageMeta(knownInfo) : null;
    if (active && !meta) return;
    const hasAnyPins = !!(pinnedTopicsLocal.size
      || (Array.isArray(sup?.pinned_topics) && sup.pinned_topics.length)
      || (!serverHasPinnedTopics && loadPinnedTopicsFallback().length)
      || (sup?.topics || []).some((t) => t?.pinned));
    const rowsData = (hasAnyPins || active) ? (nbData || collectNotebookTopicRows()) : null;
    const topPins = hasAnyPins ? collectTopbarPinnedTopics(rowsData) : [];
    const activeKey = active ? normalizeTopicKey(meta.rawTopic || "") : "";
    const activeRow = active && rowsData
      ? (rowsData.allRows.find((r) => (r.th?.rootId && r.th.rootId === activeThreadRoot) || (activeKey && r.th?.topicKey === activeKey)) || null)
      : null;
    const activeStatus = active ? topbarTopicStatus(activeRow) : "idle";
    const activePinIdx = active
      ? topPins.findIndex((p) => (p.rootId && p.rootId === activeThreadRoot) || (activeKey && p.topicKey === activeKey))
      : -1;
    const isTempActive = active && activePinIdx < 0;
    const segItems = topPins.map((p, i) => ({ ...p, isTemp: false, isSelected: i === activePinIdx }));
    if (isTempActive) {
      segItems.push({
        key: activeThreadRoot ? `r:${activeThreadRoot}` : `t:${activeKey}`,
        rootId: activeThreadRoot,
        latestId: String(meta.th?.latest?.id || activeThreadRoot || "").trim(),
        topic: meta.rawTopic || "",
        topicKey: activeKey,
        title: meta.title,
        status: activeStatus,
        isTemp: true,
        isSelected: true,
      });
    }
    const showCrumb = active || topPins.length > 0;
    const editing = active && !!tsbRenameState, canRename = active && canRenameThreadObj(meta.th);
    const itemsSig = segItems.map((b) => `${b.key}|${b.rootId}|${b.title}|${b.status}|${b.isTemp ? 1 : 0}|${b.isSelected ? 1 : 0}`).join("\x1e");
    const sig = active
      ? `1|${activeThreadRoot}|${meta.title}|${meta.tone}|${activeStatus}|${activePinIdx}|${isTempActive ? 1 : 0}|${meta.isNamed ? 1 : 0}|${meta.isPinned ? 1 : 0}|${meta.isClosed ? 1 : 0}|${editing ? 1 : 0}|${canRename ? 1 : 0}|${topicCloseBusy ? 1 : 0}|${lang}|${onbGated}|${itemsSig}`
      : `0|${lang}|${onbGated}|${itemsSig}`;
    if (sig === _tsbUiSig && !!$("#v-collie")?.classList?.contains?.("is-topic-filtered") === active && (!tsbEl || tsbEl.hidden === !showCrumb)) return;
    _tsbUiSig = sig;
    $("#v-collie")?.classList?.toggle?.("is-topic-filtered", active);
    syncSideActive();
    if (superInp && onbGated !== "1") {
      const p = tx(active ? "topic.inputPh" : "collie.inputPlaceholder");
      if (superInp.placeholder !== p) superInp.placeholder = p;
    }
    const wasHidden = !!tsbEl?.hidden;
    if (tsbEl) {
      tsbEl.hidden = !showCrumb;
      for (const [c, v] of [["is-active", active], ["has-pins", topPins.length > 0], ["is-temp-active", isTempActive], ["is-renaming", editing]]) nbSetCls(tsbEl, c, v);
      nbSetAttr(tsbEl, "aria-label", tx(active ? "topic.stageBarAria" : "topic.pinnedStripAria"));
      if (active) { Object.assign(tsbEl.dataset, { topicRoot: activeThreadRoot, tsbStatus: activeStatus }); tsbEl.style?.setProperty?.("--topic-dot", `var(--topic-dot-${meta.tone})`); }
      else { delete tsbEl.dataset.topicRoot; delete tsbEl.dataset.tsbStatus; }
    }
    if (tcTrackRawEl) tcTrackRawEl.hidden = editing;
    if (tsbMobBackBtn) tsbMobBackBtn.hidden = !active;
    if (!editing) {
      _tcHideGen++;
      if (_tcHideTimer) { clearTimeout(_tcHideTimer); _tcHideTimer = 0; }
      const hideAnims = (!showCrumb && !wasHidden && tsbEl && (typeof gmLive !== "function" || gmLive()) && typeof tsbEl.getAnimations === "function")
        ? tsbEl.getAnimations().filter((a) => a && a.playState === "running")
        : [];
      if (hideAnims.length) {
        _stopTcThumbGlide();
        _stopTcItemAnims();
        const gen = _tcHideGen, snapItems = segItems, snapMain = !active;
        const finishHide = () => {
          if (_tcHideGen !== gen) return;
          if (_tcHideTimer) { clearTimeout(_tcHideTimer); _tcHideTimer = 0; }
          if (tsbEl?.hidden) syncTopbarPinnedDom(snapItems, snapMain, { wasVisible: false });
        };
        _tcHideTimer = setTimeout(finishHide, 220);
        Promise.allSettled(hideAnims.map(_nbAnimDone)).then(finishHide);
      } else {
        syncTopbarPinnedDom(segItems, !active, { wasVisible: !wasHidden && showCrumb });
      }
    }
    if (!active) {
      clearStageTransient();
      setItem(tsbTitleBtn, true);
      setItem(tsbRenameForm, true);
      setItem(tcHeadActsEl, true);
      setItem(tsbMoreBtn, true);
      return;
    }
    if (tsbTitleBtn) setItem(tsbTitleBtn, editing, meta.title);
    setItem(tsbRenameForm, !editing);
    if (tsbRenameForm) tsbRenameForm.dataset.tsbStatus = activeStatus;
    if (!editing) setItem(tsbRenameErrEl, true, "");
    const hasPin = meta.isNamed, hasClose = meta.isNamed && !globalThis.__collieDemo;
    const hasMenuActs = hasPin || canRename || hasClose;
    setItem(tcHeadActsEl, !hasMenuActs);
    setItem(tsbMoreBtn, !hasMenuActs);
    setItem(tsbActPinBtn, !hasPin, tx(meta.isPinned ? "notes.unpinTopic" : "notes.pinTopic"));
    setItem(tsbActRenameBtn, !canRename, tx(meta.isNamed ? "topic.renameTitle" : "topic.nameTitle"));
    setItem(tsbActSep, !(hasClose && (hasPin || canRename)));
    if (tsbActCloseBtn) {
      setItem(tsbActCloseBtn, !hasClose, tx(meta.isClosed ? "topic.reopenAction" : "topic.closeAction"));
      tsbActCloseBtn.disabled = topicCloseBusy;
      tsbActCloseBtn.classList?.toggle?.("is-close", !meta.isClosed);
    }
  }
  function getActiveTopicSendContext() {
    if (!activeThreadRoot) return null;
    const { th, entries } = resolveFilteredSuperEntries(allKnownEntries()) || {}, topic = cleanTopicText(th?.topic || _topicFilterFallbackTopic || "");
    const list = entries?.length ? entries : (th?.list || []);
    let targetMsg = [...list].reverse().find((m) => m?.id && !isPendingChatDelete(m.id) && m.role !== "event")
      || (th?.latest?.id && !isPendingChatDelete(th.latest.id) ? th.latest : { id: activeThreadRoot, role: "collie", text: "" });
    const re = targetMsg?.id ? { entry: targetMsg.id, who: typeof threadWhoLabel === "function" ? threadWhoLabel(targetMsg) : identityDisplayName(), text: targetMsg.text || "", ...(topic ? { topic } : {}) } : null;
    return { rootId: th?.rootId || activeThreadRoot, topic, re, replyTo: targetMsg?.id || "" };
  }
  function resolveFilteredSuperEntries(knownEntries, knownThreadInfo, opts = null) {
    if (!activeThreadRoot) return null;
    const tailSynced = syncThreadTopicTail();
    const effKnown = tailSynced ? allKnownEntries() : (knownEntries || allKnownEntries());
    const info = (!tailSynced && knownThreadInfo) ? knownThreadInfo : computeReplyThreads(effKnown);
    const th = resolveActiveTopicThread(info), picked = new Map(), order = [];
    const push = (e) => { if (!e || (e.id && isPendingChatDelete(e.id))) return; const k = entryKey(e); if (k && !picked.has(k)) { picked.set(k, e); order.push(e); } };
    for (const e of (th?.list || [])) push(e);
    const tk = th?.topicKey || normalizeTopicKey(_topicFilterFallbackTopic), ids = new Set([...(th?.entryIDs || []), ...order.map((e) => e?.id).filter(Boolean)]);
    for (const ps of (pendingSays || [])) {
      if (ps && ((tk && normalizeTopicKey(ps.topic) === tk) || (ps.re?.entry && (ids.has(ps.re.entry) || ps.re.entry === activeThreadRoot)))) { push(ps); if (ps.id) ids.add(ps.id); }
    }
    if (info?.byId) {
      const minN0 = entryIdNum(order[0]?.id), curT = th?.topic || _topicFilterFallbackTopic;
      for (let i = 0; i < order.length; i++) {
        const pid = order[i]?.re?.entry, p = pid && !picked.has(pid) && !isPendingChatDelete(pid) ? info.byId.get(pid) : null;
        if (!p || (p.role !== "user" && p.role !== "collie") || isHiddenSuperEntry(p) || cleanTopicText(p.topic)) continue;
        const pRoot = info.allMsgToRoot?.get(pid) || "", pn = entryIdNum(p.id);
        if (topicsConflict(pRoot ? (info.allThreads?.get(pRoot)?.topic || "") : "", curT) || (th?.hasOlder && minN0 > 0 && pn > 0 && pn < minN0)) continue;
        push(p); if (p.id) ids.add(p.id);
      }
    }
    const wks = new Set(th?.workers || []), wBy = getWorkerLookup().byName, minN = entryIdNum(order[0]?.id), maxN = entryIdNum(order.at(-1)?.id);
    for (const e of (effKnown || [])) {
      if (!e || e.role !== "event" || e.tone !== "spawn") continue;
      const ref = String(e.ref || "").trim(), w = ref ? wBy.get(ref) : null, en = entryIdNum(e.id);
      if (!((ref && wks.has(ref)) || (w?.origin_entry && ids.has(w.origin_entry)) || (tk && normalizeTopicKey(e.topic || w?.topic || "") === tk))) continue;
      if ((th?.hasOlder && minN > 0 && en > 0 && en < minN - 2) || (th?.hasNewer && maxN > 0 && en > 0 && en > maxN + 2)) continue;
      push(e);
    }
    order.sort((a, b) => {
      const na = entryIdNum(a?.id), nb = entryIdNum(b?.id);
      if (na > 0 && nb > 0 && na !== nb) return na - nb;
      return (!a?.id && !!a?._localId) - (!b?.id && !!b?._localId) || (toValidTs(a?.at) || 0) - (toValidTs(b?.at) || 0);
    });
    if (opts?.full) return { th, entries: order, memOlderCount: 0 };
    const missId = !tdLoadingRoot && !tdPageBusy && /^e\d+$/.test(th?.latest?.id || "") && !picked.has(th.latest.id) ? th.latest.id : "";
    if (missId && !tdRootFetchTried.has(`${activeThreadRoot}|${missId}`)) {
      const s = tdOpenSeq, r = activeThreadRoot;
      Promise.resolve().then(() => { if (s === tdOpenSeq && activeThreadRoot === r) ensureTopicSliceLoaded(r, "", missId, s, { defaultBottom: true }); });
    }
    if (_topicHiddenHead < 0 || _topicHiddenHead > order.length) _topicHiddenHead = Math.max(0, order.length - TOPIC_INIT_TAIL);
    const memOlderCount = _topicHiddenHead > 0 ? _topicHiddenHead : 0;
    return { th, entries: memOlderCount > 0 ? order.slice(memOlderCount) : order, memOlderCount };
  }
  function getTopicSlicePageItems(th) {
    if (!activeThreadRoot) return { before: null, after: null, beforeItems: [], afterItems: [] };
    const row = (dir, kind, label) => ({
      key: `__topic_page_${dir}__`, sig: `tp|${dir}|${kind}|${label}`,
      render: () => `<div class="topic-slice-status is-${kind}${dir === "after" ? " is-after" : ""}" data-topic-page-status="${dir}" ${kind === "error" ? `role="status"><button type="button" class="topic-slice-retry" data-topic-page="${dir}">${esc(label)}</button>` : `aria-busy="true"><span>${esc(label)}</span>`}</div>`,
    });
    const errLbl = tx("common.loadFailed") + " · " + tx("common.retry");
    const before = (tdPageBusy === "before" || (tdLoadingRoot && !th?.list?.length)) ? row("before", "loading", tx("drawer.threadLoadingEarlier")) : tdPageError === "before" ? row("before", "error", errLbl) : null;
    const after = tdPageBusy === "after" ? row("after", "loading", tx("drawer.threadLoadingLater")) : tdPageError === "after" ? row("after", "error", errLbl) : null;
    return { before, after, beforeItems: before ? [before] : [], afterItems: after ? [after] : [] };
  }
  function mergeThreadPage(prev, res, dir) {
    const t = res.topic;
    if (res.has_older == null) return t;
    const ids = [...new Set([...(prev?.entry_ids || []), ...(t.entry_ids || [])])].sort((a, b) => entryIdNum(a) - entryIdNum(b));
    const newer = entryIdNum(prev?.latest_id) > entryIdNum(t.latest_id) ? prev : t;
    const arts = Array.isArray(res.artifacts) ? res.artifacts : (Array.isArray(prev?.artifacts) ? prev.artifacts : null);
    return {
      ...newer, entry_ids: ids,
      parent_ids: { ...prev?.parent_ids, ...t.parent_ids },
      worker_reports: { ...prev?.worker_reports, ...t.worker_reports },
      ...(t.progress || prev?.progress ? { progress: t.progress || prev.progress } : {}),
      ...(arts ? { artifacts: arts } : {}),
      has_older: dir === "after" ? prev.has_older : res.has_older,
      has_newer: (dir === "before" ? prev.has_newer : res.has_newer) || ids.at(-1) !== newer.latest_id,
    };
  }
  function syncThreadTopicTail() {
    const topic = activeThreadTopic();
    if (topic?.has_newer == null) return false;
    const key = normalizeTopicKey(topic.topic), last = entryIdNum(topic.latest_id);
    const match = (t) => key && t.topic ? normalizeTopicKey(t.topic) === key : (t.root_id === topic.root_id || t.entry_ids?.includes(topic.latest_id));
    const live = sup.topics?.find(match) || sup.threads?.find(match);
    if (!live || entryIdNum(live.latest_id) <= last) return false;
    const next = { ...topic, latest_id: live.latest_id, latest_at: live.latest_at, latest_role: live.latest_role, ...(live.preview ? { preview: live.preview } : {}), has_newer: true };
    const byId = new Map((sup.entries || []).map((e) => [e.id, e]));
    const liveIds = Array.isArray(live.entry_ids) ? live.entry_ids : [];
    const lastIdx = liveIds.indexOf(topic.latest_id);
    const ids = liveIds.includes(live.latest_id)
      ? [...new Set(liveIds)].filter((id) => entryIdNum(id) > last).sort((a, b) => entryIdNum(a) - entryIdNum(b))
      : [];
    const allInSup = ids.length > 0 && ids.every((id) => byId.has(id));
    const canBridgeTail = !topic.has_newer && allInSup && (
      (lastIdx >= 0 && (ids.length === 1 || lastIdx >= 2))
      || (typeof promotedPendingKeys !== "undefined" && ids.every((id) => promotedPendingKeys.has(id)))
    );
    const contiguous = !topic.totalUnknown && ids.length > 0 && (
      (lastIdx >= 0 && (!sup.earlier || byId.has(topic.latest_id))) || canBridgeTail
    );
    if (!contiguous) {
      _threadTopicDetail.topic = { ...next, totalUnknown: true }; return true;
    }
    next.total_count += ids.length; next.reply_count = next.total_count - 1;
    if (!topic.has_newer && allInSup) {
      Object.assign(next, { has_newer: false, entry_ids: (topic.entry_ids || []).concat(ids), parent_ids: { ...topic.parent_ids, ...live.parent_ids }, worker_reports: { ...topic.worker_reports, ...live.worker_reports } });
      mergeTdEntries(ids.map((id) => byId.get(id)), next.entry_ids);
    }
    _threadTopicDetail.topic = next;
    return true;
  }
  function applyFetchedTopicResult(fetched) {
    if (!fetched?.topic?.root_id) return null;
    const { revision, topic, entries } = fetched, prevRoot = _threadTopicDetail?.topic?.root_id || "";
    if (prevRoot && prevRoot !== topic.root_id) {
      tsLRUSaveActive();
      tdEntries = [];
      for (const k of [...tdRootFetchTried]) if (k.startsWith(prevRoot + "|")) tdRootFetchTried.delete(k);
    }
    mergeTdEntries(entries, topic.entry_ids);
    _threadTopicDetail = { revision, topic };
    const mt = sup?.topics?.find?.((t) => t?.root_id === topic.root_id);
    if (mt && !topic.worker_links_trimmed) {
      if (topic.worker_links && typeof topic.worker_links === "object") mt.worker_links = { ...topic.worker_links, ...(mt.worker_links || {}) };
      if (topic.workers?.length) mt.workers = [...new Set([...topic.workers, ...(mt.workers || [])])];
      mt.worker_links_trimmed = false;
    }
    syncThreadTopicTail();
    const curTopic = activeThreadTopic();
    if (curTopic) tsLRUSave({ revision, topic: curTopic }, tdEntries);
    if (curTopic && activeThreadRoot && typeof syncNotebookActiveArtifactMarks === "function") syncNotebookActiveArtifactMarks();
    return curTopic;
  }
  async function fetchThreadTopic(key, value, stillCurrent, direction = "", fetchOpts = null) {
    if (!value) return null;
    const revision = sup.chat_revision || 0, ids = activeThreadTopic()?.entry_ids;
    const page = direction ? `&${direction}=${encodeURIComponent(direction === "before" ? ids?.[0] : ids?.at(-1))}` : "";
    const result = await api(`/api/super/topics/view?${key}=${encodeURIComponent(value)}${page}${!direction && fetchOpts?.tail ? "&tail=1" : ""}`);
    if (!stillCurrent() || revision !== (sup.chat_revision || 0) || !result?.topic?.root_id) return null;
    const topic = mergeThreadPage(direction ? activeThreadTopic() : null, result, direction);
    const entries = Array.isArray(result.entries) ? result.entries : [];
    if (fetchOpts?.stageOnly) {
      if (typeof ingestEntryFileMeta === "function") ingestEntryFileMeta(entries);
      return { revision, topic, entries };
    }
    return applyFetchedTopicResult({ revision, topic, entries });
  }
  async function loadThreadPage(dir, opts = {}) {
    const topic = activeThreadTopic(), hasDir = (t) => !!(dir === "before" ? t?.has_older : t?.has_newer);
    if (tdPageBusy || !hasDir(topic) || (opts.auto && (tdPageError === dir || tdPageNoProgress === dir))) return false;
    const seq = tdOpenSeq, cur = () => seq === tdOpenSeq && !!activeThreadRoot, edge = (t) => dir === "before" ? t.entry_ids?.[0] : t.entry_ids?.at(-1);
    const prevLen = topic.entry_ids?.length || 0, prevEdge = edge(topic);
    if (opts.auto) tdPageLastTriggerAt = performance.now();
    else if (tdPageNoProgress === dir) tdPageNoProgress = "";
    const sc = view === "collie" ? viewScroller("collie") : null, snap = sc ? captureColliePos(sc) : null;
    tdPageBusy = dir;
    if (tdPageError === dir) tdPageError = "";
    if (view === "collie") renderSuper({ noEnterAnim: true, ...(snap ? { restore: snap, once: true } : {}) });
    let grew = false;
    try {
      const res = await fetchThreadTopic("entry", topic.entry_ids?.includes(activeThreadAnchor) ? activeThreadAnchor : (topic.entry_ids?.[0] || activeThreadRoot), cur, dir);
      if (!cur()) return false;
      if (!res) tdPageError = dir;
      else {
        grew = (res.entry_ids?.length || 0) > prevLen || edge(res) !== prevEdge;
        if (!grew && hasDir(res)) tdPageNoProgress = dir;
        else if (tdPageNoProgress === dir) tdPageNoProgress = "";
      }
    } catch { if (cur()) tdPageError = dir; }
    finally {
      if (cur()) {
        tdPageBusy = "";
        if (opts.auto) tdPageLastTriggerAt = performance.now();
        if (view === "collie") {
          const post = sc ? ((dir === "before" && typeof ScrollController !== "undefined" && typeof ScrollController.capturePrependAnchor === "function") ? ScrollController.capturePrependAnchor(sc) : captureColliePos(sc)) : snap;
          renderSuper({ noEnterAnim: true, earlierPrepend: dir === "before" && !tdPageError, ...(post ? { restore: post, once: true } : {}) });
        }
      }
    }
    return grew;
  }
  function maybeAutoLoadTopicPage(opts = {}) {
    if (!activeThreadRoot || view !== "collie" || tdPageBusy || tdLoadingRoot || (typeof isLayoutGliding === "function" && isLayoutGliding())) return false;
    const dir = opts.direction;
    if (dir !== "before" && dir !== "after") return false;
    const sc = viewScroller("collie"), ch = typeof opts.ch === "number" ? opts.ch : (sc?.clientHeight || 0);
    if (!(ch > 0) || (!opts.ignoreCooldown && tdPageLastTriggerAt && (performance.now() - tdPageLastTriggerAt) < TD_AUTO_PAGE_COOLDOWN_MS)) return false;
    const sh = typeof opts.sh === "number" ? opts.sh : (sc?.scrollHeight || 0), st = typeof opts.st === "number" ? opts.st : (sc?.scrollTop || 0);
    const maxR = Math.max(0, sh - ch), edge = Math.min(Math.max(360, Math.round(ch * 0.85)), Math.max(40, Math.floor(maxR * 0.45)));
    if ((dir === "before" ? st : Math.max(0, maxR - st)) > edge && maxR > 24) return false;
    // Reveal deferred earlier entries from in-memory slice first (anchored prepend, zero height estimation).
    if (dir === "before" && _topicHiddenHead > 0) {
      const snap = sc ? ((typeof ScrollController !== "undefined" && typeof ScrollController.capturePrependAnchor === "function") ? ScrollController.capturePrependAnchor(sc) : captureColliePos(sc)) : null;
      const preST = sc ? sc.scrollTop : 0;
      _topicHiddenHead = Math.max(0, _topicHiddenHead - TOPIC_TAIL_STEP);
      tdPageLastTriggerAt = performance.now();
      renderSuper({ noEnterAnim: true, earlierPrepend: false, ...(snap ? { restore: snap, once: true } : {}) });
      if (sc) {
        collieLastST = sc.scrollTop;
        if (snap && preST <= 80 && typeof ScrollController !== "undefined" && typeof ScrollController.recheckPrepend === "function") {
          ScrollController.recheckPrepend(sc, snap);
        }
      }
      return true;
    }
    const topic = activeThreadTopic();
    if (topic?.has_older == null || !(dir === "before" ? topic.has_older : topic.has_newer) || tdPageError === dir || tdPageNoProgress === dir) return false;
    loadThreadPage(dir, { auto: true });
    return true;
  }
  function focusEntryInTopicStage(focusId) {
    const box = focusId && view === "collie" ? $("#super-thread") : null;
    if (!box?.parentElement) return false;
    const id = typeof CSS?.escape === "function" ? CSS.escape(focusId) : focusId;
    const target = box.querySelector(`.msg[data-id="${id}"], .event[data-id="${id}"]`);
    if (!target) return false;
    const sc = box.parentElement;
    const row = target.closest?.(".say, .mine") || target;
    ScrollController.releaseBottomStick({ cancelRAF: true });
    ScrollController.beginProgrammatic();
    if (typeof row.scrollIntoView === "function") {
      markProgrammaticScroll(240);
      row.scrollIntoView({ block: "center", behavior: "auto" });
      ScrollController.rememberReadingPosition(sc);
    }
    target.classList?.add?.("flash", "is-flash-soft");
    flashEntry = { id: focusId, until: Date.now() + 1400, soft: true, sourceId: "" };
    setTimeout(() => target.classList?.remove?.("flash", "is-flash-soft"), 1400);
    return true;
  }
  function hasTopicSliceMissing(th, focusMsgId = "") {
    if (!th || !th.list?.length) return true;
    if (th.localOnly) return false;
    return !!th.missingRoot || !!th.workerLinksTrimmed
      || ((th.totalCount || 0) > th.list.length && !th.paged)
      || (Array.isArray(th.entryIDs) && th.list.length < new Set(th.entryIDs).size)
      || [th.latest?.id, focusMsgId].some((id) => /^e\d+$/.test(id || "") && !th.list.some((m) => m?.id === id));
  }
  function ensureTopicSliceLoaded(rootId, focusMsgId, anchorId, seq, opts = {}, knownInfo = null) {
    const th = resolveThread(knownInfo || computeReplyThreads(allKnownEntries()), rootId, anchorId || rootId);
    if (!hasTopicSliceMissing(th, focusMsgId) || opts._loaded || tdLoadingRoot) return false;
    const fetchKey = [focusMsgId, anchorId, rootId].find((x) => /^e\d+$/.test(x || "")) || "", triedKey = `${rootId}|${fetchKey || _topicFilterFallbackTopic}`;
    if ((!fetchKey && !_topicFilterFallbackTopic) || (!opts.forceFetch && tdRootFetchTried.has(triedKey))) return false;
    tdRootFetchTried.add(triedKey);
    const cur = () => seq === tdOpenSeq && activeThreadRoot === rootId;
    tdLoadingRoot = true;
    if (view === "collie") { flushParkedSuperRows(true); renderSuper({ noEnterAnim: true }); }
    (async () => {
      try {
        const fo = opts.defaultBottom && !focusMsgId ? { tail: true } : null;
        const fetched = fetchKey ? await fetchThreadTopic("entry", fetchKey, cur, "", fo) : await fetchThreadTopic("topic", _topicFilterFallbackTopic, cur, "", fo);
        if (cur() && fetched?.root_id && fetched.root_id !== activeThreadRoot) { activeThreadRoot = fetched.root_id; syncTopicFilterHash(activeThreadRoot); }
      } catch { if (cur()) tdPageError = "before"; }
      finally {
        if (seq === tdOpenSeq) {
          tdLoadingRoot = false;
          if (activeThreadRoot && view === "collie") {
            syncTopicStageUI();
            const sc = !focusMsgId ? viewScroller("collie") : null, snap = sc && sc.scrollTop > 0 && !isCollieNearBottom(sc) ? captureColliePos(sc) : null;
            renderSuper({ force: true, noEnterAnim: true, ...(focusMsgId ? {} : snap ? { restore: snap, once: true } : { scrollBottom: opts.defaultBottom !== false }) });
            if (focusMsgId) focusEntryInTopicStage(focusMsgId);
          }
        }
      }
    })();
    return true;
  }
  const _activeTk = (th) => normalizeTopicKey(th?.topic || getActiveTopicStageMeta()?.rawTopic || _topicFilterFallbackTopic || "");
  const _outsideRes = (rootId = "", topic = "", cnt = 0, staged = null) => ({
    status: "outside",
    otherTopic: (rootId && (topic || cnt >= 2)) ? { rootId, topic, ...(staged ? { staged } : {}) } : null,
  });
  function saveViewScrollPos(sc, opts = {}) {
    if (!sc || sc.clientHeight <= 0 || view !== "collie") return null;
    let snap = captureColliePos(sc);
    if (!snap) return null;
    const lr = typeof ScrollController?.activeRestore === "function" ? ScrollController.activeRestore() : null;
    if (lr && !lr.unreadSep && !lr.atBottom && lr.anchorId && Math.abs(sc.scrollTop - (lr.scrollTop ?? sc.scrollTop)) <= 2 && !snap.anchorId) snap = { ...lr, scrollTop: sc.scrollTop };
    if (!activeThreadRoot) { if (!opts.skipSaveMainPos) _topicFilterSavedMainPos = snap; return snap; }
    const tk = _activeTk();
    _topicScrollPos.delete(activeThreadRoot);
    if (tk) for (const [k, v] of [..._topicScrollPos]) if (k !== activeThreadRoot && v.topicKey === tk) _topicScrollPos.delete(k);
    _topicScrollPos.set(activeThreadRoot, { rootId: activeThreadRoot, topicKey: tk, snap, hiddenHead: _topicHiddenHead });
    while (_topicScrollPos.size > 32) _topicScrollPos.delete(_topicScrollPos.keys().next().value);
    return snap;
  }
  function getSavedTopicScrollPos(rootId, fallbackTopic = "") {
    if (!_topicScrollPos.size) return null;
    if (rootId && _topicScrollPos.has(rootId)) return _topicScrollPos.get(rootId);
    const tk = normalizeTopicKey(fallbackTopic);
    return tk ? ([..._topicScrollPos.values()].find((r) => r.topicKey === tk) || null) : null;
  }
  function isSameActiveTopicTarget(targetRootId, targetTopic = "") {
    if (!activeThreadRoot) return false;
    const rid = String(targetRootId || "").trim();
    if (rid && rid === activeThreadRoot) return true;
    const curKey = _activeTk(), tKey = normalizeTopicKey(targetTopic);
    if (curKey && tKey && curKey === tKey) return true;
    if (!rid || !curKey) return false;
    const info = computeReplyThreads(allKnownEntries());
    return (info.allThreads?.get(rid) || info.allThreads?.get(info.allMsgToRoot?.get(rid)))?.topicKey === curKey;
  }
  function _restoreHead(restoreTarget, savedHead, knownEntries, info) {
    const list = resolveFilteredSuperEntries(knownEntries, info, { full: true })?.entries || [];
    if (!list.length) return 0;
    const want = [restoreTarget?.anchorId, ...(Array.isArray(restoreTarget?.fallbackIds) ? restoreTarget.fallbackIds : [])].filter(Boolean);
    const idx = want.reduce((hit, id) => (hit >= 0 ? hit : list.findIndex((x) => x?.id === id)), -1);
    let head = (typeof savedHead === "number" && savedHead >= 0) ? Math.min(savedHead, list.length) : Math.max(0, list.length - TOPIC_INIT_TAIL);
    return idx >= 0 ? (idx < head ? Math.max(0, idx - 5) : head) : (want.length || typeof restoreTarget?.scrollTop === "number") ? 0 : head;
  }
  function resolveTargetInActiveTopicSync(targetId) {
    if (!activeThreadRoot || !targetId) return _outsideRes();
    const known = allKnownEntries(), info = computeReplyThreads(known), full = resolveFilteredSuperEntries(known, info, { full: true });
    const memIdx = (full?.entries || []).findIndex((x) => x?.id === targetId);
    if (memIdx >= 0) {
      const sc = view === "collie" ? viewScroller("collie") : null;
      if (_topicHiddenHead > memIdx) {
        const snap = sc ? (typeof ScrollController?.capturePrependAnchor === "function" ? ScrollController.capturePrependAnchor(sc) : captureColliePos(sc)) : null;
        _topicHiddenHead = Math.max(0, memIdx - 5);
        renderSuper({ force: true, noEnterAnim: true, ...(snap ? { restore: snap, once: true } : {}) });
      } else renderSuper({ noEnterAnim: true });
      return { status: "mounted" };
    }
    const curTh = full?.th || resolveActiveTopicThread(info), curKey = normalizeTopicKey(curTh?.topic || _topicFilterFallbackTopic || "");
    const ent = info.byId?.get(targetId) || null, rid = info.allMsgToRoot?.get(targetId) || "", tTh = rid ? info.allThreads?.get(rid) : null;
    const tTopic = cleanTopicText(ent?.topic || tTh?.topic || ""), tKey = normalizeTopicKey(tTopic);
    if (rid && rid !== activeThreadRoot && !(curKey && tKey && curKey === tKey)) return _outsideRes(rid, tTopic, tTh?.totalCount || 0);
    return (/^e\d+$/.test(targetId) && !!(curTh?.hasOlder || curTh?.hasNewer || curTh?.missingRoot || !ent || (curTh?.totalCount || 0) > (curTh?.list?.length || 0)))
      ? { status: "probe", curTh, curKey }
      : _outsideRes();
  }
  async function probeTargetInActiveTopicServer(targetId, curTh, curKey, isCanceled) {
    const seq = tdOpenSeq, stillCur = () => seq === tdOpenSeq && !!activeThreadRoot && !isCanceled?.();
    try {
      const staged = await fetchThreadTopic("entry", targetId, stillCur, "", { stageOnly: true });
      if (!stillCur()) return { status: "canceled" };
      const st = staged?.topic;
      if (st?.root_id) {
        const stKey = normalizeTopicKey(st.topic || "");
        if (st.root_id === activeThreadRoot || (curKey && stKey && curKey === stKey) || st.entry_ids?.includes?.(activeThreadRoot) || curTh?.entryIDs?.includes?.(st.root_id)) {
          tdEntries = []; applyFetchedTopicResult(staged); _topicHiddenHead = 0;
          if (st.root_id !== activeThreadRoot) { activeThreadRoot = st.root_id; syncTopicFilterHash(activeThreadRoot); }
          renderSuper({ force: true, noEnterAnim: true });
          return { status: "switched" };
        }
        return _outsideRes(st.root_id, st.topic || "", st.total_count || 0, staged);
      }
    } catch { if (isCanceled?.()) return { status: "canceled" }; }
    return _outsideRes();
  }
  const _savedAnchor = (rec) => (rec?.snap && !rec.snap.atBottom && /^e\d+$/.test(rec.snap.anchorId || "")) ? rec.snap.anchorId : "";
  const _resetTopicScroll = (resetNb) => {
    ScrollController.cancelAnchors();
    ScrollController.releaseBottomStick({ cancelRAF: true });
    jumpReturnOrigin = null;
    if (resetNb) { _nbWkExpRoot = ""; _npOtherTopicsExpanded = false; if (typeof _npOt !== "undefined") _npOt.hist = false; notesWbExpanded.clear(); }
  };
  function commitTopicFilter(canonRoot, focusMsgId, anchorId, opts, info, prev) {
    const sc = view === "collie" ? viewScroller("collie") : null;
    const departingRoot = activeThreadRoot;
    if (sc && sc.clientHeight > 0 && departingRoot !== canonRoot) saveViewScrollPos(sc, opts);
    clearStageTransient();
    if (typeof cancelSuperRichLayoutSync === "function") cancelSuperRichLayoutSync();
    if (departingRoot !== canonRoot) _resetTopicScroll(false);
    const cls = prev === canonRoot ? "" : (prev ? "is-tf-swap" : "is-tf-enter"), dur = 180;
    const resolved = resolveThread(info, canonRoot, anchorId || focusMsgId || canonRoot);
    if (prev !== canonRoot) { _nbWkExpRoot = ""; _npOtherTopicsExpanded = false; if (typeof _npOt !== "undefined") _npOt.hist = false; notesWbExpanded.clear(); }
    activeThreadRoot = canonRoot;
    activeThreadAnchor = anchorId || focusMsgId || resolved?.latest?.id || canonRoot;
    _topicFilterFallbackTopic = cleanTopicText(opts.fallbackTopic || resolved?.topic || "");
    const hasExplicitTarget = !!(focusMsgId && !opts.defaultBottom);
    const explicitRestore = opts.restoreSnap || (typeof opts.restoreScrollTop === "number" && opts.restoreScrollTop >= 0 ? { atBottom: false, scrollTop: opts.restoreScrollTop } : null);
    const savedTopic = (!hasExplicitTarget && !explicitRestore && !opts.ignoreSavedPos) ? getSavedTopicScrollPos(canonRoot, _topicFilterFallbackTopic) : null;
    const restoreTarget = explicitRestore || (savedTopic?.snap && !savedTopic.snap.atBottom ? savedTopic.snap : null);
    _topicHiddenHead = hasExplicitTarget ? 0 : restoreTarget ? _restoreHead(restoreTarget, savedTopic?.hiddenHead, allKnownEntries(), info) : -1;
    _tsbUiSig = "";
    if (!opts.skipHash) syncTopicFilterHash(canonRoot);
    else _topicFilterHashSynced = location.hash.includes("topic=");
    if (resolved && typeof markTopicRead === "function") markTopicRead(resolved, null, { entries: allKnownEntries(), threadInfo: info, skipSuperRender: true });
    syncTopicStageUI(info); syncActiveThreadMarks(info, { skipMenu: true }); syncNbActiveCls(canonRoot);
    const deferMenu = !opts.immediate;
    if (view === "collie") {
      flushParkedSuperRows(true);
      if (restoreTarget) renderSuper({ force: true, noEnterAnim: true, deferMenu, restore: restoreTarget });
      else if (hasExplicitTarget) { renderSuper({ force: true, noEnterAnim: true, deferMenu }); if (!focusEntryInTopicStage(focusMsgId)) renderSuper({ force: true, noEnterAnim: true, deferMenu, scrollBottom: true }); }
      else renderSuper({ force: true, noEnterAnim: true, deferMenu, scrollBottom: true });
      const box = $("#super-thread");
      if (!opts.immediate && cls) playTfAnim(box, cls, dur);
      else cancelTfAnim(box);
    } else {
      if (deferMenu) scheduleDeferredThreadsMenuRender();
      else renderCollieThreadsMenu(info);
    }
    if (opts.focusInput && shouldAutoFocusInput()) focusNS($("#super-input"));
  }
  function commitStagedTopic(staged, focusMsgId, anchorFallback, fallbackTopic, opts, prev) {
    if (prev && prev !== staged.topic.root_id) tsLRUSaveActive();
    resetTopicPaging(); tdEntries = [];
    const committed = applyFetchedTopicResult(staged);
    commitTopicFilter(committed?.root_id || staged.topic.root_id, focusMsgId, committed?.latest_id || anchorFallback, { ...opts, _loaded: true, fallbackTopic: fallbackTopic || committed?.topic || "" }, computeReplyThreads(allKnownEntries()), prev);
  }
  function enterTopicFilter(rootId, focusMsgId = "", anchorId = "", opts = {}) {
    if (!rootId) return;
    clearPendingTopicSwitch();
    const prev = activeThreadRoot, seq = ++tdOpenSeq, fallbackTopic = cleanTopicText(opts.fallbackTopic || "");
    const allowSaved = !focusMsgId && !opts.ignoreSavedPos && typeof opts.restoreScrollTop !== "number" && !opts.restoreSnap;
    const savedHint = allowSaved ? getSavedTopicScrollPos(rootId, fallbackTopic) : null;
    const savedAnchorHint = _savedAnchor(savedHint);
    let hydratedFromLRU = false;
    if (!opts._loaded && !opts.forceFetch) {
      const lruRec = tsLRUGet(rootId, fallbackTopic, focusMsgId || savedAnchorHint);
      if (lruRec) {
        if (prev && prev !== lruRec.rootId) tsLRUSaveActive();
        tdEntries = []; applyFetchedTopicResult({ revision: lruRec.revision, topic: { ...lruRec.topic }, entries: lruRec.entries });
        hydratedFromLRU = true;
      }
    }
    const allEntries = allKnownEntries(), info = computeReplyThreads(allEntries);
    const focusRoot = focusMsgId ? (info.allMsgToRoot?.get(focusMsgId) || "") : "";
    const resolved = (focusRoot ? resolveThread(info, focusRoot, focusMsgId) : null) || resolveThread(info, rootId, anchorId || focusMsgId || rootId);
    const canonRoot = resolved?.rootId || rootId, effAnchor = anchorId || focusMsgId || resolved?.latest?.id || canonRoot;
    const effFallback = cleanTopicText(opts.fallbackTopic || resolved?.topic || "");
    const savedAnchorId = _savedAnchor(savedHint || (allowSaved ? getSavedTopicScrollPos(canonRoot, effFallback) : null));
    const fetchKey = [focusMsgId, savedAnchorId, effAnchor, canonRoot, rootId].find((x) => /^e\d+$/.test(x || "")) || "";
    const targetCheckId = focusMsgId || savedAnchorId;
    const needFocusFetch = !!(targetCheckId && /^e\d+$/.test(targetCheckId) && !info.byId?.has(targetCheckId) && !opts._loaded && (sup.earlier || !resolved));
    const needColdFetch = !opts._loaded && !hydratedFromLRU && !!(fetchKey || effFallback) && (needFocusFetch || hasTopicSliceMissing(resolved, targetCheckId));

    // Atomic cold/partial switch: keep activeThreadRoot and current screen untouched until slice arrives.
    if (needColdFetch && view === "collie" && !opts.immediate) {
      const triedKey = `${canonRoot}|${fetchKey || effFallback}`;
      if (opts.forceFetch || !tdRootFetchTried.has(triedKey)) {
        tdRootFetchTried.add(triedKey);
        const stillCur = armPendingTopicSwitch(seq, canonRoot, effFallback, prev);
        const fo = { ...(opts.defaultBottom !== false && !focusMsgId && !savedAnchorId ? { tail: true } : {}), stageOnly: true };
        const req = fetchKey ? fetchThreadTopic("entry", fetchKey, stillCur, "", fo) : fetchThreadTopic("topic", effFallback, stillCur, "", fo);
        req.then((staged) => {
          if (!stillCur()) return;
          clearPendingTopicSwitch(staged?.topic?.root_id || resolved?.list?.length ? null : { resync: true });
          if (staged?.topic?.root_id) commitStagedTopic(staged, focusMsgId, effAnchor, effFallback, opts, prev);
          else if (resolved?.list?.length) { if (prev && prev !== canonRoot) tsLRUSaveActive(); resetTopicPaging(); commitTopicFilter(canonRoot, focusMsgId, effAnchor, { ...opts, _loaded: true }, computeReplyThreads(allKnownEntries()), prev); }
        }).catch((err) => {
          if (!stillCur()) return;
          clearPendingTopicSwitch({ resync: true }); tdRootFetchTried.delete(triedKey);
          if (err?.status === 404 && effFallback && fetchKey) openTopicByTitle(effFallback, { fromSearch: !!opts.fromSearch, skipHash: !!opts.skipHash, ...(fetchKey === savedAnchorId ? { ignoreSavedPos: true } : {}) });
          else if (err?.message) toast?.(err.message, "attn", err?.toastOpts || null);
        });
        return;
      }
    }

    if (!opts._loaded && !hydratedFromLRU) { if (prev && prev !== canonRoot) tsLRUSaveActive(); resetTopicPaging(); }
    else { tdLoadingRoot = false; tdPageBusy = tdPageError = tdPageNoProgress = ""; }
    commitTopicFilter(canonRoot, focusMsgId, effAnchor, opts, info, prev);
    if (opts.immediate && needColdFetch) ensureTopicSliceLoaded(canonRoot, focusMsgId, effAnchor, seq, opts, info);
  }
  function exitTopicFilter(opts = {}) {
    clearPendingTopicSwitch();
    if (!activeThreadRoot) return;
    const sc = view === "collie" ? viewScroller("collie") : null;
    if (sc && sc.clientHeight > 0 && !opts.skipSaveTopicPos) saveViewScrollPos(sc);
    tsLRUSaveActive();
    tdOpenSeq++;
    clearStageTransient();
    if (typeof cancelSuperRichLayoutSync === "function") cancelSuperRichLayoutSync();
    _resetTopicScroll(true);
    flashEntry = { id: "", until: 0, soft: false, sourceId: "" };
    activeThreadRoot = null; activeThreadAnchor = _topicFilterFallbackTopic = "";
    resetTopicPaging(); tdEntries = []; tdRootFetchTried.clear();
    _topicInfoCache = _topicRenderKeyCache = null; _tsbUiSig = "";
    if (!opts.skipHash) syncTopicFilterHash("");
    syncTopicStageUI();
    const savedMain = _topicFilterSavedMainPos;
    if (!opts.keepSavedMainPos) _topicFilterSavedMainPos = null;
    syncActiveThreadMarks(computeReplyThreads(allKnownEntries()), { skipMenu: true });
    syncNbActiveCls("");
    const deferMenu = !opts.immediate;
    if (opts.rerender !== false && view === "collie") {
      flushParkedSuperRows(true);
      if (opts.skipRestoreMain) {
        renderSuper({ force: true, noEnterAnim: true, deferMenu });
      } else {
        renderSuper({ force: true, noEnterAnim: true, deferMenu, ...(savedMain && !savedMain.atBottom ? { restore: savedMain } : { scrollBottom: true }) });
      }
      const box = $("#super-thread");
      if (!opts.immediate) playTfAnim(box, "is-tf-exit", 180);
      else cancelTfAnim(box);
    } else {
      cancelTfAnim($("#super-thread"));
      if (deferMenu) scheduleDeferredThreadsMenuRender();
      else renderCollieThreadsMenu();
    }
  }
  function openThreadDrawer(rootId, focusMsgId = "", anchorId = "", opts = {}) { return enterTopicFilter(rootId, focusMsgId, anchorId, opts); }
  function closeThreadDrawer(opts = {}) { return exitTopicFilter(opts); }
  async function openTopicByTitle(rawTopic, opts = {}) {
    const topic = topicDisp(rawTopic);
    if (!topic) return;
    clearPendingTopicSwitch();
    const savedRec = !opts.ignoreSavedPos ? getSavedTopicScrollPos("", topic) : null, savedAnchorId = _savedAnchor(savedRec);
    const lruRec = tsLRUGet("", topic, savedAnchorId);
    if (lruRec) {
      if (superSearchOpen) closeSuperSearchFn?.(false);
      if (!isWideNotesViewport()) DrawerShell.clearNotesOverlay({ sync: true });
      enterTopicFilter(lruRec.rootId, "", lruRec.topic.latest_id || lruRec.rootId, { defaultBottom: true, fallbackTopic: topic, skipHash: !!opts.skipHash });
      return;
    }
    const seq = ++tdOpenSeq, prev = activeThreadRoot, stillCur = armPendingTopicSwitch(seq, "", topic, prev);
    try {
      let staged = null;
      if (savedAnchorId) {
        try { staged = await fetchThreadTopic("entry", savedAnchorId, stillCur, "", { stageOnly: true }); }
        catch (err) { if (!stillCur()) return; if (err?.status !== 404) throw err; if (savedRec?.rootId) _topicScrollPos.delete(savedRec.rootId); }
      }
      if (!staged) staged = await fetchThreadTopic("topic", topic, stillCur, "", { tail: true, stageOnly: true });
      if (!stillCur()) return;
      if (!staged?.topic?.root_id) { clearPendingTopicSwitch({ resync: true }); return; }
      clearPendingTopicSwitch();
      if (superSearchOpen) closeSuperSearchFn?.(false);
      if (!isWideNotesViewport()) DrawerShell.clearNotesOverlay({ sync: true });
      commitStagedTopic(staged, "", staged.topic.latest_id, topic, { defaultBottom: true, skipHash: !!opts.skipHash }, prev);
    } catch (err) {
      if (!stillCur()) return;
      clearPendingTopicSwitch({ resync: true });
      if (superSearchOpen) closeSuperSearchFn?.(false);
      const nf = err?.status === 404;
      toast(nf ? tx(opts.fromSearch ? "search.topicNotFound" : "notes.pinnedTopicNotFound", "", { topic }) : err.message, "attn", nf ? null : (err?.toastOpts || null));
    }
  }
  function openTopicFromSearch(item) {
    if (!item) return;
    const topic = cleanTopicText(item.topic || item.title || ""), rootId = String(item.rootId || "").trim(), eid = String(item.entryId || "").trim();
    const extra = { ...(topic ? { fallbackTopic: topic } : {}), fromSearch: true };
    if (item.local && rootId) { const fid = String(item.focusId || item.latestId || rootId).trim(); enterTopicFilter(rootId, fid, String(item.latestId || fid || rootId).trim(), extra); }
    else if (/^e\d+$/.test(eid)) enterTopicFilter(eid, eid, eid, extra);
    else if (topic) openTopicByTitle(topic, { fromSearch: true });
  }

  // ── Topic Pin / Unpin ──
  const _topicPinChainByKey = new Map();
  async function toggleTopicPin(pinKey, rootId = "", topic = "", title = "") {
    const cleanTopic = topicDisp(topic), canonKey = normalizePinnedTopicKey(cleanTopic);
    if (!cleanTopic || !canonKey) return;
    const cleanRootId = String(rootId || "").trim();
    const fakeTh = { rootId: cleanRootId, topic: cleanTopic, topicKey: normalizeTopicKey(cleanTopic), _pinKey: String(pinKey || "").trim() || canonKey };
    const cands = topicCandidatePinKeys(fakeTh), nextPinned = !isTopicRowPinned(fakeTh), opSeq = ++_topicPinSeq;
    for (const [lk, lv] of [...pinnedTopicsLocal.entries()]) if (lk === canonKey || cands.some((ck) => lv.keys.includes(ck))) pinnedTopicsLocal.delete(lk);
    const keys = cands.length ? cands : [canonKey], fallbackRec = { key: canonKey, root_id: cleanRootId, topic: cleanTopic };
    pinnedTopicsLocal.set(canonKey, { canonKey, pinned: nextPinned, seq: opSeq, inflight: true, keys, rootId: cleanRootId, topic: cleanTopic });
    const refresh = () => { syncPinnedTopicsFallbackFromState(); _refreshPinsUI(); };
    const dropLoc = () => { if (pinnedTopicsLocal.get(canonKey)?.seq === opSeq) pinnedTopicsLocal.delete(canonKey); };
    const settleLatest = () => { const ok = opSeq >= (_topicPinSettledSeq.get(canonKey) || 0); if (ok) _topicPinSettledSeq.set(canonKey, opSeq); return ok; };
    refresh();
    toast?.(tx(nextPinned ? "notes.topicPinnedToast" : "notes.topicUnpinnedToast", "", { title: cleanTopicText(title) || cleanTopic }));
    const nextChain = (_topicPinChainByKey.get(canonKey) || Promise.resolve()).catch(() => {}).then(async () => {
      if (pinnedTopicsLocal.get(canonKey)?.seq !== opSeq) return;
      try {
        const res = await api("/api/super/topics/pin", { body: { ...fallbackRec, pinned: nextPinned } }), isLatest = settleLatest();
        if (Array.isArray(res?.pinned_topics)) {
          serverHasPinnedTopics = true; markPinnedTopicsMigrated();
          if (opSeq >= _topicPinAppliedSeq) { _topicPinAppliedSeq = opSeq; sup.pinned_topics = res.pinned_topics.slice(); }
          else if (isLatest) applySingleTopicPinToServerList(keys, cleanTopic, nextPinned);
        } else if (isLatest) {
          (serverHasPinnedTopics ? applySingleTopicPinToServerList : applySingleTopicPinToCommittedFallback)(keys, serverHasPinnedTopics ? cleanTopic : fallbackRec, nextPinned);
        }
        dropLoc(); refresh();
      } catch (err) {
        dropLoc();
        if (err && [404, 405, 501].includes(err.status)) {
          if (settleLatest()) applySingleTopicPinToCommittedFallback(keys, fallbackRec, nextPinned);
          syncPinnedTopicsFallbackFromState(); syncTopicStageUI(); return;
        }
        refresh();
        if (err?.message) toast?.(err.message, "attn", err?.toastOpts || null);
      }
    });
    _topicPinChainByKey.set(canonKey, nextChain);
    try { await nextChain; } finally { if (_topicPinChainByKey.get(canonKey) === nextChain) _topicPinChainByKey.delete(canonKey); }
  }
  var _topicPinOrderChain = Promise.resolve();
  const _refreshPinsUI = () => { invalidateCollieThreadsMenu({ keepDomSig: true }); renderCollieThreadsMenu(); syncTopicStageUI(); };
  async function reorderPinnedTopics(orderedTopics) {
    const clean = Array.isArray(orderedTopics) ? orderedTopics.map((t) => topicDisp(t)).filter(Boolean) : [];
    if (clean.length < 2) return;
    const opSeq = ++_topicPinSeq, fullOrder = typeof applyPinnedTopicsOrderLocal === "function" ? applyPinnedTopicsOrderLocal(clean) : clean;
    _refreshPinsUI();
    if (globalThis.__collieDemo) return;
    const run = _topicPinOrderChain.catch(() => {}).then(async () => {
      try {
        const res = await api("/api/super/topics/pin", { body: { order: fullOrder || clean } });
        if (Array.isArray(res?.pinned_topics) && opSeq >= _topicPinAppliedSeq) {
          serverHasPinnedTopics = true; markPinnedTopicsMigrated();
          _topicPinAppliedSeq = opSeq; sup.pinned_topics = res.pinned_topics.slice();
          syncPinnedTopicsFallbackFromState(); _refreshPinsUI();
        }
      } catch (err) {
        if (err && [400, 404, 405, 501].includes(err.status)) return;
        if (err?.message) toast?.(err.message, "attn", err?.toastOpts || null);
      }
    });
    await (_topicPinOrderChain = run);
  }

  async function toggleTopicClosed(rawTopic, wantClosed) {
    const topic = cleanTopicText(rawTopic || ""), closed = !!wantClosed;
    if (!topic || topicCloseBusy || globalThis.__collieDemo) return false;
    topicCloseBusy = true; syncTopicStageUI();
    try {
      await api("/api/super/topics/close", { body: { topic, closed } });
      const tk = normalizeTopicKey(topic);
      for (const arr of [sup?.topics, sup?.threads]) if (Array.isArray(arr)) for (let i = 0; i < arr.length; i++) if (arr[i] && normalizeTopicKey(arr[i].topic) === tk) arr[i] = { ...arr[i], closed };
      if (_threadTopicDetail?.topic && normalizeTopicKey(_threadTopicDetail.topic.topic) === tk) _threadTopicDetail = { ..._threadTopicDetail, topic: { ..._threadTopicDetail.topic, closed } };
      tsLRUDel("", topic);
      _topicInfoCache = _topicRenderKeyCache = null; _refreshPinsUI();
      toast?.(tx(closed ? "topic.closedToast" : "topic.reopenedToast", "", { topic }));
      if (typeof loadSuper === "function") loadSuper().catch?.(() => {});
      return true;
    } catch (err) {
      toast?.(err?.status === 409 && err?.code === "active_work" ? tx("topic.closeBlockedToast") : (err?.message || tx("topic.closeFailedToast")), "attn", err?.toastOpts || null);
      return false;
    } finally { topicCloseBusy = false; syncTopicStageUI(); }
  }

  function cleanTopicSpacesJS(raw) { return String(raw || "").replace(/[\r\n\t]+/g, " ").replace(/[\u0000-\u001F\u007F-\u009F]/g, "").replace(/\s+/g, " ").trim(); }
  function findExistingTopicCollision(cand, fromTopic = "") {
    const key = normalizeTopicKey(cand);
    if (!key) return "";
    const from = String(fromTopic || ""), fk = normalizeTopicKey(from), seen = [];
    for (const g of [...(sup?.topics || []), ...(sup?.threads || [])]) {
      const tp = cleanTopicText(g?.topic || "");
      if (tp && (!from || tp !== from) && normalizeTopicKey(tp) === key) seen.push(tp);
    }
    for (const pin of (sup?.pinned_topics || [])) {
      const tp = topicDisp(pin);
      if (tp && (!fk || normalizeTopicKey(tp) !== fk) && normalizeTopicKey(tp) === key) seen.push(tp);
    }
    return seen.find((l) => l === cand) || seen[0] || "";
  }
  function validateTopicRenameValue(raw, fromTopic = "") {
    const cleaned = cleanTopicSpacesJS(raw);
    if (!cleaned) return { ok: false, noop: false, value: "", count: 0, reason: "empty", message: tx("topic.errEmpty") };
    if (fromTopic && (String(raw || "").trim() === fromTopic || cleaned === fromTopic)) return { ok: true, noop: true, value: fromTopic, count: Array.from(fromTopic).length, reason: "", message: "" };
    const count = Array.from(cleaned).length;
    if (count > TOPIC_RENAME_MAX_RUNES) return { ok: false, noop: false, value: cleaned, count, reason: "too_long", message: tx("topic.errTooLong", "", { max: TOPIC_RENAME_MAX_RUNES, n: count }) };
    return { ok: true, noop: false, value: cleaned, count, reason: "", message: "", localConflict: findExistingTopicCollision(cleaned, fromTopic) };
  }
  function canRenameThreadObj(th) { return !globalThis.__collieDemo && !!th && (!!cleanTopicText(th.topic || "") || /^e\d+$/.test(th.rootId || "") || !!th.list?.some?.((m) => /^e\d+$/.test(m?.id || ""))); }
  function isTopicRenameOrMergeActive() {
    if (topicMergePending || tsbRenameState || nbRenameState || isTsbMoreOpen() || isTcCtxOpen()) return true;
    try { return !!document.querySelectorAll?.('[popover="auto"]:popover-open')?.length; } catch { return false; }
  }
  function hideTopicMergeBar(surface = "all") { if (surface === "all" || topicMergePending?.surface === surface) { topicMergeHintEl?.remove?.(); topicMergeHintEl = topicMergePending = null; } }
  function mkTopicEl(tag, cls, txt, attrs) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (txt) n.textContent = txt;
    if (attrs) for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
    return n;
  }
  function showTopicMergeBar(surface, ctx, rawInput, data) {
    hideTopicMergeBar("all");
    const to = cleanTopicText(data?.merge_target || data?.to || rawInput || "");
    const el = mkTopicEl("div", surface === "notes" ? "topic-merge-hint is-notes" : "topic-merge-hint", "", { role: "alert", "aria-live": "polite", "data-no-sheet-pull": "" });
    const actsEl = mkTopicEl("span", "tmh-acts");
    const confirmBtn = mkTopicEl("button", "tmh-act is-confirm", tx("topic.mergeConfirm"), { type: "button", "data-merge-confirm": "1" });
    const cancelBtn = mkTopicEl("button", "tmh-act is-cancel", tx("common.cancel"), { type: "button", "data-merge-cancel": "1" });
    actsEl.append(confirmBtn, mkTopicEl("span", "tmh-sep", "·", { "aria-hidden": "true" }), cancelBtn);
    el.append(mkTopicEl("span", "tmh-text", tx("topic.mergeHintInline", "", { target: to })), actsEl);
    confirmBtn.addEventListener("click", (e) => { stopEv(e); if (topicMergePending?.surface === surface) submitTopicRename(surface, topicMergePending.ctx, topicMergePending.data?.merge_target || topicMergePending.to || topicMergePending.rawInput, { allowMerge: true }); });
    cancelBtn.addEventListener("click", (e) => { stopEv(e); (surface === "stage" ? cancelStageTitleRename : cancelNotesTopicRename)({ restoreFocus: false }); });
    const ref = surface === "stage" ? tsbRenameErrEl : nbRenameState?.wrap;
    const host = surface === "stage" ? (ref?.parentNode || $("#v-collie .collie-top") || tsbEl?.parentNode || tsbEl) : (ref?.closest?.(".th-card") || ref?.parentNode || thPopList);
    if (host?.insertBefore) host.insertBefore(el, ref?.parentNode === host ? (ref.nextSibling || null) : (surface === "notes" ? host.firstChild || null : null));
    else host?.appendChild?.(el);
    topicMergeHintEl = el;
    topicMergePending = { surface, ctx, rawInput, to, data, el, confirmBtn, cancelBtn };
  }
  function dismissTopicMergeBar(opts = {}) {
    const prev = topicMergePending;
    hideTopicMergeBar("all");
    if (!opts.restoreFocus || !prev) return;
    if (prev.surface === "stage") focusNS(tsbRenameState && tsbTitleInput ? tsbTitleInput : (tcTrackEl?.querySelector?.(".tc-seg-item.is-selected") || tsbMoreBtn || tcMainBtn));
    else if (prev.surface === "notes") focusNS(nbRenameState?.input);
  }
  function applyOptimisticTopicRenameLocal(ctx, nextTopic, res) {
    const from = String(ctx.fromTopic || ""), to = cleanTopicText(res?.to || nextTopic || "");
    if (!to) return;
    const eSet = new Set(ctx.entryIDs || []), wSet = new Set(ctx.workers || []);
    for (const [arr, key, set] of [[sup?.entries, "id", eSet], [sup?.workers, "name", wSet]]) {
      if (Array.isArray(arr)) for (let i = 0; i < arr.length; i++) if (arr[i] && (from ? (arr[i].topic || "") === from : set.has(arr[i][key] || ""))) arr[i] = { ...arr[i], topic: to };
    }
    for (const arr of [sup?.topics, sup?.threads]) {
      if (Array.isArray(arr)) for (let i = 0; i < arr.length; i++) {
        const t = arr[i];
        if (t && (from ? t.topic === from : (t.root_id === ctx.rootId || t.entry_ids?.some?.((id) => eSet.has(id))))) arr[i] = { ...t, topic: to, title: to, full_title: to };
      }
    }
    if (from && Array.isArray(sup?.pinned_topics)) {
      const seen = new Set(), nextPins = [], fk = normalizeTopicKey(from);
      for (const p of sup.pinned_topics) {
        const d = topicDisp(p), mapped = d && normalizeTopicKey(d) === fk ? to : d, k = normalizeTopicKey(mapped);
        if (k && !seen.has(k)) { seen.add(k); nextPins.push(mapped); }
      }
      sup.pinned_topics = nextPins;
      if (typeof syncPinnedTopicsFallbackFromState === "function") syncPinnedTopicsFallbackFromState();
    }
    if (typeof stickyRenderedQuotes !== "undefined") stickyRenderedQuotes.clear();
    if (typeof invalidateEntryCaches === "function") invalidateEntryCaches();
    tsLRUDel(ctx.rootId || "", from);
    tsLRUDel("", to);
    const fromKey = normalizeTopicKey(from), toKey = normalizeTopicKey(to);
    if (toKey && _topicScrollPos.size) {
      for (const rec of _topicScrollPos.values()) {
        if ((ctx.rootId && rec.rootId === ctx.rootId) || (fromKey && rec.topicKey === fromKey)) rec.topicKey = toKey;
      }
    }
    _topicInfoCache = _topicRenderKeyCache = null; _tsbUiSig = "";
    if (typeof syncReplyDraftTopic === "function") syncReplyDraftTopic(sup);
    invalidateCollieThreadsMenu();
  }
  function updateStageRenameFeedback(v, serverErr = "", opts = {}) {
    if (!tsbRenameErrEl || !tsbRenameState) return;
    const errMsg = serverErr || (!v.ok && (v.reason !== "empty" || opts.showEmptyErr) ? v.message : "");
    tsbRenameErrEl.textContent = errMsg;
    tsbRenameErrEl.hidden = !errMsg;
  }
  function wireTopicRenameInput(input, form, { surface, getCtx, isActive, onInput, onCancel }) {
    let composing = false;
    input.addEventListener("compositionstart", () => { composing = true; });
    input.addEventListener("compositionend", () => { composing = false; });
    input.addEventListener("input", () => { if (!isActive()) return; if (topicMergePending?.surface === surface) hideTopicMergeBar(surface); onInput?.(); });
    input.addEventListener("keydown", (ev) => {
      const ime = composing || ev.isComposing || ev.keyCode === 229;
      if (ev.key === "Enter") { stopEv(ev); if (!ime && isActive()) submitTopicRename(surface, getCtx(), input.value); }
      else if (!ime && ev.key === "Escape") { stopEv(ev); onCancel({ restoreFocus: true }); }
    });
    input.addEventListener("blur", () => setTimeout(() => {
      if (!isActive() || topicRenameBusy || topicMergePending?.surface === surface) return;
      const ae = document.activeElement, ctx = getCtx(), curClean = cleanTopicSpacesJS(input.value);
      if (ae && (form.contains?.(ae) || topicMergeHintEl?.contains?.(ae))) return;
      if (!curClean || (ctx.fromTopic && curClean === ctx.fromTopic)) onCancel();
      else submitTopicRename(surface, ctx, input.value, { fromBlur: true });
    }, 0));
    form.addEventListener("submit", (ev) => { stopEv(ev); if (isActive()) submitTopicRename(surface, getCtx(), input.value); });
  }
  function startStageTitleRename(opts = {}) {
    const th = activeThreadRoot && tsbRenameForm && tsbTitleInput ? resolveActiveTopicThread() : null;
    if (!canRenameThreadObj(th)) return;
    closeTsbMoreMenu();
    if (nbRenameState) cancelNotesTopicRename();
    hideTopicMergeBar("all");
    const fromTopic = cleanTopicText(th.topic || _topicFilterFallbackTopic || ""), val = typeof opts.initialValue === "string" ? opts.initialValue : fromTopic;
    tsbRenameState = { rootId: th.rootId, fromTopic };
    tsbTitleInput.value = val;
    tsbTitleInput.placeholder = tx(fromTopic ? "topic.renamePlaceholder" : "topic.unnamedPlaceholder");
    if (tsbRenameErrEl) { tsbRenameErrEl.textContent = ""; tsbRenameErrEl.hidden = true; }
    syncTopicStageUI();
    focusNS(tsbTitleInput);
    if (val) { try { tsbTitleInput.select?.(); } catch {} }
  }
  function cancelStageTitleRename(opts = {}) {
    const had = !!tsbRenameState;
    tsbRenameState = null;
    if (!opts.keepMergeBar) hideTopicMergeBar("stage");
    if (tsbRenameErrEl) { tsbRenameErrEl.textContent = ""; tsbRenameErrEl.hidden = true; }
    if (!opts.skipSync) syncTopicStageUI();
    if (had && opts.restoreFocus) focusNS(tcTrackEl?.querySelector?.(".tc-seg-item.is-selected") || tsbMoreBtn || tcMainBtn);
  }
  function cancelNotesTopicRename(opts = {}) {
    const st = nbRenameState;
    if (!st) return;
    nbRenameState = null;
    if (!opts.keepMergeBar) hideTopicMergeBar("notes");
    st.form?.remove?.();
    st.wrap?.classList?.remove?.("is-renaming");
    if (st.itemBtn) {
      st.prevTabIndex === null ? st.itemBtn.removeAttribute?.("tabindex") : st.itemBtn.setAttribute?.("tabindex", st.prevTabIndex);
      st.itemBtn.removeAttribute?.("aria-hidden");
    }
    renderCollieThreadsMenu();
    if (opts.restoreFocus && st.rootId && typeof CSS?.escape === "function") {
      const sel = `.th-pop-item[data-th-pick="${CSS.escape(st.rootId)}"]`;
      focusNS(thPopList?.querySelector?.(sel) || (typeof npOtherTopicsListEl !== "undefined" ? npOtherTopicsListEl?.querySelector?.(sel) : null));
    }
  }
  function startNotesTopicRename(btn, opts = {}) {
    const wrap = !globalThis.__collieDemo ? btn?.closest?.(".th-row-wrap") : null;
    if (!wrap) return;
    if (tsbRenameState) cancelStageTitleRename();
    if (nbRenameState) cancelNotesTopicRename();
    hideTopicMergeBar("all");
    const rootId = String(btn.dataset.thRenameRoot || "").trim(), fromTopic = cleanTopicText(btn.dataset.thRenameTopic || ""), val = typeof opts.initialValue === "string" ? opts.initialValue : fromTopic;
    const itemBtn = wrap.querySelector?.(".th-pop-item") || null, prevTabIndex = itemBtn?.getAttribute?.("tabindex") ?? null;
    if (itemBtn) { itemBtn.setAttribute?.("tabindex", "-1"); itemBtn.setAttribute?.("aria-hidden", "true"); }
    const form = mkTopicEl("form", "th-inline-form"), input = mkTopicEl("input", "th-inline-input", "", { "aria-label": tx(fromTopic ? "topic.renameInputAria" : "topic.nameAria") });
    Object.assign(input, { type: "text", maxLength: TOPIC_RENAME_MAX_RUNES, autocomplete: "off", spellcheck: false, enterKeyHint: "done", value: val, placeholder: tx(fromTopic ? "topic.renamePlaceholderShort" : "topic.unnamedPlaceholderShort") });
    form.appendChild(input); wrap.classList.add("is-renaming"); wrap.appendChild(form);
    nbRenameState = { rootId, fromTopic, wrap, form, input, itemBtn, prevTabIndex };
    wireTopicRenameInput(input, form, { surface: "notes", getCtx: () => ({ rootId, fromTopic }), isActive: () => nbRenameState?.input === input, onCancel: cancelNotesTopicRename });
    focusNS(input);
    if (val) { try { input.select?.(); } catch {} }
  }
  async function submitTopicRename(surface, ctx, rawInput, opts = {}) {
    if (topicRenameBusy) return false;
    const fromTopic = cleanTopicText(ctx?.fromTopic || ""), v = validateTopicRenameValue(rawInput, fromTopic), isStage = surface === "stage";
    const fail = (msg, showEmpty = false, toastOpts = null) => isStage ? updateStageRenameFeedback(v, msg, { showEmptyErr: showEmpty }) : (toast?.(msg || v.message, "attn", toastOpts), opts.fromBlur && cancelNotesTopicRename());
    if (v.noop || (opts.fromBlur && v.reason === "empty")) { (isStage ? cancelStageTitleRename : cancelNotesTopicRename)({ restoreFocus: !opts.fromBlur }); return true; }
    if (!v.ok) { fail("", true); return false; }
    topicRenameBusy = true;
    let errTxt = "", anchor = null;
    if (isStage) updateStageRenameFeedback(v);
    if (topicMergePending?.confirmBtn) topicMergePending.confirmBtn.disabled = true;
    try {
      let body, entryIDs = [], workers = [];
      if (fromTopic) body = { from: fromTopic, to: v.value };
      else {
        const rootId = String(ctx?.rootId || "").trim();
        if (!/^e\d+$/.test(rootId)) { fail(errTxt = tx("topic.errNoPersistedEntries")); return false; }
        const curTh = resolveThread(computeReplyThreads(allKnownEntries()), rootId, rootId);
        entryIDs = Array.isArray(curTh?.entryIDs) ? curTh.entryIDs.filter((id) => /^e\d+$/.test(id || "")) : [rootId];
        workers = Object.entries(curTh?.workerLinks || {}).filter(([n, l]) => n && l?.owns).map(([n]) => n);
        body = { thread_root: rootId, to: v.value };
      }
      if (!opts.allowMerge) body.reject_merge = true;
      const openMatch = !!(activeThreadRoot && ((ctx.rootId && activeThreadRoot === ctx.rootId) || (fromTopic && resolveActiveTopicThread()?.topic === fromTopic)));
      const oldRootId = (openMatch ? activeThreadRoot : "") || ctx.rootId || "", seq = tdOpenSeq;
      if (openMatch) pendingTopicRenameAnchor = anchor = { oldRootId, to: v.value, newRootId: "", at: Date.now() };
      const res = await api("/api/super/topics/organize", { body }), to = cleanTopicText(res?.to || v.value), nextRoot = String(res?.root_id || ctx.rootId || "").trim();
      if (anchor && pendingTopicRenameAnchor === anchor) pendingTopicRenameAnchor = { oldRootId, to, newRootId: nextRoot, at: Date.now() };
      hideTopicMergeBar("all");
      isStage ? cancelStageTitleRename({ skipSync: true }) : cancelNotesTopicRename();
      applyOptimisticTopicRenameLocal({ ...ctx, fromTopic, entryIDs, workers }, to, res);
      let coldReload = false;
      if (openMatch && activeThreadRoot && seq === tdOpenSeq) {
        if (nextRoot && nextRoot !== activeThreadRoot) { activeThreadRoot = activeThreadAnchor = nextRoot; syncTopicFilterHash(nextRoot); }
        _topicFilterFallbackTopic = to; resetTopicPaging(); tdRootFetchTried.clear(); _lastMarkedRoot = null;
        coldReload = !resolveThread(computeReplyThreads(allKnownEntries()), activeThreadRoot, activeThreadAnchor);
      }
      renderCollieThreadsMenu(); syncTopicStageUI();
      if (activeThreadRoot && coldReload) reconcileThreadDrawerAfterTopicRevision(activeThreadRoot, to);
      else if (view === "collie") renderSuper({ force: true, noEnterAnim: true });
      if (typeof loadSuper === "function") loadSuper().catch?.(() => {});
      toast?.(tx((opts.allowMerge || res?.merge_target) ? "topic.mergedToast" : !fromTopic ? "topic.namedToast" : "topic.renamedToast", "", { to }));
      return true;
    } catch (err) {
      if (anchor && pendingTopicRenameAnchor === anchor) pendingTopicRenameAnchor = null;
      if (err?.status === 409 && err?.code === "merge_conflict" && err.data) { showTopicMergeBar(surface, { ...ctx, fromTopic }, rawInput, err.data); return false; }
      fail(errTxt = err?.message || tx("topic.renameFailed"), false, err?.toastOpts || null);
      return false;
    } finally {
      topicRenameBusy = false;
      if (topicMergePending?.confirmBtn) topicMergePending.confirmBtn.disabled = false;
      if (isStage && tsbRenameState && tsbTitleInput) updateStageRenameFeedback(validateTopicRenameValue(tsbTitleInput.value, tsbRenameState.fromTopic), errTxt);
    }
  }
  function reconcileThreadDrawerAfterTopicRevision(nextRoot, reloadTopic = "", expectedRev = 0) {
    clearPendingTopicSwitch();
    tdTopicRevisionReload = null;
    clearTopicSliceLRU();
    _tsbUiSig = "";
    if (nextRoot) { activeThreadRoot = activeThreadAnchor = nextRoot; syncTopicFilterHash(nextRoot); }
    if (reloadTopic) _topicFilterFallbackTopic = cleanTopicText(reloadTopic);
    resetTopicPaging(); tdRootFetchTried.clear(); _lastMarkedRoot = null;
    if (!reloadTopic) { syncTopicStageUI(); if (view === "collie") renderSuper({ force: true, noEnterAnim: true }); return; }
    const seq = tdOpenSeq, gen = ++tdTopicRevisionReloadGen, targetRoot = activeThreadRoot;
    tdTopicRevisionReload = { openSeq: seq, gen };
    const cur = () => !!(tdTopicRevisionReload?.openSeq === seq && tdTopicRevisionReload?.gen === gen && seq === tdOpenSeq && activeThreadRoot === targetRoot);
    Promise.resolve().then(() => {
      if (!cur()) return;
      if (expectedRev && (sup?.chat_revision || 0) !== expectedRev) { tdTopicRevisionReload = null; return; }
      fetchThreadTopic("topic", reloadTopic, cur, "", { tail: true }).then((fetched) => {
        if (!cur()) return;
        tdTopicRevisionReload = null;
        if (!fetched) { exitTopicFilter(); return; }
        if (fetched.root_id && fetched.root_id !== activeThreadRoot) { activeThreadRoot = fetched.root_id; activeThreadAnchor = fetched.latest_id || fetched.root_id; syncTopicFilterHash(activeThreadRoot); }
        syncTopicStageUI();
        if (view === "collie") renderSuper({ force: true, noEnterAnim: true });
      }).catch(() => { if (cur()) { tdTopicRevisionReload = null; exitTopicFilter(); } });
    });
  }

  // ── Header Topic Segmented Switcher Event Wiring ──
  const _tcClearDrop = () => { tsbEl?.removeAttribute?.("data-drop"); for (const p of ["--drop-x", "--drop-y", "--drop-h"]) tsbEl?.style?.removeProperty?.(p); };
  const _tcPinSlots = () => !tcTrackEl ? [] : [...(tcTrackEl.children || [])].filter((ch) => {
    const ok = ch?.classList?.contains?.("tc-pin-item") && !ch.classList.contains("is-temp");
    const r = ok && ch.dataset?.tcTopic ? ch.getBoundingClientRect?.() : null;
    return !!(r && r.width > 0 && r.height > 0);
  });
  const _tcFlip = (els, before) => {
    if (typeof gmLive === "function" && !gmLive()) return;
    for (const el of els) {
      const p = before.get(el), n = el?.getBoundingClientRect?.(), dx = p && n ? p.left - n.left : 0;
      if (Math.abs(dx) >= 1 && typeof el.animate === "function") try { el.animate([{ translate: `${dx.toFixed(1)}px 0` }, { translate: "0 0" }], { duration: 180, easing: "cubic-bezier(0.22, 1, 0.36, 1)" }); } catch {}
    }
  };
  const _tcEndDrag = (commit) => {
    const d = _tcDrag;
    if (!d) return;
    _tcDrag = null;
    const { item, started, pointerId, slots, origIdx, targetIdx } = d;
    if (!started) return;
    _tcNoClick = performance.now() + 260;
    try { if (item.hasPointerCapture?.(pointerId)) item.releasePointerCapture?.(pointerId); } catch {}
    document.documentElement?.classList?.remove?.("tc-dragging");
    _tcClearDrop();
    const before = new Map();
    for (const s of slots) { try { s.getAnimations?.().forEach?.((a) => a.finish?.()); } catch {} const r = s.getBoundingClientRect?.(); if (r) before.set(s, r); }
    item.classList?.remove?.("is-dragging");
    item.style?.removeProperty?.("translate");
    if (commit && targetIdx !== origIdx && targetIdx !== origIdx + 1) {
      const next = slots.slice(), [moved] = next.splice(origIdx, 1), ins = targetIdx > origIdx ? targetIdx - 1 : targetIdx;
      next.splice(ins, 0, moved);
      const tempTail = [...(tcTrackEl.children || [])].find((c) => c?.classList?.contains?.("tc-pin-item") && c.classList.contains("is-temp")) || null;
      _nbPlace(tcTrackEl, moved, next[ins + 1] || tempTail || null);
      const order = next.map((el) => topicDisp(el.dataset?.tcTopic || "")).filter(Boolean);
      _tcFlip(next, before);
      if (order.length >= 2) reorderPinnedTopics(order);
    } else _tcFlip([item], before);
  };
  let _tcCtxRightDown = false, _tcCtxPending = null;
  tcTrackEl?.addEventListener?.("scroll", _syncTcTrackFade, { passive: true });
  window.addEventListener?.("resize", _syncTcTrackFade, { passive: true });
  tsbMobBackBtn?.addEventListener("click", (e) => { e.preventDefault(); exitTopicFilter(); });
  tsbEl?.addEventListener("click", (e) => {
    if (_tcNoClick && performance.now() < _tcNoClick) { stopEv(e); return; }
    const mainHit = e.target?.closest?.(".tc-main-item");
    if (mainHit) {
      stopEv(e); closeTcCtxMenu();
      if (activeThreadRoot) exitTopicFilter();
      return;
    }
    const pinBtn = e.target?.closest?.(".tc-pin-item");
    if (!pinBtn) return;
    stopEv(e); closeTcCtxMenu();
    if (pinBtn.classList?.contains?.("is-selected")) return;
    const rootId = String(pinBtn.dataset?.tcRoot || "").trim(), topic = topicDisp(pinBtn.dataset?.tcTopic || ""), latestId = String(pinBtn.dataset?.tcLatest || "").trim();
    if (rootId) enterTopicFilter(rootId, "", latestId || rootId, { defaultBottom: true, ...(topic ? { fallbackTopic: topic } : {}) });
    else if (topic) openTopicByTitle(topic, { fromSearch: false });
  });
  tsbEl?.addEventListener("pointerdown", (e) => {
    if (e.button === 2) { _tcCtxRightDown = true; return; }
    if (e.button !== 0 || (e.pointerType && e.pointerType !== "mouse") || _tcDrag || tsbRenameState || e.target?.closest?.(".tsb-rename-form")) return;
    const item = e.target?.closest?.(".tc-pin-item");
    if (!item || item.classList?.contains?.("is-temp")) return;
    const slots = _tcPinSlots(), origIdx = slots.indexOf(item);
    if (slots.length >= 2 && origIdx >= 0) _tcDrag = { pointerId: e.pointerId, item, startX: e.clientX, startY: e.clientY, started: false, slots, rects: slots.map((el) => el.getBoundingClientRect()), origIdx, targetIdx: origIdx };
  });
  document.addEventListener("pointermove", (e) => {
    const d = _tcDrag;
    if (!d || e.pointerId !== d.pointerId) return;
    const dx = e.clientX - d.startX;
    if (!d.started) {
      if (Math.hypot(dx, e.clientY - d.startY) < 6) return;
      d.started = true; _stopTcThumbGlide(); _stopTcItemAnims(); closeTcCtxMenu(); closeTsbMoreMenu();
      try { d.item.setPointerCapture?.(d.pointerId); } catch {}
      document.documentElement?.classList?.add?.("tc-dragging");
      d.item.classList?.add?.("is-dragging");
    }
    e.preventDefault();
    d.item.style.translate = `${Math.round(dx)}px 0`;
    const rects = d.rects, n = rects.length, di = rects.findIndex((r) => e.clientX < r.left + r.width / 2), dropIdx = di < 0 ? n : di;
    d.targetIdx = dropIdx;
    if (dropIdx === d.origIdx || dropIdx === d.origIdx + 1) { _tcClearDrop(); return; }
    const gx = dropIdx === 0 ? rects[0].left - 5 : dropIdx === n ? rects[n - 1].right + 5 : (rects[dropIdx - 1].right + rects[dropIdx].left) / 2, refR = rects[Math.min(dropIdx, n - 1)];
    tsbEl?.setAttribute?.("data-drop", "1");
    tsbEl?.style?.setProperty?.("--drop-x", `${Math.round(gx)}px`);
    tsbEl?.style?.setProperty?.("--drop-y", `${Math.round(refR.top + 3)}px`);
    tsbEl?.style?.setProperty?.("--drop-h", `${Math.max(18, Math.round(refR.height - 6))}px`);
  });
  document.addEventListener("pointerup", (e) => {
    if (_tcDrag && e.pointerId === _tcDrag.pointerId) { _tcEndDrag(true); return; }
    if (e.button !== 2 && !_tcCtxRightDown) return;
    _tcCtxRightDown = false;
    const pend = _tcCtxPending; _tcCtxPending = null;
    if (pend) openTcCtxMenu(pend.pos, pend.target);
  });
  document.addEventListener("pointercancel", (e) => { if (_tcDrag?.pointerId === e.pointerId) _tcEndDrag(false); });
  tsbEl?.addEventListener("lostpointercapture", (e) => { if (_tcDrag?.started && _tcDrag.pointerId === e.pointerId) _tcEndDrag(false); });
  if (typeof addEventListener === "function") addEventListener("blur", () => _tcEndDrag(false));
  tsbEl?.addEventListener("contextmenu", (e) => {
    if (typeof matchMedia === "function" && matchMedia("(hover: none) and (pointer: coarse)").matches) return;
    if (e.target?.closest?.(".tc-main-item")) return;
    const pinBtn = e.target?.closest?.(".tc-pin-item");
    if (!pinBtn) return;
    const topic = topicDisp(pinBtn.dataset?.tcTopic || ""), rootId = String(pinBtn.dataset?.tcRoot || "").trim();
    if (!topic) return;
    const target = { rootId, latestId: String(pinBtn.dataset?.tcLatest || "").trim(), topic, title: pinBtn.title || topic, pinned: isTopicRowPinned({ rootId, topic, topicKey: normalizeTopicKey(topic) }), canRename: !!(rootId || topic), opener: pinBtn };
    stopEv(e);
    const pos = { clientX: e.clientX, clientY: e.clientY };
    if (_tcCtxRightDown) _tcCtxPending = { pos, target }; else openTcCtxMenu(pos, target);
  });
  tcCtxPinBtn?.addEventListener("click", (e) => { stopEv(e); const t = _tcCtxTarget; closeTcCtxMenu(); if (t?.topic) toggleTopicPin(normalizePinnedTopicKey(t.topic), t.rootId, t.topic, t.title); });
  tcCtxRenameBtn?.addEventListener("click", (e) => {
    stopEv(e);
    const t = _tcCtxTarget; closeTcCtxMenu();
    if (!t || globalThis.__collieDemo) return;
    if (t.rootId && t.rootId === activeThreadRoot) startStageTitleRename();
    else if (t.rootId) { enterTopicFilter(t.rootId, "", t.latestId || t.rootId, { immediate: true, defaultBottom: true, ...(t.topic ? { fallbackTopic: t.topic } : {}) }); startStageTitleRename(); }
    else if (t.topic) openTopicByTitle(t.topic, { fromSearch: false }).then?.(() => activeThreadRoot && startStageTitleRename());
  });
  tcCtxMenu?.addEventListener("toggle", (e) => { if (e.newState !== "open") _tcResetCtx(); });
  if (tsbTitleInput && tsbRenameForm) wireTopicRenameInput(tsbTitleInput, tsbRenameForm, {
    surface: "stage", getCtx: () => tsbRenameState, isActive: () => !!tsbRenameState,
    onInput: () => updateStageRenameFeedback(validateTopicRenameValue(tsbTitleInput.value, tsbRenameState.fromTopic)),
    onCancel: cancelStageTitleRename,
  });
  const _wireMenuKeyNav = (listEl) => {
    if (!listEl || _tsbHasNativeFocusGroup) return;
    listEl.setAttribute("role", "menu");
    for (const btn of listEl.querySelectorAll(".tsb-more-item")) btn.setAttribute("role", "menuitem");
    listEl.addEventListener("keydown", (e) => {
      if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) return;
      const items = [...listEl.querySelectorAll(".tsb-more-item:not([hidden]):not(:disabled)")];
      if (!items.length) return;
      e.preventDefault();
      const idx = items.indexOf(document.activeElement);
      focusNS(items[e.key === "Home" ? 0 : e.key === "End" ? items.length - 1 : (idx + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]);
    });
  };
  _wireMenuKeyNav(tsbMoreList);
  _wireMenuKeyNav(tcCtxList);
  _wireMenuKeyNav(msgMoreMenu);
  msgMoreMenu?.addEventListener("toggle", (e) => (e.newState === "open" ? positionMsgMoreMenu() : closeMsgMoreMenu()));
  msgMoreMenu?.addEventListener("click", (e) => {
    const btn = e.target?.closest?.(".msg-more-item[data-msg-more-act]");
    if (!btn) return;
    stopEv(e);
    const act = btn.dataset.msgMoreAct, id = _msgMoreSt?.id || "";
    closeMsgMoreMenu();
    if (id) (act === "share" ? openShareCardForEntry : confirmChatDelete)(id);
  });
  document.addEventListener("pointerdown", (e) => {
    if (!isMsgMoreOpen() || msgMoreMenu?.contains?.(e.target)) return;
    if (_msgMoreSt?.btn?.contains?.(e.target)) _msgMoreSkip = [_msgMoreSt.btn, Date.now() + 400];
    closeMsgMoreMenu();
  }, true);
  window.addEventListener?.("collie:lang", () => { if (isMsgMoreOpen() && _msgMoreSt) _fillMsgMore(_msgMoreSt.id, _msgMoreSt.isMine) ? positionMsgMoreMenu() : closeMsgMoreMenu(); });
  for (const t of [window, window.visualViewport]) t?.addEventListener?.("resize", positionMsgMoreMenu, { passive: true });
  window.addEventListener?.("scroll", (e) => { if (isMsgMoreOpen() && !msgMoreMenu?.contains?.(e.target)) closeMsgMoreMenu(); }, { capture: true, passive: true });
  window.addEventListener?.("hashchange", () => { if (isMsgMoreOpen()) closeMsgMoreMenu(); });
  tsbMoreBtn?.addEventListener("click", (e) => { stopEv(e); isTsbMoreOpen() ? closeTsbMoreMenu() : openTsbMoreMenu({ focusFirst: e.detail === 0 }); });
  tsbMoreBtn?.addEventListener("keydown", (e) => { if (e.key === "ArrowDown") { e.preventDefault(); openTsbMoreMenu({ focusFirst: true }); } });
  tsbMoreMenu?.addEventListener("toggle", (e) => {
    const open = e.newState === "open";
    tsbMoreBtn?.setAttribute?.("aria-expanded", open ? "true" : "false");
    if (open) { if (tsbMoreBtn && !_tsbSupportsAnchorCSS()) anchorPopover?.(tsbMoreMenu, tsbMoreBtn, { align: "right", gap: 6 }); }
    else clearPopoverAnchorStyles?.(tsbMoreMenu);
  });
  tsbMoreMenu?.addEventListener("click", (e) => {
    const btn = e.target?.closest?.(".tsb-more-item[data-tsb-act]");
    if (!btn || btn.disabled) return;
    stopEv(e);
    const act = btn.dataset.tsbAct, meta = getActiveTopicStageMeta();
    closeTsbMoreMenu();
    if (!meta) return;
    if (act === "pin" && meta.rawTopic) toggleTopicPin(normalizePinnedTopicKey(meta.rawTopic), activeThreadRoot, meta.rawTopic, meta.title);
    else if (act === "rename") startStageTitleRename();
    else if (act === "close" && meta.rawTopic) toggleTopicClosed(meta.rawTopic, !meta.isClosed);
  });
  document.addEventListener("pointerdown", (e) => {
    if (topicMergePending && topicMergeHintEl && !topicMergeHintEl.contains?.(e.target)) {
      const surf = topicMergePending.surface;
      if (!(surf === "stage" ? tsbRenameForm : nbRenameState?.form)?.contains?.(e.target)) (surf === "notes" ? cancelNotesTopicRename : cancelStageTitleRename)();
    }
    if (isTsbMoreOpen() && !tsbMoreMenu?.contains?.(e.target) && !tsbMoreBtn?.contains?.(e.target)) closeTsbMoreMenu();
    if (isTcCtxOpen() && !tcCtxMenu?.contains?.(e.target)) closeTcCtxMenu();
  });
  $("#super-thread")?.addEventListener("click", (e) => {
    const dir = activeThreadRoot ? e.target?.closest?.("[data-topic-page]")?.dataset?.topicPage : "";
    if (dir === "before" || dir === "after") { stopEv(e); loadThreadPage(dir, { auto: false }); }
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.isComposing || ev.keyCode === 229) return;
    if (ev.key === "ArrowDown") { const b = ev.target?.closest?.(".msg-more-btn[data-msg-more]"); if (b) { ev.preventDefault(); openMsgMoreMenu(b, { focusFirst: true }); } return; }
    if (ev.key !== "Escape" || ev.defaultPrevented) return;
    if (_tcDrag) { ev.preventDefault(); _tcEndDrag(false); return; }
    const close = isMsgMoreOpen() ? closeMsgMoreMenu : isTcCtxOpen() ? closeTcCtxMenu : isTsbMoreOpen() ? closeTsbMoreMenu : topicMergePending ? dismissTopicMergeBar : tsbRenameState ? cancelStageTitleRename : nbRenameState ? cancelNotesTopicRename : null;
    if (close) { ev.preventDefault(); close({ restoreFocus: true }); return; }
    if (view !== "collie" || !activeThreadRoot) return;
    const ae = document.activeElement;
    if (ae && (ae.tagName === "INPUT" || ae.tagName === "TEXTAREA" || ae.tagName === "SELECT" || ae.isContentEditable)) return;
    if (document.querySelector?.("dialog[open]") || isTopicRenameOrMergeActive()
      || superSearchOpen || pickOpen || dirCtx || chpOpen || sideOverlayOpen || openInlineDecisionId
      || (typeof isSuperCiteSuggestOpen === "function" && isSuperCiteSuggestOpen())
      || (notesOpen && typeof isWideNotesViewport === "function" && !isWideNotesViewport())
      || activeWorkerKey || $("#app")?.classList?.contains("has-worker") || $("#app")?.classList?.contains("has-file")
      || ($("#file-view") && !$("#file-view").hidden)) return;
    ev.preventDefault();
    exitTopicFilter();
  });
