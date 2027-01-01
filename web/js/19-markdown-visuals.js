  const mdCache = new Map();
  const mdUntrustedBasicCache = new Map();
  const mdCacheImgKeys = new Set();
  const mdCacheMathKeys = new Set();
  const mdCacheCiteKeys = new Set();
  const mdCacheWorkerKeys = new Map(); // cacheKey -> Set<candidateInlineCodeToken>
  let mdWorkerState = new Map();       // workerName -> "${paneId}|${label}|${status}"
  let _mdWorkerSyncCache = { wsRef: null, wsLen: -1, aRef: null, aLen: -1 };
  let _mdCurWorkerCandidates = null;
  let _mdCiteSyncSig = "";
  let _citeKnownRef = null, _citeKnownLen = -1, _citeKnownMap = null;
  function workerLinkStatus(w, a) {
    if (w && w.ended) return (w.status === "error" || w.status === "failed") ? "error" : "ended";
    const st = w ? (workerStatus(w) || w.status || "") : (a ? (effectiveAgentStatus(a) || "") : "");
    if (st === "error" || st === "retrying" || st === "blocked" || st === "waiting" || st === "done") return st;
    if (st === "working" || st === "starting" || st === "running") return "working";
    return "idle";
  }
  function currentMdWorkerState() {
    const m = new Map();
    const ws = typeof allKnownWorkers === "function" ? allKnownWorkers() : (sup.workers || []);
    for (const w of ws) {
      if (w?.name && w.name !== ROUTER && (!m.has(w.name) || (!w.ended && !w._indexOnly))) {
        const pId = paneOf(w.name) || (!w.ended ? w.pane_id || "" : "");
        m.set(w.name, `${pId}|${workerDisplayName(w)}|${workerLinkStatus(w, null)}`);
      }
    }
    for (const a of state.agents || []) {
      if (a?.name && a.name !== ROUTER && !m.has(a.name)) {
        m.set(a.name, `${a.pane_id || ""}|${title(a)}|${workerLinkStatus(null, a)}`);
      }
    }
    return m;
  }
  function syncMdWorkerCache() {
    const ws = typeof allKnownWorkers === "function" ? allKnownWorkers() : (sup.workers || []);
    const agents = state.agents || [];
    if (_mdWorkerSyncCache.wsRef === ws && _mdWorkerSyncCache.wsLen === ws.length
      && _mdWorkerSyncCache.aRef === agents && _mdWorkerSyncCache.aLen === agents.length) {
      return;
    }
    _mdWorkerSyncCache = { wsRef: ws, wsLen: ws.length, aRef: agents, aLen: agents.length };
    const next = currentMdWorkerState();
    let changed = null;
    let added = null;
    for (const [k, v] of next) {
      if (!mdWorkerState.has(k)) {
        if (!added) added = new Set();
        added.add(k);
      }
      if (mdWorkerState.get(k) !== v) {
        if (!changed) changed = new Set();
        changed.add(k);
      }
    }
    for (const k of mdWorkerState.keys()) {
      if (!next.has(k)) {
        if (!changed) changed = new Set();
        changed.add(k);
      }
    }
    if (!changed) return;
    mdWorkerState = next;
    for (const [cacheKey, cands] of [...mdCacheWorkerKeys.entries()]) {
      let hit = false;
      for (const name of changed) {
        if (cands.has(name)) { hit = true; break; }
      }
      if (hit) {
        mdCache.delete(cacheKey);
        mdCacheImgKeys.delete(cacheKey);
        mdCacheMathKeys.delete(cacheKey);
        mdCacheCiteKeys.delete(cacheKey);
        mdCacheWorkerKeys.delete(cacheKey);
      }
    }
    if (added && mdCache.size) {
      for (const cacheKey of [...mdCache.keys()]) {
        let hit = false;
        for (const name of added) {
          if (cacheKey.includes(name)) { hit = true; break; }
        }
        if (hit) {
          mdCache.delete(cacheKey);
          mdCacheImgKeys.delete(cacheKey);
          mdCacheMathKeys.delete(cacheKey);
          mdCacheCiteKeys.delete(cacheKey);
          mdCacheWorkerKeys.delete(cacheKey);
        }
      }
    }
  }
  const INLINE_WORKER_NAME_RE = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;
  let _bareWorkerNamesKey = "";
  let _bareWorkerRe = null;
  let _bareWorkerByNameRef = null;
  let _bareAgentByNameRef = null;
  function getBareInlineWorkerRe() {
    const byName = getWorkerLookup().byName;
    const agentMap = getAgentByName();
    if (_bareWorkerByNameRef === byName && _bareAgentByNameRef === agentMap) {
      return _bareWorkerRe;
    }
    _bareWorkerByNameRef = byName;
    _bareAgentByNameRef = agentMap;
    const names = [];
    const seen = new Set();
    const addName = (raw) => {
      if (!raw || raw === ROUTER || raw.length < 2 || raw.length > 64 || seen.has(raw)) return;
      if (!INLINE_WORKER_NAME_RE.test(raw)) return;
      seen.add(raw);
      names.push(raw);
    };
    for (const name of byName.keys()) addName(name);
    for (const [name, a] of agentMap) {
      if (a && a.is_agent && a.name !== ROUTER) addName(name);
    }
    if (!names.length) {
      _bareWorkerNamesKey = "";
      _bareWorkerRe = null;
      return null;
    }
    names.sort((a, b) => (b.length - a.length) || (a < b ? -1 : a > b ? 1 : 0));
    const key = names.join("\u001f");
    if (key !== _bareWorkerNamesKey) {
      _bareWorkerNamesKey = key;
      const alt = names.map(escRegex).join("|");
      _bareWorkerRe = new RegExp(`(^|[^A-Za-z0-9_\\-/.\\\\])(${alt})(?![A-Za-z0-9_\\-/\\\\]|\\.[A-Za-z0-9_])`, "g");
    }
    return _bareWorkerRe;
  }
  function renderInlineWorkerLink(wk, labelHtml) {
    const href = wk.paneId ? `#/p/${encodeURIComponent(wk.paneId)}` : `#/w/${encodeURIComponent(wk.name)}`;
    const tip = tx("worker.viewTaskTip", "查看任务：{name}", { name: wk.label && wk.label !== wk.name ? `${wk.label} (${wk.name})` : wk.name });
    return `<a class="worker-link has-code-link" href="${href}" data-open-worker="${esc(wk.name)}" data-worker-status="${esc(wk.status || "idle")}" title="${esc(tip)}"><code class="code-link">${labelHtml}</code></a>`;
  }
  function resolveInlineWorker(raw) {
    if (!raw || raw === ROUTER || raw.length < 2 || raw.length > 64) return null;
    if (!INLINE_WORKER_NAME_RE.test(raw)) return null;
    const w = getWorkerLookup().byName.get(raw) || null;
    if (w) return { name: raw, label: workerDisplayName(w), paneId: paneOf(raw) || (!w.ended ? w.pane_id || "" : ""), status: workerLinkStatus(w, null) };
    const a = getAgentByName().get(raw) || null;
    if (a && a.is_agent && a.name !== ROUTER) return { name: raw, label: title(a), paneId: a.pane_id || "", status: workerLinkStatus(null, a) };
    return null;
  }
  function invalidateMdCacheForImage(p) {
    if (!p || !mdCacheImgKeys.size) return;
    const baseName = p.split("/").pop() || "";
    for (const k of [...mdCacheImgKeys]) {
      const rendered = mdCache.get(k);
      if (rendered === undefined) { mdCacheImgKeys.delete(k); continue; }
      if (k.includes(p) || (baseName && k.includes(baseName)) || rendered.includes(p)) {
        mdCache.delete(k);
        mdCacheImgKeys.delete(k);
        mdCacheMathKeys.delete(k);
        mdCacheCiteKeys.delete(k);
        mdCacheWorkerKeys.delete(k);
      }
    }
  }
  function parseMdCacheKey(cacheKey) {
    let s = cacheKey;
    let basePath = "";
    if (s.startsWith("\u0004")) {
      const end = s.indexOf("\u0005");
      if (end > 0) {
        basePath = s.slice(1, end);
        s = s.slice(end + 1);
      }
    }
    const baseOpts = basePath ? { basePath } : null;
    if (!s.startsWith("\u0002")) return { rawKey: s, opts: baseOpts };
    const rest = s.slice(1);
    const sep = rest.indexOf("\u0003");
    if (sep >= 0) {
      const exStr = rest.slice(0, sep);
      const excludePathImages = exStr ? new Set(exStr.split("\u001f").filter(Boolean)) : null;
      return { rawKey: rest.slice(sep + 1), opts: { ...(baseOpts || {}), includePathImages: true, excludePathImages } };
    }
    return { rawKey: rest, opts: { ...(baseOpts || {}), includePathImages: true } };
  }
  function currentMdCiteSig() {
    const pIds = [...activeCardPendingIdSet()].sort().join(",");
    const dis = dismissedLocal.size ? [...dismissedLocal].join(",") : "";
    const pk = pickedReplyOpts.size ? [...pickedReplyOpts.keys()].join(",") : "";
    const knownLen = typeof allKnownEntries === "function" ? (allKnownEntries()?.length || 0) : 0;
    return `${curLang()}|${knownLen}|${pIds}|${dis}|${pk}`;
  }
  function syncMdCiteCache() {
    if (!mdCacheCiteKeys.size) return;
    const sig = currentMdCiteSig();
    if (sig === _mdCiteSyncSig) return;
    _mdCiteSyncSig = sig;
    for (const cacheKey of [...mdCacheCiteKeys]) {
      mdCache.delete(cacheKey);
      mdCacheImgKeys.delete(cacheKey);
      mdCacheMathKeys.delete(cacheKey);
      mdCacheWorkerKeys.delete(cacheKey);
      mdCacheCiteKeys.delete(cacheKey);
    }
  }
  function md(src, opts = null) {
    const rawKey = String(src || "");
    if (opts && opts.untrustedBasic) {
      if (opts.noCache) return mdRender(rawKey, opts);
      let safeOut = mdUntrustedBasicCache.get(rawKey);
      if (safeOut === undefined) {
        safeOut = mdRender(rawKey, opts);
        if (mdUntrustedBasicCache.size > 2000) {
          mdUntrustedBasicCache.delete(mdUntrustedBasicCache.keys().next().value);
        }
        mdUntrustedBasicCache.set(rawKey, safeOut);
      }
      return safeOut;
    }
    syncMdWorkerCache();
    syncMdCiteCache();
    if (opts && opts.noCache) {
      return mdRender(rawKey, opts);
    }
    const includePathImages = !!(opts && opts.includePathImages);
    const basePath = opts && typeof opts.basePath === "string" ? opts.basePath.trim() : "";
    const exArr = includePathImages && opts?.excludePathImages?.size ? [...opts.excludePathImages].sort() : null;
    const basePrefix = basePath ? "\u0004" + basePath + "\u0005" : "";
    const key = basePrefix + (includePathImages
      ? (exArr ? "\u0002" + exArr.join("\u001f") + "\u0003" + rawKey : "\u0002" + rawKey)
      : rawKey);
    let out = mdCache.get(key);
    if (out === undefined) {
      const prevCands = _mdCurWorkerCandidates;
      const cands = new Set();
      _mdCurWorkerCandidates = cands;
      try {
        out = mdRender(rawKey, opts);
      } finally {
        _mdCurWorkerCandidates = prevCands;
      }
      if (mdCache.size > 8000) {
        const oldest = mdCache.keys().next().value;
        mdCache.delete(oldest);
        mdCacheImgKeys.delete(oldest);
        mdCacheMathKeys.delete(oldest);
        mdCacheCiteKeys.delete(oldest);
        mdCacheWorkerKeys.delete(oldest);
      }
      mdCache.set(key, out);
      if (out.includes("md-thumb") || out.includes("md-img-btn")) mdCacheImgKeys.add(key);
      if (out.includes("md-math-pending")) mdCacheMathKeys.add(key);
      if (out.includes("cite-pill")) {
        mdCacheCiteKeys.add(key);
        _mdCiteSyncSig = currentMdCiteSig();
      }
      if (cands.size) mdCacheWorkerKeys.set(key, cands);
    }
    return out;
  }
  let mathHydrating = false;
  function hydratePendingMath(root) {
    const scope = root || (typeof document !== "undefined" ? document : null);
    if (!scope || typeof scope.querySelectorAll !== "function") return;
    const pending = [];
    if (scope.classList?.contains?.("md-math-pending") && (scope.dataset?.tex || scope.getAttribute?.("data-tex"))) {
      pending.push(scope);
    }
    for (const p of scope.querySelectorAll(".md-math-pending[data-tex]") || []) pending.push(p);
    if (!pending.length) return;
    const getK = () => (typeof katex !== "undefined" ? katex : (typeof globalThis !== "undefined" ? globalThis.katex : null));
    const applyAll = () => {
      const k = getK();
      if (!k || typeof k.renderToString !== "function") return;
      for (const cacheKey of [...mdCacheMathKeys]) {
        mdCacheMathKeys.delete(cacheKey);
        if (!mdCache.has(cacheKey)) continue;
        const { rawKey, opts } = parseMdCacheKey(cacheKey);
        const prevCands = _mdCurWorkerCandidates;
        const cands = new Set();
        _mdCurWorkerCandidates = cands;
        let freshHtml = "";
        try {
          freshHtml = mdRender(rawKey, opts);
        } finally {
          _mdCurWorkerCandidates = prevCands;
        }
        mdCache.set(cacheKey, freshHtml);
        if (freshHtml.includes("md-thumb") || freshHtml.includes("md-img-btn")) mdCacheImgKeys.add(cacheKey);
        if (cands.size) mdCacheWorkerKeys.set(cacheKey, cands);
      }
      const docNodes = (typeof document !== "undefined" && typeof document.querySelectorAll === "function")
        ? document.querySelectorAll(".md-math-pending[data-tex]")
        : pending;
      withCollieStreamScrollAnchor($("#super-thread"), () => {
        for (const el of [...docNodes]) {
          if (el.isConnected === false) continue;
          const tex = el.dataset?.tex || "";
          if (!tex) continue;
          const rendered = renderMath(tex, el.dataset?.display === "1", el.dataset?.inlineWrap === "1");
          const parsed = parseSuperNode(rendered);
          if (parsed && el.parentNode) {
            if (typeof el.replaceWith === "function") el.replaceWith(parsed);
            else el.parentNode.replaceChild(parsed, el);
          }
        }
      });
      reconcileActiveThreadScrollPins();
    };
    const kNow = getK();
    if (kNow && typeof kNow.renderToString === "function") {
      applyAll();
      return;
    }
    if (mathHydrating) return;
    mathHydrating = true;
    ensureKaTeX().then((k) => {
      mathHydrating = false;
      if (k && typeof k.renderToString === "function") applyAll();
    }).catch(() => { mathHydrating = false; });
  }
  const URL_RE = /(?<![A-Za-z0-9_\/])https?:\/\/[^\x00-\x20<>\x7f-\uffff]+/g;
  const unesc = (s) => s.replace(/&(amp|lt|gt|quot|#39);/g, (m) => ({ "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": '"', "&#39;": "'" }[m]));
  const urlLabel = (u) => {
    const s = u.replace(/^https?:\/\//, "").replace(/\/$/, "");
    return s.length > 42 ? s.slice(0, 40) + "…" : s;
  };
  const ICON_EP_PR = '<svg class="ep-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="4.5" cy="3.75" r="1.75"/><circle cx="4.5" cy="12.25" r="1.75"/><circle cx="11.5" cy="12.25" r="1.75"/><path d="M4.5 5.5v5M11.5 10.5V6.25a2 2 0 0 0-2-2H8"/><path d="M9.5 2.75 8 4.25l1.5 1.5"/></svg>';
  const ICON_EP_ISSUE = '<svg class="ep-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><circle cx="8" cy="8" r="5.5"/><circle cx="8" cy="8" r="1.25" fill="currentColor" stroke="none"/></svg>';
  const ICON_EP_RELEASE = '<svg class="ep-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.75 7.6V3.5a.75.75 0 0 1 .75-.75h4.1a.75.75 0 0 1 .53.22l5.15 5.15a1 1 0 0 1 0 1.41l-3.75 3.75a1 1 0 0 1-1.41 0L2.97 8.13a.75.75 0 0 1-.22-.53Z"/><circle cx="5.75" cy="5.75" r=".85" fill="currentColor" stroke="none"/></svg>';
  function parseGitEntityUrl(rawUrl) {
    let u;
    try { u = new URL(rawUrl); } catch { return null; }
    if (u.protocol !== "http:" && u.protocol !== "https:") return null;
    const host = (u.hostname || "").toLowerCase();
    const isGitHub = host === "github.com" || host === "www.github.com";
    const isGitLab = host === "gitlab.com" || host === "www.gitlab.com" || host.startsWith("gitlab.");
    if (!isGitHub && !isGitLab) return null;
    const segs = u.pathname.replace(/^\/+|\/+$/g, "").split("/").filter(Boolean);
    const safeDecode = (s) => { try { return decodeURIComponent(s); } catch { return s; } };
    if (isGitHub) {
      if (segs.length < 4) return null;
      const [owner, repo, kindSeg, idSeg] = segs;
      if (!/^[\w.-]+$/.test(owner) || !/^[\w.-]+$/.test(repo)) return null;
      const prefix = `${owner}/${repo}`;
      if (kindSeg === "pull" && /^\d+$/.test(idSeg) && (segs.length === 4 || (segs.length === 5 && /^(?:files|commits|checks)$/.test(segs[4])))) {
        return { kind: "pr", prefix, sep: "#", ref: idSeg, icon: ICON_EP_PR, kindAria: tx("md.entityPr", "Pull Request") };
      }
      if (kindSeg === "issues" && /^\d+$/.test(idSeg) && segs.length === 4) {
        return { kind: "issue", prefix, sep: "#", ref: idSeg, icon: ICON_EP_ISSUE, kindAria: tx("md.entityIssue", "Issue") };
      }
      if (kindSeg === "releases" && idSeg === "tag" && segs.length === 5 && segs[4]) {
        const tag = safeDecode(segs[4]);
        if (!tag || /[<>"'\s]/.test(tag)) return null;
        return { kind: "release", prefix, sep: "@", ref: tag, icon: ICON_EP_RELEASE, kindAria: tx("md.entityRelease", "Release") };
      }
      return null;
    }
    const dashIdx = segs.indexOf("-");
    let repoSegs, rest;
    if (dashIdx >= 2 && dashIdx + 2 < segs.length) {
      repoSegs = segs.slice(0, dashIdx);
      rest = segs.slice(dashIdx + 1);
    } else {
      const kIdx = segs.findIndex((s, i) => i >= 2 && (s === "merge_requests" || s === "issues" || s === "releases"));
      if (kIdx < 2 || kIdx + 1 >= segs.length) return null;
      repoSegs = segs.slice(0, kIdx);
      rest = segs.slice(kIdx);
    }
    if (repoSegs.length < 2 || repoSegs.some((s) => !/^[\w.-]+$/.test(s))) return null;
    const prefix = repoSegs.length <= 2 ? repoSegs.join("/") : repoSegs.slice(-2).join("/");
    const [kindSeg, idSeg] = rest;
    if (kindSeg === "merge_requests" && /^\d+$/.test(idSeg) && (rest.length === 2 || (rest.length === 3 && /^(?:diffs|commits|pipelines)$/.test(rest[2])))) {
      return { kind: "mr", prefix, sep: "!", ref: idSeg, icon: ICON_EP_PR, kindAria: tx("md.entityMr", "Merge Request") };
    }
    if (kindSeg === "issues" && /^\d+$/.test(idSeg) && rest.length === 2) {
      return { kind: "issue", prefix, sep: "#", ref: idSeg, icon: ICON_EP_ISSUE, kindAria: tx("md.entityIssue", "Issue") };
    }
    if (kindSeg === "releases" && idSeg && rest.length === 2) {
      const tag = safeDecode(idSeg);
      if (!tag || /[<>"'\s]/.test(tag)) return null;
      return { kind: "release", prefix, sep: "@", ref: tag, icon: ICON_EP_RELEASE, kindAria: tx("md.entityRelease", "Release") };
    }
    return null;
  }
  function renderGitEntityPill(rawUrl, ent) {
    const eu = esc(rawUrl);
    const fullLabel = `${ent.prefix}${ent.sep}${ent.ref}`;
    return `<a class="url entity-pill is-${ent.kind}" href="${eu}" target="_blank" rel="noopener noreferrer" title="${eu}" aria-label="${esc(`${ent.kindAria} ${fullLabel}`)}">${ent.icon}<span class="ep-text"><span class="ep-repo">${esc(ent.prefix)}</span><span class="ep-ref">${esc(ent.sep + ent.ref)}</span></span></a>`;
  }
  const ICON_CITE_ARROW = `<svg class="cite-ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M11.2 11.2 4.8 4.8"/><path d="M9.6 4.8H4.8v4.8"/></svg>`;
  function findCiteTargetEntry(eid) {
    if (!eid || typeof allKnownEntries !== "function") return null;
    const entries = allKnownEntries();
    if (!Array.isArray(entries) || !entries.length) return null;
    if (_citeKnownRef !== entries || _citeKnownLen !== entries.length) {
      const m = new Map();
      for (let i = 0; i < entries.length; i++) {
        const x = entries[i];
        if (x?.id) m.set(x.id, x);
      }
      _citeKnownRef = entries;
      _citeKnownLen = entries.length;
      _citeKnownMap = m;
    }
    const hit = _citeKnownMap.get(eid) || null;
    if (hit && typeof isHiddenSuperEntry === "function" && isHiddenSuperEntry(hit) && typeof resolveVisibleEntryId === "function") {
      const visId = resolveVisibleEntryId(eid, entries);
      if (visId && visId !== eid) return _citeKnownMap.get(visId) || hit;
    }
    return hit;
  }
  function isCiteTargetOpenPending(target, eid) {
    if (!target || target.role !== "collie" || !eid) return false;
    if (!Array.isArray(target.options) || !target.options.some((o) => typeof o === "string" && o.trim())) return false;
    if (target.pick || dismissedLocal.has(eid) || pickedReplyOpts.has(eid) || sup.dismissed?.[eid]) return false;
    if (sup.hasPending) return activeCardPendingIdSet().has(eid);
    const entries = typeof allKnownEntries === "function" ? allKnownEntries() : null;
    return !(Array.isArray(entries) && entries.some((x) => x?.role === "user" && x.re?.entry === eid));
  }
  function citeEntrySummary(raw) {
    const s = stripInlineStatusBadges(String(raw || "").replace(/```[\s\S]*?```/g, " "))
      .replace(MD_MARK_RE, "$1")
      .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
      .replace(/[*`~#>]+|__/g, "")
      .replace(/\s+/g, " ")
      .trim();
    return s.length > 48 ? s.slice(0, 48).trimEnd() + "…" : s;
  }
  function buildCitePillMeta(labelRaw, eid) {
    const target = findCiteTargetEntry(eid);
    const isPending = isCiteTargetOpenPending(target, target?.id || eid);
    const when = target?.at ? sepTime(target.at) : "";
    const sum = target?.text ? citeEntrySummary(target.text) : "";
    const fallback = tx("collie.citeJumpFallback", "跳转到历史消息");
    const tip = target ? ([when, sum].filter(Boolean).join(" · ") || fallback) : fallback;
    const aria = isPending
      ? (when
        ? tx("collie.citeAriaPendingAt", "{label}（待拍板），跳转到 {when} 的消息", { label: labelRaw, when })
        : tx("collie.citeAriaPending", "{label}（待拍板），跳转到历史消息", { label: labelRaw }))
      : (when
        ? tx("collie.citeAriaAt", "{label}，跳转到 {when} 的消息", { label: labelRaw, when })
        : tx("collie.citeAria", "{label}，跳转到历史消息", { label: labelRaw }));
    return { tip, aria, isPending };
  }
  function renderInlineCitePill(labelRaw, eid) {
    const { tip, aria, isPending } = buildCitePillMeta(labelRaw, eid);
    const dot = isPending ? `<span class="cite-pending-dot" aria-hidden="true"></span>` : "";
    return `<a class="cite-pill" href="#${esc(eid)}" data-goto="${esc(eid)}" title="${esc(tip)}" aria-label="${esc(aria)}">${ICON_CITE_ARROW}<span class="cite-lbl">${esc(labelRaw)}</span>${dot}</a>`;
  }
  function sanitizeBasicHttpUrl(escapedUrl) {
    let s = String(escapedUrl || "").trim();
    if (s.startsWith("&lt;") && s.endsWith("&gt;")) s = s.slice(4, -4).trim();
    if (!s || /[\u0000-\u0020\u007f]/.test(s)) return "";
    const raw = unesc(s).trim();
    if (!raw || /[\u0000-\u0020\u007f<>"'`]/.test(raw)) return "";
    let parsed;
    try {
      parsed = new URL(raw);
    } catch {
      return "";
    }
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return "";
    if (!parsed.hostname || isNonUrlLocalHost(parsed.hostname)) return "";
    return raw;
  }
  const linkifyUrlMatch = (m, untrustedBasic = false) => {
    const raw = unesc(m);
    const cut = raw.search(/[<>"`]/);
    let u = cut < 0 ? raw : raw.slice(0, cut);
    const rest = cut < 0 ? "" : raw.slice(cut);
    let tail = "";
    const count = (x, ch) => x.split(ch).length - 1;
    while (u.length) {
      if (/[.,;:!?'*~]$/.test(u) ||
          (u.endsWith(")") && count(u, "(") < count(u, ")")) ||
          (u.endsWith("]") && count(u, "[") < count(u, "]"))) {
        tail = u.slice(-1) + tail;
        u = u.slice(0, -1);
      } else break;
    }
    if (!/^https?:\/\/[^\/.\s]/.test(u)) return null;
    try {
      const parsed = new URL(u);
      if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
      if (isNonUrlLocalHost(parsed.hostname)) return null;
    } catch {
      return null;
    }
    if (!untrustedBasic) {
      const ent = parseGitEntityUrl(u);
      if (ent) {
        return {
          anchor: renderGitEntityPill(u, ent),
          suffix: esc(tail + rest),
        };
      }
    }
    const eu = esc(u);
    return {
      anchor: `<a class="url" href="${eu}" target="_blank" rel="noopener noreferrer" title="${eu}">${esc(urlLabel(u))}</a>`,
      suffix: esc(tail + rest),
    };
  };
  const FILE_LINE_RE = /(?<![A-Za-z0-9_/.~:\\-])((?:~\/|\/|\.\/)?(?:[\w.\-+@%~]+\/)+[\w.\-+@%~]+\.[A-Za-z][A-Za-z0-9]{0,9}(?:#L\d+(?:-L?\d+)?|:\d+(?:[-:]\d+)?))(?![A-Za-z0-9_\/])/g;
  const REL_FILE_RE = /(^|[\s(（：，、；>;])((?:\.\.?\/)(?:[\w.\-+@%~\u4e00-\u9fff]+\/)*[\w.\-+@%~\u4e00-\u9fff]+\.[A-Za-z][A-Za-z0-9]{0,9}(?:#L\d+(?:-L?\d+)?|#[\w.\-]+|:\d+(?:[-:]\d+)?)?)(?![\w\/])/g;
  const KNOWN_INLINE_EXT_RE = /\.(?:md|markdown|mdx|html?|csv|tsv|txt|pdf|json|ya?ml|toml|xml|js|mjs|cjs|ts|tsx|jsx|go|py|rs|java|kt|c|cc|cpp|h|hpp|sh|bash|zsh|sql|css|scss|ini|env|rb|php|swift|dart|vue|svelte|diff|patch|log|png|jpe?g|webp|gif|svg|avif|mp4|mov|webm|m4v)$/i;
  function parseFileLineRef(raw, basePath = "") {
    if (!raw || /[\s<>"'`*?;$&|()\\]/.test(raw)) return null;
    let src = raw;
    if (basePath && /^file:\/\//i.test(src)) {
      const rest = src.slice(7);
      if (/^localhost\//i.test(rest)) src = rest.slice(9);
      else if (rest.startsWith("/") || rest.startsWith("~/")) src = rest;
      else return null;
    }
    if (src.includes("://") || src.includes("//")) return null;
    const lm = src.match(/(?:#L(\d+(?:-L?\d+)?)|:(\d+(?:[-:]\d+)?))$/i);
    if (!lm) return null;
    const lineRaw = lm[1] || lm[2];
    const lineSuffix = lm[0];
    const base = src.slice(0, -lineSuffix.length);
    if (!base || base.startsWith("http:") || base.startsWith("https:") || isNonLinkLocalPath(base)) return null;
    if (basePath) {
      if (!base.includes("/")) return null;
      if (!/^(?:~\/|\/|\.\.?\/)?(?:[\w.\-+@%~\u4e00-\u9fff]+\/)*[\w.\-+@%~\u4e00-\u9fff]*[A-Za-z0-9_\u4e00-\u9fff][\w.\-+@%~\u4e00-\u9fff]*\.[A-Za-z][A-Za-z0-9]{0,9}$/.test(base)) {
        return null;
      }
      const isAbs = base.startsWith("/") || base.startsWith("~/");
      const resolved = isAbs ? normalizeLocalPath(base, "") : normalizeLocalPath(base, basePath);
      if (!resolved) return null;
      return {
        path: resolved,
        rawPath: isAbs ? "" : base,
        displayPath: base,
        line: lineRaw,
        displayLine: lm[1] ? "#L" + lm[1] : ":" + lm[2],
      };
    }
    if (!/^(?:~\/|\/|\.\/)?(?:[\w.\-+@%~\u4e00-\u9fff]+\/)+[\w.\-+@%~\u4e00-\u9fff]*[A-Za-z0-9_\u4e00-\u9fff][\w.\-+@%~\u4e00-\u9fff]*\.[A-Za-z][A-Za-z0-9]{0,9}$/.test(base)) {
      return null;
    }
    const body = base.replace(/^(?:~\/|\/|\.\/)/, "");
    const segs = body.split("/");
    if (segs.some((seg) => !seg || seg === "." || /^\.{2,}$/.test(seg))) return null;
    return { path: base, line: lineRaw, displayLine: lm[1] ? "#L" + lm[1] : ":" + lm[2] };
  }
  function renderFileLinePill(ref) {
    const ep = esc(ref.path);
    const dispRaw = ref.displayPath || ref.path;
    const disp = esc(dispRaw);
    const rawAttr = ref.rawPath && ref.rawPath !== ref.path ? ` data-raw-path="${esc(ref.rawPath)}"` : "";
    const tip = tx("md.openFileLine", "打开文件 {path} 第 {line} 行", { path: ref.path, line: ref.line });
    const parts = compactFilePathParts(dispRaw);
    if (!parts.compact) {
      return `<a ${fileLinkAttrs(ref.path, ep, esc(tip), "has-code-link")}${rawAttr} data-line="${esc(ref.line)}"><code class="code-link is-fref"><span class="fref-path">${disp}</span><span class="fref-line">${esc(ref.displayLine)}</span></code></a>`;
    }
    const dirTail = parts.dir ? `<span class="fpath-sep" aria-hidden="true">·</span><span class="fpath-dir">${esc(parts.dir)}</span>` : "";
    return `<a ${fileLinkAttrs(ref.path, ep, esc(tip), "has-code-link is-compact-path")}${rawAttr} data-line="${esc(ref.line)}"><code class="code-link is-fref is-compact-path"><span class="fref-path"><span class="fpath-name">${esc(parts.name)}</span></span><span class="fref-line">${esc(ref.displayLine)}</span>${dirTail}</code></a>`;
  }
  function parseInlineCodePath(raw, basePath = "") {
    if (!raw || /[\s<>"'`*?;$&|()\\]/.test(raw)) return "";
    if (!basePath) {
      if (raw.includes("://") || raw.includes("//")) return "";
      const base = raw.replace(/(?:#L\d+(?:-L?\d+)?|:\d+(?:[-:]\d+)?)$/i, "");
      if (!/^(?:~\/(?:[\w.\-+@%~\u4e00-\u9fff]+\/)*|\/(?:[\w.\-+@%~\u4e00-\u9fff]+\/)+)[\w.\-+@%~\u4e00-\u9fff]*[A-Za-z0-9_\u4e00-\u9fff][\w.\-+@%~\u4e00-\u9fff]*\.[A-Za-z][A-Za-z0-9]{0,9}$/.test(base)) {
        return "";
      }
      if (isNonLinkLocalPath(base)) return "";
      const segs = (base.startsWith("~/") ? base.slice(2) : base.slice(1)).split("/");
      if (segs.some((seg) => !seg || seg === "." || /^\.{2,}$/.test(seg))) return "";
      return base;
    }
    const parsed = parseLocalLinkTarget(raw, { allowRelative: true });
    if (!parsed) return "";
    const p = parsed.path;
    if (!p.includes("/") || isNonLinkLocalPath(p)) return "";
    if (p.startsWith("~/") || p.startsWith("/")) {
      if (!/^(?:~\/(?:[\w.\-+@%~\u4e00-\u9fff]+\/)*|\/(?:[\w.\-+@%~\u4e00-\u9fff]+\/)+)[\w.\-+@%~\u4e00-\u9fff]*[A-Za-z0-9_\u4e00-\u9fff][\w.\-+@%~\u4e00-\u9fff]*\.[A-Za-z][A-Za-z0-9]{0,9}$/.test(p)) {
        return "";
      }
      const resolved = normalizeLocalPath(p, "");
      return resolved ? { path: resolved, rawPath: "" } : "";
    }
    if (p.startsWith("./") || p.startsWith("../")) {
      if (!/^(?:\.\.?\/)+(?:[\w.\-+@%~\u4e00-\u9fff]+\/)*[\w.\-+@%~\u4e00-\u9fff]*[A-Za-z0-9_\u4e00-\u9fff][\w.\-+@%~\u4e00-\u9fff]*\.[A-Za-z][A-Za-z0-9]{0,9}$/.test(p)) {
        return "";
      }
      const resolved = normalizeLocalPath(p, basePath);
      return resolved ? { path: resolved, rawPath: p } : "";
    }
    if (!/^(?:[\w.\-+@%~\u4e00-\u9fff]+\/)+[\w.\-+@%~\u4e00-\u9fff]*[A-Za-z0-9_\u4e00-\u9fff][\w.\-+@%~\u4e00-\u9fff]*\.[A-Za-z][A-Za-z0-9]{0,9}$/.test(p)) {
      return "";
    }
    if (!KNOWN_INLINE_EXT_RE.test(p)) return "";
    const resolved = normalizeLocalPath(p, basePath);
    return resolved ? { path: resolved, rawPath: p } : "";
  }
  function isPureHttpUrl(raw) {
    if (!/^https?:\/\/[^\x00-\x20<>"'`]+$/i.test(raw)) return false;
    try {
      const u = new URL(raw);
      if (u.protocol !== "http:" && u.protocol !== "https:") return false;
      const h = u.hostname;
      if (!h || h.startsWith(".") || h.endsWith(".") || isNonUrlLocalHost(h)) return false;
      return h === "localhost" || h.includes(".") || h.startsWith("[") || Boolean(u.port);
    } catch {
      return false;
    }
  }
  const CM_ESC_ENTITY_RE = /^(?:&amp;|&lt;|&gt;|&quot;|&#39;)/;
  const CM_ESC_PUNCT_RE = /^[!#$%()*+,\-.\/:;=?@\[\\\]^_`{|}~]/;
  const isEscapedAt = (s, idx) => {
    let bs = 0;
    for (let k = idx - 1; k >= 0 && s[k] === "\\"; k--) bs++;
    return (bs & 1) === 1;
  };
  const hasUnescapedToken = (s, token) => {
    for (let p = s.indexOf(token); p >= 0; p = s.indexOf(token, p + token.length)) {
      if (!isEscapedAt(s, p)) return true;
    }
    return false;
  };
  function looksLikeLatexMath(raw) {
    const s = String(raw || "").trim();
    if (!s || /https?:\/\//i.test(s)) return false;
    if (/\\(?:[A-Za-z]+|[,;:!{}|%#$&_])/.test(s)) return true;
    if (/[=^_+<>~±×÷≈≠≤≥∞∑∫√∂∇∈∉⊂⊆∪∩∀∃→←↔⇒⇔α-ωΑ-Ω]/.test(s)) return true;
    if (/(?:^|\s)-\s*[A-Za-z0-9(\\]|(?<![A-Za-z])[A-Za-z0-9)\]]\s*-\s*(?:\d+|[A-Za-z](?![A-Za-z])|[(\\]|[A-Za-z]\()/.test(s)) return true;
    if (/^(?:\d+(?:\.\d+)?|[A-Za-z])(?:\s*[\/\*]\s*(?:\d+(?:\.\d+)?|[A-Za-z]))+$/.test(s)) return true;
    if (/^(?:\d+[A-Za-z]['′]?|[A-Za-z]['′]?(?:\s*,\s*[A-Za-z]['′]?)*|[A-Za-z]\([^()\n]+\)|\|[^|\n]+\|)$/.test(s)) return true;
    return false;
  }
  function renderMath(tex, displayMode, inlineWrap = false) {
    const src = String(tex || "").trim();
    if (!src) return "";
    const k = typeof katex !== "undefined" ? katex : (typeof globalThis !== "undefined" ? globalThis.katex : null);
    if (k && typeof k.renderToString === "function") {
      try {
        const html = k.renderToString(src, {
          displayMode: !!displayMode,
          throwOnError: false,
          errorColor: "var(--attn)",
          strict: "ignore",
          trust: false,
          maxSize: 20,
          maxExpand: 1000,
        });
        if (displayMode) {
          return inlineWrap
            ? `<span class="md-math-block" role="region" aria-label="${esc(tx("md.mathAria", "数学公式"))}">${html}</span>`
            : `<div class="md-math-block" tabindex="0" role="region" aria-label="${esc(tx("md.mathAria", "数学公式"))}">${html}</div>`;
        }
        return `<span class="md-math">${html}</span>`;
      } catch {}
    }
    const escTex = esc(src);
    return displayMode
      ? (inlineWrap
        ? `<span class="md-math-block md-math-pending md-math-fallback" data-tex="${escTex}" data-display="1" data-inline-wrap="1" role="region" aria-label="${esc(tx("md.mathAria", "数学公式"))}"><code>${escTex}</code></span>`
        : `<div class="md-math-block md-math-pending md-math-fallback" data-tex="${escTex}" data-display="1" tabindex="0" role="region" aria-label="${esc(tx("md.mathAria", "数学公式"))}"><code>${escTex}</code></div>`)
      : `<span class="md-math md-math-pending md-math-fallback" data-tex="${escTex}" data-display="0"><code>${escTex}</code></span>`;
  }
  function extractMathBlocks(text, blocks) {
    const rawLines = text.split("\n");
    const outLines = [];
    for (let i = 0; i < rawLines.length; i++) {
      const line = rawLines[i];
      const trimmed = line.trim();
      if (trimmed.startsWith("$$")) {
        if (trimmed.length > 4 && trimmed.endsWith("$$") && !isEscapedAt(trimmed, trimmed.length - 2)) {
          const inner = trimmed.slice(2, -2);
          if (inner.trim() && !hasUnescapedToken(inner, "$$")) {
            blocks.push(renderMath(inner, true));
            outLines.push(`${line.match(/^[ \t]*/)[0]}\u0000${blocks.length - 1}\u0000`);
            continue;
          }
        }
        const afterOpen = trimmed.slice(2);
        if (!hasUnescapedToken(afterOpen, "$$")) {
          let matched = false;
          for (let j = i + 1; j < rawLines.length; j++) {
            const nextTrim = rawLines[j].trim();
            if (!nextTrim || /^\u0000\d+\u0000$/.test(nextTrim)) break;
            const rt = rawLines[j].trimEnd();
            if (rt.endsWith("$$") && !isEscapedAt(rt, rt.length - 2)) {
              const beforeClose = rt.slice(0, -2);
              if (!hasUnescapedToken(beforeClose, "$$")) {
                const expr = [afterOpen, ...rawLines.slice(i + 1, j), beforeClose].join("\n").trim();
                if (expr) {
                  blocks.push(renderMath(expr, true));
                  outLines.push(`${line.match(/^[ \t]*/)[0]}\u0000${blocks.length - 1}\u0000`);
                  i = j;
                  matched = true;
                }
              }
              break;
            }
            if (hasUnescapedToken(rawLines[j], "$$")) break;
          }
          if (matched) continue;
        }
      } else if (trimmed.startsWith("\\[")) {
        if (trimmed.length > 4 && trimmed.endsWith("\\]") && !isEscapedAt(trimmed, trimmed.length - 2)) {
          const inner = trimmed.slice(2, -2);
          if (!hasUnescapedToken(inner, "\\]") && looksLikeLatexMath(inner)) {
            blocks.push(renderMath(inner, true));
            outLines.push(`${line.match(/^[ \t]*/)[0]}\u0000${blocks.length - 1}\u0000`);
            continue;
          }
        }
        const afterOpen = trimmed.slice(2);
        if (!hasUnescapedToken(afterOpen, "\\]")) {
          let matched = false;
          for (let j = i + 1; j < rawLines.length; j++) {
            const nextTrim = rawLines[j].trim();
            if (!nextTrim || /^\u0000\d+\u0000$/.test(nextTrim)) break;
            const rt = rawLines[j].trimEnd();
            if (rt.endsWith("\\]") && !isEscapedAt(rt, rt.length - 2)) {
              const beforeClose = rt.slice(0, -2);
              if (!hasUnescapedToken(beforeClose, "\\]")) {
                const expr = [afterOpen, ...rawLines.slice(i + 1, j), beforeClose].join("\n").trim();
                if (looksLikeLatexMath(expr)) {
                  blocks.push(renderMath(expr, true));
                  outLines.push(`${line.match(/^[ \t]*/)[0]}\u0000${blocks.length - 1}\u0000`);
                  i = j;
                  matched = true;
                }
              }
              break;
            }
            if (hasUnescapedToken(rawLines[j], "\\]")) break;
          }
          if (matched) continue;
        }
      }
      outLines.push(line);
    }
    return outLines.join("\n");
  }
  const findLatexClose = (s, start, closeCh) => {
    for (let j = start; j < s.length; j++) {
      const ch = s[j];
      if (ch === "`") return -1;
      if (ch === "\\") {
        if (s[j + 1] === closeCh) return j;
        j++;
      }
    }
    return -1;
  };
  const findDoubleDollarClose = (s, start) => {
    for (let j = start; j < s.length - 1; j++) {
      if (s[j] === "`") return -1;
      if (s[j] === "\\") { j++; continue; }
      if (s[j] === "$" && s[j + 1] === "$") return j;
    }
    return -1;
  };
  const findDollarClose = (s, start) => {
    let braces = 0;
    for (let j = start; j < s.length; j++) {
      const ch = s[j];
      if (ch === "`") return -1;
      if (ch === "\\") { j++; continue; }
      if (ch === "{") { braces++; continue; }
      if (ch === "}") { if (--braces < 0) return -1; continue; }
      if (ch === "$") {
        if (j === start || braces !== 0) return -1;
        if (s[j + 1] === "$") return -1;
        if (/\s/.test(s[j - 1])) return -1;
        if (j + 1 < s.length && /[A-Za-z0-9_${]/.test(s[j + 1])) return -1;
        return j;
      }
    }
    return -1;
  };
  // ───────────────────────────── rich visuals (lazy offline Mermaid + sandboxed HTML cards)
  const RV_MERMAID_SCRIPT = "vendor/mermaid/mermaid.min.js";
  const ICON_RV_CODE = '<svg viewBox="0 0 24 24" aria-hidden="true"><polyline points="16 18 22 12 16 6"/><polyline points="8 6 2 12 8 18"/></svg>';
  const ICON_RV_VISUAL = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M2 12s3.5-6.5 10-6.5S22 12 22 12s-3.5 6.5-10 6.5S2 12 2 12z"/><circle cx="12" cy="12" r="2.5"/></svg>';
  const ICON_RV_COPY_IMG = '<svg class="ic-copy" viewBox="0 0 24 24" aria-hidden="true"><rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg><svg class="ic-ok" viewBox="0 0 24 24" aria-hidden="true"><path d="M5 13l4 4L19 7"/></svg>';
  const ICON_RV_EXPAND = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M15 4h5v5M9 20H4v-5M20 4l-6 6M4 20l6-6"/></svg>';
  const ICON_RV_DRAWER = '<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M15 4v16"/></svg>';
  const ICON_RV_NEWWIN = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 5h5v5M19 5l-9 9M17 13v4a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V9a2 2 0 0 1 2-2h4"/></svg>';
  const ICON_RV_PAUSE = '<svg class="ico-pause" viewBox="0 0 24 24" aria-hidden="true"><rect x="6.5" y="5" width="3.5" height="14" rx="1"/><rect x="14" y="5" width="3.5" height="14" rx="1"/></svg>';
  const ICON_RV_PLAY = '<svg class="ico-play" viewBox="0 0 24 24" aria-hidden="true" hidden><polygon points="7,5 19,12 7,19" fill="currentColor" stroke="none"/></svg>';
  function richVisualHash(str) {
    const s = String(str || "");
    let h1 = 0x811c9dc5 >>> 0;
    let h2 = (0x9e3779b1 ^ s.length) >>> 0;
    for (let i = 0; i < s.length; i++) {
      const c = s.charCodeAt(i);
      h1 = Math.imul(h1 ^ c, 16777619) >>> 0;
      h2 = Math.imul(h2 ^ ((c + i) & 0xffff), 2246822519) >>> 0;
    }
    return h1.toString(16).padStart(8, "0") + h2.toString(16).padStart(8, "0");
  }
  function measureMdIndent(str, startCol = 0) {
    let w = startCol;
    for (let i = 0; i < str.length; i++) {
      w += str[i] === "\t" ? (4 - (w % 4)) : 1;
    }
    return w - startCol;
  }
  function stripMdIndent(line, cols) {
    if (cols <= 0) return line;
    let w = 0, idx = 0;
    while (idx < line.length && w < cols) {
      const ch = line[idx];
      if (ch === " ") { w += 1; idx++; }
      else if (ch === "\t") { w += (4 - (w % 4)); idx++; }
      else break;
    }
    return line.slice(idx);
  }
  function listItemContentIndent(line) {
    const m = line.match(/^([ \t]*)([-*+•]|\d+[.)])([ \t]+)(.*)$/);
    if (!m) return -1;
    const base = measureMdIndent(m[1]);
    const markerEnd = base + m[2].length;
    const afterCols = measureMdIndent(m[3], markerEnd);
    if (!m[4].trim() || afterCols >= 5) return markerEnd + 1;
    return markerEnd + afterCols;
  }
  function isMarkdownFenceInfo(info) {
    const tag = String(info || "").trim().split(/[\s{:]/)[0].toLowerCase().replace(/^language-/, "");
    return tag === "markdown" || tag === "md" || tag === "mdx";
  }
  function matchNestedFenceOpen(line, fenceCh, minLen, maxIndent) {
    const om = String(line || "").match(/^([ \t]*)(`{3,}|~{3,})(.+)$/);
    if (!om) return null;
    if (om[2][0] !== fenceCh || om[2].length < minLen) return null;
    if (measureMdIndent(om[1]) > maxIndent) return null;
    const nestedInfo = om[3];
    if (!nestedInfo.trim()) return null;
    if (fenceCh === "`" && nestedInfo.includes("`")) return null;
    return { len: om[2].length, isMd: isMarkdownFenceInfo(nestedInfo) };
  }
  function scanFencedBlockEnd(lines, openIdx, indent, fenceCh, fenceLen, info, streaming = false) {
    const maxCloseIndent = Math.max(3, indent);
    const isMdFence = isMarkdownFenceInfo(info);
    const nestedStack = [];
    let firstSkippedClose = -1;
    let j = openIdx + 1;
    for (; j < lines.length; j++) {
      const cur = lines[j];
      if (isMdFence) {
        const top = nestedStack.length ? nestedStack[nestedStack.length - 1] : null;
        if (!top || top.isMd) {
          const nestedOpen = matchNestedFenceOpen(cur, fenceCh, top ? top.len : fenceLen, maxCloseIndent);
          if (nestedOpen) {
            nestedStack.push(nestedOpen);
            continue;
          }
        }
      }
      const cm = cur.match(/^([ \t]*)(`{3,}|~{3,})[ \t]*$/);
      if (cm && cm[2][0] === fenceCh && measureMdIndent(cm[1]) <= maxCloseIndent) {
        if (nestedStack.length > 0) {
          if (firstSkippedClose < 0 && cm[2].length >= fenceLen) firstSkippedClose = j;
          if (cm[2].length >= nestedStack[nestedStack.length - 1].len) nestedStack.pop();
          continue;
        }
        if (cm[2].length >= fenceLen) break;
      }
    }
    if (j >= lines.length && !streaming && firstSkippedClose >= 0) return firstSkippedClose;
    return j;
  }
  function stripFencedBlocks(src, replacement = " ") {
    const lines = String(src || "").replace(/\r\n?/g, "\n").split("\n");
    const out = [];
    let listContentIndent = 0;
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const m = line.match(/^([ \t]*)(`{3,}|~{3,})(.*)$/);
      if (m) {
        const indent = measureMdIndent(m[1]);
        const fenceCh = m[2][0];
        const fenceLen = m[2].length;
        const info = m[3];
        const allowedIndent = listContentIndent > 0 ? listContentIndent + 3 : 3;
        if (indent <= allowedIndent && !(fenceCh === "`" && info.includes("`"))) {
          const j = scanFencedBlockEnd(lines, i, indent, fenceCh, fenceLen, info, false);
          if (replacement) out.push(replacement);
          i = j;
          continue;
        }
      }
      const liCol = listItemContentIndent(line);
      if (liCol > 0) listContentIndent = liCol;
      else if (line.trim() && measureMdIndent((line.match(/^[ \t]*/) || [""])[0]) === 0) listContentIndent = 0;
      out.push(line);
    }
    return out.join("\n");
  }
  function parseHtmlCardInfo(info) {
    const raw = String(info || "").trim();
    if (!raw) return null;
    const tokens = raw.split(/\s+/);
    const first = tokens[0].toLowerCase().replace(/^language-/, "");
    let rest = [];
    if (first === "html-card") {
      rest = tokens.slice(1);
    } else if (first === "html" || first === "htm") {
      let matched = false;
      for (let i = 1; i < tokens.length; i++) {
        const low = tokens[i].toLowerCase();
        if (!matched && (low === "preview" || low === "card")) {
          matched = true;
        } else {
          rest.push(tokens[i]);
        }
      }
      if (!matched) return null;
    } else {
      return null;
    }
    let title = rest.join(" ").trim();
    const tm = title.match(/^title=(?:"([^"]*)"|'([^']*)'|(\S+))$/i);
    if (tm) title = (tm[1] ?? tm[2] ?? tm[3] ?? "").trim();
    return { title };
  }
  const ICON_STEP_DONE = '<svg viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.5 6.2 5 8.7 9.5 3.6"/></svg>';
  const ICON_STEP_ERR = '<svg viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M6 3.1v3.4"/><circle cx="6" cy="9" r=".8" fill="currentColor" stroke="none"/></svg>';
  function parseMetricTone(raw) {
    const t = String(raw || "").trim().toLowerCase();
    return (t === "ok" || t === "warn" || t === "danger" || t === "info") ? t : "";
  }
  function parseMetricsBlock(raw) {
    const items = [];
    for (const rawLine of String(raw || "").split("\n")) {
      const line = rawLine.trim().replace(/^[-*•]\s+/, "");
      if (!line) continue;
      if (/^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$/.test(line)) continue;
      let label = "", value = "", delta = "", tone = "";
      if (line.includes("|")) {
        const parts = line.replace(/^\|/, "").replace(/\|$/, "").split(/(?<!\\)\|/).map((s) => s.trim().replace(/\\\|/g, "|"));
        if (parts.length < 2) continue;
        label = parts[0];
        value = parts[1];
        let tail = parts.slice(2);
        if (parts.length >= 4) {
          const explicitTone = parseMetricTone(tail[tail.length - 1]);
          if (explicitTone) {
            tone = explicitTone;
            tail = tail.slice(0, -1);
          }
        }
        delta = tail.filter(Boolean).join(" · ");
      } else {
        const cm = line.match(/^([^:：]+?)\s*[:：]\s*(.+)$/);
        if (!cm) continue;
        label = cm[1].trim();
        value = cm[2].trim();
      }
      if (!label || !value) continue;
      items.push({ label, value, delta, tone });
    }
    return items.length ? items : null;
  }
  function classifyMetricDelta(delta) {
    const d = String(delta || "").trim();
    if (!d) return "";
    if (/^(?:[↑▲↗]|[+]\s*[\d$¥€£])/.test(d)) return "is-pos";
    if (/^(?:[↓▼↘]|[-−]\s*[\d$¥€£])/.test(d)) return "is-neg";
    return "";
  }
  function metricValVisualUnits(raw) {
    let units = 0;
    for (const ch of String(raw || "").trim()) {
      units += ch.charCodeAt(0) > 0x7f ? 1.85 : 1;
    }
    return units;
  }
  function metricValSizeClass(value, cols = 3) {
    const s = String(value || "").trim();
    if (!s) return "";
    const units = metricValVisualUnits(s);
    const hasParenNote = /[（(][^）)]{3,}[）)]/.test(s);
    const mdCut = cols >= 4 ? 10 : (cols === 3 ? 12 : 16);
    const lgCut = cols >= 4 ? 18 : (cols === 3 ? 21 : 28);
    if (units > lgCut || (hasParenNote && units > mdCut + 4)) return "is-val-lg";
    if (units > mdCut || hasParenNote) return "is-val-md";
    return "";
  }
  function renderMetricsBlock(raw) {
    const items = parseMetricsBlock(raw);
    if (!items) return "";
    const n = items.length;
    const cols = n <= 4 ? n : (n <= 6 ? 3 : 4);
    const body = items.map((it) => {
      const deltaTone = it.tone ? "" : classifyMetricDelta(it.delta);
      const valCls = metricValSizeClass(it.value, cols);
      const toneAttr = it.tone ? ` data-tone="${it.tone}"` : "";
      const deltaHtml = it.delta
        ? `<dd class="md-metric-delta${deltaTone ? " " + deltaTone : ""}">${esc(it.delta)}</dd>`
        : "";
      return `<div class="md-metric"${toneAttr}><dt class="md-metric-label">${esc(it.label)}</dt><dd class="md-metric-val${valCls ? " " + valCls : ""}">${esc(it.value)}</dd>${deltaHtml}</div>`;
    }).join("");
    return `<div class="md-metrics" role="region" aria-label="${esc(tx("md.metricsAria", "核心指标"))}" data-cols="${cols}" data-count="${n}"><dl class="md-metrics-grid">${body}</dl></div>`;
  }
  function parseStepsBlock(raw) {
    const items = [];
    for (const rawLine of String(raw || "").split("\n")) {
      const line = rawLine.trim();
      if (!line) continue;
      const m = line.match(/^(?:(?:[-*•]|\d+[.)])\s+)?\[([xX~*! ])\]\s+(.+)$/);
      if (!m) continue;
      const sig = m[1];
      const status = (sig === "x" || sig === "X") ? "done"
        : (sig === "~" || sig === "*") ? "active"
        : sig === "!" ? "error"
        : "todo";
      const rest = m[2].trim();
      const parts = rest.split(/(?<!\\)\|/).map((s) => s.trim().replace(/\\\|/g, "|"));
      const title = parts[0] || "";
      const note = parts.slice(1).filter(Boolean).join(" · ");
      if (!title) continue;
      items.push({ status, title, note });
    }
    return items.length ? items : null;
  }
  function renderStepsBlock(raw, inlineFn = null) {
    const items = parseStepsBlock(raw);
    if (!items) return "";
    const fmt = (s) => (typeof inlineFn === "function" ? inlineFn(esc(s)) : esc(s));
    const statusLabel = {
      done: tx("md.stepDone", "已完成"),
      active: tx("md.stepActive", "进行中"),
      error: tx("md.stepError", "阻塞或失败"),
      todo: tx("md.stepTodo", "待办"),
    };
    const lis = items.map((it) => {
      const icon = it.status === "done"
        ? ICON_STEP_DONE
        : it.status === "error"
          ? ICON_STEP_ERR
          : '<span class="md-step-dot" aria-hidden="true"></span>';
      const noteHtml = it.note ? `<div class="md-step-note">${fmt(it.note)}</div>` : "";
      return `<li class="md-step is-${it.status}"><span class="md-step-node" role="img" aria-label="${esc(statusLabel[it.status])}">${icon}</span><div class="md-step-body"><div class="md-step-title">${fmt(it.title)}</div>${noteHtml}</div></li>`;
    }).join("");
    return `<ol class="md-steps" aria-label="${esc(tx("md.stepsAria", "执行步骤"))}">${lis}</ol>`;
  }
  function renderFencedBlock(info, code, inlineFn = null, opts = null) {
    const raw = String(code || "").replace(/\n$/, "");
    if (opts?.untrustedBasic) {
      const lang = detectCodeLang(String(info || "").trim(), false);
      return `<pre><code${lang ? ` data-lang="${esc(lang.id)}"` : ""}>${esc(raw)}</code></pre>`;
    }
    if (opts?.streamingOpen) {
      return renderCodeBlock(info, raw, opts);
    }
    const fenceTag = String(info || "").trim().split(/[\s{:]/)[0].toLowerCase().replace(/^language-/, "");
    if (fenceTag === "metrics" && raw.trim()) {
      const mHtml = renderMetricsBlock(raw);
      if (mHtml) return mHtml;
    }
    if (fenceTag === "steps" && raw.trim()) {
      const sHtml = renderStepsBlock(raw, inlineFn);
      if (sHtml) return sHtml;
    }
    if (fenceTag === "compare" && raw.trim()) {
      const cHtml = renderCompareBlock(raw, inlineFn, opts?.compareOpt || null);
      if (cHtml) return cHtml;
    }
    if (fenceTag === "mermaid" && raw.trim()) {
      const hash = richVisualHash("mermaid:" + raw);
      const copyImgTitle = esc(tx("rv.copyImage", "复制图片"));
      const copyImgAria = esc(tx("rv.copyImageAria", "复制为 PNG 图片"));
      return `<div class="rv-card rv-mermaid is-pending" data-rv-kind="mermaid" data-rv-hash="${hash}" data-rv-mode="diagram"><div class="rv-float-acts" role="toolbar" aria-label="${esc(tx("rv.mermaidOpsAria", "Mermaid 图表操作"))}"><button type="button" class="rv-ico" data-rv-copy-img="mermaid" title="${copyImgTitle}" aria-label="${copyImgAria}" hidden>${ICON_RV_COPY_IMG}</button><button type="button" class="rv-ico" data-rv-toggle="source" aria-pressed="false" title="${esc(tx("rv.viewSource", "查看源码"))}" aria-label="${esc(tx("rv.mermaidSourceAria", "查看 Mermaid 源码"))}">${ICON_RV_CODE}</button><button type="button" class="rv-ico" data-rv-expand="mermaid" title="${esc(tx("rv.expandFull", "全屏放大"))}" aria-label="${esc(tx("rv.mermaidExpandAria", "全屏放大查看图表"))}" hidden>${ICON_RV_EXPAND}</button></div><div class="rv-stage rv-mermaid-stage" role="img" aria-label="${esc(tx("rv.mermaidChart", "Mermaid 图表"))}"><div class="rv-mermaid-skeleton" aria-hidden="true"><span>${esc(tx("rv.mermaidLoading", "渲染图表中…"))}</span></div></div><span class="rv-scroll-cue" aria-hidden="true"><svg viewBox="0 0 12 12"><path d="M4.5 2.5L8 6l-3.5 3.5"/></svg></span><pre class="rv-source" hidden><code data-lang="mermaid">${esc(raw)}</code></pre></div>`;
    }
    if (fenceTag === "svg" && raw.trim()) {
      const hash = richVisualHash("svg:" + raw);
      const pauseLbl = esc(tx("rv.pauseMotion", "暂停动效"));
      const copyImgTitle = esc(tx("rv.copyImage", "复制图片"));
      const copyImgAria = esc(tx("rv.copyImageAria", "复制为 PNG 图片"));
      return `<div class="rv-card rv-svg is-pending" data-rv-kind="svg" data-rv-hash="${hash}" data-rv-mode="diagram"><div class="rv-float-acts" role="toolbar" aria-label="${esc(tx("rv.svgOpsAria", "SVG 图表操作"))}"><button type="button" class="rv-ico" data-rv-anim-toggle title="${pauseLbl}" aria-label="${pauseLbl}" hidden>${ICON_RV_PAUSE}${ICON_RV_PLAY}</button><button type="button" class="rv-ico" data-rv-copy-img="svg" title="${copyImgTitle}" aria-label="${copyImgAria}" hidden>${ICON_RV_COPY_IMG}</button><button type="button" class="rv-ico" data-rv-toggle="source" aria-pressed="false" title="${esc(tx("rv.viewSource", "查看源码"))}" aria-label="${esc(tx("rv.svgSourceAria", "查看 SVG 源码"))}">${ICON_RV_CODE}</button><button type="button" class="rv-ico" data-rv-expand="svg" title="${esc(tx("rv.expandFull", "全屏放大"))}" aria-label="${esc(tx("rv.svgExpandAria", "全屏放大查看 SVG"))}" hidden>${ICON_RV_EXPAND}</button></div><div class="rv-stage rv-svg-stage" role="img" aria-label="${esc(tx("rv.svgChart", "SVG 图表"))}"><div class="rv-mermaid-skeleton" aria-hidden="true"><span>${esc(tx("rv.svgLoading", "渲染 SVG 中…"))}</span></div></div><span class="rv-scroll-cue" aria-hidden="true"><svg viewBox="0 0 12 12"><path d="M4.5 2.5L8 6l-3.5 3.5"/></svg></span><pre class="rv-source" hidden><code data-lang="html">${highlightCode(raw, "html")}</code></pre></div>`;
    }
    const htmlCard = parseHtmlCardInfo(info);
    if (htmlCard && raw.trim()) {
      const hash = richVisualHash("html-code:" + raw);
      const label = htmlCard.title || tx("rv.htmlCard", "HTML 卡片");
      return `<section class="rv-card rv-html-card is-pending" data-rv-kind="html-code" data-rv-hash="${hash}" data-rv-mode="preview" data-rv-title="${esc(label)}" aria-label="${esc(label)}"><div class="rv-float-acts" role="toolbar" aria-label="${esc(tx("file.snapOpsAria", "{name} 操作", { name: label }))}"><button type="button" class="rv-ico" data-rv-toggle="source" aria-pressed="false" title="${esc(tx("rv.viewSource", "查看源码"))}" aria-label="${esc(tx("rv.htmlSourceAria", "查看 HTML 源码"))}">${ICON_RV_CODE}</button><button type="button" class="rv-ico" data-rv-open-code-win="1" title="${esc(tx("file.snapOpenNewWin", "在新窗口打开"))}" aria-label="${esc(tx("file.snapOpenNewWinName", "在新窗口打开 {name}", { name: label }))}">${ICON_RV_NEWWIN}</button></div><div class="rv-html-stage" data-rv-stage><div class="rv-html-skeleton" aria-hidden="true"><span>${esc(tx("rv.htmlLoading", "渲染卡片中…"))}</span></div></div><pre class="rv-source" hidden><code data-lang="html">${highlightCode(raw, "html")}</code></pre></section>`;
    }
    return renderCodeBlock(info, raw);
  }
  function extractFencedBlocks(text, blocks, inlineFn = null, opts = null) {
    const untrustedBasic = !!(opts && opts.untrustedBasic);
    const lines = String(text || "").split("\n");
    const out = [];
    let listContentIndent = 0;
    let detailsDepth = 0;
    let cmpSeen = 0;
    const rawDetOpenRe = /^\s*<details(?:\s+open(?:\s*=\s*(?:"(?:open)?"|'(?:open)?'|open)?)?)?\s*>/i;
    const rawDetCloseRe = /^\s*<\/details>\s*$/i;
    const rawDetInlineRe = /^\s*<details(?:\s+open(?:\s*=\s*(?:"(?:open)?"|'(?:open)?'|open)?)?)?\s*>[\s\S]*<\/details>\s*$/i;
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const m = line.match(/^([ \t]*)(`{3,}|~{3,})(.*)$/);
      if (m) {
        const indentStr = m[1];
        const indent = measureMdIndent(indentStr);
        const fenceCh = m[2][0];
        const fenceLen = m[2].length;
        const info = m[3];
        const allowedIndent = listContentIndent > 0 ? listContentIndent + 3 : 3;
        if (indent <= allowedIndent && !(fenceCh === "`" && info.includes("`"))) {
          const j = scanFencedBlockEnd(lines, i, indent, fenceCh, fenceLen, info, !!opts?.streaming);
          const bodyLines = [];
          for (let k = i + 1; k < j; k++) bodyLines.push(stripMdIndent(lines[k], indent));
          const isOpenFence = j >= lines.length;
          if (
            isOpenFence &&
            !untrustedBasic &&
            !opts?.streaming &&
            detailsDepth > 0 &&
            !info.trim() &&
            bodyLines.some((bl) => rawDetCloseRe.test(bl)) &&
            bodyLines.every((bl) => !bl.trim() || rawDetCloseRe.test(bl))
          ) {
            out.push(line);
            continue;
          }
          const fenceTag = String(info || "").trim().split(/[\s{:]/)[0].toLowerCase().replace(/^language-/, "");
          let cmpOptForFence = null;
          if (!untrustedBasic && !(opts?.streaming && isOpenFence) && fenceTag === "compare" && opts?.compareOpt) {
            const parsedCmp = typeof parseCompareBlock === "function" ? parseCompareBlock(bodyLines.join("\n")) : null;
            if (parsedCmp) {
              cmpSeen++;
              cmpOptForFence = { ...opts.compareOpt, blockIdx: cmpSeen };
            }
          }
          const fenceOpts = (untrustedBasic || (opts?.streaming && isOpenFence) || cmpOptForFence)
            ? { untrustedBasic, streamingOpen: !!(opts?.streaming && isOpenFence), ...(cmpOptForFence ? { compareOpt: cmpOptForFence } : {}) }
            : null;
          blocks.push(renderFencedBlock(info, bodyLines.join("\n"), inlineFn, fenceOpts));
          out.push(`${indentStr}\u0000${blocks.length - 1}\u0000`);
          i = j;
          continue;
        }
      }
      if (!untrustedBasic && !rawDetInlineRe.test(line)) {
        if (rawDetOpenRe.test(line) && !/<\/details>/i.test(line)) detailsDepth++;
        else if (rawDetCloseRe.test(line) && detailsDepth > 0) detailsDepth--;
      }
      const liCol = listItemContentIndent(line);
      if (liCol > 0) listContentIndent = liCol;
      else if (line.trim() && measureMdIndent((line.match(/^[ \t]*/) || [""])[0]) === 0) listContentIndent = 0;
      out.push(line);
    }
    return out.join("\n");
  }

  let _lastFileMarkGen = -1, _lastFileMarkPath = null;
  function syncActiveFileMarks(box, openFilePath) {
    if (!box) return;
    const cur = openFilePath || "";
    if (_lastFileMarkGen === superDomGen && _lastFileMarkPath === cur) return;
    _lastFileMarkGen = superDomGen;
    _lastFileMarkPath = cur;
    for (const btn of box.querySelectorAll?.(".snap-head[data-open-file], .snap-chip[data-open-file]") || []) {
      const p = btn.dataset?.openFile || "";
      const active = !!(cur && p === cur);
      const wasActive = !!btn.classList?.contains("is-active");
      if (active === wasActive) continue;
      btn.classList.toggle("is-active", active);
      const chev = btn.querySelector?.(".snap-chev, .snap-chip-chev");
      if (chev) {
        const dot = chev.querySelector?.(".snap-act-dot");
        if (active && !dot && typeof document?.createElement === "function") {
          const d = document.createElement("span");
          d.className = "snap-act-dot";
          chev.insertBefore(d, chev.firstChild);
        } else if (!active && dot) {
          dot.remove();
        }
      }
    }
  }
  let _lastCiteMarkGen = -1, _lastCiteMarkSig = "";
  function syncCitePillMarks(box) {
    if (!box || typeof box.querySelectorAll !== "function") return;
    const sig = currentMdCiteSig();
    if (_lastCiteMarkGen === superDomGen && _lastCiteMarkSig === sig) return;
    _lastCiteMarkGen = superDomGen;
    _lastCiteMarkSig = sig;
    const pills = box.querySelectorAll("a.cite-pill[data-goto]");
    if (!pills || !pills.length) return;
    for (const a of pills) {
      const eid = a.dataset?.goto || "";
      if (!eid) continue;
      const labelRaw = a.querySelector?.(".cite-lbl")?.textContent || a.textContent || "";
      const { tip, aria, isPending } = buildCitePillMeta(labelRaw, eid);
      if (a.title !== tip) a.title = tip;
      if (a.getAttribute?.("aria-label") !== aria) a.setAttribute?.("aria-label", aria);
      const dot = a.querySelector?.(".cite-pending-dot") || null;
      if (isPending && !dot && typeof document?.createElement === "function") {
        const sp = document.createElement("span");
        sp.className = "cite-pending-dot";
        sp.setAttribute?.("aria-hidden", "true");
        a.appendChild?.(sp);
      } else if (!isPending && dot) {
        dot.remove?.();
      }
    }
  }

