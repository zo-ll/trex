package app

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// BenchmarkRender draws frames of one pane of cols×rows (and a status row)
// that does not change: plain, with the matches of a search marked; with one
// changed row in each frame; and, for the other two, with new output in all
// rows of each frame. These are the probes of #99 and #100.
func BenchmarkRender(b *testing.B) {
	for _, size := range [][2]int{{120, 40}, {240, 70}} {
		for _, scenario := range []string{"plain", "highlight", "row", "refresh", "styled"} {
			b.Run(fmt.Sprintf("%dx%d/%s", size[0], size[1], scenario), func(b *testing.B) {
				cols, rows := size[0], size[1]
				a := barApp(1, "bash")
				t, err := libghostty.NewTerminal(libghostty.WithSize(uint16(cols), uint16(rows-1)))
				if err != nil {
					b.Fatal(err)
				}
				id := a.view.ActiveWindowID
				p := pane.New(id, 1, nil)
				p.SetTerminal(t)
				defer p.Close()
				a.panes = map[string]*pane.Pane{id: p}
				a.view.Windows[0].Layers[0].Layout.Rect = [4]float64{0, 0, 1, 1}
				a.owned = map[string]bool{id: true}
				a.sizeHook = func() term.Size { return term.Size{Cols: cols, Rows: rows} }
				a.sendHook = func(string, map[string]any) {}
				if a.renderer, err = pane.NewRenderer(); err != nil {
					b.Fatal(err)
				}
				defer a.renderer.Close()
				a.relayout()
				a.out = io.Discard
				data := [2][]byte{}
				for i, x := range []string{"e", "q"} {
					line := strings.Repeat(x, cols-1)
					if scenario == "styled" {
						line = strings.Repeat("\x1b[31m"+x+"\x1b[32m"+x, (cols-1)/2)
					}
					data[i] = []byte("\x1b[H" + strings.Repeat(line+"\r\n", rows-2) + line)
					if scenario == "row" {
						data[i] = []byte("\x1b[5;1H" + line)
					}
				}
				if scenario == "row" {
					t.VTWrite([]byte("\x1b[H" + strings.Repeat(strings.Repeat("e", cols-1)+"\r\n", rows-2)))
				}
				t.VTWrite(data[0])
				if scenario == "highlight" {
					a.enterCopy()
					a.search.text = "e"
					a.find(p, false)
					defer a.closeSearch()
				}
				a.render()
				if a.prev.At(0, 0).Ch != "e" {
					b.Fatal("no pane")
				}
				a.render()
				b.ReportAllocs()
				i := 0
				for b.Loop() {
					if scenario == "row" || scenario == "refresh" || scenario == "styled" {
						i++
						t.VTWrite(data[i%2])
					}
					a.render()
				}
			})
		}
	}
}
