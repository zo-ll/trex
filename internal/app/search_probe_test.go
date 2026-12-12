package app

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// TestSearchProbe measures the phases of the search of libghostty that
// copy mode uses, for docs/search-investigation.md. It runs only with
// TREX_SEARCH_PROBE=1, as it takes seconds; read the values it logs:
//
//	TREX_SEARCH_PROBE=1 GOMAXPROCS=1 go test -count=1 -v -run '^TestSearchProbe$' ./internal/app
//
// For each case: the longest Feed and Tick and their total, the copy of all
// matches (Matches) and their conversion to points, with the Go bytes of
// both, and then the same after one more line of output. Last, SelectNext,
// which steps from the selected match without a copy of the list, and the
// conversion of the one match it selects.
func TestSearchProbe(t *testing.T) {
	if os.Getenv("TREX_SEARCH_PROBE") == "" {
		t.Skip("set TREX_SEARCH_PROBE=1 to run the search probe")
	}
	log := strings.Repeat("error: request failed; retrying\r\n", 50000)
	for _, c := range []struct{ name, out, find string }{
		{"no match, 50,000 lines", log, "absent"},
		{"common (e), 50,000 lines", log, "e"},
		{"dense (x), 50,000 lines", strings.Repeat(strings.Repeat("x ", 21)+"\r\n", 50000), "x"},
		{"text of 4,097 x, a line of 64,000 x", strings.Repeat("x", 64000), strings.Repeat("x", 4097)},
	} {
		t.Run(c.name, func(t *testing.T) {
			term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(64<<20))
			if err != nil {
				t.Fatal(err)
			}
			p := pane.New("p", 1, nil)
			p.SetTerminal(term)
			defer p.Close()
			p.Feed([]byte(c.out))
			for p.CompressStep() {
			}
			s, err := libghostty.NewSearch(term)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.SetNeedle([]byte(c.find)); err != nil {
				t.Fatal(err)
			}
			for pass := range 2 {
				if pass == 1 {
					p.Feed([]byte("one more line\r\n"))
				}
				runtime.GC()
				var feeds, ticks probeTimes
				status := libghostty.SearchStatusFeedRequired
				for status != libghostty.SearchStatusComplete {
					start := time.Now()
					if status == libghostty.SearchStatusFeedRequired {
						err = s.Feed()
						feeds = append(feeds, time.Since(start))
						if err == nil {
							status, err = s.Status()
						}
					} else {
						status, err = s.Tick()
						ticks = append(ticks, time.Since(start))
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				before := probeAlloc()
				start := time.Now()
				ms, err := s.Matches()
				if err != nil {
					t.Fatal(err)
				}
				copied, mid := time.Since(start), probeAlloc()
				start = time.Now()
				pts := make([]matchAt, 0, len(ms))
				for i := range ms {
					pt, err := term.PointFromGridRef(&ms[i].Start, libghostty.PointTagScreen)
					if err != nil {
						t.Fatal(err)
					}
					pts = append(pts, matchAt{int32(pt.X), int32(pt.Y)})
				}
				t.Logf("pass %d: feeds %s; ticks %s; %d matches: Matches %v, %d bytes; points %v, %d bytes",
					pass, feeds, ticks, len(pts), copied, mid-before, time.Since(start), probeAlloc()-mid)
			}
			var steps probeTimes
			for range 100 {
				start := time.Now()
				if err := s.SelectNext(); err != nil {
					break
				}
				sel, err := s.SelectedMatch()
				if err != nil || sel == nil {
					break
				}
				if _, err := term.PointFromGridRef(&sel.Start, libghostty.PointTagScreen); err != nil {
					t.Fatal(err)
				}
				steps = append(steps, time.Since(start))
			}
			t.Logf("SelectNext and its point: %s", steps)
		})
	}
}

func probeAlloc() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.TotalAlloc
}

type probeTimes []time.Duration

func (d probeTimes) String() string {
	if len(d) == 0 {
		return "none"
	}
	d = slices.Clone(d)
	slices.Sort(d)
	var sum time.Duration
	for _, v := range d {
		sum += v
	}
	return fmt.Sprintf("%d, total %v, max %v", len(d), sum.Round(time.Microsecond), d[len(d)-1].Round(time.Microsecond))
}
