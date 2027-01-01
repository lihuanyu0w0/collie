  // Lightweight monochrome SVG claps (Medium-style rapid applause, zero-token, debounced sync).
  const MAX_CLAPS = 50;
  const CLAP_DEBOUNCE_MS = 350;
  const CLAP_LONG_PRESS_MS = 520;
  const CLAP_BURST_RESET_MS = 1200;
  const clapPending = new Map(); // id -> { display, pendingDelta, reset, timer, inflight, ackClaps, ackUntil }
  const clapBurst = new Map();   // id -> { count, timer, popAlt, rayAlt, floatAlt }
  const clampClaps = (n) => Math.max(0, Math.min(MAX_CLAPS, Math.floor(Number(n) || 0)));
  const clapTitle = (n) => {
    const c = clampClaps(n);
    if (c <= 0) return tx("clap.emptyTitle", "点赞（可连点）");
    if (c >= MAX_CLAPS) return tx("clap.fullTitle", "", { n: c });
    return tx("clap.countTitle", "", { n: c });
  };
  const clapAriaLabel = (n) => {
    const c = clampClaps(n);
    if (c <= 0) return tx("clap.emptyAria", "给这条回复点赞");
    if (c >= MAX_CLAPS) return tx("clap.fullAria", "", { n: c });
    return tx("clap.countAria", "", { n: c });
  };
  function entryFeedbackReaction(entry) {
    const rs = entry?.reactions;
    if (!Array.isArray(rs)) return null;
    for (let i = 0; i < rs.length; i++) {
      const r = rs[i];
      if (!r || typeof r !== "object") continue;
      if ((r.by === "you" || !r.by) && (r.kind === "clap" || r.kind === "downvote")) return r;
    }
    return null;
  }
  function entryClaps(entry) {
    if (!entry || typeof entry !== "object") return 0;
    const fb = entryFeedbackReaction(entry);
    if (fb) return fb.kind === "clap" ? clampClaps(fb.count) : 0;
    return clampClaps(entry.claps);
  }
  function entryDownvoted(entry) {
    if (!entry || typeof entry !== "object") return false;
    const fb = entryFeedbackReaction(entry);
    if (fb) return fb.kind === "downvote";
    return !!entry.downvoted;
  }
  function serverClapsOf(id, entry = null) {
    if (entry && typeof entry === "object") return entryClaps(entry);
    if (!id) return 0;
    const hit = findChatEntryById(id);
    return entryClaps(hit);
  }
  function effectiveClaps(id, entry = null) {
    if (!id) return 0;
    const st = clapPending.get(id);
    if (st) return clampClaps(st.display);
    return serverClapsOf(id, entry);
  }
  function clapLocalFingerprint() {
    if (!clapPending.size) return "";
    const parts = [];
    for (const [id, st] of clapPending) parts.push(`${id}:${st.display}`);
    parts.sort();
    return parts.join(",");
  }
  function reconcileClapLocal(entries) {
    if (!clapPending.size) return;
    const byId = new Map();
    for (const e of entries || []) {
      if (e?.id) byId.set(e.id, entryClaps(e));
    }
    const now = Date.now();
    for (const [id, st] of clapPending) {
      if (st.inflight || st.pendingDelta !== 0 || st.reset || st.timer) continue;
      if (byId.has(id) && byId.get(id) === st.display) {
        clapPending.delete(id);
      } else if (st.ackUntil && now > st.ackUntil) {
        clapPending.delete(id);
      }
    }
  }
  function updateOlderEntryReactions(id, reactions) {
    if (!id || !Array.isArray(reactions)) return;
    patchHistoryEntryField(id, { reactions, claps: 0, downvoted: false });
  }
  function updateOlderEntryClaps(id, count) {
    const hit = findChatEntryById(id);
    const keep = Array.isArray(hit?.reactions)
      ? hit.reactions.filter((r) => !(r && (r.by === "you" || !r.by) && (r.kind === "clap" || r.kind === "downvote")))
      : [];
    const c = clampClaps(count);
    if (c > 0) keep.push({ kind: "clap", by: "you", count: c });
    updateOlderEntryReactions(id, keep);
  }
  // ─── Main chat micro-motion helpers (compositor-only, reduced-motion aware) ───
  const SUPER_ANIM_MAX_KEYS = 800;
  const superAnimatedKeys = new Set();
  const receiptAnimSeen = new Set();
  const justSettledDecisions = new Set();
  const justSettledTimers = new Map();
  let _supportsDisplayTransition;
  let _supportsSiblingIndex;
  function prefersReducedMotion() {
    return vpReducedMotion();
  }
  function supportsSiblingIndex() {
    if (_supportsSiblingIndex === undefined) {
      _supportsSiblingIndex = typeof CSS !== "undefined"
        && typeof CSS.supports === "function"
        && CSS.supports("animation-delay: calc(sibling-index() * 0.1s)");
    }
    return _supportsSiblingIndex;
  }
  function canTransitionDisplay() {
    if (_supportsDisplayTransition !== undefined) return _supportsDisplayTransition;
    if (typeof CSS === "undefined" || !CSS.supports?.("transition-behavior", "allow-discrete") || !document?.body) {
      return false;
    }
    if (typeof getComputedStyle !== "function") return false;
    const probe = document.createElement("div");
    if (!probe?.style || typeof document.body.appendChild !== "function") return false;
    probe.style.cssText = "position:fixed;contain:strict;visibility:hidden;pointer-events:none;transition:display 1s allow-discrete !important;display:block;";
    document.body.appendChild(probe);
    getComputedStyle(probe).display;
    probe.style.display = "none";
    _supportsDisplayTransition = getComputedStyle(probe).display === "block";
    probe.remove?.();
    return _supportsDisplayTransition;
  }
  function markSuperAnimatedKey(k) {
    if (!k) return;
    if (superAnimatedKeys.size >= SUPER_ANIM_MAX_KEYS) {
      let drop = 200;
      for (const old of superAnimatedKeys) {
        superAnimatedKeys.delete(old);
        if (--drop <= 0) break;
      }
    }
    superAnimatedKeys.add(k);
  }
  function markDecisionJustSettled(id) {
    if (!id) return;
    justSettledDecisions.add(id);
    const prevTimer = justSettledTimers.get(id);
    if (prevTimer) clearTimeout(prevTimer);
    const tid = setTimeout(() => {
      justSettledTimers.delete(id);
      justSettledDecisions.delete(id);
      if (typeof document?.querySelectorAll === "function") {
        const sel = `.reply-receipt[data-entry="${CSS.escape(id)}"]`;
        for (const el of document.querySelectorAll(sel)) {
          el.removeAttribute?.("data-just-settled");
          el.removeAttribute?.("data-paw-breathed");
        }
      }
    }, 440);
    justSettledTimers.set(id, tid);
  }
  // Bounded insertion-order eviction matching markSuperAnimatedKey.
  function markReceiptAnimSeen(k) {
    if (!k) return;
    if (receiptAnimSeen.size >= SUPER_ANIM_MAX_KEYS) {
      let drop = 200;
      for (const old of receiptAnimSeen) {
        receiptAnimSeen.delete(old);
        if (--drop <= 0) break;
      }
    }
    receiptAnimSeen.add(k);
  }
  function markInPlaceAnimSeen(k) {
    if (!k) return;
    if (inPlaceAnimSeen.size >= SUPER_ANIM_MAX_KEYS) {
      let drop = 200;
      for (const old of inPlaceAnimSeen) {
        inPlaceAnimSeen.delete(old);
        if (--drop <= 0) break;
      }
    }
    inPlaceAnimSeen.add(k);
  }
  function clearInPlaceJustSent(k) {
    if (!k) return;
    justSentInPlace.delete(k);
    inPlaceAnimSeen.delete(k);
    justSentInPlaceAliases.delete(k);
    const tid = justSentInPlaceTimers.get(k);
    if (tid) {
      clearTimeout(tid);
      justSentInPlaceTimers.delete(k);
    }
  }
  function promoteInPlaceJustSent(realId, localId) {
    if (!realId || !localId) return;
    if (inPlaceAnimSeen.has(localId)) markInPlaceAnimSeen(realId);
    if (justSentInPlace.has(localId)) {
      justSentInPlace.delete(localId);
      justSentInPlaceAliases.set(localId, realId);
    }
  }
  function markInPlaceJustSent(k) {
    if (!k) return;
    justSentInPlace.add(k);
    const prevTimer = justSentInPlaceTimers.get(k);
    if (prevTimer) clearTimeout(prevTimer);
    const tid = setTimeout(() => {
      justSentInPlaceTimers.delete(k);
      justSentInPlace.delete(k);
      const promoted = justSentInPlaceAliases.get(k) || "";
      justSentInPlaceAliases.delete(k);
      if (typeof document?.querySelectorAll === "function") {
        const targets = promoted ? [k, promoted] : [k];
        for (let i = 0; i < targets.length; i++) {
          const sel = `.inplace-receipt[data-focus-msg="${CSS.escape(targets[i])}"]`;
          for (const el of document.querySelectorAll(sel)) {
            el.removeAttribute?.("data-just-sent");
          }
        }
      }
    }, 260);
    justSentInPlaceTimers.set(k, tid);
  }
  function rollCounterSlot(el, nextText, animate = false) {
    if (!el) return;
    const prevText = el.textContent || "";
    if (!nextText) {
      if (el._rollTimer) { clearTimeout(el._rollTimer); el._rollTimer = 0; }
      el.removeAttribute?.("data-prev");
      el.classList?.remove("roll-a", "roll-b");
      if (el.textContent !== "") el.textContent = "";
      return;
    }
    const changed = !!(prevText && prevText !== nextText);
    if (!animate || !changed || prefersReducedMotion() || document.hidden
      || typeof el.replaceChildren !== "function" || typeof document?.createElement !== "function") {
      if (el._rollTimer) { clearTimeout(el._rollTimer); el._rollTimer = 0; }
      el.removeAttribute?.("data-prev");
      el.classList?.remove("roll-a", "roll-b");
      if (el.textContent !== nextText) el.textContent = nextText;
      return;
    }
    el.setAttribute?.("data-prev", prevText);
    const cur = document.createElement("span");
    cur.className = "num-cur";
    cur.textContent = nextText;
    el.replaceChildren(cur);
    el._rollAlt = !el._rollAlt;
    el.classList?.remove("roll-a", "roll-b");
    el.classList?.add(el._rollAlt ? "roll-a" : "roll-b");
    if (el._rollTimer) clearTimeout(el._rollTimer);
    el._rollTimer = setTimeout(() => {
      el._rollTimer = 0;
      el.removeAttribute?.("data-prev");
      el.classList?.remove("roll-a", "roll-b");
      if (el.textContent === nextText) el.textContent = nextText;
    }, 185);
  }
  function applyClapBtnState(btn, count, opts = null) {
    if (!btn) return;
    const c = clampClaps(count);
    btn.classList?.toggle?.("on", c > 0);
    if (btn.dataset) btn.dataset.claps = String(c);
    btn.setAttribute?.("title", clapTitle(c));
    btn.setAttribute?.("aria-label", clapAriaLabel(c));
    const numEl = btn.querySelector?.(".clap-n");
    if (numEl) rollCounterSlot(numEl, c > 0 ? String(c) : "", !!opts?.animate);
    const sayEl = btn.closest?.(".say");
    if (sayEl) sayEl.classList?.toggle?.("has-claps", c > 0);
  }
  function applyClapDomInPlace(id, count, opts = null) {
    if (!id || typeof document?.querySelectorAll !== "function") return;
    const sel = `.clap-btn[data-clap="${CSS.escape(id)}"]`;
    for (const btn of document.querySelectorAll(sel)) {
      applyClapBtnState(btn, count, opts);
    }
  }
  function playClapFx(btn, burstCount, capped = false) {
    if (!btn || !btn.classList) return;
    const id = btn.dataset?.clap || "";
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    let bSt = id ? clapBurst.get(id) : null;
    if (!bSt) {
      bSt = { count: burstCount, timer: 0, popAlt: false, rayAlt: false, floatAlt: false };
      if (id) clapBurst.set(id, bSt);
    }
    if (!reduced) {
      bSt.popAlt = !bSt.popAlt;
      btn.classList.remove("clap-pop-a", "clap-pop-b");
      btn.classList.add(bSt.popAlt ? "clap-pop-a" : "clap-pop-b");
      clearTimeout(btn._clapPopTimer);
      btn._clapPopTimer = setTimeout(() => {
        btn.classList.remove("clap-pop-a", "clap-pop-b");
      }, 300);
      const wrap = btn.querySelector?.(".clap-ico-wrap");
      if (wrap && typeof document?.createElement === "function") {
        const existing = wrap.querySelectorAll?.(".clap-burst");
        if (existing && existing.length >= 2) existing[0].remove?.();
        const burst = document.createElement("span");
        burst.className = "clap-burst";
        burst.setAttribute("aria-hidden", "true");
        bSt.rayAlt = !bSt.rayAlt;
        const baseDeg = bSt.rayAlt ? 15 : 0;
        let raysHtml = "";
        for (let i = 0; i < 6; i++) raysHtml += `<i style="--a:${baseDeg + i * 60}deg"></i>`;
        burst.innerHTML = raysHtml;
        wrap.appendChild(burst);
        setTimeout(() => { burst.remove?.(); }, 340);
      }
    }
    if (typeof document?.createElement === "function") {
      let fl = btn.querySelector?.(":scope > .clap-float") || btn.querySelector?.(".clap-float");
      if (!fl) {
        fl = document.createElement("span");
        fl.className = "clap-float";
        fl.setAttribute("aria-hidden", "true");
        btn.appendChild(fl);
      }
      fl.textContent = capped ? tx("clap.cap", "上限 {n}", { n: MAX_CLAPS }) : `+${burstCount}`;
      bSt.floatAlt = !bSt.floatAlt;
      fl.classList.remove("pop-a", "pop-b");
      fl.classList.add(bSt.floatAlt ? "pop-a" : "pop-b");
      clearTimeout(btn._clapFloatTimer);
      btn._clapFloatTimer = setTimeout(() => {
        fl.remove?.();
      }, reduced ? 700 : 800);
    }
  }
  async function flushClap(id, keepalive = false) {
    const st = clapPending.get(id);
    if (!st) return;
    if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
    if (st.inflight && !keepalive) return;
    let payload = null;
    if (st.reset) {
      payload = { entry_id: id, kind: "clap", by: "you", remove: true };
      st.reset = false;
      st.pendingDelta = 0;
    } else if (st.pendingDelta !== 0) {
      payload = { entry_id: id, kind: "clap", by: "you", delta: st.pendingDelta };
      st.pendingDelta = 0;
    }
    if (!payload) return;
    if (keepalive && typeof fetch === "function") {
      try {
        fetch("/api/super/react", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          credentials: "same-origin",
          body: JSON.stringify(payload),
          keepalive: true,
        }).catch(() => {});
      } catch {}
      return;
    }
    st.inflight = true;
    try {
      const res = await api("/api/super/react", { body: payload });
      const srvClaps = entryClaps(res);
      if (Array.isArray(res?.reactions)) {
        updateOlderEntryReactions(id, res.reactions);
      } else {
        updateOlderEntryClaps(id, srvClaps);
        if (srvClaps > 0) updateOlderEntryDownvoted(id, false);
      }
      if (clapPending.get(id) === st) {
        if (!st.reset && st.pendingDelta === 0) {
          st.display = srvClaps;
          st.ackClaps = srvClaps;
          st.ackUntil = Date.now() + 2500;
          applyClapDomInPlace(id, srvClaps);
        } else if (!st.reset) {
          st.display = clampClaps(srvClaps + st.pendingDelta);
          applyClapDomInPlace(id, st.display);
        }
      }
    } catch (err) {
      if (clapPending.get(id) === st) {
        clapPending.delete(id);
        applyClapDomInPlace(id, serverClapsOf(id));
      }
      toast(err?.message || tx("clap.saveFailed", "点赞保存失败"), "attn");
    } finally {
      if (clapPending.get(id) === st) {
        st.inflight = false;
        if (st.reset || st.pendingDelta !== 0) {
          flushClap(id, false);
        }
      }
    }
  }
  function flushAllPendingClaps(keepalive = false) {
    for (const [id, st] of [...clapPending.entries()]) {
      if (st.reset || st.pendingDelta !== 0 || st.timer) {
        flushClap(id, keepalive);
      }
    }
  }
  function handleClapClick(id, btn) {
    if (!id) return;
    const cur = effectiveClaps(id);
    let bSt = clapBurst.get(id);
    if (!bSt) {
      bSt = { count: 0, timer: 0, popAlt: false, rayAlt: false, floatAlt: false };
      clapBurst.set(id, bSt);
    }
    clearTimeout(bSt.timer);
    bSt.timer = setTimeout(() => {
      const latest = clapBurst.get(id);
      if (latest === bSt) clapBurst.delete(id);
    }, CLAP_BURST_RESET_MS);
    if (cur >= MAX_CLAPS) {
      playClapFx(btn, bSt.count || 1, true);
      return;
    }
    if (effectiveDownvoted(id)) {
      hideDownvoteNotePrompt(id, { immediate: true });
      const dSt = downvotePending.get(id);
      if (dSt) {
        dSt.display = false;
        dSt.desired = false;
        dSt.dirty = false;
        dSt.ackVal = false;
        dSt.ackUntil = Date.now() + 2500;
      } else {
        downvotePending.set(id, { display: false, desired: false, dirty: false, inflight: false, ackVal: false, ackUntil: Date.now() + 2500, prevClaps: null });
      }
      applyDownvoteDomInPlace(id, false, { immediate: true });
    }
    bSt.count++;
    const next = clampClaps(cur + 1);
    let st = clapPending.get(id);
    if (!st) {
      st = { display: next, pendingDelta: 0, reset: false, timer: 0, inflight: false, ackClaps: -1, ackUntil: 0 };
      clapPending.set(id, st);
    }
    st.display = next;
    st.pendingDelta += 1;
    st.reset = false;
    st.ackUntil = 0;
    applyClapDomInPlace(id, next, { animate: true });
    playClapFx(btn, bSt.count, false);
    clearTimeout(st.timer);
    st.timer = setTimeout(() => flushClap(id, false), CLAP_DEBOUNCE_MS);
  }
  function handleClapReset(id) {
    if (!id) return false;
    if (effectiveClaps(id) <= 0) return false;
    const bSt = clapBurst.get(id);
    if (bSt) { clearTimeout(bSt.timer); clapBurst.delete(id); }
    if (typeof document?.querySelectorAll === "function") {
      for (const fl of document.querySelectorAll(`.clap-btn[data-clap="${CSS.escape(id)}"] .clap-float`)) {
        fl.remove?.();
      }
    }
    let st = clapPending.get(id);
    if (!st) {
      st = { display: 0, pendingDelta: 0, reset: true, timer: 0, inflight: false, ackClaps: -1, ackUntil: 0 };
      clapPending.set(id, st);
    }
    if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
    st.display = 0;
    st.pendingDelta = 0;
    st.reset = true;
    st.ackUntil = 0;
    applyClapDomInPlace(id, 0);
    toast(tx("clap.cleared", "已取消点赞"), "");
    flushClap(id, false);
    return true;
  }
  // Lightweight monochrome SVG downvote toggle + ephemeral "Add note" link (zero-token, silent sync).
  const DOWNVOTE_NOTE_TTL_MS = 5500;
  const DOWNVOTE_NOTE_RESUME_MS = 1800;
  const DOWNVOTE_NOTE_CLOSE_MS = 220;
  const downvotePending = new Map(); // id -> { display, desired, dirty, inflight, ackVal, ackUntil, prevClaps }
  const downvoteNotePrompt = new Map(); // id -> { timer, hovered, focused }
  function downvoteTitle(on) {
    return on ? tx("downvote.activeTitle", "取消点踩") : tx("downvote.title", "点踩");
  }
  function downvoteAriaLabel() {
    return tx("downvote.aria", "给这条回复点踩");
  }
  function serverDownvotedOf(id, entry = null) {
    if (entry && typeof entry === "object") return entryDownvoted(entry);
    if (!id) return false;
    const hit = findChatEntryById(id);
    return entryDownvoted(hit);
  }
  function effectiveDownvoted(id, entry = null) {
    if (!id) return false;
    const st = downvotePending.get(id);
    if (st) return !!st.display;
    return serverDownvotedOf(id, entry);
  }
  function isDownvoteNoteActive(id) {
    return !!(id && downvoteNotePrompt.has(id));
  }
  function downvoteLocalFingerprint() {
    if (!downvotePending.size && !downvoteNotePrompt.size) return "";
    const parts = [];
    for (const [id, st] of downvotePending) parts.push(`${id}:${st.display ? 1 : 0}`);
    for (const id of downvoteNotePrompt.keys()) parts.push(`n:${id}`);
    parts.sort();
    return parts.join(",");
  }
  function reconcileDownvoteLocal(entries) {
    if (!downvotePending.size) return;
    const byId = new Map();
    for (const e of entries || []) {
      if (e?.id) byId.set(e.id, entryDownvoted(e));
    }
    const now = Date.now();
    for (const [id, st] of downvotePending) {
      if (st.inflight || st.dirty) continue;
      if (byId.has(id) && byId.get(id) === !!st.display) {
        downvotePending.delete(id);
      } else if (st.ackUntil && now > st.ackUntil) {
        downvotePending.delete(id);
      }
    }
  }
  function updateOlderEntryDownvoted(id, downvoted) {
    const hit = findChatEntryById(id);
    const keep = Array.isArray(hit?.reactions)
      ? hit.reactions.filter((r) => !(r && (r.by === "you" || !r.by) && (r.kind === "clap" || r.kind === "downvote")))
      : [];
    if (downvoted) keep.push({ kind: "downvote", by: "you" });
    updateOlderEntryReactions(id, keep);
  }
  function setDownvoteNoteVisibility(noteBtn, show, opts = null) {
    if (!noteBtn) return;
    const lbl = tx("downvote.addNote", "补一句");
    const tip = tx("downvote.addNoteTitle", "引用这条回复补充说明");
    if (noteBtn.textContent !== lbl) noteBtn.textContent = lbl;
    if (noteBtn.getAttribute?.("title") !== tip) noteBtn.setAttribute?.("title", tip);
    if (show) {
      if (noteBtn._dvCloseTimer) { clearTimeout(noteBtn._dvCloseTimer); noteBtn._dvCloseTimer = 0; }
      noteBtn.removeAttribute?.("data-closing");
      noteBtn.hidden = false;
      return;
    }
    if (opts?.immediate) {
      if (noteBtn._dvCloseTimer) { clearTimeout(noteBtn._dvCloseTimer); noteBtn._dvCloseTimer = 0; }
      noteBtn.removeAttribute?.("data-closing");
      noteBtn.hidden = true;
      return;
    }
    if (opts?.animate) {
      if (noteBtn.hidden) return;
      if (canTransitionDisplay()) {
        noteBtn.removeAttribute?.("data-closing");
        noteBtn.hidden = true;
      } else {
        noteBtn.setAttribute?.("data-closing", "");
        if (noteBtn._dvCloseTimer) clearTimeout(noteBtn._dvCloseTimer);
        noteBtn._dvCloseTimer = setTimeout(() => {
          noteBtn._dvCloseTimer = 0;
          if (noteBtn.hasAttribute?.("data-closing")) {
            noteBtn.removeAttribute?.("data-closing");
            noteBtn.hidden = true;
          }
        }, prefersReducedMotion() ? 100 : DOWNVOTE_NOTE_CLOSE_MS);
      }
      return;
    }
    if (!noteBtn.hasAttribute?.("data-closing")) {
      noteBtn.hidden = true;
    }
  }
  function applyDownvoteBtnState(btn, on, noteActive = false, noteEl = null, opts = null) {
    if (!btn) return;
    const active = !!on;
    btn.classList?.toggle?.("on", active);
    if (btn.dataset) btn.dataset.downvoted = active ? "1" : "0";
    const pressed = String(active);
    if (btn.getAttribute?.("aria-pressed") !== pressed) btn.setAttribute?.("aria-pressed", pressed);
    const t = downvoteTitle(active);
    if (btn.getAttribute?.("title") !== t) btn.setAttribute?.("title", t);
    const a = downvoteAriaLabel();
    if (btn.getAttribute?.("aria-label") !== a) btn.setAttribute?.("aria-label", a);
    const sayEl = btn.closest?.(".say");
    if (sayEl) sayEl.classList?.toggle?.("has-downvote", active);
    const noteBtn = noteEl || btn.parentNode?.querySelector?.(".dv-note-btn[data-dv-note]") || null;
    if (noteBtn) setDownvoteNoteVisibility(noteBtn, active && !!noteActive, opts);
  }
  function applyDownvoteDomInPlace(id, on, opts = null) {
    if (!id || typeof document?.querySelectorAll !== "function") return;
    const noteActive = opts && typeof opts.noteActive === "boolean" ? opts.noteActive : isDownvoteNoteActive(id);
    const escId = CSS.escape(id);
    const seenNotes = new Set();
    for (const btn of document.querySelectorAll(`.downvote-btn[data-downvote="${escId}"]`)) {
      const nb = btn.parentNode?.querySelector?.(".dv-note-btn[data-dv-note]") || null;
      if (nb) seenNotes.add(nb);
      applyDownvoteBtnState(btn, on, noteActive, nb, opts);
    }
    for (const nb of document.querySelectorAll(`.dv-note-btn[data-dv-note="${escId}"]`)) {
      if (!seenNotes.has(nb)) setDownvoteNoteVisibility(nb, !!on && !!noteActive, opts);
    }
  }
  function playDownvoteFx(btn) {
    if (!btn || !btn.classList || prefersReducedMotion()) return;
    btn._dvPopAlt = !btn._dvPopAlt;
    btn.classList.remove("dv-pop-a", "dv-pop-b");
    btn.classList.add(btn._dvPopAlt ? "dv-pop-a" : "dv-pop-b");
    clearTimeout(btn._dvPopTimer);
    btn._dvPopTimer = setTimeout(() => {
      btn.classList.remove("dv-pop-a", "dv-pop-b");
    }, 260);
  }
  function scheduleDownvoteNoteHide(id, st, delayMs = DOWNVOTE_NOTE_TTL_MS) {
    if (!st) return;
    if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
    st.timer = setTimeout(() => {
      st.timer = 0;
      if (downvoteNotePrompt.get(id) !== st) return;
      if (st.hovered || st.focused) return;
      downvoteNotePrompt.delete(id);
      applyDownvoteDomInPlace(id, effectiveDownvoted(id), { noteActive: false, animate: true });
    }, delayMs);
  }
  function showDownvoteNotePrompt(id) {
    if (!id) return;
    for (const [otherId] of [...downvoteNotePrompt.entries()]) {
      if (otherId !== id) hideDownvoteNotePrompt(otherId, { immediate: true });
    }
    const prev = downvoteNotePrompt.get(id);
    if (prev?.timer) clearTimeout(prev.timer);
    const st = { timer: 0, hovered: false, focused: false };
    downvoteNotePrompt.set(id, st);
    scheduleDownvoteNoteHide(id, st, DOWNVOTE_NOTE_TTL_MS);
  }
  function hideDownvoteNotePrompt(id, opts = null) {
    if (!id) return;
    const st = downvoteNotePrompt.get(id);
    if (st) {
      if (st.timer) clearTimeout(st.timer);
      downvoteNotePrompt.delete(id);
    }
    applyDownvoteDomInPlace(id, effectiveDownvoted(id), {
      noteActive: false,
      immediate: opts?.immediate !== false,
      animate: opts?.immediate === false,
    });
  }
  function setDownvoteNoteHold(id, kind, on) {
    const st = id ? downvoteNotePrompt.get(id) : null;
    if (!st) return;
    if (kind === "hover") st.hovered = !!on;
    else if (kind === "focus") st.focused = !!on;
    if (st.hovered || st.focused) {
      if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
    } else if (!st.timer) {
      scheduleDownvoteNoteHide(id, st, DOWNVOTE_NOTE_RESUME_MS);
    }
  }
  async function flushDownvote(id, keepalive = false) {
    const st = downvotePending.get(id);
    if (!st || !st.dirty) return;
    if (st.inflight && !keepalive) return;
    const desired = !!st.desired;
    st.dirty = false;
    const payload = desired
      ? { entry_id: id, kind: "downvote", by: "you" }
      : { entry_id: id, kind: "downvote", by: "you", remove: true };
    if (keepalive && typeof fetch === "function") {
      try {
        fetch("/api/super/react", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          credentials: "same-origin",
          body: JSON.stringify(payload),
          keepalive: true,
        }).catch(() => {});
      } catch {}
      return;
    }
    st.inflight = true;
    try {
      const res = await api("/api/super/react", { body: payload });
      const srvDownvoted = Array.isArray(res?.reactions)
        ? entryDownvoted(res)
        : (typeof res?.downvoted === "boolean" ? res.downvoted : desired);
      const srvClaps = Array.isArray(res?.reactions)
        ? entryClaps(res)
        : (typeof res?.claps === "number" ? clampClaps(res.claps) : null);
      if (Array.isArray(res?.reactions)) {
        updateOlderEntryReactions(id, res.reactions);
      } else {
        updateOlderEntryDownvoted(id, srvDownvoted);
        if (srvClaps !== null) updateOlderEntryClaps(id, srvClaps);
      }
      if (downvotePending.get(id) === st) {
        if (!st.dirty) {
          st.display = srvDownvoted;
          st.ackVal = srvDownvoted;
          st.ackUntil = Date.now() + 2500;
          st.prevClaps = null;
          applyDownvoteDomInPlace(id, srvDownvoted);
          if (srvClaps !== null) applyClapDomInPlace(id, srvClaps);
        }
      }
    } catch (err) {
      if (downvotePending.get(id) === st) {
        const restoreClaps = st.prevClaps;
        downvotePending.delete(id);
        hideDownvoteNotePrompt(id, { immediate: true });
        applyDownvoteDomInPlace(id, serverDownvotedOf(id), { noteActive: false, immediate: true });
        if (typeof restoreClaps === "number" && restoreClaps > 0) {
          clapPending.delete(id);
          applyClapDomInPlace(id, serverClapsOf(id));
        }
      }
      toast(err?.message || tx("downvote.saveFailed", "点踩保存失败"), "attn");
    } finally {
      if (downvotePending.get(id) === st) {
        st.inflight = false;
        if (st.dirty) flushDownvote(id, false);
      }
    }
  }
  function flushAllPendingDownvotes(keepalive = false) {
    for (const [id, st] of [...downvotePending.entries()]) {
      if (st.dirty) flushDownvote(id, keepalive);
    }
  }
  function handleDownvoteClick(id, btn) {
    if (!id) return;
    const next = !effectiveDownvoted(id);
    let prevClaps = null;
    if (next) {
      const curClaps = effectiveClaps(id);
      if (curClaps > 0) {
        prevClaps = curClaps;
        const bSt = clapBurst.get(id);
        if (bSt) { clearTimeout(bSt.timer); clapBurst.delete(id); }
        if (typeof document?.querySelectorAll === "function") {
          for (const fl of document.querySelectorAll(`.clap-btn[data-clap="${CSS.escape(id)}"] .clap-float`)) {
            fl.remove?.();
          }
        }
        const cSt = clapPending.get(id);
        if (cSt?.timer) { clearTimeout(cSt.timer); cSt.timer = 0; }
        clapPending.set(id, { display: 0, pendingDelta: 0, reset: false, timer: 0, inflight: false, ackClaps: 0, ackUntil: Date.now() + 2500 });
        applyClapDomInPlace(id, 0);
      }
      showDownvoteNotePrompt(id);
    } else {
      const existing = downvoteNotePrompt.get(id);
      if (existing) {
        if (existing.timer) clearTimeout(existing.timer);
        downvoteNotePrompt.delete(id);
      }
    }
    let st = downvotePending.get(id);
    if (!st) {
      st = { display: next, desired: next, dirty: true, inflight: false, ackVal: false, ackUntil: 0, prevClaps };
      downvotePending.set(id, st);
    } else {
      st.display = next;
      st.desired = next;
      st.dirty = true;
      st.ackUntil = 0;
      if (prevClaps !== null) st.prevClaps = prevClaps;
    }
    applyDownvoteDomInPlace(id, next, { noteActive: next && isDownvoteNoteActive(id), immediate: !next });
    playDownvoteFx(btn);
    flushDownvote(id, false);
  }
  function handleDownvoteNoteClick(id) {
    if (!id) return;
    hideDownvoteNotePrompt(id, { immediate: true });
    const e = findChatEntryById(id);
    if (!e) return;
    if (replyTo?.mode === "supplement" && replyTo.entry !== e.id) {
      const inp = $("#super-input");
      if (inp) {
        setInlineDraft(replyTo.entry, inp.value);
        inp.value = "";
        grow(inp);
      }
    }
    setReply(e, { mode: "quote" });
  }
