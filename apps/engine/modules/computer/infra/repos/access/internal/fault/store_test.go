package fault

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestStoreWrappersAreClassifiedRefusals(t *testing.T) {
	cause := errors.New("unclassified native cause")
	for name, err := range map[string]error{
		"store":        &storeFailure{cause: cause},
		"store refuse": Refuse(cause),
	} {
		if got := failure.Of(fmt.Errorf("wrapped: %w", err)); got != failure.Refused {
			t.Fatalf("%s classified %v, want Refused", name, got)
		}
	}
	for name, got := range map[string]failure.Kind{
		"store": (*storeFailure)(nil).Kind(),
	} {
		if got != failure.Unknown {
			t.Fatalf("nil %s classified %v, want Unknown", name, got)
		}
	}
}
