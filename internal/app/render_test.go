package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/term"
)

// writes keeps each write to it, and fails them with err if it is set.
type writes struct {
	got []string
	err error
}

func (w *writes) Write(p []byte) (int, error) {
	w.got = append(w.got, string(p))
	if w.err != nil {
		return 0, w.err
	}
	return len(p), nil
}

// renderBefore is what render wrote before it kept its buffer: Flush into a
// strings.Builder between BeginSync and EndSync.
func renderBefore(f, prev *screen.Frame) string {
	var sb strings.Builder
	term.BeginSync(&sb)
	f.Flush(&sb, prev)
	term.EndSync(&sb)
	return sb.String()
}

// clone copies a frame, which the next render can change.
func clone(f *screen.Frame) *screen.Frame {
	if f == nil {
		return nil
	}
	g := screen.NewFrame(f.Cols, f.Rows)
	copy(g.Cells, f.Cells)
	g.Cursor = f.Cursor
	return g
}

// The sequences of render are those of term.
func TestSyncSequences(t *testing.T) {
	var b, e strings.Builder
	term.BeginSync(&b)
	term.EndSync(&e)
	if b.String() != beginSync || e.String() != endSync {
		t.Errorf("render writes %q and %q, term %q and %q", beginSync, endSync, b.String(), e.String())
	}
}

// Each render writes once, and the bytes are those of before, frame after
// frame: output with styles, links, wide characters and emoji, a cursor that
// moves and hides, a prompt over the panes, and a write that fails.
func TestRenderWritesAsBefore(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	withRenderer(t, a)
	a.panes["left"] = testPane(t, "")
	a.panes["left"].BlockID = "left"
	a.relayout()
	out := &writes{}
	a.out = out
	steps := []func(){
		func() { feedLeft(a, "Hello \x1b[34mCool\x1b[0m\r\n") },
		func() { feedLeft(a, "中文éか\u3099 🇮🇹 👍🏽\r\n") },
		func() { feedLeft(a, "\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\\r\n") },
		func() { feedLeft(a, "\x1b[?25l") },
		func() { feedLeft(a, "\x1b[?25h\x1b[3;4H") },
		func() {},
		func() { a.prompt("Name", "first", func(string) {}) },
		func() { out.err = errors.New("broken pipe") },
		func() { out.err = nil; feedLeft(a, strings.Repeat("x", 30)+"\r\n") },
		func() { a.modal = nil },
		func() { feedLeft(a, "\x1b[2J") },
	}
	for i, step := range steps {
		step()
		prev := clone(a.prev)
		out.got = nil
		a.render()
		if len(out.got) != 1 {
			t.Fatalf("step %d: %d writes, want 1", i, len(out.got))
		}
		if want := renderBefore(a.prev, prev); out.got[0] != want {
			t.Fatalf("step %d:\n got %q\nwant %q", i, out.got[0], want)
		}
	}
}

// A very large frame does not leave its buffer behind; the next frames use
// one of their size again.
func TestRenderDropsALargeBuffer(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	withRenderer(t, a)
	out := &writes{}
	a.out = out
	a.sizeHook = func() term.Size { return term.Size{Cols: 600, Rows: 200} }
	a.panes["left"] = testPane(t, "")
	a.panes["left"].BlockID = "left"
	a.relayout()
	feedLeft(a, "\x1b_rex1;1;{\"type\":\"resize\",\"cols\":299,\"rows\":199}\x1b\\")
	feedLeft(a, "\x1b[H"+strings.Repeat(strings.Repeat("\x1b[31ma\x1b[32mb", 149)+"\r\n", 198))
	a.render()
	if n := len(out.got[len(out.got)-1]); n <= maxOutBuf {
		t.Fatalf("the large frame has %d bytes, not more than %d", n, maxOutBuf)
	}
	if a.outBuf != nil {
		t.Errorf("render keeps %d bytes after the large frame", cap(a.outBuf))
	}
	a.render() // nothing changed: a small frame
	if a.outBuf == nil || cap(a.outBuf) > maxOutBuf {
		t.Errorf("render keeps %d bytes after a small frame", cap(a.outBuf))
	}
}
