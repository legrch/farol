package document

import (
	"strings"
	"testing"
)

func read(t *testing.T, shape check, text string) (string, bool) {
	t.Helper()
	value, err := Decode([]byte(text))
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	out, _, ok := shape(value, true)
	return string(Compact(out)), ok
}

func TestStrictKeepsItsOwnOrderAndRefusesAnUnknownKey(t *testing.T) {
	shape := strict(nil,
		field{"a", positive()},
		field{"b", optional(boolean())},
		field{"c", otherwise(null, nullable(oneOf("x")))},
		field{"d", anything},
	)
	for _, row := range []struct {
		read string
		want string
		ok   bool
	}{
		{`{"c":"x","a":1}`, `{"a":1,"c":"x"}`, true},
		{`{"a":2,"b":false,"d":{"z":1}}`, `{"a":2,"b":false,"c":null,"d":{"z":1}}`, true},
		{`{"a":1,"c":null}`, `{"a":1,"c":null}`, true},
		{`{"a":1,"e":1}`, "", false},
		{`{"a":1,"__proto__":{}}`, "", false},
		{`{"a":1,"b":null}`, "", false},
		{`{"a":1,"c":"y"}`, "", false},
		{`{}`, "", false},
		{`[]`, "", false},
	} {
		got, ok := read(t, shape, row.read)
		if ok != row.ok || ok && got != row.want {
			t.Errorf("%s: %s %v", row.read, got, ok)
		}
	}
}

func TestTextAndNumberBounds(t *testing.T) {
	for _, row := range []struct {
		shape check
		read  string
		ok    bool
	}{
		{sized(1, 2), `"😀😀"`, true},
		{sized(1, 2), `"abc"`, false},
		{sized(1, 1), `"\ud800"`, true},
		{trimmed(1, 1), "\"\u00a0\ufeff x \u3000\"", true},
		{trimmed(1, 1), `" \n "`, false},
		// U+0085 is not space to String.prototype.trim.
		{trimmed(1, 1), "\"\u0085x\"", false},
		{positive(), `9007199254740991`, true},
		{positive(), `9007199254740992`, false},
		{positive(), `1.5`, false},
		{positive(), `0`, false},
		{exactly(1.0), `1.0`, true},
		{exactly(1.0), `"1"`, false},
		{array(1, positive()), `[1,2]`, false},
		{array(2, positive()), `[1,"2"]`, false},
		{either(positive(), boolean()), `true`, true},
		{either(positive(), boolean()), `"x"`, false},
	} {
		if _, ok := read(t, row.shape, row.read); ok != row.ok {
			t.Errorf("%s: %v", row.read, ok)
		}
	}
	if Units("😀a") != 3 || length("😀a") != 2 || Units(strings.Repeat("a", 3)) != 3 {
		t.Fatal("code points and code units")
	}
}
