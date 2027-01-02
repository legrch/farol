package response

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func decoded(t *testing.T, text string) *document.Object {
	t.Helper()
	value, err := document.Decode([]byte(text))
	if err != nil {
		t.Fatal(text, err)
	}
	found, _ := value.(*document.Object)
	return found
}

// every takes any form: these tests are of what the wire's forms cannot say.
func every(string, any) bool { return true }

func call(t *testing.T, operation, body string) Call {
	return Call{
		ID:          "call",
		OperationID: operation,
		Body:        decoded(t, body),
		Binding:     decoded(t, `{"profileId":"p","connectorGeneration":"1"}`),
		Execution:   decoded(t, `{"ownerId":"o","taskId":"t"}`),
	}
}

func ok(t *testing.T, data string) Reply {
	return Reply{
		Status: "ok",
		Data:   decoded(t, data),
		Held:   true,
	}
}

// verdicts compares "status code" of each case.
func verdicts(t *testing.T, cases map[string]struct {
	got  Verdict
	want string
}) {
	t.Helper()
	for name, test := range cases {
		if got := strings.TrimSpace(test.got.Status + " " + test.got.Code); got != test.want {
			t.Errorf("%s: %s, want %s", name, got, test.want)
		}
	}
}

type cases = map[string]struct {
	got  Verdict
	want string
}

func TestCode(t *testing.T) {
	for text, want := range map[string]bool{
		"A":                      true,
		"a_1":                    true,
		"":                       false,
		"1a":                     false,
		"a b":                    false,
		"a\n":                    false,
		strings.Repeat("a", 128): true,
		strings.Repeat("a", 129): false,
	} {
		if Code(text) != want {
			t.Errorf("%q", text)
		}
	}
}

func TestEqual(t *testing.T) {
	a := decoded(t, `{"x":1,"y":{"z":[1,"a"]}}`)
	for text, want := range map[string]bool{
		`{"y":{"z":[1,"a"]},"x":1}`: true,
		`{"x":1}`:                   false,
		`{"x":1,"y":{"z":[1,"b"]}}`: false,
		`{"x":1,"y":null}`:          false,
	} {
		if b := decoded(t, text); equal(a, b) != want || equal(b, a) != want {
			t.Error(text)
		}
	}
	if !within(decoded(t, `{"x":1}`), a) || within(a, decoded(t, `{"x":1}`)) {
		t.Error("within")
	}
}
