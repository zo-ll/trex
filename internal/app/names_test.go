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
	a.setProcess(a.block("left"), &rexapi.Process{Name: "bash"})
	a.setProcess(a.block("right"), &rexapi.Process{Name: "pi"})
	if got := statusLine(a, 60); !strings.Contains(got, "1 bash") {
		t.Fatalf("status %q, want bash", got)
	}
	a.setProcess(a.block("left"), &rexapi.Process{Name: "claude"})
	if got := statusLine(a, 60); !strings.Contains(got, "1 claude") {
		t.Fatalf("status %q, want claude", got)
	}
	a.view.Windows[0].FocusedBlockID = "right"
	if got := statusLine(a, 60); !strings.Contains(got, "1 pi") {
		t.Fatalf("status %q, want pi", got)
	}
	a.view.Windows[0].Label = "mine" // the user's own name stays
	if got := statusLine(a, 60); !strings.Contains(got, "1 mine") {
		t.Fatalf("status %q, want mine", got)
	}
}

// The event of a new process names the window, and new shells start in the
// folder of the focused pane.
func TestProcessEvent(t *testing.T) {
	a, log := namedApp(t)
	a.setProcess(a.block("right"), &rexapi.Process{Name: "bash", Cwd: "/other"})
	event := func(payload string) { statusEvent(a, "left", "process_changed", payload) }
	event(`{"generation":1,"foreground":{"pid":1,"name":"vim","argv0":"vim","cwd":"/src/trex"}}`)
	event(`{"generation":2,"foreground":null}`) // it cannot be read: keep the last one
	if got := statusLine(a, 60); !strings.Contains(got, "1 vim") {
		t.Errorf("status %q, want vim", got)
	}
	*log = nil
	actions["window.new"].run(a, nil)
	a.splitPane(nil)
	a.splitPane(map[string]any{"layout": "vertical"})
	n := 0
	for _, s := range *log {
		lay, ok := s.payload["layout"].(map[string]any)
		if !ok {
			continue
		}
		n++
		if cwd := lay["block"].(map[string]any)["options"].(map[string]any)["cwd"]; cwd != "/src/trex" {
			t.Errorf("%s starts in %v", s.method, cwd)
		}
	}
	if n != 3 {
		t.Errorf("%d new shells, want 3", n)
	}
}

// Each block is read once when it enters the view, and again after an outage.
func TestProcessReadOnce(t *testing.T) {
	const method = rexapi.TerminalCreator + ".process"
	a, log := namedApp(t)
	v := *a.view
	a.applyView(&v)
	a.applyView(&v)
	if n := count(*log, method); n != 2 {
		t.Errorf("%d reads of 2 blocks", n)
	}
	a.setProcess(a.block("left"), &rexapi.Process{Name: "vim"})
	a.finishReconnect(reconnResult{c: &rexapi.Control{}, view: &v})
	if n := count(*log, method); n != 4 {
		t.Errorf("%d reads after a reconnect, want 4", n)
	}
	if got := statusLine(a, 60); !strings.Contains(got, "1 vim") {
		t.Errorf("status %q lost the name", got)
	}
}

// A shell has the name of its folder, so that several shells have several
// names. A change of the folder comes as an event.
func TestShellHasTheNameOfItsFolder(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	a, _ := namedApp(t)
	for _, c := range []struct{ program, cwd, want string }{
		{"-bash", "/src/trex", "1 trex "}, {"-bash", "/home/me", "1 bash "}, {"-bash", "/", "1 / "}, {"vim", "/src/trex", "1 vim "},
	} {
		a.dirty = false
		statusEvent(a, "left", "process_changed", `{"generation":1,"foreground":{"pid":1,"argv0":"`+c.program+`","cwd":"`+c.cwd+`"}}`)
		if got := statusLine(a, 60); !strings.Contains(got, c.want) || !a.dirty {
			t.Errorf("%s in %s: %q, redraw %v", c.program, c.cwd, got, a.dirty)
		}
	}
	// The title of a desktop notification has the name of the program.
	a.setProcess(a.block("left"), &rexapi.Process{Name: "bash", Cwd: "/src/trex"})
	if got := a.noticeTitle(a.view, a.shownState(), &a.view.Windows[0], true, "Build"); !strings.Contains(got, "1:bash: Build") {
		t.Errorf("title %q", got)
	}
}
