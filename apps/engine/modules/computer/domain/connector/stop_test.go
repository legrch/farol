package connector

import (
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

func TestPublishStopAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "publishStop", func(settings Settings, input stopRow) (Delta, error) {
		return PublishStop(settings, Stop(input), recordNow)
	})
}

// fresh is a configured connector with nothing live, over one folder.
func fresh() Settings {
	tunnel := "tunnel-1"
	return Settings{
		Revision: 4,
		Computer: Computer{Generation: 7},
		Connector: Connector{
			Generation:   2,
			Profile:      "farol",
			TunnelID:     &tunnel,
			TunnelClient: &TunnelClient{},
			Credential:   CredentialStored,
		},
		Connect: Readiness{
			Visited:    true,
			Configured: true,
			Reachable:  snapshot.ReachUnknown,
		},
	}
}

// wrote is the settings after a rule that must not refuse.
func wrote(t *testing.T, before Settings) func(Delta, error) Settings {
	return func(delta Delta, err error) Settings {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return merged(t, before, delta)
	}
}

func observed(t *testing.T, before Settings, state RuntimeState) Settings {
	t.Helper()
	return wrote(t, before)(ObserveRuntime(before, RuntimeObservation{
		State:              state,
		RuntimeGeneration:  "run",
		ComputerGeneration: before.Computer.Generation,
		BuildID:            "build",
	}, recordNow))
}

func TestSettlingAnUnknownRuntimeIsAStopThatCannotResume(t *testing.T) {
	unknown := observed(t, fresh(), RuntimeUnknown)
	unknown.Connector.Confirmation = &Confirmation{
		TunnelID:            "tunnel-1",
		ConnectorGeneration: unknown.Connector.Generation,
	}
	if !unknown.Uncertain() || !unknown.Connect.OutcomeUnknown {
		t.Fatal("not unknown", unknown.Connect)
	}
	after := wrote(t, unknown)(Settle(unknown))
	connector, connect := after.Connector, after.Connect
	if after.Revision != unknown.Revision+1 || connector.Runtime != nil || !connector.Confirmed() ||
		connector.Generation != unknown.Connector.Generation ||
		connect.OutcomeUnknown || after.Uncertain() || connect.Reachable != snapshot.ReachUnknown || connect.Unavailable != nil || connect.NeedsAction == nil || *connect.NeedsAction != "Start the connector and check readiness." {
		t.Fatalf("%+v %+v", connector, connect)
	}
	if err := AdmitStart(after, StartGate{
		OriginalStopClear: true,
		Fence:             &FenceRecovery{Status: "clear"},
	}); err != nil {
		t.Fatal("a start is refused", err)
	}
	// Nothing starts by itself: there is no runtime to give back, however clean
	// the run before was.
	saved := Restorable{
		Settings:          after,
		ComputerReachable: snapshot.Reachable,
	}
	for _, launch := range []Launch{{PreviousRunClean: true}, {Checked: &Checked{Restore: true}}} {
		if Resumable(saved) || ShouldResume(launch, saved) {
			t.Fatal("a settled connector resumes")
		}
	}
	again, err := Settle(after)
	if err != nil || !again.Unchanged() {
		t.Fatal("settled twice", again, err)
	}
}

func TestSettlingChangesNothingWithoutAnUnknownRuntime(t *testing.T) {
	ready := observed(t, fresh(), RuntimeReady)
	fenced := wrote(t, ready)(BeginCredential(ready))
	for name, before := range map[string]Settings{
		"nothing saved": fresh(),
		"ready":         ready,
		"unreachable":   observed(t, fresh(), RuntimeUnreachable),
		"a key change":  fenced,
	} {
		delta, err := Settle(before)
		if err != nil || !reflect.DeepEqual(delta, Delta{}) {
			t.Fatal(name, delta, err)
		}
	}
}

// The rules never put an unknown runtime and a key change together, which is why
// the flag beside an unknown runtime has that runtime alone as its cause.
func TestNoKeyChangeStandsBesideAnUnknownRuntime(t *testing.T) {
	unknown := observed(t, fresh(), RuntimeUnknown)
	if _, err := BeginCredential(unknown); !errors.Is(err, domain.ErrConnectorUnknown) {
		t.Fatal("a key change over an unknown runtime", err)
	}
	fenced := wrote(t, fresh())(BeginCredential(fresh()))
	for _, state := range []RuntimeState{RuntimeUnknown, RuntimeReady} {
		if _, err := ObserveRuntime(fenced, RuntimeObservation{
			State:              state,
			ComputerGeneration: 7,
		}, recordNow); !errors.Is(err, domain.ErrConnectorUnknown) {
			t.Fatal("a runtime over a key change", state, err)
		}
	}
}

// Over every unknown process the runtime goes with its flag and nothing else of
// the connector moves.
func TestSettleOverEveryUnknownProcess(t *testing.T) {
	for _, state := range unknownProcesses() {
		after := wrote(t, state)(Settle(state))
		kept := after.Connector
		kept.Runtime = state.Connector.Runtime
		if after.Connector.Runtime != nil || after.Connect.OutcomeUnknown || after.Uncertain() ||
			after.Revision != state.Revision+1 || !reflect.DeepEqual(kept, state.Connector) {
			t.Errorf("flag %t: %+v %+v", state.Connect.OutcomeUnknown, after.Connector, after.Connect)
		}
	}
}

func TestQuietNeedsNothingRunningOrPending(t *testing.T) {
	for _, row := range []struct {
		work  Work
		quiet bool
	}{
		{Work{}, true},
		{Work{Running: true}, true},
		{Work{Task: true}, true},
		{Work{
			Running: true,
			Task:    true,
		}, false},
		{Work{PendingEdit: true}, false},
		{Work{Slot: true}, false},
		{Work{Starting: true}, false},
		{Work{Authority: true}, false},
	} {
		if row.work.Quiet() != row.quiet {
			t.Errorf("%+v", row.work)
		}
	}
}
