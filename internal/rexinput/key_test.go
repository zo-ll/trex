package rexinput

import (
	"reflect"
	"slices"
	"testing"

	"github.com/zo-ll/tide/input"
)

func TestRexKey(t *testing.T) {
	cases := []struct {
		in              input.Key
		key, mods, text string
		unshifted       int
	}{
		{input.Key{Rune: 'a'}, "key_a", "", "a", 'a'},
		{input.Key{Rune: 'A'}, "key_a", "shift", "A", 'a'},
		// Only letters and digits sit where a US keyboard has them on the
		// user's layouts; on an Italian one "?" is shift+' and "[" is
		// AltGr+è, so other runes are unidentified, with their text.
		{input.Key{Rune: '?'}, "unidentified", "", "?", '?'},
		{input.Key{Rune: '['}, "unidentified", "", "[", '['},
		{input.Key{Rune: '+'}, "unidentified", "", "+", '+'},
		{input.Key{Rune: 'ì'}, "unidentified", "", "ì", 'ì'},
		{input.Key{Rune: '\'', Mods: input.ModAlt}, "unidentified", "alt", "", '\''},
		// A ctrl chord on punctuation carries its character as text:
		// Rex builds the control byte from it.
		{input.Key{Rune: '/', Mods: input.ModCtrl}, "unidentified", "ctrl", "/", '/'},
		{input.Key{Rune: ']', Mods: input.ModCtrl}, "unidentified", "ctrl", "]", ']'},
		{input.Key{Rune: '\\', Mods: input.ModCtrl}, "unidentified", "ctrl", "\\", '\\'},
		// Text only where it gives programs what they got before.
		{input.Key{Rune: ']', Mods: input.ModCtrl | input.ModAlt}, "unidentified", "ctrl+alt", "]", ']'},
		{input.Key{Rune: '[', Mods: input.ModCtrl}, "unidentified", "ctrl", "", '['},
		{input.Key{Rune: '@', Mods: input.ModCtrl}, "unidentified", "ctrl", "", '@'},
		{input.Key{Rune: '.', Mods: input.ModCtrl}, "unidentified", "ctrl", "", '.'},
		{input.Key{Rune: 'è', Mods: input.ModCtrl}, "unidentified", "ctrl", "", 'è'},
		{input.Key{Rune: '/', Mods: input.ModCtrl | input.ModShift}, "unidentified", "shift+ctrl", "", '/'},
		{input.Key{Rune: 'c', Mods: input.ModCtrl}, "key_c", "ctrl", "", 'c'},
		{input.Key{Rune: 'é'}, "unidentified", "", "é", 'é'},
		{input.Key{Name: input.KeyUp, Mods: input.ModAlt}, "arrow_up", "alt", "", 0},
		{input.Key{Name: input.KeyEnter}, "enter", "", "", '\r'},
		{input.Key{Name: input.KeySpace}, "space", "", " ", ' '},
	}
	// Ctrl+alt on a shifted ASCII character sends nothing.
	for _, k := range []input.Key{{Rune: '<', Mods: input.ModCtrl | input.ModAlt}, {Rune: '#', Mods: input.ModCtrl | input.ModAlt | input.ModShift}} {
		if ev, ok := Key(k); ok {
			t.Errorf("%+v: sent %+v, want nothing", k, *ev)
		}
	}
	for _, c := range cases {
		got, ok := Key(c.in)
		if !ok {
			t.Fatalf("%v: not mapped", c.in)
		}
		if got.Key != c.key || got.Mods != c.mods || got.Text != c.text || got.Unshifted != c.unshifted {
			t.Errorf("%v: got %+v", c.in, *got)
		}
	}
}

// Bindings name keys as the server spells them; see
// TestKeymapMatchesLikeServer for the server's own matching.
func TestKeySpellings(t *testing.T) {
	cases := []struct {
		in   input.Key
		want []string
	}{
		{input.Key{Rune: 'h', Mods: input.ModAlt}, []string{"alt+h", "alt+[KeyH]"}},
		{input.Key{Rune: 'H', Mods: input.ModAlt}, []string{"alt+shift+h", "alt+shift+[KeyH]"}},
		{input.Key{Rune: 'h', Mods: input.ModAlt | input.ModShift}, []string{"alt+shift+h", "alt+shift+[KeyH]"}},
		{input.Key{Rune: '?'}, []string{"?"}},
		{input.Key{Rune: '['}, []string{"["}},
		{input.Key{Rune: '\'', Mods: input.ModAlt}, []string{"alt+'"}},
		// No physical code for punctuation: ctrl+[Backslash] names the US
		// key, which is not the Italian backslash key.
		{input.Key{Rune: '\\', Mods: input.ModCtrl}, []string{"ctrl+\\"}},
		{input.Key{Rune: 'x', Mods: input.ModCtrl | input.ModAlt | input.ModSuper}, []string{"ctrl+alt+cmd+x", "ctrl+alt+cmd+[KeyX]"}},
		{input.Key{Name: input.KeyEscape}, []string{"esc", "[Escape]"}},
		{input.Key{Name: input.KeyLeft, Mods: input.ModAlt}, []string{"alt+left", "alt+[ArrowLeft]"}},
		{input.Key{Name: input.KeyPageUp}, []string{"pageup", "[PageUp]"}},
		{input.Key{Rune: 'é'}, []string{"é"}},
	}
	for _, c := range cases {
		if got := Spellings(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: got %q, want %q", c.in, got, c.want)
		}
	}
}

// Parse finds the key of each spelling that Spellings gives.
func TestParse(t *testing.T) {
	for _, s := range []string{"alt+h", "alt+shift+h", "shift+h", "5", "?", "ctrl+\\", "ctrl++", "ctrl+alt+cmd+x", "esc", "alt+left",
		"shift+tab", "pageup", "f12", "é", "alt+[KeyX]", "alt+shift+[KeyH]", "[Digit1]", "alt+[ArrowLeft]"} {
		k, ok := Parse(s)
		if !ok || !slices.Contains(Spellings(k), s) {
			t.Errorf("%s: got %+v, %v, spelled %q", s, k, ok, Spellings(k))
		}
	}
	for _, s := range []string{"alt+[BracketLeft]", "hoem", ""} {
		if k, ok := Parse(s); ok {
			t.Errorf("%s: got %+v", s, k)
		}
	}
}
