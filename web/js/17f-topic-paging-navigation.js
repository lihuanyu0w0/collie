  function getActiveTopicSendContext() {
    if (!activeThreadRoot) return null;
    const { th, entries } = resolveFilteredSuperEntries(allKnownEntries()) || {};
    const topic = cleanTopicText(th?.topic || _topicFilterFallbackTopic || "");
    if (topic) {
      return { rootId: th?.rootId || activeThreadRoot, topic, re: null, replyTo: "" };
    }
    // Untitled pure reply-chain thread has no topic string to attribute to: keep chaining onto the thread's latest entry.
    const list = entries?.length ? entries : (th?.list || []);
    const targetMsg = [...list].reverse().find((m) => m?.id && !isPendingChatDelete(m.id) && m.role !== "event")
      || (th?.latest?.id && !isPendingChatDelete(th.latest.id) ? th.latest : (/^e\d+$/.test(activeThreadRoot || "") ? { id: activeThreadRoot, role: "collie", text: "" } : null));
    const re = targetMsg?.id ? { entry: targetMsg.id, who: typeof threadWhoLabel === "function" ? threadWhoLabel(targetMsg) : identityDisplayName(), text: targetMsg.text || "" } : null;
    return { rootId: th?.rootId || activeThreadRoot, topic: "", re, replyTo: targetMsg?.id || "" };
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
    const missId = !pendingTopicSwitch && !tdLoadingRoot && !tdPageBusy && !th?.hasNewer && /^e\d+$/.test(th?.latest?.id || "") && !picked.has(th.latest.id) ? th.latest.id : "";
    if (missId && !tdRootFetchTried.has(`${activeThreadRoot}|${missId}`)) {
      const s = tdOpenSeq, r = activeThreadRoot;
      Promise.resolve().then(() => { if (!pendingTopicSwitch && s === tdOpenSeq && activeThreadRoot === r) ensureTopicSliceLoaded(r, "", missId, s, { defaultBottom: true }); });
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
      has_newer: (dir === "before" ? prev.has_newer : res.has_newer) || (ids.length > 0 && !!newer.latest_id && ids.at(-1) !== newer.latest_id),
    };
  }
  function syncThreadTopicTail() {
    const topic = activeThreadTopic();
    if (topic?.has_newer == null) return false;
    const key = normalizeTopicKey(topic.topic), last = entryIdNum(topic.latest_id);
    const match = (t) => key && t.topic ? normalizeTopicKey(t.topic) === key : (t.root_id === topic.root_id || t.entry_ids?.includes(topic.latest_id));
    const live = sup.topics?.find(match) || sup.threads?.find(match);
    if (!live || entryIdNum(live.latest_id) <= last) return false;
    const prevRoot = topic.root_id || "";
    const isSyntheticEmpty = !!(prevRoot && !/^e\d+$/.test(prevRoot) && !(topic.entry_ids?.length) && last === 0);
    const liveRoot = /^e\d+$/.test(live.root_id || "") ? live.root_id : "";
    const next = {
      ...topic,
      ...(isSyntheticEmpty && liveRoot ? { root_id: liveRoot } : {}),
      latest_id: live.latest_id,
      latest_at: live.latest_at,
      latest_role: live.latest_role,
      ...(live.preview ? { preview: live.preview } : {}),
      ...(isSyntheticEmpty && live.topic ? { topic: live.topic } : {}),
      ...(isSyntheticEmpty && live.title ? { title: live.title } : {}),
      ...(isSyntheticEmpty && live.full_title ? { full_title: live.full_title } : {}),
      ...(isSyntheticEmpty && typeof live.closed === "boolean" ? { closed: live.closed } : {}),
      ...(isSyntheticEmpty && typeof live.stuck === "boolean" ? { stuck: live.stuck } : {}),
      has_newer: true,
    };
    const byId = new Map((sup.entries || []).map((e) => [e.id, e]));
    const liveIds = Array.isArray(live.entry_ids) && live.entry_ids.length
      ? live.entry_ids
      : (isSyntheticEmpty ? [live.root_id, live.latest_id].filter((id) => /^e\d+$/.test(id || "")) : []);
    const lastIdx = last > 0 ? liveIds.indexOf(topic.latest_id) : -1;
    const ids = liveIds.includes(live.latest_id)
      ? [...new Set(liveIds)].filter((id) => entryIdNum(id) > last).sort((a, b) => entryIdNum(a) - entryIdNum(b))
      : [];
    const allInSup = ids.length > 0 && ids.every((id) => byId.has(id));
    const migrateSyntheticRoot = (migratedTopic, entriesToCache) => {
      const migratedRoot = migratedTopic.root_id || "";
      _threadTopicDetail = { ..._threadTopicDetail, topic: migratedTopic };
      if (typeof _topicInfoCache !== "undefined") _topicInfoCache = null;
      if (!isSyntheticEmpty || !migratedRoot || migratedRoot === prevRoot) return;
      if (typeof tsLRUDel === "function") tsLRUDel(prevRoot, key);
      else if (typeof _topicSliceLRU !== "undefined" && _topicSliceLRU?.delete) _topicSliceLRU.delete(prevRoot);
      if (entriesToCache?.length && typeof tsLRUSave === "function") tsLRUSave(_threadTopicDetail, entriesToCache);
      if (activeThreadRoot === prevRoot) {
        activeThreadRoot = migratedRoot;
        if (typeof migrateLastUnpinnedTopicRoot === "function") migrateLastUnpinnedTopicRoot(prevRoot, migratedRoot, migratedTopic.topic || "");
        if (!activeThreadAnchor || activeThreadAnchor === prevRoot || !/^e\d+$/.test(activeThreadAnchor)) {
          activeThreadAnchor = migratedTopic.latest_id || migratedRoot;
        }
        if (migratedTopic.topic) _topicFilterFallbackTopic = cleanTopicText(migratedTopic.topic);
        if (typeof syncTopicFilterHash === "function") syncTopicFilterHash(migratedRoot);
        if (typeof _tsbUiSig !== "undefined") _tsbUiSig = "";
        if (typeof _lastMarkedRoot !== "undefined" && _lastMarkedRoot === prevRoot) _lastMarkedRoot = null;
        if (typeof _nbWkFoldRoot !== "undefined" && _nbWkFoldRoot === prevRoot) _nbWkFoldRoot = migratedRoot;
        if (typeof _nbWkExpRoot !== "undefined" && _nbWkExpRoot === prevRoot) _nbWkExpRoot = migratedRoot;
        if (typeof tsbRenameState !== "undefined" && tsbRenameState && tsbRenameState.rootId === prevRoot) tsbRenameState.rootId = migratedRoot;
        if (typeof _topicScrollPos !== "undefined" && _topicScrollPos?.has?.(prevRoot)) {
          const rec = _topicScrollPos.get(prevRoot);
          _topicScrollPos.delete(prevRoot);
          _topicScrollPos.set(migratedRoot, { ...rec, rootId: migratedRoot });
        }
        if (typeof tdRootFetchTried !== "undefined" && tdRootFetchTried?.size) {
          for (const tk0 of [...tdRootFetchTried]) if (tk0.startsWith(`${prevRoot}|`)) tdRootFetchTried.delete(tk0);
        }
      }
    };
    if (isSyntheticEmpty) {
      if (live.workers?.length) next.workers = [...new Set([...(topic.workers || []), ...live.workers])];
      if (Array.isArray(live.active_workers)) next.active_workers = live.active_workers;
      if (live.worker_links && typeof live.worker_links === "object") next.worker_links = { ...(topic.worker_links || {}), ...live.worker_links };
      if (!topic.has_newer && allInSup) {
        const total = Math.max(ids.length, typeof live.total_count === "number" ? live.total_count : 0);
        const hasOlderGap = !!(live.missing_root || total > ids.length || (liveRoot && !ids.includes(liveRoot)));
        const bridgedEntries = ids.map((id) => byId.get(id));
        Object.assign(next, {
          root_id: liveRoot || ids[0] || prevRoot,
          entry_ids: ids,
          total_count: total,
          reply_count: Math.max(0, total - 1),
          has_older: hasOlderGap,
          has_newer: false,
          totalUnknown: false,
          parent_ids: { ...topic.parent_ids, ...live.parent_ids },
          worker_reports: { ...topic.worker_reports, ...live.worker_reports },
        });
        mergeTdEntries(bridgedEntries, next.entry_ids);
        if (tdPageError) tdPageError = "";
        if (tdPageNoProgress) tdPageNoProgress = "";
        migrateSyntheticRoot(next, bridgedEntries);
        return true;
      }
      migrateSyntheticRoot({ ...next, has_newer: false, totalUnknown: true }, []);
      return true;
    }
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
    const prevActiveRoot = activeThreadRoot || "";
    if (prevRoot && prevRoot !== topic.root_id) {
      tsLRUSaveActive();
      tdEntries = [];
    }
    if ((prevRoot && prevRoot !== topic.root_id) || (prevActiveRoot && prevActiveRoot !== topic.root_id)) {
      tdRootFetchTried.clear();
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
    if (!value || (key === "entry" && !/^e\d+$/.test(value))) return null;
    const revision = sup.chat_revision || 0, ids = activeThreadTopic()?.entry_ids;
    const cursor = direction ? (direction === "before" ? ids?.[0] : ids?.at(-1)) : "";
    if (direction && !/^e\d+$/.test(cursor || "")) return null;
    const page = direction ? `&${direction}=${encodeURIComponent(cursor)}` : "";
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
    if (pendingTopicSwitch) return false;
    const topic = activeThreadTopic(), hasDir = (t) => !!(dir === "before" ? t?.has_older : t?.has_newer);
    if (!opts.auto && dir === "before" && !topic && activeThreadRoot && !tdPageBusy && !tdLoadingRoot) {
      tdPageError = "";
      return ensureTopicSliceLoaded(activeThreadRoot, "", activeThreadAnchor || activeThreadRoot, tdOpenSeq, { defaultBottom: true, forceFetch: true });
    }
    if (tdPageBusy || !hasDir(topic) || (opts.auto && (tdPageError === dir || tdPageNoProgress === dir))) return false;
    const seq = tdOpenSeq, startRoot = activeThreadRoot, cur = () => seq === tdOpenSeq && !!activeThreadRoot && activeThreadRoot === startRoot && !pendingTopicSwitch, edge = (t) => dir === "before" ? t?.entry_ids?.[0] : t?.entry_ids?.at(-1);
    const prevLen = topic.entry_ids?.length || 0, prevEdge = edge(topic);
    const entryTarget = [topic.entry_ids?.includes(activeThreadAnchor) ? activeThreadAnchor : "", topic.entry_ids?.[0], activeThreadRoot].find((id) => /^e\d+$/.test(id || "")) || "";
    if (!/^e\d+$/.test(prevEdge || "") || !entryTarget || /^topic:/i.test(topic.root_id || "") || /^topic:/i.test(activeThreadRoot || "")) {
      if (/^e\d+$/.test(topic.latest_id || "") && !tdLoadingRoot && !tdPageBusy) {
        return ensureTopicSliceLoaded(activeThreadRoot, "", topic.latest_id, tdOpenSeq, { defaultBottom: true, forceFetch: !opts.auto });
      }
      return false;
    }
    if (opts.auto) tdPageLastTriggerAt = performance.now();
    else if (tdPageNoProgress === dir) tdPageNoProgress = "";
    const sc = view === "collie" ? viewScroller("collie") : null, snap = sc ? captureColliePos(sc) : null;
    tdPageBusy = dir;
    if (typeof _tdLoadLock !== "undefined") _tdLoadLock.pageSeq = seq;
    if (tdPageError === dir) tdPageError = "";
    if (view === "collie") renderSuper({ noEnterAnim: true, ...(snap ? { restore: snap, once: true } : {}) });
    let grew = false;
    try {
      const res = await fetchThreadTopic("entry", entryTarget, cur, dir);
      if (!cur()) return false;
      if (!res) tdPageError = dir;
      else {
        grew = (res.entry_ids?.length || 0) > prevLen || edge(res) !== prevEdge;
        if (!grew && hasDir(res)) tdPageNoProgress = dir;
        else if (tdPageNoProgress === dir) tdPageNoProgress = "";
      }
    } catch { if (cur()) tdPageError = dir; }
    finally {
      const lk = typeof _tdLoadLock !== "undefined" ? _tdLoadLock : null;
      if (cur()) {
        if (!lk || lk.pageSeq === seq) { tdPageBusy = ""; if (lk) lk.pageSeq = 0; }
        if (opts.auto) tdPageLastTriggerAt = performance.now();
        if (view === "collie") {
          const post = sc ? ((dir === "before" && typeof ScrollController !== "undefined" && typeof ScrollController.capturePrependAnchor === "function") ? ScrollController.capturePrependAnchor(sc) : captureColliePos(sc)) : snap;
          renderSuper({ noEnterAnim: true, earlierPrepend: dir === "before" && !tdPageError, ...(post ? { restore: post, once: true } : {}) });
        }
      } else if (lk && lk.pageSeq === seq) {
        tdPageBusy = "";
        lk.pageSeq = 0;
        if (activeThreadRoot && view === "collie") renderSuper({ noEnterAnim: true });
      }
    }
    return grew;
  }
  function maybeAutoLoadTopicPage(opts = {}) {
    if (!activeThreadRoot || view !== "collie" || pendingTopicSwitch || tdPageBusy || tdLoadingRoot || (typeof isLayoutGliding === "function" && isLayoutGliding())) return false;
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
    const parked = box.querySelector(`.is-layout-parked[data-id="${id}"]`);
    if (parked?._collieDeferredItem && typeof unparkSuperRowBatch === "function") {
      unparkSuperRowBatch(box.parentElement, [parked]);
    }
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
      if (typeof unparkNearViewportRows === "function") unparkNearViewportRows(sc);
    }
    target.classList?.add?.("flash", "is-flash-soft");
    flashEntry = { id: focusId, until: Date.now() + 1400, soft: true, sourceId: "" };
    setTimeout(() => target.classList?.remove?.("flash", "is-flash-soft"), 1400);
    return true;
  }
  function hasTopicSliceMissing(th, focusMsgId = "") {
    if (!th) return true;
    if (th.localOnly) return false;
    const isPagedEmpty = !!th.paged && !(th.totalCount > 0) && !(th.entryIDs?.length) && !th.hasOlder && !th.hasNewer
      && !/^e\d+$/.test(th.latest?.id || "") && !/^e\d+$/.test(focusMsgId || "");
    if (!th.list?.length) return !isPagedEmpty;
    return !!th.missingRoot || !!th.workerLinksTrimmed
      || ((th.totalCount || 0) > th.list.length && !th.paged)
      || (Array.isArray(th.entryIDs) && th.list.length < new Set(th.entryIDs).size)
      || [th.latest?.id, focusMsgId].some((id) => /^e\d+$/.test(id || "") && !th.list.some((m) => m?.id === id));
  }
  function ensureTopicSliceLoaded(rootId, focusMsgId, anchorId, seq, opts = {}, knownInfo = null) {
    const th = resolveThread(knownInfo || computeReplyThreads(allKnownEntries()), rootId, anchorId || rootId);
    const stubMismatch = !!(th?.localOnly && ((/^e\d+$/.test(rootId) && th.rootId !== rootId && !th.list?.some((m) => m?.id === rootId)) || (_topicFilterFallbackTopic && !th.topic)));
    if ((!stubMismatch && !hasTopicSliceMissing(th, focusMsgId)) || opts._loaded || tdLoadingRoot || pendingTopicSwitch) return false;
    const fetchKey = [focusMsgId, anchorId, rootId].find((x) => /^e\d+$/.test(x || "")) || "", triedKey = `${rootId}|${fetchKey || _topicFilterFallbackTopic}`;
    if ((!fetchKey && !_topicFilterFallbackTopic) || (!opts.forceFetch && tdRootFetchTried.has(triedKey))) return false;
    tdRootFetchTried.add(triedKey);
    let expectedRoot = rootId;
    const cur = () => seq === tdOpenSeq && activeThreadRoot === rootId && !pendingTopicSwitch;
    tdLoadingRoot = true;
    if (typeof _tdLoadLock !== "undefined") { _tdLoadLock.rootSeq = seq; _tdLoadLock.rootTriedKey = triedKey; }
    if (view === "collie") { flushParkedSuperRows({ skipScrollAdjust: true, discardDeferred: true }); renderSuper({ noEnterAnim: true }); }
    (async () => {
      try {
        const fo = opts.defaultBottom && !focusMsgId ? { tail: true } : null;
        const fetched = fetchKey ? await fetchThreadTopic("entry", fetchKey, cur, "", fo) : await fetchThreadTopic("topic", _topicFilterFallbackTopic, cur, "", fo);
        if (cur() && fetched?.root_id) {
          const prevActiveRoot = activeThreadRoot;
          if (fetched.root_id !== activeThreadRoot) {
            activeThreadRoot = expectedRoot = fetched.root_id;
            if (!/^e\d+$/.test(activeThreadAnchor || "")) activeThreadAnchor = fetched.latest_id || fetched.root_id;
            syncTopicFilterHash(activeThreadRoot);
          }
          if (fetched.topic && !_topicFilterFallbackTopic) _topicFilterFallbackTopic = cleanTopicText(fetched.topic);
          const effTopic = cleanTopicText(fetched.topic || _topicFilterFallbackTopic || "");
          if (prevActiveRoot && fetched.root_id !== prevActiveRoot && typeof _recentMatches === "function" && _recentMatches({ rootId: prevActiveRoot, topic: effTopic })) {
            if (typeof migrateLastUnpinnedTopicRoot === "function") migrateLastUnpinnedTopicRoot(prevActiveRoot, fetched.root_id, effTopic);
          } else if (effTopic && typeof rememberRecentUnpinnedTopic === "function") {
            rememberRecentUnpinnedTopic({ rootId: fetched.root_id, topic: effTopic });
          }
          if (typeof markTopicRead === "function") {
            const fetchedEntries = allKnownEntries();
            const fetchedInfo = computeReplyThreads(fetchedEntries);
            const fetchedTh = resolveThread(fetchedInfo, fetched.root_id, fetched.latest_id || fetched.root_id);
            if (fetchedTh) markTopicRead(fetchedTh, null, { entries: fetchedEntries, threadInfo: fetchedInfo, skipSuperRender: true });
          }
        }
        else if (cur() && !fetched) tdPageError = "before";
      } catch { if (cur()) tdPageError = "before"; }
      finally {
        const lk = typeof _tdLoadLock !== "undefined" ? _tdLoadLock : null;
        if (seq === tdOpenSeq && activeThreadRoot === expectedRoot) {
          if (!lk || lk.rootSeq === seq) { tdLoadingRoot = false; if (lk) { lk.rootSeq = 0; lk.rootTriedKey = ""; } }
          if (activeThreadRoot && view === "collie") {
            syncTopicStageUI();
            const sc = !focusMsgId ? viewScroller("collie") : null, snap = sc && sc.scrollTop > 0 && !isCollieNearBottom(sc) ? captureColliePos(sc) : null;
            renderSuper({ force: true, noEnterAnim: true, ...(focusMsgId ? {} : snap ? { restore: snap, once: true } : { scrollBottom: opts.defaultBottom !== false }) });
            if (focusMsgId) focusEntryInTopicStage(focusMsgId);
          }
        } else if (lk && lk.rootSeq === seq) {
          tdLoadingRoot = false;
          lk.rootSeq = 0;
          lk.rootTriedKey = "";
          if (activeThreadRoot && view === "collie") renderSuper({ noEnterAnim: true });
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
    if ((!opts._departSnap && (!sc || sc.clientHeight <= 0)) || view !== "collie") return null;
    let snap = opts._departSnap || captureColliePos(sc);
    if (!snap) return null;
    const lr = !opts._departSnap && typeof ScrollController?.activeRestore === "function" ? ScrollController.activeRestore() : null;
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
          if (st.root_id !== activeThreadRoot) {
            const prevActiveRoot = activeThreadRoot;
            activeThreadRoot = st.root_id;
            if (typeof migrateLastUnpinnedTopicRoot === "function") migrateLastUnpinnedTopicRoot(prevActiveRoot, st.root_id, st.topic || "");
            syncTopicFilterHash(activeThreadRoot);
          }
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
    if (resetNb) { _nbWkFoldRoot = ""; _nbWkExpRoot = ""; notesWbExpanded.clear(); }
  };
  var _topicFilterOrigin = "";
  function clearMismatchedReplyToForTopic(targetTopic = "") {
    if (typeof replyTo === "undefined" || !replyTo) return false;
    const nextTopic = typeof cleanTopicText === "function" ? cleanTopicText(targetTopic) : String(targetTopic || "").trim();
    const replyTopic = typeof cleanTopicText === "function" ? cleanTopicText(replyTo.topic || "") : String(replyTo.topic || "").trim();
    const sameTopic = !!(nextTopic && replyTopic && (
      replyTopic === nextTopic
      || (typeof normalizeTopicKey === "function" && normalizeTopicKey(replyTopic) === normalizeTopicKey(nextTopic))
    ));
    if (sameTopic) return false;
    if (replyTo.mode === "supplement") {
      const inp = typeof $ === "function" ? $("#super-input") : null;
      if (inp) {
        if (replyTo.entry && typeof setInlineDraft === "function") setInlineDraft(replyTo.entry, inp.value);
        inp.value = "";
        if (typeof grow === "function") grow(inp);
      }
    }
    if (typeof setReply === "function") setReply(null);
    else replyTo = null;
    return true;
  }
  function commitTopicFilter(canonRoot, focusMsgId, anchorId, opts, info, prev) {
    const sc = view === "collie" ? viewScroller("collie") : null;
    const departingRoot = activeThreadRoot;
    const departingTopic = typeof _topicFilterFallbackTopic !== "undefined" ? _topicFilterFallbackTopic : "";
    const wasToday = typeof todayViewActive !== "undefined" && !!todayViewActive;
    const fromTarget = wasToday
      ? { type: "today" }
      : (departingRoot ? { type: "topic", rootId: departingRoot, topic: departingTopic } : { type: "main" });
    const resolvedPre = resolveThread(info, canonRoot, anchorId || focusMsgId || canonRoot);
    let fallbackEntryTopic = "";
    if (!opts.fallbackTopic && !resolvedPre?.topic && info?.byId) {
      let cur = info.byId.get(canonRoot) || info.byId.get(focusMsgId) || null;
      for (let hop = 0; hop < 8 && cur && !fallbackEntryTopic; hop++) {
        fallbackEntryTopic = cleanTopicText(cur.topic || "");
        const pid = cur.re?.entry || "";
        cur = pid ? info.byId.get(pid) : null;
      }
    }
    const toTarget = { type: "topic", rootId: canonRoot, topic: cleanTopicText(opts.fallbackTopic || resolvedPre?.topic || fallbackEntryTopic || "") };
    const slideDir = (!opts.immediate && !opts.skipSlideAnim && (wasToday || departingRoot !== canonRoot))
      ? _tfResolveDir(fromTarget, toTarget)
      : "";
    _topicFilterOrigin = wasToday ? "today" : "";
    if (wasToday) {
      if (typeof _todaySavedMainPos !== "undefined" && _todaySavedMainPos) {
        _topicFilterSavedMainPos = _todaySavedMainPos;
      }
      if (typeof exitTodayView === "function") {
        exitTodayView({ enteringTopic: true, skipHash: true, immediate: !!opts.immediate });
      }
    } else if (prev !== canonRoot && typeof _todaySavedScrollPos !== "undefined") {
      _todaySavedScrollPos = null;
    }
    if ((opts._departSnap || (sc && sc.clientHeight > 0)) && departingRoot !== canonRoot && !(wasToday && !departingRoot)) saveViewScrollPos(sc, opts);
    clearStageTransient();
    clearMismatchedReplyToForTopic(toTarget.topic);
    if (typeof cancelSuperRichLayoutSync === "function") cancelSuperRichLayoutSync();
    if (departingRoot !== canonRoot) _resetTopicScroll(false);
    const resolved = resolveThread(info, canonRoot, anchorId || focusMsgId || canonRoot);
    if (prev !== canonRoot) { _nbWkFoldRoot = ""; _nbWkExpRoot = ""; notesWbExpanded.clear(); }
    activeThreadRoot = canonRoot;
    activeThreadAnchor = anchorId || focusMsgId || resolved?.latest?.id || canonRoot;
    _topicFilterFallbackTopic = cleanTopicText(opts.fallbackTopic || resolved?.topic || "");
    if (!opts?.skipRecentRecord) {
      rememberRecentUnpinnedTopic({ rootId: canonRoot, topic: _topicFilterFallbackTopic || resolved?.topic || "", info });
    }
    const hasExplicitTarget = !!(focusMsgId && !opts.defaultBottom);
    const explicitRestore = opts.restoreSnap || (typeof opts.restoreScrollTop === "number" && opts.restoreScrollTop >= 0 ? { atBottom: false, scrollTop: opts.restoreScrollTop } : null);
    const savedTopic = (!hasExplicitTarget && !explicitRestore && !opts.ignoreSavedPos) ? getSavedTopicScrollPos(canonRoot, _topicFilterFallbackTopic) : null;
    const restoreTarget = explicitRestore || (savedTopic?.snap && !savedTopic.snap.atBottom ? savedTopic.snap : null);
    _topicHiddenHead = hasExplicitTarget ? 0 : restoreTarget ? _restoreHead(restoreTarget, savedTopic?.hiddenHead, allKnownEntries(), info) : -1;
    _tsbUiSig = "";
    if (!opts.skipHash) syncTopicFilterHash(canonRoot);
    else _topicFilterHashSynced = location.hash.includes("topic=");
    if (resolved && typeof markTopicRead === "function") markTopicRead(resolved, null, { entries: allKnownEntries(), threadInfo: info, skipSuperRender: true });
    syncTopicStageUI(info, null, (opts.immediate || opts._departSnap?._hadSkel) ? { immediate: !!opts.immediate, skipTopbarReads: !!opts._departSnap?._hadSkel } : null); syncActiveThreadMarks(info, { skipMenu: true }); syncNbActiveCls(canonRoot);
    const deferMenu = !opts.immediate;
    if (typeof wireMobTopicEdgeSwipe === "function") wireMobTopicEdgeSwipe();
    if (view === "collie") {
      flushParkedSuperRows({ skipScrollAdjust: true, discardDeferred: true });
      if (restoreTarget) renderSuper({ force: true, noEnterAnim: true, deferMenu, restore: restoreTarget });
      else if (hasExplicitTarget) { renderSuper({ force: true, noEnterAnim: true, deferMenu, focusTargetId: focusMsgId }); if (!focusEntryInTopicStage(focusMsgId)) renderSuper({ force: true, noEnterAnim: true, deferMenu, scrollBottom: true }); }
      else renderSuper({ force: true, noEnterAnim: true, deferMenu, scrollBottom: true });
      const box = $("#super-thread");
      if (slideDir) playTfAnim(box, slideDir, { immediate: !!opts.immediate });
      else cancelTfAnim(box);
      if (typeof cancelMobNavAnim === "function") cancelMobNavAnim(box);
    } else {
      if (deferMenu) scheduleDeferredThreadsMenuRender();
      else renderCollieThreadsMenu(info);
    }
    if (opts.focusInput && shouldAutoFocusInput()) focusNS($("#super-input"));
    if (typeof FileDrawerTabs !== "undefined") FileDrawerTabs.onTopicChanged(departingRoot || "main", canonRoot || "main");
  }
  function commitStagedTopic(staged, focusMsgId, anchorFallback, fallbackTopic, opts, prev) {
    if (prev && prev !== staged.topic.root_id) tsLRUSaveActive();
    tdOpenSeq++;
    resetTopicPaging(); tdEntries = [];
    const committed = applyFetchedTopicResult(staged);
    commitTopicFilter(committed?.root_id || staged.topic.root_id, focusMsgId, committed?.latest_id || anchorFallback, { ...opts, _loaded: true, fallbackTopic: fallbackTopic || committed?.topic || "" }, computeReplyThreads(allKnownEntries()), prev);
  }
  function enterTopicFilter(rootId, focusMsgId = "", anchorId = "", opts = {}) {
    if (!rootId) return;
    const hasPosOverride = typeof opts.restoreScrollTop === "number" || !!opts.restoreSnap || !!opts.ignoreSavedPos;
    if (!opts._loaded && !opts.forceFetch && !opts.immediate && !hasPosOverride && view === "collie" && pendingTopicSwitch) {
      const sw = pendingTopicSwitch;
      const swTk = normalizeTopicKey(sw.fallbackTopic || ""), inTk = normalizeTopicKey(opts.fallbackTopic || "");
      const sameTarget = sw.rootId === rootId || sw.rawRootId === rootId || (swTk && inTk && swTk === inTk);
      if (sameTarget && (sw.focusMsgId || "") === (focusMsgId || "") && !!sw.skipHash === !!opts.skipHash) return;
    }
    clearPendingTopicSwitch();
    const prev = activeThreadRoot, seq = ++tdOpenSeq, fallbackTopic = cleanTopicText(opts.fallbackTopic || "");
    const lockChanged = typeof releaseStaleTopicLoadLocks === "function" ? releaseStaleTopicLoadLocks({ restoreError: true }) : false;
    const allowSaved = !focusMsgId && !opts.ignoreSavedPos && typeof opts.restoreScrollTop !== "number" && !opts.restoreSnap;
    const savedHint = allowSaved ? getSavedTopicScrollPos(rootId, fallbackTopic) : null;
    const savedAnchorHint = _savedAnchor(savedHint);
    let hydratedFromLRU = false, lruRootId = "";
    if (!opts._loaded && !opts.forceFetch) {
      const lruRec = tsLRUGet(rootId, fallbackTopic, focusMsgId || savedAnchorHint);
      if (lruRec) {
        if (!_threadTopicDetail?.topic?.root_id || _threadTopicDetail.topic.root_id === lruRec.rootId) tdEntries = [];
        applyFetchedTopicResult({ revision: lruRec.revision, topic: { ...lruRec.topic }, entries: lruRec.entries });
        hydratedFromLRU = true;
        lruRootId = lruRec.rootId || "";
      }
    }
    if (!hydratedFromLRU && activeThreadTopic() && typeof syncThreadTopicTail === "function") syncThreadTopicTail();
    const allEntries = allKnownEntries(), info = computeReplyThreads(allEntries);
    const focusRoot = focusMsgId ? (info.allMsgToRoot?.get(focusMsgId) || "") : "";
    const resolved = (focusRoot ? resolveThread(info, focusRoot, focusMsgId) : null) || resolveThread(info, lruRootId || rootId, anchorId || focusMsgId || lruRootId || rootId);
    const canonRoot = resolved?.rootId || lruRootId || rootId, effAnchor = anchorId || focusMsgId || resolved?.latest?.id || canonRoot;
    const effFallback = cleanTopicText(opts.fallbackTopic || resolved?.topic || "");
    const savedAnchorId = _savedAnchor(savedHint || (allowSaved ? getSavedTopicScrollPos(canonRoot, effFallback) : null));
    const fetchKey = [focusMsgId, savedAnchorId, effAnchor, canonRoot, rootId].find((x) => /^e\d+$/.test(x || "")) || "";
    const targetCheckId = focusMsgId || savedAnchorId;
    const needFocusFetch = !!(targetCheckId && /^e\d+$/.test(targetCheckId) && !info.byId?.has(targetCheckId) && !opts._loaded && (sup.earlier || !resolved));
    const needLocalStubFetch = !!(resolved?.localOnly && ((/^e\d+$/.test(rootId) && resolved.rootId !== rootId && !resolved.list?.some((m) => m?.id === rootId)) || (effFallback && !resolved.topic)));
    const needColdFetch = !opts._loaded && !hydratedFromLRU && !!(fetchKey || effFallback) && (!!opts.forceFetch || needFocusFetch || needLocalStubFetch || hasTopicSliceMissing(resolved, targetCheckId));

    // Atomic cold/partial switch: keep activeThreadRoot and current screen untouched until slice arrives.
    if (needColdFetch && view === "collie" && !opts.immediate) {
      const triedKey = `${canonRoot}|${fetchKey || effFallback}`;
      const reqRev = sup.chat_revision || 0, revRetries = opts._revRetries || 0;
      tdRootFetchTried.add(triedKey);
      const stillCur = armPendingTopicSwitch(seq, canonRoot, effFallback, prev, { rawRootId: rootId, focusMsgId, triedKey, skipHash: !!opts.skipHash });
      if (lockChanged && pendingTopicSwitch) pendingTopicSwitch.dirty = true;
      const fo = { ...(opts.defaultBottom !== false && !focusMsgId && !savedAnchorId ? { tail: true } : {}), stageOnly: true };
      const req = fetchKey ? fetchThreadTopic("entry", fetchKey, stillCur, "", fo) : fetchThreadTopic("topic", effFallback, stillCur, "", fo);
      req.then((staged) => {
        if (!stillCur()) return;
        if (staged?.topic?.root_id) {
          const departSnap = clearPendingTopicSwitch({ skipScrollRestore: true });
          commitStagedTopic(staged, focusMsgId, effAnchor, effFallback, departSnap ? { ...opts, _departSnap: departSnap } : opts, prev);
          return;
        }
        clearPendingTopicSwitch({ resync: true });
        tdRootFetchTried.delete(triedKey);
        if ((sup.chat_revision || 0) !== reqRev && revRetries < 3) {
          enterTopicFilter(rootId, focusMsgId, anchorId, { ...opts, _revRetries: revRetries + 1 });
          return;
        }
        if (resolved?.list?.length) {
          if (prev && prev !== canonRoot) tsLRUSaveActive();
          resetTopicPaging();
          tdEntries = [];
          tdRootFetchTried.clear();
          const freshInfo = computeReplyThreads(allKnownEntries());
          const freshResolved = (focusMsgId ? resolveThread(freshInfo, focusMsgId, focusMsgId) : null) || resolveThread(freshInfo, canonRoot, effAnchor);
          commitTopicFilter(canonRoot, focusMsgId, effAnchor, { ...opts }, freshInfo, prev);
          if (hasTopicSliceMissing(freshResolved || resolved, targetCheckId)) {
            tdPageError = "before";
            if (view === "collie") renderSuper({ noEnterAnim: true });
          }
        }
      }).catch((err) => {
        if (!stillCur()) return;
        clearPendingTopicSwitch({ resync: true }); tdRootFetchTried.delete(triedKey);
        if (err?.status === 404 && effFallback && fetchKey) openTopicByTitle(effFallback, { fromSearch: !!opts.fromSearch, skipHash: !!opts.skipHash, ...(fetchKey === savedAnchorId ? { ignoreSavedPos: true } : {}) });
        else {
          if (err?.status === 404 && typeof clearLastUnpinnedTopicIfMatch === "function" && clearLastUnpinnedTopicIfMatch({ rootId: canonRoot || rootId, topic: effFallback })) syncTopicStageUI();
          if (activeThreadRoot && tdPageError && view === "collie") renderSuper({ noEnterAnim: true });
          if (err?.message) toast?.(err.message, "attn", err?.toastOpts || null);
        }
      });
      return;
    }

    const alreadyHydrated = hydratedFromLRU || (!opts.forceFetch && !!activeThreadTopic() && activeThreadTopic().root_id === canonRoot && !needColdFetch);
    let commitInfo = info;
    if (!opts._loaded && !alreadyHydrated) {
      if (prev && prev !== canonRoot) {
        tsLRUSaveActive();
        tdRootFetchTried.clear();
      }
      resetTopicPaging();
      if (prev !== canonRoot || tdEntries.length) {
        tdEntries = [];
        commitInfo = computeReplyThreads(allKnownEntries());
      }
    } else {
      tdLoadingRoot = false; tdPageBusy = tdPageError = tdPageNoProgress = "";
      if (typeof _tdLoadLock !== "undefined") { _tdLoadLock.rootSeq = 0; _tdLoadLock.rootTriedKey = ""; _tdLoadLock.pageSeq = 0; }
    }
    commitTopicFilter(canonRoot, focusMsgId, effAnchor, opts, commitInfo, prev);
    if (opts.immediate && needColdFetch) {
      const started = ensureTopicSliceLoaded(canonRoot, focusMsgId, effAnchor, seq, { ...opts, forceFetch: true }, commitInfo);
      if (!started && activeThreadRoot === canonRoot && !tdLoadingRoot && !tdPageError) {
        const curTh = typeof resolveActiveTopicThread === "function" ? resolveActiveTopicThread(commitInfo) : resolveThread(commitInfo, canonRoot, effAnchor);
        if (hasTopicSliceMissing(curTh, focusMsgId)) {
          tdPageError = "before";
          if (view === "collie") renderSuper({ noEnterAnim: true });
        }
      }
    }
  }
  function exitTopicFilter(opts = {}) {
    clearPendingTopicSwitch(opts.rerender !== false && view === "collie" ? { skipScrollRestore: true } : undefined);
    if (!activeThreadRoot) return;
    const returnToToday = !!(opts.fromEsc && typeof _topicFilterOrigin !== "undefined" && _topicFilterOrigin === "today");
    if (typeof _topicFilterOrigin !== "undefined") _topicFilterOrigin = "";
    if (returnToToday && typeof enterTodayView === "function") {
      clearMismatchedReplyToForTopic("");
      const backDate = typeof _todaySavedScrollPos !== "undefined" && _todaySavedScrollPos ? _todaySavedScrollPos.date : "";
      enterTodayView(backDate, { fromTopicReturn: true, ...(opts.swipeFrom ? { swipeFrom: opts.swipeFrom } : null) });
      return;
    }
    const fromTarget = { type: "topic", rootId: activeThreadRoot, topic: typeof _topicFilterFallbackTopic !== "undefined" ? _topicFilterFallbackTopic : "" };
    const slideDir = (!opts.forToday && !opts.immediate && !opts.skipSlideAnim && opts.rerender !== false && view === "collie")
      ? _tfResolveDir(fromTarget, { type: "main" })
      : "";
    const sc = view === "collie" ? viewScroller("collie") : null;
    if (sc && sc.clientHeight > 0 && !opts.skipSaveTopicPos) saveViewScrollPos(sc);
    tsLRUSaveActive();
    tdOpenSeq++;
    clearStageTransient();
    clearMismatchedReplyToForTopic("");
    if (typeof cancelSuperRichLayoutSync === "function") cancelSuperRichLayoutSync();
    _resetTopicScroll(true);
    flashEntry = { id: "", until: 0, soft: false, sourceId: "" };
    activeThreadRoot = null; activeThreadAnchor = _topicFilterFallbackTopic = "";
    if (!opts.keepSubOrigin) _collieSubEntryOrigin = "";
    resetTopicPaging(); tdEntries = []; tdRootFetchTried.clear();
    _topicInfoCache = _topicRenderKeyCache = null; _tsbUiSig = "";
    if (!opts.skipHash) syncTopicFilterHash("");
    if (!opts.forToday) syncTopicStageUI(null, null, opts.immediate ? { immediate: true } : null);
    const savedMain = _topicFilterSavedMainPos;
    if (!opts.keepSavedMainPos) _topicFilterSavedMainPos = null;
    syncActiveThreadMarks(opts.forToday ? null : computeReplyThreads(allKnownEntries()), { skipMenu: true });
    syncNbActiveCls("");
    const deferMenu = !opts.immediate;
    if (opts.rerender !== false && view === "collie") {
      flushParkedSuperRows({ skipScrollAdjust: true, discardDeferred: true });
      if (opts.skipRestoreMain) {
        renderSuper({ force: true, noEnterAnim: true, deferMenu });
      } else {
        renderSuper({ force: true, noEnterAnim: true, deferMenu, ...(savedMain && !savedMain.atBottom ? { restore: savedMain } : { scrollBottom: true }) });
      }
      const box = $("#super-thread");
      if (slideDir) playTfAnim(box, slideDir, { immediate: !!opts.immediate });
      else cancelTfAnim(box);
      if (typeof cancelMobNavAnim === "function") cancelMobNavAnim(box);
    } else {
      cancelTfAnim($("#super-thread"));
      if (typeof cancelMobNavAnim === "function") cancelMobNavAnim($("#super-thread"));
      if (!opts.forToday) {
        if (deferMenu) scheduleDeferredThreadsMenuRender();
        else renderCollieThreadsMenu();
      }
    }
    if (typeof FileDrawerTabs !== "undefined") FileDrawerTabs.onTopicChanged(fromTarget.rootId || "main", "main", opts.forToday ? { hideOnly: true } : undefined);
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
      if (!isWideNotesViewport()) DrawerShell.clearNotesOverlay({ sync: true, immediate: !!opts.immediate });
      enterTopicFilter(lruRec.rootId, "", lruRec.topic.latest_id || lruRec.rootId, { defaultBottom: true, fallbackTopic: topic, skipHash: !!opts.skipHash, immediate: !!opts.immediate });
      return;
    }
    if (opts.immediate) {
      const tk = normalizeTopicKey(topic);
      const localMatch = tk ? ([...(sup?.topics || []), ...(sup?.threads || [])].find((t) => t?.root_id && normalizeTopicKey(t.topic || "") === tk) || null) : null;
      const targetRoot = localMatch?.root_id || `topic:${topic}`;
      const targetAnchor = localMatch?.latest_id || localMatch?.root_id || targetRoot;
      if (superSearchOpen) closeSuperSearchFn?.(false);
      if (!isWideNotesViewport()) DrawerShell.clearNotesOverlay({ sync: true, immediate: true });
      enterTopicFilter(targetRoot, "", targetAnchor, { defaultBottom: true, fallbackTopic: topic, skipHash: !!opts.skipHash, immediate: true });
      return;
    }
    const seq = ++tdOpenSeq, prev = activeThreadRoot;
    const lockChanged = typeof releaseStaleTopicLoadLocks === "function" ? releaseStaleTopicLoadLocks({ restoreError: true }) : false;
    const stillCur = armPendingTopicSwitch(seq, "", topic, prev, { skipHash: !!opts.skipHash });
    if (lockChanged && pendingTopicSwitch) pendingTopicSwitch.dirty = true;
    try {
      let staged = null;
      if (savedAnchorId) {
        try { staged = await fetchThreadTopic("entry", savedAnchorId, stillCur, "", { stageOnly: true }); }
        catch (err) { if (!stillCur()) return; if (err?.status !== 404) throw err; if (savedRec?.rootId) _topicScrollPos.delete(savedRec.rootId); }
      }
      if (!staged) staged = await fetchThreadTopic("topic", topic, stillCur, "", { tail: true, stageOnly: true });
      if (!stillCur()) return;
      if (!staged?.topic?.root_id) { clearPendingTopicSwitch({ resync: true }); if (activeThreadRoot && tdPageError && view === "collie") renderSuper({ noEnterAnim: true }); return; }
      const departSnap = clearPendingTopicSwitch({ skipScrollRestore: true });
      if (superSearchOpen) closeSuperSearchFn?.(false);
      if (!isWideNotesViewport()) DrawerShell.clearNotesOverlay({ sync: true });
      commitStagedTopic(staged, "", staged.topic.latest_id, topic, { defaultBottom: true, skipHash: !!opts.skipHash, ...(departSnap ? { _departSnap: departSnap } : null) }, prev);
    } catch (err) {
      if (!stillCur()) return;
      clearPendingTopicSwitch({ resync: true });
      if (activeThreadRoot && tdPageError && view === "collie") renderSuper({ noEnterAnim: true });
      if (superSearchOpen) closeSuperSearchFn?.(false);
      const nf = err?.status === 404;
      if (nf && typeof clearLastUnpinnedTopicIfMatch === "function" && clearLastUnpinnedTopicIfMatch({ topic })) syncTopicStageUI();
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

