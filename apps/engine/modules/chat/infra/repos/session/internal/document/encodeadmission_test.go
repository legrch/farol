//go:build darwin || linux

package document

import (
	"testing"

	"github.com/legrch/farol/tests/support/retained"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestAdmissionReadsOnlyPositiveSourceEpochs(t *testing.T) {
	admission := session.Admission{
		Binding:     binding,
		SourceEpoch: 2,
		Request:     asked,
	}
	raw := must(EncodeAdmission(admission))(t)
	if got, err := DecodeAdmission(retained.Parsed(t, string(raw))); err != nil || got != admission {
		t.Fatal(got, err)
	}
	admission.SourceEpoch = 0
	raw = must(EncodeAdmission(admission))(t)
	if _, err := DecodeAdmission(retained.Parsed(t, string(raw))); err != Code("CONTEXT_ADMISSION_CORRUPT") {
		t.Fatal(err)
	}
}
