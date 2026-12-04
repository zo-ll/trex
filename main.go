// trex is a terminal (TUI) client for a Rex server: it shows a Rex session's
// windows and panes inside another terminal, like tmux attach.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/zo-ll/tide"
	"github.com/zo-ll/trex/rexapi"
	"go.mitchellh.com/libghostty"
)

const version = "0.0.1-spike"

const shellFlavor = "com.superlogical.terminal.shell"

// newBlock is the layout node for a new shell. DOTFILES_NO_AUTO_TMUX stops
// the user's bashrc from attaching the new shell to tmux.
func newBlock() map[string]any {
	return map[string]any{"block": map[string]any{
		"flavor":  shellFlavor,
		"options": map[string]any{"env": map[string]any{"DOTFILES_NO_AUTO_TMUX": "1"}},
	}}
}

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
	view         *rexapi.View

	panes     map[string]*pane
	opening   map[string]pendingOpen // streams being opened, by block
	workers   int                    // last stream worker ID handed out
	owned     map[string]bool
	dataCh    chan paneMsg
	viewCh    chan *rexapi.View
	fetchIn   bool
	fetchMore bool

	layout []placed
	prev   *tide.Frame
	dirty  bool
	// held maps each held mouse button to where its press went; its drag
	// and release go to the same place.
	held map[int]mouseDest
	// owed holds program gestures cut off by a control outage; each gets a
	// release once the connection is back.
	owed  map[owedKey]mouseDest
	table string // key table after the prefix: "", "prefix", "p", "w", "d"
	msg   string
	quit  string

	// Tests replace these; by default they send on the control connection
	// and read the host terminal's size.
	sendHook func(method string, payload map[string]any)
	sizeHook func() tide.Size

	ri *libghostty.RenderStateRowIterator
	rc *libghostty.RenderStateRowCells
}

func main() {
	sock := flag.String("S", rexapi.DefaultSocket(), "Rex server socket")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: trex [-S socket] [session-label]\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := run(*sock, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "trex:", err)
		os.Exit(1)
	}
}

func run(sock, label string) error {
	if !tide.IsTerminal(os.Stdin) {
		return fmt.Errorf("stdin is not a terminal")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c, err := dial(ctx, sock, "", true)
	if err != nil {
		return err
	}
	var a *app
	defer func() {
		// Close the connection in use at the end, which a reconnect may
		// have replaced, so the server ends this client at once.
		if a != nil {
			c = a.control()
		}
		c.Close()
	}()

	sid, err := pickSession(ctx, c, label)
	if err != nil {
		return err
	}
	var att struct {
		View rexapi.View `json:"view"`
	}
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, &att); err != nil {
		return fmt.Errorf("attach: %w", err)
	}

	tt, err := tide.Open(os.Stdin, os.Stdout)
	if err != nil {
		return err
	}
	if err := tt.EnterRaw(); err != nil {
		return err
	}
	tt.EnterAltScreen()
	tt.EnableMouseDrag()
	tt.EnableKittyKeys(tide.KittyDisambiguate)
	defer func() {
		io.WriteString(os.Stdout, "\x1b[0 q\x1b[0m")
		tide.ShowCursor(os.Stdout)
		tt.Close()
	}()

	a = &app{
		ctx: ctx, c: c, tt: tt, out: os.Stdout, sid: sid, sock: sock,
		reconnCh: make(chan reconnResult),
		panes:    map[string]*pane{},
		opening:  map[string]pendingOpen{},
		owned:    map[string]bool{},
		dataCh:   make(chan paneMsg, 256),
		viewCh:   make(chan *rexapi.View, 4),
	}
	if a.ri, err = libghostty.NewRenderStateRowIterator(); err != nil {
		return err
	}
	defer a.ri.Close()
	if a.rc, err = libghostty.NewRenderStateRowCells(); err != nil {
		return err
	}
	defer a.rc.Close()
	defer func() {
		// Close the pane streams together: each close may wait up to a
		// second for the server. The terminal is restored by now.
		var wg sync.WaitGroup
		for _, p := range a.panes {
			if stop := p.cancel; stop != nil {
				p.cancel = nil
				wg.Add(1)
				go func() { defer wg.Done(); stop() }()
			}
		}
		wg.Wait()
		for _, p := range a.panes {
			p.close() // frees the libghostty state
		}
	}()

	resize := make(chan struct{}, 1)
	defer tt.WatchResize(func() {
		select {
		case resize <- struct{}{}:
		default:
		}
	})()

	in := tide.NewInput(os.Stdin)
	events := in.Events()

	a.applyView(&att.View)
	tick := time.NewTicker(16 * time.Millisecond)
	defer tick.Stop()

	for a.quit == "" {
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
			a.fetchIn = false
			if a.fetchMore {
				a.fetchMore = false
				a.fetchView()
			}
			if v != nil && (a.view == nil || v.Revision >= a.view.Revision) {
				a.applyView(v)
			}
		case ev := <-a.c.Events:
			a.handleEvent(ev)
		case <-a.connDone():
			a.startReconnect()
		case res := <-a.reconnCh:
			a.finishReconnect(res)
		case <-resize:
			a.relayout()
		case <-tick.C:
			if a.dirty {
				a.render()
			}
		}
	}
	// Give the terminal back first: the network cleanup below can wait
	// for the server, and the user should not sit in raw mode meanwhile.
	io.WriteString(os.Stdout, "\x1b[0 q\x1b[0m")
	tide.ShowCursor(os.Stdout)
	tt.Close()
	fmt.Fprintf(os.Stderr, "[%s]\n", a.quit)

	// Programs may still run after trex quits, for example when detaching
	// the last pane closed the last window. Give them their releases.
	if !a.reconnecting {
		a.releaseAll()
	}

	cancel() // stop a running reconnect before the deferred closes
	// Wait for it: a dial that succeeded meanwhile closes its connection
	// with a close frame, so the server ends that client at once.
	a.reconnWG.Wait()
	return nil
}

// dial connects to the server. With autostart, if the personal server is
// not running, it starts it first, as the rex CLI does, because the server
// exits on its own once it has no sessions.
func dial(ctx context.Context, sock, token string, autostart bool) (*rexapi.Control, error) {
	try := func() (*rexapi.Control, error) {
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return rexapi.Dial(dctx, sock, "trex", version, token)
	}
	c, err := try()
	if err == nil {
		return c, nil
	}
	if !autostart || sock != rexapi.DefaultSocket() || !rexapi.AutostartAllowed() {
		return nil, fmt.Errorf("connect to %s: %w", sock, err)
	}
	if serr := rexapi.StartServer(); serr != nil {
		return nil, fmt.Errorf("connect to %s: %w; starting the server failed: %v", sock, err, serr)
	}
	if c, err = try(); err != nil {
		return nil, fmt.Errorf("connect to %s after starting the server: %w", sock, err)
	}
	return c, nil
}

// pickSession finds the session named label, or the first session, creating
// one if there is none.
func pickSession(ctx context.Context, c *rexapi.Control, label string) (string, error) {
	var list struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			Label     string `json:"label"`
		} `json:"sessions"`
	}
	if err := c.Call(ctx, "session.list", map[string]any{}, &list); err != nil {
		return "", err
	}
	for _, s := range list.Sessions {
		if label == "" || s.Label == label || s.SessionID == label {
			return s.SessionID, nil
		}
	}
	req := map[string]any{"initial_windows": []any{map[string]any{"layout": newBlock()}}}
	if label != "" {
		req["label"] = label
	}
	var created struct {
		SessionID string `json:"session_id"`
	}
	if err := c.Call(ctx, "session.create", req, &created); err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return created.SessionID, nil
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
