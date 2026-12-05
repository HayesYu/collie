  const CHATTER = /\s(完成了一轮|等你确认|已停止|已退出|回来了（herdr 恢复了它的窗格）)$/;
  const WORKER_ERR_CHATTER = /\s(?:出错了(?:（已自动重试\s*\d+\s*次）)?[：:]|的\s+\S+\s+没有跑起来（或已退出），任务没发出去)/;
  const WORKER_SLEEP_CHATTER = /^已自动休眠\s+\S+/;
  const WORKER_REPORT_EVENT = /\s(?:回报[：:]|reported:)/i;
  const INTERNAL_MAINT_EVENT = /^(?:Collie\s+(?:睡一会儿|醒了|的上下文|换了一个新会话|卡住了\s+\d+\s+分钟|新模型配置已保存)|Hub\s+重启后已自动清理上次未完成的整理记忆工作区|Collie\s+(?:switched to a new session|is handing over|is dreaming|woke up|context))/i;
  const isPeerEventRef = (ref) => {
    const r = String(ref || "");
    return r.startsWith("peer:") || r.startsWith("peer-req:");
  };
  const workerChatter = (e) => e.ref && e.ref !== ROUTER && !isPeerEventRef(e.ref) && (
    ((e.tone === "done" || e.tone === "info" || e.tone === "blocked") && CHATTER.test(e.text)) ||
    (e.tone === "info" && WORKER_SLEEP_CHATTER.test(e.text)) ||
    (e.tone === "error" && WORKER_ERR_CHATTER.test(e.text))
  );
  const workerReportEvent = (e) => !!(
    e && e.role === "event" && e.ref && e.ref !== ROUTER && !isPeerEventRef(e.ref) &&
    e.tone !== "spawn" && e.tone !== "error" && e.tone !== "blocked" &&
    WORKER_REPORT_EVENT.test(String(e.text || ""))
  );
  const internalMaintEvent = (e) => !!(
    e && e.role === "event" && e.tone === "info" && !isPeerEventRef(e.ref) &&
    INTERNAL_MAINT_EVENT.test(String(e.text || ""))
  );
  const isHiddenSuperEntry = (e) => {
    if (!e) return true;
    if (e.role === "user" && e.in_place && e.re?.entry) return true;
    if (e.ref === ROUTER && e.tone === "info" && e.role !== "user" && e.role !== "collie") return true;
    if (e.role === "event" && (workerChatter(e) || workerReportEvent(e) || internalMaintEvent(e))) return true;
    return false;
  };
  const isSubstantiveUnread = (e) => {
    if (!e || !e.id || isHiddenSuperEntry(e)) return false;
    if (e.role === "collie") return true;
    if (e.role === "event" && (e.tone === "error" || e.tone === "blocked")) return true;
    return false;
  };
  let _unreadInfoCache = { key: "", val: { firstUnreadId: "", count: 0 } };
  function computeUnreadInfo(allEntries = liveChatEntries(), cursorId = readCursorId) {
    const curN = entryIdNum(cursorId);
    if (curN <= 0) return { firstUnreadId: "", count: 0 };
    const entries = allEntries || [];
    const key = `${curN}|${entriesFingerprint(entries)}`;
    if (key === _unreadInfoCache.key) return _unreadInfoCache.val;
    let firstUnreadId = "", count = 0;
    for (const e of entries) {
      if (!isSubstantiveUnread(e)) continue;
      if (entryIdNum(e.id) > curN) {
        if (!firstUnreadId) firstUnreadId = e.id;
        count++;
      }
    }
    const val = { firstUnreadId, count };
    _unreadInfoCache = { key, val };
    return val;
  }
  function findUnreadRowEl(box, id) {
    if (!box || !id) return null;
    const eid = CSS.escape(id);
    const el = box.querySelector(`.msg[data-id="${eid}"], .event[data-id="${eid}"]`);
    if (!el) return null;
    return el.closest(".say, .mine") || el;
  }
  const routerQueued = () => sup.queued_router ?? sup.queued;
  var pendingSays = [];
  let pendingSaySeq = 0;
  const promotedPendingKeys = new Map();
  const stickyRenderedQuotes = new Map();
  const STICKY_QUOTE_MAX = 600;
  function recordStickyQuote(key, entrySig, qi) {
    if (!key || !qi) return;
    if (stickyRenderedQuotes.has(key)) stickyRenderedQuotes.delete(key);
    else if (stickyRenderedQuotes.size >= STICKY_QUOTE_MAX) {
      const oldest = stickyRenderedQuotes.keys().next().value;
      if (oldest !== undefined) stickyRenderedQuotes.delete(oldest);
    }
    stickyRenderedQuotes.set(key, { entrySig, qi });
  }
  function rememberPromotedPending(realId, localId) {
    if (!realId || !localId) return;
    if (promotedPendingKeys.size >= 64) {
      promotedPendingKeys.delete(promotedPendingKeys.keys().next().value);
    }
    promotedPendingKeys.set(realId, localId);
    if (superAnimatedKeys.has(localId)) markSuperAnimatedKey(realId);
    if (stickyRenderedQuotes.has(localId)) {
      const rec = stickyRenderedQuotes.get(localId);
      stickyRenderedQuotes.delete(localId);
      if (!stickyRenderedQuotes.has(realId)) stickyRenderedQuotes.set(realId, rec);
    }
  }
  let activeThreadRoot = null;
  let activeThreadAnchor = "";
  let drawerReplyTarget = null;
  let pendingOpenThread = null;
  let pendingOpenWorker = null;
  let tdLastSig = "";
  let tdLastCount = 0;
  let tdForceScroll = false;
  const tdRootFetchTried = new Set();
  const ICON_TOPIC = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M15.5 11a2 2 0 0 1-2 2H7l-3.5 3V6a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2z"/><path d="M15.5 8.5h3a2 2 0 0 1 2 2V20L17 17h-6.5a2 2 0 0 1-2-2v-2"/></svg>`;
  const ICON_RE_CHEV = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 6l6 6-6 6"/></svg>`;
  const ICON_TD_REPLY = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 14L4 9l5-5"/><path d="M20 20v-7a4 4 0 0 0-4-4H4"/></svg>`;
  const ICON_TD_LOCATE = `<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="3"/><path d="M12 3v3M12 18v3M3 12h3M18 12h3"/></svg>`;
  const ICON_TD_USER = `<svg viewBox="0 0 64 64" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M18.2 24.4c.4-6.8 5.2-11.2 14.4-11.4 7.2-.2 12.2 2.5 13.8 8.3"/><path d="M18.2 24.4c9.2-3.2 22.2-4.2 35-2.4"/><path d="M43.2 21.5c.2 2.4.8 4.2 3.6 7.4.6.7.1 1.7-.9 2l-2 .5c.2 2.8-.8 5.2-3.6 6.4-2.8 1.2-6.4 1-9.2-.3"/><path d="M20.2 24c-1.6 3.8-1.2 7.8 1.8 10.4"/><path d="M24.2 35.2c.2 2.4-.2 4.6-.8 6.4-5.4 2-9.2 5.8-10.9 11.9"/><path d="M23.4 41.6c4.2 3.6 10.2 3.8 15.2.6 4.6 2.1 8.5 5.6 10.9 11.3"/></g><circle cx="39.4" cy="27.2" r="1.45" fill="currentColor" stroke="none"/></svg>`;
  const entryKey = (e) => (e && (e.id || e._localId)) || "";
  // @@MSG_GROUP_BOUNDARY_START@@
  const COLLIE_CONT_MAX_GAP_MS = 10 * 60 * 1000;
  function collieQuoteTargetKey(re) {
    if (!re || typeof re !== "object") return "";
    if (re.entry) return "entry:" + re.entry;
    if (re.worker) return "worker:" + re.worker;
    const who = String(re.who || "").trim();
    const text = String(re.text || "").trim().slice(0, 80);
    return who || text ? "quote:" + who + "|" + text : "";
  }
  function collieEntryHasDecisionCard(e) {
    return !!e && e.role === "collie" &&
      ((Array.isArray(e.options) && e.options.length > 0) || !!e.check);
  }
  function collieGroupBoundary(prev, cur) {
    if (!cur || cur.role !== "collie") return { join: false, reason: "not-collie" };
    if (!prev || prev.role !== "collie") return { join: false, reason: "not-consecutive" };
    if (prev.threadRoot && prev.threadRoot !== (cur.threadRoot || "")) return { join: false, reason: "thread-boundary" };
    if (cur.hasDecisionCard) return { join: false, reason: "decision-card-current" };
    if (prev.hasDecisionCard) return { join: false, reason: "decision-card-prev" };
    if (cur.hasSourceBadge) return { join: false, reason: "source-badge" };
    if (cur.quoteVisible) return { join: false, reason: "quote-bar" };
    const curTarget = collieQuoteTargetKey(cur.re);
    const prevTarget = collieQuoteTargetKey(prev.re);
    const redundantSelfQuote = !!cur.re && !!cur.re.entry && cur.re.entry === prev.key;
    if (!redundantSelfQuote) {
      if (curTarget && prevTarget && curTarget !== prevTarget) {
        return { join: false, reason: "reply-target" };
      }
      if (curTarget && !prevTarget) return { join: false, reason: "reply-target" };
    }
    const gap = (cur.at || 0) - (prev.at || 0);
    if (cur.at && prev.at && gap > COLLIE_CONT_MAX_GAP_MS) {
      return { join: false, reason: "time-gap" };
    }
    return { join: true, reason: "same-run" };
  }
  // @@MSG_GROUP_BOUNDARY_END@@
  function cleanSourceBadgeLabel(raw) {
    const s = String(raw ?? "")
      .replace(/[\r\n\t]+/g, " ")
      .replace(/[\u0000-\u001F\u007F]+/g, "")
      .replace(/\s+/g, " ")
      .trim();
    if (!s) return "";
    const chars = Array.from(s);
    return chars.length > 80 ? chars.slice(0, 80).join("").trim() : s;
  }
  function isBlockedSourceScheme(scheme) {
    return /^(?:javascript|data|vbscript|file|blob|about|chrome|chrome-extension|chrome-search|chrome-untrusted|edge|view-source|moz-extension|safari-extension|safari-web-extension|devtools|filesystem|ftp|ftps|ws|wss|jar|wyciwyg|ms-msdt|search-ms|jscript|livescript)$/.test(scheme);
  }
  function parseSafeSourceUrl(rawUrl) {
    const raw = String(rawUrl ?? "").trim();
    if (!raw || raw.length > 2048 || /[\u0000-\u0020\u007F-\u009F\s]/.test(raw)) return "";
    const sm = raw.match(/^([a-zA-Z][a-zA-Z0-9+.-]*):\/\//);
    if (!sm) return "";
    const scheme = sm[1].toLowerCase();
    if (isBlockedSourceScheme(scheme)) return "";
    const after = raw.slice(sm[0].length);
    if (!after) return "";
    const authEnd = after.search(/[/?#]/);
    const authority = authEnd >= 0 ? after.slice(0, authEnd) : after;
    if (/[\\@]/.test(authority)) return "";
    let parsed;
    try { parsed = new URL(raw); } catch { return ""; }
    if (parsed.protocol !== `${scheme}:` || parsed.username || parsed.password) return "";
    if (scheme === "http" || scheme === "https") {
      if (!parsed.hostname) return "";
    } else {
      if (parsed.host && !parsed.hostname) return "";
      const pathTrimmed = String(parsed.pathname || "").replace(/^\/+/, "");
      if (!parsed.hostname && !pathTrimmed) return "";
    }
    const href = parsed.href;
    if (!href || href.length > 2048) return "";
    return href;
  }
  function isNativeAppSourceUrl(rawUrl) {
    const safe = parseSafeSourceUrl(rawUrl);
    return !!safe && !/^https?:\/\//i.test(safe);
  }
  function srcExtIconHtml(cls) {
    return `<svg class="${cls}" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5.5 10.5 11 5M6.5 5H11v4.5"/></svg>`;
  }
  function renderSourceBadgeHtml(e, extraCls = "") {
    if (!e || typeof e !== "object") return "";
    const label = cleanSourceBadgeLabel(e.source_label);
    if (!label) return "";
    const safeHref = parseSafeSourceUrl(e.source_url);
    const cls = extraCls ? `src-badge ${extraCls}` : "src-badge";
    const ico = `<svg class="src-badge-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="8" cy="8" r="1.6" fill="currentColor" stroke="none"/><path d="M5.1 10.9a4.1 4.1 0 0 1 0-5.8M10.9 5.1a4.1 4.1 0 0 1 0 5.8"/></svg>`;
    if (safeHref) {
      const isNative = isNativeAppSourceUrl(safeHref);
      const safariHandoff = typeof isIOSSafari === "function"
        ? isIOSSafari()
        : (isIOSWebKit() && !(typeof navigator !== "undefined" && /CriOS\/|FxiOS\/|EdgiOS\//i.test(String(navigator.userAgent || ""))));
      const linkAttrs = isNative
        ? `target="_self" rel="noreferrer" data-source-native="1"${e.source_handoff ? ` data-source-handoff="1"` : ""}`
        : (e.source_handoff && safariHandoff
          ? `rel="noreferrer" data-source-handoff="1"`
          : `target="_blank" rel="noopener noreferrer"${e.source_handoff ? ` data-source-handoff="1"` : ""}`);
      return `<a class="${cls} is-link" href="${esc(safeHref)}" ${linkAttrs} title="${esc(tx("collie.sourceOpenTitle", "{label} — 打开原消息", { label }))}" aria-label="${esc(tx("collie.sourceOpenAria", "{label} · 打开原消息", { label }))}">${ico}<span class="src-badge-lbl">${esc(label)}</span>${srcExtIconHtml("src-badge-ext")}</a>`;
    }
    return `<span class="${cls}" title="${esc(label)}">${ico}<span class="src-badge-lbl">${esc(label)}</span></span>`;
  }
  function resolveEntrySourceTarget(e, entryById = null) {
    if (!e || typeof e !== "object") return null;
    const ownUrl = parseSafeSourceUrl(e.source_url);
    if (ownUrl) return { url: ownUrl, label: cleanSourceBadgeLabel(e.source_label), handoff: !!e.source_handoff, inherited: false };
    const re = e.re;
    if (!re || typeof re !== "object") return null;
    const pid = typeof re.entry === "string" ? re.entry : "";
    const parent = pid ? (entryById?.get?.(pid) || (typeof chatEntries === "function" ? chatEntries().find((x) => x?.id === pid) : null)) : null;
    const pUrl = parent ? parseSafeSourceUrl(parent.source_url) : "";
    if (pUrl) return { url: pUrl, label: cleanSourceBadgeLabel(parent.source_label) || cleanSourceBadgeLabel(re.source_label), handoff: !!(parent.source_handoff || re.source_handoff), inherited: true };
    const reUrl = parseSafeSourceUrl(re.source_url);
    return reUrl ? { url: reUrl, label: cleanSourceBadgeLabel(re.source_label), handoff: !!re.source_handoff, inherited: true } : null;
  }
  function resolveCopyOpenTarget(e, entryById = null) {
    if (!e || e.no_copy_open === true) return null;
    return resolveEntrySourceTarget(e, entryById);
  }
  var _copyOpenUsedList = null;
  var _copyOpenUsedSet = null;
  var _copyOpenFlashTimers = null;
  function loadCopyOpenUsed() {
    if (_copyOpenUsedSet) return _copyOpenUsedSet;
    const list = [];
    const seen = new Set();
    try {
      const raw = typeof localStorage !== "undefined" ? localStorage.getItem("collie.copyOpenUsed") : null;
      const parsed = raw ? JSON.parse(raw) : null;
      if (Array.isArray(parsed)) {
        for (let i = parsed.length - 1; i >= 0; i--) {
          const id = typeof parsed[i] === "string" ? parsed[i].trim() : "";
          if (!id || seen.has(id)) continue;
          seen.add(id);
          list.unshift(id);
          if (list.length >= 200) break;
        }
      }
    } catch {}
    _copyOpenUsedList = list;
    _copyOpenUsedSet = new Set(list);
    return _copyOpenUsedSet;
  }
  function isCopyOpenUsed(entryId) {
    const id = typeof entryId === "string" ? entryId.trim() : "";
    if (!id) return false;
    return loadCopyOpenUsed().has(id);
  }
  function markCopyOpenUsed(entryId) {
    const id = typeof entryId === "string" ? entryId.trim() : "";
    if (!id) return false;
    loadCopyOpenUsed();
    if (_copyOpenUsedSet.has(id)) {
      const idx = _copyOpenUsedList.indexOf(id);
      if (idx >= 0) _copyOpenUsedList.splice(idx, 1);
    }
    _copyOpenUsedList.push(id);
    if (_copyOpenUsedList.length > 200) {
      const dropped = _copyOpenUsedList.splice(0, _copyOpenUsedList.length - 200);
      for (const oldId of dropped) _copyOpenUsedSet.delete(oldId);
    }
    _copyOpenUsedSet.add(id);
    try {
      if (typeof localStorage !== "undefined") {
        localStorage.setItem("collie.copyOpenUsed", JSON.stringify(_copyOpenUsedList));
      }
    } catch {}
    return true;
  }
  function copyOpenIconHtml(used) {
    if (used) {
      return `<svg class="co-ico co-ico-check" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 6 9 17l-5-5"/></svg>`;
    }
    return `<svg class="co-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/></svg>`;
  }
  function copyOpenBtnMeta(target, used) {
    const label = target?.label ? cleanSourceBadgeLabel(target.label) : "";
    if (used) {
      const lbl = tx("collie.copyAndOpenDone", "已复制");
      const title = label
        ? tx("collie.copyAndOpenDoneTargetTitle", "已复制并跳转（点击可再次复制并打开来源：{label}）", { label })
        : tx("collie.copyAndOpenDoneTitle", "已复制并跳转（点击可再次复制并打开来源链接）");
      const aria = label ? tx("collie.copyAndOpenDoneTargetAria", "已复制 · {label}", { label }) : lbl;
      return { lbl, title, aria, label };
    }
    const lbl = tx("collie.copyAndOpen", "复制并跳转");
    const title = label
      ? tx("collie.copyAndOpenTargetTitle", "复制回复正文并打开来源：{label}", { label })
      : tx("collie.copyAndOpenTitle", "复制回复正文并打开来源链接");
    const aria = label ? tx("collie.copyAndOpenTargetAria", "复制并跳转 · {label}", { label }) : lbl;
    return { lbl, title, aria, label };
  }
  function applyCopyOpenBtnState(btn, used, target = null, flash = false) {
    if (!btn) return;
    const isUsed = !!used;
    const label = target?.label || btn.dataset?.sourceLabel || "";
    const meta = copyOpenBtnMeta({ label }, isUsed);
    btn.classList?.toggle("is-copied", isUsed);
    if (isUsed) btn.setAttribute?.("data-copy-open-used", "1");
    else btn.removeAttribute?.("data-copy-open-used");
    btn.setAttribute?.("title", meta.title);
    btn.setAttribute?.("aria-label", meta.aria);
    const lblEl = btn.querySelector?.(".co-lbl");
    if (lblEl && lblEl.textContent !== meta.lbl) lblEl.textContent = meta.lbl;
    const oldIco = btn.querySelector?.(".co-ico");
    const wantCheck = isUsed;
    const hasCheck = !!oldIco?.classList?.contains("co-ico-check");
    if (oldIco && wantCheck !== hasCheck && typeof document !== "undefined" && document.createElement) {
      const wrap = document.createElement("span");
      wrap.innerHTML = copyOpenIconHtml(isUsed);
      const nextIco = wrap.firstElementChild;
      if (nextIco && oldIco.parentNode) oldIco.parentNode.replaceChild(nextIco, oldIco);
    }
    if (flash && btn.classList) {
      if (!_copyOpenFlashTimers) _copyOpenFlashTimers = new WeakMap();
      const prev = _copyOpenFlashTimers.get(btn);
      if (prev) clearTimeout(prev);
      btn.classList.remove("is-just-copied");
      void btn.offsetWidth;
      btn.classList.add("is-just-copied");
      _copyOpenFlashTimers.set(btn, setTimeout(() => {
        btn.classList.remove("is-just-copied");
        _copyOpenFlashTimers?.delete(btn);
      }, 1400));
    }
  }
  function syncCopyOpenButtons(entryId, target = null, flash = false) {
    const id = typeof entryId === "string" ? entryId.trim() : "";
    if (!id || typeof document === "undefined" || !document.querySelectorAll) return;
    const used = isCopyOpenUsed(id);
    const sel = typeof CSS !== "undefined" && CSS.escape
      ? `[data-copy-open="${CSS.escape(id)}"]`
      : `[data-copy-open="${id.replace(/["\\]/g, "\\$&")}"]`;
    for (const btn of document.querySelectorAll(sel)) {
      applyCopyOpenBtnState(btn, used, target, flash);
    }
  }
  function renderCopyOpenBtnHtml(entryId, target, variant = "main", opts = null) {
    const safeHref = entryId && target ? parseSafeSourceUrl(target.url) : "";
    if (!safeHref) return "";
    const used = typeof isCopyOpenUsed === "function" && isCopyOpenUsed(entryId);
    const meta = copyOpenBtnMeta(target, used);
    const copyIco = copyOpenIconHtml(used);
    const baseCls = variant === "drawer" ? "td-act td-copy-open" : "copy-open-btn";
    const primaryCls = opts?.primary ? " is-check-primary" : "";
    const cls = `${baseCls}${primaryCls}${used ? " is-copied" : ""}`;
    const labelAttr = meta.label ? ` data-source-label="${esc(meta.label)}"` : "";
    const usedAttr = used ? ` data-copy-open-used="1"` : "";
    return `<button type="button" class="${cls}" data-copy-open="${esc(entryId)}" data-source-url="${esc(safeHref)}"${target.handoff ? ` data-source-handoff="1"` : ""}${labelAttr}${usedAttr} title="${esc(meta.title)}" aria-label="${esc(meta.aria)}">${copyIco}<span class="co-lbl">${esc(meta.lbl)}</span>${srcExtIconHtml("co-ext")}</button>`;
  }
  function markdownToChatPlainText(raw) {
    const src = String(raw ?? "").replace(/\r\n?/g, "\n");
    if (!src.trim()) return "";

    function cleanInline(text, sharedSlots = null) {
      let s = String(text || "");
      const slots = sharedSlots || [];
      const isRoot = !sharedSlots;
      const hold = (val) => {
        const id = slots.length;
        slots.push(val);
        return `\uE000${id}\uE001`;
      };

      s = s.replace(/(`+)([^\n`][\s\S]*?)\1/g, (_m, _ticks, inner) => {
        let body = inner;
        if (body.length >= 2 && body.startsWith(" ") && body.endsWith(" ") && /[^ ]/.test(body)) {
          body = body.slice(1, -1);
        }
        return hold(body);
      });

      function replaceLinks(str) {
        let out = "";
        for (let i = 0; i < str.length; ) {
          const isImg = str[i] === "!" && str[i + 1] === "[";
          if (isImg || str[i] === "[") {
            const labelStart = isImg ? i + 2 : i + 1;
            let j = labelStart, brDepth = 1;
            while (j < str.length && brDepth > 0) {
              if (str[j] === "\\") { j += 2; continue; }
              if (str[j] === "[") brDepth++;
              else if (str[j] === "]") brDepth--;
              if (brDepth > 0) j++;
            }
            if (brDepth === 0 && str[j + 1] === "(") {
              const rawLabel = str.slice(labelStart, j);
              let k = j + 2, pDepth = 1;
              while (k < str.length && pDepth > 0) {
                if (str[k] === "\\") { k += 2; continue; }
                if (str[k] === "\n") break;
                if (str[k] === "(") pDepth++;
                else if (str[k] === ")") pDepth--;
                if (pDepth > 0) k++;
              }
              if (pDepth === 0) {
                const dest = str.slice(j + 2, k).trim();
                const destMatch = dest.match(/^<([^>\n]+)>/) || dest.match(/^(\S+)/);
                const url = destMatch ? destMatch[1] : dest;
                if (url) {
                  const rawLblTrim = rawLabel.trim();
                  if (!rawLblTrim || rawLblTrim === url) {
                    out += hold(url);
                  } else {
                    const cleanLbl = cleanInline(rawLabel, slots).trim();
                    if (!cleanLbl || cleanLbl === url) out += hold(url);
                    else out += `${cleanLbl} (${hold(url)})`;
                  }
                  i = k + 1;
                  continue;
                }
              }
            }
          }
          out += str[i++];
        }
        return out;
      }
      s = replaceLinks(s);

      s = s.replace(/<(https?:\/\/[^\s<>]+)>/g, (_m, u) => hold(u));
      s = s.replace(/https?:\/\/[^\x00-\x20<>()\uE000\uE001\x7f-\uffff]+/g, (u) => hold(u));

      s = s.replace(/\\([\\`*_{}[\]()#+\-.!~|<>])/g, (_m, ch) => hold(ch));

      s = s.replace(/<br\s*\/?>/gi, "\n");
      s = s.replace(/<\/?(?:details|summary|strong|em|b|i|code|del|s|mark|kbd)(?:\s[^>]*)?>/gi, "");

      for (let pass = 0; pass < 3; pass++) {
        const prev = s;
        s = s.replace(/\*\*\*([^\s*](?:[^*\n]*?[^\s*])?)\*\*\*/g, "$1");
        s = s.replace(/(^|[^\w])___([^\s_](?:[^_\n]*?[^\s_])?)___(?=$|[^\w])/g, "$1$2");
        s = s.replace(/\*\*([^\s*](?:[^*\n]*?[^\s*])?)\*\*/g, "$1");
        s = s.replace(/(^|[^\w])__([^\s_](?:[^_\n]*?[^\s_])?)__(?=$|[^\w])/g, "$1$2");
        s = s.replace(/~~([^\s~](?:[^~\n]*?[^\s~])?)~~/g, "$1");
        s = s.replace(/(?<![A-Za-z0-9_=])==(?![=\s])([^\n]*?(?<![=\s]))==(?![A-Za-z0-9_=])/g, "$1");
        if (s === prev) break;
      }
      s = s.replace(/(^|[^A-Za-z0-9])\*\*(?=\S)/g, "$1");
      s = s.replace(/(?<=\S)\*\*(?=$|[^A-Za-z0-9])/g, "");
      for (let pass = 0; pass < 2; pass++) {
        const prev = s;
        s = s.replace(/(?<![\d*])\*([^\s*](?:[^*\n]*?[^\s*])?)\*(?![\d*])/g, "$1");
        if (s === prev) break;
      }
      for (let pass = 0; pass < 2; pass++) {
        const prev = s;
        s = s.replace(/(^|[^\w])_([^\s_](?:[^_\n]*?[^\s_])?)_(?=$|[^\w])/g, "$1$2");
        if (s === prev) break;
      }

      if (isRoot) {
        for (let pass = 0; pass < 4 && s.includes("\uE000"); pass++) {
          s = s.replace(/\uE000(\d+)\uE001/g, (_m, idx) => slots[Number(idx)] ?? "");
        }
      }
      return s;
    }

    const lines = src.split("\n");
    const out = [];
    const isTableSep = (line) => /^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)+\|?\s*$/.test(line);
    const parseTableRow = (line) => {
      const trimmed = line.trim().replace(/^\|/, "").replace(/\|$/, "");
      return trimmed
        .split(/(?<!\\)\|/)
        .map((c) => cleanInline(c.replace(/\\\|/g, "|")).replace(/[ \t]*\n[ \t]*/g, "\n").trim());
    };
    const textWidth = (str) => {
      let w = 0;
      for (const ch of String(str || "")) {
        const cp = ch.codePointAt(0);
        w += (cp >= 0x1100 && (
          cp <= 0x115f || cp === 0x2329 || cp === 0x232a ||
          (cp >= 0x2e80 && cp <= 0xa4cf && cp !== 0x303f) ||
          (cp >= 0xac00 && cp <= 0xd7a3) ||
          (cp >= 0xf900 && cp <= 0xfaff) ||
          (cp >= 0xfe10 && cp <= 0xfe6f) ||
          (cp >= 0xff00 && cp <= 0xff60) ||
          (cp >= 0xffe0 && cp <= 0xffe6) ||
          (cp >= 0x20000 && cp <= 0x3fffd)
        )) ? 2 : 1;
      }
      return w;
    };
    const indentRest = (val, pad) => String(val || "").replace(/\n/g, `\n${pad}`);
    const hasSentencePunct = (str) => {
      const noUrl = String(str || "").replace(/https?:\/\/\S+/g, "");
      return /[。！？；，]/.test(noUrl) ||
        /(?:,|;|[!?])(?:\s|$)/.test(noUrl) ||
        /(?<![0-9.])\.(?:\s+|$)/.test(noUrl);
    };
    const isContrastHeaderPair = (a, b) => {
      const x = String(a || "").trim();
      const y = String(b || "").trim();
      if (!x || !y) return false;
      const leftRe = /^(?:改动?前|优化前|修改前|现状|原方案|旧方案|旧版|之前|优点|优势|正面|before|old|pros)(?:[\s（(].*)?$/i;
      const rightRe = /^(?:改动?后|优化后|修改后|目标|新方案|新版|之后|缺点|劣势|不足|风险|反面|after|new|cons)(?:[\s（(].*)?$/i;
      return leftRe.test(x) && rightRe.test(y);
    };
    const cleanLabelKey = (s) => String(s || "").replace(/[:：]+$/, "").trim();
    const formatMetricsFence = (bodyLines) => {
      const formatted = [];
      for (const rawLine of bodyLines) {
        const t = String(rawLine || "").trim().replace(/^[-*•]\s+/, "");
        if (!t) continue;
        if (/^\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?$/.test(t)) continue;
        let label = "", value = "", delta = "";
        if (t.includes("|")) {
          const parts = t.replace(/^\|/, "").replace(/\|$/, "")
            .split(/(?<!\\)\|/)
            .map((s) => cleanInline(s.replace(/\\\|/g, "|")).replace(/[ \t]*\n[ \t]*/g, " ").trim());
          if (parts.length < 2) continue;
          label = cleanLabelKey(parts[0]);
          value = parts[1];
          delta = parts.slice(2).filter(Boolean).join(" · ");
        } else {
          const cm = t.match(/^([^:：]+?)\s*[:：]\s*(.+)$/);
          if (!cm) continue;
          label = cleanLabelKey(cleanInline(cm[1]).replace(/[ \t]*\n[ \t]*/g, " "));
          value = cleanInline(cm[2]).replace(/[ \t]*\n[ \t]*/g, " ").trim();
        }
        if (!label || !value) continue;
        formatted.push(delta ? `• ${label}：${value}（${delta}）` : `• ${label}：${value}`);
      }
      return formatted.length ? formatted : null;
    };
    const formatStepsFence = (bodyLines) => {
      const formatted = [];
      for (const rawLine of bodyLines) {
        const t = String(rawLine || "").trim();
        if (!t) continue;
        const sm = t.match(/^(?:(?:[-*•]|\d+[.)])\s+)?\[([xX~*! ])\]\s+(.+)$/);
        if (!sm) continue;
        const sig = sm[1];
        const mark = (sig === "x" || sig === "X") ? "✓" : sig === "!" ? "!" : "•";
        const parts = sm[2].trim()
          .split(/(?<!\\)\|/)
          .map((s) => cleanInline(s.replace(/\\\|/g, "|")).replace(/[ \t]*\n[ \t]*/g, " ").trim());
        const title = parts[0] || "";
        const note = parts.slice(1).filter(Boolean).join(" · ");
        if (!title) continue;
        formatted.push(note ? `${mark} ${cleanLabelKey(title) || title}：${note}` : `${mark} ${title}`);
      }
      return formatted.length ? formatted : null;
    };
    const formatTableBlock = (headerCells, bodyRows) => {
      let colCount = headerCells.length;
      for (const row of bodyRows) {
        if (row.length > colCount) colCount = row.length;
      }
      while (colCount > 0 && !headerCells[colCount - 1] && bodyRows.every((r) => !r[colCount - 1])) {
        colCount--;
      }
      const headers = headerCells.slice(0, colCount).map(cleanLabelKey);
      const rows = bodyRows.filter((r) => r.slice(0, colCount).some(Boolean));
      const res = [];
      if (!rows.length) {
        const nonEmptyHead = headers.filter(Boolean);
        if (nonEmptyHead.length) res.push(nonEmptyHead.join(" · "));
        return res;
      }
      if (colCount <= 1) {
        for (const r of rows) {
          const val = r[0] || "";
          if (val) res.push(`• ${indentRest(val, "  ")}`);
        }
        return res;
      }
      if (colCount === 2) {
        const h0 = headers[0] || "";
        const h1 = headers[1] || "";
        const hasTwoHeaders = Boolean(h0 && h1);
        const useLabeledTwoCol = hasTwoHeaders && (
          isContrastHeaderPair(h0, h1) ||
          rows.some((r) => {
            const c0 = r[0] || "";
            const c1 = r[1] || "";
            const w0 = textWidth(c0);
            const w1 = textWidth(c1);
            return c0.includes("\n") || c1.includes("\n") ||
              hasSentencePunct(c0) || hasSentencePunct(c1) ||
              /(?:：|:\s)/.test(cleanLabelKey(c0).replace(/https?:\/\/\S+/g, "")) ||
              w0 > 20 || w1 > 28 || (w0 + w1) > 38;
          })
        );
        for (const r of rows) {
          const c0 = r[0] || "";
          const c1 = r[1] || "";
          if (useLabeledTwoCol) {
            if (c0 && c1) {
              res.push(`• ${h0}：${indentRest(c0, "  ")}`);
              res.push(`  ${h1}：${indentRest(c1, "    ")}`);
            } else if (c0) {
              res.push(`• ${h0}：${indentRest(c0, "  ")}`);
            } else if (c1) {
              res.push(`• ${h1}：${indentRest(c1, "  ")}`);
            }
          } else {
            const c0Meaningful = Boolean(c0) && !/^[-—–]+$/.test(c0);
            if (c0Meaningful && c1) {
              if (c0.includes("\n") || c1.includes("\n")) {
                res.push(`• ${indentRest(c0, "  ")}`);
                res.push(`  ${h1 ? `${h1}：` : ""}${indentRest(c1, h1 ? "    " : "  ")}`);
              } else {
                res.push(`• ${cleanLabelKey(c0) || c0}：${c1}`);
              }
            } else if (c0Meaningful) {
              res.push(`• ${indentRest(c0, "  ")}`);
            } else if (c1) {
              res.push(h1 ? `• ${h1}：${indentRest(c1, "  ")}` : `• ${indentRest(c1, "  ")}`);
            }
          }
        }
        return res;
      }
      for (const r of rows) {
        const primary = r[0] || "";
        const details = [];
        for (let k = 1; k < colCount; k++) {
          const val = r[k] || "";
          if (!val) continue;
          const hdr = headers[k] || "";
          details.push({ hdr, val });
        }
        if (!details.length) {
          if (primary) res.push(`• ${indentRest(primary, "  ")}`);
          continue;
        }
        const detailPairs = details.map((d) => (d.hdr ? `${d.hdr}：${d.val}` : d.val));
        const inlineLine = primary
          ? `• ${primary}（${detailPairs.join("；")}）`
          : `• ${detailPairs.join("；")}`;
        const isLongRow =
          primary.includes("\n") ||
          hasSentencePunct(primary) ||
          details.some((d) => d.val.includes("\n") || hasSentencePunct(d.val) || textWidth(d.val) > 24) ||
          textWidth(inlineLine) > 58;
        if (!isLongRow) {
          res.push(inlineLine);
        } else if (primary) {
          res.push(`• ${indentRest(primary, "  ")}`);
          for (const d of details) {
            res.push(d.hdr ? `  ${d.hdr}：${indentRest(d.val, "    ")}` : `  ${indentRest(d.val, "  ")}`);
          }
        } else {
          for (let di = 0; di < details.length; di++) {
            const d = details[di];
            const prefix = di === 0 ? "• " : "  ";
            const contPad = d.hdr ? (di === 0 ? "  " : "    ") : "  ";
            res.push(d.hdr ? `${prefix}${d.hdr}：${indentRest(d.val, contPad)}` : `${prefix}${indentRest(d.val, contPad)}`);
          }
        }
      }
      return res;
    };

    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];

      const fm = line.match(/^( {0,3})(\x60{3,}|~{3,})(.*)$/);
      if (fm && !(fm[2][0] === "\x60" && fm[3].includes("\x60"))) {
        const fenceIndent = fm[1].length;
        const fenceCh = fm[2][0];
        const fenceLen = fm[2].length;
        const fenceTag = String(fm[3] || "").trim().split(/[\s:{}]/)[0].toLowerCase().replace(/^language-/, "");
        const closeRe = new RegExp(`^ {0,3}${fenceCh}{${fenceLen},}[ \\t]*$`);
        const bodyLines = [];
        let j = i + 1;
        while (j < lines.length && !closeRe.test(lines[j])) {
          let cl = lines[j];
          if (fenceIndent > 0) {
            let strip = 0;
            while (strip < fenceIndent && strip < cl.length && cl[strip] === " ") strip++;
            cl = cl.slice(strip);
          }
          bodyLines.push(cl);
          j++;
        }
        let special = null;
        if (fenceTag === "metrics") special = formatMetricsFence(bodyLines);
        else if (fenceTag === "steps") special = formatStepsFence(bodyLines);
        if (special) {
          for (const fl of special) out.push(fl);
        } else {
          for (const bl of bodyLines) out.push(bl.replace(/[ \t]+$/, ""));
        }
        i = j;
        continue;
      }

      if (/^\s*(?:[-*_](?:\s*[-*_]){2,}|={3,})\s*$/.test(line)) {
        out.push("");
        continue;
      }

      if (line.includes("|") && i + 1 < lines.length && isTableSep(lines[i + 1])) {
        const headerCells = parseTableRow(line);
        const bodyRows = [];
        i += 2;
        while (i < lines.length && lines[i].includes("|") && lines[i].trim() !== "") {
          if (!isTableSep(lines[i])) {
            const rowCells = parseTableRow(lines[i]);
            if (rowCells.some(Boolean)) bodyRows.push(rowCells);
          }
          i++;
        }
        for (const tl of formatTableBlock(headerCells, bodyRows)) out.push(tl);
        i--;
        continue;
      }

      let work = line;
      if (/^\s*>/.test(work)) {
        work = work.replace(/^\s*(?:>[ \t]?)+/, "");
        if (/^\s*\[!(?:NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*$/i.test(work)) continue;
        work = work.replace(/^\[!(?:NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*/i, "");
      }

      if (/^\s*<\/?(?:details|summary)(?:\s[^>]*)?>\s*$/i.test(work)) continue;
      work = work.replace(/^\s*<summary(?:\s[^>]*)?>([\s\S]*?)<\/summary>\s*$/i, "$1");

      const hm = work.match(/^\s{0,3}#{1,6}[ \t]+(.+?)(?:[ \t]+#+[ \t]*)?$/);
      if (hm) {
        out.push(cleanInline(hm[1]).replace(/[ \t]+$/, ""));
        continue;
      }

      const tm = work.match(/^([ \t]*)[-*+][ \t]+\[([ xX])\][ \t]+(.*)$/);
      if (tm) {
        const ind = tm[1].replace(/\t/g, "  ");
        const mark = tm[2].toLowerCase() === "x" ? "✓ " : "• ";
        out.push(ind + mark + cleanInline(tm[3]).replace(/[ \t]+$/, ""));
        continue;
      }

      const um = work.match(/^([ \t]*)[-*+][ \t]+(.*)$/);
      if (um) {
        const ind = um[1].replace(/\t/g, "  ");
        out.push(ind + "• " + cleanInline(um[2]).replace(/[ \t]+$/, ""));
        continue;
      }

      const om = work.match(/^([ \t]*\d+[.)])[ \t]+(.*)$/);
      if (om) {
        const ind = om[1].replace(/\t/g, "  ");
        out.push(ind + " " + cleanInline(om[2]).replace(/[ \t]+$/, ""));
        continue;
      }

      out.push(cleanInline(work).replace(/[ \t]+$/, ""));
    }

    return out
      .join("\n")
      .replace(/\n{3,}/g, "\n\n")
      .trim();
  }
  function formatCopyOpenPlainText(raw) {
    const rawText = String(raw ?? "").trim();
    if (!rawText) return "";
    const plain = (markdownToChatPlainText(rawText) || rawText).trim();
    if (!plain) return "";
    const body = plain.replace(/[ \t]*—[ \t]*Collie$/, "").trimEnd();
    return body ? `${body}\n\n— Collie` : "— Collie";
  }
  const threadWhoLabel = (e) => (e?.role === "user" ? tx("common.you", "你") : "Collie");
  const isWorkerActiveStatus = (w) => !!w && !w.ended && ["working", "starting", "waiting", "blocked", "retrying"].includes(workerStatus(w));
  const META_PAREN_TOKEN_RE = /^(?:claude|codex|agy|antigravity|doubao|cursor|pi|omp|oh-my-pi|shell|hub|local|mac|macbook|devbox|linux|darwin|amd64|arm64|worker|agent|main|worktree|v?\d+(?:\.\d+)*|#t\d+|t\d+)$/i;
  function isMetaParen(inner) {
    const parts = String(inner || "").split(/[\s·•\/,|｜\-—–+]+/).filter(Boolean);
    return !parts.length || parts.every((p) => META_PAREN_TOKEN_RE.test(p));
  }
  let _workerLookupCache = { ref: null, len: -1, byPane: new Map(), byName: new Map() };
  function getWorkerLookup() {
    const workers = sup.workers || [];
    if (_workerLookupCache.ref === workers && _workerLookupCache.len === workers.length) {
      return _workerLookupCache;
    }
    const byPane = new Map();
    const byName = new Map();
    for (const w of workers) {
      if (!w) continue;
      if (w.pane_id) {
        const prevP = byPane.get(w.pane_id);
        if (!prevP || (prevP.ended && !w.ended)) byPane.set(w.pane_id, w);
      }
      if (w.name) {
        const prevN = byName.get(w.name);
        if (!prevN || (prevN.ended && !w.ended) || (!!prevN.ended === !!w.ended && (+new Date(w.created_at) || 0) >= (+new Date(prevN.created_at) || 0))) {
          byName.set(w.name, w);
        }
      }
    }
    _workerLookupCache = { ref: workers, len: workers.length, byPane, byName };
    return _workerLookupCache;
  }
  function findWorkerForPane(paneId, v = null) {
    const { byPane, byName } = getWorkerLookup();
    const byP = paneId ? byPane.get(paneId) : null;
    if (byP && !byP.ended) return byP;
    for (const nm of [v?.name, v?.workspace_label]) {
      if (!nm || nm === ROUTER) continue;
      const byN = byName.get(nm);
      if (byN && !byN.ended && (!byN.pane_id || byN.pane_id === paneId)) return byN;
    }
    return byP || null;
  }
  function findWorkerForAgent(v) {
    if (!v || !v.is_agent || v.name === ROUTER) return null;
    const { byPane, byName } = getWorkerLookup();
    const byP = v.pane_id ? byPane.get(v.pane_id) : null;
    if (byP && !byP.ended) return byP;
    const byN = v.name ? byName.get(v.name) : null;
    if (!byP) return byN || null;
    if (!byN) return byP;
    if (!byN.ended) return byN;
    return (+new Date(byN.created_at) || 0) >= (+new Date(byP.created_at) || 0) ? byN : byP;
  }
  const _goalTaskCache = new Map();
  const GOAL_LABEL_RE = /^(?:任务目标|核心目标|目标|任务说明|任务|需求|目的|主题|工作目标|Task|Goal|Objective)\s*(?:[（(][^）)\n]{1,36}[）)])?\s*[:：]\s*(.+)$/i;
  const GOAL_HEAD_ONLY_RE = /^(?:任务目标|核心目标|目标|任务说明|目的|需求|工作目标|Goal|Objective|Task)\s*[:：]?\s*$/i;
  const SECTION_ONLY_RE = /^(?:背景|上下文|约束|注意|安全红线|交付物|要求|前置条件|验收标准|Context|Background|Constraints|Requirements|Deliverables)\s*[:：]?\s*$/i;
  const HEADING_SHELL_RE = /^\s*(?:#{1,6}\s+.*|\*\*[^*]{1,28}\*\*\s*[:：]?|【[^】]{1,18}】|\[[^\]]{1,18}\])$/;
  const TASK_PREAMBLE_RE = /^(?:You are worker\b|请先阅读|先阅读|先读|先看下?规范|并发隔离|隔离要求|安全红线|工作目录|路径|仓库|分支|注意|提醒|约束|背景|上下文|环境|Before you start|Note:|Context:)/i;
  const TASK_PATH_ONLY_RE = /^(?:~\/|\/[A-Za-z0-9_.\-/]+)\s*$/;
  const TASK_LEAD_BRACKET_RE = /^(?:【([^】\n]{2,36})】|（([^）\n]{2,36})）)\s*(.*)$/;
  function normIntentCmp(s) {
    return String(s || "").toLowerCase().replace(/[\s\-_·•:：,，.。()（）【】\[\]]+/g, "");
  }
  function isRedundantWithLabel(candidate, label) {
    const a = normIntentCmp(candidate), b = normIntentCmp(label);
    if (!a || !b) return false;
    if (a === b) return true;
    if (b.includes(a)) return true;
    if (a.startsWith(b) && (a.length - b.length) < 5) return true;
    return false;
  }
  function extractCleanIntent(rawTask, label = "") {
    const raw = String(rawTask || "")
      .replace(/\n+Local collaboration notes for worker[\s\S]*$/i, "")
      .trim();
    if (!raw) return "";
    const cleaned = stripFencedBlocks(raw, " ")
      .replace(/\[image:[^\]]+\]/g, " ")
      .replace(/\[([^\]\n]+)\]\([^)\n]+\)/g, "$1");
    const rawLines = cleaned.split(/\r?\n/);
    let expectGoalNext = false;
    const goalCands = [];
    const bodyCands = [];
    for (let i = 0; i < rawLines.length && (goalCands.length + bodyCands.length) < 12; i++) {
      const trimmed = rawLines[i].trim();
      if (!trimmed) continue;
      const plain = stripThreadMarkdownLine(trimmed);
      if (!plain) continue;
      const inlineM = plain.match(GOAL_LABEL_RE);
      if (inlineM && inlineM[1].trim()) {
        goalCands.push(inlineM[1].trim());
        expectGoalNext = false;
        continue;
      }
      const isMdHeading = /^\s*#{1,6}\s+/.test(trimmed);
      if (GOAL_HEAD_ONLY_RE.test(plain)) {
        expectGoalNext = true;
        continue;
      }
      if (SECTION_ONLY_RE.test(plain) || (isMdHeading && plain.length <= 16) || HEADING_SHELL_RE.test(trimmed)) {
        expectGoalNext = false;
        continue;
      }
      if (TASK_PREAMBLE_RE.test(plain) || TASK_PATH_ONLY_RE.test(plain)) {
        expectGoalNext = false;
        continue;
      }
      if (expectGoalNext) {
        goalCands.push(plain);
        expectGoalNext = false;
      } else {
        bodyCands.push(plain);
      }
    }
    const ordered = [...goalCands, ...bodyCands];
    for (const c of ordered) {
      if (!isRedundantWithLabel(c, label)) return c;
    }
    return "";
  }
  function extractGoalFromTask(rawTask) {
    const raw = String(rawTask || "").trim();
    if (!raw) return { goal: "", full: "" };
    const hit = _goalTaskCache.get(raw);
    if (hit !== undefined) return hit;
    const cleaned = stripFencedBlocks(raw, " ")
      .replace(/\n+Local collaboration notes for worker[\s\S]*$/i, "")
      .replace(/\[image:[^\]]+\]/g, " ")
      .replace(/\[([^\]\n]+)\]\([^)\n]+\)/g, "$1");
    const rawLines = cleaned.split(/\r?\n/);
    const lines = [];
    let promotedGoal = "";
    let expectGoalNext = false;
    for (let i = 0; i < rawLines.length && lines.length < 14; i++) {
      const trimmed = rawLines[i].trim();
      if (!trimmed) continue;
      const s = stripThreadMarkdownLine(trimmed);
      if (!s) continue;
      const gm = s.match(GOAL_LABEL_RE);
      if (gm && gm[1].trim()) {
        if (!promotedGoal) promotedGoal = gm[1].trim();
        expectGoalNext = false;
        lines.push(gm[1].trim());
        continue;
      }
      const isMdHeading = /^\s*#{1,6}\s+/.test(trimmed);
      if (GOAL_HEAD_ONLY_RE.test(s)) {
        expectGoalNext = true;
        continue;
      }
      if (SECTION_ONLY_RE.test(s) || (isMdHeading && s.length <= 16) || HEADING_SHELL_RE.test(trimmed)) {
        expectGoalNext = false;
        continue;
      }
      if (expectGoalNext && !promotedGoal) {
        promotedGoal = s;
        expectGoalNext = false;
      }
      lines.push(s);
    }
    let res;
    if (!lines.length) {
      res = { goal: "", full: "" };
    } else if (promotedGoal) {
      const full = lines.slice(0, 3).join(" ").trim();
      res = { goal: promotedGoal, full: full.length > 260 ? full.slice(0, 260) + "…" : full };
    } else {
      const isPreamble = (l) => TASK_PREAMBLE_RE.test(l) || TASK_PATH_ONLY_RE.test(l);
      const first = lines[0];
      const workerBracket = first.match(WORKER_TOPIC_PREFIX_RE);
      if (workerBracket) {
        const t = (workerBracket[2] || workerBracket[3] || "").trim();
        if (t && !isMetaParen(t)) {
          const rest = (workerBracket[4] || "").replace(/^[\s:：\-—–·•,，、]+/, "").trim();
          const full = rest ? `${t}：${rest}` : t;
          res = { goal: rest ? `${t} · ${rest}` : t, full };
        }
      }
      if (!res) {
        const leadBracket = first.match(TASK_LEAD_BRACKET_RE);
        if (leadBracket) {
          const t = (leadBracket[1] || leadBracket[2] || "").trim();
          if (t && !isMetaParen(t)) {
            const rest = (leadBracket[3] || "").replace(/^[\s:：\-—–·•,，、]+/, "").trim();
            const full = rest ? `${t}：${rest}` : t;
            res = { goal: rest ? `${t} · ${rest}` : t, full };
          }
        }
      }
      if (!res) {
        const natural = lines.find((l) => !isPreamble(l)) || first;
        const full = lines.slice(0, 3).join(" ").trim();
        res = { goal: natural, full: full.length > 260 ? full.slice(0, 260) + "…" : full };
      }
    }
    if (_goalTaskCache.size > 500) _goalTaskCache.clear();
    _goalTaskCache.set(raw, res);
    return res;
  }
  const _bracketTopicReCache = new Map();
  const _bracketTopicCache = new Map();
  function findWorkerBracketTopic(workerName, entries, minAtMs = 0) {
    if (!workerName || !entries?.length) return "";
    const cacheKey = `${workerName}|${minAtMs}|${entriesFingerprint(entries)}`;
    const hit = _bracketTopicCache.get(cacheKey);
    if (hit !== undefined) return hit;
    let re = _bracketTopicReCache.get(workerName);
    if (!re) {
      re = new RegExp(`(?:^|[^A-Za-z0-9_\\-/.\\\\])${escRegex(workerName)}[\`*\\s]*(?:（([^）\\n]{2,40})）|\\(([^)\\n]{2,40})\\))`);
      if (_bracketTopicReCache.size > 500) _bracketTopicReCache.clear();
      _bracketTopicReCache.set(workerName, re);
    }
    let out = "";
    for (let i = entries.length - 1; i >= 0; i--) {
      const e = entries[i];
      if (!e || (e.role !== "collie" && e.role !== "user") || !e.text) continue;
      if (!e.text.includes(workerName)) continue;
      if (minAtMs > 0) {
        const at = +new Date(e.at) || 0;
        if (at && at < minAtMs) continue;
      }
      const m = cleanTextForWorkerMatch(e.text, e.role).match(re);
      if (!m) continue;
      const t = stripThreadMarkdownLine(m[1] || m[2] || "");
      if (t && !isMetaParen(t)) { out = t; break; }
    }
    if (_bracketTopicCache.size > 500) _bracketTopicCache.clear();
    _bracketTopicCache.set(cacheKey, out);
    return out;
  }
  function agentTaskSummary(v, w = null, linkedThread = null, allEntries = null) {
    if (!v || !v.is_agent || v.name === ROUTER) return { short: "", full: "" };
    const entries = allEntries || chatEntries();
    const minAt = w?.created_at ? Math.max(0, (+new Date(w.created_at) || 0) - 5 * 60000) : 0;
    const bracketTopic = v.name
      ? (findWorkerBracketTopic(v.name, linkedThread?.list, 0) || findWorkerBracketTopic(v.name, entries, minAt))
      : "";
    const taskGoal = w?.task ? extractGoalFromTask(w.task) : { goal: "", full: "" };
    const shortRaw = bracketTopic
      || taskGoal.goal
      || (v.topic && v.topic !== v.name ? stripThreadMarkdownLine(v.topic) : "")
      || (w?.note ? firstCleanThreadLine(w.note) : "")
      || (w?.last_report ? firstCleanThreadLine(w.last_report) : "")
      || (linkedThread?.title || "");
    if (!shortRaw) return { short: "", full: "" };
    const fullRaw = (bracketTopic && taskGoal.goal && !taskGoal.goal.includes(bracketTopic))
      ? `${bracketTopic} — ${taskGoal.full || taskGoal.goal}`
      : (taskGoal.full || bracketTopic || shortRaw);
    const full = fullRaw.length > 280 ? fullRaw.slice(0, 280) + "…" : fullRaw;
    return { short: shortRaw, full };
  }
  function resolveThread(info, rootId, anchorId = "") {
    if (!info || !rootId) return null;
    const map = info.allThreads || info.threads;
    const direct = map?.get(rootId) || null;
    if (direct) return direct;
    if (anchorId) {
      const migrated = (info.allMsgToRoot || info.msgToRoot)?.get(anchorId) || "";
      if (migrated && map?.has(migrated)) return map.get(migrated);
    }
    const migratedRoot = (info.allMsgToRoot || info.msgToRoot)?.get(rootId) || "";
    if (migratedRoot && map?.has(migratedRoot)) return map.get(migratedRoot);
    return null;
  }
  const _entryGraphCache = new WeakMap();
  function getEntryGraph(entries) {
    if (!Array.isArray(entries) || !entries.length) {
      return { parentOf: new Map(), replyByTarget: new Map() };
    }
    const len = entries.length;
    const last = entries[len - 1];
    const lastId = last?.id || "";
    const lastClient = last?.client_msg_id || "";
    const cached = _entryGraphCache.get(entries);
    if (cached && cached.len === len && cached.lastId === lastId && cached.lastClient === lastClient) {
      return cached;
    }
    const parentOf = new Map();
    const indexOf = new Map();
    const byId = new Map();
    for (let i = 0; i < len; i++) {
      const x = entries[i];
      if (!x?.id) continue;
      indexOf.set(x.id, i);
      byId.set(x.id, x);
      if (x.re?.entry) parentOf.set(x.id, x.re.entry);
    }
    const replyByTarget = new Map();
    for (let i = 0; i < len; i++) {
      const x = entries[i];
      if (!x || x.role !== "user") continue;
      const xTopic = effectiveEntryTopic(x, entries, byId);
      let cur = x.re?.entry || "";
      for (let step = 0; step < 64 && cur; step++) {
        if (!replyByTarget.has(cur)) {
          const tIdx = indexOf.get(cur);
          if (tIdx === undefined || tIdx < i) {
            if (step === 0 || tIdx === undefined || !topicsConflict(effectiveEntryTopic(entries[tIdx], entries, byId), xTopic)) {
              replyByTarget.set(cur, x);
            }
          }
        }
        cur = parentOf.get(cur) || "";
      }
    }
    const graph = { len, lastId, lastClient, parentOf, replyByTarget };
    _entryGraphCache.set(entries, graph);
    return graph;
  }
  function inEntryReplyChain(startId, targetId, entries) {
    if (!startId || !targetId) return false;
    if (startId === targetId) return true;
    const { parentOf } = getEntryGraph(entries);
    const reaches = (from, want) => {
      let cur = from;
      for (let step = 0; step < 64 && cur; step++) {
        if (cur === want) return true;
        cur = parentOf.get(cur) || "";
      }
      return false;
    };
    return reaches(startId, targetId) || reaches(targetId, startId);
  }
  let openInlineDecisionId = null;
  let lastInlineFocusMeta = null;
  const inlineDecisionDrafts = new Map();
  const isInlineInputEl = (el) => !!(el?.dataset?.inlineInput);
  const inlineScope = (d) => d ? $("#td-list") : $("#super-thread");
  const inlineScroller = (d) => d ? $("#td-body") : ($("#super-thread")?.parentElement || null);
  const isVoidInlineFocus = (ae, sc) => !ae || ae === document.body || ae === sc || ae === $("#super-thread") || ae === $("#td-list");
  function getActiveInlineFocus() {
    const ae = document.activeElement;
    const inp = isInlineInputEl(ae) ? ae : ae?.closest?.("[data-inline-input]");
    if (!isInlineInputEl(inp) || !inp.isConnected || inp.closest?.("[data-inline-box]")?.hidden) return null;
    const inDrawer = !!inp.closest?.("#thread-drawer");
    return { inp, entryId: inp.dataset.inlineInput, inDrawer, scroller: inlineScroller(inDrawer) };
  }
  function focusInlineDecisionInput(id, opts = {}) {
    if (!id) return null;
    const inDrawer = !!opts.inDrawer;
    const inp = inlineScope(inDrawer)?.querySelector?.(`[data-inline-input="${CSS.escape(id)}"]`);
    if (!inp || inp.closest?.("[data-inline-box]")?.hidden) return null;
    trackIME(inp);
    bindCompositionGuard(inp);
    inp.focus?.({ preventScroll: true });
    const max = String(inp.value || "").length;
    const hr = typeof opts.selectionStart === "number" && typeof opts.selectionEnd === "number";
    const s = hr ? Math.max(0, Math.min(max, opts.selectionStart)) : max;
    const e = hr ? Math.max(0, Math.min(max, opts.selectionEnd)) : max;
    try { hr && opts.selectionDirection ? inp.setSelectionRange?.(s, e, opts.selectionDirection) : inp.setSelectionRange?.(s, e); }
    catch { try { inp.setSelectionRange?.(s, e); } catch {} }
    const box = inp.closest?.("[data-inline-box]");
    if (box && typeof inp.offsetHeight === "number" && inp.offsetHeight > 0) box._riLastH = inp.offsetHeight;
    lastInlineFocusMeta = { id, inDrawer, at: performance.now() };
    return inp;
  }
  function captureInlineInputFocus(scope) {
    const ae = document.activeElement;
    if (!scope || !isInlineInputEl(ae) || (typeof scope.contains === "function" && !scope.contains(ae))) return null;
    return {
      id: ae.dataset.inlineInput, el: ae, value: String(ae.value || ""),
      selectionStart: typeof ae.selectionStart === "number" ? ae.selectionStart : null,
      selectionEnd: typeof ae.selectionEnd === "number" ? ae.selectionEnd : null,
      selectionDirection: ae.selectionDirection || "none",
      inDrawer: scope.id === "td-list" || !!scope.closest?.("#thread-drawer"),
    };
  }
  function restoreInlineInputFocus(scope, snap) {
    if (!snap || !scope || openInlineDecisionId !== snap.id) return false;
    if (snap.el?.isConnected && document.activeElement === snap.el) return true;
    const inp = scope.querySelector?.(`[data-inline-input="${CSS.escape(snap.id)}"]`);
    const box = inp?.closest?.("[data-inline-box]");
    if (!inp || box?.hidden) return false;
    if (inp.value !== snap.value) {
      inp.value = snap.value;
      if (!window.CSS?.supports?.("field-sizing", "content") && inp.parentElement?.dataset) inp.parentElement.dataset.replicatedValue = snap.value;
      const sb = box?.querySelector?.("[data-inline-send]");
      if (sb) sb.disabled = !snap.value.trim();
    }
    return !!focusInlineDecisionInput(snap.id, snap);
  }
  function patchReplyReceiptInPlace(oldR, newR) {
    if (!oldR || !newR || oldR.nodeType !== 1 || newR.nodeType !== 1) return null;
    if (!oldR.classList?.contains?.("reply-receipt") || !newR.classList?.contains?.("reply-receipt")) return null;
    const id = oldR.dataset?.entry || "";
    if (!id || id !== newR.dataset?.entry) return null;
    const oldPicked = oldR.querySelector?.(".rr-orig-opt.is-picked");
    const newPicked = newR.querySelector?.(".rr-orig-opt.is-picked");
    if (!oldPicked || !newPicked) return null;
    const pickedTextOf = (el) => String(el.textContent || "").replace(/^✓\s*/, "").trim();
    const oldOptText = pickedTextOf(oldPicked);
    const newOptText = pickedTextOf(newPicked);
    if (!oldOptText || oldOptText !== newOptText) return null;
    const oldVal = oldR.querySelector?.(".rr-val");
    const newVal = newR.querySelector?.(".rr-val");
    if (oldVal && newVal && (oldVal.textContent || "") !== (newVal.textContent || "")) return null;
    for (const cls of ["is-sending", "is-replied", "is-dismissed"]) {
      if (newR.classList.contains(cls)) oldR.classList.add(cls);
      else oldR.classList.remove(cls);
    }
    const syncSpan = (sel) => {
      const a = oldR.querySelector?.(sel);
      const b = newR.querySelector?.(sel);
      if (a && b && a.textContent !== b.textContent) a.textContent = b.textContent;
    };
    syncSpan(".rr-lbl");
    syncSpan(".rr-val");
    syncSpan(".rr-time");
    const oldNote = oldR.querySelector?.(".rr-custom-note");
    const newNote = newR.querySelector?.(".rr-custom-note");
    if (oldNote && newNote && oldNote.textContent !== newNote.textContent) oldNote.textContent = newNote.textContent;
    return { layoutChanged: false };
  }
  function hideInlineAck(btn) {
    if (!btn || btn.hidden || btn.hasAttribute?.("data-closing")) return;
    const gen = (btn._closingGen = (btn._closingGen || 0) + 1);
    btn.disabled = true;
    btn.setAttribute?.("disabled", "");
    if (canTransitionDisplay()) {
      btn.hidden = true;
      btn.setAttribute?.("hidden", "");
    } else {
      btn.setAttribute?.("data-closing", "");
    }
    const anims = typeof btn.getAnimations === "function" ? btn.getAnimations() : [];
    const finish = () => {
      if (btn._closingGen !== gen) return;
      btn.removeAttribute?.("data-closing");
      btn.hidden = true;
      btn.setAttribute?.("hidden", "");
      if (btn.parentNode) btn.parentNode.removeChild(btn);
    };
    if (!anims.length) {
      finish();
      return;
    }
    Promise.race([
      Promise.allSettled(anims.map((a) => a.finished)),
      new Promise((r) => setTimeout(r, 320)),
    ]).then(finish);
  }
  function patchCopyOpenCheckRowInPlace(oldOpts, newOpts) {
    if (!oldOpts?.classList?.contains?.("reply-check-co") || !newOpts?.classList?.contains?.("reply-check-co")) {
      return null;
    }
    const id = oldOpts.dataset?.entry || "";
    if (!id || id !== (newOpts.dataset?.entry || "")) return null;
    const oldBtn = oldOpts.querySelector?.(".copy-open-btn");
    const newBtn = newOpts.querySelector?.(".copy-open-btn");
    if (!oldBtn || !newBtn || oldBtn.parentNode !== oldOpts) return null;
    if ((oldBtn.dataset?.copyOpen || "") !== (newBtn.dataset?.copyOpen || "")
      || (oldBtn.dataset?.sourceUrl || "") !== (newBtn.dataset?.sourceUrl || "")
      || (oldBtn.dataset?.sourceHandoff === "1") !== (newBtn.dataset?.sourceHandoff === "1")
      || (oldBtn.dataset?.sourceLabel || "") !== (newBtn.dataset?.sourceLabel || "")) {
      return null;
    }
    const wantPending = !!newOpts.classList?.contains?.("is-pending");
    oldOpts.classList?.toggle?.("is-pending", wantPending);
    oldOpts.classList?.toggle?.("is-done", !wantPending);
    oldBtn.classList?.toggle?.("is-check-primary", wantPending);
    const wantUsed = newBtn.dataset?.copyOpenUsed === "1" || !!newBtn.classList?.contains?.("is-copied");
    applyCopyOpenBtnState(oldBtn, wantUsed, { label: newBtn.dataset?.sourceLabel || "" }, false);

    const oldAck = oldOpts.querySelector?.(".reply-ack-inline");
    const newAck = newOpts.querySelector?.(".reply-ack-inline");
    if (newAck) {
      if (oldAck && oldAck.parentNode === oldOpts) {
        oldAck._closingGen = (oldAck._closingGen || 0) + 1;
        oldAck.removeAttribute?.("data-closing");
        oldAck.hidden = false;
        oldAck.removeAttribute?.("hidden");
        oldAck.disabled = false;
        oldAck.removeAttribute?.("disabled");
        if (oldAck.textContent !== newAck.textContent) oldAck.textContent = newAck.textContent;
      } else {
        oldOpts.appendChild(newAck);
      }
    } else if (oldAck && oldAck.parentNode === oldOpts) {
      if (typeof document !== "undefined" && document.activeElement === oldAck && oldAck.matches?.(":focus-visible")) {
        try { oldBtn.focus?.({ preventScroll: true }); } catch {}
      }
      hideInlineAck(oldAck);
    }
    return { layoutChanged: false };
  }
  function patchDecisionWrapInPlace(oldOpts, newOpts) {
    if (oldOpts?.classList?.contains?.("reply-receipt-wrap") && newOpts?.classList?.contains?.("reply-receipt-wrap")) {
      const oldInner = oldOpts.querySelector?.(":scope > .reply-receipt") || oldOpts.querySelector?.(".reply-receipt");
      const newInner = newOpts.querySelector?.(":scope > .reply-receipt") || newOpts.querySelector?.(".reply-receipt");
      const innerRes = oldInner && newInner ? patchReplyReceiptInPlace(oldInner, newInner) : null;
      if (!innerRes) return null;
      const oldSlot = oldOpts.querySelector?.(":scope > .silent-ack-slot");
      const newSlot = newOpts.querySelector?.(":scope > .silent-ack-slot");
      if (newSlot && !oldSlot) {
        oldOpts.appendChild(newSlot);
        return { layoutChanged: true };
      }
      if (!newSlot && oldSlot && oldSlot.parentNode === oldOpts) {
        oldOpts.removeChild(oldSlot);
        return { layoutChanged: true };
      }
      if (newSlot && oldSlot) {
        const ob = oldSlot.querySelector?.(".silent-ack"), nb = newSlot.querySelector?.(".silent-ack");
        if (ob && nb) {
          if (ob.title !== nb.title) ob.title = nb.title;
          const ar = nb.getAttribute?.("aria-label");
          if (ar != null && ob.getAttribute?.("aria-label") !== ar) ob.setAttribute?.("aria-label", ar);
          const ot = ob.querySelector?.(".ack-reveal-txt"), nt = nb.querySelector?.(".ack-reveal-txt");
          if (ot && nt && ot.textContent !== nt.textContent) ot.textContent = nt.textContent;
        }
      }
      return innerRes;
    }
    if (oldOpts?.classList?.contains?.("reply-receipt") && newOpts?.classList?.contains?.("reply-receipt-wrap")) {
      const newInner = newOpts.querySelector?.(":scope > .reply-receipt") || newOpts.querySelector?.(".reply-receipt");
      if (newInner && oldOpts.open) {
        newInner.open = true;
        newInner.setAttribute?.("open", "");
      }
      return null;
    }
    if (oldOpts?.classList?.contains?.("reply-receipt-wrap") && newOpts?.classList?.contains?.("reply-receipt")) {
      const oldInner = oldOpts.querySelector?.(":scope > .reply-receipt") || oldOpts.querySelector?.(".reply-receipt");
      if (oldInner?.open) {
        newOpts.open = true;
        newOpts.setAttribute?.("open", "");
      }
      return null;
    }
    if (oldOpts?.classList?.contains?.("reply-receipt") && newOpts?.classList?.contains?.("reply-receipt")) {
      return patchReplyReceiptInPlace(oldOpts, newOpts);
    }
    if (oldOpts?.classList?.contains?.("reply-check-co") && newOpts?.classList?.contains?.("reply-check-co")) {
      return patchCopyOpenCheckRowInPlace(oldOpts, newOpts);
    }
    const id = oldOpts?.dataset?.decision || "";
    if (!id || id !== newOpts?.dataset?.decision) return null;
    const oBtns = oldOpts.querySelectorAll?.(".reply-opt") || [];
    const nBtns = newOpts.querySelectorAll?.(".reply-opt") || [];
    if (oBtns.length !== nBtns.length || [...oBtns].some((b, i) => b.dataset?.opt !== nBtns[i].dataset?.opt || b.textContent !== nBtns[i].textContent)) return null;
    const oBtn = oldOpts.querySelector?.("[data-toggle-inline]"), nBtn = newOpts.querySelector?.("[data-toggle-inline]");
    const oBox = oldOpts.querySelector?.("[data-inline-box]"), nBox = newOpts.querySelector?.("[data-inline-box]");
    const oInp = oBox?.querySelector?.("[data-inline-input]"), nInp = nBox?.querySelector?.("[data-inline-input]");
    if (!oBtn || !nBtn || !oBox || !nBox || !oInp || !nInp || oBox.dataset?.inlineBox !== nBox.dataset?.inlineBox || nBox.hidden) return null;
    const wasOpen = !oBox.hidden;
    if (oBtn.className !== nBtn.className) oBtn.className = nBtn.className;
    const wantHidden = !!nBtn.hidden;
    if (oBtn.hidden !== wantHidden) {
      oBtn.hidden = wantHidden;
      wantHidden ? oBtn.setAttribute?.("hidden", "") : oBtn.removeAttribute?.("hidden");
    }
    const wantExp = nBtn.getAttribute?.("aria-expanded") || "true";
    if (oBtn.getAttribute?.("aria-expanded") !== wantExp) oBtn.setAttribute?.("aria-expanded", wantExp);
    oBtn.querySelector?.(".draft-dot")?.remove?.();
    const ph = nInp.getAttribute?.("placeholder");
    if (ph != null && oInp.getAttribute?.("placeholder") !== ph) oInp.setAttribute?.("placeholder", ph);
    for (const sel of ["[data-inline-cancel]", "[data-inline-send]", "[data-inline-attach]"]) {
      const a = oBox.querySelector?.(sel), b = nBox.querySelector?.(sel);
      if (a && b) {
        if (a.title !== b.title) a.title = b.title;
        const ar = b.getAttribute?.("aria-label");
        if (ar != null && a.getAttribute?.("aria-label") !== ar) a.setAttribute?.("aria-label", ar);
      }
    }
    oldOpts.classList?.toggle?.("is-inline-open", !!newOpts.classList?.contains?.("is-inline-open"));
    oldOpts.classList?.toggle?.("is-receded", !!newOpts.classList?.contains?.("is-receded"));
    oldOpts.querySelector?.(".reply-opts")?.classList?.toggle?.("is-receded", !!newOpts.classList?.contains?.("is-receded"));
    if (wasOpen) {
      syncInlineFilesDom(id, oBox);
      return { layoutChanged: false };
    }
    const draft = getInlineDraft(id), pill = inlinePillLayout(draft);
    const hasFiles = getInlineFiles(id).length > 0;
    oBox.classList?.toggle?.("is-multiline", pill.multi);
    oBox.classList?.toggle?.("has-files", hasFiles);
    if (oInp.value !== draft) oInp.value = draft;
    if (oInp.parentElement?.dataset) oInp.parentElement.dataset.replicatedValue = draft;
    const sb = oBox.querySelector?.("[data-inline-send]");
    if (sb) sb.disabled = !draft.trim() && !hasFiles;
    syncInlineFilesDom(id, oBox);
    oBox._riLastH = 0;
    oBox.hidden = false;
    oBox.removeAttribute?.("hidden");
    return { layoutChanged: true };
  }
  const inlineDecisionFiles = new Map();
  const getInlineFiles = (id) => (id ? (inlineDecisionFiles.get(id) || []) : []);
  function renderInlineFilesHtml(id) {
    const files = getInlineFiles(id);
    if (!files.length) return "";
    return files.map((f, i) => {
      const thumb = f.isImage && f.thumb
        ? `<img src="${esc(f.thumb)}" alt="">`
        : `<span class="ri-file-name">${esc(shortFileName(f.name))}</span>`;
      const st = f.err ? ` title="${esc(f.err)}"` : f.uploading ? ` title="${esc(tx("up.uploading", "上传中…"))}"` : "";
      const nameHtml = f.isImage && f.thumb
        ? (f.uploading ? `<span class="ri-file-name">${esc(f.pct ? f.pct + "%" : "…")}</span>` : f.err ? `<span class="ri-file-name">${esc(f.errTag || tx("up.failTag", "失败"))}</span>` : "")
        : "";
      return `<span class="ri-file-chip${f.err ? " err" : f.uploading ? " up" : ""}"${st}>${thumb}${nameHtml}<button type="button" class="ri-file-rm" data-inline-file-rm="${i}" data-inline-file-entry="${esc(id)}" aria-label="${esc(tx("common.remove", "移除"))}">×</button></span>`;
    }).join("");
  }
  function syncInlineFilesDom(id, boxEl = null) {
    if (!id) return;
    const files = getInlineFiles(id);
    const boxes = boxEl
      ? [boxEl]
      : [...document.querySelectorAll?.(`form.reply-inline[data-inline-box="${CSS.escape(id)}"]`) || []];
    for (const box of boxes) {
      const strip = box.querySelector?.(".ri-files");
      if (strip) {
        const html = renderInlineFilesHtml(id);
        if (strip.innerHTML !== html) strip.innerHTML = html;
        strip.hidden = !files.length;
      }
      box.classList?.toggle?.("has-files", files.length > 0);
      const inp = box.querySelector?.("[data-inline-input]");
      const btn = box.querySelector?.("[data-inline-send]");
      if (btn) btn.disabled = !String(inp?.value || "").trim() && !files.length;
    }
  }
  const getInlineDraft = (id) => (id ? (inlineDecisionDrafts.get(id) || "") : "");
  const setInlineDraft = (id, val) => {
    if (!id) return;
    const s = String(val || "");
    if (s.trim()) inlineDecisionDrafts.set(id, s);
    else inlineDecisionDrafts.delete(id);
  };
  const inlineDraftDotsFingerprint = () => {
    if (!inlineDecisionDrafts.size) return "";
    const supp = replyTo?.mode === "supplement" ? (replyTo.entry || "") : "";
    const ids = [];
    for (const [k, v] of inlineDecisionDrafts) {
      if (v && v.trim() && k !== openInlineDecisionId && k !== supp) ids.push(k);
    }
    return ids.sort().join(",");
  };
  const ICON_EDIT_MINI = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>`;
  const ICON_RECEIPT_CHK = `<svg class="rr-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>`;
  const ICON_SILENT_PAW = `<svg class="ack-paw" viewBox="0 0 24 24" aria-hidden="true"><ellipse cx="7.2" cy="9.2" rx="1.9" ry="2.5" transform="rotate(-14 7.2 9.2)"/><ellipse cx="12" cy="7.2" rx="1.95" ry="2.6"/><ellipse cx="16.8" cy="9.2" rx="1.9" ry="2.5" transform="rotate(14 16.8 9.2)"/><path d="M12 11.7c-2.6 0-4.9 2.1-4.9 4.5 0 1.5 1.1 2.5 2.5 2.5 1 0 1.7-.4 2.4-.4s1.4.4 2.4.4c1.4 0 2.5-1 2.5-2.5 0-2.4-2.3-4.5-4.9-4.5z"/></svg>`;
  function renderSilentAckSlotHtml(entryId = "", opts = null) {
    const noted = tx("collie.silentAck.noted", "已记下");
    const aria = tx("collie.silentAck.aria", "Collie 已静默记下");
    const enterAttr = opts?.entering ? ' data-ack-enter="1"' : "";
    const idAttr = entryId ? ` data-silent-ack="${esc(entryId)}"` : "";
    return `<div class="silent-ack-slot"><button type="button" class="silent-ack"${idAttr}${enterAttr} title="${esc(noted)}" aria-label="${esc(aria)}" aria-expanded="false"><span class="ack-reveal-txt">${esc(noted)}</span>${ICON_SILENT_PAW}</button></div>`;
  }
  const ICON_CHECK_BOX = `<svg class="reply-ack-box" viewBox="0 0 24 24" aria-hidden="true"><rect x="4.5" y="4.5" width="15" height="15" rx="4.5"/></svg>`;
  const ICON_ACK_DONE = `<svg class="reply-ack-done-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>`;
  const ICON_SEND_UP = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5M5 12l7-7 7 7"/></svg>`;
  const ICON_CLOSE_MINI = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg>`;
  const ICON_SPLIT_MINI = `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M13 4v16"/></svg>`;
  const ICON_DOC_MINI = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/><path d="M9 13h6M9 17h4"/></svg>`;
  function entryPendingNow(allEntries, idx, id, pendIds = null) {
    if (!id) return false;
    if (dismissedLocal.has(id) || pickedReplyOpts.has(id)) return false;
    const entry = allEntries?.[idx];
    if (entry?.pick) return false;
    if (sup.hasPending) return (pendIds || new Set(activePending().map((p) => p.id))).has(id);
    if (getEntryGraph(allEntries).replyByTarget.has(id)) return false;
    return true;
  }
  function isPureCheckEntry(entry) {
    if (!entry || entry.role !== "collie" || !entry.id || !entry.check) return false;
    if (Array.isArray(entry.options) && entry.options.some((o) => typeof o === "string" && o.trim())) return false;
    return true;
  }
  function isPendingCheckOnlyEntry(entry, allEntries = null, pendIds = null) {
    if (!isPureCheckEntry(entry)) return false;
    if (entry.pick || sup.dismissed?.[entry.id]) return false;
    const list = Array.isArray(allEntries) ? allEntries : chatEntries();
    const idx = list.findIndex((x) => x?.id === entry.id);
    if (idx >= 0) return entryPendingNow(list, idx, entry.id, pendIds);
    if (dismissedLocal.has(entry.id) || pickedReplyOpts.has(entry.id)) return false;
    if (sup.hasPending) return pendIds ? pendIds.has(entry.id) : activePending().some((p) => p?.id === entry.id);
    return false;
  }
  function resolveDecisionInfo(e, idx, allEntries) {
    if (!e || !e.id) return null;
    const localPick = pickedReplyOpts.get(e.id);
    if (localPick) {
      return {
        state: localPick.state || "picked",
        text: localPick.text || "",
        at: localPick.at || "",
        sending: !!localPick.sending,
        inPlace: !!localPick.inPlace,
      };
    }
    if (e.pick && e.pick.state) {
      let inPlace = !!e.pick.in_place;
      if (!inPlace && e.pick.state === "custom" && Array.isArray(allEntries) && idx >= 0) {
        const next = getEntryGraph(allEntries).replyByTarget.get(e.id);
        if (next?.in_place) inPlace = true;
      }
      return {
        state: e.pick.state,
        text: e.pick.text || "",
        at: e.pick.at || "",
        sending: false,
        inPlace,
      };
    }
    if (dismissedLocal.has(e.id)) {
      return { state: "dismissed", text: "", at: "", sending: false, inPlace: false };
    }
    if (Array.isArray(allEntries) && idx >= 0) {
      const next = getEntryGraph(allEntries).replyByTarget.get(e.id);
      if (next) {
        const txt = threadEntryPlainText(next).trim();
        const matchedOpt = (e.options || []).some((o) => o === txt);
        return {
          state: matchedOpt ? "picked" : "custom",
          text: txt,
          at: next.at || "",
          sending: false,
          inPlace: !!next.in_place,
        };
      }
    }
    return { state: "dismissed", text: "", at: "", sending: false, inPlace: false };
  }
  const INLINE_PILL_FIXED_W = 340;
  function inlinePillLayout(text) {
    const raw = String(text || "");
    const lines = raw.split("\n");
    let maxUnits = 0;
    for (const ln of lines) {
      let u = 0;
      for (const ch of ln) u += ch.charCodeAt(0) > 0x7f ? 1 : 0.58;
      if (u > maxUnits) maxUnits = u;
    }
    const multi = lines.length > 1 || maxUnits * 13 > 230;
    return { width: INLINE_PILL_FIXED_W, multi };
  }
  function replyOptsSig(e, idx, allEntries, pendIds = null, opts = null) {
    if (!e || e.role !== "collie" || !e.id) return "";
    const optList = Array.isArray(e.options) ? e.options.filter((o) => typeof o === "string" && o.trim()) : [];
    if (optList.length) {
      const isPending = entryPendingNow(allEntries, idx, e.id, pendIds, true);
      const isReceded = !isPending && !dismissedLocal.has(e.id) && !pickedReplyOpts.has(e.id)
        && (e.pick?.state === "receded" || optimisticallyReceded(e.id, allEntries));
      if (isPending || isReceded) {
        const isSwitchCard = Array.isArray(e.switch_options) && e.switch_options.length > 0;
        const inDrawer = !!opts?.inDrawer;
        const isMobileTarget = !inDrawer && replyTo?.entry === e.id && replyTo?.mode === "supplement";
        const inlineOpen = !isSwitchCard && openInlineDecisionId === e.id && (inDrawer || !narrow());
        const savedDraft = getInlineDraft(e.id);
        const savedFiles = getInlineFiles(e.id);
        const hasDraft = !isSwitchCard && !inlineOpen && !isMobileTarget && (savedDraft.trim().length > 0 || savedFiles.length > 0);
        const filesSig = savedFiles.length
          ? savedFiles.map((f) => `${f.id || ""}:${f.uploading ? 1 : 0}:${f.pct || 0}:${f.err || ""}:${f.thumb ? 1 : 0}`).join(",")
          : "";
        return `dec|${curLang()}|${e.id}|sw:${isSwitchCard ? 1 : 0}|${optList.join("\x1e")}|${isPending ? 1 : 0}|${isReceded ? 1 : 0}|${inDrawer ? 1 : 0}|${isMobileTarget ? 1 : 0}|${inlineOpen ? 1 : 0}|${hasDraft ? 1 : 0}|${filesSig}`;
      }
      const res = resolveDecisionInfo(e, idx, allEntries);
      if (res) {
        const atStr = res.at ? hhmm(res.at) : "";
        const hasSilentAck = !!(e.silent_ack && res.state !== "dismissed" && res.state !== "superseded");
        return `rec|${curLang()}|${e.id}|${res.state}|${res.text || ""}|${atStr}|${res.sending ? 1 : 0}|${res.inPlace ? 1 : 0}|${e.pick?.by || ""}|sa:${hasSilentAck ? 1 : 0}|${optList.join("\x1e")}`;
      }
      return "";
    }
    return replyOptsMarkup(e, idx, allEntries, pendIds, opts);
  }
  function replyOptsMarkup(e, idx, allEntries, pendIds = null, opts = null) {
    if (!e || e.role !== "collie" || !e.id) return "";
    const optList = Array.isArray(e.options) ? e.options.filter((o) => typeof o === "string" && o.trim()) : [];
    if (optList.length) {
      const isPending = entryPendingNow(allEntries, idx, e.id, pendIds, true);
      const isReceded = !isPending && !dismissedLocal.has(e.id) && !pickedReplyOpts.has(e.id)
        && (e.pick?.state === "receded" || optimisticallyReceded(e.id, allEntries));
      if (isPending || isReceded) {
        const switchOpts = Array.isArray(e.switch_options) && e.switch_options.length ? e.switch_options : null;
        if (switchOpts) {
          const recCls = isReceded ? " is-receded" : "";
          return `<div class="decision-wrap is-switch-card${recCls}" data-decision="${esc(e.id)}"><div class="reply-opts is-switch-opts${recCls}" data-entry="${esc(e.id)}">${optList.map((o, i) => {
            const dispOpt = curLang() === "en" ? locEv(o) : o;
            return `<button type="button" class="reply-opt is-switch-opt${i === 0 ? " is-primary-switch" : ""}" data-opt="${esc(o)}" data-switch-opt-idx="${i}"><span class="reply-opt-txt">${esc(dispOpt)}</span></button>`;
          }).join("")}</div></div>`;
        }
        const inDrawer = !!opts?.inDrawer;
        const isMobileTarget = !inDrawer && replyTo?.entry === e.id && replyTo?.mode === "supplement";
        const inlineOpen = openInlineDecisionId === e.id && (inDrawer || !narrow());
        const savedDraft = getInlineDraft(e.id);
        const savedFiles = getInlineFiles(e.id);
        const hasDraft = !inlineOpen && !isMobileTarget && (savedDraft.trim().length > 0 || savedFiles.length > 0);
        const taId = (inDrawer ? "ri-td-" : "ri-") + e.id;
        const pill = inlinePillLayout(savedDraft);
        const recCls = isReceded ? " is-receded" : "";
        const filesHtml = renderInlineFilesHtml(e.id);
        const canSend = !!(savedDraft.trim() || savedFiles.length);
        return `<div class="decision-wrap${recCls}${inlineOpen ? " is-inline-open" : ""}" data-decision="${esc(e.id)}"><div class="reply-opts${recCls}" data-entry="${esc(e.id)}">${optList.map((o) =>
          `<button type="button" class="reply-opt" data-opt="${esc(o)}"><span class="reply-opt-txt">${esc(o)}</span></button>`).join("")}<button type="button" class="reply-more-btn${isMobileTarget ? " is-active-target" : ""}" data-toggle-inline="${esc(e.id)}" aria-expanded="${inlineOpen || isMobileTarget ? "true" : "false"}"${inlineOpen ? " hidden" : ""}>${ICON_EDIT_MINI}<span>${esc(tx("collie.addNote", "补充一句"))}</span>${hasDraft ? `<span class="draft-dot" aria-label="${esc(tx("collie.hasDraft", "有草稿"))}"></span>` : ""}</button><form class="reply-inline${pill.multi ? " is-multiline" : ""}${savedFiles.length ? " has-files" : ""}" data-inline-box="${esc(e.id)}"${inlineOpen ? "" : " hidden"}><label for="${esc(taId)}" class="visually-hidden">${esc(tx("collie.addNote", "补充一句"))}</label><div class="ri-files"${savedFiles.length ? "" : " hidden"}>${filesHtml}</div><div class="ri-row"><div class="ri-ta-wrap" data-replicated-value="${esc(savedDraft)}"><textarea id="${esc(taId)}" class="ri-ta" data-inline-input="${esc(e.id)}" rows="1" placeholder="${esc(tx("collie.addNotePlaceholder", "补充一句…"))}" enterkeyhint="send">${esc(savedDraft)}</textarea></div><div class="ri-acts"><button type="button" class="reply-inline-attach" data-inline-attach="${esc(e.id)}" title="${esc(tx("common.attach", "添加图片或文件"))}" aria-label="${esc(tx("common.attach", "添加图片或文件"))}"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg></button><button type="button" class="reply-inline-cancel" data-inline-cancel="${esc(e.id)}" title="${esc(tx("common.cancelEsc", "取消 (Esc)"))}" aria-label="${esc(tx("common.cancel", "取消"))}">${ICON_CLOSE_MINI}</button><button type="submit" class="reply-inline-send" data-inline-send="${esc(e.id)}" title="${esc(tx("common.sendEnter", "发送 (Enter)"))}" aria-label="${esc(tx("common.send", "发送"))}"${canSend ? "" : " disabled"}>${ICON_SEND_UP}</button></div></div></form></div></div>`;
      }
      const res = resolveDecisionInfo(e, idx, allEntries);
      if (res) {
        const isDismissed = res.state === "dismissed";
        const isSuperseded = res.state === "superseded";
        const isCustom = res.state === "custom";
        const isInPlaceCustom = isCustom && !!res.inPlace;
        const lbl = isSuperseded ? tx("collie.receiptSuperseded", "已被新选项顶替")
          : isDismissed ? tx("collie.receiptDismissed", "已划掉")
          : isInPlaceCustom ? "" : isCustom ? tx("collie.receiptReplied", "已文字回复") : tx("collie.receiptPicked", "已选：");
        const rawVal = isSuperseded ? ""
          : isDismissed ? tx("collie.receiptDismissedVal", "暂不处理")
          : isInPlaceCustom ? receiptSummaryText(res.text) : isCustom ? "" : (res.text || "");
        const val = (e.tone === "quota-switch" && curLang() === "en" && rawVal && !isDismissed && !isSuperseded && !isCustom) ? locEv(rawVal) : rawVal;
        const atStr = res.at ? hhmm(res.at) : "";
        const origHtml = optList.map((o) => {
          const hit = !isDismissed && !isSuperseded && !isCustom && o === res.text;
          const oDisp = (e.tone === "quota-switch" && curLang() === "en") ? locEv(o) : o;
          return `<span class="rr-orig-opt${hit ? " is-picked" : ""}">${hit ? "✓ " : ""}${esc(oDisp)}</span>`;
        }).join("");
        const lblHtml = lbl ? `<span class="rr-lbl">${esc(lbl)}</span>` : "";
        const valHtml = val ? `<span class="rr-val">${esc(val)}</span>` : "";
        const gotoHtml = isSuperseded && e.pick && e.pick.by
          ? `<button type="button" class="rr-goto-new" data-superseded-goto="${esc(e.pick.by)}">${esc(tx("collie.receiptGotoNew", "查看新提问"))}<span class="rr-goto-arrow" aria-hidden="true">→</span></button>`
          : "";
        const settleRequested = !isDismissed && !isSuperseded && justSettledDecisions.has(e.id);
        const justSettled = settleRequested && !receiptAnimSeen.has(e.id);
        if (justSettled) markReceiptAnimSeen(e.id);
        const notePlain = isInPlaceCustom && res.text ? threadEntryPlainText({ role: "user", text: res.text }).trim() : "";
        const noteHtml = notePlain ? `<div class="rr-custom-note">${esc(notePlain)}</div>` : "";
        const stateClass = isSuperseded ? " is-superseded" : isDismissed ? " is-dismissed" : isCustom ? " is-replied" : "";
        const receiptHtml = `<details class="reply-receipt${stateClass}${res.sending ? " is-sending" : ""}" data-entry="${esc(e.id)}"${justSettled ? ' data-just-settled="1"' : ""}><summary>${ICON_RECEIPT_CHK}${lblHtml}${valHtml}${atStr ? `<span class="rr-time">· ${esc(atStr)}</span>` : ""}${gotoHtml}</summary><div class="rr-body">${noteHtml}<div class="rr-body-cap">${esc(tx("collie.origOptions", "原候选选项"))}</div><div class="rr-orig-list">${origHtml}</div></div></details>`;
        const hasSilentAck = !!(e.silent_ack && !isDismissed && !isSuperseded);
        if (hasSilentAck) {
          const entering = typeof isSilentAckEntering === "function" && isSilentAckEntering(e.id);
          return `<div class="reply-receipt-wrap has-silent-ack" data-entry="${esc(e.id)}">${receiptHtml}${renderSilentAckSlotHtml(e.id, { entering })}</div>`;
        }
        return receiptHtml;
      }
      return "";
    }
    if (e.check) {
      const isPending = entryPendingNow(allEntries, idx, e.id, pendIds, false);
      const coTarget = opts?.copyOpenTarget || null;
      if (coTarget) {
        const coBtnHtml = renderCopyOpenBtnHtml(e.id, coTarget, "check", { primary: isPending });
        if (coBtnHtml) {
          const ackHtml = isPending
            ? `<button type="button" class="reply-ack-inline" data-ack="${esc(e.id)}">${esc(tx("collie.markHandled", "标为已处理"))}</button>`
            : "";
          return `<div class="reply-opts reply-check-co${isPending ? " is-pending" : " is-done"}" data-entry="${esc(e.id)}">${coBtnHtml}${ackHtml}</div>`;
        }
      }
      if (isPending) {
        return `<div class="reply-opts reply-check" data-entry="${esc(e.id)}"><button type="button" class="reply-ack" data-ack="${esc(e.id)}">${ICON_CHECK_BOX}<span class="reply-ack-label">${esc(tx("collie.markHandled", "标为已处理"))}</span></button></div>`;
      }
      const isReplied = e.pick?.state === "custom"
        || (!dismissedLocal.has(e.id) && e.pick?.state !== "dismissed" && (
          getEntryGraph(allEntries).replyByTarget.has(e.id)
          || pendingSays.some((m) => userReplyResolvesEntry(m, e, allEntries))
        ));
      const doneLbl = isReplied ? tx("collie.receiptReplied", "已文字回复") : tx("collie.handledBtn", "已处理");
      return `<div class="reply-opts reply-check is-done${isReplied ? " is-replied" : ""}" data-entry="${esc(e.id)}"><span class="reply-ack-done">${ICON_ACK_DONE}<span>${esc(doneLbl)}</span></span></div>`;
    }
    return "";
  }
  const SNAP_PATH_RE = /(?:^|[\s（(【\[「『"'`,:;：；、])((?:~\/|\/[A-Za-z0-9._-]+\/)[A-Za-z0-9._/@+\-\u4e00-\u9fff]+\.(?:html?|csv|tsv))(?::\d+(?:-\d+)?)?/gi;
  const MAX_INLINE_HTML_CARDS = 3;
  const MAX_INLINE_FILE_IMAGES = 4;
  const _artifactExtractCache = new WeakMap();
  const _artifactRenderCache = new WeakMap();
  const failedFileGalleryImgs = new Set();
  let failedFileGalleryVer = 0;
  function markFileGalleryImgFailed(p) {
    if (!p || failedFileGalleryImgs.has(p)) return;
    if (failedFileGalleryImgs.size >= 500) {
      const oldest = failedFileGalleryImgs.values().next().value;
      if (oldest !== undefined) failedFileGalleryImgs.delete(oldest);
    }
    failedFileGalleryImgs.add(p);
    failedFileGalleryVer++;
  }
  function clearFileGalleryImgFailed(p) {
    if (!p || !failedFileGalleryImgs.delete(p)) return;
    failedFileGalleryVer++;
  }
  const failedMediaVideos = new Set();
  let failedMediaVideosVer = 0;
  const videoDims = new Map();
  const videoBlobs = new Map();
  function markMediaVideoFailed(p) {
    if (!p || failedMediaVideos.has(p)) return;
    if (failedMediaVideos.size >= 300) {
      const oldest = failedMediaVideos.values().next().value;
      if (oldest !== undefined) failedMediaVideos.delete(oldest);
    }
    failedMediaVideos.add(p);
    failedMediaVideosVer++;
  }
  function clearMediaVideoFailed(p) {
    if (!p || !failedMediaVideos.delete(p)) return;
    failedMediaVideosVer++;
  }
  function cleanAttachName(rawPath) {
    const base = String(rawPath || "").split(/[?#]/)[0].split("/").pop() || String(rawPath || "");
    return base.replace(/^[0-9a-f]{6}-(?=.+)/i, "");
  }
  const ATT_ICO_DOC = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/><path d="M9 13h6M9 17h4"/></svg>`;
  const ATT_ICO_SHEET = `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3.5" y="4.5" width="17" height="15" rx="2"/><path d="M3.5 9.5h17M9.5 9.5v10"/></svg>`;
  const ATT_ICO_CODE = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m8 8-4 4 4 4"/><path d="m16 8 4 4-4 4"/><path d="m13.5 5.5-3 13"/></svg>`;
  const ATT_ICO_ARCHIVE = `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3.5" y="4.5" width="17" height="4" rx="1.2"/><path d="M5.5 8.5v9.5a2 2 0 0 0 2 2h9a2 2 0 0 0 2-2V8.5"/><path d="M10 12.5h4"/></svg>`;
  const ATT_ICO_AUDIO = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 10v4M9 7v10M13 5v14M17 8v8M21 11v2"/></svg>`;
  const ATT_ICO_VIDEO = `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3.5" y="5" width="17" height="14" rx="2.5"/><path d="M10 9.5l5 2.5-5 2.5z"/></svg>`;
  const ATT_ICO_HTML = `<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="8.5"/><path d="M3.8 12h16.4"/><path d="M12 3.5a12.5 12.5 0 0 1 0 17M12 3.5a12.5 12.5 0 0 0 0 17"/></svg>`;
  const ATT_ICO_IMG = `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3.5" y="4.5" width="17" height="15" rx="2.5"/><circle cx="8.5" cy="9.5" r="1.4"/><path d="M20.5 15.5l-4.5-4.5L7.5 19.5"/></svg>`;
  const ATT_ICO_FILE = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg>`;
  function fileCategoryInfo(name, extHint = "") {
    const clean = cleanAttachName(name);
    const rawExt = String(extHint || (clean.includes(".") ? clean.split(".").pop() : "")).trim().toLowerCase();
    const extLabel = (rawExt ? rawExt.slice(0, 6) : "file").toUpperCase();
    if (rawExt === "html" || rawExt === "htm") return { kind: "html", icon: ATT_ICO_HTML, extLabel };
    if (IMG_EXT.test(clean) || IMG_EXT.test("." + rawExt)) return { kind: "img", icon: ATT_ICO_IMG, extLabel };
    if (VIDEO_EXT.test(clean) || VIDEO_EXT.test("." + rawExt)) return { kind: "video", icon: ATT_ICO_VIDEO, extLabel };
    if (AUDIO_EXT.test(clean) || AUDIO_EXT.test("." + rawExt)) return { kind: "audio", icon: ATT_ICO_AUDIO, extLabel };
    if (ARCHIVE_EXT.test(clean) || ARCHIVE_EXT.test("." + rawExt)) return { kind: "archive", icon: ATT_ICO_ARCHIVE, extLabel };
    if (SHEET_EXT.test(clean) || SHEET_EXT.test("." + rawExt)) return { kind: "sheet", icon: ATT_ICO_SHEET, extLabel };
    if (CODE_EXT.test(clean) || CODE_EXT.test("." + rawExt)) return { kind: "code", icon: ATT_ICO_CODE, extLabel };
    if (DOC_EXT.test(clean) || DOC_EXT.test("." + rawExt)) return { kind: "doc", icon: ATT_ICO_DOC, extLabel };
    return { kind: "file", icon: ATT_ICO_FILE, extLabel };
  }
  function extractEntryArtifacts(e) {
    if (!e || e.role !== "collie") return [];
    const text = e.text || "";
    const files = Array.isArray(e.files) ? e.files : null;
    const filesKey = files && files.length ? files.join("\0") : "";
    const cached = _artifactExtractCache.get(e);
    if (cached && cached.text === text && cached.filesKey === filesKey) {
      return cached.items;
    }
    const seen = new Set();
    const out = [];
    const add = (raw, explicit = false) => {
      const p = String(raw || "").trim();
      if (!p || /^https?:\/\//i.test(p)) return;
      if (/\/\.collie\/router\/(?:memory|dreams)\//i.test(p)) return;
      if (!explicit && /\/\.collie\/(?:uploads|images)\//i.test(p)) return;
      const key = p.toLowerCase();
      if (seen.has(key)) {
        if (explicit) {
          const prevItem = out.find((x) => x.path.toLowerCase() === key);
          if (prevItem) prevItem.explicit = true;
        }
        return;
      }
      seen.add(key);
      const name = p.split("/").pop() || p;
      const ext = (name.includes(".") ? name.split(".").pop() : "").toLowerCase();
      if (!ext && !explicit) return;
      out.push({
        path: p,
        name: cleanAttachName(name),
        ext,
        explicit: !!explicit,
        isHtml: ext === "html" || ext === "htm",
        isCsv: ext === "csv" || ext === "tsv",
        isImg: IMG_EXT.test(name),
        isVideo: VIDEO_EXT.test(name),
      });
    };
    if (files) {
      for (const fp of files) add(fp, true);
    }
    if (text) {
      for (const m of String(text).matchAll(SNAP_PATH_RE)) {
        if (m[1]) add(m[1], false);
      }
    }
    _artifactExtractCache.set(e, { text, filesKey, items: out });
    return out;
  }
  const ARTIFACT_CHEV_SVG = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 6l6 6-6 6"/></svg>`;
  function renderArtifactChipHtml(it, activeMatch = "") {
    const act = !!(activeMatch && activeMatch === it.path);
    const displayName = cleanAttachName(it.name || it.path);
    const { kind, icon, extLabel } = fileCategoryInfo(displayName, it.ext);
    const isHtml = !!(it.isHtml || kind === "html");
    return `<button type="button" class="snap-chip${isHtml ? " is-html" : ""}${act ? " is-active" : ""}" data-kind="${kind}" data-open-file="${esc(it.path)}" title="${esc(it.path)}" aria-label="${esc(act ? tx("file.snapPreviewing", "正在预览 {name}", { name: displayName }) : tx("file.snapPreview", "预览 {name}", { name: displayName }))}"><span class="snap-chip-ico" aria-hidden="true">${icon}</span><span class="snap-chip-name">${esc(displayName)}</span><span class="snap-chip-ext">${esc(extLabel)}</span><span class="snap-chip-chev" aria-hidden="true">${act ? `<span class="snap-act-dot"></span>` : ""}${ARTIFACT_CHEV_SVG}</span></button>`;
  }
  function renderUserFileChipHtml(path, activeMatch = "") {
    const name = cleanAttachName(path);
    const ext = (name.includes(".") ? name.split(".").pop() : "").toLowerCase();
    return renderArtifactChipHtml({ path, name, ext, isHtml: ext === "html" || ext === "htm" }, activeMatch);
  }
  function renderVideoCardHtml(path, name = "") {
    const displayName = cleanAttachName(name || path);
    const ext = (displayName.includes(".") ? displayName.split(".").pop() : "mp4").toLowerCase();
    const ep = esc(path);
    const en = esc(displayName);
    const dim = videoDims.get(path);
    const w = dim?.w || 640;
    const h = dim?.h || 360;
    const readyCls = dim ? " is-ready" : "";
    const openTip = tx("file.videoOpenTip", "在文件抽屉打开视频 {name}", { name: displayName });
    return `<figure class="att-video-card${readyCls}" data-video-card="${ep}" data-file-name="${en}" data-file-ext="${esc(ext)}"><video class="att-video-el" controls playsinline webkit-playsinline preload="metadata" loading="lazy" width="${w}" height="${h}" data-video-path="${ep}" aria-label="${esc(tx("file.videoAria", "视频 {name}", { name: displayName }))}"></video><div class="att-video-acts" role="toolbar" aria-label="${esc(tx("file.snapOpsAria", "{name} 操作", { name: displayName }))}"><button type="button" class="rv-ico" data-open-file="${ep}" title="${esc(openTip)}" aria-label="${esc(openTip)}">${ICON_RV_DRAWER}</button></div></figure>`;
  }
  function renderVideoGroupHtml(videoPaths, extraCls = "", activeMatch = "") {
    if (!videoPaths?.length) return "";
    const active = videoPaths.filter((p) => !failedMediaVideos.has(p));
    const failed = videoPaths.filter((p) => failedMediaVideos.has(p));
    const listHtml = active.length
      ? `<div class="att-video-list" data-count="${active.length}">${active.map((p) => renderVideoCardHtml(p)).join("")}</div>`
      : "";
    const fallbackHtml = failed.length
      ? `<div class="msg-files att-video-fallbacks">${failed.map((p) => renderUserFileChipHtml(p, activeMatch)).join("")}</div>`
      : "";
    return `<div class="att-video-wrap${extraCls ? " " + extraCls : ""}" data-video-wrap>${listHtml}${fallbackHtml}</div>`;
  }
  function degradeVideoCard(card) {
    if (!card || card.dataset?.degraded === "1") return;
    if (card.dataset) card.dataset.degraded = "1";
    const path = card.dataset?.videoCard || card.querySelector?.("video")?.dataset?.videoPath || "";
    if (!path) return;
    const name = cleanAttachName(card.dataset?.fileName || path);
    const ext = card.dataset?.fileExt || (name.includes(".") ? name.split(".").pop().toLowerCase() : "mp4");
    markMediaVideoFailed(path);
    const cachedBlob = videoBlobs.get(path);
    if (cachedBlob) {
      videoBlobs.delete(path);
      try { URL.revokeObjectURL(cachedBlob); } catch {}
    }
    withCollieStreamScrollAnchor(card, () => {
      const list = card.closest?.(".att-video-list") || null;
      const wrap = card.closest?.("[data-video-wrap]") || null;
      card.remove?.();
      if (typeof document !== "undefined" && typeof document.createElement === "function") {
        let fallbacks = wrap?.querySelector?.(".att-video-fallbacks") || null;
        if (!fallbacks) {
          fallbacks = document.createElement("div");
          fallbacks.className = "msg-files att-video-fallbacks";
          if (wrap) wrap.appendChild(fallbacks);
          else if (list?.parentElement) list.parentElement.insertBefore(fallbacks, list.nextSibling);
        }
        const existing = [...(fallbacks.querySelectorAll?.(".snap-chip[data-open-file]") || [])];
        if (!existing.some((el) => el.dataset?.openFile === path)) {
          fallbacks.appendChild(createArtifactChipEl(path, name, ext));
        }
      }
      if (list) {
        const rem = list.querySelectorAll?.(".att-video-card")?.length || 0;
        if (list.dataset) list.dataset.count = String(rem);
        if (rem === 0) list.hidden = true;
      }
    });
  }
  function fileGallerySizeClass(n) {
    return n === 1 ? "is-1" : n === 2 ? "is-2" : n === 3 ? "is-3" : n === 4 ? "is-4" : "is-many";
  }
  function renderFileImageTileHtml(it, idx, total, overflow) {
    const ep = esc(it.path);
    const en = esc(it.name);
    const moreHtml = idx === MAX_INLINE_FILE_IMAGES - 1 && overflow > 0
      ? `<span class="gal-more" aria-hidden="true">+${overflow}</span>`
      : "";
    const aria = moreHtml
      ? esc(tx("file.galMoreAria", "查看大图 {name}，共 {total} 张（还有 {more} 张）", { name: it.name, total, more: overflow }))
      : esc(tx("file.viewImgTip", "查看大图 {name}", { name: it.name }));
    return `<button type="button" class="gal-tile thumb file-gal-tile" data-img="${ep}" data-img-alt="${en}" data-file-gal-item="1" data-file-name="${en}" data-file-ext="${esc(it.ext)}" title="${ep}" aria-label="${aria}"><img alt="${en}" loading="lazy" decoding="async"${thumbImgAttrs(it.path, "file-gal-img")}>${moreHtml}</button>`;
  }
  function renderFileImageGallery(imgItems) {
    if (!imgItems?.length) return "";
    const n = imgItems.length;
    const sizeCls = fileGallerySizeClass(n);
    const visible = imgItems.slice(0, MAX_INLINE_FILE_IMAGES);
    const overflow = n - visible.length;
    const tilesHtml = visible.map((it, idx) => renderFileImageTileHtml(it, idx, n, overflow)).join("");
    const hiddenHtml = overflow > 0
      ? imgItems.slice(MAX_INLINE_FILE_IMAGES).map((it) =>
          `<span class="gal-hidden-item" hidden data-img="${esc(it.path)}" data-img-alt="${esc(it.name)}" data-file-name="${esc(it.name)}" data-file-ext="${esc(it.ext)}"></span>`
        ).join("")
      : "";
    return `<div class="file-gallery ${sizeCls}" data-count="${n}" role="group" aria-label="${esc(tx("md.galleryAria", "图片画廊（{n} 张）", { n }))}">${tilesHtml}${hiddenHtml}</div>`;
  }
  function createArtifactChipEl(path, name, ext) {
    const el = document.createElement("button");
    el.type = "button";
    const displayName = cleanAttachName(name || path);
    const { kind, icon, extLabel } = fileCategoryInfo(displayName, ext);
    el.className = "snap-chip" + (kind === "html" ? " is-html" : "");
    el.dataset.kind = kind;
    el.dataset.openFile = path;
    el.title = path;
    el.setAttribute("aria-label", tx("file.snapPreview", "预览 {name}", { name: displayName }));
    el.innerHTML = `<span class="snap-chip-ico" aria-hidden="true">${icon}</span><span class="snap-chip-name">${esc(displayName)}</span><span class="snap-chip-ext">${esc(extLabel)}</span><span class="snap-chip-chev" aria-hidden="true">${ARTIFACT_CHEV_SVG}</span>`;
    return el;
  }
  function createPromotedFileTileEl(path, name, ext) {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "gal-tile thumb file-gal-tile";
    btn.dataset.img = path;
    btn.dataset.imgAlt = name;
    btn.dataset.fileGalItem = "1";
    btn.dataset.fileName = name;
    btn.dataset.fileExt = ext;
    btn.title = path;
    btn.setAttribute("aria-label", tx("file.viewImgTip", "查看大图 {name}", { name }));
    const img = document.createElement("img");
    img.className = "file-gal-img";
    img.alt = name;
    img.setAttribute("loading", "lazy");
    img.setAttribute("decoding", "async");
    const cachedSrc = thumbs.get(path);
    const dim = thumbDims.get(path);
    if (cachedSrc) {
      if (!decodedThumbs.has(path)) img.classList.add("is-img-loading");
      img.src = cachedSrc;
    }
    if (dim) { img.width = dim.w; img.height = dim.h; }
    btn.appendChild(img);
    return btn;
  }
  function degradeFileGalleryTile(btn) {
    if (!btn || btn.dataset?.degraded === "1") return;
    if (btn.dataset) btn.dataset.degraded = "1";
    const path = btn.dataset?.img || "";
    if (!path) return;
    const name = btn.dataset?.fileName || path.split("/").pop() || path;
    const ext = btn.dataset?.fileExt || (name.includes(".") ? name.split(".").pop().toLowerCase() : "img");
    markFileGalleryImgFailed(path);

    withCollieStreamScrollAnchor(btn, () => {
      const gal = btn.closest?.(".file-gallery") || null;
      const wrap = gal?.closest?.("[data-file-gallery-wrap]") || null;
      btn.remove?.();

      if (typeof document !== "undefined" && typeof document.createElement === "function") {
        let fallbacks = wrap?.querySelector?.(".file-gallery-fallbacks") || null;
        if (!fallbacks) {
          fallbacks = document.createElement("div");
          fallbacks.className = "msg-files file-gallery-fallbacks";
          if (wrap) wrap.appendChild(fallbacks);
          else if (gal?.parentElement) gal.parentElement.insertBefore(fallbacks, gal.nextSibling);
        }
        const existing = [...(fallbacks.querySelectorAll?.(".snap-chip[data-open-file]") || [])];
        if (!existing.some((el) => el.dataset?.openFile === path)) {
          fallbacks.appendChild(createArtifactChipEl(path, name, ext));
        }
      }

      if (!gal) return;
      const hiddenNodes = () => [...(gal.querySelectorAll?.(".gal-hidden-item") || [])];
      const tileNodes = () => [...(gal.querySelectorAll?.(".gal-tile") || [])];

      if (typeof document !== "undefined" && typeof document.createElement === "function") {
        while (tileNodes().length < MAX_INLINE_FILE_IMAGES) {
          const nextHidden = hiddenNodes().find((el) => {
            const hp = el.dataset?.img || "";
            if (!hp || failedFileGalleryImgs.has(hp)) {
              el.remove?.();
              return false;
            }
            return true;
          });
          if (!nextHidden) break;
          const hp = nextHidden.dataset?.img || "";
          const hn = nextHidden.dataset?.fileName || nextHidden.dataset?.imgAlt || hp.split("/").pop() || hp;
          const he = nextHidden.dataset?.fileExt || (hn.includes(".") ? hn.split(".").pop().toLowerCase() : "img");
          const promoted = createPromotedFileTileEl(hp, hn, he);
          gal.insertBefore(promoted, nextHidden);
          nextHidden.remove?.();
          const promotedImg = promoted.querySelector?.("img");
          if (promotedImg) observeThumbImg(promotedImg);
        }
      }

      const tiles = tileNodes();
      const hidden = hiddenNodes();
      for (const t of tiles) {
        t.querySelector?.(".gal-more")?.remove?.();
        const tn = t.dataset?.fileName || t.dataset?.imgAlt || (t.dataset?.img || "").split("/").pop() || "";
        if (tn) t.setAttribute?.("aria-label", tx("file.viewImgTip", "查看大图 {name}", { name: tn }));
      }
      const total = tiles.length + hidden.length;
      if (tiles.length === 0) {
        gal.hidden = true;
        if (gal.dataset) gal.dataset.count = "0";
      } else {
        gal.hidden = false;
        if (gal.dataset) gal.dataset.count = String(total);
        gal.setAttribute?.("aria-label", tx("md.galleryAria", "图片画廊（{n} 张）", { n: total }));
        gal.classList?.remove("is-1", "is-2", "is-3", "is-4", "is-many");
        gal.classList?.add(fileGallerySizeClass(total));
        if (hidden.length > 0 && typeof document !== "undefined" && typeof document.createElement === "function") {
          const lastTile = tiles[tiles.length - 1];
          const more = document.createElement("span");
          more.className = "gal-more";
          more.setAttribute("aria-hidden", "true");
          more.textContent = `+${hidden.length}`;
          lastTile.appendChild(more);
          const ln = lastTile.dataset?.fileName || lastTile.dataset?.imgAlt || "";
          lastTile.setAttribute?.("aria-label", tx("file.galMoreAria", "查看大图 {name}，共 {total} 张（还有 {more} 张）", { name: ln, total, more: hidden.length }));
        }
      }
    });
  }
  function entryArtifactsSig(e) {
    const items = extractEntryArtifacts(e);
    if (!items.length) return "";
    const hasExplicit = Array.isArray(e.files) && e.files.length > 0 ? 1 : 0;
    return `${curLang()}|${hasExplicit}|${items.map((it) => `${it.path}\x1f${it.explicit ? 1 : 0}\x1f${failedFileGalleryImgs.has(it.path) ? 1 : 0}\x1f${failedMediaVideos.has(it.path) ? 1 : 0}`).join("\x1e")}`;
  }
  function renderEntryArtifacts(e, openPathOverride) {
    const items = extractEntryArtifacts(e);
    if (!items.length) return "";
    const openPath = openPathOverride !== undefined
      ? openPathOverride
      : (!$("#file-view")?.hidden ? (fvCur?.reqPath || "") : "");
    const activeMatch = openPath && items.some((it) => it.path === openPath) ? openPath : "";
    const hasExplicit = Array.isArray(e.files) && e.files.length > 0;
    const lang = curLang();
    const cached = _artifactRenderCache.get(e);
    if (cached && cached.items === items && cached.activeMatch === activeMatch && cached.hasExplicit === hasExplicit && cached.failVer === failedFileGalleryVer && cached.vidFailVer === failedMediaVideosVer && cached.lang === lang) {
      return cached.html;
    }
    const renderChip = (it) => renderArtifactChipHtml(it, activeMatch);
    const renderHtmlCards = (htmlItems, companionChips) => {
      const extraChips = companionChips.length ? `<div class="snap-files">${companionChips.map(renderChip).join("")}</div>` : "";
      return htmlItems.map((it, idx) => {
        const act = activeMatch === it.path;
        const hash = richVisualHash("html-file:" + it.path);
        const chipsHere = idx === htmlItems.length - 1 ? extraChips : "";
        return `<section class="snap-card rv-card rv-html-card is-pending" data-rv-kind="html-file" data-rv-path="${esc(it.path)}" data-rv-hash="${hash}" aria-label="${esc(it.name)}"><div class="rv-float-acts" role="toolbar" aria-label="${esc(tx("file.snapOpsAria", "{name} 操作", { name: it.name }))}"><button type="button" class="rv-ico" data-open-file="${esc(it.path)}" title="${esc(tx("file.snapOpenDrawer", "在抽屉打开"))}" aria-label="${esc(tx("file.snapOpenDrawerName", "在抽屉打开 {name}", { name: it.name }))}">${ICON_RV_DRAWER}</button><button type="button" class="rv-ico" data-rv-open-win="${esc(it.path)}" title="${esc(tx("file.snapOpenNewWin", "在新窗口打开"))}" aria-label="${esc(tx("file.snapOpenNewWinName", "在新窗口打开 {name}", { name: it.name }))}">${ICON_RV_NEWWIN}</button></div><div class="rv-html-stage" data-rv-stage><div class="rv-html-skeleton" aria-hidden="true"><span>${esc(tx("file.snapLoading", "加载预览中…"))}</span></div></div><div class="rv-html-foot"><button type="button" class="snap-head${act ? " is-active" : ""}" data-open-file="${esc(it.path)}" title="${esc(it.path)}" aria-label="${esc(act ? tx("file.snapPreviewing", "正在预览 {name}", { name: it.name }) : tx("file.snapOpenDrawerName", "在抽屉打开 {name}", { name: it.name }))}"><span class="rv-foot-name">${esc(it.name)}</span><span class="rv-foot-sep" aria-hidden="true">·</span><span class="rv-foot-act">${esc(tx("file.snapOpenDrawer", "在抽屉打开"))}</span><span class="snap-chev" aria-hidden="true">${act ? `<span class="snap-act-dot"></span>` : ""}${ARTIFACT_CHEV_SVG}</span></button></div>${chipsHere}</section>`;
      }).join("");
    };
    const inlineImgItems = items.filter((it) => it.isImg && it.explicit);
    const inlineVideoItems = items.filter((it) => it.isVideo && it.explicit);
    const inlineHtmlItems = items.filter((it) => it.isHtml && it.explicit).slice(0, MAX_INLINE_HTML_CARDS);
    let html;
    if (inlineImgItems.length > 0 || inlineVideoItems.length > 0 || inlineHtmlItems.length > 0) {
      const inlineSet = new Set([
        ...inlineImgItems.map((it) => it.path),
        ...inlineVideoItems.map((it) => it.path),
        ...inlineHtmlItems.map((it) => it.path),
      ]);
      const otherItems = items.filter((it) => !inlineSet.has(it.path));
      let galleryHtml = "";
      if (inlineImgItems.length > 0) {
        const activeImgs = inlineImgItems.filter((it) => !failedFileGalleryImgs.has(it.path));
        const failedImgs = inlineImgItems.filter((it) => failedFileGalleryImgs.has(it.path));
        const fallbackHtml = failedImgs.length
          ? `<div class="msg-files file-gallery-fallbacks">${failedImgs.map(renderChip).join("")}</div>`
          : "";
        const galSig = `${activeImgs.map((it) => it.path).join("\x1f")}|${failedImgs.map((it) => it.path).join("\x1f")}`;
        galleryHtml = activeImgs.length > 0
          ? `<div class="file-gallery-wrap" data-file-gallery-wrap data-gallery-sig="${esc(galSig)}">${renderFileImageGallery(activeImgs)}${fallbackHtml}</div>`
          : fallbackHtml;
      }
      const videoHtml = inlineVideoItems.length > 0
        ? renderVideoGroupHtml(inlineVideoItems.map((it) => it.path), "file-videos", activeMatch)
        : "";
      let restHtml = "";
      if (inlineHtmlItems.length > 0) {
        restHtml = renderHtmlCards(inlineHtmlItems, otherItems);
      } else if (otherItems.length > 0) {
        restHtml = `<div class="msg-files">${otherItems.map(renderChip).join("")}</div>`;
      }
      html = galleryHtml + videoHtml + restHtml;
    } else {
      const primaryHtml = items.find((x) => x.isHtml);
      if (primaryHtml) {
        const primaryAct = activeMatch === primaryHtml.path;
        const metaTag = tx("file.snapHtmlReport", "HTML 交互报告");
        const rest = items.filter((it) => it.path !== primaryHtml.path);
        const extraChips = rest.length ? `<div class="snap-files">${rest.map(renderChip).join("")}</div>` : "";
        html = `<section class="snap-card" aria-label="${esc(primaryHtml.name)}"><button type="button" class="snap-head${primaryAct ? " is-active" : ""}" data-open-file="${esc(primaryHtml.path)}" title="${esc(primaryHtml.path)}" aria-label="${esc(primaryAct ? tx("file.snapPreviewing", "正在预览 {name}", { name: primaryHtml.name }) : tx("file.snapPreview", "预览 {name}", { name: primaryHtml.name }))}"><span class="snap-head-main"><span class="snap-ico" aria-hidden="true">${ICON_DOC_MINI}</span><span class="snap-titles"><span class="snap-title">${esc(primaryHtml.name)}</span><span class="snap-meta">${esc(metaTag)} · ${esc(primaryHtml.path)}</span></span></span><span class="snap-chev" aria-hidden="true">${primaryAct ? `<span class="snap-act-dot"></span>` : ""}${ARTIFACT_CHEV_SVG}</span></button>${extraChips}</section>`;
      } else {
        html = `<div class="msg-files">${items.map(renderChip).join("")}</div>`;
      }
    }
    _artifactRenderCache.set(e, { items, activeMatch, hasExplicit, failVer: failedFileGalleryVer, vidFailVer: failedMediaVideosVer, lang, html });
    return html;
  }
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
      const flags = (workerBusy(w) ? 1 : 0) | (!w.ended && stW === "blocked" ? 2 : 0) | (w.ended ? 4 : 0) | (!w.ended && stW === "error" ? 8 : 0) | (!w.ended && stW === "retrying" ? 16 : 0);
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
  const dismissedLocal = new Set();
  const pickedReplyOpts = new Map();
  const ICON_X = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M7 7l10 10M17 7L7 17"/></svg>`;
  const ICON_PIN = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path class="pin-body" d="M15 4.5l-4 4-4 1.5-1.5 1.5 7 7 1.5-1.5 1.5-4 4-4z"/><path d="M14.5 4l5.5 5.5M9 15l-4.5 4.5"/></svg>`;
  let flashEntry = { id: "", until: 0 }, jumpSeq = 0, superJumpHiding = false;
  const SUPER_JUMP_DIST = 120;
  const SUPER_JUMP_DIST_MOBILE = 180;

  const SMART_SCROLL_GLIDE_PX = 180;
  const SMART_SCROLL_MAX_SMOOTH_PX = 1400;
  const SMART_SCROLL_VIEWPORT_MULT = 1.5;

  function scrollToAsync(sc, top, behavior = "smooth", opts = {}) {
    const res = typeof sc.scrollTo === "function" ? sc.scrollTo({ top, behavior }) : (sc.scrollTop = top, undefined);
    const keepProg = !!opts.keepProgrammatic;
    if (res instanceof Promise) {
      if (!keepProg && typeof opts.isCanceled !== "function") return res;
      let onScroll = null;
      if (keepProg && typeof sc.addEventListener === "function") {
        onScroll = () => {
          if (opts.isCanceled?.()) return;
          markProgrammaticScroll(180);
        };
        sc.addEventListener("scroll", onScroll, { passive: true });
      }
      return res.finally(() => {
        if (onScroll && typeof sc.removeEventListener === "function") {
          sc.removeEventListener("scroll", onScroll);
        }
      });
    }
    if (behavior !== "smooth" || Math.abs(sc.scrollTop - top) < 2) return Promise.resolve();
    return new Promise((resolve) => {
      let tid = 0, settled = false;
      const done = () => {
        if (settled) return;
        settled = true;
        clearTimeout(tid);
        sc.removeEventListener("scrollend", done);
        sc.removeEventListener("scroll", onScroll);
        resolve();
      };
      const onScroll = () => {
        if (opts.isCanceled?.()) { done(); return; }
        if (keepProg) markProgrammaticScroll(180);
        clearTimeout(tid);
        tid = setTimeout(done, 110);
      };
      sc.addEventListener("scrollend", done, { once: true });
      sc.addEventListener("scroll", onScroll, { passive: true });
      tid = setTimeout(done, 120);
    });
  }
  async function smartScrollCollie(sc, targetTop, opts = {}) {
    if (!sc) return "noop";
    const maxTop = Math.max(0, sc.scrollHeight - sc.clientHeight);
    const want = Math.max(0, Math.min(maxTop, targetTop));
    const diff = want - sc.scrollTop;
    const delta = Math.abs(diff);
    if (delta < 2) return "noop";
    const reduceMotion = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const markMs = opts.markMs ?? 260;
    const scrollOpts = { isCanceled: opts.isCanceled, keepProgrammatic: opts.keepProgrammatic !== false };
    if (reduceMotion) {
      markProgrammaticScroll(markMs);
      if (typeof sc.scrollTo === "function") sc.scrollTo({ top: want, behavior: "auto" });
      else sc.scrollTop = want;
      return "instant";
    }
    const nearLimit = Math.min(SMART_SCROLL_MAX_SMOOTH_PX, Math.max(400, (sc.clientHeight || 800) * SMART_SCROLL_VIEWPORT_MULT));
    if (delta <= nearLimit) {
      markProgrammaticScroll(markMs);
      await scrollToAsync(sc, want, "smooth", scrollOpts);
      return opts.isCanceled?.() ? "canceled" : "smooth";
    }
    const glidePx = opts.glidePx ?? SMART_SCROLL_GLIDE_PX;
    const preTop = Math.max(0, Math.min(maxTop, want - Math.sign(diff) * glidePx));
    markProgrammaticScroll(markMs);
    if (typeof sc.scrollTo === "function") sc.scrollTo({ top: preTop, behavior: "auto" });
    else sc.scrollTop = preTop;
    if (typeof requestAnimationFrame === "function") {
      await new Promise((resolve) => requestAnimationFrame(() => resolve()));
    }
    if (opts.isCanceled?.()) return "canceled";
    let finalWant = want;
    if (typeof opts.remeasureTarget === "function") {
      const re = opts.remeasureTarget();
      if (typeof re === "number" && Number.isFinite(re)) {
        const curMax = Math.max(0, sc.scrollHeight - sc.clientHeight);
        finalWant = Math.max(0, Math.min(curMax, re));
      }
    }
    markProgrammaticScroll(markMs);
    await scrollToAsync(sc, finalWant, "smooth", scrollOpts);
    return opts.isCanceled?.() ? "canceled" : "teleport-glide";
  }
  let _lastJumpUiKey = "", _prevJumpUnread = 0, _prevJumpShow = false, _jumpNudgeAlt = false;
  function setSuperJumpVisible(btn, show, sc, opts = {}) {
    if (btn._jumpHideTimer) { clearTimeout(btn._jumpHideTimer); btn._jumpHideTimer = 0; }
    if (show) {
      btn.removeAttribute?.("data-closing");
      btn.hidden = false;
      return;
    }
    const hadFocus = document.activeElement === btn;
    if (btn.hidden && !btn.hasAttribute?.("data-closing")) return;
    if (opts.immediate || prefersReducedMotion() || document.hidden || canTransitionDisplay() || typeof btn.getAnimations !== "function") {
      btn.removeAttribute?.("data-closing");
      btn.hidden = true;
      if (hadFocus) sc?.focus?.({ preventScroll: true });
      return;
    }
    btn.setAttribute("data-closing", "");
    if (hadFocus) sc?.focus?.({ preventScroll: true });
    const anims = btn.getAnimations();
    if (!anims.length) {
      btn.removeAttribute("data-closing");
      btn.hidden = true;
      return;
    }
    let done = false;
    const finish = () => {
      if (done) return;
      done = true;
      if (btn._jumpHideTimer) { clearTimeout(btn._jumpHideTimer); btn._jumpHideTimer = 0; }
      if (btn.hasAttribute("data-closing")) {
        btn.removeAttribute("data-closing");
        btn.hidden = true;
      }
    };
    btn._jumpHideTimer = setTimeout(finish, 220);
    Promise.allSettled(anims.map((a) => a.finished)).then(finish);
  }
  const UNREAD_STAGE1_TOLERANCE_PX = 42;
  function computeUnreadJumpTarget(sc = $("#super-thread")?.parentElement, box = $("#super-thread")) {
    const { firstUnreadId, count } = computeUnreadInfo();
    if (!sc || !box || count <= 0 || !firstUnreadId) return null;
    let anchorEl = null;
    let isSep = false;
    if (sessionUnreadMarkerId && firstUnreadId === sessionUnreadMarkerId) {
      const sep = $("#unread-sep", box);
      if (sep) { anchorEl = sep; isSep = true; }
    }
    if (!anchorEl) {
      anchorEl = findUnreadRowEl(box, firstUnreadId);
    }
    if (!anchorEl) {
      const sep = $("#unread-sep", box);
      if (sep) { anchorEl = sep; isSep = true; }
    }
    if (!anchorEl || typeof sc.getBoundingClientRect !== "function" || typeof anchorEl.getBoundingClientRect !== "function") {
      return { anchorEl: null, isSep: false, firstUnreadId, count, rawTop: 0, wantTop: 0, fitsAtBottom: true, isStage1: false };
    }
    const sr = sc.getBoundingClientRect();
    const er = anchorEl.getBoundingClientRect();
    const rawTop = sc.scrollTop + (er.top - sr.top);
    const maxTop = Math.max(0, sc.scrollHeight - sc.clientHeight);
    const wantTop = Math.max(0, Math.min(maxTop, rawTop - UNREAD_TOP_PAD));
    const fitsAtBottom = maxTop <= 0 || (rawTop - UNREAD_TOP_PAD >= maxTop - 24);
    const isStage1 = !fitsAtBottom && (wantTop > sc.scrollTop + UNREAD_STAGE1_TOLERANCE_PX);
    return { anchorEl, isSep, firstUnreadId, count, rawTop, wantTop, fitsAtBottom, isStage1 };
  }
  function updateSuperJump(opts = {}) {
    const btn = $("#super-jump"), sc = $("#super-thread")?.parentElement;
    if (!btn || !sc) return;
    const dist = typeof opts.dist === "number" ? opts.dist : (sc.scrollHeight - sc.scrollTop - sc.clientHeight);
    if (dist <= 24) superJumpHiding = false;
    const unreadCount = view === "collie" ? computeUnreadInfo().count : 0;
    const baseThreshold = narrow() ? SUPER_JUMP_DIST_MOBILE : SUPER_JUMP_DIST;
    let target = null;
    let threshold = baseThreshold;
    let unreadBelowFold = false;
    if (view === "collie" && !pendingOpen && !superJumpHiding && !anchorWin && unreadCount > 0 && dist > AT_BOTTOM_PX) {
      target = computeUnreadJumpTarget(sc, $("#super-thread"));
      unreadBelowFold = !!(target?.anchorEl && target.rawTop > sc.scrollTop + sc.clientHeight - 24);
      if (target && (!target.fitsAtBottom || unreadBelowFold)) threshold = AT_BOTTOM_PX;
    }
    const show = view === "collie" && !pendingOpen && !superJumpHiding && (!!anchorWin || dist > threshold);
    const stage = show && !anchorWin && target?.isStage1 ? "unread-start" : "latest";
    const isStage1 = stage === "unread-start";
    const compactCount = unreadCount > 99 ? "99+" : unreadCount > 0 ? String(unreadCount) : "";
    const badgeMode = isStage1 && compactCount ? 2 : (show && !isStage1 && unreadCount > 0 && (!!anchorWin || unreadBelowFold) && compactCount) ? 1 : 0;
    const visibleNow = !btn.hidden && !btn.hasAttribute?.("data-closing");
    const uiKey = `${show ? 1 : 0}|${stage}|${badgeMode}|${unreadCount}|${anchorWin ? 1 : 0}`;
    if (uiKey === _lastJumpUiKey && visibleNow === show) return;
    const unreadIncreased = show && unreadCount > _prevJumpUnread && (_prevJumpShow || _prevJumpUnread > 0);
    _lastJumpUiKey = uiKey;
    _prevJumpShow = show;
    _prevJumpUnread = show ? unreadCount : 0;
    btn.dataset.stage = stage;
    const ariaText = isStage1
      ? tx("collie.jumpUnreadStart", "跳到未读开头，{n} 条未读", { n: unreadCount })
      : unreadCount > 0
        ? tx("collie.jumpLatestUnread", "跳到最新，余 {n} 条未读", { n: unreadCount })
        : tx("collie.jumpLatest", "跳到最新");
    const badgeEl = $("#super-jump-badge", btn);
    if (badgeEl) {
      if (badgeMode === 2) {
        if (typeof document?.createElement === "function" && typeof document?.createTextNode === "function" && typeof badgeEl.replaceChildren === "function") {
          let numEl = badgeEl.querySelector?.(".sj-n");
          if (!numEl) {
            rollCounterSlot(badgeEl, "", false);
            numEl = document.createElement("span");
            numEl.className = "sj-n";
            badgeEl.replaceChildren(numEl, document.createTextNode(tx("collie.unreadPillSuffix", " 未读")));
          }
          rollCounterSlot(numEl, compactCount, unreadIncreased);
        } else {
          const unreadSuf = tx("collie.unreadPillSuffix", " 未读");
          const nextText = `${compactCount}${unreadSuf}`;
          const nextHtml = `<span class="sj-n">${compactCount}</span>${esc(unreadSuf)}`;
          if (badgeEl.textContent !== nextText || badgeEl.innerHTML !== nextHtml) {
            badgeEl.textContent = nextText;
            badgeEl.innerHTML = nextHtml;
          }
        }
        badgeEl.hidden = false;
      } else {
        const oldNum = badgeEl.querySelector?.(".sj-n");
        if (oldNum) rollCounterSlot(oldNum, "", false);
        if (badgeMode === 1) {
          if (oldNum) { badgeEl.textContent = ""; badgeEl.innerHTML = ""; }
          rollCounterSlot(badgeEl, compactCount, unreadIncreased);
          if (typeof badgeEl.replaceChildren !== "function" && badgeEl.innerHTML !== compactCount) badgeEl.innerHTML = compactCount;
          badgeEl.hidden = false;
        } else {
          rollCounterSlot(badgeEl, "", false);
          if (badgeEl.textContent !== "") badgeEl.textContent = "";
          if (badgeEl.innerHTML !== "") badgeEl.innerHTML = "";
          badgeEl.hidden = true;
        }
      }
    }
    btn.classList.toggle("stage-unread", isStage1);
    btn.classList.toggle("has-unread", unreadCount > 0);
    if (btn.title !== ariaText) {
      btn.title = ariaText;
      btn.setAttribute("aria-label", ariaText);
    }
    if (visibleNow !== show) {
      setSuperJumpVisible(btn, show, sc, { immediate: !show && pendingOpen });
    }
    if (!show) {
      if (btn._jumpNudgeTimer) { clearTimeout(btn._jumpNudgeTimer); btn._jumpNudgeTimer = 0; }
      btn.classList.remove("nudge-a", "nudge-b");
    } else if (unreadIncreased && !prefersReducedMotion() && !document.hidden) {
      _jumpNudgeAlt = !_jumpNudgeAlt;
      btn.classList.remove("nudge-a", "nudge-b");
      btn.classList.add(_jumpNudgeAlt ? "nudge-a" : "nudge-b");
      if (btn._jumpNudgeTimer) clearTimeout(btn._jumpNudgeTimer);
      btn._jumpNudgeTimer = setTimeout(() => {
        btn._jumpNudgeTimer = 0;
        btn.classList.remove("nudge-a", "nudge-b");
      }, 280);
    }
  }
  function maybeScheduleReadAtBottom(opts = {}) {
    if (anchorWin || isMainChatObscuredForRead(true)) return;
    if ((!unreadAnchorApplied && computeUnreadInfo().count > 0) || collieInitialAnchor?.mode === "unread") return;
    const latestId = latestPersistedEntryId();
    if (!latestId) return;
    if (entryIdNum(latestId) <= entryIdNum(readCursorId) && entryIdNum(latestId) <= entryIdNum(serverReadCursorId)) return;
    const sc = $("#super-thread")?.parentElement;
    if (!sc || sc.clientHeight <= 0) return;
    const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight;
    if (dist > AT_BOTTOM_PX) return;
    commitChatRead(latestId, opts);
    updateSuperJump();
  }
  let olderGuardUntil = 0, collieScrollDir = 0, collieLastST = 0;
  function maybeAdvanceReadByScroll(sc = viewScroller("collie")) {
    if (anchorWin || isMainChatObscuredForRead(true) || collieInitialAnchor) return;
    if (!sc || sc.clientHeight <= 0 || performance.now() < programmaticScrollUntil || performance.now() < olderGuardUntil) return;
    if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ fromUserScroll: true });
    if (activeThreadRoot) return;
    const curN = entryIdNum(readCursorId);
    if (curN <= 0) return;
    const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight;
    if (dist <= AT_BOTTOM_PX) {
      maybeScheduleReadAtBottom();
      return;
    }
    if (collieScrollDir < 0) return;
    const unreadNow = computeUnreadInfo();
    if (!unreadNow.count) return;
    const box = $("#super-thread");
    if (!box) return;
    const msgs = box.querySelectorAll(".msg[data-id], .event[data-id]");
    if (!msgs || !msgs.length) return;
    const sr = sc.getBoundingClientRect();
    const cutoff = sr.top + 24;
    let lo = 0, hi = msgs.length - 1, passedIdx = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const mr = msgs[mid].getBoundingClientRect();
      if (mr.bottom <= cutoff) {
        passedIdx = mid;
        lo = mid + 1;
      } else {
        hi = mid - 1;
      }
    }
    if (passedIdx < 0) return;
    const all = chatEntries();
    const byId = new Map();
    for (let i = 0; i < all.length; i++) {
      if (all[i]?.id) byId.set(all[i].id, all[i]);
    }
    let advanceId = "";
    for (let i = passedIdx; i >= 0; i--) {
      const id = msgs[i]?.dataset?.id || "";
      const n = entryIdNum(id);
      if (n <= curN) break;
      const ent = byId.get(id);
      if (ent && isSubstantiveUnread(ent)) {
        advanceId = id;
        break;
      }
    }
    if (!advanceId) return;
    commitChatRead(advanceId);
    updateSuperJump();
    renderSide();
  }
  function scheduleScrollReadCheck(delayMs = 260) {
    clearScrollReadTimer();
    scrollReadTimer = setTimeout(() => {
      scrollReadTimer = 0;
      maybeAdvanceReadByScroll();
    }, delayMs);
  }

  const ADJACENT_RECEDE_MAX_MS = 5 * 60 * 1000;
  function findAdjacentRecedeTarget(list, userMsgIdx) {
    if (!Array.isArray(list) || userMsgIdx <= 0) return null;
    const u = list[userMsgIdx];
    if (!u || u.role !== "user" || u.re?.entry) return null;
    const byId = new Map();
    for (let i = 0; i < list.length; i++) {
      if (list[i]?.id) byId.set(list[i].id, list[i]);
    }
    const uTopic = effectiveEntryTopic(u, list, byId);
    for (let j = userMsgIdx - 1; j >= 0; j--) {
      const prev = list[j];
      if (!prev || prev.role === "event") continue;
      const prevTopic = effectiveEntryTopic(prev, list, byId);
      if (uTopic && topicsConflict(prevTopic, uTopic)) continue;
      if (prev.role !== "collie" || !prev.id) return null;
      if (prevTopic !== uTopic) return null;
      const hasOpts = Array.isArray(prev.options) && prev.options.some((o) => typeof o === "string" && o.trim());
      if (!hasOpts) return null;
      if (prev.pick && prev.pick.state) return null;
      if (dismissedLocal.has(prev.id) || pickedReplyOpts.has(prev.id)) return null;
      const prevAt = +new Date(prev.at) || 0;
      const uAt = +new Date(u.at) || Date.now();
      if (!prevAt) return null;
      const age = Math.max(0, uAt - prevAt);
      return age <= ADJACENT_RECEDE_MAX_MS ? prev : null;
    }
    return null;
  }
  function optimisticallyReceded(id, list = chatEntries()) {
    if (!id || !pendingSays.length || !Array.isArray(list) || !list.length) return false;
    for (let i = list.length - 1; i >= 0; i--) {
      const m = list[i];
      if (!m || !m._localId) continue;
      if (m.role !== "user" || m.re?.entry) continue;
      const hit = findAdjacentRecedeTarget(list, i);
      if (hit && hit.id === id) return true;
    }
    return false;
  }

  let older = [], olderMore = null, olderBusy = false, olderBgFetch = false, olderShowRow = false, olderRowTimer = 0, superScrollRAF = 0;
  let anchorWin = null; // { entries, hasOlder, hasNewer, anchorId }
  let newerBusy = false, newerShowRow = false, newerRowTimer = 0;
  let tdEntries = [];
  const OLDER_TRIM_THRESHOLD = 250;
  const OLDER_TRIM_KEEP = 60;
  const ANCHOR_WIN_HALF = 120;
  const ANCHOR_WIN_PAGE = 80;
  const ANCHOR_WIN_MAX = 360;
  const ANCHOR_WIN_TRIM_TARGET = 320;
  const TD_CACHE_MAX = 480;
  let olderTrimTimer = 0;
  function cancelOlderTrimTimer() {
    if (olderTrimTimer) { clearTimeout(olderTrimTimer); olderTrimTimer = 0; }
  }
  function canTrimOlderAtBottom(sc = $("#super-thread")?.parentElement) {
    if (anchorWin || !older.length || view !== "collie" || !sc || !sc.isConnected || sc.clientHeight <= 0) return false;
    if (olderBusy || activeJump || flashEntry.until > Date.now() || collieLayoutLock || collieInitialAnchor) return false;
    if (activeCollieRestore && performance.now() < activeCollieRestore.until) return false;
    if (collieScrolling || collieRevealScrollActive || activeThreadRoot || openInlineDecisionId || superSearchOpen) return false;
    if (vvTransitioning || isKbFlipActive() || superComposing) return false;
    if (!isCollieNearBottom(sc)) return false;
    if (sessionUnreadMarkerId && older.some((e) => e?.id === sessionUnreadMarkerId) && computeUnreadInfo().count > 0) return false;
    return true;
  }
  function maybeTrimOlderAtBottom(sc = $("#super-thread")?.parentElement) {
    cancelOlderTrimTimer();
    if (!canTrimOlderAtBottom(sc)) return false;
    const supArr = sup.entries || [];
    const have = new Set();
    for (let i = 0; i < supArr.length; i++) if (supArr[i]?.id) have.add(supArr[i].id);
    const oldUnique = older.filter((e) => e?.id && !have.has(e.id));
    if (oldUnique.length + supArr.length <= OLDER_TRIM_THRESHOLD) return false;
    const keepOlder = Math.max(0, OLDER_TRIM_KEEP - supArr.length);
    if (oldUnique.length - keepOlder <= 0) return false;
    const distBefore = Math.max(0, sc.scrollHeight - sc.scrollTop - sc.clientHeight);
    const fromBottomBefore = sc.scrollHeight - sc.scrollTop;
    const wasStick = collieStickBottom;
    older = keepOlder > 0 ? oldUnique.slice(oldUnique.length - keepOlder) : [];
    olderMore = true;
    olderCommitChainLatch = false;
    cancelOlderRecheckRAF();
    tdEntries = [];
    _chatEntriesCache = null;
    _knownEntriesCache = null;
    _lastRenderedSuperEntries = null;
    tdRootFetchTried.clear();
    if (distBefore <= 1) {
      renderSuper({ noEnterAnim: true });
    } else {
      renderSuper({
        noEnterAnim: true,
        once: true,
        restore: { atBottom: false, useFromBottom: true, fromBottom: fromBottomBefore, scrollTop: sc.scrollTop },
      });
      if (wasStick) setCollieBottomStick(true);
    }
    captureViewScroll("collie", null, navCur);
    syncCollieResizeBaseline();
    return true;
  }
  function scheduleOlderTrimAtBottom(sc = $("#super-thread")?.parentElement, delayMs = 320) {
    cancelOlderTrimTimer();
    if (anchorWin || !older.length) return;
    const flashRemain = flashEntry.until > Date.now() ? (flashEntry.until - Date.now() + 40) : 0;
    olderTrimTimer = setTimeout(() => {
      olderTrimTimer = 0;
      maybeTrimOlderAtBottom(sc);
    }, Math.max(delayMs, flashRemain));
  }
  let _chatEntriesCache = null;
  let _knownEntriesCache = null;
  let _lastRenderedSuperEntries = null;
  function invalidateEntryCaches() {
    _chatEntriesCache = null;
    _knownEntriesCache = null;
  }
  function patchHistoryEntryField(id, patch) {
    if (!id) return;
    let changed = false;
    const patchArr = (arr) => {
      if (!arr || !arr.length) return arr;
      const idx = arr.findIndex((x) => x?.id === id);
      if (idx < 0) return arr;
      const next = arr.slice();
      next[idx] = { ...arr[idx], ...patch };
      changed = true;
      return next;
    };
    older = patchArr(older);
    if (anchorWin) anchorWin.entries = patchArr(anchorWin.entries);
    tdEntries = patchArr(tdEntries);
    if (changed) invalidateEntryCaches();
  }
  function mergeTdEntries(batch) {
    if (!Array.isArray(batch) || !batch.length) return false;
    const byId = new Map();
    for (let i = 0; i < tdEntries.length; i++) if (tdEntries[i]?.id) byId.set(tdEntries[i].id, tdEntries[i]);
    const prevSize = byId.size;
    for (let i = 0; i < batch.length; i++) if (batch[i]?.id) byId.set(batch[i].id, batch[i]);
    if (byId.size === prevSize) return false;
    const merged = [...byId.values()].sort((a, b) => entryIdNum(a.id) - entryIdNum(b.id));
    if (merged.length > TD_CACHE_MAX) {
      const keepIds = new Set(batch.map((e) => e?.id).filter(Boolean));
      const trimmed = [];
      let drop = merged.length - TD_CACHE_MAX;
      for (let i = 0; i < merged.length; i++) {
        if (drop > 0 && !keepIds.has(merged[i].id)) { drop--; continue; }
        trimmed.push(merged[i]);
      }
      tdEntries = trimmed.length > TD_CACHE_MAX ? trimmed.slice(trimmed.length - TD_CACHE_MAX) : trimmed;
    } else {
      tdEntries = merged;
    }
    _knownEntriesCache = null;
    return true;
  }
  function exitAnchorWindowToTail() {
    clearTimeout(newerRowTimer); newerRowTimer = 0; newerShowRow = false;
    clearTimeout(olderRowTimer); olderRowTimer = 0; olderShowRow = false;
    const hadHist = !!(anchorWin || older.length || sup.earlier);
    anchorWin = null;
    older = [];
    olderMore = hadHist ? true : (sup.earlier ? true : null);
    tdEntries = [];
    tdRootFetchTried.clear();
    invalidateEntryCaches();
    _lastRenderedSuperEntries = null;
  }
  function findChatEntryById(id) {
    if (!id) return null;
    const cur = chatEntries();
    for (let i = cur.length - 1; i >= 0; i--) {
      if (cur[i]?.id === id) return cur[i];
    }
    const known = allKnownEntries();
    if (known !== cur) {
      for (let i = known.length - 1; i >= 0; i--) {
        if (known[i]?.id === id) return known[i];
      }
    }
    if (_lastRenderedSuperEntries) {
      for (let i = _lastRenderedSuperEntries.length - 1; i >= 0; i--) {
        if (_lastRenderedSuperEntries[i]?.id === id) return _lastRenderedSuperEntries[i];
      }
    }
    return null;
  }
  function liveChatEntries() {
    const supArr = sup.entries || [];
    if (!older.length && !pendingSays.length) return supArr;
    if (pendingSays.length) {
      const have = new Set();
      const byClientId = new Map();
      for (let i = 0; i < supArr.length; i++) {
        const e = supArr[i];
        if (!e?.id) continue;
        have.add(e.id);
        if (e.client_msg_id) byClientId.set(e.client_msg_id, e.id);
      }
      const claimed = new Set();
      for (let i = pendingSays.length - 1; i >= 0; i--) {
        const m = pendingSays[i];
        if (m.id && have.has(m.id)) {
          claimed.add(m.id);
          rememberPromotedPending(m.id, m._localId);
          pendingSays.splice(i, 1);
          continue;
        }
        if (m.client_msg_id && byClientId.has(m.client_msg_id)) {
          const realId = byClientId.get(m.client_msg_id);
          m.id = realId;
          claimed.add(realId);
          rememberPromotedPending(realId, m._localId);
          pendingSays.splice(i, 1);
          continue;
        }
      }
      if (pendingSays.length) {
        for (let i = 0; i < pendingSays.length; i++) {
          const m = pendingSays[i];
          if (m.id) continue;
          const afterNum = m._afterNum || 0;
          const mRe = m.re?.entry || "";
          let hitId = "";
          for (let j = supArr.length - 1; j >= 0; j--) {
            const e = supArr[j];
            if (!e?.id) continue;
            if (afterNum > 0 && entryIdNum(e.id) <= afterNum) break;
            if (e.role !== "user" || e.client_msg_id || claimed.has(e.id)) continue;
            if (e.text === m.text && (e.re?.entry || "") === mRe) {
              hitId = e.id;
              break;
            }
          }
          if (hitId) {
            m.id = hitId;
            claimed.add(hitId);
            rememberPromotedPending(hitId, m._localId);
            pendingSays.splice(i, 1);
            i--;
          }
        }
      }
      if (!older.length && !pendingSays.length) return supArr;
    }
    const oldArr = older;
    const pLen = pendingSays.length;
    const pKey = pLen ? pendingSays.map((m) => `${m._localId || ""}:${m.id || ""}:${m.client_msg_id || ""}:${m.text?.length || 0}`).join("|") : "";
    if (_chatEntriesCache &&
      _chatEntriesCache.supArr === supArr && _chatEntriesCache.supLen === supArr.length &&
      _chatEntriesCache.oldArr === oldArr && _chatEntriesCache.oldLen === oldArr.length &&
      _chatEntriesCache.pKey === pKey) {
      return _chatEntriesCache.out;
    }
    const have = new Set(supArr.map((e) => e.id));
    const old = oldArr.length ? oldArr.filter((e) => !have.has(e.id)) : [];
    const out = old.length || pLen ? [...old, ...supArr, ...pendingSays] : supArr;
    _chatEntriesCache = { supArr, supLen: supArr.length, oldArr, oldLen: oldArr.length, pKey, out };
    return out;
  }
  function chatEntries() {
    return anchorWin ? anchorWin.entries : liveChatEntries();
  }
  function allKnownEntries() {
    const live = liveChatEntries();
    if (!anchorWin && !tdEntries.length) return live;
    const winArr = anchorWin?.entries || null;
    const tdArr = tdEntries;
    if (_knownEntriesCache &&
      _knownEntriesCache.live === live && _knownEntriesCache.liveLen === live.length &&
      _knownEntriesCache.winArr === winArr && _knownEntriesCache.winLen === (winArr?.length || 0) &&
      _knownEntriesCache.tdArr === tdArr && _knownEntriesCache.tdLen === tdArr.length) {
      return _knownEntriesCache.out;
    }
    const byId = new Map();
    const unsynced = [];
    const addList = (arr) => {
      if (!arr) return;
      for (let i = 0; i < arr.length; i++) {
        const e = arr[i];
        if (!e) continue;
        if (e.id) byId.set(e.id, e);
        else unsynced.push(e);
      }
    };
    addList(tdArr);
    addList(winArr);
    addList(live);
    const out = [...byId.values()].sort((a, b) => entryIdNum(a.id) - entryIdNum(b.id));
    if (unsynced.length) out.push(...unsynced);
    _knownEntriesCache = { live, liveLen: live.length, winArr, winLen: winArr?.length || 0, tdArr, tdLen: tdArr.length, out };
    return out;
  }
  const canLoadOlder = () => (anchorWin ? !!anchorWin.hasOlder : (olderMore ?? !!sup.earlier));
  const canLoadNewer = () => !!(anchorWin && anchorWin.hasNewer);
  function collectAnchorKeepIds(snap) {
    const out = [];
    const seen = new Set();
    const push = (id) => {
      if (typeof id !== "string" || !id || seen.has(id)) return;
      seen.add(id);
      out.push(id);
    };
    if (snap) {
      push(snap.anchorId);
      if (Array.isArray(snap.fallbackIds)) {
        for (let i = 0; i < snap.fallbackIds.length; i++) push(snap.fallbackIds[i]);
      }
      if (Array.isArray(snap.fallbacks)) {
        for (let i = 0; i < snap.fallbacks.length; i++) push(snap.fallbacks[i]?.id);
      }
    }
    return out;
  }
  function sliceWindowKeepingAnchor(entries, targetLen, keepIds, preferEnd = "head") {
    const n = entries.length;
    if (n <= targetLen) return { entries, trimmedHead: false, trimmedTail: false };
    let start = preferEnd === "tail" ? (n - targetLen) : 0;
    let end = start + targetLen;
    const ids = Array.isArray(keepIds) ? keepIds : (keepIds ? [keepIds] : []);
    let anchorIdx = -1;
    for (let k = 0; k < ids.length && anchorIdx < 0; k++) {
      const want = ids[k];
      if (!want) continue;
      for (let i = 0; i < n; i++) {
        if (entries[i]?.id === want) { anchorIdx = i; break; }
      }
    }
    if (anchorIdx >= 0) {
      const pad = Math.min(20, Math.floor(targetLen / 8));
      if (anchorIdx + pad >= end) {
        end = Math.min(n, Math.max(targetLen, anchorIdx + pad + 1));
        start = Math.max(0, end - targetLen);
      } else if (anchorIdx - pad < start) {
        start = Math.max(0, Math.min(n - targetLen, anchorIdx - pad));
        end = Math.min(n, start + targetLen);
      }
    }
    return {
      entries: entries.slice(start, end),
      trimmedHead: start > 0,
      trimmedTail: end < n,
    };
  }
  function tryReattachAnchorEntries(entries, hasOlder, hasNewer, mustKeep = "") {
    const supArr = sup.entries || [];
    const firstSupN = supArr.length ? entryIdNum(supArr[0]?.id) : 0;
    const lastWinN = entries.length ? entryIdNum(entries[entries.length - 1]?.id) : 0;
    const touchesLive = !hasNewer || (firstSupN > 0 && lastWinN >= firstSupN - 1);
    if (!touchesLive) return false;
    const supIds = new Set(supArr.map((e) => e?.id).filter(Boolean));
    let oldTail = entries.filter((e) => e?.id && !supIds.has(e.id));
    let nextMore = !!hasOlder;
    if (oldTail.length + supArr.length > ANCHOR_WIN_MAX) {
      const keepOld = Math.max(0, ANCHOR_WIN_TRIM_TARGET - supArr.length);
      const sliced = keepOld > 0 ? oldTail.slice(oldTail.length - keepOld) : [];
      const keepList = Array.isArray(mustKeep) ? mustKeep : (mustKeep ? [mustKeep] : []);
      let primaryKeep = "";
      for (let i = 0; i < keepList.length; i++) {
        const kid = keepList[i];
        if (kid && (supIds.has(kid) || entries.some((e) => e?.id === kid))) {
          primaryKeep = kid;
          break;
        }
      }
      if (primaryKeep && !supIds.has(primaryKeep) && !sliced.some((e) => e?.id === primaryKeep)) {
        return false;
      }
      oldTail = sliced;
      nextMore = true;
    }
    older = oldTail;
    olderMore = nextMore;
    anchorWin = null;
    invalidateEntryCaches();
    return true;
  }
  function showOlderRowIfAtTop(keepPos = true) {
    if (!olderBusy || olderShowRow || olderBgFetch || collieTouchActive || (collieTouchMomentum && collieScrolling)) return;
    const scroller = $("#super-thread")?.parentElement || null;
    if (scroller && (scroller.scrollTop < 0 || scroller.scrollTop > 80)) return;
    olderShowRow = true;
    const snap = keepPos && scroller
      ? (collieLayoutLock?.snap || { ...captureColliePos(scroller), useFromBottom: true })
      : null;
    renderSuper(snap ? { restore: snap, once: true } : undefined);
  }
  function commitOlderBatch(p) {
    if (!p) return false;
    const { batch, hasMoreOlder: initHasMore, inAnchor, keepPos, bgFetch, untilId, hadRow } = p;
    const scroller = $("#super-thread")?.parentElement || null;
    let added = false, trimmedBottom = false;
    let finalSnap = null;
    if (!(inAnchor && !anchorWin)) {
      let hasMoreOlder = !!initHasMore;
      if (keepPos && scroller) {
        const pos = captureColliePos(scroller);
        const anc = pos?.anchorId ? null : captureCollieAnchor(scroller);
        finalSnap = collieLayoutLock?.snap || {
          ...pos,
          atBottom: false,
          ...(anc || null),
          useFromBottom: true,
        };
      }
      const keepIds = collectAnchorKeepIds(finalSnap);
      if (anchorWin) {
        if (batch.length) {
          const seen = new Set(anchorWin.entries.map((x) => x?.id));
          const fresh = batch.filter((x) => x?.id && !seen.has(x.id));
          if (fresh.length) {
            let next = [...fresh, ...anchorWin.entries];
            if (next.length > ANCHOR_WIN_MAX) {
              const sliced = sliceWindowKeepingAnchor(next, ANCHOR_WIN_TRIM_TARGET, keepIds, "head");
              next = sliced.entries;
              if (sliced.trimmedTail) {
                anchorWin.hasNewer = true;
                trimmedBottom = true;
              }
              if (sliced.trimmedHead) hasMoreOlder = true;
            }
            anchorWin.entries = next;
            added = true;
          }
        }
        anchorWin.hasOlder = hasMoreOlder;
        olderMore = hasMoreOlder;
        invalidateEntryCaches();
      } else {
        if (batch.length) {
          const seen = new Set(older.map((x) => x?.id));
          const fresh = batch.filter((x) => x?.id && !seen.has(x.id));
          if (fresh.length) {
            older = [...fresh, ...older];
            added = true;
          }
        }
        olderMore = hasMoreOlder;
        if (!untilId && added && (older.length + (sup.entries?.length || 0)) > ANCHOR_WIN_MAX) {
          const combined = liveChatEntries().filter((e) => e?.id);
          const sliced = sliceWindowKeepingAnchor(combined, ANCHOR_WIN_TRIM_TARGET, keepIds, "head");
          if (sliced.trimmedTail) {
            anchorWin = {
              entries: sliced.entries,
              hasOlder: !!olderMore || sliced.trimmedHead,
              hasNewer: true,
              anchorId: keepIds[0] || "",
            };
            older = [];
            olderMore = anchorWin.hasOlder;
            trimmedBottom = true;
          } else if (sliced.trimmedHead) {
            const supIds = new Set((sup.entries || []).map((e) => e?.id).filter(Boolean));
            older = sliced.entries.filter((e) => e?.id && !supIds.has(e.id));
            olderMore = true;
          }
        }
        invalidateEntryCaches();
      }
    }
    if (!added && !hadRow) {
      return false;
    }
    if (finalSnap && trimmedBottom) finalSnap.useFromBottom = false;
    if (!finalSnap && keepPos && scroller) {
      finalSnap = collieLayoutLock?.snap || { ...captureColliePos(scroller), useFromBottom: !trimmedBottom };
    }
    const preST = scroller ? scroller.scrollTop : 0;
    if (added) {
      clearScrollReadTimer();
      olderGuardUntil = performance.now() + 800;
      collieScrollDir = -1;
      olderCommitChainLatch = true;
    }
    if (!bgFetch || added) {
      // Only play the top-edge entrance reveal when the user paused at the top
      // and actually saw the loading row; silent scroll prefetch must not fade
      // messages just above the viewport from opacity: 0.
      const earlierPrepend = added && !bgFetch && !!hadRow;
      renderSuper(finalSnap ? { restore: finalSnap, once: true, earlierPrepend } : { noEnterAnim: true, earlierPrepend });
    }
    if (scroller) {
      collieLastST = scroller.scrollTop;
      if (added) {
        olderCommitTop = scroller.scrollTop;
        if (finalSnap && (p.fromTouch || preST <= 80) && typeof requestAnimationFrame === "function") {
          cancelOlderRecheckRAF();
          const recheckSnap = finalSnap;
          olderRecheckRAF = requestAnimationFrame(() => {
            olderRecheckRAF = 0;
            if (view !== "collie" || collieTouchActive || activeJump || collieStickBottom || !scroller || scroller.clientHeight <= 0) return;
            applyCollieAnchor(scroller, recheckSnap);
            syncCollieContentAnchor(scroller, recheckSnap);
            collieLastST = scroller.scrollTop;
            olderCommitTop = scroller.scrollTop;
            updateSuperJump();
          });
        }
      }
    }
    return added;
  }
  function flushPendingOlderBatch(opts = null) {
    clearPendingOlderRetry();
    if (!pendingOlderCommit || view !== "collie") return false;
    const force = !!opts?.force;
    const sc = $("#super-thread")?.parentElement || null;
    if (!force) {
      if (collieTouchActive || (collieTouchMomentum && collieScrolling)) return false;
      if (sc && sc.scrollTop < 0) {
        schedulePendingOlderRetry(80);
        return false;
      }
      collieTouchMomentum = false;
    }
    const p = pendingOlderCommit;
    pendingOlderCommit = null;
    return commitOlderBatch(p);
  }
  function showNewerRowIfAtBottom(keepPos = true) {
    if (!newerBusy || newerShowRow || !anchorWin) return;
    const scroller = $("#super-thread")?.parentElement || null;
    if (scroller && scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight > 80) return;
    newerShowRow = true;
    const anc = keepPos && scroller ? captureCollieAnchor(scroller) : null;
    const snap = keepPos && scroller
      ? (collieLayoutLock?.snap || { atBottom: false, scrollTop: scroller.scrollTop, ...(anc || { anchorId: "", anchorOffset: 0 }) })
      : null;
    renderSuper(snap ? { restore: snap, once: true, noEnterAnim: true } : { noEnterAnim: true });
  }
  async function loadOlder(keepPos = true, untilId = "") {
    cancelOlderTrimTimer();
    if (pendingOlderCommit) {
      if (!untilId && keepPos) return false;
      flushPendingOlderBatch({ force: true });
    }
    const curList = chatEntries();
    const first = curList.find((e) => e?.id);
    if (olderBusy || newerBusy || !first) return false;
    const scroller = $("#super-thread")?.parentElement || null;
    const fromTouchStart = !!(collieTouchActive || collieTouchMomentum);
    const bgFetch = !!(keepPos && untilId);
    const inAnchor = !!anchorWin;
    olderBusy = true;
    olderBgFetch = bgFetch;
    olderShowRow = false;
    clearTimeout(olderRowTimer);
    olderRowTimer = 0;
    if (!bgFetch) {
      olderRowTimer = setTimeout(() => {
        olderRowTimer = 0;
        showOlderRowIfAtTop(keepPos);
      }, !scroller || scroller.scrollTop <= 40 ? 90 : 160);
    }
    let batch = null;
    let hasMoreOlder = false;
    let fetched = false;
    try {
      let url = `/api/super/earlier?before=${encodeURIComponent(first.id)}`;
      if (untilId) url += `&until=${encodeURIComponent(untilId)}`;
      const r = await api(url);
      batch = r.entries || [];
      hasMoreOlder = batch.length ? !!(r.has_older ?? r.more) : false;
      fetched = true;
    } catch (e) { toast(e.message, "attn"); }
    clearTimeout(olderRowTimer);
    olderRowTimer = 0;
    const hadRow = olderShowRow;
    olderShowRow = false;
    olderBusy = false;
    olderBgFetch = false;
    if (!fetched) {
      if (hadRow) renderSuper({ noEnterAnim: true });
      return false;
    }
    const liveScroller = $("#super-thread")?.parentElement || scroller;
    const fromTouch = fromTouchStart || !!(collieTouchActive || collieTouchMomentum);
    const payload = { batch, hasMoreOlder, inAnchor, keepPos, bgFetch, untilId, hadRow, fromTouch };
    // Never prepend DOM nodes mid-rubber-band (scrollTop < 0), mid-touch-drag,
    // or mid-touch-momentum; stash and commit cleanly once settled at scrollTop >= 0.
    if (!untilId && keepPos && liveScroller
      && (liveScroller.scrollTop < 0 || collieTouchActive || (collieTouchMomentum && collieScrolling))) {
      pendingOlderCommit = payload;
      if (!collieTouchActive && !collieScrolling && liveScroller.scrollTop < 0) {
        schedulePendingOlderRetry(80);
      }
      return false;
    }
    return commitOlderBatch(payload);
  }
  async function loadNewer(keepPos = true) {
    if (!anchorWin || !anchorWin.hasNewer || newerBusy || olderBusy) return false;
    if (activeJump?.phase === "settling") cancelActiveJump();
    let last = null;
    for (let i = anchorWin.entries.length - 1; i >= 0; i--) {
      if (anchorWin.entries[i]?.id) { last = anchorWin.entries[i]; break; }
    }
    if (!last) return false;
    const scroller = $("#super-thread")?.parentElement || null;
    newerBusy = true;
    newerShowRow = false;
    clearTimeout(newerRowTimer);
    newerRowTimer = setTimeout(() => {
      newerRowTimer = 0;
      showNewerRowIfAtBottom(keepPos);
    }, !scroller || scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight <= 40 ? 90 : 160);
    let added = false, reattached = false;
    let finalSnap = null;
    try {
      const r = await api(`/api/super/earlier?after=${encodeURIComponent(last.id)}&limit=${ANCHOR_WIN_PAGE}`);
      if (anchorWin) {
        const batch = r.entries || [];
        const hasMoreNewer = batch.length ? !!(r.has_newer ?? r.more) : false;
        if (keepPos && scroller) {
          const anc = captureCollieAnchor(scroller);
          finalSnap = collieLayoutLock?.snap || {
            atBottom: false,
            scrollTop: scroller.scrollTop,
            ...(anc || { anchorId: "", anchorOffset: 0 }),
          };
        }
        const keepIds = collectAnchorKeepIds(finalSnap);
        const seen = new Set(anchorWin.entries.map((x) => x?.id));
        const fresh = batch.filter((x) => x?.id && !seen.has(x.id));
        let next = fresh.length ? [...anchorWin.entries, ...fresh] : anchorWin.entries;
        if (fresh.length) added = true;
        if (tryReattachAnchorEntries(next, !!anchorWin.hasOlder, hasMoreNewer, keepIds)) {
          reattached = true;
          added = true;
        } else {
          let nextHasNewer = hasMoreNewer;
          if (next.length > ANCHOR_WIN_MAX) {
            const sliced = sliceWindowKeepingAnchor(next, ANCHOR_WIN_TRIM_TARGET, keepIds, "tail");
            next = sliced.entries;
            if (sliced.trimmedHead) anchorWin.hasOlder = true;
            if (sliced.trimmedTail) nextHasNewer = true;
          }
          anchorWin.entries = next;
          anchorWin.hasNewer = nextHasNewer;
          invalidateEntryCaches();
        }
      }
    } catch (e) { toast(e.message, "attn"); }
    clearTimeout(newerRowTimer);
    newerRowTimer = 0;
    const hadRow = newerShowRow;
    newerShowRow = false;
    newerBusy = false;
    if (!added && !hadRow) return false;
    renderSuper(finalSnap ? { restore: finalSnap, once: true, noEnterAnim: true } : { noEnterAnim: true });
    if (scroller) {
      collieLastST = scroller.scrollTop;
      if (reattached && isCollieNearBottom(scroller)) scheduleOlderTrimAtBottom(scroller, 320);
    }
    return added;
  }
  async function loadAnchorWindow(targetId, isCanceled) {
    if (!targetId || entryIdNum(targetId) <= 0) return false;
    while (olderBusy || newerBusy) {
      await new Promise((r) => setTimeout(r, 35));
      if (isCanceled?.()) return false;
    }
    if (isCanceled?.()) return false;
    clearPendingOlderRetry();
    cancelOlderRecheckRAF();
    pendingOlderCommit = null;
    olderCommitChainLatch = false;
    olderBusy = true;
    olderBgFetch = true;
    let ok = false;
    try {
      const r = await api(`/api/super/earlier?anchor=${encodeURIComponent(targetId)}&win=${ANCHOR_WIN_HALF}`);
      if (isCanceled?.()) return false;
      const batch = r.entries || [];
      if (batch.length && batch.some((x) => x?.id === targetId)) {
        const hasOlder = !!(r.has_older ?? r.more);
        const hasNewer = !!r.has_newer;
        if (!tryReattachAnchorEntries(batch, hasOlder, hasNewer, targetId)) {
          anchorWin = { entries: batch, hasOlder, hasNewer, anchorId: targetId };
          older = [];
          olderMore = hasOlder;
          invalidateEntryCaches();
        }
        ok = true;
      }
    } catch (e) { toast(e.message, "attn"); }
    finally {
      olderBusy = false;
      olderBgFetch = false;
    }
    if (ok && !isCanceled?.()) {
      clearScrollReadTimer();
      renderSuper({ noEnterAnim: true });
    }
    return ok;
  }
  const entrySelector = (id) => {
    const eid = CSS.escape(id);
    return `#v-collie .msg[data-id="${eid}"], #v-collie .event[data-id="${eid}"]`;
  };
  let flashClearTimer = 0;
  function clearJumpFlashes() {
    if (flashClearTimer) { clearTimeout(flashClearTimer); flashClearTimer = 0; }
    if (typeof document?.querySelectorAll !== "function") return;
    for (const el of document.querySelectorAll("#v-collie .msg.flash, #v-collie .event.flash, #v-collie .inplace-receipt.flash, #v-collie .reply-receipt.flash, #v-collie .rf-row.flash")) {
      el.classList.remove("flash");
    }
  }
  function triggerJumpFlash(targetId, sourceId = "", opts = {}) {
    if (!targetId) return;
    const sel = entrySelector(targetId);
    const hit = document.querySelector(sel);
    if (!hit) return;
    const sameAlready = hit.classList.contains("flash");
    clearJumpFlashes();
    flashEntry = { id: targetId, sourceId: sourceId || "", until: Date.now() + 1400 };
    if (sameAlready) void hit.offsetWidth;
    hit.classList.add("flash");
    if (sourceId && sourceId !== targetId && typeof hit.querySelector === "function") {
      const sub = hit.querySelector(`.inplace-receipt[data-focus-msg="${CSS.escape(sourceId)}"]`)
        || hit.querySelector(".reply-receipt");
      if (sub) sub.classList.add("flash");
    }
    if (opts?.focus) {
      if (hit.tagName !== "A" && !hit.hasAttribute("tabindex")) hit.setAttribute("tabindex", "-1");
      hit.focus({ preventScroll: true });
    }
    flashClearTimer = setTimeout(() => {
      flashClearTimer = 0;
      if (flashEntry.id === targetId && Date.now() >= flashEntry.until) {
        clearJumpFlashes();
      }
    }, 1450);
  }
  function cancelActiveJump() {
    superJumpHiding = false;
    const j = activeJump;
    if (!j) return;
    activeJump = null;
    if (j.raf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(j.raf);
    if (j.timer) clearTimeout(j.timer);
    if (j.quietTimer) clearTimeout(j.quietTimer);
    if (j.ro) try { j.ro.disconnect(); } catch {}
    if (j.vv && j.onVV) {
      try {
        j.vv.removeEventListener("resize", j.onVV);
        j.vv.removeEventListener("scroll", j.onVV);
      } catch {}
    }
    if (j.box && j.onMedia) {
      try {
        j.box.removeEventListener("load", j.onMedia, true);
        j.box.removeEventListener("error", j.onMedia, true);
      } catch {}
    }
    if (j.onWinResize) {
      try { removeEventListener("resize", j.onWinResize); } catch {}
    }
  }
  function abortJumpOnUserScroll() {
    if (activeJump || performance.now() < programmaticScrollUntil || superJumpHiding) {
      const wasHiding = superJumpHiding;
      cancelActiveJump();
      jumpSeq++;
      programmaticScrollUntil = 0;
      if (wasHiding) updateSuperJump();
    }
  }
  function measureJumpTargetTop(sc, el) {
    const sr = sc.getBoundingClientRect();
    const mr = el.getBoundingClientRect();
    const ch = sc.clientHeight || sr.height || 0;
    const maxTop = Math.max(0, sc.scrollHeight - ch);
    const rawTop = sc.scrollTop + (mr.top - sr.top);
    const topPad = 24;
    const bottomReserve = ch >= 260 ? 48 : 16;
    const availH = Math.max(40, ch - topPad - bottomReserve);
    let topOffset;
    if (mr.height >= availH) {
      topOffset = topPad;
    } else {
      const centerOffset = (ch - mr.height) / 2;
      const maxUnobstructedTop = ch - bottomReserve - mr.height;
      topOffset = Math.max(topPad, Math.min(centerOffset, maxUnobstructedTop));
    }
    return Math.max(0, Math.min(maxTop, rawTop - topOffset));
  }
  function hasPendingJumpRichNear(el) {
    if (!el || typeof el.closest !== "function") return false;
    let row = el.closest(".say, .mine") || el;
    const pendingSel = ".rv-mermaid.is-pending, .rv-svg.is-pending, .md-math-pending, img.is-img-loading, .thumb:not(.broken) img:not([src])";
    for (let steps = 0; steps < 9 && row; steps++) {
      if (typeof row.querySelector === "function" && row.querySelector(pendingSel)) return true;
      row = row.previousElementSibling;
    }
    return false;
  }
  function beginJumpSettle(sc, box, targetId, sourceId, seq, opts = {}) {
    const expectKbDismiss = !!opts.expectKbDismiss;
    const minQuietMs = expectKbDismiss ? 520 : 280;
    const baseMaxMs = expectKbDismiss ? 1800 : 1600;
    const sel = entrySelector(targetId);
    const j = activeJump && activeJump.seq === seq ? activeJump : null;
    if (!j || !sc || !box) return;
    j.phase = "settling";
    j.targetId = targetId;
    j.sourceId = sourceId;
    j.box = box;
    j.lastSH = sc.scrollHeight;
    j.lastCH = sc.clientHeight;
    j.rearmedFlash = false;
    const startAt = performance.now();
    const hardCapAt = startAt + Math.max(baseMaxMs, 2200);

    const finish = () => {
      if (activeJump !== j) return;
      if (seq === jumpSeq && view === "collie" && sc.isConnected) {
        if (isKbFlipActive()) clearKbFlip();
        const hit = document.querySelector(sel);
        if (hit) {
          const want = measureJumpTargetTop(sc, hit);
          const drift = Math.abs(want - sc.scrollTop);
          if (drift > 2) {
            markProgrammaticScroll(180);
            sc.scrollTop = want;
            if (drift > 32 && !j.rearmedFlash) {
              j.rearmedFlash = true;
              triggerJumpFlash(targetId, sourceId, { focus: false });
            }
          }
        }
        captureViewScroll("collie", null, navCur);
        updateSuperJump();
      }
      cancelActiveJump();
      if (seq === jumpSeq && view === "collie") syncCollieResizeBaseline();
    };

    const armQuiet = (delay = minQuietMs) => {
      if (activeJump !== j) return;
      if (j.quietTimer) clearTimeout(j.quietTimer);
      j.quietTimer = setTimeout(() => {
        j.quietTimer = 0;
        if (activeJump !== j) return;
        const now = performance.now();
        const hit = document.querySelector(sel);
        const stillBusy = vvTransitioning || (hit && hasPendingJumpRichNear(hit));
        if (stillBusy && now < hardCapAt - 80) {
          armQuiet(240);
          return;
        }
        finish();
      }, delay);
    };

    const runCheck = () => {
      j.raf = 0;
      if (activeJump !== j || seq !== jumpSeq || view !== "collie" || !sc.isConnected) {
        cancelActiveJump();
        return;
      }
      if (isKbFlipActive()) clearKbFlip();
      const hit = document.querySelector(sel);
      if (!hit) return;
      const sh = sc.scrollHeight;
      const ch = sc.clientHeight;
      const st = sc.scrollTop;
      const want = measureJumpTargetTop(sc, hit);
      const drift = Math.abs(want - st);
      const geomChanged = sh !== j.lastSH || ch !== j.lastCH;
      j.lastSH = sh;
      j.lastCH = ch;
      if (drift > 2) {
        markProgrammaticScroll(200);
        sc.scrollTop = want;
        captureViewScroll("collie", null, navCur);
        updateSuperJump();
        if (drift > 32 && !j.rearmedFlash) {
          j.rearmedFlash = true;
          triggerJumpFlash(targetId, sourceId, { focus: false });
        }
        armQuiet(minQuietMs);
        if (typeof requestAnimationFrame === "function" && performance.now() < hardCapAt) {
          j.raf = requestAnimationFrame(runCheck);
        }
      } else if (geomChanged) {
        captureViewScroll("collie", null, navCur);
        updateSuperJump();
        armQuiet(minQuietMs);
      }
    };

    const scheduleRecheck = () => {
      if (activeJump !== j || seq !== jumpSeq) return;
      armQuiet(minQuietMs);
      if (typeof requestAnimationFrame === "function") {
        if (!j.raf) j.raf = requestAnimationFrame(runCheck);
      } else {
        runCheck();
      }
    };
    j.scheduleRecheck = scheduleRecheck;

    if (typeof ResizeObserver === "function") {
      j.ro = new ResizeObserver(scheduleRecheck);
      try { j.ro.observe(box); } catch {}
      try { j.ro.observe(sc); } catch {}
    }
    const vv = window.visualViewport;
    if (vv && typeof vv.addEventListener === "function") {
      j.vv = vv;
      j.onVV = scheduleRecheck;
      vv.addEventListener("resize", j.onVV);
      vv.addEventListener("scroll", j.onVV);
    }
    j.onWinResize = scheduleRecheck;
    if (typeof addEventListener === "function") {
      addEventListener("resize", j.onWinResize, { passive: true });
    }
    j.onMedia = (ev) => {
      if (ev?.target?.tagName === "IMG") scheduleRecheck();
    };
    box.addEventListener?.("load", j.onMedia, true);
    box.addEventListener?.("error", j.onMedia, true);

    j.timer = setTimeout(finish, baseMaxMs + (hasPendingJumpRichNear(document.querySelector(sel)) ? 600 : 0));
    armQuiet(minQuietMs);
    if (typeof requestAnimationFrame === "function") {
      j.raf = requestAnimationFrame(() => {
        j.raf = 0;
        runCheck();
        if (activeJump === j && !j.raf) j.raf = requestAnimationFrame(runCheck);
      });
    } else {
      runCheck();
    }
  }
  function resolveVisibleEntryId(id, allEntries = chatEntries()) {
    if (!id) return "";
    const byId = new Map();
    for (let i = 0; i < (allEntries?.length || 0); i++) {
      const x = allEntries[i];
      if (x?.id) byId.set(x.id, x);
    }
    let cur = id;
    const seen = new Set();
    while (cur && !seen.has(cur)) {
      seen.add(cur);
      const ent = byId.get(cur);
      if (!ent) return cur;
      if (ent.in_place && ent.re?.entry) {
        cur = ent.re.entry;
        continue;
      }
      return cur;
    }
    return id;
  }
  async function jumpToEntry(id, opts) {
    const rawId = id || "";
    const sourceId = opts?.sourceId || rawId;
    let targetId = resolveVisibleEntryId(opts?.targetId || rawId, allKnownEntries());
    if (!targetId) return;
    const seq = ++jumpSeq;
    cancelOlderTrimTimer();
    cancelActiveJump();
    cancelCollieLayoutLock();
    cancelInitialAnchor();
    clearKbFlip();
    if (typeof flushParkedSuperRows === "function") flushParkedSuperRows();
    activeCollieRestore = null;
    if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
    setCollieBottomStick(false);
    collieForceBottomUntil = 0;
    pendingOpen = false;
    renderPendingBar();
    if (activeWorkerKey && typeof closeWorkerDrawer === "function") {
      closeWorkerDrawer({ immediate: true });
    }
    if (activeThreadRoot && !isDesktopDrawerViewport() && typeof closeThreadDrawer === "function") {
      closeThreadDrawer({ dismissAll: true, immediate: true });
    }
    if (notesOpen && !isWideNotesViewport()) {
      sidePaneOverlay = "";
      syncNotebookVisibility();
    }
    activeJump = {
      seq,
      sourceId,
      targetId,
      phase: "loading",
      raf: 0,
      timer: 0,
      quietTimer: 0,
      ro: null,
      vv: null,
      onVV: null,
      box: null,
      onMedia: null,
      onWinResize: null,
      scheduleRecheck: null,
    };

    const resolveAndFind = () => {
      const entries = chatEntries();
      const known = allKnownEntries();
      let nextId = resolveVisibleEntryId(targetId, known);
      if (nextId === targetId && sourceId && sourceId !== targetId) {
        const fromSrc = resolveVisibleEntryId(sourceId, known);
        if (fromSrc && fromSrc !== sourceId) nextId = fromSrc;
      }
      if (nextId && nextId !== targetId) {
        targetId = nextId;
        if (activeJump?.seq === seq) activeJump.targetId = targetId;
      }
      const curSel = entrySelector(targetId);
      return { el: document.querySelector(curSel), entries, sel: curSel };
    };

    let found = resolveAndFind();
    let m = found.el;
    let sel = found.sel;
    let switchedWindow = false;
    if (!m && anchorWin && (sup.entries || []).some((x) => x?.id === targetId)) {
      exitAnchorWindowToTail();
      renderSuper({ noEnterAnim: true });
      switchedWindow = true;
      found = resolveAndFind();
      m = found.el;
      sel = found.sel;
    }
    let guards = 0;
    while (!m && entryIdNum(targetId) > 0 && (anchorWin ? (anchorWin.hasOlder || anchorWin.hasNewer) : canLoadOlder()) && guards++ < 4) {
      if (seq !== jumpSeq) return;
      found = resolveAndFind();
      m = found.el;
      sel = found.sel;
      if (m) break;
      if (found.entries.some((x) => x?.id === targetId)) break;
      const prevTargetId = targetId;
      const ok = await loadAnchorWindow(targetId, () => seq !== jumpSeq);
      if (seq !== jumpSeq) return;
      if (ok) switchedWindow = true;
      found = resolveAndFind();
      m = found.el;
      sel = found.sel;
      if (m) break;
      if (!ok && targetId === prevTargetId) break;
    }
    if (seq !== jumpSeq) return;
    if (!m) {
      cancelActiveJump();
      toast(tx("collie.msgTooOld", "这条消息太早了，已经不在这里"));
      return;
    }
    if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
    setCollieBottomStick(false);
    collieForceBottomUntil = 0;
    const box = $("#super-thread");
    const sc = box?.parentElement;
    if (!sc) { cancelActiveJump(); return; }
    if (isKbFlipActive()) clearKbFlip();
    if (activeJump?.seq === seq) activeJump.phase = "scrolling";
    if (switchedWindow) {
      const want0 = measureJumpTargetTop(sc, m);
      const reduced = prefersReducedMotion();
      const glide0 = reduced ? 0 : Math.min(SMART_SCROLL_GLIDE_PX, 120);
      const pre0 = Math.max(0, want0 - glide0);
      markProgrammaticScroll(240);
      if (typeof sc.scrollTo === "function") sc.scrollTo({ top: pre0, behavior: "auto" });
      else sc.scrollTop = pre0;
      if (!reduced && typeof requestAnimationFrame === "function") {
        await new Promise((resolve) => requestAnimationFrame(() => resolve()));
      }
      if (seq !== jumpSeq) return;
      if (isKbFlipActive()) clearKbFlip();
      m = document.querySelector(sel) || m;
    }
    const want = measureJumpTargetTop(sc, m);
    await smartScrollCollie(sc, want, {
      isCanceled: () => seq !== jumpSeq,
      remeasureTarget: () => {
        if (isKbFlipActive()) clearKbFlip();
        const cur = document.querySelector(sel);
        return cur ? measureJumpTargetTop(sc, cur) : null;
      },
    });
    if (seq !== jumpSeq) return;
    if (isKbFlipActive()) clearKbFlip();
    const settledHit = document.querySelector(sel);
    if (settledHit) {
      const want2 = measureJumpTargetTop(sc, settledHit);
      if (Math.abs(want2 - sc.scrollTop) > 2) {
        markProgrammaticScroll(200);
        sc.scrollTop = want2;
      }
    }
    captureViewScroll("collie", null, navCur);
    updateSuperJump();
    if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ fromUserScroll: true });
    if (seq !== jumpSeq) return;
    triggerJumpFlash(targetId, sourceId, opts);
    beginJumpSettle(sc, box, targetId, sourceId, seq, opts);
  }
  async function jumpToWorkerEvent(worker, beforeId, opts) {
    if (!worker) return;
    const seq = ++jumpSeq;
    cancelOlderTrimTimer();
    cancelActiveJump();
    cancelCollieLayoutLock();
    cancelInitialAnchor();
    clearKbFlip();
    activeCollieRestore = null;
    if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
    setCollieBottomStick(false);
    collieForceBottomUntil = 0;
    pendingOpen = false;
    renderPendingBar();
    activeJump = { seq, sourceId: "", targetId: "", phase: "loading" };
    const findTarget = () => {
      const all = chatEntries();
      const stop = beforeId ? all.findIndex((x) => x.id === beforeId) : all.length;
      const end = stop >= 0 ? stop - 1 : all.length - 1;
      for (let i = end; i >= 0; i--) {
        const x = all[i];
        if (x.role !== "event" || x.ref !== worker || !x.id) continue;
        if (isHiddenSuperEntry(x)) continue;
        return x.id;
      }
      return "";
    };
    let id = findTarget();
    let guards = 0;
    while (!id && canLoadOlder() && guards++ < 40) {
      while (olderBusy) await new Promise((r) => setTimeout(r, 35));
      if (seq !== jumpSeq) return;
      id = findTarget();
      if (id) break;
      const ok = await loadOlder(false);
      if (seq !== jumpSeq) return;
      id = findTarget();
      if (!ok) break;
    }
    if (seq !== jumpSeq) return;
    if (!id) {
      cancelActiveJump();
      if (typeof openWorkerDrawer === "function") {
        openWorkerDrawer({ worker });
        return;
      }
      toast(tx("collie.recTooOld", "这条记录太早了，已经不在这里"));
      return;
    }
    await jumpToEntry(id, opts);
  }

  const USER_FOLD_MIN_LINES = 14;
  const USER_FOLD_MIN_CHARS = 900;
  const USER_FOLD_COLS = 72;
  const USER_FOLD_EXPANDED_MAX = 200;
  const expandedUserFoldKeys = new Set();
  function estimateUserMsgLines(raw) {
    const s = String(raw || "").replace(/\r\n?/g, "\n");
    if (!s) return 0;
    const lines = s.split("\n");
    let total = 0;
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      if (!line.length) { total += 1; continue; }
      let cols = 0;
      for (let j = 0; j < line.length; j++) cols += line.charCodeAt(j) > 0x7f ? 1.9 : 1;
      total += Math.max(1, Math.ceil(cols / USER_FOLD_COLS));
      if (total >= USER_FOLD_MIN_LINES) return total;
    }
    return total;
  }
  function shouldFoldUserMessage(raw) {
    const s = String(raw || "");
    if (!s) return false;
    return s.length >= USER_FOLD_MIN_CHARS || estimateUserMsgLines(s) >= USER_FOLD_MIN_LINES;
  }
  function renderUserMsgBubbleHtml(parts, idTitleAttrs, foldKey) {
    if (!shouldFoldUserMessage(parts?.bodyRaw)) {
      return `<div class="msg user" ${idTitleAttrs}>${parts.textHtml}</div>`;
    }
    const fk = String(foldKey || "");
    const expanded = !!(fk && expandedUserFoldKeys.has(fk));
    const bodyId = "uf-" + richVisualHash(fk || parts.bodyRaw);
    return `<div class="msg user is-user-fold${expanded ? " is-expanded" : ""}" ${idTitleAttrs} data-fold-key="${esc(fk)}"><div class="uf-body" id="${esc(bodyId)}">${parts.textHtml}</div><button type="button" class="uf-toggle" data-user-fold aria-expanded="${expanded ? "true" : "false"}" aria-controls="${esc(bodyId)}"><span class="uf-more">${esc(tx("collie.userMsgExpand", "展开全文"))}</span><span class="uf-less">${esc(tx("collie.userMsgCollapse", "收起"))}</span><svg viewBox="0 0 16 16" aria-hidden="true"><path d="M4.25 6.25L8 10l3.75-3.75"/></svg></button></div>`;
  }
  function setUserMsgFoldExpanded(msg, expanded, opts = {}) {
    if (!msg || !msg.classList?.contains("is-user-fold")) return false;
    const want = !!expanded;
    const was = msg.classList.contains("is-expanded");
    const btn = msg.querySelector?.("[data-user-fold]") || null;
    if (want === was) {
      btn?.setAttribute?.("aria-expanded", want ? "true" : "false");
      return false;
    }
    const sc = msg.closest?.(".viewer.chatbg") || (view === "collie" ? viewScroller("collie") : null);
    const canAnchor = !opts.skipScrollAnchor && sc && sc.clientHeight > 0
      && typeof sc.getBoundingClientRect === "function"
      && typeof msg.getBoundingClientRect === "function";
    const sr = canAnchor ? sc.getBoundingClientRect() : null;
    const msgTop0 = canAnchor ? msg.getBoundingClientRect().top : 0;
    const btnTop0 = canAnchor && typeof btn?.getBoundingClientRect === "function" ? btn.getBoundingClientRect().top : null;
    const topVisible = canAnchor && sr && msgTop0 >= sr.top + 8;

    msg.classList.toggle("is-expanded", want);
    btn?.setAttribute?.("aria-expanded", want ? "true" : "false");
    const fk = msg.dataset?.foldKey || msg.dataset?.id || "";
    if (fk) {
      if (want) {
        if (expandedUserFoldKeys.size >= USER_FOLD_EXPANDED_MAX) {
          const oldest = expandedUserFoldKeys.values().next().value;
          if (oldest !== undefined) expandedUserFoldKeys.delete(oldest);
        }
        expandedUserFoldKeys.add(fk);
      } else {
        expandedUserFoldKeys.delete(fk);
      }
    }
    clearTimeout(msg._ufAnimTimer);
    msg._ufAnimTimer = 0;
    msg.classList.remove("is-just-expanded", "is-just-collapsed");
    if (!opts.noAnim && !prefersReducedMotion()) {
      const cls = want ? "is-just-expanded" : "is-just-collapsed";
      msg.classList.add(cls);
      msg._ufAnimTimer = setTimeout(() => {
        msg._ufAnimTimer = 0;
        msg.classList.remove(cls);
      }, want ? 190 : 150);
    }
    if (canAnchor && sr && sr.height > 0) {
      const msgAfter = msg.getBoundingClientRect();
      let dy = 0;
      if (want || topVisible) {
        dy = msgAfter.top - msgTop0;
      } else {
        const btnAfter = typeof btn?.getBoundingClientRect === "function" ? btn.getBoundingClientRect() : null;
        const btnOff = btnAfter ? (btnAfter.top - msgAfter.top) : 0;
        const desiredTop = typeof btnTop0 === "number" ? (btnTop0 - btnOff) : (sr.top + 16);
        const maxTop = Math.max(sr.top + 16, sr.bottom - (msgAfter.height || 0) - 12);
        const targetTop = Math.max(sr.top + 16, Math.min(maxTop, desiredTop));
        dy = msgAfter.top - targetTop;
      }
      if (Math.abs(dy) > 0.5) {
        markProgrammaticScroll(120);
        sc.scrollTop += dy;
      }
      const nearBot = isCollieNearBottom(sc);
      noteCollieProgScrollPos(sc, nearBot);
      updateSuperJump();
      captureViewScroll("collie", null, navCur);
      syncCollieResizeBaseline();
    }
    return true;
  }
  if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
    document.addEventListener("click", (ev) => {
      const btn = ev.target?.closest?.("[data-user-fold]");
      if (!btn) return;
      const msg = btn.closest?.(".msg.user.is-user-fold");
      if (!msg) return;
      ev.preventDefault();
      setUserMsgFoldExpanded(msg, !msg.classList.contains("is-expanded"));
    });
    document.addEventListener("focusin", (ev) => {
      const body = ev.target?.closest?.(".msg.user.is-user-fold:not(.is-expanded) .uf-body");
      if (!body) return;
      const msg = body.closest?.(".msg.user.is-user-fold");
      if (msg) setUserMsgFoldExpanded(msg, true);
    });
  }


