package claude

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// retiringStore retires the projection from inside one protected read.
type retiringStore struct {
	retire func()
	after  bool
	calls  int
}

func (r *retiringStore) WithOwnerApproval(_ context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	r.calls++
	if !r.after {
		r.retire()
	}
	err := inspect(repoport.ApprovalStatus{}, nil)
	if r.after {
		r.retire()
	}
	return err
}

func TestRetirementWinsOverAnExchange(t *testing.T) {
	for name, after := range map[string]bool{
		"before the exchange": false,
		"after the exchange":  true,
	} {
		t.Run(name, func(t *testing.T) {
			store := &retiringStore{after: after}
			c := compose(store)
			store.retire = c.Retire
			d := withClaude(t, authority.WorkspaceCommands)
			c.Refresh(t.Context(), d)
			if store.calls != 1 {
				t.Fatal("no exchange was tried", store.calls)
			}
			expectClaude(t, c, "")
			c.Refresh(t.Context(), d)
			if store.calls != 1 {
				t.Fatal("a retired projection reached the Store", store.calls)
			}
			expectClaude(t, c, "")
		})
	}
}
