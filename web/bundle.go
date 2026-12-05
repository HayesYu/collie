package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"sort"
	"sync"
	"time"
)

// AppJSHeader and AppJSFooter wrap the modular web/js/*.js files inside the
// single strict-mode IIFE closure so all hoisted functions and shared lexical
// state keep their exact evaluation order without global pollution or TDZ bugs.
const (
	AppJSHeader = "/* Collie — web console + super-agent for herdr. No build step, no framework. */\n(() => {\n  \"use strict\";\n"
	AppJSFooter = "})();\n"
)

// AppJSFiles is the deterministic load order for the modular browser runtime
// assembled into /app.js. Every file is standalone-valid JS (passes `node --check`).
var AppJSFiles = []string{
	"js/00-core-api-pickers.js",
	"js/01-auth-state-notify.js",
	"js/01b-notify-triage.js",
	"js/02-sidebar-routing.js",
	"js/03-collie-header.js",
	"js/04-collie-chat.js",
	"js/05-collie-search.js",
	"js/06-collie-onboarding-asks.js",
	"js/06a-pending-queue.js",
	"js/07-automation-integrations.js",
	"js/08-peers.js",
	"js/09-memory.js",
	"js/10-inbox-timers-settings.js",
	"js/11-sessions-prefs-devices.js",
	"js/12-agent-view.js",
	"js/12a-stream-pacer.js",
	"js/13-worker-timeline.js",
	"js/14-files-lightbox.js",
	"js/15-drawer-shell-sidebar-dock.js",
	"js/16-notebook.js",
	"js/16a-notebook-pins.js",
	"js/16b-notebook-morph.js",
	"js/17-thread-drawer.js",
	"js/18-worker-drawer.js",
	"js/19-markdown-visuals.js",
	"js/19a-markdown-stream.js",
	"js/20-input-menus-boot.js",
}

// AppCSSFiles is the deterministic cascade order for the modular stylesheets
// assembled into /app.css.
var AppCSSFiles = []string{
	"css/00-tokens-layout.css",
	"css/01-conversation-composer.css",
	"css/02-drawers-files-lightbox.css",
	"css/03-responsive-views-pickers.css",
	"css/04-integrations-peers.css",
	"css/05-notebook-sidecard.css",
	"css/06-rich-rendering-motion.css",
	"css/07-header-onboarding-sidebar.css",
	"css/08-worker-timeline-cot.css",
}

// AssembleAppJS concatenates AppJSFiles from fsys inside AppJSHeader/AppJSFooter
// verbatim, preserving comments and markers for source-level checks and demo builds.
func AssembleAppJS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(AppJSHeader)
	for _, name := range AppJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(part)
	}
	buf.WriteString(AppJSFooter)
	return buf.Bytes(), nil
}

// AssembleServedAppJS concatenates AppJSFiles from fsys inside AppJSHeader/AppJSFooter
// while stripping standalone full-line // comments and blank lines outside strings,
// regexes, block comments, and template literals to cut HTTP transfer and JS parse cost.
func AssembleServedAppJS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(AppJSHeader)
	for _, name := range AppJSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(stripJSCommentLines(part))
	}
	buf.WriteString(AppJSFooter)
	return buf.Bytes(), nil
}

// stripJSCommentLines removes standalone full-line // comment lines (and
// whitespace-only lines) outside template literals, block comments, and
// multiline strings, tracking JS strings, regex literals, and nested ${...}
// template expressions so literal content is never altered.
func stripJSCommentLines(src []byte) []byte {
	n := len(src)
	out := make([]byte, 0, n)

	// templateStack tracks nested `${ ... }` brace depths inside template literals.
	// When len(templateStack) > 0 and top == 0, we are inside template body text.
	// When top > 0, we are inside a `${ ... }` JS expression with `top` open `{`.
	var tmplStack []int
	inBlock := false
	var inStr byte // '\'' or '"' for backslash-continued multiline strings
	exprAllowed := true
	var identBuf [16]byte

	inTemplateBody := func() bool {
		return len(tmplStack) > 0 && tmplStack[len(tmplStack)-1] == 0
	}
	isIdentStart := func(c byte) bool {
		return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
	}
	isIdentPart := func(c byte) bool {
		return isIdentStart(c) || (c >= '0' && c <= '9')
	}
	isRegexKeyword := func(word []byte) bool {
		switch string(word) {
		case "return", "typeof", "void", "delete", "in", "instanceof", "new",
			"throw", "case", "of", "yield", "await", "else", "do":
			return true
		}
		return false
	}

	i := 0
	for i < n {
		lineStart := i
		lineEnd := i
		for lineEnd < n && src[lineEnd] != '\n' {
			lineEnd++
		}
		nextLine := lineEnd
		if nextLine < n && src[nextLine] == '\n' {
			nextLine++
		}

		// Standalone comment line or whitespace-only line check when in normal JS state.
		if !inBlock && inStr == 0 && !inTemplateBody() {
			p := lineStart
			for p < lineEnd && (src[p] == ' ' || src[p] == '\t' || src[p] == '\r') {
				p++
			}
			if p == lineEnd || (p+1 < lineEnd && src[p] == '/' && src[p+1] == '/') {
				i = nextLine
				continue
			}
		}

		out = append(out, src[lineStart:nextLine]...)

		// Advance lexer state across src[lineStart:nextLine].
		j := lineStart
		for j < nextLine {
			c := src[j]
			if inBlock {
				if c == '*' && j+1 < nextLine && src[j+1] == '/' {
					inBlock = false
					j += 2
					continue
				}
				j++
				continue
			}
			if inStr != 0 {
				if c == '\\' {
					if j+1 < nextLine {
						// Handle CRLF line continuation (\r\n) as one escaped newline.
						if src[j+1] == '\r' && j+2 < nextLine && src[j+2] == '\n' {
							j += 3
						} else {
							j += 2
						}
						continue
					}
					j++
					continue
				}
				if c == inStr || c == '\n' {
					inStr = 0
					exprAllowed = false
					j++
					continue
				}
				j++
				continue
			}
			if inTemplateBody() {
				if c == '\\' {
					j += 2
					continue
				}
				if c == '`' {
					tmplStack = tmplStack[:len(tmplStack)-1]
					exprAllowed = false
					j++
					continue
				}
				if c == '$' && j+1 < nextLine && src[j+1] == '{' {
					tmplStack[len(tmplStack)-1] = 1
					exprAllowed = true
					j += 2
					continue
				}
				j++
				continue
			}

			// Normal JS code state.
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				j++
				continue
			}
			if c == '\'' || c == '"' {
				inStr = c
				j++
				continue
			}
			if c == '`' {
				tmplStack = append(tmplStack, 0)
				j++
				continue
			}
			if c == '/' && j+1 < nextLine {
				nxt := src[j+1]
				if nxt == '/' {
					break // rest of line is inline comment
				}
				if nxt == '*' {
					inBlock = true
					j += 2
					continue
				}
				if exprAllowed {
					// Scan single-line regex literal /.../[flags].
					j++
					inClass := false
					for j < nextLine && src[j] != '\n' {
						rc := src[j]
						if rc == '\\' {
							j += 2
							continue
						}
						if rc == '[' {
							inClass = true
						} else if rc == ']' {
							inClass = false
						} else if rc == '/' && !inClass {
							j++
							break
						}
						j++
					}
					exprAllowed = false
					continue
				}
			}
			if c == '{' {
				if len(tmplStack) > 0 && tmplStack[len(tmplStack)-1] > 0 {
					tmplStack[len(tmplStack)-1]++
				}
				exprAllowed = true
				j++
				continue
			}
			if c == '}' {
				if len(tmplStack) > 0 && tmplStack[len(tmplStack)-1] > 0 {
					tmplStack[len(tmplStack)-1]--
					j++
					continue
				}
				exprAllowed = true
				j++
				continue
			}
			if isIdentStart(c) {
				start := j
				for j < nextLine && isIdentPart(src[j]) {
					j++
				}
				wlen := j - start
				if wlen <= len(identBuf) {
					copy(identBuf[:wlen], src[start:j])
					exprAllowed = isRegexKeyword(identBuf[:wlen])
				} else {
					exprAllowed = false
				}
				continue
			}
			if (c >= '0' && c <= '9') || c == ')' || c == ']' {
				exprAllowed = false
				j++
				continue
			}
			// Punctuators/operators after which a regex literal can start.
			switch c {
			case '(', '[', ',', ';', ':', '?', '=', '!', '&', '|', '^', '~', '+', '-', '*', '%', '<', '>':
				exprAllowed = true
			case '.':
				exprAllowed = false
			}
			j++
		}
		i = nextLine
	}
	return out
}

// AssembleAppCSS concatenates AppCSSFiles from fsys in cascade order.
func AssembleAppCSS(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	for _, name := range AppCSSFiles {
		part, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		buf.Write(part)
	}
	return buf.Bytes(), nil
}

// AppJS returns the assembled embedded /app.js bytes.
func AppJS() []byte {
	b, err := AssembleAppJS(rawFS)
	if err != nil {
		panic("web: assemble embedded app.js: " + err.Error())
	}
	return b
}

// AppCSS returns the assembled embedded /app.css bytes.
func AppCSS() []byte {
	b, err := FS.ReadFile("app.css")
	if err != nil {
		panic("web: assemble embedded app.css: " + err.Error())
	}
	return b
}

// versionedIndexAssets lists root-relative static assets referenced from
// index.html that receive content-hash ?v=<hash> query tags in the embedded
// BundleFS so browsers can cache them with Cache-Control: immutable across
// revisits while picking up upgrades instantaneously via index.html.
var versionedIndexAssets = []string{
	"icon.svg",
	"manifest.webmanifest",
	"app.css",
	"quota.css",
	"i18n.js",
	"cache.js",
	"quota.js",
	"app.js",
}

// AssetContentHash returns the deterministic 16-hex SHA-256 prefix matching
// Server.static()'s ETag token.
func AssetContentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// AssetBuildHash returns a compact 8-hex build fingerprint derived from the
// versioned first-screen assets in fsys so index.html can append one shared
// ?v=<hash> token across static assets with minimal gzip overhead.
func AssetBuildHash(fsys fs.FS) string {
	h := sha256.New()
	anyAsset := false
	for _, asset := range versionedIndexAssets {
		data, err := fs.ReadFile(fsys, asset)
		if err != nil {
			continue
		}
		anyAsset = true
		h.Write([]byte(asset))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	if !anyAsset {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil)[:4])
}

// BundleFS wraps an embedded web filesystem and exposes virtual app.js,
// app.css, and content-hashed index.html files assembled lazily in memory.
type BundleFS struct {
	raw embed.FS

	jsOnce  sync.Once
	jsBytes []byte
	jsErr   error

	cssOnce  sync.Once
	cssBytes []byte
	cssErr   error

	htmlOnce  sync.Once
	htmlBytes []byte
	htmlErr   error
}

var (
	_ fs.FS         = (*BundleFS)(nil)
	_ fs.ReadFileFS = (*BundleFS)(nil)
	_ fs.StatFS     = (*BundleFS)(nil)
	_ fs.ReadDirFS  = (*BundleFS)(nil)
)

func newBundleFS(raw embed.FS) *BundleFS {
	return &BundleFS{raw: raw}
}

func (b *BundleFS) buildVersionedIndexHTML() ([]byte, error) {
	raw, err := b.raw.ReadFile("index.html")
	if err != nil {
		return nil, err
	}
	h := AssetBuildHash(b)
	if h == "" {
		return raw, nil
	}
	out := raw
	for _, asset := range versionedIndexAssets {
		for _, attr := range []string{`href="/`, `src="/`} {
			oldTok := []byte(attr + asset + `"`)
			newTok := []byte(attr + asset + "?v=" + h + `"`)
			out = bytes.ReplaceAll(out, oldTok, newTok)
		}
	}
	return out, nil
}

func (b *BundleFS) loadVirtual(name string) ([]byte, bool, error) {
	switch name {
	case "app.js":
		b.jsOnce.Do(func() {
			b.jsBytes, b.jsErr = AssembleServedAppJS(b.raw)
		})
		return b.jsBytes, true, b.jsErr
	case "app.css":
		b.cssOnce.Do(func() {
			b.cssBytes, b.cssErr = AssembleAppCSS(b.raw)
		})
		return b.cssBytes, true, b.cssErr
	case "index.html":
		b.htmlOnce.Do(func() {
			b.htmlBytes, b.htmlErr = b.buildVersionedIndexHTML()
		})
		return b.htmlBytes, true, b.htmlErr
	default:
		return nil, false, nil
	}
}

func (b *BundleFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if name == "." {
		entries, err := b.ReadDir(".")
		if err != nil {
			return nil, err
		}
		info, err := fs.Stat(b.raw, ".")
		if err != nil {
			return nil, err
		}
		return &bundleRootDir{info: info, entries: entries}, nil
	}
	if data, ok, err := b.loadVirtual(name); ok {
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return &bundleFile{
			Reader: bytes.NewReader(data),
			info:   bundleFileInfo{name: name, size: int64(len(data))},
		}, nil
	}
	return b.raw.Open(name)
}

func (b *BundleFS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok, err := b.loadVirtual(name); ok {
		if err != nil {
			return nil, &fs.PathError{Op: "read", Path: name, Err: err}
		}
		// Return a copy so callers cannot mutate the cached bundle slice.
		out := make([]byte, len(data))
		copy(out, data)
		return out, nil
	}
	return b.raw.ReadFile(name)
}

func (b *BundleFS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok, err := b.loadVirtual(name); ok {
		if err != nil {
			return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
		}
		return bundleFileInfo{name: name, size: int64(len(data))}, nil
	}
	return fs.Stat(b.raw, name)
}

func (b *BundleFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	entries, err := b.raw.ReadDir(name)
	if err != nil {
		return nil, err
	}
	if name != "." {
		return entries, nil
	}
	merged := make([]fs.DirEntry, 0, len(entries)+2)
	has := map[string]bool{}
	for _, e := range entries {
		if e.Name() == "index.html" {
			data, _, err := b.loadVirtual("index.html")
			if err != nil {
				return nil, err
			}
			merged = append(merged, bundleFileInfo{name: "index.html", size: int64(len(data))})
			has["index.html"] = true
			continue
		}
		merged = append(merged, e)
		has[e.Name()] = true
	}
	for _, virt := range []string{"app.css", "app.js"} {
		if has[virt] {
			continue
		}
		data, _, err := b.loadVirtual(virt)
		if err != nil {
			return nil, err
		}
		merged = append(merged, bundleFileInfo{name: virt, size: int64(len(data))})
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Name() < merged[j].Name() })
	return merged, nil
}

// bundleFile satisfies fs.File, io.ReadSeeker, and io.ReaderAt so
// http.FileServerFS supports Range requests (206 Partial Content) natively.
type bundleFile struct {
	*bytes.Reader
	info bundleFileInfo
}

var (
	_ fs.File       = (*bundleFile)(nil)
	_ io.ReadSeeker = (*bundleFile)(nil)
	_ io.ReaderAt   = (*bundleFile)(nil)
)

func (f *bundleFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *bundleFile) Close() error               { return nil }

type bundleFileInfo struct {
	name string
	size int64
}

func (fi bundleFileInfo) Name() string               { return fi.name }
func (fi bundleFileInfo) Size() int64                { return fi.size }
func (fi bundleFileInfo) Mode() fs.FileMode          { return 0444 }
func (fi bundleFileInfo) ModTime() time.Time         { return time.Time{} }
func (fi bundleFileInfo) IsDir() bool                { return false }
func (fi bundleFileInfo) Sys() any                   { return nil }
func (fi bundleFileInfo) Type() fs.FileMode          { return 0 }
func (fi bundleFileInfo) Info() (fs.FileInfo, error) { return fi, nil }

type bundleRootDir struct {
	info    fs.FileInfo
	entries []fs.DirEntry
	offset  int
}

var _ fs.ReadDirFile = (*bundleRootDir)(nil)

func (d *bundleRootDir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *bundleRootDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: ".", Err: errors.New("is a directory")}
}
func (d *bundleRootDir) Close() error { return nil }
func (d *bundleRootDir) ReadDir(n int) ([]fs.DirEntry, error) {
	rem := len(d.entries) - d.offset
	if n <= 0 {
		out := make([]fs.DirEntry, rem)
		copy(out, d.entries[d.offset:])
		d.offset = len(d.entries)
		return out, nil
	}
	if rem == 0 {
		return nil, io.EOF
	}
	if n > rem {
		n = rem
	}
	out := make([]fs.DirEntry, n)
	copy(out, d.entries[d.offset:d.offset+n])
	d.offset += n
	return out, nil
}
