package fault

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestPublicationRefusalKindStaysARefusal(t *testing.T) {
	err := &PublicationRefusal{cause: errors.New("unclassified native cause")}
	if got := failure.Of(err); got != failure.Refused {
		t.Fatalf("publication refusal classified %v, want Refused", got)
	}
	if got := (*PublicationRefusal)(nil).Kind(); got != failure.Unknown {
		t.Fatalf("nil publication refusal classified %v, want Unknown", got)
	}
}
