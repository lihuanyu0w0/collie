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
    tsbEl?.classList?.remove?.("is-gliding");
    if (tcThumbEl) tcThumbEl.hidden = true;
  }
  function _tcThumbPos(el) {
    if (!el) return { left: 0, width: 0 };
    const host = (typeof tcThumbEl !== "undefined" && tcThumbEl?.parentNode) || tcTrackEl;
    if (host && host !== tcTrackEl && typeof el.getBoundingClientRect === "function" && typeof host.getBoundingClientRect === "function") {
      const er = el.getBoundingClientRect(), hr = host.getBoundingClientRect();
      return { left: er.left - hr.left, width: er.width };
    }
    return { left: el.offsetLeft || 0, width: el.offsetWidth || 0 };
  }
  function _tcGlideThumb(prevEl, prevLeft, prevWidth, nextEl, preNextLeft = -1, preNextWidth = -1) {
    _stopTcThumbGlide();
    if (!prevEl || !nextEl || prevEl === nextEl || !(prevWidth > 0) || !tcThumbEl || !tcTrackEl) return;
    const useHostRect = !!(tcThumbEl.parentNode && tcThumbEl.parentNode !== tcTrackEl && typeof nextEl.getBoundingClientRect === "function");
    const np = useHostRect ? _tcThumbPos(nextEl) : null;
    const nextWidth = np ? np.width : (preNextWidth > 0 ? preNextWidth : (nextEl.offsetWidth || 0));
    const nextLeft = np ? np.left : (preNextWidth > 0 ? preNextLeft : (nextEl.offsetLeft || 0));
    if (!(nextWidth > 0) || (Math.abs(nextLeft - prevLeft) < 1 && Math.abs(nextWidth - prevWidth) < 1)) return;
    if (typeof tcThumbEl.animate !== "function" || (typeof gmLive === "function" && !gmLive())) return;
    const dx = prevLeft - nextLeft;
    tcThumbEl.hidden = false;
    tcThumbEl.style.left = `${nextLeft}px`;
    tcThumbEl.style.width = `${nextWidth}px`;
    tcTrackEl.classList.add("is-gliding");
    tsbEl?.classList?.add?.("is-gliding");
    try {
      const kf0 = { transform: `translate3d(${dx.toFixed(1)}px, 0, 0)` };
      const kf1 = { transform: "translate3d(0, 0, 0)" };
      if (Math.abs(prevWidth - nextWidth) >= 0.5) {
        kf0.width = `${prevWidth.toFixed(1)}px`;
        kf1.width = `${nextWidth.toFixed(1)}px`;
      }
      const anim = tcThumbEl.animate([kf0, kf1], { duration: 190, easing: "cubic-bezier(0.22, 1, 0.36, 1)" });
      _tcThumbAnim = anim;
      const done = () => {
        if (_tcThumbAnim !== anim) return;
        _tcThumbAnim = null;
        tcTrackEl?.classList?.remove?.("is-gliding");
        tsbEl?.classList?.remove?.("is-gliding");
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
  function _nextSib(el) {
    if (!el) return null;
    if ("nextSibling" in el) return el.nextSibling;
    const kids = el.parentNode?.children;
    if (!Array.isArray(kids)) return null;
    const i = kids.indexOf(el);
    return i >= 0 ? (kids[i + 1] || null) : null;
  }
  function _matchStageRenameBtn(btn, st) {
    if (!btn || !st || !btn.classList?.contains?.("tc-pin-item")) return false;
    const bk = btn.dataset?.tcKey || "", br = btn.dataset?.tcRoot || "", bt = normalizeTopicKey(btn.dataset?.tcTopic || "");
    if (st.key && bk && bk === st.key) return true;
    if (st.rootId && br && br === st.rootId) return true;
    if (st.topicKey && bt && bt === st.topicKey) return true;
    return false;
  }
  function _findStageRenameBtn(st = tsbRenameState) {
    if (!st || !tcTrackEl) return null;
    return [...(tcTrackEl.children || [])].find((c) => _matchStageRenameBtn(c, st)) || null;
  }
  function _parkStageRenameForm() {
    if (tcTrackEl) {
      for (const ch of [...(tcTrackEl.children || [])]) {
        if (ch?.dataset?.tcRenaming === "1") {
          ch.hidden = false;
          delete ch.dataset.tcRenaming;
        }
      }
    }
    if (tsbRenameForm && tsbEl && tsbRenameForm.parentNode === tcTrackEl && typeof tsbEl.appendChild === "function") {
      if (!(typeof Node !== "undefined" && tsbRenameForm instanceof Node)) tsbRenameForm.remove?.();
      tsbEl.appendChild(tsbRenameForm);
    }
  }
  function _mountStageRenameFormInSlot(targetBtn) {
    if (!tsbRenameForm || !tcTrackEl || !targetBtn || targetBtn.parentNode !== tcTrackEl) return false;
    for (const ch of [...(tcTrackEl.children || [])]) {
      if (ch?.dataset?.tcRenaming === "1" && ch !== targetBtn) {
        ch.hidden = false;
        delete ch.dataset.tcRenaming;
      }
    }
    targetBtn.hidden = true;
    targetBtn.dataset.tcRenaming = "1";
    // Keep tsbRenameForm stationary when already mounted before targetBtn so SSE updates never blur or break IME.
    if (tsbRenameForm.parentNode !== tcTrackEl || _nextSib(tsbRenameForm) !== targetBtn) {
      if (tsbRenameForm.parentNode && !(typeof Node !== "undefined" && tsbRenameForm instanceof Node)) tsbRenameForm.remove?.();
      _nbPlace(tcTrackEl, tsbRenameForm, targetBtn);
    }
    return true;
  }
  function _stageRenameTargetStillValid(st) {
    if (!st) return false;
    const rootId = String(st.rootId || "").trim();
    const tk = normalizeTopicKey(st.fromTopic || st.topicKey || "");
    const groups = [...(Array.isArray(sup?.topics) ? sup.topics : []), ...(Array.isArray(sup?.threads) ? sup.threads : [])];
    const entries = Array.isArray(sup?.entries) ? sup.entries : [];
    const pins = Array.isArray(sup?.pinned_topics) ? sup.pinned_topics : [];
    if (tk) {
      const matchedGroups = groups.filter((g) => g && normalizeTopicKey(g.topic || "") === tk);
      if (matchedGroups.length) return matchedGroups.some((g) => !g.closed);
      if (entries.some((e) => e && normalizeTopicKey(e.topic || "") === tk)) return true;
      if (pins.some((p) => normalizeTopicKey(topicDisp(p) || "") === tk)) return true;
      return false;
    }
    if (rootId) {
      if (groups.some((g) => g && !g.closed && (g.root_id === rootId || (Array.isArray(g.entry_ids) && g.entry_ids.includes(rootId))))) return true;
      if (entries.some((e) => e && e.id === rootId)) return true;
      return false;
    }
    return false;
  }
  function _focusStageRenameTarget(st, nextTopic = "") {
    const tk = normalizeTopicKey(nextTopic || st?.fromTopic || "");
    const btn = _findStageRenameBtn({ key: st?.key || "", rootId: st?.rootId || "", topicKey: tk })
      || tcTrackEl?.querySelector?.(".tc-seg-item.is-selected")
      || tsbMoreBtn
      || tcMainBtn;
    if (btn && !btn.hidden) focusNS(btn);
  }
  function resolveRecentUnpinnedTopicItem(nbData, topPins, canPrune = false) {
    if (!lastUnpinnedTopicRoot) return null;
    if (typeof isPendingChatDelete === "function" && isPendingChatDelete(lastUnpinnedTopicRoot)) {
      _saveLastUnpinnedTopicRoot("");
      return null;
    }
    const rows = nbData?.allRows || [];
    const meta = lastUnpinnedTopicMeta && (!lastUnpinnedTopicMeta.rootId || lastUnpinnedTopicMeta.rootId === lastUnpinnedTopicRoot)
      ? lastUnpinnedTopicMeta
      : null;
    const metaTk = normalizeTopicKey(meta?.topic || (/^topic:/i.test(lastUnpinnedTopicRoot) ? lastUnpinnedTopicRoot.slice(6) : ""));
    let row = rows.find((r) => r?.th?.rootId === lastUnpinnedTopicRoot) || null;
    if (!row && metaTk) {
      row = rows.find((r) => r?.th?.topicKey === metaTk) || null;
    }
    if (row) {
      const th = row.th || {}, topic = cleanTopicText(th.topic || ""), topicKey = normalizeTopicKey(topic), rootId = String(th.rootId || "").trim();
      const inTopPins = Array.isArray(topPins) && topPins.some((p) => (rootId && p.rootId === rootId) || (topicKey && p.topicKey === topicKey));
      if (!topic || row.isClosed || inTopPins) {
        if (canPrune) _saveLastUnpinnedTopicRoot("");
        return null;
      }
      const title = cleanNotebookTitle(th.title) || cleanTopicText(th.title) || topic || tx("drawer.threadTitle");
      const latestId = String(th.latest?.id || rootId || "").trim();
      const inSupTopics = Array.isArray(sup?.topics) && sup.topics.some((t) => t && (t.root_id === rootId || (topicKey && normalizeTopicKey(t.topic || "") === topicKey)));
      const nextOffWindow = !inSupTopics;
      if (rootId && (rootId !== lastUnpinnedTopicRoot || !meta || meta.topic !== topic || meta.title !== title || meta.offWindow !== nextOffWindow)) {
        _saveLastUnpinnedTopicRoot(rootId, { rootId, topic, title, latestId, offWindow: nextOffWindow });
      }
      return {
        key: rootId ? `r:${rootId}` : `t:${topicKey}`,
        rootId,
        latestId,
        topic,
        topicKey,
        title,
        status: topbarTopicStatus(row),
        isTemp: true,
        isRecent: true,
        isPinned: !!row.isPinned,
        isSelected: false,
      };
    }
    // Check quiet historical threads in sup.threads before considering off-window metadata fallback.
    const supThreads = Array.isArray(sup?.threads) ? sup.threads : [];
    const thMatch = supThreads.find((t) => t && (t.root_id === lastUnpinnedTopicRoot || (metaTk && normalizeTopicKey(t.topic || "") === metaTk))) || null;
    if (thMatch) {
      const topic = cleanTopicText(thMatch.topic || meta?.topic || ""), topicKey = normalizeTopicKey(topic), rootId = String(thMatch.root_id || lastUnpinnedTopicRoot || "").trim();
      const inTopPins = Array.isArray(topPins) && topPins.some((p) => (rootId && p.rootId === rootId) || (topicKey && p.topicKey === topicKey));
      if (!topic || thMatch.closed || _isTopicClosedByKey(topicKey) || inTopPins) {
        if (canPrune) _saveLastUnpinnedTopicRoot("");
        return null;
      }
      const title = cleanNotebookTitle(thMatch.title || "") || cleanTopicText(thMatch.title || "") || topic || tx("drawer.threadTitle");
      const latestId = String(thMatch.latest_id || rootId || "").trim();
      if (rootId && (rootId !== lastUnpinnedTopicRoot || !meta || meta.topic !== topic || meta.title !== title)) {
        _saveLastUnpinnedTopicRoot(rootId, { rootId, topic, title, latestId, offWindow: true });
      }
      return {
        key: rootId ? `r:${rootId}` : `t:${topicKey}`,
        rootId,
        latestId,
        topic,
        topicKey,
        title,
        status: "idle",
        isTemp: true,
        isRecent: true,
        isPinned: isTopicRowPinned({ rootId, topic, topicKey }),
        isSelected: false,
      };
    }
    // Preserve off-window (>24h / >200-entry) historical topics not shown in top 4 pins via lightweight metadata unless closed/deleted.
    if (meta?.topic && (meta.offWindow || !!sup?.earlier)) {
      const topic = cleanTopicText(meta.topic), topicKey = normalizeTopicKey(topic), rootId = lastUnpinnedTopicRoot;
      const inTopPins = Array.isArray(topPins) && topPins.some((p) => (rootId && p.rootId === rootId) || (topicKey && p.topicKey === topicKey));
      if (!topic || _isTopicClosedByKey(topicKey) || inTopPins) {
        if (canPrune) _saveLastUnpinnedTopicRoot("");
        return null;
      }
      return {
        key: rootId ? `r:${rootId}` : `t:${topicKey}`,
        rootId,
        latestId: String(meta.latestId || rootId || "").trim(),
        topic,
        topicKey,
        title: meta.title || topic || tx("drawer.threadTitle"),
        status: "idle",
        isTemp: true,
        isRecent: true,
        isPinned: isTopicRowPinned({ rootId, topic, topicKey }),
        isSelected: false,
      };
    }
    if (canPrune) _saveLastUnpinnedTopicRoot("");
    return null;
  }
  function _readTcTrackGeom(canFlip) {
    const overBefore = canFlip && (tcTrackEl.scrollWidth || 0) > (tcTrackEl.clientWidth || 0) + 1;
    const beforeLeft = canFlip ? new Map() : null;
    const recentSepRef = typeof tcRecentSep !== "undefined" ? tcRecentSep : null;
    let prevSel = null;
    const scanParent = (parent, allowFlip) => {
      for (const ch of (parent?.children || [])) {
        const isSeg = !!ch?.classList?.contains?.("tc-seg-item");
        if (!ch || ch.hidden || (!isSeg && ch !== tcMainSep && ch !== recentSepRef)) continue;
        if (allowFlip && beforeLeft) { const r = ch.getBoundingClientRect?.(); if (r?.width > 0) beforeLeft.set(ch, r.left); }
        if (isSeg) {
          const p = typeof _tcThumbPos === "function" ? _tcThumbPos(ch) : { left: ch.offsetLeft || 0, width: ch.offsetWidth || 0 };
          ch._tcL = p.left; ch._tcW = p.width;
          if (!prevSel && ch.classList.contains("is-selected")) prevSel = ch;
        }
      }
    };
    if (typeof tcAnchorsEl !== "undefined" && tcAnchorsEl && tcAnchorsEl !== tcTrackEl) scanParent(tcAnchorsEl, false);
    scanParent(tcTrackEl, true);
    return { overBefore, beforeLeft, prevSel };
  }
  function syncTopbarPinnedDom(items, mainSelected, opts = null) {
    if (!tcTrackEl || typeof document?.createElement !== "function" || typeof tcTrackEl.insertBefore !== "function") return;
    const renaming = !!tsbRenameState, skipReads = !!opts?.skipLayoutReads;
    const trackVisible = !skipReads && !!(tsbEl && !tsbEl.hidden && !tcTrackEl.hidden);
    const canFlip = !opts?.immediate && !renaming && trackVisible && opts?.wasVisible !== false && !_tcDrag?.started && typeof tcTrackEl.getBoundingClientRect === "function" && (typeof gmLive !== "function" || gmLive());
    const preG = opts?.preGeom || (trackVisible ? _readTcTrackGeom(canFlip) : null);
    const overBefore = !!preG?.overBefore, beforeLeft = preG?.beforeLeft || null, prevSel = preG?.prevSel || null;
    const prevLeft = prevSel?._tcL || 0, prevWidth = prevSel?._tcW || 0;
    const setSegBtn = (b, sel, lbl, ttl = lbl) => { nbSetCls(b, "is-selected", sel); nbSetAttr(b, "aria-pressed", String(sel)); nbSetProp(b, "title", ttl); _setTcLabel(b, lbl); };
    if (tcMainBtn) { const l = tx("topic.mainAnchor"); setSegBtn(tcMainBtn, mainSelected, l, mainSelected ? l : tx("topic.exitFilterAria")); }
    const todaySelected = !!opts?.todaySelected;
    if (tcTodayBtn && (tcTodayBtn.parentNode === tcTrackEl || (tcAnchorsEl && tcTodayBtn.parentNode === tcAnchorsEl))) setSegBtn(tcTodayBtn, todaySelected, tx("today.tab"));
    const prevSepHidden = !!tcMainSep?.hidden;
    if (tcMainSep) tcMainSep.hidden = !items.length;
    const sepChanged = !!tcMainSep && !!tcMainSep.hidden !== prevSepHidden;
    const hasRecentSepSlot = typeof tcRecentSep !== "undefined";
    const prevRecentSepHidden = !hasRecentSepSlot || !tcRecentSep || !!tcRecentSep.hidden;
    const recentIdx = items.findIndex((it) => it && it.isRecent);
    const showRecentSep = recentIdx >= 0 && items.some((it) => it && !it.isTemp);
    const existing = new Map();
    const preFitHidden = new Set();
    for (const ch of [...(tcTrackEl.children || [])]) {
      if (ch?.classList?.contains?.("tc-pin-item")) {
        if (ch.dataset?.tcFitHide === "1") preFitHidden.add(ch);
        const k = ch.dataset?.tcKey || "";
        if (k && !existing.has(k)) existing.set(k, ch);
        else ch.remove?.();
      }
    }
    const used = new Set(), entered = [];
    let nextSel = todaySelected ? tcTodayBtn : (mainSelected ? tcMainBtn : null), renamingBtn = null;
    const recentIcoHtml = typeof ICON_TC_RECENT === "string" ? ICON_TC_RECENT : "";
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
      const st = item.status || "idle", hasDot = st === "attn", isRecent = !!item.isRecent, isUnpinnedRecent = isRecent && !item.isPinned;
      nbSetProp(btn, "className", `tc-seg-item tc-pin-item${item.isSelected ? " is-selected" : ""}${item.isTemp ? " is-temp" : ""}${isRecent ? " is-recent" : ""}${_tcDrag?.started && _tcDrag.item === btn ? " is-dragging" : ""}${_tcDrag?.started && _tcDrag.item !== btn && btn.classList?.contains?.("is-drag-shift") ? " is-drag-shift" : ""}`);
      Object.assign(btn.dataset, { tcKey: item.key, tcRoot: item.rootId || "", tcTopic: item.topic || "", tcLatest: item.latestId || "", tcStatus: st, tcTitle: item.title || "" });
      if (isRecent) btn.dataset.tcRecent = "1";
      else delete btn.dataset.tcRecent;
      nbSetAttr(btn, "aria-pressed", item.isSelected ? "true" : "false");
      nbSetProp(btn, "title", isUnpinnedRecent ? tx("topic.recentSlotTitle", "最近打开 · {title}", { title: item.title }) : item.title);
      if (isUnpinnedRecent) nbSetAttr(btn, "aria-description", tx("topic.recentSlotHint", "最近打开的未置顶话题"));
      else btn.removeAttribute?.("aria-description");
      const isRenameTarget = renaming && !renamingBtn && _matchStageRenameBtn(btn, tsbRenameState);
      if (isRenameTarget) {
        renamingBtn = btn;
        btn.hidden = true;
        btn.dataset.tcRenaming = "1";
      } else {
        if (btn.dataset?.tcRenaming === "1") {
          btn.hidden = false;
          delete btn.dataset.tcRenaming;
        }
        if (btn.dataset?.tcFitHide === "1") {
          btn.hidden = false;
          delete btn.dataset.tcFitHide;
        }
        btn.classList?.remove?.("is-fit-single");
      }
      const kids = [...(btn.children || [])];
      const curDot = kids.find((c) => c?.classList?.contains?.("tc-pin-dot")) || null;
      if (hasDot) {
        if (curDot) nbSetProp(curDot, "className", `tc-pin-dot is-${st}`);
        else btn.insertBefore(mkTopicEl("span", `tc-pin-dot is-${st}`, "", { "aria-hidden": "true" }), btn.children?.[0] || null);
      } else if (curDot) {
        curDot.remove?.();
      }
      const curIco = kids.find((c) => c?.classList?.contains?.("tc-recent-ico")) || null;
      const lblEl = kids.find((c) => c?.classList?.contains?.("tc-pin-lbl")) || null;
      if (isUnpinnedRecent) {
        if (!curIco) {
          const ico = mkTopicEl("span", "tc-recent-ico", "", { "aria-hidden": "true" });
          if (recentIcoHtml) ico.innerHTML = recentIcoHtml;
          btn.insertBefore(ico, lblEl || null);
        }
      } else if (curIco) {
        curIco.remove?.();
      }
      _setTcLabel(btn, item.title);
      if (item.isSelected) nextSel = btn;
      return btn;
    };
    const nodes = items.map(makeBtn);
    const draggingActive = !!_tcDrag?.started;
    let domMutated = false;
    if (!draggingActive) {
      for (const ch of [...(tcTrackEl.children || [])]) {
        if (ch?.classList?.contains?.("tc-pin-item") && !used.has(ch)) { ch.remove?.(); domMutated = true; }
      }
    }
    const mvPin = (n, ref) => { if (n.parentNode === tcTrackEl && !(typeof Node !== "undefined" && n instanceof Node)) n.remove?.(); _nbPlace(tcTrackEl, n, ref); };
    const _nextPinSib = (el) => {
      let cur = _nextSib(el);
      while (cur && !cur.classList?.contains?.("tc-pin-item")) cur = _nextSib(cur);
      return cur;
    };
    const curPins = [...(tcTrackEl.children || [])].filter((c) => c?.classList?.contains?.("tc-pin-item"));
    let activeRecentSep = hasRecentSepSlot ? tcRecentSep : null;
    if (!draggingActive && (curPins.length !== nodes.length || curPins.some((c, i) => c !== nodes[i]))) {
      domMutated = true;
      const renIdx = renamingBtn ? nodes.indexOf(renamingBtn) : -1;
      if (renIdx >= 0 && tsbRenameForm?.parentNode === tcTrackEl) {
        // Reorder siblings around stationary tsbRenameForm so live input never blurs or loses IME state.
        if (_nextSib(tsbRenameForm) !== renamingBtn) mvPin(renamingBtn, _nextSib(tsbRenameForm));
        for (let i = 0; i < renIdx; i++) mvPin(nodes[i], tsbRenameForm);
        let afterRef = null;
        for (let i = nodes.length - 1; i > renIdx; i--) {
          const node = nodes[i];
          if (node.parentNode === tcTrackEl && _nextPinSib(node) === afterRef) { afterRef = node; continue; }
          mvPin(node, afterRef);
          afterRef = node;
        }
      } else {
        for (let i = nodes.length - 1; i >= 0; i--) {
          const node = nodes[i], nextPin = nodes[i + 1] || null;
          if (node.parentNode === tcTrackEl && _nextPinSib(node) === nextPin) continue;
          const insRef = (nextPin && activeRecentSep && activeRecentSep.parentNode === tcTrackEl && _nextSib(activeRecentSep) === nextPin)
            ? activeRecentSep
            : nextPin;
          mvPin(node, insRef);
        }
      }
    }
    if (showRecentSep && !activeRecentSep && hasRecentSepSlot) {
      activeRecentSep = tcRecentSep = mkTopicEl("span", "tc-sep tc-recent-sep", "", { id: "tc-recent-sep", "aria-hidden": "true" });
    }
    if (activeRecentSep) {
      if (showRecentSep) {
        const recentNode = nodes[recentIdx];
        const sepTarget = (renamingBtn === recentNode && tsbRenameForm?.parentNode === tcTrackEl) ? tsbRenameForm : recentNode;
        if (sepTarget && (activeRecentSep.parentNode !== tcTrackEl || _nextSib(activeRecentSep) !== sepTarget)) {
          mvPin(activeRecentSep, sepTarget);
          domMutated = true;
        }
        activeRecentSep.hidden = false;
      } else {
        activeRecentSep.hidden = true;
      }
    }
    const fitRes = (!skipReads && !renaming && !draggingActive && trackVisible)
      ? fitTopbarTopics(preFitHidden)
      : { changed: false, revealed: [] };
    const fitChanged = !!fitRes?.changed;
    const sepChangedAfter = !!tcMainSep && !!tcMainSep.hidden !== prevSepHidden;
    const recentSepChanged = !!activeRecentSep && (!!activeRecentSep.hidden !== prevRecentSepHidden);
    const anySepChanged = sepChangedAfter || recentSepChanged;
    const scrollTarget = renaming && tsbRenameForm?.parentNode === tcTrackEl ? tsbRenameForm : nextSel;
    if (!skipReads && !renaming && scrollTarget && !scrollTarget.hidden && (domMutated || anySepChanged || fitChanged || overBefore || prevSel !== nextSel) && tcTrackEl.scrollWidth > tcTrackEl.clientWidth + 1 && typeof scrollTarget.scrollIntoView === "function") {
      try { scrollTarget.scrollIntoView({ block: "nearest", inline: "nearest", container: "nearest" }); }
      catch { try { scrollTarget.scrollIntoView({ block: "nearest", inline: "nearest" }); } catch {} }
    }
    if (canFlip && (domMutated || anySepChanged || fitChanged)) {
      _stopTcThumbGlide();
      _stopTcItemAnims();
      const overAfter = (tcTrackEl.scrollWidth || 0) > (tcTrackEl.clientWidth || 0) + 1;
      const moves = [];
      for (const [el, bLeft] of beforeLeft) {
        if (!el?.isConnected || el.hidden) continue;
        const r = el.getBoundingClientRect?.();
        if (!(r?.width > 0)) continue;
        const dx = bLeft - r.left;
        if (Math.abs(dx) >= 1 && Math.abs(dx) <= 600) moves.push([el, dx]);
      }
      const newPinSet = new Set(entered.filter((el) => el?.isConnected !== false && !el.hidden));
      for (const el of (fitRes?.revealed || [])) {
        if (el?.isConnected !== false && !el.hidden) newPinSet.add(el);
      }
      const newPins = [...newPinSet];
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
    } else if (!renaming && !opts?.skipGlide && trackVisible && !domMutated && !fitChanged && prevSel && nextSel && prevSel !== nextSel && prevSel.isConnected !== false && !prevSel.hidden && !nextSel.hidden) {
      if (_tcItemAnims.size) _stopTcItemAnims();
      _tcGlideThumb(prevSel, prevLeft, prevWidth, nextSel, preG && nextSel._tcW > 0 ? nextSel._tcL : -1, preG && nextSel._tcW > 0 ? nextSel._tcW : -1);
    } else if (!trackVisible || renaming || fitChanged) {
      _stopTcThumbGlide();
      if (!trackVisible) _stopTcItemAnims();
    }
    if (!skipReads && (domMutated || anySepChanged || fitChanged || !preG)) _syncTcTrackFade();
  }
  let _tcFitRAF = 0;
  let _tcFitSettleTimer = 0;
  function _clearTopbarFitHides(pins) {
    for (let i = 0; i < pins.length; i++) {
      const btn = pins[i];
      if (!btn || btn.dataset?.tcRenaming === "1") continue;
      if (btn.dataset?.tcFitHide === "1") {
        btn.hidden = false;
        delete btn.dataset.tcFitHide;
      }
      btn.classList?.remove?.("is-fit-single");
    }
    tsbEl?.style?.removeProperty?.("--tc-fit-single-max");
  }
  function _evalCssLenExpr(raw, containerW) {
    const s = String(raw || "").trim();
    if (!s || s === "none" || s === "auto") return NaN;
    const pxM = s.match(/^(-?\d+(?:\.\d+)?)px$/i);
    if (pxM) return parseFloat(pxM[1]);
    const pctM = s.match(/^(-?\d+(?:\.\d+)?)%$/);
    if (pctM) return containerW > 0 ? (parseFloat(pctM[1]) / 100) * containerW : NaN;
    const fnM = s.match(/^(min|max|clamp)\(([\s\S]+)\)$/i);
    if (!fnM) return NaN;
    const fn = fnM[1].toLowerCase();
    const inner = fnM[2];
    const parts = [];
    let depth = 0, cur = "";
    for (let i = 0; i < inner.length; i++) {
      const ch = inner[i];
      if (ch === "(") depth++;
      else if (ch === ")") depth--;
      if (ch === "," && depth === 0) { parts.push(cur.trim()); cur = ""; }
      else cur += ch;
    }
    if (cur.trim()) parts.push(cur.trim());
    const vals = parts.map((p) => _evalCssLenExpr(p, containerW));
    if (!vals.length || vals.some((v) => !Number.isFinite(v))) return NaN;
    if (fn === "min") return Math.min(...vals);
    if (fn === "max") return Math.max(...vals);
    if (fn === "clamp" && vals.length === 3) return Math.min(vals[2], Math.max(vals[0], vals[1]));
    return NaN;
  }
  function _resolveTopbarCssMaxW(el, headW, cs) {
    const raw = cs?.maxWidth || "";
    const parsed = _evalCssLenExpr(raw, headW);
    if (Number.isFinite(parsed) && parsed > 0) return Math.floor(parsed);
    if (raw && raw !== "none" && cs?.position === "absolute" && el?.style && typeof el.getBoundingClientRect === "function") {
      const prevW = el.style.width;
      try {
        el.style.width = "100000px";
        const probed = el.getBoundingClientRect().width || 0;
        el.style.width = prevW;
        if (probed > 0 && probed < 50000) return Math.floor(probed);
      } catch {
        try { el.style.width = prevW; } catch {}
      }
    }
    return NaN;
  }
  function fitTopbarTopics(preFitHidden = null) {
    const noChange = { changed: false, revealed: [] };
    if (!tsbEl || tsbEl.hidden || !tcTrackEl || tcTrackEl.hidden) return noChange;
    if (tsbRenameState || _tcDrag?.started) return noChange;
    const pins = [...(tcTrackEl.children || [])].filter((c) => c?.classList?.contains?.("tc-pin-item") && c.dataset?.tcRenaming !== "1");
    if (!pins.length) {
      if (tcMainSep) tcMainSep.hidden = true;
      if (typeof tcRecentSep !== "undefined" && tcRecentSep) tcRecentSep.hidden = true;
      return noChange;
    }
    if (typeof narrow === "function" && narrow()) {
      _clearTopbarFitHides(pins);
      return noChange;
    }
    const dHead = tsbEl.closest?.(".d-head");
    const headR = dHead?.getBoundingClientRect?.();
    if (!headR || !(headR.width >= 540)) {
      _clearTopbarFitHides(pins);
      return noChange;
    }
    const wasHidden = (preFitHidden && typeof preFitHidden.has === "function")
      ? preFitHidden
      : new Set(pins.filter((b) => b.hidden || b.dataset?.tcFitHide === "1"));
    // Cancel any live FLIP translate3d transforms before measuring widths/scrollWidth so animations never inflate overflow.
    if (_tcItemAnims.size) _stopTcItemAnims();
    _clearTopbarFitHides(pins);
    if (tcMainSep) tcMainSep.hidden = false;
    const pinWidths = new Map();
    for (let i = 0; i < pins.length; i++) {
      const w = pins[i].getBoundingClientRect?.()?.width || 0;
      if (!(w > 0)) return noChange;
      pinWidths.set(pins[i], Math.ceil(w));
    }
    const leftEl = dHead.querySelector?.("#collie-head-btn") || dHead.querySelector?.(".chp-title");
    const rightEl = dHead.querySelector?.(".d-head-acts");
    const leftR = leftEl?.getBoundingClientRect?.();
    const rightR = rightEl?.getBoundingClientRect?.();
    const air = 16;
    const leftBound = (leftR && leftR.width > 0 ? leftR.right : headR.left + 20) + air;
    const rightBound = (rightR && rightR.width > 0 ? rightR.left : headR.right - 20) - air;
    const cs = typeof getComputedStyle === "function" ? getComputedStyle(tsbEl) : null;
    let availW = Math.floor(Math.max(0, rightBound - leftBound));
    if (cs?.position === "absolute") {
      const tsbR = tsbEl.getBoundingClientRect?.();
      if (tsbR && tsbR.width > 0) {
        const cx = tsbR.left + tsbR.width / 2;
        const symW = Math.floor(Math.max(0, Math.min(cx - leftBound, rightBound - cx)) * 2);
        if (symW > 0) availW = Math.min(availW, symW);
      }
    }
    const resolvedMaxW = _resolveTopbarCssMaxW(tsbEl, headR.width, cs);
    if (Number.isFinite(resolvedMaxW) && resolvedMaxW > 0) availW = Math.min(availW, resolvedMaxW);
    if (!(availW > 0)) return noChange;
    const gap = 3;
    const sepW = 9;
    let anchorsW = 12;
    if (tcAnchorsEl) {
      for (const ch of [...(tcAnchorsEl.children || [])]) {
        if (!ch || ch.hidden || ch === tcMainSep) continue;
        const w = ch.getBoundingClientRect?.()?.width || 0;
        if (w > 0) anchorsW += Math.ceil(w) + gap;
      }
    }
    const selectedPin = pins.find((b) => b.classList?.contains?.("is-selected")) || null;
    const permPins = pins.filter((b) => !b.classList?.contains?.("is-temp") && !b.classList?.contains?.("is-recent"));
    const recentPins = pins.filter((b) => b.classList?.contains?.("is-temp") || b.classList?.contains?.("is-recent"));
    const kept = new Set();
    let used = anchorsW + sepW;
    if (selectedPin) {
      const selW = (pinWidths.get(selectedPin) || 0) + gap;
      kept.add(selectedPin);
      used += selW;
      if (used > availW) {
        const singleMax = Math.max(72, availW - anchorsW - sepW - gap);
        selectedPin.classList?.add?.("is-fit-single");
        tsbEl.style?.setProperty?.("--tc-fit-single-max", `${singleMax}px`);
      }
    }
    if (used <= availW) {
      const selIsRecent = !!(selectedPin && selectedPin.classList?.contains?.("is-recent"));
      let recSepReserved = false;
      for (let i = 0; i < permPins.length; i++) {
        const btn = permPins[i];
        if (kept.has(btn)) continue;
        const extraSep = selIsRecent && !recSepReserved ? sepW : 0;
        const w = (pinWidths.get(btn) || 0) + gap + extraSep;
        if (used + w <= availW) {
          kept.add(btn);
          used += w;
          if (extraSep) recSepReserved = true;
        } else {
          break;
        }
      }
      for (let i = 0; i < recentPins.length; i++) {
        const btn = recentPins[i];
        if (kept.has(btn)) continue;
        const needsSep = kept.size > 0 && [...kept].some((b) => !b.classList?.contains?.("is-temp"));
        const w = (pinWidths.get(btn) || 0) + gap + (needsSep ? sepW : 0);
        if (used + w <= availW) {
          kept.add(btn);
          used += w;
        }
      }
    }
    for (let i = 0; i < pins.length; i++) {
      const btn = pins[i];
      const hide = !kept.has(btn);
      btn.hidden = hide;
      if (hide) btn.dataset.tcFitHide = "1";
      else delete btn.dataset.tcFitHide;
    }
    const syncFitSeps = () => {
      if (tcMainSep) tcMainSep.hidden = kept.size === 0;
      if (typeof tcRecentSep !== "undefined" && tcRecentSep) {
        const keptArr = [...kept];
        const showRecSep = keptArr.some((b) => b.classList?.contains?.("is-recent"))
          && keptArr.some((b) => !b.classList?.contains?.("is-temp"));
        tcRecentSep.hidden = !showRecSep;
      }
    };
    // Apply separator visibility BEFORE overflow guard so #tc-recent-sep's 9px width is strictly budgeted.
    syncFitSeps();
    // Exact real-DOM guard: never leave a partially clipped pin inside #tc-track
    while (tcTrackEl.clientWidth > 0 && tcTrackEl.scrollWidth > tcTrackEl.clientWidth + 1) {
      const drop = [...kept].reverse().find((b) => b !== selectedPin);
      if (!drop) break;
      kept.delete(drop);
      drop.hidden = true;
      drop.dataset.tcFitHide = "1";
      syncFitSeps();
    }
    // Single overlong selected topic guard: tighten --tc-fit-single-max against exact remaining track excess
    if (selectedPin && tcTrackEl.clientWidth > 0 && tcTrackEl.scrollWidth > tcTrackEl.clientWidth + 1) {
      const excess = Math.ceil(tcTrackEl.scrollWidth - tcTrackEl.clientWidth);
      const curW = Math.floor(selectedPin.getBoundingClientRect?.()?.width || 0);
      if (curW > 0) {
        const tightMax = Math.max(72, curW - excess - 2);
        selectedPin.classList?.add?.("is-fit-single");
        tsbEl.style?.setProperty?.("--tc-fit-single-max", `${tightMax}px`);
      }
    }
    syncFitSeps();
    let changed = false;
    const revealed = [];
    for (let i = 0; i < pins.length; i++) {
      const btn = pins[i];
      const wasH = wasHidden.has(btn);
      const nowH = !!btn.hidden;
      if (wasH !== nowH) {
        changed = true;
        if (wasH && !nowH) revealed.push(btn);
      }
    }
    _syncTcTrackFade();
    return { changed, revealed };
  }
  function scheduleFitTopbarTopics(withSettle = false) {
    if (typeof requestAnimationFrame === "function") {
      if (!_tcFitRAF) {
        _tcFitRAF = requestAnimationFrame(() => {
          _tcFitRAF = 0;
          fitTopbarTopics();
        });
      }
    } else {
      fitTopbarTopics();
    }
    if (withSettle && typeof setTimeout === "function") {
      if (_tcFitSettleTimer) clearTimeout(_tcFitSettleTimer);
      _tcFitSettleTimer = setTimeout(() => {
        _tcFitSettleTimer = 0;
        fitTopbarTopics();
      }, 320);
    }
  }
  function getActiveTopicStageMeta(knownInfo = null) {
    if (!activeThreadRoot) return null;
    const th = resolveActiveTopicThread(knownInfo);
    const rawTopic = cleanTopicText(th?.topic || _topicFilterFallbackTopic || ""), tk = normalizeTopicKey(rawTopic);
    const title = cleanNotebookTitle(th?.title) || cleanTopicText(th?.title || "") || rawTopic || tx("drawer.threadTitle");
    const tone = typeof topicDotTone === "function" ? topicDotTone(rawTopic || title) : "0";
    const isNamed = !!rawTopic;
    const isPinned = !!(isNamed && isTopicRowPinned(th || { rootId: activeThreadRoot, topic: rawTopic, topicKey: tk }));
    const supMatch = (sup?.topics || []).find((t) => t && ((tk && normalizeTopicKey(t.topic) === tk) || t.root_id === activeThreadRoot))
      || (sup?.threads || []).find((t) => t && ((tk && normalizeTopicKey(t.topic) === tk) || t.root_id === activeThreadRoot));
    return { th, rawTopic, title, tone, isNamed, isPinned, isClosed: !!(th?.closed || supMatch?.closed || activeThreadTopic()?.closed) };
  }
  function syncTopicStageUI(knownInfo = null, nbData = null, opts = null) {
    const active = !!activeThreadRoot, superInp = $("#super-input"), onbGated = superInp?.dataset?.onbGated || "", lang = curLang();
    const setItem = (el, hide, txt) => { if (!el) return; if (el.hidden !== hide) el.hidden = hide; if (txt != null && el.textContent !== txt) el.textContent = txt; };
    const meta = active ? getActiveTopicStageMeta(knownInfo) : null;
    if (active && !meta) return;
    const hasAnyPins = !!(pinnedTopicsLocal.size
      || (Array.isArray(sup?.pinned_topics) && sup.pinned_topics.length)
      || (!serverHasPinnedTopics && loadPinnedTopicsFallback().length)
      || (sup?.topics || []).some((t) => t?.pinned));
    const topbarGated = onbGated === "1" || !!cachePreAuth;
    const rowsData = (hasAnyPins || active || !!lastUnpinnedTopicRoot) ? (nbData || collectNotebookTopicRows()) : null;
    const topPins = hasAnyPins ? collectTopbarPinnedTopics(rowsData) : [];
    const canPruneRecent = !topbarGated && !(typeof hydratedFromCache !== "undefined" && hydratedFromCache && !(typeof liveSuperSynced !== "undefined" && liveSuperSynced)) && (
      (typeof liveSuperSynced !== "undefined" && liveSuperSynced)
      || (typeof booted !== "undefined" && booted && ((sup?.chat_revision || 0) > 0 || (sup?.topics?.length || 0) > 0 || (sup?.entries?.length || 0) > 0))
    );
    const recentItem = resolveRecentUnpinnedTopicItem(rowsData, topPins, canPruneRecent);
    const activeKey = active ? normalizeTopicKey(meta.rawTopic || "") : "";
    const activeRow = active && rowsData
      ? (rowsData.allRows.find((r) => (r.th?.rootId && r.th.rootId === activeThreadRoot) || (activeKey && r.th?.topicKey === activeKey)) || null)
      : null;
    const activeStatus = active ? topbarTopicStatus(activeRow) : "idle";
    const activePinIdx = active
      ? topPins.findIndex((p) => (p.rootId && p.rootId === activeThreadRoot) || (activeKey && p.topicKey === activeKey))
      : -1;
    const isTempActive = active && activePinIdx < 0;
    const segItems = topPins.map((p, i) => ({ ...p, isTemp: false, isRecent: false, isSelected: i === activePinIdx }));
    if (isTempActive) {
      const isOverflowPinned = !!(meta.isNamed && meta.isPinned && !meta.isClosed);
      const isActiveRecent = isOverflowPinned || !!(
        meta.isNamed && !meta.isClosed
        && lastUnpinnedTopicRoot
        && (
          activeThreadRoot === lastUnpinnedTopicRoot
          || (recentItem && ((recentItem.rootId && recentItem.rootId === activeThreadRoot) || (activeKey && recentItem.topicKey === activeKey)))
          || (activeKey && lastUnpinnedTopicMeta?.topic && normalizeTopicKey(lastUnpinnedTopicMeta.topic) === activeKey)
        )
      );
      segItems.push({
        key: (isActiveRecent && !isOverflowPinned && recentItem?.key) ? recentItem.key : (activeThreadRoot ? `r:${activeThreadRoot}` : `t:${activeKey}`),
        rootId: activeThreadRoot,
        latestId: String(meta.th?.latest?.id || activeThreadRoot || "").trim(),
        topic: meta.rawTopic || "",
        topicKey: activeKey,
        title: meta.title,
        status: activeStatus,
        isTemp: true,
        isRecent: isActiveRecent,
        isPinned: isOverflowPinned,
        isSelected: true,
      });
    } else if (recentItem) {
      segItems.push(recentItem);
    }
    const hasRecentSlot = segItems.some((b) => b.isRecent);
    const todayActive = typeof todayViewActive !== "undefined" && !!todayViewActive;
    const hasTodayAnchor = !!(tcTodayBtn && (tcTodayBtn.parentNode === tcTrackEl || (tcAnchorsEl && tcTodayBtn.parentNode === tcAnchorsEl)));
    const editing = !!tsbRenameState, canRename = active && canRenameThreadObj(meta.th);
    const renValid = editing ? _stageRenameTargetStillValid(tsbRenameState) : false;
    const showCrumb = !topbarGated && (active || todayActive || topPins.length > 0 || !!recentItem || editing || hasTodayAnchor);
    const renSig = editing ? `${tsbRenameState.key || ""}|${tsbRenameState.rootId || ""}|${tsbRenameState.fromTopic || ""}|${+renValid}` : "";
    const itemsSig = segItems.map((b) => `${b.key}|${b.rootId}|${b.title}|${b.status}|${+b.isTemp}|${+!!b.isRecent}|${+!!b.isPinned}|${+b.isSelected}`).join("\x1e");
    const sigTail = `${+editing}|${renSig}|${lang}|${onbGated}|${+topbarGated}|${itemsSig}`;
    const sig = active
      ? `1|${activeThreadRoot}|${meta.title}|${meta.tone}|${activeStatus}|${activePinIdx}|${+isTempActive}|${+meta.isNamed}|${+meta.isPinned}|${+meta.isClosed}|${+canRename}|${+topicCloseBusy}|${sigTail}`
      : `0|${+todayActive}|${sigTail}`;
    const topbarOpts = opts?.immediate && !opts?.keepMobAnim ? { immediate: true } : null;
    if (sig === _tsbUiSig && !!$("#v-collie")?.classList?.contains?.("is-topic-filtered") === active && (!tsbEl || tsbEl.hidden === !showCrumb)) {
      if (typeof syncTodayMobBar === "function") syncTodayMobBar();
      if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar(topbarOpts);
      if (typeof syncMobileTopicWorkerPill === "function") syncMobileTopicWorkerPill();
      return;
    }
    _tsbUiSig = sig;
    const wasHidden = !!tsbEl?.hidden;
    const skipTopbarReads = !!opts?.skipTopbarReads || (typeof narrow === "function" && narrow());
    const preTopbarGeom = (!editing && !skipTopbarReads && showCrumb && !wasHidden && tsbEl && tcTrackEl && !tcTrackEl.hidden)
      ? _readTcTrackGeom(!opts?.immediate && !_tcDrag?.started && typeof tcTrackEl.getBoundingClientRect === "function" && (typeof gmLive !== "function" || gmLive()))
      : null;
    $("#v-collie")?.classList?.toggle?.("is-topic-filtered", active);
    if (typeof syncMobileHomeTopbar === "function") syncMobileHomeTopbar(topbarOpts);
    if (typeof syncMobileTopicWorkerPill === "function") syncMobileTopicWorkerPill();
    syncSideActive();
    if (superInp && onbGated !== "1") {
      const p = tx(active ? "topic.inputPh" : "collie.inputPlaceholder");
      if (superInp.placeholder !== p) superInp.placeholder = p;
    }
    if (tsbEl) {
      tsbEl.hidden = !showCrumb;
      for (const [c, v] of [["is-active", active || todayActive], ["is-today-active", todayActive], ["has-pins", topPins.length > 0], ["has-recent", hasRecentSlot], ["is-temp-active", isTempActive], ["is-renaming", editing]]) nbSetCls(tsbEl, c, v);
      nbSetAttr(tsbEl, "aria-label", tx(active ? "topic.stageBarAria" : (todayActive ? "today.tab" : "topic.pinnedStripAria")));
      if (active) { Object.assign(tsbEl.dataset, { topicRoot: activeThreadRoot, tsbStatus: activeStatus }); tsbEl.style?.setProperty?.("--topic-dot", `var(--topic-dot-${meta.tone})`); }
      else { delete tsbEl.dataset.topicRoot; delete tsbEl.dataset.tsbStatus; }
    }
    if (tsbMobBackBtn) {
      tsbMobBackBtn.hidden = !(active || todayActive);
      const backToHome = narrow() && typeof _collieSubEntryOrigin !== "undefined" && _collieSubEntryOrigin === "mobile-home";
      const backAria = backToHome ? tx("common.back") : tx(todayActive ? "today.backMainAria" : "topic.exitFilterAria");
      nbSetAttr(tsbMobBackBtn, "aria-label", backAria);
      nbSetProp(tsbMobBackBtn, "title", backAria);
    }
    const skipGlide = _justExitedStageRename || !!opts?.immediate;
    _justExitedStageRename = false;
    const showRen = (st) => { if (tsbRenameForm) { tsbRenameForm.dataset.tsbStatus = st || tsbRenameState.status || (active ? activeStatus : "idle"); tsbRenameForm.hidden = false; } };
    if (editing) {
      if (tcTrackRawEl) {
        syncTopbarPinnedDom(segItems, !active && !todayActive, { wasVisible: !wasHidden && showCrumb, skipGlide: true, todaySelected: todayActive });
        const targetBtn = _findStageRenameBtn(tsbRenameState);
        const mountedInSlot = _mountStageRenameFormInSlot(targetBtn);
        if (mountedInSlot) {
          tsbRenameState.wasInSlot = true;
          tcTrackRawEl.hidden = false;
          showRen(targetBtn?.dataset?.tcStatus);
        } else if (tsbRenameState.wasInSlot) {
          if (renValid) {
            // Target pill was unpinned or bumped out of the 4-pin cap while topic still exists:
            // keep #tsb-rename-form stationary inside visible #tc-track (or parked fallback) with zero blank freeze.
            if (tsbRenameForm?.parentNode === tcTrackEl) {
              tcTrackRawEl.hidden = false;
            } else {
              _parkStageRenameForm();
              tcTrackRawEl.hidden = true;
            }
            showRen();
          } else {
            // Target vanished via SSE (deleted/closed/remotely renamed or merged): cancel cleanly to restore topbar.
            cancelStageTitleRename({ skipSync: true });
            _tsbUiSig = "";
            syncTopicStageUI(knownInfo, nbData);
            return;
          }
        } else {
          // Fallback (minimal DOM where #tc-track has no matching pill): park form under #topic-crumb BEFORE hiding #tc-track.
          _parkStageRenameForm();
          tcTrackRawEl.hidden = true;
          showRen();
        }
      } else showRen();
    } else {
      _parkStageRenameForm();
      if (tcTrackRawEl) tcTrackRawEl.hidden = false;
      _tcHideGen++;
      if (_tcHideTimer) { clearTimeout(_tcHideTimer); _tcHideTimer = 0; }
      const hideAnims = (!showCrumb && !wasHidden && tsbEl && (typeof gmLive !== "function" || gmLive()) && typeof tsbEl.getAnimations === "function")
        ? tsbEl.getAnimations().filter((a) => a && a.playState === "running")
        : [];
      if (hideAnims.length) {
        _stopTcThumbGlide();
        _stopTcItemAnims();
        const gen = _tcHideGen, snapItems = segItems, snapMain = !active && !todayActive, snapToday = todayActive;
        const finishHide = () => {
          if (_tcHideGen !== gen) return;
          if (_tcHideTimer) { clearTimeout(_tcHideTimer); _tcHideTimer = 0; }
          if (tsbEl?.hidden) syncTopbarPinnedDom(snapItems, snapMain, { wasVisible: false, skipGlide: true, todaySelected: snapToday });
        };
        _tcHideTimer = setTimeout(finishHide, 220);
        Promise.allSettled(hideAnims.map(_nbAnimDone)).then(finishHide);
      } else {
        syncTopbarPinnedDom(segItems, !active && !todayActive, { wasVisible: !wasHidden && showCrumb, skipGlide, immediate: !!opts?.immediate, todaySelected: todayActive, preGeom: preTopbarGeom, skipLayoutReads: skipTopbarReads });
      }
    }
    if (typeof syncTodayMobBar === "function") syncTodayMobBar();
    setItem(tsbRenameForm, !editing);
    if (!editing) setItem(tsbRenameErrEl, true, "");
    if (!active) {
      if (!editing) clearStageTransient();
      else closeTsbMoreMenu();
      setItem(tsbTitleBtn, true);
      setItem(tcHeadActsEl, true);
      setItem(tsbMoreBtn, true);
      _syncTcCtxBusy();
      return;
    }
    if (tsbTitleBtn) setItem(tsbTitleBtn, editing, meta.title);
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
    _syncTcCtxBusy();
  }
