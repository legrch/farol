package settings

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestReadAndCut(t *testing.T) {
	s, w := open(t, verified(t))
	w.file = w.file.With("revision", uint64(5))
	read, err := s.Read(context.Background(), ReadQuery{Scope: scope})
	if err != nil || read.Status != "unavailable" {
		t.Fatal("a file that moved on", read.Status, err)
	}
	cut, err := s.Cut(context.Background(), CutCommand{})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, cut.Outcome, Done, "")
	if cut, err = s.Cut(context.Background(), CutCommand{}); err != nil || w.order() != "withdraw" || !w.fenced.Load() {
		t.Fatal("one withdrawal", err)
	}
	if got := replace(t, s, ReplaceCommand{}); got.Publication != rules.DocumentUnknown {
		t.Fatal(got.Publication)
	}
}

// The deadline of a delivery ends inside its write. The withdrawal that the
// failure requires is made all the same, once, with a time limit of its own.
func TestAnEndedDeliveryStillWithdraws(t *testing.T) {
	s, w := open(t, verified(t))
	expected := slot(t, s)
	ctx, expire := context.WithCancel(context.Background())
	defer expire()
	w.on = map[string]func(){"saved": expire}
	got, err := s.Replace(ctx, ReplaceCommand{Scope: scope, Expected: expected, Next: pending()})
	if err != nil || got.Publication != rules.DocumentUnknown {
		t.Fatal(got, err)
	}
	if order := w.order(); order != "lease save withdraw release" || !w.bounded {
		t.Fatal(order, w.bounded)
	}
	cut, err := s.Cut(ctx, CutCommand{})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, cut.Outcome, Done, "")
	if order := w.order(); order != "" {
		t.Fatal("asked again", order)
	}
}

func TestACutWhoseCallerHasGoneStillWithdraws(t *testing.T) {
	s, w := open(t, verified(t))
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	cut, err := s.Cut(gone, CutCommand{})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, cut.Outcome, Done, "")
	if order := w.order(); order != "withdraw" || !w.bounded {
		t.Fatal(order, w.bounded)
	}
}
