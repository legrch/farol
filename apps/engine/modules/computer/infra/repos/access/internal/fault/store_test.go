package fault

import (
	"errors"
	"fmt"
	"testing"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestStoreWrappersAreClassifiedRefusals(t *testing.T) {
	cause := errors.New("unclassified native cause")
	for name, err := range map[string]error{
		"store":        &storeFailure{cause: cause},
		"store refuse": Refuse(cause),
	} {
		if got := kernel.Of(fmt.Errorf("wrapped: %w", err)); got != kernel.Refused {
			t.Fatalf("%s classified %v, want Refused", name, got)
		}
	}
	for name, got := range map[string]kernel.Kind{
		"store": (*storeFailure)(nil).Kind(),
	} {
		if got != kernel.Unknown {
			t.Fatalf("nil %s classified %v, want Unknown", name, got)
		}
	}
}
