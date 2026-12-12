package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/zo-ll/trex/internal/pane"
	"github.com/zo-ll/trex/internal/rexapi"
	"go.mitchellh.com/libghostty"
)

// streamPlan is what the fake server sends on the stream of a block, after
// the welcome. It stops when ctx ends.
type streamPlan func(ctx context.Context, ws *websocket.Conn)

// rexPeer is a fake Rex server on a Unix socket. data.connect gives each block
// a ticket of its own, so the stream of each block follows its plan.
func rexPeer(t *testing.T, plans map[string]streamPlan) string {
	t.Helper()
	var mu sync.Mutex
	tickets := map[string]string{} // block by ticket
	done := make(chan struct{})
	sock := filepath.Join(t.TempDir(), "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1", "rex.data.terminal.v1"}})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ws.SetReadLimit(1 << 20)
		ctx := r.Context()
		_, first, err := ws.Read(ctx)
		if err != nil {
			return
		}
		if r.URL.Path == "/api/control" {
			ws.Write(ctx, websocket.MessageText, []byte(`{"type":"welcome","protocol":"rex.control.v1"}`))
			for {
				_, b, err := ws.Read(ctx)
				if err != nil {
					return
				}
				var req struct {
					ID      string `json:"id"`
					Payload struct {
						BlockID string `json:"block_id"`
					} `json:"payload"`
				}
				json.Unmarshal(b, &req)
				var tb [16]byte
				copy(tb[:], req.Payload.BlockID)
				ticket := base64.RawURLEncoding.EncodeToString(tb[:])
				mu.Lock()
				tickets[ticket] = req.Payload.BlockID
				mu.Unlock()
				ws.Write(ctx, websocket.MessageText, fmt.Appendf(nil, `{"type":"response","id":%q,"payload":{"ticket":%q}}`, req.ID, ticket))
			}
		}
		mu.Lock()
		block := tickets[base64.RawURLEncoding.EncodeToString(first[1:])]
		mu.Unlock()
		welcome := make([]byte, 32)
		welcome[0] = 0x81
		binary.LittleEndian.PutUint64(welcome[24:], 1) // the nonce of the pane markers
		ws.Write(ctx, websocket.MessageBinary, welcome)
		pctx, cancel := context.WithCancel(ctx)
		go func() { <-done; cancel() }()
		if plan := plans[block]; plan != nil {
			plan(pctx, ws)
		}
		<-pctx.Done()
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { close(done); srv.Close() })
	return sock
}

// partialSnapshot sends a snapshot header and a record of declared bytes, of
// which it sends sent in parts of 64 KiB, and then nothing.
func partialSnapshot(declared, sent int) streamPlan {
	return func(ctx context.Context, ws *websocket.Conn) {
		head := make([]byte, 20)
		copy(head, "GHOSTSNP")
		binary.LittleEndian.PutUint16(head[8:], 1)
		binary.LittleEndian.PutUint16(head[10:], 1)
		binary.LittleEndian.PutUint32(head[12:], uint32(declared))
		if ws.Write(ctx, websocket.MessageBinary, head) != nil {
			return
		}
		chunk := make([]byte, 64<<10)
		for n := 0; n < sent; n += len(chunk) {
			if ws.Write(ctx, websocket.MessageBinary, chunk[:min(len(chunk), sent-n)]) != nil {
				return
			}
		}
	}
}

// healthySnapshot sends the snapshot of hello.snap and live output after it.
func healthySnapshot(t *testing.T) streamPlan {
	snap, err := os.ReadFile("../pane/testdata/hello.snap")
	if err != nil {
		t.Fatal(err)
	}
	return func(ctx context.Context, ws *websocket.Conn) {
		ws.Write(ctx, websocket.MessageBinary, append(snap, "live\r\n"...))
	}
}

// workerApp is an app whose workers read from the fake server at sock, with a
// snapshot budget of budget bytes and a stall time of stall.
type workerApp struct {
	*app
	waits []time.Duration // of the retries that snapshotFailed asks for
	ended map[string]bool // the blocks whose worker sent its end
}

func newWorkerApp(t *testing.T, sock string, budget int, stall time.Duration) *workerApp {
	t.Helper()
	a, _ := testApp(t, twoPanes(), "left")
	w := &workerApp{app: a, ended: map[string]bool{}}
	a.afterHook = func(d time.Duration, _ func()) { w.waits = append(w.waits, d) }
	a.snaps, a.snapStall = newSnapBudget(budget), stall
	a.dataCh = make(chan paneMsg, 256)
	var err error
	if a.c, err = rexapi.Dial(a.ctx, sock, "test", "0", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.c.Close() })
	return w
}

// open starts the worker of block, as openPane does.
func (w *workerApp) open(block string) {
	ctx, cancel := context.WithCancel(w.ctx)
	w.workers++
	w.opening[block] = pendingOpen{worker: w.workers, cancel: cancel}
	go w.streamPane(ctx, cancel, w.sid, block, w.workers)
}

// run gives the messages of the workers to the main loop until done reports
// true, and fails after limit.
func (w *workerApp) run(t *testing.T, limit time.Duration, done func() bool) {
	t.Helper()
	deadline := time.After(limit)
	for !done() {
		select {
		case m := <-w.dataCh:
			if m.err != nil {
				w.ended[m.blockID] = true
			}
			w.handlePane(m)
		case <-w.restoreWork(): // as the main loop
			w.restoreStep()
		case <-deadline:
			used, n := w.snaps.inUse()
			t.Fatalf("not done after %v: %d bytes in %d collections, panes %v", limit, used, n, w.panes)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (w *workerApp) failed(block string) bool {
	p := w.panes[block]
	return p != nil && p.Failed() != nil
}

func (w *workerApp) ready(block string) bool {
	p := w.panes[block]
	return p != nil && p.Ready()
}

// A snapshot that makes no progress fails after the stall time, also before
// its first byte, as a snapshot that is not valid: trex tries again later,
// and its memory is free.
func TestStalledSnapshotFails(t *testing.T) {
	sock := rexPeer(t, map[string]streamPlan{
		"silent":  func(context.Context, *websocket.Conn) {},
		"partial": partialSnapshot(4<<20, 512<<10),
	})
	w := newWorkerApp(t, sock, 1<<20, 100*time.Millisecond)
	w.open("silent")
	w.open("partial")
	w.run(t, 5*time.Second, func() bool {
		used, n := w.snaps.inUse()
		return w.failed("silent") && w.failed("partial") && used == 0 && n == 0
	})
	for _, b := range []string{"silent", "partial"} {
		if err := w.panes[b].Failed(); !strings.Contains(err.Error(), "no progress") {
			t.Errorf("%s: %v", b, err)
		}
	}
	if len(w.waits) != 2 || w.waits[0] != snapWait {
		t.Errorf("retries after %v, want 2 after %v", w.waits, snapWait)
	}
}

// Partial snapshots that fill the budget wait in their worker. A healthy pane
// gets its snapshot at once while there is room, and when there is none, after
// the stalled ones free it. The memory of all of them stays in the budget,
// with the oldest one over it, and is free at the end.
func TestHealthyPaneAmongPartialOnes(t *testing.T) {
	for _, c := range []struct {
		name   string
		budget int
		stall  time.Duration
	}{
		{"room", 8 << 20, 5 * time.Second},
		{"full", 1 << 20, 300 * time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			plans := map[string]streamPlan{"left": healthySnapshot(t)}
			for i := range 3 {
				plans[fmt.Sprint("p", i)] = partialSnapshot(4<<20, 1<<20)
			}
			w := newWorkerApp(t, rexPeer(t, plans), c.budget, c.stall)
			w.snaps.setVisible(map[string]bool{"left": true})
			for i := range 3 {
				w.open(fmt.Sprint("p", i))
			}
			time.Sleep(50 * time.Millisecond) // the partial ones begin first
			w.open("left")
			start, peak := time.Now(), 0
			w.run(t, 10*time.Second, func() bool {
				used, _ := w.snaps.inUse()
				peak = max(peak, used)
				return w.ready("left")
			})
			if took := time.Since(start); c.name == "room" && took > time.Second {
				t.Errorf("the healthy pane waited %v with room in the budget", took)
			}
			if out := screenOf(t, w.panes["left"]); !strings.Contains(out, "hello from the snapshot") || !strings.Contains(out, "live") {
				t.Errorf("the healthy pane shows %q", out)
			}
			if peak > c.budget+(4<<20) { // the oldest may go over, up to its record
				t.Errorf("the snapshots held %d bytes, budget %d", peak, c.budget)
			}
			if c.name == "full" { // the stalled ones fail, and free all
				w.run(t, 10*time.Second, func() bool {
					used, n := w.snaps.inUse()
					return w.failed("p0") && w.failed("p1") && w.failed("p2") && used == 0 && n == 0
				})
			}
		})
	}
}

// screenOf returns the text of the terminal of pane p.
func screenOf(t *testing.T, p *pane.Pane) string {
	t.Helper()
	f, err := libghostty.NewFormatter(p.Term)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	text, err := f.FormatString()
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// A live terminal can be quiet much longer than the stall time.
func TestQuietTerminalStays(t *testing.T) {
	w := newWorkerApp(t, rexPeer(t, map[string]streamPlan{"left": healthySnapshot(t)}), 1<<20, 50*time.Millisecond)
	w.open("left")
	w.run(t, 5*time.Second, func() bool { return w.ready("left") && !w.panes["left"].Restoring() })
	quiet := time.After(10 * 50 * time.Millisecond)
	for {
		select {
		case m := <-w.dataCh:
			t.Fatalf("a quiet terminal gave %+v", m)
		case <-quiet:
			if !w.ready("left") || w.failed("left") || w.ended["left"] {
				t.Error("the quiet terminal lost its stream")
			}
			if used, n := w.snaps.inUse(); used != 0 || n != 0 {
				t.Errorf("%d bytes in %d collections after the snapshot", used, n)
			}
			return
		}
	}
}

// A worker that waits for memory frees its place when it stops, as when its
// pane leaves the view or trex leaves the session.
func TestStoppedWorkerFreesItsMemory(t *testing.T) {
	plans := map[string]streamPlan{"p0": partialSnapshot(4<<20, 2<<20), "p1": partialSnapshot(4<<20, 2<<20)}
	w := newWorkerApp(t, rexPeer(t, plans), 1<<20, 10*time.Second)
	w.open("p0")
	time.Sleep(50 * time.Millisecond)
	w.open("p1")
	w.run(t, 5*time.Second, func() bool {
		_, n := w.snaps.inUse()
		return n == 2 && w.panes["p1"] != nil
	})
	w.closePanes(map[string]bool{"p0": true}) // p1 leaves
	w.run(t, 5*time.Second, func() bool {
		_, n := w.snaps.inUse()
		return n == 1 && w.liveWorkers.Load() == 1
	})
	w.closePanes(nil) // trex leaves the session
	w.run(t, 5*time.Second, func() bool {
		used, n := w.snaps.inUse()
		return used == 0 && n == 0 && w.liveWorkers.Load() == 0
	})
}

// The snapshot error of an old worker does not touch the pane of its
// successor.
func TestOldWorkerSnapshotErrorIgnored(t *testing.T) {
	s := newSnapApp(t)
	s.connect(2)
	p := s.panes["left"]
	s.handlePane(paneMsg{blockID: "left", worker: 1, snapErr: fmt.Errorf("no progress")})
	if s.panes["left"] != p || p.Failed() != nil || len(s.then) != 0 {
		t.Error("the error of an old worker reached the pane of its successor")
	}
}

// waiters returns how many collections wait for memory.
func (w *workerApp) waiters() int {
	w.snaps.mu.Lock()
	defer w.snaps.mu.Unlock()
	return len(w.snaps.waiting)
}

// The removal of a pane whose worker waits for memory does not wait in the
// main loop for the close of its stream, which the server does not answer;
// the worker stops and frees its place soon after.
func TestRemoveWaitingPaneIsQuick(t *testing.T) {
	w := newWorkerApp(t, rexPeer(t, map[string]streamPlan{
		"first": partialSnapshot(2<<20, 256<<10), "second": partialSnapshot(2<<20, 64<<10),
	}), 32<<10, 10*time.Second)
	w.open("first")
	w.run(t, 5*time.Second, func() bool { used, _ := w.snaps.inUse(); return used > 32<<10 })
	w.open("second")
	w.run(t, 5*time.Second, func() bool { return w.panes["second"] != nil && w.waiters() == 1 })
	start := time.Now()
	w.closePanes(map[string]bool{"first": true})
	if took := time.Since(start); took > 150*time.Millisecond {
		t.Errorf("the removal held the main loop for %v", took)
	}
	w.run(t, 5*time.Second, func() bool { _, n := w.snaps.inUse(); return n == 1 && w.waiters() == 0 })
}

// A worker that waits for memory holds no message that the budget does not
// count: the heap does not grow with the workers that wait, also when each
// stream sends messages of the largest size.
func TestWaitingWorkersHoldNoMessage(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector changes the heap")
	}
	retained := func(n int) float64 {
		data := make([]byte, rexapi.MaxStreamMessage)
		copy(data, "GHOSTSNP")
		binary.LittleEndian.PutUint16(data[8:], 1)
		binary.LittleEndian.PutUint16(data[10:], 1)
		binary.LittleEndian.PutUint32(data[12:], 8<<20) // a record of 8 MiB
		plans := map[string]streamPlan{}
		for i := range n {
			plans[fmt.Sprint(i)] = func(ctx context.Context, ws *websocket.Conn) { ws.Write(ctx, websocket.MessageBinary, data) }
		}
		w := newWorkerApp(t, rexPeer(t, plans), 1<<20, 10*time.Second)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		for i := range n {
			w.open(fmt.Sprint(i))
		}
		w.run(t, 10*time.Second, func() bool { _, c := w.snaps.inUse(); return c == n && len(w.opening) == 0 })
		time.Sleep(300 * time.Millisecond) // the reads that can be done, are
		runtime.GC()
		runtime.ReadMemStats(&after)
		w.closePanes(nil)
		w.run(t, 10*time.Second, func() bool { _, c := w.snaps.inUse(); return c == 0 })
		return float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)) / (1 << 20)
	}
	few, many := retained(8), retained(32)
	t.Logf("retained heap: %.1f MiB with 8 streams, %.1f MiB with 32", few, many)
	if many > few+4 {
		t.Errorf("the heap grows with the waiting workers: %.1f MiB with 8, %.1f MiB with 32", few, many)
	}
}

// Empty messages are no progress of a snapshot, before its first byte and
// after part of it: the stall ends it, and a healthy pane that waits behind
// it gets its snapshot.
func TestEmptyMessagesAreNoProgress(t *testing.T) {
	empties := func(ctx context.Context, ws *websocket.Conn) {
		for range 200 {
			if ws.Write(ctx, websocket.MessageBinary, nil) != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	for name, plan := range map[string]streamPlan{
		"before the first byte": empties,
		"after part of it": func(ctx context.Context, ws *websocket.Conn) {
			partialSnapshot(1<<20, 64<<10)(ctx, ws)
			empties(ctx, ws)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorkerApp(t, rexPeer(t, map[string]streamPlan{"empty": plan, "left": healthySnapshot(t)}), 32<<10, 100*time.Millisecond)
			w.snaps.setVisible(map[string]bool{"left": true})
			w.open("empty")
			w.run(t, time.Second, func() bool { _, n := w.snaps.inUse(); return n == 1 && w.panes["empty"] != nil })
			w.open("left")
			w.run(t, time.Second, func() bool { return w.failed("empty") && w.ready("left") })
			if err := w.panes["empty"].Failed(); !strings.Contains(err.Error(), "no progress") {
				t.Errorf("the empty stream failed with %v", err)
			}
		})
	}
}

// When trex ends with a full queue, a worker that hands over a snapshot stops
// and frees its memory, and the snapshots that wait in the queue are freed
// too, with no main loop that takes them.
func TestEndFreesSnapshots(t *testing.T) {
	t.Run("handover waits", func(t *testing.T) {
		w := newWorkerApp(t, rexPeer(t, map[string]streamPlan{"left": healthySnapshot(t)}), 4<<10, time.Second)
		w.dataCh = make(chan paneMsg, 1) // the open message fills it
		ctx, cancel := context.WithCancel(w.ctx)
		stopped := make(chan struct{})
		go func() { w.streamPane(ctx, cancel, w.sid, "left", 1); close(stopped) }()
		for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
			if used, _ := w.snaps.inUse(); used > 0 && len(w.dataCh) == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the worker did not wait to hand over its snapshot")
			}
		}
		cancel()
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("the worker still waits on the full queue")
		}
		if used, n := w.snaps.inUse(); used != 0 || n != 0 {
			t.Errorf("%d bytes in %d collections after the end", used, n)
		}
	})
	t.Run("in the queue", func(t *testing.T) {
		w := newWorkerApp(t, rexPeer(t, map[string]streamPlan{"left": healthySnapshot(t)}), 1<<20, time.Second)
		ctx, cancel := context.WithCancel(w.ctx)
		go w.streamPane(ctx, cancel, w.sid, "left", 1)
		for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
			if _, n := w.snaps.inUse(); n == 1 && len(w.dataCh) == 2 { // opened, snapshot
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the snapshot did not come into the queue")
			}
		}
		cancel() // as the end of trex
		w.releaseQueued(2 * time.Second)
		if used, n := w.snaps.inUse(); used != 0 || n != 0 || w.liveWorkers.Load() != 0 {
			t.Errorf("%d bytes in %d collections, %d workers after the end", used, n, w.liveWorkers.Load())
		}
	})
}

// A pane that leaves while its stream opens: the server sees the stream
// close, whether the main loop got the open message, or the worker could not
// give it because the queue was full; and the worker opens no other stream.
func TestLeavingPendingOpenClosesItsStream(t *testing.T) {
	for _, full := range []bool{true, false} {
		t.Run(fmt.Sprint("queue full ", full), func(t *testing.T) {
			const n = 8
			opens := make(chan string, 4*n)
			closed := make(chan string, 4*n)
			plans := map[string]streamPlan{"first": partialSnapshot(2<<20, 128<<10)}
			for i := range n {
				id := fmt.Sprint("pending", i)
				plans[id] = func(ctx context.Context, ws *websocket.Conn) {
					opens <- id
					if _, _, err := ws.Read(ctx); err != nil { // the close, or the end of the connection
						closed <- id
					}
				}
			}
			w := newWorkerApp(t, rexPeer(t, plans), 32<<10, 20*time.Second)
			w.open("first") // it holds the budget
			w.run(t, 5*time.Second, func() bool { used, _ := w.snaps.inUse(); return w.panes["first"] != nil && used > 32<<10 })
			if full {
				for len(w.dataCh) < cap(w.dataCh) {
					w.dataCh <- paneMsg{blockID: "stale", worker: 99}
				}
			}
			for i := range n {
				w.open(fmt.Sprint("pending", i))
			}
			for range n {
				select {
				case <-opens:
				case <-time.After(5 * time.Second):
					t.Fatal("not all streams opened")
				}
			}
			time.Sleep(50 * time.Millisecond)
			w.closePanes(map[string]bool{"first": true}) // the pending ones leave
			deadline := time.After(5 * time.Second)
			for got := 0; got < n; {
				select {
				case <-closed:
					got++
				case m := <-w.dataCh:
					w.handlePane(m)
				case <-deadline:
					t.Fatalf("the server saw %d of %d streams close", got, n)
				}
			}
			for drain := time.After(200 * time.Millisecond); ; {
				select {
				case m := <-w.dataCh:
					w.handlePane(m)
					continue
				case id := <-opens:
					t.Fatalf("%s opened another stream after it left", id)
				case <-drain:
				}
				break
			}
			if live := w.liveWorkers.Load(); live != 1 {
				t.Errorf("%d workers run, want only the first", live)
			}
		})
	}
}

// chunked sends data in messages of 64 KiB.
func chunked(ctx context.Context, ws *websocket.Conn, data []byte) bool {
	for len(data) > 0 {
		n := min(len(data), 64<<10)
		if ws.Write(ctx, websocket.MessageBinary, data[:n]) != nil {
			return false
		}
		data = data[n:]
	}
	return true
}

// liveLines is output of n numbered lines of 100 bytes, and "LAST".
func liveLines(n int) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "live %06d %s\r\n", i, strings.Repeat(".", 86))
	}
	b.WriteString("LAST")
	return []byte(b.String())
}

// While a pane restores, the output after its snapshot waits in the pane, but
// not more than liveHold: the rest waits in the worker and on the server, and
// the queue of the main loop stays short. After the restore, all of it is in
// the terminal, in its order.
func TestOutputWaitsForTheRestore(t *testing.T) {
	snap, live := bigSnapshot(t, 20000), liveLines(20000) // 2 MiB of output
	w := newWorkerApp(t, rexPeer(t, map[string]streamPlan{"left": func(ctx context.Context, ws *websocket.Conn) {
		if chunked(ctx, ws, snap) {
			chunked(ctx, ws, live)
		}
	}}), 64<<20, 10*time.Second)
	w.open("left")
	quiet := time.After(time.Second)
	for waiting := true; waiting; { // the main loop, without the restore steps
		select {
		case m := <-w.dataCh:
			w.handlePane(m)
		case <-quiet:
			waiting = false
		}
	}
	p := w.panes["left"]
	if !p.Restoring() || p.Held() > 1<<20 || len(w.dataCh) > 1 { // liveHold
		t.Fatalf("restoring %v, %d bytes wait in the pane, %d messages in the queue", p.Restoring(), p.Held(), len(w.dataCh))
	}
	w.run(t, 10*time.Second, func() bool { return !p.Restoring() && strings.HasSuffix(strings.TrimSpace(paneText(t, p)), "LAST") })
	text := paneText(t, p)
	for _, want := range []string{"line 0 of the history", "THE SCREEN", "live 000000", "live 019999", "LAST"} {
		if !strings.Contains(text, want) {
			t.Errorf("the terminal has no %q", want)
		}
	}
	if i, j := strings.Index(text, "THE SCREEN"), strings.Index(text, "live 000000"); i > j {
		t.Error("the output came before the snapshot's screen")
	}
	if used, n := w.snaps.inUse(); used != 0 || n != 0 {
		t.Errorf("%d bytes in %d collections after the restore", used, n)
	}
}

// A worker that waits for the restore of its pane stops when the pane goes
// away, and the restore frees its memory.
func TestWaitingForTheRestoreStops(t *testing.T) {
	snap, live := bigSnapshot(t, 20000), liveLines(20000)
	w := newWorkerApp(t, rexPeer(t, map[string]streamPlan{"left": func(ctx context.Context, ws *websocket.Conn) {
		if chunked(ctx, ws, snap) {
			chunked(ctx, ws, live)
		}
	}}), 64<<20, 10*time.Second)
	w.open("left")
	for deadline := time.After(5 * time.Second); w.panes["left"] == nil || w.panes["left"].Held() < 512<<10; {
		select {
		case m := <-w.dataCh:
			w.handlePane(m)
		case <-deadline:
			t.Fatal("the output did not come")
		}
	}
	w.closePanes(map[string]bool{"right": true})
	w.run(t, 5*time.Second, func() bool {
		used, n := w.snaps.inUse()
		return w.liveWorkers.Load() == 0 && used == 0 && n == 0 && len(w.restoring) == 0
	})
}

// The output that comes with the end of the snapshot counts against liveHold:
// with 960 KiB of it and 1 MiB more after, the pane holds at most 1 MiB until
// the restore. Then all of it comes, in its order.
func TestOutputLimitCountsWhatCameWithTheSnapshot(t *testing.T) {
	snap := bigSnapshot(t, 20000)
	withEnd := append(append([]byte(nil), snap[len(snap)-10:]...), bytes.Repeat([]byte("X"), 960<<10)...)
	w := newWorkerApp(t, rexPeer(t, map[string]streamPlan{"left": func(ctx context.Context, ws *websocket.Conn) {
		if chunked(ctx, ws, snap[:len(snap)-10]) && ws.Write(ctx, websocket.MessageBinary, withEnd) == nil {
			chunked(ctx, ws, append(bytes.Repeat([]byte("Y"), 1<<20), "DONE"...))
		}
	}}), 64<<20, 10*time.Second)
	w.open("left")
	for quiet := time.After(time.Second); ; { // the main loop, without the restore steps
		select {
		case m := <-w.dataCh:
			w.handlePane(m)
			continue
		case <-quiet:
		}
		break
	}
	p := w.panes["left"]
	if p == nil || !p.Restoring() || p.Held() > 1<<20 { // liveHold
		t.Fatalf("pane %v: %d bytes wait in it", p, p.Held())
	}
	w.run(t, 10*time.Second, func() bool { return !p.Restoring() && strings.Contains(paneText(t, p), "DONE") })
	text := paneText(t, p)
	if x, y := strings.Count(text, "X"), strings.Count(text, "Y"); x != 960<<10 || y != 1<<20 || strings.LastIndex(text, "X") > strings.Index(text, "Y") {
		t.Errorf("%d X and %d Y, in order %v", x, y, strings.LastIndex(text, "X") < strings.Index(text, "Y"))
	}
	if used, n := w.snaps.inUse(); used != 0 || n != 0 {
		t.Errorf("%d bytes in %d collections after the restore", used, n)
	}
}

// The stream of a restoring pane drops, and the worker opens a new one with a
// fresh snapshot. The new pane replaces the old one, whose restore stops; the
// new one restores and shows the output of the new stream, and the budget of
// both is free after.
//
// Right after the snapshot, the main loop does no restore step until the new
// stream opens, so the old restore is still running when the new pane comes.
// At the limit, the worker reads the drop only after the old restore ended,
// because it waits for that before it reads on.
func TestReopenDuringTheRestore(t *testing.T) {
	snap := bigSnapshot(t, 20000)
	for name, before := range map[string][]byte{"after the snapshot": nil, "at the limit": liveLines(20000)} {
		t.Run(name, func(t *testing.T) {
			var streams atomic.Int32
			w := newWorkerApp(t, rexPeer(t, map[string]streamPlan{"left": func(ctx context.Context, ws *websocket.Conn) {
				if streams.Add(1) == 1 {
					if chunked(ctx, ws, snap) && chunked(ctx, ws, before) {
						ws.CloseNow() // a drop, not the end of the block
					}
					return
				}
				if chunked(ctx, ws, snap) {
					ws.Write(ctx, websocket.MessageBinary, []byte("SECOND STREAM"))
				}
			}}), 64<<20, 10*time.Second)
			w.open("left")
			var first *pane.Pane
			stepping := len(before) > 0 // at the limit the restore must go on
			for deadline := time.After(5 * time.Second); first == nil || w.panes["left"] == first; {
				var steps <-chan struct{}
				if stepping {
					steps = w.restoreWork()
				}
				select {
				case m := <-w.dataCh:
					if m.opened && first != nil && first.Restoring() != !stepping {
						t.Fatalf("the old restore runs %v when the new stream opens", first.Restoring())
					}
					w.handlePane(m)
					if p := w.panes["left"]; first == nil && p != nil && p.Restoring() {
						first = p
					}
				case <-steps:
					w.restoreStep()
				case <-deadline:
					t.Fatal("the worker did not open a new stream")
				}
			}
			if first.Restoring() {
				t.Error("the old pane still restores after its replacement")
			}
			w.run(t, 10*time.Second, func() bool {
				p := w.panes["left"]
				return p != first && p != nil && !p.Restoring() && strings.Contains(paneText(t, p), "SECOND STREAM")
			})
			if used, n := w.snaps.inUse(); used != 0 || n != 0 || len(w.restoring) != 0 || w.liveWorkers.Load() != 1 {
				t.Errorf("%d bytes in %d collections, %d restores, %d workers", used, n, len(w.restoring), w.liveWorkers.Load())
			}
		})
	}
}
