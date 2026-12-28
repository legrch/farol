package mutation

import "testing"

// Read asks the check of the slot once and its owner once.
func TestReadAsksItsOwnerOnce(t *testing.T) {
	r, name := route(t), "computer.workspace.mutation.read"
	out, err := r.call(t, t.Context(), name, operationOf(name), encoded(t, bodies()[name]))
	if err != nil || out.Status != "refused" || r.built != 1 || r.checked != 1 || reading.Response != "ComputerConnectorMutationResponse" {
		t.Fatal(out, err)
	}
}
