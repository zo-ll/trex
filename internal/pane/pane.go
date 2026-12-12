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
func (p *Pane) Close() {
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

// snapLimit is the most snapshot bytes a pane collects. A full Rex
// scrollback with a different color in each cell gave a snapshot of 26 MiB;
// the limit leaves room for more, and keeps a snapshot that does not end from
// taking all memory.
var snapLimit = 256 << 20 // a variable for tests

// snapMagic starts each snapshot. A u16 version follows it, then records of
// u16 tag, u32 length, u32 CRC32C and the payload. FINISH has tag 6.
const snapMagic = "GHOSTSNP"

// collect adds data to the snapshot and returns the offset of the first byte
// after its FINISH record, or -1 while the snapshot is incomplete. Each
// record is read once, also when it comes in many chunks. Only the snapshot
// counts for snapLimit, not the live output after FINISH in the same chunk.
// While the snapshot is incomplete, Snap holds less than snapLimit.
func (p *Pane) collect(data []byte) (int, error) {
	const finish, head = 6, 10
	p.Snap = append(p.Snap, data...)
	b := p.Snap
	if p.snapOff == 0 {
		n := min(len(b), len(snapMagic))
		if string(b[:n]) != snapMagic[:n] {
			return -1, errors.New("stream does not start with a snapshot")
		}
		if len(b) < head {
			return -1, nil
		}
		p.snapOff = head
	}
	for {
		if p.snapOff+head > snapLimit {
			return -1, errTooLarge()
		}
		if p.snapOff+head > len(b) {
			return -1, nil
		}
		tag := binary.LittleEndian.Uint16(b[p.snapOff:])
		n := int(binary.LittleEndian.Uint32(b[p.snapOff+2:]))
		if n > snapLimit-p.snapOff-head {
			return -1, errTooLarge()
		}
		end := p.snapOff + head + n
		if end > len(b) {
			return -1, nil
		}
		if tag == finish {
			return end, nil
		}
		p.snapOff = end
	}
}

// errTooLarge is the error for a snapshot larger than snapLimit.
func errTooLarge() error { return fmt.Errorf("snapshot larger than %d MiB", snapLimit>>20) }

// Failed returns why the pane cannot use its snapshot, or nil.
func (p *Pane) Failed() error { return p.failed }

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
	live := p.Ready()
	if !live {
		end, err := p.collect(data)
		if err != nil {
			return false, p.fail(err)
		}
		if end < 0 {
			return false, nil
		}
		d, err := libghostty.NewSnapshotDecoderBytes(p.Snap[:end])
		if err != nil {
			return false, p.fail(err)
		}
		_ = d.SetCompressHistory(true) // only saves memory, see compress.go
		term, err := d.Decode()
		d.Close()
		if err != nil {
			return false, p.fail(err)
		}
		p.SetTerminal(term)
		data = append([]byte(nil), p.Snap[end:]...)
		p.Snap, p.snapOff = nil, 0
	}
	return p.write(data) > 0 && live, nil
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
