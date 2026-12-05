package collie

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// herdrConn is a minimal client for one herdr socket API: newline-delimited
// JSON requests of the form {"id","method","params"} answered by
// {"id","result"} or {"id","error":{"code","message"}}. dial reaches the socket
// either directly (this machine) or through a node tunnel (another machine).
type herdrConn struct {
	dial func(ctx context.Context) (net.Conn, error)
	seq  atomic.Uint64
}

var (
	herdrBootWait              = 10 * time.Second
	herdrReconnectWait         = 4 * time.Second
	herdrDialPollInterval      = 200 * time.Millisecond
	herdrRetryDelay            = 150 * time.Millisecond
	herdrStartCooldown         = int64(30)
	herdrRecoveredGuard        = int64(5)
	herdrSystemdProbeTimeout   = 2 * time.Second
	herdrSystemdFallbackWindow = 2 * time.Second
	startHerdrServerFn         = startHerdrServer
	herdrGOOS                  = runtime.GOOS
	herdrLookPath              = exec.LookPath
	herdrSystemdUserReachable  = probeHerdrSystemdUserSession
	herdrUserHomeDir           = os.UserHomeDir
	herdrFindBin               = findBin
	herdrStartCmd              = func(cmd *exec.Cmd) error { return cmd.Start() }
	herdrWaitCmd               = func(cmd *exec.Cmd) error { return cmd.Wait() }
)

func unixDialer(socket string) func(ctx context.Context) (net.Conn, error) {
	var everConnected atomic.Bool
	return func(ctx context.Context) (net.Conn, error) {
		c, err := dialHerdrWithState(ctx, socket, &everConnected)
		if err != nil {
			return nil, fmt.Errorf("herdr socket unavailable (is `herdr server` running?): %w", err)
		}
		return c, nil
	}
}

// dialHerdr connects to this computer's herdr. Nothing there (a restart, a
// logout: herdr stopped with the session, Collie's service came back on its
// own): start herdr's server in the background and try again.
func dialHerdr(ctx context.Context, socket string) (net.Conn, error) {
	return dialHerdrWithState(ctx, socket, nil)
}

func dialHerdrWithState(ctx context.Context, socket string, everConnected *atomic.Bool) (net.Conn, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", socket)
	if err == nil {
		if everConnected != nil {
			everConnected.Store(true)
		}
		if clearHerdrBootWait(socket) {
			// A fresh boot succeeded; allow a future crash restart after a brief
			// anti-thrash guard instead of waiting out the full 30s failure cooldown.
			relaxHerdrStartCooldown()
		}
		return c, nil
	}
	if ctx.Err() != nil {
		return nil, err
	}

	now := time.Now()
	var waitUntil time.Time
	launched := startHerdrServerFn()
	if launched {
		waitUntil = now.Add(herdrBootWait)
		setHerdrBootWait(socket, waitUntil)
	} else if until := activeHerdrBootWait(socket, now); !until.IsZero() {
		// Another goroutine just launched herdr for this socket; share its boot wait window.
		waitUntil = until
	} else if everConnected != nil && everConnected.Load() && isHerdrTransientDialErr(err) {
		// Socket was healthy before and just dropped (e.g. systemd restarting
		// herdr-server); wait briefly for the restarted process to re-bind.
		waitUntil = now.Add(herdrReconnectWait)
	}
	if waitUntil.IsZero() {
		return nil, err
	}

	poll := herdrDialPollInterval
	if poll <= 0 {
		poll = 200 * time.Millisecond
	}
	for time.Now().Before(waitUntil) {
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(poll):
		}
		if c, err2 := d.DialContext(ctx, "unix", socket); err2 == nil {
			if everConnected != nil {
				everConnected.Store(true)
			}
			clearHerdrBootWait(socket)
			if launched {
				relaxHerdrStartCooldown()
			}
			return c, nil
		} else {
			err = err2
		}
	}
	return nil, err
}

func relaxHerdrStartCooldown() {
	if herdrStartCooldown <= herdrRecoveredGuard {
		return
	}
	floor := time.Now().Unix() - (herdrStartCooldown - herdrRecoveredGuard)
	for {
		cur := herdrStarted.Load()
		if cur <= floor {
			return
		}
		if herdrStarted.CompareAndSwap(cur, floor) {
			return
		}
	}
}

func isHerdrTransientDialErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, os.ErrNotExist) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "connection refused") || strings.Contains(low, "no such file") || strings.Contains(low, "connection reset")
}

func isHerdrIdempotentRead(method string) bool {
	switch method {
	case "workspace.list", "pane.list", "agent.list", "agent.get", "pane.get", "pane.read", "pane.layout", "pane.process_info":
		return true
	}
	return false
}

func isHerdrTransportErr(err error) bool {
	if err == nil {
		return false
	}
	var he *HerdrError
	if errors.As(err, &he) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "eof") || strings.Contains(low, "broken pipe") ||
		strings.Contains(low, "connection reset") || strings.Contains(low, "connection refused") ||
		strings.Contains(low, "no such file")
}

func isHerdrUnavailableErr(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "herdr socket unavailable") || isHerdrTransportErr(err)
}

var (
	herdrStarted    atomic.Int64 // unix seconds of the last start we made
	herdrBootMu     sync.Mutex
	herdrBootSocket string
	herdrBootUntil  time.Time // until which an in-flight start may still be binding
)

func setHerdrBootWait(socket string, until time.Time) {
	herdrBootMu.Lock()
	herdrBootSocket = socket
	herdrBootUntil = until
	herdrBootMu.Unlock()
}

func activeHerdrBootWait(socket string, now time.Time) time.Time {
	herdrBootMu.Lock()
	defer herdrBootMu.Unlock()
	if herdrBootSocket == socket && herdrBootUntil.After(now) {
		return herdrBootUntil
	}
	return time.Time{}
}

func clearHerdrBootWait(socket string) bool {
	herdrBootMu.Lock()
	defer herdrBootMu.Unlock()
	if herdrBootSocket == socket && !herdrBootUntil.IsZero() {
		herdrBootSocket = ""
		herdrBootUntil = time.Time{}
		return true
	}
	return false
}

const minHerdrVersion = "0.9.0"

var (
	herdrVerCacheMu sync.Mutex
	herdrVerCache   = map[string]struct {
		ver string
		at  time.Time
	}{}
	probeHerdrVersionFn = probeHerdrVersionExec
)

// parseHerdrVersion extracts a normalized major.minor.patch string from output
// like "herdr 0.9.5" or "0.9.5-beta". Returns "" if no semver prefix is found.
func parseHerdrVersion(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	for _, tok := range strings.Fields(s) {
		t := strings.TrimPrefix(strings.TrimPrefix(tok, "v"), "V")
		if cut := strings.IndexAny(t, "-+"); cut >= 0 {
			t = t[:cut]
		}
		parts := strings.Split(t, ".")
		if len(parts) < 2 || len(parts) > 3 {
			continue
		}
		ok := true
		for _, p := range parts {
			if p == "" {
				ok = false
				break
			}
			for i := 0; i < len(p); i++ {
				if p[i] < '0' || p[i] > '9' {
					ok = false
					break
				}
			}
		}
		if ok {
			if len(parts) == 2 {
				return parts[0] + "." + parts[1] + ".0"
			}
			return t
		}
	}
	return ""
}

// herdrVersionOutdated reports whether ver is a known herdr version strictly
// older than minHerdrVersion (0.9.0). Empty/unparseable versions return false.
func herdrVersionOutdated(ver string) bool {
	got := parseHerdrVersion(ver)
	min := parseHerdrVersion(minHerdrVersion)
	if got == "" || min == "" {
		return false
	}
	gp := strings.Split(got, ".")
	mp := strings.Split(min, ".")
	for i := 0; i < 3; i++ {
		gv, _ := strconv.Atoi(gp[i])
		mv, _ := strconv.Atoi(mp[i])
		if gv != mv {
			return gv < mv
		}
	}
	return false
}

func probeHerdrVersionExec(home string) string {
	bin := findBin("herdr", home)
	if bin == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return ""
	}
	return parseHerdrVersion(string(out))
}

func localHerdrVersion(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	now := time.Now()
	herdrVerCacheMu.Lock()
	if c, ok := herdrVerCache[home]; ok && now.Sub(c.at) < 60*time.Second {
		herdrVerCacheMu.Unlock()
		return c.ver
	}
	herdrVerCacheMu.Unlock()

	ver := probeHerdrVersionFn(home)
	herdrVerCacheMu.Lock()
	herdrVerCache[home] = struct {
		ver string
		at  time.Time
	}{ver: ver, at: now}
	herdrVerCacheMu.Unlock()
	return ver
}

func probeHerdrSystemdUserSession() bool {
	systemctl, err := herdrLookPath("systemctl")
	if err != nil || systemctl == "" {
		return false
	}
	timeout := herdrSystemdProbeTimeout
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return exec.CommandContext(ctx, systemctl, "--user", "show-environment").Run() == nil
}

func herdrSystemdRunPath() string {
	if herdrGOOS != "linux" {
		return ""
	}
	sr, err := herdrLookPath("systemd-run")
	if err != nil || sr == "" || !herdrSystemdUserReachable() {
		return ""
	}
	return sr
}

func buildHerdrServerCmd(bin, home, systemdRun string) *exec.Cmd {
	var cmd *exec.Cmd
	if systemdRun != "" {
		cmd = exec.Command(systemdRun, "--user", "--scope", "--collect", "--quiet", "--description=herdr server", "--", bin, "server")
	} else {
		cmd = exec.Command(bin, "server")
	}
	cmd.Dir = home
	// herdr starts agents by name in a shell that inherits its PATH.
	if codex := desktopCodex(home); codex != "" {
		dirs := append(filepath.SplitList(os.Getenv("PATH")), filepath.Dir(codex))
		cmd.Env = append(cmd.Environ(), "PATH="+strings.Join(dirs, string(os.PathListSeparator)))
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlives us, like the one a terminal starts
	return cmd
}

func cmdPid(cmd *exec.Cmd) int {
	if cmd != nil && cmd.Process != nil {
		return cmd.Process.Pid
	}
	return 0
}

// startHerdrServer runs `herdr server` detached, at most once in herdrStartCooldown seconds.
// On Linux with a reachable user systemd session, it launches inside a transient user scope
// so restarting collie-hub.service cannot cgroup-kill herdr or its running workers.
func startHerdrServer() bool {
	now := time.Now().Unix()
	last := herdrStarted.Load()
	if now-last < herdrStartCooldown || !herdrStarted.CompareAndSwap(last, now) {
		return false
	}
	home, _ := herdrUserHomeDir()
	bin := herdrFindBin("herdr", home)
	if bin == "" {
		return false
	}
	startFn := herdrStartCmd
	waitFn := herdrWaitCmd
	fbWindow := herdrSystemdFallbackWindow
	if sr := herdrSystemdRunPath(); sr != "" {
		cmd := buildHerdrServerCmd(bin, home, sr)
		err := startFn(cmd)
		if err == nil {
			startedAt := time.Now()
			log.Printf("herdr was not running: started `herdr server` via systemd-run scope (pid %d)", cmdPid(cmd))
			go func() {
				if werr := waitFn(cmd); werr != nil && time.Since(startedAt) < fbWindow {
					log.Printf("systemd-run herdr server exited early (%v); falling back to setsid", werr)
					fb := buildHerdrServerCmd(bin, home, "")
					if ferr := startFn(fb); ferr != nil {
						log.Printf("start herdr server fallback: %v", ferr)
						return
					}
					log.Printf("herdr was not running: started `herdr server` via setsid fallback (pid %d)", cmdPid(fb))
					_ = waitFn(fb)
				}
			}()
			return true
		}
		log.Printf("start herdr server via systemd-run: %v; falling back to setsid", err)
	}
	cmd := buildHerdrServerCmd(bin, home, "")
	if err := startFn(cmd); err != nil {
		log.Printf("start herdr server: %v", err)
		return false
	}
	log.Printf("herdr was not running: started `herdr server` (pid %d)", cmdPid(cmd))
	go func() { _ = waitFn(cmd) }()
	return true
}

type HerdrError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *HerdrError) Error() string { return e.Code + ": " + e.Message }

// call sends one request on a fresh connection and returns the raw result.
// Safe read-only methods retry once on a mid-flight transport drop so a herdr
// restart heals transparently without surfacing transient errors.
func (h *herdrConn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	res, err := h.callOnce(ctx, method, params)
	if err == nil || ctx.Err() != nil || !isHerdrIdempotentRead(method) || !isHerdrTransportErr(err) {
		return res, err
	}
	delay := herdrRetryDelay
	if delay > 0 {
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(delay):
		}
	}
	return h.callOnce(ctx, method, params)
}

func (h *herdrConn) callOnce(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if params == nil {
		params = map[string]any{}
	}
	conn, err := h.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	} else {
		conn.SetDeadline(time.Now().Add(30 * time.Second))
	}
	if ctx.Done() != nil {
		stopCancel := context.AfterFunc(ctx, func() {
			_ = conn.SetDeadline(time.Now())
		})
		defer stopCancel()
	}

	id := "co-" + strconv.FormatUint(h.seq.Add(1), 10)
	req, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return nil, err
	}

	r := bufio.NewReaderSize(conn, 256*1024)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return nil, fmt.Errorf("herdr %s: %w", method, err)
		}
		var env struct {
			ID     string          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *HerdrError     `json:"error"`
		}
		if json.Unmarshal(line, &env) != nil || env.ID != id {
			continue
		}
		if env.Error != nil {
			return nil, env.Error
		}
		return env.Result, nil
	}
}

// ---- typed views over the parts of the API Collie uses ----

type Workspace struct {
	ID          string `json:"workspace_id"`
	Label       string `json:"label"`
	Number      int    `json:"number"`
	AgentStatus string `json:"agent_status"`
	PaneCount   int    `json:"pane_count"`
	Focused     bool   `json:"focused"`
}

type Pane struct {
	ID            string  `json:"pane_id"`
	WorkspaceID   string  `json:"workspace_id"`
	TabID         string  `json:"tab_id"`
	Agent         *string `json:"agent"`
	DisplayAgent  *string `json:"display_agent"`
	AgentStatus   string  `json:"agent_status"`
	Cwd           *string `json:"cwd"`
	ForegroundCwd *string `json:"foreground_cwd"`
	Title         *string `json:"terminal_title_stripped"`
	Revision      uint64  `json:"revision"`
	Focused       bool    `json:"focused"`
}

type Agent struct {
	Name          *string `json:"name"`
	PaneID        string  `json:"pane_id"`
	WorkspaceID   string  `json:"workspace_id"`
	Agent         *string `json:"agent"`
	DisplayAgent  *string `json:"display_agent"`
	AgentStatus   string  `json:"agent_status"`
	Cwd           *string `json:"cwd"`
	Ready         bool    `json:"interactive_ready"`
	LaunchPending bool    `json:"launch_pending"`
	StateSeq      uint64  `json:"state_change_seq"`
	TerminalTitle string  `json:"terminal_title_stripped"`
	Session       *struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	} `json:"agent_session"`
}

type ReadResult struct {
	Text      string `json:"text"`
	Revision  uint64 `json:"revision"`
	Truncated bool   `json:"truncated"`
}

type Rect struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type PaneProcess struct {
	PID     int      `json:"pid"`
	Name    string   `json:"name"`
	Argv    []string `json:"argv"`
	Cmdline string   `json:"cmdline"`
	Cwd     string   `json:"cwd"`
}

type PaneProcessInfo struct {
	PaneID              string        `json:"pane_id"`
	ShellPID            int           `json:"shell_pid"`
	ForegroundGroupID   int           `json:"foreground_process_group_id"`
	ForegroundProcesses []PaneProcess `json:"foreground_processes"`
}

func (h *Herdr) Workspaces(ctx context.Context) ([]Workspace, error) {
	var r struct {
		Workspaces []Workspace `json:"workspaces"`
	}
	err := h.Call(ctx, "workspace.list", nil, &r)
	return r.Workspaces, err
}

func (h *Herdr) Panes(ctx context.Context) ([]Pane, error) {
	var r struct {
		Panes []Pane `json:"panes"`
	}
	err := h.Call(ctx, "pane.list", nil, &r)
	return r.Panes, err
}

func (h *Herdr) Agents(ctx context.Context) ([]Agent, error) {
	var r struct {
		Agents []Agent `json:"agents"`
	}
	err := h.Call(ctx, "agent.list", nil, &r)
	return r.Agents, err
}

func (h *Herdr) Read(ctx context.Context, paneID, source, format string, lines int) (ReadResult, error) {
	p := map[string]any{"pane_id": paneID, "source": source, "format": format, "strip_ansi": format != "ansi"}
	if lines > 0 {
		p["lines"] = lines
	}
	var r struct {
		Read ReadResult `json:"read"`
	}
	err := h.Call(ctx, "pane.read", p, &r)
	return r.Read, err
}

func (h *Herdr) ProcessInfo(ctx context.Context, paneID string) (PaneProcessInfo, error) {
	var r struct {
		ProcessInfo PaneProcessInfo `json:"process_info"`
	}
	err := h.Call(ctx, "pane.process_info", map[string]any{"pane_id": paneID}, &r)
	return r.ProcessInfo, err
}

func (h *Herdr) PaneSize(ctx context.Context, paneID string) (Rect, error) {
	var r struct {
		Layout struct {
			Panes []struct {
				ID   string `json:"pane_id"`
				Rect Rect   `json:"rect"`
			} `json:"panes"`
		} `json:"layout"`
	}
	if err := h.Call(ctx, "pane.layout", map[string]any{"pane_id": paneID}, &r); err != nil {
		return Rect{}, err
	}
	for _, p := range r.Layout.Panes {
		if p.ID == paneID {
			return p.Rect, nil
		}
	}
	return Rect{Width: 120, Height: 40}, nil
}

// CreateWorkspace opens a new workspace (one shell pane) without stealing the
// TUI user's focus and returns its root pane id.
func (h *Herdr) CreateWorkspace(ctx context.Context, machine, cwd, label string) (workspaceID, paneID string, err error) {
	var r struct {
		Workspace struct {
			ID string `json:"workspace_id"`
		} `json:"workspace"`
		RootPane struct {
			ID string `json:"pane_id"`
		} `json:"root_pane"`
	}
	p := map[string]any{"label": label, "focus": false, "_machine": machine}
	if cwd != "" {
		p["cwd"] = cwd
	}
	err = h.Call(ctx, "workspace.create", p, &r)
	return r.Workspace.ID, r.RootPane.ID, err
}
