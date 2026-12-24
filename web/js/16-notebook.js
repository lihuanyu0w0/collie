  // ───────────────────────────── Unified Minimalist Right Floating Side Card（「小本本」）
  const NOTES_COMPACT_PLANS = 2, NOTES_COMPACT_FILES = 2, NOTES_COMPACT_TIMERS = 1, THREADS_COMPACT_ACTIVE = 3;
  const NOTES_WB_COMPACT_FILES = 3, NOTES_WB_COMPACT_TIMERS = 2;
  const NOTES_TABS = ["threads", "pins"], NOTES_REF_KEYS = ["plans", "files", "timers"];
  const NP_ICON_EXPAND = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 4h6v6M10 20H4v-6M20 4l-6.5 6.5M4 20l6.5-6.5"/></svg>';
  const NP_ICON_SHRINK = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 14h6v6M20 10h-6V4M14 10l6.5-6.5M10 14l-6.5 6.5"/></svg>';
  const notesPane = $("#notes-pane"), notesScrim = $("#notes-scrim"), notesBtn = $("#open-notes-btn");
  const npTabsEl = $("#np-tabs"), npTabThreadsBtn = $("#np-tab-threads"), npTabPinsBtn = $("#np-tab-pins");
  const npSecTasksEl = $("#np-sec-tasks"), npPanelThreadsEl = $("#np-panel-threads"), npPanelPinsEl = $("#np-panel-pins");
  const npThreadsMoreEl = $("#np-threads-more"), npPinsMoreEl = $("#np-pins-more");
  const npExpBtn = $("#np-exp-btn");
  const npSecPlansEl = $("#np-sec-plans"), npPlansCountEl = $("#np-plans-count"), npPlansMoreEl = $("#np-plans-more");
  const npPlansListEl = $("#np-plans-list"), npPlansTreeEl = $("#np-plans-tree"), npPlansGroupsEl = $("#np-plans-groups"), npPlansFootEl = $("#np-plans-foot");
  var npWbFilesEl = $("#np-wb-files"), npWbFilesListEl = $("#np-wb-files-list"), npWbFilesCountEl = $("#np-wb-files-count"), npWbFilesMoreEl = $("#np-wb-files-more");
  var npWbTimersEl = $("#np-wb-timers"), npWbTimersListEl = $("#np-wb-timers-list"), npWbTimersCountEl = $("#np-wb-timers-count"), npWbTimersMoreEl = $("#np-wb-timers-more");
  var npSecOtherTopicsEl = $("#np-sec-other-topics"), npOtherTopicsListEl = $("#np-other-topics-list"), npOtherTopicsCountEl = $("#np-other-topics-count"), npOtherTopicsMoreEl = $("#np-other-topics-more");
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
  var notesExpanded = threadsExpanded, _npHasExtraPins = false, _lastNotesDrawerMode = null;
  let _npRefExtras = { plans: 0, files: 0, timers: 0 }, _npWbExtras = { files: 0, timers: 0 }, _npWbTotals = { files: 0, timers: 0 };
  var notesWbExpanded = new Set();
  var _npOtherTopicsFolded = false, _npOtherTopicsExpanded = false, _npOtherTopicsOpenHist = false, _npOtherTopicsExtras = 0, _npOtherTopicsTotal = 0, _npOtherTopicsActiveExtra = 0, _npOtherTopicsHistExtra = 0, _npHasOtherTopics = false;
  let _npPlansMoreDoneOnly = false, _lastCollieTopH = 0, _lastNotebookRenderKey = "", _lastNbTasksKey = "";
  let _lastNbDateSig = "", _lastNbPlansSig = "", _lastNbFilesSig = "", _lastNbTimersSig = "", _lastNbColdLoading = false;
  var _npDomGen = 0;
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
  function activeNotebookTopicMatchContext() {
    const curRoot = activeThreadRoot || "";
    if (!curRoot) return { curRoot: "", curTopicKey: "", curRoots: null, curWorkers: null, waitingNextMs: 0, otherNamedTopicKeys: null, detailArtifacts: null };
    const det = typeof activeThreadTopic === "function" ? activeThreadTopic() : null;
    const allTopics = [...(sup?.topics || []), ...(sup?.threads || [])];
    const byRoot = allTopics.find((x) => x?.root_id === curRoot) || null;
    const rawTopic = cleanTopicText(byRoot?.topic || det?.topic || (typeof _topicFilterFallbackTopic === "string" ? _topicFilterFallbackTopic : "") || "");
    const curTopicKey = normalizeTopicKey(rawTopic);
    const byKey = curTopicKey ? allTopics.find((x) => x && normalizeTopicKey(x.topic || "") === curTopicKey) : null;
    const t = byKey || byRoot || det;
    const curRoots = new Set([curRoot, byRoot?.root_id, byKey?.root_id, det?.root_id].filter(Boolean));
    const curWorkers = new Set();
    const wByName = new Map((sup?.workers || []).filter((w) => w?.name).map((w) => [String(w.name), w]));
    const addTopicWorker = (name, wObj) => {
      const wn = String(name || "").trim();
      if (!wn) return;
      if (curTopicKey && wObj?.topic && normalizeTopicKey(wObj.topic) !== curTopicKey) return;
      curWorkers.add(wn);
    };
    for (const src of [byKey, byRoot, det]) {
      if (!src) continue;
      for (const n of src.active_workers || []) addTopicWorker(n, wByName.get(String(n)));
      for (const n of src.workers || []) {
        const link = src.worker_links?.[n];
        if (link && link.owns === false) continue;
        addTopicWorker(n, wByName.get(String(n)));
      }
    }
    for (const w of sup?.workers || []) {
      if (!w?.name) continue;
      const wTk = normalizeTopicKey(w.topic || "");
      if (curTopicKey && wTk) {
        if (wTk === curTopicKey) curWorkers.add(String(w.name));
      } else if (w.origin_entry && (t?.entry_ids?.includes?.(w.origin_entry) || det?.entry_ids?.includes?.(w.origin_entry) || curRoots.has(w.origin_entry))) {
        addTopicWorker(w.name, w);
      }
    }
    const otherNamedTopicKeys = !curTopicKey ? new Set(allTopics.map((x) => normalizeTopicKey(x?.topic || "")).filter(Boolean)) : null;
    const wt = !toValidTs(t?.waiting_timer_next_run) && curTopicKey
      ? (sup?.waiting_timers || []).find((x) => x && normalizeTopicKey(x.topic || "") === curTopicKey)
      : null;
    const detMatches = !!(det && Array.isArray(det.artifacts) && det.artifacts.length
      && (curRoots.has(det.root_id) || (curTopicKey && normalizeTopicKey(det.topic || "") === curTopicKey)));
    return {
      curRoot, curTopicKey, curRoots, curWorkers,
      waitingNextMs: toValidTs(t?.waiting_timer_next_run) || toValidTs(wt?.next_run),
      otherNamedTopicKeys,
      detailArtifacts: detMatches ? det.artifacts : null,
    };
  }
  const matchNotebookTopicText = (raw, key) => !!(raw && key && normalizeTopicKey(cleanNotebookTitle(raw)) === key);
  function isNotebookArtifactInTopic(f, ctx) {
    if (!f || !ctx?.curRoot) return false;
    const fTopicKey = normalizeTopicKey(cleanNotebookTitle(f.topic || ""));
    if (ctx.curTopicKey) {
      if (fTopicKey) return fTopicKey === ctx.curTopicKey;
      return !!(f.root_id && ctx.curRoots?.has(f.root_id));
    }
    if (!f.root_id || !ctx.curRoots?.has(f.root_id)) return false;
    if (fTopicKey && ctx.otherNamedTopicKeys?.has(fTopicKey)) return false;
    return true;
  }
  function isNotebookTimerInTopic(tm, ctx) {
    if (!tm || !ctx?.curRoot) return false;
    const tmTopicKey = normalizeTopicKey(cleanNotebookTitle(tm.topic || ""));
    if (ctx.curTopicKey && tmTopicKey) return tmTopicKey === ctx.curTopicKey;
    if (!ctx.curTopicKey && tmTopicKey && ctx.otherNamedTopicKeys?.has(tmTopicKey)) return false;
    if (tm.root_id && ctx.curRoots?.has(tm.root_id)) return true;
    if (tm.target && ctx.curWorkers?.has(String(tm.target))) return true;
    return !!(ctx.waitingNextMs > 0 && /^(?:in|at)\s+/i.test(String(tm.spec || "").trim()) && Math.abs((toValidTs(tm.next_run) || 0) - ctx.waitingNextMs) <= 1000);
  }
  function isNotebookPlanRelatedToTopic(p, ctx) {
    const key = ctx?.curTopicKey || "";
    if (!p || key.length < 2) return false;
    for (const raw of [p.objective, p.title, p.detail]) {
      const hay = normalizeTopicKey(stripNotebookInternalPrefix(raw) || String(raw || ""));
      if (hay && hay.includes(key)) return true;
    }
    return false;
  }
  function notebookArtifactCanonKey(f) {
    if (!f) return "";
    if (f.kind === "link" && f.url) {
      return "link:" + String(f.url).trim().replace(/#.*$/, "").replace(/\/+$/, "").toLowerCase();
    }
    return f.path ? "file:" + String(f.path).trim().toLowerCase() : "";
  }
  function collectTopicWorkbenchArtifacts(allFiles, ctx) {
    if (!ctx?.curRoot) return [];
    const byKey = new Map();
    const out = [];
    const push = (f, strict) => {
      if (!f) return;
      if (strict && !isNotebookArtifactInTopic(f, ctx)) return;
      const k = notebookArtifactCanonKey(f) || `anon:${out.length}`;
      const existing = byKey.get(k);
      if (existing === undefined) {
        byKey.set(k, out.length);
        out.push(f);
        return;
      }
      if ((toValidTs(f.at) || 0) > (toValidTs(out[existing].at) || 0)) out[existing] = f;
    };
    for (const f of allFiles || []) push(f, true);
    for (const f of ctx.detailArtifacts || []) {
      const fTopicKey = normalizeTopicKey(cleanNotebookTitle(f?.topic || ""));
      if (ctx.curTopicKey && fTopicKey && fTopicKey !== ctx.curTopicKey) continue;
      push(f, false);
    }
    out.sort((a, b) => (toValidTs(b?.at) || 0) - (toValidTs(a?.at) || 0));
    return out;
  }
  function prioritizeNotebookTopicItems(items, fn) {
    if (!Array.isArray(items) || items.length < 2) return items || [];
    const hit = [], rest = [];
    for (const it of items) (fn(it) ? hit : rest).push(it);
    return hit.length ? hit.concat(rest) : items;
  }
  function syncNotebookActiveArtifactMarks() {
    if (notesPane && (notebookData || activeThreadRoot)) { renderNotebook({ noMorph: true, skipTasks: true }); return; }
    const ctx = activeNotebookTopicMatchContext();
    for (const el of $("#np-files-list")?.querySelectorAll?.(".np-file") || []) {
      nbSetCls(el, "is-cur", isNotebookArtifactInTopic({ root_id: el.dataset?.npRoot || "", topic: el.dataset?.npTopic || "" }, ctx));
    }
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
  const notesFolded = new Set((Array.isArray(store.get("notesFold", [])) ? store.get("notesFold", []) : []).filter((k) => NOTES_REF_KEYS.includes(k)));
  const notesRefExpanded = new Set();
  let _collieShiftMode = null, _collieShiftCur = 0, _collieShiftTarget = 0, _npModeAnimTimer = 0;
  var _collieShiftTimer = 0, _collieShiftEndCleanup = null;

  function isWideNotesViewport() {
    return getViewportSnap().wideNotes;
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
    if (!notesPane) return;
    let h = typeof measuredH === "number" && measuredH > 0 ? Math.round(measuredH) : Math.round($("#v-collie .collie-top")?.offsetHeight || 0);
    if (!h) return;
    if (h !== _lastCollieTopH) { _lastCollieTopH = h; notesPane.style.setProperty("--collie-top-h", h + "px"); }
    if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
  }
  function syncSection1MorePills() {
    const m = sidePaneActiveMode, exp = isNotebookExpanded();
    if (npThreadsMoreEl) npThreadsMoreEl.hidden = m !== "threads" || exp || isNotebookTopicMode() || !_npHasExtraThreads;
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
    const refSecs = [npWbFilesEl, npWbTimersEl, npRefEl, npSecOtherTopicsEl, npSecPlansEl, $("#np-sec-files"), $("#np-sec-timers")].filter(Boolean);
    const beforeY = new Map();
    if (!opts.resetScrollTop) {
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
    const anims = [];
    let cardAnim = null;
    if (Math.abs(deltaH) >= 1) {
      try {
        cardAnim = notesPane.animate([{ height: fromH.toFixed(1) + "px" }, { height: toH.toFixed(1) + "px" }], { duration: dur, easing, fill: "none" });
        if (cardAnim) anims.push(cardAnim);
      } catch {}
    }
    for (const [s, bY] of beforeY) {
      const aY = snapY(s);
      if (aY === null) continue;
      const dy = Math.max(-240, Math.min(240, bY - aY));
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
    const b = notesOpen && gmSnap([npWbFilesEl, npWbTimersEl, npSecOtherTopicsEl, npSecPlansEl, $("#np-sec-files"), $("#np-sec-timers")]);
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
  function syncNotebookRefSections() {
    const allOpen = isNotebookExpanded(), topicMode = isNotebookTopicMode();
    const plansTotal = (notebookData?.plans || []).length, filesTotal = (notebookData?.artifacts || []).length, timersTotal = (notebookData?.timers || []).length;
    const wbSig = topicMode
      ? `${[...notesWbExpanded].sort().join(",")}|${_npWbExtras.files}:${_npWbTotals.files}:${npWbFilesEl?.hidden ? 1 : 0}|${_npWbExtras.timers}:${_npWbTotals.timers}:${npWbTimersEl?.hidden ? 1 : 0}`
      : "0";
    const otherSig = `${_npHasOtherTopics ? 1 : 0}:${_npOtherTopicsFolded ? 1 : 0}:${_npOtherTopicsExpanded ? 1 : 0}:${_npOtherTopicsExtras}:${_npOtherTopicsTotal}:${_npOtherTopicsActiveExtra}:${_npOtherTopicsHistExtra}`;
    const refSig = `${_npDomGen}|${allOpen ? 1 : 0}|${topicMode ? 1 : 0}|${curLang()}|${[...notesFolded].sort().join(",")}|${[...notesRefExpanded].sort().join(",")}|${wbSig}|${otherSig}|${_npRefExtras.plans}:${_npPlansMoreDoneOnly ? 1 : 0}:${plansTotal}|${_npRefExtras.files}:${filesTotal}|${_npRefExtras.timers}:${timersTotal}|${npSecPlansEl?.hidden ? 1 : 0}`;
    if (refSig === _lastNpRefSig) return;
    _lastNpRefSig = refSig;
    nbSetCls(notesPane, "is-topic-mode", topicMode);
    nbSetAttr(notesPane, "data-topic-mode", topicMode ? "1" : "0");
    for (const [key, sec, moreBtn, total, titleKey] of [
      ["files", npWbFilesEl, npWbFilesMoreEl, _npWbTotals.files, "notes.moreFilesTitle"],
      ["timers", npWbTimersEl, npWbTimersMoreEl, _npWbTotals.timers, "notes.moreTimersTitle"],
    ]) {
      if (!sec) continue;
      if (!topicMode) { nbSetProp(sec, "hidden", true); continue; }
      const wbOpen = allOpen || notesWbExpanded.has(key);
      nbSetCls(sec, "is-wb-open", wbOpen);
      const rem = _npWbExtras[key] || 0;
      if (moreBtn) {
        const hideMore = allOpen || sec.hidden || rem <= 0;
        nbSetProp(moreBtn, "hidden", hideMore);
        nbSetTabHidden(moreBtn, hideMore);
        nbSetAttr(moreBtn, "aria-expanded", wbOpen ? "true" : "false");
        if (!hideMore) {
          nbSetProp(moreBtn, "textContent", wbOpen ? tx("notes.shrink") : `+${rem}`);
          nbSetProp(moreBtn, "title", wbOpen ? tx("notes.shrink") : tx(titleKey, "", { n: total }));
        }
      }
      const inertVal = sec.hidden || !wbOpen;
      for (const el of sec.querySelectorAll?.(".np-fold-more") || []) {
        if ("inert" in el) nbSetProp(el, "inert", inertVal);
        nbSetAttr(el, "aria-hidden", inertVal ? "true" : "false");
      }
    }
    const showOther = topicMode && _npHasOtherTopics;
    if (npSecOtherTopicsEl) {
      nbSetProp(npSecOtherTopicsEl, "hidden", !showOther);
      const otherOpen = _npOtherTopicsExpanded && !_npOtherTopicsFolded;
      nbSetCls(npSecOtherTopicsEl, "is-folded", _npOtherTopicsFolded);
      nbSetCls(npSecOtherTopicsEl, "is-other-open", otherOpen);
      nbSetAttr(npSecOtherTopicsEl.querySelector?.("[data-np-other-topics-toggle]"), "aria-expanded", _npOtherTopicsFolded ? "false" : "true");
      if (npOtherTopicsMoreEl) {
        const hideOtherMore = !showOther || _npOtherTopicsFolded || _npOtherTopicsExtras <= 0;
        nbSetProp(npOtherTopicsMoreEl, "hidden", hideOtherMore);
        nbSetTabHidden(npOtherTopicsMoreEl, hideOtherMore);
        nbSetAttr(npOtherTopicsMoreEl, "aria-expanded", otherOpen ? "true" : "false");
        if (!hideOtherMore) {
          const compactTxt = _npOtherTopicsActiveExtra > 0 ? `+${_npOtherTopicsExtras}` : tx("notes.moreHistory", "+{n} 历史", { n: _npOtherTopicsHistExtra || _npOtherTopicsExtras });
          nbSetProp(npOtherTopicsMoreEl, "textContent", otherOpen ? tx("notes.shrink") : compactTxt);
          nbSetProp(npOtherTopicsMoreEl, "title", otherOpen ? tx("notes.collapseOtherTopics") : tx("notes.expandOtherTopics", "", { n: _npOtherTopicsTotal }));
        }
      }
      const otherInert = !showOther || _npOtherTopicsFolded || !otherOpen;
      for (const el of npSecOtherTopicsEl.querySelectorAll?.(".np-fold-more") || []) {
        if ("inert" in el) nbSetProp(el, "inert", otherInert);
        nbSetAttr(el, "aria-hidden", otherInert ? "true" : "false");
      }
    }
    const secFilesEl = $("#np-sec-files"), secTimersEl = $("#np-sec-timers");
    if (secFilesEl) nbSetProp(secFilesEl, "hidden", topicMode);
    if (secTimersEl) nbSetProp(secTimersEl, "hidden", topicMode);
    for (const [key, sec, moreBtn, total, titleKey] of [
      ["plans", npSecPlansEl, npPlansMoreEl, plansTotal, "notes.morePlansTitle"],
      ["files", secFilesEl, $("#np-files-more"), filesTotal, "notes.moreFilesTitle"],
      ["timers", secTimersEl, $("#np-timers-more"), timersTotal, "notes.moreTimersTitle"],
    ]) {
      if (!sec) continue;
      const folded = notesFolded.has(key), refOpen = allOpen || notesRefExpanded.has(key);
      nbSetCls(sec, "is-folded", folded);
      nbSetCls(sec, "is-ref-open", refOpen && !folded);
      nbSetAttr(sec.querySelector?.(`[data-np-fold="${key}"]`), "aria-expanded", folded ? "false" : "true");
      if (key === "plans") {
        const showTree = !sec.hidden && refOpen && !folded;
        nbSetProp(npPlansListEl, "hidden", showTree);
        nbSetProp(npPlansTreeEl, "hidden", !showTree);
      }
      const rem = _npRefExtras[key] || 0;
      if (moreBtn) {
        const hideMore = sec.hidden || allOpen || folded || rem <= 0;
        nbSetProp(moreBtn, "hidden", hideMore);
        nbSetTabHidden(moreBtn, hideMore);
        nbSetAttr(moreBtn, "aria-expanded", refOpen ? "true" : "false");
        if (!hideMore) {
          nbSetProp(moreBtn, "textContent", refOpen ? tx("notes.shrink") : (key === "plans" && _npPlansMoreDoneOnly ? tx("notes.morePlansDone", "", { n: rem }) : `+${rem}`));
          nbSetProp(moreBtn, "title", refOpen ? tx("notes.shrink") : tx(titleKey, "", { n: total }));
        }
      }
      const inertVal = sec.hidden || folded || !refOpen;
      for (const el of sec.querySelectorAll?.(".np-fold-more") || []) {
        if ("inert" in el) nbSetProp(el, "inert", inertVal);
        nbSetAttr(el, "aria-hidden", inertVal ? "true" : "false");
      }
    }
    if (npRefEl) {
      const hideRef = topicMode && (!showOther) && !!npSecPlansEl?.hidden;
      nbSetProp(npRefEl, "hidden", hideRef);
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
      if (typeof _npOtherTopicsExpanded !== "undefined") _npOtherTopicsExpanded = false;
      if (typeof _npOtherTopicsOpenHist !== "undefined") _npOtherTopicsOpenHist = false;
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
  function toggleNotebookWbExpand(key) {
    if ((key !== "files" && key !== "timers") || isNotebookExpanded()) return;
    const willOpen = !notesWbExpanded.has(key);
    runNotebookTransition(() => {
      willOpen ? notesWbExpanded.add(key) : notesWbExpanded.delete(key);
      syncNotebookRefSections();
    }, { isCollapse: !willOpen, revealEl: key === "files" ? npWbFilesListEl : npWbTimersListEl, revealCls: "is-np-reveal" });
  }
  function toggleNotebookOtherTopicsFold() {
    const willFold = !_npOtherTopicsFolded;
    runNotebookTransition(() => {
      _npOtherTopicsFolded = willFold;
      syncNotebookRefSections();
    }, { isCollapse: willFold, revealEl: !willFold ? $("#np-body-other-topics") : null, revealCls: "is-np-reveal" });
  }
  function toggleNotebookOtherTopicsExpand() {
    const willOpen = !_npOtherTopicsExpanded;
    runNotebookTransition(() => {
      _npOtherTopicsFolded = false;
      _npOtherTopicsExpanded = willOpen;
      _npOtherTopicsOpenHist = willOpen && _npOtherTopicsHistExtra > 0;
      if (typeof renderCollieThreadsMenu === "function" && _npOtherTopicsHistExtra > 0) {
        invalidateCollieThreadsMenu();
        renderCollieThreadsMenu();
      }
      syncNotebookRefSections();
    }, { isCollapse: !willOpen, revealEl: willOpen ? npOtherTopicsListEl : null, revealCls: "is-np-reveal" });
  }
  function toggleNotebookRefFold(key) {
    if (!NOTES_REF_KEYS.includes(key)) return;
    const bodyEl = $(`#np-body-${key}`);
    const willFold = !notesFolded.has(key);
    runNotebookTransition(() => {
      willFold ? notesFolded.add(key) : notesFolded.delete(key);
      store.set("notesFold", [...notesFolded]);
      syncNotebookRefSections();
    }, { isCollapse: willFold, revealEl: !willFold ? bodyEl : null, revealCls: "is-np-reveal" });
  }
  function toggleNotebookRefExpand(key) {
    if (!NOTES_REF_KEYS.includes(key) || isNotebookExpanded()) return;
    const willOpen = !notesRefExpanded.has(key);
    runNotebookTransition(() => {
      notesFolded.delete(key);
      willOpen ? notesRefExpanded.add(key) : notesRefExpanded.delete(key);
      syncNotebookRefSections();
    }, {
      isCollapse: !willOpen,
      revealEl: key === "plans" ? (willOpen ? npPlansTreeEl : npPlansListEl) : null,
      revealCls: key === "plans" ? (willOpen ? "is-np-reveal" : "is-gm-swap") : "is-np-reveal",
    });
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
    const topicCtx = activeNotebookTopicMatchContext();
    const topicMode = isNotebookTopicMode();
    const detArtSig = topicCtx.detailArtifacts ? notebookArtifactsFingerprint({ artifacts: topicCtx.detailArtifacts }) : "";
    const rootsSig = topicCtx.curRoots ? [...topicCtx.curRoots].sort().join(",") : "";
    const filesTopicSig = topicCtx.curRoot ? `${topicMode ? 1 : 0}|${rootsSig}|${topicCtx.curTopicKey}|${detArtSig}` : `${topicMode ? 1 : 0}`;
    const timersTopicSig = topicCtx.curRoot
      ? `${topicMode ? 1 : 0}|${rootsSig}|${topicCtx.curTopicKey}|${topicCtx.waitingNextMs}|${topicCtx.curWorkers ? [...topicCtx.curWorkers].sort().join(",") : ""}`
      : `${topicMode ? 1 : 0}`;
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
          const rankPlans = topicMode && topicCtx.curTopicKey.length >= 2;
          const orderedPlans = rankPlans ? prioritizeNotebookTopicItems(allPlans, (p) => isNotebookPlanRelatedToTopic(p, topicCtx)) : allPlans;
          const baseGroups = rawObjs.length ? rawObjs : (orderedPlans.length ? [{ id: "obj-all", title: "", line: 0, items: orderedPlans }] : []);
          const planGroups = rankPlans
            ? prioritizeNotebookTopicItems(
                baseGroups.map((g) => ({ ...g, items: prioritizeNotebookTopicItems(g.items, (p) => isNotebookPlanRelatedToTopic(p, topicCtx)) })),
                (g) => isNotebookPlanRelatedToTopic({ objective: g.title, title: g.title }, topicCtx) || g.items.some((p) => isNotebookPlanRelatedToTopic(p, topicCtx)),
              )
            : baseGroups;
          const hasGoals = orderedPlans.length > 0;
          if (npSecPlansEl) npSecPlansEl.hidden = !hasGoals;
          const topPlans = hasGoals
            ? (rankPlans
                ? prioritizeNotebookTopicItems(pickCompactGoals(orderedPlans, orderedPlans.length), (p) => isNotebookPlanRelatedToTopic(p, topicCtx)).slice(0, NOTES_COMPACT_PLANS)
                : pickCompactGoals(orderedPlans, NOTES_COMPACT_PLANS))
            : [];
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

      if (filesChanged) {
        const filesCntEl = $("#np-files-count"), filesListEl = $("#np-files-list");
        const makeFileRowHTML = (f, scoped) => {
          const isLink = f.kind === "link" && /^https?:\/\//i.test(String(f.url || ""));
          const ext = String(f.ext || (isLink ? "link" : "")).toLowerCase(), ts = toValidTs(f.at);
          const dayLbl = ts ? formatSubtleDayLabel(ts, { hideToday: true }) : "", timeTxt = ts ? (dayLbl ? `${dayLbl} ${hhmm(ts)}` : hhmm(ts)) : "";
          const topicLbl = cleanNotebookTitle(f.topic || "");
          const sub = scoped
            ? [(f.title && f.name && f.title !== f.name) ? f.name : "", timeTxt].filter(Boolean).join(" · ")
            : [topicLbl || f.name, timeTxt].filter(Boolean).join(" · ");
          const subHtml = sub ? `<div class="np-fold" style="--stagger: 25ms"><div class="np-fold-inner"><div class="np-file-sub">${esc(sub)}</div></div></div>` : "";
          const isCur = !scoped && isNotebookArtifactInTopic(f, topicCtx), curCls = isCur ? " is-cur" : "";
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
          _npRefExtras.files = 0;
          _npWbExtras.files = 0;
          _npWbTotals.files = 0;
          if (filesCntEl) filesCntEl.textContent = "";
          if (filesListEl) filesListEl.innerHTML = skelRowHTML(66);
          if (npWbFilesEl) npWbFilesEl.hidden = true;
          if (npWbFilesCountEl) npWbFilesCountEl.textContent = "";
          if (npWbFilesListEl) npWbFilesListEl.innerHTML = "";
        } else {
          const orderedFiles = topicCtx.curRoot ? prioritizeNotebookTopicItems(allFiles, (f) => isNotebookArtifactInTopic(f, topicCtx)) : allFiles;
          _npRefExtras.files = Math.max(0, orderedFiles.length - NOTES_COMPACT_FILES);
          if (filesCntEl) filesCntEl.textContent = orderedFiles.length ? String(orderedFiles.length) : "";
          renderRefList(filesListEl, orderedFiles, NOTES_COMPACT_FILES, (f) => makeFileRowHTML(f, false), "notes.emptyFiles");
          if (topicMode) {
            const topicFiles = collectTopicWorkbenchArtifacts(allFiles, topicCtx);
            _npWbTotals.files = topicFiles.length;
            _npWbExtras.files = Math.max(0, topicFiles.length - NOTES_WB_COMPACT_FILES);
            if (npWbFilesEl) npWbFilesEl.hidden = topicFiles.length === 0;
            if (npWbFilesCountEl) npWbFilesCountEl.textContent = topicFiles.length ? String(topicFiles.length) : "";
            if (npWbFilesListEl) {
              if (topicFiles.length) renderRefList(npWbFilesListEl, topicFiles, NOTES_WB_COMPACT_FILES, (f) => makeFileRowHTML(f, true), "notes.emptyFiles");
              else npWbFilesListEl.innerHTML = "";
            }
          } else {
            _npWbTotals.files = 0;
            _npWbExtras.files = 0;
            if (npWbFilesEl) npWbFilesEl.hidden = true;
            if (npWbFilesCountEl) npWbFilesCountEl.textContent = "";
            if (npWbFilesListEl) npWbFilesListEl.innerHTML = "";
          }
          if (wantColdReveal && !topicMode && filesListEl && !notesFolded.has("files")) changedEls.push(filesListEl);
          if (wantColdReveal && topicMode && npWbFilesEl && !npWbFilesEl.hidden) changedEls.push(npWbFilesEl);
        }
      }

      if (timersChanged) {
        const timersCntEl = $("#np-timers-count"), timersListEl = $("#np-timers-list");
        const makeTimerRowHTML = (tm, scoped) => {
          const clk = formatNotebookTimerClock(tm.next_run), freq = formatNotebookTimerFreq(tm.spec), isCur = !scoped && isNotebookTimerInTopic(tm, topicCtx);
          const tip = tx("notes.timerOpenTitle", "", { text: tm.text || "" }), tpAttr = tm.topic ? ` data-np-timer-topic="${esc(cleanNotebookTitle(tm.topic))}"` : "";
          const tail = isCur ? `<span class="np-timer-tail">${curTag}${freq ? `<span class="np-timer-freq">${esc(freq)}</span>` : ""}</span>` : (freq ? `<span class="np-timer-freq">${esc(freq)}</span>` : "<span></span>");
          return `<li><button type="button" class="np-timer np-timer-btn${isCur ? " is-cur" : ""}" data-np-timer="${esc(tm.id || "")}" data-np-timer-spec="${esc(tm.spec || "")}" data-np-timer-text="${esc(tm.text || "")}" data-np-timer-next="${esc(tm.next_run || "")}"${tpAttr} title="${esc(tip)}"><span class="np-timer-at">${esc(clk)}</span><span class="np-timer-txt">${esc(tm.text)}</span>${tail}</button></li>`;
        };
        if (coldLoading) {
          _npRefExtras.timers = 0;
          _npWbExtras.timers = 0;
          _npWbTotals.timers = 0;
          if (timersCntEl) timersCntEl.textContent = "";
          if (timersListEl) timersListEl.innerHTML = skelRowHTML(54);
          if (npWbTimersEl) npWbTimersEl.hidden = true;
          if (npWbTimersCountEl) npWbTimersCountEl.textContent = "";
          if (npWbTimersListEl) npWbTimersListEl.innerHTML = "";
        } else {
          const orderedTimers = topicCtx.curRoot ? prioritizeNotebookTopicItems(allTimers, (tm) => isNotebookTimerInTopic(tm, topicCtx)) : allTimers;
          _npRefExtras.timers = Math.max(0, orderedTimers.length - NOTES_COMPACT_TIMERS);
          if (timersCntEl) timersCntEl.textContent = orderedTimers.length ? String(orderedTimers.length) : "";
          renderRefList(timersListEl, orderedTimers, NOTES_COMPACT_TIMERS, (tm) => makeTimerRowHTML(tm, false), "notes.emptyTimers");
          if (topicMode) {
            const topicTimers = allTimers.filter((tm) => isNotebookTimerInTopic(tm, topicCtx));
            _npWbTotals.timers = topicTimers.length;
            _npWbExtras.timers = Math.max(0, topicTimers.length - NOTES_WB_COMPACT_TIMERS);
            if (npWbTimersEl) npWbTimersEl.hidden = topicTimers.length === 0;
            if (npWbTimersCountEl) npWbTimersCountEl.textContent = topicTimers.length ? String(topicTimers.length) : "";
            if (npWbTimersListEl) {
              if (topicTimers.length) renderRefList(npWbTimersListEl, topicTimers, NOTES_WB_COMPACT_TIMERS, (tm) => makeTimerRowHTML(tm, true), "notes.emptyTimers");
              else npWbTimersListEl.innerHTML = "";
            }
          } else {
            _npWbTotals.timers = 0;
            _npWbExtras.timers = 0;
            if (npWbTimersEl) npWbTimersEl.hidden = true;
            if (npWbTimersCountEl) npWbTimersCountEl.textContent = "";
            if (npWbTimersListEl) npWbTimersListEl.innerHTML = "";
          }
          if (wantColdReveal && !topicMode && timersListEl && !notesFolded.has("timers")) changedEls.push(timersListEl);
          if (wantColdReveal && topicMode && npWbTimersEl && !npWbTimersEl.hidden) changedEls.push(npWbTimersEl);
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
  const NOTES_SLOT_CLASSES = ["is-slot-exit-right", "is-slot-exit-left", "is-slot-enter-left", "is-slot-enter-right", "is-slot-delayed"];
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
      _notesSlotTimer = setTimeout(done, delayed ? 390 : 300);
    };
    if (kind === "enter-left" || kind === "enter-right") {
      startEnter(kind === "enter-left" ? "left" : "right", !!opts.delayed);
      return;
    }
    if (kind === "to-right" && prevPhase === "exit-right") { startEnter("right", false); return; }
    if (kind === "to-left" && prevPhase === "exit-left") { startEnter("left", false); return; }
    const exitLeft = kind === "to-right" || kind === "hide-left";
    const exitCls = exitLeft ? "is-slot-exit-left" : "is-slot-exit-right";
    const exitAnim = exitLeft ? "np-slot-exit-left" : "np-slot-exit-right";
    _notesSlotPhase = exitLeft ? "exit-left" : "exit-right";
    if (exitLeft && typeof opts.exitDx === "number" && Math.abs(opts.exitDx) >= 0.5) {
      notesPane.style?.setProperty?.("--np-exit-dx", Math.round(opts.exitDx) + "px");
    }
    notesPane.classList.add(exitCls);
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
    _notesSlotTimer = setTimeout(finishExit, 115);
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
  function syncNotebookVisibility(opts = {}) {
    const col = $("#v-collie");
    if (!col || !notesPane) return;
    const immediate = !!opts.immediate, appEl = $("#app");
    const hasRightDrawer = isAnyRightDrawerOpen();
    const wideNotes = isWideNotesViewport(), drawerMode = !wideNotes;
    const blockedByDrawer = hasRightDrawer && !wideNotes;
    const blockedByPopover = hasTopRightOverlay();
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
    const drawerChanged = _lastNotesDrawerMode !== null && _lastNotesDrawerMode !== drawerMode;
    const wasHidden = notesPane.classList.contains("is-hidden"), hadNotes = col.classList.contains("has-notes");
    const wasNotesLeft = col.classList.contains("notes-left");
    let wantOpen = false, keepSlot = false;
    if (view === "collie" && !blockedByDrawer) {
      if (wideNotes) {
        sidePaneOverlay = "";
        const allowDrawerNotes = !hasRightDrawer || sideCollapsed || drawerLeftSlot !== "sidebar";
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
    const autoCollapseSide = wantLeftNotes && !sideCollapsed && !opts.fromSidebar && !isOverlaySidebarViewport();
    const autoRestoreSide = !wantLeftNotes && sidebarAutoCollapsedByNotes && !opts.fromSidebar && !isOverlaySidebarViewport();
    const stateUnchanged = (wasHidden === !wantOpen) && (hadNotes === keepSlot) && (wasNotesLeft === notesLeft), modeChanged = prevMode !== sidePaneActiveMode;
    if (stateUnchanged && !modeChanged && !drawerChanged && !wantOpen && !opts.force && !autoRestoreSide) {
      if (_lastNotesDrawerMode === null) _lastNotesDrawerMode = drawerMode;
      notesOpen = false;
      return;
    }
    const notesClassChanging = view === "collie" && !opts.skipScrollAnchor && !(opts.fromDrawer && opts.deferShift) && (wasNotesLeft !== notesLeft || hadNotes !== keepSlot);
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
    if (!wantOpen) {
      if (typeof cancelNotesTopicRename === "function") cancelNotesTopicRename({ skipRender: true });
      if (typeof hideTopicMergeBar === "function") hideTopicMergeBar("notes");
    }
    const hideImmediate = immediate || (autoRestoreSide && !wantOpen);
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
    const leftEnteringWithSideCollapse = wideNotes && !drawerChanged && wasHidden && wantOpen && notesLeft && (!!opts.fromSideCollapseRecall || (autoCollapseSide && !opts.fromDrawer));
    if (immediate || reducedMotion || drawerChanged || !wideNotes) clearNotesSlotMotion();
    notesOpen = wantOpen;
    if (wasNotesLeft !== notesLeft) col.classList.toggle("notes-left", notesLeft);
    if (hadNotes !== keepSlot) col.classList.toggle("has-notes", keepSlot);
    if (notesScrollSnap) {
      applyColliePos(notesSc, notesScrollSnap);
      syncCollieResizeBaseline();
    }
    if (keepSlot || wideNotes || immediate || reducedMotion) {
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
    const shiftMode = view === "collie" && !hasRightDrawer && keepSlot ? "notes" : "none";
    if (opts.deferShift) {
      _collieShiftMode = shiftMode;
      _collieShiftTarget = shiftMode === "notes" && wideNotes ? computeCollieShiftPx(280, preSideW) : 0;
    } else syncCollieLeftShift(shiftMode, { immediate: immediate || view !== "collie" || hasRightDrawer, sideW: preSideW });
    if (wasHidden !== !wantOpen) {
      const openSettleMs = opts.fromDrawerClose ? 430 : (wideNotes ? 380 : 370);
      notesPane._slideSettleAt = (!immediate && wantOpen) ? performance.now() + openSettleMs : 0;
      if (vpWidth() <= 760 || (!wantOpen && !wideNotes)) {
        if (immediate || reducedMotion) { clearSheetWillChange(notesPane); if (notesScrim) clearSheetWillChange(notesScrim); }
        else {
          const wcMs = !wantOpen ? ((dragMotion ? dragMotion.durationMs : (vpWidth() <= 760 ? 200 : 195)) + 60) : 300;
          promoteSheetWillChange(notesPane, "transform", wcMs);
          if (notesScrim) promoteSheetWillChange(notesScrim, "opacity", wcMs);
        }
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
      } else if (leftEnteringWithSideCollapse) {
        notesPane.classList.remove("is-handoff-in");
        notesPane._slideSettleAt = performance.now() + 380;
        playNotesSlotMotion("enter-left", { delayed: true });
      } else if (wasHidden !== !wantOpen) {
        clearNotesSlotMotion();
      }
    }
    notesPane.setAttribute("data-side-mode", mode);
    notesPane.setAttribute("aria-label", tx(mode === "pins" ? "notes.titlePins" : "notes.titleThreads"));
    if (!wantOpen) {
      const ae = document.activeElement;
      if (ae && notesPane.contains?.(ae) && typeof ae.blur === "function") ae.blur();
    }
    notesPane.setAttribute("aria-hidden", wantOpen ? "false" : "true");
    if ("inert" in notesPane) notesPane.inert = !wantOpen;
    if (drawerMode && wantOpen) {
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
      notesBtn.classList.toggle("on", wantOpen);
      notesBtn.classList.toggle("is-card-open", wantOpen);
      notesBtn.setAttribute("aria-pressed", wantOpen ? "true" : "false");
      notesBtn.setAttribute("aria-hidden", wantOpen ? "true" : "false");
      notesBtn.tabIndex = wantOpen ? -1 : 0;
      if (wantOpen && document.activeElement === notesBtn && typeof notesBtn.blur === "function") notesBtn.blur();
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
  function openFromNotebook(fn) {
    const ret = captureNotesReturnTo();
    if (!isWideNotesViewport()) sidePaneOverlay = "";
    fn(ret);
  }
  notesBtn?.addEventListener("click", () => {
    if (view !== "collie") return;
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
    if (isWideNotesViewport()) persistSidePanePref("none");
    else sidePaneOverlay = "";
    syncNotebookVisibility();
  };
  $("#np-close")?.addEventListener("click", hideNotebookFromCard);
  npExpBtn?.addEventListener("click", (ev) => { ev.preventDefault(); ev.stopPropagation(); setNotesExpanded(!notesExpanded); });
  notesScrim?.addEventListener("click", hideNotebookFromCard);
  bindDrawerSheetDrag(
    notesPane,
    notesScrim,
    [$("#np-handle"), npHeadEl],
    () => notesOpen && !isWideNotesViewport(),
    () => { fileNavStack = []; clearDrawerReturnStack({ syncHistory: true }); hideNotebookFromCard(); },
    { scrollAreas: [$("#np-body")] },
  );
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
    const rowSel = ".th-pop-item, .th-wk-sub, .th-wk-toggle, .np-pin-row, .np-plan-row, .np-file, .np-timer-btn";
    const rows = [...(notesPane.querySelectorAll?.(rowSel) || [])].filter((el) => el.offsetParent !== null);
    if (!rows.length) return;
    const i = rows.indexOf(ev.target?.closest?.(rowSel));
    const next = rows[ev.key === "ArrowDown" ? Math.min(rows.length - 1, i + 1) : Math.max(0, i < 0 ? 0 : i - 1)];
    if (next) { ev.preventDefault(); next.focus?.(); }
  });
  notesPane?.addEventListener("click", (ev) => {
    if (ev.target.closest("#np-close, #np-handle, #np-exp-btn, .topic-merge-hint, .th-inline-form, .np-pin-grp, [data-unpin], [data-goto-pin]")) return;
    const tabBtn = ev.target.closest("[data-np-tab]");
    if (tabBtn) { ev.preventDefault(); ev.stopPropagation(); switchNotebookTab(tabBtn.dataset.npTab); return; }
    if (ev.target.closest("#np-tabs, [data-th-pick], [data-th-rename], [data-th-pin], [data-th-continue], [data-th-worker], [data-th-wk-more], [data-th-standalone-worker], [data-th-inactive-toggle], [data-th-search]")) return;
    const wbMoreBtn = ev.target.closest("[data-np-wb-more]");
    if (wbMoreBtn) { ev.preventDefault(); ev.stopPropagation(); toggleNotebookWbExpand(wbMoreBtn.dataset.npWbMore); return; }
    if (ev.target.closest("[data-np-other-topics-toggle]")) { ev.preventDefault(); ev.stopPropagation(); toggleNotebookOtherTopicsFold(); return; }
    if (ev.target.closest("[data-np-other-topics-more]")) { ev.preventDefault(); ev.stopPropagation(); toggleNotebookOtherTopicsExpand(); return; }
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
    if (!isWideNotesViewport()) { ev.preventDefault(); sidePaneOverlay = ""; syncNotebookVisibility(); }
    else if (notesExpanded && !activeThreadRoot) { ev.preventDefault(); setNotesExpanded(false); }
  });
  npBodyEl?.addEventListener("scroll", scheduleNotebookScrollEdge, { passive: true });
  if (typeof ResizeObserver === "function") {
    const collieTopEl = $("#v-collie .collie-top");
    if (collieTopEl) new ResizeObserver((entries) => {
      if (isLayoutGliding()) return;
      syncCollieTopHeight(entries?.[0]?.borderBoxSize?.[0]?.blockSize || entries?.[0]?.contentRect?.height || 0);
    }).observe(collieTopEl);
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
    if (view !== "collie" || !isWideNotesViewport() || !isAnyRightDrawerOpen()) return;
    syncNotebookVisibility({ immediate: !!opts.immediate, fromSidebar: true, sideExitDx: opts.exitDx, skipScrollAnchor: !!opts.skipScrollAnchor });
  };
  _canRecallLeftNotes = () => sidePanePref !== "none";
  _onSideCollapseRecallNotebook = (opts = {}) => {
    if (view !== "collie" || !isWideNotesViewport() || !isAnyRightDrawerOpen()) return false;
    if (sidePanePref === "none") return false;
    setDrawerLeftSlot("notes");
    syncNotebookVisibility({ immediate: !!opts.immediate, fromSidebar: true, fromSideCollapseRecall: !opts.immediate, skipScrollAnchor: !!opts.skipScrollAnchor });
    return true;
  };
  let lastLayoutResizeW = innerWidth;
  window.addEventListener("resize", () => {
    const wChanged = innerWidth !== lastLayoutResizeW;
    const nbModeChanged = _lastNotesDrawerMode !== null && _lastNotesDrawerMode !== isNotesDrawerMode();
    lastLayoutResizeW = innerWidth;
    if (!wChanged && !nbModeChanged && !activeWorkerKey && (!pane || pane.hidden)) return;
    finishDrawerGlide(true); finishSideGlide(true);
    if (view === "collie" && (wChanged || nbModeChanged)) { stopNotebookTransition(); clearCollieShiftInline(); syncCollieTopHeight(); syncNotebookVisibility({ immediate: true }); }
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
