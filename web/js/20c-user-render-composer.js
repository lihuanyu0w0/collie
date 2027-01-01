  function formatWithFiles(files, text) {
    if (!files?.length) return text;
    return (text.trim() ? text.trim() + "\n\n" : "") + "附件：\n" + files.map((f) => f.path).join("\n");
  }
  async function withFiles(files, text) {
    if (!files?.length) return text;
    await Promise.all(files.map((f) => f.done));
    if (files.some((f) => f.err)) throw new Error(fileErrHint(files));
    const ready = files.filter((f) => f.path);
    if (ready.length !== files.length) throw new Error(tx("up.failed", "上传失败，请稍后重试"));
    return formatWithFiles(ready, text);
  }
  // Images a Collie message points at (a screenshot a worker took) show
  // under it, so you need not open each one.
  const IMG_PATH = /(?:^|[\s(（`"'：:，、,;；>])((?:~|\/)[^\s`"'()（）<>，、,;；]*\.(?:png|jpe?g|gif|webp|svg))(?=$|[\s)）`"'，。、,;；!?！？])/gim;
  function isLocalDiskPathToken(p) {
    const s = String(p || "").trim();
    if (!s) return false;
    if (s.charAt(0) === "~") return true;
    if (s.charAt(0) === "/") return !s.startsWith("//") && s.slice(1).includes("/");
    return false;
  }
  function extractImagePaths(t) {
    const clean = stripFencedBlocks(String(t || ""), " ")
      .replace(/!\[[^\]\n]*\]\([^)\n]+\)/g, " ")
      .replace(/https?:\/\/[^\s<>()]+/gi, " ");
    return [...new Set([...clean.matchAll(IMG_PATH)].map((m) => m[1]))]
      .filter(isLocalDiskPathToken)
      .slice(0, 24);
  }
  function imagesIn(t) {
    const ps = extractImagePaths(t);
    return ps.length ? renderMdGallery(ps.map((p) => ({ path: p, alt: "" }))) : "";
  }
  function explicitImagePathSet(files) {
    if (!Array.isArray(files) || !files.length) return null;
    let set = null;
    for (const raw of files) {
      const p = String(raw || "").trim();
      if (!p || /^https?:\/\//i.test(p) || /\/\.collie\/router\/(?:memory|dreams)\//i.test(p)) continue;
      const name = p.split("/").pop() || p;
      if (!IMG_EXT.test(name)) continue;
      if (!set) set = new Set();
      set.add(p.toLowerCase());
    }
    return set;
  }
  function renderCollieBody(t, files = null, peerNote = false, compareOpt = null) {
    if (peerNote) {
      const clean = String(t ?? "").replace(
        /^(\*\*[^\n]+\*\*\s*发来(?:协查|协助|交接|知会|回信|回执))（#[^）\n]+）\s*·\s*(\*仅留便签)/,
        "$1 · $2"
      );
      return md(clean);
    }
    const excludePathImages = explicitImagePathSet(files);
    const mdOpts = excludePathImages ? { includePathImages: true, excludePathImages } : { includePathImages: true };
    if (compareOpt) {
      mdOpts.compareOpt = compareOpt;
      mdOpts.noCache = true;
    }
    return md(t, mdOpts);
  }
  // Markdown as one plain line, for quotes: no marks, list dashes or breaks.
  function plainLine(t) {
    return stripInlineStatusBadges((t || "").split("\n").map((l) => l.replace(/^\s*(?:[-*+]|\d+\.|#+|>)\s+/, "").replace(/^\[!(?:NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*/i, "").replace(/<\/?(?:details(?:\s+open(?:\s*=\s*(?:"(?:open)?"|'(?:open)?'|open))?)?|summary)>/gi, " ").replace(/(?<!\\)<br[ \t]*(?:\/[ \t]*)?>/gi, " ").replace(/^\[[ xX~*!]\]\s+/, "").trim()).filter(Boolean).join(" "))
      .replace(/\\([!"#$%&'()*+,\-.\/:;<=>?@\[\\\]^_`{|}~])/g, "$1")
      .replace(/<kbd>([^<\n]{1,64})<\/kbd>/gi, "$1")
      .replace(MD_MARK_RE, "$1")
      .replace(/\*\*|__|~~|`/g, "").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
      .replace(/[ \t]{2,}/g, " ")
      .trim();
  }
  // A user message's attachments: images as thumbnails, other files by name
  // (not server paths).
  function linkUserFiles(escaped) {
    const stash = [];
    const keep = (h) => `\u0001${stash.push(h) - 1}\u0001`;
    let out = replaceUserMarkdownLinks(String(escaped || "").replace(/[\u0000\u0001]/g, ""), keep)
      .replace(URL_RE, (m) => {
        const hit = linkifyUrlMatch(m);
        return hit ? keep(hit.anchor) + hit.suffix : m;
      })
      .replace(FILE_LINE_RE, (m) => {
        const fref = parseFileLineRef(unesc(m));
        return fref ? keep(renderFileLinePill(fref)) : m;
      })
      .replace(FILE_RE, (full, pre, p) => {
        const rawP = unesc(p);
        if (isNonLinkLocalPath(rawP)) return full;
        return `${pre}${keep(renderInlineFilePathLink(rawP, p, false))}`;
      });
    while (out.includes("\u0001")) out = out.replace(/\u0001(\d+)\u0001/g, (_, n) => stash[+n]);
    return out;
  }
  function splitUserAttachmentBlock(raw) {
    let t = String(raw || "");
    let suffix = "";
    const pickCut = t.indexOf("\n\n[The human picked");
    if (pickCut >= 0) {
      suffix = t.slice(pickCut);
      t = t.slice(0, pickCut);
    }
    const looksLikePath = (line) => /^(?:\/|~\/|\.\.?\/|[A-Za-z]:\\)/.test(line);
    let body = t;
    let paths = [];
    const mlIdx = t.lastIndexOf("附件：\n");
    const mlAltIdx = t.lastIndexOf("附件:\n");
    const blockIdx = Math.max(mlIdx, mlAltIdx);
    if (blockIdx >= 0 && (blockIdx === 0 || t[blockIdx - 1] === "\n")) {
      const after = t.slice(blockIdx + 4);
      const cand = after.split("\n").map((p) => p.trim()).filter(Boolean);
      if (cand.length > 0 && cand.every((line) => !line.startsWith("[The human picked"))) {
        body = t.slice(0, blockIdx).trimEnd();
        paths = cand;
      }
    } else {
      const m = t.match(/(?:^|\n)附件[：:][ \t]*((?:\/|~\/)[^\n]*(?:\n(?:\/|~\/)[^\n]*)*)\s*$/);
      if (m && m[1]) {
        const cand = m[1].split("\n").map((p) => p.trim()).filter((line) => line && looksLikePath(line));
        if (cand.length > 0) {
          body = t.slice(0, m.index).trimEnd();
          paths = cand;
        }
      }
    }
    return { body, paths, suffix };
  }
  function parseUserParts(raw) {
    const split = splitUserAttachmentBlock(raw);
    let bodyRaw = split.body;
    const imgs = [];
    const videos = [];
    const files = [];
    const seen = new Set();
    const pushUnique = (rawPath) => {
      const p = String(rawPath || "").trim();
      if (!p) return;
      const k = p.toLowerCase();
      if (seen.has(k)) return;
      seen.add(k);
      if (IMG_EXT.test(p)) imgs.push(p);
      else if (VIDEO_EXT.test(p)) videos.push(p);
      else files.push(p);
    };
    if (bodyRaw.includes("[image:")) {
      bodyRaw = bodyRaw.replace(IMG_TOKEN, (_, p) => {
        if (p) pushUnique(p);
        return "";
      }).replace(/^\n+|\n+$/g, "");
    }
    for (const p of split.paths) pushUnique(p);
    const textHtml = bodyRaw ? linkUserFiles(esc(bodyRaw)) : "";
    const attHtml = files.length
      ? `<div class="att">${files.map((p) => renderUserFileChipHtml(p)).join("")}</div>`
      : "";
    const videoHtml = videos.length
      ? renderVideoGroupHtml(videos, "mine-videos")
      : "";
    return {
      imgs,
      videos,
      files,
      bodyRaw,
      textHtml,
      attHtml,
      videoHtml,
      hasBubbleContent: !!textHtml,
      hasAttachments: !!(imgs.length || videos.length || files.length),
    };
  }
  function renderUserMedia(imgs) {
    if (!imgs.length) return "";
    const isSingle = imgs.length === 1;
    const gridCls = isSingle ? "is-single"
      : (imgs.length === 2 || imgs.length === 4) ? "is-grid-2"
      : "is-grid-3";
    if (isSingle) {
      return `<div class="mine-media ${gridCls}" data-count="1"><span class="thumbs">${thumbBtn(imgs[0], { single: true })}</span></div>`;
    }
    const items = imgs.map((p) => ({ path: p }));
    const { html, layoutSig, width } = buildJustifiedRowsHtml(items, (it, _idx, aspect) => {
      const p = it.path;
      const clampedCls = aspect?.clamped ? " is-clamped" : "";
      const pendAttr = aspect && !aspect.known ? ' data-ar-pending="1"' : "";
      const tileStyle = aspect ? ` style="--tile-ar:${Number(aspect.ar.toFixed(6))}"` : "";
      return `<button type="button" class="thumb${clampedCls}" data-img="${esc(p)}" aria-label="${esc(tx("file.viewImgTip", "查看大图 {name}", { name: p.split("/").pop() || tx("lb.image", "图片") }))}"${pendAttr}${tileStyle}><img alt="" decoding="async" draggable="false"${thumbImgAttrs(p)}></button>`;
    }, "mine", "span");
    return `<div class="mine-media ${gridCls}" data-count="${imgs.length}" data-justified="1" data-gal-kind="mine" data-gal-w="${width}" data-gal-layout="${esc(layoutSig)}"><span class="thumbs">${html}</span></div>`;
  }
  function renderUserAttachments(parts) {
    if (!parts) return "";
    return renderUserMedia(parts.imgs) + (parts.videoHtml || "") + (parts.attHtml || "");
  }
  function userText(t) {
    const parts = parseUserParts(t);
    const imgsHtml = parts.imgs.length ? `<span class="thumbs">${parts.imgs.map((p) => thumbBtn(p)).join("")}</span>` : "";
    return (parts.textHtml || "") + imgsHtml + (parts.videoHtml || "") + (parts.attHtml || "");
  }

  function noteIMECompositionStart(el) {
    const tracker = trackIME(el);
    if (tracker) tracker.composing = true;
    return tracker;
  }
  function noteIMECompositionUpdate(el) {
    const tracker = trackIME(el);
    if (tracker) tracker.composing = true;
    return tracker;
  }
  function noteIMECompositionEnd(el, ev) {
    const tracker = trackIME(el);
    if (!tracker) return null;
    tracker.composing = false;
    tracker.lastCompositionEndAt = Date.now();
    tracker.lastCompositionEndTs = (typeof ev?.timeStamp === "number" && ev.timeStamp > 0) ? ev.timeStamp : null;
    return tracker;
  }
  function trackIME(el) {
    if (!el) return null;
    if (el._imeTracker) return el._imeTracker;
    const tracker = { composing: false, lastCompositionEndAt: 0, lastCompositionEndTs: null };
    el._imeTracker = tracker;
    el.addEventListener("compositionstart", () => { tracker.composing = true; });
    el.addEventListener("compositionupdate", () => { tracker.composing = true; });
    el.addEventListener("compositionend", (ev) => {
      tracker.composing = false;
      tracker.lastCompositionEndAt = Date.now();
      tracker.lastCompositionEndTs = (typeof ev?.timeStamp === "number" && ev.timeStamp > 0) ? ev.timeStamp : null;
    });
    el.addEventListener("blur", () => { tracker.composing = false; });
    return tracker;
  }
  function isIMEComposing(e, tracker) {
    return !!(e?.isComposing || e?.key === "Process" || e?.keyCode === 229 || e?.which === 229 || tracker?.composing);
  }
  function isPostCompositionSafariEnter(e, tracker) {
    if (!tracker) return false;
    if (e?.key !== "Enter" || e.shiftKey || e.metaKey || e.ctrlKey || e.altKey) return false;
    const windowMs = 80;
    if (tracker.lastCompositionEndTs !== null && typeof e?.timeStamp === "number" && e.timeStamp > 0) {
      return Math.abs(e.timeStamp - tracker.lastCompositionEndTs) < windowMs;
    }
    if (tracker.lastCompositionEndAt > 0) {
      const delta = Date.now() - tracker.lastCompositionEndAt;
      return delta >= -10 && delta < windowMs;
    }
    return false;
  }

  // Standard CommonMark smart list editing for composers (1., - , - [ ] ).
  function measureMdListIndent(s) {
    let w = 0;
    for (let i = 0; i < s.length; i++) w += s[i] === "\t" ? 4 : 1;
    return w;
  }
  function parseMdListLine(line) {
    const raw = String(line || "");
    let m = raw.match(/^([ \t]*)([-*])( +)\[([ xX])\]( +)(.*)$/);
    if (m) return { kind: "task", indent: m[1], indentWidth: measureMdListIndent(m[1]), marker: m[2], space: m[5], prefix: `${m[1]}${m[2]}${m[3]}[${m[4]}]${m[5]}`, content: m[6] };
    m = raw.match(/^([ \t]*)([-*])( +)(.*)$/);
    if (m) return { kind: "ul", indent: m[1], indentWidth: measureMdListIndent(m[1]), marker: m[2], space: m[3], prefix: `${m[1]}${m[2]}${m[3]}`, content: m[4] };
    m = raw.match(/^([ \t]*)(\d+)\.( +)(.*)$/);
    if (m) return { kind: "ol", indent: m[1], indentWidth: measureMdListIndent(m[1]), num: parseInt(m[2], 10) || 1, space: m[3], prefix: `${m[1]}${m[2]}.${m[3]}`, content: m[4] };
    return null;
  }
  function outdentMdListStr(s) { return s.startsWith("    ") ? s.slice(4) : s.startsWith("\t") ? s.slice(1) : s.replace(/^ {1,4}/, ""); }
  function mdLineIndentWidth(ln) { return measureMdListIndent((ln.match(/^[ \t]*/) || [""])[0]); }
  function findPrevOrderedNum(lines, idx, targetW) {
    for (let i = idx; i >= 0; i--) {
      if (!lines[i].trim()) return 0;
      const p = parseMdListLine(lines[i]);
      if (p) { if (p.indentWidth > targetW) continue; return p.indentWidth === targetW && p.kind === "ol" ? p.num : 0; }
      if (mdLineIndentWidth(lines[i]) > targetW) continue;
      return 0;
    }
    return 0;
  }
  function renumberOrderedRun(lines, startIdx, targetW, startNum) {
    let n = startNum;
    for (let i = startIdx; i < lines.length; i++) {
      if (!lines[i].trim()) break;
      const p = parseMdListLine(lines[i]);
      if (p) {
        if (p.indentWidth > targetW) continue;
        if (p.indentWidth < targetW || p.kind !== "ol") break;
        const exp = `${p.indent}${n++}.${p.space}${p.content}`;
        if (lines[i] !== exp) lines[i] = exp;
      } else if (mdLineIndentWidth(lines[i]) <= targetW) break;
    }
  }
  function shiftMdListSubtree(lines, idx, p, dir) {
    const oldW = p.indentWidth, newInd = dir > 0 ? `    ${p.indent}` : outdentMdListStr(p.indent), newW = measureMdListIndent(newInd);
    const nextNum = p.kind === "ol" ? findPrevOrderedNum(lines, idx - 1, newW) + 1 : 1;
    const newPrefix = p.kind === "ol" ? `${newInd}${nextNum}.${p.space}`
      : p.kind === "task" ? `${newInd}${p.prefix.slice(p.indent.length)}` : `${newInd}${p.marker}${p.space}`;
    lines[idx] = `${newPrefix}${p.content}`;
    let subEnd = idx + 1;
    for (; subEnd < lines.length && lines[subEnd].trim(); subEnd++) {
      const sp = parseMdListLine(lines[subEnd]);
      if ((sp ? sp.indentWidth : mdLineIndentWidth(lines[subEnd])) <= oldW) break;
      lines[subEnd] = dir > 0 ? `    ${lines[subEnd]}` : outdentMdListStr(lines[subEnd]);
    }
    if (dir > 0) {
      renumberOrderedRun(lines, idx + 1, oldW, findPrevOrderedNum(lines, idx - 1, oldW) + 1);
    } else {
      let n = 1;
      for (let i = idx + 1; i < lines.length && lines[i].trim(); i++) {
        const sp = parseMdListLine(lines[i]);
        const w = sp ? sp.indentWidth : mdLineIndentWidth(lines[i]);
        if (w < oldW) break;
        if (w > oldW) continue;
        if (sp && sp.kind === "ol") {
          const exp = `${sp.indent}${n++}.${sp.space}${sp.content}`;
          if (lines[i] !== exp) lines[i] = exp;
        } else {
          if (i >= subEnd) break;
          n = 1;
        }
      }
    }
    renumberOrderedRun(lines, idx + 1, newW, p.kind === "ol" ? nextNum + 1 : 1);
    return newPrefix;
  }
  function applyComposerTextEdit(input, form, newVal, cPos) {
    const oldVal = String(input.value || "");
    if (oldVal !== newVal) {
      let s = 0, oe = oldVal.length, ne = newVal.length;
      while (s < oe && s < ne && oldVal.charCodeAt(s) === newVal.charCodeAt(s)) s++;
      while (oe > s && ne > s && oldVal.charCodeAt(oe - 1) === newVal.charCodeAt(ne - 1)) { oe--; ne--; }
      const rep = newVal.slice(s, ne);
      let ok = false;
      try {
        input.setSelectionRange?.(s, oe);
        if (typeof document !== "undefined" && typeof document.execCommand === "function") ok = document.execCommand("insertText", false, rep) && input.value === newVal;
      } catch {}
      if (!ok) {
        try { if (typeof input.setRangeText === "function") { input.setRangeText(rep, s, oe, "end"); ok = input.value === newVal; } } catch {}
        if (!ok) input.value = newVal;
      }
    }
    const pos = Math.max(0, Math.min(cPos, String(input.value || "").length));
    try { if (typeof input.setSelectionRange === "function") input.setSelectionRange(pos, pos); else input.selectionStart = input.selectionEnd = pos; } catch {}
    form?._syncComposerUI?.();
  }
  function handleComposerSmartListKeydown(e, input, form) {
    if (!input || e.metaKey || e.ctrlKey || e.altKey) return false;
    const key = e.key;
    if (key !== "Enter" && key !== "Tab" && key !== "Backspace") return false;
    if ((typeof isSuperCiteSuggestOpen === "function" && isSuperCiteSuggestOpen() && (!citeSuggestState.targetInp || citeSuggestState.targetInp === input))
      || (typeof isCompetingSlashMenuOpen === "function" && isCompetingSlashMenuOpen(input))) return false;
    const val = String(input.value || "");
    const selS = typeof input.selectionStart === "number" ? input.selectionStart : val.length;
    const selE = typeof input.selectionEnd === "number" ? input.selectionEnd : selS;
    const lines = val.split("\n"), li = val.slice(0, selS).split("\n").length - 1, cur = lines[li] ?? "", p = parseMdListLine(cur);
    if (!p) return false;
    let ls = 0;
    for (let i = 0; i < li; i++) ls += lines[i].length + 1;
    const ci = selS - ls;

    if (key === "Enter") {
      const mod = typeof prefs?.sendKey === "function" && prefs.sendKey() === "mod";
      if ((mod ? e.shiftKey : !e.shiftKey) || ci < p.prefix.length) return false;
      e.preventDefault();
      if (selS === selE && !p.content.trim()) {
        if (p.indentWidth > 0) {
          const np = shiftMdListSubtree(lines, li, p, -1);
          applyComposerTextEdit(input, form, lines.join("\n"), ls + np.length);
        } else {
          lines[li] = "";
          renumberOrderedRun(lines, li + 1, 0, 1);
          applyComposerTextEdit(input, form, lines.join("\n"), ls);
        }
        return true;
      }
      const eli = val.slice(0, selE).split("\n").length - 1;
      let els = 0;
      for (let i = 0; i < eli; i++) els += lines[i].length + 1;
      const np = p.kind === "ol" ? `${p.indent}${p.num + 1}.${p.space}`
        : p.kind === "task" ? `${p.indent}${p.marker} [ ] ` : `${p.indent}${p.marker} `;
      lines.splice(li, eli - li + 1, cur.slice(0, ci), `${np}${(lines[eli] ?? "").slice(selE - els)}`);
      if (p.kind === "ol") renumberOrderedRun(lines, li + 2, p.indentWidth, p.num + 2);
      applyComposerTextEdit(input, form, lines.join("\n"), ls + ci + 1 + np.length);
      return true;
    }

    if (key === "Tab") {
      const delta = ci - p.prefix.length;
      if (e.shiftKey) {
        if (p.indentWidth === 0) return false;
        e.preventDefault();
        const np = shiftMdListSubtree(lines, li, p, -1);
        const ni = delta >= 0 ? np.length + delta : Math.min(np.length, Math.max(0, ci - (p.prefix.length - np.length)));
        applyComposerTextEdit(input, form, lines.join("\n"), ls + ni);
        return true;
      }
      let maxW = 0;
      for (let i = li - 1; i >= 0 && lines[i].trim(); i--) {
        const prev = parseMdListLine(lines[i]);
        if (prev) { maxW = prev.indentWidth + 4; break; }
        if (mdLineIndentWidth(lines[i]) === 0) break;
      }
      if (p.indentWidth + 4 > maxW) return false;
      e.preventDefault();
      const np = shiftMdListSubtree(lines, li, p, 1);
      const ni = delta >= 0 ? np.length + delta : Math.max(0, ci + (np.length - p.prefix.length));
      applyComposerTextEdit(input, form, lines.join("\n"), ls + ni);
      return true;
    }

    if (key === "Backspace" && !e.shiftKey && selS === selE && ci === p.prefix.length) {
      e.preventDefault();
      if (p.indentWidth > 0) {
        const np = shiftMdListSubtree(lines, li, p, -1);
        applyComposerTextEdit(input, form, lines.join("\n"), ls + np.length);
      } else {
        lines[li] = p.content;
        renumberOrderedRun(lines, li + 1, 0, 1);
        applyComposerTextEdit(input, form, lines.join("\n"), ls);
      }
      return true;
    }
    return false;
  }

  function bindComposer(form, input, send, machine, opts = {}) {
    if (!form || !input) return null;
    const growFn = opts.grow || grow;
    const btn = opts.sendBtn || $(".send", form);
    let sending = false;
    const hasUploading = () => !!(form._files || []).some((f) => f.uploading || (!f.path && !f.err));
    const syncBtn = () => {
      if (opts.syncSendBtn) opts.syncSendBtn(sending);
      else if (btn) btn.disabled = sending || btn.dataset?.onbGated === "1" || input.dataset?.onbGated === "1";
      if (btn) btn.classList?.toggle?.("is-wait-upload", !sending && !String(input.value || "").trim() && hasUploading());
    };
    const syncAfterTextChange = () => {
      growFn(input);
      syncBtn();
      opts.onDraftChange?.(input.value);
      if (opts.routerTyping) pulseSuperTyping({ hasDraft: !!String(input.value || "").trim(), uploading: hasUploading() });
    };
    form._syncComposerUI = syncAfterTextChange;
    if (machine) {
      bindFiles(form, machine, {
        input,
        fallbackToHubOnOffline: !!opts.fallbackToHubOnOffline,
        onChange: (files) => {
          syncBtn();
          opts.onFilesChange?.(files);
          if (opts.routerTyping) pulseSuperTyping({ hasDraft: !!String(input.value || "").trim(), uploading: hasUploading() });
        },
      });
    }
    const ime = trackIME(input);
    if (btn) {
      // Keep textarea focused & soft keyboard open on Send tap.
      btn.addEventListener("mousedown", (e) => {
        if (document.activeElement === input) e.preventDefault();
      });
      let sendTouch = null;
      btn.addEventListener("touchstart", (e) => {
        if (document.activeElement !== input || e.touches?.length !== 1) {
          sendTouch = null;
          return;
        }
        const t = e.touches[0];
        sendTouch = { id: t.identifier, x: t.clientX, y: t.clientY, moved: false };
      }, { passive: true });
      btn.addEventListener("touchmove", (e) => {
        if (!sendTouch || sendTouch.moved) return;
        const t = [...(e.touches || [])].find((x) => x.identifier === sendTouch.id);
        if (!t || Math.hypot(t.clientX - sendTouch.x, t.clientY - sendTouch.y) > 14) {
          sendTouch.moved = true;
        }
      }, { passive: true });
      btn.addEventListener("touchcancel", () => { sendTouch = null; }, { passive: true });
      btn.addEventListener("touchend", (e) => {
        const st = sendTouch;
        sendTouch = null;
        if (!st || st.moved || e.defaultPrevented || document.activeElement !== input) return;
        const t = [...(e.changedTouches || [])].find((x) => x.identifier === st.id);
        if (t && typeof btn.getBoundingClientRect === "function") {
          const r = btn.getBoundingClientRect();
          if (r.width > 0 && r.height > 0
            && (t.clientX < r.left - 12 || t.clientX > r.right + 12 || t.clientY < r.top - 12 || t.clientY > r.bottom + 12)) {
            return;
          }
        }
        // Prevent touchend default to keep iOS keyboard open.
        e.preventDefault();
        if (sending || btn.disabled) return;
        if (typeof form.requestSubmit === "function") form.requestSubmit();
        else form.dispatchEvent(new Event("submit", { cancelable: true }));
      }, { passive: false });
    }
    input.addEventListener("input", syncAfterTextChange);
    input.addEventListener("compositionend", syncAfterTextChange);
    if (opts.routerTyping) {
      input.addEventListener("blur", () => {
        if (typeof flushMainComposerDraft === "function") flushMainComposerDraft();
        if (!String(input.value || "").trim() && !hasUploading()) pulseSuperTyping({ hasDraft: false, uploading: false });
      });
    }
    input.addEventListener("keydown", (e) => {
      if (e.defaultPrevented) return;
      if (input.id === "super-input" && typeof handleSuperCiteSuggestKeydown === "function" && handleSuperCiteSuggestKeydown(e, ime)) return;
      if (input.id === "super-input" && typeof handleSuperSuggestKeydown === "function" && handleSuperSuggestKeydown(e, ime)) return;
      if (isIMEComposing(e, ime)) return;
      if (isPostCompositionSafariEnter(e, ime)) {
        e.preventDefault();
        return;
      }
      if (handleComposerSmartListKeydown(e, input, form)) return;
      if (e.key !== "Enter" || e.shiftKey) return;
      const mod = e.metaKey || e.ctrlKey;
      // "mod": Enter makes a new line and ⌘/Ctrl+Enter sends.
      if (prefs.sendKey() === "mod" ? mod : !mod) {
        e.preventDefault();
        if (e.repeat || sending || btn?.disabled) return;
        form.requestSubmit();
      }
    });
    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      if (sending) return;
      const curFiles = form._files || [];
      if (curFiles.some((f) => f.err)) {
        toast(fileErrHint(curFiles), "attn");
        return;
      }
      const draft = input.value;
      if (!draft.trim() && curFiles.some((f) => f.uploading || (!f.path && !f.err))) {
        toast(tx("up.waitUploading", "附件还在上传中，请稍候完成再发送"), "attn");
        return;
      }
      if (!opts.allowEmpty && !draft.trim() && !curFiles.length) return;
      const keepFocusOnSend = !!opts.keepFocusOnSend && (
        document.activeElement === input || (!!btn && document.activeElement === btn)
      );
      let ctx;
      if (opts.beforeSend) {
        ctx = opts.beforeSend();
        if (ctx === false) return;
      }
      if (keepFocusOnSend && document.activeElement !== input) {
        input.focus?.({ preventScroll: true });
      }
      sending = true;
      syncBtn();
      const files = form._takeFiles ? form._takeFiles() : [];
      ime.composing = false;
      if (input.id === "super-input" || input.id === "wd-input") resetCompositionGuard();
      input.value = "";
      growFn(input);
      opts.onDraftChange?.("", ctx);
      if (keepFocusOnSend && document.activeElement !== input) {
        input.focus?.({ preventScroll: true });
      }
      try {
        const text = !files.length
          ? (opts.trim ? draft.trim() : draft)
          : files.every((f) => f.path && !f.uploading && !f.err)
            ? formatWithFiles(files, draft)
            : await withFiles(files, draft);
        seedUploadedThumbs(files);
        await send(text, ctx);
        form._revokeFiles?.(files);
      } catch (err) {
        const shouldRestoreHere = opts.onDraftRestore ? opts.onDraftRestore(draft, files, ctx) : true;
        if (shouldRestoreHere !== false) {
          if (draft) {
            input.value = input.value ? draft + "\n" + input.value : draft;
            growFn(input);
            opts.onDraftChange?.(input.value, ctx);
          }
          form._restoreFiles?.(files);
        }
        opts.onError?.(ctx);
        toast(err.message, "attn", err?.toastOpts || null);
      } finally {
        sending = false;
        syncBtn();
      }
    });
    syncBtn();
    return { isSending: () => sending, syncBtn };
  }

  bindComposer($("#composer"), $("#input"), async (text) => {
    if (!current) return;
    let v = find(current);
    if (!v) {
      // The page may be behind (e.g. the hub restarted); look again before giving up.
      try { setLocalState(await api("/api/state")); renderSide(); } catch {}
      v = find(current) || { pane_id: current, is_agent: false };
    }
    if (!text.trim()) { sendKeys(["enter"]); return; }
    try {
      if (v.is_agent) await api(`/api/agents/${encodeURIComponent(current)}/prompt`, { body: { text } });
      else await api(paneURL(current, "text"), { body: { text, enter: true } });
    } catch (err) {
      if (err.message.includes("blocked")) {
        throw makeBlockedSendError("detail", current);
      }
      throw new Error(err.message);
    }
  }, () => (current || "").includes("@") ? current.slice(current.lastIndexOf("@") + 1) : "", { allowEmpty: true });

