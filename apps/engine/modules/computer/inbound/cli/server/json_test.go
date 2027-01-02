package server

import (
	"encoding/json"
	"testing"
)

func TestStringsKeepWhatJavaScriptKeeps(t *testing.T) {
	for in, out := range map[string]string{
		`"plain"`:                    `"plain"`,
		`""`:                         `""`,
		`"\u0041\/\"\\"`:             `"A/\"\\"`,
		`"\b\f\n\r\t\u0001\u007f"`:   "\"\\b\\f\\n\\r\\t\\u0001\x7f\"",
		`"<>&\u2028é"`:               "\"<>&\u2028é\"",
		`"\ud83d\ude00"`:             `"😀"`,
		`"\ud83d"`:                   `"\ud83d"`,
		`"\uDE00x"`:                  `"\ude00x"`,
		`"\ud83dA"`:                  `"\ud83dA"`,
		`"\ud83d\ud83d\ude00\udfff"`: `"\ud83d😀\udfff"`,
	} {
		value, ok := text(json.RawMessage(in))
		if got := string(quote(nil, value)); !ok || got != out {
			t.Errorf("%s: %s, not %s", in, got, out)
		}
	}
	if _, ok := text(json.RawMessage(`5`)); ok {
		t.Error("a number is a string")
	}
	if got := string(quote(nil, "a\xffb")); got != "\"a\ufffdb\"" {
		t.Error(got)
	}
}

func TestIdentitiesAreStringsAndSafeIntegers(t *testing.T) {
	for in, out := range map[string]string{
		"1":                "1",
		"-0":               "0",
		"1.0":              "1",
		"1e3":              "1000",
		"9007199254740991": "9007199254740991",
		"-7":               "-7",
		`"1"`:              `"1"`,
		`"\u0031"`:         `"1"`,
	} {
		if got, ok := identity(json.RawMessage(in)); !ok || got != out {
			t.Error(in, got, ok)
		}
	}
	for _, in := range []string{"1.5", "9007199254740992", "1e999", "null", "true", "[]", "{}", ""} {
		if got, ok := identity(json.RawMessage(in)); ok {
			t.Error(in, got)
		}
	}
}

func TestMembersTakesTheLastOfEqualNames(t *testing.T) {
	read, ok := members(json.RawMessage(`{"a":1,"a":2}`))
	if !ok || string(read["a"]) != "2" {
		t.Fatal(read)
	}
	for _, in := range []string{"null", "[]", `"a"`, ""} {
		if _, ok := members(json.RawMessage(in)); ok {
			t.Error(in)
		}
	}
}
