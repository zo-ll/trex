package app

import (
	"fmt"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
)

// An unbound key against n bindings of two keys that start with alt and a
// letter: no binding takes it.
func BenchmarkUnboundKey(b *testing.B) {
	for _, n := range []int{1, 50, 100} {
		a := barApp(1, "bash")
		for i := range n {
			a.bindings = append(a.bindings, rexapi.Binding{Keys: []string{"alt+" + string(rune('a'+i%26)), fmt.Sprint(i / 26)}, Action: "pane.zoom"})
		}
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				a.bindKey(input.Key{Rune: 'x'})
			}
		})
	}
}
