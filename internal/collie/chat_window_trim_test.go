package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestSuperWindow60Unread180Earlier80AndTopicsCompat(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	st, err := loadState(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	base := now.Add(-3 * time.Hour)
	addEntry := func(e *Entry) *Entry {
		e.ID = st.nextID("e")
		if e.Thread == "" {
			e.Thread = mainThread
		}
		if e.At.IsZero() {
			e.At = base.Add(time.Duration(len(st.Entries)) * 10 * time.Second)
		}
		st.Entries = append(st.Entries, e)
		return e
	}

	// Historical topics older than the 60-entry tail window:
	// 1) Open pending (--opt) topic
	pendRoot := addEntry(&Entry{Role: "user", Text: "灰度开关方案请评估", Topic: "灰度开关拍板"})
	pendCard := addEntry(&Entry{
		Role:    "collie",
		Text:    "两个灰度方案已就绪，选哪一个？",
		Topic:   "灰度开关拍板",
		Re:      &Quote{Entry: pendRoot.ID, Who: "你", Text: pendRoot.Text},
		Options: []string{"方案 A", "方案 B"},
	})

	// 2) Active worker topic whose origin entry is outside the 60-entry window
	wkRoot := addEntry(&Entry{Role: "user", Text: "帮我跑回归测试", Topic: "夜间回归测试"})
	addEntry(&Entry{Role: "collie", Text: "已派 worker 跑回归。", Topic: "夜间回归测试", Re: &Quote{Entry: wkRoot.ID, Who: "你", Text: wkRoot.Text}})
	st.Workers["wk-regress"] = &Worker{
		Name:        "wk-regress",
		Kind:        "codex",
		Thread:      mainThread,
		Status:      "working",
		Topic:       "夜间回归测试",
		OriginEntry: wkRoot.ID,
		CreatedAt:   now.Add(-2 * time.Hour),
	}

	// 3) Pinned Collie message + today's notebook artifact older than 60 entries
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 1, 0, now.Location())
	artAt := now.Add(-2 * time.Hour)
	if artAt.Before(todayStart) {
		artAt = todayStart
	}
	pinnedEnt := addEntry(&Entry{
		Role:  "collie",
		Text:  "已产出性能报告 ~/demo/perf-report.md",
		Files: []string{"~/demo/perf-report.md"},
		At:    artAt,
	})
	st.Pinned = []string{pinnedEnt.ID}

	// 4) Unread 3-msg topic wholly before the 60-entry tail
	unreadRoot := addEntry(&Entry{Role: "user", Text: "检查缓存命中率", Topic: "缓存命中率巡检"})
	unreadMid := addEntry(&Entry{Role: "collie", Text: "开始排查缓存统计。", Topic: "缓存命中率巡检", Re: &Quote{Entry: unreadRoot.ID, Who: "你", Text: unreadRoot.Text}})
	unreadLast := addEntry(&Entry{Role: "collie", Text: "命中率已恢复到 96.4%。", Topic: "缓存命中率巡检", Re: &Quote{Entry: unreadMid.ID, Who: "Collie", Text: unreadMid.Text}, At: now.Add(-45 * time.Minute)})

	// 5) Split-across-boundary topic: 3 messages before window + 1 reply inside tail 60
	splitRoot := addEntry(&Entry{Role: "user", Text: "重构分页协议", Topic: "分页协议重构"})
	splitMid1 := addEntry(&Entry{Role: "collie", Text: "方案已拆分三步。", Topic: "分页协议重构", Re: &Quote{Entry: splitRoot.ID, Who: "你", Text: splitRoot.Text}})
	splitMid2 := addEntry(&Entry{Role: "user", Text: "按第一步推进。", Topic: "分页协议重构", Re: &Quote{Entry: splitMid1.ID, Who: "Collie", Text: splitMid1.Text}})

	// Push 220 filler entries so total > 230 and all historical topics above are well before tail 60.
	for i := 0; i < 220; i++ {
		role := "user"
		if i%2 == 1 {
			role = "collie"
		}
		addEntry(&Entry{
			Role: role,
			Text: fmt.Sprintf("日常对话 #%d", i+1),
			At:   now.Add(-time.Duration(220-i) * 15 * time.Second),
		})
	}
	// Tail reply for split topic + wholly in-window topic inside the tail 60.
	splitTail := addEntry(&Entry{Role: "collie", Text: "分页第一步已合入并验证通过。", Topic: "分页协议重构", Re: &Quote{Entry: splitMid2.ID, Who: "你", Text: splitMid2.Text}, At: now.Add(-2 * time.Minute)})
	inWinRoot := addEntry(&Entry{Role: "user", Text: "今天天气如何", Topic: "纯首屏内话题", At: now.Add(-1 * time.Minute)})
	addEntry(&Entry{Role: "collie", Text: "晴，适合发版。", Topic: "纯首屏内话题", Re: &Quote{Entry: inWinRoot.ID, Who: "你", Text: inWinRoot.Text}, At: now.Add(-30 * time.Second)})

	herdr := newHerdr(filepath.Join(dir, "missing-herdr.sock"), "devbox", dir)
	herdr.local.conn.dial = func(context.Context) (net.Conn, error) { return nil, errors.New("offline") }
	srv := &Server{herdr: herdr, token: "tok", home: dir, web: fstest.MapFS{}, auths: newAuth(db, "tok")}
	sp := &Super{s: srv, db: db, dir: dir, st: st, subs: map[chan struct{}]bool{}}
	srv.sup = sp
	sp.dirty = true
	sp.flush()

	totalEntries := len(st.Entries)
	lastID := st.Entries[totalEntries-1].ID
	st.LastReadEntryID = lastID

	// 1) Default superState tightens window to 60 entries with Earlier=true.
	v := srv.superState(context.Background())
	if len(v.Entries) != 60 || !v.Earlier {
		t.Fatalf("default superState entries=%d earlier=%v, want 60 / true", len(v.Entries), v.Earlier)
	}
	if v.Entries[0].ID != st.Entries[totalEntries-60].ID || v.Entries[59].ID != lastID {
		t.Fatalf("default window bounds = [%s..%s], want [%s..%s]", v.Entries[0].ID, v.Entries[59].ID, st.Entries[totalEntries-60].ID, lastID)
	}

	// 2) Pending (opt > check) remains intact despite being outside the 60-entry window,
	//    and Pinned stays cleanly separated in v.Pinned (never mixed into v.Pending).
	if len(v.Pending) != 1 || v.Pending[0].ID != pendCard.ID || v.Pending[0].Topic != "灰度开关拍板" || v.Pending[0].Kind != "opt" {
		t.Fatalf("v.Pending = %+v, want [id=%s topic=灰度开关拍板 kind=opt]", v.Pending, pendCard.ID)
	}
	if len(v.Pinned) != 1 || v.Pinned[0].ID != pinnedEnt.ID {
		t.Fatalf("v.Pinned = %+v, want [id=%s]", v.Pinned, pinnedEnt.ID)
	}

	// 3) Topics summary preserves off-window pending, active worker, unread, and split topics,
	//    while omitting wholly in-window topics.
	byTopic := map[string]SuperTopicView{}
	for _, tp := range v.Topics {
		byTopic[tp.Topic] = tp
	}
	if _, leaked := byTopic["纯首屏内话题"]; leaked {
		t.Fatalf("wholly in-window topic should not be duplicated in v.Topics")
	}
	if tp, ok := byTopic["灰度开关拍板"]; !ok || tp.RootID != pendRoot.ID || tp.PendingKind != "opt" || len(tp.PendingIDs) != 1 || tp.PendingIDs[0] != pendCard.ID {
		t.Fatalf("off-window pending topic missing/wrong in v.Topics: %+v", tp)
	}
	if tp, ok := byTopic["夜间回归测试"]; !ok || tp.RootID != wkRoot.ID || len(tp.Workers) != 1 || tp.Workers[0] != "wk-regress" {
		t.Fatalf("off-window active worker topic missing/wrong in v.Topics: %+v", tp)
	}
	if tp, ok := byTopic["缓存命中率巡检"]; !ok || tp.RootID != unreadRoot.ID || tp.LatestID != unreadLast.ID || tp.LatestRole != "collie" || tp.TotalCount != 3 {
		t.Fatalf("off-window unread topic missing/wrong in v.Topics: %+v", tp)
	}
	if tp, ok := byTopic["分页协议重构"]; !ok || tp.RootID != splitRoot.ID || tp.LatestID != splitTail.ID || tp.TotalCount != 4 {
		t.Fatalf("split-boundary topic missing/wrong in v.Topics: %+v", tp)
	}

	// 4) superState JSON output is strictly deterministic across repeated calls (no SSE churn).
	wantJSON, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 15; i++ {
		gotJSON, err := json.Marshal(srv.superState(context.Background()))
		if err != nil {
			t.Fatal(err)
		}
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("superState JSON non-deterministic on iteration %d", i)
		}
	}

	// 5) /api/super/notebook still surfaces today's artifacts from entries older than 60.
	nbRec := httptest.NewRecorder()
	srv.superNotebook(nbRec, httptest.NewRequest(http.MethodGet, "/api/super/notebook", nil))
	if nbRec.Code != 200 {
		t.Fatalf("superNotebook status = %d: %s", nbRec.Code, nbRec.Body.String())
	}
	var nb notebookView
	if err := json.Unmarshal(nbRec.Body.Bytes(), &nb); err != nil {
		t.Fatal(err)
	}
	foundArt := false
	for _, a := range nb.Artifacts {
		if strings.HasSuffix(a.Path, "perf-report.md") {
			foundArt = true
			break
		}
	}
	if !foundArt {
		t.Fatalf("superNotebook lost today's artifact outside 60-entry window: %+v", nb.Artifacts)
	}

	// 6) /api/super/earlier default page size is 80 (oldest-first) with more=true.
	req1 := httptest.NewRequest(http.MethodGet, "/api/super/earlier?before="+v.Entries[0].ID, nil)
	rec1 := httptest.NewRecorder()
	srv.superEarlier(rec1, req1)
	if rec1.Code != 200 {
		t.Fatalf("superEarlier page 1 status=%d: %s", rec1.Code, rec1.Body.String())
	}
	var p1 struct {
		Entries []*Entry `json:"entries"`
		More    bool     `json:"more"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &p1); err != nil {
		t.Fatal(err)
	}
	if len(p1.Entries) != 80 || !p1.More {
		t.Fatalf("superEarlier page 1 = len:%d more:%v, want 80 / true", len(p1.Entries), p1.More)
	}
	for i := 1; i < len(p1.Entries); i++ {
		if idNum(p1.Entries[i-1].ID) >= idNum(p1.Entries[i].ID) {
			t.Fatalf("superEarlier page 1 not oldest-first at %d: %s >= %s", i, p1.Entries[i-1].ID, p1.Entries[i].ID)
		}
	}

	// 7) /api/super/earlier with until=<id> jumps straight to pendRoot in one hop.
	reqUntil := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/super/earlier?before=%s&until=%s", v.Entries[0].ID, pendRoot.ID), nil)
	recUntil := httptest.NewRecorder()
	srv.superEarlier(recUntil, reqUntil)
	if recUntil.Code != 200 {
		t.Fatalf("superEarlier until status=%d: %s", recUntil.Code, recUntil.Body.String())
	}
	var pUntil struct {
		Entries []*Entry `json:"entries"`
		More    bool     `json:"more"`
	}
	if err := json.Unmarshal(recUntil.Body.Bytes(), &pUntil); err != nil {
		t.Fatal(err)
	}
	if len(pUntil.Entries) == 0 || pUntil.Entries[0].ID != pendRoot.ID || pUntil.More {
		t.Fatalf("superEarlier until = len:%d first:%v more:%v, want first=%s more=false", len(pUntil.Entries), pUntil.Entries[0].ID, pUntil.More, pendRoot.ID)
	}
}

func TestChatWindowBottomAutoTrimAndTopicsCompatJS(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	rootDir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	script := `
const assert = require("node:assert/strict");
const path = require("node:path");
const vm = require("node:vm");
const bundle = require(path.resolve(process.argv[1], "scripts/web-bundle.cjs"));

const rootDir = process.argv[1];
const i18nSrc = require("node:fs").readFileSync(path.join(rootDir, "web", "i18n.js"), "utf8");
const targets = [
  { label: "web/app.js", src: bundle.readWebAppJS(rootDir) },
  { label: "docs/demo/app.js", src: bundle.readWebAsset(path.join(rootDir, "docs", "demo", "app.js")) },
];

function createHarness(label, appSrc, opts = {}) {
  const withScrollend = opts.withScrollend !== false;
  let nowMs = 50000;
  let timerSeq = 1;
  const timers = new Map();
  let rafSeq = 1;
  const rafs = [];
  const earlierCalls = [];
  const dbEntries = opts.dbEntries || [];
  const rowHeight = 100;

  function makeClassList() {
    const set = new Set();
    return {
      add: (...cs) => cs.forEach((c) => c && set.add(c)),
      remove: (...cs) => cs.forEach((c) => set.delete(c)),
      toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
      contains: (c) => set.has(c),
      toString: () => [...set].join(" "),
    };
  }

  class MiniNode {
    constructor(tag = "DIV", id = "") {
      this.nodeType = 1;
      this.tagName = String(tag).toUpperCase();
      this.id = id;
      this.className = "";
      this.classList = makeClassList();
      this.dataset = {};
      this.attrs = new Map();
      this.listeners = new Map();
      this.children = [];
      this.parentNode = null;
      this.parentElement = null;
      this.hidden = false;
      this.disabled = false;
      this.open = false;
      this.value = "";
      this.title = "";
      this._text = "";
      this._html = "";
      this.style = { setProperty() {}, removeProperty() {}, getPropertyValue: () => "" };
      this.clientHeight = 700;
      this.clientWidth = 900;
      this.offsetWidth = 900;
      this.offsetHeight = rowHeight;
      this.offsetParent = {};
      this.isConnected = true;
      this._scrollTop = 0;
      this._scrollHeight = 700;
      this._qs = {};
      if (id) this.attrs.set("id", id);
    }
    get firstChild() { return this.children[0] || null; }
    get firstElementChild() { return this.children[0] || null; }
    get childElementCount() { return this.children.length; }
    get textContent() { return this._text; }
    set textContent(v) { this._text = String(v ?? ""); }
    get innerHTML() { return this._html; }
    set innerHTML(v) {
      this._html = String(v ?? "");
      if (this._onHtml) this._onHtml(this._html);
    }
    get scrollHeight() { return this._scrollHeight; }
    set scrollHeight(v) { this._scrollHeight = v; }
    get scrollTop() { return this._scrollTop; }
    set scrollTop(v) {
      const maxTop = Math.max(0, this.scrollHeight - this.clientHeight);
      this._scrollTop = Math.max(0, Math.min(maxTop, Number(v) || 0));
    }
    setAttribute(k, v) { this.attrs.set(k, String(v)); if (k === "id") this.id = String(v); }
    getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
    removeAttribute(k) { this.attrs.delete(k); }
    hasAttribute(k) { return this.attrs.has(k); }
    addEventListener(t, fn) { if (!this.listeners.has(t)) this.listeners.set(t, []); this.listeners.get(t).push(fn); }
    removeEventListener(t, fn) { const l = this.listeners.get(t); if (l) { const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); } }
    dispatch(t, ev = {}) {
      const e = { type: t, target: this, currentTarget: this, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, ...ev };
      for (const fn of [...(this.listeners.get(t) || [])]) fn(e);
      return e;
    }
    appendChild(c) {
      if (!c) return c;
      if (c.nodeType === 11) {
        const items = c.children.splice(0, c.children.length);
        for (const it of items) this.appendChild(it);
        return c;
      }
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this; c.parentElement = this;
      this.children.push(c);
      if (this._onChildrenChange) this._onChildrenChange();
      return c;
    }
    append(...cs) { for (const c of cs) this.appendChild(c); }
    insertBefore(c, ref) {
      if (!c) return c;
      if (c.nodeType === 11) {
        const items = c.children.splice(0, c.children.length);
        for (const it of items) this.insertBefore(it, ref);
        return c;
      }
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this; c.parentElement = this;
      const idx = ref ? this.children.indexOf(ref) : -1;
      if (idx >= 0) this.children.splice(idx, 0, c); else this.children.push(c);
      if (this._onChildrenChange) this._onChildrenChange();
      return c;
    }
    removeChild(c) {
      const idx = this.children.indexOf(c);
      if (idx >= 0) { this.children.splice(idx, 1); c.parentNode = null; c.parentElement = null; }
      if (this._onChildrenChange) this._onChildrenChange();
      return c;
    }
    replaceChild(n, o) {
      const idx = this.children.indexOf(o);
      if (idx >= 0) {
        o.parentNode = null; o.parentElement = null;
        n.parentNode = this; n.parentElement = this;
        this.children[idx] = n;
        if (this._onChildrenChange) this._onChildrenChange();
      }
      return o;
    }
    replaceChildren(...cs) {
      for (const c of this.children) { c.parentNode = null; c.parentElement = null; }
      this.children = [];
      for (const c of cs) this.appendChild(c);
    }
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
    focus() {}
    blur() {}
    closest() { return null; }
    contains(n) { return n === this || this.children.some((c) => c === n || c.contains?.(n)); }
    scrollTo(o) { if (o && typeof o.top === "number") this.scrollTop = o.top; return Promise.resolve(); }
    getBoundingClientRect() {
      const h = this.id.endsWith(":parent") ? this.clientHeight : this.offsetHeight;
      let top = 0;
      if (this.parentNode && this.parentNode.id === "super-thread") {
        const idx = this.parentNode.children.indexOf(this);
        const sc = this.parentNode.parentElement;
        if (idx >= 0 && sc) top = idx * rowHeight - sc.scrollTop;
      }
      return { top, left: 0, right: this.clientWidth, bottom: top + h, width: this.clientWidth, height: h };
    }
    querySelector(sel) {
      if (sel === "dialog[open]") return null;
      if (sel === "#unread-sep") return null;
      const idM = /data-id="([^"]+)"/.exec(sel);
      if (idM) {
        const want = idM[1].replace(/\\/g, "");
        return this.children.find((c) => c.dataset?.id === want) || null;
      }
      if (!this._qs[sel]) this._qs[sel] = new MiniNode("DIV");
      return this._qs[sel];
    }
    querySelectorAll(sel) {
      if (sel.includes(".msg[data-id]")) return this.children.filter((c) => c.dataset?.id);
      return [];
    }
  }

  const bySel = new Map();
  function getEl(sel) {
    if (!bySel.has(sel)) {
      const id = sel.startsWith("#") ? sel.slice(1) : "";
      const el = new MiniNode(sel.includes("input") ? "TEXTAREA" : "DIV", id);
      el.parentElement = new MiniNode("DIV", sel + ":parent");
      el.parentNode = el.parentElement;
      bySel.set(sel, el);
    }
    return bySel.get(sel);
  }
  for (const [fSel, iSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"]]) {
    const f = getEl(fSel);
    f._qs["textarea"] = getEl(iSel);
    f._qs[".send"] = new MiniNode("BUTTON");
    f._qs[".files"] = new MiniNode("DIV");
    f._qs[".attach"] = new MiniNode("BUTTON");
    f._qs['input[type="file"]'] = new MiniNode("INPUT");
  }
  getEl("#thread-drawer").hidden = true;
  getEl("#thread-scrim").hidden = true;
  getEl("#file-view").hidden = true;
  getEl("#worker-drawer").hidden = true;
  getEl("#notes-pane").classList.add("is-hidden");

  const threadBox = getEl("#super-thread");
  const scroller = threadBox.parentElement;
  scroller.clientHeight = 700;
  scroller.clientWidth = 900;
  // Recompute scroller.scrollHeight dynamically from rendered DOM rows (each 100px) so
  // trimming top DOM nodes shrinks scrollHeight accurately just like a real browser!
  threadBox._onChildrenChange = () => {
    const prevSH = scroller._scrollHeight;
    const nextSH = Math.max(scroller.clientHeight, threadBox.children.length * rowHeight);
    scroller._scrollHeight = nextSH;
    if (scroller._scrollTop > Math.max(0, nextSH - scroller.clientHeight)) {
      scroller._scrollTop = Math.max(0, nextSH - scroller.clientHeight);
    }
    void prevSH;
  };
  threadBox._onHtml = (html) => {
    const matches = [...String(html).matchAll(/data-id="([^"]+)"/g)];
    threadBox.children = matches.map((m) => {
      const n = new MiniNode("DIV");
      n.dataset.id = m[1];
      n.parentNode = threadBox; n.parentElement = threadBox;
      return n;
    });
    threadBox._onChildrenChange();
  };

  const storage = opts.storage || new Map();
  const doc = {
    hidden: false,
    activeElement: null,
    documentElement: new MiniNode("HTML"),
    body: new MiniNode("BODY"),
    head: new MiniNode("HEAD"),
    querySelector: (s) => (s === "dialog[open]" ? null : getEl(s)),
    querySelectorAll: () => [],
    getElementById: (id) => getEl("#" + id),
    createElement(tag) {
      if (String(tag).toLowerCase() === "template") {
        const frag = new MiniNode("#fragment");
        frag.nodeType = 11;
        let html = "";
        return {
          get innerHTML() { return html; },
          set innerHTML(v) {
            html = String(v ?? "");
            frag.children = [];
            const re = /<\/?([a-zA-Z][a-zA-Z0-9-]*)(\s[^>]*)?>/g;
            const voidTags = new Set(["IMG", "BR", "HR", "INPUT", "META", "LINK", "PATH", "CIRCLE", "RECT", "LINE"]);
            let depth = 0, start = -1, m;
            while ((m = re.exec(html))) {
              const full = m[0], tname = m[1].toUpperCase(), closing = full.startsWith("</"), selfClose = full.endsWith("/>") || voidTags.has(tname);
              if (!closing) {
                if (depth === 0) start = m.index;
                if (!selfClose) depth++;
                else if (depth === 0) {
                  const chunk = html.slice(start, re.lastIndex);
                  const node = new MiniNode(tname);
                  node._html = chunk;
                  const idM = /data-id="([^"]+)"/.exec(chunk);
                  if (idM) node.dataset.id = idM[1];
                  frag.children.push(node);
                  start = -1;
                }
              } else {
                depth = Math.max(0, depth - 1);
                if (depth === 0 && start >= 0) {
                  const chunk = html.slice(start, re.lastIndex);
                  const node = new MiniNode(tname);
                  node._html = chunk;
                  const idM = /data-id="([^"]+)"/.exec(chunk);
                  if (idM) node.dataset.id = idM[1];
                  frag.children.push(node);
                  start = -1;
                }
              }
            }
          },
          get content() { return frag; },
        };
      }
      return new MiniNode(tag);
    },
    createTextNode: (t) => ({ nodeType: 3, textContent: String(t ?? "") }),
    createDocumentFragment: () => { const f = new MiniNode("#fragment"); f.nodeType = 11; return f; },
    addEventListener() {},
    removeEventListener() {},
  };

  const sandbox = {
    console, Math, Number, String, Boolean, Array, Object, Map, Set, WeakMap, WeakSet, RegExp, Error, Promise, JSON, URLSearchParams,
    Date: class FakeDate extends Date {
      constructor(...args) { super(...(args.length ? args : [nowMs])); }
      static now() { return nowMs; }
    },
    performance: { now: () => nowMs },
    setTimeout(fn, ms = 0) { const id = timerSeq++; timers.set(id, { fn, at: nowMs + Math.max(0, Number(ms) || 0) }); return id; },
    clearTimeout(id) { timers.delete(id); },
    setInterval() { return 0; },
    clearInterval() {},
    requestAnimationFrame(fn) { const id = rafSeq++; rafs.push({ id, fn, canceled: false }); return id; },
    cancelAnimationFrame(id) { for (const r of rafs) if (r.id === id) r.canceled = true; },
    encodeURIComponent, decodeURIComponent, btoa, atob, AbortController, Event,
    CSS: { escape: (s) => String(s).replace(/([^a-zA-Z0-9_-])/g, "\\$1"), supports: () => false },
    Element: MiniNode,
    HTMLDialogElement: { prototype: {} },
    EventSource: class { constructor() {} addEventListener() {} close() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    crypto: { randomUUID: () => "uuid-trim-test" },
    navigator: { platform: "MacIntel", userAgent: "Chrome", clipboard: null },
    localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
    location: { href: "http://127.0.0.1:7788/#/collie", origin: "http://127.0.0.1:7788", hash: "#/collie", search: "", pathname: "/", hostname: "127.0.0.1" },
    history: { state: { collieIdx: 0 }, replaceState() {}, pushState() {}, back() {} },
    innerWidth: 1440,
    innerHeight: 900,
    visualViewport: { height: 900, width: 1440, offsetTop: 0, addEventListener() {}, removeEventListener() {} },
    document: doc,
    matchMedia: (q) => ({ matches: /prefers-reduced-motion:\s*reduce/.test(q), addEventListener() {} }),
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {},
    fetch: async (url) => {
      const u = String(url);
      if (u.startsWith("/api/super/earlier")) {
        earlierCalls.push(u);
        const sp = new URLSearchParams(u.split("?")[1] || "");
        const before = Number((sp.get("before") || "").replace(/^e/, "")) || 0;
        const until = Number((sp.get("until") || "").replace(/^e/, "")) || 0;
        let slice;
        let more = false;
        if (until > 0 && until < before) {
          const start = Math.max(1, until - 36);
          slice = dbEntries.filter((e) => { const n = Number(e.id.slice(1)); return n >= start && n < before; });
          more = start > 1;
        } else {
          const start = Math.max(1, before - 80);
          slice = dbEntries.filter((e) => { const n = Number(e.id.slice(1)); return n >= start && n < before; });
          more = start > 1;
        }
        const payload = { entries: slice, more };
        return { ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => JSON.stringify(payload), json: async () => payload };
      }
      if (u.startsWith("/api/chat/read") || u.startsWith("/api/super/dismiss")) {
        return { ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => '{"ok":true}', json: async () => ({ ok: true }) };
      }
      if (u.startsWith("/api/session")) {
        return { ok: false, status: 401, headers: { get: () => "application/json" }, text: async () => '{"ok":false}', json: async () => ({ ok: false }) };
      }
      const empty = { ok: true, router: { status: "idle" }, entries: [], workers: [], pending: [], pinned: [], agents: [], shells: [], machines: [], hubs: [] };
      return { ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => JSON.stringify(empty), json: async () => empty };
    },
  };
  if (withScrollend) sandbox.onscrollend = null;
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  vm.runInContext(i18nSrc, ctx);
  const hook = [
    "  globalThis.__T = {",
    "    setView: (v) => { view = v; },",
    "    setSup: (s, o) => { sup = normSup(s, o); },",
    "    setState: (s) => { state = { ok: true, agents: [], shells: [], ...s }; },",
    "    renderSuper: (o) => renderSuper(o),",
    "    loadOlder: (...a) => loadOlder(...a),",
    "    maybeTrimOlderAtBottom: (s) => maybeTrimOlderAtBottom(s),",
    "    openThreadDrawer: (...a) => openThreadDrawer(...a),",
    "    closeThreadDrawer: (...a) => closeThreadDrawer(...a),",
    "    dismissPending: (id) => dismissPending(id),",
    "    setActiveJump: (v) => { activeJump = v; },",
    "    setOlder: (arr, more) => { older = arr; olderMore = more; _chatEntriesCache = null; },",
    "    getOlderLen: () => older.length,",
    "    getOlderMore: () => olderMore,",
    "    canLoadOlder: () => canLoadOlder(),",
    "    getChatLen: () => chatEntries().length,",
    "    getActiveThreadRoot: () => activeThreadRoot,",
    "    getTdRootFetchTriedSize: () => tdRootFetchTried.size,",
    "    addTdRootFetchTried: (id) => tdRootFetchTried.add(id),",
    "    syncNotebookVisibility: (o) => syncNotebookVisibility(o),",
    "    renderCollieThreadsMenu: () => renderCollieThreadsMenu(),",
    "  };",
  ].join("\n");
  const marker = "  boot();\n})();";
  assert.ok(appSrc.includes(marker), label + ": boot marker present");
  vm.runInContext(appSrc.replace(marker, hook + "\n" + marker), ctx);

  const flushRAF = (rounds = 6) => {
    for (let r = 0; r < rounds; r++) {
      const batch = rafs.splice(0, rafs.length);
      if (!batch.length) break;
      for (const item of batch) if (!item.canceled) item.fn(nowMs);
    }
  };
  const advance = async (ms) => {
    const target = nowMs + ms;
    for (let guard = 0; guard < 100; guard++) {
      let nextId = null, nextAt = Infinity;
      for (const [id, t] of timers.entries()) {
        if (t.at <= target && t.at < nextAt) { nextAt = t.at; nextId = id; }
      }
      if (nextId === null) break;
      const t = timers.get(nextId);
      timers.delete(nextId);
      nowMs = Math.max(nowMs, t.at);
      t.fn();
      for (let k = 0; k < 8; k++) await Promise.resolve();
      flushRAF();
    }
    nowMs = target;
    for (let k = 0; k < 8; k++) await Promise.resolve();
    flushRAF();
  };

  return { T: ctx.__T, ctx, getEl, scroller, threadBox, storage, earlierCalls, advance, flushRAF };
}

async function runSuite(label, appSrc) {
  const baseMs = 50000 - 3 * 3600000;
  const atSec = (s) => new Date(baseMs + s * 1000).toISOString();
  const dbEntries = [];
  for (let i = 1; i <= 300; i++) {
    if (i === 50) dbEntries.push({ id: "e50", role: "user", text: "灰度拍板起点", at: atSec(50), topic: "拍板老话题" });
    else if (i === 52) dbEntries.push({ id: "e52", role: "collie", text: "选方案 A 还是 B？", at: atSec(52), re: { entry: "e50" }, topic: "拍板老话题", options: ["方案 A", "方案 B"] });
    else if (i === 80) dbEntries.push({ id: "e80", role: "user", text: "检查缓存", at: atSec(80), topic: "缓存未读话题" });
    else if (i === 81) dbEntries.push({ id: "e81", role: "collie", text: "正在查", at: atSec(81), re: { entry: "e80" }, topic: "缓存未读话题" });
    else if (i === 82) dbEntries.push({ id: "e82", role: "collie", text: "缓存已恢复 96%", at: new Date(50000 - 30 * 60000).toISOString(), re: { entry: "e81" }, topic: "缓存未读话题" });
    else if (i === 90) dbEntries.push({ id: "e90", role: "user", text: "跨窗口起点", at: atSec(90), topic: "跨窗口话题" });
    else if (i === 91) dbEntries.push({ id: "e91", role: "collie", text: "跨窗口进展", at: atSec(91), re: { entry: "e90" }, topic: "跨窗口话题" });
    else if (i === 92) dbEntries.push({ id: "e92", role: "user", text: "继续推进", at: atSec(92), re: { entry: "e91" }, topic: "跨窗口话题" });
    else if (i === 295) dbEntries.push({ id: "e295", role: "collie", text: "跨窗口新结论", at: new Date(50000 - 10 * 60000).toISOString(), re: { entry: "e92", who: "你", text: "继续推进" }, topic: "跨窗口话题" });
    else dbEntries.push({ id: "e" + i, role: i % 2 === 0 ? "collie" : "user", text: "消息 #" + i, at: atSec(i) });
  }
  const tail60 = dbEntries.slice(240); // e241..e300
  const srvTopics = [
    { root_id: "e50", latest_id: "e52", latest_at: dbEntries[51].at, latest_role: "collie", topic: "拍板老话题", title: "拍板老话题", preview: "选方案 A 还是 B？", total_count: 2, reply_count: 1, pending_ids: ["e52"], pending_kind: "opt" },
    { root_id: "e80", latest_id: "e82", latest_at: dbEntries[81].at, latest_role: "collie", topic: "缓存未读话题", title: "缓存未读话题", preview: "缓存已恢复 96%", total_count: 3, reply_count: 2 },
    { root_id: "e90", latest_id: "e295", latest_at: dbEntries[294].at, latest_role: "collie", topic: "跨窗口话题", title: "跨窗口话题", preview: "跨窗口新结论", total_count: 4, reply_count: 3 },
  ];
  const srvPending = [{ id: "e52", at: dbEntries[51].at, summary: "选方案 A 还是 B？", topic: "拍板老话题", options: ["方案 A", "方案 B"] }];

  // ── 1) Click ↓ (#super-jump Stage 2) trims >250 older DOM, restores olderMore=true, 0px jump, seamless re-load ──
  const initStorage = new Map();
  initStorage.set("collie.topicRead", JSON.stringify({ v: 1, base: { id: "e40", n: 40, at: 50000 - 2 * 3600000 }, topics: {} }));
  const H = createHarness(label, appSrc, { dbEntries, withScrollend: true, storage: initStorage });
  H.T.setView("collie");
  H.ctx.window.CollieI18n.setLang("zh");
  H.T.setState({ agents: [] });
  H.T.setSup({ router: { status: "idle", alive: true }, entries: tail60, earlier: true, workers: [], pending: srvPending, pinned: [], topics: srvTopics, last_read_entry_id: "e300" }, { skipSpill: true });
  H.T.syncNotebookVisibility({ immediate: true });
  H.T.renderSuper({ force: true });
  H.flushRAF();
  await H.advance(2500);

  // Verify initial 60-entry window preserves pending bar topic, notebook topics, yellow/gray dots!
  assert.ok(H.getEl("#pending-bar").innerHTML.includes("拍板老话题"), label + ": #pending-bar displays topic from PendingItem.Topic when entry is outside 60-entry window");
  const thHtml = H.getEl("#collie-threads-list").innerHTML;
  assert.ok(thHtml.includes('data-th-pick="e50"') && thHtml.includes('data-th-pending="1"'), label + ": off-window pending topic appears in 小本本 话题");
  assert.ok(thHtml.includes('data-th-pick="e80"') && thHtml.includes('data-th-unread="1"'), label + ": off-window unread topic appears in 小本本 话题 with unread dot");
  const splitMatches = thHtml.match(/跨窗口话题/g) || [];
  assert.equal(splitMatches.length >= 1 && (thHtml.match(/data-th-pick="e92"/g) || []).length, 1, label + ": split-boundary topic renders once (no duplicate)");
  assert.ok(!thHtml.includes('data-th-pick="e92" data-th-latest="e295" data-th-unread="1" data-th-stub="1"'), label + ": split-boundary topic upgraded to totalCount=4 must NOT be demoted to stub");
  assert.equal(H.getEl("#open-notes-dot").hidden, false, label + ": collapsed notebook dot lit for off-window pending");
  assert.equal(H.getEl("#open-notes-dot").classList.contains("is-unread-only"), false, label + ": pending dot stays yellow (not is-unread-only)");

  // Dismiss off-window pending -> dot switches smoothly to gray is-unread-only (because e80 is still unread)!
  await H.T.dismissPending("e52");
  H.flushRAF();
  assert.equal(H.getEl("#open-notes-dot").hidden, false, label + ": dot remains lit for off-window unread e80");
  assert.equal(H.getEl("#open-notes-dot").classList.contains("is-unread-only"), true, label + ": dot shifts to is-unread-only once pending dismissed");

  // Load 3 pages of 80 (total = 300 > 250, reaching e1 so olderMore becomes false!)
  H.scroller.scrollTop = 200;
  await H.T.loadOlder(true); // e161..e240 (80)
  await H.T.loadOlder(true); // e81..e160 (80)
  await H.T.loadOlder(true); // e1..e80 (80, more=false)
  assert.equal(H.T.getOlderLen(), 240, label + ": 3 pages of 80 accumulated 240 older entries");
  assert.equal(H.T.getChatLen(), 300, label + ": total entries = 300");
  assert.equal(H.T.getOlderMore(), false, label + ": reached beginning -> olderMore=false");
  assert.equal(H.T.canLoadOlder(), false, label + ": canLoadOlder=false at very top");
  H.T.addTdRootFetchTried("e80");

  // Guard: while scrolled up (not at bottom), maybeTrimOlderAtBottom MUST NOT trim!
  H.scroller.scrollTop = 500;
  assert.equal(H.T.maybeTrimOlderAtBottom(H.scroller), false, label + ": must NOT trim while scrolled up");
  assert.equal(H.T.getOlderLen(), 240);

  // Guard: while activeJump is set, even at bottom MUST NOT trim!
  H.scroller.scrollTop = H.scroller.scrollHeight - H.scroller.clientHeight;
  H.T.setActiveJump({ seq: 99, phase: "settling" });
  assert.equal(H.T.maybeTrimOlderAtBottom(H.scroller), false, label + ": must NOT trim during activeJump");
  H.T.setActiveJump(null);

  // Guard: while activeThreadRoot is open, even at bottom MUST NOT trim!
  H.T.openThreadDrawer("e80", "e82", "e82", { immediate: true });
  assert.equal(H.T.getActiveThreadRoot(), "e80", label + ": thread drawer opened");
  assert.equal(H.T.maybeTrimOlderAtBottom(H.scroller), false, label + ": must NOT trim while thread drawer open");
  H.T.closeThreadDrawer({ immediate: true });

  // Now scroll up and click ↓ (#super-jump Stage 2) -> lands at bottom & auto-trims >250!
  H.scroller.scrollTop = 500;
  H.getEl("#super-jump").dispatch("click");
  await H.advance(200);
  assert.equal(H.T.getOlderLen(), 0, label + ": clicking ↓ auto-trimmed older entries to 0");
  assert.equal(H.T.getChatLen(), 60, label + ": DOM slimmed back to 60 tail entries");
  assert.equal(H.T.getOlderMore(), true, label + ": olderMore restored to true after trim");
  assert.equal(H.T.canLoadOlder(), true, label + ": canLoadOlder() is true again after trim");
  assert.equal(H.T.getTdRootFetchTriedSize(), 0, label + ": tdRootFetchTried cleared after trim");
  assert.equal(H.scroller.scrollHeight - H.scroller.scrollTop - H.scroller.clientHeight, 0, label + ": stays glued to exact bottom (0px jump)");

  // Scrolling up again seamlessly reloads earlier page of 80!
  H.earlierCalls.length = 0;
  await H.advance(600);
  H.scroller.scrollTop = 200;
  H.scroller.dispatch("scroll");
  H.flushRAF();
  await H.advance(50);
  assert.equal(H.earlierCalls.length, 1, label + ": scrolling up after trim seamlessly prefetches earlier page");
  assert.ok(H.earlierCalls[0].includes("before=e241"), label + ": prefetch requests before=e241, got " + H.earlierCalls[0]);
  assert.equal(H.T.getOlderLen(), 80, label + ": re-fetched 80 older entries seamlessly");

  // Guard: total <= 250 (e.g. 190 older + 60 tail = 250) MUST NOT trim at bottom!
  H.T.setOlder(dbEntries.slice(50, 240), true); // 190 + 60 = 250
  H.T.renderSuper({ force: true, scrollBottom: true });
  H.flushRAF();
  await H.advance(2500);
  assert.equal(H.T.getOlderLen(), 190, label + ": exactly 250 entries (<= 250) must NOT trim");

  // ── 2) Resting at bottom (scrollend) at dist=18px (<= AT_BOTTOM_PX) trims with 0px visual jump! ──
  H.T.setOlder(dbEntries.slice(40, 240), false); // 200 + 60 = 260 > 250
  H.T.renderSuper({ force: true });
  H.flushRAF();
  await H.advance(2500);
  const targetDist = 18;
  H.scroller.scrollTop = H.scroller.scrollHeight - H.scroller.clientHeight - targetDist;
  H.scroller.dispatch("scroll");
  H.flushRAF();
  H.scroller.dispatch("scrollend");
  await H.advance(450);
  assert.equal(H.T.getOlderLen(), 0, label + ": scrollend at bottom trimmed 260 -> 60");
  assert.equal(H.T.getOlderMore(), true, label + ": scrollend trim restored olderMore=true");
  const distAfter = H.scroller.scrollHeight - H.scroller.scrollTop - H.scroller.clientHeight;
  assert.equal(distAfter, targetDist, label + ": dist from bottom preserved at exact 18px (0px visual jump), got " + distAfter);

  // ── 3) Clicking off-window topic in 小本本 after trim auto-loads via /api/super/earlier?until= and opens drawer! ──
  H.earlierCalls.length = 0;
  H.T.openThreadDrawer("e50", "e52", "e52", { immediate: true });
  await H.advance(100);
  assert.ok(H.earlierCalls.some((u) => u.includes("until=e50")), label + ": opening trimmed off-window topic loads via until=e50");
  assert.equal(H.T.getActiveThreadRoot(), "e50", label + ": off-window topic drawer opened after on-demand fetch");
  H.T.closeThreadDrawer({ immediate: true });

  // ── 4) Upward wheel cancels pending bottom settle trim timer ──
  H.scroller.scrollTop = 400;
  H.T.setOlder(dbEntries.slice(40, 240), false); // 200 + 60 = 260 > 250
  H.T.renderSuper({ force: true });
  H.flushRAF();
  await H.advance(500);
  assert.equal(H.T.getOlderLen(), 200, label + ": scrolled-up state retains all 200 older entries");
  H.scroller.scrollTop = H.scroller.scrollHeight - H.scroller.clientHeight;
  H.scroller.dispatch("scrollend");
  await H.advance(120); // mid-settle (< 320ms)
  H.scroller.dispatch("wheel", { deltaY: -120 });
  H.scroller.scrollTop = H.scroller.scrollHeight - H.scroller.clientHeight - 300;
  await H.advance(500);
  assert.equal(H.T.getOlderLen(), 200, label + ": upward wheel cancels pending bottom trim timer");

  // ── 5) Fallback without onscrollend (older Safari) trims via debounced scroll settle ──
  const HNoSE = createHarness(label + " (no-scrollend)", appSrc, { dbEntries, withScrollend: false });
  HNoSE.T.setView("collie");
  HNoSE.T.setState({ agents: [] });
  HNoSE.T.setSup({ router: { status: "idle", alive: true }, entries: tail60, earlier: true, workers: [], pending: [], pinned: [], last_read_entry_id: "e300" }, { skipSpill: true });
  HNoSE.T.renderSuper({ force: true });
  HNoSE.flushRAF();
  await HNoSE.advance(2500);
  // Scroll up, accumulate 200 older entries (total 260 > 250), then scroll back down to bottom.
  HNoSE.scroller.scrollTop = 400;
  HNoSE.scroller.dispatch("scroll");
  HNoSE.flushRAF();
  HNoSE.T.setOlder(dbEntries.slice(40, 240), false);
  HNoSE.T.renderSuper({ force: true });
  HNoSE.flushRAF();
  await HNoSE.advance(200);
  HNoSE.scroller.scrollTop = HNoSE.scroller.scrollHeight - HNoSE.scroller.clientHeight;
  HNoSE.scroller.dispatch("scroll");
  HNoSE.flushRAF();
  await HNoSE.advance(550);
  assert.equal(HNoSE.T.getOlderLen(), 0, label + ": no-scrollend fallback trimmed 260 -> 60 after settle");
  assert.equal(HNoSE.T.getOlderMore(), true, label + ": no-scrollend fallback restored olderMore=true");

  // ── 6) Long-stay at bottom: SSE sliding window spills into older -> crosses 250 -> auto-trims! ──
  HNoSE.T.setOlder(dbEntries.slice(50, 240), true); // 190 + 60 = 250
  HNoSE.T.renderSuper({ force: true, scrollBottom: true });
  HNoSE.flushRAF();
  await HNoSE.advance(800);
  assert.equal(HNoSE.T.getOlderLen(), 190, label + ": stays at 190 when total is exactly 250");
  // New SSE entry e301 slides e241 off the front of tail 60 -> normSup spills e241 into older (191 + 60 = 251 > 250)!
  const nextTail60 = [...tail60.slice(1), { id: "e301", role: "collie", text: "最新回复 #301", at: new Date(60000).toISOString() }];
  HNoSE.T.setSup({ router: { status: "idle", alive: true }, entries: nextTail60, earlier: true, workers: [], pending: [], pinned: [], last_read_entry_id: "e301" });
  assert.equal(HNoSE.T.getOlderLen(), 191, label + ": normSup spilled e241 into older (191 + 60 = 251)");
  HNoSE.T.renderSuper();
  HNoSE.flushRAF();
  await HNoSE.advance(750);
  assert.equal(HNoSE.T.getOlderLen(), 0, label + ": long-stay SSE crossing 250 auto-trimmed older back to 0");
  assert.equal(HNoSE.T.getChatLen(), 60, label + ": long-stay DOM remains bounded at 60 entries");
  assert.equal(HNoSE.T.getOlderMore(), true, label + ": long-stay trim keeps olderMore=true");
}

(async () => {
  for (const tgt of targets) {
    await runSuite(tgt.label, tgt.src);
  }
  console.log("OK");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	cmd := exec.Command(nodeBin, "-e", script, rootDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("chat window trim & topics compat JS test failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	if !strings.Contains(string(out), "OK") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
}
