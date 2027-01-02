package execution

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestSelectAnswersTheLeaseOfTheExpectedBindingAlone(t *testing.T) {
	f := newFixture(t)
	expected := *f.tasks.binding
	got, err := f.issuer.Select(context.Background(), capabilityport.ReadRouteSelectParams{
		Expected: expected,
		Kind:     authority.Read,
	})
	if err != nil || got == nil || got.Binding() != expected {
		t.Fatal(got, err)
	}
	expected.TurnID = "other"
	got, err = f.issuer.Select(context.Background(), capabilityport.ReadRouteSelectParams{
		Expected: expected,
		Kind:     authority.Read,
	})
	if got != nil {
		t.Fatal("lease of another binding")
	}
	refused(t, err, "AUTHORITY_TASK_MISMATCH")
}
