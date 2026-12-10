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
  var pendingChatDelete = null;
  var committingChatDeleteIds = new Set();
  function isPendingChatDelete(id) {
    if (!id) return false;
    if (pendingChatDelete?.idSet?.has(id)) return true;
    if (committingChatDeleteIds && committingChatDeleteIds.has(id)) return true;
    return false;
  }
  function pendingChatDeleteSig() {
    const a = pendingChatDelete?.ids?.length ? pendingChatDelete.ids.join(",") : "";
    const b = committingChatDeleteIds?.size ? [...committingChatDeleteIds].sort().join(",") : "";
    if (!a && !b) return "";
    return `${a}|${b}`;
  }
  const isHiddenSuperEntry = (e) => {
    if (!e) return true;
    if (e.id && isPendingChatDelete(e.id)) return true;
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
  let drawerReplyExcerpt = "";
  const SEL_QUOTE_MAX_RUNES = 300;
  function cleanSelectionQuoteText(raw) {
    const s = String(raw ?? "")
      .replace(/[\r\n\t]+/g, " ")
      .replace(/[\u0000-\u001F\u007F]+/g, "")
      .replace(/\s+/g, " ")
      .trim();
    if (!s) return "";
    const chars = Array.from(s);
    if (chars.length <= SEL_QUOTE_MAX_RUNES) return s;
    return chars.slice(0, SEL_QUOTE_MAX_RUNES - 1).join("").trimEnd() + "…";
  }
  function formatExcerptQuotes(text) {
    const s = String(text || "").trim();
    return s ? `“${s}”` : "";
  }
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
  const ICON_SHARE = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 12v7a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-7"/><path d="M16 6l-4-4-4 4"/><path d="M12 2v13"/></svg>`;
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
  function collieSenderKey(e) {
    if (e && e.tone === "peer-note") {
      const m = /^peer:([^:]+):/.exec(String(e.ref || ""));
      if (m) return "peer:" + m[1];
    }
    return "collie";
  }
  function collieGroupBoundary(prev, cur) {
    if (!cur || cur.role !== "collie") return { join: false, reason: "not-collie" };
    if (!prev || prev.role !== "collie") return { join: false, reason: "not-consecutive" };
    if ((prev.senderKey || "collie") !== (cur.senderKey || "collie")) {
      return { join: false, reason: "sender-change" };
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
  var _allKnownWorkersCache = null;
  function allKnownWorkers() {
    const ws = Array.isArray(sup?.workers) ? sup.workers : [];
    const idx = Array.isArray(sup?.ended_worker_index) ? sup.ended_worker_index : [];
    if (!idx.length) return ws;
    if (_allKnownWorkersCache && _allKnownWorkersCache.wRef === ws && _allKnownWorkersCache.wLen === ws.length
      && _allKnownWorkersCache.iRef === idx && _allKnownWorkersCache.iLen === idx.length) {
      return _allKnownWorkersCache.list;
    }
    const list = ws.concat(idx.map((e) => (e && typeof e === "object"
      ? { ...e, ended: true, task_clipped: true, _indexOnly: true }
      : null)).filter(Boolean));
    _allKnownWorkersCache = { wRef: ws, wLen: ws.length, iRef: idx, iLen: idx.length, list };
    return list;
  }
  let _workerLookupCache = { ref: null, len: -1, byPane: new Map(), byName: new Map() };
  function getWorkerLookup() {
    const workers = allKnownWorkers();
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
        if (!prevN
          || (prevN.ended && !w.ended)
          || (!!prevN.ended === !!w.ended && !!prevN._indexOnly && !w._indexOnly)
          || (!!prevN.ended === !!w.ended && !!prevN._indexOnly === !!w._indexOnly && (+new Date(w.created_at) || 0) >= (+new Date(prevN.created_at) || 0))) {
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
  var GROUNDING_VERIFY_CONFIRM_MS = 3000;
  var groundingVerifyState = new Map();
  var groundingVerifyConfirmId = "";
  var groundingVerifyConfirmTimer = null;
  var groundingVerifyConfirmFallbackEl = null;
  function resolveEntryGrounding(e) {
    if (!e || e.role !== "collie" || !e.grounding || typeof e.grounding !== "object") return null;
    if (e.tone === "quota-switch" || e.tone === "peer-note" || isPeerEventRef(e.ref)) return null;
    const mode = String(e.grounding.mode || "").trim();
    // Keep normal live-checked and worker-reported replies completely silent.
    if (mode !== "memory" && mode !== "no_check") return null;
    const isMemory = mode === "memory";
    return {
      mode,
      text: isMemory ? tx("grounding.memory", "仅凭记忆") : tx("grounding.noCheck", "未查实况"),
      title: isMemory
        ? tx("grounding.memoryTitle", "本条仅凭记忆回复，点击让 Collie 现场核查")
        : tx("grounding.noCheckTitle", "本条未查实时数据，点击让 Collie 现场核查"),
      aria: isMemory
        ? tx("grounding.memoryAria", "仅凭记忆，点击让 Collie 现场核查")
        : tx("grounding.noCheckAria", "未查实况，点击让 Collie 现场核查"),
    };
  }
  function entryGroundingVerifyState(e) {
    const id = e?.id ? String(e.id) : "";
    return id ? (groundingVerifyState.get(id) || "") : "";
  }
  function entryGroundingSig(e) {
    const g = resolveEntryGrounding(e);
    if (!g) return "";
    return `${curLang()}|${g.mode}|${entryGroundingVerifyState(e)}`;
  }
  function groundingIconSvg(mode, vState = "") {
    if (vState === "sent") {
      return `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3.4 8.4l2.9 3 6.3-6.5"/></svg>`;
    }
    if (vState === "confirming") {
      return `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="8" cy="8" r="5.5"/><path d="M6.5 6.4a1.6 1.6 0 0 1 3 .6c0 1-1.5 1.3-1.5 2.3"/><circle cx="8" cy="11.2" r=".6" fill="currentColor" stroke="none"/></svg>`;
    }
    if (mode === "memory") {
      return `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4.8 3.2h6.4a.8.8 0 0 1 .8.8v8.8L8 10.3l-4 2.5V4a.8.8 0 0 1 .8-.8z"/></svg>`;
    }
    return `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="8" cy="8" r="5.5"/><path d="M8 5.2v3.3"/><circle cx="8" cy="10.9" r=".6" fill="currentColor" stroke="none"/></svg>`;
  }
  function groundingBtnMeta(e) {
    const g = resolveEntryGrounding(e);
    if (!g || !e.id) return null;
    const sig = entryGroundingSig(e);
    const vState = entryGroundingVerifyState(e);
    if (vState === "sending") {
      return {
        mode: g.mode,
        vState,
        sig,
        stateCls: "is-verifying",
        label: tx("grounding.verifying", "核查中…"),
        title: tx("grounding.verifyingTitle", "正在发送实时核查请求"),
        aria: "",
        disabled: true,
        busy: true,
        confirming: false,
      };
    }
    if (vState === "sent") {
      return {
        mode: g.mode,
        vState,
        sig,
        stateCls: "is-verified-req",
        label: tx("grounding.requested", "已请求核查"),
        title: tx("grounding.requestedTitle", "已向 Collie 发出实时核查请求"),
        aria: "",
        disabled: true,
        busy: false,
        confirming: false,
      };
    }
    if (vState === "confirming") {
      return {
        mode: g.mode,
        vState,
        sig,
        stateCls: "is-confirming",
        label: tx("grounding.confirm", "确认核查？"),
        title: tx("grounding.confirmTitle", "再次点击发送实时核查请求（3 秒后自动取消）"),
        aria: tx("grounding.confirmAria", "确认核查？再次点击发送实时核查请求，3 秒后自动取消"),
        disabled: false,
        busy: false,
        confirming: true,
      };
    }
    return {
      mode: g.mode,
      vState: "",
      sig,
      stateCls: "is-warn",
      label: g.text,
      title: g.title,
      aria: g.aria,
      disabled: false,
      busy: false,
      confirming: false,
    };
  }
  function renderGroundingHintBtnHtml(e, variant = "main") {
    const meta = groundingBtnMeta(e);
    if (!meta) return "";
    const prefixCls = variant === "drawer" ? "td-grounding-btn " : (variant === "meta" ? "meta-grounding-btn " : "");
    const disAttr = meta.disabled ? " disabled" : "";
    const busyAttr = meta.busy ? ` aria-busy="true"` : "";
    const confirmAttr = meta.confirming ? ` data-grounding-confirm="1"` : "";
    const ariaAttr = meta.aria ? ` aria-label="${esc(meta.aria)}"` : "";
    return `<button type="button" class="${prefixCls}grounding-btn is-${esc(meta.mode)} ${meta.stateCls}" data-grounding-verify="${esc(e.id)}" data-grounding-sig="${esc(meta.sig)}"${confirmAttr}${disAttr}${busyAttr} title="${esc(meta.title)}"${ariaAttr}><span class="gr-ico" aria-hidden="true">${groundingIconSvg(meta.mode, meta.vState)}</span><span class="gr-lbl">${esc(meta.label)}</span></button>`;
  }
  function applyGroundingHintBtnState(btn, e) {
    if (!btn) return false;
    const meta = groundingBtnMeta(e);
    if (!meta) return false;
    if (btn.classList) {
      btn.classList.remove("is-memory", "is-no_check", "is-warn", "is-confirming", "is-verifying", "is-verified-req");
      btn.classList.add(`is-${meta.mode}`, meta.stateCls);
    }
    btn.setAttribute?.("data-grounding-sig", meta.sig);
    if (btn.dataset) btn.dataset.groundingSig = meta.sig;
    if (meta.confirming) {
      btn.setAttribute?.("data-grounding-confirm", "1");
      if (btn.dataset) btn.dataset.groundingConfirm = "1";
    } else {
      btn.removeAttribute?.("data-grounding-confirm");
      if (btn.dataset) delete btn.dataset.groundingConfirm;
    }
    btn.disabled = meta.disabled;
    if (meta.disabled) btn.setAttribute?.("disabled", "");
    else btn.removeAttribute?.("disabled");
    if (meta.busy) btn.setAttribute?.("aria-busy", "true");
    else btn.removeAttribute?.("aria-busy");
    btn.title = meta.title;
    btn.setAttribute?.("title", meta.title);
    if (meta.aria) btn.setAttribute?.("aria-label", meta.aria);
    else btn.removeAttribute?.("aria-label");
    const icoEl = btn.querySelector?.(".gr-ico");
    const nextIco = groundingIconSvg(meta.mode, meta.vState);
    if (icoEl && icoEl.innerHTML !== nextIco) icoEl.innerHTML = nextIco;
    const lblEl = btn.querySelector?.(".gr-lbl");
    if (lblEl && lblEl.textContent !== meta.label) lblEl.textContent = meta.label;
    const metaWrap = btn.closest?.(".grounding-meta");
    if (metaWrap) {
      metaWrap.setAttribute?.("data-grounding-sig", meta.sig);
      if (metaWrap.dataset) metaWrap.dataset.groundingSig = meta.sig;
      const sayEl = metaWrap.closest?.(".say");
      if (sayEl && sayEl._collieGroundingMetaSig !== undefined) sayEl._collieGroundingMetaSig = meta.sig;
    }
    return true;
  }
  function syncGroundingVerifyButtons(entryId, entryHint = null, fallbackEl = null) {
    const id = typeof entryId === "string" ? entryId.trim() : "";
    if (!id) return;
    const entry = entryHint || (typeof findEntryForGrounding === "function" ? findEntryForGrounding(id) : null);
    if (!entry) return;
    let touchedFallback = false;
    if (typeof document !== "undefined" && document.querySelectorAll) {
      const sel = typeof CSS !== "undefined" && CSS.escape
        ? `[data-grounding-verify="${CSS.escape(id)}"]`
        : `[data-grounding-verify="${id.replace(/["\\]/g, "\\$&")}"]`;
      for (const btn of document.querySelectorAll(sel)) {
        if (btn === fallbackEl) touchedFallback = true;
        applyGroundingHintBtnState(btn, entry);
      }
    }
    if (fallbackEl && !touchedFallback) {
      applyGroundingHintBtnState(fallbackEl, entry);
    }
  }
  function renderGroundingMetaHtml(e) {
    const btn = renderGroundingHintBtnHtml(e, "meta");
    if (!btn) return "";
    return `<div class="grounding-meta" data-grounding-sig="${esc(entryGroundingSig(e))}">${btn}</div>`;
  }
