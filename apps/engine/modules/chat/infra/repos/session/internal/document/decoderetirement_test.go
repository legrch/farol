//go:build darwin || linux

package document

import (
	"testing"

	"github.com/legrch/farol/tests/support/retained"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestDecodeRetirementKeepsTheCursorWithItsEpoch(t *testing.T) {
	r := session.Retirement{
		OperationID:  "detach",
		Binding:      binding,
		Epoch:        7,
		SourceCursor: "cursor-7",
	}
	value := retained.Parsed(t, string(must(EncodeRetirement(r))(t)))
	if got, err := DecodeRetirement(value, binding); err != nil || got != r {
		t.Fatal(got, err)
	}
	if _, err := DecodeRetirement(value, otherBinding("other")); err != retirementMismatch {
		t.Fatal(err)
	}
	r.Epoch = 0
	invalid := must(body(RetirementCode, retirementKind, "retirement", retirementValue(r)))(t)
	if _, err := DecodeRetirement(retained.Parsed(t, string(invalid)), binding); err != Code("CONTEXT_RETIREMENT_CORRUPT") {
		t.Fatal(err)
	}
}
