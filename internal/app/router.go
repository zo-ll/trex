package app

import (
	"encoding/json"

	"github.com/zo-ll/trex/internal/rexapi"
)

// The router gives each event of the server to the parts of trex that use it.
// Each route has a scope: the events of this client, of the session that trex
// shows, or of any session. A route of the shown session ignores the events of
// the other sessions, such as those of a session that trex leaves now. The
// scope of a route is a rule: a clipboard write of a session that the user
// does not see must not reach the host clipboard.

// scope tells which events a route gets.
type scope int

const (
	scopeClient scope = iota // events for this client, of no session
	scopeShown               // events of the session that trex shows
	scopeServer              // events of any session
	scopeOther               // events of the sessions that trex does not show
)

// event is a server event, and for a block event of a terminal, its
// contents.
type event struct {
	rexapi.Event
	block rexapi.BlockEvent
}

type route struct {
	scope  scope
	handle func(a *app, ev event)
}

// routes holds the routes by event type, and for a block event of a terminal,
// by "block_event:" and the name of the event.
var routes = map[string][]route{
	// Events that are gone: trex dropped them, or they were too large to send.
	rexapi.EventsLost: {{scopeClient, func(a *app, _ event) { a.lost = true }}},
	"event_dropped":   {{scopeClient, func(a *app, _ event) { a.lost = true }}},

	"keymap_changed":           {{scopeClient, func(a *app, ev event) { a.keymapChanged(ev.Payload) }}},
	"client_perform_requested": {{scopeClient, func(a *app, ev event) { a.performRequested(ev.Payload) }}},
	"client_prompt_requested":  {{scopeClient, func(a *app, ev event) { a.promptRequested(ev.Payload) }}},
	"client_prompt_ended":      {{scopeClient, func(a *app, ev event) { a.promptEnded(ev.Payload) }}},
	"session_view_changed":     {{scopeServer, (*app).viewChanged}},
	"session_destroyed":        {{scopeServer, (*app).sessionDestroyed}},
	"session_created":          {{scopeClient, (*app).sessionCreated}},
	"block_closed":             {{scopeShown, (*app).blockClosed}, {scopeOther, (*app).forgetBlock}},

	"block_event:clipboard_written":      {{scopeShown, func(a *app, ev event) { a.clipboardWritten(ev.block) }}},
	"block_event:bell":                   {{scopeShown, statusRoute}},
	"block_event:desktop_notification":   {{scopeShown, statusRoute}, {scopeOther, otherStatusRoute}},
	"block_event:process_changed":        {{scopeShown, statusRoute}},
	"block_event:program_status_changed": {{scopeShown, statusRoute}, {scopeOther, otherStatusRoute}},
	"block_event:program_status_removed": {{scopeShown, statusRoute}, {scopeOther, otherStatusRoute}},
}

func statusRoute(a *app, ev event)      { a.handleStatusEvent(ev.block) }
func otherStatusRoute(a *app, ev event) { a.handleOtherStatus(ev.SessionID, ev.block) }

// routed returns an event with its contents, and its routes. Block events of
// other creators than the terminal have no routes. It decodes a block event
// only if the filter did not, and keeps what it decoded in e.
func routed(e *rexapi.Event) (event, []route) {
	key := e.Type
	if e.Type == "block_event" {
		if !e.Decoded {
			if json.Unmarshal(e.Payload, &e.Block) != nil {
				e.Block = rexapi.BlockEvent{}
				return event{Event: *e}, nil
			}
			e.Decoded = true
		}
		if e.Block.Creator != rexapi.TerminalCreator {
			return event{Event: *e}, nil
		}
		key += ":" + e.Block.Name
	}
	return event{Event: *e, block: e.Block}, routes[key]
}

// hasRoutes reports whether trex uses an event. The control connection drops
// the other events before its buffer. A block event that it keeps carries
// its decoded contents to handleEvent.
func hasRoutes(e *rexapi.Event) bool {
	_, rs := routed(e)
	return len(rs) > 0
}

// handleEvent gives an event of the server to its routes. The status of
// another session changes the news of that session alone: when that stays the
// same, so does the status line, and the other sessions need no new look.
// When it changes, the line must change, and the next frame reads the news
// of all sessions once, also after many such events.
func (a *app) handleEvent(e rexapi.Event) {
	ev, rs := routed(&e)
	other := e.Type == "block_event" && e.SessionID != "" && e.SessionID != a.sid
	var before news
	if other {
		before = a.sessionNews(e.SessionID)
	}
	for _, r := range rs {
		switch {
		case r.scope == scopeShown && e.SessionID != a.sid:
		case r.scope == scopeOther && (e.SessionID == "" || e.SessionID == a.sid):
		default:
			r.handle(a, ev)
		}
	}
	switch {
	case !other:
		a.checkNews() // the event can change the news of more than one session
	case a.sessionNews(e.SessionID) != before:
		a.dirty = true
	}
}

// viewChanged notes the newest revision of a session's view, also for a
// session that trex enters now, and reads the view of the shown session again.
func (a *app) viewChanged(ev event) {
	var p struct {
		Revision int64 `json:"revision"`
	}
	if ev.SessionID == "" || json.Unmarshal(ev.Payload, &p) != nil {
		return
	}
	s := a.session(ev.SessionID)
	s.revision = max(s.revision, p.Revision)
	if ev.SessionID == a.sid && !a.fetchIn && a.viewIsOld() {
		a.fetchView() // else gotView compares the revisions
	}
	if ev.SessionID != a.sid {
		a.refreshOthers() // news can be in a new window, and go with one
	}
}

// sessionDestroyed forgets a session that ended. If trex shows it, trex goes
// to another one. The server can name the session in the event or in its
// payload.
func (a *app) sessionDestroyed(ev event) {
	var p struct {
		SessionID string `json:"session_id"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	ended := false
	for _, sid := range []string{p.SessionID, ev.SessionID} {
		if sid != "" {
			ended = ended || sid == a.sid
			if s := a.sessions[sid]; s != nil {
				for id := range s.blocks {
					a.relayClosed(id)
				}
			}
			delete(a.sessions, sid)
			if a.reading != nil {
				a.reading.gone[sid] = true
			}
		}
	}
	if ended {
		a.sessionEnded("session closed")
	}
}

// sessionCreated notes a new session. It has no program status yet, so trex
// knows all of it, and each status that comes is news.
func (a *app) sessionCreated(ev event) {
	var p struct {
		Session struct {
			ID string `json:"session_id"`
		} `json:"session"`
	}
	if json.Unmarshal(ev.Payload, &p) != nil || p.Session.ID == "" {
		return
	}
	a.session(p.Session.ID).loaded = true
	if a.reading != nil {
		a.reading.seen[p.Session.ID] = true
	}
	if a.relays() {
		a.refreshOthers() // a report names the session and the window
	}
}

func (a *app) blockClosed(ev event) {
	var p struct {
		BlockID string `json:"block_id"`
	}
	if json.Unmarshal(ev.Payload, &p) == nil {
		a.forgetMouseFor(p.BlockID)
		a.relayClosed(p.BlockID)
	}
}

// forgetBlock forgets a block that closed in a session that trex does not
// show. For the shown session, trackView forgets the blocks that leave the
// view.
func (a *app) forgetBlock(ev event) {
	var p struct {
		BlockID string `json:"block_id"`
	}
	if json.Unmarshal(ev.Payload, &p) != nil {
		return
	}
	a.relayClosed(p.BlockID)
	if s := a.sessions[ev.SessionID]; s != nil {
		delete(s.blocks, p.BlockID)
	}
}
