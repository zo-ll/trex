// Package rexapi speaks the Rex server's control and data protocols
// (rex.control.v1 and rex.data.terminal.v1), as documented at /llms.txt on
// the server.
package rexapi

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// APIRevision is the control API revision this client is written for.
const APIRevision = 31

// DefaultSocket returns the personal server socket path.
func DefaultSocket() string {
	if s := os.Getenv("REX_SERVER"); s != "" {
		if len(s) > 7 && s[:7] == "unix://" {
			return s[7:]
		}
		return s
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return dir + "/rex/server.sock"
}

func unixClient(sock string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}}
}

// Error is a failed method call.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

type msg struct {
	Type     string          `json:"type"`
	ID       string          `json:"id,omitempty"`
	Seq      int64           `json:"seq,omitempty"`
	Method   string          `json:"method,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
	Error    *Error          `json:"error,omitempty"`
	Protocol string          `json:"protocol,omitempty"`
}

// Event is one server event, unwrapped from its envelope. For a
// session_event, SessionID is set and Type/Payload are the inner event.
type Event struct {
	Seq       int64
	SessionID string
	Type      string
	Payload   json.RawMessage
}

// Control is a control connection.
type Control struct {
	sock    string
	ws      *websocket.Conn
	ctx     context.Context
	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[string]chan msg
	Events  chan Event
	Done    chan struct{}
	Err     error

	// From the welcome. Token continues this client on a new connection
	// with Dial; Resumed says whether this connection continued one.
	ClientID string
	Token    string
	Resumed  bool
}

// Dial opens a control connection and completes the hello/welcome exchange.
// A non-empty token, from an earlier connection's Token, asks the server to
// continue that client: it keeps its attachments and data streams for 60
// seconds after a connection drops.
func Dial(ctx context.Context, sock, name, version, token string) (*Control, error) {
	ws, _, err := websocket.Dial(ctx, "ws://localhost/api/control", &websocket.DialOptions{
		HTTPClient:   unixClient(sock),
		Subprotocols: []string{"rex.control.v1"},
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(16 << 20)
	h := map[string]any{
		"type":         "hello",
		"api_revision": APIRevision,
		"client":       map[string]string{"kind": "app", "platform": "linux", "name": name, "version": version},
	}
	if token != "" {
		h["reconnect_token"] = token
	}
	hello, _ := json.Marshal(h)
	if err := ws.Write(ctx, websocket.MessageText, hello); err != nil {
		return nil, err
	}
	_, b, err := ws.Read(ctx)
	if err != nil {
		return nil, err
	}
	var w struct {
		msg
		Client *struct {
			ID      string `json:"id"`
			Token   string `json:"reconnect_token"`
			Resumed bool   `json:"resumed"`
		} `json:"client"`
	}
	if err := json.Unmarshal(b, &w); err != nil || w.Type != "welcome" || w.Protocol != "rex.control.v1" {
		ws.Close(websocket.StatusProtocolError, "bad welcome")
		return nil, fmt.Errorf("bad welcome: %s", b)
	}
	c := &Control{
		sock: sock, ws: ws, ctx: context.Background(),
		pending: map[string]chan msg{},
		Events:  make(chan Event, 1024),
		Done:    make(chan struct{}),
	}
	if w.Client != nil {
		c.ClientID, c.Token, c.Resumed = w.Client.ID, w.Client.Token, w.Client.Resumed
	}
	go c.readLoop()
	return c, nil
}

func (c *Control) readLoop() {
	defer close(c.Done)
	for {
		_, b, err := c.ws.Read(c.ctx)
		if err != nil {
			c.Err = err
			c.mu.Lock()
			for id, ch := range c.pending {
				close(ch)
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		var m msg
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		switch m.Type {
		case "response":
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case "event":
			var outer struct {
				Type    string          `json:"type"`
				Payload json.RawMessage `json:"payload"`
			}
			if json.Unmarshal(m.Payload, &outer) != nil {
				continue
			}
			ev := Event{Seq: m.Seq, Type: outer.Type, Payload: outer.Payload}
			if outer.Type == "session_event" {
				var se struct {
					SessionID string `json:"session_id"`
					Event     struct {
						Type    string          `json:"type"`
						Payload json.RawMessage `json:"payload"`
					} `json:"event"`
				}
				if json.Unmarshal(outer.Payload, &se) == nil {
					ev = Event{Seq: m.Seq, SessionID: se.SessionID, Type: se.Event.Type, Payload: se.Event.Payload}
				}
			}
			select {
			case c.Events <- ev:
			default: // drop rather than block the reader; caller refreshes state
			}
		}
	}
}

// Call invokes a method and decodes its result into out (which may be nil).
func (c *Control) Call(ctx context.Context, method string, payload, out any) error {
	id := strconv.FormatInt(c.nextID.Add(1), 10)
	ch := make(chan msg, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	// Forget the request on every way out, also on a timeout: a reply that
	// comes later finds no entry and is dropped.
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		raw = b
	}
	b, _ := json.Marshal(msg{Type: "request", ID: id, Method: method, Payload: raw})
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
		return err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return fmt.Errorf("control connection closed: %v", c.Err)
		}
		if m.Error != nil {
			return m.Error
		}
		if out != nil && len(m.Payload) > 0 {
			return json.Unmarshal(m.Payload, out)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Start writes a request now, in order with Send and other Starts, and
// returns a channel that later receives the result: nil, the method's
// error, or an error when ctx ends or the connection is lost first.
func (c *Control) Start(ctx context.Context, method string, payload any) <-chan error {
	res := make(chan error, 1)
	id := strconv.FormatInt(c.nextID.Add(1), 10)
	ch := make(chan msg, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}
	raw, err := json.Marshal(payload)
	if err == nil {
		b, _ := json.Marshal(msg{Type: "request", ID: id, Method: method, Payload: raw})
		err = c.ws.Write(ctx, websocket.MessageText, b)
	}
	if err != nil {
		forget()
		res <- err
		return res
	}
	go func() {
		var err error
		select {
		case m, ok := <-ch:
			switch {
			case !ok:
				err = fmt.Errorf("control connection closed: %v", c.Err)
			case m.Error != nil:
				err = m.Error
			}
		case <-ctx.Done():
			err = ctx.Err()
		}
		forget() // before the result, so a caller never sees it pending
		res <- err
	}()
	return res
}

// Send writes a request without waiting for its response. Requests from one
// goroutine reach the server in order, so ordered methods such as client.key
// run in the order sent. The response, and any error, is dropped.
func (c *Control) Send(ctx context.Context, method string, payload any) error {
	id := "s" + strconv.FormatInt(c.nextID.Add(1), 10)
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(msg{Type: "request", ID: id, Method: method, Payload: raw})
	return c.ws.Write(ctx, websocket.MessageText, b)
}

// Lost returns a channel that is closed when the connection is lost.
func (c *Control) Lost() <-chan struct{} { return c.Done }

// Drop cuts the connection without a close frame. Unlike Close, it keeps
// the client: a later Dial with its Token continues it.
func (c *Control) Drop() { c.ws.CloseNow() }

// Close ends the connection with a normal close frame.
func (c *Control) Close() error { return closeWithin(c.ws, closeWait) }

// closeWait bounds how long Close waits for the server to answer the close
// frame. The WebSocket library waits five seconds, which keeps a quitting
// client hanging when the server does not answer.
var closeWait = time.Second

// closeWithin sends a normal close frame and waits up to d for the answer.
// After that it returns and leaves the close running in the background: the
// library cannot cut its own wait short (CloseNow waits for it too), and a
// quitting process closes the socket anyway.
func closeWithin(ws *websocket.Conn, d time.Duration) error {
	done := make(chan error, 1)
	go func() { done <- ws.Close(websocket.StatusNormalClosure, "") }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		return errors.New("close: no answer from the server yet")
	}
}

// Stream is an open data connection to one block's terminal. If its
// WebSocket drops, Resume continues it on a new one without losing bytes.
//
// Read and Resume belong to one goroutine. Close may be called from any
// goroutine, also while a Resume runs.
type Stream struct {
	mu     sync.Mutex
	ws     *websocket.Conn // replaced by Resume
	closed bool

	sock     string
	token    [16]byte // reconnect token from the latest WELCOME
	received uint64   // stream bytes returned by Read, across connections
	Nonce    uint64   // set by the handshake; the same after a Resume
}

// ErrStreamClosed is returned by Resume after Close.
var ErrStreamClosed = errors.New("stream closed")

// RejectError is a REJECT answer to a data handshake.
type RejectError struct{ Reason byte }

func (e *RejectError) Error() string {
	return fmt.Sprintf("data connection rejected: reason 0x%02x", e.Reason)
}

// OpenTerminal opens a rex.data.terminal.v1 data connection with a ticket.
func (c *Control) OpenTerminal(ctx context.Context, ticket string) (*Stream, error) {
	tb, err := base64.RawURLEncoding.DecodeString(ticket)
	if err != nil || len(tb) != 16 {
		return nil, fmt.Errorf("bad ticket %q", ticket)
	}
	s := &Stream{sock: c.sock}
	if err := s.handshake(ctx, append([]byte{0x01}, tb...)); err != nil {
		return nil, err
	}
	return s, nil
}

// Resume continues the stream on a new WebSocket after the old one dropped,
// from the first byte Read has not returned. The server keeps a dropped
// stream for a limited time; after that, or on a RejectError, open a new
// stream with a new ticket.
func (s *Stream) Resume(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrStreamClosed
	}
	if s.ws != nil {
		s.ws.CloseNow()
		s.ws = nil // a Close during the handshake leaves the stream to it
	}
	s.mu.Unlock()
	msg := make([]byte, 25)
	msg[0] = 0x02
	copy(msg[1:17], s.token[:])
	binary.LittleEndian.PutUint64(msg[17:], s.received)
	return s.handshake(ctx, msg)
}

// handshake dials /api/data, sends a HELLO or RESUME and reads the answer.
func (s *Stream) handshake(ctx context.Context, first []byte) error {
	ws, _, err := websocket.Dial(ctx, "ws://localhost/api/data", &websocket.DialOptions{
		HTTPClient:   unixClient(s.sock),
		Subprotocols: []string{"rex.data.terminal.v1"},
	})
	if err != nil {
		return err
	}
	ws.SetReadLimit(1 << 20)
	if err := ws.Write(ctx, websocket.MessageBinary, first); err != nil {
		ws.CloseNow()
		return err
	}
	_, b, err := ws.Read(ctx)
	if err != nil {
		ws.CloseNow()
		return err
	}
	switch {
	case len(b) == 2 && b[0] == 0x82:
		ws.CloseNow()
		return &RejectError{Reason: b[1]}
	case len(b) != 32 || b[0] != 0x81:
		ws.CloseNow()
		return fmt.Errorf("bad data welcome (%d bytes)", len(b))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed { // Close ran during the handshake: end the stream here
		ws.Close(websocket.StatusNormalClosure, "")
		return ErrStreamClosed
	}
	copy(s.token[:], b[1:17])
	s.Nonce = binary.LittleEndian.Uint64(b[24:32])
	s.ws = ws
	return nil
}

// Read returns the next chunk of stream bytes. On an error it returns no
// bytes, even when the WebSocket delivered part of a message: Resume counts
// only bytes that Read returned, so the server sends that part again.
func (s *Stream) Read(ctx context.Context) ([]byte, error) {
	s.mu.Lock()
	ws := s.ws
	s.mu.Unlock()
	if ws == nil { // a Resume failed, or Close ran
		return nil, ErrStreamClosed
	}
	_, b, err := ws.Read(ctx)
	if err != nil {
		return nil, err
	}
	s.received += uint64(len(b))
	return b, nil
}

// Final reports whether a Read error ends the stream for good, so that
// neither Resume nor a new stream helps: the stream ended (1000), the block
// closed (4000), the block has no such data (1008), or it failed (1011).
func Final(err error) bool {
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, 4000, websocket.StatusPolicyViolation, websocket.StatusInternalError:
		return true
	}
	return false
}

// NewStreamRequired reports whether the server asks for a new stream with a
// new ticket instead of a Resume (1013 "data reconnect required"), as it
// does when too much output piled up while the client was away.
func NewStreamRequired(err error) bool {
	return websocket.CloseStatus(err) == websocket.StatusTryAgainLater
}

// Close ends the stream on the server. It is safe during a Resume: the
// Resume then fails with ErrStreamClosed and closes its new WebSocket.
func (s *Stream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.ws == nil {
		return nil
	}
	return closeWithin(s.ws, closeWait)
}
