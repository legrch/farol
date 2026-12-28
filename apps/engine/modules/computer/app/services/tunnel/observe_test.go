package tunnel

import (
	"slices"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestReportsCross(t *testing.T) {
	s := serve(t)
	s.owned()
	code := 7
	exit := client.TunnelReport{Source: client.TunnelClientSource, Event: "exit", Code: "CONNECTOR_TUNNEL_EXIT", Phase: client.TunnelActive, RuntimeGeneration: "generation", ExitCode: &code}
	unknown := client.TunnelReport{Source: client.TunnelAnchorSource, Event: "cleanup-unknown", Code: "CONNECTOR_STOP_UNCONFIRMED", Unknown: true, Phase: client.TunnelClosing, RuntimeGeneration: "generation", Forced: true}
	s.report(exit)
	s.report(unknown)
	for _, want := range []client.TunnelReport{exit, unknown} {
		if got := s.observe(ObserveQuery{Next: true}); got.Report == nil || *got.Report != want || got.Done != nil {
			t.Fatal(got.Report, got.Done)
		}
	}
}

// A wait that began before there was an owner ends with the state there is then.
func TestAWaitAnswersNoStateFromBeforeIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := serve(t)
		waited := make(chan *ObserveResult, 1)
		go func() { waited <- s.observe(ObserveQuery{Next: true, Health: true}) }()
		synctest.Wait()
		s.owner.state = client.TunnelState{Running: true, RuntimeGeneration: "run"}
		s.owner.health = &client.TunnelHealth{RuntimeGeneration: "run"}
		s.owned()
		told := s.observe(ObserveQuery{})
		s.report(client.TunnelReport{Event: "started"})
		if got := <-waited; !told.State.Running || !got.State.Running || got.State.Revision <= told.State.Revision || got.Health != s.owner.health || got.Report == nil {
			t.Fatal(told.State, got)
		}
	})
}

// A read asks the owner for what the caller named and for nothing else.
func TestOnlyWhatIsAskedIsRead(t *testing.T) {
	everything := ObserveQuery{Health: true, Polling: true}
	s := serve(t)
	if got := s.observe(everything); got.Health != nil || got.Polling != nil || got.State.Running {
		t.Fatal("a read without an owner", got)
	}
	s.owned()
	s.owner.state = client.TunnelState{Running: true, RuntimeGeneration: "run"}
	s.owner.health, s.owner.polled = &client.TunnelHealth{RuntimeGeneration: "run"}, &client.TunnelPolling{RuntimeGeneration: "run"}
	if got := s.observe(ObserveQuery{}); got.Health != nil || got.Polling != nil || !got.State.Running || len(s.owner.said()) != 0 {
		t.Fatal(got, s.owner.said())
	}
	if got := s.observe(everything); got.Health != s.owner.health || got.Polling != s.owner.polled || !slices.Equal(s.owner.said(), []string{"health", "polling"}) {
		t.Fatal(got, s.owner.said())
	}
}
