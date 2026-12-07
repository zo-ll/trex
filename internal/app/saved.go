package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// The user can save the windows, panes and folders of a session under its
// label, and create the session from that again at any time, also after the
// server lost it.

var errNoHome = errors.New("no home folder")

// loadSaved reads the saved sessions, by label. Unlike the visits, the user
// made them, so a file that trex cannot read is an error: a save would replace it.
func loadSaved(path string) (map[string]session.Saved, error) {
	if path == "" {
		return nil, errNoHome
	}
	saved := map[string]session.Saved{}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return saved, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &saved); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return saved, nil
}

// changeSaved changes the file with the saved sessions. A lock keeps another
// trex from a change at the same time, which would lose one of the two. The lock
// is a file of its own, because writeState replaces the other one.
func (a *app) changeSaved(change func(map[string]session.Saved)) error {
	if a.savedFile == "" {
		return errNoHome
	}
	if err := os.MkdirAll(filepath.Dir(a.savedFile), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(a.savedFile+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // also unlocks
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
		if err == nil {
			break
		}
		if err != syscall.EINTR {
			return fmt.Errorf("lock %s: %w", lock.Name(), err)
		}
	}
	saved, err := loadSaved(a.savedFile)
	if err != nil {
		return err
	}
	change(saved)
	b, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	return writeState(a.savedFile, b)
}

// saveSession saves the current session. It replaces an earlier save with the
// same label.
func (a *app) saveSession() {
	sid := a.sid
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		label, s, err := session.Save(ctx, c, sid)
		return func() {
			if err == nil {
				err = a.changeSaved(func(saved map[string]session.Saved) { saved[label] = *s })
			}
			if err != nil {
				a.status("save session: " + err.Error())
				return
			}
			a.status("saved session " + label)
		}
	})
}

// pickSaved lists the saved sessions in a picker, and runs then with the one
// that the user picks.
func (a *app) pickSaved(title string, then func(label string, s session.Saved)) {
	saved, err := loadSaved(a.savedFile)
	if err != nil {
		a.status("saved sessions: " + err.Error())
		return
	}
	if len(saved) == 0 {
		a.status("no saved sessions")
		return
	}
	p := &widget.Picker{Title: title}
	labels := map[string]string{}
	for i, label := range slices.Sorted(maps.Keys(saved)) {
		windows := "1 window"
		if n := len(saved[label].Windows); n != 1 {
			windows = fmt.Sprintf("%d windows", n)
		}
		item := fmt.Sprintf("%d  %s  (%s)", i+1, label, windows)
		p.Items = append(p.Items, item)
		labels[item] = label
	}
	a.open(p, func(ok bool) {
		if ok {
			label := labels[p.Choice()]
			then(label, saved[label])
		}
	})
}

// deleteSaved deletes a saved session. A session that runs stays.
func (a *app) deleteSaved() {
	a.pickSaved("Delete saved session", func(label string, _ session.Saved) {
		if err := a.changeSaved(func(saved map[string]session.Saved) { delete(saved, label) }); err != nil {
			a.status("delete saved session: " + err.Error())
			return
		}
		a.status("deleted saved session " + label)
	})
}

// restoreSession creates a saved session again and switches to it. If a session
// with its label runs, trex asks first, and then replaces that one.
func (a *app) restoreSession() {
	a.pickSaved("Restore session", func(label string, s session.Saved) { a.restoreSaved(label, s, "") })
}

// restoreSaved restores s. The user agreed to replace the session agreed, or
// none if it is "". The sessions can change while the question is open, so trex
// looks again after the answer, and asks again about another session.
func (a *app) restoreSaved(label string, s session.Saved, agreed string) {
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var list struct {
			Sessions []struct {
				ID    string `json:"session_id"`
				Label string `json:"label"`
			} `json:"sessions"`
		}
		err := c.Call(ctx, "session.list", map[string]any{}, &list)
		return func() {
			if err != nil {
				a.status("restore session: " + err.Error())
				return
			}
			var old []string
			for _, r := range list.Sessions {
				if r.Label == label {
					old = append(old, r.ID)
				}
			}
			switch {
			case len(old) == 0:
				a.createSaved(label, s, "")
			case len(old) > 1:
				a.status("several sessions have the name " + label + ": rename or destroy the others first")
			case old[0] == agreed:
				a.createSaved(label, s, agreed)
			default:
				a.confirm("Replace session "+label+"? Its programs end.", func() { a.restoreSaved(label, s, old[0]) })
			}
		}
	})
}

// createSaved creates a session from s, switches to it, and then destroys the
// session old, if there is one. If it cannot create the session, old stays.
func (a *app) createSaved(label string, s session.Saved, old string) {
	theme := a.theme
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		sid, v, err := session.Restore(ctx, c, label, &s, theme)
		return func() {
			if err != nil {
				a.status("restore session: " + err.Error())
				return
			}
			// A detach from old would end the panes that the user closed there
			// and can still bring back. An undoable destroy keeps them.
			if left := a.showSession(sid, v); left != "" && left != old {
				a.leaveSession(left)
			}
			if old != "" {
				a.destroyReplaced(old, label)
			}
		}
	})
}

// destroyReplaced destroys session old, which trex does not show any more, if it
// still has the label that the user agreed to. The user can undo it. Only an
// attached client may destroy a session.
func (a *app) destroyReplaced(old, label string) {
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var att struct {
			View rexapi.View `json:"view"`
		}
		req := map[string]any{"session_id": old}
		err := c.Call(ctx, "session.attach", req, &att)
		if err == nil && att.View.Label != label {
			err = errors.New("its name is now " + att.View.Label)
		} else if err == nil {
			err = c.Call(ctx, "session.destroy", undoable(req), nil)
		}
		return func() {
			var e *rexapi.Error
			if err == nil || errors.As(err, &e) && e.Code == "session_not_found" {
				return
			}
			a.status("the old session still runs: " + err.Error())
			if old != a.sid {
				a.leaveSession(old)
			}
		}
	})
}
