package codec

import (
	"encoding/json"
	"testing"
)

func TestPaired(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"no string", `null`, true},
		{"plain", `"text"`, true},
		{"other escape", `"\n\"\\"`, true},
		{"character", `"\u0041"`, true},
		{"below the halves", `"\ud7ff"`, true},
		{"above the halves", `"\ue000"`, true},
		{"pair", `"\ud83d\ude00"`, true},
		{"pair in capitals", `"\uD83D\uDE00"`, true},
		{"lowest pair", `"\ud800\udc00"`, true},
		{"highest pair", `"\udbff\udfff"`, true},
		{"escaped backslash before u", `"\\ud800"`, true},
		{"high alone", `"\ud800"`, false},
		{"low alone", `"\udc00"`, false},
		{"last low alone", `"\udfff"`, false},
		{"high then text", `"\ud800abcdef"`, false},
		{"high then other escape", `"\ud800\n0000"`, false},
		{"high then character", `"\ud800\u0041"`, false},
		{"high then high", `"\ud800\ud800"`, false},
		{"reversed", `"\udc00\ud800"`, false},
		{"in a key", `{"\ud800":1}`, false},
		{"in a later string", `["a","\udc00"]`, false},
		{"after a quote in a string", `"\"\ud800"`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !json.Valid([]byte(c.in)) {
				t.Fatalf("case is not JSON: %s", c.in)
			}
			if got := Paired([]byte(c.in)); got != c.want {
				t.Fatalf("Paired(%s) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}
