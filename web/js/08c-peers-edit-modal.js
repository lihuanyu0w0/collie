  // ── Inline note rename for added pals (name cell trigger + ⋯ menu) ──
  async function startPeerRename(pid) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal?.open) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p) return;
    if (d.noteEditingId === pid) {
      await commitPeerNote(pid, true);
      if (d.noteEditingId === pid) return;
    }
    const cur = (d.data?.peers || []).find((x) => x.id === pid) || p;
    clearTimeout(d.renameBlurTimer);
    d.renameBlurTimer = 0;
    d.renamingPeerId = pid;
    d.renameDraft = cur.name || "";
    d.renameBusyId = "";
    patchPeerHeaderAndList();
    const inp = $("#peer-list-slot")?.querySelector?.(`[data-peer-rename-input="${pid}"]`);
    if (inp) {
      inp.focus?.();
      if (typeof inp.select === "function") inp.select();
    }
  }

  async function commitPeerRename(pid, save) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    if (d.renamingPeerId !== pid || d.renameBusyId === pid) return;
    clearTimeout(d.renameBlurTimer);
    d.renameBlurTimer = 0;
    const slot = $("#peer-list-slot");
    const inp = slot?.querySelector?.(`[data-peer-rename-input="${pid}"]`);
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const curName = String(p?.name || "").trim();
    const next = String(inp?.value != null ? inp.value : (d.renameDraft || "")).trim();

    if (!save || !next || next === curName) {
      const emptySave = save && !next;
      d.renamingPeerId = "";
      d.renameDraft = "";
      patchPeerHeaderAndList();
      if (emptySave) toast(tx("peer.renameEmptyToast", "备注名不能为空"), "attn");
      const trig = $("#peer-list-slot")?.querySelector?.(`[data-peer-rename="${pid}"]`);
      trig?.focus?.();
      return;
    }

    d.renameBusyId = pid;
    d.renameDraft = next;
    if (inp) inp.disabled = true;
    try {
      const res = await api(`/api/super/peers/${encodeURIComponent(pid)}`, {
        method: "PATCH",
        body: { name: next },
      });
      const pr = await fetchSuperPeers({ force: true });
      __S.peersPayload = pr;
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      if (d.renamingPeerId === pid) {
        d.renamingPeerId = "";
        d.renameDraft = "";
      }
      d.renameBusyId = "";
      patchPeerHeaderAndList();
      toast(tx("peer.renamedToast", "已更新「{name}」的备注名", { name: res?.peer?.name || next }));
      if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
    } catch (err) {
      if (__S.intModalDraft !== d) return;
      d.renameBusyId = "";
      if (d.renamingPeerId === pid) {
        // Keep the editor mounted with the attempted value for retry / Esc.
        d.renameDraft = next;
        patchPeerHeaderAndList();
        const again = $("#peer-list-slot")?.querySelector?.(`[data-peer-rename-input="${pid}"]`);
        if (again) {
          again.focus?.();
          if (typeof again.select === "function") again.select();
        }
      } else {
        patchPeerHeaderAndList();
      }
      toast(err.message, "attn");
    }
  }

  // ── Inline one-line note for added pals (faint subtext cell) ──
  async function startPeerNote(pid) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal?.open) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p) return;
    if (d.renamingPeerId === pid) {
      await commitPeerRename(pid, true);
      if (d.renamingPeerId === pid) return;
    }
    const cur = (d.data?.peers || []).find((x) => x.id === pid) || p;
    clearTimeout(d.noteBlurTimer);
    d.noteBlurTimer = 0;
    d.noteEditingId = pid;
    d.noteDraft = cur.note || "";
    d.noteBusyId = "";
    patchPeerHeaderAndList();
    focusPeerEditorInput(`[data-peer-note-input="${pid}"]`);
  }

  async function commitPeerNote(pid, save) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    if (d.noteEditingId !== pid || d.noteBusyId === pid) return;
    clearTimeout(d.noteBlurTimer);
    d.noteBlurTimer = 0;
    const slot = $("#peer-list-slot");
    const inp = slot?.querySelector?.(`[data-peer-note-input="${pid}"]`);
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const curNote = String(p?.note || "").trim();
    const next = String(inp?.value != null ? inp.value : (d.noteDraft || "")).trim();

    if (!save || next === curNote) {
      d.noteEditingId = "";
      d.noteDraft = "";
      patchPeerHeaderAndList();
      const trig = slot?.querySelector?.(`[data-peer-note="${pid}"]`);
      trig?.focus?.();
      return;
    }

    d.noteBusyId = pid;
    d.noteDraft = next;
    if (inp) inp.disabled = true;
    try {
      const res = await api(`/api/super/peers/${encodeURIComponent(pid)}`, {
        method: "PATCH",
        body: { note: next },
      });
      const pr = await fetchSuperPeers({ force: true });
      __S.peersPayload = pr;
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      if (d.noteEditingId === pid) {
        d.noteEditingId = "";
        d.noteDraft = "";
      }
      d.noteBusyId = "";
      patchPeerHeaderAndList();
      const name = res?.peer?.name || p?.name || "";
      toast(next
        ? tx("peer.noteSavedToast", "已更新「{name}」的备注", { name })
        : tx("peer.noteClearedToast", "已清除「{name}」的备注", { name }));
      if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
    } catch (err) {
      if (__S.intModalDraft !== d) return;
      d.noteBusyId = "";
      if (d.noteEditingId === pid) {
        // Keep the editor mounted with the attempted value for retry / Esc.
        d.noteDraft = next;
        patchPeerHeaderAndList();
        const again = $("#peer-list-slot")?.querySelector?.(`[data-peer-note-input="${pid}"]`);
        if (again) {
          again.focus?.();
          if (typeof again.select === "function") again.select();
        }
      } else {
        patchPeerHeaderAndList();
      }
      toast(err.message, "attn");
    }
  }

  function flushPendingStageInputs(pid) {
    const d = __S.intModalDraft;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const stage = d.pendingDraft[pid] || { name: p?.name || "", note: p?.note || "" };
    const slot = $("#peer-list-slot");
    const nameInp = slot?.querySelector?.(`[data-peer-pending-name-input="${pid}"]`);
    const noteInp = slot?.querySelector?.(`[data-peer-pending-note-input="${pid}"]`);
    if (nameInp) {
      const nv = String(nameInp.value ?? "").trim();
      // Names are required: a blank mounted value keeps the seeded/staged name.
      if (nv) stage.name = nv;
    }
    if (noteInp) stage.note = String(noteInp.value ?? "").trim();
    d.pendingDraft[pid] = stage;
    clearTimeout(d.pendingNameBlurTimer);
    d.pendingNameBlurTimer = 0;
    clearTimeout(d.pendingNoteBlurTimer);
    d.pendingNoteBlurTimer = 0;
    return stage;
  }

  function startPendingNameEdit(pid) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal?.open) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p || p.status !== "pending_incoming") return;
    if (d.pendingNoteEditingId === pid) {
      flushPendingStageInputs(pid);
      d.pendingNoteEditingId = "";
      d.pendingNoteDraft = "";
    }
    const stage = pendingStage(p);
    clearTimeout(d.pendingNameBlurTimer);
    d.pendingNameBlurTimer = 0;
    d.pendingNameEditingId = pid;
    d.pendingNameDraft = stage.name;
    patchPeerHeaderAndList();
    focusPeerEditorInput(`[data-peer-pending-name-input="${pid}"]`);
  }

  function commitPendingNameEdit(pid, save) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    if (d.pendingNameEditingId !== pid) return;
    clearTimeout(d.pendingNameBlurTimer);
    d.pendingNameBlurTimer = 0;
    const slot = $("#peer-list-slot");
    const inp = slot?.querySelector?.(`[data-peer-pending-name-input="${pid}"]`);
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const stage = p ? pendingStage(p) : (d.pendingDraft[pid] ||= { name: "", note: "" });
    const next = String(inp?.value != null ? inp.value : (d.pendingNameDraft || "")).trim();
    d.pendingNameEditingId = "";
    d.pendingNameDraft = "";
    if (save && next) {
      stage.name = next;
    } else if (save && !next) {
      // Names are required: keep the seeded/staged name and nudge the user.
      toast(tx("peer.renameEmptyToast", "备注名不能为空"), "attn");
    }
    patchPeerHeaderAndList();
    const trig = slot?.querySelector?.(`[data-peer-pending-rename="${pid}"]`);
    trig?.focus?.();
  }

  function startPendingNoteEdit(pid) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal?.open) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p || p.status !== "pending_incoming") return;
    if (d.pendingNameEditingId === pid) {
      flushPendingStageInputs(pid);
      d.pendingNameEditingId = "";
      d.pendingNameDraft = "";
    }
    const stage = pendingStage(p);
    clearTimeout(d.pendingNoteBlurTimer);
    d.pendingNoteBlurTimer = 0;
    d.pendingNoteEditingId = pid;
    d.pendingNoteDraft = stage.note;
    patchPeerHeaderAndList();
    focusPeerEditorInput(`[data-peer-pending-note-input="${pid}"]`);
  }

  function commitPendingNoteEdit(pid, save) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    if (d.pendingNoteEditingId !== pid) return;
    clearTimeout(d.pendingNoteBlurTimer);
    d.pendingNoteBlurTimer = 0;
    const slot = $("#peer-list-slot");
    const inp = slot?.querySelector?.(`[data-peer-pending-note-input="${pid}"]`);
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const stage = p ? pendingStage(p) : (d.pendingDraft[pid] ||= { name: "", note: "" });
    const next = String(inp?.value != null ? inp.value : (d.pendingNoteDraft || "")).trim();
    d.pendingNoteEditingId = "";
    d.pendingNoteDraft = "";
    if (save) stage.note = next;
    patchPeerHeaderAndList();
    const trig = slot?.querySelector?.(`[data-peer-pending-note="${pid}"]`);
    trig?.focus?.();
  }

  function collectPendingStage(pid) {
    const d = __S.intModalDraft;
    const stage = flushPendingStageInputs(pid);
    d.pendingNameEditingId = "";
    d.pendingNameDraft = "";
    d.pendingNoteEditingId = "";
    d.pendingNoteDraft = "";
    return stage;
  }

  async function runPeerApprove(pid) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const isRepairReq = !!(p && p.pending_repair === true && p.status !== "pending_incoming");
    if (!p || (p.status !== "pending_incoming" && !isRepairReq)) return;
    const stage = isRepairReq ? { name: p.name || "", note: p.note || "" } : collectPendingStage(pid);
    const mode = d.approveModes[pid] || "";
    d.busyPeerId = pid;
    patchPeerHeaderAndList();
    try {
      const body = { name: stage.name || p.name || "", note: stage.note || "" };
      if (isRepairReq) {
        delete body.name;
        delete body.note;
      }
      if (mode) body.mode = mode;
      const res = await api(`/api/super/peers/${encodeURIComponent(pid)}/approve`, {
        method: "POST",
        body,
      });
      const pr = await fetchSuperPeers({ force: true });
      __S.peersPayload = pr;
      if (__S.intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      delete d.approveModes[pid];
      delete d.pendingDraft[pid];
      d.pendingNameEditingId = "";
      d.pendingNameDraft = "";
      d.pendingNoteEditingId = "";
      d.pendingNoteDraft = "";
      d.busyPeerId = "";
      patchPeerHeaderAndList();
      const dupHint = hasSameNameRevokedDuplicateFor(res.peer, pr?.peers)
        ? tx("peer.dupNoticeToastSuffix", "（检测到同名失效旧记录，可在列表中一键清理）")
        : "";
      toast(tx("peer.approvedToast", "已通过「{name}」的狗友申请", { name: res.peer?.name || stage.name || tx("peer.short", "狗友") }) + dupHint);
      if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
    } catch (err) {
      if (__S.intModalDraft === d) { d.busyPeerId = ""; patchPeerHeaderAndList(); }
      toast(peerErrorText(err) || err.message, "attn");
    }
  }

  // ── One-line bio on the local Collie card (settings {bio}) ──
  function syncPeerBioDisplay(bio) {
    const textEl = $("#peer-bio-text");
    if (!textEl) return;
    const value = String(bio || "").trim();
    textEl.textContent = value || tx("peer.bioPlaceholder", "一句话简介（可选，告诉狗友你擅长什么）");
    textEl.classList.toggle("is-empty", !value);
  }

  function startPeerBioEdit() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal?.open) return;
    clearTimeout(d.bioBlurTimer);
    d.bioBlurTimer = 0;
    d.editingHubBio = true;
    const dispBtn = $("#peer-bio-display-btn");
    const form = $("#peer-bio-editor-form");
    const inp = $("#peer-bio-input");
    if (dispBtn) dispBtn.hidden = true;
    if (form) form.hidden = false;
    if (inp) {
      inp.value = d.data?.hub_bio || d.hubBioInput || "";
      inp.focus?.();
      if (typeof inp.select === "function") inp.select();
    }
  }

  async function commitPeerBio(save) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
    if (!d.editingHubBio || d.savingHubBio) return;
    clearTimeout(d.bioBlurTimer);
    d.bioBlurTimer = 0;
    const form = $("#peer-bio-editor-form");
    const dispBtn = $("#peer-bio-display-btn");
    const inp = $("#peer-bio-input");
    if (form) form.hidden = true;
    if (dispBtn) dispBtn.hidden = false;
    d.editingHubBio = false;
    const curBio = String(d.data?.hub_bio || d.hubBioInput || "").trim();
    const next = String(inp?.value != null ? inp.value : (d.hubBioInput || "")).trim();
    if (!save || next === curBio) {
      if (inp) inp.value = curBio;
      syncPeerBioDisplay(curBio);
      return;
    }
    d.savingHubBio = true;
    d.hubBioInput = next;
    syncPeerBioDisplay(next);
    try {
      await api("/api/super/peers/settings", { body: { bio: next } });
      const pr = await fetchSuperPeers({ force: true });
      __S.peersPayload = pr;
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      d.hubBioInput = pr.hub_bio || next;
      d.invitesByMode = {};
      cachedPeerInvite = null;
      d.savingHubBio = false;
      syncPeerBioDisplay(d.hubBioInput);
      await ensurePeerInvite(false);
      toast(next
        ? tx("peer.bioUpdatedToast", "名片简介已更新，新的狗友申请会看到它")
        : tx("peer.bioClearedToast", "已清除名片简介"));
    } catch (err) {
      if (__S.intModalDraft !== d) return;
      d.savingHubBio = false;
      d.hubBioInput = curBio;
      syncPeerBioDisplay(curBio);
      toast(err.message, "attn");
    }
  }

  function switchPeerTab(next) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers") return;
    if (next !== "friends" && next !== "card" && next !== "add") return;
    const prev = d.tab;
    const prevIdx = PEER_TAB_ORDER.indexOf(prev);
    const nextIdx = PEER_TAB_ORDER.indexOf(next);
    const dir = nextIdx >= prevIdx ? 1 : -1;
    const didChange = prev !== next;
    hidePeerPopovers({ instant: true });
    stopPeerCameraScan();
    if (peerPanelAnim) {
      try { peerPanelAnim.cancel(); } catch {}
      peerPanelAnim = null;
    }
    d.tab = next;
    // Leaving the friends list abandons any in-flight inline rename editor.
    clearTimeout(d.renameBlurTimer);
    d.renameBlurTimer = 0;
    d.renamingPeerId = "";
    d.renameDraft = "";
    clearTimeout(d.noteBlurTimer);
    d.noteBlurTimer = 0;
    d.noteEditingId = "";
    d.noteDraft = "";
    d.noteBusyId = "";
    clearTimeout(d.pendingNameBlurTimer);
    d.pendingNameBlurTimer = 0;
    d.pendingNameEditingId = "";
    d.pendingNameDraft = "";
    clearTimeout(d.pendingNoteBlurTimer);
    d.pendingNoteBlurTimer = 0;
    d.pendingNoteEditingId = "";
    d.pendingNoteDraft = "";
    d.pairErr = "";
    syncPeerModalTabs();
    $("#int-modal-body").scrollTop = 0;
    if (next === "friends") patchPeerHeaderAndList();
    else if (next === "card") { patchPeerQRCard(); patchPeerCardAvatar(); patchPeerNameGuidance(); ensurePeerInvite(false); }
    else if (next === "add") patchPeerScanPanel();
    syncPeerTabInk({ animate: didChange });

    const activePanel = $(`#peer-panel-${next}`);
    if (didChange && activePanel && !prefersPeerReducedMotion() && typeof activePanel.animate === "function") {
      peerPanelAnim = activePanel.animate(
        [
          { opacity: 0, transform: `translate3d(${dir * 4}px, 0, 0)` },
          { opacity: 1, transform: "translate3d(0, 0, 0)" },
        ],
        {
          duration: 155,
          easing: "cubic-bezier(0.22, 1, 0.36, 1)",
        }
      );
      peerPanelAnim.onfinish = () => { peerPanelAnim = null; };
      peerPanelAnim.oncancel = () => { peerPanelAnim = null; };
    }
  }

  function renderPeerModal() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !intModal) return;
    const data = d.data || { hub_id: "", hub_name: tx("peer.myCollie", "我的 Collie"), enabled: true, addrs: [], peers: [], blocklist: [] };
    const peers = Array.isArray(data.peers) ? data.peers : [];
    const pendingInCnt = peers.filter((x) => x.status === "pending_incoming").length;

    bindPeerPopoverGlobals();

    $("#int-modal-title").textContent = tx("peer.title", "Collie 的好狗友");
    if (!d._mounted || d._mountedLang !== curLang()) {
      d._mounted = true;
      d._mountedLang = curLang();
      $("#int-modal-icon").innerHTML = INT_ICONS.peers;
      $("#int-modal-title").textContent = tx("peer.title", "Collie 的好狗友");
      $("#int-modal-sub").textContent = "";
      $("#int-modal-state").innerHTML = "";

      const tabsEl = $("#int-modal-tabs");
      if (tabsEl) {
        tabsEl.hidden = false;
        tabsEl.classList?.remove("has-ink", "is-ink-anim");
        tabsEl.setAttribute("role", "tablist");
        tabsEl.setAttribute("focusgroup", "tablist nomemory");
        tabsEl.setAttribute("aria-label", tx("peer.tabsAria", "Collie 的好狗友视图"));
        tabsEl.innerHTML = `
          <button type="button" role="tab" id="peer-tab-friends" data-peer-tab="friends" aria-controls="peer-panel-friends" aria-selected="${d.tab === "friends"}" ${d.tab === "friends" ? "focusgroupstart" : ""}>
            <span>${esc(tx("peer.tabFriends", "狗友"))}</span>
            <span class="pm-tab-count" id="peer-tab-friends-cnt" ${peers.length === 0 || pendingInCnt > 0 ? "hidden" : ""}>${peers.length}</span>
            <span class="pm-tab-pending-pill" id="peer-tab-pending-badge" title="${esc(tx("peer.tabPendingTitle", "待审批申请"))}" ${pendingInCnt ? "" : "hidden"}>${pendingInCnt || ""}</span>
          </button>
          <button type="button" role="tab" id="peer-tab-card" data-peer-tab="card" aria-controls="peer-panel-card" aria-selected="${d.tab === "card"}" ${d.tab === "card" ? "focusgroupstart" : ""}>
            <span>${esc(tx("peer.tabCard", "Collie 名片"))}</span>
          </button>
          <button type="button" role="tab" id="peer-tab-add" data-peer-tab="add" aria-controls="peer-panel-add" aria-selected="${d.tab === "add"}" ${d.tab === "add" ? "focusgroupstart" : ""}>
            <span>${esc(tx("peer.tabAdd", "添加狗友"))}</span>
          </button>
          <span class="pm-tab-ink" id="peer-tab-ink" aria-hidden="true"></span>`;
        if (peerTabResizeObserver) {
          try { peerTabResizeObserver.disconnect(); } catch {}
          peerTabResizeObserver = null;
        }
        if (typeof ResizeObserver === "function") {
          peerTabResizeObserver = new ResizeObserver(() => syncPeerTabInk({ animate: false }));
          try { peerTabResizeObserver.observe(tabsEl); } catch {}
        }
        if (document.fonts?.ready) {
          const bindFontsReady = () => {
            if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
            try {
              document.fonts.ready.then(() => {
                if (intModal?.open && __S.intModalKind === "peers" && __S.intModalDraft === d) {
                  syncPeerTabInk({ animate: false });
                }
              }).catch(() => {});
            } catch {}
          };
          if (typeof requestAnimationFrame === "function") requestAnimationFrame(bindFontsReady);
          else bindFontsReady();
        }
      }

      $("#int-modal-body").innerHTML = `
        <div class="pm-panel" id="peer-panel-friends" role="tabpanel" aria-labelledby="peer-tab-friends" ${!d.historyPeerId && d.tab === "friends" ? "" : "hidden"}>
          <div class="pm-panel-pad" id="peer-list-slot"></div>
        </div>
        <div class="pm-panel is-history" id="peer-panel-history" role="region" aria-labelledby="int-modal-title" ${d.historyPeerId ? "" : "hidden"}>
          <div class="pm-hist-shell" id="peer-history-slot"></div>
        </div>
        <div class="pm-panel" id="peer-panel-card" role="tabpanel" aria-labelledby="peer-tab-card" ${!d.historyPeerId && d.tab === "card" ? "" : "hidden"}>
          <div class="pm-panel-pad is-card">
            <section class="pm-card-hero" aria-label="${esc(tx("peer.cardHeroAria", "Collie 名片"))}">
              <div class="pm-qr-plate" id="peer-qr-plate" aria-label="${esc(tx("peer.qrPlateAria", "Collie 名片二维码"))}"></div>
              <div class="pm-card-info">
                <div class="pm-inline-name-row">
                  <button type="button" class="pm-inline-name-btn" id="peer-name-display-btn" title="${esc(tx("peer.editNameTitle", "点击修改名片昵称"))}">
                    <span class="pm-inline-name-text" id="peer-hub-name-text">${esc(data.hub_name || tx("peer.myCollie", "我的 Collie"))}</span>
                    <svg class="pm-inline-name-pencil" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>
                  </button>
                  <form class="pm-inline-name-editor" id="peer-name-editor-form" hidden>
                    <input type="text" class="pm-inline-name-input" id="peer-hub-name" maxlength="40" aria-label="${esc(tx("peer.nameInputAria", "名片昵称"))}" placeholder="${esc(tx("peer.nameInputPlaceholder", "输入 Collie 昵称"))}" value="${esc(d.hubNameInput)}">
                    <button type="submit" class="icon-btn" id="peer-hub-name-save" aria-label="${esc(tx("peer.saveNameAria", "保存昵称"))}" title="${esc(tx("peer.saveNameTitle", "保存 (Enter)"))}">
                      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 13l4 4L19 7"/></svg>
                    </button>
                  </form>
                </div>
                <button type="button" class="pm-name-hint" id="peer-name-hint" hidden>
                  <svg class="pm-name-hint-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M9 18h6"/><path d="M10 21h4"/><path d="M12 3a6 6 0 0 0-3.6 10.8c.6.5 1 1.2 1.1 2h5c.1-.8.5-1.5 1.1-2A6 6 0 0 0 12 3Z"/></svg>
                  <span class="pm-name-hint-txt">${esc(tx("peer.nameHint", "建议填一个好认的名字，方便狗友认出你"))}</span>
                  <span class="pm-name-hint-cta">${esc(tx("peer.nameHintCta", "去填写"))}</span>
                </button>
                <div class="pm-bio-row">
                  <button type="button" class="pm-bio-display-btn" id="peer-bio-display-btn" title="${esc(tx("peer.bioEditTitle", "点击修改一句话简介"))}" aria-label="${esc(tx("peer.bioEditTitle", "点击修改一句话简介"))}">
                    <span class="pm-bio-text${data.hub_bio ? "" : " is-empty"}" id="peer-bio-text">${esc(data.hub_bio || tx("peer.bioPlaceholder", "一句话简介（可选，告诉狗友你擅长什么）"))}</span>${PEER_BIO_PENCIL_SVG}
                  </button>
                  <form class="pm-bio-editor" id="peer-bio-editor-form" hidden>
                    <input type="text" class="pm-bio-input" id="peer-bio-input" maxlength="80" autocomplete="off" spellcheck="false" aria-label="${esc(tx("peer.bioInputAria", "一句话简介"))}" placeholder="${esc(tx("peer.bioPlaceholder", "一句话简介（可选，告诉狗友你擅长什么）"))}" value="${esc(d.hubBioInput)}">
                    <button type="submit" class="icon-btn" id="peer-bio-save" aria-label="${esc(tx("peer.saveBioAria", "保存简介"))}" title="${esc(tx("peer.saveBioTitle", "保存 (Enter)"))}">
                      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 13l4 4L19 7"/></svg>
                    </button>
                  </form>
                </div>
                <p class="pm-card-desc">${esc(tx("peer.cardDescShort", "扫码或点链接发起申请，经你同意后接通。"))}</p>
                <p class="pm-card-err" id="peer-card-err" role="alert" hidden></p>
                <div class="pm-card-cta-row">
                  <button type="button" class="btn primary" id="peer-copy-invite" disabled>
                    <svg id="peer-copy-invite-ico" viewBox="0 0 24 24" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                    <span id="peer-copy-invite-lbl">${esc(tx("peer.copyInviteBtn", "复制邀请链接"))}</span>
                  </button>
                  <button type="button" class="pm-link-quiet" data-peer-goto-prefs>
                    <span>${esc(tx("peer.prefsLink", "个性设置"))}</span>
                    <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 6l6 6-6 6"/></svg>
                  </button>
                </div>
              </div>
            </section>

            <div class="pm-setting-row first">
              <div class="pm-setting-copy">
                <div class="pm-setting-label">${esc(tx("peer.defaultModeLabel", "新狗友默认接待"))}</div>
                <div class="pm-setting-sub">${esc(tx("peer.defaultModeSub", "狗友来信时的默认处理方式"))}</div>
              </div>
              <button type="button" class="pm-pick" id="peer-default-mode-btn" aria-haspopup="menu" aria-expanded="false" data-peer-mode-target="default">
                <span class="pm-pick-txt" id="peer-default-mode-label">${esc(peerModeInfo(d.genMode).label)}</span>
                <svg class="pm-pick-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>
              </button>
            </div>

            <details class="pm-fold" id="peer-adv-details">
              <summary>${esc(tx("peer.advSummary", "连接与高级详情"))}</summary>
              <div class="pm-adv-box">
                <div class="pm-adv-row">
                  <span class="pm-adv-k">${esc(tx("peer.advAddrs", "直连地址"))}</span>
                  <div class="pm-adv-v">
                    <span class="pm-adv-code" id="peer-adv-addrs">-</span>
                    <button type="button" class="pm-text-act" id="peer-adv-copy-addrs">${esc(tx("common.copy", "复制"))}</button>
                  </div>
                </div>
                <div class="pm-adv-row">
                  <span class="pm-adv-k">${esc(tx("peer.advCode", "邀请码"))}</span>
                  <div class="pm-adv-v">
                    <span class="pm-adv-code" id="peer-adv-code">-</span>
                    <button type="button" class="pm-text-act" id="peer-adv-copy-code">${esc(tx("common.copy", "复制"))}</button>
                  </div>
                </div>
                <div class="pm-adv-row">
                  <span class="pm-adv-k">${esc(tx("peer.advCmd", "对话口令"))}</span>
                  <div class="pm-adv-v">
                    <span class="pm-adv-code" id="peer-adv-cmd">-</span>
                    <button type="button" class="pm-text-act" id="peer-adv-copy-cmd">${esc(tx("common.copy", "复制"))}</button>
                  </div>
                </div>
                <div class="pm-adv-row">
                  <span class="pm-adv-k">${esc(tx("peer.advHubId", "本机标识"))}</span>
                  <div class="pm-adv-v">
                    <span class="pm-adv-code" id="peer-adv-hub-id">${esc(data.hub_id || "-")}</span>
                  </div>
                </div>
                <div class="pm-adv-row">
                  <span class="pm-adv-k">${esc(tx("peer.advMigrate", "换机同步"))}</span>
                  <div class="pm-adv-v">
                    <button type="button" class="pm-text-act" id="peer-migrate-btn">${esc(Number(data.pending_rebind_count || 0) > 0 ? tx("peer.migrateRetryBtn", "重试未送达 ({n})", { n: Number(data.pending_rebind_count || 0) }) : tx("peer.migrateBtn", "同步新地址给狗友"))}</button>
                  </div>
                </div>
                <div class="pm-reset-confirm" id="peer-migrate-receipt" role="status" hidden></div>
                <div class="pm-adv-row">
                  <span class="pm-adv-k">${esc(tx("peer.advSecret", "名片密钥"))}</span>
                  <div class="pm-adv-v">
                    <button type="button" class="pm-text-act" id="peer-reset-ask">${esc(tx("peer.resetBtn", "重置名片"))}</button>
                  </div>
                </div>
                <div class="pm-reset-confirm" id="peer-reset-confirm" hidden>
                  <span>${esc(tx("peer.resetWarn", "旧二维码与链接将立即失效，不影响已配对狗友。"))}</span>
                  <div class="pm-inline-confirm-btns">
                    <button type="button" class="pm-text-act" id="peer-reset-cancel">${esc(tx("common.cancel", "取消"))}</button>
                    <button type="button" class="pm-text-act is-danger" id="peer-reset-do">${esc(tx("peer.resetConfirmBtn", "确认重置"))}</button>
                  </div>
                </div>
              </div>
            </details>
          </div>
        </div>
        <div class="pm-panel" id="peer-panel-add" role="tabpanel" aria-labelledby="peer-tab-add" ${d.tab === "add" ? "" : "hidden"}>
          <div class="pm-panel-pad is-add">
            <div class="pm-add-block">
              <div id="peer-add-input-wrap">
                <div class="pm-field-head">
                  <label class="pm-field-label" for="peer-paste-input">${esc(tx("peer.addInputLabel", "邀请链接或邀请码"))}</label>
                  <div class="pm-scan-inline">
                    <button type="button" class="pm-scan-link" id="peer-scan-toggle">
                      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 8V6a2 2 0 0 1 2-2h2M16 4h2a2 2 0 0 1 2 2v2M20 16v2a2 2 0 0 1-2 2h-2M8 20H6a2 2 0 0 1-2-2v-2"/><path d="M8 12h8"/></svg>
                      <span id="peer-scan-toggle-lbl">${esc(tx("peer.scanStart", "扫码"))}</span>
                    </button>
                    <button type="button" class="pm-scan-link" id="peer-scan-img-btn">
                      <svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="8.5" cy="9.5" r="1.5"/><path d="m21 15-4.5-4.5a1.5 1.5 0 0 0-2.1 0L6 19"/></svg>
                      <span>${esc(tx("peer.addImgBtn", "识别图片"))}</span>
                    </button>
                    <input id="peer-scan-file" type="file" accept="image/*" class="visually-hidden">
                    <input id="peer-scan-capture" type="file" accept="image/*" capture="environment" class="visually-hidden">
                  </div>
                </div>
                <div id="peer-scan-stage-slot" hidden></div>
                <div class="pm-scan-note" id="peer-scan-note-slot" role="status" hidden></div>
                <div class="pm-paste-box">
                  <textarea id="peer-paste-input" class="pm-paste-area" rows="2" autocorrect="off" autocapitalize="none" spellcheck="false" placeholder="${esc(tx("peer.addPlaceholder", "粘贴狗友分享的邀请链接、整段文案或邀请码"))}">${esc(d.pasteRaw)}</textarea>
                  <button type="button" class="pm-paste-btn" id="peer-paste-btn" title="${esc(tx("peer.pasteTitle", "从剪贴板粘贴邀请码"))}">
                    <span>${esc(tx("peer.pasteBtn", "粘贴"))}</span>
                  </button>
                </div>
              </div>

              <div class="pm-parsed-card" id="peer-scan-parsed-slot" hidden></div>
              <div class="pm-parsed-card is-err" id="peer-pair-err-slot" role="alert" hidden></div>

              <div>
                <div class="pm-setting-row" style="padding-top:4px">
                  <div class="pm-setting-copy">
                    <label class="pm-setting-label" for="peer-pair-name">${esc(tx("peer.aliasLabel", "备注名"))}</label>
                    <div class="pm-setting-sub">${esc(tx("peer.aliasSub", "可选，留空自动使用对方昵称"))}</div>
                  </div>
                  <input type="text" id="peer-pair-name" class="pm-compact-input" maxlength="40" value="${esc(d.pairName)}" placeholder="${esc(tx("peer.aliasPlaceholder", "例如：周远的 Collie"))}">
                </div>
                <div class="pm-setting-row last">
                  <div class="pm-setting-copy">
                    <div class="pm-setting-label">${esc(tx("peer.theirModeLabel", "对它的接待方式"))}</div>
                    <div class="pm-setting-sub">${esc(tx("peer.theirModeSub", "配对通过后生效，随时可调整"))}</div>
                  </div>
                  <button type="button" class="pm-pick" id="peer-add-mode-btn" aria-haspopup="menu" aria-expanded="false" data-peer-mode-target="add">
                    <span class="pm-pick-txt" id="peer-add-mode-label">${esc(peerModeInfo(d.pairMode).label)}</span>
                    <svg class="pm-pick-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>
                  </button>
                </div>
              </div>

              <div class="pm-add-foot">
                <span class="pm-add-foot-note">${esc(tx("peer.addFootNote", "须对方点「通过」才正式接通"))}</span>
                <button type="button" class="btn primary" id="peer-pair-submit" disabled>${esc(tx("peer.sendReqBtn", "发送狗友申请"))}</button>
              </div>
            </div>
          </div>
        </div>`;

      $("#int-modal-foot").innerHTML = "";
      bindPeerModalStaticEvents();
    }

    syncPeerModalTabs();
    if (d.tab === "friends") patchPeerHeaderAndList();
    else {
      syncPeerTabBadges();
      if (d.tab === "card") { patchPeerQRCard(); patchPeerCardAvatar(); patchPeerNameGuidance(); }
      else if (d.tab === "add") patchPeerScanPanel();
    }
    if (intModal.open) schedulePeerTabInk({ animate: false, preferObserver: true });
  }

  function patchPeerNameGuidance() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers") return;
    const auto = d.data?.name_auto === true;
    const hint = $("#peer-name-hint");
    if (hint) hint.hidden = !auto;
    document.querySelector(".pm-inline-name-row")?.classList.toggle("is-name-unconfirmed", auto);
  }

  // nudgePeerNameHint replays the amber attention animation on the hint.
  function nudgePeerNameHint() {
    const hint = $("#peer-name-hint");
    if (!hint) return;
    hint.classList.remove("is-nudge");
    void hint.offsetWidth;
    hint.classList.add("is-nudge");
  }

