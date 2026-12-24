package workflow

import "testing"

func TestJSONOutputsAcceptExactlyOneDocument(t *testing.T) {
	for text, want := range map[string]bool{
		`{"a":1}`: true, " [1,2] \n": true, `"text"`: true, `null`: true,
		``: false, `{`: false, `{} {}`: false, `plain`: false,
	} {
		if got := (JSONOutputs{}).Document(text); got != want {
			t.Errorf("Document(%q) = %v", text, got)
		}
	}
}
