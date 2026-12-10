  // ───────────────────────────── Collie conversation search
  let searchTimer = 0, searchAbort = null, searchSeq = 0;
  let superSearchOpen = false, collieMenuOpen = false, closeSuperSearchFn = null, openSuperSearchWithQueryFn = null;
  const hasTopRightOverlay = () => !!(superSearchOpen || collieMenuOpen);
  function closeCollieMenus() {
    collieMenuOpen = false;
    $$(".menu").forEach((m) => { if (!m.hidden) m.hidden = true; });
  }
  function closeAllColliePopovers() {
    closeCollieMenus();
    if (superSearchOpen) closeSuperSearchFn?.(false);
    closeCollieHeadPop();
  }
  const SEARCH_TASK_COLLAPSED_N = 3;
  let searchQuery = "", searchHits = [], searchTotal = 0, searchHasMore = false, searchIdx = -1;
  let searchTasks = [], searchTasksExpanded = false, searchFlat = [];
  {
    const btn = $("#super-search-btn"), wrap = $("#super-search"), card = $("#super-search-card"), input = $("#super-search-input");
    const clearBtn = $("#super-search-clear"), closeBtn = $("#super-search-close");
    const metaEl = $("#super-search-meta"), panel = $("#super-search-panel");
    const headEl = $("#super-search-head"), listEl = $("#super-search-list");
    const hintEl = $("#super-search-hint");
    const isMac = /Mac|iPhone|iPad/.test(navigator.platform || "");
    const syncSearchBtnTitle = () => {
      if (btn && matchMedia("(pointer: fine)").matches) {
        btn.title = tx("collie.searchShortcut", "搜索对话 ({key})", { key: isMac ? "⌘K" : "Ctrl+K" });
      }
    };
    syncSearchBtnTitle();
    const highlightSnippet = (snippet, q) => highlightTermsHTML(snippet, q);
    const syncSearchActive = (scrollInto = true) => {
      if (!listEl || !input) return;
      const items = $$(".ss-item", listEl);
      items.forEach((el, idx) => {
        const on = idx === searchIdx;
        el.classList.toggle("active", on);
        el.setAttribute("aria-selected", String(on));
        if (on && scrollInto) el.scrollIntoView({ block: "nearest" });
      });
      const activeId = searchIdx >= 0 && items[searchIdx] ? items[searchIdx].id : "";
      if (activeId) input.setAttribute("aria-activedescendant", activeId);
      else input.removeAttribute("aria-activedescendant");
    };
    function showSearchPanel() {
      if (!panel || !input) return;
      panel.hidden = false;
      input.setAttribute("aria-expanded", "true");
    }
    window.__collieHideSearchPanel = () => {
      if (!panel || !input) return;
      panel.hidden = true;
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
    };
    const renderSearchResults = (q, hits, total, hasMore, opts = {}) => {
      const prevQuery = searchQuery;
      const queryChanged = q !== prevQuery;
      const prevKey = !queryChanged && searchIdx >= 0 && searchFlat[searchIdx] ? searchFlat[searchIdx].key : "";
      searchQuery = q;
      searchHits = Array.isArray(hits) ? hits : [];
      searchTotal = Number(total) || 0;
      searchHasMore = !!hasMore;
      if (queryChanged) searchTasksExpanded = false;
      const isEmptyQuery = !q;
      searchTasks = isEmptyQuery ? collectArchivedWorkerTasks() : searchTasksLocal(q);
      if (headEl) headEl.hidden = true;
      if (isEmptyQuery && !searchTasks.length) {
        searchFlat = [];
        if (metaEl) {
          metaEl.hidden = true;
          metaEl.textContent = "";
        }
        if (hintEl) hintEl.textContent = tx("search.hintDefault", "多词用空格分隔");
        if (listEl) listEl.innerHTML = "";
        searchIdx = -1;
        window.__collieHideSearchPanel();
        return;
      }
      const shownTasks = searchTasksExpanded ? searchTasks : searchTasks.slice(0, SEARCH_TASK_COLLAPSED_N);
      const chatTotal = searchTotal || searchHits.length;
      const totalCombined = searchTasks.length + chatTotal;
      const shownCombined = shownTasks.length + searchHits.length;
      if (!isEmptyQuery && !shownTasks.length && !searchHits.length) {
        if (opts.pendingRemote) return;
        searchFlat = [];
        if (metaEl) {
          metaEl.hidden = false;
          metaEl.textContent = tx("search.countTotal", "{total} 条", { total: 0 });
        }
        if (hintEl) hintEl.textContent = tx("search.hintEmpty", "换个关键词或减少筛选词试试");
        if (listEl) listEl.innerHTML = `<div class="ss-empty">${esc(tx("search.empty", "没有找到包含「{q}」的对话或任务", { q }))}</div>`;
        searchIdx = -1;
        showSearchPanel();
        input?.removeAttribute("aria-activedescendant");
        return;
      }
      const partial = !opts.pendingRemote && (searchHasMore || shownTasks.length < searchTasks.length);
      const shownCount = opts.pendingRemote ? shownTasks.length : shownCombined;
      const totalCount = opts.pendingRemote ? searchTasks.length : totalCombined;
      if (metaEl) {
        if (isEmptyQuery) {
          metaEl.hidden = true;
          metaEl.textContent = "";
        } else {
          metaEl.hidden = false;
          metaEl.textContent = partial
            ? tx("search.countMore", "{shown}/{total} 条", { shown: shownCount, total: totalCount })
            : tx("search.countTotal", "{total} 条", { total: totalCount });
        }
      }
      if (hintEl) {
        hintEl.textContent = isEmptyQuery
          ? tx("search.hintArchived", "输入关键词搜索对话或任务 · 回车打开只读归档")
          : partial
            ? tx("search.hintMore", "共 {total} 条命中，当前展示 {shown} 条", { total: totalCount, shown: shownCount })
            : tx("search.hintJump", "回车或点击打开任务或定位消息");
      }
      searchFlat = [];
      const parts = [];
      let optIdx = 0;
      if (searchHits.length) {
        if (shownTasks.length) {
          parts.push(`<div class="ss-group-head" role="presentation"><span>${esc(tx("search.groupChats", "对话"))}</span></div>`);
        }
        searchHits.forEach((h) => {
          const idx = optIdx++;
          searchFlat.push({ kind: "hit", key: "h:" + (h.id || idx), hit: h });
          const who = h.role === "user" ? tx("common.you", "你") : "Collie";
          const at = +new Date(h.at) || 0;
          const srcLbl = cleanSourceBadgeLabel(h.source_label);
          const srcHtml = srcLbl ? `<span class="ss-src" title="${esc(srcLbl)}">${esc(srcLbl)}</span>` : "";
          const targetAttr = h.target_id ? ` data-target-id="${esc(h.target_id)}"` : "";
          parts.push(`<button type="button" class="ss-item" id="ss-opt-${idx}" role="option" aria-selected="false" data-hit-id="${esc(h.id)}"${targetAttr}>
          <div class="ss-top"><span class="ss-who ${h.role === "user" ? "user" : "collie"}">${who}</span>${srcHtml}<span class="ss-when"${at ? ` title="${esc(fullTime(at))}"` : ""}>${esc(at ? sepTime(at) : "")}</span></div>
          <div class="ss-snip">${highlightSnippet(h.snippet, q)}</div>
        </button>`);
        });
      }
      if (shownTasks.length) {
        const moreBtn = searchTasks.length > SEARCH_TASK_COLLAPSED_N
          ? `<button type="button" class="ss-group-more" data-act="ss-tasks-toggle" aria-expanded="${searchTasksExpanded}">${esc(searchTasksExpanded ? tx("search.tasksCollapse", "收起") : tx("search.tasksExpandAll", "展开全部 {n} 个", { n: searchTasks.length }))}</button>`
          : "";
        const groupTitle = isEmptyQuery
          ? tx("search.groupArchived", "已归档任务")
          : tx("search.groupTasks", "任务");
        parts.push(`<div class="ss-group-head${searchHits.length ? " has-sep" : ""}" role="presentation"><span>${esc(groupTitle)}</span>${moreBtn}</div>`);
        const parsedTaskQ = isEmptyQuery ? { statusFilter: "archived", textQuery: "" } : parseTaskStatusPrefix(q);
        const groupTasksByDay = isEmptyQuery || (!parsedTaskQ.textQuery && (parsedTaskQ.statusFilter === "archived" || parsedTaskQ.statusFilter === "ended"));
        let lastTaskDayKey = "";
        shownTasks.forEach((t, ti) => {
          const idx = optIdx++;
          searchFlat.push({ kind: "task", key: "t:" + t.key, task: t });
          if (groupTasksByDay) {
            const dk = localCalendarDayKey(t.timeMs) || "unknown";
            if (dk !== lastTaskDayKey) {
              lastTaskDayKey = dk;
              const dLabel = formatSubtleDayLabel(t.timeMs) || tx("mem.bucketEarlier", "更早");
              parts.push(`<div class="ss-day-head" role="presentation" data-day="${esc(dk)}">${esc(dLabel)}</div>`);
            }
          }
          const isLiveTask = t.stateBucket === "active" || t.stateBucket === "blocked";
          let whenStr = "", whenTip = "";
          if (isLiveTask) {
            const stMs = toValidTs(t.startedMs) || toValidTs(t.timeMs);
            whenStr = stMs ? formatCompactElapsed(stMs) : "";
            whenTip = stMs ? tx("side.startedAtTip", "启动于 {time}", { time: fullTime(stMs) }) : "";
          } else {
            const ts = toValidTs(t.timeMs);
            whenStr = ts ? (groupTasksByDay ? formatHHMM24(ts) : formatCalendarTimeCompact(ts)) : "";
            whenTip = ts ? fullTime(ts) : "";
          }
          const snipHtml = t.briefSnippet ? `<div class="ss-snip">${highlightTermsHTML(t.briefSnippet, t.highlightQuery)}</div>` : "";
          const stateCls = t.isAttn ? " is-attn" : t.isArchivedWorker ? " is-archived" : "";
          parts.push(`<button type="button" class="ss-item" id="ss-opt-${idx}" role="option" aria-selected="false" data-task-idx="${ti}">
          <div class="ss-top"><span class="ss-dot ${esc(t.dotCls)}" aria-hidden="true"></span><span class="ss-who task">${highlightTermsHTML(t.displayTitle, t.highlightQuery)}</span><span class="ss-state-txt${stateCls}">${esc(t.stateLabel)}</span><span class="ss-when"${whenTip ? ` title="${esc(whenTip)}"` : ""}>${esc(whenStr)}</span></div>
          ${snipHtml}
        </button>`);
        });
      }
      if (prevKey) {
        const preserved = searchFlat.findIndex((x) => x.key === prevKey);
        searchIdx = preserved >= 0 ? preserved : 0;
      } else {
        searchIdx = 0;
      }
      if (listEl) listEl.innerHTML = parts.join("");
      showSearchPanel();
      syncSearchActive(false);
    };
    window.__collieRefreshSearchResults = () => {
      if (superSearchOpen) {
        renderSearchResults(searchQuery, searchHits, searchTotal, searchHasMore);
      }
    };
    window.__collieRefreshSearchLang = () => {
      syncSearchBtnTitle();
      if (superSearchOpen) {
        renderSearchResults(searchQuery, searchHits, searchTotal, searchHasMore);
      }
    };
    const runSuperSearch = async (raw) => {
      const q = String(raw || "").trim();
      const seq = ++searchSeq;
      searchAbort?.abort();
      if (!q) {
        renderSearchResults("", [], 0, false);
        return;
      }
      const ctrl = new AbortController();
      searchAbort = ctrl;
      try {
        const res = await authFetch(`/api/super/search?q=${encodeURIComponent(q)}&limit=30`, {
          credentials: "same-origin",
          signal: ctrl.signal,
        });
        noteBuild(res.headers.get("X-Collie-Web"));
        if (res.status === 401) { showLogin(); return; }
        if (!res.ok) throw new Error(res.statusText);
        const data = await res.json();
        if (seq !== searchSeq || input.value.trim() !== q) return;
        renderSearchResults(q, data.results || [], data.total || 0, !!data.has_more);
      } catch (err) {
        if (err?.name === "AbortError" || seq !== searchSeq) return;
        if (input.value.trim() === q) renderSearchResults(q, [], 0, false);
      }
    };
    let searchCloseTimer = 0;
    let searchInputLastFocusedAt = 0;
    const cancelPendingSearchClose = () => {
      if (searchCloseTimer) { clearTimeout(searchCloseTimer); searchCloseTimer = 0; }
      wrap?.removeAttribute?.("data-closing");
    };
    const openSuperSearch = (selectExisting = false) => {
      if (!wrap || !input || !btn) return;
      const wasHidden = !superSearchOpen || wrap.hidden || wrap.hasAttribute?.("data-closing");
      cancelPendingSearchClose();
      closeCollieThreadsPop({ sync: false });
      closeCollieMenus();
      clearDrawerReturnStack({ syncHistory: false });
      superSearchOpen = true;
      if (typeof flushParkedSuperRows === "function") flushParkedSuperRows();
      wrap.hidden = false;
      btn.classList.add("on");
      btn.setAttribute("aria-expanded", "true");
      syncNotebookVisibility();
      input.focus({ preventScroll: true });
      if (selectExisting && !wasHidden && input.value) input.select();
      const q = input.value.trim();
      if (clearBtn) clearBtn.hidden = !input.value.length;
      if (wasHidden) searchTasksExpanded = false;
      if (q) {
        if (q === searchQuery && (searchFlat.length || !panel.hidden)) showSearchPanel();
        else {
          const localNow = searchTasksLocal(q);
          if (localNow.length) renderSearchResults(q, [], 0, false, { pendingRemote: true });
          runSuperSearch(q);
        }
      } else {
        renderSearchResults("", [], 0, false);
      }
      ensureHistoryLoaded();
    };
    const closeSuperSearch = (refocus = false) => {
      if (!wrap || !input || !btn) return;
      clearTimeout(searchTimer);
      searchAbort?.abort();
      searchSeq++;
      if (searchCloseTimer) { clearTimeout(searchCloseTimer); searchCloseTimer = 0; }
      const alreadyHidden = wrap.hidden && !wrap.hasAttribute?.("data-closing");
      superSearchOpen = false;
      btn.classList.remove("on");
      btn.setAttribute("aria-expanded", "false");
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
      syncNotebookVisibility();
      if (refocus && view === "collie") {
        if (shouldAutoFocusInput()) $("#super-input")?.focus({ preventScroll: true });
        else btn.focus({ preventScroll: true });
      } else if (document.activeElement === input) {
        input.blur();
      }
      if (alreadyHidden) {
        window.__collieHideSearchPanel();
        return;
      }
      const noMotion = prefersReducedMotion() || document.hidden || typeof wrap.getAnimations !== "function";
      if (noMotion) {
        wrap.removeAttribute?.("data-closing");
        wrap.hidden = true;
        window.__collieHideSearchPanel();
        return;
      }
      const collectAnims = () => [
        ...(wrap.getAnimations?.() || []),
        ...(card?.getAnimations?.() || []),
      ];
      if (canTransitionDisplay()) {
        wrap.removeAttribute?.("data-closing");
        wrap.hidden = true;
        if (panel && !panel.hidden) {
          const anims = collectAnims();
          if (!anims.length) {
            window.__collieHideSearchPanel();
          } else {
            let done = false;
            const finishPanel = () => {
              if (done) return;
              done = true;
              if (searchCloseTimer) { clearTimeout(searchCloseTimer); searchCloseTimer = 0; }
              if (!superSearchOpen && wrap.hidden) window.__collieHideSearchPanel();
            };
            searchCloseTimer = setTimeout(finishPanel, 240);
            Promise.allSettled(anims.map((a) => a.finished)).then(finishPanel);
          }
        }
        return;
      }
      wrap.setAttribute("data-closing", "");
      const anims = collectAnims();
      if (!anims.length) {
        wrap.removeAttribute("data-closing");
        wrap.hidden = true;
        window.__collieHideSearchPanel();
        return;
      }
      let done = false;
      const finishClose = () => {
        if (done) return;
        done = true;
        if (searchCloseTimer) { clearTimeout(searchCloseTimer); searchCloseTimer = 0; }
        if (wrap.hasAttribute?.("data-closing")) {
          wrap.removeAttribute?.("data-closing");
          wrap.hidden = true;
          window.__collieHideSearchPanel();
        }
      };
      searchCloseTimer = setTimeout(finishClose, 240);
      Promise.allSettled(anims.map((a) => a.finished)).then(finishClose);
    };
    closeSuperSearchFn = closeSuperSearch;
    openSuperSearchWithQueryFn = (rawQ, preloaded = null) => {
      const q = String(rawQ || "").trim();
      if (!wrap || !input || !btn) return false;
      input.value = q;
      if (clearBtn) clearBtn.hidden = !q.length;
      if (q && preloaded && Array.isArray(preloaded.results)) {
        const wasHidden = !superSearchOpen || wrap.hidden || wrap.hasAttribute?.("data-closing");
        cancelPendingSearchClose();
        closeCollieThreadsPop({ sync: false });
        closeCollieMenus();
        clearDrawerReturnStack({ syncHistory: false });
        superSearchOpen = true;
        if (typeof flushParkedSuperRows === "function") flushParkedSuperRows();
        wrap.hidden = false;
        btn.classList.add("on");
        btn.setAttribute("aria-expanded", "true");
        syncNotebookVisibility();
        input.focus({ preventScroll: true });
        if (wasHidden) searchTasksExpanded = false;
        clearTimeout(searchTimer);
        searchAbort?.abort();
        searchSeq++;
        renderSearchResults(q, preloaded.results, preloaded.total || preloaded.results.length, !!preloaded.has_more);
        ensureHistoryLoaded();
        return true;
      }
      openSuperSearch(false);
      return true;
    };
    const selectSearchTask = (task) => {
      if (!task?.action) return;
      closeSuperSearch(false);
      if (document.activeElement === input) input?.blur();
      const act = task.action;
      if (act.kind === "worker") {
        if (act.paneId) {
          markHerdSeenForPane(act.paneId);
          renderSessions();
        }
        openWorkerFromAnywhere({
          worker: act.worker || "",
          paneId: act.paneId || "",
          histId: act.histId || "",
          archiveOnly: !!act.archiveOnly,
        });
      } else if (act.kind === "pane" && act.paneId) {
        markHerdSeenForPane(act.paneId);
        renderSessions();
        openWorkerFromAnywhere({ paneId: act.paneId });
      } else if (act.kind === "ext" && act.extId) {
        location.hash = "#/x/" + encodeURIComponent(act.extId);
        route();
      } else if (act.kind === "hist" && act.histId) {
        location.hash = "#/h/" + encodeURIComponent(act.histId);
        route();
      }
    };
    const selectSearchHit = (hitOrId) => {
      const hit = typeof hitOrId === "string" ? { id: hitOrId, targetId: "" } : (hitOrId || {});
      const id = hit.id || "";
      if (!id) return;
      const vv = window.visualViewport;
      const recentlyFocused = document.activeElement === input || (searchInputLastFocusedAt > 0 && performance.now() - searchInputLastFocusedAt < 1200);
      const vvShrunk = !!(vv && typeof innerHeight === "number" && innerHeight - vv.height > 80);
      const kbActive = !!(vvShrunk || lastKI > 0 || lastKT > 0 || (lastBaseH > 0 && lastVHNum > 0 && lastBaseH - lastVHNum > 80));
      const expectKbDismiss = !!(kbActive || (recentlyFocused && (narrow() || isTabletTouchLockEligible())));
      closeSuperSearch(false);
      if (document.activeElement === input) input?.blur();
      jumpToEntry(id, {
        sourceId: id,
        targetId: hit.targetId || "",
        expectKbDismiss,
      });
    };
    const searchIme = trackIME(input);
    const scheduleSearchInput = () => {
      const raw = input.value;
      if (clearBtn) clearBtn.hidden = !raw.length;
      clearTimeout(searchTimer);
      const q = raw.trim();
      if (!q) {
        searchAbort?.abort();
        searchSeq++;
        renderSearchResults("", [], 0, false);
        return;
      }
      const localHits = searchTasksLocal(q);
      if (localHits.length) {
        renderSearchResults(q, [], 0, false, { pendingRemote: true });
      }
      searchTimer = setTimeout(() => runSuperSearch(raw), 180);
    };
    btn?.addEventListener("click", (e) => {
      e.preventDefault();
      if (!superSearchOpen || wrap.hidden || wrap.hasAttribute?.("data-closing")) openSuperSearch(false);
      else closeSuperSearch(true);
    });
    clearBtn?.addEventListener("click", () => {
      clearTimeout(searchTimer);
      searchAbort?.abort();
      searchSeq++;
      input.value = "";
      clearBtn.hidden = true;
      renderSearchResults("", [], 0, false);
      input.focus({ preventScroll: true });
    });
    closeBtn?.addEventListener("click", () => closeSuperSearch(true));
    wrap?.addEventListener("mousedown", (e) => {
      if (e.target === wrap) closeSuperSearch(false);
    });
    input?.addEventListener("input", () => {
      if (searchIme.composing) return;
      scheduleSearchInput();
    });
    input?.addEventListener("compositionend", () => {
      scheduleSearchInput();
    });
    input?.addEventListener("focus", () => {
      searchInputLastFocusedAt = performance.now();
      const q = input.value.trim();
      if (q === searchQuery && searchFlat.length && panel.hidden) showSearchPanel();
    });
    input?.addEventListener("blur", () => {
      searchInputLastFocusedAt = performance.now();
    });
    input?.addEventListener("keydown", (e) => {
      if (isIMEComposing(e, searchIme)) return;
      if (isPostCompositionSafariEnter(e, searchIme)) { e.preventDefault(); return; }
      if (e.key === "ArrowDown" && searchFlat.length) {
        e.preventDefault();
        if (panel.hidden) showSearchPanel();
        searchIdx = (searchIdx + 1) % searchFlat.length;
        syncSearchActive(true);
      } else if (e.key === "ArrowUp" && searchFlat.length) {
        e.preventDefault();
        if (panel.hidden) showSearchPanel();
        searchIdx = (searchIdx - 1 + searchFlat.length) % searchFlat.length;
        syncSearchActive(true);
      } else if (e.key === "Enter") {
        e.preventDefault();
        const q = input.value.trim();
        if (q === searchQuery && searchFlat.length) {
          const active = searchFlat[Math.max(0, searchIdx)];
          if (active?.kind === "task") selectSearchTask(active.task);
          else if (active?.kind === "hit" && active.hit?.id) selectSearchHit({ id: active.hit.id, targetId: active.hit.target_id || "" });
        } else if (q) {
          clearTimeout(searchTimer);
          runSuperSearch(q);
        }
      }
    });
    listEl?.addEventListener("mousemove", (e) => {
      const item = e.target.closest(".ss-item");
      if (!item) return;
      const idx = $$(".ss-item", listEl).indexOf(item);
      if (idx >= 0 && idx !== searchIdx) {
        searchIdx = idx;
        syncSearchActive(false);
      }
    });
    listEl?.addEventListener("click", (e) => {
      const toggle = e.target.closest("[data-act=ss-tasks-toggle]");
      if (toggle) {
        e.preventDefault();
        searchTasksExpanded = !searchTasksExpanded;
        renderSearchResults(searchQuery, searchHits, searchTotal, searchHasMore);
        input?.focus({ preventScroll: true });
        return;
      }
      const taskItem = e.target.closest(".ss-item[data-task-idx]");
      if (taskItem) {
        const ti = Number(taskItem.dataset.taskIdx);
        const shown = searchTasksExpanded ? searchTasks : searchTasks.slice(0, SEARCH_TASK_COLLAPSED_N);
        if (Number.isInteger(ti) && shown[ti]) {
          e.preventDefault();
          selectSearchTask(shown[ti]);
          return;
        }
      }
      const item = e.target.closest(".ss-item[data-hit-id]");
      if (item) {
        e.preventDefault();
        selectSearchHit({ id: item.dataset.hitId, targetId: item.dataset.targetId || "" });
      }
    });
    document.addEventListener("mousedown", (e) => {
      if (!superSearchOpen || !wrap || wrap.hidden || wrap.hasAttribute?.("data-closing")) return;
      if ((card && card.contains(e.target)) || btn?.contains(e.target)) return;
      closeSuperSearch(false);
    });
    document.addEventListener("keydown", (e) => {
      if (view !== "collie" || document.querySelector("dialog[open]")) return;
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        openSuperSearch(true);
        return;
      }
      if (e.key === "Escape" && superSearchOpen && wrap && !wrap.hidden && !wrap.hasAttribute?.("data-closing") && !e.isComposing && e.keyCode !== 229) {
        if (pickOpen || pendingOpen) return;
        e.preventDefault();
        closeSuperSearch(true);
      }
    });
  }
  function hideSearchPanel() {
    window.__collieHideSearchPanel?.();
  }

  function cancelInitialAnchor() {
    if (!ScrollController.initialAnchor) return;
    clearTimeout(ScrollController.initialAnchor.timer);
    try { ScrollController.initialAnchor.ro?.disconnect?.(); } catch {}
    ScrollController.initialAnchor = null;
  }
  function hasPendingUnreadImages(box, sepEl) {
    if (!box || !sepEl || typeof box.querySelectorAll !== "function") return false;
    const canCompare = typeof sepEl.compareDocumentPosition === "function";
    const afterSep = (el) => !canCompare || !!(sepEl.compareDocumentPosition(el) & 4);
    for (const img of box.querySelectorAll("img") || []) {
      if (!img) continue;
      const hasSrc = !!img.getAttribute?.("src");
      const pendingThumb = !hasSrc && !!img.parentElement?.classList?.contains?.("thumb") && !img.parentElement.classList.contains("broken");
      if (!pendingThumb && !(hasSrc && img.complete === false)) continue;
      if (afterSep(img)) return true;
    }
    for (const el of box.querySelectorAll(".rv-mermaid.is-pending, .rv-svg.is-pending, .md-math-pending, video.att-video-el") || []) {
      if (!el) continue;
      if (el.tagName === "VIDEO" && ((el.readyState || 0) >= 1 || el.closest?.(".att-video-card")?.classList?.contains("is-ready"))) continue;
      if (afterSep(el)) return true;
    }
    return false;
  }
  function placeUnreadAnchor(scroller, sepEl, preRead = null) {
    const sh = preRead ? preRead.scrollHeight : scroller.scrollHeight;
    const ch = preRead ? preRead.clientHeight : scroller.clientHeight;
    const curST = preRead ? preRead.scrollTop : scroller.scrollTop;
    const maxTop = Math.max(0, sh - ch);
    const sr = preRead?.scRect || scroller.getBoundingClientRect();
    const sepRect = preRead?.sepRect || sepEl.getBoundingClientRect();
    const sepTop = curST + (sepRect.top - sr.top);
    const wantTop = Math.max(0, Math.min(maxTop, sepTop - UNREAD_TOP_PAD));
    // Whenever scrolling all the way to bottom already keeps #unread-sep
    // completely inside the viewport, all unread messages fit in one screen.
    const fitsAtBottom = maxTop <= 0 || sepTop - UNREAD_TOP_PAD >= maxTop;
    if (fitsAtBottom) {
      ScrollController.clearRestore();
      ScrollController.setBottomStick(true);
      ScrollController.snapToBottom(scroller, 120, preRead ? sh : -1, preRead ? ch : -1);
      return { fitsAtBottom: true, wantTop: maxTop };
    }
    ScrollController.markProgrammatic(240);
    ScrollController.setBottomStick(false);
    scroller.scrollTop = wantTop;
    ScrollController.noteProgPos(scroller, false, preRead ? wantTop : null);
    return { fitsAtBottom: false, wantTop };
  }
  function applyInitialAnchor(fromResize = false) {
    if (!collieInitialAnchor) return;
    if (view !== "collie") { cancelInitialAnchor(); return; }
    if (isMainOverlayBlocked() || pendingUnreadAnchorOnVisible) return;
    if (performance.now() > collieInitialAnchor.until) { cancelInitialAnchor(); return; }
    if (activeThreadRoot || collieLayoutLock || olderBusy) return;
    const box = $("#super-thread"), sc = box?.parentElement;
    if (!sc || sc.clientHeight <= 0) return;
    const sh = sc.scrollHeight, ch = sc.clientHeight;
    if (fromResize && sh === collieInitialAnchor.lastH && ch === collieInitialAnchor.lastCH) {
      if (collieInitialAnchor.mode === "bottom" && sh - sc.scrollTop - ch <= 1) return;
    }
    collieInitialAnchor.lastH = sh;
    collieInitialAnchor.lastCH = ch;
    if (collieInitialAnchor.mode === "bottom") {
      ScrollController.snapToBottom(sc, 120);
      const snap = { routeKey: "collie", atBottom: true, scrollTop: sc.scrollTop, anchorId: "", anchorOffset: 0, readCursorId: readCursorId || "", wasUnreadAnchor: false };
      if (typeof navCur === "number") scrollByIdx.set(navCur, snap);
      scrollByRoute.set("collie", snap);
      updateSuperJump();
      maybeScheduleReadAtBottom();
      if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ allowDwellArm: true });
      return;
    }
    const sepEl = sessionUnreadMarkerId ? $("#unread-sep", box) : null;
    if (!sepEl) { cancelInitialAnchor(); return; }
    const placed = placeUnreadAnchor(sc, sepEl);
    if (placed.fitsAtBottom) {
      // Keep mode as "unread-auto" rather than locking one-way to "bottom" so
      // late-loading images expanding below #unread-sep can flip back cleanly.
      collieInitialAnchor.mode = "unread-auto";
      collieInitialAnchor.atBottom = true;
      ScrollController.clearRestore();
      const snap = { routeKey: "collie", atBottom: true, scrollTop: sc.scrollTop, anchorId: "", anchorOffset: 0, readCursorId: readCursorId || "", wasUnreadAnchor: false };
      if (typeof navCur === "number") scrollByIdx.set(navCur, snap);
      scrollByRoute.set("collie", snap);
      if (!hasPendingUnreadImages(box, sepEl)) {
        maybeScheduleReadAtBottom({ deferCursor: true });
      }
    } else {
      collieInitialAnchor.mode = "unread";
      collieInitialAnchor.atBottom = false;
      if (pendingReadDeferCursor || readSyncTimer) cancelPendingChatRead();
      ScrollController.setRestore({
        unreadSep: true,
        anchorId: sessionUnreadMarkerId,
        anchorOffset: UNREAD_TOP_PAD,
        atBottom: false,
        scrollTop: placed.wantTop,
        until: collieInitialAnchor.until,
      });
      captureViewScroll("collie", null, navCur);
    }
    updateSuperJump();
    if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ allowDwellArm: true });
  }
  function beginInitialAnchor(mode, opts = {}) {
    cancelInitialAnchor();
    const box = $("#super-thread"), sc = box?.parentElement;
    if (!box || !sc) return;
    const until = performance.now() + INITIAL_ANCHOR_MS;
    let ro = null;
    if (typeof ResizeObserver === "function") {
      ro = new ResizeObserver(() => { applyInitialAnchor(true); });
      try { ro.observe(box); } catch {}
      try { ro.observe(sc); } catch {}
    }
    const timer = setTimeout(() => {
      const wasAutoBottom = collieInitialAnchor?.mode === "unread-auto" && collieInitialAnchor.atBottom;
      cancelInitialAnchor();
      syncCollieResizeBaseline();
      if (wasAutoBottom) maybeScheduleReadAtBottom({ deferCursor: true });
    }, INITIAL_ANCHOR_MS);
    collieInitialAnchor = { mode, atBottom: mode === "bottom" || !!opts.atBottom, until, timer, ro, lastH: sc.scrollHeight, lastCH: sc.clientHeight };
  }

  let superBodyKey = "", superDomGen = 0, superAsksGen = 0;
  let _superPatchTpl = null;
  function canPatchSuperDom(box) {
    if (!box || typeof box.insertBefore !== "function" || typeof box.replaceChild !== "function"
      || typeof box.removeChild !== "function" || typeof box.appendChild !== "function") {
      return false;
    }
    if (typeof document?.createElement !== "function") return false;
    if (!_superPatchTpl) {
      const tpl = document.createElement("template");
      if (!tpl || !tpl.content) return false;
      _superPatchTpl = tpl;
    }
    return true;
  }
  function parseSuperNode(html) {
    _superPatchTpl.innerHTML = html;
    return _superPatchTpl.content.firstElementChild;
  }
  const PIN_EYEBROW_FALLBACK_MS = 260;
  function renderPinEyebrowHtml(open = true) {
    const lbl = esc(tx("collie.pinned", "书签"));
    return `<div class="pin-eyebrow${open ? " is-open" : ""}"${open ? "" : ' aria-hidden="true"'}><div class="pin-eyebrow-inner"><div class="pin-ind">${ICON_PIN}<span>${lbl}</span></div></div></div>`;
  }
  function findDirectPinEyebrow(hostEl) {
    if (!hostEl) return null;
    for (let ch = hostEl.firstElementChild; ch; ch = ch.nextElementSibling) {
      if (ch.classList?.contains?.("pin-eyebrow")) return ch;
    }
    return null;
  }
  function cancelPinEyebrowTimers(pinEl) {
    if (!pinEl) return;
    pinEl._pinAnimGen = (pinEl._pinAnimGen || 0) + 1;
    if (pinEl._pinOpenRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(pinEl._pinOpenRAF);
      pinEl._pinOpenRAF = 0;
    }
    if (pinEl._pinCloseTimer) {
      clearTimeout(pinEl._pinCloseTimer);
      pinEl._pinCloseTimer = 0;
    }
    if (pinEl._pinCloseOnEnd && typeof pinEl.removeEventListener === "function") {
      pinEl.removeEventListener("transitionend", pinEl._pinCloseOnEnd);
      pinEl._pinCloseOnEnd = null;
    }
  }
  function syncPinEyebrowLabel(pinEl) {
    const span = pinEl?.querySelector?.(".pin-ind span");
    if (!span) return;
    const want = tx("collie.pinned", "书签");
    if (span.textContent !== want) span.textContent = want;
  }
  function patchPinEyebrowInPlace(hostEl, wantPinned, opts = null) {
    if (!hostEl) return { layoutChanged: false };
    const want = !!wantPinned;
    const animate = opts?.animate !== false && !prefersReducedMotion();
    const curPin = findDirectPinEyebrow(hostEl);
    if (want) {
      if (curPin && curPin.parentNode === hostEl) {
        syncPinEyebrowLabel(curPin);
        if (curPin.classList?.contains?.("is-closing")) {
          cancelPinEyebrowTimers(curPin);
          curPin.classList?.remove?.("is-closing");
          curPin.removeAttribute?.("aria-hidden");
          curPin.classList?.add?.("is-open");
          return { layoutChanged: true };
        }
        if (!curPin.classList?.contains?.("is-open")) {
          if (!animate || !curPin._pinOpenRAF) {
            cancelPinEyebrowTimers(curPin);
            curPin.removeAttribute?.("aria-hidden");
            curPin.classList?.add?.("is-open");
            return { layoutChanged: true };
          }
        }
        return { layoutChanged: false };
      }
      const pinEl = parseSuperNode(renderPinEyebrowHtml(!animate));
      if (!pinEl) return { layoutChanged: false };
      const refEl = hostEl.firstElementChild || null;
      if (refEl && refEl.parentNode === hostEl) hostEl.insertBefore(pinEl, refEl);
      else hostEl.insertBefore(pinEl, hostEl.firstChild || null);
      if (animate) {
        const gen = (pinEl._pinAnimGen = (pinEl._pinAnimGen || 0) + 1);
        const openNow = () => {
          pinEl._pinOpenRAF = 0;
          if (pinEl._pinAnimGen !== gen || pinEl.parentNode !== hostEl) return;
          pinEl.removeAttribute?.("aria-hidden");
          pinEl.classList?.add?.("is-open");
        };
        if (typeof requestAnimationFrame === "function") {
          pinEl._pinOpenRAF = requestAnimationFrame(() => {
            pinEl._pinOpenRAF = 0;
            if (pinEl._pinAnimGen !== gen || pinEl.parentNode !== hostEl) return;
            pinEl._pinOpenRAF = requestAnimationFrame(openNow);
          });
        } else {
          openNow();
        }
      }
      return { layoutChanged: true };
    }
    if (!curPin || curPin.parentNode !== hostEl) return { layoutChanged: false };
    if (curPin.classList?.contains?.("is-closing")) {
      if (!animate) {
        cancelPinEyebrowTimers(curPin);
        if (curPin.parentNode === hostEl) hostEl.removeChild(curPin);
        return { layoutChanged: true };
      }
      return { layoutChanged: false };
    }
    const wasOpen = !!curPin.classList?.contains?.("is-open");
    cancelPinEyebrowTimers(curPin);
    if (!animate || !wasOpen) {
      hostEl.removeChild(curPin);
      return { layoutChanged: true };
    }
    const gen = curPin._pinAnimGen;
    curPin.classList?.remove?.("is-open");
    curPin.classList?.add?.("is-closing");
    curPin.setAttribute?.("aria-hidden", "true");
    let done = false;
    const finish = () => {
      if (done || curPin._pinAnimGen !== gen) return;
      done = true;
      cancelPinEyebrowTimers(curPin);
      if (curPin.parentNode === hostEl) hostEl.removeChild(curPin);
    };
    if (typeof curPin.addEventListener === "function") {
      const onEnd = (ev) => {
        if (ev && ev.target && ev.target !== curPin) return;
        if (ev && ev.propertyName && ev.propertyName !== "opacity") return;
        finish();
      };
      curPin._pinCloseOnEnd = onEnd;
      curPin.addEventListener("transitionend", onEnd);
    }
    curPin._pinCloseTimer = setTimeout(finish, PIN_EYEBROW_FALLBACK_MS);
    return { layoutChanged: true };
  }
  function findDirectQuoteEl(hostEl) {
    if (!hostEl) return null;
    for (let ch = hostEl.firstElementChild; ch; ch = ch.nextElementSibling) {
      if (ch.classList?.contains?.("re")) return ch;
    }
    return null;
  }
  function findQuoteInsertBefore(hostEl) {
    if (!hostEl) return null;
    for (let ch = hostEl.firstElementChild; ch; ch = ch.nextElementSibling) {
      if (ch.classList?.contains?.("pin-eyebrow") || ch.classList?.contains?.("pin-ind") || ch.classList?.contains?.("src-badge")) continue;
      return ch;
    }
    return null;
  }
  function patchQuoteNodeInPlace(hostEl, item, onBeforeMutate) {
    if (!hostEl || !item) return { layoutChanged: false };
    const oldRe = findDirectQuoteEl(hostEl);
    const wantQuote = !!item.hasQuote;
    if (!wantQuote) {
      if (oldRe && oldRe.parentNode === hostEl) {
        if (typeof onBeforeMutate === "function") onBeforeMutate();
        hostEl.removeChild(oldRe);
        return { layoutChanged: true };
      }
      return { layoutChanged: false };
    }
    const quoteHtml = typeof item.renderQuote === "function" ? item.renderQuote() : "";
    const freshRe = quoteHtml ? parseSuperNode(quoteHtml) : null;
    if (!freshRe) {
      if (oldRe && oldRe.parentNode === hostEl) {
        if (typeof onBeforeMutate === "function") onBeforeMutate();
        hostEl.removeChild(oldRe);
        return { layoutChanged: true };
      }
      return { layoutChanged: false };
    }
    if (oldRe && oldRe.parentNode === hostEl) {
      if (oldRe.tagName === freshRe.tagName
        && oldRe.tagName === "BUTTON"
        && oldRe.dataset?.openThread === freshRe.dataset?.openThread) {
        const oldTopic = oldRe.querySelector?.(".re-topic")?.textContent || "";
        const newTopic = freshRe.querySelector?.(".re-topic")?.textContent || "";
        const oldSnip = oldRe.querySelector?.(".re-snip")?.textContent || "";
        const newSnip = freshRe.querySelector?.(".re-snip")?.textContent || "";
        if (oldTopic === newTopic && oldSnip === newSnip) {
          const nextFocus = freshRe.dataset?.focusMsg || "";
          if (nextFocus && oldRe.dataset) oldRe.dataset.focusMsg = nextFocus;
          const nextGoto = freshRe.dataset?.goto || "";
          if (oldRe.dataset) {
            if (nextGoto) oldRe.dataset.goto = nextGoto;
            else delete oldRe.dataset.goto;
          }
          const nextTitle = freshRe.getAttribute?.("title") || "";
          if (nextTitle && oldRe.getAttribute?.("title") !== nextTitle) oldRe.setAttribute("title", nextTitle);
          const oldTail = oldRe.querySelector?.(".re-tail");
          const newTail = freshRe.querySelector?.(".re-tail");
          if (oldTail && newTail) {
            if (oldTail.innerHTML !== newTail.innerHTML) oldTail.innerHTML = newTail.innerHTML;
          } else if (oldTail && !newTail && oldTail.parentNode === oldRe) {
            oldRe.removeChild(oldTail);
          } else if (!oldTail && newTail) {
            oldRe.appendChild(newTail);
          }
          return { layoutChanged: false };
        }
      }
      if (typeof onBeforeMutate === "function") onBeforeMutate();
      hostEl.replaceChild(freshRe, oldRe);
      return { layoutChanged: true };
    }
    if (typeof onBeforeMutate === "function") onBeforeMutate();
    const refEl = findQuoteInsertBefore(hostEl);
    if (refEl && refEl.parentNode === hostEl) hostEl.insertBefore(freshRe, refEl);
    else hostEl.insertBefore(freshRe, hostEl.firstChild);
    return { layoutChanged: true };
  }
  function promoteUserNodeInPlace(el, item, onBeforeMutate) {
    const bubbleRow = el.querySelector?.(":scope > .mine-bubble-row") || null;
    const msgEl = bubbleRow ? bubbleRow.querySelector?.(".msg.user") : el.querySelector?.(".msg.user");
    if (!msgEl) return null;
    const prevPinned = !!el.classList?.contains("is-pinned");
    const ms = item.msgState !== undefined ? item.msgState : (item.silentAck ? { kind: "silent_ack", entryId: item.entryId || "", reason: "", busy: false } : null);
    const wantSilentAck = ms?.kind === "silent_ack";
    const wantReaction = !!(item.hasReaction || (ms && (ms.kind === "reaction" || (ms.kind === "silent_ack" && Array.isArray(ms.reactions) && ms.reactions.some((r) => !r.implicitSilentAck)))));
    const wantMsgState = !!ms && ms.kind !== "silent_ack" && ms.kind !== "reaction";
    const curBar = el.querySelector?.(":scope > .mine-state-bar") || null;
    const curReplyRow = el.querySelector?.(":scope > .mine-reply-row") || null;
    const prevBelowBar = !!curBar;
    const wantBelowBar = userHasBelowStateBar(ms);
    const prevReplyJump = !!curReplyRow;
    const wantReplyJump = !!(item.replyJump && item.replyJump.replyId);
    const hasMedia = el.classList?.contains("has-media");
    const prevHasQuote = !!el.classList?.contains("has-quote");
    const hasQuote = item.hasQuote !== undefined ? !!item.hasQuote : prevHasQuote;
    const isMediaOnly = el.classList?.contains("is-media-only");
    const quoteChanged = item.quoteSig !== undefined && el._collieQuoteSig !== item.quoteSig;
    const structuralLayoutDelta = prevPinned !== !!item.pinned || prevHasQuote !== hasQuote || prevBelowBar !== wantBelowBar || prevReplyJump !== wantReplyJump;
    if (structuralLayoutDelta && typeof onBeforeMutate === "function") onBeforeMutate();
    const nextCls = `mine${hasMedia ? " has-media" : ""}${hasQuote ? " has-quote" : ""}${isMediaOnly ? " is-media-only" : ""}${item.pinned ? " is-pinned" : ""}${wantSilentAck ? " has-silent-ack" : ""}${wantReaction ? " has-reaction" : ""}${wantMsgState ? " has-msg-state" : ""}`;
    if (el.className !== nextCls) el.className = nextCls;
    if (item.rootId) el.dataset.threadRoot = item.rootId;
    else delete el.dataset.threadRoot;
    if (msgEl.dataset.id !== (item.entryId || "")) msgEl.dataset.id = item.entryId || "";
    if (msgEl.classList?.contains("is-user-fold")) {
      const prevFk = msgEl.dataset.foldKey || "";
      const nextFk = item.entryId || item.key || "";
      if (nextFk && nextFk !== prevFk) {
        msgEl.dataset.foldKey = nextFk;
        if (msgEl.classList.contains("is-expanded") || (prevFk && expandedUserFoldKeys.has(prevFk))) {
          if (prevFk) expandedUserFoldKeys.delete(prevFk);
          expandedUserFoldKeys.add(nextFk);
        }
      }
    }
    let layoutChanged = structuralLayoutDelta;
    if (quoteChanged) {
      const qRes = patchQuoteNodeInPlace(el, item, onBeforeMutate);
      if (qRes.layoutChanged) layoutChanged = true;
      el._collieQuoteSig = item.quoteSig;
    }
    const curRe = el.querySelector?.(":scope > .re[data-focus-msg]") || el.querySelector?.(".re[data-focus-msg]");
    if (curRe && item.entryId && curRe.dataset.focusMsg !== item.entryId) curRe.dataset.focusMsg = item.entryId;
    const nextTitle = item.at ? fullTime(item.at) : "";
    if (nextTitle) msgEl.setAttribute("title", nextTitle);
    else msgEl.removeAttribute("title");
    const pinRes = patchPinEyebrowInPlace(el, item.pinned);
    if (pinRes.layoutChanged) layoutChanged = true;
    if (bubbleRow) {
      const curPawSlot = bubbleRow.querySelector?.(":scope > .silent-ack-slot");
      patchUserLeftPawSlotInPlace(bubbleRow, curPawSlot, wantReplyJump ? null : ms, null, { immediate: wantReplyJump });
    }
    const barRefEl = curReplyRow || el.querySelector?.(":scope > .inplace-receipts") || el.querySelector?.(":scope > .msg-acts") || null;
    const barRes = patchUserBelowStateBarInPlace(el, curBar, ms, barRefEl);
    if (barRes.layoutChanged) layoutChanged = true;
    const jumpRefEl = el.querySelector?.(":scope > .inplace-receipts") || el.querySelector?.(":scope > .msg-acts") || null;
    const jumpRes = patchUserReplyRowInPlace(el, curReplyRow, item.replyJump || null, wantReplyJump ? ms : null, jumpRefEl);
    if (jumpRes.layoutChanged) layoutChanged = true;
    const oldActs = el.querySelector?.(":scope > .msg-acts") || null;
    if (oldActs && oldActs.parentNode === el && el._collieEntryId === (item.entryId || "") && item.entryId) {
      const wantFocusRoot = item.rootId || "";
      const oldFocusBtn = oldActs.querySelector?.(".focus-btn");
      const copyBtn = oldActs.querySelector?.("[data-copy]");
      if (!wantFocusRoot) {
        if (oldFocusBtn && oldFocusBtn.parentNode === oldActs) oldActs.removeChild(oldFocusBtn);
      } else if (oldFocusBtn && oldFocusBtn.parentNode === oldActs) {
        if (oldFocusBtn.dataset) {
          if (oldFocusBtn.dataset.openThread !== wantFocusRoot) oldFocusBtn.dataset.openThread = wantFocusRoot;
          if (oldFocusBtn.dataset.focusMsg !== item.entryId) oldFocusBtn.dataset.focusMsg = item.entryId;
        }
      } else {
        const nextFocusBtn = parseSuperNode(focusActBtn(item.entryId, wantFocusRoot));
        if (nextFocusBtn) oldActs.insertBefore(nextFocusBtn, copyBtn || null);
      }
      const oldShareBtn = oldActs.querySelector?.(".share-btn[data-share]");
      if (oldShareBtn && oldShareBtn.parentNode === oldActs) oldActs.removeChild(oldShareBtn);
      const pinBtn = oldActs.querySelector?.(".pin-btn[data-pin]");
      if (pinBtn) {
        const wantPin = !!item.pinned;
        pinBtn.classList?.toggle?.("on", wantPin);
        pinBtn.setAttribute?.("aria-pressed", String(wantPin));
        const pinLbl = wantPin ? tx("collie.unpin", "取消书签") : tx("collie.pin", "加入书签");
        if (pinBtn.getAttribute?.("title") !== pinLbl) {
          pinBtn.setAttribute?.("title", pinLbl);
          pinBtn.setAttribute?.("aria-label", pinLbl);
        }
      }
    } else {
      const footHtml = item.renderFoot ? item.renderFoot() : "";
      if (footHtml) {
        const newFoot = parseSuperNode(footHtml);
        if (newFoot) {
          if (oldActs && oldActs.parentNode === el) el.replaceChild(newFoot, oldActs);
          else el.appendChild(newFoot);
        }
        if (!oldActs || oldActs.className !== newFoot?.className) layoutChanged = true;
      } else if (oldActs && oldActs.parentNode === el) {
        el.removeChild(oldActs);
        layoutChanged = true;
      }
    }
    el._collieSig = item.sig;
    el._collieKey = item.key;
    el._collieEntryId = item.entryId || "";
    return { layoutChanged };
  }
  function findCollieFootEl(msgEl) {
    if (!msgEl) return null;
    const lastCh = msgEl.lastElementChild;
    if (lastCh && lastCh.classList?.contains("msg-acts")) return lastCh;
    const found = msgEl.querySelector?.(":scope > .msg-acts") || null;
    return found && found.parentNode === msgEl ? found : null;
  }
  function patchCollieActsInPlace(actsEl, item) {
    if (!actsEl || !item?.entryId) return false;
    const reBtn = actsEl.querySelector?.(".re-btn[data-re]");
    const copyBtn = actsEl.querySelector?.("[data-copy]");
    const clapBtn = actsEl.querySelector?.(".clap-btn[data-clap]");
    const downvoteBtn = actsEl.querySelector?.(".downvote-btn[data-downvote]");
    const dvNoteBtn = actsEl.querySelector?.(".dv-note-btn[data-dv-note]");
    if (!reBtn || reBtn.parentNode !== actsEl || reBtn.dataset?.re !== item.entryId) return false;
    if (!copyBtn || copyBtn.parentNode !== actsEl || !clapBtn || clapBtn.parentNode !== actsEl || !downvoteBtn || downvoteBtn.parentNode !== actsEl || !dvNoteBtn || dvNoteBtn.parentNode !== actsEl) return false;

    const oldGroundingBtn = actsEl.querySelector?.(":scope > .grounding-btn") || actsEl.querySelector?.(".grounding-btn");
    const wantGroundingSig = item.hasGrounding ? (item.groundingSig || "") : "";
    if (!wantGroundingSig) {
      if (oldGroundingBtn && oldGroundingBtn.parentNode === actsEl) actsEl.removeChild(oldGroundingBtn);
    } else if (!oldGroundingBtn || oldGroundingBtn.parentNode !== actsEl || (oldGroundingBtn.dataset?.groundingSig || "") !== wantGroundingSig) {
      const grEntry = item.entry || findChatEntryById(item.entryId);
      if (oldGroundingBtn && oldGroundingBtn.parentNode === actsEl
        && (oldGroundingBtn.dataset?.groundingVerify || "") === (item.entryId || "")
        && grEntry && typeof applyGroundingHintBtnState === "function"
        && applyGroundingHintBtnState(oldGroundingBtn, grEntry)) {
        // Updated in-place to preserve keyboard focus and CSS transitions.
      } else {
        const nextGrHtml = grEntry && typeof renderGroundingHintBtnHtml === "function" ? renderGroundingHintBtnHtml(grEntry, "main") : "";
        const nextGrBtn = nextGrHtml ? parseSuperNode(nextGrHtml) : null;
        if (nextGrBtn) {
          if (oldGroundingBtn && oldGroundingBtn.parentNode === actsEl) actsEl.replaceChild(nextGrBtn, oldGroundingBtn);
          else actsEl.insertBefore(nextGrBtn, actsEl.firstElementChild || clapBtn);
        } else if (oldGroundingBtn && oldGroundingBtn.parentNode === actsEl) {
          actsEl.removeChild(oldGroundingBtn);
        }
      }
    }

    const oldCopyOpenBtn = actsEl.querySelector?.(".copy-open-btn");
    const wantCopyOpenTarget = item.hasCoCheck ? null : item.copyOpenTarget;
    const wantCopyOpenUrl = item.hasCoCheck ? "" : (item.copyOpenUrl || "");
    const wantCopyOpenHandoff = item.hasCoCheck ? false : !!item.copyOpenHandoff;
    const wantCopyOpenLabel = wantCopyOpenTarget?.label || "";
    if (!wantCopyOpenUrl) {
      if (oldCopyOpenBtn && oldCopyOpenBtn.parentNode === actsEl) actsEl.removeChild(oldCopyOpenBtn);
    } else if (oldCopyOpenBtn && oldCopyOpenBtn.parentNode === actsEl
      && (oldCopyOpenBtn.dataset?.sourceUrl || "") === wantCopyOpenUrl
      && (oldCopyOpenBtn.dataset?.sourceHandoff === "1") === wantCopyOpenHandoff
      && (oldCopyOpenBtn.dataset?.sourceLabel || "") === wantCopyOpenLabel) {
      applyCopyOpenBtnState(oldCopyOpenBtn, !!item.copyOpenUsed, wantCopyOpenTarget || null);
    } else {
      const targetObj = wantCopyOpenTarget || { url: wantCopyOpenUrl, handoff: wantCopyOpenHandoff, label: wantCopyOpenLabel };
      const nextCopyOpenHtml = renderCopyOpenBtnHtml(item.entryId, targetObj, "main");
      const nextCopyOpenBtn = nextCopyOpenHtml ? parseSuperNode(nextCopyOpenHtml) : null;
      if (nextCopyOpenBtn) {
        if (oldCopyOpenBtn && oldCopyOpenBtn.parentNode === actsEl) actsEl.replaceChild(nextCopyOpenBtn, oldCopyOpenBtn);
        else actsEl.insertBefore(nextCopyOpenBtn, clapBtn || actsEl.firstElementChild);
      } else if (oldCopyOpenBtn && oldCopyOpenBtn.parentNode === actsEl) {
        actsEl.removeChild(oldCopyOpenBtn);
      }
    }

    applyClapBtnState(clapBtn, item.claps);
    applyDownvoteBtnState(downvoteBtn, !!item.downvoted, !!item.dvNote, dvNoteBtn);

    const copyLbl = tx("common.copy", "复制");
    if (copyBtn.getAttribute?.("title") !== copyLbl) {
      copyBtn.setAttribute?.("title", copyLbl);
      copyBtn.setAttribute?.("aria-label", copyLbl);
    }
    const reLbl = tx("collie.quoteReply", "引用回复");
    if (reBtn.getAttribute?.("title") !== reLbl) {
      reBtn.setAttribute?.("title", reLbl);
      reBtn.setAttribute?.("aria-label", reLbl);
    }
    const shareBtn = actsEl.querySelector?.(".share-btn[data-share]");
    if (shareBtn && shareBtn.parentNode === actsEl) {
      const shareLbl = tx("share.btnTitle", "生成分享图");
      if (shareBtn.getAttribute?.("title") !== shareLbl) {
        shareBtn.setAttribute?.("title", shareLbl);
        shareBtn.setAttribute?.("aria-label", shareLbl);
      }
    }

    const wantFocusRoot = item.rootId || "";
    const oldFocusBtn = actsEl.querySelector?.(".focus-btn");
    const oldPinBtn = actsEl.querySelector?.(".pin-btn[data-pin]");
    const oldTimeRef = actsEl.querySelector?.(".t");
    if (!wantFocusRoot) {
      if (oldFocusBtn && oldFocusBtn.parentNode === actsEl) actsEl.removeChild(oldFocusBtn);
    } else if (oldFocusBtn && oldFocusBtn.parentNode === actsEl) {
      if (oldFocusBtn.dataset) {
        if (oldFocusBtn.dataset.openThread !== wantFocusRoot) oldFocusBtn.dataset.openThread = wantFocusRoot;
        if (oldFocusBtn.dataset.focusMsg !== item.entryId) oldFocusBtn.dataset.focusMsg = item.entryId;
      }
      const focusLbl = tx("collie.focusThread", "话题专注");
      if (oldFocusBtn.getAttribute?.("title") !== focusLbl) {
        oldFocusBtn.setAttribute?.("title", focusLbl);
        oldFocusBtn.setAttribute?.("aria-label", focusLbl);
      }
    } else {
      const nextFocusBtn = parseSuperNode(focusActBtn(item.entryId, wantFocusRoot));
      if (nextFocusBtn) actsEl.insertBefore(nextFocusBtn, oldPinBtn || oldTimeRef || null);
    }

    const wantPinned = !!item.pinned;
    if (oldPinBtn && oldPinBtn.parentNode === actsEl) {
      oldPinBtn.classList?.toggle?.("on", wantPinned);
      const wantPressed = String(wantPinned);
      if (oldPinBtn.getAttribute?.("aria-pressed") !== wantPressed) oldPinBtn.setAttribute?.("aria-pressed", wantPressed);
      const pinLbl = wantPinned ? tx("collie.unpin", "取消书签") : tx("collie.pin", "加入书签");
      if (oldPinBtn.getAttribute?.("title") !== pinLbl) {
        oldPinBtn.setAttribute?.("title", pinLbl);
        oldPinBtn.setAttribute?.("aria-label", pinLbl);
      }
    } else {
      const nextPinBtn = parseSuperNode(pinActBtn(item.entryId, wantPinned));
      if (nextPinBtn) actsEl.insertBefore(nextPinBtn, oldTimeRef || null);
    }

    if (item.at !== undefined) {
      const oldTime = actsEl.querySelector?.(".t");
      const wantTime = item.at ? sepTime(item.at) : "";
      if (!wantTime) {
        if (oldTime && oldTime.parentNode === actsEl) actsEl.removeChild(oldTime);
      } else if (oldTime && oldTime.parentNode === actsEl) {
        if (oldTime.textContent !== wantTime) oldTime.textContent = wantTime;
      } else {
        const nextTime = parseSuperNode(`<span class="t">${esc(wantTime)}</span>`);
        if (nextTime) actsEl.appendChild(nextTime);
      }
    }
    return true;
  }
  function patchCollieFootInPlace(msgEl, oldFoot, item) {
    if (oldFoot && oldFoot.parentNode === msgEl && item.entryId
      && oldFoot.classList?.contains?.("msg-acts") && patchCollieActsInPlace(oldFoot, item)) {
      return { layoutChanged: false };
    }
    const footHtml = item.renderFoot ? item.renderFoot() : "";
    if (footHtml) {
      const newFoot = parseSuperNode(footHtml);
      if (newFoot) {
        if (oldFoot && oldFoot.parentNode === msgEl) msgEl.replaceChild(newFoot, oldFoot);
        else msgEl.appendChild(newFoot);
      }
      return { layoutChanged: !oldFoot || oldFoot.className !== newFoot?.className };
    }
    if (oldFoot && oldFoot.parentNode === msgEl) {
      msgEl.removeChild(oldFoot);
      return { layoutChanged: true };
    }
    return { layoutChanged: false };
  }
  function patchCollieContentInPlace(el, item, onBeforeMutate) {
    if (!el || !item?.canPromoteCollieInPlace) return null;
    const msgEl = el.querySelector?.(".msg.assistant");
    if (!msgEl || msgEl.parentNode !== el) return null;
    const oldFoot = findCollieFootEl(msgEl);
    if (!oldFoot || oldFoot.parentNode !== msgEl || oldFoot.nextElementSibling) return null;

    const fresh = parseSuperNode(item.render());
    if (!fresh) return null;
    const freshMsg = fresh.querySelector?.(".msg.assistant");
    if (!freshMsg || freshMsg.parentNode !== fresh || !freshMsg.firstChild) return null;
    const freshFoot = findCollieFootEl(freshMsg);
    if (freshFoot && freshFoot.nextElementSibling) return null;

    if (typeof onBeforeMutate === "function") onBeforeMutate();
    if (typeof el._finishEnter === "function") el._finishEnter();

    if (el.className !== fresh.className) el.className = fresh.className;
    if (item.rootId) el.dataset.threadRoot = item.rootId;
    else delete el.dataset.threadRoot;
    const oldAv = el.querySelector?.(":scope > .avatar") || el.querySelector?.(".avatar");
    const freshAv = fresh.querySelector?.(":scope > .avatar") || fresh.querySelector?.(".avatar");
    if (oldAv && oldAv.parentNode === el && freshAv && oldAv.innerHTML !== freshAv.innerHTML) {
      oldAv.innerHTML = freshAv.innerHTML;
    }
    patchPinEyebrowInPlace(el, item.pinned);

    if (msgEl.dataset && msgEl.dataset.id !== (item.entryId || "")) msgEl.dataset.id = item.entryId || "";
    const nextTitle = freshMsg.getAttribute?.("title") || "";
    if (nextTitle) {
      if (msgEl.getAttribute?.("title") !== nextTitle) msgEl.setAttribute("title", nextTitle);
    } else if (msgEl.hasAttribute?.("title")) {
      msgEl.removeAttribute("title");
    }

    carryRichVisualState(msgEl, freshMsg);

    const liveAnchorKey = (node, isLive) => {
      if (!node || node.nodeType !== 1) return "";
      if (node.classList?.contains?.("re")) {
        return "re:" + (node.outerHTML || "");
      }
      if (node.hasAttribute?.("data-file-gallery-wrap") && node.dataset?.gallerySig) {
        return "gal:" + node.dataset.gallerySig;
      }
      if (node.classList?.contains?.("rv-html-card") && node.dataset?.rvHash) {
        if (isLive && node.dataset.rvMountedHash !== node.dataset.rvHash && node.dataset.rvMounting !== node.dataset.rvHash) return "";
        return "html:" + node.dataset.rvHash;
      }
      if (node.classList?.contains?.("decision-wrap") && node.dataset?.decision) {
        if (isLive && node.querySelector?.("[data-inline-box]")?.hidden !== false) return "";
        return "dec:" + node.dataset.decision;
      }
      return "";
    };
    const oldChildren = [];
    for (let ch = msgEl.firstChild; ch && ch !== oldFoot; ch = ch.nextSibling) oldChildren.push(ch);
    const freshChildren = [];
    for (let ch = freshMsg.firstChild; ch && ch !== freshFoot; ch = ch.nextSibling) freshChildren.push(ch);
    const liveBuckets = new Map();
    for (let i = 0; i < oldChildren.length; i++) {
      const k = liveAnchorKey(oldChildren[i], true);
      if (!k) continue;
      if (!liveBuckets.has(k)) liveBuckets.set(k, []);
      liveBuckets.get(k).push(i);
    }
    const pairs = [];
    let lastOldIdx = -1;
    if (liveBuckets.size > 0) {
      for (let fi = 0; fi < freshChildren.length; fi++) {
        const k = liveAnchorKey(freshChildren[fi], false);
        const q = k ? liveBuckets.get(k) : null;
        if (!q || !q.length) continue;
        let hitIdx = -1;
        while (q.length) {
          const cand = q.shift();
          if (cand > lastOldIdx) { hitIdx = cand; break; }
        }
        if (hitIdx >= 0) {
          pairs.push({ oldIdx: hitIdx, freshIdx: fi, key: k });
          lastOldIdx = hitIdx;
        }
      }
    }
    if (pairs.length > 0) {
      let oi = 0, fi = 0;
      for (let pi = 0; pi <= pairs.length; pi++) {
        const endOld = pi < pairs.length ? pairs[pi].oldIdx : oldChildren.length;
        const endFresh = pi < pairs.length ? pairs[pi].freshIdx : freshChildren.length;
        const refNode = pi < pairs.length ? oldChildren[endOld] : oldFoot;
        for (; oi < endOld; oi++) {
          const rm = oldChildren[oi];
          disposeHtmlCardsIn(rm);
          if (rm.parentNode === msgEl) msgEl.removeChild(rm);
        }
        if (fi < endFresh) {
          const frag = document.createDocumentFragment();
          for (; fi < endFresh; fi++) frag.appendChild(freshChildren[fi]);
          if (frag.firstChild) msgEl.insertBefore(frag, refNode);
        }
        if (pi < pairs.length) {
          const keptOld = oldChildren[endOld];
          const matchFresh = freshChildren[endFresh];
          if (pairs[pi].key.startsWith("dec:")) {
            patchDecisionWrapInPlace(keptOld, matchFresh);
          } else if (pairs[pi].key.startsWith("html:")) {
            const nt = matchFresh.dataset?.rvTitle;
            if (nt !== undefined && keptOld.dataset?.rvTitle !== nt) keptOld.dataset.rvTitle = nt;
            const nal = matchFresh.getAttribute?.("aria-label");
            if (nal && keptOld.getAttribute?.("aria-label") !== nal) keptOld.setAttribute("aria-label", nal);
            for (const sel of [".rv-html-foot", ".snap-files"]) {
              const oSub = keptOld.querySelector?.(sel);
              const nSub = matchFresh.querySelector?.(sel);
              if (oSub && nSub) {
                if (oSub.innerHTML !== nSub.innerHTML) oSub.innerHTML = nSub.innerHTML;
              } else if (oSub && !nSub) {
                oSub.remove?.();
              } else if (!oSub && nSub) {
                keptOld.appendChild(nSub);
              }
            }
          }
          oi = endOld + 1;
          fi = endFresh + 1;
        }
      }
    } else {
      while (msgEl.firstChild && msgEl.firstChild !== oldFoot) {
        const ch = msgEl.firstChild;
        disposeHtmlCardsIn(ch);
        msgEl.removeChild(ch);
        if (msgEl.firstChild === ch) break;
      }
      const frag = document.createDocumentFragment();
      while (freshMsg.firstChild && freshMsg.firstChild !== freshFoot) {
        const ch = freshMsg.firstChild;
        freshMsg.removeChild(ch);
        if (freshMsg.firstChild === ch) break;
        frag.appendChild(ch);
      }
      if (frag.firstChild) msgEl.insertBefore(frag, oldFoot);
    }

    patchCollieFootInPlace(msgEl, oldFoot, item);

    el._collieKey = item.key;
    el._collieSig = item.sig;
    if (item.msgSig !== undefined) el._collieMsgSig = item.msgSig;
    if (item.quoteSig !== undefined) el._collieQuoteSig = item.quoteSig;
    if (item.workersSig !== undefined) el._collieWorkersSig = item.workersSig;
    if (item.attachedWorkers !== undefined) el._collieWorkersCount = item.attachedWorkers.length;
    if (item.optsHtml !== undefined) el._collieOptsHtml = item.optsHtml;
    if (item.optsSig !== undefined) el._collieOptsSig = item.optsSig;
    if (item.groundingMetaSig !== undefined) el._collieGroundingMetaSig = item.groundingMetaSig;
    if (item.inPlaceHtml !== undefined) el._collieInPlaceHtml = item.inPlaceHtml;
    if (item.entryId !== undefined) el._collieEntryId = item.entryId;
    return { layoutChanged: true };
  }
  function patchMsgWorkersInPlace(containerEl, workers, beforeEl) {
    if (!containerEl) return { layoutChanged: false };
    const list = Array.isArray(workers) ? workers : [];
    const oldBlock = containerEl.querySelector?.(":scope > .msg-workers") || null;
    if (!list.length) {
      if (oldBlock && oldBlock.parentNode === containerEl) {
        containerEl.removeChild(oldBlock);
        return { layoutChanged: true };
      }
      return { layoutChanged: false };
    }
    const existingRows = oldBlock && oldBlock.parentNode === containerEl ? [...(oldBlock.children || [])] : null;
    if (existingRows && existingRows.length === list.length) {
      let canPatchRows = true;
      for (let i = 0; i < list.length; i++) {
        const row = existingRows[i], w = list[i];
        if (!row || (row.tagName || "").toLowerCase() !== w.evTagName
          || (row.dataset?.id || "") !== (w.id || "")
          || (row.dataset?.ref || "") !== (w.ref || "")) {
          canPatchRows = false;
          break;
        }
        if (!row.querySelector?.(".wk-ind") || !row.querySelector?.(".dl-label") || !row.querySelector?.(".dl-state")) {
          canPatchRows = false;
          break;
        }
      }
      if (canPatchRows) {
        const groupLbl = tx("dispatch.attachedGroup", "关联任务");
        if (oldBlock.getAttribute?.("aria-label") !== groupLbl) oldBlock.setAttribute?.("aria-label", groupLbl);
        for (let i = 0; i < list.length; i++) {
          const row = existingRows[i], w = list[i];
          const keepFlash = !!row.classList?.contains?.("flash");
          const wantCls = `msg-worker-row state-${w.dState}${keepFlash ? " flash" : ""}`;
          if (row.className !== wantCls) row.className = wantCls;
          if (w.evTagName === "a") {
            if (w.evHref) {
              if (row.getAttribute?.("href") !== w.evHref) row.setAttribute("href", w.evHref);
            } else if (row.hasAttribute?.("href")) {
              row.removeAttribute("href");
            }
            if (w.ref) {
              if (row.dataset && row.dataset.openWorker !== w.ref) row.dataset.openWorker = w.ref;
            } else if (row.dataset) {
              delete row.dataset.openWorker;
            }
          }
          if (w.dlTitle) {
            if (row.getAttribute?.("title") !== w.dlTitle) row.setAttribute("title", w.dlTitle);
          } else if (row.hasAttribute?.("title")) {
            row.removeAttribute("title");
          }
          const ind = row.querySelector(".wk-ind");
          const lbl = row.querySelector(".dl-label");
          const st = row.querySelector(".dl-state");
          const chev = row.querySelector(".dl-chev");
          if (ind && ind.innerHTML !== w.dlIndHtml) ind.innerHTML = w.dlIndHtml;
          if (lbl && lbl.textContent !== w.dlLabel) lbl.textContent = w.dlLabel;
          const wantStCls = "dl-state" + (w.dlStateCls || "");
          if (st && st.className !== wantStCls) st.className = wantStCls;
          if (st && st.textContent !== w.dlStateText) st.textContent = w.dlStateText;
          if (w.evHref) {
            if (!chev) {
              const chevEl = parseSuperNode(`<svg class="dl-chev" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 3.75L10.25 8 6 12.25"/></svg>`);
              if (chevEl) row.appendChild(chevEl);
            }
          } else if (chev && chev.parentNode === row) {
            row.removeChild(chev);
          }
        }
        return { layoutChanged: false };
      }
    }
    const freshBlock = parseSuperNode(renderAttachedWorkersHtml(list));
    if (!freshBlock) return { layoutChanged: false };
    if (oldBlock && oldBlock.parentNode === containerEl) {
      containerEl.replaceChild(freshBlock, oldBlock);
    } else if (beforeEl && beforeEl.parentNode === containerEl) {
      containerEl.insertBefore(freshBlock, beforeEl);
    } else {
      containerEl.appendChild(freshBlock);
    }
    return { layoutChanged: true };
  }
  function promoteCollieNodeInPlace(el, item, onBeforeMutate, onCaptureFlip) {
    const msgEl = el.querySelector?.(".msg.assistant");
    if (!msgEl) return null;
    const prevPinned = !!el.classList?.contains("is-pinned");
    const prevCont = !!el.classList?.contains("cont");
    const prevHasQuote = !!el.classList?.contains("has-quote");
    const prevHasCopyOpen = !!el.classList?.contains("has-copy-open");
    const prevHasCoCheck = !!el.classList?.contains("has-co-check");
    const quoteChanged = item.quoteSig !== undefined && el._collieQuoteSig !== item.quoteSig;
    const workersChanged = item.workersSig !== undefined && el._collieWorkersSig !== item.workersSig;
    const nextWorkersCount = Array.isArray(item.attachedWorkers) ? item.attachedWorkers.length : 0;
    const workersCountChanged = workersChanged && el._collieWorkersCount !== nextWorkersCount;
    const prevGroundingMetaSig = el._collieGroundingMetaSig || "";
    const nextGroundingMetaSig = item.groundingMetaSig || "";
    const groundingMetaChanged = item.groundingMetaSig !== undefined && prevGroundingMetaSig !== nextGroundingMetaSig;
    const groundingMetaPresenceChanged = groundingMetaChanged && (!!prevGroundingMetaSig !== !!nextGroundingMetaSig);
    const mayLayoutMutate = prevPinned !== !!item.pinned || prevCont !== !!item.cont || prevHasQuote !== !!item.hasQuote
      || prevHasCopyOpen !== !!item.copyOpenUrl || prevHasCoCheck !== !!item.hasCoCheck
      || workersCountChanged || groundingMetaPresenceChanged
      || (item.inPlaceHtml !== undefined && el._collieInPlaceHtml !== item.inPlaceHtml)
      || (item.optsSig !== undefined ? el._collieOptsSig !== item.optsSig : (item.optsHtml !== undefined && el._collieOptsHtml !== item.optsHtml));
    if (mayLayoutMutate && typeof onBeforeMutate === "function") onBeforeMutate();
    const nextCls = `say${item.cont ? " cont" : ""}${item.hasQuote ? " has-quote" : ""}${item.pinned ? " is-pinned" : ""}${item.claps > 0 ? " has-claps" : ""}${item.downvoted ? " has-downvote" : ""}${item.copyOpenUrl ? " has-copy-open" : ""}${item.hasCoCheck ? " has-co-check" : ""}${item.hasGrounding ? " has-grounding" : ""}`;
    if (el.className !== nextCls) el.className = nextCls;
    if (prevCont !== !!item.cont) {
      const av = el.querySelector?.(":scope > .avatar") || el.querySelector?.(".avatar");
      if (av) {
        if (item.cont) {
          av.innerHTML = "";
        } else {
          const entry = item.entryId ? findChatEntryById(item.entryId) : null;
          av.innerHTML = entry ? collieRowAvatarHTML(entry) : collieAvatarImgHTML();
        }
      }
    } else {
      const av = el.querySelector?.(":scope > .avatar") || el.querySelector?.(".avatar");
      if (av && !item.cont) {
        const entry = item.entryId ? findChatEntryById(item.entryId) : null;
        const wantAv = entry ? collieRowAvatarHTML(entry) : collieAvatarImgHTML();
        if (av.innerHTML !== wantAv) av.innerHTML = wantAv;
      }
    }
    if (item.rootId) el.dataset.threadRoot = item.rootId;
    else delete el.dataset.threadRoot;
    let layoutChanged = prevPinned !== !!item.pinned || prevCont !== !!item.cont || prevHasQuote !== !!item.hasQuote || prevHasCopyOpen !== !!item.copyOpenUrl || prevHasCoCheck !== !!item.hasCoCheck;
    const pinRes = patchPinEyebrowInPlace(el, item.pinned);
    if (pinRes.layoutChanged) layoutChanged = true;
    if (quoteChanged) {
      const qRes = patchQuoteNodeInPlace(msgEl, item, onBeforeMutate);
      if (qRes.layoutChanged) layoutChanged = true;
      el._collieQuoteSig = item.quoteSig;
    }
    const oldFoot = findCollieFootEl(msgEl);
    if (workersChanged) {
      const beforeWorkersEl = msgEl.querySelector?.(":scope > .grounding-meta, :scope > .decision-wrap, :scope > .reply-opts, :scope > .reply-receipt, :scope > .reply-receipt-wrap, :scope > .inplace-receipts") || oldFoot;
      const wkRes = patchMsgWorkersInPlace(msgEl, item.attachedWorkers, beforeWorkersEl);
      if (wkRes.layoutChanged) layoutChanged = true;
      el._collieWorkersSig = item.workersSig;
      el._collieWorkersCount = nextWorkersCount;
    }
    if (groundingMetaChanged) {
      const oldMeta = msgEl.querySelector?.(":scope > .grounding-meta");
      if (!nextGroundingMetaSig) {
        if (oldMeta && oldMeta.parentNode === msgEl) {
          msgEl.removeChild(oldMeta);
          layoutChanged = true;
        }
      } else {
        const grEntry = item.entry || findChatEntryById(item.entryId);
        const oldMetaBtn = oldMeta?.querySelector?.(":scope > .grounding-btn") || oldMeta?.querySelector?.(".grounding-btn");
        if (oldMeta && oldMeta.parentNode === msgEl && oldMetaBtn
          && (oldMetaBtn.dataset?.groundingVerify || "") === (item.entryId || "")
          && grEntry && typeof applyGroundingHintBtnState === "function"
          && applyGroundingHintBtnState(oldMetaBtn, grEntry)) {
          // Updated in-place to preserve keyboard focus and CSS transitions.
        } else {
          const nextMetaHtml = grEntry && typeof renderGroundingMetaHtml === "function" ? renderGroundingMetaHtml(grEntry) : "";
          const nextMetaEl = nextMetaHtml ? parseSuperNode(nextMetaHtml) : null;
          if (nextMetaEl) {
            if (oldMeta && oldMeta.parentNode === msgEl) {
              msgEl.replaceChild(nextMetaEl, oldMeta);
            } else {
              const beforeMetaEl = msgEl.querySelector?.(":scope > .decision-wrap, :scope > .reply-opts, :scope > .reply-receipt, :scope > .reply-receipt-wrap, :scope > .inplace-receipts") || oldFoot;
              if (beforeMetaEl && beforeMetaEl.parentNode === msgEl) msgEl.insertBefore(nextMetaEl, beforeMetaEl);
              else msgEl.appendChild(nextMetaEl);
              layoutChanged = true;
            }
          } else if (oldMeta && oldMeta.parentNode === msgEl) {
            msgEl.removeChild(oldMeta);
            layoutChanged = true;
          }
        }
      }
      el._collieGroundingMetaSig = nextGroundingMetaSig;
    }
    const optsChanged = item.optsSig !== undefined
      ? el._collieOptsSig !== item.optsSig
      : (item.optsHtml !== undefined && el._collieOptsHtml !== item.optsHtml);
    if (optsChanged) {
      const nextOptsHtml = typeof item.renderOpts === "function" ? item.renderOpts() : item.optsHtml;
      const oldOpts = msgEl.querySelector?.(":scope > .decision-wrap, :scope > .reply-opts, :scope > .reply-receipt, :scope > .reply-receipt-wrap");
      const beforeEl = msgEl.querySelector?.(":scope > .inplace-receipts") || oldFoot;
      if (nextOptsHtml) {
        const newOpts = parseSuperNode(nextOptsHtml);
        if (newOpts) {
          const patched = patchDecisionWrapInPlace(oldOpts, newOpts);
          if (patched) {
            if (patched.layoutChanged) layoutChanged = true;
          } else {
            if (oldOpts && oldOpts.parentNode === msgEl) {
              if (typeof onCaptureFlip === "function") onCaptureFlip(el, oldOpts, newOpts);
              msgEl.replaceChild(newOpts, oldOpts);
            } else if (beforeEl && beforeEl.parentNode === msgEl) {
              msgEl.insertBefore(newOpts, beforeEl);
            } else {
              msgEl.appendChild(newOpts);
            }
            layoutChanged = true;
          }
        }
      } else if (oldOpts && oldOpts.parentNode === msgEl) {
        msgEl.removeChild(oldOpts);
        layoutChanged = true;
      }
      if (item.optsSig !== undefined) el._collieOptsSig = item.optsSig;
      if (nextOptsHtml !== undefined) el._collieOptsHtml = nextOptsHtml;
    }
    if (item.inPlaceHtml !== undefined && el._collieInPlaceHtml !== item.inPlaceHtml) {
      const oldInPlace = msgEl.querySelector?.(":scope > .inplace-receipts");
      if (item.inPlaceHtml) {
        const newInPlace = parseSuperNode(item.inPlaceHtml);
        if (newInPlace) {
          if (oldInPlace && oldInPlace.parentNode === msgEl) {
            if (!patchInPlaceReceiptsInPlace(oldInPlace, newInPlace)) {
              msgEl.replaceChild(newInPlace, oldInPlace);
              layoutChanged = true;
            }
          } else if (oldFoot && oldFoot.parentNode === msgEl) {
            msgEl.insertBefore(newInPlace, oldFoot);
            layoutChanged = true;
          } else {
            msgEl.appendChild(newInPlace);
            layoutChanged = true;
          }
        }
      } else if (oldInPlace && oldInPlace.parentNode === msgEl) {
        msgEl.removeChild(oldInPlace);
        layoutChanged = true;
      }
      el._collieInPlaceHtml = item.inPlaceHtml;
    }
    const footRes = patchCollieFootInPlace(msgEl, oldFoot, item);
    if (footRes.layoutChanged) layoutChanged = true;
    el._collieSig = item.sig;
    el._collieKey = item.key;
    if (item.entryId !== undefined) el._collieEntryId = item.entryId;
    return { layoutChanged };
  }
  function promoteEventInPlace(el, item) {
    if (!el || (el.tagName || "").toLowerCase() !== item.tagName) return null;
    if (el.className !== item.cls) el.className = item.cls;
    if (item.tagName === "a") {
      if (item.href) el.setAttribute("href", item.href);
      else el.removeAttribute("href");
      if (item.title) el.setAttribute("title", item.title);
      else el.removeAttribute("title");
    } else if (item.title) {
      el.setAttribute("title", item.title);
    }
    if (item.isDispatch) {
      const spine = el.querySelector?.(".dl-spine");
      const lblEl = el.querySelector?.(".dl-label");
      const stEl = el.querySelector?.(".dl-state");
      if (!spine || !lblEl || !stEl) return null;
      if (spine.innerHTML !== item.dlIndHtml) spine.innerHTML = item.dlIndHtml;
      if (lblEl.textContent !== item.dlLabel) lblEl.textContent = item.dlLabel;
      const wantStCls = "dl-state" + (item.dlStateCls || "");
      if (stEl.className !== wantStCls) stEl.className = wantStCls;
      if (stEl.textContent !== item.dlStateText) stEl.textContent = item.dlStateText;
      el._collieSig = item.sig;
      el._collieKey = item.key;
      return { layoutChanged: false };
    }
    const dot = el.querySelector?.(".dot");
    if (!dot) return null;
    const nextDotCls = `dot ${item.tone}`;
    if (dot.className !== nextDotCls) dot.className = nextDotCls;
    const ws = el.querySelector?.(".wstate");
    const chev = el.querySelector?.(".ev-chev");
    if (item.wstate) {
      if (ws) {
        if (ws.textContent !== item.wstate) ws.textContent = item.wstate;
      } else {
        const wsEl = parseSuperNode(`<span class="wstate">${esc(item.wstate)}</span>`);
        if (wsEl) {
          if (chev && chev.parentNode === el) el.insertBefore(wsEl, chev);
          else el.appendChild(wsEl);
        }
      }
    } else if (ws && ws.parentNode === el) {
      el.removeChild(ws);
    }
    if (item.hasEvChev) {
      if (!chev) {
        const chevEl = parseSuperNode(`<span class="ev-chev" aria-hidden="true">›</span>`);
        if (chevEl) el.appendChild(chevEl);
      }
    } else if (chev && chev.parentNode === el) {
      el.removeChild(chev);
    }
    el._collieSig = item.sig;
    el._collieKey = item.key;
    return { layoutChanged: false };
  }
  const CM_SHORT_MAX_CHARS = 120;
  const CM_SHORT_MIN_DUR_MS = 680;
  const CM_SHORT_MID_DUR_MS = 720;
  const CM_SHORT_MAX_DUR_MS = 750;
  const CM_LIST_MAX_STAGGER = 8;
  const CM_BLOCK_DUR_MS = 600;
  const CM_LINE_DUR_MS = 560;
  const CM_LONG_SINGLE_DUR_MS = 750;
  const CM_RICH_DUR_MS = 280;
  const CM_OPT_DUR_MS = 260;
  const CM_MAX_DELAY_MS = 960;
  const CM_OPT_MAX_DELAY_MS = 240;
  const CM_MAX_TOTAL_MS = 1560;
  const CM_OPT_FLIP_DUR_MS = 240;
  const CM_OPT_FLIP_CURVE = "cubic-bezier(0.22, 1, 0.36, 1)";
  const CM_RICH_TAGS = new Set(["PRE", "TABLE", "FIGURE", "IMG", "SVG", "DETAILS"]);
  const CM_RICH_CLASSES = [
    "code-block", "md-code", "md-table", "md-table-card", "md-math-block",
    "rv-card", "md-metrics", "md-steps", "thumbs", "md-img-btn", "snap-card", "artifact-chips",
    "file-gallery-wrap", "file-gallery", "md-gallery", "att-video-wrap", "att-video-card", "msg-files",
    "md-callout", "md-fold", "mem-ins-card",
  ];

  function isExpandableRevealList(el) {
    if (!el || (el.tagName !== "UL" && el.tagName !== "OL")) return false;
    if (el.classList?.contains("md-steps") || el.classList?.contains("md-metrics")) return false;
    let liCount = 0;
    for (const ch of (el.children || [])) {
      if (ch.tagName === "LI") liCount++;
    }
    return liCount > 0;
  }
  function isRichRevealBlock(el) {
    if (!el) return false;
    if (CM_RICH_TAGS.has(el.tagName)) return true;
    const cl = el.classList;
    if (!cl || typeof cl.contains !== "function") return false;
    for (let i = 0; i < CM_RICH_CLASSES.length; i++) {
      if (cl.contains(CM_RICH_CLASSES[i])) return true;
    }
    return false;
  }
  function isInteractiveRevealBlock(el) {
    return !!(el?.classList?.contains("decision-wrap") || el?.classList?.contains("reply-opts") || el?.classList?.contains("reply-receipt") || el?.classList?.contains("reply-receipt-wrap"));
  }
  function isFooterRevealBlock(el) {
    return !!(el?.classList?.contains("inplace-receipts") || el?.classList?.contains("msg-workers"));
  }
  function isChromeRevealBlock(el) {
    return !!(el?.classList?.contains("pin-eyebrow") || el?.classList?.contains("pin-ind") || el?.classList?.contains("src-badge") || el?.classList?.contains("re"));
  }
  function stripSuperEnterStyles(rowEl) {
    rowEl.removeAttribute?.("data-enter");
    const msgEl = rowEl.querySelector?.(".msg.assistant");
    if (msgEl?.children) {
      for (const ch of msgEl.children) {
        ch.style?.removeProperty?.("--sibling-index");
        ch.style?.removeProperty?.("--cm-delay");
        ch.style?.removeProperty?.("--cm-dur");
        if (ch.hasAttribute?.("data-cm-list")) {
          ch.removeAttribute("data-cm-list");
          for (const li of (ch.children || [])) {
            li.style?.removeProperty?.("--cm-delay");
            li.style?.removeProperty?.("--cm-dur");
          }
        }
      }
    }
  }
  function clearSuperEnterMarks(box) {
    if (!box || typeof box.querySelectorAll !== "function") return;
    for (const el of box.querySelectorAll("[data-enter]")) {
      if (typeof el._finishEnter === "function") {
        el._finishEnter();
        continue;
      }
      if (el._enterTimer) { clearTimeout(el._enterTimer); el._enterTimer = 0; }
      if (el._enterOnEnd && typeof el.removeEventListener === "function") {
        el.removeEventListener("animationend", el._enterOnEnd);
        el._enterOnEnd = null;
      }
      if (el._enterOnTap && typeof el.removeEventListener === "function") {
        el.removeEventListener("click", el._enterOnTap, true);
        el._enterOnTap = null;
      }
      stripSuperEnterStyles(el);
    }
  }
  function cancelSuperRowFlip(el) {
    if (!el) return;
    if (el._cmFlipTimer) { clearTimeout(el._cmFlipTimer); el._cmFlipTimer = 0; }
    if (el._cmFlipOnEnd && typeof el.removeEventListener === "function") {
      el.removeEventListener("transitionend", el._cmFlipOnEnd);
      el._cmFlipOnEnd = null;
    }
    el._cmFlipCleanup = null;
    if (el._cmFlipClipRefs > 0 && el.children) {
      for (const ch of el.children) {
        if (ch && ch._cmFlipClipHost === el) cancelSuperRowFlip(ch);
      }
      el._cmFlipClipRefs = 0;
    }
    if (el.style) {
      el.style.transition = "";
      el.style.transform = "";
      el.style.willChange = "";
      el.style.removeProperty?.("transition");
      el.style.removeProperty?.("transform");
      el.style.removeProperty?.("will-change");
      if (el._cmFlipClipOverflow) {
        el.style.overflow = "";
        el.style.removeProperty?.("overflow");
      }
    }
    el._cmFlipClipOverflow = false;
    if (el._cmFlipClipHost) {
      const host = el._cmFlipClipHost;
      el._cmFlipClipHost = null;
      if (host._cmFlipClipRefs > 0) host._cmFlipClipRefs--;
      if (!host._cmFlipClipRefs) {
        host._cmFlipClipOverflow = false;
        if (host.style) {
          host.style.overflow = "";
          host.style.removeProperty?.("overflow");
        }
        if (host.dataset) delete host.dataset.cmFlip;
      }
    }
    if (el.dataset) delete el.dataset.cmFlip;
  }
  function clearSuperFlipMarks(box) {
    if (!box || typeof box.querySelectorAll !== "function") return;
    for (const el of box.querySelectorAll("[data-cm-flip]")) {
      cancelSuperRowFlip(el);
    }
    const wk = $("#super-working");
    if (wk && wk !== box) {
      if (typeof wk.querySelectorAll === "function") {
        for (const el of wk.querySelectorAll("[data-cm-flip]")) {
          cancelSuperRowFlip(el);
        }
      }
      if (wk.dataset?.cmFlip || wk._cmFlipCleanup || wk._cmFlipClipRefs) {
        cancelSuperRowFlip(wk);
      }
    }
  }
  function appendWorkingFlipTargets(active, wk, dy) {
    if (!wk || wk.hidden || !dy || Math.abs(dy) < 2) return;
    if (dy > 0) {
      // Positive translateY on #super-working itself extends past .viewer.chatbg's
      // bottom overflow edge and inflates scrollHeight (bouncing superScrollRAF).
      // Clip #super-working and translate its inner children in lockstep instead.
      const kids = wk.children ? [...wk.children].filter((c) => c && c.style) : [];
      if (kids.length) {
        for (let i = 0; i < kids.length; i++) {
          active.push({ el: kids[i], dy, clipHost: wk });
        }
        return;
      }
    }
    if (wk.style) active.push({ el: wk, dy, clipHost: null });
  }
  function runSuperGpuFlip(box, active) {
    if (!active || !active.length) return 0;
    for (let i = 0; i < active.length; i++) {
      const { el, dy, clipHost } = active[i];
      cancelSuperRowFlip(el);
      if (clipHost) {
        if (!clipHost._cmFlipClipRefs) {
          clipHost._cmFlipClipRefs = 0;
          clipHost._cmFlipClipOverflow = true;
          if (clipHost.dataset) clipHost.dataset.cmFlip = "1";
          if (clipHost.style) clipHost.style.overflow = "clip";
        }
        clipHost._cmFlipClipRefs++;
        el._cmFlipClipHost = clipHost;
      }
      if (el.dataset) el.dataset.cmFlip = "1";
      el.style.willChange = "transform";
      el.style.transition = "none";
      el.style.transform = `translate3d(0, ${dy.toFixed(2)}px, 0)`;
    }
    if (typeof getComputedStyle === "function") {
      for (let i = 0; i < active.length; i++) {
        void getComputedStyle(active[i].el)?.transform;
      }
    } else if (box) {
      void box.offsetHeight;
    }
    for (let i = 0; i < active.length; i++) {
      const { el } = active[i];
      let done = false;
      const finish = () => {
        if (done) return;
        done = true;
        cancelSuperRowFlip(el);
      };
      el._cmFlipCleanup = finish;
      if (typeof el.addEventListener === "function") {
        const onEnd = (ev) => {
          if (ev && ev.target && ev.target !== el) return;
          if (ev && ev.propertyName && ev.propertyName !== "transform") return;
          finish();
        };
        el._cmFlipOnEnd = onEnd;
        el.addEventListener("transitionend", onEnd);
      }
      el._cmFlipTimer = setTimeout(finish, CM_OPT_FLIP_DUR_MS + 60);
      el.style.transition = `transform ${CM_OPT_FLIP_DUR_MS}ms ${CM_OPT_FLIP_CURVE}`;
      el.style.transform = "translate3d(0, 0, 0)";
    }
    return active.length;
  }
  function captureOptCollapseFlip(box, scroller, rowEl, oldOptsEl, newOptsEl) {
    if (!box || !scroller || !rowEl || !oldOptsEl || !newOptsEl) return null;
    if (prefersReducedMotion() || document.hidden) return null;
    if (rowEl.parentNode !== box) return null;
    const isOptToReceipt = !!(
      (oldOptsEl.classList?.contains("decision-wrap") || oldOptsEl.classList?.contains("reply-opts"))
      && (newOptsEl.classList?.contains("reply-receipt") || newOptsEl.classList?.contains("reply-receipt-wrap"))
    );
    if (!isOptToReceipt) return null;
    if (typeof scroller.getBoundingClientRect !== "function" || typeof oldOptsEl.getBoundingClientRect !== "function") return null;
    const sr = scroller.getBoundingClientRect();
    if (!sr || sr.height <= 0) return null;
    const oldRect = oldOptsEl.getBoundingClientRect();
    const oldHeight = (oldRect && oldRect.height > 0) ? oldRect.height : (oldOptsEl.offsetHeight || 0);
    if (oldHeight < 20) return null;
    const rowRect = typeof rowEl.getBoundingClientRect === "function" ? rowEl.getBoundingClientRect() : null;
    const beforeRowH = (rowRect && rowRect.height > 0) ? rowRect.height : (rowEl.offsetHeight || 0);
    const beforeClientH = typeof scroller.clientHeight === "number" && scroller.clientHeight > 0 ? scroller.clientHeight : sr.height;
    const isBottomRow = !rowEl.nextElementSibling;
    const followers = [];
    if (isBottomRow) {
      const lookaheadTop = sr.top - Math.max(oldHeight, 180) - 40;
      const prevRowEl = (el) => {
        if (!el) return null;
        if ("previousElementSibling" in el) return el.previousElementSibling;
        const cs = box.children;
        if (!cs || !cs.length) return null;
        const idx = Array.prototype.indexOf.call(cs, el);
        return idx > 0 ? cs[idx - 1] : null;
      };
      let cur = rowEl;
      while (cur) {
        if (typeof cur.getBoundingClientRect === "function") {
          const r = cur.getBoundingClientRect();
          if (r.bottom <= lookaheadTop) break;
          if (r.top < sr.bottom + 40) {
            followers.push({ el: cur, beforeTop: r.top });
          }
        }
        cur = prevRowEl(cur);
      }
    } else {
      const lookaheadBottom = sr.bottom + Math.max(oldHeight, 180) + 40;
      let sib = rowEl.nextElementSibling;
      while (sib) {
        if (typeof sib.getBoundingClientRect === "function") {
          const r = sib.getBoundingClientRect();
          if (r.top >= lookaheadBottom) break;
          if (r.bottom > sr.top - 40) {
            followers.push({ el: sib, beforeTop: r.top });
          }
        }
        sib = sib.nextElementSibling;
      }
    }
    if (!followers.length) return null;
    for (let i = 0; i < followers.length; i++) {
      if (typeof followers[i].el._cmFlipCleanup === "function") followers[i].el._cmFlipCleanup();
    }
    return { rowEl, newOptsEl, oldHeight, beforeRowH, beforeClientH, isBottomRow, followers };
  }
  function playOptCollapseFlips(box, scroller, flips, opts = {}) {
    if (!box || !scroller || !flips || !flips.length) return 0;
    if (prefersReducedMotion() || document.hidden) return 0;
    if (typeof scroller.getBoundingClientRect !== "function") return 0;
    const sr = scroller.getBoundingClientRect();
    if (!sr || sr.height <= 0) return 0;
    const wk = opts?.wk || null;
    const wkMountedNow = !!(opts?.wkMountedNow && wk && !wk.hidden);
    const wkRect = wkMountedNow && typeof wk.getBoundingClientRect === "function" ? wk.getBoundingClientRect() : null;
    const wkGrow = wkMountedNow ? Math.max(0, (wkRect && wkRect.height > 0) ? wkRect.height : (wk.offsetHeight || 0)) : 0;
    const afterClientH = typeof scroller.clientHeight === "number" && scroller.clientHeight > 0 ? scroller.clientHeight : sr.height;
    const byEl = new Map();
    let bottomRowEl = null;
    for (let i = 0; i < flips.length; i++) {
      const f = flips[i];
      if (!f || !f.rowEl || f.rowEl.parentNode !== box || !f.newOptsEl) continue;
      const newRect = typeof f.newOptsEl.getBoundingClientRect === "function" ? f.newOptsEl.getBoundingClientRect() : null;
      const newHeight = (newRect && newRect.height > 0) ? newRect.height : (f.newOptsEl.offsetHeight || 0);
      const heightDrop = Math.max(0, f.oldHeight - newHeight);
      const afterRowRect = typeof f.rowEl.getBoundingClientRect === "function" ? f.rowEl.getBoundingClientRect() : null;
      const afterRowH = (afterRowRect && afterRowRect.height > 0) ? afterRowRect.height : (f.rowEl.offsetHeight || 0);
      const rowHeightDrop = f.beforeRowH > 0 ? Math.max(0, f.beforeRowH - afterRowH) : 0;
      const clientHGrow = f.beforeClientH > 0 ? Math.max(0, afterClientH - f.beforeClientH) : 0;
      const effectiveDrop = f.isBottomRow
        ? (Math.max(heightDrop, rowHeightDrop) + clientHGrow)
        : Math.max(heightDrop, rowHeightDrop);
      const effectiveUp = f.isBottomRow ? wkGrow : 0;
      if (effectiveDrop < 2 && effectiveUp < 2) continue;
      if (f.isBottomRow) bottomRowEl = f.rowEl;
      for (let j = 0; j < f.followers.length; j++) {
        const item = f.followers[j];
        let entry = byEl.get(item.el);
        if (!entry) {
          entry = { el: item.el, beforeTop: item.beforeTop, maxUp: 0, maxDown: 0 };
          byEl.set(item.el, entry);
        }
        if (f.isBottomRow) {
          entry.maxDown += effectiveDrop;
          entry.maxUp += effectiveUp;
        } else {
          entry.maxUp += effectiveDrop;
        }
      }
    }
    if (!byEl.size) return 0;
    const active = [];
    let bottomRowDy = 0;
    for (const info of byEl.values()) {
      const el = info.el;
      if (el.parentNode !== box || typeof el.getBoundingClientRect !== "function") continue;
      const r = el.getBoundingClientRect();
      if (r.bottom < sr.top - 40 || r.top > sr.bottom + 40) continue;
      const rawDy = info.beforeTop - r.top;
      let dy = 0;
      if (rawDy >= 2 && info.maxUp > 0) {
        dy = Math.min(rawDy, info.maxUp + 8);
      } else if (rawDy <= -2 && info.maxDown > 0) {
        dy = Math.max(rawDy, -(info.maxDown + 8));
      } else {
        continue;
      }
      if (el === bottomRowEl) bottomRowDy = dy;
      active.push({ el, dy, clipHost: null });
    }
    if (!active.length) return 0;
    if (wkMountedNow && bottomRowDy) {
      appendWorkingFlipTargets(active, wk, bottomRowDy);
    }
    return runSuperGpuFlip(box, active);
  }
  function captureWorkingEnterFlip(box, scroller, wk) {
    if (!box || !scroller || !wk) return null;
    if (prefersReducedMotion() || document.hidden) return null;
    if (typeof scroller.getBoundingClientRect !== "function") return null;
    const sr = scroller.getBoundingClientRect();
    if (!sr || sr.height <= 0) return null;
    const rows = [];
    const lookaheadTop = sr.top - 120;
    const lookaheadBottom = sr.bottom + 40;
    const prevRowEl = (el) => {
      if (!el) return null;
      if ("previousElementSibling" in el) return el.previousElementSibling;
      const cs = box.children;
      if (!cs || !cs.length) return null;
      const idx = Array.prototype.indexOf.call(cs, el);
      return idx > 0 ? cs[idx - 1] : null;
    };
    let cur = box.lastElementChild;
    while (cur) {
      if (typeof cur.getBoundingClientRect === "function") {
        const r = cur.getBoundingClientRect();
        if (r.bottom <= lookaheadTop) break;
        if (r.top < lookaheadBottom) {
          rows.push({ el: cur, beforeTop: r.top });
        }
      }
      cur = prevRowEl(cur);
    }
    if (!rows.length) return null;
    return { rows };
  }
  function playWorkingEnterFlip(box, scroller, wk, snap) {
    if (!box || !scroller || !wk || wk.hidden || !snap || !snap.rows?.length) return 0;
    if (prefersReducedMotion() || document.hidden) return 0;
    if (typeof scroller.getBoundingClientRect !== "function") return 0;
    const sr = scroller.getBoundingClientRect();
    if (!sr || sr.height <= 0) return 0;
    const wkRect = typeof wk.getBoundingClientRect === "function" ? wk.getBoundingClientRect() : null;
    const wkH = (wkRect && wkRect.height > 0) ? wkRect.height : (wk.offsetHeight || 0);
    if (wkH < 2) return 0;
    const maxShift = wkH + 16;
    const active = [];
    let leadDy = 0;
    for (let i = 0; i < snap.rows.length; i++) {
      const info = snap.rows[i];
      const el = info.el;
      if (!el || el.parentNode !== box || typeof el.getBoundingClientRect !== "function") continue;
      if (typeof el._cmFlipCleanup === "function") el._cmFlipCleanup();
      const r = el.getBoundingClientRect();
      if (r.bottom < sr.top - 40 || r.top > sr.bottom + 40) continue;
      const rawDy = info.beforeTop - r.top;
      if (rawDy < 2) continue;
      const dy = Math.min(rawDy, maxShift);
      if (!leadDy) leadDy = dy;
      active.push({ el, dy, clipHost: null });
    }
    if (!active.length) return 0;
    appendWorkingFlipTargets(active, wk, leadDy);
    return runSuperGpuFlip(box, active);
  }
  function armSuperRowEnter(rowEl, role) {
    if (!rowEl || !rowEl.dataset || prefersReducedMotion()) return false;
    if (typeof rowEl._finishEnter === "function") rowEl._finishEnter();
    let mode = "";
    let fallbackMs = 260;
    let lastTarget = null;
    if (role === "user") {
      mode = "user";
      fallbackMs = 260;
      lastTarget = rowEl.querySelector?.(".msg.user") || rowEl;
    } else if (role === "collie") {
      const msgEl = rowEl.querySelector?.(".msg.assistant");
      const contentChildren = [];
      const seqUnits = [];
      const expandedLists = [];
      const optBlocks = [];
      const footBlocks = [];
      let bodyTextLen = 0;
      let hasMultiLi = false;
      if (msgEl?.children) {
        for (const ch of msgEl.children) {
          if (ch.classList?.contains("msg-acts")) continue;
          contentChildren.push(ch);
          if (isInteractiveRevealBlock(ch)) {
            optBlocks.push(ch);
            continue;
          }
          if (isFooterRevealBlock(ch)) {
            footBlocks.push(ch);
            continue;
          }
          if (!isChromeRevealBlock(ch)) {
            bodyTextLen += String(ch.textContent || "").trim().length;
          }
          if (isExpandableRevealList(ch)) {
            const lis = [...(ch.children || [])].filter((n) => n.tagName === "LI");
            if (lis.length >= 2) hasMultiLi = true;
            if (lis.length > 0) {
              expandedLists.push(ch);
              const capped = lis.slice(0, CM_LIST_MAX_STAGGER);
              const overflow = lis.slice(CM_LIST_MAX_STAGGER);
              for (let j = 0; j < capped.length; j++) {
                seqUnits.push({
                  el: capped[j],
                  isTopLevel: false,
                  isListItem: true,
                  overflowLis: j === capped.length - 1 ? overflow : null,
                });
              }
              continue;
            }
          }
          seqUnits.push({ el: ch, isTopLevel: true, isListItem: false, overflowLis: null });
        }
      }
      const shortProseDur = bodyTextLen <= 36 ? CM_SHORT_MIN_DUR_MS
        : bodyTextLen <= 80 ? CM_SHORT_MID_DUR_MS
        : CM_SHORT_MAX_DUR_MS;
      const isShort = contentChildren.length <= 1 && !hasMultiLi && bodyTextLen <= CM_SHORT_MAX_CHARS;
      mode = isShort ? "collie-short" : "collie";
      if (isShort) {
        const singleEl = contentChildren[0] || null;
        const shortNonProse = singleEl && (isRichRevealBlock(singleEl) || isInteractiveRevealBlock(singleEl) || isFooterRevealBlock(singleEl) || isChromeRevealBlock(singleEl));
        const durMs = shortNonProse ? CM_RICH_DUR_MS : shortProseDur;
        if (singleEl && !shortNonProse) singleEl.style?.setProperty?.("--cm-dur", `${durMs}ms`);
        fallbackMs = durMs + 120;
        lastTarget = singleEl || msgEl || rowEl;
      } else {
        const slotCount = Math.max(1, seqUnits.length);
        const stepMs = slotCount <= 3 ? 150
          : slotCount <= 6 ? 135
          : slotCount <= 9 ? 115
          : slotCount <= 12 ? 95
          : 80;
        let maxDelayMs = 0;
        let maxEndMs = 0;
        const needSiblingIdx = !supportsSiblingIndex();
        let topIdx = 0;
        for (let i = 0; i < seqUnits.length; i++) {
          const u = seqUnits[i];
          const nonProse = !u.isListItem && (isRichRevealBlock(u.el) || isChromeRevealBlock(u.el));
          const durMs = nonProse ? CM_RICH_DUR_MS
            : u.isListItem ? CM_LINE_DUR_MS
            : slotCount === 1 ? (bodyTextLen <= CM_SHORT_MAX_CHARS ? shortProseDur : CM_LONG_SINGLE_DUR_MS)
            : CM_BLOCK_DUR_MS;
          const delayMs = Math.min(i * stepMs, CM_MAX_DELAY_MS, Math.max(0, CM_MAX_TOTAL_MS - durMs));
          u.el.style?.setProperty?.("--cm-delay", `${delayMs}ms`);
          if (!nonProse && !u.isListItem && slotCount === 1) {
            u.el.style?.setProperty?.("--cm-dur", `${durMs}ms`);
          }
          if (needSiblingIdx && u.isTopLevel) {
            u.el.style?.setProperty?.("--sibling-index", String(Math.min(topIdx, 15)));
          }
          if (u.isTopLevel) topIdx++;
          if (u.overflowLis && u.overflowLis.length) {
            for (const ov of u.overflowLis) ov.style?.setProperty?.("--cm-delay", `${delayMs}ms`);
          }
          if (delayMs > maxDelayMs) maxDelayMs = delayMs;
          const endMs = delayMs + durMs;
          if (endMs >= maxEndMs) {
            maxEndMs = endMs;
            lastTarget = u.el;
          }
        }
        for (const listEl of expandedLists) {
          listEl.setAttribute?.("data-cm-list", "1");
        }
        for (const optEl of optBlocks) {
          const optDelay = Math.min(seqUnits.length * stepMs, CM_OPT_MAX_DELAY_MS);
          optEl.style?.setProperty?.("--cm-delay", `${optDelay}ms`);
          const optEndMs = optDelay + CM_OPT_DUR_MS;
          if (!lastTarget || optEndMs > maxEndMs) {
            maxEndMs = Math.max(maxEndMs, optEndMs);
            lastTarget = optEl;
          }
        }
        for (const footEl of footBlocks) {
          const fDelay = Math.min(maxDelayMs, CM_OPT_MAX_DELAY_MS);
          footEl.style?.setProperty?.("--cm-delay", `${fDelay}ms`);
        }
        if (!lastTarget) lastTarget = contentChildren[contentChildren.length - 1] || msgEl || rowEl;
        fallbackMs = Math.min(CM_MAX_TOTAL_MS + 140, Math.max(360, maxEndMs + 120));
      }
    } else {
      return false;
    }
    rowEl.dataset.enter = mode;
    let cleaned = false;
    const cleanup = () => {
      if (cleaned) return;
      cleaned = true;
      if (rowEl._enterTimer) { clearTimeout(rowEl._enterTimer); rowEl._enterTimer = 0; }
      if (rowEl._enterOnEnd && typeof rowEl.removeEventListener === "function") {
        rowEl.removeEventListener("animationend", rowEl._enterOnEnd);
        rowEl._enterOnEnd = null;
      }
      if (rowEl._enterOnTap && typeof rowEl.removeEventListener === "function") {
        rowEl.removeEventListener("click", rowEl._enterOnTap, true);
        rowEl._enterOnTap = null;
      }
      rowEl._finishEnter = null;
      stripSuperEnterStyles(rowEl);
    };
    rowEl._finishEnter = cleanup;
    if (typeof rowEl.addEventListener === "function") {
      const onEnd = (ev) => {
        if (!ev?.animationName || !String(ev.animationName).startsWith("cm-")) return;
        const reduced = prefersReducedMotion();
        if (reduced || !lastTarget || ev.target === lastTarget) {
          cleanup();
          return;
        }
        if (typeof rowEl.getAnimations === "function") {
          const running = rowEl.getAnimations({ subtree: true }).some(
            (a) => a.playState === "running" && String(a.animationName || "").startsWith("cm-")
          );
          if (!running) cleanup();
        }
      };
      rowEl._enterOnEnd = onEnd;
      rowEl.addEventListener("animationend", onEnd);
      if (role === "collie") {
        // Tap/click anywhere on the revealing message body to fast-forward & settle immediately
        // without blocking interactive clicks (--opt, links, buttons).
        const onTap = () => { cleanup(); };
        rowEl._enterOnTap = onTap;
        rowEl.addEventListener("click", onTap, true);
      }
    }
    if (rowEl._enterTimer) clearTimeout(rowEl._enterTimer);
    rowEl._enterTimer = setTimeout(cleanup, fallbackMs);
    return true;
  }
  function patchSuperThread(box, items, opts = {}) {
    const t0 = performance.now();
    const beforeLayout = typeof opts?.onBeforeLayoutMutate === "function" ? opts.onBeforeLayoutMutate : null;
    let layoutNotified = false;
    const noteLayoutMutate = () => {
      if (!layoutNotified) {
        layoutNotified = true;
        if (beforeLayout) beforeLayout();
      }
    };
    const stats = box._colliePatchStats || (box._colliePatchStats = {
      renders: 0, fullRebuilds: 0, lastAdded: 0, lastUpdated: 0, lastRemoved: 0, lastReused: 0, lastAnimated: 0, lastEarlierAnimated: 0, lastMs: 0,
    });
    stats.renders++;
    let nodeMap = box._collieNodes;
    const isInitial = !nodeMap || !nodeMap.size || !box.firstElementChild || items.length === 0;
    if (isInitial) {
      noteLayoutMutate();
      nodeMap = new Map();
      box._collieNodes = nodeMap;
      if (!items.length) {
        disposeHtmlCardsIn(box);
        while (box.firstChild) box.removeChild(box.firstChild);
        stats.fullRebuilds++;
        stats.lastAdded = stats.lastUpdated = stats.lastRemoved = stats.lastReused = stats.lastAnimated = stats.lastEarlierAnimated = 0;
        stats.lastMs = performance.now() - t0;
        return { mutated: true, added: 0, updated: 0, removed: 0, reused: 0, animated: 0, earlierAnimated: 0, fullRebuild: true, layoutChanged: true };
      }
      const frag = document.createDocumentFragment();
      const stampInit = (el, it) => {
        el._collieKey = it.key;
        el._collieSig = it.sig;
        if (it.msgSig !== undefined) el._collieMsgSig = it.msgSig;
        if (it.quoteSig !== undefined) el._collieQuoteSig = it.quoteSig;
        if (it.workersSig !== undefined) el._collieWorkersSig = it.workersSig;
        if (it.attachedWorkers !== undefined) el._collieWorkersCount = it.attachedWorkers.length;
        if (it.optsHtml !== undefined) el._collieOptsHtml = it.optsHtml;
        if (it.optsSig !== undefined) el._collieOptsSig = it.optsSig;
        if (it.groundingMetaSig !== undefined) el._collieGroundingMetaSig = it.groundingMetaSig;
        if (it.inPlaceHtml !== undefined) el._collieInPlaceHtml = it.inPlaceHtml;
        if (it.entryId !== undefined) el._collieEntryId = it.entryId;
        markSuperAnimatedKey(it.key);
        if (it.entryId) markSuperAnimatedKey(it.entryId);
        nodeMap.set(it.key, el);
        frag.appendChild(el);
      };
      let parsed = null;
      if (items.length > 16) {
        _superPatchTpl.innerHTML = items.map((it) => it.render()).join("");
        const kids = [..._superPatchTpl.content.children];
        if (kids.length === items.length) parsed = kids;
        else _superPatchTpl.innerHTML = "";
      }
      for (let i = 0; i < items.length; i++) {
        const it = items[i], el = parsed ? parsed[i] : parseSuperNode(it.render());
        if (el) stampInit(el, it);
      }
      disposeHtmlCardsIn(box);
      while (box.firstChild) box.removeChild(box.firstChild);
      box.appendChild(frag);
      stats.fullRebuilds++;
      stats.lastAdded = items.length;
      stats.lastUpdated = stats.lastRemoved = stats.lastReused = stats.lastAnimated = stats.lastEarlierAnimated = 0;
      stats.lastMs = performance.now() - t0;
      return { mutated: true, added: items.length, updated: 0, removed: 0, reused: 0, animated: 0, earlierAnimated: 0, fullRebuild: true, layoutChanged: true };
    }

    let added = 0, updated = 0, removed = 0, reused = 0, moved = 0, animated = 0, earlierAnimated = 0, layoutChanged = false;
    const optCollapseFlips = [];
    const onCaptureFlip = opts.allowOptFlip && opts.scroller
      ? (rowEl, oldOptsEl, newOptsEl) => {
          const rec = captureOptCollapseFlip(box, opts.scroller, rowEl, oldOptsEl, newOptsEl);
          if (rec) optCollapseFlips.push(rec);
        }
      : null;
    const nextKeys = new Set();
    for (let i = 0; i < items.length; i++) {
      const k = items[i].key;
      nextKeys.add(k);
      if (!nodeMap.has(k)) {
        let alias = "";
        if (promotedPendingKeys.has(k)) {
          alias = promotedPendingKeys.get(k);
        } else if (k.startsWith("__tsep:")) {
          const idPart = k.slice(7);
          const localPart = promotedPendingKeys.get(idPart);
          if (localPart && nodeMap.has("__tsep:" + localPart)) alias = "__tsep:" + localPart;
        }
        if (alias && nodeMap.has(alias)) {
          const existing = nodeMap.get(alias);
          nodeMap.delete(alias);
          existing._collieKey = k;
          nodeMap.set(k, existing);
        }
      }
    }

    for (const [k, el] of nodeMap) {
      if (!nextKeys.has(k)) {
        noteLayoutMutate();
        disposeHtmlCardsIn(el);
        if (el.parentNode === box) box.removeChild(el);
        nodeMap.delete(k);
        removed++;
        layoutChanged = true;
      }
    }

    let cursor = box.firstElementChild;
    let pendingNew = null;
    const tailCandidates = [];
    const prependCandidates = [];
    const flushFrag = () => {
      if (!pendingNew || !pendingNew.length) return;
      noteLayoutMutate();
      layoutChanged = true;
      const isTailAppend = !cursor || cursor._collieKey === "__needs__" || cursor._collieKey === "__mobile_nudge__" || cursor._collieKey === "__morning_nudge__";
      const frag = document.createDocumentFragment();
      const recordNode = (el, it) => {
        el._collieKey = it.key;
        el._collieSig = it.sig;
        if (it.msgSig !== undefined) el._collieMsgSig = it.msgSig;
        if (it.quoteSig !== undefined) el._collieQuoteSig = it.quoteSig;
        if (it.workersSig !== undefined) el._collieWorkersSig = it.workersSig;
        if (it.attachedWorkers !== undefined) el._collieWorkersCount = it.attachedWorkers.length;
        if (it.optsHtml !== undefined) el._collieOptsHtml = it.optsHtml;
        if (it.optsSig !== undefined) el._collieOptsSig = it.optsSig;
        if (it.groundingMetaSig !== undefined) el._collieGroundingMetaSig = it.groundingMetaSig;
        if (it.inPlaceHtml !== undefined) el._collieInPlaceHtml = it.inPlaceHtml;
        if (it.entryId !== undefined) el._collieEntryId = it.entryId;
        nodeMap.set(it.key, el);
        frag.appendChild(el);
        added++;
        if (isTailAppend && (it.role === "user" || it.role === "collie")) {
          const alreadyAnimated = superAnimatedKeys.has(it.key) || !!(it.entryId && superAnimatedKeys.has(it.entryId));
          tailCandidates.push({ el, it, alreadyAnimated });
        } else if (!isTailAppend && opts.earlierPrepend && it.key !== "__earlier__"
          && (it.role === "user" || it.role === "collie" || it.role === "event" || el.classList?.contains?.("day-sep"))) {
          prependCandidates.push(el);
        }
        markSuperAnimatedKey(it.key);
        if (it.entryId) markSuperAnimatedKey(it.entryId);
      };
      if (pendingNew.length > 8) {
        _superPatchTpl.innerHTML = pendingNew.map((it) => it.render()).join("");
        const parsed = [..._superPatchTpl.content.children];
        if (parsed.length === pendingNew.length) {
          for (let j = 0; j < pendingNew.length; j++) recordNode(parsed[j], pendingNew[j]);
        } else {
          _superPatchTpl.innerHTML = "";
          for (let j = 0; j < pendingNew.length; j++) {
            const it = pendingNew[j], el = parseSuperNode(it.render());
            if (el) recordNode(el, it);
          }
        }
      } else {
        for (let j = 0; j < pendingNew.length; j++) {
          const it = pendingNew[j], el = parseSuperNode(it.render());
          if (el) recordNode(el, it);
        }
      }
      if (frag.firstChild) {
        if (cursor) box.insertBefore(frag, cursor);
        else box.appendChild(frag);
      }
      pendingNew = null;
    };

    for (let i = 0; i < items.length; i++) {
      const it = items[i];
      let el = nodeMap.get(it.key);
      if (!el) {
        if (!pendingNew) pendingNew = [];
        pendingNew.push(it);
        continue;
      }
      flushFrag();
      if (el._collieSig !== it.sig) {
        let promoted = null;
        if (it.key === "__needs__") {
          noteLayoutMutate();
          promoted = patchNeedsBoxInPlace(el, it);
        } else if (it.canPromoteInPlace && el._collieMsgSig && el._collieMsgSig === it.msgSig) {
          promoted = promoteUserNodeInPlace(el, it, noteLayoutMutate);
        } else if (it.canPromoteCollieInPlace && el._collieMsgSig && el._collieMsgSig === it.msgSig) {
          promoted = promoteCollieNodeInPlace(el, it, noteLayoutMutate, onCaptureFlip);
        } else if (it.canPromoteEventInPlace && el._collieMsgSig && el._collieMsgSig === it.msgSig) {
          promoted = promoteEventInPlace(el, it);
        } else if (it.canPromoteCollieInPlace) {
          promoted = patchCollieContentInPlace(el, it, noteLayoutMutate);
        }
        if (promoted) {
          if (promoted.layoutChanged) {
            noteLayoutMutate();
            layoutChanged = true;
          }
          updated++;
        } else {
          noteLayoutMutate();
          layoutChanged = true;
          const fresh = parseSuperNode(it.render());
          if (fresh) {
            fresh._collieKey = it.key;
            fresh._collieSig = it.sig;
            if (it.msgSig !== undefined) fresh._collieMsgSig = it.msgSig;
            if (it.quoteSig !== undefined) fresh._collieQuoteSig = it.quoteSig;
            if (it.workersSig !== undefined) fresh._collieWorkersSig = it.workersSig;
            if (it.attachedWorkers !== undefined) fresh._collieWorkersCount = it.attachedWorkers.length;
            if (it.optsHtml !== undefined) fresh._collieOptsHtml = it.optsHtml;
            if (it.optsSig !== undefined) fresh._collieOptsSig = it.optsSig;
            if (it.groundingMetaSig !== undefined) fresh._collieGroundingMetaSig = it.groundingMetaSig;
            if (it.inPlaceHtml !== undefined) fresh._collieInPlaceHtml = it.inPlaceHtml;
            if (it.entryId !== undefined) fresh._collieEntryId = it.entryId;
            carryRichVisualState(el, fresh);
            disposeHtmlCardsIn(el);
            const wasCursor = el === cursor;
            if (el.parentNode === box) box.replaceChild(fresh, el);
            el = fresh;
            nodeMap.set(it.key, el);
            if (wasCursor) cursor = el;
            updated++;
          }
        }
      } else {
        reused++;
      }
      if (el === cursor) {
        cursor = el.nextElementSibling;
      } else {
        noteLayoutMutate();
        layoutChanged = true;
        if (cursor) box.insertBefore(el, cursor);
        else box.appendChild(el);
        moved++;
      }
    }
    flushFrag();
    while (cursor) {
      noteLayoutMutate();
      layoutChanged = true;
      const next = cursor.nextElementSibling;
      disposeHtmlCardsIn(cursor);
      box.removeChild(cursor);
      cursor = next;
      removed++;
    }
    let tailCollieEl = null;
    if (tailCandidates.length > 0) {
      const canAnim = opts.allowEnterAnim && tailCandidates.length <= 2;
      for (const cand of tailCandidates) {
        if (!cand.alreadyAnimated && cand.it.role === "collie" && !tailCollieEl) {
          tailCollieEl = cand.el;
        }
        if (canAnim && !cand.alreadyAnimated && armSuperRowEnter(cand.el, cand.it.role)) {
          animated++;
        }
      }
    }
    if (opts.earlierPrepend && prependCandidates.length > 0 && !prefersReducedMotion()) {
      const revealSlice = prependCandidates.slice(-8);
      for (const el of revealSlice) {
        markNodeEarlierEntering(el);
        earlierAnimated++;
      }
    }
    stats.lastAdded = added;
    stats.lastUpdated = updated;
    stats.lastRemoved = removed;
    stats.lastReused = reused;
    stats.lastAnimated = animated;
    stats.lastEarlierAnimated = earlierAnimated;
    stats.lastMs = performance.now() - t0;
    return { mutated: added + updated + removed + moved > 0, added, updated, removed, reused, animated, earlierAnimated, fullRebuild: false, layoutChanged, tailCollieEl, optCollapseFlips };
  }

  const SUPER_BUSY_SHOW_MS = 180;
  const SUPER_BUSY_HIDE_MS = 350;
  const SUPER_WK_ROTATE_MS = 3500;
  const SUPER_WK_FADE_MS = 160;
  var SUPER_LOCAL_SEND_TTL_MS = 5000;
  let superBusyShown = null;
  let superBusyShowTimer = 0;
  let superBusyHideTimer = 0;
  let superLastCollieId = "";
  const SUPER_SILENT_ACK_MS = 1200;
  const SUPER_SILENT_ACK_LEAVE_MS = 240;
  // Smooth row-box collapse after the silent-ack fade (see .is-ack-collapsing).
  const SUPER_SILENT_ACK_COLLAPSE_MS = 200;
  let superSilentAckSeeded = false;
  let superSilentAckSeq = 0;
  let superSilentAckUntil = 0;
  let superSilentAckTimer = 0;
  let superSilentAckLeaveTimer = 0;
  let superSilentAckCollapseTimer = 0;
  let superSilentAckCollapsing = false;
  const superSilentAckFreshEntries = new Set();
  function clearSuperSilentAck() {
    if (superSilentAckTimer) { clearTimeout(superSilentAckTimer); superSilentAckTimer = 0; }
    if (superSilentAckLeaveTimer) { clearTimeout(superSilentAckLeaveTimer); superSilentAckLeaveTimer = 0; }
    superSilentAckUntil = 0;
  }
  // Abort an in-flight silent-ack collapse (the row is about to be shown again).
  function cancelSuperSilentAckCollapse(wk) {
    if (superSilentAckCollapseTimer) { clearTimeout(superSilentAckCollapseTimer); superSilentAckCollapseTimer = 0; }
    if (!superSilentAckCollapsing) return;
    superSilentAckCollapsing = false;
    wk?.classList?.remove("is-ack-collapsing", "is-ack-collapsed");
    wk?.style?.removeProperty?.("--ack-collapse-h");
  }
  function isSilentAckEntering(entryId) {
    if (!entryId || !superSilentAckFreshEntries.has(entryId)) return false;
    superSilentAckFreshEntries.delete(entryId);
    return true;
  }
  let superWorkingQuipIdx = -1;
  let superWorkingTurnActive = false;
  let superWorkingRotateTimer = 0;
  var superLocalSend = null;
  var superLocalSendSeq = 0;
  function clearSuperLocalSend() {
    if (superLocalSend?.timer) clearTimeout(superLocalSend.timer);
    superLocalSend = null;
  }
  function beginSuperLocalSend(opts = {}) {
    clearSuperLocalSend();
    if (sup.paused) return 0;
    const token = ++superLocalSendSeq;
    const timer = setTimeout(() => {
      if (superLocalSend && superLocalSend.token === token) {
        superLocalSend = null;
        if (typeof syncAnimPowerState === "function") syncAnimPowerState();
        if (view === "collie") renderSuper({ busyTimer: true });
      }
    }, SUPER_LOCAL_SEND_TTL_MS);
    superLocalSend = {
      token,
      at: Date.now(),
      entryId: "",
      isPick: !!opts.isPick,
      baseCollieId: latestCollieEntryId(chatEntries()),
      timer,
    };
    return token;
  }
  function ackSuperLocalSend(token, entryId = "") {
    if (!superLocalSend || superLocalSend.token !== token) return;
    if (entryId) superLocalSend.entryId = String(entryId);
    superLocalSend.ackedAt = Date.now();
  }
  function cancelSuperLocalSend(token) {
    if (!superLocalSend) return;
    if (token && superLocalSend.token !== token) return;
    clearSuperLocalSend();
  }
  function hasLocalPendingSend(allEntries = null) {
    if (sup.paused || !superLocalSend) return false;
    if (Date.now() - superLocalSend.at > SUPER_LOCAL_SEND_TTL_MS) {
      clearSuperLocalSend();
      return false;
    }
    const curCollie = latestCollieEntryId(allEntries || chatEntries());
    if (curCollie && superLocalSend.baseCollieId && curCollie !== superLocalSend.baseCollieId) {
      clearSuperLocalSend();
      return false;
    }
    return true;
  }
  function reconcileSuperLocalSend(nextSup) {
    if (!superLocalSend) return;
    if (nextSup?.paused) { clearSuperLocalSend(); return; }
    const r = nextSup?.router || {};
    if (r.queued_chat || (r.status === "working" && r.turn_kind === "chat" && !r.replied) || r.status === "blocked" || r.status === "dreaming" || (Number(r.silent_ack?.seq) > 0 && Number(r.silent_ack?.seq) !== superSilentAckSeq)) {
      clearSuperLocalSend();
      return;
    }
    const entries = Array.isArray(nextSup?.entries) ? nextSup.entries : [];
    const curCollie = latestCollieEntryId(entries);
    if (curCollie && superLocalSend.baseCollieId && curCollie !== superLocalSend.baseCollieId) {
      clearSuperLocalSend();
      return;
    }
    if (superLocalSend.entryId && !superLocalSend.isPick && entries.some((e) => e && e.id === superLocalSend.entryId)) {
      clearSuperLocalSend();
    }
  }
  function isWaitingCollieReply(r) {
    return !!(r && !r.replied && r.turn_kind === "chat");
  }
  function latestCollieEntryId(allEntries) {
    for (let i = (allEntries?.length || 0) - 1; i >= 0; i--) {
      const e = allEntries[i];
      if (e?.role === "collie" && e.id) return e.id;
    }
    return "";
  }
  const ROUTER_ACT_COPY = {
    retrying: { key: "collie.banner.act.retrying", zh: "{name} 正在重试…" },
  };
  const SUPER_WK_QUIP_COUNT = 40;
  const THINKING_PHRASE_MAX_RUNES = 48;
  const THINKING_PHRASE_MAX_LINES = 60;
  const THINKING_PHRASE_RAW_MAX_CHARS = 8192;
  const THINKING_PHRASE_PACKS = [
    { id: "collie", name: "边牧本狗", desc: "原味边牧 · 40 句", count: SUPER_WK_QUIP_COUNT, isDefault: true, keyPrefix: "collie.banner.wk." },
    { id: "minimal", name: "极简克制", desc: "干练严肃 · 办公投屏", count: 16, isDefault: false, keyPrefix: "collie.banner.wkPack.minimal." },
    { id: "neko", name: "猫娘", desc: "软萌利落 · 不油腻", count: 24, isDefault: false, keyPrefix: "collie.banner.wkPack.neko." },
    { id: "anime", name: "二次元", desc: "轻中二热血番剧风", count: 24, isDefault: false, keyPrefix: "collie.banner.wkPack.anime." },
    { id: "worker", name: "打工人实话", desc: "接地气幽默实话", count: 24, isDefault: false, keyPrefix: "collie.banner.wkPack.worker." },
    { id: "custom", name: "自定义", desc: "每行 1 句 · 最多 60 句", count: 0, isDefault: false, keyPrefix: "" },
  ];
  const THINKING_PHRASE_PACK_BY_ID = new Map(THINKING_PHRASE_PACKS.map((p) => [p.id, p]));
  function normalizeThinkingPhrasePack(raw) {
    return typeof raw === "string" && THINKING_PHRASE_PACK_BY_ID.has(raw) ? raw : "collie";
  }
  function normalizeThinkingPhraseRaw(raw) {
    if (typeof raw !== "string") return "";
    return raw.length > THINKING_PHRASE_RAW_MAX_CHARS ? raw.slice(0, THINKING_PHRASE_RAW_MAX_CHARS) : raw;
  }
  function inspectCustomThinkingPhrases(raw) {
    const src = normalizeThinkingPhraseRaw(raw);
    const items = [];
    let truncatedLines = 0;
    let droppedLines = 0;
    if (!src) return { items, truncatedLines, droppedLines };
    const lines = src.split(/\r\n|\r|\n/);
    for (let i = 0; i < lines.length; i++) {
      const cleaned = lines[i].replace(/[\u0000-\u001F\u007F]/g, " ").trim();
      if (!cleaned) continue;
      if (items.length >= THINKING_PHRASE_MAX_LINES) {
        droppedLines++;
        continue;
      }
      const chars = Array.from(cleaned);
      if (chars.length > THINKING_PHRASE_MAX_RUNES) {
        truncatedLines++;
        const cut = chars.slice(0, THINKING_PHRASE_MAX_RUNES).join("").trim();
        if (cut) items.push(cut);
      } else {
        items.push(cleaned);
      }
    }
    return { items, truncatedLines, droppedLines };
  }
  function parseCustomThinkingPhrases(raw) {
    return inspectCustomThinkingPhrases(raw).items;
  }
  function getThinkingPhrasePackPref() {
    return normalizeThinkingPhrasePack(store.get("phrasePack", "collie"));
  }
  function getThinkingPhraseCustomPref() {
    return normalizeThinkingPhraseRaw(store.get("phraseCustom", ""));
  }
  function resolveThinkingPhrasePool(packId = getThinkingPhrasePackPref(), customRaw = getThinkingPhraseCustomPref()) {
    const id = normalizeThinkingPhrasePack(packId);
    if (id === "custom") {
      const custom = parseCustomThinkingPhrases(customRaw);
      if (custom.length > 0) return { packId: "custom", fallback: false, items: custom };
      const defPack = THINKING_PHRASE_PACK_BY_ID.get("collie");
      const items = [];
      for (let i = 0; i < defPack.count; i++) items.push(tx(defPack.keyPrefix + i, "竖起耳朵琢磨…"));
      return { packId: "collie", fallback: true, items };
    }
    const pack = THINKING_PHRASE_PACK_BY_ID.get(id) || THINKING_PHRASE_PACK_BY_ID.get("collie");
    const items = [];
    for (let i = 0; i < pack.count; i++) {
      items.push(tx(pack.keyPrefix + i, "竖起耳朵琢磨…"));
    }
    return { packId: pack.id, fallback: false, items };
  }
  function drawNextShuffledIdx(deck, prevIdx, count) {
    const n = Math.max(0, Number(count) || 0);
    if (n <= 1) return 0;
    if (!deck.length) {
      for (let i = 0; i < n; i++) deck.push(i);
      for (let i = n - 1; i > 0; i--) {
        const j = Math.floor(Math.random() * (i + 1));
        const tmp = deck[i];
        deck[i] = deck[j];
        deck[j] = tmp;
      }
      if (deck[n - 1] === prevIdx) {
        const k = Math.floor(Math.random() * (n - 1));
        deck[n - 1] = deck[k];
        deck[k] = prevIdx;
      }
    }
    return deck.pop();
  }
  let superWorkingDeck = [];
  let superWorkingDeckKey = "";
  function superWorkingPoolSig(pool) {
    return pool.packId === "custom" ? ("custom:" + pool.items.join("\n")) : (pool.packId + ":" + pool.items.length);
  }
  function syncSuperWorkingDeckForPool(pool) {
    const key = superWorkingPoolSig(pool);
    if (key !== superWorkingDeckKey) {
      superWorkingDeckKey = key;
      superWorkingDeck.length = 0;
      superWorkingQuipIdx = -1;
    }
    return pool;
  }
  function resetSuperWorkingPhraseDeck() {
    superWorkingDeck.length = 0;
    superWorkingDeckKey = "";
    superWorkingQuipIdx = -1;
  }
  function pickNextSuperWorkingIdx(prevIdx, pool = null) {
    const active = syncSuperWorkingDeckForPool(pool || resolveThinkingPhrasePool());
    return drawNextShuffledIdx(superWorkingDeck, prevIdx, active.items.length);
  }
  function hasDistinctThinkingPhrases(items) {
    if (!Array.isArray(items) || items.length <= 1) return false;
    const first = items[0];
    for (let i = 1; i < items.length; i++) {
      if (items[i] !== first) return true;
    }
    return false;
  }
  function stopSuperWorkingRotate() {
    if (superWorkingRotateTimer) { clearTimeout(superWorkingRotateTimer); superWorkingRotateTimer = 0; }
  }
  function scheduleSuperWorkingRotate(delayMs = SUPER_WK_ROTATE_MS) {
    if (superWorkingRotateTimer || !superWorkingTurnActive || view !== "collie" || document.hidden) return;
    const pool = resolveThinkingPhrasePool();
    if (!hasDistinctThinkingPhrases(pool.items)) return;
    superWorkingRotateTimer = setTimeout(() => {
      superWorkingRotateTimer = 0;
      if (!superWorkingTurnActive || view !== "collie" || document.hidden) return;
      if (collieScrolling || collieTouchActive) {
        scheduleSuperWorkingRotate(320);
        return;
      }
      const nextPool = resolveThinkingPhrasePool();
      if (!hasDistinctThinkingPhrases(nextPool.items)) return;
      const prevText = nextPool.items[superWorkingQuipIdx];
      let nextIdx = pickNextSuperWorkingIdx(superWorkingQuipIdx, nextPool);
      if (nextPool.items[nextIdx] === prevText) {
        for (let tries = 0; tries < nextPool.items.length; tries++) {
          const cand = pickNextSuperWorkingIdx(nextIdx, nextPool);
          if (nextPool.items[cand] !== prevText) { nextIdx = cand; break; }
        }
      }
      superWorkingQuipIdx = nextIdx;
      renderSuper({ busyTimer: true, wkRotate: true });
    }, delayMs);
  }
  function isSuperWorkingRetrying(r) {
    return !!(r && r.turn_kind === "chat" && !r.replied && !r.dreaming && !r.handover && r.activity === "retrying");
  }
  function resolveSuperWorkingText(r) {
    if (isSuperWorkingRetrying(r)) {
      const act = ROUTER_ACT_COPY.retrying;
      return tx(act.key, act.zh, { name: identityDisplayName() });
    }
    const pool = syncSuperWorkingDeckForPool(resolveThinkingPhrasePool());
    const n = pool.items.length;
    if (n <= 0) return tx("collie.banner.wk.0", "竖起耳朵琢磨…");
    if (superWorkingQuipIdx < 0 || superWorkingQuipIdx >= n) {
      superWorkingQuipIdx = pickNextSuperWorkingIdx(superWorkingQuipIdx, pool);
    }
    return pool.items[superWorkingQuipIdx] || tx("collie.banner.wk.0", "竖起耳朵琢磨…");
  }
  function resolveSuperBusy(r, allEntries, opts = {}) {
    if (hydratedFromCache && !liveSuperSynced) return null;
    const collieId = latestCollieEntryId(allEntries);
    const gotNewCollieReply = !!(collieId && superLastCollieId && collieId !== superLastCollieId);
    if (collieId) superLastCollieId = collieId;
    const authBlocked = !!(!r.alive && r.status !== "starting" && r.error?.code === "auth");
    const regionBlocked = !!(r.status !== "starting" && r.status !== "working" && r.error?.code === "region");
    const errBlocked = authBlocked || regionBlocked;
    const persistentState = r.status === "blocked" || r.status === "dreaming";
    const chatTurn = isWaitingCollieReply(r);
    const localSendActive = !sup.paused && !errBlocked && (pendingSays.length > 0 || hasLocalPendingSend(allEntries));
    const serverQueuedChat = !sup.paused && !errBlocked && !!r.queued_chat;
    const activeWorking = !errBlocked && !r.replied && r.status === "working" && chatTurn;
    const queuedWaiting = !persistentState && !activeWorking && (serverQueuedChat || localSendActive);
    const retrying = activeWorking && isSuperWorkingRetrying(r);

    const saSeq = Number(r?.silent_ack?.seq) || 0;
    if (!superSilentAckSeeded) {
      superSilentAckSeeded = true;
      superSilentAckSeq = saSeq;
    } else if (saSeq > 0 && saSeq !== superSilentAckSeq) {
      superSilentAckSeq = saSeq;
      if (!gotNewCollieReply && !r.replied && !errBlocked && !sup.paused && !persistentState && !activeWorking && !queuedWaiting) {
        clearSuperSilentAck();
        if (Array.isArray(r.silent_ack?.entries)) {
          for (const eid of r.silent_ack.entries) {
            if (eid) superSilentAckFreshEntries.add(String(eid));
          }
        }
        superSilentAckUntil = performance.now() + SUPER_SILENT_ACK_MS;
        superSilentAckTimer = setTimeout(() => {
          superSilentAckTimer = 0;
          superSilentAckUntil = 0;
          if (view === "collie") renderSuper({ busyTimer: true, silentAckDone: true });
        }, SUPER_SILENT_ACK_MS);
      }
    }

    if (persistentState) {
      clearSuperSilentAck();
      if (superBusyHideTimer) { clearTimeout(superBusyHideTimer); superBusyHideTimer = 0; }
      if (superBusyShowTimer) { clearTimeout(superBusyShowTimer); superBusyShowTimer = 0; }
      superWorkingTurnActive = false;
      stopSuperWorkingRotate();
      const text = r.status === "blocked"
        ? tx("collie.banner.blocked", "Collie 在等你在电脑上确认")
        : tx("collie.banner.dreaming", "Collie 在做梦，整理完记忆会自己醒来");
      superBusyShown = { text, cls: "working-row say " + collieDot(r.status), rotating: false, phase: r.status };
      return superBusyShown;
    }

    if (activeWorking) {
      clearSuperSilentAck();
      if (superBusyHideTimer) { clearTimeout(superBusyHideTimer); superBusyHideTimer = 0; }
      const alreadyWorkingPhase = superBusyShown?.phase === "working";
      if (opts.immediate || opts.busyTimer || alreadyWorkingPhase || retrying) {
        if (superBusyShowTimer) { clearTimeout(superBusyShowTimer); superBusyShowTimer = 0; }
        const rotating = !retrying;
        if (rotating && !superWorkingTurnActive) {
          superWorkingQuipIdx = pickNextSuperWorkingIdx(superWorkingQuipIdx);
        }
        superWorkingTurnActive = rotating;
        const text = resolveSuperWorkingText(r);
        superBusyShown = { text, cls: "working-row say working", rotating, phase: "working" };
      } else if (!superBusyShowTimer) {
        superBusyShowTimer = setTimeout(() => {
          superBusyShowTimer = 0;
          if (view === "collie") renderSuper({ busyTimer: true });
        }, SUPER_BUSY_SHOW_MS);
      }
      return superBusyShown;
    }

    if (queuedWaiting) {
      clearSuperSilentAck();
      if (superBusyHideTimer) { clearTimeout(superBusyHideTimer); superBusyHideTimer = 0; }
      const pickDelay = !superBusyShown
        && !opts.immediate
        && !opts.busyTimer
        && !prefersReducedMotion()
        && !document.hidden
        && pendingSays.length === 0
        && !!superLocalSend?.isPick
        && (Date.now() - superLocalSend.at < SUPER_BUSY_SHOW_MS);
      if (superBusyShowTimer) { clearTimeout(superBusyShowTimer); superBusyShowTimer = 0; }
      superWorkingTurnActive = false;
      stopSuperWorkingRotate();
      const waking = !r.alive || r.status === "starting";
      const text = waking
        ? tx("collie.banner.starting", "Collie 正在醒来…")
        : tx("collie.banner.received", "已收到，马上看…");
      superBusyShown = {
        text,
        cls: "working-row say " + (waking ? "starting" : "working"),
        rotating: false,
        phase: waking ? "waking" : "queued",
        ...(pickDelay ? { enterDelay: "pick" } : {}),
      };
      return superBusyShown;
    }

    if (gotNewCollieReply || r.replied || errBlocked || sup.paused) {
      clearSuperSilentAck();
    }
    if (superSilentAckUntil > 0 && performance.now() < superSilentAckUntil && !opts.silentAckDone) {
      if (superBusyShowTimer) { clearTimeout(superBusyShowTimer); superBusyShowTimer = 0; }
      if (superBusyHideTimer) { clearTimeout(superBusyHideTimer); superBusyHideTimer = 0; }
      superWorkingTurnActive = false;
      stopSuperWorkingRotate();
      let flashText = tx("collie.silentAck.noted", "已记下");
      let flashIconHtml = ICON_SILENT_PAW;
      let flashReactKind = "ack";
      const saIds = Array.isArray(r?.silent_ack?.entries) ? r.silent_ack.entries : [];
      if (saIds.length && Array.isArray(allEntries)) {
        const lastAckId = String(saIds[saIds.length - 1] || "");
        const ackEntry = lastAckId ? allEntries.find((x) => x && x.id === lastAckId) : null;
        const explicitCollie = ackEntry ? normalizeEntryReactions(ackEntry).find((x) => x.by === "collie") : null;
        if (explicitCollie) {
          flashReactKind = explicitCollie.kind;
          flashIconHtml = reactionIconHtml(explicitCollie.kind);
          flashText = explicitCollie.note || reactionShortLabel(explicitCollie.kind);
        }
      }
      superBusyShown = {
        text: flashText,
        iconHtml: flashIconHtml,
        reactKind: flashReactKind,
        cls: "working-row say is-ack-flash",
        rotating: false,
        phase: "silent-ack",
      };
      return superBusyShown;
    }

    if (superBusyShowTimer) { clearTimeout(superBusyShowTimer); superBusyShowTimer = 0; }
    if (!superBusyShown) {
      superWorkingTurnActive = false;
      stopSuperWorkingRotate();
      return null;
    }
    const wasWorking = superBusyShown.phase === "working";
    const unknownTurnKind = !r.turn_kind || (r.turn_kind !== "chat" && r.turn_kind !== "background");
    const terminalStatus = r.status === "asleep" || r.status === "failed";
    const hideNow = !!r.replied
      || gotNewCollieReply
      || r.turn_kind === "background"
      || !wasWorking
      || !unknownTurnKind
      || terminalStatus
      || !!sup.paused
      || authBlocked
      || opts.immediate
      || opts.busyTimer;
    if (hideNow) {
      if (superBusyHideTimer) { clearTimeout(superBusyHideTimer); superBusyHideTimer = 0; }
      superBusyShown = null;
      superWorkingTurnActive = false;
      stopSuperWorkingRotate();
      return null;
    }
    if (!superBusyHideTimer) {
      superBusyHideTimer = setTimeout(() => {
        superBusyHideTimer = 0;
        if (view === "collie") renderSuper({ busyTimer: true });
      }, SUPER_BUSY_HIDE_MS);
    }
    return superBusyShown;
  }

  const THREAD_DESKTOP_MIN = 1280;
  const DESKTOP_DRAWER_MQ = "(min-width: 1281px) and (hover: hover) and (pointer: fine)";
  const isDesktopThreadSideBySide = () => !!(activeThreadRoot && drawerShell().isDesktopViewport() && $("#app")?.classList?.contains("has-thread"));
  function snapCollieStickBottom(sc = viewScroller("collie")) {
    if (view !== "collie" || !sc || isMainOverlayBlocked() || ScrollController.initialAnchor || ScrollController.restore || olderBusy || ScrollController.activeJump) return;
    if (isDesktopThreadSideBySide()) return;
    const af = getActiveInlineFocus();
    if (af && !af.inDrawer) return;
    if (flashEntry.until > Date.now()) return;
    if (!ScrollController.isStickyBottom()) return;
    ScrollController.snapToBottom(sc, 140);
    if (!ScrollController.scheduleSuperRAF(() => {
      if (view !== "collie" || ScrollController.initialAnchor || ScrollController.restore || ScrollController.activeJump || isDesktopThreadSideBySide()) return;
      if (!ScrollController.isStickyBottom()) return;
      ScrollController.snapToBottom(sc, 120);
      captureViewScroll("collie", null, navCur);
      updateSuperJump();
      maybeScheduleReadAtBottom();
    })) {
      captureViewScroll("collie", null, navCur);
      updateSuperJump();
      maybeScheduleReadAtBottom();
    }
  }

