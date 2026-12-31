package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func windowCommand() ConnectCommand {
	key := connector.NewSecret("fixture-key-0000000000000000000000000000")
	return ConnectCommand{ComputerID: first().Text("computer.computerId"), Revision: 1, TunnelID: "tunnel", Key: &key}
}

func TestStartAdmissionAfterSavingTheKey(t *testing.T) {
	const code = "CONNECTOR_STOP_UNCONFIRMED"
	w := &world{
		document: withClient(first()), key: capability.KeyAnswer{Status: Done},
		saves: saved("tunnel").With("revision", 3.0),
		start: capability.ConnectionAnswer{Status: Refused, Code: code},
	}
	s := serve(t, w)
	got, err := s.Connect(t.Context(), windowCommand())
	if err != nil || got.Step != connectiondomain.StepConnecting || got.Status != Unknown || got.Code != code ||
		got.Effects() != (connectiondomain.Effects{Credentials: "saved", Connection: "unknown", RecoveryDisposition: "cleared"}) {
		t.Fatal(got, err)
	}
	expect(t, w, "reserve", "supersede", "changing", "key tunnel", "start held", "release", "answered")
	view, err := s.Watch(t.Context(), WatchQuery{})
	if err != nil || view.Step != connectiondomain.StepConnecting || view.Outcome != Unknown {
		t.Fatal(view, err)
	}
}

func TestSavingAndConnectingEndsAtTheFirstStepThatIsNotDone(t *testing.T) {
	for name, row := range map[string]struct {
		change func(*world)
		status Status
		step   connectiondomain.Step
		code   string
		calls  []string
	}{
		"closed": {func(w *world) { w.closed = true }, Refused, connectiondomain.StepKeyAdmission, "AUTHORITY_CHANGE_IN_PROGRESS", nil},
		"held":   {func(w *world) { w.taken = true }, Refused, connectiondomain.StepKeyAdmission, "AUTHORITY_CHANGE_IN_PROGRESS", []string{"reserve"}},
		"key lost": {func(w *world) {
			w.key = capability.KeyAnswer{Status: Unknown, Code: "K", Recovery: &connector.KeyRecovery{}}
		}, Unknown, connectiondomain.StepKeySaved, "K",
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"not shown": {func(w *world) { w.saves = saved("b").With("revision", 3.0) }, Unknown, connectiondomain.StepKeySaved, connectiondomain.CodeStep,
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"another computer": {func(w *world) { w.saves = saved("tunnel").With("revision", 3.0).With("computer.generation", 9.0) }, Refused, connectiondomain.StepConnectAdmission,
			changed, []string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"write refused before save": {func(w *world) { w.key = capability.KeyAnswer{Status: Refused, Code: "SETTINGS_WRITE_FAILED"} }, Refused, connectiondomain.StepKeySaved, "SETTINGS_NOT_SAVED",
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"key refused": {func(w *world) { w.key = capability.KeyAnswer{Status: Refused, Code: "K"} }, Refused, connectiondomain.StepKeySaved, "K",
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"start refused": {func(w *world) { w.start = capability.ConnectionAnswer{Status: Refused, Code: "S"} }, Refused, connectiondomain.StepConnecting, "S",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "release", "answered"}},
		"start lost": {func(w *world) { w.start = capability.ConnectionAnswer{Status: Unknown, Code: "S"} }, Unknown, connectiondomain.StepConnecting, "S",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
		"client ended": {func(w *world) {
			w.start = capability.ConnectionAnswer{Status: Unknown, Gone: true, Code: "CONNECTOR_DOCTOR_FAILED"}
		}, Unknown, connectiondomain.StepConnecting, "CONNECTOR_DOCTOR_FAILED",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
		"short completion": {func(w *world) { w.start.Code = "S" }, Unknown, connectiondomain.StepConnecting, connectiondomain.CodeStep,
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
		"write refused after save": {func(w *world) { w.start = capability.ConnectionAnswer{Status: Refused, Code: "SETTINGS_WRITE_FAILED"} }, Refused, connectiondomain.StepConnecting, "SETTINGS_NOT_SAVED_KEY_SAVED",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "release", "answered"}},
		"no current runtime": {func(*world) {}, Refused, connectiondomain.StepHealth, string(connector.RefusedAppChanged),
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{document: withClient(first()), key: capability.KeyAnswer{Status: Done}, start: capability.ConnectionAnswer{Status: Done}, saves: saved("tunnel").With("revision", 3.0)}
			row.change(w)
			s := serve(t, w)
			got, err := s.Connect(context.Background(), windowCommand())
			if err != nil || got.Status != row.status || got.Step != row.step || got.Code != row.code {
				t.Fatal(got, err)
			}
			expect(t, w, row.calls...)
		})
	}
}

func TestAStopWithdrawsTheStartOfASaveAndConnect(t *testing.T) {
	ctx := context.Background()
	w := &world{document: withClient(first()), key: capability.KeyAnswer{Status: Done}, saves: saved("tunnel").With("revision", 3.0), starting: make(chan struct{}),
		stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
	s := serve(t, w)
	ended := make(chan *connectiondomain.Connected, 1)
	go func() {
		got, _ := s.Connect(ctx, windowCommand())
		ended <- got
	}()
	<-w.starting
	// One at a time: a second is refused beside it.
	if second, err := s.Connect(ctx, windowCommand()); err != nil || second.Status != Refused || second.Code != "CONNECTOR_ALREADY_RUNNING" {
		t.Fatal(second, err)
	}
	if _, err := s.Stop(ctx, StopCommand{By: connectiondomain.Owner}); err != nil {
		t.Fatal(err)
	}
	if got := <-ended; got.Status != Refused || got.Step != connectiondomain.StepConnecting || got.Code != "WITHDRAWN" {
		t.Fatal(got)
	}
}
