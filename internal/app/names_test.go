package app

import (
	"strings"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

func TestProgramName(t *testing.T) {
	for _, c := range []struct {
		p    rexapi.Process
		want string
	}{
		{rexapi.Process{Name: "bash", Argv0: "-bash"}, "bash"},
		{rexapi.Process{Name: "2.1.337", Argv0: "claude"}, "claude"},
		{rexapi.Process{Name: "node", Argv0: "pi"}, "pi"},
		{rexapi.Process{Name: "python3.14", Argv0: "python3", Script: "/home/me/my tool.py"}, "my tool.py"},
		{rexapi.Process{Name: "nginx", Argv0: "nginx: master process"}, "nginx"},
		{rexapi.Process{Name: "vim", Argv0: "/usr/bin/vim"}, "vim"},
		{rexapi.Process{Name: "top"}, "top"},
		{rexapi.Process{Name: "x", Argv0: "a\x1bb"}, "ab"},
		{rexapi.Process{}, ""},
	} {
		if got := programName(&c.p); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.p, got, c.want)
		}
	}
}

func namedApp(t *testing.T) (*app, *[]sent) {
	a, log := testApp(t, twoPanes(), "left")
	w := &a.view.Windows[0]
	w.WindowID = "window:0000-89abcdef"
	w.Label = "Window 89abcdef"
	a.view.ActiveWindowID = w.WindowID
	return a, log
}

func TestWindowNameFollowsTheFocusedProgram(t *testing.T) {
	a, _ := namedApp(t)
	a.setProgram(a.block("left"), "bash")
	a.setProgram(a.block("right"), "pi")
	if got := statusLine(a, 60); !strings.Contains(got, "1:bash") {
		t.Fatalf("status %q, want bash", got)
	}
	a.setProgram(a.block("left"), "claude")
	if got := statusLine(a, 60); !strings.Contains(got, "1:claude") {
		t.Fatalf("status %q, want claude", got)
	}
	a.view.Windows[0].FocusedBlockID = "right"
	if got := statusLine(a, 60); !strings.Contains(got, "1:pi") {
		t.Fatalf("status %q, want pi", got)
	}
	a.view.Windows[0].Label = "mine" // the user's own name stays
	if got := statusLine(a, 60); !strings.Contains(got, "1:mine") {
		t.Fatalf("status %q, want mine", got)
	}
}

// An idle pane is not read again, and neither is a window that the user
// named.
func TestProgramReadOnlyAfterOutput(t *testing.T) {
	const method = rexapi.TerminalCreator + ".process"
	a, log := namedApp(t)
	b := a.block("left")
	ticks := func() int {
		*log = nil
		for range 5 {
			a.readNames()
		}
		return count(*log, method)
	}
	if n := ticks(); n != nameReads {
		t.Fatalf("a new block: %d reads, want %d", n, nameReads)
	}
	if n := ticks(); n != 0 {
		t.Fatalf("an idle block: %d reads", n)
	}
	b.reads = nameReads // as output does
	a.view.Windows[0].Label = "mine"
	if n := ticks(); n != 0 {
		t.Fatalf("a named window: %d reads", n)
	}
	a.view.Windows[0].Label = "Window 89abcdef"
	if n := ticks(); n != nameReads {
		t.Fatalf("after output: %d reads, want %d", n, nameReads)
	}
}
