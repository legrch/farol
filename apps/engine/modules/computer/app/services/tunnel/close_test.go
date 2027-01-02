package tunnel

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestCloseEndsTheTunnelAndTakesNoMoreWork(t *testing.T) {
	s := serve(t)
	s.owned()
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	if calls := s.owner.said(); calls[len(calls)-1] != "shutdown" {
		t.Fatal(calls)
	}
	if got := s.probe(ProbeTunnelCommand{Host: host}); got.Refused != tunnel.CodeWithdrawn {
		t.Fatal(got)
	}
}

// The runtime closes the tunnel before it releases the store, and the backend
// closes it again for a composition that failed: the second Close asks the owner
// again and answers what the owner says.
func TestASecondCloseAsksTheOwnerAgain(t *testing.T) {
	for _, outcome := range []error{nil, errors.New("unconfirmed")} {
		s := serve(t)
		s.owned()
		s.owner.err = outcome
		for range 2 {
			if err := s.close(); !errors.Is(err, outcome) {
				t.Fatal(err)
			}
		}
		if calls := s.owner.said(); len(calls) < 2 || calls[len(calls)-2] != "shutdown" || calls[len(calls)-1] != "shutdown" {
			t.Fatal(calls)
		}
	}
}

// A close joins the calls under way: none delivers after it.
func TestACloseJoinsTheJobs(t *testing.T) {
	s := serve(t)
	entered, leave := make(chan struct{}), make(chan struct{})
	for range 2 {
		s.job(func(ctx context.Context) Done {
			entered <- struct{}{}
			<-ctx.Done()
			<-leave
			return ended(ctx.Err())
		})
		<-entered
	}
	closed := make(chan error, 2)
	for range cap(closed) {
		go func() { closed <- s.close() }()
	}
	leave <- struct{}{}
	select {
	case <-closed:
		t.Fatal("closed over a job")
	case <-time.After(20 * time.Millisecond):
	}
	leave <- struct{}{}
	for range cap(closed) {
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
	}
	if len(s.queue.items) != 2 {
		t.Fatal(s.queue.items)
	}
}
