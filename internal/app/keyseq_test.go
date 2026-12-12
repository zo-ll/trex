package app

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/rexinput"
)

// A sequence can name each key by what it types or by its physical key. A key
// that does not continue a sequence ends it and goes nowhere; the next key
// goes to the pane again.
func TestSequenceSpellings(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.bindings = []rexapi.Binding{bind("alt+[KeyQ] p [Digit3]", "pane.zoom"), bind("alt+q n", "window.new")}
	if got := typed(a, log, alt('q'), r('p'), r('3')); got != "session.zoom_block" {
		t.Errorf("logical and physical spellings: %q", got)
	}
	if got := typed(a, log, alt('q'), r('n')); got != "session.new_window" {
		t.Errorf("the second binding: %q", got)
	}
	if got := typed(a, log, alt('q'), r('p'), r('4')); got != "" || len(a.pending) != 0 {
		t.Errorf("a failed continuation sent %q, pending %v", got, a.pending)
	}
	if got := typed(a, log, r('4')); got != "client.key" {
		t.Errorf("after it: %q", got)
	}
}

// A blocked sequence of a mode waits for its rest, as a binding does, and a
// reload ends what waits.
func TestBlockedPrefixWaits(t *testing.T) {
	a, log := modeApp(t, false)
	info := a.modeInfo["more"]
	info.Blocked = [][]string{{"d", "d"}}
	a.modeInfo["more"] = info
	typed(a, log, alt('w'))
	if got := typed(a, log, r('d')); got != "" || len(a.pending) != 1 {
		t.Fatalf("the first blocked key sent %q, pending %v", got, a.pending)
	}
	a.applyKeymap(&rexapi.Keymap{Bindings: a.bindings, Modes: []rexapi.Mode{info, {Name: "resize", Exclusive: true}}})
	if len(a.pending) != 0 {
		t.Errorf("pending %v after the reload", a.pending)
	}
}

// In an exclusive mode, a reload ends a sequence that waits: the key after it
// starts the sequence again. In a mode for one key, only the whole sequence
// ends the mode.
func TestModeSequenceAndReload(t *testing.T) {
	a, log := modeApp(t, false)
	km := &rexapi.Keymap{Bindings: a.bindings, Modes: []rexapi.Mode{{Name: "more", Blocked: [][]string{{"alt+x"}}}, {Name: "resize", Exclusive: true}}}
	typed(a, log, alt('r'), r('g'))
	a.applyKeymap(km)
	if len(a.pending) != 0 || a.modeName() != "resize" {
		t.Fatalf("pending %v, mode %q after the reload", a.pending, a.modeName())
	}
	if got := typed(a, log, r('g')); got != "" || len(a.pending) != 1 {
		t.Errorf("g after the reload sent %q, pending %v", got, a.pending)
	}
	if got := typed(a, log, r('g')); got != "session.resize_pane" {
		t.Errorf("g g: %q", got)
	}

	a, log = modeApp(t, true)
	typed(a, log, alt('r'), r('g'))
	if a.modeName() != "resize" {
		t.Error("the first key of a sequence ended the mode for one key")
	}
	if got := typed(a, log, r('g'), r('l')); got != "session.resize_pane client.key" || a.modeName() != "" {
		t.Errorf("g g, l: %q, mode %q", got, a.modeName())
	}
}

// findBinding with the spellings of each key read once finds the binding that
// the spellings of each key, read for each binding, find: the same keymap
// order, modifiers, physical and logical names, and keys without spellings.
func TestFindBindingLikeEachKeyAlone(t *testing.T) {
	keys := []input.Key{
		{Rune: 'q', Mods: input.ModAlt}, {Rune: 'Q', Mods: input.ModAlt}, {Rune: 'p'}, {Rune: 'P'}, {Rune: '3'},
		{Rune: 'x', Mods: input.ModCtrl | input.ModAlt}, {Name: input.KeyEscape}, {Name: input.KeyLeft, Mods: input.ModShift},
		{Name: "f5"}, {Rune: 'é'}, {Name: "no-such-key"},
	}
	var names []string
	for _, k := range keys {
		names = append(names, rexinput.Spellings(k)...)
	}
	names = append(names, "alt+z", "ctrl+p")
	rng := rand.New(rand.NewPCG(3, 4))
	modes := []string{"", "", "m"}
	actions := []string{"pane.zoom", "no.such", "window.new"}
	for range 2000 {
		a, _ := testApp(t, twoPanes(), "left")
		for range 1 + rng.IntN(12) {
			b := rexapi.Binding{Mode: modes[rng.IntN(len(modes))], Action: actions[rng.IntN(len(actions))]}
			for range 1 + rng.IntN(3) {
				b.Keys = append(b.Keys, names[rng.IntN(len(names))])
			}
			a.bindings = append(a.bindings, b)
		}
		var seq []input.Key
		for range 1 + rng.IntN(3) {
			seq = append(seq, keys[rng.IntN(len(keys))])
		}
		for _, mode := range []string{"", "m"} {
			var want *rexapi.Binding
			for i := range a.bindings {
				b := &a.bindings[i]
				if b.Mode == mode && len(b.Keys) >= len(seq) && eachKeyStarts(b.Keys, seq) && a.canPerform(b.Action) {
					want = b
					break
				}
			}
			if got := a.findBinding(mode, typedKeys(seq)); got != want {
				t.Fatalf("keys %+v in mode %q of %+v: got %+v, want %+v", seq, mode, a.bindings, got, want)
			}
		}
	}
}

// eachKeyStarts is the match of each binding before #89: it reads the
// spellings of each typed key again.
func eachKeyStarts(bound []string, typed []input.Key) bool {
	for i, k := range typed {
		if !slices.Contains(rexinput.Spellings(k), bound[i]) {
			return false
		}
	}
	return true
}

// The lookup of one key that no binding takes reads its spellings once: its
// allocations do not grow with the bindings.
func TestUnboundKeyReadsSpellingsOnce(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector changes the allocations")
	}
	allocs := func(n int) float64 {
		a, _ := testApp(t, twoPanes(), "left")
		for i := range n {
			a.bindings = append(a.bindings, rexapi.Binding{Keys: []string{"alt+" + string(rune('a'+i%26)), "x"}, Action: "pane.zoom"})
		}
		return testing.AllocsPerRun(50, func() { a.findBinding("", typedKeys([]input.Key{{Rune: 'x'}})) })
	}
	if one, many := allocs(1), allocs(100); many != one {
		t.Errorf("%v allocations with 1 binding, %v with 100", one, many)
	}
}
