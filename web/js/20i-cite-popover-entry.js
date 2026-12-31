  function syncComposerRefButtons() {
    const hashBtn = $("#super-ref-hash");
    const atBtn = $("#super-ref-at");
    const paired = hasPairedPals();
    const open = !!citeSuggestState?.open;
    const floating = !!citeSuggestState?.floating;
    const mode = citeSuggestState?.mode || "";
    if (atBtn) {
      const shouldHide = !paired;
      if (atBtn.hidden !== shouldHide) atBtn.hidden = shouldHide;
      const atActive = open && !floating && mode === "at";
      atBtn.classList?.toggle?.("is-active", !shouldHide && atActive);
    }
    if (hashBtn) {
      const hashActive = open && !floating && mode === "hash";
      hashBtn.classList?.toggle?.("is-active", hashActive);
    }
    if (!paired && open && mode === "at") {
      closeSuperCiteSuggest({ clearDismiss: true });
    }
  }

  function isCompetingSlashMenuOpen(input) {
    if (citeSuggestState.activeMenuKind && citeSuggestState.activeMenuKind !== "cite") return true;
    if (input && input.id !== "super-input") return false;
    const val = String(input?.value || "");
    const caret = typeof input?.selectionStart === "number" ? input.selectionStart : val.length;
    if (/^\/[^\s]*$/.test(val.slice(0, caret))) return true;
    if (typeof document !== "undefined" && typeof document.querySelectorAll === "function") {
      try {
        const nodes = document.querySelectorAll('#slash-menu:not([hidden]), .slash-menu:not([hidden]), [data-composer-menu="slash"]:not([hidden])');
        for (const n of nodes || []) {
          if (n && !n.hidden && n.getAttribute?.("aria-hidden") !== "true") return true;
        }
      } catch {}
    }
    return false;
  }

  function notifyComposerMenuState(kind, open) {
    if (open) {
      citeSuggestState.activeMenuKind = kind || "";
      if (kind !== "cite") closeSuperCiteSuggest();
    } else if (!kind || citeSuggestState.activeMenuKind === kind) {
      citeSuggestState.activeMenuKind = "";
    }
  }

  function isSuperCiteSuggestOpen() {
    return !!citeSuggestState.open && citeSuggestState.items.length > 0;
  }

  function restoreCiteSuggestHome(pop) {
    if (!pop) return;
    const wrap = $("#cite-suggest-wrap");
    if (wrap && pop.parentElement !== wrap && typeof wrap.appendChild === "function") {
      wrap.appendChild(pop);
    }
    pop.classList?.remove?.("is-floating");
    if (pop.dataset) delete pop.dataset.placement;
    if (pop.style) {
      pop.style.top = "";
      pop.style.bottom = "";
      pop.style.left = "";
      pop.style.right = "";
      pop.style.width = "";
      pop.style.maxHeight = "";
    }
  }

  function clearInputSuggestAria(inp) {
    if (!inp) return;
    if (inp.getAttribute?.("aria-expanded") === "true") inp.setAttribute?.("aria-expanded", "false");
    if (inp.getAttribute?.("aria-activedescendant") != null) inp.removeAttribute?.("aria-activedescendant");
  }

  function closeSuperCiteSuggest(opts = null) {
    const wasOpen = citeSuggestState.open;
    const prevTarget = citeSuggestState.targetInp;
    const prevMode = citeSuggestState.mode;
    if (opts?.dismissAt != null) {
      citeSuggestState.dismissedHashPos = opts.dismissAt;
      citeSuggestState.dismissedInput = opts.targetInp || prevTarget || $("#super-input");
      citeSuggestState.dismissedMode = opts.mode || prevMode || "hash";
    }
    if (opts?.clearDismiss) {
      citeSuggestState.dismissedHashPos = -1;
      citeSuggestState.dismissedInput = null;
      citeSuggestState.dismissedMode = "";
    }
    const pop = $("#cite-suggest");
    if (!wasOpen) {
      citeSuggestState.trigger = null;
      citeSuggestState.targetInp = null;
      citeSuggestState.anchorEl = null;
      citeSuggestState.floating = false;
      citeSuggestState.topicCount = 0;
      citeSuggestState.circleCount = 0;
      if (citeSuggestState.activeMenuKind === "cite") citeSuggestState.activeMenuKind = "";
      if (pop && (!pop.hidden || pop.childNodes?.length || pop.classList?.contains?.("is-floating"))) {
        if (!pop.hidden) pop.hidden = true;
        if (pop.childNodes?.length) pop.replaceChildren?.();
        restoreCiteSuggestHome(pop);
      }
      clearInputSuggestAria(prevTarget);
      clearInputSuggestAria($("#super-input"));
      $("#super-ref-hash")?.classList?.remove?.("is-active");
      $("#super-ref-at")?.classList?.remove?.("is-active");
      return false;
    }
    citeSuggestState.open = false;
    citeSuggestState.items = [];
    citeSuggestState.topicCount = 0;
    citeSuggestState.circleCount = 0;
    citeSuggestState.activeIdx = 0;
    citeSuggestState.trigger = null;
    citeSuggestState.targetInp = null;
    citeSuggestState.anchorEl = null;
    citeSuggestState.floating = false;
    if (citeSuggestState.activeMenuKind === "cite") citeSuggestState.activeMenuKind = "";
    if (pop) {
      if (!pop.hidden) pop.hidden = true;
      if (pop.childNodes?.length) pop.replaceChildren?.();
      restoreCiteSuggestHome(pop);
    }
    clearInputSuggestAria(prevTarget);
    const mainInp = $("#super-input");
    if (mainInp && mainInp !== prevTarget) {
      clearInputSuggestAria(mainInp);
    } else if (mainInp && mainInp.getAttribute?.("aria-expanded") !== "false") {
      mainInp.setAttribute?.("aria-expanded", "false");
    }
    $("#super-ref-hash")?.classList?.remove?.("is-active");
    $("#super-ref-at")?.classList?.remove?.("is-active");
    if (typeof syncComposerSuggest === "function") syncComposerSuggest();
    return true;
  }

  function isFloatingRefHostVisible(anchor) {
    if (!anchor || anchor.isConnected === false || anchor.hidden || anchor.hasAttribute?.("data-closing")) return false;
    if (view !== "collie") return false;
    const boxId = anchor.dataset?.inlineBox || anchor.closest?.("[data-inline-box]")?.dataset?.inlineBox || "";
    if (boxId && typeof openInlineDecisionId !== "undefined" && openInlineDecisionId !== boxId) return false;
    const vCollie = $("#v-collie");
    if (vCollie && (vCollie.hidden || vCollie.classList?.contains?.("is-parked") || vCollie.classList?.contains?.("is-today-view"))) {
      return false;
    }
    if (anchor.closest?.("[hidden], .is-parked, .is-today-view, .is-layout-parked")) return false;
    return true;
  }

  function closeInlineRefSuggest() {
    if (citeSuggestState?.open && citeSuggestState.floating) {
      closeSuperCiteSuggest({ clearDismiss: true });
    }
  }

  function repositionFloatingRefSuggestIfOpen() {
    if (!citeSuggestState?.open || !citeSuggestState.floating) return;
    const pop = $("#cite-suggest");
    const anchor = citeSuggestState.anchorEl || citeSuggestState.targetInp;
    if (!pop || !isFloatingRefHostVisible(anchor) || citeSuggestState.targetInp?.isConnected === false) {
      closeSuperCiteSuggest({ clearDismiss: true });
      return;
    }
    positionFloatingRefSuggest(pop, anchor);
  }

  function reconcileFloatingRefSuggest() {
    if (!citeSuggestState?.open || !citeSuggestState.floating) return;
    repositionFloatingRefSuggestIfOpen();
  }

  function isScrollAncestorOf(scEl, targetEl) {
    if (!scEl || !targetEl) return false;
    if (scEl === document || scEl === window || scEl === document.documentElement || scEl === document.body) return true;
    if (scEl === targetEl) return false;
    if (typeof scEl.contains === "function") return scEl.contains(targetEl);
    let cur = targetEl.parentElement;
    while (cur) {
      if (cur === scEl) return true;
      cur = cur.parentElement;
    }
    return false;
  }

  function isJumpVisuallyShown(el) {
    if (!el || el.hidden || el.hasAttribute?.("data-closing")) return false;
    if ($("#v-collie")?.classList?.contains?.("is-inline-focus") && !el.classList?.contains?.("has-lock-new")) {
      return false;
    }
    try {
      if (typeof getComputedStyle === "function") {
        const cs = getComputedStyle(el);
        if (cs && (cs.visibility === "hidden" || cs.display === "none" || cs.opacity === "0")) return false;
      }
    } catch {}
    return true;
  }

  function updateCiteSuggestActiveDOM(opts = null) {
    const pop = $("#cite-suggest");
    const inp = citeSuggestState.targetInp || $("#super-input");
    if (!pop || !citeSuggestState.open) return;
    const shouldScroll = !!opts?.scroll;
    const btns = pop.querySelectorAll?.(".cite-suggest-item") || [];
    let activeId = "";
    for (let i = 0; i < btns.length; i++) {
      const on = i === citeSuggestState.activeIdx;
      btns[i].classList?.toggle?.("is-active", on);
      btns[i].setAttribute?.("aria-selected", on ? "true" : "false");
      if (on) {
        activeId = btns[i].id || "";
        if (shouldScroll) btns[i].scrollIntoView?.({ block: "nearest" });
      }
    }
    if (inp) {
      if (activeId) inp.setAttribute?.("aria-activedescendant", activeId);
      else inp.removeAttribute?.("aria-activedescendant");
    }
  }

  function readComposerVP() {
    const vv = typeof window !== "undefined" ? window.visualViewport : null;
    const vpLeft = vv && typeof vv.offsetLeft === "number" ? vv.offsetLeft : 0;
    const vpTop = vv && typeof vv.offsetTop === "number" ? vv.offsetTop : 0;
    const vpW = (vv && vv.width > 0) ? vv.width : (window.innerWidth || document.documentElement?.clientWidth || 1024);
    const vpH = (vv && vv.height > 0) ? vv.height : (window.innerHeight || document.documentElement?.clientHeight || 768);
    let safeTop = vpTop + 8;
    const headEl = $("#v-collie .d-head");
    if (headEl && !headEl.hidden && typeof headEl.getBoundingClientRect === "function") {
      const hr = headEl.getBoundingClientRect();
      if (hr && hr.height > 0 && hr.bottom > safeTop && hr.bottom < vpTop + vpH * 0.45) {
        safeTop = Math.max(safeTop, hr.bottom + 6);
      }
    }
    return { vpLeft, vpTop, vpW, vpH, safeTop };
  }

  function syncComposerPopoverBounds(pop, opts = null) {
    if (!pop || pop.hidden || !pop.style) return;
    const { vpH, safeTop } = readComposerVP();
    const anchor = $("#super-composer")?.querySelector?.(".cbox") || $("#super-composer") || pop.parentElement;
    const ar = anchor?.getBoundingClientRect?.();
    const coarse = narrow() || (typeof isCoarsePrimary === "function" && isCoarsePrimary());
    const avail = ar && ar.top > safeTop ? Math.floor(ar.top - safeTop - (coarse ? 6 : 10)) : Math.floor(vpH * 0.45);
    const compact = vpH <= 540 || avail <= 220;
    if (!opts?.skipCompact) pop.classList?.toggle?.("is-compact", compact);
    const maxCap = typeof opts?.maxCap === "number" ? opts.maxCap : (compact ? 220 : 292);
    const minCap = typeof opts?.minCap === "number" ? opts.minCap : 112;
    const cap = Math.min(maxCap, Math.max(minCap, avail));
    pop.style.maxHeight = cap + "px";
  }

  function clearSlashMenuBounds() {
    const sm = $("#slash-menu");
    if (!sm) return;
    sm.classList?.remove?.("is-compact");
    if (sm.style) sm.style.maxHeight = "";
  }

  function syncOpenComposerPopovers() {
    const pop = $("#cite-suggest");
    if (citeSuggestState?.open && pop && !pop.hidden) {
      if (citeSuggestState.floating) repositionFloatingRefSuggestIfOpen();
      else syncComposerPopoverBounds(pop);
    }
    if (citeSuggestState?.activeMenuKind === "slash") {
      const sm = $("#slash-menu");
      if (sm && !sm.hidden) syncComposerPopoverBounds(sm);
    }
    const pl = $("#pending-list");
    if (typeof pendingOpen !== "undefined" && pendingOpen && pl && !pl.hidden) {
      const coarse = narrow() || (typeof isCoarsePrimary === "function" && isCoarsePrimary());
      syncComposerPopoverBounds(pl, { skipCompact: true, maxCap: coarse ? 380 : 340, minCap: 44 });
    }
  }
  var _runSyncComposerPopovers = null;
  function scheduleSyncComposerPopovers() {
    if (citeSuggestState?.open || (typeof pendingOpen !== "undefined" && pendingOpen) || citeSuggestState?.activeMenuKind === "slash") {
      (_runSyncComposerPopovers || (_runSyncComposerPopovers = typeof rafThrottle === "function" ? rafThrottle(syncOpenComposerPopovers) : syncOpenComposerPopovers))();
    }
  }

  function positionFloatingRefSuggest(pop, anchorEl) {
    if (!pop || !anchorEl || typeof anchorEl.getBoundingClientRect !== "function") return;
    const rect = anchorEl.getBoundingClientRect();
    if (!rect || (rect.width <= 0 && rect.height <= 0)) return;
    const { vpLeft, vpTop, vpW, vpH, safeTop } = readComposerVP();
    const margin = 8;
    const gap = 6;
    let safeBottom = vpTop + vpH - margin;
    const compEl = $("#super-composer");
    if (compEl && !compEl.hidden && typeof compEl.getBoundingClientRect === "function") {
      const cr = compEl.getBoundingClientRect();
      if (cr && cr.height > 0 && cr.top > safeTop && cr.top < safeBottom && cr.top >= rect.top) {
        safeBottom = Math.min(safeBottom, cr.top - 6);
      }
    }
    const jumpEl = $("#super-jump");
    if (isJumpVisuallyShown(jumpEl) && typeof jumpEl.getBoundingClientRect === "function") {
      const jr = jumpEl.getBoundingClientRect();
      if (jr && jr.height > 0 && jr.top >= rect.bottom && jr.top < safeBottom) {
        safeBottom = Math.min(safeBottom, jr.top - 6);
      }
    }
    const maxCap = Math.min(292, Math.max(140, Math.round(vpH * 0.42)));
    const availW = Math.max(200, vpW - margin * 2);
    const width = Math.min(availW, Math.max(260, Math.min(720, Math.round(rect.width || availW))));
    const left = Math.max(vpLeft + margin, Math.min(vpLeft + vpW - margin - width, Math.round(rect.left)));
    if (pop.style) {
      pop.style.left = left + "px";
      pop.style.right = "auto";
      pop.style.width = width + "px";
      pop.style.maxHeight = maxCap + "px";
    }
    const spaceBelow = Math.max(0, safeBottom - (rect.bottom + gap));
    const spaceAbove = Math.max(0, (rect.top - gap) - safeTop);
    const estH = Math.min(maxCap, Math.max(44, (pop.scrollHeight || (citeSuggestState.items.length * 36 + 32))));
    const openUp = spaceBelow < estH && spaceAbove > spaceBelow;
    const chosenSpace = openUp ? spaceAbove : spaceBelow;
    const availH = Math.min(maxCap, Math.max(44, Math.floor(chosenSpace)));
    const actualH = Math.min(availH, estH);
    const top = openUp
      ? (chosenSpace >= 44 ? Math.max(safeTop, Math.round(rect.top - gap - actualH)) : Math.max(vpTop, Math.round(rect.top - gap - actualH)))
      : Math.round(rect.bottom + gap);
    pop.classList?.toggle?.("is-compact", vpH <= 540 || availH <= 220);
    if (pop.dataset) pop.dataset.placement = openUp ? "top" : "bottom";
    if (pop.style) {
      pop.style.top = top + "px";
      pop.style.bottom = "auto";
      pop.style.maxHeight = availH + "px";
    }
  }

  function renderSuggestOptionHTML(item, idx, active, mode) {
    const optId = `cite-suggest-opt-${idx}`;
    if (mode === "at") {
      const ico = item.kind === "circle" ? ICON_CITE_SUGGEST_CIRCLE : ICON_CITE_SUGGEST_PAL;
      const sum = item.summary ? `<span class="cs-sum">${esc(item.summary)}</span>` : "";
      return `<button type="button" role="option" id="${optId}" class="cite-suggest-item${active ? " is-active" : ""}" data-cite-idx="${idx}" data-cite-id="${esc(item.id)}" data-cite-kind="${esc(item.kind || "peer")}" aria-selected="${active ? "true" : "false"}" tabindex="-1">${ico}<span class="cs-lbl">${esc(item.name || item.label)}</span>${sum}</button>`;
    }
    const isTopic = item.kind === "topic";
    const ico = isTopic ? ICON_CITE_SUGGEST_TOPIC : ICON_CITE_SUGGEST_ARROW;
    const dot = item.isPending ? `<span class="cite-pending-dot" aria-hidden="true"></span>` : "";
    const sum = item.summary ? `<span class="cs-sum">${esc(item.summary)}</span>` : "";
    const when = item.when ? `<span class="cs-time">${esc(item.when)}</span>` : "";
    return `<button type="button" role="option" id="${optId}" class="cite-suggest-item${active ? " is-active" : ""}" data-cite-idx="${idx}" data-cite-id="${esc(item.id)}" data-cite-kind="${isTopic ? "topic" : "message"}" aria-selected="${active ? "true" : "false"}" tabindex="-1">${ico}<span class="cs-lbl">${esc(item.label)}</span>${dot}${sum}${when}</button>`;
  }

  function renderSuperCiteSuggest() {
    const pop = $("#cite-suggest");
    const inp = citeSuggestState.targetInp || $("#super-input");
    if (!pop) return;
    if (!citeSuggestState.open || !citeSuggestState.items.length) {
      closeSuperCiteSuggest();
      return;
    }
    const mode = citeSuggestState.mode || "hash";
    const ariaLbl = mode === "at"
      ? tx("collie.atSuggestAria", "呼唤好狗友")
      : tx("collie.citeSuggestAria", "引用历史消息");
    if (pop.getAttribute?.("aria-label") !== ariaLbl) pop.setAttribute?.("aria-label", ariaLbl);
    if (pop.dataset) pop.dataset.suggestMode = mode;

    const parts = [];
    if (mode === "at") {
      const cc = citeSuggestState.circleCount || 0;
      if (cc > 0) {
        parts.push(`<div class="cite-suggest-sec" role="presentation">${esc(tx("collie.citeSecCircles", "汪汪队"))}</div>`);
        for (let i = 0; i < cc; i++) {
          parts.push(renderSuggestOptionHTML(citeSuggestState.items[i], i, i === citeSuggestState.activeIdx, "at"));
        }
        if (citeSuggestState.items.length > cc) {
          parts.push(`<div class="cite-suggest-sec" role="presentation">${esc(tx("collie.citeSecPals", "好狗友"))}</div>`);
        }
      } else {
        parts.push(`<div class="cite-suggest-sec" role="presentation">${esc(tx("collie.citeSecPals", "好狗友"))}</div>`);
      }
      for (let i = cc; i < citeSuggestState.items.length; i++) {
        parts.push(renderSuggestOptionHTML(citeSuggestState.items[i], i, i === citeSuggestState.activeIdx, "at"));
      }
    } else {
      const tc = citeSuggestState.topicCount || 0;
      if (tc > 0) {
        parts.push(`<div class="cite-suggest-sec" role="presentation">${esc(tx("collie.citeSecTopics", "话题"))}</div>`);
        for (let i = 0; i < tc; i++) {
          parts.push(renderSuggestOptionHTML(citeSuggestState.items[i], i, i === citeSuggestState.activeIdx, "hash"));
        }
        if (citeSuggestState.items.length > tc) {
          parts.push(`<div class="cite-suggest-sec" role="presentation">${esc(tx("collie.citeSecMessages", "消息"))}</div>`);
        }
      }
      for (let i = tc; i < citeSuggestState.items.length; i++) {
        parts.push(renderSuggestOptionHTML(citeSuggestState.items[i], i, i === citeSuggestState.activeIdx, "hash"));
      }
    }

    if (citeSuggestState.floating) {
      if (pop.parentElement !== document.body && typeof document.body?.appendChild === "function") {
        document.body.appendChild(pop);
      }
      pop.classList?.add?.("is-floating");
    } else {
      restoreCiteSuggestHome(pop);
    }

    pop.innerHTML = parts.join("");
    syncElVH(pop);
    pop.hidden = false;
    if (citeSuggestState.floating) {
      positionFloatingRefSuggest(pop, citeSuggestState.anchorEl || inp);
    } else {
      syncComposerPopoverBounds(pop);
    }
    if (inp) {
      inp.setAttribute?.("aria-controls", "cite-suggest");
      inp.setAttribute?.("aria-autocomplete", "list");
      inp.setAttribute?.("aria-expanded", "true");
      inp.setAttribute?.("aria-activedescendant", `cite-suggest-opt-${citeSuggestState.activeIdx}`);
    }
    $("#super-ref-hash")?.classList?.toggle?.("is-active", !citeSuggestState.floating && mode === "hash");
    $("#super-ref-at")?.classList?.toggle?.("is-active", !citeSuggestState.floating && mode === "at");
    if (typeof syncComposerSuggest === "function") syncComposerSuggest();
  }

  function applySuperInputCiteValue(inp, nextVal, nextCaret) {
    if (!inp) return;
    inp.value = nextVal;
    inp.focus?.({ preventScroll: true });
    if (typeof inp.setSelectionRange === "function") {
      try { inp.setSelectionRange(nextCaret, nextCaret); } catch {}
    } else {
      inp.selectionStart = nextCaret;
      inp.selectionEnd = nextCaret;
    }
    grow(inp);
    if (replyTo?.mode === "supplement" && replyTo.entry) {
      setInlineDraft(replyTo.entry, inp.value);
    }
    try {
      const form = $("#super-composer");
      const hasUp = !!(form?._files || []).some((f) => f && !f.removed && (f.uploading || (!f.path && !f.err)));
      pulseSuperTyping({ hasDraft: !!String(inp.value || "").trim(), uploading: hasUp });
    } catch {}
    try {
      if (typeof Event === "function" && typeof inp.dispatchEvent === "function") {
        inp.dispatchEvent(new Event("input", { bubbles: true }));
      }
    } catch {}
  }

  function applyInlineInputCiteValue(inp, nextVal, nextCaret) {
    if (!inp) return;
    inp.value = nextVal;
    inp.focus?.({ preventScroll: true });
    if (typeof inp.setSelectionRange === "function") {
      try { inp.setSelectionRange(nextCaret, nextCaret); } catch {}
    } else {
      inp.selectionStart = nextCaret;
      inp.selectionEnd = nextCaret;
    }
    if (typeof syncInlineInputState === "function") syncInlineInputState(inp);
    try {
      if (typeof Event === "function" && typeof inp.dispatchEvent === "function") {
        inp.dispatchEvent(new Event("input", { bubbles: true }));
      }
    } catch {}
  }

  function resolveRefTriggerForInput(inp, opts = null) {
    if (!inp) return null;
    const val = String(inp.value || "");
    const isMain = inp.id === "super-input";
    const isInline = !!inp.dataset?.inlineInput;
    const allowAt = opts?.allowAt !== undefined ? !!opts.allowAt : (isMain || isInline);
    if (!val.includes("#") && !(allowAt && val.includes("@"))) return null;
    const caretStart = typeof inp.selectionStart === "number" ? inp.selectionStart : val.length;
    const caretEnd = typeof inp.selectionEnd === "number" ? inp.selectionEnd : caretStart;
    const hashTrig = extractHashCiteTrigger(val, caretStart, caretEnd);
    if (hashTrig) return { mode: "hash", ...hashTrig };
    if (allowAt) {
      const atTrig = extractAtPalTrigger(val, caretStart, caretEnd);
      if (atTrig) return { mode: "at", ...atTrig };
    }
    return null;
  }

  function pickSuperCiteSuggestItem(idx) {
    const inp = citeSuggestState.targetInp || $("#super-input");
    const mode = citeSuggestState.mode || "hash";
    const item = citeSuggestState.items[idx];
    if (!inp || !item) return false;
    const val = String(inp.value || "");
    const liveTrigger = resolveRefTriggerForInput(inp, { allowAt: mode === "at" });
    const trig = (liveTrigger && liveTrigger.mode === mode) ? liveTrigger : citeSuggestState.trigger;
    closeSuperCiteSuggest({ clearDismiss: true });
    if (!trig) return false;
    const res = mode === "at"
      ? insertAtPalTokenIntoValue(val, trig.start, trig.end, item.name || item.label)
      : insertCiteTokenIntoValue(val, trig.start, trig.end, item.label, item.id, { fromHashTrigger: true });
    if (inp.id === "super-input") applySuperInputCiteValue(inp, res.value, res.caret);
    else applyInlineInputCiteValue(inp, res.value, res.caret);
    return true;
  }

  function syncRefSuggestForInput(targetInp, opts = null) {
    const inp = targetInp || $("#super-input");
    if (!inp) return false;
    const isMain = inp.id === "super-input";
    const resolvedAnchor = opts?.anchorEl || (isMain ? null : (inp.closest?.("form.reply-inline[data-inline-box]") || inp));
    if (view !== "collie" || inp.isConnected === false || (!isMain && !isFloatingRefHostVisible(resolvedAnchor))) {
      if (citeSuggestState.open || citeSuggestState.dismissedHashPos !== -1) closeSuperCiteSuggest({ clearDismiss: true });
      return false;
    }
    const ime = inp._imeTracker;
    if (!opts?.force && (ime?.composing || (isMain && superComposing))) {
      return isSuperCiteSuggestOpen() && citeSuggestState.targetInp === inp;
    }
    const trig = resolveRefTriggerForInput(inp, opts);
    if (!trig) {
      if (citeSuggestState.targetInp === inp || (!citeSuggestState.targetInp && isMain) || citeSuggestState.dismissedInput === inp) {
        if (citeSuggestState.open || citeSuggestState.dismissedHashPos !== -1) closeSuperCiteSuggest({ clearDismiss: true });
      }
      return false;
    }
    if (isMain && isCompetingSlashMenuOpen(inp)) {
      if (citeSuggestState.open) closeSuperCiteSuggest();
      return false;
    }
    if (!opts?.clearDismiss
      && citeSuggestState.dismissedHashPos === trig.start
      && citeSuggestState.dismissedMode === trig.mode
      && (!citeSuggestState.dismissedInput || citeSuggestState.dismissedInput === inp)) {
      if (citeSuggestState.open && citeSuggestState.targetInp === inp) closeSuperCiteSuggest();
      return false;
    }
    citeSuggestState.dismissedHashPos = -1;
    citeSuggestState.dismissedInput = null;
    citeSuggestState.dismissedMode = "";

    let items = [];
    let topicCount = 0;
    let circleCount = 0;
    if (trig.mode === "at") {
      if (!hasPairedPals()) {
        if (citeSuggestState.open && citeSuggestState.targetInp === inp) closeSuperCiteSuggest();
        return false;
      }
      const pals = collectPairedPalCandidates();
      if (!pals.length) {
        if (!citeSuggestState.atFetchPending && typeof fetchSuperPeers === "function") {
          citeSuggestState.atFetchPending = true;
          fetchSuperPeers({ maxAgeMs: 5000 }).then(() => {
            citeSuggestState.atFetchPending = false;
            syncComposerRefButtons();
            if (inp.isConnected !== false && (!document.activeElement || document.activeElement === inp)) {
              syncRefSuggestForInput(inp, { force: true });
            }
          }).catch(() => {
            citeSuggestState.atFetchPending = false;
          });
        }
        if (citeSuggestState.open && citeSuggestState.targetInp === inp) closeSuperCiteSuggest();
        return false;
      }
      const allCircles = pals.filter((x) => x.kind === "circle");
      const allPeers = pals.filter((x) => x.kind !== "circle");
      const circleItems = allCircles.length
        ? rankPalCandidates(allCircles, trig.query, { limit: AT_CIRCLE_MAX_ITEMS })
        : [];
      const peerItems = allPeers.length
        ? rankPalCandidates(allPeers, trig.query, { limit: AT_PAL_MAX_ITEMS })
        : [];
      circleCount = circleItems.length;
      items = [...circleItems, ...peerItems];
    } else {
      const topics = rankTopicCiteCandidates(trig.query, { limit: trig.query ? CITE_TOPIC_MAX_ITEMS : CITE_TOPIC_BARE_LIMIT });
      const entries = typeof allKnownEntries === "function" ? allKnownEntries() : [];
      const msgLimit = topics.length > 0
        ? (trig.query ? CITE_MSG_WITH_TOPICS_LIMIT : CITE_MSG_BARE_WITH_TOPICS_LIMIT)
        : CITE_SUGGEST_MAX_ITEMS;
      const msgs = rankCiteCandidates(entries, trig.query, { limit: msgLimit });
      topicCount = topics.length;
      items = [...topics, ...msgs];
    }

    if (!items.length) {
      if (citeSuggestState.open && citeSuggestState.targetInp === inp) closeSuperCiteSuggest();
      return false;
    }

    const prevItem = citeSuggestState.open
      && citeSuggestState.mode === trig.mode
      && citeSuggestState.targetInp === inp
      && citeSuggestState.trigger?.start === trig.start
      ? citeSuggestState.items[citeSuggestState.activeIdx]
      : null;
    const prevKey = prevItem ? `${prevItem.kind || "msg"}:${prevItem.id}` : "";
    const keepIdx = prevKey ? items.findIndex((x) => `${x.kind || "msg"}:${x.id}` === prevKey) : -1;
    if (citeSuggestState.targetInp && citeSuggestState.targetInp !== inp) {
      clearInputSuggestAria(citeSuggestState.targetInp);
    }
    citeSuggestState.open = true;
    citeSuggestState.mode = trig.mode;
    citeSuggestState.trigger = trig;
    citeSuggestState.items = items;
    citeSuggestState.topicCount = topicCount;
    citeSuggestState.circleCount = circleCount;
    citeSuggestState.activeIdx = keepIdx >= 0 ? keepIdx : 0;
    citeSuggestState.targetInp = inp;
    citeSuggestState.floating = !isMain;
    citeSuggestState.anchorEl = resolvedAnchor;
    citeSuggestState.activeMenuKind = "cite";
    if (isMain && pendingOpen) {
      pendingOpen = false;
      renderPendingBar({ skipJump: true });
    }
    try {
      if (typeof CustomEvent === "function" && typeof document?.dispatchEvent === "function") {
        document.dispatchEvent(new CustomEvent("collie:composer-menu-open", { detail: { kind: "cite", mode: trig.mode } }));
      }
    } catch {}
    renderSuperCiteSuggest();
    return true;
  }

  function syncSuperCiteSuggest(opts = null) {
    return syncRefSuggestForInput(opts?.targetInp || $("#super-input"), opts);
  }

  function syncSuperCiteSuggestLang() {
    if (isSuperCiteSuggestOpen()) syncRefSuggestForInput(citeSuggestState.targetInp || $("#super-input"), { force: true });
  }

  function triggerComposerRefButton(ch) {
    if (ch !== "#" && ch !== "@") return false;
    if (ch === "@" && !hasPairedPals()) return false;
    const inp = $("#super-input");
    if (!inp || inp.disabled || inp.readOnly) return false;
    const wantMode = ch === "@" ? "at" : "hash";
    if (isSuperCiteSuggestOpen() && !citeSuggestState.floating && citeSuggestState.targetInp === inp && citeSuggestState.mode === wantMode) {
      closeSuperCiteSuggest({
        dismissAt: citeSuggestState.trigger ? citeSuggestState.trigger.start : -1,
        targetInp: inp,
        mode: wantMode,
      });
      inp.focus?.({ preventScroll: true });
      return false;
    }
    const val = String(inp.value || "");
    const wasFocused = document.activeElement === inp;
    let start = typeof inp.selectionStart === "number" ? inp.selectionStart : val.length;
    let end = typeof inp.selectionEnd === "number" ? inp.selectionEnd : start;
    if (!wasFocused && start === 0 && end === 0 && val.length > 0 && !inp._caretTouched) {
      start = val.length;
      end = val.length;
    }
    const existing = ch === "@"
      ? extractAtPalTrigger(val, start, end)
      : extractHashCiteTrigger(val, start, end);
    if (existing) {
      inp.focus?.({ preventScroll: true });
      if (typeof inp.setSelectionRange === "function") {
        try { inp.setSelectionRange(end, end); } catch {}
      }
      return syncRefSuggestForInput(inp, { force: true, clearDismiss: true });
    }
    const before = val.slice(0, start);
    const after = val.slice(end);
    const needLeadSpace = before.length > 0 && !/[\s\u00A0\u3000]$/.test(before);
    const needTrailSpace = after.length > 0 && /^[\p{L}\p{N}_]/u.test(after);
    const ins = (needLeadSpace ? " " : "") + ch;
    const trail = needTrailSpace ? " " : "";
    const nextVal = before + ins + trail + after;
    const nextCaret = before.length + ins.length;
    inp._caretTouched = true;
    applySuperInputCiteValue(inp, nextVal, nextCaret);
    return syncRefSuggestForInput(inp, { force: true, clearDismiss: true });
  }

  function handleSuperCiteSuggestKeydown(e, ime, inputEl = null) {
    if (!isSuperCiteSuggestOpen()) return false;
    if (inputEl && citeSuggestState.targetInp && citeSuggestState.targetInp !== inputEl) return false;
    if (isIMEComposing(e, ime)) return false;
    if (isPostCompositionSafariEnter(e, ime)) {
      e.preventDefault();
      return true;
    }
    const key = e.key;
    if (key === "ArrowDown") {
      e.preventDefault();
      e.stopPropagation();
      citeSuggestState.activeIdx = (citeSuggestState.activeIdx + 1) % citeSuggestState.items.length;
      updateCiteSuggestActiveDOM({ scroll: true });
      return true;
    }
    if (key === "ArrowUp") {
      e.preventDefault();
      e.stopPropagation();
      citeSuggestState.activeIdx = (citeSuggestState.activeIdx - 1 + citeSuggestState.items.length) % citeSuggestState.items.length;
      updateCiteSuggestActiveDOM({ scroll: true });
      return true;
    }
    if ((key === "Enter" && !e.shiftKey && !e.metaKey && !e.ctrlKey && !e.altKey) || (key === "Tab" && !e.metaKey && !e.ctrlKey && !e.altKey)) {
      e.preventDefault();
      e.stopPropagation();
      e.stopImmediatePropagation?.();
      pickSuperCiteSuggestItem(citeSuggestState.activeIdx);
      return true;
    }
    if (key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      e.stopImmediatePropagation?.();
      closeSuperCiteSuggest({
        dismissAt: citeSuggestState.trigger ? citeSuggestState.trigger.start : -1,
        targetInp: citeSuggestState.targetInp,
        mode: citeSuggestState.mode,
      });
      return true;
    }
    return false;
  }

  function initSuperCiteSuggest() {
    if (citeSuggestState.bound) return;
    citeSuggestState.bound = true;
    const inp = $("#super-input");
    const pop = $("#cite-suggest");
    if (pop) pop.hidden = true;
    syncComposerRefButtons();
    if (!inp || !pop) return;

    const ime = trackIME(inp);
    inp.addEventListener("input", (ev) => {
      inp._caretTouched = true;
      if (ev?.isComposing || ime?.composing || superComposing) return;
      syncRefSuggestForInput(inp);
    });
    inp.addEventListener("compositionend", () => {
      inp._caretTouched = true;
      syncRefSuggestForInput(inp, { force: true });
    });
    inp.addEventListener("click", () => {
      inp._caretTouched = true;
      if (!ime?.composing && !superComposing) syncRefSuggestForInput(inp);
    });
    inp.addEventListener("keyup", (ev) => {
      if (!ev || ime?.composing || ev.isComposing || ev.keyCode === 229) return;
      if (ev.key === "ArrowLeft" || ev.key === "ArrowRight" || ev.key === "Home" || ev.key === "End") {
        syncRefSuggestForInput(inp);
      }
    });
    inp.addEventListener("blur", (ev) => {
      if (!isSuperCiteSuggestOpen() || citeSuggestState.targetInp !== inp) return;
      const now = typeof performance !== "undefined" ? performance.now() : Date.now();
      if (citeSuggestState.pointerInside || now < citeSuggestState.pointerInsideUntil) return;
      const rel = ev?.relatedTarget;
      if (rel && (pop.contains?.(rel) || rel.closest?.(".composer-ref-btn"))) return;
      closeSuperCiteSuggest({ clearDismiss: true });
    });

    for (const refBtn of [$("#super-ref-hash"), $("#super-ref-at")]) {
      if (!refBtn) continue;
      refBtn.addEventListener("mousedown", (ev) => {
        ev.preventDefault();
      });
      refBtn.addEventListener("click", (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
        const ch = refBtn.dataset?.composerRef || (refBtn.id === "super-ref-at" ? "@" : "#");
        triggerComposerRefButton(ch);
      });
    }

    document.addEventListener("click", (ev) => {
      const inlineInp = ev.target?.closest?.("[data-inline-input]");
      if (!inlineInp || inlineInp._imeTracker?.composing) return;
      syncRefSuggestForInput(inlineInp);
    });
    document.addEventListener("keyup", (ev) => {
      const inlineInp = ev.target?.closest?.("[data-inline-input]");
      if (!inlineInp || !ev || inlineInp._imeTracker?.composing || ev.isComposing || ev.keyCode === 229) return;
      if (ev.key === "ArrowLeft" || ev.key === "ArrowRight" || ev.key === "Home" || ev.key === "End") {
        syncRefSuggestForInput(inlineInp);
      }
    });
    document.addEventListener("focusout", (ev) => {
      const inlineInp = ev.target?.closest?.("[data-inline-input]");
      if (!inlineInp || !isSuperCiteSuggestOpen() || citeSuggestState.targetInp !== inlineInp) return;
      const now = typeof performance !== "undefined" ? performance.now() : Date.now();
      if (citeSuggestState.pointerInside || now < citeSuggestState.pointerInsideUntil) return;
      const rel = ev?.relatedTarget;
      if (rel && pop.contains?.(rel)) return;
      closeSuperCiteSuggest({ clearDismiss: true });
    }, true);
    document.addEventListener("scroll", (ev) => {
      if (!citeSuggestState.open || !citeSuggestState.floating) return;
      const t = ev?.target;
      if (t === pop || pop.contains?.(t)) return;
      const activeInp = citeSuggestState.targetInp;
      const anchor = citeSuggestState.anchorEl || activeInp;
      if (t === activeInp || (activeInp && typeof activeInp.contains === "function" && activeInp.contains(t))) return;
      if (!isScrollAncestorOf(t, anchor)) return;
      const now = typeof performance !== "undefined" ? performance.now() : Date.now();
      const isProg = (typeof programmaticScrollUntil === "number" && now < programmaticScrollUntil)
        || (typeof ScrollController !== "undefined" && typeof ScrollController.isProgrammatic === "function" && ScrollController.isProgrammatic(t));
      if (isProg) {
        repositionFloatingRefSuggestIfOpen();
        return;
      }
      closeSuperCiteSuggest({ clearDismiss: true });
    }, { capture: true, passive: true });
    if (typeof bindVPEvents === "function") bindVPEvents(scheduleSyncComposerPopovers);
    else {
      window.addEventListener("resize", scheduleSyncComposerPopovers, { passive: true });
      window.visualViewport?.addEventListener?.("resize", scheduleSyncComposerPopovers, { passive: true });
      window.visualViewport?.addEventListener?.("scroll", scheduleSyncComposerPopovers, { passive: true });
    }

    pop.addEventListener("mousedown", (ev) => {
      ev.preventDefault();
    });
    pop.addEventListener("pointerdown", () => {
      const now = typeof performance !== "undefined" ? performance.now() : Date.now();
      citeSuggestState.pointerInside = true;
      citeSuggestState.pointerInsideUntil = now + 450;
    });
    pop.addEventListener("click", (ev) => {
      const btn = ev.target?.closest?.(".cite-suggest-item[data-cite-idx]");
      citeSuggestState.pointerInside = false;
      citeSuggestState.pointerInsideUntil = 0;
      if (!btn) return;
      ev.preventDefault();
      ev.stopPropagation();
      const idx = Number(btn.dataset.citeIdx);
      if (Number.isInteger(idx) && idx >= 0) pickSuperCiteSuggestItem(idx);
    });
    pop.addEventListener("pointermove", (ev) => {
      if (ev?.pointerType === "touch") return;
      const btn = ev.target?.closest?.(".cite-suggest-item[data-cite-idx]");
      if (!btn) return;
      const idx = Number(btn.dataset.citeIdx);
      if (Number.isInteger(idx) && idx >= 0 && idx < citeSuggestState.items.length && idx !== citeSuggestState.activeIdx) {
        citeSuggestState.activeIdx = idx;
        updateCiteSuggestActiveDOM({ scroll: false });
      }
    });

    document.addEventListener("pointerup", (ev) => {
      if (citeSuggestState.pointerInside && pop.contains?.(ev?.target)) {
        const now = typeof performance !== "undefined" ? performance.now() : Date.now();
        citeSuggestState.pointerInsideUntil = now + 350;
      }
      citeSuggestState.pointerInside = false;
    }, { capture: true, passive: true });
    document.addEventListener("pointercancel", () => {
      citeSuggestState.pointerInside = false;
      citeSuggestState.pointerInsideUntil = 0;
    }, { capture: true, passive: true });
    document.addEventListener("pointerdown", (ev) => {
      if (!isSuperCiteSuggestOpen()) return;
      const t = ev.target;
      const activeInp = citeSuggestState.targetInp || inp;
      if (pop.contains?.(t) || t === activeInp || activeInp?.contains?.(t) || t?.closest?.(".composer-ref-btn")) return;
      citeSuggestState.pointerInside = false;
      citeSuggestState.pointerInsideUntil = 0;
      closeSuperCiteSuggest({ clearDismiss: true });
    }, { capture: true });
    document.addEventListener("collie:composer-menu-open", (ev) => {
      const kind = ev?.detail?.kind || "";
      if (kind && kind !== "cite") {
        notifyComposerMenuState(kind, true);
        scheduleSyncComposerPopovers();
      }
    });
    document.addEventListener("collie:composer-menu-close", (ev) => {
      const kind = ev?.detail?.kind || "";
      notifyComposerMenuState(kind, false);
      if (kind === "slash") clearSlashMenuBounds();
    });
    window.addEventListener("hashchange", () => closeSuperCiteSuggest({ clearDismiss: true }));
    window.__collieComposerMenus = {
      notifyOpen: (kind) => notifyComposerMenuState(kind, true),
      notifyClose: (kind) => notifyComposerMenuState(kind, false),
      closeCite: () => closeSuperCiteSuggest(),
      isCiteOpen: () => isSuperCiteSuggestOpen(),
    };
  }

  function isEditablePasteTarget(el) {
    if (!el || el === document.body || el === document.documentElement) return false;
    const node = el.nodeType === 1 ? el : el.parentElement;
    if (!node) return false;
    if (node.isContentEditable) return true;
    const tag = String(node.tagName || "").toUpperCase();
    if (tag === "INPUT" || tag === "TEXTAREA") return true;
    const ce = node.getAttribute?.("contenteditable");
    if (ce === "" || ce === "true" || ce === "plaintext-only") return true;
    if (node.closest?.('input, textarea, [contenteditable=""], [contenteditable="true"], [contenteditable="plaintext-only"], [data-inline-input]')) return true;
    return false;
  }

  function hasBlockingModalForGlobalPaste() {
    if (isLoginVisible() || $("#app")?.hidden) return true;
    if (superSearchOpen || ($("#super-search") && !$("#super-search").hidden)) return true;
    if (pickOpen || dirCtx) return true;
    if ($("#lightbox")?.open) return true;
    if (document.querySelector?.("dialog[open]")) return true;
    for (const d of document.querySelectorAll?.("dialog") || []) {
      if (d?.open) return true;
    }
    for (const sel of ["#launch", "#int-modal", "#timer-modal", "#mem-import-modal", "#mobile-connect-sheet"]) {
      if ($(sel)?.open) return true;
    }
    for (const m of document.querySelectorAll?.('[aria-modal="true"]') || []) {
      if (m && !m.hidden && m.getAttribute?.("aria-hidden") !== "true") return true;
    }
    for (const ren of document.querySelectorAll?.(".pm-rename-input, .dev-rename-input, [data-rename-input], [data-topic-rename-input]") || []) {
      if (ren && !ren.hidden && !ren.closest?.("[hidden]")) return true;
    }
    if (typeof devRename !== "undefined" && devRename?.key) return true;
    if (activeWorkerKey && $("#worker-drawer") && !$("#worker-drawer").hidden) return true;
    if ($("#file-view") && !$("#file-view").hidden) return true;
    if (notesOpen && (typeof isDockedNotesViewport === "function" ? !isDockedNotesViewport() : (typeof isWideNotesViewport === "function" && !isWideNotesViewport()))) return true;
    return false;
  }

  function findOpenInlineInputForGlobalPaste() {
    const isUsableInline = (inp) => {
      if (!inp || inp.disabled || inp.readOnly || inp.isConnected === false) return false;
      const box = inp.closest?.("[data-inline-box]");
      if (box?.hidden) return false;
      return true;
    };
    if (openInlineDecisionId) {
      const escId = typeof CSS !== "undefined" && typeof CSS.escape === "function" ? CSS.escape(openInlineDecisionId) : openInlineDecisionId;
      const mInp = $("#super-thread")?.querySelector?.(`[data-inline-input="${escId}"]`);
      if (isUsableInline(mInp)) return { kind: "inline", el: mInp, id: openInlineDecisionId };
    }
    const boxes = $("#super-thread")?.querySelectorAll?.("form.reply-inline[data-inline-box]") || [];
    for (const box of boxes) {
      if (box.hidden) continue;
      const inp = box.querySelector?.("[data-inline-input]");
      if (isUsableInline(inp)) {
        return { kind: "inline", el: inp, id: inp.dataset?.inlineInput || box.dataset?.inlineBox || "" };
      }
    }
    return null;
  }

  function resolveGlobalPasteTarget() {
    if (view !== "collie") return null;
    if (hasBlockingModalForGlobalPaste()) return null;

    const inlineHit = findOpenInlineInputForGlobalPaste();
    if (inlineHit) return inlineHit;

    const vCollie = $("#v-collie");
    const superInp = $("#super-input");
    if (superInp && !superInp.disabled && !superInp.readOnly && !vCollie?.hidden && !vCollie?.classList?.contains?.("is-parked")) {
      return { kind: "main", el: superInp, form: $("#super-composer") };
    }
    return null;
  }

  function handleGlobalUnfocusedPaste(ev) {
    if (!ev || ev.defaultPrevented) return;
    if (isEditablePasteTarget(document.activeElement) || isEditablePasteTarget(ev.target)) return;
    const dt = ev.clipboardData;
    if (!dt) return;
    const rawFiles = collectTransferFiles(dt);
    if (rawFiles.length) return;
    const plain = dt.getData?.("text/plain") || "";
    const html = dt.getData?.("text/html") || "";
    if (!plain.trim()) return;
    const hit = resolveGlobalPasteTarget();
    if (!hit || !hit.el) return;

    const richText = extractPastedRichLinks(html, plain);
    const textToInsert = richText !== null ? richText : plain;
    ev.preventDefault();

    const ta = hit.el;
    if (hit.kind === "inline" && hit.id) {
      focusInlineDecisionInput(hit.id);
    } else {
      trackIME(ta);
      bindCompositionGuard(ta);
      ta.focus?.({ preventScroll: true });
      const valLen = String(ta.value || "").length;
      if (valLen > 0 && (typeof ta.selectionStart !== "number" || (ta.selectionStart === 0 && ta.selectionEnd === 0))) {
        try { ta.setSelectionRange?.(valLen, valLen); } catch {}
      }
    }

    if (!insertPastedText(ta, textToInsert)) return;

    if (hit.kind === "inline") {
      syncInlineInputState(ta, { scrollIntoView: true });
    } else if (hit.form?._syncComposerUI) {
      hit.form._syncComposerUI();
    } else {
      grow(ta);
      if (replyTo?.mode === "supplement" && replyTo.entry) setInlineDraft(replyTo.entry, ta.value);
      else setMainComposerDraft(ta.value);
    }
  }

  function hydrateMainComposerDraft() {
    const saved = getMainComposerDraft();
    const superInp = $("#super-input");
    if (!superInp || superInp.value || !saved) return;
    superInp.value = saved;
    $("#super-composer")?._syncComposerUI?.();
  }

  document.addEventListener("paste", handleGlobalUnfocusedPaste);
  hydrateMainComposerDraft();
  initSuperCiteSuggest();
  initSelectionQuoteReply();
  window.CollieI18n?.onChange?.(() => refreshAllForLang());
  boot();
