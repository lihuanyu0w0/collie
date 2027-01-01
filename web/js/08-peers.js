  // ─── Custom Collie Minimal Popover Menus (Viewport-Aware + Full-Width Trigger Sync) ───
  const supportsPeerNativeAnchor = () => supportsNativeAnchorPositioning({ anchorSize: true });

  const supportsFocusGroup = () =>
    typeof HTMLElement !== "undefined" && "focusGroup" in HTMLElement.prototype;

  function positionPeerPopoverFallback(pop, triggerEl, matchWidth, alignStart) {
    anchorPopover(pop, triggerEl, {
      align: (matchWidth || alignStart) ? "start" : "end",
      gap: 5,
      margin: 10,
      fallbackVW: 1280,
      fallbackVH: 860,
      matchTriggerWidth: !!matchWidth,
      clearWidthProps: !matchWidth,
      measureRect: true,
      estWidth: pop?.classList?.contains?.("is-narrow") ? 180 : 272,
      estHeight: 180,
      clampTop: true,
    });
  }

  function clearPeerPopoverInlinePos(pop) {
    clearPopoverAnchorStyles(pop, ["left", "top", "width", "min-width", "max-width"]);
  }

  function isPeerTriggerFullWidth(triggerEl) {
    if (!triggerEl) return false;
    const parent = triggerEl.parentElement;
    const tw = triggerEl.offsetWidth || triggerEl.getBoundingClientRect?.().width || 0;
    const pw = parent ? (parent.clientWidth || parent.getBoundingClientRect?.().width || 0) : 0;
    if (tw >= 230 && pw > 0 && tw >= pw - 28) return true;
    if ((window.innerWidth || 1280) <= 600 && !triggerEl.classList?.contains("is-quiet") && tw >= 220) return true;
    return false;
  }

  function openPeerPopover(pop, triggerEl, { fromPointer = false } = {}) {
    if (!pop || !triggerEl) return;
    // Clear any prior instant-hide flag and hand positioning back to the normal path.
    pop.classList?.remove("is-instant-hide");
    releasePopoverClosePin(pop);
    // Close any other open peer popover first.
    for (const id of ["#peer-mode-popover", "#peer-action-popover"]) {
      const other = $(id);
      if (other && other !== pop && isPeerPopOpen(other)) {
        try { other.hidePopover(); } catch {}
      }
    }
    clearPeerPopAnchor();

    const isNarrow = pop.classList.contains("is-narrow");
    const matchWidth = !isNarrow && isPeerTriggerFullWidth(triggerEl);
    let alignStart = false;
    if (!matchWidth && !isNarrow && intModal) {
      const tr = triggerEl.getBoundingClientRect();
      const mr = intModal.getBoundingClientRect();
      if (mr.width > 0 && (tr.left + tr.width / 2) < (mr.left + mr.width / 2)) {
        alignStart = true;
      }
    }
    pop.classList.toggle("is-match-width", matchWidth);
    pop.classList.toggle("is-align-start", alignStart);

    try { triggerEl.style.setProperty("anchor-name", "--pm-anchor"); } catch {}
    triggerEl.setAttribute("aria-expanded", "true");
    peerPopAnchorEl = triggerEl;
    peerPopOpenMeta = { pop, trigger: triggerEl, fromPointer };

    try { pop.showPopover({ source: triggerEl }); }
    catch { try { pop.showPopover(); } catch {} }

    if (supportsPeerNativeAnchor()) {
      clearPeerPopoverInlinePos(pop);
    } else {
      positionPeerPopoverFallback(pop, triggerEl, matchWidth, alignStart);
    }

    const captureOpenRect = () => {
      if (!isPeerPopOpen(pop)) return;
      try {
        const r = pop.getBoundingClientRect();
        if (r && r.width > 0 && r.height > 0 && (r.left > 1 || r.top > 1)) {
          pop._lastOpenRect = { left: r.left, top: r.top, width: r.width, height: r.height };
        }
      } catch {}
    };
    captureOpenRect();
    requestAnimationFrame(captureOpenRect);

    if (!fromPointer) {
      const first = pop.querySelector(".pm-pop-item.is-selected, button:not(:disabled)");
      first?.focus({ preventScroll: true });
    }
  }

  function reanchorOpenPeerPopovers(slot) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal?.open || !slot) return;
    const actionPop = $("#peer-action-popover");
    const modePop = $("#peer-mode-popover");
    const reanchorOne = (pop, findTrigger, onReanchored) => {
      if (!pop || !isPeerPopOpen(pop)) return;
      if (peerPopOpenMeta.pop === pop && peerPopAnchorEl?.isConnected) return;
      const nextTrigger = findTrigger();
      if (!nextTrigger || !nextTrigger.isConnected) {
        hidePeerPopovers({ instant: true });
        return;
      }
      clearPeerPopAnchor();
      try { nextTrigger.style.setProperty("anchor-name", "--pm-anchor"); } catch {}
      nextTrigger.setAttribute("aria-expanded", "true");
      peerPopAnchorEl = nextTrigger;
      peerPopOpenMeta = { pop, trigger: nextTrigger, fromPointer: peerPopOpenMeta.fromPointer };
      if (typeof onReanchored === "function") onReanchored(nextTrigger);
      if (supportsPeerNativeAnchor()) {
        clearPeerPopoverInlinePos(pop);
      } else {
        const isNarrow = pop.classList?.contains?.("is-narrow");
        const matchWidth = !isNarrow && pop.classList?.contains?.("is-match-width");
        const alignStart = !matchWidth && !isNarrow && pop.classList?.contains?.("is-align-start");
        positionPeerPopoverFallback(pop, nextTrigger, matchWidth, alignStart);
      }
      try {
        const r = pop.getBoundingClientRect();
        if (r && r.width > 0 && r.height > 0 && (r.left > 1 || r.top > 1)) {
          pop._lastOpenRect = { left: r.left, top: r.top, width: r.width, height: r.height };
        }
      } catch {}
    };

    if (isPeerPopOpen(actionPop)) {
      const pid = d.activeActionPeerId;
      reanchorOne(actionPop, () => {
        if (!pid) return null;
        return [...slot.querySelectorAll("[data-peer-more]")].find((b) => b.dataset.peerMore === pid) || null;
      });
    } else if (isPeerPopOpen(modePop)) {
      const tgt = d.activeModeTarget;
      if (!tgt || (tgt.kind !== "peer" && tgt.kind !== "approve")) return;
      reanchorOne(
        modePop,
        () => [...slot.querySelectorAll("[data-peer-mode-target]")].find(
          (b) => b.dataset.peerModeTarget === tgt.kind && b.dataset.peerId === tgt.peerId
        ) || null,
        (nextTrigger) => { tgt.triggerEl = nextTrigger; }
      );
    }
  }

  let peerPopGlobalBound = false;
  function bindPeerPopoverGlobals() {
    if (peerPopGlobalBound) return;
    peerPopGlobalBound = true;
    for (const id of ["#peer-mode-popover", "#peer-action-popover"]) {
      const pop = $(id);
      if (!pop) continue;
      pop.addEventListener("beforetoggle", (ev) => {
        if (ev.newState === "closed" && !pop._skipClosePin) {
          pinPopoverForClose(pop);
        }
      });
      pop.addEventListener("toggle", (ev) => {
        if (ev.newState !== "closed") return;
        if (!pop._skipClosePin) pinPopoverForClose(pop);
        const meta = peerPopOpenMeta;
        if (meta.pop !== pop) return;
        const trig = meta.trigger;
        const fromPointer = meta.fromPointer;
        clearPeerPopAnchor();
        peerPopOpenMeta = { pop: null, trigger: null, fromPointer: false };
        if (trig && trig.isConnected && intModal?.open && __S.intModalKind === "peers") {
          const focusInside = pop.contains(document.activeElement);
          if (focusInside || !fromPointer) {
            try { trig.focus(fromPointer ? { preventScroll: true, focusVisible: false } : { preventScroll: true }); }
            catch { try { trig.focus(); } catch {} }
          }
        }
      });
      pop.addEventListener("keydown", (ev) => {
        if (ev.key === "Escape") {
          ev.preventDefault();
          ev.stopPropagation();
          const trig = peerPopOpenMeta.trigger;
          try { pop.hidePopover(); } catch {}
          if (trig?.isConnected) {
            try { trig.focus({ preventScroll: true }); } catch {}
          }
          return;
        }
        if (ev.key === "Tab") {
          try { pop.hidePopover(); } catch {}
          return;
        }
        if (!supportsFocusGroup() && ["ArrowDown", "ArrowUp", "Home", "End"].includes(ev.key)) {
          const items = [...pop.querySelectorAll(".pm-pop-list > button:not(:disabled)")];
          if (!items.length) return;
          const cur = items.indexOf(document.activeElement);
          const next = ev.key === "Home" ? 0
            : ev.key === "End" ? items.length - 1
            : cur < 0 ? 0
            : (cur + (ev.key === "ArrowUp" ? -1 : 1) + items.length) % items.length;
          ev.preventDefault();
          ev.stopImmediatePropagation();
          items[next]?.focus({ preventScroll: true });
        }
      });
    }
  }

  function populatePeerModePopover(tgt) {
    const d = __S.intModalDraft;
    const pop = $("#peer-mode-popover");
    if (!d || !pop || !tgt) return;
    let cur = d.genMode || "advise";
    if (tgt.kind === "add") cur = d.pairMode || "advise";
    else if (tgt.kind === "approve") {
      const p = (d.data?.peers || []).find((x) => x.id === tgt.peerId);
      cur = d.approveModes[tgt.peerId] || p?.mode || "advise";
    } else if (tgt.kind === "peer") {
      const p = (d.data?.peers || []).find((x) => x.id === tgt.peerId);
      cur = p?.mode || "advise";
    }
    const roleMenu = supportsFocusGroup() ? "" : ' role="menu"';
    const roleItem = supportsFocusGroup() ? "" : ' role="menuitemradio"';
    pop.innerHTML = `<div class="pm-pop-list" focusgroup="menu nomemory"${roleMenu}>${getPeerModes().map((m) => `
      <button type="button" class="pm-pop-item${m.id === cur ? " is-selected" : ""}"${roleItem} aria-checked="${m.id === cur}" data-pm-pick-mode="${m.id}">
        <div class="pm-pop-item-body">
          <div class="pm-pop-item-title">
            <span>${esc(m.label)}</span>
            ${m.rec ? `<span class="pm-pop-rec">${esc(m.rec)}</span>` : ""}
          </div>
          <div class="pm-pop-item-desc">${esc(m.desc)}</div>
        </div>
        <svg class="pm-pop-check" viewBox="0 0 24 24" aria-hidden="true"><path d="M5 13l4 4L19 7"/></svg>
      </button>`).join("")}</div>`;

    pop.querySelectorAll("[data-pm-pick-mode]").forEach((item) => {
      item.addEventListener("click", async () => {
        const next = item.dataset.pmPickMode;
        const fromPointer = item._ptr || false;
        peerPopOpenMeta.fromPointer = fromPointer;
        try { pop.hidePopover(); } catch {}
        if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;

        if (tgt.kind === "default") {
          if (d.genMode === next || d.defaultModeSaving) return;
          const prevMode = d.genMode || "advise";
          d.defaultModeSaving = true;
          // Optimistic echo so the label and popover selection move at once.
          d.genMode = next;
          patchPeerQRCard();
          try {
            const res = await api("/api/super/peers/settings", { method: "POST", body: { default_mode: next } });
            cachedPeerInvite = null;
            const savedMode = peerModeInfo(res?.default_mode || next).id;
            d.genMode = savedMode;
            if (d.data) d.data.default_mode = savedMode;
            const pr = await fetchSuperPeers({ force: true }).catch(() => null);
            if (pr && intModal?.open && __S.intModalKind === "peers" && __S.intModalDraft === d) {
              __S.peersPayload = pr;
              d.data = pr;
              d.genMode = peerModeInfo(pr?.default_mode || savedMode).id;
            }
            d._dataSig = peerDataSig(d.data);
            const cardOk = await ensurePeerInvite(false);
            if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
            if (!cardOk) {
              toast(tx("peer.defaultModeCardRefreshFailed", "默认模式已保存，但名片刷新失败，请点名片上的重试"), "attn");
            } else {
              toast(tx("peer.defaultModeSaved", "默认接待方式已设为「{mode}」", { mode: peerModeInfo(d.genMode).short }));
            }
          } catch (err) {
            if (__S.intModalDraft === d) {
              d.genMode = prevMode;
              if (d.data) d.data.default_mode = prevMode;
              d._dataSig = peerDataSig(d.data);
              patchPeerQRCard();
            }
            toast(err?.message || tx("peer.defaultModeSaveFailed", "默认接待方式保存失败，请稍后重试"), "attn");
          } finally {
            d.defaultModeSaving = false;
          }
        } else if (tgt.kind === "add") {
          d.pairMode = next;
          d.pairModeTouched = true;
          patchPeerScanPanel();
        } else if (tgt.kind === "approve") {
          d.approveModes[tgt.peerId] = next;
          patchPeerHeaderAndList();
        } else if (tgt.kind === "peer") {
          const p = (d.data?.peers || []).find((x) => x.id === tgt.peerId);
          if (!p || p.mode === next) return;
          d.busyPeerId = p.id;
          patchPeerHeaderAndList();
          try {
            await api(`/api/super/peers/${encodeURIComponent(p.id)}`, { method: "PATCH", body: { mode: next } });
            const pr = await fetchSuperPeers({ force: true });
            __S.peersPayload = pr;
            if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
            d.data = pr;
            d._dataSig = peerDataSig(pr);
            d.busyPeerId = "";
            patchPeerHeaderAndList();
            toast(tx("peer.peerModeSaved", "已调整「{name}」为{mode}", { name: p.name, mode: peerModeInfo(next).short }));
            if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
          } catch (err) {
            if (__S.intModalDraft === d) {
              d.busyPeerId = "";
              patchPeerHeaderAndList();
            }
            toast(err.message, "attn");
          }
        }
      });
      item.addEventListener("pointerdown", () => { item._ptr = true; });
    });
  }

  async function togglePeerPause(pid, pause) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    const nextStatus = pause ? "paused" : "active";
    d.busyPeerId = pid;
    patchPeerHeaderAndList();
    try {
      await api(`/api/super/peers/${encodeURIComponent(pid)}`, { method: "PATCH", body: { status: nextStatus } });
      const pr = await fetchSuperPeers({ force: true });
      __S.peersPayload = pr;
      if (__S.intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      d.busyPeerId = "";
      patchPeerHeaderAndList();
      toast(nextStatus === "paused" ? tx("peer.pausedPeerToast", "已暂停接收该狗友来信") : tx("peer.resumedPeerToast", "已恢复接收该狗友来信"));
      if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
    } catch (err) {
      if (__S.intModalDraft === d) { d.busyPeerId = ""; patchPeerHeaderAndList(); }
      toast(err.message, "attn");
    }
  }

  async function togglePeerAutoApprove(pid, next) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    if (d.autoApproveBusyId === pid || d.busyPeerId === pid) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p || p.auto_approve_by_env === true || p.status === "revoked_by_peer" || p.status === "auth_failed" || p.status === "pending_incoming" || p.status === "pending_outgoing") return;
    const prevVal = p.auto_approve_send === true;
    const nextVal = !!next;
    if (prevVal === nextVal) return;
    d.autoApproveBusyId = pid;
    p.auto_approve_send = nextVal;
    patchPeerHeaderAndList();
    if (d.activeActionPeerId === pid && isPeerPopOpen($("#peer-action-popover"))) populatePeerActionPopover(pid);
    try {
      const res = await api(`/api/super/peers/${encodeURIComponent(pid)}`, {
        method: "PATCH",
        headers: { "X-Collie-UI-Action": "peer-auto-approve" },
        body: { auto_approve_send: nextVal },
      });
      const pr = await fetchSuperPeers({ force: true });
      __S.peersPayload = pr;
      if (__S.intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      d.autoApproveBusyId = "";
      patchPeerHeaderAndList();
      if (d.activeActionPeerId === pid && isPeerPopOpen($("#peer-action-popover"))) populatePeerActionPopover(pid);
      const name = res?.peer?.name || p.name || pid;
      toast(nextVal
        ? tx("peer.autoApproveOnToast", "已开启「{name}」发信免确认，发出后仍会留回执", { name })
        : tx("peer.autoApproveOffToast", "已关闭「{name}」发信免确认，发信恢复审批确认", { name }));
      if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
    } catch (err) {
      if (__S.intModalDraft === d) {
        const cur = (d.data?.peers || []).find((x) => x.id === pid);
        if (cur) cur.auto_approve_send = prevVal;
        d.autoApproveBusyId = "";
        patchPeerHeaderAndList();
        if (d.activeActionPeerId === pid && isPeerPopOpen($("#peer-action-popover"))) populatePeerActionPopover(pid);
      }
      toast(err.message, "attn");
    }
  }

  async function pingPeerById(pid) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    if (d.pingState[pid]?.busy) return;
    d.pingState[pid] = { busy: true, ok: false, msg: tx("peer.pingBusy", "探测中…") };
    patchPeerHeaderAndList();
    try {
      const res = await api(`/api/super/peers/${encodeURIComponent(pid)}/ping`, { method: "POST" });
      const latTxt = Number(res.latency_ms) > 0 ? `${res.latency_ms}ms` : "<1ms";
      const okMsg = res.link_mode === "pull_server"
        ? (Number(res.outbox_pending) > 0
            ? tx("peer.pingOnlinePending", "在线 · 暂存 {n} 条", { n: Number(res.outbox_pending) })
            : tx("peer.pingOnline", "在线"))
        : tx("peer.pingOk", "已连通 · {lat}{paused}", { lat: latTxt, paused: res.paused ? tx("peer.pingRemotePaused", "（对方暂停）") : "" });
      d.pingState[pid] = res.ok
        ? { busy: false, ok: true, msg: okMsg }
        : { busy: false, ok: false, msg: res.error || tx("peer.pingFailed", "连接失败") };
      if (res.ok || res.link_mode === "pull_server" || res.degraded || res.status === "revoked_by_peer" || res.status === "auth_failed") {
        const pr = await fetchSuperPeers({ force: true }).catch(() => null);
        if (pr && __S.intModalDraft === d) { __S.peersPayload = pr; d.data = pr; d._dataSig = peerDataSig(pr); }
        if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
      }
      if (__S.intModalDraft === d) patchPeerHeaderAndList();
    } catch (err) {
      if (__S.intModalDraft === d) {
        d.pingState[pid] = { busy: false, ok: false, msg: err.message };
        patchPeerHeaderAndList();
      }
    }
  }

  function startPeerAddrEdit(pid) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal?.open) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p || p.status === "revoked_by_peer" || p.link_mode === "pull_server") return;
    d.showAddrIds[pid] = true;
    d.addrEditingId = pid;
    d.addrDraft = Array.isArray(p.addrs) ? p.addrs.join(", ") : String(p.primary_addr || "");
    d.addrBusyId = "";
    patchPeerHeaderAndList();
    const inp = $("#peer-list-slot")?.querySelector?.(`[data-peer-addr-input="${pid}"]`);
    if (inp) {
      inp.focus?.();
      if (typeof inp.select === "function") inp.select();
    }
  }

  async function commitPeerAddrEdit(pid, save) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    if (d.addrEditingId !== pid || d.addrBusyId === pid) return;
    if (!save) {
      d.addrEditingId = "";
      d.addrDraft = "";
      patchPeerHeaderAndList();
      return;
    }
    const slot = $("#peer-list-slot");
    const inp = slot?.querySelector?.(`[data-peer-addr-input="${pid}"]`);
    const raw = String(inp?.value != null ? inp.value : (d.addrDraft || "")).trim();
    const addrs = raw.split(/[\s,，;；]+/).map((s) => s.trim()).filter(Boolean);
    if (!addrs.length) {
      toast(tx("peer.editAddrEmptyToast", "请至少填写一个有效地址"), "attn");
      inp?.focus?.();
      return;
    }
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    d.addrBusyId = pid;
    d.addrDraft = raw;
    if (inp) inp.disabled = true;
    try {
      const res = await api(`/api/super/peers/${encodeURIComponent(pid)}`, {
        method: "PATCH",
        body: { addrs },
      });
      const pr = await fetchSuperPeers({ force: true });
      __S.peersPayload = pr;
      if (__S.intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      d.addrEditingId = "";
      d.addrDraft = "";
      d.addrBusyId = "";
      patchPeerHeaderAndList();
      toast(tx("peer.editAddrSavedToast", "已更新「{name}」的连接地址", { name: res?.peer?.name || p?.name || pid }));
      if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
    } catch (err) {
      if (__S.intModalDraft === d) {
        d.addrBusyId = "";
        patchPeerHeaderAndList();
      }
      toast(err.message, "attn");
    }
  }

  async function cleanupDuplicateRevokedPeer(oldPeerId, targetPeerId) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    if (d.busyPeerId) return;
    const peers = Array.isArray(d.data?.peers) ? d.data.peers : [];
    const oldPeer = peers.find((x) => x.id === oldPeerId);
    const targetPeer = peers.find((x) => x.id === targetPeerId);
    if (!oldPeer || oldPeer.status !== "revoked_by_peer" || !targetPeer || targetPeer.status !== "active") return;
    const oldNote = String(oldPeer.note || "").trim();
    const targetNote = String(targetPeer.note || "").trim();
    const shouldInherit = !!(oldNote && !targetNote);
    d.busyPeerId = oldPeerId;
    patchPeerHeaderAndList();
    try {
      if (shouldInherit) {
        await api(`/api/super/peers/${encodeURIComponent(targetPeer.id)}`, {
          method: "PATCH",
          body: { note: oldNote },
        });
      }
      await api(`/api/super/peers/${encodeURIComponent(oldPeer.id)}`, { method: "DELETE" });
      const pr = await fetchSuperPeers({ force: true });
      __S.peersPayload = pr;
      if (__S.intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      d.busyPeerId = "";
      if (d.confirmRevokeId === oldPeerId) d.confirmRevokeId = "";
      patchPeerHeaderAndList();
      const displayName = targetPeer.name || oldPeer.name || oldPeerId;
      toast(shouldInherit
        ? tx("peer.dupCleanedInheritToast", "已清理旧记录，并将备注继承到「{name}」", { name: displayName })
        : tx("peer.dupCleanedToast", "已清理「{name}」的失效旧记录", { name: displayName }));
      if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
    } catch (err) {
      if (__S.intModalDraft === d) {
        d.busyPeerId = "";
        patchPeerHeaderAndList();
      }
      toast(err.message, "attn");
    }
  }

  function populatePeerActionPopover(peerId) {
    const d = __S.intModalDraft;
    const pop = $("#peer-action-popover");
    const p = (d?.data?.peers || []).find((x) => x.id === peerId);
    if (!d || !pop || !p) return;
    const showAddr = !!d.showAddrIds[p.id];
    const pingBusy = !!d.pingState[p.id]?.busy;
    const isPaused = p.status === "paused";
    const isRevoked = p.status === "revoked_by_peer";
    const isAuthFailed = p.status === "auth_failed";
    const isPending = p.status === "pending_incoming" || p.status === "pending_outgoing";
    const canEditAddr = !isRevoked && p.link_mode !== "pull_server";
    const autoByEnv = p.auto_approve_by_env === true;
    const autoOn = !isRevoked && !isAuthFailed && !isPending && (p.auto_approve_send === true || autoByEnv);
    const autoBusy = d.autoApproveBusyId === p.id;
    const autoDisabled = d.busyPeerId === p.id || autoBusy || isRevoked || isAuthFailed || isPending || autoByEnv;
    const autoTitle = autoByEnv
      ? tx("peer.autoApproveEnvTitle", "由环境变量白名单锁定开启")
      : isRevoked
        ? tx("peer.autoApproveRevokedTitle", "连接已失效，无法开启")
        : isAuthFailed
          ? tx("peer.autoApproveAuthFailedTitle", "连接鉴权异常，请先恢复连通")
          : isPending
            ? tx("peer.autoApprovePendingTitle", "待对方确认后可开启")
            : tx("peer.autoApproveTip", "开启后发信跳过确认卡，发出后仍留回执");
    const restoreToggleFocus = pop.contains(document.activeElement) && document.activeElement?.dataset?.pmAct === "toggle-auto-approve";
    const roleMenu = supportsFocusGroup() ? "" : ' role="menu"';
    const roleItem = supportsFocusGroup() ? "" : ' role="menuitem"';
    pop.innerHTML = `<div class="pm-pop-list" focusgroup="menu nomemory"${roleMenu}>
      <button type="button" class="pm-pop-act"${roleItem} data-pm-act="history">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/></svg>
        <span>${esc(tx("peer.historyMenu", "查看双人对话"))}</span>
      </button>
      ${!isRevoked && !isAuthFailed ? `<button type="button" class="pm-pop-act"${roleItem} data-pm-act="compose">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M22 2 11 13"/><path d="M22 2 15 22l-4-9-9-4Z"/></svg>
        <span>${esc(tx("peer.composeMenu", "发消息"))}</span>
      </button>` : ""}
      <button type="button" class="pm-pop-act"${roleItem} data-pm-act="search">
        <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="6.5"/><path d="m16 16 4.2 4.2"/></svg>
        <span>${esc(tx("peer.searchMenu", "搜索往来记录"))}</span>
      </button>
      <button type="button" class="pm-pop-act"${roleItem} data-pm-act="note">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 6h16M4 12h10M4 18h7"/></svg>
        <span>${esc(tx("peer.noteMenu", "修改备注"))}</span>
      </button>
      <button type="button" class="pm-pop-act"${roleItem} data-pm-act="rename">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>
        <span>${esc(tx("peer.renameMenu", "修改备注名"))}</span>
      </button>
      ${isRevoked || isAuthFailed ? `<button type="button" class="pm-pop-act"${roleItem} data-pm-act="copy-repair-cmd">
        <svg viewBox="0 0 24 24" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
        <span>${esc(tx("peer.repairCopyCmdBtn", "复制重配口令"))}</span>
      </button>
      <button type="button" class="pm-pop-act"${roleItem} data-pm-act="open-card-reset">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>
        <span>${esc(tx("peer.openCardResetMenu", "查看名片 / 重置邀请"))}</span>
      </button>` : ""}
      ${!isRevoked ? `<button type="button" class="pm-pop-act"${roleItem} data-pm-act="ping" ${pingBusy ? "disabled" : ""}>
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12.55a11 11 0 0 1 14 0M8.5 16.05a6 6 0 0 1 7 0"/><circle cx="12" cy="19.5" r=".8" fill="currentColor" stroke="none"/></svg>
        <span>${esc(pingBusy ? tx("peer.pingBusy", "探测中…") : tx("peer.pingBtn", "测试连通"))}</span>
      </button>` : ""}
      ${canEditAddr ? `<button type="button" class="pm-pop-act"${roleItem} data-pm-act="edit-addr">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>
        <span>${esc(tx("peer.editAddrMenu", "更新连接地址"))}</span>
      </button>` : ""}
      <button type="button" class="pm-pop-act"${roleItem} data-pm-act="addr">
        <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 16v-4M12 8h.01"/></svg>
        <span>${esc(showAddr ? tx("peer.hideAddr", "隐藏连接详情") : tx("peer.showAddr", "查看连接详情"))}</span>
      </button>
      <hr class="pm-pop-div">
      <button type="button" class="pm-pop-act pm-pop-toggle${autoOn ? " is-on" : ""}" role="menuitemcheckbox" aria-checked="${autoOn ? "true" : "false"}" data-pm-act="toggle-auto-approve" title="${esc(autoTitle)}" ${autoDisabled ? "disabled" : ""}>
        <span class="pm-pop-toggle-lead">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M13 2 4 14h6l-1 8 9-12h-6l1-8Z"/></svg>
          <span>${esc(tx("peer.autoApproveLabel", "发信免确认"))}</span>
          ${autoByEnv ? `<span class="pm-pop-toggle-env">${esc(tx("peer.autoApproveEnvShort", "白名单"))}</span>` : ""}
        </span>
        <span class="pm-pop-switch" aria-hidden="true"></span>
      </button>
      ${!isRevoked ? `<button type="button" class="pm-pop-act"${roleItem} data-pm-act="toggle-pause">
        <svg viewBox="0 0 24 24" aria-hidden="true">${isPaused
          ? '<polygon points="6 4 20 12 6 20 6 4"/>'
          : '<rect x="6" y="5" width="4" height="14" rx="1"/><rect x="14" y="5" width="4" height="14" rx="1"/>'}</svg>
        <span>${esc(isPaused ? tx("peer.resumeRecv", "恢复接收") : tx("peer.pauseMenu", "停用接收"))}</span>
      </button>` : ""}
      <button type="button" class="pm-pop-act is-danger"${roleItem} data-pm-act="revoke">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 6h18M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2M6 6l1 14a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-14"/></svg>
        <span>${esc(tx("peer.removeBlock", "移除 / 拉黑"))}</span>
      </button>
    </div>`;

    pop.querySelectorAll("[data-pm-act]").forEach((btn) => {
      btn.addEventListener("pointerdown", () => { btn._ptr = true; });
      btn.addEventListener("click", async (ev) => {
        const act = btn.dataset.pmAct;
        if (act === "toggle-auto-approve") {
          ev.stopPropagation();
          if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
          togglePeerAutoApprove(p.id, !(p.auto_approve_send === true));
          return;
        }
        peerPopOpenMeta.fromPointer = !!btn._ptr;
        try { pop.hidePopover(); } catch {}
        if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
        if (act === "history") {
          enterPeerHistory(p.id, { fallbackName: p.name });
          return;
        }
        if (act === "compose") {
          composeToPeer(p.id, p.name);
          return;
        }
        if (act === "search") {
          searchPeerInChat(p.id, { fallbackName: p.name });
          return;
        }
        if (act === "copy-repair-cmd") {
          copyMyPeerInviteForRepair(p.name || "", null, d, { mode: "command" });
          return;
        }
        if (act === "open-card-reset") {
          openPeerCardForRepair(d);
          return;
        }
        if (act === "ping") {
          pingPeerById(p.id);
        } else if (act === "edit-addr") {
          startPeerAddrEdit(p.id);
        } else if (act === "note") {
          startPeerNote(p.id);
        } else if (act === "rename") {
          startPeerRename(p.id);
        } else if (act === "addr") {
          d.showAddrIds[p.id] = !d.showAddrIds[p.id];
          if (!d.showAddrIds[p.id] && d.addrEditingId === p.id) {
            d.addrEditingId = "";
            d.addrDraft = "";
          }
          patchPeerHeaderAndList();
        } else if (act === "toggle-pause") {
          togglePeerPause(p.id, !isPaused);
        } else if (act === "revoke") {
          d.confirmRevokeId = d.confirmRevokeId === p.id ? "" : p.id;
          patchPeerHeaderAndList();
        }
      });
    });
    if (restoreToggleFocus) {
      pop.querySelector('[data-pm-act="toggle-auto-approve"]')?.focus({ preventScroll: true });
    }
  }

  function bindPeerPopoverTrigger(triggerEl, popId, onBeforeOpen) {
    if (!triggerEl) return;
    let wasOpenOnDown = false;
    triggerEl.addEventListener("pointerdown", () => {
      const pop = $(popId);
      wasOpenOnDown = isPeerPopOpen(pop) && peerPopAnchorEl === triggerEl;
    });
    triggerEl.addEventListener("click", (ev) => {
      ev.preventDefault();
      const pop = $(popId);
      if (!pop) return;
      if (wasOpenOnDown || (isPeerPopOpen(pop) && peerPopAnchorEl === triggerEl)) {
        wasOpenOnDown = false;
        try { pop.hidePopover(); } catch {}
        return;
      }
      wasOpenOnDown = false;
      const fromPointer = ev.detail !== 0;
      onBeforeOpen();
      openPeerPopover(pop, triggerEl, { fromPointer });
    });
    triggerEl.addEventListener("keydown", (ev) => {
      if (ev.key !== "ArrowDown") return;
      ev.preventDefault();
      const pop = $(popId);
      if (!pop) return;
      onBeforeOpen();
      openPeerPopover(pop, triggerEl, { fromPointer: false });
    });
  }

  const PEER_TAB_ORDER = ["friends", "card", "add"];
  function syncPeerTabInk({ animate = false } = {}) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal || !intModal.open) return;
    const tabsEl = $("#int-modal-tabs");
    const inkEl = $("#peer-tab-ink");
    const activeBtn = $(`#peer-tab-${d.tab}`);
    if (!tabsEl || tabsEl.hidden || !inkEl || !activeBtn) return;
    const x = activeBtn.offsetLeft || 0;
    const w = activeBtn.offsetWidth || 0;
    if (!w) return;
    d._tabInkSyncedSeq = d._tabInkReqSeq || 0;
    if (!animate || prefersPeerReducedMotion()) {
      tabsEl.classList?.remove("is-ink-anim");
      inkEl.style.transform = `translate3d(${x}px, 0, 0) scaleX(${w})`;
      tabsEl.classList?.add("has-ink");
      requestAnimationFrame(() => requestAnimationFrame(() => {
        if (tabsEl.classList?.contains("has-ink")) {
          tabsEl.classList.add("is-ink-anim");
        }
      }));
      return;
    }
    tabsEl.classList?.add("has-ink", "is-ink-anim");
    inkEl.style.transform = `translate3d(${x}px, 0, 0) scaleX(${w})`;
  }
  function schedulePeerTabInk({ animate = false, preferObserver = false } = {}) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal || !intModal.open) return;
    const req = (d._tabInkReqSeq = (d._tabInkReqSeq || 0) + 1);
    if (peerTabInkRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(peerTabInkRAF);
      peerTabInkRAF = 0;
    }
    const commit = () => {
      peerTabInkRAF = 0;
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
      if (d._tabInkSyncedSeq === req) return;
      syncPeerTabInk({ animate });
    };
    if (typeof requestAnimationFrame !== "function") {
      commit();
      return;
    }
    if (preferObserver) {
      peerTabInkRAF = requestAnimationFrame(() => {
        peerTabInkRAF = 0;
        if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
        if (d._tabInkSyncedSeq === req) return;
        peerTabInkRAF = requestAnimationFrame(commit);
      });
    } else {
      peerTabInkRAF = requestAnimationFrame(commit);
    }
  }

  function syncPeerModalTabs() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal) return;
    const inHist = !!d.historyPeerId;
    const tabsEl = $("#int-modal-tabs");
    if (tabsEl) tabsEl.hidden = inHist;
    for (const [id, key] of [
      ["#peer-tab-friends", "friends"],
      ["#peer-tab-card", "card"],
      ["#peer-tab-add", "add"],
    ]) {
      const el = $(id);
      if (!el) continue;
      const on = !inHist && d.tab === key;
      el.setAttribute("aria-selected", String(on));
      el.tabIndex = on ? 0 : -1;
      el.toggleAttribute?.("focusgroupstart", on);
    }
    const pFriends = $("#peer-panel-friends");
    const pHist = $("#peer-panel-history");
    const pCard = $("#peer-panel-card");
    const pAdd = $("#peer-panel-add");
    if (pFriends) pFriends.hidden = inHist || d.tab !== "friends";
    if (pHist) pHist.hidden = !inHist;
    if (pCard) pCard.hidden = inHist || d.tab !== "card";
    if (pAdd) pAdd.hidden = inHist || d.tab !== "add";
  }

  function isPeerLoopbackAddr(raw) {
    const s = String(raw || "").trim();
    if (!s) return true;
    try {
      const u = new URL(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(s) ? s : `http://${s}`);
      const h = u.hostname.replace(/^\[|\]$/g, "").toLowerCase();
      return h === "localhost" || h === "::1" || h === "0:0:0:0:0:0:0:1" || /^127\./.test(h);
    } catch {
      return false;
    }
  }

  // A card whose every target is loopback can only reach this same machine,
  // so it is useless across devices (and is now refused by the Hub).
  function peerAddrsLoopbackOnly(addrs) {
    const list = Array.isArray(addrs) ? addrs.filter((a) => String(a || "").trim()) : [];
    return list.length > 0 && list.every((a) => isPeerLoopbackAddr(a));
  }

  function peerCardLoopbackOnly(d) {
    const addrs = (d?.invite?.addrs?.length ? d.invite.addrs : d?.data?.addrs) || [];
    return peerAddrsLoopbackOnly(addrs);
  }

  // Stable backend error codes (peer_loopback_only_generate / peer_loopback_card
  // / peer_gateway_auth_required) let the UI show localized guidance instead of
  // raw backend or gateway strings.
  function peerErrorText(err) {
    const code = String(err?.code || "");
    if (code === "peer_loopback_only_generate") return tx("peer.loopbackOnlyGenErr", err?.message || "");
    if (code === "peer_loopback_card") return tx("peer.loopbackCardErr", err?.message || "");
    if (code === "peer_gateway_auth_required") return tx("peer.gatewayAuthErr", err?.message || "");
    const rawMsg = String(err?.message || "").trim();
    if (/^auth_required$/i.test(rawMsg)) {
      return tx("peer.gatewayAuthErr", "对端地址命中了需要鉴权的反向代理或网关，且直连地址不可达。请确认双方网络可直连，或让对方配置无需网关鉴权的可达地址后重试。");
    }
    return rawMsg;
  }

  function patchPeerQRCard() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal) return;
    const data = d.data || { hub_id: "", hub_name: tx("peer.myCollie", "我的 Collie"), addrs: [] };
    // Treat a cached loopback-only card as no card at all: it can never pair
    // across devices, so never render its QR/link.
    const inv = d.invite && !peerAddrsLoopbackOnly(d.invite.addrs) ? d.invite : null;
    const addrsList = (inv?.addrs?.length ? inv.addrs : data.addrs) || [];
    const hasCardAddrsLoaded = !!(inv || Array.isArray(data.addrs));
    const loopbackOnlyCard = !d.inviteLoading && hasCardAddrsLoaded && peerAddrsLoopbackOnly(addrsList);
    const plate = $("#peer-qr-plate");
    const qrTarget = peerInviteJoinURL(inv) || inv?.invite_code || "";
    const qrSrc = qrTarget ? `/api/qr?text=${encodeURIComponent(qrTarget)}` : "";

    if (plate) {
      if (inv && qrSrc) {
        plate.classList.toggle("is-pulse", !!d.inviteLoading);
        let imgEl = $("#peer-qr-img", plate);
        if (!imgEl) {
          plate.innerHTML = `<img id="peer-qr-img" width="108" height="108" alt="${esc(tx("peer.qrImgAlt", "Collie 名片二维码"))}" src="${qrSrc}">`;
        } else if (imgEl.getAttribute("src") !== qrSrc) {
          imgEl.setAttribute("src", qrSrc);
        }
      } else {
        plate.classList.remove("is-pulse");
        if (d.inviteLoading) {
          plate.innerHTML = `<span class="int-spinner" aria-label="${esc(tx("peer.qrLoadingAria", "正在加载二维码"))}"></span>`;
        } else {
          const plateMsg = loopbackOnlyCard || d.inviteErrCode === "peer_loopback_only_generate"
            ? tx("peer.qrLoopbackOnly", "仅检测到回环地址")
            : (d.inviteErr ? tx("common.loadFailed", "加载失败") : tx("peer.qrWaiting", "等待加载"));
          plate.innerHTML = `<div class="pm-qr-fallback"><span>${esc(plateMsg)}</span><button type="button" class="btn xs" id="peer-invite-retry">${esc(tx("common.retry", "重试"))}</button></div>`;
          $("#peer-invite-retry", plate)?.addEventListener("click", () => {
            refreshPeerModalData().then(() => ensurePeerInvite(false));
          });
        }
      }
    }

    const displayName = inv?.hub_name || data.hub_name || d.hubNameInput || tx("peer.myCollie", "我的 Collie");
    setText($("#peer-hub-name-text"), displayName);
    if (!d.editingHubName) {
      const inp = $("#peer-hub-name");
      if (inp && inp.value !== displayName) inp.value = displayName;
    }

    const displayBio = String(
      data.hub_bio != null ? data.hub_bio
        : (inv?.hub_bio != null ? inv.hub_bio : (d.hubBioInput || ""))
    );
    syncPeerBioDisplay(d.editingHubBio ? (d.hubBioInput || displayBio) : displayBio);
    if (!d.editingHubBio) {
      d.hubBioInput = displayBio;
      const bioInp = $("#peer-bio-input");
      if (bioInp && bioInp.value !== displayBio) bioInp.value = displayBio;
    }

    const loopbackOnlyHint = loopbackOnlyCard && !d.inviteErr
      ? tx("peer.cardLoopbackHint", "当前 Hub 只有回环地址，无法生成可跨机使用的名片。请先配置可达的局域网或公网地址后再分享。")
      : "";

    const errEl = $("#peer-card-err");
    if (errEl) {
      const cardNotice = d.inviteErr || loopbackOnlyHint;
      errEl.hidden = !cardNotice;
      errEl.classList.toggle("is-hint", !d.inviteErr && !!loopbackOnlyHint);
      setText(errEl, cardNotice);
    }

    const copyBtn = $("#peer-copy-invite");
    if (copyBtn) copyBtn.disabled = !inv?.invite_code || loopbackOnlyCard;

    setText($("#peer-default-mode-label"), peerModeInfo(d.genMode).label);

    const addrsText = addrsList.length ? addrsList.map((a) => String(a).replace(/^https?:\/\//, "")).join(" · ") : "-";
    const addrsEl = $("#peer-adv-addrs");
    if (addrsEl) {
      setText(addrsEl, addrsText);
      addrsEl.title = addrsList.join(" · ");
    }
    const codeEl = $("#peer-adv-code");
    if (codeEl) {
      setText(codeEl, inv?.invite_code || (d.inviteLoading ? tx("common.loading", "加载中…") : "-"));
      codeEl.title = inv?.invite_code || "";
    }
    const cmdEl = $("#peer-adv-cmd");
    if (cmdEl) {
      const cmdTxt = peerCommandText(inv);
      setText(cmdEl, cmdTxt || (d.inviteLoading ? tx("common.loading", "加载中…") : "-"));
      cmdEl.title = cmdTxt;
    }
    setText($("#peer-adv-hub-id"), inv?.hub_id || data.hub_id || "-");

    const migrateBtn = $("#peer-migrate-btn");
    const pendingRebind = Number(data.pending_rebind_count || 0);
    if (migrateBtn) {
      const migrateLbl = d.migrateBusy
        ? tx("peer.migratingBtn", "同步中…")
        : pendingRebind > 0
          ? tx("peer.migrateRetryBtn", "重试未送达 ({n})", { n: pendingRebind })
          : tx("peer.migrateBtn", "同步新地址给狗友");
      setText(migrateBtn, migrateLbl);
      if (d.migrateBusy) migrateBtn.setAttribute("aria-busy", "true");
      else migrateBtn.removeAttribute("aria-busy");
      if (d.migrateBusy || loopbackOnlyCard) migrateBtn.setAttribute("aria-disabled", "true");
      else migrateBtn.removeAttribute("aria-disabled");
    }
    const migrateReceiptEl = $("#peer-migrate-receipt");
    if (migrateReceiptEl) {
      const receiptTxt = String(d.migrateReceipt || "").trim();
      migrateReceiptEl.hidden = !receiptTxt;
      if (receiptTxt) {
        const hintTxt = String(d.migrateManualHint || "").trim();
        migrateReceiptEl.innerHTML = hintTxt
          ? `<span>${esc(receiptTxt)}</span><button type="button" class="pm-text-act" id="peer-migrate-copy-hint">${esc(tx("peer.migrateManualCopy", "复制改址提示"))}</button>`
          : `<span>${esc(receiptTxt)}</span>`;
        if (hintTxt) {
          $("#peer-migrate-copy-hint", migrateReceiptEl)?.addEventListener("click", async () => {
            const ok = await copyText(hintTxt);
            toast(ok ? tx("peer.migrateManualCopied", "已复制手动改址提示") : tx("common.copyFailed", "复制失败"), ok ? undefined : "attn");
          });
        }
      } else if (migrateReceiptEl.innerHTML) {
        migrateReceiptEl.innerHTML = "";
      }
    }

    const resetAsk = $("#peer-reset-ask");
    const resetDo = $("#peer-reset-do");
    const resetConfirm = $("#peer-reset-confirm");
    if (resetAsk) resetAsk.disabled = !!d.inviteLoading || loopbackOnlyCard;
    if (resetDo) resetDo.disabled = !!d.inviteLoading || loopbackOnlyCard;
    if (resetConfirm) resetConfirm.hidden = !d.resetConfirm;
  }

  function patchPeerScanPanel() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal) return;
    const data = d.data || { hub_id: "" };
    const secureCtx = isPeerSecureContext();
    const mobileClient = isPeerMobileClient();
    const scanBtn = $("#peer-scan-toggle");
    if (scanBtn) {
      scanBtn.hidden = !secureCtx && !mobileClient;
      scanBtn.title = (!secureCtx && mobileClient) ? tx("peer.scanPhotoTitle", "拍照识别二维码") : "";
    }
    setText($("#peer-scan-toggle-lbl"), d.scanning ? tx("peer.scanStop", "停止扫码") : tx("peer.scanStart", "扫码"));
    const stageSlot = $("#peer-scan-stage-slot");
    if (stageSlot) {
      if (d.scanning) {
        if (!$("#peer-scan-video", stageSlot)) {
          stageSlot.innerHTML = `<div class="pm-scan-stage">
            <video id="peer-scan-video" autoplay playsinline muted></video>
            <div class="pm-scan-reticle" aria-hidden="true"></div>
            <div class="pm-scan-bar">
              <span>${esc(tx("peer.scanAimHint", "将镜头对准狗友的名片二维码"))}</span>
              <button type="button" id="peer-scan-stop-inline">${esc(tx("peer.scanStopBtn", "停止"))}</button>
            </div>
          </div>`;
          $("#peer-scan-stop-inline", stageSlot)?.addEventListener("click", () => {
            stopPeerCameraScan();
            patchPeerScanPanel();
          });
        }
        stageSlot.hidden = false;
      } else {
        stageSlot.hidden = true;
        if (stageSlot.innerHTML) stageSlot.innerHTML = "";
      }
    }
    const noteSlot = $("#peer-scan-note-slot");
    if (noteSlot) {
      noteSlot.hidden = !d.scanNote;
      setText(noteSlot, d.scanNote || "");
    }
    const pasteEl = $("#peer-paste-input");
    if (pasteEl) {
      if (pasteEl.value !== d.pasteRaw) pasteEl.value = d.pasteRaw;
      pasteEl.classList.toggle("has-code", String(d.pasteRaw || "").trim().length > 0);
    }
    const nameEl = $("#peer-pair-name");
    if (nameEl && nameEl.value !== d.pairName) nameEl.value = d.pairName;
    setText($("#peer-add-mode-label"), peerModeInfo(d.pairMode).label);

    const parsed = parsePeerInviteClient(d.pasteRaw, data.hub_id);
    const compactConfirmed = !!(parsed?.ok && !d.scanning);
    const inputWrap = $("#peer-add-input-wrap");
    if (inputWrap) inputWrap.hidden = compactConfirmed;

    const parsedSlot = $("#peer-scan-parsed-slot");
    if (parsedSlot) {
      if (!parsed) {
        parsedSlot.hidden = true;
        parsedSlot.classList.remove("is-err");
        parsedSlot.innerHTML = "";
      } else if (parsed.ok) {
        parsedSlot.hidden = false;
        parsedSlot.classList.remove("is-err");
        parsedSlot.innerHTML = `
          <div class="pm-parsed-left">
            <span class="pm-sdot ok" aria-hidden="true"></span>
            <div>
              <div class="pm-parsed-title">${esc(tx("peer.parsedTitle", "已识别「{name}」的名片", { name: parsed.payload.hub_name || parsed.payload.hub_id }))}</div>
              <div class="pm-parsed-sub">${esc(tx("peer.parsedSub", "点下方按钮即可向对方发送狗友申请"))}</div>
            </div>
          </div>
          <button type="button" class="pm-text-act" id="peer-clear-parsed-btn">${esc(tx("peer.parsedChange", "更换 / 扫码"))}</button>`;
        $("#peer-clear-parsed-btn", parsedSlot)?.addEventListener("click", () => {
          d.pasteRaw = "";
          d.pairName = "";
          d.fromInviteLink = false;
          d.pairErr = "";
          d.scanNote = "";
          patchPeerScanPanel();
          $("#peer-paste-input")?.focus();
        });
      } else {
        parsedSlot.hidden = false;
        parsedSlot.classList.add("is-err");
        parsedSlot.innerHTML = `
          <div class="pm-parsed-left">
            <span class="pm-sdot attn" aria-hidden="true"></span>
            <div class="pm-parsed-sub">${esc(parsed.error)}</div>
          </div>`;
      }
    }
    const errSlot = $("#peer-pair-err-slot");
    if (errSlot) {
      errSlot.hidden = !d.pairErr;
      errSlot.innerHTML = d.pairErr
        ? `<div class="pm-parsed-left"><span class="pm-sdot attn" aria-hidden="true"></span><div class="pm-parsed-sub">${esc(d.pairErr)}</div></div>`
        : "";
    }
    const submitBtn = $("#peer-pair-submit");
    if (submitBtn) {
      submitBtn.disabled = !(!d.pairing && !!parsed?.ok);
      setText(submitBtn, d.pairing ? tx("peer.sendReqBusy", "正在发送申请…") : tx("peer.sendReqBtn", "发送狗友申请"));
    }
  }

  const peerPencilSVG = (cls) => `<svg class="${cls}" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>`;
  const PEER_RENAME_PENCIL_SVG = peerPencilSVG("pm-rename-pencil");
  const PEER_NOTE_PENCIL_SVG = peerPencilSVG("pm-note-pencil");
  const PEER_BIO_PENCIL_SVG = peerPencilSVG("pm-bio-pencil");

  function peerNameCellHTML(p, d) {
    const pid = esc(p.id);
    if (d.renamingPeerId === p.id) {
      const draft = d.renameDraft != null ? d.renameDraft : (p.name || "");
      return `<form class="pm-rename-form" data-peer-rename-form="${pid}">
        <input type="text" class="pm-rename-input" data-peer-rename-input="${pid}" maxlength="40" autocomplete="off" spellcheck="false" aria-label="${esc(tx("peer.renameInputAria", "狗友备注名"))}" value="${esc(draft)}">
      </form>`;
    }
    return `<button type="button" class="pm-peer-name pm-rename-trigger" data-peer-rename="${pid}" title="${esc(tx("peer.renameNameTitle", "点击修改备注名"))}" aria-label="${esc(tx("peer.renameAria", "修改狗友备注名 {name}", { name: p.name }))}">
      <span class="pm-rename-text">${esc(p.name)}</span>${PEER_RENAME_PENCIL_SVG}
    </button>`;
  }

  function peerNoteCellHTML(p, d) {
    const pid = esc(p.id);
    if (d.noteEditingId === p.id) {
      const draft = d.noteDraft != null ? d.noteDraft : (p.note || "");
      return `<form class="pm-note-form" data-peer-note-form="${pid}">
        <input type="text" class="pm-note-input" data-peer-note-input="${pid}" maxlength="120" autocomplete="off" spellcheck="false" aria-label="${esc(tx("peer.noteInputAria", "狗友一句话备注"))}" value="${esc(draft)}">
      </form>`;
    }
    const note = String(p.note || "").trim();
    return `<button type="button" class="pm-peer-note${note ? "" : " is-empty"}" data-peer-note="${pid}" title="${esc(tx("peer.noteEditTitle", "点击修改备注"))}" aria-label="${esc(tx("peer.noteAria", "修改狗友备注 {name}", { name: p.name }))}">
      <span class="pm-note-text">${note ? esc(note) : esc(tx("peer.noteAdd", "添加一句备注…"))}</span>${PEER_NOTE_PENCIL_SVG}
    </button>`;
  }

  function pendingStage(p) {
    const d = __S.intModalDraft;
    if (!d.pendingDraft[p.id]) d.pendingDraft[p.id] = { name: p.name || "", note: p.note || "" };
    return d.pendingDraft[p.id];
  }

  function pendingNameCellHTML(p, d) {
    const pid = esc(p.id);
    if (d.pendingNameEditingId === p.id) {
      const draft = d.pendingNameDraft != null ? d.pendingNameDraft : pendingStage(p).name;
      return `<form class="pm-rename-form" data-peer-pending-name-form="${pid}">
        <input type="text" class="pm-rename-input" data-peer-pending-name-input="${pid}" maxlength="40" autocomplete="off" spellcheck="false" aria-label="${esc(tx("peer.pendingNameInputAria", "申请人昵称"))}" value="${esc(draft)}">
      </form>`;
    }
    const stage = d.pendingDraft[p.id] || { name: p.name || "" };
    return `<button type="button" class="pm-peer-name pm-rename-trigger" data-peer-pending-rename="${pid}" title="${esc(tx("peer.pendingRenameTitle", "点击修改申请昵称"))}" aria-label="${esc(tx("peer.pendingRenameAria", "修改申请人昵称 {name}", { name: p.name }))}">
      <span class="pm-rename-text">${esc(stage.name || p.name)}</span>${PEER_RENAME_PENCIL_SVG}
    </button>`;
  }

  function pendingNoteCellHTML(p, d) {
    const pid = esc(p.id);
    if (d.pendingNoteEditingId === p.id) {
      const draft = d.pendingNoteDraft != null ? d.pendingNoteDraft : pendingStage(p).note;
      return `<form class="pm-note-form" data-peer-pending-note-form="${pid}">
        <input type="text" class="pm-note-input" data-peer-pending-note-input="${pid}" maxlength="120" autocomplete="off" spellcheck="false" aria-label="${esc(tx("peer.noteInputAria", "狗友一句话备注"))}" value="${esc(draft)}">
      </form>`;
    }
    const stage = d.pendingDraft[p.id] || { note: p.note || "" };
    const note = String(stage.note || "").trim();
    return `<button type="button" class="pm-peer-note${note ? "" : " is-empty"}" data-peer-pending-note="${pid}" title="${esc(tx("peer.noteEditTitle", "点击修改备注"))}" aria-label="${esc(tx("peer.noteAria", "修改狗友备注 {name}", { name: p.name }))}">
      <span class="pm-note-text">${note ? esc(note) : esc(tx("peer.noteAdd", "添加一句备注…"))}</span>${PEER_NOTE_PENCIL_SVG}
    </button>`;
  }

  function focusPeerEditorInput(sel) {
    const inp = $("#peer-list-slot")?.querySelector?.(sel);
    if (inp) {
      inp.focus?.();
      if (typeof inp.select === "function") inp.select();
    }
  }

  function syncPeerTabBadges(peers, incoming) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal) return;
    if (!peers) {
      const data = d.data || { peers: [] };
      peers = Array.isArray(data.peers) ? data.peers : [];
      incoming = peers.filter((p) => p.status === "pending_incoming" || p.pending_repair === true);
    }
    // Tab badge rules: show restrained amber badge when incoming > 0; hide total count at 0 or when pending badge is visible.
    const countEl = $("#peer-tab-friends-cnt");
    const badgeEl = $("#peer-tab-pending-badge");
    let badgeWidthChanged = false;
    if (countEl) {
      const nextTxt = String(peers.length);
      const nextHidden = peers.length === 0 || incoming.length > 0;
      if (countEl.textContent !== nextTxt || countEl.hidden !== nextHidden) badgeWidthChanged = true;
      setText(countEl, nextTxt);
      countEl.hidden = nextHidden;
    }
    if (badgeEl) {
      const nextTxt = String(incoming.length);
      const nextHidden = incoming.length === 0;
      if (badgeEl.textContent !== nextTxt || badgeEl.hidden !== nextHidden) badgeWidthChanged = true;
      setText(badgeEl, nextTxt);
      badgeEl.hidden = nextHidden;
    }
    if (badgeWidthChanged && d.tab === "friends" && intModal.open) {
      schedulePeerTabInk({ animate: false, preferObserver: true });
    }
  }

  function renderPeerCirclesSection(data, paired, d) {
    const circles = Array.isArray(data?.circles) ? data.circles : [];
    const selectablePeers = paired.filter((p) => p && p.status !== "pending_incoming" && p.status !== "pending_outgoing" && p.status !== "revoked_by_peer");
    const showSec = circles.length > 0 || selectablePeers.length >= 2 || !!d.circleEditor;
    if (!showSec) return "";

    const ed = d.circleEditor;
    const isEdit = !!(ed && ed.mode === "edit");
    const filterThreshold = 12;
    const selectableIds = new Set(selectablePeers.map((p) => p.id).filter(Boolean));
    const pickedIds = ed && Array.isArray(ed.memberIds)
      ? [...new Set(ed.memberIds.filter((mid) => mid && selectableIds.has(mid)))]
      : [];
    if (ed) ed.memberIds = pickedIds;
    const pickedSet = new Set(pickedIds);
    const pickedCount = pickedSet.size;
    const showFilter = selectablePeers.length > filterThreshold;
    const filterQuery = ed ? String(ed.filterQuery || "") : "";
    const filterNorm = filterQuery.trim().toLowerCase();
    const nameTrimmed = ed ? String(ed.name || "").trim() : "";
    const saveDisabled = !!(ed && (ed.busy || !nameTrimmed || pickedCount === 0));

    let editorHTML = "";
    if (ed) {
      let visiblePicks = 0;
      const pickItemsHTML = selectablePeers.map((p) => {
        const checked = pickedSet.has(p.id);
        const cid = `pm-cm-${String(p.id || "").replace(/[^A-Za-z0-9_-]/g, "_")}`;
        const searchKey = [p.name, p.note, p.bio, p.id].filter(Boolean).join(" ").toLowerCase();
        const isHidden = !!(showFilter && filterNorm && !searchKey.includes(filterNorm));
        if (!isHidden) visiblePicks++;
        const noteText = String(p.note || "").trim();
        return `<label class="pm-circle-pick${checked ? " is-picked" : ""}" for="${esc(cid)}" data-pick-search="${esc(searchKey)}"${noteText ? ` title="${esc(noteText)}"` : ""}${isHidden ? " hidden" : ""}>
                <input type="checkbox" id="${esc(cid)}" class="visually-hidden" name="members" value="${esc(p.id)}" ${checked ? "checked" : ""} ${ed.busy ? "disabled" : ""}>
                <span class="pm-circle-pick-box" aria-hidden="true"><svg class="pm-circle-pick-ico" viewBox="0 0 16 16"><path d="M3.5 8.5 6.5 11.5 12.5 5"/></svg></span>
                <span class="pm-circle-pick-text">
                  <span class="pm-circle-pick-name">${esc(p.name || p.id)}</span>${noteText ? ` <span class="pm-circle-pick-note">${esc(noteText)}</span>` : ""}
                </span>
              </label>`;
      }).join("");
      const filterHTML = showFilter ? `
          <search class="pm-circle-filter-wrap">
            <svg class="pm-circle-filter-ico" viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="6.5"/><path d="m16 16 4.2 4.2"/></svg>
            <input type="search" id="pm-circle-filter" class="pm-circle-filter-input" value="${esc(filterQuery)}" placeholder="${esc(tx("peer.circleFilterPlaceholder", "筛选狗友（名字或备注）"))}" aria-label="${esc(tx("peer.circleFilterPlaceholder", "筛选狗友（名字或备注）"))}" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false" enterkeyhint="search" ${ed.busy ? "disabled" : ""}>
            <button type="button" class="pm-circle-filter-clear" data-circle-filter-clear aria-label="${esc(tx("common.clear", "清空"))}"${filterQuery ? "" : " hidden"} ${ed.busy ? "disabled" : ""}>×</button>
          </search>` : "";
      editorHTML = `
      <form class="pm-circle-form" data-peer-circle-form novalidate aria-label="${esc(isEdit ? tx("peer.circleFormEditTitle", "编辑小队") : tx("peer.circleFormNewTitle", "新建小队"))}">
        <div class="pm-circle-fields">
          <div class="pm-circle-field is-primary">
            <label for="pm-circle-name">${esc(tx("peer.circleNameLabel", "小队名称"))}</label>
            <input type="text" id="pm-circle-name" name="name" maxlength="40" required autocomplete="off" enterkeyhint="next" value="${esc(ed.name || "")}" placeholder="${esc(tx("peer.circleNamePlaceholder", "例如：核心发布小队"))}" ${ed.errField === "name" ? 'aria-invalid="true" aria-describedby="pm-circle-err"' : ""} ${ed.busy ? "disabled" : ""}>
          </div>
          <div class="pm-circle-field is-secondary">
            <label for="pm-circle-topic"><span>${esc(tx("peer.circleTopicLabel", "默认话题"))}</span><span class="pm-circle-field-opt">${esc(tx("peer.circleTopicOptional", "（选填）"))}</span></label>
            <input type="text" id="pm-circle-topic" name="topic" maxlength="63" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false" enterkeyhint="done" value="${esc(ed.topic || "")}" placeholder="${esc(tx("peer.circleTopicPlaceholder", "例如：release-sync"))}" ${ed.errField === "topic" ? 'aria-invalid="true" aria-describedby="pm-circle-err"' : ""} ${ed.busy ? "disabled" : ""}>
          </div>
        </div>
        <fieldset class="pm-circle-members-fs" ${ed.errField === "members" ? 'aria-invalid="true" aria-describedby="pm-circle-err"' : ""}>
          <legend><span class="pm-circle-members-bar">
            <span class="pm-circle-members-l">
              <span>${esc(tx("peer.circleMembersLegend", "选择成员"))}</span>
              <span class="pm-circle-sep" aria-hidden="true">·</span>
              <span class="pm-circle-picked-cnt tnum${pickedCount === 0 ? " is-zero" : ""}" data-circle-picked-count>${esc(tx("peer.circleMembersPicked", "已选 {n}", { n: pickedCount }))}</span>
            </span>
            <span class="pm-circle-members-hint">${esc(tx("peer.circleMembersMinHint", "至少 1 位"))}</span>
          </span></legend>
          ${filterHTML}
          <div class="pm-circle-picks${visiblePicks > 9 ? " is-scroll" : ""}"${visiblePicks === 0 ? " hidden" : ""}>
            ${pickItemsHTML}
          </div>
          ${showFilter ? `<div class="pm-circle-filter-empty" data-circle-filter-empty${visiblePicks > 0 ? " hidden" : ""}>${esc(tx("peer.circleFilterEmpty", "没有匹配的狗友"))}</div>` : ""}
        </fieldset>
        ${ed.err ? `<div class="pm-circle-err" id="pm-circle-err" role="alert">${esc(ed.err)}</div>` : ""}
        <div class="pm-circle-form-acts">
          <button type="button" class="pm-text-act" data-circle-cancel ${ed.busy ? "disabled" : ""}>${esc(tx("common.cancel", "取消"))}</button>
          <button type="submit" class="btn primary sm" data-circle-submit ${saveDisabled ? "disabled" : ""}>${esc(ed.busy ? tx("peer.circleSavingBtn", "保存中…") : tx("peer.circleSaveBtn", "保存小队"))}</button>
        </div>
      </form>`;
    }

    const circleRowsHTML = circles.map((c) => {
      const busy = d.busyCircleId === c.id;
      const confirming = d.confirmDeleteCircleId === c.id;
      const editingThis = !!(isEdit && ed.id === c.id);
      const members = Array.isArray(c.members) ? c.members : [];
      const memberCount = members.length || (Array.isArray(c.member_ids) ? c.member_ids.length : Number(c.member_count || 0));
      const memberHTML = members.slice(0, 4).map((m) => {
        const isQueued = m.link_mode === "pull_server" && m.status === "active" && !m.pull_online;
        const isPaused = m.status === "paused";
        const isAuthFailed = m.status === "auth_failed";
        const dotCls = m.status !== "active" ? "paused" : isQueued ? "muted" : "ok";
        const suffix = isQueued
          ? `(${tx("peer.circleMemberQueued", "暂存")})`
          : isAuthFailed
            ? `(${tx("peer.circleMemberAuthFailed", "鉴权异常")})`
            : isPaused
              ? `(${tx("peer.circleMemberPaused", "暂停")})`
              : "";
        return `<span class="pm-circle-mem"><span class="pm-sdot ${dotCls}" aria-hidden="true"></span><span>${esc((m.name || m.id) + suffix)}</span></span>`;
      }).join("");
      const extraCnt = members.length > 4 ? `+${members.length - 4}` : "";
      const compactSep = curLang() === "zh" ? "、" : ", ";
      const compactNames = members.slice(0, 2).map((m) => m.name || m.id).join(compactSep);
      const compactLine = members.length > 2
        ? tx("peer.circleMembersMore", "{head} 等 {n} 人", { head: compactNames, n: members.length })
        : compactNames;
      const editTitle = tx("peer.circleEditTitle", "编辑小队");
      const delTitle = tx("peer.circleDeleteTitle", "删除小队");
      return `<div class="pm-friend-row pm-circle-row${editingThis ? " is-editing" : ""}" data-circle-id="${esc(c.id)}">
        <div class="pm-friend-main">
          <div class="pm-peer-ident pm-circle-ident">
            <div class="pm-line1">
              <span class="pm-peer-name">${esc(c.name || c.id)}</span>
              ${memberCount ? `<span class="pm-circle-mcount tnum">${esc(tx("peer.circleMemberCount", "{n} 位", { n: memberCount }))}</span>` : ""}
              ${c.topic ? `<span class="pm-circle-topic">#${esc(c.topic)}</span>` : ""}
            </div>
            <div class="pm-peer-meta">
              <span class="pm-circle-mems-full">${memberHTML}${extraCnt ? `<span class="pm-circle-sep">${esc(extraCnt)}</span>` : ""}</span>
              <span class="pm-circle-mems-compact">${esc(compactLine)}</span>
            </div>
          </div>
          <div class="pm-friend-controls">
            <button type="button" class="pm-row-act is-use" data-circle-compose="${esc(c.id)}" data-circle-name="${esc(c.name || c.id)}" title="${esc(tx("peer.circleSendTitle", "在主对话给小队「{name}」发广播", { name: c.name || c.id }))}" ${busy ? "disabled" : ""}>${esc(tx("peer.circleSendBtn", "发广播"))}</button>
            <button type="button" class="pm-row-act" data-circle-edit="${esc(c.id)}" title="${esc(editTitle)}" aria-label="${esc(editTitle)} ${esc(c.name || c.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.circleEditBtn", "编辑"))}</button>
            <button type="button" class="pm-row-act is-del" data-circle-ask-del="${esc(c.id)}" title="${esc(delTitle)}" aria-label="${esc(delTitle)} ${esc(c.name || c.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.circleDeleteBtn", "删除"))}</button>
          </div>
        </div>
        ${confirming ? `<div class="pm-inline-confirm" role="alert">
          <span>${tx("peer.circleDeleteConfirm", "删除小队 <strong>{name}</strong>？（仅移除本地名单，不断开狗友连接）", { name: esc(c.name || c.id) })}</span>
          <div class="pm-inline-confirm-btns">
            <button type="button" class="pm-text-act" data-circle-cancel-del>${esc(tx("common.cancel", "取消"))}</button>
            <button type="button" class="pm-text-act is-danger" data-circle-do-del="${esc(c.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.circleDeleteConfirmBtn", "删除小队"))}</button>
          </div>
        </div>` : ""}
      </div>`;
    }).join("");

    const titleText = circles.length
      ? tx("peer.circleSectionCount", "汪汪队 · {n}", { n: circles.length })
      : tx("peer.circleSection", "汪汪队");
    const headNote = ed && isEdit
      ? `<span class="pm-sec-eyebrow-note">· ${esc(tx("peer.circleEditingTag", "编辑小队"))}</span>`
      : (!circles.length && !ed
        ? `<span class="pm-sec-eyebrow-note">${esc(tx("peer.circleEmptyHint", "一次同步多位狗友"))}</span>`
        : "");
    const headActionHTML = ed
      ? ""
      : (selectablePeers.length
        ? `<button type="button" class="pm-text-act" data-circle-new aria-expanded="false">${esc(tx("peer.circleNewBtn", "+ 新建小队"))}</button>`
        : "");
    const isEmptyStrip = !circles.length && !ed;
    const secCls = isEmptyStrip ? "pm-circles-sec is-empty" : "pm-circles-sec";
    return `<section class="${secCls}" aria-label="${esc(tx("peer.circleSection", "汪汪队"))}">
      <div class="pm-sec-eyebrow pm-circles-head">
        <span class="pm-circles-head-l"><span class="pm-circles-title">${esc(titleText)}</span>${headNote}</span>
        ${headActionHTML}
      </div>
      ${editorHTML}
      ${circleRowsHTML ? `<div class="pm-circle-list">${circleRowsHTML}</div>` : ""}
    </section>`;
  }

  function patchPeerHeaderAndList() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal) return;
    const data = d.data || { hub_id: "", hub_name: tx("peer.myCollie", "我的 Collie"), enabled: true, addrs: [], peers: [], blocklist: [] };
    const peers = Array.isArray(data.peers) ? data.peers : [];
    const incoming = peers.filter((p) => p.status === "pending_incoming" || p.pending_repair === true);
    const outgoing = peers.filter((p) => p.status === "pending_outgoing");
    const paired = peers.filter((p) => p.status !== "pending_incoming" && p.status !== "pending_outgoing");
    const blocklist = Array.isArray(data.blocklist) ? data.blocklist : [];

    syncPeerTabBadges(peers, incoming);

    const slot = $("#peer-list-slot");
    if (!slot) return;

    const blocklistHTML = blocklist.length ? `
      <details class="pm-fold" style="margin-top:6px">
        <summary>${esc(tx("peer.blocklistSummary", "已拉黑 ({n})", { n: blocklist.length }))}</summary>
        <div class="pm-adv-box">
          ${blocklist.map((b) => `
            <div class="pm-adv-row">
              <span style="font-size:12px;color:var(--pm-fg-2)">${esc(b.name || b.hub_id)} <span class="mono" style="font-size:11px;color:var(--pm-fg-3)">${esc(b.hub_id)}</span></span>
              <button type="button" class="pm-text-act" data-peer-unblock="${esc(b.hub_id)}">${esc(tx("peer.unblockBtn", "解除"))}</button>
            </div>`).join("")}
        </div>
      </details>` : "";

    if (!peers.length) {
      slot.innerHTML = `
        <div class="pm-empty-state">
          <h3>${esc(tx("peer.emptyTitle", "还没有好狗友"))}</h3>
          <p>${esc(tx("peer.emptyDesc", "分享名片给信任的伙伴，或粘贴对方邀请链接，即可跨人协查、同步变更知会与接力协作；对方无法触碰你的终端与文件。"))}</p>
          <div class="pm-empty-acts">
            <button type="button" class="btn primary" data-peer-jump-tab="card">${esc(tx("peer.emptyViewCard", "查看 Collie 名片"))}</button>
            <button type="button" class="pm-text-act" data-peer-jump-tab="add">${esc(tx("peer.emptyAdd", "添加狗友"))}</button>
          </div>
        </div>
        ${blocklistHTML}`;
      bindPeerListEvents(slot);
      reanchorOpenPeerPopovers(slot);
      return;
    }

    const incomingHTML = incoming.length ? `
      <section class="pm-req-group" aria-label="${esc(tx("peer.reqGroupAria", "待审批狗友申请"))}">
        <div class="pm-sec-eyebrow is-attn">
          <span>${esc(tx("peer.reqGroupTitle", "待你审批 · {n}", { n: incoming.length }))}</span>
          <span class="pm-sec-eyebrow-note">${esc(tx("peer.reqGroupNote", "通过前零收发权限"))}</span>
        </div>
        ${incoming.map((p) => {
          const busy = d.busyPeerId === p.id;
          const isRepairReq = p.pending_repair === true && p.status !== "pending_incoming";
          const selMode = d.approveModes[p.id] || p.mode || "advise";
          const reqTs = isRepairReq ? (p.pending_repair_at || p.updated_at) : p.created_at;
          const metaNote = isRepairReq
            ? (reqTs ? tx("peer.reqRepairMetaAgo", "请求重配刷新凭证 · {ago}（不影响原连接）", { ago: ago(reqTs) }) : tx("peer.reqRepairMeta", "请求重配刷新凭证（不影响原连接）"))
            : (p.created_at ? tx("peer.reqMetaAgo", "请求成为狗友 · {ago}", { ago: ago(p.created_at) }) : tx("peer.reqMeta", "请求成为狗友"));
          return `<article class="pm-req-card"${isRepairReq ? ` data-peer-repair-card="${esc(p.id)}"` : ""}>
            <div class="pm-req-top">
              <div class="pm-peer-ident">
                <span class="pm-sdot attn" aria-hidden="true"></span>
                <div class="pm-line1">${isRepairReq ? `<span class="pm-peer-name">${esc(p.name)}</span>` : `${pendingNameCellHTML(p, d)}${pendingNoteCellHTML(p, d)}`}</div>
                <div class="pm-peer-meta"><span>${esc(metaNote)}</span></div>
              </div>
              <button type="button" class="pm-pick" aria-haspopup="menu" aria-expanded="false" data-peer-mode-target="approve" data-peer-id="${esc(p.id)}" ${busy ? "disabled" : ""}>
                <span class="pm-pick-txt">${esc(peerModeInfo(selMode).label)}</span>
                <svg class="pm-pick-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>
              </button>
            </div>
            <div class="pm-req-acts">
              <button type="button" class="btn primary sm" data-peer-approve="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(busy ? tx("peer.processing", "处理中…") : (isRepairReq ? tx("peer.approveRepair", "通过重配") : tx("peer.approve", "通过")))}</button>
              <button type="button" class="pm-text-act" data-peer-reject="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(isRepairReq ? tx("peer.ignoreRepair", "忽略") : tx("peer.reject", "拒绝"))}</button>
              ${!isRepairReq ? `<span class="spacer"></span>
              <button type="button" class="pm-text-act is-danger" data-peer-reject-block="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.rejectBlock", "拒绝并拉黑"))}</button>` : ""}
            </div>
          </article>`;
        }).join("")}
      </section>` : "";

    const rowsHTML = [...paired, ...outgoing].map((p) => {
      const busy = d.busyPeerId === p.id;
      if (p.status === "pending_outgoing") {
        return `<div class="pm-friend-row is-waiting">
          <div class="pm-friend-main is-single-act">
            <div class="pm-peer-ident">
              <span class="pm-sdot wait" aria-hidden="true"></span>
              <div class="pm-line1">${peerNameCellHTML(p, d)}${peerNoteCellHTML(p, d)}</div>
              <div class="pm-peer-meta"><span>${esc(tx("peer.outWaiting", "已发申请，等待对方通过"))}</span></div>
            </div>
            <div class="pm-friend-controls">
              <button type="button" class="pm-paused-tag" data-peer-cancel="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.withdraw", "撤回"))}</button>
            </div>
          </div>
        </div>`;
      }

      const isPaused = p.status === "paused";
      const isRevoked = p.status === "revoked_by_peer";
      const isAuthFailed = p.status === "auth_failed";
      const isUnhealthy = isRevoked || isAuthFailed;
      const autoByEnv = p.auto_approve_by_env === true;
      const autoApprove = !isUnhealthy && (p.auto_approve_send === true || autoByEnv);
      const autoApproveBadge = autoApprove
        ? `<span class="pm-auto-meta" title="${esc(autoByEnv ? tx("peer.autoApproveEnvTitle", "由环境变量白名单锁定开启") : tx("peer.autoApproveTip", "开启后发信跳过确认卡，发出后仍留回执"))}">· ${esc(tx("peer.autoApproveMeta", "免确认"))}</span>`
        : "";
      const globalOff = data.enabled === false;
      const isPullOffline = p.link_mode === "pull_server" && p.status === "active" && !globalOff && !p.pull_online;
      const outboxPending = Number(p.outbox_pending) || 0;
      const dotCls = isUnhealthy ? "attn" : isPaused ? "paused" : (p.status === "active" && (globalOff || isPullOffline)) ? "muted" : "ok";
      const pendingSuffix = !isUnhealthy && outboxPending > 0
        ? ` · ${tx("peer.outboxPending", "暂存 {n} 条", { n: outboxPending })}`
        : "";
      const reasonLbl = isUnhealthy ? peerReasonLabel(p.revoked_reason) : "";
      const errAddr = isUnhealthy ? peerErrorTriggerAddr(p) : "";
      const errHost = errAddr ? peerShortAddrHost(errAddr) : "";
      const statusText = (isRevoked
        ? (reasonLbl ? `${tx("peer.revokedStatus", "已失效 · 需重配")} · ${reasonLbl}` : tx("peer.revokedStatus", "已失效 · 需重配"))
        : isAuthFailed
          ? (reasonLbl ? `${tx("peer.authFailedStatus", "鉴权异常")} · ${reasonLbl}` : tx("peer.authFailedStatus", "鉴权异常"))
          : isPaused
            ? tx("peer.pausedStatus", "已暂停接收")
            : globalOff
              ? tx("peer.row.globalPaused", "总开关已暂停")
              : tx("peer.todayActive", "今日 {n} 条{ago}", { n: Number(p.today_count) || 0, ago: p.last_ok_at ? ` · ${ago(p.last_ok_at)}` : "" })) + pendingSuffix;
      const ping = d.pingState[p.id];
      const isEditingAddr = d.addrEditingId === p.id;
      const showAddr = !!d.showAddrIds[p.id] || isEditingAddr;
      const canEditAddr = !isRevoked && p.link_mode !== "pull_server";
      const confirming = d.confirmRevokeId === p.id;
      const dupMatch = isRevoked ? findSameNameActivePeerForRevoked(p, peers) : null;
      const mInfo = peerModeInfo(p.mode || "advise");
      const allAddrsText = Array.isArray(p.addrs) && p.addrs.length
        ? p.addrs.map(peerShortAddrHost).filter(Boolean).join(", ")
        : peerShortAddrHost(p.primary_addr || "");
      const addrSummary = [allAddrsText, p.id ? `@${p.id}` : "", p.hub_id || ""].filter(Boolean).join(" · ");
      const errDetailParts = [];
      if (reasonLbl) errDetailParts.push(reasonLbl);
      if (p.last_error) errDetailParts.push(p.last_error);
      if (p.last_error_at) errDetailParts.push(ago(p.last_error_at));

      return `<div class="pm-friend-row${isPaused || isUnhealthy ? " is-paused" : ""}" data-peer-row-history="${esc(p.id)}" data-peer-name="${esc(p.name)}">
        <div class="pm-friend-main">
          <div class="pm-peer-ident is-clickable">
            <span class="pm-sdot ${dotCls}" aria-hidden="true"></span>
            <div class="pm-line1">${peerNameCellHTML(p, d)}${peerNoteCellHTML(p, d)}</div>
            <div class="pm-peer-meta tnum">
              <span${p.last_error ? ` title="${esc(p.last_error)}"` : ""}>${esc(statusText)}</span>
              ${isUnhealthy && errHost ? `<span class="pm-err-addr" title="${esc(errAddr)}">· ${esc(errHost)}</span>` : ""}
              ${autoApproveBadge}
              ${ping?.msg ? `<span class="${ping.busy ? "pm-ping-busy" : ping.ok ? "pm-ping-ok" : "pm-ping-err"}" role="status">· ${esc(ping.msg)}</span>` : ""}
            </div>
          </div>
          <div class="pm-friend-controls">
            ${!isAuthFailed ? `<button type="button" class="pm-row-act pm-hist-trigger" data-peer-history="${esc(p.id)}" data-peer-name="${esc(p.name)}" title="${esc(tx("peer.historyBtnTitle", "查看与 {name} 的双人往来对话", { name: p.name }))}" ${busy ? "disabled" : ""}>${esc(tx("peer.historyBtn", "对话"))}</button>` : ""}
            ${!isUnhealthy ? `<button type="button" class="pm-row-act" data-peer-compose="${esc(p.id)}" data-peer-name="${esc(p.name)}" title="${esc(tx("peer.composeTitle", "一键在主对话给 {name} 发消息", { name: p.name }))}" ${busy ? "disabled" : ""}>${esc(tx("peer.composeBtn", "发信"))}</button>` : ""}
            ${!isAuthFailed ? `<button type="button" class="pm-row-ico-act" data-peer-search="${esc(p.id)}" data-peer-name="${esc(p.name)}" aria-label="${esc(tx("peer.searchTitle", "在主对话中搜索与 {name} 的往来", { name: p.name }))}" title="${esc(tx("peer.searchTitle", "在主对话中搜索与 {name} 的往来", { name: p.name }))}" ${busy ? "disabled" : ""}>
              <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="6.5"/><path d="m16 16 4.2 4.2"/></svg>
            </button>` : ""}
            ${isAuthFailed ? `<button type="button" class="pm-row-act" data-peer-ping="${esc(p.id)}" ${busy || ping?.busy ? "disabled" : ""}>${esc(ping?.busy ? tx("peer.pingBusy", "探测中…") : tx("peer.pingBtn", "测试连通"))}</button>${canEditAddr ? `<button type="button" class="pm-row-act" data-peer-edit-addr="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.editAddrBtn", "改址"))}</button>` : ""}<button type="button" class="pm-row-act is-danger" data-peer-ask-revoke="${esc(p.id)}" title="${esc(tx("peer.removeShortTitle", "移除该失效狗友（需二次确认）"))}" ${busy ? "disabled" : ""}>${esc(tx("peer.removeShortBtn", "移除"))}</button>`
              : isRevoked ? `<button type="button" class="pm-repair-btn" data-peer-copy-repair="${esc(p.id)}" data-peer-name="${esc(p.name)}" ${busy ? "disabled" : ""} title="${esc(tx("peer.repairCopyTitle", "复制我的邀请链接发给对方重新配对"))}">
              <svg viewBox="0 0 24 24" width="13" height="13" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
              <span>${esc(tx("peer.repairCopyBtn", "复制邀请链接重配"))}</span>
            </button><button type="button" class="pm-row-act is-danger" data-peer-ask-revoke="${esc(p.id)}" title="${esc(tx("peer.removeShortTitle", "移除该失效狗友（需二次确认）"))}" ${busy ? "disabled" : ""}>${esc(tx("peer.removeShortBtn", "移除"))}</button>`
              : isPaused ? `<button type="button" class="pm-paused-tag" data-peer-pause="${esc(p.id)}" aria-checked="false" title="${esc(tx("peer.resumeRecvTitle", "点击恢复接收"))}" ${busy ? "disabled" : ""}>${esc(tx("peer.pausedTag", "已停用"))}</button>`
              : `<button type="button" class="pm-pick is-quiet" aria-haspopup="menu" aria-expanded="false" data-peer-mode-target="peer" data-peer-id="${esc(p.id)}" title="${esc(tx("peer.adjustModeTitle", "调整接待方式"))}" ${busy ? "disabled" : ""}>
              <span class="pm-pick-txt">${esc(mInfo.short)}</span>
              <svg class="pm-pick-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>
            </button>`}
            <button type="button" class="pm-more-btn" aria-haspopup="menu" aria-expanded="false" data-peer-more="${esc(p.id)}" aria-label="${esc(tx("peer.moreActsAria", "更多操作 {name}", { name: p.name }))}" title="${esc(tx("peer.moreActsTitle", "更多操作"))}" ${busy ? "disabled" : ""}>
              <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="5.5" cy="12" r="1.25" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.25" fill="currentColor" stroke="none"/><circle cx="18.5" cy="12" r="1.25" fill="currentColor" stroke="none"/></svg>
            </button>
          </div>
        </div>
        ${showAddr ? `<div class="pm-addr-drawer">
          <div class="pm-addr-line">
            <span>${esc(addrSummary || "-")}</span>
            <div class="pm-addr-acts">
              ${canEditAddr && !isEditingAddr ? `<button type="button" class="pm-text-act" data-peer-edit-addr="${esc(p.id)}">${esc(tx("peer.editAddrBtn", "改址"))}</button>` : ""}
              <button type="button" class="pm-text-act" data-peer-hide-addr="${esc(p.id)}">${esc(tx("common.collapse", "收起"))}</button>
            </div>
          </div>
          ${errDetailParts.length ? `<div class="pm-addr-err">${esc(errDetailParts.join(" · "))}</div>` : ""}
          ${isEditingAddr ? `<form class="pm-addr-form" data-peer-addr-form="${esc(p.id)}">
            <input type="text" class="pm-addr-input" data-peer-addr-input="${esc(p.id)}" value="${esc(d.addrDraft)}" placeholder="${esc(tx("peer.editAddrPlaceholder", "输入 http(s):// 地址，多个用逗号分隔"))}" spellcheck="false" autocomplete="off" ${d.addrBusyId === p.id ? "disabled" : ""}>
            <button type="submit" class="pm-text-act" ${d.addrBusyId === p.id ? "disabled" : ""}>${esc(tx("peer.editAddrSave", "保存地址"))}</button>
            <button type="button" class="pm-text-act" data-peer-addr-cancel="${esc(p.id)}" ${d.addrBusyId === p.id ? "disabled" : ""}>${esc(tx("common.cancel", "取消"))}</button>
          </form>` : ""}
        </div>` : ""}
        ${dupMatch && !confirming ? `<div class="pm-dup-hint" data-peer-dup-row="${esc(p.id)}">
          <span>${esc(dupMatch.willInheritNote
            ? tx("peer.dupHintInherit", "已有同名活跃连接 · 可一键清理此旧记录并继承备注「{note}」", { note: dupMatch.oldNote })
            : tx("peer.dupHintClean", "已有同名活跃连接 · 可一键清理此失效旧记录"))}</span>
          <button type="button" class="pm-text-act" data-peer-cleanup-dup="${esc(p.id)}" data-peer-dup-target="${esc(dupMatch.target.id)}" ${busy ? "disabled" : ""}>${esc(dupMatch.willInheritNote
            ? tx("peer.dupCleanInheritBtn", "清理旧记录并继承备注")
            : tx("peer.dupCleanBtn", "清理旧记录"))}</button>
        </div>` : ""}
        ${confirming ? `<div class="pm-inline-confirm" role="alert">
          <span>${tx("peer.revokeConfirm", "断开与 <strong>{name}</strong> 的连接？", { name: esc(p.name) })}</span>
            <div class="pm-inline-confirm-btns">
              <button type="button" class="pm-text-act" data-peer-cancel-revoke>${esc(tx("common.cancel", "取消"))}</button>
              <button type="button" class="pm-text-act is-danger" data-peer-do-revoke="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.revokeOnly", "仅移除"))}</button>
              <button type="button" class="pm-text-act is-danger" data-peer-do-block="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.revokeAndBlock", "移除并拉黑"))}</button>
            </div>
        </div>` : ""}
      </div>`;
    }).join("");

    const circles = Array.isArray(data.circles) ? data.circles : [];
    const circlesHTML = renderPeerCirclesSection(data, paired, d);
    const circleFormOpen = !!d.circleEditor;
    const friendsEyebrowHTML = !circleFormOpen && circles.length > 0 && rowsHTML
      ? `<div class="pm-sec-eyebrow pm-friends-eyebrow"><span>${esc(tx("peer.friendsSectionCount", "狗友 · {n}", { n: paired.length + outgoing.length }))}</span></div>`
      : "";

    slot.innerHTML = `
      ${incomingHTML}
      ${circlesHTML}
      ${friendsEyebrowHTML}
      ${!circleFormOpen && rowsHTML ? `<div class="pm-friend-list">${rowsHTML}</div>` : ""}
      ${!circleFormOpen ? blocklistHTML : ""}
      <div class="pm-privacy-foot">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3l7 3v6c0 4.5-3 7.8-7 9-4-1.2-7-4.5-7-9V6l7-3Z"/><path d="M9.5 12.2l1.8 1.8 3.6-3.8"/></svg>
        <span>${esc(tx("peer.footerPrivacy", "狗友仅能向收件箱发消息，无法访问本机终端、文件与记忆"))}</span>
      </div>`;

    bindPeerListEvents(slot);
    reanchorOpenPeerPopovers(slot);
  }

