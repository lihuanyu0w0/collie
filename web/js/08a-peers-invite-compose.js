  // ───────────────────────────── Peer Hub controlled inbox modal (permanent QR card, /join/# & approval flow)
  function peerEventKindBadge(kind) {
    const k = String(kind || "").toLowerCase();
    if (k === "fyi") return tx("peer.kindFyi", "知会");
    if (k === "assist" || k === "handoff") return tx("peer.kindAssist", "协助");
    if (k === "reply") return tx("peer.kindReply", "回信");
    if (k === "ack") return tx("peer.kindAck", "回执");
    return tx("peer.kindAsk", "协查");
  }

  function peerInviteJoinURL(inv) {
    if (!inv) return "";
    if (inv.join_url) return String(inv.join_url).trim();
    const code = String(inv.invite_code || "").trim();
    if (code.startsWith(PEER_INVITE_V2_PREFIX)) {
      const payload = code.slice(PEER_INVITE_V2_PREFIX.length).replace(/=+$/, "");
      return payload ? PEER_JOIN_BASE + "2." + payload : "";
    }
    if (code.startsWith(PEER_INVITE_V1_PREFIX)) {
      const payload = code.slice(PEER_INVITE_V1_PREFIX.length).replace(/=+$/, "");
      return payload ? PEER_JOIN_BASE + payload : "";
    }
    return "";
  }

  let cachedPeerInvite = null;
  function peerCommandText(inv) {
    const code = String(inv?.invite_code || "").trim();
    if (!code) return "";
    return tx("peer.cmdText", "帮我加这个好狗友：{code}", { code });
  }
  function getUsableCachedPeerInvite(draft, data) {
    const cand = draft?.invite || cachedPeerInvite;
    if (!cand?.invite_code) return null;
    // Never reuse a card cached before loopback-only generation was blocked.
    if (peerAddrsLoopbackOnly(cand.addrs)) return null;
    if (data?.hub_id && cand.hub_id && cand.hub_id !== data.hub_id) return null;
    if (data?.hub_name && cand.hub_name && cand.hub_name !== data.hub_name) return null;
    return cand;
  }
  function openPeerCardForRepair(draft) {
    const revealAdv = () => {
      const det = $("#peer-adv-details");
      if (det) det.open = true;
    };
    if (draft && intModal?.open && __S.intModalKind === "peers" && __S.intModalDraft === draft) {
      switchPeerTab("card");
      revealAdv();
      return;
    }
    openPeerModal("card", { refresh: true }).then(() => revealAdv());
  }

  function peerShareText(inv, fallbackName = tx("peer.myCollie", "我的 Collie")) {
    const joinUrl = peerInviteJoinURL(inv);
    const name = inv?.hub_name || fallbackName || tx("peer.myCollie", "我的 Collie");
    if (!joinUrl) return inv?.invite_code || "";
    return tx("peer.shareText", "「{name}」邀请你成为好狗友，点击链接即可发起申请：\n{url}", { name, url: joinUrl });
  }

  function parsePeerInviteClient(raw, selfHubId = "") {
    const trimmed = String(raw || "").trim();
    if (!trimmed) return null;
    const s = extractPeerInviteCode(trimmed);
    const isV2 = s.startsWith(PEER_INVITE_V2_PREFIX);
    const isV1 = !isV2 && s.startsWith(PEER_INVITE_V1_PREFIX);
    if (!isV2 && !isV1) return { error: tx("peer.parseErrFormat", "请粘贴狗友分享链接（/join/#...）或 {prefix}... 邀请码", { prefix: PEER_INVITE_V2_PREFIX }) };
    const prefix = isV2 ? PEER_INVITE_V2_PREFIX : PEER_INVITE_V1_PREFIX;
    const b64 = s.slice(prefix.length).trim().replace(/-/g, "+").replace(/_/g, "/");
    if (!b64) return { error: tx("peer.parseErrEmpty", "邀请码内容为空") };
    try {
      const padded = b64 + "=".repeat((4 - (b64.length % 4)) % 4);
      const bin = atob(padded);
      const bytes = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
      const rawObj = JSON.parse(new TextDecoder().decode(bytes));
      let obj;
      if (isV2) {
        const rawAddrs = Array.isArray(rawObj?.a) ? rawObj.a : [];
        const addrs = rawAddrs
          .map((a) => String(a || "").trim())
          .filter(Boolean)
          .map((a) => (a.includes("://") ? a : "http://" + a));
        obj = {
          v: 2,
          code: String(rawObj?.t || "").trim(),
          hub_id: String(rawObj?.h || "").trim(),
          hub_name: String(rawObj?.n || "").trim(),
          addrs,
          kind: String(rawObj?.k || "").trim() || "card",
          exp: Number(rawObj?.e || 0) || 0,
        };
        if (!obj.code || !obj.hub_id || !obj.addrs.length) {
          return { error: tx("peer.parseErrFields", "名片信息缺少必要字段，请检查是否复制完整") };
        }
      } else {
        obj = rawObj;
        if (!obj || obj.v !== 1 || !obj.code || !obj.hub_id || !Array.isArray(obj.addrs) || !obj.addrs.length) {
          return { error: tx("peer.parseErrFields", "名片信息缺少必要字段，请检查是否复制完整") };
        }
      }
      if (selfHubId && obj.hub_id === selfHubId) {
        return { error: tx("peer.parseErrSelf", "不能添加自己的 Collie（Hub 标识与本机相同）") };
      }
      if (obj.exp && Number(obj.exp) > 0 && Date.now() / 1000 > Number(obj.exp)) {
        return { error: tx("peer.parseErrExpired", "该旧版限时邀请码已过期，请让对方分享新版长期有效名片") };
      }
      return { ok: true, inviteCode: s, payload: obj };
    } catch {
      return { error: tx("peer.parseErrDecode", "名片解码失败，请确认粘贴完整") };
    }
  }

  function peerDataSig(pr) {
    if (!pr) return "";
    return JSON.stringify([pr.hub_id || "", pr.hub_name || "", pr.hub_bio || "", pr.hub_avatar || "", pr.enabled !== false, pr.default_mode || "", pr.name_auto === true ? "1" : "0", Number(pr.pending_rebind_count || 0), pr.addrs || [], pr.peers || [], pr.circles || [], pr.blocklist || []]);
  }

  function formatPeerMigrateReceipt(res) {
    const sum = res?.summary || {};
    const total = Number(sum.total || 0);
    if (total === 0) {
      return res?.retry
        ? tx("peer.migrateRetryEmpty", "当前无待重试狗友")
        : tx("peer.migrateEmpty", "当前无可同步狗友");
    }
    const parts = [];
    if (Number(sum.updated || 0) > 0) parts.push(tx("peer.migrateUpdated", "已同步 {n} 位", { n: sum.updated }));
    if (Number(sum.queued_outbox || 0) > 0) parts.push(tx("peer.migrateOutbox", "拉取队列 {n} 位", { n: sum.queued_outbox }));
    if (Number(sum.queued_retry || 0) > 0) parts.push(tx("peer.migrateQueued", "待重试 {n} 位", { n: sum.queued_retry }));
    if (Number(sum.manual_required || 0) > 0) parts.push(tx("peer.migrateManual", "需手动通知 {n} 位", { n: sum.manual_required }));
    if (Number(sum.unsupported_remote || 0) > 0) parts.push(tx("peer.migrateUnsupported", "旧版不支持 {n} 位", { n: sum.unsupported_remote }));
    if (Number(sum.skipped_pull_client || 0) > 0) parts.push(tx("peer.migrateSkippedPull", "跳过主动拉取 {n} 位", { n: sum.skipped_pull_client }));
    if (Number(sum.failed || 0) > 0) parts.push(tx("peer.migrateFailed", "失败 {n} 位", { n: sum.failed }));
    return parts.join(" · ") || tx("peer.migrateEmpty", "当前无可同步狗友");
  }

  function preloadPeerQRImage(url) {
    if (!url || typeof Image !== "function") return Promise.resolve();
    return new Promise((resolve) => {
      let settled = false;
      const done = () => { if (!settled) { settled = true; clearTimeout(tm); resolve(); } };
      const tm = setTimeout(done, 1500);
      try {
        const img = new Image();
        img.onload = done;
        img.onerror = done;
        img.src = url;
        if (img.complete) done();
      } catch {
        done();
      }
    });
  }

  async function refreshPeerModalData(opts = {}) {
    if (!intModal?.open || __S.intModalKind !== "peers" || !__S.intModalDraft) return;
    const d = __S.intModalDraft;
    try {
      const pr = await fetchSuperPeers(opts);
      if (!pr || pr._notModified) return;
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d) return;
      const prevSig = d._dataSig || "";
      const nextSig = peerDataSig(pr);
      __S.peersPayload = pr;
      d.data = pr;
      d._dataSig = nextSig;
      if (seedPeerAvatarData(pr)) repaintPeerAvatarSurfaces();
      if (!d.defaultModeSaving) {
        const serverMode = peerModeInfo(pr?.default_mode).id;
        if (serverMode && serverMode !== d.genMode) {
          d.genMode = serverMode;
        }
      }
      if (!d.editingHubName) {
        d.hubNameInput = pr.hub_name || "";
        const nameInput = $("#peer-hub-name");
        if (nameInput && nameInput.value !== d.hubNameInput) nameInput.value = d.hubNameInput;
      }
      if (!d.editingHubBio) {
        d.hubBioInput = pr.hub_bio || "";
        const bioInput = $("#peer-bio-input");
        if (bioInput && bioInput.value !== d.hubBioInput) bioInput.value = d.hubBioInput;
      }
      patchPeerNameGuidance();
      if (nextSig !== prevSig) {
        patchPeerHeaderAndList();
        patchPeerQRCard();
      }
    } catch {}
  }

  async function ensurePeerInvite(reset = false) {
    if (!intModal?.open || __S.intModalKind !== "peers" || !__S.intModalDraft) return false;
    const d = __S.intModalDraft;
    if (!reset && peerAddrsLoopbackOnly(d.data?.addrs)) {
      d.inviteSeq++;
      d.invite = null;
      d.inviteLoading = false;
      d.inviteErr = "";
      d.inviteErrCode = "peer_loopback_only_generate";
      patchPeerQRCard();
      return false;
    }
    const hubNameKey = d.data?.hub_name || d.hubNameInput || "";
    const cacheKey = `${hubNameKey}|${d.genMode}`;
    if (!reset) {
      const cached = d.invitesByMode?.[cacheKey];
      if (cached && cached.mode === d.genMode && !peerAddrsLoopbackOnly(cached.addrs)) {
        d.inviteSeq++;
        d.invite = cached;
        d.inviteLoading = false;
        d.inviteErr = "";
        d.inviteErrCode = "";
        patchPeerQRCard();
        return true;
      }
    }
    const seq = ++d.inviteSeq;
    d.inviteLoading = true;
    d.inviteErr = "";
    d.inviteErrCode = "";
    patchPeerQRCard();
    try {
      const inv = await api("/api/super/peers/invite", { body: { reset: !!reset } });
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d || seq !== d.inviteSeq) return false;
      const qrTarget = peerInviteJoinURL(inv) || inv?.invite_code || "";
      const qrSrc = qrTarget ? `/api/qr?text=${encodeURIComponent(qrTarget)}` : "";
      if (qrSrc) await preloadPeerQRImage(qrSrc);
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d || seq !== d.inviteSeq) return false;
      if (reset) {
        d.invitesByMode = {};
        d.resetConfirm = false;
        cachedPeerInvite = null;
      }
      d.invitesByMode[cacheKey] = inv;
      d.invite = inv;
      cachedPeerInvite = inv;
      d.inviteLoading = false;
      d.inviteErr = "";
      d.inviteErrCode = "";
      patchPeerQRCard();
      if (reset) toast(tx("peer.resetToast", "已重置名片密钥，旧链接已失效"));
      return true;
    } catch (err) {
      if (!intModal?.open || __S.intModalKind !== "peers" || __S.intModalDraft !== d || seq !== d.inviteSeq) return false;
      d.inviteLoading = false;
      // Drop any stale card so a rejected loopback-only generation can never
      // leave an old unshareable QR/link on screen.
      d.invite = null;
      d.inviteErrCode = String(err?.code || "");
      d.inviteErr = peerErrorText(err);
      patchPeerQRCard();
      return false;
    }
  }

  async function copyMyPeerInviteForRepair(peerName, btnEl, draft, opts = {}) {
    const mode = opts?.mode === "command" ? "command" : "link";
    const prevLabel = btnEl?.querySelector?.("span")?.textContent || btnEl?.textContent || "";
    const setBtnLabel = (txt) => {
      if (!btnEl?.isConnected) return;
      const sp = btnEl.querySelector?.("span");
      if (sp) setText(sp, txt);
      else setText(btnEl, txt);
    };
    const data = draft?.data || __S.peersPayload;
    if (data?.name_auto === true) {
      if (draft) {
        if (typeof draft.switchTab === "function") draft.switchTab("card");
        else openPeerModal("card", { focusName: true });
      } else {
        openPeerModal("card", { focusName: true });
      }
      toast(tx("peer.nameGuideToast", "先填个好认的名字吧，狗友更容易认出你"));
      return;
    }
    let inv = getUsableCachedPeerInvite(draft, data);
    // Without a usable cached card, a loopback-only Hub cannot produce one.
    // Surface the configuration guidance instead of hitting the API.
    if (!inv?.invite_code && peerAddrsLoopbackOnly(data?.addrs)) {
      toast(tx("peer.loopbackOnlyGenErr", "当前 Hub 只有回环地址，无法生成可跨机使用的名片。请先配置可达的局域网或公网地址后再试。"), "attn");
      return;
    }
    let fetched = false;
    try {
      if (!inv?.invite_code) {
        if (btnEl) btnEl.disabled = true;
        fetched = true;
        inv = await api("/api/super/peers/invite", { method: "POST", body: {} });
        if (inv?.invite_code) {
          cachedPeerInvite = inv;
          if (draft) draft.invite = inv;
        }
      }
      if (!inv?.invite_code) {
        toast(tx("peer.copyInviteFail", "复制失败，请打开名片页手动复制邀请码"), "attn");
        return;
      }
      const payload = mode === "command"
        ? peerCommandText(inv)
        : peerShareText(inv, data?.hub_name || tx("peer.myCollie", "我的 Collie"));
      const ok = await copyText(payload);
      if (!ok) {
        openPeerCardForRepair(draft);
        toast(tx("peer.copyInviteFailOpenCard", "自动复制受限，已打开名片页以便手动复制"), "attn");
        return;
      }
      if (mode === "command") {
        toast(peerName
          ? tx("peer.repairCopyCmdOk", "已复制重配口令，发给「{name}」转发给 TA 的 Collie 即可重配", { name: peerName })
          : tx("peer.copiedCmd", "已复制给 Collie 的口令"));
        setBtnLabel(tx("peer.copiedCmdBtn", "已复制口令"));
      } else {
        toast(peerName
          ? tx("peer.repairCopyOk", "已复制你的邀请链接，发给「{name}」即可重新配对", { name: peerName })
          : tx("peer.copyInviteOk", "已复制邀请链接，发给狗友即可申请"));
        setBtnLabel(tx("peer.copiedInviteBtn", "已复制链接"));
      }
      setTimeout(() => {
        if (prevLabel) setBtnLabel(prevLabel);
      }, 1800);
    } catch (err) {
      toast(peerErrorText(err) || tx("common.copyFailed", "复制失败"), "attn");
    } finally {
      if (fetched && btnEl?.isConnected) btnEl.disabled = false;
    }
  }

  function peerActionDisplayName(peerId, fallbackText = "") {
    const pid = String(peerId || "").trim();
    const list = (__S.intModalDraft?.data?.peers) || (__S.peersPayload?.peers) || (__S.superPeersCache?.peers) || [];
    const hit = pid ? list.find((x) => x.id === pid) : null;
    if (hit?.name) return String(hit.name).trim();
    const extracted = extractPeerNameFromEventText(fallbackText || "");
    return extracted || String(fallbackText || "").trim() || pid;
  }

  async function ensureMainCollieView() {
    if (intModal?.open) {
      try { await closeIntModal("cancel"); } catch {}
    }
    if (__S.mobDrawerOpen && typeof setMobileDrawerOpen === "function") {
      setMobileDrawerOpen(false, { immediate: true });
    }
    if (__S.view !== "collie") {
      if (location.hash !== "#/collie") location.hash = "#/collie";
      try { route(); } catch {}
    }
  }

  async function composeToCircle(circleId, fallbackName = "") {
    const cid = String(circleId || "").trim();
    const list = (__S.intModalDraft?.data?.circles) || (__S.peersPayload?.circles) || (__S.superPeersCache?.circles) || [];
    const hit = cid ? list.find((x) => x.id === cid) : null;
    const name = String(hit?.name || fallbackName || cid).trim();
    if (!name) return false;
    await ensureMainCollieView();
    const inp = $("#super-input");
    if (!inp) return false;
    const prefill = tx("peer.circleComposePrefill", "给小队「{name}」广播：", { name });
    const cur = String(inp.value || "");
    if (!cur.trim()) {
      inp.value = prefill;
    } else if (!cur.includes(name)) {
      inp.value = `${prefill}${cur}`;
    }
    try { grow(inp); } catch {}
    try {
      inp.focus();
      const len = inp.value.length;
      if (typeof inp.setSelectionRange === "function") inp.setSelectionRange(len, len);
    } catch {}
    return true;
  }

  async function composeToPeer(peerId, fallbackName = "") {
    const name = peerActionDisplayName(peerId, fallbackName);
    if (!name) return false;
    await ensureMainCollieView();
    const inp = $("#super-input");
    if (!inp) return false;
    const prefill = tx("peer.composePrefill", "给「{name}」发消息：", { name });
    const cur = String(inp.value || "");
    if (!cur.trim()) {
      inp.value = prefill;
    } else if (!cur.includes(name)) {
      inp.value = `${prefill}${cur}`;
    }
    try { grow(inp); } catch {}
    try {
      inp.focus();
      const len = inp.value.length;
      if (typeof inp.setSelectionRange === "function") inp.setSelectionRange(len, len);
    } catch {}
    return true;
  }

  async function searchPeerInChat(peerId, opts = {}) {
    const query = peerActionDisplayName(peerId, opts.fallbackName || opts.fallbackText || "");
    if (!query) return false;
    await ensureMainCollieView();
    if (typeof __S.openSuperSearchWithQueryFn === "function") {
      return !!__S.openSuperSearchWithQueryFn(query);
    }
    return false;
  }

