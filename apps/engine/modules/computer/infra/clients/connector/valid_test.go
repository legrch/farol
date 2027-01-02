package connector

import "testing"

// A form of the wire is judged with its required and its unknown members.
func TestShapes(t *testing.T) {
	const request = `{"requestId":"00000000-0000-4000-8000-000000000001","workspaceId":"w","relativePath":"a.ts"}`
	for _, test := range []struct {
		name string
		raw  string
		want bool
	}{
		{"id", `"a"`, true}, {"id", `""`, false}, {"id", `1`, false}, {"NoSuchForm", `{}`, false}, {"id", `{`, false},
		{"TaskHandoffResultRequest", `{}`, false}, {"TaskHandoffResultRequest", request, false},
	} {
		if got := (Shapes{}).Valid(test.name, []byte(test.raw)); got != test.want {
			t.Errorf("%s %s: %v", test.name, test.raw, got)
		}
	}
}
