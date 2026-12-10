  // ───────────────────────────── input
  const SEQ = {
    "\r": "enter", "\x7f": "backspace", "\b": "backspace", "\t": "tab", "\x1b": "esc",
    "\x1b[A": "up", "\x1b[B": "down", "\x1b[C": "right", "\x1b[D": "left", "\x1b[Z": "shift+tab",
    "\x1b[H": "home", "\x1b[F": "end", "\x1b[3~": "delete", "\x1b[5~": "pageup", "\x1b[6~": "pagedown",
    "\x1bOA": "up", "\x1bOB": "down", "\x1bOC": "right", "\x1bOD": "left",
  };
  function typeIntoSpecificPane(paneId, data) {
    if (!paneId) return;
    if (SEQ[data]) return sendToTargetPane(paneId, "keys", { keys: [SEQ[data]] });
    if (data.length === 1 && data.charCodeAt(0) < 27) return sendToTargetPane(paneId, "keys", { keys: ["ctrl+" + String.fromCharCode(data.charCodeAt(0) + 96)] });
    sendToTargetPane(paneId, "text", { text: data });
  }
  function typeIntoPane(data) {
    if (!current) return;
    typeIntoSpecificPane(current, data);
  }
  // Keystrokes go out one request at a time, in order; text typed while one
  // is on its way rides along in the next.
  let sendChain = Promise.resolve(), sendTail = null;
  function sendToTargetPane(paneId, kind, body) {
    if (!paneId) return;
    const url = paneURL(paneId, kind);
    if (kind === "text" && sendTail && sendTail.url === url && !sendTail.started) {
      sendTail.body.text += body.text;
      return sendTail.done;
    }
    const op = { url, body, started: false };
    op.done = sendChain = sendChain.then(() => {
      op.started = true;
      if (sendTail === op) sendTail = null;
      return api(url, { body: op.body });
    }).catch((e) => toast(e.message));
    sendTail = kind === "text" ? op : null;
    return op.done;
  }
  function sendToPane(kind, body) {
    return sendToTargetPane(current, kind, body);
  }
  async function sendMessageToPane(paneId, text) {
    if (!paneId) return;
    let v = find(paneId);
    if (!v) {
      try { setLocalState(await api("/api/state")); renderSide(); } catch {}
      v = find(paneId) || { pane_id: paneId, is_agent: false };
    }
    if (!text.trim()) { sendToTargetPane(paneId, "keys", { keys: ["enter"] }); return; }
    try {
      if (v.is_agent) await api(`/api/agents/${encodeURIComponent(paneId)}/prompt`, { body: { text } });
      else await api(paneURL(paneId, "text"), { body: { text, enter: true } });
    } catch (err) {
      throw new Error(err.message.includes("blocked") ? tx("detail.blockedSendErr", "agent 正在等你确认，先处理上面的确认卡片") : err.message);
    }
  }
  const sendKeys = (keys) => sendToPane("keys", { keys });
  const sendText = (text) => sendToPane("text", { text });

  $("#keys").addEventListener("click", (e) => {
    const b = e.target.closest("button");
    if (!b || !current) return;
    if (b.dataset.k) sendKeys([b.dataset.k]); else if (b.dataset.t) sendText(b.dataset.t);
  });
  $("#keys").addEventListener("mousedown", (e) => e.preventDefault());

  let _taMeasureMirror = null;
  function applyNoCollapseTextareaHeight(el, maxH) {
    if (!el) return;
    if (typeof document?.createElement === "function" && typeof getComputedStyle === "function" && el.offsetWidth > 0 && typeof document.body?.appendChild === "function") {
      if (!_taMeasureMirror || !_taMeasureMirror.isConnected) {
        _taMeasureMirror = document.createElement("textarea");
        _taMeasureMirror.setAttribute("aria-hidden", "true");
        _taMeasureMirror.tabIndex = -1;
        _taMeasureMirror.readOnly = true;
        Object.assign(_taMeasureMirror.style, {
          position: "fixed",
          top: "-9999px",
          left: "-9999px",
          visibility: "hidden",
          pointerEvents: "none",
          overflow: "hidden",
          height: "0px",
          minHeight: "0px",
          maxHeight: "none",
          resize: "none",
          contain: "layout style",
        });
        document.body.appendChild(_taMeasureMirror);
      }
      const cs = getComputedStyle(el);
      const ms = _taMeasureMirror.style;
      ms.boxSizing = cs.boxSizing;
      ms.width = el.offsetWidth + "px";
      ms.fontFamily = cs.fontFamily;
      ms.fontSize = cs.fontSize;
      ms.fontWeight = cs.fontWeight;
      ms.fontStyle = cs.fontStyle;
      ms.letterSpacing = cs.letterSpacing;
      ms.paddingTop = cs.paddingTop;
      ms.paddingRight = cs.paddingRight;
      ms.paddingBottom = cs.paddingBottom;
      ms.paddingLeft = cs.paddingLeft;
      ms.borderTopWidth = cs.borderTopWidth;
      ms.borderRightWidth = cs.borderRightWidth;
      ms.borderBottomWidth = cs.borderBottomWidth;
      ms.borderLeftWidth = cs.borderLeftWidth;
      ms.borderStyle = cs.borderStyle;
      ms.lineHeight = cs.lineHeight;
      ms.textIndent = cs.textIndent;
      ms.wordBreak = cs.wordBreak;
      ms.overflowWrap = cs.overflowWrap;
      ms.whiteSpace = cs.whiteSpace;
      _taMeasureMirror.value = el.value;
      const borderExtra = cs.boxSizing === "border-box"
        ? (parseFloat(cs.borderTopWidth) || 0) + (parseFloat(cs.borderBottomWidth) || 0)
        : 0;
      const minH = parseFloat(cs.minHeight) || 0;
      const measured = Math.ceil(_taMeasureMirror.scrollHeight + borderExtra);
      const target = Math.max(minH, Math.min(measured, maxH));
      const next = target + "px";
      if (el.style.height !== next) el.style.height = next;
      return;
    }
    el.style.height = "auto";
    el.style.height = Math.min(el.scrollHeight, maxH) + "px";
  }
  function grow(el) {
    if (!el) return;
    if (el.closest?.(".cbox") && typeof CSS !== "undefined" && CSS.supports?.("field-sizing", "content")) {
      if (el.style.height) el.style.height = "";
      return;
    }
    if (!el.value) {
      if (el.style.height) el.style.height = "";
      return;
    }
    applyNoCollapseTextareaHeight(el, innerHeight * 0.4);
  }
  // Upload files to target machine; paths travel in the message.
  const fmtSize = (n) => n < 1024 ? n + " B" : n < 1 << 20 ? Math.round(n / 1024) + " KB" : (n / 1048576).toFixed(1) + " MB";
  const MAX_UPLOAD_BYTES = 25 * 1024 * 1024;
  const FILE_SVG = '<svg class="fi-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg>';
  const IMG_SVG = '<svg class="fi-ico" viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2.5"/><circle cx="8.5" cy="9.5" r="1.5"/><path d="M21 15l-4.5-4.5L7 20"/></svg>';
  const VIDEO_SVG = '<svg class="fi-ico" viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="5" width="18" height="14" rx="2.5"/><path d="M10 9.5l5 2.5-5 2.5z"/></svg>';
  const EXT_MIME = {
    png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif",
    webp: "image/webp", bmp: "image/bmp", svg: "image/svg+xml", avif: "image/avif",
    ico: "image/x-icon", heic: "image/heic", heif: "image/heif", tif: "image/tiff", tiff: "image/tiff",
  };
  const MIME_EXT = {
    "image/png": ".png", "image/jpeg": ".jpg", "image/jpg": ".jpg", "image/gif": ".gif",
    "image/webp": ".webp", "image/bmp": ".bmp", "image/svg+xml": ".svg", "image/avif": ".avif",
  };
  const extOf = (name) => {
    const m = String(name || "").match(/\.([a-z0-9]{1,8})$/i);
    return m ? m[1].toLowerCase() : "";
  };
  const stemOf = (name) => String(name || "").replace(/\.[^.]+$/, "").toLowerCase();
  const guessMime = (file) => (file?.type || file?._itemType || "").toLowerCase() || EXT_MIME[extOf(file?.name)] || "";
  const isImageFile = (file) => guessMime(file).startsWith("image/");
  const isUnpreviewableImage = (mime) => /^image\/(heic|heif|tiff|x-adobe-dng|vnd\.adobe\.photoshop)$/i.test(mime || "");
  const isHashCacheName = (name) => /^(?:[0-9a-f]{24,64}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|wx_camera_\d+)(?:_[a-z0-9]+)?\.[a-z0-9]{1,8}$/i.test(String(name || "").trim());
  const shortFileName = (name, max = 24) => {
    const s = String(name || tx("up.file", "文件"));
    if (s.length <= max) return s;
    const dot = s.lastIndexOf(".");
    const ext = dot > 0 && s.length - dot <= 8 ? s.slice(dot) : "";
    const stem = ext ? s.slice(0, dot) : s;
    const keep = Math.max(8, max - ext.length - 1);
    const head = Math.ceil(keep * 0.65), tail = keep - head;
    return stem.slice(0, head) + "…" + (tail > 0 ? stem.slice(-tail) : "") + ext;
  };
  const swapExtForMime = (name, mime) => {
    const ext = MIME_EXT[(mime || "").toLowerCase()];
    const base = String(name || "").trim();
    if (!ext) return base || tx("up.pastedImgPng", "粘贴的图片.png");
    if (!base || /^image\.[a-z0-9]+$/i.test(base) || isHashCacheName(base)) return tx("up.pastedImg", "粘贴的图片") + ext;
    if (/\.[a-z0-9]{1,8}$/i.test(base)) return base.replace(/\.[a-z0-9]{1,8}$/i, ext);
    return base + ext;
  };
  function sniffImageMime(buf) {
    if (!buf || buf.byteLength < 4) return "";
    const b = new Uint8Array(buf, 0, Math.min(buf.byteLength, 32));
    if (b.length >= 8 && b[0] === 0x89 && b[1] === 0x50 && b[2] === 0x4e && b[3] === 0x47 && b[4] === 0x0d && b[5] === 0x0a && b[6] === 0x1a && b[7] === 0x0a) return "image/png";
    if (b[0] === 0xff && b[1] === 0xd8 && b[2] === 0xff) return "image/jpeg";
    if (b[0] === 0x47 && b[1] === 0x49 && b[2] === 0x46 && b[3] === 0x38) return "image/gif";
    if (b.length >= 12 && b[0] === 0x52 && b[1] === 0x49 && b[2] === 0x46 && b[3] === 0x46 && b[8] === 0x57 && b[9] === 0x45 && b[10] === 0x42 && b[11] === 0x50) return "image/webp";
    if (b[0] === 0x42 && b[1] === 0x4d) return "image/bmp";
    if ((b[0] === 0x49 && b[1] === 0x49 && b[2] === 0x2a && b[3] === 0x00) || (b[0] === 0x4d && b[1] === 0x4d && b[2] === 0x00 && b[3] === 0x2a)) return "image/tiff";
    return "";
  }
  async function maybeTranscodeToPng(blob, mime) {
    if (!blob || !/^image\/(tiff|bmp)$/i.test(mime || "")) return null;
    if (typeof document === "undefined" || typeof document.createElement !== "function") return null;
    try {
      const canvas = document.createElement("canvas");
      const ctx = canvas?.getContext?.("2d");
      if (!ctx) return null;
      if (typeof createImageBitmap === "function") {
        const bmp = await createImageBitmap(blob);
        canvas.width = bmp.width;
        canvas.height = bmp.height;
        ctx.drawImage(bmp, 0, 0);
        bmp.close?.();
      } else if (typeof URL?.createObjectURL === "function" && typeof Image === "function") {
        const url = URL.createObjectURL(blob);
        try {
          const img = await new Promise((resolve, reject) => {
            const im = new Image();
            im.onload = () => resolve(im);
            im.onerror = reject;
            im.src = url;
          });
          canvas.width = img.naturalWidth || img.width;
          canvas.height = img.naturalHeight || img.height;
          ctx.drawImage(img, 0, 0);
        } finally {
          URL.revokeObjectURL(url);
        }
      } else {
        return null;
      }
      if (!canvas.width || !canvas.height) return null;
      const pngBlob = await new Promise((resolve) => canvas.toBlob?.(resolve, "image/png"));
      if (!pngBlob || !pngBlob.size) return null;
      return pngBlob;
    } catch {
      return null;
    }
  }
  function decodeDataImageUri(uri) {
    const m = String(uri || "").match(/^data:(image\/[a-z0-9.+-]+)((?:;[^,]*)*),([\s\S]+)$/i);
    if (!m) return null;
    const mime = m[1].toLowerCase();
    const isB64 = /;base64$/i.test(m[2] || "");
    const raw = m[3];
    try {
      let bytes;
      if (isB64) {
        const bin = atob(raw.replace(/\s+/g, ""));
        bytes = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
      } else {
        const str = decodeURIComponent(raw);
        bytes = typeof TextEncoder === "function"
          ? new TextEncoder().encode(str)
          : Uint8Array.from(str, (c) => c.charCodeAt(0) & 0xff);
      }
      if (!bytes.byteLength) return null;
      const sniffed = sniffImageMime(bytes.buffer) || (mime === "image/svg+xml" ? mime : "");
      const finalMime = sniffed || mime;
      const ext = MIME_EXT[finalMime] || ".png";
      const name = tx("up.pastedImg", "粘贴的图片") + ext;
      const blob = typeof Blob === "function" ? new Blob([bytes], { type: finalMime }) : { name, size: bytes.byteLength, type: finalMime, _bytes: bytes };
      return { blob, name, type: finalMime, size: bytes.byteLength, sniffed };
    } catch {
      return null;
    }
  }
  function extractHtmlDataImages(html) {
    if (!html || !/data:image\//i.test(html)) return [];
    const out = [], seen = new Set();
    const re = /<img\b[^>]*?\bsrc\s*=\s*(?:"([^"]+)"|'([^']+)')/gi;
    let m;
    while ((m = re.exec(html))) {
      const src = (m[1] || m[2] || "").replace(/&amp;/g, "&").trim();
      if (!/^data:image\//i.test(src) || seen.has(src)) continue;
      seen.add(src);
      const dec = decodeDataImageUri(src);
      if (dec) out.push(dec);
      if (out.length >= 10) break;
    }
    return out;
  }
  const isSyntheticClipImg = (f) => {
    if (!f || !isImageFile(f)) return false;
    const n = String(f.name || "").trim();
    return !n
      || /^(?:image|picture|clipboard|paste|粘贴的图片)(?:[ _-]?\d+)?\.(?:png|jpe?g|webp|gif|bmp|tiff?)$/i.test(n);
  };
  function collectTransferFiles(dt) {
    if (!dt) return [];
    const out = [], seenObj = new Set(), itemKeys = new Set();
    const keyOf = (f) => `${f.name || ""}\0${f.size ?? ""}\0${f.type || f._itemType || ""}\0${f.lastModified ?? ""}`;
    if (dt.items && dt.items.length) {
      for (const item of [...dt.items]) {
        if (item?.kind !== "file") continue;
        try {
          const f = item.getAsFile?.();
          if (f && !seenObj.has(f)) {
            if (!f.type && item.type) {
              try { f._itemType = item.type; } catch {}
            }
            seenObj.add(f);
            itemKeys.add(keyOf(f));
            out.push(f);
          }
        } catch {}
      }
    }
    for (const f of [...(dt.files || [])]) {
      if (!f || seenObj.has(f)) continue;
      if (itemKeys.size && itemKeys.has(keyOf(f))) continue;
      seenObj.add(f);
      out.push(f);
    }
    return out;
  }
  function buildTransferEntries(rawFiles, htmlImgs, source) {
    const htmlCands = (htmlImgs || []).slice(0, 1).map((h) => ({ prebuilt: { ...h, fromHtml: true } }));
    if (!rawFiles.length) {
      return (htmlImgs || []).map((h) => ({ candidates: [{ prebuilt: { ...h, fromHtml: true } }] }));
    }
    if (rawFiles.length === 1) {
      const f = rawFiles[0];
      const extra = (source === "paste" || source === "drop") && isImageFile(f) ? htmlCands : [];
      return [{ candidates: [{ file: f }, ...extra] }];
    }
    if (source === "paste") {
      const imgFiles = rawFiles.filter(isImageFile);
      const otherFiles = rawFiles.filter((f) => !isImageFile(f));
      if (imgFiles.length >= 2) {
        const nonSynth = imgFiles.filter((f) => !isSyntheticClipImg(f));
        const sameStem = new Set(imgFiles.map((f) => stemOf(f.name)).filter(Boolean)).size <= 1;
        const hasHashCache = imgFiles.some((f) => isHashCacheName(f.name));
        if (nonSynth.length <= 1 || sameStem || (hasHashCache && imgFiles.length <= 3)) {
          return [
            { candidates: [...imgFiles.map((f) => ({ file: f })), ...htmlCands] },
            ...otherFiles.map((f) => ({ candidates: [{ file: f }] })),
          ];
        }
      }
    }
    return rawFiles.map((f) => ({ candidates: [{ file: f }, ...(source === "paste" && isImageFile(f) ? htmlCands : [])] }));
  }
  function startReadCandidate(cand, source) {
    if (cand.prebuilt) {
      return Promise.resolve({ ok: true, ...cand.prebuilt, synthetic: true });
    }
    const file = cand.file;
    const mime = guessMime(file) || String(file?._itemType || "").toLowerCase();
    const img = isImageFile(file) || mime.startsWith("image/");
    if ((file?.size || 0) > MAX_UPLOAD_BYTES) {
      return Promise.resolve({ ok: false, reason: "too-large", file });
    }
    const readViaFileReader = () => (typeof FileReader === "function" && typeof Blob === "function" && file instanceof Blob)
      ? new Promise((resolve, reject) => {
        const fr = new FileReader();
        fr.onload = () => resolve(fr.result);
        fr.onerror = () => reject(fr.error || new Error("read-error"));
        fr.readAsArrayBuffer(file);
      })
      : null;
    let bufPromise = null;
    try {
      if (typeof file?.arrayBuffer === "function") {
        bufPromise = Promise.resolve(file.arrayBuffer()).catch((err) => {
          const frp = readViaFileReader();
          if (frp) return frp;
          throw err;
        });
      } else {
        bufPromise = readViaFileReader();
      }
    } catch (err) {
      return Promise.resolve({ ok: false, reason: "unreadable", err, file });
    }
    if (!bufPromise) {
      if ((file?.size || 0) === 0 && (img || source === "paste")) {
        return Promise.resolve({ ok: false, reason: "unreadable", file });
      }
      return Promise.resolve({
        ok: true,
        blob: file,
        name: file?.name || (img ? tx("up.pastedImgPng", "粘贴的图片.png") : tx("up.file", "文件")),
        type: mime,
        size: file?.size || 0,
        sniffed: img ? mime : "",
        synthetic: isSyntheticClipImg(file),
        file,
      });
    }
    return bufPromise.then(async (buf) => {
      const byteLen = buf?.byteLength || 0;
      if (byteLen > MAX_UPLOAD_BYTES) return { ok: false, reason: "too-large", file };
      if (byteLen === 0 && ((file?.size || 0) > 0 || img || source === "paste")) {
        return { ok: false, reason: "unreadable", file };
      }
      const sniffed = sniffImageMime(buf) || (mime === "image/svg+xml" && byteLen > 0 ? mime : "");
      let finalMime = sniffed || mime || "application/octet-stream";
      let blob = typeof Blob === "function" ? new Blob([buf], { type: finalMime }) : file;
      let finalSize = byteLen;
      let finalName = file?.name || (finalMime.startsWith("image/") ? tx("up.pastedImg", "粘贴的图片") + (MIME_EXT[finalMime] || ".png") : tx("up.file", "文件"));
      if (/^image\/(tiff|bmp)$/i.test(finalMime)) {
        const pngBlob = await maybeTranscodeToPng(blob, finalMime);
        if (pngBlob) {
          blob = pngBlob;
          finalMime = "image/png";
          finalSize = pngBlob.size;
          finalName = swapExtForMime(finalName, "image/png");
        }
      }
      return {
        ok: true,
        blob,
        name: finalName,
        type: finalMime,
        size: finalSize,
        sniffed: sniffed || (finalMime === "image/png" ? "image/png" : ""),
        synthetic: isSyntheticClipImg(file),
        file,
      };
    }, (err) => ({ ok: false, reason: "unreadable", err, file }));
  }
  const CLIP_IMG_TYPES = ["image/png", "image/jpeg", "image/webp", "image/gif"];
  async function readClipboardBitmapFallback(baseName) {
    if (typeof navigator === "undefined" || typeof navigator.clipboard?.read !== "function") return null;
    if (window.isSecureContext === false) return null;
    try {
      const items = await navigator.clipboard.read();
      for (const item of items || []) {
        const types = Array.isArray(item?.types) ? item.types : [];
        const imgTypes = [
          ...CLIP_IMG_TYPES.filter((t) => types.includes(t)),
          ...types.filter((t) => typeof t === "string" && t.startsWith("image/") && !CLIP_IMG_TYPES.includes(t)),
        ];
        if (typeof item?.getType !== "function") continue;
        for (const match of imgTypes) {
          try {
            const raw = await item.getType(match);
            if (!raw) continue;
            const buf = typeof raw.arrayBuffer === "function" ? await raw.arrayBuffer() : null;
            const byteLen = buf ? buf.byteLength : (raw.size || 0);
            if (!byteLen || byteLen > MAX_UPLOAD_BYTES) continue;
            const sniffed = buf ? sniffImageMime(buf) : "";
            let finalMime = sniffed || raw.type || match;
            let blob = buf && typeof Blob === "function" ? new Blob([buf], { type: finalMime }) : raw;
            let finalSize = byteLen;
            if (/^image\/(tiff|bmp)$/i.test(finalMime)) {
              const pngBlob = await maybeTranscodeToPng(blob, finalMime);
              if (pngBlob) {
                blob = pngBlob;
                finalMime = "image/png";
                finalSize = pngBlob.size;
              }
            }
            return {
              ok: true,
              blob,
              name: swapExtForMime(baseName || tx("up.pastedImgPng", "粘贴的图片.png"), finalMime),
              type: finalMime,
              size: finalSize,
              sniffed: sniffed || finalMime,
              synthetic: true,
            };
          } catch {}
        }
        if (types.includes("text/html")) {
          try {
            const htmlBlob = await item.getType("text/html");
            const htmlStr = typeof htmlBlob?.text === "function" ? await htmlBlob.text() : "";
            const htmlImgs = extractHtmlDataImages(htmlStr);
            if (htmlImgs.length) {
              const h = htmlImgs[0];
              return { ok: true, ...h, name: swapExtForMime(baseName || h.name, h.type), synthetic: true };
            }
          } catch {}
        }
      }
    } catch {}
    return null;
  }
  function readFailInfo(source, isImg) {
    if (source === "paste") {
      if (isImg && typeof window !== "undefined" && window.isSecureContext === false) {
        return {
          msg: tx("up.staleHttpImg", "剪贴板里的图片已失效（当前为非加密 HTTP，浏览器禁止读取剪贴板位图；请改用本机地址/HTTPS，或直接拖入/选择文件）"),
        tag: tx("up.staleTag", "已失效"),
        };
      }
      return {
        msg: isImg
          ? tx("up.staleImg", "剪贴板里的图片已失效，请重新复制或直接拖入/选择文件")
          : tx("up.staleFile", "剪贴板里的文件已失效，请重新复制或直接拖入/选择文件"),
        tag: tx("up.staleTag", "已失效"),
      };
    }
    return {
      msg: isImg
          ? tx("up.unreadableImg", "无法读取这张图片，可能已被移动或权限受限，请重新选择")
          : tx("up.unreadableFile", "无法读取这个文件，可能已被移动或权限受限，请重新选择"),
        tag: tx("up.readFailTag", "读取失败"),
    };
  }
  function isMachineOnline(id) {
    const mid = String(id || "").trim();
    if (!mid) return true;
    const ms = state.machines || [];
    if (!ms.length) return true;
    const m = ms.find((x) => x.id === mid);
    if (!m) return false;
    return m.local ? !!state.ok : !!m.online;
  }
  function machineOfflineLabel(id) {
    const mid = String(id || "").trim();
    const m = (state.machines || []).find((x) => x.id === mid);
    return (m ? machineDisplay(m) : mid) || mid;
  }
  function isOfflineMachineUploadResp(res) {
    if (!res || res.status !== 503) return false;
    const d = res.data || {};
    if (d.code === "machine_offline") return true;
    const err = String(d.error || "");
    return /未连上\s*Hub|这台电脑现在不在线|machine.*not connected|node offline/i.test(err);
  }
  function friendlyUploadError(err, status, serverErr, hub, serverData = null) {
    const raw = String(serverErr || err?.message || "").trim();
    const hasCJK = /[\u4e00-\u9fff]/.test(raw);
    if (status === 413) return { msg: tx("up.tooBig", "文件太大了（最多 25 MB）"), tag: tx("up.tooBigTag", "过大"), retryable: false };
    if (status === 401 || status === 403) {
      return {
        msg: hub ? tx("up.hubAuthLost", "{hub} 登录已失效，请在「设备」里重新连接", { hub: hub.name }) : tx("up.authLost", "登录已失效，请刷新页面后重试"),
        tag: tx("up.failTag", "失败"),
        retryable: false,
      };
    }
    if (status === 503 && (serverData?.code === "machine_offline" || /未连上\s*Hub|这台电脑现在不在线/i.test(raw))) {
      const mName = machineOfflineLabel(serverData?.machine || "");
      if (mName) {
        return {
          msg: tx("up.machineOffline", "所选执行机器 {machine} 未连上 Hub（可切换机器或检查该机 collie node）", { machine: mName }),
          tag: tx("up.failTag", "失败"),
          retryable: true,
        };
      }
    }
    if (hasCJK) return { msg: raw, tag: tx("up.failTag", "失败"), retryable: true };
    if (status === 408 || status === 504) return { msg: tx("up.timeout", "上传超时，请点重试"), tag: tx("up.timeoutTag", "超时"), retryable: true };
    if (status === 502 || status === 503) return { msg: tx("up.unavailable", "服务正在重启或暂时不可用，请稍后重试"), tag: tx("up.failTag", "失败"), retryable: true };
    if (status >= 500) return { msg: tx("up.serverErr", "服务暂时出错了，请稍后重试"), tag: tx("up.failTag", "失败"), retryable: true };
    if (status >= 400) return { msg: tx("up.rejected", "上传请求被拒绝，请重试"), tag: tx("up.failTag", "失败"), retryable: true };
    if (typeof navigator !== "undefined" && navigator.onLine === false) {
      return { msg: tx("up.offline", "网络已断开，连上网络后点重试"), tag: tx("up.offlineTag", "断网"), retryable: true };
    }
    if (err?.name === "AbortError" || /timeout|timed out/i.test(raw)) {
      return { msg: tx("up.timeout", "上传超时，请点重试"), tag: tx("up.timeoutTag", "超时"), retryable: true };
    }
    if (/failed to fetch|load failed|networkerror|network request failed|fetch failed|err_|net::/i.test(raw)) {
      return { msg: tx("up.netInterrupted", "网络中断或服务正在重启，请点重试"), tag: tx("up.failTag", "失败"), retryable: true };
    }
    return { msg: tx("up.failed", "上传失败，请稍后重试"), tag: tx("up.failTag", "失败"), retryable: true };
  }
  const fileErrHint = (files) => files.some((f) => f.err && f.retryable && f.blob)
    ? tx("up.pendingRetry", "有附件没传上去，点重试或移除后再发")
    : tx("up.pendingRemove", "有附件没传上去，移除后再发");

  const hasDragFiles = (dt) => {
    const t = dt?.types;
    if (!t) return false;
    return typeof t.includes === "function" ? t.includes("Files") : Array.from(t).includes("Files");
  };
  function seedUploadedThumbs(files) {
    for (const f of files || []) {
      if (f?.path && f.isImage && f.blob && !f.thumbFailed && !isUnpreviewableImage(f.mime) && !thumbs.has(f.path)) {
        try {
          const u = URL.createObjectURL(f.blob);
          thumbs.set(f.path, u);
          thumbMeta.set(f.path, { size: f.size || 0, machine: f.machine || "", path: f.path });
          invalidateMdCacheForImage(f.path);
          for (const el of document.querySelectorAll(".thumb[data-img] img:not([src])")) {
            if (el.parentElement?.dataset?.img === f.path) {
              applyThumbSrc(el, u, f.path);
              el.parentElement.classList.remove("broken");
            }
          }
        } catch {}
      }
    }
  }

  let fileChipSeq = 0;
  function xhrUploadOnce(url, blob, { hub = null, onProgress = null, onUploadLoad = null, setAbort = null } = {}) {
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      let done = false;
      const finish = (fn, val) => {
        if (done) return;
        done = true;
        setAbort?.(null);
        fn(val);
      };
      setAbort?.({
        abort() {
          if (done) return;
          try { xhr.abort(); } catch {}
          const err = new Error("aborted");
          err.name = "AbortError";
          err.aborted = true;
          finish(reject, err);
        },
      });
      xhr.open("POST", url, true);
      xhr.withCredentials = !hub;
      if (hub) xhr.setRequestHeader("Authorization", "Bearer " + hub.token);
      if (xhr.upload) {
        xhr.upload.onprogress = (ev) => {
          if (done || !onProgress) return;
          onProgress(ev);
        };
        xhr.upload.onload = () => {
          if (done || !onUploadLoad) return;
          onUploadLoad();
        };
      }
      xhr.onload = () => {
        const status = xhr.status || 0;
        if (status === 0) {
          finish(reject, new TypeError("NetworkError"));
          return;
        }
        let data = {};
        if (xhr.responseText) {
          try { data = JSON.parse(xhr.responseText); } catch {}
        }
        finish(resolve, {
          ok: status >= 200 && status < 300,
          status,
          statusText: xhr.statusText || "",
          data,
        });
      };
      xhr.onerror = () => finish(reject, new TypeError("NetworkError"));
      xhr.ontimeout = () => {
        const err = new Error("timeout");
        err.name = "AbortError";
        finish(reject, err);
      };
      xhr.onabort = () => {
        const err = new Error("aborted");
        err.name = "AbortError";
        err.aborted = true;
        finish(reject, err);
      };
      try {
        xhr.send(blob);
      } catch (err) {
        finish(reject, err);
      }
    });
  }
  async function authUpload(up, blob, opts = {}) {
    if (typeof XMLHttpRequest !== "function") {
      const ctrl = typeof AbortController === "function" ? new AbortController() : null;
      opts.setAbort?.(ctrl);
      const init = {
        method: "POST",
        body: blob,
        credentials: up.hub ? "omit" : "same-origin",
        headers: up.hub ? { Authorization: "Bearer " + up.hub.token } : {},
      };
      if (ctrl) init.signal = ctrl.signal;
      try {
        const res = await authFetch(up.url, init, !!up.hub);
        const data = await res.json().catch(() => ({}));
        return { ok: !!res.ok, status: res.status || 0, statusText: res.statusText || "", data };
      } finally {
        opts.setAbort?.(null);
      }
    }
    let res = await xhrUploadOnce(up.url, blob, { ...opts, hub: up.hub });
    if (!up.hub && res.status === 401 && !opts.isAborted?.()) {
      const st = await restoreSessionState();
      if (st === "ok") {
        opts.onReset?.();
        res = await xhrUploadOnce(up.url, blob, { ...opts, hub: up.hub });
      } else if (st === "transient") {
        setConnDotState(false);
        scheduleSessionAutoRecover();
        const err = new Error(tx("common.networkLost", "网络连接中断，请检查服务是否在线后重试"));
        err.transient = true;
        err.status = 503;
        throw err;
      }
    }
    if (!up.hub && (res.status === 401 || res.status === 403)) {
      clearSnapCache();
    }
    return res;
  }

  function parseSafePastedHttpUrl(rawHref) {
    const cleaned = String(rawHref || "").replace(/[\u0000-\u001f\u007f]+/g, "").trim();
    if (!/^https?:\/\/[^\/\s]/i.test(cleaned)) return null;
    let parsed;
    try {
      parsed = new URL(cleaned);
    } catch {
      return null;
    }
    if ((parsed.protocol !== "http:" && parsed.protocol !== "https:") || !parsed.hostname) return null;
    return { raw: cleaned, parsed };
  }
  function encodeMarkdownUrl(url) {
    const s = String(url || "").replace(/[\s<>"]/g, (ch) => (ch === " " ? "%20" : encodeURIComponent(ch)));
    const openStack = [];
    const bad = new Set();
    for (let i = 0; i < s.length; i++) {
      const ch = s[i];
      if (ch === "(") openStack.push(i);
      else if (ch === ")") {
        if (openStack.length) openStack.pop();
        else bad.add(i);
      }
    }
    for (let i = 0; i < openStack.length; i++) bad.add(openStack[i]);
    if (!bad.size) return s;
    let out = "";
    for (let i = 0; i < s.length; i++) {
      out += bad.has(i) ? (s[i] === "(" ? "%28" : "%29") : s[i];
    }
    return out;
  }
  function stripPastedZeroWidth(s) {
    let out = String(s || "").replace(/[\u200B\u200C\u2060\uFEFF]/g, "");
    if (!out.includes("\u200D")) return out;
    const cps = [...out];
    const kept = [];
    const isEmojiCp = (cp) => {
      const v = cp ? cp.codePointAt(0) : 0;
      return v >= 0x2600 && (v <= 0x27BF || v >= 0x1F000 || v === 0xFE0F);
    };
    for (let i = 0; i < cps.length; i++) {
      if (cps[i] === "\u200D" && !(isEmojiCp(cps[i - 1]) && isEmojiCp(cps[i + 1]))) continue;
      kept.push(cps[i]);
    }
    return kept.join("");
  }
  function isLabelEquivalentToUrl(label, rawHref, parsedUrl) {
    const l = String(label || "").trim();
    const h = String(rawHref || "").trim();
    if (!l || !h) return false;
    if (l === h) return true;
    const stripSlash = (x) => x.replace(/\/+$/, "");
    if (stripSlash(l) === stripSlash(h)) return true;
    if (parsedUrl) {
      try {
        const lu = new URL(l);
        if (lu.href === parsedUrl.href || stripSlash(lu.href) === stripSlash(parsedUrl.href)) return true;
      } catch {}
    }
    return false;
  }
  function extractPastedRichLinks(html, plain) {
    const rawHtml = String(html || "");
    if (!rawHtml || !/<a\b/i.test(rawHtml) || typeof DOMParser !== "function") return null;
    let doc;
    try {
      doc = new DOMParser().parseFromString(rawHtml, "text/html");
    } catch {
      return null;
    }
    if (!doc || !doc.body) return null;

    const skipTags = new Set(["IMG", "SVG", "SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "HEAD", "META", "LINK", "TITLE", "IFRAME", "OBJECT", "EMBED"]);
    const blockTags = new Set(["BODY", "P", "DIV", "LI", "UL", "OL", "BLOCKQUOTE", "H1", "H2", "H3", "H4", "H5", "H6", "TR", "TABLE", "THEAD", "TBODY", "TFOOT", "SECTION", "ARTICLE", "HEADER", "FOOTER", "MAIN", "NAV", "ASIDE", "PRE", "HR", "DT", "DD", "DL", "FIGURE", "FIGCAPTION"]);
    const cellTags = new Set(["TD", "TH"]);

    const nextNonCommentSibling = (node) => {
      const parent = node?.parentNode;
      const kids = parent?.childNodes;
      if (!kids || !kids.length) return null;
      let found = false;
      for (let i = 0; i < kids.length; i++) {
        if (!found) {
          if (kids[i] === node) found = true;
          continue;
        }
        if (kids[i]?.nodeType !== 8) return kids[i];
      }
      return null;
    };

    const extractAnchorRawText = (anchorEl) => {
      let buf = "";
      const walkInner = (node) => {
        if (!node) return;
        if (node.nodeType === 3) {
          buf += node.nodeValue || "";
          return;
        }
        if (node.nodeType !== 1) return;
        const tag = String(node.tagName || "").toUpperCase();
        if (skipTags.has(tag)) return;
        if (tag === "BR") {
          buf += " ";
          return;
        }
        const isBlk = blockTags.has(tag);
        if (isBlk && buf && !/[\s\u00A0]$/.test(buf)) buf += " ";
        const kids = node.childNodes || [];
        for (let i = 0; i < kids.length; i++) walkInner(kids[i]);
        if (isBlk && buf && !/[\s\u00A0]$/.test(buf)) buf += " ";
      };
      const kids = anchorEl.childNodes || [];
      for (let i = 0; i < kids.length; i++) walkInner(kids[i]);
      return buf;
    };

    let out = "";
    let pendingBreak = false;
    let pendingCellTab = false;
    let afterLinkTrailSpace = false;
    const validLinks = [];

    const flushSeparators = () => {
      if (pendingBreak && out) {
        out += "\n";
        pendingBreak = false;
        pendingCellTab = false;
        afterLinkTrailSpace = false;
      } else if (pendingCellTab && out && !out.endsWith("\n")) {
        out += "\t";
        pendingCellTab = false;
        afterLinkTrailSpace = false;
      }
    };

    const walk = (node, inPre) => {
      if (!node) return;
      if (node.nodeType === 3) {
        let text = String(node.nodeValue || "").replace(/\r\n?/g, "\n");
        if (!text) return;
        if (inPre) {
          flushSeparators();
          out += text;
          afterLinkTrailSpace = false;
          return;
        }
        text = text.replace(/\u00A0/g, " ").replace(/[\u200B\uFEFF]/g, "");
        if (!text) return;
        const parentTag = String(node.parentNode?.tagName || "").toUpperCase();
        const nextSib = nextNonCommentSibling(node);
        const nextTag = nextSib?.nodeType === 1 ? String(nextSib.tagName || "").toUpperCase() : "";
        const atBlockStart = !out || out.endsWith("\n") || pendingBreak;
        const atBlockEnd = blockTags.has(nextTag) || (!nextSib && blockTags.has(parentTag));
        if (/^[\t\n ]+$/.test(text) && text.includes("\n")) {
          if (atBlockStart || atBlockEnd) return;
          text = " ";
        } else if (text.includes("\n")) {
          if (atBlockStart) text = text.replace(/^\n[\t ]*/, "");
          if (atBlockEnd) text = text.replace(/\n[\t ]*$/, "");
          if (!text) return;
        }
        if (afterLinkTrailSpace && text.startsWith(" ")) {
          text = text.slice(1);
          afterLinkTrailSpace = false;
          if (!text) return;
        }
        flushSeparators();
        out += text;
        afterLinkTrailSpace = false;
        return;
      }
      if (node.nodeType !== 1) return;
      const tag = String(node.tagName || "").toUpperCase();
      if (skipTags.has(tag)) return;
      if (tag === "BR") {
        flushSeparators();
        out += "\n";
        pendingBreak = false;
        afterLinkTrailSpace = false;
        return;
      }
      if (tag === "A" && !inPre) {
        const cleanedText = stripPastedZeroWidth(extractAnchorRawText(node)).replace(/[\u00A0\r\n\t ]+/g, " ");
        const label = cleanedText.trim();
        if (!label) return;
        const lead = cleanedText.startsWith(" ") ? " " : "";
        const trail = cleanedText.endsWith(" ") && cleanedText.length > 1 ? " " : "";
        const urlInfo = parseSafePastedHttpUrl(node.getAttribute?.("href") || "");
        flushSeparators();
        if (lead && !out.endsWith(" ") && !out.endsWith("\n")) out += lead;
        if (!urlInfo) {
          out += label;
        } else {
          const encodedHref = encodeMarkdownUrl(urlInfo.raw);
          validLinks.push({ raw: urlInfo.raw, encoded: encodedHref, parsedHref: urlInfo.parsed.href, parsed: urlInfo.parsed });
          if (isLabelEquivalentToUrl(label, urlInfo.raw, urlInfo.parsed)) {
            out += encodedHref;
          } else {
            const escapedLabel = label.replace(/([\[\]])/g, "\\$1");
            out += `[${escapedLabel}](${encodedHref})`;
          }
        }
        if (trail) {
          out += trail;
          afterLinkTrailSpace = true;
        } else {
          afterLinkTrailSpace = false;
        }
        return;
      }
      const isPre = inPre || tag === "PRE";
      const isBlock = blockTags.has(tag) && node !== doc.body;
      const isCell = cellTags.has(tag);
      if (isBlock && out && !out.endsWith("\n")) pendingBreak = true;
      const kids = node.childNodes || [];
      for (let i = 0; i < kids.length; i++) walk(kids[i], isPre);
      if (isBlock && out && !out.endsWith("\n")) pendingBreak = true;
      else if (isCell && out && !out.endsWith("\n")) pendingCellTab = true;
    };

    const rootKids = doc.body.childNodes || [];
    for (let i = 0; i < rootKids.length; i++) walk(rootKids[i], false);

    if (!validLinks.length || !out) return null;
    const plainStr = String(plain || "");
    if (plainStr) {
      const urlCharRe = /[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=-]/;
      const isInPlain = (item) => {
        if (plainStr.includes(item.raw) || plainStr.includes(item.encoded) || (item.parsedHref && plainStr.includes(item.parsedHref))) return true;
        if (item.raw.endsWith("/") && item.parsed.pathname === "/" && !item.parsed.search && !item.parsed.hash) {
          const noTrail = item.raw.slice(0, -1);
          let idx = plainStr.indexOf(noTrail);
          while (idx >= 0) {
            const nextCh = plainStr[idx + noTrail.length] || "";
            if (!nextCh || !urlCharRe.test(nextCh)) return true;
            idx = plainStr.indexOf(noTrail, idx + 1);
          }
        }
        return false;
      };
      if (validLinks.every(isInPlain)) return null;
    }
    return out;
  }
  function insertPastedText(ta, text) {
    if (!ta || ta.readOnly || ta.disabled) return false;
    const converted = String(text ?? "");
    const before = String(ta.value ?? "");
    const start = typeof ta.selectionStart === "number" ? ta.selectionStart : before.length;
    const end = typeof ta.selectionEnd === "number" ? ta.selectionEnd : start;
    const expected = before.slice(0, start) + converted + before.slice(end);
    if (typeof document !== "undefined" && typeof document.execCommand === "function") {
      try {
        if (document.activeElement !== ta && typeof ta.focus === "function") {
          ta.focus({ preventScroll: true });
        }
        if (!document.activeElement || document.activeElement === ta) {
          const ok = document.execCommand("insertText", false, converted);
          if (ok && String(ta.value ?? "") === expected) return true;
        }
      } catch {}
    }
    if (typeof ta.setRangeText === "function") {
      ta.setRangeText(converted, start, end, "end");
    } else {
      ta.value = expected;
      const caret = start + converted.length;
      try { ta.setSelectionRange?.(caret, caret); } catch {}
    }
    try {
      ta.dispatchEvent?.(new Event("input", { bubbles: true }));
    } catch {}
    return true;
  }
  function replaceUserMarkdownLinks(escaped, keep) {
    if (!escaped || !escaped.includes("](")) return escaped;
    let out = "";
    const n = escaped.length;
    for (let i = 0; i < n; ) {
      if (escaped[i] === "[") {
        let j = i + 1;
        let closeBracket = -1;
        while (j < n) {
          const ch = escaped[j];
          if (ch === "\n" || ch === "\r" || ch === "\u0001") break;
          if (ch === "\\" && j + 1 < n && (escaped[j + 1] === "[" || escaped[j + 1] === "]")) {
            j += 2;
            continue;
          }
          if (ch === "[") break;
          if (ch === "]") {
            closeBracket = j;
            break;
          }
          j++;
        }
        if (closeBracket > i + 1 && closeBracket + 1 < n && escaped[closeBracket + 1] === "(") {
          let k = closeBracket + 2;
          let depth = 1;
          let closeParen = -1;
          while (k < n) {
            const ch = escaped[k];
            if (ch === "\n" || ch === "\r" || ch === " " || ch === "\t" || ch === "\u0001") break;
            if (ch === "(") depth++;
            else if (ch === ")") {
              depth--;
              if (depth === 0) {
                closeParen = k;
                break;
              }
            }
            k++;
          }
          if (closeParen > closeBracket + 2) {
            const rawUrlEsc = escaped.slice(closeBracket + 2, closeParen);
            const rawUrl = unesc(rawUrlEsc).replace(/[\u0000-\u001f\u007f]+/g, "").trim();
            const urlInfo = (!/[\s<>"]/.test(rawUrl) ? parseSafePastedHttpUrl(rawUrl) : null);
            if (urlInfo && !isNonUrlLocalHost(urlInfo.parsed.hostname)) {
              const rawLabelEsc = escaped.slice(i + 1, closeBracket);
              const labelRaw = unesc(rawLabelEsc).replace(/\\([\[\]])/g, "$1");
              if (labelRaw.trim()) {
                if (isLabelEquivalentToUrl(labelRaw, urlInfo.raw, urlInfo.parsed)) {
                  const ent = parseGitEntityUrl(urlInfo.raw);
                  if (ent) {
                    out += keep(renderGitEntityPill(urlInfo.raw, ent));
                    i = closeParen + 1;
                    continue;
                  }
                }
                const eu = esc(urlInfo.raw);
                out += keep(`<a class="url" href="${eu}" target="_blank" rel="noopener noreferrer" title="${eu}">${esc(labelRaw)}</a>`);
                i = closeParen + 1;
                continue;
              }
            }
          }
        }
      }
      out += escaped[i];
      i++;
    }
    return out;
  }

  function bindFiles(form, machine, opts = {}) {
    const box = $(".files", form), picker = $('input[type="file"]', form);
    if (!box || !picker) return;
    form._files = [];
    const iconFor = (f) => (f.isImage ? IMG_SVG : VIDEO_EXT.test(f.name || "") || (f.mime || "").startsWith("video/") ? VIDEO_SVG : FILE_SVG);
    const uploadLabelOf = (f) => {
      if (f.err) return f.errTag || tx("up.failTag", "失败");
      if (f.path) return fmtSize(f.size);
      if (f.phase === "processing") return tx("up.processing", "处理中…");
      if (f.determinate) return `${f.pct}%`;
      return tx("up.uploading", "上传中");
    };
    const uploadTipOf = (f) => {
      if (f.err) return f.err;
      if (f.path) return f.path;
      if (f.phase === "processing") return tx("up.processingTip", "已传完，正在等待服务端保存…");
      if (f.determinate) return tx("up.uploadingPct", "上传中 {pct}%", { pct: f.pct });
      return tx("up.uploadingEllipsis", "上传中…");
    };
    const progressScaleOf = (f) => {
      if (f.phase === "processing") return 1;
      if (!f.determinate) return 0;
      return Math.max(0, Math.min(1, Math.round((f.progress || 0) * 1000) / 1000));
    };
    const draw = () => {
      box.hidden = !form._files.length;
      box.innerHTML = form._files.map((f, i) => {
        const busy = !f.err && !f.path;
        const isProc = busy && f.phase === "processing";
        const cls = f.err ? "err" : busy ? (isProc ? "busy is-proc" : "busy") : "";
        const tip = uploadTipOf(f);
        const status = uploadLabelOf(f);
        const media = (f.thumb && !f.thumbFailed)
          ? `<img class="fi-thumb" src="${f.thumb}" alt="" data-fi="${i}">`
          : iconFor(f);
        const retryBtn = (f.err && f.retryable && f.blob)
          ? `<button type="button" class="retry" data-retry="${i}" title="${esc(tx("up.retryTitle", "重新上传"))}" aria-label="${esc(tx("up.retryAria", "重新上传 {name}", { name: f.name }))}">${esc(tx("common.retry", "重试"))}</button>`
          : "";
        const rmTitle = busy ? tx("up.cancelTitle", "取消上传") : tx("common.remove", "移除");
        const rmAria = busy
          ? tx("up.cancelAria", "取消上传 {name}", { name: f.name })
          : tx("up.removeAria", "移除 {name}", { name: f.name });
        let progHtml = "";
        if (busy) {
          const det = !!f.determinate;
          const scale = progressScaleOf(f);
          const pCls = isProc ? "fi-prog is-proc" : det ? "fi-prog" : "fi-prog is-indet";
          const ariaNow = (det || isProc) ? ` aria-valuenow="${isProc ? 100 : f.pct}"` : "";
          const fillStyle = (det || isProc) ? ` style="transform:scaleX(${scale})"` : "";
          progHtml = `<span class="${pCls}" role="progressbar" aria-valuemin="0" aria-valuemax="100"${ariaNow} aria-label="${esc(tip)}"><span class="fi-prog-fill"${fillStyle}></span></span>`;
          f._paintKey = `${f.phase}|${det ? 1 : 0}|${scale}|${status}`;
        } else {
          f._paintKey = "";
        }
        return `<span class="file${cls ? " " + cls : ""}" data-fid="${esc(f.id)}" title="${esc(tip)}">${media}<span class="fn">${esc(f.name)}</span><span class="fs">${esc(status)}</span>${retryBtn}<button type="button" class="rm" data-rm="${i}" title="${esc(rmTitle)}" aria-label="${esc(rmAria)}">×</button>${progHtml}</span>`;
      }).join("");
      opts.onChange?.(form._files);
    };
    const patchProgress = (f) => {
      if (f.removed || !f.uploading) return;
      const label = uploadLabelOf(f);
      const scale = progressScaleOf(f);
      const phase = f.phase;
      const det = !!f.determinate;
      const paintKey = `${phase}|${det ? 1 : 0}|${scale}|${label}`;
      if (f._paintKey === paintKey) return;
      f._paintKey = paintKey;
      const chip = box.querySelector?.(`.file[data-fid="${f.id}"]`);
      if (chip && chip.dataset?.fid === f.id) {
        const tip = uploadTipOf(f);
        chip.title = tip;
        chip.classList?.toggle?.("is-proc", phase === "processing");
        const fsEl = chip.querySelector?.(".fs");
        if (fsEl && fsEl.textContent !== label) fsEl.textContent = label;
        const progEl = chip.querySelector?.(".fi-prog");
        if (progEl) {
          progEl.classList?.toggle?.("is-indet", !det && phase !== "processing");
          progEl.classList?.toggle?.("is-proc", phase === "processing");
          progEl.setAttribute?.("aria-label", tip);
          if (det || phase === "processing") {
            progEl.setAttribute?.("aria-valuenow", String(phase === "processing" ? 100 : f.pct));
          } else {
            progEl.removeAttribute?.("aria-valuenow");
          }
        }
        const fillEl = chip.querySelector?.(".fi-prog-fill");
        if (fillEl?.style) {
          if (det || phase === "processing") fillEl.style.transform = `scaleX(${scale})`;
          else fillEl.style.transform = "";
        }
        return;
      }
      draw();
    };
    let lastOfflineFallbackToastAt = 0;
    const notifyOfflineFallback = (offlineId) => {
      const now = Date.now();
      if (now - lastOfflineFallbackToastAt < 1800) return;
      lastOfflineFallbackToastAt = now;
      toast(tx("up.offlineFallbackHub", "{machine} 当前离线，附件已暂存到 Hub 本机", { machine: machineOfflineLabel(offlineId) }));
    };
    const uploadEntry = async (f) => {
      if (f.removed || !f.blob) return;
      f.uploading = true;
      f.phase = "uploading";
      f.progress = 0;
      f.pct = 0;
      f.determinate = false;
      f._paintKey = "";
      f.err = "";
      f.errTag = "";
      f.retryable = false;
      draw();
      let m = machine() || "";
      let fellBackFrom = "";
      if (opts.fallbackToHubOnOffline && m && !isMachineOnline(m)) {
        fellBackFrom = m;
        m = "";
      }
      let activeAbort = null;
      const setAbort = (handle) => {
        activeAbort = handle;
        f.abort = handle;
      };
      const sendTo = async (targetMach) => {
        f.machine = targetMach || "";
        const up = routeReq(`/api/uploads?name=${encodeURIComponent(f.name)}${targetMach ? "&machine=" + encodeURIComponent(targetMach) : ""}`);
        const res = await authUpload(up, f.blob, {
          setAbort,
          isAborted: () => !!f.removed,
          onReset: () => {
            if (f.removed) return;
            f.phase = "uploading";
            f.progress = 0;
            f.pct = 0;
            f.determinate = false;
            patchProgress(f);
          },
          onProgress: (ev) => {
            if (f.removed) return;
            const loaded = Number(ev?.loaded) || 0;
            const total = (ev?.lengthComputable && ev.total > 0)
              ? Number(ev.total)
              : (f.size > 0 && loaded <= f.size * 1.1 ? f.size : 0);
            if (total > 0) {
              const raw = Math.max(0, Math.min(1, loaded / total));
              f.determinate = true;
              if (raw >= 1) {
                f.progress = 1;
                f.pct = 99;
                f.phase = "processing";
              } else {
                f.progress = raw;
                f.pct = Math.min(99, Math.max(0, Math.round(raw * 100)));
                f.phase = "uploading";
              }
            } else {
              f.determinate = false;
              f.phase = "uploading";
            }
            patchProgress(f);
          },
          onUploadLoad: () => {
            if (f.removed || f.path || f.err) return;
            f.determinate = true;
            f.progress = 1;
            f.pct = 99;
            f.phase = "processing";
            patchProgress(f);
          },
        });
        return { up, res };
      };
      try {
        let { up, res } = await sendTo(m);
        if (f.removed) return;
        if (opts.fallbackToHubOnOffline && m && !res.ok && isOfflineMachineUploadResp(res)) {
          fellBackFrom = m;
          m = "";
          ({ up, res } = await sendTo(""));
          if (f.removed) return;
        }
        if (res.status === 401 && !up.hub) {
          const info = friendlyUploadError(null, 401, res.data?.error || res.statusText, up.hub, res.data);
          f.err = info.msg;
          f.errTag = info.tag;
          f.retryable = false;
          f.phase = "error";
          showLogin();
          return;
        }
        const d = res.data || {};
        if (!res.ok) {
          const info = friendlyUploadError(null, res.status, d.error || res.statusText, up.hub, d);
          if (!f.removed) {
            f.err = info.msg;
            f.errTag = info.tag;
            f.retryable = info.retryable && !!f.blob;
            f.phase = "error";
            toast(`${shortFileName(f.name)}：${f.err}`, "attn");
          }
          return;
        }
        if (!f.removed) {
          f.path = d.path;
          f.progress = 1;
          f.pct = 100;
          f.phase = "done";
          if (typeof d.size === "number" && d.size > 0) f.size = d.size;
          if (f.isImage && f.path && f.blob && !thumbs.get(f.path)) {
            try {
              thumbs.set(f.path, URL.createObjectURL(f.blob));
            } catch {}
          }
          if (fellBackFrom) notifyOfflineFallback(fellBackFrom);
        }
      } catch (err) {
        if (f.removed || err?.aborted) return;
        const info = friendlyUploadError(err, 0, "", false);
        f.err = info.msg;
        f.errTag = info.tag;
        f.retryable = info.retryable && !!f.blob;
        f.phase = "error";
        toast(`${shortFileName(f.name)}：${f.err}`, "attn");
      } finally {
        if (f.abort === activeAbort) f.abort = null;
        f.uploading = false;
        if (!f.removed) draw();
      }
    };
    const addEntries = (entries, source = "pick") => {
      let pasteClipReadUsed = false;
      for (const entry of entries) {
        const cands = entry.candidates || [];
        if (!cands.length) continue;
        // Read transient clipboard/drop file handles synchronously.
        const attempts = cands.map((c) => startReadCandidate(c, source));
        const primary = cands.find((c) => c.file && !isSyntheticClipImg(c.file))?.file
          || cands[0].file
          || cands[0].prebuilt;
        const primaryMime = guessMime(primary) || String(primary?._itemType || "").toLowerCase();
        const f = {
          id: "fi" + (++fileChipSeq),
          name: primary?.name || (isImageFile(primary) || primaryMime.startsWith("image/") ? tx("up.pastedImgPng", "粘贴的图片.png") : tx("up.file", "文件")),
          size: primary?.size || 0,
          isImage: isImageFile(primary) || primaryMime.startsWith("image/"),
          thumb: "",
          thumbFailed: false,
          blob: null,
          mime: primaryMime,
          machine: "",
          path: "",
          err: "",
          errTag: "",
          retryable: false,
          uploading: true,
          phase: "preparing",
          progress: 0,
          pct: 0,
          determinate: false,
          _paintKey: "",
          removed: false,
          abort: null,
        };
        f.done = (async () => {
          const results = await Promise.all(attempts);
          if (f.removed) return;
          // 1) Prefer readable clipboardData file items first.
          const goodFile = results.filter((r) => r.ok && !r.fromHtml);
          let winner = goodFile.find((r) => !r.synthetic && r.sniffed)
            || goodFile.find((r) => r.sniffed)
            || goodFile.find((r) => !r.synthetic && !isUnpreviewableImage(r.type))
            || goodFile[0];
          const tooBig = !winner && results.some((r) => r.reason === "too-large");
          // 2) Fallback to navigator.clipboard.read() bitmap.
          if (!winner && !tooBig && source === "paste" && f.isImage && !pasteClipReadUsed) {
            pasteClipReadUsed = true;
            winner = await readClipboardBitmapFallback(f.name);
            if (f.removed) return;
          }
          // 3) Final fallback: text/html data:image/ embedded bitmap.
          if (!winner && !tooBig) {
            winner = results.find((r) => r.ok && r.fromHtml) || null;
          }
          if (!winner) {
            const info = tooBig
              ? { msg: tx("up.tooBig", "文件太大了（最多 25 MB）"), tag: tx("up.tooBigTag", "过大") }
              : readFailInfo(source, f.isImage);
            f.err = info.msg;
            f.errTag = info.tag;
            f.retryable = false;
            f.uploading = false;
            toast(`${shortFileName(f.name)}：${f.err}`, "attn");
            draw();
            return;
          }
          f.blob = winner.blob;
          f.size = winner.size;
          f.mime = winner.type;
          f.isImage = (winner.type || "").startsWith("image/") || f.isImage;
          if (winner.synthetic && results.length > 1) {
            f.name = swapExtForMime(f.name, winner.type);
          } else if (winner.name) {
            f.name = winner.name;
          }
          if (f.isImage && !f.thumbFailed && !isUnpreviewableImage(f.mime)) {
            try { f.thumb = URL.createObjectURL(f.blob); } catch { f.thumb = ""; }
          }
          draw();
          await uploadEntry(f);
        })();
        form._files.push(f);
      }
      draw();
    };
    const add = (list, source = "pick") => addEntries(list.map((file) => ({ candidates: [{ file }] })), source);
    $(".attach", form)?.addEventListener("click", (ev) => {
      ev?.preventDefault?.();
      try { picker.value = ""; } catch {}
      if (typeof picker.showPicker === "function") {
        try { picker.showPicker(); return; } catch {}
      }
      picker.click();
    });
    picker.addEventListener("change", () => {
      add([...picker.files], "pick");
      picker.value = "";
      if (document.activeElement === picker) picker.blur?.();
      reconcileMobileViewportAfterReturn({ afterExternalReturn: true });
    });
    picker.addEventListener("cancel", () => {
      if (document.activeElement === picker) picker.blur?.();
      reconcileMobileViewportAfterReturn({ afterExternalReturn: true });
    });
    box.addEventListener("error", (e) => {
      const img = e.target;
      if (!img || img.tagName !== "IMG") return;
      const idx = +(img.dataset?.fi ?? -1);
      const f = form._files[idx];
      if (f) {
        if (f.thumb) { try { URL.revokeObjectURL(f.thumb); } catch {} f.thumb = ""; }
        f.thumbFailed = true;
        draw();
      } else {
        const wrap = document.createElement("span");
        wrap.innerHTML = IMG_SVG;
        if (wrap.firstElementChild) img.replaceWith(wrap.firstElementChild);
      }
    }, true);
    box.addEventListener("click", (e) => {
      const retryBtn = e.target.closest?.("[data-retry]");
      if (retryBtn) {
        const f = form._files[+retryBtn.dataset.retry];
        if (!f || !f.blob || f.uploading) return;
        f.done = uploadEntry(f);
        return;
      }
      const rmBtn = e.target.closest?.("[data-rm]");
      if (!rmBtn) return;
      const [f] = form._files.splice(+rmBtn.dataset.rm, 1);
      if (f) {
        f.removed = true;
        try { f.abort?.abort(); } catch {}
        if (f.thumb) { try { URL.revokeObjectURL(f.thumb); } catch {} f.thumb = ""; }
        f.blob = null;
      }
      draw();
    });
    const ta = opts.input || $("textarea", form);
    const handlePaste = (e) => {
      const dt = e.clipboardData;
      const rawFiles = collectTransferFiles(dt);
      const html = dt?.getData?.("text/html") || "";
      const plain = dt?.getData?.("text/plain") || "";
      const htmlImgs = extractHtmlDataImages(html);
      if (rawFiles.length) {
        e.preventDefault();
        addEntries(buildTransferEntries(rawFiles, htmlImgs, "paste"), "paste");
        return;
      }
      if (!plain.trim() && htmlImgs.length) {
        e.preventDefault();
        addEntries(buildTransferEntries([], htmlImgs, "paste"), "paste");
        return;
      }
      if (!plain.trim() && /<img\b[^>]*\bsrc\s*=/i.test(html)) {
        e.preventDefault();
        readClipboardBitmapFallback(tx("up.pastedImgPng", "粘贴的图片.png")).then((rec) => {
          if (rec?.ok) addEntries([{ candidates: [{ prebuilt: rec }] }], "paste");
          else toast(tx("up.pasteStaleToast", "剪贴板里的图片已失效或受限，请重新复制或直接拖入/选择文件"), "attn");
        });
        return;
      }
      const richText = extractPastedRichLinks(html, plain);
      if (richText !== null && insertPastedText(ta, richText)) {
        e.preventDefault();
      }
    };
    form._handlePaste = handlePaste;
    ta?.addEventListener("paste", handlePaste);
    form.addEventListener("dragover", (e) => { if (hasDragFiles(e.dataTransfer)) { e.preventDefault(); form.classList.add("drop"); } });
    form.addEventListener("dragleave", (e) => { if (!e.relatedTarget || !form.contains?.(e.relatedTarget)) form.classList.remove("drop"); });
    form.addEventListener("drop", (e) => {
      form.classList.remove("drop");
      const dt = e.dataTransfer;
      const rawFiles = collectTransferFiles(dt);
      const html = dt?.getData?.("text/html") || "";
      const htmlImgs = extractHtmlDataImages(html);
      if (!rawFiles.length && !htmlImgs.length) return;
      e.preventDefault();
      addEntries(buildTransferEntries(rawFiles, htmlImgs, "drop"), "drop");
    });
    form._takeFiles = () => { const taken = form._files; form._files = []; draw(); return taken; };
    form._restoreFiles = (files) => { if (!files?.length) return; form._files = [...files, ...form._files]; draw(); };
    form._revokeFiles = (files) => {
      (files || []).forEach((f) => {
        if (f.thumb) { try { URL.revokeObjectURL(f.thumb); } catch {} f.thumb = ""; }
        f.blob = null;
      });
    };
    form._clearFiles = () => {
      form._files.forEach((f) => { f.removed = true; try { f.abort?.abort(); } catch {} });
      form._revokeFiles(form._files);
      form._files = [];
      draw();
    };
  }
  function formatWithFiles(files, text) {
    if (!files?.length) return text;
    return (text.trim() ? text.trim() + "\n\n" : "") + "附件：\n" + files.map((f) => f.path).join("\n");
  }
  async function withFiles(files, text) {
    if (!files?.length) return text;
    await Promise.all(files.map((f) => f.done));
    if (files.some((f) => f.err)) throw new Error(fileErrHint(files));
    const ready = files.filter((f) => f.path);
    if (ready.length !== files.length) throw new Error(tx("up.failed", "上传失败，请稍后重试"));
    return formatWithFiles(ready, text);
  }
  // Images a Collie message points at (a screenshot a worker took) show
  // under it, so you need not open each one.
  const IMG_PATH = /(?:^|[\s(（`"'：:，、,;；>])((?:~|\/)[^\s`"'()（）<>，、,;；]*\.(?:png|jpe?g|gif|webp|svg))(?=$|[\s)）`"'，。、,;；!?！？])/gim;
  function isLocalDiskPathToken(p) {
    const s = String(p || "").trim();
    if (!s) return false;
    if (s.charAt(0) === "~") return true;
    if (s.charAt(0) === "/") return s.slice(1).includes("/");
    return false;
  }
  function extractImagePaths(t) {
    const clean = stripFencedBlocks(String(t || ""), " ").replace(/!\[[^\]\n]*\]\([^)\n]+\)/g, " ");
    return [...new Set([...clean.matchAll(IMG_PATH)].map((m) => m[1]))]
      .filter(isLocalDiskPathToken)
      .slice(0, 24);
  }
  function imagesIn(t) {
    const ps = extractImagePaths(t);
    return ps.length ? renderMdGallery(ps.map((p) => ({ path: p, alt: "" }))) : "";
  }
  function explicitImagePathSet(files) {
    if (!Array.isArray(files) || !files.length) return null;
    let set = null;
    for (const raw of files) {
      const p = String(raw || "").trim();
      if (!p || /^https?:\/\//i.test(p) || /\/\.collie\/router\/(?:memory|dreams)\//i.test(p)) continue;
      const name = p.split("/").pop() || p;
      if (!IMG_EXT.test(name)) continue;
      if (!set) set = new Set();
      set.add(p.toLowerCase());
    }
    return set;
  }
  function renderCollieBody(t, files = null, peerNote = false) {
    if (peerNote) {
      const clean = String(t ?? "").replace(
        /^(\*\*[^\n]+\*\*\s*发来(?:协查|协助|交接|知会|回信|回执))（#[^）\n]+）\s*·\s*(\*仅留便签)/,
        "$1 · $2"
      );
      return md(clean);
    }
    const excludePathImages = explicitImagePathSet(files);
    return md(t, excludePathImages ? { includePathImages: true, excludePathImages } : { includePathImages: true });
  }
  // Markdown as one plain line, for quotes: no marks, list dashes or breaks.
  const plainLine = (t) => (t || "").split("\n").map((l) => l.replace(/^\s*(?:[-*+]|\d+\.|#+|>)\s+/, "").replace(/^\[!(?:NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*/i, "").replace(/<\/?(?:details(?:\s+open(?:\s*=\s*(?:"(?:open)?"|'(?:open)?'|open))?)?|summary)>/gi, " ").replace(/(?<!\\)<br[ \t]*(?:\/[ \t]*)?>/gi, " ").replace(/^\[[ xX~*!]\]\s+/, "").trim()).filter(Boolean).join(" ")
    .replace(/\\([!"#$%&'()*+,\-.\/:;<=>?@\[\\\]^_`{|}~])/g, "$1")
    .replace(/<kbd>([^<\n]{1,64})<\/kbd>/gi, "$1")
    .replace(MD_MARK_RE, "$1")
    .replace(/\*\*|__|~~|`/g, "").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/[ \t]{2,}/g, " ");
  // A user message's attachments: images as thumbnails, other files by name
  // (not server paths).
  const linkUserFiles = (escaped) => {
    const stash = [];
    const keep = (h) => `\u0001${stash.push(h) - 1}\u0001`;
    let out = replaceUserMarkdownLinks(String(escaped || "").replace(/[\u0000\u0001]/g, ""), keep)
      .replace(URL_RE, (m) => {
        const hit = linkifyUrlMatch(m);
        return hit ? keep(hit.anchor) + hit.suffix : m;
      })
      .replace(FILE_LINE_RE, (m) => {
        const fref = parseFileLineRef(unesc(m));
        return fref ? keep(renderFileLinePill(fref)) : m;
      })
      .replace(FILE_RE, (full, pre, p) => {
        const rawP = unesc(p);
        if (isNonLinkLocalPath(rawP)) return full;
        return `${pre}${keep(renderInlineFilePathLink(rawP, p, false))}`;
      });
    while (out.includes("\u0001")) out = out.replace(/\u0001(\d+)\u0001/g, (_, n) => stash[+n]);
    return out;
  };
  function splitUserAttachmentBlock(raw) {
    let t = String(raw || "");
    let suffix = "";
    const pickCut = t.indexOf("\n\n[The human picked");
    if (pickCut >= 0) {
      suffix = t.slice(pickCut);
      t = t.slice(0, pickCut);
    }
    const looksLikePath = (line) => /^(?:\/|~\/|\.\.?\/|[A-Za-z]:\\)/.test(line);
    let body = t;
    let paths = [];
    const mlIdx = t.lastIndexOf("附件：\n");
    const mlAltIdx = t.lastIndexOf("附件:\n");
    const blockIdx = Math.max(mlIdx, mlAltIdx);
    if (blockIdx >= 0 && (blockIdx === 0 || t[blockIdx - 1] === "\n")) {
      const after = t.slice(blockIdx + 4);
      const cand = after.split("\n").map((p) => p.trim()).filter(Boolean);
      if (cand.length > 0 && cand.every((line) => !line.startsWith("[The human picked"))) {
        body = t.slice(0, blockIdx).trimEnd();
        paths = cand;
      }
    } else {
      const m = t.match(/(?:^|\n)附件[：:][ \t]*((?:\/|~\/)[^\n]*(?:\n(?:\/|~\/)[^\n]*)*)\s*$/);
      if (m && m[1]) {
        const cand = m[1].split("\n").map((p) => p.trim()).filter((line) => line && looksLikePath(line));
        if (cand.length > 0) {
          body = t.slice(0, m.index).trimEnd();
          paths = cand;
        }
      }
    }
    return { body, paths, suffix };
  }
  function parseUserParts(raw) {
    const split = splitUserAttachmentBlock(raw);
    let bodyRaw = split.body;
    const imgs = [];
    const videos = [];
    const files = [];
    const seen = new Set();
    const pushUnique = (rawPath) => {
      const p = String(rawPath || "").trim();
      if (!p) return;
      const k = p.toLowerCase();
      if (seen.has(k)) return;
      seen.add(k);
      if (IMG_EXT.test(p)) imgs.push(p);
      else if (VIDEO_EXT.test(p)) videos.push(p);
      else files.push(p);
    };
    if (bodyRaw.includes("[image:")) {
      bodyRaw = bodyRaw.replace(IMG_TOKEN, (_, p) => {
        if (p) pushUnique(p);
        return "";
      }).replace(/^\n+|\n+$/g, "");
    }
    for (const p of split.paths) pushUnique(p);
    const textHtml = bodyRaw ? linkUserFiles(esc(bodyRaw)) : "";
    const attHtml = files.length
      ? `<div class="att">${files.map((p) => renderUserFileChipHtml(p)).join("")}</div>`
      : "";
    const videoHtml = videos.length
      ? renderVideoGroupHtml(videos, "mine-videos")
      : "";
    return {
      imgs,
      videos,
      files,
      bodyRaw,
      textHtml,
      attHtml,
      videoHtml,
      hasBubbleContent: !!textHtml,
      hasAttachments: !!(imgs.length || videos.length || files.length),
    };
  }
  function renderUserMedia(imgs) {
    if (!imgs.length) return "";
    const gridCls = imgs.length === 1 ? "is-single"
      : (imgs.length === 2 || imgs.length === 4) ? "is-grid-2"
      : "is-grid-3";
    return `<div class="mine-media ${gridCls}" data-count="${imgs.length}"><span class="thumbs">${imgs.map(thumbBtn).join("")}</span></div>`;
  }
  function renderUserAttachments(parts) {
    if (!parts) return "";
    return renderUserMedia(parts.imgs) + (parts.videoHtml || "") + (parts.attHtml || "");
  }
  function userText(t) {
    const parts = parseUserParts(t);
    const imgsHtml = parts.imgs.length ? `<span class="thumbs">${parts.imgs.map(thumbBtn).join("")}</span>` : "";
    return (parts.textHtml || "") + imgsHtml + (parts.videoHtml || "") + (parts.attHtml || "");
  }

  function trackIME(el) {
    if (!el) return null;
    if (el._imeTracker) return el._imeTracker;
    const tracker = { composing: false, lastCompositionEndAt: null };
    el._imeTracker = tracker;
    el.addEventListener("compositionstart", () => { tracker.composing = true; });
    el.addEventListener("compositionend", (ev) => {
      tracker.composing = false;
      tracker.lastCompositionEndAt = (typeof ev?.timeStamp === "number" && ev.timeStamp > 0)
        ? ev.timeStamp
        : performance.now();
    });
    el.addEventListener("blur", () => { tracker.composing = false; });
    return tracker;
  }
  function isIMEComposing(e, tracker) {
    return !!(e?.isComposing || e?.key === "Process" || e?.keyCode === 229 || tracker?.composing);
  }
  function isPostCompositionSafariEnter(e, tracker) {
    if (!tracker || tracker.lastCompositionEndAt === null) return false;
    if (e?.key !== "Enter" || e.shiftKey || e.metaKey || e.ctrlKey || e.altKey) return false;
    const ts = (typeof e.timeStamp === "number" && e.timeStamp > 0) ? e.timeStamp : performance.now();
    return Math.abs(ts - tracker.lastCompositionEndAt) <= 30;
  }

  function bindComposer(form, input, send, machine, opts = {}) {
    if (!form || !input) return null;
    const growFn = opts.grow || grow;
    const btn = opts.sendBtn || $(".send", form);
    let sending = false;
    const hasUploading = () => !!(form._files || []).some((f) => f.uploading || (!f.path && !f.err));
    const syncBtn = () => {
      if (opts.syncSendBtn) opts.syncSendBtn(sending);
      else if (btn) btn.disabled = sending;
      if (btn) btn.classList?.toggle?.("is-wait-upload", !sending && !String(input.value || "").trim() && hasUploading());
    };
    if (machine) {
      bindFiles(form, machine, {
        input,
        fallbackToHubOnOffline: !!opts.fallbackToHubOnOffline,
        onChange: (files) => {
          syncBtn();
          opts.onFilesChange?.(files);
          if (opts.routerTyping) pulseSuperTyping({ hasDraft: !!String(input.value || "").trim(), uploading: hasUploading() });
        },
      });
    }
    const ime = trackIME(input);
    if (btn) {
      // Keep textarea focused & soft keyboard open on Send tap.
      btn.addEventListener("mousedown", (e) => {
        if (document.activeElement === input) e.preventDefault();
      });
      let sendTouch = null;
      btn.addEventListener("touchstart", (e) => {
        if (document.activeElement !== input || e.touches?.length !== 1) {
          sendTouch = null;
          return;
        }
        const t = e.touches[0];
        sendTouch = { id: t.identifier, x: t.clientX, y: t.clientY, moved: false };
      }, { passive: true });
      btn.addEventListener("touchmove", (e) => {
        if (!sendTouch || sendTouch.moved) return;
        const t = [...(e.touches || [])].find((x) => x.identifier === sendTouch.id);
        if (!t || Math.hypot(t.clientX - sendTouch.x, t.clientY - sendTouch.y) > 14) {
          sendTouch.moved = true;
        }
      }, { passive: true });
      btn.addEventListener("touchcancel", () => { sendTouch = null; }, { passive: true });
      btn.addEventListener("touchend", (e) => {
        const st = sendTouch;
        sendTouch = null;
        if (!st || st.moved || e.defaultPrevented || document.activeElement !== input) return;
        const t = [...(e.changedTouches || [])].find((x) => x.identifier === st.id);
        if (t && typeof btn.getBoundingClientRect === "function") {
          const r = btn.getBoundingClientRect();
          if (r.width > 0 && r.height > 0
            && (t.clientX < r.left - 12 || t.clientX > r.right + 12 || t.clientY < r.top - 12 || t.clientY > r.bottom + 12)) {
            return;
          }
        }
        // Prevent touchend default to keep iOS keyboard open.
        e.preventDefault();
        if (sending || btn.disabled) return;
        if (typeof form.requestSubmit === "function") form.requestSubmit();
        else form.dispatchEvent(new Event("submit", { cancelable: true }));
      }, { passive: false });
    }
    input.addEventListener("input", () => {
      growFn(input); syncBtn();
      if (opts.routerTyping) pulseSuperTyping({ hasDraft: !!String(input.value || "").trim(), uploading: hasUploading() });
    });
    if (opts.routerTyping) {
      input.addEventListener("blur", () => {
        if (!String(input.value || "").trim() && !hasUploading()) pulseSuperTyping({ hasDraft: false, uploading: false });
      });
    }
    input.addEventListener("keydown", (e) => {
      if (e.key !== "Enter" || e.shiftKey) return;
      if (isIMEComposing(e, ime)) return;
      if (isPostCompositionSafariEnter(e, ime)) {
        e.preventDefault();
        return;
      }
      const mod = e.metaKey || e.ctrlKey;
      // "mod": Enter makes a new line and ⌘/Ctrl+Enter sends.
      if (prefs.sendKey() === "mod" ? mod : !mod) {
        e.preventDefault();
        if (e.repeat || sending || btn?.disabled) return;
        form.requestSubmit();
      }
    });
    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      if (sending) return;
      const curFiles = form._files || [];
      if (curFiles.some((f) => f.err)) {
        toast(fileErrHint(curFiles), "attn");
        return;
      }
      const draft = input.value;
      if (!draft.trim() && curFiles.some((f) => f.uploading || (!f.path && !f.err))) {
        toast(tx("up.waitUploading", "附件还在上传中，请稍候完成再发送"), "attn");
        return;
      }
      if (!opts.allowEmpty && !draft.trim() && !curFiles.length) return;
      let ctx;
      if (opts.beforeSend) {
        ctx = opts.beforeSend();
        if (ctx === false) return;
      }
      sending = true;
      syncBtn();
      const files = form._takeFiles ? form._takeFiles() : [];
      ime.composing = false;
      if (input.id === "super-input" || input.id === "td-input" || input.id === "wd-input") resetCompositionGuard();
      input.value = "";
      growFn(input);
      try {
        const text = !files.length
          ? (opts.trim ? draft.trim() : draft)
          : files.every((f) => f.path && !f.uploading && !f.err)
            ? formatWithFiles(files, draft)
            : await withFiles(files, draft);
        seedUploadedThumbs(files);
        await send(text, ctx);
        form._revokeFiles?.(files);
      } catch (err) {
        if (draft) {
          input.value = input.value ? draft + "\n" + input.value : draft;
          growFn(input);
        }
        form._restoreFiles?.(files);
        opts.onError?.(ctx);
        toast(err.message, "attn");
      } finally {
        sending = false;
        syncBtn();
      }
    });
    syncBtn();
    return { isSending: () => sending, syncBtn };
  }

  bindComposer($("#composer"), $("#input"), async (text) => {
    if (!current) return;
    let v = find(current);
    if (!v) {
      // The page may be behind (e.g. the hub restarted); look again before giving up.
      try { setLocalState(await api("/api/state")); renderSide(); } catch {}
      v = find(current) || { pane_id: current, is_agent: false };
    }
    if (!text.trim()) { sendKeys(["enter"]); return; }
    try {
      if (v.is_agent) await api(`/api/agents/${encodeURIComponent(current)}/prompt`, { body: { text } });
      else await api(paneURL(current, "text"), { body: { text, enter: true } });
    } catch (err) {
      throw new Error(err.message.includes("blocked") ? tx("detail.blockedSendErr", "agent 正在等你确认，先处理上面的确认卡片") : err.message);
    }
  }, () => (current || "").includes("@") ? current.slice(current.lastIndexOf("@") + 1) : "", { allowEmpty: true });

  // ───────────────────────────── menus
  document.addEventListener("click", (e) => {
    const opener = e.target.closest("[data-menu]");
    const clickedMoreInterrupt = !!e.target.closest?.('#more-menu [data-act="interrupt"]');
    const armingMoreInterrupt = !!(clickedMoreInterrupt && current && !isInterruptArmed("detail", current));
    const prevCollieMenuOpen = collieMenuOpen;
    $$(".menu").forEach((m) => {
      if ((!opener || m.id !== opener.dataset.menu) && !(armingMoreInterrupt && m.id === "more-menu")) {
        if (!m.hidden) m.hidden = true;
      }
    });
    if (!clickedMoreInterrupt && $("#more-menu")?.hidden) disarmInterrupt("detail");
    if (opener) {
      const m = $("#" + opener.dataset.menu);
      const willOpen = opener.dataset.menu === "collie-menu" ? !collieMenuOpen : !!m?.hidden;
      closeCollieThreadsPop({ sync: false });
      if (opener.dataset.menu === "collie-menu" && willOpen && superSearchOpen) {
        closeSuperSearchFn?.(false);
      }
      if (m && m.hidden !== !willOpen) m.hidden = !willOpen;
      if (m?.id === "more-menu" && m.hidden) disarmInterrupt("detail");
      collieMenuOpen = opener.dataset.menu === "collie-menu" ? willOpen : false;
    } else {
      collieMenuOpen = false;
    }
    if (prevCollieMenuOpen !== collieMenuOpen) syncNotebookVisibility();
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      if (collieMenuOpen) {
        closeCollieMenus();
        syncNotebookVisibility();
      }
      const moreMenu = $("#more-menu");
      if (moreMenu && !moreMenu.hidden) {
        moreMenu.hidden = true;
        disarmInterrupt("detail");
      }
    }
  });

  const closingSessionKeys = new Set();
  function removeClosedFromStateSlice(s, matchFn) {
    if (!s) return s;
    const agents = Array.isArray(s.agents) ? s.agents.filter((a) => !matchFn(a)) : [];
    const shells = Array.isArray(s.shells) ? s.shells.filter((a) => !matchFn(a)) : [];
    if (agents.length === (s.agents || []).length && shells.length === (s.shells || []).length) return s;
    return { ...s, agents, shells };
  }
  async function closeLiveSession(opts = {}) {
    const paneHint = String(opts.paneId || opts.pane?.pane_id || "").trim();
    const v = opts.pane || (paneHint ? find(paneHint) : null) || null;
    const workerHint = String(opts.worker || "").trim();
    const byName = getWorkerLookup().byName;
    const supW = opts.supW
      || (v && !v.hub ? findWorkerForAgent(v) : null)
      || (workerHint ? byName.get(workerHint) : null)
      || null;
    const managedWorker = !!(supW && !supW.ended && (!v || !v.hub));
    const workerName = managedWorker ? (supW.name || workerHint) : "";
    const wsId = String(v?.workspace_id || opts.workspaceId || (managedWorker ? (supW?.workspace_id || "") : "")).trim();
    if (!managedWorker && !wsId) return false;
    const key = managedWorker ? ("w:" + workerName) : ("ws:" + wsId);
    if (closingSessionKeys.has(key)) return false;

    const displayName = v
      ? (v.is_agent ? title(v) : (v.workspace_label || wsId || base(tilde(v.cwd))))
      : (workerDisplayName(supW) || workerName || wsId);
    const confirmMsg = managedWorker
      ? tx("worker.stopSessionConfirm", "停止任务「{name}」并关闭会话？里面的后台进程会被结束。", { name: displayName })
      : tx("detail.closeWsConfirm", "关闭会话「{name}」？里面的后台进程会被结束。", { name: displayName });
    if (!confirm(confirmMsg)) return false;

    closingSessionKeys.add(key);
    try {
      if (managedWorker) {
        await api("/api/super/stop", { method: "POST", body: { worker: workerName } });
      } else {
        await api(`/api/workspaces/${encodeURIComponent(wsId)}/close`, { method: "POST", body: {} });
      }
      const targetPaneId = v?.pane_id || paneHint || supW?.pane_id || "";
      const matchClosed = (a) => {
        if (!a) return false;
        if (wsId && a.workspace_id && a.workspace_id === wsId) return true;
        if (targetPaneId && a.pane_id && a.pane_id === targetPaneId) return true;
        if (managedWorker && workerName && !a.hub && a.name === workerName) return true;
        return false;
      };
      if (v?.hub && remote.has(v.hub)) {
        const r = remote.get(v.hub);
        if (r?.state) r.state = removeClosedFromStateSlice(r.state, matchClosed);
        state = mergedState();
      } else {
        const nextLocal = removeClosedFromStateSlice(localState, matchClosed);
        if (nextLocal !== localState) setLocalState(nextLocal);
        state = removeClosedFromStateSlice(state, matchClosed);
      }
      if (managedWorker && workerName && Array.isArray(sup?.workers)) {
        let changedSup = false;
        const nextWorkers = sup.workers.map((x) => {
          if (x && x.name === workerName && !x.ended) {
            changedSup = true;
            return { ...x, ended: true, stopped: true, status: "gone", pane_id: "", workspace_id: "" };
          }
          return x;
        });
        if (changedSup) {
          sup = { ...sup, workers: nextWorkers };
        }
      }
      if (targetPaneId) {
        const seenMap = herdSeenMap();
        const pk = "p:" + targetPaneId;
        if (Object.prototype.hasOwnProperty.call(seenMap, pk)) {
          delete seenMap[pk];
          store.set(HERD_SEEN_STORE_KEY, seenMap);
        }
      }
      renderSide();
      if (managedWorker && view === "collie") renderSuper();
      const drawerMatches = DrawerShell.matchesWorker({ worker: workerName, paneId: targetPaneId, wsId });
      if (drawerMatches) {
        closeWdMoreMenu({ immediate: true });
        closeWdTopicMenu({ immediate: true });
        closeWorkerDrawer();
      }
      const detailMatches = view === "pane" && current && (
        (targetPaneId && current === targetPaneId) ||
        (wsId && !find(current))
      );
      if (detailMatches) {
        if (store.get("last") === location.hash) store.set("last", "#/collie");
        goBack(true);
      }
      toast(managedWorker
        ? tx("worker.stoppedToast", "已停止任务「{name}」", { name: displayName })
        : tx("detail.closedToast", "已关闭会话「{name}」", { name: displayName }));
      return true;
    } catch (err) {
      toast(err.message, "attn");
      return false;
    } finally {
      closingSessionKeys.delete(key);
    }
  }

  document.addEventListener("click", async (e) => {
    const btn = e.target.closest("[data-act]");
    const act = btn?.dataset.act;
    if (!act) return;
    const v = find(current);
    try {
      if (act === "interrupt") {
        const sent = triggerArmedInterrupt("detail", btn, current, () => sendKeys(["ctrl+c"]), { replaceText: true });
        if (!sent) {
          const m = btn.closest?.(".menu");
          if (m) m.hidden = false;
        }
      }
      if (act === "copy" && v) { await copy(v.pane_id); toast(tx("common.copiedText", "已复制 {text}", { text: v.pane_id })); }
      if (act === "shell-here" && v) {
        const r = await api("/api/agents", { body: { kind: "shell", cwd: v.cwd, machine: v.machine || "" } });
        location.hash = "#/p/" + encodeURIComponent(r.pane_id);
      }
      if (act === "close" && v) {
        await closeLiveSession({ pane: v });
      }
      if (act === "router-open") {
        const p = paneOf(ROUTER);
        if (p) location.hash = "#/p/" + encodeURIComponent(p); else toast(tx("collie.asleepHint", "Collie 还在休眠；发一条消息就会唤醒它"));
      }
      if (act === "router-restart") {
        if (!confirm(tx("collie.restartConfirm", "重启 Collie？它会读自己的记忆恢复上下文，排队的消息不会丢。"))) return;
        await api("/api/super/router/restart", { method: "POST", body: {} });
        toast(tx("collie.restarting", "Collie 正在重启"));
      }
      if (act === "router-restart-apply") {
        if (btn.disabled || sup.router?.handover || chpOptimisticHandover) return;
        btn.disabled = true;
        btn.setAttribute("aria-busy", "true");
        let handedOver = false;
        try {
          const res = await api("/api/super/router/restart", { method: "POST", body: { handover: true } });
          if (res && res.mode === "handover") {
            handedOver = true;
            if (typeof res.pct === "number" && sup.router) sup.router.context = res.pct;
            chpStartOptimisticHandover();
            chpSig = "";
            chpPopSig = "";
            renderCollieHead();
            renderRouterPendingBars();
          } else {
            toast(tx("collie.restartingApply", "Collie 正在重启应用新设置"));
          }
          api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
        } catch (err) {
          toast(pendingApplyHandoverErrText(err && err.code, err), "attn");
          api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
        } finally {
          if (!handedOver) {
            btn.disabled = false;
            btn.removeAttribute("aria-busy");
          }
        }
      }
      if (act === "login-retry") {
        if (btn.dataset.busy === "1") return;
        btn.dataset.busy = "1";
        btn.disabled = true;
        const retryLabel = btn.querySelector(".ask-login-retry-label");
        const retryIdleLabel = retryLabel ? retryLabel.textContent : "";
        if (retryLabel) retryLabel.textContent = tx("collie.askLoginRetryBusy", "正在重启，重连中…");
        try {
          await api("/api/super/router/restart", { method: "POST", body: {} });
          toast(tx("collie.askLoginRetryDone", "已触发重启：卡住的登录进程将被结束并重拉，新进程读取最新登录态"));
          api("/api/super").then((d) => {
            sup = normSup(d);
            renderSide();
            renderRouterPendingBars();
            if (view === "collie") renderSuper();
          }).catch(() => {});
          const retryCard = btn.closest(".ask, .ask-card, .router-auth-note");
          if (retryCard) retryCard.dataset.loginRetried = "1";
        } catch (err) {
          toast(err.message, "attn");
          if (retryLabel) retryLabel.textContent = retryIdleLabel;
          btn.dataset.busy = "";
          btn.disabled = false;
        }
        return;
      }
      if (act === "region-retry") {
        if (btn.dataset.busy === "1") return;
        btn.dataset.busy = "1";
        btn.disabled = true;
        const retryLabel = btn.querySelector(".ask-login-retry-label");
        const retryIdleLabel = retryLabel ? retryLabel.textContent : "";
        if (retryLabel) retryLabel.textContent = tx("collie.regionNotice.retryBusy", "正在重试…");
        try {
          await api("/api/super/router/restart", { method: "POST", body: {} });
          toast(tx("collie.regionNotice.retryDone", "已触发重试，排队中的消息将重新投递"));
          api("/api/super").then((d) => {
            sup = normSup(d);
            renderSide();
            renderRouterPendingBars();
            if (view === "collie") renderSuper();
          }).catch(() => {});
          const retryCard = btn.closest(".ask, .ask-card, .router-auth-note");
          if (retryCard) retryCard.dataset.loginRetried = "1";
        } catch (err) {
          toast(err.message, "attn");
          if (retryLabel) retryLabel.textContent = retryIdleLabel;
          btn.dataset.busy = "";
          btn.disabled = false;
        }
        return;
      }
      if (act === "open-engine-pop") {
        onbOpenHeadPop();
        return;
      }
      if (act === "copy-cli-cmd") {
        const cmd = btn.dataset.cmd || "";
        if (!cmd) return;
        const ok = await copyText(cmd);
        reportCopy(btn, ok);
        return;
      }
      if (act === "logout") {
        await doLogout();
      }
      if (act === "test-notify") {
        sendTestNotification();
      }
      if (act === "test-sound") playChime(true);
      if (act === "pause") {
        const cur = ((await fetchSettingsCached()) || {}).settings || {};
        const res = await api("/api/super/settings", { body: { settings: { ...cur, paused: !cur.paused } } });
        cacheSettingsData(res, true);
        toast(cur.paused ? tx("collie.resumedToast", "已恢复投递") : tx("collie.pausedToast", "已暂停投递"));
      }
      if (act === "auto") location.hash = "#/prefs";
      if (act === "open-prefs") location.hash = "#/prefs";
      if (act === "open-mobile-connect") openMobileConnectSheet?.();
      if (act === "quota") window.__collieQuota?.open?.();
    } catch (err) { toast(err.message, "attn"); }
  });

  // ───────────────────────────── launcher
  const sheet = $("#launch");
  const cwdInput = $("#l-cwd");
  const nameInput = $("#l-name");
  const launchModeSeg = $("#launch-mode-seg");
  const launchTabAgent = $("#launch-tab-agent");
  const launchTabShell = $("#launch-tab-shell");
  let nameTouched = false;
  let launchMode = "agent";

  function syncLaunchModeTabs() {
    const isShell = launchMode === "shell";
    if (launchTabAgent) {
      launchTabAgent.setAttribute("aria-selected", isShell ? "false" : "true");
      launchTabAgent.tabIndex = isShell ? -1 : 0;
    }
    if (launchTabShell) {
      launchTabShell.setAttribute("aria-selected", isShell ? "true" : "false");
      launchTabShell.tabIndex = isShell ? 0 : -1;
    }
    const noteEl = $("#launch-note");
    if (noteEl) noteEl.hidden = isShell;
  }
  function setLaunchMode(nextMode) {
    const target = nextMode === "shell" ? "shell" : "agent";
    const changed = launchMode !== target;
    launchMode = target;
    syncLaunchModeTabs();
    markKinds();
    suggestName();
    if (changed) {
      const lb = sheet?.querySelector?.(".sheet-body");
      if (lb) lb.scrollTop = 0;
    }
  }
  launchModeSeg?.addEventListener("click", (e) => {
    const b = e.target?.closest?.("[data-launch-mode]");
    if (!b) return;
    setLaunchMode(b.dataset.launchMode);
  });
  launchModeSeg?.addEventListener("keydown", (e) => {
    if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
    e.preventDefault();
    let next = launchMode;
    if (e.key === "Home") next = "agent";
    else if (e.key === "End") next = "shell";
    else next = launchMode === "agent" ? "shell" : "agent";
    setLaunchMode(next);
    (next === "shell" ? launchTabShell : launchTabAgent)?.focus?.();
  });

  function suggestName() {
    if (!nameTouched) nameInput.value = "";
    // A terminal needs only a computer and a folder.
    const shell = launchMode === "shell";
    $$("#launch .agent-only").forEach((f) => f.hidden = shell);
    const noteEl = $("#launch-note");
    if (noteEl) noteEl.hidden = shell;
    const goBtn = $("#launch-go");
    const selectedAgent = $("input[name=kind]:checked");
    const hasValidAgent = !!(selectedAgent && !selectedAgent.disabled && !selectedAgent.closest?.(".kind-card")?.hidden);
    if (goBtn) {
      goBtn.textContent = shell ? tx("common.open", "打开") : tx("common.start", "启动");
      goBtn.disabled = !shell && !hasValidAgent;
    }
    if (!shell && hasValidAgent) fillLaunchModels();
  }
  // Empty model/effort defers to agent defaults.
  let launchSeq = 0;
  async function fillLaunchModels() {
    const seq = ++launchSeq, kind = $("input[name=kind]:checked")?.value;
    if (!kind) return;
    const mSel = $("#l-model");
    const keep = { model: mSel.value, effort: $("#l-effort").value, key: mSel._key };
    const info = await modelsFor(kind, pickMachine);
    if (seq !== launchSeq) return;
    const same = keep.key === kind + "@" + pickMachine;
    mSel._key = kind + "@" + pickMachine;
    const list = info.models || [];
    const def = defaultModelName(info);
    mSel.innerHTML = `<option value="" data-short="${esc(def ? tx("collie.defaultModelShort", "默认 · {name}", { name: def }) : tx("common.defaultModel", "默认模型"))}" data-sub="${esc(def ? tx("collie.nowModel", "现在是 {name}", { name: def }) : tx("collie.agentOwnSettingShort", "agent 自己的设置"))}">${esc(def ? tx("collie.defaultWithVal", "默认（{val}）", { val: def }) : tx("common.default", "默认"))}</option>` +
      list.map((m) => {
        const disp = friendlyCatalogModelName(m) || m.id;
        return `<option value="${esc(m.id)}" data-sub="${esc(disp && disp !== m.id ? m.id : "")}">${esc(disp)}</option>`;
      }).join("");
    mSel.value = same && list.some((m) => m.id === keep.model) ? keep.model : "";
    fillLaunchEfforts(info, same ? keep.effort : "");
    syncPick(mSel);
  }
  function fillLaunchEfforts(info, want) {
    const kind = $("input[name=kind]:checked")?.value || "";
    const model = $("#l-model").value;
    const eSel = $("#l-effort");
    const effs = effortsFor(info, kind, model);
    const defE = effs.includes(info.default_effort) ? info.default_effort : "";
    eSel.innerHTML = `<option value="" data-short="${esc(tx("effort.chipPrefix", "思考 · {v}", { v: EFFORT_LABEL[defE] || defE || tx("common.default", "默认") }))}">${esc(tx("collie.defaultWithVal", "默认（{val}）", { val: EFFORT_LABEL[defE] || defE || tx("effort.agentOwn", "agent 自己定") }))}</option>` +
        effs.map((e) => `<option value="${esc(e)}" data-short="${esc(tx("effort.chipPrefix", "思考 · {v}", { v: EFFORT_LABEL[e] || e }))}">${esc(EFFORT_LABEL[e] || e)}</option>`).join("");
    eSel.value = effs.includes(want) ? want : "";
    const hide = effs.length === 0;
    eSel.hidden = hide;
    eSel.disabled = hide;
    if (hide && pickOpen === eSel) closePick();
    syncPick(eSel);
  }
  $("#l-model").addEventListener("change", async () => {
    const kind = $("input[name=kind]:checked")?.value || "";
    if (!kind) return;
    fillLaunchEfforts(await modelsFor(kind, pickMachine), $("#l-effort").value);
  });
  let pickMachine = "";
  const recentKey = () => dirRecentKey(pickMachine);
  const launchDirCtrl = enhanceDirInput(cwdInput, { getMachine: () => pickMachine });
  function renderMachinePick() {
    const ms = (state.machines || []).filter((m) => m.local ? state.ok : m.online);
    $("#l-machine-field").hidden = ms.length < 2;
    if (!ms.some((m) => m.id === pickMachine)) pickMachine = ms[0]?.id || "";
    $("#l-machines").innerHTML = ms.map((m) => {
      const alias = String(m.alias || "").trim();
      const raw = String(m.name || "").trim();
      const rawDiffers = alias && raw && raw !== alias;
      // Secondary line: raw hostname when an alias is set, otherwise the
      // "hub" marker for this hub's own machine.
      const sub = rawDiffers ? raw : (m.local ? "hub" : "");
      return `<button type="button" class="${m.id === pickMachine ? "on" : ""}" data-m="${esc(m.id)}" title="${esc(rawDiffers ? tx("dev.renameRawTitle", "自定义名 · 原始名称：{name}（点击修改）", { name: raw }) : machineDisplay(m))}">
      <span class="dot online"></span>${esc(machineDisplay(m))}${sub ? `<small>${esc(sub)}</small>` : ""}</button>`;
    }).join("");
    markKinds();
  }
  let launchPluginsSeq = 0;
  let launchKindUserPicked = false;
  function hydrateLaunchKindIcons() {
    $("#kinds")?.querySelectorAll?.(".kind-ico[data-glyph]").forEach((el) => {
      if (!el.firstElementChild) el.innerHTML = engineGlyph(el.dataset.glyph);
    });
  }
  hydrateLaunchKindIcons();
  function renderLaunchPluginCards() {
    const kindsBox = $("#kinds");
    if (!kindsBox) return;
    hydrateLaunchKindIcons();
    const prevChecked = $("input[name=kind]:checked")?.value || "";
    kindsBox.querySelectorAll(".plugin-kind-card").forEach((el) => el.remove());
    const plugins = standalonePluginsFor(pickMachine);
    for (const p of plugins) {
      const lbl = document.createElement("label");
      lbl.className = "kind-card plugin-kind-card";
      lbl.dataset.pluginKind = p.id;
      const proto = String(p.protocol || "acp").toUpperCase();
      lbl.title = p.installed
        ? `${p.label || p.id} · ${proto} (${p.command})`
        : tx("launch.missingTitle", "这台电脑上没装 {agent}", { agent: p.label || p.id });
      lbl.innerHTML = `<input type="radio" name="kind" value="${esc(p.id)}"${prevChecked === p.id ? " checked" : ""}><span class="kind-ico" aria-hidden="true">${pluginGlyph(p)}</span><b>${esc(p.label || p.id)}</b><small data-cmd="${esc(p.id)}">${esc(p.id)}</small>`;
      kindsBox.appendChild(lbl);
    }
    markKinds();
  }
  async function refreshLaunchPlugins(machine) {
    const seq = ++launchPluginsSeq;
    await loadAgentPlugins(machine || "", true);
    if (seq !== launchPluginsSeq || machine !== pickMachine) return;
    renderLaunchPluginCards();
    if (!launchKindUserPicked && launchMode !== "shell") {
      const wanted = store.get("kind", "claude");
      const radio = $$("input[name=kind]").find((r) => r.value === wanted && !r.disabled && !r.closest?.(".kind-card")?.hidden);
      if (radio) radio.checked = true;
    }
    markKinds();
    suggestName();
  }
  // Hide agents not installed on the selected computer so only usable options appear.
  function markKinds() {
    const have = (state.machines || []).find((m) => m.id === pickMachine)?.agents;
    const plugins = standalonePluginsFor(pickMachine);
    const pluginMap = new Map(plugins.map((p) => [p.id, p]));
    const ovMap = (latestSettingsBase && latestSettingsBase.engine_overrides) || {};
    let installedCount = 0;
    for (const r of $$("input[name=kind]")) {
      const k = r.value === "antigravity" ? "agy" : r.value;
      const card = r.closest(".kind-card"), small = card?.querySelector?.("small");
      if (small) small.dataset.cmd ||= small.textContent;
      const plug = pluginMap.get(r.value);
      if (plug) {
        const missing = !plug.installed;
        r.disabled = missing;
        if (card) {
          card.hidden = missing;
          card.classList.toggle("missing", missing);
          card.title = missing
            ? tx("launch.missingTitle", "这台电脑上没装 {agent}", { agent: plug.label || plug.id })
            : `${plug.label || plug.id} · ${String(plug.protocol || "acp").toUpperCase()} (${plug.command})`;
        }
        if (small) small.textContent = missing ? tx("launch.missingTag", "没装") : small.dataset.cmd;
        if (!missing) installedCount++;
        continue;
      }
      const fileOv = builtinFileOverrideFor(k, pickMachine);
      const settingsOv = ovMap[k] && ovMap[k].command ? ovMap[k] : null;
      const hasOverrideInstalled = (fileOv && fileOv.installed) || !!settingsOv;
      const missing = (k === "windows-codex" && !Array.isArray(have)) || (Array.isArray(have) && k in AGENT_LABEL && !have.includes(k) && !hasOverrideInstalled);
      r.disabled = missing;
      if (card) {
        card.hidden = missing;
        card.classList.toggle("missing", missing);
      }
      const overrideCmd = settingsOv?.command || (fileOv?.command || "");
      const overrideCmdShort = overrideCmd ? (overrideCmd.split(/[\\/]/).filter(Boolean).pop() || overrideCmd) : "";
      if (card) {
        card.title = missing
          ? tx("launch.missingTitle", "这台电脑上没装 {agent}", { agent: AGENT_LABEL[k] })
          : (overrideCmd ? `${AGENT_LABEL[k] || k} (${overrideCmd})` : "");
      }
      if (small) small.textContent = missing ? tx("launch.missingTag", "没装") : (overrideCmdShort || small.dataset.cmd);
      if (!missing) installedCount++;
    }
    const emptyEl = $("#launch-kinds-empty");
    if (emptyEl) emptyEl.hidden = installedCount > 0;
    const curChecked = $("input[name=kind]:checked");
    if (!curChecked || curChecked.disabled || curChecked.closest?.(".kind-card")?.hidden) {
      if (curChecked) curChecked.checked = false;
      const first = $$("input[name=kind]").find((r) => !r.disabled && !r.closest?.(".kind-card")?.hidden);
      if (first) {
        first.checked = true;
        if (launchMode !== "shell") first.dispatchEvent(new Event("change", { bubbles: true }));
      }
    }
  }
  function resetDir() {
    const recent = store.get(recentKey(), []);
    cwdInput.value = recent[0] || "~";
    launchDirCtrl?.refresh();
  }
  $("#l-machines").addEventListener("click", (e) => {
    const b = e.target.closest("[data-m]");
    if (!b) return;
    pickMachine = b.dataset.m;
    store.set("machine", pickMachine);
    renderMachinePick();
    renderLaunchPluginCards();
    resetDir();
    suggestName();
    refreshLaunchPlugins(pickMachine);
  });
  function openLauncher(opts = {}) {
    const mode = opts && typeof opts === "object" ? opts.mode : "";
    launchMode = mode === "shell" ? "shell" : "agent";
    nameTouched = false;
    launchKindUserPicked = launchMode === "shell";
    $("#launch-error").textContent = "";
    $("#l-prompt").value = "";
    pickMachine = store.get("machine", "");
    renderMachinePick();
    renderLaunchPluginCards();
    const recent = store.get(recentKey(), []);
    cwdInput.value = recent[0] || "~";
    const radios = $$("input[name=kind]");
    const savedKind = store.get("kind", "claude");
    const prefer = savedKind && savedKind !== "shell"
      ? radios.find((r) => r.value === savedKind && !r.disabled && !r.closest?.(".kind-card")?.hidden)
      : null;
    const pick = prefer || radios.find((r) => !r.disabled && !r.closest?.(".kind-card")?.hidden);
    if (pick) pick.checked = true;
    syncLaunchModeTabs();
    markKinds();
    suggestName();
    refreshLaunchPlugins(pickMachine);
    launchDirCtrl?.close();
    sheet.showModal();
    const lb = sheet?.querySelector?.(".sheet-body");
    if (lb) lb.scrollTop = 0;
    if (prefs.notify() && "Notification" in window && Notification.permission === "default") Notification.requestPermission();
  }
  sheet.addEventListener("cancel", (e) => {
    if (dirCtx && sheet.contains(dirCtx.input)) {
      e.preventDefault();
      closeDirPick(!narrow());
      return;
    }
    if (pickOpen && sheet.contains(pickOpen)) {
      e.preventDefault();
      closePick(true);
    }
  });
  sheet.addEventListener("close", () => { closePick(); launchDirCtrl?.close(); });
  bindDrawerSheetDrag(
    sheet,
    null,
    [sheet.querySelector(".sheet-head")],
    () => !!sheet?.open && !pickOpen && !dirCtx,
    () => { if (sheet?.open) sheet.close("cancel"); },
    {
      scrollAreas: [sheet.querySelector(".sheet-body")],
      isDialog: true,
      handleClickCloses: false,
      slideOutOnDismiss: true,
      fadeRatio: 0.65,
      fadeMin: 200,
    },
  );
  $("#kinds").addEventListener("change", (e) => {
    if (e.target && e.target.matches && e.target.matches("input[name=kind]")) {
      if (e.isTrusted) launchKindUserPicked = true;
      suggestName();
    }
  });
  nameInput.addEventListener("input", () => { nameTouched = true; });
  $("#launch-form").addEventListener("submit", async (e) => {
    if (e.submitter?.value !== "go") return;
    e.preventDefault();
    launchDirCtrl?.close();
    const shell = launchMode === "shell";
    const checkedRadio = $("input[name=kind]:checked");
    const kind = shell ? "shell" : (checkedRadio && !checkedRadio.disabled ? checkedRadio.value : "");
    if (!kind) return;
    const body = shell ? { kind, cwd: cwdInput.value.trim(), machine: pickMachine }
      : { kind, name: nameInput.value.trim(), cwd: cwdInput.value.trim(), prompt: $("#l-prompt").value, machine: pickMachine,
          model: $("#l-model").value, effort: $("#l-effort").disabled ? "" : $("#l-effort").value };
    const go = $("#launch-go");
    go.disabled = true; go.textContent = shell ? tx("common.opening", "打开中…") : tx("common.starting", "启动中…");
    $("#launch-error").textContent = "";
    try {
      const r = await api("/api/agents", { body });
      if (!shell) store.set("kind", body.kind);
      recordRecentDir(pickMachine, body.cwd);
      sheet.close();
      if (r.warning) toast(r.warning, "attn");
      location.hash = "#/p/" + encodeURIComponent(r.pane_id);
    } catch (err) { $("#launch-error").textContent = err.message; }
    finally { go.disabled = false; go.textContent = shell ? tx("common.open", "打开") : tx("common.start", "启动"); }
  });

  const KB_FLIP_MIN_DELTA = 100;
  const KB_FLIP_MAX_DELTA = 360;
  const KB_FLIP_MS = 240;
  const KB_FLIP_TRANSITION = `transform ${KB_FLIP_MS}ms cubic-bezier(0.32, 0.72, 0, 1)`;
  // Cubic-bezier(0.32, 0.72, 0, 1) evaluator for iOS keyboard glide.
  function easeKbFlip(x) {
    if (x <= 0) return 0;
    if (x >= 1) return 1;
    let t = x;
    for (let i = 0; i < 5; i++) {
      const mt = 1 - t;
      const cx = 3 * mt * mt * t * 0.32 + 3 * mt * t * t * 0 + t * t * t;
      const dx = 3 * mt * mt * 0.32 + 6 * mt * t * (0 - 0.32) + 3 * t * t * (1 - 0);
      if (Math.abs(dx) < 1e-6) break;
      t = Math.min(1, Math.max(0, t - (cx - x) / dx));
    }
    const mt = 1 - t;
    return 3 * mt * mt * t * 0.72 + 3 * mt * t * t * 1 + t * t * t;
  }
  let lastVH = "", lastVWNum = 0, lastVTop = "", setVHRAF = 0, setVHPinRAF = 0;
  let lastNarrow = null, lastBaseH = 0, lastSideLockH = "";
  var lastVHNum = 0, lastFH = 0, narrowBaseH = 0;
  var lastKI = -1, lastKT = -1, lastKbBottom = "", lastIsKbOpen = false;
  var lastBlurAt = 0, kbBlurCheckTimer = 0, kbBlurResetTimer = 0, kbBlurFollowupTimer = 0;
  var kbUnfocusedHealTimer = 0, mobileReturnHealTimer1 = 0, mobileReturnHealTimer2 = 0;
  var staleVVUntilNextFocus = false;
  let rootVHSyncTimer = 0, rootVHStale = false, vvLastHeightTickAt = 0, vvLastShrankAt = 0, vvSettleTimer = 0, vvCapTimer = 0;
  function clearKbFlip(opts = {}) {
    if (kbFlipRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(kbFlipRAF);
    }
    kbFlipRAF = 0;
    if (kbFlipTimer) {
      clearTimeout(kbFlipTimer);
      kbFlipTimer = 0;
    }
    if (kbFlipPrimary && kbFlipOnEnd) {
      kbFlipPrimary.removeEventListener?.("transitionend", kbFlipOnEnd);
      kbFlipPrimary.removeEventListener?.("transitioncancel", kbFlipOnEnd);
    }
    const sc = kbFlipScroller;
    const hadMargin = kbFlipScrollerMargin;
    const pinTop = kbFlipScrollerPinTop;
    const prevEls = kbFlipEls;
    kbFlipPrimary = null;
    kbFlipOnEnd = null;
    kbFlipDir = 0;
    kbFlipFocusedEl = null;
    kbFlipScroller = null;
    kbFlipScrollerStartY = 0;
    kbFlipScrollerTargetY = 0;
    kbFlipScrollerCurY = 0;
    kbFlipScrollerPinTop = -1;
    kbFlipScrollerMargin = false;
    kbFlipBars = [];
    kbFlipBarStartY = 0;
    kbFlipBarCurY = 0;
    kbFlipEls = [];
    for (const el of prevEls) {
      if (!el?.style) continue;
      el.style.transition = "";
      el.style.transform = "";
      el.style.willChange = "";
    }
    if (sc?.style && hadMargin) {
      sc.style.marginBottom = "";
      if (!opts.deferPin && pinTop >= 0 && sc.isConnected) {
        markProgrammaticScroll(140);
        sc.scrollTop = pinTop;
        if (view === "collie" && sc === viewScroller("collie")) syncCollieResizeBaseline();
      }
    }
    $("#app")?.classList?.remove("kb-flip-open");
    if (opts.flushVH) {
      if (rootVHSyncPending) syncRootVHNow(true);
      if (deferredViewportMask && !vvTransitioning) {
        const pending = deferredViewportMask;
        deferredViewportMask = 0;
        scheduleLiveUpdates(pending);
      }
    }
  }
  function startKbFlipTransition(rafNow) {
    kbFlipRAF = 0;
    if (!kbFlipEls.length) {
      clearKbFlip({ flushVH: true });
      return;
    }
    if (kbFlipScroller) {
      let t0 = 0;
      const step = (now) => {
        kbFlipRAF = 0;
        if (!kbFlipEls.length) return;
        const ts = typeof now === "number" && now > 0 ? now : performance.now();
        if (!t0) t0 = ts - 16.67;
        const p = Math.min(1, Math.max(0, (ts - t0) / KB_FLIP_MS));
        if (p >= 1) {
          clearKbFlip({ flushVH: true });
          return;
        }
        const e = easeKbFlip(p);
        kbFlipBarCurY = kbFlipBarStartY * (1 - e);
        const barTr = `translate3d(0, ${kbFlipBarCurY.toFixed(2)}px, 0)`;
        for (const el of kbFlipBars) {
          if (el?.style && el.isConnected) el.style.transform = barTr;
        }
        if (kbFlipScroller?.style && kbFlipScroller.isConnected) {
          kbFlipScrollerCurY = kbFlipScrollerStartY + (kbFlipScrollerTargetY - kbFlipScrollerStartY) * e;
          kbFlipScroller.style.transform = `translate3d(0, ${kbFlipScrollerCurY.toFixed(2)}px, 0)`;
        }
        kbFlipRAF = requestAnimationFrame(step);
      };
      step(typeof rafNow === "number" && rafNow > 0 ? rafNow : performance.now());
      return;
    }
    for (const el of kbFlipEls) {
      if (!el?.style || !el.isConnected) continue;
      el.style.transition = KB_FLIP_TRANSITION;
      el.style.transform = "translate3d(0, 0, 0)";
    }
    kbFlipPrimary = kbFlipEls.find((e) => e?.isConnected) || null;
    if (kbFlipPrimary) {
      kbFlipOnEnd = (ev) => {
        if (ev && ev.target !== kbFlipPrimary) return;
        if (ev && ev.propertyName && ev.propertyName !== "transform") return;
        clearKbFlip({ flushVH: true });
      };
      kbFlipPrimary.addEventListener?.("transitionend", kbFlipOnEnd);
      kbFlipPrimary.addEventListener?.("transitioncancel", kbFlipOnEnd);
    }
    if (kbFlipTimer) clearTimeout(kbFlipTimer);
    kbFlipTimer = setTimeout(() => clearKbFlip({ flushVH: true }), KB_FLIP_MS + 70);
  }
  function readKbFlipPlan(deltaH, pinInfo) {
    if (document.activeElement?.id === "recent-find-input") return null;
    const deltaPx = Math.min(Math.abs(deltaH), KB_FLIP_MAX_DELTA);
    const dir = deltaH > 0 ? 1 : -1;
    const bars = [];
    let scroller = null;
    const pushVis = (arr, el) => {
      if (el && el.style && !el.hidden && el.offsetParent) arr.push(el);
    };
    if (activeThreadRoot) {
      if (tdDrawer?.classList?.contains("is-sheet-opening")) return null;
      pushVis(bars, $("#td-composer"));
      scroller = $("#td-body");
    } else if (activeWorkerKey) {
      if (wdDrawer?.classList?.contains("is-sheet-opening")) return null;
      const wdComp = $("#wd-composer");
      if (wdComp && !wdComp.hidden) pushVis(bars, wdComp);
      else pushVis(bars, $("#wd-peek-foot"));
    } else if (view === "collie") {
      pushVis(bars, $("#super-composer"));
      scroller = $("#super-thread")?.parentElement || null;
    } else if (view === "ext") {
      pushVis(bars, $("#x-composer"));
      pushVis(bars, $("#v-ext")?.querySelector?.(".ext-bar"));
      scroller = $("#x-thread")?.parentElement || null;
    } else if (view === "pane") {
      pushVis(bars, $("#composer"));
      const keysEl = $("#keys");
      if (keysEl && curMode() === "screen") pushVis(bars, keysEl);
    }
    let contentShiftPx = 0;
    let pinScrollTop = -1;
    let barStartY = dir > 0 ? -deltaPx : deltaPx;
    const midOpenReversal = dir > 0 && kbFlipDir < 0 && kbFlipScrollerMargin && scroller && scroller === kbFlipScroller;
    if (scroller && scroller.style && scroller.offsetParent) {
      if (midOpenReversal) {
        // Mid-open dismiss: reverse smoothly from current visual Y.
        contentShiftPx = Math.min(Math.abs(kbFlipScrollerCurY), deltaPx);
        barStartY = Math.min(0, -deltaPx + kbFlipBarCurY);
      } else if (dir > 0) {
        // Keyboard dismiss: compute scrollTop clamp delta without mutating it.
        const oldSH = scroller.scrollHeight;
        const oldCH = scroller.clientHeight;
        const oldST = scroller.scrollTop;
        const newMaxST = Math.max(0, oldSH - (oldCH + deltaH));
        const clampedST = Math.min(oldST, newMaxST);
        contentShiftPx = Math.min(Math.max(0, oldST - clampedST), deltaPx);
      } else if (pinInfo.has(scroller)) {
        // Hold pre-shrink height, GPU-glide up, then commit scrollTop.
        const { sh: oldSH, ch: oldCH, st: oldST } = pinInfo.get(scroller);
        let contentH = oldSH;
        if (oldSH <= oldCH + 1) {
          let childBottom = 0;
          for (const ch of scroller.children || []) {
            if (!ch || ch.hidden || !ch.offsetHeight) continue;
            childBottom = Math.max(childBottom, (ch.offsetTop || 0) + ch.offsetHeight);
          }
          if (childBottom > 0) contentH = childBottom;
        }
        const newCH = Math.max(0, oldCH - Math.abs(deltaH));
        const newMaxST = Math.max(0, contentH - newCH);
        contentShiftPx = Math.min(Math.max(0, newMaxST - oldST), deltaPx);
        pinScrollTop = newMaxST;
      }
    }
    if (contentShiftPx < 2) {
      scroller = null;
      contentShiftPx = 0;
      pinScrollTop = -1;
    }
    if (!bars.length && !scroller) return null;
    return { dir, deltaPx, barStartY, bars, scroller, contentShiftPx, pinScrollTop };
  }
  function beginKbFlip(plan) {
    clearKbFlip({ deferPin: true });
    if (!plan) return;
    const { dir, deltaPx, barStartY, bars, scroller, contentShiftPx, pinScrollTop } = plan;
    kbFlipDir = dir;
    kbFlipFocusedEl = document.activeElement || null;
    const startY = typeof barStartY === "number" ? barStartY : (dir > 0 ? -deltaPx : deltaPx);
    kbFlipBarStartY = startY;
    kbFlipBarCurY = startY;
    kbFlipBars = bars.slice();
    if (dir < 0) $("#app")?.classList?.add("kb-flip-open");
    for (const el of bars) {
      el.style.willChange = "transform";
      el.style.transition = "none";
      el.style.transform = `translate3d(0, ${startY}px, 0)`;
      kbFlipEls.push(el);
    }
    if (scroller && contentShiftPx >= 2) {
      kbFlipScroller = scroller;
      scroller.style.transition = "none";
      if (dir > 0) {
        kbFlipScrollerStartY = -contentShiftPx;
        kbFlipScrollerTargetY = 0;
        kbFlipScrollerCurY = -contentShiftPx;
        scroller.style.transform = `translate3d(0, ${-contentShiftPx}px, 0)`;
        kbFlipScrollerMargin = false;
        kbFlipScrollerPinTop = -1;
      } else {
        kbFlipScrollerStartY = 0;
        kbFlipScrollerTargetY = -contentShiftPx;
        kbFlipScrollerCurY = 0;
        scroller.style.marginBottom = `${-contentShiftPx}px`;
        scroller.style.transform = "translate3d(0, 0px, 0)";
        kbFlipScrollerMargin = true;
        kbFlipScrollerPinTop = pinScrollTop;
      }
      kbFlipEls.push(scroller);
    }
    kbFlipTimer = setTimeout(() => clearKbFlip({ flushVH: true }), KB_FLIP_MS + 110);
    if (typeof requestAnimationFrame === "function") {
      kbFlipRAF = requestAnimationFrame(startKbFlipTransition);
    } else {
      clearKbFlip({ flushVH: true });
    }
  }
  function hasViewportOverlayOpen() {
    return !!(
      activeThreadRoot || activeWorkerKey || notesOpen || superSearchOpen
      || pickOpen || dirCtx
      || ($("#file-view") && !$("#file-view").hidden)
      || ($("#lightbox") && $("#lightbox").open)
      || document.querySelector("dialog[open]")
    );
  }
  function hasWideRootVHOverlayOpen() {
    return !!(superSearchOpen || pickOpen || dirCtx || $("#lightbox")?.open || document.querySelector("dialog[open]"));
  }
  const isIPadTouchDevice = () => {
    const plat = typeof navigator !== "undefined" ? String(navigator.platform || "") : "";
    const ua = typeof navigator !== "undefined" ? String(navigator.userAgent || "") : "";
    const mtp = typeof navigator !== "undefined" ? Number(navigator.maxTouchPoints || 0) : 0;
    if (/iPad|iPhone|iPod/i.test(plat) || /iPad|iPhone|iPod/i.test(ua)) return true;
    return /Mac/i.test(plat) && mtp > 1;
  };
  const isTabletTouchLockEligible = () => isCoarsePrimary() || isIPadTouchDevice();
  function isKeyboardEditableEl(el) {
    if (!el) return false;
    const tag = String(el.tagName || "").toUpperCase();
    const nonKbType = /^(file|checkbox|radio|button|submit|reset|image|range|color|hidden)$/i;
    if (tag === "TEXTAREA") return !el.disabled && !el.readOnly;
    if (tag === "INPUT") {
      const type = String(el.type || el.getAttribute?.("type") || "text").trim();
      return !nonKbType.test(type) && !el.disabled && !el.readOnly;
    }
    if (el.isContentEditable) return true;
    if (typeof el.matches === "function") {
      if (el.matches("textarea, [contenteditable]")) return !el.disabled && !el.readOnly;
      if (el.matches("input")) {
        const type = String(el.type || el.getAttribute?.("type") || "text").trim();
        return !nonKbType.test(type) && !el.disabled && !el.readOnly;
      }
    }
    return false;
  }
  function isEditableFocused() {
    return isKeyboardEditableEl(document.activeElement);
  }
  function applyWideKeyboardInsets(kbTop, kbInset) {
    for (const sel of [".main", "#v-collie", "#file-view", "#thread-drawer", "#worker-drawer", "#notes-pane"]) {
      const st = $(sel)?.style;
      if (typeof st?.setProperty !== "function") continue;
      if (st.getPropertyValue?.("--kb-top") !== kbTop) st.setProperty("--kb-top", kbTop);
      if (st.getPropertyValue?.("--kb-inset") !== kbInset) st.setProperty("--kb-inset", kbInset);
    }
  }
  function cancelUnfocusedViewportHeal() {
    if (kbUnfocusedHealTimer) { clearTimeout(kbUnfocusedHealTimer); kbUnfocusedHealTimer = 0; }
  }
  function cancelMobileReturnHealTimers() {
    if (mobileReturnHealTimer1) { clearTimeout(mobileReturnHealTimer1); mobileReturnHealTimer1 = 0; }
    if (mobileReturnHealTimer2) { clearTimeout(mobileReturnHealTimer2); mobileReturnHealTimer2 = 0; }
  }
  function forceResetStuckViewport(opts = {}) {
    if (isEditableFocused()) return false;
    const appEl = $("#app");
    const isN = narrow();
    const v = window.visualViewport;
    const vvH = (v && typeof v.height === "number" && v.height > 0) ? Math.round(v.height) : 0;
    const vvTop = v ? Math.max(0, Math.round(v.offsetTop || 0)) : 0;
    const zoomed = !!(v && typeof v.scale === "number" && v.scale > 1.02);
    if (zoomed) return false;
    const curScrollY = window.scrollY || 0;
    const curScrollX = window.scrollX || 0;
    const scheduleJumpSync = () => {
      if (view !== "collie" || opts.skipJump) return;
      if (typeof requestAnimationFrame === "function") {
        requestAnimationFrame(() => { if (view === "collie") updateSuperJump(); });
      } else {
        updateSuperJump();
      }
    };
    if (isN) {
      const winH = (typeof innerHeight === "number" && innerHeight > 0) ? Math.round(innerHeight) : 0;
      const fhNow = winH || lastVHNum;
      const appHeightNum = appEl?.style?.height ? parseFloat(appEl.style.height) : 0;
      const vvGap = (vvH > 0 && fhNow > 0) ? (fhNow - vvH) : 0;
      // Narrow iOS form accessory bar / bottom toolbar (24px < gap <= 100px):
      // respect real visualViewport.height instead of pulling #app back to fh.
      const narrowAccessoryBar = vvGap > 24 && vvGap <= 100;
      const targetH = narrowAccessoryBar ? vvH : fhNow;
      const targetKbBottom = narrowAccessoryBar ? (vvGap + "px") : "0px";
      const vvStuck = vvGap > 100;
      const appStuck = targetH > 0 && (
        (lastVHNum > 0 && (narrowAccessoryBar ? Math.abs(lastVHNum - targetH) > 2 : lastVHNum < targetH - 24))
        || (appHeightNum > 0 && (narrowAccessoryBar ? Math.abs(appHeightNum - targetH) > 2 : appHeightNum < targetH - 24))
      );
      const vtopStuck = !!(lastVTop && lastVTop !== "0px");
      const wideInsetStuck = (lastKI > 0) || (lastKT > 0);
      const kbBottomStuck = !!(lastKbBottom && lastKbBottom !== targetKbBottom);
      const needsReset = !!(vvStuck || appStuck || vtopStuck || wideInsetStuck || kbBottomStuck || lastIsKbOpen || vvTop > 2);
      if (!needsReset) return false;
      if (isKbFlipActive()) clearKbFlip();
      if (vvStuck || vvTop > 2) staleVVUntilNextFocus = true;
      if (wideInsetStuck) {
        lastKI = 0;
        lastKT = 0;
        applyWideKeyboardInsets("0px", "0px");
      }
      if (targetH > 0) {
        if (appEl?.style) {
          appEl.style.height = targetH + "px";
          appEl.style.setProperty("--vtop", "0px");
        }
        lastVH = targetH + "px";
        lastVHNum = targetH;
        lastFH = fhNow;
        narrowBaseH = fhNow;
        lastVTop = "0px";
        lastKbBottom = targetKbBottom;
        rootVHStale = false;
        syncMobileOverlayInsets("0px", targetKbBottom);
        setRootVH(lastVH);
      }
      if (lastIsKbOpen) {
        lastIsKbOpen = false;
        appEl?.classList?.remove?.("is-kb-open");
      }
      if (curScrollY > 0 || curScrollX > 0) {
        try { window.scrollTo?.(0, 0); } catch {}
      }
      scheduleJumpSync();
      activeJump?.scheduleRecheck?.();
      return true;
    }
    const winH = (typeof innerHeight === "number" && innerHeight > 0) ? Math.round(innerHeight) : 0;
    const mightBeStuck = (lastKI > 0) || (lastKT > 0) || lastIsKbOpen || (vvH > 0 && winH > 0 && vvH < winH - 40);
    if (!mightBeStuck) return false;
    const rawAppH = (appEl && !appEl.hidden && !appEl.style?.height && typeof appEl.clientHeight === "number" && appEl.clientHeight > 0)
      ? Math.round(appEl.clientHeight) : 0;
    const appHNow = rawAppH > 0 ? rawAppH : winH;
    const vvStuck = vvH > 0 && appHNow > 0 && vvH < appHNow - 40;
    if ((lastKI > 0) || (lastKT > 0) || vvStuck || lastIsKbOpen) {
      if (vvStuck || vvTop > 2) staleVVUntilNextFocus = true;
      lastKI = 0;
      lastKT = 0;
      applyWideKeyboardInsets("0px", "0px");
      if (lastIsKbOpen) {
        lastIsKbOpen = false;
        appEl?.classList?.remove?.("is-kb-open");
      }
      if (curScrollY > 0) {
        try { window.scrollTo?.(0, 0); } catch {}
      }
      scheduleJumpSync();
      activeJump?.scheduleRecheck?.();
      return true;
    }
    return false;
  }
  function scheduleUnfocusedViewportHeal(delayMs = 450) {
    cancelUnfocusedViewportHeal();
    kbUnfocusedHealTimer = setTimeout(() => {
      kbUnfocusedHealTimer = 0;
      if (!isEditableFocused()) forceResetStuckViewport();
    }, delayMs);
  }
  function resetWideKeyboardInsetsOnRoute() {
    if (isEditableFocused()) {
      const ae = document.activeElement;
      const aeView = ae?.closest?.(".view");
      if (aeView && (aeView.hidden || aeView.classList?.contains?.("is-parked"))) {
        ae.blur?.();
      } else {
        return;
      }
    }
    if (narrow()) {
      forceResetStuckViewport({ skipJump: true });
      return;
    }
    if ((lastKI > 0) || (lastKT > 0)) {
      staleVVUntilNextFocus = true;
      lastKI = 0;
      lastKT = 0;
      applyWideKeyboardInsets("0px", "0px");
      const appEl = $("#app");
      if (lastIsKbOpen) {
        lastIsKbOpen = false;
        appEl?.classList?.remove?.("is-kb-open");
      }
      if ((window.scrollY || 0) > 0) {
        try { window.scrollTo?.(0, 0); } catch {}
      }
    }
  }
  function syncMobileOverlayInsets(vtop, kbBottom) {
    for (const sel of ["#login", "#super-search", "#toasts"]) {
      const st = $(sel)?.style;
      if (typeof st?.setProperty === "function" && st.getPropertyValue?.("--vtop") !== vtop) {
        st.setProperty("--vtop", vtop);
      }
    }
    const kbTargets = [dirPop, pickPop, $("#quota-popover")];
    if (typeof document?.querySelectorAll === "function") {
      for (const dlg of document.querySelectorAll("dialog")) kbTargets.push(dlg);
    }
    for (const el of kbTargets) {
      const st = el?.style;
      if (typeof st?.setProperty === "function" && st.getPropertyValue?.("--kb-bottom") !== kbBottom) {
        st.setProperty("--kb-bottom", kbBottom);
      }
    }
  }
  function applyWideBaseHeight(h) {
    for (const sel of [".side", "#side-full"]) {
      const st = $(sel)?.style;
      if (typeof st?.setProperty !== "function") continue;
      if (h) {
        if (st.getPropertyValue?.("--side-full-h") !== h) st.setProperty("--side-full-h", h);
      } else if (st.getPropertyValue?.("--side-full-h")) {
        st.removeProperty?.("--side-full-h");
      }
    }
  }
  const setVHProp = (el, v) => {
    const st = el?.style;
    if (typeof st?.setProperty === "function" && st.getPropertyValue?.("--vh") !== v) st.setProperty("--vh", v);
  };
  function syncVHConsumers(v) {
    if (!v) return;
    for (const sel of [
      "#super-input", "#input", "#x-input", "#wd-input", "#td-input",
      "#file-view", "#thread-drawer", "#worker-drawer", "#notes-pane",
      "#super-search", "#super-search-card", "#super-search-list",
      "#login", "#quota-popover", "#collie-head-pop", "#pending-list",
      "#wd-topic-menu", "#wd-more-menu",
    ]) setVHProp($(sel), v);
    setVHProp(pickPop, v);
    setVHProp(dirPop, v);
    const lb = $("#lightbox");
    if (lb) {
      setVHProp(lb, v);
      setVHProp($(".lb-img", lb), v);
      setVHProp($(".lb-svg", lb), v);
    }
    if (typeof document?.querySelectorAll === "function") {
      for (const dlg of document.querySelectorAll("dialog")) setVHProp(dlg, v);
    }
    if ($("#file-view") && !$("#file-view").hidden) {
      setVHProp($("#file-view")?.querySelector?.(".att-video-el"), v);
    }
    if ($("#worker-drawer") && !$("#worker-drawer").hidden) {
      syncStartupBriefVH($("#wd-thread"), lastVH || v);
    }
    if (view === "pane") {
      syncStartupBriefVH($("#thread"), lastVH || v);
    }
    if (document.body?.classList?.contains("reading-file")) {
      setVHProp($(".rv-video .att-video-el"), v);
      setVHProp($(".rv-container.is-csv .csv-stage"), v);
    }
  }
  const setRootVH = (v, opts = {}) => {
    if (!opts.consumersOnly) setVHProp(document.documentElement, v);
    syncVHConsumers(v);
  };
  function syncRootVHNow(force = false) {
    if (rootVHSyncTimer) { clearTimeout(rootVHSyncTimer); rootVHSyncTimer = 0; }
    if (!lastVH) return;
    const isN = narrow();
    if (!force && isN && isKbFlipActive() && !hasViewportOverlayOpen()) {
      rootVHSyncPending = true;
      return;
    }
    rootVHSyncPending = false;
    if (isN) {
      const writeRoot = rootVHStale || (force && !lastIsKbOpen);
      rootVHStale = false;
      setRootVH(lastVH, { consumersOnly: !writeRoot });
      return;
    }
    rootVHStale = false;
    setRootVH((!hasWideRootVHOverlayOpen() && lastBaseH > 0) ? (lastBaseH + "px") : lastVH);
  }
  function ensureInlineVisibleAfterViewportSettle() {
    if (!openInlineDecisionId || !vvLastShrankAt || performance.now() - vvLastShrankAt > 1500) return;
    const cur = getActiveInlineFocus();
    if (cur && cur.entryId === openInlineDecisionId && cur.scroller?.isConnected) {
      ensureInlineCardVisible(cur.scroller, cur.entryId, { inDrawer: cur.inDrawer, instant: true });
    }
  }
  function endViewportTransition() {
    if (vvSettleTimer) { clearTimeout(vvSettleTimer); vvSettleTimer = 0; }
    if (vvCapTimer) { clearTimeout(vvCapTimer); vvCapTimer = 0; }
    vvTransitioning = false;
    syncRootVHNow();
    if (deferredViewportMask && !isKbFlipActive()) {
      const pending = deferredViewportMask;
      deferredViewportMask = 0;
      scheduleLiveUpdates(pending);
    }
    ensureInlineVisibleAfterViewportSettle();
  }
  function noteViewportHeightTick() {
    const now = performance.now();
    const rapidBurst = vvLastHeightTickAt > 0 && (now - vvLastHeightTickAt) <= 120;
    vvLastHeightTickAt = now;
    if (rapidBurst) {
      vvTransitioning = true;
      if (!vvCapTimer) {
        vvCapTimer = setTimeout(() => {
          vvCapTimer = 0;
          if (vvTransitioning) endViewportTransition();
        }, 380);
      }
    }
    if (vvSettleTimer) clearTimeout(vvSettleTimer);
    vvSettleTimer = setTimeout(() => {
      vvSettleTimer = 0;
      if (vvTransitioning) endViewportTransition();
      else {
        syncRootVHNow();
        ensureInlineVisibleAfterViewportSettle();
      }
    }, 130);
  }
  let orientSettleUntil = 0, orientSyncRAF = 0, orientSyncTimer1 = 0, orientSyncTimer2 = 0;
  function setVH() {
    const v = window.visualViewport, isN = narrow();
    const appEl = $("#app");
    const nextVHNum = Math.round(v ? v.height : innerHeight);
    const nextVWNum = Math.round((v && typeof v.width === "number" && v.width > 0) ? v.width : innerWidth);
    const nextVTopNum = v ? Math.max(0, Math.round(v.offsetTop)) : 0;
    const fh = Math.round((typeof innerHeight === "number" && innerHeight > 0) ? innerHeight : nextVHNum);
    const zoomed = !!(v && typeof v.scale === "number" && v.scale > 1.02);
    const widthChanged = !!lastVH && lastVWNum > 0 && Math.abs(nextVWNum - lastVWNum) > 2;
    const modeChg = lastNarrow !== null && lastNarrow !== isN;

    const rawAppH = (!isN && !modeChg && appEl && !appEl.hidden && !appEl.style?.height
      && typeof appEl.clientHeight === "number" && appEl.clientHeight > 0)
      ? Math.round(appEl.clientHeight)
      : 0;
    const appH = !isN ? (rawAppH > 0 ? rawAppH : fh) : fh;
    const coarsePrimary = !isN && isCoarsePrimary();
    const tabletTouch = !isN && isTabletTouchLockEligible();
    const anyEditable = isEditableFocused();
    const editable = !isN && anyEditable;
    let effVHNum = nextVHNum;
    let effVTopNum = nextVTopNum;
    const narrowVVGap = (isN && !zoomed && fh > 0 && nextVHNum > 0) ? (fh - nextVHNum) : 0;
    const narrowAccessoryBar = narrowVVGap > 24 && narrowVVGap <= 100;
    if (staleVVUntilNextFocus) {
      const recovered = anyEditable || widthChanged || modeChg || ((isN ? (nextVHNum >= fh - 24) : (nextVHNum >= appH - 20)) && nextVTopNum <= 2);
      if (recovered) {
        staleVVUntilNextFocus = false;
      } else if (narrowAccessoryBar) {
        effVHNum = nextVHNum;
        effVTopNum = nextVTopNum <= 2 ? nextVTopNum : 0;
      } else {
        effVHNum = isN ? fh : appH;
        effVTopNum = 0;
      }
    }
    let nextBaseH = 0;
    let nextNarrowBaseH = 0;
    let nextSideLockH = "";
    if (!isN) {
      const maxCurH = Math.max(fh, appH, effVHNum);
      const settlingOrient = orientSettleUntil > 0 && performance.now() < orientSettleUntil && !editable && !lastKI;
      if (!lastBaseH || widthChanged || modeChg || settlingOrient) {
        nextBaseH = maxCurH;
      } else if (maxCurH >= lastBaseH) {
        nextBaseH = maxCurH;
      } else {
        const drop = lastBaseH - Math.min(fh, appH);
        const keepLock = (coarsePrimary && (editable || drop >= 100 || lastKI > 0 || lastVHNum < lastBaseH))
          || (tabletTouch && (editable || drop >= 100 || lastKI > 0 || lastVHNum < lastBaseH));
        nextBaseH = keepLock ? lastBaseH : maxCurH;
      }
      const kbActive = !zoomed && (Math.min(effVHNum, appH) < nextBaseH || effVTopNum > 0);
      const alwaysLockBase = coarsePrimary || (tabletTouch && typeof matchMedia === "function" && matchMedia("(hover: none)").matches);
      nextSideLockH = (alwaysLockBase || (tabletTouch && kbActive)) ? (nextBaseH + "px") : "";
    } else {
      const maxCurH = Math.max(fh, effVHNum);
      const settlingOrient = orientSettleUntil > 0 && performance.now() < orientSettleUntil && !anyEditable;
      if (!narrowBaseH || widthChanged || modeChg || settlingOrient) {
        nextNarrowBaseH = maxCurH;
      } else if (maxCurH >= narrowBaseH) {
        nextNarrowBaseH = maxCurH;
      } else {
        const drop = narrowBaseH - maxCurH;
        const keepBase = anyEditable || (lastIsKbOpen && drop >= 100);
        nextNarrowBaseH = keepBase ? narrowBaseH : maxCurH;
      }
    }

    let visH = (!isN && !zoomed) ? Math.min(effVHNum, appH) : effVHNum;
    // Clamp anomalous keyboard insets.
    if (!isN && !zoomed && appH >= 360) {
      const minVisH = Math.min(200, Math.round(appH * 0.35));
      if (visH < minVisH) visH = minVisH;
    }
    const wideDismissGuard = !isN && !zoomed && !editable && !!kbBlurResetTimer && !widthChanged && !modeChg;
    if (wideDismissGuard && lastVHNum > 0 && visH < lastVHNum) {
      visH = Math.min(appH, lastVHNum);
    }
    const maxPan = !isN ? Math.max(0, appH - visH) : 0;
    let kt = (!isN && !zoomed) ? Math.min(effVTopNum, maxPan) : 0;
    if (wideDismissGuard && kt > lastKT) {
      kt = lastKT;
    }
    let ki = (!isN && !zoomed) ? Math.max(0, appH - visH - kt) : 0;
    // iPadOS wide PWA: appH (layout viewport) can recover before visualViewport.height
    // does when the keyboard dismisses. visH is held at lastVHNum above, so the raw
    // inset would spike by the whole desync distance and squeeze #v-collie to half
    // screen for a frame or two. The inset may recover downward during the guard
    // window, but must never grow back up until the guard ends or focus returns.
    if (wideDismissGuard && lastKI >= 0 && ki > lastKI) ki = lastKI;
    if (isN && !zoomed && !anyEditable && !widthChanged && !modeChg && lastBlurAt > 0 && fh - nextVHNum > 100 && lastVHNum > 0 && visH < lastVHNum) {
      visH = Math.min(fh, lastVHNum);
    }
    const kbBottomNum = (isN && !zoomed) ? Math.max(0, fh - visH - effVTopNum) : 0;
    const nextKbBottom = kbBottomNum + "px";
    const nextIsKbOpen = !zoomed && (isN
      ? (fh - visH > 100 || (nextNarrowBaseH > 0 && nextNarrowBaseH - visH > 100))
      : (ki > 40 || (nextBaseH > 0 && appH < nextBaseH - 80)));
    narrowBaseH = nextNarrowBaseH;
    const nextVH = visH + "px";
    let nextVTop = effVTopNum + "px";
    const vhChanged = nextVH !== lastVH, vtopChanged = nextVTop !== lastVTop;
    const kbChg = ki !== lastKI || kt !== lastKT;
    const kbBottomChg = nextKbBottom !== lastKbBottom;
    const kbOpenChg = nextIsKbOpen !== lastIsKbOpen;
    const baseChg = nextBaseH !== lastBaseH, lockChg = nextSideLockH !== lastSideLockH;
    if (!isN) ensureDockedSidebarInteractive();
    const needWideDismissScrollReset = wideDismissGuard && !kt && (window.scrollY || 0) > 0;
    if (!vhChanged && !vtopChanged && !widthChanged && !modeChg && !kbChg && !kbBottomChg && !kbOpenChg && !baseChg && !lockChg && !needWideDismissScrollReset) return;
    const root = document.documentElement.style;
    const isInitial = !lastVH, prevVHNum = lastVHNum, deltaH = isInitial ? 0 : (visH - prevVHNum);
    const vhShrank = !isInitial && deltaH < 0;
    const wantKbFlip = vhChanged && !isInitial && !widthChanged
      && isN && !prefersReducedMotion() && !document.hidden
      && !vvTransitioning && !activeJump && Math.abs(deltaH) >= KB_FLIP_MIN_DELTA;

    // 1) Read phase (strictly before any DOM/style writes — zero forced synchronous reflow).
    let screenPinned = false, wdScreenPinned = false, kbFlipPlan = null, activeInline = null;
    const pinTargets = [], pinInfo = new Map();
    const curScrollY = (!isN && !isInitial && !kt && (!ki || wideDismissGuard)) ? (window.scrollY || 0) : 0;
    const curNarrowScrollY = (isN && !isInitial && !anyEditable && !nextIsKbOpen && visH >= fh - 100) ? (window.scrollY || 0) : 0;
    const curAppScrollTop = (!isN && appEl) ? (appEl.scrollTop || 0) : 0;
    if (curNarrowScrollY > 0) nextVTop = "0px";
    const colSc = view === "collie" ? viewScroller("collie") : null;
    if ((vhChanged || widthChanged) && !isInitial) {
      if (vhShrank && !widthChanged) {
        activeInline = getActiveInlineFocus();
        if (!activeInline && openInlineDecisionId && lastInlineFocusMeta?.id === openInlineDecisionId) {
          const d = !!lastInlineFocusMeta.inDrawer, sc = inlineScroller(d);
          if (isVoidInlineFocus(document.activeElement, sc)) {
            activeInline = { inp: null, entryId: openInlineDecisionId, inDrawer: d, scroller: sc };
          }
        }
      }
      screenPinned = view === "pane" && curMode() === "screen" && !!term?.buffer?.active && screenNearBottom();
      wdScreenPinned = !!activeWorkerKey && curWdMode() === "screen" && !!wdTerm?.buffer?.active && wdScreenNearBottom();
      if (vhShrank) {
        for (const el of document.querySelectorAll(".viewer, #log, #td-body, #wd-thread, #wd-log")) {
          if (!el.offsetParent || (activeInline && activeInline.scroller === el)) continue;
          if (el === colSc && (!collieStickBottom || activeJump)) continue;
          const sh = el.scrollHeight, ch = el.clientHeight, st = el.scrollTop;
          if (sh - st - ch <= AT_BOTTOM_PX || (widthChanged && el === colSc && collieStickBottom && !activeJump)) {
            pinTargets.push({ el, sh });
            pinInfo.set(el, { sh, ch, st });
          }
        }
      } else if (widthChanged && colSc && colSc.offsetParent && collieStickBottom && !activeJump && !(activeInline && activeInline.scroller === colSc)) {
        // Keep bottom-pinned chat glued across orientation change.
        pinTargets.push({ el: colSc, sh: colSc.scrollHeight });
      }
      if (wantKbFlip) {
        kbFlipPlan = readKbFlipPlan(deltaH, pinInfo);
        if (kbFlipPlan && kbFlipPlan.dir < 0 && kbFlipPlan.scroller) {
          for (let i = pinTargets.length - 1; i >= 0; i--) {
            if (pinTargets[i].el === kbFlipPlan.scroller) pinTargets.splice(i, 1);
          }
        }
      }
    }

    // 2) Write phase (style mutations only; zero post-write layout reads).
    const hadWideInsets = (lastKI > 0) || (lastKT > 0);
    if (vhChanged || widthChanged || modeChg) clearKbFlip({ deferPin: true });
    lastNarrow = isN; lastVWNum = nextVWNum; lastFH = fh; lastBaseH = nextBaseH; lastSideLockH = nextSideLockH; lastKI = ki; lastKT = kt;
    lastKbBottom = nextKbBottom;
    if (kbOpenChg) {
      lastIsKbOpen = nextIsKbOpen;
      appEl?.classList?.toggle?.("is-kb-open", nextIsKbOpen);
    }
    if (vhChanged) {
      if (vhShrank && !widthChanged) vvLastShrankAt = performance.now();
      lastVH = nextVH; lastVHNum = visH;
    }
    if (vtopChanged || curNarrowScrollY > 0) lastVTop = nextVTop;

    if (isN) {
      if (modeChg || hadWideInsets) {
        applyWideKeyboardInsets("0px", "0px");
        if (modeChg) applyWideBaseHeight("");
      }
      if (vhChanged || modeChg || widthChanged) {
        if (appEl?.style) appEl.style.height = nextVH;
        if (isInitial || modeChg || widthChanged || hasViewportOverlayOpen()) {
          if (rootVHSyncTimer) { clearTimeout(rootVHSyncTimer); rootVHSyncTimer = 0; }
          rootVHSyncPending = false;
          const consumersOnly = !isInitial && !widthChanged && !modeChg && nextIsKbOpen;
          if (!consumersOnly) rootVHStale = false;
          setRootVH(nextVH, { consumersOnly });
        } else {
          if ((kbOpenChg && !nextIsKbOpen) || (!nextIsKbOpen && Math.abs(deltaH) > 24)) {
            rootVHStale = true;
          }
          rootVHSyncPending = true;
          if (rootVHSyncTimer) clearTimeout(rootVHSyncTimer);
          rootVHSyncTimer = setTimeout(syncRootVHNow, 140);
        }
        if (!isInitial && vhChanged) noteViewportHeightTick();
      }
      if (vtopChanged || modeChg || curNarrowScrollY > 0) {
        if (appEl?.style) appEl.style.setProperty("--vtop", nextVTop);
        else root.setProperty("--vtop", nextVTop);
      }
      if (vtopChanged || kbBottomChg || modeChg || isInitial || curNarrowScrollY > 0) {
        syncMobileOverlayInsets(nextVTop, nextKbBottom);
      }
      if (curNarrowScrollY > 0) {
        try { window.scrollTo?.(0, 0); } catch {}
      }
    } else {
      if (appEl?.style) {
        if (appEl.style.height) appEl.style.height = "";
        if (appEl.style.getPropertyValue?.("--vtop")) appEl.style.removeProperty?.("--vtop");
      }
      if (modeChg || kbBottomChg) syncMobileOverlayInsets("0px", "0px");
      if (lockChg || modeChg || isInitial) applyWideBaseHeight(nextSideLockH);
      if (kbChg || modeChg || isInitial) {
        applyWideKeyboardInsets(kt + "px", ki + "px");
        if (hadWideInsets && ki === 0 && kt === 0 && view === "collie") {
          if (typeof requestAnimationFrame === "function") {
            requestAnimationFrame(() => { if (view === "collie") updateSuperJump(); });
          } else {
            updateSuperJump();
          }
        }
      }
      const ov = hasWideRootVHOverlayOpen();
      if (isInitial || baseChg || modeChg || ov) {
        if (rootVHSyncTimer) { clearTimeout(rootVHSyncTimer); rootVHSyncTimer = 0; }
        rootVHSyncPending = false;
        setRootVH(ov ? nextVH : (nextBaseH + "px"));
      }
      if (vhChanged) {
        if (activeWorkerKey) syncStartupBriefVH($("#wd-thread"), nextVH);
        if (view === "pane") syncStartupBriefVH($("#thread"), nextVH);
      }
      if (!isInitial && vhChanged) noteViewportHeightTick();
      if (curAppScrollTop > 0 && appEl) appEl.scrollTop = 0;
      if (curScrollY > 0) {
        try { window.scrollTo?.(0, 0); } catch {}
      }
    }
    if (kbFlipPlan) beginKbFlip(kbFlipPlan);

    // Watchdog for stuck keyboard splits when focus is gone.
    if (!zoomed && !anyEditable && ((isN && fh - visH > 100) || (!isN && (ki > 40 || kt > 40)))) {
      if (!kbBlurResetTimer) scheduleUnfocusedViewportHeal(600);
    } else {
      cancelUnfocusedViewportHeal();
    }
    if (!isInitial && (vhChanged || vtopChanged || kbChg || curNarrowScrollY > 0)) {
      activeJump?.scheduleRecheck?.();
    }

    // 3) Post-layout pin phase (deferred to next clean frame; zero forced reflow).
    if (pinTargets.length || screenPinned || wdScreenPinned || (vhShrank && activeInline)) {
      const applyPin = () => {
        setVHPinRAF = 0;
        if (pinTargets.length) {
          markProgrammaticScroll(140);
          for (const { el } of pinTargets) {
            if (!el.isConnected) continue;
            const sh = el.scrollHeight;
            if (sh - el.scrollTop - el.clientHeight > 1) el.scrollTop = sh;
          }
        }
        if (screenPinned) { fitTerm(); term?.scrollToBottom?.(); }
        if (wdScreenPinned) { fitWdTerm(); wdTerm?.scrollToBottom?.(); }
        if (vhShrank && activeInline && openInlineDecisionId === activeInline.entryId) {
          if (!isInlineInputEl(document.activeElement) && isVoidInlineFocus(document.activeElement, activeInline.scroller)) {
            focusInlineDecisionInput(activeInline.entryId, { inDrawer: activeInline.inDrawer });
          }
          if (activeInline.scroller?.isConnected) {
            ensureInlineCardVisible(activeInline.scroller, activeInline.entryId, { inDrawer: activeInline.inDrawer, instant: true });
          }
        }
      };
      if (typeof requestAnimationFrame === "function") {
        if (setVHPinRAF) cancelAnimationFrame(setVHPinRAF);
        setVHPinRAF = requestAnimationFrame(applyPin);
      } else {
        applyPin();
      }
    }
  }
  function scheduleSetVH() {
    if (setVHRAF) return;
    if (typeof requestAnimationFrame === "function") {
      setVHRAF = requestAnimationFrame(() => { setVHRAF = 0; setVH(); });
    } else {
      setVH();
    }
  }
  function reconcileMobileViewportAfterReturn() {
    const opts = arguments[0] && typeof arguments[0] === "object" ? arguments[0] : null;
    if (isEditableFocused()) return;
    const healed = forceResetStuckViewport();
    if (narrow() && ((window.scrollY || 0) > 0 || (window.scrollX || 0) > 0)) {
      try { window.scrollTo?.(0, 0); } catch {}
    }
    scheduleSetVH();
    if (healed || opts?.afterExternalReturn) {
      cancelMobileReturnHealTimers();
      mobileReturnHealTimer1 = setTimeout(() => {
        mobileReturnHealTimer1 = 0;
        if (!isEditableFocused()) { forceResetStuckViewport(); scheduleSetVH(); }
      }, 180);
      mobileReturnHealTimer2 = setTimeout(() => {
        mobileReturnHealTimer2 = 0;
        if (!isEditableFocused()) { forceResetStuckViewport(); scheduleSetVH(); }
      }, 450);
    }
  }
  function cancelKbBlurWatchdogs() {
    if (kbBlurCheckTimer) { clearTimeout(kbBlurCheckTimer); kbBlurCheckTimer = 0; }
    if (kbBlurResetTimer) { clearTimeout(kbBlurResetTimer); kbBlurResetTimer = 0; }
    if (kbBlurFollowupTimer) { clearTimeout(kbBlurFollowupTimer); kbBlurFollowupTimer = 0; }
  }
  document.addEventListener("focusin", (e) => {
    const t = e.target;
    if (!isKeyboardEditableEl(t)) return;
    lastBlurAt = 0;
    staleVVUntilNextFocus = false;
    const hadWideDismissGuard = !narrow() && !!kbBlurResetTimer;
    cancelKbBlurWatchdogs();
    cancelUnfocusedViewportHeal();
    cancelMobileReturnHealTimers();
    if (activeJump && t.id !== "super-search-input") {
      cancelActiveJump();
    }
    if (hadWideDismissGuard) scheduleSetVH();
    if (!isKbFlipActive()) return;
    if (kbFlipDir > 0 || t !== kbFlipFocusedEl) clearKbFlip({ flushVH: true });
  }, true);
  document.addEventListener("focusout", (e) => {
    const t = e.target;
    if (!isKeyboardEditableEl(t)) return;
    lastBlurAt = performance.now();
    cancelKbBlurWatchdogs();
    cancelUnfocusedViewportHeal();
    const runCheck = () => {
      kbBlurCheckTimer = 0;
      if (isEditableFocused()) return;
      if (narrow()) {
        if ((window.scrollY || 0) > 0 || (window.scrollX || 0) > 0) {
          try { window.scrollTo?.(0, 0); } catch {}
        }
        scheduleSetVH();
      } else {
        scheduleSetVH();
      }
    };
    const runForceReset = () => {
      kbBlurResetTimer = 0;
      if (isEditableFocused()) return;
      forceResetStuckViewport();
      scheduleSetVH();
    };
    const runFollowupReset = () => {
      kbBlurFollowupTimer = 0;
      if (isEditableFocused()) return;
      forceResetStuckViewport();
    };
    kbBlurCheckTimer = setTimeout(runCheck, narrow() ? 120 : 160);
    kbBlurResetTimer = setTimeout(runForceReset, 380);
    kbBlurFollowupTimer = setTimeout(runFollowupReset, 750);
  }, true);
  // Heal silent iOS visualViewport restore on next tap.
  document.addEventListener("touchend", () => {
    if (isEditableFocused() || isKbFlipActive()) return;
    const v = window.visualViewport;
    if (narrow()) {
      const fhNow = (typeof innerHeight === "number" && innerHeight > 0) ? Math.round(innerHeight) : 0;
      const vvH = (v && typeof v.height === "number" && v.height > 0) ? Math.round(v.height) : 0;
      if (fhNow > 0 && lastVHNum > 0 && (
        (fhNow - lastVHNum > 24 && (!vvH || vvH >= fhNow - 24))
        || (fhNow - lastVHNum > 100 && vvH >= fhNow - 100)
      )) {
        forceResetStuckViewport();
        scheduleSetVH();
      }
    } else if (lastKI > 40 || lastKT > 40) {
      const vvH = (v && typeof v.height === "number" && v.height > 0) ? Math.round(v.height) : 0;
      const fhNow = (typeof innerHeight === "number" && innerHeight > 0) ? Math.round(innerHeight) : 0;
      if (!vvH || (fhNow > 0 && vvH >= fhNow - 20)) {
        forceResetStuckViewport();
        scheduleSetVH();
      }
    }
  }, { passive: true });
  if (isIOSCriOS()) {
    let criTouchX = 0, criTouchY = 0, criGuard = false, criScroller = null;
    const findVerticalScroller = (node) => {
      let cur = node;
      while (cur && cur !== document.body && cur !== document.documentElement) {
        if (cur.scrollHeight > cur.clientHeight + 1) {
          const ov = typeof getComputedStyle === "function" ? getComputedStyle(cur).overflowY : "";
          if (ov === "auto" || ov === "scroll" || ov === "overlay") return cur;
        }
        cur = cur.parentElement;
      }
      return null;
    };
    document.addEventListener("touchstart", (e) => {
      criGuard = false;
      criScroller = null;
      if (!e.touches || e.touches.length !== 1) return;
      const t = e.target;
      criTouchX = e.touches[0].clientX;
      criTouchY = e.touches[0].clientY;
      if (t?.closest?.(".collie-top, .d-head, .composer, .side-head")) {
        criGuard = true;
        return;
      }
      criScroller = findVerticalScroller(t);
      if (criScroller && criScroller.scrollTop <= 0) criGuard = true;
    }, { passive: true });
    document.addEventListener("touchmove", (e) => {
      if (!criGuard || !e.touches || e.touches.length !== 1) return;
      if (criScroller && criScroller.scrollTop > 0) { criGuard = false; return; }
      const dy = e.touches[0].clientY - criTouchY;
      const dx = e.touches[0].clientX - criTouchX;
      if (dy > 0 && Math.abs(dy) >= Math.abs(dx) && e.cancelable) {
        e.preventDefault();
      }
    }, { passive: false });
    document.addEventListener("touchend", () => { criGuard = false; criScroller = null; }, { passive: true });
    document.addEventListener("touchcancel", () => { criGuard = false; criScroller = null; }, { passive: true });
  }
  function scheduleOrientationReconcile() {
    orientSettleUntil = performance.now() + 600;
    syncSideOverlayMode();
    scheduleSetVH();
    if (view === "collie") reanchorCollieOnViewportChange(true);
    if (orientSyncRAF && typeof cancelAnimationFrame === "function") cancelAnimationFrame(orientSyncRAF);
    if (orientSyncTimer1) clearTimeout(orientSyncTimer1);
    if (orientSyncTimer2) clearTimeout(orientSyncTimer2);
    const reconcile = () => {
      syncSideOverlayMode();
      scheduleSetVH();
    };
    if (typeof requestAnimationFrame === "function") {
      orientSyncRAF = requestAnimationFrame(() => { orientSyncRAF = 0; reconcile(); });
    }
    orientSyncTimer1 = setTimeout(() => { orientSyncTimer1 = 0; reconcile(); }, 180);
    orientSyncTimer2 = setTimeout(() => { orientSyncTimer2 = 0; reconcile(); }, 420);
  }
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) {
      if (isKbFlipActive()) clearKbFlip();
    } else {
      syncSideOverlayMode();
      syncDrawerScrimsForViewport({ force: true });
      reconcileMobileViewportAfterReturn({ afterExternalReturn: true });
      scheduleSetVH();
    }
  });
  window.visualViewport?.addEventListener("resize", scheduleSetVH);
  window.visualViewport?.addEventListener("scroll", scheduleSetVH);
  addEventListener("resize", scheduleSetVH);
  addEventListener("orientationchange", scheduleOrientationReconcile);
  addEventListener("pageshow", () => {
    syncSideOverlayMode();
    syncDrawerScrimsForViewport({ force: true });
    reconcileMobileViewportAfterReturn({ afterExternalReturn: true });
    scheduleSetVH();
  });
  addEventListener("focus", () => {
    if (!isEditableFocused()) reconcileMobileViewportAfterReturn({ afterExternalReturn: true });
  });
  setVH();

  // ───────────────────────────── boot
  function stripLarkJumpParams() {
    if (!location.search) return;
    const q = new URLSearchParams(location.search);
    let dirty = false;
    for (const k of ["lk_mobile_jump_to_browser", "lk_jump_to_browser"]) {
      if (q.has(k)) { q.delete(k); dirty = true; }
    }
    if (!dirty) return;
    const rest = q.toString();
    history.replaceState(history.state, "", location.pathname + (rest ? "?" + rest : "") + location.hash);
  }
  function capturePeerInviteFromURL() {
    let found = "";
    let nextSearch = location.search;
    let nextHash = location.hash;
    let dirty = false;
    if (location.search) {
      const q = new URLSearchParams(location.search);
      if (q.has("peer_invite")) {
        found = String(q.get("peer_invite") || "").trim();
        q.delete("peer_invite");
        const rest = q.toString();
        nextSearch = rest ? "?" + rest : "";
        dirty = true;
      }
    }
    if (!found && location.hash) {
      const m = /^#(?:\/)?peer_invite=(.+)$/i.exec(location.hash);
      if (m) {
        try { found = decodeURIComponent(m[1]).trim(); } catch { found = m[1].trim(); }
        nextHash = "";
        dirty = true;
      }
    }
    if (dirty) {
      history.replaceState(history.state, "", location.pathname + nextSearch + nextHash);
    }
    if (found) {
      const norm = extractPeerInviteCode(found);
      found = isCanonicalPeerInvite(norm) ? norm : found;
      pendingPeerInvite = found;
    }
    return found;
  }
  addEventListener("hashchange", () => {
    const inv = capturePeerInviteFromURL();
    if (inv && booted && !isLoginVisible()) {
      pendingPeerInvite = "";
      openPeerModal("add", { sub: "scan", inviteRaw: inv, refresh: true });
    }
  });
  var _sideHydrateRevealTimer = 0;
  function clearSideHydrating() {
    if (_sideHydrateRevealTimer) { clearTimeout(_sideHydrateRevealTimer); _sideHydrateRevealTimer = 0; }
    const sc = $(".side-scroll");
    if (sc?.classList) sc.classList.remove("is-side-hydrating", "is-side-reveal");
  }
  async function boot() {
    clearSideHydrating();
    if (typeof clearNotebookColdHydrating === "function") clearNotebookColdHydrating(false);
    stripLarkJumpParams();
    capturePeerInviteFromURL();
    const q = new URLSearchParams(location.search);
    const t = q.get("t"), code = q.get("pair");
    const hasAuthParam = !!(t || code);

    // SWR instant paint from cached local snapshot.
    let paintedFromCache = false;
    if (!hasAuthParam && !liveSuperSynced && !sup.entries.length) {
      const snap = readSnapCache();
      if (snap?.sup) {
        cachePreAuth = true;
        hydratedFromCache = true;
        userScrolledSinceCacheHydrate = false;
        collieUserGestureSinceHydrate = false;
        sup = normSup(snap.sup, { skipSpill: true, hydrating: true });
        if (snap.state) setLocalState(snap.state);
        cachedUnreadFirstId = computeUnreadInfo(sup.entries, readCursorId).firstUnreadId || "";
        syncCollieNotifyWatermark(sup.entries, false);
        $("#login").hidden = true;
        $("#app").hidden = false;
        setMode(mode);
        window.__collieShareCard?.init?.({ getContext: resolveShareCardContext, toast });
        booted = false;
        view = undefined;
        route();
        booted = true;
        paintedFromCache = true;
      }
    }

    if (hasAuthParam) {
      const isAccountSwitch = !!(code || (t && t.trim() !== authBackup.get()));
      if (isAccountSwitch) clearSnapCache();
      let authRedirect = "";
      try { authRedirect = (code ? await pair(code) : await login(t)) || ""; }
      catch (err) {
        if (code) {
          loginPairFailed = true;
          $("#login-error").textContent = err.message;
        }
      }
      q.delete("t"); q.delete("pair");
      const rest = q.toString();
      history.replaceState(history.state, "", location.pathname + (rest ? "?" + rest : "") + location.hash);
      if (maybeRedirectToDefaultPlugin(authRedirect)) return;
    }

    try { await api("/api/session"); } catch (err) {
      cachePreAuth = false;
      if (isLoginVisible()) return; // genuine 401/403 already switched to #login
      offlineBootPending = true;
      setConnDotState(false);
      if (!paintedFromCache) {
        showBootOfflineOverlay(err?.message);
      }
      scheduleBootRetry();
      return;
    }
    cancelBootRetry();
    cancelSessionAutoRecover();
    hideBootOfflineOverlay();
    cachePreAuth = false;
    offlineBootPending = false;
    loginPairFailed = false;
    $("#login-error").textContent = "";
    syncLoginTip();

    const seqBeforeFetch = loginSeq;
    let stateSettled = false;
    let liveSt = null;
    const bootAutoTab = parseAutoHashTab(location.hash);
    if (bootAutoTab) { autoTab = bootAutoTab; store.set("autoTab", autoTab); }
    if (location.hash === "#/auto" || location.hash.startsWith("#/auto?") || (!location.hash && !narrow() && store.get("last", "#/collie") === "#/auto")) {
      if (autoTab === "integrations") warmAutoIntegrations();
      else if (autoTab === "settings") fetchSettingsCached().catch(() => null);
    } else if (location.hash === "#/prefs" || location.hash.startsWith("#/prefs?") || (!location.hash && !narrow() && store.get("last", "#/collie") === "#/prefs")) {
      fetchSettingsCached().catch(() => null);
    }
    apiEtags.delete("super");
    apiEtags.delete("state");
    const superP = api("/api/super", { etagKey: "super" }).then((r) => (r && !r._notModified ? r : null)).catch(() => null);
    loadAgentPlugins("").then((rec) => {
      if ((rec?.plugins || []).length) {
        renderSide();
        renderTarget();
      }
    }).catch(() => {});
    const stateP = api("/api/state", { etagKey: "state" }).then((v) => {
      stateSettled = true;
      liveSt = (v && !v._notModified) ? v : null;
      return liveSt;
    }).catch(() => {
      stateSettled = true;
      return null;
    });
    const liveSup = await superP;
    if (loginSeq !== seqBeforeFetch) return;
    if (!stateSettled) {
      await Promise.race([stateP, new Promise((r) => setTimeout(r, 40))]);
      if (loginSeq !== seqBeforeFetch) return;
    }

    if (paintedFromCache) {
      clearSideHydrating();
      if (typeof clearNotebookColdHydrating === "function") clearNotebookColdHydrating(false);
      if (liveSup) {
        applyLiveSuper(liveSup, { fromCacheReconcile: true, allowNotify: false, liveState: liveSt });
      } else if (liveSt) {
        setLocalState(liveSt);
        renderSide();
        if (view === "collie") renderSuper({ noEnterAnim: true });
        scheduleSnapCacheWrite();
      }
      if (!stateSettled) {
        stateP.then((lateSt) => {
          if (!lateSt || loginSeq !== seqBeforeFetch) return;
          setLocalState(lateSt);
          scheduleLiveUpdates(LIVE_SIDE | LIVE_UPDATE_ENTRY | (view === "pane" ? LIVE_HEAD : 0) | (view === "collie" ? LIVE_SUPER : 0));
          scheduleSnapCacheWrite();
        });
      }
      connect();
      window.__collieQuota?.init?.({ api, toast, getContext: resolveActiveQuotaContext });
      window.__collieShareCard?.init?.({ getContext: resolveShareCardContext, toast });
      loadHubs();
      checkUpdates();
      if (view === "collie") {
        collieBgHydrated = true;
        renderTarget(true);
        loadNotebook(false);
      } else if (view) {
        view = undefined;
        route();
      }
    } else {
      if (liveSup) {
        applyLiveSuper(liveSup, { skipRender: true, allowNotify: false, liveState: liveSt });
      } else if (liveSt) {
        setLocalState(liveSt);
        scheduleSnapCacheWrite();
      }
      if (!stateSettled) {
        stateP.then((lateSt) => {
          if (!lateSt || loginSeq !== seqBeforeFetch) return;
          setLocalState(lateSt);
          scheduleLiveUpdates(LIVE_SIDE | LIVE_UPDATE_ENTRY | (view === "pane" ? LIVE_HEAD : 0) | (view === "collie" ? LIVE_SUPER : 0));
          scheduleSnapCacheWrite();
        });
      }
      loadHubs();
      checkUpdates();
      const sideScrollEl = $(".side-scroll");
      if (sideScrollEl && (!stateSettled || (!ext.length && !hist.length))) {
        sideScrollEl.classList.add("is-side-hydrating");
      } else {
        clearSideHydrating();
      }
      $("#login").hidden = true;
      $("#app").hidden = false;
      setMode(mode);
      connect();
      window.__collieQuota?.init?.({ api, toast, getContext: resolveActiveQuotaContext });
      window.__collieShareCard?.init?.({ getContext: resolveShareCardContext, toast });
      booted = false;
      view = undefined;
      route();
      booted = true;
    }
    scheduleAutoWarmup();
    const extBootP = loadExternal();
    clearInterval(extTimer);
    const histBootP = loadHistory();
    if ($(".side-scroll")?.classList?.contains("is-side-hydrating")) {
      if (_sideHydrateRevealTimer) { clearTimeout(_sideHydrateRevealTimer); _sideHydrateRevealTimer = 0; }
      const finishSideHydration = () => {
        if (_sideHydrateRevealTimer) { clearTimeout(_sideHydrateRevealTimer); _sideHydrateRevealTimer = 0; }
        if (loginSeq !== seqBeforeFetch) return;
        const sc = $(".side-scroll");
        if (!sc || !sc.classList?.contains("is-side-hydrating")) return;
        try { renderSide(); } catch {}
        sc.classList.remove("is-side-hydrating");
        if (gmLive()) {
          sc.classList.add("is-side-reveal");
          setTimeout(() => { sc.classList?.remove("is-side-reveal"); }, 220);
        }
      };
      _sideHydrateRevealTimer = setTimeout(finishSideHydration, 450);
      Promise.allSettled([stateP, extBootP, histBootP]).then(() => {
        if (loginSeq !== seqBeforeFetch) return;
        if (typeof requestAnimationFrame === "function") requestAnimationFrame(finishSideHydration);
        else finishSideHydration();
      });
    }
    // Load custom identity & peer avatars asynchronously.
    loadIdentity();
    loadPeerAvatarMap();
    // The hub answers the list from its own copy, so this is cheap.
    let tick = 0;
    extTimer = setInterval(() => { if (isLoginVisible() || document.hidden) return; loadExternal(); if (++tick % 3 === 0) loadHistory(); }, 3000);
    offerLocalApp();
    if (pendingPeerInvite) {
      const rawInv = pendingPeerInvite;
      pendingPeerInvite = "";
      openPeerModal("add", { sub: "scan", inviteRaw: rawInv, refresh: true });
    }
  }

  var shareCardLoadPromise = null;
  var shareCardOpenSeq = 0;
  function shareCardAssetUrl(fileName, refSel, refFile) {
    try {
      const el = document.querySelector?.(refSel);
      const raw = el?.getAttribute?.(refSel.startsWith("link") ? "href" : "src") || "";
      const idx = raw.indexOf(refFile);
      if (idx >= 0) return raw.slice(0, idx) + fileName + raw.slice(idx + refFile.length);
    } catch {}
    return "/" + fileName;
  }
  function loadShareCardStyle(url) {
    const existing = document.querySelector?.('link[rel="stylesheet"][data-share-card-css], link[rel="stylesheet"][href*="share-card.css"]');
    if (existing) {
      if (existing.dataset?.loaded === "1" || existing.sheet) return Promise.resolve();
      return new Promise((resolve, reject) => {
        existing.addEventListener("load", () => { if (existing.dataset) existing.dataset.loaded = "1"; resolve(); }, { once: true });
        existing.addEventListener("error", () => reject(new Error("share-card.css failed")), { once: true });
      });
    }
    return new Promise((resolve, reject) => {
      const link = document.createElement("link");
      link.rel = "stylesheet";
      link.href = url;
      if (link.dataset) link.dataset.shareCardCss = "1";
      link.addEventListener("load", () => { if (link.dataset) link.dataset.loaded = "1"; resolve(); }, { once: true });
      link.addEventListener("error", () => {
        try { link.remove?.(); } catch {}
        reject(new Error("share-card.css failed"));
      }, { once: true });
      const customLink = document.querySelector?.('link[rel="stylesheet"][href*="custom.css"]');
      if (customLink?.parentNode) customLink.parentNode.insertBefore(link, customLink);
      else (document.head || document.documentElement).appendChild(link);
    });
  }
  function loadShareCardScript(url) {
    if (window.__collieShareCard?.open) return Promise.resolve(window.__collieShareCard);
    return new Promise((resolve, reject) => {
      const script = document.createElement("script");
      script.src = url;
      script.async = true;
      script.addEventListener("load", () => {
        if (window.__collieShareCard?.open) resolve(window.__collieShareCard);
        else {
          try { script.remove?.(); } catch {}
          reject(new Error("share-card.js unavailable"));
        }
      }, { once: true });
      script.addEventListener("error", () => {
        try { script.remove?.(); } catch {}
        reject(new Error("share-card.js failed"));
      }, { once: true });
      (document.head || document.body || document.documentElement).appendChild(script);
    });
  }
  function ensureShareCardLoaded() {
    if (window.__collieShareCard?.open) {
      window.__collieShareCard?.init?.({ getContext: resolveShareCardContext, toast });
      return Promise.resolve(window.__collieShareCard);
    }
    if (shareCardLoadPromise) return shareCardLoadPromise;
    const cssUrl = shareCardAssetUrl("share-card.css", 'link[rel="stylesheet"][href*="app.css"]', "app.css");
    const jsUrl = shareCardAssetUrl("share-card.js", 'script[src*="app.js"]', "app.js");
    const p = Promise.all([loadShareCardStyle(cssUrl), loadShareCardScript(jsUrl)])
      .then(([, apiObj]) => {
        const sc = apiObj || window.__collieShareCard;
        if (!sc?.open) throw new Error("share-card unavailable");
        sc.init?.({ getContext: resolveShareCardContext, toast });
        return sc;
      })
      .catch((err) => {
        if (shareCardLoadPromise === p) shareCardLoadPromise = null;
        throw err;
      });
    shareCardLoadPromise = p;
    return p;
  }
  function openShareCardForEntry(entryId) {
    const id = String(entryId || "");
    if (window.__collieShareCard?.open) {
      window.__collieShareCard?.init?.({ getContext: resolveShareCardContext, toast });
      window.__collieShareCard?.open?.(id);
      return Promise.resolve(true);
    }
    const seq = ++shareCardOpenSeq;
    return ensureShareCardLoaded().then(() => {
      if (seq !== shareCardOpenSeq) return false;
      window.__collieShareCard?.open?.(id);
      return true;
    }).catch(() => {
      if (seq === shareCardOpenSeq) {
        toast(tx("share.loadFailed", "分享卡组件加载失败，请重试"), "attn");
      }
      return false;
    });
  }

  function resolveShareCardContext(entryId) {
    const id = String(entryId || "").trim();
    if (!id) return null;
    const all = allKnownEntries();
    const target = all.find((x) => x?.id === id) || findChatEntryById(id);
    if (!target) return null;
    const visible = all.filter((e) => e && (e.role === "user" || e.role === "collie") && !isHiddenSuperEntry(e));
    const thInfo = computeReplyThreads(all);
    const rootId = thInfo?.allMsgToRoot?.get(entryKey(target)) || "";
    const thread = rootId ? (thInfo.allThreads.get(rootId) || null) : null;
    const topic = String(thread?.title || target.topic || "").trim()
      || (target.text ? threadTitleFromText(threadEntryPlainText(target), "") : "");
    return {
      target,
      entries: visible,
      thread,
      topic,
      assistantName: identityDisplayName(),
      userLabel: tx("share.userSelf", "我"),
    };
  }

  async function offerLocalApp() {
    const local = ["127.0.0.1", "localhost", "[::1]"].includes(location.hostname);
    if (local || !matchMedia("(pointer: fine)").matches || store.get("local-app-off", false)) return;
    let r;
    try { r = await api("/api/local-app"); } catch { return; }
    if (!r.url) return;
    $("#local-app").hidden = false;
    $("#local-app-open").title = r.url;
    $("#local-app-open").onclick = async (e) => {
      e.preventDefault();
      try {
        // A one-time code signs the new address in, like scanning a QR code.
        const p = await api("/api/pair/new", { body: { kind: "browser" } });
        location.href = `${r.url}/?pair=${encodeURIComponent(p.code)}${location.hash}`;
      } catch (err) { toast(err.message, "attn"); }
    };
    $("#local-app-x").onclick = () => { store.set("local-app-off", true); $("#local-app").hidden = true; };
  }
  function refreshAllForLang() {
    rebuildTimeFormatters();
    // Invalidate cached DOM signatures for immediate repaint.
    superBodyKey = "";
    pendingBarSig = "";
    pendingListSig = "";
    tdLastSig = "";
    _lastJumpUiKey = "";
    _thPopInputSig = "";
    _lastNotebookRenderKey = "";
    const clearCache = (sel) => {
      const el = $(sel);
      if (!el) return;
      el._html = "";
      el._sig = "";
      el._dataSigAll = "";
      el._turnDataSigs = null;
      el._prefsSig = "";
      el._memSig = "";
      el._timersSig = "";
      el._inboxSig = "";
      el._intSig = "";
      el._pluginsSig = "";
      el._settingsSig = "";
      el._settingsPlgSig = "";
      el._devSig = "";
    };
    for (const sel of ["#super-thread", "#crew", "#live-list", "#recent-list", "#shells", "#pending-bar", "#pending-list", "#collie-pending-bar", "#peer-req-bar", "#router-status", "#router-model", "#prefs-body", "#auto-body", "#devices-body", "#thread", "#wd-thread", "#x-thread", "#td-list", "#np-tasks-list", "#np-files-list", "#np-timers-list", "#np-plans-list", "#np-plans-groups", "#np-pins-list", "#collie-threads-list"]) {
      clearCache(sel);
    }
    $$("select").forEach((s) => { s._html = ""; });
    try { renderSide(); } catch {}
    try { renderUpdateEntry(); } catch {}
    try { renderRouterPendingBars(); } catch {}
    try { renderSuper({ force: true }); } catch {}
    try { renderTarget(true); } catch {}
    try { renderExt(); } catch {}
    try { syncThreadComposerHint(); } catch {}
    try { renderNotebook(); } catch {}
    try { syncDrawerBackButtons(); } catch {}
    if (activeWorkerKey) try { syncWorkerDrawerMeta({ skipThreadRedraw: true }); } catch {}
    try { window.__collieQuota?.onLangChange?.(); } catch {}
    try { window.__collieShareCard?.onLangChange?.(); } catch {}
    try { $$("select").forEach((s) => syncPick(s)); } catch {}
    if (view === "prefs") {
      try { renderPrefs(); } catch {}
    } else if (view === "auto") {
      try {
        const body = $("#auto-body");
        if (body) body._tabRendered = false;
        if (!renderAutoTabFromCache(body, autoTab)) loadAuto();
      } catch {}
    } else if (view === "devices") {
      try { loadDevices(); } catch {}
    } else if (view === "pane" && current) {
      try { $("#d-model")._key = ""; renderHead(); $("#thread")?._redraw?.(); } catch {}
    } else if (view === "ext" && extCur) {
      try { renderExtHead(false); } catch {}
    }
    if (intModal?.open && intModalKind) {
      try {
        if (intModalKind === "peers") renderPeerModal();
        else if (intModalKind === "plugin") renderPluginModal();
        else if (intModalKind === "plugin-install") renderPluginInstallModal();
        else if (intModalDraft) {
          const item = (intPayload?.integrations || []).find((x) => x.kind === intModalKind) || { kind: intModalKind };
          renderIntModal(item);
        }
      } catch {}
    }
    if (activeThreadRoot) {
      try { syncThreadDrawer(); } catch {}
    }
    if (activeWorkerKey) {
      try {
        if (wdModelEl) wdModelEl._key = "";
        syncWorkerDrawerMeta({ skipThreadRedraw: true });
        if (wdThreadEl?._redraw) wdThreadEl._redraw();
      } catch {}
    }
    if (sheet?.open) {
      try { suggestName(); } catch {}
    }
    if (timerModal?.open) {
      try { const tf = $("#tm-form"); if (tf) syncTimerForm(tf); } catch {}
    }
    try { window.__collieRefreshSearchLang?.(); } catch {}
  }
  if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
    const _scrollRevealTimers = new WeakMap();
    let _userScrollIntentAt = 0;
    let _scrollPointerDown = false;
    const _markScrollIntent = () => {
      _userScrollIntentAt = typeof performance !== "undefined" ? performance.now() : Date.now();
    };
    const _armScrolling = (el) => {
      if (!el || el.nodeType !== 1 || !el.classList) return;
      if (el.scrollHeight <= el.clientHeight + 1 && el.scrollWidth <= el.clientWidth + 1) return;
      if (!el.classList.contains("is-scrolling")) el.classList.add("is-scrolling");
      const prev = _scrollRevealTimers.get(el);
      if (prev) clearTimeout(prev);
      _scrollRevealTimers.set(el, setTimeout(() => {
        _scrollRevealTimers.delete(el);
        el.classList.remove("is-scrolling");
      }, 780));
    };
    const _resolveCollieViewer = (target) => {
      const node = target && target.nodeType === 1 ? target : target?.parentElement;
      if (!node) return null;
      const matched = typeof node.closest === "function" ? node.closest("#v-collie .viewer.chatbg") : null;
      if (matched) return matched;
      for (let cur = node, depth = 0; cur && depth < 16; cur = cur.parentElement, depth++) {
        if (cur.classList?.contains("viewer") && cur.classList?.contains("chatbg")) {
          const parent = cur.parentElement;
          if (!parent || !parent.id || parent.id === "v-collie") return cur;
          return null;
        }
      }
      return null;
    };
    const _scrollKeys = new Set(["PageUp", "PageDown", "Home", "End", "ArrowUp", "ArrowDown", " "]);
    document.addEventListener("wheel", (ev) => {
      _markScrollIntent();
      const collieViewer = _resolveCollieViewer(ev && ev.target);
      if (collieViewer) _armScrolling(collieViewer);
    }, { capture: true, passive: true });
    document.addEventListener("touchstart", _markScrollIntent, { capture: true, passive: true });
    document.addEventListener("touchmove", _markScrollIntent, { capture: true, passive: true });
    document.addEventListener("pointerdown", () => { _scrollPointerDown = true; _markScrollIntent(); }, { capture: true, passive: true });
    document.addEventListener("pointerup", () => { _scrollPointerDown = false; }, { capture: true, passive: true });
    document.addEventListener("pointercancel", () => { _scrollPointerDown = false; }, { capture: true, passive: true });
    document.addEventListener("keydown", (ev) => {
      if (ev && _scrollKeys.has(ev.key)) _markScrollIntent();
    }, { capture: true, passive: true });
    document.addEventListener("scroll", (ev) => {
      const now = typeof performance !== "undefined" ? performance.now() : Date.now();
      if (typeof isLayoutGliding === "function" && isLayoutGliding()) return;
      const el = ev && ev.target;
      if (!el || el.nodeType !== 1 || !el.classList) return;
      if (el.scrollHeight <= el.clientHeight + 1 && el.scrollWidth <= el.clientWidth + 1) return;
      const isCollieViewer = _resolveCollieViewer(el) === el;
      const isProg = now < programmaticScrollUntil;
      if (isProg && !isCollieViewer) return;
      const active = el.classList.contains("is-scrolling");
      if (!active && !isProg && !_scrollPointerDown && (now - _userScrollIntentAt) > 1400) return;
      _armScrolling(el);
    }, { capture: true, passive: true });
  }
  function initSelectionQuoteReply() {
    if (typeof document === "undefined" || typeof window === "undefined" || typeof document.addEventListener !== "function") return;
    const pop = $("#sel-quote-pop");
    const popBtn = $("#sel-quote-btn");
    const mainBar = $("#sel-quote-bar");
    const mainBarText = $("#sel-quote-bar-text");
    const mainBarBtn = $("#sel-quote-bar-btn");
    const tdBar = $("#td-sel-quote-bar");
    const tdBarText = $("#td-sel-quote-bar-text");
    const tdBarBtn = $("#td-sel-quote-bar-btn");
    if (!pop && !mainBar && !tdBar) return;

    const SEL_EXCLUDE_SEL = [
      "input", "textarea", "select", "button", "[contenteditable]",
      ".xterm", "#screen", "#log",
      ".composer", ".td-foot", ".super-search", "dialog",
      ".sel-quote-pop", ".sel-quote-bar",
      ".msg-acts", ".re", ".re-draft", ".src-badge", ".pin-ind",
      ".msg-workers", ".msg-artifacts", ".grounding-meta", ".grounding-btn", ".td-grounding-btn",
      ".decision-wrap", ".reply-opts", ".reply-receipt", ".reply-receipt-wrap", ".reply-inline",
      ".inplace-receipts", ".mine-state-bar", ".mine-reply-row", ".silent-ack-slot",
      ".td-node-top", ".td-node-acts", ".td-branch-ref", ".td-branch-break", ".td-rail", ".td-older",
      ".md-code-bar", ".md-code-fold-btn", ".md-float-acts", ".md-table-acts", ".rv-head", ".rv-foot", ".uf-toggle",
      ".att", ".thumbs", ".mine-media", ".mine-videos",
    ].join(", ");

    let activeTarget = null;
    let dismissedKey = "";
    let isPointerDown = false;
    let touchTimer = 0;
    let evalRAF = 0;

    const isTouchMode = () => {
      if (typeof window.matchMedia !== "function") return false;
      if (window.matchMedia("(pointer: coarse)").matches) return true;
      if (window.matchMedia("(hover: none)").matches) {
        if (!window.matchMedia("(pointer: none)").matches) return true;
        if ((typeof navigator !== "undefined" && (navigator.maxTouchPoints || 0) > 0)) return true;
      }
      return false;
    };
    const setOpenState = (container, btn, open) => {
      if (!container) return;
      container.classList?.toggle?.("is-open", !!open);
      container.setAttribute?.("aria-hidden", open ? "false" : "true");
      if ("inert" in container) container.inert = !open;
      if (btn) btn.setAttribute?.("tabindex", open ? "0" : "-1");
    };
    const isAnyOpen = () => !!(
      pop?.classList?.contains("is-open")
      || mainBar?.classList?.contains("is-open")
      || tdBar?.classList?.contains("is-open")
    );
    const hideDesktopPop = () => {
      setOpenState(pop, popBtn, false);
    };
    const hideTouchBars = () => {
      setOpenState(mainBar, mainBarBtn, false);
      setOpenState(tdBar, tdBarBtn, false);
    };
    const hideAll = () => {
      activeTarget = null;
      hideDesktopPop();
      hideTouchBars();
    };
    // Ensure closed controls stay non-focusable on boot.
    hideAll();

    const nodeToElement = (node) => {
      if (!node) return null;
      return node.nodeType === 1 ? node : (node.parentElement || null);
    };
    const effectiveRangeBoundaryNode = (range, isEnd) => {
      let node = isEnd ? range.endContainer : range.startContainer;
      const offset = isEnd ? range.endOffset : range.startOffset;
      if (!node) return null;
      if (!isEnd) {
        if (node.nodeType === 1 && offset < (node.childNodes?.length || 0)) {
          return node.childNodes[offset];
        }
        return node;
      }
      if (offset === 0) {
        let cur = node;
        while (cur && cur !== range.commonAncestorContainer) {
          if (cur.previousSibling) {
            cur = cur.previousSibling;
            while (cur.lastChild) cur = cur.lastChild;
            return cur;
          }
          cur = cur.parentNode;
        }
        return node;
      }
      if (node.nodeType === 1 && offset > 0 && offset <= (node.childNodes?.length || 0)) {
        let cur = node.childNodes[offset - 1];
        while (cur && cur.lastChild) cur = cur.lastChild;
        return cur || node;
      }
      return node;
    };
    const getSelectionRect = (range) => {
      const r = range.getBoundingClientRect?.();
      if (r && (r.width > 0 || r.height > 0)) return r;
      const rects = range.getClientRects?.();
      if (rects && rects.length) {
        for (let i = 0; i < rects.length; i++) {
          if (rects[i].width > 0 || rects[i].height > 0) return rects[i];
        }
      }
      return null;
    };
    const lookupEntryById = (entryId) => {
      if (!entryId) return null;
      if (typeof findChatEntryById === "function") {
        const hit = findChatEntryById(entryId);
        if (hit && hit.id) return hit;
      }
      if (typeof allKnownEntries === "function") {
        const all = allKnownEntries();
        for (let i = all.length - 1; i >= 0; i--) {
          if (all[i]?.id === entryId) return all[i];
        }
      }
      return null;
    };
    const resolveSelectionTarget = () => {
      if (typeof window.getSelection !== "function") return null;
      if (typeof isLoginVisible === "function" && isLoginVisible()) return null;
      if (superSearchOpen || document.querySelector?.("dialog[open]")) return null;
      const ae = document.activeElement;
      if (ae && (ae.tagName === "INPUT" || ae.tagName === "TEXTAREA")) {
        if (typeof ae.selectionStart === "number" && typeof ae.selectionEnd === "number" && ae.selectionStart !== ae.selectionEnd) {
          return null;
        }
      } else if (ae && ae.isContentEditable) {
        const curSel = window.getSelection();
        if (curSel?.anchorNode && ae.contains?.(curSel.anchorNode)) return null;
      }
      const sel = window.getSelection();
      if (!sel || sel.isCollapsed || !sel.rangeCount) return null;
      const excerpt = cleanSelectionQuoteText(sel.toString());
      if (Array.from(excerpt).length < 2) return null;
      let range = null;
      try { range = sel.getRangeAt(0); } catch { return null; }
      if (!range) return null;
      const startEl = nodeToElement(effectiveRangeBoundaryNode(range, false));
      const endEl = nodeToElement(effectiveRangeBoundaryNode(range, true));
      if (!startEl || !endEl) return null;
      if (startEl.closest?.(SEL_EXCLUDE_SEL) || endEl.closest?.(SEL_EXCLUDE_SEL)) return null;
      if (range.startOffset > 0 && nodeToElement(range.startContainer)?.closest?.(SEL_EXCLUDE_SEL)) return null;
      if (range.endOffset > 0 && nodeToElement(range.endContainer)?.closest?.(SEL_EXCLUDE_SEL)) return null;

      // 1) Main chat messages inside #super-thread
      const sMsg = startEl.closest?.("#super-thread .msg[data-id]");
      const eMsg = endEl.closest?.("#super-thread .msg[data-id]");
      if (sMsg || eMsg) {
        if (!sMsg || !eMsg || sMsg !== eMsg) return null;
        if (sMsg.classList?.contains("is-media-only")) return null;
        const collieView = $("#v-collie");
        if (view !== "collie" || collieView?.hidden) return null;
        const mobileOverlayOpen = typeof isDesktopDrawerViewport === "function" && !isDesktopDrawerViewport()
          && !!(activeThreadRoot || activeWorkerKey || $("#app")?.classList?.contains("has-file"));
        if (mobileOverlayOpen) return null;
        const entryId = String(sMsg.dataset?.id || "").trim();
        const entry = lookupEntryById(entryId);
        if (!entry || !entry.id || (entry.role !== "user" && entry.role !== "collie")) return null;
        const topic = typeof resolveQuoteEntryTopic === "function" ? resolveQuoteEntryTopic(entry) : "";
        return {
          scope: "main",
          entryId: entry.id,
          entry,
          excerpt,
          topic,
          range,
          scrollEl: sMsg.closest?.(".viewer.chatbg") || $("#v-collie .viewer.chatbg"),
          key: `main|${entry.id}|${excerpt}`,
        };
      }

      // 2) Thread drawer messages inside #td-list
      const sTd = startEl.closest?.("#td-list .td-node[data-entry-id] .td-text");
      const eTd = endEl.closest?.("#td-list .td-node[data-entry-id] .td-text");
      if (sTd || eTd) {
        if (!sTd || !eTd || sTd !== eTd) return null;
        if (!activeThreadRoot || !tdDrawer || tdDrawer.hidden) return null;
        const node = sTd.closest?.(".td-node[data-entry-id]");
        const entryId = String(node?.dataset?.entryId || "").trim();
        const entry = lookupEntryById(entryId);
        if (!entry || !entry.id || (entry.role !== "user" && entry.role !== "collie")) return null;
        const topic = typeof resolveQuoteEntryTopic === "function" ? resolveQuoteEntryTopic(entry) : "";
        return {
          scope: "drawer",
          entryId: entry.id,
          entry,
          excerpt,
          topic,
          range,
          scrollEl: $("#td-body"),
          key: `drawer|${entry.id}|${excerpt}`,
        };
      }

      return null;
    };

    const showForTarget = (target) => {
      if (!target) {
        hideAll();
        return;
      }
      if (dismissedKey && dismissedKey === target.key) {
        hideAll();
        return;
      }
      activeTarget = target;
      if (isTouchMode()) {
        hideDesktopPop();
        if (target.scope === "drawer" && tdBar) {
          setOpenState(mainBar, mainBarBtn, false);
          if (tdBarText) tdBarText.textContent = formatExcerptQuotes(target.excerpt);
          setOpenState(tdBar, tdBarBtn, true);
        } else if (mainBar) {
          setOpenState(tdBar, tdBarBtn, false);
          if (mainBarText) mainBarText.textContent = formatExcerptQuotes(target.excerpt);
          setOpenState(mainBar, mainBarBtn, true);
        }
        return;
      }
      hideTouchBars();
      if (!pop) return;
      const rect = getSelectionRect(target.range);
      if (!rect) {
        hideAll();
        return;
      }
      const scRect = target.scrollEl?.getBoundingClientRect?.() || null;
      if (scRect && (rect.bottom < scRect.top + 2 || rect.top > scRect.bottom - 2)) {
        hideAll();
        return;
      }
      const vw = window.innerWidth || document.documentElement?.clientWidth || 1280;
      const vh = window.innerHeight || document.documentElement?.clientHeight || 800;
      const popW = pop.offsetWidth || 104;
      const popH = pop.offsetHeight || 34;
      const pad = 12;
      const gap = 8;
      const minTop = Math.max(pad, scRect ? Math.round(scRect.top) + 6 : pad);
      const maxTop = Math.max(pad, vh - popH - pad);
      let top = rect.top - popH - gap;
      let placement = "top";
      if (top < minTop) {
        top = rect.bottom + gap;
        placement = "bottom";
      }
      top = Math.max(pad, Math.min(top, maxTop));
      let left = rect.left + rect.width / 2 - popW / 2;
      left = Math.max(pad, Math.min(left, vw - popW - pad));
      pop.style.left = `${Math.round(left)}px`;
      pop.style.top = `${Math.round(top)}px`;
      if (pop.dataset) pop.dataset.placement = placement;
      setOpenState(pop, popBtn, true);
    };

    const evaluateNow = () => {
      const target = resolveSelectionTarget();
      if (!target) {
        if (dismissedKey) {
          const sel = window.getSelection?.();
          if (!sel || sel.isCollapsed) dismissedKey = "";
        }
        hideAll();
        return;
      }
      if (dismissedKey && dismissedKey !== target.key) dismissedKey = "";
      showForTarget(target);
    };
    const scheduleEval = () => {
      if (evalRAF && typeof cancelAnimationFrame === "function") cancelAnimationFrame(evalRAF);
      if (typeof requestAnimationFrame === "function") {
        evalRAF = requestAnimationFrame(() => {
          evalRAF = 0;
          evaluateNow();
        });
      } else {
        evaluateNow();
      }
    };

    const applySelectionQuote = (target) => {
      const t = target || activeTarget || resolveSelectionTarget();
      dismissedKey = "";
      hideAll();
      try { window.getSelection?.()?.removeAllRanges?.(); } catch {}
      if (!t || !t.entry) return;
      if (t.scope === "drawer" && activeThreadRoot && tdDrawer && !tdDrawer.hidden) {
        drawerReplyTarget = t.entry.id;
        drawerReplyExcerpt = t.excerpt;
        const info = computeReplyThreads(allKnownEntries());
        const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
        if (th) updateThreadTargetBanner(th, info.byId);
        $("#td-input")?.focus?.({ preventScroll: true });
        return;
      }
      if (replyTo?.mode === "supplement" && replyTo.entry !== t.entry.id) {
        const inp = $("#super-input");
        if (inp) {
          setInlineDraft(replyTo.entry, inp.value);
          inp.value = "";
          grow(inp);
        }
      }
      setReply(t.entry, { mode: "quote", excerptText: t.excerpt, topic: t.topic, focus: true });
    };

    const bindActionBtn = (btn) => {
      if (!btn) return;
      const keepSelection = (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
      };
      btn.addEventListener("pointerdown", keepSelection);
      btn.addEventListener("mousedown", keepSelection);
      btn.addEventListener("click", (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
        applySelectionQuote(activeTarget);
      });
    };
    bindActionBtn(popBtn);
    bindActionBtn(mainBarBtn);
    bindActionBtn(tdBarBtn);

    document.addEventListener("pointerdown", (ev) => {
      if (ev.target?.closest?.(".sel-quote-pop, .sel-quote-bar")) return;
      isPointerDown = true;
      dismissedKey = "";
      if (!isTouchMode()) hideDesktopPop();
    }, { capture: true });
    document.addEventListener("pointerup", (ev) => {
      if (ev.target?.closest?.(".sel-quote-pop, .sel-quote-bar")) return;
      isPointerDown = false;
      if (!isTouchMode()) scheduleEval();
    }, { capture: true });
    document.addEventListener("pointercancel", () => {
      isPointerDown = false;
    }, { capture: true });
    document.addEventListener("mouseup", (ev) => {
      if (ev.target?.closest?.(".sel-quote-pop, .sel-quote-bar")) return;
      isPointerDown = false;
      if (!isTouchMode()) scheduleEval();
    }, { capture: true });
    document.addEventListener("keyup", (ev) => {
      if (isTouchMode()) return;
      if (!ev || ev.key === "Escape") return;
      if (ev.key === "Shift" || ev.key.startsWith("Arrow") || ev.key === "Home" || ev.key === "End" || ((ev.metaKey || ev.ctrlKey) && String(ev.key).toLowerCase() === "a")) {
        scheduleEval();
      }
    });
    document.addEventListener("keydown", (ev) => {
      if (!ev || ev.key !== "Escape" || ev.isComposing || ev.keyCode === 229) return;
      if (!isAnyOpen()) return;
      dismissedKey = activeTarget?.key || "";
      hideAll();
      ev.preventDefault();
    });
    document.addEventListener("selectionchange", () => {
      if (isTouchMode()) {
        clearTimeout(touchTimer);
        const sel = window.getSelection?.();
        if (!sel || sel.isCollapsed) {
          dismissedKey = "";
          hideTouchBars();
          activeTarget = null;
          return;
        }
        touchTimer = setTimeout(() => {
          touchTimer = 0;
          evaluateNow();
        }, 110);
        return;
      }
      if (isPointerDown) return;
      scheduleEval();
    });
    document.addEventListener("scroll", () => {
      if (pop?.classList?.contains("is-open")) {
        hideDesktopPop();
        activeTarget = null;
      }
    }, { capture: true, passive: true });
    window.addEventListener("resize", () => {
      if (pop?.classList?.contains("is-open")) {
        hideDesktopPop();
        activeTarget = null;
      }
    }, { passive: true });
    window.addEventListener("hashchange", () => hideAll());
  }

  initSelectionQuoteReply();
  window.CollieI18n?.onChange?.(() => refreshAllForLang());
  boot();
