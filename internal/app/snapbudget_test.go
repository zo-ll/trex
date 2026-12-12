package app

import (
	"context"
	"testing"
	"time"
)

// reserveSoon reserves n for h in a goroutine and reports on the channel
// when it got them, or the error.
func reserveSoon(b *snapBudget, ctx context.Context, h *snapHold, n int) <-chan error {
	done := make(chan error, 1)
	go func() { done <- b.reserve(ctx, h, n) }()
	return done
}

// waits reports whether done stays empty for a while: the reserve waits.
func waits(done <-chan error) bool {
	select {
	case <-done:
		return false
	case <-time.After(20 * time.Millisecond):
		return true
	}
}

// The oldest collection always gets memory. The others get it within the
// limit, and wait for the memory that a collection frees.
func TestSnapBudgetLimit(t *testing.T) {
	ctx := context.Background()
	b := newSnapBudget(100)
	first, second, third := b.begin("a"), b.begin("b"), b.begin("c")
	if err := b.reserve(ctx, second, 60); err != nil {
		t.Fatal(err)
	}
	if err := b.reserve(ctx, first, 300); err != nil { // over the limit, but the oldest
		t.Fatal(err)
	}
	done := reserveSoon(b, ctx, third, 50)
	if !waits(done) {
		t.Fatal("a reserve over the limit did not wait")
	}
	b.end(first) // still over: 60 + 50 > 100
	if !waits(done) {
		t.Fatal("a reserve over the limit did not wait")
	}
	b.end(second) // third is the oldest now
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	b.end(third)
	if used, n := b.inUse(); used != 0 || n != 0 {
		t.Errorf("%d bytes in %d collections after all ended", used, n)
	}
}

// A visible pane gets the memory before a hidden one that waits for it too.
// A hidden pane gets memory while no visible one waits.
func TestSnapBudgetVisibleFirst(t *testing.T) {
	ctx := context.Background()
	b := newSnapBudget(100)
	b.setVisible(map[string]bool{"shown": true})
	oldest := b.begin("old")
	if err := b.reserve(ctx, oldest, 100); err != nil {
		t.Fatal(err)
	}
	hidden, shown := b.begin("hidden"), b.begin("shown")
	hiddenDone := reserveSoon(b, ctx, hidden, 60)
	if !waits(hiddenDone) {
		t.Fatal("the hidden pane did not wait")
	}
	shownDone := reserveSoon(b, ctx, shown, 60)
	if !waits(shownDone) {
		t.Fatal("the visible pane did not wait")
	}
	// hidden began before shown: it is the oldest now, and gets its memory
	// in any case. shown gets it too if it comes first, else after hidden.
	b.end(oldest)
	select {
	case err := <-hiddenDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("the oldest collection waits")
	}
	b.end(hidden)
	if err := <-shownDone; err != nil {
		t.Fatal(err)
	}

	// Without the oldest rule: a hidden pane waits while a visible one waits.
	b = newSnapBudget(100)
	b.setVisible(map[string]bool{"shown": true})
	oldest = b.begin("old")
	b.reserve(ctx, oldest, 10)
	full := b.begin("full")
	b.reserve(ctx, full, 90)
	hidden, shown = b.begin("hidden"), b.begin("shown")
	shownDone = reserveSoon(b, ctx, shown, 50)
	waits(shownDone)
	hiddenDone = reserveSoon(b, ctx, hidden, 10)
	if !waits(hiddenDone) {
		t.Fatal("a hidden pane took memory that a visible one waits for")
	}
	b.end(full)
	if err := <-shownDone; err != nil {
		t.Fatal(err)
	}
	if err := <-hiddenDone; err != nil { // 10 + 50 + 10 fit
		t.Fatal(err)
	}
}

// A reserve that waits ends with its context, and a visible pane that stops
// waiting lets a hidden one have the memory.
func TestSnapBudgetCancel(t *testing.T) {
	b := newSnapBudget(10)
	b.setVisible(map[string]bool{"shown": true})
	oldest := b.begin("old")
	b.reserve(context.Background(), oldest, 10)
	ctx, cancel := context.WithCancel(context.Background())
	shown, hidden := b.begin("shown"), b.begin("hidden")
	shownDone := reserveSoon(b, ctx, shown, 5)
	waits(shownDone)
	cancel()
	if err := <-shownDone; err != context.Canceled {
		t.Fatalf("got %v, want the context's error", err)
	}
	b.end(shown)
	b.end(oldest)
	if err := b.reserve(context.Background(), hidden, 10); err != nil {
		t.Fatal(err)
	}
	var nilBudget *snapBudget
	if err := nilBudget.reserve(ctx, nilBudget.begin("x"), 1<<40); err != nil {
		t.Fatal("a nil budget limits")
	}
}

// A hidden pane that waits for a visible one gets its memory when the visible
// one has its own: the budget wakes it then.
func TestSnapBudgetWakesAfterVisible(t *testing.T) {
	ctx := context.Background()
	b := newSnapBudget(100)
	b.setVisible(map[string]bool{"shown": true})
	oldest := b.begin("old")
	b.reserve(ctx, oldest, 10)
	shown, hidden := b.begin("shown"), b.begin("hidden")
	b.mu.Lock()
	b.waiting[shown] = true // as a visible pane that waits
	b.mu.Unlock()
	hiddenDone := reserveSoon(b, ctx, hidden, 10)
	if !waits(hiddenDone) {
		t.Fatal("the hidden pane did not wait for the visible one")
	}
	if err := b.reserve(ctx, shown, 50); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-hiddenDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("the hidden pane still waits after the visible one got its memory")
	}
}
