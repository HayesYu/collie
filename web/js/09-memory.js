  // ───────────────────────────── memory: minimal paper-flow v2 & split/sheet reader
  let memEditing = false;
  let memData = null;
  let memQuery = "";
  let memSelectedPath = null;
  let memDoneFoldOpen = false;
  let memMsgFoldOpen = false;
  let memReaderLoadSeq = 0;
  let memDialogSyncing = false;
  let memReaderDialogBound = false;
  let memSaving = false;
  const memFileCache = new Map(); // path -> { text, size, mod, title, preview }
  const memDoneState = { files: [], total: 0, loaded: false, loading: false, hasMore: false, version: "" };
  let memSearchTimer = 0;
  let memSearchAbort = null;
  let memSearchRemote = null; // { query, files, dreams, totalFiles, totalHits, truncated }
  const MEM_DONE_PAGE = 60;
  const MEM_SEARCH_HL = "mem-search";

  function cancelMemorySearch() {
    clearTimeout(memSearchTimer);
    memSearchTimer = 0;
    if (memSearchAbort) {
      try { memSearchAbort.abort(); } catch {}
      memSearchAbort = null;
    }
  }
  const kb = (n) => `${Math.max(0.1, (Number(n) || 0) / 1024).toFixed(1)} KB`;
  const kbNum = (n) => ((Number(n) || 0) / 1024).toFixed(1);
  const kbCap = (n) => (n % 1024 === 0 ? String(n / 1024) : (n / 1024).toFixed(1)) + " KB";
  const memByteLen = (s) => {
    const str = String(s || "");
    if (typeof TextEncoder === "function") return new TextEncoder().encode(str).length;
    return new Blob([str]).size;
  };
  const dayTime = (t) => {
    const d = new Date(t);
    if (Number.isNaN(d.getTime())) return "";
    const today = new Date().toDateString(), tmr = new Date(Date.now() + 864e5).toDateString();
    const hm = d.toTimeString().slice(0, 5);
    return d.toDateString() === today ? tx("common.todayTime", "今天 {hm}", { hm }) : d.toDateString() === tmr ? tx("common.tomorrowTime", "明天 {hm}", { hm }) : tx("common.monthDayTime", "{m}月{d}日 {hm}", { m: d.getMonth() + 1, d: d.getDate(), hm });
  };
  function memCompactTime(mod, nowMs = Date.now()) {
    if (!mod) return "";
    const d = new Date(mod);
    if (Number.isNaN(d.getTime())) return String(mod);
    const diffMs = nowMs - d.getTime();
    if (diffMs >= 0 && diffMs < 60000) return tx("mem.timeJustNow", "刚刚");
    if (diffMs >= 0 && diffMs < 3600000) return tx("mem.timeMinsAgo", "{n} 分钟前", { n: Math.max(1, Math.floor(diffMs / 60000)) });
    const now = new Date(nowMs);
    const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    const itemDay = new Date(d.getFullYear(), d.getMonth(), d.getDate());
    const diffDays = Math.round((todayStart - itemDay) / 86400000);
    if (diffDays <= 0) {
      if (diffMs >= 0 && diffMs < 6 * 3600000) return tx("mem.timeHoursAgo", "{n} 小时前", { n: Math.floor(diffMs / 3600000) });
      return tx("common.todayTime", "今天 {hm}", { hm: d.toTimeString().slice(0, 5) });
    }
    if (diffDays === 1) return tx("mem.timeYesterday", "昨天");
    if (diffDays > 1 && diffDays < 7) return tx("mem.timeDaysAgo", "{n} 天前", { n: diffDays });
    const mm = pad2(d.getMonth() + 1), dd = pad2(d.getDate());
    return d.getFullYear() === now.getFullYear() ? `${mm}-${dd}` : `${d.getFullYear()}-${mm}-${dd}`;
  }

  function clearMemoryHighlights(root) {
    try {
      if (typeof CSS !== "undefined" && CSS.highlights) CSS.highlights.delete(MEM_SEARCH_HL);
    } catch {}
    const scope = root || $("#auto-body");
    if (scope?.querySelectorAll) {
      for (const m of scope.querySelectorAll("mark.mem-hl")) {
        m.replaceWith?.(document.createTextNode(m.textContent || ""));
      }
    }
    const dlg = $("#mem-reader-dialog-inner");
    if (dlg?.querySelectorAll) {
      for (const m of dlg.querySelectorAll("mark.mem-hl")) {
        m.replaceWith?.(document.createTextNode(m.textContent || ""));
      }
    }
  }
  function memQueryTerms(q) {
    return String(q || "").trim().toLowerCase().split(/\s+/).filter(Boolean);
  }
  function countTermHits(haystackLower, terms) {
    let total = 0;
    for (const term of terms) {
      let pos = haystackLower.indexOf(term);
      while (pos !== -1) {
        total++;
        pos = haystackLower.indexOf(term, pos + term.length);
      }
    }
    return total;
  }
  function matchMemoryItem(title, path, text, terms) {
    if (!terms.length) return { matched: true, hits: 0, titleHit: false, bodyHit: false };
    const titleLower = String(title || "").toLowerCase();
    const pathLower = String(path || "").toLowerCase();
    const bodyLower = String(text || "").toLowerCase();
    const combined = titleLower + "\n" + pathLower + "\n" + bodyLower;
    for (const term of terms) {
      if (!combined.includes(term)) return { matched: false, hits: 0, titleHit: false, bodyHit: false };
    }
    const titleHits = countTermHits(titleLower, terms) + (pathLower !== titleLower ? countTermHits(pathLower, terms) : 0);
    const bodyHits = countTermHits(bodyLower, terms);
    return {
      matched: true,
      hits: Math.max(1, titleHits + bodyHits),
      titleHit: titleHits > 0,
      bodyHit: bodyHits > 0,
    };
  }
  function mergeTextRanges(ranges) {
    if (ranges.length <= 1) return ranges;
    ranges.sort((a, b) => a[0] - b[0] || b[1] - a[1]);
    const out = [ranges[0]];
    for (let i = 1; i < ranges.length; i++) {
      const prev = out[out.length - 1], cur = ranges[i];
      if (cur[0] <= prev[1]) prev[1] = Math.max(prev[1], cur[1]);
      else out.push(cur);
    }
    return out;
  }
  function findTermRanges(str, terms) {
    const low = String(str || "").toLowerCase();
    const ranges = [];
    for (const term of terms) {
      if (!term) continue;
      let pos = low.indexOf(term);
      while (pos !== -1) {
        ranges.push([pos, pos + term.length]);
        pos = low.indexOf(term, pos + term.length);
      }
    }
    return mergeTextRanges(ranges);
  }
  function highlightEscapedText(str, terms) {
    const raw = String(str || "");
    if (!terms.length || !raw) return esc(raw);
    const ranges = findTermRanges(raw, terms);
    if (!ranges.length) return esc(raw);
    let out = "", last = 0;
    for (const [s, e] of ranges) {
      out += esc(raw.slice(last, s)) + `<mark class="mem-hl">${esc(raw.slice(s, e))}</mark>`;
      last = e;
    }
    return out + esc(raw.slice(last));
  }
  function buildMemorySnippetPlain(text, terms) {
    if (!terms.length) return "";
    const lines = String(text || "").replace(/\r\n?/g, "\n").split("\n");
    let bestLine = "", bestScore = 0;
    for (const rawLine of lines) {
      const clean = cleanMemInline(
        rawLine
          .replace(/^\s*(?:[#>*\-+]|\d+[.)])\s+/, "")
          .replace(/^\[[ xX]\]\s*/, "")
      );
      if (!clean) continue;
      const low = clean.toLowerCase();
      let distinct = 0, total = 0;
      for (const term of terms) {
        let p = low.indexOf(term);
        if (p !== -1) {
          distinct++;
          while (p !== -1) { total++; p = low.indexOf(term, p + term.length); }
        }
      }
      if (distinct > 0) {
        const score = distinct * 100 + Math.min(total, 20);
        if (score > bestScore) { bestScore = score; bestLine = clean; }
      }
    }
    if (!bestLine) return "";
    const ranges = findTermRanges(bestLine, terms);
    const maxLen = 110;
    if (bestLine.length > maxLen && ranges.length) {
      const first = ranges[0][0];
      const start = Math.max(0, first - 28);
      const end = Math.min(bestLine.length, start + maxLen);
      return (start > 0 ? "…" : "") + bestLine.slice(start, end) + (end < bestLine.length ? "…" : "");
    }
    return bestLine.length > maxLen ? bestLine.slice(0, maxLen) + "…" : bestLine;
  }
  function buildMemorySnippet(text, terms) {
    return highlightEscapedText(buildMemorySnippetPlain(text, terms), terms);
  }
  function applyMemoryHighlights(roots, terms) {
    clearMemoryHighlights();
    if (!terms || !terms.length) return;
    if (typeof document.createTreeWalker !== "function" || typeof NodeFilter === "undefined") return;
    const list = (Array.isArray(roots) ? roots : [roots]).filter(Boolean);
    if (!list.length) return;
    const useCustom = typeof CSS !== "undefined" && !!CSS.highlights && typeof Highlight === "function" && typeof Range === "function";
    const cssRanges = [];
    const MAX_RANGES = 500;
    for (const root of list) {
      const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      const nodes = [];
      for (let n = walker.nextNode(); n; n = walker.nextNode()) {
        const p = n.parentElement;
        if (!p || p.closest?.("textarea, input, kbd, mark.mem-hl, .katex-mathml, .rv-card, .mem-sec-act, .mem-search-kind, .mem-paper-row-time, .mem-dream-time")) continue;
        if (n.nodeValue && n.nodeValue.trim()) nodes.push(n);
      }
      for (const textNode of nodes) {
        const ranges = findTermRanges(textNode.nodeValue, terms);
        if (!ranges.length) continue;
        if (useCustom) {
          for (const [s, e] of ranges) {
            if (cssRanges.length >= MAX_RANGES) break;
            const r = new Range();
            r.setStart(textNode, s);
            r.setEnd(textNode, e);
            cssRanges.push(r);
          }
        } else {
          const frag = document.createDocumentFragment();
          const val = textNode.nodeValue;
          let last = 0;
          for (const [s, e] of ranges) {
            if (s > last) frag.append(val.slice(last, s));
            const mark = document.createElement("mark");
            mark.className = "mem-hl";
            mark.textContent = val.slice(s, e);
            frag.append(mark);
            last = e;
          }
          if (last < val.length) frag.append(val.slice(last));
          textNode.replaceWith(frag);
        }
      }
    }
    if (useCustom && cssRanges.length) {
      try { CSS.highlights.set(MEM_SEARCH_HL, new Highlight(...cssRanges)); } catch {}
    }
  }

  // Parse instructions.md list items without altering file format:
  // ordinary items = explicit rules from the human; items tagged (inferred) = inferred by Collie.
  const INS_INF_PREFIX = /^(?:\*\*|__|`|\s)*[(（\[]\s*inferred\s*[)）\]](?:\*\*|__|`)?\s*[:：\-—–]?\s*/i;
  const INS_INF_SUFFIX = /\s*(?:\*\*|__|`)?[(（\[]\s*inferred\s*[)）\]](?:\*\*|__|`)?\s*([。.;；]?)$/i;
  function stripInferredMarker(text) {
    const s = String(text || "");
    if (INS_INF_PREFIX.test(s)) {
      return { inferred: true, clean: s.replace(INS_INF_PREFIX, "").trim() };
    }
    const m = INS_INF_SUFFIX.exec(s);
    if (m) {
      const punct = m[1] || "";
      const head = s.slice(0, m.index).trimEnd();
      return { inferred: true, clean: (head + (punct && !/[。.;；]$/.test(head) ? punct : "")).trim() };
    }
    return { inferred: false, clean: s.trim() };
  }
  function parseInstructions(src) {
    const raw = String(src || "").replace(/\r\n?/g, "\n");
    const lines = raw.split("\n");
    const explicit = [];
    const inferred = [];
    const extraBlocks = [];
    let inFence = false;
    let curSection = "";
    let sectionIsInferred = false;
    let curProse = [];
    const flushProse = () => {
      const joined = curProse.join("\n").trim();
      if (joined) extraBlocks.push(joined);
      curProse = [];
    };
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const trimmed = line.trim();
      if (/^```/.test(trimmed)) {
        inFence = !inFence;
        curProse.push(line);
        continue;
      }
      if (inFence) {
        curProse.push(line);
        continue;
      }
      if (!trimmed) {
        flushProse();
        continue;
      }
      if (/^#\s+/.test(trimmed)) {
        flushProse();
        continue;
      }
      const hm = /^#{2,6}\s+(.*)$/.exec(trimmed);
      if (hm) {
        flushProse();
        curSection = hm[1].trim();
        sectionIsInferred = /\binferred\b|推断/i.test(curSection);
        continue;
      }
      const lm = /^(\s{0,1})([-*+]|\d+[.)])\s+(.*)$/.exec(line);
      if (lm) {
        flushProse();
        const baseIndent = lm[1].length;
        const headRaw = lm[3];
        const subLines = [];
        let endLine = i;
        for (let j = i + 1; j < lines.length; j++) {
          const next = lines[j];
          if (!next.trim()) {
            let k = j + 1;
            while (k < lines.length && !lines[k].trim()) k++;
            if (k < lines.length && /^\s{2,}/.test(lines[k]) && !/^#{1,6}\s/.test(lines[k].trim())) {
              subLines.push("");
              continue;
            }
            break;
          }
          const nextIndent = next.match(/^(\s*)/)[1].length;
          if (nextIndent > baseIndent && !/^#{1,6}\s/.test(next.trim())) {
            subLines.push(next);
            endLine = j;
          } else {
            break;
          }
        }
        const parsed = stripInferredMarker(headRaw);
        const isInf = parsed.inferred || sectionIsInferred;
        const cleanHead = parsed.clean || headRaw.trim();
        const bodyMd = subLines.length
          ? cleanHead + "\n" + subLines.map((sl) => sl.replace(/^\s{2}/, "")).join("\n")
          : cleanHead;
        const item = {
          startLine: i,
          endLine,
          inferred: isInf,
          section: curSection,
          text: cleanHead,
          md: bodyMd,
          raw: lines.slice(i, endLine + 1).join("\n"),
        };
        if (isInf) inferred.push(item);
        else explicit.push(item);
        i = endLine;
        continue;
      }
      curProse.push(line);
    }
    flushProse();
    return { explicit, inferred, extraBlocks, total: explicit.length + inferred.length };
  }
  function removeInstructionLines(src, startLine, endLine) {
    const raw = String(src || "").replace(/\r\n?/g, "\n");
    const lines = raw.split("\n");
    const s = Number(startLine);
    const e = Number(endLine);
    if (!Number.isInteger(s) || !Number.isInteger(e) || s < 0 || s >= lines.length || e < s) return raw;
    const clampedEnd = Math.min(lines.length - 1, e);
    const next = [...lines.slice(0, s), ...lines.slice(clampedEnd + 1)];
    const collapsed = [];
    let blankRun = 0;
    for (const l of next) {
      if (!l.trim()) {
        blankRun++;
        if (blankRun <= 1) collapsed.push(l);
      } else {
        blankRun = 0;
        collapsed.push(l);
      }
    }
    const out = collapsed.join("\n").replace(/\n+$/, "");
    return out ? out + "\n" : "";
  }
  function lineRangeOffsets(src, startLine, endLine) {
    const raw = String(src || "").replace(/\r\n?/g, "\n");
    const lines = raw.split("\n");
    let offset = 0, start = 0, end = raw.length;
    for (let i = 0; i < lines.length; i++) {
      if (i === startLine) start = offset;
      const lineEnd = offset + lines[i].length;
      if (i === endLine) { end = lineEnd; break; }
      offset = lineEnd + 1;
    }
    return { start, end };
  }

  function parseOkrSummary(text) {
    const items = [];
    let cur = null;
    for (const raw of String(text || "").replace(/\r\n?/g, "\n").split("\n")) {
      const t = raw.trim();
      const h2 = /^##\s+(.+)$/.exec(t);
      if (h2) {
        const title = cleanMemInline(h2[1].replace(/^O\d+\s*[·:\-—]?\s*/i, ""));
        cur = { title, focus: "", fallback: "" };
        items.push(cur);
        continue;
      }
      if (!cur || !t) continue;
      const unchecked = /^[-*+]\s+\[\s\]\s+(.+)$/.exec(t);
      if (unchecked && !cur.focus) {
        cur.focus = cleanMemInline(unchecked[1]);
        continue;
      }
      const checked = /^[-*+]\s+\[[xX]\]\s+(.+)$/.exec(t);
      if (checked) {
        cur.fallback = cleanMemInline(checked[1]);
        continue;
      }
      const plain = /^[-*+]\s+(.+)$/.exec(t);
      if (plain && !cur.focus) {
        cur.focus = cleanMemInline(plain[1]);
        continue;
      }
      if (!/^#/.test(t) && !cur.focus) {
        cur.focus = cleanMemInline(t);
      }
    }
    return items;
  }

  function parseNotesIndexMap(text) {
    const map = new Map();
    for (const raw of String(text || "").replace(/\r\n?/g, "\n").split("\n")) {
      const m = /^\s*[-*+]\s+`?([^\s`：:]+?\.md)`?\s*[：:\-—–]\s*(.+)$/.exec(raw);
      if (!m) continue;
      const rel = m[1].startsWith("notes/") ? m[1] : `notes/${m[1]}`;
      const desc = cleanMemInline(m[2]);
      if (desc) map.set(rel, desc);
    }
    return map;
  }

  function parseMessagesLines(text) {
    const lines = [];
    for (const raw of String(text || "").replace(/\r\n?/g, "\n").split("\n")) {
      const m = /^\s*[-*+]\s+(.+)$/.exec(raw);
      if (m) {
        const line = cleanMemInline(m[1]);
        if (line) lines.push(line);
      }
    }
    return lines;
  }

  function formatInlineMemMd(s) {
    return esc(s)
      .replace(/`([^`]+)`/g, "<code>$1</code>")
      .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
  }

  function formatDreamStamp(name) {
    const base = String(name || "").replace(/\.md$/i, "");
    const m = /^(\d{4}-\d{2}-\d{2})-(\d{2})(\d{2})$/.exec(base);
    return m ? `${m[1]} ${m[2]}:${m[3]}` : base;
  }
  function formatDreamShortStamp(name, nowYear = new Date().getFullYear()) {
    const base = String(name || "").replace(/\.md$/i, "");
    const m = /^(\d{4})-(\d{2}-\d{2})-(\d{2})(\d{2})$/.exec(base);
    if (!m) return formatDreamStamp(name);
    return Number(m[1]) === nowYear ? `${m[2]} ${m[3]}:${m[4]}` : `${m[1]}-${m[2]}`;
  }
  function extractDreamSummary(dream) {
    if (!dream) return null;
    if (!dream.text) {
      const prev = cleanMemInline(dream.preview || "");
      if (!prev) return null;
      return {
        name: dream.name,
        stamp: formatDreamStamp(dream.name),
        headline: prev,
        oneLine: prev,
        points: [],
        hasMore: true,
      };
    }
    const lines = String(dream.text).replace(/\r\n?/g, "\n").split("\n");
    let headline = "";
    const points = [];
    const extraProse = [];
    let meaningfulLines = 0;
    let inFence = false;
    for (const raw of lines) {
      const t = raw.trim();
      if (/^```/.test(t)) { inFence = !inFence; continue; }
      if (inFence || !t || /^#{1,6}\s+/.test(t) || /^[-*_]{3,}$/.test(t)) continue;
      meaningfulLines++;
      const bulletM = /^(?:[-*+]|\d+[.)])\s+(.*)$/.exec(t);
      if (bulletM) {
        const clean = bulletM[1].replace(/^>\s*/, "").trim();
        if (!clean) continue;
        if (!headline && points.length === 0) headline = clean;
        else if (points.length < 3) points.push(clean);
        continue;
      }
      const prose = t.replace(/^>\s*/, "").trim();
      if (!prose) continue;
      if (!headline) headline = prose;
      else if (extraProse.length < 2) extraProse.push(prose);
    }
    const items = points.length ? points : extraProse;
    if (!headline && !items.length) return null;
    const shownCount = (headline ? 1 : 0) + items.length;
    const plainOne = typeof stripThreadMarkdownLine === "function"
      ? stripThreadMarkdownLine(headline || items[0] || "")
      : cleanMemInline(headline || items[0] || "");
    return {
      name: dream.name,
      stamp: formatDreamStamp(dream.name),
      headline,
      oneLine: plainOne,
      points: items.slice(0, 3),
      hasMore: meaningfulLines > shownCount || /```|^#{1,6}\s/m.test(dream.text) || dream.text.length > 260,
    };
  }

  const DONE_WEEKDAY_KEYS = ["timer.weekdaySun", "timer.weekdayMon", "timer.weekdayTue", "timer.weekdayWed", "timer.weekdayThu", "timer.weekdayFri", "timer.weekdaySat"];
  const DONE_WEEKDAY_ZH = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];
  const doneWeekday = (idx) => tx(DONE_WEEKDAY_KEYS[idx] || "", DONE_WEEKDAY_ZH[idx] || "");
  function resolveDoneDate(f) {
    if (f?.mod) {
      const d = new Date(f.mod);
      if (!Number.isNaN(d.getTime())) return d;
    }
    const m = String(f?.name || "").match(/(20\d{2})[-_]?(\d{2})[-_]?(\d{2})/);
    if (m) {
      const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
      if (!Number.isNaN(d.getTime())) return d;
    }
    return null;
  }
  function bucketDoneMemoryItems(items, nowDate = new Date()) {
    const now = nowDate instanceof Date && !Number.isNaN(nowDate.getTime()) ? nowDate : new Date();
    const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    const nowY = now.getFullYear();
    const nowM = now.getMonth();
    const map = new Map();
    const list = [];
    for (const item of items || []) {
      const f = item?.f || item;
      const d = resolveDoneDate(f);
      let key = "done:unknown", label = tx("mem.bucketEarlier", "更早"), kind = "month";
      if (d) {
        const y = d.getFullYear(), m = d.getMonth(), day = d.getDate();
        const itemDay = new Date(y, m, day);
        const diffDays = Math.round((todayStart - itemDay) / 86400000);
        if (diffDays < 7) {
          kind = "day";
          key = `done:day:${y}-${pad2(m + 1)}-${pad2(day)}`;
          if (diffDays <= 0) label = tx("mem.bucketToday", "今天");
          else if (diffDays === 1) label = tx("mem.bucketYesterday", "昨天");
          else label = `${pad2(m + 1)}-${pad2(day)} ${doneWeekday(d.getDay())}`;
        } else if (y === nowY && m === nowM) {
          kind = "week";
          const weekIdx = Math.floor((day - 1) / 7) + 1;
          key = `done:week:${y}-${pad2(m + 1)}-w${weekIdx}`;
          label = tx("mem.bucketWeek", "{m} 月第 {w} 周", { y, m: m + 1, w: weekIdx });
        } else {
          kind = "month";
          key = `done:month:${y}-${pad2(m + 1)}`;
          label = tx("mem.bucketMonth", "{y} 年 {m} 月", { y, m: m + 1 });
        }
      }
      let bucket = map.get(key);
      if (!bucket) {
        bucket = { key, label, kind, items: [] };
        map.set(key, bucket);
        list.push(bucket);
      }
      bucket.items.push(item);
    }
    return list;
  }

  let _crewIdxWorkers = null;
  let _crewIdxCache = null;
  function getCrewIndex() {
    const ws = sup.workers || [];
    if (_crewIdxWorkers === ws && _crewIdxCache) return _crewIdxCache;
    const latest = new Map();
    const latestTs = new Map();
    for (const w of ws) {
      if (!w?.name) continue;
      const ts = Date.parse(w.created_at) || 0;
      if (!latest.has(w.name) || ts > (latestTs.get(w.name) || 0)) {
        latest.set(w.name, w);
        latestTs.set(w.name, ts);
      }
    }
    const wordMap = new Map();
    const special = [];
    for (const [name, w] of latest) {
      if (/^[\w-]+$/.test(name)) {
        wordMap.set(name, w);
      } else {
        special.push({ w, re: new RegExp(`(^|[^\\w-])${name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}(?![\\w-])`) });
      }
    }
    _crewIdxWorkers = ws;
    _crewIdxCache = { wordMap, special };
    return _crewIdxCache;
  }

  function renderMemCrewHTML(text) {
    if (!text) return "";
    const { wordMap, special } = getCrewIndex();
    if (!wordMap.size && !special.length) return "";
    const matched = [];
    const seen = new Set();
    if (wordMap.size) {
      const tokens = String(text).match(/[\w-]+/g);
      if (tokens) {
        for (const tok of tokens) {
          if (seen.has(tok)) continue;
          const w = wordMap.get(tok);
          if (w) {
            seen.add(tok);
            matched.push(w);
          }
        }
      }
    }
    for (const sp of special) {
      if (!seen.has(sp.w.name) && sp.re.test(text)) {
        seen.add(sp.w.name);
        matched.push(sp.w);
      }
    }
    if (!matched.length) return "";
    return `<span class="mem-crew">${matched.map((w) => {
      const pane = !w.ended && paneOf(w.name), past = !pane && workerHist(w.name, w.created_at);
      const href = pane ? `#/p/${encodeURIComponent(pane)}` : past ? `#/h/${encodeURIComponent(past.id)}` : `#/w/${encodeURIComponent(w.name)}`;
      const st = workerStatus(w);
      const disp = workerDisplayName(w);
      const lastErr = (st === "error" || st === "retrying") ? effectiveAgentLastError(getAgentByName().get(w.name), w) : "";
      const tip = [w.name, KIND_LABEL[w.kind] || w.kind, STATUS_LABEL[st] || st, lastErr].filter(Boolean).join(" · ");
      return `<a href="${href}" data-open-worker="${esc(w.name)}"${pane ? ` data-pane-id="${esc(pane)}"` : ""}${past ? ` data-hist-id="${esc(past.id)}"` : ""} title="${esc(tip)}"><span class="dot ${esc(st)}"></span>${esc(disp)}</a>`;
    }).join("")}</span>`;
  }

  function cleanMemInline(s) {
    return String(s || "")
      .replace(/\[([^\]\n]+)\]\((?:[^()\n]|\([^()\n]*\))+\)/g, "$1")
      .replace(/`|\*\*|__|~~/g, "")
      .replace(/\s+/g, " ")
      .trim();
  }

  function memTitleFromText(t) {
    const lines = String(t || "").replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n").split("\n");
    for (const raw of lines) {
      const s = raw.trim();
      if (!s) continue;
      const m = /^#{1,2}[ \t]+(.+)$/.exec(s);
      if (!m) return "";
      return cleanMemInline(m[1].replace(/\s+#+\s*$/, ""));
    }
    return "";
  }

  function memFirstLine(t, dflt = "") {
    const lines = String(t || "").replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n").split("\n");
    let inFence = false;
    let stubFallback = "";
    for (const raw of lines) {
      const s = raw.trim();
      if (/^(?:```|~~~)/.test(s)) { inFence = !inFence; continue; }
      if (inFence || !s || /^#/.test(s) || /^[-*_]{3,}$/.test(s)) continue;
      let line = s.replace(/^[>*\-+\s]+/, "").replace(/^\d+[.)]\s+/, "").replace(/^\[[ xX]\]\s*/, "");
      line = cleanMemInline(line);
      if (!line) continue;
      if (/[:：]$/.test(line) && Array.from(line).length <= 24) {
        if (!stubFallback) stubFallback = line;
        continue;
      }
      return line;
    }
    return stubFallback || dflt;
  }

  const memNormKey = (s) => String(s || "").toLowerCase().replace(/\.md$/i, "").replace(/[\s\-_./:：()（）\[\]【】]+/g, "");

  function isRedundantMemTitle(title, label, fileName) {
    const t = String(title || "").trim();
    if (!t) return true;
    const low = t.toLowerCase();
    if (/^(?:instructions from the human|what collie recently told the human\b)/.test(low)) return true;
    const tKey = memNormKey(t);
    if (!tKey) return true;
    const stem = String(label || fileName || "").replace(/^.*\//, "").replace(/\.md$/i, "");
    if (stem && tKey === memNormKey(stem)) return true;
    return false;
  }

  function stripLeadingMemHeading(text) {
    const norm = String(text || "").replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n");
    const lines = norm.split("\n");
    let i = 0;
    while (i < lines.length && !lines[i].trim()) i++;
    if (i >= lines.length) return norm;
    const first = lines[i].trim();
    if (!/^#{1,2}[ \t]+.+$/.test(first)) return norm;
    if (/\]\([^)]+\)/.test(first)) return norm;
    let j = i + 1;
    while (j < lines.length && !lines[j].trim()) j++;
    const rest = lines.slice(j).join("\n");
    return rest.trim() ? rest : norm;
  }

  function memClassifyPath(path, legacy = false) {
    if (legacy) return "legacy";
    const p = String(path || "");
    if (p === "okr.md") return "okr";
    if (p === "instructions.md") return "instructions";
    if (p === "messages.md") return "messages";
    if (p.startsWith("dreams/")) return "dream";
    if (p.startsWith("tasks/done/")) return "done";
    if (p.startsWith("tasks/")) return "task";
    if (p.startsWith("notes/")) return "note";
    return "note";
  }

  function memIsPathEditable(path, legacy = false) {
    const kind = memClassifyPath(path, legacy);
    return kind !== "dream" && kind !== "messages" && kind !== "legacy";
  }

  function memKindLabel(kind, forReader = false) {
    switch (kind) {
      case "okr": return tx("mem.kindOkr", "目标");
      case "instructions": return tx("mem.kindRules", "长期约定");
      case "task": return tx("mem.kindTask", "进行中");
      case "done": return forReader ? tx("mem.kindDone", "已完成归档") : tx("mem.kindDoneShort", "已归档");
      case "note": return tx("mem.kindNote", "笔记");
      case "dream": return forReader ? tx("mem.kindDreamRO", "整理日志 · 只读") : tx("mem.kindDream", "整理日志");
      case "messages": return forReader ? tx("mem.kindMessagesRO", "对话缓存 · 只读") : tx("mem.kindMessages", "对话缓存");
      case "legacy": return forReader ? tx("mem.kindLegacyRO", "旧版记忆 · 只读") : tx("mem.legacyTitle", "旧版记忆");
      default: return tx("mem.kindMemory", "记忆");
    }
  }

  function resolveMemRowTitle(f, kind) {
    if (!f) return "";
    const k = kind || memClassifyPath(f.name, f.legacy);
    if (k === "dream") {
      const base = String(f.name || "").replace(/^dreams\//, "");
      return tx("mem.dreamLogTitle", "整理日志 · {stamp}", { stamp: formatDreamStamp(base) });
    }
    if (k === "messages") return tx("mem.msgFootTitle", "最近对话缓存");
    const rawTitle = (f.title != null && f.title !== "") ? f.title : memTitleFromText(f.text || "");
    if (k === "instructions") {
      return rawTitle && !isRedundantMemTitle(rawTitle, "instructions.md", f.name) ? rawTitle : tx("mem.rulesTitle", "长期约定");
    }
    if (k === "okr") {
      return rawTitle || tx("mem.okrTitle", "目标");
    }
    const baseName = String(f.name || "").split("/").pop() || f.name || "";
    if (rawTitle && !isRedundantMemTitle(rawTitle, baseName, f.name)) {
      return rawTitle;
    }
    return baseName;
  }

  function resolveMemRowSummary(f, kind, noteIdxMap = null) {
    if (!f) return "";
    const k = kind || memClassifyPath(f.name, f.legacy);
    if (k === "dream") {
      const sum = extractDreamSummary(f);
      return sum?.oneLine || cleanMemInline(f.preview || "") || f.name;
    }
    if (k === "note" && noteIdxMap?.has(f.name)) {
      return noteIdxMap.get(f.name);
    }
    const bodyPreview = (f.preview != null && f.preview !== "") ? cleanMemInline(f.preview) : memFirstLine(f.text || "", "");
    return bodyPreview;
  }

  function resolveCachedMemFile(path, kind = "file") {
    const reqPath = kind === "dream" ? (String(path).startsWith("dreams/") ? path : `dreams/${path}`) : String(path || "");
    const isDream = kind === "dream" || reqPath.startsWith("dreams/");
    const dreamName = isDream ? reqPath.replace(/^dreams\//, "") : "";
    const cached = memFileCache.get(reqPath);
    if (isDream) {
      const d = (memData?.dreams || []).find((x) => x.name === dreamName)
        || (memSearchRemote?.dreams || []).find((x) => x.name === dreamName);
      if (cached) return { ...(d || { name: dreamName }), ...cached, name: dreamName, path: reqPath, kind: "dream", summary_only: false };
      return d ? { ...d, path: reqPath, kind: "dream" } : null;
    }
    const f = (memData?.files || []).find((x) => x.name === reqPath)
      || (memDoneState.files || []).find((x) => x.name === reqPath)
      || (memSearchRemote?.files || []).find((x) => x.name === reqPath);
    if (cached) return { ...(f || { name: reqPath }), ...cached, name: reqPath, path: reqPath, kind: memClassifyPath(reqPath, f?.legacy), summary_only: false };
    return f ? { ...f, path: reqPath, kind: memClassifyPath(reqPath, f.legacy) } : null;
  }

  async function ensureMemFileText(path, kind = "file") {
    const reqPath = kind === "dream" ? (String(path).startsWith("dreams/") ? path : `dreams/${path}`) : String(path || "");
    const isDream = kind === "dream" || reqPath.startsWith("dreams/");
    const existing = resolveCachedMemFile(reqPath, isDream ? "dream" : "file");
    if (existing && !existing.summary_only && typeof existing.text === "string" && (existing.text.length > 0 || existing.size === 0)) {
      return existing;
    }
    const res = await api(`/api/super/memory/file?path=${encodeURIComponent(reqPath)}`);
    const f = res?.file;
    if (!f) throw new Error(tx("mem.notFound", "未找到记忆文件"));
    const entry = {
      text: f.text || "",
      size: f.size ?? existing?.size ?? memByteLen(f.text || ""),
      mod: f.mod || existing?.mod,
      title: f.title || existing?.title || memTitleFromText(f.text || ""),
      preview: f.preview || existing?.preview || memFirstLine(f.text || "", ""),
    };
    memFileCache.set(reqPath, entry);
    // Sync back into live data arrays if present
    const targetList = isDream ? (memData?.dreams || []) : [...(memData?.files || []), ...(memDoneState.files || [])];
    const matchName = isDream ? reqPath.replace(/^dreams\//, "") : reqPath;
    for (const item of targetList) {
      if (item && item.name === matchName) {
        item.text = entry.text;
        item.size = entry.size;
        item.mod = entry.mod;
        item.title = entry.title;
        item.preview = entry.preview;
        item.summary_only = false;
      }
    }
    return {
      ...(existing || f),
      ...entry,
      name: isDream ? matchName : (f.name || reqPath),
      path: reqPath,
      kind: isDream ? "dream" : memClassifyPath(reqPath, f.legacy || existing?.legacy),
      legacy: !!(f.legacy || existing?.legacy),
      summary_only: false,
    };
  }

  function renderMemPaperRowHTML(f, kind, noteIdxMap = null) {
    const resolved = memFileCache.get(f.name);
    const fUse = resolved ? { ...f, ...resolved, name: f.name, summary_only: false } : f;
    const title = resolveMemRowTitle(fUse, kind);
    const summary = resolveMemRowSummary(fUse, kind, noteIdxMap);
    const timeStr = memCompactTime(fUse.mod);
    const sel = memSelectedPath === fUse.name ? " is-selected" : "";
    return `<button type="button" class="mem-paper-row${sel}" data-open-path="${esc(fUse.name)}">
      <span class="mem-paper-row-top">
        <span class="mem-paper-row-title">${esc(title)}</span>
        ${timeStr ? `<span class="mem-paper-row-time tnum">${esc(timeStr)}</span>` : ""}
      </span>
      ${summary && summary !== title ? `<span class="mem-paper-row-summary">${esc(summary)}</span>` : ""}
    </button>`;
  }

  function renderDoneListInnerHTML(doneFiles, doneTotal, hasMore) {
    const rowsHtml = doneFiles.map((f) => renderMemPaperRowHTML(f, "done")).join("");
    const moreHtml = hasMore && doneTotal > doneFiles.length
      ? `<div class="mem-more-row"><button type="button" class="mem-btn-ghost mem-more-btn tnum" data-act="mem-done-more">${esc(tx("mem.doneLoadMore", "加载更早归档（已显示 {shown} / {total} 件）", { shown: doneFiles.length, total: doneTotal }))}</button></div>`
      : "";
    return rowsHtml + moreHtml;
  }

  async function loadMoreDoneMemory(detailsEl, { reset = false } = {}) {
    if (memDoneState.loading) return;
    memDoneState.loading = true;
    const container = detailsEl?.querySelector?.(".mem-done-list");
    const moreBtn = container?.querySelector?.('[data-act="mem-done-more"]');
    if (moreBtn) { moreBtn.disabled = true; moreBtn.textContent = tx("common.loading", "加载中…"); }
    else if (reset && container && !memDoneState.files.length) {
      container.innerHTML = `<div class="mem-lazy-hint">${esc(tx("mem.doneLoadingList", "加载归档列表…"))}</div>`;
    }
    const offset = reset ? 0 : memDoneState.files.length;
    try {
      const res = await api(`/api/super/memory/done?offset=${offset}&limit=${MEM_DONE_PAGE}`);
      const batch = Array.isArray(res?.files) ? res.files : [];
      if (reset) {
        memDoneState.files = batch;
      } else {
        const seen = new Set(memDoneState.files.map((x) => x.name));
        for (const f of batch) {
          if (!seen.has(f.name)) {
            seen.add(f.name);
            memDoneState.files.push(f);
          }
        }
      }
      memDoneState.total = Math.max(Number(res?.total) || 0, memDoneState.files.length);
      memDoneState.hasMore = !!res?.has_more;
      memDoneState.loaded = true;
      memDoneState.version = memData?.version || "";
      if (detailsEl?.isConnected && container && view === "auto" && autoTab === "memory" && !memQuery.trim()) {
        detailsEl.removeAttribute("data-done-lazy");
        container.innerHTML = renderDoneListInnerHTML(memDoneState.files, memDoneState.total, memDoneState.hasMore);
      }
    } catch (err) {
      if (container && reset && !memDoneState.files.length) {
        container.innerHTML = `<div class="mem-lazy-hint">${esc(err.message || tx("common.loadFailed", "加载失败"))}</div>`;
      } else {
        toast(err.message || tx("mem.doneLoadFailed", "加载归档失败"), "attn");
      }
    } finally {
      memDoneState.loading = false;
      const btn = detailsEl?.querySelector?.('[data-act="mem-done-more"]');
      if (btn) {
        btn.disabled = false;
        btn.textContent = tx("mem.doneLoadMore", "加载更早归档（已显示 {shown} / {total} 件）", { shown: memDoneState.files.length, total: memDoneState.total });
      }
    }
  }

  function buildRemoteSearchMemoryView(base, remote) {
    return {
      ...base,
      files: remote.files || [],
      dreams: remote.dreams || [],
      done_count: (remote.files || []).filter((f) => f.name.startsWith("tasks/done/")).length,
      _searchTotalFiles: remote.totalFiles,
      _searchTotalHits: remote.totalHits,
      _searchTruncated: remote.truncated,
    };
  }

  function renderMemoryHTML(r, query = "") {
    const files = r?.files || [];
    const dreams = r?.dreams || [];
    const terms = memQueryTerms(query);
    const searching = terms.length > 0;
    const by = (fn) => files.filter(fn);

    const okrFile = files.find((f) => f.name === "okr.md" && !f.legacy) || null;
    const insFile = files.find((f) => f.name === "instructions.md" && !f.legacy) || null;
    const msgFile = files.find((f) => f.name === "messages.md" && !f.legacy) || null;
    const noteIndexFile = files.find((f) => f.name === "notes/index.md" && !f.legacy) || null;
    const noteIdxMap = parseNotesIndexMap(
      (memFileCache.get("notes/index.md")?.text ?? noteIndexFile?.text) || ""
    );

    const activeTasks = by((f) => !f.legacy && /^tasks\/[^/]+\.md$/.test(f.name))
      .sort((a, b) => new Date(b.mod || 0) - new Date(a.mod || 0));
    let doneTasks = by((f) => !f.legacy && f.name.startsWith("tasks/done/"))
      .sort((a, b) => new Date(b.mod || 0) - new Date(a.mod || 0));
    const usingLazyDone = !searching && !doneTasks.length && r === memData && memDoneState.loaded && memDoneState.files.length > 0;
    if (usingLazyDone) doneTasks = memDoneState.files;
    const doneTotal = Math.max(doneTasks.length, Number(r?.done_count) || 0, usingLazyDone ? memDoneState.total : 0);

    const allNotes = by((f) => !f.legacy && f.name.startsWith("notes/"))
      .sort((a, b) => new Date(b.mod || 0) - new Date(a.mod || 0) || a.name.localeCompare(b.name));
    const topicNotes = allNotes.filter((f) => f.name !== "notes/index.md");
    const extraFiles = by((f) => !f.legacy && f.name !== "okr.md" && f.name !== "instructions.md" && f.name !== "messages.md" && !f.name.startsWith("tasks/") && !f.name.startsWith("notes/"));
    const displayNotes = topicNotes.length ? [...topicNotes, ...extraFiles] : [...allNotes, ...extraFiles];
    const legacyFiles = by((f) => f.legacy);

    const msgBytes = r?.messages ?? (msgFile ? msgFile.size || 0 : 0);
    const upFront = r?.up_front ?? Math.max(0, (r?.loaded || 0) - msgBytes);
    const budget = r?.budget || (10 << 10);
    const overBudget = upFront > budget;

    if (searching) {
      let matchedFiles = 0;
      let totalHits = 0;
      const matches = [];
      const pushFile = (f) => {
        const cached = memFileCache.get(f.name);
        const fUse = cached ? { ...f, ...cached, name: f.name, summary_only: false } : f;
        const kind = memClassifyPath(fUse.name, fUse.legacy);
        const title = resolveMemRowTitle(fUse, kind);
        const summary = resolveMemRowSummary(fUse, kind, noteIdxMap);
        const hayBody = [fUse.text || "", fUse.title || "", fUse.preview || "", summary || ""].filter(Boolean).join("\n");
        const hit = matchMemoryItem(title, fUse.name, hayBody, terms);
        if (!hit.matched) return;
        matchedFiles++;
        totalHits += hit.hits;
        const snippet = buildMemorySnippetPlain(fUse.text || summary || "", terms) || summary;
        matches.push({
          path: fUse.name,
          kind,
          title,
          time: memCompactTime(fUse.mod),
          snippet,
        });
      };

      if (okrFile) pushFile(okrFile);
      for (const f of activeTasks) pushFile(f);
      if (insFile) pushFile(insFile);
      for (const f of allNotes) pushFile(f);
      for (const f of extraFiles) pushFile(f);
      for (const d of dreams) {
        const path = `dreams/${d.name}`;
        const cached = memFileCache.get(path);
        const dUse = cached ? { ...d, ...cached, name: d.name, summary_only: false } : d;
        const title = resolveMemRowTitle(dUse, "dream");
        const summary = resolveMemRowSummary(dUse, "dream");
        const hayBody = [dUse.text || "", dUse.preview || "", summary || ""].filter(Boolean).join("\n");
        const hit = matchMemoryItem(title, path, hayBody, terms);
        if (!hit.matched) continue;
        matchedFiles++;
        totalHits += hit.hits;
        const snippet = buildMemorySnippetPlain(dUse.text || summary || "", terms) || summary;
        matches.push({
          path,
          kind: "dream",
          title,
          time: formatDreamShortStamp(dUse.name),
          snippet,
        });
      }
      for (const f of doneTasks) pushFile(f);
      if (msgFile) pushFile(msgFile);
      for (const f of legacyFiles) pushFile(f);

      const finalCount = typeof r?._searchTotalFiles === "number" ? r._searchTotalFiles : matchedFiles;
      const finalHits = typeof r?._searchTotalHits === "number" ? r._searchTotalHits : totalHits;
      if (!matches.length) {
        return {
          html: `<div class="mem-empty-state">
            <strong>${esc(tx("mem.searchEmptyTitle", "未找到包含「{q}」的记忆", { q: query.trim() }))}</strong>
            <span>${esc(tx("mem.searchEmptyMinimalSub", "换个关键词试试，支持检索目标、进行中、约定、笔记与整理日志。"))}</span>
            <button type="button" class="mem-btn-quiet sm" data-act="mem-search-clear">${esc(tx("mem.searchClear", "清空搜索"))}</button>
          </div>`,
          matchedFiles: finalCount,
          totalHits: finalHits,
          truncated: !!r?._searchTruncated,
          searching: true,
          overBudget,
          upFront,
          budget,
        };
      }

      const html = `<section class="mem-sec" aria-label="${esc(tx("mem.searchResultsTitle", "搜索结果"))}">
        <div class="mem-sec-head">
          <div class="mem-sec-head-l">
            <h2 class="mem-sec-title">${esc(tx("mem.searchResultsTitle", "搜索结果"))}</h2>
            <span class="mem-sec-cnt tnum">${finalCount}</span>
          </div>
          <button type="button" class="mem-sec-act" data-act="mem-search-clear">${esc(tx("mem.searchClearShort", "清空"))}</button>
        </div>
        <div class="mem-paper-list">
          ${matches.map((m) => `
            <button type="button" class="mem-paper-row${memSelectedPath === m.path ? " is-selected" : ""}" data-open-path="${esc(m.path)}">
              <span class="mem-paper-row-top">
                <span class="mem-paper-row-title"><span class="mem-search-kind">${esc(memKindLabel(m.kind, false))}</span>${esc(m.title)}</span>
                ${m.time ? `<span class="mem-paper-row-time tnum">${esc(m.time)}</span>` : ""}
              </span>
              ${m.snippet ? `<span class="mem-paper-row-summary">${esc(m.snippet)}</span>` : ""}
            </button>`).join("")}
        </div>
      </section>`;

      return {
        html,
        matchedFiles: finalCount,
        totalHits: finalHits,
        truncated: !!r?._searchTruncated,
        searching: true,
        overBudget,
        upFront,
        budget,
      };
    }

    // ── Idle Single-Page Four-Section Paper Stream ──
    const sections = [];

    // Section 1: 目标 (okr.md) — shown cleanly when okr.md exists
    if (okrFile) {
      const okrText = (memFileCache.get("okr.md")?.text ?? okrFile.text) || "";
      const okrItems = parseOkrSummary(okrText);
      const okrSelected = memSelectedPath === "okr.md" ? " is-selected" : "";
      sections.push(`<section class="mem-sec" aria-label="${esc(tx("mem.okrTitle", "目标"))}">
        <div class="mem-sec-head">
          <div class="mem-sec-head-l">
            <h2 class="mem-sec-title">${esc(tx("mem.okrTitle", "目标"))}</h2>
            <span class="mem-sec-file">okr.md</span>
          </div>
          <button type="button" class="mem-sec-act" data-open-path="okr.md" data-open-edit="1">${esc(tx("common.edit", "编辑"))}</button>
        </div>
        <div class="mem-okr-stream${okrSelected}">
          ${okrItems.length ? okrItems.map((o) => `
            <button type="button" class="mem-okr-entry" data-open-path="okr.md">
              <span class="mem-okr-goal">${esc(o.title)}</span>
              ${(o.focus || o.fallback) ? `<span class="mem-okr-focus"><span class="mem-okr-focus-k">${esc(o.focus ? tx("mem.okrFocusPrefix", "焦点：") : tx("mem.okrRecentPrefix", "近况："))}</span>${esc(o.focus || o.fallback)}</span>` : ""}
            </button>`).join("") : `
            <button type="button" class="mem-okr-entry" data-open-path="okr.md">
              <span class="mem-okr-goal">${esc(resolveMemRowSummary(okrFile, "okr") || tx("mem.okrEmptyHint", "点击查看或编辑目标文档"))}</span>
            </button>`}
        </div>
      </section>`);
    }

    // Section 2: 进行中 (tasks/) + light collapsible archive (tasks/done/)
    const hasMoreDone = usingLazyDone ? memDoneState.hasMore : (doneTotal > doneTasks.length);
    const lazyDone = doneTotal > 0 && doneTasks.length === 0;
    const doneFoldHtml = doneTotal > 0 ? `<details class="mem-quiet-fold mem-done" id="mem-done-fold" data-path="tasks/done/" data-mem-key="group:done"${lazyDone ? ' data-done-lazy="1"' : ""}${memDoneFoldOpen ? " open" : ""}>
      <summary class="tnum">${esc(tx("mem.archivedSummary", "已完成归档 ({n})", { n: doneTotal }))}</summary>
      <div class="mem-quiet-fold-body mem-done-list mem-paper-list">
        ${lazyDone ? `<div class="mem-lazy-hint">${esc(tx("mem.doneLazyHint", "展开后按时间分组加载归档…"))}</div>` : renderDoneListInnerHTML(doneTasks, doneTotal, hasMoreDone)}
      </div>
    </details>` : "";

    sections.push(`<section class="mem-sec" aria-label="${esc(tx("mem.activeTitle", "进行中"))}">
      <div class="mem-sec-head">
        <div class="mem-sec-head-l">
          <h2 class="mem-sec-title">${esc(tx("mem.activeTitle", "进行中"))}</h2>
          <span class="mem-sec-cnt tnum">${activeTasks.length}</span>
          <span class="mem-sec-file">tasks/</span>
        </div>
      </div>
      <div class="mem-paper-list">
        ${activeTasks.length ? activeTasks.map((f) => renderMemPaperRowHTML(f, "task")).join("") : `<div class="mem-row-empty">${esc(tx("mem.tasksEmpty", "没有进行中的事"))}</div>`}
      </div>
      ${doneFoldHtml}
    </section>`);

    // Section 3: 长期约定 (instructions.md) — unwrapped plain scannable list
    const insText = (memFileCache.get("instructions.md")?.text ?? insFile?.text) || "";
    const parsedIns = parseInstructions(insText);
    const allRules = [...parsedIns.explicit, ...parsedIns.inferred].sort((a, b) => a.startLine - b.startLine);
    const insSelected = memSelectedPath === "instructions.md" ? " is-selected" : "";
    const rulesEmptyText = parsedIns.extraBlocks.length
      ? memFirstLine(parsedIns.extraBlocks[0], tx("mem.rulesEmptyHint", "暂无约定，点击编辑 Markdown 添加"))
      : tx("mem.rulesEmptyHint", "暂无约定，点击编辑 Markdown 添加");
    sections.push(`<section class="mem-sec" aria-label="${esc(tx("mem.rulesTitle", "长期约定"))}">
      <div class="mem-sec-head">
        <div class="mem-sec-head-l">
          <h2 class="mem-sec-title">${esc(tx("mem.rulesTitle", "长期约定"))}</h2>
          <span class="mem-sec-file">instructions.md</span>
        </div>
        <button type="button" class="mem-sec-act" data-open-path="instructions.md" data-open-edit="1">${esc(tx("common.edit", "编辑"))}</button>
      </div>
      <button type="button" class="mem-rules-paper${insSelected}" data-open-path="instructions.md" aria-label="${esc(tx("mem.rulesOpenAria", "打开长期约定文档"))}">
        ${allRules.length ? allRules.map((rule) => `
          <span class="mem-rule-line">
            <span class="mem-rule-dash" aria-hidden="true">·</span>
            <span class="mem-rule-text">${formatInlineMemMd(rule.text)}${rule.inferred ? `<span class="mem-rule-inferred">${esc(tx("mem.rulesInferredNote", "（自动提炼）"))}</span>` : ""}</span>
          </span>`).join("") : `
          <span class="mem-rule-line"><span class="mem-rule-text is-muted">${esc(rulesEmptyText)}</span></span>`}
      </button>
    </section>`);

    // Section 4: 笔记与归档 (notes/ + dreams/)
    const indexActHtml = noteIndexFile && topicNotes.length
      ? `<button type="button" class="mem-sec-act" data-open-path="notes/index.md">${esc(tx("mem.notesIndexAct", "索引"))}</button>`
      : "";
    sections.push(`<section class="mem-sec" aria-label="${esc(tx("mem.notesArchiveTitle", "笔记与归档"))}">
      <div class="mem-sec-head">
        <div class="mem-sec-head-l">
          <h2 class="mem-sec-title">${esc(tx("mem.notesArchiveTitle", "笔记与归档"))}</h2>
          <span class="mem-sec-file">notes/ · dreams/</span>
        </div>
        ${indexActHtml}
      </div>
      <div class="mem-paper-list">
        ${displayNotes.length ? displayNotes.map((f) => renderMemPaperRowHTML(f, "note", noteIdxMap)).join("") : `<div class="mem-row-empty">${esc(tx("mem.notesEmpty", "暂无笔记"))}</div>`}
      </div>
      <div class="mem-sub-head">
        <span class="mem-sub-head-title">${esc(tx("mem.logsTitle", "整理日志"))}</span>
        <span class="mem-sec-file">dreams/</span>
      </div>
      <div class="mem-dream-list">
        ${dreams.length ? dreams.map((d) => {
          const dPath = `dreams/${d.name}`;
          const dSum = resolveMemRowSummary(d, "dream");
          return `<button type="button" class="mem-dream-row${memSelectedPath === dPath ? " is-selected" : ""}" data-open-path="${esc(dPath)}">
            <span class="mem-dream-time tnum">${esc(formatDreamShortStamp(d.name))}</span>
            <span class="mem-dream-summary">${esc(dSum)}</span>
          </button>`;
        }).join("") : `<div class="mem-row-empty">${esc(tx("mem.logsEmpty", "暂无整理日志"))}</div>`}
      </div>
    </section>`);

    // Rare legacy memory files (read-only until migrated)
    if (legacyFiles.length) {
      sections.push(`<section class="mem-sec" aria-label="${esc(tx("mem.legacyTitle", "旧版记忆"))}">
        <div class="mem-sec-head">
          <div class="mem-sec-head-l">
            <h2 class="mem-sec-title">${esc(tx("mem.legacyTitle", "旧版记忆"))}</h2>
            <span class="mem-sec-cnt">${esc(tx("mem.legacyNote", "等下次做梦或换会话时拆进 memory/"))}</span>
          </div>
        </div>
        <div class="mem-paper-list">
          ${legacyFiles.map((f) => renderMemPaperRowHTML(f, "legacy")).join("")}
        </div>
      </section>`);
    }

    // Bottom Read-Only Collapsible Footnote (messages.md)
    if (msgFile) {
      const msgText = (memFileCache.get("messages.md")?.text ?? msgFile.text) || "";
      const msgLines = parseMessagesLines(msgText);
      sections.push(`<footer class="mem-msg-footnote" aria-label="${esc(tx("mem.msgFootTitle", "最近对话缓存"))}">
        <details class="mem-quiet-fold" id="mem-msg-fold" data-mem-key="group:messages"${memMsgFoldOpen ? " open" : ""}>
          <summary>${tx("mem.msgFootSummaryHtml", "最近对话缓存 · <code>messages.md</code>（只读）")}</summary>
          ${msgLines.length
            ? `<ul class="mem-msg-foot-list">${msgLines.map((l) => `<li>${esc(l)}</li>`).join("")}</ul>`
            : `<div class="mem-row-empty">${esc(tx("mem.msgFootEmpty", "暂无近期对话缓存"))}</div>`}
          <button type="button" class="mem-msg-foot-open" data-open-path="messages.md">${esc(tx("mem.msgFootOpen", "在阅读栏查看原文"))}</button>
        </details>
      </footer>`);
    }

    return {
      html: sections.join(""),
      matchedFiles: 0,
      totalHits: 0,
      truncated: false,
      searching: false,
      overBudget,
      upFront,
      budget,
    };
  }
  function memoryHTML(r, query = "") {
    return renderMemoryHTML(r, query).html;
  }

  // ── Paper Reader & Markdown Light Editor (Desktop 1px Split & Mobile <dialog>) ──
  function isNarrowMemoryReader() {
    const shell = $("#mem-shell");
    const w = shell?.clientWidth || shell?.getBoundingClientRect?.().width || window.innerWidth || 1280;
    return w <= 900;
  }

  function syncMemStreamSelection() {
    const stream = $("#mem-stream");
    if (!stream?.querySelectorAll) return;
    for (const el of stream.querySelectorAll("[data-open-path], .mem-okr-stream")) {
      if (el.classList.contains("mem-okr-stream")) {
        el.classList.toggle("is-selected", memSelectedPath === "okr.md");
      } else if (!el.classList.contains("mem-sec-act") && !el.classList.contains("mem-okr-entry") && !el.classList.contains("mem-msg-foot-open")) {
        el.classList.toggle("is-selected", el.dataset?.openPath === memSelectedPath);
      }
    }
  }

  async function closeMemReaderDialogAnimated(dlg) {
    if (!dlg || !dlg.open || dlg.hasAttribute("data-closing")) return;
    const canNativeExit = typeof supportsTopLayerExit === "function" && supportsTopLayerExit();
    if (!canNativeExit) {
      dlg.setAttribute("data-closing", "");
      const anims = typeof dlg.getAnimations === "function" ? dlg.getAnimations({ subtree: true }) : [];
      if (anims.length) {
        await Promise.race([
          Promise.allSettled(anims.map((a) => a.finished)),
          new Promise((r) => setTimeout(r, 260)),
        ]);
      }
      if (!dlg.hasAttribute("data-closing")) return;
      dlg.removeAttribute("data-closing");
    }
    if (dlg.open) dlg.close();
  }

  function bindMemReaderDialogEvents() {
    if (memReaderDialogBound) return;
    const dlg = $("#mem-reader-dialog");
    const card = $("#mem-reader-dialog-inner");
    if (!dlg || !card) return;
    memReaderDialogBound = true;

    dlg.addEventListener("cancel", (e) => {
      if (memEditing) {
        e.preventDefault();
        memEditing = false;
        renderMemoryReader();
        return;
      }
      const canNativeExit = typeof supportsTopLayerExit === "function" && supportsTopLayerExit();
      if (!canNativeExit) {
        e.preventDefault();
        closeMemReaderDialogAnimated(dlg);
      }
    });
    dlg.addEventListener("close", () => {
      dlg.returnValue = "";
      dlg.removeAttribute("data-closing");
      if (memDialogSyncing) return;
      if (memSelectedPath) {
        memSelectedPath = null;
        memEditing = false;
        syncMemStreamSelection();
      }
    });

    // Mandatory fallback for browsers without <dialog closedby="any"> (Safari/WebKit)
    if (typeof HTMLDialogElement === "undefined" || !("closedBy" in HTMLDialogElement.prototype)) {
      let pressedOutside = false;
      const isOutsideCard = (ev) => {
        const rect = card.getBoundingClientRect();
        return ev.clientX < rect.left || ev.clientX > rect.right || ev.clientY < rect.top || ev.clientY > rect.bottom;
      };
      dlg.addEventListener("pointerdown", (ev) => {
        pressedOutside = ev.target === dlg && isOutsideCard(ev);
      });
      dlg.addEventListener("pointerup", (ev) => {
        if (pressedOutside && isOutsideCard(ev)) {
          if (memEditing) {
            memEditing = false;
            renderMemoryReader();
          } else {
            closeMemReaderDialogAnimated(dlg);
          }
        }
        pressedOutside = false;
      });
    }

    // Smooth 60 FPS pull-to-dismiss on mobile touch devices
    const dragZone = $("#mem-reader-drag-zone");
    const dlgBody = $("#mem-reader-dlg-body");
    if (typeof bindDrawerSheetDrag === "function" && dragZone) {
      bindDrawerSheetDrag(
        dlg,
        null,
        [dragZone],
        () => !!dlg.open && !dlg.hasAttribute("data-closing") && !memEditing,
        () => { closeMemReaderDialogAnimated(dlg); },
        {
          scrollAreas: dlgBody ? [dlgBody] : [],
          isSheetMode: () => isNarrowMemoryReader(),
          isDialog: true,
          handleClickCloses: false,
          slideOutOnDismiss: true,
          fadeRatio: 0.65,
          fadeMin: 200,
        },
      );
    }

    // Delegated actions & editor submission inside top-level mobile dialog
    dlg.addEventListener("click", (e) => {
      const wkLink = e.target.closest?.('.mem-crew a, a[data-open-worker], a[href^="#/w/"], a[href^="#/p/"], a[href^="#/h/"]');
      if (wkLink) {
        closeMemoryReader({ silent: true });
        if (typeof openWorkerFromLink === "function") openWorkerFromLink(wkLink, e, "", { allowAnyView: true });
        return;
      }
      const btn = e.target.closest?.("button[data-act]");
      if (!btn) return;
      handleMemoryReaderAction(btn.dataset.act);
    });
    dlg.addEventListener("submit", (e) => {
      const form = e.target;
      if (form?.id === "mem-reader-edit-form" || form?.classList?.contains("mem-edit")) {
        e.preventDefault();
        const path = form.dataset?.path || memSelectedPath;
        const ta = form.querySelector?.("textarea");
        if (path && ta) saveMemoryReader(path, ta.value, form);
      }
    });
  }

  function buildMemReaderParts(file, isMobileSheet, opts = {}) {
    const path = file?.path || memSelectedPath || "";
    const kind = file?.kind || memClassifyPath(path, file?.legacy);
    const editable = memIsPathEditable(path, file?.legacy);
    const title = file ? resolveMemRowTitle(file, kind) : (path.split("/").pop() || path);
    const kindLabel = memKindLabel(kind, true);
    const loading = !!opts.loading;
    const errorMsg = opts.error || "";
    const textVal = opts.draftText !== undefined ? opts.draftText : (file?.text || "");
    const bytes = memByteLen(textVal);

    const sheetTop = isMobileSheet ? `
      <div class="mem-sheet-back-row">
        <button type="button" class="mem-btn-ghost" data-act="mem-close-reader" style="margin-left:-8px;">${esc(tx("mem.readerBack", "← 返回"))}</button>
        <div class="mem-reader-acts">
          ${editable && !memEditing && !loading ? `<button type="button" class="mem-btn-quiet sm" data-act="mem-start-edit">${esc(tx("common.edit", "编辑"))}</button>` : ""}
        </div>
      </div>` : "";

    const desktopActs = !isMobileSheet ? `
      <div class="mem-reader-acts">
        ${editable && !memEditing && !loading ? `<button type="button" class="mem-btn-quiet sm" data-act="mem-start-edit">${esc(tx("common.edit", "编辑"))}</button>` : ""}
        <button type="button" class="mem-btn-ghost" data-act="mem-close-reader" title="${esc(tx("common.closeEsc", "关闭 (Esc)"))}" aria-label="${esc(tx("mem.readerCloseAria", "关闭阅读栏"))}">✕</button>
      </div>` : "";

    const headHtml = `${sheetTop}
      <div class="mem-reader-head">
        <div class="mem-reader-head-meta">
          <div class="mem-reader-kicker"><span>${esc(kindLabel)}</span><span>·</span><code>${esc(path)}</code></div>
          <h2 class="mem-reader-title"${isMobileSheet ? ' id="mem-dlg-title" tabindex="-1"' : ""}>${esc(title)}</h2>
        </div>
        ${desktopActs}
      </div>`;

    let bodyHtml = "";
    if (loading) {
      bodyHtml = `<div class="mem-lazy-hint">${esc(tx("mem.loadingBody", "加载正文…"))}</div>`;
    } else if (errorMsg) {
      bodyHtml = `<div class="mem-lazy-hint">${esc(errorMsg)}</div>`;
    } else if (memEditing && editable) {
      const sizeHint = isMobileSheet ? kb(bytes) : tx("mem.editorSaveShortcut", "{size} · ⌘S 保存", { size: kb(bytes) });
      bodyHtml = `<form class="mem-editor-wrap mem-edit" id="mem-reader-edit-form" data-path="${esc(path)}">
        <textarea class="mem-editor-ta mem-scroll-y" name="text" spellcheck="false" aria-label="${esc(tx("mem.editorBodyAria", "Markdown 正文"))}">${esc(textVal)}</textarea>
        <div class="mem-editor-bar">
          <span class="tnum" id="mem-editor-live-size">${esc(sizeHint)}</span>
          <div class="mem-editor-bar-acts">
            <button type="button" class="mem-btn-ghost" data-act="mem-cancel-edit">${esc(tx("common.cancel", "取消"))}</button>
            <button type="submit" class="mem-btn-primary">${esc(tx("common.save", "保存"))}</button>
          </div>
        </div>
      </form>`;
    } else {
      const rawTitle = (file?.title != null && file.title !== "") ? file.title : memTitleFromText(textVal);
      const shouldStripH1 = kind !== "dream" && kind !== "messages" && rawTitle && rawTitle === title;
      const mdSrc = shouldStripH1 ? stripLeadingMemHeading(textVal) : textVal;
      bodyHtml = `<div class="mem-reader-prose mem-body msg assistant" data-view>${md(mdSrc)}</div>`;
    }

    const crewHtml = !loading && !memEditing && (kind === "task" || kind === "done") ? renderMemCrewHTML(textVal) : "";
    const modTime = file?.mod ? dayTime(file.mod) : "";
    const footHtml = !memEditing && !loading ? `
      <div class="mem-reader-foot">
        <div class="mem-reader-foot-l">
          ${crewHtml}
          ${modTime ? `<span class="tnum">${esc(tx("mem.updatedAt", "{time} 更新", { time: modTime }))}</span>` : ""}
        </div>
        ${editable
          ? `<button type="button" class="mem-btn-ghost" data-act="mem-start-edit">${esc(tx("mem.readerEditMd", "编辑 Markdown"))}</button>`
          : `<span>${esc(tx("mem.readerReadOnly", "只读"))}</span>`}
      </div>` : "";

    return { headHtml, bodyHtml, footHtml };
  }

  function renderMemReaderInnerHTML(file, isMobileSheet, opts = {}) {
    const parts = buildMemReaderParts(file, isMobileSheet, opts);
    return `${parts.headHtml}<div class="mem-reader-body mem-scroll-y">${parts.bodyHtml}</div>${parts.footHtml}`;
  }

  function wireMemReaderSurface(container, isMobileSheet) {
    if (!container) return;
    const prose = container.querySelector?.(".mem-reader-prose");
    if (prose) {
      hydrateRichContent(prose);
      observeRichVisuals(prose);
    }
    const ta = container.querySelector?.("textarea.mem-editor-ta");
    if (ta) {
      ta.focus?.();
      ta.addEventListener("input", () => {
        const live = container.querySelector?.("#mem-editor-live-size");
        if (live) {
          const s = kb(memByteLen(ta.value));
          live.textContent = isMobileSheet ? s : tx("mem.editorSaveShortcut", "{size} · ⌘S 保存", { size: s });
        }
      });
      ta.addEventListener("keydown", (e) => {
        if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
          e.preventDefault();
          const form = ta.closest?.("form");
          const path = form?.dataset?.path || memSelectedPath;
          if (path) saveMemoryReader(path, ta.value, form);
        }
      });
    }
  }

  function renderMemoryReader(opts = {}) {
    const shell = $("#mem-shell");
    const pane = $("#mem-reader-pane");
    const dlg = $("#mem-reader-dialog");
    const dlgInner = $("#mem-reader-dialog-inner");
    if (!shell || !pane) return;

    if (!memSelectedPath) {
      shell.classList.remove("has-reader");
      pane.innerHTML = "";
      if (dlg?.open) closeMemReaderDialogAnimated(dlg);
      return;
    }

    // Preserve active draft when resizing across the 900px split/sheet boundary
    let draftText = opts.draftText;
    if (draftText === undefined && memEditing) {
      const existingTa = pane.querySelector?.("textarea.mem-editor-ta") || dlgInner?.querySelector?.("textarea.mem-editor-ta");
      if (existingTa) draftText = existingTa.value;
    }

    const isDream = memSelectedPath.startsWith("dreams/");
    const file = opts.file || resolveCachedMemFile(memSelectedPath, isDream ? "dream" : "file");
    const narrow = isNarrowMemoryReader();

    if (narrow && dlg && dlgInner) {
      bindMemReaderDialogEvents();
      shell.classList.remove("has-reader");
      pane.innerHTML = "";
      const dlgHead = $("#mem-reader-dlg-head");
      const dlgBody = $("#mem-reader-dlg-body");
      const dlgFoot = $("#mem-reader-dlg-foot");
      if (dlgHead && dlgBody && dlgFoot) {
        const parts = buildMemReaderParts(file, true, { ...opts, draftText });
        dlgHead.innerHTML = parts.headHtml;
        dlgBody.innerHTML = parts.bodyHtml;
        dlgBody.scrollTop = 0;
        dlgFoot.innerHTML = parts.footHtml;
      } else {
        dlgInner.innerHTML = renderMemReaderInnerHTML(file, true, { ...opts, draftText });
      }
      if (!dlg.open) {
        dlg.removeAttribute("data-closing");
        dlg.showModal?.();
      }
      if (!memEditing) {
        const heading = dlgInner.querySelector?.("#mem-dlg-title");
        if (heading) heading.focus?.({ preventScroll: true });
      }
      wireMemReaderSurface(dlgInner, true);
    } else {
      if (dlg?.open) {
        memDialogSyncing = true;
        try { dlg.close(); } finally { memDialogSyncing = false; }
      }
      shell.classList.add("has-reader");
      pane.innerHTML = renderMemReaderInnerHTML(file, false, { ...opts, draftText });
      wireMemReaderSurface(pane, false);
    }

    const terms = memQueryTerms(memQuery);
    if (terms.length && !memEditing) {
      const activeProse = narrow ? dlgInner?.querySelector?.(".mem-reader-prose") : pane.querySelector?.(".mem-reader-prose");
      applyMemoryHighlights([$("#mem-stream"), activeProse], terms);
    }
  }

  async function openMemoryReader(path, { edit = false } = {}) {
    if (!path) return;
    const isDream = String(path).startsWith("dreams/");
    const editable = memIsPathEditable(path);
    const wantEdit = !!(edit && editable);
    memSelectedPath = path;
    syncMemStreamSelection();

    const cached = resolveCachedMemFile(path, isDream ? "dream" : "file");
    const hasBody = cached && !cached.summary_only && typeof cached.text === "string" && (cached.text.length > 0 || cached.size === 0);
    if (hasBody) {
      memEditing = wantEdit;
      renderMemoryReader({ file: cached });
      return;
    }

    // Create new file (e.g. clicking Edit on missing okr.md / instructions.md)
    if (!cached && wantEdit) {
      memEditing = true;
      renderMemoryReader({ file: { name: path, path, kind: memClassifyPath(path), text: "", size: 0 } });
      return;
    }

    const seq = ++memReaderLoadSeq;
    memEditing = false;
    renderMemoryReader({ file: cached, loading: true });
    try {
      const loaded = await ensureMemFileText(path, isDream ? "dream" : "file");
      if (seq !== memReaderLoadSeq || memSelectedPath !== path) return;
      memEditing = wantEdit && memIsPathEditable(path, loaded.legacy);
      renderMemoryReader({ file: loaded });
    } catch (err) {
      if (seq !== memReaderLoadSeq || memSelectedPath !== path) return;
      renderMemoryReader({ file: cached, error: err.message || tx("common.loadFailed", "加载失败") });
    }
  }

  function closeMemoryReader({ silent = false } = {}) {
    memReaderLoadSeq++;
    memSelectedPath = null;
    memEditing = false;
    const shell = $("#mem-shell");
    const pane = $("#mem-reader-pane");
    const dlg = $("#mem-reader-dialog");
    if (shell) shell.classList.remove("has-reader");
    if (pane) pane.innerHTML = "";
    if (dlg?.open) {
      if (silent) {
        memDialogSyncing = true;
        try { dlg.close(); } finally { memDialogSyncing = false; }
      } else {
        closeMemReaderDialogAnimated(dlg);
      }
    }
    syncMemStreamSelection();
  }

  function handleMemoryReaderAction(act) {
    if (act === "mem-start-edit") {
      if (!memSelectedPath || !memIsPathEditable(memSelectedPath)) return;
      openMemoryReader(memSelectedPath, { edit: true });
    } else if (act === "mem-cancel-edit") {
      memEditing = false;
      renderMemoryReader();
    } else if (act === "mem-close-reader") {
      closeMemoryReader();
    }
  }

  async function saveMemoryReader(path, nextText, formEl = null) {
    if (!path || memSaving) return;
    memSaving = true;
    const subBtn = formEl?.querySelector?.('button[type="submit"]');
    if (subBtn) subBtn.disabled = true;
    try {
      await api("/api/super/memory", { body: { path, text: nextText } });
      const nowIso = new Date().toISOString();
      const entry = {
        text: nextText,
        size: memByteLen(nextText),
        mod: nowIso,
        title: memTitleFromText(nextText),
        preview: memFirstLine(nextText, ""),
      };
      memFileCache.set(path, entry);
      if (memData?.files) {
        const hit = memData.files.find((x) => x.name === path);
        if (hit) {
          Object.assign(hit, entry, { summary_only: false });
        } else {
          memData.files.push({ name: path, ...entry, summary_only: false });
        }
      }
      memEditing = false;
      const body = $("#auto-body");
      if (body) body._memSig = "";
      toast(tx("mem.savedFile", "已保存 {path}", { path }));
      if (body && memData && view === "auto" && autoTab === "memory") {
        renderMemoryView(body, memQuery.trim() && memSearchRemote ? buildRemoteSearchMemoryView(memData, memSearchRemote) : memData, { preserveScroll: true });
      }
      loadAuto();
    } catch (err) {
      toast(err.message || tx("mem.saveFailed", "保存失败"), "attn");
    } finally {
      memSaving = false;
      if (subBtn) subBtn.disabled = false;
    }
  }

  function ensureMemoryShell(body) {
    let shell = body.querySelector?.("#mem-shell");
    let stream = body.querySelector?.("#mem-stream");
    if (!shell || !stream) {
      body.innerHTML = `<section class="mem-shell" id="mem-shell" aria-label="${esc(tx("auto.tab.memory", "记忆"))}">
        <div class="mem-toolbar-wrap">
          <div class="mem-toolbar-inner">
            <div class="mem-bar">
              <div class="mem-search" role="search">
                <label for="mem-search-input" class="visually-hidden" data-i18n="mem.searchAria">${esc(tx("mem.searchAria", "搜索记忆"))}</label>
                <svg class="mem-search-ico" viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="M20 20l-3.5-3.5"/></svg>
                <input id="mem-search-input" class="mem-search-input" type="search" data-i18n-placeholder="mem.searchShortPlaceholder" placeholder="${esc(tx("mem.searchShortPlaceholder", "搜索记忆…"))}" autocomplete="off" spellcheck="false" value="${esc(memQuery)}">
                <span id="mem-search-meta" class="mem-search-meta tnum" aria-live="polite" hidden></span>
                <kbd class="mem-search-kbd" id="mem-search-kbd">/</kbd>
                <button type="button" id="mem-search-clear" class="mem-search-clear" data-act="mem-search-clear" data-i18n-aria="mem.searchClear" data-i18n-title="mem.searchClear" aria-label="${esc(tx("mem.searchClear", "清空搜索"))}" title="${esc(tx("mem.searchClear", "清空搜索"))}"${memQuery ? "" : " hidden"}><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M18 6L6 18M6 6l12 12"/></svg></button>
              </div>
              <div class="mem-bar-right">
                <button type="button" class="mem-dream-whisper tnum" id="mem-dream-jump-desktop" data-act="mem-dream-jump" title="${esc(tx("mem.openLatestDreamTitle", "打开最新整理日志"))}"></button>
                <button type="button" class="mem-btn-quiet" id="mem-dream-now-btn" data-act="dream-now">${esc(tx("mem.organizeBtn", "整理"))}</button>
              </div>
            </div>
            <div class="mem-mob-whisper-row">
              <button type="button" class="mem-dream-whisper tnum" id="mem-dream-jump-mobile" data-act="mem-dream-jump" title="${esc(tx("mem.openLatestDreamTitle", "打开最新整理日志"))}"></button>
            </div>
            <div class="mem-budget-notice tnum" id="mem-budget-notice" role="status" hidden></div>
          </div>
        </div>
        <div class="mem-workspace">
          <div class="mem-grid">
            <div class="mem-stream mem-scroll-y" id="mem-stream"></div>
            <aside class="mem-reader-pane" id="mem-reader-pane" aria-label="${esc(tx("mem.readerAria", "纸面阅读与轻编辑"))}"></aside>
          </div>
        </div>
      </section>`;
      shell = body.querySelector?.("#mem-shell");
      stream = body.querySelector?.("#mem-stream");
      const inp = shell?.querySelector?.("#mem-search-input");
      if (inp) {
        const ime = trackIME(inp);
        inp.addEventListener("input", () => setMemoryQuery(inp.value));
        inp.addEventListener("keydown", (ev) => {
          if (ev.key === "Enter") {
            if (isIMEComposing(ev, ime) || isPostCompositionSafariEnter(ev, ime)) return;
            ev.preventDefault();
          } else if (ev.key === "Escape") {
            if (isIMEComposing(ev, ime)) return;
            if (memQuery) {
              ev.preventDefault();
              setMemoryQuery("", { syncInput: true, focus: true });
            } else {
              inp.blur?.();
            }
          }
        });
      }
    }
    return { shell, stream };
  }

  function renderMemoryToolbarState(shell, r, res, opts = {}) {
    if (!shell || !r) return;
    const latestDream = (r.dreams || [])[0];
    const lastDreamLabel = r.last_dream
      ? dayTime(r.last_dream)
      : latestDream
        ? (formatDreamShortStamp(latestDream.name) || (latestDream.mod ? dayTime(latestDream.mod) : ""))
        : "";
    const whisperText = r.dreaming
      ? tx("mem.organizingWhisper", "正在整理记忆…")
      : tx("mem.lastOrganize", "上次整理：{time}", { time: lastDreamLabel || tx("mem.dreamNever", "还没有") });
    const hasDreams = (r.dreams || []).length > 0;
    for (const id of ["#mem-dream-jump-desktop", "#mem-dream-jump-mobile"]) {
      const el = shell.querySelector?.(id);
      if (el) {
        el.textContent = whisperText;
        el.disabled = !hasDreams && !r.dreaming;
      }
    }
    const orgBtn = shell.querySelector?.("#mem-dream-now-btn");
    if (orgBtn) {
      orgBtn.disabled = !!r.dreaming;
      orgBtn.textContent = r.dreaming ? tx("mem.organizingBtn", "整理中…") : tx("mem.organizeBtn", "整理");
    }
    const notice = shell.querySelector?.("#mem-budget-notice");
    if (notice) {
      if (res.overBudget) {
        notice.textContent = tx("mem.budgetOverNotice", "前置记忆已超过 {cap}（当前 {cur}），可点击右侧「整理」让 Collie 精简。", {
          cap: kbCap(res.budget),
          cur: kb(res.upFront),
        });
        notice.hidden = false;
      } else {
        notice.hidden = true;
        notice.textContent = "";
      }
    }
    const q = memQuery.trim();
    const kbd = shell.querySelector?.("#mem-search-kbd");
    const clearBtn = shell.querySelector?.("#mem-search-clear");
    const meta = shell.querySelector?.("#mem-search-meta");
    if (kbd) kbd.hidden = !!q;
    if (clearBtn) clearBtn.hidden = !q;
    if (meta) {
      if (res.searching) {
        if (opts.remotePending) {
          meta.textContent = res.matchedFiles
            ? tx("mem.searchingCount", "{n} 项 · 全量检索中…", { n: res.matchedFiles })
            : tx("mem.searchingFull", "全量检索中…");
        } else {
          const capNote = res.truncated ? tx("mem.searchCap", "（显示前 60 项）") : "";
          meta.textContent = res.matchedFiles
            ? `${tx("mem.searchCountShort", "{n} 项", { n: res.matchedFiles })}${capNote}`
            : tx("mem.searchZero", "0 项");
        }
        meta.hidden = false;
      } else {
        meta.textContent = "";
        meta.hidden = true;
      }
    }
  }

  function renderMemoryView(body, r, opts = {}) {
    if (!body || !r) return;
    const { shell, stream } = ensureMemoryShell(body);
    if (!shell || !stream) return;
    const prevScroll = opts.preserveScroll !== false ? (stream.scrollTop || 0) : 0;
    const res = renderMemoryHTML(r, memQuery);
    renderMemoryToolbarState(shell, r, res, opts);
    stream.innerHTML = res.html;
    if (opts.preserveScroll !== false) stream.scrollTop = prevScroll;
    if (memSelectedPath) {
      renderMemoryReader();
    } else {
      shell.classList.remove("has-reader");
    }
    const terms = memQueryTerms(memQuery);
    if (terms.length) {
      const readerProse = $("#mem-reader-pane")?.querySelector?.(".mem-reader-prose")
        || $("#mem-reader-dialog-inner")?.querySelector?.(".mem-reader-prose");
      applyMemoryHighlights([stream, readerProse], terms);
    } else {
      clearMemoryHighlights();
    }
  }

  function needsRemoteMemorySearch(data) {
    if (!data) return false;
    if (data.summary_mode) return true;
    const files = data.files || [];
    if (files.some((f) => f.summary_only)) return true;
    if ((data.dreams || []).some((d) => d.summary_only)) return true;
    const loadedDone = files.filter((f) => f.name.startsWith("tasks/done/")).length;
    return (Number(data.done_count) || 0) > loadedDone;
  }

  function setMemoryQuery(q, { syncInput = false, focus = false } = {}) {
    const body = $("#auto-body");
    const next = String(q ?? "");
    const nowSearching = !!next.trim();
    cancelMemorySearch();
    memQuery = next;
    if (!nowSearching) memSearchRemote = null;
    const inp = body?.querySelector?.("#mem-search-input");
    if (inp && syncInput && inp.value !== memQuery) inp.value = memQuery;
    if (inp && focus) inp.focus?.();
    if (!memData || !body) return;

    if (nowSearching && needsRemoteMemorySearch(memData)) {
      const trimmed = next.trim();
      renderMemoryView(body, memData, { remotePending: true, preserveScroll: false });
      memSearchTimer = setTimeout(async () => {
        memSearchTimer = 0;
        if (memQuery.trim() !== trimmed || view !== "auto" || autoTab !== "memory") return;
        const ac = typeof AbortController !== "undefined" ? new AbortController() : null;
        memSearchAbort = ac;
        try {
          const res = await api(`/api/super/memory/search?q=${encodeURIComponent(trimmed)}&limit=60`, { signal: ac?.signal });
          if (memQuery.trim() !== trimmed || view !== "auto" || autoTab !== "memory") return;
          memSearchRemote = {
            query: trimmed,
            files: res.files || [],
            dreams: res.dreams || [],
            totalFiles: Number(res.total_files) || 0,
            totalHits: Number(res.total_hits) || 0,
            truncated: !!res.truncated,
          };
          for (const f of memSearchRemote.files) {
            if (typeof f.text === "string" && !f.summary_only) {
              memFileCache.set(f.name, { text: f.text, size: f.size, mod: f.mod, title: f.title || memTitleFromText(f.text), preview: f.preview || memFirstLine(f.text, "") });
            }
          }
          for (const d of memSearchRemote.dreams) {
            if (typeof d.text === "string" && !d.summary_only) {
              memFileCache.set("dreams/" + d.name, { text: d.text, size: d.size, mod: d.mod, title: d.title || memTitleFromText(d.text), preview: d.preview || memFirstLine(d.text, "") });
            }
          }
          renderMemoryView(body, buildRemoteSearchMemoryView(memData, memSearchRemote), { preserveScroll: false });
        } catch (err) {
          if (err?.aborted) return;
          if (memQuery.trim() === trimmed) renderMemoryView(body, memData, { preserveScroll: false });
        } finally {
          if (memSearchAbort === ac) memSearchAbort = null;
        }
      }, 120);
      return;
    }

    renderMemoryView(body, memData, { preserveScroll: false });
  }

  // Keyboard shortcuts & responsive reader sync for Memory tab
  document.addEventListener("keydown", (e) => {
    if (view !== "auto" || autoTab !== "memory") return;
    if (e.isComposing || e.keyCode === 229) return;
    const openDlg = document.querySelector?.("dialog[open]");
    if (openDlg && openDlg.id !== "mem-reader-dialog") return;
    const tag = document.activeElement?.tagName || "";
    const inEditable = /INPUT|TEXTAREA|SELECT/.test(tag) || !!document.activeElement?.isContentEditable;
    if (e.key === "/" && !e.metaKey && !e.ctrlKey && !e.altKey && !inEditable && !openDlg) {
      const inp = $("#mem-search-input");
      if (inp) {
        e.preventDefault();
        inp.focus?.();
      }
      return;
    }
    if (e.key === "Escape") {
      const dlg = $("#mem-reader-dialog");
      if (dlg?.open) return; // handled by dialog cancel event
      if (memEditing) {
        e.preventDefault();
        memEditing = false;
        renderMemoryReader();
      } else if (memSelectedPath) {
        e.preventDefault();
        closeMemoryReader();
      }
    }
  });

  window.addEventListener("resize", () => {
    if (view === "auto" && autoTab === "memory" && memSelectedPath) {
      renderMemoryReader();
    }
  });
