package connector

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

func TestPendingReadinessCarriesTheUnknownFlag(t *testing.T) {
	tunnel := "tunnel-1"
	for _, previous := range []bool{false, true} {
		if got := pendingReadiness(Readiness{OutcomeUnknown: previous}, Connector{}, ""); got.OutcomeUnknown != previous {
			t.Errorf("%v: %v", previous, got.OutcomeUnknown)
		}
	}
	for _, row := range []struct {
		connector Connector
		want      string
	}{
		{Connector{}, "Choose the verified tunnel-client executable."},
		{Connector{TunnelClient: &TunnelClient{}}, "Enter the OpenAI tunnel ID."},
		{Connector{
			TunnelClient: &TunnelClient{},
			TunnelID:     &tunnel,
			Credential:   CredentialMissing,
		},
			"Store the tunnel runtime key in the private connector store."},
		{Connector{
			TunnelClient: &TunnelClient{},
			TunnelID:     &tunnel,
			Credential:   CredentialStored,
		},
			"Start the connector and check readiness."},
	} {
		got := pendingReadiness(Readiness{}, row.connector, "")
		if got.NeedsAction == nil || *got.NeedsAction != row.want {
			t.Errorf("want %q", row.want)
		}
		if got.Configured != (row.connector.Credential == CredentialStored) {
			t.Errorf("configured %v for %q", got.Configured, row.want)
		}
	}
}

func TestTheFlagAndAnUnknownProcessAreEachUncertain(t *testing.T) {
	unknown := Settings{Connect: Readiness{OutcomeUnknown: true}}
	if !unknown.Uncertain() {
		t.Fatal("the flag alone is uncertain")
	}
	unknown = Settings{Connector: Connector{Runtime: &Runtime{RuntimeObservation: RuntimeObservation{State: RuntimeUnknown}}}}
	if !unknown.Uncertain() {
		t.Fatal("an unknown process is uncertain")
	}
}

func TestRunningAndAnsweredAreOfOneBuild(t *testing.T) {
	const build, runtime = "build", "runtime"
	tunnel, folder := "tunnel-1", "folder"
	settings := func() Settings {
		return Settings{
			Computer: Computer{
				Generation: 4,
				Workspaces: []Workspace{{WorkspaceID: folder}},
				Verification: &snapshot.Verification{
					ConfigRevision: 4,
					WorkspaceID:    &folder,
				},
			},
			Connector: Connector{
				Generation:   3,
				TunnelID:     &tunnel,
				TunnelClient: &TunnelClient{},
				Credential:   CredentialStored,
				ChatGPTApp: &AppSelection{
					Name:                "Farol",
					TunnelID:            tunnel,
					ConnectorGeneration: 3,
				},
				Runtime: &Runtime{
					RuntimeObservation: RuntimeObservation{
						State:              RuntimeReady,
						RuntimeGeneration:  runtime,
						ComputerGeneration: 4,
						BuildID:            build,
					},
					ConnectorGeneration: 3,
				},
				Confirmation: &Confirmation{
					TunnelID:            tunnel,
					ConnectorGeneration: 3,
				},
			},
		}
	}
	if s := settings(); !s.Running(build) || !s.Answered(build) || s.Running("other") || s.Answered("other") {
		t.Fatal("an answered connection")
	}
	// No folder at all is a selection of its own.
	none := settings()
	none.Computer = Computer{Generation: 4}
	if !none.Answered(build) {
		t.Error("an answer without folders")
	}
	for name, change := range map[string]func(*Settings){
		"drained":           func(s *Settings) { s.Connector.Runtime.State = RuntimeUnreachable },
		"another Computer":  func(s *Settings) { s.Computer.Generation = 5 },
		"another connector": func(s *Settings) { s.Connector.Generation = 4 },
		"no key":            func(s *Settings) { s.Connector.Credential = CredentialMissing },
	} {
		s := settings()
		if change(&s); s.Running(build) || s.Answered(build) {
			t.Error("running while", name)
		}
	}
	for name, change := range map[string]func(*Settings){
		"no app chosen":    func(s *Settings) { s.Connector.ChatGPTApp = nil },
		"no confirmation":  func(s *Settings) { s.Connector.Confirmation = nil },
		"another tunnel":   func(s *Settings) { s.Connector.Confirmation.TunnelID = "tunnel-2" },
		"an earlier key":   func(s *Settings) { s.Connector.Confirmation.ConnectorGeneration = 2 },
		"an unknown write": func(s *Settings) { s.Connect.OutcomeUnknown = true },
	} {
		s := settings()
		if change(&s); !s.Running(build) || s.Answered(build) {
			t.Error("answered with", name)
		}
	}
}

func TestObserveRuntimeAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "observeRuntime", func(settings Settings, input observationRow) (Delta, error) {
		return ObserveRuntime(settings, RuntimeObservation(input), recordNow)
	})
}

func TestOnlyAnUnknownRuntimeIsOneOfUnknownOutcome(t *testing.T) {
	for name, row := range map[string]struct {
		runtime *Runtime
		unknown bool
	}{
		"none":    {nil, false},
		"ready":   {&Runtime{State: RuntimeReady}, false},
		"unknown": {&Runtime{State: RuntimeUnknown}, true},
	} {
		if (Settings{Connector: Connector{Runtime: row.runtime}}).RuntimeUnknown() != row.unknown {
			t.Error(name)
		}
	}
}
