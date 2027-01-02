package app

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/rexapi"
)

// trex passes the program status of the panes in all sessions on to its own
// terminal (OSC 7501), if that takes such reports. The terminal decides how to
// show it: one on a phone can notify the user, who does not look at it all the
// time. trex only reports changes, and also those of a pane that is in sight,
// because it cannot know if the user looks at the terminal.

// relay is what trex told its terminal.
type relay struct {
	// takes: the terminal answered that it takes status reports. placed: trex
	// knows whether it runs in a pane of its server (inPane).
	takes, placed bool
	// numbers holds a number for each block: its records have that as the start of
	// their ID. last is the highest one.
	numbers map[string]int
	last    int
	sent    map[string]map[string]term.Status // by block and the ID of its record
}

// relays reports whether trex passes the status on. In a pane of its server, its
// reports come back as the status of that pane. Two trex in two panes would then
// pass on the reports of each other, again and again.
func (a *app) relays() bool { return a.relay.takes && a.relay.placed && !a.inPane }

// startRelay runs when trex learns something that relays depends on. Records that
// another program left in the terminal are old now.
func (a *app) startRelay(learn func()) {
	before := a.relays()
	learn()
	if a.relays() && !before {
		a.endRelay()
	}
}

// endRelay removes all records from the terminal.
func (a *app) endRelay() {
	if a.relays() {
		_ = term.ReportStatus(a.out, term.Status{State: "clear"})
	}
	a.relay.numbers, a.relay.sent = nil, nil
}

// relayStatus passes on a new status of a program in block id of session sid. old
// is the state before, or "".
func (a *app) relayStatus(sid, id, old string, r rexapi.StatusRecord) {
	if !a.relays() {
		return
	}
	s := term.Status{State: r.State, App: r.App, Title: a.placeOf(sid, id, r.App)}
	// OpenCode is idle after its work, and reports done only as an experiment.
	// Another agent can be idle because the user stopped it.
	if r.App == "opencode" && r.ID == "" && old == "working" && r.State == "idle" {
		s.State = "done"
	}
	// The text and the progress of a program that works can change many times each
	// second. That is too much for a phone, so the terminal does not get them.
	if s.State != "working" {
		s.Msg = plain(r.Msg, 300)
		if s.Msg == "" {
			s.Msg = plain(r.Title, 300)
		}
	}
	if _, known := kinds[r.Kind]; known && s.State == "blocked" {
		s.Kind = r.Kind
	}
	a.report(id, r.ID, s)
}

// report tells the terminal the status of record rid of block id, if it is new.
func (a *app) report(id, rid string, s term.Status) {
	l := &a.relay
	if l.sent[id][rid] == s {
		return
	}
	if l.sent == nil {
		l.numbers, l.sent = map[string]int{}, map[string]map[string]term.Status{}
	}
	if l.sent[id] == nil {
		l.last++
		l.numbers[id], l.sent[id] = l.last, map[string]term.Status{}
	}
	l.sent[id][rid] = s
	s.ID = l.id(id, rid)
	_ = term.ReportStatus(a.out, s)
}

// id is the ID in the terminal of record rid of block id.
func (l *relay) id(id, rid string) string {
	n := strconv.Itoa(l.numbers[id])
	if rid == "" {
		return n
	}
	return n + "/" + rid
}

// relayRemoved passes on that records of block id went. The end of the main
// program stays if the program removed it itself: Pi does so while an editor has
// the screen, and then reports the same end again, which is no news.
func (a *app) relayRemoved(id string, s rexapi.StatusRemoved) {
	for _, rid := range s.IDs {
		old, ok := a.relay.sent[id][rid]
		if !ok || rid == "" && s.Reason == "clear" && (old.State == "done" || old.State == "error") {
			continue
		}
		a.clearRecord(id, rid)
	}
}

func (a *app) clearRecord(id, rid string) {
	delete(a.relay.sent[id], rid)
	if a.relays() {
		_ = term.ReportStatus(a.out, term.Status{ID: a.relay.id(id, rid), State: "clear"})
	}
}

// relayClosed removes the records of block id, which closed.
func (a *app) relayClosed(id string) {
	if _, ok := a.relay.sent[id]; ok {
		a.clearRecord(id, "") // and those below it
		delete(a.relay.sent, id)
		delete(a.relay.numbers, id)
	}
}

// relayLost removes the records of work that can have ended while trex did not
// get the events.
func (a *app) relayLost() {
	for id, records := range a.relay.sent {
		for rid, s := range records {
			if s.State == "working" || s.State == "blocked" {
				a.clearRecord(id, rid)
			}
		}
	}
}

// placeOf names the place of block id of session sid: the session, the number
// of the window and its name, such as "main 2:claude". Without a view that has
// the block, as in a new session, it is less. A window without a name of its own
// gets that of program, because the focused pane can have another one.
func (a *app) placeOf(sid, id, program string) string {
	v, name := a.view, a.windowName
	if sid != a.sid {
		s := a.session(sid)
		v, name = s.view, s.windowName
	}
	if v == nil {
		if program != "" {
			return plain(program, 40)
		}
		return "a program"
	}
	label := plain(v.Label, 40)
	for i := range v.Windows {
		if w := &v.Windows[i]; slices.Contains(w.Blocks(), id) {
			n := name(w)
			if w.AutoNamed() && (program != "" || n == w.Label) {
				n = program
			}
			place := fmt.Sprintf("%s %d", label, i+1)
			if n != "" {
				place += ":" + plain(n, 40)
			}
			return place
		}
	}
	return label
}
