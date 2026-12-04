// trex is a terminal (TUI) client for a Rex server: it shows a Rex session's
// windows and panes inside another terminal, like tmux attach.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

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

type rect struct{ x, y, w, h int }

type placed struct {
	blockID string
	r       rect // the pane's content area
	outer   rect // content plus the right and bottom border
}

// pendingOpen is a stream worker whose first stream is not open yet.
type pendingOpen struct {
	worker int
	cancel func()
}

// paneMsg comes from a stream worker. worker tells messages from a worker
// that was cancelled apart from those of the one that serves the pane now.
type paneMsg struct {
	blockID string
	worker  int
	opened  bool   // a new stream started; nonce is its channel nonce
	nonce   uint64 // copied by the stream goroutine, which owns the Stream
	cancel  func()
	data    []byte
	err     error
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
	// owed holds program gestures cut off by a control outage: each needs
	// a release, confirmed by the server, before the program gets new
	// mouse input. settling is true while those releases are on their way.
	owed     map[owedKey]sentRelease
	settling bool
	settleCh chan settleResult
	retryCh  chan struct{} // a failed settlement asks to be retried
	// unconfirmed holds releases sent to programs that the server has not
	// confirmed yet; a control drop turns them into owed releases.
	unconfirmed map[owedKey]sentRelease
	releases    int // sequence number of the last release sent
	confirmCh   chan releaseConfirm
	table       string // key table after the prefix: "", "prefix", "p", "w", "d"
	msg         string
	quit        string

	// Tests replace these; by default they send on the control connection
	// and read the host terminal's size.
	sendHook  func(method string, payload map[string]any)
	startHook func(method string, payload map[string]any) <-chan error
	sizeHook  func() tide.Size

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
		reconnCh:  make(chan reconnResult),
		settleCh:  make(chan settleResult, 1),
		retryCh:   make(chan struct{}, 1),
		confirmCh: make(chan releaseConfirm, 16),
		panes:     map[string]*pane{},
		opening:   map[string]pendingOpen{},
		owned:     map[string]bool{},
		dataCh:    make(chan paneMsg, 256),
		viewCh:    make(chan *rexapi.View, 4),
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
		case res := <-a.settleCh:
			a.handleSettled(res)
		case rc := <-a.confirmCh:
			a.handleConfirm(rc)
		case <-a.retryCh:
			if !a.reconnecting {
				a.settleMouse()
			}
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
		a.releaseAll(time.Second)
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

// connDone is the current connection's Done channel, or nil while a
// reconnect is running, so the main loop does not see it twice.
func (a *app) connDone() <-chan struct{} {
	if a.reconnecting {
		return nil
	}
	return a.c.Done
}

// reconnResult is a recovered connection, ready for the UI to take over.
type reconnResult struct {
	c    *rexapi.Control
	view *rexapi.View // nil when gone
	gone bool         // the session no longer exists
	// newClient: the server started a new client, which must claim its
	// panes again.
	newClient bool
}

// caller is the part of rexapi.Control that recoverSession needs.
type caller interface {
	Call(ctx context.Context, method string, payload, out any) error
}

// recoverSession makes a reconnected client usable again. A client that is
// not attached (attach is true) attaches to the session again. Every client then reads the view: the
// server can resume a client whose session was destroyed meanwhile, and only
// the view tells. gone reports a session that no longer exists; err is a
// failure worth another reconnect, such as the connection dropping again.
func recoverSession(ctx context.Context, c caller, sid string, attach bool) (v *rexapi.View, gone bool, err error) {
	notFound := func(err error) bool {
		var rerr *rexapi.Error
		return errors.As(err, &rerr) && rerr.Code == "session_not_found"
	}
	if attach {
		err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil)
		if notFound(err) {
			return nil, true, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
	v = &rexapi.View{}
	err = c.Call(ctx, "session.view", map[string]any{"session_id": sid}, v)
	if notFound(err) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	return v, false, nil
}

// liveCaller is a caller whose connection can be lost.
type liveCaller interface {
	caller
	Lost() <-chan struct{}
}

// recoverOn runs recoverSession on one connection, retrying failures while
// that connection stays open: a slow answer must not cost the client, which
// a resumed connection still holds. It returns an error only when the
// connection is lost or ctx ends.
func recoverOn(ctx context.Context, c liveCaller, sid string, attach bool, wait time.Duration) (*rexapi.View, bool, error) {
	for {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		v, gone, err := recoverSession(cctx, c, sid, attach)
		cancel()
		if err == nil {
			return v, gone, nil
		}
		select {
		case <-c.Lost():
			return nil, false, err
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(2*wait, 2*time.Second)
	}
}

// startReconnect dials again with the reconnect token, so the server can
// continue this client with its attachment, and recovers the session, until
// that works or trex quits. All of it runs here, off the UI loop, so the
// user can still detach and the screen still redraws while it waits. It
// does not start the server: someone may have stopped it on purpose.
func (a *app) startReconnect() {
	a.beginOutage()
	token := a.c.Token
	a.reconnWG.Add(1)
	go func() {
		defer a.reconnWG.Done()
		wait := 250 * time.Millisecond
		// newClient: an earlier try got a new client from the server. A
		// later try may resume that client, which is still not attached.
		newClient := false
		for {
			if c, err := dial(a.ctx, a.sock, token, false); err == nil {
				newClient = newClient || !c.Resumed
				v, gone, err := recoverOn(a.ctx, c, a.sid, newClient, 250*time.Millisecond)
				if err == nil {
					select {
					case a.reconnCh <- reconnResult{c: c, view: v, gone: gone, newClient: newClient}:
					case <-a.ctx.Done(): // trex is quitting
						c.Close()
					}
					return
				}
				if a.ctx.Err() != nil { // trex is quitting: end the client
					c.Close()
					return
				}
				// The connection was lost. Drop it without a close frame,
				// which would end the client, and continue the client with
				// its newest token.
				token = c.Token
				c.Drop()
			}
			select {
			case <-a.ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = min(2*wait, 5*time.Second)
		}
	}()
}

// finishReconnect switches to a recovered connection.
func (a *app) finishReconnect(res reconnResult) {
	a.cmu.Lock()
	a.c = res.c
	a.cmu.Unlock()
	a.reconnecting = false
	a.dirty = true
	if res.gone {
		a.quit = "session closed while disconnected"
		return
	}
	if res.newClient {
		a.owned = map[string]bool{} // claim panes again for the new client
	}
	// Sizes sent while the connection was down were lost, even when the
	// server resumed this client, so send every pane size again.
	a.forgetPaneSizes()
	a.settleMouse()
	a.applyView(res.view)
}

// forgetPaneSizes makes the next relayout send every pane's size.
func (a *app) forgetPaneSizes() {
	for _, p := range a.panes {
		p.reqCols, p.reqRows = 0, 0
	}
}

// control returns the current control connection. Stream goroutines call
// it, so it is safe to use off the main loop.
func (a *app) control() *rexapi.Control {
	a.cmu.Lock()
	defer a.cmu.Unlock()
	return a.c
}

func (a *app) fetchView() {
	if a.fetchIn {
		a.fetchMore = true
		return
	}
	a.fetchIn = true
	c := a.c // read on the main loop, which is the only writer of a.c
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
		defer cancel()
		var v rexapi.View
		if err := c.Call(ctx, "session.view", map[string]any{"session_id": a.sid}, &v); err != nil {
			a.viewCh <- nil
			return
		}
		a.viewCh <- &v
	}()
}

func (a *app) handleEvent(ev rexapi.Event) {
	switch {
	case ev.Type == "session_destroyed":
		var p struct {
			SessionID string `json:"session_id"`
		}
		_ = jsonUnmarshal(ev.Payload, &p)
		if p.SessionID == a.sid || ev.SessionID == a.sid {
			a.quit = "session closed"
		}
	case ev.SessionID == a.sid && ev.Type == "block_closed":
		var p struct {
			BlockID string `json:"block_id"`
		}
		if jsonUnmarshal(ev.Payload, &p) == nil {
			a.forgetMouseFor(p.BlockID)
		}
		a.fetchView()
	case ev.SessionID == a.sid && ev.Type != "block_event":
		a.fetchView()
	}
}

func (a *app) applyView(v *rexapi.View) {
	a.view = v
	if len(v.Windows) == 0 {
		a.quit = "session has no windows"
		return
	}
	// Close panes whose block left every window.
	inView := map[string]bool{}
	for _, w := range v.Windows {
		for _, l := range w.Layers {
			for _, lf := range l.Layout.Leaves() {
				inView[lf.BlockID] = true
			}
		}
	}
	for id, p := range a.panes {
		if !inView[id] {
			p.close()
			delete(a.panes, id)
			delete(a.owned, id)
		}
	}
	for id, po := range a.opening { // also stop opens that are still pending
		if !inView[id] {
			po.cancel()
			delete(a.opening, id)
		}
	}
	a.relayout()
}

// relayout maps the active window's layout to host cells, opens streams for
// new panes and asks the server to size each pane to its rect.
func (a *app) relayout() {
	if a.view == nil {
		return
	}
	size := a.hostSize()
	W, H := size.Cols, size.Rows-1 // last row is the status line
	if W < 2 || H < 2 {
		return
	}
	w := a.view.Active()
	a.layout = a.layout[:0]
	if w == nil {
		return
	}
	var leaves []rexapi.Leaf
	if w.TiledZoomedBlockID != "" {
		leaves = []rexapi.Leaf{{BlockID: w.TiledZoomedBlockID, Rect: [4]float64{0, 0, 1, 1}}}
	} else {
		leaves = w.Tiled().Leaves()
	}
	var claim []string
	for _, lf := range leaves {
		c0 := int(math.Round(lf.Rect[0] * float64(W)))
		c1 := int(math.Round((lf.Rect[0] + lf.Rect[2]) * float64(W)))
		r0 := int(math.Round(lf.Rect[1] * float64(H)))
		r1 := int(math.Round((lf.Rect[1] + lf.Rect[3]) * float64(H)))
		outer := rect{c0, r0, c1 - c0, r1 - r0}
		cw, ch := outer.w, outer.h
		if c1 < W {
			cw--
		}
		if r1 < H {
			ch--
		}
		cw, ch = max(cw, 1), max(ch, 1)
		a.layout = append(a.layout, placed{blockID: lf.BlockID, r: rect{c0, r0, cw, ch}, outer: outer})

		if !a.owned[lf.BlockID] {
			a.owned[lf.BlockID] = true
			claim = append(claim, lf.BlockID)
		}
		_, pending := a.opening[lf.BlockID]
		if _, ok := a.panes[lf.BlockID]; !ok && !pending {
			a.openPane(lf.BlockID)
		}
	}
	if len(claim) > 0 {
		a.send("session.own_block", map[string]any{"block_ids": claim, "mode": "take"})
	}
	for _, pl := range a.layout {
		p := a.panes[pl.blockID]
		if p != nil && p.reqCols == pl.r.w && p.reqRows == pl.r.h {
			continue
		}
		if p != nil {
			p.reqCols, p.reqRows = pl.r.w, pl.r.h
		}
		a.send("com.superlogical.terminal.resize", map[string]any{
			"block_id": pl.blockID,
			"args":     map[string]any{"columns": pl.r.w, "rows": pl.r.h},
		})
	}
	a.prev = nil // full redraw
	a.dirty = true
}

func (a *app) openPane(blockID string) {
	ctx, cancel := context.WithCancel(a.ctx)
	a.workers++
	a.opening[blockID] = pendingOpen{worker: a.workers, cancel: cancel}
	go a.streamPane(ctx, cancel, blockID, a.workers)
}

// streamPane opens a block's data stream and copies it to the main loop.
// When the WebSocket drops, it resumes the stream; when the server can no
// longer resume it, it opens a new stream, which starts with a new snapshot.
func (a *app) streamPane(ctx context.Context, cancel func(), blockID string, worker int) {
	var mu sync.Mutex
	var cur *rexapi.Stream
	stop := func() {
		cancel()
		mu.Lock()
		defer mu.Unlock()
		if cur != nil {
			cur.Close()
		}
	}
	open := func() (*rexapi.Stream, error) {
		cctx, ccancel := context.WithTimeout(ctx, 5*time.Second)
		defer ccancel()
		var tk struct {
			Ticket string `json:"ticket"`
		}
		c := a.control()
		if err := c.Call(cctx, "data.connect", map[string]any{
			"session_id": a.sid, "block_id": blockID,
			"data_ref_id": "terminal", "subprotocol": "rex.data.terminal.v1",
		}, &tk); err != nil {
			return nil, err
		}
		s, err := c.OpenTerminal(cctx, tk.Ticket)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		cur = s
		mu.Unlock()
		a.dataCh <- paneMsg{blockID: blockID, worker: worker, opened: true, nonce: s.Nonce, cancel: stop}
		return s, nil
	}

	// Retry the first open too: during a reconnect, data.connect fails
	// until the control connection is back.
	s, err := reopen(ctx, open)
	for err == nil {
		var b []byte
		if b, err = s.Read(ctx); err == nil {
			a.dataCh <- paneMsg{blockID: blockID, worker: worker, data: b}
			continue
		}
		if ctx.Err() != nil || rexapi.Final(err) {
			break
		}
		if rexapi.NewStreamRequired(err) {
			s, err = reopen(ctx, open) // the server asks for a new stream
			continue
		}
		if err = resume(ctx, s); err != nil && ctx.Err() == nil {
			s, err = reopen(ctx, open) // too late to resume: start over
		}
	}
	cancel()
	a.dataCh <- paneMsg{blockID: blockID, worker: worker, err: err}
}

// reopen retries open until it works, the block is gone (404), or ctx ends.
// It waits through a control reconnect, during which data.connect fails.
func reopen(ctx context.Context, open func() (*rexapi.Stream, error)) (*rexapi.Stream, error) {
	wait := 250 * time.Millisecond
	for {
		s, err := open()
		var rerr *rexapi.Error
		if err == nil || ctx.Err() != nil || (errors.As(err, &rerr) && rerr.Status == 404) {
			return s, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(2*wait, 5*time.Second)
	}
}

// resume retries Stream.Resume while the server may still hold the stream,
// which it does for 60 seconds after a drop.
func resume(ctx context.Context, s *rexapi.Stream) error {
	deadline := time.Now().Add(60 * time.Second)
	wait := 250 * time.Millisecond
	for {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := s.Resume(rctx)
		cancel()
		var rej *rexapi.RejectError
		if err == nil || errors.As(err, &rej) || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait = min(2*wait, 2*time.Second)
	}
}

func (a *app) handlePane(m paneMsg) {
	po, pending := a.opening[m.blockID]
	pendingHere := pending && po.worker == m.worker
	p := a.panes[m.blockID]
	current := p != nil && p.worker == m.worker
	if m.opened {
		if !pendingHere && !current {
			m.cancel() // its block left the view: close the new stream
			return
		}
		delete(a.opening, m.blockID)
		if p != nil { // a reopen: the new stream replaces the terminal
			p.cancel = nil // the worker lives on in the new pane
			p.close()
		}
		np := newPane(m.blockID, m.nonce, m.cancel)
		np.worker = m.worker
		a.panes[m.blockID] = np
		a.relayout() // send this pane's size now that it exists
		return
	}
	if m.err != nil {
		if pendingHere {
			delete(a.opening, m.blockID)
			if a.ctx.Err() == nil {
				a.msg = "stream: " + m.err.Error()
				a.dirty = true
			}
		}
		return
	}
	if !current {
		return // data from a cancelled worker
	}
	if err := p.feed(m.data); err != nil {
		a.msg = "snapshot: " + err.Error()
	}
	a.dirty = true
}

func (a *app) focusedBlock() string {
	if a.view == nil {
		return ""
	}
	if w := a.view.Active(); w != nil {
		return w.FocusedBlockID
	}
	return ""
}

func (a *app) render() {
	a.dirty = false
	size := a.hostSize()
	f := tide.NewFrame(size.Cols, size.Rows)
	focused := a.focusedBlock()
	cur := cursorState{}

	const dimBorder, hotBorder = "\x1b[38;5;238m", "\x1b[32m"
	drawBorder := func(pl placed, sgr string) {
		o := pl.outer
		if pl.r.w < o.w { // right border
			for y := o.y; y < o.y+o.h; y++ {
				f.Set(o.x+o.w-1, y, tide.Cell{Ch: "┃", SGR: sgr})
			}
		}
		if pl.r.h < o.h { // bottom border
			for x := o.x; x < o.x+o.w; x++ {
				ch := "━"
				if x == o.x+o.w-1 && pl.r.w < o.w {
					ch = "┛"
				}
				f.Set(x, o.y+o.h-1, tide.Cell{Ch: ch, SGR: sgr})
			}
		}
	}
	for _, pl := range a.layout {
		drawBorder(pl, dimBorder)
	}
	if pl, ok := a.placedBlock(focused); ok && len(a.layout) > 1 {
		highlightRing(f, pl.r, hotBorder)
	}
	for _, pl := range a.layout {
		p := a.panes[pl.blockID]
		if p == nil {
			f.Text(pl.r.x, pl.r.y, "connecting…", "\x1b[2m")
			continue
		}
		drawPane(f, p, pl.r, a.ri, a.rc, pl.blockID == focused, &cur)
	}
	a.drawStatus(f)

	var sb strings.Builder
	tide.BeginSync(&sb)
	tide.HideCursor(&sb)
	f.Flush(&sb, a.prev)
	if cur.visible && a.table == "" {
		fmt.Fprintf(&sb, "\x1b[%d;%dH\x1b[%d q", cur.y+1, cur.x+1, cur.shape)
		tide.ShowCursor(&sb)
	}
	tide.EndSync(&sb)
	io.WriteString(a.out, sb.String())
	a.prev = f
}

// highlightRing colors the border cells around rect r, on every side, so
// the focused pane stands out wherever it sits in the layout.
func highlightRing(f *tide.Frame, r rect, sgr string) {
	for y := r.y - 1; y <= r.y+r.h; y++ {
		for x := r.x - 1; x <= r.x+r.w; x++ {
			if x != r.x-1 && x != r.x+r.w && y != r.y-1 && y != r.y+r.h {
				continue
			}
			if c := f.At(x, y); c != nil && isBorder(c.Ch) {
				c.SGR = sgr
			}
		}
	}
}

func isBorder(ch string) bool {
	switch ch {
	case "┃", "━", "┛":
		return true
	}
	return false
}

func (a *app) drawStatus(f *tide.Frame) {
	y := f.Rows - 1
	base := "\x1b[38;5;245m"
	for x := 0; x < f.Cols; x++ {
		f.Set(x, y, tide.Cell{SGR: base})
	}
	// The right side (reconnect state, key table, messages) gets its space
	// first, so a long window list cannot push it off a narrow screen.
	right := a.msg
	if a.table != "" {
		right = "[M-q " + strings.TrimPrefix(a.table, "prefix") + "]"
	}
	if a.reconnecting { // from the state, so no key or table can hide it
		right = strings.TrimSpace("reconnecting… " + right)
	}
	limit := f.Cols
	if right != "" {
		start := max(0, f.Cols-tide.DisplayWidth(right)-1)
		f.Text(start, y, right, "\x1b[33m")
		limit = start - 1
	}
	x := textUpTo(f, 0, y, limit, " "+a.view.Label+" ", "\x1b[30;42m")
	x = textUpTo(f, x, y, limit, "│ ", base)
	for i, w := range a.view.Windows {
		label := w.Label
		if label == "" {
			label = "win"
		}
		if w.WindowID == a.view.ActiveWindowID {
			x = textUpTo(f, x, y, limit, fmt.Sprintf(" • %d:%s ", i+1, label), "\x1b[1;37m")
		} else {
			x = textUpTo(f, x, y, limit, fmt.Sprintf(" %d:%s ", i+1, label), base)
		}
	}
}

// textUpTo writes the longest prefix of s that ends before column limit,
// from column x, and returns the column after it. It writes the prefix in
// one Frame.Text call, so combining marks stay on their base rune.
func textUpTo(f *tide.Frame, x, y, limit int, s, sgr string) int {
	end, w := 0, x
	for i, r := range s {
		rw := tide.DisplayWidth(string(r))
		if w+rw > limit {
			break
		}
		w += rw
		end = i + len(string(r))
	}
	if end == 0 {
		return x
	}
	return f.Text(x, y, s[:end], sgr)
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

func (a *app) handleInput(ev tide.Event) {
	switch ev.Kind {
	case tide.EventMouse:
		a.handleMouse(ev.Mouse)
		return
	case tide.EventPaste:
		if b := a.focusedBlock(); b != "" && ev.Paste != "" {
			a.send("block.event", map[string]any{"block_id": b,
				"event": map[string]any{"type": "paste", "payload": map[string]any{"text": ev.Paste}}})
		}
		return
	}
	k := ev.Key
	if a.msg != "" {
		a.msg = ""
		a.dirty = true
	}
	if a.table != "" {
		a.handleTable(k)
		return
	}
	// Bindings match the typed character, so they follow the keyboard
	// layout. Legacy terminals send alt+H as 'H'; kitty sends 'h' + shift.
	if k.Mods&(tide.ModCtrl|tide.ModSuper) == 0 && k.Mods&tide.ModAlt != 0 {
		r := unicode.ToLower(k.Rune)
		shift := k.Mods&tide.ModShift != 0 || unicode.IsUpper(k.Rune)
		dir := map[string]string{tide.KeyLeft: "left", tide.KeyDown: "down", tide.KeyUp: "up", tide.KeyRight: "right"}[k.Name]
		if k.Name == "" {
			dir = map[rune]string{'h': "left", 'j': "down", 'k': "up", 'l': "right"}[r]
		}
		switch {
		case k.Name == "" && r == 'q' && !shift:
			a.table = "prefix"
			a.dirty = true
			return
		case dir == "left" && shift:
			a.send("session.focus_previous_window", map[string]any{"wrap": true})
			return
		case dir == "right" && shift:
			a.send("session.focus_next_window", map[string]any{"wrap": true})
			return
		case dir != "" && !shift:
			a.send("session.focus_direction", map[string]any{"direction": dir})
			return
		}
	}
	rk, ok := rexKey(k)
	if !ok {
		return
	}
	if p := a.panes[a.focusedBlock()]; p != nil && p.ready() {
		_ = p.term.ScrollViewportBottom()
	}
	a.send("client.key", map[string]any{"key": rk})
}

// handleTable runs the key after the M-q prefix, following the user's tmux
// key tables.
func (a *app) handleTable(k tide.Key) {
	t := a.table
	a.table = ""
	a.dirty = true
	if k.Name != "" {
		return // escape or any other named key cancels
	}
	ch := string(unicode.ToLower(k.Rune))
	focused := a.focusedBlock()
	split := func(dir string, ratio float64) {
		a.send("session.new_split", map[string]any{
			"direction": dir, "side": "after", "ratio": ratio,
			"layout": newBlock(), "focus": true,
		})
	}
	switch t {
	case "prefix":
		switch ch {
		case "p", "w", "d":
			a.table = ch
		}
	case "p":
		switch ch {
		case "3":
			split("horizontal", 0.7)
		case "5":
			split("horizontal", 0.5)
		case "7":
			split("horizontal", 0.3)
		case "n":
			split("vertical", 0.5)
		case "k", "q":
			if focused != "" {
				a.send("block.close", map[string]any{"block_id": focused})
			}
		case "z":
			a.send("session.zoom_block", map[string]any{})
		}
	case "w":
		switch ch {
		case "n":
			a.send("session.new_window", map[string]any{"layout": newBlock()})
		case "k", "q":
			a.send("session.close_window", map[string]any{})
		}
	case "d":
		if ch == "d" {
			a.quit = "detached"
		}
	}
}

// mouseDest is where a button press went.
type mouseDest struct {
	blockID string // "" when the press was outside any pane
	program bool   // the program got the press; false: trex kept it
	at      placed // where the pane was at the press
	last    tide.Mouse
}

// owedKey names a program gesture that still needs its release.
type owedKey struct {
	blockID string
	button  int
}

// settleResult is the server's answer to one owed release sent again.
type settleResult struct {
	key owedKey
	seq int // the owed entry's seq when it was sent
	err error
}

// handleMouse routes a mouse event. A press decides where that button's
// gesture goes: to the program in the pane, if it tracks the mouse and
// Shift is up, or to trex. Each button's drag and release follow its own
// press, even outside the pane, and a release or drag with no press we saw
// goes nowhere. The wheel is routed on its own, by position, so Shift+wheel
// always scrolls locally, also during a drag.
func (a *app) handleMouse(m tide.Mouse) {
	if a.held == nil {
		a.held = map[int]mouseDest{}
	}
	pl, inPane := a.paneAt(m.X, m.Y)
	var p *pane
	if inPane {
		p = a.panes[pl.blockID]
	}
	// While the pane shows local scrollback, new gestures stay with trex:
	// the program would act at the same cell of its live screen, which the
	// user cannot see. The wheel then scrolls the scrollback, also back down.
	toProgram := p != nil && p.mouseTracking() && m.Mods&tide.ModShift == 0 && !p.showsHistory()
	if a.reconnecting || a.settling || len(a.owed) > 0 {
		// Nothing new reaches a program while the connection is down or
		// releases are still owed: those must arrive first.
		toProgram = false
	}

	switch {
	case m.Wheel != 0 || m.WheelX != 0:
		if toProgram {
			a.forwardMouse(pl, m)
		} else if p != nil && p.ready() && m.Wheel != 0 {
			_ = p.term.ScrollViewportDelta(3 * m.Wheel)
			a.dirty = true
		}
	case m.Press && !m.Motion:
		d := mouseDest{}
		if inPane {
			d = mouseDest{blockID: pl.blockID, program: toProgram, at: pl, last: m}
			if m.Button == 0 && pl.blockID != a.focusedBlock() {
				a.send("session.focus_block", map[string]any{"block_id": pl.blockID})
			}
		}
		a.held[m.Button] = d
		a.toDest(d, m)
	case m.Motion && m.Button == 3: // hover, no button held
		if toProgram {
			a.forwardMouse(pl, m)
		}
	default: // a drag or a release of a held button
		d, ok := a.held[m.Button]
		if !ok {
			return
		}
		if m.Motion {
			d.last = m
			a.held[m.Button] = d
			a.toDest(d, m)
			return
		}
		delete(a.held, m.Button)
		d.last = m
		a.sendRelease(m.Button, d)
	}
}

// sentRelease is a release on its way to a program.
type sentRelease struct {
	dest mouseDest // last is the release itself
	seq  int
}

type releaseConfirm struct {
	key owedKey
	seq int
	err error
}

// sendRelease sends a program's button release in order with its other
// mouse events, and keeps it as unconfirmed until the server answers. If
// the connection drops first, oweReleases sends it again after recovery: a
// repeated release is harmless, a lost one leaves the program in a drag.
func (a *app) sendRelease(button int, d mouseDest) {
	req, ok := a.destRequest(d, d.last)
	if !ok {
		return
	}
	if a.unconfirmed == nil {
		a.unconfirmed = map[owedKey]sentRelease{}
	}
	a.releases++
	key, seq := owedKey{d.blockID, button}, a.releases
	a.unconfirmed[key] = sentRelease{dest: d, seq: seq}
	res := a.start("block.event", req, releaseWait)
	go func() {
		select {
		case err := <-res:
			select {
			case a.confirmCh <- releaseConfirm{key: key, seq: seq, err: err}:
			case <-a.ctx.Done(): // the UI loop has ended
			}
		case <-a.ctx.Done():
		}
	}()
}

// handleConfirm forgets a release the server confirmed. A failed one stays
// unconfirmed until a control drop makes it owed. A confirmation can also
// arrive after the drop moved its release to the owed list: it clears the
// owed entry only if that is still the same release (same seq), not a
// newer gesture of the same button.
func (a *app) handleConfirm(rc releaseConfirm) {
	var rerr *rexapi.Error
	if rc.err != nil && !(errors.As(rc.err, &rerr) && rerr.Status == 404) {
		return // not delivered; a control drop will make it owed
	}
	// Delivered, or its block is gone (404): either way it is done.
	if u, ok := a.unconfirmed[rc.key]; ok && u.seq == rc.seq {
		delete(a.unconfirmed, rc.key)
	}
	if o, ok := a.owed[rc.key]; ok && o.seq != 0 && o.seq == rc.seq {
		delete(a.owed, rc.key)
	}
}

// forgetMouseFor drops held, unconfirmed and owed mouse state for a block
// that closed: its program is gone. A block that only left the view keeps
// its state, because it may be detached, with its program still running.
func (a *app) forgetMouseFor(blockID string) {
	for b, d := range a.held {
		if d.blockID == blockID {
			delete(a.held, b)
		}
	}
	for k := range a.unconfirmed {
		if k.blockID == blockID {
			delete(a.unconfirmed, k)
		}
	}
	for k := range a.owed {
		if k.blockID == blockID {
			delete(a.owed, k)
		}
	}
}

// drainConfirms applies the confirmations that have already arrived, so a
// release the server got is not sent a second time.
func (a *app) drainConfirms() {
	for {
		select {
		case rc := <-a.confirmCh:
			a.handleConfirm(rc)
		default:
			return
		}
	}
}

// Time limits for the answer to a started request. Without an answer, a
// replay would keep the settlement, and with it the program's mouse input,
// stuck for as long as the connection stays open.
const (
	releaseWait = 10 * time.Second
	replayWait  = 3 * time.Second
)

// start sends a request in order and returns its later result, which is an
// error if no answer comes within wait.
func (a *app) start(method string, payload map[string]any, wait time.Duration) <-chan error {
	payload["session_id"] = a.sid
	if a.startHook != nil {
		return a.startHook(method, payload)
	}
	ctx, cancel := context.WithTimeout(a.ctx, wait)
	res := a.c.Start(ctx, method, payload)
	out := make(chan error, 1)
	go func() {
		err := <-res
		cancel()
		out <- err
	}()
	return out
}

// destRequest builds the block.event for a gesture's event, at the pane's
// current position, or at its position from the press if it is hidden.
// It fails if the program did not get the press or its block is gone.
func (a *app) destRequest(d mouseDest, m tide.Mouse) (map[string]any, bool) {
	// A block that left the view may only be detached, with its program
	// still running, so the event goes out even without a pane; a closed
	// block answers not_found, and block_closed clears its state.
	if !d.program {
		return nil, false
	}
	pl, ok := a.placedBlock(d.blockID)
	if !ok {
		pl = d.at
	}
	return mouseRequest(pl, m)
}

// releaseAll sends a release for every gesture whose program has not
// surely got one: held ones, unconfirmed ones and owed ones. It waits up to
// wait for the answers. It runs when trex quits.
func (a *app) releaseAll(wait time.Duration) {
	a.drainConfirms()
	// One release per block and button. The newest gesture wins: a held
	// one over an unconfirmed or owed release, so an older release cannot
	// follow the current one.
	last := map[owedKey]mouseDest{}
	for k, o := range a.owed {
		last[k] = o.dest
	}
	for k, u := range a.unconfirmed {
		last[k] = u.dest
	}
	for b, d := range a.held {
		if d.program {
			last[owedKey{d.blockID, b}] = d
		}
	}
	var results []<-chan error
	for k, d := range last {
		up := d.last
		up.Button, up.Press, up.Motion, up.Wheel, up.WheelX = k.button, false, false, 0, 0
		if req, ok := a.destRequest(d, up); ok {
			results = append(results, a.start("block.event", req, wait))
		}
	}
	deadline := time.After(wait)
	for _, res := range results {
		select {
		case <-res:
		case <-deadline:
			return
		}
	}
}

// beginOutage marks the control connection as down.
func (a *app) beginOutage() {
	a.reconnecting = true
	a.dirty = true
	a.oweReleases()
}

// oweReleases runs when the control connection drops. A gesture that went
// to a program cannot go on: its drags and release would be lost. Move it
// to the owed releases, which the program gets once the connection is
// back. Gestures pressed later stay with trex, so they cannot replace one.
func (a *app) oweReleases() {
	if a.owed == nil {
		a.owed = map[owedKey]sentRelease{}
	}
	a.drainConfirms()
	// A release sent before the drop may not have arrived: send it again.
	for k, u := range a.unconfirmed {
		a.owed[k] = u
	}
	a.unconfirmed = nil
	// A gesture still held is newer than any release of the same button,
	// so its position wins; seq 0 marks it as never sent.
	for b, d := range a.held {
		if d.program {
			a.owed[owedKey{d.blockID, b}] = sentRelease{dest: d}
			delete(a.held, b)
		}
	}
}

// settleMouse sends the owed releases one at a time, from the UI loop. It
// checks each against the current owed list right before sending it, so a
// confirmation that arrives meanwhile stops a needless replay, and it sends
// with start, in order with other requests. Only the wait for the answer
// runs off the UI loop; handleSettled forgets a confirmed release and sends
// the next. A release that fails stays owed for a retry or the next
// recovery. A repeated release is harmless; a lost one leaves a program in
// a drag.
func (a *app) settleMouse() {
	a.drainConfirms()
	if a.settling {
		return
	}
	for len(a.owed) > 0 {
		k := a.nextOwed()
		o := a.owed[k]
		up := o.dest.last
		up.Button, up.Press, up.Motion, up.Wheel, up.WheelX = k.button, false, false, 0, 0
		req, ok := a.destRequest(o.dest, up)
		if !ok {
			delete(a.owed, k)
			continue
		}
		a.settling = true
		res := a.start("block.event", req, replayWait)
		go func() {
			select {
			case err := <-res:
				select {
				case a.settleCh <- settleResult{key: k, seq: o.seq, err: err}:
				case <-a.ctx.Done():
				}
			case <-a.ctx.Done():
			}
		}()
		return
	}
}

// nextOwed picks the owed release to send next, in a fixed order.
func (a *app) nextOwed() owedKey {
	var best owedKey
	first := true
	for k := range a.owed {
		if first || k.blockID < best.blockID || (k.blockID == best.blockID && k.button < best.button) {
			best, first = k, false
		}
	}
	return best
}

func (a *app) handleSettled(res settleResult) {
	a.settling = false
	var rerr *rexapi.Error
	if res.err == nil || (errors.As(res.err, &rerr) && rerr.Status == 404) {
		// Delivered, or the block is gone. Forget the entry only if it is
		// still the release that was sent.
		if o, ok := a.owed[res.key]; ok && o.seq == res.seq {
			delete(a.owed, res.key)
		}
		a.settleMouse() // the next one
		return
	}
	// If the connection dropped, the reconnect that follows settles the
	// rest. If it only timed out, try again in a second; retrying at once
	// would spin on a dead connection until the reconnect starts.
	if a.retryCh != nil {
		go func() {
			time.Sleep(time.Second)
			select {
			case a.retryCh <- struct{}{}:
			default:
			}
		}()
	}
}

// toDest forwards m to the program a press went to, if it went to one. The
// pane may be hidden by now, after a window switch, a zoom or a detach: its
// block still gets the event, at the pane's position from the press, so a
// program never keeps a button down that was released.
func (a *app) toDest(d mouseDest, m tide.Mouse) {
	if req, ok := a.destRequest(d, m); ok {
		a.send("block.event", req)
	}
}

// paneAt returns the pane whose content area holds host cell x, y.
func (a *app) paneAt(x, y int) (placed, bool) {
	for _, pl := range a.layout {
		r := pl.r
		if x >= r.x && y >= r.y && x < r.x+r.w && y < r.y+r.h {
			return pl, true
		}
	}
	return placed{}, false
}

// forwardMouse sends a mouse event to the program in a pane. block.event
// runs in order with keys and focus changes, and the server encodes the
// event for the program's tracking mode. Positions outside the pane are
// clamped to its edge.
func (a *app) forwardMouse(pl placed, m tide.Mouse) {
	if req, ok := mouseRequest(pl, m); ok {
		a.send("block.event", req)
	}
}

// mouseRequest builds the block.event arguments (without session_id) for
// a mouse event, relative to the pane, clamped to its edge.
func mouseRequest(pl placed, m tide.Mouse) (map[string]any, bool) {
	x := min(max(m.X-pl.r.x, 0), pl.r.w-1)
	y := min(max(m.Y-pl.r.y, 0), pl.r.h-1)
	typ, payload, ok := rexMouse(m, x, y)
	if !ok {
		return nil, false
	}
	return map[string]any{
		"block_id": pl.blockID, "event": map[string]any{"type": typ, "payload": payload},
	}, true
}

func (a *app) placedBlock(id string) (placed, bool) {
	for _, pl := range a.layout {
		if pl.blockID == id {
			return pl, true
		}
	}
	return placed{}, false
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
