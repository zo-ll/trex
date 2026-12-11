package app

import "testing"

// The compression waits while output waits, so it does not slow a burst down.
func TestIdleWorkWaitsForOutput(t *testing.T) {
	a := &app{dataCh: make(chan paneMsg, 1), idle: []string{"b"}}
	if a.idleWork() == nil {
		t.Error("no work although nothing waits")
	}
	a.dataCh <- paneMsg{}
	if a.idleWork() != nil {
		t.Error("work although output waits")
	}
}
