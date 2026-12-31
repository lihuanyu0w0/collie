  // ───────────────────────────── Inline cite input & #/@ unified autocomplete
  const CITE_LABEL_MAX_UNITS = 1200;
  const CITE_LABEL_CLAUSE_MIN_UNITS = 600;
  const CITE_SUGGEST_MAX_ITEMS = 7;
  const CITE_TOPIC_BARE_LIMIT = 4;
  const CITE_TOPIC_MAX_ITEMS = 5;
  const CITE_MSG_BARE_WITH_TOPICS_LIMIT = 4;
  const CITE_MSG_WITH_TOPICS_LIMIT = 5;
  const AT_CIRCLE_MAX_ITEMS = 6;
  const AT_PAL_MAX_ITEMS = 8;
  const ICON_CITE_SUGGEST_ARROW = `<svg class="cs-ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M11.2 11.2 4.8 4.8"/><path d="M9.6 4.8H4.8v4.8"/></svg>`;
  const ICON_CITE_SUGGEST_TOPIC = `<svg class="cs-ico cs-ico-topic" viewBox="0 0 16 16" aria-hidden="true"><path d="M6.2 2.8 4.8 13.2M11.2 2.8 9.8 13.2M2.8 6.1h10.4M2.3 9.9h10.4"/></svg>`;
  const ICON_CITE_SUGGEST_PAL = `<svg class="cs-ico cs-ico-pal" viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="2.55"/><path d="M10.55 8v.6a1.8 1.8 0 0 0 3.6 0V8a6.15 6.15 0 1 0-2.5 4.96"/></svg>`;
  const ICON_CITE_SUGGEST_CIRCLE = `<svg class="cs-ico cs-ico-circle" viewBox="0 0 16 16" aria-hidden="true"><circle cx="5.8" cy="6.1" r="2.1"/><circle cx="10.8" cy="6.8" r="1.7"/><path d="M2.2 13.1a3.7 3.7 0 0 1 7.2 0M9.5 13.1a2.9 2.9 0 0 1 4.3-1.3"/></svg>`;
  const CITE_GENERIC_TOPICS = new Set(["话题线", "thread", "collie"]);

  function sanitizeCiteLabel(raw) {
    let s = stripInlineStatusBadges(String(raw ?? "")
      .replace(/[\r\n\t]+/g, " ")
      .replace(/[\u0000-\u001F\u007F-\u009F\u200B-\u200F\u202A-\u202E\u2066-\u2069\uFEFF]+/g, "")
      .replace(/```[\s\S]*?```/g, " ")
      .replace(/\[image:[^\]]*\]/gi, " "))
      .replace(/!\[([^\]\n]*)\]\([^)\n]*\)/g, "$1")
      .replace(/\[([^\]\n]+)\]\([^)\n]*\)/g, "$1")
      .replace(/^\s*(?:[#>*•]+|[-+*]\s+|\d+[.)]\s+)+/, "")
      .replace(/\\([!"#$%&'()*+,\-.\/:;<=>?@\[\\\]^_`{|}~])/g, "$1")
      .replace(/(\*\*|__|~~)/g, "")
      .replace(/`+/g, "")
      .replace(/[\[\]()\\]+/g, " ")
      .replace(/\s+/g, " ")
      .trim();
    s = s.replace(/^[\s,，、：:；;·•—–。！？!?]+/, "")
      .replace(/[\s,，、：:；;·•\-—–。！？!?]+$/, "")
      .trim();
    return s;
  }

  function clipCiteLabel(raw, maxUnits = CITE_LABEL_MAX_UNITS) {
    const str = sanitizeCiteLabel(raw);
    if (!str) return "";
    const enforceMaxLen = (v) => {
      const chars = Array.from(v);
      return chars.length <= 36 ? v : chars.slice(0, 35).join("").trimEnd() + "…";
    };
    if (threadTitleVisualUnits(str) <= maxUnits) return enforceMaxLen(str);
    let accU = 0;
    let bestBreak = "";
    let offset = 0;
    for (const ch of str) {
      const cu = threadTitleCharUnits(ch);
      if (accU >= CITE_LABEL_CLAUSE_MIN_UNITS && accU <= maxUnits && /[，,、：:；;—–·|]/.test(ch)) {
        bestBreak = str.slice(0, offset);
      }
      if (accU + cu > maxUnits) break;
      accU += cu;
      offset += ch.length;
    }
    if (bestBreak) {
      const cleanBreak = sanitizeCiteLabel(bestBreak);
      if (cleanBreak && threadTitleVisualUnits(cleanBreak) >= CITE_LABEL_CLAUSE_MIN_UNITS) {
        return enforceMaxLen(cleanBreak);
      }
    }
    const budget = Math.max(400, maxUnits - 100);
    let u = 0;
    let cutIdx = 0;
    for (const ch of str) {
      const cu = threadTitleCharUnits(ch);
      if (u + cu > budget) break;
      u += cu;
      cutIdx += ch.length;
    }
    let clipped = str.slice(0, cutIdx);
    const nextCh = str.slice(cutIdx, cutIdx + 1);
    if (/[A-Za-z0-9]/.test(nextCh) && /[A-Za-z0-9]$/.test(clipped)) {
      const ws = clipped.lastIndexOf(" ");
      if (ws > 0 && ws >= clipped.length - 10 && threadTitleVisualUnits(clipped.slice(0, ws)) >= 500) {
        clipped = clipped.slice(0, ws);
      }
    }
    clipped = clipped.replace(/[\s,，、：:；;·•\-—–]+$/, "").trim();
    const base = clipped || str.slice(0, Math.max(1, cutIdx)).trim();
    return enforceMaxLen(base.length < str.length ? base + "…" : base);
  }

  function isUsableCiteTopic(topic) {
    const clean = sanitizeCiteLabel(typeof cleanTopicText === "function" ? cleanTopicText(topic) : topic);
    if (!clean) return "";
    if (CITE_GENERIC_TOPICS.has(clean.toLowerCase())) return "";
    return clean;
  }

  function buildEntryCiteTopicMap(entries) {
    const map = new Map();
    const list = Array.isArray(entries) ? entries : [];
    if (Array.isArray(sup?.topics)) {
      for (const t of sup.topics) {
        const tp = isUsableCiteTopic(t?.topic || t?.title);
        if (!tp) continue;
        if (Array.isArray(t.entry_ids)) {
          for (const eid of t.entry_ids) if (eid && !map.has(eid)) map.set(eid, tp);
        }
        if (t.root_id && !map.has(t.root_id)) map.set(t.root_id, tp);
        if (t.latest_id && !map.has(t.latest_id)) map.set(t.latest_id, tp);
      }
    }
    if (list.length && typeof computeReplyThreads === "function") {
      try {
        const info = computeReplyThreads(list);
        if (info?.allMsgToRoot && info?.allThreads) {
          for (const e of list) {
            if (!e?.id || map.has(e.id)) continue;
            const rootId = info.allMsgToRoot.get(e.id);
            const th = rootId ? info.allThreads.get(rootId) : null;
            const tp = isUsableCiteTopic(th?.topic);
            if (tp) map.set(e.id, tp);
          }
        }
      } catch {}
    }
    for (const e of list) {
      if (!e?.id) continue;
      const direct = isUsableCiteTopic(e.topic);
      if (direct) map.set(e.id, direct);
    }
    return map;
  }

  function buildCiteShortLabel(entry, opts = null) {
    const e = entry || {};
    const directTopic = isUsableCiteTopic(opts?.topic ?? e.topic);
    if (directTopic) {
      const clipped = clipCiteLabel(directTopic);
      if (clipped) return clipped;
    }
    if (e.id && opts?.topicMap instanceof Map) {
      const mapped = isUsableCiteTopic(opts.topicMap.get(e.id));
      if (mapped) {
        const clipped = clipCiteLabel(mapped);
        if (clipped) return clipped;
      }
    } else if (e.id && opts?.resolveTopic !== false && typeof allKnownEntries === "function") {
      const mapped = isUsableCiteTopic(buildEntryCiteTopicMap(allKnownEntries()).get(e.id));
      if (mapped) {
        const clipped = clipCiteLabel(mapped);
        if (clipped) return clipped;
      }
    }

    const rawText = String(e.text || "");
    const plain = typeof threadEntryPlainText === "function" ? threadEntryPlainText(e) : rawText;
    const lines = typeof cleanThreadLines === "function" ? cleanThreadLines(plain) : [sanitizeCiteLabel(plain)].filter(Boolean);
    if (lines.length) {
      let lineIdx = 0;
      while (lineIdx < lines.length - 1 && typeof isThreadAckPhrase === "function" && isThreadAckPhrase(stripLeadingThreadAck(lines[lineIdx]))) {
        lineIdx++;
      }
      let lead = typeof stripLeadingThreadAck === "function" ? stripLeadingThreadAck(lines[lineIdx]) : lines[lineIdx];
      if (!sanitizeCiteLabel(lead)) lead = lines[lineIdx];
      const clause = typeof extractThreadTitleClause === "function" ? (extractThreadTitleClause(lead) || lead) : lead;
      const clipped = clipCiteLabel(clause);
      if (clipped) return clipped;
    }
    const rawClipped = clipCiteLabel(plain);
    if (rawClipped) return rawClipped;

    if (/\[image:[^\]]+\]/i.test(rawText)) {
      return clipCiteLabel(tx("collie.imageMsg", "图片消息")) || "图片消息";
    }
    if (e.role === "user" && typeof splitUserAttachmentBlock === "function") {
      const split = splitUserAttachmentBlock(rawText);
      if (split.paths?.length) {
        const hasImg = split.paths.some((p) => typeof IMG_EXT !== "undefined" && IMG_EXT.test(p));
        const fb = hasImg ? tx("collie.imageMsg", "图片消息") : tx("collie.attachMsg", "附件消息");
        return clipCiteLabel(fb) || "附件消息";
      }
    }
    if (/^[ \t]{0,3}(?:`{3,}|~{3,})/m.test(rawText)) {
      return clipCiteLabel(tx("collie.codeSnippet", "代码片段")) || "代码片段";
    }
    if (Array.isArray(e.options) && e.options.some((o) => typeof o === "string" && o.trim())) {
      return clipCiteLabel(tx("collie.citeFallbackPending", "待拍板消息")) || "待拍板消息";
    }
    return clipCiteLabel(tx("collie.citeFallbackMsg", "历史消息")) || "历史消息";
  }

  function insertCiteTokenIntoValue(value, start, end, label, entryId, opts = null) {
    const text = String(value ?? "");
    const eid = String(entryId || "").trim();
    const safeLabel = sanitizeCiteLabel(label) || clipCiteLabel(tx("collie.citeFallbackMsg", "历史消息")) || "历史消息";
    const s = Math.max(0, Math.min(text.length, typeof start === "number" ? start : text.length));
    const e = Math.max(s, Math.min(text.length, typeof end === "number" ? end : s));
    const before = text.slice(0, s);
    const after = text.slice(e);
    const needLeadSpace = !opts?.fromHashTrigger && before.length > 0 && !/[\s\u00A0\u3000(\[{（【「『“‘：，、；]$/.test(before);
    const lead = needLeadSpace ? " " : "";
    const token = `[${safeLabel}](#${eid})`;
    const hasTrailSpace = /^[ \t]/.test(after);
    const trail = hasTrailSpace ? "" : " ";
    const nextValue = before + lead + token + trail + after;
    const caret = before.length + lead.length + token.length + 1;
    return { value: nextValue, caret, token };
  }

  function extractHashCiteTrigger(value, caretPos, selectionEnd = caretPos) {
    const text = String(value ?? "");
    const start = typeof caretPos === "number" ? caretPos : text.length;
    const end = typeof selectionEnd === "number" ? selectionEnd : start;
    if (start !== end || start <= 0 || start > text.length) return null;
    if (start < text.length && /^[\p{L}\p{N}_]/u.test(text.slice(start))) return null;
    const before = text.slice(0, start);
    const m = before.match(/(?:^|[\s\u00A0\u3000])#([^\s\u00A0\u3000]*)$/);
    if (!m) return null;
    const query = m[1] || "";
    if (query.startsWith("#")) return null;
    const hashStart = start - query.length - 1;
    return { start: hashStart, end: start, query };
  }

  function isInsideCodeContext(textBefore) {
    const s = String(textBefore || "");
    if (!s) return false;
    const fenceMatches = s.match(/^[ \t]{0,3}(?:`{3,}|~{3,})/gm);
    if (fenceMatches && fenceMatches.length % 2 === 1) return true;
    const lastNl = s.lastIndexOf("\n");
    const line = lastNl >= 0 ? s.slice(lastNl + 1) : s;
    const ticks = line.replace(/\\`/g, "").match(/`/g);
    return !!(ticks && ticks.length % 2 === 1);
  }

  function extractAtPalTrigger(value, caretPos, selectionEnd = caretPos) {
    const text = String(value ?? "");
    const start = typeof caretPos === "number" ? caretPos : text.length;
    const end = typeof selectionEnd === "number" ? selectionEnd : start;
    if (start !== end || start <= 0 || start > text.length) return null;
    if (start < text.length && /^[\p{L}\p{N}_]/u.test(text.slice(start))) return null;
    const before = text.slice(0, start);
    const m = before.match(/(?:^|[\s\u00A0\u3000,，。！？!?;；:：、(\[（【「『“‘])@([^\s\u00A0\u3000@`"'<>()={};]*)$/);
    if (!m) return null;
    const query = m[1] || "";
    if (query.startsWith("@")) return null;
    const atStart = start - query.length - 1;
    if (isInsideCodeContext(before.slice(0, atStart))) return null;
    return { start: atStart, end: start, query };
  }

  function insertAtPalTokenIntoValue(value, start, end, name) {
    const text = String(value ?? "");
    const safeName = String(name ?? "")
      .replace(/[\r\n\t]+/g, " ")
      .replace(/\s+/g, " ")
      .trim()
      .replace(/^@+/, "")
      .trim();
    const s = Math.max(0, Math.min(text.length, typeof start === "number" ? start : text.length));
    const e = Math.max(s, Math.min(text.length, typeof end === "number" ? end : s));
    const before = text.slice(0, s);
    const after = text.slice(e);
    const token = `@${safeName}`;
    const hasTrailSpace = /^[ \t]/.test(after);
    const trail = hasTrailSpace ? "" : " ";
    const nextValue = before + token + trail + after;
    const caret = before.length + token.length + 1;
    return { value: nextValue, caret, token };
  }

  function collectPairedPalCandidates() {
    const pr = superPeersCache || peersPayload || autoCache?.integrations?.peersData || null;
    const rawPeers = Array.isArray(pr?.peers) ? pr.peers : (Array.isArray(sup?.peers) ? sup.peers : []);
    const out = [];
    const seen = new Set();
    const peerById = new Map();
    for (const p of rawPeers) {
      if (!p || typeof p !== "object") continue;
      const id = String(p.id || "").trim();
      const name = String(p.name || id).replace(/[\r\n\t]+/g, " ").replace(/\s+/g, " ").trim();
      if (id && !peerById.has(id)) peerById.set(id, { id, name: name || id });
      const st = String(p.status || "").trim().toLowerCase();
      if (st === "pending_incoming" || st === "pending_outgoing" || st === "revoked_by_peer" || st === "auth_failed" || st === "rejected") continue;
      if (!name) continue;
      const key = "peer:" + (id || name).toLowerCase();
      if (seen.has(key)) continue;
      seen.add(key);
      out.push({
        kind: "peer",
        id: id || name,
        name,
        label: name,
        note: String(p.note || "").replace(/[\r\n\t]+/g, " ").replace(/\s+/g, " ").trim(),
        status: st || "active",
        lastActiveMs: typeof toValidTs === "function" ? toValidTs(p.last_active_at || p.last_ok_at || p.updated_at || p.created_at) : 0,
      });
    }
    const rawCircles = Array.isArray(pr?.circles) ? pr.circles : (Array.isArray(sup?.circles) ? sup.circles : []);
    for (const c of rawCircles) {
      if (!c || typeof c !== "object") continue;
      if (c.archived || c.closed) continue;
      const id = String(c.id || "").trim();
      const name = String(c.name || c.title || id).replace(/[\r\n\t]+/g, " ").replace(/\s+/g, " ").trim();
      if (!name) continue;
      const key = "circle:" + (id || name).toLowerCase();
      if (seen.has(key)) continue;
      seen.add(key);
      const topic = String(c.topic || "").replace(/^#+/, "").trim();
      const memberEntries = Array.isArray(c.members) && c.members.length
        ? c.members.map((m) => {
            const mid = String(m?.id || "").trim();
            const mname = String(m?.name || (mid ? peerById.get(mid)?.name : "") || mid).trim();
            return { id: mid, name: mname };
          })
        : (Array.isArray(c.member_ids) ? c.member_ids : []).map((rawMid) => {
            const mid = String(rawMid || "").trim();
            const hit = mid ? peerById.get(mid) : null;
            return { id: mid, name: hit?.name || mid };
          });
      const shortNames = [];
      const memberTokens = [];
      const seenMemberTok = new Set();
      for (const m of memberEntries) {
        const rawMName = String(m.name || "").replace(/[\r\n\t]+/g, " ").replace(/\s+/g, " ").trim();
        const rawMId = String(m.id || "").trim();
        const shortName = rawMName
          .replace(/^@+/, "")
          .replace(/(?:\s*的\s*Collie|\s*['’]s\s+Collie)$/i, "")
          .trim() || rawMName || rawMId;
        if (shortName) shortNames.push(shortName);
        for (const tok of [rawMName, shortName, rawMId]) {
          const low = tok.toLowerCase();
          if (low && !seenMemberTok.has(low)) {
            seenMemberTok.add(low);
            memberTokens.push(tok);
          }
        }
      }
      const memberCount = Number(c.member_count) || memberEntries.length;
      const explicitNote = String(c.note || c.desc || c.description || "").replace(/[\r\n\t]+/g, " ").replace(/\s+/g, " ").trim();
      const memberPreview = shortNames.length > 3 ? `${shortNames.slice(0, 3).join("/")}…` : shortNames.join("/");
      const metaParts = [];
      if (memberCount > 0) metaParts.push(tx("peer.circleMemberCount", "{n} 位", { n: memberCount }));
      if (memberPreview) metaParts.push(memberPreview);
      else if (topic) metaParts.push(`#${topic}`);
      out.push({
        kind: "circle",
        id: id || name,
        name,
        label: name,
        topic,
        memberCount,
        memberNames: shortNames,
        memberSearch: memberTokens.join(" "),
        note: metaParts.length ? metaParts.join(" · ") : explicitNote,
        status: "active",
        lastActiveMs: typeof toValidTs === "function" ? toValidTs(c.updated_at || c.created_at) : 0,
      });
    }
    return out;
  }

  function hasPairedPals() {
    const pr = superPeersCache || peersPayload || autoCache?.integrations?.peersData || null;
    const hasCircles = (Array.isArray(pr?.circles) && pr.circles.some((c) => c && !c.archived && !c.closed))
      || (Array.isArray(sup?.circles) && sup.circles.some((c) => c && !c.archived && !c.closed));
    const sum = sup?.peers_summary;
    if (sum && typeof sum === "object") {
      const sumPaired = (Number(sum.active) || 0) + (Number(sum.paused) || 0);
      if (sumPaired <= 0) return hasCircles;
    }
    if (pr && (Array.isArray(pr.peers) || Array.isArray(pr.circles))) {
      return collectPairedPalCandidates().length > 0;
    }
    if (Array.isArray(sup?.peers) || Array.isArray(sup?.circles)) {
      return collectPairedPalCandidates().length > 0;
    }
    return hasCircles || !!(sum && ((Number(sum.active) || 0) + (Number(sum.paused) || 0) > 0));
  }

  function rankPalCandidates(pals, query, opts = null) {
    const list = Array.isArray(pals) ? pals : collectPairedPalCandidates();
    if (!list.length) return [];
    const limit = Math.max(1, Math.min(12, Number(opts?.limit) || AT_PAL_MAX_ITEMS));
    const q = String(query ?? "").trim().toLowerCase();
    const compactQ = q.replace(/[\s@\-_:/]+/g, "");
    const nameCounts = new Map();
    for (const p of list) {
      if (!p || !p.name) continue;
      const k = p.name.toLowerCase();
      nameCounts.set(k, (nameCounts.get(k) || 0) + 1);
    }
    const scored = [];
    for (const p of list) {
      if (!p || !p.name) continue;
      const nameLow = p.name.toLowerCase();
      const idLow = String(p.id || "").toLowerCase();
      const noteLow = String(p.note || "").toLowerCase();
      const memberLow = String(p.memberSearch || "").toLowerCase();
      const topicLow = String(p.topic || "").toLowerCase();
      let score = 0;
      if (!q) {
        score = p.status === "paused" ? 8 : 12;
      } else {
        const compactName = nameLow.replace(/[\s@\-_:/]+/g, "");
        const compactId = idLow.replace(/[\s@\-_:/]+/g, "");
        const compactMember = memberLow.replace(/[\s@\-_:/]+/g, "");
        const compactNote = noteLow.replace(/[\s@\-_:/]+/g, "");
        const compactTopic = topicLow.replace(/[\s@#\-_:/]+/g, "");
        if (idLow === q || nameLow === q) score = 120;
        else if (nameLow.startsWith(q) || idLow.startsWith(q)) score = 100;
        else if (nameLow.includes(q) || idLow.includes(q)) score = 80;
        else if (compactQ.length >= 2 && (compactName.includes(compactQ) || compactId.includes(compactQ))) score = 70;
        else if (memberLow && (memberLow.startsWith(q) || memberLow.includes(" " + q))) score = 64;
        else if (noteLow.startsWith(q) || (topicLow && topicLow.startsWith(q))) score = 60;
        else if (memberLow && memberLow.includes(q)) score = 54;
        else if (noteLow.includes(q) || (topicLow && topicLow.includes(q))) score = 50;
        else if (compactQ.length >= 2 && ((compactMember && compactMember.includes(compactQ)) || compactNote.includes(compactQ) || (compactTopic && compactTopic.includes(compactQ)))) score = 42;
        if (!score) continue;
        if (p.status !== "paused") score += 2;
      }
      const isDupName = (nameCounts.get(nameLow) || 0) > 1;
      const disambigId = isDupName && p.id && idLow !== nameLow ? p.id : "";
      let summary = p.note || "";
      if (!summary && p.status === "paused") summary = tx("collie.palPausedTag", "已暂停");
      if (!p.note && disambigId) summary = summary ? `${summary} · ${disambigId}` : disambigId;
      scored.push({
        ...p,
        summary,
        score,
      });
    }
    scored.sort((a, b) => (b.score - a.score) || ((b.lastActiveMs || 0) - (a.lastActiveMs || 0)) || a.name.localeCompare(b.name));
    return scored.slice(0, limit);
  }

  function rankTopicCiteCandidates(query, opts = null) {
    const wrappedList = Array.isArray(opts?.topics)
      ? opts.topics.map((t) => ({ t, fromActiveTopics: true }))
      : [
          ...(Array.isArray(sup?.topics) ? sup.topics.map((t) => ({ t, fromActiveTopics: true })) : []),
          ...(Array.isArray(sup?.threads) ? sup.threads.map((t) => ({ t, fromActiveTopics: false })) : []),
        ];
    if (!wrappedList.length) return [];
    const q = String(query ?? "").trim().toLowerCase();
    const compactQ = q.replace(/[\s#\-_:/]+/g, "");
    const defaultLimit = q ? CITE_TOPIC_MAX_ITEMS : CITE_TOPIC_BARE_LIMIT;
    const limit = Math.max(1, Math.min(CITE_TOPIC_MAX_ITEMS, Number(opts?.limit) || defaultLimit));
    const seenRoot = new Set();
    const seenKey = new Set();
    const scored = [];
    for (let i = 0; i < wrappedList.length; i++) {
      const { t, fromActiveTopics } = wrappedList[i];
      if (!t || typeof t !== "object") continue;
      if (t.closed || t.archived) continue;
      const latestRaw = String(t.latest_id || "").trim();
      const rootRaw = String(t.root_id || "").trim();
      const latestOk = /^e\d+$/.test(latestRaw) && !(typeof isPendingChatDelete === "function" && isPendingChatDelete(latestRaw));
      const rootOk = /^e\d+$/.test(rootRaw) && !(typeof isPendingChatDelete === "function" && isPendingChatDelete(rootRaw));
      const targetId = latestOk ? latestRaw : (rootOk ? rootRaw : "");
      if (!targetId) continue;
      const dedupRoot = rootRaw || targetId;
      if (seenRoot.has(dedupRoot)) continue;
      const rawTitle = typeof cleanTopicText === "function" ? cleanTopicText(t.topic || t.title || "") : String(t.topic || t.title || "").trim();
      const usable = isUsableCiteTopic(rawTitle);
      if (!usable) continue;
      const label = clipCiteLabel(usable);
      if (!label) continue;
      const normKey = typeof normalizeTopicKey === "function" ? normalizeTopicKey(usable) : usable.toLowerCase();
      if (normKey && seenKey.has(normKey)) continue;
      seenRoot.add(dedupRoot);
      if (normKey) seenKey.add(normKey);
      const fullRaw = typeof cleanTopicText === "function" ? cleanTopicText(t.full_title || t.title || usable) : String(t.full_title || t.title || usable).trim();
      const isPending = !!(t.pending_kind || (Array.isArray(t.pending_ids) && t.pending_ids.length));
      const isLiveActive = !!(
        t.router_busy
        || (Array.isArray(t.active_workers) && t.active_workers.length > 0)
        || t.has_waiting_timer
        || t.waiting_timer_next_run
        || t.stuck
      );
      const atMs = typeof toValidTs === "function" ? toValidTs(t.latest_at || t.updated_at) : 0;
      const when = t.latest_at ? sepTime(t.latest_at) : "";
      let score = 0;
      if (!q) {
        score = (fromActiveTopics ? 20 : 10) + (isLiveActive ? 8 : 0) + (t.pinned ? 4 : 0) + (isPending ? 3 : 0);
      } else {
        const lblLow = label.toLowerCase();
        const rawLow = usable.toLowerCase();
        const fullLow = fullRaw.toLowerCase();
        const compactRaw = rawLow.replace(/[\s#\-_:/`*]+/g, "");
        const compactFull = fullLow.replace(/[\s#\-_:/`*]+/g, "");
        if (lblLow === q || rawLow === q) score = 120;
        else if (lblLow.startsWith(q) || rawLow.startsWith(q) || fullLow.startsWith(q)) score = 100;
        else if (lblLow.includes(q) || rawLow.includes(q) || fullLow.includes(q)) score = 80;
        else if (compactQ.length >= 2 && (compactRaw.includes(compactQ) || compactFull.includes(compactQ))) score = 65;
        if (!score) continue;
        if (isPending) score += 6;
        if (isLiveActive) score += 4;
        if (t.pinned) score += 2;
        if (fromActiveTopics) score += 2;
      }
      const rawPreview = citeEntrySummary(t.preview || "");
      const normLbl = typeof normalizeThreadCompareText === "function" ? normalizeThreadCompareText(label) : label.toLowerCase();
      const normPrev = typeof normalizeThreadCompareText === "function" ? normalizeThreadCompareText(rawPreview) : rawPreview.toLowerCase();
      const redundant = !rawPreview || (normLbl && normPrev && (normPrev === normLbl || (normLbl.includes(normPrev) && normPrev.length <= normLbl.length)));
      scored.push({
        kind: "topic",
        id: targetId,
        rootId: dedupRoot,
        topic: usable,
        label,
        summary: redundant ? "" : rawPreview,
        when,
        isPending,
        score,
        atMs,
        idNum: typeof entryIdNum === "function" ? entryIdNum(targetId) : 0,
      });
    }
    scored.sort((a, b) => (b.score - a.score) || ((b.atMs || 0) - (a.atMs || 0)) || ((b.idNum || 0) - (a.idNum || 0)));
    return scored.slice(0, limit);
  }

  function rankCiteCandidates(entries, query, opts = null) {
    const list = Array.isArray(entries) ? entries : [];
    const limit = Math.max(1, Math.min(8, Number(opts?.limit) || CITE_SUGGEST_MAX_ITEMS));
    const q = String(query ?? "").trim().toLowerCase();
    const compactQ = q.replace(/[\s#\-_:/]+/g, "");
    const topicMap = opts?.topicMap instanceof Map ? opts.topicMap : buildEntryCiteTopicMap(list);
    const seen = new Set();
    const dedup = [];
    for (let i = list.length - 1; i >= 0; i--) {
      const e = list[i];
      if (!e || !e.id || !/^e\d+$/.test(String(e.id))) continue;
      if (e.role !== "collie" && e.role !== "user") continue;
      if (seen.has(e.id)) continue;
      if (typeof isHiddenSuperEntry === "function" && isHiddenSuperEntry(e)) continue;
      seen.add(e.id);
      dedup.push({ entry: e, recency: i });
    }

    const scored = [];
    for (let idx = 0; idx < dedup.length; idx++) {
      const { entry: e, recency } = dedup[idx];
      const topic = topicMap.get(e.id) || "";
      const label = buildCiteShortLabel(e, { topic, topicMap, resolveTopic: false });
      const rawPlain = typeof threadEntryPlainText === "function" ? threadEntryPlainText(e) : String(e.text || "");
      const summary = citeEntrySummary(rawPlain);
      const isPending = typeof opts?.isPending === "function" ? !!opts.isPending(e) : isCiteTargetOpenPending(e, e.id);
      const when = e.at ? sepTime(e.at) : "";
      let score = 0;
      if (!q) {
        score = 10;
      } else {
        const idLow = String(e.id).toLowerCase();
        const topicLow = topic.toLowerCase();
        const labelLow = label.toLowerCase();
        const bodyLow = String(rawPlain || "").toLowerCase();
        const compactTopic = topicLow ? topicLow.replace(/[\s#\-_:/`*]+/g, "") : "";
        const compactLabel = labelLow.replace(/[\s#\-_:/`*]+/g, "");
        const compactBody = bodyLow.replace(/[\s#\-_:/`*]+/g, "");
        if (idLow === q || (/^\d+$/.test(q) && idLow === "e" + q)) score = 120;
        else if ((topicLow && topicLow.startsWith(q)) || labelLow.startsWith(q)) score = 100;
        else if ((topicLow && topicLow.includes(q)) || labelLow.includes(q)) score = 80;
        else if (idLow.startsWith(q) || (/^\d+$/.test(q) && idLow.startsWith("e" + q))) score = 70;
        else if (compactQ.length >= 2 && ((compactTopic && compactTopic.includes(compactQ)) || compactLabel.includes(compactQ))) score = 65;
        else if (bodyLow.startsWith(q)) score = 50;
        else if (bodyLow.includes(q)) score = 40;
        else if (compactQ.length >= 2 && compactBody.includes(compactQ)) score = 35;
        if (!score) continue;
        if (isPending) score += 6;
      }
      const normLbl = typeof normalizeThreadCompareText === "function" ? normalizeThreadCompareText(label) : label.toLowerCase();
      const normSum = typeof normalizeThreadCompareText === "function" ? normalizeThreadCompareText(summary) : summary.toLowerCase();
      const redundant = !summary || (normLbl && normSum && (normSum === normLbl || (normLbl.includes(normSum) && normSum.length <= normLbl.length)));
      const displaySummary = redundant
        ? (e.role === "user" ? tx("common.you", "你") : (typeof identityDisplayName === "function" ? identityDisplayName() : "Collie"))
        : summary;
      scored.push({
        id: e.id,
        entry: e,
        topic,
        label,
        summary: displaySummary,
        when,
        isPending,
        score,
        recency,
      });
    }
    scored.sort((a, b) => (b.score - a.score) || (b.recency - a.recency));
    return scored.slice(0, limit);
  }

  var citeSuggestState = {
    open: false,
    mode: "hash",
    items: [],
    topicCount: 0,
    circleCount: 0,
    activeIdx: 0,
    trigger: null,
    targetInp: null,
    anchorEl: null,
    floating: false,
    dismissedHashPos: -1,
    dismissedInput: null,
    dismissedMode: "",
    pointerInside: false,
    pointerInsideUntil: 0,
    bound: false,
    activeMenuKind: "",
    atFetchPending: false,
  };

