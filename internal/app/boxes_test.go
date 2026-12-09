package app

import (
	"strings"
	"testing"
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
