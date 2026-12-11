package app

import (
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"

	"github.com/zo-ll/trex/internal/rexapi"
)

// The right end of the status line names the other sessions with news, each
// with its most urgent one. The mark goes when the user was in the window.
func TestNewsOfOtherSessions(t *testing.T) {
	a, _ := othersApp(t)
	quiet := statusLine(a, 80)
	if strings.Contains(quiet, "build") {
		t.Fatalf("no news: %q", quiet)
	}
	end := func(want string) {
		t.Helper()
		if got := statusLine(a, 80); !strings.HasSuffix(strings.TrimRight(got, " "), want) || !strings.Contains(got, "2 agent") {
			t.Fatalf("%q does not end with %q", got, want)
		}
	}
	setOther(a, "a", "working", time.Now())
	if got := statusLine(a, 80); got != quiet {
		t.Fatalf("work is no news: %q", got)
	}
	a.dirty = false
	a.handleEvent(blockEvent("session:o", "c", "desktop_notification", `{"title":"","body":"ok"}`))
	if !a.dirty {
		t.Fatal("no redraw after a notification")
	}
	end("  ● build")
	setOther(a, "a", "done", time.Now())
	end("  ✓ build")
	setOther(a, "b", "blocked", time.Now())
	end("  ? build")

	later := time.Now().Add(time.Second)
	a.visited["o1"] = later
	end("  ? build") // it still waits
	a.session("session:o").blocks["b"].states = map[string]rexapi.StatusRecord{}
	end("  ● build")
	old := a.view
	a.view = otherView() // the user goes to that window, and back
	a.view.ActiveWindowID = "window:0000beef"
	a.seeNotified()
	a.view = old
	if got := statusLine(a, 80); got != quiet {
		t.Fatalf("the user saw all: %q", got)
	}
}

// The most urgent session comes first. Without space for the names beside the
// windows, a mark and the number of sessions show, and the windows stay.
func TestNewsWithoutSpace(t *testing.T) {
	a, _ := othersApp(t)
	setOther(a, "a", "done", time.Now())
	s := a.session("session:p")
	s.view = &rexapi.View{SessionID: "session:p", Label: "deploy", Windows: []rexapi.Window{{WindowID: "p1", FocusedBlockID: "p",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "p"}}}}}}
	s.block("p").states["x"] = rexapi.StatusRecord{ID: "x", State: "blocked"}
	if got := statusLine(a, 80); !strings.HasSuffix(strings.TrimRight(got, " "), "  ? deploy  ✓ build") {
		t.Fatalf("wide: %q", got)
	}
	if got := statusLine(a, 34); !strings.HasSuffix(strings.TrimRight(got, " "), "  ? 2") || !strings.Contains(got, "1 one") || !strings.Contains(got, "2 agent") {
		t.Fatalf("narrow: %q", got)
	}
	for cols := 1; cols < 40; cols++ {
		statusLine(a, cols) // must not panic
	}
}

// A click on news goes to its pane, on a window to that window, and on the
// session to the list of sessions.
func TestClickBar(t *testing.T) {
	a, log := othersApp(t)
	setOther(a, "b", "blocked", time.Now())
	a.frame()
	if n := a.drawnNews; len(n) != 1 || n[0].sid != "session:o" || n[0].window != "o1" || n[0].block != "b" {
		t.Fatalf("news %+v", n)
	}
	row := a.barSpots[0].y
	line := []rune(statusLine(a, 80))
	a.frame()
	col := strings.Index(string(line), "2 agent")
	*log = nil
	a.handleMouse(input.Mouse{X: col, Y: row, Press: true})
	if len(*log) != 1 || (*log)[0].method != "session.focus_window" || (*log)[0].payload["window_id"] != "w2" {
		t.Fatalf("a click on window 2: %v", *log)
	}
	if len(a.held) != 0 {
		t.Fatal("the click on the line is held")
	}
	// The mark of a window is part of it.
	setState(a, "other", "x", "blocked", "")
	a.frame()
	*log = nil
	a.handleMouse(input.Mouse{X: col + len("2 agent"), Y: row, Press: true})
	if len(*log) != 1 || (*log)[0].payload["window_id"] != "w2" {
		t.Fatalf("a click on the mark of window 2: %v", *log)
	}
	// In a terminal that became one row high, the last layout still has a pane
	// at the place of the line.
	*log = nil
	a.layout[0].R.H = row + 1
	a.handleMouse(input.Mouse{X: col, Y: row, Press: true})
	if len(*log) != 1 || (*log)[0].payload["window_id"] != "w2" || len(a.held) != 0 {
		t.Fatalf("a click on the line above a pane: %v, held %v", *log, a.held)
	}
	last := a.barSpots[len(a.barSpots)-1]
	a.reconnecting = true // a click then asks no server, which this test does not have
	if !a.clickBar(last.from, row) || !a.clickBar(1, row) || a.clickBar(last.to, row) || a.clickBar(1, row-1) {
		t.Fatalf("wrong places: %+v", a.barSpots)
	}
}

// In less space, first the names of the news go, then the session. Then the
// names of the windows become shorter, but each window keeps one.
func TestLineInLessSpace(t *testing.T) {
	a, _ := othersApp(t)
	setOther(a, "b", "blocked", time.Now())
	for _, c := range []struct {
		cols int
		want string
	}{
		{40, " work  1 one  2 agent           ? build "},
		{32, " work  1 one  2 agent   ? build "},
		{26, " work  1 one  2 agent   ? "},
		{20, " 1 one  2 agent   ? "},
		{19, " 1 one  2 age…   ? "},
	} {
		if got := statusLine(a, c.cols); got != c.want {
			t.Errorf("%d columns:\n got %q\nwant %q", c.cols, got, c.want)
		}
	}
}

// A notification also marks a window of the shown session, but not the window
// that the user is in, nor the pane that trex runs in.
func TestNotificationMarksWindow(t *testing.T) {
	a, _ := othersApp(t)
	report(a, "left", "desktop_notification", `{"title":"","body":"ok"}`)
	if got := statusLine(a, 80); strings.Contains(got, "●") {
		t.Fatalf("the active window: %q", got)
	}
	t.Setenv("REX_BLOCK", "other")
	a.inPane = true
	report(a, "other", "desktop_notification", `{"title":"","body":"ok"}`)
	if got := statusLine(a, 80); strings.Contains(got, "●") {
		t.Fatalf("the pane of trex: %q", got)
	}
	// A terminal that was started from a pane has its REX_BLOCK too, but trex
	// does not run in that pane.
	a.inPane = false
	report(a, "other", "desktop_notification", `{"title":"","body":"ok"}`)
	if got := statusLine(a, 80); !strings.Contains(got, "2 agent●") {
		t.Fatalf("another window: %q", got)
	}
}

// In a very narrow terminal the active window keeps some of its name, and a
// window never shows as a number only. The mark of the news stays, also that of
// one session with a long name.
func TestVeryNarrowLine(t *testing.T) {
	a, _ := othersApp(t)
	a.view.Windows[0].Label = "前端"
	setState(a, "other", "x", "blocked", "")
	for cols, want := range map[int]string{14: " 1 前端  2 a?", 8: " 1 前端", 6: " 1 前"} {
		if got := strings.TrimRight(statusLine(a, cols), " "); got != want {
			t.Errorf("%d columns: %q, want %q", cols, got, want)
		}
	}
	a.view.ActiveWindowID = "w2"
	a.view.Windows[1].Label = "縁"
	for cols, want := range map[int]string{7: " 2 縁?", 6: "2 縁?"} {
		if got := strings.TrimRight(statusLine(a, cols), " "); got != want {
			t.Errorf("%d columns: %q, want %q", cols, got, want)
		}
	}
	a.view.Windows = a.view.Windows[1:]
	a.view.Windows[0].Label = "production-observability-dashboard"
	a.session("session:o").view.Label = "batch-import-for-prod-us-east"
	setOther(a, "b", "blocked", time.Now())
	if got := strings.TrimRight(statusLine(a, 6), " "); got != " 1 p?" {
		t.Errorf("6 columns: %q", got)
	}
	if got := statusLine(a, 8); got != " 1 pro? " {
		t.Errorf("8 columns: %q", got)
	}
	if got := statusLine(a, 48); !strings.HasSuffix(got, "  ? ") {
		t.Errorf("the mark of a session with a long name: %q", got)
	}
}

// The notification of a block that no session has any more goes after a while.
func TestForgetNotified(t *testing.T) {
	a, _ := othersApp(t)
	now := time.Now()
	a.notified = map[string]time.Time{"left": now, "c": now, "gone": now}
	a.forgetNotified(now.Add(time.Minute))
	if len(a.notified) != 3 {
		t.Fatalf("too early: %v", a.notified)
	}
	a.forgetNotified(now.Add(2 * time.Hour))
	if len(a.notified) != 2 || !a.notified["gone"].IsZero() {
		t.Fatalf("after two hours: %v", a.notified)
	}
}

// A notification that the user saw does not come back when its pane moves to
// another window.
func TestSeenNotificationDoesNotMove(t *testing.T) {
	a, _ := othersApp(t)
	report(a, "other", "desktop_notification", `{"title":"","body":"ok"}`)
	a.view.ActiveWindowID = "w2"
	a.applyView(a.view)
	a.view.ActiveWindowID = a.view.Windows[0].WindowID
	a.applyView(a.view)
	a.view.Windows[1].WindowID = "w3" // a window that the user never saw has the pane now
	a.applyView(a.view)
	if got := statusLine(a, 80); strings.Contains(got, "●") {
		t.Fatalf("the mark came back: %q", got)
	}
}
