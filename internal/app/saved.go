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
	"strings"
	"syscall"
	"time"

	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// The user can save the windows, panes, folders and programs of a session under
// its label, and create the session from that again at any time, also after the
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

// flock locks f for this trex until it closes f. If another one has the lock, it
// waits for it, or without wait returns errLocked. With an error, it closes f.
func flock(f *os.File, wait bool) error {
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	err := error(syscall.EINTR)
	for err == syscall.EINTR {
		err = syscall.Flock(int(f.Fd()), how)
	}
	if err == nil {
		return nil
	}
	f.Close()
	if err == syscall.EWOULDBLOCK {
		return errLocked
	}
	return fmt.Errorf("lock %s: %w", f.Name(), err)
}

// lockRestore lets one trex restore at a time. It locks the folder of the
// server's socket, which all clients of the server have, whatever their state
// folder is, and which needs no new file.
func lockRestore(sock string) (*os.File, error) {
	f, err := os.Open(filepath.Dir(sock))
	if err != nil {
		return nil, err
	}
	return f, flock(f, false)
}

var errLocked = errors.New("trex still restores another session")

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
	if err := flock(lock, true); err != nil {
		return err
	}
	defer lock.Close()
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
//
// A program that Rex does not trust starts only if the user says yes. With no,
// its pane gets only a shell.
func (a *app) restoreSession() {
	a.pickSaved("Restore session", func(label string, s session.Saved) {
		names := s.Untrusted()
		if len(names) == 0 {
			a.restoreSaved(label, s, "")
			return
		}
		// The count comes first: a narrow question box can cut off the names.
		q := fmt.Sprintf("Start %d programs that Rex does not trust: %s?", len(names), strings.Join(names, ", "))
		if len(names) == 1 {
			q = "Start 1 program that Rex does not trust: " + names[0] + "?"
		}
		a.open(&widget.Confirm{Question: q}, func(ok bool) {
			if !ok {
				s = s.WithoutUntrusted()
			}
			a.restoreSaved(label, s, "")
		})
	})
}

// restoreSaved restores s. The user agreed to replace the session agreed, or
// none if it is "". The sessions can change while the question is open, so trex
// looks again after the answer, and asks again about another session.
//
// It runs off the main loop, under a lock, so that two clients do not replace the
// same session. It goes on when the user detaches, and Run waits for it, so that
// a detach leaves no unfinished session.
func (a *app) restoreSaved(label string, s session.Saved, agreed string) {
	c, theme := a.c, a.theme
	a.restores.Add(1)
	go func() {
		defer a.restores.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(a.ctx), 30*time.Second)
		defer cancel()
		fail := func(err error) { a.onMain(func() { a.status("restore session: " + err.Error()) }) }

		lock, err := lockRestore(a.sock)
		if err != nil {
			fail(err)
			return
		}
		defer lock.Close()
		old, err := labeled(ctx, c, label)
		if err != nil {
			fail(err)
			return
		}
		if old != "" && old != agreed {
			a.onMain(func() {
				a.confirm("Replace session "+label+"? Its programs end.", func() { a.restoreSaved(label, s, old) })
			})
			return
		}

		// The user can enter the new session and leave it before it is complete. So
		// that this does not detach the restore, or the other way round, the restore
		// has a connection of its own.
		own, err := session.Dial(ctx, a.sock, "", false)
		if err != nil {
			fail(err)
			return
		}
		defer own.Close()
		// The session gets its label at the end, when the old one is gone.
		sid, v, err := session.Restore(ctx, own, &s, theme)
		if err != nil {
			fail(err)
			return
		}
		if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
			fail(fmt.Errorf("%s is complete, but trex cannot show it: %w", v.Label, err))
			return
		}
		// Someone can give the label to another session meanwhile. The user did
		// not agree to replace that one.
		now, err := labeled(ctx, c, label)
		if err == nil && now != "" && now != old {
			err = errors.New("another session got the name " + label + " meanwhile")
		}
		if err != nil {
			// Another client can use the new session by now, so it stays, with the
			// label that the server gave it.
			a.onMain(func() {
				a.enterSession(sid, v)
				a.status("restored as " + v.Label + ": " + err.Error())
			})
			return
		}
		old = now // "" if it is gone or has another label
		v.Label = label
		a.onMain(func() {
			// A detach from old would end the panes that the user closed there
			// and can still bring back. An undoable destroy keeps them.
			if left := a.showSession(sid, v); left != "" && left != old {
				a.leaveSession(left)
			}
			if names := s.Untypable(); len(names) > 0 {
				a.status("not started, a control character in the command: " + strings.Join(names, ", "))
			}
		})
		if old != "" {
			if err := destroyLabeled(ctx, c, old, label); err != nil {
				a.onMain(func() { a.status("the old session still runs: " + err.Error()) })
			}
		}
		if label != "" {
			if err := own.Call(ctx, "session.set_label", map[string]any{"session_id": sid, "label": label}, nil); err != nil {
				fail(err)
			}
		}
	}()
}

// labeled returns the session with the label, or "". Labels can repeat, and trex
// does not choose one of several.
func labeled(ctx context.Context, c *rexapi.Control, label string) (string, error) {
	var list struct {
		Sessions []struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		} `json:"sessions"`
	}
	if err := c.Call(ctx, "session.list", map[string]any{}, &list); err != nil {
		return "", err
	}
	id := ""
	for _, r := range list.Sessions {
		if r.Label != label {
			continue
		}
		if id != "" {
			return "", errors.New("several sessions have the name " + label + ": rename or destroy the others first")
		}
		id = r.ID
	}
	return id, nil
}

// onMain runs f on the main loop and waits for it. It does nothing once trex
// quits.
func (a *app) onMain(f func()) {
	done := make(chan struct{})
	select {
	case a.laterCh <- func() { f(); close(done) }:
		<-done
	case <-a.quitting:
	case <-a.ctx.Done():
	}
}

// destroyLabeled destroys session sid, if it still has the label that the user
// agreed to. The user can undo it. Only an attached client may destroy a session.
func destroyLabeled(ctx context.Context, c *rexapi.Control, sid, label string) error {
	var att struct {
		View rexapi.View `json:"view"`
	}
	req := map[string]any{"session_id": sid}
	err := c.Call(ctx, "session.attach", req, &att)
	if err == nil && att.View.Label != label {
		return errors.New("its name is now " + att.View.Label)
	}
	if err == nil {
		err = c.Call(ctx, "session.destroy", undoable(req), nil)
	}
	var e *rexapi.Error
	if errors.As(err, &e) && e.Code == "session_not_found" {
		return nil
	}
	return err
}
