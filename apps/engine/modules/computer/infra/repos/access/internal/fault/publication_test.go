package fault

import (
	"errors"
	"testing"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestPublicationRefusalKindStaysARefusal(t *testing.T) {
	err := &PublicationRefusal{cause: errors.New("unclassified native cause")}
	if got := kernel.Of(err); got != kernel.Refused {
		t.Fatalf("publication refusal classified %v, want Refused", got)
	}
	if got := (*PublicationRefusal)(nil).Kind(); got != kernel.Unknown {
		t.Fatalf("nil publication refusal classified %v, want Unknown", got)
	}
}
