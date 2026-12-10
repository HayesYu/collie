  function superAskHTML(a, agent) {
    const { q, blocks } = readDialog(a.question);
    const body = blocks.map((b) => b.code ? `<pre class="ctx-code">${esc(b.text)}</pre>` : `<p>${esc(b.text)}</p>`).join("");
    const choices = a.choices || [];
    const cardText = [a.question || "", a.screen || "", ...choices.map((c) => [c.text, c.label, c.desc].filter(Boolean).join(" "))].join("\n");
    const loginHint = loginAuthHintHTML(cardText);
    const isRouterLogin = agent.name === ROUTER && !!loginHint;
    const headWho = isRouterLogin ? `${cliAuthMeta(agent.kind).engine} CLI` : title(agent);
    const headVerb = isRouterLogin
      ? tx("collie.askRouterCliSignIn", "底层引擎待登录（非 Collie 本身）")
      : tx("collie.askNeedsConfirm", "需要你确认");
    return `<div class="ask" data-pane="${esc(agent.pane_id)}">
      <div class="ask-head"><span class="dot blocked"></span><span class="who">${esc(headWho)}</span><span>${esc(headVerb)}</span><span class="spacer"></span>
        <a href="#/p/${encodeURIComponent(agent.pane_id)}">${esc(tx("collie.askOpen", "打开 →"))}</a></div>
      <div class="ask-q"><div class="q">${esc(q)}</div>${body ? `<div class="ctx">${body}</div>` : ""}</div>
      ${choices.length ? `<div class="choices">${choices.map((c, i) => `<button type="button" class="choice ${c.current ? "current" : ""}" data-choice="${i}">
          <span class="n">${esc(c.text || i + 1)}</span><span class="l">${esc(c.label)}${c.desc ? `<span class="d">${esc(c.desc)}</span>` : ""}</span></button>`).join("")}</div>
        <div class="ask-keys"><button type="button" data-k="esc">${esc(tx("collie.askEscCancel", "Esc 取消"))}</button></div>`
        : `<div class="ask-keys"><button type="button" data-k="up">↑</button><button type="button" data-k="down">↓</button><button type="button" data-k="esc">Esc</button><button type="button" class="go" data-k="enter">${esc(tx("collie.askConfirm", "确认 ↵"))}</button></div>`}
      ${loginHint}
    </div>`;
  }

  function extractWorkerTargetFromEl(a) {
    if (!a || a.id === "wd-popout" || a.closest?.("#worker-drawer")) return null;
    const href = a.getAttribute?.("href") || "";
    const directWorker = String(a.dataset?.openWorker || a.dataset?.sideWorker || a.dataset?.railWorker || a.dataset?.worker || a.dataset?.tdWorker || a.dataset?.npWorker || "").trim();
    const archiveOnly = a.dataset?.archiveOnly === "1";
    if (archiveOnly) {
      const histId = String(a.dataset?.histId || "").trim()
        || (href.startsWith("#/h/") ? decodeURIComponent(href.slice(4)).trim() : "");
      if (histId) return { worker: directWorker !== ROUTER ? directWorker : "", paneId: "", histId, archiveOnly: true };
    }
    if (directWorker && directWorker !== ROUTER) {
      const paneId = String(a.dataset?.paneId || a.dataset?.railPane || "").trim()
        || (href.startsWith("#/p/") ? decodeURIComponent(href.slice(4)).trim() : "")
        || paneOf(directWorker) || "";
      const histId = String(a.dataset?.histId || "").trim()
        || (href.startsWith("#/h/") ? decodeURIComponent(href.slice(4)).trim() : "");
      return { worker: directWorker, paneId, histId };
    }
    if (a.classList?.contains("event")) {
      const ref = String(a.dataset?.ref || "").trim();
      if (ref && ref !== ROUTER && !ref.startsWith("h:") && !isPeerRef(ref)) {
        const paneId = href.startsWith("#/p/") ? decodeURIComponent(href.slice(4)) : (paneOf(ref) || "");
        const histId = href.startsWith("#/h/") ? decodeURIComponent(href.slice(4)) : "";
        return { worker: ref, paneId, histId };
      }
    }
    if (href.startsWith("#/w/")) {
      const wName = decodeURIComponent(href.slice(4)).trim();
      if (wName && wName !== ROUTER) {
        return { worker: wName, paneId: paneOf(wName) || "", histId: "" };
      }
    }
    if (href.startsWith("#/p/")) {
      const paneId = decodeURIComponent(href.slice(4)).trim();
      if (paneId) {
        const ag = find(paneId);
        const wName = ag && ag.name && ag.name !== ROUTER ? ag.name : "";
        return { worker: wName, paneId, histId: "" };
      }
    }
    if (href.startsWith("#/h/")) {
      const histId = decodeURIComponent(href.slice(4)).trim();
      const hRec = histId ? hist.find((x) => x.id === histId) : null;
      const wName = String(a.dataset?.ref || hRec?.name || "").trim();
      if (wName && wName !== ROUTER && !wName.startsWith("h:") && !isPeerRef(wName) && (getWorkerLookup().byName.has(wName) || a.classList?.contains("event") || a.closest?.(".mem-crew"))) {
        return { worker: wName, paneId: "", histId };
      }
    }
    return null;
  }

  function openWorkerFromLink(a, ev, fromThreadRoot = "", opts = {}) {
    if (!a || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || ev.button !== 0) return false;
    if (!opts.allowAnyView && view !== "collie") return false;
    const target = extractWorkerTargetFromEl(a);
    if (!target) return false;
    const ret = (fromThreadRoot || a.closest?.("#thread-drawer")) && activeThreadRoot ? captureThreadReturnTo() : null;
    const retOpt = ret ? { returnTo: ret } : {};
    ev.preventDefault();
    openWorkerDrawer({ worker: target.worker, paneId: target.paneId, histId: target.histId, archiveOnly: !!target.archiveOnly, fromThreadRoot, ...retOpt });
    return true;
  }

  $("#super-thread").addEventListener("click", async (e) => {
    const dismissNudge = e.target.closest?.('[data-act="dismiss-mobile-nudge"]');
    if (dismissNudge) {
      e.preventDefault();
      e.stopPropagation();
      store.set("nudge.mobileDismissed", true);
      renderSuper({ force: true });
      return;
    }
    const openMobConn = e.target.closest?.('[data-act="open-mobile-connect"]');
    if (openMobConn) {
      e.preventDefault();
      e.stopPropagation();
      openMobileConnectSheet();
      return;
    }
    const morningYes = e.target.closest?.('[data-act="morning-nudge-yes"]');
    if (morningYes) {
      e.preventDefault();
      e.stopPropagation();
      handleMorningNudgePick(true);
      return;
    }
    const morningNo = e.target.closest?.('[data-act="morning-nudge-no"]');
    if (morningNo) {
      e.preventDefault();
      e.stopPropagation();
      handleMorningNudgePick(false);
      return;
    }
    const peerReqEv = e.target.closest('.event.is-peer-req, .event[data-ref^="peer-req:"]');
    if (peerReqEv) {
      openPeerModal("list");
      return;
    }
    const peerChatEv = e.target.closest('.event.is-peer-chat, .event[data-ref^="peer:"]');
    if (peerChatEv) {
      const parsed = parsePeerRef(peerChatEv.dataset.ref || "");
      if (parsed?.peerId) {
        openPeerHistoryModal(parsed.peerId, {
          entryId: peerChatEv.dataset.id || "",
          topicId: parsed.topicId || "",
          fallbackText: peerChatEv.querySelector?.(".ev-text")?.textContent || "",
        });
        return;
      }
    }
    const wkLink = e.target.closest('a[data-open-worker], a.event[href], a.need[href], .ask-head a[href], a[href^="#/w/"], a[href^="#/p/"], a[href^="#/h/"]');
    if (wkLink && openWorkerFromLink(wkLink, e, "")) return;
    const idea = e.target.closest("[data-idea]")?.dataset.idea;
    if (idea) { $("#super-input").value = idea; grow($("#super-input")); $("#super-input").focus(); }
  });

  const AGY_EFFORT_RE = /-(low|medium|high|xhigh|max)$/i;
  const PI_THINKING_SUFFIX_RE = /:(off|minimal|low|medium|high|xhigh|max|auto)$/i;
  function agyRejectsEffort(model) {
    const m = (model || "").trim();
    return AGY_EFFORT_RE.test(m) || /orchestrator/i.test(m);
  }
  function effortsFor(info, kind, model) {
    if (kind === "cursor" || kind === "cursor-agent") return [];
    const sel = String(model || "").trim();
    if ((kind === "agy" || kind === "antigravity") && sel && agyRejectsEffort(sel)) return [];
    if ((kind === "pi" || kind === "omp" || kind === "oh-my-pi") && sel && PI_THINKING_SUFFIX_RE.test(sel)) return [];
    const id = sel || String(info?.default || "").trim();
    const m = id && Array.isArray(info?.models) ? info.models.find((x) => x?.id === id) : null;
    if (m && Array.isArray(m.efforts) && (sel || m.efforts.length)) return m.efforts;
    return Array.isArray(info?.efforts) ? info.efforts : [];
  }
  function defaultModelName(info) {
    const def = info?.default || "";
    if (!def) return "";
    return friendlyModelDisplay(def, { info, keepEffortInName: true }).name || def.split("/").pop();
  }
  function normModelKind(kind) {
    const k = String(kind || "").trim();
    if (k === "antigravity") return "agy";
    if (k === "cursor-agent") return "cursor";
    if (k === "oh-my-pi") return "omp";
    return k;
  }
  function formatRunModelDisplay(run, kind, info = {}) {
    let [model, effort] = run;
    model = String(model || "").trim();
    if (model.toLowerCase() === "default") model = "";
    effort = normalizeEffortValue(effort);
    const own = !model;
    if (own) {
      model = String(info.default || "").trim();
      if (model.toLowerCase() === "default") model = "";
    }
    if (!effort && info.default_effort && effortsFor(info, kind, model).includes(info.default_effort)) {
      effort = normalizeEffortValue(info.default_effort);
    }
    const fm = model ? friendlyModelDisplay(model, { info, kind, effort, keepEffortInName: false }) : { name: "", effort, rawId: "" };
    const modelName = fm.name;
    if (!effort && fm.effort) effort = fm.effort;
    const effortLabel = compactEffortLabel(effort);
    const modelMain = modelName ? modelName + (own ? tx("common.defaultParen", "（默认）") : "") : tx("common.defaultModel", "默认模型");
    const modelEffort = effortLabel;
    const modelStr = modelName ? (effortLabel ? `${modelName} · ${effortLabel}` : modelName) : (effortLabel || modelMain);
    const modelTitle = [engineDisplayName(kind), model || modelName, effortLabel].filter(Boolean).join(" · ");
    return { model, rawModel: model, effort, own, modelName, modelMain, modelEffort, modelStr, modelTitle };
  }
  function emptyModelInfo(kind) {
    const k = normModelKind(kind);
    return {
      models: [],
      efforts: k === "agy" || k === "cursor" ? []
        : k === "pi" ? ["off", "minimal", "low", "medium", "high", "xhigh", "max"]
        : k === "omp" ? ["off", "minimal", "low", "medium", "high", "xhigh", "max", "auto"]
        : ["low", "medium", "high", "xhigh", "max"],
    };
  }
  function hasModelCatalog(info) {
    return !!(info && Array.isArray(info.models) && info.models.length > 0);
  }
  async function modelsFor(kind, machine, opts = {}) {
    const normKind = normModelKind(kind);
    const key = normKind + "@" + (machine || "");
    const force = !!opts?.refresh;
    const stale = modelInfoAt[key] && (Date.now() - modelInfoAt[key] > MODEL_INFO_TTL_MS);
    if (force || stale) {
      delete modelInfo[key];
      delete modelInfoAt[key];
    }
    if (!modelInfo[key]) {
      const q = new URLSearchParams({ kind: normKind });
      if (machine) q.set("machine", machine);
      if (force) q.set("refresh", "1");
      let failed = false;
      const req = api("/api/models?" + q).catch(() => {
        failed = true;
        return emptyModelInfo(normKind);
      }).then((info) => {
        const normalized = info && typeof info === "object" ? info : emptyModelInfo(normKind);
        if (!failed && hasModelCatalog(normalized)) {
          modelInfoResolved[key] = normalized;
          modelInfoAt[key] = Date.now();
        } else {
          if (modelInfo[key] === req) delete modelInfo[key];
          if (!hasModelCatalog(modelInfoResolved[key])) {
            delete modelInfoResolved[key];
          } else if (failed) {
            return modelInfoResolved[key];
          }
        }
        return normalized;
      });
      modelInfo[key] = req;
    }
    return modelInfo[key];
  }
  let target = null, targetDefault = null, targetExpanded = false, _renderTargetSig = "";
  let lastTargetEffState = { hideEff: false, eff: "", defOwn: "", modelLabel: "", machineName: "", manyMachines: false };
  function targetOverrideFlags() {
    const d = targetDefault || { machine: "", kind: "claude", model: "", effort: "" };
    const t = targetNow();
    const { model, effort, d: md } = modelNow(t);
    const machineChanged = t.machine !== d.machine;
    const kindChanged = t.kind !== d.kind;
    const modelChanged = (model || "") !== (md.model || "");
    const eff = lastTargetEffState.hideEff ? "" : (effort || "");
    const defOwn = lastTargetEffState.hideEff ? "" : (md.effort || "");
    const effortChanged = !lastTargetEffState.hideEff && eff !== defOwn && eff !== "";
    return {
      any: machineChanged || kindChanged || modelChanged || effortChanged,
      machineChanged, kindChanged, modelChanged, effortChanged,
      t, d, model, eff,
    };
  }
  function updateDispatchBar() {
    const bar = $("#t-bar"), toggle = $("#t-toggle"), lbl = $("#t-toggle-lbl"), controls = $("#t-controls"), reset = $("#t-reset");
    if (!bar || !toggle || !controls) return;
    const ov = targetOverrideFlags();
    const expanded = targetExpanded;
    bar.classList.toggle("is-collapsed", !expanded);
    controls.hidden = !expanded;
    toggle.setAttribute("aria-expanded", expanded ? "true" : "false");
    toggle.classList.toggle("is-override", ov.any);
    if (reset) reset.hidden = !ov.any;

    const d = ov.d;
    const ms = (state.machines || []).filter((m) => !m.hub);
    const defMachineObj = ms.find((m) => m.id === d.machine);
    const defMachineName = defMachineObj ? machineDisplay(defMachineObj) : (d.machine || tx("common.localMachine", "本机"));
    const defKindLabel = pluginLabelOf(d.kind) || "Claude";
    const defModelShort = d.model ? (friendlyModelDisplay(d.model, { kind: d.kind, keepEffortInName: true }).name || d.model.split("/").pop()) : tx("common.defaultModel", "默认模型");
    const defParts = [ms.length > 1 ? defMachineName : "", defKindLabel, defModelShort].filter(Boolean);
    const fallbackDesc = tx("collie.dispatchFallbackTip", "按记忆偏好优先，未命中时兜底：{parts}（点击可临时指定本次派活目标）", { parts: defParts.join(" · ") });

    if (expanded) {
      if (lbl) lbl.textContent = ov.any ? tx("collie.dispatchOverrideLabel", "本次派活") : tx("collie.dispatchLabel", "派活");
      toggle.title = tx("collie.dispatchCollapseTip", "收起本次派活选项");
      toggle.setAttribute("aria-description", fallbackDesc);
    } else if (ov.any) {
      const chosen = [];
      if (ov.machineChanged && lastTargetEffState.machineName) chosen.push(lastTargetEffState.machineName);
      if (ov.kindChanged || ov.modelChanged || ov.effortChanged) chosen.push(pluginLabelOf(ov.t.kind));
      if (ov.modelChanged && lastTargetEffState.modelLabel) chosen.push(lastTargetEffState.modelLabel);
      if (ov.effortChanged && ov.eff) chosen.push(tx("effort.colonPrefix", "思考:{v}", { v: EFFORT_LABEL[ov.eff] || ov.eff }));
      if (lbl) lbl.textContent = tx("collie.dispatchChosen", "本次 · {parts}", { parts: chosen.filter(Boolean).join(" · ") || tx("collie.dispatchSpecified", "已指定") });
      const tip = tx("collie.dispatchOverrideTip", "已临时覆盖本次派活：{parts}（点击展开调整，或点右侧恢复默认）", { parts: chosen.filter(Boolean).join(" · ") });
      toggle.title = tip;
      toggle.setAttribute("aria-description", tip);
    } else {
      if (lbl) lbl.textContent = tx("collie.dispatchDefault", "派活 · 默认");
      toggle.title = fallbackDesc;
      toggle.setAttribute("aria-description", fallbackDesc);
    }
    syncQuotaContext();
  }
  function resolveActiveQuotaContext() {
    const normKind = (k) => {
      const s = String(k || "").trim().toLowerCase();
      if (s === "antigravity") return "agy";
      if (s === "cursor-agent") return "cursor";
      if (s === "oh-my-pi") return "omp";
      return s;
    };
    const cachedDefaultModel = (kind, machine = "") => {
      if (!kind) return "";
      const info = modelInfoResolved[kind + "@" + (machine || "")] || modelInfoResolved[kind + "@"];
      return info?.default || "";
    };
    const warmDefaultModel = (kind, machine = "") => {
      if (!kind || cachePreAuth) return;
      const key = kind + "@" + (machine || "");
      if (modelInfoResolved[key] || modelInfo[key]) return;
      modelsFor(kind, machine || "").then(() => syncQuotaContext()).catch(() => {});
    };

    const routerQuotaContext = (fallbackKind = "", fallbackModel = "", machine = "") => {
      const r = sup.router || {};
      const liveKind = normKind(r.kind || fallbackKind);
      const kind = normKind(r.quota_kind || liveKind);
      let model = r.model || fallbackModel || "";
      if (!model) {
        let modelKind = "";
        if (kind && (!liveKind || kind === liveKind)) {
          modelKind = kind;
        } else if (!r.fallback_active && !r.pending && typeof chpUseSettingsBase === "function" && chpUseSettingsBase(r) && chpSettingsBase?.router_kind) {
          modelKind = normKind(chpSettingsBase.router_kind);
        }
        if (modelKind) {
          model = cachedDefaultModel(modelKind, machine);
          if (!model) warmDefaultModel(modelKind, machine);
        }
      }
      return { kind, model, machine, source: "router" };
    };

    if (view === "pane" && current) {
      const v = find(current);
      if (v && v.is_agent) {
        if (v.name === ROUTER) {
          return routerQuotaContext(v.kind, v.run?.[0] || "", v.machine || "");
        }
        const w = !v.run && isWorker(v.name) ? (sup.workers || []).find((x) => x.name === v.name && !x.ended) : null;
        const run = v.run || w?.run;
        const kind = normKind(v.run ? v.kind : (w?.kind || v.kind));
        const machine = v.run ? (v.machine || "") : (w?.machine || "");
        let model = run?.[0] || w?.model || "";
        if (!model && !hubOf(v.pane_id)) {
          model = cachedDefaultModel(kind, machine);
          if (!model) warmDefaultModel(kind, machine);
        }
        return { kind, model, machine, source: "pane" };
      }
    }

    if (view === "ext" && extCur) {
      if (extCur.startsWith("h:")) {
        const hid = extCur.slice(2);
        const h = (hist || []).find((x) => x.id === hid);
        if (h?.kind) {
          const kind = normKind(h.kind);
          const machine = h.machine || "";
          let model = h.model || "";
          if (!model) {
            model = cachedDefaultModel(kind, machine);
            if (!model) warmDefaultModel(kind, machine);
          }
          return { kind, model, machine, source: "history" };
        }
      } else {
        const e = (ext || []).find((x) => x.id === extCur);
        if (e?.kind) {
          const kind = normKind(e.kind);
          const machine = e.machine || "";
          let model = e.model || "";
          if (!model) {
            model = cachedDefaultModel(kind, machine);
            if (!model) warmDefaultModel(kind, machine);
          }
          return { kind, model, machine, source: "external" };
        }
      }
    }

    if (view === "collie") {
      const ov = targetOverrideFlags();
      if (targetExpanded || ov.kindChanged || ov.modelChanged || ov.effortChanged) {
        const kind = normKind(ov.t?.kind);
        const machine = ov.t?.machine || "";
        let model = ov.model || "";
        if (!model) {
          model = cachedDefaultModel(kind, machine);
          if (!model) warmDefaultModel(kind, machine);
        }
        return { kind, model, machine, source: "dispatch" };
      }
      if (activeWorkerKey) {
        const { supW, liveAgent } = resolveWorkerContext();
        if (liveAgent && liveAgent.is_agent) {
          const run = liveAgent.run || supW?.run;
          const kind = normKind(liveAgent.run ? liveAgent.kind : (supW?.kind || liveAgent.kind));
          const machine = liveAgent.run ? (liveAgent.machine || "") : (supW?.machine || "");
          let model = run?.[0] || supW?.model || "";
          if (!model && !(liveAgent.pane_id && hubOf(liveAgent.pane_id))) {
            model = cachedDefaultModel(kind, machine);
            if (!model) warmDefaultModel(kind, machine);
          }
          return { kind, model, machine, source: "worker" };
        }
      }
    }

    return routerQuotaContext("", "", "");
  }
  function syncQuotaContext() {
    try { window.__collieQuota?.onContextChange?.(); } catch {}
  }
  function resetTargetOverride() {
    target = null;
    targetExpanded = false;
    _renderTargetSig = "";
    closePick();
    renderTarget();
  }
  async function renderTarget(fresh) {
    if (!targetDefault || fresh) {
      _renderTargetSig = "";
      try {
        const s = ((await fetchSettingsCached()) || {}).settings || {};
        targetDefault = { machine: s.worker_machine || "", kind: s.worker_kind === "antigravity" ? "agy" : s.worker_kind === "oh-my-pi" ? "omp" : s.worker_kind || "claude", model: s.worker_model || "", effort: s.worker_effort || "" };
      } catch { targetDefault ||= { machine: "", kind: "claude", model: "", effort: "" }; }
    }
    const mSel = $("#t-machine"), kSel = $("#t-kind");
    if (!$("#t-bar") || !mSel || !kSel) { syncQuotaContext(); return; }
    const t = targetNow();
    const ms = (state.machines || [{ id: "", name: tx("common.localMachine", "本机"), local: true }]).filter((m) => !m.hub && (m.local ? state.ok !== false : m.online || m.id === t.machine));
    if (!pluginCatalogByMachine.has(t.machine || "")) {
      loadAgentPlugins(t.machine || "").then((rec) => {
        if ((rec?.plugins || []).length && targetNow().machine === t.machine) {
          _renderTargetSig = "";
          renderTarget();
        }
      }).catch(() => {});
    }
    const targetPlugins = standalonePluginsFor(t.machine || "");
    const mPickSub = (m) => {
      const parts = [];
      const alias = String(m.alias || "").trim();
      const raw = String(m.name || "").trim();
      if (alias && raw && raw !== alias) parts.push(raw);
      parts.push(m.local ? "hub" : (m.os || ""));
      if (m.id === targetDefault.machine) parts.push(tx("collie.defaultSuffixDot", " · 默认").replace(/^[ ·]+/, ""));
      return parts.filter(Boolean).join(" · ");
    };
    const pSig = targetPlugins.map((p) => `${p.id}:${p.label}:${p.installed ? 1 : 0}`).join(",");
    const sig = `${t.machine}|${t.kind}|${t.model ?? ""}|${t.effort ?? ""}|${targetDefault.machine}|${targetDefault.kind}|${targetDefault.model}|${targetDefault.effort}|${state.ok}|${pSig}|${ms.map((m) => `${m.id}:${m.name}:${m.alias || ""}:${m.online}:${(m.agents || []).join(",")}`).join(";")}`;
    if (!fresh && sig === _renderTargetSig) {
      updateDispatchBar();
      return;
    }
    _renderTargetSig = sig;
    const fill = (sel, html) => { if (sel._html !== html) { sel._html = html; sel.innerHTML = html; } };
    fill(mSel, ms.map((m) => `<option value="${esc(m.id)}" data-dot="${m.local || m.online ? "online" : "offline"}"
      data-sub="${esc(mPickSub(m))}" ${m.id === t.machine ? "selected" : ""}>${esc(machineDisplay(m))}</option>`).join(""));
    const have = ms.find((m) => m.id === t.machine)?.agents;
    const builtinOpts = [["claude", "Claude"], ["codex", "Codex"], ["windows-codex", "Windows Codex"], ["agy", "Antigravity"], ["doubao", "Doubao"], ["cursor", "Cursor"], ["pi", "Pi"], ["omp", "Oh My Pi"]].map(([k, l]) => {
      const missing = Array.isArray(have) && !have.includes(k);
      const sub = [missing ? tx("collie.notInstalledHere", "这台电脑没装") : "", k === targetDefault.kind ? tx("common.default", "默认") : ""].filter(Boolean).join(" · ");
      return `<option value="${k}" data-glyph="${k}" data-short="${KIND_LABEL[k]}" ${sub ? `data-sub="${sub}"` : ""} ${missing && k !== t.kind ? "disabled" : ""} ${k === t.kind ? "selected" : ""}>${l}</option>`;
    });
    const pluginOpts = targetPlugins.map((p) => {
      const missing = !p.installed;
      const sub = [missing ? tx("collie.notInstalledHere", "这台电脑没装") : String(p.protocol || "acp").toUpperCase(), p.id === targetDefault.kind ? tx("common.default", "默认") : ""].filter(Boolean).join(" · ");
      return `<option value="${esc(p.id)}" data-glyph="${esc(pluginGlyphKey(p))}" data-short="${esc(p.label || p.id)}" ${sub ? `data-sub="${esc(sub)}"` : ""} ${missing && p.id !== t.kind ? "disabled" : ""} ${p.id === t.kind ? "selected" : ""}>${esc(p.label || p.id)}</option>`;
    });
    fill(kSel, builtinOpts.concat(pluginOpts).join(""));
    mSel.value = t.machine; kSel.value = t.kind;
    mSel.hidden = ms.length < 2;
    syncPick(mSel); syncPick(kSel);
    mSel._pick?.classList.toggle("changed", t.machine !== targetDefault.machine);
    kSel._pick?.classList.toggle("changed", t.kind !== targetDefault.kind);
    lastTargetEffState.machineName = machineDisplay(ms.find((m) => m.id === t.machine)) || (t.machine || tx("common.localMachine", "本机"));
    lastTargetEffState.manyMachines = ms.length > 1;
    updateDispatchBar();
    renderModelChips();
  }
  const modelDefaults = (t) => targetDefault && t.kind === targetDefault.kind ? { model: targetDefault.model, effort: targetDefault.effort } : { model: "", effort: "" };
  const modelNow = (t) => { const d = modelDefaults(t); return { model: t.model ?? d.model, effort: t.effort ?? d.effort, d }; };
  let chipSeq = 0;
  async function renderModelChips() {
    const mSel = $("#t-model"), eSel = $("#t-effort");
    if (!mSel || !eSel) return;
    const seq = ++chipSeq, t = targetNow(), { model, effort, d } = modelNow(t);
    const info = await modelsFor(t.kind, t.machine);
    if (seq !== chipSeq) return;
    const list = [...(info.models || [])];
    if (model && !list.some((m) => m.id === model)) list.unshift({ id: model });
    const dispOf = (m) => friendlyCatalogModelName(m);
    const mark = (v, dv) => (v === dv ? tx("collie.defaultSuffixDot", " · 默认") : "");
    const defName = defaultModelName(info);
    let html = d.model ? "" : `<option value="" data-short="${esc(defName ? tx("collie.defaultModelShort", "默认 · {name}", { name: defName }) : tx("common.defaultModel", "默认模型"))}" data-sub="${esc(defName ? tx("collie.nowModelDefault", "现在是 {name} · 默认", { name: defName }) : tx("collie.agentOwnSettingDot", "agent 自己的设置 · 默认"))}">${esc(tx("common.default", "默认"))}</option>`;
    html += list.map((m) => {
      const disp = dispOf(m);
      return `<option value="${esc(m.id)}" data-short="${esc(disp)}" data-sub="${esc((disp !== m.id ? m.id : "") + mark(m.id, d.model))}" ${m.id === model ? "selected" : ""}>${esc(disp)}</option>`;
    }).join("");
    if (mSel._html !== html) { mSel._html = html; mSel.innerHTML = html; }
    mSel.value = model;
    const effs = effortsFor(info, t.kind, model);
    const eff = effs.includes(effort) ? effort : "";
    const defOwn = effs.includes(d.effort) ? d.effort : "";
    const defE = defOwn || (effs.includes(info.default_effort) ? info.default_effort : "") || "";
    let ehtml = `<option value="" data-short="${esc(tx("effort.chipPrefix", "思考 · {v}", { v: EFFORT_LABEL[defE] || defE || tx("common.default", "默认") }))}" data-sub="${esc(defOwn ? tx("collie.dispatchDefSub", "派活默认") : tx("collie.agentOwnSettingShort", "agent 自己的设置"))}">${esc(tx("collie.defaultWithVal", "默认（{val}）", { val: EFFORT_LABEL[defE] || defE || tx("effort.agentOwn", "agent 自己定") }))}</option>`;
    ehtml += effs.map((e) => `<option value="${esc(e)}" data-short="${esc(tx("effort.chipPrefix", "思考 · {v}", { v: EFFORT_LABEL[e] || e }))}" data-sub="${esc(e)}" ${e === eff ? "selected" : ""}>${esc(EFFORT_LABEL[e] || e)}</option>`).join("");
    if (eSel._html !== ehtml) { eSel._html = ehtml; eSel.innerHTML = ehtml; }
    eSel.value = eff && eff !== defOwn ? eff : "";
    const hideEff = effs.length === 0;
    eSel.hidden = hideEff;
    eSel.disabled = hideEff;
    if (hideEff && pickOpen === eSel) closePick();
    syncPick(mSel); syncPick(eSel);
    mSel._pick?.classList.toggle("changed", model !== d.model);
    eSel._pick?.classList.toggle("changed", !hideEff && eff !== defOwn && eff !== "");
    const pickedModelObj = list.find((m) => m.id === model);
    lastTargetEffState.hideEff = hideEff;
    lastTargetEffState.eff = eff;
    lastTargetEffState.defOwn = defOwn;
    lastTargetEffState.modelLabel = model ? dispOf(pickedModelObj || { id: model }) : "";
    updateDispatchBar();
  }
  const pick = (o) => { target = { ...(target || {}), ...o }; };
  $("#t-toggle")?.addEventListener("click", () => {
    targetExpanded = !targetExpanded;
    if (!targetExpanded) closePick();
    updateDispatchBar();
  });
  $("#t-reset")?.addEventListener("click", () => resetTargetOverride());
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && targetExpanded && !pickOpen && !document.querySelector("dialog[open]")) {
      targetExpanded = false;
      updateDispatchBar();
    }
  });
  $("#t-machine")?.addEventListener("change", (e) => { pick({ machine: e.target.value }); renderTarget(); });
  $("#t-kind")?.addEventListener("change", (e) => { pick({ kind: e.target.value, model: undefined, effort: undefined }); renderTarget(); });
  $("#t-model")?.addEventListener("change", (e) => { pick({ model: e.target.value, effort: undefined }); renderModelChips(); });
  $("#t-effort")?.addEventListener("change", (e) => { pick({ effort: e.target.value || undefined }); renderModelChips(); });
  const targetNow = () => {
    const d = targetDefault || { machine: "", kind: "claude", model: "", effort: "" };
    const t = { ...d };
    for (const [k, v] of Object.entries(target || {})) if (v !== undefined) t[k] = v;
    if (target && "kind" in target && t.kind !== d.kind) { t.model = target.model; t.effort = target.effort; }
    return t;
  };

  let replyTo = null;
  let replyToSetLatestId = "";
  let replyToHadPick = false;
  const isSuperComposerEmpty = () => {
    const inp = $("#super-input");
    const form = $("#super-composer");
    return !(inp?.value || "").trim() && !(form?._files?.length);
  };
  function resolveQuoteEntryTopic(entry) {
    if (!entry) return "";
    const direct = typeof cleanTopicText === "function" ? cleanTopicText(entry.topic) : String(entry.topic || "").trim();
    if (direct) return direct;
    if (entry.id && typeof computeReplyThreads === "function" && typeof allKnownEntries === "function") {
      const info = computeReplyThreads(allKnownEntries());
      const rootId = info?.allMsgToRoot?.get(entry.id) || "";
      const th = rootId ? info.allThreads?.get(rootId) : null;
      const thTopic = typeof cleanTopicText === "function" ? cleanTopicText(th?.topic) : String(th?.topic || "").trim();
      if (thTopic) return thTopic;
    }
    return "";
  }
  const setReply = (e, opts = {}) => {
    const mode = opts.mode === "supplement" ? "supplement" : "quote";
    const rawExcerpt = typeof opts.excerptText === "string"
      ? opts.excerptText
      : (opts.excerpt && typeof opts.text === "string" ? opts.text : "");
    const excerptText = rawExcerpt ? cleanSelectionQuoteText(rawExcerpt) : "";
    const resolvedTopic = e
      ? (typeof cleanTopicText === "function"
        ? cleanTopicText(opts.topic || resolveQuoteEntryTopic(e))
        : String(opts.topic || "").trim())
      : "";
    replyTo = e ? {
      entry: e.id,
      who: e.role === "user" ? tx("common.you", "你") : "Collie",
      text: excerptText || e.text,
      ...(excerptText ? { excerpt: true } : {}),
      ...(resolvedTopic ? { topic: resolvedTopic } : {}),
      mode,
    } : null;
    replyToSetLatestId = e ? latestPersistedEntryId() : "";
    replyToHadPick = !!(e && e.pick);
    if (e && view === "collie") {
      const sc = viewScroller("collie");
      if (sc && !isCollieNearBottom(sc)) setCollieBottomStick(false);
    }
    const box = $("#re-draft");
    if (!box) return;
    box.hidden = !e;
    box.classList?.toggle?.("is-excerpt", !!(replyTo && replyTo.excerpt));
    const topicEl = $(".re-topic", box);
    if (topicEl) {
      topicEl.textContent = resolvedTopic;
      topicEl.hidden = !resolvedTopic;
    }
    if (e) {
      const whoEl = $(".re-who", box);
      if (whoEl) whoEl.textContent = mode === "supplement" ? tx("collie.replyPrefix", "回复 ·") : replyTo.who;
      const reTEl = $(".re-t", box);
      if (reTEl) {
        if (replyTo.excerpt) {
          reTEl.textContent = formatExcerptQuotes(excerptText);
          reTEl.title = excerptText;
        } else {
          reTEl.title = "";
          if (e.role === "user" && typeof formatQuoteSnippet === "function") {
            reTEl.innerHTML = formatQuoteSnippet(e.text, e).html;
          } else {
            reTEl.textContent = reLine(e.text);
          }
        }
      }
      if (opts.focus !== false) $("#super-input")?.focus?.({ preventScroll: true });
    }
  };
  function cancelComposerReplyTarget() {
    if (!replyTo) return;
    const prev = replyTo;
    const inp = $("#super-input");
    if (prev.mode === "supplement" && inp) {
      setInlineDraft(prev.entry, inp.value);
      inp.value = "";
      grow(inp);
    }
    const sc = view === "collie" ? viewScroller("collie") : null;
    const keepSnap = prev.mode === "supplement" && sc && !isCollieNearBottom(sc)
      ? (captureEntryAnchor(sc, prev.entry) || captureColliePos(sc))
      : null;
    if (keepSnap) keepSnap.atBottom = false;
    setReply(null);
    if (prev.mode === "supplement" && view === "collie") {
      renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
    }
  }
  function reconcileStaleReplyTo(allEntries) {
    if (!replyTo?.entry) return;
    const targetId = replyTo.entry;
    if (sup.dismissed?.[targetId] || dismissedLocal.has(targetId)) {
      setReply(null);
      return;
    }
    if (replyTo.mode !== "supplement") return;
    const baseNum = entryIdNum(replyToSetLatestId);
    for (let i = (allEntries?.length || 0) - 1; i >= 0; i--) {
      const e = allEntries[i];
      if (!e) continue;
      if (e.id === targetId && !replyToHadPick && e.pick && e.pick.state !== "receded") {
        setReply(null);
        return;
      }
      if (e.role === "user" && e.id && e.re?.entry === targetId) {
        const n = entryIdNum(e.id);
        if (n > 0 && n > baseNum) {
          setReply(null);
          return;
        }
      }
    }
  }
  const reLine = (t) => plainLine(t);
  $("#re-draft button").addEventListener("click", () => cancelComposerReplyTarget());
  $("#super-input")?.addEventListener("input", () => {
    if (replyTo?.mode === "supplement" && replyTo.entry) {
      setInlineDraft(replyTo.entry, $("#super-input").value);
    }
  });
  $("#super-input")?.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && replyTo && !ev.isComposing && ev.keyCode !== 229) {
      ev.preventDefault();
      cancelComposerReplyTarget();
    }
  });
  function collapseOpenSilentAcks(exceptBtn = null) {
    const keepSlot = exceptBtn?.closest?.(".silent-ack-slot") || null;
    for (const openAck of document.querySelectorAll?.("button.silent-ack.is-revealed") || []) {
      if (openAck === exceptBtn) continue;
      openAck.classList.remove("is-revealed");
      openAck.setAttribute?.("aria-expanded", "false");
      const slot = openAck.closest?.(".silent-ack-slot");
      if (slot && slot !== keepSlot) {
        slot.classList.remove("is-revealed");
        const askBtn = slot.querySelector?.(".ack-ask-btn");
        if (askBtn) askBtn.setAttribute?.("tabindex", "-1");
      }
    }
  }
  function rerenderMsgStateViews() {
    if (view === "collie") renderSuper({ noEnterAnim: true });
    if (activeThreadRoot && typeof syncThreadDrawer === "function") syncThreadDrawer();
  }
  async function handleResendEntry(entryId) {
    const id = String(entryId || "").trim();
    const key = "resend:" + id;
    if (!id || msgActionInFlight.has(key)) return;
    msgActionInFlight.add(key);
    rerenderMsgStateViews();
    try {
      const res = await api("/api/super/resend", { body: { entry_id: id } });
      if (!sup.msg_states || typeof sup.msg_states !== "object") sup.msg_states = {};
      if (res?.state === "queued" || res?.state === "processing") {
        sup.msg_states[id] = {
          state: res.state,
          reason: res.state === "queued" && sup.paused ? "paused" : "",
          since: new Date().toISOString(),
        };
      } else {
        sup.msg_states[id] = {
          state: "queued",
          reason: sup.paused ? "paused" : "",
          since: new Date().toISOString(),
        };
      }
      syncMsgStateTracking(sup, true);
      if (!res?.already_active) {
        toast(tx("collie.msgState.resentToast", "已重新送入队列"));
      }
    } catch (err) {
      toast(err?.message || tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn");
    } finally {
      msgActionInFlight.delete(key);
      rerenderMsgStateViews();
    }
  }
  async function handleAskReplyEntry(entryId) {
    const id = String(entryId || "").trim();
    const key = "ask:" + id;
    if (!id || msgActionInFlight.has(key)) return;
    msgActionInFlight.add(key);
    rerenderMsgStateViews();
    try {
      const res = await api("/api/super/ask-reply", { body: { entry_id: id } });
      for (const e of sup.entries || []) {
        if (e && e.id === id) { e.silent_ack = false; break; }
      }
      if (!sup.msg_states || typeof sup.msg_states !== "object") sup.msg_states = {};
      sup.msg_states[id] = {
        state: res?.state === "processing" ? "processing" : "queued",
        reason: sup.paused ? "paused" : "",
        since: new Date().toISOString(),
      };
      syncMsgStateTracking(sup, true);
      if (!res?.already_active) {
        toast(tx("collie.silentAck.askReplyToast", "已提醒 Collie 回复这条消息"));
      }
    } catch (err) {
      toast(err?.message || tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn");
    } finally {
      msgActionInFlight.delete(key);
      rerenderMsgStateViews();
    }
  }
  async function handleResumeDelivery() {
    if (msgResumeInFlight) return;
    msgResumeInFlight = true;
    rerenderMsgStateViews();
    try {
      const fetched = typeof fetchSettingsCached === "function"
        ? await fetchSettingsCached().catch(() => null)
        : null;
      const cur = (fetched && fetched.settings) || {};
      const res = await api("/api/super/settings", { body: { settings: { ...cur, paused: false } } });
      if (typeof cacheSettingsData === "function") cacheSettingsData(res, true);
      sup.paused = false;
      if (sup.msg_states && typeof sup.msg_states === "object") {
        for (const st of Object.values(sup.msg_states)) {
          if (st && st.state === "queued" && st.reason === "paused") st.reason = "";
        }
      }
      syncMsgStateTracking(sup, true);
      toast(tx("collie.resumedToast", "已恢复投递"));
    } catch (err) {
      toast(err?.message || tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn");
    } finally {
      msgResumeInFlight = false;
      rerenderMsgStateViews();
    }
  }
  document.addEventListener("click", (ev) => {
    const resendBtn = ev.target?.closest?.("button[data-msg-resend]");
    if (resendBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      collapseOpenSilentAcks();
      const targetId = resendBtn.dataset?.msgResend || resendBtn.getAttribute?.("data-msg-resend") || "";
      if (targetId) handleResendEntry(targetId);
      return;
    }
    const resumeBtn = ev.target?.closest?.("button[data-msg-resume]");
    if (resumeBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      collapseOpenSilentAcks();
      handleResumeDelivery();
      return;
    }
    const askBtn = ev.target?.closest?.("button[data-msg-ask-reply]");
    if (askBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      collapseOpenSilentAcks();
      const targetId = askBtn.dataset?.msgAskReply || askBtn.getAttribute?.("data-msg-ask-reply") || "";
      if (targetId) handleAskReplyEntry(targetId);
      return;
    }
    const ackBtn = ev.target?.closest?.("button.silent-ack");
    if (ackBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      const on = ackBtn.classList.toggle("is-revealed");
      ackBtn.setAttribute?.("aria-expanded", on ? "true" : "false");
      const slot = ackBtn.closest?.(".silent-ack-slot");
      if (slot) {
        slot.classList.remove("is-dismissed-focus");
        slot.classList.toggle("is-dismissed-hover", !on);
        slot.classList.toggle("is-revealed", on);
        const slotAsk = slot.querySelector?.(".ack-ask-btn");
        if (slotAsk) slotAsk.setAttribute?.("tabindex", on ? "0" : "-1");
        if (on) alignMineAckPop(slot);
      }
      collapseOpenSilentAcks(ackBtn);
      return;
    }
    if (ev.target?.closest?.(".mine-ack-pop")) {
      return;
    }
    collapseOpenSilentAcks();
    const b = ev.target?.closest?.(".re-btn[data-re]");
    if (!b) return;
    const threadBox = $("#super-thread");
    if (threadBox && typeof threadBox.contains === "function" && !threadBox.contains(b) && !b.closest?.("#super-thread")) return;
    ev.preventDefault();
    ev.stopPropagation();
    const e = findChatEntryById(b.dataset.re);
    if (e) {
      if (replyTo?.mode === "supplement" && replyTo.entry !== e.id) {
        const inp = $("#super-input");
        if (inp) {
          setInlineDraft(replyTo.entry, inp.value);
          inp.value = "";
          grow(inp);
        }
      }
      setReply(e, { mode: "quote" });
    }
  });
  document.addEventListener("pointerdown", (ev) => {
    if (ev.target?.closest?.("button.silent-ack, .ack-ask-btn")) return;
    const openAcks = document.querySelectorAll?.("button.silent-ack.is-revealed") || [];
    if (openAcks.length) collapseOpenSilentAcks();
  });
  document.addEventListener("pointerover", (ev) => {
    const btn = ev.target?.closest?.("button.silent-ack");
    if (!btn) return;
    const slot = btn.closest?.(".silent-ack-slot.is-corner-paw.has-ask-reply, .silent-ack-slot.is-corner-paw.has-reaction, .silent-ack-slot.is-td-inline.has-ask-reply, .silent-ack-slot.is-td-inline.has-reaction, .silent-ack-slot.is-receipt-react.has-reaction");
    if (!slot) return;
    if (!ev.relatedTarget || typeof btn.contains !== "function" || !btn.contains(ev.relatedTarget)) {
      slot.classList?.remove?.("is-dismissed-hover");
    }
    alignMineAckPop(slot);
  });
  document.addEventListener("pointerout", (ev) => {
    const btn = ev.target?.closest?.("button.silent-ack");
    if (!btn) return;
    const slot = btn.closest?.(".silent-ack-slot.is-dismissed-hover");
    if (!slot) return;
    if (ev.relatedTarget && typeof btn.contains === "function" && btn.contains(ev.relatedTarget)) return;
    slot.classList?.remove?.("is-dismissed-hover");
  });
  document.addEventListener("focusin", (ev) => {
    const btn = ev.target?.closest?.("button.silent-ack, .ack-ask-btn");
    if (!btn) return;
    const slot = btn.closest?.(".silent-ack-slot.is-corner-paw.has-ask-reply, .silent-ack-slot.is-corner-paw.has-reaction, .silent-ack-slot.is-td-inline.has-ask-reply, .silent-ack-slot.is-td-inline.has-reaction, .silent-ack-slot.is-receipt-react.has-reaction");
    if (!slot) return;
    slot.classList?.remove?.("is-dismissed-focus");
    alignMineAckPop(slot);
  });
  document.addEventListener("focusout", (ev) => {
    const slot = ev.target?.closest?.(".silent-ack-slot.is-dismissed-focus");
    if (!slot) return;
    if (ev.relatedTarget && typeof slot.contains === "function" && slot.contains(ev.relatedTarget)) return;
    slot.classList?.remove?.("is-dismissed-focus");
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key !== "Escape" || ev.isComposing || ev.keyCode === 229) return;
    const openAcks = document.querySelectorAll?.("button.silent-ack.is-revealed") || [];
    if (openAcks.length) collapseOpenSilentAcks();
    for (const hovered of document.querySelectorAll?.(".silent-ack-slot.is-corner-paw:hover, .silent-ack-slot.is-td-inline:hover, .silent-ack-slot.is-receipt-react:hover") || []) {
      hovered.classList?.add?.("is-dismissed-hover");
    }
    const focusedSlot = document.activeElement?.closest?.(".silent-ack-slot.is-corner-paw, .silent-ack-slot.is-td-inline, .silent-ack-slot.is-receipt-react");
    if (focusedSlot) focusedSlot.classList?.add?.("is-dismissed-focus");
  });

  const newClientMsgID = () => (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function")
    ? crypto.randomUUID()
    : `c-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;

  let lastWebSayAt = 0;
  let superTypingSentActive = false;
  let superTypingLastPingAt = 0;
  let superTypingIdleTimer = 0;
  let superTypingUploadTimer = 0;
  function hasActiveSuperUpload() {
    for (const f of [$("#super-composer"), $("#td-composer")]) {
      if ((f?._files || []).some((x) => x && !x.removed && (x.uploading || (!x.path && !x.err)))) return true;
    }
    for (const list of inlineDecisionFiles.values()) {
      if ((list || []).some((x) => x && !x.removed && (x.uploading || (!x.path && !x.err)))) return true;
    }
    return false;
  }
  function withinWebCoalesceWindow(now = Date.now()) {
    if (lastWebSayAt > 0 && now - lastWebSayAt <= 8500) return true;
    const list = sup.entries;
    if (!list?.length) return false;
    const last = list[list.length - 1];
    if (!last || last.role !== "user" || last.channel || !last.at) return false;
    const ts = Date.parse(last.at);
    return Number.isFinite(ts) && now - ts >= 0 && now - ts <= 8500;
  }
  function postSuperTyping(active, uploading = false) {
    if (isLoginVisible() || !booted || cachePreAuth) return;
    superTypingSentActive = active;
    if (active) superTypingLastPingAt = Date.now();
    api("/api/super/typing", {
      body: uploading ? { active: true, uploading: true } : { active },
      priority: "low",
      keepalive: !active,
      timeout: 3000,
    }).catch(() => {});
  }
  function clearSuperTyping(sendStop = false) {
    if (superTypingIdleTimer) { clearTimeout(superTypingIdleTimer); superTypingIdleTimer = 0; }
    if (superTypingUploadTimer) { clearTimeout(superTypingUploadTimer); superTypingUploadTimer = 0; }
    if (sendStop && superTypingSentActive) postSuperTyping(false);
    else superTypingSentActive = false;
  }
  function pulseSuperTyping(opts = {}) {
    const uploading = !!opts.uploading || hasActiveSuperUpload();
    const hasDraft = !!opts.hasDraft;
    const now = Date.now();
    if (!withinWebCoalesceWindow(now) || (!hasDraft && !uploading)) {
      if (superTypingSentActive) clearSuperTyping(true);
      return;
    }
    if (!superTypingSentActive || now - superTypingLastPingAt >= 1100) {
      postSuperTyping(true, uploading);
    }
    if (superTypingIdleTimer) { clearTimeout(superTypingIdleTimer); superTypingIdleTimer = 0; }
    if (superTypingUploadTimer) { clearTimeout(superTypingUploadTimer); superTypingUploadTimer = 0; }
    if (uploading) {
      superTypingUploadTimer = setTimeout(() => {
        superTypingUploadTimer = 0;
        pulseSuperTyping({ hasDraft: !!($("#super-input")?.value?.trim() || $("#td-input")?.value?.trim()), uploading: hasActiveSuperUpload() });
      }, 1150);
    } else {
      superTypingIdleTimer = setTimeout(() => {
        superTypingIdleTimer = 0;
        if (!hasActiveSuperUpload()) clearSuperTyping(true);
      }, 1050);
    }
  }

  async function sendSuper(text, re, restoreRe, clientMsgID = newClientMsgID(), opts = {}) {
    const isPick = !!opts.pick;
    if (!isPick) lastWebSayAt = Date.now();
    clearSuperTyping(false);
    const excerptText = re?.excerpt ? cleanSelectionQuoteText(re.text || "") : "";
    const normRe = re?.entry
      ? {
        entry: String(re.entry),
        who: re.who || "Collie",
        text: excerptText || re.text || "",
        ...(excerptText ? { excerpt: true } : {}),
      }
      : null;
    const effTopic = typeof cleanTopicText === "function"
      ? cleanTopicText(opts.topic || re?.topic || "")
      : String(opts.topic || re?.topic || "").trim();
    const isInPlace = !isPick && !!opts.inPlace && !!normRe?.entry;
    const scrollBottom = (isPick || isInPlace) ? !!opts.scrollBottom : opts.scrollBottom !== false;
    const scBefore = scrollBottom && view === "collie" ? viewScroller("collie") : null;
    const unreadBefore = (scrollBottom || !!skippedUnreadReturn) ? computeUnreadInfo(liveChatEntries(), readCursorId) : { firstUnreadId: "", count: 0 };
    const wasOffBottomWithUnread = scrollBottom && view === "collie" && unreadBefore.count > 0 && (
      !!anchorWin || (!!scBefore && scBefore.clientHeight > 0 && !isCollieNearBottom(scBefore))
    );
    const hasActiveSkipped = !!(skippedUnreadReturn && unreadBefore.count > 0);
    const preserveSkippedUnread = scrollBottom && (hasActiveSkipped || wasOffBottomWithUnread);
    const shouldCommitRead = (preserveSkippedUnread || hasActiveSkipped) ? false : (scrollBottom || !!opts.commitRead);
    const keepRestore = !scrollBottom && opts.restore && !opts.restore.atBottom ? opts.restore : null;
    if (wasOffBottomWithUnread && !skippedUnreadReturn) {
      const fromAnchorWin = !!anchorWin;
      const cap = scBefore ? captureCollieAnchor(scBefore) : null;
      const firstN = entryIdNum(unreadBefore.firstUnreadId);
      const curReadN = entryIdNum(readCursorId);
      const capN = entryIdNum(cap?.anchorId);
      const capInUnread = !!(cap?.anchorId && (
        (firstN > 0 && capN >= firstN)
        || (fromAnchorWin && curReadN > 0 && capN > curReadN)
      ));
      const anchorId = capInUnread ? cap.anchorId : unreadBefore.firstUnreadId;
      const anchorOffset = capInUnread && typeof cap.anchorOffset === "number" && Number.isFinite(cap.anchorOffset)
        ? cap.anchorOffset
        : UNREAD_TOP_PAD;
      const unreadFirstId = (capInUnread && firstN > 0 && capN < firstN)
        ? cap.anchorId
        : unreadBefore.firstUnreadId;
      if (anchorId) {
        skippedUnreadReturn = {
          anchorId,
          anchorOffset,
          unreadFirstId: unreadFirstId || anchorId,
          fromAnchorWin,
          returning: false,
        };
      }
    }
    const t = targetNow(), ov = targetOverrideFlags(), p = ov.any ? (target || {}) : {};
    const { model, effort } = modelNow(t);
    let mine = null;
    if (!isPick) {
      mine = {
        id: "",
        _localId: "_p" + (++pendingSaySeq),
        client_msg_id: clientMsgID,
        _afterNum: entryIdNum(latestPersistedEntryId()),
        role: "user",
        text,
        at: new Date().toISOString(),
        pending: true,
        ...(isInPlace ? { in_place: true } : {}),
        ...(effTopic ? { topic: effTopic } : {}),
        re: normRe,
      };
      pendingSays.push(mine);
    }
    noteUserActive();
    const localSendTok = beginSuperLocalSend({ isPick });
    if (scrollBottom) {
      if (anchorWin) exitAnchorWindowToTail();
      if (isKbFlipActive()) clearKbFlip({ flushVH: true });
      pendingUnreadAnchorOnVisible = false;
      pendingResumeAnchor = false;
      clearScrollReadTimer();
      if (skippedUnreadReturn?.returning) {
        jumpSeq++;
        skippedUnreadReturn.returning = false;
      }
      if (preserveSkippedUnread && pendingReadDeferCursor) cancelPendingChatRead();
      cancelActiveJump();
      ScrollController.cancelUnreadAnchor({ clearAllRestore: true });
      unreadAnchorApplied = true;
      clearUpdateReloadPassiveReadPause();
      if (!preserveSkippedUnread) {
        sessionUnreadMarkerId = "";
        preservedUpdateUnreadMarkerId = "";
        skippedUnreadReturn = null;
      } else if (!sessionUnreadMarkerId && unreadBefore.firstUnreadId) {
        sessionUnreadMarkerId = unreadBefore.firstUnreadId;
      }
    } else if (keepRestore) {
      ScrollController.releaseBottomStick();
    }
    if (shouldCommitRead) {
      const latestBeforeSend = latestPersistedEntryId();
      if (latestBeforeSend) commitChatRead(latestBeforeSend, { immediate: false });
    }
    const deferMobileSide = narrow() && view === "collie" && !!document.body?.classList?.contains("show-main");
    syncAnimPowerState();
    renderSuper({ scrollBottom, ...(keepRestore ? { restore: keepRestore } : {}) });
    if (scrollBottom && skippedUnreadReturn && view === "collie") {
      const scAfter = viewScroller("collie");
      const boxAfter = $("#super-thread");
      const firstEl = (scAfter && boxAfter) ? findUnreadRowEl(boxAfter, skippedUnreadReturn.unreadFirstId) : null;
      if (firstEl && typeof scAfter.getBoundingClientRect === "function" && typeof firstEl.getBoundingClientRect === "function") {
        const sr = scAfter.getBoundingClientRect();
        const er = firstEl.getBoundingClientRect();
        const maxTop = Math.max(0, scAfter.scrollHeight - scAfter.clientHeight);
        const effST = Math.min(scAfter.scrollTop, maxTop);
        const visTop = scAfter.scrollTop + (er.top - sr.top) - effST;
        if (visTop >= 0) {
          skippedUnreadReturn = null;
          updateSuperJump();
          maybeScheduleReadAtBottom({ fromUserAction: true });
        }
      }
    }
    if (deferMobileSide) scheduleLiveUpdates(LIVE_SIDE);
    else renderSide();
    let r;
    try {
      const needEffort = ("effort" in p || "kind" in p) && !!effort;
      const info = needEffort ? await modelsFor(t.kind, t.machine) : null;
      const sendEffort = needEffort ? (effortsFor(info, t.kind, model).includes(effort) ? effort : "") : "";
      const payload = {
        text,
        re: normRe?.entry || "",
        ...(opts.replyTo ? { reply_to: String(opts.replyTo) } : {}),
        ...(normRe?.excerpt && normRe.text ? { quote_text: normRe.text } : {}),
        ...(effTopic ? { topic: effTopic } : {}),
        client_msg_id: clientMsgID,
        machine: "machine" in p ? (t.machine || "local") : "",
        kind: "kind" in p ? t.kind : "",
        model: "model" in p || "kind" in p ? model : "",
        effort: "effort" in p || "kind" in p ? sendEffort : "",
      };
      if (isPick) payload.pick = true;
      if (isInPlace) payload.in_place = true;
      r = await api("/api/super/say", { body: payload });
      if (!isPick && hasActiveSuperUpload()) pulseSuperTyping({ uploading: true });
    } catch (err) {
      cancelSuperLocalSend(localSendTok);
      if (mine) {
        const idx = pendingSays.indexOf(mine);
        if (idx >= 0) pendingSays.splice(idx, 1);
      }
      if (restoreRe && normRe && !replyTo) {
        setReply(findChatEntryById(normRe.entry), {
          focus: false,
          mode: re?.mode,
          ...(normRe.excerpt ? { excerptText: normRe.text } : {}),
          ...(effTopic ? { topic: effTopic } : {}),
        });
      }
      opts.onRollback?.();
      const errSc = !scrollBottom && view === "collie" ? viewScroller("collie") : null;
      const errRestore = errSc && !isCollieNearBottom(errSc)
        ? (captureEntryAnchor(errSc, normRe?.entry || "") || captureColliePos(errSc))
        : null;
      if (errRestore) errRestore.atBottom = false;
      syncAnimPowerState();
      renderSide();
      renderSuper(errRestore ? { restore: errRestore } : undefined);
      throw err;
    }
    if (r?.switched && !r?.requeued) cancelSuperLocalSend(localSendTok);
    else ackSuperLocalSend(localSendTok, r?.entry || "");
    if (mine) {
      mine.id = r?.entry || mine.id || "";
      if (mine.id) rememberPromotedPending(mine.id, mine._localId);
      mine.pending = false;
      if (mine.id && shouldCommitRead) commitChatRead(mine.id, { immediate: true });
      const idx = pendingSays.indexOf(mine);
      if (idx >= 0 && (!mine.id || sup.entries.some((e) => e.id === mine.id))) {
        pendingSays.splice(idx, 1);
        renderSuper();
        if (narrow() && view === "collie" && !!document.body?.classList?.contains("show-main")) {
          scheduleLiveUpdates(LIVE_SIDE);
        } else {
          renderSide();
        }
      } else if (isInPlace) {
        renderSuper();
      }
    } else if (r?.entry && shouldCommitRead) {
      commitChatRead(r.entry, { immediate: true });
    }
    if (!sup.router?.alive && (view !== "collie" || anchorWin || isDesktopThreadSideBySide() || activeThreadRoot)) {
      toast(tx("collie.waking", "正在唤醒 Collie…"));
    }
  }

  function ensureInlineCardVisible(sc, entryId, opts = {}) {
    if (!sc || !entryId || sc.clientHeight <= 0) return;
    const inDrawer = !!opts.inDrawer;
    const card = inlineScope(inDrawer)?.querySelector?.(`[data-inline-box="${CSS.escape(entryId)}"]`);
    if (!card || card.hidden || typeof card.getBoundingClientRect !== "function" || typeof sc.getBoundingClientRect !== "function") return;
    const sr = sc.getBoundingClientRect(), cr = card.getBoundingClientRect();
    if (sr.height <= 0) return;
    let bottomPad = 18;
    if (!inDrawer) {
      const jump = $("#super-jump");
      if (jump && !jump.hidden && typeof jump.getBoundingClientRect === "function") {
        const jr = jump.getBoundingClientRect();
        if (jr.height > 0 && jr.top < sr.bottom) bottomPad = Math.max(bottomPad, Math.ceil(sr.bottom - jr.top) + 12);
      }
    }
    const delta = cr.bottom > sr.bottom - bottomPad ? cr.bottom - (sr.bottom - bottomPad) : cr.top < sr.top + 14 ? cr.top - (sr.top + 14) : 0;
    if (Math.abs(delta) < 2) return;
    const maxTop = Math.max(0, sc.scrollHeight - sc.clientHeight);
    const want = Math.max(0, Math.min(maxTop, sc.scrollTop + delta));
    if (Math.abs(want - sc.scrollTop) < 2) return;
    if (!inDrawer) {
      ScrollController.cancelSuperRAF();
      if (want < maxTop - AT_BOTTOM_PX) ScrollController.releaseBottomStick();
      if (opts.instant) { markProgrammaticScroll(240); sc.scrollTop = want; updateSuperJump(); }
      else smartScrollCollie(sc, want, { markMs: 280 });
    } else if (opts.instant || prefersReducedMotion() || typeof sc.scrollTo !== "function") sc.scrollTop = want;
    else sc.scrollTo({ top: want, behavior: "smooth" });
  }
  function closeInlineDecision(id, opts = {}) {
    if (!id || openInlineDecisionId !== id) return;
    const sc = !opts.inDrawer && view === "collie" ? viewScroller("collie") : null;
    const keepSnap = sc && !isCollieNearBottom(sc)
      ? (captureEntryAnchor(sc, id) || captureColliePos(sc))
      : null;
    if (keepSnap) keepSnap.atBottom = false;
    openInlineDecisionId = null;
    lastInlineFocusMeta = null;
    renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
    if (activeThreadRoot) syncThreadDrawer();
    if (opts.restoreFocus) {
      const scope = opts.inDrawer ? $("#td-list") : $("#super-thread");
      scope?.querySelector?.(`[data-toggle-inline="${CSS.escape(id)}"]`)?.focus?.({ preventScroll: true });
    }
  }

  const busyReplyOpts = new Set();
  async function submitInlineDecision(id, rawText, opts = {}) {
    const rawTrim = String(rawText || "").trim();
    const curFiles = getInlineFiles(id);
    if (!id || (!rawTrim && !curFiles.length) || busyReplyOpts.has(id)) return;
    if (curFiles.some((f) => f.err)) {
      toast(fileErrHint(curFiles), "attn");
      return;
    }
    if (!rawTrim && curFiles.some((f) => f.uploading || (!f.path && !f.err))) {
      toast(tx("up.waitUploading", "附件还在上传中，请稍候完成再发送"), "attn");
      return;
    }
    busyReplyOpts.add(id);
    const takenFiles = curFiles.slice();
    inlineDecisionFiles.delete(id);
    let text = rawTrim;
    if (takenFiles.length) {
      try {
        text = takenFiles.every((f) => f.path && !f.uploading && !f.err)
          ? formatWithFiles(takenFiles, rawTrim)
          : await withFiles(takenFiles, rawTrim);
        seedUploadedThumbs(takenFiles);
      } catch (err) {
        inlineDecisionFiles.set(id, takenFiles);
        syncInlineFilesDom(id);
        busyReplyOpts.delete(id);
        toast(err.message, "attn");
        return;
      }
    }
    const prevDraft = getInlineDraft(id);
    inlineDecisionDrafts.delete(id);
    if (openInlineDecisionId === id) openInlineDecisionId = null;
    if (lastInlineFocusMeta?.id === id) lastInlineFocusMeta = null;
    if (replyTo?.mode === "supplement" && (replyTo.entry === id || isSuperComposerEmpty())) setReply(null);
    const e = findChatEntryById(id);
    const sc = viewScroller("collie");
    const nearBot = !anchorWin && isCollieNearBottom(sc);
    const isInPlace = !nearBot;
    const shouldCommitRead = nearBot || (!!opts.inDrawer && computeUnreadInfo().count === 0);
    let keepSnap = null;
    if (!opts.inDrawer && !nearBot) {
      keepSnap = ScrollController.captureInPlaceSnap(sc, id);
    }
    pickedReplyOpts.set(id, { state: "custom", text, at: new Date().toISOString(), sending: true, inPlace: isInPlace });
    markDecisionJustSettled(id);
    markTopicReadByEntryId(id, allKnownEntries(), { wholeTopic: true, skipRender: true, skipMainSync: true });
    try {
      await sendSuper(
        text,
        e ? { entry: e.id, who: "Collie", text: e.text } : { entry: id, who: "Collie", text: "" },
        false,
        undefined,
        {
          inPlace: isInPlace,
          scrollBottom: nearBot && !opts.inDrawer,
          commitRead: shouldCommitRead,
          restore: keepSnap,
          onRollback: () => {
            pickedReplyOpts.delete(id);
            justSettledDecisions.delete(id);
            receiptAnimSeen.delete(id);
            setInlineDraft(id, prevDraft || rawTrim);
            if (takenFiles.length) inlineDecisionFiles.set(id, takenFiles);
          },
        },
      );
      takenFiles.forEach((f) => { if (f.thumb) { try { URL.revokeObjectURL(f.thumb); } catch {} f.thumb = ""; } f.blob = null; });
      const picked = pickedReplyOpts.get(id);
      if (picked) {
        picked.sending = false;
      }
    } catch (err) {
      pickedReplyOpts.delete(id);
      receiptAnimSeen.delete(id);
      justSettledDecisions.delete(id);
      setInlineDraft(id, prevDraft || rawTrim);
      if (takenFiles.length) {
        inlineDecisionFiles.set(id, takenFiles);
        syncInlineFilesDom(id);
      }
      toast(err.message, "attn");
    } finally {
      busyReplyOpts.delete(id);
    }
  }
  async function handleQuickOptionClick(ev, opts = {}) {
    const gotoNew = ev.target.closest("[data-superseded-goto]");
    if (gotoNew) {
      ev.preventDefault();
      const targetId = gotoNew.dataset.supersededGoto;
      if (targetId) await jumpToEntry(targetId);
      return true;
    }
    const openFileBtn = ev.target.closest("[data-open-file]");
    if (openFileBtn) {
      ev.preventDefault();
      const fromThread = (opts.inDrawer || !!openFileBtn.closest?.("#thread-drawer")) && !!activeThreadRoot;
      const ret = fromThread ? captureThreadReturnTo() : null;
      openFile(openFileBtn.dataset.openFile, ret ? { returnTo: ret } : undefined);
      return true;
    }
    const ack = ev.target.closest(".reply-ack[data-ack], .reply-ack-inline[data-ack]");
    if (ack) { ev.preventDefault(); dismissPending(ack.dataset.ack); return true; }
    const tog = ev.target.closest("[data-toggle-inline]");
    if (tog) {
      ev.preventDefault();
      const id = tog.dataset.toggleInline;
      const sc = !opts.inDrawer && view === "collie" ? viewScroller("collie") : null;
      const keepSnap = sc && !isCollieNearBottom(sc)
        ? (captureEntryAnchor(sc, id) || captureColliePos(sc))
        : null;
      if (keepSnap) keepSnap.atBottom = false;

      if (!opts.inDrawer && narrow()) {
        const inp = $("#super-input");
        if (replyTo?.entry === id && replyTo?.mode === "supplement") {
          if (inp) {
            setInlineDraft(id, inp.value);
            inp.value = "";
            grow(inp);
          }
          setReply(null);
          renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
          return true;
        }
        if (replyTo?.mode === "supplement" && replyTo.entry && inp) {
          setInlineDraft(replyTo.entry, inp.value);
        }
        const hadSupplement = replyTo?.mode === "supplement";
        openInlineDecisionId = null;
        lastInlineFocusMeta = null;
        const target = findChatEntryById(id);
        if (target) {
          setReply(target, { mode: "supplement", focus: false });
          if (inp && (hadSupplement || !inp.value.trim())) {
            inp.value = getInlineDraft(id);
            grow(inp);
          }
          renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
          if (inp) {
            inp.focus({ preventScroll: true });
            const end = inp.value.length;
            inp.setSelectionRange?.(end, end);
          }
        }
        return true;
      }

      if (replyTo?.mode === "supplement") {
        const inp = $("#super-input");
        if (inp) {
          setInlineDraft(replyTo.entry, inp.value);
          inp.value = "";
          grow(inp);
        }
        setReply(null);
      }
      openInlineDecisionId = openInlineDecisionId === id ? null : id;
      if (!openInlineDecisionId) lastInlineFocusMeta = null;
      renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
      if (activeThreadRoot) syncThreadDrawer();
      if (openInlineDecisionId) {
        const targetId = openInlineDecisionId, inDrawer = !!opts.inDrawer, targetSc = inlineScroller(inDrawer);
        focusInlineDecisionInput(targetId, { inDrawer });
        const post = () => {
          if (openInlineDecisionId !== targetId) return;
          if (!isInlineInputEl(document.activeElement) && isVoidInlineFocus(document.activeElement, targetSc)) {
            focusInlineDecisionInput(targetId, { inDrawer });
          }
          if (targetSc) ensureInlineCardVisible(targetSc, targetId, { inDrawer });
        };
        if (typeof requestAnimationFrame === "function") requestAnimationFrame(post);
        else post();
      }
      return true;
    }
    const cancel = ev.target.closest("[data-inline-cancel]");
    if (cancel) {
      ev.preventDefault();
      closeInlineDecision(cancel.dataset.inlineCancel, { inDrawer: !!opts.inDrawer, restoreFocus: true });
      return true;
    }
    const rmFileBtn = ev.target.closest("[data-inline-file-rm]");
    if (rmFileBtn) {
      ev.preventDefault();
      const entryId = rmFileBtn.dataset.inlineFileEntry || rmFileBtn.closest?.("[data-inline-box]")?.dataset?.inlineBox || "";
      const idx = +rmFileBtn.dataset.inlineFileRm;
      const list = getInlineFiles(entryId);
      if (entryId && idx >= 0 && idx < list.length) {
        const [f] = list.splice(idx, 1);
        if (f) {
          f.removed = true;
          try { f.abort?.abort(); } catch {}
          if (f.thumb) { try { URL.revokeObjectURL(f.thumb); } catch {} f.thumb = ""; }
          f.blob = null;
        }
        if (!list.length) inlineDecisionFiles.delete(entryId);
        syncInlineFilesDom(entryId);
      }
      return true;
    }
    const attachBtn = ev.target.closest("[data-inline-attach]");
    if (attachBtn) {
      ev.preventDefault();
      const entryId = attachBtn.dataset.inlineAttach;
      if (entryId) openInlineFilePicker(entryId);
      return true;
    }
    const sendBtn = ev.target.closest("[data-inline-send]");
    if (sendBtn) {
      ev.preventDefault();
      const id = sendBtn.dataset.inlineSend;
      const box = sendBtn.closest("[data-inline-box]");
      const inp = box?.querySelector?.("[data-inline-input]");
      if (inp?.value?.trim() || getInlineFiles(id).length) await submitInlineDecision(id, inp?.value || "", opts);
      return true;
    }
    const b = ev.target.closest(".reply-opt[data-opt]");
    if (!b) return false;
    const grp = b.closest(".reply-opts[data-entry]");
    const id = grp?.dataset.entry;
    if (!grp || !id || grp.dataset.busy || busyReplyOpts.has(id)) return true;
    busyReplyOpts.add(id);
    grp.dataset.busy = "1";
    grp.querySelectorAll("button").forEach((x) => { x.disabled = true; });
    const text = b.dataset.opt;
    inlineDecisionDrafts.delete(id);
    if (openInlineDecisionId === id) openInlineDecisionId = null;
    if (lastInlineFocusMeta?.id === id) lastInlineFocusMeta = null;
    if (replyTo?.mode === "supplement" && (replyTo.entry === id || isSuperComposerEmpty())) setReply(null);
    const canPlayOptSettle = !prefersReducedMotion() && !document.hidden
      && typeof grp.getAnimations === "function" && !!grp.classList && !!b.classList;
    if (canPlayOptSettle) {
      b.classList.add("is-chosen");
      grp.classList.add("is-settling");
      await new Promise((r) => setTimeout(r, 80));
    }
    const e = findChatEntryById(id);
    const sc = viewScroller("collie");
    const nearBot = !anchorWin && isCollieNearBottom(sc);
    const shouldCommitRead = nearBot || (!!opts.inDrawer && computeUnreadInfo().count === 0);
    let keepSnap = null;
    if (!opts.inDrawer && !nearBot) {
      keepSnap = ScrollController.captureInPlaceSnap(sc, id);
    }
    pickedReplyOpts.set(id, { state: "picked", text, at: new Date().toISOString(), sending: true });
    markDecisionJustSettled(id);
    markTopicReadByEntryId(id, allKnownEntries(), { wholeTopic: true, skipRender: true, skipMainSync: true });
    const switchIdxRaw = b.dataset.switchOptIdx;
    if (switchIdxRaw !== undefined && switchIdxRaw !== "") {
      const switchIdx = Number(switchIdxRaw);
      renderSuper({ force: true });
      try {
        const res = await api("/api/super/router/recover", {
          method: "POST",
          body: { entry_id: id, option_index: switchIdx },
        });
        const picked = pickedReplyOpts.get(id);
        if (picked) picked.sending = false;
        chpEnginesLoaded = false;
        chpModelsInfo = null;
        chpModelsKind = "";
        chpPopSig = "";
        if (res && res.settings && typeof res.settings === "object") {
          chpSyncSettingsBase(res.settings, sup.router);
        }
        if (sup.router && res && res.kind) {
          sup.router.kind = chpKindKey(res.kind);
          sup.router.quota_kind = "";
          sup.router.model = res.model || "";
          sup.router.fallback_active = false;
          sup.router.error = null;
        }
        renderCollieHead();
        renderCollieHeadPop();
        renderRouterPendingBars();
        syncQuotaContext();
        const targetDisp = (res && res.target) || (curLang() === "en" ? locEv(text) : text);
        toast(tx("collie.quotaSwitchOk", "已切至 {target}，正在继续处理刚才的消息", { target: targetDisp }));
        api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
      } catch (err) {
        pickedReplyOpts.delete(id);
        justSettledDecisions.delete(id);
        receiptAnimSeen.delete(id);
        b.classList?.remove("is-chosen");
        grp.classList?.remove("is-settling");
        delete grp.dataset.busy;
        grp.querySelectorAll("button").forEach((x) => { x.disabled = false; });
        toast(err?.message || tx("collie.quotaSwitchFailed", "切换失败，请稍后重试"), "attn");
      } finally {
        busyReplyOpts.delete(id);
      }
      return true;
    }
    try {
      await sendSuper(
        text,
        e ? { entry: e.id, who: "Collie", text: e.text } : { entry: id, who: "Collie", text: "" },
        false,
        undefined,
        {
          pick: true,
          scrollBottom: nearBot && !opts.inDrawer,
          commitRead: shouldCommitRead,
          restore: keepSnap,
          onRollback: () => {
            pickedReplyOpts.delete(id);
            justSettledDecisions.delete(id);
            receiptAnimSeen.delete(id);
          },
        },
      );
      const picked = pickedReplyOpts.get(id);
      if (picked) {
        picked.sending = false;
      }
    } catch (err) {
      pickedReplyOpts.delete(id);
      justSettledDecisions.delete(id);
      receiptAnimSeen.delete(id);
      b.classList?.remove("is-chosen");
      grp.classList?.remove("is-settling");
      delete grp.dataset.busy;
      grp.querySelectorAll("button").forEach((x) => { x.disabled = false; });
      toast(err.message, "attn");
    } finally {
      busyReplyOpts.delete(id);
    }
    return true;
  }
  $("#super-thread").addEventListener("click", (ev) => { handleQuickOptionClick(ev); });
  let inlineFilePickerEl = null;
  let inlineFilePickerTargetId = "";
  function openInlineFilePicker(entryId) {
    if (!entryId || typeof document.createElement !== "function") return;
    inlineFilePickerTargetId = entryId;
    if (!inlineFilePickerEl) {
      inlineFilePickerEl = document.createElement("input");
      inlineFilePickerEl.type = "file";
      inlineFilePickerEl.multiple = true;
      inlineFilePickerEl.className = "file-picker-input";
      inlineFilePickerEl.tabIndex = -1;
      inlineFilePickerEl.addEventListener("change", () => {
        const tid = inlineFilePickerTargetId;
        const picked = [...(inlineFilePickerEl.files || [])];
        inlineFilePickerEl.value = "";
        if (document.activeElement === inlineFilePickerEl) inlineFilePickerEl.blur?.();
        if (tid && picked.length) addInlineFileEntries(tid, picked.map((file) => ({ candidates: [{ file }] })), "pick");
        reconcileMobileViewportAfterReturn({ afterExternalReturn: true });
      });
      inlineFilePickerEl.addEventListener("cancel", () => {
        if (document.activeElement === inlineFilePickerEl) inlineFilePickerEl.blur?.();
        reconcileMobileViewportAfterReturn({ afterExternalReturn: true });
      });
      document.body?.appendChild?.(inlineFilePickerEl);
    }
    try { inlineFilePickerEl.value = ""; } catch {}
    if (typeof inlineFilePickerEl.showPicker === "function") {
      try { inlineFilePickerEl.showPicker(); return; } catch {}
    }
    inlineFilePickerEl.click?.();
  }
  function addInlineFileEntries(entryId, entries, source = "paste") {
    if (!entryId || !entries?.length) return;
    let list = inlineDecisionFiles.get(entryId);
    if (!list) { list = []; inlineDecisionFiles.set(entryId, list); }
    let pasteClipReadUsed = false;
    let offlineFallbackNotified = false;
    for (const entry of entries) {
      const cands = entry.candidates || [];
      if (!cands.length) continue;
      const attempts = cands.map((c) => startReadCandidate(c, source));
      const primary = cands.find((c) => c.file && !isSyntheticClipImg(c.file))?.file || cands[0].file || cands[0].prebuilt;
      const primaryMime = guessMime(primary) || String(primary?._itemType || "").toLowerCase();
      const f = {
        id: "fi" + (++fileChipSeq),
        name: primary?.name || (isImageFile(primary) || primaryMime.startsWith("image/") ? tx("up.pastedImgPng", "粘贴的图片.png") : tx("up.file", "文件")),
        size: primary?.size || 0,
        isImage: isImageFile(primary) || primaryMime.startsWith("image/"),
        thumb: "", thumbFailed: false, blob: null, mime: primaryMime, machine: "", path: "",
        err: "", errTag: "", retryable: false, uploading: true, phase: "preparing",
        progress: 0, pct: 0, determinate: false, removed: false, abort: null,
      };
      f.done = (async () => {
        const results = await Promise.all(attempts);
        if (f.removed) return;
        const goodFile = results.filter((r) => r.ok && !r.fromHtml);
        let winner = goodFile.find((r) => !r.synthetic && r.sniffed)
          || goodFile.find((r) => r.sniffed)
          || goodFile.find((r) => !r.synthetic && !isUnpreviewableImage(r.type))
          || goodFile[0];
        const tooBig = !winner && results.some((r) => r.reason === "too-large");
        if (!winner && !tooBig && source === "paste" && f.isImage && !pasteClipReadUsed) {
          pasteClipReadUsed = true;
          winner = await readClipboardBitmapFallback(f.name);
          if (f.removed) return;
        }
        if (!winner && !tooBig) winner = results.find((r) => r.ok && r.fromHtml) || null;
        if (!winner) {
          const info = tooBig
            ? { msg: tx("up.tooBig", "文件太大了（最多 25 MB）"), tag: tx("up.tooBigTag", "过大") }
            : readFailInfo(source, f.isImage);
          f.err = info.msg; f.errTag = info.tag; f.uploading = false;
          toast(`${shortFileName(f.name)}：${f.err}`, "attn");
          syncInlineFilesDom(entryId);
          return;
        }
        f.blob = winner.blob; f.size = winner.size; f.mime = winner.type;
        f.isImage = (winner.type || "").startsWith("image/") || f.isImage;
        if (winner.synthetic && results.length > 1) f.name = swapExtForMime(f.name, winner.type);
        else if (winner.name) f.name = winner.name;
        if (f.isImage && !f.thumbFailed && !isUnpreviewableImage(f.mime)) {
          try { f.thumb = URL.createObjectURL(f.blob); } catch { f.thumb = ""; }
        }
        syncInlineFilesDom(entryId);
        let m = targetNow().machine || "";
        let fellBackFrom = "";
        if (m && !isMachineOnline(m)) {
          fellBackFrom = m;
          m = "";
        }
        const doUp = async (targetMach) => {
          f.machine = targetMach || "";
          const up = routeReq(`/api/uploads?name=${encodeURIComponent(f.name)}${targetMach ? "&machine=" + encodeURIComponent(targetMach) : ""}`);
          return {
            up,
            res: await authUpload(up, f.blob, {
              setAbort: (h) => { f.abort = h; },
              isAborted: () => !!f.removed,
              onProgress: (ev) => {
                if (f.removed) return;
                const total = ev?.lengthComputable && ev.total > 0 ? Number(ev.total) : f.size;
                if (total > 0) { f.pct = Math.min(99, Math.max(0, Math.round((Number(ev?.loaded) || 0) * 100 / total))); syncInlineFilesDom(entryId); }
              },
            }),
          };
        };
        try {
          let { up, res } = await doUp(m);
          if (f.removed) return;
          if (m && !res.ok && isOfflineMachineUploadResp(res)) {
            fellBackFrom = m;
            m = "";
            ({ up, res } = await doUp(""));
            if (f.removed) return;
          }
          const d = res.data || {};
          if (!res.ok) {
            const info = friendlyUploadError(null, res.status, d.error || res.statusText, up.hub, d);
            f.err = info.msg; f.errTag = info.tag;
            toast(`${shortFileName(f.name)}：${f.err}`, "attn");
          } else {
            f.path = d.path; f.pct = 100; f.phase = "done";
            if (f.isImage && f.path && f.blob && !thumbs.get(f.path)) {
              try { thumbs.set(f.path, URL.createObjectURL(f.blob)); } catch {}
            }
            if (fellBackFrom && !offlineFallbackNotified) {
              offlineFallbackNotified = true;
              toast(tx("up.offlineFallbackHub", "{machine} 当前离线，附件已暂存到 Hub 本机", { machine: machineOfflineLabel(fellBackFrom) }));
            }
          }
        } catch (err) {
          if (!f.removed && !err?.aborted) {
            const info = friendlyUploadError(err, 0, "", false);
            f.err = info.msg; f.errTag = info.tag;
            toast(`${shortFileName(f.name)}：${f.err}`, "attn");
          }
        } finally {
          f.abort = null; f.uploading = false;
          if (!f.removed) syncInlineFilesDom(entryId);
          pulseSuperTyping({ uploading: hasActiveSuperUpload() });
        }
      })();
      list.push(f);
    }
    syncInlineFilesDom(entryId);
    pulseSuperTyping({ uploading: true });
  }
  document.addEventListener("paste", (ev) => {
    const inp = ev.target?.closest?.("[data-inline-input]");
    if (!inp) return;
    const id = inp.dataset.inlineInput;
    if (!id) return;
    const dt = ev.clipboardData;
    const rawFiles = collectTransferFiles(dt);
    const html = dt?.getData?.("text/html") || "";
    const plain = dt?.getData?.("text/plain") || "";
    const htmlImgs = extractHtmlDataImages(html);
    if (rawFiles.length) {
      ev.preventDefault();
      addInlineFileEntries(id, buildTransferEntries(rawFiles, htmlImgs, "paste"), "paste");
      return;
    }
    if (!plain.trim() && htmlImgs.length) {
      ev.preventDefault();
      addInlineFileEntries(id, buildTransferEntries([], htmlImgs, "paste"), "paste");
      return;
    }
    if (!plain.trim() && /<img\b[^>]*\bsrc\s*=/i.test(html)) {
      ev.preventDefault();
      readClipboardBitmapFallback(tx("up.pastedImgPng", "粘贴的图片.png")).then((rec) => {
        if (rec?.ok) addInlineFileEntries(id, [{ candidates: [{ prebuilt: rec }] }], "paste");
        else toast(tx("up.pasteStaleToast", "剪贴板里的图片已失效或受限，请重新复制或直接拖入/选择文件"), "attn");
      });
      return;
    }
    const richText = extractPastedRichLinks(html, plain);
    if (richText !== null && insertPastedText(inp, richText)) {
      ev.preventDefault();
    }
  });
  document.addEventListener("submit", (ev) => {
    const form = ev.target?.closest?.("form.reply-inline[data-inline-box]");
    if (!form) return;
    ev.preventDefault();
    const id = form.dataset.inlineBox;
    const inp = form.querySelector?.("[data-inline-input]");
    if (inp?.value?.trim() || getInlineFiles(id).length) submitInlineDecision(id, inp?.value || "", { inDrawer: !!form.closest?.("#thread-drawer") });
  });
  document.addEventListener("input", (ev) => {
    const inp = ev.target?.closest?.("[data-inline-input]");
    if (!inp) return;
    const id = inp.dataset.inlineInput;
    setInlineDraft(id, inp.value);
    if (!window.CSS?.supports?.("field-sizing", "content") && inp.parentElement) {
      inp.parentElement.dataset.replicatedValue = inp.value;
    }
    const box = inp.closest("[data-inline-box]");
    if (box) {
      const prevH = typeof box._riLastH === "number" ? box._riLastH : 0;
      const curH = (typeof inp.offsetHeight === "number" && inp.offsetHeight > 0) ? inp.offsetHeight : (inp.scrollHeight || 0);
      const pill = inlinePillLayout(inp.value);
      const canSoftWrap = inp.value.length > 10 || (typeof inp.clientWidth === "number" && inp.clientWidth > 0 && inp.clientWidth < 180);
      const isMulti = pill.multi || (canSoftWrap && curH > 34);
      if (box.classList?.contains?.("is-multiline") !== isMulti) {
        box.classList?.toggle?.("is-multiline", isMulti);
      }
      if (curH > 0) box._riLastH = curH;
      const grew = (prevH > 0 && curH > prevH + 1) || (prevH === 0 && isMulti);
      if (isMulti && grew) {
        const inDrawer = !!box.closest?.("#thread-drawer");
        const sc = inDrawer ? $("#td-body") : (view === "collie" ? viewScroller("collie") : null);
        if (sc) ensureInlineCardVisible(sc, id, { inDrawer, instant: true });
      }
    }
    const btn = box?.querySelector?.("[data-inline-send]");
    if (btn) btn.disabled = !String(inp.value || "").trim() && !getInlineFiles(id).length;
    pulseSuperTyping({ hasDraft: !!String(inp.value || "").trim() });
  });
  document.addEventListener("focusin", (ev) => {
    const t = ev.target;
    if (isInlineInputEl(t)) {
      trackIME(t);
      bindCompositionGuard(t);
      const box = t.closest?.("[data-inline-box]");
      if (box && !box._riLastH && typeof t.offsetHeight === "number" && t.offsetHeight > 0) box._riLastH = t.offsetHeight;
      lastInlineFocusMeta = { id: t.dataset.inlineInput, inDrawer: !!t.closest?.("#thread-drawer"), at: performance.now() };
    } else if (lastInlineFocusMeta && !isVoidInlineFocus(t, viewScroller("collie")) && t !== $("#td-body")) {
      lastInlineFocusMeta = null;
    }
  }, true);
  document.addEventListener("pointerdown", (ev) => {
    if (lastInlineFocusMeta && !ev.target?.closest?.("[data-inline-box], [data-toggle-inline]")) lastInlineFocusMeta = null;
  }, { capture: true, passive: true });
  document.addEventListener("mousedown", (ev) => {
    const box = ev.target?.closest?.("form.reply-inline[data-inline-box]");
    if (!box) {
      if (lastInlineFocusMeta && !ev.target?.closest?.("[data-toggle-inline]")) lastInlineFocusMeta = null;
      return;
    }
    if (ev.target.closest?.("textarea, button")) return;
    const inp = box.querySelector?.("[data-inline-input]");
    if (!inp) return;
    ev.preventDefault();
    if (document.activeElement !== inp) focusInlineDecisionInput(inp.dataset.inlineInput, { inDrawer: !!box.closest?.("#thread-drawer") });
  });
  document.addEventListener("keydown", (ev) => {
    const inp = ev.target?.closest?.("[data-inline-input]");
    if (!inp) return;
    const id = inp.dataset.inlineInput;
    const ime = trackIME(inp);
    if (ev.key === "Enter" && !ev.shiftKey) {
      if (isIMEComposing(ev, ime)) return;
      if (isPostCompositionSafariEnter(ev, ime)) {
        ev.preventDefault();
        return;
      }
      const mod = ev.metaKey || ev.ctrlKey;
      if (prefs.sendKey() === "mod" ? mod : !mod) {
        ev.preventDefault();
        if (ev.repeat) return;
        if (String(inp.value || "").trim() || getInlineFiles(id).length) {
          const form = inp.closest?.("form.reply-inline");
          if (form?.requestSubmit) form.requestSubmit();
          else submitInlineDecision(id, inp.value, { inDrawer: !!inp.closest?.("#thread-drawer") });
        }
      }
    } else if (ev.key === "Escape" && !isIMEComposing(ev, ime)) {
      ev.preventDefault();
      closeInlineDecision(id, { inDrawer: !!inp.closest?.("#thread-drawer"), restoreFocus: true });
    }
  });

  bindComposer($("#super-composer"), $("#super-input"), async (text, ctx) => {
    const re = ctx?.re || null;
    const isInPlace = !!(re?.entry && !ctx?.nearBot);
    const targetEntry = re?.entry ? findChatEntryById(re.entry) : null;
    const canSettleOpt = !targetEntry?.pick || targetEntry.pick.state === "receded";
    const marksDecision = !!(targetEntry && targetEntry.role === "collie" && Array.isArray(targetEntry.options) && targetEntry.options.length && canSettleOpt && !pickedReplyOpts.has(targetEntry.id));
    if (marksDecision) {
      pickedReplyOpts.set(targetEntry.id, { state: "custom", text: String(text || "").trim(), at: new Date().toISOString(), sending: true, inPlace: isInPlace });
    }
    try {
      await sendSuper(text, re, true, undefined, {
        inPlace: isInPlace,
        scrollBottom: !isInPlace,
        commitRead: !isInPlace,
        ...(re?.topic ? { topic: re.topic } : {}),
        restore: isInPlace ? ctx?.restore : null,
        onRollback: () => {
          if (marksDecision) pickedReplyOpts.delete(targetEntry.id);
          if (re?.mode === "supplement" && re.entry) setInlineDraft(re.entry, text);
        },
      });
      if (marksDecision) {
        const picked = pickedReplyOpts.get(targetEntry.id);
        if (picked) {
          picked.sending = false;
        }
      }
    } catch (err) {
      if (marksDecision) pickedReplyOpts.delete(targetEntry.id);
      throw err;
    }
  }, () => targetNow().machine, {
    fallbackToHubOnOffline: true,
    routerTyping: true,
    beforeSend: () => {
      const re = replyTo;
      const sc = view === "collie" ? viewScroller("collie") : null;
      const nearBot = !re?.entry || (!anchorWin && isCollieNearBottom(sc));
      let keepSnap = null;
      if (re?.entry) {
        inlineDecisionDrafts.delete(re.entry);
        if (!nearBot && sc) {
          keepSnap = ScrollController.captureInPlaceSnap(sc, re.entry);
        }
      }
      setReply(null);
      return { re, nearBot, restore: keepSnap };
    },
    onError: (ctx) => {
      const re = ctx?.re;
      if (re && !replyTo) {
        setReply(findChatEntryById(re.entry), {
          focus: false,
          mode: re.mode,
          ...(re.excerpt ? { excerptText: re.text } : {}),
          ...(re.topic ? { topic: re.topic } : {}),
        });
      }
    },
  });

