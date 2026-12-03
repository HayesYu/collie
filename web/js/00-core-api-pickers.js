
  // #t16637: the inline boot watchdog in index.html arms a 3.5s timer that
  // surfaces a reload prompt when /app.js never executes (hub restart / network
  // switch mid-load). The bundle running at all means the white-screen failure
  // mode is over, so disarm it immediately — before any async boot work.
  try { window.__collieBootWatchdog?.cancel?.(); } catch {}

  const $ = (s, el = document) => el.querySelector(s);
  const $$ = (s, el = document) => [...el.querySelectorAll(s)];
  const store = {
    get(k, d) { try { const v = localStorage.getItem("collie." + k); return v == null ? d : JSON.parse(v); } catch { return d; } },
    set(k, v) { try { localStorage.setItem("collie." + k, JSON.stringify(v)); } catch {} },
    del(k) { try { localStorage.removeItem("collie." + k); } catch {} },
  };
  const narrow = () => matchMedia("(max-width: 760px)").matches;
  const AGENT_LABEL = { claude: "Claude Code", codex: "Codex", agy: "Antigravity", doubao: "Doubao", cursor: "Cursor", pi: "Pi", omp: "Oh My Pi" };
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const tilde = (p) => (p || "").replace(/^\/Users\/[^/]+|^\/home\/[^/]+/, "~");
  const interp = (tpl, vars) => (!vars ? String(tpl ?? "") : String(tpl ?? "").replace(/\{([a-zA-Z0-9_]+)\}/g, (m, k) => (vars[k] !== undefined && vars[k] !== null ? String(vars[k]) : m)));
  const tx = (key, zh, vars) => (window.CollieI18n ? window.CollieI18n.t(key, vars, zh) : interp(zh, vars));
  const curLang = () => (window.CollieI18n ? window.CollieI18n.getLang() : "zh");
  const curLocale = () => (window.CollieI18n ? window.CollieI18n.locale() : "zh-CN");
  const locInt = (s) => (window.CollieI18n?.localizeIntegrationField ? window.CollieI18n.localizeIntegrationField(s) : String(s ?? ""));
  const locEv = (s) => (window.CollieI18n?.localizeEventText ? window.CollieI18n.localizeEventText(s) : String(s ?? ""));
  let FMT_HHMM = null, FMT_MD = null, FMT_FULL = null;
  const _hhmmCache = new Map();
  const _fullTimeCache = new Map();
  const _mdCache = new Map();
  function rebuildTimeFormatters() {
    const loc = curLocale();
    FMT_HHMM = typeof Intl !== "undefined" ? new Intl.DateTimeFormat(loc, { hour: "2-digit", minute: "2-digit", hour12: false }) : null;
    FMT_MD = typeof Intl !== "undefined" ? new Intl.DateTimeFormat(loc, { month: "numeric", day: "numeric" }) : null;
    FMT_FULL = typeof Intl !== "undefined" ? new Intl.DateTimeFormat(loc, { year: "numeric", month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false }) : null;
    _hhmmCache.clear();
    _fullTimeCache.clear();
    _mdCache.clear();
  }
  rebuildTimeFormatters();

  // ───────────────────────────── custom assistant identity (#t17083 / #t17085)
  // Restrained nickname + avatar for the local Collie. The server is the
  // security boundary: only data: URLs with png/jpeg/webp MIME, strict
  // base64 and a 64 KiB decoded cap (plus magic-byte sniffing) are accepted.
  // The client pre-crops a center square to 128×128 and compresses to
  // <=48 KiB so the stored payload and every Pals wire copy stay tiny.
  const COLLIE_DEFAULT_ICON_HTML = '<img src="/icon.svg" alt="">';
  const IDENTITY_AVATAR_PX = 128;
  const IDENTITY_AVATAR_MAX_BYTES = 48 * 1024;
  const IDENTITY_AVATAR_DATA_RE = /^data:image\/(?:png|jpeg|webp);base64,[A-Za-z0-9+/]+={0,2}$/;
  // The static GitHub Pages demo ships relative avatar fixtures; the real hub
  // only ever stores canonical data URLs (backend ValidateAssistantAvatar).
  const IDENTITY_DEMO_AVATAR_RE = /^avatars\/[A-Za-z0-9._-]+\.(?:png|jpe?g|webp)$/i;
  const identityProfile = {
    name: "Collie", assistant_name: "", assistant_avatar: "",
    default_name: "Collie", max_name_runes: 32, max_avatar_bytes: 65536,
    loaded: false, rev: 0,
  };
  let identityLoadPromise = null;
  const peerAvatarMap = new Map(); // peer id -> sanitized avatar src ("" = default)
  let peerHubAvatarSrc = "";
  // Compact change fingerprint so render signatures can invalidate when synced
  // peer avatars arrive (full data URLs must never go into sig strings).
  let peerAvatarVersion = 0;
  let peerAvatarFingerprint = "";
  function peerAvatarFingerprintOf() {
    let h = 0x811c9dc5;
    const mix = (s) => {
      for (let i = 0; i < s.length; i++) {
        h ^= s.charCodeAt(i);
        h = Math.imul(h, 0x01000193);
      }
    };
    mix(peerHubAvatarSrc || "");
    const ids = Array.from(peerAvatarMap.keys()).sort();
    for (const id of ids) mix(id + ":" + (peerAvatarMap.get(id) || ""));
    return (h >>> 0).toString(16);
  }

  function isSafeIdentityAvatar(src) {
    const s = String(src || "");
    return IDENTITY_AVATAR_DATA_RE.test(s) || IDENTITY_DEMO_AVATAR_RE.test(s);
  }
  function identityDisplayName() {
    const custom = String(identityProfile.assistant_name || "").trim();
    return custom || identityProfile.default_name || "Collie";
  }
  function collieAvatarSrc() {
    return isSafeIdentityAvatar(identityProfile.assistant_avatar) ? identityProfile.assistant_avatar : "/icon.svg";
  }
  function avatarIsBitmapSrc(src) {
    return /^data:image\/(?:png|jpeg|webp);base64,/i.test(String(src || ""));
  }
  // Raster photo source: canonical data URL in the real hub, or a relative
  // avatar fixture shipped by the static Pages demo. Both must opt out of the
  // legacy monochrome icon invert in dark mode.
  function avatarIsRasterSrc(src) {
    return avatarIsBitmapSrc(src) || IDENTITY_DEMO_AVATAR_RE.test(String(src || ""));
  }
  // Decorative Collie avatar <img> for chat/rail surfaces. The default mark
  // keeps the legacy literal markup (and its dark-mode invert treatment).
  function collieAvatarImgHTML() {
    const src = collieAvatarSrc();
    if (src === "/icon.svg") return COLLIE_DEFAULT_ICON_HTML;
    return `<img src="${esc(src)}" alt=""${avatarIsRasterSrc(src) ? ' class="av-bitmap"' : ""}>`;
  }
  function identityPreviewImgHTML() {
    const src = collieAvatarSrc();
    if (src === "/icon.svg") return COLLIE_DEFAULT_ICON_HTML;
    return `<img src="${esc(src)}" alt="${esc(tx("identity.avatarPreviewAlt", "当前 Collie 头像预览"))}"${avatarIsRasterSrc(src) ? ' class="av-bitmap"' : ""}>`;
  }
  function peerAvatarSrcFor(p) {
    const id = p && typeof p === "object" ? p.id : p;
    const direct = p && typeof p === "object" ? String(p.avatar || "") : "";
    const fromMap = id ? String(peerAvatarMap.get(id) || "") : "";
    const a = direct || fromMap;
    return isSafeIdentityAvatar(a) ? a : "";
  }
  // Peer (pal) avatar <img>; absent/invalid synced avatar falls back to the
  // same default border-collie mark every Collie ships with.
  function peerAvatarImgHTML(p, altName) {
    const a = peerAvatarSrcFor(p);
    if (!a) return COLLIE_DEFAULT_ICON_HTML;
    const alt = altName
      ? ` alt="${esc(tx("peer.rowAvatarAlt", "{name} 的头像", { name: altName }))}"`
      : ' alt=""';
    return `<img src="${esc(a)}"${alt}${avatarIsRasterSrc(a) ? ' class="av-bitmap"' : ""}>`;
  }
  // Wrapped avatar for Pals list rows (stable 30px circle layout).
  function peerAvatarSpanHTML(p) {
    return `<span class="pm-peer-av">${peerAvatarImgHTML(p, p && p.name)}</span>`;
  }
  // Chat-row avatar for a Collie-role entry. Inbound pal letters are stored as
  // peer-note entries with ref "peer:<peerID>:<topic>"; those rows carry the
  // *sender pal's* synced avatar (default mark when absent). Everything else
  // (normal Collie replies, thinking-adjacent rows) uses the local identity.
  function collieRowAvatarHTML(e) {
    const ref = String(e && e.ref || "");
    if (e && e.tone === "peer-note") {
      const m = /^peer:([^:]+):/.exec(ref);
      if (m) return peerAvatarImgHTML({ id: m[1], avatar: peerAvatarMap.get(m[1]) || "" });
    }
    return collieAvatarImgHTML();
  }
  function seedPeerAvatarData(pr) {
    if (!pr || typeof pr !== "object") return false;
    peerHubAvatarSrc = isSafeIdentityAvatar(pr.hub_avatar) ? pr.hub_avatar : "";
    for (const p of Array.isArray(pr.peers) ? pr.peers : []) {
      if (p && p.id) peerAvatarMap.set(p.id, isSafeIdentityAvatar(p.avatar) ? p.avatar : "");
    }
    const fp = peerAvatarFingerprintOf();
    if (fp !== peerAvatarFingerprint) {
      peerAvatarFingerprint = fp;
      peerAvatarVersion++;
      return true;
    }
    return false;
  }
  // Repaint surfaces that embed peer avatars after an async seed lands.
  function repaintPeerAvatarSurfaces() {
    try {
      for (const sel of ["#super-thread", "#td-list"]) {
        const el = $(sel);
        if (el) { el._html = ""; el._sig = ""; }
      }
      try { renderSuper({ force: true }); } catch {}
      try { renderThreadDrawer(); } catch {}
      try {
        if (intModal?.open && intModalKind === "peers") {
          patchPeerCardAvatar();
          patchPeerHeaderAndList();
          if (intModalDraft?.historyPeerId) renderPeerHistory({ scrollMode: "none" });
        }
      } catch {}
    } catch {}
  }
  async function loadPeerAvatarMap() {
    try {
      const pr = await api("/api/super/peers");
      if (seedPeerAvatarData(pr)) repaintPeerAvatarSurfaces();
      return pr;
    } catch { return null; }
  }
  function applyIdentityView(v) {
    if (!v || typeof v !== "object") return;
    identityProfile.default_name = v.default_name || "Collie";
    identityProfile.name = v.name || identityProfile.default_name;
    identityProfile.assistant_name = typeof v.assistant_name === "string" ? v.assistant_name : "";
    identityProfile.assistant_avatar = isSafeIdentityAvatar(v.assistant_avatar) ? v.assistant_avatar : "";
    identityProfile.max_name_runes = Number(v.max_name_runes) > 0 ? Number(v.max_name_runes) : 32;
    identityProfile.max_avatar_bytes = Number(v.max_avatar_bytes) > 0 ? Number(v.max_avatar_bytes) : 65536;
    identityProfile.loaded = true;
    identityProfile.rev++;
  }
  async function loadIdentity(force) {
    if (identityLoadPromise && !force) return identityLoadPromise;
    identityLoadPromise = (async () => {
      try {
        const v = await api("/api/identity");
        applyIdentityView(v);
        applyIdentityToChrome();
      } catch {
        // Old hub / offline / demo mock gap: built-in defaults keep the UI usable.
        identityProfile.loaded = true;
      } finally {
        identityLoadPromise = null;
      }
    })();
    return identityLoadPromise;
  }
  async function saveIdentityPatch(patch) {
    const v = await api("/api/identity", { method: "POST", body: patch });
    applyIdentityView(v);
    applyIdentityToChrome();
    loadPeerAvatarMap().catch(() => {});
    return v;
  }
  function identityErrorText(err) {
    const code = err?.identityKey || err?.message || "";
    if (code === "assistant_name_invalid" || code === "identity.errNameInvalid") {
      return tx("identity.errNameInvalid", "昵称包含不允许的字符");
    }
    if (code === "assistant_avatar_invalid" || code === "identity.errBadImage") {
      return tx("identity.errBadImage", "仅支持 PNG / JPEG / WebP 图片，且文件内容必须与格式一致");
    }
    if (code === "identity.errImageTooBig") {
      return tx("identity.errImageTooBig", "裁剪压缩后仍超过 48KB，请换一张画面更简单的图片");
    }
    if (code === "identity.errProcess") return tx("identity.errProcess", "图片处理失败，请换一张试试");
    if (code === "identity.errNameTooLong") {
      return tx("identity.errNameTooLong", "昵称最多 {max} 个字符", { max: identityProfile.max_name_runes });
    }
    return tx("identity.saveFailed", "保存失败，请稍后重试");
  }
  // Center-square crop → 128×128 → WebP/JPEG compression under 48 KiB.
  // Throws an Error tagged with identityKey (an i18n key) on any failure.
  async function processAvatarFile(file) {
    const fail = (key) => { const e = new Error(key); e.identityKey = key; return e; };
    if (!file || !/^image\//i.test(String(file.type || ""))) throw fail("identity.errBadImage");
    let rawBuf;
    try { rawBuf = await file.arrayBuffer(); } catch { throw fail("identity.errProcess"); }
    if (!rawBuf || rawBuf.byteLength < 8) throw fail("identity.errBadImage");
    const magic = sniffImageMime(rawBuf);
    if (magic !== "image/png" && magic !== "image/jpeg" && magic !== "image/webp") {
      throw fail("identity.errBadImage");
    }
    const sourceBlob = new Blob([rawBuf], { type: magic });
    let source = null;
    let sw = 0, sh = 0;
    try {
      if (typeof createImageBitmap === "function") {
        source = await createImageBitmap(sourceBlob);
        sw = source.width; sh = source.height;
      } else if (typeof URL !== "undefined" && URL.createObjectURL && typeof Image === "function") {
        const url = URL.createObjectURL(sourceBlob);
        try {
          source = await new Promise((resolve, reject) => {
            const im = new Image();
            im.onload = () => resolve(im);
            im.onerror = () => reject(new Error("decode"));
            im.src = url;
          });
          sw = im.naturalWidth || im.width;
          sh = im.naturalHeight || im.height;
        } finally {
          URL.revokeObjectURL(url);
        }
      } else {
        throw new Error("no image decoder");
      }
    } catch {
      throw fail("identity.errProcess");
    }
    if (!sw || !sh) { try { source?.close?.(); } catch {} throw fail("identity.errProcess"); }
    const side = Math.min(sw, sh);
    const sx = (sw - side) / 2;
    const sy = (sh - side) / 2;
    const canvas = document.createElement("canvas");
    canvas.width = IDENTITY_AVATAR_PX;
    canvas.height = IDENTITY_AVATAR_PX;
    const ctx = canvas.getContext("2d");
    if (!ctx) { try { source?.close?.(); } catch {} throw fail("identity.errProcess"); }
    ctx.imageSmoothingEnabled = true;
    try { ctx.imageSmoothingQuality = "high"; } catch {}
    const drawCropped = (c, cctx, matte) => {
      if (matte) {
        cctx.fillStyle = "#ffffff";
        cctx.fillRect(0, 0, IDENTITY_AVATAR_PX, IDENTITY_AVATAR_PX);
      }
      cctx.drawImage(source, sx, sy, side, side, 0, 0, IDENTITY_AVATAR_PX, IDENTITY_AVATAR_PX);
    };
    const toBlob = (c, mime, quality) => new Promise((resolve) => {
      try { c.toBlob((b) => resolve(b), mime, quality); } catch { resolve(null); }
    });
    drawCropped(canvas, ctx, false);
    let outBlob = null;
    let outMime = "";
    for (const q of [0.92, 0.85, 0.78, 0.7, 0.6, 0.5, 0.4]) {
      const b = await toBlob(canvas, "image/webp", q);
      if (b && b.size > 0 && b.size <= IDENTITY_AVATAR_MAX_BYTES) { outBlob = b; outMime = "image/webp"; break; }
    }
    if (!outBlob) {
      // JPEG has no alpha: composite the crop over a white matte first.
      const jc = document.createElement("canvas");
      jc.width = IDENTITY_AVATAR_PX;
      jc.height = IDENTITY_AVATAR_PX;
      const jctx = jc.getContext("2d");
      if (jctx) {
        jctx.imageSmoothingEnabled = true;
        try { jctx.imageSmoothingQuality = "high"; } catch {}
        drawCropped(jc, jctx, true);
        for (const q of [0.92, 0.85, 0.78, 0.7, 0.6, 0.5, 0.4]) {
          const b = await toBlob(jc, "image/jpeg", q);
          if (b && b.size > 0 && b.size <= IDENTITY_AVATAR_MAX_BYTES) { outBlob = b; outMime = "image/jpeg"; break; }
        }
      }
    }
    try { source?.close?.(); } catch {}
    if (!outBlob) throw fail("identity.errImageTooBig");
    const outBuf = await outBlob.arrayBuffer();
    if (sniffImageMime(outBuf) !== outMime) throw fail("identity.errProcess");
    const bytes = new Uint8Array(outBuf);
    let bin = "";
    for (let i = 0; i < bytes.length; i += 0x8000) {
      bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
    }
    return `data:${outMime};base64,${btoa(bin)}`;
  }
  function patchPeerCardAvatar() {
    const box = $("#peer-card-av");
    if (!box) return;
    // The Collie 名片 is this Hub's own card, so its mark is the live local
    // assistant identity: identityProfile is applied synchronously from every
    // identity GET/POST (boot load, save, reset). Do NOT resolve it from the
    // async peers caches (peerHubAvatarSrc / intModalDraft.data.hub_avatar):
    // after a reset those can be cleared while a previously opened modal's
    // draft still carries the old data URL, and the `||` chain would
    // resurrect the stale custom avatar on reopen.
    box.innerHTML = collieAvatarImgHTML();
  }
  // Repaint every surface that shows the Collie name/mark after an identity
  // change. Signature-gated renderers get their caches invalidated first.
  function applyIdentityToChrome() {
    try {
      const title = $(".plan-title");
      if (title) title.textContent = identityDisplayName();
    } catch {}
    try {
      const prev = $("#id-av-preview");
      if (prev) prev.innerHTML = identityPreviewImgHTML();
    } catch {}
    try {
      // The sidebar "和 Collie 对话" entry icon is the assistant's own mark
      // (a chat-entry surface, unlike the excluded top product brand logo),
      // so it follows the custom nickname/avatar like the chat rows do.
      const navIco = $("#nav-collie .nav-ico");
      if (navIco) navIco.innerHTML = collieAvatarImgHTML();
    } catch {}
    for (const sel of ["#super-thread", "#crew", "#td-list"]) {
      const el = $(sel);
      if (el) { el._html = ""; el._sig = ""; }
    }
    try { renderSide(); } catch {}
    try { renderSuper({ force: true }); } catch {}
    try { renderThreadDrawer(); } catch {}
    try { if (typeof view !== "undefined" && view === "prefs") renderPrefs(); } catch {}
    try {
      if (intModal?.open && intModalKind === "peers") {
        patchPeerCardAvatar();
        patchPeerHeaderAndList();
      }
    } catch {}
  }

  let _dayBoundsAt = 0, _todayStart = 0, _yestStart = 0, _tomorrowStart = 0, _dayStamp = "";
  function dayBounds() {
    const now = Date.now();
    if (now >= _tomorrowStart || now - _dayBoundsAt > 30000 || !_todayStart) {
      const d = new Date(now);
      d.setHours(0, 0, 0, 0);
      _todayStart = d.getTime();
      _yestStart = _todayStart - 86400e3;
      _tomorrowStart = _todayStart + 86400e3;
      _dayBoundsAt = now;
      _dayStamp = `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`;
    }
    return _dayStamp;
  }
  const hhmm = (t) => {
    const ms = typeof t === "number" ? t : +new Date(t);
    if (!Number.isFinite(ms)) return "";
    const min = Math.floor(ms / 60000);
    let out = _hhmmCache.get(min);
    if (out === undefined) {
      const d = new Date(ms);
      out = FMT_HHMM ? FMT_HHMM.format(d) : d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
      if (_hhmmCache.size > 4000) _hhmmCache.clear();
      _hhmmCache.set(min, out);
    }
    return out;
  };
  // 21:52 today, 昨天 18:30, 11月18日 18:30 before that.
  const sepTime = (t) => {
    const ms = typeof t === "number" ? t : +new Date(t);
    if (!Number.isFinite(ms)) return "";
    dayBounds();
    const hm = hhmm(ms);
    if (ms >= _todayStart && ms < _tomorrowStart) return hm;
    if (ms >= _yestStart && ms < _todayStart) return tx("common.yesterdayTime", "昨天 {hm}", { hm });
    const d = new Date(ms);
    return tx("common.monthDayTime", "{m}月{d}日 {hm}", { m: d.getMonth() + 1, d: d.getDate(), hm });
  };
  // Local YYYY-MM-DD key & minimal cross-day divider label (今天 / 昨天 / M月D日).
  const localDayKey = (ms) => {
    const d = new Date(ms);
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
  };
  const daySepLabel = (t) => {
    const ms = typeof t === "number" ? t : +new Date(t);
    if (!Number.isFinite(ms)) return "";
    dayBounds();
    if (ms >= _todayStart && ms < _tomorrowStart) return tx("mem.bucketToday", "今天");
    if (ms >= _yestStart && ms < _todayStart) return tx("mem.bucketYesterday", "昨天");
    const d = new Date(ms);
    return tx("collie.daySepMonthDay", "{m}月{d}日", { m: d.getMonth() + 1, d: d.getDate() });
  };
  const fullTime = (t) => {
    const ms = typeof t === "number" ? t : +new Date(t);
    if (!Number.isFinite(ms)) return "";
    const min = Math.floor(ms / 60000);
    let out = _fullTimeCache.get(min);
    if (out === undefined) {
      const d = new Date(ms);
      out = FMT_FULL ? FMT_FULL.format(d) : d.toLocaleString([], { year: "numeric", month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
      if (_fullTimeCache.size > 4000) _fullTimeCache.clear();
      _fullTimeCache.set(min, out);
    }
    return out;
  };
  const when = (t) => {
    const ms = typeof t === "number" ? t : +new Date(t);
    if (!Number.isFinite(ms)) return "";
    dayBounds();
    if (ms >= _todayStart && ms < _tomorrowStart) return hhmm(ms);
    const day = Math.floor(ms / 86400000);
    let mdStr = _mdCache.get(day);
    if (mdStr === undefined) {
      const d = new Date(ms);
      mdStr = FMT_MD ? FMT_MD.format(d) : d.toLocaleDateString([], { month: "numeric", day: "numeric" });
      if (_mdCache.size > 500) _mdCache.clear();
      _mdCache.set(day, mdStr);
    }
    return mdStr + " " + hhmm(ms);
  };
  const setHTML = (el, html) => {
    if (!el) return false;
    if (el._html === html) return false;
    el._html = html;
    el.innerHTML = html;
    return true;
  };
  const setText = (el, txt) => {
    if (!el) return;
    const s = String(txt ?? "");
    if (el._html) {
      el._html = "";
      el.textContent = s;
    } else if (el.textContent !== s) {
      el.textContent = s;
    }
  };

  // ───────────────────────────── icons & labels
  const GLYPHS = {
    claude: '<svg viewBox="0 0 32 32"><path d="M16 5v22M5 16h22M8.2 8.2l15.6 15.6M23.8 8.2L8.2 23.8"/></svg>',
    codex: '<svg viewBox="0 0 32 32"><path d="M16 4l10.4 6v12L16 28 5.6 22V10z"/><path d="M13 13l-3 3 3 3M19 13l3 3-3 3"/></svg>',
    agy: '<svg viewBox="0 0 32 32"><ellipse cx="16" cy="16" rx="11" ry="5" transform="rotate(-30 16 16)"/><path d="M16 21V9M12 13l4-4 4 4"/></svg>',
    doubao: '<svg viewBox="0 0 32 32"><path d="M16 5c5.8 0 10 4.2 10 10.2C26 21.8 21.8 27 16 27S6 21.8 6 15.2C6 9.2 10.2 5 16 5z"/><circle cx="12.5" cy="14.5" r="1.4" fill="currentColor" stroke="none"/><circle cx="19.5" cy="14.5" r="1.4" fill="currentColor" stroke="none"/><path d="M12.5 19.5c1.1 1.1 2.2 1.6 3.5 1.6s2.4-.5 3.5-1.6"/></svg>',
    cursor: '<svg viewBox="0 0 32 32"><path d="M8 5l16 9.5-7.2 2.1L14.5 24 8 5z"/><path d="M17.2 16.8L23 22.6"/></svg>',
    pi: '<svg viewBox="0 0 32 32"><path d="M7 10h18M12 10v13.5c0 1.4-.6 2.5-2 2.5M20 10v12.5c0 2 1 3.5 2.8 3.5.7 0 1.4-.2 2-.6"/></svg>',
    omp: '<svg viewBox="0 0 32 32"><circle cx="16" cy="16" r="11.5"/><path d="M10.5 12.5h11M13.5 12.5v7.5c0 1-.4 1.6-1.2 1.8M18.5 12.5v7c0 1.2.6 2 1.8 2"/></svg>',
    agent: '<svg viewBox="0 0 32 32"><circle cx="16" cy="16" r="10"/><path d="M12 15h.01M20 15h.01M12 20c2.4 1.8 5.6 1.8 8 0"/></svg>',
    plugin: '<svg viewBox="0 0 32 32"><path d="M12 6v6M20 6v6M8 12h16v3a8 8 0 0 1-16 0v-3zM16 23v4"/></svg>',
    code: '<svg viewBox="0 0 32 32"><path d="M11 10l-6 6 6 6M21 10l6 6-6 6M18 7l-4 18"/></svg>',
    spark: '<svg viewBox="0 0 32 32"><path d="M16 4l2.8 8.2L27 15l-8.2 2.8L16 26l-2.8-8.2L5 15l8.2-2.8z"/></svg>',
    shell: '<svg viewBox="0 0 32 32"><rect x="4" y="6" width="24" height="20" rx="3"/><path d="M9 13l4 3-4 3M15 20h7"/></svg>',
    collie: '<img src="/icon.svg" alt="" style="width:20px;height:20px">',
  };
  const KIND_LABEL = { claude: "claude", codex: "codex", agy: "antigravity", antigravity: "antigravity", doubao: "doubao", cursor: "cursor", pi: "pi", omp: "omp", "oh-my-pi": "omp" };
  const pluginCatalogByMachine = new Map();
  const pluginById = new Map();
  const pluginInFlight = new Map();
  function pluginGlyph(p) {
    const ic = String(p?.icon || "").toLowerCase();
    if (ic === "code") return GLYPHS.code;
    if (ic === "terminal" || ic === "shell") return GLYPHS.shell;
    if (ic === "spark") return GLYPHS.spark;
    if (ic === "bot" || ic === "agent") return GLYPHS.agent;
    return GLYPHS.plugin;
  }
  function pluginGlyphKey(p) {
    const ic = String(p?.icon || "").toLowerCase();
    if (ic === "code" || ic === "spark" || ic === "shell") return ic;
    if (ic === "terminal") return "shell";
    if (ic === "bot" || ic === "agent") return "agent";
    return "plugin";
  }
  function standalonePluginsFor(machine = "") {
    const rec = pluginCatalogByMachine.get(machine || "");
    if (!rec || !Array.isArray(rec.plugins)) return [];
    return rec.plugins.filter((p) => p && p.id && !p.builtin_override);
  }
  function builtinFileOverrideFor(canonKind, machine = "") {
    const rec = pluginCatalogByMachine.get(machine || "");
    if (!rec || !Array.isArray(rec.plugins)) return null;
    return rec.plugins.find((p) => p && p.builtin_override && p.id === canonKind) || null;
  }
  function pluginLabelOf(kind) {
    const p = pluginById.get(kind);
    return (p && p.label) || KIND_LABEL[kind] || kind || "";
  }
  async function loadAgentPlugins(machine = "", force = false) {
    const key = machine || "";
    const cached = pluginCatalogByMachine.get(key);
    if (!force && cached && Date.now() - cached.at < 30000) return cached;
    if (!force && pluginInFlight.has(key)) return pluginInFlight.get(key);
    const q = key ? "?" + new URLSearchParams({ machine: key }) : "";
    const req = api("/api/agent-plugins" + q).then((data) => {
      const rec = {
        dir: (data && data.dir) || "~/.collie/agents",
        plugins: Array.isArray(data?.plugins) ? data.plugins : [],
        errors: Array.isArray(data?.errors) ? data.errors : [],
        at: Date.now(),
      };
      pluginCatalogByMachine.set(key, rec);
      for (const p of rec.plugins) {
        if (p && p.id && !p.builtin_override) pluginById.set(p.id, p);
      }
      return rec;
    }).catch(() => cached || { dir: "~/.collie/agents", plugins: [], errors: [], at: 0 })
      .finally(() => { pluginInFlight.delete(key); });
    pluginInFlight.set(key, req);
    return req;
  }
  const STATUS_ZH = {
    idle: "空闲", working: "工作中", waiting: "在等后台任务", blocked: "等你确认", done: "已完成", error: "出错", retrying: "重试中", unknown: "运行中", shell: "终端",
    asleep: "休眠中", starting: "启动中", gone: "已退出", failed: "启动失败",
  };
  const STATUS_LABEL = new Proxy(STATUS_ZH, {
    get(target, prop) {
      if (typeof prop !== "string" || !Object.prototype.hasOwnProperty.call(target, prop)) return target[prop];
      return tx("st." + prop, target[prop]);
    },
  });
  const ROUTER = "collie";
  // Collie is one conversation to the human; the session behind it is an
  // implementation detail. "done" just means a turn ended: it is idle.
  const COLLIE_STATUS_ZH = { asleep: "休眠中", starting: "正在唤醒", working: "在想…", blocked: "等你确认", failed: "出错了", dreaming: "在做梦…" };
  const SOURCE_ZH = { worker: "派出的 agent", chat: "对话", timer: "定时", system: "Collie" };
  const SOURCE_LABEL = new Proxy(SOURCE_ZH, {
    get(target, prop) {
      if (typeof prop !== "string" || !Object.prototype.hasOwnProperty.call(target, prop)) return target[prop];
      return tx("src." + prop, target[prop]);
    },
  });
  const collieStatus = (s) => (Object.prototype.hasOwnProperty.call(COLLIE_STATUS_ZH, s) ? tx("collie.st." + s, COLLIE_STATUS_ZH[s]) : tx("collie.st.idle", "空闲"));
  const collieDot = (s) => (s === "done" || s === "unknown" ? "idle" : s === "dreaming" ? "starting" : s || "asleep");
  // #t17083: the router row in the side list carries the same custom
  // nickname avatar as the chat surfaces (GLYPHS.collie stays the default).
  function collieGlyphHTML() {
    const src = collieAvatarSrc();
    if (src === "/icon.svg") return GLYPHS.collie;
    return `<img src="${esc(src)}" alt="" style="width:20px;height:20px" class="av-bitmap">`;
  }
  // #t17107: unknown agent kinds fall back to a unified local engine plugin glyph.
  const glyph = (v) => v.name === ROUTER ? collieGlyphHTML() : !v.is_agent ? GLYPHS.shell : (GLYPHS[v.kind] || (pluginById.has(v.kind) ? pluginGlyph(pluginById.get(v.kind)) : GLYPHS.agent));

  // ───────────────────────────── api
  // A page left open keeps its old code after the hub is updated: when the
  // hub reports a different web app, offer a reload (once).
  let webBuild = null;
  function noteBuild(v) {
    if (!v) return;
    if (webBuild === null) { webBuild = v; return; }
    if (v === webBuild || updateFlow.phase === "restarting" || document.getElementById("update-bar")) return;
    const bar = document.createElement("button");
    bar.id = "update-bar"; bar.type = "button";
    bar.textContent = tx("common.updateReload", "Collie 有新版本，点这里刷新");
    bar.onclick = () => location.reload();
    document.body.append(bar);
  }
  // ───────────────────────────── other hubs
  // Hubs on networks that can't reach each other (a devbox, a cloud
  // computer, a Mac mini at home) can all be reached from this browser.
  // Their sessions join this sidebar with every id tagged "!<key>"; any
  // request that names a tagged id goes straight to that hub, with its token.
  let hubs = [];              // [{ key, name, url, token }], kept on this hub
  const remote = new Map();   // key -> { state, ext, hist, online, es }
  const tagged = (v, k) => (v || "") + "!" + k;
  const hubMarks = (h) => ["!" + h.key, "%21" + h.key];
  const hubOf = (text) => hubs.find((h) => hubMarks(h).some((m) => text.includes(m))) || null;
  const untag = (text, h) => hubMarks(h).reduce((t, m) => t.split(m).join(""), text);
  const hubName = (k) => hubs.find((h) => h.key === k)?.name || "";
  function routeReq(path, body, hub) {
    const b = body === undefined ? undefined : JSON.stringify(body);
    const h = hub || hubOf(path + (b || ""));
    if (!h) return { url: path, body: b, hub: null };
    return { url: h.url + untag(path, h), body: b && untag(b, h), hub: h };
  }
  // Ids in a remote hub's answers get its tag, so follow-up requests route back.
  function tagIds(v, k, depth = 0) {
    if (depth > 3 || !v || typeof v !== "object") return v;
    if (Array.isArray(v)) return v.map((x) => tagIds(x, k, depth + 1));
    const out = { ...v };
    for (const f of ["pane_id", "workspace_id"]) if (typeof out[f] === "string" && out[f]) out[f] = tagged(out[f], k);
    if (typeof out.machine === "string") out.machine = tagged(out.machine, k);
    for (const [f, x] of Object.entries(out)) if (x && typeof x === "object") out[f] = tagIds(x, k, depth + 1);
    return out;
  }
  function timeoutSignal(ms) {
    if (!(ms > 0)) return { signal: undefined, clear() {} };
    if (typeof AbortSignal !== "undefined" && typeof AbortSignal.timeout === "function") {
      return { signal: AbortSignal.timeout(ms), clear() {} };
    }
    const ctrl = new AbortController();
    const id = setTimeout(() => ctrl.abort(new DOMException("Timed out", "TimeoutError")), ms);
    return { signal: ctrl.signal, clear: () => clearTimeout(id) };
  }
  const AUTH_TOKEN_KEY = "collie.authToken";
  const authBackup = {
    get() { try { return (localStorage.getItem(AUTH_TOKEN_KEY) || "").trim(); } catch { return ""; } },
    set(tok) {
      const v = String(tok || "").trim();
      try { if (v) localStorage.setItem(AUTH_TOKEN_KEY, v); else localStorage.removeItem(AUTH_TOKEN_KEY); } catch {}
    },
    clear() { try { localStorage.removeItem(AUTH_TOKEN_KEY); } catch {} },
  };
  // Local instant-paint snapshot cache state (bridged with web/cache.js).
  let hydratedFromCache = false;
  let cachePreAuth = false;
  let liveSuperSynced = false;
  let liveSuperGen = 0;
  let loginSeq = 0;
  let userScrolledSinceCacheHydrate = false;
  let collieUserGestureSinceHydrate = false;
  let cachedUnreadFirstId = "";
  let offlineBootPending = false;
  let lastHiddenAt = 0;
  let lastResumeRevalidateAt = 0;
  let resumeRevalidateInFlight = null;
  const RESUME_REVALIDATE_MS = 1500;
  const RESUME_SSE_RECYCLE_MS = 5000;
  function snapCacheOpts() {
    return { origin: location.origin, token: authBackup.get() };
  }
  function readSnapCache() {
    try { return window.__collieCache?.read?.(snapCacheOpts()) || null; } catch { return null; }
  }
  function scheduleSnapCacheWrite() {
    if (!liveSuperSynced || window.__collieDemo) return;
    try { window.__collieCache?.scheduleWrite?.(() => ({ sup, state: localState }), snapCacheOpts()); } catch {}
  }
  function flushSnapCacheWrite() {
    if (!liveSuperSynced || window.__collieDemo) return;
    try { window.__collieCache?.flush?.(); } catch {}
  }
  function clearSnapCache() {
    try { window.__collieCache?.clear?.(snapCacheOpts()); } catch {}
  }
  function resetCachedHydration() {
    if (!hydratedFromCache && !cachePreAuth) return;
    hydratedFromCache = false;
    cachePreAuth = false;
    userScrolledSinceCacheHydrate = false;
    collieUserGestureSinceHydrate = false;
    cachedUnreadFirstId = "";
    sup = { router: { status: "asleep" }, entries: [], workers: [], pending: [], pinned: [], queued: 0 };
    localState = { ok: false, agents: [], shells: [] };
    state = localState;
    older = [];
    olderMore = null;
    _lastRenderedSuperEntries = null;
    superBodyKey = "";
    superSig = "";
    const box = $("#super-thread");
    if (box) {
      box._collieNodes = null;
      while (box.firstChild) box.removeChild(box.firstChild);
    }
    try { renderPendingBar({ skipJump: true }); } catch {}
  }
  let restoreInFlight = null;
  const isPageLoopback = () => ["127.0.0.1", "localhost", "::1", "[::1]"].includes(String(location.hostname || "").toLowerCase());
  function isLocalAuth401(res, data) {
    if (!res || res.status !== 401) return false;
    const hdr = res.headers?.get?.("X-Collie-Auth");
    if (hdr) return hdr === "required";
    // Back-compat with older hubs or unit-test mocks without X-Collie-Auth header.
    const errStr = typeof data?.error === "string" ? data.error.trim().toLowerCase() : "";
    return !errStr || errStr === "unauthorized";
  }
  async function restoreSessionState() {
    if (window.__collieDemo) return "revoked";
    const tok = authBackup.get();
    if (!tok && !isPageLoopback()) return "revoked";
    if (restoreInFlight) return restoreInFlight;
    const p = (async () => {
      const t = timeoutSignal(tok ? 10000 : 8000);
      try {
        const res = tok
          ? await fetch("/api/login", {
              method: "POST",
              headers: { "Content-Type": "application/json" },
              credentials: "same-origin",
              body: JSON.stringify({ token: tok }),
              signal: t.signal,
            })
          : await fetch("/api/local-ui/restore", {
              method: "POST",
              credentials: "same-origin",
              signal: t.signal,
            });
        if (res.ok) return "ok";
        if (tok) {
          if (res.status === 401) {
            if (authBackup.get() === tok) authBackup.clear();
            return "revoked";
          }
          // 502/503/504/500/429 etc.: transient outage — preserve authBackup.
          return "transient";
        }
        if (res.status === 401 || res.status === 403 || res.status === 404 || res.status === 405) {
          return "revoked";
        }
        return "transient";
      } catch {
        // Network error / timeout / hub restart — preserve authBackup.
        return "transient";
      } finally {
        t.clear();
        if (restoreInFlight === p) restoreInFlight = null;
      }
    })();
    restoreInFlight = p;
    return p;
  }
  async function restoreSession() {
    return (await restoreSessionState()) === "ok";
  }
  async function authFetch(url, init, isRemoteHub = false) {
    let res = await fetch(url, init);
    if (!isRemoteHub && res.status === 401) {
      const st = await restoreSessionState();
      if (st === "ok") {
        res = await fetch(url, init);
      } else if (st === "transient") {
        setConnDotState(false);
        scheduleSessionAutoRecover();
        const err = new Error(tx("common.networkLost", "网络连接中断，请检查服务是否在线后重试"));
        err.transient = true;
        err.status = 503;
        throw err;
      }
    }
    if (!isRemoteHub && (res.status === 401 || res.status === 403)) {
      clearSnapCache();
    }
    return res;
  }
  const apiEtags = new Map();
  const API_NOT_MODIFIED = Object.freeze({ _notModified: true });
  async function api(path, opts = {}) {
    const r = routeReq(path, opts.body, opts.hub);
    const method = (opts.method || (opts.body ? "POST" : "GET")).toUpperCase();
    const headers = opts.body ? { "Content-Type": "application/json" } : {};
    if (r.hub) headers.Authorization = "Bearer " + r.hub.token;
    const etagKey = !r.hub && method === "GET" && opts.etagKey ? String(opts.etagKey) : "";
    if (etagKey && apiEtags.has(etagKey)) {
      headers["If-None-Match"] = apiEtags.get(etagKey);
    }
    const t = timeoutSignal(opts.timeout);
    let signal = t.signal;
    let combinedAbort = null;
    if (opts.signal) {
      if (opts.signal.aborted) {
        t.clear();
        const abErr = new Error("aborted");
        abErr.name = "AbortError";
        abErr.aborted = true;
        throw abErr;
      }
      if (typeof AbortController !== "undefined") {
        const ac = new AbortController();
        const onExt = () => ac.abort(opts.signal.reason);
        const onTmo = () => ac.abort(t.signal?.reason);
        opts.signal.addEventListener("abort", onExt, { once: true });
        if (t.signal) t.signal.addEventListener("abort", onTmo, { once: true });
        signal = ac.signal;
        combinedAbort = () => {
          opts.signal.removeEventListener("abort", onExt);
          if (t.signal) t.signal.removeEventListener("abort", onTmo);
        };
      } else {
        signal = opts.signal;
      }
    }
    let res;
    try {
      res = await fetch(r.url, {
        method,
        headers, body: r.body,
        credentials: r.hub ? "omit" : "same-origin",
        ...(opts.keepalive ? { keepalive: true } : {}),
        signal,
      });
    } catch (err) {
      if (opts.signal?.aborted) {
        const abErr = new Error("aborted", { cause: err });
        abErr.name = "AbortError";
        abErr.aborted = true;
        throw abErr;
      }
      if (err?.name === "TimeoutError" || err?.name === "AbortError") {
        throw new Error(opts.timeoutMessage || tx("common.networkTimeout", "请求超时，请检查网络后重试"), { cause: err });
      }
      throw new Error(opts.networkMessage || tx("common.networkLost", "网络连接中断，请检查服务是否在线后重试"), { cause: err });
    } finally {
      if (combinedAbort) combinedAbort();
      t.clear();
    }
    if (!r.hub) noteBuild(res.headers?.get?.("X-Collie-Web"));
    if (res.status === 304 && etagKey) {
      return API_NOT_MODIFIED;
    }
    let raw = "", data = {};
    if (typeof res.text === "function") {
      raw = await res.text();
      if (raw) { try { data = JSON.parse(raw); } catch {} }
    } else if (typeof res.json === "function") {
      try { data = await res.json(); } catch {}
    }
    if (res.status === 401) {
      if (r.hub) throw new Error(tx("common.remoteHubUnauth", "{name} 不认这个浏览器了，在「设备」里重新添加它", { name: r.hub.name }));
      if (isLocalAuth401(res, data)) {
        if (!opts._retried) {
          const st = await restoreSessionState();
          if (st === "ok") {
            return api(path, { ...opts, _retried: true });
          }
          if (st === "transient") {
            setConnDotState(false);
            scheduleSessionAutoRecover();
            const err = new Error(tx("common.networkLost", "网络连接中断，请检查服务是否在线后重试"));
            err.transient = true;
            err.status = 503;
            throw err;
          }
        }
        clearSnapCache();
        showLogin();
        const err = new Error("unauthorized");
        err.status = 401;
        err.authRevoked = true;
        throw err;
      }
    }
    if (res.status === 403 && !r.hub) {
      clearSnapCache();
      if (cachePreAuth || path === "/api/session" || (hydratedFromCache && !liveSuperSynced && (path === "/api/super" || path === "/api/state"))) {
        showLogin();
        throw new Error("forbidden");
      }
    }
    if (!res.ok) {
      const fallback = raw && !/^\s*</.test(raw) ? raw.trim().slice(0, 240) : "";
      const err = new Error(data.error || fallback || res.statusText || `HTTP ${res.status}`);
      err.status = res.status;
      if (data && typeof data.code === "string") err.code = data.code;
      throw err;
    }
    if (etagKey) {
      const et = res.headers?.get?.("ETag");
      if (et) apiEtags.set(etagKey, et);
    }
    if (!r.hub && method !== "GET" && (String(path).startsWith("/api/super/") || String(path).startsWith("/api/memory/"))) {
      apiEtags.clear();
    }
    return r.hub ? tagIds(data, r.hub.key) : data;
  }
  // EventSource can't set headers: a remote hub takes its token in the URL.
  function openES(path, hub) {
    const r = routeReq(path, undefined, hub);
    if (!r.hub) return new EventSource(path);
    return new EventSource(r.url + (r.url.includes("?") ? "&" : "?") + "access_token=" + encodeURIComponent(r.hub.token));
  }
  const paneURL = (id, rest) => `/api/panes/${encodeURIComponent(id)}/${rest}`;
  // ───────────────────────────── pickers
  // Every <select> keeps its value (forms read it as before) but shows a quiet
  // button and a menu that matches the app; on a phone the menu is a sheet.
  // Options may carry data-glyph (agent icon), data-dot (status) and data-sub.
  const hasNativePopover = typeof HTMLElement !== "undefined" && Object.hasOwn(HTMLElement.prototype, "popover");
  function initManualPopover(el) {
    if (hasNativePopover && el && typeof el.setAttribute === "function") {
      el.setAttribute("popover", "manual");
    }
  }
  function isPopoverShown(el) {
    if (!el) return false;
    try { return !!el.matches?.(":popover-open"); } catch { return false; }
  }
  function showManualPopover(el) {
    if (!el) return;
    el.hidden = false;
    if (hasNativePopover && typeof el.showPopover === "function") {
      try {
        if (!isPopoverShown(el)) el.showPopover();
      } catch {}
    }
  }
  function hideManualPopover(el) {
    if (!el) return;
    if (hasNativePopover && typeof el.hidePopover === "function") {
      try {
        if (isPopoverShown(el)) el.hidePopover();
      } catch {}
    }
    el.hidden = true;
  }
  // Mount overlays inside any open modal <dialog> (so they stay non-inert) while
  // promoting them into the browser Top Layer via popover="manual" so ancestor
  // transforms, containment, or overflow:hidden never offset or clip them.
  function syncOverlayLayer(pop, back, { showPop, showBack, host }) {
    const targetHost = host || document.body;
    if (showPop) {
      if (pop.parentNode !== targetHost) {
        hideManualPopover(pop);
        hideManualPopover(back);
        targetHost.append(back, pop);
      }
      if (showBack) {
        if (hasNativePopover && isPopoverShown(pop) && !isPopoverShown(back)) {
          hideManualPopover(pop);
        }
        showManualPopover(back);
      } else {
        hideManualPopover(back);
      }
      showManualPopover(pop);
    } else {
      hideManualPopover(pop);
      hideManualPopover(back);
      if (document.body && pop.parentNode && pop.parentNode !== document.body) {
        try { document.body.append(back, pop); } catch {}
      }
    }
  }
  let overlayAnimRAF = 0;
  function cancelOverlayAnimTrack() {
    if (overlayAnimRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(overlayAnimRAF);
    }
    overlayAnimRAF = 0;
  }
  function trackOverlayDuringDialogAnim(dialog, repositionFn) {
    cancelOverlayAnimTrack();
    if (!dialog || typeof requestAnimationFrame !== "function") return;
    const isAnimating = () => {
      try {
        if (typeof dialog.getAnimations === "function" && dialog.getAnimations().some((a) => a.playState === "running")) {
          return true;
        }
        const tf = typeof getComputedStyle === "function" ? getComputedStyle(dialog).transform : "none";
        return !!tf && tf !== "none";
      } catch {
        return false;
      }
    };
    if (!isAnimating()) return;
    const deadline = (typeof performance !== "undefined" ? performance.now() : Date.now()) + 400;
    const tick = () => {
      overlayAnimRAF = 0;
      repositionFn();
      const now = typeof performance !== "undefined" ? performance.now() : Date.now();
      if (now < deadline && isAnimating()) {
        overlayAnimRAF = requestAnimationFrame(tick);
      } else {
        overlayAnimRAF = requestAnimationFrame(() => {
          overlayAnimRAF = 0;
          repositionFn();
        });
      }
    };
    overlayAnimRAF = requestAnimationFrame(tick);
  }
  function anchorVisibleInViewport(el, rect) {
    if (!rect || !rect.width || !rect.height) return false;
    const vv = window.visualViewport;
    const vh = vv ? vv.height : innerHeight;
    const vtop = vv ? vv.offsetTop : 0;
    if (rect.bottom <= vtop + 2 || rect.top >= vtop + vh - 2) return false;
    const scroller = el?.closest?.(".sheet-body, .tm-sheet-body, .int-sheet-body, .mem-io-body");
    if (scroller) {
      const sr = scroller.getBoundingClientRect();
      if (sr.height > 0 && (rect.bottom <= sr.top + 2 || rect.top >= sr.bottom - 2)) return false;
    }
    return true;
  }

  const pickPop = document.createElement("div");
  pickPop.className = "pick-pop"; pickPop.hidden = true; pickPop.setAttribute("role", "listbox");
  initManualPopover(pickPop);
  const pickBack = document.createElement("div");
  pickBack.className = "pick-back"; pickBack.hidden = true;
  initManualPopover(pickBack);
  document.body.append(pickBack, pickPop);
  let pickOpen = null;
  const optIcon = (o) => o.dataset.glyph ? `<span class="pi">${GLYPHS[o.dataset.glyph] || ""}</span>`
    : o.dataset.dot ? `<span class="pi"><span class="dot ${esc(o.dataset.dot)}"></span></span>` : "";
  function pickShouldUseSeg(sel) {
    const maxSeg = Number(sel?.dataset?.segMax) || 0;
    if (maxSeg < 2 || sel?.dataset?.loading === "1") return false;
    const opts = Array.from(sel.options || []);
    if (opts.length < 2 || opts.length > maxSeg) return false;
    if (opts.some((o) => o.value === "__custom")) return false;
    return true;
  }
  function ensureAutoSeg(sel, b) {
    if (sel._seg) return sel._seg;
    const seg = document.createElement("div");
    seg.className = "auto-seg";
    seg.setAttribute("role", "radiogroup");
    const lbl = sel.dataset?.title || sel.title || sel.getAttribute?.("aria-label") || "";
    if (lbl) seg.setAttribute("aria-label", lbl);
    seg.addEventListener("click", (e) => {
      const btn = e.target?.closest?.(".auto-seg-btn");
      if (!btn || btn.disabled || sel.disabled) return;
      const v = btn.dataset.v ?? "";
      if (sel.value === v) return;
      sel.value = v;
      syncPick(sel);
      sel.dispatchEvent(new Event("input", { bubbles: true }));
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    seg.addEventListener("keydown", (e) => {
      const btns = [...(seg.querySelectorAll?.(".auto-seg-btn:not([disabled])") || [])];
      if (!btns.length) return;
      const cur = btns.indexOf(document.activeElement);
      let next = -1;
      if (e.key === "ArrowRight" || e.key === "ArrowDown") next = (cur + 1 + btns.length) % btns.length;
      else if (e.key === "ArrowLeft" || e.key === "ArrowUp") next = (cur - 1 + btns.length) % btns.length;
      else if (e.key === "Home") next = 0;
      else if (e.key === "End") next = btns.length - 1;
      if (next < 0) return;
      e.preventDefault();
      const target = btns[next];
      target.focus?.({ preventScroll: true });
      const v = target.dataset.v ?? "";
      if (sel.value !== v) {
        sel.value = v;
        syncPick(sel);
        sel.dispatchEvent(new Event("input", { bubbles: true }));
        sel.dispatchEvent(new Event("change", { bubbles: true }));
      }
    });
    sel._seg = seg;
    if (typeof b.after === "function") b.after(seg);
    return seg;
  }
  function syncPick(sel) {
    const b = sel._pick;
    if (!b) return;
    const o = sel.selectedOptions?.[0];
    b.querySelector(".pv").innerHTML = o ? optIcon(o) + `<span class="pt">${esc(o.dataset?.short || o.textContent)}</span>` : "";
    b.disabled = sel.disabled;
    const useSeg = pickShouldUseSeg(sel);
    if (useSeg) {
      if (pickOpen === sel) closePick();
      b.hidden = true;
      const seg = ensureAutoSeg(sel, b);
      seg.hidden = !!sel.hidden;
      const opts = Array.from(sel.options || []);
      const curVal = sel.value;
      const optSig = opts.map((opt) => `${opt.value}\x1f${opt.dataset?.short || opt.textContent}\x1f${opt.disabled ? 1 : 0}`).join("\x1e");
      if (seg._optSig !== optSig) {
        seg._optSig = optSig;
        const hasMatch = opts.some((opt) => opt.value === curVal);
        seg.innerHTML = opts.map((opt, idx) => {
          const on = opt.value === curVal;
          const dis = !!(sel.disabled || opt.disabled);
          const text = opt.dataset?.short || opt.textContent;
          return `<button type="button" class="auto-seg-btn${on ? " is-on" : ""}" role="radio" data-v="${esc(opt.value)}" aria-checked="${on ? "true" : "false"}" tabindex="${on || (!hasMatch && idx === 0) ? "0" : "-1"}"${dis ? " disabled" : ""}>${esc(text)}</button>`;
        }).join("");
      } else {
        let anyChecked = false;
        const btns = [...(seg.querySelectorAll?.(".auto-seg-btn") || [])];
        for (let i = 0; i < btns.length; i++) {
          const btn = btns[i];
          const opt = opts[i];
          const on = (btn.dataset.v ?? "") === curVal;
          if (on) anyChecked = true;
          btn.classList.toggle("is-on", on);
          btn.setAttribute("aria-checked", on ? "true" : "false");
          btn.tabIndex = on ? 0 : -1;
          btn.disabled = !!(sel.disabled || opt?.disabled);
        }
        if (!anyChecked && btns[0]) btns[0].tabIndex = 0;
      }
      return;
    }
    if (sel._seg) sel._seg.hidden = true;
    b.hidden = sel.hidden;
  }
  function enhance(sel) {
    if (sel._pick || "native" in sel.dataset) return;
    const b = document.createElement("button");
    b.type = "button";
    b.className = "pick" + (sel.dataset.pick ? " " + sel.dataset.pick : "");
    if (sel.title) b.title = sel.title;
    b.setAttribute("aria-haspopup", "listbox");
    b.setAttribute("aria-expanded", "false");
    b.innerHTML = sel.dataset.pick === "chip"
      ? `<span class="pv"></span><svg class="pc" viewBox="0 0 16 16" aria-hidden="true"><path d="M4.25 6.25L8 10l3.75-3.75"/></svg>`
      : `<span class="pv"></span><svg class="pc pc-ud" viewBox="0 0 16 16" aria-hidden="true"><path d="M5.25 6.25L8 3.5l2.75 2.75M5.25 9.75L8 12.5l2.75-2.75"/></svg>`;
    sel._pick = b;
    sel.classList.add("picked");
    sel.tabIndex = -1;
    sel.setAttribute("aria-hidden", "true");
    sel.after(b);
    sel.addEventListener("focus", () => {
      if (sel._seg && !sel._seg.hidden) {
        (sel._seg.querySelector?.('.auto-seg-btn[aria-checked="true"]') || sel._seg.querySelector?.(".auto-seg-btn"))?.focus?.({ preventScroll: true });
      } else {
        b.focus({ preventScroll: true });
      }
    });
    b.addEventListener("click", (e) => { e.preventDefault(); e.stopPropagation(); pickOpen === sel ? closePick() : openPick(sel); });
    b.addEventListener("keydown", (e) => {
      if ((e.key === "ArrowDown" || e.key === "ArrowUp") && pickOpen !== sel) { e.preventDefault(); openPick(sel); }
    });
    syncPick(sel);
  }
  function clearPickDesktopStyles() {
    pickPop.style.left = "";
    pickPop.style.right = "";
    pickPop.style.top = "";
    pickPop.style.bottom = "";
    pickPop.style.minWidth = "";
    pickPop.style.maxWidth = "";
    pickPop.style.maxHeight = "";
  }
  function positionPick() {
    if (!pickOpen || pickPop.hidden) return;
    const sel = pickOpen;
    const sheetMode = narrow();
    pickPop.classList.toggle("sheet", sheetMode);
    const host = sel.closest("dialog[open]") || document.body;
    syncOverlayLayer(pickPop, pickBack, { showPop: true, showBack: sheetMode, host });
    if (sheetMode) {
      clearPickDesktopStyles();
      return;
    }
    const r = sel._pick.getBoundingClientRect();
    if (!anchorVisibleInViewport(sel._pick, r)) {
      closePick(false);
      return;
    }
    const vv = window.visualViewport;
    const vw = document.documentElement?.clientWidth || innerWidth;
    const vh = vv ? vv.height : innerHeight;
    const vtop = vv ? vv.offsetTop : 0;
    const rich = [...sel.options].some((o) => o.dataset.sub);
    const maxW = Math.min(360, vw - 16);
    pickPop.style.minWidth = Math.min(Math.max(Math.round(r.width), rich ? 200 : 124), maxW) + "px";
    pickPop.style.maxWidth = maxW + "px";
    pickPop.style.right = "auto";
    pickPop.style.bottom = "auto";
    const below = Math.max(0, vh - (r.bottom - vtop) - 10);
    const above = Math.max(0, (r.top - vtop) - 10);
    const rawH = Math.min(pickPop.scrollHeight + 10, 380);
    const openBelow = below >= Math.min(rawH, 220) + 6 || below >= above;
    const avail = Math.min(380, Math.max(96, (openBelow ? below : above) - 6));
    pickPop.style.maxHeight = Math.round(avail) + "px";
    const w = pickPop.offsetWidth, h = Math.min(pickPop.offsetHeight, avail);
    const left = Math.min(Math.max(8, r.left), vw - w - 8);
    pickPop.style.left = Math.round(left) + "px";
    if (openBelow) {
      pickPop.style.top = Math.round(r.bottom + 6) + "px";
      pickPop.style.bottom = "auto";
    } else {
      pickPop.style.top = Math.max(8, Math.round(r.top - h - 6)) + "px";
      pickPop.style.bottom = "auto";
    }
  }
  function openPick(sel) {
    closePick();
    closeDirPick(false);
    pickOpen = sel;
    const host = sel.closest("dialog[open]") || document.body;
    const row = (o) => `<button type="button" class="po${o.selected ? " on" : ""}" role="option" aria-selected="${o.selected}" data-v="${esc(o.value)}" ${o.disabled ? "disabled" : ""}>
      ${optIcon(o)}<span class="pl"><span>${esc(o.textContent)}</span>${o.dataset.sub ? `<small>${esc(o.dataset.sub)}</small>` : ""}</span>
      <svg class="ck" viewBox="0 0 24 24"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg></button>`;
    let html = sel.dataset.title ? `<div class="ph">${esc(sel.dataset.title)}</div>` : "";
    for (const c of sel.children) {
      html += c.tagName === "OPTGROUP" ? `<div class="ph">${esc(c.label)}</div>` + [...c.children].map(row).join("") : row(c);
    }
    pickPop.innerHTML = html;
    clearPickDesktopStyles();
    pickPop.hidden = false;
    sel._pick.setAttribute("aria-expanded", "true");
    positionPick();
    if (host.tagName === "DIALOG") trackOverlayDuringDialogAnim(host, positionPick);
    const selected = $(".po.on", pickPop);
    (selected || $(".po", pickPop))?.focus({ preventScroll: true });
    // Reveal the selected row without scrolling (and dismissing) the dialog.
    pickPop.scrollTop = selected ? Math.max(0, selected.offsetTop + selected.offsetHeight - pickPop.clientHeight) : 0;
  }
  function closePick(refocus) {
    if (!pickOpen) return;
    pickPop._cancelSheetDrag?.();
    cancelOverlayAnimTrack();
    const sel = pickOpen;
    pickOpen = null;
    syncOverlayLayer(pickPop, pickBack, { showPop: false, showBack: false });
    sel._pick.setAttribute("aria-expanded", "false");
    if (refocus) sel._pick.focus({ preventScroll: true });
  }
  pickPop.addEventListener("click", (e) => {
    const o = e.target.closest(".po");
    if (!o || !pickOpen) return;
    const sel = pickOpen;
    closePick(true);
    if (sel.value === o.dataset.v) return;
    sel.value = o.dataset.v;
    syncPick(sel);
    sel.dispatchEvent(new Event("input", { bubbles: true }));
    sel.dispatchEvent(new Event("change", { bubbles: true }));
  });
  pickPop.addEventListener("keydown", (e) => {
    const items = $$(".po:not([disabled])", pickPop);
    if (!items.length) {
      if (e.key === "Escape" || e.key === "Tab") { e.preventDefault(); e.stopPropagation(); closePick(true); }
      return;
    }
    const i = items.indexOf(document.activeElement);
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      items[(i + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]?.focus();
    } else if (e.key === "Home") {
      e.preventDefault();
      items[0]?.focus();
    } else if (e.key === "End") {
      e.preventDefault();
      items[items.length - 1]?.focus();
    } else if (e.key === "Escape" || e.key === "Tab") { e.preventDefault(); e.stopPropagation(); closePick(true); }
  });
  pickBack.addEventListener("click", (e) => { e.stopPropagation(); closePick(); });
  bindDrawerSheetDrag(
    pickPop,
    pickBack,
    [],
    () => !!pickOpen && !pickPop.hidden,
    () => closePick(false),
    {
      scrollAreas: [pickPop],
      isSheetMode: () => pickPop.classList.contains("sheet"),
      handleClickCloses: false,
      slideOutOnDismiss: true,
      fadeRatio: 0.7,
      fadeMin: 180,
      thresholdRatio: 0.22,
      thresholdMin: 68,
      thresholdMax: 92,
    },
  );
  document.addEventListener("mousedown", (e) => {
    if (pickOpen && !pickPop.contains(e.target) && !pickOpen._pick.contains(e.target)) closePick();
  });
  addEventListener("resize", () => positionPick());
  window.visualViewport?.addEventListener("resize", () => positionPick());
  window.visualViewport?.addEventListener("scroll", () => positionPick());
  document.addEventListener("scroll", (e) => {
    if (!pickOpen || pickPop.hidden || pickPop.classList.contains("sheet")) return;
    if (pickPop.contains(e.target)) return;
    positionPick();
  }, { capture: true, passive: true });
  document.addEventListener("change", (e) => { if (e.target.tagName === "SELECT") syncPick(e.target); });
  const NO_SELECT_IDS = new Set(["super-thread", "td-list", "live-list", "recent-list", "attention", "shells", "crew", "rail-live", "collie-threads-list", "np-tasks-list", "np-files-list", "np-timers-list", "np-plans-list", "np-plans-groups", "screen", "log"]);
  let _screenSkipHost = null;
  const isScreenDomTarget = (t) => {
    if (!t) return false;
    if (t.id === "screen" || t.id === "log") return true;
    const host = _screenSkipHost || (_screenSkipHost = $("#screen"));
    return !!(host && typeof host.contains === "function" && host.contains(t));
  };
  new MutationObserver((ms) => {
    for (const m of ms) {
      const t = m.target;
      if (NO_SELECT_IDS.has(t?.id) || isScreenDomTarget(t)) continue;
      for (const n of m.addedNodes) {
        if (n.nodeType !== 1) continue;
        if (n.tagName === "SELECT") enhance(n);
        else if (n.childElementCount > 0) n.querySelectorAll?.("select").forEach(enhance);
      }
      const s = t.tagName === "SELECT" ? t : t.closest?.("select");
      if (s) syncPick(s);
    }
  }).observe(document.body, { childList: true, subtree: true });
  $$("select").forEach(enhance);

  // ───────────────────────────── directory picker (unified pick + free typing)
  const DIR_FOLDER_SVG = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3.5 6.5a2 2 0 0 1 2-2h4.2l2 2h6.8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z"/></svg>';
  const DIR_CHEV_SVG = '<svg class="dp-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M9.5 6.5L15 12l-5.5 5.5"/></svg>';
  const dirBack = document.createElement("div");
  dirBack.className = "dir-back"; dirBack.hidden = true;
  initManualPopover(dirBack);
  const dirPop = document.createElement("div");
  dirPop.className = "dir-pop"; dirPop.id = "dir-pop"; dirPop.hidden = true;
  initManualPopover(dirPop);
  dirPop.setAttribute("role", "dialog");
  dirPop.setAttribute("aria-label", tx("dir.title", "选择目录"));
  dirPop.innerHTML = `
    <header class="dp-head">
      <span class="dp-title" data-i18n="dir.title">${esc(tx("dir.title", "选择目录"))}</span>
      <span class="dp-mach" id="dp-mach"></span>
      <span class="spacer"></span>
      <button type="button" class="dp-close" id="dp-close" data-i18n-aria="dir.closeAria" data-i18n-title="common.closeEsc" aria-label="${esc(tx("dir.closeAria", "关闭目录选择器"))}" title="${esc(tx("common.closeEsc", "关闭 (Esc)"))}">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg>
      </button>
    </header>
    <div class="dp-sheet-input">
      <input type="text" id="dp-sheet-input" class="mono" data-i18n-placeholder="set.cwdPh" placeholder="${esc(tx("set.cwdPh", "~ 或输入任意目录路径"))}" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false">
        </div>
        <div class="dp-sec" id="dp-recent-sec" hidden>
          <div class="dp-sec-h" data-i18n="dir.recent">${esc(tx("dir.recent", "常用 / 最近"))}</div>
      <div class="dp-recent" id="dp-recent"></div>
    </div>
    <div class="dp-nav">
      <button type="button" class="dp-nav-btn" id="dp-up" data-i18n-title="dir.up" data-i18n-aria="dir.up" title="${esc(tx("dir.up", "上一级"))}" aria-label="${esc(tx("dir.up", "上一级"))}">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 18V6M7 11l5-5 5 5"/></svg>
      </button>
      <div class="dp-crumbs" id="dp-crumbs" data-i18n-aria="dir.crumbsAria" aria-label="${esc(tx("dir.crumbsAria", "当前路径"))}"></div>
      <button type="button" class="dp-nav-btn" id="dp-hidden-btn" data-i18n-title="dir.hiddenTitle" title="${esc(tx("dir.hiddenTitle", "显示以 . 开头的隐藏目录"))}" aria-pressed="false">.*</button>
    </div>
    <div class="dp-body" id="dp-body"></div>
    <div class="dp-note" id="dp-note" hidden></div>
    <footer class="dp-foot">
      <span class="dp-cur" id="dp-cur">~</span>
      <button type="button" class="btn primary small dp-use" id="dp-use" data-i18n="dir.useCur">${esc(tx("dir.useCur", "选定当前目录"))}</button>
    </footer>`;
  document.body.append(dirBack, dirPop);

  const dirRecentKey = (machine) => "recentDirs" + (machine ? ":" + machine : "");
  function recordRecentDir(machine, dir) {
    const v = String(dir || "").trim();
    if (!v) return;
    const key = dirRecentKey(machine);
    store.set(key, [v, ...store.get(key, []).filter((d) => d !== v)].slice(0, 10));
  }
  function tildeForMachine(p, machine, homeHint) {
    const s = String(p || "").trim();
    if (!s) return "~";
    const h = homeHint || (state.machines || []).find((m) => m.id === (machine || ""))?.home || "";
    if (h) {
      const ch = h.replace(/\/+$/, "");
      if (s === ch) return "~";
      if (s.startsWith(ch + "/")) return "~" + s.slice(ch.length);
    }
    return tilde(s);
  }
  function joinDirPath(base, name) {
    const b = String(base || "").trim();
    if (!b || b === "/") return "/" + name;
    return b.replace(/\/+$/, "") + "/" + name;
  }
  function buildDirBreadcrumbs(displayPath, fullPath, home) {
    const disp = String(displayPath || fullPath || "~").trim() || "~";
    const out = [];
    if (disp === "~" || disp.startsWith("~/")) {
      out.push({ label: "~", path: "~" });
      const rest = disp === "~" ? [] : disp.slice(2).split("/").filter(Boolean);
      let acc = "~";
      for (const seg of rest) {
        acc += "/" + seg;
        out.push({ label: seg, path: acc });
      }
      return out;
    }
    if (disp.startsWith("/")) {
      out.push({ label: "/", path: "/" });
      const parts = disp.slice(1).split("/").filter(Boolean);
      let acc = "";
      for (const seg of parts) {
        acc += "/" + seg;
        out.push({ label: seg, path: acc });
      }
      return out;
    }
    out.push({ label: disp, path: disp });
    return out;
  }

  let dirCtx = null; // { input, btn, wrap, opts, machine, showHidden, reqSeq, data, hiIndex, debounce, loadTimer }
  const dpSheetInput = $("#dp-sheet-input", dirPop);

  function clearDirDesktopStyles() {
    dirPop.style.width = "";
    dirPop.style.left = "";
    dirPop.style.right = "";
    dirPop.style.top = "";
    dirPop.style.bottom = "";
    dirPop.style.maxHeight = "";
  }

  function positionDirPop() {
    if (!dirCtx || dirPop.hidden) return;
    const sheetMode = narrow();
    dirPop.classList.toggle("sheet", sheetMode);
    const host = dirCtx.input.closest("dialog[open]") || document.body;
    syncOverlayLayer(dirPop, dirBack, { showPop: true, showBack: sheetMode, host });
    if (sheetMode) {
      clearDirDesktopStyles();
      return;
    }
    const anchor = dirCtx.wrap.getBoundingClientRect();
    if (!anchorVisibleInViewport(dirCtx.wrap, anchor)) {
      closeDirPick(false);
      return;
    }
    const vv = window.visualViewport;
    const vw = document.documentElement?.clientWidth || innerWidth;
    const vh = vv ? vv.height : innerHeight;
    const vtop = vv ? vv.offsetTop : 0;
    const layoutH = document.documentElement?.clientHeight || innerHeight;
    const margin = 10;
    const w = Math.min(Math.max(Math.round(anchor.width), 360), Math.min(480, vw - 16));
    const left = Math.min(Math.max(8, anchor.left), vw - w - 8);
    const below = Math.max(0, vh - (anchor.bottom - vtop) - margin);
    const above = Math.max(0, (anchor.top - vtop) - margin);
    const openBelow = below >= 260 || below >= above;
    const avail = Math.min(440, Math.max(120, (openBelow ? below : above) - 6));
    dirPop.style.width = w + "px";
    dirPop.style.left = Math.round(left) + "px";
    dirPop.style.right = "auto";
    dirPop.style.maxHeight = Math.round(avail) + "px";
    if (openBelow) {
      dirPop.style.top = Math.round(anchor.bottom + 6) + "px";
      dirPop.style.bottom = "auto";
    } else {
      dirPop.style.top = "auto";
      dirPop.style.bottom = Math.round(layoutH - anchor.top + 6) + "px";
    }
  }

  function mergeDirShortcuts(machine, data) {
    const out = [];
    const seen = new Set();
    const home = data?.home || (state.machines || []).find((m) => m.id === (machine || ""))?.home || "";
    const push = (rawPath, display, label) => {
      const d = (display || tildeForMachine(rawPath, machine, home)).replace(/\/+$/, "") || "/";
      if (!d || seen.has(d)) return;
      seen.add(d);
      out.push({ display: d, path: rawPath || d, label: label || "" });
    };
    for (const sc of data?.recent || []) push(sc.path, sc.display, sc.label);
    // Merge live agents/shells cwds on the same machine so active project dirs appear right away.
    for (const a of [...(state.agents || []), ...(state.shells || [])]) {
      if ((a.machine || "") === (machine || "") && a.cwd) push(a.cwd, tildeForMachine(a.cwd, machine, home), "");
    }
    for (const d of store.get(dirRecentKey(machine), [])) push(d, tildeForMachine(d, machine, home), "");
    if (!out.length) push("~", "~", tx("dir.home", "主目录"));
    return out.slice(0, 10);
  }

  function renderDirPop() {
    if (!dirCtx) return;
    const machine = dirCtx.machine || "";
    const mInfo = (state.machines || []).find((m) => m.id === machine);
    const mOnline = dirCtx.data ? !dirCtx.data.offline : (mInfo ? (mInfo.local ? state.ok !== false : !!mInfo.online) : true);
    const mLabel = mInfo ? (mInfo.local ? mInfo.name + tx("common.hubSuffix", "（hub）") : mInfo.name) : (machine || tx("common.localMachine", "本机"));
    $("#dp-mach", dirPop).innerHTML = `<span class="dot ${mOnline ? "online" : "offline"}"></span><span>${esc(mLabel)}</span>`;

    const data = dirCtx.data;
    const shortcuts = mergeDirShortcuts(machine, data);
    const curVal = dirCtx.input.value.trim();
    const curDisp = tildeForMachine(curVal || "~", machine, data?.home);
    const recSec = $("#dp-recent-sec", dirPop);
    recSec.hidden = !shortcuts.length;
    $("#dp-recent", dirPop).innerHTML = shortcuts.map((sc) =>
      `<button type="button" class="dp-chip${sc.display === curDisp ? " on" : ""}" data-dp-pick="${esc(sc.display)}" title="${esc(sc.display)}"><span class="dp-chip-t">${esc(sc.display)}</span>${sc.label ? `<span class="dp-chip-tag">${esc(sc.label)}</span>` : ""}</button>`
    ).join("");

    const browseDisp = data?.browse_display || data?.display || curDisp || "~";
    const crumbs = buildDirBreadcrumbs(browseDisp, data?.browse_path || data?.path || "", data?.home || "");
    const crumbsEl = $("#dp-crumbs", dirPop);
    crumbsEl.innerHTML = crumbs.map((c, i) =>
      `${i > 0 ? '<span class="dp-sep" aria-hidden="true">/</span>' : ""}<button type="button" class="dp-crumb${i === crumbs.length - 1 ? " cur" : ""}" data-dp-go="${esc(c.path)}">${esc(c.label)}</button>`
    ).join("");
    crumbsEl.scrollLeft = crumbsEl.scrollWidth;

    const upBtn = $("#dp-up", dirPop);
    const upTarget = data?.parent_display || data?.parent || "";
    upBtn.disabled = !upTarget || !!data?.offline;
    upBtn.dataset.dpGo = upTarget;

    const hidBtn = $("#dp-hidden-btn", dirPop);
    const effHidden = !!(dirCtx.showHidden || data?.hidden);
    hidBtn.classList.toggle("on", effHidden);
    hidBtn.setAttribute("aria-pressed", String(effHidden));

    const body = $("#dp-body", dirPop);
    if (dirCtx.loading && !data) {
      body.innerHTML = `<div class="dp-empty">${esc(tx("dir.reading", "正在读取目录…"))}</div>`;
    } else if (data?.offline) {
      body.innerHTML = `<div class="dp-empty">${esc(tx("dir.offline", "这台电脑当前离线，可点上方常用目录或直接手动输入路径"))}</div>`;
    } else if (data && data.dirs.length) {
      const hi = dirCtx.hiIndex;
      body.innerHTML = `<ul class="dp-list" role="listbox" aria-label="${esc(tx("dir.subdirsAria", "子目录"))}">${data.dirs.map((d, i) =>
        `<li><button type="button" class="dp-item${i === hi ? " hi" : ""}" role="option" aria-selected="${i === hi}" data-dp-enter="${esc(d)}"><span class="dp-ico">${DIR_FOLDER_SVG}</span><span class="dp-name">${esc(d)}</span>${DIR_CHEV_SVG}</button></li>`
      ).join("")}</ul>`;
    } else if (data) {
      body.innerHTML = `<div class="dp-empty">${data.prefix ? esc(tx("dir.noMatch", "「{prefix}」下没有匹配的子目录，可直接手输使用", { prefix: data.prefix })) : esc(tx("dir.noSubdirs", "当前目录下没有子目录"))}</div>`;
    } else {
      body.innerHTML = `<div class="dp-empty">${esc(tx("dir.typeAny", "可直接输入任意目录路径"))}</div>`;
    }

    const noteEl = $("#dp-note", dirPop);
    const noteText = data?.note || "";
    noteEl.hidden = !noteText;
    noteEl.className = "dp-note" + (data?.offline ? " warn" : "");
    noteEl.textContent = noteText;

    // Footer: pick the browsed directory, or the user's custom typed path if non-existent.
    const commitPath = data && !data.exists && curVal ? curVal : (data?.browse_display || curVal || "~");
    const useBtn = $("#dp-use", dirPop);
    $("#dp-cur", dirPop).textContent = commitPath;
    $("#dp-cur", dirPop).title = commitPath;
    useBtn.dataset.dpCommit = commitPath;
    useBtn.textContent = data && !data.exists && curVal ? tx("dir.usePath", "使用此路径") : tx("dir.useCur", "选定当前目录");
    positionDirPop();
  }

  async function loadDirPop(targetPath, opts = {}) {
    if (!dirCtx) return;
    const ctx = dirCtx;
    const seq = ++ctx.reqSeq;
    const p = targetPath !== undefined ? targetPath : ctx.input.value;
    ctx.hiIndex = -1;
    clearTimeout(ctx.loadTimer);
    ctx.loadTimer = setTimeout(() => {
      if (dirCtx === ctx && ctx.reqSeq === seq && !ctx.data) {
        ctx.loading = true;
        renderDirPop();
      }
    }, 120);
    const q = new URLSearchParams();
    q.set("path", p || "~");
    if (ctx.machine) q.set("machine", ctx.machine);
    if (ctx.showHidden) q.set("hidden", "1");
    try {
      const r = await api("/api/dirs?" + q.toString());
      if (dirCtx !== ctx || ctx.reqSeq !== seq) return;
      clearTimeout(ctx.loadTimer);
      ctx.loading = false;
      ctx.data = {
        ...r,
        dirs: Array.isArray(r.dirs) ? r.dirs : [],
        recent: Array.isArray(r.recent) ? r.recent : [],
      };
      if (opts.syncInput && ctx.data.browse_display) {
        ctx.input.value = ctx.data.browse_display;
        if (!dirPop.hidden && dirPop.classList.contains("sheet")) dpSheetInput.value = ctx.data.browse_display;
      }
      renderDirPop();
    } catch {
      if (dirCtx !== ctx || ctx.reqSeq !== seq) return;
      clearTimeout(ctx.loadTimer);
      ctx.loading = false;
      ctx.data = {
        path: p || "~", display: p || "~", browse_path: p || "~", browse_display: p || "~",
        exists: false, offline: true, dirs: [], recent: [],
        note: tx("dir.cantList", "无法读取目录列表，仍可直接手动输入路径"),
      };
      renderDirPop();
    }
  }

  function commitDirChoice(pathVal) {
    if (!dirCtx) return;
    const ctx = dirCtx;
    const v = String(pathVal || "").trim() || "~";
    ctx.input.value = v;
    recordRecentDir(ctx.machine, v);
    closeDirPick(false);
    ctx.input.dispatchEvent(new Event("input", { bubbles: true }));
    ctx.input.dispatchEvent(new Event("change", { bubbles: true }));
    ctx.opts.onPick?.(v);
  }

  function openDirPick(input, { focusSheet = false } = {}) {
    const ctrl = input?._dir;
    if (!ctrl) return;
    closePick();
    if (dirCtx && dirCtx.input !== input) closeDirPick(false);
    const host = input.closest("dialog[open]") || document.body;
    const machine = ctrl.opts.getMachine?.() || "";
    const changedMachine = !dirCtx || dirCtx.machine !== machine;
    if (!dirCtx) {
      dirCtx = {
        input, btn: ctrl.btn, wrap: ctrl.wrap, opts: ctrl.opts,
        machine, showHidden: false, reqSeq: 0, data: null, loading: false, hiIndex: -1, debounce: null, loadTimer: null,
      };
    } else {
      dirCtx.machine = machine;
      if (changedMachine) { dirCtx.data = null; dirCtx.showHidden = false; }
    }
    dirPop.hidden = false;
    ctrl.btn.setAttribute("aria-expanded", "true");
    dpSheetInput.value = input.value;
    renderDirPop();
    if (host.tagName === "DIALOG") trackOverlayDuringDialogAnim(host, positionDirPop);
    loadDirPop(input.value);
    if (narrow()) {
      if (focusSheet) setTimeout(() => { dpSheetInput.focus({ preventScroll: true }); dpSheetInput.setSelectionRange?.(dpSheetInput.value.length, dpSheetInput.value.length); }, 20);
      else input.blur?.();
    }
  }

  function closeDirPick(refocus = false) {
    if (!dirCtx) return;
    dirPop._cancelSheetDrag?.();
    cancelOverlayAnimTrack();
    const ctx = dirCtx;
    const focusTarget = document.activeElement === ctx.btn ? ctx.btn : ctx.input;
    clearTimeout(ctx.debounce);
    clearTimeout(ctx.loadTimer);
    ctx.btn.setAttribute("aria-expanded", "false");
    dirCtx = null;
    syncOverlayLayer(dirPop, dirBack, { showPop: false, showBack: false });
    if (refocus) focusTarget.focus({ preventScroll: true });
  }

  dirPop.addEventListener("mousedown", (e) => {
    // Keep desktop input focus stable while clicking navigation buttons inside the dropdown.
    if (!dirPop.classList.contains("sheet") && !e.target.closest("input")) e.preventDefault();
  });
  dirPop.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !e.isComposing && e.keyCode !== 229) {
      e.preventDefault();
      e.stopPropagation();
      closeDirPick(!narrow());
    }
  });
  dirPop.addEventListener("click", (e) => {
    if (!dirCtx) return;
    if (e.target.closest("#dp-close")) { closeDirPick(!narrow()); return; }
    const pick = e.target.closest("[data-dp-pick]");
    if (pick) { commitDirChoice(pick.dataset.dpPick); return; }
    const use = e.target.closest("#dp-use");
    if (use) { commitDirChoice(use.dataset.dpCommit); return; }
    if (e.target.closest("#dp-hidden-btn")) {
      dirCtx.showHidden = !dirCtx.showHidden;
      const cur = dirCtx.data?.browse_display || dirCtx.input.value || "~";
      loadDirPop(cur);
      return;
    }
    const go = e.target.closest("[data-dp-go]");
    if (go && !go.disabled && go.dataset.dpGo) {
      loadDirPop(go.dataset.dpGo, { syncInput: true });
      return;
    }
    const enter = e.target.closest("[data-dp-enter]");
    if (enter) {
      const base = dirCtx.data?.browse_display || dirCtx.input.value || "~";
      const next = joinDirPath(base, enter.dataset.dpEnter);
      loadDirPop(next, { syncInput: true });
    }
  });
  dirBack.addEventListener("click", (e) => { e.stopPropagation(); closeDirPick(false); });
  bindDrawerSheetDrag(
    dirPop,
    dirBack,
    [dirPop.querySelector(".dp-head")],
    () => !!dirCtx && !dirPop.hidden,
    () => closeDirPick(false),
    {
      scrollAreas: [$("#dp-body", dirPop)],
      isSheetMode: () => dirPop.classList.contains("sheet"),
      handleClickCloses: false,
      slideOutOnDismiss: true,
      fadeRatio: 0.7,
      fadeMin: 180,
      thresholdRatio: 0.2,
      thresholdMin: 72,
      thresholdMax: 94,
    },
  );
  dpSheetInput.addEventListener("input", () => {
    if (!dirCtx) return;
    dirCtx.input.value = dpSheetInput.value;
    dirCtx.input.dispatchEvent(new Event("input", { bubbles: true }));
    clearTimeout(dirCtx.debounce);
    dirCtx.debounce = setTimeout(() => loadDirPop(dpSheetInput.value), 180);
  });
  dpSheetInput.addEventListener("keydown", (e) => {
    if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closeDirPick(false); return; }
    if (e.key === "Enter") {
      e.preventDefault();
      if (e.isComposing || e.keyCode === 229) return;
      commitDirChoice(dpSheetInput.value);
    }
  });
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || e.isComposing || e.keyCode === 229) return;
    if (dirCtx) {
      e.preventDefault();
      e.stopPropagation();
      closeDirPick(!narrow());
      return;
    }
    if (pickOpen) {
      e.preventDefault();
      e.stopPropagation();
      closePick(true);
    }
  }, true);
  document.addEventListener("mousedown", (e) => {
    if (dirCtx && !dirPop.contains(e.target) && !dirCtx.wrap.contains(e.target)) closeDirPick(false);
  });
  addEventListener("resize", () => positionDirPop());
  window.visualViewport?.addEventListener("resize", () => positionDirPop());
  window.visualViewport?.addEventListener("scroll", () => positionDirPop());
  document.addEventListener("scroll", (e) => {
    if (!dirCtx || dirPop.hidden || dirPop.classList.contains("sheet")) return;
    if (dirPop.contains(e.target)) return;
    positionDirPop();
  }, { capture: true, passive: true });

  function enhanceDirInput(input, opts = {}) {
    if (!input || !input.parentNode) return null;
    if (input._dir) { input._dir.opts = opts; return input._dir; }
    const wrap = document.createElement("span");
    wrap.className = "dir-field";
    input.parentNode.insertBefore(wrap, input);
    wrap.append(input);
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "dir-field-btn";
    btn.title = tx("dir.browseTitle", "浏览并选择目录");
      btn.setAttribute("aria-label", tx("dir.browseTitle", "浏览并选择目录"));
    btn.setAttribute("aria-expanded", "false");
    btn.innerHTML = DIR_FOLDER_SVG;
    wrap.append(btn);

    const ctrl = {
      input, btn, wrap, opts,
      open: (focusSheet = false) => openDirPick(input, { focusSheet }),
      close: () => { if (dirCtx?.input === input) closeDirPick(false); },
      refresh: () => {
        if (dirCtx?.input !== input) return;
        const m = ctrl.opts.getMachine?.() || "";
        if (dirCtx.machine !== m) {
          dirCtx.machine = m;
          dirCtx.data = null;
          dirCtx.showHidden = false;
        }
        dpSheetInput.value = input.value;
        loadDirPop(input.value);
      },
    };
    input._dir = ctrl;

    btn.addEventListener("click", (e) => {
      e.preventDefault();
      e.stopPropagation();
      if (dirCtx?.input === input) closeDirPick(!narrow());
      else openDirPick(input, { focusSheet: false });
    });
    btn.addEventListener("keydown", (e) => {
      if ((e.key === "ArrowDown" || e.key === "ArrowUp") && dirCtx?.input !== input) {
        e.preventDefault();
        openDirPick(input, { focusSheet: false });
      }
    });
    input.addEventListener("focus", () => {
      if (!narrow()) openDirPick(input, { focusSheet: false });
    });
    input.addEventListener("click", () => {
      if (narrow()) openDirPick(input, { focusSheet: true });
      else if (dirCtx?.input !== input) openDirPick(input, { focusSheet: false });
    });
    input.addEventListener("input", () => {
      if (dirCtx?.input !== input) return;
      if (dirPop.classList.contains("sheet")) dpSheetInput.value = input.value;
      clearTimeout(dirCtx.debounce);
      dirCtx.debounce = setTimeout(() => loadDirPop(input.value), 180);
    });
    input.addEventListener("keydown", (e) => {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        if (dirCtx?.input !== input) { openDirPick(input, { focusSheet: false }); return; }
        const n = dirCtx.data?.dirs?.length || 0;
        if (!n) return;
        dirCtx.hiIndex = (dirCtx.hiIndex + (e.key === "ArrowDown" ? 1 : -1) + n) % n;
        renderDirPop();
        $(".dp-item.hi", dirPop)?.scrollIntoView({ block: "nearest" });
        return;
      }
      if (e.key === "Escape" && dirCtx?.input === input) {
        e.preventDefault();
        e.stopPropagation();
        closeDirPick(true);
        return;
      }
      if (e.key === "Enter" && dirCtx?.input === input) {
        if (e.isComposing || e.keyCode === 229) return;
        if (dirCtx.hiIndex >= 0 && dirCtx.data?.dirs?.[dirCtx.hiIndex]) {
          e.preventDefault();
          const base = dirCtx.data.browse_display || input.value || "~";
          loadDirPop(joinDirPath(base, dirCtx.data.dirs[dirCtx.hiIndex]), { syncInput: true });
          return;
        }
        closeDirPick(false);
      }
    });
    return ctrl;
  }


  let toastPriorFocus = null;
  let _toastTopOffsetDeferred = false;
  let _isGlideActive = () => false;
  const toastHost = $("#toasts");
  const TOAST_BANNER_GAP = 12;
  function syncToastTopOffset(host = toastHost || $("#toasts")) {
    if (!host || !host.style || typeof host.style.setProperty !== "function") return 0;
    const appEl = $("#app");
    if (_isGlideActive() || appEl?.classList?.contains?.("is-drawer-opening") || appEl?.classList?.contains?.("is-drawer-narrowing")) {
      _toastTopOffsetDeferred = true;
      return 0;
    }
    _toastTopOffsetDeferred = false;
    const openDlg = document.querySelector?.("dialog[open]");
    if (openDlg && openDlg.open === true) {
      host.style.removeProperty?.("--toast-top");
      return 0;
    }
    const base = 72;
    let clearBottom = 0;
    const trackRect = (el) => {
      if (!el || el.hidden || typeof el.getBoundingClientRect !== "function") return;
      const rc = el.getBoundingClientRect();
      if (rc && rc.height > 0 && rc.bottom > clearBottom) clearBottom = Math.ceil(rc.bottom);
    };
    const vCollie = $("#v-collie");
    const collieActive = !!vCollie && !vCollie.hidden && !vCollie.classList?.contains("is-parked");
    if (collieActive) {
      // Clear the entire Collie top chrome (header + restart bar + peer bar + crew).
      trackRect($("#v-collie .collie-top"));
      trackRect($("#collie-pending-bar"));
      trackRect($("#peer-req-bar"));
    }
    const vAuto = $("#v-auto");
    const autoActive = !!vAuto && !vAuto.hidden && !vAuto.classList?.contains("is-parked");
    if (autoActive) {
      const sBar = $("#settings-pending-bar");
      if (sBar && !sBar.hidden && typeof sBar.getBoundingClientRect === "function") {
        const rc = sBar.getBoundingClientRect();
        const vh = window.innerHeight || 900;
        if (rc && rc.height > 0 && rc.bottom > 0 && rc.top < vh * 0.5 && rc.bottom > clearBottom) {
          clearBottom = Math.ceil(rc.bottom);
        }
      }
    }
    const minTop = clearBottom > 0 ? clearBottom + TOAST_BANNER_GAP : 0;
    if (minTop > base) {
      host.style.setProperty("--toast-top", minTop + "px");
      return minTop;
    }
    host.style.removeProperty?.("--toast-top");
    return 0;
  }
  toastHost?.addEventListener("focusin", (e) => {
    if (e.relatedTarget && !toastHost.contains?.(e.relatedTarget)) toastPriorFocus = e.relatedTarget;
  });
  function syncToastPopover(host, opts = {}) {
    if (!host) return;
    const count = host.children?.length ?? 0;
    const openDlg = document.querySelector("dialog[open]");
    const dlgOpen = !!(openDlg && openDlg.open === true);
    const hasPopover = typeof host.showPopover === "function";
    if (count > 0) {
      syncToastTopOffset(host);
      if (hasPopover) {
        if (document.body && host.parentNode && host.parentNode !== document.body) {
          try { document.body.appendChild(host); } catch {}
        }
        try {
          const isOpen = !!host.matches?.(":popover-open");
          // Re-promote #toasts above any open modal <dialog> in the browser Top Layer.
          if (isOpen && (opts.promoteTopLayer || dlgOpen)) {
            if (typeof host.hidePopover === "function") host.hidePopover();
            host.showPopover();
          } else if (!isOpen) {
            host.showPopover();
          }
        } catch {}
      } else if (dlgOpen) {
        if (host.parentNode !== openDlg) {
          try { openDlg.appendChild(host); } catch {}
          if (!openDlg._toastRestoreBound) {
            openDlg._toastRestoreBound = true;
            openDlg.addEventListener("close", () => {
              openDlg._toastRestoreBound = false;
              if (host.parentNode === openDlg && document.body) {
                try { document.body.appendChild(host); } catch {}
              }
            }, { once: true });
          }
        }
      } else if (document.body && host.parentNode && host.parentNode !== document.body) {
        try { document.body.appendChild(host); } catch {}
      }
    } else {
      host.style?.removeProperty?.("--toast-top");
      if (typeof host.hidePopover === "function") {
        try { if (!host.matches || host.matches(":popover-open")) host.hidePopover(); } catch {}
      }
      if (document.body && host.parentNode && host.parentNode !== document.body) {
        try { document.body.appendChild(host); } catch {}
      }
    }
  }
  function toast(msg, kind = "") {
    const text = String(msg ?? "");
    const host = $("#toasts");
    if (!host) return;
    const t = document.createElement("div");
    t.className = "toast" + (kind ? " " + kind : "");
    const hasAriaNotify = typeof document.ariaNotify === "function";
    if (!hasAriaNotify) t.setAttribute("role", kind === "attn" ? "alert" : "status");
    const body = document.createElement("span");
    body.className = "toast-msg";
    body.textContent = text;
    const closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "toast-x";
    closeBtn.setAttribute("aria-label", tx("common.dismissNotif", "关闭通知"));
    closeBtn.title = tx("common.close", "关闭");
    closeBtn.textContent = "×";
    t.append(body, closeBtn);
    t.dataset.msg = text;
    const ttl = kind === "attn" ? Math.min(10000, Math.max(5200, text.length * 140)) : 2600;
    let timer = 0, hovered = false, focused = false;
    const dismiss = (manual = false) => {
      clearTimeout(timer);
      if (t._gone) return;
      t._gone = true;
      const hadFocus = manual && document.activeElement && (document.activeElement === t || t.contains?.(document.activeElement));
      const nextBtn = hadFocus ? (t.nextElementSibling?.querySelector?.(".toast-x") || t.previousElementSibling?.querySelector?.(".toast-x")) : null;
      t.remove();
      syncToastPopover(host);
      if (hadFocus) {
        if (nextBtn) nextBtn.focus?.({ preventScroll: true });
        else if (toastPriorFocus?.isConnected) { toastPriorFocus.focus?.({ preventScroll: true }); toastPriorFocus = null; }
      }
    };
    const arm = (ms = ttl) => {
      clearTimeout(timer);
      if (hovered || focused) return;
      timer = setTimeout(() => dismiss(false), ms);
    };
    closeBtn.addEventListener("click", () => dismiss(true));
    t.addEventListener("mouseenter", () => { hovered = true; clearTimeout(timer); });
    t.addEventListener("mouseleave", () => { hovered = false; arm(1600); });
    t.addEventListener("focusin", () => { focused = true; clearTimeout(timer); });
    t.addEventListener("focusout", (e) => {
      if (e.relatedTarget && t.contains?.(e.relatedTarget)) return;
      focused = false;
      arm(1600);
    });
    while ((host.children?.length ?? 0) >= 4) host.firstElementChild?.remove();
    host.append(t);
    syncToastPopover(host, { promoteTopLayer: true });
    if (hasAriaNotify) {
      try { document.ariaNotify(text, { priority: kind === "attn" ? "high" : "normal" }); } catch {}
    }
    arm();
  }

