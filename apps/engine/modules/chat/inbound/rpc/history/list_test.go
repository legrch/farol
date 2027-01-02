package history

import "testing"

func TestListRejectsEffectsAndRequestSelectedAuthority(t *testing.T) {
	for _, tc := range []struct {
		name      string
		body      string
		operation string
	}{
		{"effect", `{"offset":0}`, "effect"},
		{"offset above the bound", `{"offset":1025}`, ""},
		{"negative offset", `{"offset":-1}`, ""},
		{"extra authority field", `{"offset":0,"ownerId":"other"}`, ""},
		{"duplicate key", `{"offset":0,"offset":1}`, ""},
		{"trailing value", `{"offset":0} {"offset":1}`, ""},
		{"empty body", ``, ""},
		{"missing offset", `{}`, ""},
		{"not an object", `[]`, ""},
	} {
		s := &transcript{}
		out := call(t, s, "list", tc.body, tc.operation)
		if out.Status != "refused" || out.Code != "invalid_ingress_request" || len(out.Data) != 0 || s.calls != 0 {
			t.Fatal("invalid request reached history", tc.name, out, s.calls)
		}
	}
}

func TestListEmptyPageIsExact(t *testing.T) {
	s := &transcript{}
	out := call(t, s, "list", `{"offset":0}`, "")
	if out.Status != "ok" || out.Code != "" || string(out.Data) != `{"offset":0,"total":0,"entries":[]}` || s.calls != 1 || s.offset != 0 {
		t.Fatal("empty history not exact", out, s.calls)
	}
}
