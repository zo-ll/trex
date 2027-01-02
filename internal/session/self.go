package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// ErrSelf is why trex does not show a session.
var ErrSelf = errors.New("trex cannot show the session of the pane that it runs in")

// Attach attaches to session sid and returns its view. It fails with ErrSelf if
// HasSelf is true for the view.
func Attach(ctx context.Context, c Caller, sid string) (*rexapi.View, error) {
	var att struct {
		View rexapi.View `json:"view"`
	}
	req := map[string]any{"session_id": sid}
	if err := c.Call(ctx, "session.attach", req, &att); err != nil {
		return nil, err
	}
	if HasSelf(ctx, c, sid, &att.View) {
		_ = c.Call(ctx, "session.detach", req, nil)
		return nil, ErrSelf
	}
	return &att.View, nil
}

// HasSelf reports whether v, the view of session sid, has the pane that trex runs
// in. There, trex would draw its own output, and type each key to itself, without
// end. The client must be attached to the session.
//
// The pane can also come later to a session that trex shows: an undo brings it
// back, or another client moves it. So each new view needs this check.
func HasSelf(ctx context.Context, c Caller, sid string, v *rexapi.View) bool {
	block := SelfBlock()
	if block == "" || !slices.ContainsFunc(v.Windows, func(w rexapi.Window) bool { return slices.Contains(w.Blocks(), block) }) {
		return false
	}
	return IsSelf(ctx, c, sid, block)
}

// InPane reports whether trex runs in a pane of the server of c. Its output,
// such as a notification, then goes to that pane, not to a host terminal.
// A trex that a new session starts can run before session.list shows that
// session, so InPane tries again for some seconds while it finds no session
// with the block.
func InPane(ctx context.Context, c Caller) bool {
	block := SelfBlock()
	if block == "" {
		return false
	}
	for range 20 {
		in, found := inPane(ctx, c, block)
		if found {
			return in
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(250 * time.Millisecond):
		}
	}
	return false
}

// ServerMark returns a short name that only the server of c has, or "" if it does
// not tell.
func ServerMark(ctx context.Context, c Caller) string {
	var s struct {
		Instance string `json:"instance_id"`
	}
	_ = c.Call(ctx, "server.status", map[string]any{}, &s)
	mark, _, _ := strings.Cut(s.Instance, "-")
	return mark
}

// inPane reports whether trex runs in block, and whether a session has block.
func inPane(ctx context.Context, c Caller, block string) (in, found bool) {
	var list struct {
		Sessions []struct {
			ID string `json:"session_id"`
		} `json:"sessions"`
	}
	if c.Call(ctx, "session.list", map[string]any{}, &list) != nil {
		return false, false
	}
	for _, s := range list.Sessions {
		var v rexapi.View
		if c.Call(ctx, "session.view", map[string]any{"session_id": s.ID}, &v) != nil {
			continue
		}
		if slices.ContainsFunc(v.Windows, func(w rexapi.Window) bool { return slices.Contains(w.Blocks(), block) }) {
			return IsSelf(ctx, c, s.ID, block), true
		}
	}
	return false, false
}

// SelfBlock returns the block in REX_BLOCK: the pane that trex can run in, or
// "". IsSelf tells whether trex runs there.
func SelfBlock() string { return os.Getenv("REX_BLOCK") }

// IsSelf reports whether trex runs in block of session sid. Then the output of
// trex, such as its notifications, comes back from the server as events of
// that block.
func IsSelf(ctx context.Context, c Caller, sid, block string) bool {
	var p struct {
		Child *struct {
			PID int `json:"pid"`
		} `json:"child"`
	}
	req := map[string]any{"session_id": sid, "block_id": block, "args": map[string]any{}}
	if c.Call(ctx, rexapi.TerminalCreator+".process", req, &p) != nil || p.Child == nil {
		return false
	}
	// A terminal that was started from a pane has its REX_BLOCK too, but not
	// its tty.
	own := tty("self")
	return own != "" && own == tty(fmt.Sprint(p.Child.PID))
}

// tty returns the number of the terminal of a process, or "".
func tty(pid string) string {
	b, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return ""
	}
	// The name before the last ) can have spaces. After it come the state, the
	// parent, the group, the session and the tty.
	stat := string(b)
	f := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(f) < 5 || f[4] == "0" {
		return ""
	}
	return f[4]
}
