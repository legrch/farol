package root

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
)

func TestSessionStatusReadsTheCurrentStore(t *testing.T) {
	calls := 0
	held := Root{Store: func() accessrepo.Held { calls++; return currentStore{} }}
	for i := 1; i <= 2; i++ {
		gen, approval, err := held.SessionStatus(t.Context())
		if gen != 5 || !approval || err != nil || calls != i {
			t.Fatal(gen, approval, err, calls)
		}
	}
}

type currentStore struct{ accessrepo.Held }

func (currentStore) Status(context.Context) (accessrepo.Status, error) {
	return accessrepo.Status{Generation: 5, ApprovalPresent: true}, nil
}

func TestPeerAndClockKeepTheRootIdentity(t *testing.T) {
	id := authority.PublicationIdentity{ProfileID: "p", BackendGeneration: "g"}
	if got := (Root{Identity: func() authority.PublicationIdentity { return id }}).Peer(); got.ProfileId != "p" || got.BackendGeneration != "g" {
		t.Fatal(got)
	}
	if PublicationClock(nil) != (accessrepo.Clock{}) {
		t.Fatal("missing disk clock")
	}
	selected := &suppliedClock{}
	if PublicationClock(selected) != port.Clock(selected) {
		t.Fatal("the selected clock was not read")
	}
}

// suppliedClock has its own identity, unlike the disk clock.
type suppliedClock struct{ accessrepo.Clock }
