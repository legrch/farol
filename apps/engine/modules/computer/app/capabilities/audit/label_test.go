package audit

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestTheOwnersNamesAreCurrentEvenWhenTheFileIsNot(t *testing.T) {
	s, store, _ := composed(t)
	ctx := context.Background()
	store.labels = []audit.Label{{WorkspaceID: "old", Label: "Old"}}
	if got, err := s.Label(ctx, capabilityport.LabelParams{
		Set:        false,
		Workspaces: nil,
	}); err != nil || len(got.Current) != 1 || got.Current[0] != (audit.Label{
		WorkspaceID: "old",
		Label:       "Old",
	}) {
		t.Fatal(got, err)
	}
	store.failSave = true
	got, err := s.Label(ctx, capabilityport.LabelParams{
		Set:        true,
		Workspaces: []audit.Label{{WorkspaceID: "new", Label: " N\tame"}},
	})
	if err != nil || got.Saved || got.Current[0] != (audit.Label{
		WorkspaceID: "new",
		Label:       " Name",
	}) {
		t.Fatal(got, err)
	}
	for _, bad := range [][]audit.Label{{{
		WorkspaceID: "bad!",
		Label:       "x",
	}}, make([]audit.Label, 129)} {
		if _, err := s.Label(ctx, capabilityport.LabelParams{
			Set:        true,
			Workspaces: bad,
		}); err == nil {
			t.Error("taken", len(bad))
		}
	}
	if got, _ := s.Label(ctx, capabilityport.LabelParams{
		Set:        false,
		Workspaces: nil,
	}); got.Current[0].WorkspaceID != "new" {
		t.Fatal("a refused index replaced the current one")
	}
}
