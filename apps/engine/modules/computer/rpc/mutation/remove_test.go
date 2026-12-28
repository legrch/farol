package mutation

import "testing"

// Remove asks the check of the slot once and its owner once.
func TestRemoveAsksItsOwnerOnce(t *testing.T) {
	r, name := route(t), "computer.workspace.remove"
	out, err := r.call(t, t.Context(), name, operationOf(name), encoded(t, bodies()[name]))
	if err != nil || out.Status != "refused" || r.built != 1 || r.checked != 1 || removing.Response != "ComputerConnectorMutationResponse" {
		t.Fatal(out, err)
	}
}
