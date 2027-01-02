package app

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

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
	a.relay.since = time.Now()
	a.relay.placed, a.relay.servers = true, []string{"s"}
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
	deep := "a/b/c/d/e/f/g/h"
	for _, c := range []struct{ block, name, payload, want string }{
		{"other", "changed", record("", "working", `,"msg":"step 1","progress":1`), "working id=s.1 title=main 2:agent"},
		{"other", "changed", record("", "working", `,"msg":"step 2","progress":2`), ""},
		{"other", "changed", record("", "blocked", `,"kind":"permission","msg":"run\u0007 make","effective_app":"pi"`),
			"blocked id=s.1 kind=permission app=pi title=main 2:agent msg=run make"},
		{"left", "changed", record("build/test", "done", `,"title":"Tests"`), "done id=s.2/build/test title=main 1:win msg=Tests"},
		{"left", "removed", `{"ids":["build/test","gone"],"reason":"clear"}`, "clear id=s.2/build/test"},
		{"other", "removed", `{"ids":[""],"reason":"prompt"}`, "clear id=s.1"},
		// Too deep for the terminal with the number of the block.
		{"left", "changed", record(deep, "blocked", ""), "blocked id=s.3 title=main 1:win"},
		{"left", "removed", `{"ids":["` + deep + `"],"reason":"clear"}`, "clear id=s.3"},
		// From a trex over ssh that shows the same server, and from another server.
		{"left", "changed", record("t.1/s.7/x", "blocked", ""), ""},
		{"left", "changed", record("t.1", "blocked", ""), "blocked id=s.2/t.1 title=main 1:win"},
	} {
		statusEvent(a, c.block, "program_status_"+c.name, c.payload)
		if got := told(); got != c.want {
			t.Errorf("%s %s: told %q, want %q", c.block, c.payload, got, c.want)
		}
	}
}

// The states that the terminal gets for what an agent reports. A number before a
// state is the process that reports it, and a name after a comma its record.
func TestRelayAgents(t *testing.T) {
	for _, c := range []struct {
		app, reports, want string
	}{
		{"claude-code", "working blocked working done", "working blocked working done"},
		{"codex", "idle working done", "idle working done"},
		{"pi", "working idle", "working idle"}, // the user stopped it
		{"opencode", "idle working idle", "idle working done"},
		// Two conversations work, and one ends. The last end is that of the program.
		{"opencode", "working working,a working,b clear,a clear,b idle",
			"working working working clear done clear clear done"},
		// Pi gives the screen to an editor, and comes back.
		{"pi", "working done clear done working done", "working done clear working done"},
		// A new process with the same end, with and without a prompt between.
		{"make", "1:done 2:done", "done clear done"},
		{"make", "1:done clear 2:done", "done clear done"},
		{"make", "1:done clear 1:working 1:done", "done clear working done"},
		{"pi", "done prompt done", "done clear done"},
		{"pi", "working clear working", "working clear working"},
	} {
		a, told := relayApp(t)
		for _, report := range strings.Fields(c.reports) {
			pid, state, ok := strings.Cut(report, ":")
			if !ok {
				pid, state = "1", report
			}
			state, rid, _ := strings.Cut(state, ",")
			if state == "clear" || state == "prompt" {
				statusEvent(a, "other", "program_status_removed", fmt.Sprintf(`{"ids":[%q],"reason":%q}`, rid, state))
				continue
			}
			statusEvent(a, "other", "program_status_changed", record(rid, state, fmt.Sprintf(`,"effective_app":%q,"owner":{"pid":%s}`, c.app, pid)))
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

func jobsEvent(a *app, sid, name, payload string) {
	a.handleEvent(rexapi.Event{SessionID: sid, Type: "block_event", Payload: []byte(
		`{"block_id":"b","creator_name":"com.superlogical.terminal","name":"` + name + `","payload":` + payload + `}`)})
}

func TestRelayOtherSession(t *testing.T) {
	a, told := relayApp(t)
	// Before trex has the view, the name of the place is not known.
	jobsEvent(a, "session:jobs", "program_status_changed", record("", "blocked", ""))
	if got, want := told(), "blocked id=s.1 title=a program"; got != want {
		t.Errorf("told %q, want %q", got, want)
	}
	// A window that the user did not name.
	a.session("session:jobs").view = &rexapi.View{Label: "jobs", Windows: []rexapi.Window{{WindowID: "window:5fade0a0", Label: "Window 5fade0a0",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{BlockID: "b"}}}}}}
	asked := record("", "blocked", `,"effective_app":"claude-code","updated_at":"2027-01-02T03:00:00Z"`)
	jobsEvent(a, "session:jobs", "program_status_changed", asked)
	if got, want := told(), "blocked id=s.1 app=claude-code title=jobs 1:claude-code"; got != want {
		t.Errorf("told %q, want %q", got, want)
	}
	closed := func(sid string) {
		a.handleEvent(rexapi.Event{SessionID: sid, Type: "block_closed", Payload: []byte(`{"block_id":"b"}`)})
	}
	// The window moves to another session, and the server tells its status again.
	closed("session:jobs")
	jobsEvent(a, "session:new", "program_status_changed", asked)
	a.relayTick(time.Now().Add(closeWait))
	if got := told(); got != "" {
		t.Errorf("after a move: told %q", got)
	}
	closed("session:new")
	a.relayTick(time.Now())
	if got := told(); got != "" {
		t.Errorf("too early: told %q", got)
	}
	a.relayTick(time.Now().Add(closeWait))
	if got := told(); got != "clear id=s.1" || len(a.relay.blocks) > 0 {
		t.Errorf("after the pane closed: told %q, and %d blocks stay", got, len(a.relay.blocks))
	}
	jobsEvent(a, "session:new", "program_status_changed", record("", "working", ""))
	told()
	a.handleEvent(rexapi.Event{SessionID: "session:new", Type: "session_destroyed", Payload: []byte(`{}`)})
	a.relayTick(time.Now().Add(closeWait))
	if got := told(); got != "clear id=s.2" {
		t.Errorf("after the session ended: told %q", got)
	}
	a.endRelay()
	if got := told(); got != "clear" {
		t.Errorf("at the end: told %q", got)
	}
}

// While trex has no connection, it gets no events. Then it reads the status.
func TestRelayAfterReconnect(t *testing.T) {
	a, told := relayApp(t)
	at := func(d time.Duration) time.Time { return a.relay.since.Add(d) }
	read := func(records ...rexapi.StatusRecord) string {
		a.block("other").changed = map[string]bool{}
		a.applyStatus("other", records, true)
		return told()
	}
	if got := read(rexapi.StatusRecord{State: "done", UpdatedAt: at(-time.Second)}); got != "" {
		t.Errorf("for what was there before trex: told %q", got)
	}
	working := rexapi.StatusRecord{State: "working", UpdatedAt: at(1)}
	part := rexapi.StatusRecord{ID: "x", State: "blocked", UpdatedAt: at(2)}
	if got, want := read(working, part), "working id=s.1 title=main 2:agent\nblocked id=s.1/x title=main 2:agent"; got != want {
		t.Errorf("told %q, want %q", got, want)
	}
	done := rexapi.StatusRecord{State: "done", UpdatedAt: at(3)}
	if got, want := read(done), "clear id=s.1/x\ndone id=s.1 title=main 2:agent"; got != want {
		t.Errorf("told %q, want %q", got, want)
	}
	if got := read(done); got != "" {
		t.Errorf("the second time: told %q", got)
	}
	// Its pane closes without an event.
	a.view.Windows = a.view.Windows[:1]
	a.relaySweep()
	a.relayTick(time.Now().Add(closeWait))
	if got := told(); got != "clear id=s.1" {
		t.Errorf("after the pane went: told %q", got)
	}
}

// A prompt of the shell removes the work of a program, but not the error of a
// part. In the terminal, the removal of a record also removes those below it.
func TestRelayKeepsParts(t *testing.T) {
	a, told := relayApp(t)
	event := func(name, payload, want string) {
		t.Helper()
		statusEvent(a, "other", "program_status_"+name, payload)
		if got := told(); got != want {
			t.Errorf("%s: told %q, want %q", payload, got, want)
		}
	}
	event("changed", record("", "working", ""), "working id=s.1 title=main 2:agent")
	event("changed", record("build/test", "error", ""), "error id=s.1/build/test title=main 2:agent")
	event("removed", `{"ids":[""],"reason":"prompt"}`, "idle id=s.1 title=main 2:agent")
	event("changed", record("", "done", ""), "done id=s.1 title=main 2:agent")
	event("removed", `{"ids":[""],"reason":"prompt"}`, "idle id=s.1 title=main 2:agent")
	event("removed", `{"ids":["build/test"],"reason":"clear"}`, "clear id=s.1/build/test\nclear id=s.1")
	event("changed", record("", "working", ""), "working id=s.1 title=main 2:agent")
	event("changed", record("x", "working", ""), "working id=s.1/x title=main 2:agent")
	event("removed", `{"ids":["","x"],"reason":"prompt"}`, "clear id=s.1/x\nclear id=s.1")
}

// The answers about the terminal and the pane can come after a question.
func TestRelayStartsLate(t *testing.T) {
	a, told := relayApp(t)
	a.relay.placed = false
	now := time.Now().Add(time.Second).Format(time.RFC3339)
	statusEvent(a, "other", "program_status_changed", record("", "blocked", `,"updated_at":"`+now+`"`))
	statusEvent(a, "left", "program_status_changed", record("", "done", `,"updated_at":"2027-01-01T00:00:00Z"`))
	if got := told(); got != "" {
		t.Errorf("too early: told %q", got)
	}
	a.startRelay(func() { a.relay.placed = true })
	if got, want := told(), "clear\nblocked id=s.1 title=main 2:agent"; got != want {
		t.Errorf("told %q, want %q", got, want)
	}
}
