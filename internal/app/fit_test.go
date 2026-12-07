package app

import (
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
)

// Text in the status line is cut between characters, not inside an emoji that
// is a sequence of runes.
func TestCutWholeCharacters(t *testing.T) {
	const thumb = "👍🏽" // two cells
	for w, want := range []string{"", "a", "a", "a" + thumb, "a" + thumb + "b", "a" + thumb + "b"} {
		if got := fit("a"+thumb+"b", w); got != want {
			t.Errorf("fit in %d cells: %+q, want %+q", w, got, want)
		}
	}
	a := &app{}
	a.search.typed = []rune("a" + thumb + "b")
	for w, want := range []string{"", "b", "b", thumb + "b", "a" + thumb + "b", "a" + thumb + "b"} {
		if got := a.searchText(w); got != "/"+want+"▏" {
			t.Errorf("search text in %d cells: %+q, want %+q", w, got, want)
		}
	}
	a.search.typing = true
	for _, want := range []string{"a" + thumb, "a", ""} {
		a.searchKey(nil, input.Key{Name: input.KeyBackspace})
		if got := string(a.search.typed); got != want || !a.search.typing {
			t.Errorf("after Backspace: %+q, typing %v, want %+q", got, a.search.typing, want)
		}
	}
	// In a long text, the end is still cut between characters.
	const flag = "🇮🇹"
	tabs := "PENDING" + strings.Repeat("\t", 300) + "OK"
	for _, c := range []struct {
		typed string
		width int
		want  string
	}{
		{strings.Repeat(flag, 58) + "!", 6, flag + flag + "!"},
		{strings.Repeat(flag, 1000) + thumb, 7, flag + flag + thumb},
		{tabs, 20, tabs},
	} {
		a.search.typed = []rune(c.typed)
		if got := a.searchText(c.width); got != "/"+c.want+"▏" {
			t.Errorf("end of a long text: %+q, want %+q", got, c.want)
		}
	}
	a.search.typed = []rune(strings.Repeat(flag, 1000) + thumb)
	for _, want := range []int{2000, 1998} {
		a.searchKey(nil, input.Key{Name: input.KeyBackspace})
		if got := len(a.search.typed); got != want {
			t.Errorf("after Backspace in a long text: %d runes, want %d", got, want)
		}
	}
}
