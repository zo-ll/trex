package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// The filter of the control connection decodes a block event that it keeps,
// and handleEvent uses that: it does not decode the payload again. An event
// that cannot be decoded has no route, so it cannot fill the event buffer.
func TestBlockEventDecodedOnce(t *testing.T) {
	a, _ := othersApp(t)
	ev := blockEvent("session:o", "c", "program_status_changed", `{"id":"x","record":{"state":"blocked"}}`)
	if !hasRoutes(&ev) || !ev.Decoded || ev.Block.BlockID != "c" {
		t.Fatalf("the filter kept %v, decoded %v: %+v", hasRoutes(&ev), ev.Decoded, ev.Block)
	}
	ev.Payload = []byte("not json") // only the decoded block can make it work
	a.handleEvent(ev)
	if a.session("session:o").blocks["c"].states["x"].State != "blocked" {
		t.Error("handleEvent did not use the decoded block")
	}
	bad := rexapi.Event{SessionID: "session:o", Type: "block_event", Payload: []byte(`{"block_id":`)}
	if hasRoutes(&bad) || bad.Decoded {
		t.Error("a broken block event has a route")
	}
}

// A status event of another session redraws only when the news of that
// session changes. A state that comes again with a newer time can be news
// again.
func TestOtherStatusRedrawsForNews(t *testing.T) {
	a, _ := othersApp(t)
	now := time.Now()
	a.visited["window:0000beef"] = now
	step := func(name, payload string, redraw bool) {
		t.Helper()
		statusLine(a, 80) // what the frame shows
		a.dirty = false
		a.handleEvent(blockEvent("session:o", "c", name, payload))
		if a.dirty != redraw {
			t.Errorf("%s %s: redraw %v, want %v", name, payload, a.dirty, redraw)
		}
	}
	at := func(t time.Time) string { return t.Format(time.RFC3339Nano) }
	step("program_status_changed", `{"id":"x","record":{"state":"working"}}`, false)
	step("program_status_changed", `{"id":"x","record":{"state":"blocked"}}`, true)
	step("program_status_changed", `{"id":"x","record":{"state":"blocked"}}`, false)
	step("program_status_changed", `{"id":"y","record":{"state":"blocked","msg":"again"}}`, false)
	step("program_status_removed", `{"ids":["x","y"]}`, true)
	step("program_status_changed", `{"id":"x","record":{"state":"done","updated_at":"`+at(now.Add(-time.Second))+`"}}`, false)
	step("program_status_changed", `{"id":"x","record":{"state":"done","updated_at":"`+at(now.Add(time.Second))+`"}}`, true)
	if n := a.otherNews(); len(n) != 1 || n[0].state != "done" || n[0].window != "window:0000beef" {
		t.Errorf("news %+v", n)
	}
}

// A report that changes nothing looks at its own session only: its cost does
// not grow with the other sessions, which all have news.
func TestRepeatedStatusLooksAtOneSession(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector changes the allocations")
	}
	allocs := func(others int) float64 {
		a := barApp(1, "bash")
		for i := range others {
			s := a.session(fmt.Sprint(i))
			s.loaded, s.view = true, barApp(2, "bash").view
			s.block("00000001").states["w"] = rexapi.StatusRecord{ID: "w", State: "blocked"} // news
		}
		e := blockEvent("0", "00000000", "program_status_changed", `{"id":"a","record":{"state":"working"}}`)
		return testing.AllocsPerRun(100, func() {
			ev := e
			if hasRoutes(&ev) {
				a.handleEvent(ev)
			}
		})
	}
	if one, many := allocs(1), allocs(32); many != one {
		t.Errorf("%v allocations with 1 other session, %v with 32", one, many)
	}
}
