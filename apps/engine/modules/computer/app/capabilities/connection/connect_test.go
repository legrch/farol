package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func windowCommand() ConnectCommand {
	key := connector.NewSecret("fixture-key-0000000000000000000000000000")
	return ConnectCommand{
		ComputerID: first().Text("computer.computerId"),
		Revision:   1,
		TunnelID:   "tunnel",
		Key:        &key,
	}
}

func TestStartAdmissionAfterSavingTheKey(t *testing.T) {
	const code = "CONNECTOR_STOP_UNCONFIRMED"
	w := &world{
		document: withClient(first()),
		key:      capabilityport.KeyAnswer{Status: Done},
		saves:    saved("tunnel").With("revision", 3.0),
		start: capabilityport.ConnectionAnswer{
			Status: Refused,
			Code:   code,
		},
	}
	s := serve(t, w)
	got := s.Connect(t.Context(), windowCommand())
	if got.Step != connection.StepConnecting || got.Status != Unknown || got.Code != code ||
		got.Effects() != (connection.Effects{
			Credentials:         "saved",
			Connection:          "unknown",
			RecoveryDisposition: "cleared",
		}) {
		t.Fatal(got)
	}
	expect(t, w, "reserve", "supersede", "changing", "key tunnel", "start held", "release", "answered")
	view := s.Watch(t.Context(), 0)
	if view.Step != connection.StepConnecting || view.Outcome != Unknown {
		t.Fatal(view)
	}
}

func TestSavingAndConnectingEndsAtTheFirstStepThatIsNotDone(t *testing.T) {
	for name, row := range map[string]struct {
		change func(*world)
		status Status
		step   connection.Step
		code   string
		calls  []string
	}{
		"closed": {func(w *world) { w.closed = true }, Refused, connection.StepKeyAdmission, "AUTHORITY_CHANGE_IN_PROGRESS", nil},
		"held":   {func(w *world) { w.taken = true }, Refused, connection.StepKeyAdmission, "AUTHORITY_CHANGE_IN_PROGRESS", []string{"reserve"}},
		"key lost": {func(w *world) {
			w.key = capabilityport.KeyAnswer{
				Status:   Unknown,
				Code:     "K",
				Recovery: &connector.KeyRecovery{},
			}
		}, Unknown, connection.StepKeySaved, "K",
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"not shown": {func(w *world) { w.saves = saved("b").With("revision", 3.0) }, Unknown, connection.StepKeySaved, connection.CodeStep,
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"another computer": {func(w *world) { w.saves = saved("tunnel").With("revision", 3.0).With("computer.generation", 9.0) }, Refused, connection.StepConnectAdmission,
			changed, []string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"write refused before save": {func(w *world) {
			w.key = capabilityport.KeyAnswer{
				Status: Refused,
				Code:   "SETTINGS_WRITE_FAILED",
			}
		}, Refused, connection.StepKeySaved, "SETTINGS_NOT_SAVED",
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"key refused": {func(w *world) {
			w.key = capabilityport.KeyAnswer{
				Status: Refused,
				Code:   "K",
			}
		}, Refused, connection.StepKeySaved, "K",
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"start refused": {func(w *world) {
			w.start = capabilityport.ConnectionAnswer{
				Status: Refused,
				Code:   "S",
			}
		}, Refused, connection.StepConnecting, "S",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "release", "answered"}},
		"start lost": {func(w *world) {
			w.start = capabilityport.ConnectionAnswer{
				Status: Unknown,
				Code:   "S",
			}
		}, Unknown, connection.StepConnecting, "S",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
		"client ended": {func(w *world) {
			w.start = capabilityport.ConnectionAnswer{
				Status: Unknown,
				Gone:   true,
				Code:   "CONNECTOR_DOCTOR_FAILED",
			}
		}, Unknown, connection.StepConnecting, "CONNECTOR_DOCTOR_FAILED",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
		"short completion": {func(w *world) { w.start.Code = "S" }, Unknown, connection.StepConnecting, connection.CodeStep,
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
		"write refused after save": {func(w *world) {
			w.start = capabilityport.ConnectionAnswer{
				Status: Refused,
				Code:   "SETTINGS_WRITE_FAILED",
			}
		}, Refused, connection.StepConnecting, "SETTINGS_NOT_SAVED_KEY_SAVED",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "release", "answered"}},
		"no current runtime": {func(*world) {}, Refused, connection.StepHealth, string(domain.ErrConnectorAppChanged),
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{
				document: withClient(first()),
				key:      capabilityport.KeyAnswer{Status: Done},
				start:    capabilityport.ConnectionAnswer{Status: Done},
				saves:    saved("tunnel").With("revision", 3.0),
			}
			row.change(w)
			s := serve(t, w)
			got := s.Connect(context.Background(), windowCommand())
			if got.Status != row.status || got.Step != row.step || got.Code != row.code {
				t.Fatal(got)
			}
			expect(t, w, row.calls...)
		})
	}
}

func TestAStopWithdrawsTheStartOfASaveAndConnect(t *testing.T) {
	ctx := context.Background()
	w := &world{
		document: withClient(first()),
		key:      capabilityport.KeyAnswer{Status: Done},
		saves:    saved("tunnel").With("revision", 3.0),
		starting: make(chan struct{}),
		stop:     capabilityport.ConnectionAnswer{Status: Done},
		stopped:  Done,
	}
	s := serve(t, w)
	ended := make(chan connection.Connected, 1)
	go func() {
		got := s.Connect(ctx, windowCommand())
		ended <- got
	}()
	<-w.starting
	// One at a time: a second is refused beside it.
	if second := s.Connect(ctx, windowCommand()); second.Status != Refused || second.Code != "CONNECTOR_ALREADY_RUNNING" {
		t.Fatal(second)
	}
	s.Stop(ctx, StopCommand{By: connection.Owner})
	if got := <-ended; got.Status != Refused || got.Step != connection.StepConnecting || got.Code != "WITHDRAWN" {
		t.Fatal(got)
	}
}
