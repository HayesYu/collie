  // ───────────────────────────── worker timeline & CoT renderers
  function ensureTlState(el) {
    if (!el._tlState) {
      el._tlState = {
        openTurnIds: new Set(),
        closedTurnIds: new Set(),
        openEarlierIds: new Set(),
        openStepIds: new Set(),
        openGroupIds: new Set(),
        pinnedTurnIds: new Set(),
        activeTurnIds: new Set(),
        copyPayloads: new Map(),
        lazyTurns: new Map(),
        lazyEarlier: new Map(),
        prevStepCounts: new Map(),
        capStepFingerprints: new Map(),
      };
    }
    if (!el._tlState.capStepFingerprints) el._tlState.capStepFingerprints = new Map();
    return el._tlState;
  }
  function tlRawStepSig(item) {
    const m = item?.msg;
    if (!m) return "";
    if (m.step_id) return "sid:" + m.step_id;
    return `${m.kind || ""}|${m.started_at || 0}|${m.name || ""}|${String(m.text || m.input || "").slice(0, 48)}`;
  }
  function migrateTlStateOnPrepend(turns, st) {
    if (!st || !Array.isArray(turns)) return;
    const prevFp = st.capStepFingerprints;
    if (prevFp && prevFp.size > 0) {
      const curKeys = new Set();
      for (const t of turns) {
        if (t?.id) curKeys.add(t.id);
        for (const seg of t?.segments || []) {
          if (seg?.kind === "steps") curKeys.add(seg.segKey || t.id);
        }
      }
      const missingKeys = [];
      for (const k of prevFp.keys()) {
        if (curKeys.has(k)) continue;
        if (st.openTurnIds.has(k) || st.closedTurnIds.has(k) || st.pinnedTurnIds.has(k) || st.activeTurnIds.has(k)) {
          missingKeys.push(k);
        }
      }
      if (missingKeys.length) {
        const stepOwner = new Map();
        for (const t of turns) {
          for (const seg of t?.segments || []) {
            if (seg?.kind !== "steps" || !Array.isArray(seg.steps)) continue;
            const segKey = seg.segKey || t.id;
            const target = { segKey, turnId: t.id };
            for (const item of seg.steps) {
              const sSig = tlRawStepSig(item);
              if (sSig && !stepOwner.has(sSig)) stepOwner.set(sSig, target);
            }
          }
        }
        const moveSetKey = (set, from, to) => {
          if (set && from && to && from !== to && set.has(from)) {
            set.delete(from);
            set.add(to);
          }
        };
        for (const oldKey of missingKeys) {
          const fp = prevFp.get(oldKey);
          const match = (fp?.last && stepOwner.get(fp.last)) || (fp?.first && stepOwner.get(fp.first)) || null;
          if (!match) continue;
          moveSetKey(st.openTurnIds, oldKey, match.segKey);
          moveSetKey(st.closedTurnIds, oldKey, match.segKey);
          moveSetKey(st.pinnedTurnIds, oldKey, match.segKey);
          moveSetKey(st.activeTurnIds, oldKey, match.segKey);
          if (fp?.turnId && match.turnId && fp.turnId !== match.turnId) {
            moveSetKey(st.pinnedTurnIds, fp.turnId, match.turnId);
            moveSetKey(st.activeTurnIds, fp.turnId, match.turnId);
          }
          if (st.prevStepCounts?.has?.(oldKey) && !st.prevStepCounts.has(match.segKey)) {
            st.prevStepCounts.set(match.segKey, st.prevStepCounts.get(oldKey));
            st.prevStepCounts.delete(oldKey);
          }
        }
      }
    }
    const nextFp = new Map();
    for (const t of turns) {
      for (const seg of t?.segments || []) {
        if (seg?.kind !== "steps" || !Array.isArray(seg.steps) || !seg.steps.length) continue;
        const segKey = seg.segKey || t.id;
        nextFp.set(segKey, {
          turnId: t.id,
          first: tlRawStepSig(seg.steps[0]),
          last: tlRawStepSig(seg.steps[seg.steps.length - 1]),
        });
      }
    }
    st.capStepFingerprints = nextFp;
  }
  function resolveThreadLiveContext(el) {
    if (!el) return { isWorking: false, isLiveWorking: false, isWaiting: false, isRetrying: false, isEnded: false, liveTail: "" };
    if (el.id === "wd-thread") {
      const ctx = resolveWorkerContext();
      const activePane = ctx.liveAgent || (!ctx.past ? ctx.livePane : null);
      if (!activePane) {
        return { isWorking: false, isLiveWorking: false, isWaiting: false, isRetrying: false, isEnded: !isBootingAgentWorker(ctx), liveTail: "" };
      }
      if (ctx.supW?.ended) return { isWorking: false, isLiveWorking: false, isWaiting: false, isRetrying: false, isEnded: true, liveTail: "" };
      const st = resolveEffectiveWorkerStatus(ctx.supW, activePane);
      if (st === "gone" || st === "stopped") return { isWorking: false, isLiveWorking: false, isWaiting: false, isRetrying: false, isEnded: true, liveTail: "" };
      const isRetrying = st === "retrying" || wdLastLive?.status === "retrying";
      const liveStreamWorking = !isRetrying && wdLastLive?.status === "working";
      const isWorking = !isRetrying && (st === "working" || st === "starting" || liveStreamWorking);
      const isWaiting = !isWorking && !isRetrying && (st === "waiting" || wdLastLive?.status === "waiting");
      const liveTail = isWorking && liveStreamWorking ? String(wdLastLive.tail || "") : "";
      return { isWorking, isLiveWorking: isWorking, isWaiting, isRetrying, isEnded: false, liveTail };
    }
    if (el.id === "x-thread") {
      if (extCur?.startsWith("h:")) {
        return { isWorking: false, isLiveWorking: false, isWaiting: false, isRetrying: false, isEnded: true, liveTail: "" };
      }
      const ex = extCur ? ext.find((x) => x.id === extCur) : null;
      return { isWorking: false, isLiveWorking: false, isWaiting: false, isRetrying: false, isEnded: !ex || !ex.live, liveTail: "" };
    }
    if (el.id === "thread") {
      const curAgent = current ? find(current) : null;
      const curW = current ? findWorkerForPane(current, curAgent) : null;
      if (!curAgent || curW?.ended) return { isWorking: false, isLiveWorking: false, isWaiting: false, isRetrying: false, isEnded: true, liveTail: "" };
      const st = resolveEffectiveWorkerStatus(curW, curAgent);
      const isRetrying = st === "retrying" || lastLive?.status === "retrying";
      const liveStreamWorking = !isRetrying && lastLive?.status === "working";
      const isWorking = !isRetrying && (st === "working" || st === "starting" || liveStreamWorking);
      const isWaiting = !isWorking && !isRetrying && (st === "waiting" || lastLive?.status === "waiting");
      const liveTail = isWorking && liveStreamWorking ? String(lastLive.tail || "") : "";
      return { isWorking, isLiveWorking: isWorking, isWaiting, isRetrying, isEnded: false, liveTail };
    }
    return { isWorking: false, isLiveWorking: false, isWaiting: false, isRetrying: false, isEnded: false, liveTail: "" };
  }
  function syncTlTurnTransitions(turns, st) {
    const nextActive = new Set();
    for (const t of turns) {
      if (t.status === "active") nextActive.add(t.id);
      for (const seg of t.segments) {
        if (seg.kind !== "steps") continue;
        const key = seg.segKey || t.id;
        if (seg.status === "active") {
          nextActive.add(key);
        } else if (st.activeTurnIds.has(key) || (t.status === "done" && key === t.id && st.activeTurnIds.has(t.id))) {
          // Active -> Done transition: keep open silently if the user manually inspected it.
          if (st.pinnedTurnIds.has(key) || (t.status === "done" && key === t.id && st.pinnedTurnIds.has(t.id))) {
            st.openTurnIds.add(key);
            st.closedTurnIds.delete(key);
          } else {
            st.openTurnIds.delete(key);
          }
        }
      }
    }
    st.activeTurnIds = nextActive;
  }
  function tlTurnContentKey(turn) {
    if (!turn) return "";
    const u = turn.user?.msg;
    const uKey = u ? `u:${u.turn_id || ""}:${(u.text || "").length}:${String(u.text || "").slice(0, 64)}` : "";
    const raw = turn.rawItems || [];
    let rKey = "";
    for (let i = 0; i < raw.length; i++) {
      const m = raw[i]?.msg;
      if (!m) continue;
      rKey += `|${m.kind}:${m.turn_id || ""}:${m.step_id || ""}:${m.name || ""}:${(m.text || "").length}:${String(m.text || "").slice(0, 32)}:${(m.output || "").length}`;
    }
    return `${uKey}#${raw.length}#${tlHash32(rKey)}`;
  }
  function tlTurnDataSig(turn) {
    try {
      const segSig = (turn.segments || []).map((s) => `${s.kind}:${s.segKey || ""}:${s.status || ""}:${s.waiting ? "w" : ""}:${s.interrupted ? "i" : ""}:${s.steps ? s.steps.length : 1}`).join(",");
      const parts = [turn.id, turn.status, turn.isRetrying ? "r" : "", segSig, turn.user ? `${turn.user.index}:${turn.user.msg.text || ""}` : ""];
      for (const it of turn.rawItems) {
        const m = it.msg;
        parts.push(`${it.index}:${m.kind}:${m.phase || ""}:${m.status || ""}:${m.step_id || ""}:${m.name || ""}:${m.error ? 1 : 0}:${m.truncated ? 1 : 0}:${m.duration_ms || 0}:${(m.text || "").length}:${(m.input || "").length}:${(m.detail || "").length}:${(m.summary || "").length}:${(m.output || "").length}:${(m.diff || "").length}`);
      }
      return parts.join("|");
    } catch {
      return `${turn.id}:${turn.status}:${turn.rawItems.length}`;
    }
  }
  function tlInferCategory(name, isSubagent) {
    if (isSubagent) return "subagent";
    const low = String(name || "").trim().toLowerCase();
    if (!low) return "other";
    if (/(?:^|\.)(?:read|read_file|view_file|view_file_outline|view_code_item|cat|open_file|fs\.read)$/.test(low) || low === "read") return "read";
    if (/(?:^|\.)(?:grep|grep_search|glob|find_by_name|list_dir|search|ripgrep|workspace\.search|codebase_search)$/.test(low)) return "search";
    if (/(?:^|\.)(?:edit|edit_file|multi_replace_file_content|replace_file_content|write|write_file|write_to_file|apply_patch|notebookedit|fs\.patch|fs\.write)$/.test(low)) return "edit";
    if (/(?:^|\.)(?:bash|run_command|shell|local_shell_call|exec_command|command_status|send_command_input|terminal\.exec)$/.test(low) || low.includes("shell") || low.includes("exec") || low.includes("bash")) return "command";
    if (/(?:^|\.)(?:search_web|web_search|websearch|webfetch|web_fetch|read_url_content|fetch)$/.test(low) || low.includes("web")) return "web";
    if (SUBAGENT_TOOL_RE.test(low) || low === "swarm" || low === "send_message") return "subagent";
    return "other";
  }
  function tlVerbLabel(category, rawName) {
    if (category === "read") return tx("tl.verbRead", "读取");
    if (category === "search") return tx("tl.verbSearch", "搜索");
    if (category === "edit") return tx("tl.verbEdit", "修改");
    if (category === "command") return tx("tl.verbExec", "执行");
    if (category === "subagent") return tx("tl.verbSubagent", "子代理");
    if (category === "web") return tx("tl.verbWeb", "检索");
    return rawName || tx("tl.verbTool", "调用");
  }
  function tlFormatDurMs(ms) {
    const n = Number(ms);
    if (!Number.isFinite(n) || n < 50) return "";
    const sec = n / 1000;
    if (sec < 10) return sec.toFixed(1) + "s";
    const rounded = Math.round(sec);
    if (rounded < 60) return rounded + "s";
    const m = Math.floor(rounded / 60);
    const s = rounded % 60;
    return `${m}m ${s < 10 ? "0" : ""}${s}s`;
  }
  function tlFormatCompactDurMs(ms) { return tlFormatDurMs(ms); }
  function tlFormatRunningMs(ms) {
    const sec = Math.max(0.1, Number(ms) / 1000);
    if (sec < 60) return sec.toFixed(1) + "s";
    const m = Math.floor(sec / 60);
    const s = Math.floor(sec % 60);
    return `${m}m ${s < 10 ? "0" : ""}${s}s`;
  }
  function tlSummaryFromText(text) {
    const clean = String(text || "").replace(/\r\n/g, "\n").trim();
    if (!clean) return "";
    for (const raw of clean.split("\n")) {
      const l = raw.trim().replace(/^[#>*•\-]+\s*/, "").replace(/\*\*|__|`/g, "").replace(/\s+/g, " ").trim();
      if (!l) continue;
      return l.length > 72 ? l.slice(0, 71) + "…" : l;
    }
    return "";
  }
  function tlParseDiffStat(m, category) {
    if (m.diff_stat && (m.diff_stat.added > 0 || m.diff_stat.removed > 0)) {
      return { added: m.diff_stat.added | 0, removed: m.diff_stat.removed | 0 };
    }
    if (m.diff) {
      let added = 0, removed = 0;
      for (const line of String(m.diff).replace(/\r\n/g, "\n").split("\n")) {
        if (line.startsWith("+") && !line.startsWith("+++")) added++;
        else if (line.startsWith("-") && !line.startsWith("---")) removed++;
      }
      if (added || removed) return { added, removed };
    }
    if (category === "edit" && m.output) {
      const out = String(m.output).trim();
      const both = /^\+(\d+)\s+[−-](\d+)$/.exec(out);
      if (both) return { added: +both[1], removed: +both[2] };
      const addOnly = /^\+(\d+)$/.exec(out);
      if (addOnly) return { added: +addOnly[1], removed: 0 };
      const delOnly = /^[−-](\d+)$/.exec(out);
      if (delOnly) return { added: 0, removed: +delOnly[1] };
    }
    return null;
  }
  function tlParseUnifiedDiff(diffStr) {
    const lines = String(diffStr || "").replace(/\r\n/g, "\n").split("\n");
    const rows = [];
    let oldLn = 0, newLn = 0, hasHunk = false;
    for (const line of lines) {
      if (line.startsWith("--- ") || line.startsWith("+++ ")) continue;
      if (line.startsWith("@@")) {
        const m = /@@\s*-(\d+)(?:,\d+)?\s+\+(\d+)(?:,\d+)?\s*@@/.exec(line);
        if (m) {
          oldLn = parseInt(m[1], 10) || 1;
          newLn = parseInt(m[2], 10) || 1;
          hasHunk = true;
        }
        rows.push({ t: "hunk", ln: "", code: line });
        continue;
      }
      if (line.startsWith("+")) {
        rows.push({ t: "add", ln: hasHunk ? String(newLn++) : "", code: line.slice(1) });
      } else if (line.startsWith("-")) {
        rows.push({ t: "del", ln: hasHunk ? String(oldLn++) : "", code: line.slice(1) });
      } else if (line.length > 0 || rows.length > 0) {
        const text = line.startsWith(" ") ? line.slice(1) : line;
        rows.push({ t: "ctx", ln: hasHunk ? String(newLn) : "", code: text });
        if (hasHunk) { oldLn++; newLn++; }
      }
    }
    while (rows.length && rows[rows.length - 1].t === "ctx" && !rows[rows.length - 1].code) rows.pop();
    return rows;
  }
  function tlRenderDiffHtml(diffStr) {
    const rows = tlParseUnifiedDiff(diffStr);
    return `<div class="diff-lines">${rows.map((r) => {
      const cls = r.t === "add" ? "is-add" : r.t === "del" ? "is-del" : r.t === "hunk" ? "is-hunk" : "";
      const sign = r.t === "add" ? "+" : r.t === "del" ? "-" : " ";
      return `<div class="diff-row ${cls}"><span class="diff-ln">${esc(r.ln)}</span><span class="diff-sign">${sign}</span><span class="diff-code">${esc(r.code)}</span></div>`;
    }).join("")}</div>`;
  }
  function tlRenderCotProse(text) {
    const clean = String(text || "").replace(/\r\n/g, "\n").trim();
    if (!clean) return "";
    const fmtInline = (para) => {
      const codeTokens = [];
      let s = esc(para).replace(/`([^`\n]+)`/g, (_, c) => {
        const idx = codeTokens.push(`<code>${c}</code>`) - 1;
        return `\u0000C${idx}\u0000`;
      });
      s = s.replace(/\*\*([^\s*](?:[^*\n]*?[^\s*])?)\*\*/g, "<strong>$1</strong>");
      return s.replace(/\u0000C(\d+)\u0000/g, (_, idx) => codeTokens[+idx] || "");
    };
    return clean.split(/\n{2,}/).filter((p) => p.trim()).map((p) => `<p class="cot-prose">${fmtInline(p.trim())}</p>`).join("");
  }
  function tlChevronSvg() {
    return `<svg class="tl-chev" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 3.75L10.25 8 6 12.25"/></svg>`;
  }
  function tlThoughtIconSvg() {
    return `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 2.5L9.4 6.6 13.5 8 9.4 9.4 8 13.5 6.6 9.4 2.5 8 6.6 6.6Z"/></svg>`;
  }
  function tlDoneCheckSvg() {
    return `<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="5.5" opacity=".45"/><path d="M5.6 8.2l1.6 1.6 3.4-3.6"/></svg>`;
  }
  function tlRetryResumeIconSvg() {
    return `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M12.6 8a4.6 4.6 0 1 1-1.35-3.25"/><path d="M11.6 2.7v2.4h-2.4"/></svg>`;
  }
  function tlInterruptIconSvg() {
    return `<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="5.5" stroke-dasharray="24 6" opacity=".58"/><path d="M8 5.2v3.3"/><circle cx="8" cy="10.8" r=".75" fill="currentColor" stroke="none"/></svg>`;
  }
  function tlShortenPath(raw, cwd, home) {
    const s = String(raw || "").trim();
    if (!s) return "";
    const norm = (p) => String(p || "").trim().replace(/\\/g, "/").replace(/\/+$/, "");
    const cwdN = norm(cwd);
    const homeN = norm(home);
    const prefixes = [];
    if (cwdN) {
      prefixes.push(cwdN + "/");
      if (homeN && cwdN.startsWith(homeN + "/")) {
        prefixes.push("~/" + cwdN.slice(homeN.length + 1) + "/");
      }
      if (cwdN.startsWith("~/") && homeN) {
        prefixes.push(homeN + "/" + cwdN.slice(2) + "/");
      }
    }
    let out = s;
    for (const pre of prefixes) {
      if (!pre || pre === "/") continue;
      if (out.startsWith(pre)) {
        out = out.slice(pre.length);
        break;
      }
      if (out.includes(pre)) {
        out = out.split(pre).join("");
        break;
      }
    }
    const trimAbs = (token) => {
      const m = token.match(/^((?:~\/|\/)[^:\s]+)(:\d+(?:-\d+)?(?::\d+)?)?$/);
      if (!m) return token;
      const parts = m[1].replace(/^~\//, "").split("/").filter(Boolean);
      if (parts.length <= 2) return token;
      return parts.slice(-2).join("/") + (m[2] || "");
    };
    if (/^(?:~\/|\/)[^\s]+$/.test(out)) {
      return trimAbs(out);
    }
    return out.replace(/(?:^|\s)((?:~\/|\/)[^\s"'`]+)/g, (full, p) => full.slice(0, full.length - p.length) + trimAbs(p));
  }
  function tlShortenCommand(raw, cwd, home) {
    let out = String(raw || "").replace(/\s+/g, " ").trim();
    if (!out) return "";
    const norm = (p) => String(p || "").trim().replace(/\\/g, "/").replace(/\/+$/, "");
    const cwdN = norm(cwd);
    const homeN = norm(home);
    const cwdVariants = [];
    const addVariant = (v) => {
      if (v && v !== "/" && !cwdVariants.includes(v)) cwdVariants.push(v);
    };
    if (cwdN) {
      addVariant(cwdN);
      const dataHomeM = cwdN.match(/^\/data\d+(\/home\/.+)$/);
      if (dataHomeM) addVariant(dataHomeM[1]);
      if (homeN && cwdN.startsWith(homeN + "/")) addVariant("~/" + cwdN.slice(homeN.length + 1));
      if (cwdN.startsWith("~/") && homeN) addVariant(homeN + "/" + cwdN.slice(2));
    }
    const escRe = (x) => x.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    for (const v of cwdVariants) {
      const reV = escRe(v);
      out = out.replace(new RegExp(`^cd\\s+["']?${reV}["']?\\s*(?:&&|;)\\s*`), "");
      out = out.replace(new RegExp(`\\bgit\\s+-C\\s+["']?${reV}["']?\\s+`), "git ");
      out = out.split(v + "/").join("");
    }
    if (homeN && homeN !== "/") {
      out = out.split(homeN + "/").join("~/");
      const dataHomeH = homeN.match(/^\/data\d+(\/home\/[^/]+)$/);
      if (dataHomeH) out = out.split(dataHomeH[1] + "/").join("~/");
    }
    out = out.replace(/(^|[\s"'=])(\/(?:Users|home|data\d+|var|opt|mnt|Volumes)\/[^\s"'`|;&]+)/g, (full, pre, p) => {
      const parts = p.split("/").filter(Boolean);
      if (parts.length <= 2) return full;
      return pre + parts.slice(-2).join("/");
    });
    return out.replace(/\s+/g, " ").trim();
  }
  function tlShortenFileLabel(raw) {
    const s = String(raw || "").trim();
    if (!s) return "";
    const m = s.match(/^([^\s:]+)(:\d+(?:-\d+)?(?::\d+)?)?(.*)$/);
    if (!m) return s;
    const pathPart = m[1].replace(/\\/g, "/").replace(/\/+$/, "");
    const parts = pathPart.split("/").filter(Boolean);
    if (!parts.length) return s;
    const base = parts[parts.length - 1];
    const generic = /^(?:index|main|mod|init|lib|types|utils|config|readme|skill|agents|claude|package|makefile)(?:\.[^.]+)?$/i.test(base);
    const shortName = generic && parts.length >= 2 ? parts.slice(-2).join("/") : base;
    return shortName + (m[2] || "") + (m[3] || "");
  }
  function tlIsPlanToolName(name) {
    const nm = String(name || "").trim().toLowerCase();
    return nm === "update_steps" || nm === "todowrite" || nm === "todo_write" || nm === "update_plan";
  }
  function tlActiveLiveHeadline(steps) {
    if (!Array.isArray(steps) || !steps.length) return null;
    let pick = null;
    for (let i = steps.length - 1; i >= 0; i--) {
      if (steps[i].running && !tlIsPlanToolName(steps[i].rawName)) { pick = steps[i]; break; }
    }
    if (!pick) {
      for (let i = steps.length - 1; i >= 0; i--) {
        if (steps[i].running) { pick = steps[i]; break; }
      }
    }
    if (!pick) {
      for (let i = steps.length - 1; i >= 0; i--) {
        if (!tlIsPlanToolName(steps[i].rawName) && (steps[i].target || steps[i].cmd || steps[i].whisper)) {
          pick = steps[i];
          break;
        }
      }
    }
    if (!pick) pick = steps[steps.length - 1];
    const compact = (str, max = 96) => {
      const c = String(str || "").replace(/\s+/g, " ").trim();
      return c.length > max ? c.slice(0, max - 1) + "…" : c;
    };
    if (pick.kind === "thought") {
      const sum = compact(pick.target || pick.whisper || "", 80);
      if (!sum) return null;
      return { verb: tx("tl.liveThought", "思考"), target: sum, fullTitle: pick.target || sum, mono: false };
    }
    if (pick.kind === "tool") {
      if (tlIsPlanToolName(pick.rawName)) {
        const sum = compact(pick.target || pick.cmd || "", 72);
        return sum ? { verb: tx("tl.livePlan", "更新计划"), target: sum, fullTitle: pick.fullTarget || sum, mono: false } : null;
      }
      if (pick.category === "command") {
        const cmd = compact(pick.target || pick.cmd || pick.whisper || "", 96);
        if (!cmd) return null;
        return { verb: tx("tl.liveRun", "运行"), target: cmd, fullTitle: pick.fullTarget || pick.cmd || cmd, mono: true };
      }
      if (pick.category === "read") {
        const lbl = compact(tlShortenFileLabel(pick.target || pick.cmd || ""), 72);
        if (!lbl) return null;
        return { verb: tx("tl.liveRead", "读取"), target: lbl, fullTitle: pick.fullTarget || pick.target || lbl, mono: true };
      }
      if (pick.category === "edit") {
        const lbl = compact(tlShortenFileLabel(pick.target || pick.cmd || ""), 72);
        if (!lbl) return null;
        return { verb: tx("tl.liveEdit", "修改"), target: lbl, fullTitle: pick.fullTarget || pick.target || lbl, mono: true };
      }
      if (pick.category === "search") {
        const q = compact(pick.target || pick.cmd || "", 72);
        if (!q) return null;
        return { verb: tx("tl.liveSearch", "搜索"), target: q, fullTitle: pick.fullTarget || pick.target || q, mono: true };
      }
      if (pick.category === "web") {
        const q = compact(pick.target || pick.cmd || "", 72);
        if (!q) return null;
        return { verb: tx("tl.liveWeb", "检索"), target: q, fullTitle: pick.fullTarget || pick.target || q, mono: false };
      }
      if (pick.category === "subagent") {
        const q = compact(pick.target || pick.cmd || "", 72);
        if (!q) return null;
        return { verb: tx("tl.liveSubagent", "协同"), target: q, fullTitle: pick.fullTarget || pick.target || q, mono: false };
      }
      const other = compact(pick.target || pick.cmd || pick.rawName || "", 72);
      if (other) {
        return { verb: pick.verb || tx("tl.liveTool", "调用"), target: other, fullTitle: pick.fullTarget || other, mono: true };
      }
    }
    return null;
  }
  function buildTlStep(rawItem, turn, stepIdx, isLastInTurn, liveCtx, renderOpts, segActive = turn.status === "active", segWaiting = false) {
    const m = rawItem.msg;
    const stepId = m.step_id || `${turn.id}:s${stepIdx}:${m.kind}:${tlHash32((m.name || "") + "|" + (m.input || m.text || "").slice(0, 64))}`;
    if (rawItem.asNote) {
      const text = String(m.text || "");
      return {
        id: stepId,
        turnId: turn.id,
        kind: "note",
        verb: tx("tl.verbNote", "说明"),
        target: tlSummaryFromText(text),
        text,
      };
    }
    const isEnded = !!(liveCtx?.isEnded ?? renderOpts?.isEnded);
    if (m.kind === "thought") {
      const interrupted = m.status === "interrupted";
      const running = !isEnded && !interrupted && m.status === "running" && segActive;
      const summary = String(m.summary || "").trim() || tlSummaryFromText(m.text);
      const prose = String(m.text || "").trim();
      const startedAt = Number(m.started_at) || 0;
      const durationMs = Number(m.duration_ms) || 0;
      if (running) {
        renderOpts.hasRunningStep = true;
        if (startedAt > 0) renderOpts.hasTimedRunningStep = true;
      }
      return {
        id: stepId,
        turnId: turn.id,
        kind: "thought",
        running,
        interrupted,
        error: false,
        badge: interrupted ? { tone: "neutral", text: tx("tl.badgeInterrupted", "已中断") } : null,
        verb: running && !summary ? tx("tl.thinking", "思考中…") : tx("tl.verbThought", "思考"),
        target: summary,
        prose,
        truncated: !!m.truncated,
        startedAt,
        durationMs,
        whisper: running && isLastInTurn ? String(liveCtx?.liveTail || "").replace(/\s*\n+\s*/g, " · ").trim() : "",
        hasDetail: !!prose,
      };
    }
    const v = normalizeToolView(m);
    const category = m.category || tlInferCategory(v.name, v.isSubagent);
    const error = !!(v.error || m.status === "error");
    const interrupted = !error && (
      m.status === "interrupted" || m.status === "stopped" || m.status === "canceled" ||
      (isEnded && (m.status === "running" || (!v.output && !m.status && !m.diff)))
    );
    const running = !isEnded && !error && !interrupted && segActive && (m.status === "running" || (!segWaiting && !v.output && !m.status && !m.diff && isLastInTurn));
    const startedAt = Number(m.started_at) || 0;
    const durationMs = Number(m.duration_ms) || 0;
    if (running) {
      renderOpts.hasRunningStep = true;
      if (startedAt > 0) renderOpts.hasTimedRunningStep = true;
    }
    const diff = String(m.diff || "").trim();
    const diffStat = tlParseDiffStat(m, category);
    const verb = tlVerbLabel(category, v.name);
    const rawTarget = v.isSubagent
      ? [v.title, v.brief].filter(Boolean).join(" · ")
      : String(m.summary || v.summary || tlSummaryFromText(v.detail) || "").trim();
    const target = (category === "read" || category === "edit" || category === "search")
      ? tlShortenPath(rawTarget, renderOpts?.cwd, renderOpts?.home)
      : category === "command"
        ? tlShortenCommand(rawTarget, renderOpts?.cwd, renderOpts?.home)
        : rawTarget;
    let badge = null;
    if (error) {
      const isRace = /DATA RACE/i.test(v.output || "");
      badge = { tone: "err", text: isRace ? "DATA RACE" : tx("tl.badgeErr", "异常") };
    } else if (interrupted) {
      badge = { tone: "neutral", text: tx("tl.badgeInterrupted", "已中断") };
    } else if (!running && category === "command" && v.output && (/\bPASS\b|^ok\s+\S+/m.test(v.output) || /^ok\b/i.test(v.output.trim()))) {
      badge = { tone: "ok", text: tx("tl.badgePass", "通过") };
    } else if (v.isSubagent && v.typeTag) {
      badge = { tone: "neutral", text: v.typeTag };
    }
    const hasDetail = !!(diff || v.output || v.detail || (v.isSubagent && v.prompt));
    const whisper = running && isLastInTurn ? String(liveCtx?.liveTail || "").replace(/\s*\n+\s*/g, " · ").trim() : "";
    return {
      id: stepId,
      turnId: turn.id,
      kind: "tool",
      category,
      verb,
      target,
      fullTarget: rawTarget,
      rawName: v.name || m.name || "",
      cmd: v.isSubagent ? v.title : (v.summary || rawTarget),
      detail: v.detail,
      output: v.output,
      diff,
      diffStat,
      subagent: v.isSubagent ? v : null,
      badge,
      running,
      interrupted,
      error,
      startedAt,
      durationMs,
      whisper,
      hasDetail,
    };
  }
  function tlStepIconSvg(step) {
    if (step.kind === "thought") return `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 2.2L9.5 6.5 13.8 8 9.5 9.5 8 13.8 6.5 9.5 2.2 8 6.5 6.5z"/></svg>`;
    if (step.kind === "note") return `<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="2.8"/></svg>`;
    if (step.category === "read" || step.kind === "read-group") return `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M4 2.5h5.5L12.5 5.5v8h-8.5z"/><path d="M9.5 2.5v3h3"/></svg>`;
    if (step.category === "search" || step.category === "web") return `<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="4"/><path d="M10.2 10.2L13.5 13.5"/></svg>`;
    if (step.category === "edit") return `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M11.2 2.8l2 2L6 12H4v-2z"/></svg>`;
    return `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3 4.5l3.5 3.5L3 11.5M8 11.5h5"/></svg>`;
  }
  function tlPhasePhrase(latestStep) {
    if (!latestStep || latestStep.kind === "thought") return tx("tl.phaseThinking", "正在思考");
    if (latestStep.category === "read") return tx("tl.phaseRead", "正在查阅代码");
    if (latestStep.category === "search") return tx("tl.phaseSearch", "正在检索引用");
    if (latestStep.category === "edit") return tx("tl.phaseEdit", "正在修改文件");
    if (latestStep.category === "command") return tx("tl.phaseCommand", "正在运行校验");
    if (latestStep.category === "subagent") return tx("tl.phaseSubagent", "正在协同子任务");
    if (latestStep.category === "web") return tx("tl.phaseWeb", "正在查阅资料");
    return tx("tl.phaseWork", "正在推进");
  }
  function tlSemanticCounts(steps) {
    let inspect = 0, edits = 0, cmds = 0, subagents = 0, otherTools = 0, thoughts = 0, notes = 0;
    for (const s of steps) {
      if (s.kind === "thought") { thoughts++; continue; }
      if (s.kind === "note") { notes++; continue; }
      if (s.kind !== "tool") continue;
      if (s.category === "read" || s.category === "search" || s.category === "web") inspect++;
      else if (s.category === "edit") edits++;
      else if (s.category === "command") cmds++;
      else if (s.category === "subagent") subagents++;
      else otherTools++;
    }
    const parts = [];
    if (inspect > 0) parts.push(inspect === 1 ? tx("tl.countReadOne", "读 1 文件") : tx("tl.countRead", "读 {n} 文件", { n: inspect }));
    if (edits > 0) parts.push(edits === 1 ? tx("tl.countEditOne", "改 1 处") : tx("tl.countEdit", "改 {n} 处", { n: edits }));
    if (cmds > 0) parts.push(cmds === 1 ? tx("tl.countCmdOne", "运行 1 命令") : tx("tl.countCmd", "运行 {n} 命令", { n: cmds }));
    if (subagents > 0) parts.push(subagents === 1 ? tx("tl.countSubagentOne", "1 子任务") : tx("tl.countSubagent", "{n} 子任务", { n: subagents }));
    if (!parts.length && otherTools > 0) {
      parts.push(otherTools === 1 ? tx("tl.countToolOne", "调用 1 次工具") : tx("tl.countTool", "调用 {n} 次工具", { n: otherTools }));
    }
    if (!parts.length) {
      if (thoughts > 0) parts.push(tx("tl.countThoughtFallback", "分析上下文"));
      if (notes > 0) parts.push(notes === 1 ? tx("tl.countNoteOne", "1 条过程说明") : tx("tl.countNote", "{n} 条过程说明", { n: notes }));
    }
    const sep = curLang() === "en" ? ", " : "、";
    return parts.join(sep);
  }
  function tlGroupConsecutiveSteps(steps) {
    const out = [];
    let buf = [];
    const shortTarget = (s) => {
      const raw = String(s.target || s.cmd || "").trim();
      if (!raw) return s.rawName || "";
      const tok = raw.split(/\s+/)[0];
      const seg = tok.split("/").pop();
      return seg || raw.slice(0, 28);
    };
    const flush = () => {
      if (buf.length >= 2) {
        const rCount = buf.filter((x) => x.category === "read").length;
        const sCount = buf.filter((x) => x.category === "search").length;
        const verb = rCount && sCount
          ? tx("tl.readGroupBoth", "查阅 {r} 个文件并检索 {s} 次", { r: rCount, s: sCount })
          : rCount
            ? tx("tl.readGroupReads", "查阅了 {n} 个文件", { n: rCount })
            : tx("tl.readGroupSearches", "执行了 {n} 次检索", { n: sCount });
        const sep = curLang() === "en" ? ", " : "、";
        const names = buf.slice(0, 2).map(shortTarget).filter(Boolean);
        const target = names.join(sep) + (buf.length > 2 ? tx("tl.readGroupEtc", " 等") : "");
        const durMs = buf.reduce((acc, x) => acc + (x.durationMs > 0 ? x.durationMs : 0), 0);
        out.push({
          id: `grp:${buf[0].id}:${buf.length}`,
          turnId: buf[0].turnId,
          kind: "read-group",
          verb,
          target,
          items: buf.slice(),
          durationMs: durMs,
          hasDetail: true,
        });
      } else if (buf.length === 1) {
        out.push(buf[0]);
      }
      buf = [];
    };
    for (const s of steps) {
      if (s.kind === "tool" && !s.running && !s.error && !s.interrupted && (s.category === "read" || s.category === "search")) {
        buf.push(s);
      } else {
        flush();
        out.push(s);
      }
    }
    flush();
    return out;
  }
  function renderTlStep(step, tlState) {
    if (step.kind === "read-group") {
      const isOpen = tlState.openGroupIds?.has?.(step.id);
      const durStr = step.durationMs > 0 ? tlFormatDurMs(step.durationMs) : "";
      const rowsHtml = step.items.map((it) => {
        const itDur = it.durationMs > 0 ? tlFormatDurMs(it.durationMs) : "";
        return `<div class="read-group-item"><span class="read-group-path">${esc(it.verb)} ${esc(it.target || it.cmd || "")}</span>${itDur ? `<span class="read-group-meta">${esc(itDur)}</span>` : ""}</div>`;
      }).join("");
      return `<div class="tl-step is-read-group${isOpen ? " is-group-open" : ""}" data-group-id="${esc(step.id)}">`
        + `<button type="button" class="tl-group-btn" data-toggle-read-group="${esc(step.id)}" aria-expanded="${isOpen ? "true" : "false"}">`
        + `<span class="tl-node" aria-hidden="true"><span class="tl-dot"></span></span>`
        + `<span class="tl-main"><span class="tl-line"><span class="tl-verb">${esc(step.verb)}</span>${step.target ? `<span class="tl-target">${esc(step.target)}</span>` : ""}${durStr ? `<span class="tl-dur">${esc(durStr)}</span>` : ""}${tlChevronSvg()}</span></span>`
        + `</button>`
        + `<div class="tl-det-shell"><div class="tl-det-clip"><div class="tl-detail"><div class="read-group-list">${rowsHtml}</div></div></div></div>`
        + `</div>`;
    }
    if (step.kind === "note") {
      return `<div class="tl-step is-static is-note" data-step-id="${esc(step.id)}">`
        + `<div class="tl-step-row">`
        + `<span class="tl-node" aria-hidden="true"><span class="tl-dot"></span></span>`
        + `<div class="tl-main"><div class="tl-note-text">${md(step.text)}</div></div>`
        + `</div></div>`;
    }
    const isThought = step.kind === "thought";
    const isRunning = !!step.running;
    const kindCls = isThought ? " is-thought" : " is-tool";
    const runCls = isRunning ? " is-running" : "";
    const errCls = step.error ? " is-error" : "";

    let nodeHtml = `<span class="tl-dot"></span>`;
    if (isRunning) {
      nodeHtml = `<span class="tl-node-live"><span class="tl-node-core"></span></span>`;
    } else if (isThought) {
      nodeHtml = `<span class="tl-thought-ico">${tlThoughtIconSvg()}</span>`;
    }

    const targetCls = isThought || step.category === "subagent" ? "tl-target" : "tl-target is-mono";
    let badgeHtml = "";
    if (step.diffStat) {
      const parts = [];
      if (step.diffStat.added > 0) parts.push(`<span class="diff-add">+${step.diffStat.added}</span>`);
      if (step.diffStat.removed > 0) parts.push(`<span class="diff-del">-${step.diffStat.removed}</span>`);
      if (parts.length) badgeHtml = `<span class="tl-badge is-diff">${parts.join("")}</span>`;
    } else if (step.badge) {
      const toneCls = step.badge.tone === "ok" ? " is-ok" : step.badge.tone === "err" ? " is-err" : "";
      badgeHtml = `<span class="tl-badge${toneCls}">${esc(step.badge.text)}</span>`;
    }

    let durHtml = "";
    if (isRunning && step.startedAt > 0) {
      const elapsed = Math.max(100, Date.now() - step.startedAt);
      durHtml = `<span class="tl-dur" data-dur-for="${esc(step.id)}" data-started-at="${step.startedAt}">${esc(tlFormatRunningMs(elapsed))}</span>`;
    } else if (step.durationMs > 0) {
      const formattedDur = tlFormatDurMs(step.durationMs);
      if (formattedDur) durHtml = `<span class="tl-dur">${esc(formattedDur)}</span>`;
    }

    const whisperHtml = isRunning
      ? `<div class="tl-whisper${isThought ? "" : " is-mono"}"${step.whisper ? "" : " hidden"}>${esc(step.whisper)}</div>`
      : "";

    if (!step.hasDetail) {
      return `<div class="tl-step is-static${kindCls}${runCls}${errCls}" data-step-id="${esc(step.id)}">`
        + `<div class="tl-step-row">`
        + `<span class="tl-node" aria-hidden="true">${nodeHtml}</span>`
        + `<div class="tl-main"><div class="tl-line">`
        + `<span class="tl-verb">${esc(step.verb)}</span>`
        + (step.target ? `<span class="${targetCls}"${step.fullTarget && step.fullTarget !== step.target ? ` title="${esc(step.fullTarget)}"` : ""}>${esc(step.target)}</span>` : "")
        + badgeHtml + durHtml
        + `</div>${whisperHtml}</div>`
        + `</div></div>`;
    }

    const isOpen = tlState.openStepIds.has(step.id);
    let detailHtml = "";
    if (isThought) {
      const truncHtml = step.truncated
        ? `<div class="cot-trunc">${esc(tx("tl.cotTruncated", "思考过程较长，此处已截断展示"))}</div>`
        : "";
      detailHtml = `<div class="tl-detail"><div class="cot-box">${tlRenderCotProse(step.prose)}${truncHtml}</div></div>`;
    } else {
      const copyPayload = step.diff || step.output || step.detail || step.subagent?.prompt || step.cmd || "";
      if (copyPayload) tlState.copyPayloads.set(step.id, copyPayload);
      let bodyHtml = "";
      if (step.diff) {
        bodyHtml = tlRenderDiffHtml(step.diff);
      } else if (step.subagent) {
        const sub = step.subagent;
        bodyHtml = (sub.prompt ? `<div class="tool-panel-sec"><div class="tool-panel-sec-h"><span>${esc(tx("detail.toolPrompt", "任务指令"))}</span></div><pre class="tl-pre is-prose">${esc(sub.prompt)}</pre></div>` : "")
          + (sub.output ? `<div class="tool-panel-sec"><div class="tool-panel-sec-h"><span>${esc(tx("detail.toolResult", "返回结果"))}</span>${sub.subId ? `<span>${esc(sub.subId.slice(0, 8))}</span>` : ""}</div><pre class="tl-pre is-wrap">${esc(sub.output)}</pre></div>` : "");
      } else if (step.detail) {
        bodyHtml = `<div class="tool-panel-sec"><div class="tool-panel-sec-h"><span>${esc(tx("detail.toolArgs", "参数"))}</span></div><pre class="tl-pre is-wrap">${esc(step.detail)}</pre></div>`
          + (step.output ? `<div class="tool-panel-sec"><div class="tool-panel-sec-h"><span>${esc(tx("detail.toolOutput", "输出"))}</span></div><pre class="tl-pre is-wrap">${esc(step.output)}</pre></div>` : "");
      } else if (step.output) {
        bodyHtml = `<pre class="tl-pre is-wrap">${esc(step.output)}</pre>`;
      }
      const headCmd = step.cmd || step.target || step.rawName;
      detailHtml = `<div class="tl-detail"><div class="tool-panel${step.error ? " is-err" : ""}">`
        + `<div class="tool-panel-head">`
        + `<span class="tool-panel-cmd" title="${esc(headCmd)}">${esc(headCmd)}</span>`
        + `<span class="tool-panel-meta">`
        + (step.rawName ? `<span>${esc(step.rawName)}</span>` : "")
        + (copyPayload ? `<button type="button" class="copy-mini" data-copy-step="${esc(step.id)}">${esc(tx("common.copy", "复制"))}</button>` : "")
        + `</span></div>${bodyHtml}</div></div>`;
    }

    return `<div class="tl-step${kindCls}${runCls}${errCls}" data-step-id="${esc(step.id)}">`
      + `<details class="tl-step-det${isOpen ? " is-restored-open" : ""}" data-det-step="${esc(step.id)}" data-step-turn="${esc(step.turnId)}"${isOpen ? " open" : ""}>`
      + `<summary class="tl-step-sum">`
      + `<span class="tl-node" aria-hidden="true">${nodeHtml}</span>`
      + `<div class="tl-main"><div class="tl-line">`
      + `<span class="tl-verb">${esc(step.verb)}</span>`
      + (step.target ? `<span class="${targetCls}"${step.fullTarget && step.fullTarget !== step.target ? ` title="${esc(step.fullTarget)}"` : ""}>${esc(step.target)}</span>` : "")
      + badgeHtml + durHtml + tlChevronSvg()
      + `</div>${whisperHtml}</div>`
      + `</summary><div class="tl-det-shell"><div class="tl-det-clip">${detailHtml}</div></div></details></div>`;
  }
  function renderTurnTimelineSegment(turn, steps, segKey, tlState, foldEnabled, segStatus = turn.status, anchorKey = "", segWaiting = false, segInterrupted = false) {
    if (!steps.length) return "";
    const errCount = steps.filter((s) => s.error).length;
    const sumDurMs = steps.reduce((acc, s) => acc + (s.durationMs > 0 ? s.durationMs : 0), 0);
    const countsText = tlSemanticCounts(steps);
    const warnHtml = errCount
      ? `<span class="tl-done-warn">· ${esc(errCount === 1 ? tx("tl.errOne", "1 处异常") : tx("tl.errCount", "{n} 处异常", { n: errCount }))}</span>`
      : "";

    if (segStatus === "done") {
      const isInterrupted = !!segInterrupted;
      const hasAnyProse = turn.replies.length > 0 || (turn.segments || []).some((s) => s.kind === "interim") || steps.some((s) => s.kind === "note");
      let isOpen = false;
      if (tlState.openTurnIds.has(segKey)) isOpen = true;
      else if (tlState.closedTurnIds.has(segKey)) isOpen = false;
      else if (!foldEnabled) isOpen = true;
      else if (!isInterrupted && turn.status === "done" && !hasAnyProse && turn.asks.length === 0 && turn.isLastTurn) isOpen = true;

      const durStr = tlFormatDurMs(sumDurMs);
      let summaryText = "";
      if (isInterrupted) {
        if (durStr) summaryText = tx("tl.doneSummaryInterruptedWithDur", "思考 {dur} · 已中断", { dur: durStr });
        else if (countsText) summaryText = tx("tl.doneSummaryInterruptedWithCounts", "{counts} · 已中断", { counts: countsText });
        else summaryText = tx("tl.doneInterrupted", "已中断");
      } else if (durStr && countsText) {
        summaryText = tx("tl.doneSummaryWithDur", "思考 {dur} · {counts}", { dur: durStr, counts: countsText });
      } else if (durStr) {
        summaryText = tx("tl.doneSummaryDurOnly", "思考 {dur}", { dur: durStr });
      } else if (countsText) {
        summaryText = tx("tl.doneSummaryCountsOnly", "{counts}", { counts: countsText });
      } else {
        summaryText = steps.length === 1 ? tx("tl.doneStepOne", "执行 1 步") : tx("tl.doneStepsOnly", "执行 {n} 步", { n: steps.length });
      }

      let railInnerHtml = "";
      let lazyAttr = "";
      if (isOpen) {
        tlState.lazyTurns.delete(segKey);
        const grouped = tlGroupConsecutiveSteps(steps);
        railInnerHtml = grouped.map((s) => renderTlStep(s, tlState)).join("");
      } else {
        tlState.lazyTurns.set(segKey, steps);
        lazyAttr = ` data-lazy-turn="${esc(segKey)}"`;
      }
      tlState.prevStepCounts?.delete?.(segKey);

      const capIconHtml = isInterrupted ? tlInterruptIconSvg() : tlDoneCheckSvg();
      const anchorAttr = anchorKey ? ` data-anchor-key="${esc(anchorKey)}"` : "";
      return `<div class="tl-capsule is-done${isInterrupted ? " is-interrupted" : ""}${isOpen ? " is-expanded" : ""}" data-capsule="${esc(segKey)}" data-seg-key="cap:${esc(segKey)}"${anchorAttr}>`
        + `<button type="button" class="tl-cap-head" data-toggle-capsule="${esc(segKey)}" aria-expanded="${isOpen ? "true" : "false"}" title="${esc(summaryText)}">`
        + `<span class="tl-cap-ico" aria-hidden="true">${capIconHtml}</span>`
        + `<span class="tl-cap-main"><span class="tl-cap-summary" title="${esc(summaryText)}">${esc(summaryText)}</span>${warnHtml}</span>`
        + `<span class="tl-cap-right">${tlChevronSvg()}</span>`
        + `</button>`
        + `<div class="tl-ticker-shell" aria-hidden="true"><div class="tl-ticker-clip"><div class="tl-ticker-viewport"></div></div></div>`
        + `<div class="tl-rail-shell"${isOpen ? "" : " inert"}><div class="tl-rail-clip"><div class="tl-rail-inner tl-rail"${lazyAttr}>${railInnerHtml}</div></div></div>`
        + `</div>`;
    }

    const isExpanded = segWaiting
      ? !tlState.closedTurnIds.has(segKey)
      : (tlState.openTurnIds.has(segKey) || (!foldEnabled && !tlState.closedTurnIds.has(segKey)));
    const latest = steps[steps.length - 1];
    const hasRunning = steps.some((s) => s.running);
    const liveHead = (!segWaiting || hasRunning) ? tlActiveLiveHeadline(steps) : null;
    const phasePhrase = liveHead
      ? liveHead.verb
      : (segWaiting ? tx("tl.phaseWaiting", "等待后台任务") : tlPhasePhrase(latest));
    let liveSummaryHtml = "";
    if (liveHead) {
      liveSummaryHtml = `<span class="tl-cap-summary is-live-target${liveHead.mono ? " is-mono" : ""}"${liveHead.fullTitle ? ` title="${esc(liveHead.fullTitle)}"` : ""}>${esc(liveHead.target)}</span>`;
    } else if (segWaiting) {
      const waitDur = tlFormatDurMs(sumDurMs);
      const waitMeta = [waitDur ? tx("tl.doneSummaryDurOnly", "思考 {dur}", { dur: waitDur }) : "", countsText].filter(Boolean).join(" · ");
      liveSummaryHtml = waitMeta ? `<span class="tl-cap-summary" title="${esc(waitMeta)}">· ${esc(waitMeta)}</span>` : "";
    } else if (countsText) {
      liveSummaryHtml = `<span class="tl-cap-summary">· ${esc(countsText)}</span>`;
    }
    const prevCount = tlState.prevStepCounts?.get?.(segKey) || 0;
    const enteringNew = prevCount > 0 && steps.length > prevCount;
    tlState.prevStepCounts?.set?.(segKey, steps.length);

    let turnStartedAt = 0;
    for (let i = 0; i < steps.length; i++) {
      if (steps[i].startedAt > 0 && (!turnStartedAt || steps[i].startedAt < turnStartedAt)) {
        turnStartedAt = steps[i].startedAt;
      }
    }
    let durHtml = "";
    if (turnStartedAt > 0 && (!segWaiting || hasRunning)) {
      const elapsed = Math.max(100, Date.now() - turnStartedAt);
      durHtml = `<span class="tl-cap-dur" data-dur-for="${esc(segKey)}" data-started-at="${turnStartedAt}">${esc(tlFormatRunningMs(elapsed))}</span>`;
    } else if (sumDurMs > 0 && !(segWaiting && !hasRunning)) {
      const ds = tlFormatDurMs(sumDurMs);
      if (ds) durHtml = `<span class="tl-cap-dur">${esc(ds)}</span>`;
    }

    // Build readable micro-viewport rows: guarantee every row has a verb or summary
    // (fallback to whisper/cmd/detail/rawName) and skip empty rows so bare icon rows never render.
    const tickerCandidates = [];
    for (const s of steps) {
      const tkVerb = String(s.verb || "").trim();
      let tkTarget = String(
        s.target || s.whisper || s.cmd || (s.text ? tlSummaryFromText(s.text) : "") || (s.detail ? tlSummaryFromText(s.detail) : "") || ""
      ).trim();
      if (!tkTarget && s.rawName && s.rawName !== tkVerb) {
        tkTarget = String(s.rawName).trim();
      }
      if (!tkVerb && !tkTarget) continue;
      if (s.kind === "note" && !tkTarget) continue;
      tickerCandidates.push({ s, tkVerb, tkTarget });
    }
    const recent3 = tickerCandidates.slice(-3);
    const tickerRows = recent3.map(({ s, tkVerb, tkTarget }, idx) => {
      const age = recent3.length - 1 - idx;
      const enterCls = enteringNew && age === 0 ? " is-entering" : "";
      const monoCls = (s.kind === "thought" || s.kind === "note") ? "" : " is-mono";
      return `<div class="tl-ticker-row age-${age}${enterCls}" data-step-id="${esc(s.id)}">`
        + `<span class="tk-ico" aria-hidden="true">${tlStepIconSvg(s)}</span>`
        + (tkVerb ? `<span class="tk-verb">${esc(tkVerb)}</span>` : "")
        + (tkTarget ? `<span class="tk-target${monoCls}">${esc(tkTarget)}</span>` : "")
        + `</div>`;
    }).join("");

    const grouped = tlGroupConsecutiveSteps(steps);
    const railInnerHtml = grouped.map((s) => renderTlStep(s, tlState)).join("");

    const headTitle = liveHead?.fullTitle || liveHead?.target || phasePhrase;
    const anchorAttr = anchorKey ? ` data-anchor-key="${esc(anchorKey)}"` : "";
    return `<div class="tl-capsule is-live${segWaiting ? " is-waiting" : ""}${isExpanded ? " is-expanded" : ""}" data-capsule="${esc(segKey)}" data-seg-key="cap:${esc(segKey)}"${anchorAttr}>`
      + `<button type="button" class="tl-cap-head" data-toggle-capsule="${esc(segKey)}" aria-expanded="${isExpanded ? "true" : "false"}"${headTitle ? ` title="${esc(headTitle)}"` : ""}>`
      + `<span class="tl-cap-ico" aria-hidden="true"><span class="tl-spin"></span></span>`
      + `<span class="tl-cap-main"><span class="shimmer-phrase">${esc(phasePhrase)}</span>${liveSummaryHtml}${warnHtml}</span>`
      + `<span class="tl-cap-right">${durHtml}${tlChevronSvg()}</span>`
      + `</button>`
      + `<div class="tl-ticker-shell"><div class="tl-ticker-clip"><div class="tl-ticker-viewport" data-toggle-capsule="${esc(segKey)}" title="${esc(tx("tl.expandRailTitle", "点击展开完整执行轨"))}">${tickerRows}</div></div></div>`
      + `<div class="tl-rail-shell"${isExpanded ? "" : " inert"}><div class="tl-rail-clip"><div class="tl-rail-inner tl-rail">${railInnerHtml}</div></div></div>`
      + `</div>`;
  }
  function renderTurnAsk(m, msgs, idx, el) {
    if (m.name === "recap") {
      return `<div class="recap-note">${esc(m.input)}</div>`;
    }
    const later = msgs.slice(idx + 1).some((x) => x.kind === "user" && !isCompactContinuationMsg(x) && !isSystemRetryMsg(x));
    const box = m.name === "wrap_up";
    const isAskOpen = box ? !later : !m.output;
    const opts = (m.options || []).map((o) => box && isAskOpen
      ? `<button type="button" class="btn small" data-act="ask-reply" data-text="${esc(o)}">${esc(o)}</button>`
      : `<span class="opt">${esc(o)}</span>`).join("");
    const askLoginHint = loginAuthHintHTML([m.input || "", m.text || "", ...(m.options || [])].join("\n"));
    return `<div class="ask-card ${isAskOpen ? "open" : ""}">`
      + (m.input ? `<div class="recap">${esc(m.input)}</div>` : "")
      + `<div class="q"><span class="dot ${isAskOpen ? "blocked" : "unknown"}"></span>${esc(m.text)}</div>`
      + (opts ? `<div class="opts">${opts}</div>` : "")
      + (m.output ? `<div class="answer">${esc(m.output)}</div>`
        : isAskOpen && !box ? (el.id === "x-thread" && /^cd-/.test(extCur || "")
          ? `<div class="where"><button type="button" class="btn small" data-act="ask-reveal">${esc(tx("ext.answerInClaude", "去 Claude 桌面版回答"))}</button><span>${esc(tx("ext.onlyDesktopDialog", "这个对话框只能在电脑上答"))}</span></div>`
          : (el.id === "thread" || el.id === "wd-thread") ? "" : `<div class="where">${esc(tx("ext.answerOnComputer", "在电脑上的会话里回答"))}</div>`) : "")
        + askLoginHint
        + `</div>`;
  }
  function renderTurnBlock(turn, msgs, el, renderOpts) {
    const { fullTask, tlState, foldEnabled, liveCtx } = renderOpts;
    const partsHtml = [];
    const seenAnchors = new Map();
    const allocAnchorKey = (prefix, seed) => {
      const base = `${prefix}:${tlHash32(seed)}`;
      const cnt = seenAnchors.get(base) || 0;
      seenAnchors.set(base, cnt + 1);
      return cnt === 0 ? base : `${base}-${cnt}`;
    };

    if (turn.user) {
      const m = turn.user.msg;
      const parts = parseUserParts(m.text);
      const mediaHtml = renderUserAttachments(parts);
      const bubbleHtml = renderWorkerUserBubble(parts, el, turn.user.index, turn.user.isFirstUser, fullTask, {
        startupAutoExpand: !!(renderOpts.canAutoExpandBrief && turn.user.isFirstUser),
      });
      const uAnchor = allocAnchorKey("u", `${m.turn_id || ""}|${m.started_at || 0}|${(m.text || "").length}|${String(m.text || "").slice(0, 96)}`);
      if (mediaHtml && !parts.hasBubbleContent) {
        partsHtml.push(`<div class="msg user is-media-only" data-seg-key="u" data-anchor-key="${esc(uAnchor)}">${mediaHtml}</div>`);
      } else if (mediaHtml) {
        partsHtml.push(`<div class="mine-group" data-seg-key="u" data-anchor-key="${esc(uAnchor)}">${mediaHtml}${bubbleHtml}</div>`);
      } else {
        partsHtml.push(bubbleHtml.replace(/^<div /, `<div data-seg-key="u" data-anchor-key="${esc(uAnchor)}" `));
      }
    }

    // Track per-turn edited file diff summary for the L1 conclusion footer.
    const editedFiles = new Set();
    let totalAdd = 0, totalDel = 0;
    let stepSeq = 0;
    let stepSegCount = 0;
    let askSeq = 0;
    let interimSeq = 0;
    let replySeq = 0;
    let compactSeq = 0;
    let retrySeq = 0;
    let apiErrSeq = 0;
    let lastStepSegIdx = -1;
    for (let si = 0; si < turn.segments.length; si++) {
      if (turn.segments[si].kind === "steps") lastStepSegIdx = si;
    }

    for (let si = 0; si < turn.segments.length; si++) {
      const seg = turn.segments[si];
      if (seg.kind === "steps") {
        const isLastStepSeg = si === lastStepSegIdx;
        const segStatus = seg.status || turn.status;
        const segActive = segStatus === "active";
        const built = seg.steps.map((rawItem, idx) => {
          const s = buildTlStep(rawItem, turn, stepSeq++, isLastStepSeg && idx === seg.steps.length - 1, liveCtx, renderOpts, segActive, !!seg.waiting);
          if (s.kind === "tool" && s.diffStat && (s.diffStat.added > 0 || s.diffStat.removed > 0)) {
            if (s.target) editedFiles.add(s.target);
            totalAdd += s.diffStat.added;
            totalDel += s.diffStat.removed;
          }
          return s;
        });
        const segKey = seg.segKey || (stepSegCount === 0 ? turn.id : `${turn.id}:seg${stepSegCount}`);
        stepSegCount++;
        const rawRef = segActive ? seg.steps[0]?.msg : seg.steps[seg.steps.length - 1]?.msg;
        const refStep = segActive ? built[0] : built[built.length - 1];
        const capSeed = refStep
          ? `${rawRef?.step_id || ""}|${refStep.kind || ""}|${refStep.startedAt || Number(rawRef?.started_at) || 0}|${refStep.rawName || rawRef?.name || ""}|${String(refStep.target || refStep.text || rawRef?.text || "").slice(0, 64)}`
          : segKey;
        const capAnchor = allocAnchorKey("cap", capSeed);
        partsHtml.push(renderTurnTimelineSegment(turn, built, segKey, tlState, foldEnabled, segStatus, capAnchor, !!seg.waiting, !!seg.interrupted));
      } else if (seg.kind === "ask") {
        const am = seg.item.msg;
        const askAnchor = allocAnchorKey("ask", `${am.started_at || 0}|${am.name || ""}|${(am.text || "").length}|${String(am.text || "").slice(0, 96)}`);
        const askHtml = renderTurnAsk(am, msgs, seg.item.index, el);
        partsHtml.push(askHtml.replace(/^<div /, `<div data-seg-key="ask:${askSeq++}" data-anchor-key="${esc(askAnchor)}" `));
      } else if (seg.kind === "compaction") {
        const cm = seg.item.msg;
        const compactKey = `${turn.id}:cmp:${compactSeq++}`;
        const cmpAnchor = allocAnchorKey("cmp", `${cm.started_at || 0}|${(cm.text || "").length}|${String(cm.text || "").slice(0, 96)}`);
        const isOpen = !!el?._openCompactKeys?.has?.(compactKey);
        const label = tx("thread.compactContinuation", "上下文已自动压缩续接");
        const action = tx("thread.compactViewSummary", "查看摘要");
        partsHtml.push(
          `<details class="compact-sep" data-seg-key="cmp:${esc(compactKey)}" data-anchor-key="${esc(cmpAnchor)}" data-compact-key="${esc(compactKey)}"${isOpen ? " open" : ""}>`
          + `<summary class="compact-sep-sum">`
          + `<span class="compact-sep-pill">`
          + `<span class="compact-sep-label">${esc(label)}</span>`
          + `<span class="compact-sep-dot" aria-hidden="true">·</span>`
          + `<span class="compact-sep-act">${esc(action)}</span>`
          + `<span class="compact-sep-chev" aria-hidden="true">›</span>`
          + `</span>`
          + `</summary>`
          + `<div class="compact-sep-body">${md(cm.text || "")}</div>`
          + `</details>`
        );
      } else if (seg.kind === "retry") {
        const rm = seg.item.msg;
        const rtyKey = `rty:${retrySeq++}`;
        const rtyAnchor = allocAnchorKey("rty", `${rm.started_at || 0}|${(rm.text || "").length}|${String(rm.text || "").slice(0, 96)}`);
        partsHtml.push(renderSystemRetryNoticeHtml(rm.text || "", classifySystemRetryPromptText(rm.text || ""), ` data-seg-key="${rtyKey}" data-anchor-key="${esc(rtyAnchor)}"`));
      } else if (seg.kind === "api-error") {
        const em = seg.item.msg;
        const errKey = `err:${apiErrSeq++}`;
        const errAnchor = allocAnchorKey("err", `${em.started_at || 0}|${(em.text || "").length}|${String(em.text || "").slice(0, 96)}`);
        const hasLaterSeg = si < turn.segments.length - 1;
        let errState = "interrupted";
        if (hasLaterSeg || !turn.isLastTurn) {
          errState = "retried";
        } else if (liveCtx?.isRetrying || liveCtx?.isLiveWorking) {
          errState = "retrying";
        }
        partsHtml.push(renderApiErrorNoticeHtml(em.text || "", seg.errKind || classifyApiErrorMsg(em), errState, ` data-seg-key="${errKey}" data-anchor-key="${esc(errAnchor)}"`));
      } else if (seg.kind === "interim" || seg.kind === "reply") {
        const isInterim = seg.kind === "interim";
        const rm = seg.item.msg;
        const segKey = isInterim ? `int:${interimSeq++}` : `rep:${replySeq++}`;
        const repAnchor = allocAnchorKey("rep", `${rm.started_at || 0}|${(rm.text || "").length}|${String(rm.text || "").slice(0, 128)}`);
        const isStreamingReply = !isInterim && turn.isLastTurn && si === turn.segments.length - 1 && !!liveCtx?.isLiveWorking;
        const bodyHtml = isStreamingReply
          ? md(rm.text, { noCache: true, streaming: true })
          : md(rm.text);
        partsHtml.push(`<div class="msg assistant${isInterim ? " is-interim" : ""}" data-seg-key="${segKey}" data-anchor-key="${esc(repAnchor)}">${bodyHtml}</div>`);
      }
    }

    if (renderOpts.awaitingFirstProgress && turn.isLastTurn && turn.segments.length === 0) {
      partsHtml.push(renderStartupRailHtml(tx("worker.startingOutput", "正在启动，等待首条输出…"), { solo: false, segKey: "startup-rail" }));
    }

    if (turn.status === "done" && turn.replies.length > 0 && editedFiles.size > 0 && (totalAdd > 0 || totalDel > 0)) {
      const filesLabel = editedFiles.size === 1
        ? tx("tl.changedOneFile", "变更 1 个文件")
        : tx("tl.changedFiles", "变更 {n} 个文件", { n: editedFiles.size });
      const diffParts = [];
      if (totalAdd > 0) diffParts.push(`<span class="diff-add">+${totalAdd}</span>`);
      if (totalDel > 0) diffParts.push(`<span class="diff-del">-${totalDel}</span>`);
      partsHtml.push(`<div class="turn-foot-meta" data-seg-key="foot"><span>${esc(filesLabel)}</span><span aria-hidden="true">·</span><span class="diff-stat">${diffParts.join("")}</span></div>`);
    }

    return `<div class="turn" data-turn-id="${esc(turn.id)}" data-turn-status="${esc(turn.status)}">${partsHtml.join("")}</div>`;
  }
  function stopTlLiveTicker(el) {
    if (!el || !el._tlTicker) return;
    clearInterval(el._tlTicker);
    el._tlTicker = 0;
  }
  function syncTlLiveTicker(el) {
    if (!el || document.hidden || el._isEnded || !el._hasRunningStep) {
      stopTlLiveTicker(el);
      return;
    }
    if (el._tlTicker) return;
    el._tlTicker = setInterval(() => {
      if (document.hidden || el._isEnded || !el._hasRunningStep) {
        stopTlLiveTicker(el);
        return;
      }
      const nodes = el.querySelectorAll?.("[data-dur-for][data-started-at]");
      if (!nodes || !nodes.length) {
        stopTlLiveTicker(el);
        return;
      }
      const now = Date.now();
      for (const n of nodes) {
        const started = Number(n.dataset?.startedAt);
        if (!started) continue;
        const txt = tlFormatRunningMs(Math.max(100, now - started));
        if (n.textContent !== txt) n.textContent = txt;
      }
    }, 100);
  }
  function syncTlLiveWhisper(el, tail) {
    if (!el || !el._hasRunningStep) return;
    const flat = String(tail || "").replace(/\s*\n+\s*/g, " · ").trim();
    if (!flat) return;
    const nodes = el.querySelectorAll?.(".tl-step.is-running .tl-whisper");
    const last = nodes && nodes.length ? nodes[nodes.length - 1] : null;
    if (last) {
      if (last.textContent !== flat) last.textContent = flat;
      if (last.hidden) last.hidden = false;
    }
  }

  function renderWorkerTaskBriefHtml(task, el, opts = null) {
    const raw = String(task || "").trim();
    if (!raw) return "";
    const parts = parseUserParts(raw);
    const mediaHtml = renderUserAttachments(parts);
    const bubbleHtml = renderWorkerUserBubble(parts, el, 0, true, raw, {
      forceTaskBrief: true,
      startupAutoExpand: !!opts?.startupAutoExpand,
    });
    if (mediaHtml && !parts.hasBubbleContent) {
      return `<div class="msg user is-media-only">${mediaHtml}</div>`;
    }
    return mediaHtml ? `<div class="mine-group">${mediaHtml}${bubbleHtml}</div>` : bubbleHtml;
  }

  const STARTUP_FALLBACK_MS = 20000;
  const STARTUP_FALLBACK_WARM_MS = 3000;
  const STARTUP_CMD_RE = /--dangerously-|--full-auto|--ask-for-approval|--sandbox\b|--allowedTools|--append-system-prompt|--auto-approve|--approve\b|\bcollie\s+_bridge\b/;
  const STARTUP_UNIX_PROMPT_RE = /^(?:[\w.-]+@[\w.-]+[:\s][^\n]*?[$%#❯›>]|\[[^\]]+\][$%#]|[$%#])\s*\S/;
  const STARTUP_LAUNCH_CLI_RE = /^(?:(?:[\w.-]+@[\w.-]+[:\s][^\n]*?[$%#❯›>]|\[[^\]]+\][$%#]|[$%#❯›>])\s*)?(?:(?:env|exec|nohup|cd\s+(?:'[^']*'|"[^"]*"|\S+)\s*&&)\s+)*(?:[A-Z_][A-Z0-9_]*=(?:'[^']*'|"[^"]*"|\S+)\s+)*(?:~?\/[\w./-]+\/)?(?:claude|codex|gemini|agy|antigravity|cursor-agent|cursor|doubao|pi|omp|oh-my-pi|collie)\b/;
  const STARTUP_SHELL_INIT_LINE_RE = /^(?:-?(?:ba|z|da|k|c|tc|fi)?sh:\s+|last login:\s|[\w.-]+@[\w.-]+[:\s][^\n]*?[$%#❯›>]\s*$|\[[^\]]+\][$%#]\s*$|[$%#]\s*$)/i;
  const STARTUP_SHELL_RC_NOISE_RE = /^-?(?:ba|z|da|k|c|tc|fi)?sh:\s+(?:(?:[^:\s]*[/\\])?(?:\.(?:bash_profile|bash_aliases|bashrc|profile|zshrc|zprofile|zshenv|zlogin)|\/etc\/(?:profile(?:\.d\/\S+)?|bash\.bashrc|bashrc|zshrc)):|(?:line\s+\d+:\s+)?(?:dircolors|mesg|tput|stty|compinit|complete|bind|shopt|locale|fortune|neofetch|fastfetch|direnv|starship|oh-my-posh|zoxide)\s*:\s*(?:command not found|no such file or directory)|command not found:\s*(?:dircolors|mesg|tput|stty|compinit|complete|bind|shopt|locale|fortune|neofetch|fastfetch|direnv|starship|oh-my-posh|zoxide)\b)/i;
  const STARTUP_SHELL_ERR_RE = /\b(?:command not found|permission denied|no such file or directory|no such file|exec format error|cannot execute|segmentation fault|cannot find module)\b|\bexited with code [1-9]\d*\b/i;
  const STARTUP_HARD_ERR_LEAD_RE = /^(?:api )?error[:：\s]|^fatal[:：]|^panic:/i;
  const STARTUP_AGENT_BANNER_RE = /^(?:claude code|>?_?\s*openai codex|gemini cli|antigravity|cursor agent|welcome to |loading\b|initializing\b|booting\b|starting\b|connecting\b|[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏]\s|\?\s*for shortcuts|shift\+tab)/i;
  const STARTUP_AGENT_ACTIVE_RE = /(?:^[○●]\s*(?:thought\s+for\s+\d|thinking\b|ran\s+(?:\d+\s+)?commands?\b|ran\s+\(|running\s+command|explored\s+\d+\s+files?\b|edited\s+\d+\s+files?\b|read\s+\d+\s+files?\b|searched\b)|(?:^|[\s·•第])\d+\/\d+\s*(?:steps?\b|步)|\b(?:esc|ctrl\+c)\s+to\s+(?:interrupt|cancel)\b|\bctrl\+o\s+to\s+expand\b)/i;
  const STARTUP_LIVE_ACTIVE_TAIL_RE = /(?:thought\s+for\s+\d|\b(?:thinking|pondering|working|running(?:\s+command)?|reading|writing|editing|searching|exploring|executing|compacting|planning)\b|\bran\s+(?:\d+\s+)?commands?\b|(?:^|[\s·•第])\d+\/\d+\s*(?:steps?\b|步)|正在(?:思考|运行|执行|读取|编辑|搜索))/i;
  const STARTUP_ALERT_RES = [
    ["prompt", /do you trust|trust this |hooks need review|enter to confirm|信任此文件夹|是否信任/i],
    ["auth", /select (?:login|auth)|sign in with|codex login|not (?:logged|signed) in|please sign in|login (?:reached|timed|expired)|(?:^|[\s·•])\/login\b|invalid api key|登录(?:超时|已?过期)|未登录|请重新登录/i],
    ["error", /\b(?:command not found|permission denied|no such file|exec format error|cannot execute|segmentation fault|cannot find module)\b|\bexited with code [1-9]\d*\b|^(?:api )?error[:：\s]|^fatal[:：]|^panic:/i],
  ];
  const STARTUP_ALERT_TX = {
    auth: ["worker.startupAlertAuth", "检测到登录提示"],
    prompt: ["worker.startupAlertPrompt", "检测到确认弹窗"],
    error: ["worker.startupAlertError", "检测到启动报错"],
  };

  function normalizeStartupDetail(raw) {
    if (typeof raw !== "string") return "";
    const flat = raw.replace(/[\r\n\t]+/g, " ").replace(/\s+/g, " ").trim();
    if (!flat) return "";
    return flat.length > 160 ? flat.slice(0, 159).trimEnd() + "…" : flat;
  }

  function resolveStartupLogAlert(cleaned, opts) {
    if (typeof opts?.alert === "string") return opts.alert;
    if (opts?.ready || opts?.bootOnly || !cleaned) return "";
    const kept = [];
    for (const raw of cleaned.split("\n")) {
      const ln = raw.trim();
      if (!ln) continue;
      const isCmd = STARTUP_LAUNCH_CLI_RE.test(ln) ||
        (STARTUP_CMD_RE.test(ln) && !STARTUP_SHELL_ERR_RE.test(ln) && !STARTUP_HARD_ERR_LEAD_RE.test(ln) && !/^[✗✘■]\s+\S/.test(ln));
      if (isCmd) {
        const shouldReset = STARTUP_UNIX_PROMPT_RE.test(ln) ||
          STARTUP_CMD_RE.test(ln) ||
          (kept.length > 0 && kept.every((k) => STARTUP_SHELL_INIT_LINE_RE.test(k)));
        if (shouldReset) kept.length = 0;
        continue;
      }
      kept.push(ln);
    }
    if (!kept.length) return "";
    const promptRe = STARTUP_ALERT_RES[0][1];
    const authRe = STARTUP_ALERT_RES[1][1];
    const errRe = STARTUP_ALERT_RES[2][1];
    let lastAgentUI = -1;
    let lastActiveWork = -1;
    let lastPrompt = -1;
    for (let i = 0; i < kept.length; i++) {
      const ln = kept[i];
      const lead = ln.replace(/^[⚠■✗✘⎿⏺●•❯›>\s]+/, "").trim();
      if (authRe.test(ln) || (lead && authRe.test(lead))) return "auth";
      if (promptRe.test(ln) || (lead && promptRe.test(lead))) lastPrompt = i;
      const isErr = errRe.test(ln) || (lead && errRe.test(lead)) || (/^[✗✘■]\s+\S/.test(ln) && !/\b0\s+errors?\b/i.test(ln));
      if (!isErr) {
        if (STARTUP_AGENT_ACTIVE_RE.test(ln)) {
          lastActiveWork = i;
          lastAgentUI = i;
        } else if (STARTUP_AGENT_BANNER_RE.test(ln)) {
          lastAgentUI = i;
        }
      }
    }
    if (lastPrompt >= 0 && lastPrompt > lastActiveWork) return "prompt";
    for (let i = 0; i < kept.length; i++) {
      const ln = kept[i];
      if (STARTUP_SHELL_RC_NOISE_RE.test(ln)) continue;
      const lead = ln.replace(/^[⚠■✗✘⎿⏺●•❯›>\s]+/, "").trim();
      const isShellErr = STARTUP_SHELL_ERR_RE.test(ln) || (lead && STARTUP_SHELL_ERR_RE.test(lead));
      const isHardErr = (/^[✗✘■]\s+\S/.test(ln) && !/\b0\s+errors?\b/i.test(ln)) ||
        STARTUP_HARD_ERR_LEAD_RE.test(ln) ||
        (lead && STARTUP_HARD_ERR_LEAD_RE.test(lead));
      if (!isShellErr && !isHardErr) continue;
      if (i < lastActiveWork) continue;
      if (isShellErr && !isHardErr && i < lastAgentUI) continue;
      if (isShellErr && !isHardErr && lastActiveWork >= 0 && /^[└├╰│┃]/.test(ln)) continue;
      return "error";
    }
    return "";
  }

  function isLiveActiveWorkingProgress(live) {
    if (!live || live.status !== "working") return false;
    const tail = String(live.tail || "").trim();
    const meta = String(live.meta || "").trim();
    if (!tail && !meta) return false;
    if (tail && resolveStartupLogAlert(tail, {})) return false;
    if (meta) return true;
    return STARTUP_LIVE_ACTIVE_TAIL_RE.test(tail);
  }

  function startupTermBtnHtml(scope, paneId, btnLabel, ghost = false) {
    const paneAttr = paneId ? ` data-pane="${esc(paneId)}"` : "";
    return `<button type="button" class="wd-startup-btn${ghost ? " is-ghost" : ""}" data-act="startup-term" data-scope="${esc(scope)}"${paneAttr}>`
      + `<svg class="wd-startup-btn-ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M2.5 3.5h11a1 1 0 0 1 1 1v7a1 1 0 0 1-1 1h-11a1 1 0 0 1-1-1v-7a1 1 0 0 1 1-1Z"/><path d="M4.5 6.5 6.75 8.25 4.5 10"/><path d="M8 10h3.25"/></svg>`
      + `<span>${esc(btnLabel)}</span></button>`;
  }

  function isMatureLiveWorker(ctx = null) {
    const c = ctx || resolveWorkerContext();
    const w = c?.supW;
    const pane = c?.liveAgent || (!c?.past ? c?.livePane : null);
    if (!pane || w?.ended) return false;
    const st = resolveEffectiveWorkerStatus(w, pane);
    if (st === "starting") return false;
    const createdMs = parseCreatedMs(w?.created_at || pane?.created_at || pane?.started);
    return !!(createdMs > 0 && (Date.now() - createdMs) >= 45000);
  }

  function clearStartupFallback(el) {
    if (!el) return;
    if (el._startup?.timer) clearTimeout(el._startup.timer);
    if (el._matureStartupGraceTimer) {
      clearTimeout(el._matureStartupGraceTimer);
      el._matureStartupGraceTimer = 0;
    }
    el._startup = null;
  }

  function computeStartupFallbackDelayMs(liveAgent, supW) {
    const createdMs = parseCreatedMs(supW?.created_at || liveAgent?.created_at || liveAgent?.started);
    if (createdMs > 0) {
      const age = Date.now() - createdMs;
      if (age >= STARTUP_FALLBACK_MS) return STARTUP_FALLBACK_WARM_MS;
      if (age >= 0) return Math.max(STARTUP_FALLBACK_WARM_MS, STARTUP_FALLBACK_MS - age);
    }
    return STARTUP_FALLBACK_MS;
  }

  function scheduleStartupFallback(el, opts = {}) {
    if (!el) return null;
    const scope = opts.scope || (el.id === "wd-thread" ? "wd" : "detail");
    const paneId = opts.paneId || (scope === "wd" ? wdPaneId : current) || "";
    const prev = el._startup;
    let st = prev && prev.scope === scope && prev.paneId === paneId ? prev : null;
    if (!st) {
      clearStartupFallback(el);
      st = {
        scope,
        paneId,
        task: opts.task || "",
        delayed: false,
        ready: false,
        alert: "",
        detail: "",
        timer: 0,
        isAlive: opts.isAlive || null,
      };
      el._startup = st;
    } else {
      if (opts.task !== undefined) st.task = opts.task;
      if (opts.isAlive) st.isAlive = opts.isAlive;
    }
    if (opts.ready === true) {
      st.ready = true;
      st.alert = "";
      st.detail = "";
      st.delayed = false;
      if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
    }
    const effSt = resolveEffectiveWorkerStatus(opts.supW, opts.liveAgent);
    const isSettledIdle = opts.status === "idle" || opts.status === "done";
    const serverClearedAlert = opts.alert === "";
    if (!st.alert && !st.ready && !opts.ready && !isSettledIdle && !opts.suppressEffError && !serverClearedAlert && (effSt === "error" || effSt === "failed")) {
      st.alert = "error";
      st.delayed = true;
      if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
    }
    if (!st.delayed && !st.ready && !opts.ready && !st.timer) {
      const waitMs = typeof opts.delayMs === "number"
        ? opts.delayMs
        : computeStartupFallbackDelayMs(opts.liveAgent, opts.supW);
      st.timer = setTimeout(() => {
        if (el._startup !== st) return;
        st.timer = 0;
        if ((st.isAlive && !st.isAlive()) || el._msgs?.length) {
          clearStartupFallback(el);
          return;
        }
        if (st.ready) return;
        st.delayed = true;
        const paint = () => {
          if (el._startup !== st || (st.isAlive && !st.isAlive()) || el._msgs?.length || st.ready) return;
          renderStartupPlaceholder(el, st.task);
        };
        if (scope === "wd" && !isDesktopDrawerViewport() && isWdSlidePending()) {
          scheduleAfterWdSlide(paint);
        } else {
          paint();
        }
      }, waitMs);
    }
    return st;
  }

  function syncStartupStatus(el, status, info = null) {
    if (!el) return false;
    if (el._msgs?.length) {
      clearStartupFallback(el);
      return false;
    }
    const st = el._startup;
    if (!st) return false;
    const isStructured = !!info?.structured;
    const isIdleOrDone = status === "idle" || status === "done";
    const isActiveWorking = isLiveActiveWorkingProgress(info);
    if (isStructured) {
      if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
      if (st.alert === "auth" || (!st.alert && !st.delayed)) return false;
      st.alert = "";
      st.detail = "";
      st.delayed = false;
      renderStartupPlaceholder(el, st.task);
      return true;
    }
    if (!isIdleOrDone && !isActiveWorking) return false;
    if (!st.alert || st.alert === "auth") return false;
    st.alert = "";
    st.detail = "";
    st.delayed = false;
    if (!st.ready && !st.timer) {
      scheduleStartupFallback(el, {
        scope: st.scope,
        paneId: st.paneId,
        task: st.task,
        isAlive: st.isAlive,
        status,
        suppressEffError: true,
      });
    }
    renderStartupPlaceholder(el, st.task);
    return true;
  }

  function recordStartupLog(el, text, opts = {}) {
    if (!el) return;
    if (el._msgs?.length) {
      clearStartupFallback(el);
      return;
    }
    const st = scheduleStartupFallback(el, opts);
    if (!st) return;
    const cleaned = text ? cleanLog(String(text)) : "";
    const hasServerAlert = typeof opts?.alert === "string";
    const isReady = !!opts?.ready;
    const alert = isReady ? "" : resolveStartupLogAlert(cleaned, opts);
    const nextDetail = alert === "error" ? normalizeStartupDetail(opts?.detail) : "";
    if (isReady) {
      st.ready = true;
      st.alert = "";
      st.detail = "";
      st.delayed = false;
      if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
      renderStartupPlaceholder(el, st.task);
      return;
    }
    if (alert) {
      st.ready = false;
      st.alert = alert;
      st.detail = nextDetail;
      st.delayed = true;
      if (st.timer) { clearTimeout(st.timer); st.timer = 0; }
      renderStartupPlaceholder(el, st.task);
      return;
    }
    if (hasServerAlert && st.alert) {
      st.alert = "";
      st.detail = "";
      st.delayed = false;
      scheduleStartupFallback(el, { ...opts, suppressEffError: true });
    } else if (st.ready && (opts?.ready === false || hasServerAlert)) {
      st.ready = false;
      scheduleStartupFallback(el, opts);
    }
    renderStartupPlaceholder(el, st.task);
  }

  function renderPlainShellFallback(el, text) {
    if (!el) return;
    clearStartupFallback(el);
    const hadSkel = !!el.querySelector?.(".thread-skel");
    const skelOpacity = hadSkel ? captureWdSkelOpacity(el) : "";
    const hadColdWait = el.id === "wd-thread" && (!!el._awaitingLoad || !!el.classList?.contains?.("is-switching-load"));
    const was = el._fresh || nearBottom(el) || !el.childElementCount;
    if (el.id === "wd-thread") {
      el._awaitingLoad = false;
      el.classList?.remove?.("is-switching-load");
    }
    const note = esc(tx("detail.fallbackShell", "普通终端，这里显示终端输出"));
    el._sig = "";
    el._rawMsgsSig = "";
    el._tailRawSig = "";
    el._tailCacheKey = "";
    el._renderedCacheKey = "";
    if (el.id === "wd-thread") el._renderedWorkerKey = activeWorkerKey || "";
    el._blocks = null;
    el._last = null;
    el._lazyRuns = null;
    el.innerHTML = `<div class="fallback-note">${note}</div><pre class="termcard">${esc(cleanLog(text || ""))}</pre>`;
    stick(el, was);
    if ((hadSkel || hadColdWait) && el.id === "wd-thread") triggerWdContentReveal(el, { fromSkel: hadSkel, skelOpacity });
  }

  function renderStartupPlaceholder(el, task, noteText, opts = null) {
    if (!el) return;
    const rawTask = String(task || "").trim();
    const autoExpand = opts?.startupAutoExpand !== undefined ? !!opts.startupAutoExpand : shouldAutoExpandStartupBrief(el);
    const briefHtml = renderWorkerTaskBriefHtml(task, el, { startupAutoExpand: autoExpand });
    const kickerSig = tx("worker.taskBgLabel", "任务背景");
    if (el.id === "wd-thread") {
      el._hasTaskBriefFold = !!(briefHtml && rawTask);
      el._taskBriefPreview = rawTask ? (extractCleanIntent(rawTask) || firstCleanThreadLine(rawTask) || "") : "";
      if (activeWorkerKey) syncWdSummaryBar();
    }
    const st = el._startup;
    const isReady = !!(st?.ready && !st?.alert);
    const isDelayed = !!st?.delayed && !isReady;
    const scope = st?.scope || (el.id === "wd-thread" ? "wd" : "detail");
    const paneId = st?.paneId || (scope === "wd" ? wdPaneId : current) || "";
    let html = "";
    let sig = "";
    if (isReady) {
      const readyLabel = noteText || tx("worker.startupReady", "新会话已就绪，等待消息");
      const btnLabel = tx("worker.startupFullTerm", "打开实时终端");
      const actionHtml = paneId ? startupTermBtnHtml(scope, paneId, btnLabel, true) : "";
      const readyHtml = `<div class="wd-startup-note${briefHtml ? "" : " is-solo"} is-ready">`
        + `<span class="wd-startup-ready-msg"><span class="dot idle" aria-hidden="true"></span><span class="wd-startup-label">${esc(readyLabel)}</span></span>${actionHtml}`
        + `</div>`;
      html = briefHtml + readyHtml;
      sig = `startup-ready:${rawTask}|${kickerSig}|${readyLabel}|${paneId ? btnLabel : ""}`;
    } else if (!isDelayed) {
      const label = noteText || tx("worker.startingOutput", "正在启动，等待首条输出…");
      const btnLabel = tx("worker.startupFullTerm", "打开实时终端");
      const actionHtml = paneId ? startupTermBtnHtml(scope, paneId, btnLabel, true) : "";
      const statusHtml = renderStartupRailHtml(label, { solo: !briefHtml, actionHtml });
      html = briefHtml + statusHtml;
      sig = `startup:${rawTask}|${kickerSig}|${label}|${paneId ? btnLabel : ""}`;
    } else {
      const alertKind = st.alert || "";
      const alertTx = STARTUP_ALERT_TX[alertKind];
      const delayedLabel = noteText || (alertTx
        ? tx(alertTx[0], alertTx[1])
        : tx("worker.startupDelayed", "暂未检测到结构化对话记录"));
      const btnLabel = alertKind
        ? tx("worker.startupFullTerm", "打开实时终端")
        : tx("worker.startupOpenTerm", "查看终端输出");
      const btnHtml = paneId ? startupTermBtnHtml(scope, paneId, btnLabel, false) : "";
      const alertCls = alertKind ? ` is-alert is-alert-${alertKind}` : " is-timeout";
      const dotCls = alertKind === "error" ? "error" : alertKind ? "blocked" : "working";
      const detail = alertKind === "error" ? normalizeStartupDetail(st?.detail) : "";
      const roleAttr = alertKind === "error" ? ' role="alert"' : "";
      const detailHtml = detail ? `<div class="wd-startup-detail">${esc(detail)}</div>` : "";
      const boxHtml = `<div class="wd-startup-fallback${briefHtml ? "" : " is-solo"}">`
        + `<div class="wd-startup-note is-delayed${alertCls}${detail ? " has-detail" : ""}"${roleAttr}><span class="wd-startup-msg"><span class="dot ${dotCls}" aria-hidden="true"></span><span>${esc(delayedLabel)}</span></span>${btnHtml}${detailHtml}</div>`
        + `</div>`;
      html = briefHtml + boxHtml;
      sig = `startup-delayed:${rawTask}|${kickerSig}|${alertKind}|${delayedLabel}|${detail}|${paneId ? btnLabel : ""}`;
    }
    el._startupBriefAutoExpanded = !!(briefHtml && el._taskBriefManualState == null && briefHtml.includes("is-startup-open"));
    if (el._sig === sig) return;
    const hadSkel = !!el.querySelector?.(".thread-skel");
    const skelOpacity = hadSkel ? captureWdSkelOpacity(el) : "";
    const hadColdWait = el.id === "wd-thread" && (!!el._awaitingLoad || !!el.classList?.contains?.("is-switching-load"));
    const was = el._fresh || !el.childElementCount || nearBottom(el);
    if (el.id === "wd-thread") {
      el._awaitingLoad = false;
      el.classList?.remove?.("is-switching-load");
    }
    el._sig = sig;
    el._rawMsgsSig = "";
    el._tailRawSig = "";
    el._tailCacheKey = "";
    el._renderedCacheKey = "";
    if (el.id === "wd-thread") el._renderedWorkerKey = activeWorkerKey || "";
    el._blocks = null;
    el._last = null;
    el._lazyRuns = null;
    el.innerHTML = html;
    syncExpandedPrompts(el);
    if (briefHtml) hydrateRichContent(el);
    stick(el, was);
    if ((hadSkel || hadColdWait) && el.id === "wd-thread") triggerWdContentReveal(el, { fromSkel: hadSkel, skelOpacity });
  }

  function syncStartupTask(el, task) {
    if (el?._startup && !el._msgs?.length && task && el._startup.task !== task) {
      el._startup.task = task;
      renderStartupPlaceholder(el, task);
    }
  }

  function drawFallback(text, opts = null) {
    const el = $("#thread");
    const paneId = opts?.paneId || current;
    const v = find(paneId);
    const w = findWorkerForPane(paneId, v);
    if (isKnownAgentPane(paneId, v, w) || opts?.metaAgent || isMetaPending(v)) {
      recordStartupLog(el, text, {
        task: w?.task || "",
        paneId,
        scope: "detail",
        isAlive: opts?.isAlive || (() => paneId === current && curMode() === "chat"),
        liveAgent: (v && v.is_agent) ? v : { status: w?.status || "starting", created_at: w?.created_at },
        supW: w,
        status: opts?.status,
        alert: opts?.alert,
        bootOnly: opts?.bootOnly,
        ready: opts?.ready,
        detail: opts?.detail,
      });
      return;
    }
    renderPlainShellFallback(el, text);
  }

  const LIVE_PAREN_RE = /\s*[(（]([^()（）]*)[)）]\s*$/;
  const LIVE_KEY_RE = /\besc\b|ctrl\+|to (?:interrupt|cancel|expand)/i;
  const LIVE_PHASE_WORD_RE = /^(?:thinking|reasoning|thought|compacting|waiting|streaming|working|running|planning|paused|retrying|evaluating)$/i;
  function splitLiveTailMeta(tail = "", meta = "") {
    const flatTail = String(tail || "").replace(/\s*\n+\s*/g, " · ").trim();
    const flatMeta = String(meta || "").trim();
    if (!flatTail || flatMeta) return { tail: flatTail, meta: flatMeta };
    const m = LIVE_PAREN_RE.exec(flatTail);
    if (!m) return { tail: flatTail, meta: "" };
    const counters = [];
    for (const rawPart of m[1].split(/[·•]/)) {
      const p = rawPart.trim();
      if (!p || LIVE_KEY_RE.test(p) || LIVE_PHASE_WORD_RE.test(p)) continue;
      if (/\d/.test(p)) {
        counters.push(p);
      } else {
        return { tail: flatTail, meta: "" };
      }
    }
    if (!counters.length) return { tail: flatTail, meta: "" };
    const head = flatTail.slice(0, m.index).trim();
    return head ? { tail: head, meta: counters.join(" · ") } : { tail: flatTail, meta: "" };
  }
  let lastLive = null;
  function drawLive(l) {
    lastLive = l;
    const isBlockedAsk = !!(l && l.status === "blocked" && !l.ask_silenced && l.asking !== false && l.approval);
    if (current && l && l.status && typeof syncSuperAskFromLive === "function") {
      const curAg = find(current);
      syncSuperAskFromLive(current, curAg?.name || "", l);
    }
    const box = $("#live");
    const th = $("#thread");
    const was = nearBottom(th);
    const wasHidden = !!box.hidden;
    th.classList.toggle("asking", isBlockedAsk);
    if (l.status === "working" && l.tail) {
      const norm = splitLiveTailMeta(l.tail, l.meta);
      let row = box.querySelector?.(".live-working");
      if (!row) {
        const html = `<div class="live-working"><span class="dot working"></span><pre></pre><span class="meta"></span></div>`;
        box._html = html;
        box.innerHTML = html;
        row = box.querySelector?.(".live-working");
      }
      const pre = row?.querySelector?.("pre");
      const meta = row?.querySelector?.(".meta");
      if (pre && pre.textContent !== norm.tail) pre.textContent = norm.tail;
      if (meta && meta.textContent !== norm.meta) meta.textContent = norm.meta;
      box.hidden = false;
      syncTlLiveWhisper(th, l.tail);
      if (wasHidden) stick(th, was);
      if (th._msgs?.length && typeof th._redraw === "function" && (th._lastLiveWorking === false || !!th._lastLiveWaiting)) {
        queueMicrotask(() => { if (current && curMode() === "chat") th._redraw?.(); });
      }
      return;
    }
    const nextWaiting = l.status === "waiting";
    const nextRetrying = l.status === "retrying";
    if (l.status !== "working") flushThreadStreamPacer(th);
    let html = "";
    if (isBlockedAsk) {
      const v = find(current);
      html = askHTML(l.approval, v ? title(v) : "agent");
    }
    const htmlChanged = html !== box._html;
    if (htmlChanged) {
      mountOrPatchAskBox(box, html);
    }
    const nextHidden = !html;
    const changed = nextHidden !== wasHidden || (htmlChanged && !!html && wasHidden);
    box.hidden = nextHidden;
    if (changed) stick(th, was);
    if (th._msgs?.length && typeof th._redraw === "function" && (!!th._lastLiveWorking || !!th._lastLiveWaiting !== nextWaiting || !!th._lastLiveRetrying !== nextRetrying)) {
      queueMicrotask(() => { if (current && curMode() === "chat") th._redraw?.(); });
    }
  }

  let _askPatchTpl = null;
  function parseAskFragment(html) {
    if (!html || typeof document?.createElement !== "function") return null;
    if (!_askPatchTpl) _askPatchTpl = document.createElement("template");
    if (!_askPatchTpl || !("content" in _askPatchTpl) || !_askPatchTpl.content) return null;
    _askPatchTpl.innerHTML = html;
    return _askPatchTpl.content.firstElementChild || null;
  }
  function patchAskCardInPlace(curAsk, nextAsk) {
    if (!curAsk || !nextAsk) return false;
    const nextPane = nextAsk.getAttribute?.("data-pane");
    if (nextPane != null) curAsk.setAttribute("data-pane", nextPane);
    const curHead = curAsk.querySelector?.(".ask-head");
    const nextHead = nextAsk.querySelector?.(".ask-head");
    if (curHead && nextHead) {
      const cw = curHead.querySelector?.(".who"), nw = nextHead.querySelector?.(".who");
      if (cw && nw && cw.textContent !== nw.textContent) cw.textContent = nw.textContent;
      const cr = curHead.querySelector?.("button[data-raw]"), nr = nextHead.querySelector?.("button[data-raw]");
      if (cr && nr && cr.textContent !== nr.textContent) cr.textContent = nr.textContent;
      const ca = curHead.querySelector?.("a[href]"), na = nextHead.querySelector?.("a[href]");
      if (ca && na) {
        const nh = na.getAttribute("href") || "";
        if (ca.getAttribute("href") !== nh) ca.setAttribute("href", nh);
        if (ca.textContent !== na.textContent) ca.textContent = na.textContent;
      }
    }
    const curQBox = curAsk.querySelector?.(".ask-q");
    const nextQBox = nextAsk.querySelector?.(".ask-q");
    if (curQBox && nextQBox) {
      const cq = curQBox.querySelector?.(".q"), nq = nextQBox.querySelector?.(".q");
      if (cq && nq && cq.textContent !== nq.textContent) cq.textContent = nq.textContent;
      const curCtx = curQBox.querySelector?.(".ctx"), nextCtx = nextQBox.querySelector?.(".ctx");
      if (curCtx && nextCtx) {
        const cKids = curCtx.children || [];
        const nKids = nextCtx.children || [];
        let sameShape = cKids.length === nKids.length;
        for (let i = 0; sameShape && i < cKids.length; i++) {
          if (cKids[i].tagName !== nKids[i].tagName || cKids[i].className !== nKids[i].className) sameShape = false;
        }
        if (sameShape) {
          for (let i = 0; i < cKids.length; i++) {
            if (cKids[i].textContent !== nKids[i].textContent) cKids[i].textContent = nKids[i].textContent;
          }
        } else {
          curCtx.innerHTML = nextCtx.innerHTML;
        }
      } else if (!curCtx && nextCtx) {
        curQBox.appendChild(nextCtx.cloneNode(true));
      } else if (curCtx && !nextCtx) {
        curCtx.remove();
      }
    }
    const curRaw = curAsk.querySelector?.(".ask-raw");
    const nextRaw = nextAsk.querySelector?.(".ask-raw");
    if (curRaw && nextRaw) {
      const prevTop = curRaw.scrollTop;
      if (curRaw.textContent !== nextRaw.textContent) {
        curRaw.textContent = nextRaw.textContent;
        curRaw.scrollTop = prevTop;
      }
    } else if (!curRaw && nextRaw) {
      const cloned = nextRaw.cloneNode(true);
      if (curQBox && curQBox.parentNode === curAsk) curAsk.insertBefore(cloned, curQBox.nextSibling);
      else curAsk.appendChild(cloned);
    } else if (curRaw && !nextRaw) {
      curRaw.remove();
    }
    const curChoices = curAsk.querySelector?.(".choices");
    const nextChoices = nextAsk.querySelector?.(".choices");
    const curKeys = curAsk.querySelector?.(".ask-keys");
    if (curChoices && nextChoices) {
      const cBtns = [...(curChoices.children || [])];
      const nBtns = [...(nextChoices.children || [])];
      const common = Math.min(cBtns.length, nBtns.length);
      for (let i = 0; i < common; i++) {
        const cb = cBtns[i], nb = nBtns[i];
        cb.classList?.toggle("current", !!nb.classList?.contains("current"));
        const dc = nb.getAttribute?.("data-choice");
        if (dc != null && cb.getAttribute?.("data-choice") !== dc) cb.setAttribute("data-choice", dc);
        const cn = cb.querySelector?.(".n"), nn = nb.querySelector?.(".n");
        if (cn && nn && cn.textContent !== nn.textContent) cn.textContent = nn.textContent;
        const cl = cb.querySelector?.(".l"), nl = nb.querySelector?.(".l");
        if (cl && nl) {
          const cd = cl.querySelector?.(".d"), nd = nl.querySelector?.(".d");
          if (!!cd === !!nd && cl.firstChild?.nodeType === 3 && nl.firstChild?.nodeType === 3) {
            if (cl.firstChild.nodeValue !== nl.firstChild.nodeValue) cl.firstChild.nodeValue = nl.firstChild.nodeValue;
            if (cd && nd && cd.textContent !== nd.textContent) cd.textContent = nd.textContent;
          } else if (cl.innerHTML !== nl.innerHTML) {
            cl.innerHTML = nl.innerHTML;
          }
        }
      }
      for (let i = common; i < nBtns.length; i++) curChoices.appendChild(nBtns[i].cloneNode(true));
      for (let i = cBtns.length - 1; i >= nBtns.length; i--) cBtns[i].remove();
    } else if (!curChoices && nextChoices) {
      const cloned = nextChoices.cloneNode(true);
      if (curKeys && curKeys.parentNode === curAsk) curAsk.insertBefore(cloned, curKeys);
      else curAsk.appendChild(cloned);
    } else if (curChoices && !nextChoices) {
      curChoices.remove();
    }
    const nextKeys = nextAsk.querySelector?.(".ask-keys");
    if (curKeys && nextKeys) {
      if (curKeys.innerHTML !== nextKeys.innerHTML) curKeys.innerHTML = nextKeys.innerHTML;
    } else if (!curKeys && nextKeys) {
      curAsk.appendChild(nextKeys.cloneNode(true));
    } else if (curKeys && !nextKeys) {
      curKeys.remove();
    }
    const curHint = curAsk.querySelector?.(".ask-login-hint");
    const nextHint = nextAsk.querySelector?.(".ask-login-hint");
    if (curHint && nextHint) {
      if (curHint.textContent !== nextHint.textContent) curHint.innerHTML = nextHint.innerHTML;
    } else if (!curHint && nextHint) {
      curAsk.appendChild(nextHint.cloneNode(true));
    } else if (curHint && !nextHint) {
      curHint.remove();
    }
    return true;
  }
  function mountOrPatchAskBox(box, html) {
    if (!box) return;
    if (!html) {
      if (box._html !== "" || box.innerHTML !== "") {
        box._html = "";
        box.innerHTML = "";
      }
      return;
    }
    if (html === box._html) return;
    const curAsk = box.firstElementChild?.classList?.contains?.("ask") ? box.firstElementChild : null;
    if (curAsk) {
      if (box._html === "" && curAsk.dataset?.busy) {
        delete curAsk.dataset.busy;
        curAsk.style.opacity = "";
      }
      const freshAsk = parseAskFragment(html);
      if (freshAsk?.classList?.contains?.("ask") && patchAskCardInPlace(curAsk, freshAsk)) {
        box._html = html;
        return;
      }
    }
    box._html = html;
    box.innerHTML = html;
  }
  function patchNeedsBoxInPlace(curNeeds, it) {
    if (!curNeeds?.classList?.contains?.("needs")) return null;
    const freshNeeds = parseSuperNode(it.render());
    if (!freshNeeds?.classList?.contains?.("needs")) return null;
    const keyOf = (node) => {
      if (!node) return "";
      if (node.classList?.contains("ask")) {
        const p = node.getAttribute?.("data-pane") || "";
        return p ? "ask:" + p : "";
      }
      if (node.classList?.contains("need")) {
        const h = node.getAttribute?.("href") || "";
        return h ? "need:" + h : "";
      }
      return "";
    };
    const existingByKey = new Map();
    const curKids = [...(curNeeds.children || [])];
    for (const c of curKids) {
      const k = keyOf(c);
      if (k && !existingByKey.has(k)) existingByKey.set(k, c);
    }
    const nextKids = [...(freshNeeds.children || [])];
    const used = new Set();
    let structureChanged = false;
    let cursor = curNeeds.firstElementChild;
    for (let i = 0; i < nextKids.length; i++) {
      const nk = nextKids[i];
      const key = keyOf(nk);
      const ex = key ? existingByKey.get(key) : null;
      if (ex && !used.has(ex)) {
        used.add(ex);
        if (key.startsWith("ask:")) {
          patchAskCardInPlace(ex, nk);
        } else {
          const cn = ex.querySelector?.(".name"), nn = nk.querySelector?.(".name");
          if (cn && nn && cn.textContent !== nn.textContent) cn.textContent = nn.textContent;
          const cs = ex.querySelector?.(".sub"), ns = nk.querySelector?.(".sub");
          if (cs && ns && cs.textContent !== ns.textContent) cs.textContent = ns.textContent;
        }
        if (ex === cursor) {
          cursor = cursor.nextElementSibling;
        } else {
          curNeeds.insertBefore(ex, cursor);
          structureChanged = true;
        }
      } else {
        curNeeds.insertBefore(nk, cursor);
        used.add(nk);
        structureChanged = true;
      }
    }
    for (const c of curKids) {
      if (!used.has(c) && c.parentNode === curNeeds) {
        curNeeds.removeChild(c);
        structureChanged = true;
      }
    }
    curNeeds._collieSig = it.sig;
    return { layoutChanged: structureChanged };
  }

  // Rewrap hard-wrapped terminal dialogs into paragraphs.
  const CJK = /[　-鿿＀-￯]/;
  const BLOCK_ART_ONLY_RE = /^[\s.*░▒▓█▀▄\u2580-\u259F╔╗╚╝═║╭╮╰╯┌┐└┘─━│┃]+$/;
  const BLOCK_ART_GLYPH_RE = /[░▒▓█▀▄\u2580-\u259F╔╗╚╝]|(?:[.*]\s*){4,}/;
  const DIALOG_TAB_LINE_RE = /^\s*(?:(?:←\s*)?[☐☒]\s|←\s*✔\s|✔\s+Submit(?:\s|$)|✔\s+.*[☐☒✔]\s)/;
  const DIALOG_TOOL_LEAD_RE = /^\s*[●⏺]\s+(?:[A-Z][A-Za-z0-9 _.-]{0,40}\(|(?:Stop\s+Task|Monitor|Read|Explored|Edited|Wrote|Created|Deleted|Ran|Searched|Listed|Updated|Called|Fetched|Checked|Bash|Task|Agent|Skill|Grep|Glob|Edit|Write|WebFetch|WebSearch|NotebookEdit|TodoWrite|Subagent)\b)/;
  const DIALOG_TOOL_SUMMARY_RE = /^\s*(?:[●⏺•]\s+)?(?:Read|Explored|Edited|Wrote|Created|Deleted|Ran|Searched|Listed|Updated|Checked|Fetched)\s+\d+\s+(?:files?|commands?|matches?|patterns?|lines?|tools?|tasks?|searches?)\b/i;
  const DIALOG_TOOL_EXPAND_RE = /\(ctrl\+o\s+to\s+expand\)\s*$/i;
  const DIALOG_TOOL_RESULT_RE = /^\s*⎿/;
  const DIALOG_TOOL_GLYPH_RE = /^\s*[●⏺⎿]\s/;
  function isBlockArtLine(l) {
    const t = String(l || "").trim();
    return !!t && BLOCK_ART_ONLY_RE.test(t) && BLOCK_ART_GLYPH_RE.test(t);
  }
  function isDialogToolOutputLine(l) {
    return DIALOG_TOOL_RESULT_RE.test(l) || DIALOG_TOOL_LEAD_RE.test(l) || DIALOG_TOOL_SUMMARY_RE.test(l) || DIALOG_TOOL_EXPAND_RE.test(l);
  }
  function isDialogToolOutputBlock(b) {
    const t = String(b?.text || "").trim();
    if (!t) return false;
    return DIALOG_TOOL_GLYPH_RE.test(t) || isDialogToolOutputLine(t);
  }
  function readDialog(text) {
    let raw = (text || "").split("\n").map((l) => (isBlockArtLine(l) ? "" : l));
    const ind = (l) => l.match(/^ */)[0].length;
    // If Claude's AskUserQuestion tab bar ("☐ Scope  ✔ Submit") is present,
    // drop everything above it before computing base indentation and title so
    // column-0 prior tool output never forces indented dialog prose into code
    // blocks or hijacks the card headline.
    let tabIdx = -1;
    for (let i = raw.length - 1; i >= 0; i--) {
      if (DIALOG_TAB_LINE_RE.test(raw[i])) {
        tabIdx = i;
        break;
      }
    }
    if (tabIdx >= 0) {
      raw = raw.slice(tabIdx + 1).some((l) => l.trim()) ? raw.slice(tabIdx + 1) : raw.slice(tabIdx);
    } else {
      let lastTool = -1;
      for (let i = raw.length - 1; i >= 0; i--) {
        if (isDialogToolOutputLine(raw[i])) {
          lastTool = i;
          break;
        }
      }
      if (lastTool >= 0) {
        let cut = lastTool + 1;
        if (DIALOG_TOOL_RESULT_RE.test(raw[lastTool])) {
          const resInd = ind(raw[lastTool]);
          while (cut < raw.length && raw[cut].trim() && !/[?？]\s*$/.test(raw[cut]) && ind(raw[cut]) > resInd && raw.slice(cut + 1).some((l) => l.trim())) {
            cut++;
          }
        }
        if (raw.slice(cut).some((l) => l.trim())) {
          raw = raw.slice(cut);
        }
      }
    }
    const filled = raw.filter((l) => l.trim());
    const base = filled.length ? Math.min(...filled.map(ind)) : 0;
    const paras = [];
    let cur = [];
    for (const l of raw) {
      if (l.trim()) cur.push(l);
      else if (cur.length) { paras.push(cur); cur = []; }
    }
    if (cur.length) paras.push(cur);
    // A line that ends mid-word and is followed by a capitalised line is a real
    // line break ("This command requires approval" / "Do you want…"), not a wrap.
    const split = [];
    for (const p of paras) {
      let part = [p[0]];
      for (let k = 1; k < p.length; k++) {
        const prev = p[k - 1].trim(), next = p[k].trim();
        if (ind(p[k]) === ind(p[k - 1]) && /[A-Za-z0-9]$/.test(prev) && /^[A-Z]/.test(next)) { split.push(part); part = []; }
        part.push(p[k]);
      }
      split.push(part);
    }
    let blocks = split.map((p) => {
      const t0 = p[0].trim();
      // Indented deeper than the dialog's text, or a lone path: show as-is.
      if (p.every((l) => ind(l) > base) || (p.length === 1 && /^[~/.][^\s]*$/.test(t0))) {
        const cut = Math.min(...p.map(ind));
        return { code: true, text: p.map((l) => l.slice(cut)).join("\n") };
      }
      let t = "";
      for (const l of p.map((x) => x.trim())) t += !t ? l : (CJK.test(t.slice(-1)) && CJK.test(l[0]) ? "" : " ") + l;
      return { code: false, text: t };
    });
    // Terminal chrome that means nothing in a card.
    // Claude's question box heads itself with tabs ("☐ Color  ✔ Submit").
    blocks = blocks.filter((b) => !/^(←\s*)?[☐☒✔]\s/.test(b.text.trim()));
    blocks = blocks.filter((b, i) => b.code || !(/^tip:/i.test(b.text) ||
      (i === blocks.length - 1 && b.text.split(/\s+/).length <= 3 && !/[.:?？。：]/.test(b.text))));
    // The question is the last sentence ending in "?"; it becomes the title.
    for (let i = blocks.length - 1; i >= 0; i--) {
      const b = blocks[i];
      if (b.code || isDialogToolOutputBlock(b)) continue;
      const ms = [...b.text.matchAll(/[^.!?。！？]*[?？]/g)];
      if (!ms.length) continue;
      const m = ms[ms.length - 1];
      const rest = (b.text.slice(0, m.index) + b.text.slice(m.index + m[0].length)).trim();
      const out = blocks.slice();
      if (rest) out[i] = { code: false, text: rest }; else out.splice(i, 1);
      // "Quick safety check: Is this…" → the label adds nothing to a title.
      const q = m[0].trim().replace(/^[^:：?？]{1,24}[:：]\s*(?=\S)/, "");
      return { q, blocks: out };
    }
    let last = -1;
    for (let i = blocks.length - 1; i >= 0; i--) {
      if (!blocks[i].code && !isDialogToolOutputBlock(blocks[i])) {
        last = i;
        break;
      }
    }
    if (last < 0) return { q: tx("collie.askContinue", "要继续吗？"), blocks };
    return { q: blocks[last].text, blocks: blocks.filter((_, k) => k !== last) };
  }

  const LOGIN_AUTH_CARD_RE = /(not\s+(?:signed|logged)\s+in|signed\s*out|logged\s*out|please\s+(?:sign|log)\s*in|\bsign[-\s]?in(?:\b|$)|\blog[-\s]?in(?:\b|$)|login\s+required|login\s+method|select\s+login|choose\s+(?:a\s+)?login|oauth|unauthori[sz]ed|authentication\s+required|session\s+(?:has\s+)?expired|token\s+expired|invalid\s+(?:api[ -]?key|credentials?|token)|登录|登陆|未登录|请登录|重新登录|登录(?:已)?(?:过期|失效|超时)|选择登录|登录方式|扫码登录|授权登录|鉴权|身份认证|认证(?:失败|过期|失效))/i;
  function loginAuthCardMatches(text) {
    return !!text && LOGIN_AUTH_CARD_RE.test(String(text));
  }
  function loginAuthHintHTML(cardText) {
    if (!loginAuthCardMatches(cardText)) return "";
    const tpl = tx("collie.askLoginProxyHint", "未登录该引擎或后台未继承代理？可点左上角切换其他引擎，或在终端运行 {cmd}");
    const sentence = esc(tpl).replace("{cmd}", '<code class="ask-login-cmd">collie service sync-env</code>');
    const retryBtn = `<button type="button" class="ask-login-retry" data-act="login-retry"><svg class="ask-login-retry-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 12a8 8 0 1 1-2.34-5.66" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/><path d="M20 4v4h-4" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg><span class="ask-login-retry-label">${esc(tx("collie.askLoginRetry", "我已登录，重试"))}</span></button>`;
    return `<div class="ask-login-hint" role="note"><svg class="ask-login-ico" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9" fill="none" stroke="currentColor" stroke-width="1.8"/><path d="M12 11v5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/><circle cx="12" cy="7.6" r="1.15" fill="currentColor"/></svg><span class="ask-login-text">${sentence}</span>${retryBtn}</div>`;
  }

  // A calm decision sheet: the question as the title, the dialog's text
  // reflowed under it, the choices as a list.
  function askHTML(a, who) {
    const { q, blocks } = readDialog(a.question);
    const choices = a.choices || [];
    const body = blocks.map((b) => b.code ? `<pre class="ctx-code">${esc(b.text)}</pre>` : `<p>${esc(b.text)}</p>`).join("");
    const cardText = [a.question || "", a.screen || "",
      ...choices.map((c) => [c.text, c.label, c.desc].filter(Boolean).join(" "))].join("\n");
    const loginHint = loginAuthHintHTML(cardText);
    return `<div class="ask">
      <div class="ask-head"><span class="dot blocked"></span><span class="who">${esc(who)}</span><span>${esc(tx("collie.askNeedsConfirm", "需要你确认"))}</span><span class="spacer"></span>
      <button data-raw>${esc(showRaw ? tx("collie.askHideTerm", "收起终端") : tx("collie.askViewTerm", "查看终端"))}</button></div>
      <div class="ask-q"><div class="q">${esc(q)}</div>${body ? `<div class="ctx">${body}</div>` : ""}</div>
      ${showRaw ? `<pre class="ask-raw">${esc(a.screen)}</pre>` : ""}
      ${choices.length ? `<div class="choices">${choices.map((c, i) => `<button class="choice ${c.current ? "current" : ""}" data-choice="${i}">
          <span class="n">${esc(c.text || i + 1)}</span><span class="l">${esc(c.label)}${c.desc ? `<span class="d">${esc(c.desc)}</span>` : ""}</span></button>`).join("")}</div>
        <div class="ask-keys"><button data-k="esc">${esc(tx("collie.askEscCancel", "Esc 取消"))}</button></div>`
      : `<div class="ask-keys"><button data-k="up">↑</button><button data-k="down">↓</button><button data-k="esc">Esc</button><button class="go" data-k="enter">${esc(tx("collie.askConfirm", "确认 ↵"))}</button></div>`}
      ${loginHint}
    </div>`;
  }

  $("#live").addEventListener("mousedown", (e) => { if (e.target.closest(".ask button")) e.preventDefault(); });
  $("#live").addEventListener("click", (e) => {
    const b = e.target.closest("button");
    if (!b || !current) return;
    if (b.hasAttribute("data-raw")) { showRaw = !showRaw; if (lastLive) drawLive(lastLive); return; }
    const ask = b.closest(".ask");
    if (ask?.dataset.busy) return;
    let p;
    if (b.dataset.choice != null) {
      const c = lastLive?.approval?.choices?.[+b.dataset.choice];
      if (!c) return;
      if (c.keys?.length) p = sendKeys(c.keys);
      else if (c.text) p = sendText(c.text);
      else p = sendKeys(["enter"]);
    } else if (b.dataset.k) {
      p = sendKeys([b.dataset.k]);
    } else return;
    if (ask) {
      ask.dataset.busy = "1";
      ask.style.opacity = ".5";
      Promise.resolve(p).finally(() => setTimeout(() => { $("#live")._html = ""; }, 600));
    }
  });

  $("#kbd-toggle").addEventListener("click", () => {
    const on = $("#keys").classList.toggle("open");
    $("#kbd-toggle").classList.toggle("on", on);
  });

  // Escaped file path token (~/... or /... with extension).
  const FILE_RE = /(^|[\s`(（：，、；>;])((?:~|\/)[\w.\-+@%~\/]*\/[\w.\-+@%~]+\.[A-Za-z0-9]{1,8})(?![\w\/])/g;
  const NON_LINK_LOCAL_EXT_RE = /\.(?:plist|service|socket|timer|target|mount|path|slice|scope|sock|pid|lock|lck|dylib|so|dll|exe|dmg|pkg|deb|rpm|app|bin|o|a|class|pyc|pyo|wasm|mobileconfig|provisionprofile|xcodeproj|xcworkspace|pbxproj|icns|ttf|otf|woff2?|eot|pem|key|crt|cer|der|p12|pfx|keystore|jks|sqlite|sqlite3|db|db-shm|db-wal|swp|swo|bak|tmp)$/i;
  const NON_URL_HOST_EXT_RE = /\.(?:plist|service|socket|timer|target|mount|slice|scope|sock|pid|lock|lck|dylib|dll|exe|dmg|pkg|deb|rpm|bin|pyc|pyo|wasm|mobileconfig|xcodeproj|xcworkspace|pbxproj|icns|ttf|otf|woff2?|eot|pem|crt|cer|der|p12|pfx|keystore|jks|sqlite|sqlite3|swp|swo|bak|tmp|jsonl|yaml|yml|toml|conf|cfg|ini|env|txt|pdf|docx?|xlsx?|pptx?|csv|tsv|xml|html?|css|scss|less|tsx|jsx|mjs|cjs|cpp|hpp|java|swift|kt|vue|svelte|diff|patch|log|png|jpe?g|gif|webp|svg|bmp|ico|mp4|webm|m4v|tar|gz|tgz|bz2|xz|7z|rar)$/i;
  function isNonLinkLocalPath(rawPath) {
    const p = String(rawPath || "").trim();
    return !!p && NON_LINK_LOCAL_EXT_RE.test(p);
  }
  function isNonUrlLocalHost(hostname) {
    const h = String(hostname || "").trim().replace(/\.+$/, "");
    return !!h && NON_URL_HOST_EXT_RE.test(h);
  }

