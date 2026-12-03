  // ───────────────────────────── Peer Hub controlled inbox modal (permanent QR card, /join/# & approval flow)
  const PEER_INVITE_V1_PREFIX = "collie-peer://v1/";
  const PEER_INVITE_V2_PREFIX = "collie-peer://v2/";
  const isCanonicalPeerInvite = (s) => typeof s === "string" && (s.startsWith(PEER_INVITE_V2_PREFIX) || s.startsWith(PEER_INVITE_V1_PREFIX));
  function normalizePeerInviteFrag(frag) {
    let f = String(frag || "").trim();
    if (!f) return "";
    try { f = decodeURIComponent(f).trim(); } catch {}
    f = f.replace(/^[#/]+/, "").replace(/[.,;!?)"'】》」]+$/, "");
    const direct = f.match(/collie-peer:\/\/(v[12])\/([A-Za-z0-9_-]{16,}=*)/);
    if (direct) return (direct[1] === "v2" ? PEER_INVITE_V2_PREFIX : PEER_INVITE_V1_PREFIX) + direct[2];
    const v2m = f.match(/^2\.([A-Za-z0-9_-]{16,}=*)$/);
    if (v2m) return PEER_INVITE_V2_PREFIX + v2m[1];
    if (/^[A-Za-z0-9_-]{16,}=*$/.test(f)) return PEER_INVITE_V1_PREFIX + f;
    return "";
  }
  function extractPeerInviteCode(raw) {
    const s = String(raw || "").trim();
    if (!s) return "";
    // 1. ?peer_invite=... (including URL-encoded web+collie://join/... from PWA protocol_handlers)
    const paramMatch = s.match(/[?&#]peer_invite=([^&\s]+)/i);
    if (paramMatch) {
      let val = paramMatch[1];
      try { val = decodeURIComponent(val); } catch {}
      val = val.trim();
      if (val && val !== s) {
        const inner = extractPeerInviteCode(val);
        if (isCanonicalPeerInvite(inner)) return inner;
      }
    }
    // 2. web+collie://join/<payload> or web+collie://<payload>
    const protoMatch = s.match(/web\+collie:\/\/(?:join\/)?([^\s]+)/i);
    if (protoMatch) {
      const norm = normalizePeerInviteFrag(protoMatch[1]);
      if (norm) return norm;
    }
    // 3. Direct collie-peer://v2/... or collie-peer://v1/...
    const direct = s.match(/collie-peer:\/\/(v[12])\/([A-Za-z0-9_-]{16,}=*)/);
    if (direct) return (direct[1] === "v2" ? PEER_INVITE_V2_PREFIX : PEER_INVITE_V1_PREFIX) + direct[2];
    // 4. /join/#2.<v2b64>, /join/#<v1b64>, /join/#collie-peer://v[12]/<b64>
    const joinMatch = s.match(/\/join\/?#([^\s]+)/i);
    if (joinMatch) {
      const norm = normalizePeerInviteFrag(joinMatch[1]);
      if (norm) return norm;
    }
    // 5. Bare 2.<v2b64> fragment
    const v2Frag = s.match(/^2\.([A-Za-z0-9_-]{16,}=*)$/);
    if (v2Frag) return PEER_INVITE_V2_PREFIX + v2Frag[1];
    return s;
  }

  function peerInviteJoinURL(inv) {
    if (!inv) return "";
    if (inv.join_url) return String(inv.join_url).trim();
    const code = String(inv.invite_code || "").trim();
    if (code.startsWith(PEER_INVITE_V2_PREFIX)) {
      const payload = code.slice(PEER_INVITE_V2_PREFIX.length).replace(/=+$/, "");
      return payload ? PEER_JOIN_BASE + "2." + payload : "";
    }
    if (code.startsWith(PEER_INVITE_V1_PREFIX)) {
      const payload = code.slice(PEER_INVITE_V1_PREFIX.length).replace(/=+$/, "");
      return payload ? PEER_JOIN_BASE + payload : "";
    }
    return "";
  }

  function peerShareText(inv, fallbackName = tx("peer.myCollie", "我的 Collie")) {
    const joinUrl = peerInviteJoinURL(inv);
    const name = inv?.hub_name || fallbackName || tx("peer.myCollie", "我的 Collie");
    if (!joinUrl) return inv?.invite_code || "";
    return tx("peer.shareText", "「{name}」邀请你成为好狗友，点击链接即可发起申请：\n{url}", { name, url: joinUrl });
  }

  function parsePeerInviteClient(raw, selfHubId = "") {
    const trimmed = String(raw || "").trim();
    if (!trimmed) return null;
    const s = extractPeerInviteCode(trimmed);
    const isV2 = s.startsWith(PEER_INVITE_V2_PREFIX);
    const isV1 = !isV2 && s.startsWith(PEER_INVITE_V1_PREFIX);
    if (!isV2 && !isV1) return { error: tx("peer.parseErrFormat", "请粘贴狗友分享链接（/join/#...）或 {prefix}... 邀请码", { prefix: PEER_INVITE_V2_PREFIX }) };
    const prefix = isV2 ? PEER_INVITE_V2_PREFIX : PEER_INVITE_V1_PREFIX;
    const b64 = s.slice(prefix.length).trim().replace(/-/g, "+").replace(/_/g, "/");
    if (!b64) return { error: tx("peer.parseErrEmpty", "邀请码内容为空") };
    try {
      const padded = b64 + "=".repeat((4 - (b64.length % 4)) % 4);
      const bin = atob(padded);
      const bytes = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
      const rawObj = JSON.parse(new TextDecoder().decode(bytes));
      let obj;
      if (isV2) {
        const rawAddrs = Array.isArray(rawObj?.a) ? rawObj.a : [];
        const addrs = rawAddrs
          .map((a) => String(a || "").trim())
          .filter(Boolean)
          .map((a) => (a.includes("://") ? a : "http://" + a));
        obj = {
          v: 2,
          code: String(rawObj?.t || "").trim(),
          hub_id: String(rawObj?.h || "").trim(),
          hub_name: String(rawObj?.n || "").trim(),
          addrs,
          kind: String(rawObj?.k || "").trim() || "card",
          exp: Number(rawObj?.e || 0) || 0,
        };
        if (!obj.code || !obj.hub_id || !obj.addrs.length) {
          return { error: tx("peer.parseErrFields", "名片信息缺少必要字段，请检查是否复制完整") };
        }
      } else {
        obj = rawObj;
        if (!obj || obj.v !== 1 || !obj.code || !obj.hub_id || !Array.isArray(obj.addrs) || !obj.addrs.length) {
          return { error: tx("peer.parseErrFields", "名片信息缺少必要字段，请检查是否复制完整") };
        }
      }
      if (selfHubId && obj.hub_id === selfHubId) {
        return { error: tx("peer.parseErrSelf", "不能添加自己的 Collie（Hub 标识与本机相同）") };
      }
      if (obj.exp && Number(obj.exp) > 0 && Date.now() / 1000 > Number(obj.exp)) {
        return { error: tx("peer.parseErrExpired", "该旧版限时邀请码已过期，请让对方分享新版长期有效名片") };
      }
      return { ok: true, inviteCode: s, payload: obj };
    } catch {
      return { error: tx("peer.parseErrDecode", "名片解码失败，请确认粘贴完整") };
    }
  }

  function peerDataSig(pr) {
    if (!pr) return "";
    // default_mode is part of the card's persisted settings: CLI / another
    // device may change it while this modal is open, so the signature must
    // cover it or refreshPeerModalData() would never re-sync genMode.
    // hub_bio and per-peer note are the v0.3.25 one-line bio/note fields;
    // they must likewise trigger a list/card re-patch when changed elsewhere.
    // name_auto drives the first-run name guidance; the marker flips once the
    // user saves a name and must re-patch the hint without a full re-render.
    // hub_avatar is this hub's custom assistant avatar snapshot; an identity
    // save changes it and must re-patch the Collie card mark via the same
    // signature-driven refresh.
    return JSON.stringify([pr.hub_id || "", pr.hub_name || "", pr.hub_bio || "", pr.hub_avatar || "", pr.enabled !== false, pr.default_mode || "", pr.name_auto === true ? "1" : "0", pr.addrs || [], pr.peers || [], pr.blocklist || []]);
  }

  function preloadPeerQRImage(url) {
    if (!url || typeof Image !== "function") return Promise.resolve();
    return new Promise((resolve) => {
      let settled = false;
      const done = () => { if (!settled) { settled = true; clearTimeout(tm); resolve(); } };
      const tm = setTimeout(done, 1500);
      try {
        const img = new Image();
        img.onload = done;
        img.onerror = done;
        img.src = url;
        if (img.complete) done();
      } catch {
        done();
      }
    });
  }

  async function refreshPeerModalData() {
    if (!intModal?.open || intModalKind !== "peers" || !intModalDraft) return;
    const d = intModalDraft;
    try {
      const pr = await api("/api/super/peers");
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
      const prevSig = d._dataSig || "";
      const nextSig = peerDataSig(pr);
      peersPayload = pr;
      d.data = pr;
      d._dataSig = nextSig;
      // Keep the global peer-avatar map (used by main-chat peer-note rows) in
      // sync with every modal refresh; a changed fingerprint repaints surfaces.
      if (seedPeerAvatarData(pr)) repaintPeerAvatarSurfaces();
      // Mirror the persisted default_mode (e.g. changed via `collie peer
      // config --mode` or another device). Never clobber an in-flight pick
      // whose settings POST has not settled yet.
      if (!d.defaultModeSaving) {
        const serverMode = peerModeInfo(pr?.default_mode).id;
        if (serverMode && serverMode !== d.genMode) {
          d.genMode = serverMode;
        }
      }
      if (!d.editingHubName) {
        d.hubNameInput = pr.hub_name || "";
        const nameInput = $("#peer-hub-name");
        if (nameInput && nameInput.value !== d.hubNameInput) nameInput.value = d.hubNameInput;
      }
      // Mirror the persisted card bio (CLI `peer config --bio` / another
      // device) without clobbering an open bio editor. The display text is
      // also re-synced inside patchPeerQRCard() below on signature changes.
      if (!d.editingHubBio) {
        d.hubBioInput = pr.hub_bio || "";
        const bioInput = $("#peer-bio-input");
        if (bioInput && bioInput.value !== d.hubBioInput) bioInput.value = d.hubBioInput;
      }
      patchPeerNameGuidance();
      if (d.historyPeerId) {
        const hit = (pr?.peers || []).find((x) => x.id === d.historyPeerId);
        if (hit) d.historyPeer = hit;
        syncPeerHistoryHeader();
      }
      if (nextSig !== prevSig) {
        patchPeerHeaderAndList();
        patchPeerQRCard();
      }
    } catch {}
  }

  // Returns true when the card is available (cache hit or fresh fetch),
  // false when the fetch failed or the modal/sequence was superseded.
  async function ensurePeerInvite(reset = false) {
    if (!intModal?.open || intModalKind !== "peers" || !intModalDraft) return false;
    const d = intModalDraft;
    const hubNameKey = d.data?.hub_name || d.hubNameInput || "";
    const cacheKey = `${hubNameKey}|${d.genMode}`;
    if (!reset) {
      const cached = d.invitesByMode?.[cacheKey];
      if (cached && cached.mode === d.genMode) {
        d.inviteSeq++;
        d.invite = cached;
        d.inviteLoading = false;
        d.inviteErr = "";
        patchPeerQRCard();
        return true;
      }
    }
    const seq = ++d.inviteSeq;
    d.inviteLoading = true;
    d.inviteErr = "";
    patchPeerQRCard();
    try {
      // Do NOT send `mode` here on plain card open/refresh: the invite
      // endpoint inherits the persisted peer_card_mode (written by
      // POST /api/super/peers/settings or `collie peer config --mode`).
      // Sending the draft's optimistic genMode (hardcoded "advise" before
      // this fix) overwrote a CLI-selected propose/notify the moment the
      // card page was opened. Explicit mode changes go through the settings
      // endpoint first (see the default-mode popover handler).
      const inv = await api("/api/super/peers/invite", { body: { reset: !!reset } });
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || seq !== d.inviteSeq) return false;
      const qrTarget = peerInviteJoinURL(inv) || inv?.invite_code || "";
      const qrSrc = qrTarget ? `/api/qr?text=${encodeURIComponent(qrTarget)}` : "";
      if (qrSrc) await preloadPeerQRImage(qrSrc);
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || seq !== d.inviteSeq) return false;
      if (reset) {
        d.invitesByMode = {};
        d.resetConfirm = false;
      }
      d.invitesByMode[cacheKey] = inv;
      d.invite = inv;
      d.inviteLoading = false;
      d.inviteErr = "";
      patchPeerQRCard();
      if (reset) toast(tx("peer.resetToast", "已重置名片密钥，旧链接已失效"));
      return true;
    } catch (err) {
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || seq !== d.inviteSeq) return false;
      d.inviteLoading = false;
      d.inviteErr = err.message;
      patchPeerQRCard();
      return false;
    }
  }

  async function copyMyPeerInviteForRepair(peerName, btnEl, draft) {
    const prevLabel = btnEl?.querySelector?.("span")?.textContent || btnEl?.textContent || "";
    const setBtnLabel = (txt) => {
      if (!btnEl?.isConnected) return;
      const sp = btnEl.querySelector?.("span");
      if (sp) setText(sp, txt);
      else setText(btnEl, txt);
    };
    const data = draft?.data || peersPayload;
    if (data?.name_auto === true) {
      if (draft) {
        if (typeof draft.switchTab === "function") draft.switchTab("card");
        else openPeerModal("card", { focusName: true });
      } else {
        openPeerModal("card", { focusName: true });
      }
      toast(tx("peer.nameGuideToast", "先填个好认的名字吧，狗友更容易认出你"));
      return;
    }
    if (btnEl) btnEl.disabled = true;
    try {
      let inv = draft?.invite;
      if (!inv?.invite_code) {
        inv = await api("/api/super/peers/invite", { method: "POST", body: {} });
        if (draft) draft.invite = inv;
      }
      if (!inv?.invite_code) {
        toast(tx("peer.copyInviteFail", "复制失败，请打开名片页手动复制邀请码"), "attn");
        return;
      }
      const share = peerShareText(inv, data?.hub_name || tx("peer.myCollie", "我的 Collie"));
      const ok = await copyText(share);
      if (!ok) {
        toast(tx("peer.copyInviteFail", "复制失败，请展开下方高级详情手动复制邀请码"), "attn");
        return;
      }
      toast(peerName
        ? tx("peer.repairCopyOk", "已复制你的邀请链接，发给「{name}」即可重新配对", { name: peerName })
        : tx("peer.copyInviteOk", "已复制邀请链接，发给狗友即可申请"));
      setBtnLabel(tx("peer.copiedInviteBtn", "已复制链接"));
      setTimeout(() => {
        if (prevLabel) setBtnLabel(prevLabel);
      }, 1800);
    } catch (err) {
      toast(err?.message || tx("common.copyFailed", "复制失败"), "attn");
    } finally {
      if (btnEl?.isConnected) btnEl.disabled = false;
    }
  }

  const PEER_CHAT_LEGACY_SLUG_RE = /\s*[（(]\s*#[a-z0-9][a-z0-9_-]{0,63}(?:\s*·\s*\d+\s*ms)?\s*[）)]/gi;
  const PEER_CHAT_INTERNAL_REF_RE = /\bpeer:[A-Za-z0-9._-]+(?::[A-Za-z0-9._-]+)?/g;
  const PEER_COLLIE_MARK_SVG = `<svg viewBox="0 0 64 64" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="3.2" stroke-linecap="round" stroke-linejoin="round"><path d="M9.5 31.5c6.5-1.4 12-3.2 17-6.2 2.6-3 5.2-5 8.4-5.9L38.4 10l6.4 10.4c4.6 3.2 7.2 8.4 7.4 14.6.2 3.6 1.4 6 2.8 8.2-1.6 1.4-2.4 3.4-2.4 5.8 0 2.2-.6 4-1.6 5.6"/><path d="M38.4 10l-3.6 3.2"/><path d="M9.5 31.5c1.2 2.6 4.6 4 10 4 3.4 0 6.4 1 8.8 3"/><path d="M28.3 38.5c-.4 2.8.6 4.6 2.6 5.8-.8 2.2-.2 4.2 1.8 5.6-.2 1.8.4 3.2 1.6 4.4"/><path d="M37 37c2 2.4 2.6 5.2 2 8.4M44 35c2.2 2.6 3 5.6 2.4 9"/></g><circle cx="30.6" cy="26.2" r="2.0" fill="currentColor"/><circle cx="10" cy="31.6" r="2.3" fill="currentColor"/></svg>`;
  const PEER_SHIELD_QUIET_SVG = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3l7 3v6c0 4.5-3 7.8-7 9-4-1.2-7-4.5-7-9V6l7-3z"/></svg>`;

  function cleanPeerChatTitle(raw) {
    let s = String(raw ?? "").replace(/\s+/g, " ").trim();
    if (!s) return "";
    s = s.replace(PEER_CHAT_LEGACY_SLUG_RE, "").replace(PEER_CHAT_INTERNAL_REF_RE, "").replace(/\s+/g, " ").trim();
    return s.replace(/^[·\s]+|[·\s]+$/g, "").trim();
  }

  function cleanPeerChatBody(raw) {
    let s = String(raw ?? "").replace(/\r\n?/g, "\n").trim();
    if (!s) return "";
    const startIdx = s.indexOf("--- 来信开始");
    if (startIdx >= 0) {
      const rest = s.slice(startIdx);
      const nl = rest.indexOf("\n");
      if (nl >= 0) {
        s = rest.slice(nl + 1);
        const endIdx = s.indexOf("--- 来信结束 ---");
        if (endIdx >= 0) s = s.slice(0, endIdx);
        s = s.trim();
      }
    } else if (s.startsWith("[狗友来信 · ")) {
      const lines = s.split("\n");
      let i = 0;
      while (i < lines.length) {
        const l = lines[i].trim();
        if (!l || l.startsWith("[狗友来信 · ") || l.startsWith("硬约束") || l.startsWith("动作：")) {
          i++;
          continue;
        }
        break;
      }
      s = lines.slice(i).join("\n").trim();
    }
    s = s.replace(/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f\u202a-\u202e\u2066-\u2069]/g, "");
    s = s.split("\n").map((line) => line.replace(PEER_CHAT_LEGACY_SLUG_RE, "").replace(PEER_CHAT_INTERNAL_REF_RE, "").replace(/[ \t]+$/, "")).join("\n");
    return s.replace(/\n{3,}/g, "\n\n").trim();
  }

  function peerChatShouldShowTitle(title, body) {
    const t = String(title || "").trim();
    const b = String(body || "").trim();
    if (!t || !b) return false;
    const norm = (v) => v.replace(/\s+/g, " ").trim();
    const nt = norm(t).replace(/[…\.]{1,3}$/, "").trim();
    const nb = norm(b);
    if (!nt || nb === norm(t) || nb.startsWith(nt) || nb.includes(nt)) return false;
    // Keep natural Collie conversational flow: when the body is already a full
    // message, avoid stacking an email-like subject header above it; only show
    // a concise context lead when the body itself is ultra-brief.
    return nb.length < 20;
  }

  function peerChatKindLabel(kind) {
    const k = String(kind || "").toLowerCase();
    if (k === "assist" || k === "handoff") return tx("peer.historyKindAssist", "协助");
    if (k === "fyi") return tx("peer.historyKindFyi", "知会");
    if (k === "reply") return tx("peer.historyKindReply", "回信");
    if (k === "ack") return tx("peer.historyKindAck", "回执");
    return tx("peer.historyKindAsk", "协查");
  }

  function peerChatStatusInfo(direction, status) {
    const isOut = String(direction || "").toLowerCase() === "out";
    const st = String(status || "").toLowerCase();
    if (!isOut) return { text: "", cls: "" };
    if (st === "delivered") return { text: tx("peer.historyStDelivered", "已送达"), cls: "" };
    if (st === "queued") return { text: tx("peer.historyStQueued", "待上线送达"), cls: "is-queued" };
    if (st === "expired") return { text: tx("peer.historyStExpired", "已过期"), cls: "is-warn" };
    if (st === "failed") return { text: tx("peer.historyStFailed", "未送达"), cls: "is-warn" };
    return { text: "", cls: "" };
  }

  function peerHistoryClampTitle(raw, maxLen = 44) {
    const s = String(raw || "").replace(/\s+/g, " ").trim();
    if (!s) return "";
    const chars = Array.from(s);
    if (chars.length <= maxLen) return s;
    return chars.slice(0, Math.max(1, maxLen - 1)).join("").trimEnd() + "…";
  }

  function peerHistoryDeriveTitle(turns) {
    for (const t of turns) {
      if (t.title) return peerHistoryClampTitle(t.title, 44);
    }
    const firstBody = String(turns[0]?.body || "").trim();
    if (firstBody) {
      const firstLine = firstBody.split(/\n/)[0].trim();
      const firstClause = firstLine.split(/[。！？!?]/)[0].trim() || firstLine;
      return peerHistoryClampTitle(firstClause, 26);
    }
    return tx("peer.historyUntitled", "未命名话题");
  }

  function peerHistoryNormCompare(raw) {
    return String(raw || "")
      .replace(/^(?:(?:re|fwd|回复|转发)\s*[:：]\s*)+/i, "")
      .replace(/[…\.。！？!?]+$/g, "")
      .replace(/\s+/g, " ")
      .trim()
      .toLowerCase();
  }

  function peerHistoryTurnSubTitle(turn, topicTitle, isFirstTurn = false) {
    if (isFirstTurn || !turn || turn.isAck) return "";
    const rawTitle = String(turn.title || "").trim();
    if (!rawTitle) return "";
    const nt = peerHistoryNormCompare(rawTitle);
    if (!nt) return "";
    const nTopic = peerHistoryNormCompare(topicTitle);
    if (nTopic && (nt === nTopic || nTopic.startsWith(nt) || nt.startsWith(nTopic))) {
      return "";
    }
    const body = String(turn.body || "").trim();
    if (body) {
      const firstLine = body.split(/\n/)[0].trim();
      const firstSentence = firstLine.split(/[。！？!?]/)[0].trim() || firstLine;
      const nFirst = peerHistoryNormCompare(firstSentence);
      const nLine = peerHistoryNormCompare(firstLine);
      if (
        (nFirst && (nFirst === nt || nFirst.startsWith(nt) || nt.startsWith(nFirst) || nFirst.includes(nt))) ||
        (nLine && (nLine === nt || nLine.startsWith(nt)))
      ) {
        return "";
      }
    }
    return peerHistoryClampTitle(rawTitle, 44);
  }

  function peerHistoryCompactDur(ms, allowSec = false) {
    if (!Number.isFinite(ms) || ms < 0) return "";
    const sec = Math.floor(ms / 1000);
    if (sec < 60) return allowSec && sec >= 10 ? `${sec}s` : "";
    const min = Math.floor(sec / 60);
    if (min < 60) return `${min}m`;
    const hr = Math.floor(min / 60);
    if (hr < 24) return `${hr}h`;
    return `${Math.floor(hr / 24)}d`;
  }

  function peerHistoryProseDur(ms) {
    if (!Number.isFinite(ms) || ms < 0) return "";
    const sec = Math.floor(ms / 1000);
    if (sec < 60) return tx("peer.historyDurLessMin", "不到 1 分钟");
    const min = Math.floor(sec / 60);
    if (min < 60) return tx("peer.historyDurMin", "{n} 分钟", { n: min });
    const hr = Math.floor(min / 60);
    if (hr < 24) return tx("peer.historyDurHour", "{n} 小时", { n: hr });
    return tx("peer.historyDurDay", "{n} 天", { n: Math.floor(hr / 24) });
  }

  function peerHistoryTurnTimeLabel(ms, topicDayKey) {
    if (!Number.isFinite(ms) || ms <= 0) return "";
    if (topicDayKey && localDayKey(ms) !== topicDayKey) return sepTime(ms);
    return hhmm(ms);
  }

  function peerHistoryNeedsReplyKind(kind) {
    return kind === "ask" || kind === "assist" || kind === "handoff";
  }

  function groupPeerHistoryTopics(rawMsgs, opts = {}) {
    const nowMs = Number.isFinite(opts.nowMs) ? opts.nowMs : Date.now();
    const items = (Array.isArray(rawMsgs) ? rawMsgs : [])
      .filter((m) => m && typeof m === "object")
      .map((m, idx) => {
        const dir = String(m.direction || "").toLowerCase() === "out" ? "out" : "in";
        const kind = String(m.kind || "ask").toLowerCase();
        const isAck = kind === "ack";
        const tsRaw = +new Date(m.created_at);
        const ts = Number.isFinite(tsRaw) ? tsRaw : 0;
        const title = cleanPeerChatTitle(m.title || m.subject || "");
        let body = cleanPeerChatBody(m.body || "");
        if (!body) body = title || (isAck ? tx("peer.historyAckFallback", "已收到") : "");
        const explicitTopic = String(m.topic_id || "").trim() || (parsePeerRef(m.thread || "")?.topicId || "");
        return {
          raw: m,
          idx,
          msgId: String(m.msg_id || `m_${idx}`),
          entryId: String(m.entry_id || ""),
          inReplyTo: String(m.in_reply_to || "").trim(),
          explicitTopic,
          dir,
          kind,
          isAck,
          status: String(m.status || "").toLowerCase(),
          title,
          body,
          ts,
          createdAt: m.created_at,
        };
      })
      .sort((a, b) => (a.ts - b.ts) || (a.idx - b.idx));

    const n = items.length;
    if (!n) return { topics: [], days: [] };

    // Disjoint-set union groups messages by explicit topic_id / thread topic,
    // in_reply_to chains, and natural conversational proximity for legacy untagged rows.
    const parent = Array.from({ length: n }, (_, i) => i);
    function find(x) {
      let r = x;
      while (parent[r] !== r) r = parent[r];
      let c = x;
      while (parent[c] !== r) {
        const next = parent[c];
        parent[c] = r;
        c = next;
      }
      return r;
    }
    function unite(a, b) {
      const ra = find(a);
      const rb = find(b);
      if (ra !== rb) parent[Math.max(ra, rb)] = Math.min(ra, rb);
    }

    const byMsgId = new Map();
    const byTopic = new Map();
    const linkedByReply = new Set();
    for (let i = 0; i < n; i++) {
      const it = items[i];
      if (it.msgId && !byMsgId.has(it.msgId)) byMsgId.set(it.msgId, i);
      if (it.explicitTopic) {
        if (byTopic.has(it.explicitTopic)) unite(byTopic.get(it.explicitTopic), i);
        else byTopic.set(it.explicitTopic, i);
      }
    }
    for (let i = 0; i < n; i++) {
      const ref = items[i].inReplyTo;
      if (ref && byMsgId.has(ref)) {
        unite(byMsgId.get(ref), i);
        linkedByReply.add(i);
      }
    }
    // Natural fallback for legacy/untagged messages lacking both topic_id and in_reply_to.
    let lastUntaggedIdx = -1;
    for (let i = 0; i < n; i++) {
      const it = items[i];
      if (it.explicitTopic || linkedByReply.has(i)) continue;
      if (lastUntaggedIdx >= 0) {
        const prev = items[lastUntaggedIdx];
        const gap = it.ts - prev.ts;
        const isFollowup = (it.kind === "reply" || it.kind === "ack") && gap >= 0 && gap <= 4 * 3600e3;
        const isShortPair = it.kind !== "fyi" && prev.kind !== "fyi" && it.dir !== prev.dir && gap >= 0 && gap <= 30 * 60e3 && localDayKey(it.ts) === localDayKey(prev.ts);
        if (isFollowup || isShortPair) {
          unite(lastUntaggedIdx, i);
        }
      }
      if (it.kind !== "fyi") lastUntaggedIdx = i;
    }

    const groupsMap = new Map();
    for (let i = 0; i < n; i++) {
      const root = find(i);
      if (!groupsMap.has(root)) groupsMap.set(root, []);
      groupsMap.get(root).push(items[i]);
    }

    const topics = [];
    for (const turns of groupsMap.values()) {
      turns.sort((a, b) => (a.ts - b.ts) || (a.idx - b.idx));
      const first = turns[0];
      const last = turns[turns.length - 1];
      const firstTs = first.ts;
      const lastTs = last.ts;
      const dayKey = lastTs > 0 ? localDayKey(lastTs) : "";
      const dayLabel = lastTs > 0 ? daySepLabel(lastTs) : "";
      const explicitSlug = turns.find((t) => t.explicitTopic)?.explicitTopic || "";
      const id = explicitSlug || first.msgId;
      const title = peerHistoryDeriveTitle(turns);

      const isSingleFyi = turns.length === 1 && first.kind === "fyi";
      let state = isSingleFyi ? "fyi" : "done";
      let stateClass = "is-ok";
      let stateText = "";
      let waitSub = "";

      if (!isSingleFyi) {
        if (last.dir === "out" && peerHistoryNeedsReplyKind(last.kind) && last.status !== "failed" && last.status !== "expired") {
          state = "waiting";
          stateClass = "is-wait";
          const durStr = peerHistoryCompactDur(nowMs - lastTs, false);
          stateText = durStr
            ? tx("peer.historyWaitingDur", "等待回复 · {dur}", { dur: durStr })
            : tx("peer.historyWaiting", "等待回复");
          waitSub = peerChatStatusInfo("out", last.status).text;
        } else if (last.dir === "out" && (last.status === "failed" || last.status === "expired")) {
          state = "warn";
          stateClass = "is-warn";
          stateText = peerChatStatusInfo("out", last.status).text;
        } else if (last.dir === "in" && peerHistoryNeedsReplyKind(last.kind)) {
          state = "in-open";
          stateClass = "is-muted";
          stateText = tx("peer.historyInOpen", "待我方回复");
        } else {
          state = "done";
          const firstResp = turns.find((t, idx) => idx > 0 && t.dir !== first.dir);
          const turnaroundMs = firstResp ? (firstResp.ts - firstTs) : -1;
          if (turns.length >= 4) {
            stateClass = "is-ok";
            stateText = tx("peer.historyResolvedCount", "{n} 条 · 已闭环", { n: turns.length });
          } else if (firstResp && turnaroundMs >= 0 && turnaroundMs < 24 * 3600e3) {
            stateClass = "is-ok";
            const durProse = peerHistoryProseDur(turnaroundMs);
            stateText = last.isAck
              ? tx("peer.historyRepliedArchived", "{dur}回齐 · 已归档", { dur: durProse })
              : tx("peer.historyRepliedIn", "{dur}回齐", { dur: durProse });
          } else if (last.isAck) {
            stateClass = "is-ok";
            stateText = tx("peer.historyArchived", "已归档");
          } else if (turns.length >= 2 && firstResp) {
            stateClass = "is-ok";
            stateText = tx("peer.historyResolved", "已闭环");
          } else {
            stateClass = "is-muted";
            stateText = tx("peer.historyTurnCount", "{n} 条", { n: turns.length });
          }
        }
      }

      topics.push({
        type: isSingleFyi ? "fyi" : "thread",
        id,
        title,
        state,
        stateClass,
        stateText,
        waitSub,
        defaultFoldEarlier: !isSingleFyi && turns.length >= 4,
        turns,
        firstTs,
        lastTs,
        dayKey,
        dayLabel,
      });
    }

    topics.sort((a, b) => (b.lastTs - a.lastTs) || (b.firstTs - a.firstTs));
    const days = [];
    for (const tp of topics) {
      let bucket = days[days.length - 1];
      if (!bucket || bucket.dayKey !== tp.dayKey) {
        bucket = { dayKey: tp.dayKey, dayLabel: tp.dayLabel, items: [] };
        days.push(bucket);
      }
      bucket.items.push(tp);
    }
    return { topics, days };
  }

  function renderPeerTimelineTurnHTML(turn, palName, opts = {}) {
    const {
      hasNext = false,
      toWait = false,
      anchorId = "",
      topicDayKey = "",
      topicTitle = "",
      isFirstTurn = false,
      palAvHtml = "",
    } = opts;
    const isAnchor = !!anchorId && turn.msgId === anchorId;
    const timeStr = peerHistoryTurnTimeLabel(turn.ts, topicDayKey);
    const fullStr = fullTime(turn.createdAt);
    const stInfo = peerChatStatusInfo(turn.dir, turn.status);
    const commonAttrs = `data-msg-id="${esc(turn.msgId)}"${turn.entryId ? ` data-entry-id="${esc(turn.entryId)}"` : ""}${isAnchor ? ' tabindex="-1"' : ""}`;

    if (turn.isAck) {
      const ackLabel = turn.dir === "out"
        ? tx("peer.historyAckOutPrefix", "已回执")
        : tx("peer.historyAckInPrefix", "回执");
      const warnSt = turn.dir === "out" && stInfo.text && stInfo.cls
        ? `<span class="pm-turn-st ${stInfo.cls}">${esc(stInfo.text)}</span><span class="pm-turn-sep" aria-hidden="true">·</span>`
        : "";
      return `<div class="pm-turn is-ack${turn.dir === "out" ? " is-ack-out" : " is-ack-in"}${hasNext ? " has-next" : ""}${isAnchor ? " is-anchor is-target" : ""}" ${commonAttrs}>
        <div class="pm-turn-rail" aria-hidden="true"><span class="pm-ack-node"></span></div>
        <div class="pm-ack-row">
          <span class="pm-ack-copy"><strong>${esc(ackLabel)}</strong> · ${esc(turn.body)}</span>
          <span class="pm-ack-time"${fullStr ? ` title="${esc(fullStr)}"` : ""}>${warnSt}<time>${esc(timeStr)}</time></span>
        </div>
      </div>`;
    }

    const isMe = turn.dir === "out";
    const who = isMe ? tx("peer.myCollie", "我的 Collie") : palName;
    const avClass = isMe ? "is-me" : "is-pal";
    const avInner = isMe
      ? (isSafeIdentityAvatar(identityProfile.assistant_avatar) ? collieAvatarImgHTML() : PEER_COLLIE_MARK_SVG)
      : (palAvHtml || peerAvatarImgHTML(null, ""));
    const kindLbl = peerChatKindLabel(turn.kind);
    const stHTML = isMe && stInfo.text && stInfo.cls
      ? `<span class="pm-turn-sep" aria-hidden="true">·</span><span class="pm-turn-st ${stInfo.cls}">${esc(stInfo.text)}</span>`
      : "";
    const subTitle = peerHistoryTurnSubTitle(turn, topicTitle, isFirstTurn);

    return `<div class="pm-turn${hasNext ? " has-next" : ""}${toWait ? " is-to-wait" : ""}${isAnchor ? " is-anchor is-target" : ""}" ${commonAttrs}>
      <div class="pm-turn-rail" aria-hidden="true">
        <span class="pm-mini-av ${avClass}">${avInner}</span>
      </div>
      <div class="pm-turn-col">
        <div class="pm-turn-meta"${fullStr ? ` title="${esc(fullStr)}"` : ""}>
          <span class="pm-turn-who">${esc(who)}</span>
          <span class="pm-turn-sep" aria-hidden="true">·</span>
          <span>${esc(kindLbl)}</span>
          ${timeStr ? `<span class="pm-turn-sep" aria-hidden="true">·</span><time>${esc(timeStr)}</time>` : ""}
          ${stHTML}
        </div>
        ${subTitle ? `<div class="pm-turn-title">${esc(subTitle)}</div>` : ""}
        <p class="pm-turn-body">${esc(turn.body)}</p>
      </div>
    </div>`;
  }

  function renderPeerTimelineThreadHTML(topic, palName, opts = {}) {
    const { anchorId = "", openTopicIds = null, palAvHtml = "" } = opts;
    const isWaiting = topic.state === "waiting";
    const turns = topic.turns || [];

    let railHTML = "";
    if (topic.defaultFoldEarlier && turns.length >= 4) {
      const earlier = turns.slice(0, turns.length - 2);
      const recent = turns.slice(turns.length - 2);
      const openByAnchor = !!anchorId && earlier.some((t) => t.msgId === anchorId);
      const openByUser = !!(openTopicIds && openTopicIds.has(topic.id));
      const isOpen = openByAnchor || openByUser;
      const startTime = peerHistoryTurnTimeLabel(earlier[0]?.ts, topic.dayKey);
      const expandLbl = startTime
        ? tx("peer.historyFoldExpandAt", "展开更早 {n} 条往来 · {at} 发起", { n: earlier.length, at: startTime })
        : tx("peer.historyFoldExpand", "展开更早 {n} 条往来", { n: earlier.length });
      const collapseLbl = tx("peer.historyFoldCollapse", "收起更早 {n} 条往来", { n: earlier.length });
      const earlierHTML = earlier
        .map((t, idx) => renderPeerTimelineTurnHTML(t, palName, {
          hasNext: true,
          anchorId,
          topicDayKey: topic.dayKey,
          topicTitle: topic.title,
          isFirstTurn: idx === 0,
          palAvHtml,
        }))
        .join("");
      const recentHTML = recent
        .map((t, idx) => {
          const isLast = idx === recent.length - 1;
          return renderPeerTimelineTurnHTML(t, palName, {
            hasNext: !isLast || isWaiting,
            toWait: isLast && isWaiting,
            anchorId,
            topicDayKey: topic.dayKey,
            topicTitle: topic.title,
            isFirstTurn: false,
            palAvHtml,
          });
        })
        .join("");

      railHTML = `<details class="pm-tl-fold" data-fold-topic="${esc(topic.id)}"${isOpen ? " open" : ""}>
        <summary>
          <span class="pm-fold-node" aria-hidden="true"></span>
          <span>
            <span class="lbl-closed">${esc(expandLbl)}</span>
            <span class="lbl-open">${esc(collapseLbl)}</span>
          </span>
        </summary>
        <div class="pm-tl-fold-body">${earlierHTML}</div>
      </details>
      ${recentHTML}`;
    } else {
      railHTML = turns
        .map((t, idx) => {
          const isLast = idx === turns.length - 1;
          return renderPeerTimelineTurnHTML(t, palName, {
            hasNext: !isLast || isWaiting,
            toWait: isLast && isWaiting,
            anchorId,
            topicDayKey: topic.dayKey,
            topicTitle: topic.title,
            isFirstTurn: idx === 0,
            palAvHtml,
          });
        })
        .join("");
    }

    const waitTailHTML = isWaiting
      ? `<div class="pm-turn is-wait-tail">
          <div class="pm-turn-rail" aria-hidden="true">
            <span class="pm-wait-node"></span>
          </div>
          <div class="pm-wait-line">
            <span>${esc(tx("peer.historyWaitingTail", "等待对方回信"))}</span>
            ${topic.waitSub ? `<span class="pm-wait-sub">· ${esc(topic.waitSub)}</span>` : ""}
          </div>
        </div>`
      : "";

    return `<article class="pm-topic-block" data-topic-id="${esc(topic.id)}">
      <div class="pm-topic-head">
        <h3 class="pm-topic-title">${esc(topic.title)}</h3>
        <span class="pm-topic-st ${topic.stateClass}">
          <span class="pm-st-dot" aria-hidden="true"></span>
          <span>${esc(topic.stateText)}</span>
        </span>
      </div>
      <div class="pm-rail-list">
        ${railHTML}
        ${waitTailHTML}
      </div>
    </article>`;
  }

  function renderPeerTimelineFyiHTML(topic, palName, opts = {}) {
    const { anchorId = "", palAvHtml = "" } = opts;
    const t = topic.turns[0];
    if (!t) return "";
    const isMe = t.dir === "out";
    const avClass = isMe ? "is-me" : "is-pal";
    const avInner = isMe
      ? (isSafeIdentityAvatar(identityProfile.assistant_avatar) ? collieAvatarImgHTML() : PEER_COLLIE_MARK_SVG)
      : (palAvHtml || peerAvatarImgHTML(null, ""));
    const isAnchor = !!anchorId && t.msgId === anchorId;
    const timeStr = peerHistoryTurnTimeLabel(t.ts, topic.dayKey);
    const fullStr = fullTime(t.createdAt);
    const stInfo = peerChatStatusInfo(t.dir, t.status);
    const normT = t.title.replace(/\s+/g, " ").trim();
    const normB = t.body.replace(/\s+/g, " ").trim();
    const hasDistinctTitle = !!normT && normT !== normB && !normB.startsWith(normT);
    const headline = hasDistinctTitle
      ? peerHistoryClampTitle(t.title, 44)
      : (isMe ? tx("peer.myCollie", "我的 Collie") : palName);
    const stHTML = isMe && stInfo.text && stInfo.cls
      ? `<span class="pm-turn-st ${stInfo.cls}">${esc(stInfo.text)}</span>`
      : "";
    const commonAttrs = `data-msg-id="${esc(t.msgId)}"${t.entryId ? ` data-entry-id="${esc(t.entryId)}"` : ""}${isAnchor ? ' tabindex="-1"' : ""}`;

    return `<article class="pm-fyi-block" data-topic-id="${esc(topic.id)}">
      <div class="pm-fyi-card${isAnchor ? " is-anchor is-target" : ""}" ${commonAttrs}>
        <span class="pm-mini-av ${avClass}" aria-hidden="true">${avInner}</span>
        <div class="pm-fyi-main">
          <div class="pm-fyi-top"${fullStr ? ` title="${esc(fullStr)}"` : ""}>
            <span class="pm-fyi-tag">${esc(tx("peer.historyKindFyi", "知会"))}</span>
            <span class="pm-fyi-title">${esc(headline)}</span>
            ${timeStr ? `<time class="pm-fyi-time">${esc(timeStr)}</time>` : ""}
            ${stHTML}
          </div>
          <p class="pm-fyi-text">${esc(t.body)}</p>
        </div>
      </div>
    </article>`;
  }

  function scrollPeerHistoryToEl(container, el) {
    if (!container || !el) return;
    try {
      const cr = container.getBoundingClientRect?.();
      const er = el.getBoundingClientRect?.();
      if (cr && er && cr.height > 0 && er.height > 0) {
        const nextTop = container.scrollTop + (er.top - cr.top) - Math.max(12, (container.clientHeight - er.height) / 2);
        const maxTop = Math.max(0, (container.scrollHeight || 0) - (container.clientHeight || 0));
        markProgrammaticScroll();
        container.scrollTop = Math.max(0, Math.min(nextTop, maxTop));
        return;
      }
    } catch {}
    if (typeof el.scrollIntoView === "function") {
      markProgrammaticScroll();
      try { el.scrollIntoView({ behavior: "instant", block: "center" }); } catch { try { el.scrollIntoView(); } catch {} }
    }
  }

  function resolveHistoryPeerObj(d) {
    if (!d || !d.historyPeerId) return null;
    return d.historyPeer || (d.data?.peers || []).find((x) => x.id === d.historyPeerId) || null;
  }

  function syncPeerHistoryHeader() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal) return;
    const iconEl = $("#int-modal-icon");
    const titleEl = $("#int-modal-title");
    const subEl = $("#int-modal-sub");
    const backBtn = $("#peer-hist-back");
    if (!d.historyPeerId) {
      clearPeerHistoryChrome();
      if (iconEl) iconEl.innerHTML = INT_ICONS.peers;
      if (titleEl) titleEl.textContent = tx("peer.title", "Collie 的好狗友");
      if (subEl) subEl.textContent = "";
      return;
    }
    intModal.setAttribute("data-peer-view", "history");
    if (backBtn) {
      backBtn.hidden = false;
      const backLbl = tx("peer.historyBack", "返回狗友列表");
      backBtn.setAttribute("aria-label", backLbl);
      backBtn.setAttribute("title", backLbl);
    }
    const peer = resolveHistoryPeerObj(d);
    const displayName = (peer?.name || d.historyFallbackName || tx("peer.short", "狗友")).trim();
    if (iconEl) iconEl.innerHTML = peerAvatarImgHTML(peer || { id: d.historyPeerId }, displayName);
    if (titleEl) titleEl.textContent = displayName;
    if (subEl) {
      const parts = [];
      const note = String(peer?.note || "").trim();
      if (note) parts.push(note);
      if (!peer && !d.historyLoading) {
        parts.push(tx("peer.historyRemoved", "已移除连接"));
      } else if (peer?.status === "paused") {
        parts.push(tx("peer.pausedStatus", "已暂停接收"));
      } else if (peer?.status === "revoked_by_peer") {
        parts.push(tx("peer.revokedStatus", "已失效 · 需重配"));
      } else if (peer?.mode) {
        parts.push(peerModeInfo(peer.mode).short);
      }
      if (!d.historyHasMore && d.historyTopicCount > 0) {
        parts.push(
          d.historyTopicCount === 1
            ? tx("peer.historyTopicCountOne", "1 个话题")
            : tx("peer.historyTopicCount", "{n} 个话题", { n: d.historyTopicCount })
        );
      } else if (d.historyTotal > 0) {
        parts.push(tx("peer.historyCount", "{n} 条往来", { n: d.historyTotal }));
      }
      subEl.textContent = parts.join(" · ");
    }
  }

  function renderPeerHistory({ scrollMode = "none" } = {}) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !d.historyPeerId) return;
    const slot = $("#peer-history-slot");
    if (!slot) return;
    const peer = resolveHistoryPeerObj(d);
    const displayName = (peer?.name || d.historyFallbackName || tx("peer.short", "狗友")).trim();

    if (d.historyLoading && !d.historyMsgs.length) {
      d.historyTopicCount = 0;
      syncPeerHistoryHeader();
      slot.innerHTML = `<div class="pm-hist-skeleton" role="status" aria-label="${esc(tx("peer.historyLoading", "正在加载往来记录…"))}">
        <div class="pm-hist-skel-row is-short"></div>
        <div class="pm-hist-skel-row is-out"></div>
        <div class="pm-hist-skel-row"></div>
      </div>`;
      return;
    }
    if (d.historyErr && !d.historyMsgs.length) {
      d.historyTopicCount = 0;
      syncPeerHistoryHeader();
      slot.innerHTML = `<div class="pm-hist-state" role="alert">
        <h3>${esc(tx("peer.historyLoadErr", "暂时无法加载往来记录"))}</h3>
        <p>${esc(d.historyErr)}</p>
        <button type="button" class="pm-text-act" id="peer-hist-retry">${esc(tx("common.retry", "重试"))}</button>
      </div>`;
      slot.querySelector("#peer-hist-retry")?.addEventListener("click", () => {
        loadPeerHistory(d.historyPeerId, {
          entryId: d.historyAnchorEntryId,
          topicId: d.historyAnchorTopicId,
        });
      });
      return;
    }
    if (!d.historyMsgs.length) {
      d.historyTopicCount = 0;
      syncPeerHistoryHeader();
      slot.innerHTML = `<div class="pm-hist-state">
        <svg class="pm-hist-state-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H8l-5 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/></svg>
        <h3>${esc(tx("peer.historyEmptyTitle", "还没有往来记录"))}</h3>
        <p>${esc(tx("peer.historyEmptyDesc", "你让 Collie 给「{name}」发消息，或对方来信时，往来记录会干净地收在这里。", { name: displayName }))}</p>
      </div>`;
      return;
    }

    const grouped = groupPeerHistoryTopics(d.historyMsgs);
    d.historyTopicCount = grouped.topics.length;
    syncPeerHistoryHeader();

    const openTopicIds = new Set();
    slot.querySelectorAll?.("details.pm-tl-fold[open]")?.forEach?.((el) => {
      const tid = el.getAttribute?.("data-fold-topic") || el.dataset?.foldTopic || "";
      if (tid) openTopicIds.add(tid);
    });

    const anchorId = d.historyAnchorMsgId || "";
    const palAvHtml = peerAvatarImgHTML(peer || { id: d.historyPeerId }, "");
    const daysHTML = grouped.days
      .map((g) => {
        const itemsHTML = g.items
          .map((item) => (
            item.type === "fyi"
              ? renderPeerTimelineFyiHTML(item, displayName, { anchorId, palAvHtml })
              : renderPeerTimelineThreadHTML(item, displayName, { anchorId, openTopicIds, palAvHtml })
          ))
          .join("");
        return `<div class="pm-day-group">
          ${g.dayLabel ? `<div class="pm-day-eyebrow">${esc(g.dayLabel)}</div>` : ""}
          <div class="pm-topic-list">${itemsHTML}</div>
        </div>`;
      })
      .join("");

    const moreHTML = d.historyHasMore ? `<div class="pm-hist-more-wrap">
      <button type="button" class="pm-hist-more" id="peer-hist-more" ${d.historyLoadingMore ? "disabled" : ""}>${esc(d.historyLoadingMore ? tx("peer.historyLoadingMore", "正在加载更早记录…") : tx("peer.historyLoadMore", "加载更早的往来"))}</button>
    </div>` : "";

    const footHTML = `<footer class="pm-readonly-foot">
      ${PEER_SHIELD_QUIET_SVG}
      <span>${esc(tx("peer.historyReadonlyFoot", "往来记录只读归档 · 如需跟进，请在主会话直接交代 Collie"))}</span>
    </footer>`;

    slot.innerHTML = `<div class="pm-hist-timeline" role="log" aria-label="${esc(tx("peer.historyListAria", "与 {name} 的往来记录", { name: displayName }))}">${daysHTML}${moreHTML}</div>${footHTML}`;
    slot.querySelector("#peer-hist-more")?.addEventListener("click", () => loadMorePeerHistory());

    if (peerHistoryScrollRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(peerHistoryScrollRAF);
      peerHistoryScrollRAF = 0;
    }
    const bodyEl = $("#int-modal-body");
    if (!bodyEl || scrollMode === "none") return;

    const applyScroll = () => {
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || !d.historyPeerId) return;
      if (scrollMode === "anchor" && anchorId) {
        const target = slot.querySelector(`[data-msg-id="${CSS.escape(anchorId)}"]`);
        if (target) {
          scrollPeerHistoryToEl(bodyEl, target);
          clearTimeout(peerHistoryHighlightTimer);
          peerHistoryHighlightTimer = setTimeout(() => {
            peerHistoryHighlightTimer = 0;
            if (intModalDraft === d && d.historyAnchorMsgId === anchorId) {
              d.historyAnchorMsgId = "";
              target.classList?.remove("is-anchor");
            }
          }, 2200);
          return;
        }
      }
      markProgrammaticScroll();
      bodyEl.scrollTop = 0;
    };
    if (typeof requestAnimationFrame === "function") {
      peerHistoryScrollRAF = requestAnimationFrame(() => {
        peerHistoryScrollRAF = 0;
        applyScroll();
      });
    } else {
      applyScroll();
    }
  }

  async function loadPeerHistory(peerId, opts = {}) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !peerId) return;
    const seq = ++d.historySeq;
    d.historyLoading = true;
    d.historyLoadingMore = false;
    d.historyErr = "";
    renderPeerHistory({ scrollMode: "none" });
    try {
      const qs = new URLSearchParams({ limit: "50" });
      if (opts.entryId) qs.set("entry_id", opts.entryId);
      if (opts.topicId) qs.set("topic_id", opts.topicId);
      const res = await api(`/api/super/peers/${encodeURIComponent(peerId)}/messages?${qs.toString()}`);
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || d.historySeq !== seq || d.historyPeerId !== peerId) return;
      const descList = Array.isArray(res?.messages) ? res.messages : [];
      const ascList = [...descList].reverse();
      if (res?.peer) {
        d.historyPeer = res.peer;
        if (res.peer.avatar && isSafeIdentityAvatar(res.peer.avatar)) {
          peerAvatarMap.set(res.peer.id, res.peer.avatar);
        }
      }
      d.historyMsgs = ascList;
      d.historyTotal = Number(res?.total) || ascList.length;
      d.historyHasMore = !!res?.has_more;
      d.historyNextBefore = String(res?.next_before || "");
      let anchor = String(res?.anchor_msg_id || "");
      if (!anchor && opts.entryId) {
        const hit = ascList.find((m) => m.entry_id === opts.entryId);
        if (hit) anchor = hit.msg_id;
      }
      if (!anchor && opts.topicId) {
        for (let i = ascList.length - 1; i >= 0; i--) {
          if (ascList[i].topic_id === opts.topicId) { anchor = ascList[i].msg_id; break; }
        }
      }
      d.historyAnchorMsgId = anchor;
      d.historyLoading = false;
      renderPeerHistory({ scrollMode: anchor ? "anchor" : "top" });
    } catch (err) {
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || d.historySeq !== seq || d.historyPeerId !== peerId) return;
      d.historyLoading = false;
      d.historyErr = err?.message || tx("peer.historyLoadErr", "暂时无法加载往来记录");
      renderPeerHistory({ scrollMode: "none" });
    }
  }

  async function loadMorePeerHistory() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !d.historyPeerId || !d.historyHasMore || !d.historyNextBefore || d.historyLoadingMore) return;
    const peerId = d.historyPeerId;
    const seq = d.historySeq;
    const bodyEl = $("#int-modal-body");
    const prevScrollTop = bodyEl?.scrollTop || 0;
    d.historyLoadingMore = true;
    const moreBtn = $("#peer-hist-more");
    if (moreBtn) {
      moreBtn.disabled = true;
      moreBtn.textContent = tx("peer.historyLoadingMore", "正在加载更早记录…");
    }
    try {
      const qs = new URLSearchParams({ limit: "50", before: d.historyNextBefore });
      const res = await api(`/api/super/peers/${encodeURIComponent(peerId)}/messages?${qs.toString()}`);
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || d.historySeq !== seq || d.historyPeerId !== peerId) return;
      const descList = Array.isArray(res?.messages) ? res.messages : [];
      const olderAsc = [...descList].reverse();
      const seen = new Set(d.historyMsgs.map((m) => m.msg_id));
      const uniqueOlder = olderAsc.filter((m) => m && m.msg_id && !seen.has(m.msg_id));
      d.historyMsgs = [...uniqueOlder, ...d.historyMsgs];
      d.historyTotal = Number(res?.total) || Math.max(d.historyTotal, d.historyMsgs.length);
      d.historyHasMore = !!res?.has_more;
      d.historyNextBefore = String(res?.next_before || "");
      d.historyLoadingMore = false;
      renderPeerHistory({ scrollMode: "none" });
      if (bodyEl) {
        markProgrammaticScroll();
        bodyEl.scrollTop = Math.max(0, prevScrollTop);
      }
    } catch (err) {
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || d.historySeq !== seq || d.historyPeerId !== peerId) return;
      d.historyLoadingMore = false;
      renderPeerHistory({ scrollMode: "none" });
      toast(err?.message || tx("peer.historyLoadErr", "暂时无法加载往来记录"), "attn");
    }
  }

  function enterPeerHistory(peerId, opts = {}) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !peerId) return;
    if (peerHistoryScrollRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(peerHistoryScrollRAF);
      peerHistoryScrollRAF = 0;
    }
    if (peerTabInkRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(peerTabInkRAF);
      peerTabInkRAF = 0;
    }
    const bodyEl = $("#int-modal-body");
    if (bodyEl && bodyEl.scrollTop) {
      markProgrammaticScroll();
      bodyEl.scrollTop = 0;
    }
    hidePeerPopovers({ instant: true });
    stopPeerCameraScan();
    clearTimeout(peerHistoryHighlightTimer);
    peerHistoryHighlightTimer = 0;
    if (peerPanelAnim) {
      try { peerPanelAnim.cancel(); } catch {}
      peerPanelAnim = null;
    }
    clearTimeout(d.renameBlurTimer); d.renameBlurTimer = 0; d.renamingPeerId = ""; d.renameDraft = "";
    clearTimeout(d.noteBlurTimer); d.noteBlurTimer = 0; d.noteEditingId = ""; d.noteDraft = ""; d.noteBusyId = "";
    d.historyPeerId = peerId;
    d.historyPeer = (d.data?.peers || []).find((x) => x.id === peerId) || null;
    d.historyFallbackName = opts.fallbackName || extractPeerNameFromEventText(opts.fallbackText || "");
    d.historyMsgs = [];
    d.historyTotal = 0;
    d.historyTopicCount = 0;
    d.historyHasMore = false;
    d.historyNextBefore = "";
    d.historyErr = "";
    d.historyAnchorMsgId = "";
    d.historyAnchorEntryId = opts.entryId || "";
    d.historyAnchorTopicId = opts.topicId || "";
    syncPeerModalTabs();
    syncPeerHistoryHeader();
    const histPanel = $("#peer-panel-history");
    if (histPanel && !prefersPeerReducedMotion() && typeof histPanel.animate === "function") {
      peerPanelAnim = histPanel.animate(
        [
          { opacity: 0, transform: "translate3d(6px, 0, 0)" },
          { opacity: 1, transform: "translate3d(0, 0, 0)" },
        ],
        { duration: 155, easing: "cubic-bezier(0.22, 1, 0.36, 1)" }
      );
      peerPanelAnim.onfinish = () => { peerPanelAnim = null; };
      peerPanelAnim.oncancel = () => { peerPanelAnim = null; };
    }
    loadPeerHistory(peerId, { entryId: opts.entryId || "", topicId: opts.topicId || "" });
  }

  function exitPeerHistory() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !d.historyPeerId) return;
    if (peerHistoryScrollRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(peerHistoryScrollRAF);
      peerHistoryScrollRAF = 0;
    }
    if (peerTabInkRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(peerTabInkRAF);
      peerTabInkRAF = 0;
    }
    const bodyEl = $("#int-modal-body");
    if (bodyEl && bodyEl.scrollTop) {
      markProgrammaticScroll();
      bodyEl.scrollTop = 0;
    }
    clearTimeout(peerHistoryHighlightTimer);
    peerHistoryHighlightTimer = 0;
    if (peerPanelAnim) {
      try { peerPanelAnim.cancel(); } catch {}
      peerPanelAnim = null;
    }
    d.historySeq++;
    d.historyPeerId = "";
    d.historyPeer = null;
    d.historyFallbackName = "";
    d.historyMsgs = [];
    d.historyTopicCount = 0;
    d.historyHasMore = false;
    d.historyNextBefore = "";
    d.historyLoading = false;
    d.historyLoadingMore = false;
    d.historyErr = "";
    d.historyAnchorMsgId = "";
    d.historyAnchorEntryId = "";
    d.historyAnchorTopicId = "";
    d.tab = "friends";
    syncPeerHistoryHeader();
    syncPeerModalTabs();
    patchPeerHeaderAndList();
    schedulePeerTabInk({ animate: false, preferObserver: true });
    const friendsPanel = $("#peer-panel-friends");
    if (friendsPanel && !prefersPeerReducedMotion() && typeof friendsPanel.animate === "function") {
      peerPanelAnim = friendsPanel.animate(
        [
          { opacity: 0, transform: "translate3d(-6px, 0, 0)" },
          { opacity: 1, transform: "translate3d(0, 0, 0)" },
        ],
        { duration: 155, easing: "cubic-bezier(0.22, 1, 0.36, 1)" }
      );
      peerPanelAnim.onfinish = () => { peerPanelAnim = null; };
      peerPanelAnim.oncancel = () => { peerPanelAnim = null; };
    }
    try { $("#int-modal-title")?.focus?.({ preventScroll: true }); } catch {}
  }

  async function openPeerHistoryModal(peerId, opts = {}) {
    const pid = String(peerId || "").trim();
    if (!pid) return;
    return openPeerModal("friends", { ...opts, historyPeerId: pid });
  }

  async function openPeerModal(initialTab = "auto", opts = {}) {
    if (!intModal) return;
    resetIntModalChrome();
    stopPeerModalResources();
    const directHistoryPeerId = String(opts.historyPeerId || "").trim();
    let data = peersPayload;
    if (!directHistoryPeerId && (!data || opts.refresh)) {
      try { data = await api("/api/super/peers"); peersPayload = data; } catch (err) { toast(err.message, "attn"); return; }
    }
    if (!data) {
      data = { hub_id: "", hub_name: tx("peer.myCollie", "我的 Collie"), enabled: true, addrs: [], peers: [], blocklist: [] };
    }
    const list = Array.isArray(data?.peers) ? data.peers : [];
    const hasPendingIn = list.some((x) => x.status === "pending_incoming");
    let tab;
    if (initialTab === "friends" || initialTab === "list") tab = "friends";
    else if (initialTab === "card") tab = "card";
    else if (initialTab === "add") tab = opts.sub === "gen" ? "card" : "add";
    else tab = (hasPendingIn || list.length > 0) ? "friends" : "card";

    const pasteRaw = String(opts.inviteRaw || "").trim();
    let pairName = "";
    if (pasteRaw) {
      const parsed = parsePeerInviteClient(pasteRaw, data?.hub_id);
      if (parsed?.ok && parsed.payload?.hub_name) pairName = parsed.payload.hub_name;
    }
    const wasOpen = !!intModal.open;
    if (wasOpen) {
      const bodyEl = $("#int-modal-body");
      if (bodyEl && bodyEl.scrollTop) {
        markProgrammaticScroll();
        bodyEl.scrollTop = 0;
      }
    }
    intModal.setAttribute("data-modal-kind", "peers");
    intModalKind = "peers";
    const d = {
      kind: "peers",
      data,
      _dataSig: peerDataSig(data),
      _mounted: false,
      tab, // friends | card | add
      // Correspondence history drill-down state (non-empty peerId = history view)
      historyPeerId: directHistoryPeerId,
      historyPeer: directHistoryPeerId ? (list.find((x) => x.id === directHistoryPeerId) || null) : null,
      historyFallbackName: directHistoryPeerId ? (opts.fallbackName || extractPeerNameFromEventText(opts.fallbackText || "")) : "",
      historyMsgs: [],
      historyTotal: 0,
      historyTopicCount: 0,
      historyHasMore: false,
      historyNextBefore: "",
      historyLoading: !!directHistoryPeerId,
      historyLoadingMore: false,
      historyErr: "",
      historySeq: 0,
      historyAnchorMsgId: "",
      historyAnchorEntryId: directHistoryPeerId ? (opts.entryId || "") : "",
      historyAnchorTopicId: directHistoryPeerId ? (opts.topicId || "") : "",
      // When opened from the first-run Pals enable toggle, auto-focus the
      // card name editor so the user can set a recognizable name immediately.
      focusNameOnce: !!opts.focusName,
      // Echo the hub's persisted default reception mode (CLI `peer config
      // --mode` / settings API). peerModeInfo normalizes unknown values to
      // the "advise" fallback, matching the backend default.
      genMode: peerModeInfo(data?.default_mode).id,
      defaultModeSaving: false,
      hubNameInput: data?.hub_name || "",
      editingHubName: false,
      savingHubName: false,
      // v0.3.25 one-line card bio (POST /api/super/peers/settings {bio}).
      hubBioInput: data?.hub_bio || "",
      editingHubBio: false,
      savingHubBio: false,
      bioBlurTimer: 0,
      invite: null,
      invitesByMode: {},
      inviteSeq: 0,
      inviteLoading: false,
      inviteErr: "",
      resetConfirm: false,
      pasteRaw,
      fromInviteLink: !!pasteRaw,
      pairName,
      pairMode: "advise",
      pairing: false,
      pairErr: "",
      scanning: false,
      scanNote: "",
      approveModes: {}, // peerId -> selected mode before clicking Approve
      pingState: {}, // peerId -> {busy, ok, msg}
      showAddrIds: {}, // peerId -> bool
      confirmRevokeId: "",
      busyPeerId: "",
      activeModeTarget: null, // { kind: "default" | "add" | "approve" | "peer", peerId?, triggerEl }
      activeActionPeerId: "",
      // Inline note rename for an already-added pal: the name cell itself is
      // the trigger; draft/busy state drives the per-row editor re-render.
      renamingPeerId: "",
      renameDraft: "",
      renameBusyId: "",
      renameBlurTimer: 0,
      // v0.3.25 per-peer one-line note on added rows: the faint subtext under
      // the name is itself the inline-edit trigger; saves PATCH {note}.
      noteEditingId: "",
      noteDraft: "",
      noteBusyId: "",
      noteBlurTimer: 0,
      // v0.3.25 pending-approval card: the requester name and the handshake-
      // seeded note are edited inline and STAGED here; runPeerApprove submits
      // both with the approve call (note always sent, "" = explicit clear).
      pendingDraft: {}, // peerId -> { name, note }
      pendingNameEditingId: "",
      pendingNameDraft: "",
      pendingNameBlurTimer: 0,
      pendingNoteEditingId: "",
      pendingNoteDraft: "",
      pendingNoteBlurTimer: 0,
    };
    intModalDraft = d;
    renderPeerModal();
    if (!wasOpen) intModal.showModal();
    if (!directHistoryPeerId) {
      schedulePeerTabInk({ animate: false, preferObserver: true });
    }
    // Move initial focus silently onto the dialog heading (tabindex="-1", outline:none)
    // so neither the close icon nor top tabs receive a stray focus box on open.
    if (!wasOpen && !d.focusNameOnce) {
      try { $("#int-modal-title")?.focus?.({ preventScroll: true }); } catch {}
    }
    if (directHistoryPeerId) {
      loadPeerHistory(directHistoryPeerId, { entryId: opts.entryId || "", topicId: opts.topicId || "" });
    } else if (tab === "card") {
      ensurePeerInvite(false);
    }
    // Refresh live peers data in the background in case another device changed it.
    refreshPeerModalData();
    if (d.focusNameOnce && !directHistoryPeerId) {
      // Wait for showModal's default focus settlement and the mounted card
      // controls, then open the inline name editor via its canonical trigger.
      requestAnimationFrame(() => requestAnimationFrame(() => {
        if (intModal?.open && intModalKind === "peers" && intModalDraft === d) {
          $("#peer-name-display-btn")?.click();
        }
      }));
    }
  }

  function isPeerSecureContext() {
    if (typeof window !== "undefined" && typeof window.isSecureContext === "boolean") {
      return window.isSecureContext;
    }
    const proto = String(location?.protocol || "");
    const host = String(location?.hostname || "");
    return proto === "https:" || host === "localhost" || host === "127.0.0.1" || host === "[::1]" || host === "::1";
  }

  function isPeerMobileClient() {
    try {
      if (navigator?.userAgentData && navigator.userAgentData.mobile === true) return true;
    } catch {}
    const ua = String(navigator?.userAgent || "");
    if (/iPhone|iPad|iPod|Android|HarmonyOS|OpenHarmony|Mobile/i.test(ua)) return true;
    const touchPoints = Number(navigator?.maxTouchPoints || 0);
    if (/Macintosh/i.test(ua) && touchPoints > 1) return true;
    return false;
  }

  async function startPeerCameraScan() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers") return;
    stopPeerCameraScan();
    if (!isPeerSecureContext()) {
      if (isPeerMobileClient()) {
        d.scanNote = "";
        patchPeerScanPanel();
        $("#peer-scan-capture")?.click();
      }
      return;
    }
    if (!navigator.mediaDevices?.getUserMedia) {
      d.scanNote = tx("peer.scanNoCamApi", "当前设备或浏览器未提供摄像头访问接口，请改用「识别图片」或直接粘贴邀请码。");
      patchPeerScanPanel();
      return;
    }
    if (typeof window.BarcodeDetector !== "function") {
      d.scanNote = tx("peer.scanNoDetector", "当前浏览器暂不支持原生二维码实时解码（BarcodeDetector）；请用系统相机扫描名片二维码后粘贴邀请码，或更换 Chrome/Edge。");
      patchPeerScanPanel();
      return;
    }
    let detector;
    try {
      const fmts = typeof window.BarcodeDetector.getSupportedFormats === "function"
        ? await window.BarcodeDetector.getSupportedFormats()
        : ["qr_code"];
      if (Array.isArray(fmts) && fmts.length && !fmts.includes("qr_code")) {
        d.scanNote = tx("peer.scanNoQrFormat", "当前系统不支持 qr_code 原生解码，请直接粘贴狗友发来的邀请码。");
        patchPeerScanPanel();
        return;
      }
      detector = new window.BarcodeDetector({ formats: ["qr_code"] });
    } catch {
      d.scanNote = tx("peer.scanInitErr", "原生扫码引擎初始化失败，请上传二维码图片或直接粘贴邀请码。");
      patchPeerScanPanel();
      return;
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        video: { facingMode: { ideal: "environment" } },
        audio: false,
      });
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) {
        stream.getTracks().forEach((tr) => tr.stop());
        return;
      }
      peerScanStream = stream;
      d.scanning = true;
      d.scanNote = "";
      patchPeerScanPanel();
      const video = $("#peer-scan-video");
      if (!video) { stopPeerCameraScan(); return; }
      video.srcObject = stream;
      await video.play().catch(() => {});
      let lastTick = 0;
      const loop = async (ts) => {
        if (!peerScanStream || !intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
        if (ts - lastTick >= 180 && video.readyState >= 2) {
          lastTick = ts;
          try {
            const codes = await detector.detect(video);
            for (const c of codes || []) {
              const val = String(c?.rawValue || "").trim();
              const extracted = extractPeerInviteCode(val);
              if (isCanonicalPeerInvite(extracted)) {
                stopPeerCameraScan();
                d.pasteRaw = extracted;
                d.fromInviteLink = true;
                d.scanNote = "";
                const parsed = parsePeerInviteClient(extracted, d.data?.hub_id);
                if (parsed?.ok && !d.pairName.trim() && parsed.payload?.hub_name) {
                  d.pairName = parsed.payload.hub_name;
                }
                patchPeerScanPanel();
                toast(tx("peer.scanSuccessToast", "已扫码识别狗友名片"));
                return;
              }
            }
          } catch {}
        }
        peerScanRAF = requestAnimationFrame(loop);
      };
      peerScanRAF = requestAnimationFrame(loop);
    } catch (err) {
      stopPeerCameraScan();
      const name = err?.name || "";
      if (name === "NotAllowedError" || name === "PermissionDeniedError") {
        d.scanNote = tx("peer.scanPermDenied", "未授予摄像头权限，可上传二维码截图或直接粘贴邀请码。");
      } else if (name === "NotFoundError" || name === "DevicesNotFoundError") {
        d.scanNote = tx("peer.scanNoCam", "未检测到可用摄像头，请直接粘贴狗友的邀请链接或识别图片。");
      } else {
        d.scanNote = tx("peer.scanOpenErr", "无法打开摄像头（{reason}），请识别图片或粘贴邀请码。", { reason: err?.message || name || tx("peer.scanDeviceLimited", "设备受限") });
      }
      patchPeerScanPanel();
    }
  }

  async function decodePeerQRImage(file) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !file) return;
    if (typeof window.BarcodeDetector !== "function") {
      d.scanNote = tx("peer.imgNoDetector", "当前浏览器不支持本地二维码图像识别（BarcodeDetector），请直接复制并粘贴邀请链接或邀请码。");
      patchPeerScanPanel();
      $("#peer-paste-input")?.focus();
      return;
    }
    try {
      const detector = new window.BarcodeDetector({ formats: ["qr_code"] });
      const bmp = typeof createImageBitmap === "function" ? await createImageBitmap(file) : null;
      if (!bmp) throw new Error(tx("peer.imgNoBitmap", "浏览器不支持读取图片位图"));
      try {
        const codes = await detector.detect(bmp);
        const hit = (codes || [])
          .map((c) => extractPeerInviteCode(String(c?.rawValue || "").trim()))
          .find((v) => isCanonicalPeerInvite(v));
        if (!hit) {
          d.scanNote = tx("peer.imgNoQr", "未在图片中识别到有效的 Collie 名片二维码，请确认图片清晰或直接粘贴分享链接。");
          patchPeerScanPanel();
          return;
        }
        d.pasteRaw = hit;
        d.fromInviteLink = true;
        d.scanNote = "";
        const parsed = parsePeerInviteClient(hit, d.data?.hub_id);
        if (parsed?.ok && !d.pairName.trim() && parsed.payload?.hub_name) {
          d.pairName = parsed.payload.hub_name;
        }
        patchPeerScanPanel();
        toast(tx("peer.imgSuccessToast", "已从图片识别狗友名片"));
      } finally {
        bmp.close?.();
      }
    } catch (err) {
      d.scanNote = tx("peer.imgErr", "图片识别失败（{reason}），请直接粘贴邀请码。", { reason: err?.message || tx("peer.imgUnsupported", "不支持该格式") });
      patchPeerScanPanel();
    }
  }

  // ─── Custom Collie Minimal Popover Menus (Viewport-Aware + Full-Width Trigger Sync) ───
  const supportsPeerNativeAnchor = () =>
    typeof CSS !== "undefined" &&
    typeof CSS.supports === "function" &&
    CSS.supports("position-area: block-end") &&
    CSS.supports("width: anchor-size(width)");

  const supportsFocusGroup = () =>
    typeof HTMLElement !== "undefined" && "focusGroup" in HTMLElement.prototype;

  function positionPeerPopoverFallback(pop, triggerEl, matchWidth, alignStart) {
    if (!pop || !triggerEl) return;
    const tr = triggerEl.getBoundingClientRect();
    const vw = window.innerWidth || 1280;
    const vh = window.innerHeight || 860;
    const margin = 10;
    const gap = 5;
    if (matchWidth) {
      const w = Math.min(Math.round(tr.width), vw - margin * 2);
      pop.style.width = `${w}px`;
      pop.style.minWidth = `${w}px`;
      pop.style.maxWidth = `${w}px`;
    } else {
      pop.style.removeProperty("width");
      pop.style.removeProperty("min-width");
      pop.style.removeProperty("max-width");
    }
    const pr = pop.getBoundingClientRect();
    const pw = pr.width || (matchWidth ? tr.width : (pop.classList.contains("is-narrow") ? 180 : 272));
    const ph = pr.height || 180;
    let left = (matchWidth || alignStart) ? tr.left : (tr.right - pw);
    left = Math.max(margin, Math.min(left, vw - pw - margin));
    let top = tr.bottom + gap;
    if (top + ph > vh - margin && tr.top - gap - ph >= margin) {
      top = tr.top - ph - gap;
    }
    top = Math.max(margin, Math.min(top, vh - ph - margin));
    pop.style.left = `${Math.round(left)}px`;
    pop.style.top = `${Math.round(top)}px`;
  }

  function clearPeerPopoverInlinePos(pop) {
    if (!pop) return;
    for (const k of ["left", "top", "width", "min-width", "max-width"]) {
      try { pop.style.removeProperty(k); } catch {}
    }
  }

  function isPeerTriggerFullWidth(triggerEl) {
    if (!triggerEl) return false;
    const parent = triggerEl.parentElement;
    const tw = triggerEl.offsetWidth || triggerEl.getBoundingClientRect?.().width || 0;
    const pw = parent ? (parent.clientWidth || parent.getBoundingClientRect?.().width || 0) : 0;
    if (tw >= 230 && pw > 0 && tw >= pw - 28) return true;
    if ((window.innerWidth || 1280) <= 600 && !triggerEl.classList?.contains("is-quiet") && tw >= 220) return true;
    return false;
  }

  function openPeerPopover(pop, triggerEl, { fromPointer = false } = {}) {
    if (!pop || !triggerEl) return;
    // Clear any prior instant-hide flag and hand positioning back to the normal path.
    pop.classList?.remove("is-instant-hide");
    // A rapid reopen may race the previous close-fade pin; hand positioning
    // back to the normal anchor/fallback path.
    releasePopoverClosePin(pop);
    // Close any other open peer popover first.
    for (const id of ["#peer-mode-popover", "#peer-action-popover"]) {
      const other = $(id);
      if (other && other !== pop && isPeerPopOpen(other)) {
        try { other.hidePopover(); } catch {}
      }
    }
    clearPeerPopAnchor();

    const isNarrow = pop.classList.contains("is-narrow");
    const matchWidth = !isNarrow && isPeerTriggerFullWidth(triggerEl);
    let alignStart = false;
    if (!matchWidth && !isNarrow && intModal) {
      const tr = triggerEl.getBoundingClientRect();
      const mr = intModal.getBoundingClientRect();
      if (mr.width > 0 && (tr.left + tr.width / 2) < (mr.left + mr.width / 2)) {
        alignStart = true;
      }
    }
    pop.classList.toggle("is-match-width", matchWidth);
    pop.classList.toggle("is-align-start", alignStart);

    try { triggerEl.style.setProperty("anchor-name", "--pm-anchor"); } catch {}
    triggerEl.setAttribute("aria-expanded", "true");
    peerPopAnchorEl = triggerEl;
    peerPopOpenMeta = { pop, trigger: triggerEl, fromPointer };

    try { pop.showPopover({ source: triggerEl }); }
    catch { try { pop.showPopover(); } catch {} }

    if (supportsPeerNativeAnchor()) {
      clearPeerPopoverInlinePos(pop);
    } else {
      positionPeerPopoverFallback(pop, triggerEl, matchWidth, alignStart);
    }

    const captureOpenRect = () => {
      if (!isPeerPopOpen(pop)) return;
      try {
        const r = pop.getBoundingClientRect();
        if (r && r.width > 0 && r.height > 0 && (r.left > 1 || r.top > 1)) {
          pop._lastOpenRect = { left: r.left, top: r.top, width: r.width, height: r.height };
        }
      } catch {}
    };
    captureOpenRect();
    requestAnimationFrame(captureOpenRect);

    if (!fromPointer) {
      const first = pop.querySelector(".pm-pop-item.is-selected, button:not(:disabled)");
      first?.focus({ preventScroll: true });
    }
  }

  let peerPopGlobalBound = false;
  function bindPeerPopoverGlobals() {
    if (peerPopGlobalBound) return;
    peerPopGlobalBound = true;
    for (const id of ["#peer-mode-popover", "#peer-action-popover"]) {
      const pop = $(id);
      if (!pop) continue;
      // beforetoggle fires synchronously while :popover-open and the CSS anchor
      // are still live (even on native light-dismiss clicks), so pinning here
      // captures the true open spot before the exit fade begins.
      pop.addEventListener("beforetoggle", (ev) => {
        if (ev.newState === "closed" && !pop._skipClosePin) {
          pinPopoverForClose(pop);
        }
      });
      pop.addEventListener("toggle", (ev) => {
        if (ev.newState !== "closed") return;
        // Freeze the closing menu at its open spot BEFORE the anchor name is
        // torn down below; otherwise the exit fade plays out at (0,0).
        if (!pop._skipClosePin) pinPopoverForClose(pop);
        const meta = peerPopOpenMeta;
        if (meta.pop !== pop) return;
        const trig = meta.trigger;
        const fromPointer = meta.fromPointer;
        clearPeerPopAnchor();
        peerPopOpenMeta = { pop: null, trigger: null, fromPointer: false };
        if (trig && trig.isConnected && intModal?.open && intModalKind === "peers") {
          const focusInside = pop.contains(document.activeElement);
          if (focusInside || !fromPointer) {
            try { trig.focus(fromPointer ? { preventScroll: true, focusVisible: false } : { preventScroll: true }); }
            catch { try { trig.focus(); } catch {} }
          }
        }
      });
      pop.addEventListener("keydown", (ev) => {
        if (ev.key === "Escape") {
          ev.preventDefault();
          ev.stopPropagation();
          const trig = peerPopOpenMeta.trigger;
          try { pop.hidePopover(); } catch {}
          if (trig?.isConnected) {
            try { trig.focus({ preventScroll: true }); } catch {}
          }
          return;
        }
        if (ev.key === "Tab") {
          try { pop.hidePopover(); } catch {}
          return;
        }
        if (!supportsFocusGroup() && ["ArrowDown", "ArrowUp", "Home", "End"].includes(ev.key)) {
          const items = [...pop.querySelectorAll(".pm-pop-list > button:not(:disabled)")];
          if (!items.length) return;
          const cur = items.indexOf(document.activeElement);
          const next = ev.key === "Home" ? 0
            : ev.key === "End" ? items.length - 1
            : cur < 0 ? 0
            : (cur + (ev.key === "ArrowUp" ? -1 : 1) + items.length) % items.length;
          ev.preventDefault();
          ev.stopImmediatePropagation();
          items[next]?.focus({ preventScroll: true });
        }
      });
    }
  }

  function populatePeerModePopover(tgt) {
    const d = intModalDraft;
    const pop = $("#peer-mode-popover");
    if (!d || !pop || !tgt) return;
    let cur = d.genMode || "advise";
    if (tgt.kind === "add") cur = d.pairMode || "advise";
    else if (tgt.kind === "approve") {
      const p = (d.data?.peers || []).find((x) => x.id === tgt.peerId);
      cur = d.approveModes[tgt.peerId] || p?.mode || "advise";
    } else if (tgt.kind === "peer") {
      const p = (d.data?.peers || []).find((x) => x.id === tgt.peerId);
      cur = p?.mode || "advise";
    }
    const roleMenu = supportsFocusGroup() ? "" : ' role="menu"';
    const roleItem = supportsFocusGroup() ? "" : ' role="menuitemradio"';
    pop.innerHTML = `<div class="pm-pop-list" focusgroup="menu nomemory"${roleMenu}>${getPeerModes().map((m) => `
      <button type="button" class="pm-pop-item${m.id === cur ? " is-selected" : ""}"${roleItem} aria-checked="${m.id === cur}" data-pm-pick-mode="${m.id}">
        <div class="pm-pop-item-body">
          <div class="pm-pop-item-title">
            <span>${esc(m.label)}</span>
            ${m.rec ? `<span class="pm-pop-rec">${esc(m.rec)}</span>` : ""}
          </div>
          <div class="pm-pop-item-desc">${esc(m.desc)}</div>
        </div>
        <svg class="pm-pop-check" viewBox="0 0 24 24" aria-hidden="true"><path d="M5 13l4 4L19 7"/></svg>
      </button>`).join("")}</div>`;

    pop.querySelectorAll("[data-pm-pick-mode]").forEach((item) => {
      item.addEventListener("click", async () => {
        const next = item.dataset.pmPickMode;
        const fromPointer = item._ptr || false;
        peerPopOpenMeta.fromPointer = fromPointer;
        try { pop.hidePopover(); } catch {}
        if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;

        if (tgt.kind === "default") {
          if (d.genMode === next || d.defaultModeSaving) return;
          const prevMode = d.genMode || "advise";
          d.defaultModeSaving = true;
          // Optimistic echo so the label and popover selection move at once.
          d.genMode = next;
          patchPeerQRCard();
          try {
            // Persist the default mode through the settings contract (same
            // endpoint `collie peer config --mode` uses), then refresh the
            // card. The invite call itself no longer carries a mode.
            const res = await api("/api/super/peers/settings", { method: "POST", body: { default_mode: next } });
            const savedMode = peerModeInfo(res?.default_mode || next).id;
            d.genMode = savedMode;
            if (d.data) d.data.default_mode = savedMode;
            // The settings response omits the peer list; re-fetch the full
            // payload so signature/list stay aligned with server truth.
            const pr = await api("/api/super/peers").catch(() => null);
            if (pr && intModal?.open && intModalKind === "peers" && intModalDraft === d) {
              peersPayload = pr;
              d.data = pr;
              d.genMode = peerModeInfo(pr?.default_mode || savedMode).id;
            }
            d._dataSig = peerDataSig(d.data);
            const cardOk = await ensurePeerInvite(false);
            if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
            if (!cardOk) {
              // The mode is persisted, but the card/QR refresh failed: say so
              // explicitly instead of claiming the whole switch succeeded.
              toast(tx("peer.defaultModeCardRefreshFailed", "默认模式已保存，但名片刷新失败，请点名片上的重试"), "attn");
            } else {
              toast(tx("peer.defaultModeSaved", "默认接待方式已设为「{mode}」", { mode: peerModeInfo(d.genMode).short }));
            }
          } catch (err) {
            if (intModalDraft === d) {
              // Persistence failed: roll the optimistic selection back and
              // surface the real error — never show the success toast.
              d.genMode = prevMode;
              if (d.data) d.data.default_mode = prevMode;
              d._dataSig = peerDataSig(d.data);
              patchPeerQRCard();
            }
            toast(err?.message || tx("peer.defaultModeSaveFailed", "默认接待方式保存失败，请稍后重试"), "attn");
          } finally {
            d.defaultModeSaving = false;
          }
        } else if (tgt.kind === "add") {
          d.pairMode = next;
          patchPeerScanPanel();
        } else if (tgt.kind === "approve") {
          d.approveModes[tgt.peerId] = next;
          patchPeerHeaderAndList();
        } else if (tgt.kind === "peer") {
          const p = (d.data?.peers || []).find((x) => x.id === tgt.peerId);
          if (!p || p.mode === next) return;
          d.busyPeerId = p.id;
          patchPeerHeaderAndList();
          try {
            await api(`/api/super/peers/${encodeURIComponent(p.id)}`, { method: "PATCH", body: { mode: next } });
            const pr = await api("/api/super/peers");
            peersPayload = pr;
            if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
            d.data = pr;
            d._dataSig = peerDataSig(pr);
            d.busyPeerId = "";
            patchPeerHeaderAndList();
            toast(tx("peer.peerModeSaved", "已调整「{name}」为{mode}", { name: p.name, mode: peerModeInfo(next).short }));
            if (view === "auto" && autoTab === "integrations") loadAuto();
          } catch (err) {
            if (intModalDraft === d) {
              d.busyPeerId = "";
              patchPeerHeaderAndList();
            }
            toast(err.message, "attn");
          }
        }
      });
      item.addEventListener("pointerdown", () => { item._ptr = true; });
    });
  }

  async function togglePeerPause(pid, pause) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || intModalDraft !== d) return;
    const nextStatus = pause ? "paused" : "active";
    d.busyPeerId = pid;
    patchPeerHeaderAndList();
    try {
      await api(`/api/super/peers/${encodeURIComponent(pid)}`, { method: "PATCH", body: { status: nextStatus } });
      const pr = await api("/api/super/peers");
      peersPayload = pr;
      if (intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      d.busyPeerId = "";
      patchPeerHeaderAndList();
      toast(nextStatus === "paused" ? tx("peer.pausedPeerToast", "已暂停接收该狗友来信") : tx("peer.resumedPeerToast", "已恢复接收该狗友来信"));
      if (view === "auto" && autoTab === "integrations") loadAuto();
    } catch (err) {
      if (intModalDraft === d) { d.busyPeerId = ""; patchPeerHeaderAndList(); }
      toast(err.message, "attn");
    }
  }

  function populatePeerActionPopover(peerId) {
    const d = intModalDraft;
    const pop = $("#peer-action-popover");
    const p = (d?.data?.peers || []).find((x) => x.id === peerId);
    if (!d || !pop || !p) return;
    const showAddr = !!d.showAddrIds[p.id];
    const pingBusy = !!d.pingState[p.id]?.busy;
    const isPaused = p.status === "paused";
    const isRevoked = p.status === "revoked_by_peer";
    const roleMenu = supportsFocusGroup() ? "" : ' role="menu"';
    const roleItem = supportsFocusGroup() ? "" : ' role="menuitem"';
    pop.innerHTML = `<div class="pm-pop-list" focusgroup="menu nomemory"${roleMenu}>
      <button type="button" class="pm-pop-act"${roleItem} data-pm-act="history">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H8l-5 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/></svg>
        <span>${esc(tx("peer.historyMenu", "查看往来"))}</span>
      </button>
      <button type="button" class="pm-pop-act"${roleItem} data-pm-act="note">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 6h16M4 12h10M4 18h7"/></svg>
        <span>${esc(tx("peer.noteMenu", "修改备注"))}</span>
      </button>
      <button type="button" class="pm-pop-act"${roleItem} data-pm-act="rename">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>
        <span>${esc(tx("peer.renameMenu", "修改备注名"))}</span>
      </button>
      ${!isRevoked ? `<button type="button" class="pm-pop-act"${roleItem} data-pm-act="ping" ${pingBusy ? "disabled" : ""}>
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12.55a11 11 0 0 1 14 0M8.5 16.05a6 6 0 0 1 7 0"/><circle cx="12" cy="19.5" r=".8" fill="currentColor" stroke="none"/></svg>
        <span>${esc(pingBusy ? tx("peer.pingBusy", "探测中…") : tx("peer.pingBtn", "测试连通"))}</span>
      </button>` : ""}
      <button type="button" class="pm-pop-act"${roleItem} data-pm-act="addr">
        <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 16v-4M12 8h.01"/></svg>
        <span>${esc(showAddr ? tx("peer.hideAddr", "隐藏连接详情") : tx("peer.showAddr", "查看连接详情"))}</span>
      </button>
      <hr class="pm-pop-div">
      ${!isRevoked ? `<button type="button" class="pm-pop-act"${roleItem} data-pm-act="toggle-pause">
        <svg viewBox="0 0 24 24" aria-hidden="true">${isPaused
          ? '<polygon points="6 4 20 12 6 20 6 4"/>'
          : '<rect x="6" y="5" width="4" height="14" rx="1"/><rect x="14" y="5" width="4" height="14" rx="1"/>'}</svg>
        <span>${esc(isPaused ? tx("peer.resumeRecv", "恢复接收") : tx("peer.pauseMenu", "停用接收"))}</span>
      </button>` : ""}
      <button type="button" class="pm-pop-act is-danger"${roleItem} data-pm-act="revoke">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 6h18M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2M6 6l1 14a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-14"/></svg>
        <span>${esc(tx("peer.removeBlock", "移除 / 拉黑"))}</span>
      </button>
    </div>`;

    pop.querySelectorAll("[data-pm-act]").forEach((btn) => {
      btn.addEventListener("pointerdown", () => { btn._ptr = true; });
      btn.addEventListener("click", async () => {
        const act = btn.dataset.pmAct;
        peerPopOpenMeta.fromPointer = !!btn._ptr;
        try { pop.hidePopover(); } catch {}
        if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
        if (act === "history") {
          enterPeerHistory(p.id);
          return;
        }
        if (act === "ping") {
          d.pingState[p.id] = { busy: true, ok: false, msg: tx("peer.pingBusy", "探测中…") };
          patchPeerHeaderAndList();
          try {
            const res = await api(`/api/super/peers/${encodeURIComponent(p.id)}/ping`, { method: "POST" });
            const latTxt = Number(res.latency_ms) > 0 ? `${res.latency_ms}ms` : "<1ms";
            const okMsg = res.link_mode === "pull_server"
              ? (Number(res.outbox_pending) > 0
                  ? tx("peer.pingOnlinePending", "在线 · 暂存 {n} 条", { n: Number(res.outbox_pending) })
                  : tx("peer.pingOnline", "在线"))
              : tx("peer.pingOk", "已连通 · {lat}{paused}", { lat: latTxt, paused: res.paused ? tx("peer.pingRemotePaused", "（对方暂停）") : "" });
            d.pingState[p.id] = res.ok
              ? { busy: false, ok: true, msg: okMsg }
              : { busy: false, ok: false, msg: res.error || tx("peer.pingFailed", "连接失败") };
            if (res.ok || res.link_mode === "pull_server" || res.degraded || res.status === "revoked_by_peer") {
              const pr = await api("/api/super/peers").catch(() => null);
              if (pr && intModalDraft === d) { peersPayload = pr; d.data = pr; d._dataSig = peerDataSig(pr); }
              if (view === "auto" && autoTab === "integrations") loadAuto();
            }
            if (intModalDraft === d) patchPeerHeaderAndList();
          } catch (err) {
            if (intModalDraft === d) {
              d.pingState[p.id] = { busy: false, ok: false, msg: err.message };
              patchPeerHeaderAndList();
            }
          }
        } else if (act === "note") {
          startPeerNote(p.id);
        } else if (act === "rename") {
          startPeerRename(p.id);
        } else if (act === "addr") {
          d.showAddrIds[p.id] = !d.showAddrIds[p.id];
          patchPeerHeaderAndList();
        } else if (act === "toggle-pause") {
          togglePeerPause(p.id, !isPaused);
        } else if (act === "revoke") {
          d.confirmRevokeId = d.confirmRevokeId === p.id ? "" : p.id;
          patchPeerHeaderAndList();
        }
      });
    });
  }

  function bindPeerPopoverTrigger(triggerEl, popId, onBeforeOpen) {
    if (!triggerEl) return;
    let wasOpenOnDown = false;
    triggerEl.addEventListener("pointerdown", () => {
      const pop = $(popId);
      wasOpenOnDown = isPeerPopOpen(pop) && peerPopAnchorEl === triggerEl;
    });
    triggerEl.addEventListener("click", (ev) => {
      ev.preventDefault();
      const pop = $(popId);
      if (!pop) return;
      if (wasOpenOnDown || (isPeerPopOpen(pop) && peerPopAnchorEl === triggerEl)) {
        wasOpenOnDown = false;
        try { pop.hidePopover(); } catch {}
        return;
      }
      wasOpenOnDown = false;
      const fromPointer = ev.detail !== 0;
      onBeforeOpen();
      openPeerPopover(pop, triggerEl, { fromPointer });
    });
    triggerEl.addEventListener("keydown", (ev) => {
      if (ev.key !== "ArrowDown") return;
      ev.preventDefault();
      const pop = $(popId);
      if (!pop) return;
      onBeforeOpen();
      openPeerPopover(pop, triggerEl, { fromPointer: false });
    });
  }

  const PEER_TAB_ORDER = ["friends", "card", "add"];
  function prefersPeerReducedMotion() {
    try { return !!window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches; } catch { return false; }
  }
  function syncPeerTabInk({ animate = false } = {}) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal || !intModal.open || d.historyPeerId) return;
    const tabsEl = $("#int-modal-tabs");
    const inkEl = $("#peer-tab-ink");
    const activeBtn = $(`#peer-tab-${d.tab}`);
    if (!tabsEl || tabsEl.hidden || !inkEl || !activeBtn) return;
    const x = activeBtn.offsetLeft || 0;
    const w = activeBtn.offsetWidth || 0;
    if (!w) return;
    d._tabInkSyncedSeq = d._tabInkReqSeq || 0;
    if (!animate || prefersPeerReducedMotion()) {
      tabsEl.classList?.remove("is-ink-anim");
      inkEl.style.transform = `translate3d(${x}px, 0, 0) scaleX(${w})`;
      tabsEl.classList?.add("has-ink");
      requestAnimationFrame(() => requestAnimationFrame(() => {
        if (tabsEl.classList?.contains("has-ink")) {
          tabsEl.classList.add("is-ink-anim");
        }
      }));
      return;
    }
    tabsEl.classList?.add("has-ink", "is-ink-anim");
    inkEl.style.transform = `translate3d(${x}px, 0, 0) scaleX(${w})`;
  }
  function schedulePeerTabInk({ animate = false, preferObserver = false } = {}) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal || !intModal.open || d.historyPeerId) return;
    const req = (d._tabInkReqSeq = (d._tabInkReqSeq || 0) + 1);
    if (peerTabInkRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(peerTabInkRAF);
      peerTabInkRAF = 0;
    }
    const commit = () => {
      peerTabInkRAF = 0;
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || d.historyPeerId) return;
      if (d._tabInkSyncedSeq === req) return;
      syncPeerTabInk({ animate });
    };
    if (typeof requestAnimationFrame !== "function") {
      commit();
      return;
    }
    if (preferObserver) {
      // ResizeObserver fires after layout and before paint on the current frame with
      // zero forced layout; fall back on the next frame only if box size did not change.
      peerTabInkRAF = requestAnimationFrame(() => {
        peerTabInkRAF = 0;
        if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || d.historyPeerId) return;
        if (d._tabInkSyncedSeq === req) return;
        peerTabInkRAF = requestAnimationFrame(commit);
      });
    } else {
      peerTabInkRAF = requestAnimationFrame(commit);
    }
  }

  function syncPeerModalTabs() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal) return;
    const inHist = !!d.historyPeerId;
    const tabsEl = $("#int-modal-tabs");
    if (tabsEl) tabsEl.hidden = inHist;
    for (const [id, key] of [
      ["#peer-tab-friends", "friends"],
      ["#peer-tab-card", "card"],
      ["#peer-tab-add", "add"],
    ]) {
      const el = $(id);
      if (!el) continue;
      const on = !inHist && d.tab === key;
      el.setAttribute("aria-selected", String(on));
      el.tabIndex = on ? 0 : -1;
      el.toggleAttribute?.("focusgroupstart", on);
    }
    const pFriends = $("#peer-panel-friends");
    const pCard = $("#peer-panel-card");
    const pAdd = $("#peer-panel-add");
    const pHist = $("#peer-panel-history");
    if (pFriends) pFriends.hidden = inHist || d.tab !== "friends";
    if (pCard) pCard.hidden = inHist || d.tab !== "card";
    if (pAdd) pAdd.hidden = inHist || d.tab !== "add";
    if (pHist) pHist.hidden = !inHist;
  }

  function isPeerLoopbackAddr(raw) {
    const s = String(raw || "").trim();
    if (!s) return true;
    try {
      const u = new URL(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(s) ? s : `http://${s}`);
      const h = u.hostname.replace(/^\[|\]$/g, "").toLowerCase();
      return h === "localhost" || h === "::1" || h === "0:0:0:0:0:0:0:1" || /^127\./.test(h);
    } catch {
      return false;
    }
  }

  function patchPeerQRCard() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal) return;
    const data = d.data || { hub_id: "", hub_name: tx("peer.myCollie", "我的 Collie"), addrs: [] };
    const inv = d.invite;
    const plate = $("#peer-qr-plate");
    const qrTarget = peerInviteJoinURL(inv) || inv?.invite_code || "";
    const qrSrc = qrTarget ? `/api/qr?text=${encodeURIComponent(qrTarget)}` : "";

    if (plate) {
      if (inv && qrSrc) {
        plate.classList.toggle("is-pulse", !!d.inviteLoading);
        let imgEl = $("#peer-qr-img", plate);
        if (!imgEl) {
          plate.innerHTML = `<img id="peer-qr-img" width="108" height="108" alt="${esc(tx("peer.qrImgAlt", "Collie 名片二维码"))}" src="${qrSrc}">`;
        } else if (imgEl.getAttribute("src") !== qrSrc) {
          imgEl.setAttribute("src", qrSrc);
        }
      } else {
        plate.classList.remove("is-pulse");
        if (d.inviteLoading) {
          plate.innerHTML = `<span class="int-spinner" aria-label="${esc(tx("peer.qrLoadingAria", "正在加载二维码"))}"></span>`;
        } else {
          plate.innerHTML = `<div class="pm-qr-fallback"><span>${esc(d.inviteErr ? tx("common.loadFailed", "加载失败") : tx("peer.qrWaiting", "等待加载"))}</span><button type="button" class="btn xs" id="peer-invite-retry">${esc(tx("common.retry", "重试"))}</button></div>`;
          $("#peer-invite-retry", plate)?.addEventListener("click", () => ensurePeerInvite(false));
        }
      }
    }

    const displayName = inv?.hub_name || data.hub_name || d.hubNameInput || tx("peer.myCollie", "我的 Collie");
    setText($("#peer-hub-name-text"), displayName);
    if (!d.editingHubName) {
      const inp = $("#peer-hub-name");
      if (inp && inp.value !== displayName) inp.value = displayName;
    }

    // The card bio's source of truth is the peers payload (GET
    // /api/super/peers, the same persisted kv the settings POST writes).
    // The invite echo carries the same bio for the handshake but can be one
    // refetch stale right after a save (ensurePeerInvite patches the card
    // before the new invite lands). Prefer data and use nullish checks so an
    // explicit "" (bio cleared) is respected instead of falling through to the
    // stale invite's non-empty bio and reverting the just-saved display.
    const displayBio = String(
      data.hub_bio != null ? data.hub_bio
        : (inv?.hub_bio != null ? inv.hub_bio : (d.hubBioInput || ""))
    );
    syncPeerBioDisplay(d.editingHubBio ? (d.hubBioInput || displayBio) : displayBio);
    if (!d.editingHubBio) {
      d.hubBioInput = displayBio;
      const bioInp = $("#peer-bio-input");
      if (bioInp && bioInp.value !== displayBio) bioInp.value = displayBio;
    }

    const addrsList = (inv?.addrs?.length ? inv.addrs : data.addrs) || [];
    const hasCardAddrsLoaded = !!(inv || Array.isArray(data.addrs));
    const loopbackOnlyHint = !d.inviteErr && !d.inviteLoading && hasCardAddrsLoaded && !addrsList.some((a) => !isPeerLoopbackAddr(a))
      ? tx("peer.cardLoopbackHint", "当前设备暂无法被直接连入，请切到「添加狗友」扫码或粘贴对方名片")
      : "";

    const errEl = $("#peer-card-err");
    if (errEl) {
      const cardNotice = d.inviteErr || loopbackOnlyHint;
      errEl.hidden = !cardNotice;
      errEl.classList.toggle("is-hint", !d.inviteErr && !!loopbackOnlyHint);
      setText(errEl, cardNotice);
    }

    const copyBtn = $("#peer-copy-invite");
    if (copyBtn) copyBtn.disabled = !inv?.invite_code;

    setText($("#peer-default-mode-label"), peerModeInfo(d.genMode).label);

    const addrsText = addrsList.length ? addrsList.map((a) => String(a).replace(/^https?:\/\//, "")).join(" · ") : "-";
    const addrsEl = $("#peer-adv-addrs");
    if (addrsEl) {
      setText(addrsEl, addrsText);
      addrsEl.title = addrsList.join(" · ");
    }
    const codeEl = $("#peer-adv-code");
    if (codeEl) {
      setText(codeEl, inv?.invite_code || (d.inviteLoading ? tx("common.loading", "加载中…") : "-"));
      codeEl.title = inv?.invite_code || "";
    }
    setText($("#peer-adv-hub-id"), inv?.hub_id || data.hub_id || "-");

    const resetAsk = $("#peer-reset-ask");
    const resetDo = $("#peer-reset-do");
    const resetConfirm = $("#peer-reset-confirm");
    if (resetAsk) resetAsk.disabled = !!d.inviteLoading;
    if (resetDo) resetDo.disabled = !!d.inviteLoading;
    if (resetConfirm) resetConfirm.hidden = !d.resetConfirm;
  }

  function patchPeerScanPanel() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal) return;
    const data = d.data || { hub_id: "" };
    const secureCtx = isPeerSecureContext();
    const mobileClient = isPeerMobileClient();
    const scanBtn = $("#peer-scan-toggle");
    if (scanBtn) {
      scanBtn.hidden = !secureCtx && !mobileClient;
      scanBtn.title = (!secureCtx && mobileClient) ? tx("peer.scanPhotoTitle", "拍照识别二维码") : "";
    }
    setText($("#peer-scan-toggle-lbl"), d.scanning ? tx("peer.scanStop", "停止扫码") : tx("peer.scanStart", "扫码"));
    const stageSlot = $("#peer-scan-stage-slot");
    if (stageSlot) {
      if (d.scanning) {
        if (!$("#peer-scan-video", stageSlot)) {
          stageSlot.innerHTML = `<div class="pm-scan-stage">
            <video id="peer-scan-video" autoplay playsinline muted></video>
            <div class="pm-scan-reticle" aria-hidden="true"></div>
            <div class="pm-scan-bar">
              <span>${esc(tx("peer.scanAimHint", "将镜头对准狗友的名片二维码"))}</span>
              <button type="button" id="peer-scan-stop-inline">${esc(tx("peer.scanStopBtn", "停止"))}</button>
            </div>
          </div>`;
          $("#peer-scan-stop-inline", stageSlot)?.addEventListener("click", () => {
            stopPeerCameraScan();
            patchPeerScanPanel();
          });
        }
        stageSlot.hidden = false;
      } else {
        stageSlot.hidden = true;
        if (stageSlot.innerHTML) stageSlot.innerHTML = "";
      }
    }
    const noteSlot = $("#peer-scan-note-slot");
    if (noteSlot) {
      noteSlot.hidden = !d.scanNote;
      setText(noteSlot, d.scanNote || "");
    }
    const pasteEl = $("#peer-paste-input");
    if (pasteEl) {
      if (pasteEl.value !== d.pasteRaw) pasteEl.value = d.pasteRaw;
      pasteEl.classList.toggle("has-code", String(d.pasteRaw || "").trim().length > 0);
    }
    const nameEl = $("#peer-pair-name");
    if (nameEl && nameEl.value !== d.pairName) nameEl.value = d.pairName;
    setText($("#peer-add-mode-label"), peerModeInfo(d.pairMode).label);

    const parsed = parsePeerInviteClient(d.pasteRaw, data.hub_id);
    const compactConfirmed = !!(parsed?.ok && !d.scanning);
    const inputWrap = $("#peer-add-input-wrap");
    if (inputWrap) inputWrap.hidden = compactConfirmed;

    const parsedSlot = $("#peer-scan-parsed-slot");
    if (parsedSlot) {
      if (!parsed) {
        parsedSlot.hidden = true;
        parsedSlot.classList.remove("is-err");
        parsedSlot.innerHTML = "";
      } else if (parsed.ok) {
        parsedSlot.hidden = false;
        parsedSlot.classList.remove("is-err");
        parsedSlot.innerHTML = `
          <div class="pm-parsed-left">
            <span class="pm-sdot ok" aria-hidden="true"></span>
            <div>
              <div class="pm-parsed-title">${esc(tx("peer.parsedTitle", "已识别「{name}」的名片", { name: parsed.payload.hub_name || parsed.payload.hub_id }))}</div>
              <div class="pm-parsed-sub">${esc(tx("peer.parsedSub", "点下方按钮即可向对方发送狗友申请"))}</div>
            </div>
          </div>
          <button type="button" class="pm-text-act" id="peer-clear-parsed-btn">${esc(tx("peer.parsedChange", "更换 / 扫码"))}</button>`;
        $("#peer-clear-parsed-btn", parsedSlot)?.addEventListener("click", () => {
          d.pasteRaw = "";
          d.pairName = "";
          d.fromInviteLink = false;
          d.pairErr = "";
          d.scanNote = "";
          patchPeerScanPanel();
          $("#peer-paste-input")?.focus();
        });
      } else {
        parsedSlot.hidden = false;
        parsedSlot.classList.add("is-err");
        parsedSlot.innerHTML = `
          <div class="pm-parsed-left">
            <span class="pm-sdot attn" aria-hidden="true"></span>
            <div class="pm-parsed-sub">${esc(parsed.error)}</div>
          </div>`;
      }
    }
    const errSlot = $("#peer-pair-err-slot");
    if (errSlot) {
      errSlot.hidden = !d.pairErr;
      errSlot.innerHTML = d.pairErr
        ? `<div class="pm-parsed-left"><span class="pm-sdot attn" aria-hidden="true"></span><div class="pm-parsed-sub">${esc(d.pairErr)}</div></div>`
        : "";
    }
    const submitBtn = $("#peer-pair-submit");
    if (submitBtn) {
      submitBtn.disabled = !(!d.pairing && !!parsed?.ok);
      setText(submitBtn, d.pairing ? tx("peer.sendReqBusy", "正在发送申请…") : tx("peer.sendReqBtn", "发送狗友申请"));
    }
  }

  // Pencil glyph for the inline rename trigger (also reused by the action
  // popover item).
  const PEER_RENAME_PENCIL_SVG = `<svg class="pm-rename-pencil" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>`;
  // Same quiet pencil glyph for the one-line note / bio cells; the CSS hides
  // it until hover / focus / coarse pointers so faint subtext stays clean.
  const PEER_NOTE_PENCIL_SVG = `<svg class="pm-note-pencil" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>`;
  const PEER_BIO_PENCIL_SVG = `<svg class="pm-bio-pencil" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>`;

  // Name cell for a known pal: the name itself is a quiet inline-rename
  // trigger by default (pencil appears on hover / focus / coarse pointers),
  // and swaps to an inline input while renaming. Pending incoming cards keep
  // the static requester name — naming happens through the Approve flow.
  function peerNameCellHTML(p, d) {
    const pid = esc(p.id);
    if (d.renamingPeerId === p.id) {
      const draft = d.renameDraft != null ? d.renameDraft : (p.name || "");
      return `<form class="pm-rename-form" data-peer-rename-form="${pid}">
        <input type="text" class="pm-rename-input" data-peer-rename-input="${pid}" maxlength="40" autocomplete="off" spellcheck="false" aria-label="${esc(tx("peer.renameInputAria", "狗友备注名"))}" value="${esc(draft)}">
      </form>`;
    }
    return `<button type="button" class="pm-peer-name pm-rename-trigger" data-peer-rename="${pid}" title="${esc(tx("peer.renameNameTitle", "点击修改备注名"))}" aria-label="${esc(tx("peer.renameAria", "修改狗友备注名 {name}", { name: p.name }))}">
      <span class="pm-rename-text">${esc(p.name)}</span>${PEER_RENAME_PENCIL_SVG}
    </button>`;
  }

  // Faint one-line note subtext for an already-added pal row. When a note
  // exists it is shown as a single ellipsized line; when empty the quiet
  //「添加一句备注…」affordance is the trigger. Both swap to the same
  // borderless inline editor as the name cell; saves PATCH {note} and an
  // empty value clears the note.
  function peerNoteCellHTML(p, d) {
    const pid = esc(p.id);
    if (d.noteEditingId === p.id) {
      const draft = d.noteDraft != null ? d.noteDraft : (p.note || "");
      return `<form class="pm-note-form" data-peer-note-form="${pid}">
        <input type="text" class="pm-note-input" data-peer-note-input="${pid}" maxlength="120" autocomplete="off" spellcheck="false" aria-label="${esc(tx("peer.noteInputAria", "狗友一句话备注"))}" value="${esc(draft)}">
      </form>`;
    }
    const note = String(p.note || "").trim();
    return `<button type="button" class="pm-peer-note${note ? "" : " is-empty"}" data-peer-note="${pid}" title="${esc(tx("peer.noteEditTitle", "点击修改备注"))}" aria-label="${esc(tx("peer.noteAria", "修改狗友备注 {name}", { name: p.name }))}">
      <span class="pm-note-text">${note ? esc(note) : esc(tx("peer.noteAdd", "添加一句备注…"))}</span>${PEER_NOTE_PENCIL_SVG}
    </button>`;
  }

  // Staged edits for a pending incoming card. The stage is seeded lazily from
  // the server row (name = requester card name, note = handshake-seeded bio)
  // and survives list refreshes; runPeerApprove() submits both fields.
  function pendingStage(p) {
    const d = intModalDraft;
    if (!d.pendingDraft[p.id]) d.pendingDraft[p.id] = { name: p.name || "", note: p.note || "" };
    return d.pendingDraft[p.id];
  }

  function pendingNameCellHTML(p, d) {
    const pid = esc(p.id);
    if (d.pendingNameEditingId === p.id) {
      const draft = d.pendingNameDraft != null ? d.pendingNameDraft : pendingStage(p).name;
      return `<form class="pm-rename-form" data-peer-pending-name-form="${pid}">
        <input type="text" class="pm-rename-input" data-peer-pending-name-input="${pid}" maxlength="40" autocomplete="off" spellcheck="false" aria-label="${esc(tx("peer.pendingNameInputAria", "申请人昵称"))}" value="${esc(draft)}">
      </form>`;
    }
    const stage = d.pendingDraft[p.id] || { name: p.name || "" };
    return `<button type="button" class="pm-peer-name pm-rename-trigger" data-peer-pending-rename="${pid}" title="${esc(tx("peer.pendingRenameTitle", "点击修改申请昵称"))}" aria-label="${esc(tx("peer.pendingRenameAria", "修改申请人昵称 {name}", { name: p.name }))}">
      <span class="pm-rename-text">${esc(stage.name || p.name)}</span>${PEER_RENAME_PENCIL_SVG}
    </button>`;
  }

  function pendingNoteCellHTML(p, d) {
    const pid = esc(p.id);
    if (d.pendingNoteEditingId === p.id) {
      const draft = d.pendingNoteDraft != null ? d.pendingNoteDraft : pendingStage(p).note;
      return `<form class="pm-note-form" data-peer-pending-note-form="${pid}">
        <input type="text" class="pm-note-input" data-peer-pending-note-input="${pid}" maxlength="120" autocomplete="off" spellcheck="false" aria-label="${esc(tx("peer.noteInputAria", "狗友一句话备注"))}" value="${esc(draft)}">
      </form>`;
    }
    const stage = d.pendingDraft[p.id] || { note: p.note || "" };
    const note = String(stage.note || "").trim();
    return `<button type="button" class="pm-peer-note${note ? "" : " is-empty"}" data-peer-pending-note="${pid}" title="${esc(tx("peer.noteEditTitle", "点击修改备注"))}" aria-label="${esc(tx("peer.noteAria", "修改狗友备注 {name}", { name: p.name }))}">
      <span class="pm-note-text">${note ? esc(note) : esc(tx("peer.noteAdd", "添加一句备注…"))}</span>${PEER_NOTE_PENCIL_SVG}
    </button>`;
  }

  function focusPeerEditorInput(sel) {
    const inp = $("#peer-list-slot")?.querySelector?.(sel);
    if (inp) {
      inp.focus?.();
      if (typeof inp.select === "function") inp.select();
    }
  }

  function patchPeerHeaderAndList() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal) return;
    const data = d.data || { hub_id: "", hub_name: tx("peer.myCollie", "我的 Collie"), enabled: true, addrs: [], peers: [], blocklist: [] };
    const peers = Array.isArray(data.peers) ? data.peers : [];
    const incoming = peers.filter((p) => p.status === "pending_incoming");
    const outgoing = peers.filter((p) => p.status === "pending_outgoing");
    const paired = peers.filter((p) => p.status !== "pending_incoming" && p.status !== "pending_outgoing");
    const blocklist = Array.isArray(data.blocklist) ? data.blocklist : [];

    // Tab badge rules: show restrained amber badge when incoming > 0; hide total count at 0 or when pending badge is visible.
    const countEl = $("#peer-tab-friends-cnt");
    const badgeEl = $("#peer-tab-pending-badge");
    let badgeWidthChanged = false;
    if (countEl) {
      const nextTxt = String(peers.length);
      const nextHidden = peers.length === 0 || incoming.length > 0;
      if (countEl.textContent !== nextTxt || countEl.hidden !== nextHidden) badgeWidthChanged = true;
      setText(countEl, nextTxt);
      countEl.hidden = nextHidden;
    }
    if (badgeEl) {
      const nextTxt = String(incoming.length);
      const nextHidden = incoming.length === 0;
      if (badgeEl.textContent !== nextTxt || badgeEl.hidden !== nextHidden) badgeWidthChanged = true;
      setText(badgeEl, nextTxt);
      badgeEl.hidden = nextHidden;
    }
    if (badgeWidthChanged && d.tab === "friends" && !d.historyPeerId) {
      schedulePeerTabInk({ animate: false, preferObserver: true });
    }

    const slot = $("#peer-list-slot");
    if (!slot) return;

    const blocklistHTML = blocklist.length ? `
      <details class="pm-fold" style="margin-top:6px">
        <summary>${esc(tx("peer.blocklistSummary", "已拉黑 ({n})", { n: blocklist.length }))}</summary>
        <div class="pm-adv-box">
          ${blocklist.map((b) => `
            <div class="pm-adv-row">
              <span style="font-size:12px;color:var(--pm-fg-2)">${esc(b.name || b.hub_id)} <span class="mono" style="font-size:11px;color:var(--pm-fg-3)">${esc(b.hub_id)}</span></span>
              <button type="button" class="pm-text-act" data-peer-unblock="${esc(b.hub_id)}">${esc(tx("peer.unblockBtn", "解除"))}</button>
            </div>`).join("")}
        </div>
      </details>` : "";

    if (!peers.length) {
      slot.innerHTML = `
        <div class="pm-empty-state">
          <h3>${esc(tx("peer.emptyTitle", "还没有好狗友"))}</h3>
          <p>${esc(tx("peer.emptyDesc", "分享名片给信任的伙伴，或粘贴对方邀请链接，即可跨人协查、同步变更知会与接力协作；对方无法触碰你的终端与文件。"))}</p>
          <div class="pm-empty-acts">
            <button type="button" class="btn primary" data-peer-jump-tab="card">${esc(tx("peer.emptyViewCard", "查看 Collie 名片"))}</button>
            <button type="button" class="pm-text-act" data-peer-jump-tab="add">${esc(tx("peer.emptyAdd", "添加狗友"))}</button>
          </div>
        </div>
        ${blocklistHTML}`;
      bindPeerListEvents(slot);
      return;
    }

    const incomingHTML = incoming.length ? `
      <section class="pm-req-group" aria-label="${esc(tx("peer.reqGroupAria", "待审批狗友申请"))}">
        <div class="pm-sec-eyebrow is-attn">
          <span>${esc(tx("peer.reqGroupTitle", "待你审批 · {n}", { n: incoming.length }))}</span>
          <span class="pm-sec-eyebrow-note">${esc(tx("peer.reqGroupNote", "通过前零收发权限"))}</span>
        </div>
        ${incoming.map((p) => {
          const busy = d.busyPeerId === p.id;
          const selMode = d.approveModes[p.id] || p.mode || "advise";
          const metaNote = p.created_at ? tx("peer.reqMetaAgo", "请求成为狗友 · {ago}", { ago: ago(p.created_at) }) : tx("peer.reqMeta", "请求成为狗友");
          return `<article class="pm-req-card">
            <div class="pm-req-top">
              <div class="pm-peer-ident">
                <span class="pm-sdot attn" aria-hidden="true"></span>
                <div class="pm-line1">${pendingNameCellHTML(p, d)}${pendingNoteCellHTML(p, d)}</div>
                <div class="pm-peer-meta"><span>${esc(metaNote)}</span></div>
              </div>
              <button type="button" class="pm-pick" aria-haspopup="menu" aria-expanded="false" data-peer-mode-target="approve" data-peer-id="${esc(p.id)}" ${busy ? "disabled" : ""}>
                <span class="pm-pick-txt">${esc(peerModeInfo(selMode).label)}</span>
                <svg class="pm-pick-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>
              </button>
            </div>
            <div class="pm-req-acts">
              <button type="button" class="btn primary sm" data-peer-approve="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(busy ? tx("peer.processing", "处理中…") : tx("peer.approve", "通过"))}</button>
              <button type="button" class="pm-text-act" data-peer-reject="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.reject", "拒绝"))}</button>
              <span class="spacer"></span>
              <button type="button" class="pm-text-act is-danger" data-peer-reject-block="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.rejectBlock", "拒绝并拉黑"))}</button>
            </div>
          </article>`;
        }).join("")}
      </section>` : "";

    const rowsHTML = [...paired, ...outgoing].map((p) => {
      const busy = d.busyPeerId === p.id;
      if (p.status === "pending_outgoing") {
        return `<div class="pm-friend-row is-waiting">
          <div class="pm-friend-main is-single-act">
            <div class="pm-peer-ident">
              <span class="pm-sdot wait" aria-hidden="true"></span>
              <div class="pm-line1">${peerNameCellHTML(p, d)}${peerNoteCellHTML(p, d)}</div>
              <div class="pm-peer-meta"><span>${esc(tx("peer.outWaiting", "已发申请，等待对方通过"))}</span></div>
            </div>
            <div class="pm-friend-controls">
              <button type="button" class="pm-paused-tag" data-peer-cancel="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.withdraw", "撤回"))}</button>
            </div>
          </div>
        </div>`;
      }

      const isPaused = p.status === "paused";
      const isRevoked = p.status === "revoked_by_peer";
      const globalOff = data.enabled === false;
      const isPullOffline = p.link_mode === "pull_server" && p.status === "active" && !globalOff && !p.pull_online;
      const outboxPending = Number(p.outbox_pending) || 0;
      const dotCls = isRevoked ? "attn" : isPaused ? "paused" : (p.status === "active" && (globalOff || isPullOffline)) ? "muted" : "ok";
      const pendingSuffix = !isRevoked && outboxPending > 0
        ? ` · ${tx("peer.outboxPending", "暂存 {n} 条", { n: outboxPending })}`
        : "";
      const statusText = (isRevoked
        ? tx("peer.revokedStatus", "已失效 · 需重配")
          : isPaused
            ? tx("peer.pausedStatus", "已暂停接收")
            : globalOff
              ? tx("peer.row.globalPaused", "总开关已暂停")
              : tx("peer.todayActive", "今日 {n} 条{ago}", { n: Number(p.today_count) || 0, ago: p.last_ok_at ? ` · ${ago(p.last_ok_at)}` : "" })) + pendingSuffix;
      const ping = d.pingState[p.id];
      const showAddr = !!d.showAddrIds[p.id];
      const confirming = d.confirmRevokeId === p.id;
      const mInfo = peerModeInfo(p.mode || "advise");
      const cleanAddr = String(p.primary_addr || "").replace(/^https?:\/\//, "");
      const addrSummary = [cleanAddr, p.id ? `@${p.id}` : "", p.hub_id || ""].filter(Boolean).join(" · ");

      return `<div class="pm-friend-row${isPaused || isRevoked ? " is-paused" : ""}">
        <div class="pm-friend-main">
          <div class="pm-peer-ident">
            <span class="pm-sdot ${dotCls}" aria-hidden="true"></span>
            <div class="pm-line1">${peerNameCellHTML(p, d)}${peerNoteCellHTML(p, d)}</div>
            <div class="pm-peer-meta tnum">
              <span>${esc(statusText)}</span>
              ${ping?.msg ? `<span class="${ping.busy ? "pm-ping-busy" : ping.ok ? "pm-ping-ok" : "pm-ping-err"}" role="status">· ${esc(ping.msg)}</span>` : ""}
            </div>
          </div>
          <div class="pm-friend-controls">
            <button type="button" class="pm-hist-trigger" data-peer-history="${esc(p.id)}" title="${esc(tx("peer.historyBtnTitle", "查看与 {name} 的往来记录", { name: p.name }))}" ${busy ? "disabled" : ""}>${esc(tx("peer.historyBtn", "往来"))}</button>
            ${isRevoked ? `<button type="button" class="pm-repair-btn" data-peer-copy-repair="${esc(p.id)}" data-peer-name="${esc(p.name)}" ${busy ? "disabled" : ""} title="${esc(tx("peer.repairCopyTitle", "复制我的邀请链接发给对方重新配对"))}">
              <svg viewBox="0 0 24 24" width="13" height="13" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
              <span>${esc(tx("peer.repairCopyBtn", "复制邀请链接重配"))}</span>
            </button>` : isPaused ? `<button type="button" class="pm-paused-tag" data-peer-pause="${esc(p.id)}" aria-checked="false" title="${esc(tx("peer.resumeRecvTitle", "点击恢复接收"))}" ${busy ? "disabled" : ""}>${esc(tx("peer.pausedTag", "已停用"))}</button>` : `<button type="button" class="pm-pick is-quiet" aria-haspopup="menu" aria-expanded="false" data-peer-mode-target="peer" data-peer-id="${esc(p.id)}" title="${esc(tx("peer.adjustModeTitle", "调整接待方式"))}" ${busy ? "disabled" : ""}>
              <span class="pm-pick-txt">${esc(mInfo.short)}</span>
              <svg class="pm-pick-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>
            </button>`}
            <button type="button" class="pm-more-btn" aria-haspopup="menu" aria-expanded="false" data-peer-more="${esc(p.id)}" aria-label="${esc(tx("peer.moreActsAria", "更多操作 {name}", { name: p.name }))}" title="${esc(tx("peer.moreActsTitle", "更多操作"))}" ${busy ? "disabled" : ""}>
              <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="5.5" cy="12" r="1.25" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.25" fill="currentColor" stroke="none"/><circle cx="18.5" cy="12" r="1.25" fill="currentColor" stroke="none"/></svg>
            </button>
          </div>
        </div>
        ${showAddr ? `<div class="pm-addr-drawer">
          <span>${esc(addrSummary || "-")}</span>
          <button type="button" class="pm-text-act" data-peer-hide-addr="${esc(p.id)}">${esc(tx("common.collapse", "收起"))}</button>
        </div>` : ""}
        ${confirming ? `<div class="pm-inline-confirm" role="alert">
          <span>${tx("peer.revokeConfirm", "断开与 <strong>{name}</strong> 的连接？", { name: esc(p.name) })}</span>
            <div class="pm-inline-confirm-btns">
              <button type="button" class="pm-text-act" data-peer-cancel-revoke>${esc(tx("common.cancel", "取消"))}</button>
              <button type="button" class="pm-text-act is-danger" data-peer-do-revoke="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.revokeOnly", "仅移除"))}</button>
              <button type="button" class="pm-text-act is-danger" data-peer-do-block="${esc(p.id)}" ${busy ? "disabled" : ""}>${esc(tx("peer.revokeAndBlock", "移除并拉黑"))}</button>
            </div>
        </div>` : ""}
      </div>`;
    }).join("");

    slot.innerHTML = `
      ${incomingHTML}
      ${rowsHTML ? `<div class="pm-friend-list">${rowsHTML}</div>` : ""}
      ${blocklistHTML}
      <div class="pm-privacy-foot">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3l7 3v6c0 4.5-3 7.8-7 9-4-1.2-7-4.5-7-9V6l7-3Z"/><path d="M9.5 12.2l1.8 1.8 3.6-3.8"/></svg>
        <span>${esc(tx("peer.footerPrivacy", "狗友仅能向收件箱发消息，无法访问本机终端、文件与记忆"))}</span>
      </div>`;

    bindPeerListEvents(slot);
  }

  // ── Inline note rename for added pals (name cell trigger + ⋯ menu) ──
  async function startPeerRename(pid) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal?.open) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p) return;
    // Switching from the note cell: finalize its pending PATCH first so its
    // 80ms blur commit cannot fire across the re-render and cascade-close the
    // rename editor being opened. If the save failed and kept the note editor
    // mounted, stay put for retry / Esc.
    if (d.noteEditingId === pid) {
      await commitPeerNote(pid, true);
      if (d.noteEditingId === pid) return;
    }
    const cur = (d.data?.peers || []).find((x) => x.id === pid) || p;
    clearTimeout(d.renameBlurTimer);
    d.renameBlurTimer = 0;
    d.renamingPeerId = pid;
    d.renameDraft = cur.name || "";
    d.renameBusyId = "";
    patchPeerHeaderAndList();
    // The editor is parsed synchronously by innerHTML above; focus/select so
    // typing replaces the old note immediately.
    const inp = $("#peer-list-slot")?.querySelector?.(`[data-peer-rename-input="${pid}"]`);
    if (inp) {
      inp.focus?.();
      if (typeof inp.select === "function") inp.select();
    }
  }

  async function commitPeerRename(pid, save) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || intModalDraft !== d) return;
    if (d.renamingPeerId !== pid || d.renameBusyId === pid) return;
    clearTimeout(d.renameBlurTimer);
    d.renameBlurTimer = 0;
    const slot = $("#peer-list-slot");
    const inp = slot?.querySelector?.(`[data-peer-rename-input="${pid}"]`);
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const curName = String(p?.name || "").trim();
    const next = String(inp?.value != null ? inp.value : (d.renameDraft || "")).trim();

    // Esc, blur-cancel intent, empty or unchanged: leave edit mode without a
    // request. Empty explicit save gets a gentle bilingual toast.
    if (!save || !next || next === curName) {
      const emptySave = save && !next;
      d.renamingPeerId = "";
      d.renameDraft = "";
      patchPeerHeaderAndList();
      if (emptySave) toast(tx("peer.renameEmptyToast", "备注名不能为空"), "attn");
      const trig = $("#peer-list-slot")?.querySelector?.(`[data-peer-rename="${pid}"]`);
      trig?.focus?.();
      return;
    }

    d.renameBusyId = pid;
    d.renameDraft = next;
    if (inp) inp.disabled = true;
    try {
      const res = await api(`/api/super/peers/${encodeURIComponent(pid)}`, {
        method: "PATCH",
        body: { name: next },
      });
      const pr = await api("/api/super/peers");
      peersPayload = pr;
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      // A newer rename session may have taken over the row while the request
      // was in flight; only clear our own editor state in that case.
      if (d.renamingPeerId === pid) {
        d.renamingPeerId = "";
        d.renameDraft = "";
      }
      d.renameBusyId = "";
      patchPeerHeaderAndList();
      toast(tx("peer.renamedToast", "已更新「{name}」的备注名", { name: res?.peer?.name || next }));
      if (view === "auto" && autoTab === "integrations") loadAuto();
    } catch (err) {
      if (intModalDraft !== d) return;
      d.renameBusyId = "";
      if (d.renamingPeerId === pid) {
        // Keep the editor mounted with the attempted value for retry / Esc.
        d.renameDraft = next;
        patchPeerHeaderAndList();
        const again = $("#peer-list-slot")?.querySelector?.(`[data-peer-rename-input="${pid}"]`);
        if (again) {
          again.focus?.();
          if (typeof again.select === "function") again.select();
        }
      } else {
        patchPeerHeaderAndList();
      }
      toast(err.message, "attn");
    }
  }

  // ── Inline one-line note for added pals (faint subtext cell) ──
  async function startPeerNote(pid) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal?.open) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p) return;
    // Switching from the name cell: finalize the pending rename PATCH first
    // (the click just blurred the rename input and armed its 80ms commit) so
    // the delayed commit cannot re-render over the note editor being opened.
    // If the rename save failed and kept the name editor mounted, stay put.
    if (d.renamingPeerId === pid) {
      await commitPeerRename(pid, true);
      if (d.renamingPeerId === pid) return;
    }
    const cur = (d.data?.peers || []).find((x) => x.id === pid) || p;
    clearTimeout(d.noteBlurTimer);
    d.noteBlurTimer = 0;
    d.noteEditingId = pid;
    d.noteDraft = cur.note || "";
    d.noteBusyId = "";
    patchPeerHeaderAndList();
    focusPeerEditorInput(`[data-peer-note-input="${pid}"]`);
  }

  async function commitPeerNote(pid, save) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || intModalDraft !== d) return;
    if (d.noteEditingId !== pid || d.noteBusyId === pid) return;
    clearTimeout(d.noteBlurTimer);
    d.noteBlurTimer = 0;
    const slot = $("#peer-list-slot");
    const inp = slot?.querySelector?.(`[data-peer-note-input="${pid}"]`);
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const curNote = String(p?.note || "").trim();
    const next = String(inp?.value != null ? inp.value : (d.noteDraft || "")).trim();

    // Esc or unchanged: leave edit mode without a request. Unlike the name
    // cell, an empty value is a legitimate save (clear the note).
    if (!save || next === curNote) {
      d.noteEditingId = "";
      d.noteDraft = "";
      patchPeerHeaderAndList();
      const trig = slot?.querySelector?.(`[data-peer-note="${pid}"]`);
      trig?.focus?.();
      return;
    }

    d.noteBusyId = pid;
    d.noteDraft = next;
    if (inp) inp.disabled = true;
    try {
      const res = await api(`/api/super/peers/${encodeURIComponent(pid)}`, {
        method: "PATCH",
        body: { note: next },
      });
      const pr = await api("/api/super/peers");
      peersPayload = pr;
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      if (d.noteEditingId === pid) {
        d.noteEditingId = "";
        d.noteDraft = "";
      }
      d.noteBusyId = "";
      patchPeerHeaderAndList();
      const name = res?.peer?.name || p?.name || "";
      toast(next
        ? tx("peer.noteSavedToast", "已更新「{name}」的备注", { name })
        : tx("peer.noteClearedToast", "已清除「{name}」的备注", { name }));
      if (view === "auto" && autoTab === "integrations") loadAuto();
    } catch (err) {
      if (intModalDraft !== d) return;
      d.noteBusyId = "";
      if (d.noteEditingId === pid) {
        // Keep the editor mounted with the attempted value for retry / Esc.
        d.noteDraft = next;
        patchPeerHeaderAndList();
        const again = $("#peer-list-slot")?.querySelector?.(`[data-peer-note-input="${pid}"]`);
        if (again) {
          again.focus?.();
          if (typeof again.select === "function") again.select();
        }
      } else {
        patchPeerHeaderAndList();
      }
      toast(err.message, "attn");
    }
  }

  // ── Pending approval card: staged name + note, submitted on Approve ──
  // Fold any still-mounted pending name/note inputs into the staged draft and
  // disarm their 80ms blur commits. Switching between the two cells must call
  // this BEFORE the full-slot re-render: the click on the other cell blurs the
  // open input and arms its delayed commit, while the re-render remounts the
  // cell from its edit-start seed; the stale delayed commit would otherwise
  // revert the typed value and its re-render would cascade-close the newly
  // opened editor (real-browser acceptance regression on the fast click path).
  function flushPendingStageInputs(pid) {
    const d = intModalDraft;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const stage = d.pendingDraft[pid] || { name: p?.name || "", note: p?.note || "" };
    const slot = $("#peer-list-slot");
    const nameInp = slot?.querySelector?.(`[data-peer-pending-name-input="${pid}"]`);
    const noteInp = slot?.querySelector?.(`[data-peer-pending-note-input="${pid}"]`);
    if (nameInp) {
      const nv = String(nameInp.value ?? "").trim();
      // Names are required: a blank mounted value keeps the seeded/staged name.
      if (nv) stage.name = nv;
    }
    if (noteInp) stage.note = String(noteInp.value ?? "").trim();
    d.pendingDraft[pid] = stage;
    clearTimeout(d.pendingNameBlurTimer);
    d.pendingNameBlurTimer = 0;
    clearTimeout(d.pendingNoteBlurTimer);
    d.pendingNoteBlurTimer = 0;
    return stage;
  }

  function startPendingNameEdit(pid) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal?.open) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p || p.status !== "pending_incoming") return;
    // Switching from the note cell: flush its mounted value and close that
    // cell so the re-render shows the staged note trigger instead of a
    // remounted note editor seeded from its old draft with a pending timer.
    if (d.pendingNoteEditingId === pid) {
      flushPendingStageInputs(pid);
      d.pendingNoteEditingId = "";
      d.pendingNoteDraft = "";
    }
    const stage = pendingStage(p);
    clearTimeout(d.pendingNameBlurTimer);
    d.pendingNameBlurTimer = 0;
    d.pendingNameEditingId = pid;
    d.pendingNameDraft = stage.name;
    patchPeerHeaderAndList();
    focusPeerEditorInput(`[data-peer-pending-name-input="${pid}"]`);
  }

  function commitPendingNameEdit(pid, save) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || intModalDraft !== d) return;
    if (d.pendingNameEditingId !== pid) return;
    clearTimeout(d.pendingNameBlurTimer);
    d.pendingNameBlurTimer = 0;
    const slot = $("#peer-list-slot");
    const inp = slot?.querySelector?.(`[data-peer-pending-name-input="${pid}"]`);
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const stage = p ? pendingStage(p) : (d.pendingDraft[pid] ||= { name: "", note: "" });
    const next = String(inp?.value != null ? inp.value : (d.pendingNameDraft || "")).trim();
    d.pendingNameEditingId = "";
    d.pendingNameDraft = "";
    if (save && next) {
      stage.name = next;
    } else if (save && !next) {
      // Names are required: keep the seeded/staged name and nudge the user.
      toast(tx("peer.renameEmptyToast", "备注名不能为空"), "attn");
    }
    patchPeerHeaderAndList();
    const trig = slot?.querySelector?.(`[data-peer-pending-rename="${pid}"]`);
    trig?.focus?.();
  }

  function startPendingNoteEdit(pid) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal?.open) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p || p.status !== "pending_incoming") return;
    // Switching from the name cell: flush the mounted name into the stage and
    // close the name cell before re-rendering (see flushPendingStageInputs).
    if (d.pendingNameEditingId === pid) {
      flushPendingStageInputs(pid);
      d.pendingNameEditingId = "";
      d.pendingNameDraft = "";
    }
    const stage = pendingStage(p);
    clearTimeout(d.pendingNoteBlurTimer);
    d.pendingNoteBlurTimer = 0;
    d.pendingNoteEditingId = pid;
    d.pendingNoteDraft = stage.note;
    patchPeerHeaderAndList();
    focusPeerEditorInput(`[data-peer-pending-note-input="${pid}"]`);
  }

  function commitPendingNoteEdit(pid, save) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || intModalDraft !== d) return;
    if (d.pendingNoteEditingId !== pid) return;
    clearTimeout(d.pendingNoteBlurTimer);
    d.pendingNoteBlurTimer = 0;
    const slot = $("#peer-list-slot");
    const inp = slot?.querySelector?.(`[data-peer-pending-note-input="${pid}"]`);
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    const stage = p ? pendingStage(p) : (d.pendingDraft[pid] ||= { name: "", note: "" });
    const next = String(inp?.value != null ? inp.value : (d.pendingNoteDraft || "")).trim();
    d.pendingNoteEditingId = "";
    d.pendingNoteDraft = "";
    // Enter/blur stages the value (empty = staged clear); Esc leaves the
    // previous stage untouched.
    if (save) stage.note = next;
    patchPeerHeaderAndList();
    const trig = slot?.querySelector?.(`[data-peer-pending-note="${pid}"]`);
    trig?.focus?.();
  }

  // Read any still-mounted pending editors synchronously (the 80ms blur
  // commit may not have fired when the Approve click lands), fold their
  // values into the stage, and disarm the blur timers.
  function collectPendingStage(pid) {
    const d = intModalDraft;
    const stage = flushPendingStageInputs(pid);
    d.pendingNameEditingId = "";
    d.pendingNameDraft = "";
    d.pendingNoteEditingId = "";
    d.pendingNoteDraft = "";
    return stage;
  }

  // Approve a pending card, submitting the staged inline name/note together
  // with the chosen reception mode. The note key is always present: the
  // backend treats a JSON "" as an explicit clear of the handshake-seeded bio.
  async function runPeerApprove(pid) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || intModalDraft !== d) return;
    const p = (d.data?.peers || []).find((x) => x.id === pid);
    if (!p || p.status !== "pending_incoming") return;
    const stage = collectPendingStage(pid);
    const mode = d.approveModes[pid] || "";
    d.busyPeerId = pid;
    patchPeerHeaderAndList();
    try {
      const body = { name: stage.name || p.name || "", note: stage.note || "" };
      if (mode) body.mode = mode;
      const res = await api(`/api/super/peers/${encodeURIComponent(pid)}/approve`, {
        method: "POST",
        body,
      });
      const pr = await api("/api/super/peers");
      peersPayload = pr;
      if (intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      delete d.approveModes[pid];
      delete d.pendingDraft[pid];
      d.pendingNameEditingId = "";
      d.pendingNameDraft = "";
      d.pendingNoteEditingId = "";
      d.pendingNoteDraft = "";
      d.busyPeerId = "";
      patchPeerHeaderAndList();
      toast(tx("peer.approvedToast", "已通过「{name}」的狗友申请", { name: res.peer?.name || stage.name || tx("peer.short", "狗友") }));
      if (view === "auto" && autoTab === "integrations") loadAuto();
    } catch (err) {
      if (intModalDraft === d) { d.busyPeerId = ""; patchPeerHeaderAndList(); }
      toast(err.message, "attn");
    }
  }

  // ── One-line bio on the local Collie card (settings {bio}) ──
  function syncPeerBioDisplay(bio) {
    const textEl = $("#peer-bio-text");
    if (!textEl) return;
    const value = String(bio || "").trim();
    textEl.textContent = value || tx("peer.bioPlaceholder", "一句话简介（可选，告诉狗友你擅长什么）");
    textEl.classList.toggle("is-empty", !value);
  }

  function startPeerBioEdit() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal?.open) return;
    clearTimeout(d.bioBlurTimer);
    d.bioBlurTimer = 0;
    d.editingHubBio = true;
    const dispBtn = $("#peer-bio-display-btn");
    const form = $("#peer-bio-editor-form");
    const inp = $("#peer-bio-input");
    if (dispBtn) dispBtn.hidden = true;
    if (form) form.hidden = false;
    if (inp) {
      inp.value = d.data?.hub_bio || d.hubBioInput || "";
      inp.focus?.();
      if (typeof inp.select === "function") inp.select();
    }
  }

  async function commitPeerBio(save) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || intModalDraft !== d) return;
    if (!d.editingHubBio || d.savingHubBio) return;
    clearTimeout(d.bioBlurTimer);
    d.bioBlurTimer = 0;
    const form = $("#peer-bio-editor-form");
    const dispBtn = $("#peer-bio-display-btn");
    const inp = $("#peer-bio-input");
    if (form) form.hidden = true;
    if (dispBtn) dispBtn.hidden = false;
    d.editingHubBio = false;
    const curBio = String(d.data?.hub_bio || d.hubBioInput || "").trim();
    const next = String(inp?.value != null ? inp.value : (d.hubBioInput || "")).trim();
    if (!save || next === curBio) {
      if (inp) inp.value = curBio;
      syncPeerBioDisplay(curBio);
      return;
    }
    d.savingHubBio = true;
    d.hubBioInput = next;
    syncPeerBioDisplay(next);
    try {
      await api("/api/super/peers/settings", { body: { bio: next } });
      const pr = await api("/api/super/peers");
      peersPayload = pr;
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
      d.data = pr;
      d._dataSig = peerDataSig(pr);
      d.hubBioInput = pr.hub_bio || next;
      // The invite payload encodes the bio as the other side's initial note;
      // drop the cached invite so the QR/link regenerate with the new bio.
      d.invitesByMode = {};
      d.savingHubBio = false;
      syncPeerBioDisplay(d.hubBioInput);
      await ensurePeerInvite(false);
      toast(next
        ? tx("peer.bioUpdatedToast", "名片简介已更新，新的狗友申请会看到它")
        : tx("peer.bioClearedToast", "已清除名片简介"));
    } catch (err) {
      if (intModalDraft !== d) return;
      d.savingHubBio = false;
      d.hubBioInput = curBio;
      syncPeerBioDisplay(curBio);
      toast(err.message, "attn");
    }
  }

  function switchPeerTab(next) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers") return;
    if (next !== "friends" && next !== "card" && next !== "add") return;
    const prev = d.tab;
    const prevIdx = PEER_TAB_ORDER.indexOf(prev);
    const nextIdx = PEER_TAB_ORDER.indexOf(next);
    const dir = nextIdx >= prevIdx ? 1 : -1;
    const didChange = prev !== next;
    hidePeerPopovers({ instant: true });
    stopPeerCameraScan();
    if (peerPanelAnim) {
      try { peerPanelAnim.cancel(); } catch {}
      peerPanelAnim = null;
    }
    if (d.historyPeerId) {
      d.historyPeerId = "";
      d.historyPeer = null;
      d.historyFallbackName = "";
      syncPeerHistoryHeader();
    }
    d.tab = next;
    // Leaving the friends list abandons any in-flight inline rename editor.
    clearTimeout(d.renameBlurTimer);
    d.renameBlurTimer = 0;
    d.renamingPeerId = "";
    d.renameDraft = "";
    // Same for the one-line note editor and the pending-card staged editors.
    // d.pendingDraft (the staged values themselves) is kept so a tab round-trip
    // does not lose edits; only the mounted-editor flags are cleared.
    clearTimeout(d.noteBlurTimer);
    d.noteBlurTimer = 0;
    d.noteEditingId = "";
    d.noteDraft = "";
    d.noteBusyId = "";
    clearTimeout(d.pendingNameBlurTimer);
    d.pendingNameBlurTimer = 0;
    d.pendingNameEditingId = "";
    d.pendingNameDraft = "";
    clearTimeout(d.pendingNoteBlurTimer);
    d.pendingNoteBlurTimer = 0;
    d.pendingNoteEditingId = "";
    d.pendingNoteDraft = "";
    d.pairErr = "";
    syncPeerModalTabs();
    $("#int-modal-body").scrollTop = 0;
    if (next === "friends") patchPeerHeaderAndList();
    else if (next === "card") { patchPeerQRCard(); ensurePeerInvite(false); }
    else if (next === "add") patchPeerScanPanel();
    syncPeerTabInk({ animate: didChange });

    const activePanel = $(`#peer-panel-${next}`);
    if (didChange && activePanel && !prefersPeerReducedMotion() && typeof activePanel.animate === "function") {
      peerPanelAnim = activePanel.animate(
        [
          { opacity: 0, transform: `translate3d(${dir * 4}px, 0, 0)` },
          { opacity: 1, transform: "translate3d(0, 0, 0)" },
        ],
        {
          duration: 155,
          easing: "cubic-bezier(0.22, 1, 0.36, 1)",
        }
      );
      peerPanelAnim.onfinish = () => { peerPanelAnim = null; };
      peerPanelAnim.oncancel = () => { peerPanelAnim = null; };
    }
  }

  function renderPeerModal() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !intModal) return;
    const data = d.data || { hub_id: "", hub_name: tx("peer.myCollie", "我的 Collie"), enabled: true, addrs: [], peers: [], blocklist: [] };
    const peers = Array.isArray(data.peers) ? data.peers : [];
    const pendingInCnt = peers.filter((x) => x.status === "pending_incoming").length;

    bindPeerPopoverGlobals();

    $("#int-modal-title").textContent = tx("peer.title", "Collie 的好狗友");
    if (!d._mounted || d._mountedLang !== curLang()) {
      d._mounted = true;
      d._mountedLang = curLang();
      $("#int-modal-icon").innerHTML = INT_ICONS.peers;
      $("#int-modal-title").textContent = tx("peer.title", "Collie 的好狗友");
      $("#int-modal-sub").textContent = "";
      $("#int-modal-state").innerHTML = "";

      const tabsEl = $("#int-modal-tabs");
      if (tabsEl) {
        tabsEl.hidden = false;
        tabsEl.classList?.remove("has-ink", "is-ink-anim");
        tabsEl.setAttribute("role", "tablist");
        tabsEl.setAttribute("focusgroup", "tablist nomemory");
        tabsEl.setAttribute("aria-label", tx("peer.tabsAria", "Collie 的好狗友视图"));
        tabsEl.innerHTML = `
          <button type="button" role="tab" id="peer-tab-friends" data-peer-tab="friends" aria-controls="peer-panel-friends" aria-selected="${d.tab === "friends"}" ${d.tab === "friends" ? "focusgroupstart" : ""}>
            <span>${esc(tx("peer.tabFriends", "狗友"))}</span>
            <span class="pm-tab-count" id="peer-tab-friends-cnt" ${peers.length === 0 || pendingInCnt > 0 ? "hidden" : ""}>${peers.length}</span>
            <span class="pm-tab-pending-pill" id="peer-tab-pending-badge" title="${esc(tx("peer.tabPendingTitle", "待审批申请"))}" ${pendingInCnt ? "" : "hidden"}>${pendingInCnt || ""}</span>
          </button>
          <button type="button" role="tab" id="peer-tab-card" data-peer-tab="card" aria-controls="peer-panel-card" aria-selected="${d.tab === "card"}" ${d.tab === "card" ? "focusgroupstart" : ""}>
            <span>${esc(tx("peer.tabCard", "Collie 名片"))}</span>
          </button>
          <button type="button" role="tab" id="peer-tab-add" data-peer-tab="add" aria-controls="peer-panel-add" aria-selected="${d.tab === "add"}" ${d.tab === "add" ? "focusgroupstart" : ""}>
            <span>${esc(tx("peer.tabAdd", "添加狗友"))}</span>
          </button>
          <span class="pm-tab-ink" id="peer-tab-ink" aria-hidden="true"></span>`;
        if (peerTabResizeObserver) {
          try { peerTabResizeObserver.disconnect(); } catch {}
          peerTabResizeObserver = null;
        }
        if (typeof ResizeObserver === "function") {
          peerTabResizeObserver = new ResizeObserver(() => syncPeerTabInk({ animate: false }));
          try { peerTabResizeObserver.observe(tabsEl); } catch {}
        }
        if (!d.historyPeerId && document.fonts?.ready) {
          const bindFontsReady = () => {
            if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d || d.historyPeerId) return;
            try {
              document.fonts.ready.then(() => {
                if (intModal?.open && intModalKind === "peers" && intModalDraft === d && !d.historyPeerId) {
                  syncPeerTabInk({ animate: false });
                }
              }).catch(() => {});
            } catch {}
          };
          if (typeof requestAnimationFrame === "function") requestAnimationFrame(bindFontsReady);
          else bindFontsReady();
        }
      }

      $("#int-modal-body").innerHTML = `
        <div class="pm-panel" id="peer-panel-friends" role="tabpanel" aria-labelledby="peer-tab-friends" ${!d.historyPeerId && d.tab === "friends" ? "" : "hidden"}>
          <div class="pm-panel-pad" id="peer-list-slot"></div>
        </div>
        <div class="pm-panel is-history" id="peer-panel-history" role="region" aria-labelledby="int-modal-title" ${d.historyPeerId ? "" : "hidden"}>
          <div class="pm-hist-shell" id="peer-history-slot"></div>
        </div>
        <div class="pm-panel" id="peer-panel-card" role="tabpanel" aria-labelledby="peer-tab-card" ${!d.historyPeerId && d.tab === "card" ? "" : "hidden"}>
          <div class="pm-panel-pad is-card">
            <section class="pm-card-hero" aria-label="${esc(tx("peer.cardHeroAria", "Collie 名片"))}">
              <div class="pm-qr-plate" id="peer-qr-plate" aria-label="${esc(tx("peer.qrPlateAria", "Collie 名片二维码"))}"></div>
              <div class="pm-card-info">
                <div class="pm-inline-name-row">
                  <button type="button" class="pm-inline-name-btn" id="peer-name-display-btn" title="${esc(tx("peer.editNameTitle", "点击修改名片昵称"))}">
                    <span class="pm-inline-name-text" id="peer-hub-name-text">${esc(data.hub_name || tx("peer.myCollie", "我的 Collie"))}</span>
                    <svg class="pm-inline-name-pencil" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>
                  </button>
                  <form class="pm-inline-name-editor" id="peer-name-editor-form" hidden>
                    <input type="text" class="pm-inline-name-input" id="peer-hub-name" maxlength="40" aria-label="${esc(tx("peer.nameInputAria", "名片昵称"))}" placeholder="${esc(tx("peer.nameInputPlaceholder", "输入 Collie 昵称"))}" value="${esc(d.hubNameInput)}">
                    <button type="submit" class="icon-btn" id="peer-hub-name-save" aria-label="${esc(tx("peer.saveNameAria", "保存昵称"))}" title="${esc(tx("peer.saveNameTitle", "保存 (Enter)"))}">
                      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 13l4 4L19 7"/></svg>
                    </button>
                  </form>
                </div>
                <button type="button" class="pm-name-hint" id="peer-name-hint" hidden>
                  <svg class="pm-name-hint-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M9 18h6"/><path d="M10 21h4"/><path d="M12 3a6 6 0 0 0-3.6 10.8c.6.5 1 1.2 1.1 2h5c.1-.8.5-1.5 1.1-2A6 6 0 0 0 12 3Z"/></svg>
                  <span class="pm-name-hint-txt">${esc(tx("peer.nameHint", "建议填一个好认的名字，方便狗友认出你"))}</span>
                  <span class="pm-name-hint-cta">${esc(tx("peer.nameHintCta", "去填写"))}</span>
                </button>
                <div class="pm-bio-row">
                  <button type="button" class="pm-bio-display-btn" id="peer-bio-display-btn" title="${esc(tx("peer.bioEditTitle", "点击修改一句话简介"))}" aria-label="${esc(tx("peer.bioEditTitle", "点击修改一句话简介"))}">
                    <span class="pm-bio-text${data.hub_bio ? "" : " is-empty"}" id="peer-bio-text">${esc(data.hub_bio || tx("peer.bioPlaceholder", "一句话简介（可选，告诉狗友你擅长什么）"))}</span>${PEER_BIO_PENCIL_SVG}
                  </button>
                  <form class="pm-bio-editor" id="peer-bio-editor-form" hidden>
                    <input type="text" class="pm-bio-input" id="peer-bio-input" maxlength="80" autocomplete="off" spellcheck="false" aria-label="${esc(tx("peer.bioInputAria", "一句话简介"))}" placeholder="${esc(tx("peer.bioPlaceholder", "一句话简介（可选，告诉狗友你擅长什么）"))}" value="${esc(d.hubBioInput)}">
                    <button type="submit" class="icon-btn" id="peer-bio-save" aria-label="${esc(tx("peer.saveBioAria", "保存简介"))}" title="${esc(tx("peer.saveBioTitle", "保存 (Enter)"))}">
                      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 13l4 4L19 7"/></svg>
                    </button>
                  </form>
                </div>
                <p class="pm-card-desc">${esc(tx("peer.cardDescShort", "扫码或点链接发起申请，经你同意后接通。"))}</p>
                <p class="pm-card-err" id="peer-card-err" role="alert" hidden></p>
                <div class="pm-card-cta-row">
                  <button type="button" class="btn primary" id="peer-copy-invite" disabled>
                    <svg id="peer-copy-invite-ico" viewBox="0 0 24 24" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                    <span id="peer-copy-invite-lbl">${esc(tx("peer.copyInviteBtn", "复制邀请链接"))}</span>
                  </button>
                  <button type="button" class="pm-link-quiet" data-peer-goto-prefs>
                    <span>${esc(tx("peer.prefsLink", "个性设置"))}</span>
                    <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 6l6 6-6 6"/></svg>
                  </button>
                </div>
              </div>
            </section>

            <div class="pm-setting-row first">
              <div class="pm-setting-copy">
                <div class="pm-setting-label">${esc(tx("peer.defaultModeLabel", "新狗友默认接待"))}</div>
                <div class="pm-setting-sub">${esc(tx("peer.defaultModeSub", "狗友来信时的默认处理方式"))}</div>
              </div>
              <button type="button" class="pm-pick" id="peer-default-mode-btn" aria-haspopup="menu" aria-expanded="false" data-peer-mode-target="default">
                <span class="pm-pick-txt" id="peer-default-mode-label">${esc(peerModeInfo(d.genMode).label)}</span>
                <svg class="pm-pick-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>
              </button>
            </div>

            <details class="pm-fold" id="peer-adv-details">
              <summary>${esc(tx("peer.advSummary", "连接与高级详情"))}</summary>
              <div class="pm-adv-box">
                <div class="pm-adv-row">
                  <span class="pm-adv-k">${esc(tx("peer.advAddrs", "直连地址"))}</span>
                  <div class="pm-adv-v">
                    <span class="pm-adv-code" id="peer-adv-addrs">-</span>
                    <button type="button" class="pm-text-act" id="peer-adv-copy-addrs">${esc(tx("common.copy", "复制"))}</button>
                  </div>
                </div>
                <div class="pm-adv-row">
                  <span class="pm-adv-k">${esc(tx("peer.advCode", "邀请码"))}</span>
                  <div class="pm-adv-v">
                    <span class="pm-adv-code" id="peer-adv-code">-</span>
                    <button type="button" class="pm-text-act" id="peer-adv-copy-code">${esc(tx("common.copy", "复制"))}</button>
                  </div>
                </div>
                <div class="pm-adv-row">
                  <span class="pm-adv-k">${esc(tx("peer.advHubId", "本机标识"))}</span>
                  <div class="pm-adv-v">
                    <span class="pm-adv-code" id="peer-adv-hub-id">${esc(data.hub_id || "-")}</span>
                  </div>
                </div>
                <div class="pm-adv-row">
                  <span class="pm-adv-k">${esc(tx("peer.advSecret", "名片密钥"))}</span>
                  <div class="pm-adv-v">
                    <button type="button" class="pm-text-act" id="peer-reset-ask">${esc(tx("peer.resetBtn", "重置名片"))}</button>
                  </div>
                </div>
                <div class="pm-reset-confirm" id="peer-reset-confirm" hidden>
                  <span>${esc(tx("peer.resetWarn", "旧二维码与链接将立即失效，不影响已配对狗友。"))}</span>
                  <div class="pm-inline-confirm-btns">
                    <button type="button" class="pm-text-act" id="peer-reset-cancel">${esc(tx("common.cancel", "取消"))}</button>
                    <button type="button" class="pm-text-act is-danger" id="peer-reset-do">${esc(tx("peer.resetConfirmBtn", "确认重置"))}</button>
                  </div>
                </div>
              </div>
            </details>
          </div>
        </div>
        <div class="pm-panel" id="peer-panel-add" role="tabpanel" aria-labelledby="peer-tab-add" ${d.tab === "add" ? "" : "hidden"}>
          <div class="pm-panel-pad is-add">
            <div class="pm-add-block">
              <div id="peer-add-input-wrap">
                <div class="pm-field-head">
                  <label class="pm-field-label" for="peer-paste-input">${esc(tx("peer.addInputLabel", "邀请链接或邀请码"))}</label>
                  <div class="pm-scan-inline">
                    <button type="button" class="pm-scan-link" id="peer-scan-toggle">
                      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 8V6a2 2 0 0 1 2-2h2M16 4h2a2 2 0 0 1 2 2v2M20 16v2a2 2 0 0 1-2 2h-2M8 20H6a2 2 0 0 1-2-2v-2"/><path d="M8 12h8"/></svg>
                      <span id="peer-scan-toggle-lbl">${esc(tx("peer.scanStart", "扫码"))}</span>
                    </button>
                    <button type="button" class="pm-scan-link" id="peer-scan-img-btn">
                      <svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="8.5" cy="9.5" r="1.5"/><path d="m21 15-4.5-4.5a1.5 1.5 0 0 0-2.1 0L6 19"/></svg>
                      <span>${esc(tx("peer.addImgBtn", "识别图片"))}</span>
                    </button>
                    <input id="peer-scan-file" type="file" accept="image/*" class="visually-hidden">
                    <input id="peer-scan-capture" type="file" accept="image/*" capture="environment" class="visually-hidden">
                  </div>
                </div>
                <div id="peer-scan-stage-slot" hidden></div>
                <div class="pm-scan-note" id="peer-scan-note-slot" role="status" hidden></div>
                <div class="pm-paste-box">
                  <textarea id="peer-paste-input" class="pm-paste-area" rows="2" autocorrect="off" autocapitalize="none" spellcheck="false" placeholder="${esc(tx("peer.addPlaceholder", "粘贴狗友分享的邀请链接、整段文案或邀请码"))}">${esc(d.pasteRaw)}</textarea>
                  <button type="button" class="pm-paste-btn" id="peer-paste-btn" title="${esc(tx("peer.pasteTitle", "从剪贴板粘贴邀请码"))}">
                    <span>${esc(tx("peer.pasteBtn", "粘贴"))}</span>
                  </button>
                </div>
              </div>

              <div class="pm-parsed-card" id="peer-scan-parsed-slot" hidden></div>
              <div class="pm-parsed-card is-err" id="peer-pair-err-slot" role="alert" hidden></div>

              <div>
                <div class="pm-setting-row" style="padding-top:4px">
                  <div class="pm-setting-copy">
                    <label class="pm-setting-label" for="peer-pair-name">${esc(tx("peer.aliasLabel", "备注名"))}</label>
                    <div class="pm-setting-sub">${esc(tx("peer.aliasSub", "可选，留空自动使用对方昵称"))}</div>
                  </div>
                  <input type="text" id="peer-pair-name" class="pm-compact-input" maxlength="40" value="${esc(d.pairName)}" placeholder="${esc(tx("peer.aliasPlaceholder", "例如：周远的 Collie"))}">
                </div>
                <div class="pm-setting-row last">
                  <div class="pm-setting-copy">
                    <div class="pm-setting-label">${esc(tx("peer.theirModeLabel", "对它的接待方式"))}</div>
                    <div class="pm-setting-sub">${esc(tx("peer.theirModeSub", "配对通过后生效，随时可调整"))}</div>
                  </div>
                  <button type="button" class="pm-pick" id="peer-add-mode-btn" aria-haspopup="menu" aria-expanded="false" data-peer-mode-target="add">
                    <span class="pm-pick-txt" id="peer-add-mode-label">${esc(peerModeInfo(d.pairMode).label)}</span>
                    <svg class="pm-pick-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>
                  </button>
                </div>
              </div>

              <div class="pm-add-foot">
                <span class="pm-add-foot-note">${esc(tx("peer.addFootNote", "须对方点「通过」才正式接通"))}</span>
                <button type="button" class="btn primary" id="peer-pair-submit" disabled>${esc(tx("peer.sendReqBtn", "发送狗友申请"))}</button>
              </div>
            </div>
          </div>
        </div>`;

      $("#int-modal-foot").innerHTML = "";
      bindPeerModalStaticEvents();
    }

    syncPeerModalTabs();
    syncPeerHistoryHeader();
    patchPeerHeaderAndList();
    patchPeerQRCard();
    patchPeerCardAvatar();
    patchPeerScanPanel();
    patchPeerNameGuidance();
    if (d.historyPeerId) {
      renderPeerHistory({ scrollMode: "none" });
    } else {
      schedulePeerTabInk({ animate: false, preferObserver: true });
    }
  }

  // patchPeerNameGuidance shows the lightweight first-run name hint whenever
  // the card nickname is still the unconfirmed auto seed (name_auto). It only
  // toggles classes/attributes — it never rewrites the input or the name.
  function patchPeerNameGuidance() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers") return;
    const auto = d.data?.name_auto === true;
    const hint = $("#peer-name-hint");
    if (hint) hint.hidden = !auto;
    document.querySelector(".pm-inline-name-row")?.classList.toggle("is-name-unconfirmed", auto);
  }

  // nudgePeerNameHint replays the amber attention animation on the hint.
  function nudgePeerNameHint() {
    const hint = $("#peer-name-hint");
    if (!hint) return;
    hint.classList.remove("is-nudge");
    void hint.offsetWidth;
    hint.classList.add("is-nudge");
  }

  function bindPeerModalStaticEvents() {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers") return;

    // Single-level 3-tab switching + keyboard arrows
    const tabs = [...intModal.querySelectorAll("[data-peer-tab]")];
    tabs.forEach((btn, idx) => {
      btn.addEventListener("click", () => {
        const next = btn.dataset.peerTab;
        if (next === d.tab) return;
        switchPeerTab(next);
      });
      btn.addEventListener("keydown", (ev) => {
        if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(ev.key)) return;
        ev.preventDefault();
        const nextIdx = ev.key === "Home" ? 0
          : ev.key === "End" ? tabs.length - 1
          : (idx + (ev.key === "ArrowRight" ? 1 : -1) + tabs.length) % tabs.length;
        const target = tabs[nextIdx];
        if (!target) return;
        switchPeerTab(target.dataset.peerTab);
        target.focus();
      });
    });

    // #t17085 quick entry: card avatar/name personalization lives in Settings.
    $("#int-modal-body [data-peer-goto-prefs]")?.addEventListener("click", async () => {
      try { await closeIntModal("cancel"); } catch {}
      if (location.hash !== "#/prefs") location.hash = "#/prefs";
      else route();
    });

    // Inline nickname editing (click -> input -> Enter / blur auto-save, Esc cancel)
    let nameBlurTimer = 0;
    const openNameEditor = () => {
      const dispBtn = $("#peer-name-display-btn");
      const form = $("#peer-name-editor-form");
      const inp = $("#peer-hub-name");
      if (!dispBtn || !form || !inp) return;
      d.editingHubName = true;
      dispBtn.hidden = true;
      form.hidden = false;
      inp.value = d.data?.hub_name || d.hubNameInput || "";
      inp.focus();
      inp.select?.();
    };
    const commitNameEditor = async (save) => {
      clearTimeout(nameBlurTimer);
      nameBlurTimer = 0;
      const form = $("#peer-name-editor-form");
      const dispBtn = $("#peer-name-display-btn");
      const inp = $("#peer-hub-name");
      if (!form || form.hidden || d.savingHubName) return;
      const curName = String(d.data?.hub_name || "").trim();
      const next = String(inp?.value || "").trim();
      form.hidden = true;
      if (dispBtn) dispBtn.hidden = false;
      d.editingHubName = false;
      // While the seed is unconfirmed, accepting the prefilled auto name
      // unchanged (Enter / blur after opening the guidance editor) is an
      // explicit confirmation and must persist the marker.
      const nameUnconfirmed = d.data?.name_auto === true;
      if (!save || !next) {
        if (inp) inp.value = curName;
        return;
      }
      if (next === curName && !nameUnconfirmed) {
        if (inp) inp.value = curName;
        return;
      }
      d.savingHubName = true;
      d.hubNameInput = next;
      setText($("#peer-hub-name-text"), next);
      try {
        await api("/api/super/peers/settings", { body: { hub_name: next } });
        const pr = await api("/api/super/peers");
        peersPayload = pr;
        if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
        d.data = pr;
        d._dataSig = peerDataSig(pr);
        d.hubNameInput = pr.hub_name || next;
        d.invitesByMode = {};
        d.savingHubName = false;
        patchPeerNameGuidance();
        await ensurePeerInvite(false);
        toast(tx("peer.nameUpdatedToast", "已更新名片昵称并刷新二维码"));
      } catch (err) {
        d.savingHubName = false;
        if (intModalDraft === d) patchPeerQRCard();
        toast(err.message, "attn");
      }
    };

    const nameInput = $("#peer-hub-name");
    const nameIme = trackIME(nameInput);
    $("#peer-name-display-btn")?.addEventListener("click", openNameEditor);
    $("#peer-name-hint")?.addEventListener("click", openNameEditor);
    $("#peer-name-editor-form")?.addEventListener("submit", (ev) => {
      ev.preventDefault();
      if (isIMEComposing(ev, nameIme)) return;
      commitNameEditor(true);
    });
    $("#peer-hub-name-save")?.addEventListener("mousedown", (ev) => {
      // Prevent blur from firing before submit button click.
      ev.preventDefault();
    });
    nameInput?.addEventListener("input", (ev) => { d.hubNameInput = ev.target.value; });
    nameInput?.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        ev.stopPropagation();
        commitNameEditor(false);
        $("#peer-name-display-btn")?.focus();
        return;
      }
      if (ev.key === "Enter" && (isIMEComposing(ev, nameIme) || isPostCompositionSafariEnter(ev, nameIme))) {
        ev.preventDefault();
      }
    });
    nameInput?.addEventListener("blur", () => {
      clearTimeout(nameBlurTimer);
      nameBlurTimer = setTimeout(() => { commitNameEditor(true); }, 80);
    });

    // One-line card bio: the same borderless inline-edit interaction as the
    // card nickname, but an empty save is allowed (clears the bio) and the
    // settings POST carries only {bio}.
    const bioInput = $("#peer-bio-input");
    const bioIme = trackIME(bioInput);
    $("#peer-bio-display-btn")?.addEventListener("click", startPeerBioEdit);
    $("#peer-bio-editor-form")?.addEventListener("submit", (ev) => {
      ev.preventDefault();
      if (isIMEComposing(ev, bioIme)) return;
      commitPeerBio(true);
    });
    $("#peer-bio-save")?.addEventListener("mousedown", (ev) => {
      // Prevent blur from firing before the submit button click.
      ev.preventDefault();
    });
    bioInput?.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        ev.stopPropagation();
        commitPeerBio(false);
        $("#peer-bio-display-btn")?.focus();
        return;
      }
      if (ev.key === "Enter" && (isIMEComposing(ev, bioIme) || isPostCompositionSafariEnter(ev, bioIme))) {
        ev.preventDefault();
      }
    });
    bioInput?.addEventListener("blur", () => {
      clearTimeout(d.bioBlurTimer);
      d.bioBlurTimer = setTimeout(() => { commitPeerBio(true); }, 80);
    });

    // Primary CTA: copy invite link
    $("#peer-copy-invite")?.addEventListener("click", async () => {
      if (!d.invite?.invite_code) return;
      // First-run guidance: with the auto seed still unconfirmed, focus the
      // name editor and nudge the hint instead of copying a card whose name
      // the user has not recognized/confirmed. Non-blocking: the next click
      // after saving proceeds to copy.
      if (d.data?.name_auto === true) {
        openNameEditor();
        nudgePeerNameHint();
        toast(tx("peer.nameGuideToast", "先填个好认的名字吧，狗友更容易认出你"));
        return;
      }
      const share = peerShareText(d.invite, d.data?.hub_name || tx("peer.myCollie", "我的 Collie"));
      const ok = await copyText(share);
      if (!ok) {
        toast(tx("peer.copyInviteFail", "复制失败，请展开下方高级详情手动复制邀请码"), "attn");
        return;
      }
      toast(tx("peer.copyInviteOk", "已复制邀请链接，发给狗友即可申请"));
      const lbl = $("#peer-copy-invite-lbl");
      const ico = $("#peer-copy-invite-ico");
      if (lbl) setText(lbl, tx("peer.copiedInviteBtn", "已复制链接"));
      if (ico) ico.innerHTML = `<path d="M5 13l4 4L19 7"/>`;
      clearTimeout(peerCopyBtnTimer);
      peerCopyBtnTimer = setTimeout(() => {
        if (!intModal?.open || intModalKind !== "peers") return;
        const l = $("#peer-copy-invite-lbl");
        const i = $("#peer-copy-invite-ico");
        if (l) setText(l, tx("peer.copyInviteBtn", "复制邀请链接"));
        if (i) i.innerHTML = `<rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>`;
      }, 1800);
    });

    // Advanced details copy & two-step reset card confirmation
    $("#peer-adv-copy-addrs")?.addEventListener("click", async () => {
      const addrs = (d.invite?.addrs?.length ? d.invite.addrs : d.data?.addrs) || [];
      if (!addrs.length) return;
      const ok = await copyText(addrs.map((a) => String(a).replace(/^https?:\/\//, "")).join(" · "));
      toast(ok ? tx("peer.copiedAddrs", "已复制直连地址") : tx("common.copyFailed", "复制失败"), ok ? undefined : "attn");
    });
    $("#peer-adv-copy-code")?.addEventListener("click", async () => {
      if (!d.invite?.invite_code) return;
      // Same first-run guard as the primary copy CTA: an unconfirmed auto
      // name should be recognized before the invite code is copied.
      if (d.data?.name_auto === true) {
        openNameEditor();
        nudgePeerNameHint();
        toast(tx("peer.nameGuideToast", "先填个好认的名字吧，狗友更容易认出你"));
        return;
      }
      const ok = await copyText(d.invite.invite_code);
      toast(ok ? tx("peer.copiedCode", "已复制邀请码") : tx("common.copyFailed", "复制失败"), ok ? undefined : "attn");
    });
    $("#peer-reset-ask")?.addEventListener("click", () => {
      d.resetConfirm = true;
      patchPeerQRCard();
    });
    $("#peer-reset-cancel")?.addEventListener("click", () => {
      d.resetConfirm = false;
      patchPeerQRCard();
    });
    $("#peer-reset-do")?.addEventListener("click", () => {
      ensurePeerInvite(true);
    });

    // Default reception & Add Friend reception custom popover triggers
    bindPeerPopoverTrigger($("#peer-default-mode-btn"), "#peer-mode-popover", () => {
      d.activeModeTarget = { kind: "default", triggerEl: $("#peer-default-mode-btn") };
      populatePeerModePopover(d.activeModeTarget);
    });
    bindPeerPopoverTrigger($("#peer-add-mode-btn"), "#peer-mode-popover", () => {
      d.activeModeTarget = { kind: "add", triggerEl: $("#peer-add-mode-btn") };
      populatePeerModePopover(d.activeModeTarget);
    });

    // Add Friend scan / image decode / paste / submit
    $("#peer-scan-toggle")?.addEventListener("click", () => {
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
      if (!isPeerSecureContext()) {
        if (isPeerMobileClient()) {
          d.scanNote = "";
          patchPeerScanPanel();
          $("#peer-scan-capture")?.click();
        }
        return;
      }
      if (d.scanning) {
        stopPeerCameraScan();
        patchPeerScanPanel();
      } else {
        startPeerCameraScan();
      }
    });
    $("#peer-scan-img-btn")?.addEventListener("click", () => $("#peer-scan-file")?.click());
    const onPeerScanFileChange = (ev) => {
      const f = ev.target.files?.[0];
      ev.target.value = "";
      if (f) decodePeerQRImage(f);
    };
    $("#peer-scan-file")?.addEventListener("change", onPeerScanFileChange);
    $("#peer-scan-capture")?.addEventListener("change", onPeerScanFileChange);

    const applyPeerPasteRaw = (raw) => {
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return null;
      d.pasteRaw = String(raw ?? "");
      d.pairErr = "";
      d.scanNote = "";
      const parsed = parsePeerInviteClient(d.pasteRaw, d.data?.hub_id);
      if (parsed?.ok && !d.pairName.trim() && parsed.payload?.hub_name) {
        d.pairName = parsed.payload.hub_name;
      }
      patchPeerScanPanel();
      return parsed;
    };

    const pastePeerFromClipboard = async () => {
      if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
      const focusFallback = (note, toastMsg) => {
        d.scanNote = note;
        patchPeerScanPanel();
        const inp = $("#peer-paste-input");
        if (inp) {
          inp.focus();
          try { inp.select?.(); } catch {}
        }
        toast(toastMsg);
      };
      if (typeof navigator === "undefined" || typeof navigator.clipboard?.readText !== "function") {
        focusFallback(tx("peer.pasteUnsupportedNote", "当前浏览器不支持一键读取剪贴板，请长按下方输入框粘贴"), tx("peer.pasteUnsupportedToast", "请长按输入框粘贴邀请码"));
        return;
      }
      try {
        const raw = await navigator.clipboard.readText();
        if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
        const text = String(raw || "").trim();
        if (!text) {
          focusFallback(tx("peer.pasteEmptyNote", "剪贴板为空，请先复制狗友的邀请链接或邀请码"), tx("peer.pasteEmptyToast", "剪贴板为空，请先复制邀请码"));
          return;
        }
        const parsed = applyPeerPasteRaw(text);
        if (parsed?.ok) {
          toast(tx("peer.pasteParsedToast", "已粘贴并识别「{name}」的名片", { name: parsed.payload.hub_name || parsed.payload.hub_id }));
        } else if (parsed?.error) {
          $("#peer-paste-input")?.focus();
        }
      } catch {
        if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
        focusFallback(tx("peer.pasteDeniedNote", "未获取剪贴板权限，请长按下方输入框粘贴"), tx("peer.pasteUnsupportedToast", "请长按输入框粘贴邀请码"));
      }
    };

    $("#peer-paste-btn")?.addEventListener("click", pastePeerFromClipboard);

    $("#peer-paste-input")?.addEventListener("input", (ev) => {
      if (ev.isComposing) {
        d.pasteRaw = ev.target.value;
        d.pairErr = "";
        return;
      }
      applyPeerPasteRaw(ev.target.value);
    });
    $("#peer-pair-name")?.addEventListener("input", (ev) => { d.pairName = ev.target.value; });

    $("#peer-pair-submit")?.addEventListener("click", async () => {
      const parsed = parsePeerInviteClient(d.pasteRaw, d.data?.hub_id);
      if (!parsed?.ok) return;
      d.pairing = true;
      d.pairErr = "";
      patchPeerScanPanel();
      try {
        const res = await api("/api/super/peers/pair", {
          body: { invite_code: parsed.inviteCode || d.pasteRaw.trim(), name: d.pairName.trim(), mode: d.pairMode },
        });
        const pr = await api("/api/super/peers");
        peersPayload = pr;
        if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
        d.data = pr;
        d._dataSig = peerDataSig(pr);
        d.pairing = false;
        d.pasteRaw = "";
        d.pairName = "";
        d.fromInviteLink = false;
        switchPeerTab("friends");
        patchPeerScanPanel();
        toast(res.pending
          ? tx("peer.sentReqToast", "已向「{name}」发送狗友申请", { name: res.peer?.name || tx("peer.short", "狗友") })
          : tx("peer.pairedToast", "已与「{name}」完成双向直连配对", { name: res.peer?.name || tx("peer.short", "狗友") }));
        if (view === "auto" && autoTab === "integrations") loadAuto();
      } catch (err) {
        if (!intModal?.open || intModalKind !== "peers" || intModalDraft !== d) return;
        d.pairing = false;
        d.pairErr = err.message;
        patchPeerScanPanel();
      }
    });
  }

  function bindPeerListEvents(slot) {
    const d = intModalDraft;
    if (!d || intModalKind !== "peers" || !slot) return;

    slot.querySelectorAll("[data-peer-jump-tab]").forEach((btn) => {
      btn.addEventListener("click", () => switchPeerTab(btn.dataset.peerJumpTab));
    });

    slot.querySelectorAll("[data-peer-history]").forEach((btn) => {
      btn.addEventListener("click", () => enterPeerHistory(btn.dataset.peerHistory));
    });

    slot.querySelectorAll("[data-peer-mode-target]").forEach((btn) => {
      bindPeerPopoverTrigger(btn, "#peer-mode-popover", () => {
        d.activeModeTarget = {
          kind: btn.dataset.peerModeTarget,
          peerId: btn.dataset.peerId,
          triggerEl: btn,
        };
        populatePeerModePopover(d.activeModeTarget);
      });
    });

    slot.querySelectorAll("[data-peer-more]").forEach((btn) => {
      bindPeerPopoverTrigger(btn, "#peer-action-popover", () => {
        d.activeActionPeerId = btn.dataset.peerMore;
        populatePeerActionPopover(d.activeActionPeerId);
      });
    });

    // Inline note rename: click the name (or the popover item) to edit;
    // Enter / blur saves, Esc cancels, with the same IME guards as the card
    // name editor so CJK composition is never committed mid-composition.
    slot.querySelectorAll("[data-peer-rename]").forEach((btn) => {
      btn.addEventListener("click", () => startPeerRename(btn.dataset.peerRename));
    });
    slot.querySelectorAll("[data-peer-rename-form]").forEach((form) => {
      const pid = form.dataset.peerRenameForm;
      const inp = form.querySelector("[data-peer-rename-input]");
      const ime = trackIME(inp);
      form.addEventListener("submit", (ev) => {
        ev.preventDefault();
        if (isIMEComposing(ev, ime)) return;
        commitPeerRename(pid, true);
      });
      inp?.addEventListener("keydown", (ev) => {
        if (ev.key === "Escape") {
          ev.preventDefault();
          ev.stopPropagation();
          commitPeerRename(pid, false);
          return;
        }
        if (ev.key === "Enter" && (isIMEComposing(ev, ime) || isPostCompositionSafariEnter(ev, ime))) {
          ev.preventDefault();
        }
      });
      inp?.addEventListener("blur", () => {
        clearTimeout(d.renameBlurTimer);
        d.renameBlurTimer = setTimeout(() => { commitPeerRename(pid, true); }, 80);
      });
    });

    // One-line note subtext on added rows: click the faint line (or its
    // pencil) to edit; Enter / blur saves via PATCH {note}, Esc cancels.
    slot.querySelectorAll("[data-peer-note]").forEach((btn) => {
      btn.addEventListener("click", () => startPeerNote(btn.dataset.peerNote));
    });
    slot.querySelectorAll("[data-peer-note-form]").forEach((form) => {
      const pid = form.dataset.peerNoteForm;
      const inp = form.querySelector("[data-peer-note-input]");
      const ime = trackIME(inp);
      form.addEventListener("submit", (ev) => {
        ev.preventDefault();
        if (isIMEComposing(ev, ime)) return;
        commitPeerNote(pid, true);
      });
      inp?.addEventListener("keydown", (ev) => {
        if (ev.key === "Escape") {
          ev.preventDefault();
          ev.stopPropagation();
          commitPeerNote(pid, false);
          return;
        }
        if (ev.key === "Enter" && (isIMEComposing(ev, ime) || isPostCompositionSafariEnter(ev, ime))) {
          ev.preventDefault();
        }
      });
      inp?.addEventListener("blur", () => {
        clearTimeout(d.noteBlurTimer);
        d.noteBlurTimer = setTimeout(() => { commitPeerNote(pid, true); }, 80);
      });
    });

    // Pending approval cards: the requester name and the seeded note are
    // inline-edited into staged drafts and submitted together with Approve.
    slot.querySelectorAll("[data-peer-pending-rename]").forEach((btn) => {
      btn.addEventListener("click", () => startPendingNameEdit(btn.dataset.peerPendingRename));
    });
    slot.querySelectorAll("[data-peer-pending-name-form]").forEach((form) => {
      const pid = form.dataset.peerPendingNameForm;
      const inp = form.querySelector("[data-peer-pending-name-input]");
      const ime = trackIME(inp);
      form.addEventListener("submit", (ev) => {
        ev.preventDefault();
        if (isIMEComposing(ev, ime)) return;
        commitPendingNameEdit(pid, true);
      });
      inp?.addEventListener("keydown", (ev) => {
        if (ev.key === "Escape") {
          ev.preventDefault();
          ev.stopPropagation();
          commitPendingNameEdit(pid, false);
          return;
        }
        if (ev.key === "Enter" && (isIMEComposing(ev, ime) || isPostCompositionSafariEnter(ev, ime))) {
          ev.preventDefault();
        }
      });
      inp?.addEventListener("blur", () => {
        clearTimeout(d.pendingNameBlurTimer);
        d.pendingNameBlurTimer = setTimeout(() => { commitPendingNameEdit(pid, true); }, 80);
      });
    });

    slot.querySelectorAll("[data-peer-pending-note]").forEach((btn) => {
      btn.addEventListener("click", () => startPendingNoteEdit(btn.dataset.peerPendingNote));
    });
    slot.querySelectorAll("[data-peer-pending-note-form]").forEach((form) => {
      const pid = form.dataset.peerPendingNoteForm;
      const inp = form.querySelector("[data-peer-pending-note-input]");
      const ime = trackIME(inp);
      form.addEventListener("submit", (ev) => {
        ev.preventDefault();
        if (isIMEComposing(ev, ime)) return;
        commitPendingNoteEdit(pid, true);
      });
      inp?.addEventListener("keydown", (ev) => {
        if (ev.key === "Escape") {
          ev.preventDefault();
          ev.stopPropagation();
          commitPendingNoteEdit(pid, false);
          return;
        }
        if (ev.key === "Enter" && (isIMEComposing(ev, ime) || isPostCompositionSafariEnter(ev, ime))) {
          ev.preventDefault();
        }
      });
      inp?.addEventListener("blur", () => {
        clearTimeout(d.pendingNoteBlurTimer);
        d.pendingNoteBlurTimer = setTimeout(() => { commitPendingNoteEdit(pid, true); }, 80);
      });
    });

    slot.querySelectorAll("[data-peer-copy-repair]").forEach((btn) => {
      btn.addEventListener("click", () => copyMyPeerInviteForRepair(btn.dataset.peerName || "", btn, d));
    });

    slot.querySelectorAll("[data-peer-hide-addr]").forEach((btn) => {
      btn.addEventListener("click", () => {
        delete d.showAddrIds[btn.dataset.peerHideAddr];
        patchPeerHeaderAndList();
      });
    });

    slot.querySelectorAll("[data-peer-approve]").forEach((btn) => {
      btn.addEventListener("click", () => runPeerApprove(btn.dataset.peerApprove));
    });

    const runReject = async (pid, block) => {
      d.busyPeerId = pid;
      patchPeerHeaderAndList();
      try {
        await api(`/api/super/peers/${encodeURIComponent(pid)}/reject`, {
          method: "POST",
          body: { block: !!block },
        });
        const pr = await api("/api/super/peers");
        peersPayload = pr;
        if (intModalDraft !== d) return;
        d.data = pr;
        d._dataSig = peerDataSig(pr);
        delete d.approveModes[pid];
        d.busyPeerId = "";
        patchPeerHeaderAndList();
        toast(block ? tx("peer.rejectedBlockToast", "已拒绝申请并拉黑该狗友") : tx("peer.rejectedToast", "已拒绝该狗友申请"));
        if (view === "auto" && autoTab === "integrations") loadAuto();
      } catch (err) {
        if (intModalDraft === d) { d.busyPeerId = ""; patchPeerHeaderAndList(); }
        toast(err.message, "attn");
      }
    };
    slot.querySelectorAll("[data-peer-reject]").forEach((btn) => btn.addEventListener("click", () => runReject(btn.dataset.peerReject, false)));
    slot.querySelectorAll("[data-peer-reject-block]").forEach((btn) => btn.addEventListener("click", () => runReject(btn.dataset.peerRejectBlock, true)));

    slot.querySelectorAll("[data-peer-cancel]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const pid = btn.dataset.peerCancel;
        d.busyPeerId = pid;
        patchPeerHeaderAndList();
        try {
          await api(`/api/super/peers/${encodeURIComponent(pid)}`, { method: "DELETE" });
          const pr = await api("/api/super/peers");
          peersPayload = pr;
          if (intModalDraft !== d) return;
          d.data = pr;
          d._dataSig = peerDataSig(pr);
          d.busyPeerId = "";
          patchPeerHeaderAndList();
          toast(tx("peer.withdrawnToast", "已撤回狗友申请"));
          if (view === "auto" && autoTab === "integrations") loadAuto();
        } catch (err) {
          if (intModalDraft === d) { d.busyPeerId = ""; patchPeerHeaderAndList(); }
          toast(err.message, "attn");
        }
      });
    });

    slot.querySelectorAll("[data-peer-pause]").forEach((sw) => {
      sw.addEventListener("click", () => {
        const pid = sw.dataset.peerPause;
        const curActive = sw.getAttribute("aria-checked") === "true";
        togglePeerPause(pid, curActive);
      });
    });

    slot.querySelector("[data-peer-cancel-revoke]")?.addEventListener("click", () => {
      d.confirmRevokeId = "";
      patchPeerHeaderAndList();
    });

    const runRevoke = async (pid, block) => {
      d.busyPeerId = pid;
      patchPeerHeaderAndList();
      try {
        await api(`/api/super/peers/${encodeURIComponent(pid)}${block ? "?block=1" : ""}`, { method: "DELETE" });
        const pr = await api("/api/super/peers");
        peersPayload = pr;
        if (intModalDraft !== d) return;
        d.data = pr;
        d._dataSig = peerDataSig(pr);
        d.confirmRevokeId = "";
        d.busyPeerId = "";
        patchPeerHeaderAndList();
        toast(block ? tx("peer.removedBlockToast", "已移除并拉黑该狗友") : tx("peer.removedToast", "已移除该狗友"));
        if (view === "auto" && autoTab === "integrations") loadAuto();
      } catch (err) {
        if (intModalDraft === d) { d.busyPeerId = ""; patchPeerHeaderAndList(); }
        toast(err.message, "attn");
      }
    };
    slot.querySelectorAll("[data-peer-do-revoke]").forEach((btn) => btn.addEventListener("click", () => runRevoke(btn.dataset.peerDoRevoke, false)));
    slot.querySelectorAll("[data-peer-do-block]").forEach((btn) => btn.addEventListener("click", () => runRevoke(btn.dataset.peerDoBlock, true)));

    slot.querySelectorAll("[data-peer-unblock]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const hid = btn.dataset.peerUnblock;
        try {
          await api(`/api/super/peers/blocklist/${encodeURIComponent(hid)}`, { method: "DELETE" });
          const pr = await api("/api/super/peers");
          peersPayload = pr;
          if (intModalDraft !== d) return;
          d.data = pr;
          d._dataSig = peerDataSig(pr);
          patchPeerHeaderAndList();
          toast(tx("peer.unblockedToast", "已解除拉黑"));
        } catch (err) { toast(err.message, "attn"); }
      });
    });
  }

