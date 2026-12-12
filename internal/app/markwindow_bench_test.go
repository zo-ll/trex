package app

import (
	"fmt"
	"testing"
)

// The lookup of the window of a block for each output chunk: a block of the
// active window, of a hidden window, and one that the view does not have.
func BenchmarkMarkWindow(b *testing.B) {
	activity := func(m winMarks) winMarks { m.activity = true; return m }
	for _, n := range []int{1, 10, 50} {
		a := barApp(n, "bash") // the last window is active
		cases := map[string]string{
			"active":  a.view.Windows[n-1].FocusedBlockID,
			"missing": "gone",
		}
		if n > 1 {
			cases["hidden"] = a.view.Windows[0].FocusedBlockID
		}
		for _, name := range []string{"active", "hidden", "missing"} {
			id, ok := cases[name]
			if !ok {
				continue
			}
			b.Run(fmt.Sprintf("%s/%d", name, n), func(b *testing.B) {
				a.markWindow(id, activity) // the mark is set before
				b.ReportAllocs()
				for b.Loop() {
					a.markWindow(id, activity)
				}
			})
		}
	}
}
