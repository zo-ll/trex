package app

import "github.com/zo-ll/trex/internal/pane"

// compressor compresses the scrollback of panes in a goroutine of its own, so
// that the main loop goes on with keys, output and frames meanwhile (#71).
// It holds the lock of one pane for one incremental step at a time, and it
// never waits for a lock while it holds one. It takes the panes in turn, so
// a large one does not hold back the others.
type compressor struct {
	in   chan *pane.Pane
	done chan struct{}
}

func startCompressor() *compressor {
	c := &compressor{in: make(chan *pane.Pane, 64), done: make(chan struct{})}
	go c.run()
	return c
}

// want gives the compressor a pane to compress. It never waits: when the
// queue is full, the pane comes again with its next output or quiet tick.
func (c *compressor) want(p *pane.Pane) {
	if c == nil { // tests without a compressor
		return
	}
	select {
	case c.in <- p:
	default:
	}
}

// stop ends the compressor and waits until it uses no pane any more.
func (c *compressor) stop() {
	if c == nil {
		return
	}
	close(c.in)
	<-c.done
}

func (c *compressor) run() {
	defer close(c.done)
	var work []*pane.Pane
	add := func(p *pane.Pane) {
		for _, w := range work {
			if w == p {
				return
			}
		}
		work = append(work, p)
	}
	for {
		if len(work) == 0 {
			p, ok := <-c.in
			if !ok {
				return
			}
			add(p)
		}
	more:
		for {
			select {
			case p, ok := <-c.in:
				if !ok {
					return
				}
				add(p)
			default:
				break more
			}
		}
		next := work[:0]
		for _, p := range work {
			p.Lock()
			more := !p.Closed() && p.CompressStep()
			p.Unlock()
			if more {
				next = append(next, p)
			}
		}
		clear(work[len(next):])
		work = next
	}
}
