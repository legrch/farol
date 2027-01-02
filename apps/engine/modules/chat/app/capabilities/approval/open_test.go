package approval

import (
	"context"
	"errors"
	"sync"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

type ownerClock struct{}

func (ownerClock) NowMillis() uint64 { return 1 }

func TestOwnersOpenOneServicePerConversation(t *testing.T) {
	ctx := context.Background()
	owners := Owners{Gate: func() owner.Gate { return &sync.Mutex{} }}
	scope := account.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
	}
	first, err := owners.Open(capabilityport.OpenParams{
		Scope: scope,
		Clock: ownerClock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := owners.Open(capabilityport.OpenParams{
		Scope: scope,
		Clock: ownerClock{},
	})
	if err != nil || first == second {
		t.Fatal("two conversations shared one owner", err)
	}
	refused, err := first.Approve(ctx, capabilityport.ApproveParams{
		ApprovalID:       "approval",
		ExpectedRevision: 0,
		Observation:      approval.AccountObservation{State: "unknown"},
	})
	if refused != nil || !errors.Is(err, domain.ErrApprovalUnavailable) {
		t.Fatal("refused approval returned a grant", refused, err)
	}
	seen := approval.AccountObservation{
		State:            "observed",
		Source:           "provider-session-v1",
		PrincipalKey:     "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		ObservedAtMillis: 1,
		ExpiresAtMillis:  100,
	}
	grant, err := first.Approve(ctx, capabilityport.ApproveParams{
		ApprovalID:       "approval",
		ExpectedRevision: 0,
		Observation:      seen,
	})
	if err != nil || grant == nil {
		t.Fatal(grant, err)
	}
	if grant != first.(*Capability).current {
		t.Fatal("the owner handed out another grant")
	}
	if out, err := first.(*Capability).Revoke(ctx, 1); err != nil || out != 2 {
		t.Fatal(out, err)
	}
	if err := grant.WithCurrent(ctx, capabilityport.WithCurrentParams{
		Scope:       scope,
		ApprovalID:  "approval",
		Observation: seen,
	}, func(account.Approval) error {
		t.Fatal("withdrawn grant inspected")
		return nil
	}); err != domain.ErrApprovalStale {
		t.Fatal(err)
	}
	if got := revisionOf(second.(*Capability)); got != 0 {
		t.Fatal("another owner was withdrawn", got)
	}
	if opened, err := owners.Open(capabilityport.OpenParams{
		Scope: account.Scope{},
		Clock: ownerClock{},
	}); opened != nil || !errors.Is(err, domain.ErrApprovalInvalid) {
		t.Fatal("invalid scope opened an owner", opened, err)
	}
}
