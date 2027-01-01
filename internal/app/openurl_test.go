package app

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// fakeOpener makes script the only program that can open links, so that no test
// opens a browser. It returns the folder where the script runs.
func fakeOpener(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if script != "" {
		for _, name := range []string{"xdg-open", "open"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\ncd '"+dir+"'\n"+script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

// runLater runs the main loop part of the work that a started.
func runLater(t *testing.T, a *app) {
	t.Helper()
	select {
	case then := <-a.laterCh:
		then()
	case <-time.After(10 * time.Second):
		t.Fatal("the opener did not report")
	}
}

// A request to open a link is answered with what became of it. It works for any
// pane and session and under a dialog, and changes none of them.
func TestOpenURLRequests(t *testing.T) {
	const record = `printf '%s|' "$#" "$@" > got`
	const page = "https://example.com/a?b=1&c=$(id);'x'"
	me := os.Getuid()
	cases := []struct {
		name, script, url, session, block string
		uid                               int
		modal                             bool
		code, message                     string // of the error, or "" for done
		opened                            string // what the opener gets, if not url
	}{
		{name: "opens", script: record, url: page, uid: me},
		{name: "mail", script: record, url: "mailto:a@example.com", uid: me},
		{name: "uppercase scheme", script: record, url: "HTTPS://Example.com/A", opened: "https://Example.com/A", uid: me},
		{name: "pane without focus", script: record, url: page, block: "right", uid: me},
		{name: "other session", script: record, url: page, session: "session:other", block: "far", uid: me},
		{name: "dialog open", script: record, url: page, modal: true, uid: me},
		{name: "other user", script: record, url: page, uid: me + 1, code: "refused", message: "own user"},
		{name: "opener fails", script: "exit 3", url: page, uid: me, code: "internal", message: "exit status 3 (found no browser"},
		{name: "no opener", url: page, uid: me, code: "internal", message: "not found"},
		{name: "empty", script: record, uid: me, code: "refused", message: "no URL"},
		{name: "no scheme", script: record, url: "example.com", uid: me, code: "refused", message: "no scheme"},
		{name: "option", script: record, url: "--help", uid: me, code: "refused", message: "not a URL"},
		{name: "option with a scheme", script: record, url: "-x:https://example.com", uid: me, code: "refused", message: "not a URL"},
		{name: "file", script: record, url: "file:///etc/passwd", uid: me, code: "refused", message: "file: links"},
		{name: "no host", script: record, url: "https:foo", uid: me, code: "refused", message: "no host"},
		{name: "control character", script: record, url: "https://example.com/\x1b[2J", uid: me, code: "refused", message: "not a URL"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := fakeOpener(t, c.script)
			a, log := testApp(t, twoPanes(), "left")
			a.laterCh = make(chan func())
			if c.modal {
				a.confirm("Close?", func() {})
			}
			modal := a.modal
			link := strings.ReplaceAll(fmt.Sprintf("%q", c.url), `\x1b`, `\u001b`)
			a.handleEvent(rexapi.Event{Type: "client_perform_requested", Payload: []byte(fmt.Sprintf(
				`{"call_id":"7","action":"client.url.open","args":{"url":%s},"session_id":%q,"block_id":%q,"requester":{"principal":{"kind":"peer","uid":%d}}}`,
				link, c.session, c.block, c.uid))})
			if len(*log) == 0 {
				runLater(t, a)
			}
			if len(*log) != 1 || (*log)[0].method != "client.reply" || (*log)[0].payload["call_id"] != "7" {
				t.Fatalf("sent %v, want one client.reply", *log)
			}
			e, _ := (*log)[0].payload["error"].(map[string]any)
			code, _ := e["code"].(string)
			message, _ := e["message"].(string)
			if code != c.code || !strings.Contains(message, c.message) {
				t.Fatalf("answered %q %q, want %q %q", code, message, c.code, c.message)
			}
			if a.modal != modal || a.focusedBlock() != "left" || a.sid != "session:test" {
				t.Fatal("the link changed the dialog, the focus or the session")
			}
			got, _ := os.ReadFile(filepath.Join(dir, "got"))
			want := ""
			if c.code == "" {
				want = "1|" + cmp.Or(c.opened, c.url) + "|"
			}
			if string(got) != want {
				t.Fatalf("the opener got %q, want %q", got, want)
			}
		})
	}
}

// An opener that runs as long as the browser counts as a success.
func TestOpenerThatStaysIsASuccess(t *testing.T) {
	fakeOpener(t, "exec /bin/sleep 1")
	start := time.Now()
	if err := startOpener("https://example.com", 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 900*time.Millisecond {
		t.Fatalf("waited %v for the opener", d)
	}
}

// A key that opens a link shows a failure on the status line.
func TestOpenURLKeyShowsFailure(t *testing.T) {
	fakeOpener(t, "")
	a, _ := testApp(t, twoPanes(), "left")
	a.laterCh = make(chan func())
	actions[openURLAction].run(a, map[string]any{"url": "https://example.com"})
	runLater(t, a)
	if !strings.Contains(a.msg, "not found") {
		t.Fatalf("status %q", a.msg)
	}
	actions[openURLAction].run(a, nil)
	if a.msg != "open: no URL" {
		t.Fatalf("status %q", a.msg)
	}
}

// The opener must not get rex-open as the browser: it would ask trex again.
func TestOpenerEnvHasNoRexOpen(t *testing.T) {
	got := openerEnv([]string{"A=1", "BROWSER=/usr/bin/rex-open", "BROWSER=rex open", "BROWSER=firefox:rex-open", "BROWSER=firefox"})
	if want := []string{"A=1", "BROWSER=firefox"}; !slices.Equal(got, want) {
		t.Fatalf("env %v, want %v", got, want)
	}
}
