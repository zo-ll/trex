package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const cols, rows = 120, 40

// host takes the place of the terminal: it runs a command on a pty and
// notes when a text reaches it. It does not draw, so no terminal is part of
// the result.
type host struct {
	pty, slave *os.File
	cmd        *exec.Cmd

	mu    sync.Mutex
	want  []byte
	found chan time.Time
	tail  []byte
	bytes int64
}

func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

func startHost(env []string, argv ...string) (*host, error) {
	fd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	m := os.NewFile(uintptr(fd), "/dev/ptmx")
	var n, unlock int32
	if err := ioctl(m, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		return nil, err
	}
	if err := ioctl(m, syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		return nil, err
	}
	ws := [4]uint16{rows, cols}
	if err := ioctl(m, syscall.TIOCSWINSZ, unsafe.Pointer(&ws)); err != nil {
		return nil, err
	}
	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	h := &host{pty: m, slave: s, cmd: exec.Command(argv[0], argv[1:]...)}
	h.cmd.Env = append(append(os.Environ(), "TERM=xterm-256color", "TMUX="), env...)
	h.cmd.Stdin, h.cmd.Stdout, h.cmd.Stderr = s, s, s
	h.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	return h, nil
}

// start runs the command; before it, expect can set what to look for.
func (h *host) start() error {
	err := h.cmd.Start()
	h.slave.Close()
	if err != nil {
		return err
	}
	go h.read()
	return nil
}

func (h *host) read() {
	buf := make([]byte, 256<<10)
	for {
		n, err := h.pty.Read(buf)
		now := time.Now()
		if err != nil {
			return
		}
		h.mu.Lock()
		h.bytes += int64(n)
		if h.want != nil {
			b := append(h.tail, buf[:n]...)
			if bytes.Contains(b, h.want) {
				h.want = nil
				h.found <- now
			}
			h.tail = append([]byte(nil), b[max(0, len(b)-3):]...)
		}
		h.mu.Unlock()
	}
}

// expect returns a channel that gets the time when s reaches the terminal.
func (h *host) expect(s string) <-chan time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.want, h.tail, h.found = []byte(s), nil, make(chan time.Time, 1)
	return h.found
}

// press sends a key and returns the time until s reaches the terminal.
func (h *host) press(key, s string, limit time.Duration) (time.Duration, error) {
	ch := h.expect(s)
	t0 := time.Now()
	if _, err := h.pty.WriteString(key); err != nil {
		return 0, err
	}
	select {
	case t := <-ch:
		return t.Sub(t0), nil
	case <-time.After(limit):
		return 0, fmt.Errorf("no answer to key %q in %v", key, limit)
	}
}

func (h *host) total() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.bytes
}

func (h *host) stop() {
	h.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { h.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		h.cmd.Process.Kill()
		<-done
	}
	h.pty.Close()
}
