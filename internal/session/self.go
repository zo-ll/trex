package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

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
