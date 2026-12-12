package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/pane"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// Run shows session label of the server at sock until the user detaches or
// the last session ends. An empty label means the first session.
func Run(sock, label string) error {
	if !term.IsTerminal(os.Stdin) {
		return fmt.Errorf("stdin is not a terminal")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c, err := session.Dial(ctx, sock, "", true)
	if err != nil {
		return err
	}
	c.SetFilter(hasRoutes)
	var a *app
	defer func() {
		// Close the connection in use at the end, which a reconnect may
		// have replaced, so the server ends this client at once.
		if a != nil {
			c = a.control()
		}
		c.Close()
	}()

	sid, err := session.Pick(ctx, c, label)
	if err != nil {
		return err
	}
	view, err := session.Attach(ctx, c, sid)
	if err != nil {
		return fmt.Errorf("attach: %w", err)
	}
	// trex holds a model of all sessions. Without it, trex still shows its
	// session, so an error does not count.
	_ = session.WatchAll(ctx, c)

	tt, err := term.Open(os.Stdin, os.Stdout)
	if err != nil {
		return err
	}
	if err := tt.EnterRaw(); err != nil {
		return err
	}
	tt.EnterAltScreen()
	tt.EnableMouseDrag()
	tt.EnableKittyKeys(term.KittyDisambiguate)
	tt.EnableThemeReports()
	tt.EnableFocusReports()
	defer func() {
		io.WriteString(os.Stdout, "\x1b[0 q\x1b[0m")
		term.ShowCursor(os.Stdout)
		tt.Close()
	}()

	a = &app{
		ctx: ctx, c: c, tt: tt, out: os.Stdout, sid: sid, sock: sock,
		reconnCh: make(chan reconnResult),
		panes:    map[string]*pane.Pane{},
		opening:  map[string]pendingOpen{},
		owned:    map[string]bool{},
		sessions: map[string]*sessionState{},
		stacks:   map[string]*stack{},
		colors:   map[int]input.Color{},
		themed:   map[string]bool{},
		dataCh:   make(chan paneMsg, 256),
		snaps:    newSnapBudget(snapBudgetBytes),
		viewCh:   make(chan *rexapi.View, 4),
		laterCh:  make(chan func()),
		quitting: make(chan struct{}),
	}
	a.host = remoteHost()
	a.notifyOthers = os.Getenv("TREX_NOTIFY_OTHER_SESSIONS") != "0"
	a.visitsFile = statePath("visits.json")
	a.savedFile = statePath("sessions.json")
	a.visited = loadVisits(a.visitsFile)
	if a.renderer, err = pane.NewRenderer(); err != nil {
		return err
	}
	defer a.renderer.Close()
	defer func() {
		// Close the pane streams together: each close may wait up to a
		// second for the server. The terminal is restored by now.
		var wg sync.WaitGroup
		for _, p := range a.panes {
			if stop := p.Cancel; stop != nil {
				p.Cancel = nil
				wg.Add(1)
				go func() { defer wg.Done(); stop() }()
			}
		}
		wg.Wait()
		for _, p := range a.panes {
			p.Close() // frees the libghostty state
		}
		a.releaseQueued(time.Second) // ctx ended: the workers stop
	}()

	resize := make(chan struct{}, 1)
	defer tt.WatchResize(func() {
		select {
		case resize <- struct{}{}:
		default:
		}
	})()

	in := input.NewInput(os.Stdin)
	events := in.Events()

	a.actedAt = time.Now()
	a.applyView(view)
	a.tellFocus()
	a.loadKeymap()
	a.readOthers(func() {}) // for the notifications of other sessions
	a.findInPane()
	term.QueryColors(a.out)
	noColors := time.After(colorWait)
	frameTimer := time.NewTimer(time.Hour)
	defer frameTimer.Stop()
	var frameDue <-chan time.Time // frameTimer's channel while a frame waits, or nil
	slowTick := time.NewTicker(500 * time.Millisecond)
	defer slowTick.Stop()

	for a.quit == "" {
		if a.dirty {
			if wait := a.frameWait(time.Now()); wait <= 0 {
				a.render()
			} else if frameDue == nil {
				frameTimer.Reset(wait)
				frameDue = frameTimer.C
			}
		}
		select {
		case ev, ok := <-events:
			if !ok {
				a.quit = "input closed"
				break
			}
			a.handleInput(ev)
		case m := <-a.dataCh:
			a.handlePane(m)
		case v := <-a.viewCh:
			a.gotView(v)
		case ev := <-a.c.Events:
			a.handleEvent(ev)
		case then := <-a.laterCh:
			then()
		case <-a.connDone():
			a.startReconnect()
		case res := <-a.reconnCh:
			a.finishReconnect(res)
		case <-resize:
			a.relayout()
		case <-slowTick.C:
			if a.viewIsOld() && !a.fetchIn && !a.reconnecting {
				a.fetchView() // the last read failed
			}
			a.findIdle()
		case <-a.restoreWork():
			a.restoreStep()
		case <-a.searchWork():
			a.searchTurn(events)
		case <-a.idleWork():
			a.idleStep()
		case <-noColors:
			a.noHostColors()
		case <-frameDue: // the top of the loop draws
			frameDue = nil
		}
	}
	a.saveVisits()
	// Give the terminal back first: the network cleanup below can wait
	// for the server, and the user should not sit in raw mode meanwhile.
	if a.quit != "input closed" {
		a.endReports(events)
	}
	io.WriteString(os.Stdout, "\x1b[0 q\x1b[0m")
	term.ShowCursor(os.Stdout)
	tt.Close()
	fmt.Fprintf(os.Stderr, "[%s]\n", a.quit)

	// Programs may still run after trex quits, for example when detaching
	// the last pane closed the last window. Give them their releases.
	if !a.reconnecting {
		a.releaseAll()
	}

	close(a.quitting)
	a.restores.Wait() // they need the connection

	cancel() // stop a running reconnect before the deferred closes
	// Wait for it: a dial that succeeded meanwhile closes its connection
	// with a close frame, so the server ends that client at once.
	a.reconnWG.Wait()
	return nil
}

// endReports stops the reports of the host terminal and drops those that are on
// the way. The shell would show them as text after trex ends.
func (a *app) endReports(events <-chan input.Event) {
	a.tt.DisableMouse()
	a.tt.DisableFocusReports()
	a.tt.DisableThemeReports()
	// Each terminal tells the position of its cursor, and answers in order: after
	// that, no report comes. In row 1 and column 16 the answer is ESC [ 1 ; 16 R,
	// which tide reads as F3 with four modifiers. No user presses that by chance.
	io.WriteString(a.out, "\x1b[1;16H\x1b[6n")
	position := input.Key{Name: "f3", Mods: input.ModShift | input.ModAlt | input.ModCtrl | input.ModSuper}
	end := time.After(2 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok || ev.Kind == input.EventKey && ev.Key == position {
				return
			}
		case <-end:
			return
		}
	}
}

// searchTurn runs the next part of a search, but a key that waits goes
// first, unless the last turn took one: keys and parts take turns. A key
// waits for no more than one part, and a search goes on while keys come all
// the time.
func (a *app) searchTurn(events <-chan input.Event) {
	if !a.search.keyed {
		select {
		case ev, ok := <-events:
			if !ok {
				a.quit = "input closed"
				return
			}
			a.handleInput(ev)
			a.search.keyed = true
			return
		default:
		}
	}
	a.search.keyed = false
	a.scanStep()
}
