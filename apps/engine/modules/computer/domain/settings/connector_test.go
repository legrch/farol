package settings

import (
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
