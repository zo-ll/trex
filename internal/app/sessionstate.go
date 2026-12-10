package app

import "github.com/zo-ll/trex/internal/rexapi"

// sessionState is what trex knows about one session of the server, apart from
// its view: the view of the shown session is in app.view.
type sessionState struct {
	// revision is the newest revision of the view that the server told of.
	revision int64
	// blocks holds the status line state of the blocks in view.
	blocks map[string]*blockInfo
	// marks holds the marks of the windows that are not shown, by window.
	marks map[string]winMarks
	// view is the last view that trex read of a session that it does not
	// show, or nil. It is old if revision is newer.
	view *rexapi.View
	// loaded: trex read the status of all blocks of the session, and events
	// keep it current.
	loaded bool
}

func newSessionState() *sessionState {
	return &sessionState{blocks: map[string]*blockInfo{}, marks: map[string]winMarks{}}
}

// session returns the state of session sid, and makes it if it is new.
func (a *app) session(sid string) *sessionState {
	if a.sessions == nil {
		a.sessions = map[string]*sessionState{}
	}
	s := a.sessions[sid]
	if s == nil {
		s = newSessionState()
		a.sessions[sid] = s
	}
	return s
}

// shownState returns the state of the session that trex shows.
func (a *app) shownState() *sessionState { return a.session(a.sid) }

// leftSession changes the state of a session that trex leaves into the state
// of a session that it does not show. Its last view and the program status of
// its blocks stay, because the events of all sessions come. trex reads the
// status again when it comes back, because events could have been lost. A read
// that is open now ends with no effect. The marks go: only the shown session
// has them.
func (a *app) leftSession(sid string) {
	if s := a.sessions[sid]; s != nil {
		for _, b := range s.blocks {
			b.inView, b.changed = false, nil
		}
		s.marks = map[string]winMarks{}
		s.view, s.loaded = a.view, a.view != nil
	}
}
