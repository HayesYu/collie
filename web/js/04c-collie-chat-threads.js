  function threadEntryPlainText(e) {
    let t = String(e?.text || "");
    if (e?.role === "user") {
      const split = splitUserAttachmentBlock(t);
      t = split.paths.length ? (split.body.trim() || tx("collie.attachMsg", "附件消息")) : split.body;
    }
    return t;
  }
  function receiptSummaryText(text) {
    return plainLine(threadEntryPlainText({ role: "user", text: String(text || "") }));
  }
  function stripThreadMarkdownLine(raw) {
    return String(raw || "")
      .replace(/^\s*(?:[#>*•\-]+|\d+[.)])\s+/, "")
      .replace(/\\([!"#$%&'()*+,\-.\/:;<=>?@\[\\\]^_`{|}~])/g, "$1")
      .replace(/(\*\*|__|~~)/g, "")
      .replace(/`+/g, "")
      .replace(/(^|[\s（(【\[「『])\*([^\s*][^*]*?[^\s*]|[^\s*])\*(?=$|[\s，。！？、：；.,!?)）】\]」』])/g, "$1$2")
      .replace(/\s+/g, " ")
      .trim();
  }
  function cleanThreadLines(text) {
    const rawText = String(text || "");
    const cleaned = stripFencedBlocks(rawText, " ")
      .replace(/\[image:[^\]]+\]/g, " ")
      .replace(/\[([^\]\n]+)\]\([^)\n]+\)/g, "$1");
    const lines = [];
    for (const raw of cleaned.split("\n")) {
      const line = stripThreadMarkdownLine(raw);
      if (line) lines.push(line);
    }
    return lines;
  }
  function firstCleanThreadLine(text) {
    const lines = cleanThreadLines(text);
    if (lines.length) return lines[0];
    const rawText = String(text || "");
    if (/\[image:[^\]]+\]/.test(rawText)) return tx("collie.imageMsg", "图片消息");
    if (/^[ \t]{0,3}(?:`{3,}|~{3,})/m.test(rawText)) return tx("collie.codeSnippet", "代码片段");
    return stripThreadMarkdownLine(plainLine(rawText));
  }
  function collapseThreadMarkdown(text) {
    const rawText = String(text || "");
    const lines = cleanThreadLines(rawText);
    if (lines.length) return lines.join(" ").replace(/\s+/g, " ").trim();
    if (/\[image:[^\]]+\]/.test(rawText)) return tx("collie.imageMsg", "图片消息");
    if (/^[ \t]{0,3}(?:`{3,}|~{3,})/m.test(rawText)) return tx("collie.codeSnippet", "代码片段");
    return stripThreadMarkdownLine(plainLine(rawText));
  }
  function threadCleanText(e) {
    const t = threadEntryPlainText(e);
    const line = firstCleanThreadLine(t);
    if (line) return line.length > 120 ? line.slice(0, 120) + "…" : line;
    return collieNotifySummary(t);
  }
  const THREAD_TITLE_MAX_UNITS = 2800;
  const THREAD_TITLE_SHORT_CLAUSE_UNITS = 400; // <= 4 CJK chars (~6-7 ASCII chars)
  const THREAD_FULLWIDTH_RE = /[\u1100-\u115f\u2e80-\u303e\u3041-\u33ff\u3400-\u4dbf\u4e00-\u9fff\ua960-\ua97c\uac00-\ud7a3\uf900-\ufaff\ufe10-\ufe19\ufe30-\ufe6b\uff01-\uff60\uffe0-\uffe6]/;
  const THREAD_ACK_ZH_RE = /^(?:(?:已)?收到|收到了|收到啦|好(?:的|呀|啊|滴|嘞|哒|呢|吧)?|行(?:的|啊|吧)?|可以(?:的|呀|啊)?|明白(?:了|啦)?|了解(?:了)?|知道(?:了)?|懂了|清楚了|没问题|没毛病|妥(?:妥的)?|稳(?:的)?|确认|已确认|同意|赞同|嗯+|哦+|噢+|啊+|哈哈+|嘿嘿|太好了|太棒了|太赞了|赞|棒|谢谢|感谢|多谢|辛苦(?:了)?|麻烦(?:了)?|抱歉|不好意思|你好|您好|嗨|哈喽|早(?:安|上好)?|中午好|下午好|晚上好|大家好)$/;
  const THREAD_ACK_EN_RE = /^(?:ok(?:ay|ey|k+)?|kk+|ack(?:ed)?|noted|got\s+it|gotcha|copy(?:\s+that)?|roger(?:\s+that)?|understood|sure(?:\s+thing)?|yes+|yep+|yeah+|yup+|alright|all\s+right|sounds\s+good|sgtm|lgtm|will\s+do|on\s+it|agreed|thanks(?:\s+a\s+lot)?|thank\s+you|many\s+thanks|thx|ty|cheers|hi(?:\s+there)?|hello(?:\s+there)?|hey(?:\s+there)?|yo|good\s+(?:morning|afternoon|evening)|morning|great|awesome|nice|cool|perfect|sweet|sorry|oops)$/i;
  const THREAD_CONTRAST_START_RE = /^(?:但是|但|不过|只是|就是|除非|前提|but\b|however\b|though\b|although\b|except\b|unless\b)/i;
  const THREAD_ACK_DELIM_RE = /(?:[！!。？?~～…，、：:；;—–]+|\.(?=\s|$|[\u2e80-\u9fff])|,(?=\s|$|[\u2e80-\u9fff])|\s+-\s+)/g;
  const THREAD_ABBREV_RE = /(?:^|[\s(（])(?:e\.g|i\.e|vs|mr|mrs|ms|dr|etc|no|fig|vol|st|[a-z]|\d+)$/i;

  function threadTitleCharUnits(ch) {
    return THREAD_FULLWIDTH_RE.test(ch) ? 100 : 58;
  }
  function threadTitleVisualUnits(s) {
    let u = 0;
    for (const ch of String(s || "")) u += threadTitleCharUnits(ch);
    return u;
  }
  function clipThreadTitle(s, maxUnits = THREAD_TITLE_MAX_UNITS) {
    const str = String(s || "").trim();
    if (!str) return "";
    let u = 0;
    let cutIdx = -1;
    let idx = 0;
    for (const ch of str) {
      const cu = threadTitleCharUnits(ch);
      if (u + cu > maxUnits) {
        cutIdx = idx;
        break;
      }
      u += cu;
      idx += ch.length;
    }
    if (cutIdx < 0) return str;
    let clipped = str.slice(0, cutIdx);
    const nextCh = str.slice(cutIdx, cutIdx + 1);
    if (/[A-Za-z0-9]/.test(nextCh) && /[A-Za-z0-9]$/.test(clipped)) {
      const ws = clipped.lastIndexOf(" ");
      if (ws > 0 && ws >= clipped.length - 12 && threadTitleVisualUnits(clipped.slice(0, ws)) >= 1200) {
        clipped = clipped.slice(0, ws);
      }
    }
    clipped = clipped.replace(/[\s,，、：:；;·•\-—–(（\[【「『]+$/, "").trim();
    return (clipped || str.slice(0, cutIdx).trim()) + "…";
  }
  function isThreadAckPhrase(raw) {
    const core = String(raw || "")
      .replace(/^[\s"'“”‘’「」『』()（）\[\]【】~～!！?？。.,，、:：;；…—–\-👍👌🙏✨🎉✅🤝]+/, "")
      .replace(/[\s"'“”‘’「」『』()（）\[\]【】~～!！?？。.,，、:：;；…—–\-👍👌🙏✨🎉✅🤝]+$/, "")
      .trim();
    if (!core) return false;
    return THREAD_ACK_ZH_RE.test(core) || THREAD_ACK_EN_RE.test(core);
  }
  function stripLeadingThreadAck(line) {
    let cur = String(line || "").trim();
    for (let pass = 0; pass < 3; pass++) {
      THREAD_ACK_DELIM_RE.lastIndex = 0;
      const m = THREAD_ACK_DELIM_RE.exec(cur);
      if (!m) break;
      const head = cur.slice(0, m.index).trim();
      const delim = m[0];
      const rest = cur.slice(m.index + delim.length)
        .replace(/^[\s👍👌🙏✨🎉✅🤝！!。？?~～…，、：:；;—–]+/, "")
        .trim();
      if (!rest) break;
      if (!isThreadAckPhrase(head)) break;
      const isSoftPause = /^[,，、:：;；—–\-\s]+$/.test(delim);
      if (isSoftPause && THREAD_CONTRAST_START_RE.test(rest)) break;
      cur = rest;
    }
    return cur;
  }
  function extractThreadTitleClause(text) {
    const str = String(text || "").trim();
    if (!str) return "";
    const ends = [];
    for (let i = 0; i < str.length; i++) {
      const ch = str[i];
      if (ch === "？" || ch === "?" || ch === "。" || ch === "！" || ch === "!" || ch === "\n") {
        ends.push(i);
      } else if (ch === ".") {
        const next = str[i + 1] || "";
        if (!next || /\s/.test(next)) {
          const before = str.slice(0, i);
          if (before && !THREAD_ABBREV_RE.test(before) && !/\.$/.test(before)) {
            ends.push(i);
          }
        }
      }
    }
    for (const endIdx of ends) {
      const cand = str.slice(0, endIdx).trim();
      if (!cand) continue;
      if (threadTitleVisualUnits(cand) > THREAD_TITLE_SHORT_CLAUSE_UNITS) {
        return cand;
      }
    }
    return str.replace(/[？?。！!.]+$/, "").trim() || str;
  }
  function threadFullTitleText(text, fallbackSummary = "") {
    const lines = cleanThreadLines(text);
    if (!lines.length) return fallbackSummary;
    let out = lines[0];
    if (lines.length > 1 && (isThreadAckPhrase(stripLeadingThreadAck(out)) || threadTitleVisualUnits(out) <= THREAD_TITLE_SHORT_CLAUSE_UNITS)) {
      const sep = /[！。？，、：；]$/.test(out) ? "" : " ";
      out = `${out}${sep}${lines[1]}`;
    }
    return out.length > 120 ? out.slice(0, 120) + "…" : out;
  }
  const WORKER_TOPIC_PREFIX_RE = /^([a-z][a-z0-9]*(?:[-_][a-z0-9]+)+|[a-z]+\d+[a-z0-9]*)\s*(?:（([^）\n]+)）|\(([^)\n]+)\))(.*)$/;
  function threadTitleFromText(text, fallback = tx("drawer.threadTitle", "话题线")) {
    const lines = cleanThreadLines(text);
    let clean = "";
    if (lines.length) {
      let lineIdx = 0;
      while (lineIdx < lines.length - 1 && isThreadAckPhrase(stripLeadingThreadAck(lines[lineIdx]))) {
        lineIdx++;
      }
      clean = stripLeadingThreadAck(lines[lineIdx]);
      if (lineIdx + 1 < lines.length && threadTitleVisualUnits(clean) <= THREAD_TITLE_SHORT_CLAUSE_UNITS) {
        const sep = /[！。？，、：；]$/.test(clean) ? "" : " ";
        clean = `${clean}${sep}${lines[lineIdx + 1]}`;
      }
    } else {
      clean = firstCleanThreadLine(text);
    }
    if (!clean) return fallback;
    const m = clean.match(WORKER_TOPIC_PREFIX_RE);
    if (m) {
      const workerName = m[1];
      const fullTopic = (m[2] || "").trim();
      const halfTopic = (m[3] || "").trim();
      const topic = fullTopic || halfTopic;
      const isAsciiOnlyHalfTag = !!halfTopic && !/[\u4e00-\u9fff]/.test(halfTopic) &&
        (((workerName.match(/[-_]/g) || []).length < 2 && !/\d/.test(workerName)) || halfTopic.length < 4);
      if (topic && !isAsciiOnlyHalfTag) {
        const rawRest = (m[4] || "").trim();
        const leadingEnd = /^[？?。！!]/.test(rawRest);
        const restTrim = leadingEnd ? "" : rawRest.replace(/^[\s:：\-—–·•,，、]+/, "");
        const restFirst = restTrim ? (restTrim.split(/[？?。！!\n]/)[0] || "").trim() : "";
        const combined = restFirst ? `${topic} · ${restFirst}` : topic;
        return clipThreadTitle(combined);
      }
    }
    const first = extractThreadTitleClause(clean) || clean;
    return clipThreadTitle(first);
  }
  const PREVIEW_TABLE_SEP_RE = /^\s*\|?\s*:?-{2,}:?\s*(?:\|\s*:?-{2,}:?\s*)+\|?\s*$|^\s*\|\s*:?-{2,}:?\s*\|\s*$/;
  const PREVIEW_HR_RE = /^\s*(?:[-*_]\s*){3,}$/;
  const PREVIEW_URL_RE = /\b(?:https?|ftp|file|hdfs|s3|gs):\/\/[^\s<>()（）\[\]【】「」『』"'，。！？、；：]+/gi;
  const PREVIEW_LONG_PATH_RE = /(?<![A-Za-z0-9_])(?:(?:~\/|\/|\.\.?\/)(?:[^\s/\\<>()（）\[\]【】「」『』"'，。！？、；：]+[/\\]){2,}[^\s<>()（）\[\]【】「」『』"'，。！？、；：]*|[A-Za-z]:\\(?:[^\s/\\<>()（）\[\]【】「」『』"'，。！？、；：]+\\){2,}[^\s<>()（）\[\]【】「」『』"'，。！？、；：]*|(?:[A-Za-z0-9_.-]+\/){3,}[A-Za-z0-9_.-]+(?::\d+(?:-\d+)?)?)/g;
  const PREVIEW_HAS_WORD_RE = /[\p{L}\p{N}]/u;

  function stripMarkdownTableLines(text) {
    const rawLines = String(text || "").replace(/\r\n?/g, "\n").split("\n");
    const drop = new Array(rawLines.length).fill(false);
    for (let i = 0; i < rawLines.length; i++) {
      if (PREVIEW_TABLE_SEP_RE.test(rawLines[i])) {
        drop[i] = true;
        if (i > 0 && rawLines[i - 1].includes("|")) drop[i - 1] = true;
        let j = i + 1;
        while (j < rawLines.length && rawLines[j].trim() && rawLines[j].includes("|")) {
          drop[j] = true;
          j++;
        }
        i = j - 1;
      } else if (/^\s*\|.*\|\s*$/.test(rawLines[i])) {
        drop[i] = true;
      }
    }
    const out = [];
    for (let i = 0; i < rawLines.length; i++) {
      if (!drop[i]) out.push(rawLines[i]);
    }
    return out.join("\n");
  }
  function shortenPreviewLongPath(match) {
    const segs = String(match || "").replace(/[/\\]+$/, "").split(/[/\\]+/).filter(Boolean);
    const rawBase = segs.length ? segs[segs.length - 1] : "";
    const base = rawBase.replace(/(?::\d+(?:-\d+)?|[#?]\S*)$/, "");
    if (!base || base === "." || base === ".." || base.length > 36) return "";
    return base;
  }
  function cleanThreadPreviewLine(raw) {
    let s = String(raw || "").trim();
    if (!s || PREVIEW_HR_RE.test(s)) return "";
    let prev = "";
    for (let pass = 0; pass < 4 && s !== prev; pass++) {
      prev = s;
      s = s
        .replace(/^(?:>\s*)+/, "")
        .replace(/^\[!(?:NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*/i, "")
        .replace(/^#{1,6}(?:\s+|$)/, "")
        .replace(/^(?:[-*+•]\s+|\d+[.)]\s+)/, "")
        .replace(/^\[[ xX~*!]\]\s+/, "")
        .trim();
    }
    if (!s || PREVIEW_HR_RE.test(s)) return "";
    s = s
      .replace(/<\/?(?:details(?:\s+open(?:\s*=\s*(?:"(?:open)?"|'(?:open)?'|open))?)?|summary|br\s*\/?)>/gi, " ")
      .replace(/<\/?(?:kbd|code|b|strong|i|em|span|del|s|mark|u|small|sub|sup)\b[^>]*>/gi, "")
      .replace(/!\[[^\]\n]*\]\([^)\n]+\)/g, " ")
      .replace(/\[([^\]\n]+)\]\([^)\n]+\)/g, "$1")
      .replace(/\[image:[^\]]+\]/g, " ")
      .replace(/\\([!"#$%&'()*+,\-.\/:;<=>?@\[\\\]^_`{|}~])/g, "$1")
      .replace(/(\*\*|__|~~)/g, "")
      .replace(/`+/g, "")
      .replace(/(^|[\s（(【\[「『])\*([^\s*][^*]*?[^\s*]|[^\s*])\*(?=$|[\s，。！？、：；.,!?)）】\]」』])/g, "$1$2")
      .replace(/(^|[\s（(【\[「『])_([^\s_][^_]*?[^\s_]|[^\s_])_(?=$|[\s，。！？、：；.,!?)）】\]」』])/g, "$1$2");
    const withoutRefs = s.replace(PREVIEW_URL_RE, " ").replace(PREVIEW_LONG_PATH_RE, " ");
    if (!PREVIEW_HAS_WORD_RE.test(withoutRefs)) return "";
    s = s
      .replace(PREVIEW_URL_RE, " ")
      .replace(PREVIEW_LONG_PATH_RE, (m) => shortenPreviewLongPath(m))
      .replace(/[（(]\s*[，,、；;：:\s]*[）)]/g, "")
      .replace(/[（(]\s*[，,、；;：:]+\s*/g, (m) => m[0])
      .replace(/\s*[，,、；;：:]+\s*([）)])/g, "$1")
      .replace(/\[\s*\]/g, "")
      .replace(/【\s*】/g, "")
      .replace(/\s+([，。！？、：；.,!?;:])/g, "$1")
      .replace(/([（(【\[「『])\s+/g, "$1")
      .replace(/\s+/g, " ")
      .trim();
    return PREVIEW_HAS_WORD_RE.test(s) ? s : "";
  }
  function cleanThreadPreviewText(rawText) {
    const raw = String(rawText || "");
    const stripped = stripMarkdownTableLines(stripFencedBlocks(raw, "\n"));
    const lines = [];
    for (const line of stripped.split("\n")) {
      const cleaned = cleanThreadPreviewLine(line);
      if (cleaned) lines.push(cleaned);
    }
    if (lines.length) {
      return lines.join(" ").replace(/([，。！？、：；])\s+/g, "$1").replace(/\s+/g, " ").trim();
    }
    if (/\[image:[^\]]+\]/.test(raw)) return tx("collie.imageMsg", "图片消息");
    return "";
  }
  function normalizeThreadCompareText(s) {
    return String(s || "").toLowerCase().replace(/[\s\p{P}\p{S}]+/gu, "");
  }
  function threadBigramDice(a, b) {
    if (a.length < 2 || b.length < 2) return a === b ? 1 : 0;
    const counts = new Map();
    for (let i = 0; i < a.length - 1; i++) {
      const g = a.slice(i, i + 2);
      counts.set(g, (counts.get(g) || 0) + 1);
    }
    let overlap = 0;
    for (let i = 0; i < b.length - 1; i++) {
      const g = b.slice(i, i + 2);
      const c = counts.get(g) || 0;
      if (c > 0) {
        overlap++;
        counts.set(g, c - 1);
      }
    }
    return (2 * overlap) / (a.length - 1 + b.length - 1);
  }
  function isThreadPreviewRedundant(body, title, fullTitle) {
    const normBody = normalizeThreadCompareText(body);
    if (!normBody) return true;
    const normNoAck = normalizeThreadCompareText(stripLeadingThreadAck(body));
    const bodyVariants = normNoAck && normNoAck !== normBody ? [normBody, normNoAck] : [normBody];
    const titleCandidates = [];
    for (const t of [title, fullTitle]) {
      const nt = normalizeThreadCompareText(t);
      if (nt && !titleCandidates.includes(nt)) titleCandidates.push(nt);
    }
    for (const nt of titleCandidates) {
      for (const nb of bodyVariants) {
        if (nb === nt) return true;
        if (nt.includes(nb) && (nb.length >= nt.length * 0.6 || nt.length - nb.length <= 4)) return true;
        if (nb.includes(nt) && (nb.length - nt.length <= 4 && nt.length / nb.length >= 0.72)) return true;
        if (Math.min(nb.length, nt.length) >= 6 && threadBigramDice(nb, nt) >= 0.85) return true;
      }
    }
    return false;
  }
  function threadPreviewFromEntry(e, opts = null) {
    if (!e) return "";
    const body = cleanThreadPreviewText(threadEntryPlainText(e));
    if (!body) return "";
    if (opts && (opts.title || opts.fullTitle) && isThreadPreviewRedundant(body, opts.title, opts.fullTitle)) {
      return "";
    }
    const who = threadWhoLabel(e);
    const clipped = body.length > 120 ? body.slice(0, 120) + "…" : body;
    return `${who}：${clipped}`;
  }
  function entryConfirmOptions(e) {
    const raw = Array.isArray(e?.options) ? e.options
      : Array.isArray(e?.opts) ? e.opts
      : Array.isArray(e?.buttons) ? e.buttons
      : null;
    if (!raw) return [];
    return raw.filter((o) => {
      if (typeof o === "string") return !!o.trim();
      if (o && typeof o === "object") return !!(String(o.label || o.text || o.value || "").trim());
      return false;
    });
  }
  function entryHasConfirmMarker(e) {
    if (!e || e.role !== "collie") return false;
    if (e.pick || e.picked || e.resolved || e.dismissed) return false;
    return entryConfirmOptions(e).length > 0 || !!e.check || !!e.pending;
  }
  function topicsConflict(a, b) {
    const ka = normalizeTopicKey(a), kb = normalizeTopicKey(b);
    return !!(ka && kb && ka !== kb);
  }
  function effectiveEntryTopic(e, entries = chatEntries(), byId = null) {
    if (!e) return "";
    const direct = normalizeTopicKey(e.topic);
    if (direct) return direct;
    const workerTopic = (name) => {
      const wn = typeof name === "string" ? name.trim() : "";
      if (!wn) return "";
      for (const w of sup.workers || []) {
        if (w?.name === wn) {
          const wt = normalizeTopicKey(w.topic);
          if (wt) return wt;
        }
      }
      return "";
    };
    if (e.re?.worker) {
      const wt = workerTopic(e.re.worker);
      if (wt) return wt;
    }
    if (!e.re?.entry) return "";
    let map = byId;
    if (!map) {
      map = new Map();
      for (const x of entries || []) {
        if (x?.id) map.set(x.id, x);
      }
    }
    let cur = map.get(e.re.entry);
    for (let step = 0; step < 64 && cur; step++) {
      const ct = normalizeTopicKey(cur.topic);
      if (ct) return ct;
      if (cur.re?.worker) {
        const wt = workerTopic(cur.re.worker);
        if (wt) return wt;
      }
      cur = cur.re?.entry ? map.get(cur.re.entry) : null;
    }
    return "";
  }
  function userReplyResolvesEntry(userEntry, targetEntry, entries = chatEntries(), byId = null) {
    if (!userEntry || userEntry.role !== "user" || !userEntry.re?.entry) return false;
    const tid = typeof targetEntry === "string" ? targetEntry : (targetEntry?.id || "");
    if (!tid) return false;
    const reId = userEntry.re.entry;
    if (reId === tid) return true;
    if (!inEntryReplyChain(reId, tid, entries)) return false;
    const tObj = typeof targetEntry === "object" && targetEntry
      ? targetEntry
      : (byId?.get(tid) || (entries || []).find((x) => x?.id === tid) || null);
    const tTopic = effectiveEntryTopic(tObj, entries, byId);
    const uTopic = effectiveEntryTopic(userEntry, entries, byId);
    if (topicsConflict(tTopic, uTopic)) return false;
    return true;
  }
  function entryPendingKind(e, allEntries = chatEntries(), pendIds = null, idxByEntry = null, byId = null, pendById = null) {
    if (!e || e.role !== "collie") return "";
    const id = e.id || "";
    if (id && dismissedLocal.has(id)) return "";
    const pendItem = id ? (pendById ? pendById.get(id) : activePending().find((p) => p?.id === id)) : null;
    if (e.pick || e.picked || e.resolved || e.dismissed) return "";
    if (id && optimisticallyResolved(e, allEntries)) return "";
    const pset = pendIds || new Set(activePending().map((p) => p.id));
    const hasOpts = entryConfirmOptions(e).length > 0
      || (Array.isArray(pendItem?.options) && pendItem.options.some((o) => typeof o === "string" && o.trim()));
    if (sup.hasPending) {
      if (id && pset.has(id)) return hasOpts ? "opt" : "check";
      const hasAlias = !e.options?.length && !e.check && (
        (Array.isArray(e.opts) && hasOpts) ||
        (Array.isArray(e.buttons) && hasOpts) ||
        !!e.pending
      );
      if (!hasAlias) return "";
    } else if (!entryHasConfirmMarker(e)) {
      return "";
    }
    const idx = idxByEntry ? (idxByEntry.get(e) ?? -1) : allEntries.indexOf(e);
    if (idx < 0) return hasOpts ? "opt" : (entryHasConfirmMarker(e) ? "check" : "");
    for (let j = idx + 1; j < allEntries.length; j++) {
      const next = allEntries[j];
      if (next.role === "user" && userReplyResolvesEntry(next, e, allEntries, byId)) return "";
    }
    return hasOpts ? "opt" : "check";
  }
  function threadPendingKind(th, allEntries = chatEntries(), pendIds = null, idxByEntry = null, byId = null, pendById = null) {
    if (!th) return "";
    const list = Array.isArray(th.list) && th.list.length ? th.list : (th.latest ? [th.latest] : []);
    if (!list.length) return "";
    const pset = pendIds || new Set(activePending().map((p) => p.id));
    let kind = "";
    for (let i = list.length - 1; i >= 0; i--) {
      const k = entryPendingKind(list[i], allEntries, pset, idxByEntry, byId, pendById);
      if (k === "opt") return "opt";
      if (k === "check") kind = "check";
    }
    return kind;
  }
  function isThreadPending(th, allEntries = chatEntries(), pendIds = null, idxByEntry = null) {
    const k = threadPendingKind(th, allEntries, pendIds, idxByEntry);
    return k === "opt" || k === "check";
  }
  function threadSnippet(text, max = 24) {
    const clean = String(text || "").replace(/\s+/g, " ").trim();
    return clean.length > max ? clean.slice(0, max) + "…" : clean;
  }
  const _entriesFpWeak = new WeakMap();
  const _workerReCache = new Map();
  let _textWorkersCacheKey = "";
  const _textWorkersCache = new Map();
  let _replyThreadsCache = { key: "", val: null };
  function fnvHashStr(h, s) {
    if (!s) return h;
    for (let i = 0, n = s.length; i < n; i++) h = Math.imul(h ^ s.charCodeAt(i), 16777619);
    return h;
  }
  function cleanTopicText(raw) {
    if (typeof raw !== "string") return "";
    let s = raw.replace(/[\r\n\t]+/g, " ").replace(/[\u0000-\u001F\u007F-\u009F]/g, "");
    s = s.replace(/\s+/g, " ").trim();
    if (!s) return "";
    const chars = Array.from(s);
    if (chars.length > 64) s = chars.slice(0, 64).join("").trim();
    return s;
  }
  function normalizeTopicKey(raw) {
    const s = cleanTopicText(raw);
    return s ? s.toLowerCase() : "";
  }
  function entriesFingerprint(entries) {
    const arr = entries || [];
    const n = arr.length;
    if (!n) return "0";
    const first = arr[0], last = arr[n - 1];
    const fk = entryKey(first), lk = entryKey(last);
    const lt = last?.text || "", lre = last?.re?.entry || "", ltp = last?.topic || "", ftp = first?.topic || "";
    const cached = _entriesFpWeak.get(arr);
    if (cached && cached.n === n && cached.fk === fk && cached.lk === lk && cached.lt === lt && cached.lre === lre && cached.ltp === ltp && cached.ftp === ftp) {
      return cached.fp;
    }
    let h = 2166136261;
    for (let i = 0; i < n; i++) {
      const e = arr[i];
      if (!e) { h = Math.imul(h ^ 1, 16777619); continue; }
      h = fnvHashStr(h, e.id || e._localId || "");
      h = fnvHashStr(h, e.role || "");
      h = fnvHashStr(h, e.at || "");
      h = fnvHashStr(h, e.ref || "");
      h = fnvHashStr(h, e.tone || "");
      if (e.topic) h = fnvHashStr(h, "\x1ftp:" + e.topic);
      if (e.re) {
        h = fnvHashStr(h, e.re.entry || "");
        h = fnvHashStr(h, e.re.worker || "");
        h = fnvHashStr(h, e.re.from || "");
        h = fnvHashStr(h, e.re.kind || "");
        h = fnvHashStr(h, e.re.who || "");
      }
      if (e.worker) h = fnvHashStr(h, e.worker);
      if (e.from) h = fnvHashStr(h, e.from);
      if (e.action && typeof e.action === "object") {
        h = fnvHashStr(h, e.action.worker || e.action.ref || e.action.target || e.action.name || "");
      }
      if (e.check) h = Math.imul(h ^ 37, 16777619);
      if (e.pending) h = Math.imul(h ^ 41, 16777619);
      if (e.in_place) h = Math.imul(h ^ 47, 16777619);
      if (e.picked || e.resolved || e.dismissed) h = Math.imul(h ^ 43, 16777619);
      if (e.claps) h = Math.imul(h ^ (((Number(e.claps) || 0) * 2654435761) >>> 0), 16777619);
      if (e.downvoted) h = Math.imul(h ^ 61, 16777619);
      if (e.silent_ack) h = Math.imul(h ^ 67, 16777619);
      if (Array.isArray(e.reactions) && e.reactions.length) {
        h = Math.imul(h ^ 71, 16777619);
        for (let ri = 0; ri < e.reactions.length; ri++) {
          const rx = e.reactions[ri];
          if (!rx || typeof rx !== "object") continue;
          h = fnvHashStr(h, `${rx.kind || ""}:${rx.by || ""}:${rx.note || ""}`);
        }
      }
      if (e.pick) {
        h = fnvHashStr(h, e.pick.state || "");
        h = fnvHashStr(h, e.pick.text || "");
        h = fnvHashStr(h, e.pick.at || "");
        if (e.pick.in_place) h = Math.imul(h ^ 59, 16777619);
      }
      if (Array.isArray(e.files) && e.files.length) {
        h = fnvHashStr(h, e.files.join("\x1f"));
      }
      if (Array.isArray(e.options)) h = Math.imul(h ^ (e.options.length + 53), 16777619);
      if (Array.isArray(e.switch_options)) h = Math.imul(h ^ (e.switch_options.length + 71), 16777619);
      if (e.approval_action) h = fnvHashStr(h, e.approval_action);
      if (e.text) {
        const s = e.text, len = s.length;
        h = Math.imul(h ^ len, 16777619);
        if (len <= 256) {
          h = fnvHashStr(h, s);
        } else {
          for (let j = 0; j < 64; j++) h = Math.imul(h ^ s.charCodeAt(j), 16777619);
          for (let j = len - 64; j < len; j++) h = Math.imul(h ^ s.charCodeAt(j), 16777619);
          const step = Math.max(1, (len - 128) >> 5);
          for (let j = 64; j < len - 64; j += step) h = Math.imul(h ^ s.charCodeAt(j), 16777619);
        }
      }
    }
    const fp = `${n}:${fk}:${lk}:${h >>> 0}`;
    _entriesFpWeak.set(arr, { n, fk, lk, lt, lre, ltp, ftp, fp });
    return fp;
  }
  function workerNameRe(name) {
    let re = _workerReCache.get(name);
    if (!re) {
      re = new RegExp(`(?:^|[^A-Za-z0-9_\\-/.\\\\])${escRegex(name)}(?![A-Za-z0-9_\\-/\\\\]|\\.[A-Za-z0-9_])`);
      if (_workerReCache.size > 1000) _workerReCache.clear();
      _workerReCache.set(name, re);
    }
    return re;
  }
  function matchWorkerNamesInText(cleaned, workerNames, namesKey) {
    if (!cleaned || !workerNames.length) return [];
    if (_textWorkersCacheKey !== namesKey) {
      _textWorkersCacheKey = namesKey;
      _textWorkersCache.clear();
    }
    let hits = _textWorkersCache.get(cleaned);
    if (hits !== undefined) return hits;
    hits = [];
    for (let i = 0; i < workerNames.length; i++) {
      const name = workerNames[i];
      if (cleaned.includes(name) && workerNameRe(name).test(cleaned)) hits.push(name);
    }
    if (_textWorkersCache.size > 4000) _textWorkersCache.clear();
    _textWorkersCache.set(cleaned, hits);
    return hits;
  }
  let _kwFpCache = { wRef: null, wLen: -1, aRef: null, aLen: -1, hRef: null, hLen: -1, fp: "" };
  function knownWorkersFingerprint() {
    const workers = sup.workers || [], agents = state.agents || [], hs = hist || [];
    if (_kwFpCache.wRef === workers && _kwFpCache.wLen === workers.length &&
      _kwFpCache.aRef === agents && _kwFpCache.aLen === agents.length &&
      _kwFpCache.hRef === hs && _kwFpCache.hLen === hs.length) {
      return _kwFpCache.fp;
    }
    let h = 2166136261, n = 0;
    for (let i = 0; i < workers.length; i++) {
      const w = workers[i];
      const nm = w?.name;
      if (nm) {
        h = fnvHashStr(h, nm);
        if (w.topic) h = fnvHashStr(h, "\x1ft:" + w.topic);
        if (w.origin_entry) h = fnvHashStr(h, "\x1fo:" + w.origin_entry);
        n++;
      }
    }
    for (let i = 0; i < agents.length; i++) { const nm = agents[i]?.name; if (nm) { h = fnvHashStr(h, nm); n++; } }
    for (let i = 0; i < hs.length; i++) { const nm = hs[i]?.name; if (nm) { h = fnvHashStr(h, nm); n++; } }
    const fp = `${n}:${h >>> 0}`;
    _kwFpCache = { wRef: workers, wLen: workers.length, aRef: agents, aLen: agents.length, hRef: hs, hLen: hs.length, fp };
    return fp;
  }
  let _wsFpCache = { wRef: null, wLen: -1, aRef: null, aLen: -1, hRef: null, hLen: -1, fp: "" };
  function workerStateFingerprint() {
    const workers = sup.workers || [], agents = state.agents || [], hs = hist || [];
    if (_wsFpCache.wRef === workers && _wsFpCache.wLen === workers.length &&
      _wsFpCache.aRef === agents && _wsFpCache.aLen === agents.length &&
      _wsFpCache.hRef === hs && _wsFpCache.hLen === hs.length) {
      return _wsFpCache.fp;
    }
    let h = 2166136261;
    for (let i = 0; i < workers.length; i++) {
      const w = workers[i];
      if (!w) continue;
      h = fnvHashStr(h, w.name || "");
      h = fnvHashStr(h, w.label || "");
      h = fnvHashStr(h, w.topic || "");
      h = fnvHashStr(h, w.origin_entry || "");
      h = fnvHashStr(h, w.status || "");
      h = fnvHashStr(h, w.last_error || "");
      h = Math.imul(h ^ (Number(w.retry_count) || 0), 16777619);
      h = fnvHashStr(h, w.pane_id || "");
      h = fnvHashStr(h, w.thread || "");
      h = fnvHashStr(h, w.created_at || "");
      h = fnvHashStr(h, w.report_at || "");
      h = Math.imul(h ^ ((w.ended ? 1 : 2) | (w.ask_silenced ? 4 : 0)), 16777619);
    }
    for (let i = 0; i < agents.length; i++) {
      const a = agents[i];
      if (!a) continue;
      h = fnvHashStr(h, a.name || "");
      h = fnvHashStr(h, a.label || "");
      h = fnvHashStr(h, a.status || "");
      h = fnvHashStr(h, a.last_error || "");
      h = Math.imul(h ^ (Number(a.retry_count) || 0), 16777619);
      h = fnvHashStr(h, a.pane_id || "");
      h = fnvHashStr(h, a.kind || "");
      h = fnvHashStr(h, a.topic || "");
      h = Math.imul(h ^ (a.ask_silenced ? 5 : 3), 16777619);
    }
    for (let i = 0; i < hs.length; i++) {
      const x = hs[i];
      if (!x) continue;
      h = fnvHashStr(h, x.id || "");
      h = fnvHashStr(h, x.name || "");
      h = fnvHashStr(h, x.ended || "");
    }
    const fp = `${workers.length}:${agents.length}:${hs.length}:${h >>> 0}`;
    _wsFpCache = { wRef: workers, wLen: workers.length, aRef: agents, aLen: agents.length, hRef: hs, hLen: hs.length, fp };
    return fp;
  }
  let _stWfpCache = { wRef: null, wLen: -1, aRef: null, aLen: -1, hRef: null, hLen: -1, fp: "" };
  function superThreadWorkerFingerprint() {
    const workers = sup.workers || [], agents = state.agents || [], hs = hist || [];
    if (_stWfpCache.wRef === workers && _stWfpCache.wLen === workers.length &&
      _stWfpCache.aRef === agents && _stWfpCache.aLen === agents.length &&
      _stWfpCache.hRef === hs && _stWfpCache.hLen === hs.length) {
      return _stWfpCache.fp;
    }
    let h = 2166136261;
    for (let i = 0; i < workers.length; i++) {
      const w = workers[i];
      if (!w) continue;
      const stW = workerStatus(w);
      const endedErr = !!(w.ended && (w.status === "error" || w.status === "failed"));
      const flags = (workerBusy(w) ? 1 : 0) | (!w.ended && stW === "blocked" ? 2 : 0) | (w.ended ? 4 : 0) | (!w.ended && stW === "error" ? 8 : 0) | (!w.ended && stW === "retrying" ? 16 : 0) | (endedErr ? 32 : 0);
      h = fnvHashStr(h, w.name || "");
      h = fnvHashStr(h, w.label || "");
      h = fnvHashStr(h, w.pane_id || "");
      h = Math.imul(h ^ flags, 16777619);
    }
    for (let i = 0; i < agents.length; i++) {
      const a = agents[i];
      if (!a) continue;
      h = fnvHashStr(h, a.name || "");
      h = fnvHashStr(h, a.label || "");
      h = fnvHashStr(h, a.pane_id || "");
      h = Math.imul(h ^ (a.status === "blocked" ? (a.ask_silenced ? 5 : 3) : 1), 16777619);
    }
    const lastH = hs.length ? (hs[0]?.id || hs[hs.length - 1]?.id || "") : "";
    h = fnvHashStr(h, lastH);
    const fp = `${workers.length}:${agents.length}:${hs.length}:${h >>> 0}`;
    _stWfpCache = { wRef: workers, wLen: workers.length, aRef: agents, aLen: agents.length, hRef: hs, hLen: hs.length, fp };
    return fp;
  }
  const isPeerRef = (raw) => typeof raw === "string" && (raw.startsWith("peer:") || raw.startsWith("peer-req:"));
  function parsePeerRef(raw) {
    if (typeof raw !== "string" || !raw.startsWith("peer:")) return null;
    const rest = raw.slice(5);
    if (!rest) return null;
    const idx = rest.indexOf(":");
    const peerId = (idx >= 0 ? rest.slice(0, idx) : rest).trim();
    const topicId = idx >= 0 ? rest.slice(idx + 1).trim() : "";
    return peerId ? { peerId, topicId } : null;
  }
  function extractPeerNameFromEventText(text) {
    const s = String(text || "").trim();
    if (!s) return "";
    let m = /^已发(?:协查|协助|交接|知会|回信|回执)给\s*(.+?)(?:（[^）]*）)?\s*[：:]/.exec(s);
    if (m && m[1]) return m[1].trim();
    m = /^(?:Sent\s+(?:ask|assist|FYI|reply|ack)\s+to)\s+(.+?)(?:\s*\([^)]*\))?\s*:/i.exec(s);
    if (m && m[1]) return m[1].trim();
    m = /^(.+?)\s*(?:发来(?:协查|协助|交接|知会|回信|回执)|回执)(?:（[^）]*）)?\s*[：:]/.exec(s);
    if (m && m[1]) return m[1].trim();
    m = /^(.+?)\s+(?:sent\s+an?\s+(?:ask|assist|FYI|reply|ack)|acknowledged)/i.exec(s);
    if (m && m[1]) return m[1].trim();
    m = /^已通过\s*(.+?)\s*的好狗友申请/.exec(s);
    if (m && m[1]) return m[1].trim();
    m = /^(.+?)\s*已通过你的好狗友申请/.exec(s);
    if (m && m[1]) return m[1].trim();
    return "";
  }
  const peerThreadKey = (raw) => {
    const s = typeof raw === "string" ? raw.trim() : "";
    if (!s.startsWith("peer:")) return "";
    const rest = s.slice(5);
    const sep = rest.indexOf(":");
    return sep > 0 && sep < rest.length - 1 ? s : "";
  };
  function computeReplyThreads(allEntries) {
    const entries = allEntries || [];
    const cacheKey = `${curLang()}|${entriesFingerprint(entries)}|${knownWorkersFingerprint()}`;
    if (_replyThreadsCache.val && _replyThreadsCache.key === cacheKey) {
      return _replyThreadsCache.val;
    }
    const byId = new Map();
    const entryOrder = new Map();
    const knownWorkers = new Set();
    const addKnownWorker = (raw) => {
      const name = typeof raw === "string" ? raw.trim() : "";
      if (!name || THREAD_IGNORED_WORKERS.has(name) || name.startsWith("h:") || isPeerRef(name)) return;
      knownWorkers.add(name);
    };
    const supWorkerByName = new Map();
    for (const w of sup.workers || []) {
      const name = typeof w?.name === "string" ? w.name.trim() : "";
      addKnownWorker(name);
      if (!name || name === ROUTER) continue;
      const prev = supWorkerByName.get(name);
      if (!prev) {
        supWorkerByName.set(name, w);
      } else {
        const prevEnded = !!prev.ended, curEnded = !!w.ended;
        if ((prevEnded && !curEnded) || (prevEnded === curEnded && (+new Date(w.created_at) || 0) >= (+new Date(prev.created_at) || 0))) {
          supWorkerByName.set(name, w);
        }
      }
    }
    const workerTopicByName = new Map();
    const workerOriginByName = new Map();
    const workerTopicByOrigin = new Map(); // origin_entry -> { topic, ended, createdAt }
    for (const [name, w] of supWorkerByName.entries()) {
      const wt = cleanTopicText(w?.topic);
      if (wt) workerTopicByName.set(name, wt);
      const wo = typeof w?.origin_entry === "string" ? w.origin_entry.trim() : "";
      if (wo) {
        workerOriginByName.set(name, wo);
        if (wt) {
          const curEnded = !!w.ended;
          const curAt = +new Date(w.created_at) || 0;
          const prev = workerTopicByOrigin.get(wo);
          if (!prev || (prev.ended && !curEnded) || (prev.ended === curEnded && curAt >= prev.createdAt)) {
            workerTopicByOrigin.set(wo, { topic: wt, ended: curEnded, createdAt: curAt });
          }
        }
      }
    }
    for (const a of state.agents || []) addKnownWorker(a?.name);
    for (const h of hist || []) addKnownWorker(h?.name);
    for (let i = 0; i < entries.length; i++) {
      const e = entries[i];
      const k = entryKey(e);
      if (k) {
        byId.set(k, e);
        entryOrder.set(k, i);
      }
      if (!e) continue;
      if (e.role === "event") {
        addKnownWorker(e.ref);
        addKnownWorker(e.worker);
      } else if (e.role === "collie" && e.re) {
        addKnownWorker(e.re.worker);
        if (e.re.kind === "trigger") addKnownWorker(e.re.from);
      }
    }
    const replyQuoteWorker = (m) => {
      if (!m || m.role !== "collie" || !m.re) return "";
      const q = m.re;
      const pick = (raw, requireKnown = false) => {
        const name = typeof raw === "string" ? raw.trim() : "";
        if (!name || THREAD_IGNORED_WORKERS.has(name) || name.startsWith("h:") || isPeerRef(name)) return "";
        if (requireKnown && !knownWorkers.has(name)) return "";
        return name;
      };
      const wDirect = pick(q.worker, false);
      if (wDirect) return wDirect;
      if (q.entry) {
        const target = byId.get(q.entry);
        if (target && target.role === "event") {
          const wEv = pick(target.ref, false) || pick(target.worker, false) || pick(target.from, false);
          if (wEv) return wEv;
        }
      }
      if (q.kind === "trigger") {
        const wTrig = pick(q.from, false) || pick(q.who, true);
        if (wTrig) return wTrig;
      }
      const wFrom = pick(q.from, true);
      if (wFrom) return wFrom;
      if (!q.entry || !byId.has(q.entry)) {
        const wWho = pick(q.who, true);
        if (wWho) return wWho;
      }
      return "";
    };
    const parentOf = (m) => {
      const pid = m?.re?.entry;
      if (!pid) return "";
      const target = byId.get(pid);
      if (target) return (target.role === "user" || target.role === "collie") ? pid : "";
      if (m.re.worker || m.re.kind === "trigger") return "";
      if (m.re.from && knownWorkers.has(String(m.re.from).trim())) return "";
      if (m.re.who && knownWorkers.has(String(m.re.who).trim())) return "";
      return pid;
    };
    const knownWorkerNames = [...knownWorkers];
    const knownNamesKey = knownWorkerNames.join("\0");
    const missingRoots = new Map();
    const mergedRoot = new Map(); // entryKey -> origin thread rootId (for worker-report & peer-topic replies)
    const workerReportOf = new Map(); // entryKey -> worker name (for Collie replies quoting a worker report)
    const originRootByWorker = new Map(); // worker name -> origin thread rootId
    const originRootByPeerThread = new Map(); // peer:<id>:<topic> -> origin thread rootId
    const peerThreadOf = (m) => {
      if (!m) return "";
      const direct = peerThreadKey(m.ref);
      if (direct) return direct;
      if (m.re?.entry) {
        const target = byId.get(m.re.entry);
        if (target) {
          const tPeer = peerThreadKey(target.ref);
          if (tPeer) return tPeer;
        }
      }
      return "";
    };
    const resolvedRootCache = new Map();
    const resolveRoot = (id) => {
      if (resolvedRootCache.has(id)) return resolvedRootCache.get(id);
      let curId = id;
      const seen = new Set();
      while (curId && !seen.has(curId)) {
        seen.add(curId);
        if (mergedRoot.has(curId)) {
          curId = mergedRoot.get(curId);
          continue;
        }
        const cur = byId.get(curId);
        if (!cur) break;
        const pid = parentOf(cur);
        if (!pid) break;
        if (!byId.has(pid) && !missingRoots.has(pid)) {
          missingRoots.set(pid, {
            id: pid,
            who: cur.re?.who || tx("collie.historyMsg", "历史消息"),
            text: cur.re?.text || "",
            missing: true,
          });
        }
        curId = pid;
      }
      resolvedRootCache.set(id, curId);
      return curId;
    };
    const recordOrigin = (rawName, rootId) => {
      const name = typeof rawName === "string" ? rawName.trim() : "";
      if (!name || !rootId || !knownWorkers.has(name) || originRootByWorker.has(name)) return;
      originRootByWorker.set(name, rootId);
    };
    const recordActionOrigin = (act, rootId) => {
      if (!act || typeof act !== "object") return;
      if (Array.isArray(act)) { for (const x of act) recordActionOrigin(x, rootId); return; }
      recordOrigin(act.worker, rootId);
      recordOrigin(act.ref, rootId);
      recordOrigin(act.target, rootId);
      if (act.name && (!act.type || /spawn|worker|send|agent|report/i.test(String(act.type)))) {
        recordOrigin(act.name, rootId);
      }
    };
    const baseGroups = new Map();
    for (const m of entries) {
      if (!m || (m.role !== "user" && m.role !== "collie")) continue;
      const k = entryKey(m);
      if (!k) continue;
      const directPid = parentOf(m);
      const repW = !directPid ? replyQuoteWorker(m) : "";
      if (repW) workerReportOf.set(k, repW);
      const peerTh = peerThreadOf(m);
      let r;
      if (repW) {
        let existingOrigin = originRootByWorker.get(repW);
        if (!existingOrigin && workerOriginByName.has(repW)) {
          const origId = workerOriginByName.get(repW);
          const origEntry = origId ? byId.get(origId) : null;
          if (origEntry && (origEntry.role === "user" || origEntry.role === "collie")) {
            existingOrigin = resolveRoot(entryKey(origEntry));
            originRootByWorker.set(repW, existingOrigin);
          }
        }
        if (existingOrigin) {
          r = existingOrigin;
          mergedRoot.set(k, r);
          resolvedRootCache.set(k, r);
        } else {
          r = resolveRoot(k);
          originRootByWorker.set(repW, r);
        }
      } else if (!directPid && peerTh) {
        const existingPeerOrigin = originRootByPeerThread.get(peerTh);
        if (existingPeerOrigin) {
          r = existingPeerOrigin;
          mergedRoot.set(k, r);
          resolvedRootCache.set(k, r);
        } else {
          r = resolveRoot(k);
          originRootByPeerThread.set(peerTh, r);
        }
      } else {
        r = resolveRoot(k);
        if (peerTh && !originRootByPeerThread.has(peerTh)) {
          originRootByPeerThread.set(peerTh, r);
        }
      }
      recordOrigin(m.worker, r);
      recordOrigin(m.from, r);
      recordOrigin(m.ref, r);
      recordOrigin(m.re?.worker, r);
      recordActionOrigin(m.action, r);
      recordActionOrigin(m.actions, r);
      if (knownWorkerNames.length && originRootByWorker.size < knownWorkerNames.length && m.text) {
        const cleaned = cleanTextForWorkerMatch(m.text, m.role);
        if (cleaned) {
          const hits = matchWorkerNamesInText(cleaned, knownWorkerNames, knownNamesKey);
          for (let hi = 0; hi < hits.length; hi++) {
            const wName = hits[hi];
            if (!originRootByWorker.has(wName)) originRootByWorker.set(wName, r);
          }
        }
      }
      if (!baseGroups.has(r)) baseGroups.set(r, []);
      baseGroups.get(r).push(m);
    }
    const explicitTopicOf = (m) => {
      const direct = cleanTopicText(m?.topic);
      if (direct) return direct;
      const k = entryKey(m);
      const repW = k ? workerReportOf.get(k) : "";
      if (repW && workerTopicByName.has(repW)) return workerTopicByName.get(repW);
      return "";
    };
    const finalGroups = []; // { rootId, list, topic, topicKey, missingRoot, hasDirectTopic }
    const topicGroupByKey = new Map();
    for (const [baseRootId, list] of baseGroups.entries()) {
      let chainFirstTopic = "";
      const directByKey = new Map();
      const listKeySet = new Set();
      for (let i = 0; i < list.length; i++) {
        const m = list[i];
        const k = entryKey(m);
        if (k) listKeySet.add(k);
        const rawDirect = cleanTopicText(m?.topic);
        const tp = rawDirect || explicitTopicOf(m);
        if (tp) {
          directByKey.set(k, { tp, isDirect: !!rawDirect });
          if (!chainFirstTopic) chainFirstTopic = tp;
        }
      }
      if (!chainFirstTopic) {
        let wt = workerTopicByOrigin.get(baseRootId)?.topic || "";
        if (!wt) {
          for (let i = 0; i < list.length; i++) {
            const k = entryKey(list[i]);
            if (k && workerTopicByOrigin.has(k)) {
              wt = workerTopicByOrigin.get(k).topic;
              break;
            }
          }
        }
        if (wt) chainFirstTopic = wt;
      }
      if (!chainFirstTopic) {
        finalGroups.push({
          rootId: baseRootId,
          list,
          topic: "",
          topicKey: "",
          missingRoot: missingRoots.get(baseRootId) || null,
        });
        continue;
      }
      const partsByTk = new Map();
      for (let i = 0; i < list.length; i++) {
        const m = list[i];
        const k = entryKey(m);
        let chosen = directByKey.get(k) || null;
        if (!chosen) {
          let cur = m;
          const seen = new Set([k]);
          while (cur) {
            const pid = parentOf(cur);
            if (!pid || !listKeySet.has(pid) || seen.has(pid)) break;
            seen.add(pid);
            const hit = directByKey.get(pid);
            if (hit) {
              chosen = hit;
              break;
            }
            cur = byId.get(pid);
          }
        }
        const tp = chosen ? chosen.tp : chainFirstTopic;
        const isDirect = !!(chosen && chosen.isDirect);
        const tk = normalizeTopicKey(tp);
        let part = partsByTk.get(tk);
        if (!part) {
          part = { list: [], display: tp, isDirect };
          partsByTk.set(tk, part);
        } else if (isDirect) {
          part.display = tp;
          part.isDirect = true;
        }
        part.list.push(m);
      }
      for (const [tk, part] of partsByTk.entries()) {
        const coversBaseRoot = part.list.length === list.length
          || entryKey(part.list[0]) === baseRootId
          || (missingRoots.has(baseRootId) && part.list[0] === list[0]);
        const candRootId = coversBaseRoot ? baseRootId : entryKey(part.list[0]);
        const candMissingRoot = coversBaseRoot ? (missingRoots.get(baseRootId) || null) : null;
        let tg = topicGroupByKey.get(tk);
        if (!tg) {
          tg = {
            rootId: candRootId,
            list: part.list.slice(),
            topic: part.display,
            topicKey: tk,
            missingRoot: candMissingRoot,
            hasDirectTopic: part.isDirect,
          };
          topicGroupByKey.set(tk, tg);
          finalGroups.push(tg);
        } else {
          for (let i = 0; i < part.list.length; i++) tg.list.push(part.list[i]);
          if (part.isDirect || !tg.hasDirectTopic) {
            tg.topic = part.display;
            if (part.isDirect) tg.hasDirectTopic = true;
          }
          if (tg.list.length > 1) {
            tg.list.sort((a, b) => (entryOrder.get(entryKey(a)) ?? 0) - (entryOrder.get(entryKey(b)) ?? 0));
          }
        }
      }
    }
    const threads = new Map();
    const allThreads = new Map();
    const msgToRoot = new Map();
    const allMsgToRoot = new Map();
    for (let gi = 0; gi < finalGroups.length; gi++) {
      const grp = finalGroups[gi];
      const { rootId, list, topic, topicKey, missingRoot } = grp;
      const totalCount = missingRoot ? list.length + 1 : list.length;
      const root = byId.get(rootId) || null;
      let branchCount = 0;
      for (let i = 1; i < list.length; i++) {
        const prevK = entryKey(list[i - 1]);
        const pid = parentOf(list[i]);
        if (pid && pid !== prevK) branchCount++;
      }
      const latest = list[list.length - 1];
      const latestReply = latest && latest !== root ? latest : null;
      const replyCount = totalCount - 1;
      const rootRaw = root ? threadEntryPlainText(root) : (missingRoot?.text ? String(missingRoot.text) : threadEntryPlainText(list[0]));
      const rootSummary = root ? threadCleanText(root) : (missingRoot?.text ? firstCleanThreadLine(missingRoot.text) || collieNotifySummary(missingRoot.text) : threadCleanText(list[0]));
      const rootTitleSource = rootRaw || rootSummary;
      const rootFullTitle = threadFullTitleText(rootTitleSource, rootSummary);
      const hasInPlace = list.some((x) => !!x?.in_place);
      const title = topic || threadTitleFromText(rootTitleSource);
      const fullTitle = topic || rootFullTitle;
      const previewSource = latestReply || (topic ? latest : null);
      const thObj = {
        rootId,
        root,
        missingRoot,
        list,
        latest,
        replyCount,
        totalCount,
        branchCount,
        hasInPlace,
        topic,
        topicKey,
        title,
        fullTitle,
        preview: previewSource ? threadPreviewFromEntry(previewSource, { title, fullTitle }) : "",
      };
      allThreads.set(rootId, thObj);
      for (const x of list) allMsgToRoot.set(entryKey(x), rootId);
      if (totalCount < 3 && !(totalCount >= 2 && (hasInPlace || !!topic))) continue;
      threads.set(rootId, thObj);
      for (const x of list) msgToRoot.set(entryKey(x), rootId);
    }
    for (const [wName, rId] of originRootByWorker.entries()) {
      const mapped = allMsgToRoot.get(rId);
      if (mapped && mapped !== rId) originRootByWorker.set(wName, mapped);
    }
    for (const [pKey, rId] of originRootByPeerThread.entries()) {
      const mapped = allMsgToRoot.get(rId);
      if (mapped && mapped !== rId) originRootByPeerThread.set(pKey, mapped);
    }
    const out = { byId, threads, allThreads, msgToRoot, allMsgToRoot, parentOf, workerReportOf, originRootByWorker, originRootByPeerThread };
    _replyThreadsCache = { key: cacheKey, val: out };
    return out;
  }
