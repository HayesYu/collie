package collie

import (
	"encoding/base64"
	"encoding/json"
	"log"
	"strconv"
	"strings"
	"time"
)

// Unified, FTS5-backed search across every durable dimension. Chat results keep
// the legacy newest-first ordering; worker/topic/memory/file (and scope=all)
// rank by BM25 + a mild recency decay + light business boosts.

const (
	searchScopeChat   = "chat"
	searchScopeAll    = "all"
	searchScopeWorker = "worker"
	searchScopeTopic  = "topic"
	searchScopeMemory = "memory"
	searchScopeFile   = "file"

	searchRecencyWeight   = 0.35
	searchRecencyWindowMS = int64(180 * 24 * 60 * 60 * 1000)
)

func normalizeSearchScope(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", searchScopeChat:
		return searchScopeChat
	case searchScopeAll, searchScopeWorker, searchScopeTopic, searchScopeMemory, searchScopeFile:
		return strings.ToLower(strings.TrimSpace(raw))
	}
	return searchScopeChat
}

func encodeSearchCursor(offset int) string {
	if offset <= 0 {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte("o:" + strconv.Itoa(offset)))
}

func decodeSearchCursor(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if b, err := base64.RawURLEncoding.DecodeString(raw); err == nil {
		if s := strings.TrimPrefix(string(b), "o:"); s != string(b) {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				return n
			}
		}
	}
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		return n
	}
	return 0
}

// searchRankExpr is the shared relevance expression: BM25 (title weighted
// highest) plus a bounded recency term plus the document's business boost. It
// carries one ? placeholder for "now" in milliseconds and is always used as a
// full expression so FTS5's hidden, negative "rank" column cannot shadow it.
func searchRankExpr() string {
	return `(-bm25(search_fts,0.0,0.0,3.0,2.0,1.0) + ` +
		strconv.FormatFloat(searchRecencyWeight, 'f', 2, 64) +
		` * (1.0 - MIN(1.0, MAX(0.0, (? - d.ts) / ` + strconv.FormatInt(searchRecencyWindowMS, 10) + `.0))) + d.boost)`
}

func searchQueryTerms(q string) [][]rune {
	terms := make([][]rune, 0, 4)
	seen := map[string]bool{}
	for _, f := range strings.Fields(q) {
		f = strings.TrimRight(f, "*")
		lr := toLowerRunes(f)
		key := string(lr)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		terms = append(terms, lr)
	}
	return terms
}

// Search is the backward-compatible chat-scope entry point.
func (sp *Super) Search(thread, query string, limit int) SearchResult {
	return sp.SearchScoped(thread, query, limit, searchScopeChat, "")
}

type searchRawRow struct {
	docID     string
	kind      string
	title     string
	body      string
	meta      string
	routeJSON string
	ts        int64
	boost     float64
	rank      float64
}

// SearchScoped runs one FTS5 query over search_docs. scope=chat (or empty) is
// the legacy conversation search; scope=all covers every dimension.
func (sp *Super) SearchScoped(thread, query string, limit int, scope, cursor string) SearchResult {
	scope = normalizeSearchScope(scope)
	if thread = strings.TrimSpace(thread); thread == "" {
		thread = mainThread
	}
	if limit <= 0 {
		limit = defaultSearchLimit
	} else if limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	q := strings.TrimSpace(query)
	out := SearchResult{Query: q, Results: []SearchHit{}, Scope: scope}
	if q == "" || sp == nil || sp.db == nil {
		return out
	}
	match, groups := buildFTSQuery(q)
	if match == "" {
		return out
	}
	terms := searchQueryTerms(q)
	sp.waitForSearchBackfill()

	if scope == searchScopeAll || scope == searchScopeMemory {
		sp.syncMemorySearchDocs()
	}
	sp.syncPendingSearchDocs()

	var where []string
	var filterArgs []any
	switch scope {
	case searchScopeChat:
		where = append(where, "d.kind = 'entry'")
		where = append(where, "json_extract(d.route_json,'$.role') IN ('user','collie')")
		if thread == mainThread {
			where = append(where, "(COALESCE(json_extract(d.route_json,'$.thread'),'') = ? OR COALESCE(json_extract(d.route_json,'$.thread'),'') = '')")
			filterArgs = append(filterArgs, mainThread)
		} else {
			where = append(where, "COALESCE(json_extract(d.route_json,'$.thread'),'') = ?")
			filterArgs = append(filterArgs, thread)
		}
	case searchScopeAll:
		where = append(where, "(d.kind != 'entry' OR json_extract(d.route_json,'$.role') IN ('user','collie'))")
	case searchScopeWorker:
		where = append(where, "d.kind = 'worker'")
	case searchScopeTopic:
		where = append(where, "d.kind = 'topic'")
	case searchScopeMemory:
		where = append(where, "d.kind IN ('memory','dream')")
	case searchScopeFile:
		where = append(where, "d.kind = 'file'")
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " AND " + strings.Join(where, " AND ")
	}

	countSQL := `SELECT COUNT(*) FROM search_fts JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid WHERE search_fts MATCH ?` + whereSQL
	countArgs := append([]any{match}, filterArgs...)
	count := sp.searchCount(countSQL, countArgs)
	// Zero strict hits: retry with ANDed bigrams, then the maximally permissive
	// OR tier. Only the OR tier is "loose" and gets relevance ordering.
	looseFallback := false
	if count == 0 {
		for _, fb := range ftsFallbackQueries(groups) {
			if fb.query == "" || fb.query == match {
				continue
			}
			countArgs = append([]any{fb.query}, filterArgs...)
			if n := sp.searchCount(countSQL, countArgs); n > 0 {
				match, count, looseFallback = fb.query, n, fb.loose
				break
			}
		}
	}
	if count == 0 {
		return out
	}

	offset := decodeSearchCursor(cursor)
	nowMS := time.Now().UnixMilli()
	// Chat keeps newest-first unless it fell back to loose bigram recall, where
	// relevance ordering is the only sensible ranking.
	useRank := scope != searchScopeChat || looseFallback
	orderSQL := "d.ts DESC, d.rowid DESC"
	baseArgs := append([]any{match}, filterArgs...)
	if useRank {
		orderSQL = searchRankExpr() + " DESC, d.ts DESC, d.rowid DESC"
		baseArgs = append(baseArgs, nowMS)
	}
	pageSQL := `SELECT d.doc_id,d.kind,d.title,d.body,d.meta,d.route_json,d.ts,d.boost,
		(-bm25(search_fts,0.0,0.0,3.0,2.0,1.0)) AS rank
		FROM search_fts JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid
		WHERE search_fts MATCH ?` + whereSQL + ` ORDER BY ` + orderSQL + ` LIMIT ? OFFSET ?`

	// Only entry hydration needs the in-memory entry window.
	memByID := map[string]*Entry{}
	if scope == searchScopeChat || scope == searchScopeAll {
		memByID = sp.searchMemEntries()
	}
	var hits []SearchHit
	// consumed counts SQL rows fully accounted for; NextCursor starts after
	// exactly the row that produced the last returned hit, so a truncated page
	// never skips hits it did not return.
	consumed := 0
	cur := offset
	// scope=all can drop un-jumpable entry rows during hydration, so it pages
	// like chat instead of returning an empty page with has_more=true.
	paged := scope == searchScopeChat || scope == searchScopeAll
	for round := 0; round < 8; round++ {
		args := append(append([]any{}, baseArgs...), limit, cur)
		rows, err := sp.searchRows(pageSQL, args)
		if err != nil {
			log.Printf("search: query: %v", err)
			return out
		}
		if len(rows) == 0 {
			break
		}
		batch, srcRows := sp.hydrateSearchRows(rows, scope, thread, terms, memByID)
		if len(hits)+len(batch) > limit {
			need := limit - len(hits)
			if need > len(batch) {
				need = len(batch)
			}
			hits = append(hits, batch[:need]...)
			consumed += srcRows[need-1] + 1
			cur += srcRows[need-1] + 1
			break
		}
		hits = append(hits, batch...)
		consumed += len(rows)
		cur += len(rows)
		if len(hits) >= limit || len(rows) < limit || !paged {
			break
		}
	}

	total := count
	if offset == 0 && consumed >= count {
		// Every match was scanned; report the jumpable count so filters that
		// hide un-jumpable main-chat rows do not inflate the total.
		total = len(hits)
	}
	hasMore := offset+consumed < count
	out.Results = hits
	out.Total = total
	out.HasMore = hasMore
	if hasMore {
		out.NextCursor = encodeSearchCursor(offset + consumed)
	}
	return out
}

func (sp *Super) searchCount(query string, args []any) int {
	var n int
	if err := sp.db.QueryRow(query, args...).Scan(&n); err != nil {
		log.Printf("search: count: %v", err)
		return 0
	}
	return n
}

func (sp *Super) searchRows(query string, args []any) ([]searchRawRow, error) {
	rows, err := sp.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []searchRawRow
	for rows.Next() {
		var r searchRawRow
		if err := rows.Scan(&r.docID, &r.kind, &r.title, &r.body, &r.meta, &r.routeJSON, &r.ts, &r.boost, &r.rank); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (sp *Super) searchMemEntries() map[string]*Entry {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return map[string]*Entry{}
	}
	out := make(map[string]*Entry, len(sp.st.Entries))
	for _, e := range sp.st.Entries {
		if e == nil || e.ID == "" {
			continue
		}
		cp := *e
		out[e.ID] = &cp
	}
	return out
}

// searchLoadEntry finds an entry in the in-memory window first, then SQLite.
func (sp *Super) searchLoadEntry(id string, mem map[string]*Entry) *Entry {
	if e := mem[id]; e != nil {
		return e
	}
	return loadEntryByID(sp.db, id)
}

// searchResolveTarget mirrors resolveSearchTarget but can walk parents that
// only exist in SQLite (history trimmed from memory).
func (sp *Super) searchResolveTarget(e *Entry, thread string, mem map[string]*Entry) (*Entry, bool) {
	if e == nil || e.ID == "" {
		return nil, false
	}
	if thread != mainThread {
		return e, true
	}
	if !isHiddenMainEntry(e) {
		return e, true
	}
	if e.Role != "user" || !e.InPlace || e.Re == nil || e.Re.Entry == "" {
		return nil, false
	}
	seen := map[string]bool{e.ID: true}
	cur := e.Re.Entry
	for cur != "" && !seen[cur] {
		seen[cur] = true
		parent := sp.searchLoadEntry(cur, mem)
		if parent == nil || !entryInThread(parent, thread) {
			return nil, false
		}
		if !isHiddenMainEntry(parent) {
			return parent, true
		}
		if parent.Role == "user" && parent.InPlace && parent.Re != nil && parent.Re.Entry != "" {
			cur = parent.Re.Entry
			continue
		}
		return nil, false
	}
	return nil, false
}

func entrySearchSnippet(e *Entry, terms [][]rune) string {
	clean := cleanSearchText(e, false)
	if snip, ok := matchTermsSnippet(clean, terms); ok {
		return snip
	}
	full := cleanSearchText(e, true)
	if full != clean {
		if snip, ok := matchTermsSnippet(full, terms); ok {
			return snip
		}
	}
	if snip, ok := matchTermsSnippet(oneLine(e.Text), terms); ok {
		return snip
	}
	return clip(oneLine(clean), searchSnippetRunes)
}

func entrySelfMatches(e *Entry, terms [][]rune) bool {
	candidates := []string{cleanSearchText(e, false), cleanSearchText(e, true), oneLine(e.Text), e.Topic}
	if e.Pick != nil {
		candidates = append(candidates, e.Pick.Text)
	}
	if len(e.Files) > 0 {
		candidates = append(candidates, strings.Join(e.Files, " "))
	}
	for _, s := range candidates {
		if s == "" {
			continue
		}
		if _, ok := matchTermsSnippet(s, terms); ok {
			return true
		}
		if termsBigramMatch(s, terms) {
			return true
		}
	}
	return false
}

// cjkRuns returns the contiguous CJK runs of a term.
func cjkRuns(rs []rune) [][]rune {
	var out [][]rune
	for i := 0; i < len(rs); {
		if !isCJKRune(rs[i]) {
			i++
			continue
		}
		j := i
		for j < len(rs) && isCJKRune(rs[j]) {
			j++
		}
		out = append(out, rs[i:j])
		i = j
	}
	return out
}

// termsBigramMatch mirrors the FTS5 bigram fallback: every CJK-bearing term
// counts as matched when at least one of its adjacent bigrams appears in text.
// It keeps quote-only classification aligned with what the fallback recalled.
func termsBigramMatch(text string, terms [][]rune) bool {
	low := toLowerRunes(text)
	sawCJK := false
	for _, term := range terms {
		runs := cjkRuns(term)
		if len(runs) == 0 {
			continue
		}
		sawCJK = true
		matched := false
		for _, run := range runs {
			if len(run) == 1 {
				if runesIndexFold(low, run) >= 0 {
					matched = true
					break
				}
				continue
			}
			for i := 0; i+1 < len(run); i++ {
				if runesIndexFold(low, run[i:i+2]) >= 0 {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			return false
		}
	}
	return sawCJK
}

func bodySearchSnippet(body string, terms [][]rune) string {
	clean := oneLine(body)
	if snip, ok := matchTermsSnippet(clean, terms); ok {
		return snip
	}
	return clip(clean, searchSnippetRunes)
}

// hydrateSearchRows converts raw FTS rows into hits and reports, for each hit,
// the index of the row it came from. Callers use that to advance NextCursor by
// exactly the rows they consumed.
func (sp *Super) hydrateSearchRows(rows []searchRawRow, scope, thread string, terms [][]rune, mem map[string]*Entry) ([]SearchHit, []int) {
	out := make([]SearchHit, 0, len(rows))
	srcRows := make([]int, 0, len(rows))
	// Quote-only hits (matched only through re.text) are dropped when the
	// quoted message itself is in the same result set, so a reply never
	// duplicates its parent.
	quoteOnly := map[int]string{}
	entryIDs := map[string]bool{}
	for rowIdx, r := range rows {
		var route map[string]any
		_ = json.Unmarshal([]byte(r.routeJSON), &route)
		at := time.UnixMilli(r.ts)
		switch r.kind {
		case searchKindEntry:
			id := strings.TrimPrefix(r.docID, "entry:")
			e := sp.searchLoadEntry(id, mem)
			if e == nil {
				continue
			}
			resolveThread := thread
			if scope == searchScopeAll {
				resolveThread = e.Thread
				if resolveThread == "" {
					resolveThread = mainThread
				}
			}
			target, ok := sp.searchResolveTarget(e, resolveThread, mem)
			if !ok {
				continue
			}
			hitThread := e.Thread
			topic := strings.TrimSpace(e.Topic)
			if topic == "" && target != nil && target.ID != e.ID {
				topic = strings.TrimSpace(target.Topic)
			}
			sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
			hit := SearchHit{
				ID:            e.ID,
				Role:          e.Role,
				At:            e.At,
				Snippet:       entrySearchSnippet(e, terms),
				Topic:         topic,
				SourceLabel:   sm.Label,
				SourceURL:     sm.URL,
				SourceHandoff: sm.Handoff,
				Kind:          searchKindEntry,
				Title:         strings.TrimSpace(e.Topic),
				Thread:        hitThread,
				Score:         r.rank + r.boost,
			}
			if e.InPlace && target != nil && target.ID != e.ID {
				hit.InPlace = true
				hit.TargetID = target.ID
			}
			if r.routeJSON != "" && json.Valid([]byte(r.routeJSON)) {
				hit.Route = json.RawMessage(r.routeJSON)
			}
			if e.Re != nil && e.Re.Entry != "" && !entrySelfMatches(e, terms) {
				quoteOnly[len(out)] = e.Re.Entry
			} else {
				entryIDs[e.ID] = true
			}
			out = append(out, hit)
			srcRows = append(srcRows, rowIdx)
		case searchKindWorker, searchKindTopic, searchKindMemory, searchKindDream, searchKindFile:
			hit := SearchHit{
				ID:      r.docID,
				At:      at,
				Snippet: bodySearchSnippet(r.body, terms),
				Kind:    r.kind,
				Title:   r.title,
				Score:   r.rank + r.boost,
			}
			if route != nil {
				if v, ok := route["worker"].(string); ok {
					hit.ID = v
				}
				if v, ok := route["thread"].(string); ok {
					hit.Thread = v
				}
				if r.kind == searchKindTopic {
					if v, ok := route["topic"].(string); ok && v != "" {
						hit.ID = v
					} else if v, ok := route["thread"].(string); ok && v != "" {
						hit.ID = v
					}
				}
				if v, ok := route["path"].(string); ok && (r.kind == searchKindMemory || r.kind == searchKindDream || r.kind == searchKindFile) {
					// Memory uploads it as the navigable file path but keeps the
					// body-derived snippet; files have no body beyond the path.
					hit.ID = v
					if r.kind == searchKindFile {
						hit.Snippet = bodySearchSnippet(v, terms)
					}
				}
			}
			if r.routeJSON != "" && json.Valid([]byte(r.routeJSON)) {
				hit.Route = json.RawMessage(r.routeJSON)
			}
			out = append(out, hit)
			srcRows = append(srcRows, rowIdx)
		}
	}
	if len(quoteOnly) > 0 {
		kept := out[:0]
		keptRows := srcRows[:0]
		for i, hit := range out {
			if parent, ok := quoteOnly[i]; ok && entryIDs[parent] {
				continue
			}
			kept = append(kept, hit)
			keptRows = append(keptRows, srcRows[i])
		}
		out, srcRows = kept, keptRows
	}
	return out, srcRows
}
