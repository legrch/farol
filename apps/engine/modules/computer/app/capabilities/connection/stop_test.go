package connection

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestEachStopRecordsWhatItsAskerOwes(t *testing.T) {
	done := capabilityport.ConnectionAnswer{Status: Done}
	for name, row := range map[string]struct {
		by     connection.Stopper
		world  *world
		status Status
		code   string
		calls  []string
	}{
		"owner": {connection.Owner, &world{
			stop:    done,
			stopped: Done,
		}, Done, "",
			[]string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"quit": {connection.Quit, &world{stop: done}, Done, "", []string{"resume close", "closed", "stop"}},
		"unconfirmed": {connection.Owner, &world{stop: capabilityport.ConnectionAnswer{
			Status: Unknown,
			Code:   "U",
		}}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop owner", "resume stopped"}},
		"unconfirmed for a client that was left": {connection.Owner,
			&world{
				stop: capabilityport.ConnectionAnswer{
					Status: Unknown,
					Code:   "U",
				},
				left:    true,
				stopped: Done,
			}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"renewed": {connection.Renewed, &world{
			stop:    done,
			stopped: Done,
		}, Done, "",
			[]string{"resume stop", "stopping", "stop renewed", "record stop", "resume stopped"}},
		"renewed for a client that was left": {connection.Renewed,
			&world{
				stop: capabilityport.ConnectionAnswer{
					Status: Unknown,
					Code:   "U",
				},
				left:    true,
				stopped: Done,
			}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop renewed", "record stop", "resume stopped"}},
		"the folder flow's, over a connector that ran": {connection.Change,
			&world{
				stop:    done,
				stopped: Done,
				state:   connector.Process{Running: true},
			}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "resume stopped"}},
		"the folder flow's, over a client that died": {connection.Change,
			&world{
				stop:    done,
				stopped: Done,
				state:   connector.Process{Session: connector.Session{Open: true}},
			}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "resume stopped"}},
		"the folder flow's, over a recovery": {connection.Change,
			&world{
				stop:    done,
				stopped: Done,
				state: connector.Process{
					Starting:   true,
					Recovering: true,
				},
			}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "resume stopped"}},
		"the folder flow's, over a resume": {connection.Change, &world{
			stop:      done,
			stopped:   Done,
			restoring: true,
		}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "resume stopped"}},
		"the folder flow's, over none": {connection.Change, &world{
			stop:    done,
			stopped: Done,
		}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "record stop", "resume stopped"}},
		"the folder flow's, unconfirmed": {connection.Change, &world{stop: capabilityport.ConnectionAnswer{
			Status: Unknown,
			Code:   "U",
		},
			state: connector.Process{Running: true}}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop change", "resume stopped"}},
		"owner stop not recorded": {connection.Owner, &world{
			stop:    done,
			stopped: Refused,
		}, Unknown, "CONNECTOR_STOP_UNCONFIRMED",
			[]string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"over a runtime of unknown outcome, ended": {connection.Owner, &world{
			stop:     done,
			stopped:  Done,
			document: unknownRuntime(),
		}, Done, "",
			[]string{"resume stop", "stopping", "stop owner", "settle", "resume stopped"}},
		"over a runtime of unknown outcome, not settled": {connection.Owner, &world{
			stop:     done,
			stopped:  Refused,
			document: unknownRuntime(),
		},
			Unknown, "CONNECTOR_STOP_UNCONFIRMED", []string{"resume stop", "stopping", "stop owner", "settle", "resume stopped"}},
		"over an unconfirmed stop of a runtime of unknown outcome": {connection.Owner,
			&world{
				stop: capabilityport.ConnectionAnswer{
					Status: Unknown,
					Code:   "U",
				},
				document: unknownRuntime(),
			}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop owner", "resume stopped"}},
		"over an effect without a known end": {connection.Owner, &world{
			stop:     done,
			stopped:  Refused,
			unsaved:  "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
			document: unknownRuntime(),
			state:    connector.Process{Unresolved: true},
		},
			Unknown, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", []string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"over an unknown outcome that no end settles": {connection.Owner, &world{
			stop:    done,
			stopped: Refused,
			unsaved: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
		},
			Unknown, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", []string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := row.world
			s := serve(t, w)
			got := s.Stop(context.Background(), StopCommand{By: row.by})
			if got.Status != row.status || got.Code != row.code {
				t.Fatal(got)
			}
			expect(t, w, row.calls...)
		})
	}
}

// unknownRuntime is the document of a start whose end is not known.
func unknownRuntime() *document.Object {
	return first().With("connectors.secureMcp.runtime",
		document.New(document.Pair{
			Key:   "state",
			Value: "outcome_unknown",
		}))
}

// Farol's own starts are held by an owner's Stop that the settings did not take,
// so the resume is told of every one of them, however the Stop ended.
func TestTheResumeIsToldWhatTheSettingsTookOfTheOwnersStop(t *testing.T) {
	done, unknown := capabilityport.ConnectionAnswer{Status: Done}, capabilityport.ConnectionAnswer{
		Status: Unknown,
		Code:   "U",
	}
	for name, row := range map[string]struct {
		by    connection.Stopper
		world *world
		want  connector.StopRecord
	}{
		"saved": {connection.Owner, &world{
			stop:    done,
			stopped: Done,
		}, connector.StopSaved},
		"not saved": {connection.Owner, &world{
			stop:    done,
			stopped: Refused,
		}, connector.StopUnsaved},
		"perhaps saved": {connection.Owner, &world{
			stop:    done,
			stopped: Unknown,
		}, connector.StopUnsaved},
		"renewed, not saved": {connection.Renewed, &world{
			stop:    done,
			stopped: Refused,
		}, connector.StopUnsaved},
		"not settled": {connection.Owner, &world{
			stop:     done,
			stopped:  Refused,
			document: unknownRuntime(),
		}, connector.StopUnsaved},
		"unconfirmed": {connection.Owner, &world{
			stop:    unknown,
			stopped: Done,
		}, connector.StopUnsaved},
		"over a client that was left": {connection.Owner, &world{
			stop:    unknown,
			left:    true,
			stopped: Done,
		}, connector.StopSaved},
		"over a client that was left, not saved": {connection.Owner, &world{
			stop:    unknown,
			left:    true,
			stopped: Refused,
		}, connector.StopUnsaved},
		"refused": {connection.Owner, &world{stop: capabilityport.ConnectionAnswer{
			Status: Refused,
			Code:   "R",
		}}, connector.StopRefused},
		"the folder flow's": {connection.Change, &world{
			stop:    done,
			stopped: Done,
		}, 0},
		"the folder flow's, unsaved": {connection.Change, &world{
			stop:    done,
			stopped: Refused,
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := serve(t, row.world)
			s.Stop(context.Background(), StopCommand{By: row.by})
			row.world.told(t, row.want)
		})
	}
}

// told checks what the resume was told last of the owner's Stop.
func (w *world) told(t *testing.T, want connector.StopRecord) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.record != want {
		t.Fatalf("the resume was told %d, want %d", w.record, want)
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
	answer := capabilityport.ConnectionAnswer{
		Status:   status,
		Code:     code,
		Gone:     gone,
		Attempt:  attempt,
		Evidence: evidence,
	}
	w := &world{
		start:   answer,
		stop:    capabilityport.ConnectionAnswer{Status: Done},
		stopped: Done,
	}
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
		got := s.Stop(t.Context(), StopCommand{By: connection.Owner})
		if (got.Status == Done) != (order != "unconfirmed") {
			t.Fatal(order, got)
		}
	}
	if order == "earlier" {
		stop()
	}
	ended := make(chan connection.Outcome, 1)
	go func() { got := s.Start(t.Context(), StartCommand{}); ended <- got }()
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
		w := &world{
			starting:  make(chan struct{}),
			lateAfter: make(chan struct{}),
			halting:   make(chan struct{}),
			halted:    make(chan struct{}),
			late: &capabilityport.ConnectionAnswer{
				Status: Unknown,
				Code:   "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
			},
			stop:    capabilityport.ConnectionAnswer{Status: newest},
			stopped: Done,
		}
		s := serve(t, w)
		ended := make(chan connection.Outcome, 1)
		go func() { got := s.Start(t.Context(), StartCommand{}); ended <- got }()
		<-w.starting
		first := make(chan *StopResult, 1)
		go func() { got := s.Stop(t.Context(), StopCommand{By: connection.Change}); first <- got }()
		<-w.halting
		second := s.Stop(t.Context(), StopCommand{By: connection.Owner})
		if second.Status != newest {
			t.Fatal(second)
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
	w := &world{
		starting: make(chan struct{}),
		halting:  make(chan struct{}),
		halted:   make(chan struct{}),
		late: &capabilityport.ConnectionAnswer{
			Status: Unknown,
			Code:   "CONNECTOR_START_FAILED",
		},
		stop:    capabilityport.ConnectionAnswer{Status: Done},
		stopped: Done,
	}
	s := serve(t, w)
	ended := make(chan connection.Outcome, 1)
	go func() { got := s.Start(t.Context(), StartCommand{Repair: true}); ended <- got }()
	<-w.starting
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan *StopResult, 1)
	go func() { got := s.Stop(ctx, StopCommand{By: connection.Owner}); stopped <- got }()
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
	attempt := &connection.Attempt{
		Unknown:     true,
		OperationID: "pending",
	}
	w := &world{
		state: connector.Process{
			Unresolved: true,
			Unrecorded: true,
		},
		starting: make(chan struct{}),
		late: &capabilityport.ConnectionAnswer{
			Status:  Unknown,
			Code:    "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
			Attempt: attempt,
		},
		stop:    capabilityport.ConnectionAnswer{Status: Done},
		stopped: Done,
	}
	s := serve(t, w)
	ended := make(chan connection.Outcome, 1)
	go func() { got := s.Start(t.Context(), StartCommand{}); ended <- got }()
	<-w.starting
	stop := s.Stop(t.Context(), StopCommand{By: connection.Owner})
	if stop.Status != Done {
		t.Fatal(stop)
	}
	w.told(t, connector.StopSaved)
	if got := <-ended; got.Status != Unknown || got.Code != w.late.Code || got.Attempt != attempt || got.StopSettles {
		t.Fatal(got)
	}
}

// The client of an unknown start may still run. That is what a Stop ends, so the
// answer says that one settles it.
func TestAnUnknownStartSaysThatAStopSettlesIt(t *testing.T) {
	for unrecorded, want := range map[bool]bool{
		false: true,
		true:  false,
	} {
		w := &world{state: connector.Process{
			Running:    true,
			Unresolved: true,
			Unrecorded: unrecorded,
		},
			start: capabilityport.ConnectionAnswer{
				Status: Unknown,
				Code:   "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
			}}
		got := serve(t, w).Start(t.Context(), StartCommand{})
		if got.Status != Unknown || got.StopSettles != want {
			t.Fatal(unrecorded, got)
		}
	}
}
