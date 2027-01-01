  // ───────────────────────────── natural reply-chain thread drawer
  var thPopSig = "";
  var _lastThPopLayoutSig = "";
  let inactiveThreadsOpen = store.get("notesInactiveThreadsOpen", false) === true;
  function invalidateCollieThreadsMenu(opts) {
    if (!opts?.keepDomSig) thPopSig = "";
    _thPopInputSig = "";
  }
  function openThreadFromAnywhere(rootId, focusId = "", opts = null) {
    if (!rootId) return;
    const fallbackTopic = opts?.fallbackTopic ? cleanTopicText(opts.fallbackTopic) : "";
    if (view === "collie") {
      if (typeof mobDrawerOpen !== "undefined" && mobDrawerOpen) {
        if (typeof dismissMobileDrawerForce === "function") dismissMobileDrawerForce();
        else if (typeof setMobileDrawerOpen === "function") setMobileDrawerOpen(false, { immediate: true });
      }
      openThreadDrawer(rootId, focusId, focusId, fallbackTopic ? { fallbackTopic } : undefined);
      return;
    }
    pendingOpenThread = { rootId, focusId, ...(fallbackTopic ? { fallbackTopic } : {}) };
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
  var _nbTopicStuckRows = 0, _nbTopicPendingRows = 0, _nbTopicUnreadRows = 0, nbRenameState = null, _nbWkFoldRoot = "", _nbWkExpRoot = "";
  const wkCreatedMs = (w, a) => (a && typeof liveCreatedMs === "function" ? liveCreatedMs(a) : 0) || toValidTs(w?.created_at);
  function notebookWorkerFoldSummary(active, done) {
    const a = active || [], d = (done || []).length;
    if (!a.length && !d) return null;
    const stuck = a.filter(isWorkerStuckStatus), blk = stuck.filter((w) => w?.status === "blocked").length, err = stuck.length - blk, run = a.length - stuck.length;
    const tone = blk ? "warn" : err ? "danger" : a.length ? "active" : "done";
    const text = stuck.length
      ? [blk && tx("notes.wkBlk", "", { n: blk }), err && tx("notes.wkErr", "", { n: err }), run && tx("notes.wkRun", "", { n: run }), d && tx("notes.wkDone", "", { n: d })].filter(Boolean).join(" · ")
      : run && d ? `${tx("notes.wkRun", "", { n: run })} · ${tx("notes.wkDone", "", { n: d })}`
        : run ? tx("side.mobTopicRunning", "", { n: run }) : tx("notes.wkDoneOnly", "", { n: d });
    return { text, tone };
  }
  function notebookWorkerMetaText(wk, now = Date.now()) {
    if (!wk) return { text: "", isStuck: false, isDone: false };
    if (wk.isRecentDone) {
      const el = wk.doneAt ? formatCompactElapsed(wk.doneAt, now) : "";
      return { text: el ? tx("notes.workerDoneAt", "", { t: el }) : tx("notes.workerDoneCue"), isStuck: false, isDone: true };
    }
    const st = String(wk.status || ""), el = wk.createdAt ? formatCompactElapsed(wk.createdAt, now) : "";
    if (isWorkerStuckStatus(wk)) {
      const liveAg = wk.name ? getAgentByName().get(wk.name) : null;
      const supW = wk.name ? getWorkerLookup().byName.get(wk.name) : null;
      if (st === "blocked") {
        const bKind = resolveBlockedDialogKind(liveAg, supW || wk);
        return {
          text: blockedWorkerLabel(liveAg, STATUS_LABEL.blocked, supW || wk),
          isStuck: bKind !== "router",
          isDone: false,
        };
      }
      const errTxt = isQuotaWorkerState(liveAg, supW || wk) ? tx("worker.quotaLimit", "额度已满") : (STATUS_LABEL.error || tx("notes.stuckCue"));
      return { text: errTxt, isStuck: true, isDone: false };
    }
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
  var _nbHistExtra = 0;
  function collectNotebookTopicRows(now = Date.now(), pre = null) {
    const recentMs = 30 * 60 * 1000, baseTopics = pre?.topics || sup.topics || [];
    const rawThreads = pre ? (pre.threads || sup.threads || []) : (sup.threads || []);
    const isShortUnnamedSettled = (t) => !cleanTopicText(t?.topic || "") && (Number(t?.total_count) || 0) <= 2
      && !(Array.isArray(t?.workers) && t.workers.length) && !(Array.isArray(t?.active_workers) && t.active_workers.length)
      && !t?.pinned && !t?.has_waiting_timer && !t?.progress && !t?.stuck && !t?.router_busy;
    const seenRoot = new Set(), seenTk = new Set(), rawTopics = [];
    for (const t of baseTopics) {
      if (!t?.root_id) continue;
      rawTopics.push(t);
      seenRoot.add(t.root_id);
      const tk = normalizeTopicKey(t.topic || "");
      if (tk) seenTk.add(tk);
    }
    const fromThreadsSet = new Set();
    for (const t of rawThreads) {
      if (!t?.root_id || seenRoot.has(t.root_id)) continue;
      const tk = normalizeTopicKey(t.topic || "");
      if (tk && seenTk.has(tk)) continue;
      if (isShortUnnamedSettled(t)) continue;
      rawTopics.push(t);
      fromThreadsSet.add(t.root_id);
      seenRoot.add(t.root_id);
      if (tk) seenTk.add(tk);
    }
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
      const th = topicThread(topic, empty), isClosed = !!topic.closed, isFromThreads = fromThreadsSet.has(topic.root_id), unread = !isClosed && !isFromThreads && isTopicVisuallyUnread(th, topic);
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
      const isRecentSlot = !!(typeof lastUnpinnedTopicRoot === "string" && lastUnpinnedTopicRoot && topic.root_id === lastUnpinnedTopicRoot);
      const hasTodoRef = hadTodoPending || todoIds.has(topic.root_id) || todoIds.has(topic.latest_id);
      const hasTopicContext = !!th.topic || isPinned || hasActiveWorker || hasBlockedWorker || hasWaitingTimer || !!progress || isCur;
      if (!hasTopicContext && th.totalCount < 3 && (pendingKind === "check" || hasTodoRef)) continue;
      if (!isClosed && !isPinned && !hasActiveWorker && !hasBlockedWorker && !hasWaitingTimer && !progress && !hasCollieBusy && !pending && !isCur && !isRecentSlot && th.totalCount <= 1 && hasTodoRef) continue;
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
      const hasAnyWorker = hasActiveWorker || (Array.isArray(topic.workers) && topic.workers.length > 0);
      if (isStub && !unread && !th.topic && !isPinned && !isCur && !hasAnyWorker) continue;
      const latestAt = toValidTs(th.latest?.at), recent = !isClosed && !isFromThreads && !isStub && latestAt > 0 && now - latestAt <= recentMs;
      if (recent) nextExpireAt = Math.min(nextExpireAt || (latestAt + recentMs), latestAt + recentMs);
      const unreadReady = unread && !hasActiveWorker && !hasCollieBusy;
      const tier = hasBlockedWorker ? 0 : pending ? 1
        : unreadReady && !isStub ? 2 : unreadReady ? 2.5
          : hasActiveWorker || hasCollieBusy ? 3
            : hasWaitingTimer ? 4
              : progress && progress.done < progress.total ? 5 : recent ? 5.5 : progress ? 6 : isStub ? 8 : 7;
      allRows.push({ th, tier, isClosed, isFromThreads, isPinned, isStub, pending, pendingKind, unread, hasCollieBusy,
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
    const isActiveOpen = (r) => !r.isClosed && !r.isFromThreads && isActive(r);
    const activeRows = allRows.filter(isActiveOpen), inactiveRows = allRows.filter((r) => !isActiveOpen(r));
    let shownActive = [...activeRows.filter((r) => r.isPinned), ...activeRows.filter((r) => !r.isPinned).slice(0, 20)];
    const baseInactiveCap = Math.max(0, 30 - Math.min(20, shownActive.length));
    let shownInactive = inactiveRows.slice(0, baseInactiveCap + _nbHistExtra);
    const focusedRow = curRoot ? (allRows.find((r) => r.th.rootId === curRoot) || (curKey ? allRows.find((r) => r.th.topicKey === curKey) : null)) : null;
    if (focusedRow && !shownActive.includes(focusedRow) && !shownInactive.includes(focusedRow)) {
      if (isActiveOpen(focusedRow)) shownActive = [...shownActive, focusedRow];
      else shownInactive = [...shownInactive, focusedRow];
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
    if (cl.contains("th-wk-fold-btn")) return "wk-fold:" + (el.getAttribute?.("data-th-wk-fold") || "");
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
        if (nextEl.classList?.contains("th-card") || nextEl.tagName === "LI" || nextEl.classList?.contains("th-wk-fold-btn") || nextEl.classList?.contains("th-wk-sub") || nextEl.classList?.contains("th-wk-list")) ctx.entered?.push(nextEl);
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
      const isSub = el.classList?.contains("th-wk-fold-btn") || el.classList?.contains("th-wk-sub") || el.classList?.contains("th-wk-list") || el.tagName === "LI", eOpt = { duration: isSub ? 175 : 195, delay: 45, easing, fill: "backwards" };
      if (_nbFadeAnims.has(el)) { _nbCancel(_nbFadeAnims.get(el)); _nbFadeAnims.delete(el); }
      const fade = _nbPlay(el, [{ opacity: 0 }, { opacity: 1 }], eOpt);
      if (fade) { const drop = () => { if (_nbFadeAnims.get(el) === fade) _nbFadeAnims.delete(el); }; _nbFadeAnims.set(el, fade); _nbAnimDone(fade).then(drop, drop); }
      const slide = _nbPlay(el, [{ transform: `translate3d(0, ${isSub ? -3 : -5}px, 0)` }, { transform: "translate3d(0, 0, 0)" }], eOpt);
      if (slide) flipAnims.push(slide);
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
    if (_nbWkFoldRoot && _nbWkFoldRoot !== curRoot) _nbWkFoldRoot = "";
    if (_nbWkExpRoot && _nbWkExpRoot !== curRoot) _nbWkExpRoot = "";
    const wkOpen = !!(curRoot && _nbWkFoldRoot === curRoot);
    const wkExp = !!(wkOpen && _nbWkExpRoot === curRoot);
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
      _nbHistExtra,
      pendingChatDeleteSig(), pinnedTopicsFingerprint(), readCursorId, serverReadCursorId, trFl, _topicReadGen, curRoot, topicModeNow ? 1 : 0, topicModeNow && expNow ? 1 : 0, wkOpen ? 1 : 0, wkExp ? 1 : 0, wkOpen ? Math.floor(now / 60000) : 0, curLang(), identityProfile.rev, routerHealthKey, dayBounds(), cold, sup.earlier ? 1 : 0,
    ].join("|");
    if (input === _thPopInputSig) return;
    _thPopInputSig = input;

    const nbData = collectNotebookTopicRows(now, { topics, workerByName, agentByName, pendingById, todoIds, routerHealthKey });
    const { allRows, activeRows, inactiveRows, shownActive, shownInactive, focusedRow, nextExpireAt } = nbData;
    _nextTopicRecentExpireAt = nextExpireAt;
    const hasFocused = !!focusedRow;
    const focusedInInactive = !!(hasFocused && shownInactive.includes(focusedRow));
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
    const focusedFoldSum = hasFocused ? notebookWorkerFoldSummary(focusedRow.activeWorkers, focusedRow.recentDoneWorkers) : null;
    const focusedMeta = wkOpen
      ? (focusedWksSorted?.map((wk) => `${wk.name}:${wk.isRecentDone ? "D" : "A"}:${notebookWorkerMetaText(wk, now).text}`).join(",") || "")
      : (focusedFoldSum ? `${focusedFoldSum.tone}:${focusedFoldSum.text}` : "");
    const rowSig = ({ th, ...row }) => [th.rootId, th.title, th.fullTitle, th.topic, th.preview, th.latest, row];
    const sig = JSON.stringify([curLang(), identityProfile.rev, routerHealthKey, dayBounds(), curRoot, focusedInInactive ? 1 : 0, wkOpen ? 1 : 0, wkExp ? 1 : 0, focusedMeta,
      allRows.length, activeRows.length, cold ? 1 : 0, sup.earlier ? 1 : 0, shownActive.map(rowSig), shownInactive.map(rowSig)]);
    const syncMeta = (exp) => { if (cntEl && cntEl.textContent !== cntTxt) cntEl.textContent = cntTxt; syncNotebookPendingIndicators(); if (typeof syncTopicStageUI === "function") syncTopicStageUI(null, nbData); if (exp) syncNotebookExpanded(); };
    if (sig === thPopSig) { syncMeta(true); return; }
    if (nbRenameState) {
      if (nbRenameState.input && nbRenameState.input.isConnected === false) nbRenameState = null;
      else { syncMeta(true); return; }
    }
    const ci = shownActive.findIndex((r) => !r.isPinned && r.tier >= 5), calmSplitIdx = ci > 0 ? ci : -1;
    const exp = expNow;
    const rowLayoutKey = (r) => `${r.th?.rootId || r.th?.topicKey || ""}:${((r.hasBlockedWorker || r.pending) && r.th?.preview) || (!r.isClosed && r.progress?.current) ? 1 : 0}`;
    const focusedWkSig = !hasFocused ? "-1" : !focusedWksSorted?.length ? "0"
      : !wkOpen ? "fold"
        : `${(focusedWksSorted.length > 6 && !wkExp ? focusedWksSorted.slice(0, 5) : focusedWksSorted).map((w) => w.name).join(",")}${focusedWksSorted.length > 6 ? "+" : ""}`;
    const hadPrevSig = !!thPopSig;
    const layoutSig = `${allRows.length > 0 ? 1 : 0}|${cold ? 1 : 0}|${sup.earlier ? 1 : 0}|${calmSplitIdx}|${focusedWkSig}|${wkOpen ? 1 : 0}|${wkExp ? 1 : 0}|${shownActive.length}|${shownInactive.length}|${shownActive.map(rowLayoutKey).join(",")}|${(exp && inactiveThreadsOpen) || focusedInInactive ? shownInactive.map(rowLayoutKey).join(",") : ""}`;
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
    if (!allRows.length) {
      _npHasExtraThreads = false;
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
      if (isFocused && focusedWksSorted?.length && focusedFoldSum) {
        const fr = curRoot || th.rootId, listId = `th-wk-list-${fr.replace(/[^a-zA-Z0-9_-]/g, "_")}`;
        const t = focusedFoldSum.tone, tc = t === "warn" ? " is-warn" : t === "danger" ? " is-stuck" : "";
        const foldBtnHtml = `<button type="button" class="th-wk-fold-btn${tc}${wkOpen ? " is-open" : ""}" data-th-wk-fold="${esc(fr)}" aria-expanded="${wkOpen ? "true" : "false"}" aria-controls="${esc(listId)}" title="${esc(tx("notes.wkFoldTip"))}"><span class="th-wk-dot${t === "done" ? " is-done" : tc}" aria-hidden="true"></span><span class="th-wk-fold-txt">${esc(focusedFoldSum.text)}</span><svg class="th-wk-fold-chev" viewBox="0 0 12 12" aria-hidden="true"><path d="M3 4.5L6 7.5l3-3"/></svg></button>`;
        if (wkOpen) {
          const wks = focusedWksSorted, over = wks.length > 6, vis = over && !wkExp ? wks.slice(0, 5) : wks;
          const items = vis.map((wk) => {
            const st = !wk.isRecentDone && isWorkerStuckStatus(wk), isDone = !!wk.isRecentDone, isBlk = st && wk.status === "blocked";
            const lbl = cleanNotebookTitle(wk.label), disp = lbl || stripNotebookInternalPrefix(wk.name) || wk.name, head = lbl && lbl !== wk.name ? `${lbl} (${wk.name})` : disp;
            const meta = notebookWorkerMetaText(wk, now), tip = [head, wk.todo?.current || wk.note, meta.text, tx("notes.workerRunDetailsTitle")].filter(Boolean).join(" · ");
            const dt = isDone ? " is-done" : isBlk ? " is-warn" : st ? " is-stuck" : "";
            return `<li><button type="button" class="th-wk-sub is-exp${st ? " is-stuck" : ""}${isDone ? " is-done" : ""}${meta.text ? " has-hint" : ""}" data-th-worker="${esc(wk.name)}" data-np-title="${esc(dispTitle)}"${isDone ? ' data-th-worker-done="1"' : ""} title="${esc(tip)}"><span class="th-wk-dot${dt}" aria-hidden="true"></span><span class="th-wk-sub-txt">${esc(disp)}</span>${meta.text ? `<span class="th-wk-hint${meta.isStuck ? (isBlk ? " is-warn" : " is-stuck") : ""}">${esc(meta.text)}</span>` : ""}</button></li>`;
          }).join("");
          const more = over ? `<li><button type="button" class="th-wk-toggle" data-th-wk-more="${esc(fr)}" aria-expanded="${wkExp ? "true" : "false"}">${esc(wkExp ? tx("notes.collapseMoreWorkers") : tx("notes.expandMoreWorkers", "", { n: wks.length - 5 }))}</button></li>` : "";
          workerSubHtml = `${foldBtnHtml}<ul class="th-wk-list" id="${esc(listId)}" role="list">${items}${more}</ul>`;
        } else workerSubHtml = foldBtnHtml;
      }
      const showPreview = (stuck || pending) && !!th.preview, progCurrent = (!showPreview && !isClosed && progress?.current) ? String(progress.current).trim() : "";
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
      return `<div class="th-card${isFocused ? " is-topic-focused" : ""}${progress ? " has-task" : ""}${isPinned ? " is-pinned" : ""}" role="listitem"><div class="th-row-wrap${isAct ? " is-active" : ""}${isPinned ? " is-pinned" : ""}${!canPin ? " no-pin" : ""}${canRename ? " has-rename" : ""}${rowActiveTone ? "" : " is-inactive"}"><div class="${mainCls}">${leadHtml}<div class="th-title-box"><button type="button" class="${cls}" data-th-pick="${esc(th.rootId)}"${progress?.task_id ? ` data-np-task="${esc(progress.task_id)}"` : ""}${th.rootId ? ` data-th-latest="${esc(entryKey(th.latest))}" data-th-focus="${esc(urgentTargetId || entryKey(th.latest))}"` : ""}${stuck ? ' data-th-stuck="1"' : ""}${pending ? ` data-th-pending="1" data-th-pending-kind="${pendingKind}"` : ""}${hasCollieBusy ? ' data-th-collie-busy="1"' : ""}${hasWaitingTimer ? ' data-th-waiting="1"' : ""}${waitingTimerNextRun ? ` data-th-waiting-next="${esc(waitingTimerNextRun)}"` : ""}${unread ? ' data-th-unread="1"' : ""}${inProgress ? ' data-th-active="1"' : ""}${isStub ? ' data-th-stub="1"' : ""}${isClosed ? ' data-th-closed="1"' : ""}${isPinned ? ' data-th-pinned="1"' : ""}${pinnedFallback ? ' data-th-pinned-fallback="1"' : ""}${cleanRowTopic ? ` data-th-topic="${esc(cleanRowTopic)}"` : ""} aria-pressed="${isAct ? "true" : "false"}" title="${esc(tip)}"><span class="th-pop-title">${esc(dispTitle)}</span></button>${pinBtnHtml}</div>${endHtml}</div>${previewHtml}</div>${workerSubHtml}</div>`;
    };
    const searchHistLabel = tx("notes.searchHistoryTopics");
    const nbFold = (h, ms, cls = "") => `<div class="np-fold np-fold-more${cls}" style="--stagger: ${ms}ms"><div class="np-fold-inner">${h}</div></div>`;
    const renderActiveFold = (rows, limit, sepIdx, foldPreview) => {
      const renderSlice = (slice, off) => slice.map((r, i) => {
        const idx = off + i, sep = (sepIdx > 0 && idx === sepIdx) ? "calm" : "";
        return (sep ? `<div class="np-th-calm-sep" data-sep="${sep}" role="separator" aria-hidden="true"></div>` : "") + renderRow(r, foldPreview);
      }).join("");
      const extra = rows.slice(limit);
      return { extra, html: rows.length ? renderSlice(rows.slice(0, limit), 0) + (extra.length ? nbFold(`<div class="np-th-sublist">${renderSlice(extra, limit)}</div>`, 40) : "") : "" };
    };
    const buildInactiveInner = (isSolo, forceOpen = false, listRows = shownInactive, totalCount = inactiveRows.length) => {
      const inactOpen = !!(forceOpen || inactiveThreadsOpen);
      const hiddenCount = Math.max(0, totalCount - listRows.length);
      const loadMoreHtml = hiddenCount > 0
        ? `<button type="button" class="np-th-search-more" data-th-hist-more>${esc(tx("notes.showMoreHistory", "展开更多历史 ({n})", { n: hiddenCount }))}</button>` : "";
      const moreHistHtml = (hiddenCount > 0 || sup.earlier)
        ? `<button type="button" class="np-th-search-more" data-th-search>${searchIconSvg}<span>${esc(tx("notes.searchMoreHistory"))}</span></button>` : "";
      return `<div class="np-th-sec-inactive${isSolo ? " is-solo" : ""}${inactOpen ? " is-open" : ""}"><div class="np-th-subhead"><button type="button" class="np-th-inactive-toggle" data-th-inactive-toggle aria-expanded="${inactOpen ? "true" : "false"}" aria-controls="np-th-inactive-list"><span class="np-th-inactive-label"><svg class="np-th-chev" viewBox="0 0 12 12" aria-hidden="true"><path d="M4.5 2.5L8 6l-3.5 3.5"/></svg><span class="np-sec-title" id="np-h-th-inactive">${esc(tx("notes.historyThreads", "历史话题"))}</span></span><span class="np-sub">${totalCount}</span></button><button type="button" class="np-th-search-btn" data-th-search title="${esc(searchHistLabel)}" aria-label="${esc(searchHistLabel)}">${searchIconSvg}</button></div><div class="np-th-inactive-body" id="np-th-inactive-list"${inactOpen ? "" : ' aria-hidden="true" inert'}><div class="np-th-inactive-body-inner"><div class="np-th-sublist">${listRows.map((r) => renderRow(r, false)).join("")}</div>${loadMoreHtml}${moreHistHtml}</div></div></div>`;
    };

    const { extra: extraActive, html: activeHtml } = renderActiveFold(shownActive, THREADS_COMPACT_ACTIVE, calmSplitIdx, true);
    _npHasExtraThreads = extraActive.length + shownInactive.length > 0;
    if (npThreadsMoreEl && _npHasExtraThreads) {
      npThreadsMoreEl.textContent = extraActive.length ? `+${extraActive.length}` : tx("notes.moreHistory", "+{n} 历史", { n: shownInactive.length });
      npThreadsMoreEl.title = extraActive.length
        ? (inactiveRows.length ? tx("notes.moreThreadsActiveWithHistTitle", "", { active: activeRows.length, hist: inactiveRows.length }) : tx("notes.moreThreadsActiveTitle", "", { n: activeRows.length }))
        : tx("notes.moreThreadsAllTitle", "", { all: allRows.length, hist: inactiveRows.length });
    }
    const activeRowsHtml = activeHtml || `<div class="np-empty" role="status">${esc(tx("notes.emptyActiveThreads", "暂无活跃话题"))}</div>`;
    const inactiveSecHtml = shownInactive.length ? nbFold(buildInactiveInner(shownActive.length === 0, focusedInInactive), 50, " np-th-inactive-fold") : soloSearchHtml;
    _nbAnimateListUpdate(activeRowsHtml + inactiveSecHtml, { canAnim: canListAnim, keepAnims });
    _npDomGen++;
    syncNotebookExpanded();
  }
  function handleNotebookThreadListClick(e) {
    if (e.target.closest(".th-inline-form")) return;
    const hit = (s) => e.target.closest(s);
    if (hit("[data-th-hist-more]")) {
      stopEv(e);
      _nbHistExtra += 30;
      invalidateCollieThreadsMenu({ keepDomSig: true });
      renderCollieThreadsMenu();
      return;
    }
    if (hit("[data-th-search]")) {
      stopEv(e);
      if (typeof consumeMobileHomeNotesOrigin === "function") consumeMobileHomeNotesOrigin({ ensureMain: true });
      if (typeof openSuperSearchForTopics === "function") openSuperSearchForTopics();
      return;
    }
    const renameBtn = hit("[data-th-rename]");
    if (renameBtn) { stopEv(e); startNotesTopicRename(renameBtn); return; }
    const pinBtn = hit("[data-th-pin]");
    if (pinBtn) { stopEv(e); toggleTopicPin(pinBtn.dataset.thPin, pinBtn.dataset.thPinRoot || "", pinBtn.dataset.thPinTopic || "", pinBtn.dataset.thPinTitle || ""); return; }
    const toggleBtn = e.target.closest("[data-th-inactive-toggle]");
    if (toggleBtn) {
      e.preventDefault();
      e.stopPropagation();
      const sec = toggleBtn.closest?.(".np-th-sec-inactive");
      const willOpen = !inactiveThreadsOpen;
      const mutate = () => {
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
    const wkFoldBtn = hit("[data-th-wk-fold]");
    if (wkFoldBtn) {
      stopEv(e);
      const root = wkFoldBtn.dataset.thWkFold || "", open = _nbWkFoldRoot !== root;
      const run = () => {
        _nbWkFoldRoot = open ? root : "";
        if (!open && _nbWkExpRoot === root) _nbWkExpRoot = "";
        invalidateCollieThreadsMenu();
        renderCollieThreadsMenu();
      };
      typeof runNotebookTransition === "function" ? runNotebookTransition(run, { isCollapse: !open }) : run();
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
    const fromMobHomeNotes = typeof consumeMobileHomeNotesOrigin === "function" && consumeMobileHomeNotesOrigin({ ensureMain: false });
    if (fromMobHomeNotes && narrow()) _collieSubEntryOrigin = "mobile-home";
    const rootId = item.dataset.thPick, rowTopic = topicDisp(item.dataset.thTopic || "");
    if (activeThreadRoot && ((rootId && rootId === activeThreadRoot) || (rowTopic && normalizeTopicKey(getActiveTopicStageMeta()?.rawTopic) === normalizeTopicKey(rowTopic)))) { exitTopicFilter(); return; }
    if (!rootId) { openTopicByTitle(rowTopic, { fromSearch: false, ...(fromMobHomeNotes ? { immediate: true } : {}) }); return; }
    const latestId = item.dataset.thLatest || "", coexist = isWideNotesViewport();
    if (!coexist) DrawerShell.clearNotesOverlay({ sync: true, immediate: fromMobHomeNotes });
    enterTopicFilter(rootId, "", latestId, { defaultBottom: true, ...(rowTopic ? { fallbackTopic: rowTopic } : {}), ...(fromMobHomeNotes ? { immediate: true } : {}), ...(coexist ? { focusInput: false } : {}) });
  }
  function _buildThCtxTarget(item) {
    if (!item) return null;
    const topic = topicDisp(item.dataset?.thTopic || ""), rootId = String(item.dataset?.thPick || "").trim();
    if (!topic && !(rootId && !globalThis.__collieDemo)) return null;
    const topicKey = normalizeTopicKey(topic);
    const title = cleanNotebookTitle(item.querySelector?.(".th-pop-title")?.textContent || "") || item.title || topic;
    return {
      rootId,
      latestId: String(item.dataset?.thLatest || "").trim(),
      topic,
      title,
      pinned: topic ? (item.dataset?.thPinned === "1" || isTopicRowPinned({ rootId, topic, topicKey })) : false,
      closed: topic ? (item.dataset?.thClosed === "1" || _isTopicClosedByKey(topicKey)) : false,
      canRename: !!(rootId || topic),
      opener: item,
      fromNotebook: true,
    };
  }
  thPopList?.addEventListener("contextmenu", (e) => {
    if (e.target?.closest?.(".th-inline-form")) return;
    if (typeof matchMedia === "function" && matchMedia("(hover: none) and (pointer: coarse)").matches) return;
    const item = e.target?.closest?.(".th-pop-item[data-th-pick]");
    if (!item) return;
    const target = _buildThCtxTarget(item);
    if (!target) return;
    stopEv(e);
    openTcCtxMenu({ clientX: e.clientX, clientY: e.clientY }, target);
  });
  thPopList?.addEventListener("keydown", (e) => {
    if (e.target?.closest?.(".th-inline-form")) return;
    if (e.isComposing || e.keyCode === 229) return;
    const item = e.target?.closest?.(".th-pop-item[data-th-pick]");
    if (!item) return;
    if (!(e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey))) return;
    const target = _buildThCtxTarget(item);
    if (!target) return;
    stopEv(e);
    openTcCtxMenu({ clientX: 0, clientY: 0 }, target);
  });
  thPopList?.addEventListener("click", handleNotebookThreadListClick);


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

