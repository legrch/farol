package settings

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// The order and spelling of every field predate the Go records.
func TestTheSavedRecordKeepsItsBytes(t *testing.T) {
	for _, want := range []string{
		`{"revision":7,"computer":{"generation":7,"workspaces":[{"workspaceId":"x","rootIdentity":{"device":"x","inode":"x"},"accessCheck":{"buildId":"x","computerGeneration":7,"verifiedAt":"x","rootIdentity":{"device":"x","inode":"x"}}}],"verified":{"profile":"p","configRevision":4,"workspaceId":"w","runtimeGeneration":"r","buildId":"b","protocol":"p","verifiedAt":"v"}},"connector":{"generation":7,"profile":"x","tunnelId":"x","tunnelClient":{"executablePath":"x","executableSha256":"x","version":"x","protocol":"x","verifiedAt":"x"},"credential":"x","chatgptApp":{"name":"x","tunnelId":"x","connectorGeneration":7},"runtime":{"state":"x","runtimeGeneration":"x","computerGeneration":7,"buildId":"x","connectorGeneration":7,"observedAt":"x"},"confirmed":{"tunnelId":"x","connectorGeneration":7,"confirmedAt":"x"}},"connect":{"visited":true,"skipped":true,"configured":true,"reachable":"x","needsAction":"x","unavailable":"x","outcomeUnknown":true,"recovery":"x"}}`,
		`{"revision":0,"computer":{"generation":0,"workspaces":null,"verified":null},"connector":{"generation":0,"profile":"","tunnelId":null,"tunnelClient":null,"credential":"","runtime":null,"confirmed":null},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"","needsAction":null,"unavailable":null,"outcomeUnknown":false}}`,
		`{"revision":0,"computer":{"generation":0,"workspaces":[{"workspaceId":"w"}],"verified":null},"connector":{"generation":0,"profile":"","tunnelId":null,"tunnelClient":null,"credential":"","runtime":null,"confirmed":null},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"","needsAction":null,"unavailable":null,"outcomeUnknown":false}}`,
	} {
		var saved savedSettings
		if err := json.Unmarshal([]byte(want), &saved); err != nil {
			t.Fatal(err)
		}
		if data, err := json.Marshal(saved); err != nil || string(data) != want {
			t.Errorf("encoded as %s, want %s (%v)", data, want, err)
		}
	}
}

func TestAnAnswerNamesOnlyWhatItChanges(t *testing.T) {
	revision, tunnel := uint64(3), "tunnel"
	for _, row := range []struct {
		delta connector.Delta
		want  string
	}{
		{connector.Delta{}, `{}`},
		{connector.Delta{Connector: &connector.ConnectorDelta{}}, `{"connector":{}}`},
		{
			connector.Delta{
				Revision: &revision,
				Connector: &connector.ConnectorDelta{
					TunnelID: &connector.Next[string]{Value: &tunnel},
					Runtime:  &connector.Next[connector.Runtime]{},
				},
			},
			`{"revision":3,"connector":{"tunnelId":"tunnel","runtime":null}}`,
		},
	} {
		if got, err := json.Marshal(SpellRecord(row.delta)); err != nil || string(got) != row.want {
			t.Errorf("got %s, want %s (%v)", got, row.want, err)
		}
	}
}

// Every field of the connector types is saved here with a value of its own, so
// that one that the mapping drops or crosses is seen.
func TestAFullSavedRecordKeepsEveryField(t *testing.T) {
	const record = `{"revision":1,"computer":{"generation":2,` +
		`"workspaces":[{"workspaceId":"workspace","rootIdentity":{"device":"device","inode":"inode"},` +
		`"accessCheck":{"buildId":"check build","computerGeneration":3,"verifiedAt":"checked","rootIdentity":{"device":"check device","inode":"check inode"}}}],` +
		`"verified":{"profile":"verified profile","configRevision":4,"workspaceId":"verified workspace","runtimeGeneration":"verified runtime","buildId":"verified build","protocol":"verified protocol","verifiedAt":"verified"}},` +
		`"connector":{"generation":5,"profile":"profile","tunnelId":"tunnel",` +
		`"tunnelClient":{"executablePath":"path","executableSha256":"sha","version":"version","protocol":"protocol","verifiedAt":"client verified"},` +
		`"credential":"stored","chatgptApp":{"name":"app","tunnelId":"app tunnel","connectorGeneration":6},` +
		`"runtime":{"state":"ready","runtimeGeneration":"runtime","computerGeneration":7,"buildId":"runtime build","connectorGeneration":8,"observedAt":"observed"},` +
		`"confirmed":{"tunnelId":"confirmed tunnel","connectorGeneration":9,"confirmedAt":"confirmed"}},` +
		`"connect":{"visited":true,"skipped":true,"configured":true,"reachable":"reachable","needsAction":"action","unavailable":"reason","outcomeUnknown":true,"recovery":"recovery"}}`
	var saved savedSettings
	if err := json.Unmarshal([]byte(record), &saved); err != nil {
		t.Fatal(err)
	}
	tunnel, action, reason, workspace := "tunnel", "action", "reason", "verified workspace"
	want := connector.Settings{
		Revision: 1,
		Computer: connector.Computer{
			Generation: 2,
			Workspaces: []connector.Workspace{{
				WorkspaceID: "workspace",
				RootIdentity: &connector.RootIdentity{
					Device: "device",
					Inode:  "inode",
				},
				AccessCheck: &connector.AccessCheck{
					BuildID:            "check build",
					ComputerGeneration: 3,
					VerifiedAt:         "checked",
					RootIdentity: connector.RootIdentity{
						Device: "check device",
						Inode:  "check inode",
					},
				},
			}},
			Verification: &snapshot.Verification{
				Profile:           "verified profile",
				ConfigRevision:    4,
				WorkspaceID:       &workspace,
				RuntimeGeneration: "verified runtime",
				BuildID:           "verified build",
				Protocol:          "verified protocol",
				VerifiedAt:        "verified",
			},
		},
		Connector: connector.Connector{
			Generation: 5,
			Profile:    "profile",
			TunnelID:   &tunnel,
			TunnelClient: &connector.TunnelClient{
				ClientSelection: connector.ClientSelection{
					ExecutablePath:   "path",
					ExecutableSHA256: "sha",
					Version:          "version",
					Protocol:         "protocol",
				},
				VerifiedAt: "client verified",
			},
			Credential: connector.CredentialStored,
			ChatGPTApp: &connector.AppSelection{
				Name:                "app",
				TunnelID:            "app tunnel",
				ConnectorGeneration: 6,
			},
			Runtime: &connector.Runtime{
				RuntimeObservation: connector.RuntimeObservation{
					State:              connector.RuntimeReady,
					RuntimeGeneration:  "runtime",
					ComputerGeneration: 7,
					BuildID:            "runtime build",
				},
				ConnectorGeneration: 8,
				ObservedAt:          "observed",
			},
			Confirmation: &connector.Confirmation{
				TunnelID:            "confirmed tunnel",
				ConnectorGeneration: 9,
				ConfirmedAt:         "confirmed",
			},
		},
		Connect: connector.Readiness{
			Visited:        true,
			Skipped:        true,
			Configured:     true,
			Reachable:      snapshot.Reachable,
			NeedsAction:    &action,
			Unavailable:    &reason,
			OutcomeUnknown: true,
			Recovery:       "recovery",
		},
	}
	if got := saved.value(); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}
