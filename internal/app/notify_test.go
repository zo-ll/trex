package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
)

// phoneApp is twoWindows in ptero, and what trex wrote to its terminal.
func phoneApp(t *testing.T) (*app, func() string) {
	a, _ := twoWindows(t)
	a.view.Label = "main"
	a.handleInput(input.Event{Kind: input.EventName, Name: "ptero (libghostty)"})
	out := &strings.Builder{}
	a.out = out
	return a, func() string { defer out.Reset(); return out.String() }
}

func osc777(title, body string) string { return "\x1b]777;notify;" + title + ";" + body + "\x1b\\" }

func record(id, state, more string) string {
	return fmt.Sprintf(`{"id":%q,"record":{"state":%q%s}}`, id, state, more)
}

// An agent that ends its turn or needs an answer gives one notification, also
// in the pane that the user is in. The same state again gives none.
func TestNotifyStatus(t *testing.T) {
	a, wrote := phoneApp(t)
	for _, c := range []struct{ block, payload, want string }{
		{"other", record("", "working", ""), ""},
		{"other", record("", "done", ""), osc777("main 2:agent is done", "")},
		{"other", record("", "done", ""), ""},
		{"other", record("", "blocked", `,"kind":"permission","msg":"run make"`), osc777("main 2:agent needs a permission", "run make")},
		{"other", record("", "blocked", `,"msg":"run make"`), ""},
		{"left", record("x", "blocked", ""), osc777("main 1:win needs an answer", "")},
		{"other", record("build/test", "done", ""), ""},
		{"left", record("", "error", `,"title":"no\u0007 network"`), osc777("main 1:win has an error", "no network")},
	} {
		statusEvent(a, c.block, "program_status_changed", c.payload)
		if got := wrote(); got != c.want {
			t.Errorf("%s %s: wrote %q, want %q", c.block, c.payload, got, c.want)
		}
	}
}

// The states that the agents report in one turn give one notification for the
// end, and one for a question.
func TestNotifyAgents(t *testing.T) {
	const ses = "ses_1"
	for _, c := range []struct {
		app     string
		reports [][2]string // the record and its state
		want    []string
	}{
		{"claude-code", [][2]string{{"", "working"}, {"", "blocked"}, {"", "working"}, {"", "done"}}, []string{"needs an answer", "is done"}},
		{"pi", [][2]string{{"", "idle"}, {"", "working"}, {"", "done"}}, []string{"is done"}},
		{"pi", [][2]string{{"", "working"}, {"", "idle"}}, nil}, // the user stopped it
		{"codex", [][2]string{{"", "idle"}, {"", "working"}, {"", "error"}}, []string{"has an error"}},
		{"opencode", [][2]string{{"", "idle"}, {"", "working"}, {ses, "working"}, {"", "blocked"}, {ses, "blocked"},
			{"", "working"}, {ses, "working"}, {ses, "clear"}, {"", "idle"}}, []string{"needs an answer", "is done"}},
		// Two sessions work, and one ends. At the end, OpenCode removes all.
		{"opencode", [][2]string{{"", "working"}, {ses, "working"}, {"ses_2", "working"}, {ses, "clear"}}, []string{"is done"}},
		{"opencode", [][2]string{{"", "working"}, {ses, "working"}, {"", "clear"}}, nil},
		// Pi gives the screen to an editor, and comes back.
		{"pi", [][2]string{{"", "working"}, {"", "done"}, {"", "clear"}, {"", "done"}}, []string{"is done"}},
		{"pi", [][2]string{{"", "error"}, {"", "clear"}, {"", "error"}, {"", "working"}}, []string{"has an error"}},
		// With the experiment that reports results.
		{"opencode", [][2]string{{"", "working"}, {ses, "working"}, {"", "done"}, {ses, "done"}, {"", "idle"}}, []string{"is done"}},
	} {
		a, wrote := phoneApp(t)
		for _, r := range c.reports {
			if r[1] == "clear" {
				statusEvent(a, "other", "program_status_removed", fmt.Sprintf(`{"ids":[%q],"reason":"clear"}`, r[0]))
				continue
			}
			statusEvent(a, "other", "program_status_changed", record(r[0], r[1], fmt.Sprintf(`,"effective_app":%q`, c.app)))
		}
		want := ""
		for _, w := range c.want {
			want += osc777("main 2:agent "+w, "")
		}
		if got := wrote(); got != want {
			t.Errorf("%s %v: wrote %q, want %q", c.app, c.reports, got, want)
		}
	}
}

func TestNotifyProgram(t *testing.T) {
	a, wrote := phoneApp(t)
	statusEvent(a, "other", "desktop_notification", `{"title":"Build","body":"ok"}`)
	if got, want := wrote(), osc777("main 2:agent: Build", "ok"); got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
	// The same news as a status.
	statusEvent(a, "other", "program_status_changed", record("", "done", `,"msg":"ok"`))
	if got := wrote(); got != "" {
		t.Errorf("wrote %q for the same news", got)
	}
	for range 10 {
		statusEvent(a, "other", "desktop_notification", `{"body":"again"}`)
	}
	if got := strings.Count(wrote(), "\x1b]777"); got != noticeLimit-1 {
		t.Errorf("%d notifications after the first one, want %d", got, noticeLimit-1)
	}
	a.notices[0].at = time.Now().Add(-noticeWindow)
	statusEvent(a, "other", "desktop_notification", `{"body":"later"}`)
	if got := wrote(); got == "" {
		t.Error("no notification after the limit ended")
	}
}

// In another terminal, trex writes nothing to it.
func TestNotifyIsOff(t *testing.T) {
	a, wrote := phoneApp(t)
	a.notifies = false
	for _, name := range []string{"foot(1.25.0)", "libghostty", "pterodactyl", ""} {
		a.handleInput(input.Event{Kind: input.EventName, Name: name})
	}
	statusEvent(a, "other", "desktop_notification", `{"body":"ok"}`)
	statusEvent(a, "other", "program_status_changed", record("", "done", ""))
	if got := wrote(); got != "" {
		t.Errorf("wrote %q", got)
	}
}

func TestNotifyOtherSession(t *testing.T) {
	a, wrote := phoneApp(t)
	event := func(name, payload string) {
		a.handleOtherStatus("session:jobs", rexapi.BlockEvent{BlockID: "b", Name: name, Payload: []byte(payload)})
	}
	s := a.session("session:jobs")
	s.view = &rexapi.View{Label: "jobs", Windows: []rexapi.Window{{WindowID: "j", Label: "build",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{BlockID: "b"}}}}}}
	// trex did not read the session yet: the program can be done for long.
	event("program_status_changed", record("", "done", ""))
	if got := wrote(); got != "" {
		t.Errorf("wrote %q for an old state", got)
	}
	event("program_status_changed", record("", "working", ""))
	event("program_status_changed", record("", "done", ""))
	if got, want := wrote(), osc777("jobs 1:build is done", ""); got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
	event("desktop_notification", `{"body":"hi"}`)
	if got, want := wrote(), osc777("jobs 1:build", "hi"); got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
	// A window that the user did not name.
	s.view.Windows[0].WindowID, s.view.Windows[0].Label = "window:5fade0a0", "Window 5fade0a0"
	event("desktop_notification", `{"body":"a"}`)
	event("program_status_changed", record("", "blocked", `,"effective_app":"claude-code"`))
	if got, want := wrote(), osc777("jobs 1", "a")+osc777("jobs 1:claude-code needs an answer", ""); got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
	// Before trex has the view, the name of the place is not known.
	s.view = nil
	event("desktop_notification", `{"title":"hello"}`)
	if got, want := wrote(), osc777("a program: hello", ""); got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
}

// A script that only reports its end does so again each time it runs: at the
// prompt of the shell, the server removes its status.
func TestNotifyAfterPrompt(t *testing.T) {
	a, wrote := phoneApp(t)
	for range 2 {
		statusEvent(a, "other", "program_status_changed", record("", "done", ""))
		if got := wrote(); got == "" {
			t.Error("no notification")
		}
		statusEvent(a, "other", "program_status_removed", `{"ids":[""],"reason":"prompt"}`)
		a.notices = nil // as after a while
	}
}

// Another pane of the window has the focus, and its program names the window.
func TestNotifyNamesTheProgram(t *testing.T) {
	a, wrote := phoneApp(t)
	w := &a.view.Windows[1]
	w.WindowID, w.Label = "window:5fade0a0", "Window 5fade0a0"
	a.block("other").program = "vim"
	statusEvent(a, "other", "program_status_changed", record("", "done", `,"effective_app":"claude-code"`))
	if got, want := wrote(), osc777("main 2:claude-code is done", ""); got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
}

// Pi removes its status when it quits. The next program in its pane can have the
// same end, and report nothing before it.
func TestNotifyAfterQuit(t *testing.T) {
	a, wrote := phoneApp(t)
	statusEvent(a, "other", "program_status_changed", record("", "error", `,"effective_app":"pi"`))
	statusEvent(a, "other", "program_status_removed", `{"ids":[""],"reason":"clear"}`)
	wrote()
	a.notices = nil // as after a while
	statusEvent(a, "other", "program_status_changed", record("", "error", `,"effective_app":"build"`))
	if got, want := wrote(), osc777("main 2:agent has an error", ""); got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
}
