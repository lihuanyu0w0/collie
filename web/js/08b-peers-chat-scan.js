  // ── 1-on-1 Pals conversation view (reuses GET /api/super/peers/{id}/messages) ──
  const PEER_CHAT_LONG_CHARS = 340;
  const PEER_CHAT_LONG_LINES = 8;
  const PEER_CHAT_GROUP_GAP_MS = 15 * 60 * 1000;

  function peerDeliveryStatusInfo(msg) {
    if (!msg || msg.direction !== "out") return null;
    const st = String(msg.status || "").toLowerCase();
    if (st === "delivered" || st === "sent" || st === "ok") {
      return { cls: "is-ok", label: tx("peer.historyStatusDelivered", "已送达") };
    }
    if (st === "queued" || st === "pending") {
      return { cls: "is-wait", label: tx("peer.historyStatusQueued", "待上线送达") };
    }
    if (st === "expired") {
      return { cls: "is-warn", label: tx("peer.historyStatusExpired", "已过期") };
    }
    if (st === "failed" || st === "rejected" || st === "error") {
      return { cls: "is-err", label: tx("peer.historyStatusFailed", "未送达") };
    }
    return null;
  }

  function isPeerChatBodyLong(text) {
    const s = String(text || "").trim();
    if (!s) return false;
    if (s.length > 460) return true;
    const lines = s.split("\n");
    if (lines.length > PEER_CHAT_LONG_LINES) return true;
    let visualLines = 0;
    let wideUnits = 0;
    for (let i = 0; i < lines.length; i++) {
      const ln = lines[i];
      if (!ln.trim()) {
        visualLines += 0.65;
        continue;
      }
      let w = 0;
      for (let j = 0; j < ln.length; j++) {
        w += ln.charCodeAt(j) > 0x2e7f ? 1 : 0.54;
      }
      wideUnits += w;
      visualLines += Math.max(1, Math.ceil(w / 36));
      if (visualLines > PEER_CHAT_LONG_LINES + 0.5) return true;
    }
    return wideUnits > PEER_CHAT_LONG_CHARS;
  }

  function peerChatKindKey(kind) {
    const k = String(kind || "").toLowerCase();
    if (k === "fyi") return "fyi";
    if (k === "assist" || k === "handoff") return "assist";
    if (k === "reply") return "reply";
    if (k === "ack") return "ack";
    return k ? "ask" : "";
  }

  function peerReasonLabel(reason) {
    switch (String(reason || "").trim().toLowerCase()) {
      case "remote_revoke": return tx("peer.reason.remote_revoke", "对端已移除");
      case "remote_blocked": return tx("peer.reason.remote_blocked", "对端已拉黑");
      case "poll_401": return tx("peer.reason.poll_401", "轮询鉴权失败");
      case "ping_401": return tx("peer.reason.ping_401", "探活鉴权失败");
      case "send_401": return tx("peer.reason.send_401", "发信鉴权失败");
      case "broadcast_401": return tx("peer.reason.broadcast_401", "广播鉴权失败");
      default: return "";
    }
  }

  function peerErrorTriggerAddr(p) {
    const raw = String(p?.last_error || "");
    const m = raw.match(/https?:\/\/[^\s)）]+/i);
    if (m && m[0]) return m[0];
    return String(p?.primary_addr || "").trim();
  }

  function peerShortAddrHost(addr) {
    return String(addr || "").trim().replace(/^https?:\/\//i, "").replace(/\/+$/, "");
  }

  function findSameNameActivePeerForRevoked(peer, allPeers) {
    if (!peer || peer.status !== "revoked_by_peer" || !Array.isArray(allPeers)) return null;
    const normName = String(peer.name || "").trim().toLowerCase();
    if (!normName) return null;
    const oldHub = String(peer.hub_id || "").trim();
    let best = null;
    let bestTs = -1;
    for (const cand of allPeers) {
      if (!cand || cand.status !== "active" || cand.id === peer.id) continue;
      const candHub = String(cand.hub_id || "").trim();
      if (oldHub && candHub && candHub === oldHub) continue;
      if (String(cand.name || "").trim().toLowerCase() !== normName) continue;
      const ts = +new Date(cand.updated_at || cand.created_at || 0) || 0;
      if (!best || ts >= bestTs) {
        best = cand;
        bestTs = ts;
      }
    }
    if (!best) return null;
    const oldNote = String(peer.note || "").trim();
    const targetNote = String(best.note || "").trim();
    return { target: best, willInheritNote: !!(oldNote && !targetNote), oldNote };
  }

  function hasSameNameRevokedDuplicateFor(peer, allPeers) {
    if (!peer || peer.status !== "active" || !Array.isArray(allPeers)) return false;
    const normName = String(peer.name || "").trim().toLowerCase();
    if (!normName) return false;
    const curHub = String(peer.hub_id || "").trim();
    return allPeers.some((cand) => {
      if (!cand || cand.status !== "revoked_by_peer" || cand.id === peer.id) return false;
      const candHub = String(cand.hub_id || "").trim();
      if (curHub && candHub && candHub === curHub) return false;
      return String(cand.name || "").trim().toLowerCase() === normName;
    });
  }

  function peerHistorySubtitle(p, d) {
    const isRevoked = p?.status === "revoked_by_peer";
    const isAuthFailed = p?.status === "auth_failed";
    if (isRevoked) {
      const rLbl = peerReasonLabel(p?.revoked_reason);
      return rLbl ? `${tx("peer.revokedStatus", "已失效 · 需重配")} · ${rLbl}` : tx("peer.revokedStatus", "已失效 · 需重配");
    }
    if (isAuthFailed) {
      const rLbl = peerReasonLabel(p?.revoked_reason);
      return rLbl ? `${tx("peer.authFailedStatus", "鉴权异常")} · ${rLbl}` : tx("peer.authFailedStatus", "鉴权异常");
    }
    if (p) {
      const subParts = [];
      const modeShort = peerModeInfo(p.mode || "advise").short;
      if (modeShort) subParts.push(modeShort);
      if (p.status === "paused") {
        subParts.push(tx("peer.pausedStatus", "已暂停接收"));
      } else if (p.status === "pending_incoming") {
        subParts.push(tx("peer.row.pendingIn", "待你审批"));
      } else if (p.status === "pending_outgoing") {
        subParts.push(tx("peer.row.pendingOut", "等待对方通过"));
      } else if (p.auto_approve_send === true || p.auto_approve_by_env === true) {
        subParts.push(tx("peer.historySubAutoSend", "自动发信"));
      }
      if (subParts.length) return subParts.join(" · ");
    }
    return d.historyLoading
      ? tx("peer.historyLoading", "正在加载往来对话…")
      : tx("peer.historySubEmpty", "双人专属往来视图");
  }

  function renderPeerChatBodyHTML(text) {
    const s = String(text || "");
    if (!s) return "";
    if (typeof md === "function") return md(s, { untrustedBasic: true });
    return `<p>${esc(s)}</p>`;
  }

  function syncPeerHistoryHeader() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal) return;
    const inHist = !!d.historyPeerId;
    const backBtn = $("#peer-hist-back");
    const iconEl = $("#int-modal-icon");
    const titleEl = $("#int-modal-title");
    const subEl = $("#int-modal-sub");
    const stateEl = $("#int-modal-state");
    const footEl = $("#int-modal-foot");
    if (inHist) {
      intModal.setAttribute("data-peer-view", "history");
      if (backBtn) {
        backBtn.hidden = false;
        backBtn.onclick = () => exitPeerHistory();
      }
      const p = d.historyPeer || (d.data?.peers || []).find((x) => x.id === d.historyPeerId) || null;
      const peerName = p?.name || d.historyFallbackName || d.historyPeerId;
      const isRevoked = p?.status === "revoked_by_peer" || p?.status === "auth_failed";
      if (iconEl) iconEl.innerHTML = `<span class="pm-hist-av">${peerAvatarImgHTML(p || d.historyPeerId, peerName)}</span>`;
      if (titleEl) titleEl.textContent = peerName;
      if (stateEl) stateEl.innerHTML = "";
      if (subEl) subEl.textContent = peerHistorySubtitle(p, d);
      if (footEl) {
        footEl.innerHTML = `<div class="pm-hist-foot">
          <button type="button" class="btn ghost small pm-hist-search-btn" id="peer-hist-search">
            <svg viewBox="0 0 24 24" width="13" height="13" aria-hidden="true"><circle cx="11" cy="11" r="6.5"/><path d="m16 16 4.2 4.2"/></svg>
            <span>${esc(tx("peer.historyFooterSearch", "在主对话中搜索"))}</span>
          </button>
          ${!isRevoked ? `<button type="button" class="btn primary small pm-hist-compose-btn" id="peer-hist-compose">${esc(tx("peer.composeMenu", "发消息"))}</button>` : ""}
        </div>`;
        $("#peer-hist-search", footEl)?.addEventListener("click", () => searchPeerInChat(d.historyPeerId, { fallbackName: peerName }));
        $("#peer-hist-compose", footEl)?.addEventListener("click", () => composeToPeer(d.historyPeerId, peerName));
      }
    } else {
      intModal.removeAttribute("data-peer-view");
      if (backBtn) {
        backBtn.hidden = true;
        backBtn.onclick = null;
      }
      if (iconEl) iconEl.innerHTML = INT_ICONS.peers;
      if (titleEl) titleEl.textContent = tx("peer.title", "Collie 的好狗友");
      if (subEl) subEl.textContent = "";
      if (stateEl) stateEl.innerHTML = "";
      if (footEl) footEl.innerHTML = "";
    }
  }

  function renderPeerHistory(opts = {}) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !d.historyPeerId) return;
    const slot = $("#peer-history-slot");
    if (!slot) return;
    const bodyEl = $("#int-modal-body");
    const prevScrollH = bodyEl ? bodyEl.scrollHeight : 0;
    const prevScrollTop = bodyEl ? bodyEl.scrollTop : 0;

    const p = d.historyPeer || (d.data?.peers || []).find((x) => x.id === d.historyPeerId) || null;
    const peerName = p?.name || d.historyFallbackName || d.historyPeerId;
    const isRevoked = p?.status === "revoked_by_peer" || p?.status === "auth_failed";

    if (d.historyLoading && !d.historyMsgs.length) {
      slot.innerHTML = `<div class="pm-hist-state" role="status"><span class="int-spinner" aria-hidden="true"></span><span>${esc(tx("peer.historyLoading", "正在加载往来对话…"))}</span></div>`;
      return;
    }
    if (d.historyErr && !d.historyMsgs.length) {
      slot.innerHTML = `<div class="pm-hist-state is-err" role="alert">
        <p>${esc(d.historyErr)}</p>
        <button type="button" class="btn small" id="peer-hist-retry">${esc(tx("common.retry", "重试"))}</button>
      </div>`;
      $("#peer-hist-retry", slot)?.addEventListener("click", () => loadPeerHistory(d.historyPeerId));
      return;
    }
    if (!d.historyMsgs.length) {
      slot.innerHTML = `<div class="pm-hist-empty">
        <h3>${esc(tx("peer.historyEmptyTitle", "还没有双人往来记录"))}</h3>
        <p>${esc(tx("peer.historyEmptyDesc", "与「{name}」互相发送的消息都会沉淀在这里，方便随时回顾与截屏分享。", { name: peerName }))}</p>
        ${!isRevoked ? `<button type="button" class="btn primary small pm-hist-compose-btn" id="peer-hist-empty-compose">${esc(tx("peer.composeMenu", "发消息"))}</button>` : ""}
      </div>`;
      $("#peer-hist-empty-compose", slot)?.addEventListener("click", () => composeToPeer(d.historyPeerId, peerName));
      return;
    }

    // API returns newest-first; render chronologically oldest -> newest for natural chat reading.
    const chrono = [...d.historyMsgs].sort((a, b) => (+new Date(a.created_at || 0) || 0) - (+new Date(b.created_at || 0) || 0));
    const peerAvHTML = peerAvatarImgHTML(p || d.historyPeerId, peerName);
    let lastDay = "";
    let lastDir = "";
    let lastTs = 0;
    const parts = [];
    if (d.historyHasMore) {
      parts.push(`<div class="pm-chat-more">
        <button type="button" class="pm-chat-more-btn" id="peer-hist-load-more" ${d.historyLoadingMore ? "disabled" : ""}>${esc(d.historyLoadingMore ? tx("peer.historyLoadingOlder", "正在加载更早记录…") : tx("peer.historyLoadOlder", "加载更早往来"))}</button>
      </div>`);
    }
    for (let i = 0; i < chrono.length; i++) {
      const m = chrono[i];
      const msgId = String(m.msg_id || `m_${i}`);
      const ts = +new Date(m.created_at || 0);
      const validTs = Number.isFinite(ts) && ts > 0;
      const dk = validTs ? localDayKey(ts) : "";
      const timeShort = validTs ? hhmm(ts) : "";
      const timeFull = validTs ? fullTime(ts) : "";
      let brokeGroup = false;
      if (dk && dk !== lastDay) {
        lastDay = dk;
        brokeGroup = true;
        parts.push(`<div class="pm-chat-day"><span>${esc(daySepLabel(ts))}</span></div>`);
      } else if (validTs && lastTs > 0 && (ts - lastTs) >= PEER_CHAT_GROUP_GAP_MS && timeShort) {
        brokeGroup = true;
        parts.push(`<div class="pm-chat-time-sep"><time datetime="${esc(m.created_at || "")}" title="${esc(timeFull)}">${esc(timeShort)}</time></div>`);
      }
      const isOut = m.direction === "out";
      const dir = isOut ? "out" : "in";
      const isGroupStart = brokeGroup || lastDir !== dir;
      lastDir = dir;
      if (validTs) lastTs = ts;

      const rawTitle = String(m.title || m.subject || "").trim();
      const rawBody = String(m.body || "").trim();
      const fullText = rawBody || rawTitle || "";
      const showSubj = shouldShowPeerSubject(rawTitle, rawBody);
      const isLong = isPeerChatBodyLong(fullText);
      const expanded = d.historyExpandedIds.has(msgId);
      const bodyHtml = renderPeerChatBodyHTML(fullText);
      const kindLbl = m.kind ? peerEventKindBadge(m.kind) : "";
      const kindKey = peerChatKindKey(m.kind);
      const stInfo = peerDeliveryStatusInfo(m);
      const isAnchor = !!(d.historyAnchorMsgId && d.historyAnchorMsgId === msgId);
      const copied = d.historyCopiedId === msgId;
      const copyLbl = copied ? tx("peer.historyCopied", "已复制") : tx("peer.historyCopy", "复制");

      parts.push(`<article class="pm-chat-row ${isOut ? "is-out" : "is-in"}${isGroupStart ? " is-group-start" : " is-cont"}${isAnchor ? " is-anchor" : ""}" data-pm-msg-id="${esc(msgId)}">
        ${!isOut ? (isGroupStart
          ? `<div class="pm-chat-av" aria-hidden="true">${peerAvHTML}</div>`
          : `<div class="pm-chat-av is-spacer" aria-hidden="true"></div>`) : ""}
        <div class="pm-chat-col">
          <div class="pm-chat-bubble">
            ${(showSubj || kindLbl) ? `<div class="pm-chat-head${showSubj ? "" : " is-kind-only"}">
              ${kindLbl ? `<span class="pm-chat-kind${kindKey ? ` is-${esc(kindKey)}` : ""}">${esc(kindLbl)}</span>` : ""}
              ${showSubj ? `<div class="pm-chat-subj">${esc(rawTitle)}</div>` : ""}
            </div>` : ""}
            <div class="pm-chat-body${isLong && !expanded ? " is-collapsed" : ""}">${bodyHtml}</div>
            ${(isLong || stInfo || timeShort) ? `<div class="pm-chat-foot${isLong ? " has-expand" : ""}">
              ${isLong ? `<button type="button" class="pm-chat-expand" data-pm-hist-expand="${esc(msgId)}" aria-expanded="${expanded ? "true" : "false"}"><span>${esc(expanded ? tx("peer.historyCollapse", "收起") : tx("peer.historyExpand", "展开全文"))}</span><svg class="pm-chat-expand-ico" viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4.2 6.2 8 10l3.8-3.8"/></svg></button>` : ""}
              ${(stInfo || timeShort) ? `<div class="pm-chat-stamp tnum">
                ${stInfo ? `<span class="pm-chat-status ${stInfo.cls}">${esc(stInfo.label)}</span>` : ""}
                ${stInfo && timeShort ? `<span class="pm-chat-dot" aria-hidden="true">·</span>` : ""}
                ${timeShort ? `<time datetime="${esc(m.created_at || "")}" title="${esc(timeFull)}">${esc(timeShort)}</time>` : ""}
              </div>` : ""}
            </div>` : ""}
          </div>
        </div>
        <button type="button" class="pm-chat-copy${copied ? " is-copied" : ""}" data-pm-hist-copy="${esc(msgId)}" aria-label="${esc(copyLbl)}" title="${esc(tx("peer.historyCopy", "复制消息"))}">
          ${copied
            ? `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M3.5 8.5 6.5 11.5 12.5 4.8"/></svg>`
            : `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><rect x="5.5" y="5.5" width="7.5" height="7.5" rx="1.5"/><path d="M10.5 5.5V4a1.5 1.5 0 0 0-1.5-1.5H4A1.5 1.5 0 0 0 2.5 4v5A1.5 1.5 0 0 0 4 10.5h1.5"/></svg>`}
          <span class="pm-chat-copy-lbl">${esc(copyLbl)}</span>
        </button>
      </article>`);
    }
    slot.innerHTML = `<div class="pm-chat-list">${parts.join("")}</div>`;

    $("#peer-hist-load-more", slot)?.addEventListener("click", () => {
      if (!d.historyLoadingMore && d.historyNextBefore) {
        loadPeerHistory(d.historyPeerId, { before: d.historyNextBefore });
      }
    });
    slot.querySelectorAll("[data-pm-hist-expand]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const mid = btn.dataset.pmHistExpand;
        if (!mid) return;
        const wasFocused = typeof document !== "undefined" && document.activeElement === btn;
        if (d.historyExpandedIds.has(mid)) d.historyExpandedIds.delete(mid);
        else d.historyExpandedIds.add(mid);
        renderPeerHistory({ scrollMode: "preserve" });
        if (wasFocused) {
          slot.querySelector(`[data-pm-hist-expand="${CSS.escape(mid)}"]`)?.focus?.({ preventScroll: true });
        }
      });
    });
    slot.querySelectorAll("[data-pm-hist-copy]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const mid = btn.dataset.pmHistCopy;
        const msg = d.historyMsgs.find((x) => String(x.msg_id || "") === mid);
        if (!msg) return;
        const rawTitle = String(msg.title || msg.subject || "").trim();
        const rawBody = String(msg.body || "").trim();
        const copyPayload = rawTitle && rawBody && !rawBody.startsWith(rawTitle) ? `${rawTitle}\n${rawBody}` : (rawBody || rawTitle);
        const ok = await copyText(copyPayload);
        if (!ok) {
          toast(tx("common.copyFailed", "复制失败"), "attn");
          return;
        }
        d.historyCopiedId = mid;
        renderPeerHistory({ scrollMode: "preserve" });
        toast(tx("peer.historyCopied", "已复制"));
        setTimeout(() => {
          if (__S.intModalDraft === d && d.historyCopiedId === mid) {
            d.historyCopiedId = "";
            renderPeerHistory({ scrollMode: "preserve" });
          }
        }, 1600);
      });
    });

    if (bodyEl) {
      const mode = opts.scrollMode || "none";
      if (mode === "bottom") {
        const anchorEl = d.historyAnchorMsgId
          ? slot.querySelector(`[data-pm-msg-id="${CSS.escape(d.historyAnchorMsgId)}"]`)
          : null;
        if (anchorEl && typeof anchorEl.scrollIntoView === "function") {
          anchorEl.scrollIntoView({ block: "center" });
        } else {
          bodyEl.scrollTop = bodyEl.scrollHeight;
        }
      } else if (mode === "prepend") {
        const delta = Math.max(0, bodyEl.scrollHeight - prevScrollH);
        bodyEl.scrollTop = prevScrollTop + delta;
      } else if (mode === "preserve") {
        bodyEl.scrollTop = prevScrollTop;
      }
    }
  }

  async function loadPeerHistory(peerId, opts = {}) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || d.historyPeerId !== peerId) return;
    const isMore = !!opts.before;
    const seq = ++d.historySeq;
    if (isMore) {
      d.historyLoadingMore = true;
    } else {
      d.historyLoading = true;
      d.historyErr = "";
    }
    syncPeerHistoryHeader();
    renderPeerHistory({ scrollMode: "none" });
    try {
      const qs = new URLSearchParams({ limit: "40" });
      if (opts.before) qs.set("before", opts.before);
      if (!isMore && opts.entryId) qs.set("entry_id", opts.entryId);
      const res = await api(`/api/super/peers/${encodeURIComponent(peerId)}/messages?${qs.toString()}`);
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d || d.historySeq !== seq || d.historyPeerId !== peerId) return;
      if (res?.peer) d.historyPeer = res.peer;
      const incoming = Array.isArray(res?.messages) ? res.messages : [];
      if (isMore) {
        const seen = new Set(d.historyMsgs.map((x) => x.msg_id));
        for (const m of incoming) {
          if (!m?.msg_id || !seen.has(m.msg_id)) {
            d.historyMsgs.push(m);
            if (m?.msg_id) seen.add(m.msg_id);
          }
        }
      } else {
        d.historyMsgs = incoming;
      }
      d.historyTotal = Number(res?.total) || d.historyMsgs.length;
      d.historyHasMore = !!res?.has_more;
      d.historyNextBefore = String(res?.next_before || "");
      if (!isMore && res?.anchor_msg_id) d.historyAnchorMsgId = String(res.anchor_msg_id);
      d.historyLoading = false;
      d.historyLoadingMore = false;
      d.historyErr = "";
      syncPeerHistoryHeader();
      renderPeerHistory({ scrollMode: isMore ? "prepend" : "bottom" });
    } catch (err) {
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d || d.historySeq !== seq || d.historyPeerId !== peerId) return;
      d.historyLoading = false;
      d.historyLoadingMore = false;
      if (!isMore) d.historyErr = err?.message || tx("peer.historyLoadErr", "暂时无法加载往来记录");
      else toast(err?.message || tx("peer.historyLoadErr", "暂时无法加载往来记录"), "attn");
      syncPeerHistoryHeader();
      renderPeerHistory({ scrollMode: "none" });
    }
  }

  function enterPeerHistory(peerId, opts = {}) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !peerId) return;
    hidePeerPopovers({ instant: true });
    stopPeerCameraScan();
    if (peerPanelAnim) {
      try { peerPanelAnim.cancel(); } catch {}
      peerPanelAnim = null;
    }
    clearTimeout(d.renameBlurTimer); d.renameBlurTimer = 0; d.renamingPeerId = ""; d.renameDraft = "";
    clearTimeout(d.noteBlurTimer); d.noteBlurTimer = 0; d.noteEditingId = ""; d.noteDraft = ""; d.noteBusyId = "";
    const bodyEl = $("#int-modal-body");
    if (bodyEl && bodyEl.scrollTop) {
      markProgrammaticScroll();
      bodyEl.scrollTop = 0;
    }
    d.historyPeerId = peerId;
    d.historyPeer = (d.data?.peers || []).find((x) => x.id === peerId) || null;
    d.historyFallbackName = opts.fallbackName || extractPeerNameFromEventText(opts.fallbackText || "");
    d.historyMsgs = [];
    d.historyTotal = 0;
    d.historyHasMore = false;
    d.historyNextBefore = "";
    d.historyLoading = false;
    d.historyLoadingMore = false;
    d.historyErr = "";
    d.historyAnchorMsgId = "";
    d.historyCopiedId = "";
    d.historyExpandedIds = new Set();
    syncPeerModalTabs();
    syncPeerHistoryHeader();
    const histPanel = $("#peer-panel-history");
    if (histPanel && !prefersPeerReducedMotion() && typeof histPanel.animate === "function") {
      peerPanelAnim = histPanel.animate(
        [
          { opacity: 0, transform: "translate3d(6px, 0, 0)" },
          { opacity: 1, transform: "translate3d(0, 0, 0)" },
        ],
        { duration: 155, easing: "cubic-bezier(0.22, 1, 0.36, 1)" }
      );
      peerPanelAnim.onfinish = () => { peerPanelAnim = null; };
      peerPanelAnim.oncancel = () => { peerPanelAnim = null; };
    }
    loadPeerHistory(peerId, { entryId: opts.entryId || "" });
  }

  function exitPeerHistory() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !d.historyPeerId) return;
    if (peerPanelAnim) {
      try { peerPanelAnim.cancel(); } catch {}
      peerPanelAnim = null;
    }
    const bodyEl = $("#int-modal-body");
    if (bodyEl && bodyEl.scrollTop) {
      markProgrammaticScroll();
      bodyEl.scrollTop = 0;
    }
    d.historySeq++;
    d.historyPeerId = "";
    d.historyPeer = null;
    d.historyFallbackName = "";
    d.historyMsgs = [];
    d.historyTotal = 0;
    d.historyHasMore = false;
    d.historyNextBefore = "";
    d.historyLoading = false;
    d.historyLoadingMore = false;
    d.historyErr = "";
    d.historyAnchorMsgId = "";
    d.historyCopiedId = "";
    d.historyExpandedIds = new Set();
    d.tab = "friends";
    syncPeerHistoryHeader();
    syncPeerModalTabs();
    patchPeerHeaderAndList();
    schedulePeerTabInk({ animate: false, preferObserver: true });
    const friendsPanel = $("#peer-panel-friends");
    if (friendsPanel && !prefersPeerReducedMotion() && typeof friendsPanel.animate === "function") {
      peerPanelAnim = friendsPanel.animate(
        [
          { opacity: 0, transform: "translate3d(-6px, 0, 0)" },
          { opacity: 1, transform: "translate3d(0, 0, 0)" },
        ],
        { duration: 155, easing: "cubic-bezier(0.22, 1, 0.36, 1)" }
      );
      peerPanelAnim.onfinish = () => { peerPanelAnim = null; };
      peerPanelAnim.oncancel = () => { peerPanelAnim = null; };
    }
    try { $("#int-modal-title")?.focus?.({ preventScroll: true }); } catch {}
  }

  async function openPeerHistoryModal(peerId, opts = {}) {
    const pid = String(peerId || "").trim();
    if (!pid) return;
    return openPeerModal("friends", { ...opts, historyPeerId: pid });
  }

  async function openPeerModal(initialTab = "auto", opts = {}) {
    if (!intModal) return;
    resetIntModalChrome();
    stopPeerModalResources();
    let data = __S.peersPayload || __S.superPeersCache;
    if (!data || opts.refresh) {
      try {
        const fetched = await fetchSuperPeers({ force: !!opts.refresh, maxAgeMs: opts.refresh ? 0 : 5000 });
        if (fetched && !fetched._notModified) {
          data = fetched;
          __S.peersPayload = fetched;
        }
      } catch (err) { toast(err.message, "attn"); return; }
    } else if (!__S.peersPayload && data) {
      __S.peersPayload = data;
    }
    if (!data) {
      data = { hub_id: "", hub_name: tx("peer.myCollie", "我的 Collie"), enabled: true, addrs: [], peers: [], blocklist: [] };
    }
    const list = Array.isArray(data?.peers) ? data.peers : [];
    const hasPendingIn = list.some((x) => x.status === "pending_incoming");
    let tab;
    if (initialTab === "friends" || initialTab === "list") tab = "friends";
    else if (initialTab === "card") tab = "card";
    else if (initialTab === "add") tab = opts.sub === "gen" ? "card" : "add";
    else tab = (hasPendingIn || list.length > 0) ? "friends" : "card";

    const pasteRaw = String(opts.inviteRaw || "").trim();
    let pairName = "";
    if (pasteRaw) {
      const parsed = parsePeerInviteClient(pasteRaw, data?.hub_id);
      if (parsed?.ok && parsed.payload?.hub_name) pairName = parsed.payload.hub_name;
    }
    const wasOpen = !!intModal.open;
    if (wasOpen) {
      const bodyEl = $("#int-modal-body");
      if (bodyEl && bodyEl.scrollTop) {
        markProgrammaticScroll();
        bodyEl.scrollTop = 0;
      }
    }
    intModal.setAttribute("data-modal-kind", "peers");
    __S.intModalKind = "peers";
    const d = {
      kind: "peers",
      data,
      _dataSig: peerDataSig(data),
      _mounted: false,
      tab, // friends | card | add
      focusNameOnce: !!opts.focusName,
      genMode: peerModeInfo(data?.default_mode).id,
      defaultModeSaving: false,
      hubNameInput: data?.hub_name || "",
      editingHubName: false,
      savingHubName: false,
      // v0.3.25 one-line card bio (POST /api/super/peers/settings {bio}).
      hubBioInput: data?.hub_bio || "",
      editingHubBio: false,
      savingHubBio: false,
      bioBlurTimer: 0,
      invite: null,
      invitesByMode: {},
      inviteSeq: 0,
      inviteLoading: false,
      inviteErr: "",
      inviteErrCode: "",
      resetConfirm: false,
      pasteRaw,
      fromInviteLink: !!pasteRaw,
      pairName,
      pairMode: "advise",
      pairModeTouched: false,
      pairing: false,
      pairErr: "",
      scanning: false,
      scanNote: "",
      approveModes: {}, // peerId -> selected mode before clicking Approve
      pingState: {}, // peerId -> {busy, ok, msg}
      showAddrIds: {}, // peerId -> bool
      addrEditingId: "",
      addrDraft: "",
      addrBusyId: "",
      confirmRevokeId: "",
      busyPeerId: "",
      autoApproveBusyId: "",
      circleEditor: null, // null | { mode: "create"|"edit", id, name, topic, memberIds, filterQuery, err, errField, busy }
      confirmDeleteCircleId: "",
      busyCircleId: "",
      activeModeTarget: null, // { kind: "default" | "add" | "approve" | "peer", peerId?, triggerEl }
      activeActionPeerId: "",
      renamingPeerId: "",
      renameDraft: "",
      renameBusyId: "",
      renameBlurTimer: 0,
      noteEditingId: "",
      noteDraft: "",
      noteBusyId: "",
      noteBlurTimer: 0,
      pendingDraft: {}, // peerId -> { name, note }
      pendingNameEditingId: "",
      pendingNameDraft: "",
      pendingNameBlurTimer: 0,
      pendingNoteEditingId: "",
      pendingNoteDraft: "",
      pendingNoteBlurTimer: 0,
      historyPeerId: "",
      historyPeer: null,
      historyFallbackName: "",
      historyMsgs: [],
      historyTotal: 0,
      historyHasMore: false,
      historyNextBefore: "",
      historyLoading: false,
      historyLoadingMore: false,
      historyErr: "",
      historySeq: 0,
      historyAnchorMsgId: "",
      historyCopiedId: "",
      historyExpandedIds: new Set(),
    };
    __S.intModalDraft = d;
    if (!wasOpen && __S.view === "collie" && typeof parkOffscreenSuperRows === "function" && typeof viewScroller === "function") {
      parkOffscreenSuperRows(viewScroller("collie"), { keepDuringScroll: true });
    }
    renderPeerModal();
    if (!wasOpen) {
      intModal.showModal();
      if (__S.mobDrawerOpen && typeof syncMobileNavHistoryDepth === "function") syncMobileNavHistoryDepth();
    }
    if (opts.historyPeerId) {
      enterPeerHistory(opts.historyPeerId, opts);
    } else {
      schedulePeerTabInk({ animate: false, preferObserver: true });
    }
    if (!wasOpen && !d.focusNameOnce) {
      try { $("#int-modal-title")?.focus?.({ preventScroll: true }); } catch {}
    }
    if (tab === "card" && !opts.historyPeerId) {
      ensurePeerInvite(false);
    }
    // Refresh live peers data after first paint so background updates don't compete with dialog open.
    if (!wasOpen && typeof requestAnimationFrame === "function" && !document.hidden) {
      requestAnimationFrame(() => {
        if (intModal?.open && __S.intModalKind === "peers" && __S.intModalDraft === d) {
          refreshPeerModalData({ maxAgeMs: 5000 });
        }
      });
    } else {
      refreshPeerModalData({ maxAgeMs: 5000 });
    }
    if (d.focusNameOnce) {
      requestAnimationFrame(() => requestAnimationFrame(() => {
        if (intModal?.open && __S.intModalKind === "peers" && __S.intModalDraft === d) {
          $("#peer-name-display-btn")?.click();
        }
      }));
    }
  }

  function isPeerSecureContext() {
    if (typeof window !== "undefined" && typeof window.isSecureContext === "boolean") {
      return window.isSecureContext;
    }
    const proto = String(location?.protocol || "");
    const host = String(location?.hostname || "");
    return proto === "https:" || host === "localhost" || host === "127.0.0.1" || host === "[::1]" || host === "::1";
  }

  function isPeerMobileClient() {
    try {
      if (navigator?.userAgentData && navigator.userAgentData.mobile === true) return true;
    } catch {}
    const ua = String(navigator?.userAgent || "");
    if (/iPhone|iPad|iPod|Android|HarmonyOS|OpenHarmony|Mobile/i.test(ua)) return true;
    const touchPoints = Number(navigator?.maxTouchPoints || 0);
    if (/Macintosh/i.test(ua) && touchPoints > 1) return true;
    return false;
  }

  async function startPeerCameraScan() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers") return;
    stopPeerCameraScan();
    if (!isPeerSecureContext()) {
      if (isPeerMobileClient()) {
        d.scanNote = "";
        patchPeerScanPanel();
        $("#peer-scan-capture")?.click();
      }
      return;
    }
    if (!navigator.mediaDevices?.getUserMedia) {
      d.scanNote = tx("peer.scanNoCamApi", "当前设备或浏览器未提供摄像头访问接口，请改用「识别图片」或直接粘贴邀请码。");
      patchPeerScanPanel();
      return;
    }
    if (typeof window.BarcodeDetector !== "function") {
      d.scanNote = tx("peer.scanNoDetector", "当前浏览器暂不支持原生二维码实时解码（BarcodeDetector）；请用系统相机扫描名片二维码后粘贴邀请码，或更换 Chrome/Edge。");
      patchPeerScanPanel();
      return;
    }
    let detector;
    try {
      const fmts = typeof window.BarcodeDetector.getSupportedFormats === "function"
        ? await window.BarcodeDetector.getSupportedFormats()
        : ["qr_code"];
      if (Array.isArray(fmts) && fmts.length && !fmts.includes("qr_code")) {
        d.scanNote = tx("peer.scanNoQrFormat", "当前系统不支持 qr_code 原生解码，请直接粘贴狗友发来的邀请码。");
        patchPeerScanPanel();
        return;
      }
      detector = new window.BarcodeDetector({ formats: ["qr_code"] });
    } catch {
      d.scanNote = tx("peer.scanInitErr", "原生扫码引擎初始化失败，请上传二维码图片或直接粘贴邀请码。");
      patchPeerScanPanel();
      return;
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        video: { facingMode: { ideal: "environment" } },
        audio: false,
      });
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) {
        stream.getTracks().forEach((tr) => tr.stop());
        return;
      }
      peerScanStream = stream;
      d.scanning = true;
      d.scanNote = "";
      patchPeerScanPanel();
      const video = $("#peer-scan-video");
      if (!video) { stopPeerCameraScan(); return; }
      video.srcObject = stream;
      await video.play().catch(() => {});
      let lastTick = 0;
      const loop = async (ts) => {
        if (!peerScanStream || !intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
        if (ts - lastTick >= 180 && video.readyState >= 2) {
          lastTick = ts;
          try {
            const codes = await detector.detect(video);
            for (const c of codes || []) {
              const val = String(c?.rawValue || "").trim();
              const extracted = extractPeerInviteCode(val);
              if (isCanonicalPeerInvite(extracted)) {
                stopPeerCameraScan();
                d.pasteRaw = extracted;
                d.fromInviteLink = true;
                d.scanNote = "";
                const parsed = parsePeerInviteClient(extracted, d.data?.hub_id);
                if (parsed?.ok && !d.pairName.trim() && parsed.payload?.hub_name) {
                  d.pairName = parsed.payload.hub_name;
                }
                patchPeerScanPanel();
                toast(tx("peer.scanSuccessToast", "已扫码识别狗友名片"));
                return;
              }
            }
          } catch {}
        }
        peerScanRAF = requestAnimationFrame(loop);
      };
      peerScanRAF = requestAnimationFrame(loop);
    } catch (err) {
      stopPeerCameraScan();
      const name = err?.name || "";
      if (name === "NotAllowedError" || name === "PermissionDeniedError") {
        d.scanNote = tx("peer.scanPermDenied", "未授予摄像头权限，可上传二维码截图或直接粘贴邀请码。");
      } else if (name === "NotFoundError" || name === "DevicesNotFoundError") {
        d.scanNote = tx("peer.scanNoCam", "未检测到可用摄像头，请直接粘贴狗友的邀请链接或识别图片。");
      } else {
        d.scanNote = tx("peer.scanOpenErr", "无法打开摄像头（{reason}），请识别图片或粘贴邀请码。", { reason: err?.message || name || tx("peer.scanDeviceLimited", "设备受限") });
      }
      patchPeerScanPanel();
    }
  }

  async function decodePeerQRImage(file) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !file) return;
    if (typeof window.BarcodeDetector !== "function") {
      d.scanNote = tx("peer.imgNoDetector", "当前浏览器不支持本地二维码图像识别（BarcodeDetector），请直接复制并粘贴邀请链接或邀请码。");
      patchPeerScanPanel();
      $("#peer-paste-input")?.focus();
      return;
    }
    try {
      const detector = new window.BarcodeDetector({ formats: ["qr_code"] });
      const bmp = typeof createImageBitmap === "function" ? await createImageBitmap(file) : null;
      if (!bmp) throw new Error(tx("peer.imgNoBitmap", "浏览器不支持读取图片位图"));
      try {
        const codes = await detector.detect(bmp);
        const hit = (codes || [])
          .map((c) => extractPeerInviteCode(String(c?.rawValue || "").trim()))
          .find((v) => isCanonicalPeerInvite(v));
        if (!hit) {
          d.scanNote = tx("peer.imgNoQr", "未在图片中识别到有效的 Collie 名片二维码，请确认图片清晰或直接粘贴分享链接。");
          patchPeerScanPanel();
          return;
        }
        d.pasteRaw = hit;
        d.fromInviteLink = true;
        d.scanNote = "";
        const parsed = parsePeerInviteClient(hit, d.data?.hub_id);
        if (parsed?.ok && !d.pairName.trim() && parsed.payload?.hub_name) {
          d.pairName = parsed.payload.hub_name;
        }
        patchPeerScanPanel();
        toast(tx("peer.imgSuccessToast", "已从图片识别狗友名片"));
      } finally {
        bmp.close?.();
      }
    } catch (err) {
      d.scanNote = tx("peer.imgErr", "图片识别失败（{reason}），请直接粘贴邀请码。", { reason: err?.message || tx("peer.imgUnsupported", "不支持该格式") });
      patchPeerScanPanel();
    }
  }

