package mutation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// The engine is opened under the authority of the edit's own publication, and
// its refusal comes back as it is.
func TestSettingsOpensUnderTheRequestedPublication(t *testing.T) {
	refusal := errors.New("refused")
	want := wire.Publication{Fence: "2", Generation: "3"}
	var asked wire.Publication
	m := settingsEngine()
	m.d.Authority = func(_ context.Context, publication wire.Publication) (capability.CurrentOwnerApproval, error) {
		asked = publication
		return nil, refusal
	}
	if out, err := m.Open(context.Background(), "op", 3, want); out != nil || err != refusal || asked != want {
		t.Fatal(out, err, asked)
	}
	m.d.Authority = func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error) { return nil, nil }
	if out, err := m.Open(context.Background(), "op", 3, want); out != nil || err == nil {
		t.Fatal("an engine without an approval", out, err)
	}
}
