package delivery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestThePendingEditIsReadFromTheDocument(t *testing.T) {
	saved := document.New().With("computer", document.New())
	for _, none := range []*document.Object{nil, saved} {
		if held, found := PendingOf(none); found || held != (Pending{}) {
			t.Fatal(held)
		}
	}
	held, found := PendingOf(saved.With("computer.pendingEdit", document.New().With("backend", "go").With("operationId", "o").
		With("computerGeneration", 2.0)))
	if !found || held != (Pending{
		Backend:            "go",
		OperationID:        "o",
		ComputerGeneration: 2,
	}) {
		t.Fatal(held)
	}
}
