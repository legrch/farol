package connection

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestGuideCannotReturnAConnectionAfterDisconnect(t *testing.T) {
	ctx := context.Background()
	success := capability.ConnectionAnswer{Status: Done}
	w := &world{document: runs("ready"), start: success, stop: success, stopped: Done, state: connector.Process{Running: true}}
	s := serve(t, w)
	g := NewGuide(s)
	before := g.OwnerStops()
	if got := g.StopGuide(ctx); got.Status != "done" || got.StopNumber != before || g.OwnerStops() != before || !slices.Contains(w.noted(), "stop change") {
		t.Fatal(got, w.noted())
	}
	if _, err := s.Stop(ctx, StopCommand{By: connectiondomain.Owner}); err != nil || g.OwnerStops() == before || g.ConfirmedStops() != g.OwnerStops() {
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
	if _, err := s.Stop(ctx, StopCommand{By: connectiondomain.Owner}); err != nil {
		t.Fatal(err)
	}
	if got := <-result; got.Status != "refused" || g.OwnerStops() == before || g.ConfirmedStops() != before {
		t.Fatal(got, g.OwnerStops(), g.ConfirmedStops())
	}
}

func TestGuideKeepsUnclassifiedConnectionAnswersUnknown(t *testing.T) {
	if got := guideAnswer(connectiondomain.Outcome{}); got.Status != "unknown" {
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

// returning answers for the owner of the resume what a change ended: one start
// for each live connector.
type returning struct {
	resumes
	owed bool
}

func (r *returning) Ended(live bool) { r.owed = r.owed || live }

func (r *returning) GivesBack() connector.Refusal {
	if !r.owed {
		return connector.RefusedStart
	}
	r.owed = false
	return ""
}

func TestUnknownStartSpendsOneConfirmedStop(t *testing.T) {
	ctx := t.Context()
	w := &world{document: runs("ready"), state: connector.Process{Running: true}, start: capability.ConnectionAnswer{Status: Unknown}, stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
	g := NewGuide(serveWithResume(t, w, &returning{resumes: resumes{w}}))
	for range 2 {
		if got := g.StopGuide(ctx); got.Status != "done" {
			t.Fatal(got)
		}
		if got := g.StartGuide(ctx, 0); got.Status != "unknown" {
			t.Fatal(got)
		}
		if got := g.StartGuide(ctx, 0); got.Status != "refused" {
			t.Fatal(got)
		}
	}
	var order []string
	for _, call := range w.noted() {
		if call == "stop change" || call == "start change" {
			order = append(order, call)
		}
	}
	if !slices.Equal(order, []string{"stop change", "start change", "stop change", "start change"}) {
		t.Fatal(order)
	}
}

func TestLostStopReportsTheOwnerCountAtRegistration(t *testing.T) {
	w := &world{stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
	s := serve(t, w)
	g := NewGuide(s)
	if _, err := s.Stop(t.Context(), StopCommand{By: connectiondomain.Owner}); err != nil {
		t.Fatal(err)
	}
	w.stop.Status = Unknown
	if got := g.StopGuide(t.Context()); got.Status != "unknown" || got.StopNumber != 1 || got.StopNumber != g.ConfirmedStops() {
		t.Fatal(got)
	}
}
