package app

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/zo-ll/trex/internal/rexapi"
)

// performRequested runs an action that another client asked for with
// client.perform, such as `rex -C <trex client> do pane.zoom`, and
// answers it. trex acts only for programs of its own user on this machine, and
// only on what it shows: its session and its focused pane. A link is not about
// what trex shows, so it opens for every pane, also under a dialog.
func (a *app) performRequested(payload json.RawMessage) {
	var r rexapi.PerformRequest
	if json.Unmarshal(payload, &r) != nil || r.CallID == "" {
		return
	}
	act, ok := actions[r.Action]
	p := r.Requester.Principal
	switch {
	case !ok:
		a.reply(r.CallID, "not_supported", "trex has no action "+r.Action)
	case p.Kind != "peer" || p.UID == nil || *p.UID != os.Getuid():
		a.reply(r.CallID, "refused", "trex performs actions only for its own user on this machine")
	case r.Action == openURLAction:
		a.openURL(r.Args, func(err error) {
			var bad errURL
			switch {
			case errors.As(err, &bad):
				a.reply(r.CallID, "refused", err.Error())
			case err != nil:
				a.reply(r.CallID, "internal", err.Error())
			default:
				a.reply(r.CallID, "", "")
			}
		})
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

func (a *app) sendReply(req map[string]any) {
	if a.sendHook != nil {
		a.sendHook("client.reply", req)
		return
	}
	var large *rexapi.TooLargeError
	if errors.As(a.c.Send(a.ctx, "client.reply", req), &large) {
		a.status("the answer is too large")
		a.c.Send(a.ctx, "client.reply", map[string]any{"call_id": req["call_id"],
			"error": map[string]any{"code": "internal", "message": "the answer is too large"}})
	}
}
