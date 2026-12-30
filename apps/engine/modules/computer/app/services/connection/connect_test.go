package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func windowCommand() ConnectCommand {
	key := connector.NewSecret("fixture-key-0000000000000000000000000000")
	return ConnectCommand{ComputerID: first().Text("computer.computerId"), Revision: 1, TunnelID: "tunnel", Key: &key}
}

func TestSavingAndConnectingEndsAtTheFirstStepThatIsNotDone(t *testing.T) {
	for name, row := range map[string]struct {
		change func(*world)
		status Status
		step   Step
		code   string
		calls  []string
	}{
		"closed": {func(w *world) { w.closed = true }, Refused, KeyAdmission, "AUTHORITY_CHANGE_IN_PROGRESS", nil},
		"held":   {func(w *world) { w.taken = true }, Refused, KeyAdmission, "AUTHORITY_CHANGE_IN_PROGRESS", []string{"reserve"}},
		"key lost": {func(w *world) {
			w.key = capability.KeyAnswer{Status: Unknown, Code: "K", Recovery: &connector.KeyRecovery{}}
		}, Unknown, KeySaved, "K",
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"not shown": {func(w *world) { w.saves = saved("b").With("revision", 3.0) }, Unknown, KeySaved, codeStep,
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"another computer": {func(w *world) { w.saves = saved("tunnel").With("revision", 3.0).With("computer.generation", 9.0) }, Refused, connectAdmission,
			changed, []string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"key refused": {func(w *world) { w.key = capability.KeyAnswer{Status: Refused, Code: "K"} }, Refused, KeySaved, "K",
			[]string{"reserve", "supersede", "changing", "key tunnel", "release", "answered"}},
		"start refused": {func(w *world) { w.start = capability.ConnectionAnswer{Status: Refused, Code: "S"} }, Refused, connecting, "S",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "release", "answered"}},
		"start lost": {func(w *world) { w.start = capability.ConnectionAnswer{Status: Unknown, Code: "S"} }, Unknown, connecting, "S",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
		"client ended": {func(w *world) {
			w.start = capability.ConnectionAnswer{Status: Unknown, Gone: true, Code: "CONNECTOR_DOCTOR_FAILED"}
		}, Unknown, connecting, "CONNECTOR_DOCTOR_FAILED",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
		"short completion": {func(w *world) { w.start.Code = "S" }, Unknown, connecting, codeStep,
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "started", "release", "answered"}},
		"write refused after save": {func(w *world) { w.start = capability.ConnectionAnswer{Status: Refused, Code: "SETTINGS_WRITE_FAILED"} }, Refused, connecting, "SETTINGS_NOT_SAVED_KEY_SAVED",
			[]string{"reserve", "supersede", "changing", "key tunnel", "start held", "release", "answered"}},
		"no current runtime": {func(*world) {}, Refused, health, string(connector.RefusedAppChanged),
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
	ended := make(chan *ConnectResult, 1)
	go func() {
		got, _ := s.Connect(ctx, windowCommand())
		ended <- got
	}()
	<-w.starting
	// One at a time: a second is refused beside it.
	if second, err := s.Connect(ctx, windowCommand()); err != nil || second.Status != Refused || second.Code != "CONNECTOR_ALREADY_RUNNING" {
		t.Fatal(second, err)
	}
	if _, err := s.Stop(ctx, StopCommand{By: Owner}); err != nil {
		t.Fatal(err)
	}
	if got := <-ended; got.Status != Refused || got.Step != connecting || got.Code != "WITHDRAWN" {
		t.Fatal(got)
	}
}

// Every answered row of the former window receipt. A lost reply has no engine result.
func TestConnectEffects(t *testing.T) {
	for _, row := range []struct {
		step                    Step
		status                  Status
		credentials, connection string
	}{
		{discovery, Refused, "not-started", "not-started"},
		{stopping, Refused, "not-started", "not-started"},
		{KeyAdmission, Refused, "not-started", "not-started"},
		{KeySaved, Refused, "refused", "not-started"},
		{connectAdmission, Refused, "saved", "not-started"},
		{connecting, Refused, "saved", "refused"},
		{savedConnection, Refused, "not-started", "refused"},
		{repair, Refused, "not-started", "refused"},
		{savedHealth, Refused, "not-started", "connected"},
		{health, Refused, "saved", "connected"},
		{discovery, Unknown, "not-started", "not-started"},
		{stopping, Unknown, "not-started", "not-started"},
		{KeyAdmission, Unknown, "not-started", "not-started"},
		{KeySaved, Unknown, "unknown", "not-started"},
		{connectAdmission, Unknown, "saved", "not-started"},
		{connecting, Unknown, "saved", "unknown"},
		{savedConnection, Unknown, "not-started", "unknown"},
		{repair, Unknown, "not-started", "unknown"},
		{savedHealth, Unknown, "not-started", "connected"},
		{health, Unknown, "saved", "connected"},
		{Connected, Done, "saved", "connected"},
		{savedComplete, Done, "not-started", "connected"},
	} {
		result := ConnectResult{Step: row.step, Outcome: Outcome{Status: row.status}}
		effects := result.Effects()
		key, link := effects.Credentials, effects.Connection
		want := "cleared"
		if row.credentials == "not-started" {
			want = "kept"
		}
		if effects.RecoveryDisposition != want {
			t.Errorf("%s %v recovery: want %s", row.step, row.status, want)
		}
		if row.step == KeySaved {
			result.Recovery = &connector.KeyRecovery{}
			if result.Effects().RecoveryDisposition != "held" {
				t.Errorf("%s %v lost key recovery", row.step, row.status)
			}
		}
		if key != row.credentials || link != row.connection {
			t.Errorf("%s %v gave %s and %s, want %s and %s", row.step, row.status, key, link, row.credentials, row.connection)
		}
	}
}
