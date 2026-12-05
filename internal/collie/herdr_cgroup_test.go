package collie

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"
)

func stubHerdrLaunchHooks(t *testing.T) {
	t.Helper()
	origGOOS := herdrGOOS
	origLookPath := herdrLookPath
	origReachable := herdrSystemdUserReachable
	origHomeDir := herdrUserHomeDir
	origFindBin := herdrFindBin
	origStartCmd := herdrStartCmd
	origWaitCmd := herdrWaitCmd
	origProbeTimeout := herdrSystemdProbeTimeout
	origFallbackWindow := herdrSystemdFallbackWindow
	origStarted := herdrStarted.Load()
	herdrStarted.Store(0)

	t.Cleanup(func() {
		herdrGOOS = origGOOS
		herdrLookPath = origLookPath
		herdrSystemdUserReachable = origReachable
		herdrUserHomeDir = origHomeDir
		herdrFindBin = origFindBin
		herdrStartCmd = origStartCmd
		herdrWaitCmd = origWaitCmd
		herdrSystemdProbeTimeout = origProbeTimeout
		herdrSystemdFallbackWindow = origFallbackWindow
		herdrStarted.Store(origStarted)
	})
}

func TestBuildHerdrServerCmd(t *testing.T) {
	home := t.TempDir()
	bin := "/usr/local/bin/herdr"

	t.Run("direct_setsid", func(t *testing.T) {
		cmd := buildHerdrServerCmd(bin, home, "")
		wantArgs := []string{bin, "server"}
		if !reflect.DeepEqual(cmd.Args, wantArgs) {
			t.Fatalf("Args = %v, want %v", cmd.Args, wantArgs)
		}
		if cmd.Dir != home {
			t.Fatalf("Dir = %q, want %q", cmd.Dir, home)
		}
		if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
			t.Fatalf("expected SysProcAttr.Setsid=true, got %+v", cmd.SysProcAttr)
		}
		if cmd.Stdin != nil || cmd.Stdout != nil || cmd.Stderr != nil {
			t.Fatalf("expected nil stdio (devnull), got stdin=%v stdout=%v stderr=%v", cmd.Stdin, cmd.Stdout, cmd.Stderr)
		}
	})

	t.Run("systemd_user_scope", func(t *testing.T) {
		cmd := buildHerdrServerCmd(bin, home, "/usr/bin/systemd-run")
		wantArgs := []string{
			"/usr/bin/systemd-run",
			"--user", "--scope", "--collect", "--quiet",
			"--description=herdr server",
			"--",
			bin, "server",
		}
		if !reflect.DeepEqual(cmd.Args, wantArgs) {
			t.Fatalf("Args = %v, want %v", cmd.Args, wantArgs)
		}
		if cmd.Dir != home {
			t.Fatalf("Dir = %q, want %q", cmd.Dir, home)
		}
		if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
			t.Fatalf("expected SysProcAttr.Setsid=true, got %+v", cmd.SysProcAttr)
		}
		if cmd.Stdin != nil || cmd.Stdout != nil || cmd.Stderr != nil {
			t.Fatalf("expected nil stdio (devnull), got stdin=%v stdout=%v stderr=%v", cmd.Stdin, cmd.Stdout, cmd.Stderr)
		}
	})
}

func TestStartHerdrServerSystemdScopeAndFallbacks(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "herdr")

	t.Run("linux_uses_systemd_run_scope_nonblocking", func(t *testing.T) {
		stubHerdrLaunchHooks(t)
		herdrGOOS = "linux"
		herdrUserHomeDir = func() (string, error) { return home, nil }
		herdrFindBin = func(name, h string) string { return bin }
		herdrLookPath = func(file string) (string, error) {
			if file == "systemd-run" {
				return "/usr/bin/systemd-run", nil
			}
			return "", exec.ErrNotFound
		}
		herdrSystemdUserReachable = func() bool { return true }

		var mu sync.Mutex
		var started []*exec.Cmd
		releaseWait := make(chan struct{})
		waitDone := make(chan struct{})
		herdrStartCmd = func(cmd *exec.Cmd) error {
			mu.Lock()
			started = append(started, cmd)
			mu.Unlock()
			return nil
		}
		herdrWaitCmd = func(cmd *exec.Cmd) error {
			<-releaseWait
			close(waitDone)
			return nil
		}

		if ok := startHerdrServer(); !ok {
			t.Fatal("startHerdrServer() = false, want true")
		}
		// Return must be non-blocking even while Wait has not completed.
		mu.Lock()
		gotCount := len(started)
		first := started[0]
		mu.Unlock()
		if gotCount != 1 {
			t.Fatalf("started %d commands, want 1", gotCount)
		}
		wantArgs := []string{
			"/usr/bin/systemd-run",
			"--user", "--scope", "--collect", "--quiet",
			"--description=herdr server",
			"--",
			bin, "server",
		}
		if !reflect.DeepEqual(first.Args, wantArgs) {
			t.Fatalf("Args = %v, want %v", first.Args, wantArgs)
		}
		if first.Dir != home || first.SysProcAttr == nil || !first.SysProcAttr.Setsid {
			t.Fatalf("unexpected Dir/SysProcAttr: dir=%q attr=%+v", first.Dir, first.SysProcAttr)
		}
		close(releaseWait)
		select {
		case <-waitDone:
		case <-time.After(2 * time.Second):
			t.Fatal("background Wait did not finish")
		}
	})

	t.Run("linux_missing_systemd_run_falls_back_to_setsid", func(t *testing.T) {
		stubHerdrLaunchHooks(t)
		herdrGOOS = "linux"
		herdrUserHomeDir = func() (string, error) { return home, nil }
		herdrFindBin = func(name, h string) string { return bin }
		herdrLookPath = func(file string) (string, error) { return "", exec.ErrNotFound }
		probeCalled := false
		herdrSystemdUserReachable = func() bool {
			probeCalled = true
			return true
		}

		var got *exec.Cmd
		waitDone := make(chan struct{})
		herdrStartCmd = func(cmd *exec.Cmd) error {
			got = cmd
			return nil
		}
		herdrWaitCmd = func(cmd *exec.Cmd) error {
			close(waitDone)
			return nil
		}

		if ok := startHerdrServer(); !ok {
			t.Fatal("startHerdrServer() = false, want true")
		}
		<-waitDone
		if probeCalled {
			t.Fatal("expected systemd session probe to be skipped when systemd-run is absent")
		}
		if !reflect.DeepEqual(got.Args, []string{bin, "server"}) {
			t.Fatalf("Args = %v, want [%s server]", got.Args, bin)
		}
		if got.SysProcAttr == nil || !got.SysProcAttr.Setsid {
			t.Fatalf("expected Setsid=true, got %+v", got.SysProcAttr)
		}
	})

	t.Run("linux_unreachable_user_session_falls_back_to_setsid", func(t *testing.T) {
		stubHerdrLaunchHooks(t)
		herdrGOOS = "linux"
		herdrUserHomeDir = func() (string, error) { return home, nil }
		herdrFindBin = func(name, h string) string { return bin }
		herdrLookPath = func(file string) (string, error) { return "/usr/bin/systemd-run", nil }
		herdrSystemdUserReachable = func() bool { return false }

		var got *exec.Cmd
		waitDone := make(chan struct{})
		herdrStartCmd = func(cmd *exec.Cmd) error {
			got = cmd
			return nil
		}
		herdrWaitCmd = func(cmd *exec.Cmd) error {
			close(waitDone)
			return nil
		}

		if ok := startHerdrServer(); !ok {
			t.Fatal("startHerdrServer() = false, want true")
		}
		<-waitDone
		if !reflect.DeepEqual(got.Args, []string{bin, "server"}) {
			t.Fatalf("Args = %v, want [%s server]", got.Args, bin)
		}
	})

	t.Run("linux_systemd_run_start_error_falls_back_synchronously", func(t *testing.T) {
		stubHerdrLaunchHooks(t)
		herdrGOOS = "linux"
		herdrUserHomeDir = func() (string, error) { return home, nil }
		herdrFindBin = func(name, h string) string { return bin }
		herdrLookPath = func(file string) (string, error) { return "/usr/bin/systemd-run", nil }
		herdrSystemdUserReachable = func() bool { return true }

		var calls [][]string
		waitDone := make(chan struct{})
		herdrStartCmd = func(cmd *exec.Cmd) error {
			calls = append(calls, append([]string(nil), cmd.Args...))
			if len(calls) == 1 {
				return errors.New("permission denied")
			}
			return nil
		}
		herdrWaitCmd = func(cmd *exec.Cmd) error {
			close(waitDone)
			return nil
		}

		if ok := startHerdrServer(); !ok {
			t.Fatal("startHerdrServer() = false, want true after setsid fallback")
		}
		<-waitDone
		if len(calls) != 2 {
			t.Fatalf("expected 2 start attempts (systemd-run + setsid fallback), got %d: %v", len(calls), calls)
		}
		if calls[0][0] != "/usr/bin/systemd-run" {
			t.Fatalf("first attempt = %v, want systemd-run", calls[0])
		}
		if !reflect.DeepEqual(calls[1], []string{bin, "server"}) {
			t.Fatalf("fallback attempt = %v, want [%s server]", calls[1], bin)
		}
	})

	t.Run("linux_systemd_run_early_exit_falls_back_to_setsid", func(t *testing.T) {
		stubHerdrLaunchHooks(t)
		herdrGOOS = "linux"
		herdrUserHomeDir = func() (string, error) { return home, nil }
		herdrFindBin = func(name, h string) string { return bin }
		herdrLookPath = func(file string) (string, error) { return "/usr/bin/systemd-run", nil }
		herdrSystemdUserReachable = func() bool { return true }
		herdrSystemdFallbackWindow = 2 * time.Second

		var mu sync.Mutex
		var calls [][]string
		fbWaited := make(chan struct{})
		herdrStartCmd = func(cmd *exec.Cmd) error {
			mu.Lock()
			calls = append(calls, append([]string(nil), cmd.Args...))
			mu.Unlock()
			return nil
		}
		herdrWaitCmd = func(cmd *exec.Cmd) error {
			if cmd.Args[0] == "/usr/bin/systemd-run" {
				return errors.New("exit status 1")
			}
			close(fbWaited)
			return nil
		}

		if ok := startHerdrServer(); !ok {
			t.Fatal("startHerdrServer() = false, want true")
		}
		select {
		case <-fbWaited:
		case <-time.After(2 * time.Second):
			t.Fatal("expected early-exit fallback to launch direct herdr server")
		}
		mu.Lock()
		defer mu.Unlock()
		if len(calls) != 2 {
			t.Fatalf("expected 2 launch attempts, got %d: %v", len(calls), calls)
		}
		if !reflect.DeepEqual(calls[1], []string{bin, "server"}) {
			t.Fatalf("fallback attempt = %v, want [%s server]", calls[1], bin)
		}
	})

	t.Run("linux_systemd_run_late_exit_does_not_fallback", func(t *testing.T) {
		stubHerdrLaunchHooks(t)
		herdrGOOS = "linux"
		herdrUserHomeDir = func() (string, error) { return home, nil }
		herdrFindBin = func(name, h string) string { return bin }
		herdrLookPath = func(file string) (string, error) { return "/usr/bin/systemd-run", nil }
		herdrSystemdUserReachable = func() bool { return true }
		herdrSystemdFallbackWindow = 10 * time.Millisecond

		var mu sync.Mutex
		var calls [][]string
		waitDone := make(chan struct{})
		herdrStartCmd = func(cmd *exec.Cmd) error {
			mu.Lock()
			calls = append(calls, append([]string(nil), cmd.Args...))
			mu.Unlock()
			return nil
		}
		herdrWaitCmd = func(cmd *exec.Cmd) error {
			time.Sleep(30 * time.Millisecond)
			defer close(waitDone)
			return errors.New("signal: terminated")
		}

		if ok := startHerdrServer(); !ok {
			t.Fatal("startHerdrServer() = false, want true")
		}
		<-waitDone
		mu.Lock()
		defer mu.Unlock()
		if len(calls) != 1 {
			t.Fatalf("late exit must not trigger fallback, got %d attempts: %v", len(calls), calls)
		}
	})

	t.Run("darwin_never_invokes_systemd_run", func(t *testing.T) {
		stubHerdrLaunchHooks(t)
		herdrGOOS = "darwin"
		herdrUserHomeDir = func() (string, error) { return home, nil }
		herdrFindBin = func(name, h string) string { return bin }
		herdrLookPath = func(file string) (string, error) {
			t.Fatalf("unexpected LookPath(%q) on darwin", file)
			return "", exec.ErrNotFound
		}
		herdrSystemdUserReachable = func() bool {
			t.Fatal("unexpected systemd user probe on darwin")
			return false
		}

		var got *exec.Cmd
		waitDone := make(chan struct{})
		herdrStartCmd = func(cmd *exec.Cmd) error {
			got = cmd
			return nil
		}
		herdrWaitCmd = func(cmd *exec.Cmd) error {
			close(waitDone)
			return nil
		}

		if ok := startHerdrServer(); !ok {
			t.Fatal("startHerdrServer() = false, want true")
		}
		<-waitDone
		if !reflect.DeepEqual(got.Args, []string{bin, "server"}) {
			t.Fatalf("Args = %v, want [%s server]", got.Args, bin)
		}
		if got.SysProcAttr == nil || !got.SysProcAttr.Setsid {
			t.Fatalf("expected Setsid=true on darwin, got %+v", got.SysProcAttr)
		}
	})
}

func TestProbeHerdrSystemdUserSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stub test")
	}

	writeStub := func(t *testing.T, body string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "systemctl")
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("reachable", func(t *testing.T) {
		stubHerdrLaunchHooks(t)
		p := writeStub(t, "#!/bin/sh\n[ \"$1\" = \"--user\" ] && [ \"$2\" = \"show-environment\" ] && exit 0\nexit 1\n")
		herdrLookPath = func(file string) (string, error) { return p, nil }
		if !probeHerdrSystemdUserSession() {
			t.Fatal("probeHerdrSystemdUserSession() = false, want true")
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		stubHerdrLaunchHooks(t)
		p := writeStub(t, "#!/bin/sh\nexit 1\n")
		herdrLookPath = func(file string) (string, error) { return p, nil }
		if probeHerdrSystemdUserSession() {
			t.Fatal("probeHerdrSystemdUserSession() = true, want false")
		}
	})

	t.Run("timeout_does_not_hang", func(t *testing.T) {
		stubHerdrLaunchHooks(t)
		p := writeStub(t, "#!/bin/sh\nexec sleep 5\n")
		herdrLookPath = func(file string) (string, error) { return p, nil }
		herdrSystemdProbeTimeout = 100 * time.Millisecond
		start := time.Now()
		if probeHerdrSystemdUserSession() {
			t.Fatal("probeHerdrSystemdUserSession() = true on hanging systemctl, want false")
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("probe took %v, expected bounded timeout", elapsed)
		}
	})
}
