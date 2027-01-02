package probe

import (
	"encoding/json"
	"testing"
)

func value(t *testing.T, text string) any {
	t.Helper()
	var out any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestShaped(t *testing.T) {
	for _, tc := range []struct {
		schema string
		shape  string
		want   bool
	}{
		{`{"type":"string"}`, "string", true}, {`{"type":["null","string"]}`, "string|null", true},
		{`{"type":["string"]}`, "string|null", false}, {`{"type":["string","null","integer"]}`, "string|null", false},
		{`{"$ref":"#/definitions/A"}`, "ref:A", true}, {`{"allOf":[{"$ref":"#/definitions/A"}]}`, "ref:A", true},
		{`{"$ref":"#/definitions/B"}`, "ref:A", false},
		{`{"anyOf":[{"$ref":"#/definitions/A"},{"type":"null"}]}`, "nullable-ref:A", true},
		{`{"anyOf":[{"$ref":"#/definitions/A"}]}`, "nullable-ref:A", false},
		{`{"type":"array","items":{"$ref":"#/definitions/A"}}`, "array:A", true},
		{`{"items":{"$ref":"#/definitions/A"}}`, "array:A", false}, {`null`, "string", false},
	} {
		if shaped(value(t, tc.schema), tc.shape) != tc.want {
			t.Error(tc.schema, tc.shape)
		}
	}
}

func TestAdmits(t *testing.T) {
	union := value(t, `{"oneOf":[{"type":"string","enum":["a"]},{"type":"string","enum":["b"]},{"enum":["c"]}]}`)
	if !admits(union, "a", "b") || admits(union, "a", "c") || admits(nil, "a") || !admits(value(t, `{"type":"string","enum":["a"]}`), "a") {
		t.Error("admits")
	}
}

func TestChildTellsNothingFromNull(t *testing.T) {
	object := value(t, `{"a":{"b":null}}`)
	if !present(child(object, "a", "b")) || present(child(object, "a", "c")) || present(child(object, "a", "b", "c")) {
		t.Error("child")
	}
	for reference, want := range map[any]string{
		"#/definitions/A_1": "A_1",
		"#/definitions/a-b": "",
		"other":             "",
		3:                   "",
		nil:                 "",
	} {
		if got := referred(reference); got != want {
			t.Error(reference, got)
		}
	}
}

func TestOfTypeAsksTheNamedVariant(t *testing.T) {
	variants := value(t, `[{"properties":{"type":{"enum":["a"]}},"required":["x"]},{"properties":{"type":{"enum":["b"]}}}]`)
	holds := func(variant any) bool { return required(variant, "x") }
	if !ofType(variants, "a", holds) || ofType(variants, "b", holds) || ofType(variants, "c", holds) {
		t.Error("ofType")
	}
}
