package rexapi

import (
	"errors"
	"fmt"
	"testing"

	"github.com/coder/websocket"
)

func TestCloseClassification(t *testing.T) {
	closeErr := func(code websocket.StatusCode) error {
		return fmt.Errorf("read: %w", websocket.CloseError{Code: code})
	}
	cases := []struct {
		name             string
		err              error
		final, newStream bool
	}{
		{"stream ended", closeErr(1000), true, false},
		{"block closed", closeErr(4000), true, false},
		{"no such data", closeErr(1008), true, false},
		{"block failed", closeErr(1011), true, false},
		{"new stream required", closeErr(1013), false, true},
		{"keepalive timeout", closeErr(1001), false, false},
		{"dropped, no close frame", errors.New("EOF"), false, false},
	}
	for _, c := range cases {
		if got := Final(c.err); got != c.final {
			t.Errorf("%s: Final = %v, want %v", c.name, got, c.final)
		}
		if got := NewStreamRequired(c.err); got != c.newStream {
			t.Errorf("%s: NewStreamRequired = %v, want %v", c.name, got, c.newStream)
		}
	}
}
