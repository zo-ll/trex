package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/text"
	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
)

// maxItemText is no limit in practice: Rex takes less for a whole question.
const maxItemText = 1 << 20

// questionList is the list of a pick. It lays out its lines for the width of the
// frame, so that the text that tells two items apart is in view.
type questionList struct {
	widget.Picker
	items []questionItem
	cols  int               // the frame width of the current lines
	ids   map[string]string // the ID of each line
}

// questionItem is an item of a pick, with its text on one line.
type questionItem struct {
	id, title, more string
	search          string // what the filter looks at, in lower case
	ticked          bool   // at the last layout
}

// all is the whole text of the item, the ID last.
func (it questionItem) all() string {
	return it.title + "  " + it.more + "  " + plain(it.id, maxItemText)
}

func newQuestionList(title string, p rexapi.Prompt) *questionList {
	l := &questionList{Picker: widget.Picker{Title: title, Other: p.AllowOther}}
	if p.Multiple {
		l.Ticked, l.TickedMarker, l.UntickedMarker = map[string]bool{}, "[x] ", "[ ] "
	}
	for _, it := range p.Items {
		more := strings.TrimSpace(plain(it.Subtitle, maxItemText) + "  " + plain(it.Detail, maxItemText))
		q := questionItem{ticked: it.Selected, id: it.ID, title: cmp.Or(plain(it.Title, maxItemText), plain(it.ID, maxItemText), "-"), more: more}
		q.search = strings.ToLower(q.all())
		l.items = append(l.items, q)
	}
	l.Match = l.match
	return l
}

// match returns the lines of the items whose text has the query, also the text
// that the line has no room for.
func (l *questionList) match(query string, lines []string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	var out []string
	for i, line := range lines {
		if strings.Contains(l.items[i].search, q) {
			out = append(out, line)
		}
	}
	return out
}

// layout makes the lines for a frame cols wide. The picker is at most 92 columns
// wide, inside a margin of 4, with a marker of 2 before each line.
func (l *questionList) layout(cols int) {
	if cols == l.cols && l.ids != nil {
		return
	}
	l.cols = cols
	room := max(min(92, cols-4)-2-len(l.TickedMarker), 1)
	for i, line := range l.Items { // the ticks go to the new lines
		l.items[i].ticked = l.Ticked[line]
	}
	clear(l.Ticked)
	lines := make([]string, len(l.items))
	same := map[string][]int{} // the items with each line
	for i, it := range l.items {
		lines[i] = join(it.title, it.more, room)
		same[lines[i]] = append(same[lines[i]], i)
	}
	// Where the lines of items are the same, each shows the place where its text
	// differs from that of the items next to it in the order of their text.
	for _, group := range same {
		if len(group) < 2 {
			continue
		}
		all := map[int]string{}
		for _, i := range group {
			all[i] = l.items[i].all()
		}
		slices.SortStableFunc(group, func(i, j int) int { return cmp.Compare(all[i], all[j]) })
		before := 0 // how much text is the same as in the item before
		for n, i := range group {
			after := 0
			if n+1 < len(group) {
				after = samePrefix(all[i], all[group[n+1]])
			}
			lines[i] = join(l.items[i].title, l.items[i].from(all[i], max(before, after), (room-2)/2), room)
			before = after
		}
	}
	l.Items, l.ids = make([]string, len(lines)), make(map[string]string, len(lines))
	taken := map[string]bool{}
	for _, line := range lines {
		taken[line] = true
	}
	used := map[string]bool{}
	for i, line := range lines {
		if used[line] { // nothing else tells it apart, so it gets its number
			number := "  #" + strconv.Itoa(i+1)
			line = text.Clip(line, room-len(number)) + number
			for taken[line] {
				line += "'"
			}
			taken[line] = true
		}
		used[line] = true
		l.Items[i], l.ids[line] = line, l.items[i].id
		if l.Ticked != nil && l.items[i].ticked {
			l.Ticked[line] = true
		}
	}
}

// from returns the text of the item, which is all, from a little before byte at,
// where it starts to differ from another item. The line has room for at least
// width columns of it, so the place itself shows.
func (it questionItem) from(all string, at, width int) string {
	id := len(all) - len(plain(it.id, maxItemText))
	for _, start := range []int{id, len(it.title) + 2} { // a whole ID or detail, if the place is near its start
		if at >= start && at-start <= min(12, width/2) {
			return strings.TrimSpace(all[start:])
		}
	}
	at = min(at, len(all)-1) // the other item can have more text after all of this one
	at = max(at-min(8, max(width/2-3, 0)), 0)
	for at > 0 && !utf8.RuneStart(all[at]) {
		at--
	}
	if at == 0 {
		return strings.TrimSpace(all)
	}
	return "…" + strings.TrimSpace(all[at:])
}

// samePrefix returns how many bytes at the start of a and b are the same.
func samePrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// join puts title and more on a line of room columns. If they do not fit, more
// gets at least half of it.
func join(title, more string, room int) string {
	if more == "" {
		return cut(title, room)
	}
	left := max(room-2-text.DisplayWidth(more), (room-2)/2)
	title = cut(title, left)
	return title + "  " + cut(more, room-2-text.DisplayWidth(title))
}

// cut shortens s to room columns, with a mark at the end.
func cut(s string, room int) string {
	if text.DisplayWidth(s) <= room {
		return s
	}
	return text.Clip(s, max(room-1, 0)) + "…"
}

func (l *questionList) Draw(f *screen.Frame) {
	l.layout(f.Cols)
	l.Picker.Draw(f)
}

// answer is the answer for the server: the chosen IDs, in the order of the items,
// or the typed text.
func (l *questionList) answer() map[string]any {
	if text, ok := l.Typed(); ok {
		return map[string]any{"text": text}
	}
	if l.Ticked == nil {
		return map[string]any{"ids": []string{l.ids[l.Choice()]}}
	}
	ids := []string{} // not null if none is chosen
	for _, line := range l.Items {
		if l.Ticked[line] {
			ids = append(ids, l.ids[line])
		}
	}
	return map[string]any{"ids": ids}
}

// Key keeps the list open at Enter while there is nothing to pick: to close it
// would cancel the action.
func (l *questionList) Key(k input.Key) (done, ok bool) {
	done, ok = l.Picker.Key(k)
	return done && (ok || k.Name != input.KeyEnter), ok
}

// pasteLine pastes text into the filter of a list. A tab is a space there, as in
// the lines of the list.
func pasteLine(p *widget.Picker, s string) { p.Paste(strings.ReplaceAll(s, "\t", " ")) }
