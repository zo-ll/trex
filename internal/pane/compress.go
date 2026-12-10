package pane

import "go.mitchellh.com/libghostty"

// Scrollback takes most of the memory of a pane: 200,000 lines take about
// 250 MiB, and 13 MiB compressed. libghostty can compress it without a change
// of its contents, and restores what the user scrolls to. It does so only
// when asked. trex asks in a goroutine of its own, the compressor: for a
// quiet pane, and for a pane that holds more than busyLimit uncompressed
// while output arrives.

// compression is how far the scrollback of a pane is compressed. The numbers
// are activity tokens of libghostty, which change with the contents.
type compression struct {
	seen uint64 // at the last call of WantsCompress
	done uint64 // when the last pass was complete
	any  bool   // a pass was complete, so done is valid
}

// FeedChunk is the most stream bytes that trex gives a pane at once. Each
// byte of text can take some hundred bytes of scrollback until it is
// compressed, so 64 KiB of output grows a pane by about 12 MiB at most
// before the compressor can take its turn.
const FeedChunk = 64 << 10

// busyLimit is how much scrollback a pane can hold uncompressed while it gets
// output. The usual output of a command stays below it, and waits until the
// pane is quiet, as before.
const busyLimit = 8 << 20

// WantsCompress reports whether the pane has scrollback to compress and did
// not change since the last call. Call it at regular times, with the lock.
func (p *Pane) WantsCompress() bool {
	if !p.Ready() {
		return false
	}
	now, err := p.Term.CompressionActivity()
	if err != nil || p.compress.any && now == p.compress.done {
		return false
	}
	quiet := now == p.compress.seen
	p.compress.seen = now
	return quiet
}

// Busy reports whether the pane holds more than busyLimit of scrollback that
// is not compressed. Call it after output, with the lock.
func (p *Pane) Busy() bool {
	if !p.Ready() {
		return false
	}
	m, err := p.Term.MemoryUsage()
	if err != nil || !m.CompressionSupported {
		return false
	}
	t := m.Total()
	return t.ResidentBytes-t.CompressedBytes > busyLimit
}

// CompressStep does a small part of the compression, with the lock. It
// reports whether there is more to do. New output does not stop it: the
// compressor works while output arrives, too.
func (p *Pane) CompressStep() (more bool) {
	if !p.Ready() {
		return false
	}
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
