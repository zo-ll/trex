package app

import (
	"fmt"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

// The filter and the handling of the same working report of another session,
// again and again, with more and more other sessions, which all have news.
func BenchmarkRepeatedOtherStatus(b *testing.B) {
	for _, n := range []int{1, 8, 32} {
		a := barApp(1, "bash")
		for i := range n {
			s := a.session(fmt.Sprint(i))
			s.loaded, s.view = true, barApp(2, "bash").view
			s.block("00000001").states["w"] = rexapi.StatusRecord{ID: "w", State: "blocked"} // news
		}
		e := blockEvent("0", "00000000", "program_status_changed", `{"id":"a","record":{"state":"working"}}`)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				ev := e
				if hasRoutes(&ev) {
					a.handleEvent(ev)
				}
			}
		})
	}
}
