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
      syncAct(box, had ? ".re[data-open-thread].active, .focus-btn.active" : "", "openThread", curRoot, (e) => `.re[data-open-thread="${e}"], .focus-btn[data-open-thread="${e}"]`);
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
    if (!wk) return { text: "", isStuck: false };
    const st = String(wk.status || ""), el = wk.createdAt ? formatCompactElapsed(wk.createdAt, now) : "";
    if (isWorkerStuckStatus(wk)) return { text: STATUS_LABEL[st === "blocked" ? "blocked" : "error"] || tx("notes.stuckCue"), isStuck: true };
    const td = wk.todo;
    if (td?.total > 0) {
      const r = `${td.step > 0 ? Math.min(td.total, td.step) : Math.min(td.total, td.done)}/${td.total}`;
      return { text: el ? `${r} · ${el}` : r, isStuck: false };
    }
    if (st === "retrying") { const rl = STATUS_LABEL.retrying || tx("st.retrying"); return { text: el ? `${rl} · ${el}` : rl, isStuck: false }; }
    return { text: el, isStuck: false };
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
    const det = curRoot && !rawTopics.some((t) => t?.root_id === curRoot) && typeof activeThreadTopic === "function" ? activeThreadTopic() : null;
    const topics = det?.root_id === curRoot ? [...rawTopics, det] : rawTopics;
    const workerByName = pre?.workerByName || getWorkerLookup().byName, agentByName = pre?.agentByName || getAgentByName();
    const resolveTopicActiveWorkers = (names) => (names || []).map((raw) => String(raw || "").trim()).filter(Boolean).map((name) => {
      const w = workerByName.get(name), a = agentByName.get(name);
      return { name, label: w?.label || a?.label || "", status: a ? effectiveAgentStatus(a) : (w ? workerStatus(w) : "working"), ended: false, createdAt: wkCreatedMs(w, a), todo: a?.todo?.total > 0 ? a.todo : null, note: w?.note || "" };
    });
    const pendingById = pre?.pendingById || new Map(activePending().map((p) => [p.id, pendingKindOf(p)]));
    const supPendingIds = new Set((sup.pending || []).map((p) => p?.id).filter(Boolean));
    const entriesForPending = pendingSays.length ? chatEntries() : sup.entries;
    const isTopicPendingIdOpen = (id) => !!id && !isPendingChatDelete(id) && (supPendingIds.has(id) ? pendingById.has(id) : !optimisticallyResolved(id, entriesForPending));
    const routerHealthKey = pre?.routerHealthKey ?? (isHubDisconnected() ? "offline" : String(sup.router?.health || ""));
    const allRows = [], pinSet = serverPinnedTopicKeySet(), empty = new Map();
    let nextExpireAt = 0;
    for (const topic of topics) {
      if (!topic?.root_id || isPendingChatDelete(topic.latest_id || topic.root_id)) continue;
      const th = topicThread(topic, empty), isClosed = !!topic.closed, unread = !isClosed && isTopicVisuallyUnread(th, topic);
      let pendingKind = isClosed ? "" : (topic.pending_kind || ""), pendingTargetId = isClosed ? "" : (topic.focus_id || "");
      if (!isClosed && (topic.stuck || !pendingTargetId || !isTopicPendingIdOpen(pendingTargetId))) {
        pendingKind = pendingTargetId = "";
        for (const id of topic.pending_ids || []) {
          if (!isTopicPendingIdOpen(id)) continue;
          const kind = pendingById.get(id) || topic.pending_kind || "check";
          if (pendingKind === "opt" && kind !== "opt") continue;
          pendingKind = kind; pendingTargetId = id;
        }
      }
      const pending = !!pendingKind, isPinned = isTopicRowPinned(th, topic, pinSet), hasBlockedWorker = !!topic.stuck;
      const activeWorkers = resolveTopicActiveWorkers(topic.active_workers), hasActiveWorker = activeWorkers.length > 0;
      const hasCollieBusy = !!topic.router_busy, waitingTimerNextRun = validWaitingTimerTime(topic.waiting_timer_next_run);
      const hasWaitingTimer = !!topic.has_waiting_timer && !!waitingTimerNextRun;
      const inProgress = hasActiveWorker || pending || (hasCollieBusy && (th.totalCount >= 2 || !!th.topic)) || hasWaitingTimer;
      const progress = topic.progress, isStub = th.totalCount < 3 && !inProgress && !progress;
      const isCur = !!curRoot && (topic.root_id === curRoot || (curKey && th.topicKey === curKey));
      if (isStub && !unread && !th.topic && !isPinned && !isCur) continue;
      const latestAt = toValidTs(th.latest?.at), recent = !isClosed && !isStub && latestAt > 0 && now - latestAt <= recentMs;
      if (recent) nextExpireAt = Math.min(nextExpireAt || (latestAt + recentMs), latestAt + recentMs);
      const tier = hasBlockedWorker ? 0 : pending ? 1 : hasActiveWorker || hasCollieBusy ? 2
        : unread && !isStub ? 3 : unread ? 3.5 : hasWaitingTimer ? 4
          : progress && progress.done < progress.total ? 5 : recent ? 5.5 : progress ? 6 : isStub ? 8 : 7;
      allRows.push({ th, tier, isClosed, isPinned, isStub, pending, pendingKind, unread, hasCollieBusy,
        hasBlockedWorker, hasActiveWorker, activeWorkers, hasWaitingTimer, waitingTimerNextRun, latestAt,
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
  function renderCollieThreadsMenu(threadInfo, allEntries) {
    if (!thPopList) return;
    const now = Date.now(), curRoot = activeThreadRoot || "";
    if (_nbWkExpRoot && _nbWkExpRoot !== curRoot) _nbWkExpRoot = "";
    const wkExp = !!(curRoot && _nbWkExpRoot === curRoot);
    const topics = sup.topics || [], { byName: workerByName } = getWorkerLookup(), agentByName = getAgentByName();
    const pendingById = new Map(activePending().map((p) => [p.id, pendingKindOf(p)]));
    const routerHealthKey = isHubDisconnected() ? "offline" : String(sup.router?.health || "");
    if (_nextTopicRecentExpireAt && now > _nextTopicRecentExpireAt) invalidateCollieThreadsMenu({ keepDomSig: true });
    const cold = isNotebookColdLoading();
    const input = [
      topicRenderKey(),
      [...pendingById].map(([id, k]) => id + ":" + k).join(",") + "|" + [[...dismissedLocal].join(","), [...pickedReplyOpts.keys()].join(","), pendingSays.length ? String(pendingSays.at(-1)?._localId || pendingSays.length) : ""].join(";"),
      topics.map((t) => (t?.active_workers || []).map((n) => {
        const w = workerByName.get(n), a = agentByName.get(n), td = a?.todo;
        return `${n}:${w?.label || a?.label || ""}:${a ? effectiveAgentStatus(a) : (w ? workerStatus(w) : "")}:${td ? `${td.step || 0}/${td.done || 0}/${td.total || 0}` : ""}:${wkCreatedMs(w, a)}`;
      }).join(",")).join(";"),
      pendingChatDeleteSig(), pinnedTopicsFingerprint(), readCursorId, serverReadCursorId, _sessionReadGen, curRoot, wkExp ? 1 : 0, curRoot ? Math.floor(now / 60000) : 0, curLang(), identityProfile.rev, routerHealthKey, dayBounds(), cold, sup.earlier ? 1 : 0,
    ].join("|");
    if (input === _thPopInputSig) return;
    _thPopInputSig = input;

    const { allRows, activeRows, inactiveRows, shownActive, shownInactive, focusedRow, nextExpireAt } = collectNotebookTopicRows(now, { topics, workerByName, agentByName, pendingById, routerHealthKey });
    _nextTopicRecentExpireAt = nextExpireAt;
    const hasFocused = !!focusedRow;
    const cntEl = $("#np-threads-cnt"), cntTxt = activeRows.length ? String(activeRows.length) : "";
    _nbTopicStuckRows = activeRows.filter((r) => r.hasBlockedWorker).length;
    _nbTopicPendingRows = activeRows.filter((r) => r.pending).length;
    _nbTopicUnreadRows = activeRows.filter((r) => r.unread).length;
    _hasAnyTopicUnread = _nbTopicUnreadRows > 0;
    const focusedMeta = focusedRow?.activeWorkers?.map((wk) => `${wk.name}:${notebookWorkerMetaText(wk, now).text}`).join(",") || "";
    const rowSig = ({ th, ...row }) => [th.rootId, th.title, th.fullTitle, th.topic, th.preview, th.latest, row];
    const sig = JSON.stringify([curLang(), identityProfile.rev, routerHealthKey, dayBounds(), curRoot, wkExp ? 1 : 0, focusedMeta,
      allRows.length, activeRows.length, cold ? 1 : 0, sup.earlier ? 1 : 0, shownActive.map(rowSig), shownInactive.map(rowSig)]);
    const syncMeta = (exp) => { if (cntEl && cntEl.textContent !== cntTxt) cntEl.textContent = cntTxt; syncNotebookPendingIndicators(); if (exp) syncNotebookExpanded(); };
    if (sig === thPopSig) { syncMeta(true); return; }
    if (nbRenameState) {
      if (nbRenameState.input && nbRenameState.input.isConnected === false) nbRenameState = null;
      else { syncMeta(true); return; }
    }
    const layoutSig = `${allRows.length > 0 ? 1 : 0}|${cold ? 1 : 0}|${hasFocused ? (focusedRow.activeWorkers?.length || 0) : -1}|${wkExp ? 1 : 0}|${shownActive.length}|${shownInactive.length}|${shownActive.map((r) => `${((r.hasBlockedWorker || r.pending) && r.th?.preview) || (!r.isClosed && r.progress?.current) ? 1 : 0}:${r.activeWorkers?.length ? 1 : 0}`).join(",")}`;
    const done = !!thPopSig && layoutSig !== _lastThPopLayoutSig && sidePaneActiveMode === "threads" && gmNotes();
    _lastThPopLayoutSig = layoutSig;
    syncMeta(false);
    thPopSig = sig;
    thPopList.classList?.toggle?.("is-topic-focused", hasFocused);
    const searchIconSvg = '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="6.5"/><path d="M16 16l4.2 4.2"/></svg>';
    const soloSearchHtml = sup.earlier ? `<div class="np-fold np-fold-more" style="--stagger: 50ms"><div class="np-fold-inner"><button type="button" class="np-th-search-more is-solo" data-th-search>${searchIconSvg}<span>${esc(tx("notes.searchHistoryTopicsEllipsis"))}</span></button></div></div>` : "";
    if (!allRows.length) {
      _npHasExtraThreads = false;
      thPopList.innerHTML = (cold ? '<div class="np-skel-row" aria-hidden="true"><span class="np-skel-bar" style="--skel-w:74%"></span></div>' : `<div class="np-empty" role="status">${esc(tx("notes.emptyThreads"))}</div>`) + (cold ? "" : soloSearchHtml);
      _npDomGen++;
      syncNotebookExpanded();
      if (done) done();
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
      if (isFocused && activeWorkers?.length) {
        const wks = [...activeWorkers].sort((a, b) => (isWorkerStuckStatus(b) ? 1 : 0) - (isWorkerStuckStatus(a) ? 1 : 0));
        const over = wks.length > 6, vis = over && !wkExp ? wks.slice(0, 5) : wks;
        const items = vis.map((wk) => {
          const st = isWorkerStuckStatus(wk), { disp, head } = wkInfo(wk), meta = notebookWorkerMetaText(wk, now);
          const tip = [head, wk.todo?.current || wk.note, meta.text, tx("notes.workerRunDetailsTitle")].filter(Boolean).join(" · ");
          return `<li><button type="button" class="th-wk-sub is-exp${st ? " is-stuck" : ""}${meta.text ? " has-hint" : ""}" data-th-worker="${esc(wk.name)}" data-np-title="${esc(dispTitle)}" title="${esc(tip)}"><span class="th-wk-dot${st ? " is-stuck" : ""}" aria-hidden="true"></span><span class="th-wk-sub-txt">${esc(disp)}</span>${meta.text ? `<span class="th-wk-hint${meta.isStuck ? " is-stuck" : ""}">${esc(meta.text)}</span>` : ""}</button></li>`;
        }).join("");
        const more = over ? `<li><button type="button" class="th-wk-toggle" data-th-wk-more="${esc(th.rootId || curRoot)}" aria-expanded="${wkExp ? "true" : "false"}">${esc(wkExp ? tx("notes.collapseMoreWorkers") : tx("notes.expandMoreWorkers", "", { n: wks.length - 5 }))}</button></li>` : "";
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
      const pinMarkHtml = isPinned ? `<span class="th-pin-mark" aria-hidden="true">${ICON_TOPIC_PIN_FILLED}</span>` : "";

      const cls = `th-pop-item${isAct ? " active" : ""}${stuck ? " is-stuck" : ""}${pending ? ` is-pending is-pending-${pendingKind}` : ""}${hasCollieBusy && !pending && !stuck ? " is-collie-busy" : ""}${unread && !pending && !stuck ? " is-unread" : ""}${waitingCueActive && !unread ? " is-waiting" : ""}${(!isClosed && (isPinned || inProgress || progress || unread)) ? " is-active" : " is-inactive"}${progress ? " has-task" : ""}`;
      const baseTip = (pinnedFallback && !th.rootId) ? tx("notes.pinnedFallbackTip", "", { title: dispTitle }) : dispFullTitle;
      const tip = crossDayDate && fullDateTip ? `${baseTip} · ${fullDateTip}` : baseTip;
      return `<div class="th-card${isFocused ? " is-topic-focused" : ""}${progress ? " has-task" : ""}${isPinned ? " is-pinned" : ""}${workerSubHtml ? " has-worker-sub" : ""}" role="listitem"><div class="th-row-wrap${isAct ? " is-active" : ""}${isPinned ? " is-pinned" : ""}${!canPin ? " no-pin" : ""}${canRename ? " has-rename" : ""}"><button type="button" class="${cls}" data-th-pick="${esc(th.rootId)}"${progress?.task_id ? ` data-np-task="${esc(progress.task_id)}"` : ""}${th.rootId ? ` data-th-latest="${esc(entryKey(th.latest))}" data-th-focus="${esc(urgentTargetId || entryKey(th.latest))}"` : ""}${stuck ? ' data-th-stuck="1"' : ""}${pending ? ` data-th-pending="1" data-th-pending-kind="${pendingKind}"` : ""}${hasCollieBusy ? ' data-th-collie-busy="1"' : ""}${hasWaitingTimer ? ' data-th-waiting="1"' : ""}${waitingTimerNextRun ? ` data-th-waiting-next="${esc(waitingTimerNextRun)}"` : ""}${unread ? ' data-th-unread="1"' : ""}${inProgress ? ' data-th-active="1"' : ""}${isStub ? ' data-th-stub="1"' : ""}${isClosed ? ' data-th-closed="1"' : ""}${isPinned ? ' data-th-pinned="1"' : ""}${pinnedFallback ? ' data-th-pinned-fallback="1"' : ""}${cleanRowTopic ? ` data-th-topic="${esc(cleanRowTopic)}"` : ""} aria-pressed="${isAct ? "true" : "false"}" title="${esc(tip)}"><div class="th-pop-main${cueHtml ? " has-cue" : ""}">${leadHtml}<div class="th-title-box"><div class="th-pop-title">${esc(dispTitle)}</div>${pinMarkHtml}</div>${cueHtml}</div>${previewHtml}</button>${renameBtnHtml}${pinBtnHtml}</div>${workerSubHtml}</div>`;
    };
    const extraActive = shownActive.slice(THREADS_COMPACT_ACTIVE);
    _npHasExtraThreads = extraActive.length + shownInactive.length > 0;
    if (npThreadsMoreEl && _npHasExtraThreads) {
      npThreadsMoreEl.textContent = extraActive.length ? `+${extraActive.length}` : tx("notes.moreHistory", "+{n} 历史", { n: shownInactive.length });
      npThreadsMoreEl.title = extraActive.length
        ? (inactiveRows.length ? tx("notes.moreThreadsActiveWithHistTitle", "", { active: activeRows.length, hist: inactiveRows.length }) : tx("notes.moreThreadsActiveTitle", "", { n: activeRows.length }))
        : tx("notes.moreThreadsAllTitle", "", { all: allRows.length, hist: inactiveRows.length });
    }
    const cStart = hasFocused ? 1 : 0, ci = shownActive.findIndex((r, i) => i >= cStart && !r.isPinned && r.tier >= 5), calmSplitIdx = ci > cStart ? ci : -1;
    const renderActiveSlice = (slice, off) => slice.map((r, i) => ((hasFocused && off + i === 1) || (calmSplitIdx > 0 && off + i === calmSplitIdx) ? '<div class="np-th-calm-sep" role="separator" aria-hidden="true"></div>' : "") + renderRow(r, true)).join("");
    const activeRowsHtml = shownActive.length
      ? renderActiveSlice(shownActive.slice(0, THREADS_COMPACT_ACTIVE), 0)
        + (extraActive.length ? `<div class="np-fold np-fold-more" style="--stagger: 40ms"><div class="np-fold-inner"><div class="np-th-sublist">${renderActiveSlice(extraActive, THREADS_COMPACT_ACTIVE)}</div></div></div>` : "")
      : `<div class="np-empty" role="status">${esc(tx("notes.emptyActiveThreads", "暂无活跃话题"))}</div>`;
    const searchHistLabel = tx("notes.searchHistoryTopics");
    const moreHistBtnHtml = (shownInactive.length < inactiveRows.length || sup.earlier)
      ? `<button type="button" class="np-th-search-more" data-th-search>${searchIconSvg}<span>${esc(tx("notes.searchMoreHistory"))}</span></button>` : "";
    const inactiveSecHtml = shownInactive.length
      ? `<div class="np-fold np-fold-more np-th-inactive-fold" style="--stagger: 50ms"><div class="np-fold-inner"><div class="np-th-sec-inactive${shownActive.length === 0 ? " is-solo" : ""}${inactiveThreadsOpen ? " is-open" : ""}"><div class="np-th-subhead"><button type="button" class="np-th-inactive-toggle" data-th-inactive-toggle aria-expanded="${inactiveThreadsOpen ? "true" : "false"}" aria-controls="np-th-inactive-list"><span class="np-th-inactive-label"><svg class="np-th-chev" viewBox="0 0 12 12" aria-hidden="true"><path d="M4.5 2.5L8 6l-3.5 3.5"/></svg><span class="np-sec-title" id="np-h-th-inactive">${esc(tx("notes.historyThreads", "历史话题"))}</span></span><span class="np-sub">${inactiveRows.length}</span></button><button type="button" class="np-th-search-btn" data-th-search title="${esc(searchHistLabel)}" aria-label="${esc(searchHistLabel)}">${searchIconSvg}</button></div><div class="np-th-inactive-body" id="np-th-inactive-list"${inactiveThreadsOpen ? "" : ' aria-hidden="true" inert'}><div class="np-th-inactive-body-inner"><div class="np-th-sublist">${shownInactive.map((r) => renderRow(r, false)).join("")}</div>${moreHistBtnHtml}</div></div></div></div></div>`
      : soloSearchHtml;
    thPopList.innerHTML = activeRowsHtml + inactiveSecHtml;
    _npDomGen++;
    syncNotebookExpanded();
    if (done) done();
  }
  thPopList?.addEventListener("click", (e) => {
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
      const willOpen = !inactiveThreadsOpen, sec = toggleBtn.closest?.(".np-th-sec-inactive");
      const mutate = () => {
        inactiveThreadsOpen = willOpen;
        store.set("notesInactiveThreadsOpen", inactiveThreadsOpen);
        sec?.classList?.toggle("is-open", inactiveThreadsOpen);
        toggleBtn.setAttribute?.("aria-expanded", inactiveThreadsOpen ? "true" : "false");
        const body = sec?.querySelector?.(".np-th-inactive-body");
        if (body) { if ("inert" in body) body.inert = !inactiveThreadsOpen; body.setAttribute?.("aria-hidden", inactiveThreadsOpen ? "false" : "true"); }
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
    const rootId = item.dataset.thPick, rowTopic = topicDisp(item.dataset.thTopic || "");
    if (activeThreadRoot && (rootId ? rootId === activeThreadRoot : (rowTopic && normalizeTopicKey(getActiveTopicStageMeta()?.rawTopic) === normalizeTopicKey(rowTopic)))) { exitTopicFilter(); return; }
    if (!rootId) { openTopicByTitle(rowTopic, { fromSearch: false }); return; }
    const latestId = item.dataset.thLatest || "", coexist = isWideNotesViewport();
    if (!coexist) DrawerShell.clearNotesOverlay({ sync: true });
    enterTopicFilter(rootId, "", latestId, { defaultBottom: true, ...(rowTopic ? { fallbackTopic: rowTopic } : {}), ...(coexist ? { focusInput: false } : {}) });
  });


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

  // ───────────────────────────── In-place Topic Filter (.topic-crumb in header)
  const [tsbEl, tsbMobBackBtn, tsbTitleBtn, tsbRenameForm, tsbTitleInput, tsbRenameErrEl, tsbMoreBtn, tsbMoreMenu, tsbMoreList, tsbActPinBtn, tsbActRenameBtn, tsbActSep, tsbActCloseBtn, tsbExitBtn] = [
    "topic-crumb", "tsb-mob-back", "tsb-title", "tsb-rename-form", "tsb-title-input", "tsb-rename-err", "tsb-more-btn", "tsb-more-menu", "tsb-more-list", "tsb-act-pin", "tsb-act-rename", "tsb-act-sep", "tsb-act-close", "tsb-exit-btn",
  ].map((id) => $("#" + id));
  const TOPIC_RENAME_MAX_RUNES = 40, TD_AUTO_PAGE_COOLDOWN_MS = 350;
  var _threadTopicDetail = null, _topicFilterSavedMainPos = null, _topicFilterFallbackTopic = "", tdOpenSeq = 0, tdLoadingRoot = false, tdPageBusy = "", tdPageError = "", tdPageNoProgress = "", tdPageLastTriggerAt = 0, tdTopicRevisionReload = null, tdTopicRevisionReloadGen = 0, tsbRenameState = null, topicMergePending = null, topicMergeHintEl = null, topicRenameBusy = false, topicCloseBusy = false, tdColdTimer = 0;
  const focusNS = (el) => el?.focus?.({ preventScroll: true });
  const stopEv = (e) => { e.preventDefault(); e.stopPropagation(); };

  const _tsbHasNativeFocusGroup = typeof HTMLElement !== "undefined" && "focusGroup" in HTMLElement.prototype;
  const _tsbSupportsAnchorCSS = () => typeof CSS !== "undefined" && typeof CSS.supports === "function" && CSS.supports("position-area", "block-end");

  const topicDisp = (v) => cleanTopicText(typeof extractPinnedTopicDisplay === "function" ? extractPinnedTopicDisplay(v) : v);
  function clearStageTransient() {
    if (tdColdTimer > 0) clearTimeout(tdColdTimer);
    tdColdTimer = 0;
    closeTsbMoreMenu();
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
  function isTsbMoreOpen() {
    if (!tsbMoreMenu) return false;
    try { if (tsbMoreMenu.matches?.(":popover-open")) return true; } catch {}
    return !!tsbMoreMenu.classList?.contains?.("is-open");
  }
  function closeTsbMoreMenu(opts = {}) {
    if (!tsbMoreMenu) return;
    const wasOpen = isTsbMoreOpen();
    try { if (tsbMoreMenu.matches?.(":popover-open")) tsbMoreMenu.hidePopover?.(); } catch {}
    tsbMoreMenu.classList?.remove?.("is-open");
    clearPopoverAnchorStyles?.(tsbMoreMenu);
    tsbMoreBtn?.setAttribute?.("aria-expanded", "false");
    if (wasOpen && opts.restoreFocus) focusNS(tsbMoreBtn);
  }
  function openTsbMoreMenu(opts = {}) {
    if (!tsbMoreMenu || !tsbMoreBtn) return;
    syncTopicStageUI();
    if (typeof tsbMoreMenu.showPopover === "function") {
      try { tsbMoreMenu.showPopover({ source: tsbMoreBtn }); } catch { try { tsbMoreMenu.showPopover(); } catch {} }
    }
    if (!tsbMoreMenu.matches?.(":popover-open")) { tsbMoreMenu.classList?.add?.("is-open"); tsbMoreBtn.setAttribute("aria-expanded", "true"); }
    if (!_tsbSupportsAnchorCSS()) anchorPopover?.(tsbMoreMenu, tsbMoreBtn, { align: "right", gap: 6 });
    if (opts.focusFirst) focusNS(tsbMoreList?.querySelector?.(".tsb-more-item:not([hidden]):not(:disabled)"));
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
  function syncTopicStageUI(knownInfo = null) {
    const active = !!activeThreadRoot, superInp = $("#super-input");
    const setItem = (el, hide, txt) => { if (!el) return; el.hidden = hide; if (txt != null && el.textContent !== txt) el.textContent = txt; };
    $("#v-collie")?.classList?.toggle?.("is-topic-filtered", active);
    syncSideActive();
    if (superInp && superInp.dataset?.onbGated !== "1") {
      const p = tx(active ? "topic.inputPh" : "collie.inputPlaceholder");
      if (superInp.placeholder !== p) superInp.placeholder = p;
    }
    if (!active) {
      clearStageTransient();
      setItem(tsbEl, true);
      return;
    }
    const meta = getActiveTopicStageMeta(knownInfo);
    if (!meta) return;
    const editing = !!tsbRenameState, canRename = canRenameThreadObj(meta.th);
    if (tsbEl) {
      tsbEl.hidden = false; tsbEl.dataset.topicRoot = activeThreadRoot;
      tsbEl.style?.setProperty?.("--topic-dot", `var(--topic-dot-${meta.tone})`);
    }
    if (tsbTitleBtn) {
      setItem(tsbTitleBtn, editing, meta.title);
      tsbTitleBtn.classList?.toggle?.("is-renameable", canRename);
      const tip = canRename ? tx(meta.isNamed ? "topic.clickRenameTitle" : "topic.nameTitle") : meta.title;
      if (tsbTitleBtn.title !== tip) tsbTitleBtn.title = tip;
    }
    setItem(tsbRenameForm, !editing);
    if (!editing) setItem(tsbRenameErrEl, true, "");
    const hasPin = meta.isNamed, hasClose = meta.isNamed && !globalThis.__collieDemo;
    setItem(tsbMoreBtn, !(hasPin || canRename || hasClose));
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
  function resolveFilteredSuperEntries(knownEntries, knownThreadInfo) {
    if (!activeThreadRoot) return null;
    syncThreadTopicTail();
    const th = resolveActiveTopicThread(knownThreadInfo || computeReplyThreads(knownEntries || allKnownEntries())), picked = new Map(), order = [];
    const push = (e) => { if (!e || (e.id && isPendingChatDelete(e.id))) return; const k = entryKey(e); if (k && !picked.has(k)) { picked.set(k, e); order.push(e); } };
    for (const e of (th?.list || [])) push(e);
    const tk = th?.topicKey || normalizeTopicKey(_topicFilterFallbackTopic), ids = new Set([...(th?.entryIDs || []), ...order.map((e) => e?.id).filter(Boolean)]);
    for (const ps of (pendingSays || [])) {
      if (ps && ((tk && normalizeTopicKey(ps.topic) === tk) || (ps.re?.entry && (ids.has(ps.re.entry) || ps.re.entry === activeThreadRoot)))) { push(ps); if (ps.id) ids.add(ps.id); }
    }
    const wks = new Set(th?.workers || []), wBy = getWorkerLookup().byName, minN = entryIdNum(order[0]?.id), maxN = entryIdNum(order.at(-1)?.id);
    for (const e of (knownEntries || [])) {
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
    const missId = !tdLoadingRoot && !tdPageBusy && /^e\d+$/.test(th?.latest?.id || "") && !picked.has(th.latest.id) ? th.latest.id : "";
    if (missId && !tdRootFetchTried.has(`${activeThreadRoot}|${missId}`)) {
      const s = tdOpenSeq, r = activeThreadRoot;
      Promise.resolve().then(() => { if (s === tdOpenSeq && activeThreadRoot === r) ensureTopicSliceLoaded(r, "", missId, s, { defaultBottom: true }); });
    }
    return { th, entries: order };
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
    if (topic?.has_newer == null) return;
    const key = normalizeTopicKey(topic.topic), last = entryIdNum(topic.latest_id);
    const match = (t) => key && t.topic ? normalizeTopicKey(t.topic) === key : (t.root_id === topic.root_id || t.entry_ids?.includes(topic.latest_id));
    const live = sup.topics?.find(match) || sup.threads?.find(match);
    if (!live || entryIdNum(live.latest_id) <= last) return;
    const next = { ...topic, latest_id: live.latest_id, latest_at: live.latest_at, latest_role: live.latest_role, ...(live.preview ? { preview: live.preview } : {}), has_newer: true };
    const byId = new Map((sup.entries || []).map((e) => [e.id, e]));
    if (topic.totalUnknown || !(live.entry_ids?.includes(topic.latest_id) && live.entry_ids.includes(live.latest_id) && (!sup.earlier || byId.has(topic.latest_id)))) {
      _threadTopicDetail.topic = { ...next, totalUnknown: true }; return;
    }
    const ids = [...new Set(live.entry_ids)].filter((id) => entryIdNum(id) > last).sort((a, b) => entryIdNum(a) - entryIdNum(b));
    next.total_count += ids.length; next.reply_count = next.total_count - 1;
    if (!topic.has_newer && ids.every((id) => byId.has(id))) {
      Object.assign(next, { has_newer: false, entry_ids: topic.entry_ids.concat(ids), parent_ids: { ...topic.parent_ids, ...live.parent_ids }, worker_reports: { ...topic.worker_reports, ...live.worker_reports } });
      mergeTdEntries(ids.map((id) => byId.get(id)), next.entry_ids);
    }
    _threadTopicDetail.topic = next;
  }
  async function fetchThreadTopic(key, value, stillCurrent, direction = "", fetchOpts = null) {
    if (!value) return null;
    const revision = sup.chat_revision || 0, ids = activeThreadTopic()?.entry_ids;
    const page = direction ? `&${direction}=${encodeURIComponent(direction === "before" ? ids?.[0] : ids?.at(-1))}` : "";
    const result = await api(`/api/super/topics/view?${key}=${encodeURIComponent(value)}${page}${!direction && fetchOpts?.tail ? "&tail=1" : ""}`);
    if (!stillCurrent() || revision !== (sup.chat_revision || 0) || !result?.topic?.root_id) return null;
    const prevRoot = _threadTopicDetail?.topic?.root_id || "", topic = mergeThreadPage(direction ? activeThreadTopic() : null, result, direction);
    mergeTdEntries(result.entries, topic.entry_ids);
    _threadTopicDetail = { revision, topic };
    if (prevRoot && prevRoot !== topic.root_id) for (const k of [...tdRootFetchTried]) if (k.startsWith(prevRoot + "|")) tdRootFetchTried.delete(k);
    const mt = sup?.topics?.find?.((t) => t?.root_id === topic.root_id);
    if (mt && !topic.worker_links_trimmed) {
      if (topic.worker_links && typeof topic.worker_links === "object") mt.worker_links = { ...topic.worker_links, ...(mt.worker_links || {}) };
      if (topic.workers?.length) mt.workers = [...new Set([...topic.workers, ...(mt.workers || [])])];
      mt.worker_links_trimmed = false;
    }
    syncThreadTopicTail();
    return activeThreadTopic();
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
          const post = sc ? captureColliePos(sc) : snap;
          renderSuper({ noEnterAnim: true, earlierPrepend: dir === "before" && !tdPageError, ...(post ? { restore: post, once: true } : {}) });
        }
      }
    }
    return grew;
  }
  function maybeAutoLoadTopicPage(opts = {}) {
    if (!activeThreadRoot || view !== "collie" || tdPageBusy || tdLoadingRoot || (typeof isLayoutGliding === "function" && isLayoutGliding())) return false;
    const topic = activeThreadTopic(), dir = opts.direction;
    if (topic?.has_older == null || (dir !== "before" && dir !== "after") || !(dir === "before" ? topic.has_older : topic.has_newer) || tdPageError === dir || tdPageNoProgress === dir) return false;
    const sc = viewScroller("collie"), ch = typeof opts.ch === "number" ? opts.ch : (sc?.clientHeight || 0);
    if (!(ch > 0) || (!opts.ignoreCooldown && tdPageLastTriggerAt && (performance.now() - tdPageLastTriggerAt) < TD_AUTO_PAGE_COOLDOWN_MS)) return false;
    const sh = typeof opts.sh === "number" ? opts.sh : (sc?.scrollHeight || 0), st = typeof opts.st === "number" ? opts.st : (sc?.scrollTop || 0);
    const maxR = Math.max(0, sh - ch), edge = Math.min(Math.max(360, Math.round(ch * 0.85)), Math.max(40, Math.floor(maxR * 0.45)));
    if ((dir === "before" ? st : Math.max(0, maxR - st)) > edge && maxR > 24) return false;
    loadThreadPage(dir, { auto: true });
    return true;
  }
  function focusEntryInTopicStage(focusId) {
    const box = focusId && view === "collie" ? $("#super-thread") : null;
    if (!box?.parentElement) return false;
    const id = typeof CSS?.escape === "function" ? CSS.escape(focusId) : focusId;
    const target = box.querySelector(`.msg[data-id="${id}"], .event[data-id="${id}"]`);
    if (!target) return false;
    const row = target.closest?.(".say, .mine") || target;
    if (typeof row.scrollIntoView === "function") { markProgrammaticScroll(240); row.scrollIntoView({ block: "center", behavior: "auto" }); }
    target.classList?.add?.("flash", "is-flash-soft");
    flashEntry = { id: focusId, until: Date.now() + 1400, soft: true, sourceId: "" };
    setTimeout(() => target.classList?.remove?.("flash", "is-flash-soft"), 1400);
    return true;
  }
  function ensureTopicSliceLoaded(rootId, focusMsgId, anchorId, seq, opts = {}, knownInfo = null) {
    const th = resolveThread(knownInfo || computeReplyThreads(allKnownEntries()), rootId, anchorId || rootId);
    const hasMissing = !th || !th.list?.length || !!th.missingRoot || !!th.workerLinksTrimmed || ((th.totalCount || 0) > th.list.length)
      || (Array.isArray(th.entryIDs) && th.list.length < th.entryIDs.length)
      || [th.latest?.id, focusMsgId].some((id) => /^e\d+$/.test(id || "") && !th.list.some((m) => m?.id === id));
    if (!hasMissing || opts._loaded || tdLoadingRoot) return false;
    const fetchKey = [focusMsgId, anchorId, rootId].find((x) => /^e\d+$/.test(x || "")) || "", triedKey = `${rootId}|${fetchKey || _topicFilterFallbackTopic}`;
    if (!opts.forceFetch && tdRootFetchTried.has(triedKey)) return false;
    tdRootFetchTried.add(triedKey);
    const cur = () => seq === tdOpenSeq && activeThreadRoot === rootId, cold = !!opts._cold;
    const draw = (extra, anim) => { if (view === "collie") { renderSuper({ force: true, noEnterAnim: true, ...extra }); if (anim && opts._cls) gmIn($("#super-thread"), opts._cls, 1, opts._dur); } };
    if (cold) {
      if (tdColdTimer > 0) clearTimeout(tdColdTimer);
      tdColdTimer = setTimeout(() => { tdColdTimer = -1; if (cur()) { tdLoadingRoot = true; draw({ scrollBottom: opts.defaultBottom !== false && !focusMsgId }, true); } }, 80);
    } else { tdLoadingRoot = true; if (view === "collie") renderSuper({ noEnterAnim: true }); }
    (async () => {
      try {
        const fo = opts.defaultBottom && !focusMsgId ? { tail: true } : null;
        const fetched = fetchKey ? await fetchThreadTopic("entry", fetchKey, cur, "", fo) : (_topicFilterFallbackTopic ? await fetchThreadTopic("topic", _topicFilterFallbackTopic, cur, "", fo) : null);
        if (cur() && fetched?.root_id && fetched.root_id !== activeThreadRoot) { activeThreadRoot = fetched.root_id; syncTopicFilterHash(activeThreadRoot); }
      } catch { if (cur()) tdPageError = "before"; }
      finally {
        if (seq === tdOpenSeq) {
          const shown = cold && tdColdTimer < 0;
          if (tdColdTimer > 0) clearTimeout(tdColdTimer);
          tdColdTimer = 0; tdLoadingRoot = false;
          if (activeThreadRoot && view === "collie") {
            syncTopicStageUI();
            const sc = shown && !focusMsgId ? viewScroller("collie") : null;
            const snap = sc && sc.scrollTop > 0 && !isCollieNearBottom(sc) ? captureColliePos(sc) : null;
            draw(focusMsgId ? {} : snap ? { restore: snap, once: true } : { scrollBottom: opts.defaultBottom !== false }, cold && !shown && !opts.immediate);
            if (focusMsgId) focusEntryInTopicStage(focusMsgId);
          }
        }
      }
    })();
    return true;
  }
  function enterTopicFilter(rootId, focusMsgId = "", anchorId = "", opts = {}) {
    if (!rootId) return;
    const prev = activeThreadRoot, sc = view === "collie" ? viewScroller("collie") : null;
    if (!prev && sc && sc.clientHeight > 0 && !opts.skipSaveMainPos) _topicFilterSavedMainPos = captureColliePos(sc);
    clearStageTransient();
    const seq = ++tdOpenSeq;
    if (!opts._loaded) resetTopicPaging();
    else { tdLoadingRoot = false; tdPageBusy = tdPageError = tdPageNoProgress = ""; }
    const allEntries = allKnownEntries(), info = computeReplyThreads(allEntries);
    const focusRoot = focusMsgId ? (info.allMsgToRoot?.get(focusMsgId) || "") : "";
    const resolved = (focusRoot ? resolveThread(info, focusRoot, focusMsgId) : null) || resolveThread(info, rootId, anchorId || focusMsgId || rootId);
    if (focusMsgId && /^e\d+$/.test(focusMsgId) && !info.byId?.has(focusMsgId) && !opts._loaded && (sup.earlier || !resolved)) {
      fetchThreadTopic("entry", focusMsgId, () => seq === tdOpenSeq).then((fetched) => {
        if (seq === tdOpenSeq) enterTopicFilter(fetched?.root_id || rootId, focusMsgId, fetched?.latest_id || focusMsgId, { ...opts, _loaded: true, skipSaveMainPos: true });
      }).catch((err) => {
        if (seq !== tdOpenSeq) return;
        if (err?.status === 404 && opts.fallbackTopic) openTopicByTitle(opts.fallbackTopic, { fromSearch: !!opts.fromSearch, skipHash: !!opts.skipHash });
        else if (err?.message) toast?.(err.message, "attn", err?.toastOpts || null);
      });
      return;
    }
    const canonRoot = resolved?.rootId || rootId;
    const cls = prev === canonRoot ? "" : (prev ? "is-tf-swap" : "is-tf-enter"), dur = prev ? 170 : 200;
    activeThreadRoot = canonRoot;
    activeThreadAnchor = anchorId || focusMsgId || resolved?.latest?.id || canonRoot;
    _topicFilterFallbackTopic = cleanTopicText(opts.fallbackTopic || resolved?.topic || "");
    if (!opts.skipHash) syncTopicFilterHash(canonRoot);
    else _topicFilterHashSynced = location.hash.includes("topic=");
    if (resolved && typeof markTopicRead === "function") markTopicRead(resolved, null, { entries: allEntries, threadInfo: info });
    syncTopicStageUI(info); syncActiveThreadMarks(info);
    if (prev && prev !== canonRoot && !opts.immediate && tsbTitleBtn) gmIn(tsbTitleBtn, "is-tc-swap", 1, 150);
    const cold = view === "collie" && !opts.immediate;
    if (!(cold && ensureTopicSliceLoaded(canonRoot, focusMsgId, activeThreadAnchor, seq, { ...opts, _cold: true, _cls: cls, _dur: dur }, info))) {
      if (view === "collie") {
        if (typeof opts.restoreScrollTop === "number" && opts.restoreScrollTop >= 0) renderSuper({ force: true, noEnterAnim: true, restore: { atBottom: false, scrollTop: opts.restoreScrollTop }, once: true });
        else if (focusMsgId && !opts.defaultBottom) { renderSuper({ force: true, noEnterAnim: true }); if (!focusEntryInTopicStage(focusMsgId)) renderSuper({ force: true, noEnterAnim: true, scrollBottom: true }); }
        else renderSuper({ force: true, noEnterAnim: true, scrollBottom: true });
        if (cold && cls) gmIn($("#super-thread"), cls, 1, dur);
      }
      if (!cold) ensureTopicSliceLoaded(canonRoot, focusMsgId, activeThreadAnchor, seq, opts, info);
    }
    if (opts.focusInput && shouldAutoFocusInput()) focusNS($("#super-input"));
  }
  function exitTopicFilter(opts = {}) {
    if (!activeThreadRoot) return;
    tdOpenSeq++;
    clearStageTransient();
    flashEntry = { id: "", until: 0, soft: false, sourceId: "" };
    activeThreadRoot = null; activeThreadAnchor = _topicFilterFallbackTopic = "";
    resetTopicPaging(); tdEntries = []; tdRootFetchTried.clear();
    _topicInfoCache = _topicRenderKeyCache = null;
    if (!opts.skipHash) syncTopicFilterHash("");
    syncTopicStageUI();
    const savedMain = _topicFilterSavedMainPos; _topicFilterSavedMainPos = null;
    syncActiveThreadMarks(computeReplyThreads(allKnownEntries()));
    if (opts.rerender !== false && view === "collie") {
      renderSuper({ force: true, noEnterAnim: true, ...(savedMain && !savedMain.atBottom ? { restore: savedMain, once: true } : { scrollBottom: true }) });
      if (!opts.immediate) gmIn($("#super-thread"), "is-tf-exit", 1, 190);
    }
  }
  function openThreadDrawer(rootId, focusMsgId = "", anchorId = "", opts = {}) { return enterTopicFilter(rootId, focusMsgId, anchorId, opts); }
  function closeThreadDrawer(opts = {}) { return exitTopicFilter(opts); }
  async function openTopicByTitle(rawTopic, opts = {}) {
    const topic = topicDisp(rawTopic);
    if (!topic) return;
    const seq = ++tdOpenSeq, cur = () => seq === tdOpenSeq;
    clearStageTransient(); resetTopicPaging();
    try {
      const res = await fetchThreadTopic("topic", topic, cur, "", { tail: true });
      if (!cur() || !res) return;
      if (superSearchOpen) closeSuperSearchFn?.(false);
      if (!isWideNotesViewport()) DrawerShell.clearNotesOverlay({ sync: true });
      enterTopicFilter(res.root_id, "", res.latest_id, { _loaded: true, defaultBottom: true, fallbackTopic: topic, skipHash: !!opts.skipHash });
    } catch (err) {
      if (!cur()) return;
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
    const refresh = () => { syncPinnedTopicsFallbackFromState(); invalidateCollieThreadsMenu(); renderCollieThreadsMenu(); syncTopicStageUI(); };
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

  async function toggleTopicClosed(rawTopic, wantClosed) {
    const topic = cleanTopicText(rawTopic || ""), closed = !!wantClosed;
    if (!topic || topicCloseBusy || globalThis.__collieDemo) return false;
    topicCloseBusy = true; syncTopicStageUI();
    try {
      await api("/api/super/topics/close", { body: { topic, closed } });
      const tk = normalizeTopicKey(topic);
      for (const arr of [sup?.topics, sup?.threads]) if (Array.isArray(arr)) for (let i = 0; i < arr.length; i++) if (arr[i] && normalizeTopicKey(arr[i].topic) === tk) arr[i] = { ...arr[i], closed };
      if (_threadTopicDetail?.topic && normalizeTopicKey(_threadTopicDetail.topic.topic) === tk) _threadTopicDetail = { ..._threadTopicDetail, topic: { ..._threadTopicDetail.topic, closed } };
      _topicInfoCache = _topicRenderKeyCache = null;
      invalidateCollieThreadsMenu(); renderCollieThreadsMenu(); syncTopicStageUI();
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
    if (topicMergePending || tsbRenameState || nbRenameState || isTsbMoreOpen()) return true;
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
    if (prev.surface === "stage") focusNS(tsbRenameState && tsbTitleInput ? tsbTitleInput : tsbTitleBtn);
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
    _topicInfoCache = _topicRenderKeyCache = null;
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
    if (had && opts.restoreFocus) focusNS(tsbTitleBtn);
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
    if (opts.restoreFocus && st.rootId && typeof CSS?.escape === "function") focusNS(thPopList?.querySelector?.(`.th-pop-item[data-th-pick="${CSS.escape(st.rootId)}"]`));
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
    tdTopicRevisionReload = null;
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

  // ── Header Topic Breadcrumb Event Wiring ──
  for (const el of [tsbExitBtn, tsbMobBackBtn]) el?.addEventListener("click", (e) => { e.preventDefault(); exitTopicFilter(); });
  tsbTitleBtn?.addEventListener("click", (e) => { e.preventDefault(); if (tsbTitleBtn.classList?.contains?.("is-renameable")) startStageTitleRename(); });
  if (tsbTitleInput && tsbRenameForm) wireTopicRenameInput(tsbTitleInput, tsbRenameForm, {
    surface: "stage", getCtx: () => tsbRenameState, isActive: () => !!tsbRenameState,
    onInput: () => updateStageRenameFeedback(validateTopicRenameValue(tsbTitleInput.value, tsbRenameState.fromTopic)),
    onCancel: cancelStageTitleRename,
  });
  if (tsbMoreList && !_tsbHasNativeFocusGroup) {
    tsbMoreList.setAttribute("role", "menu");
    for (const btn of tsbMoreList.querySelectorAll(".tsb-more-item")) btn.setAttribute("role", "menuitem");
    tsbMoreList.addEventListener("keydown", (e) => {
      if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) return;
      const items = [...tsbMoreList.querySelectorAll(".tsb-more-item:not([hidden]):not(:disabled)")];
      if (!items.length) return;
      e.preventDefault();
      const idx = items.indexOf(document.activeElement);
      focusNS(items[e.key === "Home" ? 0 : e.key === "End" ? items.length - 1 : (idx + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]);
    });
  }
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
  });
  $("#super-thread")?.addEventListener("click", (e) => {
    const dir = activeThreadRoot ? e.target?.closest?.("[data-topic-page]")?.dataset?.topicPage : "";
    if (dir === "before" || dir === "after") { stopEv(e); loadThreadPage(dir, { auto: false }); }
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key !== "Escape" || ev.defaultPrevented || ev.isComposing || ev.keyCode === 229) return;
    const close = isTsbMoreOpen() ? closeTsbMoreMenu : topicMergePending ? dismissTopicMergeBar : tsbRenameState ? cancelStageTitleRename : nbRenameState ? cancelNotesTopicRename : null;
    if (close) { ev.preventDefault(); close({ restoreFocus: true }); return; }
    if (view !== "collie" || !activeThreadRoot) return;
    if (document.querySelector?.("dialog[open]") || isTopicRenameOrMergeActive()
      || superSearchOpen || pickOpen || dirCtx || chpOpen || sideOverlayOpen || openInlineDecisionId
      || (typeof isSuperCiteSuggestOpen === "function" && isSuperCiteSuggestOpen())
      || (notesOpen && typeof isWideNotesViewport === "function" && !isWideNotesViewport())
      || activeWorkerKey || $("#app")?.classList?.contains("has-worker") || $("#app")?.classList?.contains("has-file")
      || ($("#file-view") && !$("#file-view").hidden)) return;
    ev.preventDefault();
    exitTopicFilter();
  });
