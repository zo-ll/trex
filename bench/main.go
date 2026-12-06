// bench compares trex with tmux: key latency, output speed, start time,
// memory and CPU time. Run it with "make bench".
package main

import (
	"flag"
	"fmt"
	"math/rand"
	"os"
	"slices"
	"time"
)

var self string // this binary, which also is the program in the panes

func main() {
	paneMode := flag.String("pane", "", "internal: run as the program in a pane")
	bin := flag.String("trex", "./trex", "the trex binary to test")
	keys := flag.Int("keys", 500, "key presses per latency test")
	runs := flag.Int("runs", 5, "runs per output and start test")
	flag.Parse()
	if *paneMode != "" {
		paneMain(*paneMode)
		return
	}
	var err error
	if self, err = os.Executable(); err != nil {
		fatal(err)
	}
	targets := []target{direct{}, &tmux{}, &trex{bin: *bin}}

	fmt.Printf("%dx%d cells, %d keys, %d runs, %d MiB payloads\n", cols, rows, *keys, *runs, payloadSize>>20)
	fmt.Println("\nKey latency (ms)           p50     p90     p99     max")
	for _, flood := range []bool{false, true} {
		for _, t := range targets {
			if _, ok := t.(direct); ok && flood {
				continue
			}
			with(t, flood, 1, func(h *host) error { return latency(t, h, flood, *keys) })
		}
	}

	fmt.Println("\nOutput, median         time ms    MiB/s  to terminal KiB  client CPU ms  server CPU ms")
	for _, t := range targets {
		with(t, false, 1, func(h *host) error { return output(t, h, *runs) })
	}

	fmt.Println("\nStart, attach to an existing session (ms)   median     max")
	for _, t := range targets[1:] {
		with(t, false, 1, func(*host) error { return startTime(t, *runs*4) })
	}

	fmt.Println("\nIdle         windows  client MiB  server MiB  client CPU %  server CPU %")
	for _, n := range []int{1, 10, 50} {
		for _, t := range targets[1:] {
			with(t, false, n, func(h *host) error { return idle(t, h, n) })
		}
	}
}

func fatal(err error) { fmt.Fprintln(os.Stderr, "bench:", err); os.Exit(1) }

// with runs f with a client that is attached and shows the echo program.
func with(t target, flood bool, windows int, f func(*host) error) {
	err := func() error {
		defer t.teardown()
		if err := t.setup(flood, windows); err != nil {
			return err
		}
		time.Sleep(500 * time.Millisecond) // the programs in the panes start
		h, _, err := attach(t)
		if err != nil {
			return err
		}
		defer h.stop()
		time.Sleep(time.Second)
		return f(h)
	}()
	if err != nil {
		fatal(fmt.Errorf("%s: %w", t.name(), err))
	}
}

// attach starts a client and returns the time until it shows the pane.
func attach(t target) (*host, time.Duration, error) {
	env, argv := t.client()
	h, err := startHost(env, argv...)
	if err != nil {
		return nil, 0, err
	}
	ch := h.expect(string(readyMark))
	t0 := time.Now()
	if err := h.start(); err != nil {
		return nil, 0, err
	}
	select {
	case at := <-ch:
		return h, at.Sub(t0), nil
	case <-time.After(15 * time.Second):
		h.stop()
		return nil, 0, fmt.Errorf("the client did not show the pane")
	}
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func pct(d []time.Duration, p float64) float64 {
	return ms(d[min(int(p*float64(len(d))), len(d)-1)])
}

func latency(t target, h *host, flood bool, n int) error {
	var d []time.Duration
	for i := 0; i < n+20; i++ {
		// A random pause, so the keys do not follow a timer of the client.
		time.Sleep(20*time.Millisecond + time.Duration(rand.Int63n(int64(30*time.Millisecond))))
		l, err := h.press(string(rune('a'+i%26)), echoMark(i), 10*time.Second)
		if err != nil {
			return err
		}
		if i >= 20 { // the first ones warm up
			d = append(d, l)
		}
	}
	slices.Sort(d)
	name := t.name()
	if flood {
		name += " + busy pane"
	}
	fmt.Printf("%-22s %7.2f %7.2f %7.2f %7.2f\n", name, pct(d, .5), pct(d, .9), pct(d, .99), pct(d, 1))
	return nil
}

func output(t target, h *host, runs int) error {
	n := 0
	for k, kind := range payloadKinds {
		var d []time.Duration
		var out int64
		var cc, sc time.Duration
		for r := 0; r < runs; r++ {
			b0, c0, s0 := h.total(), measure(h.cmd.Process.Pid), measure(t.server())
			l, err := h.press(string(rune('1'+k)), doneMark(n), 60*time.Second)
			if err != nil {
				return err
			}
			n++
			time.Sleep(300 * time.Millisecond)
			d = append(d, l)
			out += h.total() - b0
			cc += measure(h.cmd.Process.Pid).cpu - c0.cpu
			sc += measure(t.server()).cpu - s0.cpu
		}
		slices.Sort(d)
		m := d[len(d)/2]
		fmt.Printf("%-7s %-12s %10.0f %8.0f %16d %14.0f %14.0f\n", t.name(), kind, ms(m),
			float64(payloadSize>>20)/m.Seconds(), out/int64(runs)/1024, ms(cc)/float64(runs), ms(sc)/float64(runs))
	}
	if t.server() != 0 {
		time.Sleep(2 * time.Second)
		fmt.Printf("%-7s memory afterwards: client %.1f MiB, server %.1f MiB\n", t.name(),
			float64(measure(h.cmd.Process.Pid).pssKB)/1024, float64(measure(t.server()).pssKB)/1024)
	}
	return nil
}

func startTime(t target, runs int) error {
	var d []time.Duration
	for r := 0; r < runs; r++ {
		h, l, err := attach(t)
		if err != nil {
			return err
		}
		h.stop()
		d = append(d, l)
		time.Sleep(100 * time.Millisecond)
	}
	slices.Sort(d)
	fmt.Printf("%-40s %9.1f %7.1f\n", t.name(), pct(d, .5), pct(d, 1))
	return nil
}

func idle(t target, h *host, windows int) error {
	time.Sleep(2 * time.Second)
	const span = 5 * time.Second
	c0, s0 := measure(h.cmd.Process.Pid), measure(t.server())
	time.Sleep(span)
	c, s := measure(h.cmd.Process.Pid), measure(t.server())
	p := func(a, b usage) float64 { return 100 * (b.cpu - a.cpu).Seconds() / span.Seconds() }
	fmt.Printf("%-12s %7d %11.1f %11.1f %13.1f %13.1f\n", t.name(), windows,
		float64(c.pssKB)/1024, float64(s.pssKB)/1024, p(c0, c), p(s0, s))
	return nil
}
