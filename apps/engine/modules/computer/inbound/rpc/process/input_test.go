package process

import "testing"

func TestInputRequiresDistinctOperation(t *testing.T) {
	r := route(t)
	const name = "computer.process.input"
	out, err := r.call(t, t.Context(), name, "original", encoded(t, bodies()[name]))
	if err != nil || out.Status != "refused" || r.checked != 0 || r.built != 0 {
		t.Fatal(out, err)
	}
}
