package access

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestSessionStatusReadsTheCurrentStore(t *testing.T) {
	calls := 0
	held := Root{Store: func() Held { calls++; return currentStore{} }}
	for i := 1; i <= 2; i++ {
		gen, approval, err := held.SessionStatus(t.Context())
		if gen != 5 || !approval || err != nil || calls != i {
			t.Fatal(gen, approval, err, calls)
		}
	}
}

type currentStore struct {
	Held
}

func (currentStore) Status(context.Context) (Status, error) {
	return Status{
		Generation:      5,
		ApprovalPresent: true,
	}, nil
}

func TestRootReadsCurrentResources(t *testing.T) {
	var n int
	r := Root{
		Clock:     func() clock.Clock { n++; return nil },
		Native:    func() clientport.Files { n++; return nil },
		Approvals: func() peerport.IntentClock { n++; return nil },
		Identity:  func() authority.PublicationIdentity { n++; return authority.PublicationIdentity{} },
		Claim:     func(string) error { n++; return nil },
	}
	if r.CurrentClock() != nil || r.NativeFolders() != nil || r.HasNative() || r.IntentClock() != nil || r.PublicationIdentity() != (authority.PublicationIdentity{}) || r.Consume("id") != nil || r.Files() != nil || n != 7 {
		t.Fatal(n)
	}
}
