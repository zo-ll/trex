package app

import (
	"time"

	"github.com/zo-ll/trex/internal/pane"
)

// lockedWait is how long the compressor sleeps when the main loop holds the
// lock of each pane that it has work for.
const lockedWait = 200 * time.Microsecond

// compressor compresses the scrollback of panes in a goroutine of its own, so
// that the main loop goes on with keys, output and frames meanwhile (#71).
// It holds the lock of one pane for one incremental step at a time. It takes
// the panes in turn, so a large one does not hold back the others.
//
// It never waits for the lock of a pane: it goes on with the next pane, and
// comes back on its next pass. During a burst the main loop gives the lock of
// a pane back and takes it again at once, many times. Go's mutex hands such a
// lock to a goroutine that waits only after 1 ms, so a compressor that waited
// did about one step for each millisecond and fell behind.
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
		next, stepped := work[:0], false
		for _, p := range work {
			if !p.TryLock() {
				next = append(next, p) // in use: the next pass
				continue
			}
			more := !p.Closed() && p.CompressStep()
			p.Unlock()
			stepped = true
			if more {
				next = append(next, p)
			}
		}
		clear(work[len(next):])
		work = next
		if !stepped {
			time.Sleep(lockedWait)
		}
	}
}
