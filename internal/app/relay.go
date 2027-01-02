package app

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/rexapi"
)

// trex passes the program status of the panes in all sessions on to its own
// terminal (OSC 7501), if that takes such reports. The terminal decides how to
// show it: one on a phone can notify the user, who does not look at it all the
// time. trex only reports what is new since its start, and also the status of a
// pane that is in sight, because it cannot know if the user looks at the terminal.

// relay is what trex told its terminal.
type relay struct {
	// takes: the terminal answered that it takes status reports. placed: trex
	// knows whether it runs in a pane of its server (inPane).
	takes, placed bool
	since         time.Time // the time when both were known
	// servers holds the marks of the servers that trex had, the newest one last:
	// the start of their instance ID. See fromHere.
	servers []string
	last    int // the last number in an ID
	blocks  map[string]*relayBlock
	closing map[string]time.Time // the blocks that left a session, see relayTick
}

// relayBlock is what the terminal knows about a block. The IDs of its records in
// the terminal start with id.
type relayBlock struct {
	id   string
	sent map[string]relayed // by the ID that the program gave
	// ended is the end that the main program reported and then removed itself. Pi
	// does so while an editor has the screen, and then reports the same again.
	ended relayed
}

// relayed is a report to the terminal, with the time and the process of the
// record that it is about.
type relayed struct {
	term.Status
	at  time.Time
	pid int
}

// closeWait is how long a block can be in no session while it moves to another.
const closeWait = 2 * time.Second

// relays reports whether trex passes the status on. In a pane of its server, its
// reports come back as the status of that pane.
func (a *app) relays() bool { return a.relay.takes && a.relay.placed && !a.inPane }

// startRelay runs when trex learns something that relays depends on. Records that
// another program left in the terminal are old now.
func (a *app) startRelay(learn func()) {
	before := a.relays()
	learn()
	if a.relays() && !before {
		a.relay.since = time.Now()
		a.endRelay()
	}
}

// endRelay removes all records from the terminal.
func (a *app) endRelay() {
	a.tell(term.Status{State: "clear"})
	a.relay.blocks, a.relay.closing = nil, nil
}

func (a *app) tell(s term.Status) {
	if a.relays() {
		_ = term.ReportStatus(a.out, s)
	}
}

// fromHere reports whether record rid came from a trex that shows this server, as
// one that runs in a pane over ssh. trex gets the status from the server itself.
// To pass it on again would go round without end.
func (l *relay) fromHere(rid string) bool {
	return slices.ContainsFunc(strings.Split(rid, "/"), func(part string) bool {
		server, _, ok := strings.Cut(part, ".")
		return ok && slices.Contains(l.servers, server)
	})
}

// newID makes an ID for the terminal that no other record has. It starts with the
// mark of the server.
func (l *relay) newID() string {
	l.last++
	server := "trex"
	if n := len(l.servers); n > 0 {
		server = l.servers[n-1]
	}
	return server + "." + strconv.Itoa(l.last)
}

// relayStatus passes on record r of block id in session sid, if it is new.
func (a *app) relayStatus(sid, id string, r rexapi.StatusRecord) {
	l := &a.relay
	if !a.relays() || l.fromHere(r.ID) {
		return
	}
	delete(l.closing, id)
	b := l.blocks[id]
	if b == nil {
		b = &relayBlock{id: l.newID(), sent: map[string]relayed{}}
		if l.blocks == nil {
			l.blocks = map[string]*relayBlock{}
		}
		l.blocks[id] = b
	}
	old, known := b.sent[r.ID]
	if known && !r.UpdatedAt.IsZero() && !r.UpdatedAt.After(old.at) {
		return
	}
	s := relayed{term.Status{State: r.State, App: r.App, Title: a.placeOf(sid, id, r.App)}, r.UpdatedAt, r.Owner.PID}
	// OpenCode is idle after its work, and reports done only as an experiment.
	// Another agent can be idle because the user stopped it.
	if r.App == "opencode" && r.ID == "" && old.State == "working" && r.State == "idle" {
		s.State = "done"
	}
	// The text and the progress of a program that works can change many times each
	// second. That is too much for a phone, so the terminal does not get them.
	if s.State != "working" {
		s.Msg = relayText(r)
	}
	if _, ok := kinds[r.Kind]; ok && s.State == "blocked" {
		s.Kind = r.Kind
	}
	if r.ID == "" {
		if e := b.ended; e.State != "" && e.sameAs(s) {
			return
		}
		b.ended = relayed{}
	}
	s.ID = old.ID
	if !known {
		s.ID = b.id
		if r.ID != "" {
			s.ID += "/" + r.ID
			if !term.ValidStatusID(s.ID) { // too deep or too long
				l.last++
				s.ID = fmt.Sprintf("%s/%d", b.id, l.last)
			}
		}
	}
	b.sent[r.ID] = s
	switch {
	case !known:
	case old.pid != s.pid && old.State == s.State:
		a.tell(term.Status{ID: s.ID, State: "clear"}) // another program: its status is news
	case old.Status == s.Status && s.State != "done" && s.State != "error":
		return
	}
	a.tell(s.Status)
}

// sameAs reports whether s is the same report of the same process.
func (r relayed) sameAs(s relayed) bool {
	return r.pid == s.pid && r.State == s.State && r.App == s.App && r.Msg == s.Msg
}

func relayText(r rexapi.StatusRecord) string {
	if s := plain(r.Msg, 300); s != "" {
		return s
	}
	return plain(r.Title, 300)
}

// relayBlockRead compares what trex read of block id with what the terminal knows,
// after events that trex did not get.
func (a *app) relayBlockRead(sid, id string, states map[string]rexapi.StatusRecord) {
	if b := a.relay.blocks[id]; b != nil {
		for _, rid := range slices.Sorted(maps.Keys(b.sent)) {
			if _, ok := states[rid]; !ok {
				a.clearRecord(b, rid)
			}
		}
	}
	for _, rid := range slices.Sorted(maps.Keys(states)) {
		if r := states[rid]; r.UpdatedAt.After(a.relay.since) {
			a.relayStatus(sid, id, r)
		}
	}
}

// relayRemoved passes on that records of block id of session sid go. states has
// the records before that.
func (a *app) relayRemoved(sid, id string, states map[string]rexapi.StatusRecord, s rexapi.StatusRemoved) {
	b := a.relay.blocks[id]
	if b == nil {
		return
	}
	for _, rid := range s.IDs {
		if rid == "" && s.Reason == "clear" {
			if old := b.sent[""]; old.State == "done" || old.State == "error" {
				b.ended = old
			}
		}
		a.clearRecord(b, rid)
	}
	if s.Reason != "clear" || slices.Contains(s.IDs, "") || states[""].State != "working" {
		return
	}
	// If a conversation of OpenCode ends while another one works, OpenCode only
	// removes its record. The end of the last one is that of the main program.
	works := func(rid string) bool {
		return rid != "" && states[rid].App == "opencode" && states[rid].State == "working"
	}
	others := slices.ContainsFunc(slices.Collect(maps.Keys(states)), func(rid string) bool {
		return works(rid) && !slices.Contains(s.IDs, rid)
	})
	for _, rid := range s.IDs {
		if others && works(rid) {
			r := states[rid]
			end := term.Status{ID: a.relay.newID(), State: "done", App: r.App, Title: a.placeOf(sid, id, r.App), Msg: relayText(r)}
			a.tell(end)
			a.tell(term.Status{ID: end.ID, State: "clear"}) // its conversation has no record
		}
	}
}

func (a *app) clearRecord(b *relayBlock, rid string) {
	if s, ok := b.sent[rid]; ok {
		delete(b.sent, rid)
		a.tell(term.Status{ID: s.ID, State: "clear"})
	}
}

// relayClosed notes that block id left a session. It can be on its way to another.
func (a *app) relayClosed(id string) {
	if a.relay.blocks[id] == nil {
		return
	}
	if a.relay.closing == nil {
		a.relay.closing = map[string]time.Time{}
	}
	a.relay.closing[id] = time.Now()
}

// relayTick removes the records of the blocks that closed.
func (a *app) relayTick(now time.Time) {
	for id, at := range a.relay.closing {
		if now.Sub(at) < closeWait {
			continue
		}
		if b := a.relay.blocks[id]; b != nil && len(b.sent) > 0 {
			a.tell(term.Status{ID: b.id, State: "clear"}) // and those below it
		}
		delete(a.relay.blocks, id)
		delete(a.relay.closing, id)
	}
}

// relaySweep looks for blocks that closed without an event, after trex read all
// sessions.
func (a *app) relaySweep() {
	there := map[string]bool{}
	look := func(v *rexapi.View) {
		if v == nil {
			return
		}
		for i := range v.Windows {
			for id := range v.Windows[i].EachBlock() {
				there[id] = true
			}
		}
	}
	look(a.view)
	for sid, s := range a.sessions {
		if sid != a.sid {
			look(s.view)
		}
	}
	for id := range a.relay.blocks {
		if _, closing := a.relay.closing[id]; !there[id] && !closing {
			a.relayClosed(id)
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
