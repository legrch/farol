package selftest

import (
	"context"
	"errors"
	"testing"
)

func TestRunCopiesAreRefused(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	copied := *run
	if out, err := h.v.beginScratch(context.Background(), &copied, original, "work"); !errors.Is(err, ErrUnavailable) || out != nil {
		t.Fatal("a copied run entered a call", out, err)
	}
	if out, err := h.v.admitScratch(context.Background(), &copied, original, h.attempt(original)); !errors.Is(err, ErrUnavailable) || out {
		t.Fatal("a copied run admitted scratch", out, err)
	}
	call, err := h.v.beginScratch(context.Background(), run, original, "work")
	if err != nil {
		t.Fatal(err)
	}
	inside := *run
	if !h.owns(run) || h.owns(&copied) || h.owns(&inside) {
		t.Fatal("ownership of the run or a copy")
	}
	call.End()
	if out, err := ForRun(h.v, &copied).AbandonRun(context.Background(), AbandonRunCommand{}); !errors.Is(err, ErrUnavailable) || out != nil {
		t.Fatal("a copied run abandoned the run", out, err)
	}
	if FixtureOf(h.v).Run() != run {
		t.Fatal("the run is no longer current")
	}
	if _, err := ForRun(h.v, run).AbandonRun(context.Background(), AbandonRunCommand{}); err != nil {
		t.Fatal(err)
	}
}
