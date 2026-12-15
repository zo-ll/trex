// Package session connects to a Rex server, and finds, creates and recovers
// sessions there.
package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// version is set by the Makefile.
var version = "dev"

// Version returns the version of trex, which it also tells the server.
func Version() string { return version }

// ShellFlavor is the kind of block that runs a shell.
const ShellFlavor = "com.superlogical.terminal.shell"

// NewShell is the layout node for a new shell, which starts in the folder cwd
// and with the colors theme, as set_theme takes them. Empty ones are left to
// the server.
func NewShell(cwd string, theme map[string]any) map[string]any {
	opts := map[string]any{}
	if cwd != "" {
		opts["cwd"] = cwd
	}
	if theme != nil {
		opts["theme"] = theme
	}
	return map[string]any{"block": map[string]any{"flavor": ShellFlavor, "options": opts}}
}

// Dial connects to the server. With autostart, if the personal server is
// not running, it starts it first, as the rex CLI does, because the server
// exits on its own once it has no sessions.
func Dial(ctx context.Context, sock, token string, autostart bool) (*rexapi.Control, error) {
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

// Pick finds the session named label, or the first session, creating
// one if there is none.
func Pick(ctx context.Context, c *rexapi.Control, label string) (string, error) {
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
	if label == "" {
		var labels []string
		for _, s := range list.Sessions {
			labels = append(labels, s.Label)
		}
		label = FreeNumber(labels)
	}
	req := map[string]any{"label": label, "initial_windows": []any{map[string]any{"layout": NewShell("", nil)}}}
	var created struct {
		SessionID string `json:"session_id"`
	}
	if err := c.Call(ctx, "session.create", req, &created); err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return created.SessionID, nil
}

// Enter attaches to session sid, which the user asked for, and returns its view.
// A session can have no windows: the server keeps one whose last pane closed,
// also over a restart. Enter then opens a window with a new shell in it. An empty
// theme leaves the colors to the server.
func Enter(ctx context.Context, c Caller, sid string, theme map[string]any) (*rexapi.View, error) {
	v, err := Attach(ctx, c, sid)
	if err != nil || len(v.Windows) > 0 {
		return v, err
	}
	req := map[string]any{"session_id": sid, "layout": NewShell("", theme)}
	if err := c.Call(ctx, "session.new_window", req, nil); err != nil {
		return nil, fmt.Errorf("new window: %w", err)
	}
	v = &rexapi.View{}
	if err := c.Call(ctx, "session.view", map[string]any{"session_id": sid}, v); err != nil {
		return nil, err
	}
	return v, nil
}

// NumberName returns FreeNumber for the sessions on the server.
func NumberName(ctx context.Context, c Caller) (string, error) {
	var list struct {
		Sessions []struct {
			Label string `json:"label"`
		} `json:"sessions"`
	}
	if err := c.Call(ctx, "session.list", map[string]any{}, &list); err != nil {
		return "", err
	}
	var labels []string
	for _, s := range list.Sessions {
		labels = append(labels, s.Label)
	}
	return FreeNumber(labels), nil
}

// FreeNumber is the name for a new session that the user did not name: the
// lowest number from 0 that no session has as its label, as in tmux.
func FreeNumber(labels []string) string {
	n := 0
	for slices.Contains(labels, strconv.Itoa(n)) {
		n++
	}
	return strconv.Itoa(n)
}

// Caller sends a request to the server and waits for the answer.
type Caller interface {
	Call(ctx context.Context, method string, payload, out any) error
}

// WatchAll makes the server send the client the events of all sessions, also of
// the sessions that it is not attached to. A connection cannot stop this again,
// and a resumed client keeps it.
func WatchAll(ctx context.Context, c Caller) error {
	return c.Call(ctx, "session.attach_all", map[string]any{"event_scope": "all"}, nil)
}

// Recover makes a reconnected client usable again. A client that is
// not attached (attach is true) attaches to the session again, and calls
// WatchAll. Every client then reads the view: the
// server can resume a client whose session was destroyed meanwhile, and only
// the view tells. gone reports a session that no longer exists; err is a
// failure worth another reconnect, such as the connection dropping again.
func Recover(ctx context.Context, c Caller, sid string, attach bool) (v *rexapi.View, gone bool, err error) {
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
		// A new client gets the events of all sessions again. Without them,
		// trex still shows the session, so an error does not count.
		_ = WatchAll(ctx, c)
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

// Next attaches to the first session other than old that has a window, and not
// the pane that trex runs in. It returns a nil view if there is none, and then
// ErrSelf if only that pane kept it from a session. It stays attached to the
// sessions in keep.
func Next(ctx context.Context, c Caller, old string, keep ...string) (string, *rexapi.View, error) {
	var list struct {
		Sessions []struct {
			ID string `json:"session_id"`
		} `json:"sessions"`
	}
	if c.Call(ctx, "session.list", map[string]any{}, &list) != nil {
		return "", nil, nil
	}
	var self error
	for _, s := range list.Sessions {
		if s.ID == old {
			continue
		}
		v, err := Attach(ctx, c, s.ID)
		if errors.Is(err, ErrSelf) {
			self = err
		}
		if err != nil {
			continue // it may have closed meanwhile
		}
		if len(v.Windows) > 0 {
			return s.ID, v, nil
		}
		if !slices.Contains(keep, s.ID) {
			_ = c.Call(ctx, "session.detach", map[string]any{"session_id": s.ID}, nil)
		}
	}
	return "", nil, self
}
