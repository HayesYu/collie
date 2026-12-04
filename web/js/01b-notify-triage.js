  // ───────────────────────────── browser notification triage (pure module)
  function hasNotifyOptions(e) {
    return Array.isArray(e?.options) && e.options.some((o) =>
      typeof o === "string" ? !!o.trim() : !!(o && typeof o === "object" && String(o.label || o.text || "").trim())
    );
  }

  function isSettledNotifyEntry(e) {
    return !!(e && (e.pick || e.picked || e.resolved || e.dismissed));
  }

  function classifyBrowserNotifyEntry(e, isHidden) {
    if (!e || !e.id || isHidden?.(e)) return null;
    const mk = (level, priority) => ({ level, priority, eventKey: "entry:" + e.id, tag: "collie-entry-" + e.id });
    if (e.role === "collie") {
      if (e.tone === "error") return mk("error", 3);
      if (isSettledNotifyEntry(e)) return null;
      if (hasNotifyOptions(e)) return mk("decision", 2);
      return e.check ? mk("check", 1) : null;
    }
    return e.role === "event" && e.tone === "error" ? mk("error", 3) : null;
  }

  function trimBoundedSet(set, max, keepN) {
    if (set.size <= max) return;
    const keep = [...set].slice(-keepN);
    set.clear();
    for (const v of keep) set.add(v);
  }

  function createEntryNotifyTracker() {
    let primed = false, lastNum = 0;
    const seenIds = new Set(), notifiedKeys = new Set();
    return {
      collect(entries, opts = {}) {
        const list = Array.isArray(entries) ? entries : [];
        const idNum = opts.idNum || (() => 0);
        const rel = list.filter((e) => e && e.id && (e.role === "collie" || e.role === "event"));
        if (!primed || !opts.allowNotify) {
          for (const e of rel) {
            seenIds.add(e.id);
            const n = idNum(e.id);
            if (n > lastNum) lastNum = n;
          }
          trimBoundedSet(seenIds, 600, 300);
          primed = true;
          return null;
        }
        let winner = null;
        for (const e of rel) {
          if (seenIds.has(e.id)) continue;
          seenIds.add(e.id);
          const n = idNum(e.id);
          if (n !== 0 && n <= lastNum) continue;
          if (n > lastNum) lastNum = n;
          const meta = classifyBrowserNotifyEntry(e, opts.isHidden);
          if (!meta || notifiedKeys.has(meta.eventKey)) continue;
          if (!winner || meta.priority >= winner.meta.priority) winner = { entry: e, meta };
        }
        trimBoundedSet(seenIds, 600, 300);
        if (!winner || opts.canDeliver === false) return null;
        notifiedKeys.add(winner.meta.eventKey);
        trimBoundedSet(notifiedKeys, 600, 300);
        return winner;
      },
      reset() { primed = false; lastNum = 0; seenIds.clear(); notifiedKeys.clear(); },
    };
  }

  function classifyAgentTransition(agent, prev, opts = {}) {
    const before = prev?.status, askBefore = !!prev?.askVisible, prevKind = prev?.notifiedKind || "";
    const askNow = opts.isAskVisible ? !!opts.isAskVisible(agent) : !!(agent?.status === "blocked" && !agent.ask_silenced);
    const pk = String(agent?.pane_id || "");
    const alert = (kind, level) => ({
      toastKind: kind,
      toastSeverity: "attn",
      browserNotify: prevKind === kind ? null : { level, eventKey: `agent-${kind}:${pk}`, tag: `collie-${kind}-${pk}` },
      nextNotifiedKind: kind,
    });
    if (askNow) {
      if ((before && before !== agent.status) || (!askBefore && before === "blocked")) return alert("blocked", "blocked");
      return { toastKind: "", toastSeverity: "", browserNotify: null, nextNotifiedKind: prevKind };
    }
    if (before && before !== agent.status && agent.status === "error" && !opts.managed) return alert("error", "error");
    if (before && before !== agent.status && before === "working" && (agent.status === "done" || agent.status === "idle") && !opts.managed) {
      return { toastKind: "done", toastSeverity: "", browserNotify: null, nextNotifiedKind: "" };
    }
    return {
      toastKind: "",
      toastSeverity: "",
      browserNotify: null,
      nextNotifiedKind: (agent?.status === "blocked" || agent?.status === "error") ? prevKind : "",
    };
  }
