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
    if (nextPinned) {
      clearLastUnpinnedTopicIfMatch({ rootId: cleanRootId, topic: cleanTopic });
    } else {
      const inTodayView = typeof todayViewActive !== "undefined" && !!todayViewActive;
      const activeTk = activeThreadRoot && !inTodayView
        ? normalizeTopicKey(resolveActiveTopicThread()?.topic || _topicFilterFallbackTopic || "")
        : "";
      const isUnpinningActive = !inTodayView && !!activeThreadRoot && (
        (cleanRootId && cleanRootId === activeThreadRoot)
        || (activeTk && activeTk === normalizeTopicKey(cleanTopic))
      );
      if (isUnpinningActive) rememberRecentUnpinnedTopic({ rootId: activeThreadRoot || cleanRootId, topic: cleanTopic });
      else clearLastUnpinnedTopicIfMatch({ rootId: cleanRootId, topic: cleanTopic });
    }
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
    topicCloseBusy = true; syncTopicStageUI(); _syncTcCtxBusy();
    try {
      await api("/api/super/topics/close", { body: { topic, closed } });
      const tk = normalizeTopicKey(topic);
      for (const arr of [sup?.topics, sup?.threads]) if (Array.isArray(arr)) for (let i = 0; i < arr.length; i++) if (arr[i] && normalizeTopicKey(arr[i].topic) === tk) arr[i] = { ...arr[i], closed };
      if (_threadTopicDetail?.topic && normalizeTopicKey(_threadTopicDetail.topic.topic) === tk) _threadTopicDetail = { ..._threadTopicDetail, topic: { ..._threadTopicDetail.topic, closed } };
      tsLRUDel("", topic);
      if (closed) clearLastUnpinnedTopicIfMatch({ topic });
      _topicInfoCache = _topicRenderKeyCache = null; _refreshPinsUI();
      toast?.(tx(closed ? "topic.closedToast" : "topic.reopenedToast", "", { topic }));
      if (typeof loadSuper === "function") loadSuper().catch?.(() => {});
      return true;
    } catch (err) {
      toast?.(err?.status === 409 && err?.code === "active_work" ? tx("topic.closeBlockedToast") : (err?.message || tx("topic.closeFailedToast")), "attn", err?.toastOpts || null);
      return false;
    } finally { topicCloseBusy = false; syncTopicStageUI(); _syncTcCtxBusy(); }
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
    const invalid = !!errMsg;
    tsbRenameForm?.classList?.toggle?.("is-invalid", invalid);
    if (invalid) tsbTitleInput?.setAttribute?.("aria-invalid", "true");
    else tsbTitleInput?.removeAttribute?.("aria-invalid");
  }
  function wireTopicRenameInput(input, form, { surface, getCtx, isActive, onInput, onCancel }) {
    const imeTracker = typeof trackIME === "function" ? trackIME(input) : null;
    let composing = false, lastCompEndTs = null, lastCompEndAt = 0;
    if (!imeTracker) {
      input.addEventListener("compositionstart", () => { composing = true; });
      input.addEventListener("compositionupdate", () => { composing = true; });
      input.addEventListener("compositionend", (ev) => {
        composing = false;
        lastCompEndAt = Date.now();
        lastCompEndTs = (typeof ev?.timeStamp === "number" && ev.timeStamp > 0) ? ev.timeStamp : null;
      });
      input.addEventListener("blur", () => { composing = false; });
    }
    const isComposingEvent = (ev) => imeTracker
      ? isIMEComposing(ev, imeTracker)
      : !!(composing || ev?.isComposing || ev?.key === "Process" || ev?.keyCode === 229 || ev?.which === 229);
    const isPostCompEnter = (ev) => imeTracker
      ? isPostCompositionSafariEnter(ev, imeTracker)
      : !!(ev?.key === "Enter" && !ev.shiftKey && !ev.metaKey && !ev.ctrlKey && !ev.altKey
        && ((lastCompEndTs !== null && typeof ev?.timeStamp === "number" && ev.timeStamp > 0 && Math.abs(ev.timeStamp - lastCompEndTs) < 80)
          || (lastCompEndAt > 0 && Date.now() - lastCompEndAt < 80)));
    input.addEventListener("input", () => { if (!isActive()) return; if (topicMergePending?.surface === surface) hideTopicMergeBar(surface); onInput?.(); });
    input.addEventListener("keydown", (ev) => {
      const compNow = isComposingEvent(ev);
      if (ev.key === "Enter") {
        if (compNow) { ev.stopPropagation?.(); return; }
        if (isPostCompEnter(ev)) { stopEv(ev); return; }
        stopEv(ev);
        if (!ev.repeat && isActive()) submitTopicRename(surface, getCtx(), input.value);
        return;
      }
      if (ev.key === "Escape") {
        if (compNow) { ev.stopPropagation?.(); return; }
        stopEv(ev);
        onCancel({ restoreFocus: true });
        return;
      }
      // Keep text editing & cursor keys isolated from parent topbar/menu keyboard navigation.
      if (!ev.metaKey && !ev.ctrlKey && !ev.altKey) ev.stopPropagation?.();
    });
    input.addEventListener("blur", () => setTimeout(() => {
      if (!isActive() || topicRenameBusy || topicMergePending?.surface === surface) return;
      const ae = document.activeElement, ctx = getCtx(), curClean = cleanTopicSpacesJS(input.value);
      if (ae && (form.contains?.(ae) || topicMergeHintEl?.contains?.(ae))) return;
      if (!curClean || (ctx.fromTopic && curClean === ctx.fromTopic)) onCancel();
      else submitTopicRename(surface, ctx, input.value, { fromBlur: true });
    }, 0));
    form.addEventListener("submit", (ev) => {
      stopEv(ev);
      const compNow = imeTracker ? !!imeTracker.composing : composing;
      if (!compNow && !topicRenameBusy && isActive()) submitTopicRename(surface, getCtx(), input.value);
    });
  }
  function startStageTitleRename(opts = {}) {
    if (topicRenameBusy || !tsbRenameForm || !tsbTitleInput || globalThis.__collieDemo) return;
    const target = opts.target || null;
    let rootId = "", fromTopic = "", key = "", status = "idle", isActiveTarget = false;
    if (target) {
      rootId = String(target.rootId || "").trim();
      fromTopic = cleanTopicText(target.topic || "");
      const tk = normalizeTopicKey(fromTopic);
      key = String(target.opener?.dataset?.tcKey || (rootId ? `r:${rootId}` : tk ? `t:${tk}` : "")).trim();
      status = String(target.opener?.dataset?.tcStatus || "idle");
      const activeMeta = activeThreadRoot ? getActiveTopicStageMeta() : null;
      isActiveTarget = !!(activeThreadRoot && (
        (rootId && rootId === activeThreadRoot)
        || (tk && activeMeta && normalizeTopicKey(activeMeta.rawTopic || "") === tk)
      ));
      if (!fromTopic && !/^e\d+$/.test(rootId)) return;
    } else {
      const th = activeThreadRoot ? resolveActiveTopicThread() : null;
      if (!canRenameThreadObj(th)) return;
      rootId = String(th.rootId || "").trim();
      fromTopic = cleanTopicText(th.topic || _topicFilterFallbackTopic || "");
      const tk = normalizeTopicKey(fromTopic);
      key = rootId ? `r:${rootId}` : (tk ? `t:${tk}` : "");
      isActiveTarget = true;
    }
    closeTsbMoreMenu();
    closeTcCtxMenu();
    if (nbRenameState) cancelNotesTopicRename();
    hideTopicMergeBar("all");
    const val = typeof opts.initialValue === "string" ? opts.initialValue : fromTopic;
    const gen = ++_stageRenameGen;
    tsbRenameState = { gen, key, rootId, fromTopic, topicKey: normalizeTopicKey(fromTopic), status, isActiveTarget, wasInSlot: false };
    tsbTitleInput.value = val;
    tsbTitleInput.placeholder = tx(fromTopic ? "topic.renamePlaceholder" : "topic.unnamedPlaceholder");
    tsbTitleInput.removeAttribute?.("aria-invalid");
    tsbRenameForm.classList?.remove?.("is-invalid");
    if (tsbRenameErrEl) { tsbRenameErrEl.textContent = ""; tsbRenameErrEl.hidden = true; }
    _tsbUiSig = "";
    syncTopicStageUI();
    if (tsbRenameForm.parentNode === tcTrackEl && tcTrackEl.scrollWidth > tcTrackEl.clientWidth + 1 && typeof tsbRenameForm.scrollIntoView === "function") {
      try { tsbRenameForm.scrollIntoView({ block: "nearest", inline: "nearest", container: "nearest" }); }
      catch { try { tsbRenameForm.scrollIntoView({ block: "nearest", inline: "nearest" }); } catch {} }
    }
    focusNS(tsbTitleInput);
    if (val) { try { tsbTitleInput.select?.(); } catch {} }
  }
  function cancelStageTitleRename(opts = {}) {
    const prev = tsbRenameState, had = !!prev;
    tsbRenameState = null;
    if (had) { _stageRenameGen++; _justExitedStageRename = true; }
    if (!opts.keepMergeBar) hideTopicMergeBar("stage");
    tsbTitleInput?.removeAttribute?.("aria-invalid");
    tsbRenameForm?.classList?.remove?.("is-invalid");
    if (tsbRenameErrEl) { tsbRenameErrEl.textContent = ""; tsbRenameErrEl.hidden = true; }
    _parkStageRenameForm();
    if (!opts.skipSync) { _tsbUiSig = ""; syncTopicStageUI(); }
    if (had && opts.restoreFocus) _focusStageRenameTarget(prev, opts.nextTopic || "");
  }
  function cancelNotesTopicRename(opts = {}) {
    if (!opts.preserveDraft && typeof _nbDropdownRenameDraft !== "undefined") _nbDropdownRenameDraft = null;
    const st = nbRenameState;
    if (!st) return;
    nbRenameState = null;
    _notesRenameGen++;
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
      focusNS(thPopList?.querySelector?.(sel));
    }
  }
  function startNotesTopicRename(btn, opts = {}) {
    const wrap = !topicRenameBusy && !globalThis.__collieDemo ? btn?.closest?.(".th-row-wrap") : null;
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
    const gen = ++_notesRenameGen;
    nbRenameState = { gen, rootId, fromTopic, wrap, form, input, itemBtn, prevTabIndex };
    wireTopicRenameInput(input, form, { surface: "notes", getCtx: () => ({ rootId, fromTopic }), isActive: () => nbRenameState?.input === input, onCancel: cancelNotesTopicRename });
    focusNS(input);
    if (val) { try { input.select?.(); } catch {} }
  }
  async function submitTopicRename(surface, ctx, rawInput, opts = {}) {
    if (topicRenameBusy) return false;
    const fromTopic = cleanTopicText(ctx?.fromTopic || ""), v = validateTopicRenameValue(rawInput, fromTopic), isStage = surface === "stage";
    const expectedStageState = isStage ? tsbRenameState : null;
    const expectedStageGen = expectedStageState?.gen || 0;
    const expectedNotesGen = !isStage ? (nbRenameState?.gen || 0) : 0;
    const ownsStageSession = () => !!(isStage && (!expectedStageGen || (tsbRenameState && tsbRenameState.gen === expectedStageGen)));
    const ownsNotesSession = () => !!(!isStage && (!expectedNotesGen || (nbRenameState && nbRenameState.gen === expectedNotesGen)));
    const ownsSession = () => (isStage ? ownsStageSession() : ownsNotesSession());
    const fail = (msg, showEmpty = false, toastOpts = null) => {
      if (isStage) {
        if (ownsStageSession() && tsbRenameState) updateStageRenameFeedback(v, msg, { showEmptyErr: showEmpty });
        else if (msg) toast?.(msg, "attn", toastOpts);
      } else {
        toast?.(msg || v.message, "attn", toastOpts);
        if (opts.fromBlur && ownsNotesSession()) cancelNotesTopicRename();
      }
    };
    if (v.noop || (opts.fromBlur && v.reason === "empty")) {
      if (ownsSession()) (isStage ? cancelStageTitleRename : cancelNotesTopicRename)({ restoreFocus: !opts.fromBlur });
      return true;
    }
    if (!v.ok) { fail("", true); return false; }
    topicRenameBusy = true;
    _syncTcCtxBusy();
    let errTxt = "", anchor = null;
    if (isStage && ownsStageSession()) updateStageRenameFeedback(v);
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
      const activeTopicCur = activeThreadRoot ? cleanTopicText(resolveActiveTopicThread()?.topic || _topicFilterFallbackTopic || "") : "";
      const openMatch = !!(activeThreadRoot && ((ctx.rootId && activeThreadRoot === ctx.rootId) || (fromTopic && normalizeTopicKey(activeTopicCur) === normalizeTopicKey(fromTopic))));
      const oldRootId = (openMatch ? activeThreadRoot : "") || ctx.rootId || "", seq = tdOpenSeq;
      if (openMatch) pendingTopicRenameAnchor = anchor = { oldRootId, to: v.value, newRootId: "", at: Date.now() };
      const res = await api("/api/super/topics/organize", { body }), to = cleanTopicText(res?.to || v.value), nextRoot = String(res?.root_id || ctx.rootId || "").trim();
      if (anchor && pendingTopicRenameAnchor === anchor) pendingTopicRenameAnchor = { oldRootId, to, newRootId: nextRoot, at: Date.now() };
      const stageStillOwned = ownsStageSession();
      const notesStillOwned = ownsNotesSession();
      const prevStageRename = stageStillOwned ? tsbRenameState : null;
      if (stageStillOwned || notesStillOwned) hideTopicMergeBar("all");
      if (isStage) { if (stageStillOwned) cancelStageTitleRename({ skipSync: true }); }
      else if (notesStillOwned) cancelNotesTopicRename();
      const wasRecentTarget = _recentMatches({ rootId: oldRootId, topic: fromTopic });
      applyOptimisticTopicRenameLocal({ ...ctx, fromTopic, entryIDs, workers }, to, res);
      if (wasRecentTarget) migrateLastUnpinnedTopicRoot(lastUnpinnedTopicRoot, nextRoot || oldRootId || lastUnpinnedTopicRoot, to);
      let coldReload = false;
      if (openMatch && activeThreadRoot && seq === tdOpenSeq) {
        if (nextRoot && nextRoot !== activeThreadRoot) { activeThreadRoot = activeThreadAnchor = nextRoot; syncTopicFilterHash(nextRoot); }
        _topicFilterFallbackTopic = to; resetTopicPaging(); tdRootFetchTried.clear(); _lastMarkedRoot = null;
        coldReload = !resolveThread(computeReplyThreads(allKnownEntries()), activeThreadRoot, activeThreadAnchor);
      }
      renderCollieThreadsMenu(); syncTopicStageUI();
      if (isStage && stageStillOwned && prevStageRename && !opts.fromBlur) _focusStageRenameTarget({ ...prevStageRename, rootId: nextRoot || prevStageRename.rootId }, to);
      if (activeThreadRoot && coldReload) reconcileThreadDrawerAfterTopicRevision(activeThreadRoot, to);
      else if (view === "collie") renderSuper({ force: true, noEnterAnim: true });
      if (typeof loadSuper === "function") loadSuper().catch?.(() => {});
      toast?.(tx((opts.allowMerge || res?.merge_target) ? "topic.mergedToast" : !fromTopic ? "topic.namedToast" : "topic.renamedToast", "", { to }));
      return true;
    } catch (err) {
      if (anchor && pendingTopicRenameAnchor === anchor) pendingTopicRenameAnchor = null;
      if (err?.status === 409 && err?.code === "merge_conflict" && err.data) {
        if (ownsSession()) showTopicMergeBar(surface, { ...ctx, fromTopic }, rawInput, err.data);
        return false;
      }
      fail(errTxt = err?.message || tx("topic.renameFailed"), false, err?.toastOpts || null);
      return false;
    } finally {
      topicRenameBusy = false;
      _syncTcCtxBusy();
      if (topicMergePending?.confirmBtn) topicMergePending.confirmBtn.disabled = false;
      if (isStage && ownsStageSession() && tsbRenameState && tsbTitleInput) updateStageRenameFeedback(validateTopicRenameValue(tsbTitleInput.value, tsbRenameState.fromTopic), errTxt);
    }
  }
  function reconcileThreadDrawerAfterTopicRevision(nextRoot, reloadTopic = "", expectedRev = 0) {
    clearPendingTopicSwitch();
    tdOpenSeq++;
    if (typeof releaseStaleTopicLoadLocks === "function") releaseStaleTopicLoadLocks();
    tdTopicRevisionReload = null;
    clearTopicSliceLRU();
    _tsbUiSig = "";
    const prevActiveRoot = activeThreadRoot;
    if (nextRoot) {
      activeThreadRoot = activeThreadAnchor = nextRoot;
      if (prevActiveRoot && nextRoot !== prevActiveRoot && typeof migrateLastUnpinnedTopicRoot === "function") migrateLastUnpinnedTopicRoot(prevActiveRoot, nextRoot, reloadTopic);
      syncTopicFilterHash(nextRoot);
    }
    if (reloadTopic) _topicFilterFallbackTopic = cleanTopicText(reloadTopic);
    resetTopicPaging(); tdRootFetchTried.clear(); _lastMarkedRoot = null;
    if (!reloadTopic) {
      syncTopicStageUI();
      if (view === "collie") renderSuper({ force: true, noEnterAnim: true });
      const seq = tdOpenSeq, gen = ++tdTopicRevisionReloadGen, targetRoot = activeThreadRoot;
      if (!targetRoot) return;
      tdTopicRevisionReload = { openSeq: seq, gen };
      Promise.resolve().then(() => {
        if (!(tdTopicRevisionReload?.openSeq === seq && tdTopicRevisionReload?.gen === gen && seq === tdOpenSeq && activeThreadRoot === targetRoot)) return;
        tdTopicRevisionReload = null;
        if (expectedRev && (sup?.chat_revision || 0) !== expectedRev) return;
        const th = resolveActiveTopicThread();
        if (!hasTopicSliceMissing(th)) return;
        const started = ensureTopicSliceLoaded(activeThreadRoot, "", activeThreadAnchor || activeThreadRoot, seq, { defaultBottom: true, forceFetch: true });
        if (!started && activeThreadRoot === targetRoot && !tdLoadingRoot && !tdPageError) {
          tdPageError = "before";
          if (view === "collie") renderSuper({ noEnterAnim: true });
        }
      });
      return;
    }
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
        if (fetched.root_id && fetched.root_id !== activeThreadRoot) {
          const prevActiveRoot = activeThreadRoot;
          activeThreadRoot = fetched.root_id;
          if (typeof migrateLastUnpinnedTopicRoot === "function") migrateLastUnpinnedTopicRoot(prevActiveRoot, fetched.root_id, fetched.topic || reloadTopic);
          activeThreadAnchor = fetched.latest_id || fetched.root_id;
          syncTopicFilterHash(activeThreadRoot);
        }
        syncTopicStageUI();
        if (view === "collie") renderSuper({ force: true, noEnterAnim: true });
      }).catch(() => { if (cur()) { tdTopicRevisionReload = null; exitTopicFilter(); } });
    });
  }

  // ── Header Topic Segmented Switcher Event Wiring ──
  const _tcClearDrop = () => { tsbEl?.removeAttribute?.("data-drop"); for (const p of ["--drop-x", "--drop-y", "--drop-h"]) tsbEl?.style?.removeProperty?.(p); };
  const _tcPinSlots = () => !tcTrackEl ? [] : [...(tcTrackEl.children || [])].filter((ch) => {
    const ok = ch && !ch.hidden && ch.classList?.contains?.("tc-pin-item") && !ch.classList.contains("is-temp") && !ch.classList.contains("is-recent");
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
  const _tcClearDragShifts = (slots) => {
    if (!slots) return;
    for (const s of slots) {
      s.classList?.remove?.("is-drag-shift");
      if (s.style) { s.style.removeProperty?.("translate"); s.style.translate = ""; }
    }
  };
  const _tcSyncDragShifts = (d, dropIdx) => {
    const shiftPx = Math.round(d.shiftW || 0);
    for (let i = 0; i < d.slots.length; i++) {
      const s = d.slots[i];
      if (i === d.origIdx) continue;
      s.classList?.add?.("is-drag-shift");
      const delta = dropIdx < d.origIdx
        ? (i >= dropIdx && i < d.origIdx ? shiftPx : 0)
        : (dropIdx > d.origIdx + 1 && i > d.origIdx && i < dropIdx ? -shiftPx : 0);
      if (delta) s.style.translate = `${delta}px 0`;
      else if (s.style) { s.style.removeProperty?.("translate"); s.style.translate = ""; }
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
    _tcClearDragShifts(slots);
    if (commit && targetIdx !== origIdx && targetIdx !== origIdx + 1) {
      const next = slots.slice(), [moved] = next.splice(origIdx, 1), ins = targetIdx > origIdx ? targetIdx - 1 : targetIdx;
      next.splice(ins, 0, moved);
      const tempTail = [...(tcTrackEl.children || [])].find((c) => (c === tcRecentSep && !c.hidden) || (c?.classList?.contains?.("tc-pin-item") && (c.classList.contains("is-temp") || c.classList.contains("is-recent")))) || null;
      _nbPlace(tcTrackEl, moved, next[ins + 1] || tempTail || null);
      const order = next.map((el) => topicDisp(el.dataset?.tcTopic || "")).filter(Boolean);
      _tcFlip(next, before);
      if (order.length >= 2) reorderPinnedTopics(order);
    } else _tcFlip(slots, before);
  };
  let _tcCtxRightDown = false, _tcCtxPending = null;
  tcTrackEl?.addEventListener?.("scroll", _syncTcTrackFade, { passive: true });
  tcTrackEl?.addEventListener?.("wheel", (e) => {
    if (!e || tcTrackEl.scrollWidth <= tcTrackEl.clientWidth + 1) return;
    if (_tcDrag?.started) { e.preventDefault?.(); return; }
    if (Math.abs(e.deltaY) <= Math.abs(e.deltaX)) return;
    tcTrackEl.scrollLeft += e.deltaY;
    e.preventDefault?.();
  }, { passive: false });
  window.addEventListener?.("resize", () => {
    _syncTcTrackFade();
    if (typeof scheduleFitTopbarTopics === "function") scheduleFitTopbarTopics();
  }, { passive: true });
  if (typeof ResizeObserver === "function" && tsbEl) {
    const dHeadEl = tsbEl.closest?.(".d-head");
    if (dHeadEl) {
      try {
        const tcHeadRO = new ResizeObserver(() => {
          if (typeof scheduleFitTopbarTopics === "function") scheduleFitTopbarTopics();
        });
        tcHeadRO.observe(dHeadEl);
      } catch {}
    }
  }
  if (typeof document !== "undefined" && document.fonts?.ready && typeof document.fonts.ready.then === "function") {
    document.fonts.ready.then(() => {
      if (typeof scheduleFitTopbarTopics === "function") scheduleFitTopbarTopics();
    }).catch(() => {});
  }
  function canMobileTopicEdgeSwipe() {
    if (!activeThreadRoot) return false;
    if (sideOverlayOpen || superSearchOpen || isTopicRenameOrMergeActive() || activeWorkerKey) return false;
    const appEl = $("#app");
    if (appEl?.classList?.contains?.("has-worker") || appEl?.classList?.contains?.("has-file")) return false;
    const fv = $("#file-view");
    if (fv && !fv.hidden) return false;
    if (notesOpen && typeof isWideNotesViewport === "function" && !isWideNotesViewport()) return false;
    const openDlg = document.querySelector?.("dialog[open]");
    if (openDlg && (openDlg.open || openDlg.hasAttribute?.("open"))) return false;
    return true;
  }
  function exitMobileTopicStage(opts = null) {
    if (narrow() && typeof _collieSubEntryOrigin !== "undefined" && _collieSubEntryOrigin === "mobile-home") { goBack(); return true; }
    if (typeof todayViewActive !== "undefined" && todayViewActive && typeof exitTodayView === "function") { exitTodayView(opts || undefined); return true; }
    if (!activeThreadRoot) return false;
    if (narrow() && typeof _topicFilterOrigin !== "undefined" && _topicFilterOrigin === "today") { exitTopicFilter({ ...(opts || null), fromEsc: true }); return true; }
    exitTopicFilter(opts || undefined);
    return true;
  }
  tsbMobBackBtn?.addEventListener("click", (e) => {
    e.preventDefault();
    exitMobileTopicStage();
  });
  tsbEl?.addEventListener("click", (e) => {
    if (e.target?.closest?.(".tsb-rename-form")) return;
    if (_tcNoClick && performance.now() < _tcNoClick) { stopEv(e); return; }
    const mainHit = e.target?.closest?.(".tc-main-item");
    if (mainHit) {
      stopEv(e); closeTcCtxMenu();
      if (typeof todayViewActive !== "undefined" && todayViewActive && typeof exitTodayView === "function") {
        exitTodayView();
        return;
      }
      if (activeThreadRoot) exitTopicFilter();
      return;
    }
    const todayHit = e.target?.closest?.(".tc-today-item");
    if (todayHit) {
      stopEv(e); closeTcCtxMenu();
      if (typeof enterTodayView === "function" && !(typeof todayViewActive !== "undefined" && todayViewActive)) {
        enterTodayView();
      }
      return;
    }
    const pinBtn = e.target?.closest?.(".tc-pin-item");
    if (!pinBtn) return;
    stopEv(e); closeTcCtxMenu();
    if (pinBtn.classList?.contains?.("is-selected")) {
      if (narrow() && activeThreadRoot && !isTopicRenameOrMergeActive()) exitMobileTopicStage();
      return;
    }
    const rootId = String(pinBtn.dataset?.tcRoot || "").trim(), topic = topicDisp(pinBtn.dataset?.tcTopic || ""), latestId = String(pinBtn.dataset?.tcLatest || "").trim();
    if (rootId) enterTopicFilter(rootId, "", latestId || rootId, { defaultBottom: true, ...(topic ? { fallbackTopic: topic } : {}) });
    else if (topic) openTopicByTitle(topic, { fromSearch: false });
  });
  tsbEl?.addEventListener("pointerdown", (e) => {
    if (e.target?.closest?.(".tsb-rename-form")) return;
    if (e.button === 2) { _tcCtxRightDown = true; return; }
    if (e.button !== 0 || (e.pointerType && e.pointerType !== "mouse") || _tcDrag || tsbRenameState) return;
    const item = e.target?.closest?.(".tc-pin-item");
    if (!item || item.classList?.contains?.("is-temp") || item.classList?.contains?.("is-recent")) return;
    const slots = _tcPinSlots(), origIdx = slots.indexOf(item);
    if (slots.length >= 2 && origIdx >= 0) {
      const rects = slots.map((el) => el.getBoundingClientRect());
      const shiftW = origIdx < rects.length - 1
        ? Math.max(0, rects[origIdx + 1].left - rects[origIdx].left)
        : origIdx > 0
          ? Math.max(0, rects[origIdx].right - rects[origIdx - 1].right)
          : (rects[origIdx]?.width || 0) + 3;
      _tcDrag = { pointerId: e.pointerId, item, startX: e.clientX, startY: e.clientY, started: false, slots, rects, shiftW, origIdx, targetIdx: origIdx };
    }
  });
  document.addEventListener("pointermove", (e) => {
    const d = _tcDrag;
    if (!d || e.pointerId !== d.pointerId) return;
    if (typeof e.buttons === "number" && (e.buttons & 1) === 0) { _tcEndDrag(false); return; }
    const dx = e.clientX - d.startX;
    if (!d.started) {
      if (Math.hypot(dx, e.clientY - d.startY) < 6) return;
      d.started = true; _stopTcThumbGlide(); _stopTcItemAnims(); closeTcCtxMenu(); closeTsbMoreMenu();
      try { d.item.setPointerCapture?.(d.pointerId); } catch {}
      document.documentElement?.classList?.add?.("tc-dragging");
      d.item.classList?.add?.("is-dragging");
    }
    e.preventDefault();
    const trackR = tcTrackEl?.getBoundingClientRect?.() || tsbEl?.getBoundingClientRect?.();
    const itemR = d.rects[d.origIdx];
    let clampedDx = dx;
    if (trackR && trackR.width > 0 && itemR) {
      const minDx = Math.min(0, trackR.left - itemR.left);
      const maxDx = Math.max(0, trackR.right - itemR.right);
      clampedDx = Math.max(minDx, Math.min(dx, maxDx));
    }
    d.item.style.translate = `${Math.round(clampedDx)}px 0`;
    const rects = d.rects, n = rects.length, di = rects.findIndex((r) => e.clientX < r.left + r.width / 2), dropIdx = di < 0 ? n : di;
    d.targetIdx = dropIdx;
    _tcSyncDragShifts(d, dropIdx);
    if (dropIdx === d.origIdx || dropIdx === d.origIdx + 1) { _tcClearDrop(); return; }
    const rawGx = dropIdx === 0 ? rects[0].left - 2 : dropIdx === n ? rects[n - 1].right + 2 : (rects[dropIdx - 1].right + rects[dropIdx].left) / 2;
    const gx = trackR && trackR.width > 0 ? Math.max(trackR.left + 1, Math.min(rawGx, trackR.right - 1)) : rawGx;
    const refR = rects[Math.min(dropIdx, n - 1)];
    const tsbR = tsbEl?.getBoundingClientRect?.();
    const ox = tsbR ? tsbR.left + (tsbEl.clientLeft || 0) : 0;
    const oy = tsbR ? tsbR.top + (tsbEl.clientTop || 0) : 0;
    const dropH = Math.max(12, Math.min(18, Math.round(refR.height - 12)));
    const dropY = Math.round(refR.top + (refR.height - dropH) / 2 - oy);
    tsbEl?.setAttribute?.("data-drop", "1");
    tsbEl?.style?.setProperty?.("--drop-x", `${Math.round(gx - ox)}px`);
    tsbEl?.style?.setProperty?.("--drop-y", `${dropY}px`);
    tsbEl?.style?.setProperty?.("--drop-h", `${dropH}px`);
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
  document.addEventListener("visibilitychange", () => { if (document.hidden && _tcDrag) _tcEndDrag(false); });
  if (typeof addEventListener === "function") addEventListener("blur", () => _tcEndDrag(false));
  tsbEl?.addEventListener("contextmenu", (e) => {
    if (e.target?.closest?.(".tsb-rename-form")) return;
    if (typeof matchMedia === "function" && matchMedia("(hover: none) and (pointer: coarse)").matches) return;
    if (e.target?.closest?.(".tc-main-item, .tc-today-item")) return;
    const pinBtn = e.target?.closest?.(".tc-pin-item");
    if (!pinBtn) return;
    const target = _buildTcCtxTarget(pinBtn);
    if (!target) return;
    stopEv(e);
    const pos = { clientX: e.clientX, clientY: e.clientY };
    if (_tcCtxRightDown) _tcCtxPending = { pos, target }; else openTcCtxMenu(pos, target);
  });
  tsbEl?.addEventListener("keydown", (e) => {
    if (e.target?.closest?.(".tsb-rename-form")) return;
    if (e.isComposing || e.keyCode === 229) return;
    const pinBtn = e.target?.closest?.(".tc-pin-item");
    if (!pinBtn || e.target?.closest?.(".tc-main-item")) return;
    const isCtxKey = e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey) || (e.key === "ArrowDown" && pinBtn.classList?.contains?.("is-selected"));
    if (!isCtxKey) return;
    const target = _buildTcCtxTarget(pinBtn);
    if (!target) return;
    stopEv(e);
    openTcCtxMenu({ clientX: 0, clientY: 0 }, target);
  });
  tsbRenameForm?.addEventListener("mousedown", (e) => {
    if (e.target !== tsbTitleInput) {
      e.preventDefault();
      focusNS(tsbTitleInput);
    }
  });
  tsbRenameForm?.addEventListener("click", (e) => { e.stopPropagation?.(); });
  tcCtxPinBtn?.addEventListener("click", (e) => { stopEv(e); const t = _tcCtxTarget; closeTcCtxMenu(); if (t?.topic) toggleTopicPin(normalizePinnedTopicKey(t.topic), t.rootId, t.topic, t.title); });
  tcCtxRenameBtn?.addEventListener("click", (e) => {
    stopEv(e);
    const t = _tcCtxTarget; closeTcCtxMenu();
    if (!t || globalThis.__collieDemo) return;
    if (t.fromNotebook) {
      const renBtn = t.opener?.closest?.(".th-row-wrap")?.querySelector?.("[data-th-rename]");
      if (renBtn) { startNotesTopicRename(renBtn); return; }
    }
    startStageTitleRename({ target: t });
  });
  tcCtxCloseBtn?.addEventListener("click", (e) => {
    stopEv(e);
    const t = _tcCtxTarget; closeTcCtxMenu();
    if (t?.topic && !globalThis.__collieDemo) toggleTopicClosed(t.topic, !t.closed);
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
    exitTopicFilter({ fromEsc: true });
  });
