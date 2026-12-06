package pane

import "go.mitchellh.com/libghostty"

// Scrollback takes most of the memory of a pane: about 70 MiB after a lot of
// output. libghostty can compress it without a change of its contents, and
// restores what the user scrolls to. It does so only when asked, which is
// when a pane is quiet.

// compression is how far the scrollback of a pane is compressed. The numbers
// are activity tokens of libghostty, which change with the contents.
type compression struct {
	seen uint64 // at the last call of WantsCompress
	done uint64 // when the last pass was complete
	any  bool   // a pass was complete, so done is valid
}

// WantsCompress reports whether the pane has scrollback to compress and did
// not change since the last call. Call it at regular times.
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

// CompressStep does a small part of the compression. It reports whether there
// is more to do now; there is not when the pane changed meanwhile.
func (p *Pane) CompressStep() (more bool) {
	now, err := p.Term.CompressionActivity()
	if err != nil || now != p.compress.seen {
		return false
	}
	res, err := p.Term.Compress(libghostty.TerminalCompressionIncremental)
	if err == nil && res == libghostty.TerminalCompressionPending {
		return true
	}
	// Complete, not supported, or failed: nothing to do until a change.
	if now, err = p.Term.CompressionActivity(); err == nil {
		p.compress.done, p.compress.any = now, true
	}
	return false
}
