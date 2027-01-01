package app

import (
	"cmp"
	"encoding/json"
	"time"

	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
)

// question is a question of a config action (rex.ui). The server sends a client
// only one at a time. modal is its dialog, or nil while it waits.
type question struct {
	rexapi.PromptRequest
	until time.Time // the server takes no answer after that
	block string    // the focused pane when it came, which it can be about
	modal *modal
}

func init() {
	actions[questionAction] = action{"Answer Question…", func(a *app, _ map[string]any) { a.showQuestion() }}
}

const questionAction = "client.question"

// promptRequested shows a question. It opens at once only if the user ran the
// action here and typed nothing for a program since. Otherwise, such as for an
// action that another client ran, a key for a program could answer it: the
// status line tells of the question, and the user opens it.
func (a *app) promptRequested(payload json.RawMessage) {
	q := &question{}
	if json.Unmarshal(payload, &q.PromptRequest) != nil || q.CallID == "" || a.reconnecting {
		return
	}
	p := q.Prompt
	switch {
	case p.Kind != "input" && p.Kind != "pick" || p.Multiple || p.AllowOther:
		a.reply(q.CallID, "not_supported", "trex does not show such a question")
		return
	case a.modal != nil || a.question != nil:
		// The action gets the message. Other clients still show the question.
		a.reply(q.CallID, "internal", "trex shows another dialog")
		return
	}
	q.until = time.Now().Add(time.Duration(q.TimeoutMS) * time.Millisecond)
	q.block = a.focusedBlock()
	a.question = q
	a.dirty = true
	if a.running[q.Action] > 0 && !a.typedAt.After(a.ranAt) {
		a.showQuestion()
	}
}

// checkQuestion closes a question that is too old. The server tells of the end
// too, but that event can be lost.
func (a *app) checkQuestion(now time.Time) {
	if a.question != nil && now.After(a.question.until) {
		a.closeQuestion("the question timed out")
	}
}

// questionNotice is what the status line shows while a question waits for the
// user to open it: the action that asks, and how to open the question.
func (a *app) questionNotice() string {
	q := a.question
	if q == nil || q.modal != nil {
		return ""
	}
	how := "click here"
	switch {
	case a.passing: // no status line to click, and the pane gets the keys
		how = "leave pass keys first"
	case a.copy != nil || a.exclusive(): // these take the keys
	default:
		for _, b := range a.workingBindings() {
			if b.Action == questionAction && b.Mode == "" {
				how = keysText(b)
				break
			}
		}
	}
	return plain(cmp.Or(a.serverActions[q.Action], q.Action), 30) + " asks: " + how
}

// showQuestion opens the question that waits.
func (a *app) showQuestion() {
	q := a.question
	switch {
	case q == nil:
		a.status("no question waits for you")
		return
	case a.modal != nil:
		return
	}
	title := plain(q.Prompt.Title, 200)
	if a.running[q.Action] == 0 { // the user did not run it here
		title += " (" + plain(cmp.Or(a.serverActions[q.Action], q.Action), 60) + ")"
	}
	var w dialog
	var answer func() map[string]any
	if q.Prompt.Kind == "input" {
		p := widget.NewPrompt(title, "", q.Prompt.Value)
		w, answer = p, func() map[string]any { return map[string]any{"text": p.Text()} }
	} else {
		p := newQuestionList(title, q.Prompt)
		a.fillFilter(&p.Picker, q.Prompt.Value)
		p.layout(a.hostSize().Cols) // Enter can come before the first draw
		w, answer = p, func() map[string]any { return map[string]any{"ids": []string{p.ids[p.Choice()]}} }
	}
	a.open(w, func(ok bool) {
		a.question = nil
		result := map[string]any{"cancelled": true}
		if ok {
			result = answer()
		}
		a.mayChangeAll() // the action goes on
		a.ranAt = time.Now()
		a.noteMove(q)
		a.sendReply(map[string]any{"call_id": q.CallID, "result": result})
	})
	q.modal = a.modal
}

// noteMove notes for performQueued if another pane got the focus while the question
// of an action that runs here was open. Another client can have answered it.
func (a *app) noteMove(q *question) {
	if a.running[q.Action] > 0 && a.focusedBlock() != q.block {
		a.moved[q.Action] = true
	}
}

// promptEnded closes a question that another client answered, or that ended in
// another way.
func (a *app) promptEnded(payload json.RawMessage) {
	var p struct {
		CallID string `json:"call_id"`
		Reason string `json:"reason"`
	}
	if json.Unmarshal(payload, &p) != nil || a.question == nil || p.CallID != a.question.CallID {
		return
	}
	why := "the question ended"
	switch p.Reason {
	case "answered":
		why = "another client answered the question"
	case "timeout":
		why = "the question timed out"
	}
	a.closeQuestion(why)
}

// closeQuestion drops the question without an answer. If it is on the screen, the
// status line tells why it goes.
func (a *app) closeQuestion(why string) {
	q := a.question
	a.question = nil
	if q != nil {
		a.noteMove(q)
	}
	a.dirty = a.dirty || q != nil
	if q != nil && q.modal != nil && a.modal == q.modal {
		a.modal = nil
		a.status(why)
	}
}
