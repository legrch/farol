package request

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

func TestBothRuleSetsReadTheSameFacts(t *testing.T) {
	var read facts
	raw := `{"revision":2,"computer":{"computerId":"c","generation":3,"name":"n","commands":"workspace","filePolicy":"approved-roots-v1","workspaces":[{"workspaceId":"w","root":"/w","label":"l","access":"read","excludedPaths":[],"rootIdentity":{"device":"1","inode":"2"},"gitMetadata":{"gitDirectory":"/g","commonDirectory":"/c"},"accessCheck":{"buildId":"b","computerGeneration":3,"verifiedAt":"t","rootIdentity":{"device":"1","inode":"2"}}}]},"step":{"configured":true,"reachable":"reachable","verified":{"configRevision":3,"workspaceId":"w"},"needsAction":null,"unavailable":null,"outcomeUnknown":true}}`
	if err := json.Unmarshal([]byte(raw), &read); err != nil {
		t.Fatal(err)
	}
	state, record := read.saved(), read.record()
	folder := state.Computer.Workspaces[0]
	if state.Revision != 2 || !state.Step.OutcomeUnknown || folder.RootIdentity.Inode != "2" || folder.GitMetadata.CommonDirectory != "/c" ||
		folder.AccessCheck.ComputerGeneration != 3 || *state.Step.Verified.WorkspaceID != "w" {
		t.Fatal(state)
	}
	held := record.Computer.Workspaces[0]
	if record.Revision != 2 || record.Computer.Generation != 3 || held.RootIdentity.Device != "1" || held.AccessCheck.BuildID != "b" ||
		record.Computer.Verification.ConfigRevision != 3 {
		t.Fatal(record)
	}
}

const savedConnector = `{"generation":8,"profile":"farol","tunnelId":"tunnel",` +
	`"tunnelClient":{"executablePath":"/c","executableSha256":"sha","version":"v","protocol":"p","verifiedAt":"t"},` +
	`"credential":"stored","chatgptApp":{"name":"app","tunnelId":"tunnel","connectorGeneration":8},` +
	`"runtime":{"state":"ready","runtimeGeneration":"r","computerGeneration":4,"buildId":"b","connectorGeneration":8,"observedAt":"o"},` +
	`"confirmed":{"tunnelId":"tunnel","connectorGeneration":8,"confirmedAt":"c"}}`

const savedConnect = `{"visited":true,"skipped":true,"configured":true,"reachable":"reachable","needsAction":"act","unavailable":"gone","outcomeUnknown":true,"recovery":"recover"}`

const savedFacts = `{"revision":2,"computer":{"generation":4},"step":{"configured":true,"reachable":"reachable","needsAction":"act","unavailable":"gone","outcomeUnknown":true,"visited":true,"skipped":true,"recovery":"recover","verified":null},"connector":` +
	savedConnector + `,"connect":` + savedConnect + `}`

func TestTheConnectorFactsAreReadAsSaved(t *testing.T) {
	var read facts
	if err := strict([]byte(savedFacts), &read); err != nil {
		t.Fatal(err)
	}
	tunnel, action, unavailable := "tunnel", "act", "gone"
	want := connector.Settings{
		Revision: 2,
		Computer: connector.Computer{Generation: 4},
		Connector: connector.Connector{
			Generation: 8,
			Profile:    "farol",
			TunnelID:   &tunnel,
			TunnelClient: &connector.TunnelClient{
				ClientSelection: connector.ClientSelection{
					ExecutablePath:   "/c",
					ExecutableSHA256: "sha",
					Version:          "v",
					Protocol:         "p",
				},
				VerifiedAt: "t",
			},
			Credential: connector.CredentialStored,
			ChatGPTApp: &connector.AppSelection{
				Name:                "app",
				TunnelID:            "tunnel",
				ConnectorGeneration: 8,
			},
			Runtime: &connector.Runtime{
				RuntimeObservation: connector.RuntimeObservation{
					State:              connector.RuntimeReady,
					RuntimeGeneration:  "r",
					ComputerGeneration: 4,
					BuildID:            "b",
				},
				ConnectorGeneration: 8,
				ObservedAt:          "o",
			},
			Confirmation: &connector.Confirmation{
				TunnelID:            "tunnel",
				ConnectorGeneration: 8,
				ConfirmedAt:         "c",
			},
		},
		Connect: connector.Readiness{
			Visited:        true,
			Skipped:        true,
			Configured:     true,
			Reachable:      snapshot.Reachable,
			NeedsAction:    &action,
			Unavailable:    &unavailable,
			OutcomeUnknown: true,
			Recovery:       "recover",
		},
	}
	if got := read.record(); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	step := read.saved().Step
	if !step.Configured || step.Reachable != snapshot.Reachable || *step.NeedsAction != action || *step.Unavailable != unavailable || !step.OutcomeUnknown {
		t.Fatalf("%+v", step)
	}
}

func TestTheConnectorFactsAreReadStrictly(t *testing.T) {
	for _, row := range []struct {
		old string
		new string
		ok  bool
	}{
		{`"generation":8`, `"generation":8,"more":1`, false},
		{`"version":"v"`, `"version":"v","more":1`, false},
		{`"verifiedAt":"t"`, `"verifiedAt":"t","more":1`, false},
		{`"name":"app"`, `"name":"app","more":1`, false},
		{`"observedAt":"o"`, `"observedAt":"o","more":1`, false},
		{`"confirmedAt":"c"`, `"confirmedAt":"c","more":1`, false},
		{`"recovery":"recover"}}`, `"recovery":"recover","more":1}}`, false},
		{`"recovery":"recover","verified"`, `"recovery":"recover","more":1,"verified"`, false},
		{`"generation":8`, `"generation":"8"`, false},
		{`"state":"ready"`, `"state":1`, false},
		{`"tunnelId":"tunnel",`, `"tunnelId":"\ud800",`, false},
		{`"generation":8`, `"Generation":8`, true},
		{`"generation":8`, `"generation":7,"generation":8`, true},
		{`"executableSha256":"sha"`, `"executableSHA256":"sha"`, true},
		{`"version":"v",`, ``, true},
		{`"state":"ready",`, ``, true},
		{savedConnector, `null`, true},
		{savedConnector, `{}`, true},
		{savedConnect, `null`, true},
		{savedConnect, `{}`, true},
		{savedConnector, `[]`, false},
	} {
		text := strings.Replace(savedFacts, row.old, row.new, 1)
		var read facts
		if err := strict([]byte(text), &read); text == savedFacts || (err == nil) != row.ok {
			t.Error(row.old, row.new, err)
		}
	}
}
