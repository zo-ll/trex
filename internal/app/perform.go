package app

import (
	"encoding/json"
	"os"

	"github.com/zo-ll/trex/internal/rexapi"
)

// performRequested runs an action that another client asked for with
// client.perform, such as `rex -C <trex client> do pane.zoom`, and
// answers it at once. trex acts only for programs of its own user on this
// machine, and only on what it shows: its session and its focused pane.
func (a *app) performRequested(payload json.RawMessage) {
	var r rexapi.PerformRequest
	if json.Unmarshal(payload, &r) != nil || r.CallID == "" {
		return
	}
	if r.Action == idleAction || r.Action == serverIdleAction { // another trex asks, to send each notification once
		if r.SessionID != a.sid && !a.notifyOthers {
			a.reply(r.CallID, "refused", "trex notifies only for the session that it shows")
			return
		}
		if a.inPane {
			a.reply(r.CallID, "refused", "trex runs in a pane: its notifications do not reach the user")
			return
		}
		if r.Action == idleAction { // see serverIdleAction
			a.reply(r.CallID, "refused", "an older trex shows the session and notifies for it")
			return
		}
		a.replyResult(r.CallID, a.idleMillis())
		return
	}
	act, ok := actions[r.Action]
	p := r.Requester.Principal
	switch {
	case !ok:
		a.reply(r.CallID, "not_supported", "trex has no action "+r.Action)
	case p.Kind != "peer" || p.UID == nil || *p.UID != os.Getuid():
		a.reply(r.CallID, "refused", "trex performs actions only for its own user on this machine")
	case r.SessionID != "" && r.SessionID != a.sid:
		a.reply(r.CallID, "refused", "trex shows another session")
	case r.BlockID != "" && r.BlockID != a.focusedBlock():
		a.reply(r.CallID, "refused", "trex acts only on its focused pane")
	case a.modal != nil:
		a.reply(r.CallID, "refused", "trex waits for an answer to a question")
	default:
		act.run(a, r.Args)
		a.reply(r.CallID, "", "")
	}
}

// reply answers a request event: with no code, as done.
func (a *app) reply(callID, code, message string) {
	req := map[string]any{"call_id": callID, "result": nil}
	if code != "" {
		req = map[string]any{"call_id": callID, "error": map[string]any{"code": code, "message": message}}
	}
	a.sendReply(req)
}

// replyResult answers a request event with a result.
func (a *app) replyResult(callID string, result any) {
	a.sendReply(map[string]any{"call_id": callID, "result": result})
}

func (a *app) sendReply(req map[string]any) {
	if a.sendHook != nil {
		a.sendHook("client.reply", req)
		return
	}
	a.c.Send(a.ctx, "client.reply", req)
}

// promptRequested answers a question that a config action asks with
// rex.ui. trex shows no such prompts, so it answers not_supported at
// once: the action then goes on without an answer, instead of waiting
// until the question times out.
func (a *app) promptRequested(payload json.RawMessage) {
	var p struct {
		CallID string `json:"call_id"`
	}
	if json.Unmarshal(payload, &p) == nil && p.CallID != "" {
		a.reply(p.CallID, "not_supported", "trex shows no prompts from actions")
	}
}
