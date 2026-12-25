package selection

import (
	"encoding/json"
	"testing"
)

func TestDecodeTakesOneValueAndKeepsNumbers(t *testing.T) {
	value, ok := decode([]byte(` {"a":1e999} `))
	if object, _ := value.(map[string]any); !ok || object["a"] != json.Number("1e999") {
		t.Fatalf("%v %t", value, ok)
	}
	for _, data := range []string{"", "{", "{}{}", "{} x", "NaN", `{"a":01}`} {
		if _, ok := decode([]byte(data)); ok {
			t.Fatalf("%q decoded", data)
		}
	}
}

func TestWhole(t *testing.T) {
	for text, want := range map[string]int64{"0": 0, "-3": -3, "10": 10, "10.0": 10, "1e1": 10, "9007199254740991": 9007199254740991} {
		if got, ok := whole(json.Number(text)); !ok || got != want {
			t.Fatalf("%s: %d %t", text, got, ok)
		}
	}
	for _, value := range []any{json.Number("1.5"), json.Number("9007199254740992"), json.Number("1e999"), "10", nil, true} {
		if _, ok := whole(value); ok {
			t.Fatalf("%v is whole", value)
		}
	}
}

func TestExactlyAndUnits(t *testing.T) {
	object := map[string]any{"a": nil}
	if !exactly(object, []string{"a"}) || exactly(object, []string{"b"}) || exactly(object, nil) || exactly(object, []string{"a", "b"}) {
		t.Fatal("keys are not exact")
	}
	if units("a\u00e9\U0001F600") != 4 {
		t.Fatal("not UTF-16 units")
	}
}
