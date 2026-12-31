package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

func (s starts) Signal(_ context.Context, event capability.ConnectionEvent) {
	s.note([]string{"", "suspended", "resumed", "changing", "stopping", "closed", "abandoned"}[event])
}

func (r resumes) Close(context.Context) error { r.note("resume close"); return nil }

func TestACloseJoinsTheChecksAndEndsTheWaits(t *testing.T) {
	w := &world{}
	s := serve(t, w)
	if _, err := s.Signal(context.Background(), SignalCommand{Event: Sample}); err != nil {
		t.Fatal(err)
	}
	shown, err := s.Watch(context.Background(), WatchQuery{})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		_, err := s.Watch(context.Background(), WatchQuery{After: shown.Sequence + 100})
		ended <- err
	}()
	if _, err := s.Close(context.Background(), CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	expect(t, w, "closed", "resume close")
	// Nothing is checked any more, and nothing is saved and connected.
	s.check()
	refused, err := s.Connect(context.Background(), windowCommand())
	if err != nil || refused.Status != Refused || refused.Step != connectiondomain.StepKeyAdmission {
		t.Fatal(refused, err)
	}
}
