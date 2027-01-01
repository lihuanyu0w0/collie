  function normSup(s, opts = null) {
    if (!s || typeof s !== "object") return sup;
    let directRestTicket = null;
    if (!opts?._fromSnapshotReceiver && !opts?.hydrating && typeof getSnapshotRestTicket === "function") {
      directRestTicket = getSnapshotRestTicket("super", s);
      if (directRestTicket && !isSnapshotRestTicketFresh("super", directRestTicket)) {
        return sup;
      }
    }
    // A cache can outlive a restored Hub database. Only discard out-of-order
    // revisions after the first live snapshot has established the baseline.
    const revision = s.chat_revision || 0, previous = sup.chat_revision || 0;
    if (liveSuperSynced && revision < previous) return sup;
    if (!Array.isArray(s.pinned)) {
      s.pinned = (s.pinned_unchanged && Array.isArray(sup?.pinned)) ? sup.pinned : [];
    }
    delete s.pinned_unchanged;
    if (!Array.isArray(s.workers)) {
      s.workers = (s.workers_unchanged && Array.isArray(sup?.workers)) ? sup.workers : [];
    }
    if (Array.isArray(s.workers_patch) && s.workers_patch.length && Array.isArray(s.workers)) {
      const byName = new Map();
      for (const pw of s.workers_patch) {
        if (pw?.name) byName.set(pw.name, pw);
      }
      if (byName.size) {
        s.workers = s.workers.map((w) => (w && byName.has(w.name) ? byName.get(w.name) : w));
      }
    }
    delete s.workers_patch;
    delete s.workers_unchanged;
    if (!Array.isArray(s.entries)) {
      s.entries = (s.entries_unchanged && Array.isArray(sup?.entries)) ? sup.entries : [];
    }
    delete s.entries_unchanged;
    if (!Array.isArray(s.topics)) {
      s.topics = (s.topics_unchanged && Array.isArray(sup?.topics)) ? sup.topics : [];
    }
    if (Array.isArray(s.topics_patch) && s.topics_patch.length && Array.isArray(s.topics)) {
      const byRoot = new Map();
      for (const pt of s.topics_patch) {
        if (pt?.root_id) byRoot.set(pt.root_id, pt);
      }
      if (byRoot.size) {
        s.topics = s.topics.map((t) => (t && byRoot.has(t.root_id) ? byRoot.get(t.root_id) : t));
      }
    }
    delete s.topics_patch;
    delete s.topics_unchanged;
    if (!Array.isArray(s.threads)) {
      s.threads = (s.threads_unchanged && Array.isArray(sup?.threads)) ? sup.threads : [];
    }
    delete s.threads_unchanged;
    if (!Array.isArray(s.ended_worker_index)) {
      s.ended_worker_index = (s.ended_worker_index_unchanged && Array.isArray(sup?.ended_worker_index)) ? sup.ended_worker_index : [];
    }
    delete s.ended_worker_index_unchanged;
    if (!(s.topic_read_cursors && typeof s.topic_read_cursors === "object" && !Array.isArray(s.topic_read_cursors))) {
      if (s.topic_read_cursors_unchanged && sup?.topic_read_cursors && typeof sup.topic_read_cursors === "object" && !Array.isArray(sup.topic_read_cursors)) {
        s.topic_read_cursors = sup.topic_read_cursors;
      } else {
        delete s.topic_read_cursors;
      }
    }
    delete s.topic_read_cursors_unchanged;
    const uiPrefsUnchanged = !(s.ui_prefs && typeof s.ui_prefs === "object" && !Array.isArray(s.ui_prefs))
      && !!s.ui_prefs_unchanged
      && !!(sup?.ui_prefs && typeof sup.ui_prefs === "object" && !Array.isArray(sup.ui_prefs));
    if (uiPrefsUnchanged) {
      s.ui_prefs = sup.ui_prefs;
    }
    delete s.ui_prefs_unchanged;
    if (!opts?.hydrating && (liveSuperSynced || hydratedFromCache) && revision !== previous) {
      reconcileChatDeletion(s);
      if (typeof pendingChatDelete !== "undefined" && pendingChatDelete && !pendingChatDelete.committed && Array.isArray(s.deleted_entries) && s.deleted_entries.length) {
        const srvGone = new Set(s.deleted_entries);
        if (pendingChatDelete.ids.every((eid) => srvGone.has(eid))) {
          clearTimeout(pendingChatDelete.timer);
          clearInterval(pendingChatDelete.tickTimer);
          pendingChatDelete = null;
          if (typeof hideChatUndoBar === "function") hideChatUndoBar();
        }
      }
      opts = { ...opts, skipSpill: true };
    }
    if (!opts?.hydrating && !uiPrefsUnchanged && s.ui_prefs && typeof s.ui_prefs === "object" && typeof applyUIPrefsFromHub === "function") {
      applyUIPrefsFromHub(s.ui_prefs, { fromSSE: true, deferSuperRender: true });
    } else if (s.delegate_decision && typeof s.delegate_decision === "object" && typeof applyDelegateDecisionPref === "function") {
      const delChanged = applyDelegateDecisionPref(s.delegate_decision, { persist: !opts?.hydrating, rerender: false });
      if (delChanged && !opts?.hydrating && typeof view !== "undefined" && view === "prefs" && typeof renderPrefs === "function" && document.activeElement?.id !== "prefs-delegate-label") {
        renderPrefs();
      }
    }
    s.hasPending = Array.isArray(s.pending);
    const hasOwnPinned = (raw) => !!(raw && typeof raw === "object" && Object.prototype.hasOwnProperty.call(raw, "pinned_topics") && Array.isArray(raw.pinned_topics));
    const hasSrvPinnedTopics = hasOwnPinned(s);
    const isHydrating = !!opts?.hydrating;
    let shouldMigrateLegacyPins = false;
    let legacyPinsToMigrate = [];
    if (hasSrvPinnedTopics) {
      if (s.pinned_topics.length > 0) {
        serverHasPinnedTopics = true;
        if (!isHydrating && typeof markPinnedTopicsMigrated === "function") markPinnedTopicsMigrated();
      } else if (typeof _pinnedTopicsMigrating !== "undefined" && _pinnedTopicsMigrating) {
        if (hasOwnPinned(sup)) s.pinned_topics = sup.pinned_topics;
        else delete s.pinned_topics;
      } else if (typeof isPinnedTopicsMigrated === "function" && !isPinnedTopicsMigrated()) {
        const legacy = typeof loadCommittedPinnedTopicsFallback === "function" ? loadCommittedPinnedTopicsFallback() : [];
        if (legacy.length > 0) {
          if (isHydrating) {
            delete s.pinned_topics;
          } else {
            legacyPinsToMigrate = typeof resolveLegacyMigratableTopics === "function" ? resolveLegacyMigratableTopics(legacy, s) : [];
            if (legacyPinsToMigrate.length > 0) {
              shouldMigrateLegacyPins = true;
              delete s.pinned_topics;
            } else {
              serverHasPinnedTopics = true;
              markPinnedTopicsMigrated();
            }
          }
        } else {
          serverHasPinnedTopics = true;
          if (!isHydrating) markPinnedTopicsMigrated();
        }
      } else {
        serverHasPinnedTopics = true;
      }
    } else if (hasOwnPinned(sup)) {
      s.pinned_topics = sup.pinned_topics;
    } else {
      delete s.pinned_topics;
    }
    s.entries ||= []; s.workers ||= [];
    s.pending ||= []; s.todos = Array.isArray(s.todos) ? s.todos : []; s.pinned = Array.isArray(s.pinned) ? s.pinned : []; s.router ||= { status: "asleep" };
    s.msg_states = (s.msg_states && typeof s.msg_states === "object" && !Array.isArray(s.msg_states)) ? s.msg_states : {};
    // Migrate legacy kind="later" pending items into pinned.
    if (s.pending.some((p) => p?.kind === "later")) {
      if (s.pinned === sup?.pinned) s.pinned = s.pinned.slice();
      const pinIds = new Set(s.pinned.map((p) => p?.id).filter(Boolean));
      const cleanPending = [];
      for (let i = 0; i < s.pending.length; i++) {
        const p = s.pending[i];
        if (!p || !p.id) continue;
        if (p.kind === "later") {
          if (!pinIds.has(p.id)) {
            pinIds.add(p.id);
            s.pinned.push({ id: p.id, at: p.at || "", summary: p.summary || "", role: "collie", topic: p.topic || "" });
          }
          continue;
        }
        cleanPending.push(p);
      }
      s.pending = cleanPending;
    }
    syncReadCursorFromServer(s.last_read_entry_id, s.entries, s.topic_read_cursors, s.topic_read_floor);
    if (!anchorWin && !opts?.skipSpill && sup.entries?.length && s.entries.length) {
      const firstPrevId = sup.entries[0]?.id || "";
      const maybeSpilled = !firstPrevId || s.entries[0]?.id !== firstPrevId;
      if (maybeSpilled) {
        const sc = $("#super-thread")?.parentElement;
        const keepSpilled = !!opts?.preserveAnchor || older.length > 0 || olderBusy || !!collieScroll().activeJump || !!activeThreadRoot
          || !!skippedUnreadReturn || !!jumpReturnOrigin?.returning || !!collieScroll().smoothScrolling
          || (view === "collie"
          ? (vvTransitioning
              ? !collieScroll().stickBottom
              : !!(sc && sc.clientHeight > 0 && sc.scrollHeight - sc.scrollTop - sc.clientHeight > AT_BOTTOM_PX))
          : scrollByRoute.get("collie")?.atBottom === false);
        if (keepSpilled) {
          const nextIds = new Set(s.entries.map((e) => e?.id));
          const firstNextN = entryIdNum(s.entries[0]?.id);
          const lastPrevN = latestEntryNum(sup.entries);
          const hasGap = firstNextN > 0 && lastPrevN > 0 && firstNextN > lastPrevN + 1;
          const layoutFrozen = vvTransitioning || isKbFlipActive() || drawerShell().isGliding();
          let fallbackAnchor = opts?.preserveAnchor || null;
          if (!fallbackAnchor && view === "collie") {
            if (layoutFrozen) {
              const saved = scrollByRoute.get("collie");
              if (saved && !saved.atBottom && saved.anchorId) fallbackAnchor = saved;
            } else if (sc && sc.clientHeight > 0 && !isCollieNearBottom(sc)) {
              fallbackAnchor = captureCollieAnchor(sc);
            }
          }
          const keepIds = collectAnchorKeepIds(fallbackAnchor);
          const anchorMissingInNext = keepIds.length > 0 && !nextIds.has(keepIds[0]);
          if (hasGap && anchorMissingInNext) {
            const prevCombined = [];
            const seenPrev = new Set();
            for (const arr of [older, sup.entries]) {
              for (let i = 0; i < arr.length; i++) {
                const ent = arr[i];
                if (!ent?.id || seenPrev.has(ent.id)) continue;
                seenPrev.add(ent.id);
                prevCombined.push(ent);
              }
            }
            if (prevCombined.some((e) => e.id === keepIds[0])) {
              const sliced = prevCombined.length > ANCHOR_WIN_MAX
                ? sliceWindowKeepingAnchor(prevCombined, ANCHOR_WIN_TRIM_TARGET, keepIds, "tail")
                : { entries: prevCombined, trimmedHead: false, trimmedTail: false };
              anchorWin = {
                entries: sliced.entries,
                hasOlder: !!(opts?.prevHadOlder ?? (olderMore ?? sup.earlier)) || sliced.trimmedHead,
                hasNewer: true,
                anchorId: keepIds[0] || "",
              };
              older = [];
              olderMore = anchorWin.hasOlder;
              invalidateEntryCaches();
            }
          } else {
            const oldIds = new Set(older.map((e) => e?.id));
            const spilled = sup.entries.filter((e) => e?.id && !nextIds.has(e.id) && !oldIds.has(e.id));
            if (spilled.length) {
              older = [...older, ...spilled];
              if (opts?.prevHadOlder) olderMore = true;
            }
          }
        }
      }
    }
    for (const [id, loc] of pinnedLocal) {
      const inSrv = s.pinned.some((p) => p?.id === id);
      if (inSrv === loc.pinned) pinnedLocal.delete(id);
    }
    if (hasSrvPinnedTopics && serverHasPinnedTopics && hasOwnPinned(s) && !shouldMigrateLegacyPins && !(typeof _pinnedTopicsMigrating !== "undefined" && _pinnedTopicsMigrating)) {
      const srvTopicPinSet = serverPinnedTopicKeySet(s.pinned_topics);
      for (const [k, loc] of pinnedTopicsLocal) {
        if (loc.inflight) continue;
        const inSrv = loc.keys.some((ck) => srvTopicPinSet.has(ck));
        if (inSrv === loc.pinned) pinnedTopicsLocal.delete(k);
      }
      syncPinnedTopicsFallbackFromState(s.pinned_topics);
    }
    if (shouldMigrateLegacyPins && legacyPinsToMigrate.length) {
      migrateLegacyPinnedTopics(legacyPinsToMigrate);
    }
    reconcileClapLocal(s.entries);
    reconcileDownvoteLocal(s.entries);
    if (directRestTicket && typeof commitSnapshotRestTicket === "function") {
      commitSnapshotRestTicket("super", directRestTicket);
    }
    return s;
  }
  let _agentByNameCache = { ref: null, len: -1, map: new Map() };
  function getAgentByName() {
    const arr = state.agents || [];
    if (_agentByNameCache.ref === arr && _agentByNameCache.len === arr.length) return _agentByNameCache.map;
    const map = new Map();
    for (let i = 0; i < arr.length; i++) {
      const a = arr[i];
      if (a?.name && !map.has(a.name)) map.set(a.name, a);
    }
    _agentByNameCache = { ref: arr, len: arr.length, map };
    return map;
  }
  const isWorker = (name) => {
    const w = name ? getWorkerLookup().byName.get(name) : null;
    return !!(w && !w.ended);
  };
  const paneOf = (name) => (name ? getAgentByName().get(name)?.pane_id : undefined);
  const isErrorLikeStatus = (st) => st === "error" || st === "retrying";
  const isSoftSettledStatus = (st) => !st || st === "idle" || st === "done" || st === "unknown";
  const isActiveWorker = (w) => !!(w && !w.ended && String(w.kind || "").trim().toLowerCase() !== "shell");
  function normalizeAskSilencedStatus(status, silenced, fallbackStatus = "working") {
    if (status === "blocked" && silenced) return fallbackStatus === "starting" ? "starting" : "working";
    return status;
  }
  function resolveEffectiveWorkerStatus(w, liveAgent) {
    if (w?.ended) return (w.status === "failed" || w.status === "error") ? w.status : "gone";
    const wSt = w?.status || "";
    const aSt = liveAgent?.status || "";
    if (isErrorLikeStatus(wSt) && isSoftSettledStatus(aSt)) return wSt;
    if (aSt === "shell" && !liveAgent?.is_agent && isActiveWorker(w)) {
      return normalizeAskSilencedStatus(wSt, w?.ask_silenced, "starting") || "starting";
    }
    if (aSt) {
      return normalizeAskSilencedStatus(aSt, liveAgent?.ask_silenced, wSt === "starting" ? "starting" : "working");
    }
    return normalizeAskSilencedStatus(wSt, w?.ask_silenced, "working") || "unknown";
  }
  function effectiveAgentStatus(v) {
    if (!v) return "";
    if (!v.is_agent || v.name === ROUTER) return v.status || "";
    const w = findWorkerForAgent(v);
    if (w && !w.ended) return resolveEffectiveWorkerStatus(w, v);
    return normalizeAskSilencedStatus(v.status || "", v.ask_silenced, "working");
  }
  function effectiveAgentLastError(v, supW = null) {
    const w = supW || (v && v.is_agent && v.name !== ROUTER ? findWorkerForAgent(v) : null);
    return String(v?.last_error || w?.last_error || "").trim();
  }
  const QUOTA_ERR_TEXT_RE = /(?:quota\s+(?:limit|reached|exceeded|exhausted)|exceeded\s+your(?:\s+\w+){0,2}\s+quota|\binsufficient[_\s-]+quota\b|(?:usage|spending|billing|daily|weekly|monthly|5[\s-]*hour)\s+limit|credit\s+balance|out\s+of\s+credits?|额度已?(?:满|用完|耗尽|不足|达到上限)|配额(?:受限|不足|已?(?:满|用完|耗尽))|余额不足)/i;
  const QUOTA_ERR_NEG_EN_RE = /(?:\b(?:no|not|never|haven'?t|hasn'?t|didn'?t|won'?t|without)\s+(?:yet\s+)?(?:hit|reached|exceeded|exhausted|at|near|over)?\s*(?:your|the|any|a)?\s*(?:[a-z0-9_-]+\s+){0,2}(?:quota|usage\s+limit|spending\s+limit|billing\s+limit|(?:daily|weekly|monthly|5[\s-]*hour)\s+limit|rate[\s-]*limit|limit)\b|\b(?:quota|usage\s+limit|spending\s+limit|billing\s+limit|(?:daily|weekly|monthly|5[\s-]*hour)\s+limit|limit)\s+(?:(?:is|are|was|has|have)(?:\s+(?:not|never)|n't))\s+(?:been\s+)?(?:reached|exceeded|exhausted|hit|full)\b)/i;
  const QUOTA_ERR_NEG_ZH_RE = /(?:未|没有|没|尚未|还没|并非|不是|不|别|无需|不必|接近|查询|查看|了解|咨询|关于)[^。；！\n]{0,12}(?:额度|用量|配额)?[^。；！\n]{0,6}(?:上限|满|用完|耗尽|不足|受限)/;
  const QUOTA_ERR_STATUS_EN_RE = /(?:\b(?:remaining|remains?\s+available|available|left|approaching|healthy|plenty)\b|\bat\s+[1-9]\d*(?:\.\d+)?%|\b[1-9]\d*(?:\.\d+)?%\s*(?:remaining|left|available|used|free)\b)/i;
  const QUOTA_ERR_EXPLICIT_EN_RE = /(?:\b(?:quota|limit)\s+(?:reached|exceeded|exhausted)\b|\bexceeded\s+your(?:\s+[\w-]+){0,3}\s+quota\b|\binsufficient[_\s-]+quota\b|\b(?:you'?ve\s+|you\s+have\s+)?(?:hit|reached)\s+your(?:\s+[\w-]+){0,3}\s+limit\b|\bcredit\s+balance(?:\s+is)?\s+too\s+low\b|\binsufficient\s+(?:balance|credits?)\b|\bout\s+of\s+credits?\b)/i;
  const QUOTA_ERR_EXPLICIT_ZH_RE = /(?:额度|用量|配额)(?:已|已经)?(?:用完|用尽|耗尽|超限|封顶|满|不足)/;
  const QUOTA_TRANSIENT_BURST_RE = /(?:requests?\s+per\s+(?:min(?:ute)?|sec(?:ond)?)|tokens?\s+per\s+(?:min(?:ute)?|sec(?:ond)?)|\b(?:rpm|tpm|qps)\b|try\s+again\s+in\s+\d+\s*s(?:ec(?:ond)?s?)?\b)/i;
  const QUOTA_DIALOG_META_RE = /(?:^\s*(?:how\s+should|what\s+should|which\s+|should\s+we|do\s+you\s+want|would\s+you\s+like\s+to\s+(?:implement|design|fix|test|handle))\b|\b(?:design\s+choice|implement|refactor|unit\s+test|regression|bug\s+fix|pull\s+request|issue\s+#)\b|(?:如何处理|怎么处理|方案选择|实现思路|测试用例))/i;
  const QUOTA_DIALOG_PERM_RE = /(?:\brun\s+this\s+command\b|\brequesting\s+permission\s+for\b|\bdo\s+you\s+want\s+to\s+(?:proceed|run)\b|\ballow\s+(?:this\s+command|access\s+to|calling\s+this\s+tool)\b|\bpermission\s+to\s+(?:run|read|write|edit)\b|\btrust\s+(?:this\s+folder|the\s+contents|hooks)\b|\bhooks\s+need\s+review\b|\bcontinue\s+without\s+trusting\b|\breview\s+hooks\b)/i;
  const QUOTA_DIALOG_PERM_CHOICE_RE = /(?:^yes,\s*(?:run|allow|proceed|trust|and\s+always\s+allow|and\s+don't\s+ask)|\balways\s+allow\b|\ballow\s+once\b|\btrust\s+and\s+continue\b|\bcontinue\s+without\s+trusting\b|\breview\s+hooks\b)/i;
  const QUOTA_DIALOG_CHOICE_RE = /(?:\badd\s+(?:ai\s+)?credits?\b|\b(?:buy|purchase)\s+(?:ai\s+)?credits?\b|\b(?:add\s+)?extra\s+usage\b|\bupgrade\s+(?:(?:your\s+)?(?:plan|account|subscription|tier)|to\s+(?:pro|max|ultra|plus|team|enterprise|paid|a\s+paid|higher)\b)|\bmanage\s+billing\b|\badd\s+billing\b|\bswitch\s+models?\b|\bchange\s+models?\b|\b(?:try|use|select|choose)\s+another\s+model\b|\b(?:switch|fall\s*back)\s+to\s+(?:another\s+model|a\s+(?:different|smaller|lighter|cheaper|faster|fallback)\s+model|(?:the\s+)?fallback\s+model|model\b|(?:claude|gemini|gpt|chatgpt|o[134]|sonnet|opus|haiku|flash|pro|mini|nano|codex|deepseek|qwen|kimi|glm|minimax|doubao|composer|free\s+tier|lower\s+tier)\b)|\bwait\s+until\s+(?:quota|limit|usage)\s+resets?\b|\bwait\s+for\s+(?:quota|limit|usage)(?:\s+to\s+reset)?\b|\bstop\s+and\s+wait\s+for\s+(?:limit|quota)\b|\bwait\s+until\b[^\n]{0,32}\bresets?\b|购买额度|充值额度|添加额度|升级套餐|切换模型|换个?模型|等待(?:额度|配额|用量)?重置)/i;
  const QUOTA_DIALOG_DISMISS_RE = /^\s*(?:not\s+now|dismiss|cancel|close|skip|stop|try\s+again\s+later|maybe\s+later|no\s+thanks|exit|暂不(?:处理|切换)?|稍后(?:再说|重试)?|取消|关闭|忽略)(?:\b|$|[\s(（·—\-])/i;
  function isQuotaErrorText(txt) {
    const s = String(txt || "").trim();
    if (!s || !QUOTA_ERR_TEXT_RE.test(s)) return false;
    if (QUOTA_TRANSIENT_BURST_RE.test(s) || QUOTA_ERR_NEG_EN_RE.test(s)) return false;
    if (QUOTA_ERR_NEG_ZH_RE.test(s) && !QUOTA_ERR_EXPLICIT_ZH_RE.test(s)) return false;
    if (QUOTA_ERR_STATUS_EN_RE.test(s) && !QUOTA_ERR_EXPLICIT_EN_RE.test(s)) return false;
    return true;
  }
  function isQuotaDialogObj(askObj) {
    if (!askObj || typeof askObj !== "object") return false;
    if (askObj.kind === "quota") return true;
    const q = String(askObj.question || "");
    if (!q.trim() || QUOTA_DIALOG_PERM_RE.test(q) || QUOTA_TRANSIENT_BURST_RE.test(q)) return false;
    const lines = q.replace(/\r\n/g, "\n").split("\n").map((l) => l.trim()).filter(Boolean);
    if (!lines.length) return false;
    for (let i = 0; i < lines.length; i++) {
      const ln = lines[i];
      if (/[☐☒]/.test(ln) || /[?？]$/.test(ln) || QUOTA_DIALOG_META_RE.test(ln)) return false;
    }
    if (!lines.some((ln) => isQuotaErrorText(ln))) return false;
    const choices = Array.isArray(askObj.choices) ? askObj.choices : [];
    if (choices.length < 2) return false;
    let strongCount = 0, dismissCount = 0;
    for (let i = 0; i < choices.length; i++) {
      const c = choices[i] || {};
      const lbl = String(c.label || "").trim();
      const full = `${lbl} ${String(c.desc || "").trim()}`.trim();
      if (QUOTA_DIALOG_PERM_CHOICE_RE.test(lbl)) return false;
      if (QUOTA_DIALOG_CHOICE_RE.test(full)) { strongCount++; continue; }
      if (QUOTA_DIALOG_DISMISS_RE.test(lbl)) dismissCount++;
    }
    return strongCount >= 1 && (strongCount >= 2 || dismissCount >= 1);
  }
  function isQuotaWorkerState(agent = null, supW = null, askObj = null, fallbackErr = "") {
    const w = supW || (agent && agent.name && agent.name !== ROUTER ? findWorkerForAgent(agent) : null);
    if (agent?.error_kind === "quota" || w?.error_kind === "quota" || agent?.blocked_kind === "quota" || w?.blocked_kind === "quota") return true;
    const paneId = String(agent?.pane_id || w?.pane_id || "").trim();
    const got = paneId && typeof pqAsksMap === "function" ? pqAsksMap().get(paneId) : null;
    if (got?.blockedKind === "quota" || isQuotaDialogObj(askObj || got?.a)) return true;
    return isQuotaErrorText(effectiveAgentLastError(agent, w) || String(fallbackErr || "").trim());
  }
  function resolveBlockedDialogKind(agent = null, supW = null, askObj = null) {
    const w = supW || (agent && agent.name && agent.name !== ROUTER ? findWorkerForAgent(agent) : null);
    const paneId = String(agent?.pane_id || w?.pane_id || "").trim();
    const got = paneId && typeof pqAsksMap === "function" ? pqAsksMap().get(paneId) : null;
    const liveAsk = askObj || got?.a || null;
    if (liveAsk?.kind === "quota" || got?.blockedKind === "quota" || agent?.blocked_kind === "quota" || w?.blocked_kind === "quota" || isQuotaDialogObj(liveAsk)) return "quota";
    if (got?.blockedKind === "router" || agent?.blocked_kind === "router" || w?.blocked_kind === "router") return "router";
    return "human";
  }
  function effectiveAgentRetryCount(v, supW = null) {
    const w = supW || (v && v.is_agent && v.name !== ROUTER ? findWorkerForAgent(v) : null);
    const raw = (w && typeof w.retry_count === "number") ? w.retry_count : v?.retry_count;
    const n = Number(raw);
    return Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
  }
  const workerStatus = (w) => resolveEffectiveWorkerStatus(w, (!w?.ended && w?.name) ? getAgentByName().get(w.name) : null);
  const workerBusy = (w) => !w.ended && ["working", "starting", "waiting", "retrying"].includes(workerStatus(w));
  const isBlockedReportText = (raw) => /^BLOCKED:/i.test(String(raw || "").trim());
  function isWorkerAborted(w, past = null) {
    if (w) {
      if (w.aborted) return true;
      if (w._indexOnly) return false;
      if (w.stopped && !w.report_at && !String(w.last_report || "").trim()) return true;
      if (w.stopped && isBlockedReportText(w.last_report)) return true;
      return false;
    }
    return !!(past && past.reason === "aborted");
  }
  const find = (id) => state.agents.find((a) => a.pane_id === id) || state.shells.find((a) => a.pane_id === id);
  // Auto-generated agent handles (fall back to cwd until titled).
  const autoName = (n) => {
    const s = n || "";
    if (/^(claude|codex|windows-codex|agy|antigravity|doubao|cursor|pi|omp|oh-my-pi)-\d+$/.test(s)) return true;
    const m = /^([a-z0-9][a-z0-9_-]*)-\d+$/.exec(s);
    return !!(m && pluginById.has(m[1]));
  };
  const base = (p) => (p || "").replace(/\/+$/, "").split("/").pop() || "~";
  const cleanLabel = (s) => (typeof s === "string" ? s.replace(/\s+/g, " ").trim() : "");
  const workerLabelOf = (w) => cleanLabel(w?.label);
  const workerDisplayName = (w) => workerLabelOf(w) || (w?.name || "");
  function agentLabelOf(v) {
    if (!v || !v.is_agent || v.name === ROUTER) return "";
    const direct = cleanLabel(v.label);
    if (direct) return direct;
    const w = findWorkerForAgent(v);
    if (w && !w.ended) return workerLabelOf(w);
    return "";
  }
  function title(v) {
    if (!v) return "";
    if (v.name === ROUTER) return "Collie";
    if (isWorker(v.name)) return agentLabelOf(v) || v.name;
    const lbl = cleanLabel(v.label);
    if (lbl) return lbl;
    return v.topic || (v.name && !autoName(v.name) ? v.name : base(tilde(v.cwd))) || v.pane_id;
  }

  const gmLive = () => booted && !cachePreAuth && !prefersReducedMotion() && !document.hidden;
  const gmSw = (e, v, d) => { if (e) { e.setAttribute?.("aria-checked", v ? "true" : "false"); if (d != null) e.disabled = !!d; } };
  function gmIn(e, c = "is-gm-in", rt, ms = 0) {
    if (!e?.classList) return;
    const hadSame = !!c && (e._gmI?.[0] === c || e.classList.contains(c));
    if (e._gmI) { if (e._gmI[2]) cancelAnimationFrame?.(e._gmI[2]); clearTimeout(e._gmI[1]); e.classList.remove(e._gmI[0]); e._gmI = 0; }
    if (hadSame) e.classList.remove(c);
    if (!c || !gmLive()) return;
    const rec = e._gmI = [c, 0, 0];
    const go = () => {
      if (e._gmI !== rec) return;
      rec[2] = 0;
      if (e.isConnected === false || !gmLive()) { e._gmI = 0; return; }
      e.classList.add(c);
      rec[1] = setTimeout(() => { if (e._gmI === rec) gmIn(e, ""); }, ms > 0 ? ms : c === "is-np-reveal" ? 340 : 240);
    };
    if (rt && hadSame && typeof requestAnimationFrame === "function") {
      let r1 = 0;
      const id1 = requestAnimationFrame(() => {
        r1 = 1;
        if (e._gmI !== rec) return;
        rec[2] = 0;
        if (e.isConnected === false || !gmLive()) { e._gmI = 0; return; }
        let r2 = 0;
        const id2 = requestAnimationFrame(() => { r2 = 1; go(); });
        if (!r2 && e._gmI === rec) rec[2] = id2;
      });
      if (!r1 && e._gmI === rec) rec[2] = id1;
    } else go();
  }
  function gmStop(e) {
    if (!e?._gmF) return;
    clearTimeout(e._gmF); e._gmF = 0;
    if (e.style) e.style.transition = e.style.transform = "";
  }
  function gmSnap(els) {
    const m = new Map();
    if (!gmLive()) return m;
    const hideSide = isSidePanelHidden();
    for (const e of els || []) {
      if (!e || e.hidden || (hideSide && e.closest?.(".side"))) continue;
      const r = e.getBoundingClientRect?.();
      if (r?.top != null) m.set(e, r.top);
    }
    return m;
  }
  function gmFlip(list, sc, dur = 200) {
    if (!list || !gmLive()) return 0;
    const now = performance.now(), sr = sc?.getBoundingClientRect?.(), act = [], pd = new Map();
    for (const [e] of list) gmStop(e);
    for (const [e, top, par] of list) {
      const r = e?.isConnected && !e.hidden && e.getBoundingClientRect?.();
      if (!r || r.top == null || (sr?.height > 0 && (r.bottom < sr.top - 56 || r.top > sr.bottom + 56))) continue;
      const raw = top - r.top - (par ? pd.get(par) || 0 : 0);
      const b = now - (e._gmAt ?? -999) < 200 ? (e._gmB || 0) + 1 : 0;
      if (Math.abs(raw) < 1.5) { e._gmB = 0; continue; }
      if (b >= 3) { e._gmAt = now; e._gmB = b; continue; }
      const dy = Math.max(-260, Math.min(260, raw));
      pd.set(e, dy);
      act.push([e, dy, b ? 165 : dur, b]);
    }
    if (!act.length) return 0;
    for (const [e, dy] of act) { e.style.transition = "none"; e.style.transform = `translate3d(0,${dy | 0}px,0)`; }
    void (sc || act[0][0]).offsetHeight;
    for (const [e, , d, b] of act) {
      e._gmAt = now; e._gmB = b; e._gmF = setTimeout(() => gmStop(e), d + 50);
      e.style.transition = `transform ${d}ms var(--ease-out-expo)`; e.style.transform = "translate3d(0,0,0)";
    }
    return act.length;
  }
  for (const root of [$(".side-scroll"), $("#auto-body")]) {
    root?.addEventListener("click", (ev) => {
      const d = ev.target?.closest?.("summary")?.parentElement;
      if (!d || d.tagName !== "DETAILS" || ev.target.closest("button,a,input,select") || !gmLive()) return;
      const ts = [];
      for (const base of [d, d.parentElement?.matches?.(".card") ? d.parentElement : 0]) {
        for (let c = base?.nextElementSibling; c && ts.length < 8; c = c.nextElementSibling) if (!c.hidden) ts.push(c);
      }
      const snap = gmSnap(ts), was = d.open;
      const run = () => { if (!d._gmD || d.open === was) return; d._gmD = null; if (d.open) gmIn(d.firstElementChild?.nextElementSibling, "is-gm-item-in", 1); gmFlip(snap, root); };
      d._gmD = run; queueMicrotask(run);
    });
    root?.addEventListener("toggle", (ev) => ev.target?._gmD?.(), true);
  }
  function gmKeyed(root, sel, fn, same, sig) {
    if (!root || !same || !gmLive()) return fn();
    const key = (e) => e.id || e.dataset?.inboxId || e.querySelector?.("[data-del-timer]")?.dataset?.delTimer || e.querySelector?.(".int-title")?.textContent || e.textContent;
    const gs = (e) => sig && ((e.querySelector?.(".sdot")?.className || "") + (e.querySelector?.(sig)?.textContent || ""));
    const prev = new Map(), fl = [];
    for (const e of root.querySelectorAll?.(sel) || []) { const k = key(e); if (k) prev.set(k, [e.getBoundingClientRect?.().top, gs(e)]); }
    fn();
    let n = 0;
    for (const e of root.querySelectorAll?.(sel) || []) {
      const k = key(e), p = k && prev.get(k);
      if (!k) continue;
      if (!p) { if (n++ < 8) gmIn(e, "is-gm-item-in"); }
      else {
        if (p[0] != null) fl.push([e, p[0]]);
        if (sig && p[1] !== gs(e)) gmIn(e.querySelector?.(sig) || e, "is-gm-swap");
      }
    }
    gmFlip(fl, root, 195);
  }

  // Keyed in-place list patcher for sidebar lists.
  function patchSidebarItemInPlace(li, item) {
    if (!item?.patch || !li || typeof li.querySelector !== "function") return false;
    const p = item.patch;
    if (li.classList.contains("item-wrap")) return false;
    const a = li.querySelector("a.item");
    if (!a) return false;
    if (a.classList.contains("has-age") !== !!p.ageText) return false;
    if (a.classList.contains("has-time") !== !!p.timeText) return false;
    const subEl = a.querySelector(".sub");
    const wantSub = p.hasSub !== false;
    if (!!subEl !== wantSub) return false;
    const keepActive = a.classList.contains("active");
    const nextCls = p.itemCls + (keepActive ? " active" : "");
    if (a.className !== nextCls) a.className = nextCls;
    if (a.getAttribute("href") !== p.href) a.setAttribute("href", p.href);
    if (a.title !== p.cardTitle) a.title = p.cardTitle;
    if (p.sideWorker) {
      if (a.dataset.sideWorker !== p.sideWorker) a.dataset.sideWorker = p.sideWorker;
    } else if (a.dataset.sideWorker !== undefined) {
      delete a.dataset.sideWorker;
    }
    if (p.paneId) {
      if (a.dataset.paneId !== p.paneId) a.dataset.paneId = p.paneId;
    } else if (a.dataset.paneId !== undefined) {
      delete a.dataset.paneId;
    }
    const glyphEl = a.querySelector(".glyph");
    if (glyphEl) {
      if (p.glyphHtml != null && glyphEl.innerHTML !== p.glyphHtml) glyphEl.innerHTML = p.glyphHtml;
      if (p.glyphTitle !== undefined && glyphEl.title !== p.glyphTitle) glyphEl.title = p.glyphTitle;
    }
    const nameEl = a.querySelector(".name");
    if (nameEl) {
      const stBadge = nameEl.querySelector(".item-st-badge");
      if (!!stBadge !== !!p.hasStBadge) return false;
      const nm = nameEl.querySelector(".nm");
      if (!nm) return false;
      if (nm.textContent !== p.label) nm.textContent = p.label;
      if (nm.title !== p.nmTitle) nm.title = p.nmTitle;
      if (p.hasStBadge) {
        const wantBadgeCls = "item-st-badge is-" + p.status;
        if (stBadge.className !== wantBadgeCls) stBadge.className = wantBadgeCls;
        if (stBadge.textContent !== p.stBadgeText) stBadge.textContent = p.stBadgeText;
      }
      if (p.ageText) {
        const ageEl = nameEl.querySelector(".item-age");
        if (!ageEl) return false;
        if (ageEl.textContent !== p.ageText) ageEl.textContent = p.ageText;
        if (ageEl.title !== p.ageTip) ageEl.title = p.ageTip;
      }
      if (p.timeText) {
        const timeEl = nameEl.querySelector(".item-time");
        if (!timeEl) return false;
        if (timeEl.textContent !== p.timeText) timeEl.textContent = p.timeText;
        if (timeEl.title !== p.timeTip) timeEl.title = p.timeTip;
        if (p.timeIso && timeEl.getAttribute?.("datetime") !== p.timeIso) timeEl.setAttribute?.("datetime", p.timeIso);
      }
    }
    if (wantSub && subEl) {
      const prevSub = gmLive() ? subEl.className + subEl.innerHTML : "";
      const wantSubCls = p.subCls || (p.subHtml != null || p.sumText ? "sub item-sum" : "sub");
      if (subEl.className !== wantSubCls) subEl.className = wantSubCls;
      if (p.subHtml != null) {
        if (subEl.innerHTML !== p.subHtml) subEl.innerHTML = p.subHtml;
      } else {
        const wantSubText = p.subText || p.sumText || p.sub;
        if (subEl.textContent !== wantSubText || subEl.childElementCount) subEl.textContent = wantSubText;
      }
      const wantSubTitle = p.subTitle || p.sumFull || "";
      if (wantSubTitle) {
        if (subEl.title !== wantSubTitle) subEl.title = wantSubTitle;
      } else if (subEl.hasAttribute?.("title")) {
        subEl.removeAttribute("title");
      }
      if (prevSub && prevSub !== subEl.className + subEl.innerHTML && performance.now() - (subEl._gmS || 0) > 220) {
        subEl._gmS = performance.now(); gmIn(subEl, "is-gm-swap");
      }
    }
    const dotEl = a.querySelector(".dot");
    if (dotEl) {
      const wantDotCls = p.dotCls || ("dot " + p.status);
      if (dotEl.className !== wantDotCls) dotEl.className = wantDotCls;
      if (dotEl.title !== p.statusTitle) dotEl.title = p.statusTitle;
    }
    return true;
  }
  function patchKeyedList(box, items, mode, sc) {
    if (!box) return false;
    box._kF = 0;
    const ready = !!box._kR;
    if (mode === 3 ? items.some((it) => it.key?.[0] !== "_") : state.ok) box._kR = 1;
    const fullHtml = items.map((it) => it.html).join("");
    if (box._html === fullHtml) return false;
    if (!canPatchSuperDom(box)) {
      box._html = fullHtml;
      box.innerHTML = fullHtml;
      return true;
    }
    let nodeMap = box._keyedMap;
    if (!(nodeMap instanceof Map)) {
      nodeMap = new Map();
      box._keyedMap = nodeMap;
      if (box.children.length) box.innerHTML = "";
    }
    const sideCollapsedHidden = box.id !== "rail-live" && isSidePanelHidden();
    if (items.length > 250 || nodeMap.size > 250) { box._keyedMap = null; box._html = fullHtml; box.innerHTML = fullHtml; return true; }
    const anim = !!(mode && ready && !box.hidden && !sideCollapsedHidden && gmLive());
    const prevTops = anim ? gmSnap(nodeMap.values()) : 0;
    const nextKeys = new Set();
    for (let i = 0; i < items.length; i++) nextKeys.add(items[i].key);
    let struct = false;
    for (const [k, node] of nodeMap) {
      if (!nextKeys.has(k)) {
        gmStop(node);
        if (node.parentNode === box) box.removeChild(node);
        nodeMap.delete(k);
        struct = true;
      }
    }
    let cursor = box.firstElementChild, mutated = false;
    const added = [];
    for (let i = 0; i < items.length; i++) {
      const it = items[i];
      let el = nodeMap.get(it.key);
      if (!el || el.parentNode !== box) {
        el = parseSuperNode(it.html);
        if (!el) continue;
        el._sideKey = it.key;
        el._sideSig = it.sig;
        nodeMap.set(it.key, el);
        if (cursor) box.insertBefore(el, cursor);
        else box.appendChild(el);
        if (!it.key.endsWith("more__")) added.push(el);
        struct = mutated = true;
        continue;
      }
      if (el._sideSig !== it.sig) {
        if (patchSidebarItemInPlace(el, it)) {
          el._sideSig = it.sig;
          mutated = true;
        } else {
          const prevActive = el.classList?.contains("active") || !!el.querySelector?.("a.item.active");
          const fresh = parseSuperNode(it.html);
          if (fresh) {
            if (prevActive) {
              if (fresh.matches?.("a.sr-agent, a.item")) fresh.classList.add("active");
              else fresh.querySelector?.("a.item")?.classList?.add("active");
            }
            gmStop(el);
            fresh._sideKey = it.key;
            fresh._sideSig = it.sig;
            const wasCursor = el === cursor;
            box.replaceChild(fresh, el);
            el = fresh;
            nodeMap.set(it.key, el);
            if (wasCursor) cursor = el;
            struct = mutated = true;
          }
        }
      }
      if (el === cursor) {
        cursor = el.nextElementSibling;
      } else {
        if (cursor) box.insertBefore(el, cursor);
        else box.appendChild(el);
        struct = mutated = true;
      }
    }
    while (cursor) {
      const next = cursor.nextElementSibling;
      gmStop(cursor);
      box.removeChild(cursor);
      cursor = next;
      struct = mutated = true;
    }
    box._html = fullHtml;
    if (anim) {
      for (let i = 0; i < added.length && i < 8; i++) gmIn(added[i], "is-gm-item-in");
      if (struct && prevTops.size) {
        if (mode === 1) gmFlip(prevTops, sc || box.closest?.(".side-scroll"));
        else box._kF = prevTops;
      }
    }
    return mutated;
  }

