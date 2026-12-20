package app

import (
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
)

// On a narrow screen, the wheel scrolls the line from one end to the other,
// with whole names, and a click goes to the window under it. A window switch
// shows the line as before.
func TestScrollStatusLine(t *testing.T) {
	a := barApp(12, "shell")
	a.view.Windows[0].Label = "first"
	a.view.Windows[4].Label = "日本語"
	var went string
	a.sendHook = func(_ string, p map[string]any) { went, _ = p["window_id"].(string) }
	wheel := func(n int) {
		a.handleMouse(input.Mouse{Press: true, WheelX: n, X: 5, Y: 2})
	}
	const cols = 30
	auto := statusLine(a, cols)
	if !strings.Contains(auto, "12 shell") || strings.Contains(auto, "first") {
		t.Fatalf("the line starts with %q", auto)
	}
	seen := ""
	for range 100 {
		wheel(-1)
		line := statusLine(a, cols)
		seen += line
		for _, s := range a.barSpots {
			if s.from < 0 || s.to > cols || s.from >= s.to || s.y != 2 {
				t.Fatalf("%q: a place %+v", line, s)
			}
		}
	}
	line := statusLine(a, cols)
	if !strings.HasPrefix(line, " bench  1 first  2 shell") || !strings.HasSuffix(strings.TrimRight(line, " "), "›") {
		t.Fatalf("at the left end: %q", line)
	}
	if !strings.Contains(seen, " 5 日本語 ") {
		t.Fatal("window 5 never showed")
	}
	if !a.clickBar(strings.Index(line, "first"), 2) || went != a.view.Windows[0].WindowID {
		t.Fatalf("a click on the first window went to %q", went)
	}
	// The arrow hides a window: a click on it scrolls, and goes to no window.
	went = ""
	if !a.clickBar(len([]rune(strings.TrimRight(line, " ")))-1, 2) || went != "" {
		t.Fatalf("a click on the right arrow went to %q", went)
	}
	if line = statusLine(a, cols); !strings.HasPrefix(line, "‹") || strings.Contains(line, "first") {
		t.Fatalf("after a click on the right arrow: %q", line)
	}
	if !a.clickBar(0, 2) || went != "" {
		t.Fatalf("a click on the left arrow went to %q", went)
	}
	if line = statusLine(a, cols); !strings.HasPrefix(line, " bench  1 first") {
		t.Fatalf("after a click on the left arrow: %q", line)
	}

	for range 100 {
		wheel(1)
	}
	if line = statusLine(a, cols); !strings.HasPrefix(line, "‹") || !strings.HasSuffix(strings.TrimRight(line, " "), "12 shell") {
		t.Fatalf("at the right end: %q", line)
	}

	a.view.ActiveWindowID = a.view.Windows[0].WindowID
	wheel(-1) // before the next draw: it must not keep the scroll
	fresh := barApp(12, "shell")
	fresh.view = a.view
	if got, want := statusLine(a, cols), statusLine(fresh, cols); got != want {
		t.Fatalf("after a switch: %q, want %q", got, want)
	}
	// The name of a mode stays.
	a.copy = &copyMode{}
	statusLine(a, cols)
	wheel(3)
	if line = statusLine(a, cols); !strings.HasPrefix(line, " copy ‹") {
		t.Fatalf("in copy mode: %q", line)
	}

	// A line that fits does not scroll.
	a = barApp(2, "sh")
	auto = statusLine(a, 80)
	wheel(1)
	if got := statusLine(a, 80); got != auto {
		t.Fatalf("a short line scrolled: %q", got)
	}
}
