package approval

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
)

type ownerClock struct{}

func (ownerClock) NowMillis() uint64 { return 1 }

func TestOwnersOpenOneServicePerConversation(t *testing.T) {
	ctx := context.Background()
	owners := Owners{Gate: func() domainowner.Gate { return gate.New() }}
	scope := account.Scope{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session"}
	first, err := owners.Open(scope, ownerClock{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := owners.Open(scope, ownerClock{})
	if err != nil || first == second {
		t.Fatal("two conversations shared one owner", err)
	}
	refused, err := first.Approve(ctx, "approval", 0, domainapproval.AccountObservation{State: "unknown"})
	if refused != nil || !errors.Is(err, domainapproval.Unavailable) {
		t.Fatal("refused approval returned a grant", refused, err)
	}
	seen := domainapproval.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", ObservedAtMillis: 1, ExpiresAtMillis: 100}
	grant, err := first.Approve(ctx, "approval", 0, seen)
	if err != nil || grant == nil {
		t.Fatal(grant, err)
	}
	if grant != first.(Owner).current {
		t.Fatal("the owner handed out another grant")
	}
	if out, err := first.(Owner).Revoke(ctx, RevokeCommand{ExpectedRevision: 1}); err != nil || out.Revision != 2 {
		t.Fatal(out, err)
	}
	if err := grant.WithCurrent(ctx, scope, "approval", seen, func(account.Approval) error {
		t.Fatal("withdrawn grant inspected")
		return nil
	}); err != domainapproval.Stale {
		t.Fatal(err)
	}
	if out, err := second.(Owner).Revision(ctx, RevisionQuery{}); err != nil || out.Revision != 0 {
		t.Fatal("another owner was withdrawn", out, err)
	}
	if opened, err := owners.Open(account.Scope{}, ownerClock{}); opened != nil || !errors.Is(err, domainapproval.Invalid) {
		t.Fatal("invalid scope opened an owner", opened, err)
	}
}
