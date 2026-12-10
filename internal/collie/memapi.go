package collie

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Collie's memory files, readable and editable from the web UI.

type memFile struct {
	Name        string    `json:"name"`
	Text        string    `json:"text"`
	Title       string    `json:"title,omitempty"`
	Preview     string    `json:"preview,omitempty"`
	Snippet     string    `json:"snippet,omitempty"`
	Hits        int       `json:"hits,omitempty"`
	SummaryOnly bool      `json:"summary_only,omitempty"`
	Size        int64     `json:"size"`
	Mod         time.Time `json:"mod"`
	// The old single-file memory, waiting to be moved into memory/.
	Legacy bool `json:"legacy,omitempty"`
}

type memMetaEntry struct {
	size        int64
	modUnixNano int64
	title       string
	preview     string
}

var (
	memMdLinkRe     = regexp.MustCompile(`\[([^\]\n]+)\]\((?:[^()\n]|\([^()\n]*\))+\)`)
	memOrderedRe    = regexp.MustCompile(`^\d+[.)]\s+`)
	memTaskCheckRe  = regexp.MustCompile(`^\[[ xX]\]\s*`)
	memRuleOnlyRe   = regexp.MustCompile(`^[-*_]{3,}$`)
	memCloseHashRe  = regexp.MustCompile(`\s+#+\s*$`)
	memLeadingH12Re = regexp.MustCompile(`^#{1,2}[ \t]+(.+)$`)
)

func cleanMemInlineText(s string) string {
	s = memMdLinkRe.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "`", "")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "~~", "")
	return strings.Join(strings.Fields(s), " ")
}

// memTitleFromText extracts the leading Markdown H1/H2 heading (if the first
// non-empty line is a heading) as a clean plain-text card title.
func memTitleFromText(text string) string {
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, raw := range strings.Split(text, "\n") {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		m := memLeadingH12Re.FindStringSubmatch(t)
		if len(m) < 2 {
			return ""
		}
		h := memCloseHashRe.ReplaceAllString(m[1], "")
		h = cleanMemInlineText(h)
		if h == "" {
			return ""
		}
		return clip(h, 180)
	}
	return ""
}

func readMemFile(path string) *memFile {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	txt := string(b)
	return &memFile{
		Name:  filepath.Base(path),
		Text:  txt,
		Title: memTitleFromText(txt),
		Size:  fi.Size(),
		Mod:   fi.ModTime(),
	}
}

// memPreviewFromText extracts the first substantive non-heading summary line
// matching the web UI's memFirstLine() helper so collapsed rows do not need
// full file bodies.
func memPreviewFromText(text string) string {
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	inFence := false
	stubFallback := ""
	for _, raw := range strings.Split(text, "\n") {
		t := strings.TrimSpace(raw)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || t == "" || strings.HasPrefix(t, "#") || memRuleOnlyRe.MatchString(t) {
			continue
		}
		t = strings.TrimLeft(t, ">*-+ \t")
		t = memOrderedRe.ReplaceAllString(t, "")
		t = memTaskCheckRe.ReplaceAllString(t, "")
		t = cleanMemInlineText(t)
		if t == "" {
			continue
		}
		if (strings.HasSuffix(t, ":") || strings.HasSuffix(t, "：")) && utf8.RuneCountInString(t) <= 24 {
			if stubFallback == "" {
				stubFallback = t
			}
			continue
		}
		return clip(t, 180)
	}
	if stubFallback != "" {
		return clip(stubFallback, 180)
	}
	return ""
}

func (sp *Super) memMetaFor(path string, fi os.FileInfo) (title, preview string) {
	if fi == nil {
		return "", ""
	}
	modNano := fi.ModTime().UnixNano()
	sp.memMetaMu.Lock()
	if e, ok := sp.memMeta[path]; ok && e.size == fi.Size() && e.modUnixNano == modNano {
		sp.memMetaMu.Unlock()
		return e.title, e.preview
	}
	sp.memMetaMu.Unlock()

	if f, err := os.Open(path); err == nil {
		b, _ := io.ReadAll(io.LimitReader(f, 4096))
		f.Close()
		s := string(b)
		title = memTitleFromText(s)
		preview = memPreviewFromText(s)
	}
	sp.memMetaMu.Lock()
	if sp.memMeta == nil {
		sp.memMeta = map[string]memMetaEntry{}
	}
	sp.memMeta[path] = memMetaEntry{size: fi.Size(), modUnixNano: modNano, title: title, preview: preview}
	sp.memMetaMu.Unlock()
	return title, preview
}

func (sp *Super) memPreview(path string, fi os.FileInfo) string {
	_, preview := sp.memMetaFor(path, fi)
	return preview
}

func (sp *Super) bumpMemoryVersion(clearCache bool) {
	sp.memGen.Add(1)
	if clearCache {
		sp.memMetaMu.Lock()
		sp.memMeta = nil
		sp.memMetaMu.Unlock()
	}
}

// isUpFrontMemPath reports whether rel (slash-separated under memory/) is
// shown eagerly on the memory page and should carry full text in summary mode.
func isUpFrontMemPath(rel string) bool {
	if rel == "instructions.md" || rel == "notes/index.md" || rel == "messages.md" {
		return true
	}
	if strings.HasPrefix(rel, "tasks/") && !strings.HasPrefix(rel, "tasks/done/") {
		rest := strings.TrimPrefix(rel, "tasks/")
		return !strings.Contains(rest, "/")
	}
	return false
}

func (sp *Super) listDreamPaths() []string {
	m, _ := filepath.Glob(filepath.Join(sp.routerDir(), "dreams", "*.md"))
	if len(m) == 0 {
		return nil
	}
	// Newest first: "2026-11-21-1840" after "2026-11-21", so compare without ".md".
	sort.Slice(m, func(i, j int) bool { return strings.TrimSuffix(m[i], ".md") > strings.TrimSuffix(m[j], ".md") })
	// The legacy listing stays bounded (newest 30); the search index walks the
	// full history via searchDreamPaths instead.
	if len(m) > 30 {
		m = m[:30]
	}
	return m
}

func (sp *Super) countDoneMemFiles() (count int, dirMod int64, namesHash string) {
	doneDir := filepath.Join(sp.memDir(), "tasks", "done")
	if fi, err := os.Stat(doneDir); err == nil {
		dirMod = fi.ModTime().UnixNano()
	}
	entries, err := os.ReadDir(doneDir)
	if err != nil {
		return 0, dirMod, ""
	}
	h := sha256.New()
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".md") {
			continue
		}
		count++
		h.Write([]byte(de.Name()))
		h.Write([]byte{0})
	}
	return count, dirMod, hex.EncodeToString(h.Sum(nil)[:8])
}

func (sp *Super) memSummaryFiles(includeDone bool) (files []*memFile, doneCount int, doneSig string) {
	return sp.memSummaryFilesWithMode(includeDone, false)
}

func (sp *Super) memSummaryFilesWithMode(includeDone, metaOnly bool) (files []*memFile, doneCount int, doneSig string) {
	root := sp.memDir()
	files = []*memFile{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if !includeDone {
				rel, relErr := filepath.Rel(root, p)
				if relErr == nil && filepath.ToSlash(rel) == "tasks/done" {
					var dirMod int64
					var namesHash string
					doneCount, dirMod, namesHash = sp.countDoneMemFiles()
					doneSig = fmt.Sprintf("%d:%d:%s", doneCount, dirMod, namesHash)
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(p, ".md") {
			return nil
		}
		relRaw, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		rel := filepath.ToSlash(relRaw)
		if strings.HasPrefix(rel, "tasks/done/") {
			doneCount++
		}
		if !metaOnly && isUpFrontMemPath(rel) {
			if f := readMemFile(p); f != nil {
				f.Name = rel
				files = append(files, f)
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		title, preview := sp.memMetaFor(p, fi)
		files = append(files, &memFile{
			Name:        rel,
			Title:       title,
			Preview:     preview,
			SummaryOnly: true,
			Size:        fi.Size(),
			Mod:         fi.ModTime(),
		})
		return nil
	})
	for _, name := range []string{"memory.md", "memory-archive.md"} {
		p := filepath.Join(sp.routerDir(), name)
		if metaOnly {
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				title, preview := sp.memMetaFor(p, fi)
				files = append(files, &memFile{
					Name:        name,
					Title:       title,
					Preview:     preview,
					SummaryOnly: true,
					Size:        fi.Size(),
					Mod:         fi.ModTime(),
					Legacy:      true,
				})
			}
			continue
		}
		if f := readMemFile(p); f != nil {
			f.Name, f.Legacy = name, true
			files = append(files, f)
		}
	}
	return files, doneCount, doneSig
}

func etagMatches(r *http.Request, etag string) bool {
	if r == nil || etag == "" {
		return false
	}
	inm := strings.TrimSpace(r.Header.Get("If-None-Match"))
	if inm == "" {
		return false
	}
	return matchesIfNoneMatch(inm, etag)
}

func (s *Server) superMemory(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	dir := sp.routerDir()
	q := r.URL.Query()
	if rawFile := strings.TrimSpace(q.Get("file")); rawFile != "" {
		s.serveMemoryFile(w, r, rawFile)
		return
	}
	metaMode := q.Get("meta") == "1" || q.Get("meta") == "true"
	fullExplicit := q.Get("full") == "1" || q.Get("full") == "true" ||
		q.Get("summary") == "0" || q.Get("summary") == "false" ||
		q.Get("meta") == "0" || q.Get("meta") == "false"
	summaryMode := metaMode || !fullExplicit
	includeDone := fullExplicit
	if raw := strings.TrimSpace(q.Get("include_done")); raw != "" {
		includeDone = raw != "0" && raw != "false"
	}

	sp.refreshTasksIndex()
	upFront := sp.upFrontSize()
	msgs := sp.messagesSize()
	dreaming := sp.dreaming()
	lastDream := sp.lastDream()
	nextDream := sp.nextDream(time.Now())
	dreamPaths := sp.listDreamPaths()

	var files []*memFile
	var doneCount int
	var doneSig string
	if summaryMode {
		files, doneCount, doneSig = sp.memSummaryFilesWithMode(includeDone, metaMode)
	} else {
		files = sp.memFiles()
		if files == nil {
			files = []*memFile{}
		}
		for _, f := range files {
			if strings.HasPrefix(f.Name, "tasks/done/") {
				doneCount++
			}
		}
	}

	// Build a fast deterministic version tag before reading deferred dream bodies.
	h := sha256.New()
	fmt.Fprintf(h, "v4|s=%v|meta=%v|d=%v|g=%d|u=%d|m=%d|dr=%v|ld=%d|nd=%d|dc=%d|ds=%s\n",
		summaryMode, metaMode, includeDone, sp.memoryGeneration(), upFront, msgs, dreaming,
		lastDream.UnixNano(), nextDream.UnixNano(), doneCount, doneSig)
	for _, f := range files {
		fmt.Fprintf(h, "f|%s|%d|%d|%v\n", f.Name, f.Size, f.Mod.UnixNano(), f.SummaryOnly)
	}
	dreamInfos := make([]os.FileInfo, len(dreamPaths))
	for i, p := range dreamPaths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			dreamInfos[i] = fi
			fmt.Fprintf(h, "r|%s|%d|%d\n", filepath.Base(p), fi.Size(), fi.ModTime().UnixNano())
		}
	}
	version := hex.EncodeToString(h.Sum(nil)[:12])
	etag := `"` + version + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if etagMatches(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	dreams := make([]*memFile, 0, len(dreamPaths))
	for i, p := range dreamPaths {
		fi := dreamInfos[i]
		if fi == nil {
			continue
		}
		if (metaMode || (summaryMode && i > 0)) {
			title, preview := sp.memMetaFor(p, fi)
			dreams = append(dreams, &memFile{
				Name:        filepath.Base(p),
				Title:       title,
				Preview:     preview,
				SummaryOnly: true,
				Size:        fi.Size(),
				Mod:         fi.ModTime(),
			})
		} else if f := readMemFile(p); f != nil {
			dreams = append(dreams, f)
		}
	}

	_, okrSummary := s.readNotebookOKR(sp.memDir())
	out := map[string]any{
		"dir":        s.tilde(dir),
		"files":      files,
		"dreams":     dreams,
		"okr":        okrSummary,
		"up_front":   upFront,
		"messages":   msgs,
		"loaded":     upFront + msgs,
		"budget":     upFrontBudget,
		"dreaming":   dreaming,
		"next_dream": nil,
		"last_dream": nil,
		"done_count": doneCount,
		"version":    version,
	}
	if summaryMode {
		out["summary_mode"] = true
	}
	if metaMode {
		out["meta_mode"] = true
	}
	if !lastDream.IsZero() {
		out["last_dream"] = lastDream
	}
	if !nextDream.IsZero() {
		out["next_dream"] = nextDream
	}
	writeJSON(w, 200, out)
}

// resolveMemoryReadPath validates and resolves a relative memory/dream path.
func (sp *Super) resolveMemoryReadPath(rawPath string) (absPath, normName string, legacy bool, ok bool) {
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(rawPath))))
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "../") || cleaned == ".." || !strings.HasSuffix(cleaned, ".md") {
		return "", "", false, false
	}
	routerRoot := sp.routerDir()
	// Check dreams/<name>.md
	if strings.HasPrefix(cleaned, "dreams/") {
		base := strings.TrimPrefix(cleaned, "dreams/")
		if base == "" || strings.Contains(base, "/") {
			return "", "", false, false
		}
		dreamsRoot := filepath.Join(routerRoot, "dreams")
		cand := filepath.Join(dreamsRoot, base)
		if !pathWithinDir(dreamsRoot, cand) {
			return "", "", false, false
		}
		return cand, base, false, true
	}
	// Check legacy single-file memory if not present inside memory/
	memRoot := sp.memDir()
	cand := filepath.Join(memRoot, filepath.FromSlash(cleaned))
	if !pathWithinDir(memRoot, cand) {
		return "", "", false, false
	}
	if _, err := os.Stat(cand); err == nil {
		return cand, cleaned, false, true
	}
	if cleaned == "memory.md" || cleaned == "memory-archive.md" {
		leg := filepath.Join(routerRoot, cleaned)
		if pathWithinDir(routerRoot, leg) {
			if _, err := os.Stat(leg); err == nil {
				return leg, cleaned, true, true
			}
		}
	}
	return cand, cleaned, false, true
}

func pathWithinDir(root, target string) bool {
	absRoot, err1 := filepath.Abs(root)
	absTarget, err2 := filepath.Abs(target)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	// Guard against symlink escapes if target exists.
	if realRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		if realTarget, err := filepath.EvalSymlinks(absTarget); err == nil {
			r, err := filepath.Rel(realRoot, realTarget)
			if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(os.PathSeparator)) {
				return false
			}
		}
	}
	return true
}

func (s *Server) serveMemoryFile(w http.ResponseWriter, r *http.Request, rawPath string) {
	absPath, normName, legacy, ok := s.sup.resolveMemoryReadPath(rawPath)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "invalid memory path"})
		return
	}
	f := readMemFile(absPath)
	if f == nil {
		writeJSON(w, 404, map[string]any{"error": "memory file not found"})
		return
	}
	f.Name = normName
	f.Legacy = legacy
	f.Preview = memPreviewFromText(f.Text)
	writeJSONETag(w, r, map[string]any{"file": f})
}

func (s *Server) superMemoryFile(w http.ResponseWriter, r *http.Request) {
	s.serveMemoryFile(w, r, r.URL.Query().Get("path"))
}

func (s *Server) superMemoryDone(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	q := r.URL.Query()
	offset, _ := strconv.Atoi(strings.TrimSpace(q.Get("offset")))
	if offset < 0 {
		offset = 0
	}
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	if limit <= 0 {
		limit = 60
	}
	if limit > 200 {
		limit = 200
	}

	doneDir := filepath.Join(sp.memDir(), "tasks", "done")
	entries, err := os.ReadDir(doneDir)
	if err != nil {
		writeJSON(w, 200, map[string]any{
			"files":    []*memFile{},
			"total":    0,
			"offset":   offset,
			"limit":    limit,
			"has_more": false,
		})
		return
	}
	type item struct {
		path string
		name string
		fi   os.FileInfo
	}
	all := make([]item, 0, len(entries))
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".md") {
			continue
		}
		fi, err := de.Info()
		if err != nil {
			continue
		}
		all = append(all, item{
			path: filepath.Join(doneDir, de.Name()),
			name: "tasks/done/" + de.Name(),
			fi:   fi,
		})
	}
	sort.Slice(all, func(i, j int) bool {
		ti, tj := all[i].fi.ModTime(), all[j].fi.ModTime()
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return all[i].name > all[j].name
	})
	total := len(all)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := make([]*memFile, 0, end-offset)
	for _, it := range all[offset:end] {
		title, preview := sp.memMetaFor(it.path, it.fi)
		page = append(page, &memFile{
			Name:        it.name,
			Title:       title,
			Preview:     preview,
			SummaryOnly: true,
			Size:        it.fi.Size(),
			Mod:         it.fi.ModTime(),
		})
	}
	writeJSON(w, 200, map[string]any{
		"files":    page,
		"total":    total,
		"offset":   offset,
		"limit":    limit,
		"has_more": end < total,
	})
}

func countSubstrHits(haystackLower string, terms []string) int {
	total := 0
	for _, term := range terms {
		if term == "" {
			continue
		}
		for pos := 0; pos < len(haystackLower); {
			idx := strings.Index(haystackLower[pos:], term)
			if idx < 0 {
				break
			}
			total++
			pos += idx + len(term)
		}
	}
	return total
}

func matchMemoryTerms(title, relPath, text string, terms []string) (matched bool, hits int) {
	if len(terms) == 0 {
		return false, 0
	}
	titleLow := strings.ToLower(title)
	pathLow := strings.ToLower(relPath)
	bodyLow := strings.ToLower(text)
	for _, term := range terms {
		if !strings.Contains(titleLow, term) && !strings.Contains(pathLow, term) && !strings.Contains(bodyLow, term) {
			return false, 0
		}
	}
	titleHits := countSubstrHits(titleLow, terms)
	if pathLow != titleLow {
		titleHits += countSubstrHits(pathLow, terms)
	}
	bodyHits := countSubstrHits(bodyLow, terms)
	h := titleHits + bodyHits
	if h < 1 {
		h = 1
	}
	return true, h
}

func formatDreamStampGo(name string) string {
	base := strings.TrimSuffix(name, ".md")
	if len(base) == 15 && base[4] == '-' && base[7] == '-' && base[10] == '-' {
		return base[:10] + " " + base[11:13] + ":" + base[13:15]
	}
	return base
}

func parseBoolQueryParam(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func (s *Server) superMemorySearch(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
	if limit <= 0 {
		limit = 60
	}
	if limit > 200 {
		limit = 200
	}
	includeText := parseBoolQueryParam(r.URL.Query().Get("include_text")) || parseBoolQueryParam(r.URL.Query().Get("full"))
	outFiles, outDreams, totalFiles, totalHits, truncated := sp.memorySearchFTS(q, limit, includeText)
	writeJSON(w, 200, map[string]any{
		"query":       q,
		"files":       outFiles,
		"dreams":      outDreams,
		"total_files": totalFiles,
		"total_hits":  totalHits,
		"truncated":   truncated,
	})
}

// memorySearchFTS serves the legacy memory/search response shape from the
// unified FTS5 index: active notes/instructions first, then dreams, then the
// newest archived tasks. File bodies come from the index, so no disk walk runs
// on the request path beyond the watermark stat reconciliation. By default only
// compact snippets are returned (SummaryOnly=true, Text=""); callers can opt in
// to full file bodies via includeText=true (?include_text=1 or ?full=1).
func (sp *Super) memorySearchFTS(q string, limit int, includeText bool) (outFiles, outDreams []*memFile, totalFiles, totalHits int, truncated bool) {
	outFiles, outDreams = []*memFile{}, []*memFile{}
	if q == "" {
		return
	}
	terms := searchQueryTerms(q)
	match, groups := buildFTSQuery(q)
	if match == "" {
		return
	}
	sp.syncMemorySearchDocs()

	countSQL := `SELECT COUNT(*) FROM search_fts JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid
		WHERE search_fts MATCH ? AND d.kind IN ('memory','dream')`
	countArgs := []any{match}
	totalFiles = sp.searchCount(countSQL, countArgs)
	if totalFiles == 0 {
		for _, fb := range ftsFallbackQueries(groups) {
			if fb.query == "" || fb.query == match {
				continue
			}
			countArgs = []any{fb.query}
			if n := sp.searchCount(countSQL, countArgs); n > 0 {
				match, totalFiles = fb.query, n
				break
			}
		}
	}
	if totalFiles == 0 {
		return
	}
	const capRows = 5000
	// Spell the ranking out instead of referencing a select alias: SQLite can
	// resolve a bare "rank" to FTS5's hidden bm25 column (negative), which
	// silently inverts the order.
	pageSQL := `SELECT d.doc_id,d.kind,d.title,d.body,d.meta,d.route_json,d.ts,d.boost,
		(-bm25(search_fts,0.0,0.0,3.0,2.0,1.0)) AS rank
		FROM search_fts JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid
		WHERE search_fts MATCH ? AND d.kind IN ('memory','dream')
		ORDER BY ` + searchRankExpr() + ` DESC, d.ts DESC
		LIMIT ?`
	rows, err := sp.searchRows(pageSQL, []any{match, time.Now().UnixMilli(), capRows})
	if err != nil {
		return
	}

	var active []*memFile
	var done []*memFile
	var dreams []*memFile
	doneMod := map[*memFile]time.Time{}
	for _, r := range rows {
		var route struct {
			Rel  string `json:"rel"`
			Path string `json:"path"`
			Kind string `json:"kind"`
		}
		_ = json.Unmarshal([]byte(r.routeJSON), &route)
		rel := route.Rel
		if rel == "" {
			rel = strings.TrimPrefix(strings.TrimPrefix(r.docID, "memory:"), "dream:")
		}
		low := strings.ToLower(r.body)
		hits := 0
		for _, term := range terms {
			hits += strings.Count(low, strings.ToLower(string(term)))
		}
		if hits < 1 {
			hits = 1
		}
		snippet := bodySearchSnippet(r.body, terms)
		f := &memFile{
			Title:       r.title,
			Preview:     snippet,
			Snippet:     snippet,
			Hits:        hits,
			SummaryOnly: !includeText,
			Size:        int64(len(r.body)),
			Mod:         time.UnixMilli(r.ts),
		}
		if includeText {
			f.Text = r.body
		}
		if r.kind == searchKindDream {
			f.Name = filepath.Base(rel)
			dreams = append(dreams, f)
		} else {
			f.Name = strings.TrimPrefix(rel, "memory/")
			if f.Name == "memory.md" || f.Name == "memory-archive.md" {
				f.Legacy = true
			}
			if strings.HasPrefix(f.Name, "tasks/done/") {
				done = append(done, f)
				doneMod[f] = f.Mod
			} else {
				active = append(active, f)
			}
		}
		totalHits += hits
	}
	sort.SliceStable(done, func(i, j int) bool {
		if !doneMod[done[i]].Equal(doneMod[done[j]]) {
			return doneMod[done[i]].After(doneMod[done[j]])
		}
		return done[i].Name > done[j].Name
	})

	rem := limit
	for _, f := range active {
		if rem <= 0 {
			break
		}
		outFiles = append(outFiles, f)
		rem--
	}
	for _, f := range dreams {
		if rem <= 0 {
			break
		}
		outDreams = append(outDreams, f)
		rem--
	}
	for _, f := range done {
		if rem <= 0 {
			break
		}
		outFiles = append(outFiles, f)
		rem--
	}
	truncated = len(outFiles)+len(outDreams) < totalFiles
	return
}

func (s *Server) superSaveMemory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
		Text string `json:"text"`
	}
	if !decode(w, r, &body) {
		return
	}
	rel := filepath.Clean(filepath.FromSlash(body.Path))
	relSlash := filepath.ToSlash(rel)
	if !strings.HasSuffix(rel, ".md") || filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") || relSlash == "messages.md" || relSlash == tasksIndexRelPath {
		writeJSON(w, 400, map[string]any{"error": "只能改 memory/ 里的非自动生成 .md 文件"})
		return
	}
	if len(body.Text) > 256<<10 {
		writeJSON(w, 400, map[string]any{"error": "太长了"})
		return
	}
	p := filepath.Join(s.sup.memDir(), rel)
	os.MkdirAll(filepath.Dir(p), 0o700)
	text := strings.TrimRight(body.Text, "\n") + "\n"
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		fail(w, err)
		return
	}
	if strings.HasPrefix(relSlash, "tasks/") && !strings.HasPrefix(relSlash, "tasks/done/") {
		s.sup.refreshTasksIndex()
	}
	// Keep the FTS index in step with the edit instead of waiting for the next
	// query-time stat reconciliation.
	s.sup.syncMemorySearchDocs()
	s.sup.bumpMemoryVersion(false)
	writeJSON(w, 200, map[string]any{"ok": true})
}

var (
	errInvalidTaskPath  = errors.New("只能操作 memory/tasks/ 或 memory/tasks/done/ 下的单个任务 .md 文件")
	errInvalidTaskState = errors.New("state 必须为 active 或 done")
	errTaskNotFound     = errors.New("任务文件不存在")
	errTaskConflict     = errors.New("目标目录同名任务过多，无法自动重命名")
)

// parseMemoryTaskPath strictly validates a relative task path under
// memory/tasks/<slug>.md (curState="active") or memory/tasks/done/<slug>.md
// (curState="done"), rejecting traversal, absolute paths, nested dirs,
// hidden files, non-.md files, and hub-maintained index.md.
func parseMemoryTaskPath(raw string) (curState, baseName, normRel string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\\\x00") || strings.HasPrefix(trimmed, "/") {
		return "", "", "", false
	}
	parts := strings.Split(trimmed, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", "", "", false
		}
	}
	switch len(parts) {
	case 2:
		if parts[0] != "tasks" {
			return "", "", "", false
		}
		curState = "active"
		baseName = parts[1]
	case 3:
		if parts[0] != "tasks" || parts[1] != "done" {
			return "", "", "", false
		}
		curState = "done"
		baseName = parts[2]
	default:
		return "", "", "", false
	}
	if strings.HasPrefix(baseName, ".") || !strings.HasSuffix(baseName, ".md") || len(baseName) <= 3 || isTasksIndexName(baseName) {
		return "", "", "", false
	}
	if curState == "active" {
		normRel = "tasks/" + baseName
	} else {
		normRel = "tasks/done/" + baseName
	}
	return curState, baseName, normRel, true
}

func moveFileNoOverwrite(srcAbs, dstAbs string) error {
	if err := os.Link(srcAbs, dstAbs); err == nil {
		if rmErr := os.Remove(srcAbs); rmErr != nil {
			_ = os.Remove(dstAbs)
			return rmErr
		}
		return nil
	} else if os.IsExist(err) {
		return err
	}
	if _, statErr := os.Lstat(dstAbs); statErr == nil {
		return os.ErrExist
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	return os.Rename(srcAbs, dstAbs)
}

func (sp *Super) moveMemoryTaskState(rawPath, rawState string) (fromRel, dstRel, targetState string, changed, renamed bool, err error) {
	curState, baseName, srcRel, ok := parseMemoryTaskPath(rawPath)
	if !ok {
		return "", "", "", false, false, errInvalidTaskPath
	}
	targetState = strings.ToLower(strings.TrimSpace(rawState))
	if targetState != "active" && targetState != "done" {
		return "", "", "", false, false, errInvalidTaskState
	}

	sp.memTaskMoveMu.Lock()
	locked := true
	unlock := func() {
		if locked {
			sp.memTaskMoveMu.Unlock()
			locked = false
		}
	}
	defer unlock()

	tasksDir := filepath.Join(sp.memDir(), "tasks")
	srcAbs := filepath.Join(sp.memDir(), filepath.FromSlash(srcRel))
	if !pathWithinDir(tasksDir, srcAbs) {
		return "", "", "", false, false, errInvalidTaskPath
	}
	fi, statErr := os.Lstat(srcAbs)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return "", "", "", false, false, errTaskNotFound
		}
		return "", "", "", false, false, statErr
	}
	if fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() || !fi.Mode().IsRegular() {
		return "", "", "", false, false, errInvalidTaskPath
	}
	if curState == targetState {
		return srcRel, srcRel, targetState, false, false, nil
	}

	dstDir := tasksDir
	dstPrefix := "tasks/"
	if targetState == "done" {
		dstDir = filepath.Join(tasksDir, "done")
		dstPrefix = "tasks/done/"
	}
	if mkErr := os.MkdirAll(dstDir, 0o700); mkErr != nil {
		return "", "", "", false, false, mkErr
	}
	if !pathWithinDir(tasksDir, dstDir) {
		return "", "", "", false, false, errInvalidTaskPath
	}

	stem := strings.TrimSuffix(baseName, ".md")
	const maxCollisionAttempts = 1000
	var movedBase string
	for n := 1; n <= maxCollisionAttempts; n++ {
		candBase := baseName
		if n > 1 {
			candBase = fmt.Sprintf("%s-%d.md", stem, n)
		}
		if isTasksIndexName(candBase) {
			continue
		}
		dstAbs := filepath.Join(dstDir, candBase)
		if !pathWithinDir(dstDir, dstAbs) {
			return "", "", "", false, false, errInvalidTaskPath
		}
		mvErr := moveFileNoOverwrite(srcAbs, dstAbs)
		if mvErr == nil {
			now := time.Now()
			_ = os.Chtimes(dstAbs, now, now)
			movedBase = candBase
			break
		}
		if os.IsExist(mvErr) {
			continue
		}
		return "", "", "", false, false, mvErr
	}
	if movedBase == "" {
		return "", "", "", false, false, errTaskConflict
	}
	dstRel = dstPrefix + movedBase
	renamed = movedBase != baseName
	unlock()

	sp.refreshTasksIndex()
	sp.syncMemorySearchDocs()
	sp.bumpMemoryVersion(true)
	return srcRel, dstRel, targetState, true, renamed, nil
}

func (s *Server) superMemoryTaskState(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path  string `json:"path"`
		State string `json:"state"`
	}
	if !decode(w, r, &body) {
		return
	}
	fromRel, dstRel, targetState, changed, renamed, err := s.sup.moveMemoryTaskState(body.Path, body.State)
	if err != nil {
		switch {
		case errors.Is(err, errInvalidTaskPath), errors.Is(err, errInvalidTaskState):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, errTaskNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		case errors.Is(err, errTaskConflict):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
		default:
			fail(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"from":    fromRel,
		"path":    dstRel,
		"state":   targetState,
		"changed": changed,
		"renamed": renamed,
	})
}

func (s *Server) superDream(w http.ResponseWriter, r *http.Request) {
	if err := s.sup.StartDream(r.Context(), "manual"); err != nil {
		writeJSON(w, 409, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
