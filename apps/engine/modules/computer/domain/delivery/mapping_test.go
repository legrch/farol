package delivery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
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

func TestThePendingEditIsReadFromTheDocument(t *testing.T) {
	saved := document.New().With("computer", document.New())
	for _, none := range []*document.Object{nil, saved} {
		if held, found := PendingOf(none); found || held != (Pending{}) {
			t.Fatal(held)
		}
	}
	held, found := PendingOf(saved.With("computer.pendingEdit", document.New().With("backend", "go").With("operationId", "o").
		With("computerGeneration", 2.0)))
	if !found || held != (Pending{Backend: "go", OperationID: "o", ComputerGeneration: 2}) {
		t.Fatal(held)
	}
}
