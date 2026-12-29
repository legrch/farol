package selftest

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"testing"
)

func TestWriteChildNamesEachVersionsFixtureWrite(t *testing.T) {
	const parentV2 = "00000000-0000-4000-8000-000000000021"
	fileOwner := mutation.Identity{Scope: mutation.ScopeOwnerSettings, OperationID: parentV2, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	for version, suffix := range map[uint8]string{1: "-st1-write", 2: "-st2-write", 3: "-st3-write", 4: "-st4-write"} {
		child := WriteChild(mutation.SelfTestBinding{Identity: fileOwner, WorkspaceID: "work", Version: version})
		if child.OperationID != parentV2+suffix || child.Scope != mutation.ScopeConnector || child.OwnerID != fileOwner.OwnerID || child.ProfileID != fileOwner.ProfileID || child.ComputerID != fileOwner.ComputerID {
			t.Fatal(version, child)
		}
	}
}
