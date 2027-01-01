package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// openURLAction is the action that `rex open` and $BROWSER (rex-open) ask for.
const openURLAction = "client.url.open"

// openWait is how long trex watches the opener for a failure. Some openers run
// until the browser closes, so one that still runs then counts as a success.
// It is well below the 10 seconds that `rex open` waits for the answer.
const openWait = 2 * time.Second

// openSchemes holds the schemes of the links that trex opens. A program in a
// pane chooses the link, so a scheme that can start any other app is not here.
var openSchemes = []string{"http", "https", "mailto"}

// The action reports on the status line when a key runs it. init breaks the
// cycle of the table of actions and the functions that read it.
func init() {
	actions[openURLAction] = action{"Open URL", func(a *app, args map[string]any) {
		a.openURL(args, func(err error) {
			if err != nil {
				a.status("open: " + err.Error())
			}
		})
	}}
}

// errURL is the error of a link that trex does not open.
type errURL struct{ error }

// openURL opens the link args["url"] on this machine, and then runs then with
// the error on the main loop.
func (a *app) openURL(args map[string]any, then func(error)) {
	link, _ := args["url"].(string)
	link, err := checkURL(link)
	if err != nil {
		then(errURL{err})
		return
	}
	a.later(func(context.Context, *rexapi.Control) func() {
		err := startOpener(link, openWait)
		return func() { then(err) }
	})
}

// checkURL returns link as the opener gets it, or why trex does not open it.
// The scheme is in lowercase: xdg-open finds no browser for HTTPS.
func checkURL(link string) (string, error) {
	if link == "" {
		return "", errors.New("no URL")
	}
	u, err := url.Parse(link)
	switch {
	case err != nil || strings.HasPrefix(link, "-"):
		return "", fmt.Errorf("%q is not a URL", link)
	case u.Scheme == "":
		return "", fmt.Errorf("%q has no scheme, such as https:", link)
	case !slices.Contains(openSchemes, u.Scheme):
		return "", fmt.Errorf("trex does not open %s: links, only %s", u.Scheme, strings.Join(openSchemes, ", "))
	case u.Scheme != "mailto" && u.Host == "":
		return "", fmt.Errorf("%q has no host", link)
	}
	return u.Scheme + link[len(u.Scheme):], nil
}

// openerReasons explains the exit codes of xdg-open, from its manual. trex does
// not read what the opener prints: the browser gets the same output, and would
// lose it when trex ends.
var openerReasons = map[int]string{
	3: " (found no browser or other app for the link; is there a display?)",
	4: " (the app for the link failed)",
}

// startOpener gives link to the program that opens links on this machine, and
// watches it for wait. The opener gets a session of its own and no terminal, so
// it cannot write on the screen of trex, and the browser stays when trex ends.
func startOpener(link string, wait time.Duration) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, link)
	cmd.Env = openerEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }() // also after wait, so that no zombie stays
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("%s: %w%s", name, err, openerReasons[cmd.ProcessState.ExitCode()])
		}
	case <-time.After(wait):
	}
	return nil
}

// openerEnv returns env without a BROWSER that is rex-open: xdg-open can run
// $BROWSER, which would ask trex to open the same link again, without end.
func openerEnv(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(v string) bool {
		browser, ok := strings.CutPrefix(v, "BROWSER=")
		return ok && slices.ContainsFunc(strings.FieldsFunc(browser, func(r rune) bool { return r == ':' || r == ' ' }),
			func(f string) bool { return filepath.Base(f) == "rex-open" || filepath.Base(f) == "rex" })
	})
}
