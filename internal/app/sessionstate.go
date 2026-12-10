package app

// sessionState is what trex knows about one session of the server, apart from
// its view: the view of the shown session is in app.view.
type sessionState struct {
	// revision is the newest revision of the view that the server told of.
	revision int64
	// blocks holds the status line state of the blocks in view.
	blocks map[string]*blockInfo
	// marks holds the marks of the windows that are not shown, by window.
	marks map[string]winMarks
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

// leftSession forgets the blocks and marks of a session that trex leaves. Its
// events do not come any more, so they would be old when trex comes back. The
// revision stays: a view is not newer than it.
func (a *app) leftSession(sid string) {
	if s := a.sessions[sid]; s != nil {
		s.blocks, s.marks = map[string]*blockInfo{}, map[string]winMarks{}
	}
}
