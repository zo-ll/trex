package session

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

// fakeServer answers Call per method with an error or a JSON result, and
// records the methods called.
type fakeServer struct {
	errs    map[string]error
	results map[string]string
	called  []string
}

func (f *fakeServer) Call(_ context.Context, method string, _, out any) error {
	f.called = append(f.called, method)
	if err := f.errs[method]; err != nil {
		return err
	}
	if r, ok := f.results[method]; ok && out != nil {
		return json.Unmarshal([]byte(r), out)
	}
	return nil
}

var (
	errGone    = &rexapi.Error{Code: "session_not_found", Status: 404}
	errDropped = errors.New("control connection closed")
	viewJSON   = `{"revision": 9, "session_id": "session:test"}`
)

func TestRecoverSession(t *testing.T) {
	cases := []struct {
		name       string
		attach     bool
		errs       map[string]error
		wantGone   bool
		wantErr    bool
		wantCalled []string
	}{
		{"resumed client reads the view", false, nil, false, false,
			[]string{"session.view"}},
		{"resumed client, session destroyed meanwhile", false,
			map[string]error{"session.view": errGone}, true, false,
			[]string{"session.view"}},
		{"new client attaches first", true, nil, false, false,
			[]string{"session.attach", "session.view"}},
		{"new client, session gone", true,
			map[string]error{"session.attach": errGone}, true, false,
			[]string{"session.attach"}},
		{"connection drops during attach: retry", true,
			map[string]error{"session.attach": errDropped}, false, true,
			[]string{"session.attach"}},
		{"connection drops during view: retry", false,
			map[string]error{"session.view": errDropped}, false, true,
			[]string{"session.view"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeServer{errs: c.errs, results: map[string]string{"session.view": viewJSON}}
			v, gone, err := Recover(context.Background(), f, "session:test", c.attach)
			if gone != c.wantGone || (err != nil) != c.wantErr {
				t.Fatalf("gone=%v err=%v, want gone=%v err=%v", gone, err, c.wantGone, c.wantErr)
			}
			if !gone && err == nil && (v == nil || v.Revision != 9) {
				t.Fatalf("view not returned: %+v", v)
			}
			if len(f.called) != len(c.wantCalled) {
				t.Fatalf("called %v, want %v", f.called, c.wantCalled)
			}
			for i := range f.called {
				if f.called[i] != c.wantCalled[i] {
					t.Fatalf("called %v, want %v", f.called, c.wantCalled)
				}
			}
		})
	}
}

// New shells must carry DOTFILES_NO_AUTO_TMUX=1: the user's bashrc then
// skips attaching tmux inside a Rex pane (see their Dotfiles).
func TestNewBlockOptsOutOfAutoTmux(t *testing.T) {
	opts := NewShell("", nil)["block"].(map[string]any)["options"].(map[string]any)
	if env := opts["env"].(map[string]any); env["DOTFILES_NO_AUTO_TMUX"] != "1" {
		t.Fatalf("env = %v", env)
	}
}

// A session that the user did not name gets the lowest free number from 0.
func TestFreeNumber(t *testing.T) {
	for _, c := range []struct {
		labels []string
		want   string
	}{
		{nil, "0"},
		{[]string{"default", "work"}, "0"},
		{[]string{"0", "1"}, "2"},
		{[]string{"1", "0", "3"}, "2"}, // a gap after a destroy is used again
		{[]string{"00", "-1", " 0"}, "0"},
	} {
		if got := FreeNumber(c.labels); got != c.want {
			t.Errorf("FreeNumber(%q) = %q, want %q", c.labels, got, c.want)
		}
	}
}

func TestNumberName(t *testing.T) {
	f := &fakeServer{results: map[string]string{"session.list": `{"sessions": [{"label": "0"}, {"label": "main"}]}`}}
	if got, err := NumberName(context.Background(), f); got != "1" || err != nil {
		t.Errorf("NumberName = %q, %v; want 1", got, err)
	}
	f = &fakeServer{errs: map[string]error{"session.list": errDropped}}
	if _, err := NumberName(context.Background(), f); err == nil {
		t.Error("NumberName hides a failed list")
	}
}
