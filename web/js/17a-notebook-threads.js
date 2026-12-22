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
    const curRoot = activeThreadRoot || "";
    const box = $("#super-thread");
    if (box && (_lastMarkedGen !== superDomGen || _lastMarkedRoot !== curRoot)) {
      const hadPrevRoot = !!_lastMarkedRoot;
      _lastMarkedGen = superDomGen;
      _lastMarkedRoot = curRoot;
      if (hadPrevRoot) {
        for (const btn of box.querySelectorAll(".re[data-open-thread].active, .focus-btn.active")) {
          if (!curRoot || btn.dataset.openThread !== curRoot) {
            btn.classList.remove("active");
            btn.setAttribute("aria-expanded", "false");
          }
        }
      }
      if (curRoot) {
        const escRoot = CSS.escape(curRoot);
        for (const btn of box.querySelectorAll(`.re[data-open-thread="${escRoot}"], .focus-btn[data-open-thread="${escRoot}"]`)) {
          btn.classList.add("active");
          btn.setAttribute("aria-expanded", "true");
        }
      }
    }
    const sideKey = view === "collie" ? curRoot : "";
    if (_lastSideMarkedKey !== sideKey) {
      _lastSideMarkedKey = sideKey;
      for (const btn of document.querySelectorAll(".item-th-btn.active")) {
        if (!sideKey || btn.dataset.agentThread !== sideKey) {
          btn.classList.remove("active");
          btn.setAttribute("aria-expanded", "false");
        }
      }
      if (sideKey) {
        const escSide = CSS.escape(sideKey);
        for (const btn of document.querySelectorAll(`.item-th-btn[data-agent-thread="${escSide}"]`)) {
          btn.classList.add("active");
          btn.setAttribute("aria-expanded", "true");
        }
      }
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
  var _nbTopicStuckRows = 0, _nbTopicPendingRows = 0, _nbTopicUnreadRows = 0, nbRenameState = null;
  function syncNotebookPendingIndicators(unifiedTotalOverride = null, blockedCountOverride = null) {
    const total = unifiedTotalOverride === null ? unifiedPendingCount() : Math.max(0, Number(unifiedTotalOverride) || 0);
    const stuckAgents = blockedCountOverride === null
      ? (state.agents || []).filter((a) => isAgentPendingAskVisible(a) || (!a.ended && a.status === "error")).length
      : Math.max(0, Number(blockedCountOverride) || 0);
    const action = blockedCountOverride === null
      ? unifiedActionPendingCount()
      : Math.max(0, Number(blockedCountOverride) || 0) + activePending().length;
    const stuckCount = Math.max(_nbTopicStuckRows, stuckAgents);
    const hasStuck = stuckCount > 0;
    const hasPending = _nbTopicPendingRows > 0 || action > 0;
    const hasAttention = hasStuck || hasPending || _nbTopicUnreadRows > 0;
    const unreadOnly = !hasStuck && !hasPending && _nbTopicUnreadRows > 0;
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
      else if ("pendingCount" in nbBtn.dataset) delete nbBtn.dataset.pendingCount;
      const baseLabel = tx("collie.notes");
      const nextAria = hasStuck ? tx("notes.btnStuckCountAria", "", { label: baseLabel, n: stuckCount })
        : hasPending ? tx("notes.btnPendingCountAria", "", { label: baseLabel, n: Math.max(total, _nbTopicPendingRows) })
          : _nbTopicUnreadRows > 0 ? tx("notes.btnUnreadAria", "", { label: baseLabel }) : baseLabel;
      if (nbBtn.getAttribute("aria-label") !== nextAria) nbBtn.setAttribute("aria-label", nextAria);
    }
  }
  function collectNotebookTopicRows(now = Date.now(), pre = null) {
    const recentMs = 30 * 60 * 1000;
    const topics = pre?.topics || sup.topics || [];
    const workerByName = pre?.workerByName || getWorkerLookup().byName;
    const agentByName = pre?.agentByName || getAgentByName();
    const resolveTopicActiveWorkers = (names) => {
      if (!Array.isArray(names) || !names.length) return [];
      const out = [];
      for (const rawName of names) {
        const name = String(rawName || "").trim();
        if (!name) continue;
        const w = workerByName.get(name);
        const a = agentByName.get(name);
        const status = a ? effectiveAgentStatus(a) : (w ? workerStatus(w) : "working");
        const label = w?.label || a?.label || "";
        out.push({ name, label, status, ended: false });
      }
      return out;
    };
    const pendingById = pre?.pendingById || new Map(activePending().map((p) => [p.id, pendingKindOf(p)]));
    const supPendingIds = new Set((sup.pending || []).map((p) => p?.id).filter(Boolean));
    const entriesForPending = pendingSays.length ? chatEntries() : sup.entries;
    const isTopicPendingIdOpen = (id) => {
      if (!id || isPendingChatDelete(id)) return false;
      if (supPendingIds.has(id)) return pendingById.has(id);
      return !optimisticallyResolved(id, entriesForPending);
    };
    const routerHealthKey = pre?.routerHealthKey ?? (isHubDisconnected() ? "offline" : String(sup.router?.health || ""));
    const allRows = [];
    const pinSet = serverPinnedTopicKeySet();
    const empty = new Map();
    let nextExpireAt = 0;
    for (const topic of topics) {
      if (!topic?.root_id || isPendingChatDelete(topic.latest_id || topic.root_id)) continue;
      const th = topicThread(topic, empty);
      const isClosed = !!topic.closed;
      const unread = !isClosed && isTopicVisuallyUnread(th, topic);
      let pendingKind = isClosed ? "" : (topic.pending_kind || ""), pendingTargetId = isClosed ? "" : (topic.focus_id || "");
      if (!isClosed && (topic.stuck || !pendingTargetId || !isTopicPendingIdOpen(pendingTargetId))) {
        // Select the next published decision if this one was just resolved locally.
        pendingKind = pendingTargetId = "";
        for (const id of topic.pending_ids || []) {
          if (!isTopicPendingIdOpen(id)) continue;
          const kind = pendingById.get(id) || topic.pending_kind || "check";
          if (pendingKind === "opt" && kind !== "opt") continue;
          pendingKind = kind;
          pendingTargetId = id;
        }
      }
      const pending = !!pendingKind;
      const isPinned = isTopicRowPinned(th, topic, pinSet);
      const hasBlockedWorker = !!topic.stuck;
      const activeWorkers = resolveTopicActiveWorkers(topic.active_workers);
      const hasActiveWorker = activeWorkers.length > 0;
      const hasCollieBusy = !!topic.router_busy;
      const waitingTimerNextRun = validWaitingTimerTime(topic.waiting_timer_next_run);
      const hasWaitingTimer = !!topic.has_waiting_timer && !!waitingTimerNextRun;
      const hasTopic = th.totalCount >= 2 || !!th.topic;
      const inProgress = hasActiveWorker || pending || (hasCollieBusy && hasTopic) || hasWaitingTimer;
      const progress = topic.progress;
      const isStub = th.totalCount < 3 && !inProgress && !progress;
      if (isStub && !unread && !th.topic && !isPinned) continue;
      const latestAt = toValidTs(th.latest?.at);
      const recent = !isClosed && !isStub && latestAt > 0 && now - latestAt <= recentMs;
      if (recent) {
        const expiry = latestAt + recentMs;
        nextExpireAt = Math.min(nextExpireAt || expiry, expiry);
      }
      const tier = hasBlockedWorker ? 0 : pending ? 1 : hasActiveWorker || hasCollieBusy ? 2
        : unread && !isStub ? 3 : unread ? 3.5 : hasWaitingTimer ? 4
          : progress && progress.done < progress.total ? 5 : recent ? 5.5 : progress ? 6 : isStub ? 8 : 7;
      allRows.push({ th, tier, isClosed, isPinned, isStub, pending, pendingKind, unread, hasCollieBusy,
        hasBlockedWorker, hasActiveWorker, activeWorkers, hasWaitingTimer, waitingTimerNextRun, latestAt,
        isRecentlyActive: recent, inProgress, progress,
        urgentTargetId: (hasBlockedWorker ? topic.focus_id : pendingTargetId) || th.latest.id || th.rootId,
      });
    }
    // A legacy pin can outlive the message window. Resolve it when opened.
    const coveredPins = new Set(allRows.flatMap((r) => topicCandidatePinKeys(r.th)));
    for (const pin of computeEffectivePinnedTopicsRecords()) {
      const keys = extractPinnedTopicKeys(pin);
      if (keys.some((key) => coveredPins.has(key))) continue;
      const title = cleanTopicText(extractPinnedTopicDisplay(pin));
      if (!title) continue;
      const th = { rootId: pin.root_id || "", topic: title, topicKey: normalizeTopicKey(title),
        title, fullTitle: title, latest: { id: pin.root_id || "" }, _pinKey: keys[0] };
      allRows.push({ th, tier: 7, isPinned: true, pinnedFallback: true });
    }
    allRows.sort((a, b) => Number(b.isPinned && !b.isClosed) - Number(a.isPinned && !a.isClosed)
      || Number(a.isClosed) - Number(b.isClosed)
      || a.tier - b.tier
      || (b.latestAt || 0) - (a.latestAt || 0)
      || entryIdNum(b.th.latest?.id) - entryIdNum(a.th.latest?.id));
    const isActive = (r) => r.isPinned || r.inProgress || r.progress || r.unread || r.isRecentlyActive;
    const isActiveOpen = (r) => !r.isClosed && isActive(r);
    const activeRows = allRows.filter(isActiveOpen);
    const inactiveRows = allRows.filter((r) => !isActiveOpen(r));
    const pinnedActive = activeRows.filter((r) => r.isPinned);
    const unpinnedActive = activeRows.filter((r) => !r.isPinned);
    const shownActive = [...pinnedActive, ...unpinnedActive.slice(0, 20)];
    const shownInactive = inactiveRows.slice(0, Math.max(0, 30 - Math.min(20, shownActive.length)));
    return { allRows, activeRows, inactiveRows, shownActive, shownInactive, routerHealthKey, nextExpireAt };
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
    const collieCue = (hasCollieBusy && !urgentCue) ? (collieBusyTone === "stuck" ? { kind: "collie-stuck", label: tx("notes.collieStuckCue") } : collieBusyTone === "slow" ? { kind: "collie-slow", label: tx("notes.collieSlowCue") } : null) : null;
    const cue = urgentCue || collieCue || (unreadCueActive ? { kind: "unread", label: tx("notes.unreadCue") } : null);
    const cleanRowTopic = cleanNotebookTitle(th.topic || (th._pinKey ? th.title : "")), dispTitle = cleanNotebookTitle(th.title) || cleanTopicText(th.title) || tx("drawer.threadTitle");
    return { dotCls, collieBusyTone, urgentCue, unreadCueActive, waitingCueActive, cue, cleanRowTopic, dispTitle };
  }
  function renderCollieThreadsMenu(threadInfo, allEntries) {
    if (!thPopList) return;
    const now = Date.now();
    const topics = sup.topics || [];
    const { byName: workerByName } = getWorkerLookup();
    const agentByName = getAgentByName();
    const pendingById = new Map(activePending().map((p) => [p.id, pendingKindOf(p)]));
    const localPendingResKey = [
      dismissedLocal.size ? [...dismissedLocal].join(",") : "",
      pickedReplyOpts.size ? [...pickedReplyOpts.keys()].join(",") : "",
      pendingSays.length ? String(pendingSays[pendingSays.length - 1]?._localId || pendingSays.length) : "",
    ].join(";");
    const pendingKey = [...pendingById].map(([id, kind]) => id + ":" + kind).join(",") + "|" + localPendingResKey;
    const activeWorkersKey = topics.map((t) => (t?.active_workers || []).map((n) => {
      const w = workerByName.get(n);
      const a = agentByName.get(n);
      return `${n}:${w?.label || a?.label || ""}:${a ? effectiveAgentStatus(a) : (w ? workerStatus(w) : "")}`;
    }).join(",")).join(";");
    const routerHealthKey = isHubDisconnected() ? "offline" : String(sup.router?.health || "");
    const rowsKey = [topicRenderKey(), pendingKey, activeWorkersKey, pendingChatDeleteSig(), pinnedTopicsFingerprint(),
      readCursorId, serverReadCursorId, _sessionReadGen, activeThreadRoot, curLang(), identityProfile.rev, routerHealthKey].join("|");
    if (_nextTopicRecentExpireAt && now > _nextTopicRecentExpireAt) invalidateCollieThreadsMenu({ keepDomSig: true });
    const nbColdLoading = isNotebookColdLoading();
    const input = rowsKey + "|" + dayBounds() + "|" + nbColdLoading + "|" + (sup.earlier ? 1 : 0);
    if (input === _thPopInputSig) return;
    _thPopInputSig = input;

    const { allRows, activeRows, inactiveRows, shownActive, shownInactive, nextExpireAt } = collectNotebookTopicRows(now, { topics, workerByName, agentByName, pendingById, routerHealthKey });
    _nextTopicRecentExpireAt = nextExpireAt;
    const thCntEl = $("#np-threads-cnt");
    const nextThCnt = activeRows.length > 0 ? String(activeRows.length) : "";
    const stuckRowsCount = activeRows.filter((r) => r.hasBlockedWorker).length;
    const pendingRowsCount = activeRows.filter((r) => r.pending).length;
    const unreadRowsCount = activeRows.filter((r) => r.unread).length;
    _hasAnyTopicUnread = unreadRowsCount > 0;
    _nbTopicStuckRows = stuckRowsCount;
    _nbTopicPendingRows = pendingRowsCount;
    _nbTopicUnreadRows = unreadRowsCount;
    const rowSigOf = ({ th, ...row }) => [th.rootId, th.title, th.fullTitle, th.topic, th.preview, th.latest, row];
    // Stable DOM signature: intentionally excludes notesExpanded so CSS 0fr -> 1fr runs without DOM rebuild.
    const sig = JSON.stringify([
      curLang(),
      identityProfile.rev,
      routerHealthKey,
      dayBounds(),
      activeThreadRoot || "",
      allRows.length,
      activeRows.length,
      nbColdLoading ? 1 : 0,
      sup.earlier ? 1 : 0,
      shownActive.map(rowSigOf),
      shownInactive.map(rowSigOf),
    ]);
    if (sig === thPopSig) {
      if (thCntEl && thCntEl.textContent !== nextThCnt) thCntEl.textContent = nextThCnt;
      syncNotebookPendingIndicators();
      syncNotebookExpanded();
      return;
    }
    if (nbRenameState) {
      if (nbRenameState.input && nbRenameState.input.isConnected === false) {
        nbRenameState = null;
      } else {
        if (thCntEl && thCntEl.textContent !== nextThCnt) thCntEl.textContent = nextThCnt;
        syncNotebookPendingIndicators();
        syncNotebookExpanded();
        return;
      }
    }
    // Only take a FLIP layout snapshot when row count / preview / worker-sub geometry actually changed;
    // pure badge/dot/active state flips keep identical list height and avoid two forced style recalcs.
    const layoutSig = `${allRows.length > 0 ? 1 : 0}|${nbColdLoading ? 1 : 0}|${shownActive.length}|${shownInactive.length}|${shownActive.map((r) => `${((r.hasBlockedWorker || r.pending) && r.th?.preview) || (!r.isClosed && r.progress?.current) ? 1 : 0}:${r.activeWorkers?.length ? 1 : 0}`).join(",")}`;
    const geometryChanged = !!thPopSig && layoutSig !== _lastThPopLayoutSig;
    const done = geometryChanged && sidePaneActiveMode === "threads" && gmNotes();
    _lastThPopLayoutSig = layoutSig;
    if (thCntEl && thCntEl.textContent !== nextThCnt) thCntEl.textContent = nextThCnt;
    syncNotebookPendingIndicators();
    thPopSig = sig;
    if (!allRows.length) {
      _npHasExtraThreads = false;
      const earlierBtnHtml = !nbColdLoading && sup.earlier
        ? `<div class="np-fold np-fold-more" style="--stagger: 50ms"><div class="np-fold-inner"><button type="button" class="np-th-search-more is-solo" data-th-search><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="6.5"/><path d="M16 16l4.2 4.2"/></svg><span>${esc(tx("notes.searchHistoryTopicsEllipsis"))}</span></button></div></div>`
        : "";
      thPopList.innerHTML = (nbColdLoading
        ? '<div class="np-skel-row" aria-hidden="true"><span class="np-skel-bar" style="--skel-w:74%"></span></div>'
        : `<div class="np-empty" role="status">${esc(tx("notes.emptyThreads"))}</div>`) + earlierBtnHtml;
      _npDomGen++;
      syncNotebookExpanded();
      if (done) done();
      return;
    }
    const renderRow = (r, foldPreview) => {
      const { th, isClosed, isPinned, isStub, pending, pendingKind, urgentTargetId, unread,
        hasActiveWorker, activeWorkers, hasBlockedWorker, hasCollieBusy, hasWaitingTimer, waitingTimerNextRun,
        inProgress, pinnedFallback, progress } = r;
      const isAct = !!th.rootId && activeThreadRoot === th.rootId, stuck = !!hasBlockedWorker;
      const waitingNextText = hasWaitingTimer && waitingTimerNextRun ? when(waitingTimerNextRun) : "";
      const vis = notebookTopicRowVisual(r, routerHealthKey);
      const { dotCls, collieBusyTone, urgentCue, unreadCueActive, waitingCueActive, cleanRowTopic, dispTitle } = vis;
      const idName = identityDisplayName();
      const cue = vis.cue || (waitingCueActive
        ? { kind: "waiting", label: waitingNextText ? tx("notes.waitingAtCue", "", { time: waitingNextText }) : tx("notes.waitingCue") }
        : null);
      const srPrefix = urgentCue
        ? urgentCue.prefix
        : hasCollieBusy
          ? tx(collieBusyTone === "stuck" ? "notes.collieStuckPrefix" : collieBusyTone === "slow" ? "notes.collieSlowPrefix" : "notes.collieBusyPrefix", "", { name: idName })
          : unreadCueActive
            ? tx("notes.unreadPrefix")
            : waitingCueActive
              ? (waitingNextText ? tx("notes.waitingAtPrefix", "", { time: waitingNextText }) : tx("notes.waitingPrefix"))
              : "";
      const hasProgress = !!(progress && progress.total > 0);
      const taskRingState = (hasActiveWorker || hasCollieBusy || (progress?.doing || 0) > 0) ? "active" : "idle";
      const showProgressRing = !!(hasProgress && !isClosed && !stuck && !pending && !unreadCueActive && collieBusyTone !== "stuck");
      const leadHtml = showProgressRing
        ? `<span class="th-pop-dot np-task-compact-dot${dotCls ? " " + dotCls : ""}" aria-hidden="true"></span>${taskRingSVG(progress.done || 0, progress.doing || 0, progress.total, taskRingState, hasActiveWorker)}${srPrefix ? `<span class="visually-hidden">${esc(srPrefix)}</span>` : ""}`
        : `<span class="th-pop-dot${dotCls ? " " + dotCls : ""}" aria-hidden="true"></span>${srPrefix ? `<span class="visually-hidden">${esc(srPrefix)}</span>` : ""}`;
      const dispFullTitle = cleanNotebookTitle(th.fullTitle) || dispTitle;
      const stepStatText = hasProgress ? `${progress.done}/${progress.total}` : "";
      const rowAt = toValidTs(r.latestAt) || toValidTs(th.latest?.at);
      const crossDayDate = formatSubtleDayLabel(rowAt, { hideToday: true });
      const fullDateTip = rowAt ? fullTime(rowAt) : "";
      const dateHtml = crossDayDate
        ? `<time class="th-pop-date" datetime="${esc(new Date(rowAt).toISOString())}" title="${esc(fullDateTip)}">${esc(crossDayDate)}</time>`
        : "";
      const tail = [
        cue ? `<span class="th-pop-cue is-${cue.kind}" aria-hidden="true">${esc(cue.label)}</span>` : "",
        stepStatText ? `<span class="th-pop-cue is-stat" aria-hidden="true">${esc(stepStatText)}</span>` : dateHtml,
      ].filter(Boolean);
      const cueHtml = tail.length > 1 ? `<span class="th-tail">${tail.join("")}</span>` : (tail[0] || "");
      let workerSubHtml = "";
      const primaryActiveWorker = (Array.isArray(activeWorkers) && activeWorkers.length > 0)
        ? (activeWorkers.find(isWorkerStuckStatus) || activeWorkers[0])
        : null;
      if (primaryActiveWorker?.name) {
        const pw = primaryActiveWorker;
        const extraWorkers = Math.max(0, activeWorkers.length - 1);
        const wkLabel = cleanNotebookTitle(pw.label);
        const wkDisp = wkLabel || stripNotebookInternalPrefix(pw.name) || pw.name;
        const wkBase = wkLabel && wkLabel !== pw.name ? `${wkLabel} (${pw.name})` : wkDisp;
        const wkExtraTip = extraWorkers > 0 ? ` (+${extraWorkers})` : "";
        const wkTitle = `${wkBase}${wkExtraTip} · ${tx("notes.workerRunDetailsTitle")}`;
        const moreWkHtml = extraWorkers > 0 ? `<span class="th-wk-sub-more" aria-hidden="true">+${extraWorkers}</span>` : "";
        workerSubHtml = `<button type="button" class="th-wk-sub" data-th-worker="${esc(pw.name)}" data-np-title="${esc(dispTitle)}" title="${esc(wkTitle)}"><span class="th-pop-dot is-worker${isWorkerStuckStatus(pw) ? " is-stuck" : ""}" aria-hidden="true"></span><span class="th-wk-sub-txt">${esc(wkDisp)}</span>${moreWkHtml}</button>`;
      }
      const showPreview = (stuck || pending) && !!th.preview;
      const progCurrent = (!showPreview && !isClosed && progress?.current) ? String(progress.current).trim() : "";
      const previewInner = showPreview
        ? `<div class="th-pop-preview" title="${esc(th.preview)}">${esc(th.preview)}</div>`
        : progCurrent
          ? `<div class="th-pop-preview is-progress" title="${esc(progCurrent)}">${esc(progCurrent)}</div>`
          : "";
      const previewHtml = previewInner ? (foldPreview ? `<div class="np-fold" style="--stagger: 35ms"><div class="np-fold-inner">${previewInner}</div></div>` : previewInner) : "";

      const canPin = !!cleanRowTopic;
      const pinKey = canPin ? normalizePinnedTopicKey(cleanRowTopic) : "";
      const pinTip = tx(isPinned ? "notes.unpinTopicTitle" : "notes.pinTopicTitle");
      const pinAria = tx(isPinned ? "notes.unpinTopic" : "notes.pinTopic");
      const pinBtnHtml = canPin
        ? `<button type="button" class="th-pin-btn${isPinned ? " is-pinned" : ""}" data-th-pin="${esc(pinKey)}" data-th-pin-root="${esc(th.rootId || "")}" data-th-pin-topic="${esc(cleanRowTopic)}" data-th-pin-title="${esc(dispTitle)}" aria-pressed="${isPinned ? "true" : "false"}" title="${esc(pinTip)}" aria-label="${esc(pinAria)}">${isPinned ? ICON_TOPIC_PIN_FILLED : ICON_TOPIC_PIN}</button>`
        : "";
      const canRename = !globalThis.__collieDemo && (!!cleanRowTopic || /^e\d+$/.test(th.rootId || ""));
      const renameLbl = tx(cleanRowTopic ? "topic.renameTitle" : "topic.nameTitle");
      const renameBtnHtml = canRename
        ? `<button type="button" class="th-rename-btn" data-th-rename="1" data-th-rename-root="${esc(th.rootId || "")}" data-th-rename-topic="${esc(cleanRowTopic)}" data-th-rename-title="${esc(dispTitle)}" title="${esc(renameLbl)}" aria-label="${esc(renameLbl)}">${ICON_EDIT_MINI}</button>`
        : "";
      // Alignment polish: place subtle pinned thumbtack AFTER the title so ALL topic titles align on the exact same left edge.
      const pinMarkHtml = isPinned ? `<span class="th-pin-mark" aria-hidden="true">${ICON_TOPIC_PIN_FILLED}</span>` : "";

      const cls = `th-pop-item${isAct ? " active" : ""}${stuck ? " is-stuck" : ""}${pending ? ` is-pending is-pending-${pendingKind}` : ""}${hasCollieBusy && !pending && !stuck ? " is-collie-busy" : ""}${unread && !pending && !stuck ? " is-unread" : ""}${waitingCueActive && !unread ? " is-waiting" : ""}${(!isClosed && (isPinned || inProgress || progress || unread)) ? " is-active" : " is-inactive"}${progress ? " has-task" : ""}`;
      const rowAttrs = `data-th-pick="${esc(th.rootId)}"${progress?.task_id ? ` data-np-task="${esc(progress.task_id)}"` : ""}`;
      const rowMetaAttrs = `${th.rootId ? ` data-th-latest="${esc(entryKey(th.latest))}" data-th-focus="${esc(urgentTargetId || entryKey(th.latest))}"` : ""}${stuck ? ' data-th-stuck="1"' : ""}${pending ? ` data-th-pending="1" data-th-pending-kind="${pendingKind}"` : ""}${hasCollieBusy ? ' data-th-collie-busy="1"' : ""}${hasWaitingTimer ? ' data-th-waiting="1"' : ""}${waitingTimerNextRun ? ` data-th-waiting-next="${esc(waitingTimerNextRun)}"` : ""}${unread ? ' data-th-unread="1"' : ""}${inProgress ? ' data-th-active="1"' : ""}${isStub ? ' data-th-stub="1"' : ""}${isClosed ? ' data-th-closed="1"' : ""}${isPinned ? ' data-th-pinned="1"' : ""}${pinnedFallback ? ' data-th-pinned-fallback="1"' : ""}${cleanRowTopic ? ` data-th-topic="${esc(cleanRowTopic)}"` : ""}`;
      const baseRowTitleTip = (pinnedFallback && !th.rootId)
        ? tx("notes.pinnedFallbackTip", "", { title: dispTitle })
        : dispFullTitle;
      const rowTitleTip = crossDayDate && fullDateTip ? `${baseRowTitleTip} · ${fullDateTip}` : baseRowTitleTip;

      return `<div class="th-card${progress ? " has-task" : ""}${isPinned ? " is-pinned" : ""}${workerSubHtml ? " has-worker-sub" : ""}" role="listitem">
        <div class="th-row-wrap${isAct ? " is-active" : ""}${isPinned ? " is-pinned" : ""}${!canPin ? " no-pin" : ""}${canRename ? " has-rename" : ""}">
          <button type="button" class="${cls}" ${rowAttrs}${rowMetaAttrs} title="${esc(rowTitleTip)}">
            <div class="th-pop-main${cueHtml ? " has-cue" : ""}">${leadHtml}<div class="th-title-box"><div class="th-pop-title">${esc(dispTitle)}</div>${pinMarkHtml}</div>${cueHtml}</div>
            ${previewHtml}
          </button>
          ${renameBtnHtml}
          ${pinBtnHtml}
        </div>
        ${workerSubHtml}
      </div>`;
    };
    const primaryActive = shownActive.slice(0, THREADS_COMPACT_ACTIVE);
    const extraActive = shownActive.slice(THREADS_COMPACT_ACTIVE);
    const hiddenTotal = extraActive.length + shownInactive.length;
    const moreLabel = extraActive.length > 0
      ? `+${extraActive.length}`
      : shownInactive.length > 0
        ? tx("notes.moreHistory", "+{n} 历史", { n: shownInactive.length })
        : "";
    const moreTitle = extraActive.length > 0
      ? (inactiveRows.length > 0
        ? tx("notes.moreThreadsActiveWithHistTitle", "", { active: activeRows.length, hist: inactiveRows.length })
        : tx("notes.moreThreadsActiveTitle", "", { n: activeRows.length }))
      : shownInactive.length > 0
        ? tx("notes.moreThreadsAllTitle", "", { all: allRows.length, hist: inactiveRows.length })
        : "";
    _npHasExtraThreads = hiddenTotal > 0;
    if (npThreadsMoreEl && moreLabel) {
      npThreadsMoreEl.textContent = moreLabel;
      npThreadsMoreEl.title = moreTitle;
    }
    const isQuietActiveRow = (r) => !r.isPinned && r.tier >= 5;
    const calmSplitIdx = shownActive.findIndex(isQuietActiveRow);
    const hasCalmSplit = calmSplitIdx > 0;
    const calmSepHtml = '<div class="np-th-calm-sep" role="separator" aria-hidden="true"></div>';
    const renderActiveSlice = (slice, startOffset) => {
      let html = "";
      for (let i = 0; i < slice.length; i++) {
        if (hasCalmSplit && startOffset + i === calmSplitIdx) html += calmSepHtml;
        html += renderRow(slice[i], true);
      }
      return html;
    };
    const activeRowsHtml = shownActive.length
      ? renderActiveSlice(primaryActive, 0) +
        (extraActive.length
          ? `<div class="np-fold np-fold-more" style="--stagger: 40ms"><div class="np-fold-inner"><div class="np-th-sublist">${renderActiveSlice(extraActive, THREADS_COMPACT_ACTIVE)}</div></div></div>`
          : "")
      : `<div class="np-empty" role="status">${esc(tx("notes.emptyActiveThreads", "暂无活跃话题"))}</div>`;
    const histLabel = tx("notes.historyThreads", "历史话题");
    const searchHistLabel = tx("notes.searchHistoryTopics");
    const searchIconSvg = '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="6.5"/><path d="M16 16l4.2 4.2"/></svg>';
    const hasMoreHistory = shownInactive.length < inactiveRows.length || !!sup.earlier;
    const moreHistBtnHtml = hasMoreHistory
      ? `<button type="button" class="np-th-search-more" data-th-search>${searchIconSvg}<span>${esc(tx("notes.searchMoreHistory"))}</span></button>`
      : "";
    const inactiveSecHtml = shownInactive.length
      ? `<div class="np-fold np-fold-more np-th-inactive-fold" style="--stagger: 50ms"><div class="np-fold-inner"><div class="np-th-sec-inactive${shownActive.length === 0 ? " is-solo" : ""}${inactiveThreadsOpen ? " is-open" : ""}"><div class="np-th-subhead"><button type="button" class="np-th-inactive-toggle" data-th-inactive-toggle aria-expanded="${inactiveThreadsOpen ? "true" : "false"}" aria-controls="np-th-inactive-list"><span class="np-th-inactive-label"><svg class="np-th-chev" viewBox="0 0 12 12" aria-hidden="true"><path d="M4.5 2.5L8 6l-3.5 3.5"/></svg><span class="np-sec-title" id="np-h-th-inactive">${esc(histLabel)}</span></span><span class="np-sub">${inactiveRows.length}</span></button><button type="button" class="np-th-search-btn" data-th-search title="${esc(searchHistLabel)}" aria-label="${esc(searchHistLabel)}">${searchIconSvg}</button></div><div class="np-th-inactive-body" id="np-th-inactive-list"${inactiveThreadsOpen ? "" : ' aria-hidden="true" inert'}><div class="np-th-inactive-body-inner"><div class="np-th-sublist">${shownInactive.map((r) => renderRow(r, false)).join("")}</div>${moreHistBtnHtml}</div></div></div></div></div>`
      : (sup.earlier
        ? `<div class="np-fold np-fold-more" style="--stagger: 50ms"><div class="np-fold-inner"><button type="button" class="np-th-search-more is-solo" data-th-search>${searchIconSvg}<span>${esc(tx("notes.searchHistoryTopicsEllipsis"))}</span></button></div></div>`
        : "");
    thPopList.innerHTML = activeRowsHtml + inactiveSecHtml;
    _npDomGen++;
    syncNotebookExpanded();
    if (done) done();
  }
  thPopList?.addEventListener("click", (e) => {
    if (e.target.closest(".th-inline-form")) return;
    const searchHistBtn = e.target.closest("[data-th-search]");
    if (searchHistBtn) {
      e.preventDefault();
      e.stopPropagation();
      if (typeof openSuperSearchForTopics === "function") openSuperSearchForTopics();
      return;
    }
    const renameBtn = e.target.closest("[data-th-rename]");
    if (renameBtn) {
      e.preventDefault();
      e.stopPropagation();
      startNotesTopicRename(renameBtn);
      return;
    }
    const pinBtn = e.target.closest("[data-th-pin]");
    if (pinBtn) {
      e.preventDefault();
      e.stopPropagation();
      toggleTopicPin(pinBtn.dataset.thPin, pinBtn.dataset.thPinRoot || "", pinBtn.dataset.thPinTopic || "", pinBtn.dataset.thPinTitle || "");
      return;
    }
    const toggleBtn = e.target.closest("[data-th-inactive-toggle]");
    if (toggleBtn) {
      e.preventDefault();
      e.stopPropagation();
      const willOpen = !inactiveThreadsOpen;
      const sec = toggleBtn.closest?.(".np-th-sec-inactive");
      const mutate = () => {
        inactiveThreadsOpen = willOpen;
        store.set("notesInactiveThreadsOpen", inactiveThreadsOpen);
        if (sec) sec.classList?.toggle("is-open", inactiveThreadsOpen);
        toggleBtn.setAttribute?.("aria-expanded", inactiveThreadsOpen ? "true" : "false");
        const body = sec?.querySelector?.(".np-th-inactive-body");
        if (body) {
          if ("inert" in body) body.inert = !inactiveThreadsOpen;
          body.setAttribute?.("aria-hidden", inactiveThreadsOpen ? "false" : "true");
        }
      };
      if (typeof runNotebookTransition === "function") {
        const inner = sec?.querySelector?.(".np-th-inactive-body-inner") || null;
        runNotebookTransition(mutate, {
          isCollapse: !willOpen,
          revealEl: willOpen ? inner : null,
          revealCls: "is-np-reveal",
        });
      } else {
        mutate();
        if (typeof scheduleNotebookScrollEdge === "function") scheduleNotebookScrollEdge();
      }
      return;
    }
    const wkSubBtn = e.target.closest("[data-th-worker]");
    if (wkSubBtn) {
      e.preventDefault();
      e.stopPropagation();
      const worker = wkSubBtn.dataset.thWorker || "";
      if (worker) {
        const taskTitle = wkSubBtn.dataset.npTitle || "";
        openFromNotebook((ret) => openWorkerDrawer({ worker, title: taskTitle, ...(ret ? { returnTo: ret } : {}) }));
      }
      return;
    }
    const item = e.target.closest("[data-th-pick]");
    if (!item) return;
    e.stopPropagation();
    const rootId = item.dataset.thPick;
    const rawRowTopic = item.dataset.thTopic || "";
    const rowTopic = cleanTopicText(typeof extractPinnedTopicDisplay === "function" ? extractPinnedTopicDisplay(rawRowTopic) : rawRowTopic);
    if (!rootId) {
      openPinnedFallbackTopic(rowTopic);
      return;
    }
    const latestId = item.dataset.thLatest || "";
    const coexist = isWideNotesViewport();
    if (!coexist) DrawerShell.clearNotesOverlay({ sync: true });
    enterTopicFilter(rootId, "", latestId, {
      defaultBottom: true,
      ...(rowTopic ? { fallbackTopic: rowTopic } : {}),
      ...(coexist ? { focusInput: false } : {}),
    });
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
        const cand = {
          rootId: t.root_id, focusId: link?.entry_id || t.latest_id || t.root_id,
          title: t.title || t.topic, topic: t.topic || "", list: [],
          topicMatch: !!link?.topic_match, totalCount: t.total_count, latestAt,
          lastMentionAt: toValidTs(link?.mention_at) || latestAt, structured: link ? !!link.structured : true,
        };
        if (!out.has(name)) out.set(name, []);
        out.get(name).push(cand);
      }
    }
    for (const [name, threads] of out) {
      threads.sort((a, b) => Number(b.topicMatch) - Number(a.topicMatch)
        || b.lastMentionAt - a.lastMentionAt || Number(b.structured) - Number(a.structured)
        || Number(b.totalCount >= 3) - Number(a.totalCount >= 3) || b.latestAt - a.latestAt
        || a.rootId.localeCompare(b.rootId));
      out.set(name, { ...threads[0], threads });
    }
    _workerThreadMapCache = { key, map: out };
    return out;
  }

  // ───────────────────────────── In-place Topic Stage Filter (#topic-stage-bar + #composer-topic-anchor)
  const tsbEl = $("#topic-stage-bar");
  const tsbMobBackBtn = $("#tsb-mob-back");
  const tsbTitleBtn = $("#tsb-title");
  const tsbRenameForm = $("#tsb-rename-form");
  const tsbTitleInput = $("#tsb-title-input");
  const tsbRenameErrEl = $("#tsb-rename-err");
  const tsbMoreBtn = $("#tsb-more-btn");
  const tsbMoreMenu = $("#tsb-more-menu");
  const tsbMoreList = $("#tsb-more-list");
  const tsbActPinBtn = $("#tsb-act-pin");
  const tsbActRenameBtn = $("#tsb-act-rename");
  const tsbActSep = $("#tsb-act-sep");
  const tsbActCloseBtn = $("#tsb-act-close");
  const tsbExitBtn = $("#tsb-exit-btn");
  const ctaEl = $("#composer-topic-anchor");
  const ctaNameEl = $("#cta-name");
  const ctaExitBtn = $("#cta-exit");

  const TOPIC_RENAME_MAX_RUNES = 40;
  const TD_AUTO_PAGE_COOLDOWN_MS = 350;

  var _threadTopicDetail = null;
  var _topicFilterSavedMainPos = null;
  var _topicFilterFallbackTopic = "";
  var tdOpenSeq = 0;
  var tdLoadingRoot = false;
  var tdPageBusy = "";
  var tdPageError = "";
  var tdPageNoProgress = "";
  var tdPageLastTriggerAt = 0;
  var tdTopicRevisionReload = null;
  var tdTopicRevisionReloadGen = 0;
  var tsbRenameState = null;
  var topicMergePending = null;
  var topicMergeHintEl = null;
  var topicRenameBusy = false;
  var topicCloseBusy = false;

  const _tsbHasNativeFocusGroup = typeof HTMLElement !== "undefined" && "focusGroup" in HTMLElement.prototype;
  const _tsbSupportsAnchorCSS = () => typeof CSS !== "undefined" && typeof CSS.supports === "function" && CSS.supports("position-area", "block-end");

  const topicDisp = (v) => cleanTopicText(typeof extractPinnedTopicDisplay === "function" ? extractPinnedTopicDisplay(v) : v);
  function clearStageTransient() {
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
  function positionTsbMoreFallback() {
    if (tsbMoreMenu && tsbMoreBtn && !_tsbSupportsAnchorCSS()) anchorPopover?.(tsbMoreMenu, tsbMoreBtn, { align: "right", gap: 6 });
  }
  function closeTsbMoreMenu(opts = {}) {
    if (!tsbMoreMenu) return;
    const wasOpen = isTsbMoreOpen();
    try { if (tsbMoreMenu.matches?.(":popover-open")) tsbMoreMenu.hidePopover?.(); } catch {}
    tsbMoreMenu.classList?.remove?.("is-open");
    clearPopoverAnchorStyles?.(tsbMoreMenu);
    tsbMoreBtn?.setAttribute?.("aria-expanded", "false");
    if (wasOpen && opts.restoreFocus) tsbMoreBtn?.focus?.({ preventScroll: true });
  }
  function openTsbMoreMenu(opts = {}) {
    if (!tsbMoreMenu || !tsbMoreBtn) return;
    syncTopicStageUI();
    if (typeof tsbMoreMenu.showPopover === "function") {
      try { tsbMoreMenu.showPopover({ source: tsbMoreBtn }); } catch { try { tsbMoreMenu.showPopover(); } catch {} }
    }
    if (!tsbMoreMenu.matches?.(":popover-open")) { tsbMoreMenu.classList?.add?.("is-open"); tsbMoreBtn.setAttribute("aria-expanded", "true"); }
    positionTsbMoreFallback();
    if (opts.focusFirst) tsbMoreList?.querySelector?.(".tsb-more-item:not([hidden]):not(:disabled)")?.focus?.({ preventScroll: true });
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
    if (!active) {
      closeTsbMoreMenu();
      if (tsbRenameState) cancelStageTitleRename({ skipSync: true });
      if (topicMergePending?.surface === "stage") hideTopicMergeBar("stage");
      setItem(tsbEl, true); setItem(ctaEl, true);
      if (superInp && superInp.dataset?.onbGated !== "1") { const p = tx("collie.inputPlaceholder"); if (superInp.placeholder !== p) superInp.placeholder = p; }
      return;
    }
    const meta = getActiveTopicStageMeta(knownInfo);
    if (!meta) return;
    const dotVal = `var(--topic-dot-${meta.tone})`, editing = !!tsbRenameState, canRename = canRenameThreadObj(meta.th);
    if (tsbEl) { tsbEl.hidden = false; tsbEl.dataset.topicRoot = activeThreadRoot; tsbEl.style?.setProperty?.("--topic-dot", dotVal); }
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
    if (ctaEl) { ctaEl.hidden = false; ctaEl.style?.setProperty?.("--topic-dot", dotVal); setItem(ctaNameEl, false, meta.title); }
    if (superInp && superInp.dataset?.onbGated !== "1") {
      const p = meta.isNamed ? tx("topic.inputPh", "", { topic: meta.title }) : tx("topic.inputPhUnnamed");
      if (superInp.placeholder !== p) superInp.placeholder = p;
    }
  }
  function getActiveTopicSendContext() {
    if (!activeThreadRoot) return null;
    const { th, entries } = resolveFilteredSuperEntries(allKnownEntries()) || {};
    const topic = cleanTopicText(th?.topic || _topicFilterFallbackTopic || "");
    const list = entries?.length ? entries : (th?.list || []);
    let targetMsg = null;
    for (let i = list.length - 1; i >= 0; i--) {
      const m = list[i];
      if (m?.id && !isPendingChatDelete(m.id) && m.role !== "event") { targetMsg = m; break; }
    }
    if (!targetMsg && th?.latest?.id && !isPendingChatDelete(th.latest.id)) targetMsg = th.latest;
    if (!targetMsg && activeThreadRoot) targetMsg = { id: activeThreadRoot, role: "collie", text: "" };
    const re = targetMsg?.id
      ? { entry: targetMsg.id, who: typeof threadWhoLabel === "function" ? threadWhoLabel(targetMsg) : identityDisplayName(), text: targetMsg.text || "", ...(topic ? { topic } : {}) }
      : null;
    return { rootId: th?.rootId || activeThreadRoot, topic, re, replyTo: targetMsg?.id || "" };
  }
  function resolveFilteredSuperEntries(knownEntries, knownThreadInfo) {
    if (!activeThreadRoot) return null;
    syncThreadTopicTail();
    const th = resolveActiveTopicThread(knownThreadInfo || computeReplyThreads(knownEntries || allKnownEntries()));
    const picked = new Map(), order = [];
    const pushEntry = (e) => {
      if (!e || (e.id && isPendingChatDelete(e.id))) return;
      const k = entryKey(e);
      if (k && !picked.has(k)) { picked.set(k, e); order.push(e); }
    };
    for (const e of (th?.list || [])) pushEntry(e);
    const topicKey = th?.topicKey || normalizeTopicKey(_topicFilterFallbackTopic);
    const entryIdSet = new Set(th?.entryIDs || []);
    for (const e of order) if (e?.id) entryIdSet.add(e.id);
    for (const ps of (pendingSays || [])) {
      if (!ps) continue;
      if ((topicKey && normalizeTopicKey(ps.topic) === topicKey) || (ps.re?.entry && (entryIdSet.has(ps.re.entry) || ps.re.entry === activeThreadRoot))) {
        pushEntry(ps);
        if (ps.id) entryIdSet.add(ps.id);
      }
    }
    const workerSet = new Set(th?.workers || []), workerByName = getWorkerLookup().byName;
    const minNum = order.length ? entryIdNum(order[0]?.id) : 0, maxNum = order.length ? entryIdNum(order.at(-1)?.id) : 0;
    for (const e of (knownEntries || [])) {
      if (!e || e.role !== "event" || e.tone !== "spawn") continue;
      const ref = String(e.ref || "").trim(), w = ref ? workerByName.get(ref) : null;
      if (!((ref && workerSet.has(ref)) || (w?.origin_entry && entryIdSet.has(w.origin_entry)) || (topicKey && normalizeTopicKey(e.topic || w?.topic || "") === topicKey))) continue;
      const en = entryIdNum(e.id);
      if ((th?.hasOlder && minNum > 0 && en > 0 && en < minNum - 2) || (th?.hasNewer && maxNum > 0 && en > 0 && en > maxNum + 2)) continue;
      pushEntry(e);
    }
    order.sort((a, b) => {
      const na = entryIdNum(a?.id), nb = entryIdNum(b?.id);
      if (na > 0 && nb > 0 && na !== nb) return na - nb;
      const la = !a?.id && !!a?._localId, lb = !b?.id && !!b?._localId;
      if (la !== lb) return la ? 1 : -1;
      return (toValidTs(a?.at) || 0) - (toValidTs(b?.at) || 0);
    });
    const missId = !tdLoadingRoot && !tdPageBusy && th?.latest?.id && /^e\d+$/.test(th.latest.id) && !picked.has(th.latest.id) ? th.latest.id : "";
    if (missId && !tdRootFetchTried.has(`${activeThreadRoot}|${missId}`)) {
      const s = tdOpenSeq, r = activeThreadRoot;
      Promise.resolve().then(() => { if (s === tdOpenSeq && activeThreadRoot === r) ensureTopicSliceLoaded(r, "", missId, s, { defaultBottom: true }); });
    }
    return { th, entries: order };
  }
  function getTopicSlicePageItems(th) {
    if (!activeThreadRoot) return { before: null, after: null, beforeItems: [], afterItems: [] };
    const makeRow = (dir, kind, label) => ({
      key: `__topic_page_${dir}__`, sig: `tp|${dir}|${kind}|${label}`,
      render: () => {
        const cls = `topic-slice-status is-${kind}${dir === "after" ? " is-after" : ""}`;
        return kind === "error"
          ? `<div class="${cls}" data-topic-page-status="${dir}" role="status"><button type="button" class="topic-slice-retry" data-topic-page="${dir}">${esc(label)}</button></div>`
          : `<div class="${cls}" data-topic-page-status="${dir}" aria-busy="true"><span>${esc(label)}</span></div>`;
      },
    });
    const errLbl = tx("common.loadFailed") + " · " + tx("common.retry");
    const before = (tdPageBusy === "before" || (tdLoadingRoot && !th?.list?.length))
      ? makeRow("before", "loading", tx("drawer.threadLoadingEarlier"))
      : (tdPageError === "before" ? makeRow("before", "error", errLbl) : null);
    const after = tdPageBusy === "after"
      ? makeRow("after", "loading", tx("drawer.threadLoadingLater"))
      : (tdPageError === "after" ? makeRow("after", "error", errLbl) : null);
    return { before, after, beforeItems: before ? [before] : [], afterItems: after ? [after] : [] };
  }
  function mergeThreadPage(previous, result, direction) {
    const topic = result.topic;
    if (result.has_older == null) return topic;
    const ids = [...new Set([...(previous?.entry_ids || []), ...(topic.entry_ids || [])])].sort((a, b) => entryIdNum(a) - entryIdNum(b));
    const newer = entryIdNum(previous?.latest_id) > entryIdNum(topic.latest_id) ? previous : topic;
    return {
      ...newer, entry_ids: ids,
      parent_ids: { ...previous?.parent_ids, ...topic.parent_ids },
      worker_reports: { ...previous?.worker_reports, ...topic.worker_reports },
      ...(topic.progress || previous?.progress ? { progress: topic.progress || previous.progress } : {}),
      ...(Array.isArray(result.artifacts) ? { artifacts: result.artifacts } : (Array.isArray(previous?.artifacts) ? { artifacts: previous.artifacts } : {})),
      has_older: direction === "after" ? previous.has_older : result.has_older,
      has_newer: (direction === "before" ? previous.has_newer : result.has_newer) || ids.at(-1) !== newer.latest_id,
    };
  }
  function syncThreadTopicTail() {
    const topic = activeThreadTopic();
    if (topic?.has_newer == null) return;
    const key = normalizeTopicKey(topic.topic);
    const matches = (t) => key && t.topic ? normalizeTopicKey(t.topic) === key : (t.root_id === topic.root_id || t.entry_ids?.includes(topic.latest_id));
    const live = sup.topics?.find(matches) || sup.threads?.find(matches);
    const last = entryIdNum(topic.latest_id);
    if (!live || entryIdNum(live.latest_id) <= last) return;
    const next = { ...topic, latest_id: live.latest_id, latest_at: live.latest_at, latest_role: live.latest_role, ...(live.preview ? { preview: live.preview } : {}), has_newer: true };
    const byId = new Map((sup.entries || []).map((e) => [e.id, e]));
    const overlaps = live.entry_ids?.includes(topic.latest_id) && live.entry_ids.includes(live.latest_id) && (!sup.earlier || byId.has(topic.latest_id));
    if (topic.totalUnknown || !overlaps) { _threadTopicDetail.topic = { ...next, totalUnknown: true }; return; }
    const ids = [...new Set(live.entry_ids)].filter((id) => entryIdNum(id) > last).sort((a, b) => entryIdNum(a) - entryIdNum(b));
    next.total_count += ids.length;
    next.reply_count = next.total_count - 1;
    if (!topic.has_newer && ids.every((id) => byId.has(id))) {
      next.has_newer = false;
      next.entry_ids = topic.entry_ids.concat(ids);
      next.parent_ids = { ...topic.parent_ids, ...live.parent_ids };
      next.worker_reports = { ...topic.worker_reports, ...live.worker_reports };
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
    const prevRoot = _threadTopicDetail?.topic?.root_id || "";
    const topic = mergeThreadPage(direction ? activeThreadTopic() : null, result, direction);
    mergeTdEntries(result.entries, topic.entry_ids);
    _threadTopicDetail = { revision, topic };
    if (prevRoot && prevRoot !== topic.root_id) for (const k of [...tdRootFetchTried]) if (k.startsWith(prevRoot + "|")) tdRootFetchTried.delete(k);
    const matchTopic = Array.isArray(sup?.topics) && sup.topics.find((t) => t?.root_id === topic.root_id);
    if (matchTopic && !topic.worker_links_trimmed) {
      if (topic.worker_links && typeof topic.worker_links === "object") matchTopic.worker_links = { ...topic.worker_links, ...(matchTopic.worker_links || {}) };
      if (Array.isArray(topic.workers) && topic.workers.length) matchTopic.workers = [...new Set([...topic.workers, ...(matchTopic.workers || [])])];
      matchTopic.worker_links_trimmed = false;
    }
    syncThreadTopicTail();
    return activeThreadTopic();
  }
  async function loadThreadPage(direction, opts = {}) {
    const topic = activeThreadTopic();
    const hasDir = (t) => !!(direction === "before" ? t?.has_older : t?.has_newer);
    if (tdPageBusy || !hasDir(topic) || (opts.auto && (tdPageError === direction || tdPageNoProgress === direction))) return false;
    const seq = tdOpenSeq, current = () => seq === tdOpenSeq && !!activeThreadRoot;
    const prevIdsLen = topic.entry_ids?.length || 0, prevEdgeId = direction === "before" ? topic.entry_ids?.[0] : topic.entry_ids?.at(-1);
    if (opts.auto) tdPageLastTriggerAt = performance.now();
    else if (tdPageNoProgress === direction) tdPageNoProgress = "";
    const sc = view === "collie" ? viewScroller("collie") : null, anchorSnap = sc ? captureColliePos(sc) : null;
    tdPageBusy = direction;
    if (tdPageError === direction) tdPageError = "";
    if (view === "collie") renderSuper({ noEnterAnim: true, ...(anchorSnap ? { restore: anchorSnap, once: true } : {}) });
    let grew = false;
    try {
      const anchor = topic.entry_ids?.includes(activeThreadAnchor) ? activeThreadAnchor : (topic.entry_ids?.[0] || activeThreadRoot);
      const result = await fetchThreadTopic("entry", anchor, current, direction);
      if (!current()) return false;
      if (!result) tdPageError = direction;
      else {
        grew = (result.entry_ids?.length || 0) > prevIdsLen || (direction === "before" ? result.entry_ids?.[0] : result.entry_ids?.at(-1)) !== prevEdgeId;
        if (!grew && hasDir(result)) tdPageNoProgress = direction;
        else if (tdPageNoProgress === direction) tdPageNoProgress = "";
      }
    } catch { if (current()) tdPageError = direction; }
    finally {
      if (current()) {
        tdPageBusy = "";
        if (opts.auto) tdPageLastTriggerAt = performance.now();
        if (view === "collie") {
          const postSnap = sc ? captureColliePos(sc) : anchorSnap;
          renderSuper({ noEnterAnim: true, earlierPrepend: direction === "before" && !tdPageError, ...(postSnap ? { restore: postSnap, once: true } : {}) });
        }
      }
    }
    return grew;
  }
  function maybeAutoLoadTopicPage(opts = {}) {
    if (!activeThreadRoot || view !== "collie" || tdPageBusy || tdLoadingRoot || (typeof isLayoutGliding === "function" && isLayoutGliding())) return false;
    const topic = activeThreadTopic();
    if (!topic || topic.has_older == null) return false;
    const sc = viewScroller("collie"), ch = typeof opts.ch === "number" ? opts.ch : (sc?.clientHeight || 0);
    if (!(ch > 0) || (!opts.ignoreCooldown && tdPageLastTriggerAt && (performance.now() - tdPageLastTriggerAt) < TD_AUTO_PAGE_COOLDOWN_MS)) return false;
    const sh = typeof opts.sh === "number" ? opts.sh : (sc?.scrollHeight || 0), st = typeof opts.st === "number" ? opts.st : (sc?.scrollTop || 0);
    const maxRange = Math.max(0, sh - ch), edgePx = Math.min(Math.max(360, Math.round(ch * 0.85)), Math.max(40, Math.floor(maxRange * 0.45)));
    const dir = opts.direction;
    if ((dir === "before" || dir === "after") && (dir === "before" ? topic.has_older : topic.has_newer) && tdPageError !== dir && tdPageNoProgress !== dir) {
      if ((dir === "before" ? st : Math.max(0, maxRange - st)) <= edgePx || maxRange <= 24) {
        loadThreadPage(dir, { auto: true });
        return true;
      }
    }
    return false;
  }
  function focusEntryInTopicStage(focusId) {
    const box = focusId && view === "collie" ? $("#super-thread") : null;
    if (!box?.parentElement) return false;
    const escId = typeof CSS?.escape === "function" ? CSS.escape(focusId) : focusId;
    const target = box.querySelector(`.msg[data-id="${escId}"], .event[data-id="${escId}"]`);
    if (!target) return false;
    const row = target.closest?.(".say, .mine") || target;
    if (typeof row.scrollIntoView === "function") { markProgrammaticScroll(240); row.scrollIntoView({ block: "center", behavior: "auto" }); }
    target.classList?.add?.("flash", "is-flash-soft");
    flashEntry = { id: focusId, until: Date.now() + 1400, soft: true, sourceId: "" };
    setTimeout(() => target.classList?.remove?.("flash", "is-flash-soft"), 1400);
    return true;
  }
  async function ensureTopicSliceLoaded(rootId, focusMsgId, anchorId, seq, opts = {}) {
    const stillCurrent = () => seq === tdOpenSeq && activeThreadRoot === rootId;
    const th = resolveThread(computeReplyThreads(allKnownEntries()), rootId, anchorId || rootId);
    const hasMissing = !th || !th.list?.length || !!th.missingRoot || !!th.workerLinksTrimmed || ((th.totalCount || 0) > th.list.length)
      || (Array.isArray(th.entryIDs) && th.list.length < th.entryIDs.length)
      || (th.latest?.id && /^e\d+$/.test(th.latest.id) && !th.list.some((m) => m?.id === th.latest.id))
      || (focusMsgId && /^e\d+$/.test(focusMsgId) && !th.list.some((m) => m?.id === focusMsgId));
    if (!hasMissing || opts._loaded || tdLoadingRoot) return;
    const fetchKey = [focusMsgId, anchorId, rootId].find((x) => /^e\d+$/.test(x || "")) || "";
    const triedKey = `${rootId}|${fetchKey || _topicFilterFallbackTopic}`;
    if (!opts.forceFetch && tdRootFetchTried.has(triedKey)) return;
    tdRootFetchTried.add(triedKey);
    tdLoadingRoot = true;
    if (view === "collie") renderSuper({ noEnterAnim: true });
    try {
      const fetchOpts = opts.defaultBottom && !focusMsgId ? { tail: true } : null;
      const fetched = fetchKey ? await fetchThreadTopic("entry", fetchKey, stillCurrent, "", fetchOpts)
        : (_topicFilterFallbackTopic ? await fetchThreadTopic("topic", _topicFilterFallbackTopic, stillCurrent, "", fetchOpts) : null);
      if (stillCurrent() && fetched?.root_id && fetched.root_id !== activeThreadRoot) {
        activeThreadRoot = fetched.root_id; syncTopicFilterHash(activeThreadRoot);
      }
    } catch { if (stillCurrent()) tdPageError = "before"; }
    finally {
      if (seq === tdOpenSeq) {
        tdLoadingRoot = false;
        if (activeThreadRoot && view === "collie") {
          syncTopicStageUI();
          if (focusMsgId) { renderSuper({ force: true, noEnterAnim: true }); focusEntryInTopicStage(focusMsgId); }
          else renderSuper({ force: true, noEnterAnim: true, scrollBottom: opts.defaultBottom !== false });
        }
      }
    }
  }
  function enterTopicFilter(rootId, focusMsgId = "", anchorId = "", opts = {}) {
    if (!rootId) return;
    const sc = view === "collie" ? viewScroller("collie") : null;
    if (!activeThreadRoot && sc && sc.clientHeight > 0 && !opts.skipSaveMainPos) _topicFilterSavedMainPos = captureColliePos(sc);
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
    activeThreadRoot = canonRoot;
    activeThreadAnchor = anchorId || focusMsgId || resolved?.latest?.id || canonRoot;
    _topicFilterFallbackTopic = cleanTopicText(opts.fallbackTopic || resolved?.topic || "");
    if (!opts.skipHash) syncTopicFilterHash(canonRoot);
    else _topicFilterHashSynced = location.hash.includes("topic=");
    if (resolved && typeof markTopicRead === "function") markTopicRead(resolved, null, { entries: allEntries, threadInfo: info });
    syncTopicStageUI(info); syncActiveThreadMarks(info);
    if (view === "collie") {
      if (typeof opts.restoreScrollTop === "number" && opts.restoreScrollTop >= 0) {
        renderSuper({ force: true, noEnterAnim: true, restore: { atBottom: false, scrollTop: opts.restoreScrollTop }, once: true });
      } else if (focusMsgId && !opts.defaultBottom) {
        renderSuper({ force: true, noEnterAnim: true });
        if (!focusEntryInTopicStage(focusMsgId)) renderSuper({ force: true, noEnterAnim: true, scrollBottom: true });
      } else {
        renderSuper({ force: true, noEnterAnim: true, scrollBottom: true });
      }
    }
    ensureTopicSliceLoaded(canonRoot, focusMsgId, activeThreadAnchor, seq, opts);
    if (opts.focusInput && shouldAutoFocusInput()) $("#super-input")?.focus?.({ preventScroll: true });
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
    }
  }
  function openThreadDrawer(rootId, focusMsgId = "", anchorId = "", opts = {}) { return enterTopicFilter(rootId, focusMsgId, anchorId, opts); }
  function closeThreadDrawer(opts = {}) { return exitTopicFilter(opts); }
  async function openTopicByTitle(rawTopic, opts = {}) {
    const topic = topicDisp(rawTopic);
    if (!topic) return;
    const seq = ++tdOpenSeq, stillCurrent = () => seq === tdOpenSeq;
    clearStageTransient();
    resetTopicPaging();
    try {
      const result = await fetchThreadTopic("topic", topic, stillCurrent, "", { tail: true });
      if (!stillCurrent() || !result) return;
      if (superSearchOpen) closeSuperSearchFn?.(false);
      if (!isWideNotesViewport()) DrawerShell.clearNotesOverlay({ sync: true });
      enterTopicFilter(result.root_id, "", result.latest_id, { _loaded: true, defaultBottom: true, fallbackTopic: topic, skipHash: !!opts.skipHash });
    } catch (err) {
      if (!stillCurrent()) return;
      if (superSearchOpen) closeSuperSearchFn?.(false);
      toast(err?.status === 404
        ? tx(opts.fromSearch ? "search.topicNotFound" : "notes.pinnedTopicNotFound", "", { topic })
        : err.message, "attn", err?.status === 404 ? null : (err?.toastOpts || null));
    }
  }
  function openPinnedFallbackTopic(rawTopic) { return openTopicByTitle(rawTopic, { fromSearch: false }); }
  function openTopicFromSearch(item) {
    if (!item) return;
    const topicTitle = cleanTopicText(item.topic || item.title || ""), rootId = String(item.rootId || "").trim(), entryId = String(item.entryId || "").trim();
    const extra = { ...(topicTitle ? { fallbackTopic: topicTitle } : {}), fromSearch: true };
    if (item.local && rootId) {
      const focusId = String(item.focusId || item.latestId || rootId).trim();
      enterTopicFilter(rootId, focusId, String(item.latestId || focusId || rootId).trim(), extra);
    } else if (/^e\d+$/.test(entryId)) enterTopicFilter(entryId, entryId, entryId, extra);
    else if (topicTitle) openTopicByTitle(topicTitle, { fromSearch: true });
  }

  // ── Topic Pin / Unpin ──
  const _topicPinChainByKey = new Map();
  async function toggleTopicPin(pinKey, rootId = "", topic = "", title = "") {
    const cleanTopic = topicDisp(topic);
    const canonKey = normalizePinnedTopicKey(cleanTopic);
    if (!cleanTopic || !canonKey) return;
    const cleanRootId = String(rootId || "").trim();
    const fakeTh = { rootId: cleanRootId, topic: cleanTopic, topicKey: normalizeTopicKey(cleanTopic), _pinKey: String(pinKey || "").trim() || canonKey };
    const cands = topicCandidatePinKeys(fakeTh), nextPinned = !isTopicRowPinned(fakeTh), opSeq = ++_topicPinSeq;
    for (const [lk, lv] of [...pinnedTopicsLocal.entries()]) if (lk === canonKey || cands.some((ck) => lv.keys.includes(ck))) pinnedTopicsLocal.delete(lk);
    const locRec = { canonKey, pinned: nextPinned, seq: opSeq, inflight: true, keys: cands.length ? cands : [canonKey], rootId: cleanRootId, topic: cleanTopic };
    pinnedTopicsLocal.set(canonKey, locRec);
    const refresh = () => { syncPinnedTopicsFallbackFromState(); invalidateCollieThreadsMenu(); renderCollieThreadsMenu(); syncTopicStageUI(); };
    const dropLoc = () => { if (pinnedTopicsLocal.get(canonKey)?.seq === opSeq) pinnedTopicsLocal.delete(canonKey); };
    const fallbackRec = { key: canonKey, root_id: cleanRootId, topic: cleanTopic };
    refresh();
    toast?.(tx(nextPinned ? "notes.topicPinnedToast" : "notes.topicUnpinnedToast", "", { title: cleanTopicText(title) || cleanTopic }));
    const nextChain = (_topicPinChainByKey.get(canonKey) || Promise.resolve()).catch(() => {}).then(async () => {
      if (pinnedTopicsLocal.get(canonKey)?.seq !== opSeq) return;
      try {
        const res = await api("/api/super/topics/pin", { body: { ...fallbackRec, pinned: nextPinned } });
        const isLatest = opSeq >= (_topicPinSettledSeq.get(canonKey) || 0);
        if (isLatest) _topicPinSettledSeq.set(canonKey, opSeq);
        if (Array.isArray(res?.pinned_topics)) {
          serverHasPinnedTopics = true; markPinnedTopicsMigrated();
          if (opSeq >= _topicPinAppliedSeq) { _topicPinAppliedSeq = opSeq; sup.pinned_topics = res.pinned_topics.slice(); }
          else if (isLatest) applySingleTopicPinToServerList(locRec.keys, cleanTopic, nextPinned);
        } else if (isLatest) {
          serverHasPinnedTopics ? applySingleTopicPinToServerList(locRec.keys, cleanTopic, nextPinned)
            : applySingleTopicPinToCommittedFallback(locRec.keys, fallbackRec, nextPinned);
        }
        dropLoc(); refresh();
      } catch (err) {
        dropLoc();
        if (err && (err.status === 404 || err.status === 405 || err.status === 501)) {
          if (opSeq >= (_topicPinSettledSeq.get(canonKey) || 0)) {
            _topicPinSettledSeq.set(canonKey, opSeq);
            applySingleTopicPinToCommittedFallback(locRec.keys, fallbackRec, nextPinned);
          }
          syncPinnedTopicsFallbackFromState(); syncTopicStageUI(); return;
        }
        refresh();
        if (err?.message) toast?.(err.message, "attn", err?.toastOpts || null);
      }
    });
    _topicPinChainByKey.set(canonKey, nextChain);
    try { await nextChain; } finally { if (_topicPinChainByKey.get(canonKey) === nextChain) _topicPinChainByKey.delete(canonKey); }
  }

  // ── Topic Close / Reopen ──
  async function toggleTopicClosed(rawTopic, wantClosed) {
    const topic = cleanTopicText(rawTopic || "");
    if (!topic || topicCloseBusy || globalThis.__collieDemo) return false;
    topicCloseBusy = true;
    syncTopicStageUI();
    try {
      await api("/api/super/topics/close", { body: { topic, closed: !!wantClosed } });
      const tk = normalizeTopicKey(topic);
      for (const arr of [sup?.topics, sup?.threads]) {
        if (!Array.isArray(arr)) continue;
        for (let i = 0; i < arr.length; i++) if (arr[i] && normalizeTopicKey(arr[i].topic) === tk) arr[i] = { ...arr[i], closed: !!wantClosed };
      }
      if (_threadTopicDetail?.topic && normalizeTopicKey(_threadTopicDetail.topic.topic) === tk) {
        _threadTopicDetail = { ..._threadTopicDetail, topic: { ..._threadTopicDetail.topic, closed: !!wantClosed } };
      }
      _topicInfoCache = _topicRenderKeyCache = null;
      invalidateCollieThreadsMenu(); renderCollieThreadsMenu(); syncTopicStageUI();
      toast?.(tx(wantClosed ? "topic.closedToast" : "topic.reopenedToast", "", { topic }));
      if (typeof loadSuper === "function") loadSuper().catch?.(() => {});
      return true;
    } catch (err) {
      toast?.(err?.status === 409 && err?.code === "active_work"
        ? tx("topic.closeBlockedToast")
        : (err?.message || tx("topic.closeFailedToast")), "attn", err?.toastOpts || null);
      return false;
    } finally {
      topicCloseBusy = false;
      syncTopicStageUI();
    }
  }

  // ── Topic Inline Rename & 409 Merge Confirmation ──
  function cleanTopicSpacesJS(raw) {
    return String(raw || "").replace(/[\r\n\t]+/g, " ").replace(/[\u0000-\u001F\u007F-\u009F]/g, "").replace(/\s+/g, " ").trim();
  }
  function findExistingTopicCollision(candidate, fromTopic = "") {
    const key = normalizeTopicKey(candidate);
    if (!key) return "";
    const exactFrom = String(fromTopic || ""), fromKey = normalizeTopicKey(exactFrom), seen = [];
    for (const grp of [...(sup?.topics || []), ...(sup?.threads || [])]) {
      const tp = cleanTopicText(grp?.topic || "");
      if (tp && (!exactFrom || tp !== exactFrom) && normalizeTopicKey(tp) === key) seen.push(tp);
    }
    for (const pin of (Array.isArray(sup?.pinned_topics) ? sup.pinned_topics : [])) {
      const tp = topicDisp(pin);
      if (tp && (!fromKey || normalizeTopicKey(tp) !== fromKey) && normalizeTopicKey(tp) === key) seen.push(tp);
    }
    return seen.find((l) => l === candidate) || seen[0] || "";
  }
  function validateTopicRenameValue(raw, fromTopic = "") {
    const cleaned = cleanTopicSpacesJS(raw);
    if (!cleaned) return { ok: false, noop: false, value: "", count: 0, reason: "empty", message: tx("topic.errEmpty") };
    if (fromTopic && (String(raw || "").trim() === fromTopic || cleaned === fromTopic)) {
      return { ok: true, noop: true, value: fromTopic, count: Array.from(fromTopic).length, reason: "", message: "" };
    }
    const count = Array.from(cleaned).length;
    if (count > TOPIC_RENAME_MAX_RUNES) {
      return { ok: false, noop: false, value: cleaned, count, reason: "too_long", message: tx("topic.errTooLong", "", { max: TOPIC_RENAME_MAX_RUNES, n: count }) };
    }
    return { ok: true, noop: false, value: cleaned, count, reason: "", message: "", localConflict: findExistingTopicCollision(cleaned, fromTopic) };
  }
  function canRenameThreadObj(th) {
    return !globalThis.__collieDemo && !!th && (!!cleanTopicText(th.topic || "") || /^e\d+$/.test(th.rootId || "") || (Array.isArray(th.list) && th.list.some((m) => /^e\d+$/.test(m?.id || ""))));
  }
  function isTopicRenameOrMergeActive() {
    return !!(topicMergePending || tsbRenameState || nbRenameState);
  }
  function hideTopicMergeBar(surface = "all") {
    if (surface === "all" || topicMergePending?.surface === surface) {
      topicMergeHintEl?.remove?.();
      topicMergeHintEl = null;
      topicMergePending = null;
    }
  }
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
    const confirmBtn = mkTopicEl("button", "tmh-act is-confirm", tx("topic.mergeConfirm"), { "data-merge-confirm": "1" });
    confirmBtn.type = "button";
    const cancelBtn = mkTopicEl("button", "tmh-act is-cancel", tx("common.cancel"), { "data-merge-cancel": "1" });
    cancelBtn.type = "button";
    actsEl.appendChild(confirmBtn);
    actsEl.appendChild(mkTopicEl("span", "tmh-sep", "·", { "aria-hidden": "true" }));
    actsEl.appendChild(cancelBtn);
    el.appendChild(mkTopicEl("span", "tmh-text", tx("topic.mergeHintInline", "", { target: to })));
    el.appendChild(actsEl);
    confirmBtn.addEventListener("click", (e) => {
      e.preventDefault(); e.stopPropagation();
      if (topicMergePending?.surface === surface) submitTopicRename(surface, topicMergePending.ctx, topicMergePending.data?.merge_target || topicMergePending.to || topicMergePending.rawInput, { allowMerge: true });
    });
    cancelBtn.addEventListener("click", (e) => {
      e.preventDefault(); e.stopPropagation();
      surface === "stage" ? cancelStageTitleRename({ restoreFocus: false }) : cancelNotesTopicRename({ restoreFocus: false });
    });
    if (surface === "stage") tsbEl?.appendChild(el);
    else {
      const wrap = nbRenameState?.wrap, card = wrap?.closest?.(".th-card") || wrap?.parentNode;
      if (card && wrap?.parentNode === card) card.insertBefore(el, wrap.nextSibling || null);
      else thPopList?.insertBefore(el, thPopList.firstChild || null);
    }
    topicMergeHintEl = el;
    topicMergePending = { surface, ctx, rawInput, to, data, el, confirmBtn, cancelBtn };
  }
  function dismissTopicMergeBar(opts = {}) {
    const prev = topicMergePending;
    hideTopicMergeBar("all");
    if (!opts.restoreFocus || !prev) return;
    if (prev.surface === "stage") (tsbRenameState && tsbTitleInput ? tsbTitleInput : tsbTitleBtn)?.focus?.({ preventScroll: true });
    else if (prev.surface === "notes") nbRenameState?.input?.focus?.({ preventScroll: true });
  }
  function applyOptimisticTopicRenameLocal(ctx, nextTopic, res) {
    const from = String(ctx.fromTopic || ""), to = cleanTopicText(res?.to || nextTopic || "");
    if (!to) return;
    const entrySet = new Set(Array.isArray(ctx.entryIDs) ? ctx.entryIDs : []);
    const workerSet = new Set(Array.isArray(ctx.workers) ? ctx.workers : []);
    const hit = (tp, id, set) => (from ? tp === from : set.has(id));
    for (const [arr, key, set] of [[sup?.entries, "id", entrySet], [sup?.workers, "name", workerSet]]) {
      if (!Array.isArray(arr)) continue;
      for (let i = 0; i < arr.length; i++) if (arr[i] && hit(arr[i].topic || "", arr[i][key] || "", set)) arr[i] = { ...arr[i], topic: to };
    }
    for (const arr of [sup?.topics, sup?.threads]) {
      if (!Array.isArray(arr)) continue;
      for (let i = 0; i < arr.length; i++) {
        const t = arr[i];
        if (t && (from ? t.topic === from : (t.root_id === ctx.rootId || t.entry_ids?.some?.((id) => entrySet.has(id))))) {
          arr[i] = { ...t, topic: to, title: to, full_title: to };
        }
      }
    }
    if (from && Array.isArray(sup?.pinned_topics)) {
      const seen = new Set(), nextPins = [], fk = normalizeTopicKey(from);
      for (const rawPin of sup.pinned_topics) {
        const disp = topicDisp(rawPin);
        const mapped = (disp && normalizeTopicKey(disp) === fk) ? to : disp;
        const k = normalizeTopicKey(mapped);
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
    input.addEventListener("input", () => {
      if (!isActive()) return;
      if (topicMergePending?.surface === surface) hideTopicMergeBar(surface);
      onInput?.();
    });
    input.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter") {
        ev.preventDefault(); ev.stopPropagation();
        if (composing || ev.isComposing || ev.keyCode === 229 || !isActive()) return;
        submitTopicRename(surface, getCtx(), input.value);
        return;
      }
      if (composing || ev.isComposing || ev.keyCode === 229) return;
      if (ev.key === "Escape") { ev.preventDefault(); ev.stopPropagation(); onCancel({ restoreFocus: true }); }
    });
    input.addEventListener("blur", () => {
      setTimeout(() => {
        if (!isActive() || topicRenameBusy || topicMergePending?.surface === surface) return;
        const ae = document.activeElement;
        if (ae && (form.contains?.(ae) || topicMergeHintEl?.contains?.(ae))) return;
        const ctx = getCtx(), curClean = cleanTopicSpacesJS(input.value);
        if (!curClean || (ctx.fromTopic && curClean === ctx.fromTopic)) { onCancel(); return; }
        submitTopicRename(surface, ctx, input.value, { fromBlur: true });
      }, 0);
    });
    form.addEventListener("submit", (ev) => {
      ev.preventDefault(); ev.stopPropagation();
      if (isActive()) submitTopicRename(surface, getCtx(), input.value);
    });
  }
  function startStageTitleRename(opts = {}) {
    if (!activeThreadRoot || !tsbRenameForm || !tsbTitleInput) return;
    const th = resolveActiveTopicThread();
    if (!canRenameThreadObj(th)) return;
    closeTsbMoreMenu();
    if (nbRenameState) cancelNotesTopicRename();
    hideTopicMergeBar("all");
    const fromTopic = cleanTopicText(th.topic || _topicFilterFallbackTopic || "");
    const initialVal = typeof opts.initialValue === "string" ? opts.initialValue : fromTopic;
    tsbRenameState = { rootId: th.rootId, fromTopic };
    tsbTitleInput.value = initialVal;
    tsbTitleInput.placeholder = tx(fromTopic ? "topic.renamePlaceholder" : "topic.unnamedPlaceholder");
    if (tsbRenameErrEl) { tsbRenameErrEl.textContent = ""; tsbRenameErrEl.hidden = true; }
    syncTopicStageUI();
    tsbTitleInput.focus?.({ preventScroll: true });
    if (initialVal) { try { tsbTitleInput.select?.(); } catch {} }
  }
  function cancelStageTitleRename(opts = {}) {
    const had = !!tsbRenameState;
    tsbRenameState = null;
    if (!opts.keepMergeBar) hideTopicMergeBar("stage");
    if (tsbRenameErrEl) { tsbRenameErrEl.textContent = ""; tsbRenameErrEl.hidden = true; }
    if (!opts.skipSync) syncTopicStageUI();
    if (had && opts.restoreFocus) tsbTitleBtn?.focus?.({ preventScroll: true });
  }
  function cancelNotesTopicRename(opts = {}) {
    const st = nbRenameState;
    if (!st) return;
    nbRenameState = null;
    if (!opts.keepMergeBar) hideTopicMergeBar("notes");
    st.form?.remove?.();
    st.wrap?.classList?.remove?.("is-renaming");
    if (st.itemBtn) {
      if (st.prevTabIndex === null) st.itemBtn.removeAttribute?.("tabindex");
      else st.itemBtn.setAttribute?.("tabindex", st.prevTabIndex);
      st.itemBtn.removeAttribute?.("aria-hidden");
    }
    renderCollieThreadsMenu();
    if (opts.restoreFocus && st.rootId && typeof CSS?.escape === "function") {
      thPopList?.querySelector?.(`.th-pop-item[data-th-pick="${CSS.escape(st.rootId)}"]`)?.focus?.({ preventScroll: true });
    }
  }
  function startNotesTopicRename(triggerBtn, opts = {}) {
    const wrap = !globalThis.__collieDemo ? triggerBtn?.closest?.(".th-row-wrap") : null;
    if (!wrap) return;
    if (tsbRenameState) cancelStageTitleRename();
    if (nbRenameState) cancelNotesTopicRename();
    hideTopicMergeBar("all");
    const rootId = String(triggerBtn.dataset.thRenameRoot || "").trim();
    const fromTopic = cleanTopicText(triggerBtn.dataset.thRenameTopic || "");
    const initialVal = typeof opts.initialValue === "string" ? opts.initialValue : fromTopic;
    const itemBtn = wrap.querySelector?.(".th-pop-item") || null;
    const prevTabIndex = itemBtn?.getAttribute?.("tabindex") ?? null;
    if (itemBtn) { itemBtn.setAttribute?.("tabindex", "-1"); itemBtn.setAttribute?.("aria-hidden", "true"); }
    const form = mkTopicEl("form", "th-inline-form");
    const input = mkTopicEl("input", "th-inline-input", "", { "aria-label": tx(fromTopic ? "topic.renameInputAria" : "topic.nameAria") });
    Object.assign(input, {
      type: "text", maxLength: TOPIC_RENAME_MAX_RUNES, autocomplete: "off", spellcheck: false, enterKeyHint: "done", value: initialVal,
      placeholder: tx(fromTopic ? "topic.renamePlaceholderShort" : "topic.unnamedPlaceholderShort"),
    });
    form.appendChild(input); wrap.classList.add("is-renaming"); wrap.appendChild(form);
    nbRenameState = { rootId, fromTopic, wrap, form, input, itemBtn, prevTabIndex };
    wireTopicRenameInput(input, form, {
      surface: "notes",
      getCtx: () => ({ rootId, fromTopic }),
      isActive: () => !!(nbRenameState && nbRenameState.input === input),
      onCancel: cancelNotesTopicRename,
    });
    input.focus?.({ preventScroll: true });
    if (initialVal) { try { input.select?.(); } catch {} }
  }
  async function submitTopicRename(surface, ctx, rawInput, opts = {}) {
    if (topicRenameBusy) return false;
    const fromTopic = cleanTopicText(ctx?.fromTopic || "");
    const v = validateTopicRenameValue(rawInput, fromTopic);
    const failSurface = (msg, showEmpty = false, toastOpts = null) => {
      if (surface === "stage") updateStageRenameFeedback(v, msg, { showEmptyErr: showEmpty });
      else { toast?.(msg || v.message, "attn", toastOpts); if (opts.fromBlur) cancelNotesTopicRename(); }
    };
    if (v.noop || (opts.fromBlur && v.reason === "empty")) {
      if (surface === "stage") cancelStageTitleRename({ restoreFocus: !opts.fromBlur });
      else cancelNotesTopicRename({ restoreFocus: !opts.fromBlur });
      return true;
    }
    if (!v.ok) { failSurface("", true); return false; }
    topicRenameBusy = true;
    let lastServerErr = "", inFlightAnchor = null;
    if (surface === "stage") updateStageRenameFeedback(v);
    if (topicMergePending?.confirmBtn) topicMergePending.confirmBtn.disabled = true;
    try {
      let body, localEntryIDs = [], localWorkers = [];
      if (fromTopic) body = { from: fromTopic, to: v.value };
      else {
        const rootId = String(ctx?.rootId || "").trim();
        if (!/^e\d+$/.test(rootId)) {
          lastServerErr = tx("topic.errNoPersistedEntries");
          failSurface(lastServerErr); return false;
        }
        const curTh = resolveThread(computeReplyThreads(allKnownEntries()), rootId, rootId);
        localEntryIDs = Array.isArray(curTh?.entryIDs) ? curTh.entryIDs.filter((id) => /^e\d+$/.test(id || "")) : [rootId];
        localWorkers = Object.entries(curTh?.workerLinks || {}).filter(([n, l]) => n && l?.owns).map(([n]) => n);
        body = { thread_root: rootId, to: v.value };
      }
      if (!opts.allowMerge) body.reject_merge = true;
      const preOpenThread = activeThreadRoot ? resolveActiveTopicThread() : null;
      const openStageMatched = !!(activeThreadRoot && ((ctx.rootId && activeThreadRoot === ctx.rootId) || (fromTopic && preOpenThread?.topic === fromTopic)));
      const preOpenRoot = openStageMatched ? activeThreadRoot : "", preOpenSeq = tdOpenSeq;
      if (openStageMatched) {
        inFlightAnchor = { oldRootId: preOpenRoot || ctx.rootId || "", to: v.value, newRootId: "", at: Date.now() };
        pendingTopicRenameAnchor = inFlightAnchor;
      }
      const res = await api("/api/super/topics/organize", { body });
      const finalTo = cleanTopicText(res?.to || v.value);
      const nextRoot = String(res?.root_id || ctx.rootId || "").trim();
      if (inFlightAnchor && pendingTopicRenameAnchor === inFlightAnchor) {
        pendingTopicRenameAnchor = { oldRootId: preOpenRoot || ctx.rootId || "", to: finalTo, newRootId: nextRoot, at: Date.now() };
      }
      hideTopicMergeBar("all");
      if (surface === "stage") cancelStageTitleRename({ skipSync: true });
      else cancelNotesTopicRename();
      applyOptimisticTopicRenameLocal({ ...ctx, fromTopic, entryIDs: localEntryIDs, workers: localWorkers }, finalTo, res);
      let needColdReload = false;
      if (openStageMatched && activeThreadRoot && preOpenSeq === tdOpenSeq) {
        if (nextRoot && nextRoot !== activeThreadRoot) { activeThreadRoot = activeThreadAnchor = nextRoot; syncTopicFilterHash(nextRoot); }
        _topicFilterFallbackTopic = finalTo;
        resetTopicPaging(); tdRootFetchTried.clear(); _lastMarkedRoot = null;
        needColdReload = !resolveThread(computeReplyThreads(allKnownEntries()), activeThreadRoot, activeThreadAnchor);
      }
      renderCollieThreadsMenu(); syncTopicStageUI();
      if (activeThreadRoot && needColdReload) reconcileThreadDrawerAfterTopicRevision(activeThreadRoot, finalTo);
      else if (view === "collie") renderSuper({ force: true, noEnterAnim: true });
      if (typeof loadSuper === "function") loadSuper().catch?.(() => {});
      toast?.(tx((opts.allowMerge || res?.merge_target) ? "topic.mergedToast" : !fromTopic ? "topic.namedToast" : "topic.renamedToast", "", { to: finalTo }));
      return true;
    } catch (err) {
      if (inFlightAnchor && pendingTopicRenameAnchor === inFlightAnchor) pendingTopicRenameAnchor = null;
      if (err?.status === 409 && err?.code === "merge_conflict" && err.data) {
        showTopicMergeBar(surface, { ...ctx, fromTopic }, rawInput, err.data); return false;
      }
      lastServerErr = err?.message || tx("topic.renameFailed");
      failSurface(lastServerErr, false, err?.toastOpts || null);
      return false;
    } finally {
      topicRenameBusy = false;
      if (topicMergePending?.confirmBtn) topicMergePending.confirmBtn.disabled = false;
      if (surface === "stage" && tsbRenameState && tsbTitleInput) {
        updateStageRenameFeedback(validateTopicRenameValue(tsbTitleInput.value, tsbRenameState.fromTopic), lastServerErr);
      }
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
    const isCurrentReload = () => !!(tdTopicRevisionReload?.openSeq === seq && tdTopicRevisionReload?.gen === gen && seq === tdOpenSeq && activeThreadRoot === targetRoot);
    const runReload = () => {
      if (!isCurrentReload()) return;
      if (expectedRev && (sup?.chat_revision || 0) !== expectedRev) { tdTopicRevisionReload = null; return; }
      fetchThreadTopic("topic", reloadTopic, isCurrentReload, "", { tail: true }).then((fetched) => {
        if (!isCurrentReload()) return;
        tdTopicRevisionReload = null;
        if (!fetched) { exitTopicFilter(); return; }
        if (fetched.root_id && fetched.root_id !== activeThreadRoot) {
          activeThreadRoot = fetched.root_id; activeThreadAnchor = fetched.latest_id || fetched.root_id;
          syncTopicFilterHash(activeThreadRoot);
        }
        syncTopicStageUI();
        if (view === "collie") renderSuper({ force: true, noEnterAnim: true });
      }).catch(() => { if (isCurrentReload()) { tdTopicRevisionReload = null; exitTopicFilter(); } });
    };
    Promise.resolve().then(runReload);
  }

  // ── Topic Stage Bar & Composer Anchor Event Wiring ──
  for (const el of [tsbExitBtn, tsbMobBackBtn, ctaExitBtn]) el?.addEventListener("click", (e) => { e.preventDefault(); exitTopicFilter(); });
  tsbTitleBtn?.addEventListener("click", (e) => { e.preventDefault(); if (tsbTitleBtn.classList?.contains?.("is-renameable")) startStageTitleRename(); });
  if (tsbTitleInput && tsbRenameForm) {
    wireTopicRenameInput(tsbTitleInput, tsbRenameForm, {
      surface: "stage", getCtx: () => tsbRenameState, isActive: () => !!tsbRenameState,
      onInput: () => updateStageRenameFeedback(validateTopicRenameValue(tsbTitleInput.value, tsbRenameState.fromTopic)),
      onCancel: cancelStageTitleRename,
    });
  }
  if (tsbMoreList && !_tsbHasNativeFocusGroup) {
    tsbMoreList.setAttribute("role", "menu");
    for (const btn of tsbMoreList.querySelectorAll(".tsb-more-item")) btn.setAttribute("role", "menuitem");
    tsbMoreList.addEventListener("keydown", (e) => {
      if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) return;
      const items = [...tsbMoreList.querySelectorAll(".tsb-more-item:not([hidden]):not(:disabled)")];
      if (!items.length) return;
      e.preventDefault();
      const idx = items.indexOf(document.activeElement);
      items[e.key === "Home" ? 0 : e.key === "End" ? items.length - 1 : (idx + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]?.focus?.({ preventScroll: true });
    });
  }
  tsbMoreBtn?.addEventListener("click", (e) => { e.preventDefault(); e.stopPropagation(); isTsbMoreOpen() ? closeTsbMoreMenu() : openTsbMoreMenu({ focusFirst: e.detail === 0 }); });
  tsbMoreBtn?.addEventListener("keydown", (e) => { if (e.key === "ArrowDown") { e.preventDefault(); openTsbMoreMenu({ focusFirst: true }); } });
  tsbMoreMenu?.addEventListener("toggle", (e) => {
    const open = e.newState === "open";
    tsbMoreBtn?.setAttribute?.("aria-expanded", open ? "true" : "false");
    if (open) positionTsbMoreFallback();
    else if (typeof clearPopoverAnchorStyles === "function") clearPopoverAnchorStyles(tsbMoreMenu);
  });
  tsbMoreMenu?.addEventListener("click", (e) => {
    const btn = e.target?.closest?.(".tsb-more-item[data-tsb-act]");
    if (!btn || btn.disabled) return;
    e.preventDefault(); e.stopPropagation();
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
      const inOwn = surf === "stage" ? tsbRenameForm?.contains?.(e.target) : nbRenameState?.form?.contains?.(e.target);
      if (!inOwn) surf === "notes" ? cancelNotesTopicRename() : cancelStageTitleRename();
    }
    if (isTsbMoreOpen() && !tsbMoreMenu?.contains?.(e.target) && !tsbMoreBtn?.contains?.(e.target)) closeTsbMoreMenu();
  });
  $("#super-thread")?.addEventListener("click", (e) => {
    const dir = activeThreadRoot ? e.target?.closest?.("[data-topic-page]")?.dataset?.topicPage : "";
    if (dir === "before" || dir === "after") { e.preventDefault(); e.stopPropagation(); loadThreadPage(dir, { auto: false }); }
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key !== "Escape" || ev.defaultPrevented || ev.isComposing || ev.keyCode === 229) return;
    if (isTsbMoreOpen()) { ev.preventDefault(); closeTsbMoreMenu({ restoreFocus: true }); return; }
    if (topicMergePending) { ev.preventDefault(); dismissTopicMergeBar({ restoreFocus: true }); return; }
    if (tsbRenameState) { ev.preventDefault(); cancelStageTitleRename({ restoreFocus: true }); return; }
    if (nbRenameState) { ev.preventDefault(); cancelNotesTopicRename({ restoreFocus: true }); return; }
    if (view !== "collie" || !activeThreadRoot) return;
    if (document.querySelector?.('dialog[open], [popover="auto"]:popover-open')
      || superSearchOpen || pickOpen || dirCtx || chpOpen || sideOverlayOpen || openInlineDecisionId
      || (typeof isSuperCiteSuggestOpen === "function" && isSuperCiteSuggestOpen())
      || (notesOpen && typeof isWideNotesViewport === "function" && !isWideNotesViewport())
      || activeWorkerKey || $("#app")?.classList?.contains("has-worker") || $("#app")?.classList?.contains("has-file")
      || ($("#file-view") && !$("#file-view").hidden)) return;
    ev.preventDefault();
    exitTopicFilter();
  });
