package main

import (
	"context"
	"io"
	"sync"

	"github.com/zo-ll/tide"
	"github.com/zo-ll/trex/rexapi"
	"go.mitchellh.com/libghostty"
)

type app struct {
	ctx          context.Context
	c            *rexapi.Control
	cmu          sync.Mutex // guards c, which reconnect replaces
	sock         string
	reconnCh     chan reconnResult
	reconnecting bool
	reconnWG     sync.WaitGroup // the reconnect goroutine, waited for on quit
	tt           *tide.Terminal
	out          io.Writer
	sid          string
	ended        string // the session that ended, while trex looks for another
	view         *rexapi.View

	panes     map[string]*pane
	opening   map[string]pendingOpen // streams being opened, by block
	workers   int                    // last stream worker ID handed out
	owned     map[string]bool
	blocks    map[string]*blockInfo // status line state of the blocks in view
	marks     map[string]winMarks   // by window, for windows not shown
	dataCh    chan paneMsg
	viewCh    chan *rexapi.View
	laterCh   chan func() // the main loop part of work started with later
	fetchIn   bool
	fetchMore bool

	layout []placed
	boxes  []box // frames of the floating layers in layout
	prev   *tide.Frame
	dirty  bool
	// held maps each held mouse button to where its press went; its drag
	// and release go to the same place.
	held map[int]mouseDest
	// owed holds the release, as a block.event, of each program gesture
	// cut off by a control outage; it is sent once the connection is back.
	owed  map[owedKey]map[string]any
	copy  *copyMode // copy mode in the focused pane, or nil
	modal *modal    // an open picker, prompt or question, or nil
	// bindings is the keymap, in the order to try them; pending holds
	// the keys of an open key sequence.
	bindings      []rexapi.Binding
	pending       []tide.Key
	keymapHash    string          // of the config file the bindings came from
	keymapMsg     string          // the keymap's last notice on the status line
	serverActions map[string]bool // that the bindings may name
	msg           string
	quit          string

	// Tests replace these; by default they send on the control connection
	// and read the host terminal's size.
	sendHook func(method string, payload map[string]any)
	sizeHook func() tide.Size

	ri *libghostty.RenderStateRowIterator
	rc *libghostty.RenderStateRowCells
}

// control returns the current control connection. Stream goroutines call
// it, so it is safe to use off the main loop.
func (a *app) control() *rexapi.Control {
	a.cmu.Lock()
	defer a.cmu.Unlock()
	return a.c
}

func (a *app) send(method string, payload map[string]any) {
	payload["session_id"] = a.sid
	if a.sendHook != nil {
		a.sendHook(method, payload)
		return
	}
	a.c.Send(a.ctx, method, payload)
}

func (a *app) hostSize() tide.Size {
	if a.sizeHook != nil {
		return a.sizeHook()
	}
	return a.tt.Size()
}
