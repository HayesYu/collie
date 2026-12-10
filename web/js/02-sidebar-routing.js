  // ───────────────────────────── sidebar
  function formatSidebarTodo(todo) {
    if (!todo || typeof todo !== "object") return null;
    const total = Number(todo.total) || 0;
    if (total <= 0) return null;
    const done = Math.max(0, Math.min(total, Number(todo.done) || 0));
    const rawStep = Number(todo.step);
    const step = Number.isFinite(rawStep) && rawStep > 0 ? Math.min(total, rawStep) : done;
    const ratio = step > 0
      ? tx("worker.todoStepRatio", "第{step}/{total}步", { step, total })
      : tx("worker.todoSteps", "{done}/{total} 步", { done, total });
    const cur = String(todo.current || "").trim() || (done >= total ? tx("worker.todoAllDone", "全部步骤已完成") : "");
    const text = cur ? `${ratio} · ${cur}` : ratio;
    const html = cur ? `<span class="sub-todo-ratio">${esc(ratio)}</span> · ${esc(cur)}` : `<span class="sub-todo-ratio">${esc(ratio)}</span>`;
    return { text, html };
  }
  function itemSpec(v, workerThreadMap = null, allEntries = null, seenMap = null, opts = null) {
    const isRealAgent = v.is_agent && v.name !== ROUTER;
    const supW = isRealAgent ? findWorkerForAgent(v) : null;
    const effKind = isRealAgent
      ? ((supW?.kind && !KIND_LABEL[supW.kind] && supW.kind !== v.kind) ? supW.kind : (v.kind || supW?.kind || ""))
      : (v.kind || "");
    const where = (state.machines || []).length > 1 ? machineName(v.machine) + " · " : "";
    const named = isRealAgent && !isWorker(v.name) && v.name && !autoName(v.name) && v.topic && v.topic !== v.name ? v.name + " · " : "";
    const engBadge = isRealAgent
      ? renderEngineModelBadge({
        kind: effKind,
        run: resolveWorkerRunTuple(v, supW, null),
        machine: v.machine ?? supW?.machine ?? "",
        omitIcon: true,
        className: "eng-meta-sm",
      })
      : { html: "", text: "", tip: "", engineName: "" };
    const locTail = `${where}${base(tilde(v.cwd))}`;
    const subParts = [engBadge.text, locTail].filter(Boolean);
    const sub = v.name === ROUTER ? tx("side.routerBlockedSub", "Collie 停在一个对话框上")
      : v.is_agent ? `${named}${subParts.join(" · ") || engBadge.engineName || ""}` : where + tilde(v.cwd);
    const label = v.is_agent ? title(v) : v.workspace_label || base(tilde(v.cwd));
    const workerLbl = isRealAgent ? agentLabelOf(v) : "";
    const hasAlias = !!(workerLbl && v.name && workerLbl !== v.name);
    const entries = isRealAgent ? (allEntries || chatEntries()) : null;
    const linked = isRealAgent ? ((workerThreadMap || computeWorkerThreadMap(null, entries)).get(v.name) || null) : null;
    const effStatus = effectiveAgentStatus(v);
    const isTerminalErr = effStatus === "error";
    const isAutoRetrying = effStatus === "retrying";
    const lastErr = isTerminalErr ? effectiveAgentLastError(v, supW) : "";
    const retryCount = isTerminalErr ? effectiveAgentRetryCount(v, supW) : 0;
    const hasStBadge = isTerminalErr;
    const stBadgeText = hasStBadge ? (STATUS_LABEL[effStatus] || effStatus) : "";
    const sum = isRealAgent ? agentTaskSummary(v, supW, linked, entries) : null;
    const sumText = sum && sum.short && !isRedundantWithLabel(sum.short, label) ? sum.short : "";
    const sumFull = sumText ? (sum.full || sumText) : "";
    const nameTip = hasAlias ? `${label} (${v.name})` : label;
    const nmTitle = sumFull ? `${nameTip} — ${sumFull}` : nameTip;
    const todoInfo = (isRealAgent && (effStatus === "working" || isAutoRetrying)) ? formatSidebarTodo(v.todo) : null;
    const tipMeta = isRealAgent ? [engBadge.tip, locTail].filter(Boolean).join(" · ") : sub;
    const isRunningLive = isRealAgent && !(opts && opts.inRecent) && (effStatus === "working" || effStatus === "blocked" || effStatus === "waiting" || effStatus === "starting" || effStatus === "retrying");
    const startedMs = isRunningLive ? liveCreatedMs(v) : 0;
    const ageText = startedMs ? formatCompactElapsed(startedMs) : "";
    const ageTip = startedMs ? tx("side.startedAtTip", "启动于 {time}", { time: fullTime(startedMs) }) : "";
    const endMs = (opts && opts.inRecent) ? (toValidTs(supW?.ended_at) || toValidTs(v.updated) || liveCreatedMs(v)) : 0;
    const timeText = endMs ? formatHHMM24(endMs) : "";
    const timeTip = endMs ? fullTime(endMs) : "";
    const timeIso = endMs ? new Date(endMs).toISOString() : "";
    const baseCardTitle = tipMeta && tipMeta !== sumFull ? `${nmTitle} · ${tipMeta}` : nmTitle;
    const baseCardWithState = lastErr ? `${baseCardTitle} · ${stBadgeText}: ${lastErr}` : todoInfo ? `${baseCardTitle} · ${todoInfo.text}` : baseCardTitle;
    const cardTitle = ageTip ? `${baseCardWithState} · ${ageTip}` : timeTip ? `${baseCardWithState} · ${timeTip}` : baseCardWithState;
    const herd = herdStateOf(v, seenMap);
    const herdCls = herd ? ` is-${herd}` : "";
    let dotCls = isAutoRetrying ? "dot working" : `dot ${effStatus || ""}`;
    let statusTitle = isTerminalErr && lastErr
      ? `${STATUS_LABEL[effStatus] || effStatus}：${lastErr}`
      : (STATUS_LABEL[isAutoRetrying ? "working" : effStatus] || effStatus);
    let subHtml = null; // when set, the .sub line renders this rich inner HTML
    let subCls = sumText ? "sub item-sum" : "sub";
    let subText = sumText || sub;
    let subTitle = sumFull || (isRealAgent && !sumText ? tipMeta : "");
    if (isTerminalErr) {
      const errCue = retryCount > 0
        ? (retryCount === 1
          ? tx("side.errExhaustedSubOne", "已重试 1 次仍失败，点开查看")
          : tx("side.errExhaustedSub", "已重试 {n} 次仍失败，点开查看", { n: retryCount }))
        : tx("side.errInterruptedSub", "已中断，点开查看");
      subCls = "sub";
      subText = errCue;
      subHtml = `<span class="sub-danger">${esc(errCue)}</span>`;
      subTitle = lastErr || errCue;
    } else if (herd === "blocked") {
      statusTitle = tx("side.herdBlockedCue", "等你确认");
      const cue = esc(tx("side.herdBlockedCue", "等你确认"));
      const rest = esc((sumText || sub).replace(/^等待确认[：:]\s*/, ""));
      subHtml = `<span class="sub-attn">${cue}</span> · ${rest}`;
      subCls = "sub item-sum";
    } else if (herd === "unread") {
      dotCls = "dot unread-done";
      statusTitle = tx("side.herdDoneUnreadTip", "刚完工未读");
      const cue = esc(tx("side.herdDoneUnreadCue", "刚完工"));
      subHtml = `<span class="sub-done-cue">${cue}</span> · ${esc(sumText || sub)}`;
      subCls = "sub item-sum";
    } else if (herd === "read-done") {
      dotCls = "dot read-done";
      statusTitle = tx("side.herdReadDoneTip", "已完成 · 已读");
    } else if (todoInfo) {
      subHtml = todoInfo.html;
      subCls = "sub item-sum is-todo";
      subTitle = todoInfo.text;
    } else if (isRealAgent && !sumText && engBadge.html) {
      const lead = named ? esc(named) : "";
      const tail = locTail ? `<span class="eng-sep" aria-hidden="true"> · </span>${esc(locTail)}` : "";
      subHtml = `${lead}${engBadge.html}${tail}`;
    }
    const line2Html = subHtml != null
      ? `<div class="${subCls}"${subTitle ? ` title="${esc(subTitle)}"` : ""}>${subHtml}</div>`
      : subTitle
        ? `<div class="${subCls}" title="${esc(subTitle)}">${esc(subText)}</div>`
        : `<div class="${subCls}">${esc(subText)}</div>`;
    const isCollieWorker = isCollieOwned(v) && v.name !== ROUTER;
    const itemCls = `item${sumText || isTerminalErr || todoInfo ? " has-sum" : ""}${ageText ? " has-age" : ""}${timeText ? " has-time" : ""}${herdCls}`;
    const href = `#/p/${encodeURIComponent(v.pane_id)}`;
    const workerAttr = isCollieWorker ? ` data-side-worker="${esc(v.name)}"` : "";
    const paneAttr = v.pane_id ? ` data-pane-id="${esc(v.pane_id)}"` : "";
    const ageHtml = ageText ? `<span class="item-age" title="${esc(ageTip)}">${esc(ageText)}</span>` : "";
    const timeHtml = !ageHtml && timeText ? `<time class="item-time" datetime="${esc(timeIso)}" title="${esc(timeTip)}">${esc(timeText)}</time>` : "";
    const nameInner = hasStBadge
      ? `<span class="nm" title="${esc(nmTitle)}">${esc(label)}</span><span class="item-st-badge is-${esc(effStatus)}">${esc(stBadgeText)}</span>${timeHtml}`
      : `<span class="nm" title="${esc(nmTitle)}">${esc(label)}</span>${ageHtml}${timeHtml}`;
    const glyphHtml = isRealAgent ? engineGlyph(effKind) : glyph(v);
    const glyphTitle = isRealAgent ? (engBadge.engineName || "") : "";
    const card = `<a class="${itemCls}" href="${href}"${workerAttr}${paneAttr} title="${esc(cardTitle)}">
      <span class="glyph"${glyphTitle ? ` title="${esc(glyphTitle)}"` : ""}>${glyphHtml}</span>
      <span class="body"><div class="name">${nameInner}</div>${line2Html}</span>
      <span class="${dotCls}" title="${esc(statusTitle)}" aria-hidden="true"></span></a>`;
    const html = `<li>${card}</li>`;
    return {
      key: "p:" + (v.pane_id || v.name || ""),
      sig: html,
      html,
      patch: {
        itemCls, href, cardTitle,
        sideWorker: isCollieWorker ? v.name : "",
        paneId: v.pane_id || "",
        isCollieWorker, hasStBadge, stBadgeText, label, nmTitle, sub, sumText, sumFull,
        ageText, ageTip, timeText, timeTip, timeIso,
        subCls, subText, subTitle,
        status: effStatus || "", statusTitle,
        dotCls, subHtml, glyphHtml, glyphTitle,
        linked: null, thTip: "", thAria: "",
        canClose: false, closeWorkerName: "", closeWsId: "", closeTip: "", closeAria: "",
      },
    };
  }
  function itemHTML(v, workerThreadMap = null, allEntries = null) {
    return itemSpec(v, workerThreadMap, allEntries).html;
  }

  // Custom alias first, then hostname; identity/routing always use m.id/m.name.
  const machineDisplay = (m) => (String(m?.alias || "").trim()) || (m?.name || "") || "";
  // Federated machines carry "hub · name" in m.name; local machines prefer alias.
  const machineName = (id) => {
    const m = (state.machines || []).find((x) => x.id === (id || ""));
    if (!m) return id || tx("common.localMachine", "本机");
    return m.hub ? (m.name || id) : (machineDisplay(m) || m.name || id);
  };
  const isCollieOwned = (v) => v.name === ROUTER || isWorker(v.name);

  function formatAutoNavSub(s) {
    const intSum = s?.integrations_summary || {};
    const peerSum = s?.peers_summary || null;
    const plugSum = s?.plugins_summary || null;
    const intErr = Math.max(0, Number(intSum.error) || 0) + Math.max(0, Number(plugSum?.error) || 0);
    const queuedCount = Math.max(0, Number(s?.queued) || 0);
    const peerPendingIn = Math.max(0, Number(peerSum?.pending_incoming) || 0);
    const peerConnected = peerSum && peerSum.enabled !== false && (Number(peerSum.active) || 0) > 0 ? 1 : 0;
    const okCount = Math.max(0, Number(intSum.connected) || 0) + peerConnected + Math.max(0, Number(plugSum?.running) || 0);
    const timersCount = typeof s?.timers_count === "number"
      ? Math.max(0, s.timers_count)
      : (s?.follow?.next ? 1 : 0);
    if (intErr > 0) {
      const text = tx("side.autoErrOnly", "{err} 接入异常", { err: intErr });
      const title = queuedCount > 0
        ? tx("side.autoErrQueuedTip", "{err} 个外部接入异常 · {n} 条消息排队中，点开检查", { err: intErr, n: queuedCount })
        : tx("side.autoErrTip", "{err} 个外部接入异常，点开检查接入状态", { err: intErr });
      return { text, err: true, title };
    }
    const peerText = peerPendingIn > 0
      ? tx("side.autoPeerReqOnly", "{n} 条狗友申请", { n: peerPendingIn })
      : "";
    const tipParts = [];
    if (okCount > 0) tipParts.push(tx("side.autoTipConnected", "已连通 {n} 项", { n: okCount }));
    if (timersCount > 0) tipParts.push(tx("side.autoTipTimers", "{n} 个定时", { n: timersCount }));
    const summaryTip = tipParts.join(" · ");
    if (queuedCount > 0) {
      const queuedSub = peerText || summaryTip;
      const title = queuedSub
        ? tx("side.autoQueuedTipSub", "自动化 · {n} 条消息排队中 · {sub}", { n: queuedCount, sub: queuedSub })
        : tx("side.autoQueuedTip", "自动化 · {n} 条消息排队中", { n: queuedCount });
      return { text: tx("side.autoQueued", "排队 {n}", { n: queuedCount }), err: false, queued: true, title };
    }
    if (peerPendingIn > 0) {
      return { text: peerText, err: false, title: tx("side.autoPeerReqTip", "收到 {n} 条狗友申请，点击去审批", { n: peerPendingIn }) };
    }
    const idleDetail = summaryTip || tx("side.autoTipIdle", "管理记忆、定时与接入");
    return { text: "", err: false, title: tx("side.autoTip", "自动化 · {text}", { text: idleDetail }) };
  }

  const RECENT_PLAN_A_N = 3;
  const HERD_SEEN_STORE_KEY = "planAHerdSeen";
  const HERD_SEEN_LS_KEY = "collie." + HERD_SEEN_STORE_KEY;
  let _herdSeenRaw = null;
  let _herdSeenCache = null;
  function readHerdSeenCache() {
    let raw = null;
    try { raw = localStorage.getItem(HERD_SEEN_LS_KEY); } catch { raw = null; }
    if (raw == null) raw = null;
    if (_herdSeenCache && raw === _herdSeenRaw) return _herdSeenCache;
    let parsed = null;
    if (raw !== null) {
      try { parsed = JSON.parse(raw); } catch { parsed = null; }
    }
    _herdSeenRaw = raw;
    _herdSeenCache = parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : {};
    return _herdSeenCache;
  }
  function herdSeenMap() {
    return { ...readHerdSeenCache() };
  }
  function herdPaneKey(v) {
    return "p:" + (v?.pane_id || v?.name || "");
  }
  function herdSigOf(v) {
    return `${effectiveAgentStatus(v) || ""}@${liveCreatedMs(v)}`;
  }
  // "" for shells/router; else error|blocked|running|unread|read-done.
  // Auto-retrying workers stay calm ("running") in the sidebar until retries
  // exhaust and escalate into terminal "error".
  function herdStateOf(v, seenMap = null) {
    if (!v || !v.is_agent || v.name === ROUTER) return "";
    const st = effectiveAgentStatus(v);
    if (st === "error") return "error";
    if (st === "blocked") return "blocked";
    if (st === "done") {
      const m = typeof seenMap === "function"
        ? seenMap()
        : (seenMap && typeof seenMap === "object" ? seenMap : readHerdSeenCache());
      return m[herdPaneKey(v)] === herdSigOf(v) ? "read-done" : "unread";
    }
    if (st === "idle" || st === "gone") return "read-done";
    return "running";
  }
  function markHerdSeen(paneId, sig) {
    if (!paneId) return;
    const m = readHerdSeenCache();
    const key = "p:" + paneId;
    if (m[key] === sig) return;
    const next = { ...m, [key]: sig };
    try {
      const raw = JSON.stringify(next);
      localStorage.setItem(HERD_SEEN_LS_KEY, raw);
      _herdSeenRaw = raw;
      _herdSeenCache = next;
    } catch {
      _herdSeenRaw = null;
      _herdSeenCache = null;
    }
  }
  function markHerdSeenForPane(paneId) {
    const av = (state.agents || []).find((a) => a.pane_id === paneId);
    if (av) markHerdSeen(paneId, herdSigOf(av));
  }
  function markActiveHerdSeen() {
    if (view !== "pane" || !current) return;
    markHerdSeenForPane(current);
  }

  let sideRenderedOnce = false;
  let _lastAppBadgeCount = -1;
  function syncDocTitleAndBadge(pendingCount, blockedCount) {
    const needYou = Math.max(0, (Number(pendingCount) || 0) + (Number(blockedCount) || 0));
    const baseDocTitle = window.__collieDemo ? tx("demo.title", "Collie 演示") : tx("app.title", "Collie");
    const wantDocTitle = needYou > 0 ? `(${needYou}) ${baseDocTitle}` : baseDocTitle;
    if (view !== "file" && document.title !== wantDocTitle) document.title = wantDocTitle;
    if (!window.__collieDemo && needYou !== _lastAppBadgeCount) {
      _lastAppBadgeCount = needYou;
      try {
        if (needYou > 0 && typeof navigator.setAppBadge === "function") {
          Promise.resolve(navigator.setAppBadge(needYou)).catch(() => {});
        } else if (needYou === 0 && typeof navigator.clearAppBadge === "function") {
          Promise.resolve(navigator.clearAppBadge()).catch(() => {});
        }
      } catch {}
    }
  }
  function syncNavPendingBadge(allEntries = null, blockedCount = null) {
    const pend = activePending();
    const bCount = blockedCount === null ? (state.agents || []).filter(isAgentPendingAskVisible).length : Math.max(0, Number(blockedCount) || 0);
    const totalPending = pend.length + bCount;
    syncDocTitleAndBadge(totalPending, 0);
    if (typeof syncNotebookPendingIndicators === "function") syncNotebookPendingIndicators(totalPending, bCount);
    const unreadCount = totalPending === 0 && view !== "collie" ? computeUnreadInfo(allEntries || chatEntries()).count : 0;
    const np = $("#nav-pending");
    if (!np) return;
    if (totalPending > 0) {
      np.hidden = false;
      np.classList.add("attn");
      np.classList.remove("unread");
      setText(np, totalPending > 99 ? "99+" : String(totalPending));
      const lbl = tx("side.pendingCount", "{n} 条待拍板", { n: totalPending });
      if (np.title !== lbl) { np.title = lbl; np.setAttribute("aria-label", lbl); }
    } else if (unreadCount > 0) {
      np.hidden = false;
      np.classList.remove("attn");
      np.classList.add("unread");
      setText(np, unreadCount > 99 ? "99+" : String(unreadCount));
      const lbl = tx("side.unreadCount", "{n} 条未读", { n: unreadCount });
      if (np.title !== lbl) { np.title = lbl; np.setAttribute("aria-label", lbl); }
    } else {
      np.hidden = true;
      np.classList.add("attn");
      np.classList.remove("unread");
      setText(np, "");
      if (np.title !== "") { np.title = ""; np.removeAttribute("aria-label"); }
    }
    const railCollieDot = $("#rail-collie-dot");
    if (railCollieDot) railCollieDot.hidden = !(totalPending > 0 || unreadCount > 0);
  }
  // Toggle active classes + unread badge in place without rebuilding list DOM.
  function syncSideActive(opts = {}) {
    const syncNavAct = (el, on) => {
      if (!el) return;
      el.classList.toggle("active", on);
      if (on) el.setAttribute("aria-current", "page");
      else el.removeAttribute("aria-current");
    };
    syncNavAct($("#nav-collie"), view === "collie");
    syncNavAct($("#nav-auto"), view === "auto");
    syncNavAct($("#nav-devices"), view === "devices");
    syncNavAct($("#nav-prefs"), view === "prefs");
    syncNavAct($("#rail-collie"), view === "collie");
    syncNavAct($("#rail-auto"), view === "auto");
    syncNavAct($("#rail-devices"), view === "devices");
    syncNavAct($("#rail-prefs"), view === "prefs");
    const wantHref = view === "pane" && current
      ? "#/p/" + encodeURIComponent(current)
      : view === "ext" && extCur
        ? (extCur.startsWith("h:") ? "#/h/" + encodeURIComponent(extCur.slice(2)) : "#/x/" + encodeURIComponent(extCur))
        : "";
    const wantWorker = activeWorkerKey && view !== "pane" && view !== "ext" ? activeWorkerKey : "";
    let foundTarget = !wantHref;
    const sideEl = $(".side");
    if (sideEl && typeof sideEl.querySelectorAll === "function") {
      sideEl.querySelectorAll("a.item.active").forEach((a) => {
        const matchHref = !!(wantHref && a.getAttribute("href") === wantHref);
        const matchWorker = !!(wantWorker && (a.dataset.sideWorker === wantWorker || a.dataset.paneId === wantWorker));
        if (!matchHref && !matchWorker) a.classList.remove("active");
        else if (matchHref) foundTarget = true;
      });
      if (wantHref && !foundTarget) {
        const hit = sideEl.querySelector(`a.item[href="${CSS.escape(wantHref)}"]`);
        if (hit) {
          hit.classList.add("active");
          foundTarget = true;
        }
      }
      if (wantWorker) {
        const escW = CSS.escape(wantWorker);
        sideEl.querySelectorAll(`a.item[data-side-worker="${escW}"], a.item[data-pane-id="${escW}"]`).forEach((a) => {
          a.classList.add("active");
        });
      }
      sideEl.querySelectorAll(".sr-agent").forEach((b) => {
        const match = !!(
          (wantWorker && (b.dataset.railWorker === wantWorker || b.dataset.railPane === wantWorker)) ||
          (wantHref && b.getAttribute("href") === wantHref)
        );
        b.classList.toggle("active", match);
      });
      const wantThread = view === "collie" && activeThreadRoot ? activeThreadRoot : "";
      sideEl.querySelectorAll(".item-th-btn.active").forEach((b) => {
        if (!wantThread || b.dataset.agentThread !== wantThread) {
          b.classList.remove("active");
          b.setAttribute("aria-expanded", "false");
        }
      });
      if (wantThread) {
        sideEl.querySelectorAll(`.item-th-btn[data-agent-thread="${CSS.escape(wantThread)}"]`).forEach((b) => {
          b.classList.add("active");
          b.setAttribute("aria-expanded", "true");
        });
      }
    }
    if (!opts.skipBadge) syncNavPendingBadge(opts.allEntries || null);
    syncAnimPowerState();
    return foundTarget;
  }
  function renderSide() {
    sideRenderedOnce = true;
    const allEntries = chatEntries();
    const wtMap = computeWorkerThreadMap(null, allEntries);
    // Plan A: blocked rows pin to top of #live-list inside renderSessions().

    const machines = (state.machines || [{ id: "", name: tx("common.localMachine", "本机"), local: true, online: state.ok }]);
    const multi = machines.length > 1;

    renderSessions(wtMap, allEntries);
    patchKeyedList($("#shells"), (state.shells || []).map((s) => itemSpec(s, wtMap, allEntries)), 1);
    setText($("#shell-count"), (state.shells || []).length || "");
    $("#shell-group").hidden = false;

    const hydratingLocalState = !state.ok && !state.error && !!$(".side-scroll")?.classList?.contains("is-side-hydrating");
    const online = hydratingLocalState ? 1 : machines.filter((m) => m.local ? state.ok : m.online).length;
    setConnDotState(online > 0);
    const devStatusLong = !online
      ? tx("side.herdrUnavailable", "herdr 不可用")
      : multi
        ? tx("side.machinesOnline", "{online}/{total} 台电脑在线", { online, total: machines.length })
        : (state.agents.length ? tx("side.localOnlineAgents", "本机在线 · {n} 个 agent", { n: state.agents.length }) : tx("side.localOnline", "本机在线"));
    const devLabel = !online
      ? tx("side.devOffline", "离线")
      : multi
        ? tx("side.devNOnline", "{n} 在线", { n: online })
        : tx("side.devLocalOnline", "本机在线");
    setText($("#herdr-dev-noun"), tx("side.devNoun", "设备"));
    setText($("#herdr-dev-cnt"), devLabel);
    const herdrStatusEl = $("#herdr-status");
    if (herdrStatusEl && !state.ok && state.error) herdrStatusEl.title = state.error;
    const devTip = !state.ok && state.error ? tx("side.devTip", "设备与连接 · {text}", { text: state.error }) : tx("side.devTip", "设备与连接 · {text}", { text: devStatusLong });
    for (const el of [$("#nav-devices"), $("#rail-devices")]) {
      if (el && el.title !== devTip) el.title = devTip;
    }

    const r = sup.router || {};
    const active = sup.workers.filter((w) => !w.ended);
    const running = active.filter(workerBusy).length;
    const navStText = r.turn_kind === "background" && (r.status === "working" || r.status === "waiting" || r.status === "starting")
      ? tx("collie.head.background", "后台处理中")
      : collieStatus(r.status);
    setText($("#nav-collie-sub"), navStText + (running ? tx("side.runningTasks", " · {n} 个任务在跑", { n: running }) : active.length ? tx("side.dispatchedTasks", " · 派出 {n} 个", { n: active.length }) : ""));
    const intErr = Math.max(0, Number(sup.integrations_summary?.error) || 0) + Math.max(0, Number(sup.plugins_summary?.error) || 0);
    const autoSub = formatAutoNavSub(sup);
    const autoSubEl = $("#nav-auto-sub");
    const hasAutoSub = !!autoSub.text;
    if (autoSubEl) {
      setText(autoSubEl, autoSub.text);
      autoSubEl.hidden = !hasAutoSub;
      const subTitle = hasAutoSub ? autoSub.title : "";
      if (autoSubEl.title !== subTitle) autoSubEl.title = subTitle;
      autoSubEl.classList.toggle("is-err", !!autoSub.err);
      autoSubEl.classList.toggle("is-queued", !!autoSub.queued);
      autoSubEl.classList.remove("follow");
    }
    const autoRightEl = autoSubEl?.closest?.(".nav-auto-right") || $(".nav-auto-right");
    if (autoRightEl) autoRightEl.hidden = !hasAutoSub;
    const autoTip = autoSub.title || tx("side.autoTitle", "自动化 · 接入与定时");
    for (const el of [$("#nav-auto"), $("#rail-auto")]) {
      if (el && el.title !== autoTip) el.title = autoTip;
    }
    const dotCls = "dot " + collieDot(r.status);
    if ($("#nav-collie-dot").className !== dotCls) $("#nav-collie-dot").className = dotCls;
    syncNavPendingBadge(allEntries);
    // Keep #nav-int-err hidden: error count lives once in #nav-auto-sub to avoid duplicate digits (#t23443).
    const nie = $("#nav-int-err");
    if (nie) {
      nie.hidden = true;
      setText(nie, "");
      if (nie.title) nie.title = "";
    }
    const hasAutoDot = intErr > 0 || (sup.queued || 0) > 0;
    const navAutoDot = $("#nav-auto-dot");
    if (navAutoDot) navAutoDot.hidden = !hasAutoDot;
    const railAutoDot = $("#rail-auto-dot");
    if (railAutoDot) railAutoDot.hidden = !hasAutoDot;
    const peerPending = Number(sup.peers_summary?.pending_incoming) || 0;
    const peerActive = Number(sup.peers_summary?.active) || 0;
    const peerTip = peerPending > 0 ? tx("side.palsTipReq", "狗友 · {n} 条狗友申请", { n: peerPending }) : peerActive > 0 ? tx("side.palsTipOnline", "狗友 · {n} 位在线", { n: peerActive }) : tx("side.pals", "狗友");
    for (const el of [$("#nav-peers"), $("#rail-peers")]) {
      if (el && el.title !== peerTip) el.title = peerTip;
    }
    const navPeersDot = $("#nav-peers-dot");
    if (navPeersDot) navPeersDot.hidden = !(peerPending > 0);
    const railPeersDot = $("#rail-peers-dot");
    if (railPeersDot) railPeersDot.hidden = !(peerPending > 0);
    // Keep #nav-queue hidden: queued count replaces #nav-auto-sub in place (#t17505).
    const navQueue = $("#nav-queue");
    if (navQueue) {
      navQueue.hidden = true;
      setText(navQueue, "");
    }
    const navAutoPills = nie?.closest?.(".nav-auto-pills") || navQueue?.closest?.(".nav-auto-pills") || $(".nav-auto-pills");
    if (navAutoPills) navAutoPills.hidden = true;
    syncSideActive({ skipBadge: true });
  }

  let navCur = typeof history.state?.collieIdx === "number" ? history.state.collieIdx : 0;
  let booted = false;
  // Saved reading position per history entry (collieIdx) and per logical route.
  const scrollByIdx = new Map();
  const scrollByRoute = new Map();
  const threadByIdx = new Map();
  let programmaticScrollUntil = 0;
  let programmaticScrollSeq = 0;
  let collieProgScrollExpect = null; // { top, atBottom } for delayed browser scroll events after scroller.scrollTop writes
  let collieRestoreRAF = 0;
  let superScrollRAF = 0;
  let activeCollieRestore = null;
  let collieLayoutLock = null;
  let activeJump = null;
  const INITIAL_ANCHOR_MS = 2500;
  let collieInitialAnchor = null;
  let collieStickBottom = true;
  let collieResizeWasBottom = true;
  let collieForceBottomUntil = 0;
  let collieRevealScrollSeq = 0;
  let collieRevealScrollActive = false;

  const setCollieBottomStick = (on) => {
    collieStickBottom = !!on;
    collieResizeWasBottom = !!on;
  };
  function cancelCollieRevealScroll() {
    if (!collieRevealScrollActive) return;
    collieRevealScrollActive = false;
    collieRevealScrollSeq++;
    programmaticScrollUntil = 0;
  }

  const markProgrammaticScroll = (ms = 90) => {
    programmaticScrollSeq++;
    programmaticScrollUntil = Math.max(programmaticScrollUntil, performance.now() + ms);
  };
  const noteCollieProgScrollPos = (sc, atBottom = false, knownTop = null) => {
    if (!sc) return;
    collieProgScrollExpect = {
      top: typeof knownTop === "number" ? knownTop : (typeof sc.scrollTop === "number" ? sc.scrollTop : 0),
      atBottom: !!atBottom,
    };
  };
  const isMatchingCollieProgScroll = (sc) => {
    if (!sc || !collieProgScrollExpect) return false;
    const curTop = typeof sc.scrollTop === "number" ? sc.scrollTop : 0;
    return Math.abs(curTop - collieProgScrollExpect.top) <= 4
      || (collieProgScrollExpect.atBottom && isCollieNearBottom(sc));
  };
  const consumeCollieProgrammaticScroll = (sc) => {
    if (!sc) return false;
    if (performance.now() < programmaticScrollUntil) {
      if (collieProgScrollExpect) {
        if (isMatchingCollieProgScroll(sc)) {
          collieProgScrollExpect = null;
          return true;
        }
        const curTop = typeof sc.scrollTop === "number" ? sc.scrollTop : 0;
        if (!activeJump && curTop >= 0 && (
          (collieProgScrollExpect.atBottom && !isCollieNearBottom(sc) && curTop < collieProgScrollExpect.top - AT_BOTTOM_PX)
          || (!collieProgScrollExpect.atBottom && Math.abs(curTop - collieProgScrollExpect.top) > 16)
        )) {
          // User actively scrolled away from the programmatic scroll target.
          collieProgScrollExpect = null;
          programmaticScrollUntil = 0;
          return false;
        }
      }
      return true;
    }
    if (collieProgScrollExpect && isMatchingCollieProgScroll(sc)) {
      collieProgScrollExpect = null;
      return true;
    }
    collieProgScrollExpect = null;
    return false;
  };

  // Lightweight state-machine facade over main-chat scroll stickiness, unread/initial
  // anchoring, layout locks, and anti-jitter restore snapshots. Backing lexical bindings
  // stay live-synced so existing diagnostics and tests observe identical state.
  function collieScroll() { return ScrollController; }
  const ScrollController = {
    get stickBottom() { return collieStickBottom; },
    set stickBottom(v) { collieStickBottom = !!v; },
    get resizeWasBottom() { return collieResizeWasBottom; },
    set resizeWasBottom(v) { collieResizeWasBottom = !!v; },
    get forceBottomUntil() { return collieForceBottomUntil; },
    set forceBottomUntil(v) { collieForceBottomUntil = v; },
    get initialAnchor() { return collieInitialAnchor; },
    set initialAnchor(v) { collieInitialAnchor = v; },
    get restore() { return activeCollieRestore; },
    set restore(v) { activeCollieRestore = v; },
    get layoutLock() { return collieLayoutLock; },
    get activeJump() { return activeJump; },
    get revealActive() { return collieRevealScrollActive; },
    set revealActive(v) { collieRevealScrollActive = !!v; },
    get revealSeq() { return collieRevealScrollSeq; },
    nextRevealSeq() { return ++collieRevealScrollSeq; },
    get progSeq() { return programmaticScrollSeq; },
    get progUntil() { return programmaticScrollUntil; },
    setBottomStick(on) { setCollieBottomStick(on); },
    isForceBottomActive(now = performance.now()) { return now < collieForceBottomUntil; },
    isStickyBottom(now = performance.now()) { return collieStickBottom || now < collieForceBottomUntil; },
    armBottomStick({ forceMs = 0, clearRestore = false, cancelReveal = false } = {}) {
      if (cancelReveal) cancelCollieRevealScroll();
      setCollieBottomStick(true);
      collieForceBottomUntil = forceMs > 0 ? (performance.now() + forceMs) : 0;
      if (clearRestore) activeCollieRestore = null;
    },
    releaseBottomStick({ clearRestore = false, cancelRAF = false } = {}) {
      if (cancelRAF) this.cancelSuperRAF();
      setCollieBottomStick(false);
      collieForceBottomUntil = 0;
      if (clearRestore) activeCollieRestore = null;
    },
    clearForceBottom() { collieForceBottomUntil = 0; },
    activeRestore(now = performance.now()) {
      return (activeCollieRestore && now < activeCollieRestore.until) ? activeCollieRestore : null;
    },
    setRestore(snap, minHoldMs = 0) {
      activeCollieRestore = snap && minHoldMs > 0
        ? { ...snap, until: Math.max(snap.until || 0, performance.now() + minHoldMs) }
        : snap;
    },
    clearRestore({ onlyUnread = false } = {}) {
      if (!onlyUnread || activeCollieRestore?.unreadSep) activeCollieRestore = null;
    },
    isUnreadInitialAnchor() {
      return collieInitialAnchor?.mode === "unread" || collieInitialAnchor?.mode === "unread-auto";
    },
    isBottomInitialAnchor(now = performance.now()) {
      return !!(collieInitialAnchor
        && (collieInitialAnchor.mode === "bottom" || (collieInitialAnchor.mode === "unread-auto" && collieInitialAnchor.atBottom))
        && now <= collieInitialAnchor.until);
    },
    cancelInitialAnchor() { cancelInitialAnchor(); },
    cancelUnreadAnchor({ clearAllRestore = false } = {}) {
      if (clearAllRestore) {
        cancelInitialAnchor();
        activeCollieRestore = null;
        return;
      }
      if (this.isUnreadInitialAnchor()) cancelInitialAnchor();
      if (activeCollieRestore?.unreadSep) activeCollieRestore = null;
    },
    cancelRevealScroll() { cancelCollieRevealScroll(); },
    cancelSuperRAF() {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
      superScrollRAF = 0;
    },
    scheduleSuperRAF(fn) {
      this.cancelSuperRAF();
      if (typeof requestAnimationFrame === "function") {
        superScrollRAF = requestAnimationFrame(fn);
        return true;
      }
      return false;
    },
    cancelRestoreRAF() {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(collieRestoreRAF);
      collieRestoreRAF = 0;
    },
    scheduleRestoreRAF(fn) {
      this.cancelRestoreRAF();
      if (typeof requestAnimationFrame === "function") {
        collieRestoreRAF = requestAnimationFrame(fn);
        return true;
      }
      return false;
    },
    cancelPendingRAFs() {
      this.cancelSuperRAF();
      this.cancelRestoreRAF();
    },
    markProgrammatic(ms = 90) { markProgrammaticScroll(ms); },
    noteProgPos(sc, atBottom = false, knownTop = null) { noteCollieProgScrollPos(sc, atBottom, knownTop); },
    setProgExpect(top, atBottom = false) { collieProgScrollExpect = { top, atBottom: !!atBottom }; },
    clearProgExpect() { collieProgScrollExpect = null; },
    consumeProgrammatic(sc) { return consumeCollieProgrammaticScroll(sc); },
    snapToBottom(sc, markMs = 90, knownSH = -1, knownCH = -1) {
      markProgrammaticScroll(markMs);
      const sh = knownSH >= 0 ? knownSH : sc.scrollHeight;
      sc.scrollTop = sh;
      noteCollieProgScrollPos(sc, true, knownSH >= 0 && knownCH >= 0 ? Math.max(0, sh - knownCH) : null);
    },
    cancelLayoutLock() { cancelCollieLayoutLock(); },
    captureInPlaceSnap(sc, anchorId = "") {
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
      unreadAnchorApplied = true;
      const snap = (anchorId ? captureEntryAnchor(sc, anchorId) : null) || captureColliePos(sc);
      if (snap) snap.atBottom = false;
      return snap;
    },
    prepareForJump({ flushParked = false } = {}) {
      cancelOlderTrimTimer();
      cancelActiveJump();
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      this.clearProgExpect();
      if (typeof cancelFoldRevealScroll === "function") cancelFoldRevealScroll(viewScroller("collie"));
      clearKbFlip();
      if (flushParked && typeof flushParkedSuperRows === "function") flushParkedSuperRows();
      this.releaseBottomStick({ clearRestore: true, cancelRAF: true });
    },
    resetOnRouteLeave() {
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      cancelActiveJump();
      activeCollieRestore = null;
      collieProgScrollExpect = null;
    },
    clearAutoOnUserGesture() {
      cancelCollieRevealScroll();
      collieProgScrollExpect = null;
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
    },
  };
  function routeKeyFor(v, id) {
    if (v === "collie") return "collie";
    if (v === "auto") return "auto:" + autoTab;
    if (v === "devices") return "devices";
    if (v === "prefs") return "prefs";
    if (v === "file") return "file:" + (id || "");
    if (v === "ext") return "ext:" + (id || "");
    if (v === "pane") return "pane:" + (id || "") + ":" + ($("#viewer")?.dataset.mode || curMode());
    return "";
  }
  function viewScroller(v = view) {
    if (v === "collie") return $("#super-thread")?.parentElement || null;
    if (v === "auto") return $("#auto-body");
    if (v === "devices") return $("#devices-body");
    if (v === "prefs") return $("#prefs-body");
    if (v === "file") return $("#rv-scroller");
    if (v === "ext") return $("#x-thread")?.parentElement || null;
    if (v === "pane") {
      const m = $("#viewer")?.dataset.mode || curMode();
      if (m === "screen") return $("#screen");
      if (m === "log") return $("#log");
      return scroller($("#thread"));
    }
    return null;
  }
  function extractCollieAnchorEl(box, hit) {
    if (!hit || !box || (typeof box.contains === "function" && !box.contains(hit))) return null;
    const direct = hit.closest?.(".msg[data-id], .event[data-id]");
    if (direct && (!box.contains || box.contains(direct))) return direct;
    const row = hit.closest?.(".say, .mine");
    if (row && (!box.contains || box.contains(row))) {
      return row.querySelector?.(".msg[data-id]") || null;
    }
    return null;
  }
  function neighborCollieAnchor(box, el, dir) {
    if (!box || !el) return null;
    let cur = el.closest?.(".say, .mine") || el;
    for (let steps = 0; steps < 6 && cur; steps++) {
      cur = dir < 0 ? cur.previousElementSibling : cur.nextElementSibling;
      if (!cur) return null;
      if (cur.matches?.(".msg[data-id], .event[data-id]")) return cur;
      if (cur.classList?.contains("say") || cur.classList?.contains("mine")) {
        const m = cur.querySelector?.(".msg[data-id]");
        if (m) return m;
      }
    }
    return null;
  }
  const COLLIE_ANCHOR_SKIP_CLS = [
    "msg-acts", "pin-eyebrow", "pin-ind", "src-badge", "re", "inplace-receipts",
    "reply-opts", "decision-wrap", "reply-receipt", "thumbs",
    "file-gallery-wrap", "file-gallery", "md-gallery", "att-video-wrap",
    "artifact-chips", "uf-toggle",
  ];
  function isStableCollieAnchorBlock(el) {
    if (!el || el.nodeType !== 1 || el.hidden) return false;
    const tag = el.tagName;
    if (tag === "SCRIPT" || tag === "STYLE") return false;
    const cl = el.classList;
    if (cl && typeof cl.contains === "function") {
      for (let i = 0; i < COLLIE_ANCHOR_SKIP_CLS.length; i++) {
        if (cl.contains(COLLIE_ANCHOR_SKIP_CLS[i])) return false;
      }
      if (cl.contains("rv-card") && cl.contains("is-pending")) return false;
    }
    return true;
  }
  function collieAnchorContainerOf(msgEl) {
    if (!msgEl || !msgEl.classList?.contains?.("msg")) return null;
    if (msgEl.classList.contains("is-user-fold")) {
      return msgEl.querySelector?.(":scope > .uf-body") || msgEl.querySelector?.(".uf-body") || msgEl;
    }
    return msgEl;
  }
  function pickCollieAnchorBlock(msgEl, sr, pr, efpHits) {
    const container = collieAnchorContainerOf(msgEl);
    if (!container || !container.children?.length) return null;
    const inUfBody = container !== msgEl;
    const edge = sr.top + 4;
    const validRect = (r, outer) => !!(r && r.height > 0 && r.bottom > edge && r.top < sr.bottom - 4
      && r.top >= outer.top - 4 && r.bottom <= outer.bottom + 4);
    const buildBlock = (blk, path, r) => ({
      blockEl: blk,
      blockPath: path,
      blockTag: blk.tagName || "",
      blockOffset: r.top - sr.top,
      blockScreenTop: r.top,
      inUfBody,
    });
    const kids = container.children;
    if (Array.isArray(efpHits) && efpHits.length) {
      for (let hi = 0; hi < efpHits.length; hi++) {
        let cur = efpHits[hi];
        if (!cur || cur === container || (typeof container.contains === "function" && !container.contains(cur))) continue;
        let hitLi = null;
        while (cur && cur.parentElement && cur.parentElement !== container) {
          if (!hitLi && cur.tagName === "LI") hitLi = cur;
          cur = cur.parentElement;
        }
        if (!cur || cur.parentElement !== container || !isStableCollieAnchorBlock(cur)) continue;
        if (typeof cur.getBoundingClientRect !== "function") continue;
        const cr = cur.getBoundingClientRect();
        if (!validRect(cr, pr)) continue;
        const ci = Array.prototype.indexOf.call(kids, cur);
        if (ci < 0) continue;
        if ((cur.tagName === "UL" || cur.tagName === "OL") && hitLi && hitLi.parentElement === cur
          && typeof hitLi.getBoundingClientRect === "function") {
          const lr = hitLi.getBoundingClientRect();
          if (validRect(lr, cr)) {
            const li = Array.prototype.indexOf.call(cur.children || [], hitLi);
            if (li >= 0) return buildBlock(hitLi, [ci, li], lr);
          }
        }
        return buildBlock(cur, [ci], cr);
      }
    }
    for (let ci = 0; ci < kids.length; ci++) {
      const ch = kids[ci];
      if (!isStableCollieAnchorBlock(ch) || typeof ch.getBoundingClientRect !== "function") continue;
      const cr = ch.getBoundingClientRect();
      if (!validRect(cr, pr)) continue;
      if ((ch.tagName === "UL" || ch.tagName === "OL") && cr.top < edge && ch.children?.length) {
        const lis = ch.children;
        for (let li = 0; li < lis.length; li++) {
          const item = lis[li];
          if (item.tagName !== "LI" || typeof item.getBoundingClientRect !== "function") continue;
          const lr = item.getBoundingClientRect();
          if (validRect(lr, cr)) return buildBlock(item, [ci, li], lr);
        }
      }
      return buildBlock(ch, [ci], cr);
    }
    return null;
  }
  function resolveCollieAnchorBlock(msgEl, snap) {
    if (!msgEl || !snap || typeof snap.blockOffset !== "number") return null;
    if (snap.blockEl && snap.blockEl.isConnected !== false && (!msgEl.contains || msgEl.contains(snap.blockEl))) {
      return snap.blockEl;
    }
    if (!Array.isArray(snap.blockPath) || !snap.blockPath.length) return null;
    const container = snap.inUfBody
      ? (msgEl.querySelector?.(":scope > .uf-body") || msgEl.querySelector?.(".uf-body") || msgEl)
      : msgEl;
    let cur = container;
    for (let i = 0; i < snap.blockPath.length; i++) {
      const idx = snap.blockPath[i];
      cur = cur?.children?.[idx] || null;
      if (!cur) return null;
    }
    if (snap.blockTag && cur.tagName && cur.tagName !== snap.blockTag) return null;
    return cur;
  }
  function captureCollieAnchor(sc) {
    const box = $("#super-thread");
    if (!box || !sc || sc.clientHeight <= 0) return null;
    const sr = sc.getBoundingClientRect();
    const edge = sr.top + 4;
    let pick = null;
    let pr = null;
    let pickHits = null;
    let msgRectReads = 0;
    const readMsgRect = (el) => { msgRectReads++; return el.getBoundingClientRect(); };
    const cachedNeighbors = new Map();

    // Hit-test viewport top so off-screen content-visibility:auto rows skip layout.
    const hasEfp = typeof document.elementsFromPoint === "function" || typeof document.elementFromPoint === "function";
    if (hasEfp && sr.width > 0 && sr.height > 0 && typeof box.getBoundingClientRect === "function") {
      const br = box.getBoundingClientRect();
      const left = Math.max(sr.left + 8, br.left + 8);
      const right = Math.min(sr.right - 8, br.right - 8);
      const probeX = right > left ? (left + right) * 0.5 : sr.left + sr.width * 0.5;
      const vw = typeof innerWidth === "number" ? innerWidth : 0;
      const vh = typeof innerHeight === "number" ? innerHeight : 0;
      if ((!vw || (probeX >= 0 && probeX < vw)) && sr.bottom > 0) {
        const offsets = [8, 36, 72];
        for (let oi = 0; oi < offsets.length && !pick; oi++) {
          const probeY = sr.top + offsets[oi];
          if (probeY >= sr.bottom - 2 || probeY < 0 || (vh && probeY >= vh)) continue;
          const hits = typeof document.elementsFromPoint === "function"
            ? document.elementsFromPoint(probeX, probeY)
            : [document.elementFromPoint(probeX, probeY)];
          for (let hi = 0; hi < hits.length; hi++) {
            const cand = extractCollieAnchorEl(box, hits[hi]);
            if (cand) { pick = cand; pickHits = hits; break; }
          }
        }
        if (pick) {
          pr = readMsgRect(pick);
          // If the probe stepped past a compact row sitting right at the top edge, walk back.
          for (let back = 0; back < 3 && pr.top > edge; back++) {
            const prev = neighborCollieAnchor(box, pick, -1);
            if (!prev) break;
            const prevR = readMsgRect(prev);
            if (prev.dataset?.id) cachedNeighbors.set(prev.dataset.id, prevR);
            if (prevR.bottom > edge) { pick = prev; pr = prevR; pickHits = null; }
            else break;
          }
          // If the hit element ended above the edge, advance to the first row crossing `edge`.
          for (let fwd = 0; fwd < 3 && pr.bottom <= edge; fwd++) {
            const next = neighborCollieAnchor(box, pick, 1);
            if (!next) break;
            pick = next;
            pr = readMsgRect(next);
            pickHits = null;
          }
          if (pr.bottom <= edge) {
            pick = null;
            pr = null;
          }
        }
      }
    }

    // Boundary fallback (e.g. non-browser test DOM or a tall non-message gap spanning the probe band).
    if (!pick) {
      const msgs = box.querySelectorAll(".msg[data-id], .event[data-id]");
      if (!msgs.length) return null;
      let lo = 0, hi = msgs.length - 1, pickIdx = msgs.length - 1;
      while (lo <= hi) {
        const mid = (lo + hi) >> 1;
        const mr = readMsgRect(msgs[mid]);
        if (mr.bottom > edge) {
          pickIdx = mid;
          hi = mid - 1;
        } else {
          lo = mid + 1;
        }
      }
      pick = msgs[pickIdx];
      pr = readMsgRect(pick);
    }

    let blockAnc = pick && pr ? pickCollieAnchorBlock(pick, sr, pr, pickHits) : null;
    if (pick && pr && pr.top < sr.top - 4) {
      const sliverCutoff = sr.top + Math.min(72, Math.max(36, sr.height * 0.18));
      if (!blockAnc || pr.bottom <= sliverCutoff) {
        const next = neighborCollieAnchor(box, pick, 1);
        if (next) {
          const nr = cachedNeighbors.get(next.dataset?.id) || readMsgRect(next);
          if (next.dataset?.id) cachedNeighbors.set(next.dataset.id, nr);
          if (nr.top >= sr.top - 4 && nr.top < sr.bottom - 24) {
            if (pick.dataset?.id) cachedNeighbors.set(pick.dataset.id, pr);
            pick = next;
            pr = nr;
            blockAnc = pickCollieAnchorBlock(pick, sr, pr, null);
          }
        }
      }
    }

    const anchorId = pick?.dataset.id || "";
    if (!anchorId || !pr) return null;

    const fallbacks = [];
    const fallbackIds = [anchorId];
    const seenFb = new Set([anchorId]);
    const pushFbId = (el) => {
      const id = el?.dataset?.id || "";
      if (!id || seenFb.has(id)) return "";
      seenFb.add(id);
      fallbackIds.push(id);
      return id;
    };
    const next1 = neighborCollieAnchor(box, pick, 1);
    const prev1 = neighborCollieAnchor(box, pick, -1);
    const next2 = next1 ? neighborCollieAnchor(box, next1, 1) : null;
    const prev2 = prev1 ? neighborCollieAnchor(box, prev1, -1) : null;
    for (const nb of [next1, prev1]) {
      if (!nb) continue;
      const id = pushFbId(nb);
      if (!id) continue;
      let nr = cachedNeighbors.get(id) || null;
      if (!nr && msgRectReads < 3) nr = readMsgRect(nb);
      if (nr) fallbacks.push({ id, offset: nr.top - sr.top, screenTop: nr.top });
    }
    pushFbId(next2);
    pushFbId(prev2);

    return {
      anchorId,
      anchorOffset: pr.top - sr.top,
      screenTop: pr.top,
      ...(blockAnc || null),
      ...(fallbacks.length ? { fallbacks } : null),
      fallbackIds,
    };
  }
  function applyCollieAnchor(sc, snap) {
    if (!sc || !snap) return false;
    const box = $("#super-thread");
    const applyDelta = (delta) => {
      if (Math.abs(delta) > 0.5) {
        markProgrammaticScroll(120);
        sc.scrollTop += delta;
        noteCollieProgScrollPos(sc, false);
      }
    };
    if (snap.unreadSep && box) {
      const sep = $("#unread-sep", box);
      if (sep) {
        const sr = sc.getBoundingClientRect();
        const mr = sep.getBoundingClientRect();
        applyDelta((mr.top - sr.top) - snap.anchorOffset);
        return true;
      }
    }
    if (snap.anchorId && box) {
      const eid = CSS.escape(snap.anchorId);
      const el = box.querySelector(`.msg[data-id="${eid}"], .event[data-id="${eid}"]`);
      if (el) {
        const sr = sc.getBoundingClientRect();
        const blk = resolveCollieAnchorBlock(el, snap);
        if (blk && typeof blk.getBoundingClientRect === "function") {
          const br = blk.getBoundingClientRect();
          if (br && br.height > 0) {
            const wantTop = (snap.pinScreen && typeof snap.blockScreenTop === "number")
              ? snap.blockScreenTop
              : (sr.top + snap.blockOffset);
            applyDelta(br.top - wantTop);
            return true;
          }
        }
        const mr = el.getBoundingClientRect();
        const wantTop = (snap.pinScreen && typeof snap.screenTop === "number")
          ? snap.screenTop
          : (sr.top + snap.anchorOffset);
        applyDelta(mr.top - wantTop);
        return true;
      }
    }
    if (box && Array.isArray(snap.fallbacks) && snap.fallbacks.length) {
      const sr = sc.getBoundingClientRect();
      for (let i = 0; i < snap.fallbacks.length; i++) {
        const fb = snap.fallbacks[i];
        if (!fb?.id) continue;
        const fid = CSS.escape(fb.id);
        const fbEl = box.querySelector(`.msg[data-id="${fid}"], .event[data-id="${fid}"]`);
        if (!fbEl) continue;
        const mr = fbEl.getBoundingClientRect();
        const wantTop = (snap.pinScreen && typeof fb.screenTop === "number")
          ? fb.screenTop
          : (sr.top + fb.offset);
        applyDelta(mr.top - wantTop);
        return true;
      }
    }
    const fallback = (snap.useFromBottom && typeof snap.fromBottom === "number")
      ? Math.max(0, sc.scrollHeight - snap.fromBottom)
      : snap.scrollTop;
    if (Math.abs(sc.scrollTop - fallback) > 0.5) {
      markProgrammaticScroll(120);
      sc.scrollTop = fallback;
      noteCollieProgScrollPos(sc, false);
    }
    return false;
  }
  function isCollieNearBottom(sc = viewScroller("collie")) {
    if (!sc || sc.clientHeight <= 0) return true;
    return (sc.scrollHeight - sc.scrollTop - sc.clientHeight) <= AT_BOTTOM_PX;
  }
  function captureEntryAnchor(sc, entryId, opts = null) {
    if (!sc || !entryId || sc.clientHeight <= 0) return null;
    const box = $("#super-thread");
    if (!box) return null;
    const eid = CSS.escape(entryId);
    const el = box.querySelector(`.msg[data-id="${eid}"], .event[data-id="${eid}"]`);
    if (!el) return null;
    const sr = sc.getBoundingClientRect();
    const mr = el.getBoundingClientRect();
    if (mr.bottom <= sr.top || mr.top >= sr.bottom) return null;
    return {
      atBottom: false,
      scrollTop: sc.scrollTop,
      anchorId: entryId,
      anchorOffset: mr.top - sr.top,
      ...(opts?.pinScreen ? { pinScreen: true, screenTop: mr.top } : null),
    };
  }
  function captureColliePos(sc = viewScroller("collie"), opts = null) {
    if (!sc || sc.clientHeight <= 0) return null;
    const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight;
    const atBottom = !anchorWin && dist <= AT_BOTTOM_PX;
    const anc = !atBottom ? captureCollieAnchor(sc) : null;
    return {
      atBottom,
      scrollTop: sc.scrollTop,
      fromBottom: sc.scrollHeight - sc.scrollTop,
      ...(anc || { anchorId: "", anchorOffset: 0 }),
      ...(opts?.pinScreen && typeof anc?.screenTop === "number" ? { pinScreen: true, screenTop: anc.screenTop } : null),
    };
  }
  function applyColliePos(sc, snap) {
    if (!sc || !snap || sc.clientHeight <= 0) return false;
    if (snap.atBottom) {
      const target = Math.max(0, sc.scrollHeight - sc.clientHeight);
      if (Math.abs(sc.scrollTop - target) > 0.5) {
        markProgrammaticScroll(120);
        sc.scrollTop = sc.scrollHeight;
        noteCollieProgScrollPos(sc, true);
      }
      return true;
    }
    return applyCollieAnchor(sc, snap);
  }
  let syncCollieResizeBaseline = () => {};
  let syncCollieContentAnchor = () => {};
  let compensateCollieAsyncAnchor = () => false;
  let reanchorCollieOnViewportChange = () => {};
  let _inRenderSuper = false;
  let _collieStreamAnchorDepth = 0;
  function preserveCollieChromeAnchor(mutateFn) {
    if (_inRenderSuper) return mutateFn();
    const sc = view === "collie" ? viewScroller("collie") : null;
    if (!sc || sc.clientHeight <= 0 || isLayoutGliding() || collieInitialAnchor || activeJump) {
      return mutateFn();
    }
    const snap = collieLayoutLock?.snap
      || (collieStickBottom && isCollieNearBottom(sc)
        ? { atBottom: true, scrollTop: sc.scrollTop }
        : captureColliePos(sc, { pinScreen: true }));
    const res = mutateFn();
    if (snap) {
      applyColliePos(sc, snap);
      updateSuperJump(snap.atBottom ? { dist: 0 } : undefined);
      syncCollieResizeBaseline();
    }
    return res;
  }
  function withCollieStreamScrollAnchor(targetEl, mutateFn, opts = {}) {
    if (_inRenderSuper || _collieStreamAnchorDepth > 0 || opts.skipCollie) return mutateFn();
    const box = $("#super-thread");
    const inSuper = view === "collie" && box
      && (!targetEl || targetEl === box || box.contains?.(targetEl) || !!targetEl.closest?.("#super-thread"));
    const sc = inSuper ? box.parentElement : null;
    if (!sc || sc.clientHeight <= 0 || isLayoutGliding() || collieTouchActive || collieScrolling) {
      return mutateFn();
    }
    _collieStreamAnchorDepth++;
    try {
      if (collieInitialAnchor) {
        const r = mutateFn();
        applyInitialAnchor();
        return r;
      }
      if (activeJump) {
        const r = mutateFn();
        activeJump.scheduleRecheck?.();
        return r;
      }
      if (activeCollieRestore && !activeCollieRestore.atBottom && performance.now() < activeCollieRestore.until) {
        const r = mutateFn();
        applyCollieAnchor(sc, activeCollieRestore);
        syncCollieContentAnchor(sc, activeCollieRestore);
        return r;
      }
      const af = getActiveInlineFocus();
      const nearBottom = isCollieNearBottom(sc);
      const stick = !opts.skipStick && nearBottom && (collieStickBottom || performance.now() < collieForceBottomUntil)
        && !isDesktopThreadSideBySide()
        && !(af && !af.inDrawer)
        && !(flashEntry.until > Date.now());
      const anc = !stick ? captureCollieAnchor(sc) : null;
      const r = mutateFn();
      if (stick) {
        markProgrammaticScroll(120);
        sc.scrollTop = sc.scrollHeight;
        noteCollieProgScrollPos(sc, true);
        captureViewScroll("collie", null, navCur);
        updateSuperJump({ dist: 0 });
        syncCollieContentAnchor(sc, null);
      } else if (anc) {
        applyCollieAnchor(sc, anc);
        updateSuperJump();
        syncCollieContentAnchor(sc, anc);
      }
      return r;
    } finally {
      _collieStreamAnchorDepth--;
    }
  }
  function cancelCollieLayoutLock() {
    const lock = collieLayoutLock;
    if (!lock) return;
    collieLayoutLock = null;
    if (lock.raf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(lock.raf);
    if (lock.timer) clearTimeout(lock.timer);
    if (lock.ro) try { lock.ro.disconnect(); } catch {}
    if (lock.app && lock.onEnd) lock.app.removeEventListener("transitionend", lock.onEnd);
  }
  function beginCollieLayoutLock(snap, opts = {}) {
    if (!snap || view !== "collie") return;
    cancelCollieLayoutLock();
    const sc = viewScroller("collie");
    if (!sc) return;
    const track = opts.trackTransition !== false;
    const dur = opts.duration || 460;
    const lock = { snap, raf: 0, timer: 0, ro: null, app: null, onEnd: null, until: performance.now() + dur };
    collieLayoutLock = lock;
    if (!opts.skipInitialApply) {
      applyColliePos(sc, snap);
      updateSuperJump();
    }
    const finish = () => {
      if (collieLayoutLock !== lock) return;
      cancelCollieLayoutLock();
      if (view === "collie") {
        applyColliePos(sc, snap);
        captureViewScroll("collie", null, navCur);
        updateSuperJump();
      }
    };
    if (!track) {
      if (typeof requestAnimationFrame === "function") {
        let sync = true;
        lock.raf = requestAnimationFrame(() => {
          lock.raf = 0;
          if (collieLayoutLock !== lock) return;
          if (sync) { finish(); return; }
          if (_isGlideActive()) {
            if (view === "collie") applyColliePos(sc, snap);
            return;
          }
          finish();
        });
        sync = false;
      } else {
        finish();
      }
      return;
    }
    if (typeof ResizeObserver === "function") {
      lock.ro = new ResizeObserver(() => {
        if (collieLayoutLock !== lock || view !== "collie") return;
        applyColliePos(sc, snap);
        updateSuperJump();
      });
      try { lock.ro.observe(sc); } catch {}
    }
    const appEl = $("#app");
    if (appEl) {
      lock.app = appEl;
      lock.onEnd = (ev) => {
        if (ev.target !== appEl || ev.propertyName !== "grid-template-columns") return;
        if (collieLayoutLock !== lock) return;
        applyColliePos(sc, snap);
        updateSuperJump();
        if (typeof requestAnimationFrame === "function") {
          let sync = true;
          lock.raf = requestAnimationFrame(() => { if (sync) { finish(); return; } finish(); });
          sync = false;
        } else {
          finish();
        }
      };
      appEl.addEventListener("transitionend", lock.onEnd);
    }
    lock.timer = setTimeout(finish, dur + 40);
    if (typeof requestAnimationFrame === "function") {
      let frames = 0;
      const tick = () => {
        if (collieLayoutLock !== lock || view !== "collie") return;
        applyColliePos(sc, snap);
        updateSuperJump();
        frames++;
        if (performance.now() >= lock.until || frames >= 45) {
          finish();
          return;
        }
        let sync = true;
        lock.raf = requestAnimationFrame(() => {
          if (sync) { finish(); return; }
          tick();
        });
        sync = false;
      };
      let sync = true;
      lock.raf = requestAnimationFrame(() => {
        if (sync) { finish(); return; }
        tick();
      });
      sync = false;
    }
  }
  function captureViewScroll(v = view, id = (v === "ext" ? extCur : current), idx = navCur) {
    if (!v) return null;
    if (v === "pane" && ($("#viewer")?.dataset.mode || curMode()) === "screen" && term?.buffer?.active) {
      const routeKey = routeKeyFor(v, id);
      const buf = term.buffer.active;
      const snap = {
        routeKey,
        atBottom: (buf.baseY - buf.viewportY) <= 2,
        scrollTop: buf.viewportY,
        termLine: buf.viewportY,
        anchorId: "",
        anchorOffset: 0,
      };
      if (typeof idx === "number") scrollByIdx.set(idx, snap);
      if (routeKey) scrollByRoute.set(routeKey, snap);
      return snap;
    }
    const sc = viewScroller(v);
    if (!sc || sc.clientHeight <= 0) return null;
    const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight;
    const atBottom = dist <= AT_BOTTOM_PX;
    const routeKey = routeKeyFor(v, id);
    const snap = { routeKey, atBottom, scrollTop: sc.scrollTop, anchorId: "", anchorOffset: 0 };
    if (v === "collie") {
      snap.readCursorId = readCursorId || "";
      snap.wasUnreadAnchor = !!(collieInitialAnchor?.mode === "unread" || collieInitialAnchor?.mode === "unread-auto" || activeCollieRestore?.unreadSep);
      if (!atBottom) {
        const anc = captureCollieAnchor(sc);
        if (anc) {
          snap.anchorId = anc.anchorId;
          snap.anchorOffset = anc.anchorOffset;
          if (typeof anc.blockOffset === "number") {
            snap.blockPath = anc.blockPath;
            snap.blockTag = anc.blockTag;
            snap.blockOffset = anc.blockOffset;
            snap.blockScreenTop = anc.blockScreenTop;
            snap.inUfBody = !!anc.inUfBody;
          }
          if (anc.fallbacks) snap.fallbacks = anc.fallbacks;
          if (anc.fallbackIds) snap.fallbackIds = anc.fallbackIds;
        }
      }
    }
    if (typeof idx === "number") scrollByIdx.set(idx, snap);
    if (routeKey) scrollByRoute.set(routeKey, snap);
    return snap;
  }
  function restoreSimpleScroll(el, snap) {
    if (!el || !snap) return;
    const apply = () => {
      if (el.clientHeight <= 0) return;
      markProgrammaticScroll();
      el.scrollTop = snap.atBottom ? el.scrollHeight : snap.scrollTop;
    };
    apply();
    if (typeof requestAnimationFrame === "function") requestAnimationFrame(apply);
  }
  let scrollEndTimer = 0;
  function scheduleScrollSettleCapture(delayMs) {
    clearTimeout(scrollEndTimer);
    scrollEndTimer = setTimeout(() => {
      scrollEndTimer = 0;
      if (!booted || !view || performance.now() < programmaticScrollUntil) return;
      captureViewScroll(view, view === "ext" ? extCur : current, navCur);
    }, delayMs);
  }
  function captureOnScrollSettle(ev) {
    if (!booted || !view || performance.now() < programmaticScrollUntil) return;
    const sc = viewScroller(view);
    if (!sc || ev.target !== sc || sc.clientHeight <= 0) return;
    scheduleScrollSettleCapture(120);
  }
  if ("onscrollend" in window) {
    document.addEventListener("scroll", (ev) => {
      if (!scrollEndTimer) return;
      const sc = viewScroller(view);
      if (sc && ev.target === sc) { clearTimeout(scrollEndTimer); scrollEndTimer = 0; }
    }, { capture: true, passive: true });
    document.addEventListener("scrollend", captureOnScrollSettle, { capture: true, passive: true });
  } else {
    document.addEventListener("scroll", (ev) => {
      if (!booted || !view || performance.now() < programmaticScrollUntil) return;
      const sc = viewScroller(view);
      if (!sc || ev.target !== sc) return;
      scheduleScrollSettleCapture(140);
    }, { capture: true, passive: true });
  }

  function syncHistoryIndex() {
    if (typeof history.state?.collieIdx === "number") {
      navCur = history.state.collieIdx;
    } else {
      navCur = booted ? navCur + 1 : 0;
      history.replaceState({ ...(history.state || {}), collieIdx: navCur }, "");
    }
  }
  function replaceHash(hash) {
    history.replaceState({ ...(history.state || {}), collieIdx: navCur }, "", hash);
  }
  function fallbackHash() {
    if (!narrow()) return "#/collie";
    if (view === "pane") {
      const v = find(current);
      if (v && isCollieOwned(v)) return "#/collie";
    } else if (view === "ext" && extCur?.startsWith("h:")) {
      const h = hist.find((x) => x.id === extCur.slice(2));
      if (h && (h.name === ROUTER || getWorkerLookup().byName.has(h.name))) return "#/collie";
    }
    return "#/";
  }
  function goBack(replaceAtRoot = false) {
    if (navCur > 0) {
      history.back();
      return;
    }
    const dest = fallbackHash();
    if (location.hash === dest || (!location.hash && dest === "#/")) return;
    if (replaceAtRoot) { replaceHash(dest); route(); }
    else location.hash = dest;
  }
  document.addEventListener("click", (e) => {
    if (e.target.closest(".back")) { e.preventDefault(); goBack(); return; }
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const a = e.target.closest('a[href^="#/"]');
    if (a && a.getAttribute("href") === location.hash) e.preventDefault();
  });

  let collieMounted = false;
  let collieBgHydrated = false;
  let collieBgRAF = 0;
  let lastSuperFastSig = "";
  let paneOpenSeq = 0;
  let lastRenderedPaneId = "";
  function setCollieParked(parked) {
    const col = $("#v-collie");
    if (!col) return;
    if (parked) {
      clearSuperEnterMarks($("#super-thread"));
      clearSuperFlipMarks($("#super-thread"));
      gmIn(col, "");
      if (collieMounted || (!col.hidden && superBodyKey)) {
        collieMounted = true;
        if (!col.hidden && col.classList.contains("is-parked")) return;
        col.hidden = false;
        col.classList.add("is-parked");
        col.setAttribute("aria-hidden", "true");
      } else {
        if (col.hidden && !col.classList.contains("is-parked")) return;
        col.hidden = true;
        col.classList.remove("is-parked");
        col.removeAttribute("aria-hidden");
      }
    } else {
      const wasParked = col.classList.contains("is-parked");
      collieMounted = true;
      if ("inert" in col && col.inert) col.inert = false;
      if (!col.hidden && !wasParked) return;
      col.hidden = false;
      col.classList.remove("is-parked");
      col.removeAttribute("aria-hidden");
      if (wasParked) syncHtmlCardsOnShow(col);
      if (wasParked && typeof isIOSWebKit === "function" && isIOSWebKit()) {
        // Force WebKit to refresh hit-test & compositor layer geometry when returning to #/collie.
        void col.offsetHeight;
        reconcileMobileViewportAfterReturn();
      }
    }
  }
  function computeSuperFastSig(allEntries = null) {
    const entries = allEntries || chatEntries();
    const r = sup.router || {};
    const pend = activePending();
    return [
      entriesFingerprint(entries),
      r.status || "",
      r.replied ? 1 : 0,
      r.turn_kind || "",
      r.queued_chat ? 1 : 0,
      r.activity || "",
      r.alive ? 1 : 0,
      r.context || 0,
      r.handover ? 1 : 0,
      r.dreaming ? 1 : 0,
      r.pending ? 1 : 0,
      r.kind || "",
      r.model || "",
      r.effort || "",
      sup.paused ? 1 : 0,
      routerQueued() || 0,
      msgStatesFingerprint(sup.msg_states),
      workerStateFingerprint(),
      superThreadWorkerFingerprint(),
      pend.map((p) => `${p.id}:${pendingKindOf(p)}:${p.reversible ? 1 : 0}`).join(","),
      (state.agents || []).filter(isAgentPendingAskVisible).map((a) => a.pane_id || a.id || "").join(","),
      clapLocalFingerprint(),
      downvoteLocalFingerprint(),
      pendingChatDeleteSig(),
      delegateDecisionPrefSig(),
      readCursorId || "",
      sessionUnreadMarkerId || "",
      olderShowRow ? 1 : 0,
      dismissedLocal.size ? [...dismissedLocal].join(",") : "",
      pickedReplyOpts.size ? [...pickedReplyOpts.entries()].map(([k, v]) => `${k}:${v.sending ? 1 : 0}:${v.state || "picked"}:${v.text}`).join(",") : "",
      openInlineDecisionId || "",
      superAsksGen,
      dayBounds(),
    ].join("|");
  }

  let pendingJumpEntry = null;

  var _collieLayoutRAF = 0;
  var _collieLayoutPending = { topHeight: false, unreadAnchor: null, focusInput: false };
  function cancelCollieLayoutBatch() {
    if (_collieLayoutRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(_collieLayoutRAF);
    }
    _collieLayoutRAF = 0;
    _collieLayoutPending.topHeight = false;
    _collieLayoutPending.unreadAnchor = null;
    _collieLayoutPending.focusInput = false;
  }
  function flushCollieLayoutBatch() {
    const needTopH = _collieLayoutPending.topHeight;
    const anchorJob = _collieLayoutPending.unreadAnchor;
    const needFocus = _collieLayoutPending.focusInput;
    _collieLayoutPending.topHeight = false;
    _collieLayoutPending.unreadAnchor = null;
    _collieLayoutPending.focusInput = false;

    // ── READ PHASE: gather all layout metrics before any DOM write ──
    let topH = 0;
    if (needTopH) {
      topH = Math.round($("#v-collie .collie-top")?.offsetHeight || 0);
    }
    let preRead = null;
    if (anchorJob && view === "collie" && anchorJob.scroller) {
      const sc = anchorJob.scroller;
      const box = anchorJob.box;
      const ch = sc.clientHeight;
      const sepEl = ch > 0 && sessionUnreadMarkerId ? $("#unread-sep", box) : null;
      const firstEl = ch > 0 && sessionUnreadMarkerId ? findUnreadRowEl(box, sessionUnreadMarkerId) : null;
      preRead = {
        clientHeight: ch,
        clientWidth: ch > 0 ? sc.clientWidth : 0,
        scrollHeight: ch > 0 ? sc.scrollHeight : 0,
        scrollTop: ch > 0 ? sc.scrollTop : 0,
        scRect: ch > 0 && typeof sc.getBoundingClientRect === "function" ? sc.getBoundingClientRect() : null,
        contentH: ch > 0 && box ? (box.offsetHeight || 0) : 0,
        sepEl,
        firstEl,
        sepRect: (sepEl && firstEl && typeof sepEl.getBoundingClientRect === "function") ? sepEl.getBoundingClientRect() : null,
      };
    }

    // ── WRITE PHASE: apply style & scroll updates without interleaved reads ──
    if (needTopH && topH > 0 && typeof syncCollieTopHeight === "function") {
      syncCollieTopHeight(topH);
    }
    if (anchorJob && view === "collie" && typeof applySuperUnreadAnchorScrollNow === "function") {
      applySuperUnreadAnchorScrollNow(anchorJob.scroller, anchorJob.box, anchorJob.allEntries, anchorJob.forceBottom, preRead);
    }
    if (needFocus && view === "collie" && shouldAutoFocusInput()
      && ($("#super-search")?.hidden ?? true)
      && !activeThreadRoot && !activeWorkerKey && !openInlineDecisionId
      && !document.querySelector?.("dialog[open]")
      && $("#login")?.hidden !== false) {
      const ae = document.activeElement;
      const inp = $("#super-input");
      if (inp && ae !== inp && !isEditableActiveElement(ae)) {
        inp.focus?.({ preventScroll: true });
      }
    }
  }
  function isEditableActiveElement(el) {
    if (!el || el === document.body || el === document.documentElement) return false;
    const tag = String(el.tagName || "").toUpperCase();
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
    if (el.isContentEditable) return true;
    const ce = el.getAttribute?.("contenteditable");
    return ce === "" || ce === "true" || ce === "plaintext-only";
  }
  function scheduleCollieLayoutBatch(job = {}) {
    if (job.topHeight) _collieLayoutPending.topHeight = true;
    if (job.unreadAnchor) _collieLayoutPending.unreadAnchor = job.unreadAnchor;
    if (job.focusInput) _collieLayoutPending.focusInput = true;
    if (typeof requestAnimationFrame === "function") {
      if (!_collieLayoutRAF) {
        let fired = false;
        const id = requestAnimationFrame(() => {
          fired = true;
          _collieLayoutRAF = 0;
          flushCollieLayoutBatch();
        });
        if (!fired) _collieLayoutRAF = id;
      }
      return;
    }
    flushCollieLayoutBatch();
  }

  function route() {
    closePick();
    closeDirPick(false);
    if (chpOpen) closeCollieHeadPop();
    resetWideKeyboardInsetsOnRoute();
    const prevView = view, prevId = view === "ext" ? extCur : current, prevIdx = navCur;
    const wasExistingIdx = typeof history.state?.collieIdx === "number";
    syncHistoryIndex();
    let h = location.hash;
    let next = null, id = null, autoHashTab = "", prefsHashTab = "";
    if (h.startsWith("#/w/")) {
      const wName = decodeURIComponent(h.slice(4)).trim();
      const livePane = wName ? paneOf(wName) : "";
      const supW = wName ? getWorkerLookup().byName.get(wName) : null;
      const pastH = !livePane && wName ? ((supW ? archiveForWorker(supW) : workerHist(wName, 0)) || (!supW?.session ? getHistIndex().byName.get(wName)?.[0]?.h : null) || null) : null;
      next = "collie";
      h = "#/collie";
      replaceHash(h);
      if (wName) {
        pendingOpenWorker = { worker: wName, paneId: livePane || "", histId: pastH?.id || "" };
      }
    } else if (h.startsWith("#/p/")) { next = "pane"; id = decodeURIComponent(h.slice(4)); }
    else if (h.startsWith("#/x/")) { next = "ext"; id = decodeURIComponent(h.slice(4)); }
    else if (h.startsWith("#/h/")) { next = "ext"; id = "h:" + decodeURIComponent(h.slice(4)); }
    else if (h === "#/file" || h.startsWith("#/file?")) { next = "file"; id = h.slice(6); }
    else if (h === "#/collie") next = "collie";
    else if (h === "#/auto" || h.startsWith("#/auto?")) { next = "auto"; autoHashTab = parseAutoHashTab(h); }
    else if (h === "#/devices") next = "devices";
    else if (h === "#/prefs" || h.startsWith("#/prefs?")) { next = "prefs"; prefsHashTab = typeof parsePrefsHashTab === "function" ? parsePrefsHashTab(h) : ""; }
    else if (!narrow()) {
      // Desktop has no empty home: reopen where you were on fresh launch, else Collie.
      let dest = "#/collie";
      if (!booted && !h) {
        const last = store.get("last", "#/collie");
        const ok = last.startsWith("#/p/") ? !!find(decodeURIComponent(last.slice(4))) : /^#\/(collie|auto|devices|prefs)$/.test(last);
        if (ok) dest = last;
      }
      replaceHash(dest);
      h = dest;
      if (h.startsWith("#/p/")) { next = "pane"; id = decodeURIComponent(h.slice(4)); }
      else next = h.slice(2);
    }
    if (next && next !== "file") store.set("last", next === "auto" ? "#/auto" : next === "prefs" ? "#/prefs" : h);
    if (next === view && id === (next === "ext" ? extCur : current)) {
      if (next === "auto" && autoHashTab && autoHashTab !== autoTab) {
        if (performance.now() >= programmaticScrollUntil) captureViewScroll("auto", null, navCur);
        autoTab = autoHashTab;
        store.set("autoTab", autoTab);
        openAuto(scrollByRoute.get("auto:" + autoTab) || null);
      } else if (next === "prefs" && prefsHashTab && typeof setPrefsTab === "function") {
        setPrefsTab(prefsHashTab);
      } else if (next === "collie" && pendingOpenWorker) {
        const wantWorker = pendingOpenWorker;
        pendingOpenWorker = null;
        openWorkerDrawer(wantWorker);
      } else if (next === "collie" && pendingOpenThread?.rootId) {
        const wantThread = pendingOpenThread;
        pendingOpenThread = null;
        openThreadDrawer(wantThread.rootId, wantThread.focusId || "", wantThread.focusId || wantThread.rootId);
      } else if (next === "collie" && pendingJumpEntry) {
        const wantEntry = pendingJumpEntry;
        pendingJumpEntry = null;
        jumpToEntry(wantEntry);
      }
      return;
    }
    // Snapshot the departing view right before its DOM is hidden/parked.
    if (prevView && performance.now() >= programmaticScrollUntil) {
      captureViewScroll(prevView, prevId, prevIdx);
    }
    if ($("#app").classList.contains("has-file") && (next === "file" || !isDesktopDrawerViewport())) closeFilePane({ immediate: next === "file" });
    if (activeWorkerKey && (next !== prevView || id !== prevId) && !(next === "collie" && pendingOpenWorker)) {
      closeWorkerDrawer({ immediate: true });
    }
    if (view === "ext" && (next !== "ext" || id !== extCur)) { closeExt(); extCur = null; }
    if (view === "pane" && (next !== "pane" || id !== current)) { detailPeekMode = ""; closeStream(); }
    if (view === "auto" && next !== "auto") { clearInterval(autoTimer); clearMemoryHighlights(); disconnectInboxObserver(); }
    if (view === "devices" && next !== "devices") { clearInterval(devTimer); devTimer = 0; disconnectDevAgentsObserver(); }
    if (view === "prefs" && next !== "prefs") { stopPhrasePreview(); }
    if (prevView === "collie" && next !== "collie") {
      if (replyTo?.mode === "supplement" && isSuperComposerEmpty()) setReply(null);
      if (activeThreadRoot) {
        threadByIdx.set(prevIdx, {
          rootId: activeThreadRoot,
          anchorId: activeThreadAnchor,
          scrollTop: $("#td-body")?.scrollTop || 0,
        });
      } else {
        threadByIdx.delete(prevIdx);
      }
    }
    if (next !== "collie") {
      cancelCollieLayoutBatch();
      if (collieBgRAF && typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(collieBgRAF);
        collieBgRAF = 0;
      }
      endCollieUserScroll(true);
      clearScrollReadTimer();
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      jumpSeq++;
      cancelActiveJump();
      ScrollController.clearRestore();
      skippedUnreadReturn = null;
      preservedUpdateUnreadMarkerId = "";
      ScrollController.clearProgExpect();
      pendingUnreadAnchorOnVisible = false;
      pendingResumeAnchor = false;
      pendingOpen = false;
      if (superSearchOpen) closeSuperSearchFn?.(false);
      else hideSearchPanel();
      closeCollieMenus();
      closeCollieThreadsPop({ sync: false });
      drawerShell().closeAllForRouteLeave();
    }
    if (next !== "pane" || id !== current) disarmInterrupt("detail");
    view = next; current = next === "ext" ? null : id;
    // Opening a pane settles its unread-done herd cue.
    if (next === "pane" && id) markHerdSeenForPane(id);
    liveRevealTarget = next === "pane" || (next === "ext" && !id.startsWith("h:")) ? id : null;
    if (next === "auto" && autoHashTab) {
      autoTab = autoHashTab;
      store.set("autoTab", autoTab);
    }
    if (next === "prefs" && prefsHashTab && typeof prefsTab !== "undefined") {
      prefsTab = prefsHashTab;
      store.set("prefsTab", prefsTab);
    }
    const nextKey = routeKeyFor(next, id);
    const byIdx = wasExistingIdx ? scrollByIdx.get(navCur) : null;
    const saved = (byIdx && byIdx.routeKey === nextKey ? byIdx : null)
      || (next === "collie" || next === "auto" || next === "devices" || next === "prefs" || next === "file" ? scrollByRoute.get(nextKey) : null);

    document.body.classList.toggle("reading-file", next === "file");
    document.body.classList.toggle("show-main", !!next);
    ensureDockedSidebarInteractive();
    const colEl = $("#v-collie");
    const wasCollieParked = !!colEl?.classList?.contains("is-parked");
    // Sync notebook state before showing #v-collie to avoid layout flash.
    if (next === "collie") {
      if (typeof armNotebookColdLoad === "function") armNotebookColdLoad();
      syncNotebookVisibility({ immediate: true });
    }
    setCollieParked(next !== "collie");
    syncDrawerScrimsForViewport({ force: next === "collie" && !drawerShell().isAnyRightOpen() });
    $("#v-auto").hidden = next !== "auto";
    $("#v-devices").hidden = next !== "devices";
    $("#v-prefs").hidden = next !== "prefs";
    $("#v-ext").hidden = next !== "ext";
    $("#detail").hidden = next !== "pane";
    $("#v-file").hidden = next !== "file";
    if (prevView === "collie" && next !== "collie") syncNotebookVisibility({ immediate: true });
    if (!sideRenderedOnce || !syncSideActive()) {
      renderSide();
    }
    if (next === "collie") {
      if (_lastCollieTopH <= 0) scheduleCollieLayoutBatch({ topHeight: true });
      const wantWorker = pendingOpenWorker;
      pendingOpenWorker = null;
      const wantThread = pendingOpenThread;
      pendingOpenThread = null;
      const wantEntry = pendingJumpEntry;
      pendingJumpEntry = null;
      const savedThread = !wantThread && !wantEntry && wasExistingIdx ? threadByIdx.get(navCur) : null;
      const superEl = $("#super-thread");
      const sc = superEl?.parentElement || null;
      const needRebuild = !superBodyKey || (canPatchSuperDom(superEl) && !superEl?.firstElementChild);
      const allEntries = chatEntries();
      const unreadNow = computeUnreadInfo(allEntries, readCursorId);
      const curCursorN = entryIdNum(readCursorId);
      const savedCursorN = entryIdNum(saved?.readCursorId);
      const savedAnchorN = entryIdNum(saved?.anchorId);
      const preferUnreadAnchor = !saved || saved.atBottom
        || (!wasExistingIdx && unreadNow.count > 0)
        || (saved.wasUnreadAnchor && curCursorN > 0 && savedAnchorN > 0 && savedAnchorN <= curCursorN)
        || (savedCursorN > 0 && curCursorN > savedCursorN);
      const fastSig = wasCollieParked && !needRebuild ? computeSuperFastSig(allEntries) : "";
      const parkedUnchanged = wasCollieParked && !needRebuild && fastSig === lastSuperFastSig && !!sc && sc.clientHeight > 0;
      const canSkipSuperRender = parkedUnchanged && (
        !preferUnreadAnchor
        || (unreadNow.count === 0 && (sc.scrollHeight - sc.scrollTop - sc.clientHeight) <= AT_BOTTOM_PX)
      );
      if (canSkipSuperRender) {
        unreadAnchorApplied = true;
        if (preferUnreadAnchor) {
          ScrollController.stickBottom = true;
          scrollByRoute.delete("collie");
          if (typeof navCur === "number") scrollByIdx.delete(navCur);
          ScrollController.clearRestore();
        }
        updateSuperJump();
        if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ entries: allEntries, allowDwellArm: true });
      } else if (!preferUnreadAnchor) {
        unreadAnchorApplied = true;
        renderSuper({ force: needRebuild, restore: saved });
      } else {
        scrollByRoute.delete("collie");
        if (typeof navCur === "number") scrollByIdx.delete(navCur);
        ScrollController.clearRestore();
        skippedUnreadReturn = null;
        unreadAnchorApplied = false;
        sessionUnreadMarkerId = preservedUpdateUnreadMarkerId || "";
        renderSuper({ force: needRebuild, unreadAnchor: true });
      }
      if (!cachePreAuth) {
        if (collieBgHydrated && typeof requestAnimationFrame === "function") {
          if (collieBgRAF) cancelAnimationFrame(collieBgRAF);
          collieBgRAF = requestAnimationFrame(() => {
            collieBgRAF = 0;
            if (view !== "collie" || cachePreAuth) return;
            renderTarget(true);
            loadNotebook(false);
          });
        } else {
          collieBgHydrated = true;
          renderTarget(true);
          loadNotebook(false);
        }
      }
      if (wantWorker) {
        openWorkerDrawer(wantWorker);
      } else if (wantThread?.rootId) {
        openThreadDrawer(wantThread.rootId, wantThread.focusId || "", wantThread.focusId || wantThread.rootId);
      } else if (wantEntry) {
        if (typeof requestAnimationFrame === "function") {
          requestAnimationFrame(() => { if (view === "collie") jumpToEntry(wantEntry); });
        } else {
          jumpToEntry(wantEntry);
        }
      } else if (savedThread?.rootId) {
        openThreadDrawer(savedThread.rootId, "", savedThread.anchorId || savedThread.rootId, {
          restoreScrollTop: savedThread.scrollTop,
          immediate: true,
        });
      }
      if (shouldAutoFocusInput() && ($("#super-search")?.hidden ?? true) && !activeThreadRoot && !activeWorkerKey && !openInlineDecisionId && !wantEntry) {
        scheduleCollieLayoutBatch({ focusInput: true });
      }
    }
    if (!cachePreAuth) {
      if (next === "auto") openAuto(saved);
      if (next === "devices") openDevices(saved);
      if (next === "prefs") (typeof openPrefs === "function" ? openPrefs(saved) : renderPrefs(saved));
      if (next === "file") openWideFile(id, saved);
      if (next === "ext") openExt(id, saved);
      if (next === "pane") {
        $("#gone").hidden = true;
        const paneChanged = lastRenderedPaneId !== id;
        lastRenderedPaneId = id;
        if (paneChanged) clearDetailModel(true);
        applyMode();
        renderHead();
        const m = curMode();
        if (paneChanged) {
          $("#log").textContent = "";
          if (m === "chat") {
            resetChat();
            if (!threadCache.has("p:" + id)) $("#thread").innerHTML = SKELETON;
          } else if (m === "screen") {
            resetScreen();
          }
        }
        const seq = ++paneOpenSeq;
        const startPane = () => {
          if (seq !== paneOpenSeq || view !== "pane" || current !== id) return;
          if (!paneChanged && m === "screen") resetScreen();
          openStream(saved);
        };
        if (typeof requestAnimationFrame === "function") requestAnimationFrame(startPane);
        else startPane();
        if (shouldAutoFocusInput()) $("#input").focus({ preventScroll: true });
      }
    }
    syncQuotaContext();
    if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
    if (prevView !== undefined && (prevView !== next || ((next === "pane" || next === "ext") && id !== prevId))) {
      const vEl = (v) => v ? $(v === "pane" ? "#detail" : "#v-" + v) : (narrow() ? $(".side") : 0);
      if (prevView !== next) gmIn(vEl(prevView), "");
      gmIn(vEl(next), "is-gm-in", 1);
    }
  }
  addEventListener("popstate", () => {
    if (handleDrawerPopState()) return;
    route();
  });
  addEventListener("hashchange", route);
  addEventListener("resize", () => { if (booted && !view && !narrow()) route(); });

