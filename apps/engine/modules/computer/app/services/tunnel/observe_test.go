package tunnel

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/pkg/clock"
)

func TestReportsCross(t *testing.T) {
	s := serve(t)
	s.owned()
	code := 7
	exit := tunnel.Report{
		Source:            tunnel.ClientSource,
		Event:             "exit",
		Code:              "CONNECTOR_TUNNEL_EXIT",
		Phase:             tunnel.Active,
		RuntimeGeneration: "generation",
		ExitCode:          &code,
	}
	unknown := tunnel.Report{
		Source:            tunnel.AnchorSource,
		Event:             "cleanup-unknown",
		Code:              "CONNECTOR_STOP_UNCONFIRMED",
		Unknown:           true,
		Phase:             tunnel.Closing,
		RuntimeGeneration: "generation",
		Forced:            true,
	}
	s.report(exit)
	s.report(unknown)
	for _, want := range []tunnel.Report{exit, unknown} {
		if got := s.observe(ObserveTunnelCommand{Next: true}); got.Report == nil || *got.Report != want || got.Done != nil {
			t.Fatal(got.Report, got.Done)
		}
	}
}

// A wait that began before there was an owner ends with the state there is then.
func TestAWaitAnswersNoStateFromBeforeIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := serve(t)
		waited := make(chan *ObserveTunnelResult, 1)
		go func() {
			waited <- s.observe(ObserveTunnelCommand{
				Next:   true,
				Health: true,
			})
		}()
		synctest.Wait()
		s.owner.state = tunnel.State{
			Running:           true,
			RuntimeGeneration: "run",
		}
		s.owner.health = &tunnel.Health{RuntimeGeneration: "run"}
		s.owned()
		told := s.observe(ObserveTunnelCommand{})
		s.report(tunnel.Report{Event: "started"})
		if got := <-waited; !told.State.Running || !got.State.Running || got.State.Revision <= told.State.Revision || got.Health != s.owner.health || got.Report == nil {
			t.Fatal(told.State, got)
		}
	})
}

// A read asks the owner for what the caller named and for nothing else.
func TestOnlyWhatIsAskedIsRead(t *testing.T) {
	everything := ObserveTunnelCommand{
		Health:  true,
		Polling: true,
	}
	s := serve(t)
	if got := s.observe(everything); got.Health != nil || got.Polling != nil || got.State.Running {
		t.Fatal("a read without an owner", got)
	}
	s.owned()
	s.owner.state = tunnel.State{
		Running:           true,
		RuntimeGeneration: "run",
	}
	s.owner.health, s.owner.polled = &tunnel.Health{RuntimeGeneration: "run"}, &tunnel.Polling{RuntimeGeneration: "run"}
	if got := s.observe(ObserveTunnelCommand{}); got.Health != nil || got.Polling != nil || !got.State.Running || len(s.owner.said()) != 0 {
		t.Fatal(got, s.owner.said())
	}
	if got := s.observe(everything); got.Health != s.owner.health || got.Polling != s.owner.polled || !slices.Equal(s.owner.said(), []string{"health", "polling"}) {
		t.Fatal(got, s.owner.said())
	}
}

func TestQueueGivesItemsInOrderAndOnce(t *testing.T) {
	q := newQueue(clock.System{})
	if got := q.take(context.Background(), time.Millisecond); got != (item{}) {
		t.Fatal("an item from an empty queue", got)
	}
	first, second := &Done{Job: 1}, &tunnel.Report{Source: "connector-tunnel"}
	q.push(item{done: first})
	q.push(item{report: second})
	for _, want := range []item{{done: first}, {report: second}, {}} {
		if got := q.take(context.Background(), time.Millisecond); got != want {
			t.Fatal(got, want)
		}
	}
}

func TestQueueWakesAWaiter(t *testing.T) {
	q := newQueue(clock.System{})
	taken := make(chan item)
	go func() { taken <- q.take(context.Background(), time.Minute) }()
	done := &Done{Job: 1}
	q.push(item{done: done})
	if got := <-taken; got.done != done {
		t.Fatal(got)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := q.take(cancelled, time.Minute); got != (item{}) {
		t.Fatal(got)
	}
}
