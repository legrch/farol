package codec

import (
	"math"
	"reflect"
	"slices"
	"testing"
)

// The expectations are what Node's Buffer.toString("utf8") gives.
func TestDecodesUTF8AsNodeDoes(t *testing.T) {
	const bad = "\ufffd"
	for input, want := range map[string]string{
		"plain \u00e9 \U0001f600 \ufffd": "plain \u00e9 \U0001f600 \ufffd",
		"a\xffb":                         "a" + bad + "b",
		"\xe2\x80b":                      bad + "b",
		"\xf0\x9f\x98":                   bad,
		"\xed\xa0\x80":                   bad + bad + bad,
		"\xc0\xaf":                       bad + bad,
		"\xe0\x80\x80":                   bad + bad + bad,
		"\xf0\x80\x80":                   bad + bad + bad,
		"\xf4\x90\x80\x80":               bad + bad + bad + bad,
		"\xf4\x8f\xbf":                   bad,
		"\xc2\xc2\x80":                   bad + "\u0080",
		"\x80\x80":                       bad + bad,
	} {
		if got := string(decode([]byte(input))); got != want {
			t.Errorf("%q: %q, want %q", input, got, want)
		}
	}
}

func TestParsesAsJSONParseDoes(t *testing.T) {
	got, ok := Parse([]byte(" {\"a\": [1.0, -0, 1e2, true, false, null, {}, []], \"b\": 1, \"b\": \"last\"," +
		` "\u0063": "\"\\\/\b\f\n\r\t\u0041\ud83d\ude00", "d": "\ud800|\udc00|\ud800\u0041|\ud800\ud800\udc00"}` + "\r\n"))
	// A repeated name keeps the place of its first and the value of its last.
	want := Object{
		{"a", []any{1.0, math.Copysign(0, -1), 100.0, true, false, nil, Object{}, []any{}}},
		{"b", "last"},
		{"c", "\"\\/\b\f\n\r\tA\U0001f600"},
		// A lone half stays, in three bytes; a whole pair is one character.
		{"d", "\xed\xa0\x80|\xed\xb0\x80|\xed\xa0\x80A|\xed\xa0\x80\U00010000"},
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %#v", ok, got)
	}
	for _, refused := range []string{
		"", " ", "\xef\xbb\xbf{}", "{} {}", "{\"a\":1,}", "[01]", "\u00a0{}", "{}\x00", "\"a\tb\"", "[+1]", "NaN", "\"\\x\"",
		"\"\\u12\"",
	} {
		if value, ok := Parse([]byte(refused)); ok {
			t.Errorf("%q accepted as %#v", refused, value)
		}
	}
}

// Names that are array indexes come first, in numeric order.
func TestParseOrdersNamesAsJavaScriptDoes(t *testing.T) {
	got, ok := Parse([]byte(`{"b":0,"10":1,"a":2,"2":3,"01":4,"4294967295":5,"4294967294":6,"0":7,"-1":8}`))
	object, _ := got.(Object)
	var names []string
	for _, member := range object {
		names = append(names, member.Name)
	}
	want := []string{"0", "2", "10", "4294967294", "b", "a", "01", "4294967295", "-1"}
	if !ok || !slices.Equal(names, want) {
		t.Fatal(ok, names)
	}
}

// A number out of range is what it is in JavaScript, and minus zero keeps its
// sign.
func TestParseReadsNumbersOutOfRange(t *testing.T) {
	for input, want := range map[string]float64{
		"1e999":   math.Inf(1),
		"-1e999":  math.Inf(-1),
		"1e-999":  0,
		"-1e-999": math.Copysign(0, -1),
		"-0":      math.Copysign(0, -1),
		"0":       0,
	} {
		got, ok := Parse([]byte(input))
		n, number := got.(float64)
		if !ok || !number || n != want || math.Signbit(n) != math.Signbit(want) {
			t.Errorf("%s: %v %v", input, got, ok)
		}
	}
}

func TestIndexIsAWholeNumberBelowTheLongestLength(t *testing.T) {
	for name, want := range map[string]bool{
		"0":          true,
		"4294967294": true,
		"4294967295": false,
		"01":         false,
		"-1":         false,
		"1.0":        false,
		"":           false,
	} {
		if _, got := Index(name); got != want {
			t.Errorf("Index(%q) = %v", name, got)
		}
	}
}

func TestAppendSurrogateKeepsHalfAPair(t *testing.T) {
	if got := string(AppendSurrogate([]byte("a"), 0xD800)); got != "a\xed\xa0\x80" {
		t.Fatalf("%q", got)
	}
}
