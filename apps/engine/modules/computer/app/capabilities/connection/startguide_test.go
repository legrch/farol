package connection

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestGuideCannotReturnAConnectionAfterDisconnect(t *testing.T) {
	ctx := context.Background()
	success := capabilityport.ConnectionAnswer{Status: Done}
	w := &world{
		document: runs("ready"),
		start:    success,
		stop:     success,
		stopped:  Done,
		state:    connector.Process{Running: true},
	}
	s := serve(t, w)
	g := s
	before := g.OwnerStops()
	if got := g.StopGuide(ctx); got.Status != "done" || got.StopNumber != before || g.OwnerStops() != before || !slices.Contains(w.noted(), "stop change") {
		t.Fatal(got, w.noted())
	}
	if s.Stop(ctx, StopCommand{By: connection.Owner}); g.OwnerStops() == before || g.ConfirmedStops() != g.OwnerStops() {
		t.Fatal(g.OwnerStops(), g.ConfirmedStops())
	}
	// Even if an intervening Connect and another change reopened GivesBack,
	// the guide started before this Disconnect has no claim on it.
	if got := g.StartGuide(ctx, before); got.Status != "refused" || got.Code != string(domain.ErrConnectorDisconnected) || slices.Contains(w.noted(), "gives back") {
		t.Fatal(got, w.noted())
	}
	if got := g.StartGuide(ctx, g.OwnerStops()); got.Status != "done" || !slices.Contains(w.noted(), "start change") {
		t.Fatal(got, w.noted())
	}
}

func TestGuideDisconnectDuringStartWithdrawsIt(t *testing.T) {
	ctx := context.Background()
	w := &world{
		starting: make(chan struct{}),
		stop:     capabilityport.ConnectionAnswer{Status: Unknown},
	}
	s := serve(t, w)
	g := s
	before := g.OwnerStops()
	result := make(chan capabilityport.GuideOutcome, 1)
	go func() { result <- g.StartGuide(ctx, before) }()
	<-w.starting
	s.Stop(ctx, StopCommand{By: connection.Owner})
	if got := <-result; got.Status != "refused" || g.OwnerStops() == before || g.ConfirmedStops() != before {
		t.Fatal(got, g.OwnerStops(), g.ConfirmedStops())
	}
}

// returning answers for the owner of the resume what a change ended: one start
// for each live connector.
type returning struct {
	resumes
	owed bool
}

func (r *returning) Ended(live bool) { r.owed = r.owed || live }

func (r *returning) GivesBack() domain.ConnectorRefusal {
	if !r.owed {
		return domain.ErrConnectorStart
	}
	r.owed = false
	return ""
}

func TestUnknownStartSpendsOneConfirmedStop(t *testing.T) {
	ctx := t.Context()
	w := &world{
		document: runs("ready"),
		state:    connector.Process{Running: true},
		start:    capabilityport.ConnectionAnswer{Status: Unknown},
		stop:     capabilityport.ConnectionAnswer{Status: Done},
		stopped:  Done,
	}
	g := serveWithResume(t, w, &returning{resumes: resumes{w}})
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
