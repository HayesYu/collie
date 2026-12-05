  // ───────────────────────────── one agent: header
  function renderHead() {
    const v = find(current);
    if (!v) {
      if (view === "pane" && current) clearDetailLive();
      return;
    }
    markSeen(v);
    const curW = findWorkerForPane(current, v);
    const isKnown = isKnownAgentPane(current, v, curW);
    const dispKind = v.kind || curW?.kind || "";
    const wLabel = agentLabelOf(v) || (isKnown ? workerLabelOf(curW) : "");
    const hasAlias = !!(isKnown && v.name && v.name !== ROUTER && wLabel && wLabel !== v.name);
    $("#d-name").textContent = v.name === ROUTER ? tx("detail.collieTerm", "Collie 的终端") : isKnown ? (wLabel || title(v)) : v.workspace_label || base(tilde(v.cwd));
    $("#d-name").title = isKnown && v.name && v.name !== ROUTER
      ? (hasAlias ? `${wLabel} (${v.name})` : tx("detail.workerNamePrefix", "名字：{name}", { name: v.name }))
      : "";
    const wid = $("#d-worker-id");
    if (wid) {
      wid.hidden = !hasAlias;
      wid.textContent = hasAlias ? v.name : "";
      wid.title = hasAlias ? tx("detail.rawNameTitle", "底层名称：{name}", { name: v.name }) : "";
    }
    $("#d-kind").textContent = isKnown && dispKind ? (KIND_LABEL[dispKind] || dispKind) : "";
    const role = (isWorker(v.name) || isActiveWorker(curW)) ? tx("side.byCollie", "Collie 派出") : "";
    $("#d-worker").hidden = !role;
    $("#d-worker").textContent = role;
    const st = $("#d-status");
    const stVal = (isKnown && !v.is_agent) ? resolveEffectiveWorkerStatus(curW, v) : effectiveAgentStatus(v);
    const stErr = (stVal === "error" || stVal === "retrying") ? effectiveAgentLastError(v, curW) : "";
    st.className = "status " + stVal;
    st.title = stErr;
    st.innerHTML = `<span class="dot ${esc(stVal)}" aria-hidden="true"></span>${esc(STATUS_LABEL[stVal] || stVal)}`;
    const ms = state.machines || [];
    const home = ms.find((m) => m.id === (v.machine || ""))?.home;
    const cwd = home && (v.cwd || "").startsWith(home) ? "~" + v.cwd.slice(home.length) : tilde(v.cwd);
    $("#d-cwd").textContent = (ms.length > 1 ? machineName(v.machine) + " · " : "") + cwd;
    const dh = $("#d-handoff");
    if (dh) dh.hidden = !(v.is_agent && !isCollieOwned(v) && v.name !== ROUTER && stVal !== "gone");
    renderWorkerModel(v);
    if (view === "pane" && $("#viewer").dataset.mode && $("#viewer").dataset.mode !== curMode()) { closeStream(); resetChat(); resetScreen(); openStream(); }
    if (view === "pane" && curMode() === "chat") syncStartupTask($("#thread"), curW?.task);
    $("#input").placeholder = v.name === ROUTER ? tx("detail.inputRouterPh", "直接在 Collie 的终端里输入…") : isKnown ? tx("detail.inputKindPh", "给 {kind} 发消息…", { kind: KIND_LABEL[dispKind] || dispKind }) : tx("detail.inputShellPh", "输入命令…");
    syncQuotaContext();
  }
  $("#d-handoff")?.addEventListener("click", () => {
    const v = find(current);
    if (!v || !v.is_agent || isCollieOwned(v) || v.name === ROUTER || effectiveAgentStatus(v) === "gone") return;
    handoffSessionToCollie({
      key: "p:" + v.pane_id,
      name: title(v),
      engine: KIND_LABEL[v.kind] || v.kind || "",
      cwdBase: v.cwd ? base(tilde(v.cwd)) : "",
      machine: v.machine ? machineName(v.machine) : "",
    });
  });

  function clearDetailModel(resetKey = false) {
    const el = $("#d-model");
    if (!el) return;
    if (resetKey) el._key = "";
    el.hidden = true;
    el.textContent = "";
    el.title = "";
  }
  function applyDetailModelDisplay(el, disp) {
    el.textContent = disp.modelStr;
    el.title = tx("detail.launchModelTitle", "启动时用的模型：{model}{effort}（之后在 agent 里换过的话这里不会变）", {
      model: disp.model || tx("collie.agentOwnSettingShort", "agent 自己的设置"),
      effort: disp.effort ? tx("collie.effortComma", "，思考强度 {effort}", { effort: disp.effort }) : "",
    });
    el.hidden = false;
  }
  async function renderWorkerModel(v) {
    const el = $("#d-model");
    if (!el) return;
    const w = !v.run && isWorker(v.name) ? sup.workers.find((x) => x.name === v.name && !x.ended) : null;
    const run = v.run || w?.run;
    const kind = normModelKind(v.run ? v.kind : w?.kind);
    const machine = v.run ? v.machine : w?.machine;
    const key = run ? [v.pane_id, kind, machine, ...run].join("|") : "";
    if (el._key === key) return;
    el._key = key;
    if (!key) { clearDetailModel(); return; }
    const isPeer = !!hubOf(v.pane_id);
    const cachedInfo = isPeer ? {} : modelInfoResolved[kind + "@" + (machine || "")];
    if (cachedInfo) {
      applyDetailModelDisplay(el, formatRunModelDisplay(run, kind, cachedInfo));
      syncQuotaContext();
      return;
    }
    if (run[0]) {
      applyDetailModelDisplay(el, formatRunModelDisplay(run, kind, {}));
    } else {
      clearDetailModel();
    }
    const info = await modelsFor(kind, machine || "").catch(() => ({}));
    if (el._key !== key) return;
    applyDetailModelDisplay(el, formatRunModelDisplay(run, kind, info));
    syncQuotaContext();
  }

  // ───────────────────────────── one agent: streams
  const TERM_SCROLLBACK = 600;
  const TERM_MIN_ROWS = 12;
  const TERM_MAX_ROWS = 80;
  let mode = store.get("mode2", "chat");
  let stream = null;
  let term = null;
  let size = { cols: 0, rows: 0 };
  let prevScreenLines = null;
  let pendingScreen = null;
  let screenFresh = true;
  let screenSeq = 0;
  let screenWriting = false;
  let screenQueuedFrame = null;
  let screenScrollRAF = 0;
  let screenBufLines = 0;
  let screenSelecting = false;
  let screenCursorOffBottom = false;

  const isKnownAgentPane = (paneId, v = find(paneId), w = findWorkerForPane(paneId, v)) =>
    !!((v && v.is_agent) || isActiveWorker(w));
  const isMetaPending = (v) => !v && !state.ok && !(state.agents?.length || state.shells?.length);
  const isBootingPane = (paneId, v = find(paneId), w = findWorkerForPane(paneId, v)) =>
    isBootingAgentWorker({ supW: w, livePane: v, liveAgent: v?.is_agent ? v : null });
  const isShell = () => { const v = find(current); return !!v && !isKnownAgentPane(current, v); };
  let shellMode = null; // a shell's own pick; never overwrites the agent default
  let detailPeekMode = "";
  const curMode = () => {
    if (isShell()) return prefs.devMode() ? (shellMode || (mode === "chat" ? "screen" : mode)) : "screen";
    if (prefs.devMode()) return mode;
    return detailPeekMode === "screen" ? "screen" : "chat";
  };
  function applyMode() {
    const m = curMode();
    const showDevTabs = prefs.devMode() || (!isShell() && detailPeekMode === "screen");
    $("#viewer").dataset.mode = m;
    $("#detail").classList.toggle("chat-mode", m === "chat");
    $("#detail").classList.toggle("shell", isShell());
    if (m === "chat") hideJump();
    const modeSeg = $("#mode-seg");
    if (modeSeg) modeSeg.hidden = !showDevTabs;
    $$("#mode-seg button").forEach((b) => {
      const on = b.dataset.mode === m;
      b.classList.toggle("on", on);
      b.setAttribute("aria-pressed", on ? "true" : "false");
      if (b.dataset.mode === "chat") b.hidden = isShell();
      if (b.dataset.mode === "log") b.hidden = !prefs.devMode();
    });
  }
  function setMode(m) {
    if (view === "pane" && isShell()) shellMode = m;
    else if (prefs.devMode()) { mode = m; store.set("mode2", m); }
    else { detailPeekMode = m === "screen" ? "screen" : ""; }
    applyMode();
    if (view === "pane" && current) { closeStream(); resetChat(); resetScreen(); openStream(); }
  }
  $$("#mode-seg button").forEach((b) => b.addEventListener("click", () => setMode(b.dataset.mode)));

  const screenNearBottom = () => {
    const buf = term?.buffer?.active;
    if (buf) return (buf.baseY - buf.viewportY) <= 2;
    const el = $("#screen");
    return el.scrollHeight - el.scrollTop - el.clientHeight < 40;
  };
  function desiredTermRows(el, paneRows, skipCachedCellH = false) {
    const fallback = Math.max(TERM_MIN_ROWS, Math.min(TERM_MAX_ROWS, paneRows || size.rows || 40));
    if (!el || !el.clientHeight) return fallback;
    const cs = typeof getComputedStyle === "function" ? getComputedStyle(el) : null;
    const padY = cs ? ((parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0)) : 0;
    const avail = el.clientHeight - padY;
    if (avail <= 0) return fallback;
    const cellH = skipCachedCellH ? 0 : (term?._core?._renderService?.dimensions?.css?.cell?.height || 0);
    const estH = cellH > 4 ? cellH : Math.max(10, Math.ceil((term?.options?.fontSize || 13) * (term?.options?.lineHeight || 1.15) * 1.18));
    return Math.max(TERM_MIN_ROWS, Math.min(TERM_MAX_ROWS, Math.floor(avail / estH)));
  }
  function handleScreenScrollChange() {
    if (curMode() !== "screen") return;
    if (screenNearBottom()) {
      hideJump();
      if (pendingScreen) { const p = pendingScreen; pendingScreen = null; drawScreen(p); }
    } else {
      $("#jump").hidden = false;
    }
  }
  function hideJump() {
    const j = $("#jump");
    if (j.hidden) return;
    const hadFocus = document.activeElement === j;
    j.hidden = true;
    if (hadFocus) (curMode() === "screen" ? $("#screen") : $("#log"))?.focus({ preventScroll: true });
  }
  let preXtermScreenFrame = null;
  let preXtermWdFrame = null;
  let xtermPromise = null;
  let katexPromise = null;
  function ensureLazyStylesheet(href, key) {
    if (typeof document === "undefined" || !document.head || typeof document.head.appendChild !== "function") return;
    if (document.querySelector?.(`link[data-lazy-css="${key}"]`)) return;
    const link = document.createElement("link");
    link.rel = "stylesheet";
    link.href = href;
    if (link.dataset) link.dataset.lazyCss = key;
    document.head.appendChild(link);
  }
  function ensureXterm() {
    if (typeof window !== "undefined" && typeof window.Terminal === "function") return Promise.resolve(window.Terminal);
    if (typeof document === "undefined" || !document.head || typeof document.head.appendChild !== "function") return Promise.resolve(null);
    if (xtermPromise) return xtermPromise;
    ensureLazyStylesheet("/vendor/xterm.css", "xterm");
    xtermPromise = new Promise((resolve, reject) => {
      const existing = document.querySelector?.('script[data-lazy-js="xterm"]');
      if (existing) {
        if (typeof window.Terminal === "function") { resolve(window.Terminal); return; }
        existing.addEventListener("load", () => resolve(window.Terminal || null), { once: true });
        existing.addEventListener("error", (e) => { xtermPromise = null; reject(e); }, { once: true });
        return;
      }
      const s = document.createElement("script");
      s.src = "/vendor/xterm.js";
      s.async = true;
      if (s.dataset) s.dataset.lazyJs = "xterm";
      s.onload = () => {
        if (typeof window.Terminal === "function") resolve(window.Terminal);
        else { xtermPromise = null; reject(new Error("xterm failed to load")); }
      };
      s.onerror = (e) => { xtermPromise = null; reject(e); };
      document.head.appendChild(s);
    });
    return xtermPromise;
  }
  function ensureKaTeX() {
    const getK = () => (typeof katex !== "undefined" ? katex : (typeof globalThis !== "undefined" ? globalThis.katex : null));
    const cur = getK();
    if (cur && typeof cur.renderToString === "function") return Promise.resolve(cur);
    if (typeof document === "undefined" || !document.head || typeof document.head.appendChild !== "function") return Promise.resolve(null);
    if (katexPromise) return katexPromise;
    ensureLazyStylesheet("/vendor/katex/katex.min.css", "katex");
    katexPromise = new Promise((resolve, reject) => {
      const existing = document.querySelector?.('script[data-lazy-js="katex"]');
      if (existing) {
        const loaded = getK();
        if (loaded && typeof loaded.renderToString === "function") { resolve(loaded); return; }
        existing.addEventListener("load", () => resolve(getK()), { once: true });
        existing.addEventListener("error", (e) => { katexPromise = null; reject(e); }, { once: true });
        return;
      }
      const s = document.createElement("script");
      s.src = "/vendor/katex/katex.min.js";
      s.async = true;
      if (s.dataset) s.dataset.lazyJs = "katex";
      s.onload = () => {
        const loaded = getK();
        if (loaded && typeof loaded.renderToString === "function") resolve(loaded);
        else { katexPromise = null; reject(new Error("KaTeX failed to load")); }
      };
      s.onerror = (e) => { katexPromise = null; reject(e); };
      document.head.appendChild(s);
    });
    return katexPromise;
  }

  function resetScreen() {
    screenSeq++;
    screenWriting = false;
    screenQueuedFrame = null;
    preXtermScreenFrame = null;
    if (screenScrollRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(screenScrollRAF);
      screenScrollRAF = 0;
    }
    prevScreenLines = null;
    pendingScreen = null;
    screenFresh = true;
    screenBufLines = 0;
    screenSelecting = false;
    screenCursorOffBottom = false;
    size = { cols: 0, rows: 0 };
    hideJump();
    if (term) {
      term.reset();
      const el = $("#screen");
      if (el) { el.scrollTop = 0; el.scrollLeft = 0; }
    }
  }

  const TERM_LINK_RE = /https?:\/\/[^\s<>"'`\x00-\x1f\x7f\u3000-\u303f\uff00-\uffef\u4e00-\u9fff]+/gi;
  function termCursorBlink() {
    return !(typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches);
  }
  function stripTermAnsi(s) {
    return String(s || "").replace(/\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])/g, "");
  }
  function termCharWidth(cp) {
    if (cp < 0x20 || (cp >= 0x7f && cp < 0xa0)) return 0;
    if (
      (cp >= 0x0300 && cp <= 0x036f) ||
      (cp >= 0x200b && cp <= 0x200f) ||
      (cp >= 0xfe00 && cp <= 0xfe0f) ||
      (cp >= 0xe0100 && cp <= 0xe01ef)
    ) return 0;
    if (
      cp >= 0x1100 && (
        cp <= 0x115f || cp === 0x2329 || cp === 0x232a ||
        (cp >= 0x2e80 && cp <= 0xa4cf && cp !== 0x303f) ||
        (cp >= 0xac00 && cp <= 0xd7a3) ||
        (cp >= 0xf900 && cp <= 0xfaff) ||
        (cp >= 0xfe10 && cp <= 0xfe19) ||
        (cp >= 0xfe30 && cp <= 0xfe6f) ||
        (cp >= 0xff00 && cp <= 0xff60) ||
        (cp >= 0xffe0 && cp <= 0xffe6) ||
        (cp >= 0x1f300 && cp <= 0x1faff) ||
        (cp >= 0x20000 && cp <= 0x3fffd)
      )
    ) return 2;
    return 1;
  }
  function termDisplayWidth(line) {
    const plain = stripTermAnsi(line);
    let w = 0;
    for (const ch of plain) w += termCharWidth(ch.codePointAt(0));
    return w;
  }
  function screenCursorEndCol(line, cols) {
    const maxCol = Math.max(1, cols || 120);
    return Math.min(maxCol, Math.max(1, termDisplayWidth(line) + 1));
  }
  function resolveScreenCursor(lines, visRows, cols, cursor, alreadyAtLastLineEnd) {
    const N = lines.length;
    const vpStart = Math.max(0, N - visRows);
    const lastVpRow = Math.max(1, N - vpStart);
    const maxCol = Math.max(1, cols || 120);
    if (cursor && typeof cursor === "object") {
      if (cursor.visible === false) return { seq: "", offBottom: false };
      if (Number.isFinite(cursor.row) && Number.isFinite(cursor.col)) {
        const r = Math.max(1, Math.min(visRows, Math.trunc(cursor.row)));
        const c = Math.max(1, Math.min(maxCol, Math.trunc(cursor.col)));
        return { seq: `\x1b[${r};${c}H\x1b[?25h`, offBottom: r !== lastVpRow };
      }
    }
    if (alreadyAtLastLineEnd) return { seq: "\x1b[?25h", offBottom: false };
    const endCol = screenCursorEndCol(lines[N - 1] || "", maxCol);
    return { seq: `\x1b[${lastVpRow};${endCol}H\x1b[?25h`, offBottom: false };
  }
  function isTermCopyShortcut(e) {
    if (!e || e.altKey) return false;
    const k = typeof e.key === "string" ? e.key.toLowerCase() : "";
    if (k !== "c") return false;
    if (e.metaKey && !e.ctrlKey && !e.shiftKey) return true;
    if (e.ctrlKey && !e.metaKey) return true;
    return false;
  }
  function copyTermSelection(sel) {
    const text = String(sel || "").replace(/\r\n/g, "\n");
    if (!text) return false;
    Promise.resolve(copyText(text)).then((ok) => {
      if (ok) toast(tx("common.copied", "已复制"));
    });
    return true;
  }
  function trimTermUrlTail(raw) {
    let url = raw;
    while (url.length > 0) {
      const last = url[url.length - 1];
      if (/[.,;:!?'"`>»]/.test(last)) {
        url = url.slice(0, -1);
        continue;
      }
      if (last === ")" || last === "]" || last === "}") {
        const open = last === ")" ? "(" : last === "]" ? "[" : "{";
        let opens = 0, closes = 0;
        for (let i = 0; i < url.length; i++) {
          if (url[i] === open) opens++;
          else if (url[i] === last) closes++;
        }
        if (closes > opens) {
          url = url.slice(0, -1);
          continue;
        }
      }
      break;
    }
    return url;
  }
  function readTermBufferLine(line) {
    if (!line) return { text: "", startCol: null, endCol: null };
    if (typeof line.getCell === "function" && typeof line.length === "number") {
      let text = "";
      const startCol = [];
      const endCol = [];
      for (let col = 0; col < line.length; col++) {
        const cell = line.getCell(col);
        if (!cell) break;
        const w = typeof cell.getWidth === "function" ? cell.getWidth() : 1;
        if (w === 0) continue;
        const ch = (typeof cell.getChars === "function" ? cell.getChars() : "") || " ";
        for (let i = 0; i < ch.length; i++) {
          startCol.push(col);
          endCol.push(col + Math.max(1, w) - 1);
        }
        text += ch;
      }
      text = text.replace(/\s+$/, "");
      return { text, startCol, endCol };
    }
    const text = typeof line.translateToString === "function" ? line.translateToString(true) : String(line || "");
    return { text, startCol: null, endCol: null };
  }
  function extractTermLinks(t, bufferLineNumber) {
    const buf = t?.buffer?.active;
    const line = buf && typeof buf.getLine === "function" ? buf.getLine(bufferLineNumber - 1) : null;
    if (!line) return undefined;
    const { text, startCol, endCol } = readTermBufferLine(line);
    if (!text || !/https?:\/\//i.test(text)) return undefined;
    const links = [];
    TERM_LINK_RE.lastIndex = 0;
    let m;
    while ((m = TERM_LINK_RE.exec(text)) !== null) {
      const trimmed = trimTermUrlTail(m[0]);
      const parsedUrl = trimmed ? parseSafeExternalUrl(trimmed) : null;
      if (!parsedUrl || isNonUrlLocalHost(parsedUrl.hostname)) continue;
      const startIdx = m.index;
      const endIdx = startIdx + trimmed.length;
      const sx = startCol ? (startCol[startIdx] + 1) : (termDisplayWidth(text.slice(0, startIdx)) + 1);
      const ex = endCol ? (endCol[endIdx - 1] + 1) : termDisplayWidth(text.slice(0, endIdx));
      if (sx < 1 || ex < sx) continue;
      links.push({
        range: { start: { x: sx, y: bufferLineNumber }, end: { x: ex, y: bufferLineNumber } },
        text: trimmed,
        decorations: { pointerCursor: true, underline: true },
        activate(ev, url) {
          if (ev && typeof ev.button === "number" && ev.button !== 0) return;
          if (t.hasSelection?.()) return;
          openSafeExternalUrl(url);
        },
      });
    }
    return links.length ? links : undefined;
  }
  function bindTermUX(t, el, { setSelecting, isSelecting, onClearSelection }) {
    t.attachCustomKeyEventHandler?.((e) => {
      const isCopy = isTermCopyShortcut(e);
      const isCtrlShiftC = !!(e && e.ctrlKey && e.shiftKey && !e.metaKey && !e.altKey && typeof e.key === "string" && e.key.toLowerCase() === "c");
      if (isCopy && t.hasSelection?.()) {
        if (e.type === "keydown") {
          const sel = t.getSelection?.() || "";
          if (sel) {
            e.preventDefault?.();
            e.stopPropagation?.();
            copyTermSelection(sel);
          }
        }
        return false;
      }
      if (isCtrlShiftC) return false;
      return true;
    });
    t.registerLinkProvider?.({
      provideLinks(bufferLineNumber, cb) {
        cb(extractTermLinks(t, bufferLineNumber));
      },
    });
    const startSel = (e) => {
      if (e && typeof e.button === "number" && e.button !== 0) return;
      setSelecting(true);
    };
    const endSel = () => {
      if (!isSelecting()) return;
      setSelecting(false);
      const flush = () => {
        if (!isSelecting() && !t.hasSelection?.()) onClearSelection();
      };
      if (typeof queueMicrotask === "function") queueMicrotask(flush);
      else flush();
    };
    el?.addEventListener?.("mousedown", startSel, { passive: true });
    addEventListener("mouseup", endSel, { passive: true });
    addEventListener("blur", endSel, { passive: true });
    t.onSelectionChange?.(() => {
      if (!isSelecting() && !t.hasSelection?.()) onClearSelection();
    });
    matchMedia("(prefers-reduced-motion: reduce)")?.addEventListener?.("change", () => {
      t.options.cursorBlink = termCursorBlink();
    });
  }
  document.addEventListener("keydown", (e) => {
    if (e.defaultPrevented || !isTermCopyShortcut(e)) return;
    const ae = document.activeElement;
    if (ae && (ae === term?.textarea || ae === wdTerm?.textarea)) return;
    if (ae && (ae.tagName === "INPUT" || ae.tagName === "TEXTAREA" || ae.tagName === "SELECT" || ae.isContentEditable)) return;
    const domSel = typeof window !== "undefined" ? window.getSelection?.() : null;
    if (domSel && domSel.toString() && !domSel.anchorNode?.parentElement?.closest?.(".xterm")) return;
    const activeTerm = (activeWorkerKey && curWdMode() === "screen" && wdTerm?.hasSelection?.())
      ? wdTerm
      : (view === "pane" && curMode() === "screen" && term?.hasSelection?.())
        ? term
        : null;
    if (!activeTerm) return;
    const sel = activeTerm.getSelection?.() || "";
    if (!sel) return;
    e.preventDefault();
    copyTermSelection(sel);
  });

  function ensureTerm() {
    if (term || !window.Terminal) return;
    const css = getComputedStyle(document.documentElement);
    const el = $("#screen");
    term = new Terminal({
      cols: 120, rows: desiredTermRows(el, 40), fontFamily: css.getPropertyValue("--mono"), fontSize: 13, lineHeight: 1.15,
      cursorBlink: termCursorBlink(), scrollback: TERM_SCROLLBACK, allowTransparency: true, theme: termTheme(),
      linkHandler: {
        activate(ev, url) {
          if (ev && typeof ev.button === "number" && ev.button !== 0) return;
          if (term?.hasSelection?.()) return;
          openSafeExternalUrl(url);
        },
      },
    });
    term.attachCustomWheelEventHandler((e) => {
      if (Math.abs(e.deltaX) > Math.abs(e.deltaY)) return false;
      if (!term?.buffer?.active?.baseY) return false;
      return true;
    });
    let touchStartX = 0, touchStartY = 0, touchAxis = "";
    el.addEventListener("touchstart", (e) => {
      if (e.touches.length !== 1) return;
      touchStartX = e.touches[0].pageX;
      touchStartY = e.touches[0].pageY;
      touchAxis = "";
    }, { capture: true, passive: true });
    el.addEventListener("touchmove", (e) => {
      if (e.touches.length !== 1) return;
      if (!touchAxis) {
        const dx = Math.abs(e.touches[0].pageX - touchStartX);
        const dy = Math.abs(e.touches[0].pageY - touchStartY);
        if (dx > 6 || dy > 6) touchAxis = dx > dy ? "x" : "y";
      }
      if (touchAxis === "x" || !term?.buffer?.active?.baseY) e.stopPropagation();
    }, { capture: true, passive: true });
    term.open(el);
    term.onData(typeIntoPane);
    term.onScroll(handleScreenScrollChange);
    el.querySelector(".xterm-viewport")?.addEventListener("scroll", handleScreenScrollChange, { passive: true });
    bindTermUX(term, el, {
      setSelecting: (v) => { screenSelecting = v; },
      isSelecting: () => screenSelecting,
      onClearSelection: () => {
        if (pendingScreen && curMode() === "screen") {
          const p = pendingScreen;
          pendingScreen = null;
          drawScreen(p);
        }
      },
    });
    el.addEventListener("click", () => { if (!term.hasSelection()) term.focus(); });
    term.textarea?.setAttribute("enterkeyhint", "enter");
    term.textarea?.addEventListener("focus", () => $("#viewer").classList.add("typing"));
    term.textarea?.addEventListener("blur", () => $("#viewer").classList.remove("typing"));
    matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => { term.options.theme = termTheme(); });
    addEventListener("collie:theme", () => { term.options.theme = termTheme(); });
    if (typeof ResizeObserver === "function") {
      let fitRAF = 0;
      const ro = new ResizeObserver(() => {
        if (view !== "pane" || curMode() !== "screen" || !size.cols) return;
        if (fitRAF) return;
        const run = () => { fitRAF = 0; if (view === "pane" && curMode() === "screen") fitTerm(); };
        if (typeof requestAnimationFrame === "function") fitRAF = requestAnimationFrame(run);
        else run();
      });
      try { ro.observe(el); } catch {}
    }
  }
  function termTheme() {
    const cs = getComputedStyle(document.documentElement);
    const fg = cs.getPropertyValue("--term-fg").trim();
    const bg = cs.getPropertyValue("--term-bg").trim();
    return {
      background: "rgba(0,0,0,0)",
      foreground: fg,
      cursor: fg,
      ...(bg ? { cursorAccent: bg } : {}),
      selectionBackground: "rgba(127,127,127,.3)",
    };
  }
  const narrowScreen = matchMedia("(max-width: 760px)");
  narrowScreen.addEventListener?.("change", () => {
    if (view !== "collie") return;
    const sc = viewScroller("collie");
    const nearBot = isCollieNearBottom(sc);
    if (narrowScreen.matches && openInlineDecisionId && !activeThreadRoot) {
      const id = openInlineDecisionId;
      const wasInlineFocused = isInlineInputEl(document.activeElement) && document.activeElement.dataset.inlineInput === id;
      const target = chatEntries().find((x) => x.id === id);
      const keepSnap = !nearBot ? (captureEntryAnchor(sc, id) || captureColliePos(sc)) : null;
      if (keepSnap) keepSnap.atBottom = false;
      openInlineDecisionId = null;
      lastInlineFocusMeta = null;
      if (target) {
        setReply(target, { mode: "supplement", focus: false });
        const inp = $("#super-input");
        if (inp && !inp.value.trim()) {
          inp.value = getInlineDraft(id);
          grow(inp);
        }
      }
      renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
      if (wasInlineFocused) {
        const inp = $("#super-input");
        if (inp) {
          inp.focus?.({ preventScroll: true });
          const end = String(inp.value || "").length;
          inp.setSelectionRange?.(end, end);
        }
      }
    } else if (!narrowScreen.matches && replyTo?.mode === "supplement" && replyTo.entry) {
      const id = replyTo.entry;
      const inp = $("#super-input");
      const wasComposerFocused = !!inp && document.activeElement === inp;
      if (inp) {
        setInlineDraft(id, inp.value);
        inp.value = "";
        grow(inp);
      }
      const keepSnap = !nearBot ? (captureEntryAnchor(sc, id) || captureColliePos(sc)) : null;
      if (keepSnap) keepSnap.atBottom = false;
      setReply(null);
      openInlineDecisionId = id;
      renderSuper(keepSnap ? { restore: keepSnap, once: true } : undefined);
      if (wasComposerFocused) {
        focusInlineDecisionInput(id, { inDrawer: false });
      }
    }
  });
  function fitTerm() {
    if (!term || !size.cols) return;
    const el = $("#screen"), was = screenNearBottom();
    if (!el || !el.clientWidth) return;
    const pad = parseFloat(getComputedStyle(el).paddingLeft) * 2;
    const fitW = Math.floor(((el.clientWidth - pad) / size.cols / 0.602) * 2) / 2;
    const overview = store.get("term-overview", false);
    const fs = narrowScreen.matches && !overview ? Math.min(14, Math.max(fitW, 11)) : Math.max(4.5, Math.min(14, fitW));
    const fsChanged = term.options.fontSize !== fs;
    if (fsChanged) term.options.fontSize = fs;
    const wantRows = desiredTermRows(el, size.rows, fsChanged);
    const rowsChanged = term.rows !== wantRows;
    if (rowsChanged && !screenWriting && !screenSelecting && !term.hasSelection?.() && prevScreenLines) {
      const replay = { text: prevScreenLines.join("\n"), cols: size.cols, rows: size.rows };
      prevScreenLines = null;
      drawScreen(replay, was ? { atBottom: true } : { atBottom: false, termLine: term.buffer?.active?.viewportY || 0 });
    } else if (fsChanged && was) {
      term.scrollToBottom?.();
      hideJump();
    }
    $("#term-fit").textContent = overview ? tx("detail.termFitZoom", "放大") : tx("detail.termFitOverview", "全览");
    $("#term-fit").hidden = !narrowScreen.matches || fitW >= 11;
  }
  let fitTermResizeRAF = 0;
  addEventListener("resize", () => {
    if (view !== "pane" || curMode() !== "screen" || !term || !size.cols) return;
    if (fitTermResizeRAF) return;
    if (typeof requestAnimationFrame === "function") {
      fitTermResizeRAF = requestAnimationFrame(() => {
        fitTermResizeRAF = 0;
        if (view === "pane" && curMode() === "screen") fitTerm();
      });
    } else {
      fitTerm();
    }
  }, { passive: true });
  $("#term-fit").addEventListener("click", () => { store.set("term-overview", !store.get("term-overview", false)); fitTerm(); });
  $("#term-kbd").addEventListener("click", () => term?.focus());

  function attachPaneStreamRecovery(es, id, modeName) {
    es.onopen = () => {
      if (stream === es) streamRetryAttempt = 0;
    };
    es.onerror = async () => {
      if (stream !== es || es.readyState !== esClosedState()) return;
      try { await api("/api/session"); } catch {}
      if (stream !== es || isLoginVisible() || view !== "pane" || current !== id || curMode() !== modeName) return;
      if (streamRetryTimer) return;
      const delay = Math.min(15000, 1500 * Math.pow(2, Math.min(streamRetryAttempt, 3)));
      streamRetryAttempt++;
      streamRetryTimer = setTimeout(() => {
        streamRetryTimer = 0;
        if (stream === es && !isLoginVisible() && !document.hidden && view === "pane" && current === id && curMode() === modeName) {
          try { es.close(); } catch {}
          stream = null;
          openStream();
        }
      }, delay);
    };
  }
  function openStream(restore = null) {
    const id = current;
    applyMode();
    const m = curMode();
    if (m === "chat") return openChat(id, restore);
    if (streamRetryTimer) { clearTimeout(streamRetryTimer); streamRetryTimer = 0; }
    if (stream) { try { stream.close(); } catch {} stream = null; }
    if (m === "screen") {
      ensureTerm();
      if (!term && !window.Terminal) {
        ensureXterm().then(() => {
          if (id === current && view === "pane" && curMode() === "screen") {
            ensureTerm();
            if (preXtermScreenFrame) {
              const pf = preXtermScreenFrame;
              preXtermScreenFrame = null;
              drawScreen(pf.f, pf.restore);
            }
          }
        }).catch(() => {});
      }
    }
    let pendingRestore = restore && !restore.atBottom ? restore : null;
    const es = openES(paneURL(id, "stream") + "?mode=" + m);
    stream = es;
    attachPaneStreamRecovery(es, id, m);
    es.addEventListener("frame", (e) => {
      if (id !== current || stream !== es) return;
      const f = JSON.parse(e.data);
      if (m === "screen") drawScreen(f, pendingRestore);
      else drawLog(f.text, pendingRestore);
      pendingRestore = null;
    });
    es.addEventListener("gone", () => { if (stream !== es) return; clearDetailLive(); $("#gone").hidden = false; closeStream(); });
  }
  function closeStream() {
    clearStartupFallback($("#thread"));
    if (streamRetryTimer) { clearTimeout(streamRetryTimer); streamRetryTimer = 0; }
    streamRetryAttempt = 0;
    paneOpenSeq++;
    screenSeq++;
    screenWriting = false;
    screenQueuedFrame = null;
    if (screenScrollRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(screenScrollRAF);
      screenScrollRAF = 0;
    }
    stream?.close();
    stream = null;
    term?.blur();
  }

  function computeScreenDelta(prevLines, lines, visRows, cols = 120, cursor = null, prevCursorOffBottom = false) {
    const N = lines.length;
    if (!prevLines || !prevLines.length) {
      const cur = resolveScreenCursor(lines, visRows, cols, cursor, true);
      return {
        kind: "full",
        out: "\x1b[?25l\x1b[?7l\x1b[0m" + lines.join("\r\n\x1b[0m") + cur.seq,
        bufLines: Math.min(visRows + TERM_SCROLLBACK, N),
        cursorOffBottom: cur.offBottom,
      };
    }
    const M = prevLines.length;
    // 1. Exact equality fast path.
    if (M === N) {
      let firstDiff = -1;
      for (let i = 0; i < N; i++) {
        if (prevLines[i] !== lines[i]) { firstDiff = i; break; }
      }
      if (firstDiff === -1) {
        if (cursor && typeof cursor === "object") {
          const cur = resolveScreenCursor(lines, visRows, cols, cursor, false);
          if (cur.seq) {
            return { kind: "patch", out: "\x1b[?25l\x1b[?7l" + cur.seq, bufLines: screenBufLines, cursorOffBottom: cur.offBottom };
          }
        }
        return { kind: "noop", out: "", bufLines: screenBufLines, cursorOffBottom: prevCursorOffBottom };
      }
      const vpStart = Math.max(0, N - visRows);
      if (firstDiff >= vpStart) {
        let patches = "";
        let lastRowPatched = false;
        for (let i = firstDiff; i < N; i++) {
          if (prevLines[i] !== lines[i]) {
            const vpRow = (i - vpStart) + 1;
            patches += `\x1b[${vpRow};1H\x1b[0m\x1b[2K${lines[i]}`;
            if (i === N - 1) lastRowPatched = true;
          }
        }
        const cur = resolveScreenCursor(lines, visRows, cols, cursor, lastRowPatched);
        return {
          kind: "patch",
          out: `\x1b[?25l\x1b[?7l${patches}${cur.seq}`,
          bufLines: screenBufLines,
          cursorOffBottom: cur.offBottom,
        };
      }
    }
    // 2. Pure growth / tail append (same prefix up to M - 1).
    if (N >= M) {
      let prefixOk = true;
      for (let i = 0; i < M - 1; i++) {
        if (prevLines[i] !== lines[i]) { prefixOk = false; break; }
      }
      if (prefixOk) {
        let body = "";
        if (prevCursorOffBottom) {
          body += `\x1b[${Math.min(M, visRows)};1H`;
        }
        if (prevLines[M - 1] !== lines[M - 1]) {
          body += `\r\x1b[0m\x1b[2K${lines[M - 1]}`;
        }
        if (N > M) {
          body += "\r\n\x1b[0m" + lines.slice(M).join("\r\n\x1b[0m");
        }
        if (!body) {
          return { kind: "noop", out: "", bufLines: screenBufLines, cursorOffBottom: prevCursorOffBottom };
        }
        const cur = resolveScreenCursor(lines, visRows, cols, cursor, true);
        return {
          kind: "append",
          out: "\x1b[?25l\x1b[?7l" + body + cur.seq,
          bufLines: Math.min(visRows + TERM_SCROLLBACK, screenBufLines + (N - M)),
          cursorOffBottom: cur.offBottom,
        };
      }
    }
    // 3. Sliding rolling-window overlap (e.g. 500-line tail advanced by `shift` lines).
    const minOverlap = Math.min(4, Math.max(1, Math.floor(M / 2)));
    if (M >= 4 && N >= minOverlap) {
      const h0 = lines[0], h1 = lines[1];
      const maxShift = M - minOverlap;
      for (let shift = 1; shift <= maxShift; shift++) {
        if (prevLines[shift] !== h0 || prevLines[shift + 1] !== h1) continue;
        const overlap = M - shift;
        if (overlap > N) continue;
        let match = true;
        for (let i = 2; i < overlap - 1; i++) {
          if (prevLines[shift + i] !== lines[i]) { match = false; break; }
        }
        if (!match) continue;
        const lastSame = prevLines[M - 1] === lines[overlap - 1];
        let body = "";
        if (prevCursorOffBottom) body += `\x1b[${Math.min(M, visRows)};1H`;
        if (!lastSame) body += `\r\x1b[0m\x1b[2K${lines[overlap - 1]}`;
        if (N > overlap) body += "\r\n\x1b[0m" + lines.slice(overlap).join("\r\n\x1b[0m");
        if (!body) return { kind: "noop", out: "", bufLines: screenBufLines, cursorOffBottom: prevCursorOffBottom };
        const cur = resolveScreenCursor(lines, visRows, cols, cursor, true);
        return {
          kind: "append",
          out: "\x1b[?25l\x1b[?7l" + body + cur.seq,
          bufLines: Math.min(visRows + TERM_SCROLLBACK, screenBufLines + (N - overlap)),
          cursorOffBottom: cur.offBottom,
        };
      }
    }
    // 4. Fallback: full reset + write into scrollback buffer (still renders only `visRows` DOM rows).
    const cur = resolveScreenCursor(lines, visRows, cols, cursor, true);
    return {
      kind: "full",
      out: "\x1b[?25l\x1b[?7l\x1b[0m" + lines.join("\r\n\x1b[0m") + cur.seq,
      bufLines: Math.min(visRows + TERM_SCROLLBACK, N),
      cursorOffBottom: cur.offBottom,
    };
  }

  function drawScreen(f, restore = null) {
    if (!term) {
      if (typeof window !== "undefined" && !window.Terminal) {
        preXtermScreenFrame = { f, restore };
        ensureXterm().then(() => {
          if (view === "pane" && curMode() === "screen") {
            ensureTerm();
            if (term && preXtermScreenFrame) {
              const pf = preXtermScreenFrame;
              preXtermScreenFrame = null;
              drawScreen(pf.f, pf.restore);
            }
          }
        }).catch(() => {});
      }
      return;
    }
    if (!screenFresh && (screenSelecting || term.hasSelection?.())) {
      pendingScreen = f;
      return;
    }
    // Coalesce bursty frames while xterm is still flushing an in-flight write.
    if (screenWriting && !restore) {
      screenQueuedFrame = f;
      return;
    }
    const el = $("#screen");
    const stick = restore ? !!restore.atBottom : (screenFresh || screenNearBottom());
    const raw = (f.text || "").replace(/\r\n/g, "\n").replace(/\r/g, "");
    const lines = raw ? raw.split("\n") : [""];
    if (!stick && prevScreenLines) {
      const check = Math.min(6, prevScreenLines.length);
      const sameHead = lines.length >= prevScreenLines.length &&
        prevScreenLines.slice(0, check).every((l, i) => lines[i] === l);
      if (!sameHead) {
        pendingScreen = f;
        $("#jump").hidden = false;
        return;
      }
    }
    pendingScreen = null;
    const savedLine = restore && !restore.atBottom && typeof restore.termLine === "number"
      ? restore.termLine
      : (term.buffer?.active?.viewportY ?? 0);
    const cols = f.cols || size.cols || 120;
    const paneRows = f.rows || size.rows || 40;
    const dimChanged = cols !== size.cols || paneRows !== size.rows;
    if (dimChanged) size = { cols, rows: paneRows };
    const prevFs = term.options.fontSize;
    if (dimChanged) fitTerm();
    const visRows = desiredTermRows(el, paneRows, term.options.fontSize !== prevFs);
    const needResize = cols !== term.cols || visRows !== term.rows;
    const delta = (!prevScreenLines || needResize)
      ? computeScreenDelta(null, lines, visRows, cols, f.cursor, false)
      : computeScreenDelta(prevScreenLines, lines, visRows, cols, f.cursor, screenCursorOffBottom);

    if (delta.kind === "full") {
      if (prevScreenLines || needResize) term.reset();
      if (needResize) term.resize(cols, visRows);
    }

    prevScreenLines = lines;
    screenFresh = false;
    screenBufLines = delta.bufLines;
    screenCursorOffBottom = !!delta.cursorOffBottom;

    const applyScroll = () => {
      const buf = term?.buffer?.active;
      if (stick) {
        if (buf && buf.viewportY !== buf.baseY) term.scrollToBottom?.();
        hideJump();
      } else {
        if (buf && buf.viewportY !== savedLine) term.scrollToLine?.(savedLine);
        if (screenNearBottom()) hideJump(); else $("#jump").hidden = false;
      }
    };

    if (delta.kind === "noop" || !delta.out) {
      applyScroll();
      return;
    }

    const seq = screenSeq;
    screenWriting = true;
    term.write(delta.out, () => {
      if (seq !== screenSeq) return;
      screenWriting = false;
      applyScroll();
      if (screenQueuedFrame) {
        const nextF = screenQueuedFrame;
        screenQueuedFrame = null;
        if (typeof requestAnimationFrame === "function") {
          if (screenScrollRAF && typeof cancelAnimationFrame === "function") cancelAnimationFrame(screenScrollRAF);
          screenScrollRAF = requestAnimationFrame(() => {
            screenScrollRAF = 0;
            if (seq === screenSeq && curMode() === "screen") drawScreen(nextF);
          });
        } else {
          drawScreen(nextF);
        }
      }
    });
  }
  function cleanLog(text) {
    return text.split("\n").map((l) => l.replace(/\s+$/, ""))
      .map((l) => (/^\s*[─━═\-]{16,}\s*$/.test(l) ? "────────────────" : l))
      .join("\n").replace(/\n{3,}/g, "\n\n").trim() + "\n";
  }
  function drawLog(text, restore = null) {
    const el = $("#log");
    const atBottom = restore ? !!restore.atBottom : (el.scrollHeight - el.scrollTop - el.clientHeight < 40);
    el.textContent = cleanLog(text);
    if (restore && !restore.atBottom) {
      restoreSimpleScroll(el, restore);
      if (el.scrollHeight - el.scrollTop - el.clientHeight < 40) hideJump(); else $("#jump").hidden = false;
      return;
    }
    if (atBottom) { el.scrollTop = el.scrollHeight; hideJump(); } else $("#jump").hidden = false;
  }
  $("#screen").addEventListener("scroll", () => {
    if (curMode() !== "screen" || term?.buffer?.active) return;
    handleScreenScrollChange();
  }, { passive: true });
  $("#log").addEventListener("scroll", () => {
    if (curMode() !== "log") return;
    const el = $("#log");
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 40) hideJump(); else $("#jump").hidden = false;
  }, { passive: true });
  $("#jump").addEventListener("click", () => {
    if (curMode() === "screen") {
      if (term?.scrollToBottom) term.scrollToBottom();
      else { const el = $("#screen"); el.scrollTop = el.scrollHeight; }
      hideJump();
      if (pendingScreen) { const p = pendingScreen; pendingScreen = null; drawScreen(p); }
    } else {
      const el = $("#log");
      el.scrollTop = el.scrollHeight;
      hideJump();
    }
  });

  // ───────────────────────────── one agent: conversation
  let showRaw = false;
  function clearDetailLive() {
    lastLive = null;
    const box = $("#live");
    if (box) { box.hidden = true; box.innerHTML = ""; box._html = ""; }
    $("#thread")?.classList?.remove("asking");
  }
  function resetChat(opts = null) {
    const th = $("#thread");
    clearStartupFallback(th);
    stopTlLiveTicker(th);
    if (!opts?.preserveBriefPref) {
      cancelBriefAutoCollapse(th);
      th._taskBriefManualState = null;
      th._startupBriefAutoExpanded = false;
      th._hadRealProgress = false;
    } else if (th._hadRealProgress) {
      cancelBriefAutoCollapse(th);
      th._startupBriefAutoExpanded = false;
    }
    th.innerHTML = "";
    clearDetailLive();
    cancelThreadStreamPacer(th);
    th._streamSeenSegs = null;
    stopStreamBottomFollow(th);
    cancelThreadScrollPin(th);
    clearEarlierLoadTimers(th);
    th._hasInitialTaskAtTop = false;
    th._earlierIdentity = "";
    th._pendingReconnectAnchor = null;
    const keepTl = opts?.preserveTlState ? th._tlState : null;
    clearTimeout(th._chunkTimer);
    th._chunkTimer = 0;
    th._chunking = false;
    th._backfilling = false;
    th._startBackfill = null;
    th._fillViewportTail = null;
    th._chunkState = null;
    th._renderedCacheKey = "";
    th._rawMsgsSig = "";
    th._tailCacheKey = "";
    th._tailRawSig = "";
    th._sig = ""; th._dataSigAll = ""; th._msgs = null; th._blocks = null; th._turnIds = null; th._turnDataSigs = null; th._turnContentKeys = null; th._tlState = keepTl; th._hasRunningStep = false; th._isEnded = false; th._lastLiveWorking = undefined; th._lastLiveWaiting = undefined; th._older = null; th._restore = null; th._expandedPromptKeys = null; th._openCompactKeys = null; showRaw = false;
  }
  function openChat(id, restore = null) {
    if (streamRetryTimer) { clearTimeout(streamRetryTimer); streamRetryTimer = 0; }
    if (stream) { try { stream.close(); } catch {} stream = null; }
    const cacheKey = "p:" + id;
    const es = openES(paneURL(id, "chat"));
    stream = es;
    attachPaneStreamRecovery(es, id, "chat");
    const alive = () => id === current && curMode() === "chat" && stream === es;
    const th = $("#thread");
    let receivedPatch = false;
    es.addEventListener("reset", () => {
      if (!alive()) return;
      if (!receivedPatch && ((th._renderedCacheKey === cacheKey && !!(th._blocks || th._sig)) || (th._tailCacheKey === cacheKey && !!th._chunking))) {
        th._msgs = null;
        th._base = undefined;
        th._older = null;
        th._olderEarlier = 0;
        return;
      }
      if (receivedPatch) clearThreadEarlierCache(cacheKey);
      resetChat({ preserveBriefPref: true, preserveTlState: true });
    });
    clearStartupFallback(th);
    resetEarlier(th, (c) => paneURL(id, "earlier") + "?before=" + c, cacheKey);
    th._restore = restore && !restore.atBottom ? restore : null;
    th._redraw = () => alive() && drawThread(threadMsgs(th), th, undefined, { cacheKey });
    if (!th._msgs && !(th._renderedCacheKey === cacheKey && th._sig)) primeThread(th, cacheKey);
    const showPane = (msgs) => {
      keepThread(cacheKey, msgs);
      keepThreadPlan(cacheKey, th._serverPlan || null);
      if (th._older && th._older.length) keepThreadEarlier(cacheKey, msgs, earlierCursor(th));
      drawThread(msgs, th, undefined, { cacheKey });
      if (!th._chunking) th._renderedCacheKey = cacheKey;
    };
    let metaAgent = false;
    es.addEventListener("meta", (e) => {
      if (!alive()) return;
      const meta = JSON.parse(e.data);
      const v = find(id);
      const w = findWorkerForPane(id, v);
      metaAgent = !!(meta && meta.kind && meta.status !== "shell");
      if (meta && meta.structured === true) {
        if (th._startup?.timer) {
          clearTimeout(th._startup.timer);
          th._startup.timer = 0;
        }
        return;
      }
      if (meta && meta.structured === false && !th._msgs?.length && (isKnownAgentPane(id, v, w) || metaAgent || isMetaPending(v))) {
        scheduleStartupFallback(th, {
          task: w?.task || "",
          paneId: id,
          scope: "detail",
          isAlive: alive,
          liveAgent: (v && v.is_agent) ? v : { status: w?.status || (meta?.status && meta.status !== "shell" ? meta.status : "starting"), created_at: w?.created_at },
          supW: w,
        });
        renderStartupPlaceholder(th, w?.task || "");
      }
    });
    es.addEventListener("patch", (e) => {
      if (!alive()) return;
      receivedPatch = true;
      showPane(applyPatch(th, JSON.parse(e.data)));
    });
    es.addEventListener("messages", (e) => {
      if (!alive()) return;
      receivedPatch = true;
      showPane(JSON.parse(e.data));
    }); // an older computer
    es.addEventListener("log", (e) => {
      if (!alive()) return;
      const d = JSON.parse(e.data);
      drawFallback(d.text, { isAlive: alive, paneId: id, metaAgent, alert: d.alert, bootOnly: d.boot_only });
    });
    es.addEventListener("live", (e) => alive() && drawLive(JSON.parse(e.data)));
    es.addEventListener("gone", () => { if (!alive()) return; flushThreadStreamPacer(th); clearStartupFallback(th); clearDetailLive(); $("#gone").hidden = false; closeStream(); });
  }
  // Threads on a .viewer.chatbg scroll the viewer around them.
  const scroller = (el) => el.closest(".viewer.chatbg") || el;
  const nearBottom = (el) => { const s = scroller(el); return s.scrollHeight - s.scrollTop - s.clientHeight < 80; };

  const THREAD_PIN_DELAYS = [120, 240, 360, 600, 1000];
  const activeThreadScrollPins = new Set();

  function bindThreadScrollPinAbort(sc) {
    if (!sc || sc._pinAbortBound || typeof sc.addEventListener !== "function") return;
    sc._pinAbortBound = true;
    const abortByGesture = (ev) => {
      const el = sc._activePinEl;
      if (el && el._scrollPin) {
        cancelThreadScrollPin(el, { userAction: true });
      }
      const streamEl = sc._activeStreamEl || el;
      if (streamEl && streamEl._streamFollowBottom) {
        stopStreamBottomFollow(streamEl, { userAction: true });
      }
      if (el && typeof el._onUserScrollAbort === "function") {
        el._onUserScrollAbort(ev);
      } else if (typeof sc._onUserScrollAbort === "function") {
        sc._onUserScrollAbort(ev);
      }
    };
    sc.addEventListener("wheel", abortByGesture, { passive: true });
    sc.addEventListener("touchstart", abortByGesture, { passive: true });
    sc.addEventListener("touchmove", abortByGesture, { passive: true });
    sc.addEventListener("pointerdown", abortByGesture, { passive: true });
    sc.addEventListener("keydown", (ev) => {
      const k = ev?.key;
      if (k === "ArrowUp" || k === "ArrowDown" || k === "PageUp" || k === "PageDown" || k === "Home" || k === "End" || k === " ") {
        abortByGesture(ev);
      }
    }, { passive: true });
    sc.addEventListener("scroll", () => {
      const streamEl = sc._activeStreamEl;
      if (streamEl && streamEl._streamFollowBottom && !streamEl._streamScrollApplying) {
        const st0 = sc.scrollTop;
        const sh0 = sc.scrollHeight;
        const ch0 = sc.clientHeight;
        const dist0 = sh0 - st0 - ch0;
        if (streamEl._streamHasWrittenST && st0 < streamEl._streamLastWrittenST - 4 && dist0 > 8) {
          stopStreamBottomFollow(streamEl, { userAction: true });
        } else if (streamEl._streamHasWrittenST && st0 > streamEl._streamLastWrittenST + 4) {
          streamEl._streamLastWrittenST = Math.min(st0, Math.max(0, sh0 - ch0));
        }
      }
      const el = sc._activePinEl;
      const pin = el?._scrollPin;
      if (!pin || pin.sc !== sc || pin.applying) return;
      const st = sc.scrollTop;
      const sh = sc.scrollHeight;
      const ch = sc.clientHeight;
      if (pin.mode === "bottom") {
        const distBottom = sh - st - ch;
        if (pin.hasWritten && st < pin.lastWrittenST - 4 && distBottom > 8) {
          cancelThreadScrollPin(el, { userAction: true });
          if (el.id === "wd-thread") el._trackedAtBottom = false;
          return;
        }
        if (pin.hasWritten && st > pin.lastWrittenST + 4) {
          pin.lastWrittenST = Math.min(st, Math.max(0, sh - ch));
        }
        return;
      }
      if (pin.mode === "anchor") {
        if (Math.abs(st - pin.lastWrittenST) <= 4) return;
        const resolved = resolvePrependAnchor(el, sc, pin.anchors);
        if (resolved && typeof resolved.node.getBoundingClientRect === "function" && typeof sc.getBoundingClientRect === "function") {
          const curRelTop = resolved.node.getBoundingClientRect().top - sc.getBoundingClientRect().top;
          if (Math.abs(curRelTop - resolved.anchor.relTop) <= 4) {
            pin.lastWrittenST = st;
            pin.baseSH = sh;
            pin.baseST = st;
            return;
          }
        }
        cancelThreadScrollPin(el, { userAction: true });
      }
    }, { passive: true });
    sc.addEventListener("load", () => {
      const el = sc._activePinEl;
      if (el && el._scrollPin) reconcileThreadScrollPin(el);
    }, { capture: true, passive: true });
  }

  function cancelFoldRevealScroll(sc) {
    if (!sc || typeof sc._foldRevealCancel !== "function") return;
    const fn = sc._foldRevealCancel;
    sc._foldRevealCancel = null;
    try { fn(); } catch {}
  }

  function estimateFoldExpandedBottom(foldEl, foldRect) {
    if (!foldEl || !foldRect) return 0;
    let extra = 0;
    let shell = null;
    try {
      shell = foldEl.querySelector?.(":scope > .tl-rail-shell, :scope > .wd-task-fold-shell, :scope > .tl-det-shell") || null;
    } catch {}
    if (!shell && foldEl.children) {
      for (const ch of foldEl.children) {
        const cl = ch?.classList;
        if (cl && (cl.contains("tl-rail-shell") || cl.contains("wd-task-fold-shell") || cl.contains("tl-det-shell"))) {
          shell = ch;
          break;
        }
      }
    }
    if (shell && typeof shell.getBoundingClientRect === "function") {
      const shellH = shell.getBoundingClientRect().height || 0;
      const inner = shell.querySelector?.(".tl-rail-inner, .wd-task-fold-body, .tl-detail") || shell.firstElementChild;
      let targetH = 0;
      if (inner) {
        let mt = 0, mb = 0;
        if (typeof getComputedStyle === "function") {
          try {
            const cs = getComputedStyle(inner);
            mt = parseFloat(cs.marginTop) || 0;
            mb = parseFloat(cs.marginBottom) || 0;
          } catch {}
        }
        targetH = Math.max(inner.scrollHeight || 0, inner.offsetHeight || 0) + mt + mb;
      }
      const clip = shell.firstElementChild;
      if (clip) targetH = Math.max(targetH, clip.scrollHeight || 0);
      extra = Math.max(0, targetH - shellH);
    }
    return foldRect.bottom + extra;
  }

  function scrollExpandedFoldIntoView(threadEl, foldEl, headEl = null) {
    if (!threadEl || !foldEl) return false;
    const sc = scroller(threadEl);
    if (!sc || typeof foldEl.getBoundingClientRect !== "function" || typeof sc.getBoundingClientRect !== "function") return false;
    cancelFoldRevealScroll(sc);
    const schedFrame = typeof requestAnimationFrame === "function"
      ? requestAnimationFrame
      : (cb) => setTimeout(() => cb(typeof performance !== "undefined" ? performance.now() : Date.now()), 0);
    const cancelFrame = typeof cancelAnimationFrame === "function" ? cancelAnimationFrame : clearTimeout;

    let cancelled = false;
    let rafId = 0;
    const onUserInterrupt = () => cancel();
    const onKeyInterrupt = (ev) => {
      const k = ev?.key || "";
      if (k === "ArrowUp" || k === "ArrowDown" || k === "PageUp" || k === "PageDown" || k === "Home" || k === "End" || k === " ") {
        cancel();
      }
    };
    const cleanup = () => {
      if (rafId) { cancelFrame(rafId); rafId = 0; }
      sc.removeEventListener?.("wheel", onUserInterrupt);
      sc.removeEventListener?.("touchstart", onUserInterrupt);
      sc.removeEventListener?.("touchmove", onUserInterrupt);
      sc.removeEventListener?.("pointerdown", onUserInterrupt);
      if (typeof window !== "undefined") window.removeEventListener?.("keydown", onKeyInterrupt);
      if (sc._foldRevealCancel === cancel) {
        sc._foldRevealCancel = null;
        sc._foldRevealDriving = false;
      }
    };
    const cancel = () => {
      if (cancelled) return;
      cancelled = true;
      cleanup();
    };
    sc._foldRevealCancel = cancel;
    sc.addEventListener?.("wheel", onUserInterrupt, { passive: true });
    sc.addEventListener?.("touchstart", onUserInterrupt, { passive: true });
    sc.addEventListener?.("touchmove", onUserInterrupt, { passive: true });
    sc.addEventListener?.("pointerdown", onUserInterrupt, { passive: true });
    if (typeof window !== "undefined") window.addEventListener?.("keydown", onKeyInterrupt, { passive: true });

    const measureAndDrive = () => {
      rafId = 0;
      if (cancelled || foldEl.isConnected === false || sc.isConnected === false) { cleanup(); return; }
      const scRect = sc.getBoundingClientRect();
      if (!scRect || scRect.height <= 0) { cleanup(); return; }
      const foldRect = foldEl.getBoundingClientRect();
      const headRect = (headEl && typeof headEl.getBoundingClientRect === "function")
        ? headEl.getBoundingClientRect()
        : foldRect;
      const targetBottom = estimateFoldExpandedBottom(foldEl, foldRect);
      const padBottom = 16;
      const padTop = 16;
      if (targetBottom <= scRect.bottom - 6) { cleanup(); return; }
      const needDelta = (targetBottom - scRect.bottom) + padBottom;
      const headRelTop = headRect.top - scRect.top;
    const maxDelta = Math.max(0, headRelTop - padTop);
      const delta = Math.min(needDelta, maxDelta);
      if (delta <= 2) { cleanup(); return; }

      if (sc._foldRevealCancel === cancel) sc._foldRevealCancel = null;
      cancelThreadScrollPin(threadEl);
      sc._foldRevealCancel = cancel;
      sc._foldRevealDriving = true;
      const startST = sc.scrollTop;
      const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
      if (reduced) {
        const maxNow = Math.max(0, (sc.scrollHeight || 0) - (sc.clientHeight || 0));
        const nextST = Math.min(startST + delta, maxNow > 0 ? maxNow : startST + delta);
        markProgrammaticScroll(80);
        sc.scrollTop = nextST;
        if (threadEl.id === "wd-thread") threadEl._trackedAtBottom = nearBottom(threadEl);
        if (threadEl.id === "super-thread") syncCollieResizeBaseline();
        cleanup();
        return;
      }

      const durMs = 260;
      const t0 = typeof performance !== "undefined" ? performance.now() : Date.now();
      let lastWrittenST = startST;
      const step = (now) => {
        rafId = 0;
        if (cancelled || foldEl.isConnected === false || sc.isConnected === false) { cleanup(); return; }
        if (Math.abs(sc.scrollTop - lastWrittenST) > 4) { cancel(); return; }
        const curNow = typeof now === "number" ? now : (typeof performance !== "undefined" ? performance.now() : Date.now());
        const p = Math.min(1, Math.max(0, (curNow - t0) / durMs));
        const eased = 1 - Math.pow(1 - p, 3);
        const maxNow = Math.max(0, (sc.scrollHeight || 0) - (sc.clientHeight || 0));
        const desired = startST + delta * eased;
        const clamped = maxNow > 0 ? Math.min(desired, maxNow) : desired;
        markProgrammaticScroll(60);
        sc.scrollTop = clamped;
        lastWrittenST = sc.scrollTop;
        if (p < 1) {
          rafId = schedFrame(step);
        } else {
          if (threadEl.id === "wd-thread") threadEl._trackedAtBottom = nearBottom(threadEl);
          if (threadEl.id === "super-thread") syncCollieResizeBaseline();
          cleanup();
        }
      };
      rafId = schedFrame(step);
    };

    rafId = schedFrame(measureAndDrive);
    return true;
  }

  function cancelThreadScrollPin(el) {
    if (!el) return;
    cancelFoldRevealScroll(scroller(el));
    el._scrollPinGen = (el._scrollPinGen || 0) + 1;
    const pin = el._scrollPin;
    el._scrollPin = null;
    activeThreadScrollPins.delete(el);
    if (!pin) return;
    if (pin.raf1 && typeof cancelAnimationFrame === "function") cancelAnimationFrame(pin.raf1);
    if (pin.raf2 && typeof cancelAnimationFrame === "function") cancelAnimationFrame(pin.raf2);
    if (pin.timer) clearTimeout(pin.timer);
    pin.raf1 = 0;
    pin.raf2 = 0;
    pin.timer = 0;
    if (pin.sc && pin.sc._activePinEl === el) pin.sc._activePinEl = null;
  }

  function reconcileThreadScrollPin(el) {
    const pin = el?._scrollPin;
    if (!pin) return false;
    const sc = pin.sc;
    if (!sc || el.isConnected === false || sc.isConnected === false) {
      cancelThreadScrollPin(el);
      return false;
    }
    if (pin.mode === "bottom") {
      if (el.id === "wd-thread" && (el._trackedAtBottom === false || el._restore)) {
        cancelThreadScrollPin(el);
        return false;
      }
      const sh = sc.scrollHeight;
      const ch = sc.clientHeight;
      const st = sc.scrollTop;
      if (ch <= 0 || sh <= ch) return false;
      const distBottom = sh - st - ch;
      if (pin.hasWritten && st < pin.lastWrittenST - 4 && distBottom > 8) {
        cancelThreadScrollPin(el);
        if (el.id === "wd-thread") el._trackedAtBottom = false;
        return false;
      }
      if (distBottom > 1) {
        pin.applying = true;
        markProgrammaticScroll(120);
        try {
          sc.scrollTop = sh;
        } finally {
          pin.applying = false;
        }
      }
      pin.lastWrittenST = Math.min(sc.scrollTop, Math.max(0, sc.scrollHeight - sc.clientHeight));
      pin.hasWritten = true;
      if (el.id === "wd-thread") el._trackedAtBottom = true;
      return true;
    }
    if (pin.mode === "anchor") {
      const sh = sc.scrollHeight;
      const ch = sc.clientHeight;
      const st = sc.scrollTop;
      if (ch <= 0) return false;
      const resolved = resolvePrependAnchor(el, sc, pin.anchors, pin);
      if (Math.abs(st - pin.lastWrittenST) > 4) {
        if (resolved && typeof resolved.node.getBoundingClientRect === "function" && typeof sc.getBoundingClientRect === "function") {
          const curRelTop = resolved.node.getBoundingClientRect().top - sc.getBoundingClientRect().top;
          if (Math.abs(curRelTop - resolved.anchor.relTop) <= 4) {
            pin.lastWrittenST = st;
            pin.baseSH = sh;
            pin.baseST = st;
            return true;
          }
        }
        cancelThreadScrollPin(el);
        return false;
      }
      if (resolved && typeof resolved.node.getBoundingClientRect === "function" && typeof sc.getBoundingClientRect === "function") {
        const curRelTop = resolved.node.getBoundingClientRect().top - sc.getBoundingClientRect().top;
        const delta = curRelTop - resolved.anchor.relTop;
        if (Math.abs(delta) > 0.5) {
          const prevOA = sc.style ? sc.style.overflowAnchor : "";
          if (sc.style) sc.style.overflowAnchor = "none";
          pin.applying = true;
          markProgrammaticScroll(120);
          try {
            sc.scrollTop = Math.max(0, st + delta);
          } finally {
            pin.applying = false;
            if (sc.style) sc.style.overflowAnchor = prevOA;
          }
        }
        pin.lastWrittenST = sc.scrollTop;
        pin.baseSH = sc.scrollHeight;
        pin.baseST = sc.scrollTop;
        return true;
      }
      if (pin.allowSHFallback && getThreadTurnNodes(el).length === pin.commitTurnCount) {
        const shDelta = sh - pin.baseSH;
        if (Math.abs(shDelta) > 0.5) {
          const prevOA = sc.style ? sc.style.overflowAnchor : "";
          if (sc.style) sc.style.overflowAnchor = "none";
          pin.applying = true;
          markProgrammaticScroll(120);
          try {
            sc.scrollTop = Math.max(0, pin.baseST + shDelta);
          } finally {
            pin.applying = false;
            if (sc.style) sc.style.overflowAnchor = prevOA;
          }
          pin.lastWrittenST = sc.scrollTop;
          pin.baseSH = sc.scrollHeight;
          pin.baseST = sc.scrollTop;
          return true;
        }
      }
    }
    return false;
  }

  function armThreadScrollPin(el, mode, opts = null) {
    if (!el) return;
    const sc = scroller(el);
    if (!sc) return;
    if (sc._stickRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(sc._stickRAF);
      sc._stickRAF = 0;
    }
    cancelThreadScrollPin(el);
    bindThreadScrollPinAbort(sc);
    const gen = (el._scrollPinGen || 0) + 1;
    el._scrollPinGen = gen;
    const delays = opts?.delays || THREAD_PIN_DELAYS;
    const pin = {
      mode,
      gen,
      el,
      sc,
      raf1: 0,
      raf2: 0,
      timer: 0,
      applying: false,
      hasWritten: mode === "anchor" ? true : !!opts?.hasWritten,
      lastWrittenST: typeof opts?.lastWrittenST === "number" ? opts.lastWrittenST : (sc.scrollTop || 0),
      anchors: opts?.anchors || null,
      baseSH: typeof opts?.baseSH === "number" ? opts.baseSH : 0,
      baseST: typeof opts?.baseST === "number" ? opts.baseST : 0,
      allowSHFallback: !!opts?.allowSHFallback,
      commitTurnCount: typeof opts?.commitTurnCount === "number" ? opts.commitTurnCount : 0,
      mutatedNodes: opts?.mutatedNodes || null,
      mutatedTurnIds: opts?.mutatedTurnIds || null,
    };
    el._scrollPin = pin;
    sc._activePinEl = el;
    activeThreadScrollPins.add(el);

    if (mode === "bottom" && !opts?.deferImmediate && !opts?.skipInitialWrite) {
      reconcileThreadScrollPin(el);
    }

    const stillActive = () => el._scrollPin === pin && el._scrollPinGen === gen;
    if (typeof requestAnimationFrame === "function") {
      pin.raf1 = requestAnimationFrame(() => {
        pin.raf1 = 0;
        if (!stillActive()) return;
        reconcileThreadScrollPin(el);
        if (!stillActive()) return;
        pin.raf2 = requestAnimationFrame(() => {
          pin.raf2 = 0;
          if (!stillActive()) return;
          reconcileThreadScrollPin(el);
        });
      });
    }
    let idx = 0;
    let prevAt = 0;
    const scheduleNext = () => {
      if (!stillActive()) return;
      if (idx >= delays.length) {
        cancelThreadScrollPin(el);
        return;
      }
      const nextAt = delays[idx++];
      const wait = Math.max(0, nextAt - prevAt);
      prevAt = nextAt;
      pin.timer = setTimeout(() => {
        pin.timer = 0;
        if (!stillActive()) return;
        reconcileThreadScrollPin(el);
        if (!stillActive()) return;
        if (idx >= delays.length) {
          cancelThreadScrollPin(el);
        } else {
          scheduleNext();
        }
      }, wait);
    };
    scheduleNext();
  }

  function armThreadBottomPin(el, opts = null) {
    armThreadScrollPin(el, "bottom", opts);
  }
  function armThreadAnchorPin(el, opts = null) {
    armThreadScrollPin(el, "anchor", opts);
  }
  function reconcileActiveThreadScrollPins() {
    if (!activeThreadScrollPins.size) return;
    for (const el of [...activeThreadScrollPins]) reconcileThreadScrollPin(el);
  }
  function reconcileThreadScrollPinFor(root) {
    if (!activeThreadScrollPins.size || !root) return;
    if (root._scrollPin) {
      reconcileThreadScrollPin(root);
      return;
    }
    const th = typeof root.closest === "function" ? root.closest(".thread") : null;
    if (th && th._scrollPin) {
      reconcileThreadScrollPin(th);
      return;
    }
    for (const el of [...activeThreadScrollPins]) {
      if (el === root || (typeof root.contains === "function" && root.contains(el)) || (typeof el.contains === "function" && el.contains(root))) {
        reconcileThreadScrollPin(el);
      }
    }
  }
  function scheduleAutoLoadEarlier(el) {
    if (!el || el._autoLoadEarlierTimer || el._hasInitialTaskAtTop || !el._earlierURL || el._loadingEarlier || el._earlierFailed || earlierCursor(el) <= 0) return;
    const s = scroller(el);
    if (!s || s.scrollHeight > s.clientHeight + 100) return;
    const gen = el._earlierGen || 0;
    el._autoLoadEarlierTimer = setTimeout(() => {
      el._autoLoadEarlierTimer = 0;
      if ((el._earlierGen || 0) !== gen) return;
      if (!el._hasInitialTaskAtTop && !el._loadingEarlier && !el._earlierFailed && earlierCursor(el) > 0) loadEarlier(el, { auto: true });
    });
  }

  const stick = (el, was, opts = null) => {
    if (!was) return;
    const s = scroller(el);
    if (!s) return;
    if (s._stickRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(s._stickRAF);
      s._stickRAF = 0;
    }
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const gap = s.scrollHeight - s.scrollTop - s.clientHeight;
    const isStreaming = !!(opts?.streaming || el._streamPacer?.active);
    if (!reduced && (isStreaming || (opts?.smooth && gap > 2 && gap <= 360))) {
      startStreamBottomFollow(el);
      return;
    }
    stopStreamBottomFollow(el);
    armThreadBottomPin(el);
  };

  function samePatchStepId(aId, bId) {
    if (!aId || !bId || aId === bId) return true;
    const ma = /^(thought|tool):(\d+):\d+$/.exec(aId);
    const mb = /^(thought|tool):(\d+):\d+$/.exec(bId);
    return !!(ma && mb && ma[1] === mb[1] && ma[2] === mb[2]);
  }
  function samePatchMsg(a, b) {
    if (!a || !b) return false;
    if (a.kind !== b.kind) return false;
    if (a.turn_id && b.turn_id && a.turn_id !== b.turn_id && a.turn_id !== "turn-0" && b.turn_id !== "turn-0") return false;
    if (a.step_id && b.step_id && !samePatchStepId(a.step_id, b.step_id)) return false;
    if (a.started_at && b.started_at && a.started_at !== b.started_at) return false;
    if ((a.name || "") !== (b.name || "")) return false;
    const at = String(a.text || "");
    const bt = String(b.text || "");
    const nt = Math.min(at.length, bt.length, 64);
    if (nt > 0 && at.slice(0, nt) !== bt.slice(0, nt)) return false;
    const ai = String(a.input || "");
    const bi = String(b.input || "");
    const ni = Math.min(ai.length, bi.length, 64);
    if (ni > 0 && ai.slice(0, ni) !== bi.slice(0, ni)) return false;
    return true;
  }
  function findCachedPrefixOverlap(cachedMsgs, incoming) {
    if (!Array.isArray(cachedMsgs) || !cachedMsgs.length || !Array.isArray(incoming) || !incoming.length) return -1;
    for (let i = 0; i < cachedMsgs.length; i++) {
      const overlapLen = Math.min(cachedMsgs.length - i, incoming.length);
      const headCheck = Math.min(overlapLen, 6);
      let ok = true;
      for (let k = 0; k < headCheck; k++) {
        if (!samePatchMsg(cachedMsgs[i + k], incoming[k])) {
          ok = false;
          break;
        }
      }
      if (ok && overlapLen > headCheck) {
        const mid = Math.floor(overlapLen / 2);
        if (!samePatchMsg(cachedMsgs[i + mid], incoming[mid])) ok = false;
      }
      if (ok) return i;
    }
    return -1;
  }

  function applyPatch(el, p) {
    if (p && typeof p.pos === "number" && typeof p.append_text === "string" && p.append_text.length > 0) {
      const curList = el._msgs, curBase = el._base;
      if (Array.isArray(curList) && typeof curBase === "number" && p.base === curBase) {
        const idx = p.pos - curBase;
        if (idx >= 0 && idx < curList.length && curList[idx]) {
          const prev = curList[idx];
          const next = { ...prev, text: (prev.text || "") + p.append_text };
          extendDeltaTextHash(prev, next, p.append_text);
          curList[idx] = next;
          if (p.plan !== undefined) el._serverPlan = p.plan || null;
          if (p.earlier !== undefined) el._liveEarlier = p.earlier || 0;
          return threadMsgs(el);
        }
      }
    }
    const incoming = Array.isArray(p?.msgs) ? p.msgs : [];
    let list = el._msgs, base = el._base;
    if (!list || p.from === p.base || p.from < base || p.from > base + list.length) {
      let preservedOlder = false;
      if (list && list.length > 0 && el._older && p.from === p.base && typeof base === "number" && p.base >= base) {
        const shift = p.base - base;
        if (shift < list.length && incoming.length > 0 && samePatchMsg(list[shift], incoming[0])) {
          if (shift > 0) el._older = el._older.concat(list.slice(0, shift));
          preservedOlder = true;
          const sc = scroller(el);
          if (sc && !nearBottom(el) && sc.clientHeight > 0) {
            el._pendingReconnectAnchor = {
              anchors: capturePrependAnchors(el, sc),
              prevST: sc.scrollTop,
              prevSH: sc.scrollHeight,
            };
          }
        }
      }
      if (!preservedOlder && p.from === p.base && incoming.length > 0 && el._earlierIdentity) {
        const ec = getThreadEarlierCache(el._earlierIdentity);
        if (ec && ec.msgs.length) {
          const overlapIdx = findCachedPrefixOverlap(ec.msgs, incoming);
          if (overlapIdx > 0) {
            el._older = ec.msgs.slice(0, overlapIdx);
            el._olderEarlier = ec.earlier;
            preservedOlder = true;
            const sc = scroller(el);
            if (sc && !nearBottom(el) && sc.clientHeight > 0) {
              el._pendingReconnectAnchor = {
                anchors: capturePrependAnchors(el, sc),
                prevST: sc.scrollTop,
                prevSH: sc.scrollHeight,
              };
            }
          } else if (overlapIdx < 0) {
            clearThreadEarlierCache(el._earlierIdentity);
          }
        }
      }
      list = []; base = p.from;
      if (!preservedOlder) {
        el._older = null; // a fresh view: what was loaded before may not join it
        el._olderEarlier = 0;
        el._serverPlan = null;
      }
    }
    list = list.slice(0, p.from - base).concat(incoming);
    if (p.base > base) {
      const dropped = list.slice(0, p.base - base);
      if (el._older) el._older = el._older.concat(dropped);
      else if (p.plan === undefined) {
        for (let i = dropped.length - 1; i >= 0; i--) {
          const dm = dropped[i];
          if (dm && dm.kind === "tool" && tlIsPlanToolName(dm.name) && (dm.detail || dm.input)) {
            el._serverPlan = dm;
            break;
          }
        }
      }
      list = list.slice(p.base - base); base = p.base;
    }
    if (p.plan !== undefined) {
      el._serverPlan = p.plan || null;
    }
    el._msgs = list; el._base = base; el._liveEarlier = p.earlier || 0;
    return threadMsgs(el);
  }
  // A thread's messages: the older ones loaded on request, then the live view.
  const threadMsgs = (el) => (el._older || []).concat(el._msgs || []);
  const earlierCursor = (el) => (el._older ? el._olderEarlier : el._liveEarlier) || 0;
  const WD_EARLIER_AUTO_DELAY_MS = 200;
  const WD_EARLIER_MANUAL_DELAY_MS = 190;
  const WD_EARLIER_MIN_VISIBLE_MS = 420;
  const WD_EARLIER_LEAVE_MS = 300;
  const WD_EARLIER_ENTER_MS = 440;
  const WD_EARLIER_STAGGER_STEP_MS = 40;
  const WD_EARLIER_STAGGER_MAX_MS = 160;
  const WD_EARLIER_ANIM_CAP = 8;
  function clearEarlierLoadTimers(el) {
    if (!el) return;
    clearTimeout(el._earlierLeaveTimer); el._earlierLeaveTimer = 0;
    clearTimeout(el._earlierLoadingDelayTimer); el._earlierLoadingDelayTimer = 0;
    clearTimeout(el._autoLoadEarlierTimer); el._autoLoadEarlierTimer = 0;
    if (el._earlierDwellCancel) { const fn = el._earlierDwellCancel; el._earlierDwellCancel = null; fn(); }
    el._earlierLoadingVisual = false;
    el._earlierLoadingShownAt = 0;
  }
  function earlierRowHTML(state = "loading", opts = null) {
    const cls = state === "idle"
      ? " is-idle"
      : state === "leaving"
        ? " is-leaving"
        : (" is-loading" + (opts?.ready ? " is-ready" : ""));
    const aria = state === "loading" ? ' aria-busy="true"' : ' aria-hidden="true"';
    return `<div class="earlier-row${cls}" role="status" aria-live="polite"${aria}><span class="earlier-dot" aria-hidden="true"><span class="earlier-dot-core"></span></span><span class="earlier-label">${esc(tx("common.loading", "加载中…"))}</span></div>`;
  }
  function findEarlierRow(el) {
    const first = el?.firstElementChild;
    if (first && first.classList?.contains?.("earlier-row")) return first;
    return el?.querySelector?.(":scope > .earlier-row") || null;
  }
  function getThreadTurnNodes(el) {
    const kids = el?.children;
    if (!kids || !kids.length) return [];
    const out = [];
    for (let i = 0; i < kids.length; i++) {
      if (!kids[i].classList?.contains?.("earlier-row")) out.push(kids[i]);
    }
    return out;
  }
  function parseHtmlNodes(html) {
    if (!html || typeof document?.createElement !== "function") return null;
    const tpl = document.createElement("template");
    tpl.innerHTML = html;
    if (!tpl.content || !tpl.content.children) return null;
    const list = Array.from(tpl.content.children);
    return list.length ? list : null;
  }
  function desiredEarlierRowState(el) {
    if (!el) return "none";
    if (el._loadingEarlier) {
      if (el._earlierLoadingDelayTimer && !el._earlierLoadingVisual) {
        return (!el._hasInitialTaskAtTop && el._earlierURL && earlierCursor(el) > 0) ? "idle" : "none";
      }
      return "loading";
    }
    if (el._earlierLeaving) return "leaving";
    if (el._keepEmptyEarlierSlot) {
      const s = scroller(el);
      if (!s || s.scrollTop <= 80) return "leaving";
      el._keepEmptyEarlierSlot = false;
    }
    if (el._hasInitialTaskAtTop) return "none";
    if (el._earlierURL && earlierCursor(el) > 0) return "idle";
    return "none";
  }
  function applyEarlierRowState(row, state, opts = null) {
    if (!row) return;
    const isLoading = state === "loading";
    row.classList?.toggle?.("is-loading", isLoading);
    row.classList?.toggle?.("is-ready", isLoading && !!opts?.ready);
    row.classList?.toggle?.("is-idle", state === "idle");
    row.classList?.toggle?.("is-leaving", state === "leaving");
    if (isLoading) {
      row.setAttribute?.("aria-busy", "true");
      row.removeAttribute?.("aria-hidden");
    } else {
      row.removeAttribute?.("aria-busy");
      row.setAttribute?.("aria-hidden", "true");
    }
    const lbl = row.querySelector?.(".earlier-label");
    const text = tx("common.loading", "加载中…");
    if (lbl && lbl.textContent !== text) lbl.textContent = text;
  }
  function syncEarlierRow(el, state = desiredEarlierRowState(el), opts = null) {
    if (!el) return null;
    const rowOpts = opts || (state === "loading" && el._earlierLoadingVisual ? { ready: true } : null);
    const existing = findEarlierRow(el);
    if (state === "none") {
      if (existing) existing.remove?.();
      return null;
    }
    if (existing) {
      if (existing !== el.firstElementChild && typeof el.insertBefore === "function") {
        el.insertBefore(existing, el.firstElementChild);
      }
      applyEarlierRowState(existing, state, rowOpts);
      return existing;
    }
    const nodes = parseHtmlNodes(earlierRowHTML(state, rowOpts));
    if (nodes && nodes[0] && typeof el.insertBefore === "function") {
      el.insertBefore(nodes[0], el.firstElementChild || null);
      return nodes[0];
    }
    if (typeof el.insertAdjacentHTML === "function") {
      el.insertAdjacentHTML("afterbegin", earlierRowHTML(state, rowOpts));
      return findEarlierRow(el);
    }
    return null;
  }
  function syncEarlierRowPreservingScroll(el, state = desiredEarlierRowState(el), opts = null) {
    if (!el) return null;
    const existing = findEarlierRow(el);
    const willInsert = !existing && state !== "none";
    const willRemove = !!existing && state === "none";
    if (opts?.skipSyncScroll || (!willInsert && !willRemove)) {
      return syncEarlierRow(el, state, opts);
    }
    const scEl = scroller(el);
    if (!scEl) return syncEarlierRow(el, state, opts);
    const prevSH = scEl.scrollHeight;
    const prevST = scEl.scrollTop;
    const prevOA = scEl.style ? scEl.style.overflowAnchor : "";
    if (scEl.style) scEl.style.overflowAnchor = "none";
    const row = syncEarlierRow(el, state, opts);
    const dh = scEl.scrollHeight - prevSH;
    if (Math.abs(dh) > 0.5 && (prevST > 0 || (willInsert && dh > 0 && scEl.scrollHeight > scEl.clientHeight))) {
      markProgrammaticScroll(80);
      scEl.scrollTop = Math.max(0, prevST + dh);
    }
    if (scEl.style) scEl.style.overflowAnchor = prevOA;
    return row;
  }
  function findNodeByAnchorKey(el, key) {
    if (!el || !key) return null;
    const turns = getThreadTurnNodes(el);
    for (let i = 0; i < turns.length; i++) {
      const kids = turns[i]?.children;
      if (!kids || !kids.length) continue;
      for (let j = 0; j < kids.length; j++) {
        if (kids[j]?.dataset?.anchorKey === key) return kids[j];
      }
    }
    return null;
  }
  function findNodeByTurnId(el, turnId) {
    if (!el || !turnId) return null;
    const turns = getThreadTurnNodes(el);
    for (let i = 0; i < turns.length; i++) {
      if (turns[i]?.dataset?.turnId === turnId) return turns[i];
    }
    return null;
  }
  function findNodeByStepAnchor(el, stepId, groupId) {
    if (!el || (!stepId && !groupId) || typeof el.querySelector !== "function") return null;
    const escAttr = (v) => String(v).replace(/["\\]/g, "\\$&");
    const sel = stepId
      ? `.tl-capsule.is-expanded .tl-step[data-step-id="${escAttr(stepId)}"]`
      : `.tl-capsule.is-expanded .tl-step[data-group-id="${escAttr(groupId)}"]`;
    try {
      return el.querySelector(sel) || null;
    } catch {
      return null;
    }
  }
  function capturePrependAnchors(el, scEl) {
    const out = [];
    if (!el || !scEl) return out;
    const turnNodes = getThreadTurnNodes(el);
    if (!turnNodes.length) return out;
    const hasRect = typeof scEl.getBoundingClientRect === "function";
    const scTop = hasRect ? scEl.getBoundingClientRect().top : 0;
    const primaryOut = [];
    const expCapOut = [];
    const turnOut = [];
    for (let i = 0; i < turnNodes.length; i++) {
      const node = turnNodes[i];
      if (typeof node.getBoundingClientRect !== "function") continue;
      const r = node.getBoundingClientRect();
      if (turnOut.length === 0 && r.bottom <= scTop + 0.5 && i < turnNodes.length - 1) continue;
      const turnId = node.dataset?.turnId || "";
      turnOut.push({ node, turnId, anchorKey: "", isTurn: true, top: r.top, relTop: r.top - scTop });
      if (primaryOut.length < 6 && node.children && node.children.length) {
        const kids = node.children;
        for (let j = 0; j < kids.length; j++) {
          const ch = kids[j];
          const ak = ch?.dataset?.anchorKey || "";
          if (!ak || typeof ch.getBoundingClientRect !== "function") continue;
          const cr = ch.getBoundingClientRect();
          if (primaryOut.length === 0 && expCapOut.length === 0 && cr.bottom <= scTop + 0.5 && j < kids.length - 1) continue;
          const isExpCap = !!(ch.classList?.contains?.("tl-capsule") && ch.classList?.contains?.("is-expanded"));
          if (isExpCap) {
            const railKids = ch.querySelector?.(".tl-rail-inner")?.children;
            if (railKids && railKids.length) {
              let capturedSteps = 0;
              for (let si = 0; si < railKids.length && capturedSteps < 4 && primaryOut.length < 6; si++) {
                const stEl = railKids[si];
                const stepId = stEl?.dataset?.stepId || "";
                const groupId = stEl?.dataset?.groupId || "";
                if ((!stepId && !groupId) || typeof stEl.getBoundingClientRect !== "function") continue;
                const sr = stEl.getBoundingClientRect();
                if (capturedSteps === 0 && sr.bottom <= scTop + 0.5 && si < railKids.length - 1) continue;
                primaryOut.push({ node: stEl, turnId, anchorKey: "", stepId, groupId, isStep: true, isTurn: false, isExpCap: false, top: sr.top, relTop: sr.top - scTop });
                capturedSteps++;
              }
            }
            if (expCapOut.length < 3) {
              expCapOut.push({ node: ch, turnId, anchorKey: ak, isStep: false, isTurn: false, isExpCap: true, top: cr.top, relTop: cr.top - scTop });
            }
          } else {
            primaryOut.push({ node: ch, turnId, anchorKey: ak, isStep: false, isTurn: false, isExpCap: false, top: cr.top, relTop: cr.top - scTop });
          }
          if (primaryOut.length >= 6) break;
        }
      }
      if (turnOut.length >= 4) break;
    }
    for (const a of primaryOut) out.push(a);
    for (const a of expCapOut) out.push(a);
    for (const a of turnOut) out.push(a);
    if (!out.length && typeof turnNodes[0].getBoundingClientRect === "function") {
      const r0 = turnNodes[0].getBoundingClientRect();
      out.push({ node: turnNodes[0], turnId: turnNodes[0].dataset?.turnId || "", anchorKey: "", isTurn: true, top: r0.top, relTop: r0.top - scTop });
    }
    return out;
  }
  function resolvePrependAnchor(el, scEl, anchors, opts = null) {
    if (!el || !scEl || !anchors || !anchors.length) return null;
    const mutNodes = opts?.mutatedNodes || el._mutatedPrependNodes || null;
    const mutTurnIds = opts?.mutatedTurnIds || el._mutatedPrependTurnIds || null;
    const isStepVisible = (n) => {
      if (!n || !n.isConnected) return false;
      const cap = n.closest?.(".tl-capsule");
      return !cap || !!cap.classList?.contains?.("is-expanded");
    };
    for (const a of anchors) {
      if (a.isTurn) continue;
      if (a.isStep) {
        if (a.node && isStepVisible(a.node)) {
          const sidOk = !a.stepId || a.node.dataset?.stepId === a.stepId;
          const gidOk = !a.groupId || a.node.dataset?.groupId === a.groupId;
          if (sidOk && gidOk) return { node: a.node, anchor: a };
        }
        continue;
      }
      if (a.node && a.node.isConnected && (!mutNodes || !mutNodes.has(a.node))) {
        if (!a.anchorKey || a.node.dataset?.anchorKey === a.anchorKey) {
          return { node: a.node, anchor: a };
        }
      }
    }
    for (const a of anchors) {
      if (a.isTurn) continue;
      if (a.isStep && (a.stepId || a.groupId)) {
        const found = findNodeByStepAnchor(el, a.stepId, a.groupId);
        if (found && isStepVisible(found)) { a.node = found; return { node: found, anchor: a }; }
        continue;
      }
      if (a.anchorKey) {
        const found = findNodeByAnchorKey(el, a.anchorKey);
        if (found && found.isConnected && (!mutNodes || !mutNodes.has(found))) {
          a.node = found;
          return { node: found, anchor: a };
        }
      }
    }
    for (const a of anchors) {
      if (!a.isTurn) continue;
      if (mutNodes && a.node && mutNodes.has(a.node)) continue;
      if (mutTurnIds && a.turnId && mutTurnIds.has(a.turnId)) continue;
      if (a.node && a.node.isConnected) return { node: a.node, anchor: a };
    }
    for (const a of anchors) {
      if (!a.isTurn || !a.turnId) continue;
      if (mutTurnIds && mutTurnIds.has(a.turnId)) continue;
      const found = findNodeByTurnId(el, a.turnId);
      if (found && found.isConnected && (!mutNodes || !mutNodes.has(found))) {
        a.node = found;
        return { node: found, anchor: a };
      }
    }
    return null;
  }
  function resetEarlier(el, url, identityKey = null) {
    if (!el) return;
    const sameIdentity = !!(identityKey && el._earlierIdentity && el._earlierIdentity === identityKey && url);
    if (sameIdentity) {
      el._earlierURL = url;
      el._earlierFailed = false;
      el._loadMore = () => { if (el._earlierTerminal) return; el._earlierFailed = false; if (earlierCursor(el) > 0) loadEarlier(el); };
      return;
    }
    el._earlierGen = (el._earlierGen || 0) + 1;
    el._earlierIdentity = identityKey || "";
    el._older = null; el._olderEarlier = 0; el._liveEarlier = 0; el._earlierURL = url;
    el._loadingEarlier = false; el._earlierFailed = false; el._earlierTerminal = false; el._earlierLeaving = false;
    el._earlierLoadingVisual = false; el._hasInitialTaskAtTop = false;
    el._keepEmptyEarlierSlot = false; el._animateEarlierPrepend = false; el._deferEarlierRowSync = false;
    el._pendingReconnectAnchor = null;
    el._mutatedPrependNodes = null;
    el._mutatedPrependTurnIds = null;
    clearEarlierLoadTimers(el);
    cancelThreadScrollPin(el);
    el._loadMore = url && (() => { if (el._earlierTerminal) return; el._earlierFailed = false; if (earlierCursor(el) > 0) loadEarlier(el); });
  }

  async function loadEarlier(el, opts = null) {
    if (!el || el._loadingEarlier || el._earlierTerminal || !el._earlierURL) return;
    const cursor = earlierCursor(el);
    if (!cursor) return;
    const gen = el._earlierGen || 0;
    const isAuto = !!opts?.auto;
    const nowMs = () => (typeof performance !== "undefined" && typeof performance.now === "function" ? performance.now() : Date.now());
    const loadStartMs = nowMs();
    el._loadingEarlier = true;
    el._earlierLeaving = false;
    el._keepEmptyEarlierSlot = false;
    clearEarlierLoadTimers(el);

    if (isAuto) {
      el._earlierLoadingDelayTimer = setTimeout(() => {
        el._earlierLoadingDelayTimer = 0;
        if ((el._earlierGen || 0) !== gen || !el._loadingEarlier) return;
        el._earlierLoadingVisual = true;
        el._earlierLoadingShownAt = nowMs();
        syncEarlierRowPreservingScroll(el, "loading", { ready: true });
      }, WD_EARLIER_AUTO_DELAY_MS);
    } else {
      const scStart = scroller(el);
      const hadRowBefore = !!findEarlierRow(el);
      const startSH = scStart ? scStart.scrollHeight : 0;
      const startST = scStart ? scStart.scrollTop : 0;
      const startOA = scStart?.style ? scStart.style.overflowAnchor : "";
      if (!hadRowBefore && scStart?.style) scStart.style.overflowAnchor = "none";
      const rowNode = syncEarlierRow(el, "loading");
      if (!hadRowBefore && scStart) {
        const dh = scStart.scrollHeight - startSH;
        if (dh > 0.5) {
          markProgrammaticScroll(80);
          scStart.scrollTop = startST + dh;
        }
        if (scStart.style) scStart.style.overflowAnchor = startOA;
      }
      if (!rowNode && !el.childElementCount) {
        el._redraw?.();
      }
    }

    let incoming = null;
    let nextCursor = 0;
    let failed = false;
    try {
      const r = await api(el._earlierURL(cursor));
      if ((el._earlierGen || 0) !== gen) return;
      incoming = Array.isArray(r?.messages) ? r.messages : [];
      nextCursor = r?.earlier || 0;
    } catch (err) {
      if ((el._earlierGen || 0) !== gen) return;
      failed = true;
      el._earlierFailed = true; // scrolling up tries again; nothing loops on its own
      if (err?.status === 404 || err?.code === "pane_agent_gone") {
        el._earlierTerminal = true;
        el._liveEarlier = 0;
        el._olderEarlier = 0;
        el._keepEmptyEarlierSlot = false;
      } else {
        toast(err.message, "attn", { key: "earlier-load:" + (el._earlierIdentity || el._earlierURL || "") });
      }
    }
    if ((el._earlierGen || 0) !== gen) return;
    clearTimeout(el._earlierLoadingDelayTimer);
    el._earlierLoadingDelayTimer = 0;
    const shownAt = isAuto
      ? (el._earlierLoadingShownAt || 0)
      : ((nowMs() - loadStartMs) >= WD_EARLIER_MANUAL_DELAY_MS ? (loadStartMs + WD_EARLIER_MANUAL_DELAY_MS) : 0);
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (!reduced && !failed && shownAt > 0) {
      const remainMs = Math.ceil(WD_EARLIER_MIN_VISIBLE_MS - Math.max(0, nowMs() - shownAt));
      if (remainMs > 0) {
        const dwellAborted = await new Promise((res) => {
          let settled = false;
          const finish = (aborted) => {
            if (settled) return;
            settled = true;
            clearTimeout(el._earlierDwellTimer);
            el._earlierDwellTimer = 0;
            if (el._earlierDwellCancel === cancelDwell) el._earlierDwellCancel = null;
            res(aborted);
          };
          const cancelDwell = () => finish(true);
          el._earlierDwellCancel = cancelDwell;
          el._earlierDwellTimer = setTimeout(() => finish(false), remainMs);
        });
        if (dwellAborted || (el._earlierGen || 0) !== gen) {
          if ((el._earlierGen || 0) === gen) el._loadingEarlier = false;
          return;
        }
      }
    }
    let addedCount = 0;
    if (!failed && el._earlierURL && earlierCursor(el) === cursor) {
      addedCount = incoming ? incoming.length : 0;
      if (addedCount) {
        el._older = incoming.concat(el._older || []);
      } else if (!el._older) {
        el._older = [];
      }
      el._olderEarlier = nextCursor;
      if (el._earlierIdentity && (addedCount > 0 || el._older.length > 0)) {
        const merged = threadMsgs(el);
        const curCursor = earlierCursor(el);
        keepThread(el._earlierIdentity, merged);
        keepThreadEarlier(el._earlierIdentity, merged, curCursor);
        if (typeof keepWdEarlier === "function") {
          keepWdEarlier(el._earlierIdentity, merged.length <= 240 ? curCursor : 0);
        }
      }
    }
    const showedLoading = !isAuto || !!el._earlierLoadingVisual;
    el._earlierLoadingVisual = false;
    el._earlierLoadingShownAt = 0;
    el._loadingEarlier = false;

    const s = scroller(el);
    if (addedCount === 0) {
      if (!showedLoading && !findEarlierRow(el)) return;
      el._earlierLeaving = true;
      const hasMoreAfter = !el._earlierTerminal && !!(el._earlierURL && earlierCursor(el) > 0);
      if (!hasMoreAfter && !el._earlierTerminal) el._keepEmptyEarlierSlot = true;
      syncEarlierRow(el, "leaving");
      el._earlierLeaveTimer = setTimeout(() => {
        el._earlierLeaveTimer = 0;
        if ((el._earlierGen || 0) !== gen || el._loadingEarlier) return;
        el._earlierLeaving = false;
        if (el._earlierTerminal) {
          el._keepEmptyEarlierSlot = false;
          syncEarlierRow(el, "none");
        } else if (hasMoreAfter) {
          syncEarlierRow(el, "idle");
        } else if (s && s.scrollTop > 80) {
          el._keepEmptyEarlierSlot = false;
          syncEarlierRow(el, "none");
        }
      }, WD_EARLIER_LEAVE_MS);
      return;
    }

    if (s?._stickRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(s._stickRAF);
      s._stickRAF = 0;
    }
    cancelThreadScrollPin(el);
    el._restore = null;
    const prevST = s ? s.scrollTop : 0;
    const prevSH = s ? s.scrollHeight : 0;
    const prevTurnCount = getThreadTurnNodes(el).length;
    const prevRow = findEarlierRow(el);
    let prevRowFootprint = 0;
    if (prevRow) {
      prevRowFootprint = (prevRow.offsetHeight || 28) + 6;
      const nextSib = prevRow.nextElementSibling;
      if (nextSib && typeof prevRow.getBoundingClientRect === "function" && typeof nextSib.getBoundingClientRect === "function") {
        const span = nextSib.getBoundingClientRect().top - prevRow.getBoundingClientRect().top;
        if (span > 0) prevRowFootprint = span;
      }
    }
    const anchors = capturePrependAnchors(el, s);
    const prevOA = s?.style ? s.style.overflowAnchor : "";
    if (s?.style) s.style.overflowAnchor = "none";

    const mutatedNodes = new Set();
    const mutatedTurnIds = new Set();
    el._mutatedPrependNodes = mutatedNodes;
    el._mutatedPrependTurnIds = mutatedTurnIds;
    el._animateEarlierPrepend = true;
    el._skipAutoStick = true;
    el._deferEarlierRowSync = true;
    try {
      el._redraw?.();
    } finally {
      el._animateEarlierPrepend = false;
      el._skipAutoStick = false;
      el._deferEarlierRowSync = false;
      el._mutatedPrependNodes = null;
      el._mutatedPrependTurnIds = null;
    }

    const nextRowState = desiredEarlierRowState(el);
    let deferRowCheckToRead = false;
    if (nextRowState === "none") {
      const existingRow = findEarlierRow(el);
      if (existingRow) {
        const addedTurns = getThreadTurnNodes(el).length - prevTurnCount;
        if (addedTurns >= 1) {
          syncEarlierRow(el, "none");
        } else {
          deferRowCheckToRead = true;
        }
      }
    } else {
      syncEarlierRow(el, nextRowState);
    }

    if (s) {
      markProgrammaticScroll(120);
      const pinMutOpts = (mutatedNodes.size || mutatedTurnIds.size) ? { mutatedNodes, mutatedTurnIds } : null;
      const resolved = resolvePrependAnchor(el, s, anchors, pinMutOpts);
      let compensatedByAnchor = false;
      let compensated = false;
      let measuredDelta = 0;
      if (resolved && typeof resolved.node.getBoundingClientRect === "function") {
        const scTopNow = typeof s.getBoundingClientRect === "function" ? s.getBoundingClientRect().top : 0;
        const nextRelTop = resolved.node.getBoundingClientRect().top - scTopNow;
        measuredDelta = nextRelTop - resolved.anchor.relTop;
        if (deferRowCheckToRead) {
          if (prevST + measuredDelta < prevRowFootprint) {
            el._earlierLeaving = true;
            el._keepEmptyEarlierSlot = true;
            syncEarlierRow(el, "leaving");
            el._earlierLeaveTimer = setTimeout(() => {
              el._earlierLeaveTimer = 0;
              if ((el._earlierGen || 0) !== gen || el._loadingEarlier) return;
              el._earlierLeaving = false;
            }, WD_EARLIER_LEAVE_MS);
          } else {
            syncEarlierRow(el, "none");
            measuredDelta = (resolved.node.getBoundingClientRect().top - scTopNow) - resolved.anchor.relTop;
          }
        }
        compensatedByAnchor = true;
        if (Math.abs(measuredDelta) > 0.5) {
          s.scrollTop = Math.max(0, prevST + measuredDelta);
          compensated = true;
        }
      }
      if (!compensated && !compensatedByAnchor) {
        const nextSH = s.scrollHeight;
        let shDelta = nextSH - prevSH;
        if (deferRowCheckToRead) {
          if (prevST + shDelta < prevRowFootprint) {
            el._earlierLeaving = true;
            el._keepEmptyEarlierSlot = true;
            syncEarlierRow(el, "leaving");
            el._earlierLeaveTimer = setTimeout(() => {
              el._earlierLeaveTimer = 0;
              if ((el._earlierGen || 0) !== gen || el._loadingEarlier) return;
              el._earlierLeaving = false;
            }, WD_EARLIER_LEAVE_MS);
          } else {
            shDelta -= prevRowFootprint;
            syncEarlierRow(el, "none");
          }
        }
        if (Math.abs(shDelta) > 0.5) {
          s.scrollTop = Math.max(0, prevST + shDelta);
        }
      }
      if (s.style) s.style.overflowAnchor = prevOA;
      armThreadAnchorPin(el, {
        anchors,
        lastWrittenST: s.scrollTop,
        baseSH: s.scrollHeight,
        baseST: s.scrollTop,
        allowSHFallback: !compensatedByAnchor,
        commitTurnCount: getThreadTurnNodes(el).length,
        mutatedNodes: pinMutOpts?.mutatedNodes || null,
        mutatedTurnIds: pinMutOpts?.mutatedTurnIds || null,
      });
    }
  }
  document.addEventListener("scroll", (ev) => {
    if (performance.now() < programmaticScrollUntil) return;
    const s = ev.target;
    if (!(s instanceof Element)) return;
    const superBox = $("#super-thread");
    if (superBox && superBox.parentElement === s) return;
    const el = s._loadMore
      ? s
      : (s.querySelector?.(".thread") ? [...s.querySelectorAll(".thread")].find((t) => t._loadMore && (t.parentElement === s || scroller(t) === s)) : null);
    if (!el) return;
    if (s.scrollTop >= 40 || s.scrollHeight <= s.clientHeight + 100) return;
    el._loadMore();
  }, { capture: true, passive: true });

  const threadCache = new Map();
  const threadPlanCache = new Map();
  const threadEarlierCache = new Map();
  const THREAD_EARLIER_CACHE_MAX_MSGS = 600;
  function getThreadEarlierCache(key) {
    return (key && threadEarlierCache.get(key)) || null;
  }
  function keepThreadEarlier(key, msgs, earlier) {
    if (!key || !Array.isArray(msgs) || !msgs.length) return;
    threadEarlierCache.delete(key);
    if (msgs.length > THREAD_EARLIER_CACHE_MAX_MSGS) return;
    threadEarlierCache.set(key, { msgs: msgs.slice(), earlier: Number(earlier) || 0 });
    while (threadEarlierCache.size > 12) threadEarlierCache.delete(threadEarlierCache.keys().next().value);
  }
  function clearThreadEarlierCache(key) {
    if (key) threadEarlierCache.delete(key);
  }
  function keepThreadPlan(key, plan) {
    if (!key) return;
    threadPlanCache.delete(key);
    if (plan) {
      threadPlanCache.set(key, plan);
      while (threadPlanCache.size > 24) threadPlanCache.delete(threadPlanCache.keys().next().value);
    }
  }
  const SKELETON = `<div class="thread-skel" aria-label="Loading">${["user", "a", "a short", "tools", "user short", "a", "a short"].map((c) => `<div class="sk ${c}"></div>`).join("")}</div>`;
  function primeThread(el, key) {
    el._sig = ""; el._blocks = null; el._turnIds = null; el._turnDataSigs = null; el._turnContentKeys = null; el._renderedCacheKey = ""; el._fresh = true;
    const ec = getThreadEarlierCache(key);
    const got = (ec?.msgs?.length ? ec.msgs : null) || (key && threadCache.get(key));
    if (got) {
      if (ec?.msgs?.length) el._liveEarlier = ec.earlier;
      el._serverPlan = threadPlanCache.get(key) || null;
      drawThread(got, el, undefined, { cacheKey: key, noBirthPace: true });
      if (!el._chunking) el._renderedCacheKey = key;
      el._fresh = true;
    } else el.innerHTML = SKELETON;
  }
  function keepThread(key, msgs) {
    if (!key || !msgs || !msgs.length) return;
    threadCache.delete(key);
    threadCache.set(key, msgs.slice(-240));
    while (threadCache.size > 20) threadCache.delete(threadCache.keys().next().value);
  }

  document.addEventListener("click", async (ev) => {
    const b = ev.target.closest("[data-act=ask-reveal]");
    if (!b || !extCur) return;
    b.disabled = true;
    try { await api(`/api/external/${encodeURIComponent(extCur)}/reveal`, { body: {} }); toast(tx("ext.revealedClaude", "已在电脑上的 Claude 桌面版打开这个会话")); }
    catch (err) { toast(err.message, "attn"); }
    finally { b.disabled = false; }
  });
  // An end-of-turn button answers by sending its label from this view's composer.
  document.addEventListener("click", (ev) => {
    const startupTermBtn = ev.target.closest?.('[data-act="startup-term"]');
    if (startupTermBtn) {
      const scope = startupTermBtn.dataset?.scope || (startupTermBtn.closest?.("#worker-drawer") ? "wd" : "detail");
      if (scope === "wd") {
        if (!activeWorkerKey || !wdPaneId || isWdShell()) return;
        if (prefs.devMode()) {
          wdMode = "screen";
          store.set("wdMode", "screen");
        } else {
          wdPeekMode = "screen";
        }
        applyWdModeUI();
        openWorkerDrawerStream();
      } else if (current && !isShell()) {
        if (prefs.devMode()) {
          setMode("screen");
        } else {
          detailPeekMode = "screen";
          applyMode();
          closeStream();
          resetChat();
          resetScreen();
          openStream();
        }
      }
      return;
    }
    const foldHead = ev.target.closest?.(".wd-task-fold-head");
    if (foldHead) {
      const msg = foldHead.closest?.(".msg.user.is-task-fold");
      const threadEl = foldHead.closest?.(".thread");
      if (!msg) return;
      if (threadEl) cancelBriefAutoCollapse(threadEl);
      const expanded = msg.classList.toggle("is-expanded");
      if (expanded) {
        msg.classList.remove("is-startup-open");
      } else {
        clearStartupCapAfterCollapse(threadEl, msg);
      }
      foldHead.setAttribute("aria-expanded", expanded ? "true" : "false");
      const key = msg.dataset?.promptKey;
      if (threadEl) {
        if (msg.dataset?.initialTask === "1") {
          threadEl._taskBriefManualState = expanded ? "expanded" : "collapsed";
          threadEl._startupBriefAutoExpanded = false;
        }
        if (key) {
          if (!threadEl._expandedPromptKeys) threadEl._expandedPromptKeys = new Set();
          if (expanded) threadEl._expandedPromptKeys.add(key);
          else threadEl._expandedPromptKeys.delete(key);
        }
        if (expanded) scrollExpandedFoldIntoView(threadEl, msg, foldHead);
      }
      return;
    }
    const btn = ev.target.closest?.(".wd-prompt-toggle");
    if (btn) {
      const msg = btn.closest?.(".msg.user.is-collapsible");
      const threadEl = btn.closest?.(".thread");
      if (!msg) return;
      const expanded = msg.classList.toggle("is-expanded");
      btn.setAttribute("aria-expanded", expanded ? "true" : "false");
      clearTimeout(msg._ptAnimTimer);
      msg._ptAnimTimer = 0;
      if (expanded) {
        const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
        if (!reduced) {
          msg.classList.add("is-just-expanded");
          msg._ptAnimTimer = setTimeout(() => {
            msg._ptAnimTimer = 0;
            msg.classList.remove("is-just-expanded");
          }, 200);
        }
      } else {
        msg.classList.remove("is-just-expanded");
      }
      const key = msg.dataset?.promptKey;
      if (threadEl && key) {
        if (!threadEl._expandedPromptKeys) threadEl._expandedPromptKeys = new Set();
        if (expanded) threadEl._expandedPromptKeys.add(key);
        else threadEl._expandedPromptKeys.delete(key);
      }
      if (expanded && threadEl) scrollExpandedFoldIntoView(threadEl, msg, msg);
      return;
    }
    const b = ev.target.closest("[data-act=ask-reply]");
    if (!b) return;
    if (b.closest("#worker-drawer") && wdPaneId) {
      sendMessageToPane(wdPaneId, b.dataset.text || "").catch((err) => toast(err.message, "attn"));
      return;
    }
    const form = b.closest("section.view")?.querySelector("form.composer:not([hidden])");
    const input = form?.querySelector("textarea");
    if (!form || !input) { toast(tx("ext.cantSendHere", "这里没法发消息，去电脑上回答"), "attn"); return; }
    input.value = b.dataset.text;
    form.requestSubmit();
  });
  const SUBAGENT_TOOL_RE = /^(?:invoke_subagent|agent|task|spawn_agent)$/i;
  const UUID_FULL_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
  const SUBAGENT_ID_RE = /"(?:conversationId|agentId|conversation_id|agent_id)"\s*:\s*"([^"]+)"/;
  const LONG_TOOL_KEY_RE = /^(?:prompt|message|brief|systemprompt|system_prompt|description|content|replacement|target|script|text|body)$/i;

  function unwrapToolVal(v) {
    if (typeof v !== "string") return v;
    const s = v.trim();
    if (s.length >= 2 && ((s[0] === '"' && s[s.length - 1] === '"') || (s[0] === "{" && s[s.length - 1] === "}") || (s[0] === "[" && s[s.length - 1] === "]"))) {
      try { return JSON.parse(s); } catch {}
    }
    return v;
  }
  function parseToolJSON(raw) {
    if (typeof raw !== "string") return null;
    const s = raw.trim();
    if (!s.startsWith("{") || !s.endsWith("}")) return null;
    try {
      const obj = JSON.parse(s);
      if (!obj || typeof obj !== "object" || Array.isArray(obj)) return null;
      const out = {};
      for (const [k, v] of Object.entries(obj)) out[k] = unwrapToolVal(v);
      return out;
    } catch { return null; }
  }
  function toolArg(obj, keys) {
    for (const k of keys) if (k in obj && obj[k] != null) return obj[k];
    for (const k of keys) {
      const lk = k.toLowerCase();
      for (const [mk, mv] of Object.entries(obj)) if (mk.toLowerCase() === lk && mv != null) return mv;
    }
    return null;
  }
  function toolScalar(v) {
    if (v == null) return "";
    if (typeof v === "string") return v.trim();
    if (typeof v === "number" || typeof v === "boolean") return String(v);
    if (Array.isArray(v)) return v.map(toolScalar).filter(Boolean).join(", ");
    return "";
  }
  function firstToolLine(s) {
    for (const raw of String(s || "").replace(/\r\n/g, "\n").split("\n")) {
      const l = raw.trim().replace(/^[#>*•\-]+\s*/, "").replace(/\s+/g, " ").trim();
      if (l) return l;
    }
    return "";
  }
  function shortToolRef(s) {
    const t = String(s || "").trim();
    return UUID_FULL_RE.test(t) ? t.slice(0, 8) : t;
  }
  function formatToolParams(obj) {
    const keys = Object.keys(obj).filter((k) => k.toLowerCase() !== "toolsummary").sort((a, b) => {
      const la = LONG_TOOL_KEY_RE.test(a), lb = LONG_TOOL_KEY_RE.test(b);
      return la !== lb ? (la ? 1 : -1) : a.toLowerCase().localeCompare(b.toLowerCase());
    });
    const parts = [];
    for (const k of keys) {
      const v = obj[k];
      if (v == null) continue;
      let text = "", multi = false;
      if (typeof v === "string") {
        text = v.trim();
        multi = text.includes("\n") || text.length > 100;
      } else if (typeof v === "number" || typeof v === "boolean") {
        text = String(v);
      } else {
        try { text = JSON.stringify(v, null, 2); multi = text.includes("\n"); } catch {}
      }
      if (!text) continue;
      parts.push(multi ? `${parts.length ? "\n" : ""}${k}:\n${text}` : `${k}: ${text}`);
    }
    return parts.join("\n");
  }
  function summarizeToolObj(name, obj) {
    const low = String(name || "").toLowerCase();
    const str = (...ks) => toolScalar(toolArg(obj, ks));
    if (low === "generate_image") {
      const img = str("ImageName", "image_name", "name");
      const ratio = str("AspectRatio", "aspect_ratio");
      const pr = firstToolLine(str("Prompt", "prompt"));
      const head = img && ratio ? `${img} (${ratio})` : (img || ratio);
      return [head, pr].filter(Boolean).join(" · ");
    }
    if (low === "send_message") {
      const rcpt = shortToolRef(str("Recipient", "recipient", "to", "target"));
      const body = firstToolLine(str("Message", "message", "content", "text"));
      return [rcpt ? `→ ${rcpt}` : "", body].filter(Boolean).join(" · ");
    }
    for (const k of ["command", "cmd", "CommandLine", "file_path", "path", "Path", "AbsolutePath", "TargetFile", "pattern", "query", "url", "toolSummary", "description", "title", "summary", "message", "prompt", "brief", "text", "task", "action", "name"]) {
      const v = firstToolLine(str(k));
      if (v) return v;
    }
    const pairs = [];
    for (const [k, v] of Object.entries(obj)) {
      if (k.toLowerCase() === "toolsummary") continue;
      const sv = shortToolRef(firstToolLine(toolScalar(v)));
      if (!sv) continue;
      pairs.push(`${k}: ${sv.length > 60 ? sv.slice(0, 60) + " …" : sv}`);
      if (pairs.length >= 3) break;
    }
    return pairs.join(" · ");
  }
  function extractSubagentId(text) {
    const m = SUBAGENT_ID_RE.exec(String(text || ""));
    return m ? m[1] : "";
  }
  function normalizeToolView(t) {
    const name = String(t.name || "");
    const rawIn = String(t.input || "");
    const out = String(t.output || "");
    let sub = t.subagent || null;
    let summary = rawIn;
    let detail = String(t.detail || "");
    if (!sub) {
      const parsed = parseToolJSON(rawIn);
      if (parsed) {
        const isSwarmAdd = /^swarm$/i.test(name) && /^add$/i.test(toolScalar(toolArg(parsed, ["action"])));
        if (SUBAGENT_TOOL_RE.test(name) || isSwarmAdd) {
          const model = toolScalar(toolArg(parsed, ["Model", "model"]));
          sub = {
            type: isSwarmAdd ? "swarm" : toolScalar(toolArg(parsed, ["TypeName", "type_name", "subagent_type", "agent_type", "type"])),
            role: toolScalar(toolArg(parsed, ["Role", "role", "description", "nickname", "name"])),
            prompt: toolScalar(toolArg(parsed, ["Prompt", "prompt", "brief", "message"])),
            model: /^inherit$/i.test(model) ? "" : model,
          };
          summary = firstToolLine(sub.prompt) || [sub.role, sub.type].filter(Boolean).join(" · ");
        } else {
          summary = summarizeToolObj(name, parsed) || rawIn;
          if (!detail) detail = formatToolParams(parsed);
        }
      } else if (SUBAGENT_TOOL_RE.test(name)) {
        sub = { type: "", role: "", prompt: "" };
      }
    }
    if (sub) {
      const role = String(sub.role || "").trim();
      const type = String(sub.type || "").trim();
      const title = role || type || name || "subagent";
      const typeTag = type && type !== title ? type : "";
      const modelTag = sub.model && !/^inherit$/i.test(sub.model) ? String(sub.model).trim() : "";
      const prompt = String(sub.prompt || "").trim();
      let brief = firstToolLine(summary || prompt);
      if (brief === title) brief = "";
      const subId = String(sub.id || "").trim() || extractSubagentId(out);
      return { isSubagent: true, title, typeTag, modelTag, brief, prompt, output: out, subId, error: !!t.error };
    }
    return { isSubagent: false, name, summary, detail, output: out, error: !!t.error };
  }
  function renderToolItem(t, k, open) {
    const v = normalizeToolView(t);
    const cls = v.error ? "err" : (v.output ? "" : "pending");
    const isOpen = open.has(String(k));
    if (v.isSubagent) {
      const hasBody = !!(v.prompt || v.output);
      const stateLabel = v.error ? tx("detail.toolError", "出错") : (!v.output ? tx("st.unknown", "运行中") : "");
      const body = hasBody
        ? `<div class="sub-body">`
          + (v.prompt ? `<div class="tool-sec"><div class="tool-sec-h"><span>${esc(tx("detail.toolPrompt", "任务指令"))}</span></div><pre class="tool-pre sub-prompt">${esc(v.prompt)}</pre></div>` : "")
      + (v.output ? `<div class="tool-sec"><div class="tool-sec-h"><span>${esc(tx("detail.toolResult", "返回结果"))}</span>${v.subId ? `<span class="tool-sec-meta">${esc(v.subId.slice(0, 8))}</span>` : ""}</div><pre class="tool-pre">${esc(v.output)}</pre></div>` : "")
          + `</div>`
        : "";
      return `<details class="tool subagent ${cls}${hasBody ? " has-body" : ""}" data-i="${k}"${isOpen ? " open" : ""}>`
        + `<summary class="sub-sum">`
        + `<span class="sub-head"><span class="sub-dot" aria-hidden="true"></span><span class="sub-role">${esc(v.title)}</span>`
        + (v.typeTag ? `<span class="sub-tag">${esc(v.typeTag)}</span>` : "")
        + (v.modelTag ? `<span class="sub-meta">${esc(v.modelTag)}</span>` : "")
        + (stateLabel ? `<span class="sub-state">${esc(stateLabel)}</span>` : "")
        + `</span>`
        + (v.brief ? `<span class="sub-brief">${esc(v.brief)}</span>` : "")
        + `</summary>${body}</details>`;
    }
    const hasBody = !!(v.detail || v.output);
    let body = "";
    if (v.detail) {
      body = `<div class="tool-detail">`
        + `<div class="tool-sec"><div class="tool-sec-h"><span>${esc(tx("detail.toolArgs", "参数"))}</span></div><pre class="tool-pre">${esc(v.detail)}</pre></div>`
      + (v.output ? `<div class="tool-sec"><div class="tool-sec-h"><span>${esc(tx("detail.toolOutput", "输出"))}</span></div><pre class="tool-pre">${esc(v.output)}</pre></div>` : "")
        + `</div>`;
    } else if (v.output) {
      body = `<pre>${esc(v.output)}</pre>`;
    }
    return `<details class="tool ${cls}${hasBody ? " has-body" : ""}" data-i="${k}"${isOpen ? " open" : ""}>`
      + `<summary><span class="tname">${esc(v.name)}</span><span class="targ">${esc(v.summary)}</span></summary>`
      + body + `</details>`;
  }

  const WORKER_EVENT_WRAP_RE = /^\[collie\]\s+\d+\s+new\s+events?(?:\s*\([^)]*\))?\s*\n+/i;
  const WORKER_TRIGGER_HEAD_RE = /^#(t\d+)\s*·\s*([^\n]+)\n/;
  const WORKER_FOLLOW_WRAP_RE = /^\[collie\]\s+(?:Follow-up for this task|\d+\s+follow-ups for this task\s*\([^)]*\))\s*\n+/i;
  const WORKER_FOLLOW_HEAD_RE = /^#(t\d+)\s*·\s*(\d{1,2}:\d{2})\s*\n/;
  const WORKER_FOLLOW_SECTION_RE = /\n*#(t\d+)\s*·\s*\d{1,2}:\d{2}\s*\n/g;
  const WORKER_FOLLOW_WRAP_NEW_RE = /^Follow-up\s+\(ref\s+#(t\d+)\)\s*:\s*\n+/i;
  const WORKER_FOLLOW_BATCH_NEW_RE = /^Follow-ups\s+\(\d+\)\s*:\s*\n+/i;
  const WORKER_FOLLOW_REF_HEAD_RE = /^Ref\s+#(t\d+)\s*:\s*\n/i;
  const WORKER_FOLLOW_REF_SEC_RE = /\n*Ref\s+#(t\d+)\s*:\s*\n/gi;
  const WORKER_BRIEF_HEAD_RE = /^You are worker "([^"]+)", managed by Collie \([^)]+\)\.\s*Your task:\s*\n*/i;
  const WORKER_BRIEF_FOOT_RE = /\n+How this works:\s*\n[\s\S]*Collie relays between you and the human[\s\S]*$/i;
  const WORKER_BRIEF_FOOT_NEW_RE = /\n+Local collaboration notes for worker\s+"([^"]+)"\s*\(thread\s+[^)]+\)\s*:\s*\n[\s\S]*?(?=\n*(?:#t\d+\s*·\s*\d{1,2}:\d{2}|Ref\s+#t\d+:)\s*\n|$)/i;
  const WORKER_SPILLED_TAIL_RE = /(?:\s*(?:…|\.\.\.)\s*)?\[spilled;\s*run\s+`?(?:[^\s`]*\/)?collie\s+show\s+([a-z0-9_-]+)`?\]\s*$/i;
  const WORKER_MD_SIGNAL_RE = /(?:^|\n)\s*(?:#{1,4}\s|[-*+]\s|\d+\.\s|>\s|```)|`[^`\n]+`|\*\*[^*\n]+\*\*|\[[^\]]+\]\(https?:\/\//m;

  function isExplicitTaskBriefText(raw) {
    let body = String(raw || "").replace(/\r\n/g, "\n").trim();
    if (!body) return false;
    if (WORKER_FOLLOW_WRAP_RE.test(body) || WORKER_FOLLOW_WRAP_NEW_RE.test(body) || WORKER_FOLLOW_BATCH_NEW_RE.test(body)) {
      return false;
    }
    if (WORKER_EVENT_WRAP_RE.test(body)) {
      body = body.replace(WORKER_EVENT_WRAP_RE, "").trimStart();
      const headM = WORKER_TRIGGER_HEAD_RE.exec(body);
      if (headM) body = body.slice(headM[0].length);
      body = body.replace(/^  /gm, "").trim();
    }
    return WORKER_BRIEF_HEAD_RE.test(body) || WORKER_BRIEF_FOOT_NEW_RE.test(body);
  }

  function cleanSpilledMarkdownTail(src) {
    let s = String(src || "").replace(/(?:\s*(?:…|\.\.\.))+$/, "").trimEnd();
    if (!s) return "";
    const lines = s.split("\n");
    let last = lines[lines.length - 1];
    // Close an unmatched inline backtick or strip an unmatched opening bold marker caused by mid-token spill slicing.
    const ticks = (last.match(/(?<!\\)`/g) || []).length;
    if (ticks % 2 === 1) {
      const idx = last.lastIndexOf("`");
      last = idx === last.length - 1 ? last.slice(0, idx).trimEnd() : (last + "`");
    }
    const bolds = (last.match(/(?<!\\)\*\*/g) || []).length;
    if (bolds % 2 === 1) {
      const idx = last.lastIndexOf("**");
      last = last.slice(0, idx) + last.slice(idx + 2);
    }
    lines[lines.length - 1] = last.trimEnd();
    s = lines.join("\n").trimEnd();
    return s ? (s.endsWith("…") ? s : s + "…") : "";
  }

  function parseWorkerPromptEnvelope(raw, opts = {}) {
    let body = String(raw || "").replace(/\r\n/g, "\n").trim();
    let isEventEnvelope = false;
    let isTaskBrief = false;
    let isWorkerFollow = false;
    let triggerId = "";
    let time = "";
    let spilled = false;
    let spilledId = "";
    let restoredFull = false;

    if (WORKER_EVENT_WRAP_RE.test(body)) {
      isEventEnvelope = true;
      body = body.replace(WORKER_EVENT_WRAP_RE, "").trimStart();
      const headM = WORKER_TRIGGER_HEAD_RE.exec(body);
      if (headM) {
        triggerId = headM[1] || "";
        const timeM = headM[2].match(/\b(\d{1,2}:\d{2})\b(?:\s*$)/);
        if (timeM) time = timeM[1];
        body = body.slice(headM[0].length);
      }
      body = body.replace(/^  /gm, "").trim();
    }

    if (WORKER_FOLLOW_WRAP_RE.test(body)) {
      isWorkerFollow = true;
      isEventEnvelope = true;
      body = body.replace(WORKER_FOLLOW_WRAP_RE, "").trimStart();
      const headM = WORKER_FOLLOW_HEAD_RE.exec(body);
      if (headM) {
        triggerId = headM[1] || "";
        time = headM[2] || "";
        body = body.slice(headM[0].length).trim();
      }
    } else if (WORKER_FOLLOW_WRAP_NEW_RE.test(body)) {
      isWorkerFollow = true;
      isEventEnvelope = true;
      const m = WORKER_FOLLOW_WRAP_NEW_RE.exec(body);
      if (m) {
        triggerId = m[1] || "";
        body = body.slice(m[0].length).trim();
      }
    } else if (WORKER_FOLLOW_BATCH_NEW_RE.test(body)) {
      isWorkerFollow = true;
      isEventEnvelope = true;
      body = body.replace(WORKER_FOLLOW_BATCH_NEW_RE, "").trimStart();
      const headM = WORKER_FOLLOW_REF_HEAD_RE.exec(body);
      if (headM) {
        triggerId = headM[1] || "";
        body = body.slice(headM[0].length).trim();
      }
    }

    if (WORKER_BRIEF_HEAD_RE.test(body)) {
      isTaskBrief = true;
      body = body.replace(WORKER_BRIEF_HEAD_RE, "").trim();
      body = body.replace(WORKER_BRIEF_FOOT_RE, "").trim();
    }

    const newFootM = WORKER_BRIEF_FOOT_NEW_RE.exec(body);
    if (newFootM) {
      isTaskBrief = true;
      body = body.slice(0, newFootM.index).trim();
    }

    if (isWorkerFollow) {
      body = body.replace(WORKER_FOLLOW_SECTION_RE, "\n\n").replace(WORKER_FOLLOW_REF_SEC_RE, "\n\n").replace(/\n{3,}/g, "\n\n").trim();
    }

    const spillM = WORKER_SPILLED_TAIL_RE.exec(body);
    if (spillM) {
      spilled = true;
      spilledId = spillM[1] || "";
      body = body.slice(0, spillM.index).trimEnd();
    }

    const fullTask = String(opts?.fullTask || "").replace(/\r\n/g, "\n").trim();
    if (isTaskBrief && spilled && fullTask) {
      const headA = body.replace(/\s+/g, "").slice(0, 32);
      const headB = fullTask.replace(/\s+/g, "").slice(0, 32);
      if (fullTask.length > body.length && (!headA || headB.startsWith(headA.slice(0, 16)))) {
        body = fullTask;
        spilled = false;
        restoredFull = true;
      }
    }

    if (spilled) {
      body = cleanSpilledMarkdownTail(body);
    }

    if (opts?.forceTaskBrief && body) {
      isTaskBrief = true;
    }

    const isDispatched = isEventEnvelope || isTaskBrief || spilled || restoredFull;
    const useMarkdown = isDispatched || WORKER_MD_SIGNAL_RE.test(body);
    const lines = body ? body.split("\n").length : 0;
    const collapsible = isTaskBrief
      ? (body.length > 130 || lines > 3)
      : (body.length > 190 || lines > 4);

    return { body, isDispatched, isTaskBrief, triggerId, time, spilled, spilledId, restoredFull, useMarkdown, collapsible };
  }

  function renderWorkerUserBubble(parts, el, idx, isFirstUser, fullTask, opts = null) {
    const bodyRaw = parts.bodyRaw || "";
    const env = parseWorkerPromptEnvelope(bodyRaw, { fullTask: isFirstUser ? fullTask : "", forceTaskBrief: !!opts?.forceTaskBrief });
    const promptKey = `${idx}:${bodyRaw.length}:${bodyRaw.slice(0, 32)}`;
    const bodyId = `wd-pb-${el.id || "th"}-${idx}`;
    const isInitialTask = !!(isFirstUser && (el?.id === "wd-thread" || env.isTaskBrief || opts?.forceTaskBrief));
    const isDispatchedFollowup = !!(!isFirstUser && env.isDispatched);
    const shouldFoldDispatch = !!((isInitialTask || isDispatchedFollowup) && (env.body || parts.textHtml));
    if (shouldFoldDispatch) {
      const renderedHtml = env.body ? (env.useMarkdown || WORKER_MD_SIGNAL_RE.test(env.body) ? md(env.body) : linkUserFiles(esc(env.body))) : parts.textHtml;
      const kickerLabel = isInitialTask
        ? tx("worker.taskBgLabel", "任务背景")
        : tx("worker.followupLabel", "追发指令");
      const expandAria = isInitialTask
        ? tx("worker.taskBgExpandAria", "展开或收起初始任务背景")
        : tx("worker.followupExpandAria", "展开或收起追发指令");
      const preview = extractCleanIntent(env.body || bodyRaw) || firstCleanThreadLine(env.body || bodyRaw) || kickerLabel;
      const manualBrief = isInitialTask ? (el?._taskBriefManualState || null) : null;
      const hasManualKey = !!el?._expandedPromptKeys?.has?.(promptKey);
      const autoStartupOpen = !!(isInitialTask && opts?.startupAutoExpand && manualBrief == null && !hasManualKey);
      const expanded = manualBrief === "expanded"
        ? true
        : manualBrief === "collapsed"
          ? false
          : (hasManualKey || autoStartupOpen);
      const timeHtml = (!isInitialTask && env.time)
        ? `<span class="wd-tf-sep" aria-hidden="true">·</span><span class="wd-tf-time">${esc(env.time)}</span>`
        : "";
      return `<div class="msg user is-md is-task-fold${isDispatchedFollowup ? " is-followup" : ""}${expanded ? " is-expanded" : ""}${autoStartupOpen ? " is-startup-open" : ""}" data-prompt-key="${esc(promptKey)}"${isInitialTask ? ' data-initial-task="1"' : ""}>`
        + `<button type="button" class="wd-task-fold-head" aria-expanded="${expanded ? "true" : "false"}" aria-controls="${esc(bodyId)}" aria-label="${esc(expandAria)}">`
        + `<span class="wd-dp-bar" aria-hidden="true"></span>`
        + `<span class="wd-tf-kicker">${esc(kickerLabel)}</span>`
        + timeHtml
        + `<span class="wd-tf-sep" aria-hidden="true">·</span>`
        + `<span class="wd-tf-preview">${esc(preview)}</span>`
        + (env.spilled && !env.restoredFull ? `<span class="wd-tf-trunc">${esc(tx("worker.promptTruncated", "仅显示前段"))}</span>` : "")
        + tlChevronSvg()
        + `</button>`
        + `<div class="wd-task-fold-shell" id="${esc(bodyId)}"><div class="wd-task-fold-clip"><div class="wd-task-fold-body">${renderedHtml}</div></div></div>`
        + `</div>`;
    }
    const useRich = env.useMarkdown || env.collapsible;
    if (!useRich) {
      return `<div class="msg user">${parts.textHtml}</div>`;
    }
    const renderedHtml = env.body ? (env.useMarkdown ? md(env.body) : linkUserFiles(esc(env.body))) : parts.textHtml;
    const cls = ["msg", "user"];
    if (env.useMarkdown) cls.push("is-md");
    if (env.collapsible) cls.push("is-collapsible");
    if (!env.collapsible) {
      return `<div class="${cls.join(" ")}">${renderedHtml}</div>`;
    }
    return `<div class="${cls.join(" ")}" data-prompt-key="${esc(promptKey)}"><div class="wd-prompt-body" id="${esc(bodyId)}">${renderedHtml}</div><button type="button" class="wd-prompt-toggle" aria-expanded="false" aria-controls="${esc(bodyId)}"><span class="wd-pt-more">${esc(tx("worker.promptExpand", "展开完整指令"))}</span><span class="wd-pt-less">${esc(tx("worker.promptCollapse", "收起指令"))}</span><svg viewBox="0 0 16 16" aria-hidden="true"><path d="M4.25 6.25L8 10l3.75-3.75"/></svg></button></div>`;
  }

  function cancelBriefAutoCollapse(el) {
    if (!el) return;
    if (el._briefCollapseRaf1 && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(el._briefCollapseRaf1);
    }
    if (el._briefCollapseRaf2 && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(el._briefCollapseRaf2);
    }
    clearTimeout(el._briefCapTimer);
    el._briefCollapseRaf1 = 0;
    el._briefCollapseRaf2 = 0;
    el._briefCapTimer = 0;
  }

  function clearStartupCapAfterCollapse(el, foldEl) {
    if (!foldEl?.classList?.contains?.("is-startup-open")) return;
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced) {
      foldEl.classList.remove("is-startup-open");
      return;
    }
    if (el) clearTimeout(el._briefCapTimer);
    const timer = setTimeout(() => {
      if (el) el._briefCapTimer = 0;
      if (!foldEl.classList.contains("is-expanded")) {
        foldEl.classList.remove("is-startup-open");
      }
    }, 240);
    if (el) el._briefCapTimer = timer;
  }

  function scheduleStartupBriefAutoCollapse(el) {
    if (!el || el._taskBriefManualState != null) return;
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced || typeof requestAnimationFrame !== "function") return;
    const foldEl = el.querySelector?.('.msg.user.is-task-fold[data-initial-task="1"]');
    if (!foldEl || !foldEl.classList?.contains?.("is-task-fold") || foldEl.classList.contains("is-expanded")) return;
    const headBtn = foldEl.querySelector?.(".wd-task-fold-head");
    cancelBriefAutoCollapse(el);
    foldEl.classList.add("is-expanded", "is-startup-open");
    syncStartupBriefVH(foldEl);
    if (headBtn) headBtn.setAttribute("aria-expanded", "true");
    el._briefCollapseRaf1 = requestAnimationFrame(() => {
      el._briefCollapseRaf1 = 0;
      if (el._taskBriefManualState != null || !foldEl.isConnected) return;
      el._briefCollapseRaf2 = requestAnimationFrame(() => {
        el._briefCollapseRaf2 = 0;
        if (el._taskBriefManualState != null || !foldEl.isConnected) return;
        foldEl.classList.remove("is-expanded");
        if (headBtn) headBtn.setAttribute("aria-expanded", "false");
        clearStartupCapAfterCollapse(el, foldEl);
      });
    });
  }

  function hasTurnRealProgress(groups) {
    if (!Array.isArray(groups) || !groups.length) return false;
    if (groups.length > 1) return true;
    const g0 = groups[0];
    if (!g0) return false;
    return (Array.isArray(g0.segments) && g0.segments.length > 0) || !g0.user?.isFirstUser;
  }

  function shouldAutoExpandStartupBrief(el, ctx = null) {
    if (!el || el._taskBriefManualState != null) return false;
    if (el._hadRealProgress) return false;
    const c = ctx || (el.id === "wd-thread" ? resolveWorkerContext() : null);
    if (c) {
      const w = c.supW;
      const pane = c.liveAgent || (!c.past ? c.livePane : null);
      if (w?.ended || w?.last_report || c.past) return false;
      const st = resolveEffectiveWorkerStatus(w, pane);
      if (st === "done" || st === "idle" || st === "gone" || st === "error" || st === "failed") return false;
      if (st !== "starting") {
        const createdMs = parseCreatedMs(w?.created_at || pane?.created_at || pane?.started);
        if (createdMs > 0 && (Date.now() - createdMs) >= 45000) return false;
      }
    } else if (el.id === "thread" && current) {
      const curAgent = find(current);
      const curW = getWorkerLookup().byPane.get(current);
      if (curW?.ended || curW?.last_report) return false;
      const st = resolveEffectiveWorkerStatus(curW, curAgent);
      if (st === "done" || st === "idle" || st === "gone" || st === "error" || st === "failed") return false;
      if (st !== "starting") {
        const createdMs = parseCreatedMs(curW?.created_at || curAgent?.created_at || curAgent?.started);
        if (createdMs > 0 && (Date.now() - createdMs) >= 45000) return false;
      }
    }
    return true;
  }

  function renderStartupRailHtml(label, opts = null) {
    const soloCls = opts?.solo ? " is-solo" : "";
    const segAttr = opts?.segKey ? ` data-seg-key="${esc(opts.segKey)}"` : "";
    const actHtml = opts?.actionHtml || "";
    return `<div class="wd-startup-note${soloCls} tl-rail is-startup-rail"${segAttr}>`
      + `<div class="tl-step is-static is-running is-startup-node">`
      + `<div class="tl-step-row">`
      + `<span class="tl-node" aria-hidden="true"><span class="tl-node-live"><span class="tl-node-core"></span></span></span>`
      + `<div class="tl-main"><div class="tl-line${actHtml ? " wd-startup-rail-line" : ""}"><span class="tl-verb wd-startup-label">${esc(label)}</span>${actHtml}</div></div>`
      + `</div></div></div>`;
  }

  function syncStartupBriefVH(root, v = lastVH) {
    if (!root || !v) return;
    const briefBody = root.classList?.contains?.("is-startup-open")
      ? root.querySelector?.(":scope > .wd-task-fold-shell .wd-task-fold-body")
      : root.querySelector?.(".msg.user.is-task-fold.is-startup-open > .wd-task-fold-shell .wd-task-fold-body");
    if (briefBody) setVHProp(briefBody, v);
  }

  function syncExpandedPrompts(el) {
    if (!el || typeof el.querySelectorAll !== "function") return;
    syncStartupBriefVH(el);
    const keys = el._expandedPromptKeys;
    const manualBrief = el._taskBriefManualState || null;
    if (!keys?.size && !manualBrief) return;
    for (const node of el.querySelectorAll(".msg.user.is-collapsible[data-prompt-key], .msg.user.is-task-fold[data-prompt-key]")) {
      const isInit = node.dataset?.initialTask === "1";
      const btn = node.querySelector?.(".wd-prompt-toggle, .wd-task-fold-head");
      if (isInit && manualBrief === "collapsed") {
        node.classList.remove("is-expanded", "is-startup-open");
        if (btn) btn.setAttribute("aria-expanded", "false");
        continue;
      }
      if (isInit && manualBrief === "expanded") {
        node.classList.add("is-expanded");
        node.classList.remove("is-startup-open");
        if (btn) btn.setAttribute("aria-expanded", "true");
        continue;
      }
      const k = node.dataset?.promptKey;
      if (!k || !keys?.has?.(k)) continue;
      node.classList.add("is-expanded");
      if (btn) btn.setAttribute("aria-expanded", "true");
    }
  }

  function cancelStepDetAnim(det) {
    if (!det) return;
    if (det._stepOpenRaf1) {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(det._stepOpenRaf1);
      det._stepOpenRaf1 = 0;
    }
    if (det._stepOpenRaf2) {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(det._stepOpenRaf2);
      det._stepOpenRaf2 = 0;
    }
    if (det._stepCloseTimer) {
      clearTimeout(det._stepCloseTimer);
      det._stepCloseTimer = 0;
    }
    if (det._stepCloseOnEnd && det._stepCloseShell) {
      det._stepCloseShell.removeEventListener?.("transitionend", det._stepCloseOnEnd);
    }
    det._stepCloseOnEnd = null;
    det._stepCloseShell = null;
  }
  function getStepDetShell(det) {
    if (!det) return null;
    try {
      const s = det.querySelector?.(":scope > .tl-det-shell");
      if (s) return s;
    } catch {}
    return det.querySelector?.(".tl-det-shell") || null;
  }
  function syncStepDetOpenState(el, det, isOpen) {
    const st = el ? ensureTlState(el) : null;
    if (!st || !det) return;
    const sid = det.dataset?.detStep;
    const tid = det.dataset?.stepTurn || "";
    const capKey = det.closest?.(".tl-capsule[data-capsule]")?.dataset?.capsule || tid;
    if (!sid) return;
    if (isOpen) {
      st.openStepIds.add(sid);
      if (capKey && (st.activeTurnIds.has(capKey) || (tid && st.activeTurnIds.has(tid)))) {
        st.pinnedTurnIds.add(capKey);
        if (tid) st.pinnedTurnIds.add(tid);
      }
    } else {
      st.openStepIds.delete(sid);
    }
  }
  function bindLazyToolRuns(el) {
    if (!el || el._lazyRunBound || typeof el.addEventListener !== "function") return;
    el._lazyRunBound = true;
    el.addEventListener("toggle", (ev) => {
      const det = ev.target;
      if (!det) return;
      if (!det.open) {
        cancelStepDetAnim(det);
        det.classList?.remove?.("is-restored-open", "is-opening-prep", "is-closing");
      }
      if (det.classList?.contains?.("compact-sep")) {
        const ck = det.dataset?.compactKey;
        if (ck) {
          if (!el._openCompactKeys) el._openCompactKeys = new Set();
          if (det.open) el._openCompactKeys.add(ck);
          else el._openCompactKeys.delete(ck);
        }
        if (det.open && !det._programmaticToggle) {
          scrollExpandedFoldIntoView(el, det, det.querySelector?.("summary") || det);
        }
        return;
      }
      if (det.open && det.classList?.contains?.("toolrun")) {
        const body = det.querySelector?.(".toolrun-body[data-lazy-run]");
        const k = body?.dataset?.lazyRun;
        if (!k) return;
        const rec = el._lazyRuns?.get?.(k);
        if (!rec) return;
        delete body.dataset.lazyRun;
        const emptyOpen = new Set();
        body.innerHTML = rec.items.map((t, idx) => renderToolItem(t, rec.start + idx, emptyOpen)).join("");
        return;
      }
      const st = ensureTlState(el);
      if (det.classList?.contains?.("tl-step-det")) {
        const sid = det.dataset?.detStep;
        if (!sid) return;
        if (det.open) {
          if (det.classList?.contains?.("is-closing")) return;
          syncStepDetOpenState(el, det, true);
          if (!det._programmaticToggle && !det.classList?.contains?.("is-restored-open")) {
            scrollExpandedFoldIntoView(el, det, det.querySelector?.("summary.tl-step-sum") || det);
          }
        } else {
          syncStepDetOpenState(el, det, false);
        }
      }
    }, true);
    el.addEventListener("click", (ev) => {
      const stepSum = ev.target?.closest?.("summary.tl-step-sum");
      if (stepSum) {
        if (ev.target?.closest?.("a, button, input, select, textarea")) return;
        const det = stepSum.closest?.("details.tl-step-det");
        if (!det) return;
        const shell = getStepDetShell(det);
        const noMotion = prefersReducedMotion() || (typeof document !== "undefined" && document.hidden) || !shell;
        const isClosing = !!det.classList?.contains?.("is-closing");
        const isOpeningPrep = !!det.classList?.contains?.("is-opening-prep");

        if (det.open && isClosing) {
          // Rapid click mid-close: cancel closing and smoothly reverse back to open.
          ev.preventDefault();
          cancelStepDetAnim(det);
          det.classList.remove("is-closing", "is-opening-prep", "is-restored-open");
          syncStepDetOpenState(el, det, true);
          scrollExpandedFoldIntoView(el, det, stepSum);
          return;
        }
        if (det.open && isOpeningPrep) {
          // Rapid click before Frame 1 even expanded: abort cleanly back to closed.
          ev.preventDefault();
          cancelStepDetAnim(det);
          det.classList.remove("is-opening-prep", "is-closing", "is-restored-open");
          syncStepDetOpenState(el, det, false);
          det.open = false;
          return;
        }
        if (det.open) {
          if (noMotion) {
            cancelStepDetAnim(det);
            det.classList?.remove?.("is-opening-prep", "is-closing", "is-restored-open");
            return;
          }
          ev.preventDefault();
          cancelStepDetAnim(det);
          det.classList.remove("is-restored-open", "is-opening-prep");
          syncStepDetOpenState(el, det, false);
          const sc = scroller(el);
          if (sc) cancelFoldRevealScroll(sc);
          det.classList.add("is-closing");
          const finishClose = (tev) => {
            if (tev) {
              if (tev.target !== shell) return;
              if (tev.propertyName && tev.propertyName !== "grid-template-rows") return;
            }
            if (!det.classList?.contains?.("is-closing")) {
              cancelStepDetAnim(det);
              return;
            }
            cancelStepDetAnim(det);
            det.classList.remove("is-closing");
            det.open = false;
          };
          det._stepCloseShell = shell;
          det._stepCloseOnEnd = finishClose;
          shell.addEventListener?.("transitionend", finishClose);
          det._stepCloseTimer = setTimeout(() => finishClose(null), 260);
          return;
        }
        if (noMotion) {
          cancelStepDetAnim(det);
          det.classList?.remove?.("is-opening-prep", "is-closing", "is-restored-open");
          return;
        }
        ev.preventDefault();
        cancelStepDetAnim(det);
        det.classList.remove("is-closing", "is-restored-open");
        det.classList.add("is-opening-prep");
        det.open = true;
        syncStepDetOpenState(el, det, true);
        const releaseOpenPrep = () => {
          det._stepOpenRaf1 = 0;
          det._stepOpenRaf2 = 0;
          det.classList?.remove?.("is-opening-prep");
        };
        if (typeof requestAnimationFrame === "function") {
          det._stepOpenRaf1 = requestAnimationFrame(() => {
            det._stepOpenRaf1 = 0;
            if (!det.open || det.classList?.contains?.("is-closing")) {
              det.classList?.remove?.("is-opening-prep");
              return;
            }
            det._stepOpenRaf2 = requestAnimationFrame(releaseOpenPrep);
          });
        } else {
          releaseOpenPrep();
        }
        return;
      }
      const capToggle = ev.target?.closest?.("[data-toggle-capsule]");
      if (capToggle) {
        const cap = capToggle.closest?.(".tl-capsule[data-capsule]");
        if (!cap) return;
        const st = ensureTlState(el);
        const segKey = cap.dataset.capsule;
        if (!segKey) return;
        const turnId = cap.closest?.(".turn[data-turn-id]")?.dataset?.turnId || "";
        const expanded = cap.classList.toggle("is-expanded");
        const headBtn = cap.querySelector?.(".tl-cap-head");
        if (headBtn) headBtn.setAttribute("aria-expanded", expanded ? "true" : "false");
        const railShell = cap.querySelector?.(":scope > .tl-rail-shell") || cap.querySelector?.(".tl-rail-shell");
        if (railShell) {
          railShell.inert = !expanded;
          if (expanded) railShell.removeAttribute?.("inert");
          else railShell.setAttribute?.("inert", "");
        }
        const isLive = cap.classList.contains("is-live");
        const inActiveTurn = isLive || (!!turnId && st.activeTurnIds.has(turnId));
        if (expanded) {
          st.openTurnIds.add(segKey);
          st.closedTurnIds.delete(segKey);
          if (inActiveTurn) {
            st.pinnedTurnIds.add(segKey);
            if (turnId) st.pinnedTurnIds.add(turnId);
          }
          const inner = cap.querySelector?.(".tl-rail-inner[data-lazy-turn]");
          const key = inner?.dataset?.lazyTurn;
          if (key && st.lazyTurns.has(key)) {
            const lazySteps = st.lazyTurns.get(key);
            st.lazyTurns.delete(key);
            delete inner.dataset.lazyTurn;
            const grouped = tlGroupConsecutiveSteps(lazySteps);
            inner.innerHTML = grouped.map((s) => renderTlStep(s, st)).join("");
            if (inner.nodeType === 1) hydrateRichContent(inner);
          }
          scrollExpandedFoldIntoView(el, cap, headBtn || cap);
        } else {
          st.openTurnIds.delete(segKey);
          st.closedTurnIds.add(segKey);
          st.pinnedTurnIds.delete(segKey);
          if (turnId) {
            const prefix = turnId + ":";
            let otherPinned = false;
            for (const pk of st.pinnedTurnIds) {
              if (pk !== turnId && pk.startsWith(prefix)) { otherPinned = true; break; }
            }
            if (!otherPinned) st.pinnedTurnIds.delete(turnId);
          }
        }
        return;
      }
      const grpToggle = ev.target?.closest?.("[data-toggle-read-group]");
      if (grpToggle) {
        const stepEl = grpToggle.closest?.(".tl-step[data-group-id]");
        if (!stepEl) return;
        const st = ensureTlState(el);
        const gid = stepEl.dataset.groupId;
        if (!gid) return;
        const open = stepEl.classList.toggle("is-group-open");
        grpToggle.setAttribute("aria-expanded", open ? "true" : "false");
        if (open) {
          st.openGroupIds.add(gid);
          scrollExpandedFoldIntoView(el, stepEl, grpToggle);
        } else {
          st.openGroupIds.delete(gid);
        }
        return;
      }
      const btn = ev.target?.closest?.("[data-copy-step]");
      if (!btn) return;
      ev.preventDefault();
      ev.stopPropagation();
      const sid = btn.dataset?.copyStep;
      const payload = sid ? el._tlState?.copyPayloads?.get?.(sid) : "";
      if (!payload) return;
      copyText(payload).then((ok) => {
        if (!ok) return;
        btn.textContent = tx("common.copied", "已复制");
        clearTimeout(btn._copyResetTimer);
        btn._copyResetTimer = setTimeout(() => {
          btn.textContent = tx("common.copy", "复制");
        }, 1200);
      });
    });
  }
  function tlHash32(s) {
    let h = 2166136261;
    const str = String(s || "");
    for (let i = 0; i < str.length; i++) {
      h ^= str.charCodeAt(i);
      h = Math.imul(h, 16777619);
    }
    return (h >>> 0).toString(16);
  }
  const CLAUDE_COMPACT_CONT_PREFIX = "this session is being continued from a previous conversation that ran out of context";
  function isClaudeCompactContinuationText(text) {
    const t = String(text || "").trim().toLowerCase();
    return !!t && t.startsWith(CLAUDE_COMPACT_CONT_PREFIX);
  }
  function isCompactContinuationMsg(m) {
    if (!m) return false;
    return m.kind === "compaction" || (m.kind === "user" && isClaudeCompactContinuationText(m.text));
  }
  function groupThreadMsgs(msgs, opts = null) {
    const turns = [];
    const seenTurnIds = new Map();
    const isEnded = !!opts?.isEnded;
    const isLiveWorking = !isEnded && !!(opts?.isLiveWorking ?? opts?.isWorking);
    const isWaiting = !isEnded && !!opts?.isWaiting;
    const hasEarlier = !!opts?.hasEarlier;
    let cur = null;
    let seenUser = false;

    const allocTurnId = (preferred, seed) => {
      const base = preferred || ("turn-" + tlHash32(seed));
      const count = seenTurnIds.get(base) || 0;
      seenTurnIds.set(base, count + 1);
      return count === 0 ? base : `${base}-${count}`;
    };
    const startTurn = (userMsg, userIdx, isFirstUser) => {
      const seed = userMsg ? `u:${String(userMsg.text || "").slice(0, 96)}` : `pre:${turns.length}`;
      const id = allocTurnId(userMsg?.turn_id || "", seed);
      cur = {
        kind: "turn",
        id,
        user: userMsg ? { msg: userMsg, index: userIdx, isFirstUser } : null,
        rawItems: [],
        segments: [],
        replies: [],
        asks: [],
        status: "done",
        isLastTurn: false,
      };
      turns.push(cur);
    };

    for (let i = 0; i < msgs.length; i++) {
      const m = msgs[i];
      if (!m) continue;
      if (isCompactContinuationMsg(m)) {
        if (!cur) startTurn(null, -1, false);
        cur.rawItems.push({ msg: m.kind === "compaction" ? m : { ...m, kind: "compaction" }, index: i });
        continue;
      }
      if (m.kind === "user") {
        const isFirstUser = !seenUser && (
          !hasEarlier ||
          isExplicitTaskBriefText(m.text) ||
          (!!opts?.fullTask && isSameBriefText(parseUserParts(m.text).bodyRaw || m.text, opts.fullTask))
        );
        seenUser = true;
        startTurn(m, i, isFirstUser);
        continue;
      }
      if (!cur) startTurn(null, -1, false);
      if (!cur.user && m.turn_id && cur.rawItems.length === 0) {
        cur.id = allocTurnId(m.turn_id, `m:${m.turn_id}`);
      }
      cur.rawItems.push({ msg: m, index: i });
    }

    for (let ti = 0; ti < turns.length; ti++) {
      const turn = turns[ti];
      const isLast = ti === turns.length - 1;
      turn.isLastTurn = isLast;
      const raw = turn.rawItems;

      let curSteps = [];
      let stepSegCount = 0;
      const flushSteps = () => {
        if (!curSteps.length) return;
        const segKey = stepSegCount === 0 ? turn.id : `${turn.id}:seg${stepSegCount}`;
        stepSegCount++;
        turn.segments.push({ kind: "steps", segKey, steps: curSteps, status: "done" });
        curSteps = [];
      };
      const isInterimAssistant = (idx) => {
        const m = raw[idx]?.msg;
        if (!m || m.kind !== "assistant") return false;
        if (m.phase === "interim") return true;
        for (let k = idx + 1; k < raw.length; k++) {
          const nk = raw[k]?.msg?.kind;
          if (nk === "ask" || nk === "compaction") return false;
          if (nk === "thought" || nk === "tool" || nk === "assistant") return true;
        }
        return false;
      };

      for (let j = 0; j < raw.length; j++) {
        const item = raw[j];
        const m = item.msg;
        if (m.kind === "thought" || m.kind === "tool") {
          curSteps.push(item);
        } else if (m.kind === "ask") {
          flushSteps();
          turn.asks.push(item);
          turn.segments.push({ kind: "ask", item });
        } else if (m.kind === "compaction") {
          flushSteps();
          turn.segments.push({ kind: "compaction", item });
        } else if (m.kind === "assistant") {
          if (!String(m.text || "").trim()) continue;
          flushSteps();
          if (isInterimAssistant(j)) {
            turn.segments.push({ kind: "interim", item });
          } else {
            turn.replies.push(item);
            turn.segments.push({ kind: "reply", item });
          }
        }
      }
      flushSteps();

      let anySegActive = false;
      let lastStepSegIdx = -1;
      for (let si = 0; si < turn.segments.length; si++) {
        if (turn.segments[si].kind === "steps") lastStepSegIdx = si;
      }
      for (let si = 0; si < turn.segments.length; si++) {
        const seg = turn.segments[si];
        if (seg.kind !== "steps") continue;
        const isTrailingSeg = isLast && si === turn.segments.length - 1;
        let segRunning = false;
        let segPending = false;
        if (!isEnded) {
          for (const s of seg.steps) {
            if (s.msg.status === "running") segRunning = true;
          }
          if (seg.steps.length > 0) {
            const lastS = seg.steps[seg.steps.length - 1].msg;
            if (lastS.status === "running" || (lastS.kind === "tool" && !lastS.output && !lastS.error && !lastS.status)) {
              segPending = true;
            }
          }
        }
        if (!isEnded && isTrailingSeg && (segRunning || isLiveWorking || segPending)) {
          seg.status = "active";
          seg.waiting = false;
          anySegActive = true;
        } else if (!isEnded && isLast && isWaiting && si === lastStepSegIdx) {
          seg.status = "active";
          seg.waiting = true;
          anySegActive = true;
        } else {
          seg.status = "done";
          seg.waiting = false;
        }
      }
      if (!isEnded && isLast && (anySegActive || ((isLiveWorking || isWaiting) && turn.replies.length === 0))) {
        turn.status = "active";
        turn.isWaiting = isWaiting;
      } else {
        turn.status = "done";
        turn.isWaiting = false;
      }

      const hasFinalReply = turn.replies.length > 0;
      const hasExplicitFinal = turn.replies.some((r) => r.msg?.phase === "final");
      const canFoldTurn = turn.status === "done" && (
        (!isLast || isEnded || (!isLiveWorking && !isWaiting)) || (hasFinalReply && hasExplicitFinal)
      );
      if (canFoldTurn) {
        let mergeLimit = -1;
        if (hasFinalReply) {
          for (let si = turn.segments.length - 1; si >= 0; si--) {
            if (turn.segments[si].kind === "reply") { mergeLimit = si; break; }
          }
        } else {
          let stepSegs = 0, hasInterim = false;
          for (let si = 0; si < turn.segments.length; si++) {
            const k = turn.segments[si].kind;
            if (k === "steps") stepSegs++;
            else if (k === "interim") hasInterim = true;
          }
          if (hasInterim || stepSegs > 1) mergeLimit = turn.segments.length;
        }
        if (mergeLimit > 0) {
          const merged = [];
          let buf = [];
          let mergedStepSeq = 0;
          const flushBuf = () => {
            if (!buf.length) return;
            const segKey = mergedStepSeq === 0 ? turn.id : `${turn.id}:seg${mergedStepSeq}`;
            mergedStepSeq++;
            merged.push({ kind: "steps", segKey, steps: buf, status: "done" });
            buf = [];
          };
          for (let si = 0; si < turn.segments.length; si++) {
            const seg = turn.segments[si];
            if (si < mergeLimit && seg.kind === "steps") {
              for (const stItem of seg.steps) buf.push(stItem);
            } else if (si < mergeLimit && seg.kind === "interim") {
              buf.push({ ...seg.item, asNote: true });
            } else {
              flushBuf();
              if (seg.kind === "steps") {
                const segKey = mergedStepSeq === 0 ? turn.id : `${turn.id}:seg${mergedStepSeq}`;
                mergedStepSeq++;
                merged.push({ ...seg, segKey });
              } else {
                merged.push(seg);
              }
            }
          }
          flushBuf();
          turn.segments = merged;
        }
      }
    }

    return turns;
  }

  function captureWdSkelOpacity(el) {
    if (!el || typeof el.querySelector !== "function") return "";
    const sk = el.querySelector(".thread-skel .sk");
    if (!sk || typeof getComputedStyle !== "function") return "";
    try {
      const raw = parseFloat(getComputedStyle(sk).opacity);
      if (Number.isFinite(raw) && raw > 0.05) {
        return Math.max(0.35, Math.min(0.85, raw)).toFixed(3);
      }
    } catch {}
    return "";
  }

  function clearWdSkelVeil(el) {
    if (!el) return;
    clearTimeout(el._veilTimer);
    el._veilTimer = 0;
    const veil = el._skelVeil;
    el._skelVeil = null;
    if (veil) {
      if (el._veilOnEnd) veil.removeEventListener?.("animationend", el._veilOnEnd);
      veil.remove?.();
      if (veil.parentElement?.removeChild) {
        try { veil.parentElement.removeChild(veil); } catch {}
      }
    }
    el._veilOnEnd = null;
  }

  function spawnWdSkelVeil(el, skelOpacity = "") {
    if (!el || el.id !== "wd-thread" || typeof document.createElement !== "function") return;
    const host = el.parentElement || $("#wd-chat");
    if (!host || typeof host.appendChild !== "function") return;
    clearWdSkelVeil(el);
    const veil = document.createElement("div");
    veil.className = "wd-skel-veil";
    veil.setAttribute("aria-hidden", "true");
    if (skelOpacity) veil.style?.setProperty?.("--wd-skel-start-op", String(skelOpacity));
    veil.innerHTML = SKELETON;
    el._skelVeil = veil;
    host.appendChild(veil);
    const finish = (ev) => {
      if (ev && ev.target !== veil) return;
      if (el._skelVeil === veil) clearWdSkelVeil(el);
    };
    el._veilOnEnd = finish;
    veil.addEventListener?.("animationend", finish);
    el._veilTimer = setTimeout(finish, 190);
  }

  function isWdCrispRevealBlock(node) {
    if (!node || node.nodeType !== 1) return false;
    const tag = String(node.tagName || "").toUpperCase();
    if (tag === "PRE" || tag === "TABLE" || tag === "FIGURE" || tag === "IMG" || tag === "SVG" || tag === "DETAILS" || tag === "HR") return true;
    const cl = node.classList;
    if (!cl || typeof cl.contains !== "function") return false;
    return !!(
      cl.contains("code-block") || cl.contains("md-code") || cl.contains("md-table") || cl.contains("md-table-card") ||
      cl.contains("md-math-block") || cl.contains("rv-card") || cl.contains("md-metrics") || cl.contains("md-steps") ||
      cl.contains("thumbs") || cl.contains("md-img-btn") || cl.contains("snap-card") || cl.contains("artifact-chips") ||
      cl.contains("file-gallery-wrap") || cl.contains("file-gallery") || cl.contains("md-gallery") ||
      cl.contains("att-video-wrap") || cl.contains("att-video-card") || cl.contains("msg-files") ||
      cl.contains("md-callout") || cl.contains("md-fold") || cl.contains("tl-capsule") ||
      cl.contains("ask-card") || cl.contains("compact-sep") || cl.contains("mine-group") ||
      cl.contains("termcard") || (cl.contains("msg") && cl.contains("user"))
    );
  }

  function stripWdRevealUnits(el) {
    if (!el) return;
    const nodes = el._revealNodes;
    el._revealNodes = null;
    if (!Array.isArray(nodes) || !nodes.length) return;
    for (const n of nodes) {
      n?.removeAttribute?.("data-wd-reveal");
      n?.style?.removeProperty?.("--wd-delay");
    }
  }

  function detachWdRevealListeners(el) {
    if (!el) return;
    if (el._revealOnEnd) {
      el.removeEventListener?.("animationend", el._revealOnEnd);
      el._revealOnEnd = null;
    }
    if (el._revealFastForward) {
      const sc = el._revealFastSc || scroller(el);
      sc?.removeEventListener?.("touchstart", el._revealFastForward);
      sc?.removeEventListener?.("wheel", el._revealFastForward);
      sc?.removeEventListener?.("pointerdown", el._revealFastForward);
      el._revealFastForward = null;
      el._revealFastSc = null;
    }
  }

  function clearWdContentReveal(el) {
    if (!el) return;
    clearTimeout(el._revealTimer);
    el._revealTimer = 0;
    el._revealBackfillDelay = 0;
    detachWdRevealListeners(el);
    stripWdRevealUnits(el);
    el.classList?.remove?.("is-content-reveal");
  }

  function clearWdSwitchFade(el) {
    if (!el) return;
    clearTimeout(el._swapTimer);
    el._swapTimer = 0;
    if (el._swapOnEnd) {
      el.removeEventListener?.("animationend", el._swapOnEnd);
      el._swapOnEnd = null;
    }
    if (!el.classList?.contains?.("is-content-reveal")) {
      stripWdRevealUnits(el);
    }
    el.classList?.remove?.("is-worker-swap");
  }

  function applyWdRevealStagger(el, mode = "reveal") {
    const kids = getThreadTurnNodes(el);
    if (!kids.length) return { units: [], lastTarget: null, maxDelay: 0, settleMs: mode === "swap" ? 180 : 240 };
    const tailKids = kids.length > 6 ? kids.slice(kids.length - 6) : kids;
    const sc = scroller(el);
    const scRect = typeof sc?.getBoundingClientRect === "function" ? sc.getBoundingClientRect() : null;
    const hasGeom = !!(scRect && scRect.height > 0 && (sc?.clientHeight || 0) > 0);
    const vpTop = hasGeom ? scRect.top - 16 : -Infinity;
    const vpBot = hasGeom ? scRect.bottom + 24 : Infinity;

    // Batch-read bounding rects first (zero interleaved read/write layout thrash).
    const isVisibleNode = (n) => {
      if (!hasGeom || typeof n?.getBoundingClientRect !== "function") return true;
      const r = n.getBoundingClientRect();
      if (!r || (r.height <= 0 && r.width <= 0)) return false;
      return r.bottom > vpTop && r.top < vpBot;
    };

    const collected = [];
    const pushAssistantUnits = (msgEl) => {
      const blocks = msgEl.children ? Array.from(msgEl.children) : [];
      if (blocks.length < 2) {
        collected.push(msgEl);
        return;
      }
      const visBlocks = hasGeom ? blocks.filter(isVisibleNode) : blocks.slice(-6);
      const source = visBlocks.length ? visBlocks : blocks.slice(-4);
      for (const b of source) {
        const tag = String(b.tagName || "").toUpperCase();
        if ((tag === "UL" || tag === "OL") && b.children && b.children.length >= 2 && b.children.length <= 6 && collected.length < 6) {
          const lis = Array.from(b.children).filter((li) => String(li.tagName || "").toUpperCase() === "LI");
          const visLis = hasGeom ? lis.filter(isVisibleNode) : lis;
          if (visLis.length >= 2) {
            for (const li of visLis.slice(0, 4)) collected.push(li);
            continue;
          }
        }
        collected.push(b);
      }
    };

    const visRows = hasGeom ? tailKids.filter(isVisibleNode) : tailKids;
    const activeRows = visRows.length ? visRows : tailKids.slice(-4);
    for (const row of activeRows) {
      if (row.classList?.contains?.("turn") && row.children?.length) {
        const segs = Array.from(row.children);
        const visSegs = hasGeom ? segs.filter(isVisibleNode) : segs;
        const chosenSegs = visSegs.length ? visSegs : segs;
        for (const seg of chosenSegs) {
          if (seg.classList?.contains?.("assistant")) pushAssistantUnits(seg);
          else collected.push(seg);
        }
      } else if (row.classList?.contains?.("assistant")) {
        pushAssistantUnits(row);
      } else {
        collected.push(row);
      }
    }

    // Keep stagger budget tight and viewport-focused (max 8 slots; overflow shares the cap delay).
    const units = collected.length > 10 ? collected.slice(collected.length - 10) : collected;
    const isSwap = mode === "swap";
    const maxDelayCap = isSwap ? 72 : 132;
    const n = units.length;
    const step = isSwap
      ? (n <= 4 ? 20 : 14)
      : (n <= 3 ? 34 : n <= 5 ? 28 : n <= 7 ? 22 : 18);
    const durFluid = isSwap ? 180 : 240;
    const durCrisp = isSwap ? 180 : 210;
    let maxDelay = 0;
    let lastTarget = null;
    let maxEnd = durFluid;

    // Batch-write GPU animation attributes and delays (zero layout reads after this point).
    for (let i = 0; i < units.length; i++) {
      const u = units[i];
      const crisp = isWdCrispRevealBlock(u);
      const delay = Math.min(i * step, maxDelayCap);
      u.setAttribute?.("data-wd-reveal", crisp ? "crisp" : "fluid");
      if (delay > 0) u.style?.setProperty?.("--wd-delay", `${delay}ms`);
      else u.style?.removeProperty?.("--wd-delay");
      const endAt = delay + (crisp ? durCrisp : durFluid);
      if (endAt >= maxEnd || !lastTarget) {
        maxEnd = endAt;
        maxDelay = Math.max(maxDelay, delay);
        lastTarget = u;
      }
    }
    el._revealNodes = units;
    return { units, lastTarget, maxDelay, settleMs: maxEnd };
  }

  function triggerWdSwitchFade(el) {
    if (!el?.classList) return;
    clearWdSwitchFade(el);
    clearWdContentReveal(el);
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced) return;
    const { lastTarget, settleMs } = applyWdRevealStagger(el, "swap");
    el.classList.add("is-worker-swap");
    const done = (ev) => {
      if (ev) {
        if (ev.animationName && ev.animationName !== "wd-switch-lift" && ev.animationName !== "wd-switch-fade") return;
        if (lastTarget && ev.target !== lastTarget && ev.target !== el) {
          if (typeof el.getAnimations === "function") {
            const running = el.getAnimations({ subtree: true }).some(
              (a) => a.playState === "running" && (a.animationName === "wd-switch-lift" || a.animationName === "wd-switch-fade")
            );
            if (running) return;
          } else {
            return;
          }
        }
      }
      clearWdSwitchFade(el);
    };
    el._swapOnEnd = done;
    el.addEventListener?.("animationend", done);
    el._swapTimer = setTimeout(done, settleMs + 60);
  }

  function triggerWdContentReveal(el, opts = null) {
    if (!el?.classList) return;
    clearWdSwitchFade(el);
    clearWdContentReveal(el);
    clearWdSkelVeil(el);
    el.classList.remove("is-switching-load");
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced) return;
    const { lastTarget, settleMs } = applyWdRevealStagger(el, "reveal");
    if (opts?.fromSkel) spawnWdSkelVeil(el, opts.skelOpacity || "");
    el._revealBackfillDelay = Math.max(220, Math.min(320, settleMs));
    el.classList.add("is-content-reveal");
    const done = (ev) => {
      if (ev) {
        if (ev.animationName && ev.animationName !== "wd-content-reveal" && ev.animationName !== "wd-turn-lift") return;
        if (lastTarget && ev.target !== lastTarget && ev.target !== el) {
          if (typeof el.getAnimations === "function") {
            const running = el.getAnimations({ subtree: true }).some(
              (a) => a.playState === "running" && (a.animationName === "wd-content-reveal" || a.animationName === "wd-turn-lift")
            );
            if (running) return;
          } else {
            return;
          }
        }
      }
      clearWdContentReveal(el);
    };
    el._revealOnEnd = done;
    el.addEventListener?.("animationend", done);
    const sc = scroller(el);
    if (sc && typeof sc.addEventListener === "function") {
      const fastForward = () => { clearWdContentReveal(el); };
      el._revealFastForward = fastForward;
      el._revealFastSc = sc;
      sc.addEventListener("touchstart", fastForward, { passive: true, once: true });
      sc.addEventListener("wheel", fastForward, { passive: true, once: true });
      sc.addEventListener("pointerdown", fastForward, { passive: true, once: true });
    }
    el._revealTimer = setTimeout(done, settleMs + 70);
  }

  function markStreamBlockEntering(node, staggerIdx = 0) {
    if (!node || node.nodeType !== 1 || typeof node.setAttribute !== "function") return;
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced) return;
    const crisp = isWdCrispRevealBlock(node);
    const delay = staggerIdx > 0 ? Math.min(staggerIdx * 28, 112) : 0;
    node.setAttribute("data-wd-stream-in", crisp ? "crisp" : "1");
    if (delay > 0) node.style?.setProperty?.("--wd-delay", `${delay}ms`);
    else node.style?.removeProperty?.("--wd-delay");
    clearTimeout(node._streamInTimer);
    if (node._streamInOnEnd) {
      node.removeEventListener?.("animationend", node._streamInOnEnd);
      node._streamInOnEnd = null;
    }
    const done = (ev) => {
      if (ev && ev.target !== node) return;
      clearTimeout(node._streamInTimer);
      node._streamInTimer = 0;
      if (node._streamInOnEnd) {
        node.removeEventListener?.("animationend", node._streamInOnEnd);
        node._streamInOnEnd = null;
      }
      node.removeAttribute?.("data-wd-stream-in");
      node.style?.removeProperty?.("--wd-delay");
    };
    node._streamInOnEnd = done;
    node.addEventListener?.("animationend", done);
    node._streamInTimer = setTimeout(done, delay + 270);
  }

  function markAssistantBubbleReveal(assistantEl) {
    if (!assistantEl || !assistantEl.classList?.contains?.("assistant")) return false;
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced) return false;
    const blocks = assistantEl.children ? Array.from(assistantEl.children) : [];
    if (blocks.length < 2) {
      markStreamBlockEntering(assistantEl, 0);
      return true;
    }
    const cap = Math.min(blocks.length, 6);
    for (let i = 0; i < cap; i++) {
      markStreamBlockEntering(blocks[i], i);
    }
    return true;
  }

  function markNodeEntering(node) {
    if (!node?.classList) return;
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced) return;
    node.classList.add("is-entering");
    clearTimeout(node._enterTimer);
    const done = () => {
      clearTimeout(node._enterTimer);
      node._enterTimer = 0;
      node.classList?.remove?.("is-entering");
    };
    node.addEventListener?.("animationend", done, { once: true });
    node._enterTimer = setTimeout(done, 260);
  }
  function markNodeEarlierEntering(node, staggerIdx = 0) {
    if (!node?.classList) return;
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced) return;
    const delay = staggerIdx > 0 ? Math.min(staggerIdx * WD_EARLIER_STAGGER_STEP_MS, WD_EARLIER_STAGGER_MAX_MS) : 0;
    if (delay > 0) node.style?.setProperty?.("--wd-earlier-delay", `${delay}ms`);
    else node.style?.removeProperty?.("--wd-earlier-delay");
    node.classList.add("is-earlier-entering");
    clearTimeout(node._earlierEnterTimer);
    if (node._earlierEnterOnEnd) {
      node.removeEventListener?.("animationend", node._earlierEnterOnEnd);
      node._earlierEnterOnEnd = null;
    }
    const done = (ev) => {
      if (ev && ev.target !== node) return;
      clearTimeout(node._earlierEnterTimer);
      node._earlierEnterTimer = 0;
      if (node._earlierEnterOnEnd) {
        node.removeEventListener?.("animationend", node._earlierEnterOnEnd);
        node._earlierEnterOnEnd = null;
      }
      node.classList?.remove?.("is-earlier-entering");
      node.style?.removeProperty?.("--wd-earlier-delay");
    };
    node._earlierEnterOnEnd = done;
    node.addEventListener?.("animationend", done);
    node._earlierEnterTimer = setTimeout(done, delay + WD_EARLIER_ENTER_MS + 80);
  }
  function markEarlierNodesEntering(nodes) {
    if (!nodes || !nodes.length) return;
    const list = nodes.length > WD_EARLIER_ANIM_CAP ? nodes.slice(-WD_EARLIER_ANIM_CAP) : nodes;
    for (let i = list.length - 1; i >= 0; i--) {
      markNodeEarlierEntering(list[i], list.length - 1 - i);
    }
  }
  function patchTlRailInPlace(curInner, nextInner, dirtyNodes = null) {
    if (!curInner || !nextInner) return false;
    if (nextInner.dataset?.lazyTurn) {
      curInner.dataset.lazyTurn = nextInner.dataset.lazyTurn;
      if (curInner.innerHTML !== "") curInner.innerHTML = "";
      return true;
    }
    if (curInner.dataset?.lazyTurn) delete curInner.dataset.lazyTurn;
    if (!curInner.children || !nextInner.children || typeof curInner.insertBefore !== "function") {
      if (curInner.innerHTML !== nextInner.innerHTML) {
        curInner.innerHTML = nextInner.innerHTML;
        dirtyNodes?.push(curInner);
      }
      return true;
    }
    const keyOf = (n) => n?.dataset?.stepId || n?.dataset?.groupId || "";
    const existingByKey = new Map();
    for (const ch of Array.from(curInner.children)) {
      const k = keyOf(ch);
      if (k) existingByKey.set(k, ch);
    }
    const nextNodes = Array.from(nextInner.children);
    const keepSet = new Set();
    let cursor = curInner.firstElementChild;
    for (const nextEl of nextNodes) {
      const k = keyOf(nextEl);
      const curEl = k ? existingByKey.get(k) : null;
      if (curEl) {
        keepSet.add(curEl);
        if (curEl !== cursor) curInner.insertBefore(curEl, cursor || null);
        else cursor = cursor.nextElementSibling;
        // Preserve open <details> (and in-flight collapse animations) without touching DOM.
        const curDet0 = curEl.querySelector?.("details.tl-step-det");
        const curOpen = !!curDet0?.open;
        const curClosing = !!curDet0?.classList?.contains?.("is-closing");
        if (curEl.outerHTML !== nextEl.outerHTML) {
          const wasGrpOpen = curEl.classList?.contains?.("is-group-open");
          curEl.className = nextEl.className;
          if (wasGrpOpen) curEl.classList.add("is-group-open");
          const curDet = curDet0;
          const nextDet = nextEl.querySelector?.("details.tl-step-det");
          if (curDet && nextDet) {
            const curSum = curDet.querySelector?.("summary.tl-step-sum");
            const nextSum = nextDet.querySelector?.("summary.tl-step-sum");
            if (curSum && nextSum && curSum.innerHTML !== nextSum.innerHTML) {
              const curLine = curSum.querySelector?.(".tl-line");
              const nextLine = nextSum.querySelector?.(".tl-line");
              const curVerb = curLine?.querySelector?.(".tl-verb");
              const nextVerb = nextLine?.querySelector?.(".tl-verb");
              const curTarget = curLine?.querySelector?.(".tl-target");
              const nextTarget = nextLine?.querySelector?.(".tl-target");
              const curNode = curSum.querySelector?.(".tl-node");
              const nextNode = nextSum.querySelector?.(".tl-node");
              const curBadge = curLine?.querySelector?.(".tl-badge");
              const nextBadge = nextLine?.querySelector?.(".tl-badge");
              const sameStepHeader = !!(
                curLine && nextLine &&
                curNode && nextNode && curNode.innerHTML === nextNode.innerHTML &&
                curVerb && nextVerb && curVerb.textContent === nextVerb.textContent &&
                !!curTarget === !!nextTarget && (!curTarget || curTarget.textContent === nextTarget.textContent) &&
                !!curBadge === !!nextBadge && (!curBadge || curBadge.outerHTML === nextBadge.outerHTML)
              );
              if (sameStepHeader) {
                const curDur = curLine.querySelector?.(".tl-dur");
                const nextDur = nextLine.querySelector?.(".tl-dur");
                const curChev = curLine.querySelector?.(".tl-chev");
                if (curDur && nextDur) {
                  const nStarted = nextDur.dataset?.startedAt || "";
                  if (!curDur.dataset?.startedAt || curDur.dataset.startedAt !== nStarted) {
                    if (nStarted) curDur.dataset.startedAt = nStarted;
                    else delete curDur.dataset.startedAt;
                    if (curDur.textContent !== nextDur.textContent) curDur.textContent = nextDur.textContent;
                  }
                } else if (nextDur && !curDur) {
                  curLine.insertBefore(nextDur, curChev || null);
                } else if (!nextDur && curDur) {
                  curDur.remove();
                }
                const curWh = curSum.querySelector?.(".tl-whisper");
                const nextWh = nextSum.querySelector?.(".tl-whisper");
                if (curWh && nextWh) {
                  if (curWh.textContent !== nextWh.textContent) curWh.textContent = nextWh.textContent;
                  curWh.hidden = !!nextWh.hidden;
                } else if (nextWh && !curWh) {
                  curSum.querySelector?.(".tl-main")?.appendChild?.(nextWh);
                } else if (!nextWh && curWh) {
                  curWh.remove();
                }
              } else {
                curSum.innerHTML = nextSum.innerHTML;
              }
            }
            const curBody = curDet.querySelector?.(".tl-detail");
            const nextBody = nextDet.querySelector?.(".tl-detail");
            if (curBody && nextBody && curBody.innerHTML !== nextBody.innerHTML) {
              curBody.innerHTML = nextBody.innerHTML;
              dirtyNodes?.push(curBody);
            }
            if (curOpen && !curClosing && !curDet.open) {
              curDet._programmaticToggle = true;
              curDet.open = true;
              queueMicrotask(() => { curDet._programmaticToggle = false; });
            }
          } else if (curEl.innerHTML !== nextEl.innerHTML) {
            cancelStepDetAnim(curDet);
            curEl.innerHTML = nextEl.innerHTML;
            dirtyNodes?.push(curEl);
          }
        }
      } else {
        curInner.insertBefore(nextEl, cursor || null);
        keepSet.add(nextEl);
        dirtyNodes?.push(nextEl);
      }
    }
    for (const ch of Array.from(curInner.children)) {
      if (!keepSet.has(ch)) {
        cancelStepDetAnim(ch.querySelector?.("details.tl-step-det"));
        ch.remove();
      }
    }
    return true;
  }
  function patchCapsuleInPlace(curCap, nextCap, animateNew, dirtyNodes = null) {
    if (!curCap || !nextCap || typeof curCap.querySelector !== "function") return false;
    if (curCap.dataset && nextCap.dataset) {
      if (nextCap.dataset.capsule !== undefined) curCap.dataset.capsule = nextCap.dataset.capsule;
      if (nextCap.dataset.segKey !== undefined) curCap.dataset.segKey = nextCap.dataset.segKey;
      if (nextCap.dataset.anchorKey !== undefined) curCap.dataset.anchorKey = nextCap.dataset.anchorKey;
    }
    const wasLive = curCap.classList.contains("is-live");
    const nextLive = nextCap.classList.contains("is-live");
    const nextWaiting = nextCap.classList.contains("is-waiting");
    const nextExpanded = nextCap.classList.contains("is-expanded");
    curCap.classList.toggle("is-live", nextLive);
    curCap.classList.toggle("is-waiting", nextWaiting);
    curCap.classList.toggle("is-done", !nextLive);
    curCap.classList.toggle("is-expanded", nextExpanded);
    const curHead = curCap.querySelector(":scope > .tl-cap-head");
    const nextHead = nextCap.querySelector(":scope > .tl-cap-head");
    if (curHead && nextHead) {
      if (curHead.dataset && nextHead.dataset && nextHead.dataset.toggleCapsule !== undefined) {
        curHead.dataset.toggleCapsule = nextHead.dataset.toggleCapsule;
      }
      curHead.setAttribute("aria-expanded", nextExpanded ? "true" : "false");
      const nextHeadTitle = nextHead.getAttribute?.("title") || "";
      if (nextHeadTitle) curHead.setAttribute("title", nextHeadTitle);
      else curHead.removeAttribute?.("title");
      const curIco = curHead.querySelector(".tl-cap-ico");
      const nextIco = nextHead.querySelector(".tl-cap-ico");
      if (curIco && nextIco && curIco.innerHTML !== nextIco.innerHTML) curIco.innerHTML = nextIco.innerHTML;
      const curMain = curHead.querySelector(".tl-cap-main");
      const nextMain = nextHead.querySelector(".tl-cap-main");
      if (curMain && nextMain) {
        const curShim = curMain.querySelector(".shimmer-phrase");
        const nextShim = nextMain.querySelector(".shimmer-phrase");
        if (wasLive && nextLive && curShim && nextShim) {
          // Keep the exact .shimmer-phrase node alive so GPU shimmer never resets mid-stream.
          if (curShim.textContent !== nextShim.textContent) curShim.textContent = nextShim.textContent;
          const curSum = curMain.querySelector(".tl-cap-summary");
          const nextSum = nextMain.querySelector(".tl-cap-summary");
          if (nextSum && curSum) {
            if (curSum.className !== nextSum.className) curSum.className = nextSum.className;
            if (curSum.textContent !== nextSum.textContent) curSum.textContent = nextSum.textContent;
            const nextTitle = nextSum.getAttribute?.("title") || "";
            const curTitle = curSum.getAttribute?.("title") || "";
            if (curTitle !== nextTitle) {
              if (nextTitle) curSum.setAttribute("title", nextTitle);
              else curSum.removeAttribute?.("title");
            }
          } else if (nextSum && !curSum) {
            curMain.appendChild(nextSum);
          } else if (!nextSum && curSum) {
            curSum.remove();
          }
          const curWarn = curMain.querySelector(".tl-done-warn");
          const nextWarn = nextMain.querySelector(".tl-done-warn");
          if (nextWarn && curWarn) {
            if (curWarn.textContent !== nextWarn.textContent) curWarn.textContent = nextWarn.textContent;
          } else if (nextWarn && !curWarn) {
            curMain.appendChild(nextWarn);
          } else if (!nextWarn && curWarn) {
            curWarn.remove();
          }
        } else if (curMain.innerHTML !== nextMain.innerHTML) {
          curMain.innerHTML = nextMain.innerHTML;
        }
      }
      const curRight = curHead.querySelector(".tl-cap-right");
      const nextRight = nextHead.querySelector(".tl-cap-right");
      if (curRight && nextRight) {
        const curDur = curRight.querySelector(".tl-cap-dur");
        const nextDur = nextRight.querySelector(".tl-cap-dur");
        const curChev = curRight.querySelector(".tl-chev");
        if (nextDur && curDur) {
          if (nextDur.dataset?.durFor !== undefined && curDur.dataset) curDur.dataset.durFor = nextDur.dataset.durFor;
          const nStarted = nextDur.dataset?.startedAt || "";
          if (curDur.dataset?.startedAt && curDur.dataset.startedAt === nStarted) {
            // Timer is already ticking smoothly on curDur; avoid overwriting text on every poll.
          } else {
            if (nStarted) curDur.dataset.startedAt = nStarted;
            else delete curDur.dataset.startedAt;
            if (curDur.textContent !== nextDur.textContent) curDur.textContent = nextDur.textContent;
          }
        } else if (nextDur && !curDur && curChev) {
          curRight.insertBefore(nextDur, curChev);
        } else if (!nextDur && curDur && curChev) {
          curDur.remove();
        } else if (curRight.innerHTML !== nextRight.innerHTML) {
          curRight.innerHTML = nextRight.innerHTML;
        }
      }
    }
    const curVp = curCap.querySelector(":scope > .tl-ticker-shell .tl-ticker-viewport");
    const nextVp = nextCap.querySelector(":scope > .tl-ticker-shell .tl-ticker-viewport");
    if (curVp && nextVp && curVp.dataset && nextVp.dataset && nextVp.dataset.toggleCapsule !== undefined) {
      curVp.dataset.toggleCapsule = nextVp.dataset.toggleCapsule;
    }
    if (curVp && nextVp && nextLive) {
      const existingRows = new Map();
      for (const row of Array.from(curVp.children)) {
        const sid = row.dataset?.stepId || "";
        if (sid) existingRows.set(sid, row);
      }
      const nextRows = Array.from(nextVp.children);
      const keepRows = new Set();
      let rCur = curVp.firstElementChild;
      for (const nr of nextRows) {
        const sid = nr.dataset?.stepId || "";
        const er = sid ? existingRows.get(sid) : null;
        if (er) {
          keepRows.add(er);
          if (er !== rCur) curVp.insertBefore(er, rCur || null);
          else rCur = rCur.nextElementSibling;
          const ageCls = Array.from(nr.classList).find((c) => c.startsWith("age-")) || "age-0";
          er.classList.remove("age-0", "age-1", "age-2");
          er.classList.add(ageCls);
          if (er.innerHTML !== nr.innerHTML) er.innerHTML = nr.innerHTML;
        } else {
          nr.classList.remove("is-entering");
          curVp.insertBefore(nr, rCur || null);
          keepRows.add(nr);
          if (animateNew) markNodeEntering(nr);
        }
      }
      for (const row of Array.from(curVp.children)) {
        if (!keepRows.has(row)) row.remove();
      }
    }
    const curRailShell = curCap.querySelector(":scope > .tl-rail-shell");
    if (curRailShell) {
      curRailShell.inert = !nextExpanded;
      if (nextExpanded) curRailShell.removeAttribute?.("inert");
      else curRailShell.setAttribute?.("inert", "");
    }
    const curRail = curCap.querySelector(":scope > .tl-rail-shell .tl-rail-inner");
    const nextRail = nextCap.querySelector(":scope > .tl-rail-shell .tl-rail-inner");
    if (curRail && nextRail) {
      const nextLazy = nextRail.getAttribute?.("data-lazy-turn");
      if (nextLazy) curRail.setAttribute?.("data-lazy-turn", nextLazy);
      else curRail.removeAttribute?.("data-lazy-turn");
      patchTlRailInPlace(curRail, nextRail, dirtyNodes);
    }
    return true;
  }
  function stampAssistantRawBlocks(node) {
    if (!node || !node.classList?.contains?.("assistant")) return;
    if (typeof node.innerHTML === "string") node._rawInnerHtml = node.innerHTML;
    if (!node.children) return;
    for (const ch of Array.from(node.children)) stampRawBlockTree(ch);
  }
  function patchAssistantContentInPlace(curEl, nextEl, dirtyNodes = null, animateNew = false) {
    if (!curEl || !nextEl) return false;
    const nextRaw = nextEl.innerHTML;
    if (curEl._rawInnerHtml !== undefined && curEl._rawInnerHtml === nextRaw) {
      return true;
    }
    const curKids = curEl.children ? Array.from(curEl.children) : null;
    const nextKids = nextEl.children ? Array.from(nextEl.children) : null;
    const hasOnlyElemChildren = (node, kids) => {
      if (!kids) return false;
      if (!node.childNodes) return true;
      for (const n of node.childNodes) {
        if (n.nodeType !== 1) return false;
      }
      return true;
    };
    const canBlockPatch = !!(
      curKids && nextKids &&
      curKids.length > 0 && nextKids.length > 0 &&
      typeof curEl.appendChild === "function" &&
      hasOnlyElemChildren(curEl, curKids) &&
      hasOnlyElemChildren(nextEl, nextKids) &&
      curKids.every((c) => typeof c.outerHTML === "string" && (c._rawOuterHtml !== undefined || c.outerHTML !== "")) &&
      nextKids.every((c) => typeof c.outerHTML === "string" && c.outerHTML !== "")
    );
    if (!canBlockPatch) {
      if (curEl.innerHTML !== nextRaw) {
        curEl.innerHTML = nextRaw;
        stampAssistantRawBlocks(curEl);
        dirtyNodes?.push(curEl);
      }
      return true;
    }
    patchAssistantBlocksFrom(curEl, 0, nextKids, dirtyNodes, !!animateNew);
    curEl._rawInnerHtml = nextRaw;
    return true;
  }
  function patchTurnInPlace(curTurn, nextTurn, animateNew, el = null, patchDirty = null) {
    if (!curTurn || !nextTurn || !curTurn.children || !nextTurn.children || typeof curTurn.insertBefore !== "function") return false;
    const dirtyNodes = patchDirty?.nodes || null;
    curTurn.dataset.turnStatus = nextTurn.dataset.turnStatus || "";
    const curByKey = new Map();
    const curByAnchor = new Map();
    const curChildren = Array.from(curTurn.children);
    for (const ch of curChildren) {
      const k = ch.dataset?.segKey || "";
      if (k && !curByKey.has(k)) curByKey.set(k, ch);
      const ak = ch.dataset?.anchorKey || "";
      if (ak && !curByAnchor.has(ak)) curByAnchor.set(ak, ch);
    }
    const nextChildren = Array.from(nextTurn.children);
    const nextAnchors = new Set();
    for (const nc of nextChildren) {
      const nak = nc.dataset?.anchorKey || "";
      if (nak) nextAnchors.add(nak);
    }
    const fallbackCapByNext = new Map();
    if (el?._animateEarlierPrepend) {
      for (const liveFlag of [true, false]) {
        const unmatchedCur = curChildren.filter((ch) =>
          ch.classList?.contains?.("tl-capsule")
          && ch.classList.contains("is-live") === liveFlag
          && !(ch.dataset?.anchorKey && nextAnchors.has(ch.dataset.anchorKey))
        );
        const unmatchedNext = nextChildren.filter((nc) =>
          (nc.dataset?.segKey || "").startsWith("cap:")
          && nc.classList?.contains?.("tl-capsule")
          && nc.classList.contains("is-live") === liveFlag
          && !(nc.dataset?.anchorKey && curByAnchor.has(nc.dataset.anchorKey))
        );
        const pairs = Math.min(unmatchedCur.length, unmatchedNext.length);
        for (let pi = 0; pi < pairs; pi++) {
          fallbackCapByNext.set(
            unmatchedNext[unmatchedNext.length - 1 - pi],
            unmatchedCur[unmatchedCur.length - 1 - pi]
          );
        }
      }
    }
    const kept = new Set();
    let cursor = curTurn.firstElementChild;
    for (const nextChild of nextChildren) {
      const k = nextChild.dataset?.segKey || "";
      const ak = nextChild.dataset?.anchorKey || "";
      let curChild = ak ? curByAnchor.get(ak) : null;
      if (curChild && kept.has(curChild)) curChild = null;
      if (!curChild && fallbackCapByNext.has(nextChild)) {
        const fb = fallbackCapByNext.get(nextChild);
        if (fb && !kept.has(fb)) {
          curChild = fb;
          el._mutatedPrependNodes?.add?.(fb);
        }
      }
      if (!curChild && k) {
        const byK = curByKey.get(k);
        const byKAnchor = byK?.dataset?.anchorKey || "";
        const allowReuseByKey = !el?._animateEarlierPrepend || !ak || !byKAnchor || byKAnchor === ak;
        if (byK && !kept.has(byK) && allowReuseByKey && (!byKAnchor || !nextAnchors.has(byKAnchor) || (ak && byKAnchor === ak))) {
          curChild = byK;
        }
      }
      if (curChild) {
        kept.add(curChild);
        if (curChild !== cursor) curTurn.insertBefore(curChild, cursor || null);
        else cursor = cursor.nextElementSibling;
        if (curChild.dataset && nextChild.dataset) {
          if (k) curChild.dataset.segKey = k;
          if (ak) curChild.dataset.anchorKey = ak;
          if (nextChild.dataset.compactKey !== undefined) curChild.dataset.compactKey = nextChild.dataset.compactKey;
        }
        if (k === "u") {
          const curPk = curChild.dataset?.promptKey || curChild.querySelector?.("[data-prompt-key]")?.dataset?.promptKey || "";
          const nextPk = nextChild.dataset?.promptKey || nextChild.querySelector?.("[data-prompt-key]")?.dataset?.promptKey || "";
          if (curPk && curPk === nextPk) {
            const curFold = curChild.classList?.contains?.("is-task-fold") ? curChild : curChild.querySelector?.(".msg.user.is-task-fold");
            const nextFold = nextChild.classList?.contains?.("is-task-fold") ? nextChild : nextChild.querySelector?.(".msg.user.is-task-fold");
            if (curFold && nextFold) {
              const curExp = curFold.classList.contains("is-expanded");
              const nextExp = nextFold.classList.contains("is-expanded");
              if (curExp && !nextExp && el?._taskBriefManualState !== "expanded") {
                curFold.classList.remove("is-expanded");
                curFold.querySelector?.(".wd-task-fold-head")?.setAttribute?.("aria-expanded", "false");
                clearStartupCapAfterCollapse(el, curFold);
              }
            }
            continue;
          }
          if (curChild.outerHTML !== nextChild.outerHTML) {
            curChild.replaceWith(nextChild);
            kept.delete(curChild);
            kept.add(nextChild);
            dirtyNodes?.push(nextChild);
            if (patchDirty) patchDirty.promptChanged = true;
          }
        } else if (k.startsWith("cap:") && curChild.classList?.contains?.("tl-capsule") && nextChild.classList?.contains?.("tl-capsule")) {
          if (el?._animateEarlierPrepend && curChild.classList.contains("is-expanded")) {
            const curFirstStep = curChild.querySelector?.(".tl-rail-inner")?.firstElementChild;
            const nextFirstStep = nextChild.querySelector?.(".tl-rail-inner")?.firstElementChild;
            const curFK = curFirstStep?.dataset?.stepId || curFirstStep?.dataset?.groupId || "";
            const nextFK = nextFirstStep?.dataset?.stepId || nextFirstStep?.dataset?.groupId || "";
            if (curFK !== nextFK) {
              el._mutatedPrependNodes?.add?.(curChild);
            }
          }
          patchCapsuleInPlace(curChild, nextChild, animateNew, dirtyNodes);
        } else if (k.startsWith("cmp:") && curChild.classList?.contains?.("compact-sep") && nextChild.classList?.contains?.("compact-sep")) {
          const curOpen = !!curChild.open;
          const curSum = curChild.querySelector?.("summary.compact-sep-sum");
          const nextSum = nextChild.querySelector?.("summary.compact-sep-sum");
          if (curSum && nextSum && curSum.innerHTML !== nextSum.innerHTML) curSum.innerHTML = nextSum.innerHTML;
          const curBody = curChild.querySelector?.(".compact-sep-body");
          const nextBody = nextChild.querySelector?.(".compact-sep-body");
          if (curBody && nextBody && curBody.innerHTML !== nextBody.innerHTML) {
            curBody.innerHTML = nextBody.innerHTML;
            dirtyNodes?.push(curBody);
          }
          if (curOpen) {
            curChild._programmaticToggle = true;
            curChild.open = true;
            queueMicrotask(() => { curChild._programmaticToggle = false; });
          }
        } else if ((k.startsWith("rep:") || k.startsWith("int:")) && curChild.classList?.contains?.("assistant") && nextChild.classList?.contains?.("assistant")) {
          curChild.classList.toggle("is-interim", nextChild.classList.contains("is-interim"));
          patchAssistantContentInPlace(curChild, nextChild, dirtyNodes, !!animateNew);
        } else if (curChild.className === nextChild.className) {
          if (curChild.innerHTML !== nextChild.innerHTML) {
            curChild.innerHTML = nextChild.innerHTML;
            dirtyNodes?.push(curChild);
          }
        } else {
          curChild.replaceWith(nextChild);
          kept.delete(curChild);
          kept.add(nextChild);
          if (nextChild.classList?.contains?.("assistant")) stampAssistantRawBlocks(nextChild);
          dirtyNodes?.push(nextChild);
        }
      } else {
        curTurn.insertBefore(nextChild, cursor || null);
        kept.add(nextChild);
        if (nextChild.classList?.contains?.("assistant")) stampAssistantRawBlocks(nextChild);
        dirtyNodes?.push(nextChild);
        if (k === "u" && patchDirty) patchDirty.promptChanged = true;
        if (patchDirty?.earlierNodes) patchDirty.earlierNodes.push(nextChild);
        if (animateNew) {
          if (nextChild.classList?.contains?.("assistant") && nextChild.children?.length >= 2) {
            markAssistantBubbleReveal(nextChild);
          } else {
            markNodeEntering(nextChild);
          }
        }
      }
    }
    for (const ch of Array.from(curTurn.children)) {
      if (!kept.has(ch)) ch.remove();
    }
    return true;
  }

  function alignForwardTurnOverlap(oldIds, turnIds, allowTargetOffset = false) {
    if (!oldIds?.length || !turnIds?.length) return null;
    if (allowTargetOffset) {
      const pos = turnIds.indexOf(oldIds[0]);
      if (pos >= 0 && pos + oldIds.length <= turnIds.length && oldIds.every((id, idx) => turnIds[pos + idx] === id)) {
        return { dropHead: 0, targetStart: pos };
      }
    } else if (turnIds.length >= oldIds.length && oldIds.every((id, idx) => turnIds[idx] === id)) {
      return { dropHead: 0, targetStart: 0 };
    }
    const firstNewIdxInOld = oldIds.indexOf(turnIds[0]);
    if (firstNewIdxInOld > 0) {
      const overlap = oldIds.length - firstNewIdxInOld;
      if (overlap <= turnIds.length && oldIds.slice(firstNewIdxInOld).every((id, k) => turnIds[k] === id)) {
        return { dropHead: firstNewIdxInOld, targetStart: 0 };
      }
    } else if (oldIds.length >= 2 && turnIds.length >= 2) {
      const secondInOld = oldIds.indexOf(turnIds[1]);
      if (secondInOld >= 1) {
        const drop = secondInOld - 1;
        const overlap = oldIds.length - drop;
        if (overlap >= 2 && overlap <= turnIds.length && oldIds.slice(secondInOld).every((id, k) => turnIds[1 + k] === id)) {
          return { dropHead: drop, targetStart: 0 };
        }
      }
    }
    return null;
  }
  function appendStreamTurns(el, blocksSlice, hydrateTargets) {
    if (!blocksSlice.length) return true;
    const appended = parseHtmlNodes(blocksSlice.join(""));
    if (appended && appended.length && typeof el.appendChild === "function") {
      for (const node of appended) {
        for (const a of node.querySelectorAll?.(".msg.assistant") || []) stampAssistantRawBlocks(a);
        el.appendChild(node);
        hydrateTargets?.push(node);
        const multiAsst = node.classList?.contains?.("turn") && node.children?.length
          ? Array.from(node.children).filter((c) => c.classList?.contains?.("assistant") && c.children?.length >= 2)
          : [];
        if (multiAsst.length && node.children.length <= 3) {
          for (const seg of Array.from(node.children)) {
            if (seg.classList?.contains?.("assistant") && seg.children?.length >= 2) {
              markAssistantBubbleReveal(seg);
            } else {
              markNodeEntering(seg);
            }
          }
        } else {
          markNodeEntering(node);
        }
      }
      return true;
    }
    el.insertAdjacentHTML("beforeend", blocksSlice.join(""));
    return false;
  }

  function drawThread(msgs, el = $("#thread"), empty = tx("detail.emptyThread", "还没有对话。发一条消息开始吧。"), drawOpts = null) {
    const wasChunking = !!el._chunking;
    const wasBackfilling = !!el._backfilling;
    const prevChunkState = wasChunking ? el._chunkState : null;
    const cancelChunking = () => {
      clearTimeout(el._chunkTimer);
      el._chunkTimer = 0;
      el._chunking = false;
      el._backfilling = false;
      el._startBackfill = null;
      el._fillViewportTail = null;
      el._chunkState = null;
    };
    const hadSkelEl = !!el.querySelector?.(".thread-skel");
    const hadSkel = !!(drawOpts?.revealFromSkel && hadSkelEl);
    const skelOpacity = hadSkel ? captureWdSkelOpacity(el) : "";
    const hadStartup = !!(drawOpts?.revealFromSkel && el.id === "wd-thread" && !hadSkel && !el._blocks && !wasChunking && (el.querySelector?.(".wd-startup-note") || el.querySelector?.(".wd-startup-fallback")));
    const hadStartupInitialBrief = !!(hadStartup && el.querySelector?.('.msg.user.is-task-fold[data-initial-task="1"]'));
    const hadColdWait = !!(drawOpts?.revealFromSkel && el.id === "wd-thread" && (el._awaitingLoad || el.classList?.contains?.("is-switching-load")));
    let shouldReveal = hadSkel || hadStartup || hadColdWait;
    const wasStartupBriefOpen = !!el._startupBriefAutoExpanded;
    const skipSyncScroll = !!drawOpts?.skipSyncScroll;
    const rest = el._restore;
    const was = skipSyncScroll ? true : (rest ? !!rest.atBottom : (el._fresh || !el.childElementCount || wasChunking || nearBottom(el)));
    if (msgs.length) el._fresh = false;
    if (!msgs.length) {
      cancelChunking();
      cancelThreadStreamPacer(el);
      el._streamSeenSegs = null;
      stopStreamBottomFollow(el);
      stopTlLiveTicker(el);
      if (el.id === "wd-thread") {
        syncWorkerTodoUI(null);
        const ctx = resolveWorkerContext();
        if (isKnownAgentWorker(ctx)) {
          renderStartupPlaceholder(el, ctx.supW?.task || "");
          return;
        }
      } else if (el.id === "thread" && current) {
        const curAgent = find(current);
        const curW = findWorkerForPane(current, curAgent);
        if (isKnownAgentPane(current, curAgent, curW)) {
          renderStartupPlaceholder(el, curW?.task || "");
          return;
        }
      }
      clearStartupFallback(el);
      cancelBriefAutoCollapse(el);
      el._startupBriefAutoExpanded = false;
      el._hasInitialTaskAtTop = false;
      el.innerHTML = `<div class="thread-empty">${empty}</div>`;
      el._sig = ""; el._rawMsgsSig = ""; el._tailRawSig = ""; el._tailCacheKey = ""; el._blocks = null; el._turnIds = null; el._turnDataSigs = null; el._turnContentKeys = null; el._lazyRuns = null; el._hasRunningStep = false; el._isEnded = false;
      if (el.id === "wd-thread") {
        el._awaitingLoad = false;
        el.classList?.remove?.("is-switching-load");
        if (shouldReveal) triggerWdContentReveal(el, { fromSkel: hadSkel, skelOpacity });
      }
      return;
    }
    if (el.id === "wd-thread") {
      el._awaitingLoad = false;
      el.classList?.remove?.("is-switching-load");
    }
    clearStartupFallback(el);
    const wdCtx = el.id === "wd-thread" ? resolveWorkerContext() : null;
    const curPaneObj = el.id === "thread" && current ? find(current) : null;
    const fullTask = wdCtx
      ? (wdCtx.supW?.task || "")
      : (el.id === "thread" && current ? (findWorkerForPane(current, curPaneObj)?.task || "") : "");
    const workerCwd = wdCtx
      ? (wdCtx.liveAgent?.cwd || wdCtx.livePane?.cwd || wdCtx.supW?.cwd || wdCtx.past?.cwd || "")
      : (curPaneObj?.cwd || (current ? findWorkerForPane(current, curPaneObj)?.cwd : "") || "");
    const workerMach = wdCtx
      ? (wdCtx.liveAgent?.machine || wdCtx.livePane?.machine || wdCtx.supW?.machine || wdCtx.past?.machine || "")
      : (curPaneObj?.machine || "");
    const workerHome = (state.machines || []).find((m) => m.id === workerMach)?.home || "";
    const hasEarlier = earlierCursor(el) > 0;
    if (el.id === "wd-thread") {
      syncWorkerTodoUI(extractWorkerTodos(msgs, el._serverPlan || null));
      const firstUserMsg = msgs.find((x) => x && x.kind === "user" && !isCompactContinuationMsg(x));
      if (firstUserMsg) {
        const fp = parseUserParts(firstUserMsg.text);
        const fEnv = parseWorkerPromptEnvelope(fp.bodyRaw || "", { fullTask });
        const isTrueInitialBrief = !hasEarlier || fEnv.isTaskBrief || (!!fullTask && isSameBriefText(fEnv.body || fp.bodyRaw || "", fullTask));
        el._hasTaskBriefFold = !!(isTrueInitialBrief && (fEnv.body || fp.textHtml));
        el._taskBriefPreview = isTrueInitialBrief
          ? (extractCleanIntent(fEnv.body || fp.bodyRaw || "") || firstCleanThreadLine(fEnv.body || fp.bodyRaw || "") || "")
          : "";
      } else {
        el._hasTaskBriefFold = false;
        el._taskBriefPreview = "";
      }
      if (activeWorkerKey) syncWdSummaryBar();
    }
    const liveCtx = resolveThreadLiveContext(el);
    el._lastLiveWorking = !!liveCtx.isLiveWorking;
    el._lastLiveWaiting = !!liveCtx.isWaiting;
    el._isEnded = !!liveCtx.isEnded;
    const groups = groupThreadMsgs(msgs, { ...liveCtx, hasEarlier, fullTask });
    const hasProgress = hasTurnRealProgress(groups);
    el._hasInitialTaskAtTop = !!(groups[0]?.user?.isFirstUser);
    if (el.id === "wd-thread") el._renderedWorkerKey = activeWorkerKey || "";
    if (hadStartupInitialBrief && !hasProgress && el._hasInitialTaskAtTop) {
      shouldReveal = hadSkel;
    }
    if (hasProgress || hasEarlier) el._hadRealProgress = true;
    const awaitingFirstProgress = !hasEarlier && !hasProgress && !el._hadRealProgress && !!(
      groups[0] && (groups[0].status === "active" || (el.id === "wd-thread" && isBootingAgentWorker(wdCtx)))
    );
    const canAutoExpandBrief = !!(awaitingFirstProgress && shouldAutoExpandStartupBrief(el, wdCtx));
    el._startupBriefAutoExpanded = !!(canAutoExpandBrief && groups[0]?.user?.isFirstUser);
    const tlState = ensureTlState(el);
    const foldEnabled = prefs.fold();
    migrateTlStateOnPrepend(groups, tlState);
    syncTlTurnTransitions(groups, tlState);
    if (!liveCtx.isLiveWorking || liveCtx.isEnded) {
      if (el._streamPacer) {
        cancelThreadStreamPacer(el);
        el._sig = "";
        el._dataSigAll = "";
      }
    } else if (tryFeedThreadStreamPacer(el, groups, msgs, liveCtx, { was, skipSyncScroll, shouldReveal, drawOpts, prevChunkState })) {
      return;
    } else if (el._streamPacer) {
      cancelThreadStreamPacer(el);
      el._sig = "";
      el._dataSigAll = "";
    }
    const lazyRuns = new Map();
    el._lazyRuns = lazyRuns;
    bindLazyToolRuns(el);

    const renderOpts = { fullTask, cwd: workerCwd, home: workerHome, tlState, foldEnabled, liveCtx, isEnded: !!liveCtx.isEnded, awaitingFirstProgress, canAutoExpandBrief, hasRunningStep: false, hasTimedRunningStep: false };
    if (prevChunkState && !el._animateEarlierPrepend && (!rest || rest.atBottom) && typeof document.createElement === "function") {
      const cs = prevChunkState;
      const mountedOldIds = cs.turnIds.slice(cs.curStart);
      const mountedOldSigs = cs.turnDataSigs.slice(cs.curStart);
      const curTurnNodes = getThreadTurnNodes(el);
      const domMatchesTail = !!(
        mountedOldIds.length > 0 &&
        curTurnNodes.length === mountedOldIds.length &&
        curTurnNodes[mountedOldIds.length - 1] === cs.lastNode
      );
      const nextTurnIds = groups.map((g) => g.id);
      const tailAlign = domMatchesTail ? alignForwardTurnOverlap(mountedOldIds, nextTurnIds, true) : null;
      if (tailAlign) {
        const dropHead = tailAlign.dropHead;
        const newCurStart = tailAlign.targetStart;
        const overlap = mountedOldIds.length - dropHead;
        const nextBlocks = new Array(groups.length);
        const nextDataSigs = new Array(groups.length);
        const nextContentKeys = groups.map((g) => tlTurnContentKey(g));
        for (let gi = newCurStart; gi < groups.length; gi++) {
          nextBlocks[gi] = renderTurnBlock(groups[gi], msgs, el, renderOpts);
          nextDataSigs[gi] = tlTurnDataSig(groups[gi]) + (awaitingFirstProgress && groups[gi].isLastTurn ? "|boot" : "");
        }
        for (let d = 0; d < dropHead; d++) curTurnNodes[d].remove?.();
        let didIncrementalAppend = false;
        let hydrateTargets = [];
        let promptsDirty = false;
        const patchDirty = { nodes: hydrateTargets, promptChanged: false };
        for (let k = 0; k < overlap; k++) {
          const oldTailIdx = dropHead + k;
          const newIdx = newCurStart + k;
          const idChanged = mountedOldIds[oldTailIdx] !== nextTurnIds[newIdx];
          if (!idChanged && mountedOldSigs[oldTailIdx] === nextDataSigs[newIdx]) continue;
          const nextNode = parseHtmlNodes(nextBlocks[newIdx])?.[0];
          const curNode = curTurnNodes[oldTailIdx];
          if (nextNode && curNode) {
            if (idChanged && curNode.dataset) curNode.dataset.turnId = nextTurnIds[newIdx] || "";
            const animateTurn = !idChanged || k > 0;
            if (animateTurn) didIncrementalAppend = true;
            if (!patchTurnInPlace(curNode, nextNode, animateTurn, el, patchDirty)) {
              curNode.replaceWith(nextNode);
              for (const a of nextNode.querySelectorAll?.(".msg.assistant") || []) stampAssistantRawBlocks(a);
              hydrateTargets.push(nextNode);
              promptsDirty = true;
            }
          }
        }
        if (patchDirty.promptChanged) promptsDirty = true;
        if (groups.length > newCurStart + overlap) {
          didIncrementalAppend = true;
          if (!appendStreamTurns(el, nextBlocks.slice(newCurStart + overlap), hydrateTargets)) hydrateTargets = null;
          promptsDirty = true;
        }
        cs.curStart = newCurStart;
        cs.groups = groups;
        cs.msgs = msgs;
        cs.blocks = nextBlocks;
        cs.turnIds = nextTurnIds;
        cs.turnDataSigs = nextDataSigs;
        cs.turnContentKeys = nextContentKeys;
        cs.renderOpts = renderOpts;
        cs.lastNode = el.lastElementChild;
        if (drawOpts?.cacheKey) { cs.cacheKey = drawOpts.cacheKey; el._tailCacheKey = drawOpts.cacheKey; }
        if (drawOpts?.rawSig) { cs.rawSig = drawOpts.rawSig; el._tailRawSig = drawOpts.rawSig; }
        el._hasRunningStep = !liveCtx.isEnded && renderOpts.hasRunningStep;
        if (!liveCtx.isEnded && renderOpts.hasTimedRunningStep) syncTlLiveTicker(el);
        else stopTlLiveTicker(el);
        recordThreadStreamMeta(el, groups);
        const didBirthPace = !skipSyncScroll && tryBirthThreadStreamPacer(el, groups, liveCtx, {
          was,
          skipSyncScroll,
          noBirthPace: !!drawOpts?.noBirthPace,
          chunkState: cs,
          hydrateTargets,
        });
        if (!skipSyncScroll) {
          if (promptsDirty) syncExpandedPrompts(el);
          if (hydrateTargets === null) hydrateRichContent(el);
          else if (hydrateTargets.length) hydrateRichNodes(el, hydrateTargets);
          else reconcileThreadScrollPinFor(el);
          if (!el._skipAutoStick && was) stick(el, was, { smooth: didIncrementalAppend && !shouldReveal, streaming: (didIncrementalAppend || didBirthPace) && !!liveCtx.isLiveWorking });
        }
        if (cs.curStart <= 0) {
          clearTimeout(el._chunkTimer);
          el._chunkTimer = 0;
          cs.finishAll();
        } else if (!drawOpts?.deferBackfill && !cs.backfillStarted) {
          el._startBackfill?.();
        }
        return;
      }
    }
    cancelChunking();
    const wantTailGroups = typeof drawOpts?.tailGroups === "number" && drawOpts.tailGroups > 0 ? drawOpts.tailGroups : 0;
    const useTailWindow = !!(wantTailGroups && !wasBackfilling && !el._sig && !el._animateEarlierPrepend && groups.length > wantTailGroups && (!rest || rest.atBottom) && typeof el.insertAdjacentHTML === "function");
    const useProgressive = useTailWindow || !!(drawOpts?.progressive && !wasChunking && !el._animateEarlierPrepend && groups.length > 60 && (!rest || rest.atBottom) && typeof el.insertAdjacentHTML === "function");
    if (useProgressive) {
      el._chunking = true;
      const blocks = new Array(groups.length);
      const turnIds = groups.map((g) => g.id);
      const turnDataSigs = new Array(groups.length);
      const turnContentKeys = groups.map((g) => tlTurnContentKey(g));
      const tailCount = Math.min(groups.length, useTailWindow ? wantTailGroups : 12);
      const tailStart = Math.max(0, groups.length - tailCount);
      for (let gi = tailStart; gi < groups.length; gi++) {
        blocks[gi] = renderTurnBlock(groups[gi], msgs, el, renderOpts);
        turnDataSigs[gi] = tlTurnDataSig(groups[gi]) + (awaitingFirstProgress && groups[gi].isLastTurn ? "|boot" : "");
      }
      el.innerHTML = blocks.slice(tailStart).join("");
      const lastTailTurn = el.lastElementChild;
      if (lastTailTurn?.classList?.contains?.("turn")) {
        for (const a of lastTailTurn.querySelectorAll?.(".msg.assistant") || []) stampAssistantRawBlocks(a);
      }
      el._hasRunningStep = !liveCtx.isEnded && renderOpts.hasRunningStep;
      if (!liveCtx.isEnded && renderOpts.hasTimedRunningStep) syncTlLiveTicker(el);
      else stopTlLiveTicker(el);
      if (drawOpts?.cacheKey) el._tailCacheKey = drawOpts.cacheKey;
      if (drawOpts?.rawSig) el._tailRawSig = drawOpts.rawSig;
      const cs = {
        curStart: tailStart,
        backfillStarted: false,
        groups,
        msgs,
        blocks,
        turnIds,
        turnDataSigs,
        turnContentKeys,
        renderOpts,
        cacheKey: drawOpts?.cacheKey || "",
        rawSig: drawOpts?.rawSig || "",
        lastNode: el.lastElementChild,
        finishAll: null,
      };
      const finishAll = (opts = null) => {
        el._chunking = false;
        el._backfilling = false;
        el._startBackfill = null;
        el._fillViewportTail = null;
        el._chunkState = null;
        const tailStreamDirty = !!el._streamPacer?.active || cs.turnDataSigs[cs.turnDataSigs.length - 1] === "";
        el._sig = tailStreamDirty ? "" : cs.blocks.join("");
        el._dataSigAll = tailStreamDirty ? "" : cs.turnDataSigs.join("\u001f");
        el._blocks = cs.blocks;
        el._turnIds = cs.turnIds;
        el._turnDataSigs = cs.turnDataSigs;
        el._turnContentKeys = cs.turnContentKeys;
        el._last = el.lastElementChild;
        if (!opts?.skipEarlierRowSync) {
          const nextEarlierState = desiredEarlierRowState(el);
          if (nextEarlierState !== "none") {
            syncEarlierRowPreservingScroll(el, nextEarlierState);
          }
        }
        if (cs.cacheKey) el._renderedCacheKey = cs.cacheKey;
        if (cs.rawSig) el._rawMsgsSig = cs.rawSig;
        syncExpandedPrompts(el);
        hydrateRichContent(el);
        scheduleAutoLoadEarlier(el);
      };
      cs.finishAll = finishAll;
      el._chunkState = cs;
      const wdStep = el.id === "wd-thread" ? 2 : 10;
      const fillViewportTail = () => {
        if (cs.curStart <= 0 || !el._chunking || el._chunkState !== cs) return false;
        if (drawOpts?.isAlive && !drawOpts.isAlive()) {
          cancelChunking();
          return false;
        }
        const scEl = scroller(el);
        if (!scEl || scEl.clientHeight <= 0) return false;
        let prepended = false;
        let guard = 0;
        const maxGuard = wdStep < 10 ? 24 : 8;
        while (cs.curStart > 0 && scEl.scrollHeight <= scEl.clientHeight + 24 && guard++ < maxGuard) {
          const nextStart = Math.max(0, cs.curStart - wdStep);
          for (let gi = nextStart; gi < cs.curStart; gi++) {
            cs.blocks[gi] = renderTurnBlock(cs.groups[gi], cs.msgs, el, cs.renderOpts);
            cs.turnDataSigs[gi] = tlTurnDataSig(cs.groups[gi]);
          }
          el.insertAdjacentHTML("afterbegin", cs.blocks.slice(nextStart, cs.curStart).join(""));
          cs.curStart = nextStart;
          prepended = true;
        }
        if (cs.curStart <= 0) {
          finishAll();
          return true;
        }
        return prepended;
      };
      el._fillViewportTail = fillViewportTail;
      if (!skipSyncScroll) {
        syncExpandedPrompts(el);
        hydrateRichContent(el, { skipScrollPin: true });
        const didFill = fillViewportTail();
        if (didFill && el._chunking) {
          syncExpandedPrompts(el);
          hydrateRichContent(el, { skipScrollPin: true });
        }
        stick(el, true);
      }
      if (shouldReveal) triggerWdContentReveal(el, { fromSkel: hadSkel, skelOpacity });
      recordThreadStreamMeta(el, groups);
      if (!el._chunking) return;
      const prependNext = () => {
        el._chunkTimer = 0;
        if (el._chunkState !== cs || (drawOpts?.isAlive && !drawOpts.isAlive())) { cancelChunking(); return; }
        if (el._wdTouchActive) {
          el._chunkTimer = setTimeout(prependNext, 120);
          return;
        }
        el._backfilling = true;
        const nextStart = Math.max(0, cs.curStart - wdStep);
        for (let gi = nextStart; gi < cs.curStart; gi++) {
          cs.blocks[gi] = renderTurnBlock(cs.groups[gi], cs.msgs, el, cs.renderOpts);
          cs.turnDataSigs[gi] = tlTurnDataSig(cs.groups[gi]);
        }
        const chunkHtml = cs.blocks.slice(nextStart, cs.curStart).join("");
        const scEl = scroller(el);
        const distBot = scEl ? (scEl.scrollHeight - scEl.scrollTop - scEl.clientHeight) : 0;
        const atBottom = !scEl || (el._trackedAtBottom !== false && distBot <= 2);
        const prevSH = scEl ? scEl.scrollHeight : 0;
        const prevST = scEl ? scEl.scrollTop : 0;
        const prependAnchors = !atBottom && scEl ? capturePrependAnchors(el, scEl) : null;
        const nearTop = !atBottom && scEl && prevST <= Math.max(160, (scEl.clientHeight || 0) * 0.5);
        const prevOA = scEl?.style ? scEl.style.overflowAnchor : "";
        if (scEl?.style) scEl.style.overflowAnchor = "none";
        let prependedNodes = null;
        if (nearTop) {
          prependedNodes = parseHtmlNodes(chunkHtml);
          if (prependedNodes && typeof el.insertBefore === "function") {
            const firstRow = findEarlierRow(el);
            const ref = firstRow ? firstRow.nextElementSibling : el.firstElementChild;
            for (const n of prependedNodes) el.insertBefore(n, ref || null);
          } else {
            prependedNodes = null;
            el.insertAdjacentHTML("afterbegin", chunkHtml);
          }
        } else {
          el.insertAdjacentHTML("afterbegin", chunkHtml);
        }
        let syncedEarlierAtomically = false;
        if (nextStart <= 0) {
          const nextEarlierState = desiredEarlierRowState(el);
          if (nextEarlierState !== "none") {
            syncEarlierRow(el, nextEarlierState);
            syncedEarlierAtomically = true;
          }
        }
        if (scEl) {
          markProgrammaticScroll(80);
          if (atBottom) {
            scEl.scrollTop = scEl.scrollHeight;
          } else {
            let compensated = false;
            if (prependAnchors && prependAnchors.length) {
              const resolved = resolvePrependAnchor(el, scEl, prependAnchors);
              if (resolved && typeof resolved.node.getBoundingClientRect === "function" && typeof scEl.getBoundingClientRect === "function") {
                const nextRelTop = resolved.node.getBoundingClientRect().top - scEl.getBoundingClientRect().top;
                const delta = nextRelTop - resolved.anchor.relTop;
                if (Math.abs(delta) > 0.5) scEl.scrollTop = Math.max(0, prevST + delta);
                compensated = true;
              }
            }
            if (!compensated) {
              const dh = scEl.scrollHeight - prevSH;
              if (Math.abs(dh) > 0.5) scEl.scrollTop = prevST + dh;
            }
          }
          if (scEl.style) scEl.style.overflowAnchor = prevOA;
        }
        if (prependedNodes) {
          markEarlierNodesEntering(prependedNodes);
        }
        cs.curStart = nextStart;
        if (cs.curStart > 0) {
          el._chunkTimer = setTimeout(prependNext, el.id === "wd-thread" ? 20 : 32);
        } else {
          finishAll({ skipEarlierRowSync: syncedEarlierAtomically });
        }
      };
      const startBackfill = () => {
        if (cs.backfillStarted || !el._chunking || el._chunkState !== cs) return;
        cs.backfillStarted = true;
        if (drawOpts?.isAlive && !drawOpts.isAlive()) { cancelChunking(); return; }
        el._backfilling = true;
        el._chunkTimer = setTimeout(prependNext, 16);
      };
      el._startBackfill = startBackfill;
      if (!drawOpts?.deferBackfill) {
        cs.backfillStarted = true;
        el._backfilling = true;
        el._chunkTimer = setTimeout(prependNext, shouldReveal ? (el._revealBackfillDelay || 280) : 32);
      }
      return;
    }

    const blocks = groups.map((g) => renderTurnBlock(g, msgs, el, renderOpts));
    const turnIds = groups.map((g) => g.id);
    const turnDataSigs = groups.map((g) => tlTurnDataSig(g) + (awaitingFirstProgress && g.isLastTurn ? "|boot" : ""));
    const turnContentKeys = groups.map((g) => tlTurnContentKey(g));
    const sig = blocks.join("");
    const dataSigAll = turnDataSigs.join("\u001f");
    el._hasRunningStep = !liveCtx.isEnded && renderOpts.hasRunningStep;
    if (!liveCtx.isEnded && renderOpts.hasTimedRunningStep) syncTlLiveTicker(el);
    else stopTlLiveTicker(el);
    if ((sig === el._sig || (el._dataSigAll && dataSigAll === el._dataSigAll && el._turnIds?.length === turnIds.length))
        && !el._animateEarlierPrepend) {
      el._sig = sig;
      el._blocks = blocks;
      el._turnContentKeys = turnContentKeys;
      if (!el._deferEarlierRowSync) syncEarlierRowPreservingScroll(el, desiredEarlierRowState(el), { skipSyncScroll });
      return;
    }
    const old = el._blocks;
    const oldIds = el._turnIds;
    const oldDataSigs = el._turnDataSigs;
    const oldKeys = el._turnContentKeys;
    el._sig = sig;
    el._dataSigAll = dataSigAll;
    if (drawOpts?.rawSig) { el._rawMsgsSig = drawOpts.rawSig; el._tailRawSig = drawOpts.rawSig; }
    if (drawOpts?.cacheKey) el._tailCacheKey = drawOpts.cacheKey;
    const turnNodes = getThreadTurnNodes(el);
    const domMatchesOld = !!(
      old && oldIds && oldDataSigs &&
      turnNodes.length === old.length &&
      (old.length === 0 || turnNodes[old.length - 1] === el._last)
    );
    const fwdAlign = (!el._animateEarlierPrepend && domMatchesOld) ? alignForwardTurnOverlap(oldIds, turnIds, false) : null;
    const canPatchInPlace = !!fwdAlign;
    let didIncrementalAppend = false;
    let didPrependPatch = false;
    let hydrateTargets = null; // null => full container hydrateRichContent(el)
    let promptsDirty = true;
    if (canPatchInPlace && typeof document.createElement === "function") {
      const dropHead = fwdAlign.dropHead;
      const overlap = old.length - dropHead;
      if (dropHead > 0 && !was && !el._pendingReconnectAnchor) {
        const s = scroller(el);
        if (s && s.clientHeight > 0) {
          el._pendingReconnectAnchor = { anchors: capturePrependAnchors(el, s), prevST: s.scrollTop, prevSH: s.scrollHeight };
        }
      }
      for (let d = 0; d < dropHead; d++) turnNodes[d].remove?.();
      hydrateTargets = [];
      promptsDirty = false;
      const patchDirty = { nodes: hydrateTargets, promptChanged: false };
      for (let k = 0; k < overlap; k++) {
        const oldIdx = dropHead + k;
        const idChanged = oldIds[oldIdx] !== turnIds[k];
        if (!idChanged && oldDataSigs[oldIdx] === turnDataSigs[k]) continue;
        const nextNodes = parseHtmlNodes(blocks[k]);
        const nextNode = nextNodes?.[0];
        if (nextNode && turnNodes[oldIdx]) {
          if (idChanged && turnNodes[oldIdx].dataset) turnNodes[oldIdx].dataset.turnId = turnIds[k] || "";
          const animateTurn = !idChanged || k > 0;
          if (animateTurn) didIncrementalAppend = true;
          if (!patchTurnInPlace(turnNodes[oldIdx], nextNode, animateTurn, el, patchDirty)) {
            turnNodes[oldIdx].replaceWith(nextNode);
            for (const a of nextNode.querySelectorAll?.(".msg.assistant") || []) stampAssistantRawBlocks(a);
            hydrateTargets.push(nextNode);
            promptsDirty = true;
          }
        }
      }
      if (patchDirty.promptChanged) promptsDirty = true;
      if (blocks.length > overlap) {
        didIncrementalAppend = true;
        if (!appendStreamTurns(el, blocks.slice(overlap), hydrateTargets)) hydrateTargets = null;
        promptsDirty = true;
      }
      if (!el._deferEarlierRowSync) syncEarlierRowPreservingScroll(el, desiredEarlierRowState(el), { skipSyncScroll });
    } else if (domMatchesOld && oldKeys && old.length > 0 && blocks.length >= old.length && typeof el.insertBefore === "function") {
      let suffixMatched = 0;
      let oi = oldKeys.length - 1;
      let ni = turnContentKeys.length - 1;
      while (oi >= 0 && ni >= 0 && oldKeys[oi] === turnContentKeys[ni]) {
        suffixMatched++;
        oi--;
        ni--;
      }
      let tailPatched = false;
      if (suffixMatched === 0 && el._animateEarlierPrepend && oldKeys.length >= 2 && turnContentKeys.length > oldKeys.length) {
        oi = oldKeys.length - 2;
        ni = turnContentKeys.length - 2;
        while (oi >= 0 && ni >= 0 && oldKeys[oi] === turnContentKeys[ni]) {
          suffixMatched++;
          oi--;
          ni--;
        }
        if (suffixMatched > 0) tailPatched = true;
      }
      const oldPrefixLen = oldKeys.length - suffixMatched - (tailPatched ? 1 : 0);
      const newPrefixLen = turnContentKeys.length - suffixMatched - (tailPatched ? 1 : 0);
      if (suffixMatched > 0 && newPrefixLen > oldPrefixLen && oldPrefixLen <= 1) {
        const newPrefixNodes = parseHtmlNodes(blocks.slice(0, newPrefixLen).join(""));
        if (newPrefixNodes && newPrefixNodes.length) {
          didPrependPatch = true;
          const refNode = turnNodes[oldPrefixLen] || null;
          if (oldPrefixLen === 1 && turnNodes[0]) {
            if (el._animateEarlierPrepend) {
              el._mutatedPrependNodes?.add?.(turnNodes[0]);
              if (oldIds?.[0]) el._mutatedPrependTurnIds?.add?.(oldIds[0]);
              if (turnNodes[0].dataset?.turnId) el._mutatedPrependTurnIds?.add?.(turnNodes[0].dataset.turnId);
              const mergedTurnId = turnIds[newPrefixLen - 1];
              if (mergedTurnId) el._mutatedPrependTurnIds?.add?.(mergedTurnId);
            }
            turnNodes[0].remove?.();
          }
          for (const node of newPrefixNodes) {
            el.insertBefore(node, refNode);
          }
          for (let s = 0; s < suffixMatched; s++) {
            const oldIdx = oldPrefixLen + s;
            const newIdx = newPrefixLen + s;
            const curNode = turnNodes[oldIdx];
            if (!curNode || old[oldIdx] === blocks[newIdx]) continue;
            const nextNode = parseHtmlNodes(blocks[newIdx])?.[0];
            if (nextNode) {
              if (curNode.dataset && nextNode.dataset) curNode.dataset.turnId = nextNode.dataset.turnId || "";
              if (!patchTurnInPlace(curNode, nextNode, false, el)) {
                curNode.replaceWith(nextNode);
              }
            }
          }
          if (tailPatched) {
            const lastCur = turnNodes[oldKeys.length - 1];
            const lastNext = parseHtmlNodes(blocks[blocks.length - 1])?.[0];
            if (lastCur && lastNext) {
              if (lastCur.dataset && lastNext.dataset) lastCur.dataset.turnId = lastNext.dataset.turnId || "";
              if (!patchTurnInPlace(lastCur, lastNext, false, el)) lastCur.replaceWith(lastNext);
            }
          }
          if (!el._deferEarlierRowSync) syncEarlierRowPreservingScroll(el, desiredEarlierRowState(el), { skipSyncScroll });
          if (el._animateEarlierPrepend) {
            markEarlierNodesEntering(newPrefixNodes);
          }
        }
      } else if (el._animateEarlierPrepend && oldKeys.length === 1 && turnNodes[0]) {
        const lastNext = parseHtmlNodes(blocks[blocks.length - 1])?.[0];
        const curTurn = turnNodes[0];
        const curKids = curTurn.children ? Array.from(curTurn.children) : [];
        const nextKids = lastNext?.children ? Array.from(lastNext.children) : [];
        let canReuseSingle = !!(lastNext && curKids.length && nextKids.length);
        if (canReuseSingle && blocks.length > 1) {
          const curAnchors = new Set();
          for (const ch of curKids) if (ch.dataset?.anchorKey) curAnchors.add(ch.dataset.anchorKey);
          const hasSharedAnchor = curAnchors.size > 0 && nextKids.some((ch) => ch.dataset?.anchorKey && curAnchors.has(ch.dataset.anchorKey));
          const hasSharedLiveCap = curKids.some((ch) => ch.classList?.contains?.("tl-capsule") && ch.classList.contains("is-live"))
            && nextKids.some((ch) => ch.classList?.contains?.("tl-capsule") && ch.classList.contains("is-live"));
          canReuseSingle = hasSharedAnchor || hasSharedLiveCap;
        }
        if (canReuseSingle) {
          el._mutatedPrependNodes?.add?.(curTurn);
          if (oldIds?.[0]) el._mutatedPrependTurnIds?.add?.(oldIds[0]);
          if (curTurn.dataset?.turnId) el._mutatedPrependTurnIds?.add?.(curTurn.dataset.turnId);
          if (lastNext?.dataset?.turnId) el._mutatedPrependTurnIds?.add?.(lastNext.dataset.turnId);
          const prefixNodes = blocks.length > 1 ? parseHtmlNodes(blocks.slice(0, blocks.length - 1).join("")) : null;
          if (curTurn.dataset && lastNext.dataset) curTurn.dataset.turnId = lastNext.dataset.turnId || "";
          const earlierNodes = [];
          if (patchTurnInPlace(curTurn, lastNext, false, el, { earlierNodes })) {
            didPrependPatch = true;
            if (prefixNodes && prefixNodes.length) {
              for (const node of prefixNodes) {
                el.insertBefore(node, curTurn);
              }
            }
            markEarlierNodesEntering([...(prefixNodes || []), ...earlierNodes]);
            if (!el._deferEarlierRowSync) syncEarlierRowPreservingScroll(el, desiredEarlierRowState(el), { skipSyncScroll });
          }
        }
      }
    }
    if (!canPatchInPlace && !didPrependPatch) {
      if (el._animateEarlierPrepend && oldKeys?.length && turnNodes[0]) {
        const oldFirstIdxInNew = turnContentKeys.length - oldKeys.length;
        if (oldFirstIdxInNew < 0 || oldKeys[0] !== turnContentKeys[oldFirstIdxInNew]) {
          el._mutatedPrependNodes?.add?.(turnNodes[0]);
          if (oldIds?.[0]) el._mutatedPrependTurnIds?.add?.(oldIds[0]);
          if (turnNodes[0].dataset?.turnId) el._mutatedPrependTurnIds?.add?.(turnNodes[0].dataset.turnId);
          if (oldFirstIdxInNew >= 0 && turnIds[oldFirstIdxInNew]) el._mutatedPrependTurnIds?.add?.(turnIds[oldFirstIdxInNew]);
        }
      }
      if (old && turnNodes.length === old.length && (old.length === 0 || turnNodes[old.length - 1] === el._last)) {
        let k = 0;
        while (k < old.length && k < blocks.length && old[k] === blocks[k]) k++;
        for (let i = turnNodes.length - 1; i >= k; i--) turnNodes[i].remove?.();
        el.insertAdjacentHTML("beforeend", blocks.slice(k).join(""));
        if (!el._deferEarlierRowSync) syncEarlierRowPreservingScroll(el, desiredEarlierRowState(el), { skipSyncScroll });
      } else {
        const curRow = findEarlierRow(el);
        const earlierState = el._deferEarlierRowSync
          ? (curRow ? (curRow.classList?.contains?.("is-loading") ? "loading" : curRow.classList?.contains?.("is-leaving") ? "leaving" : "idle") : desiredEarlierRowState(el))
          : desiredEarlierRowState(el);
        const earlierHtml = earlierState !== "none" ? earlierRowHTML(earlierState) : "";
        el.innerHTML = earlierHtml + sig;
      }
      const isEarlyFirstStep = !hasEarlier
        && groups.length === 1
        && !!groups[0]?.user?.isFirstUser
        && groups[0].replies.length === 0
        && groups[0].segments.length === 1
        && groups[0].segments[0].kind === "steps"
        && groups[0].segments[0].steps.length <= 3;
      if (wasStartupBriefOpen && !awaitingFirstProgress && !skipSyncScroll && isEarlyFirstStep && el._taskBriefManualState == null) {
        scheduleStartupBriefAutoCollapse(el);
      }
      const lastTurn = el.lastElementChild;
      if (lastTurn?.classList?.contains?.("turn")) {
        for (const a of lastTurn.querySelectorAll?.(".msg.assistant") || []) stampAssistantRawBlocks(a);
      }
    }
    el._blocks = blocks;
    el._turnIds = turnIds;
    el._turnDataSigs = turnDataSigs;
    el._turnContentKeys = turnContentKeys;
    el._last = el.lastElementChild;
    recordThreadStreamMeta(el, groups);
    const didBirthPace = !skipSyncScroll && !didPrependPatch && !hadSkelEl && !hadColdWait && tryBirthThreadStreamPacer(el, groups, liveCtx, {
      was,
      skipSyncScroll,
      didPrependPatch,
      noBirthPace: !!drawOpts?.noBirthPace,
      hydrateTargets,
    });
    const reconnectAnchor = el._pendingReconnectAnchor;
    el._pendingReconnectAnchor = null;
    if (skipSyncScroll) return;
    if (promptsDirty) syncExpandedPrompts(el);
    if (hydrateTargets === null) {
      hydrateRichContent(el);
    } else if (hydrateTargets.length) {
      hydrateRichNodes(el, hydrateTargets);
    } else {
      reconcileThreadScrollPinFor(el);
    }
    if (!el._skipAutoStick) {
      if (rest && !rest.atBottom) {
        restoreSimpleScroll(scroller(el), rest);
        if (msgs.length && !el.querySelector(".thread-skel")) el._restore = null;
      } else if (was) {
        stick(el, was, { smooth: didIncrementalAppend && !shouldReveal, streaming: (didIncrementalAppend || didBirthPace) && !!liveCtx.isLiveWorking });
      } else if (reconnectAnchor && reconnectAnchor.anchors?.length) {
        const s = scroller(el);
        if (s) {
          const resolved = resolvePrependAnchor(el, s, reconnectAnchor.anchors);
          let compensatedByAnchor = false;
          if (resolved && typeof resolved.node.getBoundingClientRect === "function" && typeof s.getBoundingClientRect === "function") {
            const nextRelTop = resolved.node.getBoundingClientRect().top - s.getBoundingClientRect().top;
            const delta = nextRelTop - resolved.anchor.relTop;
            compensatedByAnchor = true;
            if (Math.abs(delta) > 0.5) {
              const prevOA = s.style ? s.style.overflowAnchor : "";
              if (s.style) s.style.overflowAnchor = "none";
              markProgrammaticScroll(120);
              s.scrollTop = Math.max(0, reconnectAnchor.prevST + delta);
              if (s.style) s.style.overflowAnchor = prevOA;
            }
          }
          armThreadAnchorPin(el, {
            anchors: reconnectAnchor.anchors,
            lastWrittenST: s.scrollTop,
            baseSH: s.scrollHeight,
            baseST: s.scrollTop,
            allowSHFallback: !compensatedByAnchor,
            commitTurnCount: getThreadTurnNodes(el).length,
          });
        }
      } else if (el._scrollPin?.mode === "anchor") {
        reconcileThreadScrollPin(el);
      }
    }
    if (shouldReveal) triggerWdContentReveal(el, { fromSkel: hadSkel, skelOpacity });
    scheduleAutoLoadEarlier(el);
  }

