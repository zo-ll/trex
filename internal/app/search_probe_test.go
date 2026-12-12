package app

import (
	"errors"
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
// entries (Matches) and their conversion to points, with the Go bytes of
// both, and then the same after one more line of output. After the timed
// parts, it counts the distinct start points of the entries and the places
// where they are not in order from the newest (the bottom) to the oldest.
// Then, with the search open: 100 writes to the pane, and 10 times
// SelectNext, which first brings the search up to date with the terminal,
// each followed by a read of the selected match (SelectedMatch) and its
// point. With no match, SelectNext must give ErrNoValue; any other error,
// or no selection where there are matches, fails the probe.
func TestSearchProbe(t *testing.T) {
	if os.Getenv("TREX_SEARCH_PROBE") != "1" {
		t.Skip("set TREX_SEARCH_PROBE=1 to run the search probe")
	}
	log := strings.Repeat("error: request failed; retrying\r\n", 50000)
	for _, c := range []struct {
		name, out, find string
		found           bool // the text is in the output
	}{
		{"no match, 50,000 lines", log, "absent", false},
		{"common (e), 50,000 lines", log, "e", true},
		{"dense (x), 50,000 lines", strings.Repeat(strings.Repeat("x ", 21)+"\r\n", 50000), "x", true},
		{"text of 4,097 x, a line of 64,000 x", strings.Repeat("x", 64000), strings.Repeat("x", 4097), true},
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
				converted, after := time.Since(start), probeAlloc()
				// Not timed: the distinct starts, and the breaks of the order.
				starts := make(map[matchAt]bool, len(pts))
				breaks := 0
				for i, m := range pts {
					starts[m] = true
					if i > 0 && (m.y > pts[i-1].y || m.y == pts[i-1].y && m.x > pts[i-1].x) {
						if breaks++; breaks <= 3 {
							t.Logf("pass %d: entry %d at %v comes after %v: not newest first", pass, i, m, pts[i-1])
						}
					}
				}
				t.Logf("pass %d: feeds %s; ticks %s; %d entries, %d distinct starts, %d breaks of order: Matches %v, %d bytes; points %v, %d bytes",
					pass, feeds, ticks, len(pts), len(starts), breaks, copied, mid-before, converted, after-mid)
			}

			// With the search open, a write to the pane does not bring it up
			// to date; the next call that does (Run, Feed, SelectNext) pays.
			start := time.Now()
			for range 100 {
				p.Feed([]byte("w"))
			}
			writes := time.Since(start)
			var reads, steps probeTimes
			for range 10 {
				start := time.Now()
				err := s.SelectNext()
				steps = append(steps, time.Since(start))
				if !c.found {
					if !errors.Is(err, libghostty.ErrNoValue) {
						t.Fatalf("SelectNext with no match: %v, want ErrNoValue", err)
					}
					continue
				}
				if err != nil {
					t.Fatalf("SelectNext: %v", err)
				}
				start = time.Now()
				sel, err := s.SelectedMatch()
				if err != nil || sel == nil {
					t.Fatalf("SelectedMatch after SelectNext: %v, %v", sel, err)
				}
				if _, err := term.PointFromGridRef(&sel.Start, libghostty.PointTagScreen); err != nil {
					t.Fatal(err)
				}
				reads = append(reads, time.Since(start))
			}
			t.Logf("100 writes with the search open: %v; SelectNext: %s; SelectedMatch and its point: %s", writes, steps, reads)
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
