  // ───────────────────────────── Collie-dispatched worker live task drawer (3rd mode of unified right drawer)
  const wdScrim = $("#worker-scrim");
  const wdTitleWrapEl = $("#wd-title-wrap");
  const wdSwitchPillEl = $("#wd-switch-pill");
  const wdTitleEl = $("#wd-title");
  const wdKindEl = $("#wd-kind");
  const wdMetaKindEl = $("#wd-meta-kind");
  const wdRoleEl = $("#wd-role");
  const wdStatusEl = $("#wd-status");
  const wdErrBanner = $("#wd-err-banner");
  const wdCwdEl = $("#wd-cwd");
  const wdPopoutBtn = $("#wd-popout");
  const wdWidenBtn = $("#wd-widen");
  const wdCloseBtn = $("#wd-close");
  const wdTopicBtn = $("#wd-topic-btn");
  const wdTopicLabel = $("#wd-topic-label");
  const wdTopicCount = $("#wd-topic-count");
  const wdTopicMenu = $("#wd-topic-menu");
  const wdTopicList = $("#wd-topic-list");
  const wdMoreBtn = $("#wd-more-btn");
  const wdMoreMenu = $("#wd-more-menu");
  const wdMpInfo = $("#wd-mp-info");
  const wdMpCwd = $("#wd-mp-cwd");
  const wdMpCwdText = $("#wd-mp-cwd-text");
  const wdMpInfoSep = $("#wd-mp-info-sep");
  const wdMpScreen = $("#wd-mp-screen");
  const wdMpScreenLabel = $("#wd-mp-screen-label");
  const wdMpLog = $("#wd-mp-log");
  const wdMpLogLabel = $("#wd-mp-log-label");
  const wdMpWiden = $("#wd-mp-widen");
  const wdMpWidenLabel = $("#wd-mp-widen-label");
  const wdMpPopout = $("#wd-mp-popout");
  const wdMpPopoutLabel = $("#wd-mp-popout-label");
  const wdMpDangerSep = $("#wd-mp-danger-sep");
  const wdMpDangerGroup = $("#wd-mp-danger-group");
  const wdMpInterrupt = $("#wd-mp-interrupt");
  const wdMpInterruptLabel = $("#wd-mp-interrupt-label");
  const wdMpStop = $("#wd-mp-stop");
  const wdMpStopLabel = $("#wd-mp-stop-label");
  const wdGripEl = $("#wd-grip");
  const wdSummaryEl = $("#wd-summary");
  const wdSummaryTextEl = $("#wd-summary-text");
  const wdBarEl = $("#wd-bar");
  const wdModeSegEl = $("#wd-mode-seg");
  const wdThreadBtn = $("#wd-thread-btn");
  const wdInterruptBtn = $("#wd-interrupt");
  const wdStopBtn = $("#wd-stop-session");
  const wdViewerEl = $("#wd-viewer");
  const wdLiveEl = $("#wd-live");
  const wdScreenEl = $("#wd-screen");
  const wdLogEl = $("#wd-log");
  const wdJumpBtn = $("#wd-jump");
  const wdGoneEl = $("#wd-gone");
  const wdKeysEl = $("#wd-keys");
  const wdKbdToggleBtn = $("#wd-kbd-toggle");
  const wdDockWrapEl = $("#wd-dock-wrap");
  const wdTodoSheetEl = $("#wd-todo-sheet");
  const wdTodoListEl = $("#wd-todo-list");
  const wdTodoTriggerEl = $("#wd-todo-trigger");
  const wdTodoCountEl = $("#wd-todo-count");
  const wdTodoCurEl = $("#wd-todo-cur");
  const wdTodoRingArcEl = $("#wd-todo-ring-arc");
  const wdPeekFootEl = $("#wd-peek-foot");
  const wdPeekNoteEl = $("#wd-peek-note");
  const wdInterjectBtn = $("#wd-interject-btn");
  const wdComposerEl = $("#wd-composer");
  const wdInputEl = $("#wd-input");
  const wdSendBtn = $("#wd-send");
  const wdHintEl = $("#wd-hint");
  const wdCollapseBtn = $("#wd-composer-collapse");
  const WD_TODO_RING_CIRC = 2 * Math.PI * 6.8;
  let wdTodosState = null;
  let wdTodoListSig = "";
  let wdWorkingNoteTail = "";
  let wdWorkingNoteActive = false;

  let wdPatchDrawRAF = 0;
  let wdPatchDrawPending = false;
  let wdPatchDrawMsgs = null;
  let wdPatchDrawFlush = null;
  let wdHideTimer = 0;
  let wdSkelTimer = 0;
  let wdSeq = 0;
  let wdPendingLive = null;
  let wdPrewarmTimer = 0;
  const wdLiveCache = new Map();
  const wdHistoryInflight = new Map();
  const wdHistoryEarlier = new Map();
  const wdHistoryFetchedAt = new Map();
  const wdWorkerDetailCache = new Map();
  const wdWorkerDetailInflight = new Map();
  const WD_SWITCH_SKEL_DELAY_MS = 200;
  function keepWdEarlier(cacheKey, earlier) {
    if (!cacheKey) return;
    const val = Number(earlier) || 0;
    wdHistoryEarlier.delete(cacheKey);
    if (val > 0) {
      wdHistoryEarlier.set(cacheKey, val);
      while (wdHistoryEarlier.size > 24) wdHistoryEarlier.delete(wdHistoryEarlier.keys().next().value);
    }
  }
  const WD_MOBILE_TAIL_GROUPS = 8;
  const WD_DESKTOP_TAIL_GROUPS = 2;
  function wdMobileTailGroups() {
    const vh = typeof innerHeight === "number" && innerHeight > 0 ? innerHeight : 0;
    if (vh <= 960) return WD_MOBILE_TAIL_GROUPS;
    return Math.min(32, Math.max(WD_MOBILE_TAIL_GROUPS, Math.ceil((vh / 700) * WD_MOBILE_TAIL_GROUPS)));
  }
  function wdDesktopTailGroups() {
    const vh = typeof innerHeight === "number" && innerHeight > 0 ? innerHeight : 0;
    if (vh <= 1080) return WD_DESKTOP_TAIL_GROUPS;
    return Math.min(6, Math.max(WD_DESKTOP_TAIL_GROUPS, Math.ceil((vh / 900) * 3)));
  }
  let wdShowRaw = false;
  let wdMoreClosedAt = 0;
  let wdTopicClosedAt = 0;
  let wdLinkedThreads = [];
  let wdLinkedTopicsSig = "";
  let wdTopicMode = "none"; // "none" | "direct" | "menu"
  let wdTopicDirectRoot = "";
  let wdModelKey = "";
  // Compact model & effort for the drawer header's second line (status · [icon] model · effort).
  let wdHeaderModel = "";
  let wdHeaderRawModel = "";
  let wdHeaderEffort = "";
  let wdHeaderModelInfo = null;
  function wdShortErrText(err) {
    const first = String(err || "").split(/\r?\n/)[0].replace(/\s+/g, " ").trim();
    if (!first) return "";
    if (/(?:server\s+error\s+mid-response|the\s+response\s+above\s+may\s+be\s+incomplete|upstream\s+stream\s+error|stream\s+error\b)/i.test(first)) {
      return tx("worker.shortErrStreamInterrupted", "上游流式中断");
    }
    return first.length > 28 ? first.slice(0, 28).trimEnd() + "…" : first;
  }
  let wdLastStatusCtx = null;
  let wdStatusTimeTick = 0;
  function stopWdStatusTimeTick() {
    if (wdStatusTimeTick) { clearInterval(wdStatusTimeTick); wdStatusTimeTick = 0; }
  }
  function syncWdStatusTimeTick(running) {
    if (!running || !__S.activeWorkerKey || !wdDrawer || wdDrawer.hidden) {
      stopWdStatusTimeTick();
      return;
    }
    if (!wdStatusTimeTick) {
      wdStatusTimeTick = setInterval(() => {
        if (!__S.activeWorkerKey || !wdDrawer || wdDrawer.hidden || !wdLastStatusCtx) {
          stopWdStatusTimeTick();
          return;
        }
        syncWdStatusLine(wdLastStatusCtx);
      }, 30000);
    }
  }
  let wdComposerCtrl = null;
  let wdSize = { cols: 0, rows: 0 };
  let wdPrevScreenLines = null;
  let wdPendingScreen = null;
  let wdScreenFresh = true;
  let wdScreenSeq = 0;
  let wdScreenWriting = false;
  let wdScreenQueuedFrame = null;
  let wdScreenScrollRAF = 0;
  let wdScreenBufLines = 0;
  let wdScreenSelecting = false;
  let wdScreenCursorOffBottom = false;

  const setWorkerW = (w) => {
    const px = Math.round(w);
    __S._lastWorkerW = px;
    if (wdDrawer) wdDrawer.style.setProperty("--drawer-w", px + "px");
    setAppDrawerW(px);
  };
  const workerMax = () => drawerDragMaxW();
  function syncWorkerWidenUI() {
    const desktop = isDesktopDrawerViewport();
    const on = !!(__S.activeWorkerKey && __S.drawerWide && desktop);
    const lbl = on ? tx("drawer.restoreWidth", "还原宽度") : tx("drawer.widen", "拓宽抽屉");
    if (wdWidenBtn) {
      wdWidenBtn.setAttribute("aria-pressed", on ? "true" : "false");
      wdWidenBtn.title = lbl;
      wdWidenBtn.setAttribute("aria-label", lbl);
    }
    if (wdMpWiden) {
      wdMpWiden.hidden = !desktop;
      wdMpWiden.setAttribute("aria-pressed", on ? "true" : "false");
    }
    if (wdMpWidenLabel) setText(wdMpWidenLabel, lbl);
    syncAppDrawerClasses();
  }
  function applyWorkerWidth(overrideSideW) {
    if (!isDesktopDrawerViewport()) {
      if (wdDrawer?.style) wdDrawer.style.width = "";
      syncWorkerWidenUI();
      return;
    }
    setWorkerW(unifiedDrawerW(overrideSideW));
    syncWorkerWidenUI();
  }
  function formatLocalizedStepText(raw) {
    const s = String(raw || "").trim();
    if (!s) return "";
    return s.replace(/\b(\d+)\s*\/\s*(\d+)\s*steps?\b/gi, (_, d, tot) =>
      tx("worker.todoSteps", "{done}/{total} 步", { done: d, total: tot }),
    );
  }
  function parseWorkerTodoMsg(m) {
    if (!m || m.kind !== "tool") return null;
    const nm = String(m.name || "").trim().toLowerCase();
    if (nm !== "update_steps" && nm !== "todowrite" && nm !== "todo_write" && nm !== "update_plan") return null;
    const items = [];
    const detail = String(m.detail || "").trim();
    if (detail) {
      for (const rawLine of detail.split("\n")) {
        const ln = rawLine.trim();
        const mm = ln.match(/^\[(x|>| |-|!)\]\s+(.+)$/i);
        if (!mm) continue;
        const mark = mm[1].toLowerCase();
        const status = mark === "x" ? "done"
          : mark === ">" ? "active"
          : mark === "-" ? "skipped"
          : mark === "!" ? "failed"
          : "pending";
        items.push({ title: mm[2].trim(), status });
      }
    }
    if (!items.length) {
      const rawJson = String(m.detail || m.input || "").trim();
      if (rawJson.startsWith("{") || rawJson.startsWith("[")) {
        try {
          const parsed = JSON.parse(rawJson);
          const arr = Array.isArray(parsed) ? parsed : (parsed?.steps || parsed?.todos || parsed?.plan);
          if (Array.isArray(arr)) {
            for (const s of arr) {
              if (!s || typeof s !== "object") continue;
              const st = String(s.status || "").toLowerCase();
              const title = String(s.title || s.content || s.step || s.activeForm || "").trim();
              if (!title) continue;
              const status = (st === "done" || st === "completed") ? "done"
                : (st === "in_progress" || st === "running" || st === "active") ? "active"
                : (st === "skipped" || st === "cancelled" || st === "canceled") ? "skipped"
                : (st === "failed" || st === "error") ? "failed"
                : "pending";
              items.push({ title, status });
            }
          }
        } catch {}
      }
    }
    if (!items.length) return null;
    const done = items.filter((it) => it.status === "done").length;
    const activeIdx = items.findIndex((it) => it.status === "active");
    const total = items.length;
    const displayStep = activeIdx >= 0 ? activeIdx + 1 : done;
    const activeTitle = activeIdx >= 0
      ? items[activeIdx].title
      : (done >= total ? tx("worker.todoAllDone", "全部步骤已完成") : (items[0]?.title || ""));
    return { items, done, total, displayStep, activeTitle };
  }
  function extractAgentStateTodo(agent) {
    const td = agent?.todo;
    const total = Number(td?.total) || 0;
    if (total <= 0) return null;
    const done = Math.max(0, Math.min(total, Number(td?.done) || 0));
    const rawStep = Number(td?.step) || 0;
    const displayStep = rawStep > 0 ? Math.min(total, rawStep) : done;
    const activeTitle = String(td?.current || "").trim()
      || (done >= total ? tx("worker.todoAllDone", "全部步骤已完成") : "");
    return { items: [], done, total, displayStep, activeTitle };
  }
  function extractWorkerTodos(msgs, fallbackPlan = null) {
    if (Array.isArray(msgs) && msgs.length) {
      for (let i = msgs.length - 1; i >= 0; i--) {
        const parsed = parseWorkerTodoMsg(msgs[i]);
        if (parsed) return parsed;
      }
    }
    return (fallbackPlan ? parseWorkerTodoMsg(fallbackPlan) : null)
      || extractAgentStateTodo(resolveWorkerContext?.()?.liveAgent || null);
  }
  function wdDrawerMachineLabel(mach, machines = __S.state.machines || []) {
    const ms = Array.isArray(machines) ? machines : [];
    if (ms.length <= 1) return "";
    const id = String(mach ?? "").trim();
    const matched = ms.find((m) => m && String(m.id || "") === id);
    if (matched) {
      return matched.hub
        ? String(matched.name || id).trim()
        : String(String(matched.alias || "").trim() || matched.name || id).trim();
    }
    return id ? String(machineName(id) || id).trim() : "";
  }
  function wdCompactCwdLabel(rawCwd, shortCwd, mach, machines) {
    const raw = String(rawCwd || "").trim().replace(/\\/g, "/").replace(/\/+$/, "");
    const shortS = String(shortCwd || "").trim().replace(/\\/g, "/").replace(/\/+$/, "");
    const machPrefix = (Array.isArray(machines) && machines.length > 1 && mach) ? machineName(mach) : "";
    const src = shortS || raw;
    let disp = "";
    if (!src) {
      disp = "";
    } else if (src === "~" || src === "/") {
      disp = src;
    } else if (src.startsWith("~/")) {
      const parts = src.slice(2).split("/").filter(Boolean);
      disp = parts.length > 2 ? `~/…/${parts.slice(-2).join("/")}` : `~/${parts.join("/")}`;
    } else if (src.startsWith("/")) {
      const parts = src.slice(1).split("/").filter(Boolean);
      disp = parts.length > 2 ? `/…/${parts.slice(-2).join("/")}` : `/${parts.join("/")}`;
    } else {
      const parts = src.split("/").filter(Boolean);
      disp = parts.length > 2 ? `…/${parts.slice(-2).join("/")}` : parts.join("/");
    }
    const label = machPrefix ? (disp ? `${machPrefix} · ${disp}` : machPrefix) : disp;
    const fullPath = raw || shortS;
    const fullTitle = machPrefix ? (fullPath ? `${machPrefix} · ${fullPath}` : machPrefix) : fullPath;
    return { label, fullTitle };
  }
  function setWdTodoOpen(open) {
    const want = !!(open && wdTodosState?.items?.length && !__S.wdComposerOpen);
    if (!want) wdTodoSheetEl?._cancelSheetDrag?.();
    wdDockWrapEl?.classList?.toggle?.("is-todo-open", want);
    wdTodoTriggerEl?.setAttribute?.("aria-expanded", want ? "true" : "false");
    wdTodoSheetEl?.setAttribute?.("aria-hidden", want ? "false" : "true");
    if (wdTodoSheetEl) wdTodoSheetEl.inert = !want;
  }
  function renderWdPeekNote() {
    if (!wdPeekNoteEl) return;
    const hasTodos = !!(wdTodosState?.items?.length || wdTodosState?.total > 0);
    if (!hasTodos) setWdTodoOpen(false);
    wdPeekNoteEl.hidden = hasTodos;
    if (wdTodoTriggerEl) wdTodoTriggerEl.hidden = !hasTodos;
    if (hasTodos) return;
    const { supW, liveAgent: ctxLiveAgent } = resolveWorkerContext();
    const paneMatch = __S.wdPaneId ? find(__S.wdPaneId) : null;
    const liveAgent = ctxLiveAgent || (paneMatch?.is_agent ? paneMatch : null);
    const effStatus = resolveEffectiveWorkerStatus(supW, paneMatch);
    const isEnded = !paneMatch || !!supW?.ended || effStatus === "gone" || effStatus === "stopped" || effStatus === "failed" || (!liveAgent && effStatus === "shell");
    const isQuotaErr = (effStatus === "error" || effStatus === "failed") && isQuotaWorkerState(paneMatch, supW);
    if (isEnded) {
      wdWorkingNoteActive = false;
      wdWorkingNoteTail = "";
      const endedMsg = isQuotaErr
        ? tx("worker.peekQuotaEnded", "额度已满 · 任务已暂停，可切换模型继续")
        : tx("worker.peekEnded", "任务已结束 · 只读记录");
      if (wdPeekNoteEl._mode !== "plain") {
        wdPeekNoteEl._mode = "plain";
        wdPeekNoteEl.textContent = endedMsg;
      } else {
        setText(wdPeekNoteEl, endedMsg);
      }
      return;
    }
    if (isQuotaErr) {
      wdWorkingNoteActive = false;
      const msg = tx("worker.peekQuota", "配额受限 · 等待主路由切换或稍后重试");
      if (wdPeekNoteEl._mode !== "plain") {
        wdPeekNoteEl._mode = "plain";
        wdPeekNoteEl.textContent = msg;
      } else {
        setText(wdPeekNoteEl, msg);
      }
      return;
    }
    const liveNotAsking = !!(__S.wdLastLive && __S.wdLastLive.status === "blocked" && (__S.wdLastLive.asking === false || __S.wdLastLive.ask_silenced === true));
    if (effStatus === "blocked" && isAgentPendingAskVisible(paneMatch) && !liveNotAsking) {
      wdWorkingNoteActive = false;
      const bKind = __S.wdLastLive?.blocked_kind || resolveBlockedDialogKind(paneMatch, supW, __S.wdLastLive?.approval);
      const msg = bKind === "quota"
        ? tx("worker.peekQuota", "配额受限 · 等待主路由切换或稍后重试")
        : bKind === "router"
          ? tx("worker.peekRouterBlocked", "待主路由处理 · 也可在上方直接操作")
          : tx("worker.peekBlocked", "等待你确认 · 请在上方审批");
      if (wdPeekNoteEl._mode !== "plain") {
        wdPeekNoteEl._mode = "plain";
        wdPeekNoteEl.textContent = msg;
      } else {
        setText(wdPeekNoteEl, msg);
      }
      return;
    }
    if (wdWorkingNoteActive && effStatus !== "working" && effStatus !== "starting" && __S.wdLastLive?.status !== "working") {
      wdWorkingNoteActive = false;
      wdWorkingNoteTail = "";
    }
    if (wdWorkingNoteActive) {
      const label = formatLocalizedStepText(wdWorkingNoteTail) || tx("st.working", "工作中…");
      let txtEl = wdPeekNoteEl.querySelector?.(".wd-peek-note-txt");
      if (wdPeekNoteEl._mode !== "working" || !txtEl) {
        wdPeekNoteEl._mode = "working";
        wdPeekNoteEl.innerHTML = `<span class="tl-spin" aria-hidden="true"></span><span class="wd-peek-note-txt"></span>`;
        txtEl = wdPeekNoteEl.querySelector?.(".wd-peek-note-txt");
      }
      if (txtEl) {
        if (txtEl.textContent !== label) txtEl.textContent = label;
      } else if (wdPeekNoteEl.textContent !== label) {
        wdPeekNoteEl.textContent = label;
      }
      return;
    }
    const idleMsg = tx("worker.peekMonitoring", "由 Collie 持续盯控");
    if (wdPeekNoteEl._mode !== "plain") {
      wdPeekNoteEl._mode = "plain";
      wdPeekNoteEl.textContent = idleMsg;
    } else {
      setText(wdPeekNoteEl, idleMsg);
    }
  }
  function syncWorkerTodoUI(todos) {
    wdTodosState = todos && (todos.items?.length || todos.total > 0) ? todos : null;
    if (!wdTodosState) {
      setWdTodoOpen(false);
      wdTodoListSig = "";
      if (wdTodoListEl && wdTodoListEl.innerHTML) wdTodoListEl.innerHTML = "";
      renderWdPeekNote();
      return;
    }
    const { items, total, displayStep, activeTitle } = wdTodosState;
    if (!items.length) {
      setWdTodoOpen(false);
      wdTodoListSig = "";
      if (wdTodoListEl && wdTodoListEl.innerHTML) wdTodoListEl.innerHTML = "";
    }
    const countLabel = tx("worker.todoSteps", "{done}/{total} 步", { done: displayStep, total });
    if (wdTodoCountEl) setText(wdTodoCountEl, countLabel);
    if (wdTodoCurEl) setText(wdTodoCurEl, activeTitle);
    if (wdTodoRingArcEl?.style) {
      const frac = Math.max(0.08, Math.min(1, displayStep / Math.max(1, total)));
      wdTodoRingArcEl.style.strokeDasharray = WD_TODO_RING_CIRC.toFixed(2);
      wdTodoRingArcEl.style.strokeDashoffset = (WD_TODO_RING_CIRC * (1 - frac)).toFixed(2);
    }
    const isLive = !!__S.wdPaneId && !!find(__S.wdPaneId);
    const sig = (isLive ? "1|" : "0|") + items.map((it) => `${it.status}:${it.title}`).join("\n");
    if (wdTodoListEl && items.length && sig !== wdTodoListSig) {
      wdTodoListSig = sig;
      wdTodoListEl.innerHTML = items.map((it) => {
        let ico = `<span class="wd-todo-dot" aria-hidden="true"></span>`;
        if (it.status === "done") {
          ico = `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 8.4 6.6 11.4 12.6 4.8" stroke-width="1.7"/></svg>`;
        } else if (it.status === "active" && isLive) {
          ico = `<span class="tl-spin" aria-hidden="true"></span>`;
        } else if (it.status === "failed") {
          ico = `<span aria-hidden="true">!</span>`;
        } else if (it.status === "skipped") {
          ico = `<span aria-hidden="true">–</span>`;
        }
        return `<li class="wd-todo-item is-${esc(it.status)}"><span class="wd-todo-ico">${ico}</span><span>${esc(it.title)}</span></li>`;
      }).join("");
    }
    renderWdPeekNote();
    syncWdStatusLine();
  }
  function syncWorkerComposerUI() {
    const isLive = !!__S.wdPaneId && !!find(__S.wdPaneId);
    const showComposer = isLive && __S.wdComposerOpen;
    if (showComposer) setWdTodoOpen(false);
    if (wdComposerEl) wdComposerEl.hidden = !showComposer;
    if (wdPeekFootEl) wdPeekFootEl.hidden = showComposer;
    if (wdInterjectBtn) wdInterjectBtn.hidden = !isLive;
    if (wdKeysEl && !showComposer) {
      wdKeysEl.classList.remove("open");
      wdKbdToggleBtn?.classList.remove("on");
      wdKbdToggleBtn?.setAttribute("aria-pressed", "false");
    }
    if (wdHintEl) {
      const isMac = /Mac|iPhone|iPad/.test(navigator.platform || "");
      const keyLabel = prefs.sendKey() === "mod" ? (isMac ? "⌘Enter" : "Ctrl+Enter") : "Enter";
      setText(wdHintEl, tx("worker.hint", "{key} 发送 · 直达该任务会话", { key: keyLabel }));
    }
  }
  function syncWorkerSendBtn(sending = wdComposerCtrl?.isSending?.() || false) {
    if (!wdSendBtn || !wdInputEl) return;
    const hasText = !!String(wdInputEl.value || "").trim();
    const hasFiles = !!(wdComposerEl?._files?.length);
    wdSendBtn.disabled = !!sending || (!hasText && !hasFiles);
  }
  function wdTranscriptCacheKey(target) {
    if (!target) return "";
    if (target.id) return "h:" + target.id;
    if (target._cacheKey) return target._cacheKey;
    if (target.session && target.kind) return `s:${target.machine || ""}:${normTranscriptKind(target.kind)}:${target.session}`;
    return "";
  }
  function makeWorkerTranscriptTarget(w, nameHint = "") {
    if (!w?.session || !w?.kind) return null;
    const kind = normTranscriptKind(w.kind);
    if (!kind) return null;
    return {
      id: "",
      _cacheKey: `s:${w.machine || ""}:${kind}:${w.session}`,
      kind,
      session: w.session,
      cwd: w.cwd || "",
      machine: w.machine || "",
      name: nameHint || w.name || "",
      _fromWorker: true,
    };
  }
  function wdDetailCacheKey(name, supW = null) {
    const err = String(supW?.last_error || "");
    const errSig = err ? `${err.length}:${err.slice(0, 32)}` : "";
    return `${name}|${supW?.created_at || ""}|${supW?.report_at || ""}|${supW?.ended ? 1 : 0}|${supW?.status || ""}|${supW?.retry_count || 0}|${errSig}`;
  }
  function isClippedWorkerSummary(w) {
    if (!w) return false;
    if (w.task_clipped || w.last_report_clipped || w.last_error_clipped || w.note_clipped || w._indexOnly) return true;
    const rep = String(w.last_report || "").trim();
    const err = String(w.last_error || "").trim();
    return (rep.length >= 200 && (rep.endsWith("…") || rep.endsWith("...")))
      || (err.length >= 200 && (err.endsWith("…") || err.endsWith("...")));
  }
  function cachedWorkerDetailByName(name) {
    if (!name) return null;
    const direct = wdWorkerDetailCache.get(wdDetailCacheKey(name, null));
    if (direct?.worker) return direct;
    const prefix = name + "|";
    for (const [k, v] of wdWorkerDetailCache) {
      if (k.startsWith(prefix) && v?.worker) return v;
    }
    return null;
  }
  function fetchWdWorkerDetail(name, supW = null) {
    if (!name) return Promise.resolve(null);
    const key = wdDetailCacheKey(name, supW);
    if (wdWorkerDetailCache.has(key)) return Promise.resolve(wdWorkerDetailCache.get(key));
    const existing = wdWorkerDetailInflight.get(key);
    if (existing) return existing;
    const p = api(`/api/super/worker/${encodeURIComponent(name)}`).then((r) => {
      if (r?.worker) {
        wdWorkerDetailCache.set(key, r);
        while (wdWorkerDetailCache.size > 24) wdWorkerDetailCache.delete(wdWorkerDetailCache.keys().next().value);
        return r;
      }
      return null;
    }).catch(() => null).finally(() => {
      if (wdWorkerDetailInflight.get(key) === p) wdWorkerDetailInflight.delete(key);
    });
    wdWorkerDetailInflight.set(key, p);
    return p;
  }
  function mergeWorkerDetail(supW, detail) {
    if (!detail?.worker) return supW;
    return { ...(supW || {}), ...detail.worker, task_clipped: false, last_report_clipped: false, last_error_clipped: false, note_clipped: false, _indexOnly: false };
  }
  function detailToTranscriptTarget(detail, mergedW, nameHint = "") {
    if (detail?.history?.session && detail.history.kind) {
      return detail.history;
    }
    return makeWorkerTranscriptTarget(mergedW || detail?.worker, nameHint);
  }
  function renderWdEndedFallback(w, emptyErrMsg = "") {
    if (!wdThreadEl) return;
    cancelWdOpenMount();
    const rep = String(w?.last_report || "").trim();
    const errTxt = String(w?.last_error || "").trim();
    const rawTask = String(w?.task || "").trim();
    if (rep) {
      let html = `<div class="msg assistant">${md(rep)}</div>`;
      if (errTxt && !rep.includes(errTxt)) html += `<div class="msg assistant">${md("⚠ " + errTxt)}</div>`;
      wdThreadEl.innerHTML = html;
      wdThreadEl._renderedWorkerKey = __S.activeWorkerKey || "";
      hydrateRichContent(wdThreadEl);
      if (typeof wdThreadEl._restore !== "number") wdThreadEl.scrollTop = 0;
    } else if (errTxt) {
      const briefHtml = rawTask ? renderWorkerTaskBriefHtml(rawTask, wdThreadEl, { startupAutoExpand: false }) : "";
      wdThreadEl._hasTaskBriefFold = !!briefHtml;
      wdThreadEl._taskBriefPreview = rawTask ? (extractCleanIntent(rawTask) || firstCleanThreadLine(rawTask) || "") : "";
      wdThreadEl.innerHTML = briefHtml + `<div class="msg assistant">${md("⚠ " + errTxt)}</div>`;
      wdThreadEl._renderedWorkerKey = __S.activeWorkerKey || "";
      hydrateRichContent(wdThreadEl);
    } else if (rawTask) {
      const briefHtml = renderWorkerTaskBriefHtml(rawTask, wdThreadEl, { startupAutoExpand: false });
      wdThreadEl._hasTaskBriefFold = !!briefHtml;
      wdThreadEl._taskBriefPreview = extractCleanIntent(rawTask) || firstCleanThreadLine(rawTask) || "";
      wdThreadEl.innerHTML = briefHtml + `<div class="thread-empty">${esc(emptyErrMsg || tx("worker.endedNoHist", "该任务已结束，暂无可读取的历史会话记录。"))}</div>`;
      wdThreadEl._renderedWorkerKey = __S.activeWorkerKey || "";
      if (briefHtml) hydrateRichContent(wdThreadEl);
    } else {
      wdThreadEl.innerHTML = `<div class="thread-empty">${esc(emptyErrMsg || tx("worker.endedNoHist", "该任务已结束，暂无可读取的历史会话记录。"))}</div>`;
    }
  }
  function workerMatchesHist(w, h) {
    if (!w || !h) return false;
    if (w.session && h.session) return transcriptKey(w) === transcriptKey(h);
    if (w.session && !h.session) return false;
    return !!(w.name && h.name && w.name === h.name && (w.hub || "") === (h.hub || "") && (w.machine || "") === (h.machine || ""));
  }
  function detailMatchesTarget(detail, target, archiveOnly = false) {
    const dw = detail?.worker;
    if (!dw) return false;
    if (archiveOnly) {
      if (!target?.session) return false;
      return !!(dw.session && dw.session === target.session
        && (!target.kind || normTranscriptKind(dw.kind) === normTranscriptKind(target.kind))
        && (dw.machine || "") === (target.machine || ""));
    }
    if (target?.session && dw.session && dw.session !== target.session) return false;
    return true;
  }
  function resolveWorkerContextFor(workerName, paneHint = "", histHint = "", archiveOnly = false) {
    const { byName } = getWorkerLookup();
    const histByHint = histHint ? (getHistIndex().byId.get(histHint) || __S.hist.find((x) => x.id === histHint) || null) : null;
    if (archiveOnly) {
      const name = histByHint?.name || workerName || "";
      const rawSupW = name ? (byName.get(name) || null) : null;
      const supW = rawSupW && rawSupW.ended && workerMatchesHist(rawSupW, histByHint) ? rawSupW : null;
      const past = histByHint;
      const transcriptTarget = past?.session ? past : (makeWorkerTranscriptTarget(supW, name) || past || null);
      return { supW, livePaneId: "", livePane: null, liveAgent: null, name: name || supW?.name || "", workerName: workerName || "", past, transcriptTarget, archiveOnly: true };
    }
    const paneObj = paneHint ? find(paneHint) : null;
    const rawSupW = (workerName ? byName.get(workerName) : null) || (paneHint ? findWorkerForPane(paneHint, paneObj) : null) || null;
    const detName = workerName || rawSupW?.name || "";
    const exactDet = rawSupW && isClippedWorkerSummary(rawSupW) && detName
      ? wdWorkerDetailCache.get(wdDetailCacheKey(detName, rawSupW))
      : null;
    const cachedDet = exactDet || ((!rawSupW && detName) ? cachedWorkerDetailByName(detName) : null);
    const supW = cachedDet?.worker ? mergeWorkerDetail(rawSupW, cachedDet) : rawSupW;
    const livePaneId = supW?.ended
      ? (paneHint && paneObj && !paneObj.is_agent ? paneHint : "")
      : ((paneHint && paneObj ? paneHint : "")
        || (workerName ? (paneOf(workerName) || "") : "")
        || (supW && supW.pane_id && find(supW.pane_id) ? supW.pane_id : ""));
    const livePane = livePaneId ? find(livePaneId) : null;
    const liveAgent = livePane && livePane.is_agent ? livePane : null;
    const name = workerName || liveAgent?.name || livePane?.name || supW?.name || histByHint?.name || "";
    const past = !liveAgent
      ? (histByHint
        || (supW ? archiveForWorker(supW) : null)
        || (supW && !supW.session && name ? (workerHist(name, supW.created_at || 0) || getHistIndex().byName.get(name)?.[0]?.h || null) : null))
      : histByHint;
    const transcriptTarget = !liveAgent
      ? (past?.session ? past : (makeWorkerTranscriptTarget(supW, name) || past || null))
      : (past || null);
    return { supW, livePaneId, livePane, liveAgent, name, workerName: workerName || "", past, transcriptTarget, archiveOnly: false };
  }
  function resolveWorkerContext() {
    return resolveWorkerContextFor(__S.wdWorkerName, __S.wdPaneId, __S.wdHistId, __S.wdArchiveOnly);
  }
  const WD_HISTORY_FRESH_MS = 3000;
  function fetchWdTranscript(target, opts = null) {
    const cacheKey = wdTranscriptCacheKey(target);
    if (!cacheKey || !target?.session || !target?.kind) return Promise.resolve(null);
    const q = new URLSearchParams({ kind: target.kind, session: target.session, cwd: target.cwd || "" });
    if (target.machine) q.set("machine", target.machine);
    if (!opts?.force) {
      const fetchedAt = wdHistoryFetchedAt.get(cacheKey) || 0;
      if (fetchedAt > 0 && threadCache.has(cacheKey) && (performance.now() - fetchedAt) < WD_HISTORY_FRESH_MS) {
        return Promise.resolve({
          messages: threadCache.get(cacheKey) || [],
          earlier: wdHistoryEarlier.get(cacheKey) || 0,
          plan: threadPlanCache.get(cacheKey) || null,
          q,
          cached: true,
        });
      }
      const existing = wdHistoryInflight.get(cacheKey);
      if (existing && (performance.now() - existing.ts) < 10000) return existing.promise;
    }
    const hub = target.hub ? (__S.hubs.find((h) => h.key === target.hub) || null) : null;
    const promise = api("/api/transcript?" + q, hub ? { hub } : {}).then((r) => {
      const nextMsgs = r?.messages || [];
      const nextEarlier = r?.earlier || 0;
      const nextPlan = r?.plan || null;
      keepThread(cacheKey, nextMsgs);
      keepThreadPlan(cacheKey, nextPlan);
      keepWdEarlier(cacheKey, nextEarlier);
      wdHistoryFetchedAt.set(cacheKey, performance.now());
      while (wdHistoryFetchedAt.size > 24) wdHistoryFetchedAt.delete(wdHistoryFetchedAt.keys().next().value);
      return { messages: nextMsgs, earlier: nextEarlier, plan: nextPlan, q };
    }).finally(() => {
      if (wdHistoryInflight.get(cacheKey)?.promise === promise) wdHistoryInflight.delete(cacheKey);
    });
    wdHistoryInflight.set(cacheKey, { promise, ts: performance.now() });
    while (wdHistoryInflight.size > 6) wdHistoryInflight.delete(wdHistoryInflight.keys().next().value);
    return promise;
  }
  function prefetchWdHistory(target) {
    const cacheKey = wdTranscriptCacheKey(target);
    if (!cacheKey || !target?.session || !target?.kind) return;
    const fetchedAt = wdHistoryFetchedAt.get(cacheKey) || 0;
    if (threadCache.has(cacheKey) && (performance.now() - fetchedAt) < 5000) return;
    if (wdHistoryInflight.has(cacheKey)) return;
    fetchWdTranscript(target).then((res) => {
      const msgs = res?.messages;
      if (!msgs || !msgs.length) return;
      const tailCap = wdMobileTailGroups();
      const todo = [];
      for (let i = msgs.length - 1; i >= 0 && todo.length < tailCap; i--) {
        const m = msgs[i];
        if (m && m.kind !== "user" && m.kind !== "tool" && m.kind !== "ask" && m.kind !== "compaction" && m.kind !== "retry" && !isApiErrorAssistantMsg(m) && m.text) {
          const rawKey = String(m.text);
          if (!mdCache.has(rawKey)) todo.push(rawKey);
        }
      }
      if (!todo.length) return;
      let idx = 0;
      const step = () => {
        const t0 = performance.now();
        while (idx < todo.length) {
          md(todo[idx++]);
          if (performance.now() - t0 >= 3) break;
        }
        if (idx < todo.length) setTimeout(step, 8);
      };
      step();
    }).catch(() => {});
  }
  const WD_PREFETCH_SEL = 'a[data-open-worker], a.item[data-side-worker], a.item[data-archive-only], a.sr-agent[data-rail-worker], a.chip[data-worker], button.np-item[data-np-worker], button.np-adhoc-link[data-np-worker], a.event[href], a.need[href], .ask-head a[href], a[href^="#/w/"], a[href^="#/p/"], a[href^="#/h/"]';
  function prefetchWdFromTarget(targetEl) {
    if (!targetEl?.closest) return;
    const link = targetEl.closest(WD_PREFETCH_SEL);
    if (!link) return;
    const target = extractWorkerTargetFromEl(link);
    if (!target) return;
    const { liveAgent, transcriptTarget } = resolveWorkerContextFor(target.worker, target.paneId, target.histId, !!target.archiveOnly);
    if (!liveAgent && transcriptTarget?.session) prefetchWdHistory(transcriptTarget);
  }
  function isBootingAgentWorker(ctx = null) {
    const c = ctx || resolveWorkerContext();
    const w = c?.supW;
    if (!isActiveWorker(w)) return false;
    if (w.status === "starting") return true;
    const createdMs = parseCreatedMs(w.created_at);
    const age = createdMs ? Date.now() - createdMs : 45000;
    return age >= -60000 && age < 45000;
  }
  function isKnownAgentWorker(ctx = null) {
    const c = ctx || resolveWorkerContext();
    if (c?.liveAgent?.is_agent || c?.livePane?.is_agent || isActiveWorker(c?.supW)) return true;
    const wName = c?.workerName !== undefined ? c.workerName : __S.wdWorkerName;
    return !!(wName && !c?.supW && !c?.past);
  }
  function isWdShell() {
    const v = __S.wdPaneId ? find(__S.wdPaneId) : null;
    if (!v || v.is_agent) return false;
    if (isKnownAgentWorker()) return false;
    return true;
  }
  function isWdPopOpen(pop) {
    return !!(pop && (pop.matches?.(":popover-open") || pop.classList?.contains(":popover-open") || pop.classList?.contains("is-open")));
  }
  function clearWdPopInlinePos(pop) {
    clearPopoverAnchorStyles(pop, ["top", "right", "left"]);
  }
  function positionWdPopFallback(pop, btn, estH) {
    anchorPopover(pop, btn, {
      checkNativeAnchor: "area",
      clearOnNative: ["top", "right", "left"],
      align: "right-inset",
      gap: 6,
      margin: 12,
      fallbackVW: 390,
      fallbackVH: 844,
      estHeight: estH,
      requireAnchorWidth: true,
      clampTop: true,
    });
  }
  function closeWdPop(pop, opts = {}) {
    if (!pop) return;
    const immediate = !!opts.immediate;
    const wasOpen = isWdPopOpen(pop);
    if (immediate) releasePopoverClosePin(pop);
    if (wasOpen) {
      if (immediate) pop._skipClosePin = true;
      else pinPopoverForClose(pop);
      if (typeof pop.hidePopover === "function") { try { pop.hidePopover(); } catch {} }
      if (immediate) { pop._skipClosePin = false; releasePopoverClosePin(pop); }
    }
    pop.classList?.remove("is-open");
    clearWdPopInlinePos(pop);
  }
  const isWdMoreOpen = () => isWdPopOpen(wdMoreMenu);
  const clearWdMoreInlinePos = () => clearWdPopInlinePos(wdMoreMenu);
  const positionWdMoreMenuFallback = () => positionWdPopFallback(wdMoreMenu, wdMoreBtn, 220);
  function closeWdMoreMenu(opts = {}) {
    closeWdPop(wdMoreMenu, opts);
    wdMoreBtn?.setAttribute("aria-expanded", "false");
    disarmInterrupt("worker-more");
  }
  const isWdTopicMenuOpen = () => isWdPopOpen(wdTopicMenu);
  const clearWdTopicInlinePos = () => clearWdPopInlinePos(wdTopicMenu);
  const positionWdTopicMenuFallback = () => positionWdPopFallback(wdTopicMenu, wdTopicBtn, 180);
  function activeWorkerSourceThread() {
    return { rootId: "", title: "" };
  }
  function closeWdTopicMenu(opts = {}) {
    closeWdPop(wdTopicMenu, opts);
    if (wdTopicMode === "menu") wdTopicBtn?.setAttribute("aria-expanded", "false");
    else wdTopicBtn?.removeAttribute("aria-expanded");
  }
  function syncWdLinkedTopics(threads, opts = {}) {
    const seen = new Set();
    const list = [];
    for (const t of Array.isArray(threads) ? threads : []) {
      if (!t || !t.rootId || seen.has(t.rootId)) continue;
      seen.add(t.rootId);
      list.push(t);
    }
    wdLinkedThreads = list;
    const sourceRoot = String(opts?.sourceRoot || "").trim();
    const sourceTitleHint = cleanTopicText(opts?.sourceTitle);
    const fallbackLbl = tx("worker.linkedThread", "关联话题");
    const wdHeadEl = wdDrawer?.querySelector?.(".wd-head");
    const otherList = sourceRoot ? list.filter((t) => t.rootId !== sourceRoot) : list;
    const sourceItem = sourceRoot ? (list.find((t) => t.rootId === sourceRoot) || null) : null;

    // Hide the right topic capsule when there are no topics, or when drilled down
    // from a topic drawer and the worker only belongs to that source topic.
    if (!list.length || (sourceRoot && !otherList.length)) {
      wdTopicMode = "none";
      wdTopicDirectRoot = "";
      if (isWdTopicMenuOpen()) closeWdTopicMenu({ immediate: true });
      wdHeadEl?.classList?.toggle("has-other-topics", false);
      if (wdTopicBtn) {
        wdTopicBtn.hidden = true;
        wdTopicBtn.classList?.remove("is-other-topics");
        wdTopicBtn.dataset.wdThread = "";
        wdTopicBtn.removeAttribute("popovertarget");
        wdTopicBtn.removeAttribute("aria-expanded");
        wdTopicBtn.removeAttribute("aria-controls");
        wdTopicBtn.title = "";
        wdTopicBtn.removeAttribute("aria-label");
      }
      if (wdTopicLabel) setText(wdTopicLabel, "");
      if (wdTopicCount) { setText(wdTopicCount, ""); wdTopicCount.hidden = true; }
      if (wdTopicList) setHTML(wdTopicList, "");
      wdLinkedTopicsSig = "";
      return;
    }

    if (sourceRoot) {
      wdTopicMode = "menu";
      wdTopicDirectRoot = "";
      const otherCount = otherList.length;
      const pillLabel = otherCount === 1
        ? tx("worker.otherTopicsOne", "+1 话题")
        : tx("worker.otherTopicsMany", "+{n} 话题", { n: otherCount });
      const btnTip = tx("worker.otherTopicsTitle", "其他关联话题（{label}）", { label: pillLabel });
      const srcTitle = String(sourceItem?.title || sourceTitleHint || "").trim() || fallbackLbl;
      const sig = `${curLang()}|src:${sourceRoot}:${srcTitle}|` + otherList.map((t) => `${t.rootId}:${t.title || ""}:${t.latestAt || 0}:${t.topicMatch ? 1 : 0}`).join("\n");
      wdHeadEl?.classList?.toggle("has-other-topics", true);
      if (wdTopicBtn) {
        wdTopicBtn.hidden = false;
        wdTopicBtn.classList?.add("is-other-topics");
        wdTopicBtn.dataset.wdThread = "";
        if (wdTopicBtn.getAttribute("popovertarget") !== "wd-topic-menu") wdTopicBtn.setAttribute("popovertarget", "wd-topic-menu");
        if (wdTopicBtn.getAttribute("aria-controls") !== "wd-topic-menu") wdTopicBtn.setAttribute("aria-controls", "wd-topic-menu");
        wdTopicBtn.setAttribute("aria-expanded", isWdTopicMenuOpen() ? "true" : "false");
        if (wdTopicBtn.title !== btnTip) wdTopicBtn.title = btnTip;
        if (wdTopicBtn.getAttribute("aria-label") !== btnTip) wdTopicBtn.setAttribute("aria-label", btnTip);
      }
      if (wdTopicLabel) setText(wdTopicLabel, pillLabel);
      if (wdTopicCount) { setText(wdTopicCount, ""); wdTopicCount.hidden = true; }
      if (wdTopicList && sig !== wdLinkedTopicsSig) {
        wdLinkedTopicsSig = sig;
        const primaryRoot = list[0]?.rootId || "";
        const itemsHtml = otherList.map((t) => {
          const ttl = String(t.title || "").trim() || fallbackLbl;
          const timeTxt = t.latestAt ? when(t.latestAt) : "";
          const isPrimary = t.rootId === primaryRoot;
          return `<button type="button" class="wd-topic-item${isPrimary ? " is-primary" : ""}" data-wd-thread-root="${esc(t.rootId)}" title="${esc(ttl)}"><span class="wd-topic-item-title">${esc(ttl)}</span>${timeTxt ? `<span class="wd-topic-item-meta">${esc(timeTxt)}</span>` : ""}</button>`;
        }).join("");
        const srcTag = tx("worker.sourceTopicTag", "来源话题");
        const srcFullTip = tx("worker.sourceTopicTitle", "当前来源话题：{title}", { title: srcTitle });
        const sourceHtml = `<hr class="wd-topic-sep" aria-hidden="true"><div class="wd-topic-source" data-wd-source-root="${esc(sourceRoot)}" title="${esc(srcFullTip)}"><span class="wd-topic-source-tag">${esc(srcTag)}</span><span class="wd-topic-source-title">${esc(srcTitle)}</span></div>`;
        setHTML(wdTopicList, itemsHtml + sourceHtml);
      }
      return;
    }

    const primary = list[0];
    const primaryTitle = String(primary.title || "").trim() || fallbackLbl;
    const multi = list.length >= 2;
    wdTopicMode = multi ? "menu" : "direct";
    wdTopicDirectRoot = multi ? "" : primary.rootId;
    const sig = `${curLang()}|direct|` + list.map((t) => `${t.rootId}:${t.title || ""}:${t.latestAt || 0}:${t.topicMatch ? 1 : 0}`).join("\n");
    wdHeadEl?.classList?.toggle("has-other-topics", false);
    if (!multi && isWdTopicMenuOpen()) closeWdTopicMenu({ immediate: true });
    if (wdTopicBtn) {
      wdTopicBtn.hidden = false;
      wdTopicBtn.classList?.remove("is-other-topics");
      wdTopicBtn.dataset.wdThread = multi ? "" : primary.rootId;
      if (multi) {
        if (wdTopicBtn.getAttribute("popovertarget") !== "wd-topic-menu") wdTopicBtn.setAttribute("popovertarget", "wd-topic-menu");
        if (wdTopicBtn.getAttribute("aria-controls") !== "wd-topic-menu") wdTopicBtn.setAttribute("aria-controls", "wd-topic-menu");
        wdTopicBtn.setAttribute("aria-expanded", isWdTopicMenuOpen() ? "true" : "false");
      } else {
        wdTopicBtn.removeAttribute("popovertarget");
        wdTopicBtn.removeAttribute("aria-controls");
        wdTopicBtn.removeAttribute("aria-expanded");
      }
      const btnTip = multi
        ? tx("worker.linkedTopicsTitle", "共 {n} 个关联话题：{title}", { n: list.length, title: primaryTitle })
        : tx("worker.openLinkedTopicTitle", "打开关联话题：{title}", { title: primaryTitle });
      if (wdTopicBtn.title !== btnTip) wdTopicBtn.title = btnTip;
      if (wdTopicBtn.getAttribute("aria-label") !== btnTip) wdTopicBtn.setAttribute("aria-label", btnTip);
    }
    if (wdTopicLabel) setText(wdTopicLabel, primaryTitle);
    if (wdTopicCount) {
      if (multi) {
        setText(wdTopicCount, `+${list.length - 1}`);
        wdTopicCount.hidden = false;
      } else {
        setText(wdTopicCount, "");
        wdTopicCount.hidden = true;
      }
    }
    if (wdTopicList && sig !== wdLinkedTopicsSig) {
      wdLinkedTopicsSig = sig;
      if (multi) {
        const html = list.map((t, idx) => {
          const ttl = String(t.title || "").trim() || fallbackLbl;
          const timeTxt = t.latestAt ? when(t.latestAt) : "";
          return `<button type="button" class="wd-topic-item${idx === 0 ? " is-primary" : ""}" data-wd-thread-root="${esc(t.rootId)}" title="${esc(ttl)}"><span class="wd-topic-item-title">${esc(ttl)}</span>${timeTxt ? `<span class="wd-topic-item-meta">${esc(timeTxt)}</span>` : ""}</button>`;
        }).join("");
        setHTML(wdTopicList, html);
      } else {
        setHTML(wdTopicList, "");
      }
    }
  }
  function syncWdMoreSep() {
    if (!wdMpInfoSep) return;
    const hasInfo = !!wdMoreState.cwdText;
    const hasBelow = !!(
      (wdMpScreen && !wdMpScreen.hidden)
      || (wdMpLog && !wdMpLog.hidden)
      || (wdMpWiden && !wdMpWiden.hidden)
      || (wdMpPopout && !wdMpPopout.hidden)
      || (wdMpDangerGroup && !wdMpDangerGroup.hidden)
    );
    const showSep = hasInfo && hasBelow;
    if (wdMpInfoSep.hidden !== !showSep) wdMpInfoSep.hidden = !showSep;
  }
  function syncWdMoreMenuInfo() {
    if (!wdMoreMenu) return;
    if (wdMpCwd && wdMpCwdText) {
      setText(wdMpCwdText, wdMoreState.cwdText || "");
      if (wdMpCwd.dataset.cwd !== (wdMoreState.rawCwd || "")) wdMpCwd.dataset.cwd = wdMoreState.rawCwd || "";
      if (wdMpCwd.hidden !== !wdMoreState.cwdText) wdMpCwd.hidden = !wdMoreState.cwdText;
    }
    const hasInfo = !!wdMoreState.cwdText;
    if (wdMpInfo && wdMpInfo.hidden !== !hasInfo) wdMpInfo.hidden = !hasInfo;
    syncWdMoreSep();
  }
  function wdCloseTarget(ctx = null) {
    const c = ctx || resolveWorkerContext();
    const activePane = c.liveAgent || (!c.past ? c.livePane : null);
    if (!activePane) return null;
    const isManaged = !!(c.supW && !c.supW.ended && !activePane.hub);
    if (!isManaged && !activePane.workspace_id) return null;
    return {
      pane: activePane,
      paneId: activePane.pane_id || __S.wdPaneId || "",
      worker: isManaged ? c.supW.name : "",
      supW: isManaged ? c.supW : null,
      workspaceId: activePane.workspace_id || "",
      isManaged,
    };
  }
  function syncWdStopUI(ctx = null) {
    const tgt = wdCloseTarget(ctx);
    const show = !!tgt;
    const titleTxt = tgt?.isManaged
      ? tx("worker.stopSessionTitle", "停止任务并关闭会话")
      : tx("worker.closeSessionTitle", "关闭会话（结束后台进程）");
    const ariaTxt = tgt?.isManaged
      ? tx("worker.stopSessionAria", "停止任务并关闭会话")
      : tx("worker.closeSessionAria", "关闭会话（结束后台进程）");
    const menuTxt = tgt?.isManaged
      ? tx("worker.moreStop", "停止任务并关闭会话")
      : tx("worker.moreClose", "关闭会话（结束后台进程）");
    if (wdStopBtn) {
      if (wdStopBtn.hidden !== !show) wdStopBtn.hidden = !show;
      if (show) {
        if (wdStopBtn.title !== titleTxt) wdStopBtn.title = titleTxt;
        if (wdStopBtn.getAttribute("aria-label") !== ariaTxt) wdStopBtn.setAttribute("aria-label", ariaTxt);
      }
    }
    if (wdMpStop) {
      if (wdMpStop.hidden !== !show) wdMpStop.hidden = !show;
      if (show && wdMpStopLabel) setText(wdMpStopLabel, menuTxt);
    }
  }
  function applyWdModeUI() {
    const m = curWdMode();
    const isLive = !!__S.wdPaneId && !!find(__S.wdPaneId);
    // Keep the top header strictly 2 lines in default chat view; show mode switch bar only when viewing screen/log.
    const showModeBar = isLive && m !== "chat" && (prefs.devMode() || (!isWdShell() && __S.wdPeekMode === "screen"));
    if (wdViewerEl) wdViewerEl.dataset.mode = m;
    if (wdJumpBtn && m === "chat") wdJumpBtn.hidden = true;
    if (wdModeSegEl) {
      wdModeSegEl.hidden = !showModeBar;
      wdModeSegEl.querySelectorAll("button").forEach((b) => {
        const bm = b.dataset.wdMode;
        const on = bm === m;
        b.classList.toggle("on", on);
        b.setAttribute("aria-pressed", on ? "true" : "false");
        if (bm === "chat") b.hidden = isWdShell();
        if (bm === "log") b.hidden = !prefs.devMode();
      });
    }
    if (wdInterruptBtn) {
      wdInterruptBtn.hidden = !isLive;
      if (!isLive) disarmInterrupt("worker");
    }
    if (wdMpScreen) {
      const canToggleScreen = isLive && !isWdShell();
      wdMpScreen.hidden = !canToggleScreen;
      if (canToggleScreen && wdMpScreenLabel) {
        wdMpScreenLabel.textContent = m === "screen"
          ? tx("worker.moreViewChat", "返回对话视图")
          : tx("worker.moreViewScreen", "查看终端屏幕");
      }
    }
    if (wdMpLog) {
      const canToggleLog = isLive && prefs.devMode();
      wdMpLog.hidden = !canToggleLog;
      if (canToggleLog && wdMpLogLabel) {
        wdMpLogLabel.textContent = m === "log"
          ? tx("worker.moreViewChat", "返回对话视图")
          : tx("worker.moreViewLog", "查看原始日志");
      }
    }
    if (wdMpDangerSep) wdMpDangerSep.hidden = !isLive;
    if (wdMpDangerGroup) wdMpDangerGroup.hidden = !isLive;
    if (!isLive) disarmInterrupt("worker-more");
    syncWdStopUI();
    syncWorkerWidenUI();
    syncWdMoreSep();
    if (wdBarEl) wdBarEl.hidden = !showModeBar;
    wdDrawer?.querySelector?.(".wd-top")?.classList?.toggle("has-bar", !!showModeBar);
    syncWdSummaryBar();
  }
