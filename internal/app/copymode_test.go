package app

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
)

// copyApp has a focused pane with 60 numbered lines, so the first ones are
// in the scrollback.
func copyApp(t *testing.T) (*app, *strings.Builder) {
	t.Helper()
	a, _ := testApp(t, twoPanes(), "left")
	p := testPane(t, "")
	p.BlockID = "left"
	for i := range 60 {
		p.Term.VTWrite([]byte(fmt.Sprintf("L%02d\r\n", i)))
	}
	a.panes["left"] = p
	a.relayout()
	var out strings.Builder
	a.out = &out
	return a, &out
}

func typeKeys(a *app, keys string) {
	for _, r := range keys {
		k := input.Key{Rune: r}
		if r == '\x1b' {
			k = input.Key{Name: input.KeyEscape}
		}
		a.handleInput(input.Event{Kind: input.EventKey, Key: k})
	}
}

func TestCopyModeCopiesSelection(t *testing.T) {
	a, out := copyApp(t)
	press(a, "[")
	if a.copy == nil {
		t.Fatal("M-q [ did not start copy mode")
	}
	typeKeys(a, "kk0vj$y") // from the start of L58 to the end of L59
	if a.copy != nil {
		t.Fatal("y did not end copy mode")
	}
	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("L58\nL59")) + "\x1b\\"
	if out.String() != want {
		t.Fatalf("host got %q, want %q", out.String(), want)
	}
}

// A resize reflows the lines: copy mode clears the selection instead of
// copying other text, and keeps the keys from the program.
func TestResizeClearsCopySelection(t *testing.T) {
	a, out := copyApp(t)
	var log []sent
	a.sendHook = func(m string, p map[string]any) { log = append(log, sent{m, p}) }
	press(a, "[")
	typeKeys(a, "kvl")
	_ = a.panes["left"].Term.Resize(20, 24, 8, 16)
	typeKeys(a, "l")
	if a.copy == nil || a.copy.sel || out.Len() != 0 || len(log) != 0 {
		t.Fatalf("copy mode on: %v; copied %q, sent %v", a.copy != nil, out.String(), log)
	}
	typeKeys(a, "kvy") // a new selection works
	if out.Len() == 0 {
		t.Fatal("a new selection after the resize copied nothing")
	}
}

func TestCopyModeScrollsToTheCursor(t *testing.T) {
	a, _ := copyApp(t)
	p := a.panes["left"]
	press(a, "[")
	typeKeys(a, "g")
	if !p.ShowsHistory() {
		t.Fatal("g did not scroll to the top of the scrollback")
	}
	if c, ok := a.copyCursor(p, a.layout[0].R); !ok || c.Y != a.layout[0].R.Y {
		t.Fatalf("cursor %+v, want it on the first row of the pane", c)
	}
	typeKeys(a, "q")
	if a.copy != nil || p.ShowsHistory() {
		t.Fatal("q did not end copy mode and return to the live screen")
	}
}

func TestCopyModeKeepsKeysFromTheProgram(t *testing.T) {
	a, _ := copyApp(t)
	var log []sent
	a.sendHook = func(m string, p map[string]any) { log = append(log, sent{m, p}) }
	press(a, "[")
	typeKeys(a, "jvkxz\x1b") // Escape quits, also with a selection
	if a.copy != nil || len(log) != 0 {
		t.Fatalf("copy=%v sent %v", a.copy != nil, log)
	}
	typeKeys(a, "x")
	if count(log, "client.key") != 1 {
		t.Fatal("a key after copy mode did not reach the program")
	}
}

// dragLines drags with the left button over L58 and L59 of copyApp's pane.
func dragLines(a *app, mods input.Mods) {
	y := a.layout[0].R.Y + 21 // L58: the pane shows L37 to L59 and the prompt row
	a.handleMouse(input.Mouse{Press: true, X: 0, Y: y, Mods: mods})
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 1, Y: y + 1, Mods: mods})
	a.handleMouse(input.Mouse{X: 2, Y: y + 1, Mods: mods})
}

// A click in keyboard copy mode must not copy the keyboard selection.
func TestClickDoesNotCopyKeyboardSelection(t *testing.T) {
	a, out := copyApp(t)
	press(a, "[")
	typeKeys(a, "kvl")
	a.handleMouse(input.Mouse{Press: true, X: 1, Y: 2})
	a.handleMouse(input.Mouse{X: 1, Y: 2})
	if out.Len() != 0 {
		t.Fatalf("a click copied %q", out.String())
	}
}

func TestDragCopiesSelection(t *testing.T) {
	a, out := copyApp(t)
	dragLines(a, 0)
	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("L58\nL59")) + "\x1b\\"
	if out.String() != want || a.copy != nil {
		t.Fatalf("host got %q, want %q; copy mode on: %v", out.String(), want, a.copy != nil)
	}
	a.handleMouse(input.Mouse{Press: true, X: 3, Y: 3})
	a.handleMouse(input.Mouse{X: 3, Y: 3})
	if out.String() != want || a.copy != nil {
		t.Fatal("a click copied or started copy mode")
	}
}

func TestDragCopiesSelectionWithoutMotionReport(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "right")
	const text = "copy-this-command"
	p := testPane(t, "echo "+text)
	p.BlockID = "right"
	a.panes[p.BlockID] = p
	a.relayout()
	var out strings.Builder
	a.out = &out
	pl, ok := a.placedBlock(p.BlockID)
	if !ok {
		t.Fatal("right pane has no position")
	}
	x, y := pl.R.X+5, pl.R.Y

	// A click at the same cell must not copy.
	a.handleMouse(input.Mouse{Press: true, X: x, Y: y})
	a.handleMouse(input.Mouse{X: x, Y: y})
	if out.Len() != 0 || a.copy != nil {
		t.Fatal("a click copied or started copy mode")
	}

	// Windows Terminal can send only the press and release of a drag.
	a.handleMouse(input.Mouse{Press: true, X: x, Y: y})
	a.handleMouse(input.Mouse{X: x + len(text) - 1, Y: y})
	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x1b\\"
	if got := out.String(); got != want || a.copy != nil {
		t.Fatalf("host got %q, want %q; copy mode on: %v", got, want, a.copy != nil)
	}
}

// A drag whose selection a resize ended does not start again on the next
// motion: it would select from another position on the reflowed lines.
func TestResizedDragStaysEnded(t *testing.T) {
	a, out := copyApp(t)
	y := a.layout[0].R.Y + 21
	a.handleMouse(input.Mouse{Press: true, X: 0, Y: y})
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 1, Y: y})
	_ = a.panes["left"].Term.Resize(20, 24, 8, 16)
	a.copyPane() // render notices the resize
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 2, Y: y})
	a.handleMouse(input.Mouse{X: 2, Y: y})
	if a.copy != nil || out.Len() != 0 {
		t.Fatalf("copy mode on: %v; copied %q", a.copy != nil, out.String())
	}
}

// A local drag released over a modal leaves no copy mode behind.
func TestModalEndsLocalDrag(t *testing.T) {
	a, _ := copyApp(t)
	y := a.layout[0].R.Y + 21
	a.handleMouse(input.Mouse{Press: true, X: 0, Y: y})
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 1, Y: y})
	press(a, "w k")
	a.handleInput(input.Event{Kind: input.EventMouse, Mouse: input.Mouse{X: 1, Y: y}})
	typeKeys(a, "n")
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 2, Y: y})
	if a.copy != nil {
		t.Fatal("still in copy mode after the modal")
	}
}

func TestCopyModeShowsNotices(t *testing.T) {
	a, _ := copyApp(t)
	a.view.Label = "s"
	press(a, "[")
	typeKeys(a, "v")
	_ = a.panes["left"].Term.Resize(20, 24, 8, 16)
	a.copyPane() // render notices the resize
	if got := statusLine(a, 81); !strings.Contains(got, "selection cleared") || !strings.HasPrefix(got, " copy ") {
		t.Fatalf("status %q", got)
	}
}

// A second v ends the selection: y then copies nothing.
func TestSecondVEndsSelection(t *testing.T) {
	a, out := copyApp(t)
	press(a, "[")
	typeKeys(a, "kvvly")
	if out.Len() != 0 {
		t.Fatalf("copied %q after the selection ended", out.String())
	}
}

// A drag in keyboard copy mode, in a pane scrolled back, selects the cells
// under the mouse: the viewport does not move.
func TestDragReplacesKeyboardSelectionInScrollback(t *testing.T) {
	a, out := copyApp(t)
	press(a, "[")
	typeKeys(a, "kkkkkkkkkkkkkkkkkkkkkkkkkkkk") // into the scrollback
	top := a.layout[0].R.Y
	row := func() string {
		p := a.panes["left"]
		sb, _ := p.Term.Scrollbar()
		return fmt.Sprintf("L%02d", int(sb.Offset)+3) // line 0 is L00
	}()
	a.handleMouse(input.Mouse{Press: true, X: 0, Y: top + 3})
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 2, Y: top + 3})
	a.handleMouse(input.Mouse{X: 2, Y: top + 3})
	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(row)) + "\x1b\\"
	if out.String() != want {
		t.Fatalf("host got %q, want %q (%s)", out.String(), want, row)
	}
}

// Copy mode gets its keys before the keymap: a global binding of q must
// not close the pane while q quits copy mode. Alt keys and an open key
// sequence still reach the keymap.
func TestCopyModeKeysBeforeTheKeymap(t *testing.T) {
	a, _ := copyApp(t)
	var log []sent
	a.sendHook = func(m string, p map[string]any) { log = append(log, sent{m, p}) }
	a.bindings = append(slices.Clone(testKeymap),
		bind("q", "pane.close"), bind("v", "pane.zoom"), bind("alt+h", "pane.focus"))
	a.bindings[len(a.bindings)-1].Args = map[string]any{"direction": "left"}
	press(a, "[")
	typeKeys(a, "v")
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'h', Mods: input.ModAlt}})
	press(a, "w k") // the sequence wins over the copy-mode k
	if a.modal == nil {
		t.Fatal("alt+q w k in copy mode did not ask to close the window")
	}
	a.modal = nil
	typeKeys(a, "q")
	if a.copy != nil {
		t.Fatal("q did not quit copy mode")
	}
	if got := methods(log); got != "session.focus_direction" {
		t.Fatalf("sent %q, want only the focus from alt+h", got)
	}
}
