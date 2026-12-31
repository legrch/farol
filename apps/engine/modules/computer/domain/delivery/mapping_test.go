package delivery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestJournalIdentity(t *testing.T) {
	pending := settings.Pending{OperationID: "edit", ProfileID: "profile", WorkspaceID: "workspace", RelativePath: "file", ComputerGeneration: 3, BeforeSHA256: "digest", SubmittedAt: "time"}
	snapshot := Loaded(settings.Slot{Revision: 9, Pending: &pending})
	if got, ok := Stored(snapshot.Pending); !ok || got == nil || *got != pending || snapshot.Revision != 9 {
		t.Fatal(snapshot, got)
	}
	snapshot.Pending.Backend = "other"
	if _, ok := Stored(snapshot.Pending); ok {
		t.Fatal("accepted another journal")
	}
	if got, ok := Stored(nil); !ok || got != nil {
		t.Fatal(got, ok)
	}
}
