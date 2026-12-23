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
