  function bindPeerModalStaticEvents() {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers") return;

    // Single-level 3-tab switching + keyboard arrows
    const tabs = [...intModal.querySelectorAll("[data-peer-tab]")];
    tabs.forEach((btn, idx) => {
      btn.addEventListener("click", () => {
        const next = btn.dataset.peerTab;
        if (next === d.tab) return;
        switchPeerTab(next);
      });
      btn.addEventListener("keydown", (ev) => {
        if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(ev.key)) return;
        ev.preventDefault();
        const nextIdx = ev.key === "Home" ? 0
          : ev.key === "End" ? tabs.length - 1
          : (idx + (ev.key === "ArrowRight" ? 1 : -1) + tabs.length) % tabs.length;
        const target = tabs[nextIdx];
        if (!target) return;
        switchPeerTab(target.dataset.peerTab);
        target.focus();
      });
    });

    // #t17085 quick entry: card avatar/name personalization lives in Settings.
    $("#int-modal-body [data-peer-goto-prefs]")?.addEventListener("click", async () => {
      try { await closeIntModal("cancel"); } catch {}
      if (__S.mobDrawerOpen && typeof navigateFromMobileDrawer === "function") {
        navigateFromMobileDrawer("#/prefs");
        return;
      }
      if (location.hash !== "#/prefs") location.hash = "#/prefs";
      else route();
    });

    // Inline nickname editing (click -> input -> Enter / blur auto-save, Esc cancel)
    let nameBlurTimer = 0;
    const openNameEditor = () => {
      const dispBtn = $("#peer-name-display-btn");
      const form = $("#peer-name-editor-form");
      const inp = $("#peer-hub-name");
      if (!dispBtn || !form || !inp) return;
      d.editingHubName = true;
      dispBtn.hidden = true;
      form.hidden = false;
      inp.value = d.data?.hub_name || d.hubNameInput || "";
      inp.focus();
      inp.select?.();
    };
    const commitNameEditor = async (save) => {
      clearTimeout(nameBlurTimer);
      nameBlurTimer = 0;
      const form = $("#peer-name-editor-form");
      const dispBtn = $("#peer-name-display-btn");
      const inp = $("#peer-hub-name");
      if (!form || form.hidden || d.savingHubName) return;
      const curName = String(d.data?.hub_name || "").trim();
      const next = String(inp?.value || "").trim();
      form.hidden = true;
      if (dispBtn) dispBtn.hidden = false;
      d.editingHubName = false;
      const nameUnconfirmed = d.data?.name_auto === true;
      if (!save || !next) {
        if (inp) inp.value = curName;
        return;
      }
      if (next === curName && !nameUnconfirmed) {
        if (inp) inp.value = curName;
        return;
      }
      d.savingHubName = true;
      d.hubNameInput = next;
      setText($("#peer-hub-name-text"), next);
      try {
        await api("/api/super/peers/settings", { body: { hub_name: next } });
        const pr = await fetchSuperPeers({ force: true });
        __S.peersPayload = pr;
        if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
        d.data = pr;
        d._dataSig = peerDataSig(pr);
        d.hubNameInput = pr.hub_name || next;
        d.invitesByMode = {};
        cachedPeerInvite = null;
        d.savingHubName = false;
        patchPeerNameGuidance();
        await ensurePeerInvite(false);
        toast(tx("peer.nameUpdatedToast", "已更新名片昵称并刷新二维码"));
      } catch (err) {
        d.savingHubName = false;
        if (__S.intModalDraft === d) patchPeerQRCard();
        toast(err.message, "attn");
      }
    };

    const nameInput = $("#peer-hub-name");
    const nameIme = trackIME(nameInput);
    $("#peer-name-display-btn")?.addEventListener("click", openNameEditor);
    $("#peer-name-hint")?.addEventListener("click", openNameEditor);
    $("#peer-name-editor-form")?.addEventListener("submit", (ev) => {
      ev.preventDefault();
      if (isIMEComposing(ev, nameIme)) return;
      commitNameEditor(true);
    });
    $("#peer-hub-name-save")?.addEventListener("mousedown", (ev) => {
      // Prevent blur from firing before submit button click.
      ev.preventDefault();
    });
    nameInput?.addEventListener("input", (ev) => { d.hubNameInput = ev.target.value; });
    nameInput?.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        ev.stopPropagation();
        commitNameEditor(false);
        $("#peer-name-display-btn")?.focus();
        return;
      }
      if (ev.key === "Enter" && (isIMEComposing(ev, nameIme) || isPostCompositionSafariEnter(ev, nameIme))) {
        ev.preventDefault();
      }
    });
    nameInput?.addEventListener("blur", () => {
      clearTimeout(nameBlurTimer);
      nameBlurTimer = setTimeout(() => { commitNameEditor(true); }, 80);
    });

    const bioInput = $("#peer-bio-input");
    const bioIme = trackIME(bioInput);
    $("#peer-bio-display-btn")?.addEventListener("click", startPeerBioEdit);
    $("#peer-bio-editor-form")?.addEventListener("submit", (ev) => {
      ev.preventDefault();
      if (isIMEComposing(ev, bioIme)) return;
      commitPeerBio(true);
    });
    $("#peer-bio-save")?.addEventListener("mousedown", (ev) => {
      // Prevent blur from firing before the submit button click.
      ev.preventDefault();
    });
    bioInput?.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        ev.stopPropagation();
        commitPeerBio(false);
        $("#peer-bio-display-btn")?.focus();
        return;
      }
      if (ev.key === "Enter" && (isIMEComposing(ev, bioIme) || isPostCompositionSafariEnter(ev, bioIme))) {
        ev.preventDefault();
      }
    });
    bioInput?.addEventListener("blur", () => {
      clearTimeout(d.bioBlurTimer);
      d.bioBlurTimer = setTimeout(() => { commitPeerBio(true); }, 80);
    });

    const guardLoopbackCard = () => {
      if (!peerCardLoopbackOnly(d)) return false;
      toast(tx("peer.loopbackOnlyGenErr", "当前 Hub 只有回环地址，无法生成可跨机使用的名片。请先配置可达的局域网或公网地址后再试。"), "attn");
      return true;
    };

    // Primary CTA: copy invite link
    $("#peer-copy-invite")?.addEventListener("click", async () => {
      if (guardLoopbackCard()) return;
      if (!d.invite?.invite_code) return;
      if (d.data?.name_auto === true) {
        openNameEditor();
        nudgePeerNameHint();
        toast(tx("peer.nameGuideToast", "先填个好认的名字吧，狗友更容易认出你"));
        return;
      }
      const share = peerShareText(d.invite, d.data?.hub_name || tx("peer.myCollie", "我的 Collie"));
      const ok = await copyText(share);
      if (!ok) {
        toast(tx("peer.copyInviteFail", "复制失败，请展开下方高级详情手动复制邀请码"), "attn");
        return;
      }
      toast(tx("peer.copyInviteOk", "已复制邀请链接，发给狗友即可申请"));
      const lbl = $("#peer-copy-invite-lbl");
      const ico = $("#peer-copy-invite-ico");
      if (lbl) setText(lbl, tx("peer.copiedInviteBtn", "已复制链接"));
      if (ico) ico.innerHTML = `<path d="M5 13l4 4L19 7"/>`;
      clearTimeout(peerCopyBtnTimer);
      peerCopyBtnTimer = setTimeout(() => {
        if (!intModal?.open || __S.intModalKind !== "peers") return;
        const l = $("#peer-copy-invite-lbl");
        const i = $("#peer-copy-invite-ico");
        if (l) setText(l, tx("peer.copyInviteBtn", "复制邀请链接"));
        if (i) i.innerHTML = `<rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>`;
      }, 1800);
    });

    // Advanced details copy & two-step reset card confirmation
    $("#peer-adv-copy-addrs")?.addEventListener("click", async () => {
      if (guardLoopbackCard()) return;
      const addrs = (d.invite?.addrs?.length ? d.invite.addrs : d.data?.addrs) || [];
      if (!addrs.length) return;
      const ok = await copyText(addrs.map((a) => String(a).replace(/^https?:\/\//, "")).join(" · "));
      toast(ok ? tx("peer.copiedAddrs", "已复制直连地址") : tx("common.copyFailed", "复制失败"), ok ? undefined : "attn");
    });
    $("#peer-adv-copy-code")?.addEventListener("click", async () => {
      if (guardLoopbackCard()) return;
      if (!d.invite?.invite_code) return;
      if (d.data?.name_auto === true) {
        openNameEditor();
        nudgePeerNameHint();
        toast(tx("peer.nameGuideToast", "先填个好认的名字吧，狗友更容易认出你"));
        return;
      }
      const ok = await copyText(d.invite.invite_code);
      toast(ok ? tx("peer.copiedCode", "已复制邀请码") : tx("common.copyFailed", "复制失败"), ok ? undefined : "attn");
    });
    $("#peer-adv-copy-cmd")?.addEventListener("click", async () => {
      if (guardLoopbackCard()) return;
      const cmdTxt = peerCommandText(d.invite);
      if (!cmdTxt) return;
      if (d.data?.name_auto === true) {
        openNameEditor();
        nudgePeerNameHint();
        toast(tx("peer.nameGuideToast", "先填个好认的名字吧，狗友更容易认出你"));
        return;
      }
      const ok = await copyText(cmdTxt);
      toast(ok ? tx("peer.copiedCmd", "已复制给 Collie 的口令") : tx("common.copyFailed", "复制失败"), ok ? undefined : "attn");
    });
    $("#peer-migrate-btn")?.addEventListener("click", async () => {
      if (d.migrateBusy) return;
      if (guardLoopbackCard()) return;
      const retry = Number(d.data?.pending_rebind_count || 0) > 0;
      d.migrateBusy = true;
      patchPeerQRCard();
      try {
        const res = await api("/api/super/peers/migrate", { body: retry ? { retry: true } : {} });
        if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
        const nextPending = Number(res?.pending_rebind_count || 0);
        if (d.data) d.data.pending_rebind_count = nextPending;
        if (__S.peersPayload) __S.peersPayload.pending_rebind_count = nextPending;
        d.migrateReceipt = formatPeerMigrateReceipt(res);
        const manualItem = (Array.isArray(res?.results) ? res.results : []).find((x) => x && (x.status === "manual_required" || x.status === "unsupported_remote") && x.hint);
        d.migrateManualHint = manualItem?.hint ? String(manualItem.hint) : "";
        refreshPeerModalData({ force: true });
      } catch (err) {
        if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
        const msg = peerErrorText(err) || err?.message || tx("peer.migrateErr", "同步新地址失败，请稍后重试");
        d.migrateReceipt = msg;
        d.migrateManualHint = "";
        toast(msg, "attn");
      } finally {
        d.migrateBusy = false;
        if (intModal?.open && __S.intModalKind === "peers" && __S.intModalDraft === d) patchPeerQRCard();
      }
    });
    $("#peer-reset-ask")?.addEventListener("click", () => {
      d.resetConfirm = true;
      patchPeerQRCard();
    });
    $("#peer-reset-cancel")?.addEventListener("click", () => {
      d.resetConfirm = false;
      patchPeerQRCard();
    });
    $("#peer-reset-do")?.addEventListener("click", () => {
      if (guardLoopbackCard()) return;
      ensurePeerInvite(true);
    });

    // Default reception & Add Friend reception custom popover triggers
    bindPeerPopoverTrigger($("#peer-default-mode-btn"), "#peer-mode-popover", () => {
      d.activeModeTarget = { kind: "default", triggerEl: $("#peer-default-mode-btn") };
      populatePeerModePopover(d.activeModeTarget);
    });
    bindPeerPopoverTrigger($("#peer-add-mode-btn"), "#peer-mode-popover", () => {
      d.activeModeTarget = { kind: "add", triggerEl: $("#peer-add-mode-btn") };
      populatePeerModePopover(d.activeModeTarget);
    });

    // Add Friend scan / image decode / paste / submit
    $("#peer-scan-toggle")?.addEventListener("click", () => {
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
      if (!isPeerSecureContext()) {
        if (isPeerMobileClient()) {
          d.scanNote = "";
          patchPeerScanPanel();
          $("#peer-scan-capture")?.click();
        }
        return;
      }
      if (d.scanning) {
        stopPeerCameraScan();
        patchPeerScanPanel();
      } else {
        startPeerCameraScan();
      }
    });
    $("#peer-scan-img-btn")?.addEventListener("click", () => $("#peer-scan-file")?.click());
    const onPeerScanFileChange = (ev) => {
      const f = ev.target.files?.[0];
      ev.target.value = "";
      if (f) decodePeerQRImage(f);
    };
    $("#peer-scan-file")?.addEventListener("change", onPeerScanFileChange);
    $("#peer-scan-capture")?.addEventListener("change", onPeerScanFileChange);

    const applyPeerPasteRaw = (raw) => {
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return null;
      d.pasteRaw = String(raw ?? "");
      d.pairErr = "";
      d.scanNote = "";
      const parsed = parsePeerInviteClient(d.pasteRaw, d.data?.hub_id);
      if (parsed?.ok && !d.pairName.trim() && parsed.payload?.hub_name) {
        d.pairName = parsed.payload.hub_name;
      }
      patchPeerScanPanel();
      return parsed;
    };

    const pastePeerFromClipboard = async () => {
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
      const focusFallback = (note, toastMsg) => {
        d.scanNote = note;
        patchPeerScanPanel();
        const inp = $("#peer-paste-input");
        if (inp) {
          inp.focus();
          try { inp.select?.(); } catch {}
        }
        toast(toastMsg);
      };
      if (typeof navigator === "undefined" || typeof navigator.clipboard?.readText !== "function") {
        focusFallback(tx("peer.pasteUnsupportedNote", "当前浏览器不支持一键读取剪贴板，请长按下方输入框粘贴"), tx("peer.pasteUnsupportedToast", "请长按输入框粘贴邀请码"));
        return;
      }
      try {
        const raw = await navigator.clipboard.readText();
        if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
        const text = String(raw || "").trim();
        if (!text) {
          focusFallback(tx("peer.pasteEmptyNote", "剪贴板为空，请先复制狗友的邀请链接或邀请码"), tx("peer.pasteEmptyToast", "剪贴板为空，请先复制邀请码"));
          return;
        }
        const parsed = applyPeerPasteRaw(text);
        if (parsed?.ok) {
          toast(tx("peer.pasteParsedToast", "已粘贴并识别「{name}」的名片", { name: parsed.payload.hub_name || parsed.payload.hub_id }));
        } else if (parsed?.error) {
          $("#peer-paste-input")?.focus();
        }
      } catch {
        if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
        focusFallback(tx("peer.pasteDeniedNote", "未获取剪贴板权限，请长按下方输入框粘贴"), tx("peer.pasteUnsupportedToast", "请长按输入框粘贴邀请码"));
      }
    };

    $("#peer-paste-btn")?.addEventListener("click", pastePeerFromClipboard);

    $("#peer-paste-input")?.addEventListener("input", (ev) => {
      if (ev.isComposing) {
        d.pasteRaw = ev.target.value;
        d.pairErr = "";
        return;
      }
      applyPeerPasteRaw(ev.target.value);
    });
    $("#peer-pair-name")?.addEventListener("input", (ev) => { d.pairName = ev.target.value; });

    $("#peer-pair-submit")?.addEventListener("click", async () => {
      const parsed = parsePeerInviteClient(d.pasteRaw, d.data?.hub_id);
      if (!parsed?.ok) return;
      d.pairing = true;
      d.pairErr = "";
      patchPeerScanPanel();
      try {
        const res = await api("/api/super/peers/pair", {
          body: { invite_code: parsed.inviteCode || d.pasteRaw.trim(), name: d.pairName.trim(), mode: d.pairModeTouched ? d.pairMode : "" },
        });
        const pr = await fetchSuperPeers({ force: true });
        __S.peersPayload = pr;
        if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
        d.data = pr;
        d._dataSig = peerDataSig(pr);
        d.pairing = false;
        d.pasteRaw = "";
        d.pairName = "";
        d.pairModeTouched = false;
        d.fromInviteLink = false;
        switchPeerTab("friends");
        patchPeerScanPanel();
        const dupHint = hasSameNameRevokedDuplicateFor(res.peer, pr?.peers)
          ? tx("peer.dupNoticeToastSuffix", "（检测到同名失效旧记录，可在列表中一键清理）")
          : "";
        toast((res.pending
          ? tx("peer.sentReqToast", "已向「{name}」发送狗友申请", { name: res.peer?.name || tx("peer.short", "狗友") })
          : tx("peer.pairedToast", "已与「{name}」完成双向直连配对", { name: res.peer?.name || tx("peer.short", "狗友") })) + dupHint);
        if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
      } catch (err) {
        if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
        d.pairing = false;
        d.pairErr = peerErrorText(err) || err.message;
        patchPeerScanPanel();
      }
    });
  }

  function bindPeerInlineFormKeys(form, inp, onSave, onCancel) {
    const ime = trackIME(inp);
    form.addEventListener("submit", (ev) => {
      ev.preventDefault();
      if (isIMEComposing(ev, ime)) return;
      onSave();
    });
    inp?.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        ev.stopPropagation();
        onCancel();
        return;
      }
      if (ev.key === "Enter" && (isIMEComposing(ev, ime) || isPostCompositionSafariEnter(ev, ime))) {
        ev.preventDefault();
      }
    });
  }

  function bindPeerListEvents(slot) {
    const d = __S.intModalDraft;
    if (!d || __S.intModalKind !== "peers" || !slot) return;

    slot.querySelectorAll("[data-peer-jump-tab]").forEach((btn) => {
      btn.addEventListener("click", () => switchPeerTab(btn.dataset.peerJumpTab));
    });

    slot.querySelectorAll("[data-peer-history]").forEach((btn) => {
      btn.addEventListener("click", () => enterPeerHistory(btn.dataset.peerHistory, { fallbackName: btn.dataset.peerName || "" }));
    });
    slot.querySelectorAll("[data-peer-row-history]").forEach((row) => {
      row.addEventListener("click", (ev) => {
        if (ev.target?.closest?.("button, input, form, a, .pm-friend-controls, .pm-addr-drawer, .pm-inline-confirm, .pm-dup-hint")) return;
        const pid = row.dataset.peerRowHistory;
        if (pid) enterPeerHistory(pid, { fallbackName: row.dataset.peerName || "" });
      });
    });

    slot.querySelectorAll("[data-peer-compose]").forEach((btn) => {
      btn.addEventListener("click", () => composeToPeer(btn.dataset.peerCompose, btn.dataset.peerName || ""));
    });
    slot.querySelectorAll("[data-peer-search]").forEach((btn) => {
      btn.addEventListener("click", () => searchPeerInChat(btn.dataset.peerSearch, { fallbackName: btn.dataset.peerName || "" }));
    });

    slot.querySelectorAll("[data-peer-mode-target]").forEach((btn) => {
      bindPeerPopoverTrigger(btn, "#peer-mode-popover", () => {
        d.activeModeTarget = {
          kind: btn.dataset.peerModeTarget,
          peerId: btn.dataset.peerId,
          triggerEl: btn,
        };
        populatePeerModePopover(d.activeModeTarget);
      });
    });

    slot.querySelectorAll("[data-peer-more]").forEach((btn) => {
      bindPeerPopoverTrigger(btn, "#peer-action-popover", () => {
        d.activeActionPeerId = btn.dataset.peerMore;
        populatePeerActionPopover(d.activeActionPeerId);
      });
    });

    slot.querySelectorAll("[data-peer-rename]").forEach((btn) => {
      btn.addEventListener("click", () => startPeerRename(btn.dataset.peerRename));
    });
    slot.querySelectorAll("[data-peer-rename-form]").forEach((form) => {
      const pid = form.dataset.peerRenameForm;
      const inp = form.querySelector("[data-peer-rename-input]");
      bindPeerInlineFormKeys(form, inp, () => commitPeerRename(pid, true), () => commitPeerRename(pid, false));
      inp?.addEventListener("blur", () => {
        clearTimeout(d.renameBlurTimer);
        d.renameBlurTimer = setTimeout(() => { commitPeerRename(pid, true); }, 80);
      });
    });

    slot.querySelectorAll("[data-peer-note]").forEach((btn) => {
      btn.addEventListener("click", () => startPeerNote(btn.dataset.peerNote));
    });
    slot.querySelectorAll("[data-peer-note-form]").forEach((form) => {
      const pid = form.dataset.peerNoteForm;
      const inp = form.querySelector("[data-peer-note-input]");
      bindPeerInlineFormKeys(form, inp, () => commitPeerNote(pid, true), () => commitPeerNote(pid, false));
      inp?.addEventListener("blur", () => {
        clearTimeout(d.noteBlurTimer);
        d.noteBlurTimer = setTimeout(() => { commitPeerNote(pid, true); }, 80);
      });
    });

    slot.querySelectorAll("[data-peer-pending-rename]").forEach((btn) => {
      btn.addEventListener("click", () => startPendingNameEdit(btn.dataset.peerPendingRename));
    });
    slot.querySelectorAll("[data-peer-pending-name-form]").forEach((form) => {
      const pid = form.dataset.peerPendingNameForm;
      const inp = form.querySelector("[data-peer-pending-name-input]");
      bindPeerInlineFormKeys(form, inp, () => commitPendingNameEdit(pid, true), () => commitPendingNameEdit(pid, false));
      inp?.addEventListener("blur", () => {
        clearTimeout(d.pendingNameBlurTimer);
        d.pendingNameBlurTimer = setTimeout(() => { commitPendingNameEdit(pid, true); }, 80);
      });
    });

    slot.querySelectorAll("[data-peer-pending-note]").forEach((btn) => {
      btn.addEventListener("click", () => startPendingNoteEdit(btn.dataset.peerPendingNote));
    });
    slot.querySelectorAll("[data-peer-pending-note-form]").forEach((form) => {
      const pid = form.dataset.peerPendingNoteForm;
      const inp = form.querySelector("[data-peer-pending-note-input]");
      bindPeerInlineFormKeys(form, inp, () => commitPendingNoteEdit(pid, true), () => commitPendingNoteEdit(pid, false));
      inp?.addEventListener("blur", () => {
        clearTimeout(d.pendingNoteBlurTimer);
        d.pendingNoteBlurTimer = setTimeout(() => { commitPendingNoteEdit(pid, true); }, 80);
      });
    });

    slot.querySelectorAll("[data-peer-copy-repair]").forEach((btn) => {
      btn.addEventListener("click", () => copyMyPeerInviteForRepair(btn.dataset.peerName || "", btn, d));
    });

    slot.querySelectorAll("[data-peer-ping]").forEach((btn) => {
      btn.addEventListener("click", () => pingPeerById(btn.dataset.peerPing));
    });

    slot.querySelectorAll("[data-peer-edit-addr]").forEach((btn) => {
      btn.addEventListener("click", () => startPeerAddrEdit(btn.dataset.peerEditAddr));
    });

    slot.querySelectorAll("[data-peer-addr-form]").forEach((form) => {
      const pid = form.dataset.peerAddrForm;
      const inp = form.querySelector("[data-peer-addr-input]");
      inp?.addEventListener("input", (ev) => { d.addrDraft = ev.target.value; });
      bindPeerInlineFormKeys(form, inp, () => commitPeerAddrEdit(pid, true), () => commitPeerAddrEdit(pid, false));
    });
    slot.querySelectorAll("[data-peer-addr-cancel]").forEach((btn) => {
      btn.addEventListener("click", () => commitPeerAddrEdit(btn.dataset.peerAddrCancel, false));
    });

    slot.querySelectorAll("[data-peer-ask-revoke]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const pid = btn.dataset.peerAskRevoke;
        d.confirmRevokeId = d.confirmRevokeId === pid ? "" : pid;
        patchPeerHeaderAndList();
      });
    });

    slot.querySelectorAll("[data-peer-cleanup-dup]").forEach((btn) => {
      btn.addEventListener("click", () => cleanupDuplicateRevokedPeer(btn.dataset.peerCleanupDup, btn.dataset.peerDupTarget));
    });

    slot.querySelectorAll("[data-peer-hide-addr]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const pid = btn.dataset.peerHideAddr;
        delete d.showAddrIds[pid];
        if (d.addrEditingId === pid) {
          d.addrEditingId = "";
          d.addrDraft = "";
        }
        patchPeerHeaderAndList();
      });
    });

    slot.querySelectorAll("[data-peer-approve]").forEach((btn) => {
      btn.addEventListener("click", () => runPeerApprove(btn.dataset.peerApprove));
    });

    const runReject = async (pid, block) => {
      const curPeer = (d.data?.peers || []).find((x) => x.id === pid);
      const isRepairReq = !!(curPeer && curPeer.pending_repair === true && curPeer.status !== "pending_incoming");
      d.busyPeerId = pid;
      patchPeerHeaderAndList();
      try {
        await api(`/api/super/peers/${encodeURIComponent(pid)}/reject`, {
          method: "POST",
          body: { block: !isRepairReq && !!block },
        });
        const pr = await fetchSuperPeers({ force: true });
        __S.peersPayload = pr;
        if (__S.intModalDraft !== d) return;
        d.data = pr;
        d._dataSig = peerDataSig(pr);
        delete d.approveModes[pid];
        d.busyPeerId = "";
        patchPeerHeaderAndList();
        toast(isRepairReq
          ? tx("peer.ignoredRepairToast", "已忽略重配申请，原狗友连接不受影响")
          : (block ? tx("peer.rejectedBlockToast", "已拒绝申请并拉黑该狗友") : tx("peer.rejectedToast", "已拒绝该狗友申请")));
        if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
      } catch (err) {
        if (__S.intModalDraft === d) { d.busyPeerId = ""; patchPeerHeaderAndList(); }
        toast(err.message, "attn");
      }
    };
    slot.querySelectorAll("[data-peer-reject]").forEach((btn) => btn.addEventListener("click", () => runReject(btn.dataset.peerReject, false)));
    slot.querySelectorAll("[data-peer-reject-block]").forEach((btn) => btn.addEventListener("click", () => runReject(btn.dataset.peerRejectBlock, true)));

    slot.querySelectorAll("[data-peer-cancel]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const pid = btn.dataset.peerCancel;
        d.busyPeerId = pid;
        patchPeerHeaderAndList();
        try {
          await api(`/api/super/peers/${encodeURIComponent(pid)}`, { method: "DELETE" });
          const pr = await fetchSuperPeers({ force: true });
          __S.peersPayload = pr;
          if (__S.intModalDraft !== d) return;
          d.data = pr;
          d._dataSig = peerDataSig(pr);
          d.busyPeerId = "";
          patchPeerHeaderAndList();
          toast(tx("peer.withdrawnToast", "已撤回狗友申请"));
          if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
        } catch (err) {
          if (__S.intModalDraft === d) { d.busyPeerId = ""; patchPeerHeaderAndList(); }
          toast(err.message, "attn");
        }
      });
    });

    slot.querySelectorAll("[data-peer-pause]").forEach((sw) => {
      sw.addEventListener("click", () => {
        const pid = sw.dataset.peerPause;
        const curActive = sw.getAttribute("aria-checked") === "true";
        togglePeerPause(pid, curActive);
      });
    });

    slot.querySelector("[data-peer-cancel-revoke]")?.addEventListener("click", () => {
      d.confirmRevokeId = "";
      patchPeerHeaderAndList();
    });

    const runRevoke = async (pid, block) => {
      d.busyPeerId = pid;
      patchPeerHeaderAndList();
      try {
        await api(`/api/super/peers/${encodeURIComponent(pid)}${block ? "?block=1" : ""}`, { method: "DELETE" });
        const pr = await fetchSuperPeers({ force: true });
        __S.peersPayload = pr;
        if (__S.intModalDraft !== d) return;
        d.data = pr;
        d._dataSig = peerDataSig(pr);
        d.confirmRevokeId = "";
        d.busyPeerId = "";
        patchPeerHeaderAndList();
        toast(block ? tx("peer.removedBlockToast", "已移除并拉黑该狗友") : tx("peer.removedToast", "已移除该狗友"));
        if (__S.view === "auto" && __S.autoTab === "integrations") loadAuto();
      } catch (err) {
        if (__S.intModalDraft === d) { d.busyPeerId = ""; patchPeerHeaderAndList(); }
        toast(err.message, "attn");
      }
    };
    slot.querySelectorAll("[data-peer-do-revoke]").forEach((btn) => btn.addEventListener("click", () => runRevoke(btn.dataset.peerDoRevoke, false)));
    slot.querySelectorAll("[data-peer-do-block]").forEach((btn) => btn.addEventListener("click", () => runRevoke(btn.dataset.peerDoBlock, true)));

    slot.querySelectorAll("[data-peer-unblock]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const hid = btn.dataset.peerUnblock;
        try {
          await api(`/api/super/peers/blocklist/${encodeURIComponent(hid)}`, { method: "DELETE" });
          const pr = await fetchSuperPeers({ force: true });
          __S.peersPayload = pr;
          if (__S.intModalDraft !== d) return;
          d.data = pr;
          d._dataSig = peerDataSig(pr);
          patchPeerHeaderAndList();
          toast(tx("peer.unblockedToast", "已解除拉黑"));
        } catch (err) { toast(err.message, "attn"); }
      });
    });

    // ── Squads (Pal Circles) inline management ──
    slot.querySelector("[data-circle-new]")?.addEventListener("click", () => {
      const pairedActive = (d.data?.peers || []).filter((p) => p && p.status === "active").map((p) => p.id);
      d.confirmDeleteCircleId = "";
      d.circleEditor = {
        mode: "create",
        id: "",
        name: "",
        topic: "",
        memberIds: pairedActive.slice(0, 4),
        filterQuery: "",
        err: "",
        errField: "",
        busy: false,
      };
      patchPeerHeaderAndList();
      slot.querySelector("#pm-circle-name")?.focus?.();
    });
    slot.querySelectorAll("[data-circle-compose]").forEach((btn) => {
      btn.addEventListener("click", () => composeToCircle(btn.dataset.circleCompose, btn.dataset.circleName || ""));
    });
    slot.querySelectorAll("[data-circle-edit]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const cid = btn.dataset.circleEdit;
        const hit = (d.data?.circles || []).find((c) => c.id === cid);
        if (!hit) return;
        const selectableIds = new Set(
          (d.data?.peers || [])
            .filter((p) => p && p.status !== "pending_incoming" && p.status !== "pending_outgoing" && p.status !== "revoked_by_peer")
            .map((p) => p.id)
        );
        const filteredMembers = Array.isArray(hit.member_ids)
          ? hit.member_ids.filter((mid) => selectableIds.has(mid))
          : [];
        d.confirmDeleteCircleId = "";
        d.circleEditor = {
          mode: "edit",
          id: hit.id,
          name: hit.name || "",
          topic: hit.topic || "",
          memberIds: filteredMembers,
          filterQuery: "",
          err: "",
          errField: "",
          busy: false,
        };
        patchPeerHeaderAndList();
        slot.querySelector("#pm-circle-name")?.focus?.();
      });
    });
    slot.querySelectorAll("[data-circle-ask-del]").forEach((btn) => {
      btn.addEventListener("click", () => {
        d.circleEditor = null;
        d.confirmDeleteCircleId = btn.dataset.circleAskDel || "";
        patchPeerHeaderAndList();
      });
    });
    slot.querySelector("[data-circle-cancel-del]")?.addEventListener("click", () => {
      d.confirmDeleteCircleId = "";
      patchPeerHeaderAndList();
    });
    slot.querySelectorAll("[data-circle-do-del]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const cid = btn.dataset.circleDoDel || "";
        const hit = (d.data?.circles || []).find((c) => c.id === cid);
        d.busyCircleId = cid;
        patchPeerHeaderAndList();
        try {
          await api(`/api/super/peers/circles/${encodeURIComponent(cid)}`, { method: "DELETE" });
          const pr = await fetchSuperPeers({ force: true });
          __S.peersPayload = pr;
          if (__S.intModalDraft !== d) return;
          d.data = pr;
          d._dataSig = peerDataSig(pr);
          d.confirmDeleteCircleId = "";
          d.busyCircleId = "";
          patchPeerHeaderAndList();
          toast(tx("peer.circleDeletedToast", "已删除小队「{name}」", { name: hit?.name || cid }));
        } catch (err) {
          if (__S.intModalDraft === d) { d.busyCircleId = ""; patchPeerHeaderAndList(); }
          toast(err.message, "attn");
        }
      });
    });
    slot.querySelectorAll("[data-circle-cancel]").forEach((btn) => {
      btn.addEventListener("click", () => {
        d.circleEditor = null;
        patchPeerHeaderAndList();
      });
    });

    const circleForm = slot.querySelector("[data-peer-circle-form]");
    if (circleForm && d.circleEditor) {
      const ed = d.circleEditor;
      const nameInp = circleForm.querySelector("#pm-circle-name");
      const topicInp = circleForm.querySelector("#pm-circle-topic");
      const filterInp = circleForm.querySelector("#pm-circle-filter");
      const filterClearBtn = circleForm.querySelector("[data-circle-filter-clear]");
      const filterEmptyEl = circleForm.querySelector("[data-circle-filter-empty]");
      const countEl = circleForm.querySelector("[data-circle-picked-count]");
      const submitBtn = circleForm.querySelector("[data-circle-submit]");
      const nameIme = trackIME(nameInp);
      const topicIme = trackIME(topicInp);
      const clearErr = () => {
        if (!ed.err) return;
        ed.err = "";
        ed.errField = "";
        circleForm.querySelectorAll("[aria-invalid]").forEach((el) => el.removeAttribute("aria-invalid"));
        const errEl = circleForm.querySelector("#pm-circle-err");
        if (errEl) errEl.remove();
      };
      const pruneSelectableMemberIds = () => {
        const selectableIds = new Set(
          (Array.isArray(d.data?.peers) ? d.data.peers : [])
            .filter((p) => p && p.status !== "pending_incoming" && p.status !== "pending_outgoing" && p.status !== "revoked_by_peer" && p.id)
            .map((p) => p.id)
        );
        const pruned = [...new Set((Array.isArray(ed.memberIds) ? ed.memberIds : []).filter((mid) => mid && selectableIds.has(mid)))];
        ed.memberIds = pruned;
        return pruned;
      };
      const syncCircleFormState = () => {
        const pickedCnt = pruneSelectableMemberIds().length;
        const hasName = String(nameInp?.value ?? ed.name ?? "").trim().length > 0;
        if (countEl) {
          countEl.textContent = tx("peer.circleMembersPicked", "已选 {n}", { n: pickedCnt });
          countEl.classList.toggle("is-zero", pickedCnt === 0);
        }
        if (submitBtn) {
          submitBtn.disabled = !!(ed.busy || !hasName || pickedCnt === 0);
        }
      };
      const applyMemberFilter = (rawVal) => {
        ed.filterQuery = String(rawVal || "");
        const q = ed.filterQuery.trim().toLowerCase();
        let visible = 0;
        circleForm.querySelectorAll(".pm-circle-pick").forEach((el) => {
          const hay = String(el.dataset.pickSearch || el.textContent || "").toLowerCase();
          const hide = !!q && !hay.includes(q);
          el.hidden = hide;
          if (!hide) visible++;
        });
        if (filterEmptyEl) filterEmptyEl.hidden = visible > 0;
        if (filterClearBtn) filterClearBtn.hidden = !ed.filterQuery;
        const picksEl = circleForm.querySelector(".pm-circle-picks");
        if (picksEl) {
          picksEl.hidden = visible === 0;
          picksEl.classList.toggle("is-scroll", visible > 9 && picksEl.scrollHeight > picksEl.clientHeight + 2);
        }
      };
      nameInp?.addEventListener("input", (ev) => {
        ed.name = ev.target.value;
        clearErr();
        syncCircleFormState();
      });
      topicInp?.addEventListener("input", (ev) => { ed.topic = ev.target.value; clearErr(); });
      filterInp?.addEventListener("input", (ev) => { applyMemberFilter(ev.target.value); });
      filterInp?.addEventListener("keydown", (ev) => {
        if (ev.key === "Enter") {
          ev.preventDefault();
          return;
        }
        if (ev.key === "Escape") {
          ev.preventDefault();
          ev.stopPropagation();
          if (filterInp.value) {
            filterInp.value = "";
            applyMemberFilter("");
          } else {
            d.circleEditor = null;
            patchPeerHeaderAndList();
          }
        }
      });
      filterClearBtn?.addEventListener("click", () => {
        if (filterInp) {
          filterInp.value = "";
          filterInp.focus();
        }
        applyMemberFilter("");
      });
      for (const [inp, ime] of [[nameInp, nameIme], [topicInp, topicIme]]) {
        inp?.addEventListener("keydown", (ev) => {
          if (ev.key === "Escape") {
            ev.preventDefault();
            ev.stopPropagation();
            d.circleEditor = null;
            patchPeerHeaderAndList();
            return;
          }
          if (ev.key === "Enter" && (isIMEComposing(ev, ime) || isPostCompositionSafariEnter(ev, ime))) {
            ev.preventDefault();
          }
        });
      }
      circleForm.querySelectorAll('input[type="checkbox"][name="members"]').forEach((cb) => {
        cb.addEventListener("change", () => {
          const id = cb.value;
          const set = new Set(pruneSelectableMemberIds());
          if (cb.checked) set.add(id);
          else set.delete(id);
          ed.memberIds = [...set];
          cb.closest(".pm-circle-pick")?.classList.toggle("is-picked", cb.checked);
          clearErr();
          syncCircleFormState();
        });
      });
      circleForm.addEventListener("submit", async (ev) => {
        ev.preventDefault();
        if (ed.busy || isIMEComposing(ev, nameIme) || isIMEComposing(ev, topicIme)) return;
        const nameVal = String(nameInp?.value ?? ed.name ?? "").trim();
        const topicVal = String(topicInp?.value ?? ed.topic ?? "").trim().replace(/^#+/, "");
        const mids = pruneSelectableMemberIds();
        ed.name = nameVal;
        ed.topic = topicVal;
        if (!nameVal) {
          ed.err = tx("peer.circleNameRequired", "请填写小队名称");
          ed.errField = "name";
          patchPeerHeaderAndList();
          slot.querySelector("#pm-circle-name")?.focus?.();
          return;
        }
        if (!mids.length) {
          ed.err = tx("peer.circleMembersRequired", "请至少选择 1 位好狗友");
          ed.errField = "members";
          patchPeerHeaderAndList();
          slot.querySelector('.pm-circle-pick input[type="checkbox"]')?.focus?.();
          return;
        }
        ed.busy = true;
        ed.err = "";
        ed.errField = "";
        patchPeerHeaderAndList();
        try {
          const isEdit = ed.mode === "edit" && ed.id;
          const url = isEdit
            ? `/api/super/peers/circles/${encodeURIComponent(ed.id)}`
            : "/api/super/peers/circles";
          const res = await api(url, {
            method: isEdit ? "PATCH" : "POST",
            body: { name: nameVal, topic: topicVal, member_ids: mids },
          });
          const pr = await fetchSuperPeers({ force: true });
          __S.peersPayload = pr;
          if (__S.intModalDraft !== d) return;
          d.data = pr;
          d._dataSig = peerDataSig(pr);
          d.circleEditor = null;
          patchPeerHeaderAndList();
          const savedName = res?.circle?.name || nameVal;
          toast(isEdit
            ? tx("peer.circleUpdatedToast", "已更新小队「{name}」", { name: savedName })
            : tx("peer.circleCreatedToast", "已创建小队「{name}」", { name: savedName }));
        } catch (err) {
          if (__S.intModalDraft !== d) return;
          const msg = String(err?.message || "保存失败");
          const low = msg.toLowerCase();
          let errField = "";
          if (msg.includes("话题") || low.includes("topic")) errField = "topic";
          else if (msg.includes("名称") || low.includes("name")) errField = "name";
          else if (msg.includes("成员") || msg.includes("狗友") || low.includes("member")) errField = "members";
          ed.busy = false;
          ed.err = msg;
          ed.errField = errField;
          patchPeerHeaderAndList();
          const focusSel = errField === "topic"
            ? "#pm-circle-topic"
            : errField === "members"
              ? '.pm-circle-pick input[type="checkbox"]'
              : "#pm-circle-name";
          slot.querySelector(focusSel)?.focus?.();
        }
      });
    }
  }

