package connector

import "testing"

func TestPendingReadinessCarriesTheUnknownFlag(t *testing.T) {
	pending := true
	tunnel := "tunnel-1"
	for _, row := range []struct {
		previous, pending, want bool
	}{{false, false, false}, {true, false, true}, {false, true, true}, {true, true, true}} {
		connector := Connector{}
		if row.pending {
			connector.AppVerificationPending = &pending
		}
		got := pendingReadiness(Readiness{OutcomeUnknown: row.previous}, connector, "")
		if got.OutcomeUnknown != row.want {
			t.Errorf("%+v: %v", row, got.OutcomeUnknown)
		}
	}
	for _, row := range []struct {
		connector Connector
		want      string
	}{
		{Connector{}, "Choose the verified tunnel-client executable."},
		{Connector{TunnelClient: &TunnelClient{}}, "Enter the OpenAI tunnel ID."},
		{Connector{TunnelClient: &TunnelClient{}, TunnelID: &tunnel, Credential: CredentialMissing},
			"Store the tunnel runtime key in the private connector store."},
		{Connector{TunnelClient: &TunnelClient{}, TunnelID: &tunnel, Credential: CredentialStored},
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

func TestAPendingAppCheckIsNotAnUncertainConnector(t *testing.T) {
	pending := true
	unknown := Settings{Connect: Readiness{OutcomeUnknown: true}}
	if !unknown.Uncertain() {
		t.Fatal("the flag alone is uncertain")
	}
	unknown.Connector.AppVerificationPending = &pending
	if unknown.Uncertain() {
		t.Fatal("a pending app check is not uncertain")
	}
	unknown.Connector.Runtime = &Runtime{RuntimeObservation: RuntimeObservation{State: RuntimeUnknown}}
	if !unknown.Uncertain() {
		t.Fatal("an unknown process stays uncertain")
	}
}

func TestRunningAndAnsweredAreOfOneBuild(t *testing.T) {
	const build, runtime = "build", "runtime"
	tunnel, folder := "tunnel-1", "folder"
	proof := AttachmentProof{WorkspaceID: &folder, RuntimeGeneration: runtime, ComputerGeneration: 4, BuildID: build, ChallengeSHA256: "asked"}
	settings := func() Settings {
		return Settings{
			Computer: Computer{Generation: 4, Workspaces: []Workspace{{WorkspaceID: folder}},
				Verification: &Verification{ConfigRevision: 4, WorkspaceID: &folder}},
			Connector: Connector{Generation: 3, TunnelID: &tunnel, TunnelClient: &TunnelClient{}, Credential: CredentialStored,
				ChatGPTApp: &AppSelection{Name: "Farol", TunnelID: tunnel, ConnectorGeneration: 3},
				Runtime: &Runtime{RuntimeObservation: RuntimeObservation{State: RuntimeReady, RuntimeGeneration: runtime,
					ComputerGeneration: 4, BuildID: build}, ConnectorGeneration: 3},
				Attachment: &Attachment{AttachmentProof: proof, TunnelID: tunnel, ConnectorGeneration: 3}},
			Connect: Readiness{Verified: &Verification{ConfigRevision: 3, WorkspaceID: &folder, RuntimeGeneration: runtime, BuildID: build}},
		}
	}
	if s := settings(); !s.Running(build) || !s.Answered(build) || s.Running("other") || s.Answered("other") {
		t.Fatal("an answered connection")
	}
	// No folder at all is a selection of its own.
	none := settings()
	none.Computer = Computer{Generation: 4}
	none.Connector.Attachment.WorkspaceID, none.Connect.Verified.WorkspaceID = nil, nil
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
		"no answer":        func(s *Settings) { s.Connector.Attachment = nil },
		"an unknown check": func(s *Settings) { s.Connect.OutcomeUnknown = true },
		"asked again": func(s *Settings) {
			s.Connector.Challenge = &Challenge{ChallengeSHA256: "later", RuntimeGeneration: runtime, ComputerGeneration: 4, BuildID: build}
		},
	} {
		s := settings()
		if change(&s); !s.Running(build) || s.Answered(build) {
			t.Error("answered with", name)
		}
	}
}

func TestObserveRuntimeAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "observeRuntime", func(settings Settings, input RuntimeObservation) (Delta, error) {
		return ObserveRuntime(settings, input, recordNow)
	})
}
