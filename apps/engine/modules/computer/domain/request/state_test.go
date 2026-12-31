package request

import (
	"encoding/json"
	"testing"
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
