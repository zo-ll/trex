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
	end("  ● build ok")
	setOther(a, "a", "done", time.Now())
	end("  ✓ build")
	setOther(a, "b", "blocked", time.Now())
	end("  ? build")

	later := time.Now().Add(time.Second)
	a.visited["o1"] = later
	end("  ? build") // it still waits
	a.session("session:o").blocks["b"].states = map[string]rexapi.StatusRecord{}
	end("  ● build ok")
	a.visited["window:0000beef"] = later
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
	last := a.barSpots[len(a.barSpots)-1]
	a.reconnecting = true // a click then asks no server, which this test does not have
	if !a.clickBar(last.from, row) || !a.clickBar(1, row) || a.clickBar(last.to, row) || a.clickBar(1, row-1) {
		t.Fatalf("wrong places: %+v", a.barSpots)
	}
}

// The line shows the question of a program where there is space for it. In less
// space, first the text goes, then the names of the news, then the session. Then
// the names of the windows become shorter, but each window keeps one.
func TestLineInLessSpace(t *testing.T) {
	a, _ := othersApp(t)
	a.session("session:o").block("b").states["x"] = rexapi.StatusRecord{ID: "x", State: "blocked", Msg: "Deploy to staging?"}
	for _, c := range []struct {
		cols int
		want string
	}{
		{60, " work  1 one  2 agent            ? build Deploy to staging? "},
		{46, " work  1 one  2 agent   ? build Deploy to st… "},
		{32, " work  1 one  2 agent   ? build "},
		{26, " 1 one  2 agent   ? build "},
		{25, " 1 one  2 age…   ? build "},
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
	report(a, "other", "desktop_notification", `{"title":"","body":"ok"}`)
	if got := statusLine(a, 80); strings.Contains(got, "●") {
		t.Fatalf("the pane of trex: %q", got)
	}
	t.Setenv("REX_BLOCK", "")
	report(a, "other", "desktop_notification", `{"title":"","body":"ok"}`)
	if got := statusLine(a, 80); !strings.Contains(got, "2 agent●") {
		t.Fatalf("another window: %q", got)
	}
}
