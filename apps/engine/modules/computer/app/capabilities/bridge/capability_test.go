package bridge

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestUnsentKeepsTheRefusalCodeWithoutAnUnknownOutcome(t *testing.T) {
	for _, code := range []string{"", codeBusy, codeRefused} {
		failure, ok := unsent(code).(*domain.OpenError)
		if !ok || *failure != (domain.OpenError{Code: code}) {
			t.Fatalf("unsent(%q) = %+v", code, failure)
		}
	}
}
