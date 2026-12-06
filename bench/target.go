package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// target is a multiplexer under test. Each one has a server of its own, so
// the user's sessions are never part of a run.
type target interface {
	name() string
	// setup starts a server with a session whose focused pane runs the echo
	// program. flood adds a pane beside it that writes without end; windows
	// is the total number of windows, each with an echo program.
	setup(flood bool, windows int) error
	client() (env, argv []string) // attaches to the session
	server() int                  // the server's process ID, or 0
	teardown()
}

type direct struct{}

func (direct) name() string                 { return "direct" }
func (direct) setup(bool, int) error        { return nil }
func (direct) client() (env, argv []string) { return nil, []string{self, "-pane", "echo"} }
func (direct) server() int                  { return 0 }
func (direct) teardown()                    {}

type tmux struct{ sock string }

func (t *tmux) name() string { return "tmux" }

func (t *tmux) run(args ...string) (string, error) {
	cmd := exec.Command("tmux", append([]string{"-u", "-S", t.sock, "-f", "/dev/null"}, args...)...)
	cmd.Env = append(os.Environ(), "TMUX=", "TERM=xterm-256color")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("tmux %v: %w: %s", args, err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

func (t *tmux) setup(flood bool, windows int) error {
	dir, err := os.MkdirTemp("", "bench")
	if err != nil {
		return err
	}
	t.sock = filepath.Join(dir, "s")
	if _, err := t.run("new-session", "-d", "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows), self, "-pane", "echo"); err != nil {
		return err
	}
	for i := 1; i < windows; i++ {
		if _, err := t.run("new-window", "-d", self, "-pane", "echo"); err != nil {
			return err
		}
	}
	if flood {
		_, err = t.run("split-window", "-d", "-h", self, "-pane", "flood")
	}
	return err
}

func (t *tmux) client() (env, argv []string) {
	return nil, []string{"tmux", "-u", "-S", t.sock, "attach"}
}

func (t *tmux) server() int {
	s, _ := t.run("display-message", "-p", "#{pid}")
	pid, _ := strconv.Atoi(s)
	return pid
}

func (t *tmux) teardown() {
	t.run("kill-server")
	os.RemoveAll(filepath.Dir(t.sock))
}

type trex struct {
	bin, dir string
	cmd      *exec.Cmd
}

func (t *trex) name() string { return "trex" }
func (t *trex) sock() string { return filepath.Join(t.dir, "s.sock") }

func (t *trex) setup(flood bool, windows int) (err error) {
	if t.dir, err = os.MkdirTemp("", "bench"); err != nil {
		return err
	}
	cfg := filepath.Join(t.dir, "init.lua")
	if err := os.WriteFile(cfg, nil, 0o600); err != nil {
		return err
	}
	t.cmd = exec.Command("rex", "server", "run", "--listen", t.sock(),
		"--state-dir", filepath.Join(t.dir, "state"), "--restore=false")
	t.cmd.Env = append(os.Environ(), "REX_CONFIG="+cfg)
	if err := t.cmd.Start(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var c *rexapi.Control
	for {
		if c, err = rexapi.Dial(ctx, t.sock(), "trex-bench", "0", ""); err == nil {
			break
		}
		if ctx.Err() != nil {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	defer c.Close()
	pane := func(mode string) map[string]any {
		return map[string]any{"block": map[string]any{"flavor": session.ShellFlavor,
			"options": map[string]any{"shell": "none", "command": []string{self, "-pane", mode}}}}
	}
	var created struct {
		SessionID string `json:"session_id"`
	}
	if err := c.Call(ctx, "session.create", map[string]any{"label": "bench",
		"initial_windows": []any{map[string]any{"layout": pane("echo")}}}, &created); err != nil {
		return err
	}
	sid := map[string]any{"session_id": created.SessionID}
	var att struct {
		View rexapi.View `json:"view"`
	}
	if err := c.Call(ctx, "session.attach", sid, &att); err != nil {
		return err
	}
	first := att.View.Windows[0].WindowID
	for i := 1; i < windows; i++ {
		if err := c.Call(ctx, "session.new_window", map[string]any{"session_id": created.SessionID, "layout": pane("echo")}, nil); err != nil {
			return err
		}
	}
	if err := c.Call(ctx, "session.focus_window", map[string]any{"session_id": created.SessionID, "window_id": first}, nil); err != nil {
		return err
	}
	if flood {
		return c.Call(ctx, "session.new_split", map[string]any{"session_id": created.SessionID,
			"direction": "horizontal", "side": "after", "layout": pane("flood"), "focus": false}, nil)
	}
	return nil
}

func (t *trex) client() (env, argv []string) {
	return []string{"XDG_STATE_HOME=" + t.dir}, []string{t.bin, "-S", t.sock(), "bench"}
}

func (t *trex) server() int { return t.cmd.Process.Pid }

func (t *trex) teardown() {
	if t.cmd != nil && t.cmd.Process != nil {
		t.cmd.Process.Signal(syscall.SIGINT)
		t.cmd.Wait()
	}
	os.RemoveAll(t.dir)
}
