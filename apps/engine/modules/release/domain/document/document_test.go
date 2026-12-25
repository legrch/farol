package document

import (
	"encoding/json"
	"testing"
)

func TestDecodeTakesOneValueAndKeepsNumbers(t *testing.T) {
	value, ok := Decode([]byte(` {"a":1e999} `))
	if object, _ := value.(map[string]any); !ok || object["a"] != json.Number("1e999") {
		t.Fatalf("%v %t", value, ok)
	}
	for _, data := range []string{"", "{", "{}{}", "{} x", "NaN", `{"a":01}`} {
		if _, ok := Decode([]byte(data)); ok {
			t.Fatalf("%q decoded", data)
		}
	}
}

func TestWhole(t *testing.T) {
	for text, want := range map[string]int64{"0": 0, "-3": -3, "10": 10, "10.0": 10, "1e1": 10, "9007199254740991": 9007199254740991} {
		if got, ok := Whole(json.Number(text)); !ok || got != want {
			t.Fatalf("%s: %d %t", text, got, ok)
		}
	}
	for _, value := range []any{json.Number("1.5"), json.Number("9007199254740992"), json.Number("1e999"), "10", nil, true} {
		if _, ok := Whole(value); ok {
			t.Fatalf("%v is whole", value)
		}
	}
}

func TestExactlyAndUnits(t *testing.T) {
	object := map[string]any{"a": nil}
	if !Exactly(object, []string{"a"}) || Exactly(object, []string{"b"}) || Exactly(object, nil) || Exactly(object, []string{"a", "b"}) {
		t.Fatal("keys are not exact")
	}
	if Units("a\u00e9\U0001F600") != 4 {
		t.Fatal("not UTF-16 units")
	}
}
