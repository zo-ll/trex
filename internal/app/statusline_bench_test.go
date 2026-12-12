package app

import (
	"fmt"
	"testing"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/trex/internal/rexapi"
)

// barApp shows n windows of one pane each, all with label, the last one
// active.
func barApp(n int, label string) *app {
	a := &app{sid: "session", view: &rexapi.View{SessionID: "session", Label: "bench"}}
	for i := range n {
		id := fmt.Sprintf("%08d", i)
		a.view.Windows = append(a.view.Windows, rexapi.Window{WindowID: id, Label: label, FocusedBlockID: id,
			Layers: []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{BlockID: id}}}})
		a.view.ActiveWindowID = id
	}
	return a
}

// The status line of frames without a change, and of frames where the label
// of a window changes each time.
func BenchmarkStatusLine(b *testing.B) {
	for _, n := range []int{1, 10, 50} {
		for _, label := range []string{"bash", "backend-services"} {
			b.Run(fmt.Sprintf("same/%d-%s", n, label), func(b *testing.B) {
				a, f := barApp(n, label), screen.NewFrame(120, 40)
				b.ReportAllocs()
				for b.Loop() {
					a.drawStatus(f)
				}
			})
			b.Run(fmt.Sprintf("changed/%d-%s", n, label), func(b *testing.B) {
				a, f := barApp(n, label), screen.NewFrame(120, 40)
				labels := [2]string{label, label + "x"}
				b.ReportAllocs()
				i := 0
				for b.Loop() {
					i++
					a.view.Windows[0].Label = labels[i%2]
					a.drawStatus(f)
				}
			})
		}
	}
}
