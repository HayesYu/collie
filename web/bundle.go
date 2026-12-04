package web

import (
	"bytes"
	"embed"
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
	"js/13-worker-timeline.js",
	"js/14-files-lightbox.js",
	"js/15-drawer-shell-sidebar-dock.js",
	"js/16-notebook.js",
	"js/17-thread-drawer.js",
	"js/18-worker-drawer.js",
	"js/19-markdown-visuals.js",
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

// AssembleAppJS concatenates AppJSFiles from fsys inside AppJSHeader/AppJSFooter.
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
	b, err := FS.ReadFile("app.js")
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

// BundleFS wraps an embedded web filesystem and exposes virtual app.js and
// app.css files assembled lazily in memory from web/js/*.js and web/css/*.css.
type BundleFS struct {
	raw embed.FS

	jsOnce  sync.Once
	jsBytes []byte
	jsErr   error

	cssOnce  sync.Once
	cssBytes []byte
	cssErr   error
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

func (b *BundleFS) loadVirtual(name string) ([]byte, bool, error) {
	switch name {
	case "app.js":
		b.jsOnce.Do(func() {
			b.jsBytes, b.jsErr = AssembleAppJS(b.raw)
		})
		return b.jsBytes, true, b.jsErr
	case "app.css":
		b.cssOnce.Do(func() {
			b.cssBytes, b.cssErr = AssembleAppCSS(b.raw)
		})
		return b.cssBytes, true, b.cssErr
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
