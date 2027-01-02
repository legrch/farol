package publication

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

func TestOnlyOmittedFactsNeedNoSourceOwner(t *testing.T) {
	facts := &publication.Facts{Snapshot: []byte("{}")}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := New(nil, "").FindPublication(t.Context(), capabilityport.FindPublicationParams{
		Facts: facts,
		Grant: publication.Grant{},
	}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("accepted facts without an owner", err)
	}
	// Omitted facts need no owner and no live call.
	if out, err := New(nil, "").FindPublication(canceled, capabilityport.FindPublicationParams{
		Facts: nil,
		Grant: publication.Grant{},
	}); err != nil || out != nil {
		t.Fatal("omitted facts needed an owner", out, err)
	}
}
