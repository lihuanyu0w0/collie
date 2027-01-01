  function superAskHTML(a, agent) {
    const { q, blocks } = readDialog(a.question);
    const body = blocks.map((b) => b.code ? `<pre class="ctx-code">${esc(b.text)}</pre>` : `<p>${esc(b.text)}</p>`).join("");
    const choices = a.choices || [];
    const cardText = [a.question || "", a.screen || "", ...choices.map((c) => [c.text, c.label, c.desc].filter(Boolean).join(" "))].join("\n");
    const loginHint = loginAuthHintHTML(cardText);
    const isRouterLogin = agent.name === ROUTER && !!loginHint;
    const bKind = isRouterLogin ? "human" : (typeof resolveBlockedDialogKind === "function" ? resolveBlockedDialogKind(agent, null, a) : "human");
    const headWho = isRouterLogin ? `${cliAuthMeta(agent.kind).engine} CLI` : title(agent);
    const headDotCls = bKind === "quota" ? "dot blocked is-quota-limit" : bKind === "router" ? "dot blocked is-router-handled" : "dot blocked";
    const headVerb = isRouterLogin
      ? tx("collie.askRouterCliSignIn", "底层引擎待登录（非 Collie 本身）")
      : bKind === "quota"
        ? tx("collie.askQuotaLimited", "配额受限")
        : bKind === "router"
          ? tx("collie.askRouterHandling", "待主路由处理")
          : tx("collie.askNeedsConfirm", "需要你确认");
    const askCls = bKind === "quota" ? "ask is-quota-limit" : bKind === "router" ? "ask is-router-handled" : "ask";
    return `<div class="${askCls}" data-pane="${esc(agent.pane_id)}">
      <div class="ask-head"><span class="${headDotCls}"></span><span class="who">${esc(headWho)}</span><span>${esc(headVerb)}</span><span class="spacer"></span>
        <a href="#/p/${encodeURIComponent(agent.pane_id)}">${esc(tx("collie.askOpen", "打开 →"))}</a></div>
      <div class="ask-q"><div class="q">${esc(q)}</div>${body ? `<div class="ctx">${body}</div>` : ""}</div>
      ${choices.length ? `<div class="choices">${choices.map((c, i) => `<button type="button" class="choice ${c.current ? "current" : ""}" data-choice="${i}">
          <span class="n">${esc(c.text || i + 1)}</span><span class="l">${esc(c.label)}${c.desc ? `<span class="d">${esc(c.desc)}</span>` : ""}</span></button>`).join("")}</div>
        <div class="ask-keys"><button type="button" data-k="esc">${esc(tx("collie.askEscCancel", "Esc 取消"))}</button></div>`
        : `<div class="ask-keys"><button type="button" data-k="up">↑</button><button type="button" data-k="down">↓</button><button type="button" data-k="esc">Esc</button><button type="button" class="go" data-k="enter">${esc(tx("collie.askConfirm", "确认 ↵"))}</button></div>`}
      ${loginHint}
    </div>`;
  }

  function extractWorkerTargetFromEl(a) {
    if (!a || a.id === "wd-popout" || a.closest?.("#worker-drawer")) return null;
    const href = a.getAttribute?.("href") || "";
    const directWorker = String(a.dataset?.openWorker || a.dataset?.sideWorker || a.dataset?.railWorker || a.dataset?.worker || a.dataset?.tdWorker || a.dataset?.npWorker || "").trim();
    const archiveOnly = a.dataset?.archiveOnly === "1";
    if (archiveOnly) {
      const histId = String(a.dataset?.histId || "").trim()
        || (href.startsWith("#/h/") ? decodeURIComponent(href.slice(4)).trim() : "");
      if (histId) return { worker: directWorker !== ROUTER ? directWorker : "", paneId: "", histId, archiveOnly: true };
    }
    if (directWorker && directWorker !== ROUTER) {
      const paneId = String(a.dataset?.paneId || a.dataset?.railPane || "").trim()
        || (href.startsWith("#/p/") ? decodeURIComponent(href.slice(4)).trim() : "")
        || paneOf(directWorker) || "";
      const histId = String(a.dataset?.histId || "").trim()
        || (href.startsWith("#/h/") ? decodeURIComponent(href.slice(4)).trim() : "");
      return { worker: directWorker, paneId, histId };
    }
    if (a.classList?.contains("event")) {
      const ref = String(a.dataset?.ref || "").trim();
      if (ref && ref !== ROUTER && !ref.startsWith("h:") && !isPeerRef(ref)) {
        const paneId = href.startsWith("#/p/") ? decodeURIComponent(href.slice(4)) : (paneOf(ref) || "");
        const histId = href.startsWith("#/h/") ? decodeURIComponent(href.slice(4)) : "";
        return { worker: ref, paneId, histId };
      }
    }
    if (href.startsWith("#/w/")) {
      const wName = decodeURIComponent(href.slice(4)).trim();
      if (wName && wName !== ROUTER) {
        return { worker: wName, paneId: paneOf(wName) || "", histId: "" };
      }
    }
    if (href.startsWith("#/p/")) {
      const paneId = decodeURIComponent(href.slice(4)).trim();
      if (paneId) {
        const ag = find(paneId);
        const wName = ag && ag.name && ag.name !== ROUTER ? ag.name : "";
        return { worker: wName, paneId, histId: "" };
      }
    }
    if (href.startsWith("#/h/")) {
      const histId = decodeURIComponent(href.slice(4)).trim();
      const hRec = histId ? hist.find((x) => x.id === histId) : null;
      const wName = String(a.dataset?.ref || hRec?.name || "").trim();
      if (wName && wName !== ROUTER && !wName.startsWith("h:") && !isPeerRef(wName) && (getWorkerLookup().byName.has(wName) || a.classList?.contains("event") || a.closest?.(".mem-crew"))) {
        return { worker: wName, paneId: "", histId };
      }
    }
    return null;
  }

  function openWorkerFromLink(a, ev, fromThreadRoot = "", opts = {}) {
    if (!a || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || ev.button !== 0) return false;
    if (!opts.allowAnyView && view !== "collie") return false;
    const target = extractWorkerTargetFromEl(a);
    if (!target) return false;
    ev.preventDefault();
    const inSuper = !!(a.closest?.("#super-thread") || $("#super-thread")?.contains?.(a));
    const anchorEntryId = inSuper ? (a.closest?.(".msg[data-id], .event[data-id]")?.dataset?.id || "") : "";
    openWorkerDrawer({ worker: target.worker, paneId: target.paneId, histId: target.histId, archiveOnly: !!target.archiveOnly, fromThreadRoot, anchorEntryId });
    return true;
  }

  $("#super-thread").addEventListener("click", async (e) => {
    const msgSgBtn = e.target.closest?.(".msg-suggest");
    if (msgSgBtn) {
      e.preventDefault();
      e.stopPropagation();
      acceptComposerSuggest(msgSgBtn.dataset?.msgSuggest || "");
      return;
    }
    const dismissNudge = e.target.closest?.('[data-act="dismiss-mobile-nudge"]');
    if (dismissNudge) {
      e.preventDefault();
      e.stopPropagation();
      store.set("nudge.mobileDismissed", true);
      renderSuper({ force: true });
      return;
    }
    const openMobConn = e.target.closest?.('[data-act="open-mobile-connect"]');
    if (openMobConn) {
      e.preventDefault();
      e.stopPropagation();
      openMobileConnectSheet();
      return;
    }
    const morningYes = e.target.closest?.('[data-act="morning-nudge-yes"]');
    if (morningYes) {
      e.preventDefault();
      e.stopPropagation();
      handleMorningNudgePick(true);
      return;
    }
    const morningNo = e.target.closest?.('[data-act="morning-nudge-no"]');
    if (morningNo) {
      e.preventDefault();
      e.stopPropagation();
      handleMorningNudgePick(false);
      return;
    }
    const peerReqEv = e.target.closest('.event.is-peer-req, .event[data-ref^="peer-req:"]');
    if (peerReqEv) {
      openPeerModal("list");
      return;
    }
    const peerEvSearchBtn = e.target.closest?.("[data-peer-ev-search]");
    if (peerEvSearchBtn) {
      e.preventDefault();
      e.stopPropagation();
      const peerChatEv = peerEvSearchBtn.closest?.('.event.is-peer-chat, .event[data-ref^="peer:"]');
      const peerId = peerEvSearchBtn.dataset.peerEvSearch || parsePeerRef(peerChatEv?.dataset?.ref || "")?.peerId || "";
      if (peerId) {
        searchPeerInChat(peerId, {
          fallbackText: peerChatEv?.querySelector?.(".ev-text")?.textContent || "",
        });
      }
      return;
    }
    const peerBcRetryBtn = e.target.closest?.("[data-peer-bc-retry]");
    if (peerBcRetryBtn) {
      e.preventDefault();
      e.stopPropagation();
      const bcId = peerBcRetryBtn.dataset.peerBcRetry || "";
      const entryId = peerBcRetryBtn.dataset.peerBcEntry || peerBcRetryBtn.closest?.(".event.is-peer-chat")?.dataset?.id || "";
      if (bcId) retryPeerBroadcast(bcId, entryId);
      return;
    }
    const peerEvRetryBtn = e.target.closest?.("[data-peer-ev-retry]");
    if (peerEvRetryBtn) {
      e.preventDefault();
      e.stopPropagation();
      const peerChatEv = peerEvRetryBtn.closest?.('.event.is-peer-chat, .event[data-ref^="peer:"], .event[data-ref^="peer-bc:"]');
      if (peerChatEv) togglePeerEventBody(peerChatEv, { forceRetry: true });
      return;
    }
    const peerChatEv = e.target.closest('.event.is-peer-chat, .event[data-ref^="peer:"], .event[data-ref^="peer-bc:"]');
    if (peerChatEv) {
      if (e.target.closest?.(".ev-peer-detail")) return;
      togglePeerEventBody(peerChatEv);
      return;
    }
    const wkLink = e.target.closest('a[data-open-worker], a.event[href], a.need[href], .ask-head a[href], a[href^="#/w/"], a[href^="#/p/"], a[href^="#/h/"]');
    if (wkLink && openWorkerFromLink(wkLink, e, "")) return;
    const idea = e.target.closest("[data-idea]")?.dataset.idea;
    if (idea) {
      const superInp = $("#super-input");
      if (superInp) {
        superInp.value = idea;
        grow(superInp);
        setMainComposerDraft(idea, { immediate: true });
        $("#super-composer")?._syncComposerUI?.();
        superInp.focus();
      }
    }
  });

  const AGY_EFFORT_RE = /-(low|medium|high|xhigh|max)$/i;
  const PI_THINKING_SUFFIX_RE = /:(off|minimal|low|medium|high|xhigh|max|auto)$/i;
  function agyRejectsEffort(model) {
    const m = (model || "").trim();
    return AGY_EFFORT_RE.test(m) || /orchestrator/i.test(m);
  }
  function effortsFor(info, kind, model) {
    const sel = String(model || "").trim();
    if ((kind === "cursor" || kind === "cursor-agent") && /\[[^\]]*\beffort\s*=/i.test(sel)) return [];
    if ((kind === "agy" || kind === "antigravity") && sel && agyRejectsEffort(sel)) return [];
    if ((kind === "pi" || kind === "omp" || kind === "oh-my-pi") && sel && PI_THINKING_SUFFIX_RE.test(sel)) return [];
    const id = sel || String(info?.default || "").trim();
    const m = id && Array.isArray(info?.models) ? info.models.find((x) => x?.id === id) : null;
    if (m && Array.isArray(m.efforts) && (sel || m.efforts.length)) return m.efforts;
    return Array.isArray(info?.efforts) ? info.efforts : [];
  }
  function defaultModelName(info) {
    const def = info?.default || "";
    if (!def) return "";
    return friendlyModelDisplay(def, { info, keepEffortInName: true }).name || def.split("/").pop();
  }
  function normModelKind(kind) {
    const k = String(kind || "").trim();
    if (k === "antigravity") return "agy";
    if (k === "cursor-agent") return "cursor";
    if (k === "oh-my-pi") return "omp";
    return k;
  }
  function formatRunModelDisplay(run, kind, info = {}) {
    let [model, effort] = run;
    model = String(model || "").trim();
    if (model.toLowerCase() === "default") model = "";
    effort = normalizeEffortValue(effort);
    const own = !model;
    if (own) {
      model = String(info.default || "").trim();
      if (model.toLowerCase() === "default") model = "";
    }
    if (!effort && info.default_effort && effortsFor(info, kind, model).includes(info.default_effort)) {
      effort = normalizeEffortValue(info.default_effort);
    }
    const fm = model ? friendlyModelDisplay(model, { info, kind, effort, keepEffortInName: false }) : { name: "", effort, rawId: "" };
    const modelName = fm.name;
    if (!effort && fm.effort) effort = fm.effort;
    const effortLabel = compactEffortLabel(effort);
    const modelMain = modelName ? modelName + (own ? tx("common.defaultParen", "（默认）") : "") : tx("common.defaultModel", "默认模型");
    const modelEffort = effortLabel;
    const modelStr = modelName ? (effortLabel ? `${modelName} · ${effortLabel}` : modelName) : (effortLabel || modelMain);
    const modelTitle = [engineDisplayName(kind), model || modelName, effortLabel].filter(Boolean).join(" · ");
    return { model, rawModel: model, effort, own, modelName, modelMain, modelEffort, modelStr, modelTitle };
  }
  function emptyModelInfo(kind) {
    const k = normModelKind(kind);
    return {
      models: [],
      efforts: k === "agy" ? []
        : k === "pi" ? ["off", "minimal", "low", "medium", "high", "xhigh", "max"]
        : k === "omp" ? ["off", "minimal", "low", "medium", "high", "xhigh", "max", "auto"]
        : ["low", "medium", "high", "xhigh", "max"],
    };
  }
  function hasModelCatalog(info) {
    return !!(info && Array.isArray(info.models) && info.models.length > 0);
  }
  async function modelsFor(kind, machine, opts = {}) {
    const normKind = normModelKind(kind);
    const key = normKind + "@" + (machine || "");
    const force = !!opts?.refresh;
    const passive = !!opts?.passive;
    const now = Date.now();
    const stale = modelInfoAt[key] && (now - modelInfoAt[key] > MODEL_INFO_TTL_MS);
    if (force || stale) {
      delete modelInfo[key];
      delete modelInfoAt[key];
    }
    if (force || !passive) {
      delete modelWarmRetryAt[key];
      if (force) delete modelWarmBackoffMs[key];
    }
    if (!modelInfo[key]) {
      if (passive && !force && modelWarmRetryAt[key] && now < modelWarmRetryAt[key]) {
        return modelInfoResolved[key] || emptyModelInfo(normKind);
      }
      const q = new URLSearchParams({ kind: normKind });
      if (machine) q.set("machine", machine);
      if (force) q.set("refresh", "1");
      let failed = false;
      const req = api("/api/models?" + q).catch(() => {
        failed = true;
        return emptyModelInfo(normKind);
      }).then((info) => {
        const normalized = info && typeof info === "object" ? info : emptyModelInfo(normKind);
        if (!failed && hasModelCatalog(normalized)) {
          modelInfoResolved[key] = normalized;
          modelInfoAt[key] = Date.now();
          delete modelWarmRetryAt[key];
          delete modelWarmBackoffMs[key];
        } else {
          if (modelInfo[key] === req) delete modelInfo[key];
          const nextBackoff = Math.min(60000, (modelWarmBackoffMs[key] || 7500) * 2);
          modelWarmBackoffMs[key] = nextBackoff;
          modelWarmRetryAt[key] = Date.now() + nextBackoff;
          if (!hasModelCatalog(modelInfoResolved[key])) {
            delete modelInfoResolved[key];
          } else if (failed) {
            return modelInfoResolved[key];
          }
        }
        return normalized;
      });
      modelInfo[key] = req;
    }
    return modelInfo[key];
  }
  let target = null, targetDefault = null, targetExpanded = false, _renderTargetSig = "";
  let lastTargetEffState = { hideEff: false, eff: "", defOwn: "", modelLabel: "", machineName: "", manyMachines: false };
  var _composerDispatchBarEnabled = null;
  function composerDispatchBarEnabled() {
    if (_composerDispatchBarEnabled === null) {
      _composerDispatchBarEnabled = typeof store !== "undefined" ? store.get("composerDispatchBarEnabled", false) === true : false;
    }
    return _composerDispatchBarEnabled === true;
  }
  function applyComposerDispatchBarPref(nextEnabled, opts = {}) {
    const on = nextEnabled === true;
    const prev = composerDispatchBarEnabled();
    const changed = prev !== on;
    _composerDispatchBarEnabled = on;
    if (opts.persist !== false && typeof store !== "undefined") {
      store.set("composerDispatchBarEnabled", on);
    }
    if (changed && !on) {
      target = null;
      targetExpanded = false;
      _renderTargetSig = "";
      if (pickOpen && $("#t-controls")?.contains(pickOpen)) closePick();
    } else if (changed) {
      _renderTargetSig = "";
      if (on && typeof ensureQuotaLoaded === "function") {
        ensureQuotaLoaded({ silent: true }).catch(() => {});
      }
    }
    const bar = $("#t-bar");
    if (bar) bar.hidden = !on;
    if (on) {
      if (changed || !targetDefault) void renderTarget(!targetDefault);
      else updateDispatchBar();
    } else {
      updateDispatchBar();
    }
    if (changed && opts.rerender && typeof renderPrefs === "function" && typeof view !== "undefined" && view === "prefs") {
      renderPrefs();
    }
    return changed;
  }
  function targetOverrideFlags() {
    const d = targetDefault || { machine: "", kind: "claude", model: "", effort: "" };
    if (!composerDispatchBarEnabled()) {
      return {
        any: false,
        machineChanged: false, kindChanged: false, modelChanged: false, effortChanged: false,
        t: { ...d }, d, model: d.model || "", eff: "",
      };
    }
    const t = targetNow();
    const { model, effort, d: md } = modelNow(t);
    const machineChanged = t.machine !== d.machine;
    const kindChanged = t.kind !== d.kind;
    const modelChanged = (model || "") !== (md.model || "");
    const eff = lastTargetEffState.hideEff ? "" : (effort || "");
    const defOwn = lastTargetEffState.hideEff ? "" : (md.effort || "");
    const effortChanged = !lastTargetEffState.hideEff && eff !== defOwn && eff !== "";
    return {
      any: machineChanged || kindChanged || modelChanged || effortChanged,
      machineChanged, kindChanged, modelChanged, effortChanged,
      t, d, model, eff,
    };
  }
  function updateDispatchBar() {
    const bar = $("#t-bar"), toggle = $("#t-toggle"), lbl = $("#t-toggle-lbl"), controls = $("#t-controls"), reset = $("#t-reset");
    const enabled = composerDispatchBarEnabled();
    if (bar) bar.hidden = !enabled;
    if (!enabled) {
      if (controls) controls.hidden = true;
      if (bar) bar.classList.add("is-collapsed");
      if (toggle) {
        toggle.setAttribute("aria-expanded", "false");
        toggle.classList.remove("is-override");
      }
      if (reset) reset.hidden = true;
      syncQuotaContext();
      return;
    }
    if (!bar || !toggle || !controls) {
      syncQuotaContext();
      return;
    }
    const ov = targetOverrideFlags();
    const expanded = targetExpanded;
    bar.classList.toggle("is-collapsed", !expanded);
    controls.hidden = !expanded;
    toggle.setAttribute("aria-expanded", expanded ? "true" : "false");
    toggle.classList.toggle("is-override", ov.any);
    if (reset) reset.hidden = !ov.any;

    const d = ov.d;
    const ms = (state.machines || []).filter((m) => !m.hub);
    const defMachineObj = ms.find((m) => m.id === d.machine);
    const defMachineName = defMachineObj ? machineDisplay(defMachineObj) : (d.machine || tx("common.localMachine", "本机"));
    const defKindLabel = pluginLabelOf(d.kind) || "Claude";
    const defModelShort = d.model ? (friendlyModelDisplay(d.model, { kind: d.kind, keepEffortInName: true }).name || d.model.split("/").pop()) : tx("common.defaultModel", "默认模型");
    const defParts = [ms.length > 1 ? defMachineName : "", defKindLabel, defModelShort].filter(Boolean);
    const fallbackDesc = tx("collie.dispatchFallbackTip", "按记忆偏好优先，未命中时兜底：{parts}（点击可临时指定本次派活目标）", { parts: defParts.join(" · ") });

    if (expanded) {
      if (lbl) lbl.textContent = ov.any ? tx("collie.dispatchOverrideLabel", "本次派活") : tx("collie.dispatchLabel", "派活");
      toggle.title = tx("collie.dispatchCollapseTip", "收起本次派活选项");
      toggle.setAttribute("aria-description", fallbackDesc);
    } else if (ov.any) {
      const chosen = [];
      if (ov.machineChanged && lastTargetEffState.machineName) chosen.push(lastTargetEffState.machineName);
      if (ov.kindChanged || ov.modelChanged || ov.effortChanged) chosen.push(pluginLabelOf(ov.t.kind));
      if (ov.modelChanged && lastTargetEffState.modelLabel) chosen.push(lastTargetEffState.modelLabel);
      if (ov.effortChanged && ov.eff) chosen.push(tx("effort.colonPrefix", "思考:{v}", { v: EFFORT_LABEL[ov.eff] || ov.eff }));
      if (lbl) lbl.textContent = tx("collie.dispatchChosen", "本次 · {parts}", { parts: chosen.filter(Boolean).join(" · ") || tx("collie.dispatchSpecified", "已指定") });
      const tip = tx("collie.dispatchOverrideTip", "已临时覆盖本次派活：{parts}（点击展开调整，或点右侧恢复默认）", { parts: chosen.filter(Boolean).join(" · ") });
      toggle.title = tip;
      toggle.setAttribute("aria-description", tip);
    } else {
      if (lbl) lbl.textContent = tx("collie.dispatchDefault", "派活 · 默认");
      toggle.title = fallbackDesc;
      toggle.setAttribute("aria-description", fallbackDesc);
    }
    syncQuotaContext();
  }
  function resolveActiveQuotaContext() {
    const normKind = (k) => {
      const s = String(k || "").trim().toLowerCase();
      if (s === "antigravity") return "agy";
      if (s === "cursor-agent") return "cursor";
      if (s === "oh-my-pi") return "omp";
      return s;
    };
    const cachedDefaultModel = (kind, machine = "") => {
      if (!kind) return "";
      const info = modelInfoResolved[kind + "@" + (machine || "")] || modelInfoResolved[kind + "@"];
      return info?.default || "";
    };
    const warmDefaultModel = (kind, machine = "") => {
      if (!kind || cachePreAuth) return;
      const normKind = typeof normModelKind === "function" ? normModelKind(kind) : kind;
      const key = normKind + "@" + (machine || "");
      if (modelInfoResolved[key] || modelInfo[key]) return;
      if (modelWarmRetryAt[key] && Date.now() < modelWarmRetryAt[key]) return;
      modelsFor(normKind, machine || "", { passive: true }).then((info) => {
        if (info && (info.default || hasModelCatalog(info))) syncQuotaContext();
      }).catch(() => {});
    };

    const routerQuotaContext = (fallbackKind = "", fallbackModel = "", machine = "") => {
      const r = sup.router || {};
      const liveKind = normKind(r.kind || fallbackKind);
      const kind = normKind(r.quota_kind || liveKind);
      let model = r.model || fallbackModel || "";
      if (!model) {
        let modelKind = "";
        if (kind && (!liveKind || kind === liveKind)) {
          modelKind = kind;
        } else if (!r.fallback_active && !r.pending && typeof chpUseSettingsBase === "function" && chpUseSettingsBase(r) && chpSettingsBase?.router_kind) {
          modelKind = normKind(chpSettingsBase.router_kind);
        }
        if (modelKind) {
          model = cachedDefaultModel(modelKind, machine);
          if (!model) warmDefaultModel(modelKind, machine);
        }
      }
      return { kind, model, machine, source: "router" };
    };

    if (view === "pane" && current) {
      const v = find(current);
      if (v && v.is_agent) {
        if (v.name === ROUTER) {
          return routerQuotaContext(v.kind, v.run?.[0] || "", v.machine || "");
        }
        const w = !v.run && isWorker(v.name) ? (sup.workers || []).find((x) => x.name === v.name && !x.ended) : null;
        const run = v.run || w?.run;
        const kind = normKind(v.run ? v.kind : (w?.kind || v.kind));
        const machine = v.run ? (v.machine || "") : (w?.machine || "");
        let model = run?.[0] || w?.model || "";
        if (!model && !hubOf(v.pane_id)) {
          model = cachedDefaultModel(kind, machine);
          if (!model) warmDefaultModel(kind, machine);
        }
        return { kind, model, machine, source: "pane" };
      }
    }

    if (view === "ext" && extCur) {
      if (extCur.startsWith("h:")) {
        const hid = extCur.slice(2);
        const h = (hist || []).find((x) => x.id === hid);
        if (h?.kind) {
          const kind = normKind(h.kind);
          const machine = h.machine || "";
          let model = h.model || "";
          if (!model) {
            model = cachedDefaultModel(kind, machine);
            if (!model) warmDefaultModel(kind, machine);
          }
          return { kind, model, machine, source: "history" };
        }
      } else {
        const e = (ext || []).find((x) => x.id === extCur);
        if (e?.kind) {
          const kind = normKind(e.kind);
          const machine = e.machine || "";
          let model = e.model || "";
          if (!model) {
            model = cachedDefaultModel(kind, machine);
            if (!model) warmDefaultModel(kind, machine);
          }
          return { kind, model, machine, source: "external" };
        }
      }
    }

    if (view === "collie") {
      const ov = targetOverrideFlags();
      if (targetExpanded || ov.kindChanged || ov.modelChanged || ov.effortChanged) {
        const kind = normKind(ov.t?.kind);
        const machine = ov.t?.machine || "";
        let model = ov.model || "";
        if (!model) {
          model = cachedDefaultModel(kind, machine);
          if (!model) warmDefaultModel(kind, machine);
        }
        return { kind, model, machine, source: "dispatch" };
      }
      if (activeWorkerKey) {
        const { supW, liveAgent } = resolveWorkerContext();
        if (liveAgent && liveAgent.is_agent) {
          const run = liveAgent.run || supW?.run;
          const kind = normKind(liveAgent.run ? liveAgent.kind : (supW?.kind || liveAgent.kind));
          const machine = liveAgent.run ? (liveAgent.machine || "") : (supW?.machine || "");
          let model = run?.[0] || supW?.model || "";
          if (!model && !(liveAgent.pane_id && hubOf(liveAgent.pane_id))) {
            model = cachedDefaultModel(kind, machine);
            if (!model) warmDefaultModel(kind, machine);
          }
          return { kind, model, machine, source: "worker" };
        }
      }
    }

    return routerQuotaContext("", "", "");
  }
  function resolveDispatchQuotaContext() {
    if (!composerDispatchBarEnabled()) {
      return { enabled: false, kind: "", model: "", machine: "", source: "dispatch" };
    }
    if (!targetDefault && !target) {
      return { enabled: true, kind: "", model: "", machine: "", source: "dispatch" };
    }
    const normKind = (k) => {
      const s = String(k || "").trim().toLowerCase();
      if (s === "antigravity") return "agy";
      if (s === "cursor-agent") return "cursor";
      if (s === "oh-my-pi") return "omp";
      return s;
    };
    const t = targetNow();
    const { model: chosenModel } = modelNow(t);
    const kind = normKind(t.kind);
    const machine = t.machine || "";
    let model = chosenModel || "";
    if (kind && !model) {
      const info = modelInfoResolved[kind + "@" + machine] || modelInfoResolved[kind + "@"];
      model = info?.default || "";
      if (!model && !cachePreAuth) {
        const key = kind + "@" + machine;
        if (!modelInfoResolved[key] && !modelInfo[key]) {
          modelsFor(kind, machine).then(() => syncQuotaContext()).catch(() => {});
        }
      }
    }
    return { enabled: true, kind, model, machine, source: "dispatch" };
  }
  function syncQuotaContext() {
    try { if (window.__collieQuota?.onContextChange) window.__collieQuota?.onContextChange?.(); else renderQuotaTriggersLite(); } catch {}
  }
  function resetTargetOverride() {
    target = null;
    targetExpanded = false;
    _renderTargetSig = "";
    closePick();
    renderTarget();
  }
  async function renderTarget(fresh) {
    if (!targetDefault || fresh) {
      _renderTargetSig = "";
      try {
        const fetchOpts = fresh === "force" ? undefined : { maxAgeMs: 5000 };
        const s = ((await fetchSettingsCached(fetchOpts)) || {}).settings || {};
        targetDefault = { machine: s.worker_machine || "", kind: s.worker_kind === "antigravity" ? "agy" : s.worker_kind === "oh-my-pi" ? "omp" : s.worker_kind || "claude", model: s.worker_model || "", effort: s.worker_effort || "" };
      } catch { targetDefault ||= { machine: "", kind: "claude", model: "", effort: "" }; }
    }
    const bar = $("#t-bar"), mSel = $("#t-machine"), kSel = $("#t-kind");
    if (!composerDispatchBarEnabled()) {
      if (bar) bar.hidden = true;
      const defMach = targetDefault?.machine || "";
      if (!pluginCatalogByMachine.has(defMach)) {
        loadAgentPlugins(defMach).catch(() => {});
      }
      syncQuotaContext();
      return;
    }
    if (bar) bar.hidden = false;
    if (!bar || !mSel || !kSel) { syncQuotaContext(); return; }
    const t = targetNow();
    const ms = (state.machines || [{ id: "", name: tx("common.localMachine", "本机"), local: true }]).filter((m) => !m.hub && (m.local ? state.ok !== false : m.online || m.id === t.machine));
    if (!pluginCatalogByMachine.has(t.machine || "")) {
      loadAgentPlugins(t.machine || "").then((rec) => {
        if ((rec?.plugins || []).length && targetNow().machine === t.machine) {
          _renderTargetSig = "";
          renderTarget();
        }
      }).catch(() => {});
    }
    const targetPlugins = standalonePluginsFor(t.machine || "");
    const mPickSub = (m) => {
      const parts = [];
      const alias = String(m.alias || "").trim();
      const raw = String(m.name || "").trim();
      if (alias && raw && raw !== alias) parts.push(raw);
      parts.push(m.local ? "hub" : (m.os || ""));
      if (m.id === targetDefault.machine) parts.push(tx("collie.defaultSuffixDot", " · 默认").replace(/^[ ·]+/, ""));
      return parts.filter(Boolean).join(" · ");
    };
    const pSig = targetPlugins.map((p) => `${p.id}:${p.label}:${p.installed ? 1 : 0}`).join(",");
    const sig = `${t.machine}|${t.kind}|${t.model ?? ""}|${t.effort ?? ""}|${targetDefault.machine}|${targetDefault.kind}|${targetDefault.model}|${targetDefault.effort}|${state.ok}|${pSig}|${ms.map((m) => `${m.id}:${m.name}:${m.alias || ""}:${m.online}:${(m.agents || []).join(",")}`).join(";")}`;
    if (!fresh && sig === _renderTargetSig) {
      updateDispatchBar();
      return;
    }
    _renderTargetSig = sig;
    const fill = (sel, html) => { if (sel._html !== html) { sel._html = html; sel.innerHTML = html; } };
    fill(mSel, ms.map((m) => `<option value="${esc(m.id)}" data-dot="${m.local || m.online ? "online" : "offline"}"
      data-sub="${esc(mPickSub(m))}" ${m.id === t.machine ? "selected" : ""}>${esc(machineDisplay(m))}</option>`).join(""));
    const have = ms.find((m) => m.id === t.machine)?.agents;
    const builtinOpts = [["claude", "Claude"], ["codex", "Codex"], ["windows-codex", "Windows Codex"], ["agy", "Antigravity"], ["doubao", "Doubao"], ["cursor", "Cursor"], ["pi", "Pi"], ["omp", "Oh My Pi"]].map(([k, l]) => {
      const missing = Array.isArray(have) && !have.includes(k);
      const sub = [missing ? tx("collie.notInstalledHere", "这台电脑没装") : "", k === targetDefault.kind ? tx("common.default", "默认") : ""].filter(Boolean).join(" · ");
      return `<option value="${k}" data-glyph="${k}" data-short="${KIND_LABEL[k]}" ${sub ? `data-sub="${sub}"` : ""} ${missing && k !== t.kind ? "disabled" : ""} ${k === t.kind ? "selected" : ""}>${l}</option>`;
    });
    const pluginOpts = targetPlugins.map((p) => {
      const missing = !p.installed;
      const sub = [missing ? tx("collie.notInstalledHere", "这台电脑没装") : String(p.protocol || "acp").toUpperCase(), p.id === targetDefault.kind ? tx("common.default", "默认") : ""].filter(Boolean).join(" · ");
      return `<option value="${esc(p.id)}" data-glyph="${esc(pluginGlyphKey(p))}" data-short="${esc(p.label || p.id)}" ${sub ? `data-sub="${esc(sub)}"` : ""} ${missing && p.id !== t.kind ? "disabled" : ""} ${p.id === t.kind ? "selected" : ""}>${esc(p.label || p.id)}</option>`;
    });
    fill(kSel, builtinOpts.concat(pluginOpts).join(""));
    mSel.value = t.machine; kSel.value = t.kind;
    mSel.hidden = ms.length < 2;
    syncPick(mSel); syncPick(kSel);
    mSel._pick?.classList.toggle("changed", t.machine !== targetDefault.machine);
    kSel._pick?.classList.toggle("changed", t.kind !== targetDefault.kind);
    lastTargetEffState.machineName = machineDisplay(ms.find((m) => m.id === t.machine)) || (t.machine || tx("common.localMachine", "本机"));
    lastTargetEffState.manyMachines = ms.length > 1;
    updateDispatchBar();
    renderModelChips();
  }
  const modelDefaults = (t) => targetDefault && t.kind === targetDefault.kind ? { model: targetDefault.model, effort: targetDefault.effort } : { model: "", effort: "" };
  const modelNow = (t) => { const d = modelDefaults(t); return { model: t.model ?? d.model, effort: t.effort ?? d.effort, d }; };
  let chipSeq = 0;
  async function renderModelChips() {
    const mSel = $("#t-model"), eSel = $("#t-effort");
    if (!mSel || !eSel) return;
    const seq = ++chipSeq, t = targetNow(), { model, effort, d } = modelNow(t);
    const info = await modelsFor(t.kind, t.machine);
    if (seq !== chipSeq) return;
    const list = [...(info.models || [])];
    if (model && !list.some((m) => m.id === model)) list.unshift({ id: model });
    const dispOf = (m) => friendlyCatalogModelName(m);
    const mark = (v, dv) => (v === dv ? tx("collie.defaultSuffixDot", " · 默认") : "");
    const defName = defaultModelName(info);
    let html = d.model ? "" : `<option value="" data-short="${esc(defName ? tx("collie.defaultModelShort", "默认 · {name}", { name: defName }) : tx("common.defaultModel", "默认模型"))}" data-sub="${esc(defName ? tx("collie.nowModelDefault", "现在是 {name} · 默认", { name: defName }) : tx("collie.agentOwnSettingDot", "agent 自己的设置 · 默认"))}">${esc(tx("common.default", "默认"))}</option>`;
    html += list.map((m) => {
      const disp = dispOf(m);
      return `<option value="${esc(m.id)}" data-short="${esc(disp)}" data-sub="${esc((disp !== m.id ? m.id : "") + mark(m.id, d.model))}" ${m.id === model ? "selected" : ""}>${esc(disp)}</option>`;
    }).join("");
    if (mSel._html !== html) { mSel._html = html; mSel.innerHTML = html; }
    mSel.value = model;
    const effs = effortsFor(info, t.kind, model);
    const eff = effs.includes(effort) ? effort : "";
    const defOwn = effs.includes(d.effort) ? d.effort : "";
    const defE = defOwn || (effs.includes(info.default_effort) ? info.default_effort : "") || "";
    let ehtml = `<option value="" data-short="${esc(tx("effort.chipPrefix", "思考 · {v}", { v: EFFORT_LABEL[defE] || defE || tx("common.default", "默认") }))}" data-sub="${esc(defOwn ? tx("collie.dispatchDefSub", "派活默认") : tx("collie.agentOwnSettingShort", "agent 自己的设置"))}">${esc(tx("collie.defaultWithVal", "默认（{val}）", { val: EFFORT_LABEL[defE] || defE || tx("effort.agentOwn", "agent 自己定") }))}</option>`;
    ehtml += effs.map((e) => `<option value="${esc(e)}" data-short="${esc(tx("effort.chipPrefix", "思考 · {v}", { v: EFFORT_LABEL[e] || e }))}" data-sub="${esc(e)}" ${e === eff ? "selected" : ""}>${esc(EFFORT_LABEL[e] || e)}</option>`).join("");
    if (eSel._html !== ehtml) { eSel._html = ehtml; eSel.innerHTML = ehtml; }
    eSel.value = eff && eff !== defOwn ? eff : "";
    const hideEff = effs.length === 0;
    eSel.hidden = hideEff;
    eSel.disabled = hideEff;
    if (hideEff && pickOpen === eSel) closePick();
    syncPick(mSel); syncPick(eSel);
    mSel._pick?.classList.toggle("changed", model !== d.model);
    eSel._pick?.classList.toggle("changed", !hideEff && eff !== defOwn && eff !== "");
    const pickedModelObj = list.find((m) => m.id === model);
    lastTargetEffState.hideEff = hideEff;
    lastTargetEffState.eff = eff;
    lastTargetEffState.defOwn = defOwn;
    lastTargetEffState.modelLabel = model ? dispOf(pickedModelObj || { id: model }) : "";
    updateDispatchBar();
  }
  const pick = (o) => { target = { ...(target || {}), ...o }; };
  $("#t-toggle")?.addEventListener("click", () => {
    if (!composerDispatchBarEnabled()) return;
    targetExpanded = !targetExpanded;
    if (!targetExpanded) closePick();
    updateDispatchBar();
  });
  $("#t-reset")?.addEventListener("click", () => {
    if (!composerDispatchBarEnabled()) return;
    resetTargetOverride();
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && targetExpanded && !pickOpen && !document.querySelector("dialog[open]")) {
      targetExpanded = false;
      updateDispatchBar();
    }
  });
  $("#t-machine")?.addEventListener("change", (e) => { if (!composerDispatchBarEnabled()) return; pick({ machine: e.target.value }); renderTarget(); });
  $("#t-kind")?.addEventListener("change", (e) => { if (!composerDispatchBarEnabled()) return; pick({ kind: e.target.value, model: undefined, effort: undefined }); renderTarget(); });
  $("#t-model")?.addEventListener("change", (e) => { if (!composerDispatchBarEnabled()) return; pick({ model: e.target.value, effort: undefined }); renderModelChips(); });
  $("#t-effort")?.addEventListener("change", (e) => { if (!composerDispatchBarEnabled()) return; pick({ effort: e.target.value || undefined }); renderModelChips(); });
  {
    const initBar = $("#t-bar");
    if (initBar) initBar.hidden = !composerDispatchBarEnabled();
  }
  const targetNow = () => {
    const d = targetDefault || { machine: "", kind: "claude", model: "", effort: "" };
    const t = { ...d };
    for (const [k, v] of Object.entries(target || {})) if (v !== undefined) t[k] = v;
    if (target && "kind" in target && t.kind !== d.kind) { t.model = target.model; t.effort = target.effort; }
    return t;
  };

  let replyTo = null;
  let replyToSetLatestId = "";
  let replyToHadPick = false;
  const isSuperComposerEmpty = () => {
    const inp = $("#super-input");
    const form = $("#super-composer");
    return !(inp?.value || "").trim() && !(form?._files?.length);
  };
  function findOpenMainInlineBox(box = $("#super-thread")) {
    if (!box) return null;
    const forms = typeof box.querySelectorAll === "function"
      ? box.querySelectorAll("form.reply-inline[data-inline-box]")
      : (typeof box.querySelector === "function" ? [box.querySelector("form.reply-inline[data-inline-box]")].filter(Boolean) : []);
    for (const form of forms) {
      if (form && !form.hidden && form.isConnected !== false) {
        return form;
      }
    }
    return null;
  }
  let _feedSelActive = false;
  let _feedSelNode = null;
  let _feedSelWatchActive = false;
  function _nodeInFeedBox(node, box) {
    if (!node || !box) return false;
    if (node === box) return true;
    const el = node.nodeType === 1 ? node : (node.parentElement || node.parentNode);
    if (!el) return false;
    if (typeof box.contains === "function") return box.contains(el);
    let cur = el;
    while (cur) {
      if (cur === box) return true;
      cur = cur.parentElement || cur.parentNode;
    }
    return false;
  }
  function _findFeedSelectionNode(sel, box) {
    if (!sel || !box) return null;
    if (_nodeInFeedBox(sel.anchorNode, box)) return sel.anchorNode;
    if (_nodeInFeedBox(sel.focusNode, box)) return sel.focusNode;
    if (typeof sel.rangeCount === "number" && sel.rangeCount > 0 && typeof sel.getRangeAt === "function") {
      try {
        const range = sel.getRangeAt(0);
        if (range) {
          if (_nodeInFeedBox(range.startContainer, box)) return range.startContainer;
          if (_nodeInFeedBox(range.endContainer, box)) return range.endContainer;
          if (_nodeInFeedBox(range.commonAncestorContainer, box)) return range.commonAncestorContainer;
        }
      } catch {}
    }
    return null;
  }
  function clearFeedSelectionCache() {
    _feedSelActive = false;
    _feedSelNode = null;
  }
  function _syncFeedSelectionCache() {
    const box = $("#super-thread");
    if (!box || box.inert || box.hidden || typeof window === "undefined" || typeof window.getSelection !== "function") {
      clearFeedSelectionCache();
      return false;
    }
    let sel = null;
    try { sel = window.getSelection(); } catch {
      clearFeedSelectionCache();
      return false;
    }
    if (!sel || sel.isCollapsed) {
      clearFeedSelectionCache();
      return false;
    }
    const matchedNode = _findFeedSelectionNode(sel, box);
    if (!matchedNode) {
      clearFeedSelectionCache();
      return false;
    }
    const text = typeof sel.toString === "function" ? String(sel.toString() || "").trim() : "";
    _feedSelActive = !!text;
    _feedSelNode = text ? matchedNode : null;
    return _feedSelActive;
  }
  if (typeof document !== "undefined" && typeof document.addEventListener === "function" && "onselectionchange" in document) {
    _feedSelWatchActive = true;
    document.addEventListener("selectionchange", () => {
      if (!_feedSelActive) {
        const aeTag = document.activeElement?.tagName;
        if (aeTag === "INPUT" || aeTag === "TEXTAREA") return;
      }
      _syncFeedSelectionCache();
    });
  }
  function hasActiveFeedSelection(box = $("#super-thread")) {
    if (!box || typeof window === "undefined" || typeof window.getSelection !== "function") return false;
    if (_feedSelWatchActive && box === $("#super-thread")) {
      if (!_feedSelActive) return false;
      if (box.inert || box.hidden || !_feedSelNode || _feedSelNode.isConnected === false || !_nodeInFeedBox(_feedSelNode, box)) {
        clearFeedSelectionCache();
        return false;
      }
      return true;
    }
    let sel = null;
    try { sel = window.getSelection(); } catch { return false; }
    if (!sel || sel.isCollapsed) return false;
    if (!_findFeedSelectionNode(sel, box)) return false;
    const text = typeof sel.toString === "function" ? String(sel.toString() || "").trim() : "";
    return !!text;
  }
  function getCollieScrollLock(box = $("#super-thread")) {
    const af = getActiveInlineFocus();
    if (af) {
      return { reason: "inline", entryId: af.entryId || openInlineDecisionId || "", boxEl: af.inp?.closest?.("[data-inline-box]") || null };
    } else {
      const focusedBox = findVisibleMainInlineBox(document.activeElement);
      if (focusedBox) {
        return { reason: "inline", entryId: focusedBox.dataset?.inlineBox || openInlineDecisionId || "", boxEl: focusedBox };
      }
      const openBox = findOpenMainInlineBox(box);
      if (openBox) {
        return { reason: "inline", entryId: openBox.dataset?.inlineBox || openInlineDecisionId || "", boxEl: openBox };
      }
      if (openInlineDecisionId && chatEntries().some((e) => e?.id === openInlineDecisionId)) {
        return { reason: "inline", entryId: openInlineDecisionId, boxEl: null };
      }
      if (replyTo?.mode === "supplement" && replyTo.entry) {
        return { reason: "inline", entryId: replyTo.entry, boxEl: null };
      }
    }
    if (hasActiveFeedSelection(box)) {
      return { reason: "selection", entryId: "", boxEl: null };
    }
    if (replyTo?.entry) {
      return { reason: "typing", entryId: replyTo.entry, boxEl: null };
    }
    const mainInp = $("#super-input");
    if (mainInp && document.activeElement === mainInp && (superComposing || !isSuperComposerEmpty())) {
      return { reason: "typing", entryId: "", boxEl: null };
    }
    return null;
  }
  function isCollieAutoScrollLocked(box = $("#super-thread")) {
    return !!getCollieScrollLock(box);
  }
  function resolveQuoteEntryTopic(entry) {
    if (!entry) return "";
    const direct = typeof cleanTopicText === "function" ? cleanTopicText(entry.topic) : String(entry.topic || "").trim();
    if (direct) return direct;
    if (entry.id && typeof computeReplyThreads === "function" && typeof allKnownEntries === "function") {
      const info = computeReplyThreads(allKnownEntries());
      const rootId = info?.allMsgToRoot?.get(entry.id) || "";
      const th = rootId ? info.allThreads?.get(rootId) : null;
      const thTopic = typeof cleanTopicText === "function" ? cleanTopicText(th?.topic) : String(th?.topic || "").trim();
      if (thTopic) return thTopic;
    }
    return "";
  }
  const setReply = (e, opts = {}) => {
    const mode = opts.mode === "supplement" ? "supplement" : "quote";
    const rawExcerpt = typeof opts.excerptText === "string"
      ? opts.excerptText
      : (opts.excerpt && typeof opts.text === "string" ? opts.text : "");
    const excerptText = rawExcerpt ? cleanSelectionQuoteText(rawExcerpt) : "";
    const resolvedTopic = e
      ? (typeof cleanTopicText === "function"
        ? cleanTopicText(opts.topic || resolveQuoteEntryTopic(e))
        : String(opts.topic || "").trim())
      : "";
    replyTo = e ? {
      entry: e.id,
      role: e.role || "",
      who: e.role === "user" ? tx("common.you", "你") : identityDisplayName(),
      text: excerptText || e.text,
      ...(excerptText ? { excerpt: true } : {}),
      ...(resolvedTopic ? { topic: resolvedTopic } : {}),
      mode,
    } : null;
    replyToSetLatestId = e ? latestPersistedEntryId() : "";
    replyToHadPick = !!(e && e.pick);
    if (e && view === "collie") {
      ScrollController.cancelInitialAnchor();
      ScrollController.releaseBottomStick({ cancelRAF: true });
    }
    const box = $("#re-draft");
    if (!box) return;
    box.hidden = !e;
    box.classList?.toggle?.("is-excerpt", !!(replyTo && replyTo.excerpt));
    const topicEl = $(".re-topic", box);
    if (topicEl) {
      topicEl.textContent = resolvedTopic;
      topicEl.hidden = !resolvedTopic;
    }
    if (e) {
      const whoEl = $(".re-who", box);
      if (whoEl) whoEl.textContent = mode === "supplement" ? tx("collie.replyPrefix", "回复 ·") : replyTo.who;
      const reTEl = $(".re-t", box);
      if (reTEl) {
        if (replyTo.excerpt) {
          reTEl.textContent = formatExcerptQuotes(excerptText);
          reTEl.title = excerptText;
        } else {
          reTEl.title = "";
          if (e.role === "user" && typeof formatQuoteSnippet === "function") {
            reTEl.innerHTML = formatQuoteSnippet(e.text, e).html;
          } else {
            reTEl.textContent = reLine(e.text);
          }
        }
      }
      if (opts.focus !== false) $("#super-input")?.focus?.({ preventScroll: true });
      if (view === "collie" && narrow()) {
        const targetId = e.id;
        const syncVis = () => {
          if (replyTo?.entry !== targetId) return;
          const sc = viewScroller("collie");
          if (sc?.isConnected) ensureReplyTargetVisible(sc, targetId, { instant: true });
        };
        if (typeof requestAnimationFrame === "function") requestAnimationFrame(syncVis);
        else syncVis();
      }
    } else if (sg.pend && !sg.items.find((x) => x.entryId === sg.pend)?.isTail) {
      sg.pend = "";
    }
    if (!opts._fromSuggest) sg.autoRe = "";
    syncComposerSuggest({ ui: 1 });
  };
  function syncReplyDraftWho() {
    if (!replyTo || replyTo.role === "user") return;
    replyTo.who = identityDisplayName();
    const box = $("#re-draft");
    if (!box || box.hidden) return;
    const whoEl = $(".re-who", box);
    if (whoEl && replyTo.mode !== "supplement") whoEl.textContent = replyTo.who;
  }
  function syncReplyDraftTopic(nextSup = sup) {
    if (!replyTo?.entry) return;
    const targetId = replyTo.entry;
    let nextTopic = "";
    const entries = Array.isArray(nextSup?.entries) ? nextSup.entries : [];
    const hitEntry = entries.find((x) => x && x.id === targetId);
    if (hitEntry && hitEntry.topic) {
      nextTopic = cleanTopicText(hitEntry.topic);
    }
    if (!nextTopic) {
      for (const grp of [...(nextSup?.topics || []), ...(nextSup?.threads || [])]) {
        if (!grp) continue;
        if (grp.root_id === targetId || (Array.isArray(grp.entry_ids) && grp.entry_ids.includes(targetId))) {
          nextTopic = cleanTopicText(grp.topic || "");
          break;
        }
      }
    }
    if (nextTopic) replyTo.topic = nextTopic;
    else delete replyTo.topic;
    const box = $("#re-draft");
    if (!box || box.hidden) return;
    const topicEl = $(".re-topic", box);
    if (topicEl) {
      topicEl.textContent = nextTopic;
      topicEl.hidden = !nextTopic;
    }
  }
  function cancelComposerReplyTarget(opts = {}) {
    if (!replyTo) return;
    const prev = replyTo;
    const inp = $("#super-input");
    if (prev.mode === "supplement" && inp) {
      setInlineDraft(prev.entry, inp.value);
      inp.value = "";
      grow(inp);
    }
    const sc = view === "collie" ? viewScroller("collie") : null;
    const keepSnap = prev.mode === "supplement" && sc && !isCollieNearBottom(sc)
      ? (captureEntryAnchor(sc, prev.entry) || captureColliePos(sc))
      : null;
    if (keepSnap) keepSnap.atBottom = false;
    setReply(null);
    if (opts.fromBtn && narrow() && inp && document.activeElement === inp && isSuperComposerEmpty()) {
      inp.blur?.();
    }
    if (prev.mode === "supplement" && view === "collie") {
      renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
    }
  }
  function reconcileStaleReplyTo(allEntries) {
    if (!replyTo?.entry) return;
    const targetId = replyTo.entry;
    if (sup.dismissed?.[targetId] || dismissedLocal.has(targetId)) {
      setReply(null);
      return;
    }
    if (replyTo.mode !== "supplement") return;
    const baseNum = entryIdNum(replyToSetLatestId);
    for (let i = (allEntries?.length || 0) - 1; i >= 0; i--) {
      const e = allEntries[i];
      if (!e) continue;
      if (e.id === targetId && !replyToHadPick && e.pick && e.pick.state !== "receded") {
        setReply(null);
        return;
      }
      if (e.role === "user" && e.id && e.re?.entry === targetId) {
        const n = entryIdNum(e.id);
        if (n > 0 && n > baseNum) {
          setReply(null);
          return;
        }
      }
    }
  }
  const reLine = (t) => plainLine(t);
  $("#re-draft button").addEventListener("click", () => cancelComposerReplyTarget({ fromBtn: true }));
  $("#super-input")?.addEventListener("keydown", (ev) => {
    if (ev.defaultPrevented) return;
    if (ev.key === "Escape" && replyTo && !ev.isComposing && ev.keyCode !== 229) {
      if (typeof isSuperCiteSuggestOpen === "function" && isSuperCiteSuggestOpen()) return;
      ev.preventDefault();
      cancelComposerReplyTarget();
    }
  });
  function collapseOpenSilentAcks(exceptBtn = null) {
    const keepSlot = exceptBtn?.closest?.(".silent-ack-slot") || null;
    for (const openAck of document.querySelectorAll?.("button.silent-ack.is-revealed") || []) {
      if (openAck === exceptBtn) continue;
      openAck.classList.remove("is-revealed");
      openAck.setAttribute?.("aria-expanded", "false");
      const slot = openAck.closest?.(".silent-ack-slot");
      if (slot && slot !== keepSlot) {
        slot.classList.remove("is-revealed");
        const askBtn = slot.querySelector?.(".ack-ask-btn");
        if (askBtn) askBtn.setAttribute?.("tabindex", "-1");
      }
    }
  }
  function rerenderMsgStateViews() {
    if (view === "collie") renderSuper({ noEnterAnim: true });
  }
  async function handleResendEntry(entryId) {
    const id = String(entryId || "").trim();
    const key = "resend:" + id;
    if (!id || msgActionInFlight.has(key)) return;
    msgActionInFlight.add(key);
    rerenderMsgStateViews();
    try {
      const res = await api("/api/super/resend", { body: { entry_id: id } });
      if (!sup.msg_states || typeof sup.msg_states !== "object") sup.msg_states = {};
      if (res?.state === "queued" || res?.state === "processing") {
        sup.msg_states[id] = {
          state: res.state,
          reason: res.state === "queued" && sup.paused ? "paused" : "",
          since: new Date().toISOString(),
        };
      } else {
        sup.msg_states[id] = {
          state: "queued",
          reason: sup.paused ? "paused" : "",
          since: new Date().toISOString(),
        };
      }
      syncMsgStateTracking(sup, true);
      if (!res?.already_active) {
        toast(tx("collie.msgState.resentToast", "已重新送入队列"));
      }
    } catch (err) {
      toast(err?.message || tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn", err?.toastOpts || null);
    } finally {
      msgActionInFlight.delete(key);
      rerenderMsgStateViews();
    }
  }
  async function handleAskReplyEntry(entryId) {
    const id = String(entryId || "").trim();
    const key = "ask:" + id;
    if (!id || msgActionInFlight.has(key)) return;
    msgActionInFlight.add(key);
    rerenderMsgStateViews();
    try {
      const res = await api("/api/super/ask-reply", { body: { entry_id: id } });
      for (const e of sup.entries || []) {
        if (e && e.id === id) { e.silent_ack = false; break; }
      }
      if (!sup.msg_states || typeof sup.msg_states !== "object") sup.msg_states = {};
      sup.msg_states[id] = {
        state: res?.state === "processing" ? "processing" : "queued",
        reason: sup.paused ? "paused" : "",
        since: new Date().toISOString(),
      };
      syncMsgStateTracking(sup, true);
      if (!res?.already_active) {
        toast(tx("collie.silentAck.askReplyToast", "已提醒 Collie 回复这条消息"));
      }
    } catch (err) {
      toast(err?.message || tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn", err?.toastOpts || null);
    } finally {
      msgActionInFlight.delete(key);
      rerenderMsgStateViews();
    }
  }
  async function handleResumeDelivery() {
    if (msgResumeInFlight) return;
    msgResumeInFlight = true;
    rerenderMsgStateViews();
    try {
      const fetched = typeof fetchSettingsCached === "function"
        ? await fetchSettingsCached().catch(() => null)
        : null;
      const cur = (fetched && fetched.settings) || {};
      const res = await api("/api/super/settings", { body: { settings: { ...cur, paused: false } } });
      if (typeof cacheSettingsData === "function") cacheSettingsData(res, true);
      sup.paused = false;
      if (sup.msg_states && typeof sup.msg_states === "object") {
        for (const st of Object.values(sup.msg_states)) {
          if (st && st.state === "queued" && st.reason === "paused") st.reason = "";
        }
      }
      syncMsgStateTracking(sup, true);
      toast(tx("collie.resumedToast", "已恢复投递"));
    } catch (err) {
      toast(err?.message || tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn", err?.toastOpts || null);
    } finally {
      msgResumeInFlight = false;
      rerenderMsgStateViews();
    }
  }
  document.addEventListener("click", (ev) => {
    const resendBtn = ev.target?.closest?.("button[data-msg-resend]");
    if (resendBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      collapseOpenSilentAcks();
      const targetId = resendBtn.dataset?.msgResend || resendBtn.getAttribute?.("data-msg-resend") || "";
      if (targetId) handleResendEntry(targetId);
      return;
    }
    const resumeBtn = ev.target?.closest?.("button[data-msg-resume]");
    if (resumeBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      collapseOpenSilentAcks();
      handleResumeDelivery();
      return;
    }
    const askBtn = ev.target?.closest?.("button[data-msg-ask-reply]");
    if (askBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      collapseOpenSilentAcks();
      const targetId = askBtn.dataset?.msgAskReply || askBtn.getAttribute?.("data-msg-ask-reply") || "";
      if (targetId) handleAskReplyEntry(targetId);
      return;
    }
    const ackBtn = ev.target?.closest?.("button.silent-ack");
    if (ackBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      const on = ackBtn.classList.toggle("is-revealed");
      ackBtn.setAttribute?.("aria-expanded", on ? "true" : "false");
      const slot = ackBtn.closest?.(".silent-ack-slot");
      if (slot) {
        slot.classList.remove("is-dismissed-focus");
        slot.classList.toggle("is-dismissed-hover", !on);
        slot.classList.toggle("is-revealed", on);
        const slotAsk = slot.querySelector?.(".ack-ask-btn");
        if (slotAsk) slotAsk.setAttribute?.("tabindex", on ? "0" : "-1");
        if (on) alignMineAckPop(slot);
      }
      collapseOpenSilentAcks(ackBtn);
      return;
    }
    if (ev.target?.closest?.(".mine-ack-pop")) {
      return;
    }
    collapseOpenSilentAcks();
    const b = ev.target?.closest?.(".re-btn[data-re]");
    if (!b) return;
    const threadBox = $("#super-thread");
    if (threadBox && typeof threadBox.contains === "function" && !threadBox.contains(b) && !b.closest?.("#super-thread")) return;
    ev.preventDefault();
    ev.stopPropagation();
    const e = findChatEntryById(b.dataset.re);
    if (e) {
      if (canOpenInlineComment(e, b)) {
        toggleInlineComment(e.id, b);
        return;
      }
      if (openInlineDecisionId && (openInlineDecisionId === e.id || narrow())) {
        openInlineDecisionId = null;
        lastInlineFocusMeta = null;
        clearCollieInlineFocusHold();
        syncCollieInlineFocus({ forceClear: true });
      }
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
  });
  document.addEventListener("pointerdown", (ev) => {
    if (ev.target?.closest?.("button.silent-ack, .ack-ask-btn")) return;
    const openAcks = document.querySelectorAll?.("button.silent-ack.is-revealed") || [];
    if (openAcks.length) collapseOpenSilentAcks();
  });
  document.addEventListener("pointerover", (ev) => {
    const btn = ev.target?.closest?.("button.silent-ack");
    if (!btn) return;
    const slot = btn.closest?.(".silent-ack-slot.is-corner-paw.has-ask-reply, .silent-ack-slot.is-corner-paw.has-reaction, .silent-ack-slot.is-receipt-react.has-reaction");
    if (!slot) return;
    if (!ev.relatedTarget || typeof btn.contains !== "function" || !btn.contains(ev.relatedTarget)) {
      slot.classList?.remove?.("is-dismissed-hover");
    }
    alignMineAckPop(slot);
  });
  document.addEventListener("pointerout", (ev) => {
    const btn = ev.target?.closest?.("button.silent-ack");
    if (!btn) return;
    const slot = btn.closest?.(".silent-ack-slot.is-dismissed-hover");
    if (!slot) return;
    if (ev.relatedTarget && typeof btn.contains === "function" && btn.contains(ev.relatedTarget)) return;
    slot.classList?.remove?.("is-dismissed-hover");
  });
  document.addEventListener("focusin", (ev) => {
    const btn = ev.target?.closest?.("button.silent-ack, .ack-ask-btn");
    if (!btn) return;
    const slot = btn.closest?.(".silent-ack-slot.is-corner-paw.has-ask-reply, .silent-ack-slot.is-corner-paw.has-reaction, .silent-ack-slot.is-receipt-react.has-reaction");
    if (!slot) return;
    slot.classList?.remove?.("is-dismissed-focus");
    alignMineAckPop(slot);
  });
  document.addEventListener("focusout", (ev) => {
    const slot = ev.target?.closest?.(".silent-ack-slot.is-dismissed-focus");
    if (!slot) return;
    if (ev.relatedTarget && typeof slot.contains === "function" && slot.contains(ev.relatedTarget)) return;
    slot.classList?.remove?.("is-dismissed-focus");
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key !== "Escape" || ev.isComposing || ev.keyCode === 229) return;
    const openAcks = document.querySelectorAll?.("button.silent-ack.is-revealed") || [];
    if (openAcks.length) collapseOpenSilentAcks();
    for (const hovered of document.querySelectorAll?.(".silent-ack-slot.is-corner-paw:hover, .silent-ack-slot.is-receipt-react:hover") || []) {
      hovered.classList?.add?.("is-dismissed-hover");
    }
    const focusedSlot = document.activeElement?.closest?.(".silent-ack-slot.is-corner-paw, .silent-ack-slot.is-receipt-react");
    if (focusedSlot) focusedSlot.classList?.add?.("is-dismissed-focus");
  });

  const newClientMsgID = () => (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function")
    ? crypto.randomUUID()
    : `c-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;

  let lastWebSayAt = 0;
  let superTypingSentActive = false;
  let superTypingLastPingAt = 0;
  let superTypingIdleTimer = 0;
  let superTypingUploadTimer = 0;
  function hasActiveSuperUpload() {
    const f = $("#super-composer");
    if ((f?._files || []).some((x) => x && !x.removed && (x.uploading || (!x.path && !x.err)))) return true;
    for (const list of inlineDecisionFiles.values()) {
      if ((list || []).some((x) => x && !x.removed && (x.uploading || (!x.path && !x.err)))) return true;
    }
    return false;
  }
  function withinWebCoalesceWindow(now = Date.now()) {
    if (lastWebSayAt > 0 && now - lastWebSayAt <= 8500) return true;
    const list = sup.entries;
    if (!list?.length) return false;
    const last = list[list.length - 1];
    if (!last || last.role !== "user" || last.channel || !last.at) return false;
    const ts = Date.parse(last.at);
    return Number.isFinite(ts) && now - ts >= 0 && now - ts <= 8500;
  }
  function postSuperTyping(active, uploading = false) {
    if (isLoginVisible() || !booted || cachePreAuth) return;
    superTypingSentActive = active;
    if (active) superTypingLastPingAt = Date.now();
    api("/api/super/typing", {
      body: uploading ? { active: true, uploading: true } : { active },
      priority: "low",
      keepalive: !active,
      timeout: 3000,
    }).catch(() => {});
  }
  function clearSuperTyping(sendStop = false) {
    if (superTypingIdleTimer) { clearTimeout(superTypingIdleTimer); superTypingIdleTimer = 0; }
    if (superTypingUploadTimer) { clearTimeout(superTypingUploadTimer); superTypingUploadTimer = 0; }
    if (sendStop && superTypingSentActive) postSuperTyping(false);
    else superTypingSentActive = false;
  }
  function pulseSuperTyping(opts = {}) {
    const uploading = !!opts.uploading || hasActiveSuperUpload();
    const hasDraft = !!opts.hasDraft;
    const now = Date.now();
    if (!withinWebCoalesceWindow(now) || (!hasDraft && !uploading)) {
      if (superTypingSentActive) clearSuperTyping(true);
      return;
    }
    if (!superTypingSentActive || now - superTypingLastPingAt >= 1100) {
      postSuperTyping(true, uploading);
    }
    if (superTypingIdleTimer) { clearTimeout(superTypingIdleTimer); superTypingIdleTimer = 0; }
    if (superTypingUploadTimer) { clearTimeout(superTypingUploadTimer); superTypingUploadTimer = 0; }
    if (uploading) {
      superTypingUploadTimer = setTimeout(() => {
        superTypingUploadTimer = 0;
        pulseSuperTyping({ hasDraft: !!($("#super-input")?.value?.trim()), uploading: hasActiveSuperUpload() });
      }, 1150);
    } else {
      superTypingIdleTimer = setTimeout(() => {
        superTypingIdleTimer = 0;
        if (!hasActiveSuperUpload()) clearSuperTyping(true);
      }, 1050);
    }
  }

  async function sendSuper(text, re, restoreRe, clientMsgID = newClientMsgID(), opts = {}) {
    const isPick = !!opts.pick;
    const isResolveOpt = !isPick && !!opts.resolveOpt;
    const fromToday = !isPick && typeof todayViewActive !== "undefined" && !!todayViewActive && view === "collie" && !activeThreadRoot;
    const stayInToday = fromToday;
    if (!isPick) lastWebSayAt = Date.now();
    clearSuperTyping(false);
    const excerptText = re?.excerpt ? cleanSelectionQuoteText(re.text || "") : "";
    const normRe = re?.entry
      ? {
        entry: String(re.entry),
        who: re.who || identityDisplayName(),
        text: excerptText || re.text || "",
        ...(excerptText ? { excerpt: true } : {}),
      }
      : null;
    const effTopic = typeof cleanTopicText === "function"
      ? cleanTopicText(opts.topic || re?.topic || "")
      : String(opts.topic || re?.topic || "").trim();
    const isInPlace = !isPick && !!opts.inPlace && !!normRe?.entry;
    const scrollBottom = stayInToday ? false : ((isPick || isInPlace) ? !!opts.scrollBottom : opts.scrollBottom !== false);
    const scBefore = scrollBottom && view === "collie" ? viewScroller("collie") : null;
    const unreadBefore = (scrollBottom || !!skippedUnreadReturn)
      ? computeUnreadInfo(liveChatEntries(), readCursorId)
      : { firstUnreadId: "", lastUnreadId: "", count: 0 };
    const lastUnreadVisibleBefore = scrollBottom && view === "collie" && !anchorWin && unreadBefore.count > 0
      && isLastUnreadBottomVisible(scBefore, unreadBefore);
    const wasOffBottomWithUnread = !stayInToday && scrollBottom && view === "collie" && unreadBefore.count > 0 && !lastUnreadVisibleBefore && (
      !!anchorWin || (!!scBefore && scBefore.clientHeight > 0 && !isCollieNearBottom(scBefore))
    );
    const hasActiveSkipped = !!(skippedUnreadReturn && unreadBefore.count > 0);
    const preserveSkippedUnread = scrollBottom && (hasActiveSkipped || wasOffBottomWithUnread);
    const shouldCommitRead = (stayInToday || preserveSkippedUnread || hasActiveSkipped) ? false : (scrollBottom || !!opts.commitRead);
    const keepRestore = !scrollBottom && opts.restore && !opts.restore.atBottom ? opts.restore : null;
    if (wasOffBottomWithUnread && !skippedUnreadReturn) {
      const fromAnchorWin = !!anchorWin;
      const cap = scBefore ? captureCollieAnchor(scBefore) : null;
      const firstN = entryIdNum(unreadBefore.firstUnreadId);
      const curReadN = entryIdNum(readCursorId);
      const capN = entryIdNum(cap?.anchorId);
      const capInUnread = !!(cap?.anchorId && (
        (firstN > 0 && capN >= firstN)
        || (fromAnchorWin && curReadN > 0 && capN > curReadN)
      ));
      const anchorId = capInUnread ? cap.anchorId : unreadBefore.firstUnreadId;
      const anchorOffset = capInUnread && typeof cap.anchorOffset === "number" && Number.isFinite(cap.anchorOffset)
        ? cap.anchorOffset
        : collieUnreadTopPad(scBefore);
      const unreadFirstId = (capInUnread && firstN > 0 && capN < firstN)
        ? cap.anchorId
        : unreadBefore.firstUnreadId;
      if (anchorId) {
        skippedUnreadReturn = {
          anchorId,
          anchorOffset,
          unreadFirstId: unreadFirstId || anchorId,
          fromAnchorWin,
          returning: false,
        };
      }
    }
    const t = targetNow(), ov = targetOverrideFlags(), p = ov.any ? (target || {}) : {};
    const { model, effort } = modelNow(t);
    let mine = null;
    if (!isPick) {
      mine = {
        id: "",
        _localId: "_p" + (++pendingSaySeq),
        client_msg_id: clientMsgID,
        _afterNum: entryIdNum(latestPersistedEntryId()),
        role: "user",
        text,
        at: new Date().toISOString(),
        pending: true,
        ...(isInPlace ? { in_place: true } : {}),
        ...(isResolveOpt ? { _resolveOpt: true } : {}),
        ...(effTopic ? { topic: effTopic } : {}),
        re: normRe,
      };
      pendingSays.push(mine);
      if (isInPlace) markInPlaceJustSent(mine._localId);
    }
    noteUserActive();
    const localTopic = effTopic || (normRe?.entry ? cleanTopicText(findChatEntryById(normRe.entry)?.topic || "") : "");
    const prevRecentRoot = typeof getLastUnpinnedTopicRoot === "function" ? getLastUnpinnedTopicRoot() : "";
    const prevRecentMeta = typeof getLastUnpinnedTopicMeta === "function" ? getLastUnpinnedTopicMeta() : null;
    let recentUpdatedBySend = false;
    if ((activeThreadRoot || localTopic) && typeof rememberRecentUnpinnedTopic === "function") {
      recentUpdatedBySend = !!rememberRecentUnpinnedTopic({
        rootId: activeThreadRoot || "",
        topic: localTopic,
        reEntry: normRe?.entry || "",
      });
    }
    const localSendTok = beginSuperLocalSend({
      isPick,
      topic: localTopic,
      rootId: activeThreadRoot || "",
      reEntry: normRe?.entry || "",
    });
    if (scrollBottom) {
      clearCollieDeferredNew();
      if (anchorWin) exitAnchorWindowToTail();
      if (isKbFlipActive()) clearKbFlip({ flushVH: true });
      pendingUnreadAnchorOnVisible = false;
      pendingResumeAnchor = false;
      clearScrollReadTimer();
      if (skippedUnreadReturn?.returning) {
        skippedUnreadReturn.returning = false;
      }
      if (preserveSkippedUnread && pendingReadDeferCursor) cancelPendingChatRead();
      ScrollController.cancelUnreadAnchor({ clearAllRestore: true });
      unreadAnchorApplied = true;
      clearUpdateReloadPassiveReadPause();
      if (!preserveSkippedUnread) {
        sessionUnreadMarkerId = "";
        preservedUpdateUnreadMarkerId = "";
        skippedUnreadReturn = null;
      } else if (!sessionUnreadMarkerId && shouldDockUnread(unreadBefore)) {
        sessionUnreadMarkerId = unreadBefore.firstUnreadId;
      }
    } else if (keepRestore) {
      ScrollController.releaseBottomStick();
    }
    if (shouldCommitRead) {
      const latestBeforeSend = latestPersistedEntryId();
      if (latestBeforeSend) commitChatRead(latestBeforeSend, { immediate: false, timelineOnly: true });
    }
    const advanceSentTopicRead = (sentId) => {
      const rid = String(sentId || "").trim() || latestPersistedEntryId();
      if (!rid) return;
      const es = allKnownEntries(), info = computeReplyThreads(es), opts = { skipRender: true, skipWatermarkAdvance: true, skipNetwork: true, readEntryId: rid, topic: effTopic, entries: es, threadInfo: info };
      if (normRe?.entry) markTopicReadByEntryId(normRe.entry, es, opts);
      else if (activeThreadRoot && info.allThreads?.has(activeThreadRoot)) markTopicRead(info.allThreads.get(activeThreadRoot), { id: rid }, opts);
      else if (effTopic) {
        const tk = cleanTopicReadKey(effTopic), hit = tk && [...(info.allThreads?.values() || [])].find((th) => cleanTopicReadKey(th.topic) === tk);
        if (hit) markTopicRead(hit, { id: rid }, opts);
        else if (tk) markTopicReadByEntryId(rid, es, opts);
      }
    };
    const deferMobileSide = narrow() && view === "collie" && !!document.body?.classList?.contains("show-main");
    syncAnimPowerState();
    renderSuper({ scrollBottom, ...(keepRestore ? { restore: keepRestore } : {}) });
    if (scrollBottom && skippedUnreadReturn && view === "collie") {
      const scAfter = viewScroller("collie");
      const boxAfter = $("#super-thread");
      const firstEl = (scAfter && boxAfter) ? findUnreadRowEl(boxAfter, skippedUnreadReturn.unreadFirstId) : null;
      if (firstEl && typeof scAfter.getBoundingClientRect === "function" && typeof firstEl.getBoundingClientRect === "function") {
        const sr = scAfter.getBoundingClientRect();
        const er = firstEl.getBoundingClientRect();
        const maxTop = Math.max(0, scAfter.scrollHeight - scAfter.clientHeight);
        const effST = Math.min(scAfter.scrollTop, maxTop);
        const visTop = scAfter.scrollTop + (er.top - sr.top) - effST;
        if (sr.bottom > sr.top && er.bottom > er.top && visTop >= 0) {
          skippedUnreadReturn = null;
          updateSuperJump();
          maybeScheduleReadAtBottom({ fromUserAction: true });
        }
      }
    }
    if (deferMobileSide) scheduleLiveUpdates(LIVE_SIDE);
    else renderSide();
    let r;
    try {
      const needEffort = ("effort" in p || "kind" in p) && !!effort;
      const info = needEffort ? await modelsFor(t.kind, t.machine) : null;
      const sendEffort = needEffort ? (effortsFor(info, t.kind, model).includes(effort) ? effort : "") : "";
      const payload = {
        text,
        re: normRe?.entry || "",
        ...(opts.replyTo ? { reply_to: String(opts.replyTo) } : {}),
        ...(normRe?.excerpt && normRe.text ? { quote_text: normRe.text } : {}),
        ...(effTopic ? { topic: effTopic } : {}),
        ...(!isPick ? { resolve_opt: isResolveOpt } : {}),
        client_msg_id: clientMsgID,
        machine: "machine" in p ? (t.machine || "local") : "",
        kind: "kind" in p ? t.kind : "",
        model: "model" in p || "kind" in p ? model : "",
        effort: "effort" in p || "kind" in p ? sendEffort : "",
      };
      if (isPick) payload.pick = true;
      if (isInPlace) payload.in_place = true;
      r = await api("/api/super/say", { body: payload });
      if (!isPick && hasActiveSuperUpload()) pulseSuperTyping({ uploading: true });
    } catch (err) {
      if (recentUpdatedBySend && typeof restoreLastUnpinnedTopicRoot === "function") restoreLastUnpinnedTopicRoot(prevRecentRoot, prevRecentMeta);
      cancelSuperLocalSend(localSendTok);
      if (mine) {
        clearPendingSayTimer(mine._localId);
        if (isInPlace) clearInPlaceJustSent(mine._localId);
        const idx = pendingSays.indexOf(mine);
        if (idx >= 0) pendingSays.splice(idx, 1);
      }
      if (restoreRe && normRe && !replyTo) {
        const target = findChatEntryById(normRe.entry);
        if (target) {
          setReply(target, {
            focus: false,
            mode: re?.mode,
            ...(normRe.excerpt ? { excerptText: normRe.text } : {}),
            ...(effTopic ? { topic: effTopic } : {}),
            ...(opts.autoReFromSuggest && opts.autoReFromSuggest === normRe.entry ? { _fromSuggest: true } : {}),
          });
        }
      }
      opts.onRollback?.();
      const errSc = !scrollBottom && view === "collie" ? viewScroller("collie") : null;
      const errRestore = errSc && !isCollieNearBottom(errSc)
        ? (captureEntryAnchor(errSc, normRe?.entry || "") || captureColliePos(errSc))
        : null;
      if (errRestore) errRestore.atBottom = false;
      syncAnimPowerState();
      renderSide();
      renderSuper(errRestore ? { restore: errRestore } : undefined);
      throw err;
    }
    if (r?.switched && !r?.requeued) cancelSuperLocalSend(localSendTok);
    else ackSuperLocalSend(localSendTok, r?.entry || "");
    if (mine) {
      mine.id = r?.entry || mine.id || "";
      if (mine.id) rememberPromotedPending(mine.id, mine._localId);
    }
    const sentId = mine?.id || r?.entry || "";
    if (sentId) {
      if ((activeThreadRoot || localTopic) && typeof rememberRecentUnpinnedTopic === "function") {
        rememberRecentUnpinnedTopic({ rootId: activeThreadRoot || "", topic: localTopic, reEntry: normRe?.entry || sentId });
      }
      advanceSentTopicRead(sentId);
      if (shouldCommitRead) commitChatRead(sentId, { immediate: true, timelineOnly: true });
    }
    if (mine) {
      const idx = pendingSays.indexOf(mine);
      const inSup = !mine.id || sup.entries.some((e) => e.id === mine.id);
      if (idx >= 0 && inSup) {
        mine.pending = false;
        clearPendingSayTimer(mine._localId);
        pendingSays.splice(idx, 1);
        renderSuper();
        if (narrow() && view === "collie" && !!document.body?.classList?.contains("show-main")) {
          scheduleLiveUpdates(LIVE_SIDE);
        } else {
          renderSide();
        }
      } else if (isInPlace) {
        // Keep mine.pending active across the brief HTTP->SSE handoff so the
        // breathing green paw transitions seamlessly into is-processing / is-queued
        // without an intermediate blink; clear automatically if SSE lags.
        clearPendingSayTimer(mine._localId);
        const lk = mine._localId;
        if (lk) {
          pendingSayTimers.set(lk, setTimeout(() => {
            pendingSayTimers.delete(lk);
            if (mine.pending && pendingSays.includes(mine)) {
              mine.pending = false;
              renderSuper({ force: true });
            }
          }, 1500));
        }
        renderSuper();
      } else {
        mine.pending = false;
      }
    }
    const stillInToday = stayInToday && typeof todayViewActive !== "undefined" && !!todayViewActive && view === "collie" && !activeThreadRoot;
    if (stillInToday) {
      if (typeof scheduleTodayRefresh === "function") scheduleTodayRefresh();
      if (typeof showTodaySentHint === "function") showTodaySentHint(sentId);
    }
    if (!sup.router?.alive && (view !== "collie" || anchorWin)) {
      toast(tx("collie.waking", "正在唤醒 Collie…"));
    }
  }

  function resolveVisibleScrollerBounds(sc) {
    const sr = sc.getBoundingClientRect();
    let visTop = sr.top, visBottom = sr.bottom;
    const vv = typeof window !== "undefined" ? window.visualViewport : null;
    if (vv && typeof vv.height === "number" && vv.height > 0 && !(typeof vv.scale === "number" && vv.scale > 1.02)) {
      const vvTop = Math.max(0, Number(vv.offsetTop) || 0);
      const vvBottom = vvTop + vv.height;
      if (vvTop > visTop) visTop = vvTop;
      if (vvBottom < visBottom) {
        const foot = $("#super-composer");
        const footH = (foot && !foot.hidden && typeof foot.getBoundingClientRect === "function")
          ? Math.max(0, foot.getBoundingClientRect().height || 0) : 0;
        visBottom = Math.max(visTop + 40, vvBottom - footH);
      }
    }
    return { sr, visTop, visBottom };
  }
  function ensureReplyTargetVisible(sc, entryId, opts = {}) {
    if (!sc || !entryId || sc.clientHeight <= 0) return;
    const escId = typeof CSS !== "undefined" && typeof CSS.escape === "function" ? CSS.escape(entryId) : entryId;
    const msg = $("#super-thread")?.querySelector?.(`.msg[data-id="${escId}"]`);
    if (!msg || typeof msg.getBoundingClientRect !== "function" || typeof sc.getBoundingClientRect !== "function") return;
    const { sr, visTop, visBottom } = resolveVisibleScrollerBounds(sc, false);
    if (sr.height <= 0 || visBottom <= visTop) return;
    const cr = msg.getBoundingClientRect();
    const bottomPad = narrow() ? 16 : 18;
    let delta = 0;
    if (cr.bottom > visBottom - bottomPad) {
      const dec = msg.querySelector?.(":scope > .decision-wrap");
      const anchorRect = (cr.height > visBottom - visTop - bottomPad - 12 && dec && typeof dec.getBoundingClientRect === "function")
        ? dec.getBoundingClientRect()
        : cr;
      delta = anchorRect.bottom - (visBottom - bottomPad);
    } else if (cr.top < visTop) {
      delta = cr.top - (visTop + 12);
    }
    if (Math.abs(delta) < 2) return;
    const maxTop = Math.max(0, sc.scrollHeight - sc.clientHeight);
    const want = Math.max(0, Math.min(maxTop, sc.scrollTop + delta));
    if (Math.abs(want - sc.scrollTop) < 2) return;
    ScrollController.cancelSuperRAF();
    ScrollController.releaseBottomStick();
    if (opts.instant) {
      ScrollController.writeTop(sc, want, { markMs: 240 });
      updateSuperJump();
    } else {
      smartScrollCollie(sc, want, { markMs: 280 });
    }
  }
  function ensureInlineCardVisible(sc, entryId, opts = {}) {
    if (!sc || !entryId || sc.clientHeight <= 0) return;
    const escId = CSS.escape(entryId);
    const scope = inlineScope();
    const boxes = [...(scope?.querySelectorAll?.(`[data-inline-box="${escId}"]`) || [])];
    const card = boxes.find((b) => b && !b.hidden) || scope?.querySelector?.(`[data-inline-box="${escId}"]`);
    if (!card || card.hidden || typeof card.getBoundingClientRect !== "function" || typeof sc.getBoundingClientRect !== "function") return;
    const { sr, visTop, visBottom } = resolveVisibleScrollerBounds(sc, false);
    const cr = card.getBoundingClientRect();
    if (sr.height <= 0 || visBottom <= visTop) return;
    let bottomPad = narrow() ? 24 : 18;
    const jump = $("#super-jump");
    const jumpHiddenByInline = $("#v-collie")?.classList?.contains?.("is-inline-focus") && !jump?.classList?.contains?.("has-lock-new");
    if (jump && !jump.hidden && !jumpHiddenByInline && typeof jump.getBoundingClientRect === "function") {
      const jr = jump.getBoundingClientRect();
      if (jr.height > 0 && jr.top >= visTop && jr.top < visBottom) {
        bottomPad = Math.max(bottomPad, Math.min(Math.ceil(visBottom - jr.top) + 12, Math.max(24, Math.floor((visBottom - visTop) * 0.4))));
      }
    }
    const delta = cr.bottom > visBottom - bottomPad ? cr.bottom - (visBottom - bottomPad) : cr.top < visTop + 14 ? cr.top - (visTop + 14) : 0;
    if (Math.abs(delta) < 2) return;
    const maxTop = Math.max(0, sc.scrollHeight - sc.clientHeight);
    const want = Math.max(0, Math.min(maxTop, sc.scrollTop + delta));
    if (Math.abs(want - sc.scrollTop) < 2) return;
    ScrollController.cancelSuperRAF();
    ScrollController.releaseBottomStick();
    if (opts.instant) { ScrollController.writeTop(sc, want, { markMs: 240 }); updateSuperJump(); }
    else smartScrollCollie(sc, want, { markMs: 280 });
    if (typeof repositionFloatingRefSuggestIfOpen === "function") repositionFloatingRefSuggestIfOpen();
  }
  function closeInlineDecision(id, opts = {}) {
    if (!id || openInlineDecisionId !== id) return;
    const sc = view === "collie" ? viewScroller("collie") : null;
    const isComment = !!$("#super-thread")?.querySelector?.(`form.reply-inline.is-comment[data-inline-box="${CSS.escape(id)}"]`);
    const wasNearBottom = !!(sc && !anchorWin && isCollieNearBottom(sc));
    const keepSnap = sc && !wasNearBottom && (isComment || !isCollieNearBottom(sc))
      ? (captureEntryAnchor(sc, id) || captureColliePos(sc))
      : null;
    if (keepSnap) keepSnap.atBottom = false;
    if (!getInlineDraft(id).trim() && !getInlineFiles(id).length) clearInlineCommentQuote(id);
    clearCollieInlineFocusHold();
    openInlineDecisionId = null;
    lastInlineFocusMeta = null;
    if (isInlineInputEl(document.activeElement)) document.activeElement.blur?.();
    if (typeof closeInlineRefSuggest === "function") closeInlineRefSuggest();
    renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
    syncCollieInlineFocus({ forceClear: true });
    if (wasNearBottom && sc && !anchorWin && isCollieNearBottom(sc)) {
      ScrollController.armBottomStick({ clearRestore: true });
    }
    updateSuperJump();
    if (opts.restoreFocus) {
      const scope = $("#super-thread");
      (scope?.querySelector?.(`[data-toggle-inline="${CSS.escape(id)}"]`)
        || scope?.querySelector?.(`.re-btn[data-re="${CSS.escape(id)}"]`))?.focus?.({ preventScroll: true });
    }
  }
  // The latest bottom-most visible row in the current view sits right above the
  // main composer: selection quotes there keep the bottom composer quote flow
  // instead of stacking a second input directly above it.
  function isBottomMostFeedEntry(id) {
    if (!id) return false;
    const list = activeThreadRoot
      ? (Array.isArray(_lastRenderedSuperEntries) ? _lastRenderedSuperEntries : [])
      : chatEntries();
    if (!activeThreadRoot && anchorWin?.hasNewer) return false;
    const adjacent = computeAdjacentInPlaceKeys(list);
    for (let i = list.length - 1; i >= 0; i--) {
      const x = list[i];
      if (!x) continue;
      if (x.role === "event" && x.tone === "spawn") continue;
      if (isHiddenSuperEntry(x) && !isAdjacentInPlaceEntry(x, adjacent)) continue;
      return x.id === id;
    }
    return false;
  }
  function canOpenInlineComment(e, btn) {
    if (narrow()) return false;
    if (!e?.id || e.role !== "collie") return false;
    if (!btn?.closest?.("#super-thread")) return false;
    if (btn.closest?.(".msg.assistant")?.querySelector?.(":scope > .decision-wrap")) return false;
    if (openInlineDecisionId === e.id) return true;
    // A stale row whose entry already slid out of the active view cannot host
    // an input after the next render: keep the composer quote flow.
    const activeList = activeThreadRoot ? (_lastRenderedSuperEntries || allKnownEntries()) : chatEntries();
    return activeList.some((x) => x?.id === e.id);
  }
  function canOpenInlineQuoteComment(e) {
    if (narrow()) return false;
    if (!e?.id || (e.role !== "collie" && e.role !== "user")) return false;
    const activeList = activeThreadRoot ? (_lastRenderedSuperEntries || allKnownEntries()) : chatEntries();
    if (!activeList.some((x) => x?.id === e.id)) return false;
    return !isBottomMostFeedEntry(e.id);
  }
  function openInlineQuoteComment(entry, excerpt, opts = {}) {
    const id = entry?.id || "";
    const cleanQuote = typeof cleanSelectionQuoteText === "function" ? cleanSelectionQuoteText(excerpt) : String(excerpt || "").trim();
    if (!id || !cleanQuote || !canOpenInlineQuoteComment(entry)) return false;
    const sc = view === "collie" ? viewScroller("collie") : null;
    if (replyTo?.mode === "supplement") {
      const inp = $("#super-input");
      if (inp) {
        setInlineDraft(replyTo.entry, inp.value);
        inp.value = "";
        grow(inp);
      }
      setReply(null);
    }
    const keepSnap = sc ? (captureEntryAnchor(sc, id, { pinScreen: true }) || captureColliePos(sc)) : null;
    if (keepSnap) keepSnap.atBottom = false;
    ScrollController.cancelInitialAnchor();
    ScrollController.releaseBottomStick({ cancelRAF: true });
    if (typeof closeInlineRefSuggest === "function") closeInlineRefSuggest();
    setInlineCommentQuote(id, cleanQuote);
    openInlineDecisionId = id;
    lastInlineFocusMeta = null;
    renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
    focusInlineDecisionInput(id);
    const post = () => {
      if (openInlineDecisionId !== id) return;
      if (!isInlineInputEl(document.activeElement) && isVoidInlineFocus(document.activeElement, sc)) focusInlineDecisionInput(id);
      if (sc) ensureInlineCardVisible(sc, id);
    };
    if (typeof requestAnimationFrame === "function") requestAnimationFrame(post);
    else post();
    return true;
  }
  function toggleInlineComment(id, btn = null) {
    if (!id) return;
    if (narrow()) {
      const target = findChatEntryById(id);
      if (!target) return;
      if (openInlineDecisionId) {
        openInlineDecisionId = null;
        lastInlineFocusMeta = null;
        clearCollieInlineFocusHold();
        syncCollieInlineFocus({ forceClear: true });
      }
      if (replyTo?.mode === "supplement" && replyTo.entry !== target.id) {
        const inp = $("#super-input");
        if (inp) {
          setInlineDraft(replyTo.entry, inp.value);
          inp.value = "";
          grow(inp);
        }
      }
      setReply(target, { mode: "quote" });
      return;
    }
    const sc = view === "collie" ? viewScroller("collie") : null;
    if (replyTo?.mode === "supplement") {
      const inp = $("#super-input");
      if (inp) {
        setInlineDraft(replyTo.entry, inp.value);
        inp.value = "";
        grow(inp);
      }
      setReply(null);
    }
    if (typeof closeInlineRefSuggest === "function") closeInlineRefSuggest();
    const opening = openInlineDecisionId !== id;
    const wasNearBottom = !opening && !!(sc && !anchorWin && isCollieNearBottom(sc));
    // Lock the reading position on the card itself: opening or closing the
    // input never chases the bottom and never moves the comment button.
    const keepSnap = sc && (opening || !wasNearBottom) ? (captureEntryAnchor(sc, id, { pinScreen: true }) || captureColliePos(sc)) : null;
    if (keepSnap) keepSnap.atBottom = false;
    if (opening) {
      ScrollController.cancelInitialAnchor();
      ScrollController.releaseBottomStick({ cancelRAF: true });
    }
    if (!opening && !getInlineDraft(id).trim() && !getInlineFiles(id).length) clearInlineCommentQuote(id);
    if (!opening) clearCollieInlineFocusHold();
    openInlineDecisionId = opening ? id : null;
    lastInlineFocusMeta = null;
    if (!opening && isInlineInputEl(document.activeElement)) document.activeElement.blur?.();
    renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
    if (!opening) {
      syncCollieInlineFocus({ forceClear: true });
      if (wasNearBottom && sc && !anchorWin && isCollieNearBottom(sc)) {
        ScrollController.armBottomStick({ clearRestore: true });
      }
      updateSuperJump();
      btn?.focus?.({ preventScroll: true });
      return;
    }
    const focusedInp = focusInlineDecisionInput(id);
    if (focusedInp && focusedInp.value) {
      syncInlineInputState(focusedInp, { saveDraft: false, skipTyping: true });
    }
    const post = () => {
      if (openInlineDecisionId !== id) return;
      if (!isInlineInputEl(document.activeElement) && isVoidInlineFocus(document.activeElement, sc)) {
        const focusedInp = focusInlineDecisionInput(id);
    if (focusedInp && focusedInp.value) {
      syncInlineInputState(focusedInp, { saveDraft: false, skipTyping: true });
    }
      }
      if (sc) ensureInlineCardVisible(sc, id);
    };
    if (typeof requestAnimationFrame === "function") requestAnimationFrame(post);
    else post();
  }
  function commentDropForm(ev) {
    const row = ev?.target?.closest?.("#super-thread .say, #super-thread .mine");
    const form = row?.querySelector?.("form.reply-inline.is-comment[data-inline-box]");
    return form && form.closest?.(".say, .mine") === row ? form : null;
  }
  document.addEventListener("dragover", (ev) => {
    if (![...(ev.dataTransfer?.types || [])].includes("Files")) return;
    const form = commentDropForm(ev);
    if (!form) return;
    ev.preventDefault();
    form.classList?.add?.("is-drop");
  });
  document.addEventListener("dragleave", (ev) => {
    const form = commentDropForm(ev);
    if (!form) return;
    const row = form.closest?.(".say, .mine");
    if (!ev.relatedTarget || !row?.contains?.(ev.relatedTarget)) form.classList?.remove?.("is-drop");
  });
  document.addEventListener("drop", (ev) => {
    const form = commentDropForm(ev);
    if (!form) return;
    form.classList?.remove?.("is-drop");
    const dt = ev.dataTransfer;
    const rawFiles = collectTransferFiles(dt);
    const htmlImgs = extractHtmlDataImages(dt?.getData?.("text/html") || "");
    if (!rawFiles.length && !htmlImgs.length) return;
    ev.preventDefault();
    const id = form.dataset?.inlineBox || "";
    if (id) addInlineFileEntries(id, buildTransferEntries(rawFiles, htmlImgs, "drop"), "drop");
  });

  const busyReplyOpts = new Set();
  async function submitInlineDecision(id, rawText, opts = {}) {
    const rawTrim = String(rawText || "").trim();
    const curFiles = getInlineFiles(id);
    if (!id || (!rawTrim && !curFiles.length) || busyReplyOpts.has(id)) return;
    if (curFiles.some((f) => f.err)) {
      toast(fileErrHint(curFiles), "attn");
      return;
    }
    if (!rawTrim && curFiles.some((f) => f.uploading || (!f.path && !f.err))) {
      toast(tx("up.waitUploading", "附件还在上传中，请稍候完成再发送"), "attn");
      return;
    }
    busyReplyOpts.add(id);
    if (typeof closeInlineRefSuggest === "function") closeInlineRefSuggest();
    const prevQuote = getInlineCommentQuote(id);
    const isComment = typeof opts.isComment === "boolean"
      ? opts.isComment
      : (!!prevQuote || !!$("#super-thread")?.querySelector?.(`form.reply-inline.is-comment[data-inline-box="${CSS.escape(id)}"]`));
    const takenFiles = curFiles.slice();
    inlineDecisionFiles.delete(id);
    let text = rawTrim;
    if (takenFiles.length) {
      try {
        text = takenFiles.every((f) => f.path && !f.uploading && !f.err)
          ? formatWithFiles(takenFiles, rawTrim)
          : await withFiles(takenFiles, rawTrim);
        seedUploadedThumbs(takenFiles);
      } catch (err) {
        inlineDecisionFiles.set(id, takenFiles);
        syncInlineFilesDom(id);
        busyReplyOpts.delete(id);
        toast(err.message, "attn", err?.toastOpts || null);
        return;
      }
    }
    const prevDraft = getInlineDraft(id);
    clearInlineDraft(id);
    clearInlineCommentQuote(id);
    clearCollieInlineFocusHold();
    if (openInlineDecisionId === id) openInlineDecisionId = null;
    if (lastInlineFocusMeta?.id === id) lastInlineFocusMeta = null;
    syncCollieInlineFocus({ forceClear: true });
    if (replyTo?.mode === "supplement" && (replyTo.entry === id || isSuperComposerEmpty())) setReply(null);
    const e = findChatEntryById(id);
    const sc = viewScroller("collie");
    const nearBot = !anchorWin && isCollieNearBottom(sc);
    // An in-place comment always stays on its card (never dragged to the
    // bottom); the bottom .super-jump pill announces Collie's reply.
    const isInPlace = isComment || !nearBot;
    const shouldCommitRead = nearBot && !skippedUnreadReturn;
    const keepSnap = (isComment || !nearBot) ? ScrollController.captureInPlaceSnap(sc, id) : null;
    if (!isComment) {
      pickedReplyOpts.set(id, { state: "custom", text, at: new Date().toISOString(), sending: true, inPlace: isInPlace });
      markDecisionJustSettled(id);
    }
    markTopicReadByEntryId(id, allKnownEntries(), { skipRender: true, skipWatermarkAdvance: !shouldCommitRead, skipNetwork: true });
    const reWho = e?.role === "user" ? tx("common.you", "你") : identityDisplayName();
    const reObj = prevQuote
      ? { entry: e ? e.id : id, who: reWho, text: prevQuote, excerpt: true }
      : (e ? { entry: e.id, who: reWho, text: e.text } : { entry: id, who: reWho, text: "" });
    try {
      await sendSuper(
        text,
        reObj,
        false,
        undefined,
        {
          inPlace: isInPlace,
          resolveOpt: !isComment,
          scrollBottom: !isComment && nearBot,
          commitRead: shouldCommitRead,
          restore: keepSnap,
          onRollback: () => {
            pickedReplyOpts.delete(id);
            justSettledDecisions.delete(id);
            receiptAnimSeen.delete(id);
            setInlineDraft(id, prevDraft || rawTrim);
            if (prevQuote) setInlineCommentQuote(id, prevQuote);
            if (takenFiles.length) inlineDecisionFiles.set(id, takenFiles);
          },
        },
      );
      takenFiles.forEach((f) => { if (f.thumb) { try { URL.revokeObjectURL(f.thumb); } catch {} f.thumb = ""; } f.blob = null; });
      const picked = pickedReplyOpts.get(id);
      if (picked) {
        picked.sending = false;
      }
    } catch (err) {
      pickedReplyOpts.delete(id);
      receiptAnimSeen.delete(id);
      justSettledDecisions.delete(id);
      setInlineDraft(id, prevDraft || rawTrim);
      if (prevQuote) setInlineCommentQuote(id, prevQuote);
      if (takenFiles.length) {
        inlineDecisionFiles.set(id, takenFiles);
        syncInlineFilesDom(id);
      }
      toast(err.message, "attn", err?.toastOpts || null);
    } finally {
      busyReplyOpts.delete(id);
    }
  }
  async function handleQuickOptionClick(ev, opts = {}) {
    const gotoNew = ev.target.closest("[data-superseded-goto]");
    if (gotoNew) {
      ev.preventDefault();
      const targetId = gotoNew.dataset.supersededGoto;
      if (targetId) await jumpToEntry(targetId);
      return true;
    }
    const openFileBtn = ev.target.closest("[data-open-file]");
    const ipMore = ev.target.closest("button.ip-more[data-ip-more]");
    if (ipMore) {
      ev.preventDefault();
      toggleInPlaceFold(ipMore);
      return true;
    }
    if (openFileBtn) {
      ev.preventDefault();
      openFile(openFileBtn.dataset.openFile);
      return true;
    }
    const dis = ev.target.closest("[data-dismiss]");
    if (dis) { ev.preventDefault(); dismissPending(dis.dataset.dismiss); return true; }
    const ack = ev.target.closest(".reply-ack[data-ack], .reply-ack-inline[data-ack]");
    if (ack) { ev.preventDefault(); dismissPending(ack.dataset.ack); return true; }
    const tog = ev.target.closest("[data-toggle-inline]");
    if (tog) {
      ev.preventDefault();
      const id = tog.dataset.toggleInline;
      const sc = view === "collie" ? viewScroller("collie") : null;
      const openingInline = openInlineDecisionId !== id;
      const keepSnap = sc && (openingInline || !isCollieNearBottom(sc))
        ? (captureEntryAnchor(sc, id, { pinScreen: true }) || captureColliePos(sc))
        : null;
      if (keepSnap) keepSnap.atBottom = false;
      if (openingInline) {
        ScrollController.cancelInitialAnchor();
        ScrollController.releaseBottomStick({ cancelRAF: true });
      }

      if (narrow()) {
        const inp = $("#super-input");
        if (replyTo?.entry === id && replyTo?.mode === "supplement") {
          if (inp) {
            setInlineDraft(id, inp.value);
            inp.value = "";
            grow(inp);
          }
          setReply(null);
          renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
          return true;
        }
        if (replyTo?.mode === "supplement" && replyTo.entry && inp) {
          setInlineDraft(replyTo.entry, inp.value);
        }
        const hadSupplement = replyTo?.mode === "supplement";
        openInlineDecisionId = null;
        lastInlineFocusMeta = null;
        const target = findChatEntryById(id);
        if (target) {
          setReply(target, { mode: "supplement", focus: false });
          if (inp && (hadSupplement || !inp.value.trim())) {
            inp.value = getInlineDraft(id);
            grow(inp);
          }
          renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
          if (inp) {
            inp.focus({ preventScroll: true });
            const end = inp.value.length;
            inp.setSelectionRange?.(end, end);
          }
        }
        return true;
      }

      if (replyTo?.mode === "supplement") {
        const inp = $("#super-input");
        if (inp) {
          setInlineDraft(replyTo.entry, inp.value);
          inp.value = "";
          grow(inp);
        }
        setReply(null);
      }
      if (typeof closeInlineRefSuggest === "function") closeInlineRefSuggest();
      clearInlineCommentQuote(id);
      openInlineDecisionId = openInlineDecisionId === id ? null : id;
      if (!openInlineDecisionId) lastInlineFocusMeta = null;
      renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
      if (openInlineDecisionId) {
        const targetId = openInlineDecisionId, targetSc = inlineScroller();
        focusInlineDecisionInput(targetId);
        const post = () => {
          if (openInlineDecisionId !== targetId) return;
          if (!isInlineInputEl(document.activeElement) && isVoidInlineFocus(document.activeElement, targetSc)) focusInlineDecisionInput(targetId);
          if (targetSc) ensureInlineCardVisible(targetSc, targetId);
        };
        if (typeof requestAnimationFrame === "function") requestAnimationFrame(post);
        else post();
      }
      return true;
    }
    const clearQuoteBtn = ev.target.closest("[data-inline-quote-clear]");
    if (clearQuoteBtn) {
      ev.preventDefault();
      const entryId = clearQuoteBtn.dataset.inlineQuoteClear || clearQuoteBtn.closest?.("[data-inline-box]")?.dataset?.inlineBox || "";
      if (entryId) {
        clearInlineCommentQuote(entryId);
        const hasBody = !!(getInlineDraft(entryId).trim() || getInlineFiles(entryId).length);
        if (!hasBody) {
          closeInlineDecision(entryId, { restoreFocus: false });
        } else {
          const sc = view === "collie" ? viewScroller("collie") : null;
          const keepSnap = sc ? (captureEntryAnchor(sc, entryId) || captureColliePos(sc)) : null;
          if (keepSnap) keepSnap.atBottom = false;
          renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
          focusInlineDecisionInput(entryId);
        }
      }
      return true;
    }
    const retryFileBtn = ev.target.closest("[data-inline-file-retry]");
    if (retryFileBtn) {
      ev.preventDefault();
      const entryId = retryFileBtn.dataset.inlineFileEntry || retryFileBtn.closest?.("[data-inline-box]")?.dataset?.inlineBox || "";
      const idx = +retryFileBtn.dataset.inlineFileRetry;
      const list = getInlineFiles(entryId);
      const f = (entryId && idx >= 0 && idx < list.length) ? list[idx] : null;
      if (!f || f.uploading || f.removed || (!f.blob && !f.entry?.isFile && !f.rawFile)) return true;
      const needsRefresh = !f.blob || (f.blob === f.rawFile && !!f.entry?.isFile);
      f.done = needsRefresh ? retryInlineFile(entryId, f) : uploadInlineFile(entryId, f);
      return true;
    }
    const rmFileBtn = ev.target.closest("[data-inline-file-rm]");
    if (rmFileBtn) {
      ev.preventDefault();
      const entryId = rmFileBtn.dataset.inlineFileEntry || rmFileBtn.closest?.("[data-inline-box]")?.dataset?.inlineBox || "";
      const idx = +rmFileBtn.dataset.inlineFileRm;
      const list = getInlineFiles(entryId);
      if (entryId && idx >= 0 && idx < list.length) {
        const [f] = list.splice(idx, 1);
        if (f) {
          f.removed = true;
          try { f._cancelRead?.(); } catch {}
          try { f.abort?.abort(); } catch {}
          if (f.thumb) { try { URL.revokeObjectURL(f.thumb); } catch {} f.thumb = ""; }
          f.blob = null;
        }
        if (!list.length) inlineDecisionFiles.delete(entryId);
        syncInlineFilesDom(entryId);
        if (isCollieInlineFocusHeld() && !isMainInlineFocused()) focusInlineDecisionInput(entryId);
        clearCollieInlineFocusHold();
        syncCollieInlineFocus();
      }
      return true;
    }
    const previewFileEl = ev.target.closest("[data-inline-file-preview]");
    if (previewFileEl) {
      ev.preventDefault();
      ev.stopPropagation();
      const entryId = previewFileEl.dataset.inlineFileEntry || previewFileEl.closest?.("[data-inline-box]")?.dataset?.inlineBox || "";
      const idx = +previewFileEl.dataset.inlineFilePreview;
      if (entryId && Number.isInteger(idx) && idx >= 0) {
        openPendingImagePreview(getInlineFiles(entryId), idx);
      }
      return true;
    }
    const attachBtn = ev.target.closest("[data-inline-attach]");
    if (attachBtn) {
      ev.preventDefault();
      const entryId = attachBtn.dataset.inlineAttach;
      if (entryId) openInlineFilePicker(entryId);
      return true;
    }
    const sendBtn = ev.target.closest("[data-inline-send]");
    if (sendBtn) {
      ev.preventDefault();
      const id = sendBtn.dataset.inlineSend;
      const box = sendBtn.closest("[data-inline-box]");
      const inp = box?.querySelector?.("[data-inline-input]");
      if (inp?.value?.trim() || getInlineFiles(id).length) await submitInlineDecision(id, inp?.value || "", { isComment: !!box?.classList?.contains?.("is-comment") });
      else { clearCollieInlineFocusHold(); syncCollieInlineFocus(); }
      return true;
    }
    const b = ev.target.closest(".reply-opt[data-opt]") || ev.target.closest(".rr-orig-opt.is-clickable[data-opt]") || ev.target.closest(".md-cmp-hit[data-opt]");
    if (!b) return false;
    const isRepick = !!b.classList?.contains?.("rr-orig-opt");
    const isCmpHit = !!b.classList?.contains?.("md-cmp-hit");
    const grp = isCmpHit
      ? (b.closest(".md-compare[data-cmp-entry]") || b.closest(".md-compare"))
      : (b.closest(".reply-opts[data-entry]") || b.closest(".reply-receipt[data-entry]"));
    const id = isCmpHit ? (b.dataset.entry || grp?.dataset?.cmpEntry || "") : grp?.dataset.entry;
    if (!grp || !id || grp.dataset.busy || busyReplyOpts.has(id)) return true;
    busyReplyOpts.add(id);
    if (typeof closeInlineRefSuggest === "function") closeInlineRefSuggest();
    grp.dataset.busy = "1";
    const sibDec = isCmpHit ? grp.closest?.(".msg")?.querySelector?.(`.decision-wrap[data-decision="${CSS.escape(id)}"]`) : null;
    const disableBtns = (disabled) => {
      if (isCmpHit) {
        grp.querySelectorAll?.(".md-cmp-hit")?.forEach?.((x) => { x.disabled = disabled; });
        sibDec?.querySelectorAll?.("button")?.forEach?.((x) => { x.disabled = disabled; });
      } else {
        (isRepick ? grp.querySelectorAll(".rr-orig-opt.is-clickable") : grp.querySelectorAll("button")).forEach((x) => { x.disabled = disabled; });
      }
    };
    disableBtns(true);
    const text = b.dataset.opt;
    clearInlineDraft(id);
    if (openInlineDecisionId === id) openInlineDecisionId = null;
    if (lastInlineFocusMeta?.id === id) lastInlineFocusMeta = null;
    if (replyTo?.mode === "supplement" && (replyTo.entry === id || isSuperComposerEmpty())) setReply(null);
    const cmpCol = isCmpHit ? b.closest?.(".md-cmp-col") : null;
    const canPlayOptSettle = !isRepick && !prefersReducedMotion() && !document.hidden
      && typeof grp.getAnimations === "function" && !!grp.classList && !!b.classList;
    if (canPlayOptSettle) {
      if (isCmpHit) {
        cmpCol?.classList?.add?.("is-selected");
        grp.classList.add("has-picked");
      } else {
        b.classList.add("is-chosen");
        grp.classList.add("is-settling");
      }
      await new Promise((r) => setTimeout(r, 80));
    }
    const e = findChatEntryById(id);
    const sc = viewScroller("collie");
    const nearBot = !activeThreadRoot && !anchorWin && isCollieNearBottom(sc);
    const shouldCommitRead = nearBot && !skippedUnreadReturn;
    const keepSnap = !nearBot ? ScrollController.captureInPlaceSnap(sc, id) : null;
    pickedReplyOpts.set(id, { state: "picked", text, at: new Date().toISOString(), sending: true });
    markDecisionJustSettled(id);
    const switchIdxRaw = b.dataset.switchOptIdx;
    markTopicReadByEntryId(id, allKnownEntries(), { skipRender: true, skipWatermarkAdvance: !shouldCommitRead, skipNetwork: switchIdxRaw === undefined || switchIdxRaw === "" });
    if (switchIdxRaw !== undefined && switchIdxRaw !== "") {
      const switchIdx = Number(switchIdxRaw);
      renderSuper({ force: true });
      try {
        const res = await api("/api/super/router/recover", {
          method: "POST",
          body: { entry_id: id, option_index: switchIdx },
        });
        const picked = pickedReplyOpts.get(id);
        if (picked) picked.sending = false;
        chpEnginesLoaded = false;
        chpModelsInfo = null;
        chpModelsKind = "";
        chpPopSig = "";
        if (res && res.settings && typeof res.settings === "object") {
          chpSyncSettingsBase(res.settings, sup.router);
        }
        if (sup.router && res && res.kind) {
          sup.router.kind = chpKindKey(res.kind);
          sup.router.quota_kind = "";
          sup.router.model = res.model || "";
          sup.router.fallback_active = false;
          sup.router.error = null;
        }
        renderCollieHead();
        renderCollieHeadPop();
        renderRouterPendingBars();
        syncQuotaContext();
        const targetDisp = (res && res.target) || (curLang() === "en" ? locEv(text) : text);
        toast(tx("collie.quotaSwitchOk", "已切至 {target}，正在继续处理刚才的消息", { target: targetDisp }));
        api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
      } catch (err) {
        pickedReplyOpts.delete(id);
        justSettledDecisions.delete(id);
        receiptAnimSeen.delete(id);
        b.classList?.remove("is-chosen");
        grp.classList?.remove("is-settling");
        cmpCol?.classList?.remove?.("is-selected");
        grp.classList?.remove?.("has-picked");
        delete grp.dataset.busy;
        disableBtns(false);
        toast(err?.message || tx("collie.quotaSwitchFailed", "切换失败，请稍后重试"), "attn", err?.toastOpts || null);
      } finally {
        busyReplyOpts.delete(id);
      }
      return true;
    }
    try {
      await sendSuper(
        text,
        e ? { entry: e.id, who: identityDisplayName(), text: e.text } : { entry: id, who: identityDisplayName(), text: "" },
        false,
        undefined,
        {
          pick: true,
          scrollBottom: nearBot,
          commitRead: shouldCommitRead,
          restore: keepSnap,
          onRollback: () => {
            pickedReplyOpts.delete(id);
            justSettledDecisions.delete(id);
            receiptAnimSeen.delete(id);
          },
        },
      );
      const picked = pickedReplyOpts.get(id);
      if (picked) {
        picked.sending = false;
      }
    } catch (err) {
      pickedReplyOpts.delete(id);
      justSettledDecisions.delete(id);
      receiptAnimSeen.delete(id);
      b.classList?.remove("is-chosen");
      grp.classList?.remove("is-settling");
      cmpCol?.classList?.remove?.("is-selected");
      grp.classList?.remove?.("has-picked");
      delete grp.dataset.busy;
      disableBtns(false);
      toast(err.message, "attn", err?.toastOpts || null);
    } finally {
      busyReplyOpts.delete(id);
    }
    return true;
  }
  $("#super-thread").addEventListener("click", (ev) => { handleQuickOptionClick(ev); });
  let inlineFilePickerEl = null;
  let inlineFilePickerTargetId = "";
  function openInlineFilePicker(entryId) {
    if (!entryId || typeof document.createElement !== "function") return;
    inlineFilePickerTargetId = entryId;
    if (!inlineFilePickerEl) {
      inlineFilePickerEl = document.createElement("input");
      inlineFilePickerEl.type = "file";
      inlineFilePickerEl.multiple = true;
      inlineFilePickerEl.className = "file-picker-input";
      inlineFilePickerEl.tabIndex = -1;
      inlineFilePickerEl.addEventListener("change", () => {
        const tid = inlineFilePickerTargetId;
        const picked = [...(inlineFilePickerEl.files || [])];
        inlineFilePickerEl.value = "";
        if (document.activeElement === inlineFilePickerEl) inlineFilePickerEl.blur?.();
        if (tid && picked.length) addInlineFileEntries(tid, picked.map((file) => ({ candidates: [{ file }] })), "pick");
        clearCollieInlineFocusHold();
        syncCollieInlineFocus();
        reconcileMobileViewportAfterReturn({ afterExternalReturn: true });
      });
      inlineFilePickerEl.addEventListener("cancel", () => {
        if (document.activeElement === inlineFilePickerEl) inlineFilePickerEl.blur?.();
        clearCollieInlineFocusHold();
        syncCollieInlineFocus();
        reconcileMobileViewportAfterReturn({ afterExternalReturn: true });
      });
      document.body?.appendChild?.(inlineFilePickerEl);
    }
    try { inlineFilePickerEl.value = ""; } catch {}
    if (typeof inlineFilePickerEl.showPicker === "function") {
      try { inlineFilePickerEl.showPicker(); return; } catch {}
    }
    inlineFilePickerEl.click?.();
  }
  function uploadInlineFile(entryId, f, opts = {}) {
    if (!entryId) return Promise.resolve();
    return uploadAttachmentEntry(f, {
      getMachine: () => targetNow().machine || "",
      fallbackToHubOnOffline: true,
      logTag: "inline-upload",
      onStart: () => {
        syncInlineFilesDom(entryId);
        pulseSuperTyping({ uploading: true });
      },
      onProgress: (item) => patchInlineFileProgressDom(entryId, item),
      onOfflineFallback: (offlineId) => {
        if (opts.isOfflineNotified?.()) return;
        opts.markOfflineNotified?.();
        toast(tx("up.offlineFallbackHub", "{machine} 当前离线，附件已暂存到 Hub 本机", { machine: machineOfflineLabel(offlineId) }));
      },
      onFinally: (item) => {
        if (!item.removed) syncInlineFilesDom(entryId);
        pulseSuperTyping({ uploading: hasActiveSuperUpload() });
      },
    });
  }
  function retryInlineFile(entryId, f) {
    if (!entryId) return Promise.resolve();
    return retryAttachmentEntry(f, {
      logTag: "inline-retry-read",
      onStart: () => {
        syncInlineFilesDom(entryId);
        pulseSuperTyping({ uploading: true });
      },
      onFailFinally: (item) => {
        if (!item.removed) syncInlineFilesDom(entryId);
        pulseSuperTyping({ uploading: hasActiveSuperUpload() });
      },
      upload: (item) => uploadInlineFile(entryId, item),
    });
  }
  function addInlineFileEntries(entryId, entries, source = "paste") {
    if (!entryId || !entries?.length) return;
    let list = inlineDecisionFiles.get(entryId);
    if (!list) { list = []; inlineDecisionFiles.set(entryId, list); }
    enqueueAttachmentEntries(list, entries, source, {
      logTag: "inline-prepare",
      onPrepareFail: () => {
        syncInlineFilesDom(entryId);
        pulseSuperTyping({ uploading: hasActiveSuperUpload() });
      },
      onBatchAdded: () => {
        syncInlineFilesDom(entryId);
        pulseSuperTyping({ uploading: true });
      },
      upload: (item, batchCtx) => uploadInlineFile(entryId, item, batchCtx),
    });
  }
  function syncInlineInputState(inp, opts = {}) {
    if (!inp) return;
    const id = inp.dataset?.inlineInput;
    if (!id) return;
    if (opts.saveDraft !== false) setInlineDraft(id, inp.value);
    if (!window.CSS?.supports?.("field-sizing", "content") && inp.parentElement?.dataset) {
      inp.parentElement.dataset.replicatedValue = inp.value;
    }
    const box = inp.closest?.("[data-inline-box]");
    if (box) {
      const prevH = typeof box._riLastH === "number" ? box._riLastH : 0;
      const curH = (typeof inp.offsetHeight === "number" && inp.offsetHeight > 0) ? inp.offsetHeight : (inp.scrollHeight || 0);
      const pill = inlinePillLayout(inp.value);
      const canSoftWrap = inp.value.length > 10 || (typeof inp.clientWidth === "number" && inp.clientWidth > 0 && inp.clientWidth < 180);
      const isMulti = pill.multi || (canSoftWrap && curH > 34);
      if (box.classList?.contains?.("is-multiline") !== isMulti) {
        box.classList?.toggle?.("is-multiline", isMulti);
      }
      if (curH > 0) box._riLastH = curH;
      const grew = (prevH > 0 && curH > prevH + 1) || (prevH === 0 && isMulti);
      if ((isMulti && grew) || opts.scrollIntoView) {
        const sc = view === "collie" ? viewScroller("collie") : null;
        if (sc) ensureInlineCardVisible(sc, id, { inDrawer: false, instant: true });
      }
    }
    const btn = box?.querySelector?.("[data-inline-send]");
    if (btn) btn.disabled = !String(inp.value || "").trim() && !getInlineFiles(id).length;
    if (!opts.skipTyping) pulseSuperTyping({ hasDraft: !!String(inp.value || "").trim() });
  }
  document.addEventListener("paste", (ev) => {
    const inp = ev.target?.closest?.("[data-inline-input]");
    if (!inp) return;
    const id = inp.dataset.inlineInput;
    if (!id) return;
    const dt = ev.clipboardData;
    const rawFiles = collectTransferFiles(dt);
    const html = dt?.getData?.("text/html") || "";
    const plain = dt?.getData?.("text/plain") || "";
    const htmlImgs = extractHtmlDataImages(html);
    if (rawFiles.length) {
      ev.preventDefault();
      addInlineFileEntries(id, buildTransferEntries(rawFiles, htmlImgs, "paste"), "paste");
      return;
    }
    if (!plain.trim() && htmlImgs.length) {
      ev.preventDefault();
      addInlineFileEntries(id, buildTransferEntries([], htmlImgs, "paste"), "paste");
      return;
    }
    if (!plain.trim() && /<img\b[^>]*\bsrc\s*=/i.test(html)) {
      ev.preventDefault();
      readClipboardBitmapFallback(tx("up.pastedImgPng", "粘贴的图片.png")).then((rec) => {
        if (rec?.ok) addInlineFileEntries(id, [{ candidates: [{ prebuilt: rec }] }], "paste");
        else toast(tx("up.pasteStaleToast", "剪贴板里的图片已失效或受限，请重新复制或直接拖入/选择文件"), "attn");
      });
      return;
    }
    const richText = extractPastedRichLinks(html, plain);
    if (richText !== null && insertPastedText(inp, richText)) {
      ev.preventDefault();
      syncInlineInputState(inp);
      return;
    }
    if (plain.trim()) {
      Promise.resolve().then(() => { if (inp.isConnected) syncInlineInputState(inp); });
    }
  });
  document.addEventListener("submit", (ev) => {
    const form = ev.target?.closest?.("form.reply-inline[data-inline-box]");
    if (!form) return;
    ev.preventDefault();
    const id = form.dataset.inlineBox;
    const inp = form.querySelector?.("[data-inline-input]");
    if (inp?.value?.trim() || getInlineFiles(id).length) submitInlineDecision(id, inp?.value || "", { isComment: !!form.classList?.contains?.("is-comment") });
  });
  document.addEventListener("input", (ev) => {
    const inp = ev.target?.closest?.("[data-inline-input]");
    if (!inp) return;
    syncInlineInputState(inp);
    if (!ev?.isComposing && !inp._imeTracker?.composing && typeof syncRefSuggestForInput === "function") {
      syncRefSuggestForInput(inp);
    }
  });
  document.addEventListener("compositionstart", (ev) => {
    const inp = ev.target?.closest?.("[data-inline-input]");
    if (!inp) return;
    bindCompositionGuard(inp);
    noteIMECompositionStart(inp);
  });
  document.addEventListener("compositionupdate", (ev) => {
    const inp = ev.target?.closest?.("[data-inline-input]");
    if (!inp) return;
    bindCompositionGuard(inp);
    noteIMECompositionUpdate(inp);
  });
  document.addEventListener("compositionend", (ev) => {
    const inp = ev.target?.closest?.("[data-inline-input]");
    if (!inp) return;
    noteIMECompositionEnd(inp, ev);
    syncInlineInputState(inp);
    if (typeof syncRefSuggestForInput === "function") {
      syncRefSuggestForInput(inp, { force: true });
    }
  });
  document.addEventListener("focusin", (ev) => {
    const t = ev.target;
    if (isInlineInputEl(t)) {
      trackIME(t);
      bindCompositionGuard(t);
      const box = t.closest?.("[data-inline-box]");
      if (box && !box._riLastH && typeof t.offsetHeight === "number" && t.offsetHeight > 0) box._riLastH = t.offsetHeight;
      lastInlineFocusMeta = { id: t.dataset.inlineInput, at: performance.now() };
      clearCollieInlineFocusHold();
    } else if (lastInlineFocusMeta && !isVoidInlineFocus(t, viewScroller("collie"))) {
      lastInlineFocusMeta = null;
    }
    if (!findVisibleMainInlineBox(t)) clearCollieInlineFocusHold();
    syncCollieInlineFocus({ targetEl: t });
  }, true);
  document.addEventListener("focusout", (ev) => {
    if (_inRenderSuper) return;
    const t = ev.target;
    if (!t?.closest?.("form.reply-inline[data-inline-box]") && !$("#v-collie")?.classList?.contains?.("is-inline-focus")) return;
    const next = ev.relatedTarget || null;
    if (next?.closest?.("#cite-suggest")) return;
    if (findVisibleMainInlineBox(next)) {
      syncCollieInlineFocus({ targetEl: next });
      return;
    }
    if (isCollieInlineFocusHeld()) return;
    syncCollieInlineFocus({ targetEl: next, ignoreHold: true });
  }, true);
  document.addEventListener("pointerdown", (ev) => {
    const inlineBox = findVisibleMainInlineBox(ev.target);
    const hitCiteSuggest = !!ev.target?.closest?.("#cite-suggest");
    const hitDeferredJump = !!ev.target?.closest?.("#super-jump.has-lock-new");
    if (inlineBox || hitCiteSuggest || hitDeferredJump) {
      if ($("#v-collie")?.classList?.contains?.("is-inline-focus") || isMainInlineFocused()) {
        collieInlinePointerDown = true;
        holdCollieInlineFocus(INLINE_POINTER_HOLD_MAX_MS);
      }
    } else {
      clearCollieInlineFocusHold();
    }
    if (lastInlineFocusMeta && !ev.target?.closest?.("[data-inline-box], [data-toggle-inline]")) lastInlineFocusMeta = null;
  }, { capture: true, passive: true });
  document.addEventListener("pointerup", () => {
    if (collieInlinePointerDown) {
      collieInlinePointerDown = false;
      holdCollieInlineFocus(INLINE_FOCUS_HOLD_MS);
    }
  }, { capture: true, passive: true });
  document.addEventListener("pointercancel", () => {
    if (collieInlinePointerDown || collieInlineFocusHoldUntil) {
      clearCollieInlineFocusHold();
      syncCollieInlineFocus();
    }
  }, { capture: true, passive: true });
  document.addEventListener("mousedown", (ev) => {
    if (ev.target?.closest?.("#cite-suggest")) return;
    const box = ev.target?.closest?.("form.reply-inline[data-inline-box]");
    if (!box) {
      clearCollieInlineFocusHold();
      if (lastInlineFocusMeta && !ev.target?.closest?.("[data-toggle-inline]")) lastInlineFocusMeta = null;
      return;
    }
    const inlineBtn = ev.target.closest?.("button[data-inline-send], button[data-inline-attach], button[data-inline-quote-clear], button[data-inline-file-rm], button[data-inline-file-retry], [data-inline-file-preview]");
    if (inlineBtn) {
      if (findVisibleMainInlineBox(box) && ($("#v-collie")?.classList?.contains?.("is-inline-focus") || isMainInlineFocused())) {
        holdCollieInlineFocus();
      }
      // Keep inline textarea focus intact across mousedown -> click so inline buttons never blur/shift before click fires.
      ev.preventDefault();
      return;
    }
    if (ev.target.closest?.("textarea, button")) return;
    const inp = box.querySelector?.("[data-inline-input]");
    if (!inp) return;
    ev.preventDefault();
    if (document.activeElement !== inp) focusInlineDecisionInput(inp.dataset.inlineInput);
  });
  document.addEventListener("keydown", (ev) => {
    const inp = ev.target?.closest?.("[data-inline-input]");
    if (!inp) return;
    const id = inp.dataset.inlineInput;
    const ime = trackIME(inp);
    if (typeof handleSuperCiteSuggestKeydown === "function" && handleSuperCiteSuggestKeydown(ev, ime, inp)) return;
    if (ev.key === "Enter" && !ev.shiftKey) {
      if (isIMEComposing(ev, ime)) return;
      if (isPostCompositionSafariEnter(ev, ime)) {
        ev.preventDefault();
        return;
      }
      const mod = ev.metaKey || ev.ctrlKey;
      if (prefs.sendKey() === "mod" ? mod : !mod) {
        ev.preventDefault();
        if (ev.repeat) return;
        if (String(inp.value || "").trim() || getInlineFiles(id).length) {
          const form = inp.closest?.("form.reply-inline");
          if (form?.requestSubmit) form.requestSubmit();
          else submitInlineDecision(id, inp.value, { isComment: !!form?.classList?.contains?.("is-comment") });
        }
      }
    } else if (ev.key === "Escape" && !isIMEComposing(ev, ime)) {
      ev.preventDefault();
      closeInlineDecision(id, { restoreFocus: true });
    }
  });
  // Clicking outside an open inline comment or decision-card inline box collapses
  // it cleanly and unlocks auto-scroll (drafts & files remain persisted with the draft dot).
  document.addEventListener("click", (ev) => {
    if (!openInlineDecisionId || ev.defaultPrevented) return;
    if (window.getSelection?.()?.toString?.().trim()) return;
    const t = ev.target;
    if (t?.tagName === "INPUT" && t.type === "file") return;
    if (t?.closest?.("form.reply-inline[data-inline-box], #cite-suggest, [data-toggle-inline], .reply-opt, .re-btn[data-re], .sel-quote-pop, .sel-quote-bar, #super-jump.has-lock-new")) return;
    const escId = typeof CSS !== "undefined" && typeof CSS.escape === "function" ? CSS.escape(openInlineDecisionId) : openInlineDecisionId;
    const sel = `form.reply-inline[data-inline-box="${escId}"]`;
    const boxes = [...($("#super-thread")?.querySelectorAll?.(sel) || [])];
    const openBox = boxes.find((b) => b && !b.hidden);
    if (!openBox) return;
    const inp = openBox.querySelector?.("[data-inline-input]");
    if (inp && String(inp.value || "").trim()) setInlineDraft(openInlineDecisionId, inp.value);
    closeInlineDecision(openInlineDecisionId, { restoreFocus: false });
  });

  const sg = { a: null, items: [], sup: new Set(), pend: "", autoRe: "", last: null, list: [], known: null, th: null, onb: false, dom: 0, desc: "", visDirty: true, io: null, ioTarget: null, ioActive: false };
  const SG_POPS = ["#quota-popover", "#tsb-more-menu", "#tc-ctx-menu", "#msg-more-menu", "#hub-switch-pop", "#side-plugins-pop"];

  function syncSuggestVisObserver(target) {
    if (sg.ioTarget === target) return;
    if (sg.io && sg.ioTarget) { try { sg.io.unobserve(sg.ioTarget); } catch {} }
    sg.ioTarget = target || null;
    if (!target || typeof IntersectionObserver !== "function") return;
    const sc = $("#super-thread")?.parentElement;
    if (!sc) return;
    if (!sg.io) {
      try {
        sg.io = new IntersectionObserver((entries) => {
          sg.ioActive = true;
          let flipped = false;
          for (const e of entries) {
            const next = !!e.isIntersecting;
            if (e.target._sgVis !== next) { e.target._sgVis = next; flipped = true; }
          }
          if (flipped && sg.dom) bumpSgVis(true);
        }, { root: sc, rootMargin: "-4px 0px -4px 0px", threshold: 0 });
      } catch {
        sg.io = null;
        return;
      }
    }
    try { sg.io.observe(target); } catch {}
  }

  // Structured backend metadata (Entry.Channel / Via / SourceLabel / SourceURL / SourceHandoff / structured external Quote)
  // is the single source of truth for distinguishing external/relayed user entries from direct Web UI messages.
  function isExternalUserEntry(u) {
    if (!u || u.role !== "user") return false;
    const ch = String(u.channel || "").trim().toLowerCase();
    if (ch && ch !== "web" && ch !== "collie" && ch !== "local") return true;
    if (typeof cleanSourceBadgeLabel === "function" && cleanSourceBadgeLabel(u.source_label)) return true;
    if (String(u.via || u.source_url || "").trim() || u.source_handoff) return true;
    if (typeof isStructuredExternalQuote === "function" && isStructuredExternalQuote(u.re)) return true;
    return false;
  }

  function isSuggestResolvedByUser(e, eTalkIdx, kIdx, eNum, tRoot, tTop, talk, known, ti, topOf) {
    for (let k = 0; k < known.length; k++) {
      const u = known[k];
      if (u.role !== "user" || (kIdx >= 0 && k <= kIdx) || isExternalUserEntry(u)) continue;
      const uNum = entryIdNum(u.id);
      if (eNum > 0 && uNum > 0 && uNum < eNum) continue;
      if (u.re?.entry && (u.re.entry === e.id || userReplyResolvesEntry(u, e, known, ti.byId))) return true;
      const uRoot = ti.allMsgToRoot?.get(entryKey(u)) || "", uTop = topOf(u);
      if ((uRoot && tRoot && uRoot === tRoot && !topicsConflict(tTop, uTop)) || (tTop && uTop === tTop)) return true;
      if (!u.in_place && !u.re?.entry && !uTop && !tTop) {
        if (activeThreadRoot && !talk.some((x) => x === u || (u.id && x.id === u.id))) continue;
        return true;
      }
    }
    return false;
  }

  function isTodayViewShowing() {
    const vCol = $("#v-collie");
    const box = $("#super-thread");
    const sc = box?.parentElement;
    return !!((typeof todayViewActive !== "undefined" && todayViewActive)
      || vCol?.classList?.contains?.("is-today-view")
      || box?.inert
      || sc?.inert
      || sc?.closest?.("[inert]"));
  }

  function hasSuggestBlock() {
    return !!(isLoginVisible() || isMainOverlayBlocked() || superSearchOpen || ($("#super-search") && !$("#super-search").hidden)
      || pickOpen || dirCtx || collieMenuOpen || chpOpen || openInlineDecisionId || drawerShell()?.sidebarOverlayOpen
      || $("#lightbox")?.open || document.querySelector?.("dialog[open]")
      || SG_POPS.some((s) => { const el = $(s); return el && !el.hidden && (isPopoverOpen(el) || el.classList?.contains?.("is-open")); }));
  }

  function isSuggestVisible(it) {
    if (isTodayViewShowing()) return false;
    const el = it?.el || it?.msg, sc = $("#super-thread")?.parentElement;
    if (!el || !sc) return true;
    if (el.isConnected === false || el.closest?.(".is-layout-parked")) return false;
    if (sg.ioActive && typeof el._sgVis === "boolean") return el._sgVis;
    if (!sg.visDirty && typeof it._vis === "boolean") return it._vis;
    if (typeof el.getBoundingClientRect !== "function" || typeof sc.getBoundingClientRect !== "function") return true;
    const sr = sc.getBoundingClientRect(), br = el.getBoundingClientRect();
    const vis = !sr || !br || sr.bottom <= sr.top || br.bottom <= br.top || (br.bottom > sr.top + 4 && br.top < sr.bottom - 4);
    it._vis = vis;
    sg.visDirty = false;
    return vis;
  }

  function resolveTabSuggest() {
    const it = sg.items[sg.items.length - 1] || null, inp = $("#super-input");
    return it && view === "collie" && !isTodayViewShowing() && !cachePreAuth && !sg.onb && inp && !inp.disabled && inp.dataset?.onbGated !== "1" && inp.value === "" && !superComposing && !$("#super-composer")?._files?.length && !replyTo && $("#cite-suggest")?.hidden !== false && !$("#pending-wrap")?.classList?.contains?.("open") && !hasSuggestBlock() && isSuggestVisible(it) ? it : null;
  }

  function paintSgBtn(b, it, isTab, pk, lang) {
    const key = `${it.text}\0${+it.isLatest}\0${+isTab}\0${lang}`;
    if (b._sgK !== key) {
      b.className = `msg-suggest${it.isLatest ? " is-latest" : ""}${isTab ? " is-tab" : ""}${pk ? " is-picked" : ""}`;
      b.dataset.msgSuggest = it.entryId;
      b.title = it.text;
      b.setAttribute("aria-label", `${tx("collie.suggestFillAria", "填入建议")}：${it.text}`);
      b.innerHTML = `<svg class="ms-arrow" viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 3.5v4.5a2 2 0 0 0 2 2h6.5M9.5 7.5L12 10l-2.5 2.5"/></svg><span class="ms-text">${esc(it.text)}</span>${isTab ? '<kbd class="ms-kbd" aria-hidden="true">Tab</kbd>' : ""}`;
      b._sgK = key;
    } else b.classList.toggle("is-picked", pk);
  }

  function syncComposerSuggest(ctx = null) {
    const inp = $("#super-input"), box = $("#super-thread");
    let changed = false;
    if (ctx?.ui) {
      sg.a = resolveTabSuggest();
      const tabId = sg.a?.entryId || "";
      if (sg.dom) {
        const lang = curLang();
        for (const it of sg.items) if (it.el) paintSgBtn(it.el, it, it.entryId === tabId, sg.pend === it.entryId, lang);
      }
    } else {
      if (ctx) {
        if (ctx.entries) sg.list = ctx.entries;
        if (ctx.knownEntries) sg.known = ctx.knownEntries;
        if ("activeTopicTh" in ctx) sg.th = ctx.activeTopicTh;
        if (typeof ctx.onbActiveNow === "boolean") sg.onb = ctx.onbActiveNow;
      }
      if (ctx?.clear) {
        if (sg.dom && box) for (const r of [...(box.querySelectorAll?.(".msg-suggest-row") || [])]) r.remove();
        syncSuggestVisObserver(null);
        const autoRe = sg.autoRe;
        sg.a = null; sg.items = []; sg.autoRe = ""; sg.last = null; sg.dom = 0; sg.desc = ""; sg.visDirty = true; inp?.removeAttribute?.("aria-description");
        if (autoRe && replyTo?.entry === autoRe) setReply(null);
        return false;
      }
      const inToday = isTodayViewShowing();
      const viewKey = `${view}:${inToday ? "today" : (activeThreadRoot || "")}`;
      if (sg.last && sg.last.viewKey !== viewKey) sg.last = null;
      const out = [];
      if (view === "collie" && !inToday && !cachePreAuth && !sg.onb && !anchorWin && !sg.th?.hasNewer) {
        const alive = (e) => e && (e.id || e._localId) && !(e.id && isPendingChatDelete(e.id));
        const talk = sg.list.filter((e) => alive(e) && (e.role === "collie" || e.role === "user") && !isHiddenSuperEntry(e));
        if (talk.length) {
          const srcK = sg.known?.length ? sg.known : allKnownEntries(), known = (srcK?.length ? srcK : talk).filter(alive);
          for (const e of pendingSays) if (alive(e) && !known.includes(e)) known.push(e);
          const ti = computeReplyThreads(known), rootOf = (id) => ti.allMsgToRoot?.get(id) || id, topOf = (e) => effectiveEntryTopic(e, known);
          const pend = typeof activePending === "function" ? activePending().filter((p) => p && pendingKindOf(p) !== "ask") : [];
          const topicPend = activeThreadRoot && pend.length && filterTopicPending(pend, known, ti).length > 0;
          const seenT = new Set(), tail = talk[talk.length - 1];
          const isBlocked = (e, tRoot, tTop) => !activeThreadRoot && pend.some((p) => p.id === e.id || rootOf(p.id) === tRoot || (tTop && normalizeTopicKey(p.topic || ti.byId?.get(p.id)?.topic || ti.allThreads?.get(rootOf(p.id))?.topicKey || "") === tTop));
          const evalEntry = (e, i) => {
            if (!e || e.role !== "collie" || !e.id) return null;
            const tTop = topOf(e);
            if (tTop && seenT.has(tTop)) return null;
            const isCard = !!(e.check || entryConfirmOptions(e).length);
            if (isCard && pend.some((p) => p.id === e.id)) {
              if (tTop) seenT.add(tTop);
              return null;
            }
            const text = !topicPend && !isCard ? String(e.suggest || "").replace(/[\0-\x1f\x7f\s]+/g, " ").trim() : "";
            if (!text || sg.sup.has(e.id)) return null;
            const tRoot = rootOf(e.id);
            if (isBlocked(e, tRoot, tTop)) return null;
            const kIdx = known.findIndex((x) => x === e || x.id === e.id), eNum = entryIdNum(e.id);
            if (isSuggestResolvedByUser(e, i, kIdx, eNum, tRoot, tTop, talk, known, ti, topOf)) return null;
            if (tTop) seenT.add(tTop);
            return { entryId: e.id, entry: e, text, isLatest: false, isTail: e.id === tail.id };
          };
          for (let i = talk.length - 1, lo = Math.max(0, talk.length - 12); i >= lo; i--) {
            const item = evalEntry(talk[i], i);
            if (item) {
              out.push(item);
              if (activeThreadRoot) break;
            }
          }
          // Keep the last valid suggest in the same view across >12 intervening
          // external forwards or background reports (without a newer suggest).
          if (!out.length && sg.last && sg.last.viewKey === viewKey && !sg.sup.has(sg.last.entryId)) {
            const li = talk.findIndex((e) => e.id === sg.last.entryId);
            if (li >= 0) {
              const kept = evalEntry(talk[li], li);
              if (kept) out.push(kept);
            }
          }
          out.reverse();
        }
      }
      const mounted = [];
      if (box) {
        for (const it of out) {
          const msg = box.querySelector?.(`.msg.assistant[data-id="${CSS.escape(it.entryId)}"]`);
          if (msg) { it.msg = msg; mounted.push([it, msg]); }
        }
      } else for (const it of out) mounted.push([it, null]);
      sg.items = mounted.map(([it]) => it);
      if (sg.items.length) {
        const lastIt = sg.items[sg.items.length - 1];
        lastIt.isLatest = true;
        sg.last = { entryId: lastIt.entryId, text: lastIt.text, viewKey };
      } else {
        sg.last = null;
      }
      if (sg.pend && !sg.items.some((x) => x.entryId === sg.pend)) sg.pend = "";
      let dom = 0;
      if (box) {
        const want = new Map(sg.items.map((it) => [it.entryId, it]));
        if (sg.dom || sg.items.length) {
          for (const r of [...(box.querySelectorAll?.(".msg-suggest-row") || [])]) {
            if (!want.has(r.firstElementChild?.dataset?.msgSuggest)) { r.remove(); changed = true; }
          }
        }
        for (const [it, msg] of mounted) {
          dom++;
          let row = msg.querySelector?.(":scope > .msg-suggest-row"), b = row?.parentNode === msg ? row.firstElementChild : null;
          if (!b) {
            row = document.createElement("div"); row.className = "msg-suggest-row";
            b = document.createElement("button"); b.type = "button"; b.className = "msg-suggest";
            row.appendChild(b);
            const foot = msg.querySelector?.(":scope > .msg-acts");
            foot?.parentNode === msg ? msg.insertBefore(row, foot) : msg.appendChild(row);
            changed = true;
          }
          it.el = b;
        }
      }
      sg.dom = dom;
      sg.visDirty = true;
      const tailSg = sg.items[sg.items.length - 1] || null;
      syncSuggestVisObserver(tailSg ? (tailSg.el || tailSg.msg || null) : null);
      sg.a = resolveTabSuggest();
      const tabId = sg.a?.entryId || "";
      if (dom) {
        const lang = curLang();
        for (const [it] of mounted) paintSgBtn(it.el, it, it.entryId === tabId, sg.pend === it.entryId, lang);
      }
    }
    const desc = sg.a ? `${tx("collie.suggestHintSr", "按 Tab 填入建议：")}${sg.a.text}` : "";
    if (desc !== sg.desc) { sg.desc = desc; desc ? inp?.setAttribute?.("aria-description", desc) : inp?.removeAttribute?.("aria-description"); }
    return changed;
  }

  function acceptComposerSuggest(entryId = "") {
    const it = entryId ? sg.items.find((x) => x.entryId === entryId) : resolveTabSuggest(), inp = $("#super-input");
    if (!it || !inp || inp.disabled || inp.dataset?.onbGated === "1") return false;
    sg.pend = it.entryId;
    if (!it.isTail && it.entry) {
      setReply(findChatEntryById(it.entryId) || it.entry, { mode: "quote", focus: false, _fromSuggest: true });
      sg.autoRe = it.entryId;
    } else if (it.isTail && replyTo) {
      setReply(null);
    }
    inp.value = it.text;
    grow(inp);
    setMainComposerDraft(it.text, { immediate: true });
    $("#super-composer")?._syncComposerUI?.();
    syncComposerSuggest({ ui: 1 });
    inp.focus?.({ preventScroll: true });
    try { inp.setSelectionRange?.(inp.value.length, inp.value.length); } catch {}
    return true;
  }

  function handleSuperSuggestKeydown(e, ime) {
    const a = resolveTabSuggest(), inp = $("#super-input");
    if (!a || !inp || inp.value !== "" || isIMEComposing(e, ime) || e.metaKey || e.ctrlKey || e.altKey) return false;
    if (e.key === "Tab" && !e.shiftKey) { e.preventDefault(); return acceptComposerSuggest(a.entryId); }
    if (e.key === "Escape") { e.preventDefault(); sg.sup.add(a.entryId); syncComposerSuggest(); return true; }
    return false;
  }

  function canGlobalSuggestTab(t, inp, allowPill = true) {
    if (!t || t === document || t === document.body || t === document.documentElement || t === $("#app") || t === $("#v-collie")) return true;
    if (t === inp || /^(INPUT|TEXTAREA|SELECT)$/i.test(t.tagName || "") || t.isContentEditable) return false;
    if (t.closest?.("input,textarea,select,dialog,[role=dialog],[role=menu],[role=listbox],#super-composer,#worker-drawer,#file-view,#notes-pane,#side-full,#pending-wrap,#super-search,#collie-head-pop,#quota-popover,#collie-menu")) return false;
    const sc = $("#super-thread")?.parentElement;
    if (t === sc || sc?.contains?.(t) || t.closest?.("#super-thread,#topic-crumb")) {
      const inter = t.closest?.("a[href],button,summary,[tabindex]");
      return !inter || !!inter.matches?.(allowPill ? ".msg-suggest,.tc-pin-item,.tc-main-item,.re.is-topic-bar,#super-thread,.viewer" : "#super-thread,.viewer");
    }
    return false;
  }

  document.addEventListener("keydown", (e) => {
    if (e.defaultPrevented || e.key !== "Tab" || e.shiftKey || e.metaKey || e.ctrlKey || e.altKey) return;
    const inp = $("#super-input"), t = e.target && e.target !== document ? e.target : document.activeElement;
    if (isIMEComposing(e, trackIME(inp))) return;
    const a = resolveTabSuggest();
    if (a && canGlobalSuggestTab(t, inp, true)) { e.preventDefault(); acceptComposerSuggest(a.entryId); return; }
    if (!a && view === "collie" && !isTodayViewShowing() && !cachePreAuth && !sg.onb && inp && !inp.disabled && inp.dataset?.onbGated !== "1" && !hasSuggestBlock() && canGlobalSuggestTab(t, inp, false)) {
      e.preventDefault();
      inp.focus?.({ preventScroll: true });
    }
  });

  let sgVisRAF = 0;
  function bumpSgVis(fromIO = false) {
    if (!fromIO) {
      if (sg.ioActive) return;
      sg.visDirty = true;
    }
    if (!sg.dom || sgVisRAF) return;
    let ran = 0;
    const id = requestAnimationFrame(() => { ran = 1; sgVisRAF = 0; if (sg.dom) syncComposerSuggest({ ui: 1 }); });
    if (!ran) sgVisRAF = id;
  }
  $("#super-thread")?.parentElement?.addEventListener?.("scroll", () => bumpSgVis(false), { passive: true });
  window.addEventListener?.("resize", () => bumpSgVis(false), { passive: true });

  $("#super-input")?.addEventListener("compositionstart", () => syncComposerSuggest({ ui: 1 }));
  $("#super-input")?.addEventListener("compositionend", () => syncComposerSuggest({ ui: 1 }));
  $("#super-input")?.addEventListener("blur", () => { if (sg.dom && !sg.a) syncComposerSuggest({ ui: 1 }); });

  bindComposer($("#super-composer"), $("#super-input"), async (text, ctx) => {
    const re = ctx?.re || null;
    const explicitRe = ctx?.explicitRe || null;
    const effTopic = ctx?.topic || re?.topic || "";
    const isInPlace = !!(explicitRe?.entry && !ctx?.nearBot);
    const isSupplement = !!(explicitRe?.mode === "supplement" && explicitRe?.entry);
    const targetEntry = isSupplement ? findChatEntryById(explicitRe.entry) : null;
    const canSettleOpt = !targetEntry?.pick || targetEntry.pick.state === "receded";
    const marksDecision = !!(isSupplement && targetEntry && targetEntry.role === "collie" && Array.isArray(targetEntry.options) && targetEntry.options.length && canSettleOpt && !pickedReplyOpts.has(targetEntry.id));
    if (marksDecision) {
      pickedReplyOpts.set(targetEntry.id, { state: "custom", text: String(text || "").trim(), at: new Date().toISOString(), sending: true, inPlace: isInPlace });
    }
    try {
      await sendSuper(text, re, !!explicitRe, undefined, {
        inPlace: isInPlace,
        resolveOpt: isSupplement,
        scrollBottom: !isInPlace,
        commitRead: !isInPlace && !activeThreadRoot,
        ...(effTopic ? { topic: effTopic } : {}),
        ...(ctx?.topicReplyTo ? { replyTo: ctx.topicReplyTo } : {}),
        ...(ctx?.sgAutoRe ? { autoReFromSuggest: ctx.sgAutoRe } : {}),
        restore: isInPlace ? ctx?.restore : null,
        onRollback: () => {
          if (marksDecision) pickedReplyOpts.delete(targetEntry.id);
          if (explicitRe?.mode === "supplement" && explicitRe.entry) setInlineDraft(explicitRe.entry, text);
        },
      });
      if (marksDecision) {
        const picked = pickedReplyOpts.get(targetEntry.id);
        if (picked) {
          picked.sending = false;
        }
      }
    } catch (err) {
      if (marksDecision) pickedReplyOpts.delete(targetEntry.id);
      throw err;
    }
  }, () => targetNow().machine, {
    fallbackToHubOnOffline: true,
    routerTyping: true,
    keepFocusOnSend: true,
    onDraftChange: (val, ctx) => {
      if (replyTo?.mode === "supplement" && replyTo.entry) setInlineDraft(replyTo.entry, val);
      else setMainComposerDraft(val);
      if (!ctx) {
        if (!String(val || "").trim()) {
          sg.pend = "";
          if (sg.autoRe && replyTo?.entry === sg.autoRe) {
            sg.autoRe = "";
            setReply(null);
            return;
          }
        }
        syncComposerSuggest({ ui: 1 });
      }
    },
    onFilesChange: () => syncComposerSuggest({ ui: 1 }),
    beforeSend: () => {
      if (typeof closeSuperCiteSuggest === "function") closeSuperCiteSuggest();
      if (typeof flushMainComposerDraft === "function") flushMainComposerDraft();
      const sgId = sg.pend, sgAutoRe = sg.autoRe, sgLast = sg.last;
      sg.pend = "";
      sg.autoRe = "";
      if (sgId) { sg.sup.add(sgId); if (sg.last?.entryId === sgId) sg.last = null; }
      const explicitRe = replyTo;
      const sc = view === "collie" ? viewScroller("collie") : null;
      const topicCtx = (activeThreadRoot && typeof getActiveTopicSendContext === "function")
        ? getActiveTopicSendContext()
        : null;
      const activeTopic = cleanTopicText(topicCtx?.topic || "");
      const topic = activeTopic || cleanTopicText(explicitRe?.topic || "");
      const re = explicitRe
        ? (activeTopic && explicitRe.topic !== activeTopic ? { ...explicitRe, topic: activeTopic } : explicitRe)
        : (!activeTopic ? (topicCtx?.re || null) : null);
      const topicReplyTo = !explicitRe && !activeTopic ? (topicCtx?.replyTo || "") : "";
      const fromToday = typeof todayViewActive !== "undefined" && !!todayViewActive;
      const nearBot = fromToday || !explicitRe?.entry || (!anchorWin && isCollieNearBottom(sc));
      let keepSnap = null;
      if (explicitRe?.entry) {
        clearInlineDraft(explicitRe.entry);
        if (!nearBot && sc) {
          keepSnap = ScrollController.captureInPlaceSnap(sc, explicitRe.entry);
        }
      }
      setReply(null);
      syncComposerSuggest();
      return { re, explicitRe, topic, topicReplyTo, nearBot, restore: keepSnap, sgId, sgAutoRe, sgLast };
    },
    onError: (ctx) => {
      if (ctx?.sgId) { sg.sup.delete(ctx.sgId); sg.pend = ctx.sgId; }
      if (ctx?.sgLast && !sg.last) sg.last = ctx.sgLast;
      const re = ctx?.explicitRe;
      if (re && !replyTo) {
        const entry = findChatEntryById(re.entry);
        const isAutoRe = !!(entry && ctx?.sgAutoRe && ctx.sgAutoRe === re.entry);
        if (entry) {
          setReply(entry, {
            focus: false,
            mode: re.mode,
            ...(re.excerpt ? { excerptText: re.text } : {}),
            ...(re.topic ? { topic: re.topic } : {}),
            ...(isAutoRe ? { _fromSuggest: true } : {}),
          });
          if (isAutoRe) sg.autoRe = ctx.sgAutoRe;
        }
      } else if (re && replyTo?.entry === re.entry && ctx?.sgAutoRe && ctx.sgAutoRe === re.entry && findChatEntryById(re.entry)) {
        sg.autoRe = ctx.sgAutoRe;
      }
      syncComposerSuggest();
    },
  });

