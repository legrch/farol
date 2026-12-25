package check

import (
	"strings"
	"testing"
)

func TestFitsCountsCodePoints(t *testing.T) {
	for _, one := range []string{"a", "я", "\u2028", "😀"} {
		if !Fits(strings.Repeat(one, 4), 4, 4) || Fits(strings.Repeat(one, 5), 0, 4) || Fits(strings.Repeat(one, 3), 4, 9) {
			t.Errorf("%q is not counted as one", one)
		}
	}
	if !Fits("", 0, 0) || Fits("", 1, 1) {
		t.Error("the empty text is counted wrongly")
	}
}

func TestReadable(t *testing.T) {
	for text, want := range map[string]bool{
		`{"a":"\ud83d\ude00 я \\ud83d"}`: true,
		`{"a":"\ud83d"}`:                 false,
		`{"a":"\ude00"}`:                 false,
		`{"a":"\ud83d\u0061"}`:           false,
		`{"\ud83d":1}`:                   false,
		"{\"a\":\"\xff\"}":               false,
		"{\"a\":\"\xed\xa0\x80\"}":       false,
	} {
		if got := Readable([]byte(text)); got != want {
			t.Errorf("%q: readable = %t", text, got)
		}
	}
}

func TestRepeatedKey(t *testing.T) {
	for text, want := range map[string]bool{
		`{"a":[{"b":1},{"b":2}],"b":{"a":1}}`:    false,
		`{"a":"a","b":["b","b","a"],"c":"a"}`:    false,
		`{"a":{},"b":[],"c":[[{}]],"d":{"d":1}}`: false,
		`{"a":[[{"b":1,"b":1}]]}`:                true,
		`{"a":{"b":{}},"a":1}`:                   true,
		`{"a":[],"b":1,"a":[]}`:                  true,
		`{"a":{"b":1`:                            true,
		`{"":1,"":2}`:                            true,
	} {
		if got := RepeatedKey([]byte(text)); got != want {
			t.Errorf("%s: repeated = %v", text, got)
		}
	}
}
