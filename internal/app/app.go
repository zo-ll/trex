// Package app is trex itself: the state, the main loop, and what the keys,
// the mouse and the server's events do. One goroutine, the loop in Run, owns
// the app; other goroutines hand it their results through channels.
package app

import (
	"context"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/pane"
	"github.com/zo-ll/trex/internal/rexapi"
)

// app is the state of a running trex.
type app struct {
	ctx          context.Context
	c            *rexapi.Control
	cmu          sync.Mutex // guards c, which reconnect replaces
	sock         string
	reconnCh     chan reconnResult
	reconnecting bool
	reconnWG     sync.WaitGroup // the reconnect goroutine, waited for on quit
	tt           *term.Terminal
	out          io.Writer
	sid          string
	ended        string   // the session that ended, while trex looks for another
	emptied      []string // sessions without a window, kept attached for an undo
	view         *rexapi.View

	panes     map[string]*pane.Pane
	opening   map[string]pendingOpen // streams being opened, by block
	workers   int                    // last stream worker ID handed out
	owned     map[string]bool
	snapFails map[string]int // by block, the snapshots in a row that failed
	snaps     *snapBudget    // the memory of the snapshots that workers collect
	snapStall time.Duration  // for tests: snapStall, if not 0
	// liveWorkers counts the stream workers that run, so that the end of trex
	// can free the snapshots that they leave in dataCh.
	liveWorkers atomic.Int64
	taking      map[string]bool      // the panes that takeBack took since the last view
	actedAt     time.Time            // when the user last did something that can change the window
	changedAt   time.Time            // when the user last did something that changes the view
	laidOut     string               // the window of the last relayout
	visited     map[string]time.Time // by window, when the user was last in it
	shown       string               // the active window of the last view
	visitsFile  string               // keeps visited between runs, or ""
	savedFile   string               // the saved sessions, or ""
	restores    sync.WaitGroup       // running restores, waited for on quit
	quitting    chan struct{}        // closed when the main loop ends
	dataCh      chan paneMsg
	viewCh      chan *rexapi.View
	laterCh     chan func() // the main loop part of work started with later
	fetchIn     bool
	fetchMore   bool
	sessions    map[string]*sessionState // by session ID
	order       []string                 // the session IDs, in the order of session.list
	reading     *openRead                // a read of the other sessions, or nil
	// notified holds the blocks whose program sent a notification that the user
	// did not see yet, and when. It is not part of the session, because a window
	// can move to another one.
	notified  map[string]time.Time
	drawnNews []news    // of the other sessions, as the status line shows it
	barSpots  []barSpot // where the status line takes a click
	bar       statusBar // the status line of the last frame
	// blockWindow holds the index of the window of each block of the view
	// blocksOf, which is a.view after a view comes. See windowOf.
	blockWindow map[string]int
	blocksOf    *rexapi.View

	layout []layout.Placed
	boxes  []layout.Box // frames of the floating layers in layout
	prev   *screen.Frame
	outBuf []byte // the output of the last frame, for the next one (see render)
	// restoring holds the panes that restore the history of their snapshot.
	restoring []string
	spare     *screen.Frame // an older frame, for blankFrame to use again
	dirty     bool
	drawn     time.Time // when the last frame was done
	urgent    bool      // the next frame does not wait for frameInterval
	typed     bool      // a key or paste went to the focused pane, with no output since
	// held maps each held mouse button to where its press went; its drag
	// and release go to the same place.
	held map[int]mouseDest
	// owed holds the release, as a block.event, of each program gesture
	// cut off by a control outage; it is sent once the connection is back.
	owed   map[owedKey]map[string]any
	copy   *copyMode // copy mode in the focused pane, or nil
	search search    // the search in copy mode
	modal  *modal    // an open picker, prompt or question, or nil
	// bindings is the keymap, in the order to try them; pending holds
	// the keys of an open key sequence.
	bindings      []rexapi.Binding
	pending       []input.Key
	modes         []activeMode           // the active key modes, the last one first
	modeInfo      map[string]rexapi.Mode // the modes of the keymap, by name
	keymaps       int                    // how many keymaps came, to know an old one
	keymapHash    string                 // of the config file the bindings came from
	keymapMsg     string                 // the keymap's last notice on the status line
	serverActions map[string]string      // that the bindings may name, with their titles
	msg           string
	quit          string

	// Tests replace these; by default they send on the control connection
	// and read the host terminal's size.
	sendHook func(method string, payload map[string]any)
	sizeHook func() term.Size
	// afterHook replaces the timer of after.
	afterHook func(d time.Duration, f func())

	stacks    map[string]*stack // the windows with the master and stack layout
	unfocused bool              // the host terminal does not have the focus
	passing   bool              // client.pass_keys: keys go to the pane, and the status line hides
	host      string            // the machine that trex runs on, if the user is remote
	// inPane: trex runs in a pane of its server, so the notifications of that
	// pane come from trex. See findInPane.
	inPane           bool
	closed           []*closedPane   // for an undo, the last one at the end
	question         *question       // of a config action, or nil
	running          map[string]int  // server actions that run now, by name
	moved            map[string]bool // those whose question saw another pane get the focus
	ranAt            time.Time       // when the user last ran a server action or answered its question
	typedAt          time.Time       // of the last key or paste outside a dialog
	lost             bool            // events are gone, and trex must read the state again
	refreshing       bool            // refresh waits for the view
	returning        bool            // a pane came back, and waits for a current view
	splitting        int             // panes of newPane that are not in the view yet
	manualSplits     map[string]int  // panes of splitPane with another layout not in the view yet, by window
	manualSplitLoose int             // panes of splitPane with another layout and no known window yet
	changing         int             // requests that change the view, without an answer
	changed          int64           // the highest revision in their answers
	steps            []paneStep      // they wait for a current view
	focuses          int             // requests that can change the focus
	// nextWindow is the active window after all requests so far, or "" if trex
	// does not know it yet.
	nextWindow string
	settled    int // how many of them the view has, if it was current then

	colors map[int]input.Color // of the host terminal, by index
	theme  map[string]any      // the same for set_theme, or nil
	themed map[string]bool     // the blocks that got the theme

	renderer *pane.Renderer
	idle     []string // panes with scrollback to compress
}

// control returns the current control connection. Stream goroutines call
// it, so it is safe to use off the main loop.
func (a *app) control() *rexapi.Control {
	a.cmu.Lock()
	defer a.cmu.Unlock()
	return a.c
}

// send sends a request for the current session, without waiting for its answer.
// The error tells only that it did not go out.
func (a *app) send(method string, payload map[string]any) error {
	payload["session_id"] = a.sid
	if changesWindow[method] {
		a.actedAt = time.Now()
	}
	if changesView[method] {
		a.changedAt = time.Now()
		// The window that is active already keeps its focus.
		id, _ := payload["window_id"].(string)
		same := method == "session.focus_window" && id != "" && id == a.nextWindow
		if !keepsFocus[method] && !same {
			a.focuses++
		}
		switch method {
		case "session.focus_window":
			a.nextWindow = id
		case "session.focus_next_window", "session.focus_previous_window":
			a.nextWindow = a.adjacentWindow(method == "session.focus_next_window")
		default:
			if changesWindow[method] {
				a.nextWindow = ""
			}
		}
	}
	if a.sendHook != nil {
		a.sendHook(method, payload)
		return nil
	}
	if changesView[method] {
		a.sendChange(method, payload)
		return nil
	}
	return a.c.Send(a.ctx, method, payload)
}

// adjacentWindow returns the window after or before the active window. With a
// pending change, the old window list can be stale, so it returns "" and the
// caller records the split as loose until the next view.
func (a *app) adjacentWindow(next bool) string {
	if !a.viewIsCurrent() || len(a.view.Windows) == 0 {
		return ""
	}
	cur := a.view.ActiveWindowID
	i := slices.IndexFunc(a.view.Windows, func(w rexapi.Window) bool { return w.WindowID == cur })
	if i < 0 {
		i = 0
	} else if next {
		i = (i + 1) % len(a.view.Windows)
	} else {
		i = (i - 1 + len(a.view.Windows)) % len(a.view.Windows)
	}
	return a.view.Windows[i].WindowID
}

func (a *app) hostSize() term.Size {
	if a.sizeHook != nil {
		return a.sizeHook()
	}
	return a.tt.Size()
}
