//go:build darwin || linux

package session

import "testing"

func TestDecodeRetirementKeepsTheCursorWithItsEpoch(t *testing.T) {
	r := Retirement{
		OperationID:  "detach",
		Binding:      binding,
		Epoch:        7,
		SourceCursor: "cursor-7",
	}
	value := parsed(t, string(must(EncodeRetirement(r))(t)))
	if got, err := DecodeRetirement(value, binding); err != nil || got != r {
		t.Fatal(got, err)
	}
	if _, err := DecodeRetirement(value, otherBinding("other")); err != retirementMismatch {
		t.Fatal(err)
	}
	r.Epoch = 0
	invalid := must(body(retirementCode, retirementKind, "retirement", retirementValue(r)))(t)
	if _, err := DecodeRetirement(parsed(t, string(invalid)), binding); err != Code("CONTEXT_RETIREMENT_CORRUPT") {
		t.Fatal(err)
	}
}
