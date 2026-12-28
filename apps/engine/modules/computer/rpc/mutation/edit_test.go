package mutation

import (
	"testing"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Edit asks the check of the slot once and its owner once.
func TestEditAsksItsOwnerOnce(t *testing.T) {
	r, name := route(t), "computer.workspace.edit"
	out, err := r.call(t, t.Context(), name, operationOf(name), encoded(t, bodies()[name]))
	if err != nil || out.Status != "refused" || r.built != 1 || r.checked != 1 || editing.Response != "ComputerConnectorMutationResponse" {
		t.Fatal(out, err)
	}
}

func TestEditRefusesWhatItDidByHand(t *testing.T) {
	for _, edits := range []int{0, maximumEdits + 1} {
		in := &computerv1.ConnectorEdit{Edits: make([]*computerv1.TextEdit, edits)}
		if out, err := (&Server{}).Edit(t.Context(), in); out != nil || err != errRequest {
			t.Fatal(edits, out, err)
		}
	}
}
