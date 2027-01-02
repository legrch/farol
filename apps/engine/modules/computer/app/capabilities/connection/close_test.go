package connection

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

func (s starts) Signal(_ context.Context, event capabilityport.ConnectionEvent) {
	s.note([]string{"", "suspended", "resumed", "changing", "stopping", "closed", "abandoned"}[event])
}

func (r resumes) Close(context.Context) error { r.note("resume close"); return nil }

func TestACloseJoinsTheChecksAndEndsTheWaits(t *testing.T) {
	w := &world{}
	s := serve(t, w)
	s.Signal(context.Background(), sample)
	shown := s.Watch(context.Background(), 0)
	ended := make(chan struct{})
	go func() {
		s.Watch(context.Background(), shown.Sequence+100)
		close(ended)
	}()
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-ended
	expect(t, w, "closed", "resume close")
	// Nothing is checked any more, and nothing is saved and connected.
	s.check()
	refused := s.Connect(context.Background(), windowCommand())
	if refused.Status != Refused || refused.Step != connection.StepKeyAdmission {
		t.Fatal(refused)
	}
}

func TestCloseWithdrawsGuideStart(t *testing.T) {
	ctx := context.Background()
	w := &world{starting: make(chan struct{})}
	s := serve(t, w)
	g := s
	result := make(chan capabilityport.GuideOutcome, 1)
	go func() { result <- g.StartGuide(ctx, g.OwnerStops()) }()
	<-w.starting
	if err := s.Close(ctx); err != nil {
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
