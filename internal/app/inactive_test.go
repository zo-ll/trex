package app

import (
	"strings"
	"testing"

	"github.com/zo-ll/trex/internal/pane"
)

// pane.inactive goes over the cells of each pane without the focus, and keeps
// what it does not set; the focused pane does not change. The built-in style
// changes nothing, and nor does a window with one pane.
func TestInactivePanes(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	withRenderer(t, a)
	for _, id := range []string{"left", "right"} {
		p := testPane(t, "\x1b[31mred\x1b[0m plain")
		p.BlockID = id
		a.panes[id] = p
	}
	a.relayout()
	cell := func(id string) (red, plain string) {
		f := a.frame()
		pl, _ := a.placedBlock(id)
		return f.At(pl.R.X, pl.R.Y).SGR, f.At(pl.R.X+4, pl.R.Y).SGR
	}
	builtinRed, builtinPlain := cell("right")
	if red, plain := cell("left"); red != builtinRed || plain != builtinPlain {
		t.Fatalf("built-in style: the focused pane has %q %q, the other %q %q", red, plain, builtinRed, builtinPlain)
	}

	a.applyStyle(map[string]any{"pane.inactive": map[string]any{"dim": true}}, nil)
	red, plain := cell("right")
	if red != builtinRed+"\x1b[2m" || plain != builtinPlain+"\x1b[2m" {
		t.Errorf("the pane without the focus: %q %q", red, plain)
	}
	if !strings.Contains(red, "31") {
		t.Errorf("the red text lost its color: %q", red)
	}
	if red, _ := cell("left"); red != builtinRed {
		t.Errorf("the focused pane changed: %q", red)
	}

	// default resets the color of the program, and pane.inactive takes
	// nothing from pane.
	a.applyStyle(map[string]any{
		"pane":          map[string]any{"fg": float64(240)},
		"pane.inactive": map[string]any{"fg": "default"},
	}, nil)
	if red, plain := cell("right"); red != builtinRed+"\x1b[39m" || plain != builtinPlain+"\x1b[39m" {
		t.Errorf("fg default, under pane fg 240: %q %q", red, plain)
	}
	a.applyStyle(map[string]any{"pane": map[string]any{"fg": float64(240)}}, nil)
	if red, _ := cell("right"); red != builtinRed {
		t.Errorf("pane fg 240 alone changed the pane without the focus: %q", red)
	}
	a.applyStyle(map[string]any{"pane.inactive": map[string]any{"dim": true}}, nil)

	// A change of the focus moves the look.
	a.view.Windows[0].FocusedBlockID = "right"
	if red, _ := cell("left"); red != builtinRed+"\x1b[2m" {
		t.Errorf("after the focus moved, the left pane has %q", red)
	}
	if red, _ := cell("right"); red != builtinRed {
		t.Errorf("after the focus moved, the right pane has %q", red)
	}

	// Alone in its window, a pane does not change.
	a.view.Windows[0].TiledZoomedBlockID = "left"
	a.relayout()
	if red, _ := cell("left"); red != builtinRed {
		t.Errorf("a zoomed pane without the focus has %q", red)
	}
}

// BenchmarkFrameInactive draws two full panes, with and without pane.inactive.
func BenchmarkFrameInactive(b *testing.B) {
	for _, c := range []struct {
		name string
		cfg  map[string]any
	}{{"builtin", nil}, {"dim", map[string]any{"pane.inactive": map[string]any{"dim": true}}}} {
		b.Run(c.name, func(b *testing.B) {
			a, _ := testApp(b, twoPanes(), "left")
			r, err := pane.NewRenderer()
			if err != nil {
				b.Fatal(err)
			}
			defer r.Close()
			a.renderer = r
			text := strings.Repeat("\x1b[31mred \x1b[32mgreen \x1b[0mplain text ", 200)
			for _, id := range []string{"left", "right"} {
				p := testPane(b, text)
				p.BlockID = id
				a.panes[id] = p
			}
			a.relayout()
			a.applyStyle(c.cfg, nil)
			b.ResetTimer()
			for b.Loop() {
				a.frame()
			}
		})
	}
}
