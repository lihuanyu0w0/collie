  const CODE_FOLD_THRESHOLD = 18;
  const CODE_FOLD_HEAD = 14;
  const ICON_MD_COPY = `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/></svg>`;
  const ICON_MD_CHEV = `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>`;
  const ICON_TASK_BOX_DONE = `<svg class="md-task-svg" viewBox="0 0 16 16" aria-hidden="true"><rect x="1.5" y="1.5" width="13" height="13" rx="4" fill="currentColor"/><path d="M4.6 8.2 6.9 10.5 11.4 5.6" fill="none" stroke="var(--md-task-chk, var(--bg))" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
  const ICON_TASK_BOX_TODO = `<svg class="md-task-svg" viewBox="0 0 16 16" aria-hidden="true"><rect x="1.5" y="1.5" width="13" height="13" rx="4" fill="none" stroke="currentColor" stroke-width="1.4"/></svg>`;
  const CALLOUT_META = {
    NOTE: { cls: "is-note", get label() { return tx("md.callout.NOTE", "说明"); }, icon: `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/></svg>` },
    TIP: { cls: "is-tip", get label() { return tx("md.callout.TIP", "提示"); }, icon: `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M9 18h6M10 22h4M12 2a7 7 0 0 0-4 12.7c.6.5 1 1.2 1 2h6c0-.8.4-1.5 1-2A7 7 0 0 0 12 2Z"/></svg>` },
    IMPORTANT: { cls: "is-important", get label() { return tx("md.callout.IMPORTANT", "重要"); }, icon: `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/><path d="M12 7.5v4M12 14.5h.01"/></svg>` },
    WARNING: { cls: "is-warn", get label() { return tx("md.callout.WARNING", "注意"); }, icon: `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 4 3 20h18L12 4Z"/><path d="M12 10v4.5M12 17.5h.01"/></svg>` },
    CAUTION: { cls: "is-caution", get label() { return tx("md.callout.CAUTION", "风险"); }, icon: `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M7.86 2h8.28L22 7.86v8.28L16.14 22H7.86L2 16.14V7.86L7.86 2Z"/><path d="M12 8v5M12 16.5h.01"/></svg>` },
  };
  const TABLE_NUM_RE = /^(?:[<>≤≥~≈±+\-−$€£¥]?\s*)?\d[\d,]*(?:\.\d+)?(?:\s*(?:%|ms|us|µs|ns|s|min|h|B|KB|MB|GB|TB|KiB|MiB|GiB|px|fps|FPS|x|×|\/s|次|行|列|条|个|张|天|小时|分钟|秒))?(?:\s*[–\-~→]\s*[+-]?\d[\d,]*(?:\.\d+)?(?:\s*(?:%|ms|s|KB|MB|GB|px|x|×))?)?$/;
  function isNumericTableCell(raw) {
    const clean = unesc(String(raw || "")).replace(/\*\*|__|~~|`|[*_]/g, "").trim();
    return !!clean && TABLE_NUM_RE.test(clean);
  }
  function splitHighlightedLines(html, keepLines) {
    let lineCount = 0;
    const openTags = [];
    for (let i = 0; i < html.length; ) {
      const ch = html[i];
      if (ch === "<") {
        const end = html.indexOf(">", i);
        if (end < 0) break;
        const tag = html.slice(i, end + 1);
        if (tag.startsWith("</")) openTags.pop();
        else if (!tag.endsWith("/>")) openTags.push(tag);
        i = end + 1;
        continue;
      }
      if (ch === "\n") {
        lineCount++;
        if (lineCount === keepLines) {
          const closeAll = openTags.length ? "</span>".repeat(openTags.length) : "";
          const reopenAll = openTags.join("");
          return { head: html.slice(0, i) + closeAll, tail: reopenAll + html.slice(i + 1) };
        }
      }
      i++;
    }
    return { head: html, tail: "" };
  }
  function renderCodeBlock(info, raw, opts = null) {
    const streamingOpen = !!opts?.streamingOpen;
    const infoTrim = String(info || "").trim();
    const infoParts = infoTrim ? infoTrim.split(/\s+/) : [];
    const lang = detectCodeLang(infoTrim, false);
    const rawTag = infoParts[0] ? infoParts[0].replace(/^language-/i, "").slice(0, 24) : "";
    const langLabel = lang ? lang.label : rawTag;
    const rawLines = raw.split("\n");
    const totalLines = rawLines.length;
    const isDiff = !streamingOpen && lang?.id === "diff";
    const collapsible = !streamingOpen && totalLines > CODE_FOLD_THRESHOLD;
    const remain = collapsible ? totalLines - CODE_FOLD_HEAD : 0;
    const hiddenAttr = SUPPORTS_UNTIL_FOUND ? 'hidden="until-found"' : 'hidden=""';
    let addCount = 0, delCount = 0;
    let bodyCodeHtml = "";
    if (streamingOpen) {
      bodyCodeHtml = esc(raw);
    } else if (isDiff) {
      const spans = rawLines.map((ln) => {
        if (/^@@/.test(ln)) return `<span class="diff-line is-hunk">${esc(ln)}</span>`;
        if (/^(?:diff |index |--- |\+\+\+ )/.test(ln)) return `<span class="diff-line is-meta">${esc(ln)}</span>`;
        if (ln.startsWith("+")) {
          addCount++;
          return `<span class="diff-line is-add has-sig"><span class="diff-sig">+</span>${esc(ln.slice(1))}</span>`;
        }
        if (ln.startsWith("-")) {
          delCount++;
          return `<span class="diff-line is-del has-sig"><span class="diff-sig">-</span>${esc(ln.slice(1))}</span>`;
        }
        if (ln.startsWith(" ")) return `<span class="diff-line has-sig"><span class="diff-sig"> </span>${esc(ln.slice(1))}</span>`;
        return `<span class="diff-line">${esc(ln)}</span>`;
      });
      bodyCodeHtml = collapsible
        ? `<span class="code-head-part">${spans.slice(0, CODE_FOLD_HEAD).join("")}</span><span class="code-tail" ${hiddenAttr}>${spans.slice(CODE_FOLD_HEAD).join("")}</span>`
        : spans.join("");
    } else {
      const hl = lang ? highlightCode(raw, lang.id) : esc(raw);
      if (collapsible) {
        const { head, tail } = splitHighlightedLines(hl, CODE_FOLD_HEAD);
        bodyCodeHtml = `<span class="code-head-part">${head}</span><span class="code-tail" ${hiddenAttr}>${tail}</span>`;
      } else {
        bodyCodeHtml = hl;
      }
    }
    const diffStatHtml = isDiff && (addCount > 0 || delCount > 0)
      ? `<span class="md-diff-stat" role="img" aria-label="${esc(tx("md.diffAria", "新增 {add} 行，删除 {del} 行", { add: addCount, del: delCount }))}">${addCount > 0 ? `<span class="add">+${addCount}</span>` : ""}${delCount > 0 ? `<span class="del">−${delCount}</span>` : ""}</span>`
      : "";
    const cornerTagInner = isDiff
      ? (diffStatHtml || `<span class="md-code-lang">Diff</span>`)
      : (langLabel ? `<span class="md-code-lang">${esc(langLabel)}</span>` : "");
    const barTagHtml = cornerTagInner ? `${cornerTagInner}<span class="md-code-sep" aria-hidden="true"></span>` : "";
    const codeBarHtml = `<div class="md-code-bar">${barTagHtml}<button type="button" class="mini-btn md-copy-btn" data-copy-code aria-label="${esc(tx("md.copyCodeAria", "复制代码"))}">${ICON_MD_COPY}<span class="md-copy-lbl">${esc(tx("common.copy", "复制"))}</span></button></div>`;
    const foldBtnHtml = collapsible
      ? `<button type="button" class="md-code-fold-btn" data-code-fold aria-expanded="false">${ICON_MD_CHEV}<span data-fold-label>${esc(tx("md.expandCode", "展开剩余 {n} 行", { n: remain }))}</span></button>`
      : "";
    const openFenceAttr = streamingOpen ? ' data-stream-open-fence="1"' : "";
    return `<div class="md-code${isDiff ? " is-diff" : ""}${cornerTagInner ? " has-tag" : ""}${collapsible ? " is-collapsed" : ""}" data-code-block${openFenceAttr}${collapsible ? ` data-foldable="1" data-total-lines="${totalLines}" data-head-lines="${CODE_FOLD_HEAD}"` : ""}>` +
      `<div class="md-code-surface">${codeBarHtml}<div class="md-code-body"><pre><code${lang ? ` data-lang="${lang.id}"` : ""}>${bodyCodeHtml}</code></pre></div>${foldBtnHtml}</div></div>`;
  }
  function renderMdGallery(rawItems) {
    if (!rawItems?.length) return "";
    const seen = new Set();
    const list = [];
    for (const it of rawItems) {
      const key = it.path ? "p:" + it.path : (it.url ? "u:" + it.url : "");
      if (!key || seen.has(key)) continue;
      seen.add(key);
      list.push(it);
    }
    const n = list.length;
    if (!n) return "";
    const sizeCls = n === 1 ? "is-1" : n === 2 ? "is-2" : n === 3 ? "is-3" : n === 4 ? "is-4" : "is-many";
    const visible = list.slice(0, 6);
    const overflow = n - visible.length;
    const renderMdTile = (it, idx, aspect) => {
      const moreHtml = idx === 5 && overflow > 0 ? `<span class="gal-more" aria-hidden="true">+${overflow}</span>` : "";
      const capText = String(it.alt || "").trim();
      const capHtml = capText ? `<span class="gal-cap">${esc(capText)}</span>` : "";
      const clampedCls = n > 1 && aspect?.clamped ? " is-clamped" : "";
      const pendAttr = n > 1 && aspect && !aspect.known ? ' data-ar-pending="1"' : "";
      const multiStyle = n > 1 && aspect ? ` style="--tile-ar:${Number(aspect.ar.toFixed(6))}"` : "";
      if (it.path) {
        const ep = esc(it.path), ea = esc(capText);
        const aria = esc(capText ? tx("file.viewImgColon", "查看大图：{cap}", { cap: capText }) : tx("file.viewImgTip", "查看大图 {name}", { name: it.path.split("/").pop() || tx("lb.image", "图片") }));
        const arStyle = n === 1 ? thumbSingleArAttr(it.path) : multiStyle;
        return `<button type="button" class="gal-tile thumb md-thumb${clampedCls}" data-img="${ep}" data-img-alt="${ea}" aria-label="${aria}"${pendAttr}${arStyle}><img alt="${ea}" decoding="async" draggable="false"${thumbImgAttrs(it.path, "md-img")}>${capHtml}${moreHtml}</button>`;
      }
      const eu = esc(it.url), ea = esc(capText);
      const loadCls = decodedThumbs.has(it.url) ? "" : " is-img-loading";
      const aria = esc(capText ? tx("file.viewImgColon", "查看大图：{cap}", { cap: capText }) : tx("file.viewImg", "查看大图"));
      const arStyle = n === 1 ? thumbSingleArAttr(it.url) : multiStyle;
      const dim = thumbDims.get(it.url);
      const dimAttr = dim ? ` width="${dim.w}" height="${dim.h}"` : "";
      return `<button type="button" class="gal-tile md-img-btn${clampedCls}" data-img-url="${eu}" data-img-alt="${ea}" aria-label="${aria}"${pendAttr}${arStyle}><img class="md-img${loadCls}" src="${eu}" alt="${ea}" loading="lazy" decoding="async" draggable="false"${dimAttr}>${capHtml}${moreHtml}</button>`;
    };
    const hiddenHtml = overflow > 0
      ? list.slice(6).map((it) => it.path
        ? `<span class="gal-hidden-item" hidden data-img="${esc(it.path)}" data-img-alt="${esc(it.alt || "")}"></span>`
        : `<span class="gal-hidden-item" hidden data-img-url="${esc(it.url)}" data-img-alt="${esc(it.alt || "")}"></span>`
      ).join("")
      : "";
    if (n === 1) {
      return `<div class="md-gallery ${sizeCls}" data-count="1" role="group" aria-label="${esc(tx("md.galleryAria", "图片画廊（{n} 张）", { n: 1 }))}">${renderMdTile(visible[0], 0, null)}</div>`;
    }
    const { html: rowsHtml, layoutSig, width } = buildJustifiedRowsHtml(visible, renderMdTile, "md", "div");
    return `<div class="md-gallery ${sizeCls}" data-count="${n}" data-justified="1" data-gal-kind="md" data-gal-w="${width}" data-gal-layout="${esc(layoutSig)}" role="group" aria-label="${esc(tx("md.galleryAria", "图片画廊（{n} 张）", { n }))}">${rowsHtml}${hiddenHtml}</div>`;
  }
  const MD_IMG_TOKEN_RE = /!\[([^\]\n]*)\]\((?:(https?:\/\/(?:[^()\s"]|\([^()\s"]*\))+)|(&lt;(?:(?!&gt;)[^\n])+&gt;|(?:[^()\s]|\([^()\s]*\))+))(?:\s+(?:&quot;(?:(?!&quot;)[^\n])*&quot;|&#39;(?:(?!&#39;)[^\n])*&#39;))?\)/g;
  function parseImageOnlyLine(escapedLine, basePath = "") {
    const trimmed = String(escapedLine || "").trim();
    if (!trimmed || !trimmed.includes("![")) return null;
    MD_IMG_TOKEN_RE.lastIndex = 0;
    const items = [];
    let pos = 0, m;
    while ((m = MD_IMG_TOKEN_RE.exec(trimmed)) !== null) {
      if (trimmed.slice(pos, m.index).trim()) return null;
      const alt = unesc(m[1] || "");
      if (m[2]) {
        items.push({ url: unesc(m[2]), alt });
      } else if (m[3]) {
        const parsed = parseLocalLinkTarget(unesc(m[3]), { allowRelative: !!basePath });
        if (!parsed) return null;
        const resolved = parsed.isAbs ? normalizeLocalPath(parsed.path, "") : normalizeLocalPath(parsed.path, basePath);
        if (!resolved || !IMG_EXT.test(resolved)) return null;
        items.push({ path: resolved, alt });
      }
      pos = MD_IMG_TOKEN_RE.lastIndex;
    }
    if (!items.length || trimmed.slice(pos).trim()) return null;
    return items;
  }
  const DETAILS_OPEN_ATTR = `(?:\\s+open(?:\\s*=\\s*(?:&quot;(?:open)?&quot;|&#39;(?:open)?&#39;|open)?)?)?`;
  const DETAILS_OPEN_RE = new RegExp(`^\\s*&lt;details(${DETAILS_OPEN_ATTR})\\s*&gt;(?:\\s*&lt;summary&gt;([\\s\\S]*?)&lt;\\/summary&gt;(?:\\s*(.*))?)?\\s*$`, "i");
  const DETAILS_CLOSE_RE = /^\s*&lt;\/details&gt;\s*$/i;
  const SUMMARY_LINE_RE = /^\s*&lt;summary&gt;([\s\S]*?)&lt;\/summary&gt;\s*$/i;
  const DETAILS_INLINE_RE = new RegExp(`^\\s*&lt;details(${DETAILS_OPEN_ATTR})\\s*&gt;\\s*(?:&lt;summary&gt;([\\s\\S]*?)&lt;\\/summary&gt;)?\\s*([\\s\\S]*?)&lt;\\/details&gt;\\s*$`, "i");
  const MD_KBD_RE = /&lt;kbd&gt;((?:(?!&lt;(?:\/?kbd\b|[a-z/!]))[^\n]){1,64})&lt;\/kbd&gt;/gi;
  const MD_BR_RE = /&lt;br[ \t]*(?:\/[ \t]*)?&gt;/gi;
  const MD_MARK_RE = /(?<![A-Za-z0-9_=])==(?![=\s])([^\n]*?(?<![=\s]))==(?![A-Za-z0-9_=])/g;
  const MD_STATUS_RE = /(?<!!)\[!(ok|warn|danger|info):([^\[\]\n\u0000\u0001]{1,160})\]([：:、，,。.;；）)！？!?】》」』”’—]*)/gi;
  const PURE_STATUS_HTML_RE = /^<span class="md-status is-(?:ok|warn|danger|info)">[^<]+<\/span>$/;
  function mdRender(src, opts = null) {
    const blocks = [];
    const mdImgPaths = new Set();
    const rawSrc = String(src || "");
    const untrustedBasic = !!(opts && opts.untrustedBasic);
    const basePath = (!untrustedBasic && opts && typeof opts.basePath === "string") ? opts.basePath.trim() : "";
    const applyInlineStyle = (t) => (untrustedBasic ? t : t
      .replace(MD_BR_RE, "<br>")
      .replace(MD_MARK_RE, '<mark class="md-mark">$1</mark>'))
      .replace(/\*\*\*([^*\n]+?)\*\*\*/g, "<strong><em>$1</em></strong>")
      .replace(/\*\*([^*\n]+)\*\*/g, "<strong>$1</strong>")
      .replace(/~~(?=\S)([^~\n]*?\S)~~/g, "<del>$1</del>")
      .replace(/(?<!\*)\*(?!\s|\*)([^*\n]+?)(?<!\s)\*(?!\*)/g, "<em>$1</em>")
      .replace(/(?<![A-Za-z0-9_\/])_(?!\s|_)([^_\n]+?)(?<!\s)_(?![A-Za-z0-9_\/])/g, "<em>$1</em>");
    const inline = (s) => {
      const stash = [];
      const keep = (h) => `\u0001${stash.push(h) - 1}\u0001`;
      let scanned = "";
      for (let i = 0; i < s.length; ) {
        const ch = s[i];
        if (ch === "`") {
          let ticks = 1;
          while (s[i + ticks] === "`") ticks++;
          let close = -1;
          for (let j = i + ticks; j < s.length; j++) {
            if (s[j] !== "`") continue;
            let n = 1;
            while (s[j + n] === "`") n++;
            if (n === ticks) { close = j; break; }
            j += n - 1;
          }
          if (close > i + ticks) {
            let c = s.slice(i + ticks, close);
            if (c.length >= 2 && c[0] === " " && c[c.length - 1] === " " && /[^ ]/.test(c)) {
              c = c.slice(1, -1);
            }
            const raw = unesc(c).trim();
            const prevOpenBr = s.lastIndexOf("[", i - 1);
            const prevCloseBr = s.lastIndexOf("]", i - 1);
            const nextCloseBr = s.indexOf("]", close + ticks);
            const insideMdLink = prevOpenBr > prevCloseBr && nextCloseBr >= close + ticks && s[nextCloseBr + 1] === "(";
            if (untrustedBasic || insideMdLink) {
              scanned += keep(`<code>${c}</code>`);
              i = close + ticks;
              continue;
            }
            const fref = parseFileLineRef(raw, basePath);
            if (fref) {
              scanned += keep(renderFileLinePill(fref));
            } else {
              const parsedCodePath = parseInlineCodePath(raw, basePath);
              const cleanP = typeof parsedCodePath === "string" ? parsedCodePath : (parsedCodePath?.path || "");
              const rawRelP = typeof parsedCodePath === "object" && parsedCodePath ? (parsedCodePath.rawPath || "") : "";
              if (cleanP) {
                const rawAttr = rawRelP && rawRelP !== cleanP ? ` data-raw-path="${esc(rawRelP)}"` : "";
                scanned += keep(renderInlineFilePathLink(cleanP, c, true, rawAttr, rawRelP));
              } else if (isPureHttpUrl(raw)) {
                const eu = esc(raw);
                scanned += keep(`<a class="url has-code-link" href="${eu}" target="_blank" rel="noopener noreferrer" title="${eu}"><code class="code-link">${c}</code></a>`);
              } else {
                if (raw && raw !== ROUTER && raw.length >= 2 && raw.length <= 64 && /^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(raw)) {
                  _mdCurWorkerCandidates?.add(raw);
                }
                const wk = resolveInlineWorker(raw);
                if (wk) {
                  scanned += keep(renderInlineWorkerLink(wk, c));
                } else {
                  scanned += keep(`<code>${c}</code>`);
                }
              }
            }
            i = close + ticks;
            continue;
          }
          scanned += s.slice(i, i + ticks);
          i += ticks;
          continue;
        }
        if (ch === "\\" && i + 1 < s.length) {
          const next = s[i + 1];
          if (!untrustedBasic && next === "[" && !(i > 0 && /[A-Za-z0-9_]/.test(s[i - 1]))) {
            const close = findLatexClose(s, i + 2, "]");
            if (close > i + 2 && s[close + 2] !== "(") {
              const raw = unesc(s.slice(i + 2, close));
              if (looksLikeLatexMath(raw)) {
                scanned += keep(renderMath(raw, true, true));
                i = close + 2;
                continue;
              }
            }
          }
          if (!untrustedBasic && next === "(" && !(i > 0 && s[i - 1] === "]")) {
            const close = findLatexClose(s, i + 2, ")");
            if (close > i + 2) {
              const raw = unesc(s.slice(i + 2, close));
              if (looksLikeLatexMath(raw)) {
                scanned += keep(renderMath(raw, false));
                i = close + 2;
                continue;
              }
            }
          }
          const rest = s.slice(i + 1);
          const ent = rest.match(CM_ESC_ENTITY_RE);
          if (ent) {
            scanned += keep(ent[0]);
            i += 1 + ent[0].length;
            continue;
          }
          if (CM_ESC_PUNCT_RE.test(next)) {
            scanned += keep(next);
            i += 2;
            continue;
          }
        }
        if (!untrustedBasic && ch === "$") {
          if (s[i + 1] === "$") {
            const close = findDoubleDollarClose(s, i + 2);
            if (close > i + 2) {
              const raw = unesc(s.slice(i + 2, close));
              if (raw.trim()) {
                scanned += keep(renderMath(raw, true, true));
                i = close + 2;
                continue;
              }
            }
            scanned += "$$";
            i += 2;
            continue;
          }
          if (!(i > 0 && /[A-Za-z0-9_]/.test(s[i - 1])) && i + 1 < s.length && !/\s/.test(s[i + 1])) {
            const close = findDollarClose(s, i + 1);
            if (close > i + 1) {
              const raw = unesc(s.slice(i + 1, close));
              const looksLikeCurrencyProse = !raw.includes("\\") && /^\d[\d,]*(?:\.\d+)?\s+[A-Za-z\u4e00-\u9fff]{2,}/.test(raw);
              if (!looksLikeCurrencyProse) {
                scanned += keep(renderMath(raw, false));
                i = close + 1;
                continue;
              }
            }
          }
        }
        scanned += ch;
        i++;
      }
      if (untrustedBasic) {
        let rSafe = scanned
          .replace(/!\[([^\]\n]*)\]\((?:&lt;(?:(?!&gt;)[^\n])+&gt;|(?:[^()\s]|\([^()\s]*\))+)(?:\s+(?:&quot;(?:(?!&quot;)[^\n])*&quot;|&#39;(?:(?!&#39;)[^\n])*&#39;))?\)/g, (full) => keep(full))
          .replace(/(?<!!)\[([^\]\n]+)\]\((&lt;(?:(?!&gt;)[^\n])+&gt;|(?:[^()\s"]|\([^()\s"]*\))+)(?:[ \t]+(?:&quot;(?:(?!&quot;)[^\n])*&quot;|&#39;(?:(?!&#39;)[^\n])*&#39;))?\)/g, (full, l, rawTargetEsc) => {
            const safeUrl = sanitizeBasicHttpUrl(rawTargetEsc);
            if (!safeUrl) return keep(full);
            const eu = esc(safeUrl);
            return keep(`<a href="${eu}" target="_blank" rel="noopener noreferrer">${applyInlineStyle(l)}</a>`);
          })
          .replace(URL_RE, (m) => {
            const hit = linkifyUrlMatch(m, true);
            return hit ? keep(hit.anchor) + hit.suffix : m;
          });
        rSafe = applyInlineStyle(rSafe);
        while (rSafe.includes("\u0001")) rSafe = rSafe.replace(/\u0001(\d+)\u0001/g, (_, n) => stash[+n]);
        return rSafe;
      }
      let r = scanned
        .replace(MD_KBD_RE, (m, inner) => {
          const t = String(inner || "").trim();
          if (!t || t.includes("\u0001")) return m;
          return keep(`<kbd class="md-kbd">${t}</kbd>`);
        })
        .replace(/!\[([^\]\n]*)\]\((https?:\/\/(?:[^()\s"]|\([^()\s"]*\))+)\)/g, (_, alt, u) => {
          const rawU = unesc(u), eu = esc(rawU);
          const loadCls = decodedThumbs.has(rawU) ? "" : " is-img-loading";
          const dim = thumbDims.get(rawU);
          const dimAttr = dim ? ` width="${dim.w}" height="${dim.h}"` : "";
          return keep(`<button type="button" class="md-img-btn" data-img-url="${eu}" data-img-alt="${alt}" aria-label="${alt || esc(tx("file.viewImg", "查看大图"))}"${thumbSingleArAttr(rawU)}><img class="md-img${loadCls}" src="${eu}" alt="${alt}" loading="lazy" decoding="async" draggable="false"${dimAttr}></button>`);
        })
        .replace(/!\[([^\]\n]*)\]\((&lt;(?:(?!&gt;)[^\n])+&gt;|(?:[^()\s]|\([^()\s]*\))+)(?:\s+(?:&quot;(?:(?!&quot;)[^\n])*&quot;|&#39;(?:(?!&#39;)[^\n])*&#39;))?\)/g, (full, alt, rawTargetEsc) => {
          const parsed = parseLocalLinkTarget(unesc(rawTargetEsc), { allowRelative: !!basePath });
          if (!parsed) return full;
          const resolved = parsed.isAbs ? normalizeLocalPath(parsed.path, "") : normalizeLocalPath(parsed.path, basePath);
          if (!resolved) return full;
          const ep = esc(resolved);
          const rawAttr = !parsed.isAbs ? ` data-raw-path="${esc(parsed.path)}"` : "";
          if (!IMG_EXT.test(resolved)) return keep(alt ? `<a ${fileLinkAttrs(resolved, ep, ep)}${rawAttr}>${alt}</a>` : renderInlineFilePathLink(resolved, ep, false, rawAttr, !parsed.isAbs ? parsed.path : ""));
          mdImgPaths.add(resolved);
          return keep(`<button type="button" class="thumb md-thumb" data-img="${ep}" data-img-alt="${alt}" aria-label="${alt || esc(tx("file.viewImgTip", "查看大图 {name}", { name: resolved.split("/").pop() || tx("lb.image", "图片") }))}"${thumbSingleArAttr(resolved)}><img alt="${alt}" decoding="async" draggable="false"${thumbImgAttrs(resolved, "md-img")}></button>`);
        })
        .replace(MD_STATUS_RE, (m, rawTier, innerEsc, tail) => {
          const rawLabel = unesc(innerEsc).trim();
          if (!rawLabel || rawLabel.length > 48) return m;
          const b = `<span class="md-status is-${rawTier.toLowerCase()}">${esc(rawLabel)}</span>`;
          return keep(tail ? `<span class="md-nw">${b}${tail}</span>` : b);
        })
        .replace(/\[([^\]\n]+)\]\((https?:\/\/(?:[^()\s"]|\([^()\s"]*\))+)\)/g, (_, l, u) => {
          const rawU = unesc(u);
          if (unesc(l).trim() === rawU.trim()) {
            const ent = parseGitEntityUrl(rawU);
            if (ent) return keep(renderGitEntityPill(rawU, ent));
          }
          return keep(`<a href="${u}" target="_blank" rel="noopener noreferrer">${applyInlineStyle(l)}</a>`);
        })
        .replace(/(?<!!)\[([^\]\n]{1,64})\]\(#(e\d+)\)/g, (full, labelEsc, eid) => {
          if (labelEsc.includes("\u0001")) {
            let safe = true;
            const expandedHtml = labelEsc.replace(/\u0001(\d+)\u0001/g, (_, n) => {
              const v = stash[+n] || "";
              if (/^<code>[^<]*<\/code>$/.test(v)) return v;
              safe = false;
              return "";
            });
            if (!safe) return full;
            const labelRaw = unesc(expandedHtml.replace(/<\/?code>/g, "")).trim();
            if (!labelRaw || labelRaw.length > 40) return full;
            const { tip, aria, isPending } = buildCitePillMeta(labelRaw, eid);
            const dot = isPending ? `<span class="cite-pending-dot" aria-hidden="true"></span>` : "";
            return keep(`<a class="cite-pill" href="#${esc(eid)}" data-goto="${esc(eid)}" title="${esc(tip)}" aria-label="${esc(aria)}">${ICON_CITE_ARROW}<span class="cite-lbl">${expandedHtml}</span>${dot}</a>`);
          }
          const labelRaw = unesc(labelEsc).trim();
          if (!labelRaw || labelRaw.length > 40) return full;
          return keep(renderInlineCitePill(labelRaw, eid));
        })
        .replace(/\[([^\]\n]+)\]\((&lt;(?:(?!&gt;)[^\n])+&gt;|(?:[^()\s]|\([^()\s]*\))+)(?:\s+(?:&quot;(?:(?!&quot;)[^\n])*&quot;|&#39;(?:(?!&#39;)[^\n])*&#39;))?\)/g, (full, label, rawTargetEsc) => {
          const parsed = parseLocalLinkTarget(unesc(rawTargetEsc), { allowRelative: !!basePath });
          if (!parsed) return full;
          const resolved = parsed.isAbs ? normalizeLocalPath(parsed.path, "") : normalizeLocalPath(parsed.path, basePath);
          if (!resolved) return full;
          const ep = esc(resolved);
          const rawAttr = !parsed.isAbs ? ` data-raw-path="${esc(parsed.path)}"` : "";
          const lineAttr = parsed.line ? ` data-line="${esc(parsed.line)}"` : "";
          if (parsed.isAbs && !parsed.line && unesc(label).trim() === resolved) {
            return keep(renderInlineFilePathLink(resolved, ep, false, rawAttr + lineAttr));
          }
          return keep(`<a ${fileLinkAttrs(resolved, ep, ep)}${rawAttr}${lineAttr}>${applyInlineStyle(label)}</a>`);
        })
        .replace(MD_BR_RE, () => keep("<br>"))
        .replace(URL_RE, (m) => {
          const hit = linkifyUrlMatch(m);
          return hit ? keep(hit.anchor) + hit.suffix : m;
        })
        .replace(FILE_LINE_RE, (m) => {
          const fref = parseFileLineRef(unesc(m), basePath);
          return fref ? keep(renderFileLinePill(fref)) : m;
        })
        .replace(FILE_RE, (full, pre, p) => {
          const rawP = unesc(p);
          if (isNonLinkLocalPath(rawP)) return full;
          return `${pre}${keep(renderInlineFilePathLink(rawP, p, false))}`;
        });
      if (basePath) {
        r = r.replace(REL_FILE_RE, (full, pre, rawP) => {
          const parsed = parseLocalLinkTarget(unesc(rawP), { allowRelative: true });
          if (!parsed || parsed.isAbs) return full;
          const resolved = normalizeLocalPath(parsed.path, basePath);
          if (!resolved) return full;
          const ep = esc(resolved);
          const lineAttr = parsed.line ? ` data-line="${esc(parsed.line)}"` : "";
          return `${pre}${keep(`<a ${fileLinkAttrs(resolved, ep, ep)} data-raw-path="${esc(parsed.path)}"${lineAttr}>${rawP}</a>`)}`;
        });
      }
      const bareWorkerRe = getBareInlineWorkerRe();
      if (bareWorkerRe) {
        bareWorkerRe.lastIndex = 0;
        r = r.replace(bareWorkerRe, (full, pre, raw, offset, str) => {
          const nextCh = str[offset + full.length] || "";
          if (pre === "&" && nextCh === ";") return full;
          if ((pre === "\u0001" || pre === "\u0000") && nextCh === pre && /^\d+$/.test(raw)) return full;
          const wk = resolveInlineWorker(raw);
          if (!wk) return full;
          _mdCurWorkerCandidates?.add(wk.name);
          return `${pre}${keep(renderInlineWorkerLink(wk, raw))}`;
        });
      }
      r = applyInlineStyle(r);
      while (r.includes("\u0001")) r = r.replace(/\u0001(\d+)\u0001/g, (_, n) => stash[+n]);
      return r;
    };
    let text = extractFencedBlocks(rawSrc.replace(/\r\n?/g, "\n").replace(/[\u0000\u0001]/g, ""), blocks, inline, opts);
    if (!untrustedBasic) text = extractMathBlocks(text, blocks);
    text = esc(text);
    const cells = (row) => row.trim().replace(/^\|/, "").replace(/\|$/, "").split(/(?<!\\)\|/).map((c) => c.trim().replace(/\\\|/g, "|"));
    const isSep = (row) => /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/.test(row) && row.includes("-");
    const renderQuoteBlock = (qLines, depth = 0) => {
      const first = (qLines[0] || "").trim();
      const cm = !untrustedBasic ? first.match(/^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\](?:\s+(.*))?$/i) : null;
      const groupParas = (arr) => {
        const ps = [];
        let cur = [];
        for (const ql of arr) {
          if (!ql.trim()) { if (cur.length) { ps.push(cur); cur = []; } }
          else cur.push(ql);
        }
        if (cur.length) ps.push(cur);
        return ps.map((p) => `<p>${p.map(inline).join("<br>")}</p>`).join("");
      };
      if (cm) {
        const kind = cm[1].toUpperCase();
        const meta = CALLOUT_META[kind] || CALLOUT_META.NOTE;
        const extra = (cm[2] || "").trim();
        const headHtml = extra ? `${meta.label} · ${inline(extra)}` : meta.label;
        const bodyLines = qLines.slice(1);
        const bodyHtml = bodyLines.length
          ? (depth < 3 ? parseBlockLines(bodyLines, depth + 1) : groupParas(bodyLines))
          : "";
        return `<div class="md-callout ${meta.cls}" data-callout="${kind.toLowerCase()}" role="note"><div class="md-callout-head">${meta.icon}<span>${headHtml}</span></div>${bodyHtml ? `<div class="md-callout-body">${bodyHtml}</div>` : ""}</div>`;
      }
      const inner = depth < 3 ? parseBlockLines(qLines, depth + 1) : groupParas(qLines);
      return `<blockquote>${inner}</blockquote>`;
    };
    const parseBlockLines = (lines, depth = 0, trailingImgs = null) => {
      const out = [];
      const MAX_LIST_DEPTH = 4;
      let list = null, para = [], galleryBuf = [];
      const formatInlineRun = (arr) => arr.map((ln, idx) => {
        if (idx < arr.length - 1) {
          let s = ln.replace(/[ \t]+$/, "");
          let bs = 0;
          while (bs < s.length && s[s.length - 1 - bs] === "\\") bs++;
          if (bs % 2 === 1) s = s.slice(0, -1);
          return inline(s);
        }
        return inline(ln);
      }).join("<br>");
      const measureLineIndent = (ln) => measureMdIndent((ln.match(/^[ \t]*/) || [""])[0]);
      const matchTaskItem = (ln) => ln.match(/^([ \t]*)[-*+•]\s+\[([ xX])\]\s+(.*)$/);
      const matchListItem = (ln) => {
        const um = ln.match(untrustedBasic ? /^([ \t]*)([-*+•])([ \t]+)(.*)$/ : /^([ \t]*)([-*•])([ \t]+)(.*)$/);
        if (um) {
          const indent = measureMdIndent(um[1]);
          const ci = listItemContentIndent(ln);
          return { tag: "ul", indent, contentIndent: ci > indent ? ci : indent + 2, start: 1, text: um[4] };
        }
        const om = ln.match(/^([ \t]*)(\d+)[.)]([ \t]+)(.*)$/);
        if (om) {
          const indent = measureMdIndent(om[1]);
          const ci = listItemContentIndent(ln);
          return { tag: "ol", indent, contentIndent: ci > indent ? ci : indent + 3, start: parseInt(om[2], 10) || 1, text: om[4] };
        }
        return null;
      };
      const matchPlaceholder = (ln) => ln.match(/^([ \t]*)(\u0000\d+\u0000)[ \t]*$/);
      const nextNonBlankIndex = (fromIdx) => {
        for (let k = fromIdx; k < lines.length; k++) {
          if (lines[k].trim()) return k;
        }
        return -1;
      };
      const renderTaskList = (items) =>
        `<ul class="md-task-list">${items.map((it) => `<li class="md-task-item${it.done ? " is-done" : ""}"${it.depth ? ` data-depth="${it.depth}"` : ""}><span class="md-task-box" role="img" aria-label="${esc(it.done ? tx("md.taskDone", "已完成") : tx("md.taskTodo", "未完成"))}">${it.done ? ICON_TASK_BOX_DONE : ICON_TASK_BOX_TODO}</span><span class="md-task-text">${inline(it.text)}</span></li>`).join("")}</ul>`;
      const renderListFrame = (frame) => {
        const startAttr = frame.tag === "ol" && frame.start > 1
          ? ` start="${frame.start}" style="--ol-start:${frame.start - 1}"`
          : "";
        const body = frame.items.map((it) => {
          const blocksArr = it.blocks || [];
          const hasParaAfterLead = blocksArr.length > 1 && blocksArr[0].type === "inline" && blocksArr[1].type === "para";
          let inner = "";
          for (let bi = 0; bi < blocksArr.length; bi++) {
            const b = blocksArr[bi];
            if (b.type === "inline") {
              const html = formatInlineRun(b.lines);
              inner += hasParaAfterLead ? `<p>${html}</p>` : html;
            } else if (b.type === "para") {
              inner += `<p>${formatInlineRun(b.lines)}</p>`;
            } else if (b.type === "list") {
              inner += renderListFrame(b.frame);
            } else if (b.type === "task") {
              inner += renderTaskList(b.items);
            } else if (b.type === "raw" || b.type === "html") {
              inner += b.html;
            }
          }
          return `<li>${inner}</li>`;
        }).join("");
        return `<${frame.tag}${startAttr}>${body}</${frame.tag}>`;
      };
      const makeListItem = (text, contentIndent) => ({
        contentIndent,
        blocks: text.trim() ? [{ type: "inline", lines: [text] }] : [],
      });
      const makeListFrame = (tag, indent, start, firstText, contentIndent) => ({
        tag,
        indent,
        start,
        hasAttachedZeroBlock: false,
        items: [makeListItem(firstText, contentIndent)],
      });
      const frameContThreshold = (frame) => {
        const active = frame.items[frame.items.length - 1];
        const ci = active ? active.contentIndent : frame.indent + 2;
        return Math.min(ci, frame.indent + 2);
      };
      const canLazyContinueItem = (it) => {
        if (!it || !it.blocks.length) return false;
        const last = it.blocks[it.blocks.length - 1];
        return last.type === "inline" || last.type === "para";
      };
      const findContOwner = (lineIndent, allowLazyOnTop) => {
        if (!list || list.kind !== "tree" || lineIndent < 2) return -1;
        const topIdx = list.stack.length - 1;
        const top = list.stack[topIdx];
        const topItem = top.items[top.items.length - 1];
        if (lineIndent >= frameContThreshold(top)) return topIdx;
        if (allowLazyOnTop && !list.pendingBlank && lineIndent > top.indent && canLazyContinueItem(topItem)) {
          return topIdx;
        }
        for (let idx = topIdx - 1; idx >= 0; idx--) {
          const f = list.stack[idx];
          if (lineIndent >= frameContThreshold(f)) return idx;
        }
        return -1;
      };
      const attachListBlock = (ownerIdx, block) => {
        while (list.stack.length - 1 > ownerIdx) list.stack.pop();
        const ownerFrame = list.stack[ownerIdx];
        ownerFrame.items[ownerFrame.items.length - 1].blocks.push(block);
        list.pendingBlank = false;
      };
      const flushPara = () => { if (para.length) { out.push(`<p>${formatInlineRun(para)}</p>`); para = []; } };
      const flushGallery = () => {
        if (galleryBuf.length) {
          out.push(renderMdGallery(galleryBuf));
          galleryBuf = [];
        }
      };
      const flushList = () => {
        if (!list) return;
        if (list.kind === "task") {
          out.push(renderTaskList(list.items));
        } else {
          out.push(renderListFrame(list.root));
        }
        list = null;
      };
      for (let li = 0; li < lines.length; li++) {
        const line = lines[li];
        let m;
        if (!untrustedBasic && depth < 2 && (m = line.match(DETAILS_INLINE_RE))) {
          const detIndent = measureLineIndent(line);
          const detOwner = (!para.length && detIndent >= 2) ? findContOwner(detIndent, false) : -1;
          flushPara(); flushGallery();
          if (detOwner < 0) flushList();
          const isOpen = !!m[1];
          const rawSum = (m[2] || "").trim().replace(/^#{1,6}\s+/, "");
          const sumHtml = rawSum ? inline(rawSum) : esc(tx("common.expandDetails", "展开详情"));
          const innerBody = (m[3] || "").trim();
          const bodyHtml = innerBody ? parseBlockLines([innerBody], depth + 1) : "";
          const detHtml = `<details class="md-fold"${isOpen ? " open" : ""}><summary>${sumHtml}</summary><div class="md-fold-body">${bodyHtml}</div></details>`;
          if (detOwner >= 0) attachListBlock(detOwner, { type: "html", html: detHtml });
          else out.push(detHtml);
          continue;
        }
        if (!untrustedBasic && depth < 2 && (m = line.match(DETAILS_OPEN_RE)) && !(m[3] || "").includes("&lt;/details&gt;")) {
          const isOpen = !!m[1];
          const inlineSum = m[2];
          const inlineLead = (m[3] || "").trim();
          let nest = 1, closeIdx = -1;
          for (let j = li + 1; j < lines.length; j++) {
            if (DETAILS_INLINE_RE.test(lines[j])) continue;
            if (DETAILS_OPEN_RE.test(lines[j])) nest++;
            else if (DETAILS_CLOSE_RE.test(lines[j])) {
              nest--;
              if (nest === 0) { closeIdx = j; break; }
            }
          }
          if (closeIdx > li) {
            const detIndent = measureLineIndent(line);
            const detOwner = (!para.length && detIndent >= 2) ? findContOwner(detIndent, false) : -1;
            flushPara(); flushGallery();
            if (detOwner < 0) flushList();
            const rawInner = lines.slice(li + 1, closeIdx);
            const innerLines = detOwner >= 0 ? rawInner.map((il) => stripMdIndent(il, detIndent)) : rawInner;
            let sumHtml = esc(tx("common.expandDetails", "展开详情"));
            let bodyLines = innerLines;
            if (inlineSum !== undefined) {
              const rawSum = inlineSum.trim().replace(/^#{1,6}\s+/, "");
              if (rawSum) sumHtml = inline(rawSum);
              if (inlineLead) bodyLines = [inlineLead, ...innerLines];
            } else {
              let bodyStart = 0;
              while (bodyStart < innerLines.length && !innerLines[bodyStart].trim()) bodyStart++;
              if (bodyStart < innerLines.length) {
                const sm = innerLines[bodyStart].match(SUMMARY_LINE_RE);
                if (sm) {
                  const rawSum = (sm[1] || "").trim().replace(/^#{1,6}\s+/, "");
                  if (rawSum) sumHtml = inline(rawSum);
                  bodyStart++;
                }
              }
              bodyLines = innerLines.slice(bodyStart);
            }
            const bodyHtml = parseBlockLines(bodyLines, depth + 1);
            const detHtml = `<details class="md-fold"${isOpen ? " open" : ""}><summary>${sumHtml}</summary><div class="md-fold-body">${bodyHtml}</div></details>`;
            if (detOwner >= 0) attachListBlock(detOwner, { type: "html", html: detHtml });
            else out.push(detHtml);
            li = closeIdx;
            continue;
          }
        }
        const imgLineIndent = measureLineIndent(line);
        const imgItems = (!untrustedBasic && !(list && list.kind === "tree" && !para.length && imgLineIndent >= 2 && findContOwner(imgLineIndent, false) >= 0))
          ? parseImageOnlyLine(line, basePath)
          : null;
        if (imgItems) {
          flushPara(); flushList();
          for (const it of imgItems) {
            if (it.path) mdImgPaths.add(it.path);
            galleryBuf.push(it);
          }
          continue;
        }
        if (galleryBuf.length) {
          if (!line.trim()) {
            let nextIdx = li + 1;
            while (nextIdx < lines.length && !lines[nextIdx].trim()) nextIdx++;
            if (nextIdx < lines.length && parseImageOnlyLine(lines[nextIdx], basePath)) continue;
            if (nextIdx >= lines.length && trailingImgs?.length) continue;
          }
          flushGallery();
        }
        if (line.includes("|") && li + 1 < lines.length && isSep(lines[li + 1]) && lines[li + 1].includes("|")) {
          const tblIndent = measureLineIndent(line);
          const tblOwner = (!para.length && tblIndent >= 2) ? findContOwner(tblIndent, false) : -1;
          flushPara();
          if (tblOwner < 0) flushList();
          const head = cells(line);
          const align = cells(lines[li + 1]).map((c) => c.endsWith(":") ? (c.startsWith(":") ? "center" : "right") : "");
          const bodyRows = [];
          li += 2;
          while (li < lines.length && lines[li].includes("|") && lines[li].trim()) {
            bodyRows.push(cells(lines[li]));
            li++;
          }
          li--;
          const colNumeric = head.map((_, k) => {
            if (k === 0 || !bodyRows.length) return false;
            let any = false;
            for (const r of bodyRows) {
              const v = (r[k] || "").trim();
              if (!v) continue;
              any = true;
              if (!isNumericTableCell(v)) return false;
            }
            return any;
          });
          const headPlain = head.map((c) => stripInlineStatusBadges(unesc(c).replace(/`([^`\n]+)`/g, "$1"))
            .replace(MD_MARK_RE, "$1")
            .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
            .replace(/<br[ \t]*(?:\/[ \t]*)?>/gi, " ")
            .replace(/[*_~]+/g, "")
            .replace(/\s+/g, " ")
            .trim());
          const headHtml = head.map((c, k) => {
            const isNum = colNumeric[k];
            const al = align[k] || (isNum ? "right" : "");
            return `<th scope="col"${isNum ? ' class="is-num"' : ""}${al ? ` style="text-align:${al}"` : ""}>${inline(c)}</th>`;
          }).join("");
          let tableHasPrimaryStatus = false;
          const renderedRows = bodyRows.map((r) => {
            let primaryStatusCol = -1;
            const cellsData = head.map((_, k) => {
              const val = r[k] || "";
              const isNum = k > 0 && (colNumeric[k] || isNumericTableCell(val));
              const al = align[k] || (colNumeric[k] ? "right" : "");
              const tag = k === 0 ? "th" : "td";
              const cellHtml = inline(val);
              const hasCode = tag === "td" && cellHtml.includes("<code");
              const isStatus = !untrustedBasic && tag === "td" && PURE_STATUS_HTML_RE.test(cellHtml.trim());
              if (isStatus && primaryStatusCol < 0) primaryStatusCol = k;
              return { val, isNum, al, tag, cellHtml, hasCode, isStatus };
            });
            if (primaryStatusCol >= 0) tableHasPrimaryStatus = true;
            return { cellsData, primaryStatusCol };
          });
          const rowCount = bodyRows.length, colCount = head.length;
          const canStackStatus = tableHasPrimaryStatus && colCount >= 2 && colCount <= 5;
          const bodyHtml = renderedRows.map(({ cellsData, primaryStatusCol }) => {
            const trCls = canStackStatus && primaryStatusCol < 0 ? ' class="no-primary-status"' : "";
            const tds = cellsData.map((cell, k) => {
              const scopeAttr = cell.tag === "th" ? ' scope="row"' : "";
              const cls = [];
              if (cell.isNum) cls.push("is-num");
              if (cell.hasCode) cls.push("has-code");
              if (cell.isStatus) cls.push("is-status");
              if (canStackStatus && k === primaryStatusCol) cls.push("is-status-primary");
              const cellCls = cls.length ? ` class="${cls.join(" ")}"` : "";
              const lblAttr = canStackStatus && cell.tag === "td" && k !== primaryStatusCol && cell.val.trim() && headPlain[k]
                ? ` data-label="${esc(headPlain[k])}"`
                : "";
              return `<${cell.tag}${scopeAttr}${cellCls}${lblAttr}${cell.al ? ` style="text-align:${cell.al}"` : ""}>${cell.cellHtml}</${cell.tag}>`;
            }).join("");
            return `<tr${trCls}>${tds}</tr>`;
          }).join("");
          const lastNumCls = colNumeric[colCount - 1] ? " is-last-num" : "";
          const stackCls = canStackStatus ? " has-status-stack" : "";
          const tblCoreHtml = `<div class="md-table" tabindex="0" role="region" aria-label="${esc(tx("md.tableAria", "数据表格（{rows} 行 × {cols} 列）", { rows: rowCount, cols: colCount }))}"><table><thead><tr>${headHtml}</tr></thead><tbody>${bodyHtml}</tbody></table></div>`;
          const tblHtml = untrustedBasic
            ? tblCoreHtml
            : `<div class="md-table-card${lastNumCls}${stackCls}" data-table-card data-cols="${colCount}"><div class="md-float-acts md-table-acts"><button type="button" class="mini-btn" data-copy-table="tsv" aria-label="${esc(tx("md.copyTableTsvAria", "复制表格（TSV）"))}">${ICON_MD_COPY}<span class="md-copy-lbl">${esc(tx("md.copyTableBtn", "复制表格"))}</span></button><button type="button" class="mini-btn" data-copy-table="md" aria-label="${esc(tx("md.copyTableMdAria", "复制 Markdown 表格"))}"><span class="md-copy-lbl">MD</span></button></div><div class="md-table-vp" data-table-vp>${tblCoreHtml}</div></div>`;
          if (tblOwner >= 0) attachListBlock(tblOwner, { type: "html", html: tblHtml });
          else out.push(tblHtml);
          continue;
        }
        if ((m = matchPlaceholder(line))) {
          flushPara();
          const blockIndent = measureMdIndent(m[1]);
          const token = m[2];
          if (list && list.kind === "tree") {
            const hadBlankBefore = li > 0 && !lines[li - 1].trim();
            if (blockIndent >= 2) {
              while (list.stack.length > 1 && blockIndent < list.stack[list.stack.length - 1].indent) {
                list.stack.pop();
              }
              const top = list.stack[list.stack.length - 1];
              top.items[top.items.length - 1].blocks.push({ type: "raw", html: token });
              list.pendingBlank = false;
              continue;
            }
            if (list.stack.length > 1) {
              const nextIdx = nextNonBlankIndex(li + 1);
              const nextItem = nextIdx >= 0 ? matchListItem(lines[nextIdx]) : null;
              const nextContinuesNested = !!(nextItem && nextItem.indent >= list.stack[0].indent + 2);
              const top = list.stack[list.stack.length - 1];
              if (!hadBlankBefore || nextContinuesNested || top.hasAttachedZeroBlock) {
                top.items[top.items.length - 1].blocks.push({ type: "raw", html: token });
                top.hasAttachedZeroBlock = true;
                list.pendingBlank = false;
                continue;
              }
            }
          }
          flushList();
          out.push(token);
          continue;
        }
        if (/^\s{0,3}([-*_])(\s*\1){2,}\s*$/.test(line)) { flushPara(); flushList(); out.push("<hr>"); continue; }
        if ((m = line.match(untrustedBasic ? /^(#{1,6})\s+(.*)$/ : /^(#{1,4})\s+(.*)$/))) { flushPara(); flushList(); const h = Math.min(m[1].length + 1, untrustedBasic ? 6 : 4); out.push(`<h${h}>${inline(m[2])}</h${h}>`); continue; }
        if (!untrustedBasic && (m = matchTaskItem(line))) {
          flushPara();
          const indent = measureMdIndent(m[1]);
          const done = m[2] !== " ";
          const itemText = m[3];
          if (list && list.kind === "tree") {
            while (list.stack.length > 1 && indent < list.stack[list.stack.length - 2].indent + 2) {
              list.stack.pop();
            }
            const top = list.stack[list.stack.length - 1];
            if (indent >= top.indent + 2 && top.items.length > 0) {
              const parentItem = top.items[top.items.length - 1];
              const lastBlock = parentItem.blocks[parentItem.blocks.length - 1];
              if (lastBlock && lastBlock.type === "task") {
                const relIndent = Math.max(0, indent - lastBlock.baseIndent);
                if (!lastBlock.indentUnit && relIndent > 0) lastBlock.indentUnit = relIndent >= 4 ? 4 : 2;
                const relDepth = Math.min(2, Math.floor(relIndent / (lastBlock.indentUnit || 2)));
                lastBlock.items.push({ done, text: itemText, depth: relDepth });
              } else {
                parentItem.blocks.push({ type: "task", baseIndent: indent, indentUnit: 0, items: [{ done, text: itemText, depth: 0 }] });
              }
              list.pendingBlank = false;
              continue;
            }
          }
          if (!list || list.kind !== "task") { flushList(); list = { kind: "task", tag: "ul", items: [], start: 1, indentUnit: 0 }; }
          const indentLen = (m[1] || "").replace(/\t/g, "    ").length;
          if (!list.indentUnit && indentLen > 0) list.indentUnit = indentLen >= 4 ? 4 : 2;
          list.items.push({ done, text: itemText, depth: Math.min(2, Math.floor(indentLen / (list.indentUnit || 2))) });
          continue;
        }
        const listItem = matchListItem(line);
        if (listItem) {
          flushPara();
          if (!list || list.kind !== "tree") {
            flushList();
            const root = makeListFrame(listItem.tag, listItem.indent, listItem.start, listItem.text, listItem.contentIndent);
            list = { kind: "tree", root, stack: [root], pendingBlank: false };
            continue;
          }
          list.pendingBlank = false;
          let top = list.stack[list.stack.length - 1];
          if (listItem.indent >= top.indent + 2 && top.items.length > 0 && list.stack.length - 1 < MAX_LIST_DEPTH) {
            const child = makeListFrame(listItem.tag, listItem.indent, listItem.start, listItem.text, listItem.contentIndent);
            top.items[top.items.length - 1].blocks.push({ type: "list", frame: child });
            list.stack.push(child);
            continue;
          }
          while (list.stack.length > 1 && listItem.indent < list.stack[list.stack.length - 2].indent + 2) {
            list.stack.pop();
          }
          top = list.stack[list.stack.length - 1];
          if (top.tag === listItem.tag) {
            top.items.push(makeListItem(listItem.text, listItem.contentIndent));
          } else if (list.stack.length === 1) {
            flushList();
            const root = makeListFrame(listItem.tag, listItem.indent, listItem.start, listItem.text, listItem.contentIndent);
            list = { kind: "tree", root, stack: [root], pendingBlank: false };
          } else {
            list.stack.pop();
            const parent = list.stack[list.stack.length - 1];
            const sibling = makeListFrame(listItem.tag, listItem.indent, listItem.start, listItem.text, listItem.contentIndent);
            parent.items[parent.items.length - 1].blocks.push({ type: "list", frame: sibling });
            list.stack.push(sibling);
          }
          continue;
        }
        const qTrim = line.trimStart();
        if (list && list.kind === "tree" && !para.length && qTrim.startsWith("&gt;")) {
          const qIndent = measureLineIndent(line);
          const qOwner = findContOwner(qIndent, false);
          if (qOwner >= 0) {
            const ownerFrame = list.stack[qOwner];
            const ownerItem = ownerFrame.items[ownerFrame.items.length - 1];
            if (qIndent <= ownerItem.contentIndent + 3) {
              const qm = qTrim.match(/^&gt;[ \t]?(.*)$/);
              if (qm) {
                const qMinIndent = frameContThreshold(ownerFrame);
                const qMaxIndent = ownerItem.contentIndent + 3;
                const qLines = [qm[1]];
                while (li + 1 < lines.length) {
                  const nextLine = lines[li + 1];
                  const nextTrim = nextLine.trimStart();
                  if (!nextTrim.startsWith("&gt;")) break;
                  const nextInd = measureLineIndent(nextLine);
                  if (nextInd < qMinIndent || nextInd > qMaxIndent) break;
                  const nqm = nextTrim.match(/^&gt;[ \t]?(.*)$/);
                  if (!nqm) break;
                  qLines.push(nqm[1]);
                  li++;
                }
                attachListBlock(qOwner, { type: "html", html: renderQuoteBlock(qLines, depth) });
                continue;
              }
            }
          }
        }
        if ((m = line.match(/^ {0,3}&gt;\s?(.*)$/))) {
          flushPara(); flushList();
          const qLines = [m[1]];
          while (li + 1 < lines.length && (m = lines[li + 1].match(/^ {0,3}&gt;\s?(.*)$/))) {
            qLines.push(m[1]);
            li++;
          }
          out.push(renderQuoteBlock(qLines, depth));
          continue;
        }
        if (!line.trim()) {
          flushPara();
          if (list && list.kind === "tree") {
            const nextIdx = nextNonBlankIndex(li + 1);
            if (nextIdx >= 0) {
              const nextLn = lines[nextIdx];
              const nextItem = matchListItem(nextLn);
              if (nextItem && (nextItem.indent >= list.stack[0].indent + 2 || (nextItem.indent === list.root.indent && nextItem.tag === list.root.tag))) {
                list.pendingBlank = true;
                continue;
              }
              const nextTask = !untrustedBasic ? matchTaskItem(nextLn) : null;
              if (nextTask && measureMdIndent(nextTask[1]) >= list.stack[0].indent + 2) {
                list.pendingBlank = true;
                continue;
              }
              const nextPh = matchPlaceholder(nextLn);
              if (nextPh) {
                const phIndent = measureMdIndent(nextPh[1]);
                if (phIndent >= 2) {
                  list.pendingBlank = true;
                  continue;
                }
                if (list.stack.length > 1) {
                  const afterPhIdx = nextNonBlankIndex(nextIdx + 1);
                  const afterPhItem = afterPhIdx >= 0 ? matchListItem(lines[afterPhIdx]) : null;
                  const top = list.stack[list.stack.length - 1];
                  if ((afterPhItem && afterPhItem.indent >= list.stack[0].indent + 2) || top.hasAttachedZeroBlock) {
                    list.pendingBlank = true;
                    continue;
                  }
                }
              }
              const nextIndent = measureLineIndent(nextLn);
              if (nextIndent >= 2 && !/^\s{0,3}([-*_])(\s*\1){2,}\s*$/.test(nextLn) && findContOwner(nextIndent, false) >= 0) {
                list.pendingBlank = true;
                continue;
              }
            }
          }
          flushList();
          continue;
        }
        if (list && list.kind === "tree" && !para.length) {
          const lineIndent = measureLineIndent(line);
          const ownerIdx = findContOwner(lineIndent, true);
          if (ownerIdx >= 0) {
            while (list.stack.length - 1 > ownerIdx) list.stack.pop();
            const ownerItem = list.stack[ownerIdx].items[list.stack[ownerIdx].items.length - 1];
            const contText = line.trim();
            const lastBlock = ownerItem.blocks[ownerItem.blocks.length - 1];
            if (!list.pendingBlank && lastBlock && (lastBlock.type === "inline" || lastBlock.type === "para")) {
              lastBlock.lines.push(contText);
            } else if (!ownerItem.blocks.length && !list.pendingBlank) {
              ownerItem.blocks.push({ type: "inline", lines: [contText] });
            } else {
              ownerItem.blocks.push({ type: "para", lines: [contText] });
            }
            list.pendingBlank = false;
            continue;
          }
        }
        flushList();
        para.push(line);
      }
      flushPara(); flushList();
      if (trailingImgs?.length) {
        for (const it of trailingImgs) {
          if (it.path && mdImgPaths.has(it.path)) continue;
          galleryBuf.push(it);
        }
      }
      flushGallery();
      return out.join("");
    };
    const excludeImgSet = opts?.excludePathImages;
    const trailingImgs = (!untrustedBasic && opts?.includePathImages)
      ? extractImagePaths(rawSrc)
          .filter((p) => !(excludeImgSet && excludeImgSet.has(p.toLowerCase())))
          .map((p) => ({ path: p, alt: "" }))
      : null;
    const rendered = parseBlockLines(text.split("\n"), 0, trailingImgs);
    return rendered.replace(/\u0000(\d+)\u0000/g, (_, n) => blocks[+n]);
  }

