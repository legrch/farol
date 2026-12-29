package connection

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestGuideCannotReturnAConnectionAfterDisconnect(t *testing.T) {
	ctx := context.Background()
	success := capability.ConnectionAnswer{Status: Done}
	w := &world{document: runs("ready"), start: success, stop: success, stopped: Done, state: connector.Process{Running: true}}
	s := serve(t, w)
	g := NewGuide(s)
	before := g.OwnerStops()
	if got := g.StopGuide(ctx); got.Status != "done" || g.PreviousRuntime() != "run" || g.OwnerStops() != before || !slices.Contains(w.noted(), "stop change") {
		t.Fatal(got, w.noted())
	}
	if _, err := s.Stop(ctx, StopCommand{By: Owner}); err != nil || g.OwnerStops() == before || g.ConfirmedStops() != g.OwnerStops() {
		t.Fatal(err, g.OwnerStops(), g.ConfirmedStops())
	}
	// Even if an intervening Connect and another change reopened GivesBack,
	// the guide started before this Disconnect has no claim on it.
	if got := g.StartGuide(ctx, before); got.Status != "refused" || got.Code != string(connector.RefusedDisconnected) || slices.Contains(w.noted(), "gives back") {
		t.Fatal(got, w.noted())
	}
	if got := g.StartGuide(ctx, g.OwnerStops()); got.Status != "done" || !slices.Contains(w.noted(), "start change") {
		t.Fatal(got, w.noted())
	}
}

func TestGuideDisconnectDuringStartWithdrawsIt(t *testing.T) {
	ctx := context.Background()
	w := &world{starting: make(chan struct{}), stop: capability.ConnectionAnswer{Status: Unknown}}
	s := serve(t, w)
	g := NewGuide(s)
	before := g.OwnerStops()
	result := make(chan capability.GuideOutcome, 1)
	go func() { result <- g.StartGuide(ctx, before) }()
	<-w.starting
	if _, err := s.Stop(ctx, StopCommand{By: Owner}); err != nil {
		t.Fatal(err)
	}
	if got := <-result; got.Status != "refused" || g.OwnerStops() == before || g.ConfirmedStops() != before {
		t.Fatal(got, g.OwnerStops(), g.ConfirmedStops())
	}
}

func TestGuideKeepsUnclassifiedConnectionAnswersUnknown(t *testing.T) {
	if got := guideAnswer(Outcome{}); got.Status != "unknown" {
		t.Fatal(got)
	}
}

func TestCloseWithdrawsGuideStart(t *testing.T) {
	ctx := context.Background()
	w := &world{starting: make(chan struct{})}
	s := serve(t, w)
	g := NewGuide(s)
	result := make(chan capability.GuideOutcome, 1)
	go func() { result <- g.StartGuide(ctx, g.OwnerStops()) }()
	<-w.starting
	if _, err := s.Close(ctx, CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-result:
		if got.Status != "refused" {
			t.Fatal(got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connection close did not withdraw start")
	}
}
