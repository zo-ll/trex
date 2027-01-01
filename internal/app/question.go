package app

import (
	"cmp"
	"encoding/json"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
)

// question is a question of a config action (rex.ui). The server sends a client
// only one at a time. modal is its dialog, or nil while it waits.
type question struct {
	rexapi.PromptRequest
	until time.Time // the server takes no answer after that
	modal *modal
}

// typingPause is how long the user must not type before a question that they did
// not ask for opens. Keys for a program, such as Enter, would answer it.
const typingPause = 500 * time.Millisecond

// promptRequested shows a question. One of an action that the user ran here opens
// at once. An action that another client ran asks here too: its question waits
// until the user does not type.
func (a *app) promptRequested(payload json.RawMessage) {
	q := &question{}
	if json.Unmarshal(payload, &q.PromptRequest) != nil || q.CallID == "" {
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
	a.question = q
	if a.running[q.Action] > 0 {
		a.openQuestion()
	} else {
		a.checkQuestion(time.Now())
	}
}

// checkQuestion opens the question that waits, when it can, and closes one that
// is too old. The server tells of the end too, but that event can be lost.
func (a *app) checkQuestion(now time.Time) {
	q := a.question
	switch {
	case q == nil:
	case now.After(q.until):
		a.closeQuestion("the question timed out")
	case q.modal == nil && a.modal == nil && len(a.pending) == 0 && now.Sub(a.typedAt) >= typingPause:
		a.openQuestion()
	}
}

func (a *app) openQuestion() {
	q := a.question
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
		p, ids := choices(title, q.Prompt)
		w, answer = p, func() map[string]any { return map[string]any{"ids": []string{ids[p.Choice()]}} }
	}
	a.open(w, func(ok bool) {
		a.question = nil
		result := map[string]any{"cancelled": true}
		if ok {
			result = answer()
		}
		a.mayChangeAll() // the action goes on
		a.sendReply(map[string]any{"call_id": q.CallID, "result": result})
	})
	q.modal = a.modal
}

// choices returns the list for a pick, and the IDs of its lines. Two items can
// have the same text; then the line has the ID too.
func choices(title string, p rexapi.Prompt) (*questionList, map[string]string) {
	l := &questionList{widget.Picker{Title: title}}
	ids := map[string]string{}
	for _, it := range p.Items {
		line := cmp.Or(plain(it.Title, 200), plain(it.ID, 200), "-")
		for _, more := range []string{it.Subtitle, it.Detail} {
			if more = plain(more, 200); more != "" {
				line += "  " + more
			}
		}
		for _, taken := ids[line]; taken; _, taken = ids[line] {
			line += "  (" + cmp.Or(plain(it.ID, 200), "-") + ")"
		}
		ids[line] = it.ID
		l.Items = append(l.Items, line)
	}
	for _, r := range p.Value { // the filter starts with it
		l.Picker.Key(input.Key{Rune: r})
	}
	return l, ids
}

// questionList is a list that stays open at Enter while nothing matches the
// filter: to close it would cancel the action.
type questionList struct{ widget.Picker }

func (l *questionList) Key(k input.Key) (done, ok bool) {
	if k.Name == input.KeyEnter && l.Choice() == "" {
		return false, false
	}
	return l.Picker.Key(k)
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
	if q != nil && q.modal != nil && a.modal == q.modal {
		a.modal = nil
		a.status(why)
	}
}
