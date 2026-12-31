package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestOnlyTheLastJobEndsTheService(t *testing.T) {
	s := &Service{jobs: 2, ended: make(chan struct{}), mu: make(gate, 1)}
	s.leave()
	select {
	case <-s.ended:
		t.Fatal("a job is still running")
	default:
	}
	s.leave()
	select {
	case <-s.ended:
	default:
		t.Fatal("the last job left the service open")
	}
}

func TestStartVerdicts(t *testing.T) {
	for _, code := range []string{"CONNECTOR_START_FAILED", "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", "CONNECTOR_EARLIER_CLIENT_ENDING", "SETTINGS_WRITE_FAILED", "CONNECTOR_DOCTOR_FAILED", ""} {
		for _, status := range []Status{Done, Refused, Unknown} {
			for _, gone := range []bool{false, true} {
				for _, order := range []string{"none", "earlier", "later", "confirmed", "unconfirmed"} {
					t.Run(order, func(t *testing.T) { checkVerdict(t, code, status, gone, order) })
				}
			}
		}
	}
}

func checkVerdict(t *testing.T, code string, status Status, gone bool, order string) {
	const failed = "CONNECTOR_START_FAILED"
	const runtime = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	const earlier = "CONNECTOR_EARLIER_CLIENT_ENDING"
	attempt := &connection.Attempt{}
	evidence := &connection.Evidence{BuildID: "fixture"}
	answer := capability.ConnectionAnswer{Status: status, Code: code, Gone: gone, Attempt: attempt, Evidence: evidence}
	w := &world{start: answer, stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
	overlap := order == "confirmed" || order == "unconfirmed"
	if overlap {
		w.starting = make(chan struct{})
		w.late = &answer
		if order == "unconfirmed" {
			w.stopped = Refused
		}
	}
	s := serve(t, w)
	stop := func() {
		got, err := s.Stop(t.Context(), StopCommand{By: connectiondomain.Owner})
		if err != nil || (got.Status == Done) != (order != "unconfirmed") {
			t.Fatal(order, got, err)
		}
	}
	if order == "earlier" {
		stop()
	}
	ended := make(chan *StartResult, 1)
	go func() { got, _ := s.Start(t.Context(), StartCommand{}); ended <- got }()
	if overlap {
		<-w.starting
		stop()
	}
	got := <-ended
	if order == "later" {
		stop()
	}
	want, why := status, code
	if overlap {
		evidence = nil
	}
	if status == Unknown && gone {
		want = Refused
	}
	if status == Unknown && order == "confirmed" && (code == failed || code == runtime || code == earlier) {
		want, why, attempt = Refused, failed, nil
	}
	settles := want == Unknown && (code == failed || code == runtime || code == earlier)
	if got.StopSettles != settles || got.Status != want || got.Code != why || got.Attempt != attempt || got.Evidence != evidence {
		t.Fatalf("%s %v %q gone=%v: %+v", order, status, code, gone, got)
	}
}

func TestNewestRegisteredStopDecides(t *testing.T) {
	for _, newest := range []Status{Done, Unknown} {
		w := &world{starting: make(chan struct{}), lateAfter: make(chan struct{}), halting: make(chan struct{}), halted: make(chan struct{}),
			late: &capability.ConnectionAnswer{Status: Unknown, Code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
			stop: capability.ConnectionAnswer{Status: newest}, stopped: Done}
		s := serve(t, w)
		ended := make(chan *StartResult, 1)
		go func() { got, _ := s.Start(t.Context(), StartCommand{}); ended <- got }()
		<-w.starting
		first := make(chan *StopResult, 1)
		go func() { got, _ := s.Stop(t.Context(), StopCommand{By: connectiondomain.Change}); first <- got }()
		<-w.halting
		second, err := s.Stop(t.Context(), StopCommand{By: connectiondomain.Owner})
		if err != nil || second.Status != newest {
			t.Fatal(second, err)
		}
		w.stop.Status = Done
		if newest == Done {
			w.stop.Status = Unknown
		}
		close(w.halted)
		if got := <-first; got.Status == newest {
			t.Fatal(got)
		}
		close(w.lateAfter)
		got := <-ended
		if newest == Done && (got.Status != Refused || got.Code != "CONNECTOR_START_FAILED") || newest == Unknown && (got.Status != Unknown || got.Code != "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN") {
			t.Fatal(got)
		}
	}
}

func TestStopDeadlineReleasesStartWithoutConfirmingHalt(t *testing.T) {
	w := &world{starting: make(chan struct{}), halting: make(chan struct{}), halted: make(chan struct{}),
		late: &capability.ConnectionAnswer{Status: Unknown, Code: "CONNECTOR_START_FAILED"},
		stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
	s := serve(t, w)
	ended := make(chan *StartResult, 1)
	go func() { got, _ := s.Start(t.Context(), StartCommand{Repair: true}); ended <- got }()
	<-w.starting
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan *StopResult, 1)
	go func() { got, _ := s.Stop(ctx, StopCommand{By: connectiondomain.Owner}); stopped <- got }()
	<-w.halting
	cancel()
	got := <-ended
	close(w.halted)
	if stop := <-stopped; stop.Status != Done || got.Status != Unknown || got.Code != "CONNECTOR_START_FAILED" {
		t.Fatal(got, stop)
	}
}

// The unknown runtime could not be published. The Stop can record its own
// success without clearing the start that only the lower owner remembers.
func TestUnpublishedRuntimeSurvivesRecordedStop(t *testing.T) {
	attempt := &connection.Attempt{Unknown: true, OperationID: "pending"}
	w := &world{state: connector.Process{Unresolved: true, Unrecorded: true}, starting: make(chan struct{}),
		late: &capability.ConnectionAnswer{Status: Unknown, Code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", Attempt: attempt},
		stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
	s := serve(t, w)
	ended := make(chan *StartResult, 1)
	go func() { got, _ := s.Start(t.Context(), StartCommand{}); ended <- got }()
	<-w.starting
	stop, err := s.Stop(t.Context(), StopCommand{By: connectiondomain.Owner})
	if err != nil || stop.Status != Done {
		t.Fatal(stop, err)
	}
	w.told(t, connector.StopSaved)
	if got := <-ended; got.Status != Unknown || got.Code != w.late.Code || got.Attempt != attempt || got.StopSettles {
		t.Fatal(got)
	}
}

// The client of an unknown start may still run. That is what a Stop ends, so the
// answer says that one settles it.
func TestAnUnknownStartSaysThatAStopSettlesIt(t *testing.T) {
	for unrecorded, want := range map[bool]bool{false: true, true: false} {
		w := &world{state: connector.Process{Running: true, Unresolved: true, Unrecorded: unrecorded},
			start: capability.ConnectionAnswer{Status: Unknown, Code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"}}
		got, err := serve(t, w).Start(t.Context(), StartCommand{})
		if err != nil || got.Status != Unknown || got.StopSettles != want {
			t.Fatal(unrecorded, got, err)
		}
	}
}
