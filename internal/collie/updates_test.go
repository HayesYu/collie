package collie

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func saveUpdateHooks(t *testing.T) {
	t.Helper()
	origVer := version
	origURL := releaseRepoURL
	origExe := executablePath
	origExec := execUpdated
	origTimeout := selfUpdateTimeout
	origFwdTimeout := selfUpdateForwardTimeout
	origRelayTimeout := selfUpdateRelayTimeout
	origHubIdleWait := hubUpdateIdleWait
	origHubDreamWait := hubUpdateDreamWait
	origHubIdlePoll := hubUpdateIdlePoll
	origPendingPoll := pendingUpdatePollInterval
	origManualErrTTL := manualUpdateErrTTL
	origAutoInterval := autoUpdateCheckInterval
	origAutoRetryBase := autoUpdateRetryBase
	origAutoRetryMax := autoUpdateRetryMax
	origAutoMaxFail := autoUpdateMaxFailures
	origMaxRelaySize := maxRelayBinarySize
	origRelayTTL := relayCacheTTL
	origRelayMax := relayCacheMaxEntries
	origMaxAttempts := updateMaxAttempts
	origRetryDelay := updateRetryBaseDelay
	origDialTimeout := updateDialTimeout
	origTLSTimeout := updateTLSTimeout
	origHeaderTimeout := updateHeaderTimeout
	origIdleTimeout := updateIdleReadTimeout
	origTagTimeout := updateTagAttemptTimeout
	origFileTimeout := updateFileAttemptTimeout
	origBinTimeout := updateBinAttemptTimeout
	origBgCooldown := latestBackgroundCooldown
	origRefreshCooldown := latestRefreshCooldown
	origForceCooldown := latestForceCooldown
	origRefreshWaitTimeout := latestRefreshWaitTimeout
	origCheckTimeout := latestCheckTimeout
	origProxy := updateProxyFunc
	origDial := updateDialContext
	origGOOS := updateGOOS
	origCodeSignRun := codesignRunCmd
	origCodeSignTimeout := darwinCodeSignTimeout

	latestRel.Lock()
	origLatestTag, origLatestChecked, origLatestErr, origLatestBusy, origLatestDone := latestRel.tag, latestRel.checked, latestRel.lastErr, latestRel.busy, latestRel.done
	latestRel.Unlock()
	resetRelayCache()

	// Tests should run fast and deterministically without inheriting host proxies.
	updateRetryBaseDelay = 5 * time.Millisecond
	updateProxyFunc = func(*http.Request) (*url.URL, error) { return nil, nil }

	t.Cleanup(func() {
		version = origVer
		releaseRepoURL = origURL
		executablePath = origExe
		execUpdated = origExec
		selfUpdateTimeout = origTimeout
		selfUpdateForwardTimeout = origFwdTimeout
		selfUpdateRelayTimeout = origRelayTimeout
		hubUpdateIdleWait = origHubIdleWait
		hubUpdateDreamWait = origHubDreamWait
		hubUpdateIdlePoll = origHubIdlePoll
		pendingUpdatePollInterval = origPendingPoll
		manualUpdateErrTTL = origManualErrTTL
		autoUpdateCheckInterval = origAutoInterval
		autoUpdateRetryBase = origAutoRetryBase
		autoUpdateRetryMax = origAutoRetryMax
		autoUpdateMaxFailures = origAutoMaxFail
		maxRelayBinarySize = origMaxRelaySize
		relayCacheTTL = origRelayTTL
		relayCacheMaxEntries = origRelayMax
		updateMaxAttempts = origMaxAttempts
		updateRetryBaseDelay = origRetryDelay
		updateDialTimeout = origDialTimeout
		updateTLSTimeout = origTLSTimeout
		updateHeaderTimeout = origHeaderTimeout
		updateIdleReadTimeout = origIdleTimeout
		updateTagAttemptTimeout = origTagTimeout
		updateFileAttemptTimeout = origFileTimeout
		updateBinAttemptTimeout = origBinTimeout
		latestBackgroundCooldown = origBgCooldown
		latestRefreshCooldown = origRefreshCooldown
		latestForceCooldown = origForceCooldown
		latestRefreshWaitTimeout = origRefreshWaitTimeout
		latestCheckTimeout = origCheckTimeout
		updateProxyFunc = origProxy
		updateDialContext = origDial
		updateGOOS = origGOOS
		codesignRunCmd = origCodeSignRun
		darwinCodeSignTimeout = origCodeSignTimeout
		latestRel.Lock()
		latestRel.tag, latestRel.checked, latestRel.lastErr, latestRel.busy, latestRel.done = origLatestTag, origLatestChecked, origLatestErr, origLatestBusy, origLatestDone
		latestRel.Unlock()
		resetRelayCache()
		if !selfUpdateMu.TryLock() {
			selfUpdateMu.Unlock()
		} else {
			selfUpdateMu.Unlock()
		}
	})
}

func TestOutdated(t *testing.T) {
	for _, c := range []struct {
		have, latest string
		want         bool
	}{
		{"v0.2.4", "v0.2.5", true},
		{"v0.2.10", "v0.2.9", false},
		{"v0.3.0", "v0.2.9", false},
		{"v1.0.0", "v1.0.0", false},
		{"dev", "v0.2.5", false},
		{"", "v0.2.5", false},
		{"v0.2.4", "", false},
	} {
		if got := outdated(c.have, c.latest); got != c.want {
			t.Errorf("outdated(%q, %q) = %v", c.have, c.latest, got)
		}
	}
}

func TestSelfUpdateConcurrencyMutexAndTempCleanup(t *testing.T) {
	saveUpdateHooks(t)

	dir := t.TempDir()
	exe := filepath.Join(dir, "collie")
	oldScript := "#!/bin/sh\necho collie v0.2.41\n"
	if err := os.WriteFile(exe, []byte(oldScript), 0o755); err != nil {
		t.Fatal(err)
	}

	newTag := "v0.2.42"
	newScript := "#!/bin/sh\necho collie " + newTag + "\n"
	sum := sha256.Sum256([]byte(newScript))
	goodSum := hex.EncodeToString(sum[:])
	asset := "collie-" + runtime.GOOS + "-" + runtime.GOARCH

	var serveBadChecksum atomic.Bool
	inDownload := make(chan struct{})
	var signalOnce sync.Once
	releaseDownload := make(chan struct{})

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			w.Header().Set("Location", ts.URL+"/releases/tag/"+newTag)
			w.WriteHeader(http.StatusFound)
		case "/releases/download/" + newTag + "/checksums.txt":
			cs := goodSum
			if serveBadChecksum.Load() {
				cs = strings.Repeat("0", 64)
			}
			fmt.Fprintf(w, "%s  %s\n", cs, asset)
		case "/releases/download/" + newTag + "/" + asset:
			signalOnce.Do(func() { close(inDownload) })
			<-releaseDownload
			w.Write([]byte(newScript))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	restarted := make(chan string, 1)
	version = "v0.2.41"
	releaseRepoURL = ts.URL
	executablePath = func() (string, error) { return exe, nil }
	execUpdated = func(p string) {
		restarted <- p
	}

	srv := &Server{}

	// 1) Failed update (bad checksum) cleans up .collie.new.* and unlocks selfUpdateMu.
	serveBadChecksum.Store(true)
	close(releaseDownload)
	recFail := httptest.NewRecorder()
	srv.selfUpdate(recFail, httptest.NewRequest("POST", "/api/update", nil))
	if recFail.Code != 502 {
		t.Fatalf("bad checksum status = %d, want 502: %s", recFail.Code, recFail.Body.String())
	}
	if !strings.Contains(recFail.Body.String(), "校验失败") {
		t.Fatalf("expected clear checksum error message, got %s", recFail.Body.String())
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*")); len(leftovers) != 0 {
		t.Fatalf("temp files left after failed update: %v", leftovers)
	}
	gotOld, _ := os.ReadFile(exe)
	if string(gotOld) != oldScript {
		t.Fatalf("exe modified on failed update: %q", string(gotOld))
	}

	// 2) Concurrent calls: first blocks mid-download; parallel callers get 409 "升级已在进行中"
	// without racing or deleting the first caller's temp file.
	serveBadChecksum.Store(false)
	inDownload = make(chan struct{})
	signalOnce = sync.Once{}
	releaseDownload = make(chan struct{})

	var wg sync.WaitGroup
	recPrimary := httptest.NewRecorder()
	wg.Add(1)
	go func() {
		defer wg.Done()
		srv.selfUpdate(recPrimary, httptest.NewRequest("POST", "/api/update", nil))
	}()

	<-inDownload

	const contenders = 4
	contenderCodes := make([]int, contenders)
	contenderBodies := make([]string, contenders)
	var cwg sync.WaitGroup
	for i := range contenders {
		cwg.Add(1)
		go func(idx int) {
			defer cwg.Done()
			rec := httptest.NewRecorder()
			srv.selfUpdate(rec, httptest.NewRequest("POST", "/api/update", nil))
			contenderCodes[idx] = rec.Code
			contenderBodies[idx] = rec.Body.String()
		}(i)
	}
	cwg.Wait()

	for i := range contenders {
		if contenderCodes[i] != 409 || !strings.Contains(contenderBodies[i], "升级已在进行中") {
			t.Fatalf("contender %d: status=%d body=%s, want 409 with 升级已在进行中", i, contenderCodes[i], contenderBodies[i])
		}
	}

	// Release primary download; it must finish cleanly, atomically replace exe, and leave 0 temp files.
	close(releaseDownload)
	wg.Wait()

	if recPrimary.Code != 200 {
		t.Fatalf("primary update status = %d: %s", recPrimary.Code, recPrimary.Body.String())
	}
	var res map[string]any
	if err := json.Unmarshal(recPrimary.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res["ok"] != true || res["from"] != "v0.2.41" || res["version"] != newTag {
		t.Fatalf("unexpected update response: %+v", res)
	}
	if gotExe := <-restarted; gotExe != exe {
		t.Fatalf("execUpdated path = %q, want %q", gotExe, exe)
	}
	// While restarting is held (before syscall.Exec replaces process), duplicate calls still get 409.
	recDuringRestart := httptest.NewRecorder()
	srv.selfUpdate(recDuringRestart, httptest.NewRequest("POST", "/api/update", nil))
	if recDuringRestart.Code != 409 {
		t.Fatalf("call during restart window = %d, want 409", recDuringRestart.Code)
	}
	selfUpdateMu.Unlock()

	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*")); len(leftovers) != 0 {
		t.Fatalf("temp files left after successful update: %v", leftovers)
	}
	if _, err := os.Stat(exe + ".new"); !os.IsNotExist(err) {
		t.Fatalf("legacy fixed exe+.new should never be created: %v", err)
	}
	gotNew, err := os.ReadFile(exe)
	if err != nil || string(gotNew) != newScript {
		t.Fatalf("updated binary content = %q, err = %v", string(gotNew), err)
	}
	fi, err := os.Stat(exe)
	if err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("updated binary mode = %v, want executable", fi.Mode())
	}
}

func TestFetchLatestTagRetryAndIPv4Fallback(t *testing.T) {
	t.Run("retries transient 5xx without forcing ipv4", func(t *testing.T) {
		saveUpdateHooks(t)
		var hits atomic.Int32
		var mu sync.Mutex
		var networks []string
		realDial := (&net.Dialer{Timeout: 5 * time.Second}).DialContext
		updateDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			mu.Lock()
			networks = append(networks, network)
			mu.Unlock()
			return realDial(ctx, network, addr)
		}

		var ts *httptest.Server
		ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := hits.Add(1)
			if n < 3 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Header().Set("Location", ts.URL+"/releases/tag/v0.2.57")
			w.WriteHeader(http.StatusFound)
		}))
		defer ts.Close()
		releaseRepoURL = ts.URL

		tag, usedIPv4, err := fetchLatestTagErr(context.Background())
		if err != nil {
			t.Fatalf("fetchLatestTagErr failed: %v", err)
		}
		if tag != "v0.2.57" || usedIPv4 {
			t.Fatalf("got tag=%q usedIPv4=%v, want v0.2.57 false", tag, usedIPv4)
		}
		if hits.Load() != 3 {
			t.Fatalf("hits = %d, want 3", hits.Load())
		}
		for _, netw := range networks {
			if netw == "tcp4" {
				t.Fatalf("5xx should not force tcp4, got dial networks %v", networks)
			}
		}
	})

	t.Run("falls back to tcp4 on direct connection reset", func(t *testing.T) {
		saveUpdateHooks(t)
		var mu sync.Mutex
		var networks []string
		realDial := (&net.Dialer{Timeout: 5 * time.Second}).DialContext
		updateDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			mu.Lock()
			networks = append(networks, network)
			n := len(networks)
			mu.Unlock()
			if n == 1 {
				return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNRESET}
			}
			return realDial(ctx, network, addr)
		}

		var ts *httptest.Server
		ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", ts.URL+"/releases/tag/v0.2.58")
			w.WriteHeader(http.StatusFound)
		}))
		defer ts.Close()
		releaseRepoURL = ts.URL

		tag, usedIPv4, err := fetchLatestTagErr(context.Background())
		if err != nil {
			t.Fatalf("fetchLatestTagErr failed: %v", err)
		}
		if tag != "v0.2.58" || !usedIPv4 {
			t.Fatalf("got tag=%q usedIPv4=%v, want v0.2.58 true", tag, usedIPv4)
		}
		if len(networks) != 2 || networks[0] != "tcp" || networks[1] != "tcp4" {
			t.Fatalf("dial networks = %v, want [tcp tcp4]", networks)
		}
	})

	t.Run("keeps standard dial when proxy is configured", func(t *testing.T) {
		saveUpdateHooks(t)
		var ts *httptest.Server
		ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "https://github.com/lihuanyu0w0/collie/releases/tag/v0.2.59")
			w.WriteHeader(http.StatusFound)
		}))
		defer ts.Close()
		proxyURL, err := url.Parse(ts.URL)
		if err != nil {
			t.Fatal(err)
		}
		updateProxyFunc = func(*http.Request) (*url.URL, error) { return proxyURL, nil }
		releaseRepoURL = "http://example.invalid/repo"

		var mu sync.Mutex
		var networks []string
		realDial := (&net.Dialer{Timeout: 5 * time.Second}).DialContext
		updateDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			mu.Lock()
			networks = append(networks, network)
			n := len(networks)
			mu.Unlock()
			if n == 1 {
				return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ETIMEDOUT}
			}
			return realDial(ctx, network, addr)
		}

		tag, usedIPv4, err := fetchLatestTagErr(context.Background())
		if err != nil {
			t.Fatalf("fetchLatestTagErr via proxy failed: %v", err)
		}
		if tag != "v0.2.59" || usedIPv4 {
			t.Fatalf("got tag=%q usedIPv4=%v, want v0.2.59 false", tag, usedIPv4)
		}
		if len(networks) != 2 || networks[0] != "tcp" || networks[1] != "tcp" {
			t.Fatalf("proxied dial networks = %v, want [tcp tcp]", networks)
		}
	})

	t.Run("does not retry 404", func(t *testing.T) {
		saveUpdateHooks(t)
		var hits atomic.Int32
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			http.NotFound(w, r)
		}))
		defer ts.Close()
		releaseRepoURL = ts.URL

		_, _, err := fetchLatestTagErr(context.Background())
		if err == nil {
			t.Fatal("expected error on 404")
		}
		if hits.Load() != 1 {
			t.Fatalf("hits = %d, want 1 (no retry on 404)", hits.Load())
		}
		if msg := formatUpdateError(err); !strings.Contains(msg, "HTTP 404") {
			t.Fatalf("formatUpdateError = %q, want HTTP 404 hint", msg)
		}
	})
}

func TestDownloadReleaseRetryEOFIdleTimeoutAndPermissions(t *testing.T) {
	t.Run("retries checksum 503 and truncated binary EOF then succeeds", func(t *testing.T) {
		saveUpdateHooks(t)
		dir := t.TempDir()
		exe := filepath.Join(dir, "collie")
		if err := os.WriteFile(exe, []byte("#!/bin/sh\necho collie v0.2.55\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		tag := "v0.2.57"
		newScript := "#!/bin/sh\necho collie " + tag + "\n"
		sum := sha256.Sum256([]byte(newScript))
		goodSum := hex.EncodeToString(sum[:])
		asset := "collie-" + runtime.GOOS + "-" + runtime.GOARCH

		var csHits, binHits atomic.Int32
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/releases/download/" + tag + "/checksums.txt":
				if csHits.Add(1) == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				fmt.Fprintf(w, "%s  %s\n", goodSum, asset)
			case "/releases/download/" + tag + "/" + asset:
				if binHits.Add(1) == 1 {
					// Advertise full length but abruptly close connection after partial bytes.
					w.Header().Set("Content-Length", fmt.Sprintf("%d", len(newScript)+100))
					w.WriteHeader(http.StatusOK)
					w.Write([]byte(newScript[:8]))
					if f, ok := w.(http.Flusher); ok {
						f.Flush()
					}
					if hj, ok := w.(http.Hijacker); ok {
						if conn, _, err := hj.Hijack(); err == nil {
							conn.Close()
						}
					}
					return
				}
				w.Write([]byte(newScript))
			default:
				http.NotFound(w, r)
			}
		}))
		defer ts.Close()
		releaseRepoURL = ts.URL

		if err := downloadRelease(context.Background(), tag, exe); err != nil {
			t.Fatalf("downloadRelease failed: %v", err)
		}
		if csHits.Load() != 2 || binHits.Load() != 2 {
			t.Fatalf("hits cs=%d bin=%d, want 2 and 2", csHits.Load(), binHits.Load())
		}
		if leftovers, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*")); len(leftovers) != 0 {
			t.Fatalf("leftover temp files: %v", leftovers)
		}
		got, err := os.ReadFile(exe)
		if err != nil || string(got) != newScript {
			t.Fatalf("exe content = %q err=%v", string(got), err)
		}
	})

	t.Run("aborts stalled body via idle timeout and recovers on tcp4", func(t *testing.T) {
		saveUpdateHooks(t)
		updateIdleReadTimeout = 80 * time.Millisecond

		dir := t.TempDir()
		exe := filepath.Join(dir, "collie")
		if err := os.WriteFile(exe, []byte("#!/bin/sh\necho collie v0.2.55\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		tag := "v0.2.58"
		newScript := "#!/bin/sh\necho collie " + tag + "\n"
		sum := sha256.Sum256([]byte(newScript))
		goodSum := hex.EncodeToString(sum[:])
		asset := "collie-" + runtime.GOOS + "-" + runtime.GOARCH

		var mu sync.Mutex
		var binNetworks []string
		realDial := (&net.Dialer{Timeout: 5 * time.Second}).DialContext
		var inBin atomic.Bool
		updateDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if inBin.Load() {
				mu.Lock()
				binNetworks = append(binNetworks, network)
				mu.Unlock()
			}
			return realDial(ctx, network, addr)
		}

		var binHits atomic.Int32
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/releases/download/" + tag + "/checksums.txt":
				fmt.Fprintf(w, "%s  %s\n", goodSum, asset)
				inBin.Store(true)
			case "/releases/download/" + tag + "/" + asset:
				if binHits.Add(1) == 1 {
					w.Header().Set("Content-Length", fmt.Sprintf("%d", len(newScript)))
					w.WriteHeader(http.StatusOK)
					w.Write([]byte(newScript[:4]))
					if f, ok := w.(http.Flusher); ok {
						f.Flush()
					}
					select {
					case <-r.Context().Done():
					case <-time.After(2 * time.Second):
					}
					return
				}
				w.Write([]byte(newScript))
			default:
				http.NotFound(w, r)
			}
		}))
		defer ts.Close()
		releaseRepoURL = ts.URL

		if err := downloadRelease(context.Background(), tag, exe); err != nil {
			t.Fatalf("downloadRelease after idle stall failed: %v", err)
		}
		if binHits.Load() != 2 {
			t.Fatalf("binHits = %d, want 2", binHits.Load())
		}
		mu.Lock()
		gotNets := append([]string(nil), binNetworks...)
		mu.Unlock()
		if len(gotNets) < 2 || gotNets[0] != "tcp" || gotNets[1] != "tcp4" {
			t.Fatalf("binary dial networks = %v, want [tcp tcp4]", gotNets)
		}
	})

	t.Run("fails fast on unwritable directory with clear permission message", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores chmod 0500")
		}
		saveUpdateHooks(t)
		dir := t.TempDir()
		exe := filepath.Join(dir, "collie")
		if err := os.WriteFile(exe, []byte("#!/bin/sh\necho collie v0.2.55\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

		var hits atomic.Int32
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			http.NotFound(w, r)
		}))
		defer ts.Close()
		releaseRepoURL = ts.URL

		err := downloadRelease(context.Background(), "v0.2.57", exe)
		if err == nil {
			t.Fatal("expected permission error")
		}
		if hits.Load() != 0 {
			t.Fatalf("expected 0 HTTP requests for unwritable dir, got %d", hits.Load())
		}
		msg := formatUpdateError(err)
		if !strings.Contains(msg, "无写权限") {
			t.Fatalf("formatUpdateError = %q, want 无写权限", msg)
		}
	})
}

func TestSelfUpdateContextShieldAndLogs(t *testing.T) {
	saveUpdateHooks(t)

	dir := t.TempDir()
	exe := filepath.Join(dir, "collie")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho collie v0.2.55\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	tag := "v0.2.57"
	newScript := "#!/bin/sh\necho collie " + tag + "\n"
	sum := sha256.Sum256([]byte(newScript))
	goodSum := hex.EncodeToString(sum[:])
	asset := "collie-" + runtime.GOOS + "-" + runtime.GOARCH

	inBin := make(chan struct{})
	releaseBin := make(chan struct{})
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			w.Header().Set("Location", ts.URL+"/releases/tag/"+tag)
			w.WriteHeader(http.StatusFound)
		case "/releases/download/" + tag + "/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", goodSum, asset)
		case "/releases/download/" + tag + "/" + asset:
			close(inBin)
			<-releaseBin
			w.Write([]byte(newScript))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	restarted := make(chan string, 1)
	version = "v0.2.55"
	releaseRepoURL = ts.URL
	executablePath = func() (string, error) { return exe, nil }
	execUpdated = func(p string) { restarted <- p }

	// 1) Request context canceled mid-download must NOT abort downloadRelease.
	reqCtx, cancelReq := context.WithCancel(context.Background())
	req := httptest.NewRequest("POST", "/api/update", nil).WithContext(reqCtx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	srv := &Server{}
	go func() {
		defer close(done)
		srv.selfUpdate(rec, req)
	}()

	<-inBin
	cancelReq()
	close(releaseBin)
	<-done

	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := <-restarted; got != exe {
		t.Fatalf("restarted = %q, want %q", got, exe)
	}
	selfUpdateMu.Unlock()

	if !strings.Contains(logBuf.String(), "self-update start") || !strings.Contains(logBuf.String(), "updated v0.2.55 → "+tag) {
		t.Fatalf("expected start and success log lines, got:\n%s", logBuf.String())
	}

	// 2) Failure logs must record stage/reason and sanitize credentials.
	logBuf.Reset()
	badProxy, _ := url.Parse("http://alice:supersecret@127.0.0.1:1")
	updateProxyFunc = func(*http.Request) (*url.URL, error) { return badProxy, nil }
	updateDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, errors.New("proxyconnect tcp: http://alice:supersecret@127.0.0.1:1: connection refused")
	}
	recFail := httptest.NewRecorder()
	srv.selfUpdate(recFail, httptest.NewRequest("POST", "/api/update", nil))
	if recFail.Code != 502 {
		t.Fatalf("proxy failure status = %d, want 502", recFail.Code)
	}
	if !strings.Contains(recFail.Body.String(), "代理") {
		t.Fatalf("expected proxy error in response, got %s", recFail.Body.String())
	}
	if strings.Contains(recFail.Body.String(), "supersecret") || strings.Contains(logBuf.String(), "supersecret") {
		t.Fatalf("proxy credentials leaked! resp=%s log=%s", recFail.Body.String(), logBuf.String())
	}
	if !strings.Contains(logBuf.String(), "self-update failed") {
		t.Fatalf("expected failure log entry, got:\n%s", logBuf.String())
	}
}

type updateRoundTripFunc func(*http.Request) (*http.Response, error)

func (f updateRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestForwardUpdateErrorPropagationAndTimeout(t *testing.T) {
	saveUpdateHooks(t)

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	h := newHerdr("/nonexistent.sock", "hubbox", t.TempDir())
	srv := &Server{herdr: h}
	handler := srv.routed(srv.selfUpdate)

	// 1) Offline node returns 503 JSON and logs failure.
	recOff := httptest.NewRecorder()
	handler.ServeHTTP(recOff, httptest.NewRequest("POST", "/api/update?machine=ghost", nil))
	if recOff.Code != 503 || !strings.Contains(recOff.Body.String(), "不在线") {
		t.Fatalf("offline node: status=%d body=%s", recOff.Code, recOff.Body.String())
	}
	if !strings.Contains(logBuf.String(), "remote-update failed (machine=ghost") {
		t.Fatalf("missing offline remote-update log: %s", logBuf.String())
	}

	// 2) Remote node returns 502 JSON error: hub preserves real message and logs it.
	logBuf.Reset()
	h.attach(&Machine{
		ID: "mac", Name: "mac", Online: true,
		client: &http.Client{Transport: updateRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `{"error":"更新失败：连接 GitHub 超时（已自动重试并尝试 IPv4）"}`
			return &http.Response{
				StatusCode: 502,
				Status:     "502 Bad Gateway",
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		})},
	})
	recErr := httptest.NewRecorder()
	handler.ServeHTTP(recErr, httptest.NewRequest("POST", "/api/update?machine=mac", nil))
	if recErr.Code != 502 || !strings.Contains(recErr.Body.String(), "已自动重试并尝试 IPv4") {
		t.Fatalf("remote JSON error: status=%d body=%s", recErr.Code, recErr.Body.String())
	}
	if !strings.Contains(logBuf.String(), "remote-update failed (machine=mac status=502") {
		t.Fatalf("missing remote JSON failure log: %s", logBuf.String())
	}

	// 3) Remote node hangs past selfUpdateForwardTimeout: hub times out cleanly with JSON error.
	logBuf.Reset()
	selfUpdateForwardTimeout = 60 * time.Millisecond
	h.attach(&Machine{
		ID: "slow", Name: "slow", Online: true,
		client: &http.Client{Transport: updateRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})},
	})
	recSlow := httptest.NewRecorder()
	handler.ServeHTTP(recSlow, httptest.NewRequest("POST", "/api/update?machine=slow", nil))
	if recSlow.Code != 502 || !strings.Contains(recSlow.Body.String(), "更新超时") {
		t.Fatalf("remote timeout: status=%d body=%s", recSlow.Code, recSlow.Body.String())
	}
	if !strings.Contains(logBuf.String(), "remote-update failed (machine=slow") {
		t.Fatalf("missing remote timeout log: %s", logBuf.String())
	}
}

func TestFormatUpdateErrorMessages(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"404", &httpStatusError{file: "checksums.txt", statusCode: 404, status: "404 Not Found"}, "HTTP 404"},
		{"503", &httpStatusError{file: "collie-linux-amd64", statusCode: 503, status: "503 Service Unavailable"}, "暂时异常"},
		{"429", &httpStatusError{file: "releases/latest", statusCode: 429, status: "429 Too Many Requests"}, "限流"},
		{"checksum", errBadChecksum, "校验失败"},
		{"perm", &updateFileError{dir: "/usr/local/bin", err: os.ErrPermission}, "无写权限"},
		{"enospc", &updateFileError{dir: "/tmp", err: syscall.ENOSPC}, "磁盘空间不足"},
		{"proxy", &updateOpError{err: errors.New("proxyconnect tcp: connection refused"), usedProxy: true}, "代理服务器"},
		{"dns", &updateOpError{err: &net.DNSError{Err: "no such host", Name: "github.com"}}, "DNS"},
		{"tls", &updateOpError{err: errors.New("x509: certificate signed by unknown authority")}, "TLS"},
		{"timeout-ipv4", &updateOpError{err: context.DeadlineExceeded, triedIPv4: true}, "尝试 IPv4"},
		{"timeout-proxy", &updateOpError{err: context.DeadlineExceeded, usedProxy: true}, "经代理访问 GitHub 超时"},
		{"eof-ipv4", &updateOpError{err: io.ErrUnexpectedEOF, triedIPv4: true}, "尝试 IPv4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatUpdateError(tc.err)
			if !strings.Contains(got, tc.want) {
				t.Errorf("formatUpdateError(%v) = %q, want substring %q", tc.err, got, tc.want)
			}
		})
	}
	if got := sanitizeUpdateErr("http://user:pass@proxy.example:8080 failed"); strings.Contains(got, "pass") || !strings.Contains(got, "http://***@proxy.example:8080") {
		t.Errorf("sanitizeUpdateErr failed: %q", got)
	}
}

func TestGetVersionAndStateMachinesVersion(t *testing.T) {
	origVer := version
	// Prevent background refresh from hitting GitHub during tests.
	latestRel.once.Do(func() {})
	latestRel.Lock()
	origTag, origChecked, origBusy := latestRel.tag, latestRel.checked, latestRel.busy
	latestRel.tag = "v0.2.51"
	latestRel.busy = true
	latestRel.Unlock()
	t.Cleanup(func() {
		version = origVer
		latestRel.Lock()
		latestRel.tag, latestRel.checked, latestRel.busy = origTag, origChecked, origBusy
		latestRel.Unlock()
	})

	h := newHerdr("/nonexistent.sock", "hubbox", t.TempDir())
	h.attach(&Machine{ID: "mac", Name: "mac", Version: "v0.2.50", Online: true})
	h.attach(&Machine{ID: "old-off", Name: "old-off", Version: "v0.2.40", Online: false})
	srv := &Server{herdr: h}

	// 1) Hub already up to date, one online node outdated, one offline node outdated.
	version = "v0.2.51"
	ms := h.Machines()
	if len(ms) != 3 || !ms[0].Local || ms[0].Version != "v0.2.51" {
		t.Fatalf("Machines() local version = %+v, want v0.2.51", ms)
	}

	rec := httptest.NewRecorder()
	srv.getVersion(rec, httptest.NewRequest("GET", "/api/version", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Version  string           `json:"version"`
		Latest   string           `json:"latest"`
		Outdated []string         `json:"outdated"`
		Machines []versionMachine `json:"machines"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != "v0.2.51" || got.Latest != "v0.2.51" {
		t.Fatalf("version/latest = %q/%q", got.Version, got.Latest)
	}
	if len(got.Outdated) != 1 || got.Outdated[0] != "mac" {
		t.Fatalf("outdated = %v, want [mac]", got.Outdated)
	}
	if len(got.Machines) != 3 {
		t.Fatalf("machines len = %d, want 3", len(got.Machines))
	}
	byID := map[string]versionMachine{}
	for _, m := range got.Machines {
		byID[m.ID] = m
	}
	if !byID[""].Local || !byID[""].Online || byID[""].Outdated || byID[""].Version != "v0.2.51" {
		t.Fatalf("hub entry = %+v", byID[""])
	}
	if byID["mac"].Local || !byID["mac"].Online || !byID["mac"].Outdated || byID["mac"].Version != "v0.2.50" {
		t.Fatalf("mac entry = %+v", byID["mac"])
	}
	if byID["old-off"].Online || byID["old-off"].Outdated {
		t.Fatalf("offline node should not be outdated: %+v", byID["old-off"])
	}

	// 2) Both hub and online node outdated.
	version = "v0.2.50"
	rec2 := httptest.NewRecorder()
	srv.getVersion(rec2, httptest.NewRequest("GET", "/api/version", nil))
	got.Outdated = nil
	if err := json.Unmarshal(rec2.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Outdated) != 2 || got.Outdated[0] != "hubbox" || got.Outdated[1] != "mac" {
		t.Fatalf("outdated = %v, want [hubbox mac]", got.Outdated)
	}

	// 3) All online machines up to date: outdated must marshal as JSON null for backwards compatibility.
	version = "v0.2.51"
	h.attach(&Machine{ID: "mac", Name: "mac", Version: "v0.2.51", Online: true})
	rec3 := httptest.NewRecorder()
	srv.getVersion(rec3, httptest.NewRequest("GET", "/api/version", nil))
	if !strings.Contains(rec3.Body.String(), `"outdated":null`) {
		t.Fatalf("expected outdated:null when up to date, got %s", rec3.Body.String())
	}
}

func TestHubRelayRemoteUpdateFallbackAndCache(t *testing.T) {
	saveUpdateHooks(t)

	newTag := "v0.2.76"
	newScript := "#!/bin/sh\necho collie " + newTag + "\n"
	sum := sha256.Sum256([]byte(newScript))
	goodSum := hex.EncodeToString(sum[:])
	goos, goarch := runtime.GOOS, runtime.GOARCH
	asset := "collie-" + goos + "-" + goarch

	var latestHits, csHits, binHits atomic.Int32
	var gh *httptest.Server
	gh = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			latestHits.Add(1)
			w.Header().Set("Location", gh.URL+"/releases/tag/"+newTag)
			w.WriteHeader(http.StatusFound)
		case "/releases/download/" + newTag + "/checksums.txt":
			csHits.Add(1)
			fmt.Fprintf(w, "%s  %s\n", goodSum, asset)
		case "/releases/download/" + newTag + "/" + asset:
			binHits.Add(1)
			w.Write([]byte(newScript))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()
	releaseRepoURL = gh.URL

	// Prepare two isolated fake node binaries on disk.
	dirA := t.TempDir()
	exeA := filepath.Join(dirA, "collie")
	oldScript := "#!/bin/sh\necho collie v0.2.72\n"
	if err := os.WriteFile(exeA, []byte(oldScript), 0o755); err != nil {
		t.Fatal(err)
	}
	dirB := t.TempDir()
	exeB := filepath.Join(dirB, "collie")
	if err := os.WriteFile(exeB, []byte(oldScript), 0o755); err != nil {
		t.Fatal(err)
	}

	var curExe atomic.Value
	curExe.Store(exeA)
	executablePath = func() (string, error) { return curExe.Load().(string), nil }

	restarted := make(chan string, 4)
	execUpdated = func(p string) { restarted <- p }
	version = "v0.2.72"

	// Build a real NodeRoutes handler; direct /api/update simulates a node without
	// internet access (returns 502 timeout), while /api/update/relay executes the
	// real node relay handler.
	nodeSrv := &Server{node: true}
	nodeRoutes := nodeSrv.NodeRoutes()
	makeNoInternetNodeClient := func() *http.Client {
		return &http.Client{Transport: updateRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/update" {
				body := `{"error":"查不到最新版本：连接 GitHub 超时（已自动重试并尝试 IPv4）","relayable":true}`
				return &http.Response{
					StatusCode: 502,
					Status:     "502 Bad Gateway",
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}
			rec := httptest.NewRecorder()
			nodeRoutes.ServeHTTP(rec, r)
			return rec.Result(), nil
		})}
	}

	h := newHerdr("/nonexistent.sock", "hubbox", t.TempDir())
	h.attach(&Machine{
		ID: "devbox-a", Name: "devbox-a", OS: goos + "/" + goarch, Version: "v0.2.72", Online: true,
		client: makeNoInternetNodeClient(),
	})
	h.attach(&Machine{
		ID: "devbox-b", Name: "devbox-b", OS: goos + "/" + goarch, Version: "v0.2.72", Online: true,
		client: makeNoInternetNodeClient(),
	})
	var pushToLatest atomic.Int32
	h.attach(&Machine{
		ID: "devbox-up2date", Name: "devbox-up2date", OS: goos + "/" + goarch, Version: newTag, Online: true,
		client: &http.Client{Transport: updateRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/update/relay" {
				pushToLatest.Add(1)
			}
			body := `{"error":"查不到最新版本：连接 GitHub 超时","relayable":true}`
			return &http.Response{
				StatusCode: 502,
				Status:     "502 Bad Gateway",
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		})},
	})

	hubSrv := &Server{herdr: h}
	handler := hubSrv.routed(hubSrv.selfUpdate)

	// 1) Upgrade devbox-a: direct fails -> Hub downloads, verifies SHA-256, pushes to node,
	//    node verifies SHA-256, runs `version`, atomically replaces exe (0755), and restarts.
	recA := httptest.NewRecorder()
	handler.ServeHTTP(recA, httptest.NewRequest("POST", "/api/update?machine=devbox-a", nil))
	if recA.Code != 200 {
		t.Fatalf("devbox-a relay status=%d body=%s", recA.Code, recA.Body.String())
	}
	var resA map[string]any
	if err := json.Unmarshal(recA.Body.Bytes(), &resA); err != nil {
		t.Fatal(err)
	}
	if resA["ok"] != true || resA["from"] != "v0.2.72" || resA["version"] != newTag || resA["relayed"] != true {
		t.Fatalf("unexpected devbox-a relay response: %+v", resA)
	}
	if got := <-restarted; got != exeA {
		t.Fatalf("restarted = %q, want %q", got, exeA)
	}
	selfUpdateMu.Unlock()

	gotBinA, err := os.ReadFile(exeA)
	if err != nil || string(gotBinA) != newScript {
		t.Fatalf("exeA content = %q err=%v", string(gotBinA), err)
	}
	fiA, err := os.Stat(exeA)
	if err != nil || fiA.Mode().Perm() != 0o755 {
		t.Fatalf("exeA mode = %o, want 0755", fiA.Mode().Perm())
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dirA, ".collie.new.*")); len(leftovers) != 0 {
		t.Fatalf("leftover temp files in dirA: %v", leftovers)
	}
	if csHits.Load() != 1 || binHits.Load() != 1 {
		t.Fatalf("after first relay: csHits=%d binHits=%d, want 1 and 1", csHits.Load(), binHits.Load())
	}

	// 2) Upgrade devbox-b (same os/arch): must reuse Hub short-term cache without re-downloading.
	curExe.Store(exeB)
	recB := httptest.NewRecorder()
	handler.ServeHTTP(recB, httptest.NewRequest("POST", "/api/update?machine=devbox-b", nil))
	if recB.Code != 200 {
		t.Fatalf("devbox-b relay status=%d body=%s", recB.Code, recB.Body.String())
	}
	if got := <-restarted; got != exeB {
		t.Fatalf("restarted = %q, want %q", got, exeB)
	}
	selfUpdateMu.Unlock()

	gotBinB, err := os.ReadFile(exeB)
	if err != nil || string(gotBinB) != newScript {
		t.Fatalf("exeB content = %q err=%v", string(gotBinB), err)
	}
	if csHits.Load() != 1 || binHits.Load() != 1 {
		t.Fatalf("expected Hub cache hit on second node: csHits=%d binHits=%d, want 1 and 1", csHits.Load(), binHits.Load())
	}

	// 3) Upgrade devbox-up2date (already at latest, just couldn't reach GitHub): returns noop 200 without pushing.
	recC := httptest.NewRecorder()
	handler.ServeHTTP(recC, httptest.NewRequest("POST", "/api/update?machine=devbox-up2date", nil))
	if recC.Code != 200 {
		t.Fatalf("devbox-up2date status=%d body=%s", recC.Code, recC.Body.String())
	}
	var resC map[string]any
	_ = json.Unmarshal(recC.Body.Bytes(), &resC)
	if resC["ok"] != true || resC["latest"] != true || resC["relayed"] != true || pushToLatest.Load() != 0 {
		t.Fatalf("unexpected noop relay result: %+v pushCount=%d", resC, pushToLatest.Load())
	}
}

func TestHubRelayChecksumRejectionAndOldNodeDegradation(t *testing.T) {
	saveUpdateHooks(t)

	newTag := "v0.2.76"
	newScript := "#!/bin/sh\necho collie " + newTag + "\n"
	sum := sha256.Sum256([]byte(newScript))
	goodSum := hex.EncodeToString(sum[:])
	badSum := strings.Repeat("a", 64)
	goos, goarch := runtime.GOOS, runtime.GOARCH
	asset := "collie-" + goos + "-" + goarch

	var serveBadChecksum atomic.Bool
	var ghHits atomic.Int32
	var gh *httptest.Server
	gh = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ghHits.Add(1)
		switch r.URL.Path {
		case "/releases/latest":
			w.Header().Set("Location", gh.URL+"/releases/tag/"+newTag)
			w.WriteHeader(http.StatusFound)
		case "/releases/download/" + newTag + "/checksums.txt":
			cs := goodSum
			if serveBadChecksum.Load() {
				cs = badSum
			}
			fmt.Fprintf(w, "%s  %s\n", cs, asset)
		case "/releases/download/" + newTag + "/" + asset:
			w.Write([]byte(newScript))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()
	releaseRepoURL = gh.URL

	// 1) Hub-side SHA-256 mismatch rejects before ever pushing to the remote node.
	serveBadChecksum.Store(true)
	var relayPushCount atomic.Int32
	h := newHerdr("/nonexistent.sock", "hubbox", t.TempDir())
	h.attach(&Machine{
		ID: "devbox", Name: "devbox", OS: goos + "/" + goarch, Version: "v0.2.72", Online: true,
		client: &http.Client{Transport: updateRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/update/relay" {
				relayPushCount.Add(1)
			}
			body := `{"error":"查不到最新版本：连接 GitHub 超时","relayable":true}`
			return &http.Response{
				StatusCode: 502,
				Status:     "502 Bad Gateway",
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		})},
	})
	hubSrv := &Server{herdr: h}
	handler := hubSrv.routed(hubSrv.selfUpdate)

	recBadHub := httptest.NewRecorder()
	handler.ServeHTTP(recBadHub, httptest.NewRequest("POST", "/api/update?machine=devbox", nil))
	if recBadHub.Code != 502 || !strings.Contains(recBadHub.Body.String(), "校验失败") {
		t.Fatalf("hub bad checksum: status=%d body=%s", recBadHub.Code, recBadHub.Body.String())
	}
	if relayPushCount.Load() != 0 {
		t.Fatalf("hub pushed binary despite checksum mismatch (count=%d)", relayPushCount.Load())
	}

	// 2) Node-side SHA-256 mismatch: tampered body rejected with 422, binary intact, 0 temp files, no restart.
	dir := t.TempDir()
	exe := filepath.Join(dir, "collie")
	origScript := "#!/bin/sh\necho collie v0.2.72\n"
	if err := os.WriteFile(exe, []byte(origScript), 0o755); err != nil {
		t.Fatal(err)
	}
	version = "v0.2.72"
	executablePath = func() (string, error) { return exe, nil }
	var restarted atomic.Bool
	execUpdated = func(string) { restarted.Store(true) }

	nodeSrv := &Server{node: true}
	nodeRoutes := nodeSrv.NodeRoutes()
	tamperedReq := httptest.NewRequest(http.MethodPost, "http://node/api/update/relay", strings.NewReader("#!/bin/sh\necho tampered\n"))
	tamperedReq.Header.Set(relayUpdateTagHeader, newTag)
	tamperedReq.Header.Set(relayUpdateSHAHeader, goodSum)
	recTampered := httptest.NewRecorder()
	nodeRoutes.ServeHTTP(recTampered, tamperedReq)
	if recTampered.Code != 422 || !strings.Contains(recTampered.Body.String(), "SHA-256 不匹配") {
		t.Fatalf("tampered relay status=%d body=%s, want 422 with SHA-256 mismatch", recTampered.Code, recTampered.Body.String())
	}
	if restarted.Load() {
		t.Fatal("node must not restart on checksum mismatch")
	}
	if got, _ := os.ReadFile(exe); string(got) != origScript {
		t.Fatalf("exe was modified on checksum mismatch: %q", string(got))
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*")); len(leftovers) != 0 {
		t.Fatalf("leftover temp files after rejected relay: %v", leftovers)
	}

	// 3) Non-node server refuses relayUpdate with 403.
	hubDirectRec := httptest.NewRecorder()
	(&Server{node: false}).relayUpdate(hubDirectRec, tamperedReq)
	if hubDirectRec.Code != 403 {
		t.Fatalf("non-node relayUpdate status=%d, want 403", hubDirectRec.Code)
	}

	// 4) Old node degradation: direct /api/update returns 502, /api/update/relay returns 404.
	serveBadChecksum.Store(false)
	h.attach(&Machine{
		ID: "legacy-node", Name: "legacy-node", OS: goos + "/" + goarch, Version: "v0.2.68", Online: true,
		client: &http.Client{Transport: updateRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/update" {
				body := `{"error":"查不到最新版本：连接 GitHub 超时"}`
				return &http.Response{
					StatusCode: 502,
					Status:     "502 Bad Gateway",
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}
			return &http.Response{
				StatusCode: 404,
				Status:     "404 Not Found",
				Header:     http.Header{"Content-Type": {"text/plain; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader("404 page not found\n")),
			}, nil
		})},
	})
	recOld := httptest.NewRecorder()
	handler.ServeHTTP(recOld, httptest.NewRequest("POST", "/api/update?machine=legacy-node", nil))
	if recOld.Code != 502 {
		t.Fatalf("old node relay status=%d body=%s", recOld.Code, recOld.Body.String())
	}
	for _, want := range []string{"v0.2.68", "暂不支持接收 Hub 中转升级", "手动升级"} {
		if !strings.Contains(recOld.Body.String(), want) {
			t.Fatalf("old node message missing %q: %s", want, recOld.Body.String())
		}
	}

	// 5) Non-relayable local node error (e.g., unwritable directory): Hub does NOT invoke GitHub or relay.
	ghHitsBefore := ghHits.Load()
	h.attach(&Machine{
		ID: "ro-node", Name: "ro-node", OS: goos + "/" + goarch, Version: "v0.2.72", Online: true,
		client: &http.Client{Transport: updateRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/update/relay" {
				t.Errorf("unexpected relay push on local permission error")
			}
			body := `{"error":"更新失败：程序所在目录无写权限（/usr/local/bin）","relayable":false}`
			return &http.Response{
				StatusCode: 502,
				Status:     "502 Bad Gateway",
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		})},
	})
	recRO := httptest.NewRecorder()
	handler.ServeHTTP(recRO, httptest.NewRequest("POST", "/api/update?machine=ro-node", nil))
	if recRO.Code != 502 || !strings.Contains(recRO.Body.String(), "无写权限") {
		t.Fatalf("local permission error status=%d body=%s", recRO.Code, recRO.Body.String())
	}
	if ghHits.Load() != ghHitsBefore {
		t.Fatalf("non-relayable error should not hit GitHub (before=%d after=%d)", ghHitsBefore, ghHits.Load())
	}
}

func TestSelfUpdateHubIdleGuard(t *testing.T) {
	saveUpdateHooks(t)
	hubUpdateIdleWait = 80 * time.Millisecond
	hubUpdateDreamWait = 80 * time.Millisecond
	hubUpdateIdlePoll = 10 * time.Millisecond
	pendingUpdatePollInterval = 15 * time.Millisecond

	dir := t.TempDir()
	exe := filepath.Join(dir, "collie")
	oldScript := "#!/bin/sh\necho collie v0.2.86\n"
	if err := os.WriteFile(exe, []byte(oldScript), 0o755); err != nil {
		t.Fatal(err)
	}

	newTag := "v0.2.87"
	newScript := "#!/bin/sh\necho collie " + newTag + "\n"
	sum := sha256.Sum256([]byte(newScript))
	goodSum := hex.EncodeToString(sum[:])
	asset := "collie-" + runtime.GOOS + "-" + runtime.GOARCH

	var failDownload atomic.Bool
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			w.Header().Set("Location", ts.URL+"/releases/tag/"+newTag)
			w.WriteHeader(http.StatusFound)
		case "/releases/download/" + newTag + "/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", goodSum, asset)
		case "/releases/download/" + newTag + "/" + asset:
			if failDownload.Load() {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(newScript))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	restarted := make(chan string, 2)
	version = "v0.2.86"
	releaseRepoURL = ts.URL
	executablePath = func() (string, error) { return exe, nil }
	execUpdated = func(p string) { restarted <- p }

	sp := &Super{
		st:   &State{Settings: Settings{}},
		subs: map[chan struct{}]bool{},
	}
	srv := &Server{sup: sp}
	sp.s = srv
	t.Cleanup(func() {
		sp.cancelPendingUpdate(false, false)
		sp.pendingUpdWG.Wait()
	})

	// 1) Active Dream queues Hub update with HTTP 202 (reason=dream) without interrupting Dream.
	sp.mu.Lock()
	sp.dream = &dreamRun{at: time.Now(), started: true, reason: "nightly"}
	sp.mu.Unlock()
	recDream := httptest.NewRecorder()
	srv.selfUpdate(recDream, httptest.NewRequest("POST", "/api/update", nil))
	if recDream.Code != http.StatusAccepted || !strings.Contains(recDream.Body.String(), `"reason":"dream"`) {
		t.Fatalf("dream queue status=%d body=%s, want 202 with reason=dream", recDream.Code, recDream.Body.String())
	}
	sp.cancelPendingUpdate(false, false)
	sp.mu.Lock()
	sp.dream = nil
	sp.mu.Unlock()

	// 2) Active Handover queues Hub update with HTTP 202 (reason=handover).
	sp.mu.Lock()
	sp.handover = &handover{at: time.Now()}
	sp.mu.Unlock()
	recHandover := httptest.NewRecorder()
	srv.selfUpdate(recHandover, httptest.NewRequest("POST", "/api/update", nil))
	if recHandover.Code != http.StatusAccepted || !strings.Contains(recHandover.Body.String(), `"reason":"handover"`) {
		t.Fatalf("handover queue status=%d body=%s, want 202 with reason=handover", recHandover.Code, recHandover.Body.String())
	}
	sp.cancelPendingUpdate(false, false)
	sp.mu.Lock()
	sp.handover = nil
	sp.mu.Unlock()

	// 3) Active Router turn (routerAskedAt / routerPendingAck / routerDelivering) queues with HTTP 202 (reason=router_turn).
	sp.mu.Lock()
	sp.routerAskedAt = time.Now()
	sp.mu.Unlock()
	recBusy := httptest.NewRecorder()
	srv.selfUpdate(recBusy, httptest.NewRequest("POST", "/api/update", nil))
	if recBusy.Code != http.StatusAccepted || !strings.Contains(recBusy.Body.String(), `"reason":"router_turn"`) {
		t.Fatalf("router busy queue status=%d body=%s, want 202 with reason=router_turn", recBusy.Code, recBusy.Body.String())
	}
	sp.cancelPendingUpdate(false, false)
	sp.pendingUpdWG.Wait()

	// 4) Failed immediate download when idle must cleanly release hubUpdating.
	sp.mu.Lock()
	sp.routerAskedAt = time.Time{}
	sp.mu.Unlock()
	failDownload.Store(true)
	updateMaxAttempts = 1
	recFail := httptest.NewRecorder()
	srv.selfUpdate(recFail, httptest.NewRequest("POST", "/api/update", nil))
	if recFail.Code != 502 {
		t.Fatalf("failed download status=%d body=%s, want 502", recFail.Code, recFail.Body.String())
	}
	if sp.isHubUpdating() {
		t.Fatal("hubUpdating should be released after failed download")
	}

	// 5) Idle Hub takes the immediate 200 fast path and keeps hubUpdating locked during restart.
	failDownload.Store(false)
	recOK := httptest.NewRecorder()
	srv.selfUpdate(recOK, httptest.NewRequest("POST", "/api/update", nil))
	if recOK.Code != 200 {
		t.Fatalf("expected 200 fast path when idle, got %d: %s", recOK.Code, recOK.Body.String())
	}
	select {
	case <-restarted:
	case <-time.After(time.Second):
		t.Fatal("expected execUpdated to be invoked")
	}
	if !sp.isHubUpdating() {
		t.Fatal("hubUpdating should stay true once restart is scheduled")
	}
	if err := sp.StartDream(context.Background(), "manual"); err == nil || !strings.Contains(err.Error(), "更新重启") {
		t.Fatalf("StartDream while hubUpdating = %v, want rejection mentioning 更新重启", err)
	}
	sp.mu.Lock()
	sp.hubUpdating = false
	sp.mu.Unlock()
}

func TestSelfUpdateDeferWhileDreaming(t *testing.T) {
	t.Run("selfUpdate queues during active dream, ignores queued messages, and cuts over after finishDream", func(t *testing.T) {
		saveUpdateHooks(t)
		hubUpdateIdleWait = 80 * time.Millisecond
		hubUpdateDreamWait = 2 * time.Second
		hubUpdateIdlePoll = 10 * time.Millisecond
		pendingUpdatePollInterval = 15 * time.Millisecond

		dir := t.TempDir()
		exe := filepath.Join(dir, "collie")
		if err := os.WriteFile(exe, []byte("#!/bin/sh\necho collie v0.4.0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		newTag := "v0.4.1"
		newScript := "#!/bin/sh\necho collie " + newTag + "\n"
		sum := sha256.Sum256([]byte(newScript))
		goodSum := hex.EncodeToString(sum[:])
		asset := "collie-" + runtime.GOOS + "-" + runtime.GOARCH

		var ts *httptest.Server
		ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/releases/latest":
				w.Header().Set("Location", ts.URL+"/releases/tag/"+newTag)
				w.WriteHeader(http.StatusFound)
			case "/releases/download/" + newTag + "/checksums.txt":
				fmt.Fprintf(w, "%s  %s\n", goodSum, asset)
			case "/releases/download/" + newTag + "/" + asset:
				_, _ = w.Write([]byte(newScript))
			default:
				http.NotFound(w, r)
			}
		}))
		defer ts.Close()

		restarted := make(chan string, 1)
		version = "v0.4.0"
		releaseRepoURL = ts.URL
		executablePath = func() (string, error) { return exe, nil }
		execUpdated = func(p string) { restarted <- p }

		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		st, err := loadState(db, dir)
		if err != nil {
			t.Fatal(err)
		}
		srv := &Server{home: dir}
		sp := &Super{
			s:    srv,
			db:   db,
			dir:  dir,
			st:   st,
			subs: map[chan struct{}]bool{},
		}
		srv.sup = sp
		t.Cleanup(func() {
			sp.cancelPendingUpdate(false, false)
			sp.pendingUpdWG.Wait()
		})

		at := time.Date(2026, 12, 5, 4, 2, 0, 0, time.Local)
		dreamsDir := filepath.Join(sp.routerDir(), "dreams")
		if err := os.MkdirAll(dreamsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		journalPath := filepath.Join(dreamsDir, journalName(at)+".md")
		if err := os.WriteFile(journalPath, []byte("整理了记忆并归档完成任务。\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		// Dream is actively running both in memory and in SQLite active_dream marker.
		d := &dreamRun{at: at, started: true, worked: true, reason: "nightly"}
		sp.setActiveDream(at, "nightly")
		sp.mu.Lock()
		sp.dream = d
		sp.mu.Unlock()

		// POST /api/update immediately returns 202 Accepted and pre-downloads in background.
		rec := httptest.NewRecorder()
		srv.selfUpdate(rec, httptest.NewRequest("POST", "/api/update", nil))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("selfUpdate during dream = %d, want 202: %s", rec.Code, rec.Body.String())
		}
		waitUntil(t, 2*time.Second, "staged binary pre-downloaded during dream", func() bool {
			pu := sp.pendingUpdateView()
			return pu != nil && pu.DownloadState == "ready" && pu.Reason == "dream"
		})
		// A new user chat message arrives during Dream wait: must stay queued (updating) and NEVER cause 409 or block restart.
		sp.mu.Lock()
		e := sp.addEntryLocked("user", mainThread, "醒来后帮我看下线上日志", "", "")
		sp.st.Triggers = append(sp.st.Triggers, &Trigger{
			ID:     "t-dream-queued",
			At:     time.Now(),
			Source: "chat",
			Thread: mainThread,
			Text:   "醒来后帮我看下线上日志",
			Entry:  e.ID,
			Status: "queued",
		})
		sp.changedLocked()
		ms, _ := sp.computeMsgStatesLocked(routerView{Alive: false, Status: "dreaming", Dreaming: true}, false, time.Now())
		sp.mu.Unlock()
		if got := ms[e.ID]; got.State != "queued" || got.Reason != "updating" {
			t.Fatalf("new message state during queued dream update = %+v, want queued/updating", got)
		}
		select {
		case p := <-restarted:
			t.Fatalf("execUpdated fired prematurely while dream still active: %s", p)
		default:
		}
		// Original exe must still be untouched while Dream is running.
		if curExe, _ := os.ReadFile(exe); !strings.Contains(string(curExe), "v0.4.0") {
			t.Fatalf("exe overwritten prematurely during dream: %q", string(curExe))
		}

		// Finish the dream cleanly (writes dreams/ volume stats, clears active_dream & sp.dream, wakes cutover).
		sp.finishDream(context.Background(), d, true)

		select {
		case gotExe := <-restarted:
			if gotExe != exe {
				t.Fatalf("execUpdated path = %q, want %q", gotExe, exe)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("expected automatic execUpdated immediately after dream completed")
		}
		if _, active := sp.loadActiveDream(); active {
			t.Fatal("active_dream marker must be cleared after finishDream")
		}
		// Ensure exe was atomically swapped to v0.4.1, 0 temp files left, and queued message persisted in SQLite.
		if gotNew, _ := os.ReadFile(exe); string(gotNew) != newScript {
			t.Fatalf("exe after cutover = %q, want newScript", string(gotNew))
		}
		if leftovers, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*")); len(leftovers) != 0 {
			t.Fatalf("temp files left after cutover: %v", leftovers)
		}
		reloaded, err := loadState(db, dir)
		if err != nil {
			t.Fatal(err)
		}
		foundQueued := false
		for _, tr := range reloaded.Triggers {
			if tr.ID == "t-dream-queued" && tr.Status == "queued" {
				foundQueued = true
			}
		}
		if !foundQueued {
			t.Fatal("queued chat trigger must be durably flushed to SQLite before execUpdated")
		}
		jb, err := os.ReadFile(journalPath)
		if err != nil || !strings.Contains(string(jb), "整理了记忆") {
			t.Fatalf("dream journal missing or damaged: err=%v body=%q", err, string(jb))
		}
		sp.mu.Lock()
		sp.hubUpdating = false
		sp.pendingUpdate = nil
		sp.mu.Unlock()
	})

	t.Run("execUpdatedAfterDream waits for active dream (in-memory and DB marker) before exec", func(t *testing.T) {
		saveUpdateHooks(t)
		hubUpdateDreamWait = 2 * time.Second
		hubUpdateIdlePoll = 10 * time.Millisecond

		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		st, err := loadState(db, dir)
		if err != nil {
			t.Fatal(err)
		}
		srv := &Server{home: dir}
		sp := &Super{s: srv, db: db, dir: dir, st: st, subs: map[chan struct{}]bool{}}
		srv.sup = sp

		restarted := make(chan string, 1)
		execUpdated = func(p string) { restarted <- p }

		// Case 1: active in-memory sp.dream + DB marker.
		sp.setActiveDream(time.Now(), "manual")
		sp.mu.Lock()
		sp.dream = &dreamRun{at: time.Now(), started: true, reason: "manual"}
		sp.mu.Unlock()

		var dreamDone atomic.Bool
		done := make(chan struct{})
		go func() {
			defer close(done)
			srv.execUpdatedAfterDream(context.Background(), "/tmp/collie-bin")
		}()

		waitUntil(t, time.Second, "execUpdatedAfterDream waiting", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return sp.hubRestartWaiters > 0
		})
		select {
		case <-restarted:
			t.Fatal("execUpdated called while dream still running")
		default:
		}

		// Clear DB marker first; in-memory sp.dream still holds the gate until cleared too.
		sp.clearActiveDream()
		time.Sleep(30 * time.Millisecond)
		select {
		case <-restarted:
			t.Fatal("execUpdated called while sp.dream still active")
		default:
		}

		dreamDone.Store(true)
		sp.mu.Lock()
		sp.dream = nil
		sp.mu.Unlock()

		select {
		case got := <-restarted:
			if got != "/tmp/collie-bin" || !dreamDone.Load() {
				t.Fatalf("unexpected restart result: got=%q dreamDone=%v", got, dreamDone.Load())
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for execUpdated after dream cleared")
		}
		<-done

		// Case 2: stale activeDreamPending (from prior crash awaiting recovery) with sp.dream==nil does NOT block.
		sp.setActiveDream(time.Now().Add(-time.Hour), "nightly")
		sp.mu.Lock()
		sp.activeDreamPending = true
		sp.mu.Unlock()
		if sp.dreamInProgress() {
			t.Fatal("stale activeDreamPending without live sp.dream must not report dreamInProgress")
		}
		srv.execUpdatedAfterDream(context.Background(), "/tmp/collie-bin-2")
		if got := <-restarted; got != "/tmp/collie-bin-2" {
			t.Fatalf("expected immediate exec with stale activeDreamPending, got %q", got)
		}
	})

	t.Run("timeout and context cancel do not deadlock and cleanly release state", func(t *testing.T) {
		saveUpdateHooks(t)
		hubUpdateIdleWait = 40 * time.Millisecond
		hubUpdateDreamWait = 70 * time.Millisecond
		hubUpdateIdlePoll = 10 * time.Millisecond

		srv := &Server{}
		sp := &Super{s: srv, st: &State{}, subs: map[chan struct{}]bool{}}
		srv.sup = sp
		t.Cleanup(func() {
			sp.cancelPendingUpdate(false, false)
			sp.pendingUpdWG.Wait()
		})

		sp.mu.Lock()
		sp.dream = &dreamRun{at: time.Now(), started: true, reason: "nightly"}
		sp.mu.Unlock()

		// 1) Timeout on waitForDreamBeforeRestart returns false promptly without deadlock.
		t0 := time.Now()
		if ok := sp.waitForDreamBeforeRestart(context.Background(), 60*time.Millisecond); ok {
			t.Fatal("waitForDreamBeforeRestart must return false when dream outlives maxWait")
		}
		if dur := time.Since(t0); dur > time.Second {
			t.Fatalf("waitForDreamBeforeRestart took too long on timeout: %v", dur)
		}

		// 2) Timeout on execUpdatedAfterDream proceeds cleanly after hubUpdateDreamWait instead of hanging forever.
		restarted := make(chan string, 1)
		execUpdated = func(p string) { restarted <- p }
		doneTimeout := make(chan struct{})
		go func() {
			defer close(doneTimeout)
			srv.execUpdatedAfterDream(context.Background(), "/tmp/collie-timeout")
		}()
		select {
		case got := <-restarted:
			if got != "/tmp/collie-timeout" {
				t.Fatalf("got %q, want /tmp/collie-timeout", got)
			}
		case <-time.After(time.Second):
			t.Fatal("execUpdatedAfterDream deadlocked past hubUpdateDreamWait")
		}
		<-doneTimeout

		// 3) Context cancellation on waitForDreamBeforeRestart and execUpdatedAfterDream unblocks immediately and aborts exec.
		hubUpdateDreamWait = 10 * time.Second
		cancelCtx, cancel := context.WithCancel(context.Background())
		doneCancel := make(chan struct{})
		go func() {
			defer close(doneCancel)
			srv.execUpdatedAfterDream(cancelCtx, "/tmp/collie-canceled")
		}()
		waitUntil(t, time.Second, "execUpdatedAfterDream waiting before cancel", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return sp.hubRestartWaiters > 0
		})
		cancel()
		select {
		case <-doneCancel:
		case <-time.After(time.Second):
			t.Fatal("execUpdatedAfterDream deadlocked after context cancellation")
		}
		select {
		case p := <-restarted:
			t.Fatalf("canceled execUpdatedAfterDream must not invoke execUpdated, got %q", p)
		default:
		}

		// 4) Canceling a queued selfUpdate while dreaming exits cleanly and releases locks/temp files.
		dir := t.TempDir()
		exe := filepath.Join(dir, "collie")
		_ = os.WriteFile(exe, []byte("#!/bin/sh\necho collie v0.4.0\n"), 0o755)
		newTag := "v0.4.1"
		newScript := "#!/bin/sh\necho collie " + newTag + "\n"
		sum := sha256.Sum256([]byte(newScript))
		goodSum := hex.EncodeToString(sum[:])
		asset := "collie-" + runtime.GOOS + "-" + runtime.GOARCH
		var ts *httptest.Server
		ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/releases/latest":
				w.Header().Set("Location", ts.URL+"/releases/tag/"+newTag)
				w.WriteHeader(http.StatusFound)
			case "/releases/download/" + newTag + "/checksums.txt":
				fmt.Fprintf(w, "%s  %s\n", goodSum, asset)
			case "/releases/download/" + newTag + "/" + asset:
				_, _ = w.Write([]byte(newScript))
			default:
				http.NotFound(w, r)
			}
		}))
		defer ts.Close()
		version = "v0.4.0"
		releaseRepoURL = ts.URL
		executablePath = func() (string, error) { return exe, nil }
		sp.routerWakeCh = make(chan struct{}, 1)

		rec := httptest.NewRecorder()
		srv.selfUpdate(rec, httptest.NewRequest("POST", "/api/update", nil))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("queued selfUpdate during dream status = %d, want 202: %s", rec.Code, rec.Body.String())
		}
		waitUntil(t, 2*time.Second, "staged binary ready before cancel", func() bool {
			pu := sp.pendingUpdateView()
			return pu != nil && pu.DownloadState == "ready"
		})
		recCancel := httptest.NewRecorder()
		srv.cancelUpdate(recCancel, httptest.NewRequest("POST", "/api/update/cancel", nil))
		if recCancel.Code != 200 || !strings.Contains(recCancel.Body.String(), `"canceled":true`) {
			t.Fatalf("cancelUpdate = %d %s", recCancel.Code, recCancel.Body.String())
		}
		if leftovers, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*")); len(leftovers) != 0 {
			t.Fatalf("staged temp files leaked after cancel: %v", leftovers)
		}
		sp.mu.Lock()
		waiters := sp.hubRestartWaiters
		updating := sp.hubUpdating
		pu := sp.pendingUpdate
		sp.mu.Unlock()
		if waiters != 0 || updating || pu != nil {
			t.Fatalf("leaked hub restart state after cancel: waiters=%d updating=%v pu=%v", waiters, updating, pu)
		}
		if !selfUpdateMu.TryLock() {
			t.Fatal("selfUpdateMu remained locked after canceled selfUpdate")
		}
		selfUpdateMu.Unlock()
	})
}

func TestGetVersionSyncRefreshDebounceSingleflightAndFallbacks(t *testing.T) {
	saveUpdateHooks(t)
	latestRel.once.Do(func() {}) // keep periodic loop out of test

	type verResp struct {
		Version     string           `json:"version"`
		Latest      string           `json:"latest"`
		Outdated    []string         `json:"outdated"`
		Machines    []versionMachine `json:"machines"`
		CheckStatus string           `json:"check_status"`
	}

	callVersion := func(srv *Server, target string) (verResp, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.getVersion(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != 200 {
			t.Fatalf("GET %s = %d: %s", target, rec.Code, rec.Body.String())
		}
		var vr verResp
		if err := json.Unmarshal(rec.Body.Bytes(), &vr); err != nil {
			t.Fatalf("decode GET %s: %v (%s)", target, err, rec.Body.String())
		}
		return vr, rec.Body.String()
	}

	h := newHerdr("/nonexistent.sock", "hubbox", t.TempDir())
	h.attach(&Machine{ID: "mac", Name: "mac", Version: "v0.4.3", Online: true})
	srv := &Server{herdr: h}
	version = "v0.4.3"

	var hits atomic.Int32
	var curTagMu sync.Mutex
	curTag := "v0.4.4"
	failUpstream := false
	blockCh := make(chan struct{})
	close(blockCh) // initially unblocked
	enteredCh := make(chan struct{}, 8)

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/latest" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		select {
		case enteredCh <- struct{}{}:
		default:
		}
		curTagMu.Lock()
		ch := blockCh
		tag := curTag
		fail := failUpstream
		curTagMu.Unlock()
		select {
		case <-ch:
		case <-r.Context().Done():
			return
		}
		if fail {
			http.Error(w, "upstream down", http.StatusBadGateway)
			return
		}
		w.Header().Set("Location", ts.URL+"/releases/tag/"+tag)
		w.WriteHeader(http.StatusFound)
	}))
	defer ts.Close()
	releaseRepoURL = ts.URL
	updateMaxAttempts = 1
	latestRefreshCooldown = 30 * time.Second
	latestForceCooldown = 5 * time.Second
	latestRefreshWaitTimeout = 2 * time.Second
	latestCheckTimeout = 5 * time.Second

	// 1) Stale cache (45s old, past 30s auto-refresh debounce):
	//    GET /api/version (no refresh) stays non-blocking, returns old cache, and omits check_status.
	latestRel.Lock()
	latestRel.tag = "v0.4.3"
	latestRel.checked = time.Now().Add(-45 * time.Second)
	latestRel.lastErr = false
	latestRel.busy = false
	latestRel.done = nil
	latestRel.Unlock()

	vrPlain, rawPlain := callVersion(srv, "/api/version")
	if vrPlain.Latest != "v0.4.3" || vrPlain.CheckStatus != "" || strings.Contains(rawPlain, "check_status") {
		t.Fatalf("plain /api/version = %+v (raw=%s), want cached v0.4.3 without check_status", vrPlain, rawPlain)
	}
	if hits.Load() != 0 {
		t.Fatalf("plain /api/version hit upstream %d times, want 0", hits.Load())
	}

	// 2) Concurrent GET /api/version?refresh=1 coalesces via singleflight into 1 upstream hit
	//    and returns the brand-new tag v0.4.4 synchronously to EVERY caller.
	curTagMu.Lock()
	blockCh = make(chan struct{})
	curTag = "v0.4.4"
	curTagMu.Unlock()

	const workers = 6
	results := make([]verResp, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			vr, _ := callVersion(srv, "/api/version?refresh=1")
			results[idx] = vr
		}(i)
	}
	select {
	case <-enteredCh:
	case <-time.After(time.Second):
		t.Fatal("singleflight refresh did not reach upstream")
	}
	// Brief wait so other concurrent callers pile onto the in-flight singleflight channel.
	time.Sleep(40 * time.Millisecond)
	close(blockCh)
	wg.Wait()

	if gotHits := hits.Load(); gotHits != 1 {
		t.Fatalf("concurrent refresh=1 upstream hits = %d, want 1 (singleflight)", gotHits)
	}
	for i, vr := range results {
		if vr.Latest != "v0.4.4" || vr.CheckStatus != "ok" {
			t.Fatalf("worker[%d] = %+v, want latest=v0.4.4 check_status=ok", i, vr)
		}
		if len(vr.Outdated) != 2 {
			t.Fatalf("worker[%d] outdated = %v, want 2 outdated machines for v0.4.4", i, vr.Outdated)
		}
	}

	// 3) Immediately repeating refresh=1 within 30s debounce returns cached v0.4.4 without hitting upstream.
	curTagMu.Lock()
	curTag = "v0.4.5"
	curTagMu.Unlock()
	vrDebounced, _ := callVersion(srv, "/api/version?refresh=1")
	if vrDebounced.Latest != "v0.4.4" || vrDebounced.CheckStatus != "cached" {
		t.Fatalf("debounced refresh=1 = %+v, want cached v0.4.4", vrDebounced)
	}
	if hits.Load() != 1 {
		t.Fatalf("debounced refresh=1 should not hit upstream, hits=%d", hits.Load())
	}

	// 4) Manual force=1 within 5s force cooldown is also debounced; once past 5s (still < 30s),
	//    force=1 bypasses the 30s auto-debounce and fetches v0.4.5 live!
	vrForceEarly, _ := callVersion(srv, "/api/version?refresh=1&force=1")
	if vrForceEarly.Latest != "v0.4.4" || vrForceEarly.CheckStatus != "cached" || hits.Load() != 1 {
		t.Fatalf("early force=1 = %+v (hits=%d), want cached v0.4.4", vrForceEarly, hits.Load())
	}

	latestRel.Lock()
	latestRel.checked = time.Now().Add(-7 * time.Second) // >5s force cooldown, <30s auto cooldown
	latestRel.Unlock()

	vrAutoStillCached, _ := callVersion(srv, "/api/version?refresh=1")
	if vrAutoStillCached.Latest != "v0.4.4" || vrAutoStillCached.CheckStatus != "cached" || hits.Load() != 1 {
		t.Fatalf("7s auto refresh=1 = %+v (hits=%d), want cached v0.4.4", vrAutoStillCached, hits.Load())
	}

	vrForceLive, _ := callVersion(srv, "/api/version?refresh=1&force=1")
	if vrForceLive.Latest != "v0.4.5" || vrForceLive.CheckStatus != "ok" || hits.Load() != 2 {
		t.Fatalf("7s force=1 = %+v (hits=%d), want live v0.4.5 (hits=2)", vrForceLive, hits.Load())
	}

	// 5) Network/upstream error gracefully preserves cached v0.4.5 and reports check_status="error".
	curTagMu.Lock()
	failUpstream = true
	curTagMu.Unlock()
	latestRel.Lock()
	latestRel.checked = time.Now().Add(-40 * time.Second)
	latestRel.Unlock()

	vrErr, _ := callVersion(srv, "/api/version?refresh=1")
	if vrErr.Latest != "v0.4.5" || vrErr.CheckStatus != "error" || hits.Load() != 3 {
		t.Fatalf("error refresh=1 = %+v (hits=%d), want cached v0.4.5 + check_status=error", vrErr, hits.Load())
	}

	// 6) Timeout gracefully falls back to cached v0.4.5 with check_status="timeout" without blocking past waitTimeout,
	//    and once the slow upstream finishes, cache updates to v0.4.6.
	slowBlock := make(chan struct{})
	curTagMu.Lock()
	failUpstream = false
	curTag = "v0.4.6"
	blockCh = slowBlock
	curTagMu.Unlock()
	latestRel.Lock()
	latestRel.checked = time.Now().Add(-40 * time.Second)
	latestRel.lastErr = false
	latestRel.Unlock()
	latestRefreshWaitTimeout = 80 * time.Millisecond

	start := time.Now()
	vrTimeout, _ := callVersion(srv, "/api/version?refresh=1")
	elapsed := time.Since(start)
	if vrTimeout.Latest != "v0.4.5" || vrTimeout.CheckStatus != "timeout" {
		t.Fatalf("timeout refresh=1 = %+v, want cached v0.4.5 + check_status=timeout", vrTimeout)
	}
	if elapsed > 800*time.Millisecond {
		t.Fatalf("timeout refresh=1 took %v, expected prompt return near 80ms", elapsed)
	}

	// Release slow upstream and confirm singleflight completes cleanly in background.
	close(slowBlock)
	waitUntil(t, time.Second, "background singleflight refresh finishes after waiter timeout", func() bool {
		latestRel.Lock()
		defer latestRel.Unlock()
		return !latestRel.busy && latestRel.tag == "v0.4.6"
	})
}

// ---------------------------------------------------------------- queued update & auto-update regressions

func newTestReleaseFixture(t *testing.T, curVer, targetTag string, failDownload *atomic.Bool, blockDownload <-chan struct{}) (dir, exe, newScript string, ts *httptest.Server) {
	t.Helper()
	dir = t.TempDir()
	exe = filepath.Join(dir, "collie")
	oldScript := "#!/bin/sh\necho collie " + curVer + "\n"
	if err := os.WriteFile(exe, []byte(oldScript), 0o755); err != nil {
		t.Fatal(err)
	}
	newScript = "#!/bin/sh\necho collie " + targetTag + "\n"
	sum := sha256.Sum256([]byte(newScript))
	goodSum := hex.EncodeToString(sum[:])
	asset := "collie-" + runtime.GOOS + "-" + runtime.GOARCH

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			w.Header().Set("Location", srv.URL+"/releases/tag/"+targetTag)
			w.WriteHeader(http.StatusFound)
		case "/releases/download/" + targetTag + "/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", goodSum, asset)
		case "/releases/download/" + targetTag + "/" + asset:
			if blockDownload != nil {
				select {
				case <-blockDownload:
				case <-r.Context().Done():
					return
				}
			}
			if failDownload != nil && failDownload.Load() {
				http.Error(w, "upstream failure", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(newScript))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return dir, exe, newScript, srv
}

func TestQueuedUpdateTurnLifecycleDrainingAndCancel(t *testing.T) {
	t.Run("active router turn queues 202, drains without starving or losing new messages, and cuts over on routerSettled", func(t *testing.T) {
		saveUpdateHooks(t)
		pendingUpdatePollInterval = 20 * time.Millisecond
		updateMaxAttempts = 1

		dir, exe, newScript, ts := newTestReleaseFixture(t, "v0.4.3", "v0.4.4", nil, nil)
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		st, err := loadState(db, dir)
		if err != nil {
			t.Fatal(err)
		}

		restarted := make(chan string, 1)
		version = "v0.4.3"
		releaseRepoURL = ts.URL
		executablePath = func() (string, error) { return exe, nil }
		execUpdated = func(p string) { restarted <- p }

		srv := &Server{home: dir}
		sp := &Super{
			s:    srv,
			db:   db,
			dir:  dir,
			st:   st,
			subs: map[chan struct{}]bool{},
		}
		sp.routerWakeCh = make(chan struct{}, 1)
		srv.sup = sp
		t.Cleanup(func() {
			sp.cancelPendingUpdate(false, false)
			sp.pendingUpdWG.Wait()
			sp.mu.Lock()
			sp.hubUpdating = false
			sp.pendingUpdate = nil
			sp.mu.Unlock()
		})

		// Simulate an active Router turn with pending ack AND mid-flight delivery.
		sp.mu.Lock()
		askedAt := time.Now().Add(-10 * time.Second)
		sp.routerAskedAt = askedAt
		sp.routerPendingAck = []pendingRouterDelivery{{seq: 1, triggerIDs: []string{"t-active"}}}
		sp.routerDelivering = map[string]bool{"t-active": true}
		// Collie already replied during the active turn so routerSettled settles cleanly.
		sp.addEntryLocked("collie", mainThread, "已完成这一轮回复", "", "")
		sp.mu.Unlock()

		// 1) POST /api/update returns 202 Accepted immediately with queued metadata.
		rec := httptest.NewRecorder()
		srv.selfUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/update", nil))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("POST /api/update during active turn = %d, want 202: %s", rec.Code, rec.Body.String())
		}
		var res map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res["ok"] != true || res["queued"] != true || res["from"] != "v0.4.3" || res["version"] != "v0.4.4" || res["reason"] != "router_turn" {
			t.Fatalf("unexpected 202 payload: %+v", res)
		}

		// 2) Wait until background pre-download finishes staging; exe must remain v0.4.3.
		waitUntil(t, 2*time.Second, "pre-download ready", func() bool {
			pu := sp.pendingUpdateView()
			return pu != nil && pu.DownloadState == "ready" && pu.State == "queued"
		})
		if curExe, _ := os.ReadFile(exe); !strings.Contains(string(curExe), "v0.4.3") {
			t.Fatalf("exe must not be replaced before turn finishes: %q", string(curExe))
		}

		// 3) Verify /api/version and superStateWithLive expose pending_update.
		vRec := httptest.NewRecorder()
		srv.getVersion(vRec, httptest.NewRequest(http.MethodGet, "/api/version", nil))
		if !strings.Contains(vRec.Body.String(), `"pending_update"`) || !strings.Contains(vRec.Body.String(), `"download_state":"ready"`) {
			t.Fatalf("/api/version missing pending_update ready: %s", vRec.Body.String())
		}
		sv := srv.superStateWithLive(nil)
		if sv.PendingUpdate == nil || sv.PendingUpdate.Version != "v0.4.4" || sv.PendingUpdate.DownloadState != "ready" {
			t.Fatalf("superView missing pending_update: %+v", sv.PendingUpdate)
		}

		// 4) Draining gates: isHubUpdating() is true; Dream, Handover, EngineSwitch, Worker GC, Briefing are blocked.
		if !sp.isHubUpdating() {
			t.Fatal("isHubUpdating() must be true while manual pendingUpdate is draining")
		}
		if err := sp.StartDream(context.Background(), "manual"); err == nil {
			t.Fatal("StartDream must be blocked while pendingUpdate is draining")
		}
		if _, err := sp.RequestHandover(context.Background()); !errors.Is(err, ErrHandoverHubUpdating) {
			t.Fatalf("RequestHandover = %v, want ErrHandoverHubUpdating", err)
		}
		if err := sp.handoverPreflight(context.Background()); !errors.Is(err, ErrHandoverHubUpdating) {
			t.Fatalf("handoverPreflight = %v, want ErrHandoverHubUpdating", err)
		}
		sp.mu.Lock()
		_, gcOK := sp.gcReadyLocked(time.Now())
		memOK := sp.memGuardWindowReadyLocked()
		// Add a new human chat message while draining: must stay queued with reason="updating".
		uEntry := sp.addEntryLocked("user", mainThread, "等重启后再处理我这条", "", "")
		sp.st.Triggers = append(sp.st.Triggers, &Trigger{
			ID:     "t-new-queued",
			At:     time.Now(),
			Source: "chat",
			Thread: mainThread,
			Text:   "等重启后再处理我这条",
			Entry:  uEntry.ID,
			Status: "queued",
		})
		sp.changedLocked()
		ms, _ := sp.computeMsgStatesLocked(routerView{Alive: true, Status: "working"}, false, time.Now())
		sp.mu.Unlock()
		if gcOK || memOK {
			t.Fatalf("worker GC / memGuard must be blocked while draining: gcOK=%v memOK=%v", gcOK, memOK)
		}
		if got := ms[uEntry.ID]; got.State != "queued" || got.Reason != "updating" {
			t.Fatalf("new message state = %+v, want queued/updating", got)
		}

		// 5) Still blocked while routerPendingAck / routerDelivering remain non-empty.
		select {
		case p := <-restarted:
			t.Fatalf("cutover fired prematurely while routerPendingAck/routerDelivering active: %s", p)
		case <-time.After(60 * time.Millisecond):
		}

		// Clear routerDelivering and routerPendingAck, then run routerSettled (current turn completes).
		sp.mu.Lock()
		delete(sp.routerDelivering, "t-active")
		sp.routerPendingAck = nil
		sp.mu.Unlock()
		sp.routerSettled(context.Background(), "pane-1")

		// 6) Cutover must fire promptly despite queued trigger t-new-queued (anti-starvation).
		select {
		case gotExe := <-restarted:
			if gotExe != exe {
				t.Fatalf("execUpdated path = %q, want %q", gotExe, exe)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("cutover did not trigger after routerSettled")
		}
		if gotBin, _ := os.ReadFile(exe); string(gotBin) != newScript {
			t.Fatalf("exe not atomically swapped: %q", string(gotBin))
		}
		if leftovers, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*")); len(leftovers) != 0 {
			t.Fatalf("temp files leaked after cutover: %v", leftovers)
		}
		// Queued trigger must be durably flushed to SQLite so zero messages are lost across exec.
		reloaded, err := loadState(db, dir)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, tr := range reloaded.Triggers {
			if tr.ID == "t-new-queued" && tr.Status == "queued" {
				found = true
			}
		}
		if !found {
			t.Fatal("queued trigger lost across update cutover flush")
		}
		if pu := sp.pendingUpdateView(); pu == nil || pu.State != "restarting" {
			t.Fatalf("pending_update after cutover = %+v, want state=restarting", pu)
		}
	})

	t.Run("cancel queued update removes staged file, clears draining, and wakes router loop", func(t *testing.T) {
		saveUpdateHooks(t)
		pendingUpdatePollInterval = 20 * time.Millisecond
		updateMaxAttempts = 1

		dir, exe, _, ts := newTestReleaseFixture(t, "v0.4.3", "v0.4.4", nil, nil)
		restarted := make(chan string, 1)
		version = "v0.4.3"
		releaseRepoURL = ts.URL
		executablePath = func() (string, error) { return exe, nil }
		execUpdated = func(p string) { restarted <- p }

		sp := &Super{
			st:   &State{Settings: Settings{}},
			subs: map[chan struct{}]bool{},
		}
		sp.routerWakeCh = make(chan struct{}, 1)
		srv := &Server{sup: sp}
		sp.s = srv
		t.Cleanup(func() {
			sp.cancelPendingUpdate(false, false)
			sp.pendingUpdWG.Wait()
		})

		// Router has an active turn with pendingAck only (covers len(routerPendingAck) > 0 check).
		sp.mu.Lock()
		sp.routerPendingAck = []pendingRouterDelivery{{seq: 1, triggerIDs: []string{"t1"}}}
		sp.mu.Unlock()

		rec := httptest.NewRecorder()
		srv.selfUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/update", nil))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("POST /api/update with routerPendingAck = %d, want 202: %s", rec.Code, rec.Body.String())
		}
		waitUntil(t, 2*time.Second, "staged file created", func() bool {
			pu := sp.pendingUpdateView()
			return pu != nil && pu.DownloadState == "ready"
		})
		stagedBefore, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*"))
		if len(stagedBefore) != 1 {
			t.Fatalf("expected 1 staged temp file before cancel, got %v", stagedBefore)
		}

		// Drain any prior wake signal so we strictly verify cancel calls wakeRouterLoop().
		select {
		case <-sp.routerWakeCh:
		default:
		}

		cRec := httptest.NewRecorder()
		srv.cancelUpdate(cRec, httptest.NewRequest(http.MethodPost, "/api/update/cancel", nil))
		if cRec.Code != 200 || !strings.Contains(cRec.Body.String(), `"canceled":true`) {
			t.Fatalf("POST /api/update/cancel = %d %s", cRec.Code, cRec.Body.String())
		}
		if sp.isHubUpdating() || sp.pendingUpdateView() != nil {
			t.Fatalf("state not cleared after cancel: updating=%v pu=%+v", sp.isHubUpdating(), sp.pendingUpdateView())
		}
		if leftovers, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*")); len(leftovers) != 0 {
			t.Fatalf("staged temp files not deleted on cancel: %v", leftovers)
		}
		select {
		case <-sp.routerWakeCh:
		default:
			t.Fatal("cancelUpdate must wakeRouterLoop() to immediately resume queued deliveries")
		}
		// Release routerPendingAck; execUpdated must NEVER run after cancel.
		sp.mu.Lock()
		sp.routerPendingAck = nil
		sp.mu.Unlock()
		select {
		case p := <-restarted:
			t.Fatalf("execUpdated ran after cancel: %s", p)
		case <-time.After(80 * time.Millisecond):
		}

		// Idempotent second cancel returns 200 canceled:false.
		cRec2 := httptest.NewRecorder()
		srv.cancelUpdate(cRec2, httptest.NewRequest(http.MethodPost, "/api/update/cancel", nil))
		if cRec2.Code != 200 || !strings.Contains(cRec2.Body.String(), `"canceled":false`) {
			t.Fatalf("second cancel = %d %s", cRec2.Code, cRec2.Body.String())
		}

		// Cancel during restarting state must return 409.
		sp.mu.Lock()
		sp.pendingUpdate = &pendingUpdate{version: "v0.4.4", state: "restarting"}
		sp.mu.Unlock()
		cRec3 := httptest.NewRecorder()
		srv.cancelUpdate(cRec3, httptest.NewRequest(http.MethodPost, "/api/update/cancel", nil))
		if cRec3.Code != http.StatusConflict {
			t.Fatalf("cancel during restarting = %d, want 409: %s", cRec3.Code, cRec3.Body.String())
		}
		sp.mu.Lock()
		sp.pendingUpdate = nil
		sp.mu.Unlock()
	})

	t.Run("pre-download failure clears pending state, wakes router loop, and records manual update_error", func(t *testing.T) {
		saveUpdateHooks(t)
		pendingUpdatePollInterval = 20 * time.Millisecond
		updateMaxAttempts = 1

		var failDl atomic.Bool
		failDl.Store(true)
		dir, exe, _, ts := newTestReleaseFixture(t, "v0.4.3", "v0.4.4", &failDl, nil)
		version = "v0.4.3"
		releaseRepoURL = ts.URL
		executablePath = func() (string, error) { return exe, nil }

		sp := &Super{
			st:   &State{Settings: Settings{}},
			subs: map[chan struct{}]bool{},
		}
		sp.routerWakeCh = make(chan struct{}, 1)
		srv := &Server{sup: sp}
		sp.s = srv
		t.Cleanup(func() {
			sp.cancelPendingUpdate(false, false)
			sp.pendingUpdWG.Wait()
		})

		sp.mu.Lock()
		sp.routerDelivering = map[string]bool{"t-inflight": true}
		sp.mu.Unlock()

		rec := httptest.NewRecorder()
		srv.selfUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/update", nil))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("POST /api/update with routerDelivering = %d, want 202: %s", rec.Code, rec.Body.String())
		}

		waitUntil(t, 2*time.Second, "failed pre-download clears pendingUpdate and records error", func() bool {
			return sp.pendingUpdateView() == nil && !sp.isHubUpdating() && sp.lastUpdateErrorView() != nil
		})
		if leftovers, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*")); len(leftovers) != 0 {
			t.Fatalf("temp files leaked after pre-download failure: %v", leftovers)
		}
		select {
		case <-sp.routerWakeCh:
		default:
			t.Fatal("failed pre-download must wakeRouterLoop() so queued messages are not stuck")
		}
	})
}

func TestAutoUpdateGuardrailsBackoffAndToggle(t *testing.T) {
	t.Run("guardrail 1: strictly allows only same-major newer stable semver releases", func(t *testing.T) {
		cases := []struct {
			have, latest string
			want         bool
		}{
			{"dev", "v0.4.4", false},
			{"dev-632e07b", "v0.4.4", false},
			{"unknown", "v0.4.4", false},
			{"", "v0.4.4", false},
			{"v0.4.3-rc.1", "v0.4.4", false},
			{"v0.4.3-beta.2", "v0.4.4", false},
			{"v0.4.3", "v0.4.4-rc.1", false},
			{"v0.4.3", "v0.4.4-beta.1", false},
			{"v0.4.3", "v0.4.4+build.1", false},
			{"v0.4.3", "v1.0.0", false}, // major bump 0 -> 1 blocked
			{"v1.9.9", "v2.0.0", false}, // major bump 1 -> 2 blocked
			{"v0.4.3", "v0.4.3", false}, // same version
			{"v0.4.4", "v0.4.3", false}, // downgrade
			{"v0.4.3", "v0.4.4", true},  // patch bump allowed
			{"v0.4.3", "v0.5.0", true},  // minor bump allowed
			{"v1.2.3", "v1.3.0", true},  // same-major minor bump allowed
		}
		for _, tc := range cases {
			if got := autoUpdateEligible(tc.have, tc.latest); got != tc.want {
				t.Errorf("autoUpdateEligible(%q, %q) = %v, want %v", tc.have, tc.latest, got, tc.want)
			}
		}

		// End-to-end check: dev-* current version never queues auto-update.
		saveUpdateHooks(t)
		version = "dev-2b9fb71"
		sp := &Super{st: &State{Settings: defaultSettings(t.TempDir())}, subs: map[chan struct{}]bool{}}
		srv := &Server{sup: sp}
		sp.s = srv
		if srv.maybeAutoUpdate(context.Background(), "v0.4.4") {
			t.Fatal("dev-* build must NEVER trigger auto-update")
		}
		version = "v0.4.3"
		if srv.maybeAutoUpdate(context.Background(), "v1.0.0") {
			t.Fatal("major bump v0.4.3 -> v1.0.0 must NEVER trigger auto-update")
		}
		if srv.maybeAutoUpdate(context.Background(), "v0.4.4-rc.1") {
			t.Fatal("prerelease target must NEVER trigger auto-update")
		}
	})

	t.Run("settings default auto_update=true (including legacy rows) and persist toggle", func(t *testing.T) {
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })

		// Legacy settings row without auto_update key must default to true.
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('settings','{"router_kind":"claude","worker_kind":"claude"}')`); err != nil {
			t.Fatal(err)
		}
		st, err := loadState(db, dir)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Settings.autoUpdateEnabled() {
			t.Fatal("legacy settings without auto_update must default to enabled")
		}
		srv := &Server{home: dir}
		sp := &Super{s: srv, db: db, dir: dir, st: st, subs: map[chan struct{}]bool{}}
		srv.sup = sp

		// GET /api/super/settings emits explicit auto_update:true.
		getRec := httptest.NewRecorder()
		srv.superSettings(getRec, httptest.NewRequest(http.MethodGet, "/api/super/settings", nil))
		if !strings.Contains(getRec.Body.String(), `"auto_update":true`) {
			t.Fatalf("GET /api/super/settings missing auto_update:true: %s", getRec.Body.String())
		}

		// Lightweight toggle POST /api/super/settings {auto_update:false} persists false.
		offRec := httptest.NewRecorder()
		srv.superSaveSettings(offRec, httptest.NewRequest(http.MethodPost, "/api/super/settings", strings.NewReader(`{"auto_update":false}`)))
		if offRec.Code != 200 || sp.autoUpdateEnabled() {
			t.Fatalf("disabling auto_update failed: code=%d enabled=%v body=%s", offRec.Code, sp.autoUpdateEnabled(), offRec.Body.String())
		}

		// Subsequent full settings save omitting auto_update must NOT clobber false back to true.
		saveRec := httptest.NewRecorder()
		srv.superSaveSettings(saveRec, httptest.NewRequest(http.MethodPost, "/api/super/settings", strings.NewReader(`{"settings":{"router_kind":"claude","worker_kind":"claude"}}`)))
		if saveRec.Code != 200 || sp.autoUpdateEnabled() {
			t.Fatalf("settings save without auto_update clobbered false: code=%d enabled=%v", saveRec.Code, sp.autoUpdateEnabled())
		}
	})

	t.Run("guardrail 2 & 3: idle-only silent cutover, zero chat noise, exponential backoff & cap, disable cancels auto queue", func(t *testing.T) {
		saveUpdateHooks(t)
		pendingUpdatePollInterval = 15 * time.Millisecond
		updateMaxAttempts = 1
		autoUpdateRetryBase = 40 * time.Millisecond
		autoUpdateRetryMax = 200 * time.Millisecond
		autoUpdateMaxFailures = 2

		var failDl atomic.Bool
		dir, exe, newScript, ts := newTestReleaseFixture(t, "v0.4.3", "v0.4.4", &failDl, nil)
		restarted := make(chan string, 2)
		version = "v0.4.3"
		releaseRepoURL = ts.URL
		executablePath = func() (string, error) { return exe, nil }
		execUpdated = func(p string) { restarted <- p }

		sp := &Super{
			st:   &State{Settings: defaultSettings(dir)},
			subs: map[chan struct{}]bool{},
		}
		sp.routerWakeCh = make(chan struct{}, 1)
		srv := &Server{sup: sp}
		sp.s = srv
		t.Cleanup(func() {
			sp.cancelPendingUpdate(false, false)
			sp.pendingUpdWG.Wait()
			sp.mu.Lock()
			sp.hubUpdating = false
			sp.pendingUpdate = nil
			sp.mu.Unlock()
		})

		// Part A: Exponential backoff & failure cap on repeated failures for v0.4.4 (zero chat entries, zero manual update_error).
		failDl.Store(true)
		if !srv.maybeAutoUpdate(context.Background(), "v0.4.4") {
			t.Fatal("first auto-update attempt should start")
		}
		waitUntil(t, 2*time.Second, "first auto failure recorded", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return sp.pendingUpdate == nil && sp.autoUpdFailures == 1
		})
		// Immediately retrying inside backoff window must be skipped.
		if srv.maybeAutoUpdate(context.Background(), "v0.4.4") {
			t.Fatal("auto-update must respect exponential backoff window")
		}
		if len(sp.st.Entries) != 0 || sp.lastUpdateErrorView() != nil {
			t.Fatalf("failed auto-update must remain silent: entries=%d err=%+v", len(sp.st.Entries), sp.lastUpdateErrorView())
		}

		// Wait past first backoff (40ms) and trigger second failure -> hits autoUpdateMaxFailures=2 cap.
		time.Sleep(50 * time.Millisecond)
		if !srv.maybeAutoUpdate(context.Background(), "v0.4.4") {
			t.Fatal("second auto-update attempt after backoff should start")
		}
		waitUntil(t, 2*time.Second, "second auto failure hits cap", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return sp.pendingUpdate == nil && sp.autoUpdFailures == 2
		})
		time.Sleep(100 * time.Millisecond)
		if srv.maybeAutoUpdate(context.Background(), "v0.4.4") {
			t.Fatal("auto-update must stop retrying v0.4.4 after reaching failure cap")
		}

		// Part B: Turning auto_update off & back on resets backoff; disabling while auto-queued cancels staged binary immediately.
		failDl.Store(false)
		sp.mu.Lock()
		sp.resetAutoUpdateBackoffLocked()
		sp.routerAskedAt = time.Now().Add(-10 * time.Second)
		sp.mu.Unlock()

		if !srv.maybeAutoUpdate(context.Background(), "v0.4.4") {
			t.Fatal("auto-update should queue during active router turn")
		}
		waitUntil(t, 2*time.Second, "auto-update pre-downloaded while router active", func() bool {
			pu := sp.pendingUpdateView()
			return pu != nil && pu.Source == "auto" && pu.DownloadState == "ready"
		})
		// Auto-update waiting for idle must NOT interrupt active turn or block new turns.
		if sp.isHubUpdating() {
			t.Fatal("auto-update waiting for idle should stay silent/non-blocking until cutover")
		}
		select {
		case p := <-restarted:
			t.Fatalf("auto-update cut over while router turn still active: %s", p)
		default:
		}

		// User turns off auto_update -> immediately cancels auto-queued update & removes staged file.
		offRec := httptest.NewRecorder()
		srv.superSaveSettings(offRec, httptest.NewRequest(http.MethodPost, "/api/super/settings", strings.NewReader(`{"auto_update":false}`)))
		if offRec.Code != 200 {
			t.Fatalf("disable auto_update = %d", offRec.Code)
		}
		if sp.pendingUpdateView() != nil {
			t.Fatalf("disabling auto_update must cancel active auto pendingUpdate: %+v", sp.pendingUpdateView())
		}
		if leftovers, _ := filepath.Glob(filepath.Join(dir, ".collie.new.*")); len(leftovers) != 0 {
			t.Fatalf("staged file leaked after disabling auto_update: %v", leftovers)
		}
		if srv.maybeAutoUpdate(context.Background(), "v0.4.4") {
			t.Fatal("maybeAutoUpdate must not trigger while auto_update is disabled")
		}

		// Part C: Re-enable auto_update -> queues during turn -> routerSettled wakes & silently cuts over with 0 chat entries.
		onRec := httptest.NewRecorder()
		srv.superSaveSettings(onRec, httptest.NewRequest(http.MethodPost, "/api/super/settings", strings.NewReader(`{"auto_update":true}`)))
		if onRec.Code != 200 {
			t.Fatalf("re-enable auto_update = %d", onRec.Code)
		}
		if !srv.maybeAutoUpdate(context.Background(), "v0.4.4") {
			t.Fatal("auto-update should re-queue after re-enabling")
		}
		waitUntil(t, 2*time.Second, "auto-update staged ready again", func() bool {
			pu := sp.pendingUpdateView()
			return pu != nil && pu.DownloadState == "ready"
		})
		// End the active turn -> auto cutover runs silently.
		sp.mu.Lock()
		sp.routerAskedAt = time.Time{}
		sp.notifyPendingUpdateWakeLocked()
		sp.mu.Unlock()

		select {
		case gotExe := <-restarted:
			if gotExe != exe {
				t.Fatalf("auto cutover exe = %q, want %q", gotExe, exe)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("auto-update did not cut over after router became idle")
		}
		if gotBin, _ := os.ReadFile(exe); string(gotBin) != newScript {
			t.Fatalf("auto-update exe content mismatch: %q", string(gotBin))
		}
		if len(sp.st.Entries) != 0 {
			t.Fatalf("auto-update must add zero chat entries (zero noise), got %d", len(sp.st.Entries))
		}
	})
}
