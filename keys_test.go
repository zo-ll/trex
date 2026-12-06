package main

import (
	"reflect"
	"testing"

	"github.com/zo-ll/tide"
)

func TestRexKey(t *testing.T) {
	cases := []struct {
		in              tide.Key
		key, mods, text string
		unshifted       int
	}{
		{tide.Key{Rune: 'a'}, "key_a", "", "a", 'a'},
		{tide.Key{Rune: 'A'}, "key_a", "shift", "A", 'a'},
		// Only letters and digits sit where a US keyboard has them on the
		// user's layouts; on an Italian one "?" is shift+' and "[" is
		// AltGr+è, so other runes are unidentified, with their text.
		{tide.Key{Rune: '?'}, "unidentified", "", "?", '?'},
		{tide.Key{Rune: '['}, "unidentified", "", "[", '['},
		{tide.Key{Rune: '+'}, "unidentified", "", "+", '+'},
		{tide.Key{Rune: 'ì'}, "unidentified", "", "ì", 'ì'},
		{tide.Key{Rune: '\'', Mods: tide.ModAlt}, "unidentified", "alt", "", '\''},
		// A ctrl chord on punctuation carries its character as text:
		// Rex builds the control byte from it.
		{tide.Key{Rune: '/', Mods: tide.ModCtrl}, "unidentified", "ctrl", "/", '/'},
		{tide.Key{Rune: ']', Mods: tide.ModCtrl}, "unidentified", "ctrl", "]", ']'},
		{tide.Key{Rune: '\\', Mods: tide.ModCtrl}, "unidentified", "ctrl", "\\", '\\'},
		// Text only where it gives programs what they got before.
		{tide.Key{Rune: ']', Mods: tide.ModCtrl | tide.ModAlt}, "unidentified", "ctrl+alt", "]", ']'},
		{tide.Key{Rune: '[', Mods: tide.ModCtrl}, "unidentified", "ctrl", "", '['},
		{tide.Key{Rune: '@', Mods: tide.ModCtrl}, "unidentified", "ctrl", "", '@'},
		{tide.Key{Rune: '.', Mods: tide.ModCtrl}, "unidentified", "ctrl", "", '.'},
		{tide.Key{Rune: 'è', Mods: tide.ModCtrl}, "unidentified", "ctrl", "", 'è'},
		{tide.Key{Rune: '/', Mods: tide.ModCtrl | tide.ModShift}, "unidentified", "shift+ctrl", "", '/'},
		{tide.Key{Rune: 'c', Mods: tide.ModCtrl}, "key_c", "ctrl", "", 'c'},
		{tide.Key{Rune: 'é'}, "unidentified", "", "é", 'é'},
		{tide.Key{Name: tide.KeyUp, Mods: tide.ModAlt}, "arrow_up", "alt", "", 0},
		{tide.Key{Name: tide.KeyEnter}, "enter", "", "", '\r'},
		{tide.Key{Name: tide.KeySpace}, "space", "", " ", ' '},
	}
	// Ctrl+alt on a shifted ASCII character sends nothing.
	for _, k := range []tide.Key{{Rune: '<', Mods: tide.ModCtrl | tide.ModAlt}, {Rune: '#', Mods: tide.ModCtrl | tide.ModAlt | tide.ModShift}} {
		if ev, ok := rexKey(k); ok {
			t.Errorf("%+v: sent %+v, want nothing", k, *ev)
		}
	}
	for _, c := range cases {
		got, ok := rexKey(c.in)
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
		in   tide.Key
		want []string
	}{
		{tide.Key{Rune: 'h', Mods: tide.ModAlt}, []string{"alt+h", "alt+[KeyH]"}},
		{tide.Key{Rune: 'H', Mods: tide.ModAlt}, []string{"alt+shift+h", "alt+shift+[KeyH]"}},
		{tide.Key{Rune: 'h', Mods: tide.ModAlt | tide.ModShift}, []string{"alt+shift+h", "alt+shift+[KeyH]"}},
		{tide.Key{Rune: '?'}, []string{"?"}},
		{tide.Key{Rune: '['}, []string{"["}},
		{tide.Key{Rune: '\'', Mods: tide.ModAlt}, []string{"alt+'"}},
		// No physical code for punctuation: ctrl+[Backslash] names the US
		// key, which is not the Italian backslash key.
		{tide.Key{Rune: '\\', Mods: tide.ModCtrl}, []string{"ctrl+\\"}},
		{tide.Key{Rune: 'x', Mods: tide.ModCtrl | tide.ModAlt | tide.ModSuper}, []string{"ctrl+alt+cmd+x", "ctrl+alt+cmd+[KeyX]"}},
		{tide.Key{Name: tide.KeyEscape}, []string{"esc", "[Escape]"}},
		{tide.Key{Name: tide.KeyLeft, Mods: tide.ModAlt}, []string{"alt+left", "alt+[ArrowLeft]"}},
		{tide.Key{Name: tide.KeyPageUp}, []string{"pageup", "[PageUp]"}},
		{tide.Key{Rune: 'é'}, []string{"é"}},
	}
	for _, c := range cases {
		if got := keySpellings(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: got %q, want %q", c.in, got, c.want)
		}
	}
}
