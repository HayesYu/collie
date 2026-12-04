  // ───────────────────────────── Active Pending Bar & Independent Pinned Popover
  // Hoisted functions + var state: zero TDZ even when invoked from earlier modules.
  var pendingOpen = false;
  var pendingBarSig = "";
  var pendingListSig = "";
  var superAsks = new Map();
  var _pqDismissAllBusy = false;
  var _pqBound = false;
  var _pinsBound = false;
  var _pinsBtnSig = "";
  var _pinsPopSig = "";
  var _activePendingCache = { ref: null, len: -1, disKey: "", pickKey: "", sayKey: "", val: [] };
  var _activePinnedCache = { ref: null, len: -1, locKey: "", val: [] };

  function pqAsksMap() { return superAsks || (superAsks = new Map()); }
  function pqKeepSnap(anchorEntryId = "") {
    const sc = view === "collie" ? viewScroller("collie") : null;
    if (!sc || activeThreadRoot || isCollieNearBottom(sc)) return null;
    cancelCollieLayoutLock();
    cancelInitialAnchor();
    activeCollieRestore = null;
    unreadAnchorApplied = true;
    const snap = (anchorEntryId ? captureEntryAnchor(sc, anchorEntryId) : null) || captureColliePos(sc);
    if (snap) snap.atBottom = false;
    return snap;
  }

  function superAskVisibleSig(a) {
    return a ? JSON.stringify({ q: a.question || "", c: a.choices || [] }) : "";
  }
  async function loadSuperAsk(pane, force) {
    if (!pane) return;
    const asks = pqAsksMap(), prev = asks.get(pane);
    if ((prev?.loading || prev?.sending) && !force) return;
    asks.set(pane, { ...prev, at: Date.now(), loading: true, sending: false });
    let a = null;
    try { const r = await api(paneURL(pane, "ask")); a = r.asking ? r.approval : null; } catch { a = prev?.a || null; }
    if (asks.get(pane)?.sending && !force) return;
    const changed = superAskVisibleSig(a) !== superAskVisibleSig(prev?.a ?? null);
    asks.set(pane, { at: Date.now(), a });
    if (changed) superAsksGen++;
    if (force || changed) {
      if (view === "collie") renderPendingBar({ skipJump: true });
      syncNavPendingBadge();
    }
  }
  function ensureSuperAsksFresh(needs = null) {
    if (cachePreAuth) return;
    const list = needs || (state.agents || []).filter(isAgentAskVisible);
    const asks = pqAsksMap(), now = Date.now();
    for (let i = 0; i < list.length; i++) {
      const a = list[i];
      if (!a?.pane_id) continue;
      const got = asks.get(a.pane_id);
      if (!got || now - got.at > 4000) loadSuperAsk(a.pane_id);
    }
  }
  setInterval(() => {
    if (view !== "collie") return;
    const needs = (state.agents || []).filter(isAgentAskVisible);
    if (!needs.length) return;
    ensureSuperAsksFresh(needs);
    renderPendingBar({ skipJump: true });
  }, 4000);

  function pendingKindOf(p, e = null) {
    if (p?.kind === "ask" || p?.kind === "opt" || p?.kind === "check") return p.kind;
    const hasOpts = (Array.isArray(p?.options) && p.options.some((o) => typeof o === "string" && o.trim()))
      || (e ? entryConfirmOptions(e).length > 0 : false);
    return hasOpts ? "opt" : "check";
  }
  function pendingKindRank(p) {
    const k = typeof p === "string" ? p : pendingKindOf(p);
    if (k === "ask") return 0;
    if (k === "opt") return p?.reversible ? 2 : 1;
    return 3;
  }
  function optimisticallyResolved(p, list = chatEntries()) {
    const id = typeof p === "string" ? p : p?.id;
    if (!id) return false;
    if (dismissedLocal.has(id) || pickedReplyOpts.has(id)) return true;
    if (!pendingSays.length) return false;
    if (optimisticallyReceded(id, list)) return true;
    return pendingSays.some((m) => userReplyResolvesEntry(m, typeof p === "object" && p ? p : id, list));
  }
  function activePending() {
    const list = sup.pending || [];
    if (!list.length) return [];
    const disKey = dismissedLocal.size ? [...dismissedLocal].join(",") : "";
    const pickKey = pickedReplyOpts.size ? [...pickedReplyOpts.keys()].join(",") : "";
    const sayKey = pendingSays.length ? `${pendingSays.length}:${pendingSays[pendingSays.length - 1]?._localId || ""}:${sup.entries?.length || 0}` : "";
    const c = _activePendingCache;
    if (c.ref === list && c.len === list.length && c.disKey === disKey && c.pickKey === pickKey && c.sayKey === sayKey) {
      return c.val;
    }
    const entries = pendingSays.length ? chatEntries() : sup.entries;
    const out = [];
    for (let i = 0; i < list.length; i++) {
      const p = list[i];
      if (!p?.id || p.kind === "later") continue;
      if (optimisticallyResolved(p, entries)) continue;
      out.push(p);
    }
    if (out.length > 1) {
      const tsById = new Map();
      for (let i = 0; i < out.length; i++) tsById.set(out[i].id, +new Date(out[i].at || 0) || 0);
      out.sort((a, b) => {
        const ra = pendingKindRank(a), rb = pendingKindRank(b);
        if (ra !== rb) return ra - rb;
        const ta = tsById.get(a.id) || 0, tb = tsById.get(b.id) || 0;
        if (tb !== ta) return tb - ta;
        const na = entryIdNum(a.id), nb = entryIdNum(b.id);
        if (nb !== na) return nb - na;
        return String(b.id || "").localeCompare(String(a.id || ""));
      });
    }
    _activePendingCache = { ref: list, len: list.length, disKey, pickKey, sayKey, val: out };
    return out;
  }

  function blockedAskPendingItems() {
    const needs = (state.agents || []).filter(isAgentAskVisible);
    if (!needs.length) return [];
    const asks = pqAsksMap(), wl = getWorkerLookup(), out = [];
    for (let i = 0; i < needs.length; i++) {
      const a = needs[i];
      const paneId = String(a.pane_id || a.id || a.name || "").trim();
      if (!paneId) continue;
      const w = (a.name ? wl.byName.get(a.name) : null) || (a.pane_id ? wl.byPane.get(a.pane_id) : null) || null;
      const got = a.pane_id ? asks.get(a.pane_id) : null;
      const askObj = got?.a || null;
      const choices = Array.isArray(askObj?.choices) ? askObj.choices : [];
      const dlg = askObj ? readDialog(askObj.question) : null;
      const cardText = askObj ? [askObj.question || "", askObj.screen || "", ...choices.map((c) => [c.text, c.label, c.desc].filter(Boolean).join(" "))].join("\n") : "";
      const isRouterLogin = a.name === ROUTER && !!cardText && !!loginAuthHintHTML(cardText);
      const who = isRouterLogin ? `${cliAuthMeta(a.kind).engine} CLI` : title(a);
      const topic = cleanTopicText(w?.topic || a.topic);
      const fallbackSub = a.name === ROUTER
        ? tx("collie.blockedRouterSub", "它停在一个对话框上，处理后才能继续")
        : [(KIND_LABEL[a.kind] || a.kind || ""), a.cwd ? tilde(a.cwd) : ""].filter(Boolean).join(" · ");
      out.push({
        id: "ask:" + paneId,
        kind: "ask",
        paneId,
        agent: a,
        worker: w,
        who,
        topic,
        summary: plainLine(dlg?.q || "") || fallbackSub || who,
        at: a.created_at || w?.created_at || "",
        asking: askObj,
        choices,
        sending: !!got?.sending,
        loading: !askObj && !!got?.loading,
      });
    }
    if (out.length > 1) {
      out.sort((a, b) => ((+new Date(b.at || 0) || 0) - (+new Date(a.at || 0) || 0)) || a.paneId.localeCompare(b.paneId));
    }
    return out;
  }
  function unifiedPendingQueue() {
    const asks = blockedAskPendingItems(), collie = activePending();
    if (!asks.length) return collie;
    return collie.length ? [...asks, ...collie] : asks;
  }
  function unifiedPendingCount() {
    return (state.agents || []).filter(isAgentAskVisible).length + activePending().length;
  }
  function unifiedActionPendingCount() {
    return unifiedPendingCount();
  }

  // ───────────────────────────── Independent Pinned Messages (Feishu-Pin style)
  function clientPinSummary(e) {
    if (!e) return "";
    let t = String(e.text || "");
    if (e.role === "user") {
      const split = splitUserAttachmentBlock(t);
      t = split.paths.length ? (split.body.trim() + " 📎").trim() : split.body;
    }
    const sum = plainLine(t.replace(/```[\s\S]*?```/g, " ").replace(/\[image:[^\]]+\]/g, " ")).slice(0, 120) || plainLine(t).slice(0, 120);
    return sum || (Array.isArray(e.files) && e.files.length ? (String(e.files[0]).split(/[\\/]/).pop() || "") : "");
  }
  function activePinned() {
    const list = sup.pinned || [];
    if (!list.length && !pinnedLocal.size) return [];
    const locKey = pinnedLocal.size ? [...pinnedLocal.entries()].map(([id, v]) => `${id}:${v.pinned ? 1 : 0}`).join(",") : "";
    const c = _activePinnedCache;
    if (c.ref === list && c.len === list.length && c.locKey === locKey) return c.val;
    const base = [];
    const have = new Set();
    for (let i = 0; i < list.length; i++) {
      const p = list[i];
      if (!p?.id || pinnedLocal.get(p.id)?.pinned === false || have.has(p.id)) continue;
      have.add(p.id);
      base.push(p);
    }
    const added = [];
    for (const [id, loc] of pinnedLocal) {
      if (loc.pinned && !have.has(id) && loc.item) {
        have.add(id);
        added.unshift(loc.item);
      }
    }
    const out = added.length ? [...added, ...base] : base;
    _activePinnedCache = { ref: list, len: list.length, locKey, val: out };
    return out;
  }
  function isPinsPopOpen(pop = $("#super-pins-pop")) {
    if (!pop) return false;
    try { if (pop.matches?.(":popover-open")) return true; } catch {}
    return !!pop.classList?.contains?.("is-fallback-open");
  }
  function closePinsPop() {
    const pop = $("#super-pins-pop"), btn = $("#super-pins-btn");
    if (pop) {
      if (typeof pop.hidePopover === "function") {
        try { if (pop.matches?.(":popover-open")) pop.hidePopover(); } catch {}
      }
      pop.classList?.remove("is-fallback-open");
    }
    if (btn) btn.setAttribute("aria-expanded", "false");
  }
  function positionPinsPopFallback(btn, pop) {
    if (!btn || !pop || typeof btn.getBoundingClientRect !== "function") return;
    if (typeof CSS !== "undefined" && typeof CSS.supports === "function" && CSS.supports("position-area", "block-end")) return;
    const br = btn.getBoundingClientRect();
    const vw = typeof innerWidth === "number" ? innerWidth : 1280;
    const vh = typeof innerHeight === "number" ? innerHeight : 800;
    const pw = Math.min(340, vw - 20);
    const left = Math.max(10, Math.min(vw - pw - 10, br.right - pw));
    const top = Math.min(vh - 120, Math.max(8, br.bottom + 8));
    pop.style.left = `${Math.round(left)}px`;
    pop.style.top = `${Math.round(top)}px`;
  }
  function renderPinsUI() {
    const btn = $("#super-pins-btn"), cnt = $("#super-pins-cnt"), pop = $("#super-pins-pop");
    if (!btn) return;
    const pins = activePinned(), n = pins.length;
    const btnSig = `${curLang()}:${n}`;
    if (btnSig !== _pinsBtnSig) {
      _pinsBtnSig = btnSig;
      btn.hidden = n === 0;
      if (cnt) cnt.textContent = n > 99 ? "99+" : (n > 0 ? String(n) : "");
      const lbl = n > 0
        ? tx("collie.pinnedCount", "已钉住（{n} 条）", { n })
        : tx("collie.pinned", "已钉住");
      btn.title = lbl;
      btn.setAttribute("aria-label", lbl);
    }
    if (n === 0) {
      if (isPinsPopOpen(pop)) closePinsPop();
      if (pop && _pinsPopSig !== "") { pop.innerHTML = ""; _pinsPopSig = ""; }
      return;
    }
    if (!pop || !isPinsPopOpen(pop)) return;
    const popSig = `${curLang()}:${pins.map((p) => `${p.id}|${p.role || ""}|${p.at || ""}|${p.summary || ""}`).join("\x1e")}`;
    if (popSig === _pinsPopSig) return;
    _pinsPopSig = popSig;
    const head = `<div class="pins-pop-head"><span class="pins-pop-title">${ICON_PIN}<span>${esc(tx("collie.pinned", "已钉住"))}</span><span class="pins-pop-n">${n}</span></span></div>`;
    const rows = pins.map((p) => {
      const who = p.role === "user" ? tx("common.you", "你") : "Collie";
      const sum = p.summary || tx("collie.pinnedMsg", "已钉住消息");
      const when = p.at ? sepTime(p.at) : "";
      return `<div class="pins-pop-row" data-pin-row="${esc(p.id)}"><button type="button" class="pins-pop-jump" data-goto-pin="${esc(p.id)}" title="${esc(sum)}"><span class="pins-pop-meta"><span class="pins-pop-who">${esc(who)}</span>${when ? `<span class="pins-pop-time">${esc(when)}</span>` : ""}</span><span class="pins-pop-sum">${esc(sum)}</span></button><button type="button" class="pins-pop-unpin" data-unpin="${esc(p.id)}" title="${esc(tx("collie.unpin", "取消钉住"))}" aria-label="${esc(tx("collie.unpin", "取消钉住"))}">${ICON_X}</button></div>`;
    }).join("");
    pop.innerHTML = `${head}<div class="pins-pop-list">${rows}</div>`;
  }
  async function togglePin(id, forceVal) {
    if (!id) return;
    const cur = activePinned().some((p) => p.id === id);
    const next = typeof forceVal === "boolean" ? forceVal : !cur;
    if (next === cur) return;
    const e = findChatEntryById(id) || chatEntries().find((x) => x?.id === id) || null;
    pinnedLocal.set(id, {
      pinned: next,
      item: next ? { id, at: e?.at || new Date().toISOString(), summary: clientPinSummary(e), role: e?.role || "collie", topic: cleanTopicText(e?.topic) } : null,
    });
    renderPinsUI();
    if (view === "collie") renderSuper();
    try {
      await api("/api/super/pin", { body: { id, pinned: next } });
    } catch (err) {
      pinnedLocal.delete(id);
      renderPinsUI();
      if (view === "collie") renderSuper();
      toast(err.message, "attn");
    }
  }
  function bindPinsPopoverEvents() {
    if (_pinsBound) return;
    _pinsBound = true;
    const btn = $("#super-pins-btn"), pop = $("#super-pins-pop");
    if (!btn || !pop) return;
    btn.addEventListener("click", (ev) => {
      if (typeof pop.showPopover !== "function") {
        ev.preventDefault();
        const nextOpen = !pop.classList.contains("is-fallback-open");
        pop.classList.toggle("is-fallback-open", nextOpen);
        btn.setAttribute("aria-expanded", nextOpen ? "true" : "false");
        if (nextOpen) { renderPinsUI(); positionPinsPopFallback(btn, pop); }
      }
    });
    pop.addEventListener("toggle", (ev) => {
      const open = ev.newState === "open";
      btn.setAttribute("aria-expanded", open ? "true" : "false");
      if (open) { renderPinsUI(); positionPinsPopFallback(btn, pop); }
    });
    pop.addEventListener("click", (ev) => {
      const unpin = ev.target.closest("[data-unpin]");
      if (unpin) { ev.preventDefault(); ev.stopPropagation(); togglePin(unpin.dataset.unpin, false); return; }
      const go = ev.target.closest("[data-goto-pin]");
      if (go) { ev.preventDefault(); closePinsPop(); jumpToEntry(go.dataset.gotoPin); }
    });
    document.addEventListener("click", (ev) => {
      if (!pop.classList.contains("is-fallback-open")) return;
      if (pop.contains(ev.target) || btn.contains(ev.target)) return;
      closePinsPop();
    });
  }

  function pendingItemMeta(p, entries = null, threadInfo = null, byId = null) {
    if (!p) return { topic: "", kind: "check", actionLabel: tx("collie.todoCue", "待处理") };
    if (pendingKindOf(p) === "ask") {
      return { topic: p.who || p.topic || "", kind: "ask", actionLabel: tx("collie.pendingAskTag", "终端审批") };
    }
    const e = p.id ? (byId ? (byId.get(p.id) || null) : ((entries || []).find((x) => x?.id === p.id) || null)) : null;
    let topic = cleanTopicText(e?.topic || p.topic);
    if (!topic && p.id && threadInfo) {
      const rootId = threadInfo.allMsgToRoot?.get(p.id) || threadInfo.msgToRoot?.get(p.id) || "";
      const th = rootId ? (threadInfo.allThreads?.get(rootId) || threadInfo.threads?.get(rootId) || null) : null;
      topic = cleanTopicText(th?.topic);
    }
    if (!topic && e) {
      const wName = typeof e.re?.worker === "string" ? e.re.worker.trim() : "";
      if (wName) {
        const w = (sup.workers || []).find((x) => x?.name === wName && cleanTopicText(x.topic));
        if (w) topic = cleanTopicText(w.topic);
      }
      if (!topic && e.re?.entry && byId) {
        let cur = byId.get(e.re.entry);
        for (let step = 0; step < 64 && cur && !topic; step++) {
          topic = cleanTopicText(cur.topic);
          cur = cur.re?.entry ? byId.get(cur.re.entry) : null;
        }
      }
    }
    const kind = pendingKindOf(p, e);
    const actionLabel = kind === "opt"
      ? tx("collie.needsDecision", "待拍板")
      : tx("collie.todoCue", "待处理");
    return { topic, kind, actionLabel };
  }

  function closePendingMoreMenu() {
    const menu = $("#pending-more-menu"), btn = $("#pending-more-btn");
    if (menu) {
      if (typeof menu.hidePopover === "function") {
        try { if (menu.matches?.(":popover-open")) menu.hidePopover(); } catch {}
      }
      menu.classList?.remove("is-fallback-open");
    }
    if (btn) btn.setAttribute("aria-expanded", "false");
  }
  function positionPendingMoreMenuFallback(btn, menu) {
    if (!btn || !menu || typeof btn.getBoundingClientRect !== "function") return;
    if (typeof CSS !== "undefined" && typeof CSS.supports === "function" && CSS.supports("position-area", "block-end")) return;
    const br = btn.getBoundingClientRect();
    const vw = typeof innerWidth === "number" ? innerWidth : 1280;
    const vh = typeof innerHeight === "number" ? innerHeight : 800;
    const mw = menu.offsetWidth || 136, mh = menu.offsetHeight || 40;
    const left = Math.max(8, Math.min(vw - mw - 8, br.right - mw));
    const top = br.top - mh - 6 < 8 ? Math.min(vh - mh - 8, br.bottom + 6) : br.top - mh - 6;
    menu.style.left = `${Math.round(left)}px`;
    menu.style.top = `${Math.round(top)}px`;
  }
  function syncPendingMorePopoverEvents() {
    const menu = $("#pending-more-menu");
    if (!menu || menu._pqToggleBound) return;
    menu._pqToggleBound = true;
    menu.addEventListener("toggle", (ev) => {
      const open = ev.newState === "open";
      const curBtn = $("#pending-more-btn");
      if (curBtn) curBtn.setAttribute("aria-expanded", open ? "true" : "false");
      if (open && curBtn) positionPendingMoreMenuFallback(curBtn, menu);
    });
  }

  function renderPendingAskActions(p) {
    const pane = esc(p.paneId), dis = p.sending ? " disabled" : "";
    const qHtml = p.summary && p.summary !== p.who ? `<div class="pq-ask-q">${esc(p.summary)}</div>` : "";
    if (p.choices.length) {
      const btns = p.choices.map((c, idx) => `<button type="button" class="pq-opt${(c.current || idx === 0) ? " is-primary" : ""}" data-pq-ask-pane="${pane}" data-pq-ask-choice="${idx}"${dis}>${esc(c.label || c.text || String(idx + 1))}</button>`).join("");
      return `<div class="pq-row-body">${qHtml}<div class="pq-opts">${btns}<button type="button" class="pq-opt is-ghost" data-pq-ask-pane="${pane}" data-pq-ask-key="esc"${dis}>${esc(tx("collie.askEscCancel", "Esc 取消"))}</button></div></div>`;
    }
    if (p.asking) {
      return `<div class="pq-row-body">${qHtml}<div class="pq-opts"><button type="button" class="pq-opt is-primary" data-pq-ask-pane="${pane}" data-pq-ask-key="enter"${dis}>${esc(tx("collie.askConfirm", "确认 ↵"))}</button><button type="button" class="pq-opt is-ghost" data-pq-ask-pane="${pane}" data-pq-ask-key="esc"${dis}>Esc</button><button type="button" class="pq-opt is-ghost" data-pq-open-worker="${pane}">${esc(tx("collie.askOpen", "打开 →"))}</button></div></div>`;
    }
    return `<div class="pq-row-body">${qHtml}<div class="pq-opts"><span class="pq-loading">${esc(tx("collie.askLoading", "读取确认项…"))}</span><button type="button" class="pq-opt is-ghost" data-pq-open-worker="${pane}">${esc(tx("collie.askOpen", "打开 →"))}</button></div></div>`;
  }

  function renderPendingBar(opts = {}) {
    renderPinsUI();
    const wrap = $("#pending-wrap"), bar = $("#pending-bar"), listEl = $("#pending-list");
    if (!wrap || !bar || !listEl) return;
    ensureSuperAsksFresh();
    const pend = unifiedPendingQueue(), total = pend.length;
    if (!total) {
      pendingOpen = false;
      closePendingMoreMenu();
      wrap.hidden = true;
      wrap.classList.remove("open");
      listEl.hidden = true;
      if (pendingListSig !== "") listEl.innerHTML = "";
      pendingBarSig = pendingListSig = "";
      if (!opts.skipJump) updateSuperJump();
      return;
    }
    const activeItem = pend[0];
    const canExpand = total >= 2 || activeItem.kind === "ask";
    if (!canExpand) pendingOpen = false;
    wrap.hidden = false;
    wrap.classList.toggle("open", pendingOpen);

    // Fast path when collapsed and bar inputs haven't changed (zero Map/threadInfo allocations).
    const fastHeadKey = `${curLang()}:${total}:${canExpand ? 1 : 0}:${activeItem.id}:${activeItem.topic || ""}:${pendingKindOf(activeItem)}:${activeItem.summary || ""}`;
    if (!pendingOpen && pendingBarSig && pendingBarSig.startsWith(fastHeadKey + "|")) {
      bar.querySelector("[data-toggle-pending]")?.setAttribute("aria-expanded", "false");
      closePendingMoreMenu();
      listEl.hidden = true;
      if (pendingListSig !== "") { listEl.innerHTML = ""; pendingListSig = ""; }
      if (!opts.skipJump) updateSuperJump();
      return;
    }

    const entries = opts.entries || chatEntries();
    const byId = new Map();
    for (let i = 0; i < entries.length; i++) {
      if (entries[i]?.id) byId.set(entries[i].id, entries[i]);
    }
    const threadInfo = opts.threadInfo || computeReplyThreads(entries);
    const activeMeta = pendingItemMeta(activeItem, entries, threadInfo, byId);
    const sum = activeItem.summary || "";
    const barSig = `${fastHeadKey}|${activeMeta.topic}:${activeMeta.kind}`;
    if (barSig !== pendingBarSig) {
      pendingBarSig = barSig;
      let mainInner = "", mainTitle = sum;
      const dotCls = `pending-dot is-${activeMeta.kind}`;
      if (activeMeta.kind === "ask") {
        mainTitle = activeItem.topic ? `${activeItem.who} · ${activeItem.topic} — ${sum}` : `${activeItem.who} · ${activeMeta.actionLabel} — ${sum}`;
        mainInner = `<span class="${dotCls}" aria-hidden="true"></span><span class="pending-topic">${esc(activeItem.who)}</span><span class="pending-sep" aria-hidden="true">·</span><span class="pending-kind is-ask">${esc(activeMeta.actionLabel)}</span>${sum && sum !== activeItem.who ? `<span class="pending-sep" aria-hidden="true">·</span><span class="pending-sum">${esc(sum)}</span>` : ""}`;
      } else if (activeMeta.topic) {
        mainTitle = sum ? `${activeMeta.topic} · ${activeMeta.actionLabel} — ${sum}` : `${activeMeta.topic} · ${activeMeta.actionLabel}`;
        mainInner = `<span class="${dotCls}" aria-hidden="true"></span><span class="pending-topic">${esc(activeMeta.topic)}</span><span class="pending-sep" aria-hidden="true">·</span><span class="pending-kind is-${activeMeta.kind}">${esc(activeMeta.actionLabel)}</span>${sum && sum !== activeMeta.topic ? `<span class="pending-sep" aria-hidden="true">·</span><span class="pending-sum">${esc(sum)}</span>` : ""}`;
      } else {
        mainInner = `<span class="${dotCls}" aria-hidden="true"></span><span class="pending-label">${esc(activeMeta.actionLabel)}</span><span class="pending-sep" aria-hidden="true">·</span><span class="pending-sum">${esc(sum)}</span>`;
      }
      const mainBtn = activeMeta.kind === "ask"
        ? `<button type="button" class="pending-main" data-toggle-pending data-pq-ask-pane="${esc(activeItem.paneId)}" title="${esc(mainTitle)}">${mainInner}</button>`
        : `<button type="button" class="pending-main" data-goto-pending="${esc(activeItem.id)}" title="${esc(mainTitle)}">${mainInner}</button>`;
      if (!canExpand) {
        const doneBtn = `<button type="button" class="pending-done" data-dismiss="${esc(activeItem.id)}" title="${esc(tx("collie.markHandled", "标为已处理"))}" aria-label="${esc(tx("collie.markHandled", "标为已处理"))}">${ICON_CHECK_BOX}</button>`;
        bar.innerHTML = `${mainBtn}${doneBtn}`;
      } else {
        const moreTitle = tx("collie.viewAllPending", "查看全部 {p} 条待处理消息", { p: total });
        const moreAria = tx("collie.expandAllPending", "展开全部 {p} 条待处理消息", { p: total });
        bar.innerHTML = `${mainBtn}<button type="button" class="pending-more" data-toggle-pending aria-expanded="${pendingOpen}" aria-controls="pending-list" title="${esc(moreTitle)}" aria-label="${esc(moreAria)}"><span class="pending-count">${total}</span><svg class="pending-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M7 14l5-5 5 5"/></svg></button>`;
      }
    } else {
      bar.querySelector("[data-toggle-pending]")?.setAttribute("aria-expanded", String(pendingOpen));
    }

    if (canExpand && pendingOpen) {
      const pendMetaList = pend.map((p) => pendingItemMeta(p, entries, threadInfo, byId));
      const dismissableCount = pend.filter((p) => pendingKindOf(p) !== "ask").length;
      const listSig = JSON.stringify([
        curLang(), dismissableCount,
        pend.map((p, i) => [
          p.id, p.summary, p.at, pendMetaList[i].topic, pendMetaList[i].kind,
          p.sending ? 1 : 0, p.loading ? 1 : 0,
          p.kind === "ask" ? (p.choices || []).map((c) => `${c.label || ""}:${c.current ? 1 : 0}`) : 0,
        ]),
      ]);
      if (listSig !== pendingListSig) {
        pendingListSig = listSig;
        const moreMenuHtml = dismissableCount >= 1
          ? `<button type="button" class="pending-overflow-btn" id="pending-more-btn" popovertarget="pending-more-menu" aria-controls="pending-more-menu" aria-expanded="false" aria-label="${esc(tx("collie.pendingMoreActions", "更多操作"))}" title="${esc(tx("collie.pendingMoreActions", "更多操作"))}"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1.5"/><circle cx="12" cy="12" r="1.5"/><circle cx="19" cy="12" r="1.5"/></svg></button><div class="pending-more-menu" id="pending-more-menu" popover="auto"><button type="button" class="pending-menu-item" data-dismiss-all title="${esc(tx("collie.dismissAllTitle", "全部标为不处理（{n} 条）", { n: dismissableCount }))}" aria-label="${esc(tx("collie.dismissAllAria", "全部不处理（{n} 条）", { n: dismissableCount }))}">${esc(tx("collie.dismissAll", "全部不处理"))}</button></div>`
          : "";
        const headHtml = `<div class="pending-list-head"><span class="pending-list-title">${esc(tx("collie.pendingQueueTitle", "待拍板"))}<span class="pending-sep" aria-hidden="true">·</span><span class="pending-list-n">${total}</span></span><div class="pending-list-acts">${moreMenuHtml}</div></div>`;
        const rows = pend.map((p, i) => {
          const meta = pendMetaList[i];
          const dotCls = `pending-dot is-${meta.kind}`;
          const rowTitle = meta.kind === "ask"
            ? tx("collie.openContext", "查看上下文")
            : (meta.topic ? (p.summary ? `${meta.topic} · ${meta.actionLabel} — ${p.summary}` : `${meta.topic} · ${meta.actionLabel}`) : p.summary);
          let bodyHtml = "";
          if (meta.kind === "ask") {
            const subTopic = p.topic ? `<span class="pending-sep" aria-hidden="true">·</span><span class="pending-sum">${esc(p.topic)}</span>` : "";
            bodyHtml = `<span class="pending-topic-group"><span class="pending-topic">${esc(p.who)}</span><span class="pending-sep" aria-hidden="true">·</span><span class="pending-kind is-ask">${esc(meta.actionLabel)}</span>${subTopic}</span>`;
          } else if (meta.topic) {
            bodyHtml = `<span class="pending-topic-group"><span class="pending-topic">${esc(meta.topic)}</span><span class="pending-sep" aria-hidden="true">·</span><span class="pending-kind is-${meta.kind}">${esc(meta.actionLabel)}</span>${p.summary && p.summary !== meta.topic ? `<span class="pending-sep" aria-hidden="true">·</span><span class="pending-sum">${esc(p.summary)}</span>` : ""}</span>`;
          } else {
            bodyHtml = `<span class="pending-kind is-${meta.kind}">${esc(meta.actionLabel)}</span><span class="pending-sep" aria-hidden="true">·</span><span class="pending-sum">${esc(p.summary)}</span>`;
          }
          const jumpAttr = meta.kind === "ask" ? `data-pq-open-worker="${esc(p.paneId)}"` : `data-goto-pending="${esc(p.id)}"`;
          const doneBtnHtml = meta.kind === "ask" ? "" : `<button type="button" class="pending-done" data-dismiss="${esc(p.id)}" title="${esc(tx("collie.markHandled", "标为已处理"))}" aria-label="${esc(tx("collie.markHandled", "标为已处理"))}">${ICON_CHECK_BOX}</button>`;
          const askBodyHtml = meta.kind === "ask" ? renderPendingAskActions(p) : "";
          return `<div class="pending-item is-${meta.kind}${askBodyHtml ? " has-actions" : ""}" data-pq-id="${esc(p.id)}"><div class="pq-row-head"><button type="button" class="pending-jump" ${jumpAttr} title="${esc(rowTitle)}"><span class="${dotCls}" aria-hidden="true"></span>${bodyHtml}<span class="pending-time">${esc(sepTime(p.at))}</span><span class="pq-chev-go" aria-hidden="true">›</span></button>${doneBtnHtml}</div>${askBodyHtml}</div>`;
        });
        listEl.innerHTML = `${headHtml}<div class="pending-list-rows">${rows.join("")}</div>`;
        syncPendingMorePopoverEvents();
      }
      listEl.hidden = false;
    } else {
      closePendingMoreMenu();
      listEl.hidden = true;
      if (pendingListSig !== "") { listEl.innerHTML = ""; pendingListSig = ""; }
    }
    if (!opts.skipJump) updateSuperJump();
  }

  async function dismissPending(id, opts = null) {
    if (!id || dismissedLocal.has(id)) return;
    const keepSnap = pqKeepSnap(id);
    dismissedLocal.add(id);
    markTopicReadByEntryId(id, chatEntries(), { wholeTopic: true, skipRender: true });
    if (replyTo?.entry === id) setReply(null);
    renderSide();
    if (view === "collie") renderSuper(keepSnap ? { restore: keepSnap } : undefined);
    else if (activeThreadRoot) syncThreadDrawer();
    try {
      if (opts?.keepalive) await api("/api/super/dismiss", { body: { id }, keepalive: true });
      else await api("/api/super/dismiss", { body: { id } });
    } catch (err) {
      dismissedLocal.delete(id);
      renderSide();
      if (view === "collie") renderSuper();
      else if (activeThreadRoot) syncThreadDrawer();
      if (!opts?.silent) toast(err.message, "attn");
    }
  }

  async function dismissAllPending() {
    if (_pqDismissAllBusy) return;
    const targets = activePending().map((p) => p.id).filter((id) => id && !dismissedLocal.has(id));
    if (!targets.length) return;
    _pqDismissAllBusy = true;
    closePendingMoreMenu();
    const keepSnap = pqKeepSnap();
    const added = [];
    for (const id of targets) {
      dismissedLocal.add(id);
      markTopicReadByEntryId(id, chatEntries(), { wholeTopic: true, skipRender: true });
      added.push(id);
      if (replyTo?.entry === id) setReply(null);
      if (openInlineDecisionId === id) { openInlineDecisionId = null; lastInlineFocusMeta = null; }
    }
    if (!blockedAskPendingItems().length) pendingOpen = false;
    renderSide();
    if (view === "collie") renderSuper(keepSnap ? { restore: keepSnap } : undefined);
    try {
      await api("/api/super/dismiss-all", { body: { thread: "chat:main" } });
    } catch (err) {
      for (const id of added) dismissedLocal.delete(id);
      renderSide();
      if (view === "collie") renderSuper();
      toast(err.message, "attn");
    } finally {
      _pqDismissAllBusy = false;
    }
  }

  async function answerPendingAsk(pane, choiceIdx = null, keyName = "") {
    if (!pane) return;
    const asks = pqAsksMap(), cur = asks.get(pane);
    if (cur?.sending) return;
    let kind = "keys", body = null;
    if (choiceIdx !== null && choiceIdx !== undefined && choiceIdx !== "") {
      const c = cur?.a?.choices?.[Number(choiceIdx)];
      if (!c) return;
      if (c.keys?.length) body = { keys: c.keys };
      else if (c.text) { kind = "text"; body = { text: c.text }; }
      else body = { keys: ["enter"] };
    } else if (keyName) {
      body = { keys: [keyName] };
    } else return;
    asks.set(pane, { ...(cur || { at: Date.now() }), sending: true });
    if (view === "collie") renderPendingBar({ skipJump: true });
    try {
      await api(paneURL(pane, kind), { body });
      await new Promise((r) => setTimeout(r, 350));
      await loadSuperAsk(pane, true);
    } catch (err) {
      const after = asks.get(pane); if (after) after.sending = false;
      if (view === "collie") renderPendingBar({ skipJump: true });
      toast(err.message, "attn");
    }
  }

  function openPendingAskContext(paneId) {
    if (!paneId) return;
    pendingOpen = false;
    renderPendingBar();
    const ag = (state.agents || []).find((a) => a && (a.pane_id === paneId || a.id === paneId));
    if (ag && ag.name && ag.name !== ROUTER && typeof openWorkerDrawer === "function") {
      openWorkerDrawer({ worker: ag.name, paneId: ag.pane_id || paneId });
      return;
    }
    location.hash = "#/p/" + encodeURIComponent(paneId);
  }

  function pqWrapClick(ev) {
    const disAll = ev.target.closest("[data-dismiss-all]");
    if (disAll) { ev.preventDefault(); ev.stopPropagation(); dismissAllPending(); return; }
    const moreBtn = ev.target.closest("#pending-more-btn");
    if (moreBtn) {
      const menu = $("#pending-more-menu");
      if (menu && typeof menu.showPopover !== "function") {
        ev.preventDefault(); ev.stopPropagation();
        const nextOpen = !menu.classList.contains("is-fallback-open");
        menu.classList.toggle("is-fallback-open", nextOpen);
        moreBtn.setAttribute("aria-expanded", nextOpen ? "true" : "false");
        if (nextOpen) positionPendingMoreMenuFallback(moreBtn, menu);
      }
      return;
    }
    const dis = ev.target.closest("[data-dismiss]");
    if (dis) { ev.preventDefault(); ev.stopPropagation(); dismissPending(dis.dataset.dismiss); return; }
    const askOpt = ev.target.closest("[data-pq-ask-pane][data-pq-ask-choice], [data-pq-ask-pane][data-pq-ask-key]");
    if (askOpt) { ev.preventDefault(); ev.stopPropagation(); answerPendingAsk(askOpt.dataset.pqAskPane, askOpt.dataset.pqAskChoice ?? null, askOpt.dataset.pqAskKey || ""); return; }
    if (ev.target.closest("[data-toggle-pending]")) { ev.preventDefault(); pendingOpen = !pendingOpen; renderPendingBar(); return; }
    const openW = ev.target.closest("[data-pq-open-worker]");
    if (openW) { ev.preventDefault(); openPendingAskContext(openW.dataset.pqOpenWorker); return; }
    const go = ev.target.closest("[data-goto-pending]");
    if (go) {
      ev.preventDefault();
      if (pendingOpen) { pendingOpen = false; renderPendingBar({ skipJump: true }); }
      jumpToEntry(go.dataset.gotoPending);
    }
  }
  function bindPendingQueueEvents() {
    bindPinsPopoverEvents();
    if (_pqBound) return;
    _pqBound = true;
    const wrap = $("#pending-wrap");
    if (!wrap) return;
    wrap.addEventListener("click", pqWrapClick);
    document.addEventListener("click", (ev) => {
      if (!pendingOpen) return;
      const w = $("#pending-wrap");
      const inside = (typeof ev.composedPath === "function" && ev.composedPath().includes(w)) || !!ev.target?.closest?.("#pending-wrap");
      if (!inside) { closePendingMoreMenu(); if (pendingOpen) { pendingOpen = false; renderPendingBar(); } }
    });
    document.addEventListener("keydown", (ev) => {
      if (ev.key !== "Escape") return;
      const menu = $("#pending-more-menu");
      if (menu && (menu.classList.contains("is-fallback-open") || menu.matches?.(":popover-open"))) {
        closePendingMoreMenu();
        return;
      }
      if (!pendingOpen) return;
      const returnFocus = $("#pending-list")?.contains?.(document.activeElement);
      pendingOpen = false;
      renderPendingBar();
      if (returnFocus) $("#pending-bar")?.querySelector?.("[data-toggle-pending]")?.focus?.({ preventScroll: true });
    });
  }
  bindPendingQueueEvents();
