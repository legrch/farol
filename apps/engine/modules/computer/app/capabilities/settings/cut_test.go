package settings

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestReadAndCut(t *testing.T) {
	s, w := open(t, verified(t))
	w.file = w.file.With("revision", uint64(5))
	read := s.Read(context.Background(), scope)
	if read.Status != "unavailable" {
		t.Fatal("a file that moved on", read.Status)
	}
	cut := s.Cut(context.Background())
	outcome(t, cut, Done, "")
	if cut = s.Cut(context.Background()); w.order() != "withdraw" || !w.fenced.Load() {
		t.Fatal("one withdrawal")
	}
	if got := replace(t, s, Replacing{}); got.Publication != rules.DocumentUnknown {
		t.Fatal(got.Publication)
	}
}

// The deadline of a delivery ends inside its write. The withdrawal that the
// failure requires is made all the same, once, with a time limit of its own.
func TestAnEndedDeliveryStillWithdraws(t *testing.T) {
	s, w := open(t, verified(t))
	expected := slotFor(t, s)
	ctx, expire := context.WithCancel(context.Background())
	defer expire()
	w.on = map[string]func(){"saved": expire}
	got := s.Replace(ctx, Replacing{Scope: scope, Expected: expected, Next: pending()})
	if got.Publication != rules.DocumentUnknown {
		t.Fatal(got)
	}
	if order := w.order(); order != "lease save withdraw release" || !w.bounded {
		t.Fatal(order, w.bounded)
	}
	cut := s.Cut(ctx)
	outcome(t, cut, Done, "")
	if order := w.order(); order != "" {
		t.Fatal("asked again", order)
	}
}

func TestACutWhoseCallerHasGoneStillWithdraws(t *testing.T) {
	s, w := open(t, verified(t))
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	cut := s.Cut(gone)
	outcome(t, cut, Done, "")
	if order := w.order(); order != "withdraw" || !w.bounded {
		t.Fatal(order, w.bounded)
	}
}
