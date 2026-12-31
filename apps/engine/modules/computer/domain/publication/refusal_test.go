package publication

import (
	"errors"
	"testing"
)

// Both types keep the cause's text and identity, and the unknown outcome is one
// value.
func TestRefusalAndUncertainKeepTheirCause(t *testing.T) {
	cause := errors.New("cause")
	for _, err := range []error{&Refusal{Cause: cause}, &Uncertain{Cause: cause}} {
		if err.Error() != "cause" || !errors.Is(err, cause) {
			t.Fatal(err)
		}
	}
	if Unknown() != Unknown() || Unknown().Error() != "COMPUTER_PUBLICATION_UNKNOWN" {
		t.Fatal(Unknown())
	}
}
