package app

import (
	"strings"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

func TestProgramCopyReachesHostClipboard(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	var out strings.Builder
	a.out = &out
	a.handleEvent(rexapi.Event{SessionID: a.sid, Type: "block_event", Payload: []byte(`{"block_id":"left",
		"creator_name":"com.superlogical.terminal","name":"clipboard_written","payload":{"id":1,"bytes":2,"text":"hi"}}`)})
	if got, want := out.String(), "\x1b]52;c;aGk=\x1b\\"; got != want {
		t.Fatalf("host got %q, want %q", got, want)
	}
}
