package pane

import "go.mitchellh.com/libghostty"

// Scrollback takes most of the memory of a pane: about 70 MiB after a lot of
// output. libghostty can compress it without a change of its contents, and
// restores what the user scrolls to. It does so only when asked, which is
// when a pane is quiet, or holds more than busyLimit uncompressed: output that
// does not stop, such as a long build log, would keep all of it otherwise.

// busyLimit is how much a pane with output can hold uncompressed.
const busyLimit = 8 << 20

// Flood is the output of one pane between two calls of WantsCompress from
// which on the pane waits until it is quiet, even when it holds more than
// busyLimit uncompressed. It needs the memory again
// at once, so the compression makes trex slower than the output, and a key
// waits behind it. Each pane counts its own output: several moderate writers
// together are no flood, and their scrollback must not grow without limit.
const Flood = 2 << 20

// compression is how far the scrollback of a pane is compressed. The numbers
// are activity tokens of libghostty, which change with the contents.
type compression struct {
	seen uint64 // at the last call of WantsCompress
	done uint64 // when the last pass was complete
	any  bool   // a pass was complete, so done is valid
	fed  int    // bytes fed since the last call of WantsCompress
}

// WantsCompress reports whether the pane has scrollback to compress, and did
// not change since the last call or, without a Flood of output since then,
// holds a lot. Call it at regular times.
func (p *Pane) WantsCompress() bool {
	busy := p.compress.fed < Flood
	p.compress.fed = 0
	if !p.Ready() || p.Restoring() {
		return false // the restore compresses the history that it adds
	}
	now, err := p.Term.CompressionActivity()
	if err != nil || p.compress.any && now == p.compress.done {
		return false
	}
	quiet := now == p.compress.seen
	p.compress.seen = now
	return quiet || busy && p.uncompressed() > busyLimit
}

// uncompressed returns how many bytes the pane holds uncompressed, or 0 when
// the platform cannot compress them.
func (p *Pane) uncompressed() uint64 {
	m, err := p.Term.MemoryUsage()
	if err != nil || !m.CompressionSupported {
		return 0
	}
	t := m.Total()
	return t.ResidentBytes - t.CompressedBytes
}

// CompressStep does a small part of the compression. It reports whether there
// is more to do now. Output between two steps does not stop it.
func (p *Pane) CompressStep() (more bool) {
	res, err := p.Term.Compress(libghostty.TerminalCompressionIncremental)
	if err == nil && res == libghostty.TerminalCompressionPending {
		return true
	}
	// Complete, not supported, or failed: nothing to do until a change.
	if now, err := p.Term.CompressionActivity(); err == nil {
		p.compress.done, p.compress.any = now, true
	}
	return false
}
