  const ONB_CODES = ["not_installed", "auth", "region", "rate", "quota", "network", "launch_failed", "unknown"];
  const ONB_BADGE = {
    not_installed: { key: "collie.onb.failBadge.not_installed", zh: "引擎未安装" },
    auth: { key: "collie.onb.failBadge.auth", zh: "凭据已过期" },
    region: { key: "collie.onb.failBadge.region", zh: "当前地区不支持" },
    rate: { key: "collie.onb.failBadge.rate", zh: "额度暂受限" },
    quota: { key: "collie.onb.failBadge.quota", zh: "额度不足" },
    network: { key: "collie.onb.failBadge.network", zh: "网络连接异常" },
    launch_failed: { key: "collie.onb.failBadge.launch_failed", zh: "启动失败" },
    unknown: { key: "collie.onb.failBadge.unknown", zh: "启动遇到问题" },
  };
  const ONB_TITLE = {
    not_installed: { key: "collie.onb.failTitle.not_installed", zh: "没有找到可用的引擎" },
    auth: { key: "collie.onb.failTitle.auth", zh: "{engine} 登录态已过期" },
    region: { key: "collie.onb.failTitle.region", zh: "{engine} 不支持当前网络地区" },
    rate: { key: "collie.onb.failTitle.rate", zh: "{engine} 当前触发频率限制" },
    quota: { key: "collie.onb.failTitle.quota", zh: "{engine} 额度已用完" },
    network: { key: "collie.onb.failTitle.network", zh: "{engine} 连接网络失败" },
    launch_failed: { key: "collie.onb.failTitle.launch_failed", zh: "{engine} 启动失败" },
    unknown: { key: "collie.onb.failTitle.unknown", zh: "{engine} 暂时无法启动" },
  };
  const ONB_HUMAN = {
    not_installed: { key: "collie.onb.failHuman.not_installed", zh: "没有在本机找到 {engine} 的可执行文件。请先安装该引擎并完成登录，或一键切换到其他已安装引擎。" },
    auth: { key: "collie.onb.failHuman.auth", zh: "你已登录 Collie，但底层 {engine} CLI 的本机登录凭据已失效，暂时无法建立对话。你可以先一键切到其他已就绪引擎，或在终端重新登录后重试。" },
    region: { key: "collie.onb.failHuman.region", zh: "当前网络出口落在了该引擎不支持的地区（常见为代理节点波动）。可切换代理节点后重试，或直接切换到其他已装引擎。" },
    rate: { key: "collie.onb.failHuman.rate", zh: "上游接口返回了临时限流，预计几分钟后自动恢复。你可以先切到本机已就绪的其他引擎继续对话。" },
    quota: { key: "collie.onb.failHuman.quota", zh: "{engine} 账户额度或余额已用完，暂时无法发起请求。请在对应账户补充额度后重试，或切换到其他已装引擎。" },
    network: { key: "collie.onb.failHuman.network", zh: "{engine} 无法连接到网络服务，可能是网络、代理或 DNS 问题。检查网络后重试，或切换到其他已装引擎。" },
    launch_failed: { key: "collie.onb.failHuman.launch_failed", zh: "{engine} 进程启动后未能就绪。可展开技术细节查看原始诊断，或重试启动、切换其他引擎。" },
    unknown: { key: "collie.onb.failHuman.unknown", zh: "{engine} 启动时遇到未预期的问题。展开技术细节查看诊断，或重试启动、切换其他已装引擎。" },
  };
  const ONB_HINT = {
    region: { key: "collie.onb.hint.region", zh: "切换代理节点到受支持地区后点击重试，或切换其他引擎。" },
    rate: { key: "collie.onb.hint.rate", zh: "等待几分钟后点击重试。" },
    quota: { key: "collie.onb.hint.quota", zh: "在对应 CLI 账户中补充额度后重试。" },
    network: { key: "collie.onb.hint.network", zh: "检查网络或代理设置后重试。" },
    generic: { key: "collie.onb.hint.generic", zh: "查看上方诊断，或切换其他引擎。" },
  };
  function cliAuthMeta(kind, loginCmd) {
    const wk = onbWebKind(kind || sup.router?.kind || "");
    const engine = wk === "antigravity" ? "Antigravity"
      : wk === "claude" ? "Claude Code"
      : wk === "codex" ? "Codex"
      : wk === "cursor" ? "Cursor"
      : (onbEngineName(wk) || wk || "CLI");
    const bin = wk === "antigravity" ? "agy"
      : wk === "claude" ? "claude"
      : wk === "codex" ? "codex"
      : wk === "cursor" ? "cursor-agent"
      : (wk || "cli");
    const cmd = String(loginCmd || "").trim() || (
      wk === "antigravity" ? "agy"
        : wk === "claude" ? "claude auth login"
        : wk === "codex" ? "codex login"
        : wk === "cursor" ? "cursor-agent login"
        : bin
    );
    return { wk, engine, bin, cmd };
  }
  function onbRetryHint(code, kind) {
    if (code === "auth") {
      const cmd = kind === "antigravity" ? "agy"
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
  function routerAuthNoticeError(r) {
    if (!r || r.alive || r.status === "starting") return null;
    if (!r.error || r.error.code !== "auth") return null;
    return r.error;
  }
  function renderRouterAuthNotice(r) {
    const err = routerAuthNoticeError(r);
    if (!err) return "";
    const meta = cliAuthMeta(err.kind || r.kind, err.login_cmd);
    const titleText = err.reason === "not_signed_in"
      ? tx("collie.authNotice.titleNotSignedIn", "你已登录 Collie，但底层 {engine} CLI（{bin}）尚未登录", { engine: meta.engine, bin: meta.bin })
      : tx("collie.authNotice.titleExpired", "你已登录 Collie，但底层 {engine} CLI（{bin}）登录态已失效", { engine: meta.engine, bin: meta.bin });
    const cmdChip = `<span class="ra-cmd-wrap"><code class="ask-login-cmd">${esc(meta.cmd)}</code><button type="button" class="ra-copy" data-act="copy-cli-cmd" data-cmd="${esc(meta.cmd)}" aria-label="${esc(tx("collie.authNotice.copyAria", "复制终端登录命令 {cmd}", { cmd: meta.cmd }))}"><svg viewBox="0 0 16 16" aria-hidden="true"><rect x="5" y="5" width="8" height="8" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.4"/><path d="M3 10.5V3.5A1.5 1.5 0 0 1 4.5 2h7" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/></svg></button><span class="ra-copy-tip" role="status"></span></span>`;
    const stepTpl = tx("collie.authNotice.step", "请先在电脑终端运行 {cmd} 完成登录，再点「我已登录，重试」（排队中的消息不会丢）。");
    const stepHTML = esc(stepTpl).replace("{cmd}", cmdChip);
    const retryBtn = `<button type="button" class="ask-login-retry" data-act="login-retry"><svg class="ask-login-retry-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 12a8 8 0 1 1-2.34-5.66" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/><path d="M20 4v4h-4" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg><span class="ask-login-retry-label">${esc(tx("collie.askLoginRetry", "我已登录，重试"))}</span></button>`;
    const switchBtn = `<button type="button" class="ra-switch" data-act="open-engine-pop">${esc(tx("collie.authNotice.switchEngine", "切换引擎"))}</button>`;
    return `<div class="router-auth-note" role="note" data-router-auth-code="auth" data-router-auth-kind="${esc(meta.wk)}"><div class="ra-main"><div class="ra-title"><span class="dot blocked" aria-hidden="true"></span><span>${esc(titleText)}</span></div><div class="ra-step">${stepHTML}</div></div><div class="ra-actions">${retryBtn}${switchBtn}</div></div>`;
  }
  function routerRegionNoticeError(r) {
    if (!r || r.status === "starting" || r.status === "working") return null;
    if (!r.error || r.error.code !== "region") return null;
    return r.error;
  }
  function renderRouterRegionNotice(r) {
    const err = routerRegionNoticeError(r);
    if (!err) return "";
    const meta = cliAuthMeta(err.kind || r.kind, err.login_cmd);
    const titleText = tx("collie.regionNotice.title", "当前网络出口落在了该引擎不支持的地区（常见为代理节点波动）");
    const stepText = tx("collie.regionNotice.step", "已自动重试 1 次仍未恢复。可切换代理节点后点「重试」，或直接「切换其他引擎」（排队中的消息不会丢）。");
    const retryBtn = `<button type="button" class="ask-login-retry" data-act="region-retry"><svg class="ask-login-retry-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 12a8 8 0 1 1-2.34-5.66" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/><path d="M20 4v4h-4" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg><span class="ask-login-retry-label">${esc(tx("collie.regionNotice.retry", "重试"))}</span></button>`;
    const switchBtn = `<button type="button" class="ra-switch" data-act="open-engine-pop">${esc(tx("collie.regionNotice.switchEngine", "切换其他引擎"))}</button>`;
    return `<div class="router-auth-note router-region-note" role="note" data-router-auth-code="region" data-router-auth-kind="${esc(meta.wk)}"><div class="ra-main"><div class="ra-title"><span class="dot blocked" aria-hidden="true"></span><span>${esc(titleText)}</span></div><div class="ra-step">${esc(stepText)}</div></div><div class="ra-actions">${retryBtn}${switchBtn}</div></div>`;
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
        cacheSettingsData(res, true);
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
      else location.hash = "#/auto?tab=integrations";
    }
  });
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
    readySavingModel: "",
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
  function onbModelInfo(kind) {
    const cur = onb.models[kind];
    if (cur?.models?.length) return cur;
    const cached = kind ? modelInfoResolved[chpKindKey(kind) + "@"] : null;
    return cached?.models?.length ? cached : (cur || { models: [], default: "" });
  }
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
    const d = onb.data, r = sup.router || {}, useSet = chpUseSettingsBase(r);
    const kind = onbWebKind((useSet && chpSettingsBase.router_kind) || r.kind || d?.current || onb.selectedKind);
    const defId = kind ? onbDefaultModelId(kind) : "";
    const modelId = useSet
      ? (chpSettingsBase.router_model || defId || r.model || d?.model || "")
      : (r.model || d?.model || defId);
    return { kind, modelId, label: modelId ? onbModelLabel(kind, modelId) : "" };
  }
  function onbFastRecModel(kind, models, defId, activeId) {
    if (models.length < 2) return { id: "", fast: false };
    const tok = (w) => new RegExp(`(?:^|[-_/:(\\s])${w}(?:$|[-_/:)\\s])`, "i");
    const find = (w) => models.find((m) => m && tok(w).test(`${m.id} ${m.label || ""}`));
    const base = String(activeId || defId || "").match(/^(.+)-(?:off|minimal|low|medium|high|xhigh|max)$/i);
    const hit = (base && models.find((m) => m?.id?.toLowerCase() === base[1].toLowerCase() + "-medium"))
      || find("sonnet") || find("medium")
      || (kind === "cursor" && models.find((m) => m?.id?.toLowerCase() === "auto"))
      || find("(?:mini|flash|fast)");
    if (hit) return { id: hit.id, fast: true };
    return defId && models.some((m) => m?.id === defId) ? { id: defId, fast: false } : { id: "", fast: false };
  }
  function onbReadyQuickModels(kind, activeId) {
    const info = onbModelInfo(kind), all = (info.models || []).filter((m) => m?.id);
    if (all.length < 2) return { list: [], rec: { id: "", fast: false }, hasMore: false };
    const rec = onbFastRecModel(kind, all, info.default || "", activeId);
    if (all.length <= 4) return { list: all, rec, hasMore: false };
    const want = new Set([activeId, rec.id, info.default].filter((id) => id && all.some((m) => m.id === id)));
    for (const m of all) if (want.size < 4 && !/orchestrator/i.test(m.id)) want.add(m.id);
    for (const m of all) if (want.size < 4) want.add(m.id);
    return { list: all.filter((m) => want.has(m.id)), rec, hasMore: all.length > want.size };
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
      onb.readySavingModel,
      onbReadyModel().modelId,
      onb.data ? [onb.data.current || "", onb.data.model || "", onb.data.scanned_at || ""].join("|") : "",
      cliSig,
      engSig,
      modelSig,
      errSig,
      (sup.router && sup.router.status) || "",
      sup.router && sup.router.alive ? 1 : 0,
      sup.router && sup.router.pending ? 1 : 0,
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

  async function loadOnboarding(force, silent) {
    if (!force && onb.loadState !== "") return;
    const seq = ++onb.fetchSeq;
    if (!silent) onb.loadState = "loading";
    try {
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
      const curKind = onbWebKind((sup.router && sup.router.kind) || d.current);
      if (curKind && !kinds.includes(curKind)) kinds.push(curKind);
      if (!onb.selectedKind || !kinds.includes(onb.selectedKind)) {
        const cur = onbWebKind(d.current);
        onb.selectedKind = cur && kinds.includes(cur) ? cur : (kinds[0] || "");
      }
      if (!onb.selectedModel) onb.selectedModel = "";
      try { renderSuper({ force: true }); } catch {}
      await Promise.all(kinds.map((kind) => ensureOnbModels(kind)));
      if (seq !== onb.fetchSeq) return;
      try { renderSuper({ force: true }); } catch {}
    } catch {
      if (seq !== onb.fetchSeq) return;
      if (!silent) {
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
    const quick = onbReadyQuickModels(rm.kind || onb.selectedKind, rm.modelId);
    const busy = !!(onb.readySavingModel || chpModelSaving !== null);
    let quickHtml = "";
    if (quick.list.length >= 2) {
      const hasChk = quick.list.some((m) => m.id === rm.modelId);
      const chk = `<svg class="ready-model-chk" viewBox="0 0 16 16" aria-hidden="true"><path d="M3.2 8.4l3.1 3.1 6.5-6.8"/></svg>`;
      const chips = quick.list.map((m, i) => {
        const on = m.id === rm.modelId, isRec = quick.rec.id === m.id;
        const recTag = isRec ? `<span class="ready-model-rec">${esc(quick.rec.fast ? tx("collie.onb.fastRecTag", "快 · 推荐") : tx("collie.onb.recPill", "推荐"))}</span>` : "";
        const ttl = isRec && quick.rec.fast ? ` title="${esc(tx("collie.onb.fastRecTitle", "推荐快速档"))}"` : "";
        return `<button type="button" class="ready-model-chip${onb.readySavingModel === m.id ? " is-saving" : ""}${isRec ? " is-rec" : ""}" role="radio" aria-checked="${on}" tabindex="${on || (!hasChk && !i) ? 0 : -1}" data-onb-ready-model="${esc(m.id)}"${ttl}${busy ? " disabled" : ""}>${on ? chk : ""}<span class="ready-model-name">${esc(m.label || onbHumanModelId(m.id))}</span>${recTag}</button>`;
      }).join("");
      const more = quick.hasMore ? `<button type="button" class="ready-model-more" data-onb-open-pop>${esc(tx("collie.onb.moreModels", "更多"))}</button>` : "";
      quickHtml = `<div class="ready-models-row"><div class="ready-models" role="radiogroup" aria-label="${esc(tx("collie.onb.readyModelsAria", "常用模型快选"))}">${chips}</div>${more}</div>`;
    }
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
        </div>${quickHtml}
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
                  <span class="engine-ico" aria-hidden="true">${engineGlyph(kind)}</span>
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
        right = `<span class="cli-state-ok">${esc(cli.version || tx("collie.onb.cliInstalled", "已安装"))}</span>`;
      } else if (hasCmd) {
        right = `<button type="button" class="cli-copy-btn${copied ? " is-copied" : ""}" data-onb-copy-cli="${esc(cli.id)}">${copied ? esc(tx("collie.onb.copied", "✓ 已复制")) : esc(tx("collie.onb.copyInstall", "复制安装命令"))}</button>`;
      } else {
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
    const isNotSignedIn = code === "auth" && err.reason === "not_signed_in";
    const authMeta = cliAuthMeta(errKind, err.login_cmd);
    const badgeText = isNotSignedIn
      ? tx("collie.onb.failBadge.authNotSignedIn", "底层引擎未登录")
      : tx(ONB_BADGE[code].key, ONB_BADGE[code].zh);
    const titleText = isNotSignedIn
      ? tx("collie.onb.failTitle.authNotSignedIn", "底层 {engine} CLI 尚未登录", { engine: authMeta.engine })
      : tx(ONB_TITLE[code].key, ONB_TITLE[code].zh, engineVar);
    const humanText = isNotSignedIn
      ? tx("collie.onb.failHuman.authNotSignedIn", "你已登录 Collie，但底层 {engine} CLI（{bin}）还未在终端登录。请先在本机终端运行 {cmd} 完成登录，再点击下方重试，或直接一键切到其他已就绪引擎。", { engine: authMeta.engine, bin: authMeta.bin, cmd: authMeta.cmd })
      : tx(ONB_HUMAN[code].key, ONB_HUMAN[code].zh, engineVar);
    const hint = (code === "auth" && err.login_cmd)
      ? { cmd: String(err.login_cmd) }
      : onbRetryHint(code, errKind);
    const hintChip = hint.cmd
      ? `<code class="tech-cmd">${esc(hint.cmd)}</code>`
      : `<code>${esc(hint.text || "")}</code>`;
    const altEngines = onbEngineRows().filter((e) => onbWebKind(e.kind) !== errKind);
    const altCtaIdle = esc(tx("collie.onb.altCta", "一键切换 →"));
    const altCtaBusy = esc(tx("collie.onb.altSwitching", "切换中…"));
    const altsHtml = altEngines.map((alt, i) => {
      const altKind = onbWebKind(alt.kind);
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
    const enterCls = onb.renderedPhase !== phase ? " is-entering" : "";
    onb.renderedPhase = phase;
    if (phase === "ready") return onbRenderReady(enterCls);
    if (phase === "pick") return onbRenderPick(enterCls);
    if (phase === "none") return onbRenderNone(enterCls);
    if (phase === "fail") return onbRenderFail(enterCls);
    return onbRenderLoading(enterCls);
  }

  function onbOpenHeadPop() {
    const btn = chpBtnEl();
    try {
      if (btn && typeof btn.click === "function") { btn.click(); return; }
    } catch {}
    const pop = chpPopEl();
    try {
      if (pop && typeof pop.showPopover === "function") pop.showPopover();
    } catch {}
  }

  async function onbPickReadyModel(modelId) {
    if (!modelId || onb.readySavingModel || chpModelSaving !== null) return;
    if (modelId === onbReadyModel().modelId) return;
    onb.readySavingModel = modelId;
    try { renderSuper({ force: true }); } catch {}
    try {
      await chpPickModel(modelId);
    } finally {
      onb.readySavingModel = "";
      try { renderSuper({ force: true }); } catch {}
    }
  }

  function onbEnsureBound() {
    if (onb.bound) return;
    const box = $("#super-thread");
    if (!box || typeof box.addEventListener !== "function") return;
    onb.bound = true;
    box.addEventListener("click", (e) => { void onbThreadClick(e); });
    box.addEventListener("keydown", (e) => {
      const chip = e.target?.closest?.(".ready-models [data-onb-ready-model]");
      const chips = chip ? Array.from(chip.closest(".ready-models")?.querySelectorAll?.("[data-onb-ready-model]") || []) : [];
      const i = chips.indexOf(chip);
      if (i < 0 || chips.length < 2) return;
      const n = e.key === "ArrowRight" || e.key === "ArrowDown" ? (i + 1) % chips.length
        : e.key === "ArrowLeft" || e.key === "ArrowUp" ? (i - 1 + chips.length) % chips.length
        : e.key === "Home" ? 0 : e.key === "End" ? chips.length - 1 : -1;
      if (n < 0) return;
      e.preventDefault();
      chips[n].focus?.({ preventScroll: true });
    });
    box.addEventListener("toggle", (e) => {
      const d = e.target && e.target.closest ? e.target.closest("details.tech-details") : null;
      if (d) onb.diagOpen = !!d.open;
    }, true);
  }

  async function onbThreadClick(e) {
    let el = null;
    try {
      el = e.target && e.target.closest ? e.target.closest(
        "[data-onb-open-pop],[data-onb-ready-model],[data-onb-select],[data-onb-model],[data-onb-launch],[data-onb-quick-launch],"
        + "[data-onb-copy-cli],[data-onb-guide-cli],[data-onb-goto-pick],[data-onb-rescan],[data-onb-copy-diag],"
        + "[data-onb-switch-recover],[data-onb-retry]") : null;
    } catch { el = null; }
    if (!el || el.disabled) return;
    try {
      if (el.hasAttribute("data-onb-open-pop")) { onbOpenHeadPop(); return; }
      if (el.hasAttribute("data-onb-ready-model")) {
        void onbPickReadyModel(el.getAttribute("data-onb-ready-model") || "");
        return;
      }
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
    if (forceBottom && anchorWin) exitAnchorWindowToTail();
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
    const initialBottomLock = !forceBottom && !holdRestore && !activeThreadRoot && !anchorWin
      && (collieInitialAnchor?.mode === "bottom" || (collieInitialAnchor?.mode === "unread-auto" && collieInitialAnchor.atBottom))
      && performance.now() <= collieInitialAnchor.until;
    const stickBottomLock = !forceBottom && !holdRestore && !activeThreadRoot && !anchorWin
      && performance.now() < collieForceBottomUntil;
    const needDistRead = !forceBottom && !drawerFreezeMain && !anchorWin && !holdRestore && !initialBottomLock && !stickBottomLock;
    const distBefore = needDistRead ? (scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight) : 0;
    const atBottom = forceBottom ? true : (drawerFreezeMain || anchorWin) ? false : holdRestore ? !!holdRestore.atBottom : (initialBottomLock || stickBottomLock || distBefore <= AT_BOTTOM_PX);
    if (forceBottom) {
      setCollieBottomStick(true);
      collieForceBottomUntil = performance.now() + 4000;
    } else if (drawerFreezeMain || anchorWin) {
      collieForceBottomUntil = 0;
    } else if (holdRestore && !holdRestore.atBottom) {
      setCollieBottomStick(false);
      collieForceBottomUntil = 0;
    }
    const activeJumping = !!activeJump;
    const flashHighlighting = flashEntry.until > Date.now();
    const suppressAutoBottom = activeJumping || flashHighlighting;
    const shouldApplyUnreadAnchor = (wantUnreadAnchor || !unreadAnchorApplied) && !forceBottom && !holdRestore && !activeThreadRoot && !activeJumping && !anchorWin && view === "collie";
    const needLiveAnchor = (!atBottom || flashHighlighting) && !forceBottom && !holdRestore && !activeJumping && !shouldApplyUnreadAnchor && collieInitialAnchor?.mode !== "unread" && collieInitialAnchor?.mode !== "unread-auto";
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
    const wasWorking = !wk.hidden && !wk.classList?.contains?.("is-ack-leaving");
    const wasSilentAck = !wk.hidden && !!wk.classList?.contains?.("is-ack-flash");
    const prevBusy = wasWorking ? wk.textContent : "";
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
    const stText = r.replied
      ? tx("collie.st.wrapping", "在收尾")
      : (r.turn_kind === "background" && (r.status === "working" || r.status === "waiting" || r.status === "starting")
        ? tx("collie.head.background", "后台处理中")
        : collieStatus(r.status));
    setHTML(st, `<span class="dot ${esc(collieDot(r.status))}"></span>${esc(stText)}`);
    const rawBusyInfo = resolveSuperBusy(r, allEntries, opts || {});
    const busyInfo = (drawerSideBySide || anchorWin) ? null : rawBusyInfo;
    const busy = busyInfo?.text || null;
    const busyChanged = (busy || "") !== prevBusy;
    if (busyChanged) ensureLiveAnchor();
    st.hidden = !!busy;
    let keepWkLeaving = false;
    if (busy) {
      if (superSilentAckLeaveTimer) { clearTimeout(superSilentAckLeaveTimer); superSilentAckLeaveTimer = 0; }
      cancelSuperSilentAckCollapse(wk);
      const isSilentAckFlash = busyInfo.phase === "silent-ack";
      if (wk.className !== busyInfo.cls) wk.className = busyInfo.cls;
      if (wk.getAttribute?.("role") !== "status") {
        wk.setAttribute?.("role", "status");
        wk.setAttribute?.("aria-live", "polite");
        wk.setAttribute?.("aria-atomic", "true");
      }
      const syncSilentAckPaw = (wrapEl) => {
        if (!wrapEl) return;
        const curPaw = wrapEl.querySelector?.(".ack-paw");
        if (isSilentAckFlash) {
          if (!curPaw) {
            const pawNode = parseSuperNode(ICON_SILENT_PAW);
            const textNode = wrapEl.querySelector?.(".wk-t");
            if (pawNode) {
              if (textNode && textNode.parentNode === wrapEl) wrapEl.insertBefore(pawNode, textNode);
              else wrapEl.insertBefore(pawNode, wrapEl.firstElementChild || null);
            }
          }
        } else if (curPaw && curPaw.parentNode === wrapEl) {
          wrapEl.removeChild(curPaw);
        }
      };
      const effectivePrev = wk._swapTargetText || prevBusy;
      const curTextEl = wasWorking ? wk.querySelector?.(".wk-t") : null;
      if (curTextEl) {
        const swapTarget = curTextEl.parentElement?.classList?.contains?.("wk-wrap") ? curTextEl.parentElement : curTextEl;
        syncSilentAckPaw(swapTarget);
      }
      if (busy !== effectivePrev) {
        if (curTextEl) {
          const swapTarget = curTextEl.parentElement?.classList?.contains?.("wk-wrap") ? curTextEl.parentElement : curTextEl;
          if (wk._swapRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(wk._swapRAF); wk._swapRAF = 0; }
          if (wk._swapTimer) { clearTimeout(wk._swapTimer); wk._swapTimer = 0; }
          if (wk._swapOutTimer) { clearTimeout(wk._swapOutTimer); wk._swapOutTimer = 0; }
          wk._swapTargetText = "";
          if (opts?.wkRotate && !opts?.immediate && view === "collie" && !document.hidden && !prefersReducedMotion()) {
            wk._swapTargetText = busy;
            swapTarget.classList?.remove("is-swap");
            swapTarget.classList?.add("is-swap-out");
            wk._swapOutTimer = setTimeout(() => {
              wk._swapOutTimer = 0;
              const nextText = wk._swapTargetText;
              wk._swapTargetText = "";
              if (!nextText || wk.hidden) {
                swapTarget.classList?.remove("is-swap-out");
                return;
              }
              curTextEl.textContent = nextText;
              swapTarget.classList?.remove("is-swap-out");
            }, SUPER_WK_FADE_MS);
          } else {
            swapTarget.classList?.remove("is-swap-out");
            curTextEl.textContent = busy;
            if (view === "collie" && !document.hidden && !prefersReducedMotion()) {
              swapTarget.classList?.remove("is-swap");
              const armSwap = () => {
                wk._swapRAF = 0;
                swapTarget.classList?.add("is-swap");
                wk._swapTimer = setTimeout(() => {
                  wk._swapTimer = 0;
                  swapTarget.classList?.remove("is-swap");
                }, 280);
              };
              if (typeof requestAnimationFrame === "function") {
                wk._swapRAF = requestAnimationFrame(armSwap);
              } else {
                armSwap();
              }
            }
          }
        } else {
          wk._swapTargetText = "";
          wk.innerHTML = `<span class="avatar">${collieAvatarImgHTML()}</span><span class="wk-wrap">${isSilentAckFlash ? ICON_SILENT_PAW : ""}<span class="wk-t">${esc(busy)}</span></span>`;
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
      if (busyInfo.rotating) scheduleSuperWorkingRotate();
      else stopSuperWorkingRotate();
    } else {
      stopSuperWorkingRotate();
      if (wk._enterTimer) { clearTimeout(wk._enterTimer); wk._enterTimer = 0; }
      if (wk._swapTimer) { clearTimeout(wk._swapTimer); wk._swapTimer = 0; }
      if (wk._swapOutTimer) { clearTimeout(wk._swapOutTimer); wk._swapOutTimer = 0; }
      if (wk._swapRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(wk._swapRAF); wk._swapRAF = 0; }
      wk._swapTargetText = "";
      if (wk.dataset) delete wk.dataset.entering;
      wk.querySelector?.(".wk-wrap.is-swap")?.classList?.remove("is-swap");
      wk.querySelector?.(".wk-wrap.is-swap-out")?.classList?.remove("is-swap-out");
      if (superSilentAckCollapsing) {
        // A smooth row collapse is already running: keep the row mounted until it lands.
        keepWkLeaving = true;
      } else if (opts?.silentAckDone && wasSilentAck && view === "collie" && !document.hidden && !prefersReducedMotion()) {
        keepWkLeaving = true;
        wk.classList?.add("is-ack-leaving");
        if (superSilentAckLeaveTimer) clearTimeout(superSilentAckLeaveTimer);
        superSilentAckLeaveTimer = setTimeout(() => {
          superSilentAckLeaveTimer = 0;
          // Collapse the row box smoothly instead of hard-hiding it: a single-frame
          // hidden=true drops the whole row height (and shifts the pinned transcript).
          superSilentAckCollapsing = true;
          wk.style?.setProperty?.("--ack-collapse-h", Math.max(0, Number(wk.offsetHeight) || 0) + "px");
          wk.classList?.add("is-ack-collapsing");
          void wk.offsetHeight; // flush the starting height so the transition has a from-value
          wk.classList?.add("is-ack-collapsed");
          if (superSilentAckCollapseTimer) clearTimeout(superSilentAckCollapseTimer);
          superSilentAckCollapseTimer = setTimeout(() => {
            superSilentAckCollapseTimer = 0;
            superSilentAckCollapsing = false;
            wk.classList?.remove("is-ack-leaving", "is-ack-flash", "is-ack-collapsing", "is-ack-collapsed");
            wk.style?.removeProperty?.("--ack-collapse-h");
            wk.querySelector?.(".ack-paw")?.remove?.();
            wk.hidden = true;
          }, SUPER_SILENT_ACK_COLLAPSE_MS + 20);
        }, SUPER_SILENT_ACK_LEAVE_MS);
      } else {
        if (superSilentAckLeaveTimer) { clearTimeout(superSilentAckLeaveTimer); superSilentAckLeaveTimer = 0; }
        wk.classList?.remove("is-ack-leaving", "is-ack-flash");
      }
    }
    wk.hidden = !busy && !keepWkLeaving;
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

    const crewChanged = false;
    if (view === "collie" && !cachePreAuth) renderTarget();
    if (crew) {
      crew.hidden = true;
      if (crew.innerHTML) crew.innerHTML = "";
    }

    const isEmptyChat = !allEntries.length && !sup.entries.length && !pendingSays.length;
    const knownEntries = allKnownEntries();
    const onbHistoryFreeNow = onbHistoryFree(allEntries);
    const onbActiveNow = view === "collie" && !cachePreAuth && onbActive(onbHistoryFreeNow);
    if (onbActiveNow && onb.loadState === "") loadOnboarding();
    applyOnbComposer(onbActiveNow ? onbPhase() : "inactive");
    let curThreadInfo = { threads: new Map(), allThreads: new Map(), msgToRoot: new Map(), allMsgToRoot: new Map() };
    let knownThreadInfo = curThreadInfo;
    const pendList = activePending();
    const pinList = activePinned();
    ensureSuperAsksFresh();

    if (!isEmptyChat) {
      const unreadNow = computeUnreadInfo(liveChatEntries(), readCursorId);
      const curN = entryIdNum(readCursorId), markN = entryIdNum(sessionUnreadMarkerId);
      const markerStale = !sessionUnreadMarkerId || (curN > 0 && markN <= curN);
      if (shouldApplyUnreadAnchor) {
        sessionUnreadMarkerId = unreadNow.firstUnreadId;
      } else if (unreadNow.firstUnreadId && markN > 0 && entryIdNum(unreadNow.firstUnreadId) < markN) {
        sessionUnreadMarkerId = unreadNow.firstUnreadId;
      } else if (markerStale && (!atBottom || isMainOverlayBlocked()) && unreadNow.firstUnreadId) {
        sessionUnreadMarkerId = unreadNow.firstUnreadId;
      }
      curThreadInfo = computeReplyThreads(allEntries);
      knownThreadInfo = knownEntries === allEntries ? curThreadInfo : computeReplyThreads(knownEntries);
      if (activeThreadRoot && !knownThreadInfo.allThreads.has(activeThreadRoot) && activeThreadAnchor) {
        const migrated = knownThreadInfo.allMsgToRoot.get(activeThreadAnchor);
        if (migrated && knownThreadInfo.allThreads.has(migrated)) {
          if (tdDraftRoot === activeThreadRoot) tdDraftRoot = migrated;
          activeThreadRoot = migrated;
        }
      }
    }
    const finishSuperTopics = () => {
      if (!isEmptyChat) {
        syncTopicReadFromMainViewport({ threadInfo: knownThreadInfo, entries: knownEntries, allowDwellArm: true, skipRender: true });
      } else {
        ensureTopicReadSeeded(knownEntries);
      }
      renderCollieThreadsMenu(knownThreadInfo, knownEntries);
    };

    const curDayStamp = dayBounds();
    unreadSepDirty = false;
    const openFilePathNow = !$("#file-view")?.hidden ? (fvCur?.reqPath || "") : "";
    const routerAuthErr = !onbActiveNow ? routerAuthNoticeError(r) : null;
    const routerRegionErr = !onbActiveNow && !routerAuthErr ? routerRegionNoticeError(r) : null;
    const nextBodyKey = [
      curLang(),
      isEmptyChat ? "E" : "L",
      entriesFingerprint(allEntries),
      sessionUnreadMarkerId || "",
      olderShowRow ? 1 : 0,
      anchorWin ? 1 : 0,
      newerShowRow ? 1 : 0,
      curDayStamp,
      sup.hasPending ? 1 : 0,
      pendList.map((p) => `${p.id}:${pendingKindOf(p)}`).join(","),
      pinList.map((p) => p.id).join(","),
      dismissedLocal.size ? [...dismissedLocal].join(",") : "",
      pickedReplyOpts.size ? [...pickedReplyOpts.entries()].map(([k, v]) => `${k}:${v.sending ? 1 : 0}:${v.state || "picked"}:${v.inPlace ? 1 : 0}:${v.text}`).join(",") : "",
      openInlineDecisionId || "",
      replyTo?.mode === "supplement" ? (replyTo.entry || "") : "",
      inlineDraftDotsFingerprint(),
      clapLocalFingerprint(),
      downvoteLocalFingerprint(),
      superThreadWorkerFingerprint(),
      superAsksGen,
      onbActiveNow ? onbBodyPart() : "onb-off",
      routerAuthErr ? `${routerAuthErr.code}:${routerAuthErr.reason || ""}:${routerAuthErr.kind || ""}:${routerAuthErr.login_cmd || ""}:${routerAuthErr.at || ""}` : "",
      routerRegionErr ? `${routerRegionErr.code}:${routerRegionErr.kind || ""}:${routerRegionErr.at || ""}` : "",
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
      renderPendingBar({ skipJump: true, entries: knownEntries, threadInfo: knownThreadInfo });
      syncActiveFileMarks(box, openFilePathNow);
      if (!busyChanged && !crewChanged && !topBarChanged && !shouldApplyUnreadAnchor && !holdRestore && !forceBottom) {
        syncActiveThreadMarks(knownThreadInfo, { skipMenu: true });
        if (activeThreadRoot) syncThreadDrawer();
        updateSuperJump();
        return;
      }
      syncActiveThreadMarks(knownThreadInfo, { skipMenu: true });
      if (activeThreadRoot) syncThreadDrawer();
    } else {
      const items = [];
      if (olderShowRow) {
        items.push({ key: "__earlier__", sig: "earlier|" + curLang(), render: () => earlierRowHTML("loading") });
      }
      if (isEmptyChat) stickyRenderedQuotes.clear();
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
          <div class="ideas">${ONB_IDEAS.map((idea, i) => `<button data-idea="${esc(tx(`collie.idea${i + 1}Text`, idea.promptZh))}">${esc(tx(`collie.idea${i + 1}Label`, idea.labelZh))}</button>`).join("")}</div>${renderMobileNudgeHtml("onb")}</div>`,
        });
      } else {
        let prev = "", lastAt = 0;
        let prevCollieInfo = null;
        let unreadSepBefore = false;
        let lastUser = "", sinceUser = 0, lastEvent = "", lastEventId = "", lastCollie = "", sinceCollie = 0;
        let lastTalkRoot = "", sepSinceTalk = false;
        const renderedVisibleKeys = new Set();
        const threadInfo = curThreadInfo;
        const actionPendIds = new Set(pendList.map((p) => p.id));
        const pinIds = new Set(pinList.map((p) => p.id));
        const openFilePath = !$("#file-view")?.hidden ? (fvCur?.reqPath || "") : "";
        const workerByNameMap = getWorkerLookup().byName;
        const findWorkerEventBefore = (worker, idx) => {
          if (!worker) return "";
          for (let j = idx - 1; j >= 0; j--) {
            const p = allEntries[j];
            if (p.role !== "event" || p.ref !== worker || !p.id) continue;
            if (isHiddenSuperEntry(p)) continue;
            return p.id;
          }
          return "";
        };
        const buildQuoteInfo = (q, k, idx, tr, trTh) => {
          const targetId = q.entry || (q.worker ? findWorkerEventBefore(q.worker, idx) : "");
          const isWorkerQuote = !!(q.worker || threadInfo.workerReportOf?.has(k) || knownThreadInfo.workerReportOf?.has(k)
            || (targetId && (threadInfo.byId.get(targetId)?.role === "event" || knownThreadInfo.byId.get(targetId)?.role === "event")));
          const openRoot = !isWorkerQuote && trTh && trTh.totalCount >= 2 ? tr : "";
          const topicTitle = openRoot ? (trTh.title || "").trim() : "";
          const totalCount = openRoot ? trTh.totalCount : 0;
          const hasExplicitTopic = !!(openRoot && trTh.topic);
          return {
            q,
            targetId,
            isWorkerQuote,
            openRoot,
            topicTitle,
            totalCount,
            hasExplicitTopic,
            fullTitle: openRoot ? (trTh.fullTitle || "") : "",
            sig: `${targetId}|${openRoot}|${topicTitle}|${totalCount}|${hasExplicitTopic ? 1 : 0}|${q.who || ""}|${q.worker || ""}|${q.text || ""}`,
          };
        };
        const analyzeQuote = (e, idx, afterTimeSep) => {
          const k = entryKey(e);
          const tr = k ? (threadInfo.allMsgToRoot.get(k) || "") : "";
          const trTh = tr ? threadInfo.allThreads.get(tr) : null;
          const knownTr = k && knownThreadInfo !== threadInfo ? (knownThreadInfo.allMsgToRoot.get(k) || "") : "";
          const knownTh = knownTr ? knownThreadInfo.allThreads.get(knownTr) : null;
          const useKnown = !!(knownTh && knownTh.totalCount > (trTh?.totalCount || 0));
          const effectiveTr = useKnown ? knownTr : tr;
          const effectiveTh = useKnown ? knownTh : trTh;
          const quoteEntrySig = `${e.role || ""}|${e.at || ""}|${e.re?.entry || ""}|${e.re?.worker || ""}|${e.re?.who || ""}|${e.re?.text || ""}|${e.topic || ""}`;
          const retainSticky = () => {
            const sticky = k ? stickyRenderedQuotes.get(k) : null;
            if (!sticky || sticky.entrySig !== quoteEntrySig || !sticky.qi) return null;
            const prevQi = sticky.qi;
            if (!prevQi.isWorkerQuote && effectiveTh && effectiveTh.totalCount >= 2) {
              const nextQi = buildQuoteInfo(prevQi.q, k, idx, effectiveTr, effectiveTh);
              recordStickyQuote(k, quoteEntrySig, nextQi);
              return nextQi;
            }
            return prevQi;
          };
          let q = e.re;
          if (!q) {
            const synTh = (trTh && trTh.topic && trTh.totalCount >= 2) ? trTh
              : (knownTh && knownTh.topic && knownTh.totalCount >= 2) ? knownTh : null;
            const synTr = synTh === knownTh ? knownTr : tr;
            if (!synTh) return retainSticky();
            const allowSep = afterTimeSep && e.role !== "user";
            if (!allowSep && (lastTalkRoot === tr || (synTr && lastTalkRoot === synTr))) return retainSticky();
            let pos = synTh.list.indexOf(e);
            if (pos < 0 && k) pos = synTh.list.findIndex((x) => entryKey(x) === k);
            const prevInTh = pos > 0 ? synTh.list[pos - 1] : (pos === 0 && synTh.missingRoot ? synTh.missingRoot : null);
            if (!prevInTh) return retainSticky();
            const prevKey = prevInTh.missing ? (prevInTh.id || "") : entryKey(prevInTh);
            const prevVisible = !!(prevKey && renderedVisibleKeys.has(prevKey));
            if (!allowSep && prevVisible && ((prevKey === lastUser && !sinceUser) || (prevKey === lastCollie && !sinceCollie))) return retainSticky();
            q = prevInTh.missing
              ? { entry: prevInTh.id || "", who: prevInTh.who || tx("collie.historyMsg", "历史消息"), text: String(prevInTh.text || "") }
              : {
                  entry: prevInTh.id || prevKey,
                  who: threadWhoLabel(prevInTh),
                  text: threadEntryPlainText(prevInTh) || String(prevInTh.text || ""),
                };
          } else {
            const qEnt = q.entry ? (entryById.get(q.entry) || threadInfo.byId.get(q.entry) || knownThreadInfo.byId.get(q.entry)) : null;
            // Suppress redundant raw worker-report top quote bars now that worker reports are hidden from main chat.
            if (e.role === "collie" && qEnt && workerReportEvent(qEnt)) return null;
            const targetVisible = !!(q.entry && renderedVisibleKeys.has(q.entry));
            const workerTargetVisible = !!(!q.entry && q.worker && q.worker === lastEvent && lastEventId && renderedVisibleKeys.has(lastEventId));
            if (targetVisible && e.role === "user" && q.entry && ((q.entry === lastCollie && !sinceCollie) || (q.entry === lastUser && !sinceUser))) return retainSticky();
            if (!afterTimeSep) {
              if (targetVisible && q.entry && q.entry === lastUser && !sinceUser) return retainSticky();
              if (targetVisible && e.role === "collie" && q.entry && q.entry === lastUser && prev === "collie" && prevCollieInfo?.re?.entry === q.entry) return retainSticky();
              if (targetVisible && q.entry && q.entry === lastCollie && !sinceCollie) return retainSticky();
              if (targetVisible && q.entry && q.entry === lastEventId) return retainSticky();
              if (workerTargetVisible) return retainSticky();
            }
          }
          const qi = buildQuoteInfo(q, k, idx, effectiveTr || tr, effectiveTh || trTh);
          if (k) recordStickyQuote(k, quoteEntrySig, qi);
          return qi;
        };
        const renderQuoteHtml = (qi, e) => {
          if (!qi) return "";
          const { q, targetId, openRoot, topicTitle, totalCount, hasExplicitTopic, fullTitle } = qi;
          const eKey = entryKey(e);
          const snip = plainLine(q.text || "");
          if (openRoot) {
            const title = topicTitle || (q.who || "").trim();
            const redundant = !!(title && snip && (
              isThreadPreviewRedundant(snip, title, fullTitle) ||
              (!hasExplicitTopic && normalizeThreadCompareText(snip).startsWith(normalizeThreadCompareText(title)))
            ));
            const showBoth = !!(title && snip && !redundant);
            const body = showBoth
              ? `<span class="re-topic">${esc(title)}</span><span class="re-snip">${esc(snip)}</span>`
              : `<span class="re-topic">${esc(snip || title)}</span>`;
            const tail = totalCount >= 2 ? `<span class="re-tail" aria-hidden="true">${totalCount}${ICON_RE_CHEV}</span>` : "";
            const tip = showBoth ? `${title} · ${snip}` : (q.text || title);
            const gotoAttr = targetId ? ` data-goto="${esc(targetId)}"` : "";
            return `<button type="button" class="re" data-open-thread="${esc(openRoot)}" data-focus-msg="${esc(eKey)}"${gotoAttr} aria-expanded="false" title="${esc(tip)}">${body}${tail}</button>`;
          }
          const who = (q.who || "").trim();
          const body = who && snip
            ? `<span class="re-who">${esc(who)}</span><span class="re-snip">${esc(snip)}</span>`
            : `<span class="${who ? "re-who" : "re-snip"}">${esc(who || snip)}</span>`;
          if (targetId) {
            const targetEnt = entryById.get(targetId) || threadInfo.byId.get(targetId) || knownThreadInfo.byId.get(targetId);
            if (targetEnt && isHiddenSuperEntry(targetEnt)) {
              const wName = q.worker || (targetEnt.ref && targetEnt.ref !== ROUTER && !isPeerEventRef(targetEnt.ref) ? targetEnt.ref : "");
              if (wName) {
                return `<a class="re" href="#/w/${encodeURIComponent(wName)}" data-open-worker="${esc(wName)}" title="${esc(q.text || who)}">${body}</a>`;
              }
            }
            return `<a class="re" href="#" data-goto="${esc(targetId)}" title="${esc(q.text || who)}">${body}</a>`;
          }
          if (q.worker) {
            return `<a class="re" href="#/w/${encodeURIComponent(q.worker)}" data-open-worker="${esc(q.worker)}" data-goto-worker="${esc(q.worker)}" data-before="${esc(e.id || "")}" title="${esc(q.text || who)}">${body}</a>`;
          }
          return `<div class="re" title="${esc(q.text || who)}">${body}</div>`;
        };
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
            const pickNorm = receiptSummaryText(pickText);
            let skipped = false;
            shown = list.filter((r) => {
              if (!skipped && pickNorm && receiptSummaryText(r.text) === pickNorm) {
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
            unreadSepBefore = true;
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
            sepSinceTalk = true;
          } else if (at && talk && (!lastAt || at - lastAt > 10 * 60e3)) {
            const hadLastAt = !!lastAt;
            const tLabel = sepTime(at);
            items.push({
              key: "__tsep:" + eKey,
              sig: `tsep:${tLabel}`,
              render: () => `<div class="time-sep">${esc(tLabel)}</div>`,
            });
            prev = "";
            prevCollieInfo = null;
            if (hadLastAt) sepSinceTalk = true;
          }
          if (at) lastAt = at;
          const eRoot = eKey ? (threadInfo.allMsgToRoot.get(eKey) || "") : "";
          const eThreadRoot = eKey ? (threadInfo.msgToRoot.get(eKey) || "") : "";
          const qi = talk ? analyzeQuote(e, ei, sepSinceTalk) : null;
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
            threadRoot: eThreadRoot,
          } : null;
          const boundary = e.role === "collie"
            ? collieGroupBoundary(prevCollieInfo, curCollieInfo)
            : { join: false, reason: "not-collie" };
          const cont = !unreadSepBefore && e.role === "collie" && prev === "collie" && boundary.join;
          unreadSepBefore = false;
          prev = e.role;
          if (e.role === "collie") {
            prevCollieInfo = {
              role: "collie",
              key: eKey,
              at,
              re: e.re || null,
              hasDecisionCard,
              threadRoot: eThreadRoot,
            };
          } else {
            prevCollieInfo = null;
          }

          if (e.role === "user") {
            const qSig = qi ? qi.sig : "";
            const srcSig = `${e.source_label || ""}\x1f${e.source_url || ""}\x1f${e.source_handoff ? 1 : 0}`;
            const inPlaceHtml = renderInPlaceReceipts(e, eKey);
            const vidVerSig = VIDEO_EXT.test(e.text || "") ? `|vf:${failedMediaVideosVer}` : "";
            const isPinned = !!(e.id && pinIds.has(e.id));
            const isSilentAck = !!e.silent_ack;
            const msgSig = `u:${curLang()}:${srcSig}|${inPlaceHtml}${vidVerSig}|${e.text || ""}`;
            const sig = `u|${e.id || ""}|${at}|${isPinned ? 1 : 0}|sa:${isSilentAck ? 1 : 0}|${eRoot}|${curDayStamp}|q:${qSig}|${msgSig}`;
            const renderQuote = () => renderQuoteHtml(qi, e);
            const renderFoot = () => mineActs(e, at, isPinned, eRoot);
            items.push({
              key: eKey,
              role: "user",
              sig,
              msgSig,
              quoteSig: qSig,
              hasQuote: !!qi,
              renderQuote,
              canPromoteInPlace: true,
              entryId: e.id || "",
              pinned: isPinned,
              silentAck: isSilentAck,
              rootId: eRoot,
              at,
              renderFoot,
              render: () => {
                const pinBadge = isPinned ? `<div class="pin-ind">${ICON_PIN}<span>${esc(tx("collie.pinned", "已钉住"))}</span></div>` : "";
                const srcBadgeHtml = renderSourceBadgeHtml(e);
                const rootAttr = eRoot ? ` data-thread-root="${esc(eRoot)}"` : "";
                const parts = parseUserParts(e.text);
                const quoteHtml = renderQuote();
                const mediaHtml = renderUserAttachments(parts);
                const idTitleAttrs = `data-id="${esc(e.id)}"${at ? ` title="${esc(fullTime(at))}"` : ""}`;
                const quoteCls = quoteHtml ? " has-quote" : "";
                const pinCls = isPinned ? " is-pinned" : "";
                const ackCls = isSilentAck ? " has-silent-ack" : "";
                const silentAckHtml = isSilentAck ? renderSilentAckSlotHtml(e.id || "", { entering: isSilentAckEntering(e.id || "") }) : "";
                if (mediaHtml && !parts.hasBubbleContent) {
                  return `<div class="mine is-media-only${quoteCls}${pinCls}${ackCls}"${rootAttr}>${pinBadge}${srcBadgeHtml}${quoteHtml}<div class="msg user is-media-only" ${idTitleAttrs}>${mediaHtml}</div>${silentAckHtml}${inPlaceHtml}${renderFoot()}</div>`;
                }
                return `<div class="mine${mediaHtml ? " has-media" : ""}${quoteCls}${pinCls}${ackCls}"${rootAttr}>${pinBadge}${srcBadgeHtml}${quoteHtml}${mediaHtml}${renderUserMsgBubbleHtml(parts, idTitleAttrs, e.id || eKey)}${silentAckHtml}${inPlaceHtml}${renderFoot()}</div>`;
              },
            });
            renderedVisibleKeys.add(eKey);
            if (e.id) renderedVisibleKeys.add(e.id);
            lastUser = eKey; sinceUser = 0; lastEvent = ""; lastEventId = ""; sinceCollie++; lastTalkRoot = eRoot; sepSinceTalk = false;
          } else if (e.role === "collie") {
            const qSig = qi ? qi.sig : "";
            const srcSig = `${e.source_label || ""}\x1f${e.source_url || ""}\x1f${e.source_handoff ? 1 : 0}`;
            const copyOpenTarget = resolveCopyOpenTarget(e, entryById);
            const copyOpenUrl = copyOpenTarget ? copyOpenTarget.url : "";
            const copyOpenHandoff = !!(copyOpenTarget && copyOpenTarget.handoff);
            const copyOpenUsed = !!(copyOpenTarget && isCopyOpenUsed(e.id));
            const hasCoCheck = !!(copyOpenTarget && isPureCheckEntry(e));
            const actsCopyOpenTarget = hasCoCheck ? null : copyOpenTarget;
            const optsSig = hasDecisionCard ? replyOptsSig(e, ei, allEntries, actionPendIds, hasCoCheck ? { copyOpenTarget } : null) : "";
            const renderOpts = () => (hasDecisionCard ? replyOptsMarkup(e, ei, allEntries, actionPendIds, hasCoCheck ? { copyOpenTarget } : null) : "");
            const inPlaceHtml = renderInPlaceReceipts(e, eKey);
            const artifactsSig = entryArtifactsSig(e);
            const claps = effectiveClaps(e.id, e);
            const downvoted = effectiveDownvoted(e.id, e);
            const dvNote = downvoted && isDownvoteNoteActive(e.id);
            const isPinned = !!(e.id && pinIds.has(e.id));
            const msgSig = `c|${curLang()}|${e.id || ""}|${at}|${srcSig}|${artifactsSig}|${e.text || ""}`;
            const sig = `${msgSig}|q:${qSig}|${curDayStamp}|${cont ? 1 : 0}|${optsSig}|${inPlaceHtml}|p:${isPinned ? 1 : 0}|${eRoot}|cl:${claps}|dv:${downvoted ? 1 : 0}:${dvNote ? 1 : 0}|co:${copyOpenUrl}:${copyOpenHandoff ? 1 : 0}:${copyOpenUsed ? 1 : 0}:${hasCoCheck ? 1 : 0}|av:${identityProfile.rev}:${peerAvatarVersion}`;
            const renderQuote = () => renderQuoteHtml(qi, e);
            const renderFoot = () => msgActs(e, at, isPinned, eRoot, claps, actsCopyOpenTarget, downvoted, dvNote);
            items.push({
              key: eKey,
              role: "collie",
              sig,
              msgSig,
              quoteSig: qSig,
              renderQuote,
              optsSig,
              renderOpts,
              inPlaceHtml,
              canPromoteCollieInPlace: true,
              entryId: e.id || "",
              at,
              cont,
              hasQuote: !!qi,
              pinned: isPinned,
              claps,
              downvoted,
              dvNote,
              copyOpenTarget,
              copyOpenUrl,
              copyOpenHandoff,
              copyOpenUsed,
              hasCoCheck,
              rootId: eRoot,
              renderFoot,
              render: () => {
                const pinBadge = isPinned ? `<div class="pin-ind">${ICON_PIN}<span>${esc(tx("collie.pinned", "已钉住"))}</span></div>` : "";
                const srcBadgeHtml = renderSourceBadgeHtml(e);
                const rootAttr = eRoot ? ` data-thread-root="${esc(eRoot)}"` : "";
                const quoteHtml = renderQuote();
                const artifactsHtml = renderEntryArtifacts(e, "");
                const optsHtml = renderOpts();
                const bodyText = e.tone === "quota-switch" && curLang() === "en" ? locEv(e.text) : e.text;
                return `<div class="say${cont ? " cont" : ""}${quoteHtml ? " has-quote" : ""}${isPinned ? " is-pinned" : ""}${claps > 0 ? " has-claps" : ""}${downvoted ? " has-downvote" : ""}${copyOpenTarget ? " has-copy-open" : ""}${hasCoCheck ? " has-co-check" : ""}"${rootAttr}><span class="avatar">${cont ? "" : collieRowAvatarHTML(e)}</span><div class="msg assistant${e.tone === "quota-switch" ? " is-quota-switch" : ""}" data-id="${esc(e.id)}"${at ? ` title="${esc(fullTime(at))}"` : ""}>${pinBadge}${srcBadgeHtml}${quoteHtml}${renderCollieBody(bodyText, e.files, e.tone === "peer-note")}${artifactsHtml}${optsHtml}${inPlaceHtml}${renderFoot()}</div></div>`;
              },
            });
            renderedVisibleKeys.add(eKey);
            if (e.id) renderedVisibleKeys.add(e.id);
            sinceUser++; lastEvent = ""; lastEventId = ""; lastCollie = eKey; sinceCollie = 0; lastTalkRoot = eRoot; sepSinceTalk = false;
          } else {
            renderedVisibleKeys.add(eKey);
            if (e.id) renderedVisibleKeys.add(e.id);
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
              const spawnAgeMs = e.at ? (Date.now() - (+new Date(e.at) || 0)) : Infinity;
              const justSpawned = Number.isFinite(spawnAgeMs) && spawnAgeMs >= -5000 && spawnAgeMs < 15000;
              const liveStarting = !!(
                (!w && justSpawned && !past) ||
                (w && !w.ended && (wSt === "unknown" || wSt === "shell" || wSt === "" || (justSpawned && wSt !== "done" && wSt !== "gone")))
              );
              const dState = retryingW ? "retrying" : busyW ? "running" : stuck ? "blocked" : (erroredW || endedErr) ? "error" : liveStarting ? "running" : "done";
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
      if (!anchorWin && !onbActiveNow && !isEmptyChat && shouldShowMobileNudge()) {
        let userTurns = 0, collieReplies = 0;
        let lastRole = "";
        for (let i = 0; i < allEntries.length; i++) {
          const e = allEntries[i];
          if (!e || isHiddenSuperEntry(e)) continue;
          if (e.role === "user") { userTurns++; lastRole = "user"; }
          else if (e.role === "collie") { collieReplies++; lastRole = "collie"; }
        }
        const routerChatBusy = ((sup.router?.status === "working" || sup.router?.status === "starting") && !sup.router?.replied) || (!!sup.router?.queued_chat && !sup.paused);
        if (!sup.earlier && userTurns === 1 && collieReplies >= 1 && lastRole === "collie" && !routerChatBusy) {
          const mnHtml = renderMobileNudgeHtml("turn1");
          if (mnHtml) {
            items.push({ key: "__mobile_nudge__", sig: `mn1|${curLang()}`, render: () => mnHtml });
          }
        }
      }
      if (!anchorWin) {
        const morningItem = renderMorningNudgeItem();
        if (morningItem) items.push(morningItem);
        if (routerAuthErr) {
          const authSig = `ra|${curLang()}|${routerAuthErr.code}|${routerAuthErr.reason || ""}|${routerAuthErr.kind || ""}|${routerAuthErr.login_cmd || ""}`;
          items.push({ key: "__router_auth__", sig: authSig, render: () => renderRouterAuthNotice(r) });
        } else if (routerRegionErr) {
          const regionSig = `rr|${curLang()}|${routerRegionErr.code}|${routerRegionErr.kind || ""}`;
          items.push({ key: "__router_region__", sig: regionSig, render: () => renderRouterRegionNotice(r) });
        }
      } else if (newerShowRow) {
        items.push({ key: "__newer__", sig: "newer|" + curLang(), render: () => earlierRowHTML("loading") });
      }
      superBodyKey = nextBodyKey;
      _lastRenderedSuperEntries = allEntries.slice();
      let domMutated = false;
      let domLayoutChanged = false;
      const savedInlineFocus = captureInlineInputFocus(box);
      if (canPatchSuperDom(box)) {
        const collieEl = $("#v-collie");
        const collieVisible = view === "collie" && !document.hidden && !collieEl?.classList?.contains("is-parked");
        const allowEnterAnim = !force && !wantUnreadAnchor && !restore && !olderBusy && !suppressAutoBottom && !opts?.noEnterAnim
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
        renderPendingBar({ skipJump: true, entries: knownEntries, threadInfo: knownThreadInfo });
        syncActiveFileMarks(box, openFilePathNow);
        syncActiveThreadMarks(knownThreadInfo, { skipMenu: true });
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
        renderPendingBar({ skipJump: true, entries: knownEntries, threadInfo: knownThreadInfo });
        syncActiveFileMarks(box, openFilePathNow);
        syncActiveThreadMarks(knownThreadInfo, { skipMenu: true });
        if (activeThreadRoot) syncThreadDrawer();
        updateSuperJump();
        return;
      } else {
        renderPendingBar({ skipJump: true, entries: knownEntries, threadInfo: knownThreadInfo });
        syncActiveFileMarks(box, openFilePathNow);
        syncActiveThreadMarks(knownThreadInfo, { skipMenu: true });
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
      if (isMainOverlayBlocked() && !forceBottom && (sessionUnreadMarkerId || computeUnreadInfo(allEntries, readCursorId).count > 0)) {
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
      activeCollieRestore = null;
      setCollieBottomStick(true);
      beginInitialAnchor("bottom");
      markProgrammaticScroll();
      scroller.scrollTop = scroller.scrollHeight;
      noteCollieProgScrollPos(scroller, true);
      syncCollieContentAnchor(scroller, null);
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
    if (!forceBottom && !holdRestore && !activeJumping && !olderBusy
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
        syncCollieContentAnchor(scroller, holdRestore);
        updateSuperJump();
        return;
      }
      activeCollieRestore = { ...holdRestore, until: Math.max(holdRestore.until || 0, performance.now() + 340) };
      if (holdRestore.unreadSep && (collieInitialAnchor?.mode === "unread" || collieInitialAnchor?.mode === "unread-auto")) {
        applyInitialAnchor();
        return;
      }
      applyCollieAnchor(scroller, holdRestore);
      syncCollieContentAnchor(scroller, holdRestore);
      updateSuperJump();
      if (typeof requestAnimationFrame === "function") {
        collieRestoreRAF = requestAnimationFrame(() => {
          if (view !== "collie" || !activeCollieRestore) return;
          applyCollieAnchor(scroller, activeCollieRestore);
          syncCollieContentAnchor(scroller, activeCollieRestore);
          captureViewScroll("collie", null, navCur);
          updateSuperJump();
        });
      }
      return;
    }
    if ((atBottom && !suppressAutoBottom) || forceBottom) {
      if (isMainOverlayBlocked() && !forceBottom && (sessionUnreadMarkerId || computeUnreadInfo(allEntries, readCursorId).count > 0)) {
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
      cancelOlderRecheckRAF();
      olderCommitChainLatch = false;
      setCollieBottomStick(true);
      activeCollieRestore = null;
      updateSuperJump({ dist: 0 });
      markProgrammaticScroll();
      scroller.scrollTop = scroller.scrollHeight;
      noteCollieProgScrollPos(scroller, true);
      syncCollieContentAnchor(scroller, null);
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
          if (!anchorWin && older.length && isCollieNearBottom(scroller) && (older.length + (sup.entries?.length || 0) > OLDER_TRIM_THRESHOLD)) {
            scheduleOlderTrimAtBottom(scroller, 600);
          }
        });
      } else {
        maybeScheduleReadAtBottom();
        if (!anchorWin && older.length && isCollieNearBottom(scroller) && (older.length + (sup.entries?.length || 0) > OLDER_TRIM_THRESHOLD)) {
          scheduleOlderTrimAtBottom(scroller, 600);
        }
      }
      return;
    } else {
      setCollieBottomStick(false);
      collieForceBottomUntil = 0;
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(superScrollRAF);
      if (activeJump?.phase === "settling") {
        activeJump.scheduleRecheck?.();
      } else if (!activeJumping && liveAnchor) {
        const anchorSnap = (crewChanged || topBarChanged)
          ? { ...liveAnchor, pinScreen: true, scrollTop: prevScrollTop }
          : { ...liveAnchor, scrollTop: prevScrollTop };
        applyCollieAnchor(scroller, anchorSnap);
        if (crewChanged || topBarChanged) syncCollieResizeBaseline();
        else syncCollieContentAnchor(scroller, anchorSnap);
      } else if (!activeJumping) {
        syncCollieContentAnchor(scroller);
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
    let collieResizeW = sc?.clientWidth || 0;
    let collieResizeH = sc?.clientHeight || 0;
    let collieResizeTop = typeof sc?.getBoundingClientRect === "function" ? sc.getBoundingClientRect().top : 0;
    let collieContentH = box?.offsetHeight || 0;
    let collieResizeAnchor = null;
    let collieResizeGraceUntil = 0;
    let collieWidthResizeUntil = 0;
    let collieResizeAnchorTimer = 0;
    let collieResizeRestoreRAF = 0;
    let collieResizeSettleTimer = 0;
    const measureCollieContentH = () => (box ? (box.offsetHeight || 0) : 0);
    const captureCollieResizeMidAnchor = () => {
      collieResizeAnchorTimer = 0;
      if (view !== "collie" || !sc || sc.clientHeight <= 0 || sc.scrollTop < 0) return;
      if (!anchorWin && isCollieNearBottom(sc)) {
        collieResizeWasBottom = true;
        collieResizeAnchor = null;
        return;
      }
      collieResizeWasBottom = false;
      collieResizeAnchor = captureCollieAnchor(sc);
    };
    onCollieUserScrollSettled = () => {
      if (!sc || view !== "collie" || sc.clientHeight <= 0 || sc.scrollTop < 0) return;
      const now = performance.now();
      if (now < programmaticScrollUntil || now < collieResizeGraceUntil || now < collieWidthResizeUntil) return;
      if (collieResizeAnchorTimer) { clearTimeout(collieResizeAnchorTimer); collieResizeAnchorTimer = 0; }
      captureCollieResizeMidAnchor();
    };
    syncCollieContentAnchor = (scrollerEl = sc, snap = null) => {
      if (!sc || (scrollerEl && scrollerEl !== sc)) return;
      if (collieResizeW === 0 && collieResizeH === 0 && sc.clientWidth > 0 && sc.clientHeight > 0) {
        collieResizeW = sc.clientWidth;
        collieResizeH = sc.clientHeight;
        if (typeof sc.getBoundingClientRect === "function") collieResizeTop = sc.getBoundingClientRect().top;
      }
      const h = measureCollieContentH();
      if (h > 0) collieContentH = h;
      if (view !== "collie" || sc.clientHeight <= 0) return;
      if (snap === null && !anchorWin && isCollieNearBottom(sc) && collieStickBottom) {
        collieResizeWasBottom = true;
        collieResizeAnchor = null;
      } else if (snap && !snap.atBottom && snap.anchorId) {
        collieResizeWasBottom = false;
        collieResizeAnchor = { ...snap, scrollTop: sc.scrollTop };
      } else if (!collieStickBottom && !collieScrolling && !collieTouchActive) {
        collieResizeWasBottom = false;
        collieResizeAnchor = captureCollieAnchor(sc);
      }
    };
    compensateCollieAsyncAnchor = (targetEl = null, opts = null) => {
      if (!sc || !box || view !== "collie" || sc.clientHeight <= 0) return false;
      if (targetEl && targetEl !== box && targetEl !== sc
        && !(box.contains?.(targetEl) || targetEl.closest?.("#super-thread"))) {
        return false;
      }
      if (_inRenderSuper || _collieStreamAnchorDepth > 0) return false;
      if (isLayoutGliding() || isKbFlipActive() || vvTransitioning) return false;
      if (collieInitialAnchor || activeJump || collieLayoutLock || olderBusy || newerBusy || collieRevealScrollActive) return false;
      if (collieScrolling || collieTouchActive || sc._foldRevealDriving) return false;
      if (collieResizeW > 0 && collieResizeH > 0 && (sc.clientWidth !== collieResizeW || sc.clientHeight !== collieResizeH)) return false;
      const h = opts?.contentH || measureCollieContentH();
      if (h > 0) collieContentH = h;
      if (activeCollieRestore && !activeCollieRestore.atBottom && performance.now() < activeCollieRestore.until) {
        const prevST = sc.scrollTop;
        const ok = applyCollieAnchor(sc, activeCollieRestore);
        if (Math.abs(sc.scrollTop - prevST) > 0.5) updateSuperJump();
        return ok;
      }
      if (collieStickBottom || performance.now() < collieForceBottomUntil) {
        if (!isMainOverlayBlocked() && sc.scrollHeight - sc.scrollTop - sc.clientHeight > 1) {
          snapCollieStickBottom(sc);
          return true;
        }
        return false;
      }
      if (!collieResizeAnchor) {
        captureCollieResizeMidAnchor();
        return false;
      }
      const prevST = sc.scrollTop;
      const ok = applyCollieAnchor(sc, collieResizeAnchor);
      if (ok) collieResizeAnchor.scrollTop = sc.scrollTop;
      if (Math.abs(sc.scrollTop - prevST) > 0.5) updateSuperJump();
      return ok;
    };
    const handleCollieContentResize = (entries) => {
      if (!box || !sc || view !== "collie") return;
      const cr = Array.isArray(entries) && entries[0]?.contentRect ? entries[0].contentRect : null;
      const h = cr ? cr.height : measureCollieContentH();
      if (h <= 0) return;
      if (collieContentH <= 0) {
        collieContentH = h;
        if (!collieResizeAnchor && !collieStickBottom && sc.clientHeight > 0 && !isCollieNearBottom(sc)) {
          captureCollieResizeMidAnchor();
        }
        return;
      }
      if (Math.abs(h - collieContentH) <= 0.5) return;
      collieContentH = h;
      compensateCollieAsyncAnchor(box, { contentH: h });
    };
    box?.addEventListener("load", (e) => {
      if (e.target?.tagName !== "IMG") return;
      const p = e.target.parentElement?.dataset?.img;
      const inFixedGrid = !!e.target.closest?.(".file-gallery:not(.is-1), .md-gallery:not(.is-1)");
      if (p && e.target.naturalWidth > 0 && e.target.naturalHeight > 0 && !thumbDims.has(p)) {
        const w = e.target.naturalWidth, h = e.target.naturalHeight;
        thumbDims.set(p, { w, h });
        invalidateMdCacheForImage(p);
        const stampDims = () => {
          for (const el of document.querySelectorAll(".thumb[data-img] img")) {
            if (el.parentElement?.dataset?.img === p && !el.getAttribute("width")
              && !el.closest?.(".file-gallery:not(.is-1), .md-gallery:not(.is-1)")) {
              el.width = w;
              el.height = h;
            }
          }
        };
        if (!collieInitialAnchor && !inFixedGrid && !collieStickBottom && collieResizeAnchor) {
          stampDims();
        } else {
          withCollieStreamScrollAnchor(box, stampDims);
        }
      }
      if (collieInitialAnchor) applyInitialAnchor();
      else if (!inFixedGrid && sc && sc.clientHeight > 0) {
        if (collieStickBottom || performance.now() < collieForceBottomUntil) {
          snapCollieStickBottom(sc);
        } else {
          compensateCollieAsyncAnchor(e.target);
        }
      }
    }, true);
    box?.addEventListener("error", (e) => {
      if (e.target?.tagName === "IMG") {
        if (collieInitialAnchor) applyInitialAnchor();
        else if (sc && sc.clientHeight > 0) {
          if (collieStickBottom || performance.now() < collieForceBottomUntil) {
            snapCollieStickBottom(sc);
          } else {
            compensateCollieAsyncAnchor(e.target);
          }
        }
      }
    }, true);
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
      const chNow = measureCollieContentH();
      if (chNow > 0) collieContentH = chNow;
      if (view === "collie" && h > 0) {
        if (!anchorWin && isCollieNearBottom(sc) && collieStickBottom) {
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
    if (box && typeof ResizeObserver === "function") {
      new ResizeObserver(handleCollieContentResize).observe(box);
    }
    const unstickOnUp = () => {
      cancelOlderTrimTimer();
      if (superScrollRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(superScrollRAF); superScrollRAF = 0; }
      collieForceBottomUntil = 0;
      setCollieBottomStick(false);
      collieWidthResizeUntil = 0;
      collieResizeGraceUntil = Math.min(collieResizeGraceUntil, performance.now() + 48);
      if (collieResizeSettleTimer) { clearTimeout(collieResizeSettleTimer); collieResizeSettleTimer = 0; }
    };
    sc?.addEventListener("wheel", (e) => {
      collieTouchMomentum = false;
      if (e.deltaY < 0) unstickOnUp();
    }, { passive: true });
    let touchStartY = 0;
    sc?.addEventListener("touchstart", (e) => {
      collieTouchActive = true;
      collieTouchMomentum = true;
      touchStartY = e.touches?.[0]?.clientY || 0;
    }, { passive: true });
    sc?.addEventListener("touchmove", (e) => {
      const y = e.touches?.[0]?.clientY || 0;
      if (touchStartY && y > touchStartY + 6) unstickOnUp();
    }, { passive: true });
    sc?.addEventListener("touchend", () => {
      collieTouchActive = false;
      if (!collieScrolling && (!sc || sc.scrollTop >= 0)) collieTouchMomentum = false;
      const now = performance.now();
      if (now >= programmaticScrollUntil && now >= collieResizeGraceUntil && now >= collieWidthResizeUntil) {
        if (collieResizeAnchorTimer) { clearTimeout(collieResizeAnchorTimer); collieResizeAnchorTimer = 0; }
        if (!sc || sc.scrollTop >= 0) captureCollieResizeMidAnchor();
      }
      if (pendingOlderCommit && !collieScrolling) {
        flushPendingOlderBatch();
      }
      if (!collieScrolling && deferredScrollMask && view === "collie") {
        const pending = deferredScrollMask;
        deferredScrollMask = 0;
        scheduleLiveUpdates(pending);
      }
    }, { passive: true });
    sc?.addEventListener("touchcancel", () => {
      collieTouchActive = false;
      if (!sc || sc.scrollTop >= 0) collieTouchMomentum = false;
      if (pendingOlderCommit && !collieScrolling) flushPendingOlderBatch();
      if (!collieScrolling && deferredScrollMask && view === "collie") {
        const pending = deferredScrollMask;
        deferredScrollMask = 0;
        scheduleLiveUpdates(pending);
      }
    }, { passive: true });
    let superJumpScrollRAF = 0;
    let superJumpScrollSawUser = false;
    const prefetchEdgePx = (maxRange) => Math.min(
      Math.max(480, Math.round(sc.clientHeight * 1.1)),
      Math.max(40, Math.floor(maxRange * 0.45)),
    );
    const maybePrefetchOlder = (opts = null) => {
      if (view !== "collie" || activeJump || !sc || sc.scrollTop < 0 || performance.now() < programmaticScrollUntil) return;
      if (pendingOlderCommit) return;
      if (olderBusy) {
        if (!olderShowRow && !olderBgFetch && !collieTouchActive && !(collieTouchMomentum && collieScrolling) && sc.scrollTop <= 60) {
          showOlderRowIfAtTop(true);
        }
        return;
      }
      if (!canLoadOlder()) return;
      const maxRange = sc.scrollHeight - sc.clientHeight;
      const edgePx = prefetchEdgePx(maxRange);
      if (olderCommitChainLatch) {
        if (opts?.fromUserScroll && maxRange > 100 && sc.scrollTop >= edgePx && Math.abs(sc.scrollTop - olderCommitTop) > 16) {
          olderCommitChainLatch = false;
        }
        return;
      }
      if (maxRange > 100 && sc.scrollTop < edgePx) loadOlder();
    };
    const maybePrefetchNewer = () => {
      if (view !== "collie" || activeJump || !sc || !anchorWin || performance.now() < programmaticScrollUntil) return;
      const maxRange = sc.scrollHeight - sc.clientHeight;
      const dist = Math.max(0, maxRange - sc.scrollTop);
      if (newerBusy) {
        if (!newerShowRow && dist <= 60) showNewerRowIfAtBottom(true);
        return;
      }
      if (!canLoadNewer()) return;
      if (maxRange > 100 && dist < prefetchEdgePx(maxRange)) loadNewer();
    };
    sc?.addEventListener("scroll", () => {
      const isProg = consumeCollieProgrammaticScroll(sc);
      if (!isProg && noteCollieUserScroll(sc, { checkedProg: true })) {
        superJumpScrollSawUser = true;
      }
      const now = performance.now();
      if (isProg || now < programmaticScrollUntil) {
        collieLastST = sc.scrollTop;
      } else {
        const curST = sc.scrollTop;
        if (curST < collieLastST - 2) collieScrollDir = -1;
        else if (curST > collieLastST + 2) collieScrollDir = 1;
        collieLastST = curST;
      }
      if (!isProg && now >= programmaticScrollUntil && now >= collieResizeGraceUntil && now >= collieWidthResizeUntil
        && sc.clientWidth === collieResizeW && sc.clientHeight === collieResizeH) {
        const nearB = !anchorWin && isCollieNearBottom(sc);
        collieStickBottom = nearB;
        collieResizeWasBottom = nearB;
        if (nearB) {
          collieResizeAnchor = null;
          if (collieResizeAnchorTimer) { clearTimeout(collieResizeAnchorTimer); collieResizeAnchorTimer = 0; }
        } else {
          collieForceBottomUntil = 0;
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
          maybePrefetchOlder({ fromUserScroll: true });
          maybePrefetchNewer();
          if (!anchorWin && older.length) {
            if (!isCollieNearBottom(sc)) cancelOlderTrimTimer();
            else if ("onscrollend" in window) cancelOlderTrimTimer();
            else scheduleOlderTrimAtBottom(sc, 450);
          }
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
        if (!anchorWin && older.length && !activeJump && !collieLayoutLock && isCollieNearBottom(sc)) {
          scheduleOlderTrimAtBottom(sc, 320);
        }
        maybePrefetchOlder();
        maybePrefetchNewer();
      }, { passive: true });
    }
    const clearCollieAuto = (markHydrate, clearKb) => {
      cancelCollieRevealScroll();
      cancelOlderRecheckRAF();
      olderCommitChainLatch = false;
      if (clearKb && isKbFlipActive()) clearKbFlip({ flushVH: true });
      collieProgScrollExpect = null;
      if (markHydrate && hydratedFromCache && !liveSuperSynced) collieUserGestureSinceHydrate = true;
      cancelCollieLayoutLock();
      cancelInitialAnchor();
      activeCollieRestore = null;
    };
    sc?.addEventListener("wheel", (e) => {
      clearCollieAuto(true, true);
      if (activeJump || performance.now() < programmaticScrollUntil || superJumpHiding) {
        abortJumpOnUserScroll();
        if (e.deltaY < 0 && superJumpHiding) { superJumpHiding = false; updateSuperJump(); }
      }
    }, { passive: true });
    sc?.addEventListener("touchstart", () => {
      cancelOlderTrimTimer();
      clearCollieAuto(false, true);
      if (activeJump || performance.now() < programmaticScrollUntil || superJumpHiding) abortJumpOnUserScroll();
    }, { passive: true });
    sc?.addEventListener("touchmove", () => {
      clearCollieAuto(true, false);
      if (activeJump || superJumpHiding) abortJumpOnUserScroll();
    }, { passive: true });
    sc?.addEventListener("pointerdown", () => {
      cancelOlderTrimTimer();
      clearCollieAuto(false, false);
      if (activeJump || superJumpHiding) abortJumpOnUserScroll();
    }, { passive: true });
    const onScrollKey = (e) => {
      if (!collieRevealScrollActive && !collieInitialAnchor && !activeCollieRestore && !activeJump && !superJumpHiding && !(hydratedFromCache && !liveSuperSynced) && !olderRecheckRAF && !olderCommitChainLatch) return;
      if (!["ArrowUp", "ArrowDown", "PageUp", "PageDown", "Home", "End", " "].includes(e.key)) return;
      const tag = e.target?.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || e.target?.isContentEditable) return;
      clearCollieAuto(true, false);
      if (activeJump || superJumpHiding) abortJumpOnUserScroll();
    };
    sc?.addEventListener("keydown", onScrollKey);
    document.addEventListener("keydown", onScrollKey);
    if (typeof ResizeObserver !== "function") {
      addEventListener("resize", () => updateSuperJump(), { passive: true });
    }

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
      } else if (flushPendingUnreadAnchor()) {
      } else {
        if (!pendingResumeAnchor) maybeScheduleReadAtBottom();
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

      if (anchorWin) {
        setCollieBottomStick(true);
        collieForceBottomUntil = 0;
        superJumpHiding = true;
        updateSuperJump();
        try {
          exitAnchorWindowToTail();
          renderSuper({ noEnterAnim: true, scrollBottom: true });
          if (seq !== jumpSeq || view !== "collie") return;
          markProgrammaticScroll();
          sc.scrollTop = sc.scrollHeight;
          captureViewScroll("collie", null, navCur);
          syncCollieResizeBaseline();
          const afterId = latestPersistedEntryId();
          if (afterId) commitChatRead(afterId, { immediate: true });
        } finally {
          if (seq === jumpSeq) {
            superJumpHiding = false;
            updateSuperJump({ dist: 0 });
          }
        }
        return;
      }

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
          const isSep = landed.id === "unread-sep";
          const pulseEl = isSep ? landed : (landed.matches?.(".say, .mine") ? (landed.querySelector?.(":scope > .msg") || landed) : landed);
          const pulseCls = isSep ? "is-pulse" : "flash";
          if (pulseEl?.classList) {
            pulseEl.classList.remove(pulseCls);
            void pulseEl.offsetWidth;
            pulseEl.classList.add(pulseCls);
            setTimeout(() => { pulseEl.classList?.remove(pulseCls); }, 1250);
          }
        }
        return;
      }

      cancelOlderRecheckRAF();
      olderCommitChainLatch = false;
      setCollieBottomStick(true);
      collieForceBottomUntil = 0;
      superJumpHiding = true;
      updateSuperJump();
      try {
        const bottomTarget = Math.max(0, sc.scrollHeight - sc.clientHeight);
        await smartScrollCollie(sc, bottomTarget, {
          isCanceled: () => seq !== jumpSeq || view !== "collie",
          remeasureTarget: () => Math.max(0, sc.scrollHeight - sc.clientHeight),
        });
        if (seq !== jumpSeq || view !== "collie") return;
        markProgrammaticScroll();
        sc.scrollTop = sc.scrollHeight;
        captureViewScroll("collie", null, navCur);
        const afterId = latestPersistedEntryId();
        if (afterId) commitChatRead(afterId, { immediate: true });
        maybeTrimOlderAtBottom(sc);
      } finally {
        if (seq === jumpSeq) {
          superJumpHiding = false;
          updateSuperJump();
        }
      }
    });
  }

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
    const ackBtn = ev.target?.closest?.("button.silent-ack");
    if (ackBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      const on = ackBtn.classList.toggle("is-revealed");
      ackBtn.setAttribute?.("aria-expanded", on ? "true" : "false");
      for (const other of document.querySelectorAll?.("button.silent-ack.is-revealed") || []) {
        if (other !== ackBtn) {
          other.classList.remove("is-revealed");
          other.setAttribute?.("aria-expanded", "false");
        }
      }
      return;
    }
    for (const openAck of document.querySelectorAll?.("button.silent-ack.is-revealed") || []) {
      openAck.classList.remove("is-revealed");
      openAck.setAttribute?.("aria-expanded", "false");
    }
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
    const normRe = re?.entry ? { entry: String(re.entry), who: re.who || "Collie", text: re.text || "" } : null;
    const isInPlace = !isPick && !!opts.inPlace && !!normRe?.entry;
    const scrollBottom = (isPick || isInPlace) ? !!opts.scrollBottom : opts.scrollBottom !== false;
    const shouldCommitRead = scrollBottom || !!opts.commitRead;
    const keepRestore = !scrollBottom && opts.restore && !opts.restore.atBottom ? opts.restore : null;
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
        re: normRe,
      };
      pendingSays.push(mine);
    }
    const localSendTok = beginSuperLocalSend({ isPick });
    if (scrollBottom) {
      if (anchorWin) exitAnchorWindowToTail();
      if (isKbFlipActive()) clearKbFlip({ flushVH: true });
      pendingUnreadAnchorOnVisible = false;
      pendingResumeAnchor = false;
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
    syncAnimPowerState();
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
      if (!isPick && hasActiveSuperUpload()) pulseSuperTyping({ uploading: true });
    } catch (err) {
      cancelSuperLocalSend(localSendTok);
      if (mine) {
        const idx = pendingSays.indexOf(mine);
        if (idx >= 0) pendingSays.splice(idx, 1);
      }
      if (restoreRe && normRe && !replyTo) setReply(findChatEntryById(normRe.entry), { focus: false, mode: re?.mode });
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
    const e = findChatEntryById(id);
    const sc = viewScroller("collie");
    const nearBot = !anchorWin && isCollieNearBottom(sc);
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
    if (replyTo && (replyTo.entry === id || isSuperComposerEmpty())) setReply(null);
    const canPlayOptSettle = !prefersReducedMotion() && !document.hidden
      && typeof grp.getAnimations === "function" && !!grp.classList && !!b.classList;
    if (canPlayOptSettle) {
      b.classList.add("is-chosen");
      grp.classList.add("is-settling");
      await new Promise((r) => setTimeout(r, 110));
    }
    const e = findChatEntryById(id);
    const sc = viewScroller("collie");
    const nearBot = !anchorWin && isCollieNearBottom(sc);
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
      if (re && !replyTo) setReply(findChatEntryById(re.entry), { focus: false, mode: re.mode });
    },
  });

