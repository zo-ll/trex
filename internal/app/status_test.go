package app

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/pane"
	"github.com/zo-ll/trex/internal/rexapi"
	"go.mitchellh.com/libghostty"
)

// statusEvent delivers a terminal block event, as the server sends it.
func statusEvent(a *app, block, name, payload string) {
	a.handleEvent(rexapi.Event{SessionID: a.sid, Type: "block_event", Payload: []byte(`{"block_id":"` + block +
		`","creator_name":"com.superlogical.terminal","name":"` + name + `","payload":` + payload + `}`)})
}

// twoWindows adds a second, inactive window with the block "other".
func twoWindows(t *testing.T) (*app, *[]sent) {
	a, log := testApp(t, twoPanes(), "left")
	a.view.Windows = append(a.view.Windows, rexapi.Window{WindowID: "w2", Label: "agent", FocusedBlockID: "other",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "other"}}}})
	return a, log
}

// A program that waits for the user marks its window, like the tab
// indicator of Rex.app, until it reports something else or its status
// is removed. A blocked record wins over a working one.
func TestProgramStatusMarksWindow(t *testing.T) {
	a, _ := twoWindows(t)
	if got := statusLine(a, 60); !strings.Contains(got, " 2:agent ") {
		t.Fatalf("status %q: want an unmarked window 2", got)
	}
	statusEvent(a, "other", "program_status_changed", `{"id":"","record":{"state":"working"}}`)
	if got := statusLine(a, 60); !strings.Contains(got, " 2:agent… ") {
		t.Fatalf("status %q: want window 2 marked working", got)
	}
	statusEvent(a, "other", "program_status_changed", `{"id":"x","record":{"id":"x","state":"blocked"}}`)
	if got := statusLine(a, 60); !strings.Contains(got, " 2:agent? ") {
		t.Fatalf("status %q: want window 2 marked blocked", got)
	}
	statusEvent(a, "other", "program_status_removed", `{"ids":["","x"],"reason":"prompt"}`)
	if got := statusLine(a, 60); !strings.Contains(got, " 2:agent ") {
		t.Fatalf("status %q: want the marker gone", got)
	}
}

// The end of some work and an error are news: they mark a window that the user
// is not in, until the user goes there. Later news marks it again.
func TestNewsMarksWindow(t *testing.T) {
	a, _ := twoWindows(t)
	a.applyView(a.view)
	report := func(block, state string) {
		statusEvent(a, block, "program_status_changed", fmt.Sprintf(`{"id":"","record":{"state":%q,"updated_at":%q}}`,
			state, time.Now().Format(time.RFC3339Nano)))
	}
	show := func(window string) {
		v := *a.view
		v.ActiveWindowID = window
		a.applyView(&v)
	}
	check := func(when, want string) {
		t.Helper()
		if got := statusLine(a, 60); !strings.Contains(got, want) {
			t.Errorf("%s: status %q, want %q", when, got, want)
		}
	}
	report("left", "done")
	check("done in the shown window", " 1:win ")
	report("other", "done")
	check("done", " 2:agent✓ ")
	report("other", "error")
	check("an error", " 2:agent✗ ")
	report("other", "working")
	check("working again", " 2:agent… ")
	report("other", "done")
	show("w2")
	check("the user is there", " 2:agent ")
	show("w")
	check("the user was there", " 2:agent ")
	report("other", "done")
	check("done again", " 2:agent✓ ")
	a.finishReconnect(reconnResult{c: &rexapi.Control{}, view: a.view})
	check("after a reconnect", " 2:agent✓ ")
}

// Events report only changes, so trex reads the status of each block it
// has not seen, and of every block again after a reconnect, when events
// were lost.
func TestProgramStatusReadForNewBlocks(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.applyView(a.view)
	if n := count(*log, "com.superlogical.terminal.program_status"); n != 2 {
		t.Fatalf("first view read %d statuses, want 2", n)
	}
	*log = nil
	a.applyView(a.view)
	if n := count(*log, "com.superlogical.terminal.program_status"); n != 0 {
		t.Fatalf("same view read %d statuses, want 0", n)
	}
	a.reconnecting = true
	a.finishReconnect(reconnResult{c: &rexapi.Control{}, view: a.view})
	if n := count(*log, "com.superlogical.terminal.program_status"); n != 2 {
		t.Fatalf("view after a reconnect read %d statuses, want 2", n)
	}
}

// Programs such as Claude Code show their title themselves, so the status
// line does not repeat it.
func TestStatusOmitsPaneTitle(t *testing.T) {
	a, _ := twoWindows(t)
	a.panes["left"] = testPane(t, "")
	a.handlePane(paneMsg{blockID: "left", data: []byte("\x1b]0;vim main.go\a")})
	if got := statusLine(a, 60); strings.Contains(got, "main.go") {
		t.Fatalf("status %q shows the pane's title", got)
	}
}

// A block in a window that is not shown streams too, so its output can
// mark the window, and the window shows at once when the user goes to it.
func TestInactiveWindowStreams(t *testing.T) {
	a, log := twoWindows(t)
	a.applyView(a.view)
	var opened []any
	for _, s := range *log {
		if s.method == "data.connect" {
			opened = append(opened, s.payload["block_id"])
		}
	}
	if len(opened) != 1 || opened[0] != "other" {
		t.Fatalf("opened streams for %v, want only other", opened)
	}
	if count(*log, "session.own_block") != 0 {
		t.Fatal("claimed a block that is not shown")
	}
}

// Output and a bell in a window that is not shown mark it; the snapshot
// of a new stream does not. Going to the window clears its marks.
func TestActivityAndBellMarkWindow(t *testing.T) {
	a, _ := twoWindows(t)
	a.panes["other"] = &pane.Pane{BlockID: "other", Snap: []byte{}} // its snapshot is not complete
	a.handlePane(paneMsg{blockID: "other", data: []byte("GHOSTSNP")})
	if got := statusLine(a, 60); !strings.Contains(got, " 2:agent ") {
		t.Fatalf("status %q: a snapshot marked the window", got)
	}
	a.panes["other"] = testPane(t, "")
	a.panes["left"] = testPane(t, "")
	a.handlePane(paneMsg{blockID: "left", data: []byte("shown")})
	statusEvent(a, "left", "bell", `{}`)
	if got := statusLine(a, 60); !strings.Contains(got, " 1:win ") {
		t.Fatalf("status %q: the shown window got a mark", got)
	}
	statusEvent(a, "other", "bell", `{}`)
	a.handlePane(paneMsg{blockID: "other", data: []byte("output")})
	if got := statusLine(a, 60); !strings.Contains(got, " 2:agent!# ") {
		t.Fatalf("status %q: want bell and activity on window 2", got)
	}
	a.view.ActiveWindowID = "w2" // the user goes to window 2, and back
	a.applyView(a.view)
	a.view.ActiveWindowID = "w"
	a.applyView(a.view)
	if got := statusLine(a, 60); !strings.Contains(got, " 2:agent ") {
		t.Fatalf("status %q: the visit did not clear the marks", got)
	}
	a.handlePane(paneMsg{blockID: "other", data: []byte("output")})
	a.view.Windows = a.view.Windows[:1] // window 2 closes
	a.applyView(a.view)
	if len(a.shownState().marks) != 0 {
		t.Fatalf("marks of a closed window stay: %v", a.shownState().marks)
	}
}

// Rex writes its own resize messages into the stream. They are not output
// of the program, so they do not mark the window.
func TestResizeMessageIsNotActivity(t *testing.T) {
	a, _ := twoWindows(t)
	a.panes["other"] = testPane(t, "")
	resize := "\x1b_rex1;1;{\"type\":\"resize\",\"cols\":93,\"rows\":30}\x1b\\"
	a.handlePane(paneMsg{blockID: "other", data: []byte(resize)})
	if got := statusLine(a, 60); !strings.Contains(got, " 2:agent ") {
		t.Fatalf("status %q: a resize marked the window", got)
	}
	a.handlePane(paneMsg{blockID: "other", data: []byte(resize + "output")})
	if got := statusLine(a, 60); !strings.Contains(got, " 2:agent# ") {
		t.Fatalf("status %q: output after a resize did not mark the window", got)
	}
}

// Hidden panes keep streaming, but the screen redraws only when a mark
// changes or a shown pane gets output: a busy hidden window must not
// redraw the shown panes again and again.
func TestHiddenOutputRedrawsOnlyNewMarks(t *testing.T) {
	a, _ := twoWindows(t)
	a.relayout()
	a.panes["other"], a.panes["left"] = testPane(t, ""), testPane(t, "")
	step := func(what string, want bool, do func()) {
		t.Helper()
		a.dirty = false
		do()
		if a.dirty != want {
			t.Errorf("%s: redraw %v, want %v", what, a.dirty, want)
		}
	}
	output := func(block string) func() {
		return func() { a.handlePane(paneMsg{blockID: block, data: []byte("line\r\n")}) }
	}
	status := func(state string) func() {
		return func() { statusEvent(a, "other", "program_status_changed", `{"id":"","record":{"state":"`+state+`"}}`) }
	}
	step("first hidden output", true, output("other"))
	step("more hidden output", false, output("other"))
	step("first bell", true, func() { statusEvent(a, "other", "bell", `{}`) })
	step("another bell", false, func() { statusEvent(a, "other", "bell", `{}`) })
	step("new status", true, status("working"))
	step("same status again", false, status("working"))
	step("output in a shown pane", true, output("left"))
}

// A block that leaves the view, such as a detached one, and comes back is
// read again in full: events while it was away left only part of its
// state, such as a later working record next to a blocked one.
func TestBlockReadAgainWhenItReentersTheView(t *testing.T) {
	a, log := twoWindows(t)
	a.applyView(a.view)
	reads := func() int { return count(*log, "com.superlogical.terminal.program_status") }
	if n := reads(); n != 3 {
		t.Fatalf("first view read %d blocks, want 3", n)
	}
	a.applyStatus("other", []rexapi.StatusRecord{{ID: "first", State: "blocked"}}, true)
	with := a.view.Windows
	v := *a.view
	v.Windows = with[:1] // "other" is detached
	a.applyView(&v)
	statusEvent(a, "other", "program_status_changed", `{"id":"second","record":{"id":"second","state":"working"}}`)
	v.Windows = with // and placed again
	a.applyView(&v)
	if n := reads(); n != 4 {
		t.Fatalf("read %d times, want a read for the block that came back", n)
	}
}

// Events that come while a read is open are newer than the read: applying
// the read keeps them, and drops the records that they removed.
func TestStatusReadKeepsLaterEvents(t *testing.T) {
	a, _ := twoWindows(t)
	a.applyView(a.view)
	statusEvent(a, "other", "program_status_changed", `{"id":"x","record":{"id":"x","state":"working"}}`)
	statusEvent(a, "other", "program_status_removed", `{"ids":[""],"reason":"clear"}`)
	a.applyStatus("other", []rexapi.StatusRecord{{ID: "", State: "blocked"}, {ID: "x", State: "blocked"}, {ID: "y", State: "working"}}, true)
	want := map[string]string{"x": "working", "y": "working"}
	got := map[string]string{}
	for id, r := range a.shownState().blocks["other"].states {
		got[id] = r.State
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("states %v, want %v", got, want)
	}
}

// On a narrow screen a window label is cut before its marks, so a whole
// label never shows without the ? of an agent that waits.
func TestNarrowStatusKeepsMarksWithTheLabel(t *testing.T) {
	a, _ := twoWindows(t)
	a.view.Label = "trex-test-r2-wd"
	statusEvent(a, "other", "program_status_changed", `{"id":"","record":{"state":"blocked"}}`)
	for cols := 20; cols <= 45; cols++ {
		got := statusLine(a, cols)
		if strings.Contains(got, "2:agent") && !strings.Contains(got, "2:agent?") {
			t.Errorf("%d columns: status %q shows the label without its mark", cols, got)
		}
	}
	if got := statusLine(a, 36); !strings.HasSuffix(got, " 2:agen?") {
		t.Errorf("36 columns: status %q, want the label cut before the mark", got)
	}
}

// A mark shows only with its own window number. Where a mark fits but the
// number does not, the window and its marks are left out, so the mark of
// a hidden window never shows beside the label of another.
func TestMarksNeedTheirWindowNumber(t *testing.T) {
	a, _ := twoWindows(t)
	a.view.Windows[0].Label = "frontend-dev"
	a.shownState().marks["w2"] = winMarks{activity: true, bell: true}
	statusEvent(a, "other", "program_status_changed", `{"id":"","record":{"state":"blocked"}}`)
	numbered := regexp.MustCompile(`\d:[^ ]*[?…!#]+ `)
	for cols := 10; cols <= 60; cols++ {
		got := statusLine(a, cols)
		rest := numbered.ReplaceAllString(got+" ", "")
		if strings.ContainsAny(rest, "?…!#") {
			t.Errorf("%d columns: status %q shows marks without their window number", cols, got)
		}
	}
}

// trex feeds a large stream message in slices. A Rex message that crosses
// the border of two slices still applies, and the output before and after it
// arrives whole.
func TestLargeMessageInSlices(t *testing.T) {
	a, _ := twoWindows(t)
	p := testPane(t, "")
	a.panes["other"] = p
	resize := "\x1b_rex1;1;{\"type\":\"resize\",\"cols\":93,\"rows\":30}\x1b\\"
	var data []byte
	for i := 0; len(data) < pane.FeedChunk-10; i++ {
		data = fmt.Appendf(data, "line %d\r\n", i)
	}
	data = append(data[:pane.FeedChunk-10], resize...) // the message starts 10 bytes before the border
	data = append(data, "after\r\n"...)
	for len(data) < 3*pane.FeedChunk {
		data = append(data, "more output\r\n"...)
	}
	data = append(data, "the end"...)
	a.handlePane(paneMsg{blockID: "other", data: data})
	if cols, _ := p.Term.Cols(); cols != 93 {
		t.Errorf("%d columns: the resize across the border did not apply", cols)
	}
	if got := statusLine(a, 60); !strings.Contains(got, " 2:agent# ") {
		t.Errorf("status %q: the output did not mark the window", got)
	}
	row, _ := p.Term.CursorY()
	ref, err := p.Term.GridRef(libghostty.Point{Tag: libghostty.PointTagActive, X: 0, Y: uint32(row)})
	if err != nil {
		t.Fatal(err)
	}
	if g, _ := ref.Graphemes(); len(g) == 0 || rune(g[0]) != 't' {
		t.Errorf("the last line starts with %v, want the end", g)
	}
}
