package app

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
)

// relayApp is twoWindows in a terminal that takes status reports, and what trex
// told that terminal.
func relayApp(t *testing.T) (*app, func() string) {
	a, _ := twoWindows(t)
	a.view.Label = "main"
	out := &strings.Builder{}
	a.out = out
	a.relay.placed = true
	a.handleInput(input.Event{Kind: input.EventStatus})
	if got := reports(out.String()); got != "clear" {
		t.Errorf("at the start: %q", got)
	}
	out.Reset()
	return a, func() string { defer out.Reset(); return reports(out.String()) }
}

// reports makes the status reports in s readable: the state, then the other
// values, with the texts decoded.
func reports(s string) string {
	var all []string
	for _, r := range strings.Split(s, "\x1b]7501;state=")[1:] {
		r, _, _ = strings.Cut(r, "\x1b\\")
		parts := strings.Split(r, ":")
		for i, p := range parts {
			if k, v, _ := strings.Cut(p, "="); k == "title" || k == "msg" {
				b, _ := base64.StdEncoding.DecodeString(v)
				parts[i] = k + "=" + string(b)
			}
		}
		all = append(all, strings.Join(parts, " "))
	}
	return strings.Join(all, "\n")
}

func record(id, state, more string) string {
	return fmt.Sprintf(`{"id":%q,"record":{"state":%q%s}}`, id, state, more)
}

func TestRelayStatus(t *testing.T) {
	a, told := relayApp(t)
	for _, c := range []struct{ block, name, payload, want string }{
		{"other", "changed", record("", "working", `,"msg":"step 1","progress":1`), "working id=1 title=main 2:agent"},
		{"other", "changed", record("", "working", `,"msg":"step 2","progress":2`), ""},
		{"other", "changed", record("", "blocked", `,"kind":"permission","msg":"run\u0007 make","effective_app":"pi"`),
			"blocked id=1 kind=permission app=pi title=main 2:agent msg=run make"},
		{"left", "changed", record("build/test", "done", `,"title":"Tests"`), "done id=2/build/test title=main 1:win msg=Tests"},
		{"left", "removed", `{"ids":["build/test","gone"],"reason":"clear"}`, "clear id=2/build/test"},
		{"other", "removed", `{"ids":[""],"reason":"prompt"}`, "clear id=1"},
	} {
		statusEvent(a, c.block, "program_status_"+c.name, c.payload)
		if got := told(); got != c.want {
			t.Errorf("%s %s: told %q, want %q", c.block, c.payload, got, c.want)
		}
	}
}

// The states that the terminal gets for what an agent reports in one turn.
func TestRelayAgents(t *testing.T) {
	for _, c := range []struct {
		app, reports, want string
	}{
		{"claude-code", "working blocked working done", "working blocked working done"},
		{"codex", "idle working done", "idle working done"},
		{"pi", "working idle", "working idle"}, // the user stopped it
		{"opencode", "idle working idle", "idle working done"},
		// Pi gives the screen to an editor, and comes back.
		{"pi", "working done clear done working", "working done working"},
		{"pi", "done prompt done", "done clear done"},
		{"pi", "working clear working", "working clear working"},
	} {
		a, told := relayApp(t)
		for _, state := range strings.Fields(c.reports) {
			if state == "clear" || state == "prompt" {
				statusEvent(a, "other", "program_status_removed", fmt.Sprintf(`{"ids":[""],"reason":%q}`, state))
				continue
			}
			statusEvent(a, "other", "program_status_changed", record("", state, fmt.Sprintf(`,"effective_app":%q`, c.app)))
		}
		var got []string
		for _, r := range strings.Split(told(), "\n") {
			state, _, _ := strings.Cut(r, " ")
			got = append(got, state)
		}
		if got := strings.Join(got, " "); got != c.want {
			t.Errorf("%s %s: told %q, want %q", c.app, c.reports, got, c.want)
		}
	}
}

// Pi removes its status when it quits. The next program in its pane can have the
// same end, and report nothing before it.
func TestRelayAfterQuit(t *testing.T) {
	a, told := relayApp(t)
	statusEvent(a, "other", "program_status_changed", record("", "error", `,"effective_app":"pi"`))
	statusEvent(a, "other", "program_status_removed", `{"ids":[""],"reason":"clear"}`)
	told()
	statusEvent(a, "other", "program_status_changed", record("", "error", `,"effective_app":"make"`))
	if got, want := told(), "error id=1 app=make title=main 2:agent"; got != want {
		t.Errorf("told %q, want %q", got, want)
	}
}

// trex tells nothing to a terminal that does not take reports, in a pane of its
// own server, and before it knows whether it is in one.
func TestRelayIsOff(t *testing.T) {
	for _, r := range []struct{ takes, placed, inPane bool }{{false, true, false}, {true, false, false}, {true, true, true}} {
		a, _ := twoWindows(t)
		out := &strings.Builder{}
		a.out = out
		a.startRelay(func() { a.relay.takes, a.relay.placed, a.inPane = r.takes, r.placed, r.inPane })
		statusEvent(a, "other", "program_status_changed", record("", "done", ""))
		statusEvent(a, "other", "program_status_removed", `{"ids":[""],"reason":"prompt"}`)
		a.relayClosed("other")
		a.endRelay()
		if out.Len() > 0 {
			t.Errorf("%+v: wrote %q", r, out)
		}
	}
}

func TestRelayOtherSession(t *testing.T) {
	a, told := relayApp(t)
	event := func(name, payload string) {
		a.handleEvent(rexapi.Event{SessionID: "session:jobs", Type: "block_event", Payload: []byte(
			`{"block_id":"b","creator_name":"com.superlogical.terminal","name":"` + name + `","payload":` + payload + `}`)})
	}
	// Before trex has the view, the name of the place is not known.
	event("program_status_changed", record("", "blocked", ""))
	if got, want := told(), "blocked id=1 title=a program"; got != want {
		t.Errorf("told %q, want %q", got, want)
	}
	s := a.session("session:jobs")
	// A window that the user did not name.
	s.view = &rexapi.View{Label: "jobs", Windows: []rexapi.Window{{WindowID: "window:5fade0a0", Label: "Window 5fade0a0",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{BlockID: "b"}}}}}}
	event("program_status_changed", record("", "done", `,"effective_app":"claude-code"`))
	if got, want := told(), "done id=1 app=claude-code title=jobs 1:claude-code"; got != want {
		t.Errorf("told %q, want %q", got, want)
	}
	a.relayLost() // keeps the end of work
	if got := told(); got != "" {
		t.Errorf("told %q", got)
	}
	event("program_status_changed", record("", "working", ""))
	told()
	a.relayLost()
	if got := told(); got != "clear id=1" {
		t.Errorf("after lost events: told %q", got)
	}
	event("program_status_changed", record("x", "working", ""))
	told()
	a.handleEvent(rexapi.Event{SessionID: "session:jobs", Type: "block_closed", Payload: []byte(`{"block_id":"b"}`)})
	if got := told(); got != "clear id=1" {
		t.Errorf("after the pane closed: told %q", got)
	}
	event("program_status_changed", record("", "working", ""))
	told()
	a.handleEvent(rexapi.Event{SessionID: "session:jobs", Type: "session_destroyed", Payload: []byte(`{}`)})
	if got := told(); got != "clear id=2" {
		t.Errorf("after the session ended: told %q", got)
	}
	a.endRelay()
	if got := told(); got != "clear" {
		t.Errorf("at the end: told %q", got)
	}
}
