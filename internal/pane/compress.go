package pane

import (
	"time"

	"go.mitchellh.com/libghostty"
)

// Scrollback takes most of the memory of a pane: 200,000 lines take about
// 250 MiB, and 13 MiB compressed. libghostty can compress it without a change
// of its contents, and restores what the user scrolls to. It does so only
// when asked: when a pane is quiet, and also while it gets output, in short
// steps (CompressBusy), so that a long burst does not hold all of it.

// compression is how far the scrollback of a pane is compressed. The numbers
// are activity tokens of libghostty, which change with the contents.
type compression struct {
	seen uint64 // at the last call of WantsCompress
	done uint64 // when the last pass was complete
	any  bool   // a pass was complete, so done is valid
}

// FeedChunk is the most stream bytes that trex gives a pane at once. Each
// byte of text can take some hundred bytes of scrollback until it is
// compressed, so 64 KiB of output grows a pane by about 12 MiB at most.
const FeedChunk = 64 << 10

// busyBudget is the most time that one call of CompressBusy takes, so a key
// never waits long. The output of one FeedChunk needs about 2 ms.
const busyBudget = 10 * time.Millisecond

// busyLimit is how much scrollback a pane can hold uncompressed while it gets
// output. Compression during output costs time that the pass when the pane is
// quiet does not cost the output, so the usual output of a command, below
// the limit, waits for that pass, and only a large burst is compressed at once.
const busyLimit = 8 << 20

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

// CompressBusy compresses the scrollback that new output made, when the pane
// holds more than busyLimit of it uncompressed, so a long burst of output
// does not hold it all. Call it after output. It stops after busyBudget; the
// rest waits for the next call, or for the pane to be quiet. It does nothing
// if the pane did not change since the last complete pass.
func (p *Pane) CompressBusy() {
	if !p.Ready() {
		return
	}
	now, err := p.Term.CompressionActivity()
	if err != nil || p.compress.any && now == p.compress.done {
		return
	}
	if m, err := p.Term.MemoryUsage(); err != nil || m.Total().ResidentBytes-m.Total().CompressedBytes <= busyLimit {
		return // the pass when the pane is quiet does it
	}
	for start := time.Now(); time.Since(start) < busyBudget; {
		res, err := p.Term.Compress(libghostty.TerminalCompressionIncremental)
		if err == nil && res == libghostty.TerminalCompressionPending {
			continue
		}
		// Complete, not supported, or failed: nothing to do until a change.
		if now, err = p.Term.CompressionActivity(); err == nil {
			p.compress.done, p.compress.any = now, true
		}
		return
	}
}
