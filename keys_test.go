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
		// Rex builds the control byte of a ctrl chord from the key, and
		// the byte depends only on the character: the US key names it.
		{tide.Key{Rune: '/', Mods: tide.ModCtrl}, "slash", "ctrl", "", '/'},
		{tide.Key{Rune: ']', Mods: tide.ModCtrl}, "bracket_right", "ctrl", "", ']'},
		{tide.Key{Rune: '\\', Mods: tide.ModCtrl}, "backslash", "ctrl", "", '\\'},
		{tide.Key{Rune: '?', Mods: tide.ModCtrl}, "slash", "shift+ctrl", "", '/'},
		{tide.Key{Rune: 'c', Mods: tide.ModCtrl}, "key_c", "ctrl", "", 'c'},
		{tide.Key{Rune: 'é'}, "unidentified", "", "é", 'é'},
		{tide.Key{Name: tide.KeyUp, Mods: tide.ModAlt}, "arrow_up", "alt", "", 0},
		{tide.Key{Name: tide.KeyEnter}, "enter", "", "", '\r'},
		{tide.Key{Name: tide.KeySpace}, "space", "", " ", ' '},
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
