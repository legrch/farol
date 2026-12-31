package execution

import (
	"context"
	"testing"
)

func TestSelectCatalogueAnswersTheLeaseOfTheExpectedBindingAlone(t *testing.T) {
	f := newFixture(t)
	expected := *f.tasks.binding
	got, err := f.issuer.SelectCatalogue(context.Background(), expected)
	if err != nil || got == nil || got.Binding() != expected {
		t.Fatal(got, err)
	}
	expected.TurnID = "other"
	got, err = f.issuer.SelectCatalogue(context.Background(), expected)
	if got != nil {
		t.Fatal("lease of another binding")
	}
	refused(t, err, "AUTHORITY_TASK_MISMATCH")
}
