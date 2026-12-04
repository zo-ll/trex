package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/zo-ll/trex/rexapi"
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
			v, gone, err := recoverSession(context.Background(), f, "session:test", c.attach)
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

// The UI loop only switches to a recovered connection; a gone session
// ends trex with a clear reason.
func TestFinishReconnectQuitsWhenSessionGone(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.reconnecting = true
	a.finishReconnect(reconnResult{c: &rexapi.Control{}, gone: true})
	if a.quit != "session closed while disconnected" {
		t.Fatalf("quit = %q", a.quit)
	}
	if a.reconnecting {
		t.Fatal("still reconnecting")
	}
}

// liveFake is a fakeServer whose connection can be lost, and whose answers
// can fail a number of times before they succeed.
type liveFake struct {
	fakeServer
	lost      chan struct{}
	failFirst int // fail this many calls with a timeout first
}

func (f *liveFake) Lost() <-chan struct{} { return f.lost }

func (f *liveFake) Call(ctx context.Context, method string, payload, out any) error {
	if f.failFirst > 0 {
		f.failFirst--
		f.called = append(f.called, method)
		return context.DeadlineExceeded
	}
	return f.fakeServer.Call(ctx, method, payload, out)
}

// A slow view answer after a resume must be retried on the same
// connection: closing it would end the client the server just resumed.
func TestRecoverOnRetriesOnTheSameConnection(t *testing.T) {
	f := &liveFake{lost: make(chan struct{}), failFirst: 2,
		fakeServer: fakeServer{results: map[string]string{"session.view": viewJSON}}}
	v, gone, err := recoverOn(context.Background(), f, "session:test", false, time.Millisecond)
	if err != nil || gone || v == nil || v.Revision != 9 {
		t.Fatalf("v=%+v gone=%v err=%v", v, gone, err)
	}
	if len(f.called) != 3 {
		t.Fatalf("called %v, want three view calls", f.called)
	}
}

// Only a lost connection ends the retries, so the caller can dial again.
func TestRecoverOnStopsWhenConnectionLost(t *testing.T) {
	f := &liveFake{lost: make(chan struct{}), failFirst: 1 << 30}
	close(f.lost)
	_, _, err := recoverOn(context.Background(), f, "session:test", false, time.Millisecond)
	if err == nil {
		t.Fatal("no error after the connection was lost")
	}
}
