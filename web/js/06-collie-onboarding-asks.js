  // ─────────────────────────────────────────────────────────────────────────
  // #t16604 Style A · centered frameless onboarding for the empty Collie chat.
  // State machine: loading → ready | pick | none | fail. Aggregate data comes
  // from the additive GET /api/super/onboarding; the fail phase also reads the
  // live sup.router.error pushed through the super snapshot/SSE. Every mutation
  // reuses the existing engine-switch / router-restart / onboarding-detect APIs.
  // Code-suffixed i18n keys are reached through the literal maps below so the
  // tx() key scanner in i18n_test.go only ever captures real dictionary keys.
  // ─────────────────────────────────────────────────────────────────────────
  const ONB_CODES = ["not_installed", "auth", "rate", "quota", "network", "launch_failed", "unknown"];
  const ONB_BADGE = {
    not_installed: { key: "collie.onb.failBadge.not_installed", zh: "引擎未安装" },
    auth: { key: "collie.onb.failBadge.auth", zh: "凭据已过期" },
    rate: { key: "collie.onb.failBadge.rate", zh: "额度暂受限" },
    quota: { key: "collie.onb.failBadge.quota", zh: "额度不足" },
    network: { key: "collie.onb.failBadge.network", zh: "网络连接异常" },
    launch_failed: { key: "collie.onb.failBadge.launch_failed", zh: "启动失败" },
    unknown: { key: "collie.onb.failBadge.unknown", zh: "启动遇到问题" },
  };
  const ONB_TITLE = {
    not_installed: { key: "collie.onb.failTitle.not_installed", zh: "没有找到可用的引擎" },
    auth: { key: "collie.onb.failTitle.auth", zh: "{engine} 登录态已过期" },
    rate: { key: "collie.onb.failTitle.rate", zh: "{engine} 当前触发频率限制" },
    quota: { key: "collie.onb.failTitle.quota", zh: "{engine} 额度已用完" },
    network: { key: "collie.onb.failTitle.network", zh: "{engine} 连接网络失败" },
    launch_failed: { key: "collie.onb.failTitle.launch_failed", zh: "{engine} 启动失败" },
    unknown: { key: "collie.onb.failTitle.unknown", zh: "{engine} 暂时无法启动" },
  };
  const ONB_HUMAN = {
    not_installed: { key: "collie.onb.failHuman.not_installed", zh: "没有在本机找到 {engine} 的可执行文件。请先安装该引擎并完成登录，或一键切换到其他已安装引擎。" },
    auth: { key: "collie.onb.failHuman.auth", zh: "当前本机登录凭据已失效，暂时无法建立对话。你可以先一键切到其他已就绪引擎，或在终端重新登录后重试。" },
    rate: { key: "collie.onb.failHuman.rate", zh: "上游接口返回了临时限流，预计几分钟后自动恢复。你可以先切到本机已就绪的其他引擎继续对话。" },
    quota: { key: "collie.onb.failHuman.quota", zh: "{engine} 账户额度或余额已用完，暂时无法发起请求。请在对应账户补充额度后重试，或切换到其他已装引擎。" },
    network: { key: "collie.onb.failHuman.network", zh: "{engine} 无法连接到网络服务，可能是网络、代理或 DNS 问题。检查网络后重试，或切换到其他已装引擎。" },
    launch_failed: { key: "collie.onb.failHuman.launch_failed", zh: "{engine} 进程启动后未能就绪。可展开技术细节查看原始诊断，或重试启动、切换其他引擎。" },
    unknown: { key: "collie.onb.failHuman.unknown", zh: "{engine} 启动时遇到未预期的问题。展开技术细节查看诊断，或重试启动、切换其他已装引擎。" },
  };
  const ONB_HINT = {
    rate: { key: "collie.onb.hint.rate", zh: "等待几分钟后点击重试。" },
    quota: { key: "collie.onb.hint.quota", zh: "在对应 CLI 账户中补充额度后重试。" },
    network: { key: "collie.onb.hint.network", zh: "检查网络或代理设置后重试。" },
    generic: { key: "collie.onb.hint.generic", zh: "查看上方诊断，或切换其他引擎。" },
  };
  // Recovery foot for the fail shell. The approved Style A prototype pins a
  // real re-login command in the <code> chip for the credential case
  // (`agy auth login` for Antigravity); other codes keep the short localized
  // action sentence. Returns { cmd } for a neutral command chip or { text }.
  function onbRetryHint(code, kind) {
    if (code === "auth") {
      const cmd = kind === "antigravity" ? "agy auth login"
        : kind === "claude" ? "claude auth login"
        : kind === "codex" ? "codex login"
        : kind === "cursor" ? "cursor-agent login"
        : "";
      if (cmd) return { cmd };
    }
    if (code === "not_installed") {
      const cli = onbCliRows().find((c) => onbWebKind(c.kind) === kind || c.id === kind);
      if (cli && cli.install_cmd) return { cmd: String(cli.install_cmd) };
    }
    const hint = ONB_HINT[code] || ONB_HINT.generic;
    return { text: tx(hint.key, hint.zh) };
  }
  const ONB_COMPOSER_PH = {
    pick: { key: "collie.onb.composer.pick", zh: "选好引擎并启动后，即可在这里直接对话…" },
    none: { key: "collie.onb.composer.none", zh: "安装并检测到任意一个本机 CLI 后即可开始输入…" },
    fail: { key: "collie.onb.composer.fail", zh: "切换其他已装引擎或重试启动后，即可继续对话…" },
  };
  const ONB_IDEAS = [
    { labelKey: "collie.onb.idea1Label", labelZh: "同时查两件事，把结论合给我", promptKey: "collie.onb.idea1Prompt", promptZh: "帮我同时做两件事：一边看当前项目最近的改动和未解决的报错，一边查一下待办里今天最紧要的事项，两路做完合一份简短结论给我。" },
    { labelKey: "collie.onb.idea2Label", labelZh: "每天 9 点给我发 30 秒晨报", promptKey: "collie.onb.idea2Prompt", promptZh: "帮我打开每天早上 9 点的 30 秒晨报：只汇总还在推进的事、刚做完的结论和需要我拍板的项，没事就别打扰我。" },
    { labelKey: "collie.onb.idea3Label", labelZh: "记住我的规矩，以后照着办", promptKey: "collie.onb.idea3Prompt", promptZh: "记住两条我的习惯，写进长期记忆：以后汇报先给结论再给细节；改完代码先自己跑验证，没把握的改动先问我再动手。" },
  ];

  // Neutral phone-access nudge & post-connect morning brief inline prompt (#t21010 / #t21012).
  let morningNudge = { status: "" }; // "" | "pending" | "saving" | "enabled" | "skipped"
  let morningNudgeChecking = false;

  function isMobileViewportForNudge() {
    if (typeof innerWidth === "number" && innerWidth <= 760) return true;
    if (typeof matchMedia === "function") {
      try { if (matchMedia("(max-width: 760px)").matches) return true; } catch {}
    }
    const ua = typeof navigator !== "undefined" ? String(navigator.userAgent || "") : "";
    return /iPhone|iPod|Android.+Mobile/i.test(ua);
  }
  function hasAnyNotifyChannelConnected() {
    if ((Number(sup?.integrations_summary?.connected) || 0) > 0) return true;
    if (sup?.notify_configured) return true;
    const list = Array.isArray(intPayload?.integrations) ? intPayload.integrations : [];
    if (list.some((x) => x && x.enabled && x.configured && (x.health?.state === "connected" || x.health?.state === "ok"))) return true;
    const st = autoCache?.settings?.data?.settings;
    if (st && (st.notify_lark || String(st.notify_webhook || "").trim())) return true;
    return false;
  }
  function hasAnyPairedPhone() {
    if ((Number(sup?.paired_browsers) || 0) > 0) return true;
    if (store.get("nudge.phonePaired", false)) return true;
    const devs = Array.isArray(devPayload?.devices) ? devPayload.devices : [];
    return devs.some((d) => d && d.kind !== "machine");
  }
  function shouldShowMobileNudge() {
    if (cachePreAuth) return false;
    if (store.get("nudge.mobileDismissed", false)) return false;
    if (isMobileViewportForNudge()) return false;
    if (hasAnyPairedPhone()) return false;
    if (hasAnyNotifyChannelConnected()) return false;
    return true;
  }
  function renderMobileNudgeHtml(slot = "onb") {
    if (!shouldShowMobileNudge()) return "";
    return `<div class="mobile-nudge-line is-${esc(slot)}" data-mobile-nudge="${esc(slot)}">`
      + `<button type="button" class="mn-link" data-act="open-mobile-connect">${esc(tx("nudge.mobileLine", "合上电脑也能用手机接着看 →"))}</button>`
      + `<button type="button" class="mn-dismiss" data-act="dismiss-mobile-nudge" aria-label="${esc(tx("nudge.dismissAria", "不再显示手机接入提示"))}" title="${esc(tx("nudge.dismissAria", "不再显示手机接入提示"))}">×</button>`
      + `</div>`;
  }
  async function maybePromptMorningBriefAfterNotify() {
    if (morningNudgeChecking || morningNudge.status) return;
    if (store.get("nudge.morningAsked", false)) return;
    morningNudgeChecking = true;
    try {
      const routines = await loadRecommendedRoutines();
      if (routines?.morning_brief?.enabled) {
        store.set("nudge.morningAsked", true);
        return;
      }
      morningNudge = { status: "pending" };
      store.set("nudge.morningAsked", true);
      if (view === "collie") renderSuper({ force: true });
    } catch {} finally {
      morningNudgeChecking = false;
    }
  }
  async function handleMorningNudgePick(wantEnable) {
    if (!wantEnable) {
      morningNudge = { status: "skipped" };
      renderSuper({ force: true });
      return;
    }
    if (morningNudge.status === "saving") return;
    morningNudge = { status: "saving" };
    renderSuper({ force: true });
    try {
      await loadRecommendedRoutines().catch(() => null);
      const base = recommendedBaseSnapshot();
      const nextSettings = {
        ...base,
        morning_brief: { enabled: true, at: base?.morning_brief?.at || "09:00" },
      };
      const res = await api("/api/super/settings", { body: { settings: nextSettings } });
      if (res?.settings) {
        recommendedBase = { ...res.settings };
        if (autoCache.settings) autoCache.settings.data = res;
        else autoCache.settings = { data: res };
        if (autoCache.timers) autoCache.timers.routines = recommendedRoutinesFrom(res.settings);
      }
      morningNudge = { status: "enabled" };
      toast(tx("nudge.morningDone", "已开启每日晨报 · 09:00"));
    } catch (err) {
      morningNudge = { status: "pending" };
      toast(err?.message || tx("set.saveErr", "保存失败：{msg}", { msg: "" }), "attn");
    }
    renderSuper({ force: true });
  }
  function renderMorningNudgeItem() {
    if (!morningNudge.status || morningNudge.status === "skipped") return null;
    const isPending = morningNudge.status === "pending" || morningNudge.status === "saving";
    const busy = morningNudge.status === "saving";
    const optsHtml = isPending
      ? `<div class="decision-wrap"><div class="reply-opts"><button type="button" class="reply-opt" data-act="morning-nudge-yes"${busy ? " disabled" : ""}><span class="reply-opt-txt">${esc(tx("nudge.morningYes", "打开 · 每天 09:00"))}</span></button><button type="button" class="reply-opt" data-act="morning-nudge-no"${busy ? " disabled" : ""}><span class="reply-opt-txt">${esc(tx("nudge.morningNo", "先不用"))}</span></button></div></div>`
      : `<div class="reply-receipt is-morning-done"><span class="rr-inline-ok">${ICON_RECEIPT_CHK}<span>${esc(tx("nudge.morningDone", "已开启每日晨报 · 09:00"))}</span></span></div>`;
    return {
      key: "__morning_nudge__",
      role: "collie",
      sig: `mn|${curLang()}|${morningNudge.status}`,
      render: () => `<div class="say is-morning-nudge"><span class="avatar">${collieAvatarImgHTML()}</span><div class="msg assistant"><p>${esc(tx("nudge.morningAsk", "消息通知已经连好了，以后需要拍板我会直接发到你手机。要不要顺手把「每天 9 点 30 秒晨报」也打开？"))}</p>${optsHtml}</div></div>`,
    };
  }
  async function openMobileConnectSheet() {
    const dlg = $("#mobile-connect-sheet");
    const body = $("#mc-body");
    if (!dlg || !body) { location.hash = "#/devices"; return; }
    const renderBody = (phoneURL, loading) => {
      const qrHtml = loading
        ? `<div class="mc-qr-placeholder">${esc(tx("nudge.qrLoading", "正在生成配对二维码…"))}</div>`
        : phoneURL
          ? `<div class="mc-qr-box"><img class="mc-qr" width="144" height="144" alt="${esc(tx("dev.pairQrAlt", "配对二维码"))}" src="/api/qr?text=${encodeURIComponent(phoneURL)}"></div>`
          : "";
      const linkRow = loading
        ? `<div class="code mc-code mc-code-placeholder" aria-hidden="true"><span>&nbsp;</span><button type="button" class="icon-btn" tabindex="-1" aria-hidden="true"><svg viewBox="0 0 24 24" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"/></svg></button></div>`
        : phoneURL
          ? `<div class="code mc-code"><span>${esc(phoneURL)}</span><button type="button" class="icon-btn" data-mc-copy="${esc(phoneURL)}" title="${esc(tx("common.copy", "复制"))}"><svg viewBox="0 0 24 24" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div>`
          : "";
      body.innerHTML = `
        <section class="mc-sec">
          <div class="mc-sec-head">
            <h3 class="mc-sec-title">${esc(tx("nudge.qrTitle", "手机扫码直接打开"))}</h3>
            <button type="button" class="mc-link-btn" data-mc-goto="devices">${esc(tx("nudge.qrManage", "管理设备 ›"))}</button>
          </div>
          <p class="mc-sec-hint">${esc(tx("nudge.qrHint", "相机扫码即可免密打开，支持添加到主屏幕。"))}</p>
          ${qrHtml}
          ${linkRow}
        </section>
        <section class="mc-sec">
          <div class="mc-sec-head">
            <h3 class="mc-sec-title">${esc(tx("nudge.channelTitle", "推送到常用消息软件"))}</h3>
          </div>
          <p class="mc-sec-hint">${esc(tx("nudge.channelHint", "接入飞书或其他推送通道，需要拍板或任务完成时直接发到手机。"))}</p>
          <div class="mc-sec-acts">
            <button type="button" class="btn small" data-mc-goto="integrations">${esc(tx("nudge.channelBtn", "配置消息接入 ›"))}</button>
          </div>
        </section>`;
    };
    renderBody("", true);
    body.scrollTop = 0;
    if (!dlg.open) dlg.showModal();
    try {
      const r = await api("/api/devices").catch(() => null);
      if (r) devPayload = r;
      const addrs = r?.addresses || [];
      const baseAddr = (addrs.includes(devAddr) ? devAddr : addrs[0]) || location.origin;
      await reconcilePairKind("browser").catch(() => {});
      const fresh = pairing.browser && pairing.browser.expires - Date.now() > 15000;
      if (!fresh) await newCode("browser").catch(() => {});
      const pb = pairing.browser;
      const phoneURL = pb?.code ? `${baseAddr}/?pair=${pb.code}` : baseAddr;
      if (dlg.open) renderBody(phoneURL, false);
    } catch {
      if (dlg.open) renderBody(location.origin, false);
    }
  }
  $("#mc-close")?.addEventListener("click", () => { $("#mobile-connect-sheet")?.close?.(); });
  $("#mobile-connect-sheet")?.addEventListener("click", async (ev) => {
    const dlg = $("#mobile-connect-sheet");
    if (ev.target === dlg) { dlg.close(); return; }
    const copyBtn = ev.target.closest?.("[data-mc-copy]");
    if (copyBtn) {
      try { await copy(copyBtn.dataset.mcCopy); toast(tx("common.copied", "已复制")); } catch (err) { toast(err.message, "attn"); }
      return;
    }
    const gotoBtn = ev.target.closest?.("[data-mc-goto]");
    if (!gotoBtn) return;
    const dest = gotoBtn.dataset.mcGoto;
    dlg.close();
    if (dest === "devices") {
      location.hash = "#/devices";
    } else if (dest === "integrations") {
      autoTab = "integrations";
      store.set("autoTab", autoTab);
      syncAutoTabsUI(autoTab);
      if (view === "auto") loadAuto();
      else location.hash = "#/auto";
    }
  });
  // Approved Style-A border-collie mark (prototype COLLIE_SVG), currentColor so
  // it follows --fg in both themes.
  const ONB_MARK_SVG = `<svg class="collie-mark" viewBox="0 0 64 64" aria-hidden="true" focusable="false">
    <g fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round">
      <path d="M9.5 31.5c6.5-1.4 12-3.2 17-6.2 2.6-3 5.2-5 8.4-5.9L38.4 10l6.4 10.4c4.6 3.2 7.2 8.4 7.4 14.6.2 3.6 1.4 6 2.8 8.2-1.6 1.4-2.4 3.4-2.4 5.8 0 2.2-.6 4-1.6 5.6"/>
      <path d="M38.4 10l-3.6 3.2"/>
      <path d="M9.5 31.5c1.2 2.6 4.6 4 10 4 3.4 0 6.4 1 8.8 3"/>
      <path d="M28.3 38.5c-.4 2.8.6 4.6 2.6 5.8-.8 2.2-.2 4.2 1.8 5.6-.2 1.8.4 3.2 1.6 4.4"/>
      <path d="M37 37c2 2.4 2.6 5.2 2 8.4M44 35c2.2 2.6 3 5.6 2.4 9"/>
    </g>
    <circle cx="30.6" cy="26.2" r="1.6" fill="currentColor"/>
    <circle cx="10" cy="31.6" r="1.9" fill="currentColor"/>
  </svg>`;
  const ONB_CHEV_SVG = `<svg class="onb-chev" viewBox="0 0 16 16" aria-hidden="true" focusable="false"><path d="M4.5 6.25L8 9.75l3.5-3.5"/></svg>`;

  const onb = {
    loadState: "",        // "" (not fetched) | "loading" | "ok" | "fail"
    data: null,
    fetchSeq: 0,
    phaseOverride: "",    // "" | "pick" | "none" — explicit "view all" from fail
    launching: false,
    launchKind: "",
    launchAction: "",     // "" | "launch" (pick/quick) | "alt" (fail alt row) | "retry"
    launchTimer: 0,
    launchErrSig: "",
    selectedKind: "",
    selectedModel: "",
    models: {},           // webKind -> /api/models info
    modelsLoaded: {},
    scanning: false,
    copiedCli: "",
    copiedDiag: false,
    diagOpen: false,
    guideCli: "",        // cli id whose no-command guidance panel is expanded
    copyTimer: 0,
    diagTimer: 0,
    bound: false,
    renderedPhase: "",
  };

  function onbWebKind(k) {
    if (k === "agy") return "antigravity";
    if (k === "cursor-agent") return "cursor";
    if (k === "claude" || k === "codex" || k === "antigravity" || k === "cursor") return k;
    return "";
  }
  // Only real human/Collie turns count as history; system/wake/error events do not.
  function onbHistoryFree(entries) {
    return !entries || !entries.some((e) => e && (e.role === "user" || e.role === "collie"));
  }
  function onbActive(historyFree) {
    return !!historyFree && onb.loadState !== "fail";
  }
  function onbError() {
    return (sup.router && sup.router.error) || (onb.data && onb.data.error) || null;
  }
  function onbCliRows() { return Array.isArray(onb.data?.clis) ? onb.data.clis : []; }
  function onbEngineRows() { return Array.isArray(onb.data?.engines) ? onb.data.engines : []; }
  function onbCliById(id) { return onbCliRows().find((c) => c.id === id) || null; }
  function onbEngineName(kind) {
    const wk = onbWebKind(kind) || kind || "";
    const eng = onbEngineRows().find((e) => e.kind === wk);
    if (eng && eng.label) return eng.label;
    const cli = onbCliRows().find((c) => c.kind === wk || c.id === wk);
    if (cli && cli.name) return cli.name;
    return CHP_ENGINE_SHORT[wk] || kind || "";
  }
  function onbModelInfo(kind) { return onb.models[kind] || { models: [], default: "" }; }
  // Human-readable fallback for raw model ids when the catalog has not
  // resolved (slow/failed /api/models probe, aborted fetch, or an older
  // backend). Catalog labels such as "Gemini 4 Neon (Medium)" always win;
  // this keeps the ready sentence readable instead of leaking a kebab id.
  function onbHumanModelId(raw) {
    const id = String(raw || "").split("/").pop().replace(/_/g, "-").trim();
    if (!id) return "";
    const EFFORT_WORDS = new Set(["off", "minimal", "low", "medium", "high", "xhigh", "max", "auto"]);
    const ACRONYM = { gpt: "GPT", xhigh: "XHigh" };
    const tokens = id.split("-").filter(Boolean);
    let effort = "";
    if (tokens.length > 1 && EFFORT_WORDS.has(tokens[tokens.length - 1].toLowerCase())) {
      effort = tokens.pop().toLowerCase();
    }
    const pretty = tokens.map((tok) => {
      const low = tok.toLowerCase();
      if (ACRONYM[low]) return ACRONYM[low];
      if (/^\d+(\.\d+)*$/.test(tok)) return tok;
      return tok.charAt(0).toUpperCase() + tok.slice(1);
    }).join(" ");
    if (!pretty) return id;
    if (!effort) return pretty;
    const effortLabel = ACRONYM[effort] || effort.charAt(0).toUpperCase() + effort.slice(1);
    return `${pretty} (${effortLabel})`;
  }
  function onbModelLabel(kind, modelId) {
    const info = onbModelInfo(kind);
    const m = (info.models || []).find((x) => x.id === modelId);
    if (m && m.label) return m.label;
    if (modelId) return onbHumanModelId(modelId);
    return defaultModelName(info) || tx("collie.onb.modelDefault", "默认模型");
  }
  function onbDefaultModelId(kind) {
    const info = onbModelInfo(kind);
    if (info.default) return info.default;
    return (info.models || [])[0]?.id || "";
  }
  function onbDefaultModelLabel(kind) {
    const info = onbModelInfo(kind);
    return defaultModelName(info) || (info.models || [])[0]?.label || tx("collie.onb.modelDefault", "默认模型");
  }
  function onbPreferredModel(kind) {
    if (onb.selectedKind === kind && onb.selectedModel) return onb.selectedModel;
    const d = onb.data;
    if (d && onbWebKind(d.current) === kind && d.model) return d.model;
    return onbDefaultModelId(kind);
  }
  function onbReadyModel() {
    const d = onb.data;
    const kind = onbWebKind((sup.router && sup.router.kind) || d?.current || onb.selectedKind);
    const modelId = (sup.router && sup.router.model) || d?.model || (kind ? onbDefaultModelId(kind) : "");
    return { kind, modelId, label: modelId ? onbModelLabel(kind, modelId) : "" };
  }
  function onbPhase() {
    if (onb.loadState !== "ok") return "loading";
    if (onb.phaseOverride === "pick" || onb.phaseOverride === "none") return onb.phaseOverride;
    const err = onbError();
    if (err && ONB_BADGE[err.code]) return "fail";
    const engines = onbEngineRows();
    if (!engines.length) return "none";
    const cur = onbWebKind(onb.data?.current);
    const rk = onbWebKind(sup.router && sup.router.kind);
    const r = sup.router || {};
    if ((cur && engines.some((e) => e.kind === cur))
      || (rk && engines.some((e) => e.kind === rk))
      || r.alive || r.status === "starting" || r.status === "working") {
      return "ready";
    }
    return "pick";
  }
  function onbDiagnosticText() {
    const err = onbError();
    const lines = ["Collie onboarding diagnostic", "time: " + new Date().toISOString()];
    if (err) {
      lines.push("code: " + err.code);
      if (err.kind) lines.push("engine: " + err.kind);
      if (err.at) lines.push("error_at: " + err.at);
      if (err.retries) lines.push("retries: " + err.retries);
      if (err.detail) lines.push("detail: " + err.detail);
    }
    const d = onb.data;
    if (d) {
      lines.push("current: " + (d.current || ""));
      lines.push("model: " + (d.model || ""));
      lines.push("clis: " + onbCliRows().map((c) =>
        `${c.id}=${c.installed ? (c.path || "installed") : "missing"}${c.version ? "(" + c.version + ")" : ""}`).join(", "));
    }
    return lines.join("\n");
  }
  function onbItemSig() {
    const err = onbError();
    const errSig = err ? [err.code, err.kind || "", err.detail || "", err.at || "", err.retries || 0].join("~") : "";
    const cliSig = onbCliRows().map((c) =>
      [c.id, c.installed ? 1 : 0, c.path || "", c.version || "", c.kind || "", c.router ? 1 : 0,
        c.desktop_installed ? 1 : 0, c.install_cmd ? 1 : 0].join(":")).join(",");
    const engSig = onbEngineRows().map((x) => `${x.kind}=${x.installed ? 1 : 0}/${x.label || ""}`).join(",");
    const modelSig = onbEngineRows().map((x) => {
      const info = onb.models[x.kind] || {};
      const ids = (info.models || []).map((m) => m.id + "|" + (m.label || "")).join(";");
      return `${x.kind}=[${ids}]#def=${info.default || ""}`;
    }).join(",");
    return [
      curLang(),
      onbPhase(),
      onb.loadState,
      onb.phaseOverride,
      onb.launching ? 1 : 0,
      onb.launchKind,
      onb.scanning ? 1 : 0,
      onb.copiedCli,
      onb.copiedDiag ? 1 : 0,
      onb.diagOpen ? 1 : 0,
      onb.guideCli,
      onb.selectedKind,
      onb.selectedModel,
      onb.data ? [onb.data.current || "", onb.data.model || "", onb.data.scanned_at || ""].join("|") : "",
      cliSig,
      engSig,
      modelSig,
      errSig,
      (sup.router && sup.router.status) || "",
      sup.router && sup.router.alive ? 1 : 0,
      shouldShowMobileNudge() ? 1 : 0,
    ].join("§");
  }
  function onbBodyPart() { return "onb:" + onbItemSig(); }

  async function ensureOnbModels(kind) {
    if (!kind) return onb.models[kind] || { models: [] };
    if (onb.modelsLoaded[kind]) return onb.models[kind] || { models: [] };
    try {
      const info = await modelsFor(chpKindKey(kind), "");
      onb.models[kind] = info || { models: [] };
    } catch {
      onb.models[kind] = { models: [] };
    }
    onb.modelsLoaded[kind] = true;
    return onb.models[kind];
  }

  // force=true refreshes after a launch/rescan action; silent keeps the current
  // phase painted (no full-screen loading flip) while data is revalidated.
  async function loadOnboarding(force, silent) {
    if (!force && onb.loadState !== "") return;
    const seq = ++onb.fetchSeq;
    if (!silent) onb.loadState = "loading";
    try {
      // Bounded single-retry aggregate fetch: a request wedged by a hub
      // restart or a network switch must never leave the empty chat on the
      // infinite "detecting engines" skeleton. Each attempt is capped at 8s;
      // a hung first attempt pays the timeout before the immediate retry, and
      // a fast failure retries once right away. Two failures fall through to
      // the legacy hello via the catch below; the composer stays live.
      let d = null;
      for (let attempt = 0; attempt < 2; attempt += 1) {
        if (seq !== onb.fetchSeq) return;
        try {
          d = await api("/api/super/onboarding", { timeout: 8000 });
          break;
        } catch (err) {
          if (attempt === 1) throw err;
          d = null;
        }
      }
      if (seq !== onb.fetchSeq) return;
      if (!d || !Array.isArray(d.clis)) throw new Error("bad onboarding payload");
      onb.data = d;
      onb.loadState = "ok";
      const kinds = onbEngineRows().map((e) => e.kind);
      if (!onb.selectedKind || !kinds.includes(onb.selectedKind)) {
        const cur = onbWebKind(d.current);
        onb.selectedKind = cur && kinds.includes(cur) ? cur : (kinds[0] || "");
      }
      if (!onb.selectedModel) onb.selectedModel = "";
      // Paint the data-driven phase NOW (ready/pick/none/fail shell with the
      // real CLI checklist / engine rows / error reason) instead of blocking the
      // first data render on every model-catalog fetch. Model chips and the
      // ready model label refine in the follow-up force render below; a slow
      // /api/models probe can never leave the guide on the loading skeleton.
      try { renderSuper({ force: true }); } catch {}
      await Promise.all(kinds.map((kind) => ensureOnbModels(kind)));
      if (seq !== onb.fetchSeq) return;
      try { renderSuper({ force: true }); } catch {}
    } catch {
      if (seq !== onb.fetchSeq) return;
      if (!silent) {
        // Old backend / mock / transient failure: fall back to the legacy hello
        // rather than trapping the user on a broken guide.
        onb.loadState = "fail";
        try { renderSuper({ force: true }); } catch {}
      }
    }
  }

  function onbRenderLoading(enterCls) {
    return `<div class="onb-shell${enterCls}" data-onb-phase="loading">
      <div class="onb-surface">
        <div class="onb-head-center">
          <span class="onb-mark-wrap is-lg" aria-hidden="true">${ONB_MARK_SVG}</span>
          <div class="onb-loading-row"><span class="btn-spin" aria-hidden="true"></span><span>${esc(tx("collie.onb.loading", "正在检测本机引擎…"))}</span></div>
        </div>
      </div>
    </div>`;
  }

  function onbRenderReady(enterCls) {
    const rm = onbReadyModel();
    const sub = rm.label
      ? tx("collie.onb.readySub", "当前使用 {model}。直接发一句话，它会理解上下文并在本机并行推进。", { model: rm.label })
      : tx("collie.onb.readySubNoModel", "已检测到本机可用引擎。直接发一句话，它会理解上下文并在本机并行推进。");
    const engName = onbEngineName(rm.kind || onb.selectedKind);
    const ideas = ONB_IDEAS.map((idea) => `
          <button type="button" class="idea-btn" data-idea="${esc(tx(idea.promptKey, idea.promptZh))}">
            <span>${esc(tx(idea.labelKey, idea.labelZh))}</span>
          </button>`).join("");
    return `<div class="onb-shell is-ready-shell${enterCls}" data-onb-phase="ready">
      <div class="onb-surface">
        <div class="onb-head-center">
          <span class="onb-mark-wrap is-lg" aria-hidden="true">${ONB_MARK_SVG}</span>
          <button type="button" class="ready-status-btn" data-onb-open-pop aria-expanded="false" aria-controls="collie-head-pop" aria-label="${esc(tx("collie.onb.openPopAria", "打开引擎与模型切换"))}">
            <span class="dot sm online" aria-hidden="true"></span>
            <span>${esc(tx("collie.onb.readyPrefix", "Collie 已就绪"))} · <span class="ready-engine-name">${esc(engName)}</span></span>
            <span class="ready-switch-hint"><span>${esc(tx("collie.onb.switchHint", "换引擎"))}</span>${ONB_CHEV_SVG}</span>
          </button>
          <p class="onb-sub onb-ready-sub">${esc(sub)}</p>
        </div>
        <div class="ready-ideas" role="group" aria-label="${esc(tx("collie.onb.ideasAria", "一键开聊示例"))}">${ideas}
        </div>${renderMobileNudgeHtml("onb")}
      </div>
    </div>`;
  }

  function onbRenderPick(enterCls) {
    const engines = onbEngineRows();
    if (!onb.selectedKind || !engines.some((e) => e.kind === onb.selectedKind)) {
      const cur = onbWebKind(onb.data?.current);
      onb.selectedKind = cur && engines.some((e) => e.kind === cur) ? cur : (engines[0]?.kind || "");
    }
    const selKind = onb.selectedKind;
    const rows = engines.map((eng) => {
      const kind = eng.kind;
      const selected = kind === selKind;
      const info = onbModelInfo(kind);
      const models = info.models || [];
      const activeId = (onb.selectedModel && selected) ? onb.selectedModel : (info.default || models[0]?.id || "");
      const cli = onbCliById(kind);
      const defaultLabel = defaultModelName(info) || models[0]?.label || tx("collie.onb.modelDefault", "默认模型");
      const chips = selected ? `<div class="engine-models-bar" role="group" aria-label="${esc(tx("collie.onb.modelAria", "{engine} 推荐模型", { engine: eng.label || onbEngineName(kind) }))}">
            <span class="engine-models-label">${esc(tx("collie.onb.modelLabel", "模型"))}</span>
            ${models.length ? models.map((m) => `
            <button type="button" class="model-chip" data-onb-model="${esc(kind + ":" + m.id)}" aria-pressed="${(onb.selectedModel || activeId) === m.id}">${esc(m.label || m.id)}</button>`).join("")
        : `<button type="button" class="model-chip" data-onb-model="${esc(kind + ":")}" aria-pressed="true">${esc(tx("collie.onb.modelDefault", "默认模型"))}</button>`}
          </div>` : "";
      return `
        <div class="engine-row${selected ? " is-selected" : ""}">
          <button type="button" class="engine-row-btn" role="radio" aria-checked="${selected ? "true" : "false"}" data-onb-select="${esc(kind)}"${onb.launching ? " disabled" : ""}>
            <span class="engine-left">
              <span class="radio-circle" aria-hidden="true"></span>
              <span class="engine-info">
                <span class="engine-name-line">
                  <span class="engine-name">${esc(eng.label || onbEngineName(kind))}</span>
                  <span class="engine-cmd">${esc(cli?.bin || chpKindKey(kind))}</span>
                  ${cli?.recommended ? `<span class="engine-rec-pill">${esc(tx("collie.onb.recPill", "推荐"))}</span>` : ""}
                </span>
                <span class="engine-sub">${esc(tx("collie.onb.rowDefaultSub", "默认 · {model}", { model: defaultLabel }))}</span>
              </span>
            </span>
            <span class="engine-state-tag"><span class="dot sm online" aria-hidden="true"></span>${esc(tx("collie.onb.engineReadyTag", "可用"))}</span>
          </button>
          ${chips}
        </div>`;
    }).join("");
    return `<div class="onb-shell${enterCls}" data-onb-phase="pick">
      <div class="onb-surface">
        <div class="onb-head-left">
          <span class="onb-mark-wrap" aria-hidden="true">${ONB_MARK_SVG}</span>
          <div class="onb-head-copy">
            <h2 class="onb-title">${esc(tx("collie.onb.pickTitle", "选一个本机引擎，马上开始"))}</h2>
            <p class="onb-sub">${esc(tx("collie.onb.pickSub", "检测到 {n} 个本机可用引擎，直接复用现有登录凭据，不会改动原配置。", { n: engines.length }))}</p>
          </div>
        </div>
        <div class="engine-list" role="radiogroup" aria-label="${esc(tx("collie.onb.pickAria", "选择本机 CLI 引擎"))}">${rows}
        </div>
        <div class="onb-foot">
          <span class="onb-foot-note">${esc(tx("collie.onb.footNotePick", "随时可在左上角顶栏切换引擎与模型"))}</span>
          <button type="button" class="btn primary" data-onb-launch${onb.launching || !selKind ? " disabled" : ""}>
            ${onb.launching
              ? `<span class="btn-spin" aria-hidden="true"></span><span>${esc(tx("collie.onb.launching", "正在启动 Collie，马上就能开始对话…"))}</span>`
              : `<span>${esc(tx("collie.onb.launch", "用它启动 Collie"))}</span>`}
          </button>
        </div>
      </div>
    </div>`;
  }

  function onbRenderNone(enterCls) {
    const clis = onbCliRows();
    const routerInstalled = clis.filter((c) => c.router && c.installed);
    const found = routerInstalled.length > 0;
    const names = routerInstalled.map((c) => c.name).join(curLang() === "en" ? ", " : "、");
    const rows = clis.map((cli) => {
      const copied = onb.copiedCli === cli.id;
      const desktopOnly = !cli.installed && !!cli.desktop_installed;
      const hasCmd = !!cli.install_cmd;
      const guideOpen = onb.guideCli === cli.id;
      let dotCls = "idle", statusTxt = tx("collie.onb.cliMissing", "未安装"), statusCls = "";
      if (cli.installed) {
        dotCls = "online";
        statusCls = "is-ok";
        statusTxt = cli.version || tx("collie.onb.cliInstalled", "已安装");
      }
      let right;
      if (cli.router && cli.installed) {
        right = `<button type="button" class="btn sm primary" data-onb-quick-launch="${esc(cli.kind)}"${onb.launching ? " disabled" : ""}>${esc(tx("collie.onb.quickLaunch", "直接启动"))}</button>`;
      } else if (cli.installed) {
        // Detected non-router CLI: static status only.
        right = `<span class="cli-state-ok">${esc(cli.version || tx("collie.onb.cliInstalled", "已安装"))}</span>`;
      } else if (hasCmd) {
        right = `<button type="button" class="cli-copy-btn${copied ? " is-copied" : ""}" data-onb-copy-cli="${esc(cli.id)}">${copied ? esc(tx("collie.onb.copied", "✓ 已复制")) : esc(tx("collie.onb.copyInstall", "复制安装命令"))}</button>`;
      } else {
        // No verified one-line command for this row: expand a guidance panel
        // with the official-site instruction instead of a dead copy button.
        right = `<button type="button" class="cli-copy-btn cli-guide-btn" data-onb-guide-cli="${esc(cli.id)}" aria-expanded="${guideOpen ? "true" : "false"}" aria-controls="cli-guide-${esc(cli.id)}">${esc(tx("collie.onb.guideBtn", "查看安装指引"))}</button>`;
      }
      const desktopHint = desktopOnly
        ? `<span class="cli-desktop-hint">${esc(tx("collie.onb.desktopHint", "检测到已装桌面端，仍需安装 CLI"))}</span>` : "";
      const guidePanel = (!cli.installed && !hasCmd && guideOpen)
        ? `<div class="cli-guide" id="cli-guide-${esc(cli.id)}">${esc(tx("collie.onb.guideHint", "「{name}」暂无一键安装命令，请从其官方网站下载命令行版本并加入 PATH，安装完成后点下方「重新检测」。", { name: cli.name }))}</div>`
        : "";
      return `
        <div class="cli-row${desktopOnly ? " has-desktop-hint" : ""}">
          <div class="cli-left">
            <span class="dot sm ${dotCls}" aria-hidden="true"></span>
            <div class="cli-text">
              <div class="cli-name-row">
                <span class="cli-name">${esc(cli.name)}</span>
                <span class="cli-bin">${esc(cli.bin)}</span>
              </div>
              <span class="cli-status-txt ${statusCls}">${esc(statusTxt)}</span>
              ${desktopHint}
              ${guidePanel}
            </div>
          </div>
          ${right}
        </div>`;
    }).join("");
    const banner = found ? `<div class="cli-found-banner">
          <span class="cli-found-msg"><span class="dot sm online" aria-hidden="true"></span>${esc(tx("collie.onb.foundBanner", "已检测到 {names}", { names }))}</span>
          <button type="button" class="btn sm" data-onb-goto-pick>${esc(tx("collie.onb.gotoPick", "去选引擎"))}</button>
        </div>` : "";
    return `<div class="onb-shell${enterCls}" data-onb-phase="none">
      <div class="onb-surface">
        <div class="onb-head-left">
          <span class="onb-mark-wrap is-muted" aria-hidden="true">${ONB_MARK_SVG}</span>
          <div class="onb-head-copy">
            <h2 class="onb-title">${esc(found ? tx("collie.onb.foundTitle", "已找到可用 CLI 引擎") : tx("collie.onb.noneTitle", "未检测到可用的本机 CLI"))}</h2>
            <p class="onb-sub">${esc(found ? tx("collie.onb.foundSub", "点右侧「直接启动」即可原地开聊，或点「去选引擎」挑选默认模型。") : tx("collie.onb.noneSub", "Collie 通过命令行驱动 Agent：仅装桌面端 App（如 IDE 或桌面客户端）无法直接启动；请先安装任意一个 CLI，再点「重新检测」。"))}</p>
          </div>
        </div>
        <div class="cli-list" role="group" aria-label="${esc(tx("collie.onb.cliAria", "支持的本机 CLI 状态列表"))}">${rows}
        </div>
        ${banner}
        <div class="onb-foot">
          <span class="onb-foot-note">${esc(tx("collie.onb.footNoteNone", "支持本机 PATH 中任意已安装的代理 CLI"))}</span>
          <button type="button" class="btn primary" data-onb-rescan${onb.scanning ? " disabled" : ""}>
            ${onb.scanning
              ? `<span class="btn-spin" aria-hidden="true"></span><span>${esc(tx("collie.onb.rescanning", "正在扫描本机 CLI…"))}</span>`
              : `<span>${esc(tx("collie.onb.rescan", "重新检测"))}</span>`}
          </button>
        </div>
      </div>
    </div>`;
  }

  function onbRenderFail(enterCls) {
    const err = onbError() || { code: "unknown" };
    const code = ONB_BADGE[err.code] ? err.code : "unknown";
    const errKind = onbWebKind(err.kind || onb.data?.current || onb.launchKind);
    const engineName = errKind ? onbEngineName(errKind) : "";
    const engineVar = { engine: engineName || "Collie" };
    const badgeText = tx(ONB_BADGE[code].key, ONB_BADGE[code].zh);
    const titleText = tx(ONB_TITLE[code].key, ONB_TITLE[code].zh, engineVar);
    const humanText = tx(ONB_HUMAN[code].key, ONB_HUMAN[code].zh, engineVar);
    const hint = onbRetryHint(code, errKind);
    const hintChip = hint.cmd
      ? `<code class="tech-cmd">${esc(hint.cmd)}</code>`
      : `<code>${esc(hint.text || "")}</code>`;
    const altEngines = onbEngineRows().filter((e) => onbWebKind(e.kind) !== errKind);
    const altCtaIdle = esc(tx("collie.onb.altCta", "一键切换 →"));
    const altCtaBusy = esc(tx("collie.onb.altSwitching", "切换中…"));
    const altsHtml = altEngines.map((alt, i) => {
      const altKind = onbWebKind(alt.kind);
      // Only the row the user actually clicked shows its busy state; every
      // other alt stays labeled and is disabled for the duration of the call.
      const activeAlt = !!onb.launching && onb.launchAction === "alt" && onb.launchKind === altKind;
      const cta = activeAlt
        ? `<span class="btn-spin alt-cta-spin" aria-hidden="true"></span><span>${altCtaBusy}</span>`
        : `<span>${altCtaIdle}</span>`;
      return `
          <button type="button" class="alt-btn${i === 0 ? " is-primary-alt" : ""}${activeAlt ? " is-alt-active" : ""}" data-onb-switch-recover="${esc(alt.kind)}"${onb.launching ? " disabled" : ""}>
            <span class="alt-btn-left">
              <span class="dot sm online" aria-hidden="true"></span>
              <span class="alt-btn-txt">
                <span class="alt-btn-name">${esc(alt.label || onbEngineName(alt.kind))}</span>
                <span class="alt-btn-sub">${esc(tx("collie.onb.altReadySub", "{model} · 已就绪", { model: onbDefaultModelLabel(alt.kind) }))}</span>
              </span>
            </span>
            <span class="alt-btn-cta">${cta}</span>
          </button>`;
    }).join("");
    const retryLabel = !onb.launching
      ? (errKind ? tx("collie.onb.retry", "重试启动 {engine}", { engine: engineName || "Collie" }) : tx("collie.onb.retryDefault", "重试启动"))
      : onb.launchAction === "retry"
        ? tx("collie.onb.launchRetry", "正在重试启动…")
        : tx("collie.onb.launchStarting", "正在启动…");
    return `<div class="onb-shell${enterCls}" data-onb-phase="fail" data-onb-code="${esc(code)}">
      <div class="onb-surface">
        <div class="err-pill"><span class="dot sm err" aria-hidden="true"></span><span>${esc(badgeText)}</span></div>
        <div class="onb-head-left">
          <span class="onb-mark-wrap is-muted" aria-hidden="true">${ONB_MARK_SVG}</span>
          <div class="onb-head-copy">
            <h2 class="onb-title">${esc(titleText)}</h2>
            <p class="onb-sub">${esc(humanText)}</p>
          </div>
        </div>
        <details class="tech-details"${onb.diagOpen ? " open" : ""}>
          <summary>${esc(tx("collie.onb.techDetails", "查看技术细节"))}</summary>
          <div class="tech-body">
            <pre class="tech-pre">${esc(onbDiagnosticText())}</pre>
            <div class="tech-foot">
              <span class="tech-hint">${esc(tx("collie.onb.techHint", "建议处理："))}${hintChip}</span>
              <button type="button" class="cli-copy-btn${onb.copiedDiag ? " is-copied" : ""}" data-onb-copy-diag>${onb.copiedDiag ? esc(tx("collie.onb.diagCopied", "✓ 已复制")) : esc(tx("collie.onb.copyDiag", "复制诊断"))}</button>
            </div>
          </div>
        </details>
        ${altEngines.length ? `<div class="alt-section">
          <div class="alt-label">${esc(tx("collie.onb.altLabel", "本机还有其他已就绪引擎，可直接切换继续对话"))}</div>
          <div class="alt-grid">${altsHtml}
          </div>
        </div>` : ""}
        <div class="fail-actions">
          <button type="button" class="btn primary" data-onb-retry${onb.launching ? " disabled" : ""}>
            ${onb.launching ? `<span class="btn-spin" aria-hidden="true"></span>` : ""}<span>${esc(retryLabel)}</span>
          </button>
          <button type="button" class="btn ghost" data-onb-goto-pick${onb.launching ? " disabled" : ""}>${esc(tx("collie.onb.viewAll", "查看全部引擎"))}</button>
        </div>
      </div>
    </div>`;
  }

  function renderOnboardingItem() {
    onbEnsureBound();
    const phase = onbPhase();
    // Replay the entrance only on first mount or a real phase change; feedback
    // re-renders (copy timers, selection) must not re-animate the whole shell.
    const enterCls = onb.renderedPhase !== phase ? " is-entering" : "";
    onb.renderedPhase = phase;
    if (phase === "ready") return onbRenderReady(enterCls);
    if (phase === "pick") return onbRenderPick(enterCls);
    if (phase === "none") return onbRenderNone(enterCls);
    if (phase === "fail") return onbRenderFail(enterCls);
    return onbRenderLoading(enterCls);
  }

  function onbOpenHeadPop() {
    // Route through the canonical header trigger so the whole real popover
    // subsystem (native popovertarget toggle, openPop content/focus/positioning)
    // runs exactly as when the user clicks the top-bar button.
    const btn = chpBtnEl();
    try {
      if (btn && typeof btn.click === "function") { btn.click(); return; }
    } catch {}
    const pop = chpPopEl();
    try {
      if (pop && typeof pop.showPopover === "function") pop.showPopover();
    } catch {}
  }

  function onbEnsureBound() {
    if (onb.bound) return;
    const box = $("#super-thread");
    if (!box || typeof box.addEventListener !== "function") return;
    onb.bound = true;
    box.addEventListener("click", (e) => { void onbThreadClick(e); });
    // The <details> `toggle` event is non-bubbling in Chromium/Firefox, so a
    // bubble-phase delegate on #super-thread never sees it. Capture phase on
    // the persistent thread box still receives it and keeps onb.diagOpen in
    // sync across the re-renders that rebuild the <details> (copy-diag,
    // launch/alt switching), otherwise the panel collapses on every action.
    box.addEventListener("toggle", (e) => {
      const d = e.target && e.target.closest ? e.target.closest("details.tech-details") : null;
      if (d) onb.diagOpen = !!d.open;
    }, true);
  }

  async function onbThreadClick(e) {
    let el = null;
    try {
      el = e.target && e.target.closest ? e.target.closest(
        "[data-onb-open-pop],[data-onb-select],[data-onb-model],[data-onb-launch],[data-onb-quick-launch],"
        + "[data-onb-copy-cli],[data-onb-guide-cli],[data-onb-goto-pick],[data-onb-rescan],[data-onb-copy-diag],"
        + "[data-onb-switch-recover],[data-onb-retry]") : null;
    } catch { el = null; }
    if (!el || el.disabled) return;
    try {
      if (el.hasAttribute("data-onb-open-pop")) { onbOpenHeadPop(); return; }
      if (el.hasAttribute("data-onb-select")) {
        const kind = el.getAttribute("data-onb-select");
        if (!kind || onb.launching) return;
        onb.selectedKind = kind;
        onb.selectedModel = "";
        onb.phaseOverride = "";
        void ensureOnbModels(kind).then(() => { try { renderSuper({ force: true }); } catch {} });
        try { renderSuper({ force: true }); } catch {}
        return;
      }
      if (el.hasAttribute("data-onb-model")) {
        const raw = el.getAttribute("data-onb-model") || "";
        const ci = raw.indexOf(":");
        const kind = ci >= 0 ? raw.slice(0, ci) : raw;
        const model = ci >= 0 ? raw.slice(ci + 1) : "";
        if (!kind) return;
        onb.selectedKind = kind;
        onb.selectedModel = model;
        try { renderSuper({ force: true }); } catch {}
        return;
      }
      if (el.hasAttribute("data-onb-launch")) {
        void onbLaunchEngine(onb.selectedKind, onbPreferredModel(onb.selectedKind), { switched: false });
        return;
      }
      if (el.hasAttribute("data-onb-quick-launch")) {
        const kind = el.getAttribute("data-onb-quick-launch");
        void onbLaunchEngine(kind, onbPreferredModel(kind), { switched: false });
        return;
      }
      if (el.hasAttribute("data-onb-switch-recover")) {
        const kind = el.getAttribute("data-onb-switch-recover");
        void onbLaunchEngine(kind, onbPreferredModel(kind), { switched: true });
        return;
      }
      if (el.hasAttribute("data-onb-retry")) { void onbRetryLaunch(); return; }
      if (el.hasAttribute("data-onb-rescan")) { void onbRescan(); return; }
      if (el.hasAttribute("data-onb-guide-cli")) {
        const id = el.getAttribute("data-onb-guide-cli") || "";
        // Toggle the inline guidance panel for a row whose catalog entry has
        // no one-line install command (graceful no-command rendering).
        onb.guideCli = onb.guideCli === id ? "" : id;
        try { renderSuper({ force: true }); } catch {}
        return;
      }
      if (el.hasAttribute("data-onb-copy-cli")) {
        const id = el.getAttribute("data-onb-copy-cli");
        const cli = onbCliById(id);
        if (!cli || !cli.install_cmd) return;
        const ok = await copyText(cli.install_cmd);
        if (ok) {
          onb.copiedCli = id;
          toast(tx("collie.onb.toast.copyOk", "安装命令已复制"));
          clearTimeout(onb.copyTimer);
          onb.copyTimer = setTimeout(() => {
            onb.copiedCli = "";
            try { renderSuper({ force: true }); } catch {}
          }, 1800);
          try { renderSuper({ force: true }); } catch {}
        } else {
          toast(tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn");
        }
        return;
      }
      if (el.hasAttribute("data-onb-copy-diag")) {
        const ok = await copyText(onbDiagnosticText());
        if (ok) {
          onb.copiedDiag = true;
          toast(tx("collie.onb.toast.diagOk", "诊断信息已复制"));
          clearTimeout(onb.diagTimer);
          onb.diagTimer = setTimeout(() => {
            onb.copiedDiag = false;
            try { renderSuper({ force: true }); } catch {}
          }, 1800);
          try { renderSuper({ force: true }); } catch {}
        } else {
          toast(tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn");
        }
        return;
      }
      if (el.hasAttribute("data-onb-goto-pick")) {
        // With zero installed router engines the checklist (none phase) is the
        // useful destination; otherwise the engine picker.
        onb.phaseOverride = onbEngineRows().length ? "pick" : "none";
        try { renderSuper({ force: true }); } catch {}
        return;
      }
    } catch (err) {
      try { toast(err?.message || tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn"); } catch {}
    }
  }

  function onbWatchLaunch(kind, errSig0) {
    if (onb.launchTimer) { clearInterval(onb.launchTimer); onb.launchTimer = 0; }
    const startedAt = Date.now();
    onb.launchErrSig = errSig0 || "";
    onb.launchTimer = setInterval(() => {
      const err = onbError();
      const sig = err ? [err.code, err.kind || "", err.at || ""].join("~") : "";
      // Only a NEW error (different code/at from the pre-launch snapshot) settles
      // into the fail phase; a stale error from the previous attempt is ignored.
      if (err && sig !== onb.launchErrSig) { onbLaunchSettled(); return; }
      const r = sup.router || {};
      const rk = onbWebKind(r.kind);
      const target = onbWebKind(kind);
      if ((r.alive || r.status === "starting" || r.status === "working") && (!target || !rk || rk === target)) {
        onbLaunchSettled();
        return;
      }
      if (Date.now() - startedAt > 90000) onbLaunchSettled();
    }, 1000);
  }
  function onbLaunchSettled() {
    if (onb.launchTimer) { clearInterval(onb.launchTimer); onb.launchTimer = 0; }
    onb.launching = false;
    onb.launchAction = "";
    try { renderSuper({ force: true }); } catch {}
  }

  async function onbLaunchEngine(kind, model, opts = {}) {
    const wk = onbWebKind(kind);
    if (onb.launching || !wk) return;
    onb.launching = true;
    onb.launchKind = wk;
    onb.launchAction = opts.launchAction || (opts.switched ? "alt" : "launch");
    onb.phaseOverride = "";
    const err0 = onbError();
    const errSig0 = err0 ? [err0.code, err0.kind || "", err0.at || ""].join("~") : "";
    try { renderSuper({ force: true }); } catch {}
    onbWatchLaunch(wk, errSig0);
    const engineName = onbEngineName(wk);
    toast(opts.switched
      ? tx("collie.onb.toast.switched", "已切换到 {engine}，正在启动…", { engine: engineName })
      : tx("collie.onb.toast.launchStarted", "正在用 {engine} 启动 Collie…", { engine: engineName }));
    try {
      await api("/api/super/router/engine", {
        method: "POST",
        body: { kind: wk, model: model || "", effort: "", confirm: true },
      });
    } catch (err) {
      onbLaunchSettled();
      toast(err?.message || tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn");
      return;
    }
    try { await loadOnboarding(true, true); } catch {}
    try { const snap = await api("/api/super"); applyLiveSuper(snap); } catch {}
    try { renderSuper({ force: true }); } catch {}
  }

  async function onbRetryLaunch() {
    if (onb.launching) return;
    const err = onbError();
    const kind = onbWebKind(err?.kind || onb.data?.current || onb.launchKind || onb.selectedKind);
    if (!kind) return;
    onb.launching = true;
    onb.launchKind = kind;
    onb.launchAction = "retry";
    onb.phaseOverride = "";
    const errSig0 = err ? [err.code, err.kind || "", err.at || ""].join("~") : "";
    try { renderSuper({ force: true }); } catch {}
    onbWatchLaunch(kind, errSig0);
    try {
      await api("/api/super/router/restart", { method: "POST", body: {} });
    } catch (err2) {
      onbLaunchSettled();
      toast(err2?.message || tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn");
      return;
    }
    try { await loadOnboarding(true, true); } catch {}
    try { const snap = await api("/api/super"); applyLiveSuper(snap); } catch {}
    try { renderSuper({ force: true }); } catch {}
  }

  async function onbRescan() {
    if (onb.scanning) return;
    onb.scanning = true;
    try { renderSuper({ force: true }); } catch {}
    try {
      const d = await api("/api/super/onboarding/detect", { method: "POST" });
      if (d && Array.isArray(d.clis)) {
        onb.data = d;
        onb.loadState = "ok";
        const kinds = (d.engines || []).map((e) => e.kind).filter(Boolean);
        if (!onb.selectedKind || !kinds.includes(onb.selectedKind)) {
          const cur = onbWebKind(d.current);
          onb.selectedKind = cur && kinds.includes(cur) ? cur : (kinds[0] || "");
        }
        onb.selectedModel = "";
        onb.modelsLoaded = {};
        await Promise.all(kinds.map((kind) => ensureOnbModels(kind)));
        const n = kinds.length;
        toast(n
          ? tx("collie.onb.toast.rescanDone", "检测完成：发现 {n} 个可用引擎", { n })
          : tx("collie.onb.toast.rescanNone", "仍未检测到可用的本机 CLI"));
      } else {
        toast(tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn");
      }
    } catch (err) {
      toast(err?.message || tx("collie.onb.toast.actionFailed", "操作失败，请稍后重试"), "attn");
    } finally {
      onb.scanning = false;
      try { renderSuper({ force: true }); } catch {}
    }
  }

  // Marker-owned composer gating: only this module ever sets/clears the
  // data-onbgated markers, so bindComposer's private sending state and the
  // normal placeholder are never fought over.
  function applyOnbComposer(phase) {
    const form = $("#super-composer");
    const input = $("#super-input");
    if (!form || !input) return;
    const send = (typeof $(".send", form) === "object" && $(".send", form)) || (form.querySelector ? form.querySelector(".send") : null);
    const gated = phase === "pick" || phase === "none" || phase === "fail";
    if (gated) {
      const ph = ONB_COMPOSER_PH[phase];
      input.disabled = true;
      if (input.dataset) input.dataset.onbGated = "1";
      input.placeholder = tx(ph.key, ph.zh);
      if (send) {
        send.disabled = true;
        if (send.dataset) send.dataset.onbGated = "1";
      }
      if (form.classList && form.classList.add) form.classList.add("is-onb-gated");
    } else if (input.dataset && input.dataset.onbGated === "1") {
      delete input.dataset.onbGated;
      input.disabled = false;
      input.placeholder = tx("collie.inputPlaceholder", "告诉 Collie 你要做什么…");
      if (send) {
        if (send.dataset) delete send.dataset.onbGated;
        send.disabled = false;
      }
      if (form.classList && form.classList.remove) form.classList.remove("is-onb-gated");
    } else if (form.classList && form.classList.remove) {
      form.classList.remove("is-onb-gated");
    }
  }

  function renderSuper(opts) {
    const force = opts === true || !!opts?.force;
    const forceBottom = !!opts?.scrollBottom;
    const wantUnreadAnchor = !!opts?.unreadAnchor;
    const restore = opts?.restore || null;
    const box = $("#super-thread"), wk = $("#super-working"), crew = $("#crew");
    const scroller = box.parentElement;
    const drawerSideBySide = isDesktopThreadSideBySide();
    const activeInlineMain = (() => {
      const f = getActiveInlineFocus();
      return f && !f.inDrawer ? f : null;
    })();
    const drawerFreezeMain = !forceBottom && (drawerSideBySide || (!restore && !!activeInlineMain));
    const holdRestore = !forceBottom && (restore || collieLayoutLock?.snap || (activeCollieRestore && performance.now() < activeCollieRestore.until ? activeCollieRestore : null));
    const initialBottomLock = !forceBottom && !holdRestore && !activeThreadRoot
      && (collieInitialAnchor?.mode === "bottom" || (collieInitialAnchor?.mode === "unread-auto" && collieInitialAnchor.atBottom))
      && performance.now() <= collieInitialAnchor.until;
    const stickBottomLock = !forceBottom && !holdRestore && !activeThreadRoot
      && performance.now() < collieForceBottomUntil;
    const needDistRead = !forceBottom && !drawerFreezeMain && !holdRestore && !initialBottomLock && !stickBottomLock;
    const distBefore = needDistRead ? (scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight) : 0;
    const atBottom = forceBottom ? true : drawerFreezeMain ? false : holdRestore ? !!holdRestore.atBottom : (initialBottomLock || stickBottomLock || distBefore <= AT_BOTTOM_PX);
    if (forceBottom) {
      setCollieBottomStick(true);
      collieForceBottomUntil = performance.now() + 4000;
    } else if (drawerFreezeMain) {
      collieForceBottomUntil = 0;
    } else if (holdRestore && !holdRestore.atBottom) {
      setCollieBottomStick(false);
      collieForceBottomUntil = 0;
    }
    const jumping = !!activeJump || flashEntry.until > Date.now();
    const shouldApplyUnreadAnchor = (wantUnreadAnchor || !unreadAnchorApplied) && !forceBottom && !holdRestore && !activeThreadRoot && !activeJump && view === "collie";
    const needLiveAnchor = !atBottom && !holdRestore && !jumping && !shouldApplyUnreadAnchor && collieInitialAnchor?.mode !== "unread" && collieInitialAnchor?.mode !== "unread-auto";
    let liveAnchor = null;
    let liveAnchorCaptured = false;
    const ensureLiveAnchor = () => {
      if (!needLiveAnchor || liveAnchorCaptured) return liveAnchor;
      liveAnchorCaptured = true;
      liveAnchor = (activeInlineMain?.entryId ? captureEntryAnchor(scroller, activeInlineMain.entryId, { pinScreen: true }) : null)
        || captureCollieAnchor(scroller);
      return liveAnchor;
    };
    const prevScrollTop = needLiveAnchor ? scroller.scrollTop : 0;
    const wasWorking = !wk.hidden, prevBusy = wasWorking ? wk.textContent : "";
    const r = sup.router || {};
    const allEntries = chatEntries();
    reconcileStaleReplyTo(allEntries);
    for (const e of allEntries) {
      if (e.id && e.pick && pickedReplyOpts.has(e.id) && !pickedReplyOpts.get(e.id)?.sending) {
        pickedReplyOpts.delete(e.id);
      }
    }
    setText($("#router-kind"), KIND_LABEL[r.kind] || r.kind || "");
    const st = $("#router-status");
    const stCls = "status " + collieDot(r.status);
    if (st.className !== stCls) st.className = stCls;
    setHTML(st, `<span class="dot ${esc(collieDot(r.status))}"></span>${esc(r.replied ? tx("collie.st.wrapping", "在收尾") : collieStatus(r.status))}`);
    // While Collie is busy on a human turn (or blocked/dreaming), show the indicator
    // where its next message will appear; quiet background inspections stay in header,
    // and desktop side-by-side focus drawer keeps the left stream calm without a mirrored thinking row.
    const rawBusyInfo = resolveSuperBusy(r, allEntries, opts || {});
    const busyInfo = drawerSideBySide ? null : rawBusyInfo;
    const busy = busyInfo?.text || null;
    const busyChanged = (busy || "") !== prevBusy;
    if (busyChanged) ensureLiveAnchor();
    st.hidden = !!busy;
    if (busy) {
      if (wk.className !== busyInfo.cls) wk.className = busyInfo.cls;
      if (wk.getAttribute?.("role") !== "status") {
        wk.setAttribute?.("role", "status");
        wk.setAttribute?.("aria-live", "polite");
        wk.setAttribute?.("aria-atomic", "true");
      }
      if (busy !== prevBusy) {
        const curTextEl = wasWorking ? wk.querySelector?.(".wk-t") : null;
        if (curTextEl) {
          curTextEl.textContent = busy;
          const swapTarget = curTextEl.parentElement?.classList?.contains?.("wk-wrap") ? curTextEl.parentElement : curTextEl;
          if (view === "collie" && !document.hidden && !prefersReducedMotion()) {
            swapTarget.classList?.remove("is-swap");
            if (wk._swapRAF && typeof cancelAnimationFrame === "function") cancelAnimationFrame(wk._swapRAF);
            if (wk._swapTimer) { clearTimeout(wk._swapTimer); wk._swapTimer = 0; }
            const armSwap = () => {
              wk._swapRAF = 0;
              swapTarget.classList?.add("is-swap");
              wk._swapTimer = setTimeout(() => {
                wk._swapTimer = 0;
                swapTarget.classList?.remove("is-swap");
              }, 520);
            };
            if (typeof requestAnimationFrame === "function") {
              wk._swapRAF = requestAnimationFrame(armSwap);
            } else {
              armSwap();
            }
          }
        } else {
          wk.innerHTML = `<span class="avatar">${collieAvatarImgHTML()}</span><span class="wk-wrap"><span class="wk-t">${esc(busy)}</span></span>`;
        }
      }
      if (!wasWorking && view === "collie" && !document.hidden && !prefersReducedMotion()) {
        if (wk.dataset) wk.dataset.entering = "1";
        if (wk._enterTimer) clearTimeout(wk._enterTimer);
        wk._enterTimer = setTimeout(() => {
          wk._enterTimer = 0;
          if (wk.dataset) delete wk.dataset.entering;
        }, 540);
      }
    } else {
      if (wk._enterTimer) { clearTimeout(wk._enterTimer); wk._enterTimer = 0; }
      if (wk._swapTimer) { clearTimeout(wk._swapTimer); wk._swapTimer = 0; }
      if (wk._swapRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(wk._swapRAF); wk._swapRAF = 0; }
      if (wk.dataset) delete wk.dataset.entering;
      wk.querySelector?.(".wk-wrap.is-swap")?.classList?.remove("is-swap");
    }
    wk.hidden = !busy;
    setText($("#router-queue"), sup.paused ? tx("collie.paused", "已暂停投递") : routerQueued() ? tx("collie.queued", "{n} 条排队中", { n: routerQueued() }) : "");
    const cx = $("#router-ctx");
    setText(cx, r.handover ? tx("collie.handover", "正在交接记忆…") : r.alive && r.context ? tx("collie.ctx", "上下文 {pct}%", { pct: r.context }) : "");
    cx.classList.toggle("warn", !!r.handover || (!!r.alive && Number(r.context) >= 75));
    const cxTitle = r.rotate_at > 0 ? tx("collie.ctxTitleAuto", "用到 {pct}% 时，Collie 会把要记住的事写进 memory/，然后换一个新会话", { pct: r.rotate_at }) : tx("collie.ctxTitleOff", "自动换会话已关闭（自动化 → 设置）");
    if (cx.title !== cxTitle) cx.title = cxTitle;
    renderRouterModel(r);
    renderCollieHead(r);
    const topBarChanged = renderRouterPendingBars(ensureLiveAnchor);
    if (topBarChanged) syncCollieTopHeight();
    const pauseLabel = sup.paused ? tx("collie.menuResume", "恢复投递") : tx("collie.menuPause", "暂停投递");
    $$('[data-act="pause"]').forEach((b) => setText(b, pauseLabel));

    const active = sup.workers.filter((w) => !w.ended);
    if (view === "collie" && !cachePreAuth) renderTarget();
    const prevCrewScroll = crew.scrollLeft || 0;
    const crewChanged = patchCrewStrip(crew, active, ensureLiveAnchor);
    if (crewChanged) {
      if (prevCrewScroll > 0) crew.scrollLeft = prevCrewScroll;
      syncCrewCompact(crew);
      crew._syncScrollFade?.();
      syncCollieTopHeight();
    }

    const isEmptyChat = !sup.entries.length && !pendingSays.length;
    // #t16604 Style A onboarding gate: only the real Collie view after the
    // pre-auth cache boot, and only when the conversation has no real
    // user/Collie turns (system/wake/error events do not count). Every other
    // render path (VM harnesses with view=null, pre-auth paint, active chats)
    // keeps the exact legacy __hello__/thread rendering.
    const onbHistoryFreeNow = onbHistoryFree(allEntries);
    const onbActiveNow = view === "collie" && !cachePreAuth && onbActive(onbHistoryFreeNow);
    if (onbActiveNow && onb.loadState === "") loadOnboarding();
    applyOnbComposer(onbActiveNow ? onbPhase() : "inactive");
    let curThreadInfo = { threads: new Map(), allThreads: new Map(), msgToRoot: new Map(), allMsgToRoot: new Map() };
    const pendList = activePending();
    const pinList = activePinned();
    const needs = state.agents.filter(isAgentAskVisible);
    if (!cachePreAuth) {
      for (const a of needs) {
        const got = superAsks.get(a.pane_id);
        if (!got || Date.now() - got.at > 4000) loadSuperAsk(a.pane_id);
      }
    }

    if (!isEmptyChat) {
      const unreadNow = computeUnreadInfo(allEntries, readCursorId);
      const markerStale = !sessionUnreadMarkerId || (entryIdNum(readCursorId) > 0 && entryIdNum(sessionUnreadMarkerId) <= entryIdNum(readCursorId));
      if (shouldApplyUnreadAnchor) {
        sessionUnreadMarkerId = unreadNow.firstUnreadId;
      } else if (markerStale && (!atBottom || document.hidden) && unreadNow.firstUnreadId) {
        sessionUnreadMarkerId = unreadNow.firstUnreadId;
      }
      curThreadInfo = computeReplyThreads(allEntries);
      if (activeThreadRoot && !curThreadInfo.allThreads.has(activeThreadRoot) && activeThreadAnchor) {
        const migrated = curThreadInfo.allMsgToRoot.get(activeThreadAnchor);
        if (migrated && curThreadInfo.allThreads.has(migrated)) {
          if (tdDraftRoot === activeThreadRoot) tdDraftRoot = migrated;
          activeThreadRoot = migrated;
        }
      }
    }
    const finishSuperTopics = () => {
      if (!isEmptyChat) {
        syncTopicReadFromMainViewport({ threadInfo: curThreadInfo, entries: allEntries, allowDwellArm: true, skipRender: true });
      } else {
        ensureTopicReadSeeded(allEntries);
      }
      renderCollieThreadsMenu(curThreadInfo, allEntries);
    };

    const curDayStamp = dayBounds();
    const openFilePathNow = !$("#file-view")?.hidden ? (fvCur?.reqPath || "") : "";
    // Fast structural key for #super-thread body: skip item diffing when completely unchanged.
    const nextBodyKey = [
      curLang(),
      isEmptyChat ? "E" : "L",
      entriesFingerprint(allEntries),
      sessionUnreadMarkerId || "",
      olderShowRow ? 1 : 0,
      curDayStamp,
      sup.hasPending ? 1 : 0,
      pendList.map((p) => p.id).join(","),
      dismissedLocal.size ? [...dismissedLocal].join(",") : "",
      pickedReplyOpts.size ? [...pickedReplyOpts.entries()].map(([k, v]) => `${k}:${v.sending ? 1 : 0}:${v.state || "picked"}:${v.inPlace ? 1 : 0}:${v.text}`).join(",") : "",
      openInlineDecisionId || "",
      replyTo?.mode === "supplement" ? (replyTo.entry || "") : "",
      inlineDraftDotsFingerprint(),
      pinList.map((p) => p.id).join(","),
      clapLocalFingerprint(),
      downvoteLocalFingerprint(),
      superThreadWorkerFingerprint(),
      superAsksGen,
      onbActiveNow ? onbBodyPart() : "onb-off",
      shouldShowMobileNudge() ? 1 : 0,
      morningNudge.status || "",
    ].join("|");

    lastSuperFastSig = computeSuperFastSig(allEntries);
    if (view === "collie" && !cachePreAuth) {
      const nbSig = [
        sup.entries.length,
        sup.entries[sup.entries.length - 1]?.id || "",
        workerStateFingerprint(),
        pendList.map((p) => p.id).join(","),
      ].join("|");
      scheduleNotebookRefresh(nbSig);
    }

    const progSeqBefore = programmaticScrollSeq;
    const prevInRenderSuper = _inRenderSuper;
    _inRenderSuper = true;
    let newTailCollieEl = null;
    let pendingOptFlips = null;
    try {
    if (!force && nextBodyKey === superBodyKey && (!canPatchSuperDom(box) || box.firstElementChild)) {
      renderPendingBar({ skipJump: true });
      syncActiveFileMarks(box, openFilePathNow);
      if (!busyChanged && !crewChanged && !topBarChanged && !shouldApplyUnreadAnchor && !holdRestore && !forceBottom) {
        syncActiveThreadMarks(curThreadInfo, { skipMenu: true });
        if (activeThreadRoot) syncThreadDrawer();
        updateSuperJump();
        return;
      }
      syncActiveThreadMarks(curThreadInfo, { skipMenu: true });
      if (activeThreadRoot) syncThreadDrawer();
    } else {
      const items = [];
      if (olderShowRow) {
        items.push({ key: "__earlier__", sig: "earlier|" + curLang(), render: () => earlierRowHTML("loading") });
      }
      if (onbActiveNow) {
        items.push({
          key: "__onboarding__",
          sig: onbItemSig(),
          render: renderOnboardingItem,
        });
      } else if (isEmptyChat) {
        items.push({
          key: "__hello__",
          sig: "hello|" + curLang() + "|av:" + identityProfile.rev + "|mn:" + (shouldShowMobileNudge() ? 1 : 0),
          render: () => `<div class="hello">${collieAvatarImgHTML()}
          <h3>${esc(tx("collie.welcomeTitle", "一个入口，管一群 agent"))}</h3>
          <p>${esc(tx("collie.welcomeDesc", "把事情告诉 Collie。它会理解上下文、拆好活，交给 Claude、Codex、Antigravity 或 Cursor 在你的机器上并行去做，只在需要你决定或验收时出声。"))}</p>
          <div class="ideas">
            <button data-idea="${esc(tx("collie.idea1Text", "帮我同时做两件事：一边看当前项目最近的改动和未解决的报错，一边查一下待办里今天最紧要的事项，两路做完合一份简短结论给我。"))}">${esc(tx("collie.idea1Label", "同时查两件事，把结论合给我"))}</button>
            <button data-idea="${esc(tx("collie.idea2Text", "帮我打开每天早上 9 点的 30 秒晨报：只汇总还在推进的事、刚做完的结论和需要我拍板的项，没事就别打扰我。"))}">${esc(tx("collie.idea2Label", "每天 9 点给我发 30 秒晨报"))}</button>
            <button data-idea="${esc(tx("collie.idea3Text", "记住两条我的习惯，写进长期记忆：以后汇报先给结论再给细节；改完代码先自己跑验证，没把握的改动先问我再动手。"))}">${esc(tx("collie.idea3Label", "记住我的规矩，以后照着办"))}</button>
          </div>${renderMobileNudgeHtml("onb")}</div>`,
        });
      } else {
        let prev = "", lastAt = 0;
        let prevCollieInfo = null;
        let lastUser = "", sinceUser = 0, lastEvent = "", lastEventId = "", lastCollie = "", sinceCollie = 0;
        const threadInfo = curThreadInfo;
        const pendIds = new Set(pendList.map((p) => p.id));
        const pinIds = new Set(pinList.map((p) => p.id));
        const openFilePath = !$("#file-view")?.hidden ? (fvCur?.reqPath || "") : "";
        const workerByNameMap = getWorkerLookup().byName;
        const findWorkerEventBefore = (worker, idx) => {
          if (!worker) return "";
          for (let j = idx - 1; j >= 0; j--) {
            const p = allEntries[j];
            if (p.role !== "event" || p.ref !== worker || !p.id) continue;
            if (p.ref === ROUTER && p.tone === "info") continue;
            if (workerChatter(p)) continue;
            return p.id;
          }
          return "";
        };
        const analyzeQuote = (e, idx) => {
          const q = e.re;
          if (!q) return null;
          if (q.entry && q.entry === lastUser && !sinceUser) return null;
          if (e.role === "collie" && q.entry && q.entry === lastUser && prev === "collie" && prevCollieInfo?.re?.entry === q.entry) return null;
          if (q.entry && q.entry === lastCollie && !sinceCollie) return null;
          if (q.entry && q.entry === lastEventId) return null;
          if (!q.entry && q.worker && q.worker === lastEvent) return null;
          const targetId = q.entry || (q.worker ? findWorkerEventBefore(q.worker, idx) : "");
          const k = entryKey(e);
          const tr = threadInfo.allMsgToRoot.get(k) || "";
          const trTh = tr ? threadInfo.allThreads.get(tr) : null;
          const isWorkerQuote = !!(q.worker || threadInfo.workerReportOf?.has(k) || (targetId && threadInfo.byId.get(targetId)?.role === "event"));
          const openRoot = !isWorkerQuote && trTh && trTh.totalCount >= 2 ? tr : "";
          return { q, targetId, openRoot, sig: `${targetId}|${openRoot}|${q.who || ""}|${q.worker || ""}|${q.text || ""}` };
        };
        const renderQuoteHtml = (qi, e) => {
          if (!qi) return "";
          const { q, targetId, openRoot } = qi;
          const body = `<span class="re-who">${esc(q.who)}</span>${esc(plainLine(q.text))}`;
          if (targetId) {
            return `<a class="re" href="#" data-goto="${esc(targetId)}"${openRoot ? ` data-thread-root="${esc(openRoot)}"` : ""} title="${esc(q.text)}">${body}</a>`;
          }
          if (q.worker) {
            return `<a class="re" href="#" data-goto-worker="${esc(q.worker)}" data-before="${esc(e.id || "")}" title="${esc(q.text)}">${body}</a>`;
          }
          return `<div class="re" title="${esc(q.text)}">${body}</div>`;
        };
        const renderThreadEntryBtn = renderSuperThreadEntryBtn;
        const inPlaceByTarget = new Map();
        for (let ii = 0; ii < allEntries.length; ii++) {
          const x = allEntries[ii];
          if (x && x.role === "user" && x.in_place && x.re?.entry) {
            let arr = inPlaceByTarget.get(x.re.entry);
            if (!arr) { arr = []; inPlaceByTarget.set(x.re.entry, arr); }
            arr.push(x);
          }
        }
        const renderInPlaceReceipts = (e, eKey) => {
          const list = e?.id ? inPlaceByTarget.get(e.id) : null;
          if (!list || !list.length) return "";
          let shown = list;
          if (e.role === "collie" && Array.isArray(e.options) && e.options.length > 0) {
            const localPick = pickedReplyOpts.get(e.id);
            const pickText = (localPick?.inPlace ? localPick.text : e.pick?.in_place ? e.pick.text : "").trim();
            let skipped = false;
            shown = list.filter((r) => {
              if (!skipped && pickText && (threadEntryPlainText(r).trim() || String(r.text || "").trim()) === pickText) {
                skipped = true;
                return false;
              }
              return true;
            });
          }
          if (!shown.length) return "";
          const rootId = threadInfo.allMsgToRoot.get(eKey) || e.id;
          return `<div class="inplace-receipts">${shown.map((r) => {
            const rk = entryKey(r);
            const full = threadEntryPlainText(r).trim() || plainLine(r.text || "");
            const sum = plainLine(full);
            const atStr = r.at ? hhmm(r.at) : "";
            return `<button type="button" class="inplace-receipt${r.pending ? " is-sending" : ""}" data-open-thread="${esc(rootId)}" data-focus-msg="${esc(rk)}" title="${esc(full)}">${ICON_RECEIPT_CHK}<span class="ir-val">${esc(sum)}</span>${atStr ? `<span class="ir-time">· ${esc(atStr)}</span>` : ""}</button>`;
          }).join("")}</div>`;
        };
        const entryById = new Map();
        for (let i = 0; i < allEntries.length; i++) {
          if (allEntries[i]?.id) entryById.set(allEntries[i].id, allEntries[i]);
        }
        const seenDayKeys = new Set();
        for (let ei = 0; ei < allEntries.length; ei++) {
          const e = allEntries[ei];
          if (isHiddenSuperEntry(e)) continue;
          const eKey = entryKey(e) || ("__idx:" + ei);
          if (sessionUnreadMarkerId && e.id === sessionUnreadMarkerId) {
            const uId = e.id;
            items.push({
              key: "__unread__",
              sig: `unread:${curLang()}:${uId}`,
              render: () => `<div class="unread-sep" id="unread-sep" data-first-unread="${esc(uId)}" role="separator" aria-label="${esc(tx("collie.unreadSep", "以下为未读消息"))}"><span>${esc(tx("collie.unreadSep", "以下为未读消息"))}</span></div>`,
            });
            prev = "";
            prevCollieInfo = null;
          }
          const at = +new Date(e.at) || 0;
          const talk = e.role === "user" || e.role === "collie";
          const curDayKey = at ? localDayKey(at) : "";
          const newDay = !!(at && lastAt && curDayKey !== localDayKey(lastAt));
          if (newDay) {
            const dLabel = daySepLabel(at);
            const dKey = seenDayKeys.has(curDayKey) ? `__day:${curDayKey}:${eKey}` : `__day:${curDayKey}`;
            seenDayKeys.add(curDayKey);
            items.push({
              key: dKey,
              sig: `day:${curLang()}:${dLabel}`,
              render: () => `<div class="day-sep" data-day="${esc(curDayKey)}" role="separator" aria-label="${esc(dLabel)}"><span>${esc(dLabel)}</span></div>`,
            });
            prev = "";
            prevCollieInfo = null;
          } else if (at && talk && (!lastAt || at - lastAt > 10 * 60e3)) {
            const tLabel = sepTime(at);
            items.push({
              key: "__tsep:" + eKey,
              sig: `tsep:${tLabel}`,
              render: () => `<div class="time-sep">${esc(tLabel)}</div>`,
            });
            prev = "";
            prevCollieInfo = null;
          }
          if (at) lastAt = at;
          const pinned = !!(e.id && pinIds.has(e.id));
          const eRoot = eKey ? (threadInfo.allMsgToRoot.get(eKey) || "") : "";
          const showEntry = !!(eKey && threadInfo.showEntryOn.has(eKey));
          const teRoot = showEntry ? (threadInfo.msgToRoot.get(eKey) || "") : "";
          const teCount = teRoot ? (threadInfo.threads.get(teRoot)?.replyCount || 0) : 0;
          const qi = (e.role === "user" || e.role === "collie") ? analyzeQuote(e, ei) : null;
          const hasDecisionCard = e.role === "collie" &&
            ((Array.isArray(e.options) && e.options.length > 0) || !!e.check);
          const hasSourceBadge = !!cleanSourceBadgeLabel(e.source_label);
          const curCollieInfo = e.role === "collie" ? {
            role: "collie",
            key: eKey,
            at,
            re: e.re || null,
            hasDecisionCard,
            hasSourceBadge,
            quoteVisible: !!qi,
          } : null;
          const boundary = e.role === "collie"
            ? collieGroupBoundary(prevCollieInfo, curCollieInfo)
            : { join: false, reason: "not-collie" };
          const cont = e.role === "collie" && prev === "collie" && boundary.join;
          prev = e.role;
          if (e.role === "collie") {
            prevCollieInfo = {
              role: "collie",
              key: eKey,
              at,
              re: e.re || null,
              hasDecisionCard,
              hasThreadEntry: !!(teRoot && teCount > 0),
            };
          } else {
            prevCollieInfo = null;
          }

          if (e.role === "user") {
            const qSig = qi ? qi.sig : "";
            const srcSig = `${e.source_label || ""}\x1f${e.source_url || ""}\x1f${e.source_handoff ? 1 : 0}`;
            const inPlaceHtml = renderInPlaceReceipts(e, eKey);
            const vidVerSig = VIDEO_EXT.test(e.text || "") ? `|vf:${failedMediaVideosVer}` : "";
            const msgSig = `u:${curLang()}:${qSig}|${srcSig}|${inPlaceHtml}${vidVerSig}|${e.text || ""}`;
            const sig = `u|${e.id || ""}|${at}|${pinned ? 1 : 0}|${eRoot}|${teRoot}:${teCount}|${curDayStamp}|${msgSig}`;
            const renderFoot = () => {
              const entryBtn = renderThreadEntryBtn(eKey, teRoot, teCount);
              const acts = mineActs(e, at, pinned, entryBtn ? "" : eRoot);
              return entryBtn ? `<div class="msg-foot">${entryBtn}${acts}</div>` : acts;
            };
            items.push({
              key: eKey,
              role: "user",
              sig,
              msgSig,
              canPromoteInPlace: true,
              entryId: e.id || "",
              pinned,
              rootId: eRoot,
              teRoot,
              teCount,
              at,
              renderFoot,
              render: () => {
                const pinBadge = pinned ? `<div class="pin-ind">${ICON_PIN}<span>${esc(tx("collie.pinned", "已钉住"))}</span></div>` : "";
                const srcBadgeHtml = renderSourceBadgeHtml(e);
                const rootAttr = eRoot ? ` data-thread-root="${esc(eRoot)}"` : "";
                const parts = parseUserParts(e.text);
                const quoteHtml = renderQuoteHtml(qi, e);
                const mediaHtml = renderUserAttachments(parts);
                const idTitleAttrs = `data-id="${esc(e.id)}"${at ? ` title="${esc(fullTime(at))}"` : ""}`;
                const quoteCls = quoteHtml ? " has-quote" : "";
                if (mediaHtml && !parts.hasBubbleContent) {
                  return `<div class="mine is-media-only${quoteCls}${pinned ? " is-pinned" : ""}"${rootAttr}>${pinBadge}${srcBadgeHtml}${quoteHtml}<div class="msg user is-media-only" ${idTitleAttrs}>${mediaHtml}</div>${inPlaceHtml}${renderFoot()}</div>`;
                }
                return `<div class="mine${mediaHtml ? " has-media" : ""}${quoteCls}${pinned ? " is-pinned" : ""}"${rootAttr}>${pinBadge}${srcBadgeHtml}${quoteHtml}${mediaHtml}<div class="msg user" ${idTitleAttrs}>${parts.textHtml}</div>${inPlaceHtml}${renderFoot()}</div>`;
              },
            });
            lastUser = eKey; sinceUser = 0; lastEvent = ""; lastEventId = ""; sinceCollie++;
          } else if (e.role === "collie") {
            const qSig = qi ? qi.sig : "";
            const srcSig = `${e.source_label || ""}\x1f${e.source_url || ""}\x1f${e.source_handoff ? 1 : 0}`;
            const copyOpenTarget = resolveCopyOpenTarget(e, entryById);
            const copyOpenUrl = copyOpenTarget ? copyOpenTarget.url : "";
            const copyOpenHandoff = !!(copyOpenTarget && copyOpenTarget.handoff);
            const copyOpenUsed = !!(copyOpenTarget && isCopyOpenUsed(e.id));
            const hasCoCheck = !!(copyOpenTarget && isPureCheckEntry(e));
            const actsCopyOpenTarget = hasCoCheck ? null : copyOpenTarget;
            const optsSig = hasDecisionCard ? replyOptsSig(e, ei, allEntries, pendIds, hasCoCheck ? { copyOpenTarget } : null) : "";
            const renderOpts = () => (hasDecisionCard ? replyOptsMarkup(e, ei, allEntries, pendIds, hasCoCheck ? { copyOpenTarget } : null) : "");
            const inPlaceHtml = renderInPlaceReceipts(e, eKey);
            const artifactsSig = entryArtifactsSig(e);
            const claps = effectiveClaps(e.id, e);
            const downvoted = effectiveDownvoted(e.id, e);
            const dvNote = downvoted && isDownvoteNoteActive(e.id);
            const msgSig = `c|${curLang()}|${e.id || ""}|${at}|${qSig}|${srcSig}|${artifactsSig}|${e.text || ""}`;
            const sig = `${msgSig}|${curDayStamp}|${cont ? 1 : 0}|${optsSig}|${inPlaceHtml}|${pinned ? 1 : 0}|${eRoot}|${teRoot}:${teCount}|cl:${claps}|dv:${downvoted ? 1 : 0}:${dvNote ? 1 : 0}|co:${copyOpenUrl}:${copyOpenHandoff ? 1 : 0}:${copyOpenUsed ? 1 : 0}:${hasCoCheck ? 1 : 0}|av:${identityProfile.rev}:${peerAvatarVersion}`;
            const renderFoot = () => {
              const entryBtn = renderThreadEntryBtn(eKey, teRoot, teCount);
              const acts = msgActs(e, at, pinned, entryBtn ? "" : eRoot, claps, actsCopyOpenTarget, downvoted, dvNote);
              return entryBtn ? `<div class="msg-foot">${entryBtn}${acts}</div>` : acts;
            };
            items.push({
              key: eKey,
              role: "collie",
              sig,
              msgSig,
              optsSig,
              renderOpts,
              inPlaceHtml,
              canPromoteCollieInPlace: true,
              entryId: e.id || "",
              at,
              cont,
              pinned,
              claps,
              downvoted,
              dvNote,
              copyOpenTarget,
              copyOpenUrl,
              copyOpenHandoff,
              copyOpenUsed,
              hasCoCheck,
              rootId: eRoot,
              teRoot,
              teCount,
              renderFoot,
              render: () => {
                const pinBadge = pinned ? `<div class="pin-ind">${ICON_PIN}<span>${esc(tx("collie.pinned", "已钉住"))}</span></div>` : "";
                const srcBadgeHtml = renderSourceBadgeHtml(e);
                const rootAttr = eRoot ? ` data-thread-root="${esc(eRoot)}"` : "";
                const artifactsHtml = renderEntryArtifacts(e, "");
                const optsHtml = renderOpts();
                const bodyText = e.tone === "quota-switch" && curLang() === "en" ? locEv(e.text) : e.text;
                return `<div class="say${cont ? " cont" : ""}${pinned ? " is-pinned" : ""}${claps > 0 ? " has-claps" : ""}${downvoted ? " has-downvote" : ""}${copyOpenTarget ? " has-copy-open" : ""}${hasCoCheck ? " has-co-check" : ""}"${rootAttr}><span class="avatar">${cont ? "" : collieRowAvatarHTML(e)}</span><div class="msg assistant${e.tone === "quota-switch" ? " is-quota-switch" : ""}" data-id="${esc(e.id)}"${at ? ` title="${esc(fullTime(at))}"` : ""}>${pinBadge}${srcBadgeHtml}${renderQuoteHtml(qi, e)}${renderCollieBody(bodyText, e.files, e.tone === "peer-note")}${artifactsHtml}${optsHtml}${inPlaceHtml}${renderFoot()}</div></div>`;
              },
            });
            sinceUser++; lastEvent = ""; lastEventId = ""; lastCollie = eKey; sinceCollie = 0;
          } else {
            lastEvent = e.ref || "";
            lastEventId = e.id || "";
            const hid = e.ref?.startsWith("h:") ? e.ref.slice(2)
              : (!e.ref && (e.text?.includes("换了一个新会话") || (e.text?.includes("睡一会儿") && e.text?.includes("做梦"))) ? routerHist(e.at)?.id : "");
            const isPeerReq = typeof e.ref === "string" && e.ref.startsWith("peer-req:");
            const isPeerEv = isPeerRef(e.ref);
            const peerEvInfo = !isPeerReq ? parsePeerRef(e.ref) : null;
            const isPeerChatEv = !!peerEvInfo;
            const isWorkerCandidate = !hid && !isPeerReq && !isPeerEv && !!e.ref && e.ref !== ROUTER && !String(e.ref).includes(":") && !String(e.ref).includes("/");
            const isWorkerReportEv = isWorkerCandidate && (String(e.text || "").includes(" 回报：") || String(e.text || "").includes(" reported:"));
            const past = isWorkerCandidate ? workerHist(e.ref, e.at) : null;
            const pane = isWorkerCandidate && !past ? paneOf(e.ref) : null;
            const fallbackPast = isWorkerCandidate && !past && !pane ? (getHistIndex().byName.get(e.ref)?.[0]?.h || null) : null;
            const resolvedPast = past || fallbackPast;
            const knownWorker = isWorkerCandidate ? (workerByNameMap.get(e.ref) || null) : null;
            const canOpenWorker = !!(isWorkerCandidate && (pane || resolvedPast || knownWorker || isWorkerReportEv || e.tone === "spawn"));
            const hTitle = e.text?.includes("做梦") ? tx("collie.evDreamHist", "翻看做梦前的对话") : tx("collie.evHandoverHist", "翻看交接前的对话");
            const evHref = hid ? `#/h/${encodeURIComponent(hid)}`
              : resolvedPast ? `#/h/${encodeURIComponent(resolvedPast.id)}`
              : (!isPeerReq && !isPeerChatEv && pane) ? `#/p/${encodeURIComponent(pane)}`
              : canOpenWorker ? `#/w/${encodeURIComponent(e.ref)}` : "";
            const evTitle = hid ? hTitle
              : (resolvedPast || canOpenWorker) ? tx("collie.evFullRecord", "看它的完整记录")
              : isPeerReq ? tx("collie.evPeerReq", "点击打开狗友审批")
              : isPeerChatEv ? tx("collie.evPeerHistory", "查看与该狗友的往来记录") : "";
            const evTagName = evHref ? "a" : (isPeerReq || isPeerChatEv) ? "button" : "div";
            const tag = evTagName === "a" ? `a href="${evHref}"${evTitle ? ` title="${esc(evTitle)}"` : ""}`
              : evTagName === "button" ? `button type="button"${evTitle ? ` title="${esc(evTitle)}"` : ""}` : "div";
            const w = e.tone === "spawn" ? knownWorker : null;
            const wSt = w ? workerStatus(w) : "";
            const busyW = w && workerBusy(w);
            const stuck = w && !w.ended && wSt === "blocked";
            const erroredW = w && !w.ended && wSt === "error";
            const retryingW = w && !w.ended && wSt === "retrying";
            const whenStr = hhmm(at || e.at);
            if (e.tone === "spawn") {
              const endedErr = !!(w && w.ended && (w.status === "error" || w.status === "failed"));
              const dState = retryingW ? "retrying" : busyW ? "running" : stuck ? "blocked" : (erroredW || endedErr) ? "error" : "done";
              const dlIndHtml = (dState === "running" || dState === "retrying")
                ? `<span class="dl-spin${dState === "retrying" ? " is-attn" : ""}" aria-hidden="true"></span>`
                : `<span class="dl-dot${dState === "blocked" ? " is-attn" : dState === "error" ? " is-danger" : " is-done"}" aria-hidden="true"></span>`;
              const dlStateText = dState === "running" ? tx("dispatch.running", "进行中")
                : dState === "retrying" ? tx("dispatch.retrying", "重试中")
                : dState === "blocked" ? tx("dispatch.blocked", "等你确认")
                : dState === "error" ? tx("dispatch.error", "出错")
                : tx("dispatch.done", "已完成");
              const dlStateCls = dState === "running" ? " is-running"
                : (dState === "blocked" || dState === "retrying") ? " is-attn"
                : dState === "error" ? " is-danger"
                : "";
              const liveA = pane ? find(pane) : null;
              const rawLbl = (w?.label || "").trim()
                || (past?.label || "").trim()
                || (liveA ? agentLabelOf(liveA) : "")
                || (e.ref || "").trim();
              let dlLabel = rawLbl;
              if (!dlLabel) {
                const mSp = /^(?:派出|续上)\s+([^\s（(：:]+)/.exec(String(e.text || "").trim());
                dlLabel = mSp ? mSp[1] : locEv(e.text);
              }
              const intentTip = w?.task ? extractCleanIntent(w.task, dlLabel) : "";
              const tipParts = [
                e.ref && dlLabel !== e.ref ? `${dlLabel} (${e.ref})` : dlLabel,
                w?.kind ? (KIND_LABEL[w.kind] || w.kind) : "",
                intentTip,
                whenStr,
              ].filter(Boolean);
              const dlTitle = tipParts.join(" · ") || evTitle;
              const cls = `event is-dispatch state-${dState}`;
              const msgSig = `sp|${curLang()}|${e.id || ""}|${e.ref || ""}|${evTagName}|${dlLabel}`;
              const sig = `${msgSig}|${evHref}|${dlTitle}|${dState}|${dlStateText}`;
              const dlTag = evTagName === "a" ? `a href="${evHref}"${dlTitle ? ` title="${esc(dlTitle)}"` : ""}`
                : evTagName === "button" ? `button type="button"${dlTitle ? ` title="${esc(dlTitle)}"` : ""}`
                : `div${dlTitle ? ` title="${esc(dlTitle)}"` : ""}`;
              items.push({
                key: eKey,
                sig,
                msgSig,
                canPromoteEventInPlace: true,
                isDispatch: true,
                tagName: evTagName,
                href: evHref,
                title: dlTitle,
                cls,
                dlIndHtml,
                dlLabel,
                dlStateText,
                dlStateCls,
                render: () => {
                  const idAttr = e.id ? ` data-id="${esc(e.id)}"` : "";
                  const refAttr = e.ref ? ` data-ref="${esc(e.ref)}"` : "";
                  const chev = evHref ? `<svg class="dl-chev" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 3.75L10.25 8 6 12.25"/></svg>` : "";
                  return `<${dlTag} class="${cls}"${idAttr}${refAttr}><span class="dl-spine" aria-hidden="true">${dlIndHtml}</span><span class="dl-inline"><span class="dl-label">${esc(dlLabel)}</span><span class="dl-sep" aria-hidden="true">·</span><span class="dl-state${dlStateCls}">${esc(dlStateText)}</span>${chev}</span></${evTagName}>`;
                },
              });
            } else {
              const tone = e.tone === "blocked" ? "blocked" : e.tone === "done" ? "done" : e.tone === "error" ? "error" : "unknown";
              const wstate = "";
              const hasEvChev = (evTagName === "a" && (canOpenWorker || isWorkerReportEv)) || isPeerChatEv;
              const cls = `event${e.tone === "error" ? " error" : ""}${isPeerReq ? " is-peer-req" : ""}${isPeerChatEv ? " is-peer-chat" : ""}${isWorkerReportEv ? " is-report" : ""}${hasEvChev ? " has-chev" : ""}`;
              const evDisplayText = locEv(e.text);
              const msgSig = `ev|${curLang()}|${e.id || ""}|${e.ref || ""}|${e.tone || ""}|${evTagName}|${whenStr}|${evDisplayText}`;
              const sig = `${msgSig}|${evHref}|${evTitle}|${tone}|${wstate}|${hasEvChev ? 1 : 0}`;
              items.push({
                key: eKey,
                sig,
                msgSig,
                canPromoteEventInPlace: true,
                tagName: evTagName,
                href: evHref,
                title: evTitle,
                cls,
                tone,
                wstate,
                hasEvChev,
                render: () => {
                  const idAttr = e.id ? ` data-id="${esc(e.id)}"` : "";
                  const refAttr = e.ref ? ` data-ref="${esc(e.ref)}"` : "";
                  return `<${tag} class="${cls}"${idAttr}${refAttr}><span class="dot ${tone}"></span><span class="when">${whenStr}</span><span class="ev-text">${esc(evDisplayText)}</span>${wstate ? `<span class="wstate">${esc(wstate)}</span>` : ""}${hasEvChev ? `<span class="ev-chev" aria-hidden="true">›</span>` : ""}</${evTagName}>`;
                },
              });
            }
          }
        }
      }
      if (!onbActiveNow && !isEmptyChat && shouldShowMobileNudge()) {
        let userTurns = 0, collieReplies = 0;
        let lastRole = "";
        for (let i = 0; i < allEntries.length; i++) {
          const e = allEntries[i];
          if (!e || isHiddenSuperEntry(e)) continue;
          if (e.role === "user") { userTurns++; lastRole = "user"; }
          else if (e.role === "collie") { collieReplies++; lastRole = "collie"; }
        }
        const routerChatBusy = (sup.router?.status === "working" || sup.router?.status === "starting") && !sup.router?.replied;
        if (!sup.earlier && userTurns === 1 && collieReplies >= 1 && lastRole === "collie" && !routerChatBusy) {
          const mnHtml = renderMobileNudgeHtml("turn1");
          if (mnHtml) {
            items.push({ key: "__mobile_nudge__", sig: `mn1|${curLang()}`, render: () => mnHtml });
          }
        }
      }
      const morningItem = renderMorningNudgeItem();
      if (morningItem) items.push(morningItem);
      if (needs.length) {
        const needsHtml = `<div class="needs">` + needs.map((a) => {
          const got = superAsks.get(a.pane_id);
          if (got?.a) return superAskHTML(got.a, a);
          return `<a class="need" href="#/p/${encodeURIComponent(a.pane_id)}">
        <span class="dot blocked"></span>
        <span class="body"><div class="name">${esc(tx("collie.blockedNeedsYou", "{name} 等你确认", { name: title(a) }))}</div><div class="sub">${esc(a.name === ROUTER ? tx("collie.blockedRouterSub", "它停在一个对话框上，处理后才能继续") : (KIND_LABEL[a.kind] || a.kind) + " · " + tilde(a.cwd))}</div></span>
        <span class="go">${esc(tx("collie.blockedHandle", "处理 →"))}</span></a>`;
        }).join("") + `</div>`;
        items.push({ key: "__needs__", sig: "needs:" + needsHtml, render: () => needsHtml });
      }
      superBodyKey = nextBodyKey;
      _lastRenderedSuperEntries = allEntries.slice();
      let domMutated = false;
      let domLayoutChanged = false;
      const savedInlineFocus = captureInlineInputFocus(box);
      if (canPatchSuperDom(box)) {
        const collieEl = $("#v-collie");
        const collieVisible = view === "collie" && !document.hidden && !collieEl?.classList?.contains("is-parked");
        const allowEnterAnim = !force && !wantUnreadAnchor && !restore && !olderBusy && !jumping && !opts?.noEnterAnim
          && !shouldApplyUnreadAnchor && !drawerFreezeMain && collieVisible && atBottom
          && !(collieInitialAnchor?.mode === "unread")
          && !(collieInitialAnchor?.mode === "unread-auto" && !collieInitialAnchor.atBottom);
        const earlierPrepend = !force && !!opts?.earlierPrepend && collieVisible && !drawerFreezeMain;
        const allowOptFlip = collieVisible && !drawerFreezeMain && !prefersReducedMotion();
        const res = patchSuperThread(box, items, { onBeforeLayoutMutate: ensureLiveAnchor, allowEnterAnim, earlierPrepend, allowOptFlip, scroller });
        domMutated = res.mutated;
        domLayoutChanged = res.layoutChanged;
        if (res.tailCollieEl) newTailCollieEl = res.tailCollieEl;
        if (res.optCollapseFlips?.length) pendingOptFlips = res.optCollapseFlips;
        if (domMutated) superDomGen++;
      } else {
        const html = items.map((it) => it.render()).join("");
        if (html !== superSig || force) {
          ensureLiveAnchor();
          superSig = html;
          superDomGen++;
          box.innerHTML = html;
          domMutated = true;
          domLayoutChanged = true;
        }
      }
      if (domMutated && savedInlineFocus) {
        restoreInlineInputFocus(box, savedInlineFocus);
      }
      if (domMutated) {
        hydrateRichContent(box);
        renderPendingBar({ skipJump: true });
        syncActiveFileMarks(box, openFilePathNow);
        syncActiveThreadMarks(curThreadInfo, { skipMenu: true });
        if (flashEntry.until > Date.now() && flashEntry.id) {
          const fid = CSS.escape(flashEntry.id);
          const fEl = box.querySelector(`.msg[data-id="${fid}"], .event[data-id="${fid}"]`);
          if (fEl && !fEl.classList.contains("flash")) fEl.classList.add("flash");
          if (fEl && flashEntry.sourceId && flashEntry.sourceId !== flashEntry.id && typeof fEl.querySelector === "function") {
            const sub = fEl.querySelector(`.inplace-receipt[data-focus-msg="${CSS.escape(flashEntry.sourceId)}"]`)
              || fEl.querySelector(".reply-receipt");
            if (sub && !sub.classList.contains("flash")) sub.classList.add("flash");
          }
        }
        if (activeThreadRoot) syncThreadDrawer();
        if (!domLayoutChanged && !busyChanged && !crewChanged && !topBarChanged && !shouldApplyUnreadAnchor && !holdRestore && !forceBottom) {
          updateSuperJump();
          return;
        }
      } else if (!busyChanged && !crewChanged && !topBarChanged && !shouldApplyUnreadAnchor && !holdRestore && !forceBottom) {
        renderPendingBar({ skipJump: true });
        syncActiveFileMarks(box, openFilePathNow);
        syncActiveThreadMarks(curThreadInfo, { skipMenu: true });
        if (activeThreadRoot) syncThreadDrawer();
        updateSuperJump();
        return;
      } else {
        renderPendingBar({ skipJump: true });
        syncActiveFileMarks(box, openFilePathNow);
        syncActiveThreadMarks(curThreadInfo, { skipMenu: true });
        if (activeThreadRoot) syncThreadDrawer();
      }
    }
    if (shouldApplyUnreadAnchor) {
      if (scroller.clientHeight <= 0) {
        updateSuperJump();
        return;
      }
      clearScrollReadTimer();
      const hasEntries = chatEntries().length > 0;
      if (hasEntries) unreadAnchorApplied = true;
      const sepEl = sessionUnreadMarkerId ? $("#unread-sep", box) : null;
      const firstEl = sessionUnreadMarkerId ? findUnreadRowEl(box, sessionUnreadMarkerId) : null;
      if (document.hidden && !forceBottom && (sessionUnreadMarkerId || computeUnreadInfo(allEntries, readCursorId).count > 0)) {
        pendingUnreadAnchorOnVisible = true;
        if (sepEl && firstEl) placeUnreadAnchor(scroller, sepEl);
        updateSuperJump();
        return;
      }
      pendingUnreadAnchorOnVisible = false;
      if (sepEl && firstEl) {
        const placed = placeUnreadAnchor(scroller, sepEl);
        if (placed.fitsAtBottom) {
          beginInitialAnchor("unread-auto", { atBottom: true });
          if (typeof cancelAnimationFrame === "function") {
            cancelAnimationFrame(superScrollRAF);
            cancelAnimationFrame(collieRestoreRAF);
          }
          if (typeof requestAnimationFrame === "function") {
            superScrollRAF = requestAnimationFrame(() => {
              if (view !== "collie" || !collieInitialAnchor) return;
              applyInitialAnchor();
            });
          } else {
            captureViewScroll("collie", null, navCur);
            if (!hasPendingUnreadImages(box, sepEl)) maybeScheduleReadAtBottom({ deferCursor: true });
          }
        } else {
          beginInitialAnchor("unread", { atBottom: false });
          if (pendingReadDeferCursor || readSyncTimer) cancelPendingChatRead();
          activeCollieRestore = {
            unreadSep: true,
            anchorId: sessionUnreadMarkerId,
            anchorOffset: UNREAD_TOP_PAD,
            atBottom: false,
            scrollTop: placed.wantTop,
            until: performance.now() + INITIAL_ANCHOR_MS,
          };
          if (typeof cancelAnimationFrame === "function") {
            cancelAnimationFrame(superScrollRAF);
            cancelAnimationFrame(collieRestoreRAF);
          }
          if (typeof requestAnimationFrame === "function") {
            collieRestoreRAF = requestAnimationFrame(() => {
              if (view !== "collie" || !activeCollieRestore?.unreadSep) return;
              applyInitialAnchor();
            });
          } else {
            captureViewScroll("collie", null, navCur);
          }
        }
        updateSuperJump();
        return;
      }
      // No unread (or first-time enablement with no read cursor): stick cleanly to bottom and record cursor.
      activeCollieRestore = null;
      collieStickBottom = true;
      beginInitialAnchor("bottom");
      markProgrammaticScroll();
      scroller.scrollTop = scroller.scrollHeight;
      noteCollieProgScrollPos(scroller, true);
      const set = scroller.scrollTop;
      if (typeof requestAnimationFrame === "function") {
        if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
        superScrollRAF = requestAnimationFrame(() => {
          if (collieInitialAnchor?.mode === "bottom" || scroller.scrollTop === set) {
            markProgrammaticScroll();
            scroller.scrollTop = scroller.scrollHeight;
            noteCollieProgScrollPos(scroller, true);
          }
          captureViewScroll("collie", null, navCur);
          updateSuperJump();
          maybeScheduleReadAtBottom();
          if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ allowDwellArm: true });
        });
      } else {
        captureViewScroll("collie", null, navCur);
        maybeScheduleReadAtBottom();
      }
      updateSuperJump();
      return;
    }
    if (!forceBottom && !holdRestore && !jumping && !olderBusy
      && (collieInitialAnchor?.mode === "unread" || collieInitialAnchor?.mode === "unread-auto")
      && performance.now() <= collieInitialAnchor.until) {
      applyInitialAnchor();
      return;
    }
    if (holdRestore && !holdRestore.atBottom) {
      clearScrollReadTimer();
      if (typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(superScrollRAF);
        cancelAnimationFrame(collieRestoreRAF);
      }
      if (opts?.once) {
        activeCollieRestore = null;
        applyCollieAnchor(scroller, holdRestore);
        updateSuperJump();
        return;
      }
      activeCollieRestore = { ...holdRestore, until: Math.max(holdRestore.until || 0, performance.now() + 340) };
      if (holdRestore.unreadSep && (collieInitialAnchor?.mode === "unread" || collieInitialAnchor?.mode === "unread-auto")) {
        applyInitialAnchor();
        return;
      }
      applyCollieAnchor(scroller, holdRestore);
      updateSuperJump();
      if (typeof requestAnimationFrame === "function") {
        collieRestoreRAF = requestAnimationFrame(() => {
          if (view !== "collie" || !activeCollieRestore) return;
          applyCollieAnchor(scroller, activeCollieRestore);
          captureViewScroll("collie", null, navCur);
          updateSuperJump();
        });
      }
      return;
    }
    if ((atBottom && !jumping) || forceBottom) {
      if (document.hidden && !forceBottom && (sessionUnreadMarkerId || computeUnreadInfo(allEntries, readCursorId).count > 0)) {
        pendingUnreadAnchorOnVisible = true;
        cancelInitialAnchor();
        if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
        updateSuperJump();
        return;
      }
      if (forceBottom) {
        cancelCollieRevealScroll();
        pendingUnreadAnchorOnVisible = false;
        clearScrollReadTimer();
      }
      // Smart tall-reply scroll: when a live Collie reply lands while at the bottom and
      // overflows the viewport, smoothly bring the top of the new reply into view so the
      // opening conclusion stays visible instead of pushing it off-screen via scrollHeight.
      if (!forceBottom && !document.hidden && newTailCollieEl && scroller.clientHeight > 0
        && typeof newTailCollieEl.getBoundingClientRect === "function"
        && typeof scroller.getBoundingClientRect === "function") {
        const ch = scroller.clientHeight;
        const sh = scroller.scrollHeight;
        const curTop = scroller.scrollTop;
        const sr = scroller.getBoundingClientRect();
        const er = newTailCollieEl.getBoundingClientRect();
        const topPad = 20;
        const maxTop = Math.max(0, sh - ch);
        const msgTop = curTop + (er.top - sr.top);
        const wantTop = Math.max(0, Math.min(maxTop, Math.round(msgTop - topPad)));
        const spanToBottom = sh - msgTop;
        const overflowsViewport = er.height > 0 && msgTop >= curTop - 4 && (
          er.height > ch - topPad - 16 ||
          (maxTop - wantTop > 24 && spanToBottom > ch - topPad + 16)
        );
        if (overflowsViewport && maxTop > wantTop + 16) {
          cancelCollieRevealScroll();
          cancelInitialAnchor();
          setCollieBottomStick(false);
          collieForceBottomUntil = 0;
          activeCollieRestore = null;
          if (typeof cancelAnimationFrame === "function") {
            cancelAnimationFrame(superScrollRAF);
            superScrollRAF = 0;
          }
          const seq = ++collieRevealScrollSeq;
          collieRevealScrollActive = true;
          const finishSmartScroll = () => {
            if (seq !== collieRevealScrollSeq) return;
            collieRevealScrollActive = false;
            if (view === "collie") {
              captureViewScroll("collie", null, navCur);
              updateSuperJump();
              syncCollieResizeBaseline();
            }
          };
          if (prefersReducedMotion()) {
            markProgrammaticScroll(180);
            if (typeof scroller.scrollTo === "function") scroller.scrollTo({ top: wantTop, behavior: "auto" });
            else scroller.scrollTop = wantTop;
            collieProgScrollExpect = { top: wantTop, atBottom: false };
            finishSmartScroll();
          } else {
            markProgrammaticScroll(380);
            collieProgScrollExpect = { top: wantTop, atBottom: false };
            smartScrollCollie(scroller, wantTop, {
              isCanceled: () => seq !== collieRevealScrollSeq || view !== "collie",
              markMs: 360,
            }).then(finishSmartScroll);
          }
          updateSuperJump();
          return;
        }
      }
      cancelCollieRevealScroll();
      setCollieBottomStick(true);
      activeCollieRestore = null;
      // Finish all composer/jump DOM updates before the single scroll-to-bottom commit.
      updateSuperJump({ dist: 0 });
      markProgrammaticScroll();
      scroller.scrollTop = scroller.scrollHeight;
      noteCollieProgScrollPos(scroller, true);
      const set = scroller.scrollTop;
      if (typeof requestAnimationFrame === "function") {
        if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
        superScrollRAF = requestAnimationFrame(() => {
          superScrollRAF = 0;
          const sh = scroller.scrollHeight;
          const dist = sh - scroller.scrollTop - scroller.clientHeight;
          let finalDist = dist;
          if (dist > 1 && collieStickBottom && (collieInitialAnchor?.mode === "bottom" || performance.now() < collieForceBottomUntil || scroller.scrollTop === set)) {
            markProgrammaticScroll();
            scroller.scrollTop = sh;
            noteCollieProgScrollPos(scroller, true);
            finalDist = 0;
          }
          captureViewScroll("collie", null, navCur);
          updateSuperJump({ dist: finalDist });
          maybeScheduleReadAtBottom();
          if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ allowDwellArm: true });
        });
      } else {
        maybeScheduleReadAtBottom();
      }
      return;
    } else {
      setCollieBottomStick(false);
      collieForceBottomUntil = 0;
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
      if (activeJump?.phase === "settling") {
        activeJump.scheduleRecheck?.();
      } else if (!jumping && liveAnchor) {
        const anchorSnap = (crewChanged || topBarChanged)
          ? { ...liveAnchor, pinScreen: true, scrollTop: prevScrollTop }
          : { ...liveAnchor, scrollTop: prevScrollTop };
        applyCollieAnchor(scroller, anchorSnap);
        if (crewChanged || topBarChanged) syncCollieResizeBaseline();
      }
    }
    updateSuperJump();
    } finally {
      if (pendingOptFlips && pendingOptFlips.length) {
        playOptCollapseFlips(box, scroller, pendingOptFlips);
      }
      _inRenderSuper = prevInRenderSuper;
      finishSuperTopics();
      if (programmaticScrollSeq !== progSeqBefore) {
        // Renew the default programmatic-scroll window after synchronous topic viewport
        // scans and menu DOM updates so finishSuperTopics() never starves the queued scroll event.
        markProgrammaticScroll();
      }
    }
  }
  function syncCrewCompact(crew) {
    if (!crew) return;
    const count = crew.children?.length || 0;
    const cw = crew.clientWidth || 0;
    crew.classList.remove("is-no-kind", "is-tight");
    crew.style?.removeProperty?.("--crew-chip-max");
    if (!count || cw <= 0) {
      crew._syncScrollFade?.();
      return;
    }
    if ((crew.scrollWidth || 0) > cw + 2) {
      crew.classList.add("is-no-kind");
    }
    crew._syncScrollFade?.();
  }
  $("#super-thread")._loadMore = () => canLoadOlder() && loadOlder();
  {
    const box = $("#super-thread");
    const sc = box?.parentElement;
    box?.addEventListener("load", (e) => {
      if (e.target?.tagName !== "IMG") return;
      const p = e.target.parentElement?.dataset?.img;
      if (p && e.target.naturalWidth > 0 && e.target.naturalHeight > 0 && !thumbDims.has(p)) {
        const w = e.target.naturalWidth, h = e.target.naturalHeight;
        thumbDims.set(p, { w, h });
        invalidateMdCacheForImage(p);
        withCollieStreamScrollAnchor(box, () => {
          for (const el of document.querySelectorAll(".thumb[data-img] img")) {
            if (el.parentElement?.dataset?.img === p && !el.getAttribute("width")
              && !el.closest?.(".file-gallery:not(.is-1), .md-gallery:not(.is-1)")) {
              el.width = w;
              el.height = h;
            }
          }
        });
      }
      const inFixedGrid = !!e.target.closest?.(".file-gallery:not(.is-1), .md-gallery:not(.is-1)");
      if (collieInitialAnchor) applyInitialAnchor();
      else if (!inFixedGrid && sc && sc.clientHeight > 0) {
        if (collieStickBottom || performance.now() < collieForceBottomUntil) {
          snapCollieStickBottom(sc);
        } else if (!collieScrolling && !activeJump && !collieLayoutLock && collieResizeAnchor) {
          const ir = typeof e.target.getBoundingClientRect === "function" ? e.target.getBoundingClientRect() : null;
          const sr = typeof sc.getBoundingClientRect === "function" ? sc.getBoundingClientRect() : null;
          if (ir && sr && ir.bottom <= sr.top + 4) {
            applyCollieAnchor(sc, collieResizeAnchor);
            updateSuperJump();
          }
        }
      }
    }, true);
    box?.addEventListener("error", (e) => {
      if (e.target?.tagName === "IMG") {
        if (collieInitialAnchor) applyInitialAnchor();
        else if (sc && sc.clientHeight > 0 && (collieStickBottom || performance.now() < collieForceBottomUntil)) {
          snapCollieStickBottom(sc);
        }
      }
    }, true);
    let collieResizeW = sc?.clientWidth || 0;
    let collieResizeH = sc?.clientHeight || 0;
    let collieResizeTop = typeof sc?.getBoundingClientRect === "function" ? sc.getBoundingClientRect().top : 0;
    let collieResizeAnchor = null;
    let collieResizeGraceUntil = 0;
    let collieWidthResizeUntil = 0;
    let collieResizeAnchorTimer = 0;
    let collieResizeRestoreRAF = 0;
    let collieResizeSettleTimer = 0;
    let lastMidAnchorAt = 0;
    const captureCollieResizeMidAnchor = () => {
      collieResizeAnchorTimer = 0;
      if (view !== "collie" || !sc || sc.clientHeight <= 0) return;
      if (isCollieNearBottom(sc)) {
        collieResizeWasBottom = true;
        collieResizeAnchor = null;
        return;
      }
      collieResizeWasBottom = false;
      collieResizeAnchor = captureCollieAnchor(sc);
    };
    const handleCollieScrollResize = (entries, forceWidth = false) => {
      if (isLayoutGliding()) return;
      if (!sc || view !== "collie") return;
      const cr = Array.isArray(entries) && entries[0]?.contentRect ? entries[0].contentRect : null;
      const w = cr ? Math.round(cr.width) : sc.clientWidth;
      const h = cr ? Math.round(cr.height) : sc.clientHeight;
      if (w <= 0 || h <= 0) return;
      if (isKbFlipActive()) {
        collieResizeW = w;
        collieResizeH = h;
        return;
      }
      if (collieResizeW === 0 && collieResizeH === 0) {
        collieResizeW = w;
        collieResizeH = h;
        collieResizeTop = typeof sc.getBoundingClientRect === "function" ? sc.getBoundingClientRect().top : 0;
        if (!unreadAnchorApplied && view === "collie" && chatEntries().length > 0 && !activeThreadRoot && !activeJump) {
          renderSuper({ unreadAnchor: true });
          return;
        }
        collieResizeWasBottom = isCollieNearBottom(sc) && collieStickBottom;
        if (!collieResizeWasBottom) collieResizeAnchor = captureCollieAnchor(sc);
        return;
      }
      if (!forceWidth && w === collieResizeW && h === collieResizeH) return;
      const widthChanged = forceWidth || w !== collieResizeW;
      const now = performance.now();
      const inWidthSession = widthChanged || now < collieWidthResizeUntil;
      const heightGrew = !inWidthSession && h > collieResizeH;
      const curTop = typeof sc.getBoundingClientRect === "function" ? sc.getBoundingClientRect().top : collieResizeTop;
      const topShifted = Math.abs(curTop - collieResizeTop) > 0.5;
      collieResizeW = w;
      collieResizeH = h;
      collieResizeTop = curTop;
      if (collieInitialAnchor || collieLayoutLock || activeJump || (activeCollieRestore && !activeCollieRestore.atBottom && now < activeCollieRestore.until)) return;
      if (widthChanged) {
        collieWidthResizeUntil = now + 280;
        collieResizeGraceUntil = Math.max(collieResizeGraceUntil, now + 120);
        markProgrammaticScroll(120);
      } else {
        collieResizeGraceUntil = Math.max(collieResizeGraceUntil, now + 120);
        markProgrammaticScroll(120);
      }
      const restoreNow = () => {
        if (isLayoutGliding() || view !== "collie" || !sc || sc.clientHeight <= 0 || collieInitialAnchor || collieLayoutLock || activeJump) return;
        if (activeCollieRestore && !activeCollieRestore.atBottom && performance.now() < activeCollieRestore.until) return;
        const inlineFocus = getActiveInlineFocus();
        if (inlineFocus && !inlineFocus.inDrawer && inlineFocus.scroller === sc) {
          ensureInlineCardVisible(sc, inlineFocus.entryId, { instant: true });
          updateSuperJump();
          return;
        }
        if (collieResizeWasBottom || collieStickBottom) {
          setCollieBottomStick(true);
          collieResizeWasBottom = true;
          collieResizeAnchor = null;
          const sh = sc.scrollHeight;
          const dist = sh - sc.scrollTop - sc.clientHeight;
          if (dist > 1) {
            markProgrammaticScroll(48);
            collieResizeGraceUntil = Math.max(collieResizeGraceUntil, performance.now() + 48);
            sc.scrollTop = sh;
            noteCollieProgScrollPos(sc, true);
          }
          if (!$("#super-jump")?.hidden || dist > 1) updateSuperJump({ dist: dist > 1 ? 0 : dist });
        } else if ((inWidthSession || topShifted) && collieResizeAnchor) {
          applyCollieAnchor(sc, topShifted ? { ...collieResizeAnchor, pinScreen: true } : collieResizeAnchor);
          updateSuperJump();
        } else {
          updateSuperJump();
        }
      };
      // During vertical height expansion (e.g. keyboard dismissing), native
      // scroll clamping keeps bottom-pinned chats glued to bottom with 0px drift.
      if (heightGrew && (collieResizeWasBottom || collieStickBottom)) {
        const sh = sc.scrollHeight;
        const dist = sh - sc.scrollTop - sc.clientHeight;
        if (dist <= 1) {
          if (!$("#super-jump")?.hidden) updateSuperJump({ dist: 0 });
          return;
        }
      }
      restoreNow();
      if (typeof requestAnimationFrame === "function" && (inWidthSession || (!heightGrew && !collieResizeWasBottom && !collieStickBottom))) {
        if (collieResizeRestoreRAF) cancelAnimationFrame(collieResizeRestoreRAF);
        collieResizeRestoreRAF = requestAnimationFrame(() => {
          collieResizeRestoreRAF = 0;
          restoreNow();
        });
      }
      if (widthChanged) {
        if (collieResizeSettleTimer) clearTimeout(collieResizeSettleTimer);
        collieResizeSettleTimer = setTimeout(() => {
          collieResizeSettleTimer = 0;
          restoreNow();
          syncCollieResizeBaseline();
        }, 180);
      }
    };
    reanchorCollieOnViewportChange = (forceWidth = false) => {
      handleCollieScrollResize(null, forceWidth);
    };
    syncCollieResizeBaseline = () => {
      if (!sc) return;
      if (collieResizeRestoreRAF && typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(collieResizeRestoreRAF);
        collieResizeRestoreRAF = 0;
      }
      if (collieResizeSettleTimer) {
        clearTimeout(collieResizeSettleTimer);
        collieResizeSettleTimer = 0;
      }
      collieWidthResizeUntil = 0;
      collieResizeGraceUntil = Math.min(collieResizeGraceUntil, performance.now() + 48);
      const w = sc.clientWidth || 0;
      const h = sc.clientHeight || 0;
      if (w > 0 && h > 0) {
        collieResizeW = w;
        collieResizeH = h;
        if (typeof sc.getBoundingClientRect === "function") collieResizeTop = sc.getBoundingClientRect().top;
      }
      if (view === "collie" && h > 0) {
        if (isCollieNearBottom(sc) && collieStickBottom) {
          collieResizeWasBottom = true;
          collieResizeAnchor = null;
        } else {
          collieResizeWasBottom = false;
          collieResizeAnchor = captureCollieAnchor(sc);
        }
      }
    };
    if (sc && typeof ResizeObserver === "function") {
      new ResizeObserver(handleCollieScrollResize).observe(sc);
    } else {
      addEventListener("resize", () => handleCollieScrollResize(), { passive: true });
    }
    sc?.addEventListener("wheel", (e) => {
      if (e.deltaY < 0) {
        if (superScrollRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(superScrollRAF); superScrollRAF = 0; }
        collieForceBottomUntil = 0;
        collieStickBottom = false;
        collieResizeWasBottom = false;
        collieWidthResizeUntil = 0;
      collieResizeGraceUntil = Math.min(collieResizeGraceUntil, performance.now() + 48);
        if (collieResizeSettleTimer) { clearTimeout(collieResizeSettleTimer); collieResizeSettleTimer = 0; }
      }
    }, { passive: true });
    let touchStartY = 0;
    sc?.addEventListener("touchstart", (e) => {
      touchStartY = e.touches?.[0]?.clientY || 0;
    }, { passive: true });
    sc?.addEventListener("touchmove", (e) => {
      const y = e.touches?.[0]?.clientY || 0;
      if (touchStartY && y > touchStartY + 6) {
        if (superScrollRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(superScrollRAF); superScrollRAF = 0; }
        collieForceBottomUntil = 0;
        collieStickBottom = false;
        collieResizeWasBottom = false;
        collieWidthResizeUntil = 0;
      collieResizeGraceUntil = Math.min(collieResizeGraceUntil, performance.now() + 48);
        if (collieResizeSettleTimer) { clearTimeout(collieResizeSettleTimer); collieResizeSettleTimer = 0; }
      }
    }, { passive: true });
    sc?.addEventListener("touchend", () => {
      const now = performance.now();
      if (now >= programmaticScrollUntil && now >= collieResizeGraceUntil && now >= collieWidthResizeUntil) {
        if (collieResizeAnchorTimer) { clearTimeout(collieResizeAnchorTimer); collieResizeAnchorTimer = 0; }
        captureCollieResizeMidAnchor();
      }
    }, { passive: true });
    let superJumpScrollRAF = 0;
    let superJumpScrollSawUser = false;
    const maybePrefetchOlder = () => {
      if (view !== "collie" || activeJump || !sc) return;
      if (performance.now() < programmaticScrollUntil) return;
      if (olderBusy) {
        if (!olderShowRow && !olderBgFetch && sc.scrollTop <= 60) showOlderRowIfAtTop(true);
        return;
      }
      if (!canLoadOlder()) return;
      const maxRange = sc.scrollHeight - sc.clientHeight;
      if (maxRange <= 100) return;
      const prefetchPx = Math.min(
        Math.max(480, Math.round(sc.clientHeight * 1.1)),
        Math.max(40, Math.floor(maxRange * 0.45)),
      );
      if (sc.scrollTop < prefetchPx) loadOlder();
    };
    sc?.addEventListener("scroll", () => {
      const isProg = consumeCollieProgrammaticScroll(sc);
      if (!isProg && noteCollieUserScroll(sc, { checkedProg: true })) {
        superJumpScrollSawUser = true;
      }
      const now = performance.now();
      if (!isProg && now >= programmaticScrollUntil && now >= collieResizeGraceUntil && now >= collieWidthResizeUntil
        && sc.clientWidth === collieResizeW && sc.clientHeight === collieResizeH) {
        const nearB = isCollieNearBottom(sc);
        collieStickBottom = nearB;
        collieResizeWasBottom = nearB;
        if (nearB) {
          collieResizeAnchor = null;
          if (collieResizeAnchorTimer) { clearTimeout(collieResizeAnchorTimer); collieResizeAnchorTimer = 0; }
        } else {
          collieForceBottomUntil = 0;
          if (!collieResizeAnchor || now - lastMidAnchorAt >= 48) {
            lastMidAnchorAt = now;
            collieResizeAnchor = captureCollieAnchor(sc);
          }
          if (collieResizeAnchorTimer) clearTimeout(collieResizeAnchorTimer);
          collieResizeAnchorTimer = setTimeout(captureCollieResizeMidAnchor, 60);
        }
      }
      if (superJumpScrollRAF) return;
      if (now < collieResizeGraceUntil && collieStickBottom && $("#super-jump")?.hidden) return;
      const run = () => {
        const sawUser = superJumpScrollSawUser;
        superJumpScrollSawUser = false;
        superJumpScrollRAF = 0;
        updateSuperJump();
        if (sawUser && performance.now() >= programmaticScrollUntil) {
          if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ fromUserScroll: true });
          maybeScheduleReadAtBottom();
          scheduleScrollReadCheck(260);
          maybePrefetchOlder();
        }
      };
      if (typeof requestAnimationFrame === "function") superJumpScrollRAF = requestAnimationFrame(run);
      else run();
    }, { passive: true });
    if ("onscrollend" in window) {
      sc?.addEventListener("scrollend", () => {
        if (collieScrolling) {
          if (collieScrollEndTimer) clearTimeout(collieScrollEndTimer);
          collieScrollEndTimer = setTimeout(() => {
            collieScrollEndTimer = 0;
            endCollieUserScroll(false);
          }, 80);
        }
        if (performance.now() >= programmaticScrollUntil && performance.now() >= collieResizeGraceUntil) {
          scheduleScrollReadCheck(120);
          captureCollieResizeMidAnchor();
        }
        maybePrefetchOlder();
      }, { passive: true });
    }
    sc?.addEventListener("wheel", (e) => {
      cancelCollieRevealScroll();
      if (isKbFlipActive()) clearKbFlip({ flushVH: true });
      collieProgScrollExpect = null;
      if (hydratedFromCache && !liveSuperSynced) collieUserGestureSinceHydrate = true;
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
      if (activeJump || performance.now() < programmaticScrollUntil || superJumpHiding) {
        abortJumpOnUserScroll();
        if (e.deltaY < 0 && superJumpHiding) { superJumpHiding = false; updateSuperJump(); }
      }
    }, { passive: true });
    sc?.addEventListener("touchstart", () => {
      cancelCollieRevealScroll();
      if (isKbFlipActive()) clearKbFlip({ flushVH: true });
      collieProgScrollExpect = null;
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
      if (activeJump || performance.now() < programmaticScrollUntil) {
        abortJumpOnUserScroll();
      }
    }, { passive: true });
    sc?.addEventListener("touchmove", () => {
      cancelCollieRevealScroll();
      collieProgScrollExpect = null;
      if (hydratedFromCache && !liveSuperSynced) collieUserGestureSinceHydrate = true;
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
      if (activeJump || superJumpHiding) {
        abortJumpOnUserScroll();
        if (superJumpHiding) { superJumpHiding = false; updateSuperJump(); }
      }
    }, { passive: true });
    sc?.addEventListener("pointerdown", () => {
      cancelCollieRevealScroll();
      collieProgScrollExpect = null;
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
      if (activeJump) abortJumpOnUserScroll();
    }, { passive: true });
    const onScrollKey = (e) => {
      if (!collieRevealScrollActive && !collieInitialAnchor && !activeCollieRestore && !activeJump && !(hydratedFromCache && !liveSuperSynced)) return;
      if (!["ArrowUp", "ArrowDown", "PageUp", "PageDown", "Home", "End", " "].includes(e.key)) return;
      const tag = e.target?.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || e.target?.isContentEditable) return;
      cancelCollieRevealScroll();
      collieProgScrollExpect = null;
      if (hydratedFromCache && !liveSuperSynced) collieUserGestureSinceHydrate = true;
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
      if (activeJump) abortJumpOnUserScroll();
    };
    sc?.addEventListener("keydown", onScrollKey);
    document.addEventListener("keydown", onScrollKey);
    if (typeof ResizeObserver !== "function") {
      addEventListener("resize", () => updateSuperJump(), { passive: true });
    }

    // Horizontal wheel-to-scroll & fallback fade sync for overflowing worker capsule strips.
    const supportsScrollFade = typeof CSS !== "undefined"
      && CSS.supports?.("animation-timeline", "scroll(self inline)")
      && CSS.supports?.("mask-composite", "subtract")
      && CSS.supports?.("mask-clip", "no-clip");
    const bindHorizontalStrip = (el) => {
      if (!el || el._hStripBound) return;
      el._hStripBound = true;
      el.addEventListener("wheel", (e) => {
        if (e.ctrlKey) return;
        const maxScroll = el.scrollWidth - el.clientWidth;
        if (maxScroll <= 1) return;
        // Keep native trackpad / shift-wheel horizontal gestures untouched;
        // map predominantly vertical mouse-wheel scrolling to horizontal scroll.
        if (!e.deltaY || Math.abs(e.deltaX) >= Math.abs(e.deltaY)) return;
        let delta = e.deltaY;
        if (e.deltaMode === 1) delta *= 24;
        else if (e.deltaMode === 2) delta *= Math.max(120, el.clientWidth * 0.8);
        e.preventDefault();
        el.scrollLeft += delta;
      }, { passive: false });
      const syncFade = () => {
        const maxScroll = (el.scrollWidth || 0) - (el.clientWidth || 0);
        const overflow = maxScroll > 1;
        el.classList.toggle("is-overflow", overflow);
        if (supportsScrollFade) return;
        el.classList.toggle("more-start", overflow && el.scrollLeft > 1);
        el.classList.toggle("more-end", overflow && el.scrollLeft < maxScroll - 1);
      };
      el._syncScrollFade = syncFade;
      {
        let raf = 0;
        const schedule = () => {
          if (raf) return;
          raf = requestAnimationFrame(() => { raf = 0; syncFade(); });
        };
        if (!supportsScrollFade) el.addEventListener("scroll", schedule, { passive: true });
        if (typeof ResizeObserver === "function") new ResizeObserver(schedule).observe(el);
        else addEventListener("resize", schedule, { passive: true });
        syncFade();
      }
    };
    bindHorizontalStrip($("#crew"));
    {
      const crewEl = $("#crew");
      if (crewEl) {
        crewEl.addEventListener("click", (e) => {
          const a = e.target.closest("a.chip[data-worker]");
          if (!a || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
          if (view !== "collie") return;
          e.preventDefault();
          openWorkerDrawer({ worker: a.dataset.worker });
        });
        let crewFitRAF = 0;
        const scheduleCrewFit = () => {
          if (crewFitRAF || isLayoutGliding()) return;
          crewFitRAF = requestAnimationFrame(() => { crewFitRAF = 0; if (!isLayoutGliding()) syncCrewCompact(crewEl); });
        };
        if (typeof ResizeObserver === "function") new ResizeObserver(scheduleCrewFit).observe(crewEl);
        else addEventListener("resize", scheduleCrewFit, { passive: true });
      }
    }
    bindHorizontalStrip($("#td-workers"));
    document.addEventListener("visibilitychange", () => {
      if (document.hidden) {
        if (clearAllTopicDwellTimers(true) && thPopList) renderCollieThreadsMenu();
        if (pendingReadDeferCursor) cancelPendingChatRead();
        else flushPendingChatRead(true);
        flushAllPendingClaps(true);
        flushAllPendingDownvotes(true);
      } else if (view === "collie" && pendingUnreadAnchorOnVisible) {
        pendingUnreadAnchorOnVisible = false;
        cancelInitialAnchor();
        activeCollieRestore = null;
        unreadAnchorApplied = false;
        renderSuper({ unreadAnchor: true });
      } else {
        maybeScheduleReadAtBottom();
        if (view === "collie" && _hasAnyTopicCursorUnread) {
          syncTopicReadFromMainViewport({ allowDwellArm: true });
        }
      }
    });
    addEventListener("pagehide", () => { flushSnapCacheWrite(); flushPendingChatRead(true); flushAllPendingClaps(true); flushAllPendingDownvotes(true); });
    $("#super-jump")?.addEventListener("click", async () => {
      if (!sc) return;
      const seq = ++jumpSeq;
      cancelCollieRevealScroll();
      cancelActiveJump();
      clearScrollReadTimer();
      pendingUnreadAnchorOnVisible = false;
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);

      // Stage 1: unread start is below viewport top and doesn't fit in one screen ->
      // glide to the unread divider / first unread row (leaving ~14px breathing pad)
      // WITHOUT prematurely clearing unread; subsequent click jumps to bottom.
      const box = $("#super-thread");
      const target = computeUnreadJumpTarget(sc, box);
      if (target?.isStage1) {
        setCollieBottomStick(false);
        collieForceBottomUntil = 0;
        superJumpHiding = false;
        await smartScrollCollie(sc, target.wantTop, {
          isCanceled: () => seq !== jumpSeq,
          markMs: 420,
          remeasureTarget: () => computeUnreadJumpTarget(sc, box)?.wantTop,
        });
        if (seq !== jumpSeq) return;
        captureViewScroll("collie", null, navCur);
        updateSuperJump();
        const landed = computeUnreadJumpTarget(sc, box)?.anchorEl || target.anchorEl;
        if (landed?.classList) {
          const pulseCls = landed.id === "unread-sep" ? "is-pulse" : "flash";
          landed.classList.remove(pulseCls);
          void landed.offsetWidth;
          landed.classList.add(pulseCls);
          setTimeout(() => { landed.classList?.remove(pulseCls); }, 1250);
        }
        return;
      }

      // Stage 2: already at/past unread start, single-screen unread, or 0 unread ->
      // jump straight to bottom and sync read cursor immediately.
      setCollieBottomStick(true);
      collieForceBottomUntil = 0;
      superJumpHiding = true;
      const latestId = latestPersistedEntryId();
      if (latestId) commitChatRead(latestId, { immediate: true });
      updateSuperJump();
      const bottomTarget = Math.max(0, sc.scrollHeight - sc.clientHeight);
      await smartScrollCollie(sc, bottomTarget, {
        isCanceled: () => seq !== jumpSeq,
        remeasureTarget: () => Math.max(0, sc.scrollHeight - sc.clientHeight),
      });
      if (seq !== jumpSeq) return;
      markProgrammaticScroll();
      sc.scrollTop = sc.scrollHeight;
      captureViewScroll("collie", null, navCur);
      superJumpHiding = false;
      const afterId = latestPersistedEntryId();
      if (afterId) commitChatRead(afterId, { immediate: true });
      updateSuperJump();
    });
  }

  // The dialogs agents are stuck on, read from their screens (pane → {at, a}).
  const superAsks = new Map();
  function superAskVisibleSig(a) {
    if (!a) return "";
    return JSON.stringify({ q: a.question || "", c: a.choices || [] });
  }
  async function loadSuperAsk(pane, force) {
    const prev = superAsks.get(pane);
    if ((prev?.loading || prev?.sending) && !force) return;
    superAsks.set(pane, { ...prev, at: Date.now(), loading: true, sending: false });
    let a = null;
    try { const r = await api(paneURL(pane, "ask")); a = r.asking ? r.approval : null; } catch { a = prev?.a || null; }
    if (superAsks.get(pane)?.sending && !force) return;
    const changedAsk = superAskVisibleSig(a) !== superAskVisibleSig(prev?.a ?? null);
    superAsks.set(pane, { at: Date.now(), a });
    if (changedAsk) superAsksGen++;
    if ((force || changedAsk) && view === "collie") renderSuper(force ? { force: true } : undefined);
  }
  setInterval(() => { if (view === "collie" && state.agents.some(isAgentAskVisible)) renderSuper(); }, 4000);
  function superAskHTML(a, agent) {
    const { q, blocks } = readDialog(a.question);
    const body = blocks.map((b) => b.code ? `<pre class="ctx-code">${esc(b.text)}</pre>` : `<p>${esc(b.text)}</p>`).join("");
    const choices = a.choices || [];
    return `<div class="ask" data-pane="${esc(agent.pane_id)}">
      <div class="ask-head"><span class="dot blocked"></span><span class="who">${esc(title(agent))}</span><span>${esc(tx("collie.askNeedsConfirm", "需要你确认"))}</span><span class="spacer"></span>
        <a href="#/p/${encodeURIComponent(agent.pane_id)}">${esc(tx("collie.askOpen", "打开 →"))}</a></div>
      <div class="ask-q"><div class="q">${esc(q)}</div>${body ? `<div class="ctx">${body}</div>` : ""}</div>
      ${choices.length ? `<div class="choices">${choices.map((c, i) => `<button type="button" class="choice ${c.current ? "current" : ""}" data-choice="${i}">
          <span class="n">${esc(c.text || i + 1)}</span><span class="l">${esc(c.label)}${c.desc ? `<span class="d">${esc(c.desc)}</span>` : ""}</span></button>`).join("")}</div>
        <div class="ask-keys"><button type="button" data-k="esc">${esc(tx("collie.askEscCancel", "Esc 取消"))}</button></div>`
        : `<div class="ask-keys"><button type="button" data-k="up">↑</button><button type="button" data-k="down">↓</button><button type="button" data-k="esc">Esc</button><button type="button" class="go" data-k="enter">${esc(tx("collie.askConfirm", "确认 ↵"))}</button></div>`}
    </div>`;
  }

  function extractWorkerTargetFromEl(a) {
    if (!a || a.id === "wd-popout" || a.closest?.("#worker-drawer")) return null;
    const href = a.getAttribute?.("href") || "";
    const directWorker = String(a.dataset?.openWorker || a.dataset?.sideWorker || a.dataset?.railWorker || a.dataset?.worker || a.dataset?.tdWorker || a.dataset?.npWorker || "").trim();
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
    openWorkerDrawer({ worker: target.worker, paneId: target.paneId, histId: target.histId, fromThreadRoot, ...retOpt });
    return true;
  }

  $("#super-thread").addEventListener("mousedown", (e) => { if (e.target.closest(".ask button")) e.preventDefault(); });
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
    // Answering a stuck agent from here.
    const b = e.target.closest("button"), card = b?.closest(".ask[data-pane]");
    if (!card || card.dataset.busy) return;
    const pane = card.dataset.pane;
    let kind, body;
    if (b.dataset.choice != null) {
      const c = superAsks.get(pane)?.a?.choices?.[+b.dataset.choice];
      if (!c) return;
      if (c.keys?.length) { kind = "keys"; body = { keys: c.keys }; }
      else if (c.text) { kind = "text"; body = { text: c.text }; }
      else { kind = "keys"; body = { keys: ["enter"] }; }
    } else if (b.dataset.k) {
      kind = "keys"; body = { keys: [b.dataset.k] };
    } else return;
    card.dataset.busy = "1";
    card.style.opacity = ".5";
    const cur = superAsks.get(pane);
    if (cur) cur.sending = true;
    try {
      await api(paneURL(pane, kind), { body });
      await new Promise((r) => setTimeout(r, 350));
      await loadSuperAsk(pane, true);
    } catch (err) {
      if (cur) cur.sending = false;
      delete card.dataset.busy;
      card.style.opacity = "";
      toast(err.message, "attn");
    }
  });

  // Models and thinking efforts each agent offers, per computer (asked once per page).
  const EFFORT_ZH = { off: "关闭", none: "关闭", minimal: "最低", low: "低", medium: "中", high: "高", xhigh: "很高", max: "最高", ultra: "极致", auto: "自动" };
  const EFFORT_LABEL = new Proxy(EFFORT_ZH, { get(t, p) { return typeof p === "string" && Object.prototype.hasOwnProperty.call(t, p) ? tx("effort." + p, t[p]) : t[p]; } });
  const AGY_EFFORT_RE = /-(low|medium|high|xhigh|max)$/i;
  const PI_THINKING_SUFFIX_RE = /:(off|minimal|low|medium|high|xhigh|max|auto)$/i;
  function agyRejectsEffort(model) {
    const m = (model || "").trim();
    return AGY_EFFORT_RE.test(m) || /orchestrator/i.test(m);
  }
  function effortsFor(info, kind, model) {
    if (kind === "cursor" || kind === "cursor-agent") return [];
    if ((kind === "agy" || kind === "antigravity") && model && agyRejectsEffort(model)) return [];
    if ((kind === "pi" || kind === "omp" || kind === "oh-my-pi") && model && PI_THINKING_SUFFIX_RE.test(model.trim())) return [];
    const m = (info?.models || []).find((x) => x.id === model);
    if (m && Array.isArray(m.efforts)) return m.efforts;
    return Array.isArray(info?.efforts) ? info.efforts : [];
  }
  function defaultModelName(info) {
    const def = info?.default || "";
    if (!def) return "";
    const m = (info?.models || []).find((x) => x.id === def);
    return m?.label || def.split("/").pop();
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
    const own = !model;
    if (own) model = info.default || "";
    if (!effort && info.default_effort && effortsFor(info, kind, model).includes(info.default_effort)) {
      effort = info.default_effort;
    }
    // The model list's own name ("Gemini 4 Neon (XHigh)"), its bracket read
    // as the thinking level when the id carries one, as Antigravity's do.
    let name = (info.models || []).find((m) => m.id === model)?.label || model.split("/").pop();
    const b = name.match(/^(.*\S)\s*\(([^)]+)\)$/);
    if (b && EFFORT_LABEL[b[2].toLowerCase()]) { name = b[1]; effort ||= b[2].toLowerCase(); }
    const modelMain = model ? name + (own ? tx("common.defaultParen", "（默认）") : "") : tx("common.defaultModel", "默认模型");
    const modelEffort = effort ? tx("effort.prefix", "思考 {v}", { v: EFFORT_LABEL[effort] || effort }) : "";
    const modelStr = modelEffort ? `${modelMain} · ${modelEffort}` : modelMain;
    return { model, effort, own, modelMain, modelEffort, modelStr };
  }
  const MODEL_INFO_TTL_MS = 10 * 60 * 1000;
  const modelInfo = {};
  const modelInfoResolved = {};
  const modelInfoAt = {};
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
          // Never permanently cache a transient fetch failure or empty catalog:
          // clear the in-flight entry so subsequent opens can retry, while
          // preserving any previously resolved non-empty catalog on network error.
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
  // "派活": one-shot dispatch target override. Collapsed to a calm "派活 · 默认"
  // capsule unless expanded or manually overridden, so Collie's memory-based
  // routing stays clear while single-message overrides remain one click away.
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
    const defModelShort = d.model ? d.model.split("/").pop() : tx("common.defaultModel", "默认模型");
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

    if (view === "pane" && current) {
      const v = find(current);
      if (v && v.is_agent) {
        if (v.name === ROUTER) {
          const kind = normKind(sup.router?.kind || v.kind);
          const machine = v.machine || "";
          let model = sup.router?.model || v.run?.[0] || "";
          if (!model) {
            model = cachedDefaultModel(kind, machine);
            if (!model) warmDefaultModel(kind, machine);
          }
          return { kind, model, machine, source: "router" };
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

    const r = sup.router || {};
    const kind = normKind(r.kind);
    let model = r.model || "";
    if (!model && kind) {
      model = cachedDefaultModel(kind, "");
      if (!model) warmDefaultModel(kind, "");
    }
    return { kind, model, machine: "", source: "router" };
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
        const s = (await api("/api/super/settings")).settings;
        targetDefault = { machine: s.worker_machine || "", kind: s.worker_kind === "antigravity" ? "agy" : s.worker_kind === "oh-my-pi" ? "omp" : s.worker_kind || "claude", model: s.worker_model || "", effort: s.worker_effort || "" };
      } catch { targetDefault ||= { machine: "", kind: "claude", model: "", effort: "" }; }
    }
    // What was picked here over the defaults: picking only an agent leaves the
    // computer at its default, not unset.
    const t = targetNow();
    const ms = (state.machines || [{ id: "", name: tx("common.localMachine", "本机"), local: true }]).filter((m) => !m.hub && (m.local ? state.ok !== false : m.online || m.id === t.machine));
    // Kick off non-blocking plugin catalog load for the chosen machine if not yet cached.
    if (!pluginCatalogByMachine.has(t.machine || "")) {
      loadAgentPlugins(t.machine || "").then((rec) => {
        if ((rec?.plugins || []).length && targetNow().machine === t.machine) {
          _renderTargetSig = "";
          renderTarget();
        }
      }).catch(() => {});
    }
    const targetPlugins = standalonePluginsFor(t.machine || "");
    // Custom alias is the option label; keep the raw hostname as the
    // secondary distinction (plus hub/OS and the default marker).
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
    const mSel = $("#t-machine"), kSel = $("#t-kind");
    fill(mSel, ms.map((m) => `<option value="${esc(m.id)}" data-dot="${m.local || m.online ? "online" : "offline"}"
      data-sub="${esc(mPickSub(m))}" ${m.id === t.machine ? "selected" : ""}>${esc(machineDisplay(m))}</option>`).join(""));
    const have = ms.find((m) => m.id === t.machine)?.agents;
    const builtinOpts = [["claude", "Claude"], ["codex", "Codex"], ["agy", "Antigravity"], ["doubao", "Doubao"], ["cursor", "Cursor"], ["pi", "Pi"], ["omp", "Oh My Pi"]].map(([k, l]) => {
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
  // The default model and effort belong to the default kind of agent; any
  // other kind starts from that agent's own settings.
  const modelDefaults = (t) => targetDefault && t.kind === targetDefault.kind ? { model: targetDefault.model, effort: targetDefault.effort } : { model: "", effort: "" };
  const modelNow = (t) => { const d = modelDefaults(t); return { model: t.model ?? d.model, effort: t.effort ?? d.effort, d }; };
  let chipSeq = 0;
  async function renderModelChips() {
    const seq = ++chipSeq, t = targetNow(), { model, effort, d } = modelNow(t);
    const mSel = $("#t-model"), eSel = $("#t-effort");
    const info = await modelsFor(t.kind, t.machine);
    if (seq !== chipSeq) return;
    const list = [...(info.models || [])];
    if (model && !list.some((m) => m.id === model)) list.unshift({ id: model });
    const short = (id) => id.split("/").pop();
    const mark = (v, dv) => (v === dv ? tx("collie.defaultSuffixDot", " · 默认") : "");
    const defName = defaultModelName(info);
    let html = d.model ? "" : `<option value="" data-short="${esc(defName ? tx("collie.defaultModelShort", "默认 · {name}", { name: defName }) : tx("common.defaultModel", "默认模型"))}" data-sub="${esc(defName ? tx("collie.nowModelDefault", "现在是 {name} · 默认", { name: defName }) : tx("collie.agentOwnSettingDot", "agent 自己的设置 · 默认"))}">${esc(tx("common.default", "默认"))}</option>`;
    html += list.map((m) => `<option value="${esc(m.id)}" data-short="${esc(m.label && m.label.length <= 24 ? m.label : short(m.id))}" data-sub="${esc((m.label && m.label !== m.id ? m.id : "") + mark(m.id, d.model))}" ${m.id === model ? "selected" : ""}>${esc(m.label || m.id)}</option>`).join("");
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
    lastTargetEffState.modelLabel = model ? (pickedModelObj?.label && pickedModelObj.label.length <= 24 ? pickedModelObj.label : short(model)) : "";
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
  $("#t-machine").addEventListener("change", (e) => { pick({ machine: e.target.value }); renderTarget(); });
  $("#t-kind").addEventListener("change", (e) => { pick({ kind: e.target.value, model: undefined, effort: undefined }); renderTarget(); });
  $("#t-model").addEventListener("change", (e) => { pick({ model: e.target.value, effort: undefined }); renderModelChips(); });
  $("#t-effort").addEventListener("change", (e) => { pick({ effort: e.target.value || undefined }); renderModelChips(); });
  const targetNow = () => {
    const d = targetDefault || { machine: "", kind: "claude", model: "", effort: "" };
    const t = { ...d };
    for (const [k, v] of Object.entries(target || {})) if (v !== undefined) t[k] = v;
    if (target && "kind" in target && t.kind !== d.kind) { t.model = target.model; t.effort = target.effort; }
    return t;
  };

  // Quoting one of Collie's messages: it rides along with what you send next.
  let replyTo = null;
  let replyToSetLatestId = "";
  let replyToHadPick = false;
  const isSuperComposerEmpty = () => {
    const inp = $("#super-input");
    const form = $("#super-composer");
    return !(inp?.value || "").trim() && !(form?._files?.length);
  };
  const setReply = (e, opts = {}) => {
    const mode = opts.mode === "supplement" ? "supplement" : "quote";
    replyTo = e ? { entry: e.id, who: e.role === "user" ? tx("common.you", "你") : "Collie", text: e.text, mode } : null;
    replyToSetLatestId = e ? latestPersistedEntryId() : "";
    replyToHadPick = !!(e && e.pick);
    if (e && view === "collie") {
      const sc = viewScroller("collie");
      if (sc && !isCollieNearBottom(sc)) setCollieBottomStick(false);
    }
    const box = $("#re-draft");
    box.hidden = !e;
    if (e) {
      const whoEl = $(".re-who", box);
      if (whoEl) whoEl.textContent = mode === "supplement" ? tx("collie.replyPrefix", "回复 ·") : replyTo.who;
      $(".re-t", box).textContent = reLine(e.text);
      if (opts.focus !== false) $("#super-input").focus({ preventScroll: true });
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
  document.addEventListener("click", (ev) => {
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

  const newClientMsgID = () => (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function")
    ? crypto.randomUUID()
    : `c-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;

  async function sendSuper(text, re, restoreRe, clientMsgID = newClientMsgID(), opts = {}) {
    const isPick = !!opts.pick;
    const normRe = re?.entry ? { entry: String(re.entry), who: re.who || "Collie", text: re.text || "" } : null;
    const isInPlace = !isPick && !!opts.inPlace && !!normRe?.entry;
    const scrollBottom = (isPick || isInPlace) ? !!opts.scrollBottom : opts.scrollBottom !== false;
    const shouldCommitRead = scrollBottom || !!opts.commitRead;
    const keepRestore = !scrollBottom && opts.restore && !opts.restore.atBottom ? opts.restore : null;
    // Only what was actively overridden goes along; otherwise the hub/Collie
    // follows memory preferences and configured defaults.
    const t = targetNow(), ov = targetOverrideFlags(), p = ov.any ? (target || {}) : {};
    const { model, effort } = modelNow(t);
    // Normal messages show optimistically as user bubbles; pure --opt picks
    // collapse the decision card in-place without emitting a user bubble;
    // in-place replies attach optimistically to the target & thread drawer
    // without appending a stray user bubble to the bottom of the main timeline.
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
        re: normRe,
      };
      pendingSays.push(mine);
    }
    if (scrollBottom) {
      if (isKbFlipActive()) clearKbFlip({ flushVH: true });
      pendingUnreadAnchorOnVisible = false;
      clearScrollReadTimer();
      cancelActiveJump();
      cancelInitialAnchor();
      activeCollieRestore = null;
      unreadAnchorApplied = true;
      sessionUnreadMarkerId = "";
    } else if (keepRestore) {
      setCollieBottomStick(false);
      collieForceBottomUntil = 0;
    }
    if (shouldCommitRead) {
      const latestBeforeSend = latestPersistedEntryId();
      if (latestBeforeSend) commitChatRead(latestBeforeSend, { immediate: false });
    }
    const deferMobileSide = narrow() && view === "collie" && !!document.body?.classList?.contains("show-main");
    renderSuper({ scrollBottom, ...(keepRestore ? { restore: keepRestore } : {}) });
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
        client_msg_id: clientMsgID,
        machine: "machine" in p ? (t.machine || "local") : "",
        kind: "kind" in p ? t.kind : "",
        model: "model" in p || "kind" in p ? model : "",
        effort: "effort" in p || "kind" in p ? sendEffort : "",
      };
      if (isPick) payload.pick = true;
      if (isInPlace) payload.in_place = true;
      r = await api("/api/super/say", { body: payload });
    } catch (err) {
      if (mine) {
        const idx = pendingSays.indexOf(mine);
        if (idx >= 0) pendingSays.splice(idx, 1);
      }
      if (restoreRe && normRe && !replyTo) setReply(chatEntries().find((x) => x.id === normRe.entry), { focus: false, mode: re?.mode });
      opts.onRollback?.();
      const errSc = !scrollBottom && view === "collie" ? viewScroller("collie") : null;
      const errRestore = errSc && !isCollieNearBottom(errSc)
        ? (captureEntryAnchor(errSc, normRe?.entry || "") || captureColliePos(errSc))
        : null;
      if (errRestore) errRestore.atBottom = false;
      renderSide();
      renderSuper(errRestore ? { restore: errRestore } : undefined);
      throw err;
    }
    if (mine) {
      // The hub's copy may already be here (its push beat the reply): swap seamlessly now.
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
    if (!sup.router?.alive) toast(tx("collie.waking", "正在唤醒 Collie…"));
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
      if (superScrollRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(superScrollRAF); superScrollRAF = 0; }
      if (want < maxTop - AT_BOTTOM_PX) { collieForceBottomUntil = 0; setCollieBottomStick(false); }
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
    if (replyTo && (replyTo.entry === id || isSuperComposerEmpty())) setReply(null);
    const e = chatEntries().find((x) => x.id === id);
    const sc = viewScroller("collie");
    const nearBot = isCollieNearBottom(sc);
    const isInPlace = !nearBot;
    const shouldCommitRead = nearBot || (!!opts.inDrawer && computeUnreadInfo().count === 0);
    let keepSnap = null;
    if (!opts.inDrawer && !nearBot) {
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
      unreadAnchorApplied = true;
      keepSnap = captureEntryAnchor(sc, id) || captureColliePos(sc);
      if (keepSnap) keepSnap.atBottom = false;
    }
    pickedReplyOpts.set(id, { state: "custom", text, at: new Date().toISOString(), sending: true, inPlace: isInPlace });
    markDecisionJustSettled(id);
    markTopicReadByEntryId(id, chatEntries(), { wholeTopic: true, skipRender: true });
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
      // Let renderSuper / patchReplyReceiptInPlace drive is-sending from state;
      // a manual classList mutation here would desync the _collieOptsHtml cache.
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
    // #t17087: jump from a greyed "superseded" receipt to the newer live
    // duplicate card. The chip lives inside <summary>, so preventDefault also
    // stops the details toggle.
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

      // Mobile (<=760px) Plan B: never expand mid-stream; attach compact quote strip to bottom composer.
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
        const target = chatEntries().find((x) => x.id === id);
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

      // Desktop (>760px) / Drawer Plan A: smooth 1px multiline inline comment card right below options.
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
    if (replyTo && (replyTo.entry === id || isSuperComposerEmpty())) setReply(null);
    const canPlayOptSettle = !prefersReducedMotion() && !document.hidden
      && typeof grp.getAnimations === "function" && !!grp.classList && !!b.classList;
    if (canPlayOptSettle) {
      b.classList.add("is-chosen");
      grp.classList.add("is-settling");
      await new Promise((r) => setTimeout(r, 110));
    }
    const e = chatEntries().find((x) => x.id === id);
    const sc = viewScroller("collie");
    const nearBot = isCollieNearBottom(sc);
    const shouldCommitRead = nearBot || (!!opts.inDrawer && computeUnreadInfo().count === 0);
    let keepSnap = null;
    if (!opts.inDrawer && !nearBot) {
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
      unreadAnchorApplied = true;
      keepSnap = captureEntryAnchor(sc, id) || captureColliePos(sc);
      if (keepSnap) keepSnap.atBottom = false;
    }
    pickedReplyOpts.set(id, { state: "picked", text, at: new Date().toISOString(), sending: true });
    markDecisionJustSettled(id);
    markTopicReadByEntryId(id, chatEntries(), { wholeTopic: true, skipRender: true });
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
          sup.router.model = res.model || "";
          sup.router.fallback_active = false;
          sup.router.error = null;
        }
        renderCollieHead();
        renderCollieHeadPop();
        renderRouterPendingBars();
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
      // State-only flip: the SSE reconciliation render (or the next renderSuper)
      // syncs is-sending on the reused receipt via patchReplyReceiptInPlace.
      // Manually stripping the class here mutated the DOM outside the keyed
      // patch cache and could fight the in-place reconciliation.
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
        if (tid && picked.length) addInlineFileEntries(tid, picked.map((file) => ({ candidates: [{ file }] })), "pick");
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
        }
      })();
      list.push(f);
    }
    syncInlineFilesDom(entryId);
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

  $("#pending-wrap").addEventListener("click", (ev) => {
    const disAll = ev.target.closest("[data-dismiss-all]");
    if (disAll) { ev.preventDefault(); ev.stopPropagation(); dismissAllPending(); return; }
    const dis = ev.target.closest("[data-dismiss]");
    if (dis) { ev.preventDefault(); ev.stopPropagation(); dismissPending(dis.dataset.dismiss); return; }
    const unpin = ev.target.closest("[data-unpin]");
    if (unpin) { ev.preventDefault(); ev.stopPropagation(); togglePin(unpin.dataset.unpin, false); return; }
    if (ev.target.closest("[data-toggle-pending]")) { ev.preventDefault(); pendingOpen = !pendingOpen; renderPendingBar(); return; }
    const go = ev.target.closest("[data-goto-pending]");
    if (go) {
      ev.preventDefault();
      if (go.dataset.pickPin) activePinId = go.dataset.pickPin;
      jumpToEntry(go.dataset.gotoPending);
    }
  });
  document.addEventListener("click", (ev) => {
    if (pendingOpen && !ev.composedPath().includes($("#pending-wrap"))) { pendingOpen = false; renderPendingBar(); }
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && pendingOpen && !document.querySelector("dialog[open]")) {
      const returnFocus = $("#pending-list")?.contains?.(document.activeElement);
      pendingOpen = false;
      renderPendingBar();
      if (returnFocus) $("#pending-bar")?.querySelector?.("[data-toggle-pending]")?.focus?.();
    }
  });

  bindComposer($("#super-composer"), $("#super-input"), async (text, ctx) => {
    const re = ctx?.re || null;
    const isInPlace = !!(re?.entry && !ctx?.nearBot);
    const targetEntry = re?.entry ? chatEntries().find((x) => x.id === re.entry) : null;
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
        restore: isInPlace ? ctx?.restore : null,
        onRollback: () => {
          if (marksDecision) pickedReplyOpts.delete(targetEntry.id);
          if (re?.mode === "supplement" && re.entry) setInlineDraft(re.entry, text);
        },
      });
      if (marksDecision) {
        const picked = pickedReplyOpts.get(targetEntry.id);
        if (picked) {
          // renderSuper / receipt patch drives the is-sending class uniformly.
          picked.sending = false;
        }
      }
    } catch (err) {
      if (marksDecision) pickedReplyOpts.delete(targetEntry.id);
      throw err;
    }
  }, () => targetNow().machine, {
    fallbackToHubOnOffline: true,
    beforeSend: () => {
      const re = replyTo;
      const sc = view === "collie" ? viewScroller("collie") : null;
      const nearBot = !re?.entry || isCollieNearBottom(sc);
      let keepSnap = null;
      if (re?.entry) {
        inlineDecisionDrafts.delete(re.entry);
        if (!nearBot && sc) {
          cancelCollieLayoutLock();
          cancelInitialAnchor();
          activeCollieRestore = null;
          unreadAnchorApplied = true;
          keepSnap = captureEntryAnchor(sc, re.entry) || captureColliePos(sc);
          if (keepSnap) keepSnap.atBottom = false;
        }
      }
      setReply(null);
      return { re, nearBot, restore: keepSnap };
    },
    onError: (ctx) => {
      const re = ctx?.re;
      if (re && !replyTo) setReply(chatEntries().find((x) => x.id === re.entry), { focus: false, mode: re.mode });
    },
  });

