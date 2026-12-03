package collie

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func setupTCCGuardTest(t *testing.T) {
	t.Helper()
	origGOOS := desktopGOOS
	origFDA := macOSFDAProbeFn
	tccPermGuard.reset()
	resetMacOSFDACache()
	forgetDesktopRows()
	claudeDesktopFiles.Lock()
	claudeDesktopFiles.m = map[string]struct {
		mod time.Time
		v   claudeDesktopJSON
	}{}
	claudeDesktopFiles.Unlock()
	t.Cleanup(func() {
		desktopGOOS = origGOOS
		macOSFDAProbeFn = origFDA
		tccPermGuard.reset()
		resetMacOSFDACache()
		forgetDesktopRows()
		claudeDesktopFiles.Lock()
		claudeDesktopFiles.m = map[string]struct {
			mod time.Time
			v   claudeDesktopJSON
		}{}
		claudeDesktopFiles.Unlock()
	})
}

func writeClaudeDesktopSession(t *testing.T, baseDir, org, proj, file, cliID, title, cwd string) string {
	t.Helper()
	dir := filepath.Join(baseDir, "claude-code-sessions", org, proj)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	nowMs := time.Now().UnixMilli()
	body := `{"sessionId":"local_s1","cliSessionId":"` + cliID + `","cwd":"` + cwd + `","title":"` + title + `","createdAt":` +
		strconvFormatInt(nowMs) + `,"lastActivityAt":` + strconvFormatInt(nowMs) + `}`
	p := filepath.Join(dir, file)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func strconvFormatInt(v int64) string {
	// Small helper to avoid extra imports when building test JSON.
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func newProbeCounter() (*sync.Mutex, map[string]int, func(string)) {
	var mu sync.Mutex
	counts := map[string]int{}
	fn := func(p string) {
		mu.Lock()
		counts[filepath.Clean(p)]++
		mu.Unlock()
	}
	return &mu, counts, fn
}

func probeCount(mu *sync.Mutex, counts map[string]int, p string) int {
	mu.Lock()
	defer mu.Unlock()
	return counts[filepath.Clean(p)]
}

func TestTCCClaudeDesktopPermDeniedProbedOnce(t *testing.T) {
	t.Run("root app dir EPERM probed once while permitted sibling still works", func(t *testing.T) {
		setupTCCGuardTest(t)
		home := t.TempDir()
		desktopGOOS = "darwin"
		macOSFDAProbeFn = func(string) bool { return true }

		claudeDir := filepath.Join(home, "Library", "Application Support", "Claude")
		claude3pDir := filepath.Join(home, "Library", "Application Support", "Claude-3p")
		if err := os.MkdirAll(filepath.Join(claudeDir, "claude-code-sessions"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeClaudeDesktopSession(t, claude3pDir, "org1", "proj1", "local_ok.json", "cli-3p-ok", "Allowed Session", "/tmp/work")

		mu, counts, onProbe := newProbeCounter()
		tccPermGuard.mu.Lock()
		tccPermGuard.onProbe = onProbe
		tccPermGuard.openFn = func(p string) (*os.File, error) {
			if filepath.Clean(p) == filepath.Clean(claudeDir) {
				return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.EPERM}
			}
			return os.Open(p)
		}
		tccPermGuard.mu.Unlock()

		s := &Server{home: home}
		for i := 0; i < 6; i++ {
			forgetDesktopRows()
			rows := s.claudeDesktopRows()
			if len(rows) != 1 || rows[0].session != "cli-3p-ok" {
				t.Fatalf("poll %d: got rows %+v, want single allowed session cli-3p-ok", i, rows)
			}
		}
		if got := probeCount(mu, counts, claudeDir); got != 1 {
			t.Fatalf("denied Claude dir probed %d times across 6 polls, want 1", got)
		}
		if got := probeCount(mu, counts, filepath.Join(claudeDir, "claude-code-sessions")); got != 0 {
			t.Fatalf("child claude-code-sessions probed %d times after parent EPERM, want 0", got)
		}
		if got := probeCount(mu, counts, claude3pDir); got < 6 {
			t.Fatalf("permitted sibling Claude-3p probed %d times, want >= 6", got)
		}
	})

	t.Run("sessions subdir EPERM skips both subdir and parent on subsequent polls", func(t *testing.T) {
		setupTCCGuardTest(t)
		home := t.TempDir()
		desktopGOOS = "darwin"
		macOSFDAProbeFn = func(string) bool { return true }

		claudeDir := filepath.Join(home, "Library", "Application Support", "Claude")
		sessionsDir := filepath.Join(claudeDir, "claude-code-sessions")
		if err := os.MkdirAll(sessionsDir, 0o755); err != nil {
			t.Fatal(err)
		}

		mu, counts, onProbe := newProbeCounter()
		tccPermGuard.mu.Lock()
		tccPermGuard.onProbe = onProbe
		tccPermGuard.readDirFn = func(p string) ([]os.DirEntry, error) {
			if filepath.Clean(p) == filepath.Clean(sessionsDir) {
				return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.EPERM}
			}
			return os.ReadDir(p)
		}
		tccPermGuard.mu.Unlock()

		s := &Server{home: home}
		for i := 0; i < 6; i++ {
			forgetDesktopRows()
			if rows := s.claudeDesktopRows(); len(rows) != 0 {
				t.Fatalf("poll %d: unexpected rows %+v", i, rows)
			}
		}
		if got := probeCount(mu, counts, sessionsDir); got != 1 {
			t.Fatalf("denied sessionsDir probed %d times across 6 polls, want 1", got)
		}
		if got := probeCount(mu, counts, claudeDir); got != 1 {
			t.Fatalf("parent claudeDir probed %d times after sessionsDir denied, want 1", got)
		}
	})

	t.Run("real chmod 0000 dir and nested org subdir probed once", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores chmod 0000 permission bits")
		}
		setupTCCGuardTest(t)
		home := t.TempDir()
		desktopGOOS = "darwin"
		macOSFDAProbeFn = func(string) bool { return true }

		claudeDir := filepath.Join(home, "Library", "Application Support", "Claude")
		claude3pDir := filepath.Join(home, "Library", "Application Support", "Claude-3p")
		if err := os.MkdirAll(filepath.Join(claudeDir, "claude-code-sessions"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(claudeDir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(claudeDir, 0o755) })

		deniedOrg := filepath.Join(claude3pDir, "claude-code-sessions", "org-denied")
		if err := os.MkdirAll(deniedOrg, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(deniedOrg, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(deniedOrg, 0o755) })

		writeClaudeDesktopSession(t, claude3pDir, "org-ok", "proj1", "local_good.json", "cli-good", "Good Session", "/tmp/good")

		mu, counts, onProbe := newProbeCounter()
		tccPermGuard.mu.Lock()
		tccPermGuard.onProbe = onProbe
		tccPermGuard.mu.Unlock()

		s := &Server{home: home}
		for i := 0; i < 5; i++ {
			forgetDesktopRows()
			rows := s.claudeDesktopRows()
			if len(rows) != 1 || rows[0].session != "cli-good" {
				t.Fatalf("poll %d: got rows %+v, want cli-good", i, rows)
			}
		}
		if got := probeCount(mu, counts, claudeDir); got != 1 {
			t.Fatalf("chmod 0000 Claude dir probed %d times across 5 polls, want 1", got)
		}
		if got := probeCount(mu, counts, deniedOrg); got != 1 {
			t.Fatalf("chmod 0000 nested org dir probed %d times across 5 polls, want 1", got)
		}
	})
}

func TestTCCClaudeDesktopFDAGateNoPopupByDefault(t *testing.T) {
	setupTCCGuardTest(t)
	home := t.TempDir()
	desktopGOOS = "darwin"

	claudeDir := filepath.Join(home, "Library", "Application Support", "Claude")
	writeClaudeDesktopSession(t, claudeDir, "org1", "proj1", "local_1.json", "cli-fda-1", "FDA Session", "/tmp/fda")

	var fdaChecks atomic.Int32
	macOSFDAProbeFn = func(string) bool {
		fdaChecks.Add(1)
		return false
	}

	mu, counts, onProbe := newProbeCounter()
	tccPermGuard.mu.Lock()
	tccPermGuard.onProbe = onProbe
	tccPermGuard.mu.Unlock()

	t.Setenv("COLLIE_CLAUDE_DESKTOP", "")
	s := &Server{home: home}
	for i := 0; i < 5; i++ {
		forgetDesktopRows()
		if rows := s.claudeDesktopRows(); len(rows) != 0 {
			t.Fatalf("without FDA, expected 0 rows to avoid TCC prompt loop, got %+v", rows)
		}
	}
	if got := probeCount(mu, counts, claudeDir); got != 0 {
		t.Fatalf("without FDA, Claude dir should never be touched, got %d probes", got)
	}
	if got := fdaChecks.Load(); got != 1 {
		t.Fatalf("FDA probe should be cached once per home, got %d calls", got)
	}

	// Explicit opt-in enables scanning even when FDA is false (still protected by EPERM guard).
	t.Setenv("COLLIE_CLAUDE_DESKTOP", "1")
	if rows := s.claudeDesktopRows(); len(rows) != 1 || rows[0].session != "cli-fda-1" {
		t.Fatalf("with COLLIE_CLAUDE_DESKTOP=1, expected cli-fda-1, got %+v", rows)
	}

	// Explicit opt-out disables scanning even when FDA is true.
	resetMacOSFDACache()
	macOSFDAProbeFn = func(string) bool { return true }
	t.Setenv("COLLIE_CLAUDE_DESKTOP", "0")
	before := probeCount(mu, counts, claudeDir)
	if rows := s.claudeDesktopRows(); len(rows) != 0 {
		t.Fatalf("with COLLIE_CLAUDE_DESKTOP=0, expected 0 rows, got %+v", rows)
	}
	if after := probeCount(mu, counts, claudeDir); after != before {
		t.Fatalf("with COLLIE_CLAUDE_DESKTOP=0, expected no new probes (%d -> %d)", before, after)
	}

	// Default with FDA=true enables scanning automatically with zero regression.
	t.Setenv("COLLIE_CLAUDE_DESKTOP", "")
	if rows := s.claudeDesktopRows(); len(rows) != 1 || rows[0].session != "cli-fda-1" {
		t.Fatalf("with FDA=true, expected cli-fda-1, got %+v", rows)
	}
}

func TestTCCMacOSContainerBackgroundPathSkip(t *testing.T) {
	setupTCCGuardTest(t)
	home := t.TempDir()
	desktopGOOS = "darwin"
	macOSFDAProbeFn = func(string) bool { return false }

	containerPath := filepath.Join(home, "Library", "Containers", "com.example.app", "Data")
	groupPath := filepath.Join(home, "Library", "Group Containers", "group.example.app")
	normalPath := filepath.Join(home, "workspace", "repo")

	if !shouldSkipMacOSBackgroundPath(home, containerPath) {
		t.Fatalf("expected ~/Library/Containers path to be skipped without FDA")
	}
	if !shouldSkipMacOSBackgroundPath(home, groupPath) {
		t.Fatalf("expected ~/Library/Group Containers path to be skipped without FDA")
	}
	if shouldSkipMacOSBackgroundPath(home, normalPath) {
		t.Fatalf("normal workspace path must not be skipped")
	}

	// sameDir must not call EvalSymlinks on macOS app containers when FDA is absent.
	mu, counts, onProbe := newProbeCounter()
	tccPermGuard.mu.Lock()
	tccPermGuard.onProbe = onProbe
	tccPermGuard.mu.Unlock()
	t.Setenv("HOME", home)
	if sameDir(containerPath, normalPath) {
		t.Fatal("unrelated paths should not match")
	}
	if got := probeCount(mu, counts, containerPath); got != 0 {
		t.Fatalf("sameDir probed containerPath %d times without FDA, want 0", got)
	}

	// With FDA granted, container paths are no longer blocked.
	resetMacOSFDACache()
	macOSFDAProbeFn = func(string) bool { return true }
	if shouldSkipMacOSBackgroundPath(home, containerPath) {
		t.Fatalf("container path should be allowed when FDA is granted")
	}
}

func TestTCCPermGlobDoesNotSwallowEPERM(t *testing.T) {
	t.Run("multi-level glob EPERM probed once", func(t *testing.T) {
		setupTCCGuardTest(t)
		root := t.TempDir()
		sessionsDir := filepath.Join(root, "sessions")
		if err := os.MkdirAll(sessionsDir, 0o755); err != nil {
			t.Fatal(err)
		}

		mu, counts, onProbe := newProbeCounter()
		tccPermGuard.mu.Lock()
		tccPermGuard.onProbe = onProbe
		tccPermGuard.readDirFn = func(p string) ([]os.DirEntry, error) {
			if filepath.Clean(p) == filepath.Clean(sessionsDir) {
				return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.EPERM}
			}
			return os.ReadDir(p)
		}
		tccPermGuard.mu.Unlock()

		pattern := filepath.Join(sessionsDir, "*", "*", "*", "rollout-*.jsonl")
		for i := 0; i < 5; i++ {
			m, err := tccPermGuard.glob(pattern)
			if err != nil {
				t.Fatalf("unexpected glob error: %v", err)
			}
			if len(m) != 0 {
				t.Fatalf("expected 0 matches on denied dir, got %v", m)
			}
		}
		if got := probeCount(mu, counts, sessionsDir); got != 1 {
			t.Fatalf("sessionsDir probed %d times across 5 globs, want 1", got)
		}
	})

	t.Run("literal child after wildcard marks denied parent subdir", func(t *testing.T) {
		setupTCCGuardTest(t)
		root := t.TempDir()
		deniedProj := filepath.Join(root, "projects", "proj-denied")
		okProj := filepath.Join(root, "projects", "proj-ok")
		if err := os.MkdirAll(deniedProj, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(okProj, 0o755); err != nil {
			t.Fatal(err)
		}
		wantFile := filepath.Join(okProj, "sess-2.jsonl")
		if err := os.WriteFile(wantFile, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		mu, counts, onProbe := newProbeCounter()
		tccPermGuard.mu.Lock()
		tccPermGuard.onProbe = onProbe
		tccPermGuard.lstatFn = func(p string) (os.FileInfo, error) {
			if strings.HasPrefix(filepath.Clean(p), filepath.Clean(deniedProj)+string(filepath.Separator)) {
				return nil, &fs.PathError{Op: "lstat", Path: p, Err: syscall.EPERM}
			}
			return os.Lstat(p)
		}
		tccPermGuard.mu.Unlock()

		// Poll 1 probes sess-1.jsonl -> hits EPERM under proj-denied -> circuit-breaks proj-denied.
		if m, err := tccPermGuard.glob(filepath.Join(root, "projects", "*", "sess-1.jsonl")); err != nil || len(m) != 0 {
			t.Fatalf("poll 1: got (%v, %v), want (nil, nil)", m, err)
		}
		// Poll 2 looks for a DIFFERENT file sess-2.jsonl -> skips proj-denied completely, finds okProj/sess-2.jsonl.
		m, err := tccPermGuard.glob(filepath.Join(root, "projects", "*", "sess-2.jsonl"))
		if err != nil || len(m) != 1 || m[0] != wantFile {
			t.Fatalf("poll 2: got (%v, %v), want [%s]", m, err, wantFile)
		}
		if got := probeCount(mu, counts, filepath.Join(deniedProj, "sess-1.jsonl")); got != 1 {
			t.Fatalf("denied child probed %d times, want 1", got)
		}
		if got := probeCount(mu, counts, filepath.Join(deniedProj, "sess-2.jsonl")); got != 0 {
			t.Fatalf("second lookup under denied parent should be skipped, got %d probes", got)
		}
	})

	t.Run("ENOENT is not tripped and bad pattern returns ErrBadPattern", func(t *testing.T) {
		setupTCCGuardTest(t)
		root := t.TempDir()
		missing := filepath.Join(root, "later")
		pattern := filepath.Join(missing, "*.json")
		if m, err := tccPermGuard.glob(pattern); err != nil || len(m) != 0 {
			t.Fatalf("missing dir glob: got (%v, %v)", m, err)
		}
		if tccPermGuard.isDenied(missing) {
			t.Fatal("ENOENT directory must not be marked permission-denied")
		}
		if err := os.MkdirAll(missing, 0o755); err != nil {
			t.Fatal(err)
		}
		created := filepath.Join(missing, "a.json")
		if err := os.WriteFile(created, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if m, err := tccPermGuard.glob(pattern); err != nil || len(m) != 1 || m[0] != created {
			t.Fatalf("created dir glob: got (%v, %v), want [%s]", m, err, created)
		}
		if _, err := tccPermGuard.glob(filepath.Join(root, "[unclosed", "*.json")); !errors.Is(err, filepath.ErrBadPattern) {
			t.Fatalf("bad pattern error = %v, want filepath.ErrBadPattern", err)
		}
	})
}

func TestTCCExternalAndGuessCodexPermDeniedProbedOnce(t *testing.T) {
	setupTCCGuardTest(t)
	home := t.TempDir()
	codexRoot := filepath.Join(home, ".codex")
	codexSessions := filepath.Join(codexRoot, "sessions")
	claudeSessions := filepath.Join(home, ".claude", "sessions")
	claudeProjects := filepath.Join(home, ".claude", "projects")
	agyBrain := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	agyDaemon := filepath.Join(home, ".gemini", "antigravity", "daemon")
	chatGPTApp := filepath.Join(home, "Applications", "ChatGPT.app")

	for _, d := range []string{codexSessions, claudeSessions, claudeProjects, agyBrain, agyDaemon, chatGPTApp} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	deniedSet := map[string]bool{
		filepath.Clean(codexSessions):  true,
		filepath.Clean(claudeSessions): true,
		filepath.Clean(claudeProjects): true,
		filepath.Clean(agyBrain):       true,
		filepath.Clean(agyDaemon):      true,
		filepath.Clean(chatGPTApp):     true,
	}

	mu, counts, onProbe := newProbeCounter()
	tccPermGuard.mu.Lock()
	tccPermGuard.onProbe = onProbe
	tccPermGuard.readDirFn = func(p string) ([]os.DirEntry, error) {
		if deniedSet[filepath.Clean(p)] {
			return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.EPERM}
		}
		return os.ReadDir(p)
	}
	tccPermGuard.openFn = func(p string) (*os.File, error) {
		if deniedSet[filepath.Clean(p)] {
			return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.EPERM}
		}
		return os.Open(p)
	}
	tccPermGuard.statFn = func(p string) (os.FileInfo, error) {
		if deniedSet[filepath.Clean(p)] {
			return nil, &fs.PathError{Op: "stat", Path: p, Err: syscall.EPERM}
		}
		return os.Stat(p)
	}
	tccPermGuard.mu.Unlock()

	t.Setenv("CODEX_HOME", codexRoot)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))

	s := &Server{home: home}
	for i := 0; i < 5; i++ {
		_ = s.claudeRegs()
		s.locateExternalCodex([]*External{{Kind: "codex", Cwd: "/tmp/p", Started: time.Now()}})
		_ = s.guessCodex(codexRoot, "pane-1", "/tmp/p")
		_ = s.guessClaude(filepath.Join(home, ".claude"), "pane-2", "/tmp/p")
		_ = s.recentAgyCLI()
		_ = findAgyDaemonServers(home)
		_, _, _ = readCodexRolloutRateLimits(codexRoot)
		_ = scanClaudeRecentRateLimitNote(filepath.Join(home, ".claude"), time.Now())
		_ = desktopCodexInDirs([]string{filepath.Join(home, "Applications")})
		_ = onbPathExistsAny([]string{chatGPTApp})
	}

	for dir := range deniedSet {
		if got := probeCount(mu, counts, dir); got != 1 {
			t.Errorf("denied path %s probed %d times across 5 polls, want 1", dir, got)
		}
	}
}

func TestTCCPermGuardConcurrentInFlightSingleProbe(t *testing.T) {
	setupTCCGuardTest(t)
	dir := t.TempDir()

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var openCalls atomic.Int32

	tccPermGuard.mu.Lock()
	tccPermGuard.openFn = func(p string) (*os.File, error) {
		openCalls.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return nil, &fs.PathError{Op: "open", Path: p, Err: syscall.EPERM}
	}
	tccPermGuard.mu.Unlock()

	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			if tccPermGuard.probeDir(dir) {
				t.Errorf("expected probeDir to return false on EPERM")
			}
		}()
	}

	<-entered
	// Give sibling goroutines time to park on inFlight before releasing the first probe.
	time.Sleep(25 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := openCalls.Load(); got != 1 {
		t.Fatalf("concurrent probes issued %d OS opens, want 1", got)
	}
	// Additional serial probes must also stay at 0 new calls.
	for i := 0; i < 5; i++ {
		if tccPermGuard.probeDir(dir) {
			t.Fatal("subsequent probeDir should return false")
		}
	}
	if got := openCalls.Load(); got != 1 {
		t.Fatalf("post-denial probes issued %d OS opens, want 1", got)
	}
}

func TestTCCProbeMacOSFullDiskAccessSilent(t *testing.T) {
	t.Run("readable TCC.db returns true", func(t *testing.T) {
		home := t.TempDir()
		tccPath := filepath.Join(home, "Library", "Application Support", "com.apple.TCC", "TCC.db")
		if err := os.MkdirAll(filepath.Dir(tccPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tccPath, []byte("SQLite format 3\x00"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !probeMacOSFullDiskAccess(home) {
			t.Fatal("expected readable TCC.db to report FDA granted")
		}
	})

	t.Run("unreadable TCC.db returns false", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores chmod 0000 permission bits")
		}
		home := t.TempDir()
		tccPath := filepath.Join(home, "Library", "Application Support", "com.apple.TCC", "TCC.db")
		if err := os.MkdirAll(filepath.Dir(tccPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tccPath, []byte("SQLite format 3\x00"), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(tccPath, 0o644) })
		if probeMacOSFullDiskAccess(home) {
			t.Fatal("expected chmod 0000 TCC.db to report FDA absent")
		}
	})
}
