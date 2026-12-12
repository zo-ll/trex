// Package pane keeps the terminal of one Rex block and draws it.
package pane

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/zo-ll/tide/screen"
	"go.mitchellh.com/libghostty"
)

// Pane holds the local terminal state for one Rex block. It is used only from
// the main loop goroutine, because libghostty objects are not thread safe.
type Pane struct {
	BlockID string
	Worker  int // the stream worker that feeds this pane
	nonce   uint64
	marker  []byte // "\x1b_rex1;<nonce>;"

	Snap    []byte // snapshot bytes until the snapshot is complete
	snapOff int    // where the next record of Snap starts; 0 before the header
	failed  error  // the snapshot cannot be used; the pane takes no more data
	Term    *libghostty.Terminal
	rs      *libghostty.RenderState
	rows    [][]screen.Cell // the screen as of the last update
	pending []byte          // stream bytes held back because they may start a Rex APC
	gen     uint64          // counts the writes to the terminal, see Gen

	compress compression
	restore  *restore // the history that the pane still restores, or nil
	closed   bool

	ReqCols int // size last requested with terminal.resize
	ReqRows int
	Cancel  func()
}

// New returns a pane that waits for its snapshot. cancel stops its stream.
func New(blockID string, nonce uint64, cancel func()) *Pane {
	return &Pane{
		BlockID: blockID,
		nonce:   nonce,
		marker:  []byte("\x1b_rex1;" + strconv.FormatUint(nonce, 10) + ";"),
		Cancel:  cancel,
	}
}

// SetTerminal makes the pane ready: it shows term from now on. The first
// draw makes what the pane needs to draw, so a pane that is never shown does
// not have it.
func (p *Pane) SetTerminal(term *libghostty.Terminal) {
	p.Term = term
}

// Release frees what the pane keeps to draw: its copy of the screen and its
// render state. Call it when the pane leaves the screen. The next draw reads
// the whole screen from the terminal again, which keeps all of its contents.
// Without it, 50 windows of one pane each keep about 30 MiB more.
func (p *Pane) Release() {
	if p.rs != nil {
		p.rs.Close()
		p.rs = nil
	}
	p.rows = nil
}

// Drawable reports whether the pane keeps what it needs to draw: it was drawn
// and not released after.
func (p *Pane) Drawable() bool { return p.rs != nil }

// Ready reports whether the snapshot came, so the pane has a terminal.
func (p *Pane) Ready() bool { return p.Term != nil }

// MouseTracking reports whether the program in the pane asked for mouse
// reports, such as vim with mouse=a. The local terminal replays the same
// stream as the server's, so its modes match the program's.
func (p *Pane) MouseTracking() bool {
	if !p.Ready() {
		return false
	}
	for _, m := range []libghostty.Mode{
		libghostty.ModeMouseEventX10, libghostty.ModeMouseEventNormal,
		libghostty.ModeMouseEventButton, libghostty.ModeMouseEventAny,
	} {
		if on, err := p.Term.Mode(m); err == nil && on {
			return true
		}
	}
	return false
}

// ShowsHistory reports whether the user scrolled the pane into its local
// scrollback. The program does not know about that: it would read mouse
// positions on its live screen, not on the history trex shows.
func (p *Pane) ShowsHistory() bool {
	if !p.Ready() {
		return false
	}
	live, err := p.Term.ViewportActive()
	return err == nil && !live
}

// Close stops the stream and frees the terminal.
// A second Close does nothing.
func (p *Pane) Close() {
	if p.closed {
		return
	}
	p.closed = true
	if p.Cancel != nil {
		p.Cancel()
	}
	p.endRestore() // the decoder before the terminal that it fills
	if p.rs != nil {
		p.rs.Close()
	}
	if p.Term != nil {
		p.Term.Close()
	}
}

// snapLimit is the most snapshot bytes a pane collects. A full Rex
// scrollback with a different color in each cell gave a snapshot of 26 MiB;
// the limit leaves room for more, and keeps a snapshot that does not end from
// taking all memory.
var snapLimit = 256 << 20 // a variable for tests

// snapMagic starts each snapshot. A u16 version follows it, then records of
// u16 tag, u32 length, u32 CRC32C and the payload. FINISH has tag 6.
const snapMagic = "GHOSTSNP"

// collect adds data to the snapshot and returns the offset of the first byte
// after its FINISH record, or -1 while the snapshot is incomplete. A stream
// worker collects the snapshot before it comes here (see Collector), so data
// usually holds all of it: then the pane keeps no copy of it.
func (p *Pane) collect(data []byte) (int, error) {
	if len(p.Snap) == 0 {
		p.Snap = data[:len(data):len(data)] // an append makes a copy
	} else {
		p.Snap = append(p.Snap, data...)
	}
	off, end, err := scan(p.Snap, p.snapOff)
	p.snapOff = off
	return end, err
}

// scan reads the records of snapshot b from off, the start of the first
// record that it did not read, or 0 before the header. It returns where the
// next record starts and, when b holds all of the snapshot, the offset of the
// first byte after its FINISH record, else -1. Each record is read once, also
// when it comes in many chunks. Only the snapshot counts for snapLimit, not
// the live output after FINISH. While the snapshot is incomplete, b holds less
// than snapLimit of it.
func scan(b []byte, off int) (next, end int, err error) {
	const finish, head = 6, 10
	if off == 0 {
		n := min(len(b), len(snapMagic))
		if string(b[:n]) != snapMagic[:n] {
			return 0, -1, errors.New("stream does not start with a snapshot")
		}
		if len(b) < head {
			return 0, -1, nil
		}
		off = head
	}
	for {
		if off+head > snapLimit {
			return off, -1, errTooLarge()
		}
		if off+head > len(b) {
			return off, -1, nil
		}
		tag := binary.LittleEndian.Uint16(b[off:])
		n := int(binary.LittleEndian.Uint32(b[off+2:]))
		if n > snapLimit-off-head {
			return off, -1, errTooLarge()
		}
		end := off + head + n
		if end > len(b) {
			return off, -1, nil
		}
		if tag == finish {
			return off, end, nil
		}
		off = end
	}
}

// recordEnd returns where the record at off of b ends, if b holds its
// header, else 0.
func recordEnd(b []byte, off int) int {
	if off == 0 || off+10 > len(b) {
		return 0
	}
	return off + 10 + int(binary.LittleEndian.Uint32(b[off+2:]))
}

// Collector collects the snapshot at the start of a stream, before a pane
// gets it. Each growth of its memory goes through reserve first, so the
// snapshots of all panes can share a budget.
type Collector struct {
	buf []byte
	off int
}

// Add adds data and returns the offset of the first byte after the FINISH
// record, or -1 while the snapshot is incomplete. Before its buffer grows, it
// calls reserve with the bytes that it adds to the capacity; an error of
// reserve stops it. The buffer grows to at most the end of the record that it
// collects, so it holds little memory that it does not need.
func (c *Collector) Add(data []byte, reserve func(n int) error) (int, error) {
	if need := len(c.buf) + len(data); need > cap(c.buf) {
		size := max(need, min(2*cap(c.buf), snapLimit))
		if end := recordEnd(c.buf, c.off); end >= need {
			size = min(size, end)
		}
		if err := reserve(size - cap(c.buf)); err != nil {
			return -1, err
		}
		grown := make([]byte, len(c.buf), size)
		copy(grown, c.buf)
		c.buf = grown
	}
	c.buf = append(c.buf, data...)
	off, end, err := scan(c.buf, c.off)
	c.off = off
	return end, err
}

// Bytes returns what the collector holds: the snapshot and, after it, the
// start of the live output.
func (c *Collector) Bytes() []byte { return c.buf }

// Held returns the bytes that the collector holds in memory.
func (c *Collector) Held() int { return cap(c.buf) }

// errTooLarge is the error for a snapshot larger than snapLimit.
func errTooLarge() error { return fmt.Errorf("snapshot larger than %d MiB", snapLimit>>20) }

// Failed returns why the pane cannot use its snapshot, or nil.
func (p *Pane) Failed() error { return p.failed }

// FailSnapshot records that the stream of the pane cannot give its snapshot,
// such as one that stopped coming. The pane then takes no more data.
func (p *Pane) FailSnapshot(err error) {
	if p.failed == nil {
		p.fail(err)
	}
}

// fail records that the snapshot cannot be used, and frees it.
func (p *Pane) fail(err error) error {
	p.failed, p.Snap, p.snapOff = err, nil, 0
	return err
}

// Feed passes stream bytes to the pane: the snapshot first, then live
// output. output reports program output after the snapshot, not counting
// Rex's own messages, such as a resize. After an error, the pane drops all
// data: its stream cannot be used, and only a new stream brings a snapshot.
func (p *Pane) Feed(data []byte) (output bool, err error) {
	p.compress.fed += len(data)
	if p.failed != nil {
		return false, nil
	}
	if r := p.restore; r != nil {
		// Output must come after all the history, as after a full decode: an
		// erase of the scrollback, a reset or a resize acts on all of it.
		r.held = append(r.held, data...)
		return false, nil
	}
	live := p.Ready()
	if !live {
		end, err := p.collect(data)
		if err != nil {
			return false, p.fail(err)
		}
		if end < 0 {
			return false, nil
		}
		// Ready restores what the pane shows; RestoreStep restores the
		// older history later, a page at a time, so that a large snapshot
		// does not stop the main loop. The decoder reads the snapshot in
		// place until its end.
		d, err := libghostty.NewSnapshotDecoderBytes(p.Snap[:end])
		if err != nil {
			return false, p.fail(err)
		}
		_ = d.SetCompressHistory(true) // only saves memory, see compress.go
		term, err := d.Ready()
		if err == nil {
			p.SetTerminal(term)
			var more bool
			if more, err = d.Next(); err == nil && more {
				// More history: the output that came with the snapshot
				// waits for it.
				p.gen++
				p.restore = &restore{dec: d, src: p.Snap[:end], held: append([]byte(nil), p.Snap[end:]...)}
				p.Snap, p.snapOff = nil, 0
				return false, nil
			}
		}
		d.Close()
		if err != nil {
			return false, p.fail(err)
		}
		data = append([]byte(nil), p.Snap[end:]...) // a small snapshot: all there
		p.Snap, p.snapOff = nil, 0
	}
	return p.write(data) > 0 && live, nil
}

// restore is the history of a snapshot that the pane still restores, and the
// output that waits for it.
type restore struct {
	dec  *libghostty.SnapshotDecoder // nil once all pages are there
	src  []byte                      // the snapshot, which dec reads until it ends
	held []byte                      // stream bytes, in their order, for after the history
	done func()                      // runs once, when the restore ends; see WhenRestored
}

// heldStep is the most output that one RestoreStep writes.
const heldStep = 64 << 10

// Restoring reports whether the pane still restores the history of its
// snapshot, or writes the output that waited for it. Its terminal shows the
// screen of the snapshot already.
func (p *Pane) Restoring() bool { return p.restore != nil }

// Held returns the bytes of output that wait for the restore.
func (p *Pane) Held() int {
	if p.restore == nil {
		return 0
	}
	return len(p.restore.held)
}

// WhenRestored runs done once when the restore ends: after its last page and
// the output that waited, at an error, or at Close. Without a restore, it runs
// done now. The snapshot that the decoder reads stays in memory until then.
func (p *Pane) WhenRestored(done func()) {
	if p.restore == nil {
		done()
		return
	}
	p.restore.done = done
}

// Step is what one RestoreStep did.
type Step struct {
	More   bool  // the restore goes on
	Shift  int   // rows added above the screen that the terminal shows
	Output bool  // it wrote program output that waited
	Err    error // the history is not valid: the pane failed
}

// RestoreStep does a short part of the restore: one record of the history,
// a page or the pixels of an image, or, after the last one, up to heldStep of
// the output that waited, in its order. A page of the screen that the
// terminal shows adds rows above it: its rows and scrollback move down by
// Shift, and Gen changes. An error ends the restore and fails the pane, as a
// snapshot that is not valid; the output that waited is dropped.
func (p *Pane) RestoreStep() Step {
	r := p.restore
	if r == nil {
		return Step{}
	}
	if r.dec != nil {
		more, err := r.dec.Next()
		if err != nil {
			p.endRestore()
			p.fail(err)
			return Step{Err: err}
		}
		var shift int
		if more {
			pr, perr := r.dec.Progress()
			active, aerr := p.Term.ActiveScreen()
			if perr == nil && aerr == nil && pr.Kind == libghostty.SnapshotDecoderProgressKindPage && pr.Screen == active {
				shift = int(pr.Rows)
			}
			if pr.Rows > 0 {
				p.gen++ // the rows of the history moved
			}
		} else {
			r.dec.Close() // all of the history is there
			r.dec, r.src = nil, nil
		}
		return Step{More: true, Shift: shift}
	}
	n := p.heldPart(r.held)
	output := p.write(r.held[:n]) > 0
	r.held = r.held[n:]
	if len(r.held) == 0 {
		p.endRestore()
		return Step{Output: output}
	}
	return Step{More: true, Output: output}
}

// heldPart returns how much of held the next step writes: at most heldStep,
// and never more than one message of Rex, such as a resize, so that each has a
// step of its own: a resize reflows all the history, which can take tens of
// milliseconds. A part ends before a message that starts in it, and after one
// that it starts with or that the last part began. A message that does not
// end within heldStep goes on in the next part, as write holds it back.
func (p *Pane) heldPart(held []byte) int {
	limit := min(len(held), heldStep)
	st := []byte("\x1b\\")
	if len(p.pending) > 0 && p.continuesMarker(held) {
		if end := bytes.Index(held[:limit], st); end >= 0 {
			return end + len(st)
		}
		return limit
	}
	switch i := bytes.Index(held[:limit], p.marker); {
	case i > 0:
		return i // the message starts the next part
	case i == 0:
		if end := bytes.Index(held[len(p.marker):limit], st); end >= 0 {
			return len(p.marker) + end + len(st)
		}
	}
	return limit
}

// continuesMarker reports whether the bytes that write holds back, followed by
// held, start a message of Rex. The held back bytes alone can be only an ESC.
func (p *Pane) continuesMarker(held []byte) bool {
	start := append(append([]byte(nil), p.pending...), held[:min(len(held), len(p.marker))]...)
	return bytes.HasPrefix(start, p.marker) || bytes.HasPrefix(p.marker, start)
}

// endRestore frees the decoder, the snapshot and the output that waited, and
// runs done.
func (p *Pane) endRestore() {
	r := p.restore
	if r == nil {
		return
	}
	p.restore = nil
	if r.dec != nil {
		r.dec.Close()
	}
	r.dec, r.src, r.held = nil, nil, nil
	if r.done != nil {
		r.done()
	}
}

// Gen changes when the contents of the terminal can change: with output and
// with a resize. Other calls, such as a scroll or a selection, keep it. What
// was read from the terminal at a Gen stays true while Gen stays the same.
func (p *Pane) Gen() uint64 { return p.gen }

// write sends program output to the terminal and applies Rex's own APC
// messages, which mark where a resize takes effect in the byte stream. It
// returns how many bytes of program output it sent.
func (p *Pane) write(data []byte) (n int) {
	if len(data) > 0 {
		p.gen++
	}
	buf := data
	if len(p.pending) > 0 {
		buf = append(p.pending, data...)
		p.pending = nil
	}
	for len(buf) > 0 {
		i := bytes.Index(buf, p.marker)
		if i < 0 {
			// Hold back a tail that could be the start of the marker.
			keep := partialSuffix(buf, p.marker)
			p.Term.VTWrite(buf[:len(buf)-keep])
			if keep > 0 {
				p.pending = append([]byte(nil), buf[len(buf)-keep:]...)
			}
			return n + len(buf) - keep
		}
		p.Term.VTWrite(buf[:i])
		n += i
		rest := buf[i+len(p.marker):]
		j := bytes.Index(rest, []byte("\x1b\\"))
		if j < 0 {
			p.pending = append([]byte(nil), buf[i:]...)
			return n
		}
		p.handleRex(rest[:j])
		buf = rest[j+2:]
	}
	return n
}

// partialSuffix returns the length of the longest suffix of b that is a
// proper prefix of m.
func partialSuffix(b, m []byte) int {
	n := len(m) - 1
	if n > len(b) {
		n = len(b)
	}
	for ; n > 0; n-- {
		if bytes.Equal(b[len(b)-n:], m[:n]) {
			return n
		}
	}
	return 0
}

func (p *Pane) handleRex(js []byte) {
	var m struct {
		Type  string `json:"type"`
		Cols  uint16 `json:"cols"`
		Rows  uint16 `json:"rows"`
		CellW uint32 `json:"cell_width_px"`
		CellH uint32 `json:"cell_height_px"`
	}
	if json.Unmarshal(js, &m) != nil {
		return
	}
	switch m.Type {
	case "resize":
		if m.Cols > 0 && m.Rows > 0 {
			_ = p.Term.Resize(m.Cols, m.Rows, m.CellW, m.CellH)
		}
	}
}
