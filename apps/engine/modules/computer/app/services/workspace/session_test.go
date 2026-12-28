package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

// boundLease is the lease of one verification.
type boundLease struct {
	capability.ExecutionAccessRepository
}

// The one inspection runs over the lease and what the slot's route serves now,
// and only a refusal of the inspection takes the boundary form.
func TestSessionInspectsOverTheRouteOfTheSlot(t *testing.T) {
	s, _, _, native, _, r := discoveryFixture(t)
	refused := errors.New("boundary")
	session := Session[store.Workspace]{Route: func(w store.Workspace) (store.Workspace, port.Clock) { return w, s.clock },
		Refusal: func(error) error { return refused }}
	in := verifyQuery(r, "work").VerificationInspection
	out, err := session.InspectVerification(context.Background(), native, boundLease{s.access.(capability.ExecutionAccessRepository)}, in)
	if err != nil || out.WorkspaceID != "work" || out.CallID != r.CallID {
		t.Fatal("inspection", out, err)
	}
	in.WorkspaceID = "other"
	if out, err := session.InspectVerification(context.Background(), native, boundLease{s.access.(capability.ExecutionAccessRepository)}, in); out != nil || err != refused {
		t.Fatal("a refusal without its boundary form", out, err)
	}
	if out, err := session.InspectVerification(context.Background(), nil, boundLease{s.access.(capability.ExecutionAccessRepository)}, in); out != nil || err == nil || err == refused {
		t.Fatal("a route without a workspace", out, err)
	}
}
