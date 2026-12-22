package lease

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestNewRefusesAnInvalidRequest(t *testing.T) {
	directory := t.TempDir()
	for name, c := range map[string][3]string{
		"a relative directory": {"farol-state", "build", "admission"},
		"no generation":        {directory, "", "admission"},
		"a long generation":    {directory, strings.Repeat("a", 201), "admission"},
		// 101 characters that are 202 units, which is what JavaScript counts.
		"a long generation in units": {directory, strings.Repeat("\U0001f600", 101), "admission"},
		"not text":                   {directory, "\xff", "admission"},
		"a line separator":           {directory, "a\u2028", "admission"},
		"another role":               {directory, "build", "owner"},
	} {
		if l, err := New(c[0], c[1], c[2]); l != nil || !errors.Is(err, ErrInvalid) {
			t.Error(name, err)
		}
	}
	for _, generation := range []string{"a", strings.Repeat("a", 200), strings.Repeat("\U0001f600", 100)} {
		for _, role := range []string{"admission", "promotion"} {
			if _, err := New(directory, generation, role); err != nil {
				t.Error(err)
			}
		}
	}
}

// The text is JSON.stringify of the TypeScript record and a newline.
func TestTheRecord(t *testing.T) {
	l, err := New("/state", "<a> & \"b\" \\ \b\f\n\t\x01\x7f \u00e9", "promotion")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 9, 18, 19, 0, 0, 5_900_000, time.FixedZone("", 3*3600))
	text, err := l.describe(at)
	if err != nil {
		t.Fatal(err)
	}
	want := regexp.QuoteMeta(`{"schema":1,"generation":"<a> & \"b\" \\ \b\f\n\t\u0001`+"\x7f \u00e9"+`","role":"promotion","pid":`) +
		`[1-9][0-9]*,"nonce":"[0-9a-f]{32}","acquiredAt":"2026-09-18T16:00:00\.005Z"\}` + "\n"
	if !regexp.MustCompile("^" + want + "$").Match(text) {
		t.Fatalf("%q", text)
	}
	again, err := l.describe(at)
	if err != nil || string(again) == string(text) {
		t.Fatal("the nonce repeats", err)
	}
}
