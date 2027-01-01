  const mermaidSvgCache = new Map();
  const MERMAID_CACHE_MAX = 200;
  const svgSanitizedCache = new Map();
  const SVG_CACHE_MAX = 200;
  const SVG_NS = "http://www.w3.org/2000/svg";
  const XLINK_NS = "http://www.w3.org/1999/xlink";
  const svgSet = (s) => new Set(s.split(" "));
  const SVG_ALLOWED_TAGS = svgSet(
    "svg g defs symbol use title desc style path rect circle ellipse line polyline polygon " +
    "text tspan lineargradient radialgradient stop clippath mask marker pattern " +
    "filter fegaussianblur fedropshadow feoffset femerge femergenode fecolormatrix feblend fecomposite " +
    "a animate animatetransform animatemotion"
  );
  const SVG_SMIL_TAGS = svgSet("animate animatetransform animatemotion");
  const SVG_SMIL_SAFE_ATTRS = svgSet("opacity fill-opacity stroke-opacity stroke-dashoffset transform");
  const SVG_HREF_TAGS = svgSet("a use lineargradient radialgradient pattern filter");
  const SVG_PAINT_URL_ATTRS = svgSet("fill stroke filter clip-path mask marker-start marker-mid marker-end");
  const SVG_ALLOWED_ATTRS = svgSet(
    "id class style lang role tabindex focusable data-svg-scope xmlns xmlns:xlink version baseprofile xml:space " +
    "aria-label aria-labelledby aria-describedby aria-hidden viewbox preserveaspectratio " +
    "x y x1 y1 x2 y2 cx cy r rx ry width height d points pathlength dx dy rotate textlength lengthadjust " +
    "fill fill-opacity fill-rule stroke stroke-width stroke-opacity stroke-linecap stroke-linejoin " +
    "stroke-dasharray stroke-dashoffset stroke-miterlimit opacity color visibility display overflow " +
    "paint-order vector-effect shape-rendering text-rendering color-interpolation color-interpolation-filters " +
    "mix-blend-mode isolation font-family font-size font-weight font-style font-variant font-stretch " +
    "letter-spacing word-spacing text-anchor dominant-baseline alignment-baseline baseline-shift " +
    "text-decoration direction unicode-bidi writing-mode transform transform-origin transform-box " +
    "clip-path clip-rule clippathunits mask maskunits maskcontentunits marker-start marker-mid marker-end " +
    "markerwidth markerheight markerunits refx refy orient gradientunits gradienttransform spreadmethod " +
    "fx fy fr offset stop-color stop-opacity patternunits patterncontentunits patterntransform " +
    "filter filterunits primitiveunits in in2 result stddeviation edgemode flood-color flood-opacity " +
    "mode operator k1 k2 k3 k4 values type slope intercept href xlink:href"
  );
  const SVG_SMIL_ONLY_ATTRS = svgSet(
    "attributename attributetype from to by values dur begin end repeatcount repeatdur " +
    "calcmode keytimes keysplines keypoints additive accumulate path restart min max"
  );
  const SVG_STYLE_PROPS = svgSet(
    "fill fill-opacity fill-rule stroke stroke-width stroke-opacity stroke-linecap stroke-linejoin " +
    "stroke-dasharray stroke-dashoffset stroke-miterlimit opacity color visibility display paint-order " +
    "font font-family font-size font-weight font-style font-variant text-anchor dominant-baseline " +
    "alignment-baseline letter-spacing word-spacing transform transform-box transform-origin translate " +
    "scale rotate vector-effect clip-path clip-rule mask filter marker-start marker-mid marker-end " +
    "rx ry stop-color stop-opacity mix-blend-mode animation animation-name animation-duration " +
    "animation-timing-function animation-delay animation-iteration-count animation-direction " +
    "animation-fill-mode animation-play-state transition transition-property transition-duration " +
    "transition-timing-function transition-delay"
  );
  const SVG_KEYFRAME_PROPS = svgSet("opacity transform translate scale rotate stroke-dashoffset stroke-opacity fill-opacity clip-path");
  const SVG_ANIM_KEYWORDS = svgSet(
    "none normal reverse alternate alternate-reverse forwards backwards both running paused infinite " +
    "linear ease ease-in ease-out ease-in-out step-start step-end inherit initial unset revert"
  );
  const SVG_SAFE_PSEUDOS = svgSet("hover focus focus-visible first-child last-child only-child first-of-type last-of-type");
  const COLLIE_FONT_SANS = '-apple-system,BlinkMacSystemFont,"Inter","PingFang SC","Hiragino Sans GB","Segoe UI",sans-serif';
  const COLLIE_FONT_MONO = '"JetBrains Mono","SF Mono",ui-monospace,"MesloLGS NF","Symbols Nerd Font Mono",Menlo,Consolas,monospace';
  const COLLIE_EXPORT_VARS = [
    ["--collie-bg", "#ffffff", "#111113"],
    ["--collie-surface", "#f7f7f6", "#151518"],
    ["--collie-surface-2", "#efefed", "#1b1b1f"],
    ["--collie-ink", "#111111", "#ededeb"],
    ["--collie-fg", "#111111", "#ededeb"],
    ["--collie-fg-2", "#55554f", "#a8a8a3"],
    ["--collie-muted", "#8e8e88", "#858580"],
    ["--collie-line", "#e9e9e6", "#26262b"],
    ["--collie-line-2", "#dcdcd8", "#34343b"],
    ["--collie-accent", "#111111", "#dcdcd9"],
    ["--collie-ok", "#15803d", "#58c285"],
    ["--collie-attn", "#9e4908", "#e0a258"],
    ["--collie-danger", "#b42318", "#e38c85"],
    ["--collie-font", COLLIE_FONT_SANS, COLLIE_FONT_SANS],
    ["--collie-mono", COLLIE_FONT_MONO, COLLIE_FONT_MONO],
  ];
  function isUnsafeProtocol(raw) {
    const norm = String(raw || "").replace(/[\u0000-\u0020]+/g, "").toLowerCase();
    return /^(?:javascript|vbscript|data|file):/i.test(norm);
  }
  function scopeSvgId(rawId, scopeId) {
    const clean = String(rawId || "").trim();
    if (!/^[A-Za-z_][A-Za-z0-9_.:-]*$/.test(clean)) return "";
    return clean.startsWith(scopeId + "_") ? clean : `${scopeId}_${clean}`;
  }
  function normalizeSvgCss(raw) {
    let s = String(raw || "").replace(/\u0000/g, "").replace(/\r\n?/g, "\n").replace(/\\\n/g, "");
    const stripComments = (str) => str.replace(/\/\*[\s\S]*?(?:\*\/|$)/g, "");
    const decodeEscapes = (str) => str
      .replace(/\\([0-9a-fA-F]{1,6})[ \t\n\f]?/g, (_, hex) => {
        const cp = parseInt(hex, 16);
        if (!Number.isFinite(cp) || cp <= 0 || cp > 0x10ffff || (cp >= 0xd800 && cp <= 0xdfff)) return "";
        try { return String.fromCodePoint(cp); } catch { return ""; }
      })
      .replace(/\\([^\n\f0-9a-fA-F])/g, "$1");
    return stripComments(decodeEscapes(stripComments(s)));
  }
  function parseCssBlocks(css) {
    const blocks = [];
    const s = String(css || "");
    const n = s.length;
    let i = 0;
    while (i < n) {
      while (i < n && /[\s;]/.test(s[i])) i++;
      if (i >= n) break;
      const start = i;
      let q = "";
      while (i < n) {
        const ch = s[i];
        if (q) { if (ch === q) q = ""; i++; continue; }
        if (ch === '"' || ch === "'") { q = ch; i++; continue; }
        if (ch === "{" || ch === ";") break;
        i++;
      }
      if (i >= n) break;
      const prelude = s.slice(start, i).trim();
      if (s[i] === ";") { i++; continue; }
      i++; // consume '{'
      const bodyStart = i;
      let depth = 1;
      q = "";
      while (i < n && depth > 0) {
        const ch = s[i];
        if (q) { if (ch === q) q = ""; i++; continue; }
        if (ch === '"' || ch === "'") { q = ch; i++; continue; }
        if (ch === "{") depth++;
        else if (ch === "}") depth--;
        if (depth > 0) i++;
      }
      if (depth !== 0) break;
      blocks.push({ prelude, body: s.slice(bodyStart, i) });
      i++; // consume '}'
    }
    return blocks;
  }
  function splitCssTopLevel(str, sep) {
    const parts = [];
    let start = 0, depth = 0, q = "";
    for (let i = 0; i < str.length; i++) {
      const ch = str[i];
      if (q) { if (ch === q) q = ""; continue; }
      if (ch === '"' || ch === "'") { q = ch; continue; }
      if (ch === "(") depth++;
      else if (ch === ")" && depth > 0) depth--;
      else if (ch === sep && depth === 0) {
        parts.push(str.slice(start, i));
        start = i + 1;
      }
    }
    parts.push(str.slice(start));
    return parts;
  }
  function sanitizeSvgUrlRefs(val, scopeId) {
    const s = String(val || "");
    if (!/\burl\s*\(/i.test(s)) return s;
    let out = "", pos = 0;
    const re = /\burl\s*\(/gi;
    let m;
    while ((m = re.exec(s))) {
      out += s.slice(pos, m.index);
      const openEnd = m.index + m[0].length;
      const closeIdx = s.indexOf(")", openEnd);
      if (closeIdx < 0) return null;
      const inner = s.slice(openEnd, closeIdx).trim().replace(/^(['"])(.*)\1$/, "$2").trim();
      if (!inner.startsWith("#")) return null;
      const scoped = scopeSvgId(inner.slice(1), scopeId);
      if (!scoped) return null;
      out += `url(#${scoped})`;
      pos = closeIdx + 1;
      re.lastIndex = pos;
    }
    out += s.slice(pos);
    return out;
  }
  function sanitizeSvgAnimValue(prop, val, keyframeMap, state) {
    const items = splitCssTopLevel(val, ",").map((x) => x.trim()).filter(Boolean);
    if (!items.length) return null;
    const outItems = [];
    for (const item of items) {
      if (prop === "animation-name") {
        if (item.toLowerCase() === "none") { outItems.push("none"); continue; }
        const mapped = keyframeMap.get(item);
        if (!mapped) return null;
        state.hasMotion = true;
        outItems.push(mapped);
        continue;
      }
      const toks = item.match(/[A-Za-z_-][A-Za-z0-9_-]*\([^()]*\)|[^\s]+/g) || [];
      if (!toks.length) return null;
      const outToks = [];
      for (const tok of toks) {
        const low = tok.toLowerCase();
        if (/^(?:cubic-bezier\(\s*[0-9.,\s+-]+\)|steps\(\s*\d+(?:\s*,\s*(?:jump-start|jump-end|jump-none|jump-both|start|end))?\s*\)|linear\(\s*[0-9.,%\s+-]+\))$/i.test(tok) || /^[+-]?(?:\d+\.?\d*|\.\d+)(?:m?s)?$/i.test(tok) || SVG_ANIM_KEYWORDS.has(low)) {
          outToks.push(tok);
        } else if (keyframeMap.has(tok)) {
          state.hasMotion = true;
          outToks.push(keyframeMap.get(tok));
        } else {
          return null;
        }
      }
      outItems.push(outToks.join(" "));
    }
    return outItems.join(",");
  }
  function sanitizeSvgDeclarations(rawDecls, scopeId, keyframeMap, isKeyframe, state) {
    const allowed = isKeyframe ? SVG_KEYFRAME_PROPS : SVG_STYLE_PROPS;
    const out = [];
    for (const part of splitCssTopLevel(String(rawDecls || ""), ";")) {
      const idx = part.indexOf(":");
      if (idx <= 0) continue;
      const prop = part.slice(0, idx).trim().toLowerCase();
      if (!allowed.has(prop) && (isKeyframe || !/^--[a-z0-9-]+$/.test(prop))) continue;
      let val = part.slice(idx + 1).trim().replace(/\s*!important\s*$/i, "").trim();
      if (!val) continue;
      if (/(?:https?|javascript|vbscript|data|file)\s*:|expression\s*\(|(?:behavior|-moz-binding)\b|(?:image-set|cross-fade|element)\s*\(|@import|[{};<>]/i.test(val)) continue;
      const urlChecked = sanitizeSvgUrlRefs(val, scopeId);
      if (urlChecked === null) continue;
      val = urlChecked;
      if (!isKeyframe && (prop === "animation" || prop === "animation-name")) {
        const animChecked = sanitizeSvgAnimValue(prop, val, keyframeMap, state);
        if (!animChecked) continue;
        val = animChecked;
      }
      out.push(`${prop}:${val}`);
    }
    return out.join(";");
  }
  function sanitizeSvgSelectorList(rawPrelude, scopeId) {
    const out = [];
    for (const rawSel of String(rawPrelude || "").split(",")) {
      let sel = rawSel.trim().replace(/\s+/g, " ");
      if (!sel) continue;
      if (/[\[\]{};@\\"'<>]|::/.test(sel)) continue;
      if (!/^[A-Za-z0-9_\s.*#>:+~()-]+$/.test(sel)) continue;
      if (/(?:^|[\s>+~])(?:html|body|head|script|style)(?=$|[\s>+~.:#])/i.test(sel)) continue;
      let badPseudo = false;
      for (const pm of sel.matchAll(/:([A-Za-z-]+)(\([^)]*\))?/g)) {
        const pn = pm[1].toLowerCase();
        if (SVG_SAFE_PSEUDOS.has(pn) && !pm[2]) continue;
        if ((pn === "nth-child" || pn === "nth-of-type") && pm[2] && /^\(\s*(?:odd|even|[+-]?\d*n(?:\s*[+-]\s*\d+)?|[+-]?\d+)\s*\)$/i.test(pm[2])) continue;
        badPseudo = true;
        break;
      }
      if (badPseudo) continue;
      sel = sel.replace(/#([A-Za-z_][A-Za-z0-9_.:-]*)/g, (_, id) => {
        const scoped = scopeSvgId(id, scopeId);
        return scoped ? `#${scoped}` : `#${id}`;
      });
      if (/^svg(?=$|[\s>+~.:#])/i.test(sel)) {
        sel = `svg[data-svg-scope="${scopeId}"]` + sel.slice(3);
      } else {
        sel = `[data-svg-scope="${scopeId}"] ${sel}`;
      }
      out.push(sel);
    }
    return out.join(",");
  }
  function sanitizeSvgMediaQuery(prelude) {
    const rest = prelude.replace(/^@media\s+/i, "").trim();
    const clauses = rest.split(/\s+and\s+/i).map((c) => c.trim()).filter(Boolean);
    if (!clauses.length || clauses.length > 2) return "";
    const clean = [];
    for (const c of clauses) {
      const m = c.match(/^\(\s*(prefers-reduced-motion\s*:\s*(?:reduce|no-preference)|prefers-color-scheme\s*:\s*(?:dark|light))\s*\)$/i);
      if (!m) return "";
      clean.push(`(${m[1].toLowerCase().replace(/\s*:\s*/, ":")})`);
    }
    return `@media ${clean.join(" and ")}`;
  }
  function collectKeyframesFromCss(css, scopeId, keyframeMap, depth = 0) {
    for (const { prelude, body } of parseCssBlocks(css)) {
      const km = prelude.match(/^@(?:-(?:webkit)-)?keyframes\s+([A-Za-z_][A-Za-z0-9_-]*)$/i);
      if (km) {
        const name = km[1];
        if (!SVG_ANIM_KEYWORDS.has(name.toLowerCase())) {
          keyframeMap.set(name, `${scopeId}_${name}`);
        }
      } else if (depth < 1 && /^@media\b/i.test(prelude) && sanitizeSvgMediaQuery(prelude)) {
        collectKeyframesFromCss(body, scopeId, keyframeMap, depth + 1);
      }
    }
  }
  function sanitizeSvgStyleSheet(rawCss, scopeId, keyframeMap, state, depth = 0) {
    const css = depth === 0 ? normalizeSvgCss(rawCss) : rawCss;
    const out = [];
    for (const { prelude, body } of parseCssBlocks(css)) {
      if (!prelude) continue;
      if (prelude.startsWith("@")) {
        const km = prelude.match(/^@(?:-(?:webkit)-)?keyframes\s+([A-Za-z_][A-Za-z0-9_-]*)$/i);
        if (km) {
          const scopedName = keyframeMap.get(km[1]);
          if (!scopedName) continue;
          const steps = [];
          for (const step of parseCssBlocks(body)) {
            const sel = step.prelude.trim().replace(/\s+/g, " ");
            if (!/^(?:from|to|\d{1,3}(?:\.\d+)?%)(?:\s*,\s*(?:from|to|\d{1,3}(?:\.\d+)?%))*$/i.test(sel)) continue;
            const decls = sanitizeSvgDeclarations(step.body, scopeId, keyframeMap, true, state);
            if (decls) steps.push(`${sel}{${decls}}`);
          }
          if (steps.length) {
            state.hasMotion = true;
            out.push(`@keyframes ${scopedName}{${steps.join("")}}`);
          }
          continue;
        }
        if (depth < 1 && /^@media\b/i.test(prelude)) {
          const mq = sanitizeSvgMediaQuery(prelude);
          if (!mq) continue;
          const inner = sanitizeSvgStyleSheet(body, scopeId, keyframeMap, state, depth + 1);
          if (inner) out.push(`${mq}{${inner}}`);
        }
        continue;
      }
      const sel = sanitizeSvgSelectorList(prelude, scopeId);
      if (!sel) continue;
      const decls = sanitizeSvgDeclarations(body, scopeId, keyframeMap, false, state);
      if (decls) out.push(`${sel}{${decls}}`);
    }
    return out.join("\n");
  }
  function serializeSvgForExport(svgRaw) {
    let out = String(svgRaw || "");
    if (!out.includes("xmlns=")) {
      out = out.replace("<svg", '<svg xmlns="http://www.w3.org/2000/svg"');
    }
    if (!/--collie-/i.test(out)) return out;
    const isDark = currentVisualTheme() === "dark";
    let cs = null;
    try {
      if (typeof getComputedStyle === "function" && document?.documentElement) {
        cs = getComputedStyle(document.documentElement);
      }
    } catch {}
    const decls = [];
    for (const [k, lightDef, darkDef] of COLLIE_EXPORT_VARS) {
      const live = cs?.getPropertyValue?.(k)?.trim() || "";
      const val = (live || (isDark ? darkDef : lightDef)).replace(/"/g, "'");
      decls.push(`${k}:${val}`);
    }
    const varsStyle = decls.join(";");
    return out.replace(/<svg\b([^>]*)>/i, (m, attrs) => {
      if (/\bstyle\s*=\s*"([^"]*)"/i.test(attrs)) {
        return `<svg${attrs.replace(/\bstyle\s*=\s*"([^"]*)"/i, (_, existing) => `style="${varsStyle};${existing}"`)}>`;
      }
      if (/\bstyle\s*=\s*'([^']*)'/i.test(attrs)) {
        return `<svg${attrs.replace(/\bstyle\s*=\s*'([^']*)'/i, (_, existing) => `style="${varsStyle};${existing.replace(/"/g, "'")}"`)}>`;
      }
      return `<svg${attrs} style="${varsStyle}">`;
    });
  }
  function resolveSvgExportSize(svgEl) {
    let minX = 0, minY = 0, vbW = 0, vbH = 0, hasVb = false;
    const vbAttr = String(svgEl?.getAttribute?.("viewBox") || "").trim();
    if (vbAttr) {
      const vb = vbAttr.split(/[\s,]+/).map(Number);
      if (vb.length === 4 && vb.every(Number.isFinite) && vb[2] > 0 && vb[3] > 0) {
        minX = vb[0]; minY = vb[1]; vbW = vb[2]; vbH = vb[3];
        hasVb = true;
      }
    }
    if (!vbW || !vbH) {
      const dw = parseFloat(svgEl?.dataset?.rvNatW || svgEl?.getAttribute?.("width") || "");
      const dh = parseFloat(svgEl?.dataset?.rvVbH || svgEl?.getAttribute?.("height") || "");
      if (!vbW && Number.isFinite(dw) && dw > 0) vbW = dw;
      if (!vbH && Number.isFinite(dh) && dh > 0) vbH = dh;
    }
    if ((!vbW || !vbH) && typeof svgEl?.getBoundingClientRect === "function") {
      try {
        const r = svgEl.getBoundingClientRect();
        if (!vbW && r && r.width > 0) vbW = r.width;
        if (!vbH && r && r.height > 0) vbH = r.height;
      } catch {}
    }
    const width = vbW > 0 ? Math.ceil(vbW) : 0;
    const height = vbH > 0 ? Math.ceil(vbH) : 0;
    const viewBox = hasVb ? `${minX} ${minY} ${vbW} ${vbH}` : (width > 0 && height > 0 ? `0 0 ${width} ${height}` : "");
    return { width, height, viewBox };
  }
  function isNonSecureClipboardContext() {
    if (typeof window !== "undefined" && window.isSecureContext === false) return true;
    if (typeof window !== "undefined" && window.isSecureContext === true) return false;
    if (typeof location !== "undefined" && location.protocol === "http:") {
      const host = String(location.hostname || "").toLowerCase();
      if (host && host !== "localhost" && host !== "127.0.0.1" && host !== "[::1]") return true;
    }
    return false;
  }
  function svgPngFilename(rawName) {
    const baseName = String(rawName || "diagram").split(/[?#]/)[0].split("/").pop() || "diagram";
    const stem = baseName.replace(/\.(?:svg|png|jpe?g|webp|gif|avif)$/i, "") || "diagram";
    return stem + ".png";
  }
  function resolveSvgRasterBg(lightCanvas) {
    const isDark = currentVisualTheme() === "dark";
    if (lightCanvas) return "#ffffff";
    try {
      if (typeof getComputedStyle === "function" && document?.documentElement) {
        const v = getComputedStyle(document.documentElement).getPropertyValue("--bg").trim();
        if (v) return v;
      }
    } catch {}
    return isDark ? "#111113" : "#ffffff";
  }
  function buildRasterizableSvgXml(svgEl, opts = {}) {
    if (!svgEl) return "";
    const clone = typeof svgEl.cloneNode === "function" ? svgEl.cloneNode(true) : null;
    if (!clone) return "";
    const dims = resolveSvgExportSize(svgEl);
    const width = opts.width > 0 ? Math.round(opts.width) : (dims.width || 640);
    const height = opts.height > 0 ? Math.round(opts.height) : (dims.height || 360);
    const viewBox = opts.viewBox || dims.viewBox || `0 0 ${width} ${height}`;
    clone.setAttribute?.("xmlns", SVG_NS);
    if (viewBox) clone.setAttribute?.("viewBox", viewBox);
    clone.setAttribute?.("width", String(width));
    clone.setAttribute?.("height", String(height));
    if (clone.style) {
      for (const prop of ["width", "max-width", "height", "max-height", "margin", "transform", "display", "--rv-vb-w", "--rv-min-w", "--rv-max-w"]) {
        clone.style.removeProperty?.(prop);
      }
      clone.style.width = "";
      clone.style.maxWidth = "";
      clone.style.height = "";
      clone.style.maxHeight = "";
      clone.style.margin = "";
      clone.style.transform = "";
      clone.style.display = "";
    }
    const isDark = currentVisualTheme() === "dark";
    const rootInk = opts.lightCanvas ? "#111111" : (isDark ? "#ededeb" : "#111111");
    let rawXml = "";
    try {
      if (typeof XMLSerializer === "function") rawXml = new XMLSerializer().serializeToString(clone);
    } catch {}
    if (!rawXml) rawXml = String(clone.outerHTML || "");
    if (!rawXml) return "";
    if (!/<svg\b[^>]*\bxmlns\s*=/i.test(rawXml)) {
      rawXml = rawXml.replace(/<svg\b/i, `<svg xmlns="${SVG_NS}"`);
    }
    if (/\bxlink:/i.test(rawXml) && !/<svg\b[^>]*\bxmlns:xlink\s*=/i.test(rawXml)) {
      rawXml = rawXml.replace(/<svg\b/i, `<svg xmlns:xlink="${XLINK_NS}"`);
    }
    let cs = null;
    try {
      if (typeof getComputedStyle === "function" && document?.documentElement) {
        cs = getComputedStyle(document.documentElement);
      }
    } catch {}
    const decls = [
      `color:${rootInk}`,
      `font-family:${COLLIE_FONT_SANS.replace(/"/g, "'")}`,
    ];
    if (/--collie-/i.test(rawXml)) {
      for (const [k, lightDef, darkDef] of COLLIE_EXPORT_VARS) {
        const live = cs?.getPropertyValue?.(k)?.trim() || "";
        const val = (live || (isDark ? darkDef : lightDef)).replace(/"/g, "'");
        decls.push(`${k}:${val}`);
      }
    }
    if (/--(?:bg|fg|line)(?:-|\))/i.test(rawXml)) {
      for (const [k, lightDef, darkDef] of [
        ["--bg", "#ffffff", "#111113"],
        ["--bg-2", "#f7f7f6", "#151518"],
        ["--fg", "#111111", "#ededeb"],
        ["--fg-2", "#55554f", "#a8a8a3"],
        ["--fg-3", "#8e8e88", "#858580"],
        ["--line", "#e9e9e6", "#26262b"],
        ["--line-2", "#dcdcd8", "#34343b"],
      ]) {
        const live = cs?.getPropertyValue?.(k)?.trim() || "";
        const val = (live || (isDark ? darkDef : lightDef)).replace(/"/g, "'");
        decls.push(`${k}:${val}`);
      }
    }
    const baseStyle = decls.join(";");
    return rawXml.replace(/<svg\b([^>]*)>/i, (_, attrs) => {
      if (/\bstyle\s*=\s*"([^"]*)"/i.test(attrs)) {
        return `<svg${attrs.replace(/\bstyle\s*=\s*"([^"]*)"/i, (__, existing) => `style="${baseStyle};${existing}"`)}>`;
      }
      if (/\bstyle\s*=\s*'([^']*)'/i.test(attrs)) {
        return `<svg${attrs.replace(/\bstyle\s*=\s*'([^']*)'/i, (__, existing) => `style="${baseStyle};${existing.replace(/"/g, "'")}"`)}>`;
      }
      return `<svg${attrs} style="${baseStyle}">`;
    });
  }
  function loadRasterImage(src) {
    return new Promise((resolve, reject) => {
      if (typeof Image !== "function") { reject(new Error("Image unavailable")); return; }
      const img = new Image();
      img.decoding = "async";
      img.onload = () => resolve(img);
      img.onerror = () => reject(new Error("image load failed"));
      img.src = src;
    });
  }
  function canvasToPngBlobAsync(canvas) {
    return new Promise((resolve, reject) => {
      if (!canvas || typeof canvas.toBlob !== "function") { reject(new Error("canvas.toBlob unavailable")); return; }
      try {
        canvas.toBlob((blob) => {
          if (blob) resolve(blob);
          else reject(new Error("canvas PNG export failed"));
        }, "image/png");
      } catch (err) {
        reject(err);
      }
    });
  }
  async function rasterizeSvgToPngBlob(svgEl, opts = {}) {
    if (!svgEl || typeof document?.createElement !== "function") {
      throw new Error("SVG rasterize unavailable");
    }
    const dims = resolveSvgExportSize(svgEl);
    const baseW = dims.width > 0 ? dims.width : 640;
    const baseH = dims.height > 0 ? dims.height : 360;
    const maxDim = 8192, maxPixels = 16777216;
    let scale = Number.isFinite(opts.scale) && opts.scale > 0 ? opts.scale : 2;
    if (baseW * scale > maxDim) scale = maxDim / baseW;
    if (baseH * scale > maxDim) scale = Math.min(scale, maxDim / baseH);
    if (baseW * baseH * scale * scale > maxPixels) {
      scale = Math.min(scale, Math.sqrt(maxPixels / (baseW * baseH)));
    }
    scale = Math.max(0.5, scale);
    const pxW = Math.max(1, Math.round(baseW * scale));
    const pxH = Math.max(1, Math.round(baseH * scale));
    const svgXml = buildRasterizableSvgXml(svgEl, {
      width: pxW,
      height: pxH,
      viewBox: dims.viewBox || `0 0 ${baseW} ${baseH}`,
      lightCanvas: !!opts.lightCanvas,
    });
    if (!svgXml) throw new Error("empty SVG XML");

    let img = null;
    const dataUrl = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(svgXml);
    try {
      img = await loadRasterImage(dataUrl);
    } catch {
      let blobUrl = "";
      try {
        blobUrl = URL.createObjectURL(new Blob([svgXml], { type: "image/svg+xml;charset=utf-8" }));
        img = await loadRasterImage(blobUrl);
      } finally {
        if (blobUrl) { try { URL.revokeObjectURL(blobUrl); } catch {} }
      }
    }
    const canvas = document.createElement("canvas");
    canvas.width = pxW;
    canvas.height = pxH;
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("canvas 2d unavailable");
    ctx.fillStyle = opts.bgColor || resolveSvgRasterBg(!!opts.lightCanvas);
    ctx.fillRect(0, 0, pxW, pxH);
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(img, 0, 0, pxW, pxH);
    const blob = await canvasToPngBlobAsync(canvas);
    return { blob, width: pxW, height: pxH, scale };
  }
  function deliverPngBlobWithFallback(renderPromise, opts = {}) {
    const btn = opts.button || null;
    const fileName = svgPngFilename(opts.filename || "diagram.png");
    const blobPromise = renderPromise.then((res) => {
      if (!res?.blob) throw new Error("png blob empty");
      return res.blob;
    });
    const canWrite = !isNonSecureClipboardContext()
      && typeof navigator !== "undefined"
      && !!navigator.clipboard
      && typeof navigator.clipboard.write === "function"
      && typeof ClipboardItem !== "undefined";

    const fallbackDownload = () => renderPromise.then((res) => {
      if (!res?.blob) throw new Error("png blob empty");
      triggerBlobDownload(res.blob, fileName);
      if (btn) flashCopyButtonOk(btn, 1800);
      toast(tx("rv.imgDownloaded", "已下载 PNG"));
      return { ok: true, mode: "download", width: res.width, height: res.height };
    }).catch(() => {
      toast(tx("rv.imgCopyFailed", "导出图片失败，请重试"), "attn");
      return { ok: false, mode: "error" };
    });

    if (canWrite) {
      try {
        const item = new ClipboardItem({ "image/png": blobPromise });
        const writeRes = navigator.clipboard.write([item]);
        return Promise.resolve(writeRes).then(
          () => renderPromise.then((res) => {
            if (btn) flashCopyButtonOk(btn, 1800);
            toast(tx("rv.imgCopied", "已复制高清图片"));
            return { ok: true, mode: "clipboard", width: res.width, height: res.height };
          }),
          () => fallbackDownload()
        );
      } catch {
        return fallbackDownload();
      }
    }
    return fallbackDownload();
  }
  function copySvgElementAsPng(svgEl, opts = {}) {
    if (!svgEl) return Promise.resolve({ ok: false, mode: "error" });
    const renderPromise = rasterizeSvgToPngBlob(svgEl, {
      lightCanvas: !!opts.lightCanvas,
      scale: opts.scale,
      bgColor: opts.bgColor,
    });
    return deliverPngBlobWithFallback(renderPromise, opts);
  }
  function copyImageElementAsPng(imgEl, opts = {}) {
    if (!imgEl || !imgEl.naturalWidth || !imgEl.naturalHeight) {
      return Promise.resolve({ ok: false, mode: "error" });
    }
    const renderPromise = (async () => {
      const w = imgEl.naturalWidth, h = imgEl.naturalHeight;
      const canvas = document.createElement("canvas");
      canvas.width = w;
      canvas.height = h;
      const ctx = canvas.getContext("2d");
      if (!ctx) throw new Error("canvas 2d unavailable");
      ctx.drawImage(imgEl, 0, 0, w, h);
      const blob = await canvasToPngBlobAsync(canvas);
      return { blob, width: w, height: h, scale: 1 };
    })();
    return deliverPngBlobWithFallback(renderPromise, opts);
  }
  function svgNeedsLightCanvas(svgEl) {
    const raw = svgEl?.outerHTML || "";
    if (!raw) return false;
    if (/currentColor|prefers-color-scheme|--collie-/i.test(raw)) return false;
    if (/<rect\b[^>]*fill\s*=\s*["']\s*(?:#(?:0[0-9a-f]|1[0-9a-f]|2[0-9a-f])[0-9a-f]{3,5}|#(?:0|1|2)[0-9a-f]{2}|black|rgb\(\s*[0-4]\d)/i.test(raw)) {
      return false;
    }
    if (/(?:stroke|fill)\s*=\s*["']\s*(?:#(?:d|e|f)[0-9a-f]{2,5}|white)/i.test(raw) && !/(?:stroke|fill)\s*=\s*["']\s*(?:#(?:0|1|2|3)[0-9a-f]{2,5}|black)/i.test(raw)) {
      return false;
    }
    return true;
  }
  function sanitizeSvgElement(raw) {
    const src = String(raw || "").trim();
    if (!src || !/<svg[\s>]/i.test(src)) return null;
    if (typeof DOMParser !== "function") return null;
    let xmlSrc = src;
    if (!/<svg\b[^>]*\bxmlns\s*=/i.test(xmlSrc)) {
      xmlSrc = xmlSrc.replace(/<svg\b/i, '<svg xmlns="http://www.w3.org/2000/svg"');
    }
    if (/\bxlink:/i.test(xmlSrc) && !/<svg\b[^>]*\bxmlns:xlink\s*=/i.test(xmlSrc)) {
      xmlSrc = xmlSrc.replace(/<svg\b/i, '<svg xmlns:xlink="http://www.w3.org/1999/xlink"');
    }
    let doc;
    try {
      doc = new DOMParser().parseFromString(xmlSrc, "image/svg+xml");
    } catch {
      return null;
    }
    if (!doc || !doc.documentElement) return null;
    if (doc.getElementsByTagName?.("parsererror")?.length) return null;
    if (doc.getElementsByTagNameNS?.("*", "parsererror")?.length) return null;
    const root = doc.documentElement;
    if ((root.localName || root.tagName || "").toLowerCase() !== "svg") return null;
    if (root.namespaceURI !== undefined && root.namespaceURI !== SVG_NS) return null;

    const scopeId = "s_" + richVisualHash(src).slice(0, 8);
    const keyframeMap = new Map();
    const state = { hasMotion: false, hasSmil: false };
    const isSvgNamespaceNode = (el) => {
      if (el.namespaceURI !== undefined && el.namespaceURI !== SVG_NS) return false;
      const xmlnsAttr = el.getAttribute?.("xmlns");
      if (xmlnsAttr && xmlnsAttr.trim() !== SVG_NS) return false;
      if (el.namespaceURI === undefined && String(el.tagName || "").includes(":")) return false;
      return true;
    };

    const collectStyles = (node) => {
      for (const ch of [...(node.childNodes || [])]) {
        if (ch.nodeType !== 1) continue;
        const tag = (ch.localName || ch.tagName || "").toLowerCase();
        if (!isSvgNamespaceNode(ch) || !SVG_ALLOWED_TAGS.has(tag)) continue;
        if (tag === "style") {
          collectKeyframesFromCss(normalizeSvgCss(ch.textContent || ""), scopeId, keyframeMap);
        } else {
          collectStyles(ch);
        }
      }
    };
    collectStyles(root);

    const sanitizeAttrs = (el, tag, isRoot) => {
      const isSmil = SVG_SMIL_TAGS.has(tag);
      for (const attr of [...(el.attributes || [])]) {
        const name = String(attr.name || "");
        const low = name.toLowerCase();
        const val = String(attr.value || "");
        if (/^on/i.test(low)) { el.removeAttribute(name); continue; }
        if (low === "xmlns") {
          if (val.trim() !== SVG_NS) el.removeAttribute(name);
          continue;
        }
        if (low === "xmlns:xlink") {
          if (val.trim() !== XLINK_NS) el.removeAttribute(name);
          continue;
        }
        if (low.startsWith("xmlns:")) { el.removeAttribute(name); continue; }
        if (!SVG_ALLOWED_ATTRS.has(low) && !(isSmil && SVG_SMIL_ONLY_ATTRS.has(low))) {
          el.removeAttribute(name);
          continue;
        }
        if (low === "id") {
          const scoped = scopeSvgId(val, scopeId);
          if (scoped) el.setAttribute(name, scoped);
          else el.removeAttribute(name);
          continue;
        }
        if (low === "aria-labelledby" || low === "aria-describedby") {
          const ids = val.trim().split(/\s+/).map((id) => scopeSvgId(id, scopeId)).filter(Boolean);
          if (ids.length) el.setAttribute(name, ids.join(" "));
          else el.removeAttribute(name);
          continue;
        }
        if (low === "href" || low === "xlink:href") {
          const trimmed = val.trim();
          if (isRoot || !SVG_HREF_TAGS.has(tag) || isUnsafeProtocol(trimmed)) {
            el.removeAttribute(name);
            continue;
          }
          if (trimmed.startsWith("#")) {
            const scoped = scopeSvgId(trimmed.slice(1), scopeId);
            if (scoped) el.setAttribute(name, "#" + scoped);
            else el.removeAttribute(name);
            continue;
          }
          if (tag === "a" && /^https?:\/\//i.test(trimmed)) {
            el.setAttribute("target", "_blank");
            el.setAttribute("rel", "noopener noreferrer");
            continue;
          }
          el.removeAttribute(name);
          continue;
        }
        if (low === "style") {
          const cleanedStyle = sanitizeSvgDeclarations(normalizeSvgCss(val), scopeId, keyframeMap, false, state);
          if (cleanedStyle) el.setAttribute(name, cleanedStyle);
          else el.removeAttribute(name);
          continue;
        }
        if (SVG_PAINT_URL_ATTRS.has(low)) {
          const normVal = normalizeSvgCss(val).trim();
          if (isUnsafeProtocol(normVal) || /(?:https?|javascript|vbscript|data|file)\s*:/i.test(normVal)) {
            el.removeAttribute(name);
            continue;
          }
          const rewritten = sanitizeSvgUrlRefs(normVal, scopeId);
          if (rewritten === null) el.removeAttribute(name);
          else if (rewritten !== val) el.setAttribute(name, rewritten);
          continue;
        }
        if (isUnsafeProtocol(val) || /(?:javascript|vbscript|data)\s*:/i.test(val.replace(/[\u0000-\u0020]+/g, ""))) {
          el.removeAttribute(name);
        }
      }
    };

    const cleanNode = (node) => {
      for (const ch of [...(node.childNodes || [])]) {
        if (ch.nodeType === 8) { ch.remove?.(); continue; }
        if (ch.nodeType !== 1) continue;
        const tag = (ch.localName || ch.tagName || "").toLowerCase();
        if (!isSvgNamespaceNode(ch) || !SVG_ALLOWED_TAGS.has(tag)) {
          ch.remove?.();
          continue;
        }
        if (SVG_SMIL_TAGS.has(tag)) {
          const targetAttr = (ch.getAttribute?.("attributeName") || "").trim().toLowerCase();
          const triggers = [ch.getAttribute?.("begin"), ch.getAttribute?.("end")].join(" ");
          const vals = [ch.getAttribute?.("to"), ch.getAttribute?.("from"), ch.getAttribute?.("values"), ch.getAttribute?.("by"), ch.getAttribute?.("path")].join(" ");
          const attrOk = tag === "animatemotion"
            ? (!targetAttr || SVG_SMIL_SAFE_ATTRS.has(targetAttr))
            : SVG_SMIL_SAFE_ATTRS.has(targetAttr);
          const triggerBad = /accesskey\s*\(|(?:javascript|vbscript|data|http|https|file)\s*:/i.test(triggers.replace(/[\u0000-\u0020]+/g, ""));
          const valBad = /(?:javascript|vbscript|data|http|https|file)\s*:|url\s*\(/i.test(vals.replace(/[\u0000-\u0020]+/g, ""));
          if (!attrOk || triggerBad || valBad) {
            ch.remove?.();
            continue;
          }
          state.hasMotion = true;
          state.hasSmil = true;
        }
        sanitizeAttrs(ch, tag, false);
        if (tag === "style") {
          const cleanedCss = sanitizeSvgStyleSheet(ch.textContent || "", scopeId, keyframeMap, state, 0);
          if (cleanedCss) ch.textContent = cleanedCss;
          else ch.remove?.();
        } else {
          cleanNode(ch);
        }
      }
    };

    sanitizeAttrs(root, "svg", true);
    cleanNode(root);
    root.setAttribute("xmlns", SVG_NS);
    root.setAttribute("data-svg-scope", scopeId);
    if (!root.getAttribute("viewBox")) {
      const rw = parseFloat(root.getAttribute("width") || "");
      const rh = parseFloat(root.getAttribute("height") || "");
      if (Number.isFinite(rw) && rw > 0 && Number.isFinite(rh) && rh > 0) {
        root.setAttribute("viewBox", `0 0 ${rw} ${rh}`);
      }
    }
    root.removeAttribute("height");
    return { node: root, lightCanvas: svgNeedsLightCanvas(root), animated: state.hasMotion, hasSmil: state.hasSmil, scopeId };
  }
