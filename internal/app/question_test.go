package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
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
	enter, esc, down := named(input.KeyEnter), named(input.KeyEscape), named(input.KeyDown)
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
		{"several", `{"kind":"pick","title":"P","multiple":true}`, nil, `not_supported`},
		{"typed text", `{"kind":"pick","title":"P","allow_other":true}`, nil, `not_supported`},
		{"unknown kind", `{"kind":"color","title":"P"}`, nil, `not_supported`},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			a.running = map[string]int{"act": 1}
			a.typedAt = time.Now() // the key that ran the action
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

// A pick can have 2000 items.
func TestQuestionWithManyItems(t *testing.T) {
	var items []rexapi.PromptItem
	for i := range 2000 {
		items = append(items, rexapi.PromptItem{ID: fmt.Sprint(i), Title: "same"})
	}
	l, ids := choices("P", rexapi.Prompt{Items: items})
	if len(l.Items) != 2000 || len(ids) != 2000 || ids[l.Items[1999]] != "1999" {
		t.Fatalf("%d lines, %d IDs, the last is %q", len(l.Items), len(ids), ids[l.Items[1999]])
	}
}

// A paste goes into the text, on one line.
func TestPasteIntoQuestion(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	ask(a, `{"kind":"input","title":"T","value":"a"}`)
	a.handleInput(input.Event{Kind: input.EventPaste, Paste: "b\nc"})
	a.handleInput(input.Event{Kind: input.EventKey, Key: named(input.KeyEnter)})
	if got := answers(t, *log); got != `{"text":"ab c"}` || count(*log, "block.event") != 0 {
		t.Fatalf("answers %q, sent %q", got, methods(*log))
	}
}

// A question that the user did not ask for does not take the keys that they type
// for a program. It opens after a pause, and its title names the action.
func TestQuestionWaitsForTyping(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.serverActions = map[string]string{"act": "Do It"}
	typeKeys(a, "l")
	ask(a, `{"kind":"input","title":"T"}`)
	a.handleInput(input.Event{Kind: input.EventKey, Key: named(input.KeyEnter)})
	if a.modal != nil || count(*log, "client.key") != 2 || answers(t, *log) != "" {
		t.Fatalf("open %v, sent %q", a.modal != nil, methods(*log))
	}
	a.checkQuestion(a.typedAt.Add(typingPause / 2))
	if a.modal != nil {
		t.Fatal("the question opens too early")
	}
	a.pending = []input.Key{{Rune: 'q', Mods: input.ModAlt}}
	a.checkQuestion(a.typedAt.Add(typingPause))
	if a.modal != nil {
		t.Fatal("the question opens in a key sequence")
	}
	a.pending = nil
	a.checkQuestion(a.typedAt.Add(typingPause))
	if a.modal == nil {
		t.Fatal("the question does not open")
	}
	if p := a.modal.w.(*widget.Prompt); p.Title != "T (Do It)" {
		t.Errorf("title %q", p.Title)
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
