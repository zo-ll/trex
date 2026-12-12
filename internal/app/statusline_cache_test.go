package app

import (
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/trex/internal/rexapi"
)

// barDraw is a status line as a test sees it: its cells, and what a click on
// each place does.
type barDraw struct {
	cells []screen.Cell
	spots []string
}

// drawBar draws the status line of a on a frame of cols columns.
func drawBar(a *app, cols int) barDraw {
	f := screen.NewFrame(cols, 3)
	a.drawStatus(f)
	d := barDraw{cells: slices.Clone(f.Cells[2*cols:])}
	for _, s := range a.barSpots {
		// A click on a window sends its focus. The other clicks need a
		// server: their function tells what they do.
		click := runtime.FuncForPC(reflect.ValueOf(s.click).Pointer()).Name()
		var sent []string
		if strings.Contains(click, "windowPieces") {
			hook := a.sendHook
			a.sendHook = func(m string, p map[string]any) { sent = append(sent, fmt.Sprint(m, p)) }
			s.click()
			a.sendHook = hook
		}
		d.spots = append(d.spots, fmt.Sprintf("%d-%d y%d %s %v", s.from, s.to, s.y, click, sent))
	}
	return d
}

// cacheApp is a session of 12 windows with marks, notices and news, which do
// not fit on a narrow line.
func cacheApp() *app {
	a := barApp(12, "backend-services")
	a.notified, a.visited = map[string]time.Time{}, map[string]time.Time{}
	a.view.Windows[3].Label = "日本語の名前"
	a.view.ActiveWindowID = a.view.Windows[1].WindowID // the line cuts the windows before it
	a.shownState().marks[a.view.Windows[5].WindowID] = winMarks{bell: true}
	a.sendHook = func(string, map[string]any) {}
	return a
}

// After each change, the status line is the same as a fresh draw. Without a
// change, it comes from the last frame.
func TestStatusLineAfterChanges(t *testing.T) {
	changes := []struct {
		name   string
		change func(a *app, cols *int)
	}{
		{"nothing", func(*app, *int) {}},
		{"resize", func(_ *app, cols *int) { *cols = 50 }},
		{"focus", func(a *app, _ *int) { a.view.ActiveWindowID = a.view.Windows[9].WindowID }},
		{"off-screen active window", func(a *app, _ *int) { a.view.ActiveWindowID = a.view.Windows[11].WindowID }},
		{"new window", func(a *app, _ *int) {
			w := a.view.Windows[0]
			w.WindowID, w.Label = "new", "new"
			a.view.Windows = append(a.view.Windows, w)
		}},
		{"window closed", func(a *app, _ *int) { a.view.Windows = a.view.Windows[:4] }},
		{"session", func(a *app, _ *int) {
			a.view = &rexapi.View{SessionID: "s2", Label: "other", Windows: a.view.Windows[:2:2]}
		}},
		{"name", func(a *app, _ *int) { a.view.Windows[2].Label = "renamed" }},
		{"program", func(a *app, _ *int) {
			w := a.view.Windows[2]
			w.Label = ""
			a.view.Windows[2] = w
			a.shownState().block(w.FocusedBlockID).program = "vim"
		}},
		{"program status", func(a *app, _ *int) {
			a.shownState().block(a.view.Windows[4].FocusedBlockID).states["x"] = rexapi.StatusRecord{ID: "x", State: "blocked"}
		}},
		{"bell to activity", func(a *app, _ *int) { a.shownState().marks[a.view.Windows[5].WindowID] = winMarks{activity: true} }},
		{"activity", func(a *app, _ *int) { a.shownState().marks[a.view.Windows[6].WindowID] = winMarks{activity: true} }},
		{"notification", func(a *app, _ *int) { a.notified[a.view.Windows[7].FocusedBlockID] = time.Unix(1, 0) }},
		{"news", func(a *app, _ *int) {
			s := a.session("session:o")
			s.view = &rexapi.View{SessionID: "session:o", Label: "ops", Windows: []rexapi.Window{{WindowID: "ow",
				Layers: []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{BlockID: "ob"}}}}}}
			a.notified["ob"] = time.Unix(1, 0)
		}},
		{"notice", func(a *app, _ *int) { a.msg = "something happened" }},
		{"reconnect", func(a *app, _ *int) { a.reconnecting = true }},
		{"mode", func(a *app, _ *int) { a.copy = &copyMode{} }},
		{"pending keys", func(a *app, _ *int) { a.pending = []input.Key{{Rune: 'q', Mods: input.ModAlt}} }},
		{"search", func(a *app, _ *int) {
			a.copy = &copyMode{}
			a.search.typing, a.search.typed = true, []rune("needle")
		}},
		{"host", func(a *app, _ *int) { a.host = "box" }},
	}
	for _, c := range changes {
		for _, cols := range []int{12, 40, 120} {
			a := cacheApp()
			drawBar(a, cols)
			spots := a.barSpots
			c.change(a, &cols)
			got := drawBar(a, cols)
			if c.name == "nothing" && (len(spots) == 0 || &a.barSpots[0] != &spots[0]) {
				t.Errorf("%d columns: the line without a change was drawn again", cols)
			}
			a.bar = statusBar{}
			if want := drawBar(a, cols); !reflect.DeepEqual(got, want) {
				t.Errorf("%s, %d columns:\ngot  %v\nwant %v", c.name, cols, got, want)
			}
		}
	}
}

// A modal over the line does not get into it: the next frame has the line.
func TestStatusLineUnderAModal(t *testing.T) {
	a := cacheApp()
	f := screen.NewFrame(80, 3)
	a.drawStatus(f)
	want := slices.Clone(f.Cells[160:])
	for x := range 80 {
		f.Set(x, 2, screen.Cell{Ch: "m"})
	}
	a.drawStatus(f)
	if !slices.Equal(f.Cells[160:], want) {
		t.Error("the line after a modal is not the line before it")
	}
}

// A hidden line takes no click, and a shown one again takes the clicks.
func TestHiddenStatusLineTakesNoClick(t *testing.T) {
	a, _ := twoWindows(t)
	withRenderer(t, a)
	a.frame()
	want := len(a.barSpots)
	if want == 0 {
		t.Fatal("the line takes no click")
	}
	a.passing = true
	a.frame()
	if len(a.barSpots) != 0 {
		t.Error("the hidden line takes clicks")
	}
	a.passing = false
	a.frame()
	if len(a.barSpots) != want {
		t.Errorf("%d places take a click, want %d", len(a.barSpots), want)
	}
}
