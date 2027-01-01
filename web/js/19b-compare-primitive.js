  // ───────────────────────────── frameless compare primitive + --opt linkage
  function splitComparePipeRow(rawLine) {
    const line = String(rawLine || "").trim();
    if (!line || !line.includes("|")) return null;
    let body = line;
    if (body.length >= 2 && body.startsWith("|") && body.endsWith("|")) {
      body = body.slice(1, -1);
    }
    const cells = [];
    let cur = "";
    for (let i = 0; i < body.length; i++) {
      const ch = body[i];
      if (ch === "\\" && i + 1 < body.length && body[i + 1] === "|") {
        cur += "|";
        i++;
        continue;
      }
      if (ch === "|") {
        cells.push(cur.trim());
        cur = "";
        continue;
      }
      cur += ch;
    }
    cells.push(cur.trim());
    return cells;
  }

  function isCompareSepRow(rawLine) {
    const line = String(rawLine || "").trim();
    if (!line || !line.includes("|") || !line.includes("-")) return false;
    return /^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)+\|?$/.test(line);
  }

  function splitComparePrimaryAndNote(rawCell) {
    const s = String(rawCell || "").trim();
    if (!s) return { primary: "", note: "" };
    const m = s.match(/\s+::\s+|(?<![A-Za-z0-9_:])::(?![A-Za-z0-9_:\/])/);
    if (!m || m.index < 0) return { primary: s, note: "" };
    const primary = s.slice(0, m.index).trim();
    const note = s.slice(m.index + m[0].length).trim();
    if (!primary) return { primary: s, note: "" };
    return { primary, note };
  }

  function parseComparePlanHeader(rawCell) {
    const { primary, note } = splitComparePrimaryAndNote(rawCell);
    let name = primary;
    let recommended = false;
    const tagRe = /(?:\s*(?:\[(?:推荐|rec(?:ommended)?)\]|[（(](?:推荐|rec(?:ommended)?)[）)]))+$/i;
    if (tagRe.test(name)) {
      name = name.replace(tagRe, "").trim();
      recommended = true;
    }
    if (!recommended && /(?<!\*)\*$/.test(name)) {
      const singleStars = name.match(/(?<!\*)\*(?!\*)/g) || [];
      if (singleStars.length === 1) {
        name = name.replace(/\s*\*$/, "").trim();
        recommended = true;
      }
    }
    if (!name) return null;
    return { name, sub: note, recommended };
  }

  function parseCompareCell(rawCell) {
    let { primary, note } = splitComparePrimaryAndNote(rawCell);
    let tone = "";
    const toneRe = /\s*\[(ok|warn|danger|info)\]$/i;
    const pm = primary.match(toneRe);
    if (pm) {
      const stripped = primary.slice(0, pm.index).trim();
      if (stripped) {
        primary = stripped;
        tone = pm[1].toLowerCase();
      }
    }
    if (!tone && note) {
      const nm = note.match(toneRe);
      if (nm) {
        note = note.slice(0, nm.index).trim();
        tone = nm[1].toLowerCase();
      }
    }
    if (!primary) return null;
    const isNum = /^(?:[~≈<>≤≥±+\-−]?\s*\d[\d,.]*(?:\s*(?:ms|s|m|h|d|%|x|×|KB|MB|GB|KiB|MiB|GiB|B|次|项|条|页|个|人|元|万))?(?:\s*[-–~\/]\s*[~≈<>≤≥±+\-−]?\s*\d[\d,.]*(?:\s*(?:ms|s|m|h|d|%|x|×|KB|MB|GB|KiB|MiB|GiB|B))?)?)$/i.test(primary);
    return { value: primary, note, tone, isNum };
  }

  function parseCompareBlock(raw) {
    const lines = String(raw || "")
      .replace(/\r\n?/g, "\n")
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean);
    if (lines.length < 2) return null;
    const headerCells = splitComparePipeRow(lines[0]);
    if (!headerCells) return null;
    let startIdx = 1;
    if (lines.length > 2 && isCompareSepRow(lines[1])) startIdx = 2;
    const bodyLines = lines.slice(startIdx);
    if (!bodyLines.length || bodyLines.length > 24) return null;
    const parsedRows = [];
    for (let i = 0; i < bodyLines.length; i++) {
      const cells = splitComparePipeRow(bodyLines[i]);
      if (!cells) return null;
      parsedRows.push(cells);
    }
    let dimHeader = "";
    let rawPlanCells = null;
    if ((headerCells.length === 3 || headerCells.length === 4) && parsedRows.every((r) => r.length === headerCells.length)) {
      dimHeader = headerCells[0];
      rawPlanCells = headerCells.slice(1);
    } else if ((headerCells.length === 2 || headerCells.length === 3) && headerCells[0] && parsedRows.every((r) => r.length === headerCells.length + 1)) {
      dimHeader = "";
      rawPlanCells = headerCells;
    } else {
      return null;
    }
    if (rawPlanCells.length < 2 || rawPlanCells.length > 3) return null;
    const plans = [];
    for (let i = 0; i < rawPlanCells.length; i++) {
      const p = parseComparePlanHeader(rawPlanCells[i]);
      if (!p) return null;
      plans.push(p);
    }
    const rows = [];
    for (let i = 0; i < parsedRows.length; i++) {
      const r = parsedRows[i];
      const label = r[0];
      if (!label) return null;
      const cells = [];
      for (let c = 1; c < r.length; c++) {
        const cell = parseCompareCell(r[c]);
        if (!cell) return null;
        cells.push(cell);
      }
      rows.push({ label, cells });
    }
    return { dimHeader, plans, rows };
  }

  function renderCompareBlock(raw, inlineFn = null) {
    const parsed = parseCompareBlock(raw);
    if (!parsed) return "";
    const fmt = (s) => (typeof inlineFn === "function" ? inlineFn(esc(s)) : esc(s));
    const colCount = parsed.plans.length;
    const rowTracks = parsed.rows.length + 1;
    const recLabel = tx("md.compareRec", "推荐");
    const dimHeadHtml = `<div class="md-cmp-dim-head">${parsed.dimHeader ? fmt(parsed.dimHeader) : ""}</div>`;
    const dimLabelsHtml = parsed.rows.map((r) => `<div class="md-cmp-dim-lbl">${fmt(r.label)}</div>`).join("");
    const dimColHtml = `<div class="md-cmp-dim-col" aria-hidden="true">${dimHeadHtml}${dimLabelsHtml}</div>`;
    const planColsHtml = parsed.plans.map((p, idx) => {
      const num = idx + 1;
      const aria = p.recommended
        ? tx("md.compareOptionRecAria", "方案 {n}：{name}（推荐）", { n: num, name: p.name })
        : tx("md.compareOptionAria", "方案 {n}：{name}", { n: num, name: p.name });
      const recTagHtml = p.recommended ? `<span class="md-cmp-rec">${esc(recLabel)}</span>` : "";
      const subHtml = p.sub ? `<div class="md-cmp-sub">${fmt(p.sub)}</div>` : "";
      const cellsHtml = parsed.rows.map((r) => {
        const cell = r.cells[idx];
        const toneAttr = cell.tone ? ` data-tone="${cell.tone}"` : "";
        const valCls = cell.isNum ? "md-cmp-val is-num" : "md-cmp-val";
        const noteHtml = cell.note ? `<span class="md-cmp-note">${fmt(cell.note)}</span>` : "";
        return `<div class="md-cmp-cell"${toneAttr}><span class="md-cmp-cell-k">${fmt(r.label)}</span><span class="${valCls}">${fmt(cell.value)}</span>${noteHtml}</div>`;
      }).join("");
      return `<div class="md-cmp-col${p.recommended ? " is-rec" : ""}" role="group" aria-label="${esc(aria)}" data-cmp-idx="${num}"><div class="md-cmp-head"><div class="md-cmp-head-row"><span class="md-cmp-id"><span class="md-cmp-num" aria-hidden="true">${num}</span><span class="md-cmp-name">${fmt(p.name)}</span></span>${recTagHtml}</div>${subHtml}</div>${cellsHtml}</div>`;
    }).join("");
    return `<div class="md-compare" role="region" aria-label="${esc(tx("md.compareAria", "方案对照"))}" data-cols="${colCount}" style="--cmp-cols:${colCount};--cmp-rows:${rowTracks}"><div class="md-cmp-grid">${dimColHtml}${planColsHtml}</div></div>`;
  }

  function countComparePlansInText(src) {
    const text = String(src || "");
    if (!text || !text.toLowerCase().includes("compare")) return 0;
    const lines = text.replace(/\r\n?/g, "\n").split("\n");
    let count = 0;
    let listContentIndent = 0;
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const m = line.match(/^([ \t]*)(`{3,}|~{3,})(.*)$/);
      if (m) {
        const indent = typeof measureMdIndent === "function" ? measureMdIndent(m[1]) : m[1].length;
        const fenceCh = m[2][0];
        const fenceLen = m[2].length;
        const info = m[3];
        const allowedIndent = listContentIndent > 0 ? listContentIndent + 3 : 3;
        if (indent <= allowedIndent && !(fenceCh === "`" && info.includes("`"))) {
          const j = typeof scanFencedBlockEnd === "function"
            ? scanFencedBlockEnd(lines, i, indent, fenceCh, fenceLen, info, false)
            : lines.length;
          const tag = String(info || "").trim().split(/[\s{:]/)[0].toLowerCase().replace(/^language-/, "");
          if (tag === "compare") {
            const bodyLines = [];
            for (let k = i + 1; k < j; k++) {
              bodyLines.push(typeof stripMdIndent === "function" ? stripMdIndent(lines[k], indent) : lines[k]);
            }
            const parsed = parseCompareBlock(bodyLines.join("\n"));
            if (parsed) count = parsed.plans.length;
          }
          i = j;
          continue;
        }
      }
      if (typeof listItemContentIndent === "function") {
        const liCol = listItemContentIndent(line);
        if (liCol > 0) listContentIndent = liCol;
        else if (line.trim() && (typeof measureMdIndent === "function" ? measureMdIndent((line.match(/^[ \t]*/) || [""])[0]) : 0) === 0) listContentIndent = 0;
      }
    }
    return count;
  }

  function setCompareLinkedHover(msgEl, idx) {
    if (!msgEl || typeof msgEl.querySelectorAll !== "function") return;
    const active = idx === "1" || idx === "2" || idx === "3" ? idx : "";
    const targets = msgEl.querySelectorAll(".md-cmp-col[data-cmp-idx], .reply-opt[data-cmp-idx]");
    for (let i = 0; i < targets.length; i++) {
      const node = targets[i];
      const hit = !!(active && (node.dataset?.cmpIdx || node.getAttribute?.("data-cmp-idx")) === active);
      node.classList?.toggle?.("is-linked-hover", hit);
    }
  }

  function bindCompareOptLinkage() {
    if (typeof document === "undefined" || typeof document.addEventListener !== "function") return;
    if (document._collieCompareBound) return;
    document._collieCompareBound = true;
    const LINK_SEL = ".md-cmp-col[data-cmp-idx], .reply-opt[data-cmp-idx]";
    document.addEventListener("pointerover", (ev) => {
      if (ev.pointerType === "touch") return;
      const el = ev.target?.closest?.(LINK_SEL);
      if (!el) return;
      const msgEl = el.closest?.(".msg");
      if (!msgEl || !msgEl.querySelector?.(".md-compare")) return;
      setCompareLinkedHover(msgEl, el.dataset?.cmpIdx || el.getAttribute?.("data-cmp-idx") || "");
    });
    document.addEventListener("pointerout", (ev) => {
      if (ev.pointerType === "touch") return;
      const el = ev.target?.closest?.(LINK_SEL);
      if (!el) return;
      if (ev.relatedTarget && typeof el.contains === "function" && el.contains(ev.relatedTarget)) return;
      const msgEl = el.closest?.(".msg");
      if (!msgEl) return;
      const next = ev.relatedTarget?.closest?.(LINK_SEL);
      if (next && next.closest?.(".msg") === msgEl) {
        setCompareLinkedHover(msgEl, next.dataset?.cmpIdx || next.getAttribute?.("data-cmp-idx") || "");
        return;
      }
      setCompareLinkedHover(msgEl, "");
    });
    document.addEventListener("focusin", (ev) => {
      const el = ev.target?.closest?.(".reply-opt[data-cmp-idx]");
      if (!el) return;
      const msgEl = el.closest?.(".msg");
      if (!msgEl || !msgEl.querySelector?.(".md-compare")) return;
      setCompareLinkedHover(msgEl, el.dataset?.cmpIdx || el.getAttribute?.("data-cmp-idx") || "");
    });
    document.addEventListener("focusout", (ev) => {
      const el = ev.target?.closest?.(".reply-opt[data-cmp-idx]");
      if (!el) return;
      const msgEl = el.closest?.(".msg");
      if (!msgEl) return;
      const next = ev.relatedTarget?.closest?.(".reply-opt[data-cmp-idx]");
      if (next && next.closest?.(".msg") === msgEl) return;
      setCompareLinkedHover(msgEl, "");
    });
    document.addEventListener("click", (ev) => {
      const el = ev.target?.closest?.(".reply-opt[data-cmp-idx]");
      if (!el) return;
      const msgEl = el.closest?.(".msg");
      if (msgEl) setCompareLinkedHover(msgEl, "");
    });
  }
  bindCompareOptLinkage();
