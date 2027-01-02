package mutation

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// The engine is opened under the authority of the edit's own publication, and
// its refusal comes back as it is.
func TestSettingsOpensUnderTheRequestedPublication(t *testing.T) {
	refusal := errors.New("refused")
	want := identity.Publication{
		Fence:      "2",
		Generation: "3",
	}
	var asked identity.Publication
	m := settingsEngine()
	m.d.Authority = approvalStub(func(_ context.Context, publication identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
		asked = publication
		return nil, refusal
	})
	if out, err := m.Open(context.Background(), capabilityport.SettingsOpenParams{
		Operation:   "op",
		Generation:  3,
		Publication: want,
	}); out != nil || err != refusal || asked != want {
		t.Fatal(out, err, asked)
	}
	m.d.Authority = approvalStub(func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
		return nil, nil
	})
	if out, err := m.Open(context.Background(), capabilityport.SettingsOpenParams{
		Operation:   "op",
		Generation:  3,
		Publication: want,
	}); out != nil || err == nil {
		t.Fatal("an engine without an approval", out, err)
	}
}
