package collie

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func writeTestPluginManifest(t *testing.T, collieDir, id, rawJSON string, perm os.FileMode) string {
	t.Helper()
	dir := filepath.Join(collieDir, "plugins", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(rawJSON), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "plugin.json"), perm); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLocalPluginProxyAuthAndRedirect(t *testing.T) {
	t.Parallel()
	s, _, collieDir := newTestPluginServer(t)

	var upstreamHits atomic.Int32
	var seenQuery atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		seenQuery.Store(r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	writeTestPluginManifest(t, collieDir, "dash", `{
		"id": "dash",
		"name": "Local Dash",
		"description": "Local loopback dashboard",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "`+upstream.URL+`"
	}`, 0o644)

	h := s.Routes()

	// 1) Unauthenticated requests (GET /plugins/{id}, GET/POST /plugins/{id}/...) return 401 and never touch upstream.
	for _, tc := range []struct {
		method string
		path   string
		header map[string]string
	}{
		{http.MethodGet, "/plugins/dash", nil},
		{http.MethodGet, "/plugins/dash/", nil},
		{http.MethodGet, "/plugins/dash/api/items", nil},
		{http.MethodPost, "/plugins/dash/api/action", nil},
		{http.MethodGet, "/plugins/dash/", map[string]string{"Authorization": "Bearer wrong-token"}},
		{http.MethodGet, "/plugins/dash/?t=wrong-token", nil},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		for k, v := range tc.header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without valid auth = %d, want 401 (body=%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("X-Collie-Auth") != "required" {
			t.Fatalf("%s %s missing X-Collie-Auth header", tc.method, tc.path)
		}
	}
	if upstreamHits.Load() != 0 {
		t.Fatalf("unauthenticated requests reached upstream %d times", upstreamHits.Load())
	}

	// 2) Authenticated /plugins/{id} returns 302 redirect to /plugins/{id}/ (stripping ?t= auth token, preserving others).
	req := httptest.NewRequest(http.MethodGet, "/plugins/dash?t=test-token&tab=metrics", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("GET /plugins/dash status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "/plugins/dash/?tab=metrics" {
		t.Fatalf("Location = %q, want %q", got, "/plugins/dash/?tab=metrics")
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Fatalf("expected ?t= auth to mint Hub session cookie")
	}

	// 3) Cookie, Bearer token, and ?t= all authenticate /plugins/{id}/... and strip Hub token query params.
	sessionCookie := rec.Result().Cookies()[0]
	for _, tc := range []struct {
		name      string
		path      string
		setupReq  func(*http.Request)
		wantQuery string
	}{
		{
			name: "session cookie",
			path: "/plugins/dash/api/items?page=2",
			setupReq: func(r *http.Request) {
				r.AddCookie(sessionCookie)
			},
			wantQuery: "page=2",
		},
		{
			name: "bearer token",
			path: "/plugins/dash/api/items?page=3",
			setupReq: func(r *http.Request) {
				r.Header.Set("Authorization", "Bearer test-token")
			},
			wantQuery: "page=3",
		},
		{
			name: "query ?t= stripped",
			path: "/plugins/dash/api/items?t=test-token&page=4",
			setupReq: func(r *http.Request) {
			},
			wantQuery: "page=4",
		},
		{
			name: "cookie plus query ?t= still stripped",
			path: "/plugins/dash/api/items?t=test-token&page=5",
			setupReq: func(r *http.Request) {
				r.AddCookie(sessionCookie)
			},
			wantQuery: "page=5",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tc.path, nil)
			tc.setupReq(r)
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, r)
			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
			}
			if gotQ, _ := seenQuery.Load().(string); gotQ != tc.wantQuery {
				t.Fatalf("upstream RawQuery = %q, want %q", gotQ, tc.wantQuery)
			}
		})
	}

	// 4) Paired browser device is allowed; paired computer/node device is denied (401).
	auths := newAuth(nil, "test-token")
	auths.devices[hashToken("browser-dev-tok")] = &Device{ID: "d-phone", Name: "iPhone", Kind: "browser", Hash: hashToken("browser-dev-tok")}
	auths.devices[hashToken("node-dev-tok")] = &Device{ID: "d-node", Name: "Box", Kind: "node", Hash: hashToken("node-dev-tok")}
	s.auths = auths

	bReq := httptest.NewRequest(http.MethodGet, "/plugins/dash/api/items", nil)
	bReq.Header.Set("Authorization", "Bearer browser-dev-tok")
	bRec := httptest.NewRecorder()
	h.ServeHTTP(bRec, bReq)
	if bRec.Code != http.StatusOK {
		t.Fatalf("paired browser token = %d, want 200", bRec.Code)
	}

	nReq := httptest.NewRequest(http.MethodGet, "/plugins/dash/api/items", nil)
	nReq.Header.Set("Authorization", "Bearer node-dev-tok")
	nRec := httptest.NewRecorder()
	h.ServeHTTP(nRec, nReq)
	if nRec.Code != http.StatusUnauthorized {
		t.Fatalf("paired node token = %d, want 401", nRec.Code)
	}

	// 5) Invalid plugin IDs return 404 rather than reflecting into redirects.
	for _, badPath := range []string{"/plugins/UPPER", "/plugins/UPPER/", "/plugins/bad!id/"} {
		badRec := doPluginReq(t, h, http.MethodGet, badPath, nil)
		if badRec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", badPath, badRec.Code)
		}
	}

	// 6) HTML without <head> still injects the prefix shim and rewrites attributes cleanly.
	noHead := string(rewritePluginHTML([]byte(`<html><body><a href="/x">x</a></body></html>`), "/plugins/dash"))
	if !strings.Contains(noHead, `<html><script>(function(){var P="/plugins/dash"`) || !strings.Contains(noHead, `href="/plugins/dash/x"`) {
		t.Fatalf("no-head HTML rewrite failed: %s", noHead)
	}
}

func TestLocalPluginProxyRejectsNonLoopbackAndSSRF(t *testing.T) {
	t.Parallel()
	s, _, collieDir := newTestPluginServer(t)

	writeTestPluginManifest(t, collieDir, "ext-web", `{
		"id": "ext-web",
		"name": "External Dashboard",
		"description": "External HTTPS web_url",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "https://dashboard.example.com/app"
	}`, 0o644)
	writeTestPluginManifest(t, collieDir, "imds-web", `{
		"id": "imds-web",
		"name": "Cloud Metadata",
		"description": "Link-local non-loopback IP",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "http://169.254.169.254/latest/meta-data"
	}`, 0o644)
	writeTestPluginManifest(t, collieDir, "lan-web", `{
		"id": "lan-web",
		"name": "Private LAN",
		"description": "RFC1918 non-loopback IP",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "http://10.0.0.5:8080/"
	}`, 0o644)
	writeTestPluginManifest(t, collieDir, "no-web", `{
		"id": "no-web",
		"name": "No Web",
		"description": "No web_url declared",
		"kind": "service",
		"version": "1.0.0"
	}`, 0o644)
	writeTestPluginManifest(t, collieDir, "unsafe-perm", `{
		"id": "unsafe-perm",
		"name": "Unsafe Perm",
		"description": "World-writable manifest",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "http://127.0.0.1:9999"
	}`, 0o666)

	h := s.Routes()

	for _, tc := range []struct {
		path     string
		wantCode int
	}{
		{"/plugins/ext-web/", http.StatusForbidden},
		{"/plugins/imds-web/", http.StatusForbidden},
		{"/plugins/lan-web/", http.StatusForbidden},
		{"/plugins/unsafe-perm/", http.StatusForbidden},
		{"/plugins/no-web/", http.StatusNotFound},
		{"/plugins/unknown-plugin/", http.StatusNotFound},
	} {
		rec := doPluginReq(t, h, http.MethodGet, tc.path, nil)
		if rec.Code != tc.wantCode {
			t.Fatalf("GET %s = %d, want %d (body=%s)", tc.path, rec.Code, tc.wantCode, rec.Body.String())
		}
	}

	// Direct parseLoopbackPluginWebURL edge cases
	for _, good := range []string{
		"http://127.0.0.1:8080",
		"http://127.0.0.1:8080/panel",
		"https://localhost:8443/ui",
		"http://[::1]:9000/",
		"http://127.0.0.2:7000",
	} {
		if _, ok := parseLoopbackPluginWebURL(good); !ok {
			t.Fatalf("expected loopback URL %q to be accepted", good)
		}
	}
	for _, bad := range []string{
		"",
		"https://example.com",
		"http://0.0.0.0:8080",
		"http://[::]:8080",
		"http://169.254.169.254:80",
		"http://192.168.1.10:8080",
		"http://127.0.0.1.nip.io:8080",
		"http://evil.localhost:8080",
		"http://[::ffff:127.0.0.1]:8080",
		"http://user:pass@127.0.0.1:8080",
		"ftp://127.0.0.1:21",
		"javascript:alert(1)",
	} {
		if _, ok := parseLoopbackPluginWebURL(bad); ok {
			t.Fatalf("expected non-loopback/invalid URL %q to be rejected", bad)
		}
	}

	// Direct DialContext SSRF guard check (blocks non-loopback IPs and non-localhost domains before dialing).
	dialer := &net.Dialer{Timeout: time.Second}
	for _, addr := range []string{
		"8.8.8.8:80",
		"169.254.169.254:80",
		"10.0.0.1:8080",
		"0.0.0.0:8080",
		"example.com:80",
		"[fe80::1%eth0]:80",
	} {
		if conn, err := dialLoopbackOnly(context.Background(), dialer, net.DefaultResolver, "tcp", addr); err == nil {
			_ = conn.Close()
			t.Fatalf("dialLoopbackOnly(%q) succeeded, expected error", addr)
		}
	}
}

func TestLocalPluginProxyHTMLRewriteAndShim(t *testing.T) {
	t.Parallel()
	s, _, collieDir := newTestPluginServer(t)

	rawHTML := `<!doctype html>
<html>
<head data-app="board">
  <meta charset="utf-8">
  <meta name="csrf-token" content="local-csrf-42">
  <link rel="stylesheet" href="/static/app.css">
  <link rel="icon" href='//cdn.example.com/favicon.ico'>
  <script src="/static/app.js"></script>
</head>
<body>
  <a href="/">Home</a>
  <a href="/?tab=2">Tab 2</a>
  <a href="/plugins/board/already">Already Prefixed</a>
  <a href="/plugins/board">Exact Prefix</a>
  <a href="/plugins/board-other/x">Sibling Prefix</a>
  <a href="https://external.example.com/docs">Docs</a>
  <a href="relative/page.html">Relative</a>
  <img src='/assets/logo.png' data-src="/raw-data-attr">
  <form method="POST" action="/api/save"><button formaction="/api/alt">Save</button></form>
  <script>
    const tpl = '<a href="/untouched-in-js">raw</a>';
    fetch('/api/status');
  </script>
</body>
</html>`

	var gotAcceptEncoding atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAcceptEncoding.Store(r.Header.Get("Accept-Encoding"))
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("ETag", `"upstream-etag"`)
			_, _ = w.Write([]byte(rawHTML))
		case "/gzipped":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			_, _ = zw.Write([]byte(`<html><head></head><body><a href="/gz-link">gz</a></body></html>`))
			_ = zw.Close()
			_, _ = w.Write(buf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	writeTestPluginManifest(t, collieDir, "board", `{
		"id": "board",
		"name": "Board",
		"description": "Local SPA dashboard",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "`+upstream.URL+`"
	}`, 0o644)

	h := s.Routes()

	req := httptest.NewRequest(http.MethodGet, "/plugins/board/", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /plugins/board/ = %d, want 200", rec.Code)
	}
	if ae, _ := gotAcceptEncoding.Load().(string); ae != "identity" {
		t.Fatalf("upstream Accept-Encoding = %q, want identity", ae)
	}

	body := rec.Body.String()
	if gotCL := rec.Header().Get("Content-Length"); gotCL != strconv.Itoa(len(body)) {
		t.Fatalf("Content-Length = %q, want %d", gotCL, len(body))
	}
	if rec.Header().Get("ETag") != "" {
		t.Fatalf("expected stale upstream ETag to be cleared after HTML rewrite, got %q", rec.Header().Get("ETag"))
	}

	// Verify attribute rewrites and preserved tags.
	for _, want := range []string{
		`<head data-app="board"><script>(function(){var P="/plugins/board"`,
		`<meta name="csrf-token" content="local-csrf-42">`,
		`href="/plugins/board/static/app.css"`,
		`href='//cdn.example.com/favicon.ico'`,
		`<script src="/plugins/board/static/app.js"></script>`,
		`href="/plugins/board/"`,
		`href="/plugins/board/?tab=2"`,
		`href="/plugins/board/already"`,
		`href="/plugins/board"`,
		`href="/plugins/board/plugins/board-other/x"`,
		`href="https://external.example.com/docs"`,
		`href="relative/page.html"`,
		`src='/plugins/board/assets/logo.png'`,
		`data-src="/raw-data-attr"`,
		`action="/plugins/board/api/save"`,
		`formaction="/plugins/board/api/alt"`,
		`const tpl = '<a href="/untouched-in-js">raw</a>';`,
		`window.fetch`,
		`XMLHttpRequest.prototype.open`,
		`window.EventSource`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rewritten HTML missing %q\n--- body ---\n%s", want, body)
		}
	}
	if strings.Contains(body, `/plugins/board/plugins/board/already`) {
		t.Fatalf("double-prefixed already-prefixed path in HTML")
	}

	// Verify transparent gunzip fallback when upstream still sends Content-Encoding: gzip.
	gzReq := httptest.NewRequest(http.MethodGet, "/plugins/board/gzipped", nil)
	gzReq.Header.Set("Authorization", "Bearer test-token")
	gzRec := httptest.NewRecorder()
	h.ServeHTTP(gzRec, gzReq)
	if gzRec.Code != http.StatusOK {
		t.Fatalf("GET /plugins/board/gzipped = %d, want 200", gzRec.Code)
	}
	if gzRec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("expected Content-Encoding to be cleared after decompression, got %q", gzRec.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(gzRec.Body.String(), `href="/plugins/board/gz-link"`) {
		t.Fatalf("gzipped HTML was not decompressed & rewritten: %s", gzRec.Body.String())
	}

	// Optional runtime JS verification of the injected shim via node when available.
	if nodeBin, err := exec.LookPath("node"); err == nil {
		shim := string(buildPluginProxyShimScript("/plugins/board"))
		jsCode := strings.TrimSuffix(strings.TrimPrefix(shim, "<script>"), "</script>")
		harness := `
const seen = { fetch: [], xhr: [], es: [] };
global.location = { origin: "https://hub.example.com" };
global.window = global;
global.window.fetch = function(input, init) {
  seen.fetch.push(typeof input === "string" ? input : (input instanceof URL ? input.href : input.url));
  return Promise.resolve({ ok: true });
};
global.XMLHttpRequest = function() {};
global.XMLHttpRequest.prototype.open = function(method, url) { seen.xhr.push([method, String(url)]); };
global.EventSource = function(url, cfg) { this.url = String(url); this.cfg = cfg; seen.es.push(String(url)); };
global.EventSource.CONNECTING = 0; global.EventSource.OPEN = 1; global.EventSource.CLOSED = 2;
` + jsCode + `
window.fetch("/api/status");
window.fetch("//cdn.example.com/lib.js");
window.fetch("https://other.example.com/x");
window.fetch("/plugins/board/api/keep");
window.fetch("https://hub.example.com/api/abs");
window.fetch(new URL("/api/urlobj", location.origin));
const x = new XMLHttpRequest();
x.open("POST", "/api/submit", true);
x.open("GET", "//cdn.example.com/raw", true);
const es = new EventSource("/api/events");
if (!(es instanceof EventSource)) throw new Error("EventSource instanceof broken");
console.log(JSON.stringify(seen));
`
		out, err := exec.Command(nodeBin, "-e", harness).CombinedOutput()
		if err != nil {
			t.Fatalf("node shim harness failed: %v\n%s", err, string(out))
		}
		var res struct {
			Fetch []string   `json:"fetch"`
			XHR   [][]string `json:"xhr"`
			ES    []string   `json:"es"`
		}
		if err := json.Unmarshal(bytes.TrimSpace(out), &res); err != nil {
			t.Fatalf("parse node output %q: %v", string(out), err)
		}
		wantFetch := []string{
			"/plugins/board/api/status",
			"//cdn.example.com/lib.js",
			"https://other.example.com/x",
			"/plugins/board/api/keep",
			"https://hub.example.com/plugins/board/api/abs",
			"https://hub.example.com/plugins/board/api/urlobj",
		}
		if strings.Join(res.Fetch, "|") != strings.Join(wantFetch, "|") {
			t.Fatalf("fetch shim got %v, want %v", res.Fetch, wantFetch)
		}
		if len(res.XHR) != 2 || res.XHR[0][1] != "/plugins/board/api/submit" || res.XHR[1][1] != "//cdn.example.com/raw" {
			t.Fatalf("xhr shim got %v", res.XHR)
		}
		if len(res.ES) != 1 || res.ES[0] != "/plugins/board/api/events" {
			t.Fatalf("EventSource shim got %v", res.ES)
		}
	}
}

func TestLocalPluginProxySameOriginPostCredentialStrippingAndCSRF(t *testing.T) {
	t.Parallel()
	s, _, collieDir := newTestPluginServer(t)

	type capturedReq struct {
		Method   string
		Path     string
		Host     string
		Origin   string
		Referer  string
		Auth     string
		Cookie   string
		Prefix   string
		CSRF     string
		BodyText string
	}
	var last capturedReq
	var upstreamHits atomic.Int32

	var upstreamURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		b, _ := io.ReadAll(r.Body)
		last = capturedReq{
			Method:   r.Method,
			Path:     r.URL.Path,
			Host:     r.Host,
			Origin:   r.Header.Get("Origin"),
			Referer:  r.Header.Get("Referer"),
			Auth:     r.Header.Get("Authorization"),
			Cookie:   r.Header.Get("Cookie"),
			Prefix:   r.Header.Get("X-Forwarded-Prefix"),
			CSRF:     r.Header.Get("X-CSRF-Token"),
			BodyText: string(b),
		}
		// Simulate a strict local plugin that enforces loopback Host + Origin + CSRF token.
		u, _ := url.Parse(upstreamURL)
		if r.Host != u.Host {
			http.Error(w, "bad host", http.StatusForbidden)
			return
		}
		if r.Header.Get("Origin") != u.Scheme+"://"+u.Host {
			http.Error(w, "bad origin", http.StatusForbidden)
			return
		}
		if r.Header.Get("X-CSRF-Token") != "csrf-secret-99" {
			http.Error(w, "bad csrf", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"saved":true}`))
	}))
	defer upstream.Close()
	upstreamURL = upstream.URL
	targetURL, _ := url.Parse(upstreamURL)

	writeTestPluginManifest(t, collieDir, "strict-app", `{
		"id": "strict-app",
		"name": "Strict App",
		"description": "Local plugin enforcing loopback Host/Origin and CSRF",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "`+upstreamURL+`"
	}`, 0o644)

	h := s.Routes()
	hubCookieName := s.cookieName()

	// 1) Same-origin POST succeeds; Hub cookie & Authorization are stripped; Host/Origin/Referer/Prefix rewritten.
	req := httptest.NewRequest(http.MethodPost, "http://hub.local:7799/plugins/strict-app/api/save", strings.NewReader(`{"k":"v"}`))
	req.Host = "hub.local:7799"
	req.Header.Set("Authorization", "Bearer test-token")
	req.AddCookie(&http.Cookie{Name: hubCookieName, Value: "test-token"})
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "legacy-hub-tok"})
	req.AddCookie(&http.Cookie{Name: "plugin_pref", Value: "dark"})
	req.Header.Set("Origin", "http://hub.local:7799")
	req.Header.Set("Referer", "http://hub.local:7799/plugins/strict-app/")
	req.Header.Set("X-CSRF-Token", "csrf-secret-99")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("same-origin POST = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if last.Auth != "" {
		t.Fatalf("Hub Authorization leaked to upstream: %q", last.Auth)
	}
	if strings.Contains(last.Cookie, "collie_token") || strings.Contains(last.Cookie, "test-token") {
		t.Fatalf("Hub Cookie leaked to upstream: %q", last.Cookie)
	}
	if last.Cookie != "plugin_pref=dark" {
		t.Fatalf("expected non-Collie plugin cookie preserved, got %q", last.Cookie)
	}
	if last.Host != targetURL.Host {
		t.Fatalf("upstream Host = %q, want %q", last.Host, targetURL.Host)
	}
	if last.Origin != upstreamURL {
		t.Fatalf("upstream Origin = %q, want %q", last.Origin, upstreamURL)
	}
	if last.Referer != upstreamURL+"/" {
		t.Fatalf("upstream Referer = %q, want %q", last.Referer, upstreamURL+"/")
	}
	if last.Prefix != "/plugins/strict-app" {
		t.Fatalf("upstream X-Forwarded-Prefix = %q, want /plugins/strict-app", last.Prefix)
	}
	if last.BodyText != `{"k":"v"}` {
		t.Fatalf("upstream body = %q", last.BodyText)
	}

	// Verify Cookie header is deleted entirely when only Hub cookie was present.
	reqOnlyHubCookie := httptest.NewRequest(http.MethodPost, "http://hub.local:7799/plugins/strict-app/api/save", strings.NewReader(`{}`))
	reqOnlyHubCookie.Host = "hub.local:7799"
	reqOnlyHubCookie.AddCookie(&http.Cookie{Name: hubCookieName, Value: "test-token"})
	reqOnlyHubCookie.Header.Set("Origin", "http://hub.local:7799")
	reqOnlyHubCookie.Header.Set("X-CSRF-Token", "csrf-secret-99")
	recOnly := httptest.NewRecorder()
	h.ServeHTTP(recOnly, reqOnlyHubCookie)
	if recOnly.Code != http.StatusOK {
		t.Fatalf("cookie-only same-origin POST = %d, want 200", recOnly.Code)
	}
	if last.Cookie != "" {
		t.Fatalf("expected empty upstream Cookie when only Hub cookie was sent, got %q", last.Cookie)
	}

	// 2) Cross-origin unsafe requests (POST/PUT/PATCH/DELETE + WebSocket upgrade) must be rejected with 403.
	hitsBefore := upstreamHits.Load()
	for _, tc := range []struct {
		name    string
		method  string
		headers map[string]string
	}{
		{"cross-site Origin POST", http.MethodPost, map[string]string{"Origin": "https://evil.example"}},
		{"null Origin POST", http.MethodPost, map[string]string{"Origin": "null"}},
		{"different port Origin POST", http.MethodPost, map[string]string{"Origin": "http://hub.local:9999"}},
		{"cross-site Referer POST", http.MethodPost, map[string]string{"Referer": "https://evil.example/phish"}},
		{"cross-site Sec-Fetch-Site POST", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site"}},
		{"cross-site PUT", http.MethodPut, map[string]string{"Origin": "https://evil.example"}},
		{"cross-site PATCH", http.MethodPatch, map[string]string{"Origin": "https://evil.example"}},
		{"cross-site DELETE", http.MethodDelete, map[string]string{"Origin": "https://evil.example"}},
		{"cross-site WebSocket upgrade", http.MethodGet, map[string]string{"Upgrade": "websocket", "Origin": "https://evil.example"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "http://hub.local:7799/plugins/strict-app/api/save", strings.NewReader(`{}`))
			r.Host = "hub.local:7799"
			r.AddCookie(&http.Cookie{Name: hubCookieName, Value: "test-token"})
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, r)
			if rr.Code != http.StatusForbidden {
				t.Fatalf("%s = %d, want 403 (body=%s)", tc.name, rr.Code, rr.Body.String())
			}
		})
	}
	if upstreamHits.Load() != hitsBefore {
		t.Fatalf("cross-origin rejected requests reached upstream (%d -> %d)", hitsBefore, upstreamHits.Load())
	}
}

func TestLocalPluginProxyRedirectAndSetCookieRewrite(t *testing.T) {
	t.Parallel()
	s, _, collieDir := newTestPluginServer(t)

	var upstreamURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := url.Parse(upstreamURL)
		switch r.URL.Path {
		case "/r-root":
			http.Redirect(w, r, "/login?next=/home", http.StatusFound)
		case "/r-same-origin":
			http.Redirect(w, r, upstreamURL+"/settings#sec", http.StatusFound)
		case "/r-localhost-alias":
			http.Redirect(w, r, "http://localhost:"+u.Port()+"/alias", http.StatusFound)
		case "/r-already":
			http.Redirect(w, r, "/plugins/redir/done", http.StatusFound)
		case "/r-external":
			http.Redirect(w, r, "https://oauth.example.com/auth", http.StatusFound)
		case "/r-proto-rel":
			w.Header().Set("Location", "//cdn.example.com/file")
			w.WriteHeader(http.StatusFound)
		case "/cookie":
			w.Header().Add("Set-Cookie", "sid=abc123; Path=/; Domain=127.0.0.1; HttpOnly")
			w.Header().Add("Set-Cookie", "sub=xyz; Path=/api; SameSite=Lax")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	upstreamURL = upstream.URL

	writeTestPluginManifest(t, collieDir, "redir", `{
		"id": "redir",
		"name": "Redir Plugin",
		"description": "Tests 3xx Location and Set-Cookie rewriting",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "`+upstreamURL+`"
	}`, 0o644)

	h := s.Routes()

	for _, tc := range []struct {
		path string
		want string
	}{
		{"/plugins/redir/r-root", "/plugins/redir/login?next=/home"},
		{"/plugins/redir/r-same-origin", "/plugins/redir/settings#sec"},
		{"/plugins/redir/r-localhost-alias", "/plugins/redir/alias"},
		{"/plugins/redir/r-already", "/plugins/redir/done"},
		{"/plugins/redir/r-external", "https://oauth.example.com/auth"},
		{"/plugins/redir/r-proto-rel", "//cdn.example.com/file"},
	} {
		rec := doPluginReq(t, h, http.MethodGet, tc.path, nil)
		if rec.Code != http.StatusFound {
			t.Fatalf("GET %s = %d, want 302", tc.path, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != tc.want {
			t.Fatalf("GET %s Location = %q, want %q", tc.path, got, tc.want)
		}
	}

	cRec := doPluginReq(t, h, http.MethodGet, "/plugins/redir/cookie", nil)
	if cRec.Code != http.StatusOK {
		t.Fatalf("GET /plugins/redir/cookie = %d, want 200", cRec.Code)
	}
	scVals := cRec.Header().Values("Set-Cookie")
	if len(scVals) != 2 {
		t.Fatalf("expected 2 Set-Cookie headers, got %v", scVals)
	}
	if !strings.Contains(scVals[0], "Path=/plugins/redir/") || strings.Contains(strings.ToLower(scVals[0]), "domain=") {
		t.Fatalf("unexpected rewritten Set-Cookie[0]: %q", scVals[0])
	}
	if !strings.Contains(scVals[1], "Path=/plugins/redir/api") {
		t.Fatalf("unexpected rewritten Set-Cookie[1]: %q", scVals[1])
	}
}

func TestLocalPluginProxyUpstreamDownCleanError(t *testing.T) {
	t.Parallel()
	s, _, collieDir := newTestPluginServer(t)

	// Bind an ephemeral loopback port and close it immediately to guarantee ECONNREFUSED.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := ln.Addr().String()
	_ = ln.Close()

	writeTestPluginManifest(t, collieDir, "down-svc", `{
		"id": "down-svc",
		"name": "Down Service",
		"description": "Stopped local plugin",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "http://`+deadAddr+`"
	}`, 0o644)

	h := s.Routes()

	// JSON client
	reqJSON := httptest.NewRequest(http.MethodGet, "/plugins/down-svc/api/ping", nil)
	reqJSON.Header.Set("Authorization", "Bearer test-token")
	reqJSON.Header.Set("Accept", "application/json")
	recJSON := httptest.NewRecorder()
	h.ServeHTTP(recJSON, reqJSON)
	if recJSON.Code != http.StatusServiceUnavailable && recJSON.Code != http.StatusBadGateway {
		t.Fatalf("down upstream JSON status = %d, want 502/503", recJSON.Code)
	}
	for _, leak := range []string{deadAddr, "test-token", collieDir, "dial tcp"} {
		if strings.Contains(recJSON.Body.String(), leak) {
			t.Fatalf("JSON error body leaked internal detail %q: %s", leak, recJSON.Body.String())
		}
	}

	// Browser HTML client
	reqHTML := httptest.NewRequest(http.MethodGet, "/plugins/down-svc/", nil)
	reqHTML.Header.Set("Authorization", "Bearer test-token")
	reqHTML.Header.Set("Accept", "text/html,application/xhtml+xml")
	recHTML := httptest.NewRecorder()
	h.ServeHTTP(recHTML, reqHTML)
	if recHTML.Code != http.StatusServiceUnavailable && recHTML.Code != http.StatusBadGateway {
		t.Fatalf("down upstream HTML status = %d, want 502/503", recHTML.Code)
	}
	if !strings.Contains(recHTML.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("expected text/html error page, got %q", recHTML.Header().Get("Content-Type"))
	}
	for _, leak := range []string{deadAddr, "test-token", collieDir, "dial tcp"} {
		if strings.Contains(recHTML.Body.String(), leak) {
			t.Fatalf("HTML error page leaked internal detail %q: %s", leak, recHTML.Body.String())
		}
	}
}

func TestLocalPluginViewWebProxyURLAndFrontendContract(t *testing.T) {
	t.Parallel()
	s, _, collieDir := newTestPluginServer(t)

	writeTestPluginManifest(t, collieDir, "loop-v4", `{
		"id": "loop-v4",
		"name": "Loopback IPv4",
		"description": "127.0.0.1 plugin",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "http://127.0.0.1:9123/panel"
	}`, 0o644)
	writeTestPluginManifest(t, collieDir, "loop-host", `{
		"id": "loop-host",
		"name": "Loopback Hostname",
		"description": "localhost plugin",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "http://localhost:4567"
	}`, 0o644)
	writeTestPluginManifest(t, collieDir, "loop-v6", `{
		"id": "loop-v6",
		"name": "Loopback IPv6",
		"description": "IPv6 loopback plugin",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "http://[::1]:8765/"
	}`, 0o644)
	writeTestPluginManifest(t, collieDir, "ext-only", `{
		"id": "ext-only",
		"name": "External Only",
		"description": "Public HTTPS dashboard",
		"kind": "service",
		"version": "1.0.0",
		"web_url": "https://dashboard.example.com/app"
	}`, 0o644)
	writeTestPluginManifest(t, collieDir, "no-url", `{
		"id": "no-url",
		"name": "No URL",
		"description": "No web_url",
		"kind": "service",
		"version": "1.0.0"
	}`, 0o644)

	h := s.Routes()
	rec := doPluginReq(t, h, http.MethodGet, "/api/super/plugins?refresh=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/super/plugins = %d: %s", rec.Code, rec.Body.String())
	}

	var resp LocalPluginsListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	byID := map[string]LocalPluginView{}
	for _, p := range resp.Plugins {
		byID[p.ID] = p
	}

	wantProxy := map[string]string{
		"loop-v4":   "/plugins/loop-v4/",
		"loop-host": "/plugins/loop-host/",
		"loop-v6":   "/plugins/loop-v6/",
		"ext-only":  "",
		"no-url":    "",
	}
	for id, want := range wantProxy {
		p, ok := byID[id]
		if !ok {
			t.Fatalf("missing plugin %q", id)
		}
		if p.WebProxyURL != want {
			t.Fatalf("plugin %q WebProxyURL = %q, want %q (WebURL=%q)", id, p.WebProxyURL, want, p.WebURL)
		}
	}
	// Original web_url must remain preserved for CLI/diagnostics.
	if byID["loop-v4"].WebURL != "http://127.0.0.1:9123/panel" {
		t.Fatalf("loop-v4 WebURL changed: %q", byID["loop-v4"].WebURL)
	}
	// Non-loopback and no-url JSON must omit "web_proxy_url".
	for _, id := range []string{"ext-only", "no-url"} {
		b, _ := json.Marshal(byID[id])
		if strings.Contains(string(b), `"web_proxy_url"`) {
			t.Fatalf("plugin %q JSON must omit empty web_proxy_url, got %s", id, string(b))
		}
	}

	// Frontend sync contract for web/app.js and docs/demo/app.js.
	root := filepath.Join("..", "..")
	for _, rel := range []string{"web/app.js", "docs/demo/app.js"} {
		b, err := readWebBundleFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := string(b)
		for _, want := range []string{
			`function parseSafePluginProxyUrl(rawUrl)`,
			`function pluginOpenWebHref(p)`,
			`parseSafePluginProxyUrl(p.web_proxy_url)`,
			`const webHref = pluginOpenWebHref(p);`,
		} {
			if !strings.Contains(src, want) {
				t.Errorf("%s missing %q", rel, want)
			}
		}
	}
}

func TestLocalPluginProxyEndToEndLoopbackDashboard(t *testing.T) {
	t.Parallel()
	s, _, collieDir := newTestPluginServer(t)

	// Start a realistic local plugin dashboard with HTML, root-relative CSS/API,
	// SSE stream, 302 redirect, and strict loopback Host/Origin + CSRF POST handler.
	var pluginURL string
	pluginSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := url.Parse(pluginURL)
		switch r.URL.Path {
		case "/panel":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><html><head><meta name="csrf-token" content="tok-e2e"><link rel="stylesheet" href="/app.css"></head><body><h1>OK</h1></body></html>`)
		case "/app.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = io.WriteString(w, `body{color:#111}`)
		case "/api/action":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			if r.Host != u.Host || r.Header.Get("Origin") != pluginURL || r.Header.Get("X-CSRF-Token") != "tok-e2e" {
				http.Error(w, "csrf/origin failed", http.StatusForbidden)
				return
			}
			if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
				http.Error(w, "hub credential leaked", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"done":true,"prefix":"`+r.Header.Get("X-Forwarded-Prefix")+`"}`)
		case "/api/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "event: ping\ndata: ok\n\n")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer pluginSrv.Close()
	pluginURL = pluginSrv.URL

	// Use dynamic status_cmd override to supply the loopback web_url with subpath /panel.
	dir := writeTestPluginManifest(t, collieDir, "e2e-dash", `{
		"id": "e2e-dash",
		"name": "E2E Dash",
		"description": "Dynamic status_cmd loopback web UI",
		"kind": "service",
		"version": "1.0.0",
		"status_cmd": ["${PLUGIN_DIR}/status.sh"]
	}`, 0o644)
	writeTestExecutable(t, filepath.Join(dir, "status.sh"),
		"#!/bin/sh\nprintf '{\"state\":\"running\",\"web_url\":\""+pluginURL+"/panel\"}\\n'\nexit 0\n")

	// Start real Collie Hub HTTP server.
	hubSrv := httptest.NewServer(s.Routes())
	defer hubSrv.Close()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}

	// 1) Unauthenticated browser gets 401 on /plugins/e2e-dash/.
	unauthResp, err := client.Get(hubSrv.URL + "/plugins/e2e-dash/")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthed GET = %d, want 401", unauthResp.StatusCode)
	}

	// 2) Login via /api/login (mints Hub session cookie into jar).
	loginResp, err := client.Post(hubSrv.URL+"/api/login", "application/json", strings.NewReader(`{"token":"test-token"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/login = %d, want 200", loginResp.StatusCode)
	}

	// 3) List plugins and verify web_proxy_url is exposed from dynamic status_cmd web_url.
	listResp, err := client.Get(hubSrv.URL + "/api/super/plugins?refresh=1")
	if err != nil {
		t.Fatal(err)
	}
	var plgList LocalPluginsListResponse
	if err := json.NewDecoder(listResp.Body).Decode(&plgList); err != nil {
		t.Fatal(err)
	}
	_ = listResp.Body.Close()
	if len(plgList.Plugins) != 1 || plgList.Plugins[0].WebProxyURL != "/plugins/e2e-dash/" {
		t.Fatalf("unexpected plugin list: %+v", plgList.Plugins)
	}

	// 4) Open /plugins/e2e-dash (follows 302 -> /plugins/e2e-dash/ -> proxies /panel and rewrites HTML).
	pageResp, err := client.Get(hubSrv.URL + "/plugins/e2e-dash")
	if err != nil {
		t.Fatal(err)
	}
	pageBytes, _ := io.ReadAll(pageResp.Body)
	_ = pageResp.Body.Close()
	if pageResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /plugins/e2e-dash = %d: %s", pageResp.StatusCode, string(pageBytes))
	}
	pageHTML := string(pageBytes)
	if !strings.Contains(pageHTML, `href="/plugins/e2e-dash/app.css"`) || !strings.Contains(pageHTML, `content="tok-e2e"`) {
		t.Fatalf("unexpected E2E HTML: %s", pageHTML)
	}

	// 5) Fetch rewritten stylesheet asset.
	cssResp, err := client.Get(hubSrv.URL + "/plugins/e2e-dash/app.css")
	if err != nil {
		t.Fatal(err)
	}
	cssBytes, _ := io.ReadAll(cssResp.Body)
	_ = cssResp.Body.Close()
	if cssResp.StatusCode != http.StatusOK || string(cssBytes) != "body{color:#111}" {
		t.Fatalf("GET app.css = %d %q", cssResp.StatusCode, string(cssBytes))
	}

	// 6) Send same-origin POST action through Hub proxy.
	postReq, err := http.NewRequest(http.MethodPost, hubSrv.URL+"/plugins/e2e-dash/api/action", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	postReq.Header.Set("Origin", hubSrv.URL)
	postReq.Header.Set("Referer", hubSrv.URL+"/plugins/e2e-dash/")
	postReq.Header.Set("X-CSRF-Token", "tok-e2e")
	postResp, err := client.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	postBytes, _ := io.ReadAll(postResp.Body)
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /plugins/e2e-dash/api/action = %d: %s", postResp.StatusCode, string(postBytes))
	}
	if !strings.Contains(string(postBytes), `"prefix":"/plugins/e2e-dash"`) {
		t.Fatalf("unexpected POST response: %s", string(postBytes))
	}

	// 7) Consume SSE event stream through Hub proxy.
	sseResp, err := client.Get(hubSrv.URL + "/plugins/e2e-dash/api/events")
	if err != nil {
		t.Fatal(err)
	}
	sseBytes, _ := io.ReadAll(sseResp.Body)
	_ = sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK || !strings.Contains(string(sseBytes), "data: ok") {
		t.Fatalf("SSE response = %d %q", sseResp.StatusCode, string(sseBytes))
	}
}
