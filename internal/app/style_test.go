package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
)

// The draw code has no look of its own: no string in it holds a color, an
// attribute or a glyph of a border or a mark. The style table has them. A
// reset is not a style, and the selection flips reverse video in each cell,
// which is how it works and not a look.
func TestNoStyleInTheDrawCode(t *testing.T) {
	sgr := regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	glyph := regexp.MustCompile(`[\x{2500}-\x{259F}\x{2800}-\x{28FF}•✗✓]`)
	allowed := map[string]bool{"\x1b[0m": true, "\x1b[7m": true, "\x1b[27m": true}
	var files []string
	for _, dir := range []string{".", "../pane"} {
		m, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0) // no comments
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			for _, m := range sgr.FindAllString(s, -1) {
				if !allowed[m] || filepath.Base(path) != "draw.go" && m != "\x1b[0m" {
					t.Errorf("%s: the style %q", fset.Position(lit.Pos()), m)
				}
			}
			if g := glyph.FindString(s); g != "" {
				t.Errorf("%s: the glyph %q", fset.Position(lit.Pos()), g)
			}
			return true
		})
	}
}

// The style of the config file changes the screen at once, and its first
// problem shows on the status line. Without the trex_style action, trex uses
// the built-in style and says nothing.
func TestStyleFromTheConfigFile(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	withRenderer(t, a)
	a.relayout()
	a.applyStyle(map[string]any{
		"status.session":      map[string]any{"fg": "blue"},
		"status.separator":    map[string]any{"glyphs": "| "},
		"pane.border":         map[string]any{"glyphs": "─│╭╮╰╯"},
		"pane.border.focused": map[string]any{"glyphs": "═║╔╗╚╝", "fg": float64(9)},
		"status.mark.bell":    map[string]any{"glyphs": "B"},
		"status.windw":        map[string]any{"fg": "red"},
		"modal.marker":        map[string]any{"glyphs": "--"},
	}, nil)
	if !strings.Contains(a.msg, "style: status.windw: no such name") {
		t.Errorf("notice %q", a.msg)
	}
	if got := statusLine(a, 80); !strings.Contains(got, "| ") {
		t.Errorf("status line %q has not the new separator", got)
	}
	f := a.frame()
	label := f.At(1, f.Rows-1)
	if label.SGR != "\x1b[7;34m" {
		t.Errorf("session label SGR %q, want reverse blue", label.SGR)
	}
	// The border between the panes is the focused pane's, in its glyphs.
	pl, _ := a.placedBlock("left")
	if c := f.At(pl.R.X+pl.R.W, pl.R.Y); c.Ch != "║" || c.SGR != "\x1b[38;5;9m" {
		t.Errorf("border cell %+v, want the focused glyph and color", *c)
	}

	// An open dialog takes the new style.
	actions["client.palette"].run(a, nil)
	a.frame()
	if got := a.modal.w.(*paletteList).Style.Marker; got != "--" {
		t.Errorf("the open list has the marker %q", got)
	}
	a.applyStyle(map[string]any{"modal.marker": map[string]any{"glyphs": "··"}}, nil)
	a.frame()
	if got := a.modal.w.(*paletteList).Style.Marker; got != "··" {
		t.Errorf("after a new style the open list has the marker %q", got)
	}
	a.modal = nil

	// No trex_style: the built-in style, and the notice of the style goes.
	a.applyStyle(nil, &rexapi.Error{Code: "not_found", Message: "no action"})
	if a.msg != "" || a.look("status.session").SGR != "\x1b[7;32m" {
		t.Errorf("without the action: notice %q, session SGR %q", a.msg, a.look("status.session").SGR)
	}
	a.applyStyle([]any{"x"}, nil)
	if !strings.Contains(a.msg, "not a table of names") {
		t.Errorf("a wrong result: notice %q", a.msg)
	}
	a.applyStyle(nil, &rexapi.Error{Code: "internal", Message: "init.lua:9: boom"})
	if !strings.Contains(a.msg, "init.lua:9: boom") {
		t.Errorf("an error of the action: notice %q", a.msg)
	}
}

// With status.position top the status line is the first row, and the panes
// are under it, also for the mouse.
func TestStatusLineAtTheTop(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	withRenderer(t, a)
	a.relayout()
	a.applyStyle(map[string]any{"status.position": "top"}, nil)
	f := a.frame()
	if got := f.At(1, 0).SGR; got != a.look("status.session").SGR {
		t.Errorf("row 0 has the SGR %q, not the session label", got)
	}
	for _, pl := range a.layout {
		if pl.R.Y != 1 || pl.R.Y+pl.R.H > f.Rows {
			t.Errorf("pane %s at %+v, want from row 1", pl.BlockID, pl.R)
		}
	}
	right, _ := a.placedBlock("right")
	if pl, ok := a.paneAt(right.R.X+1, 1); !ok || pl.BlockID != "right" {
		t.Errorf("a click on row 1 of the right pane hits %q", pl.BlockID)
	}
	a.applyStyle(nil, nil) // back to the bottom
	if pl, _ := a.placedBlock("left"); pl.R.Y != 0 {
		t.Errorf("after the change back, the pane starts at row %d", pl.R.Y)
	}
}

// Without a style from the config file, every dialog has the built-in look.
func TestDialogsHaveTheBuiltinLook(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	for _, w := range []dialog{&widget.Picker{}, widget.NewPrompt("t", "", ""), &widget.Confirm{}, &keyList{}, &paletteList{}} {
		a.styleDialog(w)
	}
	s := a.modalStyle()
	if s.Border.TopLeft != "┌" || s.SelectedMarker != "> " || s.Marker != "  " || s.SelectedSGR != "\x1b[7m" {
		t.Errorf("built-in modal style %+v", s)
	}
}
