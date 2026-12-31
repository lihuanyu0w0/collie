  // ───────────────────────────── Unified Minimalist Right Floating Side Card（「小本本」）
  const NOTES_COMPACT_TODOS = 3, NOTES_COMPACT_PLANS = 2, NOTES_COMPACT_FILES = 2, NOTES_COMPACT_TIMERS = 1, THREADS_COMPACT_ACTIVE = 3, NB_WB_FILES = 3, NB_WB_TIMERS = 2;
  const NOTES_TABS = ["threads", "pins"], NOTES_REF_KEYS = ["todos", "plans", "files", "timers"];
  const NP_ICON_EXPAND = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 4h6v6M10 20H4v-6M20 4l-6.5 6.5M4 20l6.5-6.5"/></svg>';
  const NP_ICON_SHRINK = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 14h6v6M20 10h-6V4M14 10l6.5-6.5M10 14l-6.5 6.5"/></svg>';
  const notesPane = $("#notes-pane"), notesScrim = $("#notes-scrim"), notesBtn = $("#open-notes-btn");
  const npTabsEl = $("#np-tabs"), npTabThreadsBtn = $("#np-tab-threads"), npTabPinsBtn = $("#np-tab-pins");
  const npSecTasksEl = $("#np-sec-tasks"), npPanelThreadsEl = $("#np-panel-threads"), npPanelPinsEl = $("#np-panel-pins");
  const npThreadsMoreEl = $("#np-threads-more"), npPinsMoreEl = $("#np-pins-more");
  const npExpBtn = $("#np-exp-btn");
  const npTodosSecEl = $("#np-sec-todos"), npTodosListEl = $("#np-todos-list"), npTodosMoreEl = $("#np-todos-more");
  const npSecPlansEl = $("#np-sec-plans"), npPlansCountEl = $("#np-plans-count"), npPlansMoreEl = $("#np-plans-more");
  const npPlansListEl = $("#np-plans-list"), npPlansTreeEl = $("#np-plans-tree"), npPlansGroupsEl = $("#np-plans-groups"), npPlansFootEl = $("#np-plans-foot");
  var _npW = { files: ["", "-list", "-count", "-more"].map((s) => $("#np-wb-files" + s)), timers: ["", "-list", "-count", "-more"].map((s) => $("#np-wb-timers" + s)) };
  const npDateEl = $("#np-date"), npHeadEl = $("#np-head"), npBodyEl = $("#np-body"), npRefEl = $("#np-ref");
  const thPopList = $("#collie-threads-list");

  function normalizeNotesTab(v) { return v === "pins" ? "pins" : "threads"; }
  const normalizeSidePanePref = (v) => (v === "pins") ? "pins" : (v === "threads" || v === "notes") ? "threads" : v === "none" ? "none" : "";
  let sidePanePref = normalizeSidePanePref(store.get("sidePane", "")) || (store.get("notesClosed", false) ? "none" : "threads");
  var sidePaneActiveMode = sidePanePref === "pins" ? "pins" : "threads";
  let notebookData = null, notebookFetching = false, notebookRefreshTimer = 0, notebookLastRefreshSig = "";
  let notebookRefreshPendingSigChanged = false;
  let _nbLoadSettled = false, _nbInitialLoadArmed = false, _nbFetchSeq = 0, _nbFetchPromise = null, _nbFetchStartedAt = 0, _nbLastFetchedAt = 0;
  let threadsExpanded = store.get("notesExpanded", false) === true, _npHasExtraThreads = false, _npHasExtraPlans = false;
  var notesExpanded = threadsExpanded, _npHasExtraPins = false, _lastNotesDrawerMode = null, _lastNotesLayoutMode = null;
  let _npRefExtras = { todos: 0, plans: 0, files: 0, timers: 0 }, _npWbExtras = { files: 0, timers: 0 }, _npWbTotals = { files: 0, timers: 0 };
  let _npTodosSig = "", _npTodosTotal = 0, _npFilesTotal = 0;
  var notesWbExpanded = new Set();
  var _npWbFilesOpen = store.get("notesWbFilesOpen", false) === true;
  var _npWbTimersOpen = store.get("notesWbTimersOpen", false) === true;
  let _npPlansMoreDoneOnly = false, _lastCollieTopH = 0, _lastNotebookRenderKey = "", _lastNbTasksKey = "";
  var _lastSuperCompH = 0;
  let _lastNbDateSig = "", _lastNbPlansSig = "", _lastNbFilesSig = "", _lastNbTimersSig = "", _lastNbColdLoading = false;
  var _npDomGen = 0;
  var _nbDropdownRenameDraft = null;
  let _lastNpExpandedSig = "", _lastNpRefSig = "";
  var _npScrollEdgeRAF = 0;
  function isNotebookTopicMode() {
    return !!(typeof activeThreadRoot === "string" && activeThreadRoot && sidePaneActiveMode === "threads");
  }
  function isNotebookColdLoading() {
    return !notebookData && (notebookFetching || _nbInitialLoadArmed);
  }
  function armNotebookColdLoad() {
    if (!notebookData && !_nbLoadSettled) _nbInitialLoadArmed = true;
  }
  function needsNotebookWarmup() {
    return !notebookData && !notebookFetching && !_nbLoadSettled;
  }
  function warmNotebook() {
    if (!notebookData && !notebookFetching) loadNotebook(false);
  }
  function stripNotebookInternalPrefix(raw) {
    let s = typeof raw === "string" ? raw.trim() : "";
    while (s) {
      const low = s.toLowerCase();
      if (low.startsWith("topic:")) { s = s.slice(6).trim(); continue; }
      if (low.startsWith("t:")) { s = s.slice(2).trim(); continue; }
      if (low.startsWith("task:")) { s = s.slice(5).trim(); continue; }
      if (low.startsWith("worker:")) { s = s.slice(7).trim(); continue; }
      if (low.startsWith("w:") && /^w:[a-z0-9_.-]/i.test(s)) { s = s.slice(2).trim(); continue; }
      if (low.startsWith("root:") || low.startsWith("r:")) {
        const sub = (low.startsWith("root:") ? s.slice(5) : s.slice(2)).trim();
        if (!sub || /^[a-z]?\d+$/i.test(sub)) return "";
        s = sub;
        continue;
      }
      return s;
    }
    return "";
  }
  function cleanNotebookTitle(raw) {
    const stripped = stripNotebookInternalPrefix(raw);
    return typeof cleanTopicText === "function" ? cleanTopicText(stripped) : stripped;
  }
  function taskProgressRatio(done, doing, total, state, hasRunning = false) {
    if (total <= 0) return 0;
    if (done >= total) return 1;
    const raw = (done + doing * 0.45) / total;
    const inFlight = doing > 0 || !!hasRunning || state === "active";
    if (done === 0 && (inFlight || state === "stuck")) {
      return Math.max(state === "stuck" ? 0.25 : 0.22, Math.min(0.95, raw));
    }
    if (raw > 0) return Math.max(0.18, Math.min(0.95, raw));
    return state === "stuck" ? 0.25 : 0;
  }
  function taskRingSVG(done, doing, total, state, hasRunning = false) {
    const isDone = total > 0 && done >= total;
    const cls = (state === "stuck" ? " is-stuck" : state === "attn" ? " is-attn" : state === "idle" ? " is-idle" : "") + (isDone ? " is-done" : "");
    if (isDone) {
      return `<svg class="np-ring np-task-ring${cls}" viewBox="0 0 12 12" aria-hidden="true"><circle class="np-ring-fl" cx="6" cy="6" r="4.85"/><path class="np-ring-chk" d="M3.7 6.15l1.55 1.55 3.1-3.25"/></svg>`;
    }
    const r = 4.75, c = 2 * Math.PI * r;
    const pct = taskProgressRatio(done, doing, total, state, hasRunning);
    const arcStyle = pct <= 0 ? ' stroke-opacity="0"' : "";
    return `<svg class="np-ring np-task-ring${cls}" viewBox="0 0 12 12" aria-hidden="true"><circle class="np-ring-tr" cx="6" cy="6" r="${r}"/><circle class="np-ring-fl" cx="6" cy="6" r="${r}" stroke-dasharray="${(c * pct).toFixed(2)} ${c.toFixed(2)}"${arcStyle}/></svg>`;
  }
  function isWorkerStuckStatus(w) {
    if (!w || w.ended) return false;
    const st = typeof workerStatus === "function" ? workerStatus(w) : (w.status || "");
    return st === "blocked" || st === "error";
  }
  function notebookUrgentCue(stuck, pendingKind) {
    if (stuck) return { kind: "stuck", label: tx("notes.stuckCue"), prefix: tx("notes.stuckPrefix") };
    if (pendingKind === "opt") return { kind: "opt", label: tx("collie.needsDecision"), prefix: tx("notes.decisionPrefix") };
    if (pendingKind === "check") return { kind: "check", label: tx("collie.todoCue"), prefix: tx("notes.pendingPrefix") };
    return null;
  }
  function notebookTasksFingerprint(data = notebookData) {
    const raw = Array.isArray(data?.tasks) ? data.tasks : [];
    if (!raw.length) return "0";
    return raw.map((tk) => [
      tk?.id || "", tk?.kind || "", tk?.ad_hoc ? 1 : 0, tk?.title || "", tk?.note || "", tk?.tone || "",
      tk?.pending_kind || "", tk?.worker || "", tk?.entry_id || "", tk?.topic || "", tk?.file_path || tk?.path || "",
      tk?.updated_at || "",
      Number(tk?.progress_done) || 0, Number(tk?.progress_in_progress) || 0, Number(tk?.progress_total) || 0,
      Array.isArray(tk?.workers) ? tk.workers.map((w) => `${w?.name || ""}:${w?.status || ""}:${w?.label || ""}`).join(",") : "",
    ].join("|")).join("\x1e");
  }
  function notebookPlanItemSig(p) {
    if (!p || typeof p !== "object") return "";
    return [
      p.id || "", p.title || "", p.status || "", p.state || "",
      typeof p.progress === "number" && Number.isFinite(p.progress) ? p.progress : "",
      p.detail || "", p.trigger || "", p.trigger_detail || "", p.objective || "",
      p.file_path || "", Number(p.line) || 0,
    ].join("|");
  }
  function notebookPlansFingerprint(data = notebookData) {
    const plans = Array.isArray(data?.plans) ? data.plans : [];
    const okr = data?.okr && typeof data.okr === "object" ? data.okr : null;
    const objs = Array.isArray(okr?.objectives)
      ? okr.objectives.filter((o) => o && Array.isArray(o.items) && o.items.length > 0)
      : [];
    const plansPart = plans.length ? plans.map(notebookPlanItemSig).join("\x1e") : "0";
    const okrPart = okr
      ? [
          okr.exists ? 1 : 0, okr.file_path || "", okr.done_exists ? 1 : 0, okr.done_file_path || "",
          objs.map((o) => [o.id || "", o.title || "", Number(o.line) || 0, o.items.map(notebookPlanItemSig).join("\x1d")].join("|")).join("\x1e"),
        ].join("\x1c")
      : "0";
    return `${plansPart}\x1b${okrPart}`;
  }
  function notebookArtifactsFingerprint(data = notebookData) {
    const files = Array.isArray(data?.artifacts) ? data.artifacts : [];
    if (!files.length) return "0";
    return files.map((f) => [f?.kind || "", f?.path || "", f?.url || "", f?.name || "", f?.title || "", f?.ext || "", f?.topic || "", f?.root_id || "", f?.at || ""].join("|")).join("\x1e");
  }
  function nbTopicCtx() {
    const curRoot = activeThreadRoot || "";
    if (!curRoot) return { curRoot: "", curTopicKey: "", curRoots: null, curWorkers: null, waitingNextMs: 0, otherKeys: null, detailArts: null };
    const det = typeof activeThreadTopic === "function" ? activeThreadTopic() : null;
    const allTopics = [...(sup?.topics || []), ...(sup?.threads || [])];
    const byRoot = allTopics.find((x) => x?.root_id === curRoot) || null;
    const curTopicKey = normalizeTopicKey(cleanTopicText(byRoot?.topic || det?.topic || (typeof _topicFilterFallbackTopic === "string" ? _topicFilterFallbackTopic : "") || ""));
    const byKey = curTopicKey ? allTopics.find((x) => x && normalizeTopicKey(x.topic || "") === curTopicKey) : null;
    const t = byKey || byRoot || det, curRoots = new Set([curRoot, byRoot?.root_id, byKey?.root_id, det?.root_id].filter(Boolean));
    const curWorkers = new Set(), wByName = new Map((sup?.workers || []).filter((w) => w?.name).map((w) => [String(w.name), w]));
    const addW = (n, w) => {
      const wn = String(n || "").trim();
      if (wn && !(curTopicKey && w?.topic && normalizeTopicKey(w.topic) !== curTopicKey)) curWorkers.add(wn);
    };
    for (const src of [byKey, byRoot, det]) {
      if (!src) continue;
      for (const n of src.active_workers || []) addW(n, wByName.get(String(n)));
      for (const n of src.workers || []) if (src.worker_links?.[n]?.owns !== false) addW(n, wByName.get(String(n)));
    }
    for (const w of sup?.workers || []) {
      if (!w?.name) continue;
      const wTk = normalizeTopicKey(w.topic || "");
      if (curTopicKey && wTk) { if (wTk === curTopicKey) curWorkers.add(String(w.name)); }
      else if (w.origin_entry && (t?.entry_ids?.includes?.(w.origin_entry) || det?.entry_ids?.includes?.(w.origin_entry) || curRoots.has(w.origin_entry))) addW(w.name, w);
    }
    const wt = !toValidTs(t?.waiting_timer_next_run) && curTopicKey ? (sup?.waiting_timers || []).find((x) => x && normalizeTopicKey(x.topic || "") === curTopicKey) : null;
    const detOk = !!(det?.artifacts?.length && (curRoots.has(det.root_id) || (curTopicKey && normalizeTopicKey(det.topic || "") === curTopicKey)));
    return {
      curRoot, curTopicKey, curRoots, curWorkers,
      waitingNextMs: toValidTs(t?.waiting_timer_next_run) || toValidTs(wt?.next_run),
      otherKeys: curTopicKey ? null : new Set(allTopics.map((x) => normalizeTopicKey(x?.topic || "")).filter(Boolean)),
      detailArts: detOk ? det.artifacts : null,
    };
  }
  const nbTopicKey = (v) => normalizeTopicKey(cleanNotebookTitle(v || ""));
  function nbArtInTopic(f, ctx) {
    if (!f || !ctx?.curRoot) return false;
    const fTk = nbTopicKey(f.topic);
    if (ctx.curTopicKey) return fTk ? fTk === ctx.curTopicKey : !!(f.root_id && ctx.curRoots?.has(f.root_id));
    return !!(f.root_id && ctx.curRoots?.has(f.root_id) && !(fTk && ctx.otherKeys?.has(fTk)));
  }
  function nbTimerInTopic(tm, ctx) {
    if (!tm || !ctx?.curRoot) return false;
    const tk = nbTopicKey(tm.topic);
    if (ctx.curTopicKey && tk) return tk === ctx.curTopicKey;
    if (!ctx.curTopicKey && tk && ctx.otherKeys?.has(tk)) return false;
    return !!(
      (tm.root_id && ctx.curRoots?.has(tm.root_id))
      || (tm.target && ctx.curWorkers?.has(String(tm.target)))
      || (ctx.waitingNextMs > 0 && /^(?:in|at)\s+/i.test(String(tm.spec || "").trim()) && Math.abs((toValidTs(tm.next_run) || 0) - ctx.waitingNextMs) <= 1000)
    );
  }
  const nbPlanInTopic = (p, ctx) => !!(p && (ctx?.curTopicKey || "").length >= 2 && [p.objective, p.title, p.detail].some((raw) => normalizeTopicKey(stripNotebookInternalPrefix(raw) || String(raw || "")).includes(ctx.curTopicKey)));
  const nbArtKey = (f) => !f ? "" : (f.kind === "link" && f.url) ? "link:" + String(f.url).trim().replace(/#.*$/, "").replace(/\/+$/, "").toLowerCase() : (f.path ? "file:" + String(f.path).trim().toLowerCase() : "");
  function nbTopicArts(allFiles, ctx) {
    if (!ctx?.curRoot) return [];
    const byKey = new Map(), out = [];
    const push = (f, strict) => {
      if (!f || (strict && !nbArtInTopic(f, ctx))) return;
      const k = nbArtKey(f) || `anon:${out.length}`, prev = byKey.get(k);
      if (prev === undefined) { byKey.set(k, out.length); out.push(f); }
      else if ((toValidTs(f.at) || 0) > (toValidTs(out[prev].at) || 0)) out[prev] = f;
    };
    for (const f of allFiles || []) push(f, true);
    for (const f of ctx.detailArts || []) { const fTk = nbTopicKey(f?.topic); if (!ctx.curTopicKey || !fTk || fTk === ctx.curTopicKey) push(f, false); }
    return out.sort((a, b) => (toValidTs(b?.at) || 0) - (toValidTs(a?.at) || 0));
  }
  function nbPrioritize(items, fn) {
    if (!Array.isArray(items) || items.length < 2) return items || [];
    const hit = [], rest = [];
    for (const it of items) (fn(it) ? hit : rest).push(it);
    return hit.length ? hit.concat(rest) : items;
  }
  function syncNotebookActiveArtifactMarks() {
    if (notesPane && (notebookData || activeThreadRoot)) { renderNotebook({ noMorph: true, skipTasks: true }); return; }
    const ctx = nbTopicCtx();
    for (const el of $("#np-files-list")?.querySelectorAll?.(".np-file") || []) nbSetCls(el, "is-cur", nbArtInTopic({ root_id: el.dataset?.npRoot || "", topic: el.dataset?.npTopic || "" }, ctx));
  }
  function notebookTimersFingerprint(data = notebookData) {
    const timers = Array.isArray(data?.timers) ? data.timers : [];
    const dayKey = typeof dayBounds === "function" ? dayBounds() : "";
    if (!timers.length) return `0|${dayKey}`;
    return `${dayKey}|${timers.map((tm) => [tm?.id || "", tm?.spec || "", tm?.text || "", tm?.next_run || "", tm?.topic || "", tm?.root_id || "", tm?.target || ""].join("|")).join("\x1e")}`;
  }
  function notebookPinnedTopicsSig(list) {
    if (!Array.isArray(list) || !list.length) return "";
    return list.map((x) => (typeof extractPinnedTopicKeys === "function" ? extractPinnedTopicKeys(x).join(",") : String(x ?? "").trim().toLowerCase())).join("|");
  }
  function notebookBodyFingerprint(data = notebookData) {
    if (!data || typeof data !== "object") return "";
    return [
      data.date || "",
      notebookTasksFingerprint(data),
      notebookPlansFingerprint(data),
      notebookArtifactsFingerprint(data),
      notebookTimersFingerprint(data),
    ].join("\x1f");
  }
  const notesFolded = new Set((Array.isArray(store.get("notesFold", [])) ? store.get("notesFold", []) : []).filter((k) => k !== "todos" && NOTES_REF_KEYS.includes(k)));
  const notesRefExpanded = new Set();
  let _collieShiftMode = null, _collieShiftCur = 0, _collieShiftTarget = 0, _npModeAnimTimer = 0;
  var _collieShiftTimer = 0, _collieShiftEndCleanup = null;

  function isWideNotesViewport() {
    return getViewportSnap().wideNotes;
  }
  function isDropdownNotesViewport() {
    const s = getViewportSnap();
    return s.hasRealMQ ? s.max1000 : (s.vw > 0 && s.vw <= 1000);
  }
  function closeNotesDropdownIfOpen() {
    if (!notesOpen || !isDropdownNotesViewport()) return false;
    DrawerShell.clearNotesOverlay({ force: true, sync: true });
    return true;
  }
  function currentNotesLayoutMode() {
    return isWideNotesViewport() ? "wide" : (isDropdownNotesViewport() ? "dropdown" : "drawer");
  }
  function clearNotesDropdownPos() {
    if (!notesPane?.style) return;
    notesPane.style.removeProperty?.("--np-drop-top");
    notesPane.style.removeProperty?.("--np-drop-right");
  }
  function positionNotesDropdown() {
    if (!notesPane?.style || !isDropdownNotesViewport()) {
      clearNotesDropdownPos();
      return;
    }
    const btn = notesBtn;
    const vw = vpWidth() || window.innerWidth || document.documentElement?.clientWidth || 0;
    const btnRect = typeof btn?.getBoundingClientRect === "function" ? btn.getBoundingClientRect() : null;
    const actsRect = typeof btn?.parentElement?.getBoundingClientRect === "function" ? btn.parentElement.getBoundingClientRect() : null;
    if (btnRect && (btnRect.width > 0 || btnRect.height > 0)) {
      const anchorBottom = (narrow() && actsRect && actsRect.bottom > btnRect.bottom)
        ? actsRect.bottom
        : btnRect.bottom;
      const topPx = Math.max(8, Math.round(anchorBottom + 8));
      notesPane.style.setProperty?.("--np-drop-top", `${topPx}px`);
      if (!narrow() && vw > 0) {
        const cardMaxW = Math.min(380, Math.max(0, vw - 24));
        const rawRight = Math.round(vw - btnRect.right);
        const maxRight = Math.max(12, vw - cardMaxW - 12);
        const rightPx = Math.max(12, Math.min(maxRight, rawRight));
        notesPane.style.setProperty?.("--np-drop-right", `${rightPx}px`);
      } else {
        notesPane.style.removeProperty?.("--np-drop-right");
      }
    } else {
      clearNotesDropdownPos();
    }
  }
  function isNotesDrawerMode() { return !isWideNotesViewport(); }
  function isNotebookExpanded() { return !!notesExpanded || isNotesDrawerMode(); }
  function currentColW() { return Math.max(780, Math.min(880, 480 + vpWidth() * (100 / 480))); }
  function computeCollieShiftPx(reservePx = 280, overrideSideW) {
    if (reservePx <= 0) return 0;
    const sideW = (typeof overrideSideW === "number" && overrideSideW >= 0) ? overrideSideW : currentSideW();
    const free = (Math.max(0, vpWidth() - sideW) - currentColW()) / 2;
    return Math.round(-Math.min(reservePx / 2, Math.max(0, free - 20))) || 0;
  }
  function syncCollieTopThreadClearance(px) {
    const colEl = $("#v-collie"), topEl = $("#v-collie .collie-top");
    if (px > 0) {
      const v = Math.round(px) + "px";
      if (topEl?.style && topEl.style.getPropertyValue?.("--thread-top-pr") !== v) topEl.style.setProperty("--thread-top-pr", v);
      if (colEl?.style && colEl.style.getPropertyValue?.("--notes-stage-pr") !== v) colEl.style.setProperty("--notes-stage-pr", v);
    } else {
      if (topEl?.style?.getPropertyValue?.("--thread-top-pr")) topEl.style.removeProperty("--thread-top-pr");
      if (colEl?.style?.getPropertyValue?.("--notes-stage-pr")) colEl.style.removeProperty("--notes-stage-pr");
    }
  }
  function stopCollieShiftTransition() {
    if (_collieShiftTimer) { clearTimeout(_collieShiftTimer); _collieShiftTimer = 0; }
    if (_collieShiftEndCleanup) { const fn = _collieShiftEndCleanup; _collieShiftEndCleanup = null; fn(); }
  }
  function clearCollieShiftInline() {
    stopCollieShiftTransition();
    const colEl = $("#v-collie");
    if (colEl?.classList?.contains("is-collie-gliding") || colEl?.classList?.contains("is-notes-shifting")) {
      colEl.classList.remove("is-collie-gliding", "is-notes-shifting");
    }
    for (const el of [$("#super-thread"), $("#super-working"), $("#super-composer")]) if (el?.style && el.style.transform) el.style.transform = "";
  }
  function syncCollieLeftShift(mode, opts = {}) {
    const nextMode = mode === "notes" && isWideNotesViewport() ? "notes" : "none";
    const reserve = nextMode === "notes" ? 280 : 0;
    const targetX = reserve > 0 ? computeCollieShiftPx(reserve, opts.sideW) : 0;
    syncCollieTopThreadClearance(0);
    const prevMode = _collieShiftMode, prevTarget = _collieShiftTarget;
    const wasActive = !!_collieShiftTimer;
    _collieShiftMode = nextMode; _collieShiftTarget = targetX;
    const colEl = $("#v-collie"), els = [$("#super-thread"), $("#super-working"), $("#super-composer")].filter((e) => e?.style);
    const settle = () => {
      stopCollieShiftTransition();
      _collieShiftCur = targetX;
      if (colEl?.classList?.contains("is-collie-gliding") || colEl?.classList?.contains("is-notes-shifting")) {
        colEl.classList.remove("is-collie-gliding", "is-notes-shifting");
      }
      for (const el of els) if (el.style.transform) el.style.transform = "";
    };
    const reduced = vpReducedMotion();
    if (!opts.immediate && !reduced && prevMode === nextMode && Math.abs(prevTarget - targetX) < 0.5 && wasActive) return;
    const changed = wasActive ? (prevMode !== nextMode || Math.abs(prevTarget - targetX) >= 0.5) : Math.abs(targetX - _collieShiftCur) >= 0.5;
    if (opts.immediate || prevMode === null || (prevMode === nextMode && Math.abs(prevTarget - targetX) < 0.5) || reduced || !els.length || !changed) {
      settle(); return;
    }
    stopCollieShiftTransition();
    for (const el of els) if (el.style.transform) el.style.transform = "";
    colEl?.classList?.add("is-collie-gliding", "is-notes-shifting");
    const watchEl = $("#super-composer") || els[0];
    if (watchEl?.addEventListener) {
      const onEnd = (ev) => {
        if (ev && ev.target && ev.target !== watchEl) return;
        if (ev && ev.propertyName && ev.propertyName !== "transform") return;
        settle();
      };
      watchEl.addEventListener("transitionend", onEnd);
      watchEl.addEventListener("transitioncancel", onEnd);
      _collieShiftEndCleanup = () => {
        watchEl.removeEventListener?.("transitionend", onEnd);
        watchEl.removeEventListener?.("transitioncancel", onEnd);
      };
    }
    // Match the 340ms CSS transform transition (+40ms buffer) so transitionend
    // finishes naturally without a premature 70ms cutoff snap.
    _collieShiftTimer = setTimeout(settle, 380);
  }
  function persistSidePanePref(next) {
    sidePanePref = normalizeSidePanePref(next) || "none";
    store.set("sidePane", sidePanePref);
    store.set("notesClosed", sidePanePref === "none");
  }
  function syncCollieTopHeight(measuredH) {
    const col = $("#v-collie");
    let h = typeof measuredH === "number" && measuredH > 0 ? Math.round(measuredH) : Math.round($("#v-collie .collie-top")?.offsetHeight || 0);
    if (h && h !== _lastCollieTopH) {
      _lastCollieTopH = h;
      const px = h + "px";
      col?.style?.setProperty?.("--collie-top-h", px);
      const sc = $("#super-thread")?.parentElement || col?.querySelector?.(".viewer.chatbg");
      sc?.style?.setProperty?.("--collie-top-h", px);
      $("#today-pane")?.style?.setProperty?.("--collie-top-h", px);
      $("#notes-pane")?.style?.setProperty?.("--collie-top-h", px);
      $("#notes-scrim")?.style?.setProperty?.("--collie-top-h", px);
    }
    if (h && toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
  }
  var _scheduleChromeRO = null;
  function measureSuperCompBottomOccupancy(col, comp) {
    let h = Math.ceil(comp?.offsetHeight || 0);
    if (comp && col && typeof comp.getBoundingClientRect === "function" && typeof col.getBoundingClientRect === "function") {
      const cr = comp.getBoundingClientRect(), vr = col.getBoundingClientRect();
      if (cr && vr && cr.height > 0 && vr.height > 0) {
        let top = cr.top;
        const br = comp.querySelector?.(".cbox")?.getBoundingClientRect?.();
        if (br && br.height > 0 && br.top < top) top = br.top;
        const occ = vr.bottom - top;
        if (occ > 0 && occ <= vr.height) h = Math.max(h, Math.ceil(occ));
      }
    }
    return h;
  }
  function isSheetTouchDragging() {
    for (const el of [$("#file-view"), $("#worker-drawer"), $("#notes-pane"), $(".side"), $("#side-full")]) {
      if (el?.classList?.contains?.("is-dragging") || el?._sheetDragActive) return true;
    }
    return false;
  }
  function scheduleSuperCompHeightSync() {
    if (isSheetTouchDragging() || (typeof isAnyMobileSheetAnimating === "function" && isAnyMobileSheetAnimating())) return;
    if (_scheduleChromeRO) { _scheduleChromeRO(); return; }
    if (typeof requestAnimationFrame === "function") requestAnimationFrame(() => syncSuperCompHeight());
    else syncSuperCompHeight();
  }
  function syncSuperCompHeight(measuredH, opts) {
    const col = $("#v-collie");
    if (!col?.style?.setProperty) return;
    if (typeof measuredH !== "number" && (isLayoutGliding() || isSheetTouchDragging() || (typeof isAnyMobileSheetAnimating === "function" && isAnyMobileSheetAnimating()))) return;
    const h = typeof measuredH === "number" && measuredH > 0 ? Math.ceil(measuredH) : measureSuperCompBottomOccupancy(col, $("#super-composer"));
    if (!h || h === _lastSuperCompH) return;
    const prevH = _lastSuperCompH;
    const sc = $("#super-thread")?.parentElement || col.querySelector?.(".viewer.chatbg");
    const pinBottom = !!(sc && !opts?.noPin && h > prevH && view === "collie"
      && !(typeof todayViewActive !== "undefined" && todayViewActive)
      && !isLayoutGliding() && !isKbFlipActive()
      && !collieScrolling && !collieTouchActive && !activeJump && !collieInitialAnchor
      && typeof ScrollController !== "undefined" && ScrollController.canFollowContentBottom()
      && sc.clientHeight > 0);
    _lastSuperCompH = h;
    const px = h + "px";
    col.style.setProperty("--super-comp-h", px);
    sc?.style?.setProperty?.("--super-comp-h", px);
    $("#today-pane")?.style?.setProperty?.("--super-comp-h", px);
    $("#notes-pane")?.style?.setProperty?.("--super-comp-h", px);
    $("#notes-scrim")?.style?.setProperty?.("--super-comp-h", px);
    if (pinBottom && typeof ScrollController?.restoreGeometry === "function") {
      ScrollController.restoreGeometry(sc, { atBottom: true });
      if (typeof updateSuperJump === "function") updateSuperJump({ dist: 0 });
    }
  }
  function syncSection1MorePills() {
    const m = sidePaneActiveMode, exp = isNotebookExpanded();
    if (npThreadsMoreEl) npThreadsMoreEl.hidden = m !== "threads" || exp || !_npHasExtraThreads;
    if (npPinsMoreEl) npPinsMoreEl.hidden = m !== "pins" || exp || !_npHasExtraPins;
  }
  function formatNotebookDate(isoDate) {
    const d = isoDate ? new Date(isoDate + "T00:00:00") : new Date();
    return Number.isNaN(d.getTime()) ? "" : tx("common.monthDay", "", { m: d.getMonth() + 1, d: d.getDate() });
  }
  function formatNotebookTimerClock(nextRunIso) {
    const d = new Date(nextRunIso);
    if (Number.isNaN(d.getTime())) return "";
    const now = new Date(), hm = `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
    if (d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) return hm;
    const tmr = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
    if (d.getFullYear() === tmr.getFullYear() && d.getMonth() === tmr.getMonth() && d.getDate() === tmr.getDate()) return tx("common.tomorrowShort", "", { hm });
    return `${d.getMonth() + 1}/${d.getDate()} ${hm}`;
  }
  function formatNotebookTimerFreq(spec) {
    const k = String(spec || "").trim().split(/\s+/)[0];
    return k === "daily" ? tx("timer.modeDaily") : k === "weekdays" ? tx("timer.modeWeekdays") : k === "weekly" ? tx("timer.modeWeekly") : k === "every" ? tx("timer.badgeEvery") : (k === "in" || k === "at") ? tx("timer.badgeOnce") : "";
  }
  var _inNotebookColdReveal = false;
  var _inNotebookSilentUpdate = false;
  var _nbColdHydrateTimer = 0;
  function clearNotebookColdHydrating(reveal = true) {
    if (_nbColdHydrateTimer) { clearTimeout(_nbColdHydrateTimer); _nbColdHydrateTimer = 0; }
    if (!notesPane?.classList?.contains("is-np-cold-hydrating")) return;
    notesPane.classList.remove("is-np-cold-hydrating");
    if (reveal && notesOpen && !notesPane.classList.contains("is-hidden") && gmLive()) {
      gmIn(notesPane, "is-np-reveal");
    }
  }
  var _npTrans = null;
  var _inNotebookTransition = false;
  function stopNotebookTransition() {
    clearNotesSlotMotion();
    if (typeof stopNotebookListAnims === "function") stopNotebookListAnims();
    const t = _npTrans;
    if (!t) return;
    _npTrans = null;
    if (t.timer) { clearTimeout(t.timer); t.timer = 0; }
    for (const a of t.anims) {
      if (!a) continue;
      a.onfinish = a.oncancel = null;
      try { a.cancel(); } catch {}
    }
    if (notesPane?.style) notesPane.style.height = "";
    if (typeof scheduleNotebookScrollEdge === "function") scheduleNotebookScrollEdge();
  }
  function runNotebookTransition(mutateFn, opts = {}) {
    const canAnim = !!(notesPane && notesOpen && gmLive()
      && !notesPane.classList.contains("is-hidden")
      && !$("#v-collie")?.classList?.contains("no-notes-anim"));
    if (!canAnim || typeof notesPane.animate !== "function") {
      stopNotebookTransition();
      mutateFn();
      if (opts.resetScrollTop && npBodyEl) npBodyEl.scrollTop = 0;
      if (opts.revealEl && canAnim) gmIn(opts.revealEl, opts.revealCls === "is-gm-swap" ? "is-gm-swap" : "is-np-reveal");
      if (typeof scheduleNotebookScrollEdge === "function") scheduleNotebookScrollEdge();
      return;
    }
    const wide = isWideNotesViewport();
    const curLiveH = _npTrans && _npTrans.fromH > 0 ? (() => {
      const p = _npTrans.cardAnim?.effect?.getComputedTiming?.()?.progress;
      const frac = (typeof p === "number" && Number.isFinite(p)) ? p : Math.min(1, Math.max(0, (performance.now() - _npTrans.t0) / Math.max(1, _npTrans.dur)));
      return _npTrans.fromH + (_npTrans.toH - _npTrans.fromH) * frac;
    })() : 0;
    const fromH = wide ? (curLiveH || (notesPane.getBoundingClientRect?.()?.height || 0)) : 0;
    const snapY = (el) => { const r = el && !el.hidden && el.isConnected && el.getBoundingClientRect?.(); return (r && r.height > 0) ? r.top : null; };
    const refSecs = [npRefEl, npTodosSecEl, npSecPlansEl, _npW.files[0], _npW.timers[0], $("#np-sec-files"), $("#np-sec-timers")].filter(Boolean);
    const beforeY = new Map();
    if (!opts.resetScrollTop || !(npBodyEl && npBodyEl.scrollTop > 1)) {
      for (const s of refSecs) { const y = snapY(s); if (y !== null) beforeY.set(s, y); }
    }
    stopNotebookTransition();
    _inNotebookTransition = true;
    let toH = 0;
    try {
      mutateFn();
      if (opts.resetScrollTop && npBodyEl) npBodyEl.scrollTop = 0;
      if (wide) toH = notesPane.getBoundingClientRect?.()?.height || 0;
    } finally {
      _inNotebookTransition = false;
    }
    const deltaH = (wide && fromH > 0 && toH > 0) ? (toH - fromH) : 0;
    const closing = opts.isCollapse != null ? !!opts.isCollapse : deltaH < -0.5;
    const dur = closing ? 240 : 280;
    const easing = closing ? "cubic-bezier(0.32, 0.72, 0, 1)" : "cubic-bezier(0.22, 1, 0.36, 1)";
    const afterY = new Map();
    for (const s of beforeY.keys()) { const y = snapY(s); if (y !== null) afterY.set(s, y); }
    const anims = [];
    let cardAnim = null;
    if (deltaH >= 1) {
      try {
        cardAnim = notesPane.animate(
          [
            { clipPath: `inset(0 0 ${deltaH.toFixed(1)}px 0 round 18px)` },
            { clipPath: "inset(0 0 0px 0 round 18px)" },
          ],
          { duration: dur, easing, fill: "none" }
        );
        if (cardAnim) anims.push(cardAnim);
      } catch {}
    }
    let refDy = 0;
    for (const [s, bY] of beforeY) {
      const aY = afterY.get(s);
      if (aY === undefined) continue;
      const parentDy = (s !== npRefEl && npRefEl?.contains?.(s)) ? refDy : 0;
      const dy = Math.max(-240, Math.min(240, (bY - aY) - parentDy));
      if (s === npRefEl) refDy = Math.abs(dy) >= 1 ? dy : 0;
      if (Math.abs(dy) < 1) continue;
      try {
        const a = s.animate([{ transform: `translate3d(0, ${dy.toFixed(1)}px, 0)` }, { transform: "translate3d(0, 0, 0)" }], { duration: dur, easing });
        if (a) anims.push(a);
      } catch {}
    }
    if (opts.revealEl) gmIn(opts.revealEl, opts.revealCls === "is-gm-swap" ? "is-gm-swap" : "is-np-reveal");
    if (!anims.length) {
      if (typeof scheduleNotebookScrollEdge === "function") scheduleNotebookScrollEdge();
      return;
    }
    const st = { anims, cardAnim, fromH, toH, dur, t0: performance.now(), timer: 0 };
    _npTrans = st;
    const finish = () => { if (_npTrans === st) stopNotebookTransition(); };
    if (cardAnim) cardAnim.onfinish = finish;
    else anims[0].onfinish = finish;
    st.timer = setTimeout(finish, dur + 60);
  }
  const gmNotes = () => {
    if (_inNotebookTransition || _npTrans || thPopList?._nbAnims
      || _inNotebookColdReveal
      || _inNotebookSilentUpdate
      || (notesPane?._slideSettleAt && notesPane._slideSettleAt > performance.now() + 16)) return null;
    const b = notesOpen && gmSnap([npTodosSecEl, npSecPlansEl, _npW.files[0], _npW.timers[0], $("#np-sec-files"), $("#np-sec-timers")]);
    return () => { if (!b) return; gmFlip(b, npBodyEl, 190); };
  };
  function readNotebookScrollEdge() {
    if (!notesPane || !npBodyEl || _inNotebookTransition || _npTrans || thPopList?._nbAnims) return null;
    return isWideNotesViewport()
      && notesOpen
      && !notesPane.classList.contains("is-hidden")
      && (npBodyEl.scrollHeight - npBodyEl.scrollTop - npBodyEl.clientHeight) > 2;
  }
  function writeNotebookScrollEdge(moreBottom) {
    if (!notesPane || moreBottom === null) return;
    if (notesPane.classList.contains("has-scroll-bottom") !== moreBottom) {
      notesPane.classList.toggle("has-scroll-bottom", moreBottom);
    }
  }
  function syncNotebookScrollEdge() {
    writeNotebookScrollEdge(readNotebookScrollEdge());
  }
  function scheduleNotebookScrollEdge() {
    if (typeof scheduleCollieLayoutBatch === "function") {
      scheduleCollieLayoutBatch({ notebookScrollEdge: true });
      return;
    }
    if (_npScrollEdgeRAF) return;
    if (typeof requestAnimationFrame === "function") {
      let ran = false;
      const id = requestAnimationFrame(() => {
        ran = true;
        _npScrollEdgeRAF = 0;
        syncNotebookScrollEdge();
      });
      if (!ran) _npScrollEdgeRAF = id;
    } else syncNotebookScrollEdge();
  }
  const nbSetAttr = (el, k, v) => { if (el && el.getAttribute?.(k) !== v) el.setAttribute?.(k, v); };
  const nbSetProp = (el, k, v) => { if (el && el[k] !== v) el[k] = v; };
  const nbSetCls = (el, c, v) => { if (el?.classList && el.classList.contains(c) !== v) el.classList.toggle(c, v); };
  const nbSetTabHidden = (el, hide) => { nbSetProp(el, "tabIndex", hide ? -1 : 0); nbSetAttr(el, "aria-hidden", hide ? "true" : "false"); };
  function syncNbFoldMore(sec, moreBtn, open, hideMore, txt, title, inertVal) {
    if (moreBtn) {
      nbSetProp(moreBtn, "hidden", hideMore);
      nbSetTabHidden(moreBtn, hideMore);
      nbSetAttr(moreBtn, "aria-expanded", open ? "true" : "false");
      if (!hideMore) { nbSetProp(moreBtn, "textContent", txt); nbSetProp(moreBtn, "title", title); }
    }
    for (const el of sec.querySelectorAll?.(".np-fold-more") || []) {
      if ("inert" in el) nbSetProp(el, "inert", inertVal);
      nbSetAttr(el, "aria-hidden", inertVal ? "true" : "false");
    }
  }
  function syncNotebookRefSections() {
    const allOpen = isNotebookExpanded(), topicMode = isNotebookTopicMode(), todayMode = typeof todayViewActive !== "undefined" && !!todayViewActive, shrink = tx("notes.shrink");
    const plansTotal = (notebookData?.plans || []).length, filesTotal = _npFilesTotal || (notebookData?.artifacts || []).length, timersTotal = (notebookData?.timers || []).length;
    const refSig = `${_npDomGen}|${allOpen ? 1 : 0}|${topicMode ? 1 : 0}|${todayMode ? 1 : 0}|${curLang()}|${[...notesFolded].sort().join(",")}|${[...notesRefExpanded].sort().join(",")}|${_npRefExtras.todos}:${_npTodosTotal}:${npTodosSecEl?.hidden ? 1 : 0}|${_npRefExtras.plans}:${_npPlansMoreDoneOnly ? 1 : 0}:${plansTotal}|${_npRefExtras.files}:${filesTotal}|${_npRefExtras.timers}:${timersTotal}|${npSecPlansEl?.hidden ? 1 : 0}`;
    if (refSig === _lastNpRefSig) return;
    _lastNpRefSig = refSig;
    nbSetCls(notesPane, "is-topic-mode", topicMode);
    nbSetAttr(notesPane, "data-topic-mode", topicMode ? "1" : "0");
    for (const key of ["files", "timers"]) {
      const [sec] = _npW[key];
      if (sec) nbSetProp(sec, "hidden", true);
    }
    const secFilesEl = $("#np-sec-files"), secTimersEl = $("#np-sec-timers");
    const hideGlobalFilesTimers = todayMode;
    if (secFilesEl) nbSetProp(secFilesEl, "hidden", hideGlobalFilesTimers);
    if (secTimersEl) nbSetProp(secTimersEl, "hidden", hideGlobalFilesTimers);
    for (const [key, sec, moreBtn, total, titleKey] of [
      ["todos", npTodosSecEl, npTodosMoreEl, _npTodosTotal, "collie.todoCue"],
      ["plans", npSecPlansEl, npPlansMoreEl, plansTotal, "notes.morePlansTitle"],
      ["files", secFilesEl, $("#np-files-more"), filesTotal, "notes.moreFilesTitle"],
      ["timers", secTimersEl, $("#np-timers-more"), timersTotal, "notes.moreTimersTitle"],
    ]) {
      if (!sec) continue;
      const folded = key !== "todos" && notesFolded.has(key), refOpen = allOpen || notesRefExpanded.has(key), rem = _npRefExtras[key] || 0;
      nbSetCls(sec, "is-folded", folded);
      nbSetCls(sec, "is-ref-open", refOpen && !folded);
      if (key !== "todos") nbSetAttr(sec.querySelector?.(`[data-np-fold="${key}"]`), "aria-expanded", folded ? "false" : "true");
      if (key === "plans") {
        const showTree = !sec.hidden && refOpen && !folded;
        nbSetProp(npPlansListEl, "hidden", showTree);
        nbSetProp(npPlansTreeEl, "hidden", !showTree);
      }
      const txt = refOpen ? shrink : (key === "plans" && _npPlansMoreDoneOnly ? tx("notes.morePlansDone", "", { n: rem }) : `+${rem}`);
      const moreTitle = refOpen ? shrink : (key === "todos" ? tx("collie.todoCue") : tx(titleKey, "", { n: total }));
      syncNbFoldMore(sec, moreBtn, refOpen, sec.hidden || allOpen || folded || rem <= 0, txt, moreTitle, sec.hidden || folded || !refOpen);
    }
    if (npRefEl) {
      const allRefHidden = hideGlobalFilesTimers && !!npTodosSecEl?.hidden && !!npSecPlansEl?.hidden;
      nbSetProp(npRefEl, "hidden", allRefHidden);
    }
    scheduleNotebookScrollEdge();
  }
  function syncNotebookExpanded() {
    if (!notesPane) return;
    const drawer = isNotesDrawerMode(), exp = drawer || !!notesExpanded, topicMode = isNotebookTopicMode();
    const expSig = `${_npDomGen}|${drawer ? 1 : 0}|${exp ? 1 : 0}|${topicMode ? 1 : 0}|${sidePaneActiveMode}|${_npHasExtraThreads ? 1 : 0}|${_npHasExtraPins ? 1 : 0}|${curLang()}`;
    if (expSig === _lastNpExpandedSig) { syncNotebookRefSections(); return; }
    _lastNpExpandedSig = expSig;
    nbSetCls(notesPane, "is-expanded", exp);
    const nextExpAttr = exp ? "true" : "false";
    nbSetAttr(notesPane, "data-expanded", nextExpAttr);
    if (npHeadEl) {
      if (drawer) { if (npHeadEl.hasAttribute?.("title")) npHeadEl.removeAttribute?.("title"); else if (npHeadEl.title) npHeadEl.title = ""; }
      else nbSetProp(npHeadEl, "title", tx("notes.headTitle"));
    }
    if (npExpBtn) {
      if (drawer && document.activeElement === npExpBtn) npExpBtn.blur?.();
      nbSetProp(npExpBtn, "hidden", drawer);
      nbSetTabHidden(npExpBtn, drawer);
      if (!drawer) {
        const lbl = tx(exp ? "notes.shrink" : "notes.expand");
        if (npExpBtn._npExpIcon !== exp) { npExpBtn._npExpIcon = exp; npExpBtn.innerHTML = exp ? NP_ICON_SHRINK : NP_ICON_EXPAND; }
        nbSetProp(npExpBtn, "title", lbl);
        nbSetAttr(npExpBtn, "aria-label", lbl);
        nbSetAttr(npExpBtn, "aria-pressed", nextExpAttr);
      }
    }
    for (const el of npSecTasksEl?.querySelectorAll?.(".np-fold-more") || []) {
      if (el.closest?.(".np-wb-sec")) continue;
      if ("inert" in el) nbSetProp(el, "inert", !exp);
      nbSetAttr(el, "aria-hidden", exp ? "false" : "true");
    }
    syncSection1MorePills();
    for (const [id, active] of [["#np-threads-more", sidePaneActiveMode === "threads"], ["#np-pins-more", sidePaneActiveMode === "pins"]]) {
      const pill = $(id);
      if (pill) nbSetTabHidden(pill, !active || exp || pill.hidden);
    }
    renderNbTodos({ skipRefSync: true });
    syncNotebookRefSections();
  }
  function setNotesExpanded(next) {
    if (isNotesDrawerMode()) {
      syncNotebookExpanded();
      if (typeof renderNotebookPins === "function") renderNotebookPins();
      return;
    }
    const want = !!next;
    threadsExpanded = want;
    const changed = want !== notesExpanded;
    notesExpanded = want;
    if (changed) store.set("notesExpanded", want);
    if (!changed) {
      syncNotebookExpanded();
      if (typeof renderNotebookPins === "function") renderNotebookPins();
      return;
    }
    if (!want) {
      notesRefExpanded.clear();
      if (typeof notesWbExpanded !== "undefined") notesWbExpanded.clear();
    }
    runNotebookTransition(() => {
      if (typeof isNotebookTopicMode === "function" && isNotebookTopicMode() && typeof renderCollieThreadsMenu === "function") {
        invalidateCollieThreadsMenu({ keepDomSig: true });
        renderCollieThreadsMenu();
      }
      syncNotebookExpanded();
      if (typeof renderNotebookPins === "function") renderNotebookPins();
    }, { isCollapse: !want, resetScrollTop: true });
  }
  const runNbSecToggle = (fn, isCollapse, revealEl, revealCls = "is-np-reveal") => runNotebookTransition(() => { fn(); syncNotebookRefSections(); }, { isCollapse, revealEl, revealCls });
  function toggleNbWb(key) {
    if ((key !== "files" && key !== "timers") || isNotebookExpanded()) return;
    const open = !notesWbExpanded.has(key);
    runNbSecToggle(() => (open ? notesWbExpanded.add(key) : notesWbExpanded.delete(key)), !open, _npW[key][1]);
  }
  function toggleNbWbFold(key) {
    if (key !== "files" && key !== "timers") return;
    const isFiles = key === "files";
    const open = !(isFiles ? _npWbFilesOpen : _npWbTimersOpen);
    runNbSecToggle(() => {
      if (isFiles) { _npWbFilesOpen = open; store.set("notesWbFilesOpen", open); }
      else { _npWbTimersOpen = open; store.set("notesWbTimersOpen", open); }
    }, !open, open ? $(`#np-body-wb-${key}`) : null);
  }
  function toggleNotebookRefFold(key) {
    if (key === "todos" || !NOTES_REF_KEYS.includes(key)) return;
    const willFold = !notesFolded.has(key);
    runNbSecToggle(() => { willFold ? notesFolded.add(key) : notesFolded.delete(key); store.set("notesFold", [...notesFolded]); }, willFold, !willFold ? $(`#np-body-${key}`) : null);
  }
  function toggleNotebookRefExpand(key) {
    if (!NOTES_REF_KEYS.includes(key) || isNotebookExpanded()) return;
    const willOpen = !notesRefExpanded.has(key);
    runNbSecToggle(() => {
      if (key !== "todos") notesFolded.delete(key);
      willOpen ? notesRefExpanded.add(key) : notesRefExpanded.delete(key);
      if (key === "todos") renderNbTodos({ skipRefSync: true });
    }, !willOpen, key === "plans" ? (willOpen ? npPlansTreeEl : npPlansListEl) : (key === "todos" ? npTodosListEl : null), key === "plans" && !willOpen ? "is-gm-swap" : "is-np-reveal");
  }
  function renderNbTodos(opts = {}) {
    if (!npTodosSecEl || !npTodosListEl) return;
    let list = (sup.todos || []).filter((t) => t?.id && !optimisticallyResolved(t) && !(typeof isPendingChatDelete === "function" && isPendingChatDelete(t.id)));
    const topicCtx = nbTopicCtx();
    if (topicCtx.curRoot) {
      const tk = topicCtx.curTopicKey;
      list = nbPrioritize(list, (t) => (tk ? normalizeTopicKey(t.topic || "") === tk : !!(topicCtx.curRoots?.has(t.id))));
    }
    const open = isNotebookExpanded() || notesRefExpanded.has("todos");
    const shown = open ? list : list.slice(0, NOTES_COMPACT_TODOS);
    const extra = Math.max(0, list.length - NOTES_COMPACT_TODOS);
    const prevExtra = _npRefExtras.todos, prevHidden = !!npTodosSecEl.hidden;
    _npTodosTotal = list.length;
    _npRefExtras.todos = extra;
    const nextHidden = !list.length;
    if (npTodosSecEl.hidden !== nextHidden) npTodosSecEl.hidden = nextHidden;
    const sig = `${curLang()}|${open ? 1 : 0}|${extra}|` + shown.map((t) => `${t.id}:${t.remind_at || ""}:${t.at || ""}:${t.summary || ""}`).join("|");
    if (sig !== _npTodosSig) {
      _npTodosSig = sig;
      const mark = esc(tx("collie.markHandled"));
      npTodosListEl.innerHTML = shown.map((t) => {
        const cue = t.remind_at ? formatNotebookTimerClock(t.remind_at) : sepTime(t.at);
        return `<li class="np-todo"><button type="button" class="np-todo-ck" data-dismiss="${esc(t.id)}" title="${mark}" aria-label="${mark}"><svg class="np-ring" viewBox="0 0 12 12" aria-hidden="true"><circle class="np-ring-tr" cx="6" cy="6" r="4.75"/><path class="np-todo-tick" d="M3.8 6.1l1.5 1.5 2.9-3"/></svg></button><button type="button" class="np-plan-row" data-goto-pending="${esc(t.id)}" title="${esc(t.summary)}"><span class="np-plan-main"><span class="np-plan-title">${esc(t.summary)}</span><span class="np-plan-cue${t.remind_at ? " is-at" : ""}">${esc(cue)}</span></span></button></li>`;
      }).join("");
    }
    if (!opts.skipRefSync && (prevHidden !== nextHidden || prevExtra !== extra || !nextHidden)) {
      syncNotebookRefSections();
    }
  }
  function pickCompactGoals(allPlans, limit = NOTES_COMPACT_PLANS) {
    const doing = [], ready = [], confirm = [], waiting = [];
    for (const p of allPlans) {
      if (!p) continue;
      if (p.status === "doing" || p.state === "doing") doing.push(p);
      else if (p.status !== "done") (p.state === "ready" ? ready : p.state === "confirm" ? confirm : waiting).push(p);
    }
    const active = [...doing, ...ready, ...confirm, ...waiting];
    return (active.length ? active : allPlans).slice(0, limit);
  }
  function planProgress(p) {
    if (!p) return 0;
    if (p.status === "done" || p.state === "done") return 1;
    if (typeof p.progress === "number" && Number.isFinite(p.progress)) return Math.max(0, Math.min(1, p.progress));
    const txt = `${p.title || ""} ${p.detail || ""} ${p.trigger_detail || ""}`;
    const pm = /(\d{1,3})\s*%/.exec(txt);
    if (pm) return Math.max(0.08, Math.min(0.95, Number(pm[1]) / 100));
    const rm = /(?:已完成|完成|已读|达成|进度|done|completed)\D{0,4}(\d{1,3})\s*\/\s*(\d{1,3})/i.exec(txt) || /(\d{1,3})\s*\/\s*(\d{1,3})\s*(?:项|条|个|本|次|步)/.exec(txt);
    if (rm && Number(rm[2]) > 0 && Number(rm[1]) <= Number(rm[2])) return Math.max(0.08, Math.min(0.95, Number(rm[1]) / Number(rm[2])));
    return (p.status === "doing" || p.state === "doing") ? 0.55 : p.state === "ready" ? 0.3 : 0;
  }
  function planRingSVG(p) {
    if (p && (p.status === "done" || p.state === "done")) {
      return '<svg class="np-ring" viewBox="0 0 12 12" aria-hidden="true"><circle cx="6" cy="6" r="5.25" fill="var(--fg-3)" stroke="none"/><path d="M3.8 6.1l1.5 1.5 2.9-3" stroke="var(--bg)" stroke-width="1.4" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>';
    }
    const r = 4.75, c = 2 * Math.PI * r;
    return `<svg class="np-ring" viewBox="0 0 12 12" aria-hidden="true"><circle class="np-ring-tr" cx="6" cy="6" r="${r}"/><circle class="np-ring-fl" cx="6" cy="6" r="${r}" stroke-dasharray="${(c * planProgress(p)).toFixed(2)} ${c.toFixed(2)}"/></svg>`;
  }
  function planCueText(p) {
    if (!p) return "";
    if (p.trigger) return String(p.trigger);
    return p.status === "doing" ? tx("notes.planDoing") : p.status === "done" ? tx("notes.planDone") : p.state === "ready" ? tx("notes.planReady") : p.state === "confirm" ? tx("notes.planConfirm") : "";
  }
  function setThreadsExpanded(next) { setNotesExpanded(next); }
  function renderNotebook(opts = {}) {
    clearNotesIdlePreRender();
    if (!notesPane) return;
    const coldLoading = isNotebookColdLoading();
    const data = notebookData || { date: "", tasks: [], plans: [], okr: null, artifacts: [], timers: [] };
    const lang = curLang();
    const loadTag = coldLoading ? "L" : "R";
    const topicCtx = nbTopicCtx(), topicMode = isNotebookTopicMode(), tmBit = topicMode ? 1 : 0;
    const baseTopicSig = topicCtx.curRoot ? `${tmBit}|${topicCtx.curRoots ? [...topicCtx.curRoots].sort().join(",") : ""}|${topicCtx.curTopicKey}` : `${tmBit}`;
    const filesTopicSig = topicCtx.curRoot ? `${baseTopicSig}|${topicCtx.detailArts ? notebookArtifactsFingerprint({ artifacts: topicCtx.detailArts }) : ""}` : baseTopicSig;
    const timersTopicSig = topicCtx.curRoot ? `${baseTopicSig}|${topicCtx.waitingNextMs}|${topicCtx.curWorkers ? [...topicCtx.curWorkers].sort().join(",") : ""}` : baseTopicSig;
    const plansTopicSig = topicMode && topicCtx.curTopicKey ? `1|${topicCtx.curTopicKey}` : "0";
    const dateSig = `${lang}|${loadTag}|${data.date || ""}`;
    const tasksSig = `${loadTag}|${notebookTasksFingerprint(data)}`;
    const plansSig = `${lang}|${loadTag}|${plansTopicSig}|${notebookPlansFingerprint(data)}`;
    const filesSig = `${lang}|${loadTag}|${filesTopicSig}|${notebookArtifactsFingerprint(data)}`;
    const timersSig = `${lang}|${loadTag}|${timersTopicSig}|${notebookTimersFingerprint(data)}`;
    const renderKey = `${dateSig}\x1f${tasksSig}\x1f${plansSig}\x1f${filesSig}\x1f${timersSig}`;
    const forceAll = !_lastNotebookRenderKey;
    const tasksChanged = !opts.skipTasks && (forceAll || tasksSig !== _lastNbTasksKey || !!opts.forceTasksRender);
    if (!forceAll && renderKey === _lastNotebookRenderKey && !opts.forceTasksRender) {
      notesPane.classList.toggle("is-np-loading", coldLoading);
      if (npRefEl) npRefEl.setAttribute("aria-busy", coldLoading ? "true" : "false");
      if (!coldLoading) clearNotebookColdHydrating(true);
      if (!opts.skipSyncExpanded) syncNotebookExpanded();
      return;
    }

    const prevColdLoading = _lastNbColdLoading;
    const dateChanged = forceAll || dateSig !== _lastNbDateSig;
    const plansChanged = forceAll || plansSig !== _lastNbPlansSig;
    const filesChanged = forceAll || filesSig !== _lastNbFilesSig;
    const timersChanged = forceAll || timersSig !== _lastNbTimersSig;

    _lastNotebookRenderKey = renderKey;
    _lastNbColdLoading = coldLoading;
    _lastNbDateSig = dateSig;
    _lastNbTasksKey = tasksSig;
    _lastNbPlansSig = plansSig;
    _lastNbFilesSig = filesSig;
    _lastNbTimersSig = timersSig;

    const allPlans = Array.isArray(data.plans) ? data.plans : [];
    const okr = data.okr && typeof data.okr === "object" ? data.okr : null;
    const allFiles = Array.isArray(data.artifacts) ? data.artifacts : [];
    const allTimers = Array.isArray(data.timers) ? data.timers : [];

    const slideSettled = !notesPane._slideSettleAt || performance.now() >= notesPane._slideSettleAt - 16;
    const wantSmooth = !!opts.smooth && !opts.noMorph && !forceAll && notesOpen
      && !notesPane.classList.contains("is-hidden") && slideSettled && gmLive();
    const isColdReveal = prevColdLoading && !coldLoading;
    const wantColdReveal = wantSmooth && isColdReveal;
    const changedEls = [];
    const skelRowHTML = (wPct) => `<li class="np-skel-row" aria-hidden="true"><span class="np-skel-bar" style="--skel-w:${wPct}%"></span></li>`;

    const applyDom = () => {
      notesPane.classList.toggle("is-np-loading", coldLoading);
      if (npRefEl) npRefEl.setAttribute("aria-busy", coldLoading ? "true" : "false");
      if (dateChanged && npDateEl) {
        npDateEl.textContent = coldLoading && !data.date ? "" : formatNotebookDate(data.date);
      }
      if (tasksChanged && thPopList && typeof renderCollieThreadsMenu === "function") {
        const prevThHtml = wantColdReveal ? thPopList.innerHTML : "";
        renderCollieThreadsMenu();
        if (wantColdReveal && !coldLoading && sidePaneActiveMode === "threads" && thPopList.innerHTML !== prevThHtml) {
          changedEls.push(thPopList);
        }
      }

      if (plansChanged) {
        const wasPlansHidden = !!npSecPlansEl?.hidden;
        if (coldLoading) {
          if (npSecPlansEl) npSecPlansEl.hidden = true;
          _npPlansMoreDoneOnly = false;
          _npRefExtras.plans = 0;
          _npHasExtraPlans = false;
          if (npPlansCountEl) npPlansCountEl.textContent = "";
          if (npPlansListEl) npPlansListEl.innerHTML = "";
          if (npPlansGroupsEl) npPlansGroupsEl.innerHTML = "";
          if (npPlansFootEl) { npPlansFootEl.innerHTML = ""; npPlansFootEl.hidden = true; }
        } else {
          const rawObjs = Array.isArray(okr?.objectives) ? okr.objectives.filter((o) => o && Array.isArray(o.items) && o.items.length > 0) : [];
          const rankPlans = topicMode && topicCtx.curTopicKey.length >= 2, relPlan = (p) => nbPlanInTopic(p, topicCtx);
          const orderedPlans = rankPlans ? nbPrioritize(allPlans, relPlan) : allPlans;
          const baseGroups = rawObjs.length ? rawObjs : (orderedPlans.length ? [{ id: "obj-all", title: "", line: 0, items: orderedPlans }] : []);
          const planGroups = rankPlans
            ? nbPrioritize(baseGroups.map((g) => ({ ...g, items: nbPrioritize(g.items, relPlan) })), (g) => relPlan({ objective: g.title, title: g.title }) || g.items.some(relPlan))
            : baseGroups;
          const hasGoals = orderedPlans.length > 0;
          if (npSecPlansEl) npSecPlansEl.hidden = !hasGoals;
          const topPlans = hasGoals ? (rankPlans ? nbPrioritize(pickCompactGoals(orderedPlans, orderedPlans.length), relPlan).slice(0, NOTES_COMPACT_PLANS) : pickCompactGoals(orderedPlans, NOTES_COMPACT_PLANS)) : [];
          const activePlansCnt = hasGoals ? orderedPlans.filter((p) => p && p.status !== "done" && p.state !== "done").length : 0;
          const donePlansCnt = hasGoals ? Math.max(0, orderedPlans.length - activePlansCnt) : 0;
          const extraActivePlans = activePlansCnt > 0 ? Math.max(0, activePlansCnt - topPlans.length) : 0;
          _npPlansMoreDoneOnly = hasGoals && activePlansCnt > 0 && extraActivePlans === 0 && donePlansCnt > 0;
          _npRefExtras.plans = !hasGoals ? 0 : (activePlansCnt > 0 ? (extraActivePlans || donePlansCnt) : Math.max(0, orderedPlans.length - topPlans.length));
          _npHasExtraPlans = _npRefExtras.plans > 0;
          const okrFilePath = okr?.file_path || "", okrDoneFilePath = okr?.done_file_path || "";
          if (npPlansCountEl) {
            const cnt = activePlansCnt || orderedPlans.length;
            npPlansCountEl.textContent = hasGoals && cnt > 0 ? String(cnt) : "";
          }
          const planRowHTML = (p) => {
            const st = p.state || (p.status === "done" ? "done" : p.status === "doing" ? "doing" : "waiting");
            const rowCls = st === "ready" ? " is-ready" : st === "confirm" ? " is-confirm" : st === "done" ? " is-done" : st === "doing" ? " is-doing" : "";
            const cue = planCueText(p);
            const planTitle = stripNotebookInternalPrefix(p.title) || String(p.title || "");
            const planObj = stripNotebookInternalPrefix(p.objective) || String(p.objective || "");
            const fp = p.file_path || okrFilePath, lineNum = Number(p.line) > 0 ? String(Number(p.line)) : "";
            const aria = [planTitle, cue].filter(Boolean).join(" · "), tip = [planObj, planTitle, p.trigger_detail || p.detail || cue].filter(Boolean).join(" · ");
            return `<li><button type="button" class="np-plan-row${rowCls}" data-np-plan="${esc(p.id || "")}" data-np-file-path="${esc(fp)}" data-np-anchor-kind="item" data-np-anchor-title="${esc(p.title || "")}" data-np-anchor-obj="${esc(p.objective || "")}" data-np-anchor-line="${esc(lineNum)}" aria-label="${esc(aria)}" title="${esc(tip)}"><div class="np-plan-main">${planRingSVG(p)}<span class="np-plan-title">${esc(planTitle)}</span>${cue ? `<span class="np-plan-cue">${esc(cue)}</span>` : "<span></span>"}</div></button></li>`;
          };
          if (npPlansListEl) npPlansListEl.innerHTML = topPlans.length ? topPlans.map(planRowHTML).join("") : `<li class="np-empty">${esc(tx("notes.emptyPlans"))}</li>`;
          if (npPlansGroupsEl) {
            npPlansGroupsEl.innerHTML = planGroups.map((g) => {
              const objLine = Number(g.line) > 0 ? String(Number(g.line)) : "", objFp = okrFilePath || g.items?.[0]?.file_path || "";
              const objTitle = stripNotebookInternalPrefix(g.title) || String(g.title || "");
              const cntSpan = `<span class="np-okr-obj-cnt">${g.items.filter((it) => it && (it.status === "done" || it.state === "done")).length}/${g.items.length}</span>`;
              const headHtml = objTitle
                ? (objFp
                  ? `<h4 class="np-okr-obj"><button type="button" class="np-okr-obj-btn" data-np-okr-obj="${esc(g.id || "")}" data-np-file-path="${esc(objFp)}" data-np-anchor-kind="heading" data-np-anchor-title="${esc(g.title)}" data-np-anchor-line="${esc(objLine)}" title="${esc(objTitle)}"><span class="np-okr-obj-txt">${esc(objTitle)}</span>${cntSpan}</button></h4>`
                  : `<h4 class="np-okr-obj" title="${esc(objTitle)}"><span class="np-okr-obj-txt">${esc(objTitle)}</span>${cntSpan}</h4>`)
                : "";
              return `<div class="np-okr-group">${headHtml}<ul class="np-list" role="list">${g.items.map(planRowHTML).join("")}</ul></div>`;
            }).join("");
          }
          if (npPlansFootEl) {
            if (okr?.exists && okrFilePath) {
              const parts = [`<button type="button" class="np-plan-src-link" data-np-okr-open data-np-file-path="${esc(okrFilePath)}" title="${esc(okrFilePath)}">${esc(tx("notes.plansFile"))}</button>`];
              if (okr.done_exists && okrDoneFilePath) parts.push(`<span class="np-plan-foot-sep" aria-hidden="true">·</span><button type="button" class="np-plan-src-link" data-np-okr-open data-np-file-path="${esc(okrDoneFilePath)}" title="${esc(okrDoneFilePath)}">${esc(tx("notes.plansArchive"))} okr-done.md</button>`);
              npPlansFootEl.innerHTML = parts.join(""); npPlansFootEl.hidden = false;
            } else { npPlansFootEl.innerHTML = ""; npPlansFootEl.hidden = true; }
          }
          if (wantColdReveal && hasGoals && npSecPlansEl && !notesFolded.has("plans")) {
            changedEls.push(wasPlansHidden ? npSecPlansEl : ((isNotebookExpanded() || notesRefExpanded.has("plans")) ? npPlansGroupsEl : npPlansListEl));
          }
        }
      }

      const renderRefList = (listEl, rows, limit, rowFn, emptyKey) => {
        if (!listEl) return;
        const extra = rows.slice(limit);
        listEl.innerHTML = rows.length
          ? rows.slice(0, limit).map(rowFn).join("") + (extra.length ? `<li class="np-fold np-fold-more" style="--stagger: 45ms"><div class="np-fold-inner"><ul class="np-list">${extra.map(rowFn).join("")}</ul></div></li>` : "")
          : `<li class="np-empty">${esc(tx(emptyKey))}</li>`;
      };
      const curTag = `<span class="np-cur-tag">${esc(tx("notes.thisTopicTag"))}</span>`;
      const syncWbList = (key, items, limit, rowFn, emptyKey) => {
        const [el, listEl, cntEl] = _npW[key], n = items ? items.length : 0;
        _npWbTotals[key] = n;
        _npWbExtras[key] = Math.max(0, n - limit);
        if (el) el.hidden = n === 0;
        if (cntEl) cntEl.textContent = n ? String(n) : "";
        if (listEl) { if (n) renderRefList(listEl, items, limit, rowFn, emptyKey); else listEl.innerHTML = ""; }
      };

      if (filesChanged) {
        const filesCntEl = $("#np-files-count"), filesListEl = $("#np-files-list");
        const makeFileRowHTML = (f, scoped) => {
          const isLink = f.kind === "link" && /^https?:\/\//i.test(String(f.url || ""));
          const ext = String(f.ext || (isLink ? "link" : "")).toLowerCase(), ts = toValidTs(f.at);
          const dayLbl = ts ? formatSubtleDayLabel(ts, { hideToday: true }) : "", timeTxt = ts ? (dayLbl ? `${dayLbl} ${hhmm(ts)}` : hhmm(ts)) : "";
          const topicLbl = cleanNotebookTitle(f.topic || "");
          const sub = [scoped ? ((f.title && f.name && f.title !== f.name) ? f.name : "") : (topicLbl || f.name), timeTxt].filter(Boolean).join(" · ");
          const subHtml = sub ? `<div class="np-fold" style="--stagger: 25ms"><div class="np-fold-inner"><div class="np-file-sub">${esc(sub)}</div></div></div>` : "";
          const isCur = !scoped && nbArtInTopic(f, topicCtx), curCls = isCur ? " is-cur" : "";
          const metaAttrs = `${f.root_id ? ` data-np-root="${esc(f.root_id)}"` : ""}${topicLbl ? ` data-np-topic="${esc(topicLbl)}"` : ""}`;
          const ico = isLink ? '<svg class="np-file-ico is-link" viewBox="0 0 24 24" aria-hidden="true"><path d="M7 17L17 7M9 7h8v8"/></svg>' : '<svg class="np-file-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg>';
          const extCls = isLink ? " is-link" : (ext === "html" || ext === "htm" ? " is-html" : "");
          const badge = isLink ? `${(ext || "link").toUpperCase()} ↗` : ext.toUpperCase();
          const inner = `<div class="np-file-main">${ico}<span class="np-file-title">${esc(f.title || f.name)}</span><span class="np-file-tail">${isCur ? curTag : ""}<span class="np-file-ext${extCls}">${esc(badge)}</span></span></div>${subHtml}`;
          return isLink
            ? `<li><a class="np-file is-link${curCls}" href="${esc(f.url)}" target="_blank" rel="noopener noreferrer" data-np-link="${esc(f.url)}"${metaAttrs} title="${esc([f.title || f.name, f.name, timeTxt].filter(Boolean).join(" · "))}">${inner}</a></li>`
            : `<li><button type="button" class="np-file${curCls}" data-np-file="${esc(f.path)}"${metaAttrs} title="${esc(f.path)}">${inner}</button></li>`;
        };
        if (coldLoading) {
          _npFilesTotal = 0;
          _npRefExtras.files = 0;
          if (filesCntEl) filesCntEl.textContent = "";
          if (filesListEl) filesListEl.innerHTML = skelRowHTML(66);
          syncWbList("files", null, NB_WB_FILES);
        } else {
          let orderedFiles = allFiles;
          if (topicCtx.curRoot) {
            const topicArts = nbTopicArts(allFiles, topicCtx);
            if (topicArts.length) {
              const seen = new Set(topicArts.map((f) => nbArtKey(f)).filter(Boolean));
              orderedFiles = topicArts.concat(allFiles.filter((f) => {
                const k = nbArtKey(f);
                return !(k && seen.has(k)) && !nbArtInTopic(f, topicCtx);
              }));
            }
          }
          _npFilesTotal = orderedFiles.length;
          _npRefExtras.files = Math.max(0, orderedFiles.length - NOTES_COMPACT_FILES);
          if (filesCntEl) filesCntEl.textContent = orderedFiles.length ? String(orderedFiles.length) : "";
          renderRefList(filesListEl, orderedFiles, NOTES_COMPACT_FILES, (f) => makeFileRowHTML(f, false), "notes.emptyFiles");
          syncWbList("files", null, NB_WB_FILES);
          if (wantColdReveal && filesListEl && !notesFolded.has("files")) changedEls.push(filesListEl);
        }
      }

      if (timersChanged) {
        const timersCntEl = $("#np-timers-count"), timersListEl = $("#np-timers-list");
        const makeTimerRowHTML = (tm, scoped) => {
          const clk = formatNotebookTimerClock(tm.next_run), freq = formatNotebookTimerFreq(tm.spec), isCur = !scoped && nbTimerInTopic(tm, topicCtx);
          const tip = tx("notes.timerOpenTitle", "", { text: tm.text || "" }), tpAttr = tm.topic ? ` data-np-timer-topic="${esc(cleanNotebookTitle(tm.topic))}"` : "";
          const tail = isCur ? `<span class="np-timer-tail">${curTag}${freq ? `<span class="np-timer-freq">${esc(freq)}</span>` : ""}</span>` : (freq ? `<span class="np-timer-freq">${esc(freq)}</span>` : "<span></span>");
          return `<li><button type="button" class="np-timer np-timer-btn${isCur ? " is-cur" : ""}" data-np-timer="${esc(tm.id || "")}" data-np-timer-spec="${esc(tm.spec || "")}" data-np-timer-text="${esc(tm.text || "")}" data-np-timer-next="${esc(tm.next_run || "")}"${tpAttr} title="${esc(tip)}"><span class="np-timer-at">${esc(clk)}</span><span class="np-timer-txt">${esc(tm.text)}</span>${tail}</button></li>`;
        };
        if (coldLoading) {
          _npRefExtras.timers = 0;
          if (timersCntEl) timersCntEl.textContent = "";
          if (timersListEl) timersListEl.innerHTML = skelRowHTML(54);
          syncWbList("timers", null, NB_WB_TIMERS);
        } else {
          const orderedTimers = topicCtx.curRoot ? nbPrioritize(allTimers, (tm) => nbTimerInTopic(tm, topicCtx)) : allTimers;
          _npRefExtras.timers = Math.max(0, orderedTimers.length - NOTES_COMPACT_TIMERS);
          if (timersCntEl) timersCntEl.textContent = orderedTimers.length ? String(orderedTimers.length) : "";
          renderRefList(timersListEl, orderedTimers, NOTES_COMPACT_TIMERS, (tm) => makeTimerRowHTML(tm, false), "notes.emptyTimers");
          syncWbList("timers", null, NB_WB_TIMERS);
          if (wantColdReveal && timersListEl && !notesFolded.has("timers")) changedEls.push(timersListEl);
        }
      }

      if (plansChanged || filesChanged || timersChanged) _npDomGen++;
      if (!opts.skipSyncExpanded) syncNotebookExpanded();
      else syncNotebookRefSections();
    };

    const doneSilent = (wantSmooth && !isColdReveal) ? gmNotes() : null;
    _inNotebookColdReveal = isColdReveal;
    _inNotebookSilentUpdate = !!doneSilent;
    try { applyDom(); } finally {
      _inNotebookColdReveal = false;
      _inNotebookSilentUpdate = false;
    }
    if (doneSilent) doneSilent();
    if (!coldLoading) clearNotebookColdHydrating(true);
    if (wantColdReveal) for (const el of changedEls) if (el && !el.hidden) gmIn(el, "is-np-reveal");
  }

  let _noNotesAnimRAF = 0, _notesClosingTimer = 0, _notesCloseOnEnd = null;
  let _notesSlotTimer = 0, _notesSlotOnEnd = null, _notesSlotPhase = "";
  const NOTES_SLOT_CLASSES = ["is-slot-exit-right", "is-slot-exit-left", "is-slot-enter-left", "is-slot-enter-right", "is-slot-delayed", "is-slot-direct"];
  function clearNotesSlotMotion() {
    if (_notesSlotTimer) { clearTimeout(_notesSlotTimer); _notesSlotTimer = 0; }
    if (_notesSlotOnEnd && notesPane) {
      notesPane.removeEventListener?.("animationend", _notesSlotOnEnd);
      notesPane.removeEventListener?.("animationcancel", _notesSlotOnEnd);
      _notesSlotOnEnd = null;
    }
    _notesSlotPhase = "";
    if (notesPane) {
      notesPane.classList?.remove(...NOTES_SLOT_CLASSES);
      notesPane.style?.removeProperty?.("--np-exit-dx");
    }
  }
  function computeLeftNotesExitDx(sideShiftDx = 0) {
    const prevDrawerW = isDesktopDrawerViewport() ? (_lastDrawerW || drawerDefaultW(SIDE_RAIL_W)) : 0;
    const prevStageW = Math.max(320, vpWidth() - SIDE_RAIL_W - prevDrawerW);
    const prevLeft = computeLeftNotesGutter(prevStageW, currentColW());
    return sideShiftDx + (prevLeft - 16);
  }
  function playNotesSlotMotion(kind, opts = {}) {
    if (!notesPane) return;
    const prevPhase = _notesSlotPhase;
    clearNotesSlotMotion();
    const reduced = vpReducedMotion();
    if (reduced || !isWideNotesViewport()) return;
    const startEnter = (targetSide, delayed = false) => {
      if (!notesPane || notesPane.classList.contains("is-hidden")) { clearNotesSlotMotion(); return; }
      const enterCls = targetSide === "left" ? "is-slot-enter-left" : "is-slot-enter-right";
      const animName = targetSide === "left" ? "np-slot-enter-left" : "np-slot-enter-right";
      _notesSlotPhase = targetSide === "left" ? "enter-left" : "enter-right";
      notesPane.classList.add(enterCls);
      if (delayed) notesPane.classList.add("is-slot-delayed");
      const done = (ev) => {
        if (ev && ev.target !== notesPane) return;
        if (ev && ev.animationName && ev.animationName !== animName) return;
        clearNotesSlotMotion();
      };
      _notesSlotOnEnd = done;
      notesPane.addEventListener?.("animationend", done);
      notesPane.addEventListener?.("animationcancel", done);
      _notesSlotTimer = setTimeout(done, delayed ? 370 : 280);
    };
    if (kind === "enter-left" || kind === "enter-right") {
      startEnter(kind === "enter-left" ? "left" : "right", !!opts.delayed);
      return;
    }
    if (kind === "to-right" && prevPhase === "exit-right") { startEnter("right", false); return; }
    if (kind === "to-left" && prevPhase === "exit-left") { startEnter("left", false); return; }
    const isDirectLeftHide = kind === "hide-left-direct";
    const exitLeft = kind === "to-right" || kind === "hide-left" || isDirectLeftHide;
    const exitCls = exitLeft ? "is-slot-exit-left" : "is-slot-exit-right";
    const exitAnim = exitLeft ? "np-slot-exit-left" : "np-slot-exit-right";
    _notesSlotPhase = exitLeft ? "exit-left" : "exit-right";
    if (exitLeft && typeof opts.exitDx === "number" && Math.abs(opts.exitDx) >= 0.5) {
      notesPane.style?.setProperty?.("--np-exit-dx", Math.round(opts.exitDx) + "px");
    }
    notesPane.classList.add(exitCls);
    if (isDirectLeftHide) notesPane.classList.add("is-slot-direct");
    const finishExit = (ev) => {
      if (ev && ev.target !== notesPane) return;
      if (ev && ev.animationName && ev.animationName !== exitAnim) return;
      clearNotesSlotMotion();
      if (kind === "to-left") startEnter("left", false);
      else if (kind === "to-right") startEnter("right", false);
    };
    _notesSlotOnEnd = finishExit;
    notesPane.addEventListener?.("animationend", finishExit);
    notesPane.addEventListener?.("animationcancel", finishExit);
    _notesSlotTimer = setTimeout(finishExit, isDirectLeftHide ? 210 : 115);
  }
  function clearNotesPendingTimers() {
    clearTimeout(_notesReturnAnimTimer); _notesReturnAnimTimer = 0;
    clearTimeout(_notesDeferredRenderTimer); _notesDeferredRenderTimer = 0;
  }
  function clearNotesDismissMotion(col = $("#v-collie")) {
    if (_notesClosingTimer) { clearTimeout(_notesClosingTimer); _notesClosingTimer = 0; }
    if (_notesCloseOnEnd && notesPane) {
      notesPane.removeEventListener?.("transitionend", _notesCloseOnEnd);
      notesPane.removeEventListener?.("transitioncancel", _notesCloseOnEnd);
      _notesCloseOnEnd = null;
    }
    col?.classList?.remove?.("is-notes-closing");
    for (const el of [notesPane, notesScrim]) { if (el) { el.classList?.remove?.("is-drag-dismissing"); clearSheetDismissMotion(el); } }
  }
  function isTodaySuppressingNotebook(opts = null) {
    return !!opts?.suppressForToday;
  }
  function syncNotebookVisibility(opts = {}) {
    const col = $("#v-collie");
    if (!col || !notesPane) return;
    const immediate = !!opts.immediate, appEl = $("#app");
    const hasRightDrawer = isAnyRightDrawerOpen();
    const wideNotes = isWideNotesViewport(), drawerMode = !wideNotes;
    const dropdownNotes = !wideNotes && isDropdownNotesViewport();
    const modalDrawerMode = drawerMode && !dropdownNotes;
    const notesLayoutMode = wideNotes ? "wide" : (dropdownNotes ? "dropdown" : "drawer");
    const blockedByDrawer = hasRightDrawer && !wideNotes;
    const blockedByPopover = wideNotes ? !!collieMenuOpen : hasTopRightOverlay();
    if (view !== "collie" && wideNotes) {
      stopNotebookTransition();
      sidePaneOverlay = ""; notesOpen = false;
      document.body?.classList?.toggle("collie-has-notes", false);
      if (sidebarAutoCollapsedByNotes && !isOverlaySidebarViewport()) {
        sidebarAutoCollapsedByNotes = false;
        if (sideCollapsed) setSideCollapsed(false, { skipPersist: true, immediate: true, fromNotebook: true });
      }
      return;
    }
    const prevMode = notesPane.getAttribute("data-side-mode") || sidePaneActiveMode;
    const drawerChanged = (_lastNotesDrawerMode !== null && _lastNotesDrawerMode !== drawerMode)
      || (_lastNotesLayoutMode !== null && _lastNotesLayoutMode !== notesLayoutMode);
    const wasHidden = notesPane.classList.contains("is-hidden"), hadNotes = col.classList.contains("has-notes");
    const wasNotesLeft = col.classList.contains("notes-left");
    let wantOpen = false, keepSlot = false;
    const suppressedByToday = isTodaySuppressingNotebook(opts);
    const hideNotesBtn = suppressedByToday && !narrow();
    const domSideCollapsed = !appEl || !!appEl.classList?.contains("side-collapsed");
    const overlaySide = isOverlaySidebarViewport();
    const sideExpandedNow = !overlaySide && (!sideCollapsed || !domSideCollapsed);
    if (view === "collie" && !blockedByDrawer && (!suppressedByToday || !wideNotes)) {
      if (wideNotes) {
        sidePaneOverlay = "";
        const allowDrawerNotes = !hasRightDrawer || !sideExpandedNow || (!opts.fromSidebar && drawerLeftSlot !== "sidebar");
        keepSlot = sidePanePref !== "none" && allowDrawerNotes && (!opts.fromDrawer || !hasRightDrawer || notesOpen || hadNotes);
        wantOpen = keepSlot && !blockedByPopover;
        if (sidePanePref !== "none") sidePaneActiveMode = normalizeNotesTab(sidePanePref);
      } else {
        if (blockedByPopover) sidePaneOverlay = "";
        wantOpen = keepSlot = !!sidePaneOverlay;
        if (sidePaneOverlay) sidePaneActiveMode = normalizeNotesTab(sidePaneOverlay);
      }
    } else sidePaneOverlay = "";
    const notesLeft = view === "collie" && wideNotes && hasRightDrawer && keepSlot;
    const wantLeftNotes = notesLeft && keepSlot;
    const autoCollapseSide = wantLeftNotes && sideExpandedNow && !opts.fromSidebar;
    const autoRestoreSide = !wantLeftNotes && sidebarAutoCollapsedByNotes && !opts.fromSidebar && !overlaySide;
    const btnHiddenChanged = !!notesBtn && (notesBtn.hidden !== hideNotesBtn);
    const stateUnchanged = (wasHidden === !wantOpen) && (hadNotes === keepSlot) && (wasNotesLeft === notesLeft), modeChanged = prevMode !== sidePaneActiveMode;
    if (stateUnchanged && !modeChanged && !drawerChanged && !btnHiddenChanged && !wantOpen && !opts.force && !autoRestoreSide) {
      if (_lastNotesDrawerMode === null) _lastNotesDrawerMode = drawerMode;
      if (_lastNotesLayoutMode === null) _lastNotesLayoutMode = notesLayoutMode;
      notesOpen = false;
      return;
    }
    const notesClassChanging = view === "collie" && !opts.skipScrollAnchor && !(opts.fromDrawer && opts.deferShift) && (wasNotesLeft !== notesLeft || autoCollapseSide || autoRestoreSide);
    if (notesClassChanging && !opts.fromDrawer && !opts.fromSidebar && collieLayoutLock) cancelCollieLayoutLock();
    const notesSc = notesClassChanging && !collieInitialAnchor && !activeJump ? viewScroller("collie") : null;
    const notesScrollSnap = notesSc && notesSc.clientHeight > 0
      ? (((opts.fromDrawer || opts.fromSidebar) && collieLayoutLock?.snap) || captureColliePos(notesSc, { pinScreen: true }))
      : null;
    if (autoCollapseSide) {
      sidebarAutoCollapsedByNotes = true;
      setSideCollapsed(true, { skipPersist: true, immediate: !!opts.fromDrawer || immediate, fromNotebook: true, fromDrawer: !!opts.fromDrawer, deferShift: !!opts.deferShift, leftNotesDock: true });
    }
    if (autoRestoreSide) {
      sidebarAutoCollapsedByNotes = false;
      if ((opts.fromDrawer || opts.deferShift || immediate) && sideCollapsed) {
        setSideCollapsed(false, { skipPersist: true, immediate: true, fromNotebook: true, fromDrawer: !!opts.fromDrawer, deferShift: !!opts.deferShift });
      }
    }
    _lastNotesDrawerMode = drawerMode;
    _lastNotesLayoutMode = notesLayoutMode;
    if (!wantOpen) {
      if (dropdownNotes && typeof nbRenameState !== "undefined" && nbRenameState?.input) {
        const draftVal = String(nbRenameState.input.value ?? "");
        if (draftVal && draftVal !== String(nbRenameState.fromTopic || "")) {
          _nbDropdownRenameDraft = { rootId: nbRenameState.rootId, fromTopic: nbRenameState.fromTopic, value: draftVal };
        }
      }
      if (typeof cancelNotesTopicRename === "function") cancelNotesTopicRename({ skipRender: true, preserveDraft: dropdownNotes });
      if (typeof hideTopicMergeBar === "function") hideTopicMergeBar("notes");
    }
    const leftHidingAutoRestore = wideNotes && !drawerChanged && wasNotesLeft && !wasHidden && !wantOpen && !opts.fromSidebar && autoRestoreSide && !opts.fromDrawer && !opts.deferShift && !immediate;
    const hideImmediate = immediate || (autoRestoreSide && !wantOpen && !leftHidingAutoRestore);
    if (!wantOpen || hideImmediate || drawerChanged) stopNotebookTransition();
    const suppressAnim = hideImmediate && (!stateUnchanged || drawerChanged);
    if (suppressAnim) {
      col.classList.add("no-notes-anim");
      if (_noNotesAnimRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(_noNotesAnimRAF); _noNotesAnimRAF = 0; }
    }
    if (drawerChanged) {
      clearNotesPendingTimers();
      clearNotesDismissMotion(col);
      notesPane._pendingDismissMotion = null;
      notesPane.classList.remove("is-handoff-in", "is-return-in", "is-dragging", "is-sheet-spring");
      if (notesPane.style) notesPane.style.transform = "";
      if (notesScrim?.style) notesScrim.style.opacity = "";
      if (npBodyEl && !drawerMode && !notesExpanded) npBodyEl.scrollTop = 0;
    }
    const mode = normalizeNotesTab(sidePaneActiveMode);
    sidePaneActiveMode = mode;
    const sideChanged = autoCollapseSide || autoRestoreSide;
    const preSideW = (!sideChanged && typeof opts.sideW === "number" && opts.sideW >= 0)
      ? opts.sideW
      : (view === "collie" && !blockedByDrawer && keepSlot && wideNotes
          ? ((immediate || sideChanged) ? resolvedPostSideW(opts.sideW) : currentSideW())
          : -1);
    const dragMotion = notesPane._pendingDismissMotion || null;
    notesPane._pendingDismissMotion = null;
    const reducedMotion = vpReducedMotion();
    const slotSideSwapped = wideNotes && !drawerChanged && !wasHidden && wantOpen && (wasNotesLeft !== notesLeft);
    const leftHidingBySidebar = wideNotes && !drawerChanged && wasNotesLeft && !wasHidden && !wantOpen && !!opts.fromSidebar;
    const leftHidingDirect = wideNotes && !drawerChanged && wasNotesLeft && !wasHidden && !wantOpen && !opts.fromSidebar && (!autoRestoreSide || leftHidingAutoRestore);
    const leftEnteringWithSideCollapse = wideNotes && !drawerChanged && wasHidden && wantOpen && notesLeft && (!!opts.fromSideCollapseRecall || (autoCollapseSide && !opts.fromDrawer));
    const leftEnteringDirect = wideNotes && !drawerChanged && wasHidden && wantOpen && notesLeft && !leftEnteringWithSideCollapse;
    const preLeftExitDx = leftHidingDirect
      ? ((col.clientWidth > 0 ? (computeLeftNotesGutter(col.clientWidth, currentColW()) - 16) : computeLeftNotesExitDx(0))
          + (leftHidingAutoRestore ? (SIDE_RAIL_W - expandedSideW()) : 0))
      : 0;
    if (immediate || reducedMotion || drawerChanged || !wideNotes) clearNotesSlotMotion();
    if (!wantOpen) {
      const ae = document.activeElement;
      if (ae && notesPane.contains?.(ae) && typeof ae.blur === "function") ae.blur();
    }
    const hideOpenBtn = wantOpen && !dropdownNotes;
    if ((hideOpenBtn || hideNotesBtn) && notesBtn && document.activeElement === notesBtn && typeof notesBtn.blur === "function") notesBtn.blur();
    notesOpen = wantOpen;
    if (wasNotesLeft !== notesLeft) col.classList.toggle("notes-left", notesLeft);
    if (hadNotes !== keepSlot) col.classList.toggle("has-notes", keepSlot);
    if (dropdownNotes) {
      if (wantOpen) positionNotesDropdown();
    } else {
      clearNotesDropdownPos();
    }
    const shiftMode = view === "collie" && !hasRightDrawer && keepSlot ? "notes" : "none";
    if (opts.deferShift) {
      _collieShiftMode = shiftMode;
      _collieShiftTarget = shiftMode === "notes" && wideNotes ? computeCollieShiftPx(280, preSideW) : 0;
    } else syncCollieLeftShift(shiftMode, { immediate: immediate || view !== "collie" || hasRightDrawer, sideW: preSideW });
    if (notesScrollSnap) {
      applyColliePos(notesSc, notesScrollSnap);
      syncCollieResizeBaseline();
    }
    if (keepSlot || wideNotes || dropdownNotes || immediate || reducedMotion) {
      if (col.classList.contains("is-notes-closing") || _notesClosingTimer || _notesCloseOnEnd) {
        clearNotesDismissMotion(col);
      }
    } else if ((hadNotes || !wasHidden) && !keepSlot && !wideNotes) {
      clearNotesDismissMotion(col);
      col.classList.add("is-notes-closing");
      if (dragMotion) {
        notesPane.classList.add("is-drag-dismissing");
        if (notesScrim) notesScrim.classList.add("is-drag-dismissing");
        applySheetDismissMotion(notesPane, notesScrim, dragMotion);
      }
      const closeMs = dragMotion ? dragMotion.durationMs : (vpWidth() <= 760 ? 200 : 195);
      const settleClose = (ev) => {
        if (ev && ev.target !== notesPane) return;
        if (ev && ev.propertyName && ev.propertyName !== "transform") return;
        clearNotesDismissMotion(col);
        clearSheetWillChange(notesPane);
        if (notesScrim) clearSheetWillChange(notesScrim);
      };
      _notesCloseOnEnd = settleClose;
      notesPane.addEventListener?.("transitionend", settleClose);
      _notesClosingTimer = setTimeout(settleClose, closeMs + 60);
    }
    const wantBodyNotes = keepSlot && wideNotes;
    if (document.body?.classList?.contains("collie-has-notes") !== wantBodyNotes) {
      document.body?.classList?.toggle("collie-has-notes", wantBodyNotes);
      if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
    }
    if (wasHidden !== !wantOpen) {
      const openSettleMs = opts.fromDrawerClose ? 430 : (wideNotes ? 280 : (dropdownNotes ? 200 : 370));
      notesPane._slideSettleAt = (!immediate && wantOpen) ? performance.now() + openSettleMs : 0;
      if (immediate || reducedMotion) { clearSheetWillChange(notesPane); if (notesScrim) clearSheetWillChange(notesScrim); }
      else if (wideNotes || dropdownNotes) {
        promoteSheetWillChange(notesPane, "transform, opacity", wantOpen ? (dropdownNotes ? 210 : 280) : (dropdownNotes ? 160 : 220));
      } else if (vpWidth() <= 760 || !wantOpen) {
        const wcMs = !wantOpen ? ((dragMotion ? dragMotion.durationMs : (vpWidth() <= 760 ? 200 : 195)) + 60) : 300;
        promoteSheetWillChange(notesPane, "transform", wcMs);
        if (notesScrim) promoteSheetWillChange(notesScrim, "opacity", wcMs);
      }
      notesPane.classList.toggle("is-handoff-in", !!(wantOpen && opts.fromDrawerClose && !immediate));
      notesPane.classList.toggle("is-hidden", !wantOpen);
      if (!wantOpen) { clearNotesPendingTimers(); clearNotebookColdHydrating(false); notesPane.classList.remove("is-return-in"); }
    } else if (!wantOpen) {
      notesPane._slideSettleAt = 0; clearNotesPendingTimers(); clearNotebookColdHydrating(false); notesPane.classList.remove("is-handoff-in", "is-return-in");
    }
    if (!immediate && !reducedMotion && !suppressAnim) {
      if (slotSideSwapped) {
        notesPane.classList.remove("is-handoff-in", "is-return-in");
        notesPane._slideSettleAt = performance.now() + 380;
        playNotesSlotMotion(notesLeft ? "to-left" : "to-right", { exitDx: !notesLeft ? computeLeftNotesExitDx(autoRestoreSide ? (SIDE_RAIL_W - expandedSideW()) : 0) : 0 });
      } else if (leftHidingBySidebar) {
        playNotesSlotMotion("hide-left", { exitDx: computeLeftNotesExitDx(typeof opts.sideExitDx === "number" ? opts.sideExitDx : (SIDE_RAIL_W - expandedSideW())) });
      } else if (leftHidingDirect) {
        playNotesSlotMotion("hide-left-direct", { exitDx: preLeftExitDx });
      } else if (leftEnteringWithSideCollapse) {
        notesPane.classList.remove("is-handoff-in");
        notesPane._slideSettleAt = performance.now() + 380;
        playNotesSlotMotion("enter-left", { delayed: true });
      } else if (leftEnteringDirect) {
        notesPane.classList.remove("is-handoff-in");
        notesPane._slideSettleAt = performance.now() + 280;
        playNotesSlotMotion("enter-left", { delayed: false });
      } else if (wasHidden !== !wantOpen) {
        clearNotesSlotMotion();
      }
    }
    notesPane.setAttribute("data-side-mode", mode);
    notesPane.setAttribute("aria-label", tx(mode === "pins" ? "notes.titlePins" : "notes.titleThreads"));
    notesPane.setAttribute("aria-hidden", wantOpen ? "false" : "true");
    if ("inert" in notesPane) notesPane.inert = !wantOpen;
    if (modalDrawerMode && wantOpen) {
      notesPane.setAttribute("role", "dialog");
      notesPane.setAttribute("aria-modal", "true");
    } else {
      notesPane.removeAttribute?.("role");
      notesPane.removeAttribute?.("aria-modal");
    }
    const tabMap = { threads: ["np-tab-threads", npTabThreadsBtn, npPanelThreadsEl], pins: ["np-tab-pins", npTabPinsBtn, npPanelPinsEl] };
    npSecTasksEl?.setAttribute("aria-labelledby", tabMap[mode][0]);
    for (const k of NOTES_TABS) {
      const [, btn, panel] = tabMap[k];
      const on = k === mode;
      if (btn) { btn.classList.toggle("on", on); btn.setAttribute("aria-selected", on ? "true" : "false"); btn.tabIndex = on ? 0 : -1; }
      if (panel) panel.hidden = !on;
    }
    const swapDone = opts.animateModeSwap && !opts.skipSwapFlip && modeChanged && !wasHidden && !immediate && wantOpen && gmNotes();
    if (notesBtn) {
      notesBtn.hidden = hideNotesBtn;
      notesBtn.classList.toggle("on", wantOpen);
      notesBtn.classList.toggle("is-card-open", hideOpenBtn);
      notesBtn.setAttribute("aria-pressed", wantOpen ? "true" : "false");
      notesBtn.setAttribute("aria-expanded", wantOpen ? "true" : "false");
      notesBtn.setAttribute("aria-hidden", (hideOpenBtn || hideNotesBtn) ? "true" : "false");
      notesBtn.tabIndex = (hideOpenBtn || hideNotesBtn) ? -1 : 0;
    }
    if (wantOpen) {
      if (immediate && wideNotes && isNotebookColdLoading()) {
        notesPane.classList.add("is-np-cold-hydrating");
        if (_nbColdHydrateTimer) clearTimeout(_nbColdHydrateTimer);
        _nbColdHydrateTimer = setTimeout(() => clearNotebookColdHydrating(true), 450);
      } else if (!immediate) {
        clearNotebookColdHydrating(false);
      }
      if (wideNotes && !col.hidden && !col.classList.contains("is-parked") && (_lastCollieTopH <= 0 || drawerChanged)) scheduleCollieLayoutBatch({ topHeight: true });
      renderNotebook({ noMorph: true, skipSyncExpanded: true });
      if (mode === "threads") renderCollieThreadsMenu();
      if (typeof renderNotebookPins === "function") renderNotebookPins();
      if (dropdownNotes) {
        positionNotesDropdown();
        if (mode === "threads" && _nbDropdownRenameDraft && typeof startNotesTopicRename === "function" && typeof CSS?.escape === "function") {
          const draft = _nbDropdownRenameDraft;
          _nbDropdownRenameDraft = null;
          const renameBtn = thPopList?.querySelector?.(`.th-rename-btn[data-th-rename-root="${CSS.escape(draft.rootId)}"]`);
          if (renameBtn) startNotesTopicRename(renameBtn, { initialValue: draft.value });
        }
      }
      if (opts.animateModeSwap && modeChanged && !wasHidden && !immediate) {
        const incoming = tabMap[mode][2];
        for (const k of NOTES_TABS) if (k !== mode) tabMap[k][2]?.classList?.remove("is-mode-entering");
        if (incoming) {
          clearTimeout(_npModeAnimTimer);
          incoming.classList.remove("is-mode-entering"); void incoming.offsetWidth; incoming.classList.add("is-mode-entering");
          _npModeAnimTimer = setTimeout(() => { _npModeAnimTimer = 0; incoming.classList.remove("is-mode-entering"); }, 200);
        }
        if (swapDone) swapDone();
      }
    } else if (drawerChanged && typeof renderNotebookPins === "function") renderNotebookPins();
    syncNotebookExpanded();
    scheduleNotebookScrollEdge();
    if (hasRightDrawer) syncDrawerBackButtons();
    if (autoRestoreSide && sideCollapsed) {
      setSideCollapsed(false, { skipPersist: true, immediate, fromNotebook: true });
      if (notesScrollSnap) {
        applyColliePos(notesSc, notesScrollSnap);
        syncCollieResizeBaseline();
      }
    }
    if (!wantOpen && !wasHidden) flushPendingUnreadAnchor();
    if (suppressAnim) {
      if (typeof requestAnimationFrame === "function") {
        _noNotesAnimRAF = requestAnimationFrame(() => { _noNotesAnimRAF = requestAnimationFrame(() => { _noNotesAnimRAF = 0; col.classList.remove("no-notes-anim"); }); });
      } else col.classList.remove("no-notes-anim");
    }
  }
  function switchNotebookTab(nextTab) {
    const mode = normalizeNotesTab(nextTab);
    if (sidePaneActiveMode === mode && notesOpen) return;
    const shouldTransition = notesOpen && !notesPane?.classList?.contains("is-hidden");
    const run = () => {
      if (typeof cancelNotesTopicRename === "function") cancelNotesTopicRename({ skipRender: mode === "threads" });
      if (typeof hideTopicMergeBar === "function") hideTopicMergeBar("notes");
      sidePaneActiveMode = mode;
      if (isWideNotesViewport()) persistSidePanePref(mode);
      else sidePaneOverlay = mode;
      if (mode === "threads") {
        if (!notebookData) loadNotebook(false);
        const entries = allKnownEntries();
        renderCollieThreadsMenu(computeReplyThreads(entries), entries);
      }
      syncNotebookVisibility({ animateModeSwap: true, skipSwapFlip: true });
    };
    if (shouldTransition) runNotebookTransition(run, { resetScrollTop: true });
    else { run(); if (npBodyEl) npBodyEl.scrollTop = 0; scheduleNotebookScrollEdge(); }
  }
  let _notesDeferredRenderTimer = 0, _notesIdlePreRenderTimer = 0, _notesIdlePreRenderIdle = 0;
  function clearNotesIdlePreRender() {
    if (_notesIdlePreRenderTimer) { clearTimeout(_notesIdlePreRenderTimer); _notesIdlePreRenderTimer = 0; }
    if (_notesIdlePreRenderIdle && typeof cancelIdleCallback === "function") { cancelIdleCallback(_notesIdlePreRenderIdle); _notesIdlePreRenderIdle = 0; }
  }
  function scheduleNotesIdlePreRender() {
    clearNotesIdlePreRender();
    if (!notesPane || notesOpen || !notebookData || view !== "collie") return;
    const run = () => {
      clearNotesIdlePreRender();
      if (!notesOpen && notebookData && view === "collie") {
        renderNotebook({ noMorph: true });
        if (typeof renderCollieThreadsMenu === "function") renderCollieThreadsMenu();
        if (typeof renderNotebookPins === "function") renderNotebookPins();
      }
    };
    if (typeof requestIdleCallback === "function") _notesIdlePreRenderIdle = requestIdleCallback(run, { timeout: 220 });
    else _notesIdlePreRenderTimer = setTimeout(run, 120);
  }
  function loadNotebook(force = false) {
    if (_nbFetchPromise) {
      if (!force || (performance.now() - _nbFetchStartedAt) < 1200) return _nbFetchPromise;
    } else if (notebookFetching && !force) {
      return Promise.resolve();
    }
    const mySeq = ++_nbFetchSeq;
    const wasColdLoading = isNotebookColdLoading();
    notebookFetching = true;
    _nbInitialLoadArmed = false;
    _nbFetchStartedAt = performance.now();
    if (!notebookData) apiEtags.delete("notebook");
    const pinSeqBefore = _topicPinSeq;
    const p = (async () => {
      try {
        const r = await api("/api/super/notebook", { etagKey: "notebook" });
        if (mySeq !== _nbFetchSeq) return;
        if (r?._notModified) {
          _nbLastFetchedAt = performance.now();
          _nbLoadSettled = true;
          return;
        }
        if (r && typeof r === "object") {
          const prevData = notebookData;
          const prevBodySig = prevData ? notebookBodyFingerprint(prevData) : "";
          const nextBodySig = notebookBodyFingerprint(r);
          notebookData = r;
          _nbLastFetchedAt = performance.now();
          _nbLoadSettled = true;
          const bodyUnchanged = !!prevData && !wasColdLoading && !_lastNbColdLoading && nextBodySig === prevBodySig && !!_lastNotebookRenderKey;
          const canCheckPins = hasExplicitPinnedTopics(r) && _topicPinSeq === pinSeqBefore && !pinnedTopicsLocal.size && !_pinnedTopicsMigrating;
          const pinsUnchanged = !canCheckPins || (serverHasPinnedTopics && notebookPinnedTopicsSig(r.pinned_topics) === notebookPinnedTopicsSig(sup?.pinned_topics));
          if (bodyUnchanged && pinsUnchanged) return;
          const applyLoaded = () => {
            let pinsChanged = false;
            if (hasExplicitPinnedTopics(r) && _topicPinSeq === pinSeqBefore && !pinnedTopicsLocal.size && !_pinnedTopicsMigrating) {
              pinsChanged = reconcileNotebookPinnedTopics(r.pinned_topics, { skipRender: notesOpen }) === true;
            }
            if (notesOpen) {
              renderNotebook({ smooth: true, forceTasksRender: pinsChanged });
            }
          };
          const deferAfterSlide = (fn) => {
            const rem = notesPane?._slideSettleAt ? (notesPane._slideSettleAt - performance.now()) : 0;
            if (rem > 16) {
              clearTimeout(_notesDeferredRenderTimer);
              _notesDeferredRenderTimer = setTimeout(() => { _notesDeferredRenderTimer = 0; fn(); }, Math.min(420, Math.ceil(rem)));
            } else fn();
          };
          const syncPinsOffscreen = () => {
            if (hasExplicitPinnedTopics(r) && _topicPinSeq === pinSeqBefore && !pinnedTopicsLocal.size && !_pinnedTopicsMigrating) reconcileNotebookPinnedTopics(r.pinned_topics);
            scheduleNotesIdlePreRender();
          };
          if (notesOpen) deferAfterSlide(() => { if (notesOpen) applyLoaded(); });
          else if (typeof isLayoutGliding === "function" && isLayoutGliding()) {
            clearTimeout(_notesDeferredRenderTimer);
            _notesDeferredRenderTimer = setTimeout(() => {
              _notesDeferredRenderTimer = 0;
              if (notesOpen) deferAfterSlide(() => { if (notesOpen) applyLoaded(); });
              else syncPinsOffscreen();
            }, 340);
          } else syncPinsOffscreen();
        }
      } catch {
        if (mySeq === _nbFetchSeq) {
          _nbLoadSettled = true;
          notebookFetching = false;
          _nbInitialLoadArmed = false;
          if (!notebookData && notesOpen && _lastNbColdLoading) {
            const rem = notesPane?._slideSettleAt ? (notesPane._slideSettleAt - performance.now()) : 0;
            if (rem > 16) {
              clearTimeout(_notesDeferredRenderTimer);
              _notesDeferredRenderTimer = setTimeout(() => { _notesDeferredRenderTimer = 0; if (notesOpen && !notebookData) renderNotebook({ smooth: true }); }, Math.min(420, Math.ceil(rem)));
            } else renderNotebook({ smooth: true });
          }
        }
      } finally {
        if (mySeq === _nbFetchSeq) {
          notebookFetching = false;
          _nbInitialLoadArmed = false;
          _nbFetchPromise = null;
        }
      }
    })();
    _nbFetchPromise = p;
    return p;
  }
  const NB_RECENT_FETCH_SKIP_MS = 3000;
  function isNotebookRecentlyFetched() {
    const lastAt = Math.max(_nbFetchStartedAt, _nbLastFetchedAt);
    return !!(notebookData && lastAt > 0 && (performance.now() - lastAt) < NB_RECENT_FETCH_SKIP_MS);
  }
  function resetNotebookCacheState() {
    if (notebookRefreshTimer) { clearTimeout(notebookRefreshTimer); notebookRefreshTimer = 0; }
    if (_notesDeferredRenderTimer) { clearTimeout(_notesDeferredRenderTimer); _notesDeferredRenderTimer = 0; }
    if (_notesIdlePreRenderTimer) { clearTimeout(_notesIdlePreRenderTimer); _notesIdlePreRenderTimer = 0; }
    if (_notesIdlePreRenderIdle && typeof cancelIdleCallback === "function") {
      try { cancelIdleCallback(_notesIdlePreRenderIdle); } catch {}
    }
    _notesIdlePreRenderIdle = 0;
    _nbFetchSeq++;
    notebookData = null;
    notebookFetching = false;
    notebookLastRefreshSig = "";
    notebookRefreshPendingSigChanged = false;
    _nbLoadSettled = false;
    _nbInitialLoadArmed = false;
    _nbFetchPromise = null;
    _nbFetchStartedAt = 0;
    _nbLastFetchedAt = 0;
    apiEtags.delete("notebook");
  }
  function scheduleNotebookRefresh(sig = "") {
    if (!notesOpen) return;
    if (sig && sig === notebookLastRefreshSig && notebookData) return;
    const isInitialSig = !notebookLastRefreshSig;
    const sigChanged = !isInitialSig && !!sig && sig !== notebookLastRefreshSig;
    if (sig) notebookLastRefreshSig = sig;
    if (isInitialSig && (notebookFetching || isNotebookRecentlyFetched())) return;
    if (sigChanged) notebookRefreshPendingSigChanged = true;
    if (notebookRefreshTimer) return;
    notebookRefreshTimer = setTimeout(() => {
      notebookRefreshTimer = 0;
      const hadSigChanged = notebookRefreshPendingSigChanged;
      notebookRefreshPendingSigChanged = false;
      if (view !== "collie" || !notesOpen) return;
      if (!hadSigChanged && isNotebookRecentlyFetched()) return;
      loadNotebook(false);
    }, 2500);
  }
  function consumeMobileHomeNotesOrigin(opts = null) {
    const had = !!_mobHomeNotesOrigin;
    _mobHomeNotesOrigin = false;
    _pendingMobHomeNotesTab = "";
    const hadCls = !!document.body?.classList?.contains?.("is-mob-home-notes");
    if (hadCls) document.body.classList.remove("is-mob-home-notes");
    if ((had || hadCls) && opts?.ensureMain && view === "collie" && !activeThreadRoot && !(typeof todayViewActive !== "undefined" && todayViewActive)) {
      renderSuper({ noEnterAnim: true });
    }
    return had;
  }
  function openNotesSheetFromMobile(tab = "threads", opts = null) {
    closeAllColliePopovers();
    sidePaneOverlay = normalizeNotesTab(tab);
    syncNotebookVisibility(opts?.immediate ? { immediate: true } : undefined);
    loadNotebook(true);
  }
  function openFromNotebook(fn) {
    if (typeof consumeMobileHomeNotesOrigin === "function") consumeMobileHomeNotesOrigin({ ensureMain: true });
    const ret = captureNotesReturnTo();
    if (!isWideNotesViewport()) sidePaneOverlay = "";
    fn(ret);
  }
  notesBtn?.addEventListener("click", () => {
    if (view !== "collie" || isTodaySuppressingNotebook()) return;
    clearDrawerReturnStack({ syncHistory: true });
    if (notesOpen) {
      if (isWideNotesViewport()) persistSidePanePref("none");
      else sidePaneOverlay = "";
      syncNotebookVisibility();
      return;
    }
    closeAllColliePopovers();
    const targetMode = normalizeNotesTab(sidePaneActiveMode);
    if (isWideNotesViewport()) persistSidePanePref(targetMode);
    else sidePaneOverlay = targetMode;
    if (!notebookData) _nbInitialLoadArmed = true;
    const hadWorker = !!activeWorkerKey, hadFile = !!$("#app")?.classList?.contains("has-file");
    const keepRightDrawer = (hadWorker || hadFile) && isWideNotesViewport();
    if (keepRightDrawer) setDrawerLeftSlot("notes");
    if ((hadWorker || hadFile) && !keepRightDrawer) {
      if (targetMode === "threads") { const entries = allKnownEntries(); renderCollieThreadsMenu(computeReplyThreads(entries), entries); }
      if (hadWorker) closeWorkerDrawer({ dismissAll: true });
      if (hadFile) closeFilePane({ dismissAll: true });
    } else {
      if (targetMode === "threads") { const entries = allKnownEntries(); renderCollieThreadsMenu(computeReplyThreads(entries), entries); }
      syncNotebookVisibility();
    }
    loadNotebook(true);
  });
  const hideNotebookFromCard = (ev) => {
    ev?.stopPropagation?.();
    const retMobHome = !isWideNotesViewport() && typeof _mobHomeNotesOrigin !== "undefined" && !!_mobHomeNotesOrigin
      && view === "collie" && !activeThreadRoot && !(typeof todayViewActive !== "undefined" && todayViewActive);
    if (isWideNotesViewport()) persistSidePanePref("none");
    else sidePaneOverlay = "";
    syncNotebookVisibility(retMobHome ? { immediate: true } : undefined);
    if (retMobHome) {
      _mobHomeNotesOrigin = false;
      goBack();
    }
  };
  $("#np-close")?.addEventListener("click", hideNotebookFromCard);
  npExpBtn?.addEventListener("click", (ev) => { ev.preventDefault(); ev.stopPropagation(); setNotesExpanded(!notesExpanded); });
  notesScrim?.addEventListener("click", hideNotebookFromCard);
  bindDrawerSheetDrag(
    notesPane,
    notesScrim,
    [$("#np-handle"), npHeadEl],
    () => notesOpen && !isWideNotesViewport() && !isDropdownNotesViewport(),
    () => { fileNavStack = []; clearDrawerReturnStack({ syncHistory: true }); hideNotebookFromCard(); },
    { scrollAreas: [$("#np-body")] },
  );
  let _npPointerDownInside = false;
  document.addEventListener("pointerdown", (ev) => {
    _npPointerDownInside = !!(notesOpen && isDropdownNotesViewport() && ev.target?.closest?.("#notes-pane"));
  }, true);
  document.addEventListener("click", (ev) => {
    const downInside = _npPointerDownInside;
    _npPointerDownInside = false;
    if (!notesOpen || !isDropdownNotesViewport() || downInside) return;
    if (ev.target?.closest?.("#notes-pane, #open-notes-btn")) return;
    hideNotebookFromCard();
  }, true);
  for (const [k, btn] of [["threads", npTabThreadsBtn], ["pins", npTabPinsBtn]]) {
    btn?.addEventListener("click", (ev) => { ev.preventDefault(); ev.stopPropagation(); switchNotebookTab(k); });
  }
  npTabsEl?.addEventListener("keydown", (ev) => {
    if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(ev.key)) return;
    ev.preventDefault();
    const cur = NOTES_TABS.indexOf(normalizeNotesTab(sidePaneActiveMode));
    const nextTab = NOTES_TABS[ev.key === "Home" ? 0 : ev.key === "End" ? NOTES_TABS.length - 1 : (cur + (ev.key === "ArrowRight" ? 1 : -1) + NOTES_TABS.length) % NOTES_TABS.length];
    switchNotebookTab(nextTab);
    ({ threads: npTabThreadsBtn, pins: npTabPinsBtn })[nextTab]?.focus?.();
  });
  notesPane?.addEventListener("keydown", (ev) => {
    if ((ev.key !== "ArrowDown" && ev.key !== "ArrowUp") || ev.target?.matches?.("[role=tab], input, textarea")) return;
    const rowSel = ".th-pop-item, .th-wk-fold-btn, .th-wk-sub, .th-wk-toggle, .np-pin-row, .np-plan-row, .np-file, .np-timer-btn";
    const rows = [...(notesPane.querySelectorAll?.(rowSel) || [])].filter((el) => el.offsetParent !== null);
    if (!rows.length) return;
    const i = rows.indexOf(ev.target?.closest?.(rowSel));
    const next = rows[ev.key === "ArrowDown" ? Math.min(rows.length - 1, i + 1) : Math.max(0, i < 0 ? 0 : i - 1)];
    if (next) { ev.preventDefault(); next.focus?.(); }
  });
  npTodosListEl?.addEventListener("click", (ev) => {
    const go = ev.target.closest("[data-goto-pending]");
    if (go && !isWideNotesViewport()) {
      ev.preventDefault(); ev.stopPropagation();
      if (typeof consumeMobileHomeNotesOrigin === "function") consumeMobileHomeNotesOrigin({ ensureMain: true });
      DrawerShell.clearNotesOverlay({ force: true, sync: true });
      const id = go.dataset.gotoPending;
      const delay = (isDropdownNotesViewport() || (typeof prefersReducedMotion === "function" && prefersReducedMotion())) ? 0 : 180;
      if (delay > 0) setTimeout(() => jumpToEntry(id), delay);
      else jumpToEntry(id);
      return;
    }
    pqWrapClick(ev);
  });
  notesPane?.addEventListener("click", (ev) => {
    if (ev.target.closest("#np-close, #np-handle, #np-exp-btn, .topic-merge-hint, .th-inline-form, .np-pin-grp, .np-todo, [data-unpin], [data-goto-pin]")) return;
    const tabBtn = ev.target.closest("[data-np-tab]");
    if (tabBtn) { ev.preventDefault(); ev.stopPropagation(); switchNotebookTab(tabBtn.dataset.npTab); return; }
    if (ev.target.closest("#np-tabs, [data-th-pick], [data-th-rename], [data-th-pin], [data-th-continue], [data-th-wk-fold], [data-th-worker], [data-th-wk-more], [data-th-standalone-worker], [data-th-inactive-toggle], [data-th-search]")) return;
    const wbFoldBtn = ev.target.closest("[data-np-wb-fold]");
    if (wbFoldBtn) { ev.preventDefault(); ev.stopPropagation(); toggleNbWbFold(wbFoldBtn.dataset.npWbFold); return; }
    const wbMoreBtn = ev.target.closest("[data-np-wb-more]");
    if (wbMoreBtn) { ev.preventDefault(); ev.stopPropagation(); toggleNbWb(wbMoreBtn.dataset.npWbMore); return; }
    const foldBtn = ev.target.closest("[data-np-fold]");
    if (foldBtn) { ev.preventDefault(); ev.stopPropagation(); toggleNotebookRefFold(foldBtn.dataset.npFold); return; }
    const refMoreBtn = ev.target.closest("[data-np-ref-more]");
    if (refMoreBtn) { ev.preventDefault(); ev.stopPropagation(); toggleNotebookRefExpand(refMoreBtn.dataset.npRefMore); return; }
    const planBtn = ev.target.closest("[data-np-plan], [data-np-okr-obj], [data-np-okr-open]");
    if (planBtn) {
      ev.preventDefault(); ev.stopPropagation();
      const fp = planBtn.dataset.npFilePath || notebookData?.okr?.file_path || "";
      if (fp) {
        openFromNotebook((ret) => {
          const anchorTitle = String(planBtn.dataset.npAnchorTitle || "").trim(), anchorLine = Number(planBtn.dataset.npAnchorLine) || 0;
          const anchor = (anchorTitle || anchorLine > 0) ? { kind: String(planBtn.dataset.npAnchorKind || "").trim() || "item", title: anchorTitle, objective: String(planBtn.dataset.npAnchorObj || "").trim(), line: anchorLine } : null;
          const openOpts = {};
          if (ret) openOpts.returnTo = ret;
          if (anchor) openOpts.anchor = anchor;
          openFile(fp, Object.keys(openOpts).length ? openOpts : undefined);
        });
      }
      return;
    }
    const linkEl = ev.target.closest("[data-np-link]");
    if (linkEl) {
      ev.stopPropagation();
      return;
    }
    const fBtn = ev.target.closest("[data-np-file]");
    if (fBtn) {
      ev.preventDefault();
      const fp = fBtn.dataset.npFile;
      if (fp) {
        if (IMG_EXT.test(fp)) {
          const { items, index } = collectNotebookImageGallery(fp, fBtn.closest?.("#np-wb-files-list, #np-files-list") || $("#np-files-list"));
          if (items.length) openLightbox(items, index);
          return;
        }
        openFromNotebook((ret) => openFile(fp, ret ? { returnTo: ret } : undefined));
      }
      return;
    }
    const tmBtn = ev.target.closest("[data-np-timer]");
    if (tmBtn) {
      ev.preventDefault(); ev.stopPropagation();
      const tmId = String(tmBtn.dataset.npTimer || "").trim();
      if (!isWideNotesViewport()) {
        sidePaneOverlay = "";
        syncNotebookVisibility();
      }
      clearDrawerReturnStack({ syncHistory: false });
      pendingFocusTimerId = tmId;
      autoTab = "timers";
      store.set("autoTab", "timers");
      if (location.hash === "#/auto") openAuto();
      else {
        location.hash = "#/auto";
        if (view !== "auto") route();
      }
      return;
    }
    if (ev.target.closest("[data-np-expand]")) { ev.preventDefault(); ev.stopPropagation(); setNotesExpanded(true); return; }
    if (!isWideNotesViewport()) return;
    if (ev.target.closest("button, a, input, textarea, select, [role='button'], [role='tab'], .th-row-wrap, .np-pin-row")) return;
    const sel = window.getSelection?.();
    if (sel && !sel.isCollapsed && typeof notesPane.contains === "function" && notesPane.contains(sel.anchorNode)) return;
    ev.preventDefault();
    setNotesExpanded(!notesExpanded);
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key !== "Escape" || ev.defaultPrevented || ev.isComposing || ev.keyCode === 229) return;
    if (!notesOpen || superSearchOpen || document.querySelector("dialog[open]")) return;
    if (typeof isTopicRenameOrMergeActive === "function" && isTopicRenameOrMergeActive()) return;
    if (!isWideNotesViewport()) {
      ev.preventDefault();
      const wasDropdown = isDropdownNotesViewport();
      hideNotebookFromCard();
      if (wasDropdown) notesBtn?.focus?.({ preventScroll: true });
    }
    else if (notesExpanded && !activeThreadRoot) { ev.preventDefault(); setNotesExpanded(false); }
  });
  npBodyEl?.addEventListener("scroll", scheduleNotebookScrollEdge, { passive: true });
  if (typeof ResizeObserver === "function") {
    const collieTopEl = $("#v-collie .collie-top"), superCompEl = $("#super-composer");
    let _topRO = null, _compRO = false;
    const _flushChromeRO = (typeof rafThrottle === "function" ? rafThrottle : (fn) => fn)(() => {
      const t = _topRO, c = _compRO; _topRO = null; _compRO = false;
      if (isLayoutGliding() || isKbFlipActive() || isSheetTouchDragging() || (typeof isAnyMobileSheetAnimating === "function" && isAnyMobileSheetAnimating())) {
        if (t !== null) _topRO = t;
        if (c) _compRO = true;
        return;
      }
      if (t !== null) syncCollieTopHeight(t.h);
      if (c) syncSuperCompHeight();
    });
    _scheduleChromeRO = () => { _compRO = true; _flushChromeRO(); };
    if (collieTopEl) new ResizeObserver((entries) => {
      const e0 = entries?.[0], bbs = e0?.borderBoxSize?.[0];
      _topRO = { h: bbs?.blockSize || e0?.contentRect?.height || 0 };
      _flushChromeRO();
    }).observe(collieTopEl, { box: "border-box" });
    if (superCompEl) new ResizeObserver(() => {
      _compRO = true;
      _flushChromeRO();
    }).observe(superCompEl, { box: "border-box" });
    if (npBodyEl) {
      const npScrollRO = new ResizeObserver(() => {
        if (!isLayoutGliding() && !_npTrans && !_inNotebookTransition && !thPopList?._nbAnims) scheduleNotebookScrollEdge();
      });
      npScrollRO.observe(npBodyEl);
      if (npSecTasksEl) npScrollRO.observe(npSecTasksEl);
      if (npRefEl) npScrollRO.observe(npRefEl);
    }
  }
  _onSideExpandCloseNotebook = (opts = {}) => {
    if (view !== "collie" || !isWideNotesViewport() || !isAnyRightDrawerOpen() || isTodaySuppressingNotebook()) return;
    syncNotebookVisibility({ immediate: !!opts.immediate, fromSidebar: true, sideExitDx: opts.exitDx, skipScrollAnchor: !!opts.skipScrollAnchor });
  };
  _canRecallLeftNotes = () => sidePanePref !== "none" && !isTodaySuppressingNotebook();
  _onSideCollapseRecallNotebook = (opts = {}) => {
    if (view !== "collie" || !isWideNotesViewport() || !isAnyRightDrawerOpen()) return false;
    if (sidePanePref === "none" || isTodaySuppressingNotebook()) return false;
    setDrawerLeftSlot("notes");
    syncNotebookVisibility({ immediate: !!opts.immediate, fromSidebar: true, fromSideCollapseRecall: !opts.immediate, skipScrollAnchor: !!opts.skipScrollAnchor });
    return true;
  };
  let lastLayoutResizeW = innerWidth;
  window.addEventListener("resize", () => {
    const wChanged = innerWidth !== lastLayoutResizeW;
    const nbModeChanged = (_lastNotesDrawerMode !== null && _lastNotesDrawerMode !== isNotesDrawerMode())
      || (_lastNotesLayoutMode !== null && _lastNotesLayoutMode !== currentNotesLayoutMode());
    lastLayoutResizeW = innerWidth;
    if (!wChanged && !nbModeChanged && !activeWorkerKey && (!pane || pane.hidden)) return;
    finishDrawerGlide(true); finishSideGlide(true);
    if (view === "collie" && (wChanged || nbModeChanged)) { stopNotebookTransition(); clearCollieShiftInline(); syncCollieTopHeight(); syncNotebookVisibility({ immediate: true }); }
    else if (view === "collie" && notesOpen && isDropdownNotesViewport()) positionNotesDropdown();
    if (wChanged) {
      const histSyncNow = isDrawerHistorySyncEnabled();
      if (histSyncNow !== drawerHistorySyncActive) { drawerHistorySyncActive = histSyncNow; if (!histSyncNow) drawerHistoryGen++; }
      syncDrawerBackButtons();
    }
    const desktopMode = isDesktopDrawerViewport();
    if (!desktopMode) for (const el of [pane, wdDrawer]) if (el?.style) el.style.width = "";
    if (pane && !pane.hidden) { if (desktopMode) setFileW(unifiedDrawerW()); syncFileWidenUI(); }
    if (activeWorkerKey) { if (wChanged) applyWorkerWidth(); if (curWdMode() === "screen") fitWdTerm(); }
  }, { passive: true });
