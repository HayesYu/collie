// Collie demo mode: the real web app, driven by made-up data in the browser.
// It replaces fetch("/api/…") and EventSource before app.js loads, so every
// screen works without a hub. Nothing leaves the page.
(() => {
  "use strict";
  window.__collieDemo = true;
  window.__collieDemoHtmlUrl = (p) => (/bench-pagination\.html$/i.test(p || "") ? "bench-pagination.html" : "");
  const now = Date.now();
  const ago = (min) => new Date(now - min * 60000).toISOString();
  const later = (min) => new Date(Date.now() + min * 60000).toISOString();

  // ───────────────────────────── the scene
  const machines = [
    { id: "", name: "devbox", os: "linux/amd64", home: "/home/alex", local: true, online: true, version: "v0.3.11", agents: ["claude", "codex", "agy", "doubao", "cursor", "pi", "omp"] },
    { id: "macbook", name: "macbook", os: "darwin/arm64", home: "/Users/alex", online: true, version: "v0.3.11", agents: ["claude", "codex"] },
  ];
  const agent = (o) => ({ workspace_label: o.name, title: "", is_agent: true, machine: o.pane_id.includes("@") ? o.pane_id.split("@")[1] : "", ...o });
  const agents = [
    agent({ pane_id: "w1:p1", workspace_id: "w1", name: "collie", kind: "claude", status: "idle", cwd: "/home/alex/.collie/router" }),
    agent({ pane_id: "w2:p1@macbook", workspace_id: "w2@macbook", name: "claude-1", kind: "claude", status: "working", cwd: "/Users/alex/code/shop-web", topic: "首页加暗色模式", created_at: ago(38), run: ["opus", "high"] }),
    agent({ pane_id: "w3:p1", workspace_id: "w3", name: "codex-1", kind: "codex", status: "idle", cwd: "/home/alex/code/shop-api", topic: "修复 /orders 分页的边界问题", created_at: ago(26), run: ["gpt-6.1-sol", "high"] }),
    agent({ pane_id: "w4:p1", workspace_id: "w4", name: "agy-1", kind: "agy", status: "waiting", cwd: "/home/alex/code/shop-api", topic: "整理数据库迁移脚本", created_at: ago(20), run: ["", ""] }),
    agent({ pane_id: "w5:p1", workspace_id: "w5", name: "fix-flaky-test", label: "查分页单测", kind: "codex", status: "working", cwd: "/home/alex/code/shop-api", created_at: ago(14), run: ["gpt-6.1-sol", "medium"] }),
    agent({ pane_id: "w6:p1@macbook", workspace_id: "w6@macbook", name: "release-notes", label: "写v1.4日志", kind: "claude", status: "done", cwd: "/Users/alex/code/shop-web", created_at: ago(14), run: ["sonnet", "low"] }),
    // Plan A (#t16992) enriched herd seed: one blocked/needs-confirmation row
    // (pinned amber) and one fresh just-finished unread row (bold + halo dot).
    agent({ pane_id: "w8:p1", workspace_id: "w8", name: "review-auth", label: "评审确认", kind: "codex", status: "blocked", cwd: "/home/alex/code/shop-api", topic: "确认分页游标排序的评审意见", created_at: ago(9), run: ["gpt-6.1-sol", "high"] }),
    agent({ pane_id: "w9:p1@macbook", workspace_id: "w9@macbook", name: "ux-polish", label: "胶囊样式收尾", kind: "claude", status: "done", cwd: "/Users/alex/code/shop-web", topic: "移动端引导胶囊对齐", created_at: ago(3), run: ["sonnet", "medium"] }),
  ];
  const shells = [
    { pane_id: "w7:p1", workspace_id: "w7", workspace_label: "logs", name: "logs", kind: "", status: "shell", cwd: "/home/alex/code/shop-api", title: "", is_agent: false, machine: "" },
  ];
  let lastReadEntryId = "";
  const state = () => ({ ok: true, agents, shells, machines, ...(lastReadEntryId ? { last_read_entry_id: lastReadEntryId } : {}) });

  const workers = [
    { name: "fix-flaky-test", label: "查分页单测", kind: "codex", cwd: "/home/alex/code/shop-api", task: "找出 TestOrdersPagination 偶发失败的原因并修好", thread: "chat:main", pane_id: "w5:p1", workspace_id: "w5", machine: "", created_by: "collie", created_at: ago(14), status: "working", run: ["gpt-6.1-sol", "medium"] },
    { name: "release-notes", label: "写v1.4日志", kind: "claude", cwd: "/Users/alex/code/shop-web", task: "根据 v1.3..main 的提交写 v1.4 发布说明", thread: "chat:main", pane_id: "w6:p1@macbook", workspace_id: "w6@macbook", machine: "macbook", created_by: "collie", created_at: ago(14), status: "done", last_report: "CHANGELOG 已更新：6 条改动，2 条需要注意的升级事项。", report_at: ago(6), run: ["sonnet", "low"] },
    { name: "review-auth", label: "评审确认", kind: "codex", cwd: "/home/alex/code/shop-api", task: "处理 shop-api #58 评审：确认游标排序改动并回复评审意见", thread: "chat:main", pane_id: "w8:p1", workspace_id: "w8", machine: "", created_by: "collie", created_at: ago(9), status: "blocked", run: ["gpt-6.1-sol", "high"] },
    { name: "ux-polish", label: "胶囊样式收尾", kind: "claude", cwd: "/Users/alex/code/shop-web", task: "把 onboarding 引导三短语改成极淡描边居中胶囊并跑齐明暗与多视口截图", thread: "chat:main", pane_id: "w9:p1@macbook", workspace_id: "w9@macbook", machine: "macbook", created_by: "collie", created_at: ago(3), status: "done", last_report: "胶囊三短语已改为极淡描边居中样式，明暗与 390/1440 截图全绿。", report_at: ago(1), run: ["sonnet", "medium"] },
  ];
  let seq = 100;
  const dismissed = new Set();
  const entry = (role, text, o = {}) => ({ id: "e" + (++seq), role, thread: "chat:main", text, at: o.at || new Date().toISOString(), ...o });
  const earlierEntries = [
    { id: "e62", role: "user", thread: "chat:main", text: "帮我查一下 shop-api 里优惠券接口 SCHEMA_AND_ID 校验报错的栈，看看是不是上周迁移改出来的。", at: ago(60 * 52) },
    { id: "e63", role: "collie", thread: "chat:main", text: "查到了：`coupon_validator.go` 在空购物车时跳过了 `SCHEMA_AND_ID` 默认值填充，导致老客户端传空串时返回 400。已经在 `~/code/shop-api/internal/coupons/validator.go` 补上兜底并加了单测。", at: ago(60 * 51.8) },
    { id: "e64", role: "event", thread: "chat:main", tone: "done", ref: "coupon-fix", text: "coupon-fix 回报：已修复 SCHEMA_AND_ID 空值校验并补单测。", at: ago(60 * 51.5) },
    { id: "e68", role: "user", thread: "chat:main", text: "结算页的缓存过期配置是不是要改名？顺便把压测基线跑一下。", at: ago(60 * 38) },
    { id: "e69", role: "collie", thread: "chat:main", text: "对，`cart.ttl` 统一改成 `cart.expire_after`（兼容旧字段一个版本）。1020 并发压测跑完了，P99 从 142ms 降到 89ms，报告在 [压测看板](https://metrics.example.com/shop-api/run-1020) 可以直接看。", at: ago(60 * 37.5) },
    { id: "e74", role: "user", thread: "chat:main", text: "商品图片首屏加载有点慢，让 macbook 上的 Claude 改成懒加载试试。", at: ago(60 * 26) },
    { id: "e75", role: "collie", thread: "chat:main", text: "已经改好合入了：首屏大图保留高优先级，折叠区下方的商品卡片全部加上 `loading=\"lazy\"`，首屏体积少了约 30%。", at: ago(60 * 25.4) },
    { id: "e80", role: "user", thread: "chat:main", text: "明天早上提醒我看一下 v1.4 的发布清单。", at: ago(60 * 18) },
    { id: "e81", role: "collie", thread: "chat:main", text: "好，明早 09:00 提醒你。", at: ago(60 * 18) },
  ];
  const entries = [
    entry("user", "订单接口的分页测试偶尔会挂，帮我查一下。顺便把 v1.4 的发布说明写了。\n\n附件：\n/home/alex/.collie/uploads/20261119/a1b2c3-ci-failure.png\n/home/alex/.collie/uploads/20261119/d4e5f6-query-plan.png", { at: ago(15) }),
    entry("collie", "好，分两路并行：\n\n- **fix-flaky-test**（Codex · devbox）查 `TestOrdersPagination` 为什么偶发失败\n- **release-notes**（Claude · macbook）按 v1.3 以来的提交写发布说明\n\n有结果我再告诉你。", { at: ago(14.5), claps: 2 }),
    entry("event", "派出 fix-flaky-test（codex · devbox）", { tone: "spawn", ref: "fix-flaky-test", at: ago(14) }),
    entry("event", "派出 release-notes（claude · macbook）", { tone: "spawn", ref: "release-notes", at: ago(14) }),
    entry("user", "另外首页首屏好像有点慢，有空看看。", { at: ago(7.2) }),
    entry("collie", "顺便问一下，`shop-api/migrations` 整理完了（41 → 33 个文件），那 3 个从没在生产跑过的旧回滚脚本怎么处理？", { at: ago(6.5), options: ["移到 archive 留档", "直接删掉"], reversible: true }),
    entry("event", "release-notes 回报：CHANGELOG 已更新：6 条改动，2 条需要注意的升级事项。", { tone: "done", ref: "release-notes", at: ago(6) }),
    entry("event", "fix-flaky-test 回报：已定位 TestOrdersPagination 偶发失败根因并补齐第二排序键与压测。", { tone: "done", ref: "fix-flaky-test", at: ago(5.8) }),
    entry("collie", "发布说明写好了：6 条改动，其中 **配置项改名** 和 **Node 22 起步** 需要在升级说明里提醒。要我直接开 PR 吗？升级指南放在团队文档（https://docs.example.com/shop-web/upgrade-guide-v1-4#node-22，第 2 节）。详见 ~/code/shop-web/CHANGELOG.md\n\n顺带附上首页明暗主题验收宽截图与架构图：~/code/shop-web/docs/preview-dark.png 、~/code/shop-web/docs/preview-light.png 、~/code/shop-web/docs/architecture.svg\n\n分页测试那边还在跑，初步看是按 `created_at` 排序时同一秒内的订单顺序不稳定。首屏慢的事等它跑完我再派人看。", { at: ago(5.5), re: { worker: "release-notes", who: "release-notes", text: "CHANGELOG 已更新：6 条改动，2 条需要注意的升级事项。" }, options: ["直接开 PR", "我先看一眼改动", "先不用"] }),
    entry("collie", "**fix-flaky-test** 找到根因了：同一秒创建的订单只按 `created_at` 排序，顺序不稳定。已在 `~/code/shop-api/internal/orders/list.go:362-385` 补上 `id DESC` 作为第二排序键：\n\n```go\nconst listSQL = `\n\tSELECT id, user_id, status, total_cents, created_at\n\tFROM orders\n\tWHERE user_id = $1\n\tORDER BY created_at DESC, id DESC\n\tLIMIT $2 OFFSET $3`\n```\n\n200 轮压测对比图表：`~/code/shop-api/bench-pagination.html`，原始分位明细表：`~/code/shop-api/docs/orders-benchmark.csv`，全接口压测与索引复盘长报告已整理到 `~/code/shop-api/docs/perf-audit-v1.4.md`（含 8 列宽表，支持顶栏下载、复制原文或新标签宽屏阅读），压测看板见 `https://metrics.example.com/shop-api/run-1020`，暗色首屏基准图见 `~/code/shop-web/docs/preview-dark.png`。\n\n另外冷备归档路径 `hdfs://cluster-east/warehouse/shop_orders/dt=2026-11-20`、`/api/orders` 路由签名与本地复现命令 `go test -count=1 ./...` 均保持不变；顺带扫到已取消（`cancelled`）的订单目前仍计入列表页眉的 `total_count`，不确定前端是不是故意这样展示的，你空了看一眼。", { at: ago(2.5), files: ["~/code/shop-api/bench-pagination.html", "~/code/shop-api/docs/orders-benchmark.csv"], claps: 5 }),
    entry("user", "先把 `orders` 复合索引的上线窗口排到今晚 23:00，用 `CONCURRENTLY` 建索引避免锁表。", { at: ago(2.0) }),
    entry("collie", "明白，已经按 `CREATE INDEX CONCURRENTLY` 整理进今晚 23:00 的变更单，建完自动跑一遍 200 轮翻页回归。", { at: ago(1.8) }),
    entry("user", "另外把旧的单列索引先留 3 天观察慢查询，确认 P99 稳在 30ms 内再下线。", { at: ago(1.4) }),
    entry("collie", "收到，首页首屏慢的事先记下了；等分页变更落完，我会先量手机端 LCP 和资源瀑布图，再拆具体优化项。", { at: ago(1.1) }),
    entry("user", "好，优先排查手机端首屏，桌面端目前体感还可以。", { at: ago(0.8) }),
    entry("collie", "另外巡检扫到 1 项需你线下处理的待办：测试环境证书明天到期，空了在控制台点一下续签即可（办完直接点「已处理」，不用回复我）。", { at: ago(0.4), check: true }),
  ];
  entries[8].re.entry = entries[6].id;
  entries[9].re = { entry: entries[1].id, who: "Collie", text: "好，分两路并行：fix-flaky-test 查 TestOrdersPagination 为什么偶发失败" };
  entries[10].re = { entry: entries[9].id, who: "Collie", text: "fix-flaky-test 找到根因了：同一秒创建的订单只按 created_at 排序，顺序不稳定。" };
  entries[11].re = { entry: entries[10].id, who: "你", text: "先把 orders 复合索引的上线窗口排到今晚 23:00，用 CONCURRENTLY 建索引避免锁表。" };
  entries[12].re = { entry: entries[9].id, who: "Collie", text: "fix-flaky-test 找到根因了：同一秒创建的订单只按 created_at 排序，顺序不稳定。" };
  entries[13].re = { entry: entries[4].id, who: "你", text: "另外首页首屏好像有点慢，有空看看。" };
  entries[14].re = { entry: entries[13].id, who: "Collie", text: "收到，首页首屏慢的事先记下了；等分页变更落完，我会先量手机端 LCP 和资源瀑布图，再拆具体优化项。" };
  // Plan A (#t16992) herd beat: the newest unresolved item is the blocked
  // review-auth confirmation (pinned amber row); ux-polish just finished and
  // lands as the fresh 刚完工未读 row. Pushed after the index rewrites above so
  // the curated re-link indices stay stable.
  const demoPeerOutEv = entry("event", "已发知会给 Sam 的 Collie：订单分页复合索引已排在今晚 23:00 上线窗口", { tone: "done", ref: "peer:sam:orders-index-window", at: ago(0.22) });
  const demoPeerAckEv = entry("event", "Sam 的 Collie 回执：收到，今晚发布前我会同步切到新索引监控看板", { tone: "info", ref: "peer:sam:orders-index-window", at: ago(0.18) });
  entries.push(
    entry("event", "派出 review-auth（codex · devbox）", { tone: "spawn", ref: "review-auth", at: ago(0.6) }),
    entry("collie", "shop-api #58 的游标排序评审需要你拍板：评审建议把分页游标从 created_at 换成 (created_at, id) 复合键并补边界页单测，我倾向直接按建议改。要怎么处理？", { at: ago(0.5), options: ["按建议改", "保持现状"], reversible: true }),
    entry("event", "派出 ux-polish（claude · macbook）", { tone: "spawn", ref: "ux-polish", at: ago(0.3) }),
    demoPeerOutEv,
    demoPeerAckEv,
    entry("event", "ux-polish 回报：胶囊三短语已改为极淡描边居中样式，明暗与 390/1440 截图全绿。", { tone: "done", ref: "ux-polish", at: ago(0.15) }),
  );
  const pinnedIds = [entries[1].id, entries[4].id, entries[9].id, entries[10].id, entries[11].id, entries[14].id];
  const pinnedTopics = [];
  const pendingSummary = (t) => String(t || "").replace(/```[\s\S]*?```/g, " ").replace(/\[image:[^\]]+\]/g, " ")
    .replace(/\[([^\]\n]+)\]\([^)\n]+\)/g, "$1").split("\n")
    .map((l) => l.replace(/^\s*(?:[#>*•\-]+|\d+[.)])\s+/, "").replace(/\*\*|__|`/g, "").trim())
    .filter(Boolean).join(" ").slice(0, 120);
  function computePending() {
    const all = [...earlierEntries, ...entries];
    const out = [];
    const seen = new Set();
    for (let i = 0; i < all.length; i++) {
      const e = all[i];
      if (e.role !== "collie" || (!e.options?.length && !e.check) || dismissed.has(e.id) || e.pick) continue;
      let resolved = false;
      const chain = new Set([e.id]);
      for (let j = i + 1; j < all.length; j++) {
        const next = all[j];
        const reId = next.re?.entry || "";
        if (next.role === "user") {
          if (reId && chain.has(reId)) { resolved = true; break; }
        } else if (next.role === "collie" && reId && chain.has(reId)) {
          chain.add(next.id);
        }
      }
      if (!resolved) {
        seen.add(e.id);
        out.push({ id: e.id, at: e.at, summary: pendingSummary(e.text), kind: e.options?.length ? "opt" : "check", ...(e.options?.length ? { options: e.options } : {}), ...(e.check ? { check: true } : {}), ...(e.reversible && e.options?.length ? { reversible: true } : {}) });
      }
    }
    const rank = (p) => (p.kind === "opt" ? 0 : 1);
    out.sort((a, b) => rank(a) - rank(b) || (+new Date(b.at) - +new Date(a.at)));
    return out;
  }
  function computePinned() {
    const all = [...earlierEntries, ...entries];
    const out = [];
    for (let i = pinnedIds.length - 1; i >= 0; i--) {
      const id = pinnedIds[i];
      const e = all.find((x) => x.id === id && (x.role === "collie" || x.role === "user"));
      if (!e) continue;
      out.push({ id: e.id, at: e.at, summary: pendingSummary(e.text), role: e.role, ...(e.topic ? { topic: e.topic } : {}) });
    }
    return out;
  }
  let routerRun = { kind: "claude", model: "sonnet", effort: "", args: "", ask_permissions: false };
  let routerHandover = false;
  const routerSig = (s) => ({
    kind: s.router_kind === "antigravity" ? "agy" : s.router_kind === "oh-my-pi" ? "omp" : (s.router_kind || "claude"),
    model: s.router_model || "",
    effort: s.router_effort || "",
    args: (s.router_args || []).join(" "),
    ask_permissions: !!s.ask_permissions,
  });
  const routerPending = () => {
    const cur = routerSig(settings.settings);
    return cur.kind !== routerRun.kind || cur.model !== routerRun.model || cur.effort !== routerRun.effort || cur.args !== routerRun.args || cur.ask_permissions !== routerRun.ask_permissions;
  };
  const sup = () => ({
    router: { alive: true, status: routerStatus, pane_id: "w1:p1", kind: routerRun.kind, context: 23, rotate_at: 70, model: routerRun.model, effort: routerRun.effort, pending: routerPending(), handover: routerHandover },
    entries, pending: computePending(), pinned: computePinned(), pinned_topics: [...pinnedTopics], ...(lastReadEntryId ? { last_read_entry_id: lastReadEntryId } : {}), workers, queued: 0, queued_router: 0, paused: !!settings.settings.paused, earlier: true,
    delegate_decision: { enabled: settings.settings.delegate_decision_enabled !== false, ...(settings.settings.delegate_decision_label ? { label: settings.settings.delegate_decision_label } : {}) },
    follow: { next: new Date(new Date().setHours(33, 0, 0, 0)).toISOString(), next_text: "复查首页暗色模式的回归测试" }, // a check-again tomorrow 09:00
    timers_count: timers.filter((t) => t.enabled).length,
    integrations_summary: {
      connected: [demoFeishu, demoGitHub, demoGitCLI].filter((x) => x.enabled && x.health.state === "connected").length,
      error: [demoFeishu, demoGitHub, demoGitCLI].filter((x) => x.enabled && x.health.state === "error").length,
      total: 3,
    },
    peers_summary: {
      total: demoPeers.length,
      active: demoPeers.filter((x) => x.status === "active").length,
      online: demoPeers.filter((x) => x.status === "active").length,
      paused: demoPeers.filter((x) => x.status === "paused").length,
      pending_incoming: demoPeers.filter((x) => x.status === "pending_incoming").length,
      pending_outgoing: demoPeers.filter((x) => x.status === "pending_outgoing").length,
      enabled: demoPeersEnabled,
    },
    plugins_summary: {
      total: demoPlugins.length,
      running: demoPlugins.filter((x) => x.state === "connected").length,
      stopped: demoPlugins.filter((x) => x.state !== "connected" && x.state !== "error").length,
      error: demoPlugins.filter((x) => x.state === "error").length,
      update_available: demoPlugins.filter((x) => !x.readonly && x.update_available).length,
    },
  });
  let demoPeersEnabled = true;
  let demoPeerHubName = "Alex 的 Collie";
  let demoPeerHubBio = "帮你放牧一群 Agent 的边牧｜盯进度、收结论，只把关键决策端给你";
  let demoPeerCardCode = "DEMO2026CARD";
  const demoPeerHubID = "hub_4c8e91a2d301";
  // Local Collie identity (custom nickname + avatar). The static demo seeds a
  // nickname and a shipped raster fixture so every customized surface is
  // visible at a glance; POST /api/identity below mutates it with the same
  // view shape and error codes as the real hub.
  const demoIdentity = {
    name: "阿牧",
    assistant_name: "阿牧",
    assistant_avatar: "avatars/cobalt.png",
    default_name: "Collie",
    max_name_runes: 32,
    max_avatar_bytes: 65536,
  };
  const demoIdentityView = () => ({
    name: demoIdentity.name,
    assistant_name: demoIdentity.assistant_name,
    assistant_avatar: demoIdentity.assistant_avatar,
    default_name: demoIdentity.default_name,
    max_name_runes: demoIdentity.max_name_runes,
    max_avatar_bytes: demoIdentity.max_avatar_bytes,
  });
  const demoAvatarDataRe = /^data:image\/(?:png|jpeg|webp);base64,[A-Za-z0-9+/]+={0,2}$/;
  const demoAvatarFixtureRe = /^avatars\/[A-Za-z0-9._-]+\.(?:png|jpe?g|webp)$/i;
  const demoPeers = [
    {
      id: "sam",
      hub_id: "hub_9f2a4c8e1d7b",
      name: "Sam 的 Collie",
      avatar: "avatars/pine.png",
      note: "擅长把复杂系统讲清楚，偏好结论先行",
      addrs: ["http://192.168.1.42:7788"],
      primary_addr: "http://192.168.1.42:7788",
      mode: "advise",
      status: "active",
      protocol_ver: 2,
      today_count: 2,
      last_ok_at: ago(4),
      last_active_at: ago(6),
      created_at: ago(60 * 24 * 3),
      updated_at: ago(6),
    },
    {
      id: "lin",
      hub_id: "hub_3b7e1d5c8a20",
      name: "Lin 的 Collie",
      avatar: "avatars/plum.png",
      note: "",
      addrs: ["http://192.168.1.58:7788"],
      primary_addr: "http://192.168.1.58:7788",
      mode: "notify",
      status: "active",
      protocol_ver: 2,
      today_count: 1,
      last_ok_at: ago(18),
      last_active_at: ago(28),
      created_at: ago(60 * 24 * 2),
      updated_at: ago(28),
    },
    {
      id: "zhou",
      hub_id: "hub_6e1c9a47b0d3",
      name: "周远的 Collie",
      avatar: "avatars/terracotta.png",
      note: "线上问题找我，Go / 分布式 / 可观测",
      addrs: ["http://192.168.1.77:7788"],
      primary_addr: "http://192.168.1.77:7788",
      mode: "advise",
      status: "pending_incoming",
      protocol_ver: 2,
      today_count: 0,
      last_ok_at: null,
      last_active_at: ago(12),
      created_at: ago(12),
      updated_at: ago(12),
    },
  ];
  const demoPeerBlocklist = [];
  // Newest-first correspondence records per demo pal (mirrors GET /api/super/peers/{id}/messages).
  const demoPeerMessages = {
    sam: [
      {
        msg_id: "pm_sam_05",
        peer_id: "sam",
        topic_id: "orders-index-window",
        thread: "peer:sam:orders-index-window",
        direction: "in",
        kind: "ack",
        subject: "收到，今晚发布前我会同步切到新索引监控看板",
        title: "收到，今晚发布前我会同步切到新索引监控看板",
        body: "收到，今晚发布前我会同步切到新索引监控看板",
        in_reply_to: "pm_sam_04",
        entry_id: demoPeerAckEv.id,
        status: "received",
        hop: 1,
        created_at: demoPeerAckEv.at,
      },
      {
        msg_id: "pm_sam_04",
        peer_id: "sam",
        topic_id: "orders-index-window",
        thread: "peer:sam:orders-index-window",
        direction: "out",
        kind: "fyi",
        subject: "订单分页复合索引已排在今晚 23:00 上线窗口",
        title: "订单分页复合索引已排在今晚 23:00 上线窗口",
        body: "shop-api 的 orders 复合索引 (created_at, id) 已排在今晚 23:00 用 CONCURRENTLY 建索引，旧单列索引保留 3 天观察慢查询，上线期间接口签名无变化。",
        entry_id: demoPeerOutEv.id,
        status: "delivered",
        hop: 0,
        created_at: demoPeerOutEv.at,
      },
      {
        msg_id: "pm_sam_03",
        peer_id: "sam",
        topic_id: "orders-pagination-check",
        thread: "peer:sam:orders-pagination-check",
        direction: "in",
        kind: "reply",
        subject: "查了下游结算服务，确实依赖稳定翻页顺序",
        title: "查了下游结算服务，确实依赖稳定翻页顺序",
        body: "刚核对完下游结算批处理：确实只认 cursor 不做二次去重，加上 id DESC 第二排序键后可以完全消掉跨页重复拉取。压测通过后知会我一声就行。",
        in_reply_to: "pm_sam_02",
        status: "received",
        hop: 1,
        created_at: ago(58),
      },
      {
        msg_id: "pm_sam_02",
        peer_id: "sam",
        topic_id: "orders-pagination-check",
        thread: "peer:sam:orders-pagination-check",
        direction: "out",
        kind: "ask",
        subject: "确认下游是否依赖 /api/orders 同一秒排序稳定",
        title: "确认下游是否依赖 /api/orders 同一秒排序稳定",
        body: "我们准备给 /api/orders 补上 id DESC 作为第二排序键，麻烦帮忙看下结算服务那边有没有硬编码单列 cursor 假设？",
        status: "delivered",
        hop: 0,
        created_at: ago(72),
      },
      {
        msg_id: "pm_sam_01",
        peer_id: "sam",
        topic_id: "v1-4-upgrade-doc",
        thread: "peer:sam:v1-4-upgrade-doc",
        direction: "in",
        kind: "fyi",
        subject: "v1.4 升级说明里已补充 Node 22 要求",
        title: "v1.4 升级说明里已补充 Node 22 要求",
        body: "我这边已把 Node 22 最低版本和环境变量变更同步进团队升级文档第 2 节，发版前不需要再额外补一份说明。",
        status: "received",
        hop: 0,
        created_at: ago(60 * 26),
      },
    ],
    lin: [
      {
        msg_id: "pm_lin_01",
        peer_id: "lin",
        topic_id: "homepage-lcp",
        thread: "peer:lin:homepage-lcp",
        direction: "in",
        kind: "fyi",
        subject: "移动端首页首屏图片已切懒加载",
        title: "移动端首页首屏图片已切懒加载",
        body: "首屏下方卡片已经全部加上懒加载，今天下午的灰度里 LCP 下降了约 280ms，等今晚发完再汇总一份对比。",
        status: "received",
        hop: 0,
        created_at: ago(32),
      },
    ],
  };
  const demoFeishu = {
    kind: "feishu",
    name: "飞书机器人",
    subtitle: "长连接双向对话 · 零公网门槛",
    description: "在飞书私信或群里 @Collie 直接派活，回复与选项按钮自动同步，点一下就能拍板。",
    enabled: true,
    configured: true,
    secret_set: true,
    config: {
      region: "cn",
      app_id: "cli_demo84f00009f21",
      allow_open_ids: ["ou_demo9a2f7c10"],
      allow_open_id: "ou_demo9a2f7c10",
      feedback_chat_ids: ["oc_demo7c3e91a2"],
      feedback_chat_id: "oc_demo7c3e91a2",
      group_mention_only: true,
      instant_chat_sync: true,
    },
    health: {
      state: "connected",
      detail: "长连接在线",
      last_ok_at: ago(3),
      last_active_at: ago(3),
      today_count: 6,
    },
    extra: {
      pairing: { active: false },
      bot_name: "Alex的边牧 · Collie",
      onboard_presets: {
        owner_name: "Alex",
        default_name: "Alex的边牧 · Collie",
        name_template: "{user}的边牧 · Collie",
        fallback_name: "我的边牧 · Collie",
        default_desc: "帮你放牧一群 Agent 的边牧｜盯进度、收结论、只把关键决策端给你 · https://lihuanyu0w0.github.io/collie/",
        homepage_url: "https://lihuanyu0w0.github.io/collie/",
        default_avatar: "cobalt",
        limits: {
          cn: { name_min: 2, name_max: 32, desc_max: 120 },
          intl: { name_min: 2, name_max: 64, desc_max: 240 },
        },
        avatars: [
          { id: "cobalt", label: "钴蓝领巾", color: "#1d4ed8", preview: "avatars/cobalt.png", url: "https://lihuanyu0w0.github.io/collie/avatars/cobalt.png" },
          { id: "terracotta", label: "赤陶领巾", color: "#c2410c", preview: "avatars/terracotta.png", url: "https://lihuanyu0w0.github.io/collie/avatars/terracotta.png" },
          { id: "pine", label: "松绿领巾", color: "#15803d", preview: "avatars/pine.png", url: "https://lihuanyu0w0.github.io/collie/avatars/pine.png" },
          { id: "plum", label: "梅紫领巾", color: "#7e22ce", preview: "avatars/plum.png", url: "https://lihuanyu0w0.github.io/collie/avatars/plum.png" },
        ],
      },
    },
  };
  let demoFeishuOnboard = null;
  const demoGitHub = {
    kind: "github",
    name: "GitHub",
    subtitle: "PR · Issue · CI 主动追踪",
    description: "零公网增量拉取关注仓库与 @我 的动态，支持只提醒、自动调研出建议，或交给负责该 PR 的 Agent。",
    enabled: true,
    configured: true,
    secret_set: false,
    config: {
      auth_mode: "gh",
      watch_mentions: true,
      repos: ["example-dev/collie", "example-dev/shop-api"],
      events: { pr: true, issue: true, ci: true },
      handle_mode: "advise",
      configured: true,
    },
    health: {
      state: "connected",
      detail: "已连通 · @alex",
      last_ok_at: ago(5),
      last_active_at: ago(12),
      today_count: 4,
    },
    extra: { engine: "gitforge", term_pr: "PR", supports_gh: true, supports_pat: true, user: "alex" },
  };
  const demoGitCLI = {
    kind: "git-cli",
    name: "自建 Git CLI",
    subtitle: "MR 评审 · 评论 @我 · CI 追踪",
    description: "通过 ~/.collie/providers/*.json 可插拔声明式 CLI 适配器复用本机登录态，免公网追踪 MR 评审与失败检查。",
    enabled: false,
    configured: false,
    secret_set: false,
    config: {
      auth_mode: "cli",
      watch_mentions: true,
      repos: ["team-core/service-api"],
      events: { mr: true, mention: true, ci: true },
      handle_mode: "advise",
      configured: false,
    },
    health: {
      state: "unconfigured",
      today_count: 0,
    },
    extra: {
      engine: "gitforge",
      term_pr: "MR",
      provider_type: "cli",
      cli_label: "git-forge-cli",
      provider_path: "~/.collie/providers/git-cli.json",
    },
  };
  let demoPlugins = [
    {
      id: "custom-chat-bridge",
      name: "Custom Chat Bridge",
      subtitle: "只读消息轮询 · 转发至主会话",
      description: "通过本机已登录会话轮询外部聊天频道，命中前缀指令后附带前文上下文转发至 Collie 主会话。",
      kind: "service",
      version: "0.4.2",
      latest_version: "0.5.0",
      update_available: true,
      icon: "chat",
      enabled: true,
      state: "connected",
      raw_state: "running",
      summary: "PID 41820 · 运行 3d",
      error: "",
      install_dir: "~/.collie/plugins/custom-chat-bridge",
      source: "https://github.com/example/custom-chat-bridge.git (main@8f3a19c)",
      manager: "systemd --user (collie-custom-chat-bridge.service)",
      config_path: "~/.collie/plugins/custom-chat-bridge/config.json",
      log_source: "journalctl --user -u collie-custom-chat-bridge.service",
      capabilities: { start: true, stop: true, restart: true, check: true, logs: true, config: true, update: true, uninstall: true, toggle: true },
      config_schema: [
        { key: "trigger_prefixes", label: "触发前缀", type: "string_list", default: ["/collie", "/c"], help: "仅命中前缀且满足词边界的消息才入站" },
        { key: "poll_interval_sec", label: "轮询间隔（秒）", type: "number", default: 3, min: 1, max: 120 },
        { key: "allow_self_only", label: "仅响应本人消息", type: "boolean", default: true },
        { key: "delivery_mode", label: "投递方式", type: "select", default: "super_say", options: [{ value: "super_say", label: "主会话直达（推荐）" }, { value: "webhook", label: "仅写入收件箱 Webhook" }] },
        { key: "webhook_secret", label: "回调签名密钥", type: "secret", env: "CHAT_BRIDGE_SECRET", help: "保存在 ~/.collie/secrets.json (0600)，界面永不回显明文" },
      ],
      _config: { trigger_prefixes: ["/collie", "/c"], poll_interval_sec: 3, allow_self_only: true, delivery_mode: "super_say" },
      _secretSet: { webhook_secret: true },
      _logs: [
        "2026-12-01 17:38:04 INFO  bridge ready · pid=41820 · mode=super_say · secret=[REDACTED]",
        "2026-12-01 17:39:11 INFO  poll ok · channels=6 · matched=0 · elapsed=142ms",
        "2026-12-01 17:40:02 INFO  hit prefix='/c' channel='dev-ops' -> delivered /api/super/say (200)",
      ],
    },
    {
      id: "self-hosted-git",
      name: "Self-Hosted Git",
      subtitle: "PR 评审 · 评论 @我 · CI 追踪",
      description: "复用本机 self-git CLI 登录态，定时增量拉取待评审变更、评论提及与失败流水线。",
      kind: "provider",
      version: "1.1.0",
      icon: "git",
      enabled: true,
      state: "connected",
      raw_state: "ready",
      summary: "1 分钟前拉取 · 2 个仓库",
      error: "",
      install_dir: "~/.collie/plugins/self-hosted-git",
      source: "~/dev/collie-self-hosted-git (symlink)",
      manager: "CLIProvider (provider.json)",
      config_path: "~/.collie/plugins/self-hosted-git/config.json",
      log_source: "~/.collie/plugins/self-hosted-git/sync.log",
      capabilities: { start: false, stop: false, restart: false, check: true, logs: true, config: true, update: true, uninstall: true, toggle: true },
      config_schema: [
        { key: "repos", label: "关注仓库", type: "string_list", default: ["team/backend-core", "team/web-console"] },
        { key: "poll_interval", label: "轮询周期（秒）", type: "number", default: 60, min: 15, max: 600 },
        { key: "api_token", label: "个人访问令牌（可选）", type: "secret", env: "SELF_GIT_TOKEN" },
      ],
      _config: { repos: ["team/backend-core", "team/web-console"], poll_interval: 60 },
      _secretSet: { api_token: false },
      _logs: [
        "2026-12-01 17:37:00 INFO  auth probe ok · user=alex · cli=self-git v2.4.1",
        "2026-12-01 17:40:00 INFO  poll repos=2 · new_events=1 -> queued candidate",
      ],
    },
  ];
  const demoPluginView = (x) => {
    const { _config, _secretSet, _logs, ...pub } = x;
    return pub;
  };
  let demoPluginPreviewMap = new Map();
  let routerStatus = "idle";

  // Conversations, by pane. Tool steps read as one quiet line in the app.
  const tool = (name, input, output, error, extra) => ({ kind: "tool", name, input, output, error, ...(extra || {}) });
  const chats = {
    "w2:p1@macbook": [
      { kind: "user", text: "[image:~/.collie/images/0d3a9e5c71b2f4e8a6c1.png]\n首页加一个暗色模式：跟随系统，右上角可以手动切换，记住用户的选择。参考这张图的配色。" },
      { kind: "assistant", text: "先看看现在的样式是怎么组织的。" },
      tool("Read", "src/styles/theme.css", "48 lines"),
      tool("Grep", "color: #", "src/components/Header.tsx:12\nsrc/components/Card.tsx:31\nsrc/pages/Home.tsx:77"),
      tool("Read", "src/components/Header.tsx", "64 lines"),
      { kind: "assistant", text: "颜色大多已经走 CSS 变量，只有三处写死了。计划：\n\n1. `theme.css` 里补一套 `[data-theme=dark]` 变量，并在 `prefers-color-scheme: dark` 下默认启用\n2. 三处硬编码颜色改成变量\n3. Header 加一个切换按钮，选择存进 `localStorage`" },
      tool("Edit", "src/styles/theme.css", "+31 −2"),
      tool("Edit", "src/components/Card.tsx", "+1 −1"),
      tool("Edit", "src/pages/Home.tsx", "+2 −2"),
    ],
    "w3:p1": [
      { kind: "user", turn_id: "turn-w3-1", text: "/orders?page=N 在最后一页会多返回一条重复记录，修一下并补测试。" },
      { kind: "thought", turn_id: "turn-w3-1", step_id: "w3-th1", summary: "检查分页 offset 计算与跨页边界测试", duration_ms: 2100, text: "先阅读 `internal/orders/list.go` 里的分页 offset 推导逻辑，确认 `page` 是从 0 还是从 1 开始计数，再补一条跨页去重单测。" },
      tool("Read", "internal/orders/list.go", "112 lines", false, { turn_id: "turn-w3-1", step_id: "w3-t1", category: "read", duration_ms: 220 }),
      tool("Read", "internal/orders/list_test.go", "86 lines", false, { turn_id: "turn-w3-1", step_id: "w3-t2", category: "read", duration_ms: 190 }),
      { kind: "assistant", turn_id: "turn-w3-1", phase: "interim", text: "找到了：`offset` 用的是 `page * size`，但 `page` 从 1 开始，最后一页会和前一页重叠一条。改成 `(page-1) * size`，再加一个跨页不重复的测试。" },
      tool("Edit", "internal/orders/list.go", "+3 −1", false, {
        turn_id: "turn-w3-1", step_id: "w3-t3", category: "edit", duration_ms: 640,
        diff_stat: { added: 3, removed: 1 },
        diff: "@@ -34,4 +34,6 @@ func calcOffset(page, size int) int {\n-  return page * size\n+  if page <= 1 {\n+    return 0\n+  }\n+  return (page - 1) * size\n }",
      }),
      tool("Edit", "internal/orders/list_test.go", "+24", false, {
        turn_id: "turn-w3-1", step_id: "w3-t4", category: "edit", duration_ms: 520,
        diff_stat: { added: 24, removed: 0 },
      }),
      tool("Bash", "go test ./internal/orders/...", "ok  shop-api/internal/orders  0.41s", false, { turn_id: "turn-w3-1", step_id: "w3-t5", category: "command", duration_ms: 1850 }),
      { kind: "assistant", turn_id: "turn-w3-1", phase: "final", text: "改好了，跨页去重测试全部通过。" },
    ],
    "w4:p1": [
      { kind: "user", turn_id: "turn-w4-1", text: "migrations/ 里有不少重复和废弃的脚本，整理一下，保证从空库能一路升到最新。" },
      { kind: "thought", turn_id: "turn-w4-1", step_id: "w4-th1", summary: "派出研究子代理梳理重复索引与废弃回滚文件", duration_ms: 1800, text: "`migrations/` 文件较多，先派一个只读 `research` 子代理扫描重复建索引与从未执行过的回滚脚本，再合并验证空库迁移。" },
      tool("invoke_subagent", "扫描 migrations/ 目录下所有 SQL 脚本，找出重复加索引和未执行过的回滚文件。", 'Created the following subagent:\n{\n  "conversationId": "a84f2c19-9012-4e7b-b3d1-0123456789ab",\n  "subagentDescriptor": {\n    "typeName": "research",\n    "role": "Migration Auditor"\n  }\n}', false, {
        turn_id: "turn-w4-1", step_id: "w4-t1", category: "subagent", duration_ms: 6200,
        subagent: {
          type: "research",
          role: "Migration Auditor",
          prompt: "扫描 migrations/ 目录下所有 SQL 脚本，找出重复加索引和未执行过的回滚文件。\n\n输出：\n1. 可合并的重复索引脚本分组\n2. 从未上线过的废弃回滚脚本\n3. 合并后的依赖顺序校验建议",
          id: "a84f2c19-9012-4e7b-b3d1-0123456789ab",
        },
      }),
      tool("update_steps", "3/3 · 全部完成", "OK", false, {
        turn_id: "turn-w4-1", step_id: "w4-t2", duration_ms: 140,
        detail: "[x] 扫描并分组重复索引脚本\n[x] 清理废弃回滚文件并验证空库迁移\n[x] 补充 migrations/README.md 规范",
      }),
      tool("Bash", "make db-reset && make migrate", "ok: 33 migrations applied", false, { turn_id: "turn-w4-1", step_id: "w4-t3", category: "command", duration_ms: 4900 }),
      tool("Edit", "migrations/README.md", "+18", false, { turn_id: "turn-w4-1", step_id: "w4-t4", category: "edit", duration_ms: 480, diff_stat: { added: 18, removed: 0 } }),
      { kind: "assistant", turn_id: "turn-w4-1", phase: "final", text: "整理完了：\n\n- 合并了 6 个只加索引的小脚本，删掉 3 个从没在生产跑过的回滚脚本\n- 从空库升级到最新验证通过（41 → 33 个文件）\n- `migrations/README.md` 写了命名规则和怎么加新脚本" },
    ],
    "w5:p1": [
      { kind: "user", turn_id: "turn-w5-1", text: "[collie] 找出 TestOrdersPagination 偶发失败的原因并修好。完成后 collie report。" },
      { kind: "thought", turn_id: "turn-w5-1", step_id: "w5-t1-th1", summary: "先高频复现偶发失败，确认排序键与时间戳精度", duration_ms: 2600, text: "先用 `-count=50` 复现 `TestOrdersPagination` 的偶发失败。分页测试偶发不稳定常见于排序字段存在并列值（例如同一秒或同一毫秒内创建的订单），缺少确定性的第二排序键。" },
      tool("Bash", "go test -run TestOrdersPagination -count=50 ./internal/orders", "--- FAIL: TestOrdersPagination (0.14s)\n    list_test.go:64: page 2 repeated order #1042\nFAIL\tshop-api/internal/orders\t1.82s (3 of 50 failed)", true, {
        turn_id: "turn-w5-1", step_id: "w5-t1-s1", category: "command", status: "error", duration_ms: 4200,
      }),
      tool("Read", "internal/orders/list.go", " 58 │ const listSQL = `\n 59 │   SELECT id, user_id, status, total_cents, created_at\n 60 │   FROM orders\n 61 │   WHERE user_id = $1\n 62 │   ORDER BY created_at DESC\n 63 │   LIMIT $2 OFFSET $3`", false, {
        turn_id: "turn-w5-1", step_id: "w5-t1-s2", category: "read", duration_ms: 240,
      }),
      { kind: "thought", turn_id: "turn-w5-1", step_id: "w5-t1-th2", summary: "确认根因：仅按 created_at 排序导致同秒订单乱序", duration_ms: 3100, text: "50 次里挂 3 次，根因明确：`listSQL` 仅按 `created_at DESC` 排序，同秒内插入的订单在不同查询计划下相对顺序不固定。补上 `id DESC` 作为第二排序键即可保证分页确定性，无需改动接口签名。" },
      { kind: "assistant", turn_id: "turn-w5-1", phase: "interim", text: "50 次里挂 3 次。测试在同一秒内插入多条订单，而查询只按 `created_at` 排序，同一秒的顺序数据库不保证。加上 `id DESC` 作为第二排序键。" },
      tool("Edit", "internal/orders/list.go", "+2 −1", false, {
        turn_id: "turn-w5-1", step_id: "w5-t1-s3", category: "edit", duration_ms: 680,
        diff_stat: { added: 2, removed: 1 },
        diff: "@@ -58,6 +58,7 @@ const listSQL = `\n   SELECT id, user_id, status, total_cents, created_at\n   FROM orders\n   WHERE user_id = $1\n-  ORDER BY created_at DESC\n+  -- Tie-break same-second orders deterministically by primary key\n+  ORDER BY created_at DESC, id DESC\n   LIMIT $2 OFFSET $3`",
      }),
      tool("Bash", "go test -run TestOrdersPagination -count=100 ./internal/orders", "=== RUN   TestOrdersPagination\n--- PASS: TestOrdersPagination (0.01s)\nPASS\nok  \tshop-api/internal/orders\t1.24s", false, {
        turn_id: "turn-w5-1", step_id: "w5-t1-s4", category: "command", duration_ms: 3400,
      }),
      { kind: "assistant", turn_id: "turn-w5-1", phase: "final", text: "已定位并修复 `TestOrdersPagination` 偶发失败：\n\n- **根因**：同秒创建的订单仅按 `created_at DESC` 排序，相邻页边界出现重复记录\n- **修复**：在 `internal/orders/list.go` 补充 `id DESC` 第二排序键\n- **验证**：`go test -run TestOrdersPagination -count=100` 100/100 通过" },
      { kind: "user", turn_id: "turn-w5-2", text: "顺便加个 `-race` 并发翻页压测用例，把整个 `internal/orders` 跑 200 轮确认稳定。" },
      { kind: "thought", turn_id: "turn-w5-2", step_id: "w5-t2-th1", summary: "检查订单分页缓存的并发读取与写回路径", duration_ms: 2200, text: "查看 `internal/orders/cache.go` 与 `list_test.go`，设计 16 并发协程同时翻页与写入新订单的 `-race` 用例。" },
      tool("Read", "internal/orders/list_test.go", " 74 │ func TestOrdersPagination(t *testing.T) {\n 75 │   seedOrders(t, db, 45)\n 76 │   got := collectAllPages(t, svc, 10)\n 77 │   requireUniqueOrderIDs(t, got)\n 78 │ }", false, {
        turn_id: "turn-w5-2", step_id: "w5-t2-s1", category: "read", duration_ms: 210,
      }),
      tool("Bash", "go test -race -run TestOrdersPagination -count=20 ./internal/orders", "WARNING: DATA RACE\nRead at 0x00c00018a218 by goroutine 19:\n  shop-api/internal/orders.(*PageCache).Get()\n      internal/orders/cache.go:52 +0x94\nFAIL\tshop-api/internal/orders\t0.94s", true, {
        turn_id: "turn-w5-2", step_id: "w5-t2-s2", category: "command", status: "error", duration_ms: 3900,
      }),
      { kind: "thought", turn_id: "turn-w5-2", step_id: "w5-t2-th2", summary: "捕获缓存副本共享切片的数据竞争，改为返回浅拷贝", duration_ms: 2900, text: "`-race` 捕获到 `PageCache.Get()` 直接返回了底层切片引用，并发翻页调用方读取时与驱逐写入冲突。改为返回 `slices.Clone` 副本并补充并发压测用例。" },
      tool("Edit", "internal/orders/cache.go", "+8 −3", false, {
        turn_id: "turn-w5-2", step_id: "w5-t2-s3", category: "edit", duration_ms: 560,
        diff_stat: { added: 8, removed: 3 },
        diff: "@@ -48,6 +48,11 @@ func (c *PageCache) Get(key string) ([]Order, bool) {\n   c.mu.RLock()\n-  items, ok := c.entries[key]\n-  c.mu.RUnlock()\n-  return items, ok\n+  items, ok := c.entries[key]\n+  if !ok {\n+    c.mu.RUnlock()\n+    return nil, false\n+  }\n+  out := append([]Order(nil), items...)\n+  c.mu.RUnlock()\n+  return out, true\n }",
      }),
      tool("Bash", "go test -race -run TestOrdersPagination -count=200 ./internal/orders", "=== RUN   TestOrdersPagination\n=== RUN   TestOrdersPaginationConcurrent/workers=16\n    running 142/200 iterations under -race…", false, {
        turn_id: "turn-w5-2", step_id: "w5-t2-s4", category: "command", status: "running", started_at: now - 8400,
      }),
    ],
    "w6:p1@macbook": [
      { kind: "user", turn_id: "turn-w6-1", text: "[collie] 根据 v1.3..main 的提交写 v1.4 发布说明。完成后 collie report。" },
      { kind: "thought", turn_id: "turn-w6-1", step_id: "w6-th1", summary: "归类 v1.3..main 的 27 个提交，提炼升级注意事项", duration_ms: 1900, text: "先拉取 `v1.3..main` 的提交列表，筛选面向用户的行为变化和破坏性配置变更，按「需要注意 / 改动」两段写入 `CHANGELOG.md`。" },
      tool("Bash", "git log --oneline v1.3..main", "27 commits", false, { turn_id: "turn-w6-1", step_id: "w6-t1", category: "command", duration_ms: 420 }),
      tool("Edit", "CHANGELOG.md", "+38", false, { turn_id: "turn-w6-1", step_id: "w6-t2", category: "edit", duration_ms: 710, diff_stat: { added: 38, removed: 0 } }),
      { kind: "assistant", turn_id: "turn-w6-1", phase: "final", text: "CHANGELOG 已更新：6 条改动，2 条需要注意的升级事项（配置项 `api_url` 改名为 `api_base`；最低 Node 版本升到 22）。" },
    ],
    "w1:p1": [
      { kind: "user", text: "[collie] 1 个事件 · 对话 · 订单接口的分页测试偶尔会挂……" },
      tool("Bash", 'collie spawn -kind codex -name fix-flaky-test -label "查分页单测" "…"', "spawned fix-flaky-test on devbox"),
      tool("Bash", 'collie spawn -kind claude -machine macbook -name release-notes -label "写v1.4日志" "…"', "spawned release-notes on macbook"),
      tool("Bash", "collie reply \"好，分两路并行……\"", "ok"),
    ],
  };
  const lives = {
    "w2:p1@macbook": { status: "working", tail: "Editing src/components/Header.tsx…", meta: "42s · ↓ 1.8k tokens" },
    "w5:p1": { status: "working", tail: "Running go test -run TestOrdersPagination -count=200 ./internal/orders", meta: "18s" },
  };
  const approvals = {};
  const demoLogLines = Array.from({ length: 58 }, (_, i) => {
    const mm = String(Math.floor(i / 4)).padStart(2, "0"), ss = String((i * 13) % 60).padStart(2, "0");
    if (i % 9 === 0) return `12:${mm}:${ss} \x1b[33mWARN\x1b[0m  slow query orders_by_created_at (${110 + i}ms)`;
    return `12:${mm}:${ss} \x1b[32mINFO\x1b[0m  GET /orders?page=${(i % 6) + 1} 200 ${12 + (i % 19)}ms`;
  }).join("\n");
  const screens = {
    "w2:p1@macbook": "╭───────────────────────────────────────────────╮\n│ ✻ Claude Code                                 │\n│   ~/code/shop-web                             │\n╰───────────────────────────────────────────────╯\n\n> 首页加一个暗色模式：跟随系统，右上角可以手动切换，记住用户的选择。\n\n● 先看看现在的样式是怎么组织的。\n\n● Read(src/styles/theme.css)\n  ⎿  Read 48 lines\n\n● Grep(color: #)\n  ⎿  src/components/Header.tsx:12\n     src/components/Card.tsx:31\n     src/pages/Home.tsx:77\n\n● Read(src/components/Header.tsx)\n  ⎿  Read 64 lines\n\n● 颜色大多已经走 CSS 变量，只有三处写死了。计划：\n  1. theme.css 里补一套 [data-theme=dark] 变量，默认跟随系统\n  2. 三处硬编码颜色改成变量\n  3. Header 加切换按钮，选择存进 localStorage\n\n● Update(src/styles/theme.css)\n  ⎿  Updated with 31 additions and 2 removals\n     + :root[data-theme=\"dark\"] {\n     +   --surface: #111214;\n     +   --ink: #ededeb;\n     + }\n\n● Update(src/components/Card.tsx)\n  ⎿  Updated with 1 addition and 1 removal\n\n● Update(src/pages/Home.tsx)\n  ⎿  Updated with 2 additions and 2 removals\n\n✻ Editing src/components/Header.tsx… (42s · ↓ 1.8k tokens)\n\n╭───────────────────────────────────────────────╮\n│ >                                             │\n╰───────────────────────────────────────────────╯\n  ? for shortcuts                    opus · high",
    "w7:p1": "alex@devbox:~/code/shop-api$ tail -n 60 -f logs/api.log\n" + demoLogLines + "\nalex@devbox:~/code/shop-api$ ",
  };
  const wrapCols = (s, max = 88) => s.split("\n").flatMap((line) => {
    const out = [];
    let cur = "", w = 0;
    for (const ch of line) {
      const cw = ch.codePointAt(0) > 0x2e7f ? 2 : 1;
      if (w + cw > max) { out.push(cur); cur = ch; w = cw; } else { cur += ch; w += cw; }
    }
    out.push(cur);
    return out;
  }).join("\n");
  const screenOf = (id) => screens[id] || wrapCols((chats[id] || []).filter((m) => m.kind !== "tool" && m.kind !== "thought").map((m) => (m.kind === "user" ? "> " : "● ") + m.text).join("\n\n"));

  const external = [
    { id: "x1", kind: "claude", pid: 4242, cwd: "/Users/alex/code/notes", app: "iTerm", started: ago(90), session: "s1", title: "周报草稿", updated: ago(20), machine: "macbook", status: "idle", can_send: false, live: true },
    { id: "cd-2", kind: "claude", pid: 4310, cwd: "/Users/alex/code/shop-web", app: "Claude 桌面版", started: ago(240), session: "s2", title: "重构购物车状态管理", updated: ago(55), machine: "macbook", status: "idle", can_send: true, live: true },
  ];
  const history = [
    { id: "h1", kind: "codex", cwd: "/home/alex/code/shop-api", name: "codex-3", session: "s3", ended: ago(60 * 20), topic: "升级 Go 到 1.25" },
    { id: "h2", kind: "claude", cwd: "/Users/alex/code/shop-web", name: "claude-4", session: "s4", ended: ago(60 * 30), topic: "图片懒加载", machine: "macbook" },
    // Plan A (#t16992): enough 散养的 (Strays) rows to exercise the default-3 + expand toggle.
    { id: "h3", kind: "codex", cwd: "/home/alex/code/shop-api", name: "codex-5", session: "s5", ended: ago(60 * 50), topic: "订单导出 CSV 流式写入" },
    { id: "h4", kind: "claude", cwd: "/Users/alex/code/shop-web", name: "claude-6", session: "s6", ended: ago(60 * 70), topic: "结算页骨架屏对齐", machine: "macbook" },
    { id: "h5", kind: "agy", cwd: "/home/alex/code/shop-api", name: "agy-2", session: "s7", ended: ago(60 * 90), topic: "迁移脚本回滚演练" },
    { id: "h6", kind: "codex", cwd: "/home/alex/code/shop-api", name: "codex-7", session: "s8", ended: ago(60 * 120), topic: "优惠券兜底单测补全" },
    { id: "h7", kind: "claude", cwd: "/Users/alex/code/shop-web", name: "claude-8", session: "s9", ended: ago(60 * 150), topic: "暗色模式对比度验收", machine: "macbook" },
    { id: "h8", kind: "codex", cwd: "/home/alex/code/shop-api", name: "codex-9", session: "s10", ended: ago(60 * 200), topic: "压测基线脚本固化" },
  ];
  const extChats = {
    x1: [{ kind: "user", text: "根据这周的 commit 帮我写周报，分成已完成、进行中、下周计划。" }, { kind: "assistant", text: "**已完成**\n- 订单列表分页修复\n- 迁移脚本整理（41 → 33）\n\n**进行中**\n- 首页暗色模式\n\n**下周计划**\n- v1.4 发布" }],
    "cd-2": [{ kind: "user", text: "购物车的状态现在分散在三个 context 里，合并成一个 store。" }, { kind: "assistant", text: "合并完成，三个 context 换成了一个 `useCart` store，组件改动 9 处，测试全部通过。" }],
  };

  const triggers = [
    { id: "t31", source: "chat", thread: "chat:main", from: "you", action: "respond", status: "delivered", text: entries[0].text, at: ago(15), targets: ["collie"] },
    { id: "t32", source: "worker", thread: "chat:main", from: "release-notes", action: "respond", status: "delivered", text: "report from release-notes: CHANGELOG 已更新（v1.3..main 共 27 个提交）\n\n需要注意：\n- 配置项 cart.ttl 改名为 cart.expire_after（兼容旧字段一个版本）\n- 构建与运行最低 Node 版本升至 22\n\n主要改动：订单状态筛选、结算预计送达时间、空购物车券码兜底、首屏图片懒加载（体积约降 30%）、拼音搜索与依赖升级。", at: ago(6), targets: ["collie"] },
    { id: "t33", source: "github", thread: "github:alex/shop-api#58", from: "octo-dev", action: "candidate", status: "delivered", text: "issue_comment: 分页最后一页有重复数据，能看一下吗？@collie", at: ago(40), targets: ["collie"] },
    { id: "t34", source: "timer", thread: "chat:main", from: "", action: "respond", status: "delivered", text: "每天 9 点：检查各个任务的进展，有卡住的告诉我", at: ago(60 * 3), targets: ["collie"] },
  ];
  const demoOlderSpecs = [
    { source: "github", thread: "github:alex/shop-web#112", from: "maya", action: "candidate", status: "delivered", text: "review_comment: 首页骨架屏在窄屏下高度略抖动，建议固定卡片最小高度" },
    { source: "worker", thread: "chat:main", from: "fix-flaky-test", action: "respond", status: "delivered", text: "report from fix-flaky-test: 已定位订单列表分页排序缺少 id 兜底，正在补充回归单测" },
    { source: "github", thread: "github:alex/shop-api#54", from: "ci-bot", action: "notify", status: "delivered", text: "check_run: integration-tests 通过（耗时 3m 42s，0 flaky）" },
    { source: "timer", thread: "chat:main", from: "", action: "respond", status: "delivered", text: "每 2 小时巡检：检查进行中分支测试状态与阻塞项" },
    { source: "github", thread: "github:alex/shop-api#58", from: "octo-dev", action: "candidate", status: "delivered", text: "pull_request_review: 新增游标排序测试覆盖边界页，LGTM" },
    { source: "chat", thread: "chat:main", from: "you", action: "respond", status: "delivered", text: "把昨天合并的迁移脚本顺手整理一下，确认回滚路径干净" },
  ];
  for (let i = 0; i < 56; i++) {
    const sp = demoOlderSpecs[i % demoOlderSpecs.length];
    triggers.push({
      id: "t" + (35 + i),
      source: sp.source,
      thread: sp.thread,
      from: sp.from,
      action: sp.action,
      status: sp.status,
      text: `${sp.text}（记录 #${i + 1}）`,
      at: ago(60 * (4 + i)),
      targets: ["collie"],
    });
  }
  const threads = [
    { id: "chat:main", triggers: triggers.filter((t) => t.thread === "chat:main"), subscribers: [], last_at: ago(6) },
    { id: "github:alex/shop-api#58", triggers: triggers.filter((t) => t.thread === "github:alex/shop-api#58"), subscribers: ["codex-1"], last_at: ago(40) },
    { id: "github:alex/shop-web#112", triggers: triggers.filter((t) => t.thread === "github:alex/shop-web#112"), subscribers: ["claude-2"], last_at: ago(60 * 4) },
    { id: "github:alex/shop-api#54", triggers: triggers.filter((t) => t.thread === "github:alex/shop-api#54"), subscribers: [], last_at: ago(60 * 6) },
  ];
  const timers = [
    { id: "tm1", spec: "weekdays 09:00", text: "检查各个任务的进展，有卡住的告诉我", target: "", enabled: true, next_run: later(60 * 18), owner: "you" },
    { id: "tm2", spec: "in 30m", text: "看一下 fix-flaky-test 跑完没有", target: "", enabled: true, next_run: later(16), owner: "collie" },
    // Plan A (#t16992): four enabled timers so the slim auto meta can show 「2 接入 · 4 定时」-class counts.
    { id: "tm3", spec: "every 2h", text: "巡检进行中分支的测试与阻塞项", target: "", enabled: true, next_run: later(95), owner: "collie" },
    { id: "tm4", spec: "daily 18:30", text: "汇总当天完工的 Agent 任务", target: "", enabled: true, next_run: later(60 * 22), owner: "you" },
  ];
  const memFile = (name, text, min, size) => ({ name, text, size: size ?? text.length * 2, mod: ago(min) });
  const memory = {
    dir: "~/.collie", up_front: 5734, messages: 2867, loaded: 8601, budget: 10240, dreaming: false, last_dream: ago(60 * 9), next_dream: later(60 * 15), dreams: [
      { name: "2026-11-18-0400.md", text: "从 fix-flaky-test 里记下了分页测试的坑，写进 shop-api.md；合并了两条重复的笔记，并沉淀出两条跨会话习惯\n\n- shop-api.md：同一秒内的订单按 created_at 排序不稳定，要加 id 兜底\n- agents.md：Codex 在 devbox 上跑 shop-api 的测试更稳\n- instructions.md：补充 2 条从近期对话识别的偏好（标记为 `(inferred)`），方便在记忆页随时核对或删掉\n- 归档已完成任务：dark-mode-fix.md 已移入 tasks/done/" },
      { name: "2026-11-16-0400.md", text: "归档了 CI 缓存提速任务，精简了 notes/machines.md 里过期的版本号\n\n- tasks/done/ci-cache.md：记录构建耗时从 9 分钟降到 4 分钟\n- notes/machines.md：更新 devbox 与 macbook 的可用工具清单" },
    ],
    files: [
      memFile("okr.md", "# 活跃目标\n\n## 发布 shop-api 与 shop-web v1.4 稳定版\n- [x] 整理 v1.3 以来 27 个提交，生成中文发布说明与配置迁移提醒\n- [ ] 修复 /orders 游标分页同一秒内排序偶发失败并通过压力回归\n- [ ] 合并数据库迁移清理分支，完成双仓打标\n\n## 移动端首屏加载与明暗体验达标\n- [x] 校准首页暗色模式对比度与焦点环\n- [ ] 将手机端 390×844 弱网首屏 LCP 压到 1.5s 以内", 60 * 4, 620),
      memFile("instructions.md", "# 你的约定\n- 发布说明用中文，每条一句话\n- 跑测试优先用 devbox，界面相关的活放 macbook\n- 动生产数据库前先问我\n- (inferred) 排查接口问题时先给根因和复现命令，再贴代码改动\n- (inferred) 合并 PR 前希望同步确认单元测试和明暗主题截图", 60 * 24, 1843),
      memFile("tasks/v1.4-release.md", "# v1.4 发布\n目标：整理 v1.3 以来的 27 个提交写发布说明（重点提醒配置项改名与 Node 22 起步），定位并修复 /orders 分页同一秒内记录重复的偶发失败（fix-flaky-test），回归通过后一起开 PR。\n- [x] 发布说明（release-notes）\n- [ ] 分页测试修复（fix-flaky-test）\n- [ ] 开 PR", 6, 2253),
      memFile("tasks/mobile-lcp.md", "# 手机端首屏 LCP 与资源瀑布图\n- **状态**：排在 `/orders` 分页索引上线后启动\n- **目标**：梳理移动端首屏关键请求链路，把 LCP 压到 1.5s 以内\n- [ ] 抓取 390×844 弱网瀑布图\n- [ ] 检查字体与首屏脚本阻塞项\n- [ ] 输出优化前后对比报告", 18),
      memFile("tasks/done/dark-mode-fix.md", "# 首页暗色模式修复\n- [x] 定位对比度问题\n- [x] 合入修复（ux-polish）\n已完成：11 月 18 日合入。", 50),
      memFile("tasks/done/ci-cache.md", "# CI 缓存提速\n- [x] 缓存依赖目录\n已完成：构建从 9 分钟降到 4 分钟。", 90),
      memFile("notes/index.md", "# 笔记索引\n- shop-api.md：订单服务，怎么跑测试、分页的坑\n- shop-web.md：前端，怎么起、发布说明放哪\n- agents.md：哪个 agent 在哪台电脑上好用\n- machines.md：devbox 和 macbook 各装了什么", 60 * 30, 1638),
      memFile("notes/shop-api.md", "# shop-api\n- 仓库 ~/code/shop-api（devbox），Go 1.25，测试 `make test`\n- 分页测试偶发失败：同一秒内的订单按 `created_at` 排序不稳定，排序要加 `id` 兜底（fix-flaky-test 查出来的）\n- 测试数据库用 docker 起，`make db`；跑完 `make db-down`\n- CI 只跑 `./internal/...`（截至 11-18）", 60 * 9),
      memFile("notes/shop-web.md", "# shop-web\n- 仓库 ~/code/shop-web（macbook），Vite + React，`pnpm dev`\n- 发布说明写在 CHANGELOG.md，按「需要注意 / 改动」两段\n- 首页明暗主题基准图：![首页暗色预览](~/code/shop-web/docs/preview-dark.png)", 60 * 30),
      memFile("notes/agents.md", "# agent 经验\n- Codex 在 devbox 上跑 shop-api 的测试更稳，Claude 偶尔会改错测试本身\n- 界面相关的活给 macbook 上的 Claude\n- macbook 上没装 Antigravity", 60 * 9),
      memFile("notes/machines.md", "# 电脑\n- devbox：Linux，claude / codex / agy 都有\n- macbook：claude、codex；周末常关机", 60 * 24 * 3),
      memFile("messages.md", "# What Collie recently told the human (written by the hub, oldest first)\n\n- 11-19 09:45 [chat:main] 好，分两路并行：fix-flaky-test 查分页测试，release-notes 写发布说明。\n- 11-19 09:53 [chat:main] shop-api/migrations 整理完了（41 → 33 个文件），那 3 个旧回滚脚本怎么处理？\n- 11-19 09:54 [chat:main] 发布说明写好了：6 条改动，要我直接开 PR 吗？", 5, 2867),
    ],
  };
  const settings = {
    bin: "collie", hook_key: "demo-key", router_dir: "~/.collie/router",
    policies: [{ source: "chat", action: "respond" }, { source: "github", action: "candidate" }, { source: "timer", action: "respond" }],
    settings: {
      router_kind: "claude", router_model: "sonnet", router_fallback_kind: "", router_fallback_model: "", worker_model: "", worker_effort: "", worker_kind: "codex", worker_cwd: "~/code", worker_machine: "", notify_level: "normal", default_web_plugin: "", stall_minutes: 20, reply_chars: 400, rotate_pct: 70, dream_at: "04:00", ask_permissions: false,
      morning_brief: { enabled: true, at: "09:00" },
      weekly_review: { enabled: true, day: "mon", at: "09:00" },
      stale_follow: { enabled: true, at: "17:30" },
      proactive_checkin: { enabled: true, start_at: "09:00", end_at: "22:00", interval_hours: 4 },
    },
  };
  const models = {
    claude: { models: [{ id: "opus", label: "Opus", efforts: ["low", "medium", "high", "max"] }, { id: "sonnet", label: "Sonnet", efforts: ["low", "medium", "high"] }, { id: "haiku", label: "Haiku" }], default: "sonnet", efforts: ["low", "medium", "high", "max"], default_effort: "" },
    codex: { models: [{ id: "gpt-6.1-sol", label: "GPT-6.1-Sol", efforts: ["low", "medium", "high", "xhigh"] }, { id: "gpt-6.1-mini", label: "GPT-6.1-Mini", efforts: null }], default: "gpt-6.1-sol", efforts: ["low", "medium", "high", "xhigh"], default_effort: "medium" },
    agy: {
      models: [
        { id: "gemini-4-pro-xhigh", label: "Gemini 4 Pro (XHigh)", efforts: [] },
        { id: "gemini-4-pro-high", label: "Gemini 4 Pro (High)", efforts: [] },
        { id: "gemini-4-pro-medium", label: "Gemini 4 Pro (Medium)", efforts: [] },
        { id: "gemini-4-pro-low", label: "Gemini 4 Pro (Low)", efforts: [] },
        { id: "gemini-pro-orchestrator", label: "Orchestrator", efforts: [] },
      ],
      default: "gemini-4-pro-high",
      default_effort: "high",
      efforts: ["low", "medium", "high", "xhigh"],
    },
    doubao: {
      models: [
        { id: "9", label: "Auto", efforts: ["low", "medium", "high"] },
        { id: "5", label: "Doubao 2.1 Pro", efforts: ["low", "medium", "high"] },
        { id: "5101", label: "DeepSeek V4.1 Flash", efforts: ["low", "high", "max"] },
        { id: "5262373378", label: "GPT 6.1 Sol", efforts: ["low", "medium", "high", "xhigh", "max"] },
      ],
      default: "9",
      default_effort: "high",
      efforts: ["low", "medium", "high"],
    },
    cursor: {
      models: [
        { id: "auto", label: "Auto", efforts: [] },
        { id: "composer-2.5", label: "Composer 2.5", efforts: [] },
        { id: "claude-4.6-opus-max", label: "Claude 4.6 Opus (Max)", efforts: [] },
        { id: "gpt-5.4-high", label: "GPT 5.4 High", efforts: [] },
      ],
      default: "auto",
      efforts: [],
    },
    pi: {
      models: [
        { id: "anthropic/claude-sonnet-4-5", label: "claude-sonnet-4-5", note: "anthropic · 200K", efforts: ["off", "minimal", "low", "medium", "high", "xhigh", "max"] },
        { id: "openai/gpt-5.4", label: "gpt-5.4", note: "openai · 272K", efforts: ["off", "minimal", "low", "medium", "high", "xhigh", "max"] },
        { id: "deepseek/deepseek-chat", label: "deepseek-chat", note: "deepseek · 128K", efforts: [] },
      ],
      default: "anthropic/claude-sonnet-4-5",
      default_effort: "medium",
      efforts: ["off", "minimal", "low", "medium", "high", "xhigh", "max"],
    },
    omp: {
      models: [
        { id: "anthropic/claude-sonnet-4-5", label: "Claude Sonnet 4.5", note: "anthropic", efforts: ["off", "low", "medium", "high", "max", "auto"] },
        { id: "openai/gpt-5.4", label: "GPT-5.4", note: "openai", efforts: ["off", "medium", "high", "xhigh", "auto"] },
        { id: "deepseek/deepseek-flash", label: "DeepSeek Flash", note: "deepseek", efforts: [] },
      ],
      default: "anthropic/claude-sonnet-4-5",
      default_effort: "auto",
      efforts: ["off", "low", "medium", "high", "xhigh", "max", "auto"],
    },
  };

  let demoQuotaUpdatedAt = ago(2);
  let demoQuotaLastManual = 0;
  const demoQuota = (allMachines = false) => {
    const localAgents = [
      {
        kind: "agy",
        name: "Antigravity",
        plan: "Pro",
        status: "ok",
        source: "cli",
        updated_at: demoQuotaUpdatedAt,
        pools: [
          {
            group: "Gemini",
            windows: [
              { id: "5h", label: "5 小时", remaining_pct: 86, resets_at: later(142), duration_mins: 300 },
              { id: "weekly", label: "周额度", remaining_pct: 39, resets_at: later(60 * 24 * 5 + 180), duration_mins: 10080 },
            ],
          },
          {
            group: "Claude / GPT",
            compact_full: true,
            windows: [
              { id: "5h", label: "5 小时", remaining_pct: 100 },
              { id: "weekly", label: "周额度", remaining_pct: 100 },
            ],
          },
        ],
      },
      {
        kind: "codex",
        name: "Codex",
        plan: "Plus",
        status: "ok",
        source: "app-server",
        updated_at: demoQuotaUpdatedAt,
        pools: [
          {
            group: "",
            windows: [
              { id: "5h", label: "5 小时窗口", remaining_pct: 82, resets_at: later(198), duration_mins: 300 },
              { id: "weekly", label: "周额度", remaining_pct: 64, resets_at: later(60 * 24 * 4 + 320), duration_mins: 10080 },
            ],
          },
        ],
      },
      {
        kind: "claude",
        name: "Claude Code",
        plan: "Max",
        status: "optin",
        source: "auth-status",
        updated_at: demoQuotaUpdatedAt,
        note: "按对话被动同步 · 未开启状态行采集",
      },
      {
        kind: "cursor",
        name: "Cursor",
        plan: "CLI 已登录",
        status: "external",
        source: "status",
        updated_at: demoQuotaUpdatedAt,
        note: "CLI 未开放实时额度接口",
        link_text: "控制台 ↗",
        link_url: "https://cursor.com/settings",
      },
    ];
    const cd = demoQuotaLastManual ? Math.max(0, Math.ceil((demoQuotaLastManual + 30000 - Date.now()) / 1000)) : 0;
    const snap = {
      updated_at: demoQuotaUpdatedAt,
      stale: false,
      refreshing: false,
      refresh_cooldown_sec: cd,
      agents: localAgents,
      token_usage: { today_tokens: 12400000, week_tokens: 84000000 },
    };
    if (allMachines) {
      snap.machines = [
        {
          machine: "",
          name: machines[0]?.name || "linux-hub",
          local: true,
          online: true,
          updated_at: demoQuotaUpdatedAt,
          stale: false,
          refreshing: false,
          refresh_cooldown_sec: cd,
          agents: localAgents,
          token_usage: { today_tokens: 8200000, week_tokens: 58000000 },
        },
        {
          machine: machines[1]?.id || "macbook",
          name: machines[1]?.name || "MacBook",
          local: false,
          online: true,
          updated_at: demoQuotaUpdatedAt,
          stale: false,
          refreshing: false,
          token_usage: { today_tokens: 4200000, week_tokens: 26000000 },
          agents: [
            {
              kind: "codex",
              name: "Codex",
              plan: "Plus",
              status: "ok",
              source: "app-server",
              updated_at: demoQuotaUpdatedAt,
              pools: [
                {
                  group: "",
                  windows: [
                    { id: "5h", label: "5 小时窗口", remaining_pct: 91, resets_at: later(198), duration_mins: 300 },
                  ],
                },
              ],
            },
            {
              kind: "claude",
              name: "Claude Code",
              plan: "未登录",
              status: "degraded",
              source: "auth-status",
              updated_at: demoQuotaUpdatedAt,
              note: "本机 Claude Code 尚未登录",
            },
          ],
        },
      ];
    }
    return snap;
  };

  // ───────────────────────────── streams
  const streams = new Set();
  class FakeES {
    constructor(url) {
      this.url = String(url); this.readyState = 0; this.ls = {}; this.onopen = null; this.onerror = null; this.onmessage = null;
      streams.add(this);
      setTimeout(() => { if (this.readyState === 2) return; this.readyState = 1; this.onopen?.({}); this.prime(); }, 30);
    }
    addEventListener(t, f) { (this.ls[t] ||= []).push(f); }
    removeEventListener(t, f) { this.ls[t] = (this.ls[t] || []).filter((x) => x !== f); }
    close() { this.readyState = 2; streams.delete(this); }
    emit(t, data) { if (this.readyState !== 1) return; const e = { type: t, data: JSON.stringify(data) }; (this.ls[t] || []).forEach((f) => f(e)); }
    get path() { return new URL(this.url, location.href).pathname.replace(/^.*?\/api\//, "/api/"); }
    prime() {
      const p = this.path, m = /^\/api\/(panes|external)\/([^/]+)\/(chat|stream)$/.exec(p);
      if (p === "/api/events") { this.emit("state", state()); this.emit("super", sup()); return; }
      if (!m) return;
      const id = decodeURIComponent(m[2]);
      if (m[1] === "external") { this.emit("patch", { base: 0, from: 0, msgs: extChats[id] || [] }); return; }
      if (m[3] === "chat") { this.emit("patch", { base: 0, from: 0, msgs: chats[id] || [] }); this.emit("live", liveOf(id)); return; }
      this.emit("frame", { cols: 96, rows: 30, text: screenOf(id) });
    }
  }
  FakeES.CONNECTING = 0; FakeES.OPEN = 1; FakeES.CLOSED = 2;
  window.EventSource = FakeES;
  const liveOf = (id) => {
    const a = agents.find((x) => x.pane_id === id);
    if (a?.status === "blocked" && approvals[id]) return { status: "blocked", approval: approvals[id] };
    return { status: a?.status || "idle", ...(a?.status === "working" ? lives[id] || {} : {}) };
  };
  const pushAll = () => {
    for (const s of streams) {
      if (s.path === "/api/events") { s.emit("state", state()); s.emit("super", sup()); }
      const m = /^\/api\/panes\/([^/]+)\/chat$/.exec(s.path);
      if (m) { const id = decodeURIComponent(m[1]); s.emit("patch", { base: 0, from: 0, msgs: chats[id] || [] }); s.emit("live", liveOf(id)); }
    }
  };
  const setStatus = (id, st) => { const a = agents.find((x) => x.pane_id === id); if (a) a.status = st; const w = workers.find((x) => x.pane_id === id); if (w) w.status = st; };
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));

  // ───────────────────────────── scripted replies
  let demoN = 0;
  const seenSayIds = new Map();
  function collieSay(text, re, clientMsgId, pick = false, inPlace = false) {
    if (clientMsgId && seenSayIds.has(clientMsgId)) return seenSayIds.get(clientMsgId);
    const all = [...earlierEntries, ...entries];
    const q = re && all.find((e) => e.id === re && (e.role === "collie" || e.role === "user"));
    if (pick && q && q.role === "collie" && q.options?.length) {
      q.pick = { state: "picked", text, at: new Date().toISOString() };
      if (clientMsgId) seenSayIds.set(clientMsgId, q.id);
      routerStatus = "working";
      pushAll();
      colliePickAnswer(text, q);
      return q.id;
    }
    const isInPlace = !pick && !!inPlace && !!q;
    const nowIso = new Date().toISOString();
    if (q && q.role === "collie" && ((q.options?.length && (!q.pick || q.pick.state === "receded")) || (q.check && !q.pick && !dismissed.has(q.id)))) {
      q.pick = { state: "custom", text, at: nowIso, ...(isInPlace ? { in_place: true } : {}) };
      dismissed.add(q.id);
    } else if (!q) {
      for (let i = entries.length - 1; i >= 0; i--) {
        const prev = entries[i];
        if (!prev || prev.role === "event") continue;
        if (prev.role === "collie" && prev.options?.length && !prev.pick && !dismissed.has(prev.id)) {
          const prevAt = +new Date(prev.at) || 0;
          if (prevAt && Math.max(0, Date.now() - prevAt) <= 5 * 60 * 1000) {
            prev.pick = { state: "receded", at: nowIso };
          }
        }
        break;
      }
    }
    const mine = entry("user", text, {
      ...(q ? { re: { entry: q.id, who: q.role === "user" ? "你" : "Collie", text: q.text } } : {}),
      ...(isInPlace ? { in_place: true } : {}),
    });
    if (clientMsgId) seenSayIds.set(clientMsgId, mine.id);
    entries.push(mine); routerStatus = "working"; pushAll(); collieAnswer(text, mine);
    return mine.id;
  }
  async function colliePickAnswer(choice, targetEntry) {
    await wait(900);
    entries.push(entry("collie", `收到，已按「${choice}」推进处理；有新进展我会第一时间同步给你。`, {
      re: { entry: targetEntry.id, who: "你选择了", text: `「${choice}」` },
    }));
    routerStatus = "idle";
    pushAll();
  }
  async function collieAnswer(text, fromEntry) {
    await wait(1400);
    const name = "task-" + ["deps", "tests", "docs", "perf"][demoN++ % 4];
    const reBack = fromEntry?.re ? { re: { entry: fromEntry.id, who: "你", text: fromEntry.text } } : {};
    entries.push(entry("collie", `收到。这件事我交给 **${name}**（Codex · devbox）去做，它会在 \`~/code/shop-api\` 里动手；有结果或需要你拍板时我再说。`, reBack));
    const pane = "w" + (20 + demoN) + ":p1";
    const spawnedAt = new Date().toISOString();
    agents.push(agent({ pane_id: pane, workspace_id: pane.split(":")[0], name, kind: "codex", status: "working", cwd: "/home/alex/code/shop-api", created_at: spawnedAt, run: ["gpt-6.1-sol", "medium"] }));
    workers.push({ name, kind: "codex", cwd: "/home/alex/code/shop-api", task: text, thread: "chat:main", pane_id: pane, workspace_id: pane.split(":")[0], machine: "", created_by: "collie", created_at: spawnedAt, status: "working", run: ["gpt-6.1-sol", "medium"] });
    chats[pane] = [{ kind: "user", text: "[collie] " + text }, tool("Bash", "rg -n TODO --stats", "37 matches in 12 files")];
    lives[pane] = { status: "working", tail: "Reading the code", meta: "12s" };
    entries.push(entry("event", `派出 ${name}（codex · devbox）`, { tone: "spawn", ref: name }));
    routerStatus = "idle"; pushAll();
    await wait(5000);
    chats[pane].push({ kind: "assistant", text: "看完了，结论和改动已经写进报告。" });
    setStatus(pane, "done");
    workers.find((w) => w.name === name).last_report = "完成：发现 2 处问题，已修复并补了测试。";
    entries.push(entry("event", `${name} 回报：完成：发现 2 处问题，已修复并补了测试。`, { tone: "done", ref: name }));
    routerStatus = "working"; pushAll();
    await wait(1200);
    entries.push(entry("collie", `${name} 做完了：发现 2 处问题，都已修复并补了测试，改动在 \`shop-api\` 的工作区里。要我开 PR 吗？`, { options: ["开 PR", "先不用"] }));
    routerStatus = "idle"; pushAll();
  }
  async function promptPane(id, text) {
    (chats[id] ||= []).push({ kind: "user", text });
    setStatus(id, "working"); lives[id] = { status: "working", tail: "Thinking…", meta: "3s" }; pushAll();
    await wait(1800);
    chats[id].push(tool("Read", "README.md", "52 lines"));
    pushAll();
    await wait(1600);
    chats[id].push({ kind: "assistant", text: "好的，已经按你说的改好了。这是演示模式，真实环境里这里会是 agent 的回答。" });
    setStatus(id, "done"); pushAll();
  }
  async function answerApproval(id) {
    delete approvals[id];
    setStatus(id, "working"); lives[id] = { status: "working", tail: "Running go test ./internal/orders/...", meta: "4s" };
    chats[id].push(tool("Bash", "go test ./internal/orders/...", "ok  \tshop-api/internal/orders\t0.412s"));
    pushAll();
    await wait(2600);
    chats[id].push({ kind: "assistant", text: "测试全部通过。改动：`list.go` 的 offset 修正，`list_test.go` 加了跨页不重复的用例。" });
    setStatus(id, "done"); pushAll();
  }

  const changelog = "# v1.4\n\n## 需要注意\n\n- **配置项改名**：`cart.ttl` 改为 `cart.expire_after`，旧名字还能用，下个版本移除。\n- **Node 22 起步**：构建和运行都需要 Node 22 以上。\n\n## 改动\n\n- 订单列表支持按状态筛选\n- 结算页显示预计送达时间\n- 修复优惠券在购物车为空时报错\n- 商品图片改为懒加载，首屏快了约 30%\n- 搜索框支持拼音\n- 依赖升级：react 19.2、vite 7\n";
  const perfAuditMd = `# shop-api v1.4 核心接口压测与分页稳定性复盘

> 测试环境：devbox（8 vCPU / 32 GB · PostgreSQL 16.4），压测基线对比 \`v1.3.8\` 与 \`v1.4.0-rc2\`（1020 并发持续 15 分钟）。

## 1. 全接口延迟与吞吐对比（宽表）

| 接口路由 | 压测场景 | v1.3 P50 | v1.3 P99 | v1.4 P50 | v1.4 P99 | 吞吐提升 | 关键变更与代码位置 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | --- |
| \`GET /api/orders\` | 同秒多单翻页 + 状态过滤 | 18.4 ms | 146.2 ms | 7.9 ms | 28.5 ms | +118% | 复合索引 \`(user_id, created_at DESC, id DESC)\` · \`~/code/shop-api/internal/orders/list.go\` |
| \`POST /api/coupons/check\` | 空购物车 + 历史券码校验 | 11.2 ms | 84.0 ms | 6.1 ms | 19.4 ms | +64% | 补齐 \`SCHEMA_AND_ID\` 默认值兜底，消除回表重试 |
| \`GET /api/catalog/home\` | 首页首屏商品流（含缩略图） | 24.6 ms | 162.8 ms | 12.0 ms | 49.1 ms | +92% | 折叠区懒加载 + Redis 热键预热 · \`~/code/shop-web/CHANGELOG.md\` |
| \`POST /api/checkout/quote\` | 运费与预计送达时间试算 | 15.8 ms | 112.5 ms | 9.3 ms | 34.7 ms | +57% | 配置切换至 \`cart.expire_after\`，合并区域费率批量查询 |
| \`GET /api/orders/export\` | 月度账单流式导出（>5 万行） | 42.0 ms | 310.0 ms | 29.5 ms | 118.0 ms | +41% | 游标分页流式写出，冷备落盘 \`hdfs://cluster-east/warehouse/shop_orders/dt=2026-11-20\` |

## 2. 复合索引与查询计划

将原来的单列时间索引替换为覆盖排序键的复合索引后，消除了同秒记录的 \`Incremental Sort\` 抖动：

\`\`\`sql
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_orders_user_created_id
\tON orders (user_id, created_at DESC, id DESC)
\tINCLUDE (status, total_cents);
\`\`\`

整体架构与读写分离链路示意：

![读写链路架构图](~/code/shop-web/docs/architecture.svg)

## 3. 回归验证清单

1. 连续 200 轮并发翻页回归：\`go test -run TestOrdersPagination -count=200 ./internal/orders\` 零失败。
2. 线上监控看板：\`https://metrics.example.com/shop-api/run-1020\`
3. 压测交互式分位曲线：\`~/code/shop-api/bench-pagination.html\`
`;
  const ordersListGo = `package orders

import (
\t"context"
\t"database/sql"
\t"fmt"
\t"time"
)

// Order is a single row in the customer order history page.
type Order struct {
\tID         int64     \`json:"id"\`
\tUserID     int64     \`json:"user_id"\`
\tStatus     string    \`json:"status"\`
\tTotalCents int64     \`json:"total_cents"\`
\tCreatedAt  time.Time \`json:"created_at"\`
}

const listSQL = \`
\tSELECT id, user_id, status, total_cents, created_at
\tFROM orders
\tWHERE user_id = $1
\tORDER BY created_at DESC, id DESC
\tLIMIT $2 OFFSET $3\`

// List returns one 1-indexed page of orders with deterministic tie-breaking.
func List(ctx context.Context, db *sql.DB, userID int64, page, size int) ([]Order, error) {
\tif page < 1 {
\t\tpage = 1
\t}
\tif size <= 0 || size > 100 {
\t\tsize = 20
\t}
\toffset := (page - 1) * size
\trows, err := db.QueryContext(ctx, listSQL, userID, size, offset)
\tif err != nil {
\t\treturn nil, fmt.Errorf("query orders page %d: %w", page, err)
\t}
\tdefer rows.Close()

\tvar out []Order
\tfor rows.Next() {
\t\tvar o Order
\t\tif err := rows.Scan(&o.ID, &o.UserID, &o.Status, &o.TotalCents, &o.CreatedAt); err != nil {
\t\t\treturn nil, err
\t\t}
\t\tout = append(out, o)
\t}
\treturn out, rows.Err()
}
`;

  const ordersBenchmarkCsv = [
    "route,scenario,v1_3_p50_ms,v1_3_p99_ms,v1_4_p50_ms,v1_4_p99_ms,throughput_gain,notes",
    "GET /api/orders,\"同秒多单翻页, 含状态过滤\",18.4,146.2,7.9,28.5,+118%,\"复合索引 (user_id, created_at DESC, id DESC)\"",
    "POST /api/coupons/check,\"空购物车 + \"\"历史券码\"\"校验\",11.2,84.0,6.1,19.4,+64%,补齐 SCHEMA_AND_ID 默认值兜底",
    "GET /api/catalog/home,首页首屏商品流,24.6,162.8,12.0,49.1,+92%,折叠区懒加载 + Redis 热键预热",
    "POST /api/checkout/quote,运费与预计送达试算,15.8,112.5,9.3,34.7,+57%,合并区域费率批量查询",
    "GET /api/orders/export,\"月度账单流式导出\n(>5 万行)\",42.0,310.0,29.5,118.0,+41%,游标分页流式写出",
    "GET /api/orders/:id,单笔订单详情,5.2,21.4,4.8,16.2,+18%,主键点查保持平稳",
  ].join("\n") + "\n";

  const demoOKRMd = [
    "# OKR — 活跃目标与关键推进项",
    "",
    "> 更新原则：统一滚动维护，里程碑完结先标 `[x]` 短留，夜间做梦再归档至 `memory/okr-done.md`。",
    "",
    "## O1 · 稳定性与首屏体验",
    "- `[~]` **v1.4 发布与分页修复**：游标复合键已定位，待开 PR 并跑通回归。",
    "- `[ ]` **补齐 Safari 键盘回归测试**：触发＝条件已就绪（视口高度补丁已合入 main）。",
    "- `[ ]` **前端脚本模块化拆分**：触发＝v1.4 稳定观察 24h 后启动。",
    "- `[x]` **订单接口 200 轮压测基线（11-28）**：P99 从 142ms 降至 89ms。",
    "",
    "## O2 · 工程运维与自动化",
    "- `[ ]` **清理孤立临时预览进程**：触发＝待确认是否保留异常退出日志目录。",
    "- `[ ]` **补充离线缓存冷启动基准**：触发＝IndexedDB 分片写入合入后。",
  ].join("\n") + "\n";

  const demoOKRDoneMd = [
    "# OKR — 已归档目标与里程碑",
    "",
    "## O0 · 构建与 CI 提速（已收官）",
    "- `[x]` **CI 依赖缓存升级**：构建耗时从 9 分钟降至 4 分钟。",
  ].join("\n") + "\n";

  const demoNotebook = () => {
    const today = new Date().toISOString().slice(0, 10);
    const okrFile = "~/.collie/router/memory/okr.md";
    const okrDoneFile = "~/.collie/router/memory/okr-done.md";
    const o1Items = [
      { id: "okr-1", objective: "O1 · 稳定性与首屏体验", title: "v1.4 发布与分页修复", detail: "游标复合键已定位，待开 PR 并跑通回归。", status: "doing", state: "doing", line: 6, file_path: okrFile },
      { id: "okr-2", objective: "O1 · 稳定性与首屏体验", title: "补齐 Safari 键盘回归测试", detail: "触发＝条件已就绪（视口高度补丁已合入 main）。", trigger: "条件已就绪", trigger_detail: "条件已就绪（视口高度补丁已合入 main）", status: "todo", state: "ready", line: 7, file_path: okrFile },
      { id: "okr-3", objective: "O1 · 稳定性与首屏体验", title: "前端脚本模块化拆分", detail: "触发＝v1.4 稳定观察 24h 后启动。", trigger: "v1.4 稳定观察 24h 后启动", trigger_detail: "v1.4 稳定观察 24h 后启动", status: "todo", state: "waiting", line: 8, file_path: okrFile },
      { id: "okr-4", objective: "O1 · 稳定性与首屏体验", title: "订单接口 200 轮压测基线（11-28）", detail: "P99 从 142ms 降至 89ms。", status: "done", state: "done", line: 9, file_path: okrFile },
    ];
    const o2Items = [
      { id: "okr-5", objective: "O2 · 工程运维与自动化", title: "清理孤立临时预览进程", detail: "触发＝待确认是否保留异常退出日志目录。", trigger: "待确认是否保留异常退出日志目录", trigger_detail: "待确认是否保留异常退出日志目录", status: "todo", state: "confirm", line: 12, file_path: okrFile },
      { id: "okr-6", objective: "O2 · 工程运维与自动化", title: "补充离线缓存冷启动基准", detail: "触发＝IndexedDB 分片写入合入后。", trigger: "IndexedDB 分片写入合入后", trigger_detail: "IndexedDB 分片写入合入后", status: "todo", state: "waiting", line: 13, file_path: okrFile },
    ];
    return {
      date: today,
      pinned_topics: [...pinnedTopics],
      tasks: [
        {
          id: "v1.4-release",
          kind: "task",
          title: "v1.4 发布与 /orders 分页修复",
          note: "fix-flaky-test 已定位，待开 PR",
          tone: "active",
          worker: "fix-flaky-test",
          workers: [{ name: "fix-flaky-test", label: "分页修复", status: "working" }],
          phases: [
            { text: "复现同秒订单游标抖动", status: "done" },
            { text: "补齐复合排序键与索引", status: "done" },
            { text: "跑通 200 轮并发压测回归", status: "doing" },
          ],
          progress_done: 2,
          progress_in_progress: 1,
          progress_total: 3,
          path: "tasks/v1.4-release.md",
          file_path: "~/.collie/router/memory/tasks/v1.4-release.md",
          updated_at: ago(14),
        },
        {
          id: "migrations-cleanup",
          kind: "task",
          title: "旧回滚脚本处理待拍板",
          note: "等待你确认归档或删除",
          tone: "attn",
          entry_id: entries[5]?.id || "",
          phases: [
            { text: "核对 v1.3 遗留迁移脚本清单", status: "doing" },
            { text: "归档或清理过期回滚文件", status: "todo" },
            { text: "复跑空库初始化检查", status: "todo" },
          ],
          progress_done: 0,
          progress_in_progress: 1,
          progress_total: 3,
          path: "tasks/migrations-cleanup.md",
          file_path: "~/.collie/router/memory/tasks/migrations-cleanup.md",
          updated_at: ago(60 * 26),
        },
        {
          id: "mobile-lcp",
          kind: "task",
          title: "手机端首屏 LCP 与资源瀑布图",
          note: "排在分页索引上线后启动",
          tone: "idle",
          phases: [
            { text: "采集首屏关键资源瀑布图", status: "done" },
            { text: "折叠区图片统一延迟加载", status: "todo" },
            { text: "复测 390px 弱网首屏耗时", status: "todo" },
            { text: "合并指标对比报告", status: "todo" },
          ],
          progress_done: 1,
          progress_total: 4,
          path: "tasks/mobile-lcp.md",
          file_path: "~/.collie/router/memory/tasks/mobile-lcp.md",
          updated_at: ago(60 * 74),
        },
        {
          id: "w:claude-1",
          kind: "ad_hoc",
          ad_hoc: true,
          title: "首页暗色模式切换与移动端顶部安全区适配排查",
          note: "claude-1 在 macbook 编写 Header 切换",
          tone: "active",
          worker: "claude-1",
          workers: [{ name: "claude-1", label: "首页暗色模式适配", status: "working" }],
          updated_at: ago(38),
        },
      ],
      plans: [o1Items[0], o1Items[1], o1Items[2], o2Items[0], o2Items[1], o1Items[3]],
      okr: {
        exists: true,
        path: "okr.md",
        file_path: okrFile,
        done_exists: true,
        done_path: "okr-done.md",
        done_file_path: okrDoneFile,
        title: "OKR — 活跃目标与关键推进项",
        objectives: [
          { id: "obj-1", title: "O1 · 稳定性与首屏体验", line: 5, items: o1Items },
          { id: "obj-2", title: "O2 · 工程运维与自动化", line: 11, items: o2Items },
        ],
        counts: { todo: 4, doing: 1, done: 1, ready: 1, total: 6 },
      },
      artifacts: [
        { path: "~/code/shop-api/bench-pagination.html", name: "bench-pagination.html", title: "200 轮分页压测对比", ext: "html", at: ago(2.5) },
        { path: "~/code/shop-api/docs/orders-benchmark.csv", name: "orders-benchmark.csv", title: "orders-benchmark.csv", ext: "csv", at: ago(2.5) },
        { path: "~/code/shop-api/docs/perf-audit-v1.4.md", name: "perf-audit-v1.4.md", title: "v1.4 压测与索引复盘", ext: "md", at: ago(2.5) },
      ],
      timers: timers.filter((t) => t.enabled).slice().sort((a, b) => new Date(a.next_run) - new Date(b.next_run)).map((t) => ({
        id: t.id, spec: t.spec, text: t.text, next_run: t.next_run,
      })),
    };
  };

  // ───────────────────────────── the API
  const json = (data, status = 200) => new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
  const demoUploads = new Map();
  let demoUploadSeq = 0;
  // Custom display names for the Devices page rename flow (key "" = the hub
  // itself). Mutated by the rename mock routes and reflected in /api/devices
  // and /api/state so the picker/sidebar sync exactly like the real hub.
  const deviceAliases = { "": "", macbook: "", iphone: "", chrome: "" };
  const demoNormalizeAlias = (raw) => String(raw || "").trim().slice(0, 40);
  const saveDemoUpload = (rawName, body) => {
    const clean = (rawName || "file.png").replace(/^.*[\\/]/, "") || "file.png";
    const blob = body instanceof Blob ? body : new Blob([body || ""]);
    const id = String(++demoUploadSeq).padStart(6, "0");
    const path = `/home/alex/.collie/uploads/demo/${id}-${clean}`;
    demoUploads.set(path, { blob, name: clean, size: blob.size || 0 });
    return { path, name: clean, size: blob.size || 0 };
  };
  const RealXHR = window.XMLHttpRequest;
  if (typeof RealXHR === "function") {
    window.XMLHttpRequest = function DemoXMLHttpRequest() {
      const inner = new RealXHR();
      let mockUrl = null;
      let timers = [];
      let aborted = false;
      const upload = { onprogress: null, onload: null };
      const xhr = {
        upload,
        readyState: 0,
        status: 0,
        statusText: "",
        responseText: "",
        withCredentials: false,
        onload: null,
        onerror: null,
        onabort: null,
        ontimeout: null,
        open(method, url, async = true) {
          const u = new URL(String(url || ""), location.href);
          const idx = u.pathname.indexOf("/api/");
          if (String(method || "").toUpperCase() === "POST" && idx >= 0 && u.pathname.slice(idx) === "/api/uploads") {
            mockUrl = u;
            xhr.readyState = 1;
            return;
          }
          mockUrl = null;
          inner.open(method, url, async);
        },
        setRequestHeader(k, v) { if (!mockUrl) inner.setRequestHeader(k, v); },
        abort() {
          if (!mockUrl) { inner.abort(); return; }
          aborted = true;
          timers.forEach((id) => clearTimeout(id));
          timers = [];
          xhr.readyState = 0;
          xhr.status = 0;
          xhr.onabort?.();
        },
        send(body) {
          if (!mockUrl) {
            inner.withCredentials = xhr.withCredentials;
            inner.onload = () => { xhr.readyState = inner.readyState; xhr.status = inner.status; xhr.statusText = inner.statusText; xhr.responseText = inner.responseText; xhr.onload?.(); };
            inner.onerror = () => xhr.onerror?.();
            inner.onabort = () => xhr.onabort?.();
            inner.ontimeout = () => xhr.ontimeout?.();
            inner.send(body);
            return;
          }
          const total = Math.max(1, body?.size || body?.byteLength || 1024);
          const steps = [[90, 0.28], [210, 0.66], [330, 1]];
          for (const [ms, frac] of steps) {
            timers.push(setTimeout(() => {
              if (aborted) return;
              const loaded = Math.round(total * frac);
              upload.onprogress?.({ lengthComputable: true, loaded, total });
              if (frac >= 1) upload.onload?.();
            }, ms));
          }
          timers.push(setTimeout(() => {
            if (aborted) return;
            const info = saveDemoUpload(mockUrl.searchParams.get("name"), body);
            xhr.readyState = 4;
            xhr.status = 200;
            xhr.statusText = "OK";
            xhr.responseText = JSON.stringify(info);
            xhr.onload?.();
          }, 440));
        },
      };
      return xhr;
    };
  }
  const realFetch = window.fetch.bind(window);
  window.fetch = async (input, init = {}) => {
    const u = new URL(typeof input === "string" ? input : input.url, location.href);
    const i = u.pathname.indexOf("/api/");
    if (i < 0) return realFetch(input, init);
    const p = u.pathname.slice(i), q = u.searchParams, method = (init.method || "GET").toUpperCase();
    let body = {};
    try { body = init.body ? JSON.parse(init.body) : {}; } catch {}
    await wait(60);
    let m;
    if (p === "/api/session") return json({ ok: true });
    if (p === "/api/state") return json(state());
    if (p === "/api/super") return json(sup());
    if (p === "/api/super/notebook") return json(demoNotebook());
    if (p === "/api/super/settings") {
      if (method === "POST") {
        if (body.settings) settings.settings = { ...settings.settings, ...body.settings };
        if (typeof body.auto_update === "boolean") settings.settings.auto_update = body.auto_update;
        if (typeof body.delegate_decision_enabled === "boolean") settings.settings.delegate_decision_enabled = body.delegate_decision_enabled;
        if (typeof body.delegate_decision_label === "string") settings.settings.delegate_decision_label = body.delegate_decision_label.trim().slice(0, 24);
        if (body.policies) settings.policies = body.policies;
        pushAll();
      }
      if (typeof settings.settings.auto_update !== "boolean") settings.settings.auto_update = true;
      if (typeof settings.settings.delegate_decision_enabled !== "boolean") settings.settings.delegate_decision_enabled = true;
      if (typeof settings.settings.delegate_decision_label !== "string") settings.settings.delegate_decision_label = "";
      return json(settings);
    }
    if (p === "/api/super/router/recover" && method === "POST") {
      if (body && body.restore_primary) {
        routerHandover = false;
        routerStatus = "idle";
        pushAll();
        return json({ ok: true, mode: "restart", kind: settings.settings.router_kind, model: settings.settings.router_model || "", label: settings.settings.router_kind, settings: settings.settings }, 202);
      }
      const ent = entries.find((e) => e.id === body.entry_id);
      const idx = Number(body.option_index);
      const opt = ent && Array.isArray(ent.switch_options) ? ent.switch_options[idx] : null;
      if (!ent || !opt) return json({ error: "quota switch options not found", code: "recover_failed" }, 400);
      settings.settings.router_kind = opt.kind || settings.settings.router_kind;
      settings.settings.router_model = opt.model || "";
      ent.pick = { state: "picked", text: opt.label, at: new Date().toISOString() };
      routerRun = routerSig(settings.settings);
      routerStatus = "idle";
      pushAll();
      return json({ ok: true, mode: "restart", kind: opt.kind, model: opt.model || "", label: opt.label, target: opt.label, requeued: 1, settings: settings.settings }, 202);
    }
    if (p === "/api/super/router/restart" && method === "POST") {
      if (body && body.handover) {
        if (routerHandover) {
          return json({ error: "a handover is already in progress", code: "handover_in_progress" }, 409);
        }
        if (routerStatus !== "idle" && routerStatus !== "done") {
          return json({ error: "collie is still answering; wait for the turn to finish", code: "router_busy" }, 409);
        }
        routerHandover = true;
        pushAll();
        setTimeout(() => {
          routerHandover = false;
          routerRun = routerSig(settings.settings);
          routerStatus = "idle";
          pushAll();
        }, 900);
        return json({ ok: true, mode: "handover", pct: 23 }, 202);
      }
      routerHandover = false;
      routerRun = routerSig(settings.settings);
      routerStatus = "idle";
      pushAll();
      return json({ ok: true, mode: "restart" }, 202);
    }
    if (p === "/api/super/seen") return json({ ok: true });
    if (p === "/api/super/typing") return json({ ok: true });
    if (p === "/api/chat/read" && method === "POST") {
      const idN = (id) => parseInt(String(id || "").replace(/^[a-z]+/i, ""), 10) || 0;
      const cand = String(body.entry_id || body.last_read_entry_id || "").trim();
      if (!/^e[0-9]+$/.test(cand) || idN(cand) <= 0) return json({ error: "invalid entry_id" }, 400);
      const changed = idN(cand) > idN(lastReadEntryId);
      if (changed) lastReadEntryId = cand;
      return json({ ok: true, last_read_entry_id: lastReadEntryId, changed });
    }
    if (p === "/api/chat/clap" && method === "POST") {
      const cand = String(body.entry_id || body.id || "").trim();
      if (!/^e[0-9]+$/.test(cand)) return json({ error: "invalid entry_id" }, 400);
      const hit = entries.find((e) => e.id === cand) || earlierEntries.find((e) => e.id === cand);
      if (!hit) return json({ error: "找不到这条消息" }, 404);
      if (hit.role !== "collie") return json({ error: "只能给 Collie 的回复点赞" }, 400);
      const cur = Math.max(0, Math.min(50, Math.floor(Number(hit.claps) || 0)));
      let next = cur;
      if (body.reset) next = 0;
      else if (typeof body.claps === "number") {
        if (body.claps < 0) return json({ error: "claps must be >= 0" }, 400);
        next = Math.max(0, Math.min(50, Math.floor(body.claps)));
      } else {
        const delta = typeof body.delta === "number" ? Math.trunc(body.delta) : 1;
        next = Math.max(0, Math.min(50, cur + delta));
      }
      const nextDownvoted = next > 0 ? false : !!hit.downvoted;
      const changed = next !== cur || nextDownvoted !== !!hit.downvoted;
      if (changed) {
        if (next > 0) hit.claps = next;
        else delete hit.claps;
        if (nextDownvoted) hit.downvoted = true;
        else delete hit.downvoted;
        pushAll();
      }
      return json({ ok: true, entry_id: cand, claps: next, max: 50, changed });
    }
    if (p === "/api/chat/downvote" && method === "POST") {
      const cand = String(body.entry_id || body.id || "").trim();
      if (!/^e[0-9]+$/.test(cand)) return json({ error: "invalid entry_id" }, 400);
      const hit = entries.find((e) => e.id === cand) || earlierEntries.find((e) => e.id === cand);
      if (!hit) return json({ error: "找不到这条消息" }, 404);
      if (hit.role !== "collie") return json({ error: "只能给 Collie 的回复点踩" }, 400);
      const cur = !!hit.downvoted;
      const curClaps = Math.max(0, Math.min(50, Math.floor(Number(hit.claps) || 0)));
      const next = typeof body.downvoted === "boolean" ? body.downvoted : !cur;
      const nextClaps = next ? 0 : curClaps;
      const changed = next !== cur || nextClaps !== curClaps;
      if (changed) {
        if (next) hit.downvoted = true;
        else delete hit.downvoted;
        if (nextClaps > 0) hit.claps = nextClaps;
        else delete hit.claps;
        pushAll();
      }
      return json({ ok: true, entry_id: cand, downvoted: next, claps: nextClaps, changed });
    }
    if (p === "/api/super/dismiss") {
      if (body.id) {
        const ent = entries.find((e) => e.id === body.id) || earlierEntries.find((e) => e.id === body.id);
        if (!ent || ent.options?.length || ent.check) dismissed.add(body.id);
        if (ent && ent.role === "collie" && ent.options?.length && (!ent.pick || ent.pick.state === "receded")) {
          ent.pick = { state: "dismissed", at: new Date().toISOString() };
        }
      }
      pushAll();
      return json({ ok: true });
    }
    if (p === "/api/super/dismiss-all") {
      const targets = Array.isArray(body.ids) && body.ids.length ? body.ids : computePending().map((x) => x.id);
      const done = [];
      const nowIso = new Date().toISOString();
      for (const id of targets) {
        if (!id) continue;
        let changed = false;
        const ent = entries.find((e) => e.id === id) || earlierEntries.find((e) => e.id === id);
        if ((!ent || ent.options?.length || ent.check) && !dismissed.has(id)) {
          dismissed.add(id);
          changed = true;
        }
        if (ent && ent.role === "collie" && ent.options?.length && (!ent.pick || ent.pick.state === "receded")) {
          ent.pick = { state: "dismissed", at: nowIso };
          changed = true;
        }
        if (changed) done.push(id);
      }
      pushAll();
      return json({ ok: true, dismissed: done, count: done.length });
    }
    if (p === "/api/super/apply-recommended") {
      const reqIds = Array.isArray(body.ids) && body.ids.length ? body.ids : null;
      const all = [...earlierEntries, ...entries];
      const targets = [];
      if (reqIds) {
        for (const id of reqIds) {
          const ent = all.find((e) => e.id === id);
          if (!ent || ent.role !== "collie" || !ent.reversible || !ent.options?.length) {
            return new Response(JSON.stringify({ error: "batch apply-recommended rejected: " + id }), { status: 400, headers: { "Content-Type": "application/json" } });
          }
          if (!dismissed.has(id) && (!ent.pick || ent.pick.state === "receded")) targets.push(ent);
        }
      } else {
        for (const item of computePending()) {
          if (item.kind !== "opt" || !item.reversible) continue;
          const ent = all.find((e) => e.id === item.id);
          if (ent && ent.reversible && ent.options?.length) targets.push(ent);
        }
      }
      const nowIso = new Date().toISOString();
      const applied = [];
      for (const ent of targets) {
        const opt = ent.options[0];
        ent.pick = { state: "picked", text: opt, at: nowIso };
        applied.push({ id: ent.id, option: opt });
      }
      pushAll();
      return json({ ok: true, applied, count: applied.length });
    }
    if (p === "/api/super/pin" || p === "/api/super/later") {
      const on = typeof body.pinned === "boolean" ? body.pinned : !!body.on;
      const idx = pinnedIds.indexOf(body.id);
      if (on && body.id && idx < 0) pinnedIds.push(body.id);
      else if (!on && idx >= 0) pinnedIds.splice(idx, 1);
      pushAll();
      return json({ ok: true, pinned: on, on });
    }
    if (p === "/api/super/topics/pin") {
      const on = typeof body.pinned === "boolean" ? body.pinned : !!body.on;
      const topic = String(body.topic || "").trim();
      if (!topic) return json({ error: "topic is required" }, 400);
      const norm = topic.toLowerCase();
      if (on) {
        const idx = pinnedTopics.findIndex((t) => String(t || "").trim().toLowerCase() === norm);
        if (idx < 0) pinnedTopics.push(topic);
      } else {
        for (let i = pinnedTopics.length - 1; i >= 0; i--) {
          if (String(pinnedTopics[i] || "").trim().toLowerCase() === norm) pinnedTopics.splice(i, 1);
        }
      }
      pushAll();
      return json({ ok: true, topic, pinned: on, pinned_topics: [...pinnedTopics] });
    }
    if (p === "/api/super/earlier") { // earlier history pages, anchor window, after pagination, + legacy `until`
      const idN = (id) => parseInt(String(id || "").replace(/^[a-z]+/i, ""), 10) || 0;
      const allPool = [...earlierEntries, ...entries];
      if (q.has("anchor")) {
        const anchorN = idN(q.get("anchor"));
        if (anchorN <= 0) return json({ error: "anchor?" }, 400);
        const win = Math.min(200, Math.max(1, parseInt(q.get("win") || "120", 10) || 120));
        const olderAll = allPool.filter((e) => idN(e.id) < anchorN);
        const newerAll = allPool.filter((e) => idN(e.id) >= anchorN);
        const hasOlder = olderAll.length > win;
        const olderSlice = hasOlder ? olderAll.slice(olderAll.length - win) : olderAll;
        const hasAnchor = newerAll.length > 0 && idN(newerAll[0].id) === anchorN;
        const wantNewer = hasAnchor ? win + 1 : win;
        const hasNewer = newerAll.length > wantNewer;
        const newerSlice = hasNewer ? newerAll.slice(0, wantNewer) : newerAll;
        const out = [...olderSlice, ...newerSlice];
        return json({
          entries: out,
          more: hasOlder,
          has_older: hasOlder,
          has_newer: hasNewer,
          oldest_id: out[0]?.id || "",
          newest_id: out[out.length - 1]?.id || "",
        });
      }
      if (q.has("after")) {
        const afterN = idN(q.get("after"));
        if (afterN <= 0) return json({ error: "after?" }, 400);
        const lim = Math.min(200, Math.max(1, parseInt(q.get("limit") || "80", 10) || 80));
        const pool = allPool.filter((e) => idN(e.id) > afterN);
        const hasNewer = pool.length > lim;
        const slice = hasNewer ? pool.slice(0, lim) : pool;
        return json({
          entries: slice,
          more: hasNewer,
          has_newer: hasNewer,
          oldest_id: slice[0]?.id || "",
          newest_id: slice[slice.length - 1]?.id || "",
        });
      }
      const beforeN = idN(q.get("before")), untilN = idN(q.get("until"));
      const pool = earlierEntries.filter((e) => idN(e.id) < beforeN);
      if (!pool.length) return json({ more: false, has_older: false, entries: [], oldest_id: "", newest_id: "" });
      const pageSize = Math.min(200, Math.max(1, parseInt(q.get("limit") || "4", 10) || 4));
      let slice;
      if (untilN > 0 && untilN < beforeN) {
        const idx = pool.findIndex((e) => idN(e.id) >= untilN);
        const start = idx < 0 ? 0 : Math.max(0, idx - 2);
        slice = pool.slice(start);
        return json({ more: start > 0, has_older: start > 0, entries: slice, oldest_id: slice[0]?.id || "", newest_id: slice[slice.length - 1]?.id || "" });
      }
      const start = Math.max(0, pool.length - pageSize);
      slice = pool.slice(start);
      return json({ more: start > 0, has_older: start > 0, entries: slice, oldest_id: slice[0]?.id || "", newest_id: slice[slice.length - 1]?.id || "" });
    }
    if (p === "/api/super/search") {
      const rawQ = (q.get("q") || "").trim();
      const lim = Math.min(50, Math.max(1, parseInt(q.get("limit") || "30", 10) || 30));
      if (!rawQ) return json({ query: "", results: [], total: 0, has_more: false });
      const terms = [...new Set(rawQ.toLowerCase().split(/\s+/).filter(Boolean))];
      const all = [...earlierEntries, ...entries].filter((e) => e.role === "user" || e.role === "collie");
      const cleanOne = (e, withLinks) => {
        let t = String(e.text || "").replace(/```[^\n`]*\n?([\s\S]*?)(?:```|$)/g, " $1 ");
        if (!withLinks) t = t.replace(/\[image:[^\]]+\]/g, " ").replace(/\[([^\]\n]+)\]\([^)\n]+\)/g, "$1");
        else t = t.replace(/\[([^\]\n]+)\]\(([^)\n]+)\)/g, "$1 ($2)") + (e.options?.length ? " " + e.options.join(" / ") : "");
        return t.split("\n").map((l) => l.replace(/^\s*(?:[#>*•]+|-\s)\s*/, "").replace(/\*\*|__|`/g, "").trim()).filter(Boolean).join(" ").replace(/\s+/g, " ").trim();
      };
      const snipOf = (text) => {
        const low = text.toLowerCase();
        for (const tm of terms) if (!low.includes(tm)) return null;
        const i0 = low.indexOf(terms[0]);
        if (text.length <= 140) return text;
        let s = Math.max(0, i0 - 36), end = Math.min(text.length, s + 140);
        s = Math.max(0, end - 140);
        return (s > 0 ? "…" : "") + text.slice(s, end).trim() + (end < text.length ? "…" : "");
      };
      const hits = [];
      for (const e of all) {
        const topicStr = String(e.topic || "").trim();
        const sn = snipOf(cleanOne(e, false)) ?? snipOf(cleanOne(e, true)) ?? (topicStr && snipOf(topicStr) !== null ? (cleanOne(e, false) || topicStr) : null);
        if (sn !== null) hits.push({ id: e.id, role: e.role, at: e.at, snippet: sn, ...(topicStr ? { topic: topicStr } : {}) });
      }
      hits.sort((a, b) => new Date(b.at) - new Date(a.at));
      return json({ query: rawQ, results: hits.slice(0, lim), total: hits.length, has_more: hits.length > lim });
    }
    if (p === "/api/super/lark") return json({ ready: true, who: "Alex" });
    if (p === "/api/super/integrations") {
      return json({
        integrations: [demoFeishu, demoGitHub, demoGitCLI],
        summary: sup().integrations_summary,
        hook_key: settings.hook_key,
        notify: {
          notify_webhook: settings.settings.notify_webhook || "",
          notify_lark: !!settings.settings.notify_lark,
          notify_level: settings.settings.notify_level || "quiet",
        },
      });
    }
    if (p === "/api/super/plugins" && method === "GET") {
      return json({
        plugins: demoPlugins.map(demoPluginView),
        errors: [],
        summary: sup().plugins_summary,
      });
    }
    if (p === "/api/super/plugins/install/preview" && method === "POST") {
      const src = String(body.source || "").trim();
      if (!src || /^(?:http:\/\/|file:\/\/|ext::|git:\/\/|-)/i.test(src)) {
        return json({ error: "unsupported or insecure source protocol" }, 400);
      }
      const slug = src.replace(/\.git$/i, "").split(/[\\/]/).filter(Boolean).pop() || "local-webhook-relay";
      const id = slug.toLowerCase().replace(/[^a-z0-9_-]/g, "-").replace(/^-+|-+$/g, "").slice(0, 32) || "local-plugin";
      const tok = "demo-pv-" + Math.random().toString(36).slice(2, 10);
      const item = {
        id,
        name: id.split(/[-_]/).map((w) => (w ? w[0].toUpperCase() + w.slice(1) : "")).join(" "),
        subtitle: "本地声明式插件",
        description: `从 ${src} 预检的声明式本地插件清单（演示模式）。`,
        kind: "service",
        version: "0.1.0",
        icon: "plug",
        target_dir: `~/.collie/plugins/${id}`,
        already_installed: demoPlugins.some((x) => x.id === id),
        manifest_sha256: "demo-sha256",
        commands: {
          status_cmd: [`~/.collie/plugins/${id}/bin/ctl`, "status", "--json"],
          start_cmd: [`~/.collie/plugins/${id}/bin/ctl`, "start"],
          stop_cmd: [`~/.collie/plugins/${id}/bin/ctl`, "stop"],
        },
        config_schema: [{ key: "endpoint", label: "服务地址", type: "string", default: "http://127.0.0.1:9440" }],
      };
      demoPluginPreviewMap.set(tok, { source: src, ref: body.ref || "", items: [item] });
      return json({
        preview_token: tok,
        source_type: /^https:\/\//i.test(src) ? "git_https" : /^(?:ssh:\/\/|git@)/i.test(src) ? "git_ssh" : "local",
        resolved_ref: body.ref || "main",
        commit: "local directory",
        plugins: [item],
      });
    }
    if (p === "/api/super/plugins/install" && method === "POST") {
      const pv = demoPluginPreviewMap.get(body.preview_token);
      if (!pv) return json({ error: "preview_token expired" }, 400);
      demoPluginPreviewMap.delete(body.preview_token);
      const sel = new Set(Array.isArray(body.selected_ids) && body.selected_ids.length ? body.selected_ids : pv.items.map((x) => x.id));
      const added = [];
      for (const item of pv.items) {
        if (!sel.has(item.id)) continue;
        const created = {
          id: item.id, name: item.name, subtitle: item.subtitle, description: item.description,
          kind: item.kind, version: item.version, icon: item.icon, enabled: false, state: "disabled",
          raw_state: "stopped", summary: "已安装 · 尚未启动", error: "",
          install_dir: item.target_dir, source: pv.source, manager: "local command",
          config_path: `${item.target_dir}/config.json`, log_source: `${item.target_dir}/plugin.log`,
          capabilities: { start: true, stop: true, restart: true, check: true, logs: true, config: true, update: true, uninstall: true, toggle: true },
          config_schema: item.config_schema, _config: { endpoint: "http://127.0.0.1:9440" }, _secretSet: {},
          _logs: [`${new Date().toISOString()} INFO installed ${item.id} v${item.version}`],
        };
        const idx = demoPlugins.findIndex((x) => x.id === item.id);
        if (idx >= 0) demoPlugins[idx] = created; else demoPlugins.push(created);
        added.push(demoPluginView(created));
      }
      pushAll();
      return json({ ok: true, plugins: added });
    }
    const plugActM = /^\/api\/super\/plugins\/([^/]+)\/action$/.exec(p);
    if (plugActM && method === "POST") {
      const pid = decodeURIComponent(plugActM[1]);
      const item = demoPlugins.find((x) => x.id === pid);
      if (!item) return json({ error: "unknown plugin" }, 404);
      const act = String(body.action || "");
      if (act === "stop") { item.enabled = false; item.state = "disabled"; item.summary = "已停止"; }
      else { item.enabled = true; item.state = "connected"; item.error = ""; item.summary = "运行正常（演示模式）"; }
      item._logs.push(`${new Date().toISOString()} INFO action=${act} ok`);
      pushAll();
      return json({ ok: true, plugin: demoPluginView(item), output: "ok" });
    }
    const plugAutoM = /^\/api\/super\/plugins\/([^/]+)\/autostart$/.exec(p);
    if (plugAutoM && method === "POST") {
      const pid = decodeURIComponent(plugAutoM[1]);
      const item = demoPlugins.find((x) => x.id === pid);
      if (!item) return json({ error: "unknown plugin" }, 404);
      item.auto_start = !!body.auto_start;
      pushAll();
      return json({ ok: true, plugin: demoPluginView(item) });
    }
    const plugCfgM = /^\/api\/super\/plugins\/([^/]+)\/config$/.exec(p);
    if (plugCfgM) {
      const pid = decodeURIComponent(plugCfgM[1]);
      const item = demoPlugins.find((x) => x.id === pid);
      if (!item) return json({ error: "unknown plugin" }, 404);
      if (method === "GET") {
        return json({ schema: item.config_schema || [], values: item._config || {}, secret_set: item._secretSet || {}, config_path: item.config_path });
      }
      if (method === "POST") {
        item._config = { ...(item._config || {}), ...(body.values || {}) };
        for (const k of body.clear_secrets || []) item._secretSet[k] = false;
        for (const [k, v] of Object.entries(body.secrets || {})) { if (String(v).trim()) item._secretSet[k] = true; }
        item._logs.push(`${new Date().toISOString()} INFO config saved · secrets=[REDACTED]`);
        return json({ ok: true, schema: item.config_schema || [], values: item._config, secret_set: item._secretSet, config_path: item.config_path, plugin: demoPluginView(item) });
      }
    }
    const plugLogsM = /^\/api\/super\/plugins\/([^/]+)\/logs$/.exec(p);
    if (plugLogsM && method === "GET") {
      const pid = decodeURIComponent(plugLogsM[1]);
      const item = demoPlugins.find((x) => x.id === pid);
      if (!item) return json({ error: "unknown plugin" }, 404);
      return json({ lines: item._logs || [], source: item.log_source || "stdout", truncated: false, updated_at: new Date().toISOString() });
    }
    if (p === "/api/super/plugins/update" && method === "POST") {
      if (body.dry_run || !body.preview_token) {
        const tok = "demo-batch-upd-" + Math.random().toString(36).slice(2, 10);
        const items = demoPlugins.map((it) => {
          if (it.update_available && it.latest_version) {
            return {
              id: it.id,
              name: it.name,
              kind: it.kind,
              status: "update_available",
              has_update: true,
              current_version: it.version,
              latest_version: it.latest_version,
              source: it.source,
              diff: {
                has_changes: true,
                requires_confirmation: false,
                changes: [],
              },
            };
          }
          return {
            id: it.id,
            name: it.name,
            kind: it.kind,
            status: "up_to_date",
            has_update: false,
            current_version: it.version,
            latest_version: it.version,
            source: it.source,
          };
        });
        const avail = items.filter((x) => x.status === "update_available").length;
        const up = items.filter((x) => x.status === "up_to_date").length;
        return json({
          dry_run: true,
          preview_token: avail > 0 ? tok : "",
          requires_confirmation: false,
          items,
          errors: [],
          summary: { total: items.length, update_available: avail, updated: 0, up_to_date: up, skipped: 0, failed: 0 },
        });
      }
      const sel = new Set(Array.isArray(body.selected_ids) && body.selected_ids.length ? body.selected_ids : demoPlugins.filter((x) => x.update_available).map((x) => x.id));
      let updated = 0, up = 0;
      const items = demoPlugins.map((it) => {
        if (it.update_available && sel.has(it.id)) {
          const prev = it.version;
          it.version = it.latest_version || it.version;
          it.update_available = false;
          updated++;
          return { id: it.id, name: it.name, kind: it.kind, status: "updated", current_version: prev, latest_version: it.version, plugin: demoPluginView(it) };
        }
        up++;
        return { id: it.id, name: it.name, kind: it.kind, status: "up_to_date", current_version: it.version, latest_version: it.version };
      });
      pushAll();
      return json({
        dry_run: false,
        items,
        errors: [],
        summary: { total: items.length, update_available: 0, updated, up_to_date: up, skipped: 0, failed: 0 },
      });
    }
    const plugUpdM = /^\/api\/super\/plugins\/([^/]+)\/update$/.exec(p);
    if (plugUpdM && method === "POST") {
      const pid = decodeURIComponent(plugUpdM[1]);
      const item = demoPlugins.find((x) => x.id === pid);
      if (!item) return json({ error: "unknown plugin" }, 404);
      if (body.dry_run || !body.preview_token) {
        return json({ has_update: false, current_version: item.version, latest_version: item.version });
      }
      return json({ has_update: false, current_version: item.version, latest_version: item.version, plugin: demoPluginView(item) });
    }
    const plugDelM = /^\/api\/super\/plugins\/([^/]+)$/.exec(p);
    if (plugDelM && method === "DELETE") {
      const pid = decodeURIComponent(plugDelM[1]);
      demoPlugins = demoPlugins.filter((x) => x.id !== pid);
      pushAll();
      return json({ ok: true, id: pid });
    }
    if (p === "/api/super/integrations/feishu" && method === "POST") {
      if (body.clear_secret) {
        demoFeishu.secret_set = false;
      } else if (body.secrets?.app_secret) {
        demoFeishu.secret_set = true;
      }
      if (body.config) {
        const oid = String(body.config.allow_open_id || "").trim();
        const rawFb = Array.isArray(body.config.feedback_chat_ids)
          ? body.config.feedback_chat_ids.join(", ")
          : String(body.config.feedback_chat_ids ?? body.config.feedback_chat_id ?? "").trim();
        const fbList = rawFb ? rawFb.split(/[\s,，;；]+/).map((s) => s.trim()).filter(Boolean) : [];
        demoFeishu.config = {
          ...demoFeishu.config,
          ...body.config,
          allow_open_id: oid,
          allow_open_ids: oid ? oid.split(/[,\s]+/).filter(Boolean) : [],
          feedback_chat_ids: fbList,
          feedback_chat_id: fbList.join(", "),
        };
      }
      demoFeishu.configured = !!(demoFeishu.config.app_id && demoFeishu.secret_set);
      if (typeof body.enabled === "boolean") demoFeishu.enabled = body.enabled && demoFeishu.configured;
      demoFeishu.health = !demoFeishu.configured
        ? { state: "unconfigured", today_count: 0 }
        : !demoFeishu.enabled
          ? { state: "disabled", today_count: demoFeishu.health.today_count || 0 }
          : { state: "connected", detail: "长连接在线", last_ok_at: new Date().toISOString(), last_active_at: new Date().toISOString(), today_count: demoFeishu.health.today_count || 0 };
      pushAll();
      return json({ integration: demoFeishu, summary: sup().integrations_summary });
    }
    if (p === "/api/super/integrations/feishu/test" && method === "POST") {
      return json({ ok: true, latency_ms: 42, message: "已连通（42ms），验证卡片已发至飞书（演示模式）" });
    }
    if (p === "/api/super/integrations/feishu/probe") {
      return json({ ready: true, open_id: "ou_demo9a2f7c10", who: "Alex" });
    }
    if (p === "/api/super/integrations/feishu/pair" && method === "POST") {
      demoFeishu.extra.pairing = { active: !body.cancel, remaining_sec: 120 };
      return json({ ok: true, active: !body.cancel, message: "请在 2 分钟内用飞书给机器人发任意一条私信（演示模式）" });
    }
    if (p === "/api/super/integrations/feishu/onboard") {
      if (method === "DELETE") {
        demoFeishuOnboard = null;
        return json({ ok: true, state: "idle" });
      }
      if (method === "POST") {
        const region = body.region === "intl" ? "intl" : "cn";
        const mode = body.mode === "existing" ? "existing" : "create";
        const clientId = mode === "existing" ? String(body.client_id || "").trim() : "";
        const host = region === "intl" ? "open.larksuite.com" : "open.feishu.cn";
        const presets = demoFeishu.extra.onboard_presets;
        const avatarId = presets.avatars.some((a) => a.id === body.avatar) ? body.avatar : presets.default_avatar;
        const botName = mode === "create" ? (String(body.name || "").trim() || presets.default_name) : "";
        const botDesc = mode === "create" ? (String(body.desc || "").trim() || presets.default_desc) : "";
        const qp = new URLSearchParams({ user_code: "DEMO-2026", from: "sdk", tp: "sdk", source: "go-sdk/collie" });
        if (mode === "create") {
          qp.set("createOnly", "true");
          qp.set("name", botName);
          qp.set("desc", botDesc);
          const ordered = [presets.avatars.find((a) => a.id === avatarId), ...presets.avatars.filter((a) => a.id !== avatarId)].filter(Boolean);
          for (const av of ordered) qp.append("avatar", av.url);
        } else if (clientId) {
          qp.set("clientID", clientId);
        }
        demoFeishuOnboard = {
          session_id: "demo-ob-" + (++seq),
          state: "waiting",
          mode,
          region,
          client_id: clientId,
          ...(mode === "create" ? { name: botName, desc: botDesc, avatar: avatarId } : {}),
          url: `https://${host}/page/launcher?${qp.toString()}`,
          user_code: "DEMO-2026",
          qr_data_url: "demo-qr.png",
          expire_in: 600,
          expiresAtMs: Date.now() + 600000,
        };
        return json({ ...demoFeishuOnboard, remaining_sec: 600 });
      }
      if (!demoFeishuOnboard) return json({ state: "idle" });
      const rem = Math.max(0, Math.ceil((demoFeishuOnboard.expiresAtMs - Date.now()) / 1000));
      return json({ ...demoFeishuOnboard, remaining_sec: rem });
    }
    const demoForgeMap = { github: demoGitHub, "git-cli": demoGitCLI };
    const forgeMatch = p.match(/^\/api\/super\/integrations\/(github|git-cli)(?:\/(test|probe|sample))?$/);
    if (forgeMatch) {
      const target = demoForgeMap[forgeMatch[1]];
      const sub = forgeMatch[2] || "";
      const isGH = forgeMatch[1] === "github";
      const demoSamples = isGH ? [
        { kind: "pr", repo: "example-dev/collie #214", tag: "PR 评审", title: "@octo 请求复核「补充 SQLite 持久去重索引与单测」", at: ago(6), action: "按当前模式：Collie 自动调研 PR 改动与评审意见并给拍板选项，严禁擅自评论或合并" },
        { kind: "ci", repo: "example-dev/collie", tag: "CI 失败", title: "Go Test (main) · failure", at: ago(22), action: "按当前模式：Collie 自动拉取失败日志定位原因，给修复拍板选项（不擅自修改远端）" },
        { kind: "issue", repo: "example-dev/shop-api #58", tag: "Issue 新评论", title: "分页最后一页有重复数据，建议统一按游标翻页", at: ago(54), action: "按当前模式：Collie 结合上下文调研并拟好建议选项，严禁擅自评论" },
      ] : [
        { kind: "mr", repo: "team-core/service-api !821", tag: "指派给我评审", title: "feat(dedup): 新增幂等去重表定时清理与并发单测", at: ago(8), action: "按当前模式：Collie 自动调研 MR 改动与评审意见并给拍板选项，严禁擅自评论或合并" },
        { kind: "mention", repo: "team-core/service-api !821", tag: "评论 @我", title: "@alex 去重保留周期设为 30 天会不会导致 WAL 膨胀？", at: ago(19), action: "按当前模式：Collie 结合上下文调研并拟好建议选项，严禁擅自评论" },
        { kind: "ci", repo: "team-core/service-api", tag: "流水线失败", title: "unit_test · step #4 静态检查未通过", at: ago(41), action: "按当前模式：Collie 自动拉取失败日志定位原因，给修复拍板选项（不擅自修改远端）" },
      ];
      if (sub === "probe") {
        return json({ ready: true, user: "alex", repos: isGH ? ["example-dev/collie", "example-dev/shop-api", "example-dev/herdr"] : ["team-core/service-api", "team-core/web-console"] });
      }
      if (sub === "sample") {
        return json({ ok: true, samples: demoSamples });
      }
      if (sub === "test") {
        return json({
          ok: true,
          latency_ms: isGH ? 128 : 164,
          message: isGH ? "已连通 @alex（128ms），试拉到最近 3 条动态（剩余额度 4982/5000）" : "已连通 @alex（164ms），试拉到最近 3 条动态",
          detail: { user: "alex", samples: demoSamples },
        });
      }
      if (method === "POST") {
        if (body.clear_secret) target.secret_set = false;
        else if (body.secrets?.pat) target.secret_set = true;
        if (body.config) target.config = { ...target.config, ...body.config };
        target.configured = body.config?.configured !== false;
        if (typeof body.enabled === "boolean") target.enabled = body.enabled && target.configured;
        target.health = !target.configured
          ? { state: "unconfigured", today_count: 0 }
          : !target.enabled
            ? { state: "disabled", today_count: target.health.today_count || 0 }
            : { state: "connected", detail: "已连通 · @alex", last_ok_at: new Date().toISOString(), last_active_at: new Date().toISOString(), today_count: target.health.today_count || 0 };
        pushAll();
        return json({ integration: target, summary: sup().integrations_summary });
      }
    }
    if (p === "/api/super/notify/test" && method === "POST") {
      return json({ ok: true, message: "测试提醒已发送（演示模式 HTTP 200）" });
    }
    if (p === "/api/identity" && method === "GET") {
      return json(demoIdentityView());
    }
    if (p === "/api/identity" && method === "POST") {
      if (body.reset === true) {
        demoIdentity.assistant_name = "";
        demoIdentity.assistant_avatar = "";
      }
      if (typeof body.assistant_name === "string") {
        const name = body.assistant_name.trim();
        const runes = Array.from(name).length;
        if (runes > demoIdentity.max_name_runes) {
          return json({ error: "assistant_name_invalid", message: "昵称过长", max: demoIdentity.max_name_runes }, 400);
        }
        demoIdentity.assistant_name = name;
      }
      if (typeof body.assistant_avatar === "string" && body.assistant_avatar !== "") {
        const av = body.assistant_avatar;
        const isData = demoAvatarDataRe.test(av);
        const isFixture = demoAvatarFixtureRe.test(av);
        if (!isData && !isFixture) {
          return json({ error: "assistant_avatar_invalid", message: "仅支持 PNG / JPEG / WebP 位图", max_bytes: demoIdentity.max_avatar_bytes }, 400);
        }
        if (isData) {
          const b64 = av.slice(av.indexOf(",") + 1);
          const decoded = Math.floor((b64.length * 3) / 4);
          if (decoded > demoIdentity.max_avatar_bytes) {
            return json({ error: "assistant_avatar_invalid", message: "头像超过 64KB", max_bytes: demoIdentity.max_avatar_bytes }, 400);
          }
        }
        demoIdentity.assistant_avatar = av;
      }
      demoIdentity.name = demoIdentity.assistant_name || demoIdentity.default_name;
      pushAll();
      return json(demoIdentityView());
    }
    if (p === "/api/super/peers" && method === "GET") {
      return json({
        hub_id: demoPeerHubID,
        hub_name: demoPeerHubName,
        hub_bio: demoPeerHubBio,
        hub_avatar: demoIdentity.assistant_avatar,
        enabled: demoPeersEnabled,
        addrs: ["http://192.168.1.20:7788", "http://100.64.0.18:7788"],
        peers: demoPeers,
        blocklist: demoPeerBlocklist,
        blocked_count: demoPeerBlocklist.length,
        summary: sup().peers_summary,
      });
    }
    if (p === "/api/super/peers/settings" && method === "POST") {
      if (typeof body.enabled === "boolean") demoPeersEnabled = body.enabled;
      if (typeof body.hub_name === "string" && body.hub_name.trim()) demoPeerHubName = body.hub_name.trim();
      if (typeof body.bio === "string") demoPeerHubBio = body.bio.trim().slice(0, 80);
      pushAll();
      return json({ ok: true, hub_name: demoPeerHubName, hub_bio: demoPeerHubBio, enabled: demoPeersEnabled, summary: sup().peers_summary });
    }
    if (p === "/api/super/peers/invite" && method === "POST") {
      const mode = body.mode || "advise";
      if (body.reset) demoPeerCardCode = "DEMO" + Math.random().toString(36).slice(2, 10) + Math.random().toString(36).slice(2, 12);
      const compact = { h: demoPeerHubID, n: demoPeerHubName, b: demoPeerHubBio, a: ["192.168.1.20:7788", "100.64.0.18:7788"], t: demoPeerCardCode };
      const bytes = new TextEncoder().encode(JSON.stringify(compact));
      let bin = "";
      bytes.forEach((b) => { bin += String.fromCharCode(b); });
      const b64 = btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
      const inv = "collie-peer://v2/" + b64;
      const joinUrl = "https://lihuanyu0w0.github.io/collie/join/#2." + b64;
      return json({ invite_code: inv, join_url: joinUrl, code: compact.t, hub_id: demoPeerHubID, hub_name: demoPeerHubName, hub_bio: demoPeerHubBio, mode, addrs: ["http://192.168.1.20:7788", "http://100.64.0.18:7788"], permanent: true });
    }
    if (p === "/api/super/peers/pair" && method === "POST") {
      const id = "peer-" + (demoPeers.length + 1);
      let parsedName = "";
      let parsedBio = "";
      let parsedHubId = "hub_demo_" + (demoPeers.length + 1);
      let parsedAddr = "http://192.168.1.88:7788";
      try {
        const raw = String(body.invite_code || "");
        const m = raw.match(/collie-peer:\/\/v2\/([A-Za-z0-9_-]+)/);
        if (m) {
          const b64 = m[1].replace(/-/g, "+").replace(/_/g, "/");
          const bin = atob(b64 + "=".repeat((4 - (b64.length % 4)) % 4));
          const bytes = new Uint8Array(bin.length);
          for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
          const obj = JSON.parse(new TextDecoder().decode(bytes));
          if (obj.n) parsedName = obj.n;
          if (obj.b) parsedBio = String(obj.b);
          if (obj.h) parsedHubId = obj.h;
          if (Array.isArray(obj.a) && obj.a[0]) parsedAddr = obj.a[0].includes("://") ? obj.a[0] : "http://" + obj.a[0];
        }
      } catch {}
      const np = { id, hub_id: parsedHubId, name: body.name || parsedName || (window.CollieI18n?.getLang?.() === "en" ? "New Pal" : "新狗友"), note: typeof body.note === "string" ? body.note : parsedBio, addrs: [parsedAddr], primary_addr: parsedAddr, mode: body.mode || "advise", status: "pending_outgoing", protocol_ver: 2, today_count: 0, created_at: new Date().toISOString(), updated_at: new Date().toISOString() };
      demoPeers.push(np);
      pushAll();
      return json({ ok: true, pending: true, peer: np });
    }
    const peerApproveM = /^\/api\/super\/peers\/([^/]+)\/approve$/.exec(p);
    if (peerApproveM && method === "POST") {
      const pid = decodeURIComponent(peerApproveM[1]);
      const target = demoPeers.find((x) => x.id === pid);
      if (!target) return json({ error: "not found" }, 404);
      if (body.mode) target.mode = body.mode;
      if (typeof body.name === "string" && body.name.trim()) target.name = body.name.trim();
      if (typeof body.note === "string") target.note = body.note.trim().slice(0, 120);
      target.status = "active";
      target.last_ok_at = new Date().toISOString();
      pushAll();
      return json({ ok: true, peer: target });
    }
    const peerRejectM = /^\/api\/super\/peers\/([^/]+)\/reject$/.exec(p);
    if (peerRejectM && method === "POST") {
      const pid = decodeURIComponent(peerRejectM[1]);
      const idx = demoPeers.findIndex((x) => x.id === pid);
      if (idx < 0) return json({ error: "not found" }, 404);
      const [rm] = demoPeers.splice(idx, 1);
      const block = !!body.block;
      if (block && rm) demoPeerBlocklist.push({ hub_id: rm.hub_id, name: rm.name, blocked_at: new Date().toISOString() });
      pushAll();
      return json({ ok: true, blocked: block });
    }
    const peerMsgsM = /^\/api\/super\/peers\/([^/]+)\/messages$/.exec(p);
    if (peerMsgsM && method === "GET") {
      const pid = decodeURIComponent(peerMsgsM[1]);
      const target = demoPeers.find((x) => x.id === pid) || null;
      const all = Array.isArray(demoPeerMessages[pid]) ? demoPeerMessages[pid] : [];
      const limit = Math.max(1, Math.min(200, Number(q.get("limit")) || 50));
      const before = String(q.get("before") || "").trim();
      const entryId = String(q.get("entry_id") || "").trim();
      const topicId = String(q.get("topic_id") || "").trim();
      let start = 0;
      if (before) {
        const bi = all.findIndex((m) => m.msg_id === before);
        start = bi >= 0 ? bi + 1 : all.length;
      }
      const slice = all.slice(start, start + limit);
      const hasMore = start + limit < all.length;
      let anchorMsgId = "";
      if (entryId) {
        const hit = all.find((m) => m.entry_id === entryId);
        if (hit) anchorMsgId = hit.msg_id;
      }
      if (!anchorMsgId && topicId) {
        const hit = all.find((m) => m.topic_id === topicId);
        if (hit) anchorMsgId = hit.msg_id;
      }
      return json({
        peer: target || undefined,
        messages: slice,
        total: all.length,
        has_more: hasMore,
        next_before: hasMore && slice.length ? slice[slice.length - 1].msg_id : "",
        anchor_msg_id: anchorMsgId,
      });
    }
    const peerPingM = /^\/api\/super\/peers\/([^/]+)\/ping$/.exec(p);
    if (peerPingM && method === "POST") {
      const pid = decodeURIComponent(peerPingM[1]);
      const target = demoPeers.find((x) => x.id === pid);
      return json({ ok: true, peer_id: pid, addr: target?.primary_addr || "http://192.168.1.42:7788", latency_ms: 12, remote_name: target?.name || "Sam 的 Collie", remote_version: "v0.3.11", protocol_ver: 1 });
    }
    const peerBlockDelM = /^\/api\/super\/peers\/blocklist\/([^/]+)$/.exec(p);
    if (peerBlockDelM && method === "DELETE") {
      const hid = decodeURIComponent(peerBlockDelM[1]);
      const idx = demoPeerBlocklist.findIndex((b) => b.hub_id === hid);
      if (idx >= 0) demoPeerBlocklist.splice(idx, 1);
      return json({ ok: true });
    }
    const peerOneM = /^\/api\/super\/peers\/([^/]+)$/.exec(p);
    if (peerOneM) {
      const pid = decodeURIComponent(peerOneM[1]);
      const idx = demoPeers.findIndex((x) => x.id === pid);
      if (idx < 0) return json({ error: "not found" }, 404);
      if (method === "PATCH") {
        if (body.mode) demoPeers[idx].mode = body.mode;
        if (body.status) demoPeers[idx].status = body.status;
        if (typeof body.name === "string" && body.name.trim()) demoPeers[idx].name = body.name.trim();
        if (typeof body.note === "string") demoPeers[idx].note = body.note.trim().slice(0, 120);
        pushAll();
        return json({ ok: true, peer: demoPeers[idx], blocked: false });
      }
      if (method === "DELETE") {
        const [rm] = demoPeers.splice(idx, 1);
        const block = q.get("block") === "1";
        if (block && rm) demoPeerBlocklist.push({ hub_id: rm.hub_id, name: rm.name, blocked_at: new Date().toISOString() });
        pushAll();
        return json({ ok: true, blocked: block });
      }
    }
    if (p === "/api/super/triggers") return json({ triggers, threads });
    if (p === "/api/super/subscribe" && method === "POST") {
      const th = threads.find((x) => x.id === body.thread);
      if (th && body.worker) {
        if (body.off) th.subscribers = (th.subscribers || []).filter((w) => w !== body.worker);
        else if (!(th.subscribers || []).includes(body.worker)) (th.subscribers ||= []).push(body.worker);
      }
      return json({ thread: body.thread, subscribers: th?.subscribers || [] });
    }
    if (p === "/api/super/timers") {
      if (method === "POST") timers.push({ id: "tm" + (++seq), spec: body.spec, text: body.text, target: body.target, enabled: true, next_run: later(60), owner: "you" });
      const active = timers.filter((t) => t.enabled);
      const ended = timers.filter((t) => !t.enabled);
      if (q.get("ended_only") === "1") {
        const off = Math.max(0, Number(q.get("ended_offset")) || 0);
        const lim = Math.max(1, Math.min(200, Number(q.get("ended_limit")) || 40));
        return json({ ended: ended.slice(off, off + lim), active_count: active.length, ended_count: ended.length, ended_offset: off, ended_limit: lim, ended_has_more: off + lim < ended.length });
      }
      if (q.has("ended_limit")) {
        const lim = Math.max(0, Math.min(200, Number(q.get("ended_limit")) || 0));
        return json({ timers: [...active, ...ended.slice(0, lim)], active_count: active.length, ended_count: ended.length, ended_has_more: lim < ended.length });
      }
      return json({ timers });
    }
    const delTimerM = /^\/api\/super\/timers\/([^/]+)\/delete$/.exec(p);
    if (delTimerM && method === "POST") {
      const idx = timers.findIndex((t) => t.id === delTimerM[1]);
      if (idx >= 0) timers.splice(idx, 1);
      return json({ ok: true });
    }
    if (p === "/api/super/memory/file") {
      const reqPath = q.get("path") || "";
      if (reqPath.startsWith("dreams/")) {
        const name = reqPath.slice("dreams/".length);
        const d = (memory.dreams || []).find((x) => x.name === name);
        return d ? json({ file: d }) : json({ error: "not found" }, 404);
      }
      const f = (memory.files || []).find((x) => x.name === reqPath);
      return f ? json({ file: f }) : json({ error: "not found" }, 404);
    }
    const demoMemInline = (s) => String(s || "").replace(/\[([^\]\n]+)\]\((?:[^()\n]|\([^()\n]*\))+\)/g, "$1").replace(/`|\*\*|__|~~/g, "").replace(/\s+/g, " ").trim();
    const demoMemTitle = (t) => {
      for (const raw of String(t || "").replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n").split("\n")) {
        const s = raw.trim();
        if (!s) continue;
        const m = /^#{1,2}[ \t]+(.+)$/.exec(s);
        return m ? demoMemInline(m[1].replace(/\s+#+\s*$/, "")) : "";
      }
      return "";
    };
    const demoMemPreview = (t) => {
      let stub = "";
      for (const raw of String(t || "").replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n").split("\n")) {
        const s = raw.trim();
        if (!s || /^#/.test(s) || /^[-*_]{3,}$/.test(s)) continue;
        const line = demoMemInline(s.replace(/^[>*\-+\s]+/, "").replace(/^\d+[.)]\s+/, "").replace(/^\[[ xX]\]\s*/, ""));
        if (!line) continue;
        if (/[:：]$/.test(line) && Array.from(line).length <= 24) { if (!stub) stub = line; continue; }
        return line;
      }
      return stub;
    };
    if (p === "/api/super/memory/done") {
      const done = (memory.files || []).filter((x) => x.name.startsWith("tasks/done/")).sort((a, b) => new Date(b.mod) - new Date(a.mod));
      const off = Math.max(0, Number(q.get("offset")) || 0);
      const lim = Math.max(1, Math.min(200, Number(q.get("limit")) || 60));
      const slice = done.slice(off, off + lim).map((f) => ({ name: f.name, text: "", title: demoMemTitle(f.text), preview: demoMemPreview(f.text), summary_only: true, size: f.size, mod: f.mod }));
      return json({ files: slice, total: done.length, offset: off, limit: lim, has_more: off + lim < done.length });
    }
    if (p === "/api/super/memory/search") {
      const terms = (q.get("q") || "").trim().toLowerCase().split(/\s+/).filter(Boolean);
      const lim = Math.max(1, Math.min(200, Number(q.get("limit")) || 60));
      const hitOf = (txt) => {
        const low = String(txt || "").toLowerCase();
        if (!terms.length || !terms.every((t) => low.includes(t))) return 0;
        return terms.reduce((s, t) => s + Math.max(1, low.split(t).length - 1), 0);
      };
      let totalHits = 0;
      const mFiles = (memory.files || []).filter((f) => { const h = hitOf(f.name + "\n" + f.text); if (h) totalHits += h; return h > 0; });
      const mDreams = (memory.dreams || []).filter((d) => { const h = hitOf("dreams/" + d.name + "\n" + d.text); if (h) totalHits += h; return h > 0; });
      return json({ query: q.get("q") || "", files: mFiles.slice(0, lim), dreams: mDreams.slice(0, lim), total_files: mFiles.length + mDreams.length, total_hits: totalHits, truncated: mFiles.length + mDreams.length > lim });
    }
    if (p === "/api/super/memory/task-state" && method === "POST") {
      const srcPath = String(body.path || "").trim();
      const target = String(body.state || "").trim().toLowerCase();
      const mActive = /^tasks\/([^/]+\.md)$/.exec(srcPath);
      const mDone = /^tasks\/done\/([^/]+\.md)$/.exec(srcPath);
      const base = (mActive && mActive[1]) || (mDone && mDone[1]) || "";
      if (!base || /^index\.md$/i.test(base) || (target !== "active" && target !== "done")) {
        return json({ error: "invalid task state request" }, 400);
      }
      const f = (memory.files || []).find((x) => x.name === srcPath);
      if (!f) return json({ error: "task file not found" }, 404);
      const curState = mDone ? "done" : "active";
      if (curState === target) {
        return json({ ok: true, from: srcPath, path: srcPath, state: target, changed: false, renamed: false });
      }
      const dstPrefix = target === "done" ? "tasks/done/" : "tasks/";
      const stem = base.replace(/\.md$/, "");
      let candBase = base;
      for (let n = 2; (memory.files || []).some((x) => x.name === dstPrefix + candBase); n++) {
        candBase = `${stem}-${n}.md`;
      }
      const dstPath = dstPrefix + candBase;
      f.name = dstPath;
      f.mod = new Date().toISOString();
      memory._demoVer = (Number(memory._demoVer) || 1) + 1;
      memory.up_front = memory.files.filter((x) => x.name === "instructions.md" || x.name === "notes/index.md" || /^tasks\/[^/]+\.md$/.test(x.name)).reduce((s, x) => s + x.size, 0);
      memory.loaded = memory.up_front + (memory.messages || 0);
      return json({ ok: true, from: srcPath, path: dstPath, state: target, changed: true, renamed: candBase !== base });
    }
    if (p === "/api/super/memory") {
      if (method === "POST" && body.path) {
        const f = memory.files.find((x) => x.name === body.path);
        if (f) { f.text = body.text; f.size = new Blob([body.text]).size; f.mod = new Date().toISOString(); }
        memory._demoVer = (Number(memory._demoVer) || 1) + 1;
        memory.up_front = memory.files.filter((x) => x.name === "instructions.md" || x.name === "notes/index.md" || /^tasks\/[^/]+\.md$/.test(x.name)).reduce((s, x) => s + x.size, 0);
        memory.messages = memory.files.filter((x) => x.name === "messages.md").reduce((s, x) => s + x.size, 0);
        memory.loaded = memory.up_front + memory.messages;
      }
      const demoVersion = "demo-v" + (Number(memory._demoVer) || 1);
      if (q.get("summary") === "1") {
        const includeDone = q.get("include_done") !== "0";
        const isUpFront = (n) => n === "instructions.md" || n === "notes/index.md" || n === "messages.md" || /^tasks\/[^/]+\.md$/.test(n);
        const doneCount = (memory.files || []).filter((f) => f.name.startsWith("tasks/done/")).length;
        const files = (memory.files || []).filter((f) => includeDone || !f.name.startsWith("tasks/done/")).map((f) => (
          isUpFront(f.name) || f.legacy ? { ...f, title: demoMemTitle(f.text) } : { name: f.name, text: "", title: demoMemTitle(f.text), preview: demoMemPreview(f.text), summary_only: true, size: f.size, mod: f.mod }
        ));
        const dreams = (memory.dreams || []).map((d, i) => (
          i === 0 ? d : { name: d.name, text: "", title: demoMemTitle(d.text), preview: demoMemPreview(d.text), summary_only: true, size: d.size, mod: d.mod }
        ));
        return json({ ...memory, files, dreams, done_count: doneCount, summary_mode: true, version: demoVersion });
      }
      return json({ ...memory, version: demoVersion });
    }
    if (p === "/api/memory/export" && method === "GET") {
      const enc = new TextEncoder();
      const crcTable = new Uint32Array(256);
      for (let n = 0; n < 256; n++) { let c = n; for (let k = 0; k < 8; k++) c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1); crcTable[n] = c >>> 0; }
      const crc32 = (u8) => { let c = 0xffffffff; for (let i = 0; i < u8.length; i++) c = crcTable[(c ^ u8[i]) & 0xff] ^ (c >>> 8); return (c ^ 0xffffffff) >>> 0; };
      const parts = [], central = [];
      let offset = 0;
      const mdFiles = memory.files.filter((f) => !f.legacy && /\.md$/.test(f.name));
      for (const f of mdFiles) {
        const nameB = enc.encode(f.name), dataB = enc.encode(f.text || ""), crc = crc32(dataB);
        const lh = new ArrayBuffer(30), lv = new DataView(lh);
        lv.setUint32(0, 0x04034b50, true); lv.setUint16(4, 20, true); lv.setUint16(6, 0x0800, true);
        lv.setUint32(14, crc, true); lv.setUint32(18, dataB.length, true); lv.setUint32(22, dataB.length, true); lv.setUint16(26, nameB.length, true);
        const ch = new ArrayBuffer(46), cv = new DataView(ch);
        cv.setUint32(0, 0x02014b50, true); cv.setUint16(4, 20, true); cv.setUint16(6, 20, true); cv.setUint16(8, 0x0800, true);
        cv.setUint32(16, crc, true); cv.setUint32(20, dataB.length, true); cv.setUint32(24, dataB.length, true); cv.setUint16(28, nameB.length, true); cv.setUint32(42, offset, true);
        parts.push(new Uint8Array(lh), nameB, dataB);
        central.push(new Uint8Array(ch), nameB);
        offset += 30 + nameB.length + dataB.length;
      }
      const cdSize = central.reduce((s, b) => s + b.length, 0);
      const eocd = new ArrayBuffer(22), ev = new DataView(eocd);
      ev.setUint32(0, 0x06054b50, true); ev.setUint16(8, mdFiles.length, true); ev.setUint16(10, mdFiles.length, true);
      ev.setUint32(12, cdSize, true); ev.setUint32(16, offset, true);
      const blob = new Blob([...parts, ...central, new Uint8Array(eocd)], { type: "application/zip" });
      const d = new Date(), pad = (n) => String(n).padStart(2, "0");
      const stamp = `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}`;
      return new Response(blob, {
        status: 200,
        headers: {
          "Content-Type": "application/zip",
          "Content-Disposition": `attachment; filename="collie-memory-${stamp}.zip"`,
          "X-Memory-Files": String(mdFiles.length),
        },
      });
    }
    if (p === "/api/memory/import" && method === "POST") {
      const mode = (q.get("mode") || (init.body instanceof FormData ? init.body.get("mode") : "") || "merge").toString();
      const file = init.body instanceof FormData ? init.body.get("file") : null;
      if (!file || typeof file.arrayBuffer !== "function") return json({ error: "请选择要导入的 .zip 文件" }, 400);
      const buf = new Uint8Array(await file.arrayBuffer());
      if (buf.length < 4 || buf[0] !== 0x50 || buf[1] !== 0x4b) return json({ error: "无效的 .zip 压缩包" }, 400);
      const d = new Date(), pad = (n) => String(n).padStart(2, "0");
      const stamp = `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}`;
      return json({ ok: true, mode: mode === "replace" ? "replace" : "merge", imported: memory.files.length, backup: `pre-import-${stamp}.zip` });
    }
    if (p === "/api/uploads" && method === "POST") {
      return json(saveDemoUpload(q.get("name"), init.body));
    }
    if (p === "/api/super/say") {
      const inPlace = !!body.in_place && !!body.re && !body.pick;
      return json({ ok: true, entry: collieSay(body.text || "", body.re, body.client_msg_id, !!body.pick, inPlace), ...(body.pick ? { picked: true } : {}), ...(inPlace ? { in_place: true } : {}) });
    }
    if (p === "/api/super/resend" && method === "POST") {
      return json({ ok: true, entry_id: body.entry_id || "", state: "queued" });
    }
    if (p === "/api/super/ask-reply" && method === "POST") {
      const id = String(body.entry_id || "");
      const ent = superEntries.find((e) => e && e.id === id);
      if (ent && ent.silent_ack) ent.silent_ack = false;
      return json({ ok: true, entry_id: id, state: "queued" });
    }
    if (p.startsWith("/api/super/worker/")) {
      const wn = decodeURIComponent(p.slice("/api/super/worker/".length));
      const wk = workers.find((x) => x.name === wn);
      if (!wk) return json({ error: "unknown worker" }, 404);
      const h = history.find((x) => (wk.session && x.session === wk.session) || x.name === wn) || null;
      return json({ worker: wk, ...(h ? { history: h } : {}) });
    }
    if (p === "/api/external") return json({ sessions: external });
    if (p === "/api/history") return json({ sessions: history });
    if (p === "/api/hubs") return json({ hubs: [] });
    if (p === "/api/version") return json({
      version: "v0.3.11", latest: "v0.3.11", outdated: null,
      auto_update: settings.settings.auto_update !== false,
      machines: machines.map((x) => ({ id: x.id, name: x.name, version: x.version, local: !!x.local, online: !!x.online, outdated: false })),
      ...(q.get("refresh") === "1" ? { check_status: "ok" } : {}),
    });
    if (p === "/api/update/cancel" && method === "POST") return json({ ok: true, canceled: true });
    if (p === "/api/local-app") return json({ url: "" });
    if (p === "/api/models") { const k = q.get("kind") === "antigravity" ? "agy" : q.get("kind"); return json(models[k] || { models: [], efforts: [] }); }
    if (p === "/api/agent-plugins") return json({ dir: "~/.collie/agents", plugins: [], errors: [] });
    if (p === "/api/quota") return json(demoQuota(q.get("machine") === "all"));
    if (p === "/api/quota/refresh" && method === "POST") {
      if (!demoQuotaLastManual || Date.now() - demoQuotaLastManual >= 30000) {
        demoQuotaUpdatedAt = new Date().toISOString();
        demoQuotaLastManual = Date.now();
      }
      const snap = demoQuota(q.get("machine") === "all");
      const sseSnap = demoQuota(false);
      for (const s of streams) { if (s.path === "/api/events") s.emit("quota", sseSnap); }
      return json(snap);
    }
    if (p === "/api/file") {
      const fp = q.get("path") || "", mach = q.get("machine") || "", dl = q.get("download") === "1";
      const dlHead = (name) => dl ? { "Content-Disposition": `attachment; filename="${name}"` } : {};
      if (demoUploads.has(fp)) {
        const up = demoUploads.get(fp);
        const isImg = /\.(png|jpe?g|gif|webp|bmp|svg|avif)$/i.test(up.name);
        const isVid = /\.(mp4|mov|webm|m4v)$/i.test(up.name);
        const as = q.get("as") || "";
        if (!dl && as === "video" && isVid) {
          const ext = (up.name.split(".").pop() || "").toLowerCase();
          const ct = ext === "mov" ? "video/quicktime" : ext === "webm" ? "video/webm" : "video/mp4";
          return new Response(up.blob, { headers: { "Content-Type": ct, "Accept-Ranges": "bytes", "X-File-Kind": "video", "X-File-Size": String(up.size), "X-File-Path": encodeURIComponent(fp) } });
        }
        return new Response(up.blob, { headers: { "X-File-Kind": dl ? "download" : (isImg ? "image" : "text"), "X-File-Size": String(up.size), "X-File-Path": encodeURIComponent(fp), ...dlHead(up.name) } });
      }
      const demoImgs = [
        [/a1b2c3-ci-failure\.png$/i, "../img/screen.png", ""],
        [/d4e5f6-query-plan\.png$/i, "../img/agent.png", ""],
        [/images\/0d3a9e5c71b2f4e8a6c1\.png$/i, "../img/hero-dark.png", "macbook"],
        [/preview-dark\.png$/i, "../img/hero-dark.png", "macbook"],
        [/preview-light\.png$/i, "../img/hero-light.png", "macbook"],
        [/architecture\.svg$/i, "../img/architecture-light.svg", "macbook"],
        [/uploads\/.*\.png$/i, "../img/hero-dark.png", ""],
      ];
      const hitImg = demoImgs.find(([re, , wantM]) => re.test(fp) && (!wantM || mach === wantM));
      if (hitImg) {
        const b = await (await realFetch(new URL(hitImg[1], location.href))).blob();
        return new Response(b, { headers: { "X-File-Kind": dl ? "download" : "image", "X-File-Size": String(b.size), "X-File-Path": encodeURIComponent(fp), ...dlHead(fp.split("/").pop() || "image.png") } });
      }
      if (/bench-pagination\.html$/i.test(fp)) {
        const html = await (await realFetch(new URL("bench-pagination.html", location.href))).text();
        const isHtml = !dl && q.get("as") === "html";
        return new Response(html, { headers: { "Content-Type": isHtml ? "text/html; charset=utf-8" : "application/octet-stream", "X-File-Kind": dl ? "download" : (isHtml ? "html" : "text"), "X-File-Size": String(new Blob([html]).size), "X-File-Path": encodeURIComponent("~/code/shop-api/bench-pagination.html"), ...dlHead("bench-pagination.html") } });
      }
      if (!mach && /orders-benchmark\.csv$/i.test(fp)) {
        return new Response(ordersBenchmarkCsv, { headers: { "X-File-Kind": dl ? "download" : "text", "X-File-Size": String(new Blob([ordersBenchmarkCsv]).size), "X-File-Path": encodeURIComponent("~/code/shop-api/docs/orders-benchmark.csv"), ...dlHead("orders-benchmark.csv") } });
      }
      if (!mach && /perf-audit-v1\.4\.md$/.test(fp)) {
        return new Response(perfAuditMd, { headers: { "X-File-Kind": dl ? "download" : "text", "X-File-Size": String(new Blob([perfAuditMd]).size), "X-File-Path": encodeURIComponent("~/code/shop-api/docs/perf-audit-v1.4.md"), ...dlHead("perf-audit-v1.4.md") } });
      }
      if (mach === "macbook" && /CHANGELOG\.md$/.test(fp)) {
        return new Response(changelog, { headers: { "X-File-Kind": dl ? "download" : "text", "X-File-Size": String(new Blob([changelog]).size), "X-File-Path": encodeURIComponent("~/code/shop-web/CHANGELOG.md"), ...dlHead("CHANGELOG.md") } });
      }
      if (!mach && /(?:internal\/orders\/)?list\.go$/.test(fp)) {
        return new Response(ordersListGo, { headers: { "X-File-Kind": dl ? "download" : "text", "X-File-Size": String(new Blob([ordersListGo]).size), "X-File-Path": encodeURIComponent("~/code/shop-api/internal/orders/list.go"), ...dlHead("list.go") } });
      }
      const memTaskM = /^(?:~|\/home\/alex)\/\.collie\/router\/memory\/(tasks\/[^/]+\.md|okr(?:-done)?\.md)$/.exec(fp);
      if (!mach && memTaskM) {
        if (memTaskM[1] === "okr.md" || memTaskM[1] === "okr-done.md") {
          const txt = memTaskM[1] === "okr.md" ? demoOKRMd : demoOKRDoneMd;
          return new Response(txt, { headers: { "X-File-Kind": dl ? "download" : "text", "X-File-Size": String(new Blob([txt]).size), "X-File-Path": encodeURIComponent("~/.collie/router/memory/" + memTaskM[1]), ...dlHead(memTaskM[1]) } });
        }
        const mf = (memory.files || []).find((x) => x.name === memTaskM[1]);
        if (mf) {
          const txt = mf.text || "";
          const name = memTaskM[1].split("/").pop() || "task.md";
          return new Response(txt, { headers: { "X-File-Kind": dl ? "download" : "text", "X-File-Size": String(new Blob([txt]).size), "X-File-Path": encodeURIComponent("~/.collie/router/memory/" + memTaskM[1]), ...dlHead(name) } });
        }
      }
      return json({ error: "找不到这个文件" }, 404);
    }
    if (p === "/api/dirs") {
      const mach = q.get("machine") || "";
      const isMac = mach === "macbook";
      const home = isMac ? "/Users/alex" : "/home/alex";
      const tree = isMac ? {
        "/Users/alex": ["agent-workspace", "code", "Desktop", "Documents", ".config"],
        "/Users/alex/agent-workspace": ["collie", "shop-web"],
        "/Users/alex/code": ["shop-web", "notes", "design-system", ".cache"],
        "/Users/alex/code/shop-web": ["src", "public", "tests"],
        "/Users/alex/code/notes": ["2026", "drafts"],
        "/Users/alex/code/design-system": ["tokens", "components"],
        "/Users/alex/.config": ["collie", "herdr"],
      } : {
        "/home/alex": ["agent-workspace", "code", "logs", ".collie", ".config"],
        "/home/alex/agent-workspace": ["collie", "shop-api", "bench"],
        "/home/alex/code": ["shop-api", "migrations", "scripts", ".git"],
        "/home/alex/code/shop-api": ["cmd", "internal", "docs"],
        "/home/alex/code/shop-api/internal": ["orders", "payments", "auth"],
        "/home/alex/code/shop-api/docs": ["rfcs", "runbooks"],
        "/home/alex/.collie": ["router", "transcripts"],
        "/home/alex/.config": ["herdr"],
      };
      const recent = isMac ? [
        { path: "/Users/alex", display: "~", label: "主目录" },
        { path: "/Users/alex/agent-workspace", display: "~/agent-workspace", label: "工作区" },
        { path: "/Users/alex/code/shop-web", display: "~/code/shop-web" },
        { path: "/Users/alex/code/notes", display: "~/code/notes" },
      ] : [
        { path: "/home/alex", display: "~", label: "主目录" },
        { path: "/home/alex/agent-workspace", display: "~/agent-workspace", label: "工作区" },
        { path: "/home/alex/code/shop-api", display: "~/code/shop-api" },
        { path: "/home/alex/code", display: "~/code" },
      ];
      const toDisp = (fp) => fp === home ? "~" : fp.startsWith(home + "/") ? "~" + fp.slice(home.length) : fp;
      const raw = (q.get("path") || "").trim();
      const hiddenParam = q.get("hidden") === "1";
      const trailingSlash = raw.endsWith("/");
      const norm = (s) => {
        const exp = !s || s === "~" ? home : s.startsWith("~/") ? home + "/" + s.slice(2) : s.startsWith("/") ? s : home + "/" + s;
        const parts = [];
        for (const seg of exp.split("/")) {
          if (!seg || seg === ".") continue;
          if (seg === "..") parts.pop(); else parts.push(seg);
        }
        return "/" + parts.join("/");
      };
      const target = norm(raw);
      const exists = Object.prototype.hasOwnProperty.call(tree, target);
      const parentOf = (fp) => fp === "/" ? "" : (fp.slice(0, fp.lastIndexOf("/")) || "/");
      let browse = target, prefix = "", wantHidden = hiddenParam || raw === "." || raw.endsWith("/.");
      if (!exists) {
        const par = parentOf(target);
        if (!trailingSlash && Object.prototype.hasOwnProperty.call(tree, par)) {
          browse = par;
          prefix = target.slice(target.lastIndexOf("/") + 1);
          if (prefix.startsWith(".")) wantHidden = true;
        } else {
          let anc = par;
          while (anc && !Object.prototype.hasOwnProperty.call(tree, anc)) anc = parentOf(anc);
          browse = anc || home;
        }
      }
      const dirs = (tree[browse] || [])
        .filter((d) => (wantHidden || !d.startsWith(".")) && (!prefix || d.toLowerCase().startsWith(prefix.toLowerCase())))
        .sort((a, b) => a.toLowerCase().localeCompare(b.toLowerCase()));
      const par = parentOf(browse);
      return json({
        machine: mach || undefined, home, path: target, display: toDisp(target),
        browse_path: browse, browse_display: toDisp(browse),
        parent: par, parent_display: par ? toDisp(par) : "",
        prefix, exists, hidden: wantHidden, dirs, recent,
        note: !exists && !dirs.length ? "路径暂不存在，仍可直接手输使用" : "",
      });
    }
    if (p === "/api/devices") return json({
      devices: [
        { id: "macbook", kind: "machine", name: "macbook", alias: deviceAliases.macbook || "", os: "darwin/arm64", online: true, home: "/Users/alex", version: "v0.3.11", agents: ["claude", "codex"], created_at: ago(60 * 24 * 3), last_seen: ago(0) },
        { id: "iphone", kind: "browser", name: "iPhone · Safari", alias: deviceAliases.iphone || "", current: false, created_at: ago(60 * 24 * 3), last_seen: ago(12) },
        { id: "chrome", kind: "browser", name: "Mac · Chrome", alias: deviceAliases.chrome || "", current: true, created_at: ago(60 * 24 * 2), last_seen: ago(0) },
      ],
      hub: { name: "devbox", alias: deviceAliases[""] || "", home: "/home/alex", herdr: true, version: "v0.3.11", agents: ["claude", "codex", "agy"] }, addresses: ["http://192.168.1.20:7788"], latest: "v0.3.11",
      auto_update: settings.settings.auto_update !== false,
    });
    if (p === "/api/machine/rename" && method === "POST") {
      const id = String(body.id || "");
      if (!Object.prototype.hasOwnProperty.call(deviceAliases, id)) return json({ error: "machine not found" }, 404);
      deviceAliases[id] = demoNormalizeAlias(body.alias);
      const m = machines.find((x) => x.id === id);
      if (m) m.alias = deviceAliases[id] || undefined;
      return json({ ok: true, id, alias: deviceAliases[id] });
    }
    if ((m = /^\/api\/devices\/([^/]+)\/rename$/.exec(p)) && method === "POST") {
      const id = decodeURIComponent(m[1]);
      if (!Object.prototype.hasOwnProperty.call(deviceAliases, id)) return json({ error: "not found" }, 404);
      deviceAliases[id] = demoNormalizeAlias(body.alias);
      return json({ ok: true, id, alias: deviceAliases[id] });
    }
    if (p === "/api/pair/new") return json({ code: "DEMO2026", expires: new Date(Date.now() + 600000).toISOString(), kind: body.kind });
    if ((m = /^\/api\/panes\/([^/]+)\/ask$/.exec(p))) { const id = decodeURIComponent(m[1]); return json(approvals[id] && agents.find((a) => a.pane_id === id)?.status === "blocked" ? { asking: true, approval: approvals[id] } : { asking: false }); }
    if ((m = /^\/api\/panes\/([^/]+)\/(keys|text)$/.exec(p))) {
      const id = decodeURIComponent(m[1]);
      if (approvals[id]) answerApproval(id); else if (m[2] === "text" && body.text) promptPane(id, body.text);
      return json({ ok: true });
    }
    if ((m = /^\/api\/agents\/([^/]+)\/prompt$/.exec(p))) {
      const t = decodeURIComponent(m[1]), id = agents.find((a) => a.pane_id === t || a.name === t)?.pane_id || t;
      promptPane(id, body.text || body.prompt || ""); return json({ ok: true });
    }
    if ((m = /^\/api\/panes\/([^/]+)\/(earlier|last)$/.exec(p))) return json({ messages: [], earlier: 0, text: "" });
    if (p === "/api/super/stop" && method === "POST") {
      const wn = String(body.worker || "").trim();
      const w = workers.find((x) => x.name === wn);
      if (w) {
        w.ended = true; w.stopped = true; w.status = "gone"; w.pane_id = ""; w.workspace_id = "";
      }
      for (let i = agents.length - 1; i >= 0; i--) {
        if (agents[i].name === wn) agents.splice(i, 1);
      }
      pushAll();
      return json({ ok: true });
    }
    if ((m = /^\/api\/workspaces\/([^/]+)\/close$/.exec(p)) && method === "POST") {
      const wid = decodeURIComponent(m[1]);
      for (let i = agents.length - 1; i >= 0; i--) {
        if (agents[i].workspace_id === wid) agents.splice(i, 1);
      }
      for (let i = shells.length - 1; i >= 0; i--) {
        if (shells[i].workspace_id === wid) shells.splice(i, 1);
      }
      pushAll();
      return json({ ok: true });
    }
    if (p === "/api/agents" && method === "POST") {
      const n = agents.length + 10, pane = `w${n}:p1${body.machine ? "@" + body.machine : ""}`;
      const kind = body.kind === "antigravity" ? "agy" : body.kind;
      agents.push(agent({ pane_id: pane, workspace_id: pane.split(":")[0], name: body.name || `${kind}-${n}`, kind, status: body.prompt ? "working" : "idle", cwd: (body.cwd || "~/code").replace(/^~/, body.machine ? "/Users/alex" : "/home/alex"), created_at: new Date().toISOString(), run: [body.model || "", body.effort || ""] }));
      chats[pane] = [];
      if (body.prompt) promptPane(pane, body.prompt); else pushAll();
      return json({ pane_id: pane, workspace_id: pane.split(":")[0] });
    }
    if (method === "POST") return json({ ok: true });
    return json({});
  };

  // The demo opens light unless this visitor picked a theme in 偏好设置.
  try { if (localStorage.getItem("collie.theme") === null) { localStorage.setItem("collie.theme", JSON.stringify("light")); document.documentElement.dataset.theme = "light"; } } catch {}

  // A demo has nothing to notify about: never ask for the permission.
  try { if (window.Notification) Object.defineProperty(Notification, "permission", { get: () => "denied" }); Notification.requestPermission = async () => "denied"; } catch {}

  // ───────────────────────────── a quiet badge: this is a demo
  if (!/[?&]clean\b/.test(location.search)) {
    addEventListener("DOMContentLoaded", () => {
      const b = document.createElement("a");
      b.href = "../"; b.className = "demo-badge";
      const syncDemoBadge = () => {
        b.textContent = window.CollieI18n ? window.CollieI18n.t("demo.badge", null, "演示 · 数据是虚构的 · 返回主页") : "演示 · 数据是虚构的 · 返回主页";
        document.title = window.CollieI18n ? window.CollieI18n.t("demo.title", null, "Collie 演示") : "Collie 演示";
      };
      syncDemoBadge();
      window.CollieI18n?.onChange?.(syncDemoBadge);
      document.body.append(b);
    });
  }
})();
