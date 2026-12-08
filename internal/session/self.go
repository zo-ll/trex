package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/zo-ll/trex/internal/rexapi"
)

// ErrSelf is why trex does not show a session.
var ErrSelf = errors.New("trex runs in a pane of this session, and cannot show itself")

// Attach attaches to session sid and returns its view. It fails with ErrSelf if
// the session has the pane that trex runs in. There, trex would draw its own
// output, and type each key to itself, without end.
func Attach(ctx context.Context, c Caller, sid string) (*rexapi.View, error) {
	var att struct {
		View rexapi.View `json:"view"`
	}
	req := map[string]any{"session_id": sid}
	if err := c.Call(ctx, "session.attach", req, &att); err != nil {
		return nil, err
	}
	if hasSelf(ctx, c, sid) {
		_ = c.Call(ctx, "session.detach", req, nil)
		return nil, ErrSelf
	}
	return &att.View, nil
}

// hasSelf reports whether session sid has the pane that trex runs in. The server
// tells only an attached client.
func hasSelf(ctx context.Context, c Caller, sid string) bool {
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return false
	}
	var p struct {
		Child *struct {
			PID int `json:"pid"`
		} `json:"child"`
	}
	req := map[string]any{"session_id": sid, "block_id": block, "args": map[string]any{}}
	if c.Call(ctx, rexapi.TerminalCreator+".process", req, &p) != nil || p.Child == nil {
		return false // the pane is in another session, or gone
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
