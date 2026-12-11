// Package pane keeps the terminal of one Rex block and draws it.
package pane

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strconv"
	"sync"

	"github.com/zo-ll/tide/screen"
	"go.mitchellh.com/libghostty"
)

// Pane holds the local terminal state for one Rex block. libghostty objects
// are not thread safe: the main loop and the compressor use a pane only while
// they hold its lock (Lock), and the compressor checks Closed first.
type Pane struct {
	mu     sync.Mutex
	closed bool

	BlockID string
	Worker  int // the stream worker that feeds this pane
	nonce   uint64
	marker  []byte // "\x1b_rex1;<nonce>;"

	Snap    []byte // snapshot bytes until the snapshot is complete
	Term    *libghostty.Terminal
	rs      *libghostty.RenderState
	rows    [][]screen.Cell // the screen as of the last update
	pending []byte          // stream bytes held back because they may start a Rex APC

	compress compression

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

// Lock gives the caller the use of the terminal of the pane until Unlock.
func (p *Pane) Lock() { p.mu.Lock() }

// TryLock is Lock when nobody holds the lock, and reports whether it took it.
func (p *Pane) TryLock() bool { return p.mu.TryLock() }

// Unlock ends the use that Lock or TryLock gave.
func (p *Pane) Unlock() { p.mu.Unlock() }

// Closed reports whether Close freed the terminal. Call it with the lock.
func (p *Pane) Closed() bool { return p.closed }

// Close stops the stream and frees the terminal. Call it with the lock, so
// that the compressor sees Closed before it uses the terminal again.
func (p *Pane) Close() {
	p.closed = true
	if p.Cancel != nil {
		p.Cancel()
	}
	if p.rs != nil {
		p.rs.Close()
	}
	if p.Term != nil {
		p.Term.Close()
	}
}

// snapshotEnd walks the GHOSTSNP record stream and returns the offset of the
// first byte after the FINISH record, or -1 if the snapshot is incomplete.
// Layout: "GHOSTSNP", u16 version, then records of u16 tag, u32 length,
// u32 CRC32C and the payload. FINISH has tag 6.
func snapshotEnd(b []byte) int {
	const finish = 6
	if len(b) < 10 {
		return -1
	}
	off := 10
	for off+10 <= len(b) {
		tag := binary.LittleEndian.Uint16(b[off:])
		n := int(binary.LittleEndian.Uint32(b[off+2:]))
		end := off + 10 + n
		if end > len(b) {
			return -1
		}
		if tag == finish {
			return end
		}
		off = end
	}
	return -1
}

// Feed passes stream bytes to the pane: the snapshot first, then live
// output. output reports program output after the snapshot, not counting
// Rex's own messages, such as a resize.
func (p *Pane) Feed(data []byte) (output bool, err error) {
	live := p.Ready()
	if !live {
		p.Snap = append(p.Snap, data...)
		end := snapshotEnd(p.Snap)
		if end < 0 {
			return false, nil
		}
		d, err := libghostty.NewSnapshotDecoderBytes(p.Snap[:end])
		if err != nil {
			return false, err
		}
		_ = d.SetCompressHistory(true) // only saves memory, see compress.go
		term, err := d.Decode()
		d.Close()
		if err != nil {
			return false, err
		}
		p.SetTerminal(term)
		rest := append([]byte(nil), p.Snap[end:]...)
		p.Snap = nil
		data = rest
	}
	return p.write(data) > 0 && live, nil
}

// write sends program output to the terminal and applies Rex's own APC
// messages, which mark where a resize takes effect in the byte stream. It
// returns how many bytes of program output it sent.
func (p *Pane) write(data []byte) (n int) {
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
