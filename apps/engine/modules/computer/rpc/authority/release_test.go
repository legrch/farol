package authority

import "testing"

func TestAReleaseNamesItsHoldAndItsConnection(t *testing.T) {
	r := &recorder{}
	answers(t, call(t, t.Context(), served(t, r), releaseName, "one", `{"id":"hold"}`), `{"status":"done"}`)
	if len(r.released) != 1 || r.released[0].ID != "hold" || r.released[0].Connection.Done() != t.Context().Done() || r.reads != 0 {
		t.Fatalf("%+v", r)
	}
}
