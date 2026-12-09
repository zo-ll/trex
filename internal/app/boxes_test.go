package app

import (
	"strings"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

// With pane.boxes each pane has its own frame, in the glyphs of pane.border,
// the focused one in its own look, and each program gets the size inside its
// frame. pane.title puts the program or the folder in the top line. A reload
// without the setting gives the shared borders back.
func TestPaneBoxesAndTitles(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	withRenderer(t, a)
	a.relayout()
	a.blocks["left"] = &blockInfo{program: "vim", cwd: "/home/u/src"}
	a.blocks["right"] = &blockInfo{program: "bash", cwd: "/tmp"}
	*log = nil
	a.applyStyle(map[string]any{
		"pane.boxes":          true,
		"pane.title":          "program",
		"pane.border":         map[string]any{"glyphs": "─│╭╮╰╯"},
		"pane.border.focused": map[string]any{"glyphs": "━┃┏┓┗┛"},
	}, nil)
	// 81 x 24 for the panes: each half has its frame.
	left, _ := a.placedBlock("left")
	right, _ := a.placedBlock("right")
	if left.R.X != 1 || left.R.Y != 1 || right.R.X != left.Outer.W+1 || left.R.H != 22 {
		t.Fatalf("left %+v, right %+v", left, right)
	}
	sized := map[string]bool{}
	for _, s := range *log {
		if s.method == "com.superlogical.terminal.resize" {
			args := s.payload["args"].(map[string]any)
			pl, _ := a.placedBlock(s.payload["block_id"].(string))
			sized[s.payload["block_id"].(string)] = args["columns"] == pl.R.W && args["rows"] == pl.R.H
		}
	}
	if !sized["left"] || !sized["right"] {
		t.Errorf("the programs did not get the size inside the frames: %v", sized)
	}
	f := a.frame()
	row := func(y int) string {
		var sb strings.Builder
		for x := 0; x < f.Cols; x++ {
			if c := f.At(x, y); !c.Cont {
				sb.WriteString(max(c.Ch, " "))
			}
		}
		return sb.String()
	}
	top := row(0)
	if !strings.HasPrefix(top, "┏━ vim ━") || !strings.Contains(top, "┓╭─ bash ─") || !strings.HasSuffix(top, "╮") {
		t.Errorf("top row %q", top)
	}
	if bottom := row(23); !strings.HasPrefix(bottom, "┗") || !strings.HasSuffix(bottom, "╯") {
		t.Errorf("bottom row %q", bottom)
	}
	if c := f.At(2+1, 0); c.SGR != a.look("pane.title.text.focused").SGR {
		t.Errorf("the title of the focused pane has the SGR %q", c.SGR)
	}

	a.applyStyle(map[string]any{"pane.boxes": true, "pane.title": "folder"}, nil)
	if top := func() string { f = a.frame(); return row(0) }(); !strings.Contains(top, " src ") || !strings.Contains(top, " tmp ") {
		t.Errorf("folder titles: top row %q", top)
	}

	// A zoomed pane, and one alone in its window, have a frame too.
	a.view.Windows[0].TiledZoomedBlockID = "left"
	a.relayout()
	if pl, _ := a.placedBlock("left"); !pl.Framed || pl.R.X != 1 {
		t.Errorf("zoomed pane %+v", pl)
	}
	a.view.Windows[0].TiledZoomedBlockID = ""

	a.applyStyle(nil, nil)
	if pl, _ := a.placedBlock("left"); pl.Framed || pl.R.X != 0 {
		t.Errorf("after a reload without pane.boxes: %+v", pl)
	}
}

// A pane whose share rounds to no row gets a cell of its neighbor, but the
// neighbor keeps its frame and its title.
func TestZeroSizePaneKeepsTheFrameOfItsNeighbor(t *testing.T) {
	tiny := &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, Split: &rexapi.Split{
		Direction: "vertical", Ratio: 0.001,
		Before: &rexapi.Node{Rect: [4]float64{0, 0, 1, 0.001}, BlockID: "tiny"},
		After:  &rexapi.Node{Rect: [4]float64{0, 0.001, 1, 0.999}, BlockID: "big"},
	}}
	a, _ := testApp(t, tiny, "big")
	withRenderer(t, a)
	p := testPane(t, "xxxxxxxxxxxxxxxxxxxx")
	p.BlockID = "tiny"
	a.panes["tiny"] = p
	a.blocks["big"] = &blockInfo{program: "vim"}
	a.relayout()
	a.applyStyle(map[string]any{"pane.boxes": true, "pane.title": "program"}, nil)
	big, _ := a.placedBlock("big")
	if !big.Framed || big.Outer.Y != 0 {
		t.Fatalf("big %+v", big)
	}
	f := a.frame()
	var top strings.Builder
	for x := 0; x < 12; x++ {
		top.WriteString(f.At(x, 0).Ch)
	}
	if !strings.HasPrefix(top.String(), "┏━ vim ━") {
		t.Errorf("the top row of the neighbor is %q", top.String())
	}
}

// With pane.gaps the cells between two frames are blank, each program gets
// the size inside its frame, and a reload without it closes the gap.
func TestPaneGaps(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	withRenderer(t, a)
	a.relayout()
	*log = nil
	a.applyStyle(map[string]any{"pane.boxes": true, "pane.gaps": true}, nil)
	left, _ := a.placedBlock("left")
	right, _ := a.placedBlock("right")
	gap := left.Outer.X + left.Outer.W
	if right.Outer.X != gap+1 {
		t.Fatalf("left %+v, right %+v: no gap of one column", left, right)
	}
	f := a.frame()
	for y := 0; y < f.Rows-1; y++ {
		if c := f.At(gap, y); c.Ch != "" {
			t.Fatalf("gap cell %d,%d is %q", gap, y, c.Ch)
		}
	}
	for _, s := range *log {
		if s.method == "com.superlogical.terminal.resize" && s.payload["block_id"] == "left" {
			if args := s.payload["args"].(map[string]any); args["columns"] != left.R.W {
				t.Errorf("left got %v columns, want %d", args["columns"], left.R.W)
			}
		}
	}
	a.applyStyle(map[string]any{"pane.boxes": true}, nil)
	if l, _ := a.placedBlock("left"); l.Outer.W != left.Outer.W+1 {
		t.Errorf("after a reload without gaps the left frame is %d wide", l.Outer.W)
	}
}
