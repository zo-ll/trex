//go:build integration

// Integration tests need a running personal Rex server:
//
//	rex server start
//	go test -tags integration ./rexapi
package rexapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// counterSession creates a throwaway session whose only block prints
// increasing numbers.
func counterSession(t *testing.T, ctx context.Context, c *Control) (sid, bid string) {
	t.Helper()
	return scriptSession(t, ctx, c, "i=0; while :; do echo n$i; i=$((i+1)); sleep 0.01; done")
}

// scriptSession creates a throwaway session whose only block runs script
// with sh directly, so no shell startup files run, and attaches c to it.
func scriptSession(t *testing.T, ctx context.Context, c *Control, script string) (sid, bid string) {
	t.Helper()
	var created struct {
		SessionID      string `json:"session_id"`
		InitialWindows []struct {
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	err := c.Call(ctx, "session.create", map[string]any{
		"label": "trex-integration",
		"initial_windows": []any{map[string]any{"layout": map[string]any{"block": map[string]any{
			"flavor":  "com.superlogical.terminal.shell",
			"options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c", script}},
		}}}},
	}, &created)
	if err != nil {
		t.Fatal(err)
	}
	sid, bid = created.SessionID, created.InitialWindows[0].BlockIDs[0]
	t.Cleanup(func() {
		// The test may have closed or dropped c by now: use a new connection.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if c2, err := Dial(ctx, DefaultSocket(), "trex-test-cleanup", "0", ""); err == nil {
			if err := c2.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err == nil {
				if err := c2.Call(ctx, "session.destroy", map[string]any{"session_id": sid}, nil); err != nil {
					t.Logf("destroy test session: %v", err)
				}
			}
			c2.Close()
		}
	})
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	return sid, bid
}

func TestDialResumesClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	counterSession(t, ctx, c) // an attached client is kept after a drop
	if c.Token == "" {
		t.Fatal("no reconnect token in the welcome")
	}
	c.ws.CloseNow() // drop without a close frame

	c2, err := Dial(ctx, DefaultSocket(), "trex-test", "0", c.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if !c2.Resumed || c2.ClientID != c.ClientID {
		t.Fatalf("resumed=%v client %s, want resumed client %s", c2.Resumed, c2.ClientID, c.ClientID)
	}
}

// TestClipboardWritten is the specification of the clipboard_written block
// event, which the Rex API docs do not describe: a small copy carries its
// text, and a large one is read with ReadClipboard.
func TestClipboardWritten(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	sid, bid := scriptSession(t, ctx, c, `sleep 0.5; printf '\033]52;c;aGk=\a'; `+
		`printf '\033]52;c;%s\a' $(head -c 200000 /dev/zero | tr '\0' x | base64 -w0); sleep 10`)
	var got []Clipboard
	for len(got) < 2 {
		select {
		case ev := <-c.Events:
			var be BlockEvent
			if ev.Type != "block_event" || ev.SessionID != sid || json.Unmarshal(ev.Payload, &be) != nil ||
				be.BlockID != bid || be.Creator != TerminalCreator || be.Name != "clipboard_written" {
				continue
			}
			var cb Clipboard
			if err := json.Unmarshal(be.Payload, &cb); err != nil {
				t.Fatal(err)
			}
			got = append(got, cb)
		case <-ctx.Done():
			t.Fatalf("got %d clipboard events, want 2", len(got))
		}
	}
	if got[0].Text == nil || *got[0].Text != "hi" {
		t.Fatalf("small copy: %+v", got[0])
	}
	if got[1].Text != nil || got[1].Bytes != 200000 {
		t.Fatalf("large copy: text=%v bytes=%d", got[1].Text != nil, got[1].Bytes)
	}
	text, err := c.ReadClipboard(ctx, sid, bid, got[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if text != strings.Repeat("x", 200000) {
		t.Fatalf("read %d bytes", len(text))
	}
}

// TestStatusEvents is the specification of the block events that the
// status line shows, and of the OSC 7501 report syntax, which the Rex API
// docs do not describe: a title, a bell, and program status records that
// a reset removes. The title and program_status methods return the same
// state, for a client that attaches after the events. A reset clears the
// title with no title_changed event.
func TestStatusEvents(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	sid, bid := scriptSession(t, ctx, c, `sleep 0.5; printf '\033]0;hello\a\a'; `+
		`printf '\033]7501;state=working\033\\'; printf '\033]7501;id=x:state=blocked:kind=question\033\\'; `+
		`sleep 0.5; printf '\033c'; sleep 10`)
	want := []string{"title_changed", "bell", "program_status_changed", "program_status_changed", "program_status_removed"}
	var got []BlockEvent
	for len(got) < len(want) {
		select {
		case ev := <-c.Events:
			var be BlockEvent
			if ev.Type != "block_event" || ev.SessionID != sid || json.Unmarshal(ev.Payload, &be) != nil ||
				be.BlockID != bid || be.Creator != TerminalCreator {
				continue
			}
			switch be.Name {
			case "title_changed", "bell", "program_status_changed", "program_status_removed":
				got = append(got, be)
			}
			if len(got) == 4 { // read the state before the reset removes it
				var title struct {
					Title string `json:"title"`
				}
				var status struct {
					Records []StatusRecord `json:"records"`
				}
				args := map[string]any{"session_id": sid, "block_id": bid, "args": map[string]any{}}
				if err := c.Call(ctx, TerminalCreator+".title", args, &title); err != nil || title.Title != "hello" {
					t.Fatalf("title method: %+v %v", title, err)
				}
				if err := c.Call(ctx, TerminalCreator+".program_status", args, &status); err != nil ||
					len(status.Records) != 2 || status.Records[1].ID != "x" || status.Records[1].State != "blocked" {
					t.Fatalf("program_status method: %+v %v", status, err)
				}
			}
		case <-ctx.Done():
			t.Fatalf("got %d status events, want %v", len(got), want)
		}
	}
	for i, be := range got {
		if be.Name != want[i] {
			t.Fatalf("event %d is %s, want %s", i, be.Name, want[i])
		}
	}
	var title struct {
		Title string `json:"title"`
	}
	var root, child StatusChanged
	var removed StatusRemoved
	for _, p := range []struct {
		raw []byte
		v   any
	}{{got[0].Payload, &title}, {got[2].Payload, &root}, {got[3].Payload, &child}, {got[4].Payload, &removed}} {
		if err := json.Unmarshal(p.raw, p.v); err != nil {
			t.Fatal(err)
		}
	}
	if title.Title != "hello" {
		t.Errorf("title %q", title.Title)
	}
	if root.ID != "" || root.Record.State != "working" || child.ID != "x" || child.Record.State != "blocked" {
		t.Errorf("records %+v %+v", root, child)
	}
	if len(removed.IDs) != 2 {
		t.Errorf("reset removed %v, want both records", removed.IDs)
	}
	args := map[string]any{"session_id": sid, "block_id": bid, "args": map[string]any{}}
	if err := c.Call(ctx, TerminalCreator+".title", args, &title); err != nil || title.Title != "" {
		t.Errorf("title after the reset: %q %v", title.Title, err)
	}
}

// TestResetReachesStream is the specification of how a client sees a
// reset that the terminal's reset method makes, which the Rex API docs do
// not describe: the data stream carries it as ESC c, so the client's own
// terminal clears its title too.
func TestResetReachesStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	sid, bid := scriptSession(t, ctx, c, `printf '\033]0;hello\a'; sleep 10`)
	var tk struct {
		Ticket string `json:"ticket"`
	}
	if err := c.Call(ctx, "data.connect", map[string]any{"session_id": sid, "block_id": bid,
		"data_ref_id": "terminal", "subprotocol": "rex.data.terminal.v1"}, &tk); err != nil {
		t.Fatal(err)
	}
	s, err := c.OpenTerminal(ctx, tk.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	time.Sleep(300 * time.Millisecond) // past the snapshot
	if err := c.Call(ctx, TerminalCreator+".reset", map[string]any{"session_id": sid, "block_id": bid, "args": map[string]any{}}, nil); err != nil {
		t.Fatal(err)
	}
	var got []byte
	for !bytes.Contains(got, []byte("\x1bc")) {
		b, err := s.Read(ctx)
		if err != nil {
			t.Fatalf("no ESC c in the stream after the reset: %v", err)
		}
		got = append(got, b...)
	}
}

// TestPerformRequested is the specification of client.perform as the
// performing client sees it: the event carries the call, the action, its
// arguments and the requester's user, and client.reply answers the
// caller, with the error code when the client refuses.
func TestPerformRequested(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	performer, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer performer.Close()
	caller, err := Dial(ctx, DefaultSocket(), "trex-test-caller", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer caller.Close()
	if err := performer.Call(ctx, "client.keymap", map[string]any{"actions": []any{
		map[string]any{"name": "pane.zoom", "kind": "client"}}}, nil); err != nil {
		t.Fatal(err)
	}
	for _, refuse := range []bool{false, true} {
		done := make(chan error, 1)
		go func() {
			done <- caller.Call(ctx, "client.perform", map[string]any{"client_id": performer.ClientID,
				"action": "pane.zoom", "args": map[string]any{"n": 1}, "timeout_ms": 5000}, nil)
		}()
		var r PerformRequest
		for r.CallID == "" {
			select {
			case ev := <-performer.Events:
				if ev.Type == "client_perform_requested" && json.Unmarshal(ev.Payload, &r) != nil {
					t.Fatal("bad payload")
				}
			case <-ctx.Done():
				t.Fatal("no client_perform_requested event")
			}
		}
		if r.Action != "pane.zoom" || r.Args["n"] != 1.0 || r.Requester.Principal.Kind != "peer" ||
			r.Requester.Principal.UID == nil || *r.Requester.Principal.UID != os.Getuid() {
			t.Fatalf("request %+v", r)
		}
		reply := map[string]any{"call_id": r.CallID, "result": nil}
		if refuse {
			reply = map[string]any{"call_id": r.CallID, "error": map[string]any{"code": "refused", "message": "no"}}
		}
		if err := performer.Call(ctx, "client.reply", reply, nil); err != nil {
			t.Fatal(err)
		}
		err := <-done
		var rerr *Error
		switch {
		case !refuse && err != nil:
			t.Fatalf("performed, but the caller got %v", err)
		case refuse && (!errors.As(err, &rerr) || rerr.Code != "refused"):
			t.Fatalf("refused, but the caller got %v", err)
		}
	}
}

// TestFloatingLayers is the specification of floating layers in
// session.view, which the Rex API docs describe only in part: layers come
// back to front, a floating layer's leaves have window fractions inside
// its bounds, a zoom in a floating layer sets only zoomed_block_id,
// minimizing that layer ends the zoom, and resize and raise change only
// bounds and order.
func TestFloatingLayers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	sid, _ := scriptSession(t, ctx, c, "sleep 30")
	blk := map[string]any{"block": map[string]any{"flavor": "com.superlogical.terminal.shell",
		"options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c", "sleep 30"}}}}
	type layer struct {
		LayerID  string   `json:"layer_id"`
		BlockIDs []string `json:"block_ids"`
	}
	var l1, l2 layer
	call := func(method string, args map[string]any, out any) {
		t.Helper()
		args["session_id"] = sid
		if err := c.Call(ctx, method, args, out); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	call("session.new_layer", map[string]any{"bounds": []float64{0.1, 0.2, 0.5, 0.4},
		"layout": map[string]any{"split": map[string]any{"direction": "horizontal", "before": blk, "after": blk}}}, &l1)
	call("session.new_layer", map[string]any{"bounds": []float64{0.5, 0.5, 0.4, 0.4}, "layout": blk, "focus": true}, &l2)
	view := func() *Window {
		t.Helper()
		var v View
		call("session.view", map[string]any{}, &v)
		return v.Active()
	}
	ids := func(w *Window) (out []string) {
		for _, l := range w.Layers {
			out = append(out, l.Kind+":"+l.LayerID+":"+l.State)
		}
		return out
	}

	w := view()
	if got, want := ids(w), []string{"tiled:" + w.Layers[0].LayerID + ":", "floating:" + l1.LayerID + ":", "floating:" + l2.LayerID + ":"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("layers %v, want %v", got, want)
	}
	f := w.Layers[1]
	if f.Bounds != [4]float64{0.1, 0.2, 0.5, 0.4} {
		t.Fatalf("bounds %v", f.Bounds)
	}
	leaves := f.Layout.Leaves()
	if len(leaves) != 2 || leaves[0].Rect != [4]float64{0.1, 0.2, 0.25, 0.4} || leaves[1].Rect != [4]float64{0.35, 0.2, 0.25, 0.4} {
		t.Fatalf("leaves %+v, want window fractions inside the bounds", leaves)
	}

	call("session.zoom_block", map[string]any{"block_id": l1.BlockIDs[1]}, nil)
	if w = view(); w.ZoomedBlockID != l1.BlockIDs[1] || w.TiledZoomedBlockID != "" {
		t.Fatalf("zoom: zoomed %q tiled %q", w.ZoomedBlockID, w.TiledZoomedBlockID)
	}
	call("session.set_layer_state", map[string]any{"layer_id": l1.LayerID, "state": "minimized"}, nil)
	if w = view(); w.Layers[1].State != "minimized" || w.ZoomedBlockID != "" {
		t.Fatalf("minimized: state %q zoomed %q", w.Layers[1].State, w.ZoomedBlockID)
	}
	call("session.set_layer_state", map[string]any{"layer_id": l1.LayerID, "state": "normal"}, nil)
	call("session.resize_layer", map[string]any{"layer_id": l2.LayerID, "bounds": []float64{0, 0, 0.3, 0.3}}, nil)
	call("session.raise_layer", map[string]any{"layer_id": l1.LayerID}, nil)
	w = view()
	if w.Layers[1].LayerID != l2.LayerID || w.Layers[2].LayerID != l1.LayerID || w.Layers[2].State != "" {
		t.Fatalf("after raise: %v", ids(w))
	}
	if w.Layers[1].Bounds != [4]float64{0, 0, 0.3, 0.3} || w.Layers[1].Layout.Leaves()[0].Rect != [4]float64{0, 0, 0.3, 0.3} {
		t.Fatalf("after resize: bounds %v leaves %+v", w.Layers[1].Bounds, w.Layers[1].Layout.Leaves())
	}
}

// TestAttachAll is the specification of session.attach_all, on which trex
// builds its model of the whole server (#73). With the scope "all", the
// client gets the block events of a session that it is not attached to; a
// detach does not stop them; the client is not a client of the session;
// and a resumed client keeps them.
func TestAttachAll(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer func() { c.Close() }()
	if err := c.Call(ctx, "session.attach_all", map[string]any{"event_scope": "all"}, nil); err != nil {
		t.Fatal(err)
	}
	sid, _ := scriptSession(t, ctx, c, `while :; do printf '\033]9;ping\033\\'; sleep 0.2; done`)
	notified := func(step string) {
		t.Helper()
		end := time.After(5 * time.Second)
		for {
			select {
			case ev := <-c.Events:
				var be BlockEvent
				if ev.Type == "block_event" && ev.SessionID == sid && json.Unmarshal(ev.Payload, &be) == nil &&
					be.Name == "desktop_notification" {
					return
				}
			case <-end:
				t.Fatalf("%s: no notification", step)
			}
		}
	}
	notified("not attached")

	req := map[string]any{"session_id": sid}
	if err := c.Call(ctx, "session.attach", req, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Call(ctx, "session.detach", req, nil); err != nil {
		t.Fatal(err)
	}
	for len(c.Events) > 0 {
		<-c.Events
	}
	notified("after a detach")

	var list struct {
		Clients []struct {
			ClientID string `json:"client_id"`
		} `json:"clients"`
	}
	if err := c.Call(ctx, "client.list", req, &list); err != nil {
		t.Fatal(err)
	}
	for _, cl := range list.Clients {
		if cl.ClientID == c.ClientID {
			t.Fatal("attach_all made the client a client of the session")
		}
	}

	token := c.Token
	c.Drop()
	if c, err = Dial(ctx, DefaultSocket(), "trex-test", "0", token); err != nil {
		t.Fatal(err)
	}
	if !c.Resumed {
		t.Fatal("the server did not resume the client")
	}
	notified("after a resume")
}

// TestPasteLimitOfRex is the specification of the message limit: the server
// takes a request of exactly the size in its welcome, and the connection stays.
func TestPasteLimitOfRex(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no Rex server: %v", err)
	}
	defer c.Close()
	sid, bid := scriptSession(t, ctx, c, "cat >/dev/null")
	paste := func(n int) map[string]any {
		return map[string]any{"session_id": sid, "block_id": bid, "event": map[string]any{
			"type": "paste", "payload": map[string]any{"text": strings.Repeat("<", n)}}}
	}
	empty, err := c.encode("10", "block.event", paste(0))
	if err != nil {
		t.Fatal(err)
	}
	c.nextID.Store(9) // the next request has the ID 10
	if err := c.Call(ctx, "block.event", paste(c.limit-len(empty)), nil); err != nil {
		t.Fatalf("a request of %d bytes: %v", c.limit, err)
	}
	if err := c.Call(ctx, "session.view", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatalf("the connection does not work after that: %v", err)
	}
}
