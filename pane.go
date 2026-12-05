package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strconv"

	"go.mitchellh.com/libghostty"
)

// pane holds the local terminal state for one Rex block. It is used only from
// the main loop goroutine, because libghostty objects are not thread safe.
type pane struct {
	blockID string
	worker  int // the stream worker that feeds this pane
	nonce   uint64
	marker  []byte // "\x1b_rex1;<nonce>;"

	snap    []byte // snapshot bytes until the snapshot is complete
	term    *libghostty.Terminal
	rs      *libghostty.RenderState
	pending []byte // stream bytes held back because they may start a Rex APC

	reqCols int // size last requested with terminal.resize
	reqRows int
	cancel  func()
}

func newPane(blockID string, nonce uint64, cancel func()) *pane {
	return &pane{
		blockID: blockID,
		nonce:   nonce,
		marker:  []byte("\x1b_rex1;" + strconv.FormatUint(nonce, 10) + ";"),
		cancel:  cancel,
	}
}

func (p *pane) ready() bool { return p.term != nil }

// mouseTracking reports whether the program in the pane asked for mouse
// reports, such as vim with mouse=a. The local terminal replays the same
// stream as the server's, so its modes match the program's.
func (p *pane) mouseTracking() bool {
	if !p.ready() {
		return false
	}
	for _, m := range []libghostty.Mode{
		libghostty.ModeMouseEventX10, libghostty.ModeMouseEventNormal,
		libghostty.ModeMouseEventButton, libghostty.ModeMouseEventAny,
	} {
		if on, err := p.term.Mode(m); err == nil && on {
			return true
		}
	}
	return false
}

// showsHistory reports whether the user scrolled the pane into its local
// scrollback. The program does not know about that: it would read mouse
// positions on its live screen, not on the history trex shows.
func (p *pane) showsHistory() bool {
	if !p.ready() {
		return false
	}
	live, err := p.term.ViewportActive()
	return err == nil && !live
}

// title is the title that a program in the pane set, or "". The snapshot
// carries it, and a reset in the stream clears it.
func (p *pane) title() string {
	if !p.ready() {
		return ""
	}
	t, _ := p.term.Title()
	return t
}

func (p *pane) close() {
	if p.cancel != nil {
		p.cancel()
	}
	if p.rs != nil {
		p.rs.Close()
	}
	if p.term != nil {
		p.term.Close()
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

// feed passes stream bytes to the pane: the snapshot first, then live
// output. output reports program output after the snapshot, not counting
// Rex's own messages, such as a resize.
func (p *pane) feed(data []byte) (output bool, err error) {
	live := p.ready()
	if !live {
		p.snap = append(p.snap, data...)
		end := snapshotEnd(p.snap)
		if end < 0 {
			return false, nil
		}
		d, err := libghostty.NewSnapshotDecoderBytes(p.snap[:end])
		if err != nil {
			return false, err
		}
		term, err := d.Decode()
		d.Close()
		if err != nil {
			return false, err
		}
		rs, err := libghostty.NewRenderState()
		if err != nil {
			term.Close()
			return false, err
		}
		p.term, p.rs = term, rs
		rest := append([]byte(nil), p.snap[end:]...)
		p.snap = nil
		data = rest
	}
	return p.write(data) > 0 && live, nil
}

// write sends program output to the terminal and applies Rex's own APC
// messages, which mark where a resize takes effect in the byte stream. It
// returns how many bytes of program output it sent.
func (p *pane) write(data []byte) (n int) {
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
			p.term.VTWrite(buf[:len(buf)-keep])
			if keep > 0 {
				p.pending = append([]byte(nil), buf[len(buf)-keep:]...)
			}
			return n + len(buf) - keep
		}
		p.term.VTWrite(buf[:i])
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

func (p *pane) handleRex(js []byte) {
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
			_ = p.term.Resize(m.Cols, m.Rows, m.CellW, m.CellH)
		}
	}
}
