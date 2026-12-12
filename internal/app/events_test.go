package app

import (
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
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

// otherApp has n other sessions with news, and the session "0", whose status
// the tests change.
func otherApp(n int) *app {
	a := barApp(1, "bash")
	for i := range n {
		sid := fmt.Sprint(i)
		a.order = append(a.order, sid)
		s := a.session(sid)
		s.loaded, s.view = true, barApp(2, "other").view
		if i > 0 {
			s.block("00000001").states["w"] = rexapi.StatusRecord{ID: "w", State: "blocked"}
		}
	}
	return a
}

// A report that changes the news of another session asks for a frame, and
// does not read the news of the other sessions: its cost does not grow with
// them.
func TestChangedStatusLooksAtOneSession(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector changes the allocations")
	}
	allocs := func(others int) float64 {
		a := otherApp(others)
		events := []rexapi.Event{
			blockEvent("0", "00000000", "program_status_changed", `{"id":"a","record":{"state":"working"}}`),
			blockEvent("0", "00000000", "program_status_changed", `{"id":"a","record":{"state":"blocked"}}`),
		}
		i := 0
		return testing.AllocsPerRun(100, func() {
			i++
			ev := events[i%2]
			a.dirty = false
			if hasRoutes(&ev) {
				a.handleEvent(ev)
			}
			if !a.dirty {
				t.Fatal("a change of the news asks for no frame")
			}
		})
	}
	if one, many := allocs(2), allocs(32); many != one {
		t.Errorf("%v allocations with 2 other sessions, %v with 32", one, many)
	}
}

// Many changes before a frame: the frame shows the news after the last one,
// in the order of the sessions, and a click goes to its window.
func TestChangesBeforeAFrame(t *testing.T) {
	a := otherApp(3)
	a.sendHook = func(string, map[string]any) {}
	statusLine(a, 120)
	for _, state := range []string{"blocked", "working", "blocked"} {
		a.handleEvent(blockEvent("0", "00000000", "program_status_changed", `{"id":"a","record":{"state":"`+state+`"}}`))
	}
	a.handleEvent(blockEvent("2", "00000001", "program_status_removed", `{"ids":["w"]}`))
	statusLine(a, 120)
	want := []news{
		{sid: "0", label: "bench", state: "blocked", window: "00000000", block: "00000000"},
		{sid: "1", label: "bench", state: "blocked", window: "00000001", block: "00000001"},
	}
	if !slices.Equal(a.drawnNews, want) {
		t.Errorf("the frame shows %+v, want %+v", a.drawnNews, want)
	}
	if !slices.Equal(a.drawnNews, a.otherNews()) {
		t.Error("the frame does not show the news of now")
	}
	var clicks int
	for _, s := range a.barSpots {
		if strings.Contains(runtime.FuncForPC(reflect.ValueOf(s.click).Pointer()).Name(), "newsPieces") {
			clicks++
		}
	}
	if clicks != 2*len(want) { // the mark and the name of each
		t.Errorf("%d places take a click for the news, want %d", clicks, 2*len(want))
	}
}

// A destroyed session, an event of more than one session, leaves the line
// at once, as before.
func TestDestroyedSessionLeavesTheNews(t *testing.T) {
	a := otherApp(3)
	statusLine(a, 120)
	a.dirty = false
	a.handleEvent(rexapi.Event{Type: "session_destroyed", Payload: []byte(`{"session_id":"1"}`)})
	if !a.dirty {
		t.Error("the end of a session with news asks for no frame")
	}
	statusLine(a, 120)
	if len(a.drawnNews) != 1 || a.drawnNews[0].sid != "2" {
		t.Errorf("news %+v", a.drawnNews)
	}
}

// News that changes while the line is hidden shows when it comes back.
func TestNewsWhileTheLineIsHidden(t *testing.T) {
	a, _ := twoWindows(t)
	withRenderer(t, a)
	s := a.session("session:o")
	s.loaded, s.view = true, otherView()
	a.order = []string{a.sid, "session:o"}
	a.frame()
	a.passing = true
	a.frame()
	a.handleEvent(blockEvent("session:o", "c", "program_status_changed", `{"id":"x","record":{"state":"blocked"}}`))
	if !a.dirty {
		t.Error("the change asks for no frame")
	}
	a.passing = false
	a.frame()
	if len(a.drawnNews) != 1 || a.drawnNews[0].state != "blocked" {
		t.Errorf("after the line is back: %+v", a.drawnNews)
	}
}
