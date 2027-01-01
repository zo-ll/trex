package app

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/text"
	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
)

// ask sends the app a question of the action act.
func ask(a *app, prompt string) {
	a.handleEvent(rexapi.Event{Type: "client_prompt_requested", Payload: fmt.Appendf(nil,
		`{"call_id":"9","action":"act","prompt":%s,"timeout_ms":30000}`, prompt)})
}

// answers returns the results and the error codes that trex sent for call 9.
func answers(t *testing.T, log []sent) string {
	t.Helper()
	var out []string
	for _, s := range log {
		if s.method != "client.reply" {
			continue
		}
		if s.payload["call_id"] != "9" {
			t.Errorf("reply to call %v", s.payload["call_id"])
		}
		if e, ok := s.payload["error"].(map[string]any); ok {
			out = append(out, e["code"].(string))
			continue
		}
		b, _ := json.Marshal(s.payload["result"])
		out = append(out, string(b))
	}
	return strings.Join(out, " ")
}

func named(name string) input.Key { return input.Key{Name: name} }

// The answers to the questions of an action that the user ran here.
func TestQuestions(t *testing.T) {
	const pick = `{"kind":"pick","title":"P","items":[{"id":"1","title":"same"},{"id":"2","title":"same"},{"id":"3","title":"last","subtitle":"sub","detail":"det"}]}`
	const items = `"items":[{"id":"1","title":"same"},{"id":"2","title":"same","selected":true},{"id":"3","title":"last"}]}`
	const several = `{"kind":"pick","title":"P","multiple":true,` + items
	const other = `{"kind":"pick","title":"P","allow_other":true,` + items
	enter, esc, down, tab := named(input.KeyEnter), named(input.KeyEscape), named(input.KeyDown), named(input.KeyTab)
	letter := func(r rune) input.Key { return input.Key{Rune: r} }
	for _, c := range []struct {
		name, prompt string
		keys         []input.Key
		want         string
	}{
		{"text", `{"kind":"input","title":"T","value":"a"}`, []input.Key{letter('b'), enter}, `{"text":"ab"}`},
		{"empty text", `{"kind":"input","title":"T"}`, []input.Key{enter}, `{"text":""}`},
		{"escape", `{"kind":"input","title":"T"}`, []input.Key{letter('b'), esc}, `{"cancelled":true}`},
		{"first", pick, []input.Key{enter}, `{"ids":["1"]}`},
		{"equal titles", pick, []input.Key{down, enter}, `{"ids":["2"]}`},
		{"filter by detail", pick, []input.Key{letter('d'), letter('e'), letter('t'), enter}, `{"ids":["3"]}`},
		{"no match stays open", pick, []input.Key{letter('z'), enter}, ``},
		{"first filter", `{"kind":"pick","title":"P","value":"la","items":[{"id":"1","title":"first"},{"id":"2","title":"last"}]}`, []input.Key{enter}, `{"ids":["2"]}`},
		{"no items", `{"kind":"pick","title":"P"}`, []input.Key{enter, esc}, `{"cancelled":true}`},
		{"a tab in the first filter", `{"kind":"pick","title":"P","value":"abc\tdef","items":[{"id":"1","title":"abcdef"},{"id":"2","title":"abc\tdef"}]}`, []input.Key{enter}, `{"ids":["2"]}`},
		{"several", several, []input.Key{tab, down, tab, enter}, `{"ids":["1","2","3"]}`},
		{"the first is chosen at the start", several, []input.Key{enter}, `{"ids":["2"]}`},
		{"none of several", several, []input.Key{down, tab, enter}, `{"ids":[]}`},
		{"several over filters", several, []input.Key{letter('l'), tab, named(input.KeyBackspace), tab, enter}, `{"ids":["1","2","3"]}`},
		{"several, cancelled", several, []input.Key{tab, esc}, `{"cancelled":true}`},
		{"several of no items", `{"kind":"pick","title":"P","multiple":true}`, []input.Key{enter}, `{"ids":[]}`},
		{"typed text", other, []input.Key{letter(' '), letter('l'), down, enter}, `{"text":" l"}`},
		{"typed text without a match", other, []input.Key{letter('z'), enter}, `{"text":"z"}`},
		{"an item in place of the text", other, []input.Key{letter('l'), enter}, `{"ids":["3"]}`},
		{"up to the text", other, []input.Key{letter('s'), named(input.KeyUp), enter}, `{"text":"s"}`},
		{"no items and no text", `{"kind":"pick","title":"P","allow_other":true}`, []input.Key{enter}, ``},
		{"the text from the action", `{"kind":"pick","title":"P","allow_other":true,"value":"new"}`, []input.Key{enter}, `{"text":"new"}`},
		{"unknown kind", `{"kind":"color","title":"P"}`, nil, `not_supported`},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			a.typedAt = time.Now() // the key that ran the action
			a.startRun("act")
			ask(a, c.prompt)
			for _, k := range c.keys {
				a.handleInput(input.Event{Kind: input.EventKey, Key: k})
			}
			if got := answers(t, *log); got != c.want || (a.question != nil) != (c.want == "") || (a.modal != nil) != (c.want == "") {
				t.Errorf("answers %q, want %q; question open: %v", got, c.want, a.modal != nil)
			}
			if count(*log, "client.key") != 0 {
				t.Error("the program got a key")
			}
		})
	}
}

// lines lays a pick out for a terminal 76 columns wide, so a line has 70.
func lines(t *testing.T, p rexapi.Prompt) *questionList {
	t.Helper()
	l := newQuestionList("P", p)
	l.layout(76)
	if len(l.ids) != len(p.Items) {
		t.Fatalf("%d different lines for %d items", len(l.ids), len(p.Items))
	}
	for i, line := range l.Items {
		if w := text.DisplayWidth(line); w > 70 {
			t.Errorf("line %d is %d columns wide", i, w)
		}
		if l.ids[line] != p.Items[i].ID {
			t.Errorf("line %d has the ID %q", i, l.ids[line])
		}
	}
	return l
}

// The part of a line that fits shows what tells the item apart from the others.
func TestQuestionLines(t *testing.T) {
	long := strings.Repeat("very long report title ", 5)
	path := strings.Repeat("/some/folder", 30)
	for _, c := range []struct {
		name  string
		items []rexapi.PromptItem
		want  []string // a part of each line
	}{
		{"subtitle after a long title", []rexapi.PromptItem{{ID: "a", Title: long, Subtitle: "staging"}, {ID: "b", Title: long, Subtitle: "production"}}, []string{"staging", "production"}},
		{"ID after a long title", []rexapi.PromptItem{{ID: "staging", Title: long}, {ID: "production", Title: long}}, []string{"staging", "production"}},
		{"end of a long title", []rexapi.PromptItem{{ID: "a", Title: long + "staging"}, {ID: "b", Title: long + "production"}}, []string{"staging", "production"}},
		{"end of a long detail", []rexapi.PromptItem{{ID: "a", Title: "x", Detail: path + "/staging"}, {ID: "b", Title: "x", Detail: path + "/production"}}, []string{"staging", "production"}},
		{"middle of long IDs", []rexapi.PromptItem{{ID: path + "/1/x", Title: "x"}, {ID: path + "/2/x", Title: "x"}, {ID: path + path + "/3", Title: "x"}}, []string{"/1/x", "/2/x", "/some"}},
		{"nothing differs", []rexapi.PromptItem{{ID: "1", Title: "x"}, {ID: "1", Title: "x"}, {ID: "1", Title: "x  1  #2"}}, []string{"x  1", "#2", "#2"}},
		{"wide characters", []rexapi.PromptItem{{ID: "a", Title: strings.Repeat("界", 60) + "一"}, {ID: "b", Title: strings.Repeat("界", 60) + "二"}}, []string{"一", "二"}},
		{"no text", []rexapi.PromptItem{{ID: "", Title: "\x1b"}}, []string{"-"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := lines(t, rexapi.Prompt{Items: c.items})
			for i, want := range c.want {
				if !strings.Contains(l.Items[i], want) {
					t.Errorf("line %q does not show %q", l.Items[i], want)
				}
			}
		})
	}
}

// A narrow terminal, such as a phone, still shows what tells the items apart.
func TestQuestionLinesInANarrowTerminal(t *testing.T) {
	for _, dir := range []string{"/project/exports/common/", "/p/exports/", "/項目/輸出/共通/", strings.Repeat("/folder", 20) + "/"} {
		for _, title := range []string{"Exported inventory", "x", "輸出した在庫の一覧"} {
			for _, multiple := range []bool{false, true} {
				l := newQuestionList("P", rexapi.Prompt{Multiple: multiple, Items: []rexapi.PromptItem{
					{ID: dir + "staging.csv", Title: title}, {ID: dir + "production.csv", Title: title}}})
				f := screen.NewFrame(32, 12)
				l.Draw(f)
				var rows []string
				for y := range f.Rows {
					row := ""
					for x := range f.Cols {
						row += f.At(x, y).Ch
					}
					rows = append(rows, row)
				}
				if all := strings.Join(rows, "\n"); !strings.Contains(all, "st") || !strings.Contains(all, "pr") {
					t.Errorf("%s %s, multiple %v:\n%s", title, dir, multiple, all)
				}
			}
		}
	}
}

// Any texts and widths give a different line for each item, which fits and keeps
// its ID and its tick.
func TestQuestionLinesOfRandomItems(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	parts := []string{"", "a", "ab", "/project/exports/", "staging.csv", ".bak", "界", "一覧", "é", "👨‍👩‍👧", " ", "  ", "\t", "\x1b", "\xff", strings.Repeat("long ", 30), "#2", "'", "…"}
	word := func() string {
		out := ""
		for range r.IntN(4) {
			out += parts[r.IntN(len(parts))]
		}
		return out
	}
	for range 5000 {
		p := rexapi.Prompt{Multiple: r.IntN(2) == 0}
		want := []string{}
		title, used := word(), map[string]bool{}
		for range r.IntN(6) {
			it := rexapi.PromptItem{ID: word(), Title: title, Selected: p.Multiple && r.IntN(2) == 0}
			if r.IntN(3) == 0 {
				it.Title, it.Subtitle, it.Detail = word(), word(), word()
			}
			if used[it.ID] { // the server refuses equal IDs
				continue
			}
			used[it.ID] = true
			p.Items = append(p.Items, it)
			if it.Selected {
				want = append(want, it.ID)
			}
		}
		l := newQuestionList("P", p)
		for range 3 {
			l.Draw(screen.NewFrame(r.IntN(130), r.IntN(15)))
			if len(l.ids) != len(p.Items) {
				t.Fatalf("%d lines for %+v at %d columns", len(l.ids), p.Items, l.cols)
			}
			if p.Multiple && !slices.Equal(l.answer()["ids"].([]string), want) {
				t.Fatalf("answer %q, want %q, for %+v at %d columns", l.answer()["ids"], want, p.Items, l.cols)
			}
		}
	}
}

// A pick can have 2000 items, also with long texts that differ only at the end.
func TestQuestionWithManyItems(t *testing.T) {
	for _, id := range []string{"", strings.Repeat("long/path/", 90)} {
		var items []rexapi.PromptItem
		for i := range 2000 {
			items = append(items, rexapi.PromptItem{ID: id + fmt.Sprint(i), Title: "same"})
		}
		start := time.Now()
		lines(t, rexapi.Prompt{Items: items})
		if d := time.Since(start); d > 2*time.Second { // a small part of that, without -race
			t.Errorf("the list took %v", d)
		}
	}
}

// The filter finds text that the line has no room for, and a resize keeps the
// selection.
func TestQuestionFilterAndResize(t *testing.T) {
	l := lines(t, rexapi.Prompt{Items: []rexapi.PromptItem{
		{ID: "1", Title: "x", Detail: strings.Repeat("word ", 40) + "needle"}, {ID: "2", Title: "y"}, {ID: "3", Title: strings.Repeat("z", 90) + " needle"},
	}})
	pasteLine(&l.Picker, "needle")
	l.Key(named(input.KeyDown))
	l.layout(40)
	if got := l.ids[l.Choice()]; got != "3" {
		t.Fatalf("selected %q", got)
	}
}

// A paste goes into the filter of a list.
func TestPasteIntoPick(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.startRun("act")
	ask(a, `{"kind":"pick","title":"T","items":[{"id":"1","title":"same"},{"id":"2","title":"last one"}]}`)
	a.handleInput(input.Event{Kind: input.EventPaste, Paste: "last\none"})
	a.handleInput(input.Event{Kind: input.EventKey, Key: named(input.KeyEnter)})
	if got := answers(t, *log); got != `{"ids":["2"]}` {
		t.Fatalf("answers %q", got)
	}
}

// A paste goes into the text, on one line.
func TestPasteIntoQuestion(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.startRun("act")
	ask(a, `{"kind":"input","title":"T","value":"a"}`)
	a.handleInput(input.Event{Kind: input.EventPaste, Paste: "b\nc"})
	a.handleInput(input.Event{Kind: input.EventKey, Key: named(input.KeyEnter)})
	if got := answers(t, *log); got != `{"text":"ab c"}` || count(*log, "block.event") != 0 {
		t.Fatalf("answers %q, sent %q", got, methods(*log))
	}
}

// A question of an action that the user did not run here leaves the keys to the
// program. The status line tells of it, and the user opens it.
func TestQuestionOfAnotherClient(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.serverActions = map[string]string{"act": "Do It"}
	typeKeys(a, "l")
	ask(a, `{"kind":"input","title":"T"}`)
	a.checkQuestion(time.Now().Add(10 * time.Second))
	a.handleInput(input.Event{Kind: input.EventKey, Key: named(input.KeyEnter)})
	if a.modal != nil || count(*log, "client.key") != 2 || answers(t, *log) != "" {
		t.Fatalf("open %v, sent %q", a.modal != nil, methods(*log))
	}
	if line := statusLine(a, 80); !strings.Contains(line, "Do It asks: click here") {
		t.Fatalf("status line %q", line)
	}
	a.bindings = []rexapi.Binding{{Keys: []string{"alt+q", "a"}, Action: questionAction}}
	if line := statusLine(a, 80); !strings.Contains(line, "Do It asks: alt+q a") {
		t.Fatalf("status line with a key %q", line)
	}
	a.barSpots[0].click()
	if a.modal == nil {
		t.Fatal("the question does not open")
	}
	if p := a.modal.w.(*widget.Prompt); p.Title != "T (Do It)" {
		t.Errorf("title %q", p.Title)
	}
	if line := statusLine(a, 80); strings.Contains(line, "asks") {
		t.Errorf("status line of the open question %q", line)
	}
}

// An action that works for a while before it asks: the user types meanwhile, so
// the question waits. The next question of the same action, right after an answer,
// opens at once.
func TestQuestionAfterTyping(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.startRun("act")
	typeKeys(a, "l")
	ask(a, `{"kind":"input","title":"T"}`)
	if a.modal != nil {
		t.Fatal("the question took the keys")
	}
	a.showQuestion()
	a.handleInput(input.Event{Kind: input.EventKey, Key: named(input.KeyEnter)})
	ask(a, `{"kind":"input","title":"T2"}`)
	if a.modal == nil {
		t.Fatal("the next question does not open")
	}
	a.handleInput(input.Event{Kind: input.EventKey, Key: named(input.KeyEnter)})
	a.runs[0].asksBy = time.Now() // the action works for a while
	a.startRun("other")           // that changes nothing for act
	ask(a, `{"kind":"input","title":"T3"}`)
	if a.modal != nil {
		t.Fatal("a late question took the keys")
	}
}

// The pane that had the focus at the start of an action, also if a request before
// it moved the focus and its view comes later.
func TestRunKnowsItsPane(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	focus := func(block string) {
		v := *a.view
		v.Revision++
		v.Windows = append([]rexapi.Window(nil), v.Windows...)
		v.Windows[0].FocusedBlockID = block
		a.view = &v
	}
	old := func(r *actionRun) *actionRun { r.at = r.at.Add(-time.Second); return r }
	if a.endRun(old(a.startRun("same"))) {
		t.Error("moved without a move")
	}
	run := old(a.startRun("moved"))
	focus("right")
	if !a.endRun(run) {
		t.Error("a move went unseen")
	}
	run = a.startRun("quick") // it can move the focus itself
	focus("left")
	if a.endRun(run) {
		t.Error("an action that ends at once counts as moved")
	}
	a.changing++ // a focus request is on its way
	run = old(a.startRun("after a request"))
	a.changing--
	a.changed = a.view.Revision + 1
	focus("right")
	a.runSteps() // the view came
	if run.block != "right" || a.endRun(run) {
		t.Errorf("the action started in %q", run.block)
	}
	// A view with more changes, or a later request: the pane at the start is not
	// known, so a slow action counts as moved.
	for _, later := range []func(){func() { focus("left") }, func() { a.focuses++ }} {
		a.changing++
		run = old(a.startRun("unsure"))
		a.changing--
		a.changed = a.view.Revision + 1
		focus("right")
		later()
		a.runSteps()
		if !a.endRun(run) {
			t.Errorf("trex took %q for the pane at the start", run.block)
		}
	}
	if len(a.runs) != 0 {
		t.Errorf("%d runs stay", len(a.runs))
	}
}

// What an action queued for its session does not run in another one.
func TestQueuedActionsOfAnotherSession(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.performQueued([]rexapi.QueuedAction{{Action: "pane.close"}, {Action: "client.keys"}}, "session:old", false)
	if len(*log) != 0 || a.modal == nil || !strings.Contains(a.msg, "pane.close not run") {
		t.Fatalf("sent %q, list %v, notice %q", methods(*log), a.modal != nil, a.msg)
	}
	for _, names := range []map[string]bool{anySession, anyPane} {
		for name := range names {
			if _, ok := actions[name]; !ok {
				t.Errorf("no action %s", name)
			}
		}
	}
}

// After a question, another pane got the focus: what the action queued was about
// the pane from before.
func TestQueuedActionsAfterFocusMove(t *testing.T) {
	queued := []rexapi.QueuedAction{{Action: "pane.close"}, {Action: "window.new"}}
	for _, moved := range []bool{false, true} {
		a, log := testApp(t, twoPanes(), "left")
		a.performQueued(queued, a.sid, moved)
		if got := count(*log, "block.close"); (got == 0) != moved || count(*log, "session.new_window") != 1 {
			t.Errorf("moved %v: sent %q", moved, methods(*log))
		}
	}
}

// The filter takes a long text whole.
func TestLongFilter(t *testing.T) {
	path := strings.Repeat("/folder", 2000)
	l := lines(t, rexapi.Prompt{Items: []rexapi.PromptItem{{ID: path + "/staging.md", Title: "x"}, {ID: path + "/production.md", Title: "x"}}})
	pasteLine(&l.Picker, path+"/production.md\n")
	if got := l.ids[l.Choice()]; got != path+"/production.md" {
		t.Fatalf("selected %q", got)
	}
}

// A resize lays out the lines again, and the ticks stay with their items.
func TestTicksStayAtAResize(t *testing.T) {
	long := strings.Repeat("long title ", 9)
	p := rexapi.Prompt{Multiple: true, Items: []rexapi.PromptItem{{ID: "a", Title: long + "one"}, {ID: "b", Title: long + "two", Selected: true}, {ID: "c", Title: "c"}}}
	l := newQuestionList("P", p)
	l.layout(100)
	l.Key(named(input.KeyTab))
	before := l.Items[0]
	for _, cols := range []int{40, 76, 20} {
		l.Draw(screen.NewFrame(cols, 20))
		if got := fmt.Sprint(l.answer()["ids"]); got != "[a b]" || len(l.Ticked) != 2 {
			t.Errorf("%d columns: answer %s, ticked %v", cols, got, l.Ticked)
		}
	}
	if l.Items[0] == before {
		t.Error("the lines did not change")
	}
}

// The notice names only what opens the question in the present mode.
func TestQuestionNoticeInModes(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.bindings = []rexapi.Binding{{Keys: []string{"alt+u"}, Action: questionAction}}
	ask(a, `{"kind":"input","title":"T"}`)
	if got := a.questionNotice(); got != "act asks: alt+u" {
		t.Errorf("notice %q", got)
	}
	a.passing = true
	if got := a.questionNotice(); got != "act asks: leave pass keys first" {
		t.Errorf("notice while trex passes the keys %q", got)
	}
}

// Another dialog stays, and the question gets an answer at once.
func TestQuestionDuringDialog(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.confirm("Close?", func() {})
	m := a.modal
	ask(a, `{"kind":"input","title":"T"}`)
	if a.modal != m || a.question != nil || answers(t, *log) != "internal" {
		t.Fatalf("the dialog stays: %v, answers %q", a.modal == m, answers(t, *log))
	}
}

// The ways in which a question ends without an answer here. trex sends none then.
func TestQuestionEnds(t *testing.T) {
	ended := func(id string) func(a *app) {
		return func(a *app) {
			a.handleEvent(rexapi.Event{Type: "client_prompt_ended", Payload: []byte(`{"call_id":"` + id + `","reason":"answered"}`)})
		}
	}
	for _, c := range []struct {
		name  string
		do    func(a *app)
		stays bool
	}{
		{"answered elsewhere", ended("9"), false},
		{"another question ended", ended("8"), true},
		{"timeout", func(a *app) { a.checkQuestion(time.Now().Add(31 * time.Second)) }, false},
		{"before the timeout", func(a *app) { a.checkQuestion(time.Now().Add(29 * time.Second)) }, true},
		{"the connection dropped", func(a *app) { a.beginOutage() }, false},
		{"a session switch", func(a *app) {
			a.enterSession("session:b", &rexapi.View{SessionID: "session:b", ActiveWindowID: "w", Windows: []rexapi.Window{{WindowID: "w"}}})
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			a.startRun("act")
			ask(a, `{"kind":"input","title":"T"}`)
			if a.modal == nil {
				t.Fatal("no question")
			}
			c.do(a)
			if (a.modal != nil) != c.stays || (a.question != nil) != c.stays || answers(t, *log) != "" {
				t.Errorf("dialog %v, question %v, answers %q", a.modal != nil, a.question != nil, answers(t, *log))
			}
			if !c.stays && a.msg == "" {
				t.Error("no notice tells why the dialog went away")
			}
		})
	}
}
